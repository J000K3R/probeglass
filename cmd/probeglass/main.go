// Command probeglass is the monitoring daemon: it probes, stores, alerts and
// serves the dashboard.
//
// Subcommands:
//
//	probeglass                     start the daemon (same as "serve")
//	probeglass serve [flags]       start the daemon
//	probeglass version             print the version
//	probeglass healthcheck         probe the local HTTP endpoint, for HEALTHCHECK
//	probeglass doctor              report what is wrong with this installation
//	probeglass seed --demo         fill the database with demo sensors and history
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	// Registers the embedded timezone database. Without it, a scratch or
	// distroless image cannot resolve "Europe/Berlin" and every timestamp falls
	// back to UTC.
	_ "time/tzdata"

	"github.com/j000k3r/probeglass/internal/api"
	"github.com/j000k3r/probeglass/internal/backups"
	"github.com/j000k3r/probeglass/internal/config"
	"github.com/j000k3r/probeglass/internal/event"
	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/logtext"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
	"github.com/j000k3r/probeglass/internal/privdrop"
	"github.com/j000k3r/probeglass/internal/report"
	"github.com/j000k3r/probeglass/internal/scheduler"
	"github.com/j000k3r/probeglass/internal/sensor"
	"github.com/j000k3r/probeglass/internal/store"
	"github.com/j000k3r/probeglass/internal/syslog"
	"github.com/j000k3r/probeglass/internal/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		// doctor prints its own report and serve may have logged its own end, so
		// the sentinels they return are not messages to repeat. Everything else is.
		if !errors.Is(err, errFindings) && !errors.Is(err, errLogged) {
			fmt.Fprintf(os.Stderr, "probeglass: %v\n", err)
		}
		os.Exit(1)
	}
}

// errFindings is returned when doctor found something bad. It carries no text
// because the report has already been written to standard output, and printing
// "doctor found failures" underneath it would only repeat the summary line.
var errFindings = errors.New("doctor found failures")

// errLogged is returned when the reason the daemon ended is already in the log.
var errLogged = errors.New("the reason is in the log")

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "version", "-version", "--version":
			fmt.Printf("probeglass %s\n", model.BuildInfo())
			fmt.Printf("channel: %s — %s\n", model.BuildChannel, model.BuildChannelNote())
			return nil
		case "healthcheck":
			return healthcheck(args[1:])
		case "doctor":
			return runDoctor(args[1:])
		case "seed":
			return seed(args[1:])
		case "serve":
			args = args[1:]
		case "help", "-h", "--help":
			usage()
			return nil
		default:
			if len(args[0]) > 0 && args[0][0] != '-' {
				usage()
				return fmt.Errorf("unknown command %q", args[0])
			}
		}
	}
	return serve(args)
}

func usage() {
	fmt.Print(`probeglass — a small, self-hosted watchdog for your homelab

Usage:
  probeglass [serve] [flags]     start the daemon
  probeglass version             print the version and exit
  probeglass healthcheck         query the local /healthz endpoint
  probeglass doctor              report what is wrong with this installation
  probeglass seed --demo         create demo sensors with synthetic history

Flags for serve:
  -config PATH     YAML configuration file (default $PROBEGLASS_CONFIG, else
                   <data dir>/probeglass.yaml when it exists)
  -listen ADDR     address to serve the dashboard on (default :8080)
  -data DIR        directory for the database (default /data)
  -log-level LVL   debug, info, warn or error (default info)
  -log-format FMT  text, logfmt or json (default text)

Every flag has a PROBEGLASS_* environment variable equivalent; the environment
wins over the file. See docs/CONFIGURATION.md.

In a container the daemon starts as root, takes ownership of its data directory
and then becomes PUID:PGID, reading PUID, PGID and UMASK from the environment
(500, 500 and 022 by default). PUID=0 keeps root, which is not recommended.
A process that does not start as root ignores the three, and says so once if any
of them is set: an unprivileged process cannot change user.
`)
}

// ---------------------------------------------------------------------------
// serve
// ---------------------------------------------------------------------------

// serveFlags reads the flags of serve: the configuration file, and what overrides it.
func serveFlags(args []string, output io.Writer) (string, config.Overrides, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(output)
	var over config.Overrides
	configPath := fs.String("config", "", "path to the YAML configuration file")
	fs.StringVar(&over.Listen, "listen", "", "address to listen on, for example :8080")
	fs.StringVar(&over.DataDir, "data", "", "directory holding the database")
	fs.StringVar(&over.LogLevel, "log-level", "", "debug, info, warn or error")
	fs.StringVar(&over.LogFormat, "log-format", "", "text, logfmt or json")
	err := fs.Parse(args)
	return *configPath, over, err
}

func serve(args []string) error {
	configPath, over, err := serveFlags(args, os.Stderr)
	if err != nil {
		return err
	}

	cfg, err := config.Load(configPath, over)
	if err != nil {
		// There is no configuration to take the format from, only what was asked for
		// outside the file.
		format := over.LogFormat
		if format == "" {
			format = os.Getenv("PROBEGLASS_LOG_FORMAT")
		}
		early := config.Default()
		if format == "logfmt" || format == "json" {
			early.LogFormat = format
		}
		if code := os.Getenv("PROBEGLASS_LOG_LANGUAGE"); code != "" {
			early.LogLanguage = strings.ToLower(code)
		}
		return logEnd(err, early, lang.Default)
	}

	logger, text := newLogger(cfg, os.Stdout)
	slog.SetDefault(logger)

	if err := runDaemon(cfg, logger, text); err != nil {
		code := lang.Default
		if text != nil {
			code = text.Language()
		}
		return logEnd(err, cfg, code)
	}
	return nil
}

// logEnd writes the error the daemon ended with the way the rest of the log looks,
// to standard error. In the formats for programs it stays the plain line main prints.
func logEnd(err error, cfg *config.Config, language string) error {
	_, text := newLogger(cfg, os.Stderr)
	if text == nil {
		return err
	}
	if cfg.LogLanguage == "auto" {
		text.SetLanguage(language)
	}
	slog.New(text).Error(logtext.StartFailed, "error", err)
	return errLogged
}

// runDaemon is everything between a valid configuration and the end of the process.
// text is nil unless the log is in the format for people.
func runDaemon(cfg *config.Config, logger *slog.Logger, text *logtext.Handler) error {

	// Before the store is opened, and before anything else has been written
	// anywhere: the data directory is handed to the user this process is about to
	// become. Everything after this line runs unprivileged, and cannot go back.
	if _, err := privdrop.Apply(privdrop.Options{
		DataDir: cfg.DataDir,
		DBPath:  cfg.DBPath,
		Logger:  logger,
	}); err != nil {
		return err
	}

	// The uid is read from the process rather than from what was asked for: this
	// line has to be the truth about what is running, because in a container
	// without a shell it is the only way to see which user the daemon ended up as.
	logger.Info("starting probeglass",
		"version", model.Version,
		"listen", cfg.Listen,
		"data_dir", cfg.DataDir,
		"config", cfg.Path,
		"database", cfg.DBPath,
		"uid", os.Geteuid(),
		"gid", os.Getegid())

	sqliteTempInDataDir(cfg.DataDir, logger)

	st, err := store.Open(cfg.DBPath, logger)
	if err != nil {
		return err
	}
	defer st.Close()
	st.SetRetention(cfg.Retention.Raw.D(), cfg.Retention.Hourly.D())

	if err := applyDeclarativeConfig(context.Background(), st, cfg, logger); err != nil {
		return err
	}

	broker := event.NewBroker()
	defer broker.Close()

	dispatcher := notify.NewDispatcher(st, logger, cfg.BaseURL)
	sched := scheduler.New(st, dispatcher, broker, logger)
	followLanguage := func(ctx context.Context) {
		if text == nil || cfg.LogLanguage != "auto" {
			return
		}
		// DashboardLanguage answers English when it cannot read the accounts, and a
		// database in trouble is no reason to change the language.
		if _, err := st.ListUsers(ctx); err == nil {
			text.SetLanguage(dispatcher.DashboardLanguage(ctx))
		}
	}
	followLanguage(context.Background())

	// The backup history lives beside the database, in the directory the container
	// already keeps.
	backupMgr := backups.New(st, filepath.Join(cfg.DataDir, "backups"), logger)

	reportMgr := report.New(st, dispatcher, cfg.BaseURL, logger)

	server, err := api.New(context.Background(), api.Options{
		Backups:    backupMgr,
		Report:     reportMgr,
		Config:     cfg,
		Store:      st,
		Scheduler:  sched,
		Dispatcher: dispatcher,
		Broker:     broker,
		Logger:     logger,
		Assets:     web.Assets(),
		AssetETags: web.Fingerprints(),
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := sched.Start(ctx); err != nil {
		return fmt.Errorf("start scheduler: %w", err)
	}
	defer sched.Stop()
	backupMgr.Start(ctx, model.Version)
	reportMgr.Start(ctx)
	if cfg.SyslogListen != "" {
		syslog.Default.SetLogger(logger)
		if err := syslog.Default.Start(ctx, cfg.SyslogListen); err != nil {
			// A busy port must not take the dashboard down with it; the syslog
			// sensors say what is wrong on every run.
			logger.Error("syslog receiver could not start", "listen", cfg.SyslogListen, "error", err)
		} else {
			logger.Info("syslog receiver listening", "addr", syslog.Default.Addr(), "protocols", "udp,tcp")
		}
	}

	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: the dashboard keeps a Server-Sent Events stream open,
		// and a write deadline would cut it off.
		IdleTimeout: 120 * time.Second,
		// Otherwise a panic in a handler would be logged at info.
		ErrorLog:    log.New(serverErrors{logger}, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	// Bind first, announce second. ListenAndServe binds internally, so the
	// obvious ordering logs "listening" and only then discovers that it is not:
	// the terminal reads "dashboard listening" followed by a bind error, which
	// looks like the daemon started and something unrelated broke afterwards.
	// The usual cause is a previous copy of this same program still holding the
	// port, and that is exactly the case where a misleading log costs the most
	// time. Binding up front also means the port is known to be ours before the
	// scheduler starts doing work.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		// The error already names the address and the reason, so this only adds
		// the one thing it cannot know: what to do about it.
		return fmt.Errorf("cannot listen on %s — is another copy of ProbeGlass already running? (%w)", cfg.Listen, err)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	logger.Info("dashboard listening", "url", "http://"+config.DisplayAddr(ln.Addr().String()))
	if text != nil {
		if err := text.Started(); err != nil {
			return fmt.Errorf("write the log: %w", err)
		}
		// The language is a setting of an account and can change at any time.
		go func() {
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					followLanguage(ctx)
				}
			}
		}()
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
	}

	// Give in-flight requests a moment; the scheduler stops with the context.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// serverErrors passes on what net/http has to say. A panic in a handler is a defect;
// the rest is a client that broke off or spoke nonsense.
type serverErrors struct{ log *slog.Logger }

func (s serverErrors) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if strings.Contains(msg, "panic") {
		s.log.Error("web server", "error", msg)
	} else {
		s.log.Warn("web server", "error", msg)
	}
	return len(p), nil
}

// newLogger builds the logger for the configured format. The handler is returned as
// well when it is the one for people, and is nil otherwise.
func newLogger(cfg *config.Config, out *os.File) (*slog.Logger, *logtext.Handler) {
	var level slog.Level
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	switch cfg.LogFormat {
	case "json":
		return slog.New(slog.NewJSONHandler(out, opts)), nil
	case "logfmt":
		return slog.New(slog.NewTextHandler(out, opts)), nil
	}
	text := logtext.New(out, logtext.Options{
		Level:    level,
		Colour:   useColour(cfg.LogColour, out),
		Hints:    cfg.LogHints,
		Language: cfg.LogLanguage,
		DocsURL:  model.DocsURL("operations/log-messages"),
	})
	return slog.New(text), text
}

// useColour decides about colours. A container's log is a pipe unless it was started
// with a terminal, and a viewer that does not know the codes would print them, so
// "auto" is careful; the marks on warnings and errors need no colours.
func useColour(setting string, out *os.File) bool {
	switch setting {
	case "always":
		return true
	case "never":
		return false
	}
	if os.Getenv("NO_COLOR") != "" { //nolint:misspell // the name of a convention, no-color.org
		return false
	}
	info, err := out.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// ---------------------------------------------------------------------------
// declarative configuration
// ---------------------------------------------------------------------------

// applyDeclarativeConfig upserts the sites, sensors and channels from the YAML
// file. They are marked managed, which makes them read-only in the dashboard: the
// file stays the source of truth, and a user cannot end up with two versions of
// the same sensor that disagree.
func applyDeclarativeConfig(ctx context.Context, st *store.Store, cfg *config.Config, log *slog.Logger) error {
	// Channels first: sensors refer to them by name.
	for _, spec := range cfg.Channels {
		ch := spec.ToChannel()
		store.NormaliseChannel(&ch)
		if err := notify.ValidateChannel(ch); err != nil {
			return fmt.Errorf("channel %q: %w", spec.Name, err)
		}
		if err := st.UpsertManagedChannel(ctx, &ch); err != nil {
			return fmt.Errorf("channel %q: %w", spec.Name, err)
		}
	}
	if len(cfg.Channels) > 0 {
		log.Info("applied channels from the configuration file", "count", len(cfg.Channels))
	}

	// Sites come next: a sensor below may name one.
	//
	// Both halves are needed. A site written out in full is upserted and stays
	// managed — the file owns it, coordinates included. A site that is merely
	// named by a sensor is only guaranteed to exist: the row is created if it is
	// missing and left completely alone if it is not, because somebody may have
	// given it coordinates in the dashboard, and a file that has no opinion about
	// where that site is must not have the effect of wiping it.
	for _, spec := range cfg.Sites {
		site := spec.ToSite()
		store.NormaliseSite(&site)
		if err := st.ValidateIconRef(ctx, site.Icon); err != nil {
			return fmt.Errorf("site %q: %w", spec.Name, err)
		}
		if err := st.UpsertManagedSite(ctx, &site); err != nil {
			return fmt.Errorf("site %q: %w", spec.Name, err)
		}
	}
	for _, spec := range cfg.Sensors {
		if spec.Site == "" {
			continue
		}
		if err := st.EnsureSite(ctx, spec.Site); err != nil {
			return fmt.Errorf("sensor %q: site %q: %w", spec.Name, spec.Site, err)
		}
	}
	if len(cfg.Sites) > 0 {
		log.Info("applied sites from the configuration file", "count", len(cfg.Sites))
	}

	// Every sensor and the parent it named, for the second pass below.
	var parents []struct {
		name   string
		parent string
	}
	for _, spec := range cfg.Sensors {
		c := spec.ToSensor()
		store.NormaliseSensor(&c)
		if err := sensor.Validate(c); err != nil {
			return fmt.Errorf("sensor %q: %w", spec.Name, err)
		}
		if err := st.ValidateIconRef(ctx, c.Icon); err != nil {
			return fmt.Errorf("sensor %q: %w", spec.Name, err)
		}
		if len(spec.Channels) > 0 {
			ids, missing, err := st.ChannelIDsByNames(ctx, spec.Channels)
			if err != nil {
				return fmt.Errorf("sensor %q: %w", spec.Name, err)
			}
			if len(missing) > 0 {
				return fmt.Errorf("sensor %q refers to unknown alert channels: %v", spec.Name, missing)
			}
			c.Channels = ids
		}
		if len(spec.EscalateChannels) > 0 {
			ids, missing, err := st.ChannelIDsByNames(ctx, spec.EscalateChannels)
			if err != nil {
				return fmt.Errorf("sensor %q: %w", spec.Name, err)
			}
			if len(missing) > 0 {
				return fmt.Errorf("sensor %q refers to unknown escalation channels: %v", spec.Name, missing)
			}
			c.EscalateChannels = ids
		}
		// The parent is left out of the first pass and set in the second.
		//
		// A file may declare a parent anywhere in it, and this loop walks it in the
		// order somebody wrote it. A sensor whose parent comes later would be a
		// reference to a row that does not exist yet, which the foreign key refuses —
		// so the whole file would fail to apply because of the order of its lines. The
		// channels above are resolved the same way for the same reason.
		parent := c.Parent
		c.Parent = ""
		if err := st.UpsertManagedSensor(ctx, &c); err != nil {
			return fmt.Errorf("sensor %q: %w", spec.Name, err)
		}
		parents = append(parents, struct {
			name   string
			parent string
		}{spec.Name, parent})
	}

	// Second pass: the chain, now that every sensor in the file exists.
	for _, p := range parents {
		if p.parent == "" {
			continue
		}
		c, err := st.GetSensorByName(ctx, p.name)
		if err != nil {
			return fmt.Errorf("sensor %q: %w", p.name, err)
		}
		c.Parent = p.parent
		if err := st.ValidateSensor(ctx, c); err != nil {
			return fmt.Errorf("sensor %q: %w", p.name, err)
		}
		// Through the ordinary update path so the row is written the way any other
		// edit writes it, managed flag included.
		if err := st.UpdateSensor(ctx, &c); err != nil {
			return fmt.Errorf("sensor %q: %w", p.name, err)
		}
	}
	if len(cfg.Sensors) > 0 {
		log.Info("applied sensors from the configuration file", "count", len(cfg.Sensors))
	}
	return nil
}

// ---------------------------------------------------------------------------
// healthcheck
// ---------------------------------------------------------------------------

// healthcheck lets the container image ship a HEALTHCHECK without pulling curl
// into a distroless layer.
func healthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	listen := fs.String("listen", "", "address the daemon is listening on")
	timeout := fs.Duration("timeout", 5*time.Second, "how long to wait")
	if err := fs.Parse(args); err != nil {
		return err
	}

	configPath, over := "", config.Overrides{Listen: *listen}
	if *listen == "" {
		// The daemon's own flags beat the environment this command shares with it, and
		// the image starts it with one.
		if cmdline, err := os.ReadFile("/proc/1/cmdline"); err == nil {
			configPath, over = daemonFlags(cmdline)
		}
	}
	cfg, err := config.Load(configPath, over)
	if err != nil {
		return err
	}
	addr := config.DialAddr(cfg.Listen)

	// The deadline lives on the context rather than on the client, so that the
	// whole request — dial, headers, body — is bounded by the one value the
	// caller passed and nothing can outlive it.
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("healthcheck failed: %w", err)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck failed: HTTP %d", resp.StatusCode)
	}
	fmt.Println("ok")
	return nil
}

// daemonFlags finds what the daemon was started with in the command line of a
// container's first process, which is the daemon itself or a small init in front of
// it. Anything else there, such as the init of a whole machine, says nothing.
func daemonFlags(cmdline []byte) (string, config.Overrides) {
	args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	at := slices.IndexFunc(args, func(arg string) bool { return filepath.Base(arg) == "probeglass" })
	if at < 0 {
		return "", config.Overrides{}
	}
	args = args[at+1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	configPath, over, err := serveFlags(args, io.Discard)
	if err != nil {
		return "", config.Overrides{}
	}
	return configPath, over
}

// sqliteTempInDataDir points SQLite's scratch files at <data>/tmp.
//
// SQLite writes temporary files for large sorts, indexes and the cleanup of
// old history, and by default it puts them in /tmp. In the hardened container
// /tmp is a small tmpfs, which is memory, and a large database could fill it
// and count against the memory limit. Next to the database there is as much
// room as the database itself has. SQLite reads the variable once, at its
// first use, so this has to run before the store is opened. An operator who
// set SQLITE_TMPDIR keeps their own choice.
func sqliteTempInDataDir(dataDir string, logger *slog.Logger) {
	if os.Getenv("SQLITE_TMPDIR") != "" || dataDir == "" {
		return
	}
	dir := filepath.Join(dataDir, "tmp")
	// Whatever is in there is left from a run that ended without cleaning up;
	// nothing reads it back.
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logger.Warn("could not create a scratch folder for SQLite in the data directory; it uses /tmp",
			"path", dir, "error", err)
		return
	}
	if err := os.Setenv("SQLITE_TMPDIR", dir); err != nil {
		logger.Warn("could not point SQLite at its scratch folder; it uses /tmp", "error", err)
	}
}
