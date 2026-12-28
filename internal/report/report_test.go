package report

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
	"github.com/j000k3r/probeglass/internal/store"
)

type capture struct {
	chans  []model.Channel
	body   string
	report notify.Report
	german notify.Report
}

func (c *capture) SendReport(_ context.Context, chans []model.Channel, build func(string) notify.Report) error {
	r := build("en")
	c.german = build("de")
	c.chans, c.body, c.report = chans, r.Body, r
	return nil
}

func TestReportSummarisesTheWeek(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	router := &model.Sensor{Name: "Router", Type: model.SensorPing, Target: "10.0.0.1", Interval: 60, Timeout: 5, Enabled: true}
	nas := &model.Sensor{Name: "NAS", Type: model.SensorHTTP, Target: "http://nas", Interval: 60, Timeout: 5, Enabled: true}
	for _, s := range []*model.Sensor{router, nas} {
		if err := st.CreateSensor(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 100; i++ {
		ts := now.Add(-time.Duration(i) * time.Hour)
		_ = st.InsertResult(ctx, &model.Result{SensorID: router.ID, TS: ts, Success: i != 5, LatencyMS: 2})
		_ = st.InsertResult(ctx, &model.Result{SensorID: nas.ID, TS: ts, Success: i > 1, LatencyMS: 300})
	}
	id, _ := st.OpenIncident(ctx, router.ID, now.Add(-5*time.Hour), "timeout")
	_ = st.CloseIncident(ctx, id, now.Add(-4*time.Hour-30*time.Minute))
	_, _ = st.OpenIncident(ctx, nas.ID, now.Add(-90*time.Minute), "connection refused")

	ch := &model.Channel{Name: "mail", Type: "email", Config: map[string]string{}}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	got := &capture{}
	m := New(st, got, "http://pg.local", log)
	if err := m.Send(ctx, []int64{ch.ID}); err != nil {
		t.Fatal(err)
	}
	if len(got.chans) != 1 || !strings.HasSuffix(got.report.Headline, "% up this week.") {
		t.Fatalf("headline %q, channels %v", got.report.Headline, got.chans)
	}
	for _, want := range []string{
		"across 2 sensors, 2 outages",
		"Down right now:\n• NAS, for 1h 30m: connection refused",
		"Most trouble:\n• NAS:",
		"• Router: 99.",
		"1 outage of 30m",
		"Slowest on average:\n• NAS: 3",
		"Dashboard: http://pg.local",
	} {
		if !strings.Contains(got.body, want) {
			t.Errorf("report lacks %q:\n%s", want, got.body)
		}
	}
	for _, want := range []string{
		"verfügbar über 2 Sensoren, 2 Ausfälle",
		"Gerade ausgefallen:\n• NAS, seit 1h 30m: connection refused",
		"1 Ausfall, 30m",
		"Im Schnitt am langsamsten:",
	} {
		if !strings.Contains(got.german.Body, want) {
			t.Errorf("the German report lacks %q:\n%s", want, got.german.Body)
		}
	}
	r := got.report
	if len(r.Lamps) != 2 || r.LampText != "1 recovered from one, 1 down now" {
		t.Errorf("lamps %v, %q", r.Lamps, r.LampText)
	}
	if len(r.Sections) != 3 {
		t.Fatalf("sections = %+v", r.Sections)
	}
	if want := (notify.ReportRow{Name: "NAS", Value: "for 1h 30m", Note: "connection refused", Tone: notify.ToneCrit}); r.Sections[0].Rows[0] != want {
		t.Errorf("first row = %+v, want %+v", r.Sections[0].Rows[0], want)
	}
	if err := m.Send(ctx, nil); err == nil {
		t.Error("sending to no channel succeeded")
	}
}

func TestNextAndValidate(t *testing.T) {
	loc := time.UTC
	mon8 := Config{Weekday: 1, Hour: 8}
	// Monday 2026-12-07 07:00 → today 08:00; 09:00 → next Monday.
	if got := Next(mon8, time.Date(2026, 12, 7, 7, 0, 0, 0, loc)); !got.Equal(time.Date(2026, 12, 7, 8, 0, 0, 0, loc)) {
		t.Errorf("next = %v", got)
	}
	if got := Next(mon8, time.Date(2026, 12, 7, 9, 0, 0, 0, loc)); !got.Equal(time.Date(2026, 12, 14, 8, 0, 0, 0, loc)) {
		t.Errorf("next = %v", got)
	}
	if (Config{Enabled: true, Weekday: 1, Hour: 8}).Validate() == nil {
		t.Error("an enabled report without channels was accepted")
	}
	if (Config{Weekday: 7}).Validate() == nil || (Config{Hour: 24}).Validate() == nil {
		t.Error("an out-of-range schedule was accepted")
	}
}
