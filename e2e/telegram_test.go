// Package e2e — connecting a Telegram bot: from the pasted token to a filled-in chat
// ID, without the person ever seeing where that number comes from.
//
// Telegram itself is played by a stand-in for fetch: what the server makes of
// Telegram's answers is held by the tests in internal/notify.
package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

const fakeTelegram = `(() => {
  const real = window.fetch;
  window.tg = { chats: [], sent: null };
  window.fetch = (path, options) => {
    const answer = (body, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }));
    if (path === '/api/channels/telegram/connect') {
      if (JSON.parse(options.body).bot_token !== '1:good') return answer({ error: 'no' }, 400);
      return answer({ bot: { name: 'Lab', username: 'lab_bot' }, code: 'C', qr: 'data:,',
        chat_link: 'https://t.me/lab_bot?start=C', group_link: 'https://t.me/lab_bot?startgroup=C' });
    }
    if (path === '/api/channels/telegram/chats') return answer({ chats: window.tg.chats });
    if (path === '/api/channels/test') { window.tg.sent = JSON.parse(options.body); return answer({ ok: true }); }
    return real(path, options);
  };
})()`

func TestTelegramConnect(t *testing.T) {
	browser := findBrowser(t)
	bin := buildBinary(t)
	base := startServer(t, bin)

	ctx, done := openBrowser(t, browser)
	defer done()
	dir := artifactsDir(t)

	firstRun(t, ctx, base, dir)

	run := func(what, script string) {
		t.Helper()
		if err := withTimeout(ctx, func(tctx context.Context) error {
			return chromedp.Do(tctx, chromedp.Evaluate[chromedp.Void](script))
		}); err != nil {
			capture(t, ctx, dir, "telegram")
			t.Fatalf("could not %s: %v", what, err)
		}
	}
	token := func(value string) string {
		return `(() => {
		  const box = document.querySelector('[name=cfg_bot_token]');
		  box.value = '` + value + `';
		  box.dispatchEvent(new Event('input', { bubbles: true }));
		  document.querySelector('[data-tg=connect]').click();
		})()`
	}

	run("stand in for Telegram", fakeTelegram)
	if err := withTimeout(ctx, func(tctx context.Context) error {
		return chromedp.Do(tctx,
			chromedp.Evaluate[chromedp.Void](`location.hash = '#/channels'`),
			chromedp.WaitVisible(`#new-channel`),
			chromedp.Click(`#new-channel`),
			chromedp.WaitVisible(`#channel-type`),
			chromedp.Evaluate[chromedp.Void](`(() => {
			  const select = document.querySelector('#channel-type');
			  select.value = 'telegram';
			  select.dispatchEvent(new Event('change'));
			})()`),
			chromedp.WaitVisible(`#telegram-connect`),
		)
	}); err != nil {
		capture(t, ctx, dir, "telegram-dialog")
		t.Fatalf("could not open the Telegram form: %v", err)
	}

	run("try a wrong token", token("1:bad"))
	eventually(t, ctx, `document.querySelector('#telegram-connect .form-error').textContent !== ''`,
		"a wrong token is not reported", dir, "telegram-bad-token", 5*time.Second)

	run("connect", token("1:good"))
	eventually(t, ctx, `document.querySelector('.tg-links a')?.href === 'https://t.me/lab_bot?start=C'`,
		"the link to the bot does not appear", dir, "telegram-link", 5*time.Second)

	// The chat appears by itself, and its name is text whatever is in it.
	run("tap Start", `window.tg.chats = [
	  { id: '42', type: 'private', title: '<b>Me</b>', matched: true },
	  { id: '-9', thread_id: '5', type: 'supergroup', title: 'Lab', topic: 'Alerts', matched: false }]`)
	eventually(t, ctx, `document.querySelector('.tg-chats .is-matched strong')?.textContent === '<b>Me</b>'`,
		"the chat does not appear", dir, "telegram-chat", 10*time.Second)

	run("confirm the group", `document.querySelector('[data-tg="1"]').click()`)
	eventually(t, ctx, `(() => {
	  const { config, name } = window.tg.sent || { config: {} };
	  return config.chat_id === '-9' && config.thread_id === '5' && config.bot_token === '1:good' && name === 'Telegram · Lab › Alerts';
	})()`, "confirming a chat does not send the test message to it", dir, "telegram-confirm", 5*time.Second)
}
