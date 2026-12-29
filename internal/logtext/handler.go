// Package logtext writes the log for a person: one short line per event, warnings
// and errors marked so they stand out, and under each of them what to do and where
// the documentation has more. For programs there are "logfmt" and "json", which are
// the standard library's handlers.
package logtext

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
)

// Options are the choices a reader has.
type Options struct {
	Level    slog.Level
	Colour   bool   // ANSI colours; the marks are there either way
	Hints    bool   // the advice and the link under a warning or an error
	Language string // of the hints; the messages themselves are English
	DocsURL  string // the page the hints link to, without an anchor
}

// Handler is a slog.Handler. Copies made by WithAttrs and WithGroup share its state.
type Handler struct {
	*shared
	prefix string // the open groups, each followed by a dot
	attrs  []slog.Attr
}

type shared struct {
	mu       sync.Mutex
	out      io.Writer
	opts     Options
	language atomic.Value // string
	warnings atomic.Int64
	errors   atomic.Int64
}

// New returns a handler that writes to out.
func New(out io.Writer, opts Options) *Handler {
	h := &Handler{shared: &shared{out: out, opts: opts}}
	h.SetLanguage(opts.Language)
	return h
}

// SetLanguage changes the language of the hints from here on. An unknown one is
// English.
func (h *Handler) SetLanguage(code string) {
	if !lang.Known(code) {
		code = lang.Default
	}
	h.language.Store(code)
}

// Language is the language of the hints right now.
func (h *Handler) Language() string {
	code, ok := h.language.Load().(string)
	if !ok {
		return lang.Default
	}
	return code
}

// Enabled implements slog.Handler.
func (h *Handler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.opts.Level }

// WithAttrs implements slog.Handler.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append([]slog.Attr(nil), h.attrs...)
	for _, a := range attrs {
		c.attrs = append(c.attrs, slog.Attr{Key: h.prefix + a.Key, Value: a.Value})
	}
	return &c
}

// WithGroup implements slog.Handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.prefix += name + "."
	return &c
}

const (
	reset  = "\x1b[0m"
	dim    = "\x1b[2m"
	red    = "\x1b[1;31m"
	yellow = "\x1b[1;33m"
	cyan   = "\x1b[36m"

	// The width of the time and the level, so that what belongs to a line sits
	// under its message.
	indent = "                               "
)

// Handle implements slog.Handler.
func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	mark, colour := "   INFO ", ""
	switch {
	case r.Level >= slog.LevelError:
		mark, colour = "🔴 ERROR", red
		h.errors.Add(1)
	case r.Level >= slog.LevelWarn:
		mark, colour = "🟡 WARN ", yellow
		h.warnings.Add(1)
	case r.Level < slog.LevelInfo:
		mark, colour = "   DEBUG", dim
	}

	fields := make([]field, 0, len(h.attrs)+r.NumAttrs())
	for _, a := range h.attrs {
		fields = flatten(fields, "", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		fields = flatten(fields, h.prefix, a)
		return true
	})

	// What went wrong belongs to the sentence, not among the details.
	msg, cause := r.Message, ""
	if req, rest, ok := request(r.Message, fields); ok {
		msg, fields = req, rest
	}
	rest := fields[:0]
	for _, f := range fields {
		if cause == "" && (f.key == "error" || f.key == "err") {
			cause = f.value
			continue
		}
		rest = append(rest, f)
	}
	if cause != "" {
		msg += ": " + cause
	}

	var b bytes.Buffer
	at := r.Time
	if at.IsZero() {
		at = time.Now()
	}
	h.paint(&b, dim, at.Local().Format("2006-01-02 15:04:05"))
	b.WriteString("  ")
	h.paint(&b, colour, mark)
	b.WriteString("  ")
	lines := strings.Split(strings.TrimRight(msg, "\r\n"), "\n")
	h.paint(&b, colour, clean(lines[0]))
	for i, f := range rest {
		if i == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(' ')
		h.paint(&b, dim, clean(f.key)+"=")
		b.WriteString(quote(f.value))
	}
	b.WriteByte('\n')
	// A stack trace or a long configuration error. Indented, so that nothing inside
	// a message can pass for a line of its own.
	for _, line := range lines[1:] {
		b.WriteString(indent + clean(line) + "\n")
	}
	if h.opts.Hints && r.Level >= slog.LevelWarn {
		code, topic := h.Language(), topicFor(r.Message, cause)
		b.WriteString(indent + "↳ " + lang.T(code, "log.hint") + ": " + lang.T(code, "log."+topic) + "\n")
		if h.opts.DocsURL != "" {
			b.WriteString(indent + "↳ " + lang.T(code, "log.docs") + ": ")
			h.paint(&b, cyan, h.opts.DocsURL+"#"+topic)
			b.WriteByte('\n')
		}
	}
	return h.write(b.Bytes())
}

// Started says in one line whether the start went well, so that nobody has to read
// the lines above it to find out.
func (h *Handler) Started() error {
	if h.opts.Level > slog.LevelInfo {
		return nil
	}
	code := h.Language()
	warnings, errors := h.warnings.Load(), h.errors.Load()
	var b bytes.Buffer
	h.paint(&b, dim, time.Now().Format("2006-01-02 15:04:05"))
	if warnings+errors == 0 {
		b.WriteString("  🟢 OK     " + lang.T(code, "log.started.ok") + "\n")
	} else {
		mark := "🟡 WARN "
		if errors > 0 {
			mark = "🔴 ERROR"
		}
		b.WriteString("  " + mark + "  " + lang.T(code, "log.started.trouble", errors, warnings) + "\n")
	}
	return h.write(b.Bytes())
}

func (h *Handler) write(p []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.out.Write(p)
	return err
}

func (h *Handler) paint(b *bytes.Buffer, colour, s string) {
	if !h.opts.Colour || colour == "" {
		b.WriteString(s)
		return
	}
	b.WriteString(colour + s + reset)
}

type field struct{ key, value string }

func flatten(out []field, prefix string, a slog.Attr) []field {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindGroup:
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, g := range v.Group() {
			out = flatten(out, prefix, g)
		}
		return out
	case slog.KindTime:
		return append(out, field{prefix + a.Key, v.Time().Local().Format("2006-01-02 15:04:05")})
	default:
		if a.Key == "" {
			return out
		}
		return append(out, field{prefix + a.Key, v.String()})
	}
}

// request turns the four fields of a request line into "GET /api/sensors → 200 (3 ms)".
func request(msg string, fields []field) (line string, rest []field, ok bool) {
	if msg != "http request" && msg != "http request failed" {
		return "", nil, false
	}
	got := map[string]string{}
	for _, f := range fields {
		switch f.key {
		case "method", "path", "status", "duration_ms":
			got[f.key] = f.value
		default:
			rest = append(rest, f)
		}
	}
	if len(got) != 4 {
		return "", nil, false
	}
	line = clean(got["method"]) + " " + clean(got["path"]) + " → " + got["status"] + " (" + got["duration_ms"] + " ms)"
	return line, rest, true
}

// clean escapes what a terminal would act on. Names, paths and answers from other
// machines end up in the log, and none of them may move the cursor or forge a line.
func clean(s string) string {
	s = strings.ReplaceAll(strings.TrimSuffix(s, "\r"), "\t", "    ")
	if strings.IndexFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteRune(r)
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}

func quote(s string) string {
	if s == "" || strings.ContainsAny(s, " \"=") || clean(s) != s {
		return strconv.Quote(s)
	}
	return s
}
