package api

import "net/http"

// handleSensorMOS answers GET /api/sensors/{id}/mos: the disks and pools a MOS
// sensor read on its last probe. The lists are null for an area the sensor does
// not watch, and checked is the zero time before the first probe.
func (s *Server) handleSensorMOS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if !s.requireSensor(w, r, id) {
		return
	}
	report, _, err := s.store.MOSReport(r.Context(), id)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not load the NAS report")
		return
	}
	writeJSON(w, http.StatusOK, report)
}
