/**
 * What a message looks like where it arrives: a chat bubble, an embed, a notification
 * on a phone. The channel form shows one as an example, and the editor (mailedit.js)
 * writes in it.
 *
 * The words come from the server (`/api/channels/preview`), as does everything it adds
 * around them. What is drawn here is only the app they arrive in.
 */
import { t, locale } from './i18n.js';

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const avatar = '<img class="chat-avatar" src="/assets/favicon.svg" alt="">';

/** isChat says whether a type is written in one of these rather than in a mail. */
export const isChat = (type) => type !== 'email';

/**
 * chatFrame is the message as HTML. title and html are the server's, escaped there;
 * they stand in the elements the editor makes writable.
 */
export function chatFrame(type, { title, html, frame = {} }, config = {}) {
  const now = new Date().toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
  const region = (name, tag, content) => `<${tag} class="chat-${name}" data-region="${name}">${content}</${tag}>`;
  const heading = region('title', 'div', title);
  const text = region('body', 'div', html);
  const sender = (name) => `<div class="chat-sender"><strong>${esc(name)}</strong><span class="chat-badge">APP</span><time>${esc(now)}</time></div>`;
  const push = (app, icons = '') => `<div class="chat-push">${avatar}<div class="chat-column">
      <div class="chat-app"><span>${esc(app)}</span><time>${esc(t('channels.example.now'))}</time></div>
      <div class="chat-line">${icons ? `<span class="chat-icons">${esc(icons)}</span>` : ''}${heading}</div>${text}</div></div>`;

  const draw = {
    telegram: () => `<div class="chat-row">${avatar}<div class="chat-bubble">${heading}${text}<time>${esc(now)}</time></div></div>`,
    discord: () => `<div class="chat-row">${avatar}<div class="chat-column">${sender(config.username || 'ProbeGlass')}
        <div class="chat-embed"><span class="chat-bar"></span>${heading}${text}<small>${esc(frame.footer)} · ${esc(now)}</small></div></div></div>`,
    slack: () => `<div class="chat-row">${avatar}<div class="chat-column">${sender('ProbeGlass')}${heading}${text}
        ${frame.link ? `<span class="chat-link">${esc(frame.link)}</span>` : ''}</div></div>`,
    matrix: () => `<div class="chat-row">${avatar}<div class="chat-column"><div class="chat-sender"><strong>ProbeGlass</strong><time>${esc(now)}</time></div>${heading}${text}</div></div>`,
    ntfy: () => push(`ntfy · ${config.topic || t('channels.example.topic')}`, frame.icons),
    gotify: () => push('Gotify'),
    homeassistant: () => push('Home Assistant'),
    webhook: () => `<div class="chat-json">${Object.entries(frame.payload || {}).map(([name, value]) => {
      const own = name === 'title' ? heading : name === 'message' ? text : '';
      return `<div class="chat-pair"><span>"${esc(name)}":</span> ${own || `<code>${esc(JSON.stringify(value, null, 2))}</code>`}</div>`;
    }).join('')}</div>`,
  };
  return `<div class="chat-page chat-${esc(type)}">${(draw[type] || (() => push('ProbeGlass')))()}</div>`;
}

/** paintFrame sets the colour the server named, which a style attribute may not. */
export function paintFrame(root, frame) {
  const bar = root.querySelector('.chat-bar');
  if (bar && frame?.colour) bar.style.background = frame.colour;
}
