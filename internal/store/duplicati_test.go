package store

import (
	"context"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

func TestDuplicatiJobsAreReplacedAndRunsKept(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	c := mustSensor(t, st, model.Sensor{Name: "Duplicati", Type: model.SensorDuplicati, Target: "http://nas:8200"})

	now := time.Now().UTC().Truncate(time.Second)
	run := func(id int64, ago time.Duration) model.DuplicatiRun {
		return model.DuplicatiRun{JobID: "1", LogID: id, Started: now.Add(-ago - time.Minute), Finished: now.Add(-ago), Result: "Success", Versions: id}
	}
	jobs := []model.DuplicatiJob{{JobID: "1", Name: "Photos", State: model.DuplicatiOK}, {JobID: "2", Name: "Docs"}}
	if err := st.SaveDuplicati(ctx, c.ID, jobs, []model.DuplicatiRun{run(1, 48*time.Hour), run(2, 24*time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// The same page again plus one new run, and a job that went away.
	if err := st.SaveDuplicati(ctx, c.ID, jobs[:1], []model.DuplicatiRun{run(2, 24*time.Hour), run(3, time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got, err := st.DuplicatiJobs(ctx, c.ID)
	if err != nil || len(got) != 1 || got[0].Name != "Photos" || got[0].State != model.DuplicatiOK {
		t.Fatalf("jobs %+v %v", got, err)
	}
	runs, err := st.DuplicatiRuns(ctx, c.ID, 10)
	if err != nil || len(runs) != 3 || runs[0].LogID != 3 || runs[2].LogID != 1 || !runs[0].Finished.Equal(now.Add(-time.Hour)) {
		t.Fatalf("runs %+v %v", runs, err)
	}
	if latest, _ := st.DuplicatiRuns(ctx, c.ID, 1); len(latest) != 1 || latest[0].LogID != 3 {
		t.Fatalf("latest %+v", latest)
	}
	beats, err := st.DuplicatiBeats(ctx, []int64{c.ID}, 2)
	if err != nil || len(beats[c.ID]) != 1 || len(beats[c.ID][0].Runs) != 2 {
		t.Fatalf("beats %+v %v", beats, err)
	}
	warn := model.DuplicatiRun{JobID: "1", LogID: 9, Started: now, Finished: now, Result: "Warning",
		Messages: []model.DuplicatiMessage{{Level: "warning", Text: "PathProcessingFailed: /data/a"}}}
	if err := st.SaveDuplicati(ctx, c.ID, jobs[:1], []model.DuplicatiRun{warn}); err != nil {
		t.Fatal(err)
	}
	if latest, _ := st.DuplicatiRuns(ctx, c.ID, 1); len(latest) != 1 || len(latest[0].Messages) != 1 || latest[0].Messages[0].Text != "PathProcessingFailed: /data/a" {
		t.Fatalf("messages %+v", latest)
	}
	if err := st.DeleteSensor(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.DuplicatiRuns(ctx, c.ID, 10); len(runs) != 0 {
		t.Fatalf("runs outlived their sensor: %+v", runs)
	}
}
