package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeSMTP is a tiny SMTP server that records one session. It answers every
// command with success unless rcptCode says otherwise.
type fakeSMTP struct {
	ln       net.Listener
	auth     bool
	rcptCode string
	got      chan smtpSession
}

type smtpSession struct {
	from, auth string
	rcpts      []string
	data       string
}

func startFakeSMTP(t *testing.T, auth bool, rcptCode string) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, auth: auth, rcptCode: rcptCode, got: make(chan smtpSession, 1)}
	go f.serve()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) port() string {
	_, p, _ := net.SplitHostPort(f.ln.Addr().String())
	return p
}

func (f *fakeSMTP) serve() {
	conn, err := f.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := func(s string) { io.WriteString(conn, s+"\r\n") }
	var s smtpSession
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			if f.auth {
				w("250-fake")
				w("250 AUTH PLAIN")
			} else {
				w("250 fake")
			}
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
			s.auth = string(raw)
			w("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			s.from = line[len("MAIL FROM:"):]
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			if f.rcptCode != "" {
				w(f.rcptCode + " no such user")
				continue
			}
			s.rcpts = append(s.rcpts, line[len("RCPT TO:"):])
			w("250 ok")
		case cmd == "DATA":
			w("354 go")
			var sb strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				sb.WriteString(l)
			}
			s.data = sb.String()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			f.got <- s
			return
		default:
			w("250 ok")
		}
	}
}

func TestEmailSendsPlainTextMail(t *testing.T) {
	srv := startFakeSMTP(t, true, "")
	n, err := newEmail(map[string]string{
		"host": "127.0.0.1", "port": srv.port(), "security": "none",
		"username": "bot", "password": "s3cret",
		"from": "ProbeGlass <alerts@example.org>", "to": "anna@example.org; ben@example.org",
	})
	if err != nil {
		t.Fatal(err)
	}
	msg := sampleMessage(EventDown)
	msg.Title = "🔴 DOWN: Küche"
	msg.Body = "Küche is DOWN.\nError: timeout"
	if err := n.Send(context.Background(), msg); err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case s := <-srv.got:
		if s.from != "<alerts@example.org>" {
			t.Errorf("MAIL FROM = %q", s.from)
		}
		if len(s.rcpts) != 2 {
			t.Errorf("recipients = %v", s.rcpts)
		}
		if s.auth != "\x00bot\x00s3cret" {
			t.Errorf("auth = %q", s.auth)
		}
		if !strings.Contains(s.data, "Subject: =?utf-8?q?") {
			t.Errorf("subject is not encoded:\n%s", s.data)
		}
		_, body, _ := strings.Cut(s.data, "\r\n\r\n")
		dec, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
		if !strings.Contains(string(dec), "Küche is DOWN.\r\nError: timeout") {
			t.Errorf("body = %q", dec)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no mail arrived")
	}
}

func TestEmailRefusesPasswordWithoutTLS(t *testing.T) {
	srv := startFakeSMTP(t, true, "")
	n, err := newEmail(map[string]string{
		"host": "127.0.0.1", "port": srv.port(), "security": "starttls",
		"username": "bot", "password": "s3cret",
		"from": "alerts@example.org", "to": "anna@example.org",
	})
	if err != nil {
		t.Fatal(err)
	}
	err = n.Send(context.Background(), sampleMessage(EventDown))
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("want a STARTTLS error, got %v", err)
	}
}

func TestEmailRejectedRecipientIsPermanent(t *testing.T) {
	srv := startFakeSMTP(t, false, "550")
	n, _ := newEmail(map[string]string{
		"host": "127.0.0.1", "port": srv.port(), "security": "none",
		"from": "alerts@example.org", "to": "nobody@example.org",
	})
	err := n.Send(context.Background(), sampleMessage(EventDown))
	if err == nil || isRetryable(err) || !strings.Contains(err.Error(), "550") {
		t.Fatalf("want a permanent 550 error, got %v", err)
	}
}

func TestEmailValidation(t *testing.T) {
	for _, tc := range []struct {
		cfg  map[string]string
		want string
	}{
		{map[string]string{"host": "smtp.x.org", "from": "nope", "to": "a@x.org"}, "sender"},
		{map[string]string{"host": "smtp.x.org", "from": "a@x.org", "to": "a@x.org, bad"}, "recipient"},
		{map[string]string{"host": "smtp://x.org", "from": "a@x.org", "to": "a@x.org"}, "host name"},
		{map[string]string{"host": "x.org", "from": "a@x.org", "to": "a@x.org", "security": "ssl"}, "starttls"},
		{map[string]string{"host": "x.org", "from": "a@x.org", "to": "a@x.org", "username": "u"}, "password"},
	} {
		if _, err := newEmail(tc.cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: want error with %q, got %v", tc.cfg, tc.want, err)
		}
	}
}

func TestHomeAssistantCallsNotifyService(t *testing.T) {
	type req struct {
		path, auth string
		body       map[string]any
	}
	got := make(chan req, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		got <- req{r.URL.Path, r.Header.Get("Authorization"), b}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()

	n, err := newHomeAssistant(map[string]string{
		"server_url": srv.URL, "token": "llat", "service": "notify.family", "open_dashboard": "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	msg := sampleMessage(EventDown)
	msg.Title, msg.Body, msg.URL = "DOWN", "body", "http://pg.local/#/sensor/3"
	if err := n.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	r := <-got
	if r.path != "/api/services/notify/family" || r.auth != "Bearer llat" {
		t.Errorf("path %q auth %q", r.path, r.auth)
	}
	data, _ := r.body["data"].(map[string]any)
	if r.body["title"] != "DOWN" || r.body["message"] != "body" || data["url"] != msg.URL {
		t.Errorf("body = %v", r.body)
	}

	if _, err := newHomeAssistant(map[string]string{"server_url": srv.URL, "token": "t", "service": "light.turn_on"}); err == nil {
		t.Error("a non-notify service was accepted")
	}
}
