package api

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/backups"
)

type backupList struct {
	Schedule backups.Config  `json:"schedule"`
	Files    []backups.Entry `json:"files"`
}

func (h *harness) backupList() backupList {
	h.t.Helper()
	resp := h.do(http.MethodGet, "/api/backups", nil, nil)
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		h.t.Fatalf("list backups: %d", resp.StatusCode)
	}
	var out backupList
	decode(h.t, resp, &out)
	return out
}

func TestBackupHistoryRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.setup()

	if got := h.backupList(); len(got.Files) != 0 || got.Schedule.Schedule != backups.ScheduleOff {
		t.Fatalf("fresh installation: %+v", got)
	}

	resp := h.do(http.MethodPut, "/api/backups/schedule", map[string]any{
		"schedule": "daily", "hour": 2, "weekday": 0, "keep": 5, "scope": "config", "days": 30,
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save schedule: %d", resp.StatusCode)
	}
	resp = h.do(http.MethodPut, "/api/backups/schedule", map[string]any{"schedule": "hourly", "keep": 5, "scope": "config"}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid schedule: %d, want 400", resp.StatusCode)
	}

	resp = h.do(http.MethodPost, "/api/backups?scope=history&days=7", nil, nil)
	if resp.StatusCode != http.StatusCreated {
		resp.Body.Close()
		t.Fatalf("run backup: %d", resp.StatusCode)
	}
	var entry backups.Entry
	decode(t, resp, &entry)
	if entry.Auto || entry.Scope != "history" || entry.Size == 0 {
		t.Fatalf("entry %+v", entry)
	}
	if got := h.backupList(); len(got.Files) != 1 || got.Files[0].Name != entry.Name || got.Schedule.Keep != 5 {
		t.Fatalf("list after run: %+v", got)
	}

	resp = h.do(http.MethodGet, "/api/backups/"+entry.Name, nil, nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"format"`) {
		t.Fatalf("download: %d %.80s", resp.StatusCode, body)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, entry.Name) {
		t.Errorf("Content-Disposition %q", cd)
	}

	resp = h.do(http.MethodPost, "/api/backups/"+entry.Name+"/restore", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore from history: %d", resp.StatusCode)
	}

	for _, name := range []string{"..%2Ftest.db", "probeglass-manual-20200101-000000-config.json", "test.db"} {
		resp = h.do(http.MethodGet, "/api/backups/"+name, nil, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", name, resp.StatusCode)
		}
	}

	resp = h.do(http.MethodDelete, "/api/backups/"+entry.Name, nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if got := h.backupList(); len(got.Files) != 0 {
		t.Fatalf("list after delete: %+v", got.Files)
	}
}

func TestBackupHistoryIsForAdministratorsOnly(t *testing.T) {
	h := newHarness(t)
	h.setup()
	k := h.newReadKey("display")
	for _, path := range []string{"/api/backups"} {
		resp := h.withKey(func() *http.Response {
			return h.do(http.MethodGet, path, nil, map[string]string{"X-API-Key": k.Secret})
		})
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s with a read-only key: %d, want 403", path, resp.StatusCode)
		}
	}
}
