package notify

import (
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strings"
)

// This file draws a mail for the editor, in which it is written rather than read. It
// is the same mail from the same template. Only the parts that can be changed say so
// in data-region, and a variable stands there as a block that remembers its name.

// editing is the state of drawing one mail for the editor. A variable in a text is
// replaced by one private character, which passes through the formatting like a
// letter, and that character by its block at the very end.
type editing struct {
	vars   map[string]string
	tokens []token
}

type token struct {
	Source string // as it was written: %NAME%, or an action of a Go template
	Value  string
}

const (
	tokenBase  = 0xE200 // above the characters protect uses
	tokenLimit = 0xF8FF
)

var tokenPattern = regexp.MustCompile(`(?s)\{\{.*?\}\}|%[A-Za-z_]+%`)

// tokenise replaces the variables in a text.
func (e *editing) tokenise(text string) string {
	text = strings.Map(func(r rune) rune {
		if r >= protectBase && r <= tokenLimit {
			return -1
		}
		return r
	}, text)
	return tokenPattern.ReplaceAllStringFunc(text, func(m string) string {
		if strings.HasPrefix(m, "{{") {
			return e.token(m, m)
		}
		name := strings.ToUpper(strings.Trim(m, "%"))
		if !allVariables[name] {
			return m
		}
		return e.token("%"+name+"%", e.vars[name])
	})
}

func (e *editing) token(source, value string) string {
	if len(e.tokens) > tokenLimit-tokenBase {
		return source
	}
	r := rune(tokenBase + len(e.tokens)) //nolint:gosec // checked above
	e.tokens = append(e.tokens, token{source, value})
	return string(r)
}

// expand puts something in the place of every token in a text.
func (e *editing) expand(text string, with func(token) string) string {
	var out strings.Builder
	for _, r := range text {
		if i := int(r) - tokenBase; r >= tokenBase && i < len(e.tokens) {
			out.WriteString(with(e.tokens[i]))
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (e *editing) source(text string) string {
	return e.expand(text, func(t token) string { return t.Source })
}

func (e *editing) values(text string) string {
	return e.expand(text, func(t token) string { return t.Value })
}

// blocks is expand for HTML. A variable without a value shows its name.
func (e *editing) blocks(markup string) template.HTML {
	return template.HTML(e.expand(markup, func(t token) string { //nolint:gosec // escaped here
		shown, class := t.Value, "pg-chip"
		if strings.TrimSpace(shown) == "" {
			shown, class = strings.Trim(t.Source, "%"), "pg-chip pg-empty"
		}
		return fmt.Sprintf(`<span class="%s" contenteditable="false" data-src="%s">%s</span>`,
			class, html.EscapeString(t.Source), html.EscapeString(shown))
	}))
}

// value is one value of the message, which the editor shows as the variable it is.
func (msg Message) value(name, value string) string {
	if msg.edit == nil || value == "" {
		return value
	}
	return msg.edit.token("%"+name+"%", value)
}

// What the template asks about the editor.

func (v mailView) Editing() bool { return v.edit != nil }

// Region marks an element whose text can be changed.
func (v mailView) Region(name string) template.HTMLAttr {
	if v.edit == nil {
		return ""
	}
	return template.HTMLAttr(` data-region="` + name + `"`) //nolint:gosec // named by the template
}

// Show writes a text that has no formatting.
func (v mailView) Show(text string) template.HTML {
	text = html.EscapeString(text)
	if v.edit == nil {
		return template.HTML(text) //nolint:gosec // escaped
	}
	return v.edit.blocks(text)
}

// Rich writes a text that has been formatted.
func (v mailView) Rich(text template.HTML) template.HTML {
	if v.edit == nil {
		return text
	}
	return v.edit.blocks(string(text))
}

// EditCSS is the look of what is written in the editor: the styles the mail has
// inline, for elements that do not exist yet.
func (v mailView) EditCSS() template.CSS {
	var css strings.Builder
	small := v.Style
	small.TextSize = 12
	for _, r := range []struct {
		name  string
		style mailStyle
	}{{"body", v.Style}, {"footer", small}} {
		f := formatter{style: r.style}
		for _, tag := range []string{"p", "h1", "h2", "h3", "ul", "ol", "img", "hr"} {
			fmt.Fprintf(&css, "[data-region=%s] %s{%s}\n", r.name, tag, f.css(tag))
		}
		fmt.Fprintf(&css, "[data-region=%s] a{color:%s}\n", r.name, r.style.linkInk()) //nolint:misspell // CSS
	}
	fmt.Fprintf(&css, ".pg-block{margin-bottom:%dpx}\n", v.SectionGap())
	return template.CSS(css.String()) //nolint:gosec // made of numbers and validated colours
}
