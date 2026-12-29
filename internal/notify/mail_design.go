package notify

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// This file is what a mail looks like: the templates to choose from, and the parts
// of one a channel may replace. Every choice is a key in the channel's
// configuration beginning with "mail_", and an empty one means the template's own.

const (
	mailTemplateKey     = "mail_template"
	mailFontKey         = "mail_font"
	mailSchemeKey       = "mail_scheme" // auto, light or dark
	mailLogoKey         = "mail_logo"   // none, or upload:7
	mailBrandKey        = "mail_brand"  // the name beside the logo
	mailBrandHideKey    = "mail_brand_hide"
	mailButtonKey       = "mail_button"
	mailButtonHideKey   = "mail_button_hide"
	mailFactsKey        = "mail_facts" // always or never; empty shows them beside a built-in text
	mailFooterKey       = "mail_footer"
	mailFooterHideKey   = "mail_footer_hide"
	mailColourDownKey   = "mail_colour_down"
	mailColourUpKey     = "mail_colour_up"
	mailColourInfoKey   = "mail_colour_info"
	mailColourButtonKey = "mail_colour_button"

	// HeadlineKey is the large line of a mail. Empty repeats the title when that is
	// the channel's own, and is the built-in sentence otherwise.
	HeadlineKey = "headline_template"
	// LeadKey is the smaller line below it. Empty says what is wrong, or nothing at all
	// above a text of one's own, which is where that says it.
	LeadKey = "lead_template"
)

// palette is the colours of the part of a mail below its head.
type palette struct {
	Page, Sheet, Text, Dim, Rule, OK, Warn, Crit, Button string
}

var (
	paletteLight = palette{Page: "#e9eef6", Sheet: "#ffffff", Text: "#101a30", Dim: "#4d5b73", Rule: "#dfe5ee",
		OK: "#0b7a4c", Warn: "#9a5b00", Crit: "#c81e32", Button: "#2f5fe0"}
	paletteDark = palette{Page: "#070b15", Sheet: "#141c2d", Text: "#eaf0f8", Dim: "#9eabc0", Rule: "#2a3550",
		OK: "#3ddc97", Warn: "#ffb547", Crit: "#ff7a87", Button: "#8fb4ff"}
	paletteConsole = palette{Page: "#050807", Sheet: "#0c1210", Text: "#d3f3df", Dim: "#7fa892", Rule: "#20332a",
		OK: "#3ddc97", Warn: "#ffb547", Crit: "#ff7a87", Button: "#3ddc97"}
)

// headStyle is how a template treats the top of the mail.
type headStyle int

const (
	headTinted headStyle = iota // a dark head tinted with the state's colour
	headSheet                   // the head is part of the sheet
	headSolid                   // the head is the state's colour itself
)

// mailTheme is one template.
type mailTheme struct {
	ID    string
	Light palette
	// Dark is what a mail app in dark mode shows. A template that is dark by
	// nature has the same palette twice.
	Dark   palette
	Head   headStyle
	Font   string // key of mailFonts
	Centre bool
	Size   int // of the headline
	Pad    int // at the sides
	Row    int // above and below a line of facts
	Radius int
	Bar    int // height of the lamp above the head; 0 has none
}

// mailThemes lists the templates in the order the gallery shows them. The first is
// the default.
var mailThemes = []mailTheme{
	{ID: "signal", Light: paletteLight, Dark: paletteDark, Head: headTinted, Font: "sans", Size: 34, Pad: 32, Row: 11, Radius: 14, Bar: 6},
	{ID: "paper", Light: paletteLight, Dark: paletteDark, Head: headSheet, Font: "sans", Size: 30, Pad: 36, Row: 11, Radius: 6, Bar: 4},
	{ID: "poster", Light: paletteLight, Dark: paletteDark, Head: headSolid, Font: "sans", Centre: true, Size: 40, Pad: 32, Row: 11, Radius: 22},
	{ID: "compact", Light: paletteLight, Dark: paletteDark, Head: headSheet, Font: "sans", Size: 20, Pad: 20, Row: 5, Radius: 8, Bar: 3},
	{ID: "night", Light: paletteDark, Dark: paletteDark, Head: headTinted, Font: "sans", Size: 34, Pad: 32, Row: 11, Radius: 14, Bar: 6},
	{ID: "console", Light: paletteConsole, Dark: paletteConsole, Head: headSheet, Font: "mono", Size: 24, Pad: 26, Row: 6, Bar: 2},
}

// mailFonts are stacks of what mail apps have; a mail cannot bring a font along.
var mailFonts = map[string]string{
	"sans":    `'Bricolage Grotesque','Segoe UI',-apple-system,Roboto,Helvetica,Arial,sans-serif`,
	"serif":   `Georgia,'Times New Roman',serif`,
	"rounded": `ui-rounded,'SF Pro Rounded','Trebuchet MS',Verdana,sans-serif`,
	"mono":    `ui-monospace,Menlo,Consolas,'Courier New',monospace`,
}

// MailFonts lists the fonts to choose from.
var MailFonts = []string{"sans", "serif", "rounded", "mono"}

// MailTemplates lists the templates to choose from, the default first.
func MailTemplates() []string {
	ids := make([]string, len(mailThemes))
	for i, t := range mailThemes {
		ids[i] = t.ID
	}
	return ids
}

var (
	mailColourPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	uploadPattern     = regexp.MustCompile(`^upload:([1-9][0-9]{0,17})$`)
)

// validateMailDesign refuses a choice nothing could be drawn from.
func validateMailDesign(cfg map[string]string) error {
	oneOf := func(key string, allowed ...string) error {
		if v := FieldValue(cfg, key); v != "" && !slices.Contains(allowed, v) {
			return fmt.Errorf("%s must be one of %s", key, strings.Join(allowed, ", "))
		}
		return nil
	}
	for _, err := range []error{
		oneOf(mailTemplateKey, MailTemplates()...),
		oneOf(mailFontKey, MailFonts...),
		oneOf(mailSchemeKey, "auto", "light", "dark"),
		oneOf(mailFactsKey, "always", "never"),
		oneOf(mailBrandHideKey, "true"), oneOf(mailButtonHideKey, "true"), oneOf(mailFooterHideKey, "true"),
	} {
		if err != nil {
			return err
		}
	}
	for _, key := range []string{mailColourDownKey, mailColourUpKey, mailColourInfoKey, mailColourButtonKey} {
		if v := FieldValue(cfg, key); v != "" && !mailColourPattern.MatchString(v) {
			return fmt.Errorf("%s must be a colour such as #2f5fe0", key)
		}
	}
	if v := FieldValue(cfg, mailLogoKey); v != "" && v != "none" && !uploadPattern.MatchString(v) {
		return fmt.Errorf("%s must be none or an uploaded image such as upload:7", mailLogoKey)
	}
	return nil
}

// mailStyle is a template with a channel's choices applied, for one message: what
// the HTML is drawn from.
type mailStyle struct {
	mailTheme
	Font              string
	Main              palette // the colours in the message itself
	Night             palette // the ones a dark mail app switches to
	Auto              bool    // whether it may switch
	Scheme            string
	Lamp              string
	Hero, Head, Lead  string // the head's background, headline and second line
	HeadIsSheet       bool
	ButtonInk         string
	NightInk          string
	Outer, Foot, Gap  int
	TextSize, FactPad int
}

// styleFor puts the template, the channel's choices and the message's state together.
func styleFor(cfg map[string]string, ev Event) mailStyle {
	theme := mailThemes[0]
	for _, t := range mailThemes {
		if t.ID == FieldValue(cfg, mailTemplateKey) {
			theme = t
		}
	}
	s := mailStyle{mailTheme: theme, Main: theme.Light, Night: theme.Dark, Auto: theme.Light != theme.Dark,
		Outer: 24, Gap: 26, TextSize: 15}
	if theme.ID == "compact" {
		s.Outer, s.Gap, s.TextSize = 10, 12, 14
	}
	if s.Auto {
		switch FieldValue(cfg, mailSchemeKey) {
		case "light":
			s.Auto = false
		case "dark":
			s.Auto, s.Main = false, theme.Dark
		}
	}
	s.Scheme = "light"
	if s.Auto {
		s.Scheme = "light dark"
	} else if luminance(s.Main.Sheet) < 0.2 {
		s.Scheme = "dark"
	}
	s.Font = mailFonts[theme.Font]
	if f := mailFonts[FieldValue(cfg, mailFontKey)]; f != "" {
		s.Font = f
	}

	key, look := mailColourDownKey, lookDown
	switch ev { //nolint:exhaustive // every other event is an outage
	case EventUp:
		key, look = mailColourUpKey, lookUp
	case EventTest, EventReport:
		key, look = mailColourInfoKey, lookNeutral
	}
	s.Lamp, s.Hero = look.Lamp, look.Hero
	own := FieldValue(cfg, key)
	if own != "" {
		s.Lamp, s.Hero = own, mix(own, "#0d1220", 0.16)
	}
	s.Head, s.Lead = "#ffffff", "#c6d0e0"
	switch theme.Head {
	case headTinted:
	case headSheet:
		s.HeadIsSheet, s.Hero, s.Head, s.Lead = true, s.Main.Sheet, s.Main.Text, s.Main.Dim
	case headSolid:
		if own == "" {
			// The lamps are made to glow on a dark head. As a whole surface under
			// white text they are too bright, and the light theme's inks are not.
			s.Hero = map[string]string{mailColourDownKey: "#c81e32", mailColourUpKey: "#0b7a4c", mailColourInfoKey: "#2f5fe0"}[key]
		} else {
			s.Hero = own
		}
		s.Head = inkOn(s.Hero)
		s.Lead = mix(s.Head, s.Hero, 0.86)
	}

	if own := FieldValue(cfg, mailColourButtonKey); own != "" {
		s.Main.Button, s.Night.Button = own, own
	}
	s.ButtonInk, s.NightInk = inkOn(s.Main.Button), inkOn(s.Night.Button)
	return s
}

// ink is the colour a tone is written in on the sheet.
func (s mailStyle) Ink(t Tone) string {
	switch t {
	case ToneOK:
		return s.Main.OK
	case ToneWarn:
		return s.Main.Warn
	case ToneCrit:
		return s.Main.Crit
	default:
		return s.Main.Text
	}
}

func channels(hex string) (out [3]float64) {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		return out
	}
	return [3]float64{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}

// mix is share of a over b.
func mix(a, b string, share float64) string {
	x, y := channels(a), channels(b)
	var c [3]int
	for i := range c {
		c[i] = int(x[i]*share + y[i]*(1-share) + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
}

// luminance is WCAG's relative luminance.
func luminance(hex string) float64 {
	c := channels(hex)
	for i, v := range c {
		if v /= 255; v <= 0.04045 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

// inkOn is white or near-black, whichever reads better on a colour.
func inkOn(hex string) string {
	l := luminance(hex)
	if 1.05/(l+0.05) >= (l+0.05)/(luminance("#0b1430")+0.05) {
		return "#ffffff"
	}
	return "#0b1430"
}
