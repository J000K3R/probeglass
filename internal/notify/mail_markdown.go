package notify

import (
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

// A text for a mail may be formatted with the part of Markdown people write
// without looking it up: **bold**, *italic*, # headings, - and 1. lists, --- rules,
// [links](https://…) and ![images](upload:7). What Markdown has no sign for stands in
// braces, the way Pandoc writes it: [words]{underline colour=#c81e32 size=20}, and
// {centre} or {right} in front of a paragraph. A backslash keeps a sign what it is.
// This file turns it into HTML for the mail, and into plain words for the text beside
// it. mailtext.js writes the same language from what the editor shows.
//
// It is written here rather than taken from a library because a mail needs every
// style inline, and because of protect: what a probe read must stay text.

// protected characters mean something in Markdown. Inside the value of a variable
// they are moved to Unicode's private use area while the text is formatted, and
// back afterwards, so a banner that contains a link does not become one.
const (
	markup      = "\\`*_[]()!#-|"
	protectBase = 0xE000
)

func protect(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= protectBase && r < protectBase+128:
			return -1
		case r == '\n' || r == '\r':
			return ' '
		case r < 128 && strings.ContainsRune(markup, r):
			return protectBase + r
		}
		return r
	}, s)
}

func unprotect(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= protectBase && r < protectBase+128 {
			return r - protectBase
		}
		return r
	}, s)
}

var (
	mdImage  = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^\s()]+)\)`)
	mdLink   = regexp.MustCompile(`\[([^\[\]\n]+)\]\(([^\s()]+)\)`)
	mdSpan   = regexp.MustCompile(`\[([^\[\]\n]*)\]\{([^{}\n]*)\}`)
	mdEscape = regexp.MustCompile("\\\\([\\\\`*_\\[\\]()!#|.{}-])")
	mdBoth   = regexp.MustCompile(`\*\*\*([^\n]+?)\*\*\*`)
	// Stars and brackets after an address are formatting around it. Those that belong
	// to an address are protected or escaped by then.
	mdBare    = regexp.MustCompile(`https?://[^\s<>"*\[\]]*[^\s<>"*\[\].,;:!?)]`)
	mdBold    = regexp.MustCompile(`\*\*([^\n]+?)\*\*`)
	mdItalic  = regexp.MustCompile(`\*([^\s*][^*\n]*?)\*`)
	mdHeading = regexp.MustCompile(`^(#{1,3})\s+(.+)$`)
	mdItem    = regexp.MustCompile(`^\s*[-*•]\s+(.+)$`)
	mdNumber  = regexp.MustCompile(`^\s*([0-9]{1,3})\.\s+(.+)$`)
	mdAlign   = regexp.MustCompile(`^\{(centre|center|right)\}\s*`) //nolint:misspell // either spelling is understood
	mdRule    = regexp.MustCompile(`^\s*-{3,}\s*$`)
	mdSlot    = regexp.MustCompile("\x02([0-9]+)\x03")
)

// safeLink reports whether an address may be linked to.
func safeLink(raw string) bool {
	l := strings.ToLower(raw)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "mailto:")
}

// unescape turns \* into a star that means nothing.
func unescape(text string) string {
	return mdEscape.ReplaceAllStringFunc(text, func(m string) string { return string(protectBase + rune(m[1])) })
}

// spanStyle is the CSS of what stands in braces after words, or false when it is
// something else in braces.
func spanStyle(options string) (string, bool) {
	var css, lines []string
	for _, word := range strings.Fields(options) {
		name, value, _ := strings.Cut(word, "=")
		switch {
		case word == "bold":
			css = append(css, "font-weight:700")
		case word == "italic":
			css = append(css, "font-style:italic")
		case word == "underline":
			lines = append(lines, "underline")
		case word == "strike":
			lines = append(lines, "line-through")
		case name == "colour" && mailColourPattern.MatchString(value):
			css = append(css, "color:"+value) //nolint:misspell // CSS
		case name == "background" && mailColourPattern.MatchString(value):
			css = append(css, "background-color:"+value) //nolint:misspell // CSS
		case name == "size":
			n, err := strconv.Atoi(value)
			if err != nil || n < 8 || n > 72 {
				return "", false
			}
			css = append(css, fmt.Sprintf("font-size:%dpx", n))
		default:
			return "", false
		}
	}
	if len(lines) > 0 {
		css = append(css, "text-decoration:"+strings.Join(lines, " "))
	}
	return strings.Join(css, ";"), len(css) > 0
}

// markdown formats text. image resolves the address in an image to what its src
// says, or to "" for one that cannot be shown, which leaves its description.
func markdown(text string, s mailStyle, image func(ref string) string) template.HTML {
	return formatter{style: s, image: image}.html(text)
}

// formatter turns a text into HTML: for a mail, with every style inline, or for the
// editor, where the styles are in a sheet so that a paragraph can become a heading.
type formatter struct {
	style mailStyle
	image func(ref string) string
	edit  *editing
}

// css is how the kinds of paragraph look. The editor's style sheet is made of the same.
func (f formatter) css(tag string) string {
	s := f.style
	switch tag {
	case "h1", "h2", "h3":
		return fmt.Sprintf("margin:6px 0 8px;font-size:%dpx;line-height:1.3;font-weight:700;", map[string]int{"h1": 24, "h2": 20, "h3": 17}[tag])
	case "ul", "ol":
		return fmt.Sprintf("margin:0 0 14px;padding:0 0 0 %dpx;font-size:%dpx;line-height:1.55;", map[string]int{"ul": 20, "ol": 24}[tag], s.TextSize)
	case "img":
		return fmt.Sprintf("max-width:100%%;height:auto;border:0;border-radius:%dpx;vertical-align:middle;", min(s.Radius, 8))
	case "hr":
		return fmt.Sprintf("border-top:1px solid %s;margin:18px 0;font-size:0;line-height:0;", s.Main.Rule)
	default:
		return fmt.Sprintf("margin:0 0 14px;font-size:%dpx;line-height:1.55;", s.TextSize)
	}
}

func (f formatter) block(tag, align, content string) string {
	if align != "" {
		align = "text-align:" + align + ";"
	}
	if f.edit != nil {
		if align != "" {
			align = ` style="` + align + `"`
		}
		return "<" + tag + align + ">" + content + "</" + tag + ">"
	}
	base := fmt.Sprintf("font-family:%s;color:%s;word-break:break-word;", html.EscapeString(f.style.Font), f.style.Main.Text) //nolint:misspell // CSS
	return fmt.Sprintf(`<%s class="text" style="%s%s%s">%s</%s>`, tag, base, f.css(tag), align, content, tag)
}

func (f formatter) img(src, ref, alt, width string) string {
	if f.edit != nil {
		return fmt.Sprintf(`<img src="%s" data-ref="%s" alt="%s"%s>`, html.EscapeString(src), html.EscapeString(ref), html.EscapeString(alt), width)
	}
	return fmt.Sprintf(`<img src="%s" alt="%s"%s style="%s">`, html.EscapeString(src), html.EscapeString(alt), width, f.css("img"))
}

// anchor is a link, or "" for an address that may not be linked to.
func (f formatter) anchor(url, label string) string {
	if f.edit != nil {
		value := f.edit.values(url)
		if value == url && !safeLink(url) {
			return ""
		}
		return fmt.Sprintf(`<a href="%s" data-href="%s">%s</a>`, html.EscapeString(value), html.EscapeString(f.edit.source(url)), label)
	}
	if !safeLink(url) {
		return ""
	}
	return fmt.Sprintf(`<a class="link" href="%s" style="color:%s;">%s</a>`, html.EscapeString(url), f.style.linkInk(), label) //nolint:misspell // CSS
}

func (f formatter) inline(line string) string {
	// Links and images are taken out first and put back last, so that nothing
	// inside an address is read as formatting.
	var slots []string
	keep := func(markup string) string {
		slots = append(slots, markup)
		return fmt.Sprintf("\x02%d\x03", len(slots)-1)
	}
	line = strings.NewReplacer("\x02", "", "\x03", "").Replace(line)
	line = mdImage.ReplaceAllStringFunc(line, func(m string) string {
		p := mdImage.FindStringSubmatch(m)
		alt, width := unprotect(p[1]), ""
		if i := strings.LastIndexByte(alt, '|'); i >= 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(alt[i+1:])); err == nil && n > 0 && n <= 1200 {
				alt, width = alt[:i], fmt.Sprintf(` width="%d"`, n)
			}
		}
		ref := unprotect(p[2])
		src := f.image(ref)
		if src == "" && f.edit == nil {
			return keep(html.EscapeString(alt))
		}
		return keep(f.img(src, ref, alt, width))
	})
	line = mdLink.ReplaceAllStringFunc(line, func(m string) string {
		p := mdLink.FindStringSubmatch(m)
		if a := f.anchor(unprotect(p[2]), html.EscapeString(p[1])); a != "" {
			return keep(a)
		}
		return m
	})
	line = mdBare.ReplaceAllStringFunc(line, func(m string) string {
		url := unprotect(m)
		return keep(f.anchor(url, html.EscapeString(url)))
	})
	line = mdSpan.ReplaceAllStringFunc(line, func(m string) string {
		p := mdSpan.FindStringSubmatch(m)
		css, ok := spanStyle(p[2])
		if !ok {
			return m
		}
		return keep(`<span style="`+css+`">`) + p[1] + keep("</span>")
	})
	line = html.EscapeString(line)
	line = mdBoth.ReplaceAllString(line, "<strong><em>$1</em></strong>")
	line = mdBold.ReplaceAllString(line, "<strong>$1</strong>")
	line = mdItalic.ReplaceAllString(line, "<em>$1</em>")
	// A link's label may hold an image, so a slot may hold a slot.
	for range 2 {
		line = mdSlot.ReplaceAllStringFunc(line, func(m string) string {
			n, err := strconv.Atoi(m[1 : len(m)-1])
			if err != nil || n >= len(slots) {
				return ""
			}
			return slots[n]
		})
	}
	return unprotect(line)
}

func (f formatter) html(text string) template.HTML {
	var out strings.Builder
	var lines []string // of the paragraph or list that is open
	kind, align := "", ""
	flush := func() {
		switch kind {
		case "p":
			out.WriteString(f.block("p", align, strings.Join(lines, "<br>")))
		case "ul", "ol":
			out.WriteString(f.block(kind, align, "<li>"+strings.Join(lines, "</li><li>")+"</li>"))
		}
		lines, kind, align = nil, "", ""
	}
	add := func(k, a, line string) {
		if kind != k || a != "" && a != align {
			flush()
			kind, align = k, a
		}
		lines = append(lines, f.inline(line))
	}
	for _, line := range strings.Split(strings.ReplaceAll(unescape(text), "\r\n", "\n"), "\n") {
		if line == blankLine {
			flush()
			out.WriteString(f.block("p", "", map[bool]string{true: "<br>", false: "&nbsp;"}[f.edit != nil]))
			continue
		}
		side := ""
		if p := mdAlign.FindStringSubmatch(line); p != nil {
			line = line[len(p[0]):]
			if side = p[1]; side != "right" {
				side = "center" //nolint:misspell // CSS
			}
		}
		switch number := mdNumber.FindStringSubmatch(line); {
		case strings.TrimSpace(line) == "":
			flush()
		case mdRule.MatchString(line):
			flush()
			if f.edit != nil {
				out.WriteString("<hr>")
			} else {
				fmt.Fprintf(&out, `<div class="rule" style="%s">&nbsp;</div>`, f.css("hr"))
			}
		case mdHeading.MatchString(line):
			flush()
			p := mdHeading.FindStringSubmatch(line)
			out.WriteString(f.block(fmt.Sprintf("h%d", len(p[1])), side, f.inline(p[2])))
		case mdItem.MatchString(line):
			add("ul", side, mdItem.FindStringSubmatch(line)[1])
		// A list begins at one, so that "28. December" at the start of a line is a date.
		case number != nil && (kind == "ol" || number[1] == "1"):
			add("ol", side, number[2])
		default:
			add("p", side, line)
		}
	}
	flush()
	return template.HTML(out.String()) //nolint:gosec // every value in it was escaped above
}

// blankLine is a line somebody left empty on purpose: a paragraph of its own, where an
// empty line only ends the one before.
const blankLine = "\u00a0"

// linkInk is the button's colour where that can be read as text on the sheet.
func (s mailStyle) linkInk() string {
	a, b := luminance(s.Main.Button), luminance(s.Main.Sheet)
	if (max(a, b)+0.05)/(min(a, b)+0.05) >= 4.5 {
		return s.Main.Button
	}
	return s.Main.Text
}

// plainText is the same text without its formatting, for the part of the mail that
// is read without HTML.
func plainText(text string) string {
	text = unescape(text)
	text = mdImage.ReplaceAllStringFunc(text, func(m string) string {
		alt := mdImage.FindStringSubmatch(m)[1]
		if i := strings.LastIndexByte(alt, '|'); i >= 0 {
			alt = alt[:i]
		}
		return alt
	})
	text = mdLink.ReplaceAllString(text, "$1 ($2)")
	text = mdSpan.ReplaceAllStringFunc(text, func(m string) string {
		p := mdSpan.FindStringSubmatch(m)
		if _, ok := spanStyle(p[2]); !ok {
			return m
		}
		return p[1]
	})
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = mdAlign.ReplaceAllString(line, "")
		if p := mdHeading.FindStringSubmatch(line); p != nil {
			line = p[2]
		}
		if !mdRule.MatchString(line) {
			line = mdBoth.ReplaceAllString(line, "$1")
			line = mdBold.ReplaceAllString(line, "$1")
			line = mdItalic.ReplaceAllString(line, "$1")
		}
		lines[i] = line
	}
	return strings.TrimSpace(unprotect(strings.Join(lines, "\n")))
}
