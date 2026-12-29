// Package e2e — closed dialogs stay out of the document.
//
// Bitwarden's extension looks at every <dialog> in the document each time a form
// changes, and past six looks in five seconds it tells the reader that the page is
// interfering with it. That cannot be tested here without the extension, but what it
// counts can.
package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestOnlyOpenDialogsAreInTheDocument(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	const strays = `document.querySelectorAll('dialog:not([open])').length === 0`
	eventually(t, ctx, strays, "closed dialogs are in the document", dir, "dialogs-start", 5*time.Second)

	// Twice, because the second time is what a dialog that did not come back breaks.
	for range 2 {
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx,
				chromedp.Evaluate[chromedp.Void](`location.hash = '#/channels'`),
				chromedp.WaitVisible(`#new-channel`),
				chromedp.Click(`#new-channel`),
				chromedp.WaitVisible(`#modal #channel-type`),
				chromedp.Evaluate[chromedp.Void](`document.querySelector('#modal-cancel').click()`),
			)
		}); err != nil {
			capture(t, ctx, dir, "dialogs-reopen")
			t.Fatalf("could not open and close the channel form: %v", err)
		}
		eventually(t, ctx, `!document.querySelector('dialog')`,
			"a closed dialog stayed in the document", dir, "dialogs-closed", 5*time.Second)
	}
}

// dialogClosed waits until a dialog is gone. It asks the page rather than chromedp's
// WaitNotPresent, which fails when the node it looks at leaves the document meanwhile,
// and leaving is what a closing dialog does.
func dialogClosed(selector string) chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('`+selector+`[open]')`,
		chromedp.WithPollingTimeout(10*time.Second))
}
