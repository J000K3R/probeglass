package notify

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"strconv"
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

//go:embed mail/logo-light.png
var mailLogoLight []byte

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
	Style    mailStyle
	Logo     template.URL // cid:… in a mail, data:… in a preview
	Brand    string
	Headline string
	Lead     string
	Lamps    []string
	LampText string
	Text     template.HTML // a text of one's own
	After    template.HTML // the same, below the sections of a report
	Facts    []mailFact
	Sections []ReportSection
	URL      string
	Action   string
	Footer   template.HTML
}

// The measures that follow from the template's own.

func (v mailView) roomy() bool { return v.Style.Size >= 30 }

func (v mailView) pick(roomy, tight int) int {
	if v.roomy() {
		return roomy
	}
	return tight
}

func (v mailView) Font() template.CSS { return template.CSS(v.Style.Font) } //nolint:gosec // one of mailFonts
func (v mailView) SmallHeadline() int { return min(v.Style.Size, 28) }
func (v mailView) BarRadius() int     { return min(v.Style.Radius, v.Style.Bar) }
func (v mailView) HeadTop() int       { return v.pick(22, 14) }
func (v mailView) HeadGap() int       { return v.pick(28, 10) }
func (v mailView) LogoSize() int      { return v.pick(28, 18) }
func (v mailView) BrandSize() int     { return v.pick(16, 13) }
func (v mailView) LeadSize() int      { return v.pick(16, 14) }
func (v mailView) BodyBottom() int    { return v.pick(32, 18) }
func (v mailView) SectionGap() int    { return v.pick(30, 18) }
func (v mailView) ButtonGap() int     { return v.pick(24, 12) }
func (v mailView) ButtonRadius() int  { return min(v.Style.Radius, 9) }
func (v mailView) ButtonPad() template.CSS {
	if v.roomy() {
		return "12px 20px"
	}
	return "7px 13px"
}

// A head that is part of the sheet needs no gap twice, and turns dark with it.

func (v mailView) HeadBottom() int {
	if v.Style.HeadIsSheet {
		return 0
	}
	return 30
}

func (v mailView) BodyTop() int { return v.pick(26, 12) }

func (v mailView) HeadText() string {
	if v.Style.HeadIsSheet {
		return "text"
	}
	return ""
}

func (v mailView) HeadDim() string {
	if v.Style.HeadIsSheet {
		return "dim"
	}
	return ""
}

var (
	lookDown    = mailLook{Hero: "#2b1524", Lamp: ToneCrit.lamp()}
	lookUp      = mailLook{Hero: "#0d2a2a", Lamp: ToneOK.lamp()}
	lookNeutral = mailLook{Hero: "#0d1220", Lamp: "#8fb4ff"}
)

// mailImage is a picture that travels inside the message.
type mailImage struct {
	ID        string
	MediaType string
	Data      []byte
}

// images collects the pictures of one message while it is drawn. address decides
// what a picture's src says.
type images struct {
	load    func(id int64) (mediaType string, data []byte, err error)
	address func(img mailImage) string
	list    []mailImage
}

func (i *images) add(id, mediaType string, data []byte) string {
	img := mailImage{ID: id, MediaType: mediaType, Data: data}
	for _, have := range i.list {
		if have.ID == id {
			return i.address(have)
		}
	}
	i.list = append(i.list, img)
	return i.address(img)
}

// ref resolves the address written in a text or a setting: an uploaded picture, or
// one on the web, which the mail app loads by itself. "" is one that is not there.
func (i *images) ref(raw string) string {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	p := uploadPattern.FindStringSubmatch(raw)
	if p == nil || i.load == nil {
		return ""
	}
	id, err := strconv.ParseInt(p[1], 10, 64)
	if err != nil {
		return ""
	}
	mediaType, data, err := i.load(id)
	if err != nil {
		return ""
	}
	return i.add("image-"+p[1]+"@probeglass", mediaType, data)
}

// inMail and inPage are the two addresses a picture can have.
func inMail(img mailImage) string { return "cid:" + img.ID }

func inPage(img mailImage) string {
	return "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
}

// html draws the message. An error means the mail goes out as plain text only.
func (e *emailNotifier) html(msg Message, subject string, pics *images) ([]byte, error) {
	var buf bytes.Buffer
	if err := mailTemplate.Execute(&buf, e.view(msg, subject, pics)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *emailNotifier) view(msg Message, subject string, pics *images) mailView {
	tr := func(key string, args ...any) string { return lang.T(msg.Lang, "mail."+key, args...) }
	v := mailView{
		Lang: firstNonEmpty(msg.Lang, lang.Default), Subject: subject, Style: styleFor(e.cfg, msg.Event),
		URL: msg.URL, Brand: "ProbeGlass",
	}
	if msg.Event == EventTest || msg.Event == EventReport {
		v.Action = tr("open.dashboard")
	} else {
		v.Action = tr("open.sensor")
	}
	if msg.Event == EventReport {
		viewReport(&v, msg)
	} else {
		e.viewAlert(&v, msg, tr)
	}
	v.Preview = firstNonEmpty(v.Lead, strings.Join(strings.Fields(msg.Body), " "))

	// A text somebody wrote is what they want to read, so it replaces what this file
	// would have said and keeps the frame around it.
	if own := customText(e.cfg, HeadlineKey, msg.Event); own != "" {
		v.Headline = firstNonEmpty(msg.own(own), v.Headline)
	} else if customText(e.cfg, TemplateTitleKey, msg.Event) != "" {
		v.Headline = subject
	}
	custom := customText(e.cfg, TemplateBodyKey, msg.Event)
	if custom != "" {
		rich := msg.rich(custom)
		if rich == "" { // broken, so the built-in text went out instead
			rich = protectLines(msg.Body)
		}
		// In a report %REPORT% is the report itself: what stands before it goes above
		// the sections and the rest below them, and a text without it is a mail
		// without them.
		before, after, whole := strings.Cut(rich, reportMark)
		v.Text, v.After = markdown(before, v.Style, pics.ref), markdown(after, v.Style, pics.ref)
		if !whole {
			v.Sections = nil
		}
		v.Lead = ""
	}
	switch FieldValue(e.cfg, mailFactsKey) {
	case "always":
	case "never":
		v.Facts = nil
	default:
		if custom != "" {
			v.Facts = nil
		}
	}

	switch logo := FieldValue(e.cfg, mailLogoKey); logo {
	case "none":
	case "":
		// The logo is drawn for a dark head. One on the sheet may see both light and
		// dark, and has its needle in a blue that shows on either.
		data := mailLogo
		if v.Style.HeadIsSheet && luminance(v.Style.Hero) > 0.4 {
			data = mailLogoLight
		}
		v.Logo = template.URL(pics.add(mailLogoID, "image/png", data)) //nolint:gosec // our own
	default:
		v.Logo = template.URL(pics.ref(logo)) //nolint:gosec // validated as upload:n
	}
	if own := FieldValue(e.cfg, mailBrandKey); own != "" {
		v.Brand = own
	}
	if FieldValue(e.cfg, mailBrandHideKey) != "" {
		v.Brand = ""
	}
	if own := FieldValue(e.cfg, mailButtonKey); own != "" {
		v.Action = firstNonEmpty(msg.own(own), v.Action)
	}
	if FieldValue(e.cfg, mailButtonHideKey) != "" {
		v.Action = ""
	}
	if FieldValue(e.cfg, mailFooterHideKey) == "" {
		if own := FieldValue(e.cfg, mailFooterKey); own != "" {
			small := v.Style
			small.TextSize, small.Main.Text = 12, small.Main.Dim
			v.Footer = markdown(msg.rich(own), small, pics.ref)
		} else {
			v.Footer = template.HTML(template.HTMLEscapeString(tr("footer"))) //nolint:gosec // escaped
		}
	}
	return v
}

func (e *emailNotifier) viewAlert(v *mailView, msg Message, tr func(string, ...any) string) {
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
}

func viewReport(v *mailView, msg Message) {
	r := msg.Report
	if r == nil { // a report without its parts still has its text
		v.Headline, v.Text = v.Subject, markdown(protectLines(msg.Body), v.Style, func(string) string { return "" })
		return
	}
	v.Headline, v.Lead, v.LampText, v.Sections = r.Headline, r.Summary, r.LampText, r.Sections
	for _, t := range r.Lamps {
		v.Lamps = append(v.Lamps, t.lamp())
	}
}

// protectLines is protect for a text of several lines.
func protectLines(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = protect(lines[i])
	}
	return strings.Join(lines, "\n")
}
