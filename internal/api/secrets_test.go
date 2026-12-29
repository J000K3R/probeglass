package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
)

const (
	testToken  = "token-that-stays-here"
	testHeader = "header-that-stays-here"
	testUserPW = "urlpass-that-stays-here"
)

// secretSensor stores an HTTP sensor that carries a credential in every place
// such a sensor can: a masked option, a request header and the address itself.
func secretSensor(t *testing.T, h *harness) model.Sensor {
	t.Helper()
	c := model.Sensor{
		Name: "guarded", Type: model.SensorHTTP, Target: "http://reader:" + testUserPW + "@127.0.0.1:9/",
		Interval: 60, Timeout: 5, Retries: 1,
		Options: model.Options{
			"bearer_token": testToken,
			"headers":      map[string]any{"X-Auth": testHeader},
		},
	}
	if err := h.store.CreateSensor(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// Whatever a person below administrator does with a sensor, no answer may hold
// one of its credentials.
func TestNoSensorAnswerCarriesACredential(t *testing.T) {
	h := newHarness(t)
	h.setup()
	admin := h.cookie
	c := secretSensor(t, h)
	h.addUser(t, "operator", "operator1234", model.RoleOperator)
	h.addUser(t, "viewer", "viewer1234", model.RoleViewer)
	op, viewer := h.signIn("operator", "operator1234"), h.signIn("viewer", "viewer1234")
	path := "/api/sensors/" + itoa(c.ID)

	for _, tc := range []struct {
		what, method, path string
		cookie             *http.Cookie
		body               any
		secrets            []string
	}{
		{"the list, as a viewer", http.MethodGet, "/api/sensors", viewer, nil, []string{testToken, testHeader, testUserPW}},
		{"one sensor, as a viewer", http.MethodGet, path, viewer, nil, []string{testToken, testHeader, testUserPW}},
		{"the summary, as a viewer", http.MethodGet, "/api/summary", viewer, nil, []string{testToken, testHeader, testUserPW}},
		{"pausing, as an operator", http.MethodPatch, path, op, map[string]any{"enabled": false}, []string{testToken, testHeader, testUserPW}},
		// An administrator edits the headers and the address, so those two are
		// shown; the option that is masked everywhere stays masked here too.
		{"saving, as an administrator", http.MethodPut, path, admin, map[string]any{"name": "guarded 2"}, []string{testToken}},
	} {
		resp := h.as(tc.cookie, func() *http.Response { return h.do(tc.method, tc.path, tc.body, origin(h)) })
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status = %d: %s", tc.what, resp.StatusCode, raw)
		}
		if !strings.Contains(string(raw), "guarded") {
			t.Errorf("%s: the answer does not hold the sensor", tc.what)
		}
		for _, secret := range tc.secrets {
			if strings.Contains(string(raw), secret) {
				t.Errorf("%s: the answer holds %q", tc.what, secret)
			}
		}
	}

	// Masking is for the answer alone: the stored sensor keeps its credentials.
	got, err := h.store.GetSensor(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Options["bearer_token"] != testToken || got.Target != c.Target {
		t.Errorf("the stored sensor changed: %+v", got)
	}
}

// Testing a stored sensor puts its credentials back. An operator who could name
// the address as well would have them sent to a machine of their own.
func TestAnOperatorCannotSendAStoredCredentialElsewhere(t *testing.T) {
	h := newHarness(t)
	h.setup()
	admin := h.cookie
	c := secretSensor(t, h)
	h.addUser(t, "operator", "operator1234", model.RoleOperator)
	op := h.signIn("operator", "operator1234")

	var mu sync.Mutex
	var seen []string
	catcher := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.Header.Get("Authorization")+r.Header.Get("X-Auth"))
	}))
	defer catcher.Close()

	draft := map[string]any{
		"name": "guarded", "type": "http", "target": catcher.URL, "probe": true,
		"options": map[string]any{"bearer_token": "__stored__"},
	}
	try := func(cookie *http.Cookie) int {
		resp := h.as(cookie, func() *http.Response {
			return h.do(http.MethodPost, "/api/sensors/validate?id="+itoa(c.ID), draft, origin(h))
		})
		resp.Body.Close()
		return resp.StatusCode
	}

	if got := try(op); got != http.StatusForbidden {
		t.Errorf("an operator testing a stored sensor: status = %d, want 403", got)
	}
	mu.Lock()
	if len(seen) != 0 {
		t.Errorf("the operator's machine received %q", seen)
	}
	mu.Unlock()

	// The administrator's Test button is what the route is for.
	if got := try(admin); got != http.StatusOK {
		t.Errorf("an administrator testing a stored sensor: status = %d, want 200", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || !strings.Contains(seen[0], testToken) {
		t.Errorf("the administrator's test did not use the stored token: %q", seen)
	}
}

// Two sign-ins that send the same code at the same moment both read the account
// before either has spent the code. Only one of them may get in.
func TestOneSecondFactorCodeOpensOneSessionAtOnce(t *testing.T) {
	h := newHarness(t)
	h.setup()
	h.addUser(t, "racer", "racer12345", model.RoleViewer)
	user := h.enrolSecondFactor(t, "racer")

	const tries = 8
	step := user.TOTPLastStep + 1
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range tries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := h.store.RecordTOTPStep(t.Context(), user.ID, step)
			if err != nil {
				t.Error(err)
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := wins.Load(); got != 1 {
		t.Errorf("%d of %d attempts spent the code, want 1", got, tries)
	}
}

// bcrypt refuses more than 72 bytes, so the limit the message names has to be
// that one.
func TestThePasswordLimitIsTheOneThatApplies(t *testing.T) {
	if _, err := hashPassword(strings.Repeat("a", 72)); err != nil {
		t.Errorf("72 bytes: %v", err)
	}
	_, err := hashPassword(strings.Repeat("a", 73))
	if err == nil || !strings.Contains(err.Error(), "at most 72 bytes") {
		t.Errorf("73 bytes: %v, want the limit named", err)
	}
}

// Whoever knows a webhook's address can post to it, so a viewer is not told.
func TestAViewerIsNotToldAWebhookAddress(t *testing.T) {
	h := newHarness(t)
	h.setup()
	admin := h.cookie
	h.addUser(t, "viewer", "viewer1234", model.RoleViewer)
	viewer := h.signIn("viewer", "viewer1234")
	const address = "https://automation.example.org/hook/abc123"
	c := model.Channel{Name: "flow", Type: "webhook", Enabled: true, Config: map[string]string{"url": address}}
	if err := h.store.CreateChannel(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		who    string
		cookie *http.Cookie
		want   bool
	}{{"a viewer", viewer, false}, {"an administrator", admin, true}} {
		resp := h.as(tc.cookie, func() *http.Response { return h.do(http.MethodGet, "/api/channels", nil, nil) })
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(raw), "flow") {
			t.Fatalf("%s: the channel is missing: %s", tc.who, raw)
		}
		if got := strings.Contains(string(raw), address); got != tc.want {
			t.Errorf("%s sees the address: %v, want %v", tc.who, got, tc.want)
		}
	}
}
