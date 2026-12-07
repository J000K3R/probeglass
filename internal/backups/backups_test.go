package backups

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/store"
)

func TestNextFindsTheFollowingSlot(t *testing.T) {
	loc := time.FixedZone("test", 3600)
	wed := time.Date(2026, 12, 9, 10, 30, 0, 0, loc) // a Wednesday
	cases := []struct {
		cfg  Config
		want time.Time
	}{
		{Config{Schedule: ScheduleDaily, Hour: 3}, time.Date(2026, 12, 10, 3, 0, 0, 0, loc)},
		{Config{Schedule: ScheduleDaily, Hour: 11}, time.Date(2026, 12, 9, 11, 0, 0, 0, loc)},
		{Config{Schedule: ScheduleWeekly, Hour: 3, Weekday: 0}, time.Date(2026, 12, 13, 3, 0, 0, 0, loc)},
		{Config{Schedule: ScheduleWeekly, Hour: 11, Weekday: 3}, time.Date(2026, 12, 9, 11, 0, 0, 0, loc)},
		{Config{Schedule: ScheduleWeekly, Hour: 10, Weekday: 3}, time.Date(2026, 12, 16, 10, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		got, on := Next(c.cfg, wed)
		if !on || !got.Equal(c.want) {
			t.Errorf("Next(%+v) = %v, %v; want %v", c.cfg, got, on, c.want)
		}
	}
	if _, on := Next(Config{Schedule: ScheduleOff}, wed); on {
		t.Error("an off schedule has a next run")
	}
}

func TestValidateRefusesNonsense(t *testing.T) {
	good := DefaultConfig()
	if err := good.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	for _, bad := range []func(*Config){
		func(c *Config) { c.Schedule = "hourly" },
		func(c *Config) { c.Hour = 24 },
		func(c *Config) { c.Weekday = 7 },
		func(c *Config) { c.Keep = 0 },
		func(c *Config) { c.Keep = MaxKeep + 1 },
		func(c *Config) { c.Scope = "everything" },
		func(c *Config) { c.Days = -1 },
	} {
		c := good
		bad(&c)
		if c.Validate() == nil {
			t.Errorf("%+v passed validation", c)
		}
	}
}

func newManager(t *testing.T) (*Manager, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(dir, "test.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, filepath.Join(dir, "backups"), log), st
}

func TestRunKeepsOnlyTheNewestScheduledFiles(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	cfg := DefaultConfig()
	cfg.Keep = 2

	manual, err := m.Run(ctx, cfg, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		clock = clock.Add(24 * time.Hour)
		if _, err := m.Run(ctx, cfg, true, "test"); err != nil {
			t.Fatal(err)
		}
	}
	files, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("want 2 scheduled + 1 manual, got %d: %+v", len(files), files)
	}
	if !files[0].Auto || !files[0].Created.Equal(clock) {
		t.Errorf("newest first: got %+v", files[0])
	}
	if files[2].Name != manual.Name {
		t.Errorf("the hand-made backup was pruned: %+v", files)
	}
	info, err := os.Stat(filepath.Join(m.Dir(), manual.Name))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v, want 0600", info.Mode().Perm())
	}
}

func TestNamesOutsideTheHistoryAreRefused(t *testing.T) {
	m, _ := newManager(t)
	if err := os.MkdirAll(m.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(m.Dir()), "secret.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../secret.json",
		"..%2Fsecret.json",
		"probeglass-auto-20261201-030000-config.json/../../secret.json",
		"probeglass-auto-20261201-030000-config.json", // well formed, but absent
		"",
	} {
		if _, err := m.Open(name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q) = %v, want ErrNotFound", name, err)
		}
		if err := m.Delete(name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Delete(%q) = %v, want ErrNotFound", name, err)
		}
	}
}

func TestConfigRoundTripsThroughTheSettings(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	want := Config{Schedule: ScheduleWeekly, Hour: 4, Weekday: 6, Keep: 12, Scope: store.BackupScopeHistory, Days: 90}
	if err := m.SaveConfig(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got := m.LoadConfig(ctx); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if err := m.SaveConfig(ctx, Config{Schedule: "never"}); err == nil {
		t.Error("an invalid schedule was saved")
	}
}
