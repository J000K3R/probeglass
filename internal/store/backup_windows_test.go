package store

import (
	"bytes"
	"context"
	"errors"
	"reflect"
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
