package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/store"
)

func (h *harness) auditEntries(query string) []store.AuditEntry {
	h.t.Helper()
	resp := h.do(http.MethodGet, "/api/audit"+query, nil, nil)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET /api/audit%s = %d: %s", query, resp.StatusCode, readBody(h.t, resp))
	}
	var out struct {
		Entries []store.AuditEntry `json:"entries"`
	}
	decode(h.t, resp, &out)
	return out.Entries
}

func findAudit(entries []store.AuditEntry, action, outcome string) *store.AuditEntry {
	for i := range entries {
		if entries[i].Action == action && entries[i].Outcome == outcome {
			return &entries[i]
		}
	}
	return nil
}

// TestTheAuditLogRecordsSignInsAndChanges covers the three kinds of line the
// log exists for: a failed sign-in, a successful one, and a change with the
// account that made it.
func TestTheAuditLogRecordsSignInsAndChanges(t *testing.T) {
	h := newHarness(t)
	h.setup()

	readBody(t, h.login(testUser, "not-the-password"))
	readBody(t, h.login(testUser, testPassword))
	createSite(t, h, map[string]any{"name": "Basement", "lat": 48.2, "lon": 16.4})

	entries := h.auditEntries("")
	if e := findAudit(entries, auditSetup, store.AuditOK); e == nil || e.Actor != testUser {
		t.Errorf("no setup entry for %s: %+v", testUser, entries)
	}
	if e := findAudit(entries, auditLogin, store.AuditFailed); e == nil || e.Actor != testUser || e.Client == "" {
		t.Errorf("the failed sign-in is missing or has no name or address: %+v", e)
	}
	if e := findAudit(entries, auditLogin, store.AuditOK); e == nil {
		t.Error("the successful sign-in is missing")
	}
	e := findAudit(entries, "POST /api/sites", store.AuditOK)
	if e == nil || e.Actor != testUser || e.UserID == nil {
		t.Fatalf("the site that was created is not in the log with its author: %+v", e)
	}
	for _, x := range entries {
		if strings.Contains(x.Detail, testPassword) {
			t.Fatalf("an entry contains the password: %+v", x)
		}
	}

	// The newest come first, and the filter narrows.
	if entries[0].ID < entries[len(entries)-1].ID {
		t.Error("the log is not newest first")
	}
	failed := h.auditEntries("?outcome=failed")
	for _, x := range failed {
		if x.Outcome != store.AuditFailed {
			t.Errorf("outcome=failed returned %+v", x)
		}
	}
	if len(h.auditEntries("?q=sites")) == 0 {
		t.Error("searching for 'sites' found nothing")
	}
}

// TestAPreferenceIsNotAChange: switching the theme is not worth a line.
func TestAPreferenceIsNotAChange(t *testing.T) {
	h := newHarness(t)
	h.setup()
	readBody(t, h.do(http.MethodPut, "/api/settings", map[string]any{"theme": "dark"}, origin(h)))
	if e := findAudit(h.auditEntries(""), "PUT /api/settings", store.AuditOK); e != nil {
		t.Errorf("a preference was logged: %+v", e)
	}
}

// TestAWrongKeyIsLogged: a key that matches nothing is what trying keys
// looks like.
func TestAWrongKeyIsLogged(t *testing.T) {
	h := newHarness(t)
	h.setup()
	cookie := h.cookie
	h.cookie = nil
	readBody(t, h.do(http.MethodGet, "/api/sensors", nil, map[string]string{"X-API-Key": "guess"}))
	h.cookie = cookie
	if e := findAudit(h.auditEntries(""), auditBadKey, store.AuditFailed); e == nil {
		t.Error("the wrong key is not in the log")
	}
}
