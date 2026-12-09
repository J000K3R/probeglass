package api

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/backups"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// Security check levels, worst first.
const (
	secFail = "fail"
	secWarn = "warn"
	secInfo = "info"
	secOK   = "ok"
)

// secFinding is one line of the security check. The dashboard words it from
// its id and level (security.check.<id>.<level>), with n and items filled in,
// so the check speaks the reader's language.
type secFinding struct {
	ID    string   `json:"id"`
	Level string   `json:"level"`
	N     int      `json:"n,omitempty"`
	Items []string `json:"items,omitempty"`
}

// Where the check reads the process's own state. Variables so a test can
// point them at a fixture.
var (
	secProcStatus = "/proc/self/status"
	secMountInfo  = "/proc/self/mountinfo"
	secDockerSock = "/var/run/docker.sock"
	secGeteuid    = os.Geteuid
)

// handleSecurityCheck answers GET /api/security-check: what this
// installation does well and what it should change, worst first.
func (s *Server) handleSecurityCheck(w http.ResponseWriter, r *http.Request) {
	findings := s.securityCheck(r.Context(), r)
	summary := map[string]int{secFail: 0, secWarn: 0, secInfo: 0, secOK: 0}
	for _, f := range findings {
		summary[f.Level]++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"findings": findings,
		"summary":  summary,
		"ran_at":   time.Now().UTC(),
	})
}

func (s *Server) securityCheck(ctx context.Context, r *http.Request) []secFinding {
	var out []secFinding
	add := func(f secFinding) {
		if f.ID != "" {
			out = append(out, f)
		}
	}

	add(checkRoot())
	add(checkCapabilities())
	add(checkReadOnlyRoot())
	add(s.checkTransport(r))
	add(s.checkProxy(r))

	users, _ := s.store.ListUsers(ctx)
	add(checkTwoFactor(users))
	add(s.checkBootstrapPassword())
	add(s.checkAPIKey())
	add(s.checkReadKeys(ctx))
	add(s.checkSignIns(ctx))
	add(s.checkBackups(ctx))
	add(s.checkBackupSeal(ctx))

	sensors, _ := s.store.ListSensors(ctx)
	add(checkDockerSocket(sensors))
	add(checkTLSVerify(sensors))
	add(checkSNMPCommunity(sensors))
	channels, _ := s.store.ListChannels(ctx)
	add(checkPlainChannels(channels))
	add(s.checkStatusPage(ctx))
	add(s.checkTiles(ctx))

	rank := map[string]int{secFail: 0, secWarn: 1, secInfo: 2, secOK: 3}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] < rank[out[j].Level] })
	return out
}

func checkRoot() secFinding {
	if secGeteuid() == 0 {
		return secFinding{ID: "root", Level: secFail}
	}
	return secFinding{ID: "root", Level: secOK}
}

// capNamesShort is the capabilities worth naming in a finding.
var capNamesShort = map[int]string{
	0: "CHOWN", 1: "DAC_OVERRIDE", 2: "DAC_READ_SEARCH", 3: "FOWNER", 4: "FSETID",
	5: "KILL", 6: "SETGID", 7: "SETUID", 8: "SETPCAP", 9: "LINUX_IMMUTABLE",
	10: "NET_BIND_SERVICE", 12: "NET_ADMIN", 13: "NET_RAW", 18: "SYS_CHROOT",
	19: "SYS_PTRACE", 21: "SYS_ADMIN", 27: "MKNOD", 29: "AUDIT_WRITE", 31: "SETFCAP",
}

// checkCapabilities reads the effective set: anything beyond NET_RAW and
// NET_BIND_SERVICE is more than the daemon needs.
func checkCapabilities() secFinding {
	f, err := os.Open(secProcStatus)
	if err != nil {
		return secFinding{} // not Linux, or no /proc: nothing to say
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "CapEff:") {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "CapEff:")), 16, 64)
		if err != nil {
			return secFinding{}
		}
		extra := v &^ (1<<10 | 1<<13)
		if extra == 0 {
			return secFinding{ID: "caps", Level: secOK}
		}
		var names []string
		for bit := 0; bit < 64; bit++ {
			if extra&(1<<bit) != 0 {
				name, ok := capNamesShort[bit]
				if !ok {
					name = "cap " + strconv.Itoa(bit)
				}
				names = append(names, name)
			}
		}
		return secFinding{ID: "caps", Level: secWarn, N: len(names), Items: names}
	}
	return secFinding{}
}

// checkReadOnlyRoot looks at the mount options of /.
func checkReadOnlyRoot() secFinding {
	f, err := os.Open(secMountInfo)
	if err != nil {
		return secFinding{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 6 || fields[4] != "/" {
			continue
		}
		for _, opt := range strings.Split(fields[5], ",") {
			if opt == "ro" {
				return secFinding{ID: "readonly", Level: secOK}
			}
		}
		return secFinding{ID: "readonly", Level: secInfo}
	}
	return secFinding{}
}

// localHost reports whether a host name or address is inside the home
// network: a private, loopback or link-local address, or a name without a
// public suffix.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".internal", ".localhost", ".home.arpa", ".test", ".intranet", ".fritz.box"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// checkTransport: plain HTTP is fine inside the house, and a password in the
// clear anywhere else.
func (s *Server) checkTransport(r *http.Request) secFinding {
	if r == nil {
		return secFinding{}
	}
	switch {
	case requestIsHTTPS(r):
		return secFinding{ID: "https", Level: secOK}
	case localHost(r.Host):
		return secFinding{ID: "https", Level: secInfo}
	}
	return secFinding{ID: "https", Level: secFail, Items: []string{r.Host}}
}

// checkProxy compares trust_proxy with what the request looks like.
func (s *Server) checkProxy(r *http.Request) secFinding {
	if r == nil || s.cfg == nil {
		return secFinding{}
	}
	forwarded := r.Header.Get("X-Forwarded-For") != ""
	switch {
	case forwarded && !s.cfg.TrustProxy:
		return secFinding{ID: "proxy", Level: secWarn, Items: []string{"behind"}}
	case !forwarded && s.cfg.TrustProxy:
		return secFinding{ID: "proxy", Level: secWarn, Items: []string{"trusted"}}
	case forwarded:
		return secFinding{ID: "proxy", Level: secOK}
	}
	return secFinding{}
}

func checkTwoFactor(users []model.User) secFinding {
	var admins, without []string
	for _, u := range users {
		if u.Disabled || u.Role != model.RoleAdmin {
			continue
		}
		admins = append(admins, u.Username)
		if !u.TOTPEnabled {
			without = append(without, u.Username)
		}
	}
	if len(admins) == 0 {
		return secFinding{}
	}
	if len(without) > 0 {
		return secFinding{ID: "twofactor", Level: secWarn, N: len(without), Items: without}
	}
	return secFinding{ID: "twofactor", Level: secOK, N: len(admins)}
}

func (s *Server) checkBootstrapPassword() secFinding {
	if s.cfg != nil && s.cfg.AdminPassword != "" {
		return secFinding{ID: "bootstrap", Level: secWarn}
	}
	return secFinding{}
}

func (s *Server) checkAPIKey() secFinding {
	key, _ := s.secrets()
	if key != "" {
		return secFinding{ID: "apikey", Level: secInfo}
	}
	return secFinding{ID: "apikey", Level: secOK}
}

// checkReadKeys finds keys nobody has used for three months.
func (s *Server) checkReadKeys(ctx context.Context) secFinding {
	keys, err := s.store.ReadKeys(ctx)
	if err != nil || len(keys) == 0 {
		return secFinding{}
	}
	cutoff := time.Now().Add(-90 * 24 * time.Hour)
	var stale []string
	for _, k := range keys {
		last := k.CreatedAt
		if k.LastUsedAt != nil {
			last = *k.LastUsedAt
		}
		if last.Before(cutoff) {
			stale = append(stale, k.Name)
		}
	}
	if len(stale) > 0 {
		return secFinding{ID: "readkeys", Level: secWarn, N: len(stale), Items: stale}
	}
	return secFinding{ID: "readkeys", Level: secOK, N: len(keys)}
}

// checkSignIns counts refused sign-ins over the last day.
func (s *Server) checkSignIns(ctx context.Context) secFinding {
	since := time.Now().Add(-24 * time.Hour)
	failed, err := s.store.AuditCount(ctx, since, store.AuditFailed, auditLogin, auditTOTP, auditBadKey, auditInvite)
	if err != nil {
		return secFinding{}
	}
	locks, _ := s.store.AuditCount(ctx, since, "", auditLockout)
	switch {
	case locks > 0 || failed >= 10:
		return secFinding{ID: "signins", Level: secWarn, N: failed, Items: []string{strconv.Itoa(locks)}}
	case failed > 0:
		return secFinding{ID: "signins", Level: secInfo, N: failed}
	}
	return secFinding{ID: "signins", Level: secOK}
}

func (s *Server) checkBackups(ctx context.Context) secFinding {
	if s.backups == nil {
		return secFinding{}
	}
	cfg := s.backups.LoadConfig(ctx)
	if cfg.Schedule == backups.ScheduleOff {
		return secFinding{ID: "backups", Level: secWarn, Items: []string{"off"}}
	}
	st := s.backups.Status(ctx)
	if st.LastError != "" {
		return secFinding{ID: "backups", Level: secWarn, Items: []string{"error"}}
	}
	if st.LastAt == nil || time.Since(*st.LastAt) > 8*24*time.Hour {
		return secFinding{ID: "backups", Level: secWarn, Items: []string{"old"}}
	}
	return secFinding{ID: "backups", Level: secOK}
}

// checkBackupSeal: an unsealed backup holds every secret in the clear, and
// backups are the files most likely to be copied somewhere else.
func (s *Server) checkBackupSeal(ctx context.Context) secFinding {
	if s.store.Setting(ctx, model.SettingBackupPassphrase, "") == "" {
		return secFinding{ID: "backupseal", Level: secWarn}
	}
	return secFinding{ID: "backupseal", Level: secOK}
}

// checkDockerSocket: the socket is root on the host. Needed for container
// sensors; otherwise it should not be there.
func checkDockerSocket(sensors []model.Sensor) secFinding {
	if _, err := os.Stat(secDockerSock); err != nil {
		return secFinding{ID: "docker", Level: secOK}
	}
	n := 0
	for _, x := range sensors {
		if x.Type == model.SensorDocker || x.Type == model.SensorDockerUpdates {
			n++
		}
	}
	if n == 0 {
		return secFinding{ID: "docker", Level: secWarn}
	}
	return secFinding{ID: "docker", Level: secInfo, N: n}
}

func checkTLSVerify(sensors []model.Sensor) secFinding {
	var names []string
	for _, x := range sensors {
		if x.Options.Bool("insecure_skip_verify", false) {
			names = append(names, x.Name)
		}
	}
	if len(names) > 0 {
		return secFinding{ID: "tlsverify", Level: secInfo, N: len(names), Items: names}
	}
	return secFinding{}
}

func checkSNMPCommunity(sensors []model.Sensor) secFinding {
	var names []string
	for _, x := range sensors {
		if x.Type == model.SensorSNMP && x.Options.Str("community", "public") == "public" {
			names = append(names, x.Name)
		}
	}
	if len(names) > 0 {
		return secFinding{ID: "snmp", Level: secInfo, N: len(names), Items: names}
	}
	return secFinding{}
}

// checkPlainChannels finds alert channels that send to a host outside the
// house over plain HTTP, where a token in the URL or the message travels in
// the clear.
func checkPlainChannels(channels []model.Channel) secFinding {
	var names []string
	for _, c := range channels {
		for _, v := range c.Config {
			u, err := url.Parse(strings.TrimSpace(v))
			if err != nil || u.Scheme != "http" || u.Host == "" {
				continue
			}
			if !localHost(u.Host) {
				names = append(names, c.Name)
				break
			}
		}
	}
	if len(names) > 0 {
		return secFinding{ID: "channels", Level: secWarn, N: len(names), Items: names}
	}
	return secFinding{}
}

func (s *Server) checkStatusPage(ctx context.Context) secFinding {
	if s.store.Setting(ctx, model.SettingStatusToken, "") != "" {
		return secFinding{ID: "statuspage", Level: secInfo}
	}
	return secFinding{}
}

func (s *Server) checkTiles(ctx context.Context) secFinding {
	raw := s.store.Setting(ctx, model.SettingTileURL, "")
	if raw == "" {
		return secFinding{}
	}
	u, err := url.Parse(strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0", "{s}", "a").Replace(raw))
	if err != nil || localHost(u.Host) {
		return secFinding{}
	}
	return secFinding{ID: "tiles", Level: secInfo, Items: []string{u.Host}}
}
