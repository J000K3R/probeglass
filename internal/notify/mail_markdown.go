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
// without looking it up: **bold**, *italic*, # headings, - lists, --- rules,
// [links](https://…) and ![images](upload:7). This file turns it into HTML for the
// mail, and into plain words for the text beside it.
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
	mdImage   = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^\s()]+)\)`)
	mdLink    = regexp.MustCompile(`\[([^\]\n]+)\]\(([^\s()]+)\)`)
	mdBare    = regexp.MustCompile(`https?://[^\s<>"]+[^\s<>".,;:!?)]`)
	mdBold    = regexp.MustCompile(`\*\*([^\n]+?)\*\*`)
	mdItalic  = regexp.MustCompile(`\*([^\s*][^*\n]*?)\*`)
	mdHeading = regexp.MustCompile(`^(#{1,3})\s+(.+)$`)
	mdItem    = regexp.MustCompile(`^\s*[-*•]\s+(.+)$`)
	mdRule    = regexp.MustCompile(`^\s*-{3,}\s*$`)
	mdSlot    = regexp.MustCompile("\x02([0-9]+)\x03")
)

// safeLink reports whether an address may be linked to.
func safeLink(raw string) bool {
	l := strings.ToLower(raw)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "mailto:")
}

// markdown formats text. image resolves the address in an image to what its src
// says, or to "" for one that cannot be shown, which leaves its description.
func markdown(text string, s mailStyle, image func(ref string) string) template.HTML {
	var out strings.Builder
	base := fmt.Sprintf("font-family:%s;color:%s;word-break:break-word;", html.EscapeString(s.Font), s.Main.Text) //nolint:misspell // CSS

	inline := func(line string) string {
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
			src := image(unprotect(p[2]))
			if src == "" {
				return keep(html.EscapeString(alt))
			}
			return keep(fmt.Sprintf(`<img src="%s" alt="%s"%s style="max-width:100%%;height:auto;border:0;border-radius:%dpx;vertical-align:middle;">`,
				html.EscapeString(src), html.EscapeString(alt), width, min(s.Radius, 8)))
		})
		anchor := func(url, label string) string {
			return fmt.Sprintf(`<a class="link" href="%s" style="color:%s;">%s</a>`, html.EscapeString(url), s.linkInk(), label) //nolint:misspell // CSS
		}
		line = mdLink.ReplaceAllStringFunc(line, func(m string) string {
			p := mdLink.FindStringSubmatch(m)
			url := unprotect(p[2])
			if !safeLink(url) {
				return m
			}
			return keep(anchor(url, html.EscapeString(p[1])))
		})
		line = mdBare.ReplaceAllStringFunc(line, func(m string) string {
			url := unprotect(m)
			return keep(anchor(url, html.EscapeString(url)))
		})
		line = html.EscapeString(line)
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

	var para, items []string
	flush := func() {
		if len(para) > 0 {
			fmt.Fprintf(&out, `<p class="text" style="%smargin:0 0 14px;font-size:%dpx;line-height:1.55;">%s</p>`,
				base, s.TextSize, strings.Join(para, "<br>"))
		}
		if len(items) > 0 {
			fmt.Fprintf(&out, `<ul class="text" style="%smargin:0 0 14px;padding:0 0 0 20px;font-size:%dpx;line-height:1.55;"><li>%s</li></ul>`,
				base, s.TextSize, strings.Join(items, "</li><li>"))
		}
		para, items = nil, nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case strings.TrimSpace(line) == "":
			flush()
		case mdRule.MatchString(line):
			flush()
			fmt.Fprintf(&out, `<div class="rule" style="border-top:1px solid %s;margin:18px 0;font-size:0;line-height:0;">&nbsp;</div>`, s.Main.Rule)
		case mdHeading.MatchString(line):
			flush()
			p := mdHeading.FindStringSubmatch(line)
			fmt.Fprintf(&out, `<h2 class="text" style="%smargin:6px 0 8px;font-size:%dpx;line-height:1.3;font-weight:700;">%s</h2>`,
				base, []int{24, 20, 17}[len(p[1])-1], inline(p[2]))
		case mdItem.MatchString(line):
			if len(para) > 0 {
				flush()
			}
			items = append(items, inline(mdItem.FindStringSubmatch(line)[1]))
		default:
			if len(items) > 0 {
				flush()
			}
			para = append(para, inline(line))
		}
	}
	flush()
	return template.HTML(out.String()) //nolint:gosec // every value in it was escaped above
}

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
	text = mdImage.ReplaceAllStringFunc(text, func(m string) string {
		alt := mdImage.FindStringSubmatch(m)[1]
		if i := strings.LastIndexByte(alt, '|'); i >= 0 {
			alt = alt[:i]
		}
		return alt
	})
	text = mdLink.ReplaceAllString(text, "$1 ($2)")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if p := mdHeading.FindStringSubmatch(line); p != nil {
			line = p[2]
		}
		if !mdRule.MatchString(line) {
			line = mdBold.ReplaceAllString(line, "$1")
			line = mdItalic.ReplaceAllString(line, "$1")
		}
		lines[i] = line
	}
	return strings.TrimSpace(unprotect(strings.Join(lines, "\n")))
}
