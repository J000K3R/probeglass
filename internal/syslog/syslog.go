// Package syslog receives syslog messages from the network and keeps the most
// recent ones per sender, for the syslog sensor to judge.
//
// It is deliberately not a log store. ProbeGlass answers "is something wrong
// right now?", so it keeps a short window per device in memory — enough to say
// "the router logged 'link down' four minutes ago" — and nothing survives a
// restart. A box that needs its logs kept already has a log server; this sits
// beside it, or in front of it, as the part that raises the alarm.
//
// # Parsing
//
// Both formats in the wild are accepted, loosely: RFC 5424 ("<PRI>1 TIMESTAMP
// HOST APP …") and the older BSD format of RFC 3164 ("<PRI>Mmm dd hh:mm:ss HOST
// TAG: text"). Devices disagree about the details — some leave the host out,
// some send no priority at all — so a message that cannot be taken apart is still
// kept, whole, with the sender's address as its host.
package syslog

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Severities, lowest number most severe.
var severityNames = []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// SeverityName returns the short name of a severity.
func SeverityName(sev int) string {
	if sev < 0 || sev >= len(severityNames) {
		return "unknown"
	}
	return severityNames[sev]
}

// ParseSeverity reads a severity name ("err", "error", "warning", "warn"…).
func ParseSeverity(name string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "emerg", "emergency", "panic":
		return 0, true
	case "alert":
		return 1, true
	case "crit", "critical":
		return 2, true
	case "err", "error":
		return 3, true
	case "warning", "warn":
		return 4, true
	case "notice":
		return 5, true
	case "info", "informational":
		return 6, true
	case "debug":
		return 7, true
	}
	return 0, false
}

// Message is one received message.
type Message struct {
	Received time.Time `json:"received"`
	Source   string    `json:"source"` // sender's IP address
	Host     string    `json:"host"`   // host named in the message, or Source
	App      string    `json:"app,omitempty"`
	Severity int       `json:"severity"`
	Text     string    `json:"text"`
}

// Limits on what is kept, so that a chatty or hostile sender cannot grow the
// process without bound.
const (
	maxMessageBytes = 2048
	perSender       = 200
	maxSenders      = 500
)

// Receiver listens for syslog and keeps recent messages.
type Receiver struct {
	mu      sync.RWMutex
	byKey   map[string]*ring // by source IP and by lower-case host name
	order   []string         // sender keys in the order they first appeared
	addr    atomic.Value     // string: the address actually listened on
	started atomic.Bool
	now     func() time.Time
	log     *slog.Logger
}

type ring struct {
	msgs []Message
	next int
	full bool
}

func (r *ring) add(m Message) {
	if r.msgs == nil {
		r.msgs = make([]Message, perSender)
	}
	r.msgs[r.next] = m
	r.next = (r.next + 1) % perSender
	if r.next == 0 {
		r.full = true
	}
}

// list returns the messages oldest first.
func (r *ring) list() []Message {
	if !r.full {
		return append([]Message(nil), r.msgs[:r.next]...)
	}
	out := make([]Message, 0, perSender)
	out = append(out, r.msgs[r.next:]...)
	return append(out, r.msgs[:r.next]...)
}

// Default is the receiver the syslog sensor reads from.
var Default = New(nil)

// New returns a receiver that is not listening yet.
func New(log *slog.Logger) *Receiver {
	if log == nil {
		log = slog.Default()
	}
	r := &Receiver{byKey: map[string]*ring{}, now: time.Now, log: log}
	r.addr.Store("")
	return r
}

// SetLogger sets the logger, before Start.
func (r *Receiver) SetLogger(log *slog.Logger) {
	if log != nil {
		r.log = log
	}
}

// Listening reports whether Start succeeded.
func (r *Receiver) Listening() bool { return r.started.Load() }

// Addr is the address listened on, empty while not listening.
func (r *Receiver) Addr() string {
	s, _ := r.addr.Load().(string)
	return s
}

// Start listens on addr over UDP and TCP until ctx ends.
func (r *Receiver) Start(ctx context.Context, addr string) error {
	pc, err := (&net.ListenConfig{}).ListenPacket(ctx, "udp", addr)
	if err != nil {
		return err
	}
	// TCP on the very port UDP got, which matters when addr asked for any port.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", pc.LocalAddr().String())
	if err != nil {
		_ = pc.Close()
		return err
	}
	r.addr.Store(pc.LocalAddr().String())
	r.started.Store(true)
	go func() {
		<-ctx.Done()
		_ = pc.Close()
		_ = ln.Close()
	}()
	go r.serveUDP(pc)
	go r.serveTCP(ctx, ln)
	return nil
}

func (r *Receiver) serveUDP(pc net.PacketConn) {
	buf := make([]byte, 8192)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		r.Add(hostOf(from), string(buf[:n]))
	}
}

func (r *Receiver) serveTCP(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go r.readTCP(ctx, conn)
	}
}

// readTCP reads newline-framed messages, and octet-counted ones ("123 <34>…"),
// from one connection.
func (r *Receiver) readTCP(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	src := hostOf(conn.RemoteAddr())
	br := bufio.NewReaderSize(conn, 8192)
	for ctx.Err() == nil {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Minute))
		// Octet counting: digits, a space, then exactly that many bytes.
		if b, err := br.Peek(1); err == nil && b[0] >= '1' && b[0] <= '9' {
			head, err := br.ReadString(' ')
			if err != nil {
				return
			}
			n, err := strconv.Atoi(strings.TrimSpace(head))
			if err != nil || n <= 0 || n > 64*1024 {
				return
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(br, body); err != nil {
				return
			}
			r.Add(src, string(body))
			continue
		}
		line, err := br.ReadString('\n')
		if line = strings.TrimRight(line, "\r\n\x00"); line != "" {
			r.Add(src, line)
		}
		if err != nil {
			return
		}
	}
}

func hostOf(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

// Add parses raw as a message from source and keeps it.
func (r *Receiver) Add(source, raw string) {
	if len(raw) > maxMessageBytes {
		raw = raw[:maxMessageBytes]
	}
	m := Parse(raw)
	m.Source = source
	if m.Host == "" {
		m.Host = source
	}
	m.Received = r.now().UTC()

	r.mu.Lock()
	defer r.mu.Unlock()
	keys := []string{source}
	if h := strings.ToLower(m.Host); h != source {
		keys = append(keys, h)
	}
	for _, k := range keys {
		rg, ok := r.byKey[k]
		if !ok {
			if len(r.order) >= maxSenders*2 {
				oldest := r.order[0]
				r.order = r.order[1:]
				delete(r.byKey, oldest)
			}
			rg = &ring{}
			r.byKey[k] = rg
			r.order = append(r.order, k)
		}
		rg.add(m)
	}
}

// Messages returns what target (an IP address or a host name) sent, oldest first.
func (r *Receiver) Messages(target string) []Message {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if rg, ok := r.byKey[strings.ToLower(strings.TrimSpace(target))]; ok {
		return rg.list()
	}
	return nil
}

// Senders lists every sender seen, for the form's suggestions.
func (r *Receiver) Senders() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

// Parse takes a raw message apart. It never fails: what cannot be recognised is
// kept as text with severity "notice", which is what RFC 3164 says to assume.
func Parse(raw string) Message {
	m := Message{Severity: 5}
	s := strings.TrimSpace(strings.TrimRight(raw, "\x00"))
	if strings.HasPrefix(s, "<") {
		if end := strings.IndexByte(s, '>'); end > 1 && end <= 4 {
			if pri, err := strconv.Atoi(s[1:end]); err == nil && pri >= 0 && pri <= 191 {
				m.Severity = pri % 8
				s = s[end+1:]
			}
		}
	}
	// RFC 5424: a version digit and a space.
	if len(s) > 2 && s[0] >= '1' && s[0] <= '9' && s[1] == ' ' {
		f := strings.SplitN(s[2:], " ", 6) // TIMESTAMP HOST APP PROCID MSGID REST
		if len(f) == 6 {
			m.Host = nilValue(f[1])
			m.App = nilValue(f[2])
			m.Text = strip5424Data(f[5])
			return m
		}
	}
	// RFC 3164: "Mmm dd hh:mm:ss " then HOST then TAG.
	if len(s) >= 16 && isMonth(s[:3]) && s[3] == ' ' && s[15] == ' ' {
		s = s[16:]
		if sp := strings.IndexByte(s, ' '); sp > 0 && !strings.HasSuffix(s[:sp], ":") {
			m.Host = s[:sp]
			s = s[sp+1:]
		}
	}
	if c := strings.Index(s, ": "); c > 0 && c < 48 && !strings.ContainsAny(s[:c], " ") {
		m.App = strings.TrimSuffix(s[:c], "]")
		if b := strings.IndexByte(m.App, '['); b > 0 {
			m.App = m.App[:b]
		}
		s = s[c+2:]
	}
	m.Text = strings.TrimSpace(s)
	return m
}

func nilValue(v string) string {
	if v == "-" {
		return ""
	}
	return v
}

// strip5424Data removes the structured data in front of the message text.
func strip5424Data(rest string) string {
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "-") {
		return strings.TrimSpace(strings.TrimPrefix(rest, "-"))
	}
	for strings.HasPrefix(rest, "[") {
		depth, i := 0, 0
		for ; i < len(rest); i++ {
			if rest[i] == '\\' {
				i++
				continue
			}
			if rest[i] == '[' {
				depth++
			} else if rest[i] == ']' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		if i >= len(rest) {
			return rest
		}
		rest = strings.TrimSpace(rest[i+1:])
	}
	return strings.TrimPrefix(rest, "\ufeff")
}

func isMonth(s string) bool {
	switch s {
	case "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec":
		return true
	}
	return false
}
