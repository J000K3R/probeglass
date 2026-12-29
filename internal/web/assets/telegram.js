/**
 * Connecting a Telegram bot without anybody having to know what a chat ID is.
 *
 * The person pastes the token, opens their bot through the link shown here and taps
 * Start. Telegram passes the link's code on with that tap, so the server can tell
 * this person's chat from anybody else's that wrote to the bot. The chat then shows
 * up here, and nothing is taken over until it is confirmed.
 */

import { esc } from './charts.js';
import { t } from './i18n.js';

const POLL_MS = 2500;
const GIVE_UP_MS = 10 * 60 * 1000;

/** The panel under the token, before anything was pressed. */
export function telegramPanel() {
  return `<div class="tg-connect" id="telegram-connect">
      <div class="tg-start">
        <div><strong>${esc(t('channels.telegram.title'))}</strong>
          <p class="muted small">${esc(t('channels.telegram.hint'))}</p></div>
        <button type="button" class="btn" data-tg="connect">${esc(t('channels.telegram.connect'))}</button>
      </div>
      <p class="form-error" role="alert"></p>
      <div class="tg-found" aria-live="polite"></div>
    </div>`;
}

const chatName = (chat) => (chat.title || chat.username || chat.id) + (chat.topic ? ` › ${chat.topic}` : '');

function chatDetail(chat) {
  const parts = [t(`channels.telegram.type.${chat.type === 'supergroup' ? 'group' : chat.type}`)];
  if (chat.username) parts.push(`@${chat.username}`);
  if (chat.thread_id && !chat.topic) parts.push(t('channels.telegram.topic', { id: chat.thread_id }));
  return parts.join(' · ');
}

/**
 * Handle the panel's buttons. `api` talks to the server, `chosen` is called once the
 * chat stands in the form. The dialog outlives the panel, so this is bound once.
 */
export function bindTelegram(dialog, { api, chosen }) {
  // Every press of Connect starts a new round; answers to an older one are dropped.
  let round = 0;

  dialog.addEventListener('close', () => { round += 1; });
  dialog.addEventListener('input', (event) => {
    const panel = dialog.querySelector('#telegram-connect');
    if (!panel || event.target.name !== 'cfg_bot_token') return;
    round += 1; // another token is another bot
    panel.outerHTML = telegramPanel();
  });

  dialog.addEventListener('click', (event) => {
    const button = event.target.closest('[data-tg]');
    if (!button) return;
    const panel = button.closest('#telegram-connect');
    if (button.dataset.tg === 'connect') void connect(panel);
    else use(panel, panel.chats[Number(button.dataset.tg)]);
  });

  async function connect(panel) {
    const form = panel.closest('form');
    const mine = round += 1;
    const current = () => mine === round && panel.isConnected && dialog.open;
    const button = panel.querySelector('[data-tg="connect"]');
    const line = panel.querySelector('.form-error');
    const found = panel.querySelector('.tg-found');
    const token = form.elements.cfg_bot_token.value.trim();
    const query = form.dataset.id ? `?id=${form.dataset.id}` : '';
    const ask = (what, body) => api(`/api/channels/telegram/${what}${query}`, { method: 'POST', body: { bot_token: token, ...body } });

    line.textContent = '';
    found.innerHTML = '';
    if (!token) {
      line.textContent = t('channels.telegram.noToken');
      form.elements.cfg_bot_token.focus();
      return;
    }
    button.disabled = true;
    const stop = (text) => {
      line.textContent = text;
      found.querySelector('.tg-wait')?.remove();
      button.disabled = false;
      button.textContent = t('channels.telegram.again');
    };

    let bot;
    try {
      bot = await ask('connect');
    } catch (err) {
      if (current()) stop(problem(err));
      return;
    }
    if (!current()) return;
    found.innerHTML = `
      <div class="tg-open">
        <img class="qr" src="${esc(bot.qr)}" width="148" height="148" alt="${esc(t('channels.telegram.qr', { bot: bot.bot.username }))}">
        <div>
          <p>${esc(t('channels.telegram.open', { bot: `@${bot.bot.username}` }))}</p>
          <div class="tg-links">
            <a class="btn btn-primary" href="${esc(bot.chat_link)}" target="_blank" rel="noopener noreferrer">${esc(t('channels.telegram.openChat'))}</a>
            <a class="btn" href="${esc(bot.group_link)}" target="_blank" rel="noopener noreferrer">${esc(t('channels.telegram.openGroup'))}</a>
          </div>
        </div>
      </div>
      <ul class="tg-chats"></ul>
      <p class="tg-wait muted small">${esc(t('channels.telegram.waiting'))}</p>`;

    // One failed question is not the end of it: a second browser window asking at the
    // same moment is enough to be turned away once.
    let failures = 0;
    for (const started = Date.now(); current();) {
      try {
        const { chats } = await ask('chats', { code: bot.code });
        if (!current()) return;
        failures = 0;
        draw(panel, chats);
      } catch (err) {
        if (!current()) return;
        failures += 1;
        if (failures === 3 || err.status === 400) {
          stop(problem(err));
          return;
        }
      }
      if (Date.now() - started > GIVE_UP_MS) {
        stop(t('channels.telegram.gaveUp'));
        return;
      }
      await new Promise((done) => { setTimeout(done, POLL_MS); });
    }
  }

  function draw(panel, chats) {
    // Redrawn only when something is new, or the button under the pointer would be
    // replaced every few seconds.
    const key = JSON.stringify(chats);
    if (panel.chatsKey === key) return;
    panel.chatsKey = key;
    panel.chats = chats;
    panel.querySelector('.tg-wait').hidden = chats.some((chat) => chat.matched);
    panel.querySelector('.tg-chats').innerHTML = chats.map((chat, i) => `
      <li${chat.matched ? ' class="is-matched"' : ''}>
        <div><strong>${esc(chatName(chat))}</strong>
          <p class="muted small">${esc(chatDetail(chat))}${chat.matched ? ` · <span class="tg-now">${esc(t('channels.telegram.matched'))}</span>` : ''}</p></div>
        <button type="button" class="btn btn-small${chat.matched ? ' btn-primary' : ''}" data-tg="${i}">${esc(t('channels.telegram.use'))}</button>
      </li>`).join('');
  }

  function use(panel, chat) {
    const { elements } = panel.closest('form');
    round += 1;
    elements.cfg_chat_id.value = chat.id;
    elements.cfg_thread_id.value = chat.thread_id || '';
    if (!elements.name.value.trim()) elements.name.value = `Telegram · ${chatName(chat)}`;
    panel.outerHTML = telegramPanel();
    const next = dialog.querySelector('#telegram-connect');
    next.classList.add('is-done');
    next.querySelector('strong').textContent = t('channels.telegram.done', { chat: chatName(chat) });
    next.querySelector('p').textContent = t('channels.telegram.doneHint');
    next.querySelector('button').textContent = t('channels.telegram.other');
    chosen();
  }
}

function problem(err) {
  if (err.status === 400) return t('channels.telegram.badToken');
  if (err.status === 409) return t('channels.telegram.busy');
  if (err.status === 502) return t('channels.telegram.unreachable', { error: err.message });
  return err.message;
}
