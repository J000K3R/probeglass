package api

import (
	"context"
	"net/http"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/sensor"
)

// handleSensorUPS reads everything a UPS sensor (NUT, or SNMP with the APC
// profile) reports, live, for the
// overview in the sensor's window: the probe stores only the numbers worth
// charting, and the window also wants the model, serial and self-test.
func (s *Server) handleSensorUPS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if !s.requireSensor(w, r, id) {
		return
	}
	c, err := s.store.GetSensor(r.Context(), id)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the sensor")
		return
	}
	if !sensor.IsUPS(c) {
		writeError(w, http.StatusBadRequest, "not a UPS sensor")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	read := s.readUPS
	if read == nil {
		read = sensor.ReadUPS
	}
	ups, vars, err := read(ctx, c)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ups": ups, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ups": ups, "vars": vars})
}

// handleSensorMetrics returns a sensor's stored metrics over a window, averaged
// into buckets, for the charts in its window.
func (s *Server) handleSensorMetrics(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if !s.requireSensor(w, r, id) {
		return
	}
	from, to, _, err := parseRange(r.URL.Query().Get("range"), model.Range24h)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range")
		return
	}
	points, err := s.store.MetricSeries(r.Context(), id, from, to, parseInt(r.URL.Query().Get("buckets"), 240, 10, 1000))
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the metrics")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}
