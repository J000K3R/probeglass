package store

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

type rollupRow struct{ samples, ok, excused int }

func readRollup(t *testing.T, st *Store, table string, sensorID int64, bucket string) rollupRow {
	t.Helper()
	var r rollupRow
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT samples, ok, excused_samples FROM `+table+` WHERE sensor_id = ? AND bucket = ?`,
		sensorID, bucket).Scan(&r.samples, &r.ok, &r.excused); err != nil {
		t.Fatalf("read %s %s: %v", table, bucket, err)
	}
	return r
}

// fillDay stores one probe every ten minutes for a day: 144 of them. The first
// twelve hours fail and the rest succeed, so a day that loses its beginning
// reads as a better day than it was.
func fillDay(t *testing.T, st *Store, sensorID int64, day time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := st.InTx(ctx, func(tx *Tx) error {
		for i := 0; i < 144; i++ {
			r := model.Result{SensorID: sensorID, TS: day.Add(time.Duration(i) * 10 * time.Minute), Success: i >= 72, LatencyMS: 10}
			if err := tx.InsertResult(ctx, &r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

// TestRollupsKeepEveryProbeWhileRawRowsExpire runs the maintenance pass the way
// the daemon does, once an hour, while a day leaves raw retention. The pass used
// to delete the raw rows of a day bit by bit and rewrite its rollup from what was
// left, until the day held nothing but the end of its last hour.
func TestRollupsKeepEveryProbeWhileRawRowsExpire(t *testing.T) {
	day := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		raw  time.Duration
		typ  model.SensorType
	}{
		{"default retention", 7 * 24 * time.Hour, model.SensorHTTP},
		{"raw retention shorter than a day", time.Hour, model.SensorHTTP},
		{"speed test, kept as long as the hourly rollups", time.Hour, model.SensorSpeedtest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := newTestStore(t)
			hourly := 9 * 24 * time.Hour
			st.SetRetention(tc.raw, hourly)
			c := mustSensor(t, st, model.Sensor{Name: "s", Type: tc.typ, Target: "https://example.org"})
			fillDay(t, st, c.ID, day)

			// Twenty-five minutes past each hour, so every pass meets the retention
			// edge in the middle of an hour.
			first := day.Add(24*time.Hour + 25*time.Minute)
			for now := first; now.Before(day.Add(hourly + 72*time.Hour)); now = now.Add(time.Hour) {
				if err := st.Maintain(ctx, now); err != nil {
					t.Fatalf("maintain at %s: %v", now, err)
				}
				if got, want := readRollup(t, st, "results_daily", c.ID, "2026-10-08"), (rollupRow{144, 72, 0}); got != want {
					t.Fatalf("at %s the day reads %+v, want %+v", now, got, want)
				}
				if now.Before(day.Add(hourly)) {
					if got, want := readRollup(t, st, "results_hourly", c.ID, "2026-10-08T13:00:00.000000000Z"), (rollupRow{6, 6, 0}); got != want {
						t.Fatalf("at %s the hour reads %+v, want %+v", now, got, want)
					}
				}
			}

			var left int
			if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM results`).Scan(&left); err != nil {
				t.Fatalf("count raw: %v", err)
			}
			if left != 0 {
				t.Errorf("%d raw rows outlived their retention", left)
			}
		})
	}
}

// TestAPartlyPrunedDayDoesNotReplaceItsRollup is the first pass after an update:
// the older version has already pruned half of the day, and its rollup is whole.
func TestAPartlyPrunedDayDoesNotReplaceItsRollup(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	c := mustSensor(t, st, model.Sensor{Name: "s", Type: model.SensorHTTP, Target: "https://example.org"})
	day := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	fillDay(t, st, c.ID, day)
	if err := st.Maintain(ctx, day.Add(25*time.Hour)); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM results WHERE ts < ?`, fmtTime(day.Add(13*time.Hour+30*time.Minute))); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if err := st.Maintain(ctx, day.Add(26*time.Hour)); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if got, want := readRollup(t, st, "results_daily", c.ID, "2026-10-08"), (rollupRow{144, 72, 0}); got != want {
		t.Errorf("the day reads %+v, want %+v", got, want)
	}
	if got, want := readRollup(t, st, "results_hourly", c.ID, "2026-10-08T13:00:00.000000000Z"), (rollupRow{6, 6, 0}); got != want {
		t.Errorf("the hour reads %+v, want %+v", got, want)
	}
}

// TestRepairDailyRollups checks what the migration does to a database an older
// version has worked on: a day is rebuilt only where the hours know more.
func TestRepairDailyRollups(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	c := mustSensor(t, st, model.Sensor{Name: "s", Type: model.SensorHTTP, Target: "https://example.org"})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const daily = `INSERT INTO results_daily (sensor_id, bucket, samples, ok, excused_samples) VALUES (?,?,?,?,0)`
	const hourly = `INSERT INTO results_hourly (sensor_id, bucket, samples, ok, excused_samples) VALUES (?,?,?,?,?)`
	exec(daily, c.ID, "2026-10-07", 35, 35) // cut short, and too old for hourly rows
	exec(daily, c.ID, "2026-10-08", 35, 35) // cut short
	exec(daily, c.ID, "2026-10-09", 90, 80) // whole, with one hour already expired
	exec(hourly, c.ID, "2026-10-08T00:00:00.000000000Z", 35, 0, 5)
	exec(hourly, c.ID, "2026-10-08T23:00:00.000000000Z", 35, 35, 0)
	exec(hourly, c.ID, "2026-10-09T23:00:00.000000000Z", 60, 60, 0)

	// As if the database had been closed by the version before the repair.
	exec(`DELETE FROM schema_migrations WHERE version >= 23`)
	exec(`ALTER TABLE results DROP COLUMN manual`) // added by 24
	if err := st.migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for bucket, want := range map[string]rollupRow{
		"2026-10-07": {35, 35, 0},
		"2026-10-08": {70, 35, 5},
		"2026-10-09": {90, 80, 0},
	} {
		if got := readRollup(t, st, "results_daily", c.ID, bucket); got != want {
			t.Errorf("%s reads %+v, want %+v", bucket, got, want)
		}
	}
}

// TestRestoreRepairsDailyRollups: a backup written by an older version brings its
// short days along, and the hours in the same file mend them.
func TestRestoreRepairsDailyRollups(t *testing.T) {
	ctx := context.Background()
	f := newBackupFixture(t)
	bucket := f.sampleHour.Format("2006-01-02")
	if _, err := f.store.DB().ExecContext(ctx,
		`INSERT OR REPLACE INTO results_daily (sensor_id, bucket, samples, ok) VALUES (?,?,5,5)`,
		f.sensor.ID, bucket); err != nil {
		t.Fatalf("shorten the day: %v", err)
	}
	file := f.export(t, ExportOptions{Scope: BackupScopeHistory, Days: 30})

	fresh := newTestStore(t)
	if _, err := fresh.Restore(ctx, bytes.NewReader(file), RestoreOptions{SkipSafetyCopy: true}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	c, err := fresh.GetSensorByName(ctx, f.sensor.Name)
	if err != nil {
		t.Fatalf("sensor: %v", err)
	}
	if got, want := readRollup(t, fresh, "results_daily", c.ID, bucket), (rollupRow{f.probes, f.probes - f.failures, 0}); got != want {
		t.Errorf("the restored day reads %+v, want %+v", got, want)
	}
}

// TestABackupCarriesExcusedProbes: failures inside a maintenance window must not
// count against a sensor once its history has been through a backup.
func TestABackupCarriesExcusedProbes(t *testing.T) {
	ctx := context.Background()
	f := newBackupFixture(t)
	// The fixture's failures, and one probe that succeeded, belong to a window.
	bucket := f.sampleHour.Format("2006-01-02")
	if _, err := f.store.DB().ExecContext(ctx,
		`UPDATE results_hourly SET excused_samples = ?, excused_ok = 1 WHERE sensor_id = ?`,
		f.failures+1, f.sensor.ID); err != nil {
		t.Fatalf("excuse the hour: %v", err)
	}
	if _, err := f.store.DB().ExecContext(ctx, `
		INSERT OR REPLACE INTO results_daily (sensor_id, bucket, samples, ok, excused_samples, excused_ok)
		VALUES (?,?,?,?,?,1)`,
		f.sensor.ID, bucket, f.probes, f.probes-f.failures, f.failures+1); err != nil {
		t.Fatalf("excuse the day: %v", err)
	}
	before := f.uptime(t, f.store)
	if before.Excused != f.failures+1 || before.Percent != 100 {
		t.Fatalf("the fixture reads %+v before the backup", before)
	}

	fresh := newTestStore(t)
	fresh.SetRetention(2*time.Hour, 48*time.Hour)
	file := f.export(t, ExportOptions{Scope: BackupScopeHistory, Days: 30})
	if _, err := fresh.Restore(ctx, bytes.NewReader(file), RestoreOptions{SkipSafetyCopy: true}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if after := f.uptime(t, fresh); after != before {
		t.Errorf("after the restore the hours read %+v, before it %+v", after, before)
	}
	c, err := fresh.GetSensorByName(ctx, f.sensor.Name)
	if err != nil {
		t.Fatalf("sensor: %v", err)
	}
	if got, want := readRollup(t, fresh, "results_daily", c.ID, bucket), (rollupRow{f.probes, f.probes - f.failures, f.failures + 1}); got != want {
		t.Errorf("the restored day reads %+v, want %+v", got, want)
	}
}
