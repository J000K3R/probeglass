package notify

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
	"github.com/j000k3r/probeglass/internal/model"
)

// This file is about the words of a message: which language it is in, which texts
// a channel replaced with its own, and the variables those may use.

// LanguageKey is the channel setting that fixes the language of its messages.
// Empty follows the dashboard.
const LanguageKey = "language"

// Events lists the messages whose texts can be changed, in the order the channel
// form offers them.
var Events = []Event{EventDown, EventUp, EventReminder, EventEscalation, EventTest, EventReport}

// Samples lists the ready-made wordings the editor offers for every message. They
// are written in the notation of RichText.
var Samples = []string{"short", "details", "friendly", "loud", "technical"}

// AnyEvent stands for the text of every alert that has none of its own.
const AnyEvent Event = "any"

// SampleText is one ready-made wording of a message.
func SampleText(sample string, ev Event, code string) (title, body string) {
	key := "sample." + sample + "." + string(ev) + "."
	return lang.T(code, key+"title"), lang.T(code, key+"body")
}

// Variables lists what a text may contain between percent signs, by event. The
// report is about all sensors, so nothing about a single one is in it.
func Variables(ev Event) []string {
	if ev == EventReport {
		return []string{"REPORT", "PERIOD", "UPTIME", "SENSORS", "OUTAGES", "DOWNTIME", "HEADLINE", "SUMMARY", "TIME", "URL"}
	}
	return []string{"NAME", "TYPE", "TARGET", "GROUP", "TAGS", "STATUS", "MESSAGE", "LATENCY",
		"STATUS_CODE", "DOWN_FOR", "DOWN_SINCE", "FACTS", "TIME", "URL"}
}

// allVariables is every variable there is, which is what a text is searched for.
var allVariables = func() map[string]bool {
	all := map[string]bool{}
	for _, ev := range Events {
		for _, v := range Variables(ev) {
			all[v] = true
		}
	}
	return all
}()

var variablePattern = regexp.MustCompile(`%([A-Za-z_]+)%`)

// templateSource turns %NAME% into the template action that prints it. The value is
// looked up while the template runs and never becomes part of its source, so what a
// probe read cannot be executed. A line whose variables are all empty goes away:
// that is what lets "Group: %GROUP%" stand in a text used for sensors without one.
// A nil vars keeps every line, which is what checking a text wants.
func templateSource(text string, vars map[string]string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := lines[:0]
	for _, line := range lines {
		found, filled := false, false
		line = variablePattern.ReplaceAllStringFunc(line, func(m string) string {
			name := strings.ToUpper(strings.Trim(m, "%"))
			if !allVariables[name] {
				return m
			}
			found = true
			filled = filled || vars == nil || vars[name] != ""
			return fmt.Sprintf("{{index .Vars %q}}", name)
		})
		if !found || filled {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// customText is the channel's own text for an event: the one written for exactly
// that event, or else the one written for every alert. The latter is about a sensor
// and so never applies to the report.
func customText(cfg map[string]string, key string, ev Event) string {
	if own := strings.TrimSpace(cfg[key+"_"+string(ev)]); own != "" {
		return own
	}
	if ev == EventReport {
		return ""
	}
	return strings.TrimSpace(cfg[key])
}

// textKeys lists every configuration key that holds a text.
func textKeys() []string {
	keys := []string{TemplateTitleKey, TemplateBodyKey, HeadlineKey, LeadKey, mailButtonKey, mailFooterKey}
	for _, ev := range Events {
		for _, key := range []string{TemplateTitleKey, TemplateBodyKey, HeadlineKey, LeadKey} {
			keys = append(keys, key+"_"+string(ev))
		}
	}
	return keys
}

// validateTexts checks the language, the look of a mail and that every text parses.
func validateTexts(cfg map[string]string) error {
	if code := FieldValue(cfg, LanguageKey); code != "" && !lang.Known(code) {
		return fmt.Errorf("language must be one of %s", strings.Join(lang.Codes, ", "))
	}
	if format := FieldValue(cfg, TextFormatKey); format != "" && format != RichText {
		return fmt.Errorf("%s must be empty or %q", TextFormatKey, RichText)
	}
	if err := validateMailDesign(cfg); err != nil {
		return err
	}
	for _, key := range textKeys() {
		if raw := strings.TrimSpace(cfg[key]); raw != "" {
			if _, err := template.New(key).Parse(templateSource(raw, nil)); err != nil {
				return fmt.Errorf("%s is not a valid template: %w", key, err)
			}
		}
	}
	return nil
}

// DashboardLanguage is the language messages use when their channel names none: the
// one the first active administrator reads the dashboard in.
func (d *Dispatcher) DashboardLanguage(ctx context.Context) string {
	users, err := d.store.ListUsers(ctx)
	if err != nil {
		return lang.Default
	}
	for _, u := range users {
		if u.Role == model.RoleAdmin && !u.Disabled {
			if code := u.Pref(model.PrefLanguage); lang.Known(code) {
				return code
			}
			break
		}
	}
	return lang.Default
}

// Language decides the language of a channel's messages. A webhook is read by a
// program, which may match on the words, so it stays English unless told otherwise.
func (d *Dispatcher) Language(ctx context.Context, ch model.Channel) string {
	if code := FieldValue(ch.Config, LanguageKey); lang.Known(code) {
		return code
	}
	if ch.Type == "webhook" {
		return lang.Default
	}
	return d.DashboardLanguage(ctx)
}

// Example is what a preview is about: a message for an event that has not happened.
type Example struct {
	Type    string // of the channel
	Config  map[string]string
	Event   Event
	Lang    string
	BaseURL string
	Report  *Report // the real one, since there is always a week to write about
	Images  func(id int64) (string, []byte, error)
	Now     time.Time
	Edit    bool // draws a mail for the editor, with its variables as blocks
}

// Previewed is a message as its reader would get it. HTML is a whole page for a mail
// and the formatted text for any other channel, which then has a Frame as well.
type Previewed struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	HTML  string `json:"html,omitempty"`
	// Subject is the title as HTML with its variables as blocks, for the editor.
	Subject string            `json:"subject,omitempty"`
	Values  map[string]string `json:"values,omitempty"` // of the variables, likewise
	Frame   *Frame            `json:"frame,omitempty"`
	// Config is what the editor has to take over before it changes anything: texts in
	// an older notation, rewritten in the one it keeps.
	Config map[string]string `json:"config,omitempty"`
}

// Preview renders one message of a configuration against an example, so that
// somebody writing a text can read it before anything breaks. The rest of the
// configuration may still be incomplete.
func Preview(ex Example) (Previewed, error) {
	var out Previewed
	if !slices.Contains(Events, ex.Event) {
		return out, fmt.Errorf("unknown message %q", ex.Event)
	}
	if err := validateTexts(ex.Config); err != nil {
		return out, err
	}
	if ex.Event == EventReport && ex.Report == nil {
		return out, errors.New("there is no report to show")
	}
	// Without an address of its own ProbeGlass sends no links, so none is shown.
	base := strings.TrimRight(ex.BaseURL, "/")
	msg := Message{Event: ex.Event, Lang: ex.Lang, URL: base, Time: ex.Now, Images: ex.Images}
	if ex.Event == EventReport {
		msg.Report = ex.Report
	} else {
		if base != "" {
			msg.URL = base + "/#/sensor/1"
		}
		msg.Sensor = model.Sensor{Name: "NAS", Type: model.SensorHTTP, Target: "http://192.168.1.10",
			Group: "Homelab", Tags: []string{"storage"}}
		msg.Result = model.Result{Message: "connection refused"}
		msg.Incident = &model.Incident{StartedAt: ex.Now.Add(-12 * time.Minute)}
		if ex.Event == EventUp || ex.Event == EventTest {
			msg.Result = model.Result{Success: true, StatusCode: 200, LatencyMS: 42, Message: "HTTP 200 OK"}
		}
	}
	msg.Title, msg.Body = render(msg, ex.Config, ex.Now)
	out.Title, out.Body = msg.Title, msg.Body
	if ex.Type == "email" {
		e := &emailNotifier{cfg: ex.Config, host: firstNonEmpty(ex.Config["host"], "smtp.example.org"),
			port: 587, security: firstNonEmpty(ex.Config["security"], "starttls")}
		if n, err := strconv.Atoi(FieldValue(ex.Config, "port")); err == nil {
			e.port = n
		}
		if ex.Edit {
			out.Values = msg.data(ex.Now).Vars
			msg.edit = &editing{vars: out.Values}
			title := firstNonEmpty(customText(ex.Config, TemplateTitleKey, ex.Event), lang.T(ex.Lang, "msg."+string(ex.Event)+".title"))
			out.Subject = string(mailView{edit: msg.edit}.Show(msg.own(title)))
		}
		page, err := e.html(msg, msg.Title, &images{load: ex.Images, address: inPage})
		if err != nil {
			return out, err
		}
		out.HTML = string(page)
		return out, nil
	}
	return out, previewChat(ex, msg, &out)
}
