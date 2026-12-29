package scan

import (
	"strings"
	"testing"
)

func TestParseARPKeepsResolvedEntries(t *testing.T) {
	table := parseARP(strings.NewReader(`IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         3c:a6:2f:11:22:33     *        eth0
192.168.1.20     0x1         0x0         00:00:00:00:00:00     *        eth0
192.168.1.30     0x1         0x2         da:a1:19:aa:bb:cc     *        eth0
`))
	if len(table) != 2 || table["192.168.1.1"] != "3C:A6:2F:11:22:33" || table["192.168.1.30"] == "" {
		t.Fatalf("table = %v", table)
	}
	if randomMAC(table["192.168.1.1"]) || !randomMAC(table["192.168.1.30"]) {
		t.Fatal("only the second address is locally administered")
	}
}

func TestParseNBStatPicksTheMachineName(t *testing.T) {
	b := []byte{0x13, 0x37, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0x20}
	b = append(b, []byte(strings.Repeat("CK", 1)+strings.Repeat("AA", 15))...)
	b = append(b, 0, 0, 0x21, 0, 1, 0, 0, 0, 0, 0, 0x41, 2)
	entry := func(name string, suffix byte, flags uint16) []byte {
		e := []byte(name + strings.Repeat(" ", 15-len(name)))
		return append(e, suffix, byte(flags>>8), byte(flags))
	}
	b = append(b, entry("WORKGROUP", 0x00, 0x8400)...)
	b = append(b, entry("NAS", 0x00, 0x0400)...)
	if got := parseNBStat(b); got != "NAS" {
		t.Fatalf("name = %q", got)
	}
}

func TestCleanTitleDropsEmptyWords(t *testing.T) {
	if got := cleanTitle("  FRITZ!Box\n 7590 "); got != "FRITZ!Box 7590" {
		t.Fatalf("got %q", got)
	}
	if got := cleanTitle("Login"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := cleanTitle("Pi-hole &amp; more"); got != "Pi-hole & more" {
		t.Fatalf("got %q", got)
	}
}

func TestCleanTitleCutsBetweenCharacters(t *testing.T) {
	// The ä takes bytes 80 and 81, so a cut at 80 bytes would split it.
	ascii := strings.Repeat("a", 79)
	if got := cleanTitle(ascii + "ä"); got != ascii {
		t.Errorf("cleanTitle = %q, want the 79 characters before the ä", got)
	}
	// One that ends exactly at the limit stays.
	if got := cleanTitle(ascii[:78] + "äb"); got != ascii[:78]+"ä" {
		t.Errorf("cleanTitle = %q, want the ä kept", got)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name    string
		host    Host
		gateway bool
		kind    string
		os      string
		monitor bool
	}{
		{"fritzbox", Host{Title: "FRITZ!Box", Ports: []int{53, 80, 443}}, true, KindRouter, "FRITZ!OS", true},
		{"synology", Host{Title: "nas - Synology DiskStation", Ports: []int{5000, 5001}}, false, KindNAS, "Synology DSM", true},
		{"proxmox", Host{Ports: []int{22, 8006}, SSH: "SSH-2.0-OpenSSH_9.2p1 Debian-2+deb12u3"}, false, KindHypervisor, "Proxmox VE", true},
		{"debian server", Host{Ports: []int{22}, SSH: "SSH-2.0-OpenSSH_9.2p1 Debian-2+deb12u3"}, false, KindServer, "Debian", true},
		{"printer", Host{Vendor: "Brother", Ports: []int{80, 631}}, false, KindPrinter, "", true},
		{"iphone", Host{MDNSName: "Nicos-iPhone", MAC: "DA:A1:19:00:00:01", RandomMAC: true}, false, KindPhone, "", false},
		{"private mac", Host{MAC: "DA:A1:19:00:00:01", RandomMAC: true}, false, KindPhone, "", false},
		{"windows pc", Host{NetBIOSName: "DESKTOP-1", TTL: 128, Ports: []int{445}}, false, KindComputer, "Windows", false},
		{"shelly", Host{Vendor: "Espressif (ESP32/ESP8266)", Ports: []int{80}}, false, KindSmartHome, "", true},
		{"silent", Host{TTL: 64}, false, KindUnknown, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := c.host
			h.IP = "192.168.1.10"
			h.TemplateIDs = templateIDs(h)
			h.Suggestions = suggestions(h, nil)
			classify(&h, c.gateway)
			judge(&h)
			if h.Kind != c.kind || h.OS != c.os || h.Monitor != c.monitor {
				t.Fatalf("kind=%q os=%q monitor=%v (reason %q)", h.Kind, h.OS, h.Monitor, h.Reason)
			}
			if !h.Monitor {
				for _, s := range h.Suggestions {
					if !s.Off {
						t.Fatalf("suggestion %s is ticked on a host not worth watching", s.Key)
					}
				}
			}
		})
	}
}

func TestSilentHostGetsATTLHint(t *testing.T) {
	h := Host{IP: "192.168.1.9", TTL: 128}
	classify(&h, false)
	if h.OSHint != "ttl128" || h.OS != "" {
		t.Fatalf("os=%q hint=%q", h.OS, h.OSHint)
	}
}

func TestClassifyHomeLab(t *testing.T) {
	cases := []struct {
		name    string
		host    Host
		gateway bool
		kind    string
		monitor bool
	}{
		{"unifi gateway", Host{Title: "UniFi OS", Ports: []int{53, 80, 443}}, true, KindRouter, true},
		{"server with apps", Host{Title: "MOS", Ports: []int{22, 1883, 2283, 7878, 8123, 8989}}, false, KindServer, true},
		{"mac with apps", Host{MDNSName: "Mac-mini", Ports: []int{22, 8096}}, false, KindServer, true},
		{"homepod", Host{MDNSName: "Homepod-Wohnzimmer", Ports: []int{53, 5000}}, false, KindMedia, false},
		{"sonos", Host{MDNSName: "Sonos-347E5CFBED96"}, false, KindMedia, false},
		{"access point", Host{Ports: []int{22}, SSH: "SSH-2.0-dropbear_2025.89"}, false, KindNetwork, true},
		{"switch", Host{Ports: []int{22}, TTL: 255}, false, KindNetwork, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := c.host
			h.IP = "192.168.1.10"
			h.TemplateIDs = templateIDs(h)
			classify(&h, c.gateway)
			h.Suggestions = suggestions(h, nil)
			judge(&h)
			if h.Kind != c.kind || h.Monitor != c.monitor {
				t.Fatalf("kind=%q monitor=%v reason=%q", h.Kind, h.Monitor, h.Reason)
			}
		})
	}
	h := Host{IP: "192.168.1.5", MDNSName: "MacBook-Neo", Ports: []int{5000}}
	classify(&h, false)
	for _, s := range suggestions(h, nil) {
		if s.Type == "http" {
			t.Fatalf("AirPlay on 5000 offered as a web page: %+v", s)
		}
	}
}

func TestAnApplianceKeepsOneWebCheckTicked(t *testing.T) {
	h := Host{IP: "192.168.1.1", Title: "UniFi OS", Ports: []int{80, 443, 8080, 8443},
		TLS: map[int]bool{443: true, 8443: true}}
	h.TemplateIDs = templateIDs(h)
	classify(&h, true)
	h.Suggestions = suggestions(h, nil)
	judge(&h)
	var ticked []string
	for _, s := range h.Suggestions {
		if s.Type == "http" && !s.Off {
			ticked = append(ticked, s.Key)
		}
	}
	if len(ticked) != 1 || ticked[0] != "http-443" {
		t.Fatalf("ticked web checks = %v", ticked)
	}
}

func TestErrorPagesAreNotApplications(t *testing.T) {
	for _, title := range []string{"HTTP Status 400 – Bad Request", "404 Not Found", "502 Bad Gateway", "Welcome to nginx!", "Apache2 Debian Default Page: It works"} {
		if got := cleanTitle(title); got != "" {
			t.Errorf("cleanTitle(%q) = %q", title, got)
		}
	}
	if got := cleanTitle("Vaultwarden Web"); got != "Vaultwarden Web" {
		t.Errorf("got %q", got)
	}
}

func TestOneApplicationOnTwoPortsIsOneSensor(t *testing.T) {
	h := Host{IP: "192.168.1.250", Ports: []int{22, 80, 443}, TLS: map[int]bool{443: true},
		Apps: map[int]string{80: "Pi-hole", 443: "Pi-hole"}}
	h.TemplateIDs = templateIDs(h)
	classify(&h, false)
	h.Suggestions = suggestions(h, nil)
	judge(&h)
	var ticked []string
	for _, s := range h.Suggestions {
		if s.Type == "http" && !s.Off {
			ticked = append(ticked, s.Target)
		}
	}
	if len(ticked) != 1 || ticked[0] != "https://192.168.1.250:443/" {
		t.Fatalf("ticked = %v", ticked)
	}
}

func TestVendorTableNamesCommonMakers(t *testing.T) {
	cases := map[string]string{
		"BC:24:11:00:00:01": "Proxmox (VM)",
		"B8:27:EB:00:00:01": "Raspberry Pi",
		"00:11:32:00:00:01": "Synology",
	}
	for mac, want := range cases {
		if got := vendorOf(mac); got != want {
			t.Errorf("vendorOf(%s) = %q, want %q", mac, got, want)
		}
	}
	h := Host{IP: "192.168.1.30", Vendor: "Navman New Zealand", Ports: []int{80}}
	classify(&h, false)
	if h.Kind == KindRouter {
		t.Fatal("a maker whose name contains avm is not a FRITZ!Box")
	}
}
