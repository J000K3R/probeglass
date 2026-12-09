package api

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/store"
)

// Audit actions that are not a route: the sign-in events. A change made
// through the API is recorded under its route pattern instead
// ("PUT /api/users/{id}"), which the dashboard turns into a sentence.
const (
	auditLogin   = "auth.login"
	auditTOTP    = "auth.totp"
	auditLockout = "auth.lockout"
	auditLogout  = "auth.logout"
	auditSetup   = "auth.setup"
	auditInvite  = "auth.invite"
	auditBadKey  = "auth.key"
)

// auditSkip is the changes not worth a line: a person's own interface
// preferences (theme, language, layout), which change with every click on the
// appearance panel and say nothing about the installation.
var auditSkip = map[string]bool{
	"PUT /api/settings": true,
}

// audit writes one entry. It never fails the request: the response has
// already been decided, and a log that cannot be written is a log line, not
// an outage.
func (s *Server) audit(r *http.Request, e store.AuditEntry) {
	if s.store == nil {
		return
	}
	if e.Client == "" && r != nil {
		e.Client = s.clientKey(r)
	}
	ctx := context.Background()
	if r != nil {
		ctx = context.WithoutCancel(r.Context())
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.store.AddAudit(ctx, e); err != nil {
		s.log.Warn("could not write the audit log", "action", e.Action, "error", err)
	}
}

// auditActor names whoever a principal is, as the log should show it.
func auditActor(p principal) (string, *int64) {
	switch {
	case p.User != nil:
		id := p.User.ID
		return p.User.Username, &id
	case p.ReadKey != nil:
		return "read-only key " + p.ReadKey.Name, nil
	case p.ByKey:
		return "API key", nil
	}
	return "", nil
}

// wildcard finds the {name} parts of a route pattern.
var wildcard = regexp.MustCompile(`\{([a-zA-Z_]+)\.{0,3}\}`)

// auditTarget is the values of a route's wildcards: the id or the name the
// change was made to.
func auditTarget(r *http.Request) string {
	var parts []string
	for _, m := range wildcard.FindAllStringSubmatch(r.Pattern, -1) {
		if v := r.PathValue(m[1]); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

// auditOutcome turns a response status into an outcome.
func auditOutcome(status int) string {
	switch {
	case status == 0 || status < 400:
		return store.AuditOK
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests:
		return store.AuditDenied
	}
	return store.AuditFailed
}

// auditChange records a change made through an authenticated route, after the
// handler has answered.
func (s *Server) auditChange(w http.ResponseWriter, r *http.Request, p principal, status int, detail string) {
	if auditSkip[r.Pattern] {
		return
	}
	if status == 0 {
		if rec, ok := w.(*statusRecorder); ok {
			status = rec.status
			if detail == "" && status >= 400 {
				detail = rec.message
			}
		}
	}
	actor, uid := auditActor(p)
	s.audit(r, store.AuditEntry{
		Actor:   actor,
		UserID:  uid,
		Action:  r.Pattern,
		Target:  auditTarget(r),
		Outcome: auditOutcome(status),
		Detail:  detail,
	})
}

// handleAuditLog answers GET /api/audit: the newest entries first, a page at
// a time (before=<id of the last one shown>), optionally narrowed.
func (s *Server) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{Query: q.Get("q"), Outcome: q.Get("outcome")}
	if f.Outcome != "" && f.Outcome != store.AuditOK && f.Outcome != store.AuditFailed && f.Outcome != store.AuditDenied {
		writeError(w, http.StatusBadRequest, "outcome must be ok, failed or denied")
		return
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "before must be an entry id")
			return
		}
		f.Before = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 500")
			return
		}
		f.Limit = n
	}
	entries, err := s.store.AuditLog(r.Context(), f)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not read the audit log")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
