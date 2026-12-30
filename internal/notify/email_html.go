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
	"github.com/j000k3r/probeglass/internal/model"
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
	Blocks   []mailBlock
	URL      string
	Action   string
	Footer   template.HTML

	facts    []mailFact
	sections []ReportSection
	edit     *editing
}

// mailBlock is one part of what stands on the sheet: words of one's own, the table of
// details or the report.
type mailBlock struct {
	Text     template.HTML
	Facts    []mailFact
	Sections []ReportSection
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
		URL: msg.URL, Brand: "ProbeGlass", edit: msg.edit,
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
	} else if title := customText(e.cfg, TemplateTitleKey, msg.Event); title != "" {
		if v.Headline = subject; msg.edit != nil {
			v.Headline = msg.own(title)
		}
	}
	if custom := customText(e.cfg, TemplateBodyKey, msg.Event); custom != "" {
		rich := msg.rich(custom)
		if rich == "" { // broken, so the built-in text went out instead
			rich = protectLines(msg.Body)
		}
		v.Lead = ""
		e.ownBlocks(&v, rich, formatter{style: v.Style, image: pics.ref, edit: msg.edit})
	} else {
		space := mailBlock{Text: "<p><br></p>"} // somewhere to write
		if msg.edit != nil {
			v.Blocks = append(v.Blocks, space)
		}
		if len(v.facts) > 0 && FieldValue(e.cfg, mailFactsKey) != "never" {
			v.Blocks = append(v.Blocks, mailBlock{Facts: v.facts})
		}
		if len(v.sections) > 0 {
			v.Blocks = append(v.Blocks, mailBlock{Sections: v.sections})
		}
		if msg.edit != nil && len(v.Blocks) > 1 {
			v.Blocks = append(v.Blocks, space)
		}
	}
	if own := customText(e.cfg, LeadKey, msg.Event); own != "" {
		v.Lead = msg.own(own)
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
			v.Footer = formatter{style: small, image: pics.ref, edit: msg.edit}.html(msg.rich(own))
		} else {
			v.Footer = template.HTML(template.HTMLEscapeString(tr("footer"))) //nolint:gosec // escaped
		}
	}
	return v
}

// ownBlocks lays out a text of one's own. %REPORT% and %FACTS% in it are the report and
// the table themselves, so what was written stands above and below them.
func (e *emailNotifier) ownBlocks(v *mailView, rich string, f formatter) {
	marks, hasFacts := reportMark+factsMark, false
	for rest := rich; ; {
		i := strings.IndexAny(rest, marks)
		text := rest
		if i >= 0 {
			text = rest[:i]
		}
		if words := f.html(text); words != "" {
			v.Blocks = append(v.Blocks, mailBlock{Text: words})
		} else if f.edit != nil { // somewhere to write
			v.Blocks = append(v.Blocks, mailBlock{Text: "<p><br></p>"})
		}
		if i < 0 {
			break
		}
		if rest[i:i+1] == reportMark {
			v.Blocks = append(v.Blocks, mailBlock{Sections: v.sections})
		} else {
			v.Blocks, hasFacts = append(v.Blocks, mailBlock{Facts: v.facts}), true
		}
		rest = rest[i+1:]
	}
	if !hasFacts && len(v.facts) > 0 && FieldValue(e.cfg, mailFactsKey) == "always" {
		v.Blocks = append(v.Blocks, mailBlock{Facts: v.facts})
	}
}

// facts is the table of details, as label and value.
func (msg Message) facts() []mailFact {
	var out []mailFact
	fact := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			out = append(out, mailFact{lang.T(msg.Lang, "mail.fact."+key), value})
		}
	}
	at, downFor, since := lang.Time(msg.Lang, msg.Time), "", ""
	if msg.Incident != nil {
		downFor = humanDuration(msg.Time.Sub(msg.Incident.StartedAt))
		since = lang.Time(msg.Lang, msg.Incident.StartedAt)
	}
	if msg.Event == EventReport {
		return nil
	}
	if msg.Event == EventTest {
		fact("sent", at)
		return out
	}
	if msg.Event == EventEscalation {
		fact("error", firstNonEmpty(msg.Result.Message, lang.T(msg.Lang, "fallback.failed")))
	}
	fact("target", model.RedactTarget(msg.Sensor.Target))
	fact("type", string(msg.Sensor.Type))
	fact("group", msg.Sensor.Group)
	switch msg.Event { //nolint:exhaustive // the others returned above or are outages
	case EventUp:
		if msg.Result.StatusCode > 0 {
			fact("response", fmt.Sprint(msg.Result.StatusCode))
		}
		fact("latency", fmt.Sprintf("%.0f ms", msg.Result.LatencyMS))
		fact("down_since", since)
		fact("back_up", at)
	default:
		if msg.Event != EventDown {
			fact("down_for", downFor)
		}
		fact("down_since", firstNonEmpty(since, at))
	}
	return out
}

// factsText is the same table for a message that has no tables.
func factsText(facts []mailFact) string {
	lines := make([]string, len(facts))
	for i, f := range facts {
		lines[i] = f.Label + ": " + f.Value
	}
	return strings.Join(lines, "\n")
}

func (e *emailNotifier) viewAlert(v *mailView, msg Message, tr func(string, ...any) string) {
	name := msg.value("NAME", msg.Sensor.Name)
	v.facts = msg.facts()
	switch msg.Event {
	case EventTest:
		v.Headline, v.Lead = tr("test.headline"), tr("test.lead")
		v.facts = append(v.facts, mailFact{tr("fact.server"), tr("fact.server.value", e.host, e.port)},
			mailFact{tr("fact.encryption"), map[string]string{"starttls": "STARTTLS", "tls": "TLS", "none": tr("fact.encryption.off")}[e.security]})
	case EventUp:
		v.Headline = tr("up.headline", name)
		if msg.Incident != nil {
			v.Lead = tr("up.lead", msg.value("DOWN_FOR", humanDuration(msg.Time.Sub(msg.Incident.StartedAt))))
		}
	case EventEscalation:
		v.Headline, v.Lead = tr("still.headline", name), tr("escalation.lead")
	default:
		v.Headline = tr("down.headline", name)
		if msg.Event != EventDown {
			v.Headline = tr("still.headline", name)
		}
		v.Lead = msg.value("MESSAGE", firstNonEmpty(msg.Result.Message, lang.T(msg.Lang, "fallback.failed")))
	}
}

func viewReport(v *mailView, msg Message) {
	r := msg.Report
	if r == nil { // a report without its parts still has its text
		v.Headline = v.Subject
		v.Blocks = []mailBlock{{Text: markdown(protectLines(msg.Body), v.Style, func(string) string { return "" })}}
		return
	}
	v.Headline, v.Lead = msg.value("HEADLINE", r.Headline), msg.value("SUMMARY", r.Summary)
	v.LampText, v.sections = r.LampText, r.Sections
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
