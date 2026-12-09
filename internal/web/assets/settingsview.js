// The settings page's own furniture: the overview it opens with, and the
// pickers that let the appearance be chosen by looking rather than by reading.
//
// Everything here is a pure function of what it is handed and returns markup.
// The page's listeners stay where they were, in app.js, delegated from
// #settings-body: every control drawn here is an <input data-setting> or a
// button with a data-* hook that app.js already knows how to answer.

import { t } from './i18n.js';
import { esc } from './charts.js';

// One line icon per tile on the overview, drawn on a 24-unit grid so they sit
// next to each other at one weight. Stroked, not filled: the bubble behind
// each one carries the colour.
const ICONS = {
  look: '<path d="M12 3a9 9 0 1 0 0 18c1.1 0 1.6-.8 1.6-1.6 0-.5-.2-.8-.5-1.2-.3-.4-.5-.7-.5-1.2 0-.9.7-1.6 1.6-1.6H16a5 5 0 0 0 5-5c0-4-4-7.4-9-7.4Z"/><circle cx="7.5" cy="11" r="1.2"/><circle cx="10.5" cy="7" r="1.2"/><circle cx="15.5" cy="7.5" r="1.2"/>',
  widgets: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
  monitor: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
  channels: '<path d="M6 8a6 6 0 1 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.9 1.9 0 0 0 3.4 0"/>',
  status: '<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="m8.6 13.5 6.8 4M15.4 6.5l-6.8 4"/>',
  access: '<circle cx="9" cy="8" r="4"/><path d="M2 21a7 7 0 0 1 14 0M16 3.1a4 4 0 0 1 0 7.8M22 21a7 7 0 0 0-4.5-6.5"/>',
  backup: '<rect x="2" y="3" width="20" height="5" rx="1.5"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8M10 12h4"/>',
  help: '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4"/><path d="m4.9 4.9 4.3 4.3M14.8 14.8l4.3 4.3M14.8 9.2l4.3-4.3M4.9 19.1l4.3-4.3"/>',
  map: '<path d="m9 4-6 2v14l6-2 6 2 6-2V4l-6 2-6-2ZM9 4v14M15 6v14"/>',
  shield: '<path d="M12 3 4.5 6v5.5c0 4.6 3.2 8.4 7.5 9.5 4.3-1.1 7.5-4.9 7.5-9.5V6Z"/><path d="m9 12 2.2 2.2L15.5 10"/>',
  home: '<path d="m3 11 9-8 9 8v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1Z"/>',
  server: '<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  moon: '<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5Z"/>',
  auto: '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/>',
  overview: '<rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/>',
};

/** icon draws one of the line icons above. */
export function icon(name, cls = '') {
  return `<svg class="sv-icon${cls ? ` ${cls}` : ''}" viewBox="0 0 24 24" aria-hidden="true">${ICONS[name] || ''}</svg>`;
}

/** bubble is an icon on a tinted square in its category's colour. */
export function bubble(name, cat, size = '') {
  return `<span class="sv-bubble cat-${cat}${size ? ` sv-bubble-${size}` : ''}">${icon(name)}</span>`;
}

// The font each "Aa" card is set in. The default face shows its headline
// partner, because that is the face the reader will notice in the interface.
const FONT_FACE = {
  instrument: '"Bricolage Grotesque", "Instrument Sans", sans-serif',
  geist: '"Geist", sans-serif',
  onest: '"Onest", sans-serif',
  plex: '"IBM Plex Sans", sans-serif',
  atkinson: '"Atkinson Hyperlegible Next", sans-serif',
  system: 'ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif',
};

// The swatch of each accent. These are the dark theme's values; the light
// theme's are deeper versions of the same hue, and one dot is enough to pick it.
const ACCENT_SWATCH = {
  azure: '#8fb4ff', violet: '#b79cff', emerald: '#34d399',
  amber: '#fbbf24', rose: '#fb7185', slate: '#94a3b8',
};

/**
 * radio is one visual choice: a real radio button, hidden but focusable, inside
 * a label whose look is the choice. The name is per group and per place, so a
 * quick switch on the overview and the same picker in Look do not share a set.
 */
function radio(setting, value, current, place, body, cls, label) {
  return `
    <label class="sv-pick ${cls}"${label ? ` title="${esc(label)}"` : ''}>
      <input type="radio" class="sv-radio" name="sv-${place}-${setting}" data-setting="${setting}"
             value="${esc(value)}"${value === current ? ' checked' : ''}${label ? ` aria-label="${esc(label)}"` : ''}>
      ${body}
    </label>`;
}

// What each theme's little picture is painted in: page, card, headline.
// "auto" is drawn half light, half dark by the stylesheet.
const SHOT = {
  light: ['#e9eef6', '#ffffff', '#101a30'],
  mist: ['#eceef1', '#ffffff', '#16191f'],
  dark: ['#0d1220', '#1a2336', '#eaf0f8'],
  black: ['#000000', '#141417', '#f3f3f5'],
  graphite: ['#16171a', '#25262b', '#ededf0'],
  forest: ['#08130f', '#142821', '#e5f2ec'],
  plum: ['#130e1b', '#231b31', '#f1ebf8'],
};

function shotStyle(theme) {
  const c = SHOT[theme];
  return c ? `--shot-bg:${c[0]};--shot-card:${c[1]};--shot-head:${c[2]}` : '';
}

/** row is one setting: its name on the left, its choice on the right. */
function row(label, body, cls = '', help = '') {
  return `
    <div class="sv-row${cls ? ` ${cls}` : ''}">
      <div class="sv-label">${esc(label)}${help}</div>
      <div class="sv-control">${body}</div>
    </div>`;
}

/**
 * appearance is the Look category's first panel, drawn as pictures: the theme
 * as a small dashboard in its own colours, the accent as dots, the faces as
 * "Aa" in each face, density as two stacks of lines.
 *
 * The language stays a <select>: a list of language names is a list, and the
 * account menu offers the same control.
 */
export function appearance(ctx) {
  const { ui, themes: themeList, accents, fonts, layouts, layoutIcons, languages, nameOf, helpButton } = ctx;
  const shot = (theme) => `
    <span class="sv-shot sv-shot-${theme}" style="${shotStyle(theme)}" aria-hidden="true">
      <i class="sv-shot-h"></i><i class="sv-shot-c"></i>
      <span class="sv-shot-l"><s></s><s></s><s></s><s class="w"></s></span>
    </span>`;
  const themes = themeList.map((v) =>
    radio('theme', v, ui.theme, 'look', `${shot(v)}<span class="sv-cap">${esc(t(`settings.theme.${v}`))}</span>`, 'sv-theme')).join('');
  const swatches = accents.map((v) =>
    radio('accent', v, ui.accent, 'look',
      `<span class="sv-swatch" style="--swatch:${ACCENT_SWATCH[v] || '#8fb4ff'}"></span>`,
      'sv-dot', t(`settings.accent.${v}`))).join('');
  const faces = fonts.map((v) =>
    radio('font', v, ui.font, 'look',
      `<span class="sv-aa" style="font-family:${FONT_FACE[v]}">Aa</span><span class="sv-cap">${esc(fontName(v))}</span>`,
      'sv-font', t(`settings.font.${v}`))).join('');
  const modes = [['simple', 'home', 'monitor'], ['advanced', 'server', 'look']].map(([v, ic, cat]) =>
    radio('mode', v, ui.mode, 'look',
      `${bubble(ic, cat, 'sm')}<span><b>${esc(t(`settings.mode.${v}`))}</b><span class="sv-sub">${esc(t(`settings.modeBlurb.${v}`))}</span></span>`,
      'sv-mode')).join('');
  const density = ['comfortable', 'compact'].map((v) =>
    radio('density', v, ui.density, 'look',
      `<span class="sv-bars sv-bars-${v}" aria-hidden="true"><i></i><i></i><i></i>${v === 'compact' ? '<i></i><i></i>' : ''}</span><span class="sv-cap">${esc(t(`settings.density.${v}`))}</span>`,
      'sv-density')).join('');
  const views = layouts.map((v) =>
    radio('layout', v, ui.layout, 'look',
      `${layoutIcons[v]}<span>${esc(t(`settings.layout.${v}`))}</span>`, 'sv-seg')).join('');

  return `
    <section class="panel sv-panel" data-panel="appearance" data-group="look">
      <div class="panel-head">
        <h2>${esc(t('settings.appearance'))}</h2>
        <p class="panel-hint">${esc(t('settings.appearanceHint'))}</p>
      </div>
      <div class="sv-rows">
        ${row(t('settings.theme'), `<div class="sv-picks">${themes}</div>`)}
        ${row(t('settings.accent'), `<div class="sv-picks sv-dots">${swatches}</div>`, 'adv-hide')}
        ${row(t('settings.font'), `<div class="sv-picks">${faces}</div>`)}
        ${row(t('settings.mode'), `<div class="sv-picks sv-modes">${modes}</div>`, '', helpButton('settings.modeHint'))}
        ${row(t('settings.density'), `<div class="sv-picks">${density}</div>`, 'adv-hide')}
        ${row(t('settings.layout'), `<div class="sv-segs">${views}</div>`, 'adv-hide')}
        ${row(t('settings.language'), `
          <label class="sv-select">
            <select data-setting="language" aria-label="${esc(t('settings.language'))}">
              ${languages.map((code) => `<option value="${code}"${code === ui.language ? ' selected' : ''}>${esc(nameOf(code))}</option>`).join('')}
            </select></label>`)}
      </div>
    </section>`;
}

/** fontName is the short name on an "Aa" card; the catalogue's is a sentence. */
function fontName(v) {
  return t(`settings.fontShort.${v}`);
}

/**
 * hub is the page the settings open with: the three switches people reach for
 * most, and a tile per area that says in one line what is there and shows how
 * it stands right now.
 *
 * A tile is a button. Most open a category of this page; the notifications tile
 * opens the Channels view, which is where channels have always lived.
 */
export function hub(ctx) {
  const { ui, tiles, languages, nameOf, themes = [] } = ctx;
  // The overview offers the four most asked-for themes; one chosen in Look
  // that is not among them is added, so the switch always shows what is on.
  const quickThemes = ['light', 'dark', 'black', 'auto'];
  if (themes.includes(ui.theme) && !quickThemes.includes(ui.theme)) quickThemes.splice(3, 0, ui.theme);
  const seg = (setting, values, label, icons = {}) => `
    <div class="sv-quick" role="radiogroup" aria-label="${esc(label)}">
      <span class="sv-quick-label">${esc(label)}</span>
      <span class="sv-quick-seg">
        ${values.map(([v, word]) => radio(setting, v, ui[setting], 'hub',
          `<span class="sv-quick-btn">${icons[v] ? icon(icons[v]) : ''}${esc(word)}</span>`, 'sv-quick-pick')).join('')}
      </span>
    </div>`;
  const quick = [
    seg('theme', quickThemes.map((v) => [v, t(`settings.theme.${v}`)]), t('settings.theme'),
      { light: 'sun', dark: 'moon', black: 'moon', auto: 'auto' }),
    seg('mode', ['simple', 'advanced'].map((v) => [v, t(`settings.mode.${v}`)]), t('settings.mode')),
    languages.length > 1 ? seg('language', languages.map((c) => [c, nameOf(c)]), t('settings.language')) : '',
  ].join('');

  const tile = (x) => `
    <button type="button" class="sv-tile cat-${x.cat}"
            ${x.route ? `data-hub-route="${x.route}"` : `data-hub-category="${x.category}"`}
            ${x.panel ? `data-hub-panel="${x.panel}"` : ''}>
      ${bubble(x.icon, x.cat)}
      <span class="sv-tile-title">${esc(x.title)}</span>
      <span class="sv-tile-text">${esc(x.text)}</span>
      ${x.lamps ? `<span class="sv-lamps" aria-hidden="true">${x.lamps}</span>` : ''}
      <span class="sv-facts">${x.facts.map((f) => `<span class="sv-fact${f.tone ? ` is-${f.tone}` : ''}">${f.tone ? '<i></i>' : ''}${esc(f.text)}</span>`).join('')}</span>
    </button>`;

  return `
    <section class="sv-hub" data-hub>
      <p class="sv-hub-lead">${esc(t('settings.hubLead'))}</p>
      <div class="sv-quicks">${quick}</div>
      <div class="sv-tiles">${tiles.map(tile).join('')}</div>
    </section>`;
}
