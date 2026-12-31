/**
 * The message editor. The message itself is the editor: a mail's subject, headline,
 * text, button and footer, or the title and the text of a notification, are written
 * where they stand, under a ribbon with everything else.
 *
 * It edits a draft, which is a plain copy of the channel's `mail_…` and text
 * settings, and hands that back when it is accepted. The mail is always drawn by the
 * server (`/api/channels/preview`), by the same code and template that send the real
 * one; with `edit` its variables come as blocks. What is written into it goes back
 * into the draft through mailtext.js. A mail stands in a frame of its own; the other
 * messages are drawn by chatframes.js, with only the formatting their service can show.
 *
 * The formatting itself is the browser's (`execCommand`), which is old and will stay.
 * What it is not good at is done here: it tears a paragraph apart around a block that
 * cannot be written in, so those are placed by hand, and that needs an undo of our own.
 */
import { t, language } from './i18n.js';
import { plainText, richText, chatText, hex } from './mailtext.js';
import { chatFrame, paintFrame, isChat } from './chatframes.js';

const EMOJI = ['🔴', '🟢', '🟡', '🔵', '⚠️', '✅', '❌', '🚨', '🔔', '📢', '🎉', '👍',
  '🔧', '🛠️', '🔥', '💾', '🖥️', '🖨️', '📡', '🌐', '🔌', '🔋', '🌡️', '🐳',
  '🏠', '📦', '📊', '📈', '📉', '⏱️', '📅', '🔒', '😴', '🤖', '👋', 'ℹ️'];

/** What a colour input shows while the template's own colour is used. */
const COLOURS = { mail_colour_down: '#ff5c6c', mail_colour_up: '#3ddc97', mail_colour_info: '#8fb4ff', mail_colour_button: '#2f5fe0' };

/** Colours for words: they can be read on a light sheet and on a dark one. */
const INKS = ['#d9304a', '#d9622b', '#a87400', '#1c8f5a', '#0f8a94', '#3f74e8', '#8a5cf0', '#c2489a', '#7a8499'];
const MARKERS = ['#ffe58a', '#ffc9a3', '#ffc4cc', '#c4f0d6', '#bfe6f5', '#d5ccff'];

/** The texts of one message, and those that every mail of the channel shares. */
const MAIL = {
  parts: ['title', 'headline', 'lead', 'body'],
  shared: ['brand', 'button', 'footer'],
  rich: ['body', 'footer'],
  blocks: ['FACTS', 'REPORT'],
};
const CHAT = { parts: ['title', 'body'], shared: [], rich: ['body'], blocks: [] };

const ICONS = {
  undo: 'M9 14 4 9l5-5M4 9h10a6 6 0 0 1 0 12h-3',
  redo: 'm15 14 5-5-5-5M20 9H10a6 6 0 0 0 0 12h3',
  left: 'M4 6h16M4 12h10M4 18h13',
  centre: 'M4 6h16M7 12h10M5 18h14',
  right: 'M4 6h16M10 12h10M7 18h13',
  bullets: 'M9 6h11M9 12h11M9 18h11M4.5 6h.01M4.5 12h.01M4.5 18h.01',
  numbers: 'M10 6h10M10 12h10M10 18h10M4 4.5 5.5 4v5M4 14.5h2.5L4 18.5h2.5',
  link: 'M10 14a4 4 0 0 0 6 .4l3-3a4 4 0 0 0-5.7-5.7L12 7M14 10a4 4 0 0 0-6-.4l-3 3a4 4 0 0 0 5.7 5.7L12 17',
  clear: 'M6 5h13M12 5l-2.5 8M5 19h7M15 15l5 5M20 15l-5 5',
  image: 'M4 5h16v14H4zM4 16l5-5 4 4 2-2 5 4M15.5 9h.01',
  emoji: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18ZM8.5 14.5s1.2 2 3.5 2 3.5-2 3.5-2M9 9.5h.01M15 9.5h.01',
  rule: 'M4 12h16M7 6h10M7 18h10',
  table: 'M4 5h16v14H4zM4 10h16M4 14.5h16M10 5v14',
  variable: 'M8 4c-3 0-1 7-4 8 3 1 1 8 4 8M16 4c3 0 1 7 4 8-3 1-1 8-4 8M10 9.5l4 5M14 9.5l-4 5',
  down: 'm7 10 5 5 5-5',
  code: 'm8 7-5 5 5 5M16 7l5 5-5 5',
};
const icon = (name) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[name]}"/></svg>`;

/** isMailSetting says whether a channel setting is one this editor looks after. */
export const isMailSetting = (key) => /^(mail_|text_format$|(title|body|headline|lead)_template)/.test(key);

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);

let listOpen = false; // whether the list of variables stands beside the mail

/** What the mail needs to be written in, on top of what the server drew. */
const EDIT_CSS = `
  [data-region] { outline: 1px dashed transparent; outline-offset: 5px; border-radius: 2px; cursor: text; min-width: 1em; }
  [data-region]:hover { outline-color: rgb(128 150 200 / 70%); }
  [data-region]:focus { outline: 2px solid #5b8cff; }
  [data-region=logo] { cursor: pointer; }
  .pg-void::before { content: attr(data-hint); opacity: .55; pointer-events: none; }
  p.pg-void::before { float: left; height: 0; }
  .pg-edge { height: 8px; margin: 0 !important; overflow: hidden; font-size: 6px !important; line-height: 8px !important; }
  .pg-chip { display: inline; padding: 0 .28em; border-radius: .3em; background: rgb(91 140 255 / 20%); box-shadow: inset 0 0 0 1px rgb(91 140 255 / 65%); cursor: pointer; user-select: all; -webkit-user-select: all; }
  .pg-empty { opacity: .65; font-style: italic; }
  .pg-block { cursor: pointer; border-radius: 4px; outline: 1px dashed transparent; outline-offset: 3px; }
  .pg-block:hover { outline-color: rgb(128 150 200 / 70%); }
  [data-region] img { cursor: pointer; }
  .pg-on { outline: 2px solid #5b8cff !important; outline-offset: 2px; }
  hr { border-width: 1px 0 0; }
  a { cursor: text; }`;

/**
 * mountMailEditor draws the editor into host and returns its controller.
 *
 * channel() is the channel as the form behind has it (its type, language and server);
 * texts is the answer of /api/message-texts, formats what the service can show.
 */
export function mountMailEditor(host, { api, toast, docsURL, linked, texts, channel, config, formats = [] }) {
  const chat = isChat(channel().type);
  const { parts: PARTS, shared: SHARED, rich: RICH, blocks: BLOCKS } = chat ? CHAT : MAIL;
  const word = (name) => t(chat ? `channels.example.${name}` : `mail.${name}`);
  const draft = Object.fromEntries(Object.entries(config).filter(([key]) => isMailSetting(key)));
  let event = texts.messages[0].event;
  let timer = 0;
  let turn = 0;
  let values = {}; // of the variables, in the example
  let scheme = ''; // the one looked at, which is not the one that is sent
  let names = false; // whether variables show their names
  let caret = null; // { region, range }: where the ribbon acts, while the focus is on it
  let picked = null; // a picture, a table or a variable that was clicked
  let busy = false; // while a change is made in several steps
  let drawn = {}; // what the regions said when they were drawn
  const $ = (selector) => host.querySelector(selector);

  // 'any' is the text of every alert without one of its own. It has the variables of
  // an outage and is shown as one.
  const builtIn = () => texts.messages.find((m) => m.event === (event === 'any' ? 'down' : event));
  const key = (part, ev = event) => (SHARED.includes(part) ? `mail_${part}` : `${part}_template${ev === 'any' ? '' : `_${ev}`}`);

  /** put changes a setting. The words stand in the mail already, so it stays as it is. */
  const put = (name, value) => {
    if (value) draft[name] = value; else delete draft[name];
    mark();
  };
  const set = (name, value) => { put(name, value); redraw(); };

  const render = (edit) => {
    const body = channel();
    const drawing = { ...draft };
    if (event === 'any') for (const part of PARTS) delete drawing[key(part, 'down')];
    if (scheme) drawing.mail_scheme = scheme;
    return api('/api/channels/preview', { method: 'POST', body: { ...body, config: { ...body.config, ...drawing }, event: builtIn().event, edit } });
  };

  // ------------------------------------------------------------------- the ribbon

  const field = (label, control) => `<label class="field"><span>${esc(label)}</span>${control}</label>`;
  const pick = (name, options) => `<select data-mail="${name}">${options.map(([value, label]) =>
    `<option value="${esc(value)}"${(draft[name] || '') === value ? ' selected' : ''}>${esc(label)}</option>`).join('')}</select>`;
  const show = (part) => `<label class="field check"><input type="checkbox" data-show="${part}"${draft[`mail_${part}_hide`] ? '' : ' checked'}><span>${esc(t(`mail.show.${part}`))}</span></label>`;
  const tool = (name, label, face, more = '') => `<button type="button" class="mail-tool" data-tool="${name}" title="${esc(label)}" aria-label="${esc(label)}"${more}>${face}</button>`;
  const wide = (attributes, name, label, arrow = false) => `<button type="button" class="mail-tool mail-tool-wide" ${attributes}>${icon(name)}<span>${esc(label)}</span>${arrow ? icon('down') : ''}</button>`;
  const group = (...tools) => `<div class="mail-group">${tools.join('')}</div>`;
  const variableButton = wide('data-drop="variables" aria-expanded="false"', 'variable', t('mail.variable'), true);
  const fileButton = `<label class="mail-tool mail-tool-wide mail-file">${icon('image')}<span>${esc(t('mail.image'))}</span><input type="file" accept="image/png,image/jpeg,image/gif" data-upload="body"></label>`;
  const emojiButton = wide('data-drop="emoji" aria-expanded="false"', 'emoji', t('mail.emoji'), true);
  const linkButton = wide('data-drop="link" aria-expanded="false"', 'link', t('mail.link'), true);

  const unpressed = ' aria-pressed="false"';
  const chatTools = () => {
    const styles = [['bold', 'bold', '<b>B</b>'], ['italic', 'italic', '<i>I</i>'], ['underline', 'underline', '<u>U</u>'],
      ['strike', 'strikeThrough', '<s>S</s>'], ['code', 'code', icon('code')]].filter(([name]) => formats.includes(name));
    return group(tool('undo', t('mail.undo'), icon('undo')), tool('redo', t('mail.redo'), icon('redo')))
      + (styles.length ? group(...styles.map(([name, command, face]) => tool(command, t(name === 'code' ? 'channels.example.code' : `mail.${name}`), face, unpressed)),
        tool('clear', t('mail.clear'), icon('clear'))) : '')
      + group(variableButton, emojiButton, formats.includes('link') ? linkButton : '');
  };

  const samplePanel = `<p class="muted small" id="sample-hint"></p>
    <div class="mail-gallery sample-gallery" role="radiogroup" aria-label="${esc(t('channels.samples'))}">${texts.samples.map(({ id }) => `
        <button type="button" role="radio" class="mail-card" data-sample="${esc(id)}" aria-checked="false">
          <span class="sample-text" aria-hidden="true" inert></span>
          <strong>${esc(t(`channels.sample.${id}`))}</strong><small>${esc(t(`channels.sample.${id}.hint`))}</small>
        </button>`).join('')}</div>`;

  const tabs = chat ? { start: chatTools(), samples: samplePanel } : {
    start: group(tool('undo', t('mail.undo'), icon('undo')), tool('redo', t('mail.redo'), icon('redo')))
      + group(`<select data-block aria-label="${esc(t('mail.style'))}">${['p', 'h1', 'h2', 'h3'].map((tag) => `<option value="${tag}">${esc(t(`mail.style.${tag}`))}</option>`).join('')}</select>`,
        `<select data-size aria-label="${esc(t('mail.size'))}"><option value="">${esc(t('mail.size'))}</option>${[12, 15, 18, 22, 28, 36].map((n) => `<option value="${n}">${n}</option>`).join('')}</select>`)
      + group(tool('bold', t('mail.bold'), '<b>B</b>', ' aria-pressed="false"'), tool('italic', t('mail.italic'), '<i>I</i>', ' aria-pressed="false"'),
        tool('underline', t('mail.underline'), '<u>U</u>', ' aria-pressed="false"'), tool('strikeThrough', t('mail.strike'), '<s>S</s>', ' aria-pressed="false"'),
        `<button type="button" class="mail-tool mail-ink" data-drop="colour" aria-expanded="false" title="${esc(t('mail.ink'))}" aria-label="${esc(t('mail.ink'))}">A</button>`,
        `<button type="button" class="mail-tool mail-marker" data-drop="marker" aria-expanded="false" title="${esc(t('mail.marker'))}" aria-label="${esc(t('mail.marker'))}">ab</button>`)
      + group(tool('justifyLeft', t('mail.left'), icon('left'), ' aria-pressed="false"'), tool('justifyCenter', t('mail.centre'), icon('centre'), ' aria-pressed="false"'),
        tool('justifyRight', t('mail.right'), icon('right'), ' aria-pressed="false"'))
      + group(tool('insertUnorderedList', t('mail.list'), icon('bullets'), ' aria-pressed="false"'), tool('insertOrderedList', t('mail.numbers'), icon('numbers'), ' aria-pressed="false"'),
        `<button type="button" class="mail-tool" data-drop="link" aria-expanded="false" title="${esc(t('mail.link'))}" aria-label="${esc(t('mail.link'))}">${icon('link')}</button>`,
        tool('clear', t('mail.clear'), icon('clear')))
      + group(variableButton),
    insert: group(variableButton) + group(fileButton, linkButton, emojiButton)
      + group(wide('data-tool="rule"', 'rule', t('mail.rule')), wide('data-tool="table"', 'table', t('mail.table'))),
    samples: samplePanel,
    template: `<div class="mail-gallery" role="radiogroup" aria-label="${esc(t('mail.template'))}">${texts.mail.templates.map((id) => `
        <button type="button" role="radio" class="mail-card" data-template="${esc(id)}">
          <span class="mail-thumb" aria-hidden="true"><iframe sandbox="" tabindex="-1" loading="lazy" title=""></iframe></span>
          <strong>${esc(t(`mail.template.${id}`))}</strong><small>${esc(t(`mail.template.${id}.hint`))}</small>
        </button>`).join('')}</div>`,
    look: `<div class="mail-look">
      <div class="field"><span>${esc(t('mail.logo'))}</span><div class="message-actions">
        <button type="button" class="btn btn-small" data-logo="">${esc(t('mail.logo.default'))}</button>
        <button type="button" class="btn btn-small" data-logo="none">${esc(t('mail.logo.none'))}</button>
        <label class="btn btn-small mail-file" data-logo="own">${esc(t('mail.logo.own'))}<input type="file" accept="image/png,image/jpeg,image/gif" data-upload="logo"></label>
      </div></div>
      ${field(t('mail.font'), pick('mail_font', [['', t('mail.font.auto')], ...texts.mail.fonts.map((f) => [f, t(`mail.font.${f}`)])]))}
      ${field(t('mail.scheme'), pick('mail_scheme', [['', t('mail.scheme.auto')], ['light', t('mail.scheme.light')], ['dark', t('mail.scheme.dark')]]))}
      ${field(t('mail.facts'), pick('mail_facts', [['', t('mail.facts.auto')], ['always', t('mail.facts.always')], ['never', t('mail.facts.never')]]))}
      <div class="mail-colours">${Object.keys(COLOURS).map((name) => `<label class="field"><span>${esc(t(name.replace('mail_colour_', 'mail.colour.')))}</span>
        <input type="color" data-colour="${name}"></label>`).join('')}</div>
      <div class="mail-checks">${SHARED.map(show).join('')}</div>
      <div class="message-actions"><button type="button" class="btn btn-small" data-act="colours">${esc(t('mail.colour.reset'))}</button>
        <button type="button" class="btn btn-small" data-act="reset">${esc(t('mail.reset'))}</button></div></div>`,
  };

  const segment = (kind, options) => `<div class="mail-segment" role="group">${options.map(([value, label], i) =>
    `<button type="button" data-${kind}="${value}" aria-pressed="${i === 0}">${esc(label)}</button>`).join('')}</div>`;

  host.innerHTML = `<div class="mail-edit">
    <div class="mail-bar">
      ${field(t('channels.message.which'), `<select id="mail-event">${texts.messages.map((m) => `<option value="${esc(m.event)}"></option>`).join('')}<option value="any"></option></select>`)}
      <button type="button" class="btn btn-small" data-act="clear" id="mail-clear">${esc(t('channels.message.clear'))}</button>
      ${segment('view', [['edit', t('mail.view.edit')], ['mail', t('channels.message.preview')]])}
      ${chat ? '' : segment('width', [['desktop', t('mail.width.desktop')], ['phone', t('mail.width.phone')]])}
      ${segment('scheme', [['', t('mail.view.auto')], ['light', t('mail.view.light')], ['dark', t('mail.view.dark')]])}
    </div>
    <div class="mail-ribbon">
      <div class="mail-tabs" role="tablist">${Object.keys(tabs).map((name, i) =>
        `<button type="button" role="tab" data-tab="${name}" aria-selected="${i === 0}" id="mail-tab-${name}" aria-controls="mail-panel-${name}">${esc(chat && name === 'samples' ? t('channels.samples') : t(`mail.tab.${name}`))}</button>`).join('')}</div>
      ${Object.entries(tabs).map(([name, tools], i) =>
        `<div class="mail-panel" role="tabpanel" id="mail-panel-${name}" aria-labelledby="mail-tab-${name}" data-panel="${name}"${i ? ' hidden' : ''}>${tools}</div>`).join('')}
      <div class="mail-note" id="mail-note"></div>
      <div class="mail-drop" id="mail-drop" hidden></div>
    </div>
    <p class="form-error" id="mail-problem" role="alert"></p>
    <div class="mail-stage">
      <div class="mail-paper">
        ${chat ? `<div id="chat-page"></div><p class="muted small">${esc(t('channels.example.note'))}</p>` : `<div class="mail-subject"><span id="mail-subject-label">${esc(t('mail.subject'))}</span><div id="mail-subject" data-region="title"></div></div>
        <div class="mail-frame"><iframe id="mail-page" title="${esc(t('mail.title'))}"></iframe></div>`}
        ${linked || chat ? '' : `<p class="muted small">${esc(t('mail.noAddress'))} <a href="${esc(docsURL('configuration/environment'))}" target="_blank" rel="noopener noreferrer">${esc(t('settings.link.docs'))}</a></p>`}
      </div>
      <aside class="mail-side" id="mail-side" hidden></aside>
    </div>
  </div>`;

  const frame = $('#mail-page');
  const drop = $('#mail-drop');
  const viewing = () => $('.mail-edit').classList.contains('is-viewing');
  const page = () => (chat ? document : frame.contentDocument);
  const region = (name) => (chat ? $(`#chat-page [data-region="${name}"]`) : name === 'title' ? $('#mail-subject') : page()?.querySelector(`[data-region="${name}"]`));
  const nameOf = (el) => el.dataset.region;

  /** mark shows what is chosen, on the controls that are not inputs. */
  function mark() {
    const template = draft.mail_template || texts.mail.templates[0];
    for (const card of host.querySelectorAll('[data-template]')) card.setAttribute('aria-checked', String(card.dataset.template === template));
    const sample = sampleIn(event);
    for (const card of host.querySelectorAll('[data-sample]')) card.setAttribute('aria-checked', String(card.dataset.sample === sample));
    $('#sample-hint').textContent = t('channels.samples.hint', { message: t(`channels.message.${event}`) });
    const logo = draft.mail_logo === undefined ? '' : draft.mail_logo === 'none' ? 'none' : 'own';
    for (const el of host.querySelectorAll('[data-logo]')) el.classList.toggle('is-on', el.dataset.logo === logo);
    for (const input of host.querySelectorAll('[data-colour]')) input.value = draft[input.dataset.colour] || COLOURS[input.dataset.colour];
    for (const input of host.querySelectorAll('[data-show]')) input.checked = !draft[`mail_${input.dataset.show}_hide`];
    for (const option of $('#mail-event').options) {
      const own = PARTS.some((part) => draft[key(part, option.value)]);
      const from = sampleIn(option.value);
      option.textContent = t(`channels.message.${option.value}`) + (own ? ` (${t(from ? `channels.sample.${from}` : 'channels.message.own')})` : '');
    }
    $('#mail-clear').hidden = !PARTS.some((part) => draft[key(part)]);
  }

  /** sampleOf is a ready-made text for a message, in the language the channel writes. */
  function sampleOf(id, ev = event) {
    const { type, config: { language: own } = {} } = channel();
    const { title, body } = texts.samples.find((s) => s.id === id).texts[own || (type === 'webhook' ? 'en' : texts.language)][ev];
    if (chat) return { title, body };
    // A mail has a button for the link, and no fixed width.
    return { title, body: body.split('\n').filter((line) => !line.includes('%URL%')).join('\n').replace(/\[([^\]]+)\]\{code\}/g, '$1').trim() };
  }

  /** sampleIn is the ready-made text a message has now, if it is one word for word. */
  const sampleIn = (ev) => texts.samples.find(({ id }) => {
    const { title, body } = sampleOf(id, ev);
    return draft[key('title', ev)] === title && draft[key('body', ev)] === body;
  })?.id;

  /** applySample puts one in the place of this message's texts, and of no other's. */
  async function applySample(id) {
    const ev = event;
    try {
      await upgrade();
    } catch (err) {
      $('#mail-problem').textContent = err.message;
      return;
    }
    if (chat) draft.text_format = 'rich';
    for (const part of PARTS) delete draft[key(part, ev)];
    const { title, body } = sampleOf(id, ev);
    draft[key('title', ev)] = title;
    draft[key('body', ev)] = body;
    caret = null;
    choose(null);
    mark();
    redraw(0);
  }

  let samplesOf = ''; // the message they were drawn for
  /** drawSamples shows on every card what it makes of the message being written. */
  async function drawSamples() {
    if ($('[data-panel="samples"]').hidden || samplesOf === event) return;
    const mine = samplesOf = event;
    const body = channel();
    await Promise.all(texts.samples.map(async ({ id }) => {
      const { title, body: text } = sampleOf(id);
      const { event: ev } = builtIn();
      try {
        // The card of a mail shows its words, which a chat's preview has without the design.
        const out = await api('/api/channels/preview', { method: 'POST', body: { ...body, type: chat ? body.type : 'telegram', event: ev,
          config: { language: body.config.language || '', text_format: 'rich', [key('title', ev)]: title, [key('body', ev)]: text } } });
        const box = $(`[data-sample="${id}"] .sample-text`);
        if (box && mine === samplesOf) box.innerHTML = `<b>${esc(out.title)}</b>${out.html}`;
      } catch { /* the name and the sentence under it are enough to choose by */ }
    }));
  }

  /**
   * Texts from before there was an editor for them are rewritten once, all together,
   * in the notation it keeps. They look the same as they did.
   */
  let upgraded = null;
  const upgrade = async () => {
    if (!chat || draft.text_format) return;
    const body = channel();
    upgraded ??= api('/api/channels/preview', { method: 'POST', body: { ...body, config: { ...body.config, ...draft }, event: 'down', edit: true } });
    try {
      const { config: rewritten } = await upgraded;
      if (!draft.text_format) Object.assign(draft, rewritten);
    } catch (err) {
      upgraded = null;
      throw err;
    }
  };

  /** drawChat puts the notification on the page. */
  function drawChat(out, edit) {
    const root = $('#chat-page');
    root.style.colorScheme = scheme;
    root.innerHTML = chatFrame(channel().type, { ...out, title: edit ? out.subject : esc(out.title) }, channel().config);
    paintFrame(root, out.frame);
    picked = null;
    if (caret && !caret.region.isConnected) caret = null;
    root.onclick = (e) => { if (e.target.closest('a')) e.preventDefault(); };
    if (!edit) return;
    document.execCommand('defaultParagraphSeparator', false, 'div');
    write();
  }

  /** redraw fetches the mail again, a moment after the last change. */
  function redraw(delay = 200) {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      const mine = ++turn;
      const edit = !viewing();
      try {
        await upgrade();
        if (mine !== turn || !host.isConnected) return;
        const out = await render(edit);
        if (mine !== turn || !host.isConnected) return; // a newer one is on its way
        $('#mail-problem').textContent = '';
        values = out.values || values;
        if (chat) { drawChat(out, edit); return; }
        const subject = $('#mail-subject');
        if (!edit) subject.textContent = out.title;
        else if (document.activeElement !== subject || subject.dataset.event !== event) subject.innerHTML = out.subject;
        subject.dataset.event = event;
        subject.contentEditable = String(edit);
        const loaded = new Promise((done) => { frame.addEventListener('load', done, { once: true }); });
        // Scripts cannot run in it: the page inherits this one's policy, which allows
        // none that are inline. The permission is there for Safari, which otherwise
        // does not deliver the events this editor lives on.
        frame.setAttribute('sandbox', edit ? 'allow-same-origin allow-scripts' : 'allow-same-origin');
        frame.srcdoc = out.html;
        await loaded;
        if (mine === turn && host.isConnected) attach(edit);
      } catch (err) {
        if (mine === turn && host.isConnected) $('#mail-problem').textContent = err.message;
      }
    }, delay);
  }

  const fit = () => { if (!chat && page()?.body) frame.style.height = `${Math.ceil(page().body.scrollHeight)}px`; };
  const sizes = new ResizeObserver(fit);

  // ------------------------------------------------------------------- the mail

  /** attach makes a mail that was just drawn one that can be written in. */
  function attach(edit) {
    const doc = page();
    picked = null;
    if (caret && caret.region.ownerDocument !== document) caret = null;
    doc.documentElement.style.overflow = 'hidden';
    sizes.disconnect();
    sizes.observe(doc.body.querySelector('table') || doc.body);
    fit();
    doc.addEventListener('click', (e) => { if (e.target.closest('a')) e.preventDefault(); });
    if (!edit) return;
    const style = doc.createElement('style');
    style.textContent = EDIT_CSS;
    doc.head.append(style);
    doc.execCommand('defaultParagraphSeparator', false, 'p');
    write();
    region('logo')?.addEventListener('click', () => openTab('look'));
    doc.addEventListener('selectionchange', () => remember(doc));
  }

  /** write opens the regions of what was just drawn for writing. */
  function write() {
    drawn = {};
    for (const name of [...PARTS, ...SHARED]) {
      const el = region(name);
      if (!el) continue;
      el.contentEditable = 'true';
      el.setAttribute('role', 'textbox');
      el.setAttribute('aria-label', word(`region.${name}`));
      if (RICH.includes(name)) el.setAttribute('aria-multiline', 'true');
      drawn[name] = read(el);
      if (chat || name !== 'title') listen(el);
      hint(el);
      keep(el);
    }
    showNames();
  }

  const read = (el) => (RICH.includes(nameOf(el)) ? (chat ? chatText : richText)(el) : plainText(el));

  /** hint shows where there is something to write that has no words yet. */
  function hint(el) {
    const name = nameOf(el);
    if (name === 'body' && !chat) {
      const paragraphs = [...el.children].filter((p) => p.nodeName === 'P');
      const void_ = (p) => !p.textContent.replace(/[\u200b\s]/g, '') && !p.querySelector('img');
      const written = richText(el).replace(/%(FACTS|REPORT)%/g, '').trim();
      for (const p of paragraphs) {
        p.classList.toggle('pg-void', !written && p === paragraphs[0] && void_(p));
        p.dataset.hint = t('mail.hint.body');
        // The place below a table is there to click into, not to be looked at.
        p.classList.toggle('pg-edge', p === el.lastElementChild && p !== el.firstElementChild && void_(p) && !(caret && p.contains(caret.range.startContainer)));
      }
      return;
    }
    el.dataset.hint = name === 'body' ? t('mail.hint.body') : word(`region.${name}`);
    el.classList.toggle('pg-void', !read(el));
  }

  /** store writes a region into the draft. */
  function store(el) {
    const name = nameOf(el);
    const text = read(el);
    keep(el);
    if (text === drawn[name] && !draft[key(name)]) return;
    if (name === 'body' && !chat) {
      // A text of one's own replaces the line under the headline, unless that is set
      // as well. Here it is still to be seen, so it stays.
      const lead = region('lead');
      if (text && !draft[key('lead')] && !draft.lead_template && lead && plainText(lead)) draft[key('lead')] = plainText(lead);
    }
    if (name === 'lead' && !text && !draft[key('body')]) draft[key('body')] = drawn.body;
    put(key(name), text);
    // The headline repeats a subject of one's own until it has its own words.
    if (!chat && name === 'title' && !draft[key('headline')]) redraw(600);
  }

  // Undo: the regions as they were, each with its caret. A redraw does not end it, as
  // what is kept is put into whatever element carries the region now.
  let past = [];
  let future = [];
  let typedAt = 0;

  const path = (el, node) => {
    const steps = [];
    for (let n = node; n !== el; n = n.parentNode) {
      if (!n) return null;
      steps.unshift([...n.parentNode.childNodes].indexOf(n));
    }
    return steps;
  };
  const shot = (el) => {
    const range = caret?.region === el ? caret.range : null;
    return { name: nameOf(el), html: el.innerHTML, at: range && path(el, range.endContainer), offset: range?.endOffset };
  };

  /** keep adds a step. Letters typed in one go are one of them. */
  function keep(el, typing = false) {
    const now = shot(el);
    const last = past.findLast((step) => step.name === now.name);
    if (last?.html === now.html) return;
    const quick = typing && Date.now() - typedAt < 700 && past.at(-1) === last && last?.typing;
    typedAt = typing ? Date.now() : 0;
    now.typing = typing;
    if (quick) past[past.length - 1] = now; else past.push(now);
    if (past.length > 200) past.shift();
    future = [];
  }

  function step(backwards) {
    if (backwards) {
      const last = past.at(-1);
      if (!last || !past.slice(0, -1).some((s) => s.name === last.name)) return;
      future.push(past.pop());
      restore(past.findLast((s) => s.name === last.name));
    } else if (future.length) {
      const next = future.pop();
      past.push(next);
      restore(next);
    }
  }

  function restore({ name, html, at, offset }) {
    const el = region(name);
    if (!el) return;
    el.innerHTML = html;
    picked = null;
    let node = el;
    for (const i of at || []) node = node.childNodes[i] || node;
    const range = el.ownerDocument.createRange();
    if (at) range.setStart(node, Math.min(offset, node.nodeType === 3 ? node.length : node.childNodes.length));
    else { range.selectNodeContents(el); range.collapse(false); }
    caret = { region: el, range };
    back();
    hint(el);
    const [was, then] = [past, future];
    store(el);
    [past, future] = [was, then];
    note();
    ribbon();
  }

  /** listen follows what is done in a region. */
  function listen(el) {
    const name = nameOf(el);
    const doc = el.ownerDocument;
    const rich = RICH.includes(name);
    el.addEventListener('input', (e) => {
      if (busy) return;
      remember(doc); // now, as selectionchange comes later
      if (typedVariable(doc, el)) return;
      hint(el);
      if (/^(insertText|insertCompositionText|deleteContent)/.test(e.inputType || '')) keep(el, true);
      store(el);
    });
    for (const type of ['keyup', 'mouseup']) el.addEventListener(type, () => remember(doc));
    el.addEventListener('focus', () => { closeDrop(); note(); });
    el.addEventListener('blur', () => left(el));
    el.addEventListener('beforeinput', (e) => {
      const look = { formatBold: 'bold', formatItalic: 'italic', formatUnderline: 'underline', formatStrikeThrough: 'strike' }[e.inputType];
      if (chat && look && !formats.includes(look)) e.preventDefault();
      if (/^history/.test(e.inputType)) { e.preventDefault(); step(e.inputType === 'historyUndo'); }
      if (!rich && /^(insertParagraph|insertLineBreak|format)/.test(e.inputType)) e.preventDefault();
    });
    el.addEventListener('keydown', (e) => {
      if (picked && (e.key === 'Delete' || e.key === 'Backspace')) {
        e.preventDefault();
        remove();
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && rich && (!chat || formats.includes('link'))) {
        e.preventDefault();
        openDrop('link');
      } else if ((e.ctrlKey || e.metaKey) && /^[zy]$/i.test(e.key)) {
        e.preventDefault();
        step(e.key.toLowerCase() === 'z' && !e.shiftKey);
      } else if (picked && !e.ctrlKey && !e.metaKey && !e.altKey) choose(null);
    });
    el.addEventListener('click', (e) => choose(e.target.closest('.pg-chip, .pg-block, [data-region] img')));
    el.addEventListener('paste', (e) => {
      e.preventDefault();
      const file = [...e.clipboardData.files].find((f) => f.type.startsWith('image/'));
      if (file && rich && !chat) { void picture(file); return; }
      const lines = e.clipboardData.getData('text/plain').replace(/\r/g, '').split('\n');
      if (rich && chat && lines.length > 1) doc.execCommand('insertHTML', false, lines.map((line) => `<div>${esc(line) || '<br>'}</div>`).join(''));
      else if (!rich || lines.length === 1) doc.execCommand('insertText', false, lines.join(' '));
      else doc.execCommand('insertHTML', false, lines.join('\n').split(/\n{2,}/).map((p) => `<p>${esc(p).replace(/\n/g, '<br>')}</p>`).join(''));
    });
    el.addEventListener('dragstart', (e) => e.preventDefault());
    el.addEventListener('drop', (e) => {
      e.preventDefault();
      const file = [...e.dataTransfer.files].find((f) => f.type.startsWith('image/'));
      if (file && rich && !chat) void picture(file);
    });
  }

  /** left puts back what an emptied line stands for, or takes its part of the mail away. */
  function left(el) {
    const name = nameOf(el);
    if (!el.isConnected || read(el)) return;
    if (SHARED.includes(name)) {
      delete draft[`mail_${name}`];
      set(`mail_${name}_hide`, 'true');
    } else if (name !== 'lead') redraw(0);
  }

  /** typedVariable turns a %NAME% that was typed into its block. */
  function typedVariable(doc, el) {
    const at = doc.getSelection();
    const node = at.anchorNode;
    if (node?.nodeType !== 3 || nameOf(el) === 'brand') return false;
    const m = /%([A-Za-z_]+)%$/.exec(node.data.slice(0, at.anchorOffset));
    if (!m || !builtIn().variables.includes(m[1].toUpperCase())) return false;
    at.setBaseAndExtent(node, m.index, node, at.anchorOffset);
    remember(doc);
    insertVariable(m[1].toUpperCase());
    return true;
  }

  // ------------------------------------------------------------------- the caret

  /** remember keeps the selection, which the ribbon would otherwise take away. */
  function remember(doc) {
    const at = doc.getSelection();
    if (!at?.rangeCount) return;
    const node = at.anchorNode;
    const el = (node?.nodeType === 1 ? node : node?.parentElement)?.closest('[data-region]');
    if (!el || !el.isContentEditable) return;
    caret = { region: el, range: at.getRangeAt(0).cloneRange() };
    ribbon();
  }

  /** back returns to where the caret was, or to the start of the text. */
  function back(rich = false) {
    let el = caret?.region;
    if (!el?.isConnected || (rich && !RICH.includes(nameOf(el)))) {
      el = region('body');
      caret = null;
    }
    if (!el) return null;
    const doc = el.ownerDocument;
    if (doc !== document) frame.contentWindow.focus();
    const range = caret?.range;
    el.focus({ preventScroll: true });
    const at = doc.getSelection();
    if (range) at.setBaseAndExtent(range.startContainer, range.startOffset, range.endContainer, range.endOffset);
    else at.collapse(el.querySelector(chat ? 'div' : 'p') || el, 0);
    return doc;
  }

  function run(command, value = null) {
    const doc = back(command !== 'insertText');
    if (!doc) return;
    doc.execCommand('styleWithCSS', false, /Color$/.test(command));
    busy = true;
    doc.execCommand(command, false, value);
    busy = false;
    if (caret) tidy(caret.region);
    remember(doc);
    const el = caret?.region;
    if (el) { hint(el); store(el); }
    ribbon();
  }

  /**
   * tidy takes lists and headings out of the paragraph some browsers put them into,
   * where the next command would not find its way.
   */
  function tidy(el) {
    const at = el.ownerDocument.getSelection();
    const { anchorNode, anchorOffset, focusNode, focusOffset } = at;
    let moved = false;
    for (;;) {
      const outer = [...el.querySelectorAll('p, h1, h2, h3')].find((p) => p.querySelector('p, h1, h2, h3, ul, ol, hr'));
      if (!outer) break;
      outer.replaceWith(...outer.childNodes);
      moved = true;
    }
    if (moved && el.contains(anchorNode) && el.contains(focusNode)) at.setBaseAndExtent(anchorNode, anchorOffset, focusNode, focusOffset);
  }

  /** place puts an element at the caret, in place of what is selected. */
  function place(html, rich) {
    const doc = back(rich);
    if (!doc) return null;
    const at = doc.getSelection();
    const range = at.getRangeAt(0);
    range.deleteContents();
    const holder = doc.createElement('div');
    holder.innerHTML = html;
    const node = holder.firstChild;
    // The character after it has no width. Without one there is no place for the caret
    // behind something that is the last thing in its line.
    const after = doc.createTextNode('\u200b');
    range.insertNode(after);
    range.insertNode(node);
    if (after.nextSibling?.nodeName === 'BR' && !after.nextSibling.nextSibling) after.nextSibling.remove();
    at.collapse(after, 1);
    remember(doc);
    hint(caret.region);
    store(caret.region);
    ribbon();
    return node;
  }

  const chip = (name) => {
    const value = values[name] || '';
    const label = names || !value ? name : value;
    return `<span class="pg-chip${value ? '' : ' pg-empty'}" contenteditable="false" data-src="%${name}%">${esc(label)}</span>`;
  };

  function insertVariable(name) {
    if (caret && nameOf(caret.region) === 'brand') caret = null;
    const block = BLOCKS.includes(name);
    place(chip(name), block);
    if (block) redraw(0); // the server draws the table
  }

  const codeAt = () => {
    const node = caret?.range.startContainer;
    return (node?.nodeType === 1 ? node : node?.parentElement)?.closest('code');
  };

  /** code is no command of a browser either. It goes the way of the sizes. */
  function code() {
    const doc = back(true);
    if (!doc) return;
    const el = caret.region;
    const now = codeAt();
    if (now) {
      const [first, last] = [now.firstChild, now.lastChild];
      now.replaceWith(...now.childNodes);
      if (first) doc.getSelection().setBaseAndExtent(first, 0, last, last.nodeType === 3 ? last.length : last.childNodes.length);
    } else {
      if (doc.getSelection().isCollapsed) return;
      doc.execCommand('styleWithCSS', false, false);
      busy = true;
      doc.execCommand('fontSize', false, '7');
      busy = false;
      for (const font of el.querySelectorAll('font[size="7"]')) {
        const box = doc.createElement('code');
        box.append(...font.childNodes);
        font.replaceWith(box);
        // Without something behind it there is no way out of it at the end of a line.
        if (!box.nextSibling) box.after(doc.createTextNode('\u200b'));
        doc.getSelection().selectAllChildren(box);
      }
    }
    remember(doc);
    store(el);
    ribbon();
  }

  /** size is not a command browsers have in pixels, so theirs is replaced at once. */
  function resize(px) {
    const doc = back(true);
    if (!doc) return;
    doc.execCommand('styleWithCSS', false, false);
    busy = true;
    doc.execCommand('fontSize', false, '7');
    busy = false;
    const el = caret.region;
    for (const font of el.querySelectorAll('font[size="7"]')) {
      const span = doc.createElement('span');
      if (px) span.style.fontSize = `${px}px`;
      span.append(...font.childNodes);
      font.replaceWith(span);
      doc.getSelection().selectAllChildren(span);
    }
    remember(doc);
    store(el);
  }

  // ---------------------------------------------------- pictures, tables, variables

  /** choose picks something that is not text, so that it can be changed or removed. */
  function choose(node) {
    picked?.classList.remove('pg-on');
    picked = node;
    if (node) {
      node.classList.add('pg-on');
      const doc = node.ownerDocument;
      const range = doc.createRange();
      range.selectNode(node);
      const at = doc.getSelection();
      at.removeAllRanges();
      at.addRange(range);
      caret = { region: node.closest('[data-region]'), range };
    }
    note();
  }

  function remove() {
    const node = picked;
    const el = node.closest('[data-region]');
    choose(null);
    node.remove();
    if (chat && nameOf(el) === 'body') { if (!el.childNodes.length) el.innerHTML = '<div><br></div>'; } else if (nameOf(el) === 'body' && !el.querySelector('p')) el.insertAdjacentHTML('afterbegin', '<p><br></p>');
    hint(el);
    store(el);
  }

  /** note is the line under the ribbon: about what was clicked, or where one writes. */
  function note() {
    const el = $('#mail-note');
    const button = `<button type="button" class="btn btn-small" data-act="remove">${esc(t('mail.remove'))}</button>`;
    if (picked?.matches('img')) {
      const now = Number(picked.getAttribute('width')) || Math.round(picked.getBoundingClientRect().width);
      el.innerHTML = `<strong>${esc(t('mail.image'))}</strong>
        <label>${esc(t('mail.image.width'))} <input type="range" min="24" max="536" value="${now}" data-image="width"></label>
        <label>${esc(t('mail.image.alt'))} <input type="text" value="${esc(picked.alt)}" data-image="alt"></label>${button}`;
    } else if (picked) {
      const name = picked.dataset.src.replace(/%/g, '');
      const known = texts.messages.some((m) => m.variables.includes(name));
      el.innerHTML = `<code>${esc(picked.dataset.src)}</code> <span>${esc(known ? t(`channels.var.${name}`) : t('mail.code'))}</span>${button}`;
    } else {
      const name = caret?.region?.isConnected ? nameOf(caret.region) : '';
      const where = !name ? word('start') : `${word(`region.${name}`)}. ${SHARED.includes(name) ? t('mail.shared') : event === 'any' ? t('channels.message.anyHint') : ''}`;
      if (el.textContent !== where) el.textContent = where;
    }
  }

  /** ribbon shows the formatting at the caret. */
  function ribbon() {
    if (!caret || viewing()) return;
    const doc = caret.region.ownerDocument;
    const rich = RICH.includes(nameOf(caret.region));
    for (const button of host.querySelectorAll('[data-panel="start"] [data-tool], [data-panel="start"] [data-drop]')) {
      if (!/^(undo|redo)$/.test(button.dataset.tool || '') && !/^(variables|emoji)$/.test(button.dataset.drop || '')) button.disabled = !rich;
      if (button.hasAttribute('aria-pressed')) button.setAttribute('aria-pressed', String(rich && (button.dataset.tool === 'code' ? !!codeAt() : doc.queryCommandState(button.dataset.tool))));
    }
    if (chat) return;
    const kind = $('[data-block]');
    const size = $('[data-size]');
    kind.disabled = size.disabled = !rich;
    if (!rich) return;
    kind.value = doc.queryCommandValue('formatBlock').toLowerCase();
    if (!kind.value) kind.value = 'p';
    const at = caret.range.startContainer;
    const px = Math.round(parseFloat(doc.defaultView.getComputedStyle(at.nodeType === 1 ? at : at.parentElement).fontSize));
    size.value = [...size.options].some((o) => o.value === String(px)) ? String(px) : '';
  }

  /** showNames writes on every variable either its example or its name. */
  function showNames() {
    for (const root of chat ? [$('#chat-page')] : [$('#mail-subject'), page()?.body]) {
      for (const el of root?.querySelectorAll('.pg-chip') || []) {
        const name = el.dataset.src.replace(/%/g, '');
        if (/^\w+$/.test(name)) el.textContent = names ? name : values[name] || name;
      }
    }
    fit();
  }

  // ------------------------------------------------------------------- the menus

  const variables = () => `<ul class="message-vars">${builtIn().variables.map((name) => `<li>
      <button type="button" data-variable="${name}">%${name}%</button> <span>${esc(t(`channels.var.${name}`))}</span></li>`).join('')}</ul>`;
  const swatches = (colours, kind) => `<div class="mail-swatches"><button type="button" class="mail-swatch mail-swatch-none" data-${kind}="" title="${esc(t('mail.ink.none'))}" aria-label="${esc(t('mail.ink.none'))}"></button>${colours.map((c) =>
    `<button type="button" class="mail-swatch" data-${kind}="${c}" style="background:${c}" aria-label="${c}"></button>`).join('')}
    <label class="mail-swatch-own">${esc(t('mail.ink.own'))} <input type="color" data-own="${kind}" value="${colours[0]}"></label></div>`;

  const menus = {
    variables: () => `<p class="muted small">${esc(t('mail.variableHint'))}</p>${variables()}
      <div class="mail-drop-foot"><label class="check"><input type="checkbox" data-names${names ? ' checked' : ''}><span>${esc(t('mail.names'))}</span></label>
        <label class="check"><input type="checkbox" data-side${listOpen ? ' checked' : ''}><span>${esc(t('mail.side'))}</span></label></div>`,
    emoji: () => `<div class="mail-emoji">${EMOJI.map((e) => `<button type="button" data-insert="${e}">${e}</button>`).join('')}</div>`,
    colour: () => swatches(INKS, 'ink'),
    marker: () => swatches(MARKERS, 'marker'),
    link: () => {
      const el = caret && (caret.range.startContainer.nodeType === 1 ? caret.range.startContainer : caret.range.startContainer.parentElement);
      const now = el?.closest('a[data-href], [data-region] a:not([data-region])');
      const href = now ? now.dataset.href || now.getAttribute('href') : '';
      const sensor = href === '%URL%';
      return `<div class="mail-link"><label class="field"><span>${esc(t('mail.link.address'))}</span>
          <input type="text" inputmode="url" autocomplete="off" id="mail-link" placeholder="https://" value="${esc(sensor ? '' : href)}"></label>
        <button type="button" class="btn btn-small btn-primary" data-act="link">${esc(t('mail.link.set'))}</button>
        ${linked ? `<button type="button" class="btn btn-small" data-act="link-sensor">${esc(t('mail.link.sensor'))}</button>` : ''}
        ${now ? `<button type="button" class="btn btn-small" data-act="unlink">${esc(t('mail.link.remove'))}</button>` : ''}</div>`;
    },
  };

  function closeDrop() {
    drop.hidden = true;
    for (const button of host.querySelectorAll('[data-drop]')) button.setAttribute('aria-expanded', 'false');
  }

  function openDrop(name, button = [...host.querySelectorAll(`[data-drop="${name}"]`)].find((b) => b.offsetParent)) {
    if (!button && name === 'link') {
      const tab = chat ? 'start' : 'insert';
      openTab(tab);
      button = $(`[data-panel="${tab}"] [data-drop="link"]`);
    }
    closeDrop();
    drop.innerHTML = menus[name]();
    drop.dataset.menu = name;
    drop.hidden = false;
    button.setAttribute('aria-expanded', 'true');
    const area = $('.mail-ribbon').getBoundingClientRect();
    const at = button.getBoundingClientRect();
    drop.style.top = `${at.bottom - area.top + 4}px`;
    drop.style.left = `${Math.max(0, Math.min(at.left - area.left, area.width - drop.offsetWidth))}px`;
    drop.querySelector('#mail-link, button')?.focus({ preventScroll: true });
  }

  function side() {
    $('#mail-side').hidden = !listOpen || viewing();
    $('#mail-side').innerHTML = `<div class="mail-side-head"><strong>${esc(t('channels.message.variables'))}</strong>
      <button type="button" class="icon-btn" data-act="side" aria-label="${esc(t('common.close'))}">&times;</button></div>
      <p class="muted small">${esc(t('channels.message.variablesHint'))}
      <a href="${esc(docsURL('concepts/alerts#message-templates'))}" target="_blank" rel="noopener noreferrer">${esc(t('channels.message.docs'))}</a></p>${variables()}`;
  }

  let galleryDrawn = false;
  function openTab(name) {
    closeDrop();
    for (const tab of host.querySelectorAll('[data-tab]')) tab.setAttribute('aria-selected', String(tab.dataset.tab === name));
    for (const panel of host.querySelectorAll('[data-panel]')) panel.hidden = panel.dataset.panel !== name;
    void drawSamples();
    if (name === 'template' && !galleryDrawn) { galleryDrawn = true; void gallery(); }
  }

  /** The gallery: every template as it is, in the dashboard's language. */
  async function gallery() {
    await Promise.all(texts.mail.templates.map(async (id) => {
      try {
        const body = channel();
        const out = await api('/api/channels/preview', {
          method: 'POST', body: { ...body, config: { mail_template: id, mail_scheme: 'light', language: language() }, event: 'down' },
        });
        const frame = $(`[data-template="${id}"] iframe`);
        if (frame) frame.srcdoc = out.html;
      } catch { /* the name and the sentence under it are enough to choose by */ }
    }));
  }

  /** upload stores a picture, made smaller first when it came from a camera. */
  async function upload(file) {
    let data = file;
    let name = file.name;
    if (file.type !== 'image/gif') {
      const bitmap = await createImageBitmap(file);
      const scale = Math.min(1, 1200 / Math.max(bitmap.width, bitmap.height));
      if (scale < 1 || file.size > texts.mail.max_bytes) {
        const canvas = document.createElement('canvas');
        canvas.width = Math.round(bitmap.width * scale);
        canvas.height = Math.round(bitmap.height * scale);
        canvas.getContext('2d').drawImage(bitmap, 0, 0, canvas.width, canvas.height);
        const encode = (type) => new Promise((done) => { canvas.toBlob(done, type, 0.85); });
        // PNG keeps a logo's transparency; a photograph is far smaller as a JPEG.
        data = file.type === 'image/png' ? await encode('image/png') : null;
        if (!data || data.size > texts.mail.max_bytes) {
          data = await encode('image/jpeg');
          name = name.replace(/\.\w+$/, '.jpg');
        }
      }
    }
    const form = new FormData();
    form.append('name', name.replace(/\.\w+$/, '').slice(0, 60));
    form.append('file', data, name);
    return api('/api/icons?purpose=mail', { method: 'POST', body: form });
  }

  /** picture uploads one and puts it where the caret is. */
  async function picture(file) {
    try {
      const stored = await upload(file);
      const at = caret; // the upload took a while, and the mail may have been drawn again
      if (at && !at.region.isConnected) caret = null;
      place(`<img src="/api/icons/${stored.id}" data-ref="upload:${stored.id}" alt="${esc(stored.name)}">`, true);
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  /** link makes the selection a link, or writes the address where nothing is selected. */
  function link(url, variable = '') {
    if (!url) return;
    const doc = back(true);
    if (!doc) return;
    if (doc.getSelection().isCollapsed) {
      place(`<a href="${esc(url)}"${variable ? ` data-href="${variable}"` : ''}>${esc(variable ? t('mail.link.label') : url)}</a>`, true);
    } else {
      doc.execCommand('createLink', false, url);
      for (const a of caret.region.querySelectorAll('a')) {
        if (a.getAttribute('href') === url && doc.getSelection().containsNode(a, true)) {
          if (variable) a.dataset.href = variable; else delete a.dataset.href;
        }
      }
      remember(doc);
      store(caret.region);
    }
    closeDrop();
  }

  // ------------------------------------------------------------------- the events

  host.oninput = (e) => {
    const el = e.target;
    const data = el.dataset;
    if (data.colour) set(data.colour, el.value);
    else if (data.image === 'width' && picked) {
      picked.setAttribute('width', el.value);
      store(picked.closest('[data-region]'));
    } else if (data.image === 'alt' && picked) {
      picked.alt = el.value;
      store(picked.closest('[data-region]'));
    }
  };

  host.onchange = async (e) => {
    const el = e.target;
    const data = el.dataset;
    if (el.id === 'mail-event') {
      event = el.value;
      caret = null;
      [past, future] = [[], []];
      choose(null);
      closeDrop();
      mark();
      side();
      void drawSamples();
      redraw(0);
    } else if (data.mail) set(data.mail, el.value);
    else if (data.show) set(`mail_${data.show}_hide`, el.checked ? '' : 'true');
    else if (data.block !== undefined) run('formatBlock', `<${el.value}>`);
    else if (data.size !== undefined) resize(el.value === '15' ? 0 : Number(el.value));
    else if (data.own === 'ink') run('foreColor', el.value);
    else if (data.own === 'marker') run('hiliteColor', el.value);
    else if (data.names !== undefined) { names = el.checked; showNames(); } else if (data.side !== undefined) { listOpen = el.checked; side(); }
    if (!data.upload || !el.files?.[0]) return;
    const file = el.files[0];
    el.value = '';
    if (data.upload === 'body') { void picture(file); return; }
    try {
      set('mail_logo', `upload:${(await upload(file)).id}`);
    } catch (err) {
      toast(err.message, 'error');
    }
  };

  // A button must not take the caret out of the mail.
  $('.mail-ribbon').addEventListener('mousedown', (e) => { if (e.target.closest('button')) e.preventDefault(); });
  $('#mail-side').addEventListener('mousedown', (e) => { if (e.target.closest('button')) e.preventDefault(); });

  host.onkeydown = (e) => {
    if (e.key === 'Escape' && !drop.hidden) {
      e.preventDefault();
      e.stopPropagation();
      closeDrop();
      back();
    } else if (e.key === 'Enter' && e.target.id === 'mail-link') {
      e.preventDefault();
      link(address(e.target.value));
    } else if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && e.target.matches('.mail-ribbon button')) {
      const row = [...e.target.closest('.mail-tabs, .mail-panel, .mail-drop').querySelectorAll('button:not([disabled]), select:not([disabled])')];
      row[(row.indexOf(e.target) + (e.key === 'ArrowRight' ? 1 : -1) + row.length) % row.length].focus();
      e.preventDefault();
    }
  };

  const address = (typed) => {
    const url = typed.trim();
    if (!url || /^(https?:\/\/|mailto:)/i.test(url)) return url;
    return /^[^\s/@]+@[^\s/@]+$/.test(url) ? `mailto:${url}` : `https://${url.replace(/^\w+:\/*/, '')}`;
  };

  const pressed = (button, selector) => { for (const b of host.querySelectorAll(selector)) b.setAttribute('aria-pressed', String(b === button)); };

  host.onclick = (e) => {
    const el = e.target.closest('button, [data-logo]');
    if (!el || !host.contains(el)) {
      if (!e.target.closest('.mail-drop, label')) closeDrop();
      return;
    }
    const data = el.dataset;
    if (data.tab) openTab(data.tab);
    else if (data.drop) { if (!drop.hidden && drop.dataset.menu === data.drop) closeDrop(); else openDrop(data.drop, el); } else if (data.variable) { closeDrop(); insertVariable(data.variable); } else if (data.insert) run('insertText', data.insert);
    else if (data.ink !== undefined) { closeDrop(); ink('foreColor', data.ink); } else if (data.marker !== undefined) { closeDrop(); ink('hiliteColor', data.marker); } else if (data.tool === 'rule') run('insertHorizontalRule');
    else if (data.tool === 'table') insertVariable(event === 'report' ? 'REPORT' : 'FACTS');
    else if (data.tool === 'code') code(); else if (data.tool === 'clear') clear(); else if (data.tool === 'undo' || data.tool === 'redo') step(data.tool === 'undo'); else if (data.tool) run(data.tool);
    else if (data.sample) void applySample(data.sample);
    else if (data.template) set('mail_template', data.template === texts.mail.templates[0] ? '' : data.template);
    else if (data.logo === '' || data.logo === 'none') set('mail_logo', data.logo);
    else if (data.view) {
      pressed(el, '[data-view]');
      $('.mail-edit').classList.toggle('is-viewing', data.view === 'mail');
      choose(null);
      closeDrop();
      side();
      redraw(0);
    } else if (data.width) {
      pressed(el, '[data-width]');
      $('.mail-paper').classList.toggle('is-phone', data.width === 'phone');
    } else if (data.scheme !== undefined) {
      pressed(el, '[data-scheme]');
      scheme = data.scheme;
      redraw(0);
    } else if (data.act === 'link') link(address($('#mail-link').value));
    else if (data.act === 'link-sensor') link(values.URL, '%URL%');
    else if (data.act === 'unlink') { closeDrop(); unlink(); } else if (data.act === 'remove') remove();
    else if (data.act === 'side') { listOpen = false; side(); } else if (data.act === 'clear') {
      for (const part of PARTS) delete draft[key(part)];
      caret = null;
      mark();
      redraw(0);
    } else if (data.act === 'colours') {
      for (const name of Object.keys(COLOURS)) delete draft[name];
      mark();
      redraw(0);
    } else if (data.act === 'reset') {
      for (const name of Object.keys(draft)) if (name.startsWith('mail_')) delete draft[name];
      for (const input of host.querySelectorAll('[data-mail]')) input.value = '';
      mark();
      redraw(0);
    }
  };

  /** clear takes the formatting off the selection, or off the paragraph without one. */
  function clear() {
    const doc = back(true);
    if (!doc) return;
    const at = doc.getSelection();
    const { anchorNode: node, anchorOffset: offset, isCollapsed: point } = at;
    const block = (node.nodeType === 1 ? node : node.parentElement).closest(chat ? '[data-region] > div' : 'p, li, h1, h2, h3');
    busy = true;
    if (point && (block || chat)) at.selectAllChildren(block || caret.region);
    doc.execCommand('removeFormat');
    if (!chat) doc.execCommand('formatBlock', false, '<p>');
    busy = false;
    if (point) {
      if (node.isConnected) at.collapse(node, Math.min(offset, node.length ?? node.childNodes.length));
      else at.collapseToEnd();
    }
    remember(doc);
    store(caret.region);
  }

  /** ink colours the selection, or takes its colour away. */
  function ink(command, colour) {
    if (colour) { run(command, colour); return; }
    const el = caret?.region || region('body');
    const css = el.ownerDocument.defaultView.getComputedStyle(el);
    run(command, command === 'foreColor' ? hex(css.color) : 'transparent');
  }

  /** unlink works on the whole link the caret stands in. */
  function unlink() {
    const doc = back(true);
    const at = doc?.getSelection();
    const a = at && (at.anchorNode.nodeType === 1 ? at.anchorNode : at.anchorNode.parentElement).closest('a');
    if (a && at.isCollapsed) { at.selectAllChildren(a); remember(doc); }
    run('unlink');
  }

  document.addEventListener('selectionchange', function follow() {
    if (!host.contains($('.mail-edit')) || !host.isConnected) document.removeEventListener('selectionchange', follow);
    else remember(document);
  });

  if (!chat) {
    listen($('#mail-subject'));
    $('#mail-subject').setAttribute('aria-labelledby', 'mail-subject-label');
  }
  mark();
  side();
  note();
  redraw(0);
  return { draft };
}
