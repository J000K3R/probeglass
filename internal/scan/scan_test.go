package scan

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

func TestValidateCIDRAcceptsOnlySmallPrivateNetworks(t *testing.T) {
	ips, err := ValidateCIDR("192.168.1.0/24")
	if err != nil {
		t.Fatalf("a /24 was refused: %v", err)
	}
	if len(ips) != 254 || ips[0].String() != "192.168.1.1" || ips[253].String() != "192.168.1.254" {
		t.Errorf("a /24 produced %d addresses from %s to %s", len(ips), ips[0], ips[len(ips)-1])
	}

	// A host address with a /24 still means the network it is in, not the tail
	// that starts at that host.
	ips, err = ValidateCIDR("192.168.1.5/24")
	if err != nil || len(ips) != 254 || ips[0].String() != "192.168.1.1" {
		t.Errorf("192.168.1.5/24 produced %d addresses starting at %v (%v)", len(ips), ips[0], err)
	}

	if ips, err := ValidateCIDR("192.168.1.5"); err != nil || len(ips) != 1 || ips[0].String() != "192.168.1.5" {
		t.Errorf("a single host produced %v (%v)", ips, err)
	}

	for _, bad := range []string{"", "8.8.8.0/24", "192.168.0.0/16", "fd00::/64", "not-a-net"} {
		if _, err := ValidateCIDR(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestSuggestionsFollowThePortsAndTheDevice(t *testing.T) {
	host := Host{
		IP: "192.168.1.10", Ports: []int{22, 80, 443, 445, 8006, 8096, 8123},
		TLS:      map[int]bool{443: true, 8006: true},
		SysDescr: "QNAP QTS 5.1", TemplateIDs: []string{"qnap", "home-assistant", "jellyfin"},
	}
	found := suggestions(host, model.Options{"community": "homelab", "version": "2c"})
	byKey := map[string]Suggestion{}
	for _, s := range found {
		byKey[s.Key] = s
		if s.Type == model.SensorSNMP && s.Options["community"] != "homelab" {
			t.Errorf("%s did not carry the scan's SNMP community: %v", s.Key, s.Options)
		}
	}
	for _, key := range []string{"ping", "http-80", "http-443", "http-8006", "tls-443", "snmp-uptime", "qnap.cpu_temp",
		"jellyfin.health", "home-assistant.web", "ssh", "smb"} {
		if _, ok := byKey[key]; !ok {
			t.Errorf("no %q suggestion; have %v", key, byKey)
		}
	}
	if got := byKey["http-443"]; got.Target != "https://192.168.1.10:443/" {
		t.Errorf("the HTTPS target is %q", got.Target)
	}
	// A port a template claims gets the template's check, not a bare one.
	if _, ok := byKey["http-8096"]; ok {
		t.Errorf("Jellyfin's port got a generic web check next to its health check")
	}
	if got := byKey["jellyfin.health"]; got.Target != "http://192.168.1.10:8096/health" || got.Template == "" {
		t.Errorf("the Jellyfin check is %+v", got)
	}
	// Proxmox speaks HTTPS on 8006, and the scan asked rather than guessed.
	if got := byKey["http-8006"]; got.Target != "https://192.168.1.10:8006/" || got.LabelArgs["port"] != "8006" {
		t.Errorf("the 8006 check is %+v", got)
	}
	if !byKey["smb"].Off || byKey["ssh"].Off || byKey["ping"].Off {
		t.Errorf("SMB should start unticked, SSH and ping ticked")
	}
	uptimes := 0
	for _, s := range found {
		if s.Options.Str("oid", "") == "1.3.6.1.2.1.1.3.0" {
			uptimes++
		}
	}
	if uptimes != 1 {
		t.Errorf("uptime is offered %d times", uptimes)
	}
	if got := byKey["qnap.cpu_temp"]; !strings.HasPrefix(got.Target, "192.168.1.10") {
		t.Errorf("the template check target is %q", got.Target)
	}
}

func TestScanPortsFindsAListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	found := scanPorts(ctx, net.ParseIP("127.0.0.1"), []int{port, 1})
	if len(found) != 1 || found[0] != port {
		t.Errorf("scanPorts found %v, want [%d]", found, port)
	}
}

func TestTemplateChecksThatNeedAKeyAreLeftToTheCatalogue(t *testing.T) {
	host := Host{IP: "192.168.1.20", Ports: []int{8989}, TemplateIDs: []string{"sonarr"}}
	for _, s := range suggestions(host, nil) {
		if s.Key == "sonarr.api" || strings.HasPrefix(s.Key, "sonarr.") && s.Type == model.SensorHTTP {
			t.Errorf("a check that needs Sonarr's API key was offered: %+v", s)
		}
	}
}

func TestPortOf(t *testing.T) {
	for target, want := range map[string]int{
		"http://h:8096/health": 8096, "https://h/": 443, "http://h/admin/": 80, "h:1883": 1883, "h": 0,
	} {
		if got := portOf(target); got != want {
			t.Errorf("portOf(%q) = %d, want %d", target, got, want)
		}
	}
}

func TestTLSPortsTellsHTTPSFromHTTP(t *testing.T) {
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	sp := secure.Listener.Addr().(*net.TCPAddr).Port
	pp := plain.Listener.Addr().(*net.TCPAddr).Port
	webPorts[sp], webPorts[pp] = true, true
	defer func() { delete(webPorts, sp); delete(webPorts, pp) }()
	got := tlsPorts(context.Background(), net.ParseIP("127.0.0.1"), []int{sp, pp})
	if !got[sp] || got[pp] {
		t.Errorf("tlsPorts = %v, want only %d", got, sp)
	}
}
