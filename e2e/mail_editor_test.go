// Package e2e — the mail editor: that what is written in the mail reaches the preview
// and comes back into the channel form, which is where it would silently get lost.
package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestChannelMailEditor(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/channels'`),
			chromedp.WaitVisible(`#new-channel`),
			chromedp.Click(`#new-channel`),
			chromedp.WaitVisible(`#channel-type`),
			chromedp.Evaluate[chromedp.Void](`(() => {
			  const select = document.querySelector('#channel-type');
			  select.value = 'email';
			  select.dispatchEvent(new Event('change'));
			})()`),
			chromedp.WaitVisible(`#mail-open`),
			chromedp.Evaluate[chromedp.Void](`document.querySelector('#mail-open').click()`),
			chromedp.WaitVisible(`#mail-page`),
		)
	}); err != nil {
		capture(t, ctx, dir, "mail-editor")
		t.Fatalf("could not open the mail editor: %v", err)
	}

	const page = `document.querySelector('#mail-page').contentDocument`
	// typeIn puts the caret at the end of a region of the mail and types there.
	typeIn := func(what, region, text string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](`(() => {
			  const doc = `+page+`;
			  const el = doc.querySelector('[data-region=`+region+`]');
			  el.focus();
			  const at = doc.getSelection();
			  at.selectAllChildren(el.querySelector('p') || el);
			  at.collapseToEnd();
			  doc.execCommand('insertText', false, `+"`"+text+"`"+`);
			})()`))
		}); err != nil {
			t.Fatalf("could not write the %s: %v", what, err)
		}
	}
	click := func(selector string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](`document.querySelector('`+selector+`').click()`))
		}); err != nil {
			t.Fatalf("could not click %s: %v", selector, err)
		}
	}

	// The mail can be written in, and its variables are blocks.
	ready := page + `.querySelector('[data-region=headline]')?.isContentEditable &&
		 ` + page + `.querySelector('[data-region=headline] .pg-chip')?.dataset.src === '%NAME%'`
	eventually(t, ctx, ready, "the mail cannot be written in", dir, "mail-editor-ready", 10*time.Second)

	typeIn("headline", "headline", " Hurry")
	typeIn("text", "body", "Own *words* about %NAME%")
	eventually(t, ctx, page+`.querySelector('[data-region=body] .pg-chip')?.dataset.src === '%NAME%'`,
		"a typed variable did not become a block", dir, "mail-editor-variable", 5*time.Second)

	// The ribbon acts where the caret was, and undo takes back what it did.
	click(`[data-drop="variables"]`)
	click(`#mail-drop [data-variable="TIME"]`)
	eventually(t, ctx, page+`.querySelectorAll('[data-region=body] .pg-chip').length === 2`,
		"the menu did not insert a variable", dir, "mail-editor-menu", 5*time.Second)
	click(`[data-tool="undo"]`)
	eventually(t, ctx, page+`.querySelectorAll('[data-region=body] .pg-chip').length === 1`,
		"undo did not remove the variable", dir, "mail-editor-undo", 5*time.Second)
	click(`[data-tool="redo"]`)
	click(`[data-tool="justifyCenter"]`)

	// Another template is drawn around the same words.
	click(`[data-tab="template"]`)
	eventually(t, ctx,
		`[...document.querySelectorAll('.mail-thumb iframe')].length > 1 &&
		 [...document.querySelectorAll('.mail-thumb iframe')].every(f => f.srcdoc.includes('<html'))`,
		"not every template shows its small preview", dir, "mail-editor-gallery", 10*time.Second)
	click(`[data-template="poster"]`)
	click(`[data-view="mail"]`)
	eventually(t, ctx,
		page+`.body?.textContent.includes('Own *words* about NAS') &&
		 !`+page+`.querySelector('[data-region], .pg-chip') && document.querySelector('#mail-problem').textContent === ''`,
		"the preview is not the mail that is sent", dir, "mail-editor-preview", 10*time.Second)

	got := read[string](t, ctx, `(() => {
	  document.querySelector('#mail-save').click();
	  const v = n => (document.querySelector('#modal [name=cfg_' + n + ']') || {}).value;
	  return [v('mail_template'), v('headline_template_down'), v('lead_template_down'), v('body_template_down')].join('|');
	})()`, "the settings the editor handed back")
	want := "poster|%NAME% is down. Hurry|%MESSAGE%|{centre} Own \\*words\\* about %NAME%%TIME%\n\n%FACTS%"
	if got != want {
		capture(t, ctx, dir, "mail-editor-applied")
		t.Errorf("the channel form got %q from the editor, want %q", got, want)
	}
}

// What the server draws for the editor has to come back as the text it was drawn from:
// otherwise opening a mail and typing one letter would change the rest of it.
func TestMailTextSurvivesTheEditor(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](`(async () => {
		  const texts = [
		    'a **b** *c*\nd\n\n\u00a0\n\ne',
		    '[a]{bold italic} [b]{underline strike colour=#d9304a background=#ffe58a size=22}',
		    '# A\n\n## B\n\n### C',
		    '- a\n- **b**\n\n1. c\n2. d',
		    '{centre} a\nb\n\n{right} ## C\n\n---\n\nd',
		    '[W](https://w.lan/a_b?x=1&y=2) https://bare.lan/x_y [D](%URL%)',
		    '%NAME%: %GROUP%\n\n%FACTS%\n\n{{if .Group}}x{{end}}',
		    '\\*a\\* \\[b\\]\n\\- c\n\\# d\n1\\. e',
		    '![r|200](upload:1) [![r](upload:1)](https://a.lan)',
		  ];
		  const { richText } = await import(document.querySelector('script[type=module]').src.replace(/[^/]*$/, 'mailtext.js'));
		  const wrong = [];
		  for (const text of texts) {
		    const answer = await fetch('/api/channels/preview', { method: 'POST', headers: { 'Content-Type': 'application/json' },
		      body: JSON.stringify({ name: 'm', type: 'email', event: 'down', edit: true,
		        config: { host: 'h', from: 'a@example.org', to: 'a@example.org', body_template_down: text } }) });
		    const frame = document.createElement('iframe');
		    const loaded = new Promise(done => { frame.onload = done; });
		    frame.srcdoc = (await answer.json()).html;
		    document.body.append(frame);
		    await loaded;
		    const back = richText(frame.contentDocument.querySelector('[data-region=body]'));
		    if (back !== text) wrong.push(JSON.stringify([text, back]));
		    frame.remove();
		  }
		  window.mailTexts = wrong.join('\n') || 'fine';
		})().catch(err => { window.mailTexts = String(err); })`))
	}); err != nil {
		t.Fatalf("could not start the round trip: %v", err)
	}
	eventually(t, ctx, `!!window.mailTexts`, "the round trip did not end", dir, "mail-texts", 20*time.Second)
	if got := read[string](t, ctx, `window.mailTexts`, "the round trip"); got != "fine" {
		t.Errorf("texts changed on their way through the editor:\n%s", got)
	}
}
