package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// windowsByNote lists the windows with what a restore may change taken out: their
// ids, their timestamps, and the sensor's id, which is returned as its name.
func windowsByNote(t *testing.T, st *Store) map[string]model.MaintenanceWindow {
	t.Helper()
	ctx := context.Background()
	list, err := st.ListWindows(ctx)
	if err != nil {
		t.Fatalf("list windows: %v", err)
	}
	out := map[string]model.MaintenanceWindow{}
	for _, w := range list {
		key := w.Note
		if w.SensorID != 0 {
			c, err := st.GetSensor(ctx, w.SensorID)
			if err != nil {
				t.Fatalf("window %q names a sensor that is not there: %v", w.Note, err)
			}
			key += " @ " + c.Name
		}
		w.ID, w.SensorID, w.CreatedAt, w.UpdatedAt = 0, 0, time.Time{}, time.Time{}
		out[key] = w
	}
	return out
}

func TestMaintenanceWindowsAreInABackup(t *testing.T) {
	ctx := context.Background()
	f := newBackupFixture(t)
	from := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Hour)
	for _, w := range []model.MaintenanceWindow{
		{SensorID: f.sensor.ID, Kind: model.WindowOnce, StartsAt: &from, EndsAt: &to, Note: "firmware", Enabled: true},
		{Group: "LAN", Kind: model.WindowWeekly, Weekdays: []int{0, 3}, StartMin: 1380, EndMin: 60,
			Timezone: "Europe/Vienna", Note: "nightly", Enabled: false},
	} {
		if err := f.store.CreateWindow(ctx, &w); err != nil {
			t.Fatalf("create window: %v", err)
		}
	}
	want := windowsByNote(t, f.store)

	// The smaller scope: windows are configuration, not history.
	file := f.export(t, ExportOptions{Scope: BackupScopeConfig})

	fresh := newTestStore(t)
	// Sensors made here first, so that Router gets another id than it had.
	mustSensor(t, fresh, model.Sensor{Name: "Printer", Type: model.SensorTCP, Target: "10.0.0.9:9100"})
	mustSensor(t, fresh, model.Sensor{Name: "Other", Type: model.SensorPing, Target: "10.0.0.7"})
	result, err := fresh.Restore(ctx, bytes.NewReader(file), RestoreOptions{SkipSafetyCopy: true})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if result.Counts.Windows != 2 {
		t.Errorf("restored %d windows, want 2", result.Counts.Windows)
	}
	if got := windowsByNote(t, fresh); !reflect.DeepEqual(got, want) {
		t.Errorf("restored windows are\n%+v\nwant\n%+v", got, want)
	}

	// A file from before this section existed says nothing about windows.
	old := bytes.Replace(file, []byte(`"maintenance_windows"`), []byte(`"not_known_yet"`), 1)
	if _, err := fresh.Restore(ctx, bytes.NewReader(old), RestoreOptions{SkipSafetyCopy: true}); err != nil {
		t.Fatalf("restore an older file: %v", err)
	}
	if got := windowsByNote(t, fresh); !reflect.DeepEqual(got, want) {
		t.Errorf("an older file changed the windows to\n%+v", got)
	}

	// A window that never ends would silence the sensor for good.
	bad := strings.Replace(string(file), `"start_min": 1380`, `"start_min": 60`, 1)
	if bad == string(file) {
		t.Fatal("the file does not spell start_min the way this test edits it")
	}
	if _, err := fresh.Restore(ctx, strings.NewReader(bad), RestoreOptions{SkipSafetyCopy: true}); !errors.Is(err, ErrBadBackup) {
		t.Errorf("a window over all 24 hours was restored: %v", err)
	}
}

func TestRestoreBringsBackASensorsIcon(t *testing.T) {
	ctx := context.Background()
	f := newBackupFixture(t)
	file := f.export(t, ExportOptions{Scope: BackupScopeConfig})
	if _, err := f.store.DB().ExecContext(ctx, `UPDATE sensors SET icon = 'router' WHERE id = ?`, f.sensor.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Restore(ctx, bytes.NewReader(file), RestoreOptions{SkipSafetyCopy: true}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	c, err := f.store.GetSensor(ctx, f.sensor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Icon != f.sensor.Icon {
		t.Errorf("the restored icon is %q, want %q", c.Icon, f.sensor.Icon)
	}
}

// TestRestoreTranslatesTheIDsInSettings: the status page and the weekly report number
// what they show, and the numbers mean something else on another installation.
func TestRestoreTranslatesTheIDsInSettings(t *testing.T) {
	ctx := context.Background()
	f := newBackupFixture(t)
	set := func(key, value string) {
		t.Helper()
		if err := f.store.SetSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	page := func(id int64) string {
		return fmt.Sprintf(`{"history_days":90,"sections":[{"sensors":[{"id":%d,"label":"Internet"}],"title":"Home"}],"title":"Status"}`, id)
	}
	set(model.SettingStatusPage, page(f.sensor.ID))
	set(settingReportChannels, strconv.FormatInt(f.channel.ID, 10))
	file := f.export(t, ExportOptions{Scope: BackupScopeConfig})

	// Somewhere else, where the old numbers belong to other rows.
	fresh := newTestStore(t)
	mustSensor(t, fresh, model.Sensor{Name: "Printer", Type: model.SensorTCP, Target: "10.0.0.9:9100"})
	other := model.Channel{Name: "other", Type: "ntfy", Enabled: true, Config: map[string]string{"url": "https://ntfy.example.org/x"}}
	if err := fresh.CreateChannel(ctx, &other); err != nil {
		t.Fatal(err)
	}
	result, err := fresh.Restore(ctx, bytes.NewReader(file), RestoreOptions{SkipSafetyCopy: true})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if result.SelectionNotice {
		t.Error("the file says which sensor is which, and the selection was still reported as cleared")
	}
	router, err := fresh.GetSensorByName(ctx, "Router")
	if err != nil {
		t.Fatal(err)
	}
	telegram, err := fresh.GetChannelByName(ctx, "telegram")
	if err != nil {
		t.Fatal(err)
	}
	if router.ID == f.sensor.ID || telegram.ID == f.channel.ID {
		t.Fatal("the ids did not move, so this test shows nothing")
	}
	if got, want := fresh.Setting(ctx, model.SettingStatusPage, ""), page(router.ID); got != want {
		t.Errorf("status page is\n%s\nwant\n%s", got, want)
	}
	if got, want := fresh.Setting(ctx, settingReportChannels, ""), strconv.FormatInt(telegram.ID, 10); got != want {
		t.Errorf("report goes to %q, want %q", got, want)
	}

	// The same file as an older version wrote it: no ids to go by.
	old := regexp.MustCompile(`(?m)^\s*"id": \d+,\n`).ReplaceAll(file, nil)
	if bytes.Equal(old, file) {
		t.Fatal("the file does not spell ids the way this test removes them")
	}
	result, err = fresh.Restore(ctx, bytes.NewReader(old), RestoreOptions{SkipSafetyCopy: true})
	if err != nil {
		t.Fatalf("restore an older file: %v", err)
	}
	if !result.SelectionNotice {
		t.Error("the selections were cleared without saying so")
	}
	if got := fresh.Setting(ctx, model.SettingStatusPage, ""); strings.Contains(got, `"id"`) || !strings.Contains(got, `"Home"`) {
		t.Errorf("an older file left the status page as %s", got)
	}
	if got := fresh.Setting(ctx, settingReportChannels, "none"); got != "" {
		t.Errorf("an older file left the report going to %q", got)
	}
}
