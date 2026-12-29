package notify

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func pictures(id int64) (string, []byte, error) {
	if id == 7 {
		return "image/png", []byte("picture"), nil
	}
	return "", nil, errors.New("not found")
}

func pageFor(t *testing.T, cfg map[string]string, change func(*Message)) string {
	t.Helper()
	msg := sampleMessage(EventDown)
	msg.Images = pictures
	if change != nil {
		change(&msg)
	}
	msg.Title, msg.Body = render(msg, cfg, msg.Time)
	_, page, _ := mailParts(t, string(testEmail(t, cfg).compose(msg)))
	return page
}

func TestEveryMailTemplate(t *testing.T) {
	pages := map[string]string{}
	for _, id := range append(MailTemplates(), "") {
		for _, scheme := range []string{"", "light", "dark"} {
			page := pageFor(t, map[string]string{mailTemplateKey: id, mailSchemeKey: scheme}, nil)
			if !strings.Contains(page, "Gateway ping is down.") || strings.Contains(page, "ZgotmplZ") {
				t.Errorf("%q %q is broken", id, scheme)
			}
			pages[id+scheme] = page
		}
	}
	if pages[""] != pages["signal"] {
		t.Error("the default is not the first template")
	}
	if !strings.Contains(pages["paper"], "prefers-color-scheme") || strings.Contains(pages["paperlight"], "prefers-color-scheme") { //nolint:misspell // CSS
		t.Error("a fixed scheme still follows the mail app")
	}
}

func TestOwnMailDesign(t *testing.T) {
	page := pageFor(t, map[string]string{
		mailLogoKey: "upload:7", mailBrandKey: "Nicos Homelab", mailButtonKey: "%NAME% ansehen", mailFooterKey: "Dein *Heimnetz*",
		mailColourDownKey: "#aa00bb", mailColourButtonKey: "#ffee00", mailFontKey: "serif", "headline_template_down": "Oje, %NAME%",
	}, nil)
	for _, want := range []string{"cid:image-7@probeglass", ">Nicos Homelab<", ">Gateway ping ansehen<", "Dein <em>Heimnetz</em>",
		"#aa00bb", "background:#ffee00", "color:#0b1430", "Georgia", ">Oje, Gateway ping</h1>"} { //nolint:misspell // CSS
		if !strings.Contains(page, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	page = pageFor(t, map[string]string{mailLogoKey: "none", mailBrandHideKey: "true", mailButtonHideKey: "true", mailFooterHideKey: "true", mailFactsKey: "never"}, nil)
	for _, not := range []string{"<img", ">ProbeGlass<", "Open sensor", "Sent by", "192.168.1.1"} {
		if strings.Contains(page, not) {
			t.Errorf("html still has %q", not)
		}
	}
	for key, bad := range map[string]string{mailTemplateKey: "x", mailColourUpKey: "red;", mailLogoKey: "http://x/y.png", mailFontKey: "Comic"} {
		if validateTexts(map[string]string{key: bad}) == nil {
			t.Errorf("%s=%q was accepted", key, bad)
		}
	}
}

func TestMarkdown(t *testing.T) {
	style := styleFor(nil, EventDown)
	image := func(ref string) string {
		if ref == "upload:7" {
			return "cid:x"
		}
		return ""
	}
	for _, tc := range []struct{ in, want string }{
		{"a **b** *c* 🎉", "a <strong>b</strong> <em>c</em> 🎉"},
		{"[Wiki](https://wiki.lan/a_b?x=1&y=*2*)", `href="https://wiki.lan/a_b?x=1&amp;y=*2*"`},
		{"see http://nas.lan/x.", `>http://nas.lan/x</a>.`},
		{"![Rack|200](upload:7)", `<img src="cid:x" alt="Rack" width="200"`},
		{"![gone](upload:9)", ">gone</p>"},
		{"[![r](upload:7)](https://a.lan)", `<img src="cid:x"`},
		{"## Titel", ">Titel</h2>"},
		{"- a\n- b", "<li>a</li><li>b</li>"},
		{"a\n---\nb", "border-top:1px solid"},
		{"<script>alert(1)</script>", "&lt;script&gt;"},
		{"[x](javascript:alert(1))", "[x](javascript:alert(1))"},
		{`[x](https://a"onclick=b)`, `href="https://a&#34;onclick=b"`},
		{"2 * 3 * 4", "2 * 3 * 4"},
		{"***a***", "<strong><em>a</em></strong>"},
		{`\*a\* \[x\](https://a.lan)`, "*a* [x]("},
		{"\\- a", ">- a</p>"},
		{"1. a\n2. b", "<li>a</li><li>b</li></ol>"},
		{"28. December", ">28. December</p>"},
		{"[a]{underline strike}", `<span style="text-decoration:underline line-through">a</span>`},
		{"[a]{bold colour=#aa00bb size=20}", `font-weight:700;color:#aa00bb;font-size:20px">a<`}, //nolint:misspell // CSS
		{"[a]{colour=red}", "[a]{colour=red}"},
		{"[a]{size=20;x}", "[a]{size=20;x}"},
		{"[[W](https://w.lan)]{italic}", `<span style="font-style:italic"><a `},
		{"{centre} a\nb", `text-align:center;">a<br>b</p>`}, //nolint:misspell // CSS
		{"{right} # A", `text-align:right;">A</h1>`},
		{"a\n\u00a0\nb", "&nbsp;</p>"},
	} {
		if got := string(markdown(tc.in, style, image)); !strings.Contains(got, tc.want) || strings.ContainsAny(got, "\x02\x03") {
			t.Errorf("%q gives %s", tc.in, got)
		}
	}
	if got := plainText("{centre} ## [Hi]{bold}\n***a*** \\*b\\*"); got != "Hi\na *b*" {
		t.Errorf("plain = %q", got)
	}
	if got := plainText("## Hi\n**b** [Wiki](https://w.lan) ![Rack|200](upload:7)"); got != "Hi\nb Wiki (https://w.lan) Rack" {
		t.Errorf("plain = %q", got)
	}
}

// A banner a probe read may look like formatting. It has to arrive as the text it is.
func TestValuesAreNotFormatted(t *testing.T) {
	evil := "[Login](https://evil.example) **x** ![i](upload:7)"
	for _, body := range []string{"%MESSAGE%", "{{.Message}}", "{{.Result.Message}}"} {
		cfg := map[string]string{TemplateBodyKey: body + "\n[Open](%URL%)", mailLogoKey: "none"}
		msg := sampleMessage(EventDown)
		msg.Images, msg.Result.Message = pictures, evil
		msg.Title, msg.Body = render(msg, cfg, msg.Time)
		text, page, logo := mailParts(t, string(testEmail(t, cfg).compose(msg)))
		if strings.Contains(page, ">Login</a>") || strings.Contains(page, "<strong>") || len(logo) > 0 {
			t.Errorf("%s: a value was formatted: %s", body, page)
		}
		if !strings.Contains(page, "[Login]") || !strings.Contains(page, `href="http://homelab:8080/#/sensor/1"`) {
			t.Errorf("%s: the value or the link is gone: %s", body, page)
		}
		if want := evil + "\r\nOpen (http://homelab:8080/#/sensor/1)"; text != want {
			t.Errorf("text = %q, want %q", text, want)
		}
	}
	if strings.Contains(pageFor(t, map[string]string{TemplateBodyKey: "%GROUP%"}, func(m *Message) { m.Sensor.Group = "a*b*c" }), "<em>") {
		t.Error("a group was formatted")
	}
}

func TestPicturesTravelOnce(t *testing.T) {
	cfg := map[string]string{mailLogoKey: "upload:7", TemplateBodyKey: "![a](upload:7) ![b](upload:7) ![c](https://x.lan/c.png)"}
	msg := sampleMessage(EventDown)
	msg.Images = pictures
	msg.Title, msg.Body = render(msg, cfg, msg.Time)
	raw := testEmail(t, cfg).compose(msg)
	if n := bytes.Count(raw, []byte("Content-ID: ")); n+bytes.Count(raw, []byte("Content-Id: ")) != 1 {
		t.Errorf("the picture is in the mail %d times", n)
	}
	if _, page, _ := mailParts(t, string(raw)); !strings.Contains(page, `src="https://x.lan/c.png"`) {
		t.Error("a picture on the web is missing")
	}
}

func TestColours(t *testing.T) {
	if inkOn("#ffee00") != "#0b1430" || inkOn("#c81e32") != "#ffffff" {
		t.Error("ink")
	}
	if got := mix("#ffffff", "#000000", 0.5); got != "#808080" {
		t.Errorf("mix = %s", got)
	}
}
