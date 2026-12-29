package sensor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
)

// An API key belongs to the host the sensor names. A redirect to a different
// host must not take it along; one within the same host must.
func TestTheAPIKeyDoesNotFollowARedirectToAnotherHost(t *testing.T) {
	got := map[string]string{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+"/end-away", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/end-here", http.StatusFound)
		default:
			got[r.URL.Path] = r.Header.Get("X-Api-Key")
		}
	}))
	defer srv.Close()

	for _, path := range []string{"/away", "/here"} {
		out := HTTPProber{}.Run(t.Context(), model.Sensor{
			Type: model.SensorHTTP, Target: srv.URL + path, Timeout: 5,
			Options: model.Options{"api_key": "k3y"},
		})
		if !out.Success {
			t.Fatalf("%s: %s", path, out.Message)
		}
	}
	if key, ok := got["/end-away"]; !ok || key != "" {
		t.Errorf("the other host was reached: %v, and received the key %q", ok, key)
	}
	if got["/end-here"] != "k3y" {
		t.Errorf("the same host received %q, want the key", got["/end-here"])
	}
}
