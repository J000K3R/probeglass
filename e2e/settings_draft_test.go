package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// The page asks the server for everything once a minute, and again whenever the tab
// comes back into view, and the settings page is rebuilt as a whole when it does. A
// passphrase that took longer than that to type used to be gone.
//
// Coming back into view is the trigger used here, because it is the same chain
// without the minute of waiting.
func TestARefreshLeavesAnUnsavedSettingAlone(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			openSettingsCategory("backup"),
			chromedp.WaitVisible(`#backup-pass`),
			// The page is drawn once more when the data for it has arrived. Typing
			// starts after that, as it does for a person.
			chromedp.Sleep(2*time.Second),
		)
	}); err != nil {
		capture(t, ctx, dir, "settings-draft-panel")
		t.Fatalf("the settings page never offered the backup panel: %v", err)
	}

	// Counts the refreshes that have come back, and marks the page, so that the test
	// can tell a page left alone from one rebuilt with the same words in it.
	const watch = `(() => {
	  document.querySelector('#backup-pass').dataset.mark = '1';
	  if (window.__refreshed !== undefined) return;
	  window.__refreshed = 0;
	  const real = window.fetch;
	  window.fetch = async (...args) => {
	    const response = await real(...args);
	    if (String(args[0]?.url || args[0]).endsWith('/api/settings')) setTimeout(() => { window.__refreshed += 1; }, 300);
	    return response;
	  };
	})()`
	refresh := func(what string) {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](
			`window.__refreshed = 0; document.dispatchEvent(new Event('visibilitychange'))`)); err != nil {
			t.Fatal(err)
		}
		eventually(t, ctx, `window.__refreshed > 0`, "no refresh ran "+what, dir, "settings-draft-refresh", 20*time.Second)
	}
	const kept = `document.querySelector('#backup-pass').dataset.mark === '1'`

	if err := chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](watch),
		chromedp.SendKeys(`#backup-pass`, "a passphrase in the making"),
	); err != nil {
		t.Fatal(err)
	}
	refresh("while the cursor was in the field")
	if !read[bool](t, ctx, kept+` && document.activeElement?.id === 'backup-pass'`, "the field being typed in") {
		t.Errorf("a refresh rebuilt the settings page under the cursor")
	}

	// Leaving the field does not make it saved.
	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`document.activeElement.blur()`)); err != nil {
		t.Fatal(err)
	}
	refresh("after the field was left")
	if got := read[string](t, ctx, `document.querySelector('#backup-pass').value`, "the passphrase"); got != "a passphrase in the making" {
		t.Errorf("after a refresh the field holds %q, want what was typed", got)
	}

	// Going away and coming back is a fresh page, and one nobody is writing in
	// follows the refresh again.
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/dashboard'`),
			chromedp.Sleep(500*time.Millisecond),
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			chromedp.Sleep(2*time.Second),
			chromedp.Evaluate[chromedp.Void](watch),
		)
	}); err != nil {
		t.Fatal(err)
	}
	refresh("on a page nobody is writing in")
	eventually(t, ctx, `!(`+kept+`)`, "an unused settings page no longer follows the refresh", dir, "settings-draft-stale", 10*time.Second)
}
