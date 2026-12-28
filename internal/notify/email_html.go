package notify

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"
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

// Report is the weekly report. Title and Body are the message as text, which is
// all most channels can carry; the rest is the same content in parts, for a
// channel that can lay it out.
type Report struct {
	Title string
	Body  string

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
	Subject  string
	Preview  string
	LogoID   string
	Look     mailLook
	Headline string
	Lead     string
	Lamps    []string
	LampText string
	Text     [][]string // paragraphs of lines, for a custom body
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
	v := mailView{
		Subject: subject, LogoID: mailLogoID, Look: lookNeutral,
		URL: msg.URL, Action: "Open sensor",
		Footer: "Sent by ProbeGlass because this address is a recipient of one of its alert channels.",
	}
	if msg.Report != nil {
		r := msg.Report
		v.Headline, v.Lead, v.LampText, v.Sections = r.Headline, r.Summary, r.LampText, r.Sections
		for _, t := range r.Lamps {
			v.Lamps = append(v.Lamps, t.lamp())
		}
		v.Action = "Open dashboard"
		v.Preview = v.Lead
		return v
	}

	name, reason := msg.Sensor.Name, firstNonEmpty(msg.Result.Message, "sensor failed")
	at := msg.Time.Format(mailTime)
	downFor, since := "", ""
	if msg.Incident != nil {
		downFor = humanDuration(msg.Time.Sub(msg.Incident.StartedAt))
		since = msg.Incident.StartedAt.Format(mailTime)
	}
	fact := func(label, value string) {
		if strings.TrimSpace(value) != "" {
			v.Facts = append(v.Facts, mailFact{label, value})
		}
	}
	about := func() {
		fact("Target", msg.Sensor.Target)
		fact("Type", string(msg.Sensor.Type))
		fact("Group", msg.Sensor.Group)
	}

	switch msg.Event {
	case EventTest:
		v.Headline = "This channel works."
		v.Lead = "Alerts from the sensors that use it arrive at this address."
		v.Action = "Open dashboard"
		fact("Sent", at)
		fact("Mail server", fmt.Sprintf("%s, port %d", e.host, e.port))
		fact("Encryption", map[string]string{"starttls": "STARTTLS", "tls": "TLS", "none": "none"}[e.security])
	case EventUp:
		v.Look = lookUp
		v.Headline = name + " is back up."
		if downFor != "" {
			v.Lead = "It was down for " + downFor + "."
		}
		about()
		if msg.Result.StatusCode > 0 {
			fact("Response", fmt.Sprint(msg.Result.StatusCode))
		}
		fact("Latency", fmt.Sprintf("%.0f ms", msg.Result.LatencyMS))
		fact("Down since", since)
		fact("Back up", at)
	case EventReport:
		// A report without its parts still has its text.
		v.Headline, v.Text = subject, paragraphs(msg.Body)
		v.Action = "Open dashboard"
	default:
		v.Look = lookDown
		v.Headline = name + " is down."
		v.Lead = reason
		if msg.Event == EventReminder || msg.Event == EventEscalation {
			v.Headline = name + " is still down."
		}
		if msg.Event == EventEscalation {
			v.Lead = "Nobody has acknowledged this outage yet."
			fact("Error", reason)
		}
		about()
		if msg.Event != EventDown {
			fact("Down for", downFor)
		}
		fact("Down since", firstNonEmpty(since, at))
	}

	// A template somebody wrote is what they want to read, so it replaces what this
	// file would have said and keeps the frame around it.
	if e.customTitle {
		v.Headline = subject
	}
	if e.customBody {
		v.Lead, v.Facts, v.Text = "", nil, paragraphs(msg.Body)
	}
	v.Preview = firstNonEmpty(v.Lead, strings.Join(strings.Fields(msg.Body), " "))
	return v
}

const mailTime = "Mon 2 Jan 2006, 15:04:05 MST"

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
