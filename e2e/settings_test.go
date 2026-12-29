// Package e2e — the settings page, one category at a time.
//
// The settings page used to be one long column: every panel under its heading,
// and a rail across the top that jumped between them. It is now five categories
// with a tab each, and only the chosen one is on screen. That change is invisible
// to every API test, because the panels are all still in the document and all
// still carry their values — what a browser can see and nothing else can is that
// choosing a category shows that one and takes the others away.
//
// The second half is the half that is easy to break later. The chosen category is
// remembered in the page rather than on the server, and the page is rebuilt from
// scratch on every poll and every route change. A category that survives the
// click and not the rebuild looks right in a screenshot and wrong in use: you
// pick Backup, read for a minute, and a poll you never saw moves you back to Look.
//
// Run it with:
//
//	cd e2e && go test ./... -run SettingsCategories -v
package e2e

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// settingsGroups is the shape of the page: the five categories, and which panels
// belong to each.
//
// It is a second copy of SETTINGS_GROUPS in app.js, which is deliberate. The
// test's job is to say what the page ought to look like, so reading the answer
// out of the page would make it agree with itself whatever it did. A panel that
// moves to another category is not by itself a bug — it is a change to this list,
// and the failure says so in those words rather than as a missing element.
var settingsGroups = []struct {
	key    string
	panels []string
}{
	{key: "look", panels: []string{"appearance", "map"}},
	{key: "widgets", panels: []string{"widgets"}},
	{key: "monitor", panels: []string{"dashboard", "sites", "groups", "tags", "metrics", "status", "maintenance", "examples"}},
	{key: "access", panels: []string{"access", "users"}},
	{key: "security", panels: []string{"securitycheck", "audit"}},
	{key: "backup", panels: []string{"backup"}},
	{key: "help", panels: []string{"help", "diagnostics", "about"}},
}

// categoryView is the page as a reader sees it: which tabs are offered, which one
// is marked current, and which panels are on screen.
type categoryView struct {
	Tabs     []string `json:"tabs"`     // every tab, in order
	Hidden   []string `json:"hidden"`   // the tabs that are not offered
	Selected []string `json:"selected"` // the current one — one, or none while it is being drawn
	Shown    []string `json:"shown"`    // the panels that are not hidden
	Groups   []string `json:"groups"`   // the group each of those belongs to
}

const readCategories = `(() => {
  const tabs = [...document.querySelectorAll('#settings-body .settings-tabs [data-category]')];
  const panels = [...document.querySelectorAll('#settings-body [data-panel]')];
  const shown = panels.filter((p) => !p.hidden);
  return {
    tabs: tabs.map((t) => t.dataset.category),
    hidden: tabs.filter((t) => t.hidden).map((t) => t.dataset.category),
    selected: tabs
      .filter((t) => !t.hidden && t.getAttribute('aria-selected') === 'true')
      .map((t) => t.dataset.category),
    shown: shown.map((p) => p.dataset.panel),
    groups: shown.map((p) => p.dataset.group),
  };
})()`

// TestSettingsShowsOneCategoryAtATime walks the tabs and checks, at each one,
// that it is the only category with anything on screen — and that the choice is
// still there after the page has been rebuilt underneath it.
func TestSettingsShowsOneCategoryAtATime(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			chromedp.Poll[chromedp.Void](
				`!!document.querySelector('#settings-body .settings-tabs [data-category]')`,
				chromedp.WithPollingTimeout(15*time.Second)),
		)
	}); err != nil {
		capture(t, ctx, dir, "settings-tabs-missing")
		t.Fatalf("the settings page never drew its categories: %v", err)
	}

	// Every category is offered, and exactly one of them is marked current. Two
	// marked tabs would mean the page is showing one category while claiming
	// another, which is worse than showing the wrong one.
	first := read[categoryView](t, ctx, readCategories, "the settings categories")
	if want := groupKeys(); !equal(first.Tabs, want) {
		t.Errorf("the settings page offers the categories %v, want %v.\n"+
			"If a category was added or renamed, this list is what has to be "+
			"updated with it.", first.Tabs, want)
	}
	// A fresh visit has nothing remembered and opens on the overview: no
	// category is current, no panel is on screen, and the tiles are.
	if len(first.Selected) != 0 || len(first.Shown) != 0 {
		t.Errorf("the settings page opens on %v with %v on screen, want the "+
			"overview: no category chosen and no panel shown", first.Selected, first.Shown)
	}
	if !read[bool](t, ctx, `(() => { const h = document.querySelector('#settings-body [data-hub]'); return !!h && !h.hidden; })()`, "the overview") {
		capture(t, ctx, dir, "settings-no-overview")
		t.Errorf("a fresh visit to the settings page does not show the overview")
	}

	// Each category in turn: it is the only one whose panels are on screen, and
	// every panel it owns is among them.
	for _, group := range settingsGroups {
		chooseCategory(t, ctx, dir, group.key)
		view := read[categoryView](t, ctx, readCategories, "the "+group.key+" category")

		if !equal(view.Selected, []string{group.key}) {
			capture(t, ctx, dir, "category-"+group.key)
			t.Errorf("after choosing %q the page marks %v as current", group.key, view.Selected)
		}
		if kinds := distinct(view.Groups); !equal(kinds, []string{group.key}) {
			capture(t, ctx, dir, "category-"+group.key+"-mixed")
			t.Errorf("after choosing %q the panels on screen belong to %v; only one "+
				"category is meant to be shown at a time, and %v is a panel of "+
				"another one", group.key, kinds, view.Shown)
		}
		got := slices.Clone(view.Shown)
		slices.Sort(got)
		want := slices.Clone(group.panels)
		slices.Sort(want)
		if !equal(got, want) {
			capture(t, ctx, dir, "category-"+group.key+"-panels")
			t.Errorf("the %q category shows %v, want %v. A panel that changed "+
				"category is not a failure by itself — it means settingsGroups in "+
				"this test is out of date.", group.key, got, want)
		}
	}

	// --- the choice outlives the page being redrawn --------------------------
	//
	// The page is rebuilt on every poll and on every route change, and the
	// category lives in the page rather than on the server — so the rebuild is
	// where it can be lost. A round trip is the cheap way to force one; waiting
	// for the sixty-second poll would prove the same thing more slowly.
	chooseCategory(t, ctx, dir, "backup")

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/dashboard'`),
			chromedp.WaitVisible(`#view-dashboard`),
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			chromedp.Poll[chromedp.Void](
				`!!document.querySelector('#settings-body .settings-tabs [data-category]')`,
				chromedp.WithPollingTimeout(15*time.Second)),
		)
	}); err != nil {
		capture(t, ctx, dir, "settings-revisit")
		t.Fatalf("could not leave the settings page and come back: %v", err)
	}

	back := read[categoryView](t, ctx, readCategories, "the settings categories again")
	if !equal(back.Selected, []string{"backup"}) {
		capture(t, ctx, dir, "category-lost")
		t.Errorf("after leaving the settings page and returning it is on %v, want "+
			"[backup].\nThe chosen category is remembered in the page and has to "+
			"survive the rebuild that every poll and every route change causes; "+
			"otherwise the page moves the reader back to the first category "+
			"without being asked.", back.Selected)
	}
}

// TestSettingsOverviewFitsAPhone holds the overview to the width of the screen.
// Its quick switches once stood on one line whatever the width, and pushed the
// whole page 73 pixels past the edge of a phone.
func TestSettingsOverviewFitsAPhone(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	for _, width := range []int64{320, 390, 430} {
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx,
				chromedp.EmulateViewport(width, 844),
				chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
				chromedp.Poll[chromedp.Void](
					`!!document.querySelector('.sv-hub .sv-tile') && innerWidth <= 430`,
					chromedp.WithPollingTimeout(15*time.Second)),
			)
		}); err != nil {
			capture(t, ctx, dir, "settings-phone-missing")
			t.Fatalf("the settings overview was never drawn at %d px: %v", width, err)
		}
		over := read[[]string](t, ctx, `[...document.querySelectorAll('.sv-hub, .sv-hub *')]
			.filter((el) => el.getBoundingClientRect().right > document.documentElement.clientWidth + 0.5)
			.map((el) => String(el.className.baseVal ?? el.className) || el.tagName)`,
			"what reaches past the edge")
		if len(over) > 0 {
			capture(t, ctx, dir, "settings-phone-overflow")
			t.Errorf("at %d px these parts of the settings overview reach past the edge of "+
				"the screen: %v", width, over)
		}
	}
}

// chooseCategory presses a category tab, failing the test rather than an
// assertion when the tab cannot be reached at all — a category that is not there
// is a different problem from one that is there and shows the wrong thing. It
// runs the shared tab helper inside a phase deadline of its own, so that a tab
// which never appears reports the category by name instead of timing out against
// whatever ran before it.
func chooseCategory(t *testing.T, ctx context.Context, dir, key string) {
	t.Helper()
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, openSettingsCategory(key))
	}); err != nil {
		capture(t, ctx, dir, "category-"+key+"-unreachable")
		t.Fatalf("the settings page never offered the %q category: %v", key, err)
	}
}

// groupKeys is the categories in the order the page keeps them in.
func groupKeys() []string {
	keys := make([]string, 0, len(settingsGroups))
	for _, group := range settingsGroups {
		keys = append(keys, group.key)
	}
	return keys
}

// distinct returns the values of a list once each, in the order they first
// appear. It is how "which categories are on screen" is turned from one group
// per panel into the list of groups.
func distinct(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// TestGroupsCanBeReorderedByDragging is the mouse path for the order: a row
// dropped before another one is written to every group's sort_order, and both
// the panel and the server list come back in the new order.
//
// The rows are dragged with real DragEvents carrying a DataTransfer, because that
// is what the page listens for; the assertion is on the server's own list as well
// as on the DOM, since a re-render could otherwise show an order nothing stored.
func TestGroupsCanBeReorderedByDragging(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			goTo("#/settings", `!!document.querySelector('#settings-body .settings-tabs [data-category]')`),
			openSettingsCategory("monitor"),
			chromedp.WaitVisible(`#groups-panel tbody tr`),
		)
	}); err != nil {
		capture(t, ctx, dir, "groups-panel-missing")
		t.Fatalf("could not open the groups panel: %v", err)
	}

	// Three groups with no sensors, made with the panel's own button. They start at
	// order 0, which means alphabetical: Drag A, Drag B, Drag C.
	makeGroup := func(name string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx,
				chromedp.WaitVisible(`#groups-panel [data-action="group-new"]`),
				chromedp.Click(`#groups-panel [data-action="group-new"]`),
				chromedp.WaitVisible(`#modal-group input[name="label_name"]`),
				chromedp.SetValue(`#modal-group input[name="label_name"]`, name),
				chromedp.Click(`#group-save`),
				dialogClosed(`#modal-group`),
				chromedp.Poll[chromedp.Void](
					fmt.Sprintf(`!!document.querySelector('#groups-panel tbody tr[data-name=%q]')`, name),
					chromedp.WithPollingTimeout(15*time.Second)),
			)
		}); err != nil {
			capture(t, ctx, dir, "group-not-made")
			t.Fatalf("could not make the group %q: %v", name, err)
		}
	}
	for _, name := range []string{"Drag A", "Drag B", "Drag C"} {
		makeGroup(name)
	}

	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
		const row = (name) => document.querySelector('#groups-panel tbody tr[data-name="' + name + '"]');
		const from = row('Drag C');
		const to = row('Drag A');
		if (!from || !to) return false;
		const dt = new DataTransfer();
		from.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: dt }));
		to.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
		to.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
		from.dispatchEvent(new DragEvent('dragend', { bubbles: true, cancelable: true, dataTransfer: dt }));
		return true;
	})()`)); err != nil {
		t.Fatalf("could not drag the group row: %v", err)
	}

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Poll[chromedp.Void](
				`(() => {
					const names = [...document.querySelectorAll('#groups-panel tbody tr[data-name]')].map((r) => r.dataset.name);
					return names.includes('Drag C') && names.indexOf('Drag C') < names.indexOf('Drag A');
				})()`,
				chromedp.WithPollingTimeout(15*time.Second)),
		)
	}); err != nil {
		capture(t, ctx, dir, "groups-not-reordered")
		t.Fatalf("the dragged row did not move: %v", err)
	}

	order, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](
		`fetch('/api/groups').then((r) => r.json()).then((d) => (d.groups || []).map((g) => g.name))`,
		chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("could not read the group order: %v", err)
	}
	if len(order) < 2 || order[0] != "Drag C" || order[1] != "Drag A" {
		t.Errorf("the server's order starts %v, want Drag C then Drag A", order)
	}

	// The dashboard itself can be dragged too. Two of the new groups need a
	// sensor for their headings to exist there; the example sensors are moved
	// into them through the API, which keeps everything else about them.
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async () => {
		const sensors = await fetch('/api/sensors').then((r) => r.json());
		if (!Array.isArray(sensors) || sensors.length < 2) return false;
		for (const [group, id] of [['Drag A', sensors[0].id], ['Drag B', sensors[1].id]]) {
			const res = await fetch('/api/sensors/' + id, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ group }),
			});
			if (!res.ok) return false;
		}
		return true;
	})()`, chromedp.EvalAwaitPromise)); err != nil {
		t.Fatalf("could not put sensors into the drag groups: %v", err)
	}

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			goTo("#/dashboard", `!!document.querySelector('#groups .group-title')`),
			chromedp.WaitVisible(`#groups [data-group-heading="Drag B"]`),
		)
	}); err != nil {
		capture(t, ctx, dir, "dashboard-headings-missing")
		t.Fatalf("the drag groups did not reach the dashboard: %v", err)
	}

	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
		const heading = (name) => document.querySelector('#groups [data-group-heading="' + name + '"]');
		const from = heading('Drag B');
		const to = heading('Drag A');
		if (!from || !to) return false;
		const dt = new DataTransfer();
		from.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: dt }));
		to.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
		to.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
		from.dispatchEvent(new DragEvent('dragend', { bubbles: true, cancelable: true, dataTransfer: dt }));
		return true;
	})()`)); err != nil {
		t.Fatalf("could not drag the group heading: %v", err)
	}

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Poll[chromedp.Void](
				`(() => {
					const names = [...document.querySelectorAll('#groups [data-group-heading]')].map((h) => h.dataset.groupHeading);
					return names.includes('Drag B') && names.indexOf('Drag B') < names.indexOf('Drag A');
				})()`,
				chromedp.WithPollingTimeout(15*time.Second)),
		)
	}); err != nil {
		capture(t, ctx, dir, "dashboard-heading-not-moved")
		t.Fatalf("the dragged heading did not move: %v", err)
	}

	order, err = chromedp.Run(ctx, chromedp.Evaluate[[]string](
		`fetch('/api/groups').then((r) => r.json()).then((d) => (d.groups || []).map((g) => g.name))`,
		chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("could not read the group order after the dashboard drag: %v", err)
	}
	// Drag C has no sensors, so it is not on the dashboard and stays in front of
	// both; what matters is that Drag B is now before Drag A.
	if slices.Index(order, "Drag B") < 0 || slices.Index(order, "Drag B") > slices.Index(order, "Drag A") {
		t.Errorf("the server's order is %v, want Drag B before Drag A", order)
	}
}
