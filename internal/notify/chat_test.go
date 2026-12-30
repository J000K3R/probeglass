package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/j000k3r/probeglass/internal/lang"
)

func chatMessage(channelType string, cfg map[string]string) Message {
	msg := sampleMessage(EventDown)
	msg.compose(channelType, cfg)
	return msg
}

func rich(body string) map[string]string {
	return map[string]string{TextFormatKey: RichText, TemplateBodyKey: body}
}

func TestChatFormattingPerService(t *testing.T) {
	const text = "**b** *i* [u]{underline} [s]{strike} [c<]{code} [x](https://a.lan/b_c) \\*n\\*\n" +
		"***bi*** **a *b* c** [**l**](%URL%) https://a.lan/x_y_z\n\nlast"
	msg := chatMessage("telegram", rich(text))
	want := "<b>b</b> <i>i</i> <u>u</u> <s>s</s> <code>c&lt;</code> <a href=\"https://a.lan/b_c\">x</a> *n*\n" +
		"<b><i>bi</i></b> <b>a </b><b><i>b</i></b><b> c</b> <a href=\"http://homelab:8080/#/sensor/1\"><b>l</b></a> https://a.lan/x_y_z\n\nlast"
	if got := msg.chat.write("\n", chatHTML); got != want {
		t.Errorf("telegram:\n%s\nwant\n%s", got, want)
	}
	if want := "b i u s c< x (https://a.lan/b_c) *n*\nbi a b c l (http://homelab:8080/#/sensor/1) https://a.lan/x_y_z\n\nlast"; msg.Body != want {
		t.Errorf("plain:\n%s\nwant\n%s", msg.Body, want)
	}

	clean := func(s string) string { return strings.ReplaceAll(s, zeroWidth, "") }
	msg = chatMessage("discord", rich(text))
	want = "**b** *i* __u__ ~~s~~ `c<` [x](https://a.lan/b_c) \\*n\\*\n" +
		"***bi*** **a** ***b*** **c** [**l**](http://homelab:8080/#/sensor/1) https://a.lan/x_y_z\n\nlast"
	if got := clean(msg.chat.write("\n", discordMarkdown)); got != want {
		t.Errorf("discord:\n%s\nwant\n%s", got, want)
	}

	msg = chatMessage("slack", rich(text))
	want = "*b* _i_ u ~s~ `c&lt;` <https://a.lan/b_c|x> *n*\n" +
		"*_bi_* *a* *_b_* *c* *<http://homelab:8080/#/sensor/1|l>* <https://a.lan/x_y_z>\n\nlast"
	if got := clean(msg.chat.write("\n", slackMarkdown)); got != want {
		t.Errorf("slack:\n%s\nwant\n%s", got, want)
	}

	if msg = chatMessage("ntfy", rich("**%NAME%** [x]{colour=#ff0000 bold}")); msg.Body != "Gateway ping x" { //nolint:misspell // the notation
		t.Errorf("ntfy: %q", msg.Body)
	}
}

// What a probe read stays text, whatever it looks like.
func TestChatValuesAreNotFormatting(t *testing.T) {
	msg := sampleMessage(EventDown)
	msg.Result.Message = "**x** [a](https://evil.lan) _y_ <!channel> `z`"
	msg.compose("telegram", rich("%MESSAGE%"))
	if got := msg.chat.write("\n", chatHTML); got != "**x** [a](https://evil.lan) _y_ &lt;!channel&gt; `z`" {
		t.Errorf("telegram: %q", got)
	}
	// The built-in texts are treated the same.
	msg.compose("slack", nil)
	if got := msg.chat.write("\n", slackMarkdown); strings.Contains(got, "<!channel>") || strings.Contains(got, " _y") {
		t.Errorf("slack: %q", got)
	}
	msg.compose("discord", nil)
	if got := msg.chat.write("\n", discordMarkdown); !strings.Contains(got, `\*\*x\*\* \[a\]`) {
		t.Errorf("discord: %q", got)
	}
}

func TestChatBlocksKeepTheirLines(t *testing.T) {
	msg := chatMessage("telegram", rich("Details:\n[%FACTS%]{code}"))
	if got := msg.chat.write("\n", chatHTML); !strings.HasPrefix(got, "Details:\n<code>Target: 192.168.1.1</code>\n<code>Type: ping</code>\n") {
		t.Errorf("facts: %q", got)
	}
	msg = Message{Event: EventReport, Report: &Report{Body: "a_b\n\nc: 1"}, Time: time.Now()}
	msg.compose("discord", nil)
	if got := msg.chat.write("\n", discordMarkdown); got != "a\\_b\n\nc: 1" || msg.Body != "a_b\n\nc: 1" {
		t.Errorf("report: %q, %q", got, msg.Body)
	}
}

func TestChatLimitCutsBetweenFormatting(t *testing.T) {
	text := parseChat("**abc**def\n"+strings.Repeat("x", 50), nil).limit(8)
	if got := text.write("\n", chatHTML); got != "<b>abc</b>def\nx…" {
		t.Errorf("%q", got)
	}
}

// A text from before the editor goes out as it was typed, and looks the same after the
// editor has taken it over.
func TestOlderTextsKeepTheirLook(t *testing.T) {
	const typed = "*%NAME%* __u__ `c` ||%DOWN_FOR%||"
	if msg := chatMessage("discord", map[string]string{TemplateBodyKey: typed}); msg.chat != nil || msg.Body != "*Gateway ping* __u__ `c` ||9m 0s||" {
		t.Errorf("a typed text was changed: %q", msg.Body)
	}
	for _, tc := range []struct{ service, text, want string }{
		{"discord", "**%NAME%** _i_ my_sensor_name ~~s~~ `c` [l](https://a.lan) 2*3", "**%NAME%** *i* my_sensor_name [s]{strike} [c]{code} [l](https://a.lan) 2\\*3"},
		{"slack", "*%DOWN_FOR%* _i_ ~s~ <https://a.lan|l> 2*3*4", "**%DOWN_FOR%** *i* [s]{strike} [l](https://a.lan) 2\\*3\\*4"},
		{"telegram", "[%GROUP%] *x* {{if .Group}}[a]{{end}}", "\\[%GROUP%\\] \\*x\\* {{if .Group}}\\[a\\]{{end}}"},
	} {
		if got := enrichText(tc.service, tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.service, got, tc.want)
		}
	}
	out, err := Preview(Example{Type: "telegram", Event: EventUp, Lang: "en", Now: time.Now(), Edit: true,
		Config: map[string]string{"body_template_down": "*a*", "title_template": "*t*"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Config["body_template_down"] != `\*a\*` || out.Config["title_template"] != "*t*" || out.Config[TextFormatKey] != RichText {
		t.Errorf("config = %v", out.Config)
	}
}

func TestChatPreviewForTheEditor(t *testing.T) {
	for _, info := range TypeInfos() {
		if info.Type == "email" {
			continue
		}
		for _, ev := range Events {
			ex := Example{Type: info.Type, Event: ev, Lang: "de", BaseURL: "http://pg.lan", Now: time.Now(), Report: &Report{Body: "a\nb"}}
			out, err := Preview(ex)
			if err != nil || out.Frame == nil || out.HTML == "" || strings.Contains(out.HTML, "pg-chip") {
				t.Errorf("%s %s: %+v %v", info.Type, ev, out, err)
			}
			if (info.Type == "webhook") != (len(out.Frame.Payload) > 0) {
				t.Errorf("%s: payload = %s", info.Type, out.Frame.Payload)
			}
			ex.Edit = true
			if out, err = Preview(ex); err != nil || ev != EventTest && !strings.Contains(out.Subject, "data-src=") || !strings.Contains(out.HTML, "data-src=") {
				t.Errorf("%s %s: no blocks: %+v %v", info.Type, ev, out, err)
			}
		}
	}
	out, err := Preview(Example{Type: "discord", Event: EventDown, Lang: "en", BaseURL: "http://pg.lan", Now: time.Now(), Edit: true,
		Config: rich("**%NAME%** <b> [go](%URL%)\n\n%NOPE%")})
	if err != nil {
		t.Fatal(err)
	}
	want := `<div><b><span class="pg-chip" contenteditable="false" data-src="%NAME%">NAS</span></b> &lt;b&gt; ` +
		`<a href="http://pg.lan/#/sensor/1" data-href="%URL%" rel="noopener noreferrer">go</a></div><div><br></div><div>%NOPE%</div>`
	if out.HTML != want {
		t.Errorf("%s\nwant\n%s", out.HTML, want)
	}
	if !slices.Contains(TypeInfos()[2].Formatting, "bold") {
		t.Error("the editor is not told what Telegram can show")
	}
}

func TestSlackAndDiscordSpeakTheMessagesLanguage(t *testing.T) {
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got, _ = io.ReadAll(r.Body) }))
	defer srv.Close()
	for service, want := range map[string]string{"slack": "|Sensor öffnen>", "discord": "ProbeGlass · Ausfall"} {
		n, err := newFromConfig(service, map[string]string{"webhook_url": srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		msg := sampleMessage(EventDown)
		msg.Lang = "de"
		msg.compose(service, nil)
		if err := n.Send(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		var out any
		if err := json.Unmarshal(got, &out); err != nil {
			t.Fatal(err)
		}
		text, _ := json.Marshal(out)
		if !strings.Contains(strings.ReplaceAll(string(text), `\u003e`, ">"), want) {
			t.Errorf("%s: no %q in %s", service, want, text)
		}
	}
}

// Every ready-made text has to come out whole, in every service and language, also for
// a sensor without a group and an installation without an address.
func TestSamplesComeOutWhole(t *testing.T) {
	for _, id := range Samples {
		for _, ev := range append(slices.Clone(Events), AnyEvent) {
			for _, code := range lang.Codes {
				title, body := SampleText(id, ev, code)
				if title == "" || body == "" {
					t.Fatalf("%s/%s/%s is missing", id, ev, code)
				}
				real := ev
				if ev == AnyEvent {
					real = EventDown
				}
				for _, m := range variablePattern.FindAllString(title+body, -1) {
					if !slices.Contains(Variables(real), strings.Trim(m, "%")) {
						t.Errorf("%s/%s/%s uses %s, which this message does not have", id, ev, code, m)
					}
				}
				for channelType := range formatting {
					for _, base := range []string{"", "http://homelab:8080"} {
						cfg := map[string]string{TextFormatKey: RichText, TemplateTitleKey + "_" + string(real): title, TemplateBodyKey + "_" + string(real): body}
						out, err := Preview(Example{Type: channelType, Config: cfg, Event: real, Lang: code, BaseURL: base,
							Report: &Report{Body: "All fine", Period: "P", Uptime: "100%", Headline: "H", Summary: "S", Downtime: "0s"}, Now: time.Now()})
						if err != nil {
							t.Fatal(err)
						}
						if variablePattern.MatchString(out.Title+out.Body) || strings.Contains(out.Body, "**") || strings.Contains(out.Body, "]{") || strings.Contains(out.Body, "](") {
							t.Errorf("%s/%s/%s on %s: %q %q", id, ev, code, channelType, out.Title, out.Body)
						}
					}
				}
			}
		}
	}
}

func TestAddressesInsideFormatting(t *testing.T) {
	cfg := rich("[%TARGET%]{code} **%TARGET%** [%TARGET%]{strike}")
	const target = "https://nas.lan:5001/a_b"
	msg := sampleMessage(EventDown)
	msg.Sensor.Target = target
	msg.compose("telegram", cfg)
	want := "<code>" + target + "</code> <b>" + target + "</b> <s>" + target + "</s>"
	if got := msg.chat.write("\n", chatHTML); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	mail := string(markdown("**"+protect(target)+"**", mailStyle{}, nil))
	if strings.Contains(mail, "*") || !strings.Contains(mail, `href="`+target+`"`) {
		t.Errorf("the mail has %s", mail)
	}
}
