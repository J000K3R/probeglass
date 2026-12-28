// Package report sends a weekly summary through alert channels: how available
// everything was, what went down and for how long, what is slow, what is still
// broken and how the backups stand.
//
// An alert says that something happened; the report says how the week went. It
// is the message that tells somebody the homelab is fine without them having to
// open the dashboard, and the one that shows the sensor that flaps for two
// minutes every night and never stays down long enough to be noticed.
package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
	"github.com/j000k3r/probeglass/internal/store"
)

// Settings keys.
const (
	KeyEnabled   = "report.enabled"
	KeyWeekday   = "report.weekday"
	KeyHour      = "report.hour"
	KeyChannels  = "report.channels"
	KeyLastAt    = "report.last_at"
	KeyLastError = "report.last_error"
)

// Config is the schedule and the destinations.
type Config struct {
	Enabled  bool    `json:"enabled"`
	Weekday  int     `json:"weekday"` // 0 = Sunday
	Hour     int     `json:"hour"`    // 0–23, local time
	Channels []int64 `json:"channel_ids"`
}

// DefaultConfig is off, Monday at 8.
func DefaultConfig() Config { return Config{Weekday: 1, Hour: 8, Channels: []int64{}} }

// Validate reports the first thing wrong with c.
func (c Config) Validate() error {
	if c.Hour < 0 || c.Hour > 23 {
		return errors.New("hour must be between 0 and 23")
	}
	if c.Weekday < 0 || c.Weekday > 6 {
		return errors.New("weekday must be between 0 (Sunday) and 6 (Saturday)")
	}
	if c.Enabled && len(c.Channels) == 0 {
		return errors.New("choose at least one channel for the report")
	}
	return nil
}

// Next is the first scheduled time strictly after now.
func Next(c Config, now time.Time) time.Time {
	at := time.Date(now.Year(), now.Month(), now.Day(), c.Hour, 0, 0, 0, now.Location())
	at = at.AddDate(0, 0, (c.Weekday-int(now.Weekday())+7)%7)
	if !at.After(now) {
		at = at.AddDate(0, 0, 7)
	}
	return at
}

// Sender delivers a finished report. notify.Dispatcher implements it.
type Sender interface {
	SendReport(ctx context.Context, channels []model.Channel, build func(code string) notify.Report) error
}

// Status is the outcome of the last report.
type Status struct {
	LastAt    *time.Time `json:"last_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	Next      *time.Time `json:"next,omitempty"`
}

// Manager owns the schedule.
type Manager struct {
	store   *store.Store
	sender  Sender
	baseURL string
	log     *slog.Logger
	now     func() time.Time
	wake    chan struct{}
	mu      sync.Mutex
}

// New returns a Manager.
func New(st *store.Store, sender Sender, baseURL string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{store: st, sender: sender, baseURL: strings.TrimRight(baseURL, "/"),
		log: log, now: time.Now, wake: make(chan struct{}, 1)}
}

// LoadConfig reads the settings, with defaults for anything missing.
func (m *Manager) LoadConfig(ctx context.Context) Config {
	c := DefaultConfig()
	c.Enabled = m.store.Setting(ctx, KeyEnabled, "") == "1"
	c.Weekday = atoiOr(m.store.Setting(ctx, KeyWeekday, ""), c.Weekday)
	c.Hour = atoiOr(m.store.Setting(ctx, KeyHour, ""), c.Hour)
	for _, part := range strings.Split(m.store.Setting(ctx, KeyChannels, ""), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
			c.Channels = append(c.Channels, id)
		}
	}
	if c.Hour < 0 || c.Hour > 23 || c.Weekday < 0 || c.Weekday > 6 {
		d := DefaultConfig()
		c.Hour, c.Weekday = d.Hour, d.Weekday
	}
	return c
}

// SaveConfig validates and stores c.
func (m *Manager) SaveConfig(ctx context.Context, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	ids := make([]string, len(c.Channels))
	for i, id := range c.Channels {
		ids[i] = strconv.FormatInt(id, 10)
	}
	enabled := "0"
	if c.Enabled {
		enabled = "1"
	}
	for k, v := range map[string]string{
		KeyEnabled: enabled, KeyWeekday: strconv.Itoa(c.Weekday),
		KeyHour: strconv.Itoa(c.Hour), KeyChannels: strings.Join(ids, ","),
	} {
		if err := m.store.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return nil
}

// Status reads the outcome of the last scheduled report and the next one.
func (m *Manager) Status(ctx context.Context) Status {
	var st Status
	if at, err := time.Parse(time.RFC3339, m.store.Setting(ctx, KeyLastAt, "")); err == nil {
		st.LastAt = &at
	}
	st.LastError = m.store.Setting(ctx, KeyLastError, "")
	if c := m.LoadConfig(ctx); c.Enabled {
		n := Next(c, m.now())
		st.Next = &n
	}
	return st
}

// Start runs the schedule until ctx ends.
func (m *Manager) Start(ctx context.Context) { go m.loop(ctx) }

func (m *Manager) loop(ctx context.Context) {
	catchUp := true
	for {
		c := m.LoadConfig(ctx)
		now := m.now()
		var fire <-chan time.Time
		var timer *time.Timer
		if c.Enabled {
			next := Next(c, now)
			// A box that was off at report time sends the missed one shortly after
			// it comes back — but only when a report went out before, so turning
			// the feature on does not fire one at once.
			if st := m.Status(ctx); catchUp && st.LastAt != nil && now.Sub(*st.LastAt) > 7*24*time.Hour+time.Hour {
				next = now.Add(5 * time.Minute)
			}
			timer = time.NewTimer(next.Sub(now))
			fire = timer.C
		}
		catchUp = false
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-m.wake:
			if timer != nil {
				timer.Stop()
			}
			continue
		case <-fire:
		}
		c = m.LoadConfig(ctx)
		if !c.Enabled {
			continue
		}
		err := m.Send(ctx, c.Channels)
		_ = m.store.SetSetting(ctx, KeyLastAt, m.now().UTC().Format(time.RFC3339))
		if err != nil {
			m.log.Error("weekly report failed", "error", err)
			_ = m.store.SetSetting(ctx, KeyLastError, err.Error())
		} else {
			m.log.Info("weekly report sent", "channels", len(c.Channels))
			_ = m.store.SetSetting(ctx, KeyLastError, "")
		}
	}
}

// Send builds the report for the last seven days and delivers it to the given
// channels now. The "Send now" button uses it as well as the schedule.
func (m *Manager) Send(ctx context.Context, channelIDs []int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(channelIDs) == 0 {
		return errors.New("no channel chosen")
	}
	all, err := m.store.ListChannels(ctx)
	if err != nil {
		return err
	}
	want := map[int64]bool{}
	for _, id := range channelIDs {
		want[id] = true
	}
	var chans []model.Channel
	for _, ch := range all {
		if want[ch.ID] {
			chans = append(chans, ch)
		}
	}
	if len(chans) == 0 {
		return errors.New("the chosen channels no longer exist")
	}
	build, err := m.Build(ctx, m.now())
	if err != nil {
		return err
	}
	return m.sender.SendReport(ctx, chans, build)
}

// Build gathers the seven days before now and returns what writes the report about
// them in a language.
func (m *Manager) Build(ctx context.Context, now time.Time) (func(code string) notify.Report, error) {
	to := now
	from := to.Add(-7 * 24 * time.Hour)

	sensors, err := m.store.ListSensors(ctx)
	if err != nil {
		return nil, err
	}
	uptime, err := m.store.UptimeBySensor(ctx, from, to)
	if err != nil {
		return nil, err
	}
	incidents, err := m.store.ListIncidentsWithNames(ctx, store.IncidentFilter{Since: from.Add(-60 * 24 * time.Hour), Limit: 1000})
	if err != nil {
		return nil, err
	}

	d := data{from: from, to: to}
	byID := map[int64]*sensorWeek{}
	for _, s := range sensors {
		if !s.Enabled {
			continue
		}
		w := &sensorWeek{name: s.Name, sensor: s}
		if u, ok := uptime[s.ID]; ok && u.Total > 0 {
			w.percent, w.measured, w.latency = u.Percent, true, u.Latency
			d.total += u.Total
			d.ok += u.OK
		}
		byID[s.ID] = w
		d.sensors = append(d.sensors, w)
	}
	for _, inc := range incidents {
		w := byID[inc.SensorID]
		if w == nil {
			continue
		}
		start, end := inc.StartedAt, to
		if inc.ResolvedAt != nil {
			end = *inc.ResolvedAt
		}
		if end.Before(from) {
			continue
		}
		if inc.ResolvedAt == nil {
			w.downSince, w.cause = &inc.StartedAt, inc.Cause
		}
		if start.Before(from) {
			start = from
		}
		dur := end.Sub(start)
		w.outages++
		w.downtime += dur
		if dur > w.longest {
			w.longest = dur
		}
		d.outages++
		d.downtime += dur
	}
	for _, s := range sensors {
		if s.Type != model.SensorDuplicati || !s.Enabled {
			continue
		}
		jobs, err := m.store.DuplicatiJobs(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		d.backups = append(d.backups, jobs...)
	}
	return func(code string) notify.Report { return d.render(m.baseURL, code) }, nil
}

type sensorWeek struct {
	name      string
	sensor    model.Sensor
	measured  bool
	percent   float64
	latency   float64
	outages   int
	downtime  time.Duration
	longest   time.Duration
	downSince *time.Time
	cause     string
}

type data struct {
	from, to  time.Time
	sensors   []*sensorWeek
	total, ok int
	outages   int
	downtime  time.Duration
	backups   []model.DuplicatiJob
}

func (d data) render(baseURL, code string) notify.Report {
	tr := func(key string, args ...any) string { return lang.T(code, "report."+key, args...) }
	pct := func(p float64) string { return lang.Percent(code, p) }

	overall := 100.0
	if d.total > 0 {
		overall = float64(d.ok) / float64(d.total) * 100
	}
	outages := tr("outages.none")
	switch d.outages {
	case 0:
	case 1:
		outages = tr("outages.one", dur(d.downtime))
	default:
		outages = tr("outages.many", d.outages, dur(d.downtime))
	}
	rep := notify.Report{
		Headline: tr("headline", pct(overall)),
		Period:   lang.Day(code, d.from, false) + " – " + lang.Day(code, d.to, true),
		Uptime:   pct(overall), Sensors: len(d.sensors), Outages: d.outages, Downtime: dur(d.downtime),
	}
	rep.Summary = tr("summary", rep.Period, len(d.sensors), outages)
	rep.Lamps, rep.LampText = d.lamps(tr)

	// The text and the sections say the same, line by line. They are written side by
	// side so that a line added to one is not forgotten in the other.
	var b strings.Builder
	b.WriteString(rep.Period + "\n" + tr("available", pct(overall), len(d.sensors), outages) + "\n")
	section := func(key string) {
		rep.Sections = append(rep.Sections, notify.ReportSection{Title: tr(key)})
		fmt.Fprintf(&b, "\n%s:\n", tr(key))
	}
	row := func(r notify.ReportRow) {
		last := &rep.Sections[len(rep.Sections)-1]
		last.Rows = append(last.Rows, r)
	}

	var down []*sensorWeek
	for _, w := range d.sensors {
		if w.downSince != nil {
			down = append(down, w)
		}
	}
	if len(down) > 0 {
		section("down")
		for _, w := range down {
			since := tr("down.for", dur(d.to.Sub(*w.downSince)))
			fmt.Fprintf(&b, "• %s, %s", w.name, since)
			if w.cause != "" {
				fmt.Fprintf(&b, ": %s", clip(w.cause, 120))
			}
			b.WriteString("\n")
			row(notify.ReportRow{Name: w.name, Value: since,
				Note: clip(w.cause, 120), Tone: notify.ToneCrit})
		}
	}

	var worst []*sensorWeek
	for _, w := range d.sensors {
		if w.outages > 0 || (w.measured && w.percent < 99.995) {
			worst = append(worst, w)
		}
	}
	sort.SliceStable(worst, func(i, j int) bool {
		if worst[i].downtime != worst[j].downtime {
			return worst[i].downtime > worst[j].downtime
		}
		return worst[i].percent < worst[j].percent
	})
	if len(worst) > 0 {
		section("trouble")
		for i, w := range worst {
			if i == 6 {
				more := tr("trouble.more", len(worst)-i)
				b.WriteString("• " + more + "\n")
				row(notify.ReportRow{Name: more})
				break
			}
			fmt.Fprintf(&b, "• %s: %s", w.name, pct(w.percent))
			note := ""
			switch w.outages {
			case 0:
			case 1:
				note = tr("trouble.one", dur(w.longest))
			default:
				note = tr("trouble.many", w.outages, dur(w.longest))
			}
			if note != "" {
				b.WriteString(", " + note)
			}
			b.WriteString("\n")
			tone := notify.ToneWarn
			if w.downSince != nil {
				tone = notify.ToneCrit
			}
			row(notify.ReportRow{Name: w.name, Value: pct(w.percent), Note: note, Tone: tone})
		}
	}

	var slow []*sensorWeek
	for _, w := range d.sensors {
		if w.measured && w.latency > 0 && hasLatency(w.sensor.Type) {
			slow = append(slow, w)
		}
	}
	sort.SliceStable(slow, func(i, j int) bool { return slow[i].latency > slow[j].latency })
	if len(slow) > 3 {
		slow = slow[:3]
	}
	if len(slow) > 0 {
		section("slow")
		for _, w := range slow {
			fmt.Fprintf(&b, "• %s: %.0f ms\n", w.name, w.latency)
			row(notify.ReportRow{Name: w.name, Value: fmt.Sprintf("%.0f ms", w.latency)})
		}
	}

	if len(d.backups) > 0 {
		section("backups")
		for _, j := range d.backups {
			state := tr("backup." + j.State)
			if state == "" {
				state = j.State
			}
			fmt.Fprintf(&b, "• %s: %s", j.Name, state)
			var notes []string
			if j.LastFinished != nil {
				last := tr("backup.last", dur(d.to.Sub(*j.LastFinished)))
				b.WriteString(", " + last)
				notes = append(notes, last)
			}
			if j.Problem != "" && j.State != model.DuplicatiOK {
				problem := clip(j.Problem, 100)
				b.WriteString(" (" + problem + ")")
				notes = append(notes, problem)
			}
			b.WriteString("\n")
			row(notify.ReportRow{Name: j.Name, Value: state, Note: strings.Join(notes, ", "), Tone: backupTone(j.State)})
		}
	}

	if baseURL != "" {
		b.WriteString("\n" + tr("dashboard", baseURL) + "\n")
	}
	rep.Body = strings.TrimSpace(b.String())
	return rep
}

// lamps is the week as the dashboard's rack: one lamp per sensor, and the words
// that say what they show.
func (d data) lamps(tr func(string, ...any) string) ([]notify.Tone, string) {
	lamps := make([]notify.Tone, 0, len(d.sensors))
	count := map[notify.Tone]int{}
	for _, w := range d.sensors {
		t := notify.ToneOK
		switch {
		case w.downSince != nil:
			t = notify.ToneCrit
		case w.outages > 0:
			t = notify.ToneWarn
		case !w.measured:
			t = notify.ToneNone
		}
		lamps = append(lamps, t)
		count[t]++
	}
	var parts []string
	for _, p := range []struct {
		tone notify.Tone
		key  string
	}{
		{notify.ToneOK, "lamps.ok"},
		{notify.ToneWarn, "lamps.recovered"},
		{notify.ToneCrit, "lamps.down"},
		{notify.ToneNone, "lamps.nodata"},
	} {
		if n := count[p.tone]; n > 0 {
			parts = append(parts, tr(p.key, n))
		}
	}
	return lamps, strings.Join(parts, ", ")
}

func backupTone(state string) notify.Tone {
	switch state {
	case model.DuplicatiOK:
		return notify.ToneOK
	case model.DuplicatiWarning:
		return notify.ToneWarn
	case model.DuplicatiNever, model.DuplicatiFailed, model.DuplicatiOverdue:
		return notify.ToneCrit
	default:
		return notify.ToneNone
	}
}

// hasLatency leaves out the sensor types whose "latency" is not a response time.
func hasLatency(t model.SensorType) bool {
	switch t {
	case model.SensorHTTP, model.SensorTCP, model.SensorPing, model.SensorDNS, model.SensorTLS,
		model.SensorSSH, model.SensorSMTP, model.SensorIMAP, model.SensorUDP:
		return true
	default:
		return false
	}
}

func dur(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

func clip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func atoiOr(raw string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
		return n
	}
	return def
}
