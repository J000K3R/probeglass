package notify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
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

func TestEmailSendsTextAndHTML(t *testing.T) {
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
		text, page, logo := mailParts(t, s.data)
		if text != "Küche is DOWN.\r\nError: timeout" {
			t.Errorf("text = %q", text)
		}
		if !strings.Contains(page, "Gateway ping is down.") || !strings.Contains(page, `src="cid:`+mailLogoID+`"`) {
			t.Errorf("html = %s", page)
		}
		if !bytes.Equal(logo, mailLogo) {
			t.Error("the logo did not survive the trip")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no mail arrived")
	}
}

// mailParts takes a raw message apart the way a mail client does.
func mailParts(t *testing.T, raw string) (text, page string, logo []byte) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var walk func(contentType string, r io.Reader)
	walk = func(contentType string, r io.Reader) {
		kind, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(kind, "multipart/") {
			t.Fatalf("unexpected %s", kind)
		}
		mr := multipart.NewReader(r, params["boundary"])
		for {
			p, err := mr.NextPart() // decodes quoted-printable
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ct := p.Header.Get("Content-Type")
			if strings.HasPrefix(ct, "multipart/") {
				walk(ct, p)
				continue
			}
			b, err := io.ReadAll(p)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case strings.HasPrefix(ct, "text/plain"):
				text = string(b)
			case strings.HasPrefix(ct, "text/html"):
				page = string(b)
			case ct == "image/png":
				if logo, err = base64.StdEncoding.DecodeString(string(b)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	walk(m.Header.Get("Content-Type"), m.Body)
	return text, page, logo
}

func testEmail(t *testing.T, extra map[string]string) *emailNotifier {
	t.Helper()
	cfg := map[string]string{"host": "smtp.example.org", "from": "a@example.org", "to": "b@example.org"}
	for k, v := range extra {
		cfg[k] = v
	}
	n, err := newEmail(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return n.(*emailNotifier)
}

func TestEmailHTMLPerEvent(t *testing.T) {
	for _, tc := range []struct {
		event Event
		want  []string
		not   string
	}{
		{EventDown, []string{"Gateway ping is down.", "100% packet loss", "192.168.1.1", "Network", "Open sensor", lookDown.Hero}, "still down"},
		{EventReminder, []string{"Gateway ping is still down.", "9m 0s"}, "acknowledged"},
		{EventEscalation, []string{"Gateway ping is still down.", "Nobody has acknowledged", "100% packet loss"}, ""},
		{EventUp, []string{"Gateway ping is back up.", "It was down for 9m 0s.", "12 ms", lookUp.Hero}, "Response"},
		{EventTest, []string{"This channel works.", "smtp.example.org, port 587", "STARTTLS", "Open dashboard"}, "192.168.1.1"},
	} {
		msg := sampleMessage(tc.event)
		msg.Title, msg.Body = render(msg, nil, msg.Time)
		_, page, _ := mailParts(t, string(testEmail(t, nil).compose(msg)))
		for _, want := range tc.want {
			if !strings.Contains(page, want) {
				t.Errorf("%s: html lacks %q", tc.event, want)
			}
		}
		if tc.not != "" && strings.Contains(page, tc.not) {
			t.Errorf("%s: html has %q", tc.event, tc.not)
		}
		if strings.Contains(page, "ZgotmplZ") {
			t.Errorf("%s: html/template refused a value", tc.event)
		}
	}
}

// What a probe reads comes from the other end of the connection, so it must not
// be able to put markup or a script link into somebody's mailbox.
func TestEmailEscapesWhatTheProbeRead(t *testing.T) {
	msg := sampleMessage(EventDown)
	msg.Result.Message = `<img src=x onerror=alert(1)>`
	msg.URL = "javascript:alert(1)"
	msg.Title, msg.Body = render(msg, nil, msg.Time)
	_, page, _ := mailParts(t, string(testEmail(t, nil).compose(msg)))
	if strings.Contains(page, "<img src=x") || strings.Contains(page, `href="javascript:`) {
		t.Errorf("markup got through:\n%s", page)
	}
}

func TestEmailHTMLShowsCustomTemplates(t *testing.T) {
	cfg := map[string]string{TemplateTitleKey: "Alarm: {{.Name}}", TemplateBodyKey: "Bitte nachsehen.\n\nZiel {{.Target}}"}
	msg := sampleMessage(EventDown)
	msg.Title, msg.Body = render(msg, cfg, msg.Time)
	_, page, _ := mailParts(t, string(testEmail(t, cfg).compose(msg)))
	for _, want := range []string{">Alarm: Gateway ping</h1>", ">Bitte nachsehen.</p>", ">Ziel 192.168.1.1</p>"} {
		if !strings.Contains(page, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if strings.Contains(page, "Down since") {
		t.Error("the built-in facts are shown beside a custom body")
	}
}

func reportMessage(cfg map[string]string) Message {
	msg := Message{Event: EventReport, Report: &Report{
		Body: "line one\nline two", Uptime: "99.9%", Sensors: 2,
		Headline: "99.9% up this week.", Summary: "2 sensors", Lamps: []Tone{ToneOK, ToneCrit}, LampText: "1 down now",
		Sections: []ReportSection{{Title: "Most trouble", Rows: []ReportRow{{Name: "NAS", Value: "98%", Note: "1 outage", Tone: ToneCrit}}}},
	}}
	msg.Title, msg.Body = render(msg, cfg, time.Now())
	return msg
}

func TestEmailHTMLReport(t *testing.T) {
	// The general texts are written for one sensor and do not apply to a report.
	cfg := map[string]string{TemplateBodyKey: "x", TemplateTitleKey: "y"}
	msg := reportMessage(cfg)
	if msg.Title != "📊 Weekly report: 99.9% up" || msg.Body != "line one\nline two" {
		t.Errorf("title %q, body %q", msg.Title, msg.Body)
	}
	_, page, _ := mailParts(t, string(testEmail(t, cfg).compose(msg)))
	for _, want := range []string{"99.9% up this week.", ToneOK.lamp(), ToneCrit.lamp(), "1 down now", "Most trouble", "NAS", "1 outage", "98%"} {
		if !strings.Contains(page, want) {
			t.Errorf("html lacks %q", want)
		}
	}
}

func TestEmailHTMLReportWithOwnText(t *testing.T) {
	cfg := map[string]string{"title_template_report": "Woche: %UPTIME%", "body_template_report": "Hallo!\n%REPORT%\nBis bald."}
	_, page, _ := mailParts(t, string(testEmail(t, cfg).compose(reportMessage(cfg))))
	last := -1
	for _, want := range []string{">Woche: 99.9%</h1>", ">Hallo!</p>", "Most trouble", ">Bis bald.</p>"} {
		at := strings.Index(page, want)
		if at <= last {
			t.Errorf("%q is missing or out of order", want)
		}
		last = at
	}
	if strings.Contains(page, "line one") {
		t.Error("the report is there twice, as text and as sections")
	}

	cfg = map[string]string{"body_template_report": "Nur das."}
	_, page, _ = mailParts(t, string(testEmail(t, cfg).compose(reportMessage(cfg))))
	if strings.Contains(page, "Most trouble") {
		t.Error("a text without %REPORT% still brings the sections")
	}
}

func TestEmailInGerman(t *testing.T) {
	for ev, want := range map[Event]string{
		EventDown: "Gateway ping ist ausgefallen.", EventReminder: "weiterhin ausgefallen.", EventEscalation: "noch niemand bestätigt",
		EventUp: "Der Ausfall dauerte 9m 0s.", EventTest: "Dieser Kanal funktioniert.",
	} {
		msg := sampleMessage(ev)
		msg.Lang = "de"
		msg.Title, msg.Body = render(msg, nil, msg.Time)
		_, page, _ := mailParts(t, string(testEmail(t, nil).compose(msg)))
		if !strings.Contains(page, want) || !strings.Contains(page, `<html lang="de">`) {
			t.Errorf("%s: html lacks %q", ev, want)
		}
	}
}

func TestEmailSenderName(t *testing.T) {
	for _, tc := range []struct{ from, name, want string }{
		{"a@example.org", "", `"ProbeGlass" <a@example.org>`},
		{"Homelab <a@example.org>", "", `"Homelab" <a@example.org>`},
		{"Homelab <a@example.org>", "Keller", `"Keller" <a@example.org>`},
		{"a@example.org", "Wächter, Büro", "=?utf-8?b?V8OkY2h0ZXIsIELDvHJv?= <a@example.org>"},
		{"a@example.org", "x\r\nBcc: b@example.org", "=?utf-8?b?eA0KQmNjOiBiQGV4YW1wbGUub3Jn?= <a@example.org>"},
	} {
		n, err := newEmail(map[string]string{"host": "smtp.example.org", "to": "b@example.org",
			"from": tc.from, "from_name": tc.name})
		if err != nil {
			t.Fatal(err)
		}
		if got := n.(*emailNotifier).from.String(); got != tc.want {
			t.Errorf("from %q, name %q: got %s, want %s", tc.from, tc.name, got, tc.want)
		}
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
