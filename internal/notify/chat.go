package notify

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/j000k3r/probeglass/internal/lang"
)

// This file is about the text of a message that is not a mail. It is written in the
// part of the mail's Markdown that a chat can show (**bold**, *italic*, [links](…) and
// [words]{underline strike code}), read once into lines of spans, and written out by
// each service in its own notation. A service that shows no formatting gets the words.

// TextFormatKey says how a channel's own texts are to be read. RichText is what the
// message editor writes. Without it a text goes out exactly as it was typed, with
// whatever the service itself makes of it: that is how texts were stored before.
const (
	TextFormatKey = "text_format"
	RichText      = "rich"
)

// formatting lists what each service can show, by the names the editor's buttons have.
var formatting = map[string][]string{
	"telegram": {"bold", "italic", "underline", "strike", "code", "link"},
	"discord":  {"bold", "italic", "underline", "strike", "code", "link"},
	"matrix":   {"bold", "italic", "underline", "strike", "code", "link"},
	"slack":    {"bold", "italic", "strike", "code", "link"},
}

// span is a run of words that look the same.
type span struct {
	Text                                  string
	Bold, Italic, Underline, Strike, Code bool
	Link                                  string
}

// chatText is a formatted text, line by line.
type chatText [][]span

var (
	chatSlot = regexp.MustCompile("\x02([0-9]+)\x03")
	// chatMarks are tried in this order where two of them begin at the same place.
	chatMarks = []struct {
		pattern *regexp.Regexp
		set     func(*span)
	}{
		{mdBoth, func(s *span) { s.Bold, s.Italic = true, true }},
		{mdBold, func(s *span) { s.Bold = true }},
		{mdItalic, func(s *span) { s.Italic = true }},
	}
)

// chatStyle applies what stands in braces after words, or reports that it is
// something else. Colours and sizes, which only a mail has, are passed over.
func chatStyle(s *span, options string) bool {
	words := strings.Fields(options)
	for _, word := range words {
		switch word {
		case "bold":
			s.Bold = true
		case "italic":
			s.Italic = true
		case "underline":
			s.Underline = true
		case "strike":
			s.Strike = true
		case "code":
			s.Code = true
		default:
			if _, ok := spanStyle(word); !ok {
				return false
			}
		}
	}
	return len(words) > 0
}

// parseChat reads a text in which values are protected. An address of a link may be a
// token of the editor.
func parseChat(text string, edit *editing) chatText {
	text = strings.NewReplacer("\x02", "", "\x03", "", "\r\n", "\n").Replace(text)
	var out chatText
	for _, line := range strings.Split(unescape(text), "\n") {
		var links [][2]string // label and address
		keep := func(label, url string) string {
			links = append(links, [2]string{label, url})
			return fmt.Sprintf("\x02%d\x03", len(links)-1)
		}
		line = mdLink.ReplaceAllStringFunc(line, func(m string) string {
			p := mdLink.FindStringSubmatch(m)
			url := unprotect(p[2])
			if !safeLink(url) && (edit == nil || edit.values(url) == url) {
				return m
			}
			return keep(p[1], url)
		})
		line = mdBare.ReplaceAllStringFunc(line, func(m string) string {
			// What looks like formatting in an address is a part of it.
			return keep(protect(unprotect(m)), unprotect(m))
		})
		var spans []span
		var read func(text string, look span)
		read = func(text string, look span) {
			for text != "" {
				at, end, inner := len(text), len(text), ""
				next := look
				if m := mdSpan.FindStringSubmatchIndex(text); m != nil {
					if s := look; chatStyle(&s, text[m[4]:m[5]]) {
						at, end, inner, next = m[0], m[1], text[m[2]:m[3]], s
					}
				}
				for _, mark := range chatMarks {
					if m := mark.pattern.FindStringSubmatchIndex(text); m != nil && m[0] < at {
						at, end, inner, next = m[0], m[1], text[m[2]:m[3]], look
						mark.set(&next)
					}
				}
				if m := chatSlot.FindStringSubmatchIndex(text); m != nil && m[0] < at {
					n, err := strconv.Atoi(text[m[2]:m[3]])
					at, end, inner, next = m[0], m[1], "", look
					if err == nil && n < len(links) {
						inner = links[n][0]
						// An address in fixed width is there to be read, or copied.
						if !look.Code || unprotect(inner) != links[n][1] {
							next.Link = links[n][1]
						}
					}
				}
				if at > 0 {
					plain := look
					plain.Text = unprotect(text[:at])
					spans = append(spans, plain)
				}
				if inner != "" {
					read(inner, next)
				}
				text = text[end:]
			}
		}
		read(line, span{})
		out = append(out, spans)
	}
	return out
}

// expand puts the lines of a whole block, such as the weekly report, in the place of
// its mark. They look like the words around the mark did.
func (c chatText) expand(mark, block string) chatText {
	var out chatText
	for _, line := range c {
		out = append(out, nil)
		add := func(s span) { out[len(out)-1] = append(out[len(out)-1], s) }
		for _, s := range line {
			for i, part := range strings.Split(s.Text, mark) {
				if i > 0 {
					for j, blockLine := range strings.Split(block, "\n") {
						if j > 0 {
							out = append(out, nil)
						}
						for _, b := range parseChat(protect(blockLine), nil)[0] {
							look := s
							look.Text, look.Link = b.Text, firstNonEmpty(b.Link, s.Link)
							add(look)
						}
					}
				}
				if part != "" {
					s.Text = part
					add(s)
				}
			}
		}
	}
	return out
}

// only takes away what a service cannot show. A link becomes its words and its address.
func (c chatText) only(channelType string) chatText {
	can := map[string]bool{}
	for _, name := range formatting[channelType] {
		can[name] = true
	}
	out := make(chatText, len(c))
	for i, line := range c {
		for _, s := range line {
			s.Bold, s.Italic, s.Underline = s.Bold && can["bold"], s.Italic && can["italic"], s.Underline && can["underline"]
			s.Strike, s.Code = s.Strike && can["strike"], s.Code && can["code"]
			if s.Link != "" && !can["link"] {
				if s.Text != s.Link {
					s.Text += " (" + s.Link + ")"
				}
				s.Link = ""
			}
			out[i] = append(out[i], s)
		}
	}
	return out
}

// plain is the words alone, which is also what a notification on a phone shows.
func (c chatText) plain() string {
	lines := make([]string, len(c))
	for i, line := range c.only("") {
		for _, s := range line {
			lines[i] += s.Text
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// limit cuts the text after n characters, between formatting rather than inside it.
func (c chatText) limit(n int) chatText {
	var out chatText
	for _, line := range c {
		if n <= 0 {
			break
		}
		var kept []span
		for _, s := range line {
			size := len([]rune(s.Text))
			if size >= n {
				s.Text = truncateRunes(s.Text, n)
				kept = append(kept, s)
				n = 0
				break
			}
			kept = append(kept, s)
			n -= size
		}
		out = append(out, kept)
		n--
	}
	return out
}

// write joins the lines, each span written by one and the lines separated by br.
func (c chatText) write(br string, one func(s span, first bool) string) string {
	lines := make([]string, len(c))
	for i, line := range c {
		var b strings.Builder
		for _, s := range line {
			b.WriteString(one(s, b.Len() == 0))
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, br)
}

// chatHTML writes the tags Telegram and Matrix share.
func chatHTML(s span, _ bool) string {
	out := htmlEscape(s.Text)
	wrap := func(on bool, tag string) {
		if on {
			out = "<" + tag + ">" + out + "</" + tag + ">"
		}
	}
	if s.Code && s.Link == "" { // Telegram allows nothing else around it
		return "<code>" + out + "</code>"
	}
	wrap(s.Strike, "s")
	wrap(s.Underline, "u")
	wrap(s.Italic, "i")
	wrap(s.Bold, "b")
	if s.Link != "" && s.Link != s.Text {
		out = `<a href="` + html.EscapeString(s.Link) + `">` + out + "</a>"
	}
	return out
}

// zeroWidth separates signs that would otherwise be read together.
const zeroWidth = "\u200b"

// signs puts formatting signs around words. They have to touch the words, so spaces
// at either end stay outside.
func signs(text string, pairs ...string) string {
	core := strings.TrimSpace(text)
	if core == "" {
		return text
	}
	lead, tail, _ := strings.Cut(text, core)
	for _, sign := range pairs {
		if sign != "" {
			core = sign + core + sign
		}
	}
	return lead + core + tail
}

func when(on bool, sign string) string {
	if on {
		return sign
	}
	return ""
}

func (s span) styled() bool { return s.Bold || s.Italic || s.Underline || s.Strike || s.Code }

var (
	discordEscape = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "[", `\[`, "]", `\]`)
	discordStart  = regexp.MustCompile(`^(\s*)([#>-])`)
)

// discordMarkdown writes what Discord reads.
func discordMarkdown(s span, first bool) string {
	if s.Link != "" && s.Link == s.Text {
		return s.Text
	}
	var out string
	if s.Code {
		out = signs(strings.ReplaceAll(s.Text, "`", "'"), "`")
	} else {
		out = discordEscape.Replace(s.Text)
		if first {
			out = discordStart.ReplaceAllString(out, `$1\$2`)
		}
	}
	out = signs(out, when(s.Strike, "~~"), when(s.Italic, "*"), when(s.Bold, "**"), when(s.Underline, "__"))
	if s.Link != "" {
		out = "[" + out + "](" + strings.NewReplacer("(", "%28", ")", "%29").Replace(s.Link) + ")"
	}
	if s.styled() && !first {
		out = zeroWidth + out
	}
	return out
}

var slackSigns = regexp.MustCompile("(^|[^\\pL\\pN])([*_~`])")

// slackEscape keeps a text from being read as formatting or as a mention. Slack has no
// escape for its signs, so a character without a width stands behind them.
func slackEscape(text string) string {
	return slackSigns.ReplaceAllString(htmlEscape(text), "$1$2"+zeroWidth)
}

// slackMarkdown writes what Slack reads, which is not quite Markdown.
func slackMarkdown(s span, first bool) string {
	out := slackEscape(s.Text)
	if s.Code {
		out = signs(htmlEscape(strings.ReplaceAll(s.Text, "`", "'")), "`")
	}
	if s.Link != "" {
		url := strings.NewReplacer("|", "%7C", ">", "%3E", "<", "%3C", "&", "&amp;").Replace(s.Link)
		if s.Link == s.Text {
			return "<" + url + ">"
		}
		out = "<" + url + "|" + strings.ReplaceAll(out, "|", "¦") + ">"
	}
	out = signs(out, when(s.Strike, "~"), when(s.Italic, "_"), when(s.Bold, "*"))
	if s.styled() {
		// Signs count only at the edge of a word.
		out += zeroWidth
		if !first {
			out = zeroWidth + out
		}
	}
	return out
}

// compose fills in what the message says for a channel. chat stays empty for a text
// that is to go out as it was typed.
func (msg *Message) compose(channelType string, cfg map[string]string) {
	msg.Title, msg.Body = render(*msg, cfg, msg.Time)
	if channelType == "email" {
		return // which reads its own texts
	}
	own := customText(cfg, TemplateBodyKey, msg.Event)
	if own != "" && FieldValue(cfg, TextFormatKey) != RichText {
		return
	}
	for _, text := range []string{own, lang.T(msg.Lang, "msg."+string(msg.Event)+".body")} {
		if text == "" {
			continue
		}
		chat := parseChat(msg.rich(text), nil).expand(factsMark, factsText(msg.facts()))
		if msg.Report != nil {
			chat = chat.expand(reportMark, msg.Report.Body)
		}
		if plain := chat.plain(); plain != "" {
			msg.chat, msg.Body = chat.only(channelType), plain
			return
		}
	}
}

// lines is the message's text for a service that is written to in HTML.
func (msg Message) lines() chatText {
	if msg.chat != nil {
		return msg.chat
	}
	var out chatText
	for _, line := range strings.Split(msg.Body, "\n") {
		out = append(out, []span{{Text: line}})
	}
	return out
}

// linkLabel is what a button or a link to the dashboard says.
func (msg Message) linkLabel() string {
	if msg.Event == EventTest || msg.Event == EventReport {
		return lang.T(msg.Lang, "mail.open.dashboard")
	}
	return lang.T(msg.Lang, "mail.open.sensor")
}

// ---------------------------------------------------------------------------
// the editor
// ---------------------------------------------------------------------------

// Frame is what a service shows around the words of a message. The dashboard draws the
// example with it, so that it says what will really be there.
type Frame struct {
	Colour  string          `json:"colour,omitempty"`
	Footer  string          `json:"footer,omitempty"`
	Icons   string          `json:"icons,omitempty"` // in front of the title
	Link    string          `json:"link,omitempty"`  // the words of a link at the end
	Payload json.RawMessage `json:"payload,omitempty"`
}

func (msg Message) frame(channelType string) (Frame, error) {
	var f Frame
	switch channelType {
	case "discord":
		f.Colour, f.Footer = fmt.Sprintf("#%06x", colourFor(msg.Event)), msg.footer()
	case "ntfy":
		f.Icons = map[string]string{"rotating_light": "🚨", "white_check_mark": "✅", "warning": "⚠️", "bell": "🔔"}[tagsFor(msg.Event)]
	case "slack":
		if msg.URL != "" {
			f.Link = msg.linkLabel()
		}
	case "webhook":
		payload, err := json.Marshal(payloadOf(msg))
		if err != nil {
			return f, err
		}
		f.Payload = payload
	}
	return f, nil
}

// html draws the text for the dashboard, a line in each <div>. With edit its variables
// are blocks.
func (c chatText) html(edit *editing) string {
	var out strings.Builder
	for _, line := range c {
		content := chatText{line}.write("", func(s span, _ bool) string {
			text := html.EscapeString(s.Text)
			for _, w := range []struct {
				on  bool
				tag string
			}{{s.Code, "code"}, {s.Strike, "s"}, {s.Underline, "u"}, {s.Italic, "i"}, {s.Bold, "b"}} {
				if w.on {
					text = "<" + w.tag + ">" + text + "</" + w.tag + ">"
				}
			}
			if s.Link == "" {
				return text
			}
			url, source := s.Link, ""
			if edit != nil {
				url, source = edit.values(url), ` data-href="`+html.EscapeString(edit.source(url))+`"`
			}
			return `<a href="` + html.EscapeString(url) + `"` + source + ` rel="noopener noreferrer">` + text + "</a>"
		})
		if edit != nil {
			content = string(edit.blocks(content))
		}
		out.WriteString("<div>" + firstNonEmpty(content, "<br>") + "</div>")
	}
	return out.String()
}

// previewChat draws a message for the dashboard, and for its editor when ex.Edit is set.
func previewChat(ex Example, msg Message, out *Previewed) error {
	cfg := ex.Config
	if FieldValue(cfg, TextFormatKey) != RichText {
		cfg = enrich(ex.Type, cfg)
		if ex.Edit {
			out.Config = map[string]string{TextFormatKey: RichText}
			for _, key := range textKeys() {
				if cfg[key] != "" {
					out.Config[key] = cfg[key]
				}
			}
		}
	}
	msg.compose(ex.Type, cfg)
	out.Title, out.Body = msg.Title, msg.Body
	frame, err := msg.frame(ex.Type)
	if err != nil {
		return err
	}
	out.Frame = &frame
	if !ex.Edit {
		out.HTML = msg.chat.html(nil)
		return nil
	}
	out.Values = msg.data(ex.Now).Vars
	edit := &editing{vars: out.Values}
	text := func(key, part string) string {
		return edit.tokenise(firstNonEmpty(customText(cfg, key, ex.Event), lang.T(ex.Lang, "msg."+string(ex.Event)+"."+part)))
	}
	title := html.EscapeString(text(TemplateTitleKey, "title"))
	out.Subject = string(edit.blocks(title))
	out.HTML = parseChat(text(TemplateBodyKey, "body"), edit).only(ex.Type).html(edit)
	return nil
}

// enrich turns texts that were written in a service's own notation into the one the
// editor keeps, so that opening an old channel in it shows what its messages look like.
func enrich(channelType string, cfg map[string]string) map[string]string {
	out := make(map[string]string, len(cfg)+1)
	for key, value := range cfg {
		out[key] = value
	}
	out[TextFormatKey] = RichText
	for _, key := range textKeys() {
		if strings.HasPrefix(key, TemplateBodyKey) && strings.TrimSpace(cfg[key]) != "" {
			out[key] = enrichText(channelType, cfg[key])
		}
	}
	return out
}

type nativeRule struct {
	pattern *regexp.Regexp
	with    string // \x11 and \x12 stand for brackets, \x13 for a star
}

var (
	nativeCode = nativeRule{regexp.MustCompile("`([^`\n]+)`"), "\x11$1\x12{code}"}
	nativeText = map[string][]nativeRule{
		"discord": {
			nativeCode,
			{mdLink, "\x11$1\x12($2)"},
			{regexp.MustCompile(`\b__([^_\n]+)__\b`), "\x11$1\x12{underline}"},
			{regexp.MustCompile(`~~([^~\n]+)~~`), "\x11$1\x12{strike}"},
			{mdBold, "\x13\x13$1\x13\x13"},
			{mdItalic, "\x13$1\x13"},
			{regexp.MustCompile(`\b_([^_\n]+)_\b`), "\x13$1\x13"},
		},
		"slack": {
			nativeCode,
			{regexp.MustCompile(`<(https?://[^|>\s]+)\|([^>\n]+)>`), "\x11$2\x12($1)"},
			{regexp.MustCompile(`\B~([^~\s][^~\n]*)~\B`), "\x11$1\x12{strike}"},
			{regexp.MustCompile(`\B\*([^*\s][^*\n]*)\*\B`), "\x13\x13$1\x13\x13"},
			{regexp.MustCompile(`\b_([^_\n]+)_\b`), "\x13$1\x13"},
		},
	}
	chatEscape = strings.NewReplacer(`\`, `\\`, "*", `\*`, "[", `\[`, "]", `\]`, "\x11", "[", "\x12", "]", "\x13", "*")
)

func enrichText(channelType, text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	// Variables and template code are set aside: their names have signs in them.
	edit := &editing{}
	text = edit.tokenise(text)
	for _, rule := range nativeText[channelType] {
		text = rule.pattern.ReplaceAllString(text, rule.with)
	}
	return edit.source(chatEscape.Replace(text))
}
