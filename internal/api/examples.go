package api

import (
	"net/http"
	"time"

	"github.com/j000k3r/probeglass/internal/event"
)

// ---------------------------------------------------------------------------
// example data
// ---------------------------------------------------------------------------

// handleExampleData answers GET /api/examples.
//
// It is readable by anyone, because it is what the Settings screen asks before
// deciding whether to show the removal button at all. It reports counts and
// nothing else; there is no secret in how many invented sensors a fresh
// installation has.
func (s *Server) handleExampleData(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.CountExampleData(r.Context())
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not count the example data")
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// handleDeleteExampleData answers DELETE /api/examples.
//
// This is the one destructive bulk operation in the product, so the response says
// exactly how much went: the caller shows it, and a number is much easier to trust
// than "done".
func (s *Server) handleDeleteExampleData(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	removed, err := s.store.DeleteExampleData(ctx)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not remove the example data")
		return
	}

	// The rows are gone, so the scheduler has to be told: a goroutine may still be
	// probing a sensor that no longer exists.
	if removed.Sensors > 0 {
		if err := s.sched.Reconcile(ctx); err != nil {
			s.log.Error("reconcile after removing the example data", "error", err)
		}
	}
	s.log.Info("example data removed",
		"sensors", removed.Sensors, "results", removed.Results, "incidents", removed.Incidents)
	// Every connected dashboard redraws. There is no narrower event for "the grid
	// changed shape", and one extra summary fetch per client is nothing.
	s.broker.Publish(event.Event{Kind: event.KindSensor, TS: time.Now().UTC()})
	writeJSON(w, http.StatusOK, removed)
}
