package scheduler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// A restart must not spend the data of another test.
func TestARecentSpeedtestIsNotRepeatedAfterARestart(t *testing.T) {
	now := time.Now()
	const interval = 6 * time.Hour
	for _, tc := range []struct {
		name string
		typ  model.SensorType
		age  time.Duration // since the last result, negative = never measured
		want time.Duration
	}{
		{"never measured", model.SensorSpeedtest, -1, 0},
		{"an hour ago", model.SensorSpeedtest, time.Hour, 5 * time.Hour},
		{"overdue", model.SensorSpeedtest, 7 * time.Hour, 0},
		{"another type", model.SensorPing, time.Minute, 0},
	} {
		s, _ := newTestScheduler(t)
		c := model.Sensor{ID: 1, Type: tc.typ}
		if tc.age >= 0 {
			s.states[1] = &state{lastResult: &model.Result{TS: now.Add(-tc.age)}}
		}
		if got := s.notBefore(c, interval, now); got != tc.want {
			t.Errorf("%s: waits %s, want %s", tc.name, got, tc.want)
		}
	}
}

// Editing a sensor or stopping the daemon cancels a running probe, which is not
// an outage of the target.
func TestAProbeCancelledUnderWayIsNoFailure(t *testing.T) {
	s, st := newTestScheduler(t)
	reached := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := model.Sensor{Name: "Slow", Type: model.SensorHTTP, Target: srv.URL, Interval: 60, Timeout: 30, Retries: 1, Enabled: true}
	store.NormaliseSensor(&c)
	if err := st.CreateSensor(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-reached
		cancel()
	}()
	s.execute(ctx, c)
	if got := s.Snapshot(c.ID); got.Status == model.StatusDown || got.FailStreak != 0 {
		t.Errorf("the cancelled probe was counted: %+v", got)
	}
}
