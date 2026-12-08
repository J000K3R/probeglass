package scan

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Network is a range the scan dialog offers to fill in, and where the guess
// came from.
type Network struct {
	CIDR string `json:"cidr"`
	// Source is interface, host, browser or dns: the daemon's own network card,
	// the host's routing table (mounted into a bridged container), the address
	// the dashboard was opened on, or the DNS server it was handed.
	Source string `json:"source"`
}

// These are overridable so tests can describe a container from the outside.
var (
	interfaceAddrs = defaultInterfaceAddrs
	resolvConfPath = "/etc/resolv.conf"
	dockerEnvPath  = "/.dockerenv"
	// hostNetDir is where a bridged container finds the host's /proc/1/net when
	// the compose file mounts it: the host's routing and neighbour tables,
	// read-only. Without it a Docker bridge hides both.
	hostNetDir = "/host/net"
)

type ifaceAddr struct {
	name string
	ip   net.IP
}

func defaultInterfaceAddrs() []ifaceAddr {
	var out []ifaceAddr
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, ifaceAddr{name: iface.Name, ip: n.IP.To4()})
			}
		}
	}
	return out
}

// virtualInterface names the cards that belong to containers, VMs and VPNs
// rather than to the home network.
var virtualInterface = regexp.MustCompile(`^(docker|br-|veth|virbr|vnet|cni|flannel|cali|weave|kube|lxc|lxd|podman|tailscale|zt|wg|tun|tap|utun|awdl|llw|bridge|vmnet|vboxnet|incus|shim)`)

// HomeNetworks guesses the home network's /24 for the scan dialog. It never
// offers a Docker network: inside a container on a bridge every interface is
// one, so there the guess comes from the address the dashboard was opened on
// and from the DNS servers Docker passed down from the host, which are
// usually the router. requestHost is the Host header of that request.
func HomeNetworks(requestHost string) []Network {
	var out []Network
	seen := map[string]bool{}
	add := func(ip net.IP, source string) {
		ip = ip.To4()
		if ip == nil || !ip.IsPrivate() || (source != "interface" && source != "host" && dockerDefault(ip)) {
			return
		}
		cidr := (&net.IPNet{IP: ip.Mask(net.CIDRMask(24, 32)), Mask: net.CIDRMask(24, 32)}).String()
		if !seen[cidr] {
			seen[cidr] = true
			out = append(out, Network{CIDR: cidr, Source: source})
		}
	}

	addrs := interfaceAddrs()
	// A container on a bridge sees only its own end of the bridge. With
	// network_mode: host it sees the host's cards, docker0 among them.
	bridged := false
	if _, err := os.Stat(dockerEnvPath); err == nil {
		bridged = true
		for _, a := range addrs {
			if strings.HasPrefix(a.name, "docker") {
				bridged = false
			}
		}
	}
	// The host's own routing table, when it is mounted, is the best guess a
	// bridged container can make: it names the host's real network.
	for _, ip := range hostRoutes() {
		add(ip, "host")
	}
	if !bridged {
		for _, a := range addrs {
			if !virtualInterface.MatchString(a.name) {
				add(a.ip, "interface")
			}
		}
	}

	host := requestHost
	if h, _, err := net.SplitHostPort(requestHost); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil && !isOwnBridge(ip, addrs, bridged) {
		add(ip, "browser")
	}
	for _, ip := range dnsServers() {
		if !isOwnBridge(ip, addrs, bridged) {
			add(ip, "dns")
		}
	}
	return out
}

// hostRoutes reads the host's routing table from hostNetDir and returns an
// address inside each network the host reaches directly: the default
// gateway first, then every directly attached range on a real network card.
// Routes on Docker bridges, VPNs and VM networks are left out.
func hostRoutes() []net.IP {
	f, err := os.Open(filepath.Join(hostNetDir, "route"))
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseRoutes(f)
}

func parseRoutes(r io.Reader) []net.IP {
	var gateways, links []net.IP
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		f := strings.Fields(sc.Text())
		if len(f) < 8 || virtualInterface.MatchString(f[0]) {
			continue
		}
		dest, gw, mask := routeIP(f[1]), routeIP(f[2]), routeIP(f[7])
		if dest == nil || gw == nil || mask == nil {
			continue
		}
		switch {
		case dest.IsUnspecified() && !gw.IsUnspecified():
			gateways = append(gateways, gw)
		case gw.IsUnspecified() && !dest.IsUnspecified():
			// A range wider than /24 is narrowed to its first /24 by the caller;
			// the gateway, when it lies inside, already named the right one.
			links = append(links, dest)
		}
	}
	return append(gateways, links...)
}

// routeIP decodes an address from /proc/net/route, which writes it as eight
// hex digits in the host's byte order (little-endian on every platform the
// image ships for).
func routeIP(h string) net.IP {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 4 {
		return nil
	}
	ip := make(net.IP, 4)
	binary.BigEndian.PutUint32(ip, binary.LittleEndian.Uint32(b))
	return ip
}

// dockerDefault is Docker's default address pool, 172.17.0.0/16 to
// 172.31.0.0/16: a guess from there that no real network card backs is a
// container network, not a home.
func dockerDefault(ip net.IP) bool {
	return ip[0] == 172 && ip[1] >= 17 && ip[1] <= 31
}

// isOwnBridge reports an address on the container's own network, such as the
// bridge gateway Docker sometimes lists as DNS server.
func isOwnBridge(ip net.IP, addrs []ifaceAddr, bridged bool) bool {
	if !bridged {
		return false
	}
	for _, a := range addrs {
		if a.ip.Mask(net.CIDRMask(16, 32)).Equal(ip.To4().Mask(net.CIDRMask(16, 32))) {
			return true
		}
	}
	return false
}

var ipv4RE = regexp.MustCompile(`\b(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})\b`)

// dnsServers reads the name servers from resolv.conf, including the ones
// Docker's embedded resolver notes in a comment ("# ExtServers: [...]"),
// which are the host's own.
func dnsServers() []net.IP {
	f, err := os.Open(resolvConfPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []net.IP
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "nameserver") && !strings.Contains(line, "ExtServers") {
			continue
		}
		for _, m := range ipv4RE.FindAllString(line, -1) {
			if ip := net.ParseIP(m); ip != nil && !ip.IsLoopback() {
				out = append(out, ip)
			}
		}
	}
	return out
}
