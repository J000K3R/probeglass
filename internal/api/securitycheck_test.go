package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func (h *harness) securityFindings() map[string]secFinding {
	h.t.Helper()
	resp := h.do(http.MethodGet, "/api/security-check", nil, nil)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET /api/security-check = %d: %s", resp.StatusCode, readBody(h.t, resp))
	}
	var out struct {
		Findings []secFinding   `json:"findings"`
		Summary  map[string]int `json:"summary"`
	}
	decode(h.t, resp, &out)
	byID := map[string]secFinding{}
	for _, f := range out.Findings {
		byID[f.ID] = f
	}
	return byID
}

// TestSecurityCheckOnAFreshInstallation: an administrator without a second
// factor and no backup schedule are the two things a fresh installation
// should be told, and the plain-HTTP connection from this machine is fine.
func TestSecurityCheckOnAFreshInstallation(t *testing.T) {
	h := newHarness(t)
	h.setup()
	got := h.securityFindings()

	if f := got["twofactor"]; f.Level != secWarn || len(f.Items) != 1 || f.Items[0] != testUser {
		t.Errorf("twofactor = %+v, want a warning naming %s", f, testUser)
	}
	if f := got["backups"]; f.Level != secWarn {
		t.Errorf("backups = %+v, want a warning while the schedule is off", f)
	}
	if f := got["https"]; f.Level != secInfo {
		t.Errorf("https = %+v, want info for plain HTTP to 127.0.0.1", f)
	}
}

// TestFailedSignInsShowUpInTheCheck ties the audit log to the check.
func TestFailedSignInsShowUpInTheCheck(t *testing.T) {
	h := newHarness(t)
	h.setup()
	for i := 0; i < 3; i++ {
		readBody(t, h.login(testUser, "wrong"))
	}
	if f := h.securityFindings()["signins"]; f.Level != secInfo || f.N != 3 {
		t.Errorf("signins = %+v, want info with 3 failures", f)
	}
}

func TestCapabilitiesBeyondTheNetworkOnesAreNamed(t *testing.T) {
	dir := t.TempDir()
	write := func(capEff string) {
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\tprobeglass\nCapEff:\t"+capEff+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := secProcStatus
	secProcStatus = filepath.Join(dir, "status")
	t.Cleanup(func() { secProcStatus = old })

	write("0000000000002400")
	if f := checkCapabilities(); f.Level != secOK {
		t.Errorf("net_raw and net_bind_service = %+v, want ok", f)
	}
	write("00000000000020c0") // setgid, setuid, net_raw
	f := checkCapabilities()
	if f.Level != secWarn || len(f.Items) != 2 || f.Items[0] != "SETGID" || f.Items[1] != "SETUID" {
		t.Errorf("setuid and setgid = %+v, want a warning naming both", f)
	}
}

func TestLocalHost(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.10:8080": true, "10.0.0.1": true, "localhost": true, "mos": true,
		"probeglass.lan": true, "nas.fritz.box": true, "[::1]:8080": true,
		"probeglass.example.com": false, "203.0.113.5": false,
	} {
		if got := localHost(host); got != want {
			t.Errorf("localHost(%q) = %v, want %v", host, got, want)
		}
	}
}
