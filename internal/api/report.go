package api

import (
	"net/http"
	"time"

	"github.com/j000k3r/probeglass/internal/report"
)

// handleReport returns the weekly report's schedule and the outcome of the last one.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if s.report == nil {
		writeError(w, http.StatusServiceUnavailable, "the weekly report is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.report.LoadConfig(r.Context()),
		"status": s.report.Status(r.Context()),
	})
}

func (s *Server) handleSaveReport(w http.ResponseWriter, r *http.Request) {
	if s.report == nil {
		writeError(w, http.StatusServiceUnavailable, "the weekly report is not available")
		return
	}
	var in report.Config
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	if in.Channels == nil {
		in.Channels = []int64{}
	}
	if err := s.report.SaveConfig(r.Context(), in); err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	s.handleReport(w, r)
}

// handleSendReport sends the report now, to the channels in the body or, when it
// names none, to the saved ones.
func (s *Server) handleSendReport(w http.ResponseWriter, r *http.Request) {
	if s.report == nil {
		writeError(w, http.StatusServiceUnavailable, "the weekly report is not available")
		return
	}
	var in struct {
		Channels []int64 `json:"channel_ids"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
			return
		}
	}
	if len(in.Channels) == 0 {
		in.Channels = s.report.LoadConfig(r.Context()).Channels
	}
	if err := s.report.Send(r.Context(), in.Channels); err != nil {
		writeError(w, http.StatusBadGateway, "%s", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
}

// handleReportPreview returns the report as it would go out now.
func (s *Server) handleReportPreview(w http.ResponseWriter, r *http.Request) {
	if s.report == nil {
		writeError(w, http.StatusServiceUnavailable, "the weekly report is not available")
		return
	}
	title, body, err := s.report.Build(r.Context(), time.Now())
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not build the report")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"title": title, "body": body})
}
