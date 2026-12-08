package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// A fresh installation starts empty: the dashboard shows the way to the first
// sensor and to the live demo, and nothing in it was invented. Installations
// that still carry the sample data an older version wrote can remove it from
// Settings, and the panel that offers that goes away together with the data.

// exampleCards reads the dashboard, not the API: the badge is what a person
// reads and data-origin is what the stylesheet keys on, and the marking only
// means something while the two agree.
const exampleCards = `(() => {
  const cards = [...document.querySelectorAll('#groups .card')];
  const examples = cards.filter(c => c.dataset.origin === 'example');
  return {
    total: cards.length,
    examples: examples.length,
    marked: examples.filter(c => c.querySelector('.badge-example') !== null).length,
  };
})()`

// markedExamplesReady is the polling predicate for "the cards are on screen and
// every example among them carries its badge".
const markedExamplesReady = `(() => {
  const cards = [...document.querySelectorAll('#groups .card')];
  const examples = cards.filter(c => c.dataset.origin === 'example');
  return examples.length > 0 && examples.every(c => c.querySelector('.badge-example') !== null);
})()`

// noCardsAtAll is the state after the removal, and it is worth being strict
// about: a card left behind would mean the removal took the wrong set.
const noCardsAtAll = `document.querySelectorAll('#groups .card').length === 0`

// exampleCardView is what exampleCards returns.
type exampleCardView struct {
	Total    int `json:"total"`
	Examples int `json:"examples"`
	Marked   int `json:"marked"`
}

// demoURL is where the empty dashboard sends somebody who wants to see a
// filled one first.
const demoURL = "https://j000k3r.github.io/probeglass-website/demo.html"

func TestAFreshInstallationStartsEmpty(t *testing.T) {
	browser := findBrowser(t)
	base := startEmptyServer(t, buildBinary(t))

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.EmulateViewport(1280, 900),
			chromedp.Navigate(base+"/"),
			chromedp.WaitVisible(`#auth-password`),
			chromedp.SendKeys(`#auth-username`, testUser),
			chromedp.SendKeys(`#auth-password`, testPassword),
			chromedp.SendKeys(`#auth-confirm`, testPassword),
			chromedp.Click(`#auth-submit`),
			chromedp.WaitVisible(`#auth-mode-step`),
			chromedp.Click(`input[name="ui-mode"][value="advanced"]`),
			chromedp.Click(`#auth-submit`),
			chromedp.WaitVisible(`#dashboard-empty`),
			chromedp.WaitVisible(`#dashboard-new-sensor`),
			chromedp.WaitVisible(`#dashboard-demo`),
		)
	})
	if err != nil {
		capture(t, ctx, dir, "fresh-not-empty")
		t.Fatalf("a fresh installation did not open on the empty dashboard: %v", err)
	}

	view := read[exampleCardView](t, ctx, exampleCards, "read the cards")
	if view.Total != 0 {
		t.Errorf("a fresh installation shows %d card(s), want none", view.Total)
	}
	href := read[string](t, ctx, `document.querySelector('#dashboard-demo').href`, "read the demo link")
	if href != demoURL {
		t.Errorf("the demo link points at %q, want %q", href, demoURL)
	}
	// The tour has nothing to point at on an empty dashboard and waits.
	if n := read[int](t, ctx, `document.querySelectorAll('.tour-card').length`, "count tour cards"); n != 0 {
		t.Errorf("the tour opened over an empty dashboard")
	}

	// Nothing to remove, so Settings does not offer to remove it.
	err = withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			openSettingsCategory("monitor"),
			chromedp.WaitVisible(`[data-panel="dashboard"]`),
		)
	})
	if err != nil {
		capture(t, ctx, dir, "fresh-settings")
		t.Fatalf("could not open the monitoring settings: %v", err)
	}
	if n := read[int](t, ctx, `document.querySelectorAll('#examples-panel').length`, "look for the example panel"); n != 0 {
		t.Errorf("a fresh installation offers to remove example data it does not have")
	}
}

func TestOldExampleDataCanBeRemoved(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	eventually(t, ctx, markedExamplesReady,
		"the example sensors did not appear marked on the dashboard",
		dir, "examples-not-marked", 20*time.Second)

	before := read[exampleCardView](t, ctx, exampleCards, "read the example cards")
	if before.Examples != 4 || before.Marked != before.Examples {
		t.Errorf("the dashboard shows %d example card(s), %d marked; want four, all marked",
			before.Examples, before.Marked)
	}

	err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			// The removal asks first, with the browser's own confirm box, which
			// cannot be answered from outside without a dialog handler. A person who
			// clicks the button and then OK does exactly this.
			chromedp.Evaluate[chromedp.Void](`window.confirm = () => true`),
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			openSettingsCategory("monitor"),
			chromedp.WaitVisible(`#examples-panel [data-action="drop-examples"]`),
			chromedp.Click(`#examples-panel [data-action="drop-examples"]`),
			// The panel goes together with the data.
			chromedp.WaitNotPresent(`#examples-panel`),
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/'`),
			chromedp.Poll[chromedp.Void](noCardsAtAll, chromedp.WithPollingTimeout(10*time.Second)),
			chromedp.WaitVisible(`#dashboard-empty`),
		)
	})
	if err != nil {
		capture(t, ctx, dir, "examples-not-removed")
		t.Fatalf("the example data did not go: %v", err)
	}
}
