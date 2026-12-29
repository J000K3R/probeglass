// Package e2e — the mail editor: that what is chosen there reaches the preview and
// comes back into the channel form, which is where it would silently get lost.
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
			chromedp.WaitVisible(`#mail-title`),
		)
	}); err != nil {
		capture(t, ctx, dir, "mail-editor")
		t.Fatalf("could not open the mail editor: %v", err)
	}

	eventually(t, ctx,
		`[...document.querySelectorAll('.mail-thumb iframe')].length > 1 &&
		 [...document.querySelectorAll('.mail-thumb iframe')].every(f => f.srcdoc.includes('<html'))`,
		"not every template shows its small preview", dir, "mail-editor-gallery", 10*time.Second)

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](`(() => {
		  document.querySelector('[data-template=poster]').click();
		  const title = document.querySelector('#mail-title');
		  title.focus();
		  title.value = 'Look at ';
		  title.setSelectionRange(8, 8);
		  document.querySelector('#mail-vars [data-insert="%NAME%"]').click();
		  const body = document.querySelector('#mail-body');
		  body.value = 'Own **words**';
		  body.dispatchEvent(new Event('input', { bubbles: true }));
		})()`))
	}); err != nil {
		t.Fatalf("could not write a message in the editor: %v", err)
	}
	eventually(t, ctx,
		`/^Look at .+/.test(document.querySelector('#mail-subject').textContent) &&
		 !document.querySelector('#mail-subject').textContent.includes('%') &&
		 />words<\/(strong|b)>/.test(document.querySelector('#mail-page').srcdoc)`,
		"the preview does not show what was written", dir, "mail-editor-preview", 10*time.Second)

	got := read[string](t, ctx, `(() => {
	  document.querySelector('#mail-save').click();
	  const v = n => (document.querySelector('#modal [name=cfg_' + n + ']') || {}).value;
	  return [v('mail_template'), v('title_template_down'), v('body_template_down')].join('|');
	})()`, "the settings the editor handed back")
	if want := "poster|Look at %NAME%|Own **words**"; got != want {
		capture(t, ctx, dir, "mail-editor-applied")
		t.Errorf("the channel form got %q from the editor, want %q", got, want)
	}
}
