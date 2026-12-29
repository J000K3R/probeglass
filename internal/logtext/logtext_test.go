package logtext

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/lang"
)

func logger(opts Options) (*slog.Logger, *Handler, *bytes.Buffer) {
	var b bytes.Buffer
	h := New(&b, opts)
	return slog.New(h), h, &b
}

// after drops the time, which is the only part of a line that differs per run.
func after(line string) string { return line[len("2006-01-02 15:04:05"):] }

func TestLines(t *testing.T) {
	log, _, out := logger(Options{Hints: true, Language: "de", DocsURL: "https://docs/log"})
	for _, tc := range []struct {
		write func()
		want  string
	}{
		{func() { log.Info("starting probeglass", "config", "", "uid", 500, "gid", 500) },
			"     INFO   starting probeglass  config=\"\" uid=500 gid=500\n"},
		{func() {
			log.Info("http request", "method", "GET", "path", "/api/sensors", "status", 200, "duration_ms", int64(3))
		}, "     INFO   GET /api/sensors → 200 (3 ms)\n"},
		{func() {
			log.Error("alert delivery failed", "channel", "Mail to admin", "error", errors.New("535 no"))
		}, "  🔴 ERROR  alert delivery failed: 535 no  channel=\"Mail to admin\"\n" +
			indent + "↳ Was tun: " + lang.T("de", "log.alert-delivery") + "\n" +
			indent + "↳ Doku: https://docs/log#alert-delivery\n"},
		{func() {
			log.With("a", 1).WithGroup("g").Info("grouped", "b", 2, slog.Group("h", "c", 3))
		}, "     INFO   grouped  a=1 g.b=2 g.h.c=3\n"},
	} {
		out.Reset()
		tc.write()
		if got := after(out.String()); got != tc.want {
			t.Errorf("got\n%s\nwant\n%s", got, tc.want)
		}
	}
}

func TestHintsAndColour(t *testing.T) {
	log, _, out := logger(Options{Colour: true})
	log.Warn("slow request")
	if got := out.String(); strings.Contains(got, "↳") || !strings.Contains(got, yellow) {
		t.Errorf("got %q, want colour and no hint", got)
	}
	log, _, out = logger(Options{})
	log.Warn("slow request")
	if strings.Contains(out.String(), "\x1b") {
		t.Errorf("got %q, want no colour", out.String())
	}
}

// Names and answers come from other machines. None may write a line of its own or
// send a code to the terminal.
func TestNothingForgesALine(t *testing.T) {
	evil := "x\r\n2026-01-01 00:00:00  🔴 ERROR  forged\x1b[2J"
	log, _, out := logger(Options{})
	log.Warn("web server\n"+evil, "error", errors.New(evil), "name\n", evil)
	log.Info("http request", "method", "GET", "path", evil, "status", 404, "duration_ms", 1)
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Errorf("a control character got through: %q", out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	stamps := 0
	for _, l := range lines {
		if !strings.HasPrefix(l, " ") {
			stamps++
		}
	}
	if stamps != 2 {
		t.Errorf("%d lines look like entries, want 2:\n%s", stamps, out)
	}
}

func TestStarted(t *testing.T) {
	log, h, out := logger(Options{Language: "en"})
	if err := h.Started(); err != nil || !strings.Contains(out.String(), "🟢 OK") {
		t.Errorf("clean start: %q, %v", out, err)
	}
	log.With("a", 1).Warn("one")
	log.Error("two")
	out.Reset()
	if err := h.Started(); err != nil || !strings.Contains(out.String(), "🔴 ERROR") ||
		!strings.Contains(out.String(), lang.T("en", "log.started.trouble", 1, 1)) {
		t.Errorf("start with trouble: %q, %v", out, err)
	}
}

func TestTopics(t *testing.T) {
	for _, tc := range [][3]string{
		{"scheduled backup failed", "write: no space left on device", "disk-full"},
		{"scheduled backup failed", "something", "backup"},
		{"alert delivery failed", "500: database is locked", "alert-delivery"},
		{"store probe result", "database is locked (5) (SQLITE_BUSY)", "database-locked"},
		{"store probe result", "", "database"},
		{StartFailed, "cannot listen on :8080 — is another copy", "port-in-use"},
		{StartFailed, "ping database /data/x.db: unable to open database file (14)", "database-access"},
		{StartFailed, `invalid log_level "x"`, "configuration"},
		{StartFailed, "anything", "startup"},
		{"reconcile after create", "x", "internal"},
	} {
		if got := topicFor(tc[0], tc[1]); got != tc[2] {
			t.Errorf("topicFor(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
	known := map[string]bool{}
	for _, topic := range Topics {
		known[topic] = true
		for _, code := range lang.Codes {
			if lang.T(code, "log."+topic) == "" {
				t.Errorf("%s has no hint for %q", code, topic)
			}
		}
	}
	for _, rules := range [][]rule{causes, startCauses, messages} {
		for _, r := range rules {
			if !known[r.topic] {
				t.Errorf("%q is not in Topics", r.topic)
			}
		}
	}
}

// A message that is reworded would quietly lose its advice.
func TestMessagesExist(t *testing.T) {
	var logged []string
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "logtext") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch f := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = f.Sel.Name
			case *ast.Ident:
				name = f.Name
			}
			if name != "Warn" && name != "Error" && name != "warn" {
				return true
			}
			for _, arg := range call.Args {
				for {
					sum, ok := arg.(*ast.BinaryExpr)
					if !ok {
						break
					}
					arg = sum.X
				}
				if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						logged = append(logged, s)
					}
					break
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range append([]rule{{"alert delivery failed", ""}}, messages...) {
		found := false
		for _, msg := range logged {
			found = found || strings.HasPrefix(msg, r.text)
		}
		if !found {
			t.Errorf("nothing logs a message that starts with %q", r.text)
		}
	}
}
