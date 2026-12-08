package store

import (
	"context"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

func TestResultMetricsRoundTripAndSeries(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	c := mustSensor(t, st, model.Sensor{Name: "ups", Type: model.SensorNUT, Target: "nas", Interval: 60, Timeout: 5, Enabled: true})

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	for i, load := range []float64{10, 20, 30, 40} {
		r := model.Result{SensorID: c.ID, TS: base.Add(time.Duration(i) * time.Minute), Success: true,
			Metrics: map[string]float64{"load": load, "charge": 100}}
		if err := st.InsertResult(ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	// One without metrics, as every other sensor type writes.
	plain := model.Result{SensorID: c.ID, TS: base.Add(5 * time.Minute), Success: true}
	if err := st.InsertResult(ctx, &plain); err != nil {
		t.Fatal(err)
	}

	last, err := st.LastResult(ctx, c.ID)
	if err != nil || last == nil || last.Metrics != nil {
		t.Fatalf("last result = %+v, %v; want no metrics", last, err)
	}
	recent, _ := st.RecentResults(ctx, c.ID, 10)
	if recent[0].Metrics["load"] != 10 {
		t.Fatalf("first result metrics = %v", recent[0].Metrics)
	}

	// Two buckets over the hour: the four probes fall into the first half.
	pts, err := st.MetricSeries(ctx, c.ID, base, base.Add(time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0].Values["load"] != 25 || pts[0].Values["charge"] != 100 {
		t.Fatalf("series = %+v", pts)
	}
}
