// Package e2e — the message editor of a chat channel: what is written in the example has
// to come back into the channel form, in the notation the server reads.
package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestChannelMessageEditor(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	do := func(what, script string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](script))
		}); err != nil {
			capture(t, ctx, dir, "message-editor")
			t.Fatalf("could not %s: %v", what, err)
		}
	}

	do("open the alerts", `location.hash = '#/channels'`)
	eventually(t, ctx, `!!document.querySelector('#new-channel')?.offsetParent`, "there is no button for a new channel", dir, "message-editor", 10*time.Second)
	do("open the form", `document.querySelector('#new-channel').click()`)
	eventually(t, ctx, `!!document.querySelector('#channel-type')`, "the form did not open", dir, "message-editor", 10*time.Second)
	// Every type shows its example, and only what it can show is offered.
	for _, tc := range []struct{ typ, tools string }{
		{"ntfy", "undo,redo"}, {"webhook", "undo,redo"}, {"homeassistant", "undo,redo"}, {"gotify", "undo,redo"}, {"matrix", "undo,redo,bold,italic,underline,strikeThrough,code,clear"},
		{"slack", "undo,redo,bold,italic,strikeThrough,code,clear"}, {"telegram", "undo,redo,bold,italic,underline,strikeThrough,code,clear"},
		{"discord", "undo,redo,bold,italic,underline,strikeThrough,code,clear"},
	} {
		do("choose "+tc.typ, `(() => {
		  const select = document.querySelector('#channel-type');
		  select.value = '`+tc.typ+`';
		  select.dispatchEvent(new Event('change'));
		})()`)
		eventually(t, ctx, `document.querySelector('#message-example .chat-`+tc.typ+` .chat-body')?.textContent.includes('NAS')`,
			"no example for "+tc.typ, dir, "message-example", 10*time.Second)
		do("open the editor", `document.querySelector('#mail-open').click()`)
		eventually(t, ctx, `document.querySelector('#chat-page [data-region=body]')?.isContentEditable`,
			"the message cannot be written in", dir, "message-editor-ready", 10*time.Second)
		tools := read[string](t, ctx, `[...document.querySelectorAll('.mail-ribbon [data-tool]')].map(b => b.dataset.tool).join()`, "the tools")
		if tools != tc.tools {
			t.Errorf("%s offers %s, want %s", tc.typ, tools, tc.tools)
		}
		if tc.typ != "discord" {
			do("close the editor", `document.querySelector('#mail-cancel').click()`)
		}
	}

	// The last one, Discord, is written in.
	do("write", `(() => {
	  const el = document.querySelector('#chat-page [data-region=body]');
	  el.focus();
	  getSelection().selectAllChildren(el);
	  document.execCommand('delete');
	  document.execCommand('insertText', false, 'Own *words*  about %NAME%');
	})()`)
	eventually(t, ctx, `document.querySelector('#chat-page [data-region=body] .pg-chip')?.dataset.src === '%NAME%'`,
		"a typed variable did not become a block", dir, "message-editor-variable", 5*time.Second)
	do("write on", `(() => {
	  document.execCommand('insertParagraph');
	  document.querySelector('[data-tool=bold]').click();
	  document.execCommand('insertText', false, 'loud');
	})()`)
	do("look at it", `document.querySelector('[data-view=mail]').click()`)
	eventually(t, ctx, `document.querySelector('#chat-page [data-region=body]')?.innerHTML === '<div>Own *words*  about NAS</div><div><b>loud</b></div>'`,
		"the preview is not the message that is sent", dir, "message-editor-preview", 10*time.Second)

	got := read[string](t, ctx, `(() => {
	  document.querySelector('#mail-save').click();
	  const v = n => (document.querySelector('#modal [name=cfg_' + n + ']') || {}).value;
	  return [v('text_format'), v('title_template_down'), v('body_template_down')].join('|');
	})()`, "the settings the editor handed back")
	if want := "rich||Own \\*words\\*  about %NAME%\n**loud**"; got != want {
		capture(t, ctx, dir, "message-editor-applied")
		t.Errorf("the channel form got %q from the editor, want %q", got, want)
	}
	eventually(t, ctx, `document.querySelector('#message-example .chat-body')?.textContent.includes('loud')`,
		"the form does not show the new text", dir, "message-example-new", 5*time.Second)
}

// What the server draws of a text has to be read back as the same text.
func TestChatTextSurvivesTheEditor(t *testing.T) {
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
		    'a **b** *c*\nd\n\n\ne  f',
		    '[a]{bold italic} [b]{underline strike} [c]{code}',
		    '- a\n# b\n1. c',
		    '[W](https://w.lan/a_b?x=1&y=2) https://bare.lan/x_y [D](%URL%) **[E](https://e.lan)**',
		    '**%NAME%**: %GROUP%\n%FACTS%\n{{if .Group}}x{{end}}',
		    '\\*a\\* \\[b\\] a_b <c>',
		  ];
		  const { chatText } = await import(document.querySelector('script[type=module]').src.replace(/[^/]*$/, 'mailtext.js'));
		  const wrong = [];
		  for (const text of texts) {
		    const answer = await fetch('/api/channels/preview', { method: 'POST', headers: { 'Content-Type': 'application/json' },
		      body: JSON.stringify({ name: 'm', type: 'telegram', event: 'down', edit: true, config: { text_format: 'rich', body_template_down: text } }) });
		    const box = document.createElement('div');
		    box.dataset.region = 'body';
		    box.innerHTML = (await answer.json()).html;
		    document.body.append(box);
		    const back = chatText(box);
		    if (back !== text) wrong.push(JSON.stringify([text, back]));
		    box.remove();
		  }
		  window.chatTexts = wrong.join('\n') || 'fine';
		})().catch(err => { window.chatTexts = String(err); })`))
	}); err != nil {
		t.Fatalf("could not start the round trip: %v", err)
	}
	eventually(t, ctx, `!!window.chatTexts`, "the round trip did not end", dir, "chat-texts", 20*time.Second)
	if got := read[string](t, ctx, `window.chatTexts`, "the round trip"); got != "fine" {
		t.Errorf("texts changed on their way through the editor:\n%s", got)
	}
}

// The ready-made texts are there for a chat and for a mail. Every message has its own, and
// choosing one for a message leaves all others as they are.
func TestMessageSamples(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	do := func(what, script string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](script))
		}); err != nil {
			capture(t, ctx, dir, "message-samples")
			t.Fatalf("could not %s: %v", what, err)
		}
	}
	do("open the alerts", `location.hash = '#/channels'`)
	eventually(t, ctx, `!!document.querySelector('#new-channel')?.offsetParent`, "there is no button for a new channel", dir, "message-samples", 10*time.Second)
	do("open the form", `document.querySelector('#new-channel').click()`)
	eventually(t, ctx, `!!document.querySelector('#channel-type')`, "the form did not open", dir, "message-samples", 10*time.Second)

	for _, tc := range []struct{ typ, body string }{
		{"telegram", "Type: [%TYPE%]{code}"},
		{"email", "Type: %TYPE%"}, // which has no fixed width
	} {
		do("choose "+tc.typ, `(() => {
		  const select = document.querySelector('#channel-type');
		  select.value = '`+tc.typ+`';
		  select.dispatchEvent(new Event('change'));
		})()`)
		eventually(t, ctx, `!!document.querySelector('#mail-open')`, "there is no button for the editor", dir, "message-samples", 10*time.Second)
		do("open the editor", `document.querySelector('#mail-open').click()`)
		eventually(t, ctx, `!!document.querySelector('[data-tab=samples]')`, "there is no tab for the samples", dir, "message-samples", 10*time.Second)
		do("open the samples", `document.querySelector('[data-tab=samples]').click()`)
		eventually(t, ctx, `[...document.querySelectorAll('.sample-text')].filter(e => e.textContent.includes('NAS')).length === 5`,
			"the five samples do not show the message", dir, "message-samples-"+tc.typ, 10*time.Second)
		do("use one for this message", `document.querySelector('[data-sample=short]').click()`)
		eventually(t, ctx, `document.querySelector('[data-sample=short]').getAttribute('aria-checked') === 'true'`,
			"the sample is not marked as chosen", dir, "message-samples-"+tc.typ, 5*time.Second)
		do("go to the recovery", `(() => {
		  const select = document.querySelector('#mail-event');
		  select.value = 'up';
		  select.dispatchEvent(new Event('change', { bubbles: true }));
		})()`)
		do("use another one there", `document.querySelector('[data-sample=technical]').click()`)
		eventually(t, ctx, `[...document.querySelectorAll('#mail-event option')].map(o => /\((.*)\)/.exec(o.textContent)?.[1] || '').join() === 'Short,Technical,,,,,'`,
			"the messages do not have a template each", dir, "message-samples-"+tc.typ, 5*time.Second)
		got := read[string](t, ctx, `(() => {
		  document.querySelector('#mail-save').click();
		  const v = n => (document.querySelector('#modal [name=cfg_' + n + ']') || {}).value || '';
		  return [v('text_format'), v('title_template_down'), v('title_template_up'), v('body_template_up').split('\n')[0], v('title_template_report')].join('#');
		})()`, "the settings the editor handed back")
		if want := "rich#🔴 %NAME% is down#UP | %NAME%#" + tc.body + "#"; got != want {
			t.Errorf("%s: the form got %q, want %q", tc.typ, got, want)
		}
	}
}
