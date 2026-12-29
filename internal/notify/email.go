package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// emailNotifier sends alerts through an SMTP server, as HTML with a
// plain-text version beside it.
//
// Mail is the channel that needs no app on the phone and no account at a chat
// service: every household already has an address, and a mail provider or the
// router's own relay is enough to deliver to it.
type emailNotifier struct {
	host     string
	port     int
	security string // starttls, tls or none
	username string
	password string
	from     *mail.Address
	to       []*mail.Address
	timeout  time.Duration
	// cfg is read again for the texts the channel replaced with its own.
	cfg map[string]string
	// dial is replaceable in tests.
	dial func(ctx context.Context, addr string) (net.Conn, error)
}

func newEmail(cfg map[string]string) (Notifier, error) {
	host := FieldValue(cfg, "host")
	if host == "" {
		return nil, permanentError("SMTP server is required")
	}
	if strings.ContainsAny(host, "/: ") {
		return nil, permanentError("SMTP server is a host name only, without a scheme or port")
	}
	security := strings.ToLower(FieldValue(cfg, "security"))
	if security == "" {
		security = "starttls"
	}
	defPort := 587
	switch security {
	case "starttls":
	case "tls":
		defPort = 465
	case "none":
		defPort = 25
	default:
		return nil, permanentError("security must be starttls, tls or none")
	}
	port := defPort
	if raw := FieldValue(cfg, "port"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			return nil, permanentError("port must be a number from 1 to 65535")
		}
		port = n
	}
	from, err := mail.ParseAddress(FieldValue(cfg, "from"))
	if err != nil {
		return nil, permanentError("sender address is not a valid mail address")
	}
	// The name may also be part of the address, as in "Homelab <a@example.org>".
	from.Name = firstNonEmpty(FieldValue(cfg, "from_name"), from.Name, "ProbeGlass")
	var to []*mail.Address
	for _, part := range strings.FieldsFunc(FieldValue(cfg, "to"), func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, err := mail.ParseAddress(part)
		if err != nil {
			return nil, permanentError("recipient %q is not a valid mail address", part)
		}
		to = append(to, a)
	}
	if len(to) == 0 {
		return nil, permanentError("at least one recipient is required")
	}
	username := FieldValue(cfg, "username")
	password := cfg["password"]
	if username != "" && password == "" {
		return nil, permanentError("a user name needs a password")
	}
	n := &emailNotifier{
		host: host, port: port, security: security,
		username: username, password: password,
		from: from, to: to, timeout: 20 * time.Second,
		cfg: cfg,
	}
	n.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		d := &net.Dialer{Timeout: 10 * time.Second}
		if n.security == "tls" {
			td := &tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: n.host, MinVersion: tls.VersionTLS12}}
			return td.DialContext(ctx, "tcp", addr)
		}
		return d.DialContext(ctx, "tcp", addr)
	}
	return n, nil
}

// Type implements Notifier.
func (e *emailNotifier) Type() string { return "email" }

// Send implements Notifier.
func (e *emailNotifier) Send(ctx context.Context, msg Message) error {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	addr := net.JoinHostPort(e.host, strconv.Itoa(e.port))
	conn, err := e.dial(ctx, addr)
	if err != nil {
		return retryableError("connect to %s: %s", addr, describeHTTPError(err))
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	c, err := smtp.NewClient(conn, e.host)
	if err != nil {
		return smtpError("greeting", err)
	}
	defer c.Close()

	if e.security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return permanentError("%s does not offer STARTTLS; choose security \"tls\" or \"none\"", addr)
		}
		if err := c.StartTLS(&tls.Config{ServerName: e.host, MinVersion: tls.VersionTLS12}); err != nil {
			return smtpError("STARTTLS", err)
		}
	}
	if e.username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return permanentError("%s does not accept a login", addr)
		}
		if err := c.Auth(loginAuth(e.username, e.password, e.host, e.security != "none")); err != nil {
			return smtpError("login", err)
		}
	}
	if err := c.Mail(e.from.Address); err != nil {
		return smtpError("sender", err)
	}
	for _, rcpt := range e.to {
		if err := c.Rcpt(rcpt.Address); err != nil {
			return smtpError("recipient "+rcpt.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return smtpError("data", err)
	}
	if _, err := w.Write(e.compose(msg)); err != nil {
		return retryableError("write message: %v", err)
	}
	if err := w.Close(); err != nil {
		return smtpError("message", err)
	}
	_ = c.Quit()
	return nil
}

// compose builds the RFC 5322 message: the text every channel gets, and the same
// as HTML with the pictures it shows. A message whose HTML cannot be drawn goes out as
// text alone, because an alert that looks plain is better than none.
func (e *emailNotifier) compose(msg Message) []byte {
	subject := strings.Join(strings.Fields(msg.Title), " ")
	if subject == "" {
		subject = "ProbeGlass"
	}
	recipients := make([]string, len(e.to))
	for i, a := range e.to {
		recipients[i] = a.String()
	}
	now := msg.Time
	if now.IsZero() {
		now = time.Now()
	}

	var buf bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	h("From", e.from.String())
	h("To", strings.Join(recipients, ", "))
	h("Subject", mime.QEncoding.Encode("utf-8", subject))
	h("Date", now.Format(time.RFC1123Z))
	h("Message-ID", "<"+randomID()+"@probeglass>")
	h("MIME-Version", "1.0")
	h("Auto-Submitted", "auto-generated")
	h("X-ProbeGlass-Event", string(msg.Event))

	pics := &images{load: msg.Images, address: inMail}
	page, err := e.html(msg, subject, pics)
	text := msg.Body
	if own := customText(e.cfg, TemplateBodyKey, msg.Event); own != "" {
		if rich := msg.rich(own); rich != "" {
			text = plainText(rich)
			if msg.Report != nil {
				text = strings.ReplaceAll(text, reportMark, msg.Report.Body)
			}
			text = strings.ReplaceAll(text, factsMark, factsText(msg.facts()))
		}
	}
	if err != nil {
		h("Content-Type", "text/plain; charset=utf-8")
		h("Content-Transfer-Encoding", "quoted-printable")
		buf.WriteString("\r\n")
		writeQuoted(&buf, text)
		buf.WriteString("\r\n")
		return buf.Bytes()
	}

	// alternative( text, related( html, logo ) ), least preferred first.
	alt := multipart.NewWriter(&buf)
	h("Content-Type", mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": alt.Boundary()}))
	buf.WriteString("\r\n")
	part(alt, func(w io.Writer) { writeQuoted(w, text) },
		"Content-Type", "text/plain; charset=utf-8", "Content-Transfer-Encoding", "quoted-printable")

	var inner bytes.Buffer
	rel := multipart.NewWriter(&inner)
	part(rel, func(w io.Writer) { writeQuoted(w, string(page)) },
		"Content-Type", "text/html; charset=utf-8", "Content-Transfer-Encoding", "quoted-printable")
	for i, img := range pics.list {
		name := fmt.Sprintf("image%d.%s", i+1, strings.TrimPrefix(img.MediaType, "image/"))
		part(rel, func(w io.Writer) { writeBase64(w, img.Data) },
			"Content-Type", img.MediaType, "Content-Transfer-Encoding", "base64",
			"Content-ID", "<"+img.ID+">", "Content-Disposition", `inline; filename="`+name+`"`)
	}
	_ = rel.Close()
	part(alt, func(w io.Writer) { _, _ = w.Write(inner.Bytes()) },
		"Content-Type", mime.FormatMediaType("multipart/related", map[string]string{"boundary": rel.Boundary(), "type": "text/html"}))
	_ = alt.Close()
	return buf.Bytes()
}

// part adds one part to mw. Every writer here ends in a bytes.Buffer, which cannot
// fail, so there is no error to hand on.
func part(mw *multipart.Writer, body func(io.Writer), header ...string) {
	h := textproto.MIMEHeader{}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	if w, err := mw.CreatePart(h); err == nil {
		body(w)
	}
}

// writeQuoted writes text as quoted-printable with the line ends mail wants.
func writeQuoted(w io.Writer, text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	qp := quotedprintable.NewWriter(w)
	_, _ = qp.Write([]byte(text))
	_ = qp.Close()
}

// writeBase64 writes data in lines of 76 characters, the most mail allows.
func writeBase64(w io.Writer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 0 {
		n := min(76, len(enc))
		_, _ = io.WriteString(w, enc[:n]+"\r\n")
		enc = enc[n:]
	}
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// smtpError classifies an SMTP failure: 4xx replies and broken connections are
// worth another try, 5xx replies are not.
func smtpError(step string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) {
		text := truncate(strings.TrimSpace(te.Msg), 200)
		if te.Code >= 400 && te.Code < 500 {
			return retryableError("%s: %d %s", step, te.Code, text)
		}
		return permanentError("%s: %d %s", step, te.Code, text)
	}
	return retryableError("%s: %s", step, describeHTTPError(err))
}

// loginAuth picks PLAIN, which every server offers, and refuses to send the
// password over a connection that is not encrypted unless the operator chose
// security "none" on purpose. net/smtp's own PlainAuth would refuse that case
// outright, even for a relay on the LAN that has no TLS at all.
func loginAuth(user, pass, host string, encrypted bool) smtp.Auth {
	return &plainAuth{user: user, pass: pass, host: host, encrypted: encrypted}
}

type plainAuth struct {
	user, pass, host string
	encrypted        bool
}

func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if a.encrypted && !server.TLS {
		return "", nil, errors.New("refusing to send the password over an unencrypted connection")
	}
	if server.Name != a.host {
		return "", nil, errors.New("wrong host name")
	}
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.pass), nil
}

func (a *plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}
