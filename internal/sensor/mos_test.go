package sensor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
)

// fakeMOS answers like a MOS NAS API and records every request it serves, so
// tests can assert what was asked — and, just as importantly, what never was:
// a sleeping disk must not be asked for its SMART, and an area that is off
// must not cost a request at all.
type fakeMOS struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	requests []string // "METHOD path?query|Authorization" per served request

	// Bodies per endpoint; a nil body makes the endpoint answer 500, which is
	// how the failure cases are built. smartBody is keyed by disk name.
	disksBody   any
	smartBody   map[string]any
	sensorsBody any
	poolsBody   any
}

func newFakeMOS(t *testing.T) *fakeMOS {
	t.Helper()
	f := &fakeMOS{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", f.serve)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.t = t
	return f
}

func (f *fakeMOS) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI()+"|"+r.Header.Get("Authorization"))
	f.mu.Unlock()

	path := r.URL.Path
	switch {
	case path == "/api/v1/disks":
		f.answer(w, f.disksBody)
	case strings.HasPrefix(path, "/api/v1/disks/") && strings.HasSuffix(path, "/smart"):
		name := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/disks/"), "/smart")
		body, ok := f.smartBody[name]
		if !ok {
			http.Error(w, "no such disk", http.StatusNotFound)
			return
		}
		f.answer(w, body)
	case path == "/api/v1/mos/sensors":
		f.answer(w, f.sensorsBody)
	case path == "/api/v1/pools":
		f.answer(w, f.poolsBody)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// answer writes body as JSON, or a 500 when the body is nil.
func (f *fakeMOS) answer(w http.ResponseWriter, body any) {
	if body == nil {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeMOS) served() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// mosSensor builds a MOS sensor pointed at the fake. The token is "tok" unless
// the options say otherwise; the area toggles default to what the probe
// defaults to, so tests only name the ones they care about.
func mosSensor(target string, opts model.Options) model.Sensor {
	if opts == nil {
		opts = model.Options{}
	}
	if _, ok := opts["token"]; !ok {
		opts["token"] = "tok"
	}
	return model.Sensor{Name: "nas", Type: model.SensorMOS, Target: target,
		Interval: 300, Timeout: 10, Retries: 1, Options: opts}
}

// mosDiskBody is one disk as GET /disks lists it.
func mosDiskBody(name, powerStatus string, temp *float64) map[string]any {
	d := map[string]any{"name": name, "type": "sata", "powerStatus": powerStatus}
	if temp != nil {
		d["temperature"] = *temp
	}
	return d
}

// mosSmartBody is GET /disks/{name}/smart. A nil smartStatus means PASSED.
func mosSmartBody(temp, errorCount, powerOnHours *float64) map[string]any {
	s := map[string]any{"smartStatus": "PASSED", "warning": false}
	if temp != nil {
		s["temperature"] = map[string]any{"current": *temp}
	}
	if errorCount != nil {
		s["errorCount"] = *errorCount
	}
	if powerOnHours != nil {
		s["powerOnHours"] = *powerOnHours
	}
	return s
}

func f64(v float64) *float64 { return &v }

func TestMOSHappyPath(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{
		mosDiskBody("sda", "active", f64(40)),
		mosDiskBody("sdb", "active", f64(45)),
	}
	f.smartBody = map[string]any{
		"sda": mosSmartBody(f64(40), f64(0), f64(1000)),
		"sdb": mosSmartBody(f64(45), f64(0), f64(2000)),
	}
	f.sensorsBody = map[string]any{
		"temperature": []any{map[string]any{"name": "CPU", "value": 50.0, "unit": "°C"}},
		"power": []any{
			map[string]any{"name": "PSU1", "value": 25.0, "unit": "W"},
			map[string]any{"name": "PSU2", "value": 15.0, "unit": "W"},
		},
	}
	f.poolsBody = []any{
		map[string]any{"id": "p1", "name": "tank", "status": map[string]any{"mounted": true}},
		map[string]any{"id": "p2", "name": "vault", "status": map[string]any{"mounted": true}},
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"temperature": true, "power": true, "pools": true,
	}))

	want := "2 disks · hottest 45 °C · SMART ok · system 50 °C · 40 W · 2/2 pools mounted"
	if !out.Success || out.Message != want {
		t.Fatalf("got %v %q, want %q", out.Success, out.Message, want)
	}
	wantMetrics := map[string]float64{
		"temp": 45, "smart_warning": 0, "smart_failed": 0, "errors": 0, "power_on_hours": 2000,
		"sys_temp": 50, "power": 40, "pool_problem": 0,
	}
	if len(out.Metrics) != len(wantMetrics) {
		t.Errorf("metrics = %v, want keys of %v", out.Metrics, wantMetrics)
	}
	for k, v := range wantMetrics {
		if got, ok := out.Metrics[k]; !ok || got != v {
			t.Errorf("metric %s = %v (%v), want %v", k, got, ok, v)
		}
	}

	// Every request carries the token; the disk list keeps sleeping disks
	// visible without waking them; SMART is never asked to wake a disk.
	served := f.served()
	if len(served) != 5 {
		t.Fatalf("served %d requests, want 5: %q", len(served), served)
	}
	for _, req := range served {
		if !strings.HasSuffix(req, "|Bearer tok") {
			t.Errorf("request without the token: %q", req)
		}
		if strings.Contains(req, "wakeUp=true") {
			t.Errorf("a disk was asked to wake up: %q", req)
		}
	}
	if !strings.Contains(served[0], "/api/v1/disks?skipStandby=false&performance=true") {
		t.Errorf("disk list query = %q, want skipStandby=false&performance=true", served[0])
	}
	for _, req := range served[1:3] {
		if !strings.Contains(req, "/smart?wakeUp=false") {
			t.Errorf("SMART request = %q, want wakeUp=false", req)
		}
	}
}

func TestMOSSleepingDisksAreNeverWoken(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{
		mosDiskBody("sda", "active", f64(40)),
		mosDiskBody("sdb", "standby", nil),
	}
	f.smartBody = map[string]any{
		"sda": mosSmartBody(f64(40), f64(0), f64(1000)),
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	want := "2 disks · hottest 40 °C · SMART ok (sdb sleeping)"
	if !out.Success || out.Message != want {
		t.Fatalf("got %v %q, want %q", out.Success, out.Message, want)
	}
	// The standby disk is named in the note and never asked for its SMART.
	for _, req := range f.served() {
		if strings.Contains(req, "/disks/sdb/") {
			t.Errorf("a sleeping disk was queried: %q", req)
		}
	}
}

func TestMOSAllDisksAsleep(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{
		mosDiskBody("sda", "sleeping", nil),
		mosDiskBody("sdb", "standby", nil),
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	want := "2 disks (sda, sdb sleeping)"
	if !out.Success || out.Message != want {
		t.Fatalf("got %v %q, want %q", out.Success, out.Message, want)
	}
	if len(out.Metrics) != 0 {
		t.Errorf("asleep disks produced metrics: %v", out.Metrics)
	}
	for _, req := range f.served() {
		if strings.Contains(req, "/smart") {
			t.Errorf("an asleep disk was queried for SMART: %q", req)
		}
	}
}

func TestMOSSleepingBetweenListAndQuestion(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{mosDiskBody("sda", "active", f64(40))}
	// MOS listed the disk as active, but by the time SMART is asked it fell
	// asleep: the answer says so and carries no values.
	f.smartBody = map[string]any{"sda": map[string]any{"sleeping": true}}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	want := "1 disk · hottest 40 °C (sda sleeping)"
	if !out.Success || out.Message != want {
		t.Fatalf("got %v %q, want %q", out.Success, out.Message, want)
	}
}

func TestMOSSMARTFailed(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{mosDiskBody("sda", "active", f64(40))}
	smart := mosSmartBody(f64(40), f64(0), f64(500))
	smart["smartStatus"] = "FAILED"
	f.smartBody = map[string]any{"sda": smart}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	if out.Success {
		t.Fatalf("a FAILED disk passed: %q", out.Message)
	}
	if !strings.Contains(out.Message, "sda: SMART status FAILED") {
		t.Errorf("message = %q, want the failed disk named", out.Message)
	}
	if out.Err == nil || out.Err.Error() != "sda: SMART status FAILED" {
		t.Errorf("Err = %v, want the first problem", out.Err)
	}
	if got := out.Metrics["smart_warning"]; got != 0 {
		t.Errorf("smart_warning = %v, want 0 (the disk failed, it did not warn)", got)
	}
	// The detail window calls SMART healthy unless a metric says otherwise.
	if got := out.Metrics["smart_failed"]; got != 1 {
		t.Errorf("smart_failed = %v, want 1", got)
	}
}

func TestMOSSMARTWarning(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{mosDiskBody("sda", "active", f64(35))}
	smart := mosSmartBody(f64(35), f64(0), f64(500))
	smart["warning"] = true
	f.smartBody = map[string]any{"sda": smart}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	if out.Success {
		t.Fatalf("a warned disk passed: %q", out.Message)
	}
	if !strings.Contains(out.Message, "sda: SMART warning") {
		t.Errorf("message = %q, want the warned disk named", out.Message)
	}
	if got := out.Metrics["smart_warning"]; got != 1 {
		t.Errorf("smart_warning = %v, want 1", got)
	}
}

func TestMOSerrorCountIsANote(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{mosDiskBody("sda", "active", f64(35))}
	f.smartBody = map[string]any{
		"sda": mosSmartBody(f64(35), f64(3), f64(500)),
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	if !out.Success {
		t.Fatalf("reported errors should be a note, not a failure: %q", out.Message)
	}
	if !strings.Contains(out.Message, "sda: 3 reported errors") {
		t.Errorf("message = %q, want the error count named", out.Message)
	}
	if got := out.Metrics["errors"]; got != 3 {
		t.Errorf("errors = %v, want 3", got)
	}
}

func TestMOSPoolUnmounted(t *testing.T) {
	f := newFakeMOS(t)
	f.poolsBody = []any{
		map[string]any{"id": "p1", "name": "tank", "status": map[string]any{"mounted": true}},
		map[string]any{"id": "p2", "name": "data", "status": map[string]any{"mounted": false}},
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"disks": false, "smart": false, "pools": true,
	}))

	if out.Success {
		t.Fatalf("an unmounted pool passed: %q", out.Message)
	}
	if !strings.Contains(out.Message, `pool "data" is not mounted`) {
		t.Errorf("message = %q, want the pool named", out.Message)
	}
	if got := out.Metrics["pool_problem"]; got != 1 {
		t.Errorf("pool_problem = %v, want 1", got)
	}
}

func TestMOSPoolNamedByID(t *testing.T) {
	f := newFakeMOS(t)
	f.poolsBody = []any{
		// No name: the id stands in. Both empty: a faceless problem.
		map[string]any{"id": "spare", "status": map[string]any{"mounted": false}},
		map[string]any{"status": map[string]any{"mounted": false}},
	}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"disks": false, "smart": false, "pools": true,
	}))

	if out.Success {
		t.Fatalf("unmounted pools passed: %q", out.Message)
	}
	for _, want := range []string{`pool "spare" is not mounted`, "a pool is not mounted"} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message = %q, want it to name %q", out.Message, want)
		}
	}
}

func TestMOSDisksFetchFailure(t *testing.T) {
	f := newFakeMOS(t) // disksBody nil → 500

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	if out.Success || !strings.Contains(out.Message, "could not read the disk list") {
		t.Fatalf("got %v %q, want a failed disk-list read", out.Success, out.Message)
	}
}

func TestMOSPoolsFetchFailure(t *testing.T) {
	f := newFakeMOS(t) // poolsBody nil → 500

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"disks": false, "smart": false, "pools": true,
	}))

	if out.Success || !strings.Contains(out.Message, "could not read the pools") {
		t.Fatalf("got %v %q, want a failed pools read", out.Success, out.Message)
	}
}

func TestMOSSensorsFetchFailureIsANote(t *testing.T) {
	f := newFakeMOS(t) // sensorsBody nil → 500
	f.disksBody = []any{mosDiskBody("sda", "active", f64(40))}
	f.smartBody = map[string]any{"sda": mosSmartBody(f64(40), f64(0), f64(1000))}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"temperature": true,
	}))

	if !out.Success {
		t.Fatalf("a sensor-read failure must be a note, not a verdict: %q", out.Message)
	}
	if !strings.Contains(out.Message, "sensors:") {
		t.Errorf("message = %q, want the sensor failure named", out.Message)
	}
}

func TestMOSAreaGating(t *testing.T) {
	f := newFakeMOS(t)
	f.disksBody = []any{mosDiskBody("sda", "active", f64(40))}
	f.smartBody = map[string]any{"sda": mosSmartBody(f64(40), f64(0), f64(1000))}
	f.sensorsBody = map[string]any{"temperature": []any{}, "power": []any{}}

	// Temperature and power off: the sensors endpoint is never asked.
	MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))
	for _, req := range f.served() {
		if strings.Contains(req, "/mos/sensors") || strings.Contains(req, "/api/v1/pools") {
			t.Errorf("an area that is off cost a request: %q", req)
		}
	}

	// Both on, but MOS has neither group mapped: a note, not a failure.
	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"temperature": true, "power": true,
	}))
	if !out.Success {
		t.Fatalf("empty sensor groups failed the probe: %q", out.Message)
	}
	for _, want := range []string{"no temperature sensors mapped in MOS", "no power sensors mapped in MOS"} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message = %q, want it to carry %q", out.Message, want)
		}
	}
}

func TestMOSDisksOffIgnoresListedTemperatures(t *testing.T) {
	f := newFakeMOS(t)
	// The listing carries a hot 99 °C, but the disks area is off; only the
	// SMART reading (41 °C) may become the temperature metric. The listing is
	// still read — SMART needs it — without asking for live temperatures.
	f.disksBody = []any{mosDiskBody("sda", "active", f64(99))}
	f.smartBody = map[string]any{"sda": mosSmartBody(f64(41), f64(0), f64(1000))}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, model.Options{
		"disks": false,
	}))

	if !out.Success {
		t.Fatalf("probe failed: %q", out.Message)
	}
	if got := out.Metrics["temp"]; got != 41 {
		t.Errorf("temp = %v, want the SMART reading 41", got)
	}
	for _, req := range f.served() {
		if strings.Contains(req, "/api/v1/disks?") && !strings.Contains(req, "performance=false") {
			t.Errorf("disk list with the disks area off = %q, want performance=false", req)
		}
	}
}

func TestMOSRemovableMediaIsSkipped(t *testing.T) {
	f := newFakeMOS(t)
	stick := mosDiskBody("stick", "active", f64(50))
	stick["type"] = "usb"
	removable := mosDiskBody("sdcard", "active", f64(50))
	removable["removable"] = true
	f.disksBody = []any{
		mosDiskBody("sda", "active", f64(40)),
		stick,
		removable,
	}
	f.smartBody = map[string]any{"sda": mosSmartBody(f64(40), f64(0), f64(1000))}

	out := MOSProber{}.Run(context.Background(), mosSensor(f.srv.URL, nil))

	if !strings.HasPrefix(out.Message, "1 disk ·") {
		t.Errorf("message = %q, want only the real disk counted", out.Message)
	}
	for _, req := range f.served() {
		if strings.Contains(req, "/disks/stick/") || strings.Contains(req, "/disks/sdcard/") {
			t.Errorf("removable media was queried: %q", req)
		}
	}
}

func TestMOSValidate(t *testing.T) {
	p := MOSProber{}
	cases := []struct {
		name    string
		sensor  model.Sensor
		wantErr string // "" means the sensor must validate
	}{
		{
			name:   "defaults",
			sensor: mosSensor("nas.local", nil),
		},
		{
			name:    "https prefix",
			sensor:  mosSensor("https://nas.local:8081", nil),
			wantErr: "",
		},
		{
			name:    "bare IPv6",
			sensor:  mosSensor("[::1]:8081", nil),
			wantErr: "",
		},
		{
			name:    "missing token",
			sensor:  model.Sensor{Type: model.SensorMOS, Target: "nas.local"},
			wantErr: "an API token is required",
		},
		{
			name: "every area off",
			sensor: mosSensor("nas.local", model.Options{
				"disks": false, "smart": false, "temperature": false, "power": false, "pools": false,
			}),
			wantErr: "pick at least one area",
		},
		{
			name:    "empty target",
			sensor:  mosSensor("", nil),
			wantErr: "target is required",
		},
		{
			name:    "port out of range",
			sensor:  mosSensor("nas.local:99999", nil),
			wantErr: "port must be a number",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Validate(validSensor(tc.sensor))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate rejected a usable sensor: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestMOSRunRejectsBadConfig(t *testing.T) {
	// Run must not trust Validate: a sensor saved before the token rule, or a
	// target that stopped parsing, fails here too.
	out := MOSProber{}.Run(context.Background(), model.Sensor{Type: model.SensorMOS, Target: ""})
	if out.Success || !strings.Contains(out.Message, "target is required") {
		t.Errorf("got %v %q, want the bad target rejected", out.Success, out.Message)
	}
	out = MOSProber{}.Run(context.Background(), mosSensor("nas.local", model.Options{"token": "  "}))
	if out.Success || !strings.Contains(out.Message, "an API token is required") {
		t.Errorf("got %v %q, want the missing token rejected", out.Success, out.Message)
	}
}
