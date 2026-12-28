package notify

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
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

// Variables lists what a text may contain between percent signs, by event. The
// report is about all sensors, so nothing about a single one is in it.
func Variables(ev Event) []string {
	if ev == EventReport {
		return []string{"REPORT", "PERIOD", "UPTIME", "SENSORS", "OUTAGES", "DOWNTIME", "TIME", "URL"}
	}
	return []string{"NAME", "TYPE", "TARGET", "GROUP", "TAGS", "STATUS", "MESSAGE", "LATENCY",
		"STATUS_CODE", "DOWN_FOR", "DOWN_SINCE", "TIME", "URL"}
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
	keys := []string{TemplateTitleKey, TemplateBodyKey}
	for _, ev := range Events {
		keys = append(keys, TemplateTitleKey+"_"+string(ev), TemplateBodyKey+"_"+string(ev))
	}
	return keys
}

// validateTexts checks the language and that every text parses.
func validateTexts(cfg map[string]string) error {
	if code := FieldValue(cfg, LanguageKey); code != "" && !lang.Known(code) {
		return fmt.Errorf("language must be one of %s", strings.Join(lang.Codes, ", "))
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

// Preview renders the texts of a configuration for one event against an example, so
// that somebody writing one can read it before anything breaks. The report is the real
// one, since there is always a week to write about.
func Preview(cfg map[string]string, ev Event, code, baseURL string, report *Report, now time.Time) (title, body string, err error) {
	if !slices.Contains(Events, ev) {
		return "", "", fmt.Errorf("unknown message %q", ev)
	}
	if err := validateTexts(cfg); err != nil {
		return "", "", err
	}
	url := strings.TrimRight(baseURL, "/")
	if url == "" {
		url = "http://probeglass.local:8080"
	}
	if ev == EventReport && report == nil {
		return "", "", errors.New("there is no report to show")
	}
	msg := Message{Event: ev, Lang: code, URL: url, Time: now}
	if ev == EventReport {
		msg.Report = report
	} else {
		msg.URL += "/#/sensor/1"
		msg.Sensor = model.Sensor{Name: "NAS", Type: model.SensorHTTP, Target: "http://192.168.1.10",
			Group: "Homelab", Tags: []string{"storage"}}
		msg.Result = model.Result{Message: "connection refused"}
		msg.Incident = &model.Incident{StartedAt: now.Add(-12 * time.Minute)}
		if ev == EventUp || ev == EventTest {
			msg.Result = model.Result{Success: true, StatusCode: 200, LatencyMS: 42, Message: "HTTP 200 OK"}
		}
	}
	title, body = render(msg, cfg, now)
	return title, body, nil
}
