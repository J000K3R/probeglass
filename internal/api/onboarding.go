package api

import (
	"net/http"
	"strconv"

	"github.com/j000k3r/probeglass/internal/model"
)

// ---------------------------------------------------------------------------
// guided tour
// ---------------------------------------------------------------------------

// tourVersionMax is the highest tour version this binary knows about. It is
// written by the frontend after a tour run finishes, and bounded here so a
// crafted request cannot fill the settings table with an arbitrary integer.
//
// It deliberately is not the number of steps: the tour grows, steps are
// reordered, and a step that only applies in advanced mode is not shown to
// everyone. All that has to survive a page reload is "which run of the tour has
// this installation seen", so one monotonic number is enough.
const tourVersionMax = 1000

// handleSetTourVersion answers POST /api/onboarding/tour.
//
// It gets its own endpoint rather than going through PUT /api/settings because
// that route validates values against a fixed whitelist of words, and this is a
// number that has to be able to grow. Sharing the route would mean loosening the
// whitelist for everything.
func (s *Server) handleSetTourVersion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version int `json:"version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	if in.Version < 0 || in.Version > tourVersionMax {
		writeError(w, http.StatusBadRequest, "invalid tour version")
		return
	}
	p, ok := principalOf(r)
	if !ok || p.User == nil {
		// The tour is something a person sits through, and the progress is theirs.
		// The API key has nobody behind it to record progress for.
		writeError(w, http.StatusBadRequest, "the API key has no tour progress to record")
		return
	}
	ctx := r.Context()
	if err := s.store.SetUserPref(ctx, p.User.ID, model.PrefTourVersion, strconv.Itoa(in.Version)); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not save the tour progress")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"version": in.Version})
}
