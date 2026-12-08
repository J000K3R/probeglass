package api

import (
	"net/http"

	"github.com/j000k3r/probeglass/internal/model"
)

// handleSensorDuplicati returns what a Duplicati sensor last read about each
// backup job, and the job's recent runs, newest first.
func (s *Server) handleSensorDuplicati(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if !s.requireSensor(w, r, id) {
		return
	}
	limit := parseInt(r.URL.Query().Get("runs"), 60, 1, 400)
	jobs, err := s.store.DuplicatiJobs(r.Context(), id)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the backup jobs")
		return
	}
	runs, err := s.store.DuplicatiRuns(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the backup runs")
		return
	}
	byJob := map[string][]model.DuplicatiRun{}
	for _, run := range runs {
		byJob[run.JobID] = append(byJob[run.JobID], run)
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "runs": byJob})
}

// handleSensorContainers answers GET /api/sensors/{id}/containers: what a
// container-update sensor found on its last check.
func (s *Server) handleSensorContainers(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if !s.requireSensor(w, r, id) {
		return
	}
	report, ok, err := s.store.ContainerReport(r.Context(), id)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the container report")
		return
	}
	if !ok || report.Containers == nil {
		report.Containers = []model.ContainerImage{}
	}
	writeJSON(w, http.StatusOK, report)
}
