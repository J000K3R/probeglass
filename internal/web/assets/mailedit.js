/**
 * The mail editor: a template, a look and the words of every message on the left,
 * and the mail as it will arrive on the right.
 *
 * It edits a draft, which is a plain copy of the channel's `mail_…` and text
 * settings, and hands that back when it is accepted. The mail itself is always drawn
 * by the server (`/api/channels/preview`), by the same code that sends the real one,
 * so there is no second renderer here that could disagree with it.
 */
import { t, language } from './i18n.js';

const EMOJI = ['🔴', '🟢', '🟡', '🔵', '⚠️', '✅', '❌', '🚨', '🔔', '📢', '🎉', '👍',
  '🔧', '🛠️', '🔥', '💾', '🖥️', '🖨️', '📡', '🌐', '🔌', '🔋', '🌡️', '🐳',
  '🏠', '📦', '📊', '📈', '📉', '⏱️', '📅', '🔒', '😴', '🤖', '👋', 'ℹ️'];

/** What a colour input shows while the template's own colour is used. */
const COLOURS = { mail_colour_down: '#ff5c6c', mail_colour_up: '#3ddc97', mail_colour_info: '#8fb4ff', mail_colour_button: '#2f5fe0' };

const PARTS = ['title', 'headline', 'body'];

/** isMailSetting says whether a channel setting is one this editor looks after. */
export const isMailSetting = (key) => /^(mail_|(title|body|headline)_template)/.test(key);

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);

/**
 * mountMailEditor draws the editor into host and returns its controller.
 *
 * channel() is the channel as the form behind has it (its type, language and server);
 * texts is the answer of /api/message-texts.
 */
export function mountMailEditor(host, { api, toast, docsURL, linked, texts, channel, config }) {
  const draft = Object.fromEntries(Object.entries(config).filter(([key]) => isMailSetting(key)));
  let event = texts.messages[0].event;
  let timer = 0;
  let turn = 0;
  const $ = (selector) => host.querySelector(selector);

  const base = channel();
  const messageLanguage = base.config.language || texts.language;
  // 'any' is the text of every alert without one of its own. It has the variables of
  // an outage and is shown as one.
  const builtIn = () => texts.messages.find((m) => m.event === (event === 'any' ? 'down' : event));
  const key = (part, ev = event) => `${part}_template${ev === 'any' ? '' : `_${ev}`}`;

  const set = (name, value) => {
    if (value) draft[name] = value; else delete draft[name];
    refresh();
  };

  const render = () => {
    const body = channel();
    const words = { ...draft };
    if (event === 'any') for (const part of PARTS) delete words[key(part, 'down')];
    return api('/api/channels/preview', { method: 'POST', body: { ...body, config: { ...body.config, ...words }, event: builtIn().event } });
  };

  const field = (label, control, hint = '') => `<label class="field"><span>${esc(label)}</span>${control}${hint ? `<small class="muted">${esc(hint)}</small>` : ''}</label>`;
  const text = (name, placeholder) => `<input type="text" data-mail="${name}" value="${esc(draft[name])}" placeholder="${esc(placeholder)}" autocomplete="off">`;
  const pick = (name, options) => `<select data-mail="${name}">${options.map(([value, label]) =>
    `<option value="${esc(value)}"${(draft[name] || '') === value ? ' selected' : ''}>${esc(label)}</option>`).join('')}</select>`;
  const hide = (name, label) => `<label class="field check"><input type="checkbox" data-mail-hide="${name}"${draft[name] ? '' : ' checked'}><span>${esc(label)}</span></label>`;

  host.innerHTML = `<div class="mail-edit">
    <div class="mail-controls">
      <h3>${esc(t('mail.template'))}</h3>
      <div class="mail-gallery" role="radiogroup" aria-label="${esc(t('mail.template'))}">${texts.mail.templates.map((id) => `
        <button type="button" role="radio" class="mail-card" data-template="${esc(id)}">
          <span class="mail-thumb" aria-hidden="true"><iframe sandbox="" tabindex="-1" loading="lazy" title=""></iframe></span>
          <strong>${esc(t(`mail.template.${id}`))}</strong><small>${esc(t(`mail.template.${id}.hint`))}</small>
        </button>`).join('')}</div>

      <h3>${esc(t('mail.words'))}</h3>
      ${field(t('channels.message.which'), `<select id="mail-event">${texts.messages.map((m) => `<option value="${esc(m.event)}"></option>`).join('')}<option value="any"></option></select>`)}
      <p class="muted small" id="mail-any" hidden>${esc(t('channels.message.anyHint'))}</p>
      ${field(t('mail.subject'), '<input type="text" id="mail-title" autocomplete="off">')}
      ${field(t('mail.headline'), '<input type="text" id="mail-headline" autocomplete="off">', t('mail.headlineHint'))}
      <div class="field"><label for="mail-body"><span>${esc(t('channels.message.body'))}</span></label>
        <div class="mail-tools" role="toolbar" aria-label="${esc(t('mail.format'))}">
          <button type="button" class="btn btn-small" data-tool="bold" title="${esc(t('mail.bold'))}"><b>B</b></button>
          <button type="button" class="btn btn-small" data-tool="italic" title="${esc(t('mail.italic'))}"><i>I</i></button>
          <button type="button" class="btn btn-small" data-tool="heading">${esc(t('mail.heading'))}</button>
          <button type="button" class="btn btn-small" data-tool="list">${esc(t('mail.list'))}</button>
          <button type="button" class="btn btn-small" data-tool="link">${esc(t('mail.link'))}</button>
          <label class="btn btn-small mail-file">${esc(t('mail.image'))}<input type="file" accept="image/png,image/jpeg,image/gif" data-upload="body"></label>
        </div>
        <textarea id="mail-body" rows="8"></textarea></div>
      <div class="message-actions">
        <button type="button" class="btn btn-small" data-act="insert">${esc(t('channels.message.insert'))}</button>
        <button type="button" class="btn btn-small" data-act="clear">${esc(t('channels.message.clear'))}</button>
      </div>
      <details open><summary>${esc(t('channels.message.variables'))}</summary>
        <p class="muted small">${esc(t('channels.message.variablesHint'))}
          <a href="${esc(docsURL('concepts/alerts#message-templates'))}" target="_blank" rel="noopener noreferrer">${esc(t('channels.message.docs'))}</a></p>
        <ul class="message-vars" id="mail-vars"></ul></details>
      <details><summary>${esc(t('mail.emoji'))}</summary>
        <div class="mail-emoji">${EMOJI.map((e) => `<button type="button" data-insert="${e}">${e}</button>`).join('')}</div></details>

      <h3>${esc(t('mail.look'))}</h3>
      <div class="field"><span>${esc(t('mail.logo'))}</span><div class="message-actions">
        <button type="button" class="btn btn-small" data-logo="">${esc(t('mail.logo.default'))}</button>
        <button type="button" class="btn btn-small" data-logo="none">${esc(t('mail.logo.none'))}</button>
        <label class="btn btn-small mail-file" data-logo="own">${esc(t('mail.logo.own'))}<input type="file" accept="image/png,image/jpeg,image/gif" data-upload="logo"></label>
      </div></div>
      <div class="grid-2">
        ${field(t('mail.brand'), text('mail_brand', 'ProbeGlass'))}
        ${field(t('mail.button'), text('mail_button', t('mail.button.default')))}
      </div>
      ${field(t('mail.footer'), text('mail_footer', t('mail.footer.default')))}
      <div class="mail-checks">
        ${hide('mail_brand_hide', t('mail.show.brand'))}${hide('mail_button_hide', t('mail.show.button'))}${hide('mail_footer_hide', t('mail.show.footer'))}
      </div>
      <div class="grid-2">
        ${field(t('mail.facts'), pick('mail_facts', [['', t('mail.facts.auto')], ['always', t('mail.facts.always')], ['never', t('mail.facts.never')]]))}
        ${field(t('mail.font'), pick('mail_font', [['', t('mail.font.auto')], ...texts.mail.fonts.map((f) => [f, t(`mail.font.${f}`)])]))}
        ${field(t('mail.scheme'), pick('mail_scheme', [['', t('mail.scheme.auto')], ['light', t('mail.scheme.light')], ['dark', t('mail.scheme.dark')]]))}
      </div>
      <div class="mail-colours">${Object.keys(COLOURS).map((name) => `<label class="field"><span>${esc(t(name.replace('mail_colour_', 'mail.colour.')))}</span>
        <input type="color" data-colour="${name}"></label>`).join('')}
        <button type="button" class="btn btn-small" data-act="colours">${esc(t('mail.colour.reset'))}</button></div>
      <p><button type="button" class="btn btn-small" data-act="reset">${esc(t('mail.reset'))}</button></p>
    </div>
    <div class="mail-preview">
      <div class="mail-preview-head"><p><small class="muted">${esc(t('mail.subject'))}</small><strong id="mail-subject"></strong></p>
        <div class="mail-width"><button type="button" class="btn btn-small" data-width="desktop" aria-pressed="true">${esc(t('mail.width.desktop'))}</button>
          <button type="button" class="btn btn-small" data-width="phone" aria-pressed="false">${esc(t('mail.width.phone'))}</button></div></div>
      <p class="form-error" id="mail-problem" role="alert"></p>
      ${linked ? '' : `<p class="muted small">${esc(t('mail.noAddress'))} <a href="${esc(docsURL('configuration/environment'))}" target="_blank" rel="noopener noreferrer">${esc(t('settings.link.docs'))}</a></p>`}
      <div class="mail-frame"><iframe id="mail-page" sandbox="" title="${esc(t('channels.message.preview'))}"></iframe></div>
    </div>
  </div>`;

  /** showEvent fills the text boxes with the chosen message. */
  function showEvent() {
    $('#mail-any').hidden = event !== 'any';
    const own = builtIn().texts[messageLanguage] || builtIn().texts.en;
    $('#mail-title').value = draft[key('title')] || '';
    $('#mail-title').placeholder = draft.title_template && event !== 'report' ? draft.title_template : own.title;
    $('#mail-headline').value = draft[key('headline')] || '';
    $('#mail-body').value = draft[key('body')] || '';
    $('#mail-body').placeholder = draft.body_template && event !== 'report' ? draft.body_template : own.body;
    $('#mail-vars').innerHTML = builtIn().variables.map((name) => `<li>
      <button type="button" data-insert="%${name}%">%${name}%</button> <span>${esc(t(`channels.var.${name}`))}</span></li>`).join('');
  }

  /** mark shows what is chosen, on the controls that are not inputs. */
  function mark() {
    const template = draft.mail_template || texts.mail.templates[0];
    for (const card of host.querySelectorAll('[data-template]')) card.setAttribute('aria-checked', String(card.dataset.template === template));
    const logo = draft.mail_logo === undefined ? '' : draft.mail_logo === 'none' ? 'none' : 'own';
    for (const el of host.querySelectorAll('[data-logo]')) el.classList.toggle('is-on', el.dataset.logo === logo);
    for (const input of host.querySelectorAll('[data-colour]')) input.value = draft[input.dataset.colour] || COLOURS[input.dataset.colour];
    for (const option of $('#mail-event').options) {
      const own = PARTS.some((part) => draft[key(part, option.value)]);
      option.textContent = t(`channels.message.${option.value}`) + (own ? ` (${t('channels.message.own')})` : '');
    }
  }

  /** refresh draws the mail again, a moment after the last change. */
  function refresh() {
    mark();
    clearTimeout(timer);
    timer = setTimeout(async () => {
      const mine = ++turn;
      try {
        const out = await render();
        if (mine !== turn || !host.isConnected) return; // a newer one is on its way
        $('#mail-page').srcdoc = out.html;
        $('#mail-subject').textContent = out.title;
        $('#mail-problem').textContent = '';
      } catch (err) {
        if (mine === turn && host.isConnected) $('#mail-problem').textContent = err.message;
      }
    }, 250);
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

  /** insert puts something where the cursor stands, around what is selected. */
  function insert(box, before, after = '', placeholder = '') {
    const chosen = box.value.slice(box.selectionStart, box.selectionEnd) || placeholder;
    const from = box.selectionStart;
    box.setRangeText(before + chosen + after, from, box.selectionEnd, 'end');
    if (chosen === placeholder && placeholder) box.setSelectionRange(from + before.length, from + before.length + chosen.length);
    box.focus();
    box.dispatchEvent(new Event('input', { bubbles: true }));
  }

  /** lineStart is insert for what belongs at the beginning of a line. */
  function lineStart(box, before, placeholder) {
    const fresh = box.selectionStart > 0 && box.value[box.selectionStart - 1] !== '\n' ? '\n' : '';
    insert(box, fresh + before, '', placeholder);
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

  let last = null; // the box variables and emoji go into
  $('.mail-edit').addEventListener('focusin', (e) => {
    if (e.target.matches('#mail-title, #mail-headline, #mail-body, [data-mail="mail_footer"], [data-mail="mail_button"], [data-mail="mail_brand"]')) last = e.target;
  });

  host.oninput = (e) => {
    const el = e.target;
    const part = { 'mail-title': 'title', 'mail-headline': 'headline', 'mail-body': 'body' }[el.id];
    if (part) set(key(part), el.value.trim() ? el.value : '');
    else if (el.dataset.mail) set(el.dataset.mail, el.value.trim());
    else if (el.dataset.mailHide) set(el.dataset.mailHide, el.checked ? '' : 'true');
    else if (el.dataset.colour) set(el.dataset.colour, el.value);
  };

  host.onchange = async (e) => {
    const el = e.target;
    if (el.id === 'mail-event') {
      event = el.value;
      showEvent();
      refresh();
      return;
    }
    if (!el.dataset.upload || !el.files?.[0]) return;
    const file = el.files[0];
    el.value = '';
    try {
      const icon = await upload(file);
      if (el.dataset.upload === 'logo') set('mail_logo', `upload:${icon.id}`);
      else lineStart($('#mail-body'), `![${icon.name.replace(/[[\]|]/g, ' ')}](upload:${icon.id})`, '');
    } catch (err) {
      toast(err.message, 'error');
    }
  };

  host.onclick = (e) => {
    const el = e.target.closest('button, [data-logo]');
    if (!el || !host.contains(el)) return;
    const body = $('#mail-body');
    const data = el.dataset;
    if (data.template) set('mail_template', data.template === texts.mail.templates[0] ? '' : data.template);
    else if (data.insert) insert(last?.isConnected ? last : body, data.insert);
    else if (data.tool === 'bold') insert(body, '**', '**', t('mail.sample'));
    else if (data.tool === 'italic') insert(body, '*', '*', t('mail.sample'));
    else if (data.tool === 'heading') lineStart(body, '## ', t('mail.heading'));
    else if (data.tool === 'list') lineStart(body, '- ', t('mail.sample'));
    else if (data.tool === 'link') insert(body, '[', '](https://)', t('mail.sample'));
    else if (data.logo === '' || data.logo === 'none') set('mail_logo', data.logo);
    else if (data.width) {
      for (const b of host.querySelectorAll('[data-width]')) b.setAttribute('aria-pressed', String(b === el));
      $('.mail-frame').classList.toggle('is-phone', data.width === 'phone');
    } else if (data.act === 'insert') {
      const own = builtIn().texts[messageLanguage] || builtIn().texts.en;
      draft[key('title')] ||= own.title;
      draft[key('body')] ||= own.body;
      showEvent();
      refresh();
    } else if (data.act === 'clear') {
      for (const part of PARTS) delete draft[key(part)];
      showEvent();
      refresh();
    } else if (data.act === 'colours') {
      for (const name of Object.keys(COLOURS)) delete draft[name];
      refresh();
    } else if (data.act === 'reset') {
      for (const name of Object.keys(draft)) if (name.startsWith('mail_')) delete draft[name];
      for (const input of host.querySelectorAll('[data-mail]')) input.value = '';
      for (const input of host.querySelectorAll('[data-mail-hide]')) input.checked = true;
      refresh();
    }
  };

  showEvent();
  refresh();
  void gallery();
  return { draft };
}
