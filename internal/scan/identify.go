package scan

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/tls"
	"embed"
	"encoding/binary"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/j000k3r/probeglass/internal/model"
)

// This file answers "what is this thing?" for a host the scan found, from
// whatever it gives away without being asked for credentials: its MAC address
// and the maker that address belongs to, the names it answers to (DNS, mDNS,
// NetBIOS), the title of its web page, its SSH greeting and the TTL of its
// echo reply. None of it is proof; together it is usually enough for a person
// to tell the NAS from the printer.

// Kinds a host can be sorted into. The dialog draws an icon and a label for each.
const (
	KindRouter     = "router"
	KindNAS        = "nas"
	KindServer     = "server"
	KindHypervisor = "hypervisor"
	KindPrinter    = "printer"
	KindUPS        = "ups"
	KindNetwork    = "network"
	KindSmartHome  = "smarthome"
	KindMedia      = "media"
	KindComputer   = "computer"
	KindPhone      = "phone"
	KindUnknown    = "unknown"
)

// --- MAC addresses -----------------------------------------------------------

// arpPath is where Linux keeps the neighbour table. It holds the LAN's MAC
// addresses only when the daemon shares the host's network (network_mode:
// host); behind a Docker bridge it lists the bridge's gateway and nothing else.
// There the host's own table helps, when the compose file mounts it under
// hostNetDir: the host forwarded every probe of the scan, so it resolved the
// MAC address of every device that answered.
var arpPath = "/proc/net/arp"

// arpTable reads the neighbour tables into address → MAC, keeping only the
// entries that resolved.
func arpTable() map[string]string {
	out := map[string]string{}
	for _, path := range []string{arpPath, filepath.Join(hostNetDir, "arp")} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		for ip, mac := range parseARP(f) {
			if out[ip] == "" {
				out[ip] = mac
			}
		}
		_ = f.Close()
	}
	return out
}

func parseARP(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		flags, err := strconv.ParseInt(strings.TrimPrefix(fields[2], "0x"), 16, 32)
		if err != nil || flags&0x2 == 0 || fields[3] == "00:00:00:00:00:00" {
			continue
		}
		out[fields[0]] = strings.ToUpper(fields[3])
	}
	return out
}

// randomMAC reports a locally administered address: phones, tablets and
// laptops make one up per network to not be followed around, so it says
// "mobile device" rather than naming a maker.
func randomMAC(mac string) bool {
	if len(mac) < 2 {
		return false
	}
	b, err := strconv.ParseUint(mac[:2], 16, 8)
	return err == nil && b&0x02 != 0
}

//go:embed oui
var ouiFiles embed.FS

var (
	ouiOnce  sync.Once
	ouiTable map[string]string
)

// vendorOf names the maker the IEEE assigned the address's first three bytes
// to. The table ships compressed in the binary (see cmd/ouigen); without it
// the answer is empty and the rest of the identification carries on.
func vendorOf(mac string) string {
	ouiOnce.Do(loadOUI)
	key := strings.ToUpper(strings.ReplaceAll(mac, ":", ""))
	if len(key) < 6 {
		return ""
	}
	return ouiTable[key[:6]]
}

func loadOUI() {
	ouiTable = map[string]string{}
	f, err := ouiFiles.Open("oui/oui.tsv.gz")
	if err != nil {
		return
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return
	}
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		prefix, name, ok := strings.Cut(sc.Text(), "\t")
		if ok && len(prefix) == 6 {
			ouiTable[prefix] = name
		}
	}
}

// --- names ---------------------------------------------------------------------

// netbiosName asks the host's NetBIOS name service for its name, which is what
// Windows PCs, Samba shares and most NAS boxes call themselves.
func netbiosName(ctx context.Context, ip net.IP) string {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", net.JoinHostPort(ip.String(), "137"))
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(700 * time.Millisecond))
	// A node status request for the wildcard name "*".
	query := []byte{0x13, 0x37, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0x20}
	name := append([]byte{'*'}, make([]byte, 15)...)
	for _, b := range name {
		query = append(query, 'A'+b>>4, 'A'+b&0x0f)
	}
	query = append(query, 0, 0, 0x21, 0, 1)
	if _, err := conn.Write(query); err != nil {
		return ""
	}
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil {
		return ""
	}
	return parseNBStat(buf[:n])
}

// parseNBStat picks the machine's own name out of a node status answer: the
// first unique name with the workstation suffix.
func parseNBStat(b []byte) string {
	if len(b) < 12 || binary.BigEndian.Uint16(b[6:8]) == 0 {
		return ""
	}
	i := 12
	for i < len(b) {
		l := int(b[i])
		if l == 0 {
			i++
			break
		}
		if l&0xc0 == 0xc0 {
			i += 2
			break
		}
		i += 1 + l
	}
	i += 10 // type, class, TTL, length
	if i >= len(b) {
		return ""
	}
	count := int(b[i])
	i++
	for k := 0; k < count && i+18 <= len(b); k++ {
		entry := b[i : i+18]
		i += 18
		flags := binary.BigEndian.Uint16(entry[16:18])
		if entry[15] == 0x00 && flags&0x8000 == 0 {
			return strings.TrimSpace(strings.TrimRight(string(entry[:15]), "\x00"))
		}
	}
	return ""
}

// mdnsName asks the host itself, on the multicast DNS port, what its name is.
// Apple devices, Linux with Avahi, printers and many smart-home gadgets answer
// a direct question there, and their answer ("Nicos-iPhone.local") is the name
// a person gave the device.
func mdnsName(ctx context.Context, ip net.IP) string {
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	reverse := strconv.Itoa(int(v4[3])) + "." + strconv.Itoa(int(v4[2])) + "." +
		strconv.Itoa(int(v4[1])) + "." + strconv.Itoa(int(v4[0])) + ".in-addr.arpa."
	qname, err := dnsmessage.NewName(reverse)
	if err != nil {
		return ""
	}
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 0x5047},
		Questions: []dnsmessage.Question{{Name: qname, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}},
	}
	wire, err := msg.Pack()
	if err != nil {
		return ""
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", net.JoinHostPort(ip.String(), "5353"))
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(700 * time.Millisecond))
	if _, err := conn.Write(wire); err != nil {
		return ""
	}
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		return ""
	}
	var reply dnsmessage.Message
	if err := reply.Unpack(buf[:n]); err != nil {
		return ""
	}
	for _, answer := range reply.Answers {
		if ptr, ok := answer.Body.(*dnsmessage.PTRResource); ok {
			return strings.TrimSuffix(strings.TrimSuffix(ptr.PTR.String(), "."), ".local")
		}
	}
	return ""
}

// --- what the services say ---------------------------------------------------

var titleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// webPage fetches the start page of a web port and returns its title and the
// Server header. The title is the single most telling thing a host says about
// itself: "FRITZ!Box 7590", "Synology DiskStation", "Proxmox Virtual Environment".
func webPage(ctx context.Context, ip net.IP, port int, secure bool) (title, server string) {
	scheme := "http"
	if secure {
		scheme = "https"
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // G402: reading a title, not trusting the host
			DisableKeepAlives: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Follow a login redirect on the same host, never off it.
			if len(via) >= 3 || req.URL.Hostname() != ip.String() {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		scheme+"://"+net.JoinHostPort(ip.String(), strconv.Itoa(port))+"/", nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("User-Agent", "ProbeGlass network scan")
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if m := titleRE.FindSubmatch(body); m != nil {
		title = cleanTitle(string(m[1]))
	}
	return title, strings.TrimSpace(resp.Header.Get("Server"))
}

// errorTitle matches the pages a server shows instead of an application:
// status codes, proxy errors and the web servers' own placeholders.
var errorTitle = regexp.MustCompile(`(?i)(^(http )?(status )?\d{3}\b|http status \d{3}|bad request|not found|forbidden|unauthori[sz]ed|bad gateway|service unavailable|gateway time-?out|internal server error|^error\b|welcome to nginx|apache2? .*default page|it works!|iis windows|test page)`)

// cleanTitle collapses whitespace and drops titles that say nothing.
func cleanTitle(raw string) string {
	t := strings.Join(strings.Fields(html.UnescapeString(raw)), " ")
	if errorTitle.MatchString(t) {
		return ""
	}
	switch strings.ToLower(t) {
	case "", "login", "log in", "sign in", "index", "home", "welcome", "loading", "loading...",
		"loading…", "redirect", "redirecting", "302 found", "301 moved permanently", "document",
		"403 forbidden", "webui", "404 not found", "400 bad request", "web ui", "untitled":
		return ""
	}
	if len(t) > 80 {
		// Cut before a character, never inside one.
		cut := 80
		for cut > 0 && !utf8.RuneStart(t[cut]) {
			cut--
		}
		t = t[:cut]
	}
	return t
}

// sshBanner reads the line an SSH server greets with, which names its
// software and usually the distribution it was built for.
func sshBanner(ctx context.Context, ip net.IP) string {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "22"))
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	line, err := bufio.NewReader(io.LimitReader(conn, 256)).ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "SSH-") {
		return ""
	}
	return line
}

// --- putting it together -------------------------------------------------------

// identify asks the host every question above that its open ports allow,
// in parallel, and fills in the host's names and clues.
func identify(ctx context.Context, ip net.IP, host *Host) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	run := func(f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	run(func() {
		name := reverseName(ctx, ip)
		mu.Lock()
		host.DNSName = name
		mu.Unlock()
	})
	run(func() {
		name := mdnsName(ctx, ip)
		mu.Lock()
		host.MDNSName = name
		mu.Unlock()
	})
	run(func() {
		name := netbiosName(ctx, ip)
		mu.Lock()
		host.NetBIOSName = name
		mu.Unlock()
	})
	if contains(host.Ports, 22) {
		run(func() {
			banner := sshBanner(ctx, ip)
			mu.Lock()
			host.SSH = banner
			mu.Unlock()
		})
	}
	// Every web port is asked for its page: on a server each one is usually
	// its own application, and its title names it.
	pages := 0
	for _, port := range host.Ports {
		if !isWebPort(port) || pages >= 40 {
			continue
		}
		pages++
		port := port
		run(func() {
			title, server := webPage(ctx, ip, port, host.TLS[port])
			mu.Lock()
			if title != "" {
				if host.Apps == nil {
					host.Apps = map[int]string{}
				}
				host.Apps[port] = title
			}
			if port == titlePort(host) {
				host.Title, host.Server = title, server
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	host.Name = firstNonEmpty(host.MDNSName, host.NetBIOSName, shortName(host.DNSName))
}

// titlePort is the web port whose start page says most about the host: the
// standard ports first, then the lowest other one.
func titlePort(host *Host) int {
	for _, p := range []int{443, 80, 5001, 5000, 8006, 8443, 8080} {
		if contains(host.Ports, p) {
			return p
		}
	}
	for _, p := range host.Ports {
		if webPorts[p] {
			return p
		}
	}
	return 0
}

// shortName drops the search domain a router appends ("nas.fritz.box" → "nas").
func shortName(fqdn string) string {
	if fqdn == "" {
		return ""
	}
	if net.ParseIP(fqdn) != nil {
		return fqdn
	}
	head, _, _ := strings.Cut(fqdn, ".")
	return head
}

// classify sorts the host into a kind and names its operating system and
// model as far as the clues allow. The order of the rules matters: what the
// device says about itself beats what its maker usually builds, which beats
// what its ports suggest.
func classify(host *Host, gateway bool) {
	text := strings.ToLower(strings.Join([]string{host.Title, host.Server, host.SysDescr}, " "))
	names := strings.ToLower(strings.Join([]string{host.MDNSName, host.NetBIOSName, host.DNSName}, " "))
	vendor := strings.ToLower(host.Vendor)
	ssh := strings.ToLower(host.SSH)
	has := func(s string, words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	port := func(p ...int) bool {
		for _, v := range p {
			if contains(host.Ports, v) {
				return true
			}
		}
		return false
	}
	set := func(kind, os, model string) {
		if host.Kind == "" {
			host.Kind = kind
		}
		if host.OS == "" {
			host.OS = os
		}
		if host.Model == "" {
			host.Model = model
		}
	}

	// A host that runs several applications is a server, whatever one of
	// them is called: Home Assistant in a container does not make the NAS a
	// smart-home gadget.
	if len(host.TemplateIDs) >= 3 {
		set(KindServer, "", host.Title)
	}

	// What the device says about itself.
	switch {
	case has(text, "fritz!repeater", "fritz!powerline"):
		set(KindNetwork, "FRITZ!OS", "FRITZ!Repeater")
	case has(text, "fritz!box"):
		set(KindRouter, "FRITZ!OS", "FRITZ!Box")
	case has(text, "opnsense"):
		set(KindRouter, "OPNsense", "")
	case has(text, "pfsense"):
		set(KindRouter, "pfSense", "")
	case has(text, "openwrt", "luci"):
		set(KindRouter, "OpenWrt", "")
	case has(text, "routeros", "mikrotik"): //nolint:misspell // RouterOS is MikroTik's operating system
		set(KindRouter, "RouterOS", "MikroTik")
	case has(text, "speedport", "easybox", "connect box", "vodafone station"):
		set(KindRouter, "", "")
	case has(text, "synology", "diskstation", "dsm"):
		set(KindNAS, "Synology DSM", "Synology DiskStation")
	case has(text, "qnap", "qts"):
		set(KindNAS, "QNAP QTS", "QNAP")
	case has(text, "truenas", "freenas"):
		set(KindNAS, "TrueNAS", "")
	case has(text, "unraid"):
		set(KindNAS, "Unraid", "")
	case has(text, "openmediavault"):
		set(KindNAS, "openmediavault", "")
	case has(text, "proxmox"):
		set(KindHypervisor, "Proxmox VE", "")
	case has(text, "esxi", "vmware"):
		set(KindHypervisor, "VMware ESXi", "")
	case has(text, "network management card", "powerchute", "smart-ups"):
		set(KindUPS, "", "APC")
	case has(text, "printer", "laserjet", "officejet", "deskjet", "envy", "pixma", "ecotank", "brother", "kyocera", "lexmark"):
		set(KindPrinter, "", "")
	case has(text, "home assistant"):
		set(KindSmartHome, "Home Assistant OS", "Home Assistant")
	case has(text, "shelly", "tasmota", "esphome", "wled", "hue"):
		set(KindSmartHome, "", "")
	case has(text, "unifi"):
		set(KindNetwork, "UniFi OS", "UniFi")
	case has(text, "pi-hole", "adguard"):
		set(KindServer, "", "")
	case has(text, "nanoleaf", "tradfri", "deconz", "zigbee"):
		set(KindSmartHome, "", "")
	// Ports that only one product uses say as much as a title.
	case port(8006) && host.Kind == "":
		set(KindHypervisor, "Proxmox VE", "")
	case port(8123) && host.Kind == "":
		set(KindSmartHome, "Home Assistant OS", "Home Assistant")
	}

	// The names people and makers give devices.
	switch {
	case has(names, "iphone", "ipad", "android", "galaxy", "pixel", "phone"):
		set(KindPhone, "", "")
	case has(names, "apple-tv", "appletv"):
		set(KindMedia, "tvOS", "Apple TV")
	case has(names, "homepod"):
		set(KindMedia, "", "HomePod")
	case has(names, "sonos"):
		set(KindMedia, "", "Sonos")
	case has(names, "chromecast", "firetv", "fire-tv", "bravia", "-tv", "fernseher", "roku"):
		set(KindMedia, "", "")
	case has(names, "macbook", "imac", "mac-mini", "macmini"):
		set(KindComputer, "macOS", "Mac")
	case host.RandomMAC && len(host.Ports) == 0:
		set(KindPhone, "", "")
	}

	// What the maker usually builds.
	switch {
	case has(vendor, "fritz!"):
		set(KindRouter, "FRITZ!OS", "FRITZ!")
	case has(vendor, "synology"):
		set(KindNAS, "Synology DSM", "Synology")
	case has(vendor, "qnap"):
		set(KindNAS, "QNAP QTS", "QNAP")
	case has(vendor, "raspberry pi"):
		set(KindServer, "", "Raspberry Pi")
	case has(vendor, "proxmox"):
		set(KindServer, "", "Proxmox VM")
	case has(vendor, "american power conversion", "schneider electric"):
		set(KindUPS, "", "APC")
	case has(vendor, "espressif", "shelly", "allterco", "tuya", "signify", "philips lighting", "ikea", "sonoff", "itead", "nuki", "tado", "homematic", "eq-3", "bosch smart"):
		set(KindSmartHome, "", "")
	case has(vendor, "sonos", "roku", "denon", "yamaha", "bose"):
		set(KindMedia, "", "")
	case has(vendor, "ubiquiti", "tp-link", "netgear", "zyxel", "cisco", "routerboard", "mikrotik", "aruba", "d-link", "lancom", "juniper", "tenda", "mercusys", "devolo"): //nolint:misspell // MikroTik
		set(KindNetwork, "", "")
	case has(vendor, "brother", "seiko epson", "canon", "kyocera", "lexmark", "xerox", "ricoh") || (has(vendor, "hewlett", "hp inc") && port(631, 9100)):
		set(KindPrinter, "", "")
	case has(vendor, "apple"):
		if len(host.Ports) == 0 {
			set(KindPhone, "iOS / macOS", "Apple")
		} else {
			set(KindComputer, "macOS", "Apple")
		}
	}

	// What the operating system gives away.
	switch {
	case has(ssh, "ubuntu"):
		set("", "Ubuntu", "")
	case has(ssh, "raspbian"):
		set("", "Raspberry Pi OS", "")
	case has(ssh, "debian"):
		set("", "Debian", "")
	case has(ssh, "freebsd"):
		set("", "FreeBSD", "")
	case has(ssh, "for_windows"):
		set("", "Windows", "")
	case has(ssh, "dropbear"):
		// Access points, switches and travel routers run Dropbear; servers
		// run OpenSSH.
		set(KindNetwork, "Linux (embedded)", "")
	}
	sys := strings.ToLower(host.SysDescr)
	switch {
	case strings.HasPrefix(sys, "linux"):
		set("", "Linux", "")
	case has(sys, "windows"):
		set("", "Windows", "")
	}

	// What the ports suggest.
	switch {
	case gateway && port(53, 80, 443):
		set(KindRouter, "", "")
	case port(631, 9100):
		set(KindPrinter, "", "")
	case port(32400, 8096):
		set(KindMedia, "", "")
	case port(445) && (host.TTL > 64 && host.TTL <= 128):
		set(KindComputer, "Windows", "")
	case port(1883) && len(host.Ports) == 1:
		set(KindSmartHome, "", "")
	case (port(22) || len(host.TemplateIDs) > 0) && host.TTL > 128:
		// Only network gear starts its packets at 255.
		set(KindNetwork, "", "")
	case port(22) || len(host.TemplateIDs) > 0:
		set(KindServer, "", "")
	case port(445):
		set(KindNAS, "", "")
	case gateway:
		set(KindRouter, "", "")
	}
	if host.Kind == "" && host.NetBIOSName != "" && host.TTL > 64 && host.TTL <= 128 {
		set(KindComputer, "Windows", "")
	}
	if host.Kind == "" {
		host.Kind = KindUnknown
	}
	// The box at the gateway address routes, whoever built it.
	if gateway && host.Kind == KindNetwork {
		host.Kind = KindRouter
	}
	// A computer that runs applications others use is a server in practice.
	if host.Kind == KindComputer && len(host.TemplateIDs) > 0 {
		host.Kind = KindServer
	}
	// Apple devices answer on 5000 and 7000 for AirPlay, not with a web page.
	host.airplay = has(vendor, "apple") || has(names, "macbook", "imac", "mac-mini", "macmini", "apple", "iphone", "ipad", "homepod") ||
		host.OS == "macOS" || host.OS == "tvOS"

	// The TTL is the last resort, and only a hint.
	if host.OS == "" {
		switch {
		case host.TTL > 0 && host.TTL <= 64:
			host.OSHint = "ttl64"
		case host.TTL > 64 && host.TTL <= 128:
			host.OSHint = "ttl128"
		case host.TTL > 128:
			host.OSHint = "ttl255"
		}
	}
	if host.Model == "" && host.Title != "" {
		host.Model = host.Title
	}
}

// judge decides whether the host is worth watching at all and says why not.
// Phones and PCs come and go by design: a sensor on one would only report
// that somebody went home or shut the lid. Such a host keeps its checks, all
// unticked, in a separate list.
func judge(host *Host) {
	services := 0
	for _, s := range host.Suggestions {
		if s.Type != model.SensorPing {
			services++
		}
	}
	reason := ""
	switch host.Kind {
	case KindPhone:
		reason = "phone"
	case KindComputer:
		reason = "computer"
	case KindUnknown:
		if services == 0 {
			reason = "nothing"
		}
	case KindMedia:
		reason = "media"
	case KindSmartHome:
		if services == 0 {
			reason = "nothing"
		}
	}
	if reason == "" {
		host.Monitor = true
		oneWebPage(host)
		return
	}
	host.Reason = reason
	for i := range host.Suggestions {
		host.Suggestions[i].Off = true
	}
}

// oneWebPage leaves a single web check ticked on an appliance. A router,
// printer or NAS has one web interface that answers on several ports (80
// redirects to 443, 8080 mirrors 80); one sensor on it says all there is. A
// server keeps every port, because there each one is usually its own app.
func oneWebPage(host *Host) {
	switch host.Kind {
	case KindServer, KindHypervisor, KindUnknown:
		// A server with many ports keeps the applications that named
		// themselves ticked; a bare port number is offered, not chosen.
		if len(host.Apps) > 0 || len(host.TemplateIDs) > 0 {
			for i, s := range host.Suggestions {
				if strings.HasPrefix(s.Key, "http-") && s.App == "" {
					host.Suggestions[i].Off = true
				}
			}
		}
		// One application on two ports (80 and 443) is one sensor: the
		// encrypted one, or the first.
		kept := map[string]int{}
		for i, s := range host.Suggestions {
			if s.App == "" || s.Off {
				continue
			}
			j, seen := kept[s.App]
			switch {
			case !seen:
				kept[s.App] = i
			case strings.HasPrefix(s.Target, "https://") && !strings.HasPrefix(host.Suggestions[j].Target, "https://"):
				host.Suggestions[j].Off = true
				kept[s.App] = i
			default:
				host.Suggestions[i].Off = true
			}
		}
		return
	}
	preferred := -1
	for i, s := range host.Suggestions {
		if s.Type == model.SensorHTTP && !s.Off && s.Template != "" {
			preferred = i
			break
		}
	}
	if preferred < 0 {
		for _, port := range []int{443, 80, 5001, 5000, 8443, 8080} {
			for i, s := range host.Suggestions {
				if s.Key == "http-"+strconv.Itoa(port) {
					preferred = i
					break
				}
			}
			if preferred >= 0 {
				break
			}
		}
	}
	for i, s := range host.Suggestions {
		if s.Type == model.SensorHTTP && i != preferred && preferred >= 0 && strings.HasPrefix(s.Key, "http-") {
			host.Suggestions[i].Off = true
		}
	}
}
