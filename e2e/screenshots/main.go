// Command screenshots takes the documentation's pictures of the dashboard.
//
// Every screenshot in probeglass-docs/static/img comes from here, so a release
// that changes how the dashboard looks can retake all of them in one go rather
// than by hand, one window at a time:
//
//	cd e2e && go run ./screenshots -out ../../probeglass-docs/static/img
//
// It builds the program, fills a throwaway data directory with the demo
// sensors and a week of history, starts the daemon on a free loopback port,
// walks through first-run setup with a password it generates and never prints,
// and then visits each view in a headless Chrome at 1600 pixels wide.
//
// Pass -only with a comma-separated list of names to retake a few.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

const width = 1600

type shot struct {
	name   string
	height int64
	// prepare brings the page to the state the picture shows.
	prepare func(ctx context.Context) error
}

func main() {
	out := flag.String("out", "../../probeglass-docs/static/img", "where the PNG files are written")
	only := flag.String("only", "", "comma-separated shot names to take (default: all)")
	theme := flag.String("theme", "dark", "colour scheme the browser reports: dark or light")
	flag.Parse()

	if err := run(*out, *only, *theme); err != nil {
		fmt.Fprintln(os.Stderr, "screenshots:", err)
		os.Exit(1)
	}
}

func run(out, only, theme string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	bg := context.Background()
	work, err := os.MkdirTemp("", "probeglass-shots-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	bin := filepath.Join(work, "probeglass")
	build := exec.CommandContext(bg, "go", "build", "-o", bin, "./cmd/probeglass")
	build.Dir = ".."
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	data := filepath.Join(work, "data")
	seed := exec.CommandContext(bg, bin, "seed", "--demo", "--days", "7", "--data", data)
	seed.Stdout, seed.Stderr = os.Stderr, os.Stderr
	if err := seed.Run(); err != nil {
		return fmt.Errorf("seed: %w", err)
	}

	port, err := freePort(bg)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	daemon := exec.CommandContext(bg, bin, "serve", "--listen", fmt.Sprintf("127.0.0.1:%d", port), "--data", data)
	if err := daemon.Start(); err != nil {
		return err
	}
	defer func() { _ = daemon.Process.Kill(); _, _ = daemon.Process.Wait() }()
	if err := waitHealthy(bg, base); err != nil {
		return err
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.WindowSize(width, 1000),
		chromedp.Flag("hide-scrollbars", true),
	)
	if path := chromePath(); path != "" {
		opts = append(opts, chromedp.ExecPath(path))
	}
	actx, cancel := chromedp.NewExecAllocator(bg, opts...)
	defer cancel()
	ctx, cancel := chromedp.NewContext(actx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	scheme := "dark"
	if theme == "light" {
		scheme = "light"
	}
	if err := chromedp.Do(ctx, chromedp.Navigate("about:blank")); err != nil {
		return err
	}
	if _, err := chromedp.Call(ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
		Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}}, //nolint:misspell // the CSS media feature's name
	}); err != nil {
		return err
	}

	pass := make([]byte, 12)
	_, _ = rand.Read(pass)
	password := hex.EncodeToString(pass)

	want := map[string]bool{}
	for _, n := range strings.Split(only, ",") {
		if n = strings.TrimSpace(n); n != "" {
			want[n] = true
		}
	}
	take := func(s shot) error {
		// The first three shots sign in, so they always run; with -only they are
		// just not saved.
		save := len(want) == 0 || want[s.name]
		if !save && s.name != "setup" && s.name != "tour" && s.name != "dashboard" {
			return nil
		}
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(width, s.height)); err != nil {
			return err
		}
		if s.prepare != nil {
			sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			err := s.prepare(sctx)
			cancel()
			if err != nil {
				return fmt.Errorf("%s: %w", s.name, err)
			}
		}
		// Let transitions and the charts settle before the picture is taken.
		time.Sleep(700 * time.Millisecond)
		if !save {
			return nil
		}
		// Park the pointer in a corner so no card shows its hover toolbar.
		if _, err := chromedp.Call(ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMouseMoved, X: 2, Y: float64(s.height - 2),
		}); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
		buf, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		file := filepath.Join(out, s.name+".png")
		if err := os.WriteFile(file, buf, 0o600); err != nil {
			return err
		}
		fmt.Printf("  %-28s %5d KB\n", s.name+".png", len(buf)/1024)
		return nil
	}

	var failed []string
	for _, s := range shots(base, password) {
		if err := take(s); err != nil {
			fmt.Fprintln(os.Stderr, "  skipped:", err)
			failed = append(failed, s.name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d shot(s) failed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// js runs an expression and ignores its value.
func js(expr string) A {
	return chromedp.Evaluate[chromedp.Void](expr)
}

// until polls an expression until it is truthy.
func until(expr string) A {
	return chromedp.Poll[chromedp.Void](expr, chromedp.WithPollingTimeout(20*time.Second))
}

// route goes to a hash route and waits for the selector to be visible.
func route(hash, ready string) A {
	return tasks(
		js(`document.querySelectorAll('dialog[open]').forEach((d) => d.close())`),
		js(fmt.Sprintf(`location.hash = %q`, hash)),
		chromedp.WaitVisible(ready),
		js(`window.scrollTo(0, 0)`),
	)
}

// panel opens a settings category and scrolls one of its panels to the top.
func panel(category, name string) A {
	return tasks(
		route("#/settings", `#settings-body .settings-tabs [data-category]`),
		until(fmt.Sprintf(`(() => { const b = document.querySelector('#settings-body [data-category=%q]'); if (!b) return false; b.click(); return true; })()`, category)),
		chromedp.WaitVisible(fmt.Sprintf(`#settings-body [data-panel=%q]`, name)),
		js(fmt.Sprintf(`(() => { const p = document.querySelector('#settings-body [data-panel=%q]'); window.scrollTo(0, p.getBoundingClientRect().top + window.scrollY - 96); })()`, name)),
	)
}

// layout switches the dashboard's layout.
func layout(name, ready string) A {
	return tasks(
		route("#/dashboard", `#summary .verdict-card`),
		chromedp.Click(fmt.Sprintf(`#layout-switcher [data-layout=%q]`, name)),
		chromedp.WaitVisible(ready),
		js(`window.scrollTo(0, 0)`),
	)
}

// A is one browser step that returns nothing.
type A = chromedp.Action[chromedp.Void]

// tasks runs steps one after another as a single step.
func tasks(steps ...A) A {
	return func(ctx context.Context, t *chromedp.Target) (chromedp.Void, error) {
		for _, s := range steps {
			if _, err := s(ctx, t); err != nil {
				return chromedp.Void{}, err
			}
		}
		return chromedp.Void{}, nil
	}
}

func do(steps ...A) func(context.Context) error {
	return func(ctx context.Context) error { return chromedp.Do(ctx, steps...) }
}

func shots(base, password string) []shot {
	return []shot{
		{"setup", 1000, do(
			chromedp.Navigate(base+"/"),
			chromedp.WaitVisible(`#auth-password`),
			chromedp.SendKeys(`#auth-username`, "admin"),
		)},
		{"tour", 1000, do(
			chromedp.SendKeys(`#auth-password`, password),
			chromedp.SendKeys(`#auth-confirm`, password),
			chromedp.Click(`#auth-submit`),
			chromedp.WaitVisible(`#auth-mode-step`),
			chromedp.Click(`input[name="ui-mode"][value="advanced"]`),
			chromedp.Click(`#auth-submit`),
			chromedp.WaitVisible(`.tour-card`),
		)},
		{"dashboard", 1000, do(
			chromedp.Click(`.tour-card [data-tour="skip"]`),
			chromedp.WaitNotPresent(`.tour-card`),
			route("#/dashboard", `#summary .verdict-card`),
		)},
		{"widgets", 1000, do(route("#/dashboard", `#summary .verdict-card`))},
		themeShot("light"),
		themeShot("dark"),
		themeShot("black"),
		themeShot("forest"),
		{"widgets-edit", 1000, do(
			js(`if (window.__pgTheme) document.documentElement.dataset.theme = window.__pgTheme`),
			route("#/dashboard", `#summary .verdict-card`),
			chromedp.Click(`#widgets-tools [data-widget-edit]`),
			chromedp.WaitVisible(`#widgets-tools [data-widget-pick]`),
		)},
		{"widgets-picker", 1000, do(
			chromedp.Click(`#widgets-tools [data-widget-pick]`),
			chromedp.WaitVisible(`#widget-picker`),
		)},
		{"dependencies-cards", 2400, do(
			js(`document.querySelectorAll('dialog[open]').forEach((d) => d.close())`),
			js(`document.querySelector('#widgets-tools [data-widget-edit]')?.click()`),
			route("#/dashboard", `#groups .card`),
			js(`(() => { const g = document.querySelector('#groups'); window.scrollTo(0, g.getBoundingClientRect().top + window.scrollY - 96); })()`),
		)},
		{"maintenance-cards", 620, do(
			route("#/dashboard", `#groups .card`),
			js(`(() => { const c = document.querySelector('#groups .card.is-maint, #groups .card[data-status="maint"], #groups .card .pill.st-maint')?.closest('.group, section') || document.querySelector('#groups'); window.scrollTo(0, c.getBoundingClientRect().top + window.scrollY - 96); })()`),
		)},
		{"detail", 1000, do(
			route("#/dashboard", `#groups .card`),
			js(`document.querySelector('#groups .card .card-name, #groups .card')?.click()`),
			chromedp.WaitVisible(`#detail`),
		)},
		{"dashboard-tree", 900, do(layout("tree", `.site-node`))},
		{"dashboard-wall", 900, do(layout("wall", `.tile`))},
		{"dashboard-map", 900, do(layout("map", `#map-host .map-canvas`))},
		{"dashboard-map-provinces", 900, func(ctx context.Context) error {
			if err := chromedp.Do(ctx, layout("map", `#map-host .map-canvas`)); err != nil {
				return err
			}
			for i := 0; i < 3; i++ {
				if err := chromedp.Do(ctx, js(`(() => { const c = document.querySelector('#map-host .map-canvas'); const r = c.querySelector('.site-marker[data-site="Homelab"]').getBoundingClientRect(); c.dispatchEvent(new WheelEvent('wheel', { deltaY: -300, clientX: r.left + r.width / 2, clientY: r.top + r.height / 2, bubbles: true, cancelable: true })); })()`)); err != nil {
					return err
				}
				time.Sleep(400 * time.Millisecond)
			}
			return chromedp.Do(ctx, chromedp.Sleep(800*time.Millisecond))
		}},
		{"incidents", 1000, do(route("#/incidents", `#view-incidents`))},
		{"alerts", 1000, do(route("#/channels", `#view-channels`))},
		{"channel-telegram", 1000, do(
			route("#/channels", `#new-channel`),
			chromedp.Click(`#new-channel`),
			until(`!!document.querySelector('dialog[open]')`),
			js(`(() => {
			  const select = document.querySelector('#channel-type');
			  select.value = 'telegram';
			  select.dispatchEvent(new Event('change'));
			})()`),
			until(`!!document.querySelector('#telegram-connect')`),
		)},
		{"sensor-form", 1000, do(
			layout("grid", `#groups .card`),
			js(`document.querySelector('#groups [data-action="edit"]:not([disabled])').click()`),
			chromedp.WaitVisible(`#modal`),
		)},
		{"icon-picker", 1000, do(
			js(`document.querySelector('#modal [data-icon-open]').click()`),
			until(`!!document.querySelector('#modal .icon-panel:not([hidden]), #modal [data-icon-panel]:not([hidden]), .icon-popover, .icon-panel')`),
		)},
		{"sensor-parent-picker", 1000, do(
			js(`document.body.click()`),
			js(`document.querySelector('#modal [data-pick-field="parent"] [data-pick-open]').click()`),
			until(`!!document.querySelector('#modal [data-pick-field="parent"] .pick-panel:not([hidden])')`),
		)},
		{"sensor-type-picker", 1000, do(
			js(`document.querySelectorAll('dialog[open]').forEach((d) => d.close())`),
			js(`document.querySelector('#new-sensor').click()`),
			until(`!!document.querySelector('#modal [data-catalog-open]')`),
			js(`document.querySelector('#modal [data-catalog-open]').click()`),
			chromedp.WaitVisible(`#modal-catalog`),
		)},
		{"settings-overview", 1000, do(
			route("#/settings", `#settings-body [data-settings-home]`),
			js(`document.querySelector('#settings-body [data-settings-home]').click()`),
			chromedp.WaitVisible(`#settings-body [data-hub]`),
		)},
		{"settings-look", 1000, do(panel("look", "appearance"))},
		{"settings-monitor", 1000, do(panel("monitor", "dashboard"))},
		{"settings-sites", 700, do(panel("monitor", "sites"))},
		{"site-editor", 1000, do(
			js(`document.querySelector('[data-action="site-new"]').click()`),
			chromedp.WaitVisible(`#modal-site [data-place-map] .map-canvas`),
			js(`(() => {
				document.querySelector('#modal-site [name="site_name"]').value = 'Weekend house';
				const q = document.querySelector('#modal-site [data-place-query]');
				q.value = 'Innsbruck';
				q.dispatchEvent(new Event('input', { bubbles: true }));
			})()`),
			until(`!!document.querySelector('#modal-site [data-place-hit]')`),
			js(`document.querySelector('#modal-site [data-place-hit]').click()`),
			chromedp.Sleep(500*time.Millisecond),
		)},
		{"settings-groups", 800, do(panel("monitor", "groups"))},
		{"maintenance-panel", 560, do(panel("monitor", "maintenance"))},
		{"example-data", 700, do(panel("monitor", "examples"))},
		{"settings-status", 1000, do(panel("monitor", "status"))},
		{"two-factor", 1000, do(panel("access", "access"))},
		{"users", 900, do(panel("access", "users"))},
		{"backup-panel", 760, do(panel("backup", "backup"))},
		{"settings-doctor", 1100, do(
			panel("help", "diagnostics"),
			js(`document.querySelector('#settings-body [data-action="doctor-run"]').click()`),
			until(`!!document.querySelector('#doctor-result .findings')`),
		)},
		{"settings-about", 700, do(panel("help", "about"))},
		// Not "user-menu": that picture still belongs to the 0.7.0 pages, where the
		// menu also held Settings.
		{"account-menu", 900, do(
			route("#/dashboard", `#summary .verdict-card`),
			chromedp.Click(`#user-menu-toggle`),
			until(`!!document.querySelector('.user-menu:not([hidden])')`),
		)},
		{"login", 1000, do(
			js(`document.body.click()`),
			js(`(async () => { const c = document.cookie.match(/csrf[^=]*=([^;]+)/); await fetch('/api/logout', { method: 'POST', headers: { 'X-CSRF-Token': c ? c[1] : '' } }); location.reload(); })()`),
			chromedp.Sleep(1500*time.Millisecond),
			chromedp.WaitVisible(`#auth-password`),
		)},
	}
}

// themeShot draws the dashboard in one theme at half size, for the website's
// strip of themes. The theme is only set on the page, not stored.
func themeShot(theme string) shot {
	return shot{"theme-" + theme, 1000, do(
		chromedp.EmulateViewport(width, 1000, chromedp.EmulateScale(0.5)),
		layout("grid", `#groups .card`),
		js(fmt.Sprintf(`window.__pgTheme ??= document.documentElement.dataset.theme; document.documentElement.dataset.theme = %q`, theme)),
		chromedp.Sleep(300*time.Millisecond),
	)}
}

func waitHealthy(ctx context.Context, base string) error {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
		if err != nil {
			return err
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the daemon did not become healthy")
}

func freePort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("not a TCP address")
	}
	return addr.Port, nil
}

func chromePath() string {
	if p := os.Getenv("CHROME"); p != "" {
		return p
	}
	if runtime.GOOS == "darwin" {
		p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
