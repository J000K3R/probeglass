package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

type createdInvite struct {
	Invite model.Invite `json:"invite"`
	Token  string       `json:"token"`
}

func TestInvitationCreatesAnAccountOnce(t *testing.T) {
	h := newHarness(t)
	h.setup()

	resp := h.do(http.MethodPost, "/api/invites", map[string]any{"role": "operator", "note": "Anna", "days": 3}, nil)
	if resp.StatusCode != http.StatusCreated {
		resp.Body.Close()
		t.Fatalf("create invite: %d", resp.StatusCode)
	}
	var inv createdInvite
	decode(t, resp, &inv)
	if !strings.HasPrefix(inv.Token, model.InviteTokenPrefix) || inv.Invite.Role != model.RoleOperator {
		t.Fatalf("invite %+v", inv)
	}
	if d := time.Until(inv.Invite.ExpiresAt); d < 71*time.Hour || d > 73*time.Hour {
		t.Errorf("expires in %v, want about 3 days", d)
	}

	admin := h.cookie
	h.cookie = nil // the invitee has no session

	resp = h.do(http.MethodPost, "/api/invite/check", map[string]string{"token": inv.Token}, nil)
	var check struct {
		Role model.Role `json:"role"`
	}
	decode(t, resp, &check)
	if check.Role != model.RoleOperator {
		t.Fatalf("check: %+v", check)
	}

	// A role in the body is refused outright: the invitation decides it.
	resp = h.do(http.MethodPost, "/api/invite/accept", map[string]string{
		"token": inv.Token, "username": "anna", "password": testPassword, "role": "admin",
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("accept with a role: %d, want 400", resp.StatusCode)
	}
	resp = h.do(http.MethodPost, "/api/invite/accept", map[string]string{
		"token": inv.Token, "username": "anna", "password": testPassword,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		resp.Body.Close()
		t.Fatalf("accept: %d", resp.StatusCode)
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	resp.Body.Close()
	if session == nil {
		t.Fatal("accepting did not sign the new account in")
	}
	u, err := h.store.GetUserByName(context.Background(), "anna")
	if err != nil || u.Role != model.RoleOperator {
		t.Fatalf("account %+v, %v", u, err)
	}

	resp = h.do(http.MethodPost, "/api/invite/accept", map[string]string{
		"token": inv.Token, "username": "mallory", "password": testPassword,
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("second use: %d, want 410", resp.StatusCode)
	}

	// The new account's first request marks it as seen.
	h.cookie = session
	resp = h.do(http.MethodGet, "/api/summary", nil, nil)
	resp.Body.Close()
	if u, _ := h.store.GetUserByName(context.Background(), "anna"); u.LastSeenAt == nil {
		t.Error("last_seen_at was not recorded")
	}

	// An operator cannot hand out invitations.
	resp = h.do(http.MethodPost, "/api/invites", map[string]any{"role": "admin"}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("operator creating an invite: %d, want 403", resp.StatusCode)
	}

	h.cookie = admin
	var list []model.Invite
	resp = h.do(http.MethodGet, "/api/invites", nil, nil)
	decode(t, resp, &list)
	if len(list) != 1 || list[0].UsedBy != "anna" || list[0].UsedAt == nil {
		t.Fatalf("list %+v", list)
	}
}

func TestWithdrawnAndUnknownInvitationsAreRefused(t *testing.T) {
	h := newHarness(t)
	h.setup()
	resp := h.do(http.MethodPost, "/api/invites", map[string]any{}, nil)
	var inv createdInvite
	decode(t, resp, &inv)
	if inv.Invite.Role != model.RoleViewer {
		t.Errorf("default role %s, want viewer", inv.Invite.Role)
	}
	resp = h.do(http.MethodDelete, "/api/invites/"+itoa(inv.Invite.ID), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("withdraw: %d", resp.StatusCode)
	}
	h.cookie = nil
	for _, token := range []string{inv.Token, "pgi_nothing", "", "pgr_wrongkind"} {
		resp = h.do(http.MethodPost, "/api/invite/check", map[string]string{"token": token}, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusGone {
			t.Errorf("check %q: %d, want 410", token, resp.StatusCode)
		}
	}
	resp = h.do(http.MethodPost, "/api/invites", map[string]any{"days": 31}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session creating an invite: %d", resp.StatusCode)
	}
}

func TestExpiredInvitationIsRefused(t *testing.T) {
	h := newHarness(t)
	h.setup()
	_, token, err := h.store.CreateInvite(context.Background(), model.RoleViewer, "", "test", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	h.cookie = nil
	resp := h.do(http.MethodPost, "/api/invite/accept", map[string]string{
		"token": token, "username": "late", "password": testPassword,
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expired: %d, want 410", resp.StatusCode)
	}
}
