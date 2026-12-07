package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

type createdReadKey struct {
	Key    model.ReadKey `json:"key"`
	Secret string        `json:"secret"`
}

// newReadKey makes a key as the signed-in administrator.
func (h *harness) newReadKey(name string) createdReadKey {
	h.t.Helper()
	resp := h.do(http.MethodPost, "/api/read-keys", map[string]string{"name": name}, nil)
	if resp.StatusCode != http.StatusCreated {
		resp.Body.Close()
		h.t.Fatalf("create read-only key: %d", resp.StatusCode)
	}
	var out createdReadKey
	decode(h.t, resp, &out)
	return out
}

// withKey runs fn without the session cookie, so the key is the only credential.
func (h *harness) withKey(fn func() *http.Response) *http.Response {
	h.t.Helper()
	cookie := h.cookie
	h.cookie = nil
	defer func() { h.cookie = cookie }()
	return fn()
}

func TestReadKeyReadsButNeverWrites(t *testing.T) {
	h := newHarness(t)
	h.setup()
	k := h.newReadKey("Hallway display")
	if !strings.HasPrefix(k.Secret, model.ReadKeyPrefix) || k.Key.Hint != k.Secret[len(k.Secret)-4:] {
		t.Fatalf("secret %q and hint %q do not belong together", k.Secret, k.Key.Hint)
	}

	for _, header := range []map[string]string{
		{"X-API-Key": k.Secret},
		{"Authorization": "Bearer " + k.Secret},
	} {
		for _, path := range []string{"/api/sensors", "/api/incidents", "/api/sites", "/api/settings"} {
			resp := h.withKey(func() *http.Response { return h.do(http.MethodGet, path, nil, header) })
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("GET %s with a read-only key: %d, want 200", path, resp.StatusCode)
			}
		}
	}

	key := map[string]string{"X-API-Key": k.Secret}
	writes := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/sensors", map[string]any{"name": "x", "type": "http", "target": "http://example.org"}},
		{http.MethodPut, "/api/settings", map[string]any{"ui": map[string]string{"theme": "dark"}}},
		{http.MethodPost, "/api/read-keys", map[string]string{"name": "another"}},
		{http.MethodDelete, "/api/read-keys/1", nil},
		{http.MethodPost, "/api/api-key", nil},
	}
	for _, w := range writes {
		resp := h.withKey(func() *http.Response { return h.do(w.method, w.path, w.body, key) })
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s with a read-only key: %d, want 403", w.method, w.path, resp.StatusCode)
		}
	}

	// Managing keys is an administrator's business, and the key is a viewer.
	resp := h.withKey(func() *http.Response { return h.do(http.MethodGet, "/api/read-keys", nil, key) })
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET /api/read-keys with a read-only key: %d, want 403", resp.StatusCode)
	}
}

func TestReadKeyListNeverShowsTheSecret(t *testing.T) {
	h := newHarness(t)
	h.setup()
	k := h.newReadKey("Home Assistant")

	resp := h.do(http.MethodGet, "/api/read-keys", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d", resp.StatusCode)
	}
	var list []model.ReadKey
	decode(t, resp, &list)
	if len(list) != 1 || list[0].Name != "Home Assistant" || list[0].CreatedBy != testUser {
		t.Fatalf("list = %+v", list)
	}

	resp = h.do(http.MethodGet, "/api/read-keys", nil, nil)
	defer resp.Body.Close()
	var raw strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		raw.Write(buf[:n])
		if err != nil {
			break
		}
	}
	if strings.Contains(raw.String(), k.Secret) {
		t.Fatal("the list carries the key itself")
	}
}

func TestRevokedReadKeyIsRefused(t *testing.T) {
	h := newHarness(t)
	h.setup()
	k := h.newReadKey("Old tablet")
	key := map[string]string{"X-API-Key": k.Secret}

	resp := h.do(http.MethodDelete, "/api/read-keys/"+itoa(k.Key.ID), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d", resp.StatusCode)
	}
	resp = h.withKey(func() *http.Response { return h.do(http.MethodGet, "/api/sensors", nil, key) })
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a revoked key read the sensors: %d, want 401", resp.StatusCode)
	}

	resp = h.do(http.MethodDelete, "/api/read-keys/"+itoa(k.Key.ID), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("revoking twice: %d, want 404", resp.StatusCode)
	}
}

func TestReadKeyNamesAreUniqueAndRequired(t *testing.T) {
	h := newHarness(t)
	h.setup()
	h.newReadKey("Grafana")
	for name, want := range map[string]int{
		"grafana":               http.StatusConflict,
		"   ":                   http.StatusBadRequest,
		strings.Repeat("x", 65): http.StatusBadRequest,
	} {
		resp := h.do(http.MethodPost, "/api/read-keys", map[string]string{"name": name}, nil)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("name %q: %d, want %d", name, resp.StatusCode, want)
		}
	}
}

func TestReadKeyRecordsWhenItWasUsed(t *testing.T) {
	h := newHarness(t)
	h.setup()
	k := h.newReadKey("Script")
	before := time.Now().Add(-time.Second)
	resp := h.withKey(func() *http.Response {
		return h.do(http.MethodGet, "/api/sensors", nil, map[string]string{"X-API-Key": k.Secret})
	})
	resp.Body.Close()

	keys, err := h.store.ReadKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].LastUsedAt == nil || keys[0].LastUsedAt.Before(before) {
		t.Fatalf("last used = %+v", keys)
	}
}

func TestAKeyThatOnlyLooksLikeOneIsRefused(t *testing.T) {
	h := newHarness(t)
	h.setup()
	h.newReadKey("Real")
	resp := h.withKey(func() *http.Response {
		return h.do(http.MethodGet, "/api/sensors", nil,
			map[string]string{"X-API-Key": model.ReadKeyPrefix + strings.Repeat("0", 48)})
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("an invented key: %d, want 401", resp.StatusCode)
	}
}
