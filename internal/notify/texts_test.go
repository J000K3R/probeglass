package notify

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

func TestVariables(t *testing.T) {
	msg := sampleMessage(EventDown)
	msg.Sensor.Group = ""
	for _, tc := range []struct{ name, text, want string }{
		{"plain", "%NAME% (%TYPE%): %MESSAGE%", "Gateway ping (ping): 100% packet loss"},
		{"any case", "%name%", "Gateway ping"},
		{"an empty line goes away", "a\nGroup: %GROUP%\nb", "a\nb"},
		{"half a line stays", "%NAME% %GROUP%", "Gateway ping"},
		{"unknown stays", "%NAME% %NOPE% 50%", "Gateway ping %NOPE% 50%"},
		{"beside a Go template", "{{.Name}}: %STATUS%", "Gateway ping: down"},
		{"status in the language", "%STATUS%", "down"},
	} {
		if _, got := render(msg, map[string]string{TemplateBodyKey: tc.text}, msg.Time); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	// What a probe read is a value, never a template.
	msg.Result.Message = "{{.Sensor.Target}} %TARGET%"
	if _, got := render(msg, map[string]string{TemplateBodyKey: "%MESSAGE%"}, msg.Time); got != msg.Result.Message {
		t.Errorf("a message was executed: %q", got)
	}
}

func TestOwnTextPerEvent(t *testing.T) {
	cfg := map[string]string{TemplateTitleKey: "any %NAME%", "title_template_up": "ok %NAME%", "body_template_down": "%GROUP%"}
	for ev, want := range map[Event]string{EventDown: "any Gateway ping", EventUp: "ok Gateway ping", EventTest: "any Gateway ping"} {
		msg := sampleMessage(ev)
		if got, _ := render(msg, cfg, msg.Time); got != want {
			t.Errorf("%s: %q, want %q", ev, got, want)
		}
	}
	// A text that comes out empty must not become an empty alert.
	msg := sampleMessage(EventDown)
	msg.Sensor.Group = ""
	if _, body := render(msg, cfg, msg.Time); !strings.Contains(body, "Gateway ping is DOWN") {
		t.Errorf("body = %q", body)
	}
}

func TestValidateTexts(t *testing.T) {
	ch := model.Channel{Name: "n", Type: "ntfy", Config: map[string]string{"topic": "t", "body_template_up": "{{.Name"}}
	if err := ValidateChannel(ch); err == nil || !strings.Contains(err.Error(), "body_template_up") {
		t.Errorf("a broken text was accepted: %v", err)
	}
	ch.Config = map[string]string{"topic": "t", LanguageKey: "xx"}
	if ValidateChannel(ch) == nil {
		t.Error("an unknown language was accepted")
	}
	ch.Config = map[string]string{"topic": "t", LanguageKey: "de", "title_template_down": "%NAME%"}
	if err := ValidateChannel(ch); err != nil {
		t.Error(err)
	}
}

// Every built-in text has to come out whole: no percent sign left over from a
// variable that does not exist for its event.
func TestPreviewOfEveryBuiltInText(t *testing.T) {
	rep := &Report{Body: "the week", Uptime: "100%"}
	for _, code := range lang.Codes {
		for _, ev := range Events {
			out, err := Preview(Example{Type: "email", Event: ev, Lang: code, Report: rep, Now: time.Now()})
			if err != nil || out.Title == "" || out.Body == "" || variablePattern.MatchString(out.Title+out.Body) {
				t.Errorf("%s %s: %q %q %v", code, ev, out.Title, out.Body, err)
			}
			if !strings.Contains(out.HTML, "data:image/png") || strings.Contains(out.HTML, "cid:") {
				t.Errorf("%s %s: the page cannot show its logo", code, ev)
			}
		}
	}
	if _, err := Preview(Example{Event: "nope"}); err == nil {
		t.Error("an unknown event was accepted")
	}
}

func TestLanguageFollowsTheAdministrator(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := NewDispatcher(st, log, "")
	mail := model.Channel{Type: "email"}
	if got := d.Language(ctx, mail); got != "en" {
		t.Errorf("without accounts: %q", got)
	}
	u := &model.User{Username: "admin", PasswordHash: "x", Role: model.RoleAdmin, Prefs: map[string]string{model.PrefLanguage: "de"}}
	if err := st.CreateFirstUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPref(ctx, u.ID, model.PrefLanguage, "de"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ch   model.Channel
		want string
	}{
		{mail, "de"},
		{model.Channel{Type: "email", Config: map[string]string{LanguageKey: "en"}}, "en"},
		{model.Channel{Type: "webhook"}, "en"},
		{model.Channel{Type: "webhook", Config: map[string]string{LanguageKey: "de"}}, "de"},
	} {
		if got := d.Language(ctx, tc.ch); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.ch, got, tc.want)
		}
	}
}

// TestPreviewHasTheLinksOfTheRealMail holds the preview to what is sent: without an
// address of its own ProbeGlass cannot link anywhere.
func TestPreviewHasTheLinksOfTheRealMail(t *testing.T) {
	for base, want := range map[string]bool{"": false, "http://pg.lan": true} {
		out, err := Preview(Example{Type: "email", Event: EventDown, Lang: "en", BaseURL: base, Now: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.HTML, "Open sensor"); got != want {
			t.Errorf("base address %q: button shown = %v, want %v", base, got, want)
		}
	}
}
