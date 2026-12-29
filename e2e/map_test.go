package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestTheMapSurvivesAFullHouse is the map as a real homelab fills it: thirty sensors in
// one house, two servers in one data centre, and one sensor nobody gave a place.
//
// Each of those used to go wrong quietly. The list on a pin ran off the window with no
// way to scroll it, the two servers were drawn on the same spot so that one hid the
// other, and the sensor without a place was simply not there — under a map that looked
// complete.
func TestTheMapSurvivesAFullHouse(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	startFromAnEmptyDashboard(t, ctx, dir, "Nowhere")

	codes := readAsync[[]int](t, ctx, `(async () => {
  const send = async (path, body) => (await fetch(path, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  })).status;
  const codes = [
    await send('/api/sites', { name: 'House', kind: 'local', lat: 48.1372, lon: 11.5756 }),
    await send('/api/sites', { name: 'Rack A', kind: 'external', lat: 50.1109, lon: 8.6821 }),
    await send('/api/sites', { name: 'Rack B', kind: 'external', lat: 50.1109, lon: 8.6821 }),
  ];
  const sensor = (name, site, target) => send('/api/sensors',
    { name, site, type: 'http', target, interval: 60, timeout: 5, retries: 0 });
  for (let i = 10; i < 40; i++) codes.push(await sensor('Service ' + i, 'House', location.origin + '/healthz'));
  codes.push(await sensor('Zz broken', 'House', 'http://127.0.0.1:9/'));
  codes.push(await sensor('Web', 'Rack A', location.origin + '/healthz'));
  codes.push(await sensor('Mail', 'Rack B', location.origin + '/healthz'));
  return codes.filter((c) => c !== 201);
})()`, "the places and sensors this test needs")
	if len(codes) != 0 {
		t.Fatalf("%d of the requests that set this test up were refused: %v", len(codes), codes)
	}
	eventually(t, ctx, `fetch('/api/summary').then(r => r.json()).then(d =>
  d.sensors.filter(s => s.status === 'up').length >= 32 &&
  d.sensors.some(s => s.name === 'Zz broken' && s.status === 'down'))`,
		"the sensors never settled", dir, "house-not-settled", 40*time.Second)
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, chromedp.Reload(), chromedp.WaitVisible(`#app`))
	}); err != nil {
		t.Fatalf("could not reload the dashboard: %v", err)
	}
	clickLayout(t, ctx, dir, "map", `.map-canvas`)

	// Two pins for three places: the two racks share one, and it says so.
	eventually(t, ctx, `document.querySelectorAll('#map-host .site-marker').length === 2`,
		"two places on one spot are not drawn as one pin", dir, "pins-not-grouped", 15*time.Second)
	if got := read[string](t, ctx, `document.querySelector('#map-host .site-marker.is-group').getAttribute('aria-label')`,
		"what the shared pin is called"); !strings.Contains(got, "Rack A") || !strings.Contains(got, "Rack B") {
		t.Errorf("the pin standing for two places is announced as %q; both have to be in it", got)
	}
	if got := read[string](t, ctx, `document.querySelector('#map-host .site-marker[data-site="House"] .site-marker-badge').textContent`,
		"the number on the house"); got != "1" {
		t.Errorf("the house has one sensor down and its pin says %q", got)
	}

	// The list: inside the window, scrollable, and the broken one first although its
	// name sorts last.
	type list struct {
		First   string `json:"first"`
		Count   int    `json:"count"`
		Inside  bool   `json:"inside"`
		Scrolls bool   `json:"scrolls"`
	}
	got := read[list](t, ctx, `(() => {
  document.querySelector('#map-host .site-marker[data-site="House"]').click();
  const pop = document.querySelector('.map-pop');
  const box = pop.getBoundingClientRect();
  const rows = pop.querySelectorAll('[data-sensor]');
  const inner = pop.querySelector('.map-pop-list');
  return {
    first: rows[0].querySelector('.map-pop-name').textContent,
    count: rows.length,
    inside: box.top >= 0 && box.bottom <= innerHeight && box.left >= 0 && box.right <= innerWidth,
    scrolls: inner.scrollHeight > inner.clientHeight,
  };
})()`, "the list on the house")
	if got.First != "Zz broken" || got.Count != 31 || !got.Inside || !got.Scrolls {
		capture(t, ctx, dir, "house-list")
		t.Errorf("the list on a pin with 31 sensors is %+v; it has to hold all of them, start with "+
			"the one that is down, stay inside the window and scroll", got)
	}

	eventually(t, ctx, `(() => { const n = document.querySelector('.map-unplaced');
  return !!n && !n.hidden && n.textContent.includes('1 sensor is not on the map'); })()`,
		"a sensor without a place is not mentioned under the map", dir, "missing-not-said", 5*time.Second)
}

// TestAPlaceIsChosenOnTheMap finds a town by name, moves the pin by pressing the map and
// saves what that wrote into the two number fields.
//
// The name is typed in German on purpose: the list carries "Vienna", and "Wien" finding
// nothing would look like a fault. Enter is pressed on purpose as well, because in a
// form it saves, and here it has to mean "this one".
func TestAPlaceIsChosenOnTheMap(t *testing.T) {
	browser := findBrowser(t)
	base := startServer(t, buildBinary(t))
	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/settings'`),
			openSettingsCategory("monitor"),
			chromedp.WaitVisible(`#sites-panel`),
			chromedp.Click(`[data-action="site-new"]`),
			chromedp.WaitVisible(`#modal-site [data-place-map] .map-canvas`),
			chromedp.SetValue(`#modal-site input[name="site_name"]`, "Flat"),
			chromedp.SendKeys(`#modal-site [data-place-query]`, "wien"),
			chromedp.WaitVisible(`#modal-site [data-place-hit]`),
			chromedp.SendKeys(`#modal-site [data-place-query]`, "\r"),
		)
	}); err != nil {
		capture(t, ctx, dir, "place-search")
		t.Fatalf("could not search for a place: %v", err)
	}

	coords := `(() => { const f = document.querySelector('#site-form').elements;
  return [Number(f.lat.value), Number(f.lon.value)]; })()`
	at := read[[2]float64](t, ctx, coords, "the coordinates after the search")
	if at[0] < 48.1 || at[0] > 48.3 || at[1] < 16.2 || at[1] > 16.5 {
		capture(t, ctx, dir, "place-not-found")
		t.Fatalf("searching for Wien put the site at %v", at)
	}
	if readAsync[bool](t, ctx, `fetch('/api/sites').then(r => r.json()).then(d => d.sites.some(s => s.name === 'Flat'))`,
		"whether the site is saved already") {
		t.Fatal("Enter in the place search saved the form")
	}

	// A press north-east of the middle, which is where the pin is after a search.
	spot := read[[2]float64](t, ctx, `(() => {
  const c = document.querySelector('[data-place-map]');
  c.scrollIntoView({ block: 'center' });
  const r = c.getBoundingClientRect();
  return [r.left + r.width / 2 + 80, r.top + r.height / 2 - 50];
})()`, "where to press")
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, chromedp.MouseClickXY(spot[0], spot[1]))
	}); err != nil {
		t.Fatalf("could not press the map: %v", err)
	}
	moved := read[[2]float64](t, ctx, coords, "the coordinates after the press")
	if moved[0] <= at[0] || moved[1] <= at[1] {
		capture(t, ctx, dir, "press-did-not-move")
		t.Errorf("a press north-east of the pin moved it from %v to %v", at, moved)
	}
	pin := read[[2]float64](t, ctx, `(() => {
  const r = document.querySelector('[data-place-map] .site-marker').getBoundingClientRect();
  return [r.left + r.width / 2, r.top + r.height / 2];
})()`, "where the pin is")
	if dx, dy := pin[0]-spot[0], pin[1]-spot[1]; dx*dx+dy*dy > 4 {
		t.Errorf("the map was pressed at %v and the pin is at %v", spot, pin)
	}

	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx, chromedp.Click(`#site-save`), dialogClosed(`#modal-site`))
	}); err != nil {
		capture(t, ctx, dir, "place-not-saved")
		t.Fatalf("could not save the site: %v", err)
	}
	saved := readAsync[[]float64](t, ctx, `fetch('/api/sites').then(r => r.json()).then(d =>
  d.sites.filter(s => s.name === 'Flat').flatMap(s => [s.lat, s.lon]))`, "the saved site")
	if len(saved) != 2 || saved[0] != moved[0] || saved[1] != moved[1] {
		t.Errorf("the site was saved at %v and the pin was at %v", saved, moved)
	}
}
