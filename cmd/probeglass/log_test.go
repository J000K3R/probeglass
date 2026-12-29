package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/j000k3r/probeglass/internal/config"
)

func TestLogFormats(t *testing.T) {
	for format, want := range map[string]string{
		"text":   "🟡 WARN   web server: odd",
		"logfmt": `level=WARN msg="web server" error=odd`,
		"json":   `"level":"WARN","msg":"web server","error":"odd"`,
	} {
		path := filepath.Join(t.TempDir(), "log")
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.LogFormat = format
		logger, text := newLogger(cfg, out)
		if (text != nil) != (format == "text") {
			t.Errorf("%s: the handler for people is %v", format, text)
		}
		if _, err := (serverErrors{logger}).Write([]byte("odd\n")); err != nil {
			t.Fatal(err)
		}
		if _, err := (serverErrors{logger}).Write([]byte("http: panic serving x: boom\n")); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), want) || !strings.Contains(string(got), "ERROR") {
			t.Errorf("%s: got\n%s\nwant a line with %s, and an error for the panic", format, got, want)
		}
	}
}

// The reason a start failed is said once: by the log in the format for people, by
// main in the others.
func TestLogEnd(t *testing.T) {
	cause := errors.New("no")
	cfg := config.Default()
	if err := logEnd(cause, cfg, "de"); !errors.Is(err, errLogged) {
		t.Errorf("text: got %v, want errLogged", err)
	}
	cfg.LogFormat = "json"
	if err := logEnd(cause, cfg, "de"); !errors.Is(err, cause) {
		t.Errorf("json: got %v, want the cause", err)
	}
}
