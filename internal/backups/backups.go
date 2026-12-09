// Package backups writes backups on a schedule into the data directory and keeps
// a history of them.
//
// A backup made here is the same JSON document the Backup panel downloads, written
// by store.Export, so a file from the history and a file from the browser are
// interchangeable: either can be restored from the panel, and either can be copied
// off the box and restored on another one.
//
// # Where the files go
//
// Into <data>/backups, beside the database. That is the directory the container
// already persists, so the history survives an update without another volume, and
// it is the directory an external backup tool (Duplicati, restic, a NAS job) is
// already pointed at. The files are 0600: a backup carries every secret in the
// installation, and the data directory is the only place they are meant to be.
//
// # Which files are pruned
//
// Only the scheduled ones. A backup somebody made by hand with "Back up now" is
// theirs, and it stays until they delete it; the schedule's "keep" counts its own
// files and nothing else.
package backups

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/backupcrypt"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// Settings keys. The schedule is configuration, so it lives in the settings table
// and travels with a configuration backup like every other setting.
const (
	KeySchedule = "backup.schedule"
	KeyHour     = "backup.hour"
	KeyWeekday  = "backup.weekday"
	KeyKeep     = "backup.keep"
	KeyScope    = "backup.scope"
	KeyDays     = "backup.days"

	// The outcome of the last scheduled run, so that the panel can say "the last
	// backup failed" after a restart as well as before one.
	KeyLastAt    = "backup.last_at"
	KeyLastError = "backup.last_error"
	KeyLastName  = "backup.last_name"
)

// Schedules.
const (
	ScheduleOff    = "off"
	ScheduleDaily  = "daily"
	ScheduleWeekly = "weekly"
)

// MaxKeep bounds the history. A year of daily files with history in them is a
// lot of disk for a homelab box, and nobody restores the 200th-newest copy.
const MaxKeep = 90

// Config is the schedule.
type Config struct {
	Schedule string `json:"schedule"`
	Hour     int    `json:"hour"`    // 0–23, local time
	Weekday  int    `json:"weekday"` // 0 = Sunday, for weekly
	Keep     int    `json:"keep"`    // scheduled files to keep, 1–MaxKeep
	Scope    string `json:"scope"`   // store.BackupScopeConfig or store.BackupScopeHistory
	Days     int    `json:"days"`    // history window; 0 = everything kept
}

// DefaultConfig is what an installation that never touched the panel has: off.
func DefaultConfig() Config {
	return Config{Schedule: ScheduleOff, Hour: 3, Weekday: 0, Keep: 7, Scope: store.BackupScopeConfig, Days: 30}
}

// Validate reports the first thing wrong with c, as a sentence for the panel.
func (c Config) Validate() error {
	switch c.Schedule {
	case ScheduleOff, ScheduleDaily, ScheduleWeekly:
	default:
		return fmt.Errorf("schedule must be %q, %q or %q", ScheduleOff, ScheduleDaily, ScheduleWeekly)
	}
	if c.Hour < 0 || c.Hour > 23 {
		return errors.New("hour must be between 0 and 23")
	}
	if c.Weekday < 0 || c.Weekday > 6 {
		return errors.New("weekday must be between 0 (Sunday) and 6 (Saturday)")
	}
	if c.Keep < 1 || c.Keep > MaxKeep {
		return fmt.Errorf("keep must be between 1 and %d", MaxKeep)
	}
	if c.Scope != store.BackupScopeConfig && c.Scope != store.BackupScopeHistory {
		return fmt.Errorf("scope must be %q or %q", store.BackupScopeConfig, store.BackupScopeHistory)
	}
	if c.Days < 0 || c.Days > 3650 {
		return errors.New("days must be between 0 (everything) and 3650")
	}
	return nil
}

// Next returns the first scheduled time strictly after now, and false when the
// schedule is off.
func Next(c Config, now time.Time) (time.Time, bool) {
	if c.Schedule != ScheduleDaily && c.Schedule != ScheduleWeekly {
		return time.Time{}, false
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), c.Hour, 0, 0, 0, now.Location())
	if c.Schedule == ScheduleDaily {
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
		return at, true
	}
	delta := (c.Weekday - int(now.Weekday()) + 7) % 7
	at = at.AddDate(0, 0, delta)
	if !at.After(now) {
		at = at.AddDate(0, 0, 7)
	}
	return at, true
}

// period is how long one schedule cycle lasts, for the catch-up after downtime.
func period(c Config) time.Duration {
	if c.Schedule == ScheduleWeekly {
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// Entry is one file in the history.
type Entry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	Scope   string    `json:"scope"`
	Auto    bool      `json:"auto"`
}

// Status is the outcome of the last scheduled run.
type Status struct {
	LastAt    *time.Time `json:"last_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	LastName  string     `json:"last_name,omitempty"`
}

// The file name carries everything the list needs, so listing never opens a file.
var nameRE = regexp.MustCompile(`^probeglass-(auto|manual)-(\d{8}-\d{6})-(config|history)\.json$`)

// ErrNotFound is returned for a name that is not a backup in the history.
var ErrNotFound = errors.New("no such backup")

// Manager owns the backup directory and the schedule.
type Manager struct {
	store *store.Store
	dir   string
	log   *slog.Logger
	now   func() time.Time

	mu   sync.Mutex // one backup at a time, and the directory with it
	wake chan struct{}
}

// New returns a Manager writing into dir. The directory is created on first use.
func New(st *store.Store, dir string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{store: st, dir: dir, log: log, now: time.Now, wake: make(chan struct{}, 1)}
}

// Dir is where the files are.
func (m *Manager) Dir() string { return m.dir }

// LoadConfig reads the schedule from the settings, with the defaults for anything
// missing or unreadable.
func (m *Manager) LoadConfig(ctx context.Context) Config {
	def := DefaultConfig()
	c := Config{
		Schedule: m.store.Setting(ctx, KeySchedule, def.Schedule),
		Hour:     atoiOr(m.store.Setting(ctx, KeyHour, ""), def.Hour),
		Weekday:  atoiOr(m.store.Setting(ctx, KeyWeekday, ""), def.Weekday),
		Keep:     atoiOr(m.store.Setting(ctx, KeyKeep, ""), def.Keep),
		Scope:    m.store.Setting(ctx, KeyScope, def.Scope),
		Days:     atoiOr(m.store.Setting(ctx, KeyDays, ""), def.Days),
	}
	if c.Validate() != nil {
		return def
	}
	return c
}

// SaveConfig validates and stores the schedule, then wakes the loop so the next
// run is computed from the new one.
func (m *Manager) SaveConfig(ctx context.Context, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	for key, value := range map[string]string{
		KeySchedule: c.Schedule,
		KeyHour:     strconv.Itoa(c.Hour),
		KeyWeekday:  strconv.Itoa(c.Weekday),
		KeyKeep:     strconv.Itoa(c.Keep),
		KeyScope:    c.Scope,
		KeyDays:     strconv.Itoa(c.Days),
	} {
		if err := m.store.SetSetting(ctx, key, value); err != nil {
			return err
		}
	}
	m.Wake()
	return nil
}

// Wake makes the loop re-read the schedule, after a save or a restore.
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Status reads the outcome of the last scheduled run.
func (m *Manager) Status(ctx context.Context) Status {
	var st Status
	if raw := m.store.Setting(ctx, KeyLastAt, ""); raw != "" {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			st.LastAt = &at
		}
	}
	st.LastError = m.store.Setting(ctx, KeyLastError, "")
	st.LastName = m.store.Setting(ctx, KeyLastName, "")
	return st
}

// List returns the history, newest first.
func (m *Manager) List() ([]Entry, error) {
	items, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, it := range items {
		e, ok := parseName(it.Name())
		if !ok || !it.Type().IsRegular() {
			continue
		}
		if info, err := it.Info(); err == nil {
			e.Size = info.Size()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func parseName(name string) (Entry, bool) {
	m := nameRE.FindStringSubmatch(name)
	if m == nil {
		return Entry{}, false
	}
	created, err := time.ParseInLocation("20060102-150405", m[2], time.UTC)
	if err != nil {
		return Entry{}, false
	}
	return Entry{Name: name, Created: created, Scope: m[3], Auto: m[1] == "auto"}, true
}

// path returns the file for a name from the history, refusing anything else.
//
// The name comes from a URL, so it is matched against the one pattern this
// package writes before it gets anywhere near the filesystem: no separators, no
// dots but the extension's, nothing that could leave the directory.
func (m *Manager) path(name string) (string, error) {
	if !nameRE.MatchString(name) {
		return "", ErrNotFound
	}
	p := filepath.Join(m.dir, name)
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return p, nil
}

// Open opens a backup from the history for reading.
func (m *Manager) Open(name string) (*os.File, error) {
	p, err := m.path(name)
	if err != nil {
		return nil, err
	}
	return os.Open(p) //nolint:gosec // p is a validated name inside m.dir
}

// Delete removes a backup from the history.
func (m *Manager) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.path(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// Run writes one backup now. auto marks it as the schedule's, which makes it
// subject to pruning.
func (m *Manager) Run(ctx context.Context, c Config, auto bool, appVersion string) (Entry, error) {
	// The scope becomes part of the file name; the handlers check it, and this
	// keeps a caller that forgets from writing outside the backup folder.
	if c.Scope != store.BackupScopeConfig && c.Scope != store.BackupScopeHistory {
		return Entry{}, fmt.Errorf("scope must be %q or %q", store.BackupScopeConfig, store.BackupScopeHistory)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return Entry{}, fmt.Errorf("create %s: %w", m.dir, err)
	}
	kind := "manual"
	if auto {
		kind = "auto"
	}
	now := m.now().UTC()
	name := fmt.Sprintf("probeglass-%s-%s-%s.json", kind, now.Format("20060102-150405"), c.Scope)
	final := filepath.Join(m.dir, name)

	// Written under a temporary name and renamed: a half-written file never shows
	// up in the list, and a crash leaves a .tmp that the next run cleans away.
	tmp, err := os.CreateTemp(m.dir, ".probeglass-backup-*.tmp")
	if err != nil {
		return Entry{}, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return Entry{}, err
	}
	if err := WriteBackup(ctx, m.store, tmp, store.ExportOptions{Scope: c.Scope, Days: c.Days, AppVersion: appVersion}); err != nil {
		_ = tmp.Close()
		return Entry{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return Entry{}, err
	}
	if err := tmp.Close(); err != nil {
		return Entry{}, err
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return Entry{}, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return Entry{}, err
	}
	e, _ := parseName(name)
	e.Size = info.Size()

	if auto {
		m.prune(c.Keep)
	}
	m.cleanTemp()
	return e, nil
}

// prune keeps the newest keep scheduled files. The caller holds mu.
func (m *Manager) prune(keep int) {
	items, err := m.List()
	if err != nil {
		return
	}
	n := 0
	for _, e := range items {
		if !e.Auto {
			continue
		}
		n++
		if n > keep {
			if err := os.Remove(filepath.Join(m.dir, e.Name)); err != nil {
				m.log.Warn("could not prune an old backup", "file", e.Name, "error", err)
			}
		}
	}
}

// cleanTemp removes temporary files a crash left behind.
func (m *Manager) cleanTemp() {
	items, _ := os.ReadDir(m.dir)
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".probeglass-backup-") && strings.HasSuffix(it.Name(), ".tmp") {
			if info, err := it.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(m.dir, it.Name()))
			}
		}
	}
}

// Start runs the schedule until ctx ends.
func (m *Manager) Start(ctx context.Context, appVersion string) {
	go m.loop(ctx, appVersion)
}

func (m *Manager) loop(ctx context.Context, appVersion string) {
	// A box that was off at the scheduled hour catches up a few minutes after it
	// comes back, rather than waiting a whole cycle with no backup at all.
	catchUp := true
	for {
		c := m.LoadConfig(ctx)
		now := m.now()
		next, on := Next(c, now)
		if on && catchUp {
			if st := m.Status(ctx); st.LastAt == nil || now.Sub(*st.LastAt) > period(c)+time.Hour {
				next = now.Add(3 * time.Minute)
			}
		}
		catchUp = false

		var timer *time.Timer
		var fire <-chan time.Time
		if on {
			timer = time.NewTimer(next.Sub(now))
			fire = timer.C
		}
		stop := func() {
			if timer != nil {
				timer.Stop()
			}
		}
		select {
		case <-ctx.Done():
			stop()
			return
		case <-m.wake:
			stop()
			continue
		case <-fire:
		}

		c = m.LoadConfig(ctx)
		if c.Schedule == ScheduleOff {
			continue
		}
		m.runScheduled(ctx, c, appVersion)
	}
}

func (m *Manager) runScheduled(ctx context.Context, c Config, appVersion string) {
	e, err := m.Run(ctx, c, true, appVersion)
	at := m.now().UTC().Format(time.RFC3339)
	_ = m.store.SetSetting(ctx, KeyLastAt, at)
	if err != nil {
		m.log.Error("scheduled backup failed", "dir", m.dir, "error", err)
		_ = m.store.SetSetting(ctx, KeyLastError, err.Error())
		return
	}
	m.log.Info("scheduled backup written", "file", e.Name, "bytes", e.Size)
	_ = m.store.SetSetting(ctx, KeyLastError, "")
	_ = m.store.SetSetting(ctx, KeyLastName, e.Name)
}

func atoiOr(raw string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
		return n
	}
	return def
}

// WriteBackup exports the installation to w, sealed with the backup
// passphrase when one is set. Sealing needs the whole document, so a sealed
// backup is assembled in memory first; a plain one streams.
func WriteBackup(ctx context.Context, st *store.Store, w io.Writer, opts store.ExportOptions) error {
	pass := st.Setting(ctx, model.SettingBackupPassphrase, "")
	if pass == "" {
		_, err := st.Export(ctx, w, opts)
		return err
	}
	var buf bytes.Buffer
	if _, err := st.Export(ctx, &buf, opts); err != nil {
		return err
	}
	sealed, err := backupcrypt.Seal(buf.Bytes(), pass)
	if err != nil {
		return err
	}
	_, err = w.Write(sealed)
	return err
}

// OpenBackup turns the bytes of a backup file into a plain backup: a plain
// one as it is, a sealed one opened with the passphrase given, or else with
// the one this installation seals its own backups with.
func OpenBackup(ctx context.Context, st *store.Store, data []byte, passphrase string) ([]byte, error) {
	if !backupcrypt.IsSealed(data) {
		return data, nil
	}
	if passphrase != "" {
		return backupcrypt.Open(data, passphrase)
	}
	return backupcrypt.Open(data, st.Setting(ctx, model.SettingBackupPassphrase, ""))
}
