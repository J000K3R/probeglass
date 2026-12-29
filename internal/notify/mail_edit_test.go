package notify

import (
	"strings"
	"testing"
	"time"
)

func edited(t *testing.T, cfg map[string]string, ev Event) Previewed {
	t.Helper()
	ex := Example{Type: "email", Config: cfg, Event: ev, Lang: "en", BaseURL: "http://homelab:8080", Images: pictures,
		Now: time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC), Edit: true}
	if ev == EventReport {
		ex.Report = &Report{Headline: "All good.", Summary: "Nothing broke.", Body: "the report",
			Sections: []ReportSection{{Title: "Sensors", Rows: []ReportRow{{Name: "NAS", Value: "100 %"}}}}}
	}
	out, err := Preview(ex)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func chip(source, shown string) string {
	return `<span class="pg-chip" contenteditable="false" data-src="` + source + `">` + shown + `</span>`
}

// The editor writes into this page, so everything that can be changed has to say so,
// and a variable has to keep its name.
func TestMailForTheEditor(t *testing.T) {
	out := edited(t, nil, EventDown)
	for _, want := range []string{`data-region="headline"`, `data-region="lead"`, `data-region="body"`, `data-region="brand"`,
		`data-region="button"`, `data-region="footer"`, `data-region="logo"`, chip("%NAME%", "NAS") + " is down.",
		chip("%MESSAGE%", "connection refused"), `data-src="%FACTS%"`} {
		if !strings.Contains(out.HTML, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if !strings.Contains(out.Subject, chip("%NAME%", "NAS")) || out.Values["NAME"] != "NAS" {
		t.Errorf("subject = %q, values = %v", out.Subject, out.Values)
	}

	out = edited(t, map[string]string{
		"body_template_down": "**%NAME%** [Open](%URL%) ![Rack|80](upload:7) {{if .Group}}{{.Group}}{{end}} %STATUS_CODE%\n\n%FACTS%\n\n{centre} below",
		"mail_button":        "<b>%NAME%</b>",
	}, EventDown)
	for _, want := range []string{"<strong>" + chip("%NAME%", "NAS") + "</strong>",
		`<a href="http://homelab:8080/#/sensor/1" data-href="%URL%">Open</a>`, `data-ref="upload:7" alt="Rack" width="80"`,
		chip("{{if .Group}}", "{{if .Group}}"), `class="pg-chip pg-empty" contenteditable="false" data-src="%STATUS_CODE%">STATUS_CODE<`,
		`<p style="text-align:center;">below</p>`, "&lt;b&gt;" + chip("%NAME%", "NAS")} { //nolint:misspell // CSS
		if !strings.Contains(out.HTML, want) {
			t.Errorf("the page lacks %s", want)
		}
	}

	out = edited(t, nil, EventReport)
	for _, want := range []string{chip("%HEADLINE%", "All good."), chip("%SUMMARY%", "Nothing broke."), `data-src="%REPORT%"`} {
		if !strings.Contains(out.HTML, want) {
			t.Errorf("the report lacks %s", want)
		}
	}
}

// Nothing of the editor may reach a mail.
func TestMailHasNothingOfTheEditor(t *testing.T) {
	page := pageFor(t, map[string]string{TemplateBodyKey: "%NAME%\n\n%FACTS%"}, nil)
	for _, not := range []string{"data-region", "data-src", "contenteditable", "pg-"} {
		if strings.Contains(page, not) {
			t.Errorf("a mail contains %q", not)
		}
	}
}

func TestFactsInAnOwnText(t *testing.T) {
	cfg := map[string]string{TemplateBodyKey: "Above\n\n%FACTS%\n\nBelow", LeadKey: "It says: %MESSAGE%"}
	msg := sampleMessage(EventDown)
	msg.Title, msg.Body = render(msg, cfg, msg.Time)
	text, page, _ := mailParts(t, string(testEmail(t, cfg).compose(msg)))
	above, table, below := strings.Index(page, ">Above<"), strings.Index(page, ">Target</td>"), strings.Index(page, ">Below<")
	if above < 0 || table < above || below < table {
		t.Errorf("order is %d %d %d", above, table, below)
	}
	if !strings.Contains(page, ">It says: ") {
		t.Error("the line under the headline is missing")
	}
	if !strings.Contains(text, "Above\r\n\r\nTarget: ") || !strings.HasSuffix(text, "\r\n\r\nBelow") {
		t.Errorf("text = %q", text)
	}
	if !strings.Contains(msg.Body, "Above\n\nTarget: ") {
		t.Errorf("another channel gets %q", msg.Body)
	}
}
