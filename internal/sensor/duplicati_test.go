package sensor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// fakeDuplicati answers like a Duplicati 2.1 server, in camelCase.
func fakeDuplicati(t *testing.T, finished map[string]string, hasError bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Password != "secret" {
			http.Error(w, "Failed to log in", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "tok"})
	})
	authed := func(r *http.Request) bool {
		h := r.Header.Get("Authorization")
		return h == "Bearer tok" || h == "PreAuth preauth-token-123"
	}
	mux.HandleFunc("GET /api/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var out []any
		id := 1
		for name, at := range finished {
			meta := map[string]any{}
			if at != "" {
				meta["LastBackupFinished"] = at
			}
			out = append(out, map[string]any{"backup": map[string]any{"id": id, "name": name, "metadata": meta}})
			id++
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /api/v1/serverstate", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"hasError": hasError})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func dupSensor(url string, opts model.Options) model.Sensor {
	return model.Sensor{Name: "backups", Type: model.SensorDuplicati, Target: url, Interval: 300, Timeout: 10, Retries: 1, Options: opts}
}

func TestDuplicatiJudgesTheOldestJob(t *testing.T) {
	now := time.Now().UTC()
	recent := now.Add(-3 * time.Hour).Format(time.RFC3339)
	old := now.Add(-50 * time.Hour).Format("20060102T150405Z")

	cases := []struct {
		name     string
		finished map[string]string
		opts     model.Options
		hasError bool
		ok       bool
		want     string
	}{
		{"all fresh", map[string]string{"Photos": recent, "Docs": recent}, model.Options{"password": "secret"}, false, true, "2 jobs"},
		{"one stale", map[string]string{"Photos": recent, "Docs": old}, model.Options{"password": "secret"}, false, false, `"Docs" last finished 2 days ago`},
		{"never ran", map[string]string{"New": ""}, model.Options{"password": "secret"}, false, false, "never finished"},
		{"only the named job", map[string]string{"Photos": recent, "Docs": old}, model.Options{"password": "secret", "job": "photos"}, false, true, `"Photos" finished 3 h ago`},
		{"unknown job", map[string]string{"Photos": recent}, model.Options{"password": "secret", "job": "Music"}, false, false, "no backup job named"},
		{"wrong password", map[string]string{"Photos": recent}, model.Options{"password": "nope"}, false, false, "refused the password"},
		{"preauth token", map[string]string{"Photos": recent}, model.Options{"preauth_token": "preauth-token-123"}, false, true, "Photos"},
		{"server error", map[string]string{"Photos": recent}, model.Options{"password": "secret"}, true, false, "reports an error"},
		{"server error ignored", map[string]string{"Photos": recent}, model.Options{"password": "secret", "server_errors": false}, true, true, "Photos"},
		{"max age", map[string]string{"Docs": old}, model.Options{"password": "secret", "max_age": 72}, false, true, "Docs"},
	}
	for _, c := range cases {
		srv := fakeDuplicati(t, c.finished, c.hasError)
		out := DuplicatiProber{}.Run(context.Background(), dupSensor(srv.URL, c.opts))
		if out.Success != c.ok || !strings.Contains(out.Message, c.want) {
			t.Errorf("%s: %+v", c.name, out)
		}
	}
}

func TestDuplicatiValidation(t *testing.T) {
	if err := Validate(dupSensor("http://nas:8200", model.Options{"password": "x"})); err != nil {
		t.Fatalf("valid: %v", err)
	}
	for _, s := range []model.Sensor{
		dupSensor("nas:8200", model.Options{"password": "x"}),
		dupSensor("http://nas:8200", nil),
		dupSensor("http://nas:8200", model.Options{"password": "x", "max_age": 0}),
	} {
		if Validate(s) == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}
