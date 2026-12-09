// Package scan looks at a private IPv4 range and suggests sensors for what it
// finds. It is deliberately narrow: a fixed port list, a bounded host count, and
// only addresses the RFC reserves for private networks. It is not a port scanner
// for the internet.
package scan

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/j000k3r/probeglass/internal/catalog"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/sensor"
)

// Ports is the whole of what a scan dials. A fixed list is the difference between
// a homelab inventory and a port scanner: the ports are the ones the templates in
// this program already know how to watch.
var Ports = []int{
	22, 25, 53, 80, 81, 443, 445, 631, 1883, 2283, 3000, 32400, 4533, 5000,
	5001, 6052, 6767, 7878, 8000, 8006, 8080, 8086, 8096, 8123, 8181, 8384,
	8443, 8581, 8686, 8989, 9000, 9090, 9091, 9696, 13378, 19999, 3001, 9443,
}

// DeepPorts are the extra ports a scan dials on a host that looks like a server
// (SSH, or applications already found): the ranges self-hosted applications
// and their reverse proxies are usually published on. Each open one that serves
// a web page is named after the application by the page's title.
var DeepPorts = deepPorts()

func deepPorts() []int {
	var out []int
	ranges := [][2]int{{3000, 3010}, {5000, 5010}, {8000, 8100}, {8180, 8200}, {8440, 8450},
		{8880, 8890}, {9000, 9010}, {9090, 9100}}
	for _, r := range ranges {
		for p := r[0]; p <= r[1]; p++ {
			out = append(out, p)
		}
	}
	out = append(out, 1880, 2342, 2375, 2376, 3100, 3306, 4000, 4040, 5050, 5055, 5230, 5232,
		5432, 5600, 5678, 5690, 6060, 6080, 6379, 6443, 6789, 6875, 7000, 7001, 7474, 7575,
		7880, 8112, 8222, 8265, 8282, 8384, 8888, 8920, 8945, 8971, 8999, 9117, 9200, 9300,
		9393, 9443, 9925, 10000, 10001, 11000, 15672, 20211, 27017, 51413)
	known := map[int]bool{}
	for _, p := range Ports {
		known[p] = true
	}
	var deep []int
	for _, p := range out {
		if !known[p] {
			known[p] = true
			deep = append(deep, p)
		}
	}
	return deep
}

// Suggestion is one sensor the scan proposes, in the same shape the catalogue
// uses so the dialog can create it without a second code path.
type Suggestion struct {
	Key      string           `json:"key"`
	Label    string           `json:"label,omitempty"`
	LabelKey string           `json:"label_key,omitempty"`
	Type     model.SensorType `json:"type"`
	Target   string           `json:"target"`
	Interval int              `json:"interval"`
	Options  model.Options    `json:"options,omitempty"`
	Icon     string           `json:"icon,omitempty"`
	// LabelArgs fill the placeholders of LabelKey, such as the port.
	LabelArgs map[string]string `json:"label_args,omitempty"`
	// Template is the name key of the template the check came from, so the
	// sensor can be named after the product rather than the address.
	Template string `json:"template,omitempty"`
	// Off offers the check unticked: it fits the host, but not every setup wants it.
	Off bool `json:"off,omitempty"`
	// App is the application a web check's page named itself after.
	App string `json:"app,omitempty"`
}

// Host is one address that answered, with what the scan could tell about it.
type Host struct {
	IP string `json:"ip"`
	// Name is the best name the host answers to: its mDNS name, else its
	// NetBIOS name, else the first label of its reverse DNS name.
	Name        string `json:"name,omitempty"`
	DNSName     string `json:"dns_name,omitempty"`
	MDNSName    string `json:"mdns_name,omitempty"`
	NetBIOSName string `json:"netbios_name,omitempty"`
	MAC         string `json:"mac,omitempty"`
	// Vendor is the maker the MAC address was assigned to.
	Vendor string `json:"vendor,omitempty"`
	// RandomMAC marks an address the device made up, as phones do.
	RandomMAC   bool   `json:"random_mac,omitempty"`
	TTL         int    `json:"ttl,omitempty"`
	SSH         string `json:"ssh,omitempty"`
	Title       string `json:"title,omitempty"`
	Server      string `json:"server,omitempty"`
	SysDescr    string `json:"sys_descr,omitempty"`
	SysObjectID string `json:"sys_object_id,omitempty"`
	// Kind, OS and Model are the scan's reading of the clues above. OSHint is
	// set instead of OS when only the TTL speaks: ttl64, ttl128 or ttl255.
	Kind   string `json:"kind"`
	OS     string `json:"os,omitempty"`
	OSHint string `json:"os_hint,omitempty"`
	Model  string `json:"model,omitempty"`
	Ports  []int  `json:"ports"`
	// TLS marks the open ports that completed a TLS handshake.
	TLS map[int]bool `json:"tls,omitempty"`
	// Apps names what answers on each open web port, from the page's title.
	Apps        map[int]string `json:"apps,omitempty"`
	TemplateIDs []string       `json:"template_ids,omitempty"`
	Suggestions []Suggestion   `json:"suggestions"`
	// Monitor says whether the host is worth a sensor. When it is not, Reason
	// says why (phone, computer, nothing) and every suggestion starts unticked.
	Monitor bool   `json:"monitor"`
	Reason  string `json:"reason,omitempty"`
	// airplay marks an Apple device, whose 5000 and 7000 are AirPlay.
	airplay bool
}

// ValidateCIDR returns the addresses to scan. Only private, loopback and
// link-local IPv4 ranges are accepted, and never more than 256 addresses.
func ValidateCIDR(cidr string) ([]net.IP, error) {
	raw := strings.TrimSpace(cidr)
	if raw == "" {
		return nil, fmt.Errorf("a network such as 192.168.1.0/24 is required")
	}
	if !strings.Contains(raw, "/") {
		raw += "/32"
	}
	ip, network, err := net.ParseCIDR(raw)
	if err != nil || ip.To4() == nil {
		return nil, fmt.Errorf("only IPv4 networks are supported, got %q", cidr)
	}
	ones, bits := network.Mask.Size()
	if bits != 32 {
		return nil, fmt.Errorf("only IPv4 is supported, got %q", cidr)
	}
	if ones < 24 {
		return nil, fmt.Errorf("scan at most 256 addresses: use /24 or smaller, got /%d", ones)
	}
	if !network.IP.IsPrivate() && !network.IP.IsLoopback() && !network.IP.IsLinkLocalUnicast() {
		return nil, fmt.Errorf("only private, loopback or link-local networks can be scanned, got %q", cidr)
	}

	var ips []net.IP
	for v := ipToUint(network.IP); v <= ipToUint(lastAddress(network)); v++ {
		candidate := uintToIP(v)
		// The network and broadcast addresses are not hosts, except in the two
		// tiny prefixes where there is no broadcast.
		if ones <= 30 && (v == ipToUint(network.IP) || v == ipToUint(lastAddress(network))) {
			continue
		}
		ips = append(ips, candidate)
	}
	return ips, nil
}

func lastAddress(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	mask := n.Mask
	last := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		last[i] = ip[i] | ^mask[i]
	}
	return last
}

func ipToUint(ip net.IP) uint32 {
	v := ip.To4()
	return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
}

func uintToIP(v uint32) net.IP {
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v)).To4() //nolint:gosec // G115: each shift leaves exactly one byte
}

// Scan dials every address and returns the ones that answered, with a guess
// at what each one is and a suggestion for each. SNMP is optional: with no
// credentials the scan is TCP, ICMP and the questions identify asks.
//
// deep dials DeepPorts as well on hosts that look like servers.
func Scan(ctx context.Context, cidr string, snmpOptions model.Options, deep bool) ([]Host, []string, error) {
	return ScanWithProgress(ctx, cidr, snmpOptions, deep, nil)
}

// Progress is how far a scan has got: addresses looked at out of all of them,
// and how many of those answered. Stage is "hosts" while addresses are being
// dialled and "identify" for the last pass over the neighbour table.
type Progress struct {
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Found int    `json:"found"`
	Stage string `json:"stage"`
}

// ScanWithProgress is Scan that reports each finished address to progress,
// which may be nil. It is called from the scan's goroutines, one at a time.
func ScanWithProgress(ctx context.Context, cidr string, snmpOptions model.Options, deep bool, progress func(Progress)) ([]Host, []string, error) {
	ips, err := ValidateCIDR(cidr)
	if err != nil {
		return nil, nil, err
	}
	var notes []string
	hasSNMP := len(snmpOptions) > 0
	canPing := sensor.ICMPAvailable() == nil
	if !canPing {
		notes = append(notes, "scan.note.noPing")
	}

	results := make([]Host, len(ips))
	alive := make([]bool, len(ips))
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	var progressMu sync.Mutex
	done, found := 0, 0
	report := func(answered bool) {
		if progress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		done++
		if answered {
			found++
		}
		progress(Progress{Done: done, Total: len(ips), Found: found, Stage: "hosts"})
	}
	for i, ip := range ips {
		wg.Add(1)
		go func(index int, address net.IP) {
			defer wg.Done()
			defer func() { report(alive[index]) }()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()

			host := Host{IP: address.String()}
			var echoed bool
			var pw sync.WaitGroup
			if canPing {
				pw.Add(1)
				go func() {
					defer pw.Done()
					host.TTL, echoed = sensor.Echo(ctx, address, 800*time.Millisecond)
				}()
			}
			host.Ports = scanPorts(ctx, address, Ports)
			if hasSNMP {
				snmpCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				found, err := sensor.DiscoverSNMP(snmpCtx, address.String(), snmpOptions)
				cancel()
				if err == nil {
					host.SysDescr = found.SysDescr
					host.SysObjectID = found.SysObjectID
				}
			}
			pw.Wait()
			if len(host.Ports) == 0 && host.SysDescr == "" && !echoed {
				return
			}
			if deep && looksLikeServer(host) {
				host.Ports = append(host.Ports, scanPorts(ctx, address, DeepPorts)...)
				sort.Ints(host.Ports)
			}
			host.TLS = tlsPorts(ctx, address, host.Ports)
			identify(ctx, address, &host)
			results[index] = host
			alive[index] = true
		}(i, ip)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, notes, err
	}

	// The neighbour table now holds every host on the segment that answered
	// the port scan's ARP requests, including the ones that refuse pings and
	// open no port: a phone is in it even when it is in nobody's port list.
	arp := arpTable()
	if progress != nil {
		progress(Progress{Done: len(ips), Total: len(ips), Found: found, Stage: "identify"})
	}
	var late sync.WaitGroup
	for i, ip := range ips {
		if alive[i] || arp[ip.String()] == "" {
			continue
		}
		late.Add(1)
		go func(index int, address net.IP) {
			defer late.Done()
			host := Host{IP: address.String()}
			identify(ctx, address, &host)
			results[index] = host
			alive[index] = true
		}(i, ip)
	}
	late.Wait()

	gateway := ""
	if len(ips) > 0 {
		gateway = ips[0].String()
	}
	hosts := make([]Host, 0, len(results))
	withMAC := 0
	for i, host := range results {
		if !alive[i] {
			continue
		}
		if mac := arp[host.IP]; mac != "" {
			host.MAC = mac
			host.Vendor = vendorOf(mac)
			host.RandomMAC = randomMAC(mac)
			withMAC++
		}
		host.TemplateIDs = templateIDs(host)
		classify(&host, host.IP == gateway)
		host.Suggestions = suggestions(host, snmpOptions)
		judge(&host)
		hosts = append(hosts, host)
	}
	if len(hosts) > 0 && withMAC == 0 {
		notes = append(notes, "scan.note.noMac")
	}
	sort.Slice(hosts, func(i, j int) bool { return ipLess(hosts[i].IP, hosts[j].IP) })
	return hosts, notes, nil
}

// looksLikeServer picks the hosts worth the longer port list: SSH, or two or
// more ports beyond the ones every router opens.
func looksLikeServer(host Host) bool {
	if contains(host.Ports, 22) {
		return true
	}
	n := 0
	for _, p := range host.Ports {
		if p != 53 && p != 80 && p != 443 {
			n++
		}
	}
	return n >= 2
}

func ipLess(a, b string) bool {
	return ipToUint(net.ParseIP(a)) < ipToUint(net.ParseIP(b))
}

func scanPorts(ctx context.Context, ip net.IP, ports []int) []int {
	var found []int
	var mu sync.Mutex
	var wg sync.WaitGroup
	limit := make(chan struct{}, 10)
	for _, port := range ports {
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			select {
			case limit <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-limit }()
			dialer := net.Dialer{Timeout: 350 * time.Millisecond}
			conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			found = append(found, port)
			mu.Unlock()
		}(port)
	}
	wg.Wait()
	sort.Ints(found)
	return found
}

// tlsPorts asks every open web port for a TLS handshake. A scan cannot know
// from a number whether a service speaks HTTPS, and the answer decides whether
// the suggested check can ever pass.
func tlsPorts(ctx context.Context, ip net.IP, ports []int) map[int]bool {
	found := map[int]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, port := range ports {
		if !isWebPort(port) {
			continue
		}
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			dialer := &tls.Dialer{
				NetDialer: &net.Dialer{Timeout: 800 * time.Millisecond},
				// The handshake only asks whether TLS is spoken; trust is the
				// certificate check's business, and a homelab rarely has a public one.
				Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10}, //nolint:gosec // G402: probing for TLS, not trusting it
			}
			hctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			conn, err := dialer.DialContext(hctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			found[port] = true
			mu.Unlock()
		}(port)
	}
	wg.Wait()
	if len(found) == 0 {
		return nil
	}
	return found
}

// reverseName asks DNS what the address is called. Routers that hand out
// addresses usually answer for their own LAN, and a name is what a person
// recognises in a list of addresses.
func reverseName(ctx context.Context, ip net.IP) string {
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	names, err := net.DefaultResolver.LookupAddr(rctx, ip.String())
	if err != nil || len(names) == 0 {
		return ""
	}
	return strings.TrimSuffix(names[0], ".")
}

// templateIDs maps what the host says and the ports it opened to the templates
// that already know that product. It is a hint, not an action.
func templateIDs(host Host) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	descr := strings.ToLower(host.SysDescr)
	switch {
	case strings.Contains(descr, "qnap"):
		add("qnap")
	case strings.Contains(descr, "synology"):
		add("synology")
	case strings.Contains(descr, "unifi"), strings.Contains(descr, "ubiquiti"):
		add("unifi")
	case strings.Contains(descr, "mikrotik"), strings.Contains(descr, "routeros"): //nolint:misspell // RouterOS is MikroTik's operating system
		add("mikrotik")
	case strings.Contains(descr, "proxmox"):
		add("proxmox")
	case strings.Contains(descr, "truenas"):
		add("truenas")
	case strings.Contains(descr, "apc"):
		add("apc-ups")
	case strings.Contains(descr, "printer"), strings.Contains(descr, "brother"), strings.Contains(descr, "hewlett"):
		add("printer")
	}
	byPort := map[int]string{
		81: "nginxproxymanager", 2283: "immich", 4533: "navidrome", 6052: "esphome",
		6767: "bazarr", 7878: "radarr", 8096: "jellyfin", 8123: "home-assistant",
		8181: "tautulli", 8384: "syncthing", 8581: "homebridge", 8686: "lidarr",
		8989: "sonarr", 9000: "portainer", 9090: "prometheus", 9091: "transmission",
		9696: "prowlarr", 13378: "audiobookshelf", 19999: "netdata", 8006: "proxmox",
		1883: "mosquitto", 3001: "uptime-kuma", 8086: "influxdb", 32400: "plex", //nolint:misspell // the MQTT broker spells it with two t
	}
	for _, port := range host.Ports {
		if id := byPort[port]; id != "" {
			add(id)
		}
	}
	return ids
}

// webPorts are the ports a scan offers a web check for when no template claims
// them. Whether one speaks TLS is asked, not guessed: Proxmox serves HTTPS on
// 8006 and Synology on 5001, and a check with the wrong scheme only ever fails.
var webPorts = map[int]bool{80: true, 81: true, 443: true, 2283: true, 3000: true, 3001: true,
	32400: true, 4533: true, 5000: true, 5001: true, 6052: true, 8000: true, 8006: true,
	8080: true, 8086: true, 8096: true, 8123: true, 8181: true, 8384: true, 8443: true,
	8581: true, 9000: true, 9090: true, 9091: true, 9443: true, 13378: true, 19999: true}

// nonWebPorts are open ports a scan knows not to speak HTTP: databases,
// brokers and the Docker API, which must not be offered as a web page.
var nonWebPorts = map[int]bool{22: true, 25: true, 53: true, 445: true, 631: true, 1883: true,
	2375: true, 2376: true, 3306: true, 5432: true, 6379: true, 6443: true, 9100: true,
	9200: true, 9300: true, 27017: true, 51413: true}

// isWebPort reports a port that may serve a web page: a known web port, or
// one of the deep ports that is not a known non-web service.
func isWebPort(port int) bool {
	return webPorts[port] || (!nonWebPorts[port] && !contains(Ports, port))
}

// servicePorts are the other ports worth a sensor, with the check that fits
// each. They start unticked apart from SSH: an open port is a fact, but whether
// somebody wants to be woken for it is theirs to say.
var servicePorts = map[int]struct {
	key  string
	kind model.SensorType
	on   bool
}{
	22:   {"ssh", model.SensorSSH, true},
	25:   {"smtp", model.SensorSMTP, false},
	53:   {"dns", model.SensorTCP, false},
	445:  {"smb", model.SensorTCP, false},
	631:  {"ipp", model.SensorTCP, false},
	1883: {"mqtt", model.SensorTCP, false},
}

// suggestions is what the dialog offers for one host: reachability, the checks
// of the templates the host matched, a web check for every other web port, and
// the SNMP checks the device's own template adds.
func suggestions(host Host, snmpOptions model.Options) []Suggestion {
	var out []Suggestion
	seen := map[string]bool{}
	add := func(s Suggestion) {
		id := string(s.Type) + "|" + s.Target + "|" + s.Options.Str("oid", "") + "|" + s.Options.Str("profile", "")
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, s)
	}
	add(Suggestion{
		Key: "ping", LabelKey: "catalog.check.reachable", Type: model.SensorPing,
		Target: host.IP, Interval: 60,
	})

	// A template that knows the product checks it better than a bare status
	// code does: Jellyfin's health text, Nextcloud's maintenance flag. Its check
	// is offered only when the port it uses answered, and it takes that port.
	covered := map[int]bool{}
	for _, id := range host.TemplateIDs {
		template, ok := catalog.Find(id)
		if !ok {
			continue
		}
		for _, check := range template.Checks {
			if check.Type == model.SensorPing || check.Type == model.SensorSNMP {
				continue
			}
			// A check that needs an API key would only fail without one; the
			// template can be applied from the catalogue once the key is at hand.
			if template.Credential != nil && checkUsesCredential(check, template.Credential.Key) {
				continue
			}
			target := catalog.ResolveTarget(check.Target, host.IP)
			port := portOf(target)
			if port == 0 || !contains(host.Ports, port) {
				continue
			}
			if host.TLS[port] {
				target = strings.Replace(target, "http://", "https://", 1)
			}
			covered[port] = true
			options := copyOptions(check.Options)
			if host.TLS[port] && check.Type == model.SensorHTTP {
				options["insecure_skip_verify"] = true
			}
			add(Suggestion{
				Key: id + "." + check.Key, LabelKey: check.LabelKey, Type: check.Type,
				Target: target, Interval: check.Interval, Options: options,
				Icon: firstNonEmpty(check.Icon, template.Icon), Template: template.NameKey, Off: check.DefaultOff,
			})
		}
	}

	for _, port := range host.Ports {
		if !isWebPort(port) || covered[port] || (host.airplay && (port == 5000 || port == 7000)) {
			continue
		}
		// A deep port only counts as a web page when it served one.
		if !webPorts[port] && host.Apps[port] == "" && !host.TLS[port] {
			continue
		}
		secure := host.TLS[port]
		scheme, labelKey := "http", "scan.check.web"
		if secure {
			scheme, labelKey = "https", "scan.check.webSecure"
		}
		app := host.Apps[port]
		if app != "" {
			labelKey = "scan.check.app"
		}
		add(Suggestion{
			Key: "http-" + strconv.Itoa(port), LabelKey: labelKey, LabelArgs: map[string]string{"port": strconv.Itoa(port), "app": app}, App: app,
			Type: model.SensorHTTP, Target: fmt.Sprintf("%s://%s/", scheme, net.JoinHostPort(host.IP, strconv.Itoa(port))),
			Interval: 60,
			Options:  model.Options{"expected_status": "200-399", "insecure_skip_verify": secure},
		})
	}
	// The certificate is worth a check where people browse to the host: on 443,
	// or on the one HTTPS port it has when it has no 443.
	if port := certPort(host); port > 0 {
		add(Suggestion{
			Key: "tls-" + strconv.Itoa(port), LabelKey: "scan.check.tls", LabelArgs: map[string]string{"port": strconv.Itoa(port)},
			Type: model.SensorTLS, Target: net.JoinHostPort(host.IP, strconv.Itoa(port)), Interval: 3600,
			Options: model.Options{"cert_warn_days": 14, "insecure_skip_verify": true}, Off: port != 443,
		})
	}
	for _, port := range host.Ports {
		svc, ok := servicePorts[port]
		if !ok || covered[port] {
			continue
		}
		target := net.JoinHostPort(host.IP, strconv.Itoa(port))
		if svc.kind == model.SensorSSH {
			target = host.IP
		}
		add(Suggestion{
			Key: svc.key, LabelKey: "scan.check." + svc.key, Type: svc.kind,
			Target: target, Interval: 60, Off: !svc.on,
		})
	}

	// The SNMP checks: the generic uptime always, and the matched template's own
	// checks when the device said what it is. The scan's credentials are merged
	// into every one, because that is what made the device answer.
	if host.SysDescr != "" {
		uptime := model.Options{"oid": "1.3.6.1.2.1.1.3.0", "min": 1}
		for k, v := range snmpOptions {
			uptime[k] = v
		}
		add(Suggestion{
			Key: "snmp-uptime", LabelKey: "catalog.check.uptime", Type: model.SensorSNMP,
			Target: host.IP, Interval: 300, Options: uptime,
		})
		for _, id := range host.TemplateIDs {
			template, ok := catalog.Find(id)
			if !ok {
				continue
			}
			for _, check := range template.Checks {
				if check.Type != model.SensorSNMP {
					continue
				}
				options := copyOptions(check.Options)
				for k, v := range snmpOptions {
					options[k] = v
				}
				add(Suggestion{
					Key: id + "." + check.Key, LabelKey: check.LabelKey, Type: check.Type,
					Target: catalog.ResolveTarget(check.Target, host.IP), Interval: check.Interval,
					Options: options, Icon: firstNonEmpty(check.Icon, template.Icon),
					Template: template.NameKey, Off: check.DefaultOff,
				})
			}
		}
	}
	return out
}

// checkUsesCredential reports whether a check carries the template's credential
// or a header that would send it.
func checkUsesCredential(check catalog.Check, key string) bool {
	for k := range check.Options {
		if k == key || strings.HasPrefix(k, key+"_") {
			return true
		}
	}
	return false
}

// certPort is the port whose certificate a scan offers to watch: 443 when it is
// open, otherwise the lowest port that spoke TLS.
func certPort(host Host) int {
	if host.TLS[443] {
		return 443
	}
	for _, port := range host.Ports {
		if host.TLS[port] {
			return port
		}
	}
	return 0
}

// portOf reads the port out of a check target: a URL with or without one, or
// host:port. A URL without a port means its scheme's.
func portOf(target string) int {
	if u, err := url.Parse(target); err == nil && u.Scheme != "" && u.Host != "" {
		if p := u.Port(); p != "" {
			n, _ := strconv.Atoi(p)
			return n
		}
		if u.Scheme == "https" {
			return 443
		}
		return 80
	}
	if _, p, err := net.SplitHostPort(target); err == nil {
		n, _ := strconv.Atoi(p)
		return n
	}
	return 0
}

func copyOptions(in model.Options) model.Options {
	out := model.Options{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func contains(values []int, want int) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
