package notify

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"

	"github.com/j000k3r/probeglass/internal/lang"
)

// This file draws the HTML half of an e-mail. The plain-text half is the same
// title and body every other channel gets, and it always goes along: it is what
// a watch, a screen reader or a client with HTML switched off shows.
//
// Mail clients are not browsers. The layout is tables with inline styles because
// that is what Outlook and Gmail both draw, the logo is a PNG that travels in the
// message because neither shows SVG, and nothing is loaded from anywhere: an alert
// has to look right on a phone that cannot reach the homelab.

//go:embed mail/mail.html
var mailHTML string

//go:embed mail/logo.png
var mailLogo []byte

// mailLogoID is the Content-ID the template refers to the logo by.
const mailLogoID = "logo@probeglass"

var mailTemplate = template.Must(template.New("mail").Parse(mailHTML))

// Tone is what a value in a report says about its subject.
type Tone string

const (
	ToneNone Tone = ""
	ToneOK   Tone = "ok"
	ToneWarn Tone = "warn"
	ToneCrit Tone = "crit"
)

// Class is the CSS class that re-colours the tone in a dark mail client.
func (t Tone) Class() string {
	if t == ToneNone {
		return "text"
	}
	return string(t)
}

// Ink is the tone as text on white: the dashboard's light theme, darkened where
// it needs to be to stay readable at body size.
func (t Tone) Ink() string {
	switch t {
	case ToneOK:
		return "#0b7a4c"
	case ToneWarn:
		return "#9a5b00"
	case ToneCrit:
		return "#c81e32"
	default:
		return "#101a30"
	}
}

// lamp is the tone as a lamp in the rack, on the dark head of the mail.
func (t Tone) lamp() string {
	switch t {
	case ToneOK:
		return "#3ddc97"
	case ToneWarn:
		return "#ffb547"
	case ToneCrit:
		return "#ff5c6c"
	default:
		return "#4a566e"
	}
}

// Report is the weekly report in one language. Body is the report as text, which is
// all most channels can carry; the sections are the same content in parts, for a
// channel that can lay it out.
type Report struct {
	Body string

	// What a text of one's own can say about the week.
	Period   string
	Uptime   string
	Sensors  int
	Outages  int
	Downtime string

	Headline string
	Summary  string
	// Lamps is one lamp per sensor, in the order of the dashboard, and LampText
	// says in words what they show.
	Lamps    []Tone
	LampText string
	Sections []ReportSection
}

// ReportSection is one titled list of the report.
type ReportSection struct {
	Title string
	Rows  []ReportRow
}

// ReportRow is one line of a section.
type ReportRow struct {
	Name  string
	Value string
	Note  string
	Tone  Tone
}

type mailLook struct{ Hero, Lamp string }

type mailFact struct{ Label, Value string }

type mailView struct {
	Lang     string
	Subject  string
	Preview  string
	LogoID   string
	Look     mailLook
	Headline string
	Lead     string
	Lamps    []string
	LampText string
	Text     [][]string // paragraphs of lines, for a text of one's own
	After    [][]string // the same, below the sections of a report
	Facts    []mailFact
	Sections []ReportSection
	URL      string
	Action   string
	Footer   string
}

var (
	lookDown    = mailLook{Hero: "#2b1524", Lamp: ToneCrit.lamp()}
	lookUp      = mailLook{Hero: "#0d2a2a", Lamp: ToneOK.lamp()}
	lookNeutral = mailLook{Hero: "#0d1220", Lamp: "#8fb4ff"}
)

// html draws the message. An error means the mail goes out as plain text only.
func (e *emailNotifier) html(msg Message, subject string) ([]byte, error) {
	var buf bytes.Buffer
	if err := mailTemplate.Execute(&buf, e.view(msg, subject)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *emailNotifier) view(msg Message, subject string) mailView {
	tr := func(key string, args ...any) string { return lang.T(msg.Lang, "mail."+key, args...) }
	v := mailView{
		Lang: firstNonEmpty(msg.Lang, lang.Default), Subject: subject, LogoID: mailLogoID, Look: lookNeutral,
		URL: msg.URL, Action: tr("open.dashboard"), Footer: tr("footer"),
	}
	if msg.Event == EventReport {
		e.viewReport(&v, msg)
		return v
	}

	name, reason := msg.Sensor.Name, firstNonEmpty(msg.Result.Message, lang.T(msg.Lang, "fallback.failed"))
	at := lang.Time(msg.Lang, msg.Time)
	downFor, since := "", ""
	if msg.Incident != nil {
		downFor = humanDuration(msg.Time.Sub(msg.Incident.StartedAt))
		since = lang.Time(msg.Lang, msg.Incident.StartedAt)
	}
	fact := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			v.Facts = append(v.Facts, mailFact{tr("fact." + key), value})
		}
	}
	about := func() {
		fact("target", msg.Sensor.Target)
		fact("type", string(msg.Sensor.Type))
		fact("group", msg.Sensor.Group)
	}

	switch msg.Event {
	case EventTest:
		v.Headline, v.Lead = tr("test.headline"), tr("test.lead")
		fact("sent", at)
		fact("server", tr("fact.server.value", e.host, e.port))
		fact("encryption", map[string]string{"starttls": "STARTTLS", "tls": "TLS", "none": tr("fact.encryption.off")}[e.security])
	case EventUp:
		v.Look, v.Action = lookUp, tr("open.sensor")
		v.Headline = tr("up.headline", name)
		if downFor != "" {
			v.Lead = tr("up.lead", downFor)
		}
		about()
		if msg.Result.StatusCode > 0 {
			fact("response", fmt.Sprint(msg.Result.StatusCode))
		}
		fact("latency", fmt.Sprintf("%.0f ms", msg.Result.LatencyMS))
		fact("down_since", since)
		fact("back_up", at)
	default:
		v.Look, v.Action = lookDown, tr("open.sensor")
		v.Headline, v.Lead = tr("down.headline", name), reason
		if msg.Event != EventDown {
			v.Headline = tr("still.headline", name)
		}
		if msg.Event == EventEscalation {
			v.Lead = tr("escalation.lead")
			fact("error", reason)
		}
		about()
		if msg.Event != EventDown {
			fact("down_for", downFor)
		}
		fact("down_since", firstNonEmpty(since, at))
	}

	// A text somebody wrote is what they want to read, so it replaces what this file
	// would have said and keeps the frame around it.
	if customText(e.cfg, TemplateTitleKey, msg.Event) != "" {
		v.Headline = subject
	}
	if customText(e.cfg, TemplateBodyKey, msg.Event) != "" {
		v.Lead, v.Facts, v.Text = "", nil, paragraphs(msg.Body)
	}
	v.Preview = firstNonEmpty(v.Lead, strings.Join(strings.Fields(msg.Body), " "))
	return v
}

// viewReport lays the weekly report out. In a text of one's own the report itself is
// %REPORT%: what stands before it goes above the sections and the rest below them,
// and a text without it is a mail without them.
func (e *emailNotifier) viewReport(v *mailView, msg Message) {
	r := msg.Report
	if r == nil { // a report without its parts still has its text
		v.Headline, v.Text = v.Subject, paragraphs(msg.Body)
		return
	}
	v.Headline, v.Lead, v.LampText, v.Sections = r.Headline, r.Summary, r.LampText, r.Sections
	for _, t := range r.Lamps {
		v.Lamps = append(v.Lamps, t.lamp())
	}
	if customText(e.cfg, TemplateTitleKey, msg.Event) != "" {
		v.Headline = v.Subject
	}
	if customText(e.cfg, TemplateBodyKey, msg.Event) != "" {
		before, after, whole := strings.Cut(msg.Body, r.Body)
		v.Text, v.After = paragraphs(before), paragraphs(after)
		if !whole {
			v.Sections = nil
		}
	}
	v.Preview = v.Lead
}

// paragraphs splits text at blank lines, and each paragraph into its lines.
func paragraphs(text string) [][]string {
	var out [][]string
	var cur []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			if cur != nil {
				out, cur = append(out, cur), nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if cur != nil {
		out = append(out, cur)
	}
	return out
}
