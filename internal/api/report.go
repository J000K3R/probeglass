package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/j000k3r/probeglass/internal/icon"
	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
	"github.com/j000k3r/probeglass/internal/report"
	"github.com/j000k3r/probeglass/internal/store"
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

// handleReportPreview returns the report as it would go out now, in the language of
// whoever asks.
func (s *Server) handleReportPreview(w http.ResponseWriter, r *http.Request) {
	if s.report == nil {
		writeError(w, http.StatusServiceUnavailable, "the weekly report is not available")
		return
	}
	code := s.dispatcher.DashboardLanguage(r.Context())
	if p, ok := principalOf(r); ok && p.User != nil {
		code = p.User.Pref(model.PrefLanguage)
	}
	s.writePreview(w, r, model.Channel{}, notify.EventReport, code, false)
}

// messageText is one built-in message: a title and a body with their variables.
type messageText struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// handleMessageTexts describes the messages a channel sends, for the form that lets
// somebody write their own: what each may contain and what it says out of the box.
func (s *Server) handleMessageTexts(w http.ResponseWriter, r *http.Request) {
	type message struct {
		Event     notify.Event           `json:"event"`
		Variables []string               `json:"variables"`
		Texts     map[string]messageText `json:"texts"`
	}
	out := make([]message, 0, len(notify.Events))
	for _, ev := range notify.Events {
		m := message{Event: ev, Variables: notify.Variables(ev), Texts: map[string]messageText{}}
		for _, code := range lang.Codes {
			m.Texts[code] = messageText{
				Title: lang.T(code, "msg."+string(ev)+".title"),
				Body:  lang.T(code, "msg."+string(ev)+".body"),
			}
		}
		out = append(out, m)
	}
	// By sample, language and event.
	type sample struct {
		ID    string                                  `json:"id"`
		Texts map[string]map[notify.Event]messageText `json:"texts"`
	}
	samples := make([]sample, 0, len(notify.Samples))
	for _, id := range notify.Samples {
		sm := sample{ID: id, Texts: map[string]map[notify.Event]messageText{}}
		for _, code := range lang.Codes {
			texts := map[notify.Event]messageText{}
			for _, ev := range append(slices.Clone(notify.Events), notify.AnyEvent) {
				title, body := notify.SampleText(id, ev, code)
				texts[ev] = messageText{Title: title, Body: body}
			}
			sm.Texts[code] = texts
		}
		samples = append(samples, sm)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"samples":   samples,
		"languages": lang.Codes,
		"language":  s.dispatcher.DashboardLanguage(r.Context()),
		"messages":  out,
		"mail": map[string]any{
			"templates": notify.MailTemplates(),
			"fonts":     notify.MailFonts,
			"max_bytes": icon.PictureMaxBytes,
			"max_side":  icon.PictureMaxSide,
		},
	})
}

// handlePreviewChannel renders one message of a channel that is being edited.
func (s *Server) handlePreviewChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		channelInput
		Event notify.Event `json:"event"`
		Edit  bool         `json:"edit"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	ch := in.toChannel(model.Channel{})
	store.NormaliseChannel(&ch)
	s.writePreview(w, r, ch, in.Event, s.dispatcher.Language(r.Context(), ch), in.Edit)
}

func (s *Server) writePreview(w http.ResponseWriter, r *http.Request, ch model.Channel, ev notify.Event, code string, edit bool) {
	var rep *notify.Report
	if ev == notify.EventReport && s.report != nil {
		build, err := s.report.Build(r.Context(), time.Now())
		if err != nil {
			s.fail(w, err, http.StatusInternalServerError, "could not build the report")
			return
		}
		built := build(code)
		rep = &built
	}
	out, err := notify.Preview(notify.Example{
		Type: ch.Type, Config: ch.Config, Event: ev, Lang: code, BaseURL: s.cfg.BaseURL,
		Report: rep, Images: s.dispatcher.Images(r.Context()), Now: time.Now().UTC(), Edit: edit,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
