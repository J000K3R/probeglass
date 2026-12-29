package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// granularity selects which table answers a query.
type granularity int

const (
	granRaw granularity = iota
	granHourly
	granDaily
)

// SetRetention configures the raw and hourly retention windows. It must be
// called before queries run so that the resolution picked for a window matches
// the data that is actually still stored.
func (s *Store) SetRetention(raw, hourly time.Duration) {
	if raw > 0 {
		s.rawRetention = raw
	}
	if hourly > 0 {
		s.hourlyRetention = hourly
	}
}

// Retention reports the configured retention windows.
func (s *Store) Retention() (raw, hourly time.Duration) {
	return s.rawRetention, s.hourlyRetention
}

func (s *Store) granularityFor(window time.Duration) granularity {
	switch {
	case window <= s.rawRetention:
		return granRaw
	case window <= s.hourlyRetention:
		return granHourly
	default:
		return granDaily
	}
}

// table returns the source table and its timestamp column for a granularity.
func (g granularity) table() (table, timeCol string) {
	switch g {
	case granHourly:
		return "results_hourly", "bucket"
	case granDaily:
		return "results_daily", "bucket"
	default:
		return "results", "ts"
	}
}

// InsertResult stores one probe outcome.
func (s *Store) InsertResult(ctx context.Context, r *model.Result) error {
	return insertResult(ctx, s.db, r)
}

// insertResult is the shared implementation behind InsertResult and Tx.
func insertResult(ctx context.Context, ex execer, r *model.Result) error {
	res, err := ex.ExecContext(ctx, `
		INSERT INTO results (sensor_id, ts, ok, latency_ms, status_code, message, excused, metrics, manual)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		r.SensorID, fmtTime(r.TS), boolInt(r.Success), r.LatencyMS, r.StatusCode, r.Message,
		boolInt(r.Excused), encodeMetrics(r.Metrics), boolInt(r.Manual))
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

const resultColumns = `id, sensor_id, ts, ok, latency_ms, status_code, message, excused, metrics, manual`

// encodeMetrics stores a metrics map as JSON, and no metrics as an empty string.
func encodeMetrics(m map[string]float64) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// decodeMetrics is encodeMetrics backwards; a value it cannot read is no metrics.
func decodeMetrics(raw string) map[string]float64 {
	if raw == "" {
		return nil
	}
	var m map[string]float64
	if json.Unmarshal([]byte(raw), &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}

func scanResult(sc rowScanner) (model.Result, error) {
	var (
		r       model.Result
		ts      string
		ok      int
		code    int
		excused int
		metrics string
		manual  int
	)
	if err := sc.Scan(&r.ID, &r.SensorID, &ts, &ok, &r.LatencyMS, &code, &r.Message, &excused, &metrics, &manual); err != nil {
		return r, err
	}
	r.TS = parseTime(ts)
	r.Success = ok != 0
	r.StatusCode = code
	r.Excused = excused != 0
	r.Metrics = decodeMetrics(metrics)
	r.Manual = manual != 0
	return r, nil
}

// RecentResults returns the newest results for a sensor, oldest first.
func (s *Store) RecentResults(ctx context.Context, sensorID int64, limit int) ([]model.Result, error) {
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+resultColumns+` FROM results WHERE sensor_id = ?
		 ORDER BY ts DESC LIMIT ?`, sensorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.Result{}
	for rows.Next() {
		r, err := scanResult(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Reverse into chronological order for direct charting.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// LastResult returns the most recent result for a sensor, or nil when none
// exists. Used at startup to resume the previous status without re-alerting.
func (s *Store) LastResult(ctx context.Context, sensorID int64) (*model.Result, error) {
	r, err := scanResult(s.db.QueryRowContext(ctx,
		`SELECT `+resultColumns+` FROM results WHERE sensor_id = ?
		 ORDER BY ts DESC LIMIT 1`, sensorID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// LastResults returns the newest N results per sensor in one query, for the
// dashboard sparklines. The inner query is windowed per sensor so the result
// stays small no matter how many probes are stored.
func (s *Store) LastResults(ctx context.Context, perSensor int) (map[int64][]model.Result, error) {
	if perSensor <= 0 || perSensor > 500 {
		perSensor = 40
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+resultColumns+` FROM (
			SELECT `+resultColumns+`,
			       ROW_NUMBER() OVER (PARTITION BY sensor_id ORDER BY ts DESC) AS rn
			FROM results
		) WHERE rn <= ? ORDER BY sensor_id, ts ASC`, perSensor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[int64][]model.Result{}
	for rows.Next() {
		r, err := scanResult(rows)
		if err != nil {
			return nil, err
		}
		out[r.SensorID] = append(out[r.SensorID], r)
	}
	return out, rows.Err()
}

// TrailingFailures reports how many probes failed in the unbroken run at the
// end of a sensor's history, when that run started, and when the sensor last
// succeeded. The scheduler uses it to rebuild its state after a restart, so an
// outage that began while ProbeGlass was down is neither lost nor invented. Probes
// run by hand are left out: they did not count when they were made.
func (s *Store) TrailingFailures(ctx context.Context, sensorID int64, limit int) (count int, firstFailure, lastSuccess time.Time, err error) {
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, ok FROM results WHERE sensor_id = ? AND manual = 0
		 ORDER BY ts DESC LIMIT ?`, sensorID, limit)
	if err != nil {
		return 0, time.Time{}, time.Time{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ts string
			ok int
		)
		if err := rows.Scan(&ts, &ok); err != nil {
			return 0, time.Time{}, time.Time{}, err
		}
		if ok != 0 {
			if lastSuccess.IsZero() {
				lastSuccess = parseTime(ts)
			}
			break
		}
		count++
		firstFailure = parseTime(ts)
	}
	return count, firstFailure, lastSuccess, rows.Err()
}

// ---------------------------------------------------------------------------
// aggregation
// ---------------------------------------------------------------------------

// UptimeStats is one sensor's or one installation's record over a window.
type UptimeStats struct {
	Total int `json:"total"` // probes observed, maintenance excluded
	OK    int `json:"ok"`    // successful probes, maintenance excluded
	Down  int `json:"down"`  // failed probes, maintenance excluded
	// Excused is how many probes were left out of the three above because they
	// landed inside a maintenance window. It is reported rather than merely
	// subtracted so the dashboard can say so: a figure that quietly ignores a
	// third of the probes is a figure that looks wrong to anybody who was there.
	Excused int     `json:"excused"`
	Percent float64 `json:"percent"` // OK / Total * 100, 100 when Total is 0
	Latency float64 `json:"latency_ms"`
}

// buildStats turns the five counts a query returns into a figure.
//
// The subtraction of the maintenance samples is the whole of the feature, and it
// subtracts from both sides. A sample inside a window is a sample nobody asked
// about: it leaves the denominator, and if it happened to succeed — the box came
// back early — it leaves the numerator too. Taking it out of the denominator alone
// would leave those successes counted and nothing to count them against, which
// reads as an uptime above 100%.
//
// Latency is deliberately left alone. It is computed over the successful probes in
// the numerator, and a window says nothing about how fast the ones outside it were.
func buildStats(total, ok, excused, excusedOK int, latencySum float64) UptimeStats {
	total -= excused
	ok -= excusedOK
	if total < 0 {
		// Only reachable if a window was declared over samples that were written
		// before it existed and before the rollup ran, in a database whose rows
		// disagree with its own counters. Clamped rather than reported, because the
		// alternative is a percentage below zero on a card, and the repair is the
		// next rollup either way.
		total = 0
	}
	if ok < 0 {
		ok = 0
	}
	st := UptimeStats{Total: total, OK: ok, Down: total - ok, Excused: excused}
	if total > 0 {
		st.Percent = float64(ok) / float64(total) * 100
	} else if excused > 0 {
		// Every probe in the window was inside a maintenance window. There is no
		// measurement to report and saying 100% would be a claim; the dashboard
		// draws these as "maintenance" rather than as a figure.
		st.Percent = 100
	} else {
		st.Percent = 100
	}
	if ok > 0 {
		st.Latency = latencySum / float64(ok)
	}
	return st
}

// Uptime aggregates one sensor over [from, to).
func (s *Store) Uptime(ctx context.Context, sensorID int64, from, to time.Time) (UptimeStats, error) {
	g := s.granularityFor(to.Sub(from))
	table, timeCol := g.table()
	q := `SELECT COUNT(*), COALESCE(SUM(ok),0), COALESCE(SUM(latency_ms),0),
	             COALESCE(SUM(excused),0), COALESCE(SUM(excused * ok),0)
	      FROM ` + table + ` WHERE sensor_id = ? AND ` + timeCol + ` >= ? AND ` + timeCol + ` < ?`
	if g != granRaw {
		q = `SELECT COALESCE(SUM(samples),0), COALESCE(SUM(ok),0), COALESCE(SUM(latency_sum),0),
		             COALESCE(SUM(excused_samples),0), COALESCE(SUM(excused_ok),0)
		     FROM ` + table + ` WHERE sensor_id = ? AND ` + timeCol + ` >= ? AND ` + timeCol + ` < ?`
	}
	var total, ok, excused, excusedOK int
	var latSum float64
	if err := s.db.QueryRowContext(ctx, q, sensorID, fmtTime(from), fmtTime(to)).
		Scan(&total, &ok, &latSum, &excused, &excusedOK); err != nil {
		return UptimeStats{}, err
	}
	return buildStats(total, ok, excused, excusedOK, latSum), nil
}

// UptimeBySensor aggregates every sensor over [from, to) in a single query.
func (s *Store) UptimeBySensor(ctx context.Context, from, to time.Time) (map[int64]UptimeStats, error) {
	table, timeCol := s.granularityFor(to.Sub(from)).table()
	sel := `COUNT(*), COALESCE(SUM(ok),0), COALESCE(SUM(latency_ms),0),
	        COALESCE(SUM(excused),0), COALESCE(SUM(excused * ok),0)`
	if s.granularityFor(to.Sub(from)) != granRaw {
		sel = `COALESCE(SUM(samples),0), COALESCE(SUM(ok),0), COALESCE(SUM(latency_sum),0),
		       COALESCE(SUM(excused_samples),0), COALESCE(SUM(excused_ok),0)`
	}
	q := `SELECT sensor_id, ` + sel + ` FROM ` + table + `
	      WHERE ` + timeCol + ` >= ? GROUP BY sensor_id`

	rows, err := s.db.QueryContext(ctx, q, fmtTime(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[int64]UptimeStats{}
	for rows.Next() {
		var (
			id                 int64
			total, ok          int
			excused, excusedOK int
			latSum             float64
		)
		if err := rows.Scan(&id, &total, &ok, &latSum, &excused, &excusedOK); err != nil {
			return nil, err
		}
		out[id] = buildStats(total, ok, excused, excusedOK, latSum)
	}
	return out, rows.Err()
}

// SummarySeries is the whole installation bucketed by the hour over [from, to),
// oldest first, for the small curves in the dashboard header.
//
// It reads the hourly rollup rather than the raw table, which is a deliberate
// exception to granularityFor: a day is wanted here as about twenty-four points,
// and the rollup is already that shape. Asking the raw table for a day and
// folding it in Go would do a thousand times the work for the same picture — and
// the picture would grow with how often the probes run.
//
// The consequence, which is worth knowing: the newest hour is missing until the
// rollup has run for it. The curve therefore ends at the last completed hour,
// while the figure beside it counts right up to now. A curve is a shape, not a
// reading; the number is the reading.
func (s *Store) SummarySeries(ctx context.Context, from, to time.Time) ([]model.SummaryPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket, COALESCE(SUM(samples),0), COALESCE(SUM(ok),0), COALESCE(SUM(latency_sum),0),
		       COALESCE(SUM(excused_samples),0), COALESCE(SUM(excused_ok),0)
		FROM results_hourly
		WHERE bucket >= ? AND bucket < ? GROUP BY bucket ORDER BY bucket`,
		fmtTime(from), fmtTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.SummaryPoint{}
	for rows.Next() {
		var (
			bucket             string
			total, ok          int
			excused, excusedOK int
			latSum             float64
		)
		if err := rows.Scan(&bucket, &total, &ok, &latSum, &excused, &excusedOK); err != nil {
			return nil, err
		}
		// The point carries the counted probes and the maintenance count; the
		// percentage is worked out the same way buildStats does it, because a
		// curve whose points disagree with the figure beside it is worse than no
		// curve at all.
		point := model.SummaryPoint{TS: parseBucket(bucket), Probes: total - excused, Excused: excused}
		if counted := total - excused; counted > 0 {
			point.Uptime = float64(ok-excusedOK) / float64(counted) * 100
		}
		if ok > 0 {
			point.Latency = latSum / float64(ok)
		}
		out = append(out, point)
	}
	return out, rows.Err()
}

// Samples returns the time buckets that answer a window, using exactly one
// resolution so that no probe is counted twice.
func (s *Store) Samples(ctx context.Context, sensorID int64, from, to time.Time) ([]model.Sample, error) {
	switch s.granularityFor(to.Sub(from)) {
	case granRaw:
		return s.rawSamples(ctx, sensorID, from, to)
	case granHourly:
		return s.bucketSamples(ctx, "results_hourly", sensorID, from, to)
	default:
		return s.bucketSamples(ctx, "results_daily", sensorID, from, to)
	}
}

func (s *Store) rawSamples(ctx context.Context, sensorID int64, from, to time.Time) ([]model.Sample, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, ok, latency_ms, excused FROM results
		WHERE sensor_id = ? AND ts >= ? AND ts < ? ORDER BY ts`, sensorID, fmtTime(from), fmtTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.Sample{}
	for rows.Next() {
		var (
			ts      string
			ok      int
			lat     float64
			excused int
		)
		if err := rows.Scan(&ts, &ok, &lat, &excused); err != nil {
			return nil, err
		}
		out = append(out, model.Sample{
			TS:       parseTime(ts),
			OK:       ok,
			Total:    1,
			LatencyS: lat * float64(ok),
			LatMin:   lat,
			LatMax:   lat,
			// One raw row is one probe, so both counters are 0 or 1, and an
			// excused probe that succeeded counts in both.
			Excused:   excused,
			ExcusedOK: excused * ok,
		})
	}
	return out, rows.Err()
}

func (s *Store) bucketSamples(ctx context.Context, table string, sensorID int64, from, to time.Time) ([]model.Sample, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket, samples, ok, latency_sum, latency_min, latency_max, excused_samples, excused_ok FROM `+table+`
		WHERE sensor_id = ? AND bucket >= ? AND bucket < ? ORDER BY bucket`,
		sensorID, fmtTime(from), fmtTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.Sample{}
	for rows.Next() {
		var (
			bucket string
			sm     model.Sample
		)
		if err := rows.Scan(&bucket, &sm.Total, &sm.OK, &sm.LatencyS, &sm.LatMin, &sm.LatMax,
			&sm.Excused, &sm.ExcusedOK); err != nil {
			return nil, err
		}
		sm.TS = parseBucket(bucket)
		out = append(out, sm)
	}
	return out, rows.Err()
}

// parseBucket accepts both the hourly and the daily key layout.
func parseBucket(s string) time.Time {
	if t, err := time.Parse(timeFormat, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(dayFormat, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// Series buckets a window into exactly n slots. Slots without data come back
// with Total == 0 so the UI can render an explicit gap instead of a fake zero.
func (s *Store) Series(ctx context.Context, sensorID int64, from, to time.Time, n int) ([]model.SeriesPoint, error) {
	n = clampSeriesPoints(n)
	if span := to.Sub(from); span <= 0 {
		return nil, fmt.Errorf("invalid window: %s", span)
	}

	samples, err := s.Samples(ctx, sensorID, from, to)
	if err != nil {
		return nil, err
	}
	return bucketPoints(samples, from, to, n), nil
}

// SeriesBySensor answers the same question for many sensors in one pass.
//
// The public status page draws a window for every service it publishes, and
// asking Series per service would turn one page view into one query per sensor.
// The rows are read once, grouped in memory, and bucketed by the same code the
// single-sensor query uses, so the two can never disagree about a bucket.
func (s *Store) SeriesBySensor(ctx context.Context, sensorIDs []int64, from, to time.Time, n int) (map[int64][]model.SeriesPoint, error) {
	n = clampSeriesPoints(n)
	span := to.Sub(from)
	if span <= 0 {
		return nil, fmt.Errorf("invalid window: %s", span)
	}
	out := make(map[int64][]model.SeriesPoint, len(sensorIDs))
	if len(sensorIDs) == 0 {
		return out, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(sensorIDs)), ",")
	args := make([]any, 0, len(sensorIDs)+2)
	for _, id := range sensorIDs {
		args = append(args, id)
	}
	args = append(args, fmtTime(from), fmtTime(to))

	g := s.granularityFor(span)
	table, timeCol := g.table()
	var query string
	if g == granRaw {
		query = `SELECT sensor_id, ts, ok, latency_ms, excused FROM results
			WHERE sensor_id IN (` + placeholders + `) AND ts >= ? AND ts < ?
			ORDER BY sensor_id, ts`
	} else {
		query = `SELECT sensor_id, ` + timeCol + `, samples, ok, latency_sum, latency_min,
			latency_max, excused_samples, excused_ok FROM ` + table + `
			WHERE sensor_id IN (` + placeholders + `) AND ` + timeCol + ` >= ? AND ` + timeCol + ` < ?
			ORDER BY sensor_id, ` + timeCol
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	samples := make(map[int64][]model.Sample, len(sensorIDs))
	for rows.Next() {
		var (
			id   int64
			key  string
			sm   model.Sample
			lat  float64
			code int
		)
		if g == granRaw {
			if err := rows.Scan(&id, &key, &code, &lat, &sm.Excused); err != nil {
				return nil, err
			}
			sm.TS = parseTime(key)
			sm.OK = code
			sm.Total = 1
			sm.LatencyS = lat * float64(code)
			sm.LatMin, sm.LatMax = lat, lat
			sm.ExcusedOK = sm.Excused * code
		} else {
			if err := rows.Scan(&id, &key, &sm.Total, &sm.OK, &sm.LatencyS,
				&sm.LatMin, &sm.LatMax, &sm.Excused, &sm.ExcusedOK); err != nil {
				return nil, err
			}
			sm.TS = parseBucket(key)
		}
		samples[id] = append(samples[id], sm)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Every requested sensor gets a series, including one with no probes at all:
	// the page wants its gaps, not a missing key.
	for _, id := range sensorIDs {
		out[id] = bucketPoints(samples[id], from, to, n)
	}
	return out, nil
}

func clampSeriesPoints(n int) int {
	if n < 1 {
		return 1
	}
	if n > 2000 {
		return 2000
	}
	return n
}

// bucketPoints folds samples into exactly n uniform slots. A slot without data
// comes back with Total == 0, so a gap is drawn as a gap rather than a zero.
func bucketPoints(samples []model.Sample, from, to time.Time, n int) []model.SeriesPoint {
	span := to.Sub(from)
	type acc struct {
		ok, total    int
		excused, mOK int
		latSum       float64
		min, max     float64
		hasData      bool
	}
	slots := make([]acc, n)
	width := span / time.Duration(n)

	for _, sm := range samples {
		idx := int(sm.TS.Sub(from) / width)
		if idx < 0 {
			idx = 0
		}
		if idx >= n {
			idx = n - 1
		}
		a := &slots[idx]
		a.hasData = true
		// The maintenance probes are tallied separately rather than dropped here:
		// the slot has to know both what was counted and what was left out, because
		// a bar that is entirely inside a window is not the same as a bar with
		// nothing in it, and only one of the two should be drawn as a gap.
		a.ok += sm.OK
		a.total += sm.Total
		a.excused += sm.Excused
		a.mOK += sm.ExcusedOK
		a.latSum += sm.LatencyS
		if sm.LatMin > 0 && (a.min == 0 || sm.LatMin < a.min) {
			a.min = sm.LatMin
		}
		if sm.LatMax > a.max {
			a.max = sm.LatMax
		}
	}

	out := make([]model.SeriesPoint, n)
	for i, a := range slots {
		counted := a.total - a.excused
		p := model.SeriesPoint{
			TS:      from.Add(time.Duration(i) * width),
			Total:   counted,
			OK:      a.ok - a.mOK,
			Excused: a.excused,
		}
		if a.hasData {
			p.AvgMS = a.latSum / float64(maxInt(a.total, 1))
			p.MinMS = a.min
			p.MaxMS = a.max
			if counted > 0 {
				p.UptimePC = float64(a.ok-a.mOK) / float64(counted) * 100
			} else {
				p.UptimePC = 100
			}
		}
		out[i] = p
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---------------------------------------------------------------------------
// maintenance: rollups and retention
// ---------------------------------------------------------------------------

// Maintain folds raw results into the hourly and daily rollups and then drops
// data that is past its retention. It is idempotent: rollup writes replace the
// bucket contents instead of adding to them, so re-running it is harmless.
func (s *Store) Maintain(ctx context.Context, now time.Time) error {
	hourCutoff := now.UTC().Truncate(time.Hour)
	dayCutoff := now.UTC().Truncate(24 * time.Hour)

	if err := s.rollup(ctx, "results_hourly", "substr(ts,1,13) || ':00:00.000000000Z'", hourCutoff); err != nil {
		return fmt.Errorf("hourly rollup: %w", err)
	}
	if err := s.rollup(ctx, "results_daily", "substr(ts,1,10)", dayCutoff); err != nil {
		return fmt.Errorf("daily rollup: %w", err)
	}

	// Raw rows leave by the whole UTC day, up to a day later than retention.raw
	// says. The rollups above are rebuilt from the raw rows on every pass, so a
	// bucket that is still being rebuilt must still have all of its rows: cutting
	// at the exact minute left the day at the edge a little shorter every hour, and
	// what stayed on record forever was the end of its last hour. A whole day is
	// also what lets retention.raw be shorter than one.
	rawCutoff := fmtTime(startOfDay(now.Add(-s.rawRetention)))
	speedtestCutoff := fmtTime(startOfDay(now.Add(-s.hourlyRetention)))
	hourlyCutoff := fmtTime(now.Add(-s.hourlyRetention))

	// A speed test's download and upload exist only on its raw rows, and at a few
	// tests a day a week of them is no history. They stay as long as the hourly
	// rollups do. Nothing counts them twice: a window is answered from one resolution.
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM results WHERE ts < ?1 AND (ts < ?2 OR sensor_id NOT IN
			(SELECT id FROM sensors WHERE type = ?3))`,
		rawCutoff, speedtestCutoff, string(model.SensorSpeedtest)); err != nil {
		return fmt.Errorf("prune raw results: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM results_hourly WHERE bucket < ?`, hourlyCutoff); err != nil {
		return fmt.Errorf("prune hourly rollups: %w", err)
	}
	// Daily rollups are kept forever: a row per sensor per day is negligible and
	// it is what makes multi-year uptime reporting possible.

	//nolint:misspell // "optimize" is the pragma's spelling in SQLite, not ours
	if _, err := s.db.ExecContext(ctx, `PRAGMA optimize`); err != nil {
		s.log.Debug("pragma optimize failed", "error", err) //nolint:misspell // as above
	}
	return nil
}

// startOfDay is midnight UTC, which is where a daily bucket begins.
func startOfDay(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

func (s *Store) rollup(ctx context.Context, table, bucketExpr string, cutoff time.Time) error {
	// The bucket expression builds a fixed-width key from the ISO timestamp:
	// substr('2026-10-08T19:50:01.000000000Z',1,13) => '2026-10-08T19'.
	// Only rows from *complete* buckets pass the cutoff, and the upsert replaces
	// the aggregate rather than accumulating, which keeps this idempotent.
	//
	// A bucket is never replaced by one with fewer probes. Raw rows are only ever
	// taken away by retention, so fewer of them means part of the bucket is gone
	// and the row on record is the better one: a database that an older version
	// pruned mid-day, or a restored backup, is where that happens.
	//
	// The two excused columns are aggregated here and nowhere else. This is the only
	// moment at which both the raw rows and the bucket they belong to are in hand,
	// and once the raw rows are pruned it can never be recomputed — so a rollup
	// that forgot them would leave every window older than retention.raw excluded
	// from nothing at all, and would do it silently.
	q := `
	INSERT INTO ` + table + ` (sensor_id, bucket, samples, ok, latency_sum, latency_min, latency_max, excused_samples, excused_ok)
	SELECT sensor_id, ` + bucketExpr + `, COUNT(*), COALESCE(SUM(ok),0),
	       COALESCE(SUM(latency_ms),0), COALESCE(MIN(latency_ms),0), COALESCE(MAX(latency_ms),0),
	       COALESCE(SUM(excused),0), COALESCE(SUM(excused * ok),0)
	FROM results WHERE ts < ?
	GROUP BY sensor_id, ` + bucketExpr + `
	ON CONFLICT(sensor_id, bucket) DO UPDATE SET
	    samples       = excluded.samples,
	    ok            = excluded.ok,
	    latency_sum   = excluded.latency_sum,
	    latency_min   = excluded.latency_min,
	    latency_max   = excluded.latency_max,
	    excused_samples = excluded.excused_samples,
	    excused_ok      = excluded.excused_ok
	WHERE excluded.samples >= ` + table + `.samples`
	_, err := s.db.ExecContext(ctx, q, fmtTime(cutoff))
	return err
}

// repairDailyRollups rebuilds each daily rollup from the hourly ones wherever the
// hours of that day know of more probes than the day does.
//
// Versions before 0.8.0 rewrote a day while its raw rows were being pruned and left
// it with the end of its last hour. The hourly rollups lost far less to the same
// mistake, so for as long as they are kept they can give most of the day back. Days
// older than that stay as they are; nothing is deleted.
func repairDailyRollups(ctx context.Context, db execer) (int64, error) {
	res, err := db.ExecContext(ctx, `
		UPDATE results_daily SET
		    samples         = h.samples,
		    ok              = h.ok,
		    latency_sum     = h.latency_sum,
		    latency_min     = h.latency_min,
		    latency_max     = h.latency_max,
		    excused_samples = h.excused_samples,
		    excused_ok      = h.excused_ok
		FROM (SELECT sensor_id, substr(bucket,1,10) AS day,
		             SUM(samples) AS samples, SUM(ok) AS ok, SUM(latency_sum) AS latency_sum,
		             MIN(latency_min) AS latency_min, MAX(latency_max) AS latency_max,
		             SUM(excused_samples) AS excused_samples, SUM(excused_ok) AS excused_ok
		      FROM results_hourly GROUP BY sensor_id, day) AS h
		WHERE h.sensor_id = results_daily.sensor_id
		  AND h.day = results_daily.bucket
		  AND h.samples > results_daily.samples`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ProbeCount reports how many raw results are stored, for the settings page.
func (s *Store) ProbeCount(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM results`).Scan(&n)
	return n, err
}

// DataSpan reports the oldest and newest raw result timestamps.
func (s *Store) DataSpan(ctx context.Context) (oldest, newest time.Time, err error) {
	var o, n sql.NullString
	err = s.db.QueryRowContext(ctx,
		`SELECT MIN(ts), MAX(ts) FROM results`).Scan(&o, &n)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if o.Valid {
		oldest = parseTime(o.String)
	}
	if n.Valid {
		newest = parseTime(n.String)
	}
	return oldest, newest, nil
}

// MetricSeries returns a sensor's metrics between from and to, averaged into at
// most buckets points, oldest first. Only raw results carry metrics, so the
// series reaches back no further than raw retention (hourly retention for a speed
// test, see Maintain); buckets without a probe
// are left out.
func (s *Store) MetricSeries(ctx context.Context, sensorID int64, from, to time.Time, buckets int) ([]model.MetricPoint, error) {
	if buckets <= 0 {
		buckets = 300
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, metrics FROM results
		WHERE sensor_id = ? AND ts >= ? AND ts <= ? AND metrics != ''
		ORDER BY ts`, sensorID, fmtTime(from), fmtTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	span := to.Sub(from)
	if span <= 0 {
		span = time.Hour
	}
	width := span / time.Duration(buckets)
	if width < time.Second {
		width = time.Second
	}
	type acc struct {
		sum map[string]float64
		n   map[string]int
	}
	byBucket := map[int64]*acc{}
	var order []int64
	for rows.Next() {
		var ts, raw string
		if err := rows.Scan(&ts, &raw); err != nil {
			return nil, err
		}
		m := decodeMetrics(raw)
		if m == nil {
			continue
		}
		at := parseTime(ts)
		key := int64(at.Sub(from) / width)
		a := byBucket[key]
		if a == nil {
			a = &acc{sum: map[string]float64{}, n: map[string]int{}}
			byBucket[key] = a
			order = append(order, key)
		}
		for k, v := range m {
			a.sum[k] += v
			a.n[k]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]model.MetricPoint, 0, len(order))
	for _, key := range order {
		a := byBucket[key]
		vals := make(map[string]float64, len(a.sum))
		for k, sum := range a.sum {
			vals[k] = math.Round(sum/float64(a.n[k])*100) / 100
		}
		out = append(out, model.MetricPoint{
			TS:     from.Add(time.Duration(key)*width + width/2).UTC(),
			Values: vals,
		})
	}
	return out, nil
}
