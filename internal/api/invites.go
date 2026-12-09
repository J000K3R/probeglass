package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// Invitations: an administrator makes a one-time link, the person it is sent to
// opens it and picks their own username and password. Nobody has to send a
// password through a chat, and the administrator never knows it.
//
// The token travels in the link's fragment (#/invite/pgi_…), so it never reaches
// a proxy log or a Referer header; the page posts it to the two public routes
// below. Both are throttled like a sign-in, since a token is a password by
// another name.

type inviteCreate struct {
	Role model.Role `json:"role"`
	Note string     `json:"note"`
	Days int        `json:"days"`
}

func (s *Server) handleListInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := s.store.Invites(r.Context())
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not read the invitations")
		return
	}
	writeJSON(w, http.StatusOK, invites)
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	var in inviteCreate
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	if in.Role == "" {
		in.Role = model.RoleViewer
	}
	if !in.Role.Valid() {
		writeError(w, http.StatusBadRequest, "unknown role %q", in.Role)
		return
	}
	if in.Days == 0 {
		in.Days = 7
	}
	if in.Days < 1 || in.Days > 30 {
		writeError(w, http.StatusBadRequest, "an invitation is valid for 1 to 30 days")
		return
	}
	p, _ := principalOf(r)
	inv, token, err := s.store.CreateInvite(r.Context(), in.Role, in.Note, p.Name(), time.Duration(in.Days)*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	s.log.Info("invitation created", "role", inv.Role, "by", p.Name(), "expires", inv.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"invite": inv, "token": token})
}

func (s *Server) handleDeleteInvite(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.store.DeleteInvite(r.Context(), id); err != nil {
		s.fail(w, err, statusForStoreError(err), "could not withdraw the invitation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// inviteGate applies what every public invitation route needs: a same-origin
// check, since there is no session to tie the request to, and the sign-in
// throttle. It writes the refusal itself and reports whether to go on.
func (s *Server) inviteGate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request rejected")
		return "", false
	}
	key := "invite:" + s.clientKey(r)
	if ok, wait := s.logins.allowed(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many attempts; try again in %s", wait.Round(time.Second))
		return "", false
	}
	return key, true
}

// handleCheckInvite tells the invitation page whether its link still works, and
// for which role, before anybody types a password.
func (s *Server) handleCheckInvite(w http.ResponseWriter, r *http.Request) {
	key, ok := s.inviteGate(w, r)
	if !ok {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	inv, err := s.store.InviteByToken(r.Context(), strings.TrimSpace(in.Token))
	if errors.Is(err, store.ErrInviteInvalid) {
		s.logins.fail(key)
		writeError(w, http.StatusGone, "%s", err.Error())
		return
	}
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not check the invitation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"role": inv.Role, "expires_at": inv.ExpiresAt})
}

// handleAcceptInvite creates the account and signs it in.
func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	key, ok := s.inviteGate(w, r)
	if !ok {
		return
	}
	var in struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if err := validUsername(in.Username); err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	ctx, cancel := commitContext(r)
	defer cancel()
	u := &model.User{Username: in.Username, PasswordHash: hash}
	err = s.store.AcceptInvite(ctx, strings.TrimSpace(in.Token), u)
	switch {
	case errors.Is(err, store.ErrInviteInvalid):
		s.audit(r, store.AuditEntry{Actor: in.Username, Action: auditInvite, Outcome: store.AuditFailed,
			Detail: "the invitation link is not valid"})
		s.logins.fail(key)
		writeError(w, http.StatusGone, "%s", err.Error())
		return
	case errors.Is(err, store.ErrUserExists):
		writeError(w, http.StatusConflict, "that username is already taken; pick another one")
		return
	case err != nil:
		s.fail(w, err, http.StatusInternalServerError, "could not create the account")
		return
	}
	s.logins.succeed(key)
	s.log.Info("invitation accepted", "username", u.Username, "role", u.Role)
	s.audit(r, store.AuditEntry{Actor: u.Username, UserID: &u.ID, Action: auditInvite, Outcome: store.AuditOK,
		Detail: "account created from an invitation as " + string(u.Role)})
	s.recordLogin(r, u.ID)
	s.setSessionCookie(w, r, u.ID, u.TokenEpoch, time.Now().Add(sessionTTL))
	writeJSON(w, http.StatusCreated, map[string]any{"username": u.Username, "role": u.Role})
}
