// ProbeGlass dashboard.
//
// Plain ES modules, no framework: the whole UI is a few hundred lines of DOM
// building on top of a REST API and one Server-Sent Events stream. State lives
// in one object, views are pure functions of it, and everything the user can
// type is escaped on the way into the DOM.

import * as dialogs from './dialogs.js';
import { isMailSetting, mountMailEditor } from './mailedit.js';
import { t, applyTranslations, setLanguage, available, nameOf, locale } from './i18n.js';
import * as C from './charts.js';
import { helpButton, helpButtonText, init as initHelp, overlayHost } from './tooltip.js';
import { mount as mountPasswordMeter } from './password.js';
import { start as startTour, TOUR_VERSION } from './tour.js';
import * as usersUI from './users.js';
import * as layouts from './layouts.js';
import * as mapUI from './map.js';
import * as placeUI from './placepick.js';
import * as userUI from './user.js';
import * as searchUI from './search.js';
import * as widgetsUI from './widgets.js';
import * as iconUI from './icons.js';
import * as settingsView from './settingsview.js';
import * as securityUI from './security.js';
import { bindTelegram, telegramPanel } from './telegram.js';

const esc = C.esc;

/**
 * ACCENTS are the colours this dashboard offers, for its own accent and for a
 * group's heading — one list, because they are one palette and a second copy would
 * be a colour that exists in one place and not in the other. The server sends the
 * same six names along with the groups; this is what a build that has not heard
 * from that route yet draws from.
 *
 * It is defined up here, above the state object that reads it: `const` is not
 * hoisted into usability, and a list declared further down would make the whole
 * module fail at the first line that touches it.
 */
const ACCENTS = ['azure', 'violet', 'emerald', 'amber', 'rose', 'slate'];

/**
 * FONTS are the faces the running text can be set in, in the order Settings offers
 * them. The same list as model.PrefFont's whitelist in the API: a face offered here
 * and refused there would be a choice that comes back as a failed save.
 */
const FONTS = ['instrument', 'geist', 'onest', 'plex', 'atkinson', 'system'];

// The themes, in the order the pickers show them: the system's choice, the two
// light ones, then the dark ones from the original night blue to true black.
// "dark" keeps its old name on the server so a stored choice keeps working.
const THEMES = ['auto', 'light', 'mist', 'dark', 'black', 'graphite', 'forest', 'plum'];

// ---------------------------------------------------------------------------
// state
// ---------------------------------------------------------------------------

const state = {
  session: null,
  summary: null,
  sensors: [],
  // recentIncidents is the handful the dashboard summary carries; incidents is
  // the full list the Incidents tab asks for.
  recentIncidents: [],
  incidents: [],
  // certificates is the inventory: one row per HTTPS or TLS sensor that has
  // completed a handshake. It is loaded when the tab is opened rather than with
  // the summary, because it is a page nobody visits on every load.
  certificates: [],
  certFilter: 'all',
  channels: [],
  channelTypes: [],
  report: null,
  // The sites. They arrive with the summary rather than on their own request, so
  // every view that groups by place already has them by the time it draws.
  sites: [],
  // The groups, and what somebody has said about them: an icon, a colour, a place
  // in the order. A group exists because a sensor names it, so this list is a
  // superset of the headings the dashboard draws and never a requirement for one —
  // a sensor in a group with no row here is the ordinary state of a fresh
  // installation. They arrive with the summary for the same reason the sites do.
  groups: [],
  // The tags and what somebody has said about them, in the same shape as groups:
  // an icon, a colour, a place in the order. A tag exists because a sensor carries
  // it in its comma-separated list, so this is loaded on its own rather than with
  // the summary — the detail window draws the chips and the editor needs the list.
  tags: [],
  // The maintenance windows and the kinds the form may offer. Read on the settings
  // page, like the sites, because nowhere else draws them.
  windows: [],
  windowKinds: [],
  // mapHandle is the running map: it can be told that the sensors moved and it
  // can be torn down. It is a live element with its own listeners, not a string
  // of markup, so nothing else can dispose of it.
  mapHandle: null,
  // The accounts and the roles the server knows, both only ever filled for an
  // administrator. Everyone else reads them as empty lists and sees no user panel.
  users: [],
  roles: [],
  usersLoaded: false,
  // exampleData is the count behind the "Example data" panel: it decides whether
  // the removal button is there at all, and how much it says it will take.
  exampleData: null,
  // metricsToken is the read-only credential a Prometheus scraper uses. Empty
  // means the endpoint is off; it is only ever loaded for an administrator.
  metricsToken: '',
  // readKeys are the named read-only API keys, without their secrets, and
  // newReadKey is the one just made: its secret is shown until the panel is
  // redrawn for another reason, and never again after that.
  readKeys: [],
  backups: null,
  invites: [],
  newInvite: null,
  newReadKey: null,
  // statusPage is the public page the operator shares: its link, the sensors it
  // draws and whether it repeats a probe's words. Only an administrator's.
  statusPage: null,
  // settingsPanel is the panel a deep link asked for; the settings view uses it
  // to scroll there once it has been drawn, and then forgets it.
  settingsPanel: null,
  settings: null,
  // The colours a group may be given, as the server lists them. Defaulted to the
  // same six names so that the editor is complete before the first answer arrives.
  accents: ACCENTS,
  query: '',
  route: 'dashboard',
  detail: null,
  // pendingDetail is the sensor a deep link (#/sensor/12) asked for before the
  // summary that carries the sensors had arrived. Alert messages link straight
  // to the sensor that fired, and on a cold load that URL is the first thing to
  // run, so the request has to survive until there is something to open.
  pendingDetail: null,
  range: '24h',
  // incidentFilter is everything the filter line above the incident list is set
  // to. It is one object rather than four fields because the query is built from
  // it in one place, and because "is the filter doing anything" is a question
  // about the whole of it. The defaults are the un-filtered list.
  incidentFilter: { status: '', sensor: 0, range: 'all', query: '' },
  stream: null,
  // liveOn is what the last syncLive decided, so that turning the stream back on
  // can be told apart from the first decision of a page load. `undefined` means
  // nobody has decided yet.
  liveOn: undefined,
  refreshTimer: null,
  dirty: false,
  // settingsTab is which category of the settings page is on screen. Only the
  // chosen one is shown, so it is a real piece of state rather than a scroll
  // position — and it lives here, not on the account, because it is where the
  // person was reading rather than how they want the dashboard to look. It
  // outlives a renderSettings(), so an event that redraws the page does not
  // throw the reader out of the category they were in.
  settingsTab: '',
};

// mode decides how much of the interface is on screen: "simple" hides the
// advanced fields and areas, "advanced" shows everything. It is chosen at setup
// and switchable in settings, and the server is where it is stored.
const ui = {
  theme: 'auto', accent: 'azure', density: 'comfortable', layout: 'grid',
  language: 'en', mode: 'advanced', live: 'on', font: 'instrument',
  // The dashboard header. Defaulted here as well as on the server so that a
  // browser talking to a build that has not been rebuilt yet still shows the
  // header it has always shown instead of an empty strip.
  widgets: widgetsUI.DEFAULT_IDS.join(','),
  // The template card order, empty for alphabetical.
  template_order: '',
};

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

// Without a root they reach the closed dialogs too, which are not in the document.
const $ = (sel, root) => (root ? root.querySelector(sel) : dialogs.find(sel));
const $$ = (sel, root) => (root ? Array.from(root.querySelectorAll(sel)) : dialogs.findAll(sel));
dialogs.parkDialogs();

/**
 * when renders a timestamp from the server in the reader's own clock and
 * language, and passes anything it cannot parse through unchanged: a build
 * stamp is read to compare two builds, and "Invalid Date" would compare as well
 * as nothing at all.
 */
function when(value) {
  if (!value) return '—';
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? String(value) : at.toLocaleString(locale());
}

// A request that never comes back is the worst failure mode this dashboard can
// have: the page sits on a spinner and nothing says why. Every call therefore
// carries a deadline, and a call that hits it reports a message the user can act
// on instead of hanging forever.
const API_TIMEOUT_MS = 15000;

/**
 * Fetch JSON from the API, surfacing the server's error message.
 *
 * A FormData body is passed through as it is, with no Content-Type of ours: the
 * one place that happens is an icon upload, and the boundary that separates the
 * parts of a multipart body is chosen by the browser when it builds it. Setting
 * `application/json` here would make the file unreadable on the server, and setting
 * the type by hand is not possible either — the boundary is not known to this
 * function. Everything else is JSON, as it always was.
 */
async function api(path, { method = 'GET', body, timeout = API_TIMEOUT_MS, headers: extra = {} } = {}) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  const form = typeof FormData !== 'undefined' && body instanceof FormData;
  let res;
  try {
    res = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers: { ...(body === undefined || form ? {} : { 'Content-Type': 'application/json' }), ...extra },
      body: body === undefined ? undefined : (form ? body : JSON.stringify(body)),
      signal: controller.signal,
    });
  } catch (err) {
    // An abort here is our own deadline, not a decision by the server.
    if (controller.signal.aborted) throw new Error(t('common.timeout'));
    throw err;
  } finally {
    clearTimeout(timer);
  }
  let data = null;
  const text = await res.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    const error = new Error((data && data.error) || `${res.status} ${res.statusText}`);
    error.status = res.status;
    error.data = data;
    throw error;
  }
  return data;
}

function toast(message, kind = 'ok') {
  const node = document.createElement('div');
  node.className = `toast toast-${kind}`;
  node.textContent = message;
  toastHost().appendChild(node);
  setTimeout(() => node.classList.add('toast-out'), 3200);
  setTimeout(() => node.remove(), 3800);
}

/**
 * toastHost is where a toast is put.
 *
 * A modal <dialog> lives in the top layer and paints its backdrop over the whole
 * page, so a toast appended to the page's own container while a form is open is
 * drawn behind the dialog and never seen — which is exactly when the most
 * important one arrives, the result of the Test button. The toasts move into the
 * open dialog for as long as it is open, the same move the field help makes; the
 * rule for where an overlay goes lives in one place, tooltip.js.
 *
 * Inside a dialog the toasts need a container of their own: #toasts belongs to
 * the page and goes behind the dialog with everything else in it.
 */
function toastHost() {
  const page = $('#toasts');
  const host = overlayHost(page);
  if (host === page) return page;
  let inside = host.querySelector('.toasts');
  if (!inside) {
    inside = document.createElement('div');
    inside.className = 'toasts';
    inside.setAttribute('aria-live', 'polite');
    host.append(inside);
  }
  return inside;
}

function confirmDialog(message) {
  return window.confirm(message);
}

/**
 * sheet builds the controller for one `<dialog>` and its form.
 *
 * Every editor in the dashboard shares a dialog whose four bits of state have to
 * be reset between openings, because getting any of them wrong leaves the next
 * dialog carrying the last one's state. The delete button is the sharpest of
 * them: each editor that offers one injects it into the shared footer, and an
 * editor that does not offer one has to take it away again — otherwise "New
 * channel" opens with a live "Delete sensor" button under it.
 *
 * There are two of them rather than one, and that is not an accident of taste:
 * `showModal()` on a dialog that is already open throws, so a dialog opened from
 * inside another dialog cannot reuse it. Opening the site editor from the sensor
 * form could have closed the sensor form first and rebuilt it afterwards, but a
 * rebuilt sensor form is a form whose type select has to have its change handler
 * run again, whose option fields, channel ticks and open groups all have to be
 * carried over by hand — and every value missed on the way is silent loss. Two
 * dialogs cost one element and keep the form behind them untouched.
 */
function sheet({ dialog, form, title, body, error, save, cancel, x, test, footer }) {
  return {
    open({ title: heading, body: markup, mode, id = '', saveLabel, showTest = false, locked = false }) {
      const el = $(form);
      el.dataset.mode = mode;
      el.dataset.id = id === '' ? '' : String(id);
      el.dataset.locked = locked ? '1' : '';
      $(body).innerHTML = markup;
      $(error).textContent = '';
      $(error).classList.remove('is-ok');
      $(title).textContent = heading;
      applyTranslations($(dialog));
      // After applyTranslations, not before: the save button carries the generic
      // "Save" in its data-i18n, and this is the per-dialog word for it.
      $(save).textContent = saveLabel || t('common.save');
      if (test) $(test).hidden = !showTest;
      $(cancel).hidden = locked;
      $(x).hidden = locked;
      this.clearDanger();
      $(dialog).showModal();
      el.querySelector('input:not([disabled]):not([type="radio"]), select, textarea')?.focus();
    },

    /** danger puts a destructive action at the far left of the footer. */
    danger(label, onClick) {
      this.clearDanger();
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn btn-danger danger-delete';
      button.textContent = label;
      button.addEventListener('click', onClick);
      const el = $(footer);
      el.insertBefore(button, el.firstChild);
    },

    clearDanger() {
      $('.danger-delete')?.remove();
    },

    close() {
      $(dialog).close();
    },
  };
}

const modal = sheet({
  dialog: '#modal',
  form: '#modal-form',
  title: '#modal-title',
  body: '#modal-body',
  error: '#modal-error',
  save: '#modal-save',
  test: '#modal-test',
  cancel: '#modal-cancel',
  x: '#modal-x',
  footer: '#modal .sheet-foot',
});

/**
 * siteModal is the site editor, and it is the second dialog on purpose.
 *
 * Its own element means its own form, its own error line and its own footer, so
 * the sensor form underneath keeps every value it was holding when the window
 * opened over it — see the comment on `sheet`.
 */
const siteModal = sheet({
  dialog: '#modal-site',
  form: '#site-form',
  title: '#site-title',
  body: '#site-body',
  error: '#site-error',
  save: '#site-save',
  cancel: '#site-cancel',
  x: '#site-x',
});

/**
 * groupModal is the group editor, and it is the fourth dialog on purpose: its own
 * element means its own form and its own error line, so whatever was open
 * underneath keeps every value it was holding — see the comment on `sheet`.
 */
const groupModal = sheet({
  dialog: '#modal-group',
  form: '#group-form',
  title: '#group-title',
  body: '#group-body',
  error: '#group-error',
  save: '#group-save',
  cancel: '#group-cancel',
  x: '#group-x',
});

/** mailModal is the mail editor, over the channel form it writes back into. */
const mailModal = sheet({
  dialog: '#modal-mail',
  form: '#mail-form',
  title: '#mail-heading',
  body: '#mail-editor',
  error: '#mail-error',
  save: '#mail-save',
  cancel: '#mail-cancel',
  x: '#mail-x',
});

// A locked dialog has no way out but its own button: Escape would close it and
// take the only copy of whatever it is showing with it. The dashboard uses it for
// the recovery codes, which are shown exactly once.
//
// An open sensor-type chooser is the other case: Escape belongs to the panel
// first. Closing both at once would hide the field somebody was in the middle of
// choosing and take the rest of the half-filled sensor form with it.
$('#modal').addEventListener('cancel', (event) => {
  if ($('#modal-form').dataset.locked === '1') {
    event.preventDefault();
    return;
  }
  const panel = document.querySelector('#modal .type-panel:not([hidden]), #modal .pick-panel:not([hidden])');
  if (panel) {
    event.preventDefault();
    if (panel.classList.contains('type-panel')) {
      closeTypePanel(panel.closest('[data-type-field]'), { restoreFocus: true });
    } else {
      const field = panel.closest('[data-pick-field]');
      closePickPanel(field);
      field?.querySelector('[data-pick-open]')?.focus();
    }
  }
});

/**
 * users is the accounts and second-factor screen. It lives in its own module
 * because it is a screen's worth of dialogs that nothing but the settings panel
 * ever opens, and it is wired here rather than importing back into app.js so that
 * the dependency runs one way.
 */
const users = usersUI.mount({
  api,
  toast,
  modal,
  state,
  afterChange: async () => {
    // The session is what carries the signed-in account's own second-factor state
    // and how many recovery codes are left, and both are exactly what changes here.
    // It is also what greys out the API key for everybody below administrator, so
    // it is re-read rather than patched.
    state.session = await api('/api/session');
    Object.assign(ui, state.session.ui || {});
    // And the list itself is re-read, because a new account, a changed role, a
    // reset password and an account switched off are all rows in it. Without this
    // the table would go on showing what was there when the page was opened, and
    // the account somebody just created would not be in it.
    await loadUsers(true);
    await renderSettings();
  },
});

function simpleMode() {
  return (ui.mode || 'advanced') === 'simple';
}

// The roles the server knows, in the order that matters. Kept here so that the
// dashboard and the router agree on what "an operator" means; the server is still
// the one that decides, and a viewer who opens the console and sends the request
// anyway gets a 403.
const ROLE_RANK = { viewer: 1, operator: 2, admin: 3 };

/**
 * can reports whether the signed-in account may do what that role may do.
 *
 * It exists to grey controls out, not to hide them. A button that is present and
 * does nothing is worse than a grey one: the grey one explains itself. And the
 * API key, which has no account, is an administrator — the same rule the server
 * applies.
 */
function can(role) {
  if (!state.session?.authenticated) return false;
  const mine = state.session.user ? ROLE_RANK[state.session.user.role] || 0 : ROLE_RANK.admin;
  return mine >= (ROLE_RANK[role] || 0);
}

/** roleLabel names a role for a person to read. */
function roleLabel(role) {
  return t(`users.role.${role}`);
}

/**
 * denied is what a control a role may not use carries: disabled, with the reason
 * attached so that hovering says who to ask rather than nothing at all.
 */
function denied(role) {
  return can(role) ? '' : ` disabled title="${esc(t('common.needsRole', { role: roleLabel(role) }))}"`;
}

/**
 * applyRoleGating greys out the controls that live outside the parts of the page
 * the render functions rebuild.
 *
 * The cards and the settings panel are drawn from the current role each time they
 * are drawn, so they take care of themselves. The top bar and the empty state are
 * static markup from index.html, and they would keep whatever state they were
 * given at the first paint. Re-checking them after every refresh means a role
 * changed under a running dashboard — or simply a stale tab — corrects itself
 * instead of offering a button whose request comes back 403 for no visible reason.
 */
function applyRoleGating() {
  for (const [el, role, label] of [
    [$('#new-sensor'), 'admin', 'sensor.new'],
    [$('#new-channel'), 'admin', 'channels.new'],
    [$('#dashboard-new-sensor'), 'admin', 'sensor.new'],
  ]) {
    if (!el) continue;
    const blocked = !can(role);
    el.disabled = blocked;
    const why = blocked ? t('common.needsRole', { role: roleLabel(role) }) : t(label);
    el.title = blocked ? why : '';
    el.setAttribute('aria-label', why);
  }
}

/**
 * applyFold collapses the deep detail panels in simple mode and leaves them open
 * otherwise. It is the one place the fold is applied, so a panel added later
 * only needs the class. The hiding of whole fields is pure CSS
 * (`[data-mode="simple"] .adv-hide`) and needs no JavaScript at all — which is
 * what keeps the render functions free of mode checks.
 */
function applyFold() {
  const simple = simpleMode();
  for (const el of $$('details.adv-fold')) el.open = !simple;
}

function applyUIPreferences() {
  const root = document.documentElement;
  root.dataset.theme = ui.theme || 'auto';
  root.dataset.accent = ui.accent || 'azure';
  root.dataset.font = ui.font || 'instrument';
  root.dataset.density = ui.density || 'comfortable';
  root.dataset.layout = ui.layout || 'grid';
  root.dataset.mode = ui.mode || 'advanced';
  if (ui.language) setLanguage(ui.language);
  syncLayoutSwitcher();
  syncLive();
  applyFold();
  // Switching to simple mode hides parts of the settings page, and a category
  // whose panels have all just gone has to go with them.
  showSettingsCategory(state.settingsTab);
  // Last, and cheap: the strip keeps its signature and only redraws when the
  // list really changed, so handing it the stored value on every preference
  // change — a theme, an accent, a language — leaves the tiles, and the map's
  // viewport, exactly where they are.
  widgetsUI.setWidgets(widgetsUI.parse(ui.widgets));
}

// ---------------------------------------------------------------------------
// the layout switcher
// ---------------------------------------------------------------------------

// The five ways of looking at the same sensors. The order is the order of the
// buttons, and it is deliberately the order of growing structure: the plainest
// first, the most annotated last.
const LAYOUTS = ['grid', 'list', 'tree', 'wall', 'map'];

const LAYOUT_ICONS = {
  grid: '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><rect x="1" y="1" width="6" height="6" rx="1.2"/><rect x="9" y="1" width="6" height="6" rx="1.2"/><rect x="1" y="9" width="6" height="6" rx="1.2"/><rect x="9" y="9" width="6" height="6" rx="1.2"/></svg>',
  list: '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><rect x="1" y="2.5" width="14" height="2" rx="1"/><rect x="1" y="7" width="14" height="2" rx="1"/><rect x="1" y="11.5" width="14" height="2" rx="1"/></svg>',
  tree: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M2 3.5h4M2 8h7M2 12.5h7M8 3.5v9" stroke-linecap="round"/></svg>',
  wall: '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><rect x="1" y="3" width="4" height="3" rx="0.8"/><rect x="6" y="3" width="4" height="3" rx="0.8"/><rect x="11" y="3" width="4" height="3" rx="0.8"/><rect x="1" y="8" width="4" height="3" rx="0.8"/><rect x="6" y="8" width="4" height="3" rx="0.8"/><rect x="11" y="8" width="4" height="3" rx="0.8"/></svg>',
  map: '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M8 1.5a4.2 4.2 0 0 0-4.2 4.2c0 3 4.2 8.8 4.2 8.8s4.2-5.8 4.2-8.8A4.2 4.2 0 0 0 8 1.5Zm0 5.8a1.6 1.6 0 1 1 0-3.2 1.6 1.6 0 0 1 0 3.2Z"/></svg>',
};

/**
 * buildLayoutSwitcher fills the control, and rewires it only the first time.
 *
 * The listeners are on the container and delegated, so nothing has to be
 * rewired when a button's pressed state changes — and there is exactly one
 * handler however many times the view is redrawn.
 *
 * The markup, though, is rebuilt on every call. It carries a `title` and an
 * `aria-label` and a visible name per layout, all three from the catalogue, so a
 * control that is filled once and then left alone is a control that goes on
 * naming the layouts in the language the page was loaded in. It is called again
 * on a language switch for exactly that reason. See repaintBuiltControls().
 */
function buildLayoutSwitcher() {
  const host = $('#layout-switcher');
  if (!host) return;
  if (!host.dataset.wired) {
    host.dataset.wired = '1';
    host.addEventListener('click', (event) => {
      const button = event.target.closest('[data-layout]');
      if (button) void persistUI('layout', button.dataset.layout);
    });
  }
  host.innerHTML = LAYOUTS.map((value) => `
    <button class="seg-btn" type="button" data-layout="${value}"
            title="${esc(t(`settings.layout.${value}`))}"
            aria-label="${esc(t(`settings.layout.${value}`))}">
      ${LAYOUT_ICONS[value]}<span>${esc(t(`settings.layout.${value}`))}</span>
    </button>`).join('');
  syncLayoutSwitcher();
}

/** Mark the current view on the control, and leave every other button plain. */
function syncLayoutSwitcher() {
  const host = $('#layout-switcher');
  if (!host) return;
  for (const button of $$('[data-layout]', host)) {
    button.setAttribute('aria-pressed', button.dataset.layout === ui.layout ? 'true' : 'false');
  }
}

/**
 * persistUI writes one preference, and keeps the screen and the server in step.
 *
 * The interface follows the click immediately — a control that waits for a round
 * trip feels broken — and only then does the server hear about it. If the write
 * is refused the previous value goes back everywhere it was shown, including
 * into the control that asked for it, so what is on screen is never a promise
 * the server did not keep. The user menu's quick switches and the settings page
 * share this one path rather than each having their own.
 */
async function persistUI(key, value, control) {
  const previous = ui[key];
  if (previous === value) return;
  // Switching language is the one preference that changes text rather than
  // appearance, and nothing already on screen was drawn for the new one.
  const changedLanguage = key === 'language' && previous !== value;
  ui[key] = value;
  applyUIPreferences();
  if (changedLanguage) await repaintForLanguage();
  if (key === 'layout') renderDashboard();
  try {
    await api('/api/settings', { method: 'PUT', body: { ui: { [key]: value } } });
  } catch (err) {
    ui[key] = previous;
    applyUIPreferences();
    if (changedLanguage) await repaintForLanguage();
    if (control) control.value = previous;
    if (key === 'layout') renderDashboard();
    toast(err.message, 'error');
  }
}

/**
 * repaintForLanguage puts the whole page into the language that was just chosen.
 *
 * Six halves, and none of them is enough on its own. Each one exists because
 * something was found still reading the old language after a switch, and the list
 * is the answer to "where does a word live":
 *
 *  - applyTranslations rewrites the elements that carry a data-i18n attribute:
 *    the shell in index.html, the tab strip, the search box, and the close button
 *    on each of the four dialogs. Skip it and the top bar stays English.
 *  - renderAll redraws the view, which is where most of the words are — they are
 *    built by JavaScript at render time and are not attributes anything can go
 *    back and rewrite. Skip it and every card, row and panel does.
 *  - repaintBuiltControls rebuilds the controls that are poured into a container
 *    once and then left alone: the layout switcher and the incident chips. Those
 *    carry no attribute to rewrite and belong to no view, so neither of the first
 *    two reaches them.
 *  - widgetsUI.repaint does the same for the two controls in the header's own
 *    module — the Customise button, which is in the top bar whatever view is on
 *    screen, and the widget picker's rows.
 *  - applyRoleGating writes a title and an aria-label on the three role-gated
 *    buttons, and it runs when the session is loaded. Those are attributes, not
 *    text, so applyTranslations does not know about them.
 *  - repaintAuth re-words the sign-in screen: its hint, and the strength meter
 *    under the password field, which is mounted once and only ever redrawn when
 *    somebody types. Both are in the document while somebody is signed in, and
 *    both are what the next person to sign out reads.
 *
 * userUI.repaint is the seventh surface and the one place the switch is also
 * offered, so a menu that kept the old language would be read in the voice it has
 * just left.
 *
 * The relative timestamps on the cards are not on this list because they are not
 * a mechanism of their own: fmtAgo reads the catalogue like everything else, so
 * renderAll takes them with it.
 */
async function repaintForLanguage() {
  dialogs.everywhere().forEach((root) => applyTranslations(root));
  await renderAll();
  repaintBuiltControls();
  widgetsUI.repaint();
  applyRoleGating();
  repaintAuth();
  userUI.repaint();
}

/**
 * repaintAuth re-words the sign-in screen.
 *
 * It is behind the dashboard rather than on it, which is why it was missed: after
 * a language switch everything in front of you is German, and the English only
 * appears the next time the sign-in screen does — as a stale hint under a correct
 * heading, and as a strength meter still reading "strong / Good to go." from
 * whatever was last typed into it. The meter is mounted once and driven only by
 * the field's own input event, so nothing else has ever redrawn it.
 *
 * The mode is read back off the form rather than passed in: this is called from the
 * preference write, which knows nothing about the sign-in screen. A form that has
 * never been shown has no mode and nothing to re-word.
 */
function repaintAuth() {
  const form = $('#auth-form');
  if (!form || !form.dataset.mode) return;
  const mode = form.dataset.mode;
  $('#auth-hint').textContent = mode === 'invite' ? inviteHint() : mode === 'setup'
    ? t('auth.setupTitle')
    : t('auth.loginHint');
  authMeter?.();
}

/**
 * repaintBuiltControls rebuilds the controls that are filled once and forgotten.
 *
 * Both are wired to their container rather than to their buttons, so calling them
 * again is safe and leaves exactly one handler in place. See buildLayoutSwitcher
 * and buildIncidentFilter, which is where the reason is written down.
 */
function repaintBuiltControls() {
  buildLayoutSwitcher();
  buildIncidentFilter();
}

// ---------------------------------------------------------------------------
// boot
// ---------------------------------------------------------------------------

// showBootError replaces the loading spinner with something the user can act on.
//
// The spinner is the one screen with no way out: if anything below throws, or if
// a module fails to load, the page just stays on it forever. Anything that can
// fail during boot therefore ends here, with the message, a way to see the
// detail, and a Retry button — never with a screen that does not say what
// happened.
function showBootError(message, detail) {
  const boot = $('#boot');
  boot.hidden = false;
  $('#app').hidden = true;
  $('#auth').hidden = true;
  boot.innerHTML = '';

  const panel = document.createElement('div');
  panel.className = 'boot-error';

  const heading = document.createElement('h2');
  heading.textContent = t('boot.failed');
  panel.append(heading);

  const text = document.createElement('p');
  text.className = 'form-error';
  text.textContent = message || t('common.error');
  panel.append(text);

  if (detail) {
    const help = document.createElement('p');
    help.className = 'muted';
    help.textContent = t('boot.help');
    panel.append(help);

    const pre = document.createElement('pre');
    pre.className = 'boot-detail';
    pre.textContent = detail;
    panel.append(pre);
  }

  const retry = document.createElement('button');
  retry.type = 'button';
  retry.className = 'btn btn-primary';
  retry.textContent = t('boot.retry');
  retry.addEventListener('click', () => location.reload());
  panel.append(retry);

  boot.append(panel);
}

async function boot() {
  dialogs.everywhere().forEach((root) => applyTranslations(root));
  // Before anything can draw it: the first applyUIPreferences below already hands
  // the stored widget list to the strip, and a strip that is not wired yet would
  // take the list, remember it as drawn, and never draw it.
  mountWidgets();
  try {
    state.session = await api('/api/session');
    $('#docs-link').href = docsURL();

    Object.assign(ui, state.session.ui || {});
    applyUIPreferences();

    if (state.session.setup_required) {
      showAuth('setup');
      return;
    }
    if (inviteToken()) {
      await showInvite();
      return;
    }
    if (!state.session.authenticated) {
      showAuth('login');
      return;
    }
    showApp();
  } catch (err) {
    showBootError(err.message || String(err), err && err.stack);
  } finally {
    // Tells watchdog.js to stand down: whatever happened, the user is now
    // looking at a real screen rather than at the spinner.
    window.__probeglassBooted = true;
  }
}

let authMeter = null;

// authChallenge is the short-lived proof that the password was accepted, held
// only in memory while the code step is on screen. It is never written to
// storage: it is a credential, and a credential that outlives the tab is one more
// thing to leak.
let authChallenge = '';

/**
 * inviteToken reads an invitation token out of the address: #/invite/pgi_….
 *
 * The token lives in the fragment, which the browser never sends anywhere, so it
 * stays out of every server and proxy log on the way.
 */
function inviteToken() {
  const m = /^#\/invite\/(pgi_[A-Za-z0-9_-]+)$/.exec(location.hash);
  return m ? m[1] : '';
}

// inviteRole is the role the open invitation grants, for the hint above the form.
let inviteRole = '';

/** showInvite checks the link and shows the form to choose a name and password. */
async function showInvite() {
  try {
    const out = await api('/api/invite/check', { method: 'POST', body: { token: inviteToken() } });
    inviteRole = out.role;
    showAuth('invite');
  } catch (err) {
    history.replaceState(null, '', '#/');
    if (state.session?.authenticated) {
      showApp();
      toast(err.message, 'error');
      return;
    }
    showAuth('login');
    $('#auth-error').textContent = err.message;
  }
}

function inviteHint() {
  return t('invites.welcome', { role: t(`users.role.${inviteRole}`) });
}

/**
 * insecureOrigin is true when the page came over plain HTTP from an address
 * outside the home network. Plain HTTP on the LAN is how most homelabs run and
 * is not worth a warning; a password crossing the internet in the clear is.
 * The same rule as the server's security check (localHost in securitycheck.go).
 */
function insecureOrigin() {
  if (location.protocol !== 'http:') return false;
  const host = location.hostname.toLowerCase().replace(/^\[|\]$/g, '');
  // A dotless name ("nas") is a LAN name; an IPv6 address has no dots either.
  if (host === '::1' || (!host.includes('.') && !host.includes(':'))) return false;
  if (/^(10\.|127\.|192\.168\.|169\.254\.|172\.(1[6-9]|2\d|3[01])\.)/.test(host)) return false;
  if (/^(fc|fd|fe80)[0-9a-f]*:/.test(host)) return false;
  return !/\.(local|lan|home|internal|localhost|home\.arpa|test|intranet|fritz\.box)$/.test(host);
}

function showAuth(mode) {
  $('#boot').hidden = true;
  $('#app').hidden = true;
  const view = $('#auth');
  view.hidden = false;

  // An invitation chooses a new password exactly like setup does, so it gets the
  // confirmation field and the strength meter too.
  const setup = mode === 'setup' || mode === 'invite';
  const form = $('#auth-form');
  form.dataset.mode = mode;
  form.dataset.step = 'password';
  authChallenge = '';
  $('#auth-hint').textContent = mode === 'invite' ? inviteHint() : setup ? t('auth.setupTitle') : t('auth.loginHint');
  $('#auth-insecure').hidden = !insecureOrigin();
  $('#auth-confirm-row').hidden = !setup;
  // The strength meter is for choosing a password, not for typing one you
  // already have: on the sign-in screen it would grade a password nobody can
  // change from here.
  $('#auth-meter').hidden = !setup;
  $('#auth-password-step').hidden = false;
  $('#auth-totp-step').hidden = true;
  $('#auth-mode-step').hidden = true;
  $('#auth-back').hidden = true;
  $('#auth-password').autocomplete = setup ? 'new-password' : 'current-password';
  $('#auth-username').autocomplete = setup ? 'username' : 'username';
  $('#auth-submit').textContent = mode === 'invite' ? t('invites.createAccount') : setup ? t('auth.continue') : t('auth.signIn');

  // Mounted once: the input element persists across calls, and a second meter
  // would add a second listener to it.
  if (!authMeter) authMeter = mountPasswordMeter($('#auth-password'), $('#auth-meter'));
  // In the setup screen the name is the first thing to fill in; when signing in,
  // the browser has usually remembered it and the password is what is wanted.
  if (setup) $('#auth-username').focus();
  else $('#auth-password').focus();
}

/** Back from the mode step or the code step to the password fields. */
$('#auth-back').addEventListener('click', () => {
  const form = $('#auth-form');
  form.dataset.step = 'password';
  authChallenge = '';
  $('#auth-password-step').hidden = false;
  $('#auth-totp-step').hidden = true;
  $('#auth-mode-step').hidden = true;
  $('#auth-back').hidden = true;
  $('#auth-submit').textContent = t('auth.continue');
  $('#auth-password').focus();
});

$('#auth-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.target;
  const error = $('#auth-error');
  error.textContent = '';
  const username = $('#auth-username').value.trim();
  const password = $('#auth-password').value;
  const setup = form.dataset.mode === 'setup';
  const invite = form.dataset.mode === 'invite';

  // Setup is two steps: the credentials, then how much of the interface to show.
  // The first step validates and moves on without a request, so the mode is
  // stored in the same write that creates the account — there is no window in
  // which an installation is set up but unanswered.
  if ((setup || invite) && form.dataset.step === 'password') {
    if (!username || username.length > 64 || /\s/.test(username)) {
      error.textContent = t('auth.usernameTooShort');
      $('#auth-username').focus();
      return;
    }
    if (password.length < 8) {
      error.textContent = t('auth.tooShort');
      return;
    }
    if (password !== $('#auth-confirm').value) {
      error.textContent = t('auth.mismatch');
      return;
    }
  }
  if (setup && form.dataset.step === 'password') {
    form.dataset.step = 'mode';
    $('#auth-password-step').hidden = true;
    $('#auth-mode-step').hidden = false;
    $('#auth-back').hidden = false;
    $('#auth-submit').textContent = t('auth.finish');
    $('#auth-mode-step input[name="ui-mode"]')?.focus();
    return;
  }

  const button = $('#auth-submit');
  const restore = button.textContent;
  button.disabled = true;
  button.textContent = t('auth.working');
  try {
    if (invite) {
      await api('/api/invite/accept', { method: 'POST', body: { token: inviteToken(), username, password } });
      history.replaceState(null, '', '#/');
    } else if (form.dataset.step === 'code') {
      await api('/api/login/totp', {
        method: 'POST',
        body: { challenge: authChallenge, code: $('#auth-code').value.trim() },
      });
    } else {
      const mode = form.querySelector('input[name="ui-mode"]:checked')?.value || '';
      const answer = await api(setup ? '/api/setup' : '/api/login', {
        method: 'POST',
        body: setup ? { username, password, mode } : { username, password },
      });
      // The password was right and a second factor is set: the server answered
      // with a challenge instead of a session, and the code field takes over.
      if (answer && answer.totp_required) {
        authChallenge = answer.challenge;
        form.dataset.step = 'code';
        $('#auth-hint').textContent = t('auth.totpTitle');
        $('#auth-password-step').hidden = true;
        $('#auth-totp-step').hidden = false;
        $('#auth-back').hidden = false;
        $('#auth-back').dataset.i18n = 'auth.back';
        $('#auth-code').value = '';
        $('#auth-code').focus();
        return;
      }
    }

    // Confirm the session before leaving this screen. The cookie has to survive
    // the round trip, and a request that reported success but left the browser
    // unauthenticated would otherwise show an empty dashboard with no
    // explanation — the same silence, one screen later.
    state.session = await api('/api/session');
    if (!state.session.authenticated) {
      error.textContent = t('auth.notSignedIn');
      return;
    }
    // The chosen mode is applied here rather than on the next load, so the very
    // first dashboard a person sees is already the one they asked for.
    Object.assign(ui, state.session.ui || {});
    applyUIPreferences();
    authChallenge = '';
    form.reset();
    showApp();
  } catch (err) {
    error.textContent = err.message;
  } finally {
    button.disabled = false;
    button.textContent = restore;
  }
});

function showApp() {
  $('#boot').hidden = true;
  $('#auth').hidden = true;
  $('#app').hidden = false;
  applyTranslations($('#app'));
  applyRoleGating();

  // The controls that are built rather than written into index.html: the layout
  // switcher and the account menu in the top bar, the search box beside them, and
  // the period chips on the incident filter. Each is built from the state that was
  // just loaded, and each of the lists it is built from — the five layouts, the
  // windows — lives once in this module instead of being spelled out in the markup
  // and read back out somewhere else.
  buildLayoutSwitcher();
  mountUserArea();
  mountSearch();
  buildIncidentFilter();

  // The icon pickers are wired here rather than inside the forms that carry them,
  // because those forms are rebuilt on every open. One delegated listener set on the
  // document is what survives that.
  iconUI.mount({ api, toast, confirm: confirmDialog });

  // The sensor type chooser, for the same reason: its field is rebuilt with the
  // sensor dialog on every open, and one delegated listener set survives that.
  mountSensorTypePicker();

  // The place and dependency pickers in the same form, wired the same way.
  mountPickPanels();

  // Panels are fixed to the window; keep them on their button when it moves.
  mountPanelPlacement();

  // Tag settings are small and drawn in the detail window and the editor; load
  // them with the page rather than at the first click. An installation that has
  // never made one gets an empty list, and the words still render as plain chips.
  loadTags().catch(() => {});

  applyHash();

  // The first load decides whether the dashboard is usable. If it fails, say so
  // on the boot screen rather than showing empty cards behind a toast that has
  // already faded.
  refresh({ background: false, initial: true });
  syncLive();
  startPolling();
}

/**
 * mountUserArea puts the account menu in the top right.
 *
 * Everything it needs is handed in: the module never reaches back into this
 * file, so it stays a leaf the way users.js is. The session is read through a
 * getter rather than passed once, because signing in again replaces the object
 * and the menu must show the account that is actually signed in.
 */
function mountUserArea() {
  userUI.mount($('#user-menu-toggle'), {
    session: () => state.session,
    ui,
    onChange: persistUI,
    onChangeLayout: () => renderDashboard(),
    roleLabel,
    onSignOut: signOut,
  });
}

/**
 * mountSearch puts the global search in the top bar.
 *
 * A leaf module like the account area: it is handed the state, the role check and
 * the two ways of leaving the field — opening a sensor or changing the view — and
 * reaches into nothing else here. The one request it makes is its own, because the
 * answer is a list of six kinds of thing and no view in this file has a shape for
 * that.
 */
function mountSearch() {
  searchUI.mount($('#search'), $('#search-results'), {
    state: () => state,
    can,
    search: (query) => api(`/api/search?q=${encodeURIComponent(query)}`),
    openDetail,
    setRoute,
    // A settings hit is a hit on a panel that is not on screen until its
    // category has been chosen, so the search needs the same function the tabs
    // use. It sets the state as well as the attributes: the next renderSettings
    // reads the state, and hiding the panel here alone would hold until the next
    // poll and then put the person back on the wrong category.
    showCategory: showSettingsCategory,
  });
}

/**
 * signOut ends the session and puts the sign-in screen back.
 *
 * A reload rather than a rebuilt view: it is the one action that must leave
 * nothing of the last account behind, and a fresh document is the only way to be
 * sure of that in a dashboard that keeps live event streams open.
 */
async function signOut() {
  try {
    await api('/api/logout', { method: 'POST' });
  } catch (err) {
    toast(err.message, 'error');
    return;
  }
  state.stream?.close();
  location.reload();
}

// ---------------------------------------------------------------------------
// live updates
// ---------------------------------------------------------------------------

/**
 * syncLive opens or closes the probe stream, according to the preference.
 *
 * Three states, not two: on and connected, on and waiting to reconnect, and off.
 * The middle one is why the indicator beside it exists at all — a stream that has
 * dropped looks exactly like a system where nothing has gone wrong, and until now
 * there was nowhere that said which of the two you were looking at. Off closes the
 * connection rather than ignoring it: "no live updates" that still holds a request
 * open is not what the word means.
 *
 * It is called from applyUIPreferences, from the boot path and from the indicator
 * itself, and it is idempotent so that none of those has to know what the others
 * did.
 */
function syncLive() {
  const wanted = ui.live !== 'off';
  // Not before the dashboard is on screen: the boot and sign-in paths apply the
  // preferences of somebody who is still looking at the login form.
  const ready = !$('#app').hidden;
  const was = state.liveOn;
  state.liveOn = wanted;
  if (wanted && ready && !state.stream) connectEvents();
  if (!wanted && state.stream) {
    state.stream.close();
    state.stream = null;
  }
  // Coming back on after an absence. An event source delivers what happens while
  // it is open and nothing else; whatever the board missed was never sent and will
  // never be sent again. One refresh brings it up to date, rather than leaving
  // somebody who has just asked to be live looking at a board up to a minute stale.
  // The `=== false` is what keeps this from firing on the first call of a page
  // load, where there is an initial request already in flight.
  if (wanted && ready && was === false) scheduleRefresh(0);
  syncLiveChip();
}

/** The indicator beside the account chip: on, waiting, or off. */
function syncLiveChip() {
  const chip = $('#live-chip');
  if (!chip) return;
  const off = ui.live === 'off';
  const connected = !off && state.stream && state.stream.readyState === EventSource.OPEN;
  const state_ = off ? 'off' : connected ? 'on' : 'waiting';
  chip.dataset.live = state_;
  chip.setAttribute('aria-pressed', off ? 'false' : 'true');
  const label = t(off ? 'live.off' : connected ? 'live.on' : 'live.waiting');
  chip.title = label;
  chip.setAttribute('aria-label', label);
  chip.querySelector('.live-word').textContent = t(off ? 'live.labelOff' : 'live.label');
}

// One listener, on the button that is always there, so that turning live updates
// back on does not need the button to be rebuilt first.
$('#live-chip').addEventListener('click', () => {
  void persistUI('live', ui.live === 'off' ? 'on' : 'off');
});

/* ------------------------------------------------- the ⋮ on a narrow window */

/*
 * Below 1133px the four working controls of the top bar do not fit on one line
 * with everything else, and the bar used to wrap instead — three rows of buttons
 * at 600px, four at 440. They now fold into a panel behind a ⋮, and that is
 * entirely a matter of layout: style.css lays the same elements out as a row or
 * as a panel, and this is only the opening and the closing of it.
 *
 * That is deliberate. A menu that rebuilds the controls would carry a second copy
 * of each one, and every copy is a thing that can fall out of step: a layout
 * switcher that does not know the server refused the change, a tools pill that
 * does not know arranging started, a live chip that missed an event. There is one
 * copy of each, and it is the one the rest of the dashboard already keeps up to
 * date.
 *
 * The panel is not a dialog and does not trap anything: it closes on a click
 * anywhere else, on Escape, and when the window changes width — and the control
 * that was pressed inside it does its work first, because the panel is closed by
 * a listener on the document rather than on the way in.
 */
const topbarEl = $('.topbar');
const topbarMore = $('#topbar-more');
const topbarExtra = $('#topbar-extra');

function topbarMenuOpen() {
  return !!topbarEl && topbarEl.classList.contains('menu-open');
}

function closeTopbarMenu() {
  if (!topbarEl || !topbarMenuOpen()) return;
  topbarEl.classList.remove('menu-open');
  topbarMore?.setAttribute('aria-expanded', 'false');
}

function openTopbarMenu() {
  // Already open means already focused: the tour asserts the panel on every step
  // and must not pull the keyboard out of its own card doing it.
  if (!topbarEl || !topbarMore || topbarMenuOpen()) return;
  topbarEl.classList.add('menu-open');
  topbarMore.setAttribute('aria-expanded', 'true');
  // The first row that can take focus. `offsetParent` is null for everything the
  // panel is hiding — a layout switcher on a page that is not the dashboard, the
  // add button while nothing is being arranged — and focusing one of those would
  // leave the keyboard nowhere.
  $$('#topbar-extra button', topbarEl).find((el) => el.offsetParent !== null)?.focus();
}

topbarMore?.addEventListener('click', (event) => {
  // Otherwise the document listener below sees this same click and closes the
  // panel in the act of opening it.
  event.stopPropagation();
  if (topbarMenuOpen()) closeTopbarMenu();
  else openTopbarMenu();
});

document.addEventListener('click', (event) => {
  if (!topbarMenuOpen()) return;
  if (event.target.closest('#topbar-more')) return;
  closeTopbarMenu();
});

// Escape closes the panel and the search overlay with it. The search overlay has
// its own Escape handling inside search.js, which closes the result list first and
// puts the cursor back in the field — so one press shortens the list, the next one
// puts the bar back, and neither press does both at once.
document.addEventListener('keydown', (event) => {
  if (event.key !== 'Escape') return;
  closeTopbarMenu();
  topbarEl?.classList.remove('search-open');
});

// Only a change of width matters here. On a phone the address bar collapsing
// during a scroll fires a resize as well, and a menu that slammed shut every time
// somebody scrolled the page under it would be a menu nobody could use.
let topbarWidth = window.innerWidth;
window.addEventListener('resize', () => {
  if (window.innerWidth === topbarWidth) return;
  topbarWidth = window.innerWidth;
  closeTopbarMenu();
});

// The magnifier, which is the search field's place in the row whenever the field
// itself is too narrow to be one. It is in the bar and not in the ⋮ on purpose: a
// search box that has to be unfolded out of a menu is a search box nobody on a
// phone uses, and the field comes back at the full width of the bar rather than as
// a row of a panel. Above ~620px there is no magnifier — the field is in the row —
// and this handler is simply unreachable.
$('#topbar-search')?.addEventListener('click', () => {
  closeTopbarMenu();
  topbarEl?.classList.add('search-open');
  const field = $('#search');
  if (!field) return;
  field.focus();
  field.select();
});

// Leaving the field puts the bar back: this is a field laid over the bar, not a
// page. The result list keeps the cursor on purpose while it is being clicked
// (search.js), so choosing a hit does not close the overlay a moment too early.
$('#search')?.addEventListener('blur', () => {
  topbarEl?.classList.remove('search-open');
});

function connectEvents() {
  if (state.stream) state.stream.close();
  const stream = new EventSource('/api/events');
  state.stream = stream;

  // A probe result is one number changing: the latency, the status code, the
  // timestamp, and one more point on the curve. It is patched into the node that
  // sensor is already drawn as, quietly — the value moves and nothing flashes,
  // because nothing happened except a check.
  stream.addEventListener('result', (event) => {
    const payload = JSON.parse(event.data);
    patchSensorFromResult(payload);
  });

  // A status change or an incident is a thing that *happened*, and it is the only
  // moment the flash is worth anything. Both carry the new status and the incident
  // with them, so neither has to be asked for again — the row is rebuilt from
  // what arrived.
  for (const kind of ['status', 'incident']) {
    stream.addEventListener(kind, (event) => {
      let payload = {};
      try {
        payload = JSON.parse(event.data);
      } catch {
        // An event whose body cannot be read is still an event: fall back to the
        // full refresh rather than dropping the change on the floor.
        scheduleRefresh();
        return;
      }
      patchSensorFromEvent(kind, payload);
      // The incident log is its own list with its own filter, and a row appearing
      // in it is the whole point of that screen. It is not rebuilt from the stream
      // — it is asked for again, because the filter decides what belongs in it.
      if (state.route === 'incidents') void loadIncidents().then(renderIncidents).catch(() => {});
    });
  }

  // These two change the lists themselves — a sensor added or removed, a channel
  // renamed — so there is no node to patch and the whole view is redrawn.
  for (const kind of ['sensor', 'channel']) {
    stream.addEventListener(kind, () => scheduleRefresh());
  }

  stream.addEventListener('settings', async () => {
    const fresh = await api('/api/session');
    const layout = ui.layout;
    Object.assign(ui, fresh.ui || {});
    applyUIPreferences();
    // The switcher has just been marked; the sensors have to follow it, or a view
    // changed in another tab is named here and not drawn.
    if (ui.layout !== layout && state.route === 'dashboard') renderDashboard();
    renderSettings();
  });

  stream.addEventListener('open', () => syncLiveChip());
  stream.addEventListener('error', () => {
    // EventSource reconnects on its own; the periodic refresh covers the gap. The
    // indicator is moved back to "waiting" so that the gap is visible.
    syncLiveChip();
  });
}

/** Coalesce bursts of events into one refresh. */
function scheduleRefresh(delay = 400) {
  clearTimeout(state.refreshTimer);
  state.refreshTimer = setTimeout(() => refresh({ background: true }), delay);
}

// PROBE_WINDOW is how many probes the summary keeps per sensor, and therefore how
// long the sparkline and the heartbeat under a card are. The client extends both
// series between refreshes, and a client holding a different number of points
// would draw a different curve from the one the next refresh replaces it with.
const PROBE_WINDOW = 40;

/**
 * patchSensorFromResult folds one probe result into the model and redraws the one
 * node that sensor is drawn as.
 *
 * A probe result is a number changing, and that is all. Nothing has happened that
 * anybody needs to be told about, so nothing moves but the number: no flash, no
 * reordering, no lost scroll position. It is the difference between a dashboard
 * that is alive and a dashboard that twitches.
 */
function patchSensorFromResult(event) {
  const view = state.sensors.find((c) => c.id === event.sensor_id);
  if (!view || !event.result) return;
  applyResult(view, event.result);
  // The open window is something somebody is reading; see noteDetailProbe.
  if (state.detail === view.id) noteDetailProbe(view);
  patchSensorNode(view, false);
  if (view.type === 'duplicati') void refreshBackupJobs(view);
}

/**
 * refreshBackupJobs re-reads a Duplicati sensor's jobs after it was probed. The
 * probe result says only up or down; the lines on the card are about the jobs,
 * and a job that just finished a run belongs on them.
 */
async function refreshBackupJobs(view) {
  try {
    const data = await api(`/api/sensors/${view.id}/duplicati?runs=20`);
    view.backup_jobs = (data.jobs || [])
      .slice()
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map((j) => ({
        name: j.name, state: j.state, problem: j.problem, last_finished: j.last_finished,
        runs: (data.runs?.[j.job_id] || []).map((r) => r.result).reverse(),
      }));
    patchSensorNode(view, false);
  } catch { /* the next refresh brings them */ }
}

/** applyResult copies one probe result onto the sensor it belongs to. */
function applyResult(view, result) {
  view.latency_ms = result.latency_ms;
  view.status_code = result.status_code;
  view.message = result.message;
  view.metrics = result.metrics;
  view.last_sensor = result.ts;
  view.sparkline = (view.sparkline || []).concat([result.success ? result.latency_ms : 0]).slice(-PROBE_WINDOW);
  view.heartbeat = (view.heartbeat || []).concat([Boolean(result.success)]).slice(-PROBE_WINDOW);
}

/**
 * patchSensorFromEvent is the other half of the stream: the events that say
 * something happened rather than something was measured.
 *
 * A status change and a new incident carry the new status and the outage with
 * them, so the sensor is brought up to date from what arrived instead of by asking
 * again — and then the node is rebuilt and flashed once. That flash is the whole
 * of what makes a dashboard feel alive rather than merely correct, which is why it
 * is spent here and nowhere else.
 */
function patchSensorFromEvent(kind, payload) {
  const view = state.sensors.find((c) => c.id === payload.sensor_id);
  // An event about a sensor this dashboard has never heard of means the list is
  // older than the event — a sensor added in another tab, or one the search box is
  // filtering out. Refetching is the only honest answer; guessing is not.
  if (!view) {
    scheduleRefresh();
    return;
  }
  if (payload.result) applyResult(view, payload.result);
  if (payload.status) moveSummaryCount(view, payload.status);
  if (kind === 'incident') {
    view.open_incident = payload.incident && !payload.incident.resolved_at ? payload.incident : null;
  }
  updateMood();
  // The header is redrawn, not rebuilt: the tiles stay where they are and only
  // their contents are replaced. A rebuild here would tear the mini map's
  // viewport away between two probes.
  if (state.route === 'dashboard') widgetsUI.refresh();
  patchSensorNode(view, true);
}

/**
 * moveSummaryCount moves the header's counts when a status changes.
 *
 * Only the four counts, and only by one: the transition is exactly that. The
 * aggregates beside them — uptime, average latency, probes — are computed by the
 * server over every sensor and every stored probe, and a number invented here
 * would be a number nobody measured. They arrive with the next refresh. The counts
 * do not have to wait for it, because the event says which way each of them went.
 */
function moveSummaryCount(view, next) {
  const before = view.status;
  if (before === next) return;
  view.status = next;
  const summary = state.summary;
  if (!summary) return;
  if (typeof summary[before] === 'number') summary[before] = Math.max(0, summary[before] - 1);
  if (typeof summary[next] === 'number') summary[next] += 1;
}

/**
 * patchSensorNode replaces the one node a sensor is drawn as, and nothing else.
 *
 * This is the whole of the live dashboard, and the reason it is not "draw the grid
 * again". Replacing the container would close every <details> somebody had opened,
 * reset the scroll, drop the keyboard focus, and — on the map — throw away the
 * viewport somebody had panned to, once a minute, forever. A probe cannot change a
 * sensor's place or its group, so the node stays where it is and only its contents
 * are replaced.
 *
 * A node that is not on screen is not a failure. The sensor may be filtered out by
 * the search box, the map may be up — it has no per-sensor node at all — or another
 * tab may be showing.
 */
function patchSensorNode(sensor, flash) {
  if (state.route !== 'dashboard') return;
  if (ui.layout === 'map') {
    // The map has no node per sensor: its pins stand for places, and what a probe
    // changes about a place is the colour of its pin. Recolouring touches neither
    // the tiles nor the viewport, which is the whole reason a map is not "drawn
    // again" here — nobody who has panned somewhere wants to be moved back.
    if (state.mapHandle) state.mapHandle.refresh(state.sensors);
    return;
  }
  const node = sensorNodes($('#groups')).find((el) => Number(el.dataset.id) === sensor.id);
  if (!node) return;
  const html = renderSensorNode(sensor);
  if (!html) return;
  // Through a <template>, so that a <tr> stays a <tr>: assigning table markup to a
  // <div> drops the row and leaves its cells.
  const holder = document.createElement('template');
  holder.innerHTML = html.trim();
  const fresh = holder.content.firstElementChild;
  if (!fresh) return;
  node.replaceWith(fresh);
  patchSiteHead(fresh);
  if (flash) {
    // Set after the node is in the document, so the animation runs once, here, for
    // this node — and taken off again when it is over, because a class left behind
    // is a class that plays again on the next unrelated repaint. Reduced motion is
    // handled where every other animation is: the class goes on either way and the
    // stylesheet's own block is what makes it do nothing.
    fresh.classList.add('is-flash');
    setTimeout(() => fresh.classList.remove('is-flash'), 900);
  }
}

/**
 * renderSensorNode draws a sensor the way the layout currently on screen draws it.
 *
 * The same functions the full render uses, which is the point: a patched node and a
 * rendered one are the same markup by construction, rather than by two pieces of
 * code agreeing today and drifting apart in a month.
 */
function renderSensorNode(sensor) {
  switch (ui.layout) {
    case 'list': return renderListRow(sensor);
    case 'tree': return layouts.treeRow(sensor, layoutContext());
    case 'wall': return layouts.tile(sensor, layoutContext());
    case 'map': return '';
    default: return renderCard(sensor);
  }
}

/**
 * patchSiteHead brings the heading above a sensor back in line with it.
 *
 * A tree's place node and a wall's group carry the worst status underneath them and
 * how many of those sensors are down, and the row that has just been replaced is
 * what changes both. A heading left alone would go on saying that everything here
 * is fine above a red row, and quiet reassurance is the one thing a monitoring
 * dashboard must never give. Only the dot and the count are touched — the
 * <details> and whether it is open belong to the reader, not to the data.
 */
function patchSiteHead(node) {
  const section = node.closest('.site-node, .wall-group');
  if (!section) return;
  const sensors = sensorNodes(section)
    .map((el) => state.sensors.find((c) => c.id === Number(el.dataset.id)))
    .filter(Boolean);
  if (sensors.length) layouts.refreshHead(section, sensors);
}

/**
 * sensorNodes returns the nodes that stand for a sensor, and not the buttons
 * inside them.
 *
 * Every action button carries data-id too — it is how the click handler knows
 * which sensor it was that was pressed — so a plain `[data-id]` query counts each
 * row's five buttons as five more sensors. That is not a rounding error: it made a
 * place with four sensors announce twenty-four, and counted the one sensor that is
 * down five times over.
 *
 * A node that stands for a sensor is one with no other such node above it, which is
 * true of a card, a table row, a tree row and a tile alike, and stays true without a
 * list of four class names to keep in step with the markup.
 */
function sensorNodes(root) {
  return $$('[data-id]', root).filter((el) => el.parentElement && !el.parentElement.closest('[data-id]'));
}

function startPolling() {
  // A slow safety net. SSE does the fast path; this catches a dropped stream
  // on a laptop that was asleep.
  setInterval(() => {
    if (!document.hidden) refresh({ background: true });
  }, 60_000);
}

document.addEventListener('visibilitychange', () => {
  if (!document.hidden && state.session?.authenticated) refresh({ background: true });
});

// ---------------------------------------------------------------------------
// data
// ---------------------------------------------------------------------------

async function refresh({ background = true, initial = false } = {}) {
  try {
    const data = await api('/api/summary');
    state.summary = data.summary;
    state.sensors = data.sensors || [];
    state.recentIncidents = data.incidents || [];
    state.sites = data.sites || [];
    state.groups = data.groups || [];
    if (state.route === 'incidents') await loadIncidents();
    renderAll();
    applyRoleGating();
    maybeStartTour();
    if (state.pendingDetail !== null) {
      const pending = state.pendingDetail;
      state.pendingDetail = null;
      void openDetail(pending);
    }
  } catch (err) {
    if (err.status === 401) {
      state.session = { authenticated: false, setup_required: false };
      showAuth('login');
      return;
    }
    if (initial) {
      showBootError(err.message || String(err), err && err.stack);
      return;
    }
    if (!background) toast(err.message, 'error');
  }
}

async function loadChannels(force = false) {
  if (state.channels.length && !force) return;
  state.channels = await api('/api/channels');
}

async function loadChannelTypes() {
  if (state.channelTypes.length) return state.channelTypes;
  state.channelTypes = await api('/api/channel-types');
  return state.channelTypes;
}

async function loadSettings(force = false) {
  if (state.settings && !force) return state.settings;
  state.settings = await api('/api/settings');
  return state.settings;
}

/**
 * loadSites fetches the places, and is only needed when a view was reached
 * without the summary — the Settings page, where the site list is edited. Any
 * route that arrived through the dashboard already has them, counts included.
 */
async function loadSites(force = false) {
  if (state.sites.length && !force) return state.sites;
  const data = await api('/api/sites');
  state.sites = data.sites || [];
  return state.sites;
}

/**
 * loadWindows fetches the maintenance windows, and the list of kinds with them.
 *
 * The kinds come from the server rather than from a second copy here, the same way
 * the site kinds do: a form that offered its own idea of what a window can be would
 * go on offering a value the server had stopped accepting.
 */
async function loadWindows(force = false) {
  if (state.windows.length && !force) return state.windows;
  const data = await api('/api/maintenance');
  state.windows = data.windows || [];
  state.windowKinds = data.kinds || [];
  return state.windows;
}

// ---------------------------------------------------------------------------
// the guided tour
// ---------------------------------------------------------------------------

let tourOffered = false;

/**
 * maybeStartTour offers the walk-through once, on the first render that has
 * something to point at. A dashboard with no sensors is a dead end for a tour,
 * so the welcome card waits until the examples have arrived.
 */
function maybeStartTour() {
  if (tourOffered || state.route !== 'dashboard' || !state.sensors.length) return;
  if (Number(ui.tour_version || 0) >= TOUR_VERSION) return;
  tourOffered = true;
  // Give the first paint a moment to settle, so the ring lands on the finished
  // layout rather than on a card that is still being sized.
  setTimeout(() => void openTour(), 400);
}

/**
 * openTour runs the walk-through from wherever it was asked for.
 *
 * One entry point for the two places that offer it, because it also has to undo
 * one thing when it is over: the steps that take a card apart pin the card
 * layout, and a person who had saved the wall gets their wall back. The pin is
 * for the duration of the tour and is never written to the account.
 */
async function openTour() {
  // The tour has a step about the example data and skips it when there is none;
  // that count is only known once it has been asked for, and asking afterwards
  // would be asking too late.
  await loadExampleData().catch(() => {});
  const previous = ui.layout;
  // The category the settings page is left on is put back for the same reason the
  // layout is: the tour opens the Access category to point at the user list, and
  // without this the next look at Settings would open there rather than where the
  // person actually was.
  const previousCategory = state.settingsTab;
  // Arranging the header is put aside for the tour: it has a step of its own about
  // the layout switcher, and the switcher stands down while the header is being
  // arranged. The tour is read, not used, so it starts from a page that is at rest.
  widgetsUI.stopArranging();
  const repaint = () => {
    if (state.route === 'dashboard') renderDashboard();
  };
  startTour({
    state,
    mode: ui.mode || 'advanced',
    layout: previous,
    setRoute,
    setLayout: (value) => {
      ui.layout = value;
      applyUIPreferences();
      repaint();
    },
    setSettingsCategory: (key) => showSettingsCategory(key),
    // The bar's panel, for the steps that ring a button in it. On a wide window
    // there is no panel and both of these do nothing.
    setPanel: (on) => (on ? openTopbarMenu() : closeTopbarMenu()),
    onFinish: async (reached) => {
      // Given back before the server is told, not after: whoever picks a view while
      // that request is on its way would have it taken off them by the answer.
      ui.layout = previous;
      applyUIPreferences();
      showSettingsCategory(previousCategory);
      repaint();
      await rememberTour(reached);
    },
  });
}

/**
 * rememberTour stores how far the person got. A failure here is not the user's
 * problem and must not interrupt them: the worst case is being offered the tour
 * once more.
 */
async function rememberTour(reached) {
  ui.tour_version = String(reached);
  try {
    await api('/api/onboarding/tour', { method: 'POST', body: { version: reached } });
  } catch {
    /* the note is a courtesy; the tour already happened */
  }
}

// ---------------------------------------------------------------------------
// routing
// ---------------------------------------------------------------------------

const ROUTES = ['dashboard', 'incidents', 'certificates', 'channels', 'settings'];

/**
 * parseHash reads a location hash into a view and an optional sensor.
 *
 * "#/sensor/12" is the link the alert messages carry. Without this it falls
 * through to the dashboard and the person who was paged lands on a page that
 * does not say which sensor raised the alarm.
 */
function parseHash(hash) {
  const [name, arg, panel] = String(hash || '').replace(/^#\/?/, '').split('/');
  if (name === 'sensor') {
    const id = Number(arg);
    return { route: 'dashboard', sensor: Number.isFinite(id) && id > 0 ? id : null, tab: '', panel: '' };
  }
  const route = ROUTES.includes(name) ? name : 'dashboard';
  // "#/settings/monitor/status" is the link the public page offers its
  // administrator: the Monitoring category with the status panel in view.
  return {
    route,
    sensor: null,
    tab: route === 'settings' ? (arg || '') : '',
    panel: route === 'settings' ? (panel || '') : '',
  };
}

/**
 * applyHash is the one place the URL is turned into a view, used both on the
 * first load and on every hashchange.
 */
function applyHash() {
  const { route, sensor, tab, panel } = parseHash(location.hash);
  if (sensor === null) {
    if (tab) {
      state.settingsTab = tab;
      state.settingsPanel = panel || null;
    }
    // Keep the deep link in the address bar while it is being applied; a plain
    // "#/settings" has nothing to keep.
    setRoute(route, tab ? location.hash : undefined);
    return;
  }
  // Keep the deep link in the address bar rather than rewriting it to
  // "#/dashboard"; the dialog is opened on top of the dashboard.
  setRoute(route, `#/sensor/${sensor}`);
  state.pendingDetail = sensor;
  void openDetail(sensor);
}

/**
 * The two controls in the top bar that belong to the dashboard: the layout
 * switcher and the button that arranges the header. Both are hidden with the
 * `hidden` attribute rather than with CSS — a control that is merely invisible
 * still takes focus and is still read out — and both go away off the dashboard,
 * because neither does anything anywhere else.
 *
 * The switcher also goes away while the header is being arranged, and that is not
 * tidiness: the header only exists in the card view, so the control that leaves it
 * is not one the person arranging it can use. It is also what pays for the button
 * that replaces it. The top bar is one line at every width the dashboard is read
 * at, and the "add" button that appears beside the tick — the second of the two
 * things somebody arranging a header wants — costs exactly what the switcher
 * gives back.
 */
function syncDashboardControls() {
  const here = state.route === 'dashboard';
  const switcher = $('#layout-switcher');
  if (switcher) switcher.hidden = !here || widgetsUI.isArranging();
  const widgetTools = $('#widgets-tools');
  if (widgetTools) widgetTools.hidden = !here;
}

function setRoute(route, hash) {
  // A plain navigation — a tab click or #/dashboard — has no deep link of its
  // own, so any detail dialog left open belongs to the view being left behind.
  if (hash === undefined && state.detail !== null) $('#detail').close();
  state.route = route;
  for (const button of $$('#tabs .tab')) {
    const active = button.dataset.route === route;
    button.classList.toggle('active', active);
    button.setAttribute('aria-selected', active ? 'true' : 'false');
  }
  for (const view of $$('.view')) view.hidden = view.id !== `view-${route}`;
  syncDashboardControls();
  // Leaving the dashboard stops the map. It keeps a running viewport and its own
  // listeners, and leaving them going behind a hidden tab is work nobody asked
  // for — coming back redraws the view anyway.
  if (route !== 'dashboard') {
    unmountMap();
    // And the one in the header, for the same reason. It is a second map with a
    // second set of listeners; nothing else would ever stop it, because the code
    // that owns it is not the code that owns state.mapHandle.
    widgetsUI.stopMap();
    widgetsUI.closePicker();
  }
  const target = hash || `#/${route}`;
  if (location.hash !== target) history.replaceState(null, '', target);
  renderAll();
  void loadRouteData(route);
}

/**
 * Fetch what a view needs before it can draw itself. Channels and incidents are
 * not part of the summary, so visiting those tabs has to load them.
 */
async function loadRouteData(route) {
  try {
    if (route === 'channels') {
      await Promise.all([loadChannels(true), loadChannelTypes().catch(() => []), loadReport()]);
      renderChannels();
    } else if (route === 'incidents') {
      await loadIncidents();
      renderIncidents();
    } else if (route === 'certificates') {
      await loadCertificates();
      renderCertificates();
    } else if (route === 'settings') {
      // Both of these decide whether a panel exists at all, so they have to be
      // there before the panel is drawn rather than filled in afterwards.
      const jobs = [loadUsers(), loadExampleData(), loadSites(), loadGroups(), loadTags(), loadWindows()];
      if (can('admin')) jobs.push(loadMetricsToken(), loadStatusPage(), loadReadKeys(), loadBackups(), loadInvites());
      await Promise.all(jobs);
      await renderSettings();
      if (state.settingsPanel) {
        const panel = $(`#${state.settingsPanel}-panel`);
        if (panel) panel.scrollIntoView({ block: 'start' });
        state.settingsPanel = null;
      }
    }
  } catch (err) {
    toast(err.message, 'error');
  }
}

/**
 * loadUsers fetches the accounts, and only for somebody who may see them.
 *
 * The route is admin-only, so asking as anybody else would be a guaranteed 403 in
 * the console on every visit to Settings. Skipping the request entirely keeps the
 * network log clean for the people who would only ever be refused.
 */
async function loadUsers(force = false) {
  if (!can('admin')) {
    state.users = [];
    state.roles = [];
    return;
  }
  if (state.usersLoaded && !force) return;
  const data = await api('/api/users');
  state.users = data.users || [];
  state.roles = data.roles || [];
  state.usersLoaded = true;
}

async function loadExampleData(force = false) {
  if (state.exampleData && !force) return;
  state.exampleData = await api('/api/examples');
}

/**
 * loadIncidents fetches the incident list through whatever the filter line is
 * set to.
 *
 * The window is left out when it is "all": the parameter is what the server reads
 * to place a start, and a start that means "everything" is better spelled by not
 * sending one than by sending a year of history the server then has to trust.
 */
async function loadIncidents() {
  const f = state.incidentFilter;
  const params = new URLSearchParams({ limit: '200' });
  if (f.status) params.set('state', f.status);
  if (f.sensor) params.set('sensor', String(f.sensor));
  if (f.range && f.range !== 'all') params.set('range', f.range);
  if (f.query) params.set('q', f.query);
  state.incidents = await api(`/api/incidents?${params}`);
}

$('#tabs').addEventListener('click', (event) => {
  const button = event.target.closest('.tab');
  if (button) setRoute(button.dataset.route);
});

window.addEventListener('hashchange', () => {
  // Always re-apply rather than comparing with state.route: "#/sensor/1" and
  // "#/sensor/2" share the route, so a comparison would swallow the second one.
  if (location.hash !== `#/${state.route}`) applyHash();
});

/**
 * renderAll redraws whichever view is on screen.
 *
 * It is async because one of the four is: the settings page fetches the accounts, the
 * example data, the places and the maintenance windows before it can draw a panel, and
 * it rebuilds #settings-body in one go when that comes back. Callers that do not await
 * it are fire-and-forget and always were — but repaintForLanguage does await it, and
 * that is not tidiness. A repaint that returns before the page underneath has been
 * rebuilt is a repaint that has not happened yet: the next thing the reader does lands
 * on a control that is about to be replaced, which is how a language switch could lose
 * the focus somebody had in the settings form.
 */
async function renderAll() {
  if (state.route === 'dashboard') renderDashboard();
  if (state.route === 'incidents') renderIncidents();
  if (state.route === 'certificates') renderCertificates();
  if (state.route === 'channels') renderChannels();
  if (state.route === 'settings') await renderSettings();
}

// ---------------------------------------------------------------------------
// dashboard
// ---------------------------------------------------------------------------

$('#search').addEventListener('input', (event) => {
  state.query = event.target.value.trim().toLowerCase();
  renderDashboard();
});

function visibleSensors() {
  if (!state.query) return state.sensors;
  return state.sensors.filter((c) => {
    const haystack = [c.name, c.target, c.type, c.group, ...(c.tags || [])].join(' ').toLowerCase();
    return haystack.includes(state.query);
  });
}

/**
 * updateMood sets the colour of the glow behind the page: the worst thing on the
 * dashboard. A sensor that is down because of a maintenance window or a parent is
 * not a new problem, so it does not turn the page red on its own.
 *
 * It belongs wherever a status changes, not only where the page is redrawn: the
 * live stream changes the header's sentence without a redraw, and the two must
 * not contradict each other.
 */
function updateMood() {
  const live = state.sensors.filter((x) => !x.excuse);
  document.documentElement.dataset.mood = live.some((x) => x.status === 'down') ? 'down'
    : live.some((x) => x.status === 'warn') ? 'warn' : 'ok';
}

function renderDashboard() {
  updateMood();

  // The header first, and through the strip's own refresh rather than a rebuild:
  // this runs on every poll, and rebuilding would take the mini map's viewport
  // with it once a minute, forever.
  widgetsUI.refresh();
  const sensors = visibleSensors();
  const groups = $('#groups');
  groups.className = `groups layout-${ui.layout}`;

  $('#dashboard-empty').hidden = state.sensors.length !== 0;
  if (state.sensors.length === 0) {
    unmountMap();
    groups.innerHTML = '';
    return;
  }
  if (sensors.length === 0) {
    unmountMap();
    groups.innerHTML = emptyBlock(t('dashboard.noneMatching', { query: state.query }));
    return;
  }

  // Tear the map down before its container is refilled. It is a live element
  // with its own listeners and a running viewport, and replacing the markup
  // around it would leave all of that pointing at a container that is gone.
  unmountMap();

  switch (ui.layout) {
    case 'list':
      groups.innerHTML = renderByGroup(sensors, renderList);
      break;
    case 'tree':
      groups.innerHTML = layouts.renderTree(sensors, state.sites, layoutContext());
      break;
    case 'wall':
      groups.innerHTML = layouts.renderWall(sensors, state.sites, layoutContext());
      break;
    case 'map':
      groups.innerHTML = '<div id="map-host" class="map-host"></div>';
      void mountMap();
      break;
    default:
      groups.innerHTML = renderByGroup(sensors, (items) => `<div class="cards">${items.map(renderCard).join('')}</div>`);
  }
}

/**
 * emptyBlock is the one shape an empty panel, list or table has.
 *
 * The sentence is the one the panel already had — what would put something there —
 * and this only decides how it is drawn. A table with no rows, a list with nothing
 * in it and a form that has nothing to show all get the same box, so that "there is
 * nothing here" looks the same everywhere rather than looking like a mistake in
 * some places and like a sentence in others.
 */
function emptyBlock(text, { title = '', action = '' } = {}) {
  return `<div class="empty empty-inline">
    ${title ? `<h2>${esc(title)}</h2>` : ''}
    <p>${esc(text)}</p>
    ${action}
  </div>`;
}

/** loadingLine is where something is about to be, in the shape it will have. */
function loadingLine(text) {
  return `<div class="loading loading-inline">${esc(text)}</div>`;
}

/**
 * renderByGroup lays sensors out under the heading of the group they belong to,
 * in the order they arrived. It is what the card and list views have always
 * done; the tree and the wall do their own, deeper, nesting.
 *
 * The heading wears what the settings say about the group — its symbol and its
 * colour — and a group nobody has said anything about keeps the plain heading it
 * has always had. That is the ordinary case, so it is the one the markup falls back
 * to rather than the one it is special-cased for.
 */
function renderByGroup(sensors, render) {
  const byGroup = new Map();
  for (const sensor of sensors) {
    const key = sensor.group || '';
    if (!byGroup.has(key)) byGroup.set(key, []);
    byGroup.get(key).push(sensor);
  }

  // The groups in the order somebody arranged, not the order their first sensor
  // happens to arrive in. The ungrouped sensors stay last: they are not a group
  // somebody can place.
  const order = (name) => {
    if (!name) return Number.MAX_SAFE_INTEGER;
    return iconUI.groupOf(state.groups, name)?.sort_order ?? 0;
  };
  const names = [...byGroup.keys()].sort((a, b) => {
    if (!a || !b) return a === b ? 0 : (a ? -1 : 1);
    return order(a) - order(b) || a.localeCompare(b);
  });

  const admin = can('admin');
  let html = '';
  for (const group of names) {
    const items = byGroup.get(group);
    if (group) {
      const settings = iconUI.groupOf(state.groups, group);
      const down = items.filter((c) => c.status === 'down').length;
      // The same sentence the tree and the wall put on their headings, so that a
      // group says how much is in it the same way in all four views.
      const count = down > 0
        ? t('sites.sensorCountDown', { count: items.length, down })
        : t('sites.sensorCount', { count: items.length });
      html += `<h2 class="group-title"${iconUI.colourAttr(settings)} data-group-heading="${esc(group)}"` +
        `${admin ? ' draggable="true"' : ''}>` +
        `${admin ? '<span class="drag-grip" aria-hidden="true" title="' + esc(t('groups.dragHint')) + '">⠿</span>' : ''}` +
        `${iconUI.groupIcon(settings)}<span class="group-name">${esc(group)}</span>` +
        `<span class="group-count">${esc(count)}</span></h2>`;
    }
    html += render(items);
  }
  return html;
}

/**
 * layoutContext is what the tree and the wall are handed besides the sensors.
 *
 * The callbacks are the same ones the cards already use, so every view opens the
 * same detail and offers the same buttons — the layouts module never learns what
 * any of it does, it only draws. The groups come along as data rather than as a way
 * to ask, so that a layout can draw a heading without knowing where the settings
 * came from.
 */
function layoutContext() {
  return { statusPill, cardActions, sparkline: C.sparkline, openDetail, groups: state.groups };
}

/**
 * mountMap draws the map, with the tile source the settings carry.
 *
 * The settings request is made here rather than at boot because only this one
 * view needs it, and it is made against a re-queried host: the fetch can come
 * back after another refresh has already replaced the container, and mounting
 * into the element that is gone would draw a map nobody is looking at.
 */
async function mountMap() {
  const host = $('#map-host');
  if (!host) return;
  const settings = state.settings || (await loadSettings().catch(() => null));
  const again = $('#map-host');
  if (!again || ui.layout !== 'map') return;
  const map = (settings && settings.map) || {};
  state.mapHandle = mapUI.mount(again, {
    sites: state.sites,
    sensors: state.sensors,
    tileURL: map.tile_url || '',
    attribution: map.attribution || '',
    // "off" is the only value that means off: a missing row, which is every
    // installation that never opened the panel, means the borders are drawn.
    borders: map.borders !== 'off',
    onOpenSensor: openDetail,
  });
}

/** Stop the map, if one is running. Safe to call when none is. */
function unmountMap() {
  if (state.mapHandle) {
    state.mapHandle.unmount();
    state.mapHandle = null;
  }
}

/**
 * mountWidgets wires the dashboard header.
 *
 * The drawing lives in widgets.js, which is a leaf the way search.js is: it is
 * handed the state and the four things a tile's button can do, and reaches back
 * into nothing here. The one thing that goes the other way is the new list of
 * widgets, which comes back through `onChange` and is written with the same
 * persistUI every other preference uses — so a list the server refuses springs
 * back on its own, exactly like a theme that was refused.
 */
function mountWidgets() {
  widgetsUI.mount($('#summary'), $('#widgets-tools'), {
    state: () => state,
    // The clock reads one of them — see clockTime in that module — and reads it through
    // a getter rather than once, because the tile is drawn before any preference has
    // been chosen and again after somebody changes one.
    ui: () => ui,
    can,
    openDetail,
    setRoute,
    newSensor: () => openSensorEditor(null),
    toggleLive: () => persistUI('live', ui.live === 'off' ? 'on' : 'off'),
    // The tiles need the tile server and its credit, which live on the map
    // settings. Read through a getter because the strip is drawn before the
    // settings have ever been fetched, and again once they have.
    mapSettings: () => {
      const map = (state.settings && state.settings.map) || {};
      return {
        tileURL: map.tile_url || '',
        attribution: map.attribution || '',
        borders: map.borders !== 'off',
      };
    },
    onChange: (list) => persistUI('widgets', list.join(',')),
    onArranging: () => syncDashboardControls(),
  });
}

/** statusWord is the status as a word. The one place the five are named. */
function statusWord(status) {
  const key = { up: 'status.up', down: 'status.down', warn: 'status.warn', paused: 'status.paused' }[status]
    || 'status.unknown';
  return t(key);
}

/**
 * channelKey, channelWord and channelTone describe where a build came from.
 *
 * The channel is stamped into the binary by whichever workflow produced it, because a
 * container cannot see the tag it was pulled by: an installation following `latest` and
 * one following `dev` are identical from the inside — the same version, the same commit,
 * the same date whenever both follow the same push. It is the first thing to look at
 * when a feature is not where it should be, and on a machine running two containers it
 * is the only thing that tells them apart.
 *
 * An unknown value falls to `local` rather than to a blank. A channel nothing recognises
 * is a build nobody can place, and that is what `local` means.
 */
function channelKey(channel) {
  return channel === 'release' || channel === 'dev' ? channel : 'local';
}

function channelWord(channel) {
  return t('settings.channelName.' + channelKey(channel));
}

// Green for a release and violet for anything else, which is the same violet the
// maintenance badge uses for "this is what I said it would be". A local build is not a
// problem and should not look like one.
function channelTone(channel) {
  return channelKey(channel) === 'release' ? 'up' : 'maint';
}

/**
 * statusPill draws the state of one sensor: what the probe found, and — while a
 * maintenance window is running over it — that the state is expected.
 *
 * Two pills and not one recoloured one. The status stays whatever the probe found,
 * because a card that went purple while the box was genuinely unreachable would be
 * lying about the one thing a card is for. What the second pill adds is the sentence
 * somebody needs in order to decide whether to get up: this one is down, and I
 * arranged it.
 *
 * It takes the sensor rather than the status word, which is what puts the second pill
 * in every place a state is drawn — the card, the table row, the tree branch, the wall
 * tile — from one function. A view added later cannot be the only one without it.
 */
/**
 * tagChip draws one tag: its symbol and colour when it has settings, the word
 * alone when it does not. A tag with no settings is still a tag, so the plain
 * shape has to be the ordinary one and not a broken one.
 */
function tagChip(name) {
  const tag = iconUI.groupOf(state.tags, name);
  const attr = tag && tag.colour ? ` data-colour="${esc(tag.colour)}"` : '';
  const icon = tag ? iconUI.groupIcon(tag, 14) : '';
  return `<span class="tag-chip"${attr}>${icon}${esc(name)}</span>`;
}

/**
 * pillLook is the class and the word of a sensor's status pill. A container-update
 * sensor is about how many updates wait, not about being up.
 */
function pillLook(s) {
  const updates = s.type === 'docker_updates' && s.status === 'up' && s.last_sensor;
  return {
    cls: updates && s.status_code > 0 ? 'warn' : s.status,
    word: updates ? C.updatesText(s.status_code || 0) : statusWord(s.status),
  };
}

function statusPill(sensor) {
  const s = sensor || {};
  // The pill and its badge are one box, and that is not tidiness: the tree draws a
  // row as a five-column grid — status, name, sparkline, uptime, buttons — and two
  // elements where the first column expected one pushed everything after it into
  // the wrong column and wrapped the last one onto a second line. A sensor that was
  // excused was therefore the one row in the tree that came apart, which is exactly
  // the row somebody is looking at when something is wrong.
  const { cls, word } = pillLook(s);
  return `<span class="pill-group">` +
    `<span class="pill st-${esc(cls)}"><i class="dot"></i>${esc(word)}</span>` +
    excuseBadge(s) + `</span>`;
}

/**
 * excuseBadge is the marker for a sensor that is down for a reason that is not its own,
 * or the empty string when the status is its own business.
 *
 * One function because there are two places that draw it — the cards and the detail
 * dialog — and they had drifted apart within the hour: the dialog was still asking for
 * `in_maintenance`, which is the field this replaced, so a sensor that the card behind
 * it was marking as Dependent showed up in the dialog as plain "Down".
 */
function excuseBadge(sensor) {
  const s = sensor || {};
  if (s.excuse === 'dependency') {
    return `<span class="pill st-dep" title="${esc(t('dependent.badgeHint'))}">${esc(t('dependent.badge'))}</span>`;
  }
  if (s.excuse === 'maintenance') {
    return `<span class="pill st-maint" title="${esc(t('windows.badgeHint'))}">${esc(t('windows.badge'))}</span>`;
  }
  return '';
}

/**
 * button builds one icon button for a card.
 *
 * Two things can stand in the way of a button doing something, and both are said
 * out loud rather than hidden. A sensor declared in the configuration file cannot
 * be changed from the dashboard at all, whatever the role; anything else the
 * signed-in account may not do is greyed out and names the role that would be
 * allowed — a viewer therefore sees the same card as an administrator, and can see
 * that pausing a sensor is a thing this dashboard does, just not something they
 * do. Hiding the buttons instead would make the dashboard a different product
 * depending on who is looking.
 */
function button(action, id, glyph, label, roles, managed, cls = '') {
  const blocked = managed ? t('sensor.managed') : denied(roles);
  const title = blocked || label;
  return `<button class="icon-btn${cls}" data-action="${action}" data-id="${id}"
    title="${esc(title)}" aria-label="${esc(title)}"${blocked ? ' disabled' : ''}>${glyph}</button>`;
}

function cardActions(sensor) {
  // Acknowledge hangs off the outage, not the sensor, so the button is only
  // there while the sensor is actually down — a paused sensor never is.
  const open = sensor.open_incident;
  const ack = open
    ? button(open.acked_at ? 'unack' : 'ack', sensor.id, open.acked_at ? '🔔' : '🔕',
      open.acked_at ? t('ack.undo') : t('ack.action'), 'operator', false,
      open.acked_at ? ' is-acked' : '')
    : '';
  const managed = sensor.managed;
  const pausable = sensor.enabled ? t('status.paused') : t('status.up');
  return `
    <div class="card-actions">
      ${ack}
      ${button('up', sensor.id, '↑', t('sensor.moveUp'), 'admin', managed)}
      ${button('down', sensor.id, '↓', t('sensor.moveDown'), 'admin', managed)}
      ${button('probe', sensor.id, '⟳', t('sensor.runNow'), 'operator', managed)}
      ${button('toggle', sensor.id, sensor.enabled ? '⏸' : '▶', pausable, 'operator', managed)}
      ${button('edit', sensor.id, '✎', t('sensor.edit'), 'admin', managed)}
    </div>`;
}

function cardStats(sensor) {
  return `
    <div class="card-stats">
      <span title="${esc(t('summary.uptime'))}">${esc(t('summary.dayShort'))} <b>${esc(C.fmtPct(sensor.uptime_24h))}</b></span>
      <span>${esc(t('summary.weekShort'))} <b>${esc(C.fmtPct(sensor.uptime_7d))}</b></span>
      <span>${esc(t('summary.monthShort'))} <b>${esc(C.fmtPct(sensor.uptime_30d))}</b></span>
      ${isUPS(sensor) || reading(sensor) || sensor.type === 'docker_updates' ? '' : `<span class="muted">${esc(t('detail.averageShort'))} ${esc(C.fmtLatency(sensor.avg_latency_ms))}</span>`}
    </div>`;
}

/** isUPS: a NUT sensor that has reported its numbers at least once. */
function isUPS(sensor) {
  return C.isUPSSensor(sensor) && sensor.metrics && Number.isFinite(sensor.metrics.charge);
}

/** reading: what a card shows instead of a latency curve, '' when latency is the point. */
function reading(sensor) {
  return isUPS(sensor) ? '' : C.sensorReading(sensor);
}

/**
 * renderCard draws one sensor as a card.
 *
 * The symbol leads the name, and it is the sensor's own: nothing here asks what
 * type it is. A ping sensor and an HTTP sensor on the same box are two rows of one
 * story, and which drawing somebody chose for each is more use on a dashboard than
 * the type they already know.
 */
function renderCard(sensor) {
  const down = sensor.status === 'down';
  const acked = sensor.open_incident?.acked_at;
  const example = sensor.origin === 'example';
  return `
    <article class="card st-${esc(sensor.status)}${down ? ' is-down' : ''}${sensor.excuse ? ' in-excused in-' + esc(sensor.excuse) : ''}${acked ? ' is-acked' : ''}${example ? ' is-example' : ''}" data-id="${sensor.id}" data-origin="${esc(sensor.origin || '')}" tabindex="0">
      <header class="card-head">
        ${statusPill(sensor)}
        <h3 class="card-name" title="${esc(sensor.name)}">${iconUI.iconMarkup(sensor.icon, { size: 16, cls: 'icon-lead' })}${esc(sensor.name)}</h3>
        ${example ? `<span class="pill badge-example" title="${esc(t('examples.badgeHint'))}">${esc(t('examples.badge'))}</span>` : ''}
        ${acked ? `<span class="pill st-acked" title="${esc(t('ack.badge'))}">🔕 ${esc(t('ack.short'))}</span>` : ''}
      </header>
      <p class="card-target" title="${esc(sensor.target)}">${esc(sensor.target)}</p>
      ${sensor.message && !sensor.backup_jobs?.length && !(isUPS(sensor) && sensor.status === 'up')
        && !(reading(sensor) && sensor.status === 'up' && sensor.type !== 'docker_updates')
        ? `<p class="card-message">${esc(sensor.message)}</p>` : ''}
      ${sensor.backup_jobs?.length
        ? C.jobStrips(sensor.backup_jobs)
        : isUPS(sensor)
          ? C.upsGauges(sensor.metrics)
          : sensor.type === 'docker_updates'
            // The pill already says "2 updates" and the message names them; a
            // latency curve of registry lookups would say nothing.
            ? ''
            : reading(sensor)
              ? `<p class="card-reading">${esc(reading(sensor))}</p>`
              : `<div class="card-spark">${C.sparkline(sensor.sparkline || [], { width: 240, height: 34 })}</div>`}
      <footer class="card-foot">
        ${cardStats(sensor)}
        <span class="card-meta muted">${esc(C.fmtAgo(sensor.last_sensor))}</span>
        ${cardActions(sensor)}
      </footer>
    </article>`;
}

/**
 * renderListRow is one sensor as one table row.
 *
 * Split out from renderList because the live dashboard replaces a single row when
 * a probe lands, and a row built by a second, parallel piece of code is a row that
 * will eventually differ from the ones the table draws. It is the row the table
 * would have drawn, on its own.
 */
function renderListRow(sensor) {
  return `
    <tr class="row st-${esc(sensor.status)}${sensor.status === 'down' ? ' is-down' : ''}${sensor.excuse ? ' in-excused in-' + esc(sensor.excuse) : ''}" data-id="${sensor.id}">
      <td>${statusPill(sensor)}</td>
      <td class="cell-name">
        <b>${iconUI.iconMarkup(sensor.icon, { size: 16, cls: 'icon-lead' })}${esc(sensor.name)}</b>
        <span class="muted">${esc(sensor.target)}</span>
      </td>
      <td>${C.sparkline(sensor.sparkline || [], { width: 140, height: 26 })}</td>
      <td class="num">${esc(C.fmtPct(sensor.uptime_24h))}</td>
      <td class="num">${esc(C.fmtLatency(sensor.latency_ms))}</td>
      <td class="muted">${esc(C.fmtAgo(sensor.last_sensor))}</td>
      <td>${cardActions(sensor)}</td>
    </tr>`;
}

function renderList(sensors) {
  const rows = sensors.map(renderListRow).join('');
  return `<div class="table-wrap"><table class="sensors-table">
    <thead><tr>
      <th></th><th>${esc(t('field.sensor'))}</th><th></th>
      <th class="num">24h</th><th class="num">${esc(t('field.latency'))}</th>
      <th>${esc(t('detail.lastProbe'))}</th><th></th>
    </tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

// Card and row interactions.
$('#groups').addEventListener('click', async (event) => {
  const action = event.target.closest('[data-action]');
  const holder = event.target.closest('[data-id]');
  if (!holder) return;
  const id = Number(holder.dataset.id);

  if (!action) {
    openDetail(id);
    return;
  }
  event.stopPropagation();
  const sensor = state.sensors.find((c) => c.id === id);
  if (!sensor) return;

  try {
    switch (action.dataset.action) {
      case 'probe': {
        action.disabled = true;
        // A speed test runs for longer than the ordinary request may take, and may
        // have to wait for another one first.
        const result = await api(`/api/sensors/${id}/probe`, {
          method: 'POST',
          timeout: Math.max(API_TIMEOUT_MS, sensor.type === 'speedtest' ? sensor.timeout * 2000 : 0),
        });
        toast(`${sensor.name}: ${result.success ? t('sensor.testOk') : t('sensor.testFail')} · ${C.fmtLatency(result.latency_ms)}`, result.success ? 'ok' : 'error');
        await refresh({ background: true });
        break;
      }
      case 'toggle':
        // A narrow request of its own rather than the whole sensor: pausing is the
        // one change an operator may make, and sending every field back would mean
        // sending fields they are not allowed to write. The server takes exactly
        // this one, and refuses anything else.
        //
        // Which is also what makes sending it bare safe. A whole-sensor payload has
        // to carry every field the sensor has, and the day it misses one — a site, a
        // parent — the pause quietly clears it.
        await api(`/api/sensors/${id}`, { method: 'PATCH', body: { enabled: !sensor.enabled } });
        await refresh({ background: true });
        break;
      case 'edit':
        openSensorEditor(sensor);
        break;
      case 'ack':
        openAckDialog(sensor.open_incident?.id);
        break;
      case 'unack':
        await unack(sensor.open_incident?.id);
        break;
      case 'up':
      case 'down':
        await moveSensor(sensor, action.dataset.action === 'up' ? -1 : 1);
        break;
      default:
        break;
    }
  } catch (err) {
    toast(err.message, 'error');
    action.disabled = false;
  }
});

$('#groups').addEventListener('keydown', (event) => {
  if (event.key !== 'Enter') return;
  const holder = event.target.closest('[data-id]');
  if (holder) openDetail(Number(holder.dataset.id));
});

/** Move a sensor up or down within the display order. */
async function moveSensor(sensor, delta) {
  const ids = state.sensors.map((c) => c.id);
  const index = ids.indexOf(sensor.id);
  const target = index + delta;
  if (index < 0 || target < 0 || target >= ids.length) return;
  [ids[index], ids[target]] = [ids[target], ids[index]];
  await api('/api/sensor-order', { method: 'PUT', body: { ids } });
  await refresh({ background: true });
}

// ---------------------------------------------------------------------------
// sensor detail
// ---------------------------------------------------------------------------

async function openDetail(id) {
  const sensor = state.sensors.find((c) => c.id === id);
  // Not found: either the summary has not arrived yet or the sensor is gone.
  //
  // The first case is not only the deep link it used to be. The certificates
  // tab loads its own list, so on a cold load its rows can be on screen before
  // the summary that carries the sensors has come back, and a click in that
  // moment must not be swallowed. It is queued instead, and refresh opens it on
  // the way back. After a summary there is nothing to wait for: the id is a
  // sensor that is gone, and a link that is simply early should not look like
  // an error.
  if (!sensor) {
    if (state.summary === null) state.pendingDetail = id;
    return;
  }
  state.detail = id;
  state.pendingDetail = null;
  // Keep the URL on the sensor so the back button returns to the dashboard, and
  // so copying the address bar shares the same link the alert sent.
  if (location.hash !== `#/sensor/${id}`) history.replaceState(null, '', `#/sensor/${id}`);

  const sheet = $('#detail');
  // The symbol the card and the tree already draw, in the window's own heading.
  // Without it the dialog is the one place a sensor appears without the thing that
  // tells it apart at a glance, and a window that opens on a bare name reads like a
  // different sensor from the card it was opened from.
  $('#detail-title').innerHTML =
    iconUI.iconMarkup(sensor.icon, { size: 20, cls: 'icon-lead' }) + esc(sensor.name);
  detailProbes = 0;
  syncDetailStatus(sensor);
  hideDetailNotice();
  const open = sensor.open_incident;
  const ackButton = open
    ? (open.acked_at
      ? `<button class="btn btn-ghost" data-action="unack">🔔 ${esc(t('ack.undo'))}</button>`
      : `<button class="btn" data-action="ack">🔕 ${esc(t('ack.action'))}</button>`)
    : '';
  $('#detail-actions').innerHTML = `
    <div class="range-picker" id="range-picker">
      ${['1h', '24h', '7d', '30d', '90d'].map((r) => `<button class="chip${r === state.range ? ' active' : ''}" data-range="${r}">${esc(t(`range.${r}`))}</button>`).join('')}
    </div>
    ${ackButton ? `<div class="detail-ack">${ackButton}</div>` : ''}`;
  $('#detail-body').innerHTML = loadingLine(t('incidents.loading'));
  sheet.showModal();
  // The keystroke that opened this window must not land inside it. Enter in the
  // search box runs this from a keydown handler and the browser has not finished
  // with that key: the `keypress` still to come goes to whatever holds focus by
  // then, and a `keypress` on a <button> is an activation. showModal() has just
  // focused the × button, so the window opened and shut on the one key — and
  // preventDefault() on the keydown does not help, because cancelling a keydown
  // does not cancel its keypress. Focusing the sheet itself leaves the tail of
  // the keystroke nothing to press. It is also where somebody with a keyboard
  // should land: this window is a thing to read rather than a form to fill, and
  // the first Tab from here reaches the range chips.
  sheet.focus();

  $('#range-picker').addEventListener('click', (event) => {
    const chip = event.target.closest('[data-range]');
    if (!chip) return;
    state.range = chip.dataset.range;
    $$('#range-picker .chip').forEach((c) => c.classList.toggle('active', c === chip));
    loadDetailBody(id);
  });

  await loadDetailBody(id);
}

// detailLoad numbers the draws of the window, so that an answer which arrives late
// — a UPS that took ten seconds, a range that was left again — can tell that the
// window has moved on.
let detailLoad = 0;

// How long the window waits for a UPS before it opens without it. One that is well
// answers within this, and the window is then drawn once instead of twice.
const UPS_GRACE_MS = 300;

async function loadDetailBody(id) {
  const load = ++detailLoad;
  const current = () => load === detailLoad && state.detail === id;
  const body = $('#detail-body');
  const range = state.range;
  try {
    const sensor = state.sensors.find((c) => c.id === id);
    const nut = C.isUPSSensor(sensor);
    const value = C.isValueSensor(sensor) && sensor.unit !== 'duration';
    const mos = sensor?.type === 'mos';
    const speed = sensor?.type === 'speedtest';
    // The one answer that comes from the device and not from the database. It can
    // take ten seconds or fail while the stored history is fine, so nothing waits
    // for it: the window shows what it has, and the live values follow.
    let live = { pending: true };
    const liveRead = nut
      ? api(`/api/sensors/${id}/ups`).catch((err) => ({ error: err.message })).then((answer) => { live = answer; })
      : null;
    const [series, uptime, results, backups, metrics, containers, nas] = await Promise.all([
      api(`/api/sensors/${id}/series?range=${range}`),
      api(`/api/sensors/${id}/uptime?range=${range}`),
      api(`/api/sensors/${id}/results?limit=40`),
      sensor?.type === 'duplicati' ? api(`/api/sensors/${id}/duplicati?runs=60`) : null,
      nut || value || mos || speed ? api(`/api/sensors/${id}/metrics?range=${range}`) : null,
      sensor?.type === 'docker_updates' ? api(`/api/sensors/${id}/containers`) : null,
      mos ? api(`/api/sensors/${id}/mos`).catch(() => null) : null,
    ]);
    if (liveRead) await Promise.race([liveRead, new Promise((done) => { setTimeout(done, UPS_GRACE_MS); })]);
    if (!current()) return;
    const ups = () => ({ live, points: metrics?.points || [], range });
    body.innerHTML = detailMarkup(id, series, uptime, results, backups,
      nut ? ups() : null,
      { containers, values: value ? { points: metrics?.points || [], range } : null,
        mos: mos ? { points: metrics?.points || [], range, report: nas } : null,
        speed: speed ? { points: metrics?.points || [], range } : null });
    // Everything that had accumulated is on screen now.
    detailProbes = 0;
    hideDetailNotice();
    if (live.pending && liveRead) {
      await liveRead;
      const slot = current() && $('#detail-ups');
      const now = state.sensors.find((c) => c.id === id);
      if (slot && now) slot.innerHTML = upsMarkup(now, ups(), C.widthOf(body, 720));
    }
  } catch (err) {
    if (!current()) return;
    body.innerHTML = `<p class="form-error">${esc(err.message)}</p>`;
  }
}

// detailProbes counts the probes that have landed since the window's body was
// last drawn. It is not how many were missed — nothing here is missed, the model
// is patched either way — but how much of what is on screen has aged.
let detailProbes = 0;

/**
 * syncDetailStatus moves the pill in the window's header, and nothing else.
 *
 * It takes the sensor rather than the status word so that a window open across the
 * start of a maintenance window picks the marker up with the next probe, the same way
 * it picks up a status change — the one thing in this dialog that is cheap enough to
 * redraw under somebody who is reading it.
 */
function syncDetailStatus(sensor) {
  const el = $('#detail-status');
  if (!el) return;
  const c = sensor || {};
  const look = pillLook(c);
  el.className = `pill st-${esc(look.cls)}`;
  el.innerHTML = `<i class="dot"></i>${esc(look.word)}`;
  const heading = $('#detail-title');
  if (!heading || !heading.parentElement) return;
  // The maintenance pill lives beside the status pill in the header, built the same
  // way the cards build it, so the two cannot drift apart.
  const existing = heading.parentElement.querySelector('.pill.st-maint');
  if (c.excuse && !existing) {
    heading.insertAdjacentHTML('afterend', excuseBadge(c));
  } else if (!c.excuse && existing) {
    existing.remove();
  } else if (c.excuse && existing) {
    // The reason can change while the window is open — a parent that was down recovers
    // and a maintenance window begins — so the badge is replaced rather than kept.
    existing.outerHTML = excuseBadge(c);
  }
}

/**
 * noteDetailProbe counts a probe into the open window and offers to redraw it.
 *
 * The body is deliberately *not* rebuilt when the sensor being read is probed.
 * The latency curve would rescale under the cursor, the axis would jump, the
 * table would reorder — once a minute, on the one screen somebody is actually
 * studying. So the pill follows the status, which is a single word and costs
 * nothing to move, and everything else is offered: a quiet line saying how many
 * probes have gone by, which the reader presses when they are ready.
 */
function noteDetailProbe(sensor) {
  detailProbes += 1;
  syncDetailStatus(sensor);
  const notice = $('#detail-notice');
  if (!notice) return;
  notice.hidden = false;
  notice.textContent = detailProbes === 1
    ? t('detail.newProbe', { count: detailProbes })
    : t('detail.newProbes', { count: detailProbes });
}

function hideDetailNotice() {
  const notice = $('#detail-notice');
  if (notice) notice.hidden = true;
}

function detailMarkup(id, series, uptime, results, backups, ups, extra = {}) {
  const sensor = state.sensors.find((c) => c.id === id) || {};
  const stats = uptime.uptime || {};
  const summary = uptime.incidents || {};
  const width = C.widthOf(body(), 720);

  const outage = sensor.open_incident;
  const acked = outage?.acked_at
    ? `<span class="ack-note">🔕 ${esc(t('ack.short'))} · ${esc(C.fmtDateTime(outage.acked_at))}${outage.ack_note ? ` · ${esc(outage.ack_note)}` : ''}</span>`
    : '';
  const open = outage
    ? `<div class="banner crit">${esc(t('detail.openSince'))} ${esc(C.fmtDateTime(outage.started_at))} · ${esc(C.fmtDuration(Date.now() - new Date(outage.started_at).getTime()))} ${acked}</div>`
    : '';

  // What this sensor sits behind, and what sits behind it.
  //
  // The dialog is where somebody has gone to look at one sensor, and the relationship is
  // the one thing about it that is not visible on the card: the badge says "expected"
  // when a parent is down, and says nothing at all when everything is fine. That is the
  // case this is for — a sensor that is behind another one and currently green, where
  // the only clue was the editor.
  //
  // Both directions, because they answer different questions: what happens to this one
  // if something else goes, and what happens to other people's sensors if this one does.
  const parent = (state.sensors || []).find((c) => c.name === sensor.parent);
  const dependents = (state.sensors || []).filter((c) => c.parent === sensor.name);
  const links = [
    sensor.parent
      ? `<span>${esc(t('detail.dependsOn', { name: sensor.parent }))}${
          parent ? ` <span class="pill st-${esc(parent.status)}">${esc(statusWord(parent.status))}</span>` : ''}</span>`
      : '',
    dependents.length === 1
      ? `<span>${esc(t('detail.dependedOnBy'))}</span>`
      : dependents.length
        ? `<span>${esc(t('detail.dependedOnByPlural', { count: dependents.length }))}</span>`
        : '',
  ].filter(Boolean).join('');
  const relationships = links ? `<p class="muted small detail-links">${links}</p>` : '';
  const tags = (sensor.tags || []).map(tagChip).join('');
  const tagLine = tags ? `<p class="detail-tags">${tags}</p>` : '';

  // Latency is the point of a reachability check, and beside it for a sensor
  // that reads a value, a whole UPS or a list of containers.
  const updates = sensor.type === 'docker_updates';
  const valued = !!extra.values;
  const mosData = extra.mos;
  // A speed test's latency is its ping, which has a chart of its own.
  const speed = extra.speed;
  const noLatency = !!ups || updates || valued || !!mosData || !!speed || C.isValueSensor(sensor);
  const resultWord = (r) => (updates && r.success
    ? C.updatesText(r.status_code || 0)
    : r.success ? t('status.up') : t('status.down'));
  const rows = (results || []).map((r) => `
    <tr class="${r.success ? (updates && r.status_code > 0 ? 'row-warn' : '') : 'row-crit'}">
      <td class="muted">${esc(C.fmtDateTime(r.ts))}</td>
      <td>${esc(resultWord(r))}</td>
      ${noLatency ? '' : `<td class="num">${esc(C.fmtLatency(r.latency_ms))}</td>`}
      <td class="muted">${esc(r.message)}</td>
    </tr>`).join('');

  return `
    ${open}
    <p class="muted detail-sub">${esc(sensor.type)} · ${esc(sensor.target)}${sensor.group ? ` · ${esc(sensor.group)}` : ''}</p>
    ${tagLine}
    ${relationships}
    ${ups ? `<div id="detail-ups">${upsMarkup(sensor, ups, width)}</div>` : ''}
    ${updates ? containersMarkup(sensor, extra.containers) : ''}
    ${valued ? valueMarkup(sensor, extra.values, width) : ''}
    ${mosData ? mosMarkup(sensor, mosData, width) : ''}
    ${speed ? speedMarkup(sensor, speed, width) : ''}
    ${ups || valued || mosData || speed ? `<h3 class="section-title">${esc(t('ups.availability'))}</h3>` : ''}
    ${updates ? '' : `<div class="detail-stats">
      <div class="stat"><span class="stat-label">${esc(t('detail.uptime'))}</span><span class="stat-value">${esc(C.fmtPct(stats.percent))}</span></div>
      ${noLatency ? '' : `<div class="stat"><span class="stat-label">${esc(t('detail.avg'))}</span><span class="stat-value">${esc(C.fmtLatency(stats.latency_ms))}</span></div>`}
      <div class="stat"><span class="stat-label">${esc(t('detail.incidents'))}</span><span class="stat-value">${summary.count ?? 0}</span></div>
      <div class="stat"><span class="stat-label">${esc(t('detail.downtime'))}</span><span class="stat-value">${esc(C.fmtDuration(summary.down_ms))}</span></div>
    </div>`}
    ${backups ? duplicatiMarkup(backups, width) : ''}
    ${noLatency ? '' : `<h3 class="section-title">${esc(t('field.latency'))}</h3>
    ${C.latencyChart(series.points || [], { width, height: 190, emptyText: t('sensor.none') })}`}
    ${updates ? '' : `<h3 class="section-title">${esc(t('sensor.history'))}</h3>
    ${C.uptimeStrip(series.points || [], { width, height: 32 })}`}
    <h3 class="section-title">${esc(t(updates ? 'updates.recent' : 'sensor.recent'))}</h3>
    <div class="table-wrap"><table class="results-table">
      <thead><tr><th>${esc(t('field.time'))}</th><th>${esc(t('field.result'))}</th>${noLatency ? '' : `<th class="num">${esc(t('field.latency'))}</th>`}<th>${esc(t('field.message'))}</th></tr></thead>
      <tbody>${rows || `<tr><td colspan="4" class="muted">${esc(t('sensor.none'))}</td></tr>`}</tbody>
    </table></div>`;
}

function body() {
  return $('#detail-body');
}

// ---------------------------------------------------------------------------
// container updates, in a container-update sensor's window
// ---------------------------------------------------------------------------

/** "sha256:4f3c…" → "4f3c2a1b9e0d", for a version an image does not name. */
function shortDigest(d) {
  return String(d || '').replace(/^sha256:/, '').slice(0, 12);
}

function containersMarkup(sensor, report) {
  const list = report?.containers || [];
  if (!list.length) {
    return `<p class="muted">${esc(t(sensor.last_sensor ? 'updates.nothing' : 'updates.notYet'))}</p>`;
  }
  const count = (st) => list.filter((c) => c.status === st).length;
  const pending = count('update');
  const head = `
    <div class="updates-hero">
      <p class="updates-big${pending ? ' has-updates' : ''}">${esc(C.updatesText(pending))}</p>
      <p class="muted small">${esc(t('updates.summary', { total: list.length, current: count('current'), skipped: count('skipped') }))}
        ${report.checked ? ` · ${esc(t('updates.checked', { ago: C.fmtAgo(report.checked) }))}` : ''}</p>
    </div>`;
  const version = (v, d) => (v
    ? `<b>${esc(v)}</b>${d ? ` <span class="muted mono" title="${esc(d)}">${esc(shortDigest(d))}</span>` : ''}`
    : d ? `<span class="mono" title="${esc(d)}">${esc(shortDigest(d))}</span>` : '<span class="muted">—</span>');
  const rows = list.map((c) => {
    const state = c.status === 'update'
      ? `<span class="pill st-warn">${esc(t('updates.status.update'))}</span>`
      : c.status === 'skipped'
        ? `<span class="pill st-paused" title="${esc(c.note || '')}">${esc(t('updates.status.skipped'))}</span>`
        : `<span class="pill st-up">${esc(t('updates.status.current'))}</span>`;
    const available = c.status === 'update'
      ? version(c.available, c.available_digest)
      : c.status === 'skipped' ? `<span class="muted small">${esc(c.note || '')}</span>` : '<span class="muted">—</span>';
    return `
      <tr class="${c.status === 'update' ? 'row-warn' : ''}">
        <td><b>${esc(c.name)}</b></td>
        <td class="muted mono small">${esc(c.image)}</td>
        <td>${version(c.current, c.current_digest)}</td>
        <td>${available}</td>
        <td>${state}</td>
      </tr>`;
  }).join('');
  return `${head}
    <h3 class="section-title">${esc(t('updates.containers'))}</h3>
    <div class="table-wrap"><table class="results-table containers-table">
      <thead><tr><th>${esc(t('updates.col.container'))}</th><th>${esc(t('updates.col.image'))}</th><th>${esc(t('updates.col.running'))}</th><th>${esc(t('updates.col.available'))}</th><th>${esc(t('updates.col.state'))}</th></tr></thead>
      <tbody>${rows}</tbody>
    </table></div>
    <p class="muted small">${esc(t('updates.howTo'))}</p>`;
}

// ---------------------------------------------------------------------------
// a measured value, in an SNMP sensor's window
// ---------------------------------------------------------------------------

function valueMarkup(sensor, values, width) {
  const unit = sensor.unit;
  const o = sensor.options || {};
  const min = Number.parseFloat(o.min);
  const max = Number.parseFloat(o.max);
  const limits = [
    Number.isFinite(min) ? t('value.below', { v: C.fmtUnit(min, unit) }) : '',
    Number.isFinite(max) ? t('value.above', { v: C.fmtUnit(max, unit) }) : '',
  ].filter(Boolean).join(' · ');
  const now = Number.isFinite(sensor.metrics?.value) ? C.fmtUnit(sensor.metrics.value, unit) : (sensor.message || '—');
  const to = new Date();
  const from = new Date(to.getTime() - (RANGE_MS[values.range] || RANGE_MS['24h']));
  const pts = values.points || [];
  const chartMin = unit === '%' ? 0 : undefined;
  const chartMax = unit === '%' ? 100 : undefined;
  const chart = C.metricChart(pts, [{ key: 'value', label: sensor.name, cls: 'm-1' }],
    { width, height: 170, from, to, min: chartMin, max: chartMax, emptyText: t('value.noHistory'), fmt: (n) => C.fmtUnit(n, unit) });
  return `
    <div class="value-hero">
      <div class="stat"><span class="stat-label">${esc(t('value.now'))}</span><span class="stat-value value-big st-text-${esc(sensor.status)}">${esc(now)}</span></div>
      ${limits ? `<p class="muted small">${esc(t('value.alarm'))}: ${esc(limits)}</p>` : ''}
    </div>
    <h3 class="section-title">${esc(t('value.history'))}</h3>
    ${chart}`;
}

// ---------------------------------------------------------------------------
// UPS overview, in a NUT sensor's detail window
// ---------------------------------------------------------------------------

// NUT's status flags, in the order they matter. Anything not listed is shown as is.
const UPS_FLAGS = ['FSD', 'OB', 'LB', 'RB', 'OVER', 'OFF', 'BYPASS', 'ALARM', 'CAL', 'TRIM', 'BOOST', 'DISCHRG', 'CHRG', 'OL'];
const UPS_FLAG_CLASS = {
  FSD: 'st-down', OB: 'st-warn', LB: 'st-down', RB: 'st-warn', OVER: 'st-down', OFF: 'st-down',
  BYPASS: 'st-warn', ALARM: 'st-warn', CAL: 'st-muted', TRIM: 'st-muted', BOOST: 'st-muted',
  DISCHRG: 'st-warn', CHRG: 'st-muted', OL: 'st-up',
};
const RANGE_MS = { '1h': 3_600_000, '24h': 86_400_000, '7d': 7 * 86_400_000, '30d': 30 * 86_400_000, '90d': 90 * 86_400_000 };

function upsNum(v) {
  const n = Number.parseFloat(v);
  return Number.isFinite(n) ? n : null;
}

/** "235.6" → "235.6 V", nothing when the UPS does not report it. */
function upsUnit(v, unit, digits) {
  const n = upsNum(v);
  if (n === null) return '';
  const shown = digits === undefined ? String(n) : n.toLocaleString(locale(), { maximumFractionDigits: digits, minimumFractionDigits: digits });
  return `${shown} ${unit}`;
}

/** A NUT date ("2026-12-08" or "12/08/26") in the interface language, or as given. */
function upsDate(v) {
  if (!v) return '';
  const d = /^\d{4}-\d{2}-\d{2}$/.test(v) ? new Date(`${v}T12:00:00`) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toLocaleDateString(locale(), { day: '2-digit', month: 'short', year: 'numeric' }) : v;
}

/** A definition list of readings, empty rows left out. The UPS and the MOS
 *  windows both draw their facts this way, so the class is named for the shape. */
function factsDl(list) {
  const rows = list.filter(([, v]) => v);
  if (!rows.length) return '';
  return `<dl class="ups-facts">${rows.map(([k, v]) => `<div><dt>${esc(k)}</dt><dd>${esc(v)}</dd></div>`).join('')}</dl>`;
}

function upsMarkup(sensor, ups, width) {
  const live = ups.live || {};
  const v = live.vars || {};
  // When the live read failed, the last stored probe still knows the numbers.
  const m = sensor.metrics || {};
  const num = (nutKey, metricKey) => upsNum(v[nutKey]) ?? (Number.isFinite(m[metricKey]) ? m[metricKey] : null);
  const charge = num('battery.charge', 'charge');
  const runtime = num('battery.runtime', 'runtime');
  const load = num('ups.load', 'load');
  const watts = num('ups.realpower', 'realpower');
  const wattsMax = upsNum(v['ups.realpower.nominal']);
  const flags = String(v['ups.status'] || '').toUpperCase().split(/\s+/).filter(Boolean)
    .sort((a, b) => (UPS_FLAGS.indexOf(a) + 1 || 99) - (UPS_FLAGS.indexOf(b) + 1 || 99));
  const pills = flags.map((f) => `<span class="pill ${UPS_FLAG_CLASS[f] || 'st-muted'}">${esc(t(`ups.flag.${f}`) === `ups.flag.${f}` ? f : t(`ups.flag.${f}`))}</span>`).join('');

  const hero = `
    <div class="ups-hero">
      <div class="stat ups-state"><span class="stat-label">${esc(t('ups.state'))}</span>
        <span class="ups-pills">${pills || `<span class="pill st-muted">${esc(m.on_battery > 0 ? t('ups.flag.OB') : t('ups.unknown'))}</span>`}</span></div>
      <div class="stat"><span class="stat-label">${esc(t('ups.charge'))}</span>
        <span class="stat-value">${charge === null ? '—' : `${Math.round(charge)}%`}</span>
        ${charge === null ? '' : C.levelBar(charge, C.levelClass('charge', charge))}</div>
      <div class="stat"><span class="stat-label">${esc(t('ups.runtime'))}</span>
        <span class="stat-value">${esc(runtime === null ? '—' : C.fmtRuntime(runtime))}</span></div>
      <div class="stat"><span class="stat-label">${esc(t('ups.load'))}</span>
        <span class="stat-value">${load === null ? '—' : `${Math.round(load)}%`}</span>
        ${load === null ? '' : C.levelBar(load, C.levelClass('load', load))}
        ${watts === null ? '' : `<span class="muted small">${esc(wattsMax ? t('ups.wattsOf', { w: Math.round(watts), max: Math.round(wattsMax) }) : `${Math.round(watts)} W`)}</span>`}</div>
    </div>`;

  const power = factsDl([
    [t('ups.input'), [upsUnit(v['input.voltage'], 'V', 1), upsUnit(v['input.frequency'], 'Hz', 1)].filter(Boolean).join(' · ')],
    [t('ups.output'), [upsUnit(v['output.voltage'], 'V', 1), upsUnit(v['output.current'], 'A', 2), upsUnit(v['output.frequency'], 'Hz', 1)].filter(Boolean).join(' · ')],
    [t('ups.power'), [upsUnit(v['ups.realpower'], 'W', 0), upsUnit(v['ups.power'], 'VA', 0),
      v['output.powerfactor'] ? `cos φ ${v['output.powerfactor']}` : ''].filter(Boolean).join(' · ')],
    [t('ups.batteryVoltage'), [upsUnit(v['battery.voltage'], 'V', 1),
      v['battery.voltage.nominal'] ? t('ups.nominal', { v: upsUnit(v['battery.voltage.nominal'], 'V', 0) }) : ''].filter(Boolean).join(' · ')],
    [t('ups.temperature'), upsUnit(v['ups.temperature'] ?? v['battery.temperature'], '°C', 1)],
    [t('ups.transfer'), v['input.transfer.low'] && v['input.transfer.high']
      ? t('ups.transferRange', { low: upsUnit(v['input.transfer.low'], 'V', 0), high: upsUnit(v['input.transfer.high'], 'V', 0) }) : ''],
    [t('ups.inputNominal'), upsUnit(v['input.voltage.nominal'], 'V', 0)],
    [t('ups.lastTransfer'), (() => {
      const r = v['input.transfer.reason'];
      const key = `ups.reason.${String(r || '').toLowerCase().replace(/[^a-z]+/g, '_')}`;
      return r && t(key) !== key ? t(key) : r;
    })()],
  ]);

  const interval = upsNum(v['ups.test.interval']);
  const testKey = `ups.test.${String(v['ups.test.result'] || '').toLowerCase().replace(/[^a-z]+/g, '_')}`;
  const testResult = v['ups.test.result'] && t(testKey) !== testKey ? t(testKey) : v['ups.test.result'];
  const testLine = [testResult, upsDate(v['ups.test.date']),
    interval ? t('ups.testEvery', { n: Math.round(interval / 86400) }) : ''].filter(Boolean).join(' · ');
  const device = factsDl([
    [t('ups.mfr'), v['device.mfr'] || v['ups.mfr']],
    [t('ups.model'), v['device.model'] || v['ups.model']],
    [t('ups.type'), v['device.type'] === 'ups' ? v['ups.type'] : (v['ups.type'] || v['device.type'])],
    [t('ups.serial'), v['device.serial'] || v['ups.serial']],
    [t('ups.firmware'), v['ups.firmware']],
    [t('ups.nominalPower'), [upsUnit(v['ups.power.nominal'], 'VA', 0), upsUnit(v['ups.realpower.nominal'], 'W', 0)].filter(Boolean).join(' · ')],
    [t('ups.selfTest'), testLine],
    [t('ups.batteryDate'), upsDate(v['battery.date'] || v['battery.mfr.date'])],
    [t('ups.batteryLow'), v['battery.charge.low'] ? `${v['battery.charge.low']}%` : ''],
    [t('ups.beeper'), v['ups.beeper.status']],
    [t(sensor.type === 'nut' ? 'ups.name' : 'ups.agentName'), sensor.type === 'nut' ? live.ups : v['ups.id']],
    [t('ups.driver'), [v['driver.name'], v['driver.version']].filter(Boolean).join(' ')],
  ]);

  const liveError = live.error
    ? `<p class="banner warn">${esc(t('ups.liveError', { error: live.error }))}</p>`
    : live.pending ? `<p class="muted small" role="status">${esc(t('ups.reading'))}</p>` : '';

  // History: the probes store the numbers, so the charts reach back as far as
  // raw results are kept.
  const to = new Date();
  const from = new Date(to.getTime() - (RANGE_MS[ups.range] || RANGE_MS['24h']));
  const pts = ups.points || [];
  const opts = { width, height: 150, from, to, emptyText: t('ups.noHistory'), shade: 'on_battery', shadeLabel: t('ups.flag.OB') };
  const pct = (n) => `${Math.round(n)}%`;
  const charts = [
    [t('ups.chartLevels'), C.metricChart(pts, [
      { key: 'charge', label: t('ups.charge'), cls: 'm-1' },
      { key: 'load', label: t('ups.load'), cls: 'm-2' },
    ], { ...opts, min: 0, max: 100, fmt: pct })],
    [t('ups.runtime'), C.metricChart(pts, [{ key: 'runtime', label: t('ups.runtime'), cls: 'm-1' }],
      { ...opts, min: 0, fmt: (s) => C.fmtRuntime(s) })],
    [t('ups.power'), C.metricChart(pts, [{ key: 'realpower', label: t('ups.power'), cls: 'm-3' }],
      { ...opts, min: 0, fmt: (w) => `${Math.round(w)} W` })],
    [t('ups.voltage'), C.metricChart(pts, [
      { key: 'input_v', label: t('ups.input'), cls: 'm-1' },
      { key: 'output_v', label: t('ups.output'), cls: 'm-4' },
    ], { ...opts, fmt: (n) => `${Math.round(n)} V` })],
  ].filter(([, markup]) => !markup.includes('chart-empty'));
  const noHistory = pts.length ? '' : `<p class="muted small">${esc(t('ups.noHistory'))}</p>`;
  const rawNote = (RANGE_MS[ups.range] || 0) > 7 * 86_400_000
    ? `<p class="muted small">${esc(t('ups.historyNote'))}</p>` : '';

  const all = Object.keys(v).sort();
  const allVars = all.length ? `
    <details class="ups-all"><summary>${esc(t('ups.allValues', { n: all.length }))}</summary>
      <div class="table-wrap"><table class="results-table"><tbody>${all.map((k) =>
        `<tr><td class="muted">${esc(k)}</td><td>${esc(v[k])}</td></tr>`).join('')}</tbody></table></div>
    </details>` : '';

  return `
    ${liveError}
    ${hero}
    <div class="ups-panels">
      ${power ? `<section class="ups-panel"><h4>${esc(t('ups.powerTitle'))}</h4>${power}</section>` : ''}
      ${device ? `<section class="ups-panel"><h4>${esc(t('ups.deviceTitle'))}</h4>${device}</section>` : ''}
    </div>
    ${charts.map(([title, markup]) => `<h3 class="section-title">${esc(title)}</h3><div class="ups-chart">${markup}</div>`).join('')}
    ${noHistory}
    ${rawNote}
    ${allVars}`;
}

// ---------------------------------------------------------------------------
// MOS storage overview, in a MOS sensor's detail window
// ---------------------------------------------------------------------------

/**
 * The storage a MOS NAS reported: a few figures for the whole box, then every
 * disk and every pool on a row of its own, then how the readings moved. Which of
 * them exist depends on the areas the sensor watches and on what the NAS maps,
 * so each is drawn only when the last probe read it.
 */
function mosMarkup(sensor, data, width) {
  const m = sensor.metrics || {};
  const num = (k) => (Number.isFinite(m[k]) ? m[k] : null);
  const { disks, pools, checked } = data.report || {};
  const stat = (label, value, sub = '') => `<div class="stat"><span class="stat-label">${esc(label)}</span>
    <span class="stat-value">${esc(value)}</span>${sub ? `<span class="muted small">${esc(sub)}</span>` : ''}</div>`;

  const asleep = (disks || []).filter((d) => d.state === 'sleeping').length;
  const mounted = (pools || []).filter((p) => p.mounted).length;
  const temp = num('temp');
  const hottest = temp === null ? '' : (disks || []).find((d) => d.temperature === temp)?.name || '';
  const hero = [
    disks ? stat(t('mos.disks'), String(disks.length), asleep ? t('mos.asleepCount', { n: asleep }) : t('mos.noneAsleep')) : '',
    pools ? stat(t('mos.pools'), `${mounted}/${pools.length}`, t('mos.poolsMounted')) : '',
    temp === null ? '' : stat(t('mos.diskTemp'), C.fmtUnit(temp, '°C'), hottest),
    num('sys_temp') === null ? '' : stat(t('mos.sysTemp'), C.fmtUnit(num('sys_temp'), '°C')),
    num('power') === null ? '' : stat(t('mos.powerNow'), `${Math.round(num('power'))} W`),
  ].join('');

  const to = new Date();
  const from = new Date(to.getTime() - (RANGE_MS[data.range] || RANGE_MS['24h']));
  const pts = data.points || [];
  const opts = { width, height: 150, from, to, emptyText: t('mos.noHistory') };
  // A line that never left zero says nothing the table has not said.
  const hadErrors = pts.some((p) => p.values?.errors > 0) || num('errors') > 0;
  const charts = [
    [t('mos.chartTemp'), C.metricChart(pts, [
      { key: 'temp', label: t('mos.diskTemp'), cls: 'm-1' },
      { key: 'sys_temp', label: t('mos.sysTemp'), cls: 'm-2' },
    ], { ...opts, fmt: (n) => C.fmtUnit(n, '°C') })],
    [t('mos.chartPower'), C.metricChart(pts, [{ key: 'power', label: t('mos.powerNow'), cls: 'm-3' }],
      { ...opts, min: 0, fmt: (w) => `${Math.round(w)} W` })],
    [t('mos.chartErrors'), hadErrors ? C.metricChart(pts, [{ key: 'errors', label: t('mos.errors'), cls: 'm-1' }],
      { ...opts, min: 0, fmt: (n) => String(Math.round(n)) }) : 'chart-empty'],
  ].filter(([, markup]) => !markup.includes('chart-empty'));

  return `
    ${hero ? `<div class="ups-hero">${hero}</div>` : ''}
    ${disks || pools ? `<p class="muted small">${esc(t('mos.checked', { ago: C.fmtAgo(checked) }))}</p>` : `<p class="muted">${esc(t('mos.notYet'))}</p>`}
    ${disks ? mosDisksMarkup(disks) : ''}
    ${pools ? mosPoolsMarkup(pools) : ''}
    ${charts.map(([title, markup]) => `<h3 class="section-title">${esc(title)}</h3><div class="ups-chart">${markup}</div>`).join('')}`;
}

/** Disk makers count in thousands, so a 12 TB disk has to read "12 TB". */
function mosSize(bytes) {
  if (!bytes) return '';
  const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.min(units.length - 1, Math.floor(Math.log10(bytes) / 3));
  return C.fmtUnit(bytes / 1000 ** i, units[i]);
}

function mosDisksMarkup(disks) {
  const title = `<h3 class="section-title">${esc(t('mos.disks'))}</h3>`;
  if (!disks.length) return `${title}<p class="muted">${esc(t('mos.noDisks'))}</p>`;
  const none = '<span class="muted">—</span>';
  const pill = (cls, text) => `<span class="pill ${cls}">${esc(text)}</span>`;
  const state = { active: ['st-up', 'mos.active'], sleeping: ['st-paused', 'mos.sleeping'] };
  const smart = { ok: ['st-up', 'mos.smartOk'], warning: ['st-warn', 'mos.smartWarned'], failed: ['st-down', 'mos.smartFailed'] };
  const rows = disks.map((d) => {
    const [stateCls, stateKey] = state[d.state] || ['st-muted', 'mos.unknown'];
    const [smartCls, smartKey] = smart[d.smart] || [];
    const sub = [d.model, (d.kind || '').toUpperCase(), mosSize(d.size)].filter((v) => v && v !== 'UNKNOWN').join(' · ');
    const row = d.smart === 'failed' ? 'row-crit' : d.smart === 'warning' ? 'row-warn' : d.state === 'sleeping' ? 'is-asleep' : '';
    return `
      <tr class="${row}">
        <td><b>${esc(d.name)}</b><span class="mos-sub">${esc(sub)}</span></td>
        <td>${pill(stateCls, t(stateKey))}</td>
        <td class="num">${Number.isFinite(d.temperature) ? esc(C.fmtUnit(d.temperature, '°C')) : none}</td>
        <td>${smartKey ? pill(smartCls, t(smartKey)) : none}</td>
        <td class="num">${Number.isFinite(d.errors) ? Math.round(d.errors) : none}</td>
        <td class="num">${Number.isFinite(d.power_on_hours) ? esc(C.fmtUnit(d.power_on_hours, 'h')) : none}</td>
      </tr>`;
  }).join('');
  return `${title}
    <div class="table-wrap"><table class="results-table mos-table" data-mos="disks">
      <thead><tr><th>${esc(t('mos.disk'))}</th><th>${esc(t('mos.state'))}</th><th class="num">${esc(t('mos.chartTemp'))}</th><th>${esc(t('mos.smart'))}</th><th class="num">${esc(t('mos.errors'))}</th><th class="num">${esc(t('mos.powerOnHours'))}</th></tr></thead>
      <tbody>${rows}</tbody>
    </table></div>
    ${disks.some((d) => d.state === 'sleeping') ? `<p class="muted small">${esc(t('mos.sleepingHint'))}</p>` : ''}`;
}

function mosPoolsMarkup(pools) {
  const title = `<h3 class="section-title">${esc(t('mos.pools'))}</h3>`;
  if (!pools.length) return `${title}<p class="muted">${esc(t('mos.noPools'))}</p>`;
  const rows = pools.map((p) => {
    const pct = p.total ? Math.round((p.used / p.total) * 100) : null;
    const sub = [p.kind, p.raid].filter(Boolean).join(' · ');
    return `
      <tr class="${p.mounted ? '' : 'row-crit'}">
        <td><b>${esc(p.name)}</b><span class="mos-sub">${esc(sub)}</span></td>
        <td><span class="pill ${p.mounted ? 'st-up' : 'st-down'}">${esc(t(p.mounted ? 'mos.mounted' : 'mos.notMounted'))}</span></td>
        <td>${pct === null ? '<span class="muted">—</span>' : `${esc(t('mos.usedOf', { used: mosSize(p.used) || '0', total: mosSize(p.total), pct }))}
          <span class="level"><i style="width:${Math.min(100, pct)}%"></i></span>`}</td>
        <td>${esc((p.data || []).join(', ')) || '<span class="muted">—</span>'}${p.parity?.length ? `<span class="mos-sub">${esc(t('mos.parity', { disks: p.parity.join(', ') }))}</span>` : ''}</td>
      </tr>`;
  }).join('');
  return `${title}
    <div class="table-wrap"><table class="results-table mos-table" data-mos="pools">
      <thead><tr><th>${esc(t('mos.pool'))}</th><th>${esc(t('mos.state'))}</th><th>${esc(t('mos.usage'))}</th><th>${esc(t('mos.disks'))}</th></tr></thead>
      <tbody>${rows}</tbody>
    </table></div>`;
}

// ---------------------------------------------------------------------------
// a speed test's measurements, in its detail window
// ---------------------------------------------------------------------------

/**
 * Download, upload and ping of the last test, the limits they are held to, what
 * the tests cost in data at this interval, and how the three moved.
 */
function speedMarkup(sensor, data, width) {
  const m = sensor.metrics || {};
  const o = sensor.options || {};
  const limit = (key) => {
    const n = Number.parseFloat(o[key]);
    return n > 0 ? n : null;
  };
  const stat = (label, v, unit) => (Number.isFinite(v)
    ? `<div class="stat"><span class="stat-label">${esc(label)}</span>
        <span class="stat-value">${esc(C.fmtUnit(v, unit))}</span></div>` : '');
  const hero = [
    stat(t('speed.download'), m.download, 'Mbit/s'),
    stat(t('speed.upload'), m.upload, 'Mbit/s'),
    stat(t('speed.ping'), m.ping, 'ms'),
    stat(t('speed.jitter'), m.jitter, 'ms'),
  ].join('');

  const limits = [
    limit('min_download') && `${t('speed.download')} ${t('value.below', { v: C.fmtUnit(limit('min_download'), 'Mbit/s') })}`,
    limit('min_upload') && `${t('speed.upload')} ${t('value.below', { v: C.fmtUnit(limit('min_upload'), 'Mbit/s') })}`,
    limit('max_ping') && `${t('speed.ping')} ${t('value.above', { v: C.fmtUnit(limit('max_ping'), 'ms') })}`,
  ].filter(Boolean).join(' · ');
  const monthGB = Number.isFinite(m.data_mb) && sensor.interval > 0
    ? (m.data_mb * 30 * 86400) / sensor.interval / 1000 : null;
  const cost = monthGB === null ? '' : t('speed.cost', { test: C.fmtUnit(m.data_mb, 'MB'), month: C.fmtUnit(monthGB, 'GB') });

  const to = new Date();
  const from = new Date(to.getTime() - (RANGE_MS[data.range] || RANGE_MS['24h']));
  const pts = data.points || [];
  const opts = { width, from, to, min: 0, emptyText: t('speed.noHistory') };
  return `
    ${hero ? `<div class="ups-hero">${hero}</div>` : ''}
    ${limits ? `<p class="muted small">${esc(t('value.alarm'))}: ${esc(limits)}</p>` : ''}
    ${cost ? `<p class="muted small">${esc(cost)}</p>` : ''}
    <h3 class="section-title">${esc(t('speed.chartSpeed'))}</h3>
    <div class="ups-chart">${C.metricChart(pts, [
      { key: 'download', label: t('speed.download'), cls: 'm-1' },
      { key: 'upload', label: t('speed.upload'), cls: 'm-3' },
    ], { ...opts, height: 170, fmt: (n) => C.fmtUnit(n) })}</div>
    <h3 class="section-title">${esc(t('speed.chartPing'))}</h3>
    <div class="ups-chart">${C.metricChart(pts, [
      { key: 'ping', label: t('speed.ping'), cls: 'm-1' },
      { key: 'jitter', label: t('speed.jitter'), cls: 'm-2' },
    ], { ...opts, height: 150, fmt: (n) => C.fmtUnit(n, 'ms') })}</div>`;
}

// ---------------------------------------------------------------------------
// Duplicati backup jobs, in a Duplicati sensor's detail window
// ---------------------------------------------------------------------------

// Worst first, so the job somebody opened the window for is on top.
const DUP_ORDER = ['failed', 'never', 'overdue', 'warning', 'ok', 'manual'];
const DUP_PILL = { failed: 'st-down', never: 'st-down', overdue: 'st-down', warning: 'st-warn', ok: 'st-up', manual: 'st-muted' };
const DUP_RUN_CLASS = { Success: 'u-ok', Warning: 'u-warn', Error: 'u-crit', Fatal: 'u-crit' };

/** "1D" → "daily", "12h" → "every 12 hours"; Duplicati's own text otherwise. */
function dupRepeat(raw) {
  const m = /^(\d+)([smhDWMY])$/.exec(String(raw || '').trim());
  if (!m) return raw || t('dup.manual');
  const n = Number(m[1]);
  return n === 1 ? t(`dup.repeat1.${m[2]}`) : t(`dup.repeatN.${m[2]}`, { n });
}

const dupNum = (n) => Number(n || 0).toLocaleString(locale());

function dupRunTitle(r) {
  const parts = [C.fmtDateTime(r.finished), t(`dup.result.${r.result}`), C.fmtDuration(r.duration_sec * 1000)];
  if (r.uploaded_size) parts.push(`↑ ${C.fmtBytes(r.uploaded_size)}`);
  if (r.warnings) parts.push(t('dup.warnings', { n: r.warnings }));
  if (r.errors) parts.push(t('dup.errors', { n: r.errors }));
  return parts.join(' · ');
}

/** A run's errors and warnings, each with its level in front. */
function dupMessages(list) {
  return `<ul class="dup-msgs">${list.map((m) => `
    <li><span class="lvl lvl-${esc(m.level)}">${esc(t(m.level === 'error' ? 'dup.result.Error' : 'dup.result.Warning'))}</span>
      <span>${esc(m.text)}</span></li>`).join('')}</ul>`;
}

function duplicatiMarkup(data, width) {
  const jobs = [...(data.jobs || [])].sort((a, b) => DUP_ORDER.indexOf(a.state) - DUP_ORDER.indexOf(b.state));
  if (!jobs.length) {
    return `<h3 class="section-title">${esc(t('dup.jobs'))}</h3><p class="muted">${esc(t('dup.none'))}</p>`;
  }
  const inner = Math.max(240, width - 70);
  const half = inner >= 560 ? Math.floor((inner - 20) / 2) : inner;
  const cards = jobs.map((j) => {
    const runs = (data.runs?.[j.job_id] || []).slice().reverse(); // oldest first
    const fact = (label, value, sub = '', title = '') => `
      <div class="dup-fact"${title ? ` title="${esc(title)}"` : ''}><span class="stat-label">${esc(label)}</span>
        <span class="dup-fact-value">${esc(value)}</span>${sub ? `<span class="muted small">${esc(sub)}</span>` : ''}</div>`;
    const limit = j.max_age_hours ? t('dup.limit', { h: dupNum(j.max_age_hours) }) : '';
    const facts = [
      fact(t('dup.last'), j.last_finished ? C.fmtAgo(j.last_finished) : '—', j.last_finished ? C.fmtDateTime(j.last_finished) : ''),
      fact(t('dup.duration'), j.duration_sec ? C.fmtDuration(j.duration_sec * 1000) : '—'),
      fact(t('dup.files'), j.source_files ? dupNum(j.source_files) : '—'),
      fact(t('dup.source'), j.source_size ? C.fmtBytes(j.source_size) : '—'),
      fact(t('dup.stored'), j.stored_size ? C.fmtBytes(j.stored_size) : '—'),
      fact(t('dup.versions'), j.versions ? dupNum(j.versions) : '—'),
    ].join('');
    const schedule = [dupRepeat(j.schedule), j.next_run ? t('dup.next', { time: C.fmtDateTime(j.next_run) }) : '', limit]
      .filter(Boolean).join(' · ');
    const problem = j.problem
      ? `<div class="banner ${j.state === 'warning' ? 'warn' : 'crit'}">${esc(j.problem)}</div>`
      : '';
    const latest = runs[runs.length - 1];
    const messages = latest?.messages?.length ? `
      <div class="dup-last"><span class="stat-label">${esc(t('dup.lastRunMessages', { time: C.fmtDateTime(latest.finished) }))}</span>
        ${dupMessages(latest.messages)}</div>` : '';
    const charts = runs.length ? `
      <div class="dup-charts">
        <figure><figcaption class="stat-label">${esc(t('dup.runs'))}</figcaption>
          ${C.runBars(runs.map((r) => ({ v: 1, cls: DUP_RUN_CLASS[r.result] || 'u-ok', title: dupRunTitle(r) })), { width: inner, height: 28, fmt: () => '' })}</figure>
        <figure><figcaption class="stat-label">${esc(t('dup.storedChart'))}</figcaption>
          ${C.runBars(runs.map((r) => ({ v: r.stored_size, cls: 'dup-size', title: `${C.fmtDateTime(r.finished)} · ${C.fmtBytes(r.stored_size)} · ${t('dup.versions')} ${dupNum(r.versions)}` })), { width: half, height: 70, fmt: C.fmtBytes, fit: true })}</figure>
        <figure><figcaption class="stat-label">${esc(t('dup.duration'))}</figcaption>
          ${C.runBars(runs.map((r) => ({ v: r.duration_sec, cls: 'dup-time', title: `${C.fmtDateTime(r.finished)} · ${C.fmtDuration(r.duration_sec * 1000)}` })), { width: half, height: 70, fmt: (s) => C.fmtDuration(s * 1000) })}</figure>
      </div>` : `<p class="muted small">${esc(t('dup.noRuns'))}</p>`;
    const table = runs.length ? `
      <details class="dup-runs"><summary>${esc(t('dup.allRuns', { n: runs.length }))}</summary>
        <div class="table-wrap"><table class="results-table">
          <thead><tr><th>${esc(t('dup.col.finished'))}</th><th>${esc(t('dup.col.result'))}</th><th class="num">${esc(t('dup.duration'))}</th>
            <th class="num">${esc(t('dup.col.examined'))}</th><th class="num">${esc(t('dup.col.changes'))}</th>
            <th class="num">${esc(t('dup.col.uploaded'))}</th><th class="num">${esc(t('dup.stored'))}</th></tr></thead>
          <tbody>${runs.slice().reverse().map((r) => `
            <tr class="${r.result === 'Error' || r.result === 'Fatal' ? 'row-crit' : ''}">
              <td class="muted">${esc(C.fmtDateTime(r.finished))}</td>
              <td>${esc(t(`dup.result.${r.result}`))}${r.warnings ? ` <span class="muted small">(${esc(t('dup.warnings', { n: r.warnings }))})</span>` : ''}</td>
              <td class="num">${esc(C.fmtDuration(r.duration_sec * 1000))}</td>
              <td class="num">${esc(dupNum(r.examined_files))}</td>
              <td class="num">+${esc(dupNum(r.added_files))} ~${esc(dupNum(r.modified_files))} −${esc(dupNum(r.deleted_files))}</td>
              <td class="num">${esc(C.fmtBytes(r.uploaded_size))}</td>
              <td class="num">${esc(C.fmtBytes(r.stored_size))}</td>
            </tr>${r.messages?.length ? `<tr class="dup-msg-row"><td colspan="7">${dupMessages(r.messages)}</td></tr>` : ''}`).join('')}</tbody>
        </table></div>
      </details>` : '';
    return `
      <section class="dup-job">
        <header class="dup-head"><div><h4>${esc(j.name)}</h4><p class="muted small">${esc(schedule)}</p></div>
          <span class="pill ${DUP_PILL[j.state] || 'st-muted'}"><i class="dot"></i>${esc(t(`dup.state.${j.state}`))}</span></header>
        ${problem}
        <div class="dup-facts">${facts}</div>
        ${messages}
        ${charts}
        ${table}
      </section>`;
  }).join('');
  return `<h3 class="section-title">${esc(t('dup.jobs'))}</h3><div class="dup-jobs">${cards}</div>`;
}

// ---------------------------------------------------------------------------
// incidents
// ---------------------------------------------------------------------------

// The windows the incident filter offers. "All time" is first-class here rather
// than a last resort: a list of outages is read to answer "has this happened
// before", and that question does not have a window. The sensor detail window
// starts at one hour because a curve is read per probe; this is not that.
const INCIDENT_RANGES = ['24h', '7d', '30d', '90d', 'all'];

/**
 * buildIncidentFilter fills the chip row and wires the whole filter line.
 *
 * The listeners are delegated on the containers, as everywhere else in this file,
 * so the controls can be marked up as often as the state wants without anyone
 * having to think about rewiring them — and wiring them is a separate step from
 * filling them for one further reason.
 *
 * The chips carry a translated word each, and this used to be guarded so that the
 * whole function ran once per page. That guard was invisible until the interface
 * was translated: the row was built in English on the first draw and the guard
 * then refused to build it again, so switching the language left five English
 * chips sitting under a German heading, on a page where every other word had
 * changed. The catalogue had the German for all five the whole time. Rebuilding
 * the markup costs five buttons and leaves the listeners where they are.
 */
function buildIncidentFilter() {
  const chips = $('#incident-range');
  if (!chips) return;

  if (!chips.dataset.wired) {
    chips.dataset.wired = '1';
    chips.addEventListener('click', (event) => {
      const chip = event.target.closest('[data-range]');
      if (chip) void setIncidentFilter({ range: chip.dataset.range });
    });

    $('#incident-status').addEventListener('click', (event) => {
      const button = event.target.closest('[data-state]');
      if (button) void setIncidentFilter({ status: button.dataset.state });
    });

    $('#incident-sensor').addEventListener('change', (event) => {
      void setIncidentFilter({ sensor: Number(event.target.value) || 0 });
    });

    // Typing is debounced. Without it the filter runs a query per keystroke, and a
    // half-typed word is not a filter anybody meant.
    let timer = 0;
    $('#incident-query').addEventListener('input', (event) => {
      const value = event.target.value.trim();
      clearTimeout(timer);
      timer = setTimeout(() => void setIncidentFilter({ query: value }), 250);
    });

    $('#incident-reset').addEventListener('click', () => void resetIncidentFilter());
  }

  chips.innerHTML = INCIDENT_RANGES.map((r) => `
    <button class="chip" type="button" data-range="${r}">${esc(t(`range.${r}`))}</button>`).join('');

  syncIncidentFilter();
}

/**
 * syncIncidentSensorOptions fills the sensor select from the sensors currently
 * known — and only when that list actually changed.
 *
 * Rebuilding the options on every redraw would close the dropdown under somebody
 * who is using it: the list redraws on every keystroke in the text field beside
 * it, and on every event that arrives from the stream.
 */
function syncIncidentSensorOptions() {
  const select = $('#incident-sensor');
  if (!select) return;
  const signature = state.sensors.map((s) => `${s.id}:${s.name}`).join('\u0000');
  if (select.dataset.options === signature) return;
  select.dataset.options = signature;
  select.innerHTML = `<option value="">${esc(t('filter.anySensor'))}</option>` +
    state.sensors.map((s) => `<option value="${s.id}">${esc(s.name)}</option>`).join('');
  select.value = String(state.incidentFilter.sensor || '');
}

/** Whether the filter is hiding anything at all. */
function incidentFilterActive() {
  const f = state.incidentFilter;
  return Boolean(f.status || f.sensor || f.query || (f.range && f.range !== 'all'));
}

/** Mark every control in the filter line with the state the filter is in. */
function syncIncidentFilter() {
  const f = state.incidentFilter;
  for (const button of $$('#incident-status [data-state]')) {
    button.setAttribute('aria-pressed', button.dataset.state === f.status ? 'true' : 'false');
  }
  for (const chip of $$('#incident-range [data-range]')) {
    chip.classList.toggle('active', chip.dataset.range === f.range);
  }
  const select = $('#incident-sensor');
  if (select) select.value = String(f.sensor || '');
  // Only write into the text field when it differs, or the debounce above would
  // move the caret to the end of the word being typed on every redraw.
  const input = $('#incident-query');
  if (input && input.value !== f.query) input.value = f.query;
  const reset = $('#incident-reset');
  if (reset) reset.hidden = !incidentFilterActive();
}

/**
 * setIncidentFilter changes one part of the filter and reloads the list.
 *
 * One function for all four controls rather than one listener each doing its own
 * fetching: the query is built in loadIncidents, and a fifth control added later
 * cannot forget to redraw the others.
 */
async function setIncidentFilter(patch) {
  Object.assign(state.incidentFilter, patch);
  syncIncidentFilter();
  try {
    await loadIncidents();
    renderIncidents();
  } catch (err) {
    toast(err.message, 'error');
  }
}

/** resetIncidentFilter lifts everything, back to the unfiltered list. */
async function resetIncidentFilter() {
  await setIncidentFilter({ status: '', sensor: 0, range: 'all', query: '' });
}

function renderIncidents() {
  const rows = state.incidents || [];
  syncIncidentSensorOptions();
  // An empty list under a filter and an empty list are not the same news, and
  // saying the first one in the words of the second sends somebody looking for a
  // fault in their installation that is really a setting on this page.
  const filtered = incidentFilterActive();
  $('#incidents-empty').hidden = rows.length !== 0;
  $('#incidents-empty-body').hidden = filtered;
  $('#incidents-empty-filtered').hidden = !filtered;

  $('#incident-list').innerHTML = !rows.length ? '' : `<table class="incidents-table">
    <thead><tr>
      <th>${esc(t('field.sensor'))}</th>
      <th>${esc(t('field.started'))}</th>
      <th>${esc(t('field.resolved'))}</th>
      <th class="num">${esc(t('field.duration'))}</th>
      <th>${esc(t('field.message'))}</th>
      <th></th>
    </tr></thead>
    <tbody>${rows.map((inc) => {
      const started = new Date(inc.started_at).getTime();
      const end = inc.resolved_at ? new Date(inc.resolved_at).getTime() : Date.now();
      const ongoing = !inc.resolved_at;
      const ack = ongoing
        ? (inc.acked_at
          ? `<span class="pill st-acked">🔕 ${esc(t('ack.short'))}</span>
             <button class="btn btn-ghost btn-small" data-action="unack" data-incident="${inc.id}">${esc(t('ack.undo'))}</button>`
          : `<button class="btn btn-ghost btn-small" data-action="ack" data-incident="${inc.id}">${esc(t('ack.action'))}</button>`)
        : '';
      return `<tr class="${ongoing ? 'row-crit' : ''}" data-id="${inc.sensor_id}">
        <td><b>${esc(inc.sensor_name || inc.sensor_id)}</b><br><span class="muted">${esc(inc.sensor_target || '')}</span></td>
        <td class="muted">${esc(C.fmtDateTime(inc.started_at))}</td>
        <td>${ongoing ? `<span class="pill st-down"><i class="dot"></i>${esc(t('incidents.ongoing'))}</span>` : `<span class="muted">${esc(C.fmtDateTime(inc.resolved_at))}</span>`}</td>
        <td class="num">${esc(C.fmtDuration(end - started))}</td>
        <td class="muted">${esc(inc.cause || '')}${inc.ack_note ? `<br><span class="ack-note">🔕 ${esc(inc.ack_note)}</span>` : ''}</td>
        <td class="incident-actions">${ack}</td>
      </tr>`;
    }).join('')}</tbody></table>`;

  $('#incident-list').onclick = (event) => {
    const button = event.target.closest('[data-action]');
    if (button) {
      // The buttons live inside a row that opens the detail on click; without
      // this the acknowledgement would also open a dialog behind the request.
      event.stopPropagation();
      const id = Number(button.dataset.incident);
      if (button.dataset.action === 'ack') openAckDialog(id);
      else unack(id);
      return;
    }
    const row = event.target.closest('tr[data-id]');
    if (row) openDetail(Number(row.dataset.id));
  };
}

// ---------------------------------------------------------------------------
// certificates
// ---------------------------------------------------------------------------
//
// The inventory is fed by the probes, not by a handshake of its own: the sensor
// that watches a service already meets its certificate, and this page is that
// meeting remembered. It follows that a certificate shows up only after a probe
// that completed a handshake, and that the table is exactly the set of
// certificates the installation is actually using.
//
// Thirty days is the page's own idea of "soon". A sensor uses its cert_warn_days
// to decide when to fail, and that is the number that pages somebody; the page is
// for the person who would rather renew before the alarm goes off.

const CERT_SOON_DAYS = 30;

function certBucket(cert) {
  if (cert.days_left < 0) return 'expired';
  if (cert.days_left <= CERT_SOON_DAYS) return 'soon';
  return 'valid';
}

async function loadCertificates() {
  const data = await api('/api/certificates');
  state.certificates = data.certificates || [];
}

/** certDate is a certificate's date without a clock time: expiry is a day. */
function certDate(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleDateString(locale(), { day: '2-digit', month: 'short', year: 'numeric' });
}

/** certCommonName pulls the CN out of an x509 name, or gives the whole of it. */
function certCommonName(name) {
  const text = String(name || '');
  const cn = /(?:^|,)CN=([^,]+)/.exec(text);
  return cn ? cn[1] : text;
}

/** certIssuerName prefers the organisation, which is the recognisable part. */
function certIssuerName(name) {
  const text = String(name || '');
  const org = /(?:^|,)O=([^,]+)/.exec(text);
  return org ? org[1] : certCommonName(text);
}

function certDays(cert) {
  if (cert.days_left < 0) {
    return `<span class="cert-days is-expired">${esc(t('certs.expired'))}</span>`;
  }
  if (cert.days_left === 0) {
    return `<span class="cert-days is-soon">${esc(t('certs.today'))}</span>`;
  }
  const label = cert.days_left === 1 ? t('certs.day') : t('certs.days', { n: cert.days_left });
  const cls = certBucket(cert) === 'soon' ? ' is-soon' : '';
  return `<span class="cert-days${cls}">${esc(label)}</span>`;
}

function renderCertificates() {
  const all = state.certificates || [];
  const counts = { expired: 0, soon: 0, valid: 0 };
  for (const cert of all) counts[certBucket(cert)] += 1;

  for (const button of $$('#cert-filters [data-cert-filter]')) {
    button.setAttribute('aria-pressed', button.dataset.certFilter === state.certFilter ? 'true' : 'false');
  }
  $('#certs-summary').textContent = t('certs.summary', counts);

  const rows = state.certFilter === 'all'
    ? all
    : all.filter((cert) => certBucket(cert) === state.certFilter);

  // An empty installation and an empty filter are different news, and saying
  // the first in the words of the second sends somebody looking for a fault
  // that is a setting on this page.
  $('#certs-empty').hidden = all.length !== 0;
  $('#certs-empty-filtered').hidden = !(all.length !== 0 && rows.length === 0);

  $('#cert-list').innerHTML = rows.length ? `<table class="incidents-table certs-table">
    <thead><tr>
      <th>${esc(t('field.sensor'))}</th>
      <th>${esc(t('field.certificate'))}</th>
      <th>${esc(t('field.issuer'))}</th>
      <th>${esc(t('field.expires'))}</th>
      <th class="num">${esc(t('field.daysLeft'))}</th>
    </tr></thead>
    <tbody>${rows.map((cert) => {
      const names = (cert.dns_names || []).join(', ');
      const subject = certCommonName(cert.subject);
      const issuer = certIssuerName(cert.issuer);
      return `<tr data-id="${cert.sensor_id}" class="cert-row is-${certBucket(cert)}">
        <td>${iconUI.iconMarkup(cert.sensor_icon, { size: 16, cls: 'icon-lead' })}<b>${esc(cert.sensor_name || cert.sensor_id)}</b>
          <br><span class="muted cell-mono">${esc(cert.target || '')}</span></td>
        <td><b>${esc(subject || '—')}</b>${names ? `<br><span class="muted cell-mono" title="${esc(names)}">${esc(names)}</span>` : ''}</td>
        <td class="muted" title="${esc(cert.issuer || '')}">${esc(issuer || '—')}</td>
        <td>${esc(certDate(cert.not_after))}<br><span class="muted">${esc(cert.tls_version || '')}</span></td>
        <td class="num" title="${esc(t('detail.lastProbe') + ': ' + C.fmtDateTime(cert.observed_at))}">${certDays(cert)}</td>
      </tr>`;
    }).join('')}</tbody></table>` : '';

  $('#cert-list').onclick = (event) => {
    const row = event.target.closest('tr[data-id]');
    if (row) openDetail(Number(row.dataset.id));
  };

  $('#cert-filters').onclick = (event) => {
    const button = event.target.closest('[data-cert-filter]');
    if (!button) return;
    state.certFilter = button.dataset.certFilter;
    renderCertificates();
  };

  $('#certs-refresh').onclick = async () => {
    try {
      await loadCertificates();
      renderCertificates();
    } catch (err) {
      toast(err.message, 'error');
    }
  };
}

// ---------------------------------------------------------------------------
// acknowledging an outage
// ---------------------------------------------------------------------------
//
// Acknowledging is not pausing. A paused sensor is not watched at all; an
// acknowledged outage is watched exactly as before, and only the reminder stops.
// The record lives on the incident, so it says which outage was meant and does
// not quietly cover the next one.

function openAckDialog(incidentId) {
  if (!incidentId) return;
  modal.open({
    title: t('ack.title'),
    mode: 'ack',
    id: incidentId,
    saveLabel: t('ack.action'),
    body: `
      <p class="muted">${esc(t('ack.explain'))}</p>
      <label class="field"><span>${withHelp(t('ack.note'), 'help.ack.note')}</span>
        <input name="ack_note" type="text" autocomplete="off"
               placeholder="${esc(t('ack.notePlaceholder'))}"></label>`,
  });
}

async function submitAck(form) {
  const note = form.elements.ack_note.value.trim();
  await api(`/api/incidents/${form.dataset.id}/ack`, { method: 'POST', body: { note } });
  toast(t('ack.done'));
  await afterOutageChange();
}

async function unack(incidentId) {
  if (!incidentId) return;
  try {
    await api(`/api/incidents/${incidentId}/ack`, { method: 'DELETE' });
    toast(t('ack.undone'));
    await afterOutageChange();
  } catch (err) {
    toast(err.message, 'error');
  }
}

/** Refresh whatever view is on screen after an acknowledgement changes. */
async function afterOutageChange() {
  await refresh({ background: true });
  if (state.route === 'incidents') {
    await loadIncidents();
    renderIncidents();
  }
}

// ---------------------------------------------------------------------------
// sensors: create, edit, delete
// ---------------------------------------------------------------------------

const SENSOR_TYPES = [
  {
    value: 'http',
    group: 'web',
    icon: 'builtin:globe',
    labelKey: 'type.http',
    targetLabelKey: 'type.http.target',
    placeholder: 'https://example.org/health',
    fields: [
      { key: 'expected_status', type: 'text', placeholder: '200-299' },
      { key: 'method', type: 'select', options: ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE'] },
      { key: 'follow_redirects', type: 'bool' },
      { key: 'body_contains', type: 'text' },
      { key: 'body_not_contains', type: 'text' },
      { key: 'body_regex', type: 'text' },
      // JSON values turn an API into a numeric sensor: a path into the body,
      // optional selection from a list, and an assertion.
      { key: 'json_path', type: 'text' },
      { key: 'json_present', type: 'bool' },
      { key: 'json_match_key', type: 'text' },
      { key: 'json_match_value', type: 'text' },
      { key: 'json_expect', type: 'text' },
      { key: 'json_min', type: 'number' },
      { key: 'json_max', type: 'number' },
      { key: 'expected_headers', type: 'map' },
      { key: 'headers', type: 'map' },
      { key: 'cert_warn_days', type: 'number', placeholder: '14' },
      { key: 'bearer_token', type: 'password' },
      { key: 'basic_auth_user', type: 'text' },
      { key: 'basic_auth_pass', type: 'password', generate: true },
      { key: 'api_key', type: 'password' },
      { key: 'api_key_header', type: 'text', placeholder: 'X-Api-Key' },
      { key: 'api_key_prefix', type: 'text' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'redirect',
    group: 'web',
    icon: 'builtin:cloud',
    labelKey: 'type.redirect',
    targetLabelKey: 'type.redirect.target',
    placeholder: 'https://example.org',
    fields: [
      { key: 'max_hops', type: 'number', placeholder: '10' },
      { key: 'expected_final', type: 'text', placeholder: 'https://example.org/' },
      { key: 'expected_status', type: 'text', placeholder: '200-299' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'tcp',
    group: 'network',
    icon: 'builtin:plug',
    labelKey: 'type.tcp',
    targetLabelKey: 'type.tcp.target',
    placeholder: 'db.internal:5432',
    fields: [
      { key: 'tls', type: 'bool' },
      { key: 'server_name', type: 'text', placeholder: 'db.internal' },
      { key: 'cert_warn_days', type: 'number', placeholder: '14' },
      { key: 'send', type: 'text' },
      { key: 'expect', type: 'text' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'ssh',
    group: 'services',
    icon: 'builtin:laptop',
    labelKey: 'type.ssh',
    targetLabelKey: 'type.ssh.target',
    placeholder: 'nas.local:22',
    fields: [
      { key: 'expect', type: 'text', placeholder: 'OpenSSH' },
    ],
  },
  {
    value: 'smtp',
    group: 'services',
    icon: 'builtin:mail',
    labelKey: 'type.smtp',
    targetLabelKey: 'type.smtp.target',
    placeholder: 'mail.local:25',
    fields: [
      { key: 'tls', type: 'bool' },
      { key: 'server_name', type: 'text', placeholder: 'mail.local' },
      { key: 'expect', type: 'text', placeholder: 'Postfix' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'imap',
    group: 'services',
    icon: 'builtin:mail',
    labelKey: 'type.imap',
    targetLabelKey: 'type.imap.target',
    placeholder: 'mail.local:993',
    fields: [
      { key: 'tls', type: 'bool' },
      { key: 'server_name', type: 'text', placeholder: 'mail.local' },
      { key: 'expect', type: 'text', placeholder: 'Dovecot' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'udp',
    group: 'network',
    icon: 'builtin:plug',
    labelKey: 'type.udp',
    targetLabelKey: 'type.udp.target',
    placeholder: '1.1.1.1:53',
    fields: [
      { key: 'payload', type: 'text' },
      { key: 'expect', type: 'text' },
    ],
  },
  {
    value: 'tls',
    group: 'services',
    icon: 'builtin:certificate',
    labelKey: 'type.tls',
    targetLabelKey: 'type.tls.target',
    placeholder: 'example.org:443',
    fields: [
      { key: 'server_name', type: 'text', placeholder: 'example.org' },
      { key: 'cert_warn_days', type: 'number', placeholder: '14' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    value: 'docker',
    group: 'infra',
    icon: 'builtin:container',
    labelKey: 'type.docker',
    targetLabelKey: 'type.docker.target',
    placeholder: 'nginx',
    fields: [
      { key: 'socket', type: 'text', placeholder: '/var/run/docker.sock' },
      { key: 'expect_running', type: 'bool' },
      // A list rather than a text box: the way to switch the check off has to be
      // visible in the form, not something to work out by emptying a field.
      { key: 'expect_health', type: 'select', options: ['healthy', 'starting', 'unhealthy'], emptyLabel: 'opt.expect_healthOff' },
      { key: 'max_restarts', type: 'number', placeholder: '0' },
    ],
  },
  {
    value: 'snmp',
    group: 'infra',
    icon: 'builtin:switch',
    labelKey: 'type.snmp',
    targetLabelKey: 'type.snmp.target',
    placeholder: '192.168.1.2',
    fields: [
      { key: 'oid', type: 'text', placeholder: '1.3.6.1.2.1.1.3.0' },
      { key: 'expect', type: 'text' },
      { key: 'min', type: 'number' },
      { key: 'max', type: 'number' },
      { key: 'version', type: 'select', options: ['2c', '1', '3'], emptyLabel: 'opt.versionDefault' },
      // The v1/v2c community and the v3 user are alternatives; the form shows the
      // one belonging to the chosen version. An empty version chip means 2c, an
      // empty security level means authPriv — the same defaults the prober uses.
      { key: 'community', type: 'password', generate: true,
        showWhen: [{ key: 'version', in: ['2c', '1'], default: '2c' }] },
      { key: 'username', type: 'text', showWhen: [{ key: 'version', in: ['3'] }] },
      { key: 'security_level', type: 'select', options: ['noAuthNoPriv', 'authNoPriv', 'authPriv'],
        emptyLabel: 'opt.securityLevelDefault', showWhen: [{ key: 'version', in: ['3'] }] },
      { key: 'auth_protocol', type: 'select', options: ['SHA-256', 'SHA', 'SHA-224', 'SHA-384', 'SHA-512', 'MD5'],
        showWhen: [{ key: 'version', in: ['3'] },
          { key: 'security_level', in: ['authNoPriv', 'authPriv'], default: 'authPriv' }] },
      { key: 'auth_pass', type: 'password', generate: true,
        showWhen: [{ key: 'version', in: ['3'] },
          { key: 'security_level', in: ['authNoPriv', 'authPriv'], default: 'authPriv' }] },
      { key: 'priv_protocol', type: 'select', options: ['AES', 'AES-256', 'AES-192', 'DES'],
        showWhen: [{ key: 'version', in: ['3'] },
          { key: 'security_level', in: ['authPriv'], default: 'authPriv' }] },
      { key: 'priv_pass', type: 'password', generate: true,
        showWhen: [{ key: 'version', in: ['3'] },
          { key: 'security_level', in: ['authPriv'], default: 'authPriv' }] },
      { key: 'context_name', type: 'text', showWhen: [{ key: 'version', in: ['3'] }] },
    ],
  },
  {
    value: 'ping',
    group: 'network',
    icon: 'builtin:wifi',
    labelKey: 'type.ping',
    targetLabelKey: 'type.ping.target',
    placeholder: '192.168.1.1',
    fields: [{ key: 'count', type: 'number', placeholder: '3' }],
  },
  {
    value: 'hop',
    group: 'network',
    icon: 'builtin:router',
    labelKey: 'type.hop',
    targetLabelKey: 'type.hop.target',
    placeholder: '1.1.1.1',
    fields: [{ key: 'ttl', type: 'number', placeholder: '1' }],
  },
  {
    // Measures download, upload and ping against a speed test server.
    value: 'speedtest',
    group: 'network',
    icon: 'builtin:globe',
    labelKey: 'type.speedtest',
    targetLabelKey: 'type.speedtest.target',
    placeholder: 'cloudflare',
    // Every test moves real data: four a day at 35 MB are about 4 GB a month.
    interval: 21600,
    timeout: 60,
    fields: [
      { key: 'min_download', type: 'number', placeholder: '0' },
      { key: 'min_upload', type: 'number', placeholder: '0' },
      { key: 'max_ping', type: 'number', placeholder: '0' },
      { key: 'download_mb', type: 'number', placeholder: '25' },
      { key: 'upload_mb', type: 'number', placeholder: '10' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    // Asks a Duplicati server when each backup job last finished.
    value: 'duplicati',
    group: 'infra',
    icon: 'builtin:server',
    labelKey: 'type.duplicati',
    targetLabelKey: 'type.duplicati.target',
    placeholder: 'http://nas:8200',
    fields: [
      { key: 'password', type: 'password' },
      { key: 'preauth_token', type: 'password' },
      { key: 'job', type: 'text', placeholder: 'Photos' },
      { key: 'max_age', type: 'number', placeholder: 'auto' },
      { key: 'server_errors', type: 'bool' },
      { key: 'insecure_skip_verify', type: 'bool' },
    ],
  },
  {
    // Reports containers whose image has a newer build under the same tag.
    value: 'docker_updates',
    group: 'infra',
    icon: 'builtin:container',
    labelKey: 'type.docker_updates',
    targetLabelKey: 'type.docker_updates.target',
    placeholder: '*',
    // Registries limit how often they may be asked; every six hours is plenty
    // for news that waits until the next maintenance evening anyway.
    interval: 21600,
    timeout: 120,
    fields: [
      { key: 'ignore', type: 'text', placeholder: 'probeglass, db' },
      { key: 'alert', type: 'bool' },
      { key: 'socket', type: 'text', placeholder: '/var/run/docker.sock' },
    ],
  },
  {
    // Asks a Network UPS Tools server (upsd) how a UPS is doing.
    value: 'nut',
    group: 'infra',
    icon: 'builtin:battery',
    labelKey: 'type.nut',
    targetLabelKey: 'type.nut.target',
    placeholder: 'ups@nas:3493',
    fields: [
      { key: 'ups', type: 'text', placeholder: 'ups' },
      { key: 'min_charge', type: 'number', placeholder: '0' },
      { key: 'min_runtime', type: 'number', placeholder: '0' },
      { key: 'ignore_on_battery', type: 'bool' },
      { key: 'nut_user', type: 'text' },
      { key: 'nut_password', type: 'password' },
    ],
  },
  {
    // Asks a MOS NAS how its storage is doing: disk temperatures, SMART
    // health, pool status and — when the administrator mapped them in MOS —
    // the system's temperature sensors and its power readings.
    value: 'mos',
    group: 'infra',
    icon: 'brand:mos',
    labelKey: 'type.mos',
    targetLabelKey: 'type.mos.target',
    placeholder: 'nas.local',
    // Temperatures drift slowly and SMART health changes over weeks; five
    // minutes is plenty, and a NAS that cannot answer an API call within half
    // a minute has other problems to show.
    interval: 300,
    timeout: 30,
    fields: [
      { key: 'token', type: 'password', required: true },
      { key: 'disks', type: 'bool', default: true },
      { key: 'smart', type: 'bool', default: true },
      { key: 'temperature', type: 'bool', default: false },
      { key: 'power', type: 'bool', default: false },
      { key: 'pools', type: 'bool', default: false },
    ],
  },
  {
    // Not a probe: the sensor judges what the device sent to the syslog receiver.
    value: 'syslog',
    group: 'infra',
    icon: 'builtin:server',
    labelKey: 'type.syslog',
    targetLabelKey: 'type.syslog.target',
    placeholder: '192.168.1.1',
    fields: [
      { key: 'severity', type: 'select', options: ['emerg', 'alert', 'crit', 'err', 'warning', 'notice', 'none'] },
      { key: 'match', type: 'text', placeholder: 'link down|failed' },
      { key: 'recover', type: 'text', placeholder: 'link up' },
      { key: 'hold', type: 'number', placeholder: '15' },
      { key: 'silence', type: 'number', placeholder: '0' },
    ],
  },
  {
    value: 'dns',
    group: 'network',
    icon: 'builtin:server',
    labelKey: 'type.dns',
    targetLabelKey: 'type.dns.target',
    placeholder: 'example.org',
    fields: [
      { key: 'record_type', type: 'select', options: ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'NS', 'SRV', 'PTR'] },
      { key: 'resolver', type: 'text', placeholder: '1.1.1.1:53' },
      { key: 'expected', type: 'list' },
      { key: 'expect_all', type: 'bool' },
    ],
  },
];

function typeDef(type) {
  return SENSOR_TYPES.find((c) => c.value === type) || SENSOR_TYPES[0];
}

// The order the chooser draws the groups in. The words are spelled out in
// typeGroupLabel rather than assembled from the group id: the catalogue test can
// see a literal translation call and cannot see a template, and a missing key
// would otherwise ship as "type.group.network" on a heading.
const SENSOR_TYPE_GROUPS = ['web', 'network', 'services', 'infra'];

function typeGroupLabel(group) {
  switch (group) {
    case 'network':
      return t('type.group.network');
    case 'services':
      return t('type.group.services');
    case 'infra':
      return t('type.group.infra');
    default:
      return t('type.group.web');
  }
}

/** sensorTypePanelMarkup is the chooser, rendered once into every sensor dialog. */
function sensorTypePanelMarkup(def) {
  const groups = SENSOR_TYPE_GROUPS.map((group) => {
    const tiles = SENSOR_TYPES.filter((c) => c.group === group).map((c) => `
      <button type="button" class="type-tile${c.value === def.value ? ' is-current' : ''}"
              data-sensor-type="${esc(c.value)}" title="${esc(t(c.labelKey))}">
        <span class="type-tile-icon">${iconUI.iconMarkup(c.icon, { size: 18 })}</span>
        <span class="type-tile-text">
          <span class="type-tile-label">${esc(t(c.labelKey))}</span>
          <small class="type-tile-target">${esc(t(c.targetLabelKey))}</small>
        </span>
      </button>`).join('');
    return `<section class="type-group" data-type-group="${esc(group)}">
      <p class="type-group-title">${esc(typeGroupLabel(group))}</p>
      <div class="type-grid">${tiles}</div>
    </section>`;
  }).join('');
  return `
    <div class="type-search">
      <label class="type-search-label" for="sensor-type-search">${esc(t('sensor.typeSearch'))}</label>
      <input type="search" id="sensor-type-search" data-type-query
             placeholder="${esc(t('sensor.typeSearchPlaceholder'))}" autocomplete="off" spellcheck="false">
      <p class="type-search-note" data-type-note hidden></p>
    </div>
    ${groups}`;
}

/**
 * sensorTypeFieldMarkup is the type choice as a field: a button carrying the
 * current type and a pre-rendered panel of grouped tiles.
 *
 * The value travels in a hidden input named like any other field, so the form
 * reads it the way it reads everything else and the existing tests that save a
 * sensor without touching the type keep working.
 *
 * The panel is right-anchored: the field sits in the right-hand column of the
 * name/type grid, and a 560-pixel panel opening to the left would leave the
 * dialog it belongs to.
 */
function sensorTypeFieldMarkup(def) {
  return `
    <div class="field-row">
      <label id="sensor-type-label">${withHelp(t('sensor.type'), 'help.sensor.type')}</label>
      <div class="icon-field type-field" data-type-field>
        <input type="hidden" name="type" id="sensor-type" value="${esc(def.value)}">
        <button type="button" class="icon-button" data-type-open data-catalog-open
                aria-haspopup="dialog" aria-controls="modal-catalog"
                aria-labelledby="sensor-type-label">
          <span class="icon-slot" data-type-icon>${iconUI.iconMarkup(def.icon, { size: 18 })}</span>
          <span class="icon-button-label" data-type-label>${esc(t(def.labelKey))}</span>
          <svg class="icon-caret" viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
            <path d="M2.5 4.5 6 8l3.5-3.5" fill="none" stroke="currentColor" stroke-width="1.8"
                  stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>
      </div>
    </div>`;
}

/**
 * withHelp renders a field label with its "?" beside it. The explanation and its
 * example both live in the catalogue: the key names the sentence, and the
 * example is stored beside it under the same key plus "Example".
 */
const withHelp = (text, key) => `${esc(text)} ${helpButton(key, `${key}Example`)}`;

/**
 * choiceGroup draws a small set of choices as chips around one native radio
 * group. A radio and not a button, so the keyboard, the form reader and the
 * screen reader all keep working; the chip is only what the choice looks like.
 *
 * The empty choice is a chip like the others on purpose. "Leave it at the
 * default" is a decision somebody makes and has to be able to see, not the
 * absence of one hidden behind a blank field.
 */
function choiceGroup(name, current, choices, label) {
  const known = choices.some((c) => c.value === current);
  const items = choices.map((c) => `
    <label class="chip chip-choice">
      <input type="radio" name="${esc(name)}" value="${esc(c.value)}"${c.value === (known ? current : '') ? ' checked' : ''}>
      <span>${esc(c.label)}</span>
    </label>`).join('');
  return `<fieldset class="field choice-field">
    <legend>${label}</legend>
    <div class="choice-group">${items}</div>
  </fieldset>`;
}

/** Render one option widget. Empty means "leave it at the default". */
function optionField(field, options) {
  const value = options?.[field.key];
  const key = `help.opt.${field.key}`;
  const label = `${esc(t(`opt.${field.key}`))} ${helpButton(key, `${key}Example`)}`;
  const name = `opt_${field.key}`;

  switch (field.type) {
    case 'bool': {
      const unset = value === undefined || value === null;
      // A field that names its default shows it as chosen; "optional" would leave
      // the reader to find out whether it is on.
      const known = field.default !== undefined;
      const current = unset ? (known ? String(field.default) : '') : String(value);
      return choiceGroup(name, current, [
        ...(known ? [] : [{ value: '', label: t('common.optional') }]),
        { value: 'true', label: t('common.yes') },
        { value: 'false', label: t('common.no') },
      ], label);
    }
    case 'select': {
      const current = value === undefined || value === null ? '' : String(value);
      // The empty choice means "leave it at the default" for most fields, which
      // is why it is worded that way. A field where empty means something else
      // says so through emptyLabel.
      const emptyText = field.emptyLabel ? t(field.emptyLabel) : t('common.optional');
      const choices = [{ value: '', label: emptyText }]
        .concat(field.options.map((o) => ({ value: o, label: o })));
      return choiceGroup(name, current, choices, label);
    }
    case 'map': {
      const lines = value && typeof value === 'object'
        ? Object.entries(value).map(([k, v]) => `${k}: ${v}`).join('\n')
        : '';
      return `<label class="field"><span>${label}</span><textarea name="${name}" rows="3" spellcheck="false">${esc(lines)}</textarea></label>`;
    }
    case 'number':
      return `<label class="field"><span>${label}</span><input name="${name}" type="number" min="0" value="${value === undefined || value === null ? '' : esc(value)}" placeholder="${esc(field.placeholder || '')}"></label>`;
    case 'password': {
      const input = `<input name="${name}" type="password" autocomplete="new-password" value="${value === undefined ? '' : esc(value)}">`;
      const generated = field.generate
        ? `<span class="secret-field">${input}<button type="button" class="btn btn-small"
             data-generate-secret="${esc(name)}">${esc(t('common.generate'))}</button></span>`
        : input;
      return `<label class="field"><span>${label}</span>${generated}</label>`;
    }
    case 'list': {
      const text = Array.isArray(value) ? value.join(', ') : (value || '');
      return `<label class="field"><span>${label}</span><input name="${name}" type="text" value="${esc(text)}" placeholder="${esc(field.placeholder || '')}"></label>`;
    }
    default:
      return `<label class="field"><span>${label}</span><input name="${name}" type="text" value="${value === undefined || value === null ? '' : esc(value)}" placeholder="${esc(field.placeholder || '')}"></label>`;
  }
}

/** Read the option widgets back into the shape the API expects. */
function readOptions(form, def) {
  return readOptionValues(form, def.fields);
}

/**
 * readOptionValues reads chip groups and inputs out of a form or any container.
 *
 * The template window has the SNMP credential fields without a form of its own,
 * so the reader cannot rely on form.elements. A field the chosen version or
 * security level hides is left out: reading it would carry a v2c community into a
 * v3 sensor.
 */
function readOptionValues(scope, fields) {
  const options = {};
  for (const field of fields) {
    const slot = scope.querySelector(`[data-option-key="${field.key}"]`);
    if (slot && slot.hidden) continue;
    const inputs = [...scope.querySelectorAll(`[name="opt_${field.key}"]`)];
    if (!inputs.length) continue;
    // A chip group is several radios under one name. Reading the checked element
    // explicitly keeps the "nothing chosen" case visible rather than relying on a
    // RadioNodeList that a plain container does not provide.
    const raw = inputs.length > 1
      ? (inputs.find((el) => el.checked)?.value ?? '')
      : inputs[0].value;
    if (field.type === 'bool') {
      if (raw === '') continue;
      options[field.key] = raw === 'true';
      continue;
    }
    if (raw === '') continue;
    if (field.type === 'number') {
      const n = Number(raw);
      if (!Number.isNaN(n)) options[field.key] = n;
      continue;
    }
    if (field.type === 'map') {
      const map = {};
      for (const line of raw.split('\n')) {
        const trimmed = line.trim();
        if (!trimmed) continue;
        const at = trimmed.indexOf(':');
        if (at <= 0) continue;
        map[trimmed.slice(0, at).trim()] = trimmed.slice(at + 1).trim();
      }
      if (Object.keys(map).length) options[field.key] = map;
      continue;
    }
    if (field.type === 'list') {
      const list = raw.split(',').map((v) => v.trim()).filter(Boolean);
      if (list.length) options[field.key] = list;
      continue;
    }
    options[field.key] = raw;
  }
  return options;
}

/** siteIcon is the symbol a place is drawn with: its own, or one from its kind. */
function siteIcon(site) {
  if (site?.icon) return site.icon;
  return site?.kind === 'external' ? 'builtin:cloud' : 'builtin:router';
}

/**
 * siteTile is one place in the site chooser. The "no site" entry has no icon and
 * the empty value, which is what the form sends and what the hidden input holds.
 */
function siteTile(site, selected, none = false) {
  const value = none ? '' : site.name;
  const label = none ? t('sites.none') : site.name;
  const sub = none ? '' : (site.kind === 'external' ? t('sites.kind.external') : t('sites.kind.local'));
  return `<button type="button" class="type-tile${value === (selected || '') ? ' is-current' : ''}"
      data-pick-value="${esc(value)}" title="${esc(label)}">
    <span class="type-tile-icon">${none ? '' : iconUI.iconMarkup(siteIcon(site), { size: 18 })}</span>
    <span class="type-tile-text">
      <span class="type-tile-label">${esc(label)}</span>
      ${sub ? `<small class="type-tile-target">${esc(sub)}</small>` : ''}
    </span>
  </button>`;
}

/** sitePanelMarkup is the grouped place chooser, rendered with the form. */
function sitePanelMarkup(selected) {
  const sites = state.sites || [];
  const groups = ['local', 'external'].map((kind) => {
    const list = sites.filter((s) => (s.kind || 'local') === kind);
    if (!list.length) return '';
    return `<section class="type-group" data-pick-group="${esc(kind)}">
      <p class="type-group-title">${esc(kind === 'external' ? t('sites.kind.external') : t('sites.kind.local'))}</p>
      <div class="type-grid">${list.map((s) => siteTile(s, selected)).join('')}</div>
    </section>`;
  }).join('');
  return `
    <div class="type-search">
      <label class="type-search-label" for="sensor-site-search">${esc(t('sensor.siteSearch'))}</label>
      <input type="search" id="sensor-site-search" data-pick-query
             placeholder="${esc(t('sensor.siteSearchPlaceholder'))}" autocomplete="off" spellcheck="false">
      <p class="type-search-note" data-pick-note hidden></p>
    </div>
    <div class="type-grid">${siteTile({}, selected, true)}</div>
    ${groups || `<p class="type-search-note">${esc(t('sites.empty'))}</p>`}
    <div class="type-grid pick-new">
      <button type="button" class="type-tile" data-pick-new-site>
        <span class="type-tile-icon" aria-hidden="true">+</span>
        <span class="type-tile-text"><span class="type-tile-label">${esc(t('sites.newOption'))}</span></span>
      </button>
    </div>`;
}

/**
 * parentPanelMarkup lists the other sensors this one could sit behind, with the
 * status each one has right now.
 *
 * Sorted by state before by name: a down sensor is the one somebody is looking
 * for when they make this choice, and it should be at the top rather than
 * somewhere in the alphabet. The sensor being edited is left out; the server
 * refuses a deeper circle, and offering what would be refused is offering
 * something that does not work.
 */
function parentPanelMarkup(selected, selfName) {
  const rank = { down: 0, warn: 1, unknown: 2, paused: 3, up: 4 };
  const others = [...(state.sensors || [])]
    .filter((c) => c.name !== selfName)
    .sort((a, b) => (rank[a.status] ?? 2) - (rank[b.status] ?? 2) || a.name.localeCompare(b.name));
  const tiles = others.map((c) => `
    <button type="button" class="type-tile pick-sensor${c.name === selected ? ' is-current' : ''}"
            data-pick-value="${esc(c.name)}" title="${esc(c.name)}">
      <span class="type-tile-icon">${iconUI.iconMarkup(c.icon || 'builtin:server', { size: 18 })}</span>
      <span class="type-tile-text">
        <span class="type-tile-label">${esc(c.name)}</span>
        ${c.group ? `<small class="type-tile-target">${esc(c.group)}</small>` : ''}
      </span>
      ${statusPill(c)}
    </button>`).join('');
  return `
    <div class="type-search">
      <label class="type-search-label" for="sensor-parent-search">${esc(t('sensor.parentSearch'))}</label>
      <input type="search" id="sensor-parent-search" data-pick-query
             placeholder="${esc(t('sensor.parentSearchPlaceholder'))}" autocomplete="off" spellcheck="false">
      <p class="type-search-note" data-pick-note hidden></p>
    </div>
    <div class="type-grid pick-grid">
      <button type="button" class="type-tile${selected ? '' : ' is-current'}" data-pick-value=""
              title="${esc(t('sensor.parentNone'))}">
        <span class="type-tile-label">${esc(t('sensor.parentNone'))}</span>
      </button>
    </div>
    <section class="type-group" data-pick-group="others">
      <p class="type-group-title">${esc(t('sensor.parentOthers'))}</p>
      ${tiles
        ? `<div class="type-grid pick-grid">${tiles}</div>`
        : `<p class="type-search-note">${esc(t('sensor.parentEmpty'))}</p>`}
    </section>`;
}

/** groupNames is every group a sensor names, in the dashboard's order. */
function groupNames() {
  // Both sources: the words on the sensors, and the groups somebody has named and
  // arranged before a sensor carries them. A settings-only group is a group.
  const names = [...new Set([
    ...(state.groups || []).map((g) => g.name),
    ...(state.sensors || []).map((s) => s.group).filter(Boolean),
  ])];
  const order = (name) => iconUI.groupOf(state.groups, name)?.sort_order ?? 0;
  return names.sort((a, b) => order(a) - order(b) || a.localeCompare(b));
}

/** groupTile is one existing group, with how many sensors wear it. */
function groupTile(name, selected, count) {
  const settings = iconUI.groupOf(state.groups, name);
  const icon = (settings && iconUI.groupIcon(settings, 18)) ||
    iconUI.iconMarkup('builtin:tag', { size: 18 });
  return `<button type="button" class="type-tile${name === selected ? ' is-current' : ''}"
      data-pick-value="${esc(name)}" title="${esc(name)}">
    <span class="type-tile-icon">${icon}</span>
    <span class="type-tile-text">
      <span class="type-tile-label">${esc(name)}</span>
      <small class="type-tile-target">${esc(t('sensor.groupCount', { count }))}</small>
    </span>
  </button>`;
}

/**
 * groupPanelMarkup is the group chooser. Unlike a place, a group is a word typed
 * on a sensor rather than a row somewhere else, so the search field doubles as
 * the place to name a new one: a term that is not an existing group brings a
 * "New group" tile with it.
 */
function groupPanelMarkup(selected) {
  const counts = new Map();
  for (const s of state.sensors || []) {
    if (s.group) counts.set(s.group, (counts.get(s.group) || 0) + 1);
  }
  const tiles = groupNames().map((n) => groupTile(n, selected, counts.get(n) || 0)).join('');
  return `
    <div class="type-search">
      <label class="type-search-label" for="sensor-group-search">${esc(t('sensor.groupSearch'))}</label>
      <input type="search" id="sensor-group-search" data-pick-query
             placeholder="${esc(t('sensor.groupSearchPlaceholder'))}" autocomplete="off" spellcheck="false">
      <p class="type-search-note" data-pick-note hidden></p>
    </div>
    <div class="type-grid pick-grid">
      <button type="button" class="type-tile${selected ? '' : ' is-current'}" data-pick-value=""
              title="${esc(t('sensor.groupNone'))}">
        <span class="type-tile-label">${esc(t('sensor.groupNone'))}</span>
      </button>
    </div>
    <section class="type-group" data-pick-group="groups">
      <p class="type-group-title">${esc(t('sensor.groupHeading'))}</p>
      ${tiles
        ? `<div class="type-grid">${tiles}</div>`
        : `<p class="type-search-note">${esc(t('sensor.groupEmpty'))}</p>`}
    </section>
    <div class="type-grid pick-new">
      <button type="button" class="type-tile" data-pick-new-group>
        <span class="type-tile-icon" aria-hidden="true">+</span>
        <span class="type-tile-text"><span class="type-tile-label">${esc(t('groups.newOption'))}</span></span>
      </button>
    </div>`;
}

/** groupFieldMarkup is the group picker as a field, in the type chooser's style. */
function groupFieldMarkup(selected) {
  const settings = iconUI.groupOf(state.groups, selected);
  const icon = selected
    ? ((settings && iconUI.groupIcon(settings, 18)) || iconUI.iconMarkup('builtin:tag', { size: 18 }))
    : '';
  return `
    <div class="field-row">
      <label id="sensor-group-label">${withHelp(t('sensor.group'), 'help.sensor.group')}</label>
      <div class="icon-field type-field pick-field" data-pick-field="group">
        <input type="hidden" name="group" id="sensor-group" value="${esc(selected || '')}">
        <button type="button" class="icon-button" data-pick-open
                aria-haspopup="true" aria-expanded="false" aria-controls="sensor-group-panel"
                aria-labelledby="sensor-group-label sensor-group-value">
          <span class="icon-slot" data-pick-icon>${icon}</span>
          <span class="icon-button-label" id="sensor-group-value" data-pick-label>${esc(selected || t('sensor.groupNone'))}</span>
          <svg class="icon-caret" viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
            <path d="M2.5 4.5 6 8l3.5-3.5" fill="none" stroke="currentColor" stroke-width="1.8"
                  stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>
        <div class="type-panel pick-panel" id="sensor-group-panel" hidden>${groupPanelMarkup(selected)}</div>
      </div>
    </div>`;
}

function tagSelectedNames(field) {
  return (pickValueOf(field) || '').split(',').map((v) => v.trim()).filter(Boolean);
}

/** setTagValue writes a multi-selection into the tag field and its panel. */
function setTagValue(field, names) {
  if (!field) return;
  const unique = [...new Set(names.map((n) => n.trim()).filter(Boolean))];
  const input = field.querySelector('input[type="hidden"]');
  if (input) input.value = unique.join(',');
  const label = field.querySelector('[data-pick-label]');
  if (label) label.textContent = unique.length ? unique.join(', ') : t('tags.none');
  const icon = field.querySelector('[data-pick-icon]');
  if (icon) icon.innerHTML = unique.length ? iconUI.iconMarkup('builtin:tag', { size: 18 }) : '';
  for (const tile of field.querySelectorAll('[data-pick-value]')) {
    const on = unique.includes(tile.dataset.pickValue);
    tile.classList.toggle('is-current', on);
    const box = tile.querySelector('[data-tag-check]');
    if (box) box.textContent = on ? '✓' : '';
  }
}

/** tagTile is one tag in the multi-select, with a checkmark rather than a single choice. */
function tagTile(name, selected, count) {
  const settings = iconUI.groupOf(state.tags, name);
  const icon = (settings && iconUI.groupIcon(settings, 18)) ||
    iconUI.iconMarkup('builtin:tag', { size: 18 });
  return `<button type="button" class="type-tile pick-sensor tag-tile${selected.includes(name) ? ' is-current' : ''}"
      data-pick-value="${esc(name)}" title="${esc(name)}">
    <span class="tag-check" data-tag-check aria-hidden="true">${selected.includes(name) ? '✓' : ''}</span>
    <span class="type-tile-icon">${icon}</span>
    <span class="type-tile-text">
      <span class="type-tile-label">${esc(name)}</span>
      <small class="type-tile-target">${esc(t('tags.count', { count }))}</small>
    </span>
  </button>`;
}

/** tagPanelMarkup is the multi-select: existing tags, a clear entry, and "New tag…". */
function tagPanelMarkup(selected) {
  const counts = new Map();
  for (const s of state.sensors || []) {
    for (const name of s.tags || []) counts.set(name, (counts.get(name) || 0) + 1);
  }
  const names = [...new Set([...(state.tags || []).map((t) => t.name), ...counts.keys()])];
  names.sort((a, b) => {
    const ga = iconUI.groupOf(state.tags, a);
    const gb = iconUI.groupOf(state.tags, b);
    return (ga?.sort_order ?? 0) - (gb?.sort_order ?? 0) || a.localeCompare(b);
  });
  const tiles = names.map((name) => tagTile(name, selected, counts.get(name) || 0)).join('');
  return `
    <div class="type-search">
      <label class="type-search-label" for="sensor-tags-search">${esc(t('tags.search'))}</label>
      <input type="search" id="sensor-tags-search" data-pick-query
             placeholder="${esc(t('tags.searchPlaceholder'))}" autocomplete="off" spellcheck="false">
      <p class="type-search-note" data-pick-note hidden></p>
    </div>
    <div class="type-grid pick-grid">
      <button type="button" class="type-tile${selected.length ? '' : ' is-current'}" data-pick-clear
              title="${esc(t('tags.none'))}">
        <span class="type-tile-label">${esc(t('tags.none'))}</span>
      </button>
    </div>
    <section class="type-group" data-pick-group="tags">
      <p class="type-group-title">${esc(t('tags.heading'))}</p>
      ${tiles
        ? `<div class="type-grid pick-grid">${tiles}</div>`
        : `<p class="type-search-note">${esc(t('tags.emptyPicker'))}</p>`}
    </section>
    <div class="type-grid pick-new">
      <button type="button" class="type-tile" data-pick-new-tag>
        <span class="type-tile-icon" aria-hidden="true">+</span>
        <span class="type-tile-text"><span class="type-tile-label">${esc(t('tags.newOption'))}</span></span>
      </button>
    </div>`;
}

/** tagFieldMarkup is the tag multi-select as a field, in the type chooser's style. */
function tagFieldMarkup(selected) {
  const names = selected || [];
  return `
    <div class="field-row">
      <label id="sensor-tags-label">${withHelp(t('sensor.tags'), 'help.sensor.tags')}</label>
      <div class="icon-field type-field pick-field" data-pick-field="tags" data-pick-multi="true">
        <input type="hidden" name="tags" id="sensor-tags" value="${esc(names.join(','))}">
        <button type="button" class="icon-button" data-pick-open
                aria-haspopup="true" aria-expanded="false" aria-controls="sensor-tags-panel"
                aria-labelledby="sensor-tags-label sensor-tags-value">
          <span class="icon-slot" data-pick-icon>${names.length ? iconUI.iconMarkup('builtin:tag', { size: 18 }) : ''}</span>
          <span class="icon-button-label" id="sensor-tags-value" data-pick-label>${esc(names.length ? names.join(', ') : t('tags.none'))}</span>
          <svg class="icon-caret" viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
            <path d="M2.5 4.5 6 8l3.5-3.5" fill="none" stroke="currentColor" stroke-width="1.8"
                  stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>
        <div class="type-panel pick-panel" id="sensor-tags-panel" hidden>${tagPanelMarkup(names)}</div>
      </div>
    </div>`;
}

/** siteFieldMarkup is the place picker as a field, in the type chooser's style. */
function siteFieldMarkup(selected) {
  const site = (state.sites || []).find((s) => s.name === selected);
  return `
    <div class="field-row">
      <label id="sensor-site-label">${withHelp(t('sensor.site'), 'help.sensor.site')}</label>
      <div class="icon-field type-field pick-field" data-pick-field="site">
        <input type="hidden" name="site" id="sensor-site" value="${esc(selected || '')}">
        <button type="button" class="icon-button" data-pick-open
                aria-haspopup="true" aria-expanded="false" aria-controls="sensor-site-panel"
                aria-labelledby="sensor-site-label sensor-site-value">
          <span class="icon-slot" data-pick-icon>${selected ? iconUI.iconMarkup(siteIcon(site), { size: 18 }) : ''}</span>
          <span class="icon-button-label" id="sensor-site-value" data-pick-label>${esc(selected || t('sites.none'))}</span>
          <svg class="icon-caret" viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
            <path d="M2.5 4.5 6 8l3.5-3.5" fill="none" stroke="currentColor" stroke-width="1.8"
                  stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>
        <div class="type-panel pick-panel" id="sensor-site-panel" hidden>${sitePanelMarkup(selected)}</div>
      </div>
    </div>`;
}

/** parentFieldMarkup is the dependency picker: a sensor, with its state. */
function parentFieldMarkup(selected, selfName) {
  const sensor = (state.sensors || []).find((c) => c.name === selected);
  return `
    <div class="field-row">
      <label id="sensor-parent-label">${withHelp(t('sensor.parent'), 'help.sensor.parent')}</label>
      <div class="icon-field type-field pick-field" data-pick-field="parent">
        <input type="hidden" name="parent" id="sensor-parent" value="${esc(selected || '')}">
        <button type="button" class="icon-button" data-pick-open
                aria-haspopup="true" aria-expanded="false" aria-controls="sensor-parent-panel"
                aria-labelledby="sensor-parent-label sensor-parent-value sensor-parent-status">
          <span class="icon-slot" data-pick-icon>${selected ? iconUI.iconMarkup(sensor?.icon || 'builtin:server', { size: 18 }) : ''}</span>
          <span class="icon-button-label" id="sensor-parent-value" data-pick-label>${esc(selected || t('sensor.parentNone'))}</span>
          <span class="pick-status" id="sensor-parent-status" data-pick-status>${selected ? statusPill(sensor) : ''}</span>
          <svg class="icon-caret" viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
            <path d="M2.5 4.5 6 8l3.5-3.5" fill="none" stroke="currentColor" stroke-width="1.8"
                  stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>
        <div class="type-panel pick-panel" id="sensor-parent-panel" hidden>${parentPanelMarkup(selected, selfName)}</div>
      </div>
    </div>`;
}

// --- the sensor type chooser -------------------------------------------------

/** openTypePanel shows one chooser, closes any other and focuses the search. */
function openTypePanel(field) {
  const panel = field.querySelector('.type-panel');
  if (!panel || !panel.hidden) return;
  closeTypePanels(field);
  closePickPanels(null);
  const query = panel.querySelector('[data-type-query]');
  if (query) {
    query.value = '';
    filterTypeTiles(field, '');
  }
  panel.hidden = false;
  field.querySelector('[data-type-open]')?.setAttribute('aria-expanded', 'true');
  // Focus first: focusing the search can scroll the dialog, and the panel has to
  // be placed against where the button ended up, not where it was before.
  query?.focus();
  placePanel(field, panel);
}

/** closeTypePanel hides one chooser, optionally putting focus back on its button. */
function closeTypePanel(field, { restoreFocus = false } = {}) {
  const panel = field?.querySelector('.type-panel');
  if (!panel || panel.hidden) return;
  panel.hidden = true;
  clearPanelPlacement(panel);
  const button = field.querySelector('[data-type-open]');
  button?.setAttribute('aria-expanded', 'false');
  if (restoreFocus) button?.focus();
}

/** closeTypePanels closes every chooser but one, since only one may be open. */
function closeTypePanels(except) {
  for (const field of document.querySelectorAll('[data-type-field]')) {
    if (field !== except) closeTypePanel(field);
  }
}

/** filterTypeTiles narrows the tiles to those matching the search box. */
function filterTypeTiles(field, term) {
  // The old chooser wrapped the tiles in .type-panel; the catalogue draws them
  // directly in its own container, so the wrapper is either there or the field
  // itself.
  const panel = field.querySelector('.type-panel') || field;
  if (!panel) return;
  const needle = term.trim().toLowerCase();
  let visible = 0;
  for (const tile of panel.querySelectorAll('[data-sensor-type]')) {
    const haystack = `${tile.dataset.sensorType} ${tile.textContent}`.toLowerCase();
    const show = !needle || haystack.includes(needle);
    tile.hidden = !show;
    if (show) visible++;
  }
  for (const group of panel.querySelectorAll('[data-type-group]')) {
    group.hidden = ![...group.querySelectorAll('[data-sensor-type]')].some((tile) => !tile.hidden);
  }
  const note = panel.querySelector('[data-type-note]');
  if (note) {
    note.hidden = visible !== 0;
    note.textContent = visible === 0 ? t('sensor.typeNoMatch', { query: term.trim() }) : '';
  }
}

/**
 * applySensorType moves the form to another type: the hidden value, the button,
 * the target label and placeholder, the option fields and the fold's summary.
 *
 * The option values are read from the type that is leaving before the fields
 * are rebuilt, so keys two types share (server_name, expect, cert_warn_days)
 * survive a switch the way they did when this was a select's change handler.
 */
function applySensorType(form, value) {
  const next = typeDef(value);
  const previous = typeDef(form.dataset.lastType || next.value);
  const values = readOptions(form, previous);
  form.dataset.lastType = next.value;

  const input = $('#sensor-type');
  if (input) input.value = next.value;

  const field = form.querySelector('[data-type-field]');
  if (field) {
    const icon = field.querySelector('[data-type-icon]');
    if (icon) icon.innerHTML = iconUI.iconMarkup(next.icon, { size: 18 });
    const label = field.querySelector('[data-type-label]');
    if (label) label.textContent = t(next.labelKey);
    for (const tile of field.querySelectorAll('[data-sensor-type]')) {
      tile.classList.toggle('is-current', tile.dataset.sensorType === next.value);
    }
  }

  const targetLabel = $('#target-label');
  if (targetLabel) targetLabel.innerHTML = withHelp(t(next.targetLabelKey), 'help.sensor.target');
  const target = form.elements.target;
  if (target) target.placeholder = next.placeholder;

  // An interval or timeout nobody has touched follows the type: the minute that
  // suits a ping is refused for a speed test.
  for (const [key, fallback] of [['interval', 60], ['timeout', 10]]) {
    const el = form.elements[key];
    if (el && Number(el.value) === (previous[key] || fallback)) el.value = next[key] || fallback;
  }

  const fields = $('#option-fields');
  if (fields) {
    fields.innerHTML = next.fields.map((f) => `
      <div class="option-slot" data-option-key="${esc(f.key)}">${optionField(f, values)}</div>`).join('');
    syncConditionalOptions(next.fields);
  }
  const summary = $('#option-summary');
  if (summary) {
    summary.textContent = t(next.labelKey);
    const group = summary.closest('details');
    group.classList.toggle('adv-hide', !needsOptions(next));
    if (needsOptions(next)) group.open = true;
  }
}

/** needsOptions: a type that cannot work without one of its options, so they are
 *  shown in the simple interface too and never folded away. */
function needsOptions(def) {
  return def.fields.some((f) => f.required);
}

/**
 * optionChoice is the value a chip group currently carries. An empty choice
 * means the prober's default, which is why each condition says what its own
 * empty value stands for.
 */
function optionChoice(container, key, fallback) {
  const checked = container.querySelector(`input[name="opt_${key}"]:checked`);
  return checked && checked.value !== '' ? checked.value : fallback;
}

/**
 * syncConditionalOptions hides the fields the chosen version and security level
 * do not use. Without it a v3 sensor asks for a community string it will ignore,
 * and a v2c sensor asks for a username that means nothing.
 */
function syncConditionalOptions(fields, container = $('#option-fields')) {
  if (!container) return;
  for (const field of fields) {
    if (!field.showWhen) continue;
    const slot = container.querySelector(`[data-option-key="${field.key}"]`);
    if (!slot) continue;
    slot.hidden = !field.showWhen.every((cond) =>
      cond.in.includes(optionChoice(container, cond.key, cond.default || '')));
  }
}

/** pickTypeTile applies one tile and puts the chooser away. */
function pickTypeTile(field, tile, form) {
  if (!form) return;
  applySensorType(form, tile.dataset.sensorType);
  closeTypePanel(field);
  // Focus moves in a task of its own. Enter chooses a tile, and the same key
  // stroke is still being resolved when this handler returns: a button focused
  // here would be activated by that default action and reopen what was just
  // closed. One task later the key is done and the button is safe to focus.
  const button = field?.querySelector('[data-type-open]');
  if (button) setTimeout(() => button.focus(), 0);
}

/**
 * mountSensorTypePicker wires the choosers once, on the document. The sensor
 * dialog is rebuilt on every open, so listeners attached to it would have to be
 * removed with it; the icon picker solved this the same way.
 */
function mountSensorTypePicker() {
  document.addEventListener('click', (event) => {
    const open = event.target.closest('[data-type-open]');
    if (open) {
      if (open.hasAttribute('data-catalog-open')) {
        openSensorCatalog(open.closest('form'));
        return;
      }
      const field = open.closest('[data-type-field]');
      const panel = field?.querySelector('.type-panel');
      if (panel && !panel.hidden) closeTypePanel(field, { restoreFocus: true });
      else if (field) openTypePanel(field);
      return;
    }

    const tile = event.target.closest('[data-sensor-type]');
    if (tile) {
      pickTypeTile(tile.closest('[data-type-field]'), tile, tile.closest('form'));
      return;
    }

    // A click anywhere else closes the chooser, which is what makes it behave
    // like a menu rather than like part of the form.
    if (!event.target.closest('.type-panel')) closeTypePanels(null);
  });

  document.addEventListener('input', (event) => {
    const query = event.target.closest('[data-type-query]');
    if (!query) return;
    const field = query.closest('[data-type-field]');
    if (field) filterTypeTiles(field, query.value);
  });

  // Version and security level decide which credential fields the SNMP form
  // shows. The listener is on the document for the same reason as the others:
  // the option fields are rebuilt with every type switch.
  document.addEventListener('change', (event) => {
    if (!event.target.closest('#option-fields')) return;
    const form = event.target.closest('form');
    if (form?.elements.type) syncConditionalOptions(typeDef(form.elements.type.value).fields);
  });

  // Enter in the search picks the first visible tile. It must not reach the
  // form: #modal-form is method="dialog", so an unhandled Enter saves and closes.
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter') return;
    const query = event.target.closest('[data-type-query]');
    if (!query) return;
    event.preventDefault();
    const field = query.closest('[data-type-field]');
    const first = field?.querySelector('[data-sensor-type]:not([hidden])');
    if (!first) return;
    if (field.closest('#modal-catalog')) {
      const type = first.dataset.sensorType;
      if (!catalogForm) {
        closeCatalog();
        const options = type === 'snmp'
          ? { ...catalogSNMP }
          : (type === 'http' && catalogToken ? { bearer_token: catalogToken } : {});
        openSensorEditor(null, type, { ...catalogDevice, options });
        return;
      }
      const form = catalogForm;
      applySensorType(form, type);
      // Closing a modal dialog hands focus back to the button that opened it.
      // If that happens while Enter is still being resolved, the same key
      // activates the button and opens the catalogue again. Wait for the keyup,
      // then close; the timeout is for a key that never reports one.
      let done = false;
      const button = form.querySelector('[data-type-open]');
      const finish = () => {
        if (done) return;
        done = true;
        document.removeEventListener('keyup', finish, true);
        clearTimeout(timer);
        closeCatalog();
        setTimeout(() => button?.focus(), 0);
      };
      const timer = setTimeout(finish, 500);
      document.addEventListener('keyup', finish, true);
      return;
    }
    pickTypeTile(field, first, field.closest('form'));
  });

  // Escape closes the chooser and not the dialog. The dialog's own cancel
  // listener has the same guard, because some browsers request the cancel
  // before the keydown default is decided.
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    const panel = document.querySelector('.type-panel:not([hidden])');
    if (!panel) return;
    event.preventDefault();
    closeTypePanel(panel.closest('[data-type-field]'), { restoreFocus: true });
  });
}

// --- the sensor catalogue --------------------------------------------------
//
// The type field opens a window rather than a corner panel, because the answer it
// carries is larger than a list of types: alongside the individual sensors there
// are device templates, and a template needs room to show what it will add before
// it adds it.
//
// The individual sensors are the same tiles the old panel drew, from the same
// SENSOR_TYPES list, so there is one catalogue and not two. Picking one applies it
// to the sensor form behind the window and closes the window; the template half
// never touches the sensor form at all — it creates its sensors directly and the
// dashboard refreshes behind it.

let catalogForm = null;
let catalogTemplates = null;
let catalogDetail = null;
let catalogChecks = [];
let catalogCredentialFields = [];
let catalogDevice = { name: '', target: '', group: '' };
let catalogSNMP = {};
let catalogToken = '';

// The SNMP fields a template needs, in the order the sensor form draws them.
const CATALOG_CREDENTIAL_KEYS = new Set([
  'version', 'community', 'username', 'security_level', 'auth_protocol',
  'auth_pass', 'priv_protocol', 'priv_pass', 'context_name',
]);

/** openSensorCatalog draws the catalogue for the sensor form behind it. */
async function openSensorCatalog(form) {
  catalogForm = form;
  const dialog = $('#modal-catalog');
  catalogDetail = null;
  catalogFilter.query = '';
  catalogFilter.vendor = '';
  catalogFilter.system = '';
  catalogFilter.tags.clear();
  catalogFilterOpen = false;
  if (form === null) {
    catalogDevice = { name: '', target: '', group: '' };
    catalogSNMP = {};
    catalogToken = '';
  }
  if (!catalogTemplates) {
    try {
      const data = await api('/api/sensor-templates');
      catalogTemplates = sortTemplates(data.templates || []);
    } catch (err) {
      catalogTemplates = [];
      toast(err.message, 'error');
    }
  }
  applyTranslations(dialog);
  for (const slot of dialog.querySelectorAll('[data-tab-icon]')) {
    if (!slot.firstChild) slot.innerHTML = iconUI.iconMarkup(slot.dataset.tabIcon, { size: 26 }) || '';
  }
  dialog.querySelector('[data-catalog-tab="scan"]').hidden = !can('admin') || form !== null;
  // A fresh "New sensor" asks first which way in; the type field of an open
  // form goes straight to the templates, as it always has.
  setCatalogTab(form === null ? null : 'templates');
  if (!dialog.open) dialog.showModal();
  setTimeout(() => (dialog.querySelector('[data-type-query]') || dialog.querySelector('[data-catalog-tab]'))?.focus(), 0);
}

/** closeCatalog puts the window away and forgets which form it belonged to. */
function closeCatalog() {
  const dialog = $('#modal-catalog');
  if (dialog?.open) dialog.close();
  catalogForm = null;
  catalogDetail = null;
}

/** setCatalogTab switches between the individual sensors and the templates. */
function setCatalogTab(tab) {
  catalogDetail = null;
  catalogChecks = [];
  const dialog = $('#modal-catalog');
  if (tab === 'scan') {
    // The scan is a dialog of its own. Closing this one first means it opens
    // on the dashboard rather than on top of a half-filled form.
    closeCatalog();
    openScanDialog();
    return;
  }
  for (const button of dialog.querySelectorAll('[data-catalog-tab]')) {
    button.setAttribute('aria-selected', String(button.dataset.catalogTab === tab));
  }
  dialog.classList.toggle('is-start', tab === null);
  $('#catalog-title').textContent = catalogForm === null ? t('sensor.new') : t('catalog.title');
  dialog.dataset.tab = tab || 'start';
  $('#catalog-body').innerHTML = tab === null
    ? `<p class="catalog-start-lead">${esc(t('catalog.startLead'))}</p>`
    : (tab === 'templates' ? catalogTemplatesMarkup() : catalogSensorsMarkup());
  if (tab === 'templates') renderTemplateGrid();
  const add = $('#catalog-add');
  add.hidden = true;
  add.disabled = true;
  $('#catalog-error').textContent = '';
}

/** catalogSensorsMarkup is the old type panel, in the catalog window. */
function catalogSensorsMarkup() {
  const def = typeDef(catalogForm?.elements.type?.value || 'http');
  return `<div data-type-field data-catalog-sensors>${sensorTypePanelMarkup(def)}</div>`;
}

/**
 * sortTemplates puts the cards in the order somebody arranged, and alphabetical
 * for everything not in that order. An empty preference is the default: the
 * translation's own collation, so "Ä" sorts where a German reader expects it.
 */
function sortTemplates(list, preference = ui.template_order) {
  const order = String(preference || '').split(',').filter(Boolean);
  const rank = new Map(order.map((id, index) => [id, index]));
  return list.slice().sort((a, b) => {
    const ra = rank.has(a.id) ? rank.get(a.id) : Infinity;
    const rb = rank.has(b.id) ? rank.get(b.id) : Infinity;
    if (ra !== rb) return ra - rb;
    return t(a.name_key).localeCompare(t(b.name_key));
  });
}

/** catalogTemplatesMarkup draws one card per device template. */
const catalogFilter = { query: '', vendor: '', system: '', tags: new Set() };
let catalogFilterOpen = false;
let draggedTemplate = '';
let templateDragJustHappened = false;
let scanHosts = [];
let scanNotes = [];
/** scanPicked remembers each suggestion's tick, keyed host:suggestion, across filtering. */
let scanPicked = new Map();
/** scanFilter is the search and the device types and checks switched off. */
let scanFilter = { query: '', kinds: new Set(), checks: new Set() };
let scanCredentialFields = [];

function catalogTemplatesMarkup() {
  if (!catalogTemplates?.length) return `<p class="muted">${esc(t('catalog.templateHint'))}</p>`;
  return `
    <p class="panel-hint">${esc(t('catalog.templateHint'))}</p>
    ${catalogDeviceSummary()}
    ${catalogFiltersMarkup()}
    <div class="template-grid" id="template-grid"></div>`;
}

/** catalogDeviceSummary shows the device the next template will use. */
function catalogDeviceSummary() {
  if (catalogForm !== null || !catalogDevice.target) return '';
  return `<p class="catalog-device-summary">
    ${esc(t('catalog.device'))}: <b>${esc(catalogDevice.name || catalogDevice.target)}</b>
    · ${esc(catalogDevice.target)}
    <button type="button" class="btn btn-small" data-device-reset>${esc(t('catalog.changeDevice'))}</button>
  </p>`;
}

/** catalogFiltersMarkup is a search box, one filter button and the active chips. */
function catalogFiltersMarkup() {
  const vendors = [...new Set(catalogTemplates.map((t) => t.vendor).filter(Boolean))].sort();
  const systems = [...new Set(catalogTemplates.map((t) => t.system).filter(Boolean))].sort();
  const tags = [...new Set(catalogTemplates.flatMap((t) => t.tags || []))].sort();
  const chip = (kind, value, active, label) => `
    <button type="button" class="chip${active ? ' active' : ''}"
            data-filter-${kind}="${esc(value)}">${esc(label)}</button>`;
  const row = (label, chips) => `<div class="catalog-filter-row">
    <span>${esc(label)}</span>${chips}</div>`;
  return `<div class="catalog-filters">
    <div class="catalog-filter-bar">
      <input type="search" data-template-query value="${esc(catalogFilter.query)}"
             placeholder="${esc(t('catalog.searchPlaceholder'))}" autocomplete="off">
      <button type="button" class="btn" data-filter-toggle aria-expanded="false">
        ${esc(t('catalog.filters'))} <span class="filter-count" data-filter-count></span>
      </button>
      <button type="button" class="btn btn-small" data-template-sort
              title="${esc(t('catalog.sortAlphabetical'))}">A–Z</button>
    </div>
    <div class="catalog-filter-active" id="catalog-filter-active"></div>
    <div class="catalog-filter-panel" id="catalog-filter-panel" hidden>
      ${row(t('catalog.filterVendor'), vendors.map((v) =>
        chip('vendor', v, catalogFilter.vendor === v, v)).join(''))}
      ${row(t('catalog.filterSystem'), systems.map((v) =>
        chip('system', v, catalogFilter.system === v, t(`catalog.system.${v}`))).join(''))}
      ${row(t('catalog.filterTag'), tags.map((v) =>
        chip('tag', v, catalogFilter.tags.has(v), t(`catalog.tag.${v}`))).join(''))}
    </div>
  </div>`;
}

/** syncCatalogFilterUI draws the count and the active chips, and the panel state. */
function syncCatalogFilterUI() {
  const count = (catalogFilter.vendor ? 1 : 0) + (catalogFilter.system ? 1 : 0) + catalogFilter.tags.size;
  const badge = $('[data-filter-count]');
  if (badge) badge.textContent = count ? String(count) : '';
  const active = $('#catalog-filter-active');
  if (active) {
    const chips = [];
    if (catalogFilter.vendor) {
      chips.push(`<button type="button" class="chip active" data-clear-vendor>${esc(catalogFilter.vendor)} ×</button>`);
    }
    if (catalogFilter.system) {
      chips.push(`<button type="button" class="chip active" data-clear-system>${esc(t(`catalog.system.${catalogFilter.system}`))} ×</button>`);
    }
    for (const tag of catalogFilter.tags) {
      chips.push(`<button type="button" class="chip active" data-clear-tag="${esc(tag)}">${esc(t(`catalog.tag.${tag}`))} ×</button>`);
    }
    if (chips.length) {
      chips.push(`<button type="button" class="btn btn-small" data-clear-all>${esc(t('catalog.clearFilters'))}</button>`);
    }
    active.innerHTML = chips.join('');
  }
  const panel = $('#catalog-filter-panel');
  if (panel) panel.hidden = !catalogFilterOpen;
  const toggle = $('[data-filter-toggle]');
  if (toggle) toggle.setAttribute('aria-expanded', String(catalogFilterOpen));
  for (const chip of $$('#modal-catalog [data-filter-vendor]')) {
    chip.classList.toggle('active', chip.dataset.filterVendor === catalogFilter.vendor);
  }
  for (const chip of $$('#modal-catalog [data-filter-system]')) {
    chip.classList.toggle('active', chip.dataset.filterSystem === catalogFilter.system);
  }
  for (const chip of $$('#modal-catalog [data-filter-tag]')) {
    chip.classList.toggle('active', catalogFilter.tags.has(chip.dataset.filterTag));
  }
}

/** filteredTemplates applies the search box and the three chips. */
function filteredTemplates() {
  const query = catalogFilter.query.trim().toLowerCase();
  return (catalogTemplates || []).filter((template) => {
    if (catalogFilter.vendor && template.vendor !== catalogFilter.vendor) return false;
    if (catalogFilter.system && template.system !== catalogFilter.system) return false;
    if (![...catalogFilter.tags].every((tag) => (template.tags || []).includes(tag))) return false;
    if (!query) return true;
    const haystack = [
      t(template.name_key), t(template.description_key), template.vendor, template.product,
      template.system ? t(`catalog.system.${template.system}`) : '',
      ...(template.tags || []).map((tag) => t(`catalog.tag.${tag}`)),
      ...template.checks.map((check) => t(check.label_key)),
    ].join(' ').toLowerCase();
    return haystack.includes(query);
  });
}

/** templateCardMarkup is one device template in the grid. */
function templateCardMarkup(template) {
  const name = t(template.name_key);
  // The maker and product repeat the name for most applications ("AdGuard
  // Home · AdGuard Home"); a card says each thing once.
  const sub = [...new Set([
    template.vendor, template.product,
    template.system ? t(`catalog.system.${template.system}`) : '',
  ].filter((v) => v && v !== name))];
  sub.push(t('catalog.checks', { count: template.checks.length }));
  return `
    <button type="button" class="template-card" draggable="true" data-template-id="${esc(template.id)}">
      <span class="template-icon">${iconUI.iconMarkup(template.icon, { size: 26 })}</span>
      <span class="template-text">
        <strong>${esc(name)}</strong>
        <small>${esc(sub.join(' · '))}</small>
        <span class="template-description">${esc(t(template.description_key))}</span>
      </span>
    </button>`;
}

/** renderTemplateGrid redraws the cards after a filter changes. */
function renderTemplateGrid() {
  const grid = $('#template-grid');
  if (!grid) return;
  const list = filteredTemplates();
  grid.innerHTML = list.length
    ? list.map(templateCardMarkup).join('')
    : `<p class="muted">${esc(t('catalog.noTemplates'))}</p>`;
  syncCatalogFilterUI();
}

/**
 * templateTarget expands a check's target pattern. {address} is what the person
 * typed; {host} is its host without a scheme or port, which is what ping and
 * TCP want when the address is a URL.
 */
function templateTarget(pattern, address) {
  if (!pattern) return address;
  const clean = String(address).trim()
    .replace(/^https?:\/\//, '')
    .replace(/\/.*$/, '');
  return pattern
    .replaceAll('{address}', clean)
    .replaceAll('{host}', hostOfAddress(address));
}

function hostOfAddress(address) {
  try {
    const parsed = new URL(address.includes('://') ? address : `//${address}`);
    if (parsed.hostname) return parsed.hostname;
  } catch {
    // Fall through to the string trim below.
  }
  return String(address).replace(/^https?:\/\//, '').split('/')[0].replace(/:\d+$/, '');
}

/** catalogCheckMarkup is one selectable sensor in the template's list. */
function catalogCheckMarkup(check) {
  const label = check.label || t(check.label_key);
  return `<label class="catalog-check">
    <input type="checkbox" data-catalog-check="${esc(check.key)}"${check.default_off ? '' : ' checked'}>
    <span>${esc(label)}</span>
    <small class="muted">${esc(t(`type.${check.type}`))}</small>
  </label>`;
}

/** renderCatalogChecks redraws the static checks plus anything discovered. */
function renderCatalogChecks() {
  const box = $('#catalog-checks');
  if (!box) return;
  box.innerHTML = `<legend id="catalog-checks-legend">${esc(t('catalog.checks', { count: catalogChecks.length }))}</legend>` +
    catalogChecks.map(catalogCheckMarkup).join('');
  updateCatalogAdd();
}

/** openTemplateDetail shows the checks a template would add. */
function openTemplateDetail(template) {
  catalogDetail = template;
  catalogCredentialFields = typeDef('snmp').fields.filter((f) => CATALOG_CREDENTIAL_KEYS.has(f.key));
  const standalone = catalogForm === null;
  const name = (standalone && catalogDevice.name) || t(template.name_key);
  const deviceTarget = standalone ? catalogDevice.target : '';
  const deviceGroup = standalone ? (catalogDevice.group || catalogDevice.name || name) : name;
  const meta = [...new Set([
    template.system ? t(`catalog.system.${template.system}`) : '',
    ...(template.tags || []).map((tag) => t(`catalog.tag.${tag}`)),
  ].filter(Boolean))].join(' · ');
  const source = template.source
    ? `<p class="muted small">${esc(t('catalog.source'))}: <a href="${esc(template.source)}"
         target="_blank" rel="noopener noreferrer">${esc(template.source)}</a></p>`
    : '';
  const hasSNMP = template.checks.some((check) => check.type === 'snmp');
  catalogChecks = template.checks.slice();
  const fields = catalogCredentialFields.map((f) => `
    <div class="option-slot" data-option-key="${esc(f.key)}">${optionField(f, { version: '2c', ...catalogSNMP })}</div>`).join('');
  const credential = template.credential ? `
    <section class="catalog-credentials">
      <h3>${esc(t('catalog.credentials'))}</h3>
      <label class="field"><span>${esc(t(template.credential.label_key))}
        ${template.credential.help_key ? helpButton(template.credential.help_key) : ''}</span>
        <input id="catalog-credential" type="${template.credential.secret ? 'password' : 'text'}"
               value="${esc(catalogToken)}" autocomplete="off" spellcheck="false"></label>
    </section>` : '';
  const snmp = hasSNMP ? `
    <section class="catalog-credentials">
      <h3>${esc(t('catalog.credentials'))}</h3>
      <div id="catalog-options">${fields}</div>
    </section>` : '';
  $('#catalog-body').innerHTML = `
    <button type="button" class="btn btn-small catalog-back" data-catalog-back>← ${esc(t('catalog.back'))}</button>
    <div class="template-detail-head">
      <span class="template-icon">${iconUI.iconMarkup(template.icon, { size: 26 })}</span>
      <div>
        <h3>${esc(name)}</h3>
        <p class="muted">${esc(t(template.description_key))}</p>
        <p class="muted small">${esc(meta)}</p>
        ${source}
      </div>
    </div>
    ${hasSNMP ? `<p class="muted small">${esc(t('catalog.templateNote'))}</p>` : ''}
    <div class="grid-2">
      <label class="field"><span>${esc(t('catalog.deviceName'))}</span>
        <input id="catalog-name" type="text" value="${esc(name)}" autocomplete="off"></label>
      <label class="field"><span>${esc(t('catalog.address'))}</span>
        <input id="catalog-target" type="text" value="${esc(deviceTarget)}" placeholder="192.168.1.2" autocomplete="off" spellcheck="false"></label>
    </div>
    <label class="field"><span>${esc(t('catalog.group'))}</span>
      <input id="catalog-group" type="text" value="${esc(deviceGroup)}" autocomplete="off">
      <small class="muted">${esc(t('catalog.groupHint'))}</small></label>
    <fieldset class="field catalog-checks" id="catalog-checks">
      <legend id="catalog-checks-legend">${esc(t('catalog.checks', { count: catalogChecks.length }))}</legend>
    </fieldset>
    <p class="muted small" id="catalog-discovery-notes"></p>
    ${credential}
    ${snmp}
    <section class="catalog-device-check">
      <button type="button" class="btn" id="catalog-check-device">${esc(t('catalog.checkDevice'))}</button>
      <p class="muted small" id="catalog-device-status">${esc(t(hasSNMP ? 'catalog.deviceHint' : 'catalog.deviceHintPlain'))}</p>
    </section>`;
  if (hasSNMP) syncConditionalOptions(catalogCredentialFields, $('#catalog-options'));
  renderCatalogChecks();
  updateCatalogAdd();
  $('#catalog-add').hidden = false;
  $('#catalog-error').textContent = '';
  $('#catalog-name')?.focus();
}

/** checkTemplateDevice makes one real SNMP request with the form's credentials. */
async function checkTemplateDevice() {
  if (!catalogDetail) return;
  const target = $('#catalog-target').value.trim();
  if (!target) {
    $('#catalog-error').textContent = t('catalog.missing', { field: t('catalog.address') });
    return;
  }
  const button = $('#catalog-check-device');
  const status = $('#catalog-device-status');
  button.disabled = true;
  button.textContent = t('catalog.checking');
  $('#catalog-error').textContent = '';
  const hasSNMP = catalogDetail.checks.some((check) => check.type === 'snmp');
  let options = {};
  if (hasSNMP) {
    options = readOptionValues($('#catalog-options'), catalogCredentialFields);
  } else if (catalogDetail.credential) {
    options[catalogDetail.credential.key] = $('#catalog-credential').value.trim();
  }
  try {
    const data = await api(
      `/api/sensor-templates/${encodeURIComponent(catalogDetail.id)}/check`,
      { method: 'POST', body: { target, options } });
    const device = data.device?.sys_descr || data.device?.sys_object_id || target;
    status.textContent = t('catalog.deviceOk', { device });
    if (catalogDetail.discover) {
      try {
        const found = await api(
          `/api/sensor-templates/${encodeURIComponent(catalogDetail.id)}/discover`,
          { method: 'POST', body: { target, options } });
        const discovered = found.checks || [];
        if (discovered.length) {
          catalogChecks = [...catalogDetail.checks, ...discovered];
          renderCatalogChecks();
          status.textContent += ' · ' + t('catalog.discovered', { count: discovered.length });
        }
        if (found.notes?.length) {
          $('#catalog-discovery-notes').textContent =
            t('catalog.discoveryNotes', { notes: found.notes.join('; ') });
        }
      } catch (err) {
        $('#catalog-discovery-notes').textContent = err.message;
      }
    }
  } catch (err) {
    status.textContent = t('catalog.deviceHint');
    $('#catalog-error').textContent = err.message;
  } finally {
    button.disabled = false;
    button.textContent = t('catalog.checkDevice');
  }
}

/** updateCatalogAdd says how many of the template's checks are ticked. */
function updateCatalogAdd() {
  if (!catalogDetail) return;
  const count = $$('#catalog-body [data-catalog-check]:checked').length;
  const add = $('#catalog-add');
  add.textContent = t('catalog.apply', { count });
  add.disabled = count === 0;
}

/** applyCatalogTemplate creates the ticked sensors in one request. */
async function applyCatalogTemplate() {
  if (!catalogDetail) return;
  const error = $('#catalog-error');
  const name = $('#catalog-name').value.trim();
  const target = $('#catalog-target').value.trim();
  const group = $('#catalog-group').value.trim();
  if (!name || !target) {
    error.textContent = t('catalog.missing', { field: !name ? t('catalog.deviceName') : t('catalog.address') });
    return;
  }
  const checks = catalogChecks.filter((check) =>
    $(`#catalog-body [data-catalog-check="${check.key}"]`)?.checked);
  if (!checks.length) {
    error.textContent = t('catalog.noneSelected');
    return;
  }
  const hasSNMP = catalogDetail.checks.some((check) => check.type === 'snmp');
  const credentials = hasSNMP
    ? readOptionValues($('#catalog-options'), catalogCredentialFields)
    : {};
  const credentialValue = catalogDetail.credential
    ? $('#catalog-credential').value.trim()
    : '';
  if (catalogDetail.credential && !credentialValue) {
    error.textContent = t('catalog.missing', { field: t(catalogDetail.credential.label_key) });
    return;
  }
  const sensors = checks.map((check) => {
    const options = { ...(check.options || {}) };
    if (check.type === 'snmp') Object.assign(options, credentials);
    if (catalogDetail.credential && check.type === 'http' && credentialValue) {
      options[catalogDetail.credential.key] = credentialValue;
    }
    return {
      name: `${name} · ${check.label || t(check.label_key)}`,
      type: check.type,
      target: templateTarget(check.target, target),
      interval: check.interval || 60,
      timeout: 10,
      retries: 1,
      enabled: true,
      group,
      icon: check.icon || catalogDetail.icon,
      options,
    };
  });
  try {
    await api('/api/sensors/bulk', { method: 'POST', body: { sensors } });
    closeCatalog();
    $('#modal').close();
    toast(t('catalog.added', { count: sensors.length }));
    await refresh({ background: true });
  } catch (err) {
    error.textContent = err.message;
  }
}

// One delegated listener for the catalogue: tabs, template cards, the back link,
// the individual type tiles and the Add button. The window's body is rebuilt on
// every view change, so listeners on its children would be lost with them.
document.addEventListener('click', (event) => {
  if (!event.target.closest('#modal-catalog')) return;

  if (event.target.closest('[data-device-reset]')) {
    catalogDevice = { name: '', target: '', group: '' };
    catalogSNMP = {};
    catalogToken = '';
    setCatalogTab('templates');
    return;
  }
  if (event.target.closest('[data-filter-toggle]')) {
    catalogFilterOpen = !catalogFilterOpen;
    syncCatalogFilterUI();
    return;
  }
  if (event.target.closest('[data-clear-vendor]')) {
    catalogFilter.vendor = '';
    renderTemplateGrid();
    return;
  }
  if (event.target.closest('[data-clear-system]')) {
    catalogFilter.system = '';
    renderTemplateGrid();
    return;
  }
  const clearTag = event.target.closest('[data-clear-tag]');
  if (clearTag) {
    catalogFilter.tags.delete(clearTag.dataset.clearTag);
    renderTemplateGrid();
    return;
  }
  if (event.target.closest('[data-clear-all]')) {
    catalogFilter.vendor = '';
    catalogFilter.system = '';
    catalogFilter.tags.clear();
    renderTemplateGrid();
    return;
  }
  const vendor = event.target.closest('[data-filter-vendor]');
  if (vendor) {
    const value = vendor.dataset.filterVendor;
    catalogFilter.vendor = catalogFilter.vendor === value ? '' : value;
    renderTemplateGrid();
    return;
  }
  const system = event.target.closest('[data-filter-system]');
  if (system) {
    const value = system.dataset.filterSystem;
    catalogFilter.system = catalogFilter.system === value ? '' : value;
    renderTemplateGrid();
    return;
  }
  const tag = event.target.closest('[data-filter-tag]');
  if (tag) {
    const value = tag.dataset.filterTag;
    if (catalogFilter.tags.has(value)) catalogFilter.tags.delete(value);
    else catalogFilter.tags.add(value);
    renderTemplateGrid();
    return;
  }
  if (event.target.closest('#catalog-check-device')) {
    checkTemplateDevice();
    return;
  }

  const tab = event.target.closest('[data-catalog-tab]');
  if (tab) {
    setCatalogTab(tab.dataset.catalogTab);
    return;
  }
  if (event.target.closest('[data-template-sort]')) {
    catalogTemplates = sortTemplates(catalogTemplates, '');
    renderTemplateGrid();
    persistUI('template_order', '');
    return;
  }
  const card = event.target.closest('[data-template-id]');
  if (card) {
    if (templateDragJustHappened) {
      templateDragJustHappened = false;
      return;
    }
    const template = (catalogTemplates || []).find((entry) => entry.id === card.dataset.templateId);
    if (template) openTemplateDetail(template);
    return;
  }
  if (event.target.closest('[data-catalog-back]')) {
    setCatalogTab('templates');
    return;
  }
  const tile = event.target.closest('#modal-catalog [data-sensor-type]');
  if (tile) {
    const type = tile.dataset.sensorType;
    if (catalogForm) {
      const form = catalogForm;
      applySensorType(form, type);
      closeCatalog();
      setTimeout(() => form.querySelector('[data-type-open]')?.focus(), 0);
      return;
    }
    const options = type === 'snmp'
      ? { ...catalogSNMP }
      : (type === 'http' && catalogToken ? { bearer_token: catalogToken } : {});
    closeCatalog();
    openSensorEditor(null, type, { ...catalogDevice, options });
    return;
  }
  if (event.target.closest('#catalog-add')) applyCatalogTemplate();
});

document.addEventListener('change', (event) => {
  if (event.target.closest('#catalog-body [data-catalog-check]')) updateCatalogAdd();
  if (event.target.closest('#catalog-options')) {
    syncConditionalOptions(catalogCredentialFields, $('#catalog-options'));
  }
});

document.addEventListener('input', (event) => {
  const query = event.target.closest('[data-template-query]');
  if (!query) return;
  catalogFilter.query = query.value;
  renderTemplateGrid();
});

$('#modal-catalog').addEventListener('close', () => {
  // A close event from an Escape can arrive after the same window has already
  // been opened again; clearing the form here would leave the reopened catalogue
  // with nothing to apply a type to.
  if ($('#modal-catalog').open) return;
  catalogForm = null;
  catalogDetail = null;
  catalogChecks = [];
});

// Template cards are arranged by dragging, the way group rows are. The whole
// order is written to the account's template_order preference, so it follows the
// person rather than the installation.
document.addEventListener('dragstart', (event) => {
  const card = event.target.closest('#modal-catalog .template-card');
  if (!card) return;
  draggedTemplate = card.dataset.templateId;
  card.classList.add('is-dragging');
  if (event.dataTransfer) event.dataTransfer.effectAllowed = 'move';
});
document.addEventListener('dragover', (event) => {
  const card = event.target.closest('#modal-catalog .template-card');
  if (!card || !draggedTemplate) return;
  event.preventDefault();
  card.classList.add('is-drop-target');
});
document.addEventListener('dragleave', (event) => {
  const card = event.target.closest('#modal-catalog .template-card');
  if (card) card.classList.remove('is-drop-target');
});
document.addEventListener('drop', (event) => {
  const card = event.target.closest('#modal-catalog .template-card');
  if (!card || !draggedTemplate) return;
  event.preventDefault();
  const targetId = card.dataset.templateId;
  const from = catalogTemplates.findIndex((template) => template.id === draggedTemplate);
  if (from >= 0 && targetId !== draggedTemplate) {
    const [moved] = catalogTemplates.splice(from, 1);
    const at = catalogTemplates.findIndex((template) => template.id === targetId);
    if (at >= 0) catalogTemplates.splice(at, 0, moved);
    renderTemplateGrid();
    persistUI('template_order', catalogTemplates.map((template) => template.id).join(','));
    templateDragJustHappened = true;
    setTimeout(() => { templateDragJustHappened = false; }, 100);
  }
  draggedTemplate = '';
  for (const el of document.querySelectorAll('.is-dragging, .is-drop-target')) {
    el.classList.remove('is-dragging', 'is-drop-target');
  }
});
document.addEventListener('dragend', () => {
  draggedTemplate = '';
  for (const el of document.querySelectorAll('.is-dragging, .is-drop-target')) {
    el.classList.remove('is-dragging', 'is-drop-target');
  }
});

// --- the network scan ------------------------------------------------------

/** openScanDialog draws the first step: which network, and SNMP if wanted. */
function openScanDialog() {
  scanHosts = [];
  scanNotes = [];
  scanPicked = new Map();
  scanFilter = { query: '', kinds: new Set(), checks: new Set() };
  scanCredentialFields = typeDef('snmp').fields.filter((f) => CATALOG_CREDENTIAL_KEYS.has(f.key));
  $('#scan-options').innerHTML = scanCredentialFields.map((f) => `
    <div class="option-slot" data-option-key="${esc(f.key)}">${optionField(f, { version: '2c' })}</div>`).join('');
  syncConditionalOptions(scanCredentialFields, $('#scan-options'));
  $('#scan-status').textContent = '';
  $('#scan-error').textContent = '';
  $('#scan-results').innerHTML = '';
  $('#scan-networks').innerHTML = '';
  $('#scan-start').textContent = t('scan.start');
  $('#scan-start').disabled = false;
  $('#scan-add').textContent = t('scan.add');
  $('#scan-add').disabled = true;
  $('#modal-scan').showModal();
  setTimeout(() => $('#scan-cidr')?.focus(), 0);
  loadScanNetworks();
}

/**
 * loadScanNetworks fills in the home network the server recognised. The
 * server never offers a Docker network; when it found nothing the field
 * stays as it was.
 */
async function loadScanNetworks() {
  try {
    const data = await api('/api/scan/networks');
    const networks = data.networks || [];
    const input = $('#scan-cidr');
    if (networks.length && input && !input.value.trim()) input.value = networks[0].cidr;
    $('#scan-networks').innerHTML = networks.map((n) => `<button type="button" class="chip${input?.value === n.cidr ? ' active' : ''}"
        data-scan-network="${esc(n.cidr)}" title="${esc(t(`scan.source.${n.source}`))}">${esc(n.cidr)}
        <span class="muted">${esc(t(`scan.source.${n.source}`))}</span></button>`).join('');
  } catch {
    // A guess is a convenience; the field still takes a typed network.
  }
}

/** runScan asks the server to look at the range, then opens the second step. */
async function runScan() {
  const cidr = $('#scan-cidr').value.trim();
  if (!cidr) {
    $('#scan-error').textContent = t('catalog.missing', { field: t('scan.network') });
    return;
  }
  const button = $('#scan-start');
  button.disabled = true;
  button.textContent = t('scan.scanning');
  $('#scan-error').textContent = '';
  $('#scan-status').textContent = t('scan.wait');
  try {
    const snmp = readOptionValues($('#scan-options'), scanCredentialFields);
    $('#scan-status').textContent = '';
    showScanProgress(null);
    const data = await streamScan({ cidr, snmp, deep: $('#scan-deep').checked }, showScanProgress);
    scanHosts = data.hosts || [];
    scanNotes = data.notes || [];
    if (!scanHosts.length) {
      $('#scan-status').textContent = t('scan.none');
      return;
    }
    $('#scan-status').textContent = '';
    scanPicked = new Map();
    scanHosts.forEach((host, hi) => (host.suggestions || []).forEach((s, si) => scanPicked.set(`${hi}:${si}`, !s.off)));
    scanFilter = { query: '', kinds: new Set(), checks: new Set() };
    $('#scan-search').value = '';
    $('#modal-scan').close();
    $('#modal-scan-results').showModal();
    renderScanResults();
    // Logos from the online catalogue arrive after the list: the list does
    // not wait for the internet.
    scanLookupIcons().then((any) => { if (any && $('#modal-scan-results').open) renderScanResults(); });
  } catch (err) {
    $('#scan-error').textContent = err.message;
    $('#scan-status').textContent = '';
  } finally {
    $('#scan-progress').hidden = true;
    button.disabled = false;
    button.textContent = t('scan.start');
  }
}

/**
 * streamScan runs the scan and hands each progress line to onProgress. The
 * daemon answers ?stream=1 with one JSON object per line: progress while it
 * dials, then the result or an error.
 */
async function streamScan(body, onProgress) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 120000);
  try {
    let res;
    try {
      res = await fetch('/api/scan?stream=1', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        signal: controller.signal,
      });
    } catch (err) {
      if (controller.signal.aborted) throw new Error(t('common.timeout'));
      throw err;
    }
    if (!res.ok || !res.body) {
      let message = `${res.status} ${res.statusText}`;
      try { message = (await res.json()).error || message; } catch { /* not JSON */ }
      throw new Error(message);
    }
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let result = null;
    const take = (line) => {
      if (!line.trim()) return;
      const msg = JSON.parse(line);
      if (msg.progress) onProgress(msg.progress);
      else if (msg.error) throw new Error(msg.error);
      else result = msg;
    };
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let nl;
      while ((nl = buffer.indexOf('\n')) >= 0) {
        take(buffer.slice(0, nl));
        buffer = buffer.slice(nl + 1);
      }
    }
    take(buffer);
    if (!result) throw new Error(t('scan.broken'));
    return result;
  } catch (err) {
    if (controller.signal.aborted) throw new Error(t('common.timeout'));
    throw err;
  } finally {
    clearTimeout(timer);
  }
}

let scanStarted = 0;

/**
 * showScanProgress draws the bar under the form: how many addresses are done,
 * how many devices answered, and a guess at the time left from the pace so
 * far. null starts a new scan.
 */
function showScanProgress(p) {
  const box = $('#scan-progress');
  const bar = $('#scan-progress-bar');
  const fill = $('#scan-progress-fill');
  if (p === null) {
    scanStarted = performance.now();
    box.hidden = false;
    box.classList.remove('is-finishing');
    fill.style.width = '0%';
    bar.setAttribute('aria-valuenow', '0');
    $('#scan-progress-count').textContent = t('scan.progressStart');
    $('#scan-progress-eta').textContent = '';
    return;
  }
  const pct = p.total ? Math.round((p.done / p.total) * 100) : 0;
  fill.style.width = `${pct}%`;
  bar.setAttribute('aria-valuenow', String(pct));
  if (p.stage === 'identify') {
    box.classList.add('is-finishing');
    $('#scan-progress-count').textContent = t('scan.progressIdentify', { found: p.found });
    $('#scan-progress-eta').textContent = '';
    return;
  }
  $('#scan-progress-count').textContent = t('scan.progressCount', { done: p.done, total: p.total, found: p.found });
  const elapsed = (performance.now() - scanStarted) / 1000;
  // The first few addresses say little about the pace: the ones that answer
  // come back at once, the silent ones only after their timeout.
  if (p.done >= Math.min(32, p.total) && p.done < p.total && elapsed > 1) {
    const left = Math.max(1, Math.round((elapsed / p.done) * (p.total - p.done)));
    $('#scan-progress-eta').textContent = t('scan.progressEta', { time: left < 60 ? `${left} s` : `${Math.ceil(left / 60)} min` });
  } else {
    $('#scan-progress-eta').textContent = '';
  }
}

/** scanLabel is a suggestion's label in the reader's language. */
function scanLabel(s) {
  return s.label || t(s.label_key, s.label_args || {});
}

/** scanHostName is what a found host is called: its name, its model, else its address. */
function scanHostName(host) {
  return host.name || host.model || host.ip;
}

/** SCAN_KIND_ICONS draws each kind of device the scan tells apart, in the order the filter lists them. */
const SCAN_KIND_ICONS = {
  router: 'builtin:router', network: 'builtin:switch', nas: 'builtin:nas', server: 'builtin:server',
  hypervisor: 'builtin:cpu', printer: 'builtin:printer', ups: 'builtin:battery', smarthome: 'builtin:bulb',
  media: 'builtin:monitor', computer: 'builtin:laptop', phone: 'builtin:phone', unknown: 'builtin:help',
};

/** SCAN_BRANDS are the logos that ship in assets/brands. */
const SCAN_BRANDS = new Set(['adguard','apc','audiobookshelf','bazarr','emby','esphome','frigate','gitea','grafana','home-assistant','homebridge','immich','influxdb','jellyfin','jellyseerr','kavita','lidarr','mikrotik','mos','mosquitto','navidrome','netdata','nextcloud','nginx-proxy-manager','node-red','octoprint','openmediavault','overseerr','paperless-ngx','pfsense','pi-hole','plex','portainer','prometheus','prowlarr','proxmox','qbittorrent','qnap','radarr','sabnzbd','seerr','shelly','sonarr','syncthing','synology','tasmota','tautulli','traefik','transmission','truenas','ubiquiti','unifi-protect','unifi','unraid','uptime-kuma','vaultwarden','zigbee2mqtt']);

/**
 * SCAN_BRAND_WORDS maps what a scan reads (a maker from the IEEE list, an
 * operating system, a page title) to a logo, where the words and the file
 * name differ. Anything else is tried as a file name itself.
 */
const SCAN_BRAND_WORDS = [
  [/\bdiskstation\b|\bsynology\b/i, 'synology'],
  [/\bqnap\b/i, 'qnap'],
  [/\bunifi protect\b/i, 'unifi-protect'],
  [/\bunifi\b/i, 'unifi'],
  [/\bubiquiti\b|\bairmax\b|\bedgemax\b|\bedgerouter\b/i, 'ubiquiti'],
  [/\bmikrotik\b|\brouterboard\b|\brouteros\b/i, 'mikrotik'],
  [/\bapc\b|american power conversion/i, 'apc'],
  [/\bproxmox\b/i, 'proxmox'],
  [/\btruenas\b|\bfreenas\b/i, 'truenas'],
  [/\bunraid\b/i, 'unraid'],
  [/\bopenmediavault\b/i, 'openmediavault'],
  [/\bpfsense\b/i, 'pfsense'],
  [/\bshelly\b|\ballterco\b/i, 'shelly'],
  [/\btasmota\b/i, 'tasmota'],
  [/\besphome\b/i, 'esphome'],
  [/\bhome ?assistant\b/i, 'home-assistant'],
  [/\bpi-?hole\b/i, 'pi-hole'],
  [/\bnginx proxy manager\b/i, 'nginx-proxy-manager'],
  [/\buptime kuma\b/i, 'uptime-kuma'],
  [/\bnode-?red\b/i, 'node-red'],
  [/\bpaperless\b/i, 'paperless-ngx'],
  [/\bmos\b/i, 'mos'],
];

/** scanBrand finds a logo for a piece of text, or ''. */
function scanBrand(text) {
  if (!text) return '';
  for (const [re, brand] of SCAN_BRAND_WORDS) if (re.test(text)) return `brand:${brand}`;
  const slug = String(text).toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
  return SCAN_BRANDS.has(slug) ? `brand:${slug}` : '';
}

/**
 * SCAN_ONLINE_WORDS maps what a scan reads to a name in the online catalogue
 * (Dashboard Icons), for makers and systems ProbeGlass ships no logo for.
 * Specific words come before general ones: a Debian box is "debian-linux",
 * not the penguin.
 */
const SCAN_ONLINE_WORDS = [
  [/fritz!?|\bavm\b/i, 'fritzbox'],
  [/\b(iphone|ipad|imac|macbook|homepod|apple)|\bmac[- ]?(mini|studio|pro)\b|apple-?tv/i, 'apple'],
  [/raspberry/i, 'raspberry-pi'],
  [/\bpikvm\b/i, 'pikvm'],
  [/\bsonos\b/i, 'sonos'],
  [/hewlett|\bhp\b/i, 'hp'],
  [/\bbrother\b/i, 'brother'],
  [/tp-?link/i, 'tp-link'],
  [/\bnetgear\b/i, 'netgear'],
  [/\basus/i, 'asus'],
  [/\bdell\b/i, 'dell'],
  [/\blenovo\b/i, 'lenovo'],
  [/\bhikvision\b/i, 'hikvision'],
  [/\breolink\b/i, 'reolink'],
  [/\bhomematic\b/i, 'homematic-ip'],
  [/\besxi\b|\bvmware\b/i, 'vmware-esxi'],
  [/\bxiaomi\b/i, 'xiaomi-global'],
  [/\btuya\b/i, 'tuya-smart-inc'],
  [/\bespressif\b/i, 'espressif'],
  [/\bdebian\b/i, 'debian-linux'],
  [/\bubuntu\b/i, 'ubuntu-linux'],
  [/\bwindows\b/i, 'windows-11'],
  [/\bgoogle\b/i, 'google'],
  [/\bmicrosoft\b/i, 'microsoft'],
];

/** scanOnline holds the catalogue names that were looked up and exist. */
let scanOnline = new Set();

/** scanOnlineNames are the catalogue names worth asking about for a text. */
function scanOnlineNames(text) {
  if (!text) return [];
  const out = [];
  for (const [re, name] of SCAN_ONLINE_WORDS) if (re.test(text)) out.push(name);
  const slug = String(text).toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
  if (slug && slug.length <= 40) out.push(slug);
  return out;
}

function scanHostTexts(host) {
  return [host.os, host.model, host.title, host.vendor, host.sys_descr, host.name];
}

/**
 * scanHostIcon is the symbol a found device gets: the logo of its system or
 * maker when one ships, else one from the online catalogue when it was found
 * there, otherwise a drawing of its kind (router, phone, …).
 */
function scanHostIcon(host) {
  const texts = scanHostTexts(host);
  for (const text of texts) {
    const brand = scanBrand(text);
    if (brand) return brand;
  }
  for (const text of texts) {
    const name = scanOnlineNames(text).find((n) => scanOnline.has(n));
    if (name) return `online:${name}`;
  }
  return SCAN_KIND_ICONS[host.kind] || SCAN_KIND_ICONS.unknown;
}

/** scanSuggestionIcon is a new sensor's symbol: its template's, its application's, else its device's. */
function scanSuggestionIcon(host, s) {
  if (s.icon) return s.icon;
  const brand = scanBrand(s.app);
  if (brand) return brand;
  const online = scanOnlineNames(s.app).find((n) => scanOnline.has(n));
  return online ? `online:${online}` : scanHostIcon(host);
}

/** scanIconMarkup draws a symbol, including one still in the online catalogue. */
function scanIconMarkup(ref, size) {
  if (ref.startsWith('online:')) {
    const name = ref.slice('online:'.length);
    // A light tile behind it: many catalogue logos are black and would
    // vanish on the dark theme.
    return `<span class="scan-online-icon"><img class="icon icon-image" src="/api/icons/preview/${encodeURIComponent(name)}" style="width:${size - 6}px;height:${size - 6}px" alt="" loading="lazy"></span>`;
  }
  return iconUI.iconMarkup(ref, { size }) || '';
}

/**
 * scanLookupIcons asks the online catalogue about every maker, system and
 * application the scan found that ProbeGlass has no logo for. Only exact
 * names count: a near miss would put the wrong company on a device. Without
 * a connection nothing changes and the kind symbols stay.
 */
async function scanLookupIcons() {
  const wanted = new Set();
  for (const host of scanHosts) {
    if (!scanHostTexts(host).some((text) => scanBrand(text))) {
      for (const text of scanHostTexts(host)) scanOnlineNames(text).forEach((n) => wanted.add(n));
    }
    for (const s of host.suggestions || []) {
      if (s.app && !s.icon && !scanBrand(s.app)) scanOnlineNames(s.app).forEach((n) => wanted.add(n));
    }
  }
  const found = new Set();
  const names = [...wanted].slice(0, 80);
  let offline = false;
  await Promise.all(names.map(async (name) => {
    if (offline) return;
    try {
      const data = await api(`/api/icons/search?q=${encodeURIComponent(name)}`);
      if (data.offline) { offline = true; return; }
      if ((data.results || []).some((r) => r.name === name)) found.add(name);
    } catch { /* one failed search costs one logo */ }
  }));
  scanOnline = found;
  return found.size > 0;
}

/**
 * scanImportIcons turns the online symbols of the sensors about to be created
 * into this installation's own uploads, each once, reusing one imported
 * before. A symbol that cannot be fetched falls back to the device's kind.
 */
async function scanImportIcons(sensors, fallbacks) {
  const needed = [...new Set(sensors.map((s) => s.icon).filter((i) => i.startsWith('online:')))];
  if (!needed.length) return;
  const refs = new Map();
  let existing = [];
  try { existing = (await api('/api/icons')).icons || []; } catch { /* import afresh */ }
  for (const ref of needed) {
    const name = ref.slice('online:'.length);
    const have = existing.find((ic) => ic.name === name);
    if (have) { refs.set(ref, `upload:${have.id}`); continue; }
    try {
      const ic = await api('/api/icons/import', { method: 'POST', body: { name } });
      refs.set(ref, `upload:${ic.id}`);
    } catch { /* fall back below */ }
  }
  sensors.forEach((sensor, i) => {
    if (sensor.icon.startsWith('online:')) sensor.icon = refs.get(sensor.icon) || fallbacks[i];
  });
}

/** SCAN_PORT_NAMES says what a port is for, so a list of numbers reads as services. */
const SCAN_PORT_NAMES = {
  22: 'SSH', 25: 'SMTP', 53: 'DNS', 445: 'SMB', 631: 'IPP', 1883: 'MQTT', 8086: 'InfluxDB',
};

/** SCAN_CHECKS are the kinds of check the filter can leave out, in its order. */
const SCAN_CHECKS = ['ping', 'web', 'cert', 'ssh', 'snmp', 'other'];

/** scanCheckKind sorts a suggestion into one of SCAN_CHECKS. */
function scanCheckKind(s) {
  if (s.type === 'ping') return 'ping';
  if (s.type === 'http' || s.type === 'redirect') return 'web';
  if (s.type === 'tls') return 'cert';
  if (s.type === 'ssh') return 'ssh';
  if (s.type === 'snmp') return 'snmp';
  return 'other';
}

/** scanPortApps names what runs on each port: a template the scan matched, else the page's title. */
function scanPortApps(host) {
  const apps = {};
  for (const [port, title] of Object.entries(host.apps || {})) apps[port] = title;
  for (const s of host.suggestions || []) {
    if (!s.template) continue;
    const m = /:(\d+)(\/|$)/.exec(s.target || '');
    if (m) apps[m[1]] = t(s.template);
  }
  return apps;
}

/** scanServices lists each open port with what it is: "Vaultwarden (8080)", "SSH", "HTTPS". */
function scanServices(host) {
  const apps = scanPortApps(host);
  return (host.ports || []).map((p) => {
    const proto = SCAN_PORT_NAMES[p] || (host.tls?.[p] ? 'HTTPS' : 'HTTP');
    if (apps[p]) return { port: p, text: `${apps[p]} (${p})`, app: apps[p], proto };
    if (SCAN_PORT_NAMES[p]) return { port: p, text: SCAN_PORT_NAMES[p], proto };
    if (p === 443 && host.tls?.[p]) return { port: p, text: 'HTTPS', proto };
    if (p === 80 && !host.tls?.[p]) return { port: p, text: 'HTTP', proto };
    return { port: p, text: `${proto} ${p}`, proto };
  });
}

/** scanOS is the host's operating system, or the TTL's hint at it. */
function scanOS(host) {
  if (host.os) return host.os;
  return host.os_hint ? t(`scan.osHint.${host.os_hint}`) : '';
}

/** scanProducts names the applications the scan's templates recognised on the host. */
function scanProducts(host) {
  return [...new Set((host.suggestions || []).map((s) => s.template).filter(Boolean))].map((key) => t(key));
}

/** scanHaystack is everything the search box looks through for one host. */
function scanHaystack(host) {
  return [
    host.name, host.ip, host.mac, host.vendor, host.model, host.title, host.dns_name, host.mdns_name,
    host.netbios_name, scanOS(host), t(`scan.kind.${host.kind || 'unknown'}`), ...scanServices(host).map((x) => x.text),
    ...scanProducts(host),
  ].filter(Boolean).join(' ').toLowerCase();
}

/** scanHostVisible applies the search and the device-type filter. */
function scanHostVisible(host) {
  if (scanFilter.kinds.has(host.kind || 'unknown')) return false;
  const words = scanFilter.query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = scanHaystack(host);
  return words.every((w) => hay.includes(w));
}

/** scanSuggestionVisible applies the check filter. */
function scanSuggestionVisible(s) {
  return !scanFilter.checks.has(scanCheckKind(s));
}

/** scanHostMarkup is one found device: what it is, how to recognise it, and its checks. */
function scanHostMarkup(host, hi) {
  const kind = host.kind || 'unknown';
  const icon = scanIconMarkup(scanHostIcon(host), 22);
  // A server running twenty applications is described by its first few; the
  // port table names the rest.
  const what = [...new Set([host.model, ...scanProducts(host)].filter(Boolean))];
  const description = what.length > 4 ? `${what.slice(0, 4).join(', ')} ${t('scan.more', { count: what.length - 4 })}` : what.join(', ');
  const mac = host.mac
    ? `${host.mac}${host.vendor ? ` (${host.vendor})` : host.random_mac ? ` (${t('scan.randomMac')})` : ''}`
    : '';
  const otherNames = [...new Set([host.mdns_name, host.netbios_name, host.dns_name]
    .filter((n) => n && n !== host.name && n.split('.')[0] !== host.name))];
  const facts = [
    [t('scan.fact.ip'), host.ip],
    [t('scan.fact.mac'), mac],
    [t('scan.fact.os'), scanOS(host)],
    [t('scan.fact.names'), otherNames.join(', ')],
    [t('scan.fact.web'), host.title && host.title !== host.model ? host.title : ''],
  ].filter(([, v]) => v);
  const services = scanServices(host);
  const visible = (host.suggestions || []).map((s, si) => ({ s, si })).filter(({ s }) => scanSuggestionVisible(s));
  const picked = visible.filter(({ si }) => scanPicked.get(`${hi}:${si}`)).length;
  const suggestions = visible.map(({ s, si }) => `<label class="catalog-check">
      <input type="checkbox" data-scan-host="${hi}" data-scan-suggestion="${si}"${scanPicked.get(`${hi}:${si}`) ? ' checked' : ''}>
      <span>${esc(scanLabel(s))}${s.template ? ` <span class="muted">(${esc(t(s.template))})</span>` : ''}</span>
      <small class="muted">${esc(t(`type.${s.type}`))}</small>
    </label>`).join('');
  const title = host.name || host.model || host.ip;
  return `<article class="scan-host" data-kind="${esc(kind)}">
    <div class="scan-host-head">
      <span class="scan-host-icon" aria-hidden="true">${icon}</span>
      <div class="scan-host-title">
        <b>${esc(title)}</b>
        <span class="muted small">${esc(t(`scan.kind.${kind}`))}${description && title !== description ? `: ${esc(description)}` : ''}</span>
      </div>
      ${visible.length ? `<label class="scan-host-all" title="${esc(t('scan.hostAll'))}">
        <input type="checkbox" data-scan-host-all="${hi}" aria-label="${esc(t('scan.hostAll'))}: ${esc(title)}"
          ${picked === visible.length ? ' checked' : ''} data-indeterminate="${picked > 0 && picked < visible.length ? '1' : ''}">
        <span class="small">${esc(t('scan.picked', { picked, count: visible.length }))}</span>
      </label>` : ''}
    </div>
    ${facts.length ? `<dl class="scan-facts">${facts.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join('')}</dl>` : ''}
    ${scanServicesMarkup(services)}
    ${host.reason ? `<p class="muted small">${esc(t(`scan.reason.${host.reason}`))}</p>` : ''}
    ${suggestions ? `<div class="scan-suggestions">${suggestions}</div>` : ''}
  </article>`;
}

/**
 * scanServicesMarkup shows a few services as pills; a server with many ports
 * gets a folded table of port, protocol and application instead.
 */
function scanServicesMarkup(services) {
  if (!services.length) return '';
  if (services.length <= 8) {
    return `<div class="scan-services">${services.map((x) => `<span class="pill">${esc(x.text)}</span>`).join('')}</div>`;
  }
  const named = services.filter((x) => x.app).length;
  return `<details class="scan-ports">
    <summary class="small">${esc(t('scan.portsTable', { count: services.length, named }))}</summary>
    <table class="scan-port-table">
      <thead><tr><th>${esc(t('scan.port'))}</th><th>${esc(t('scan.protocol'))}</th><th>${esc(t('scan.application'))}</th></tr></thead>
      <tbody>${services.map((x) => `<tr><td>${x.port}</td><td>${esc(x.proto)}</td><td>${esc(x.app || '')}</td></tr>`).join('')}</tbody>
    </table>
  </details>`;
}

/** renderScanFilters draws the device-type and check chips with their counts. */
function renderScanFilters() {
  const kinds = new Map();
  for (const host of scanHosts) kinds.set(host.kind || 'unknown', (kinds.get(host.kind || 'unknown') || 0) + 1);
  $('#scan-kinds').innerHTML = `<span class="scan-filter-label small muted">${esc(t('scan.filterKinds'))}</span>`
    + Object.keys(SCAN_KIND_ICONS).filter((k) => kinds.has(k)).map((k) => `<button type="button"
      class="chip${scanFilter.kinds.has(k) ? '' : ' active'}" data-scan-kind="${k}"
      aria-pressed="${scanFilter.kinds.has(k) ? 'false' : 'true'}">${esc(t(`scan.kindShort.${k}`))} <span class="chip-count">${kinds.get(k)}</span></button>`).join('');
  const checks = new Map();
  for (const host of scanHosts) {
    for (const s of host.suggestions || []) checks.set(scanCheckKind(s), (checks.get(scanCheckKind(s)) || 0) + 1);
  }
  $('#scan-checks').innerHTML = `<span class="scan-filter-label small muted">${esc(t('scan.filterChecks'))}</span>`
    + SCAN_CHECKS.filter((k) => checks.has(k)).map((k) => `<button type="button"
      class="chip${scanFilter.checks.has(k) ? '' : ' active'}" data-scan-check="${k}"
      aria-pressed="${scanFilter.checks.has(k) ? 'false' : 'true'}">${esc(t(`scan.checkKind.${k}`))}</button>`).join('');
}

/**
 * renderScanResults draws the devices in two lists: the ones worth a sensor,
 * with their usual checks ticked, and, folded away, the ones that come and go
 * or offer nothing to watch. The filters hide devices and checks; what is
 * hidden is also left out when the sensors are created.
 */
function renderScanResults() {
  const box = $('#scan-results');
  if (!box) return;
  const wasOpen = box.querySelector('.scan-rest')?.open;
  renderScanFilters();
  const shown = scanHosts.map((host, hi) => ({ host, hi })).filter(({ host }) => scanHostVisible(host));
  const worth = shown.filter(({ host }) => host.monitor);
  const rest = shown.filter(({ host }) => !host.monitor);
  const notes = scanNotes.map((key) => `<p class="scan-note small">${esc(t(key))}</p>`).join('');
  const restOpen = wasOpen || !worth.length || scanFilter.query;
  box.innerHTML = notes
    + (worth.length ? `<h3 class="scan-section">${esc(t('scan.worth', { count: worth.length }))}</h3>
      ${worth.map(({ host, hi }) => scanHostMarkup(host, hi)).join('')}` : '')
    + (rest.length ? `<details class="scan-rest"${restOpen ? ' open' : ''}>
      <summary>${esc(t('scan.rest', { count: rest.length }))}</summary>
      <p class="muted small">${esc(t('scan.restHint'))}</p>
      <div class="scan-results">${rest.map(({ host, hi }) => scanHostMarkup(host, hi)).join('')}</div>
    </details>` : '')
    + (!shown.length ? `<p class="muted">${esc(t('scan.noMatch'))}</p>` : '');
  for (const el of $$('[data-indeterminate="1"]', box)) el.indeterminate = true;
  updateScanAdd();
}

/** scanSelected lists the picked suggestions the filters leave visible. */
function scanSelected() {
  const out = [];
  scanHosts.forEach((host, hi) => {
    if (!scanHostVisible(host)) return;
    (host.suggestions || []).forEach((s, si) => {
      if (scanSuggestionVisible(s) && scanPicked.get(`${hi}:${si}`)) out.push({ host, suggestion: s });
    });
  });
  return out;
}

/** updateScanAdd turns the number of ticked suggestions into the footer button and the summary. */
function updateScanAdd() {
  const count = scanSelected().length;
  const button = $('#scan-add');
  button.disabled = count === 0;
  button.textContent = count ? `${t('scan.add')} (${count})` : t('scan.add');
  const shown = scanHosts.filter(scanHostVisible).length;
  $('#scan-summary').textContent = t('scan.summary', { shown, count: scanHosts.length, picked: count });
}

/** applyScan creates every ticked, visible suggestion in one request. */
async function applyScan() {
  const group = $('#scan-group').value.trim() || t('scan.groupDefault');
  // Names are unique on the server, and one application often answers on two
  // ports (80 and 443): a clash gets the port, then a number.
  const taken = new Set((state.sensors || []).map((x) => (x.name || '').toLowerCase()));
  const unique = (name, port) => {
    let candidate = name;
    if (taken.has(candidate.toLowerCase()) && port) candidate = `${name} · ${t('scan.port')} ${port}`;
    for (let n = 2; taken.has(candidate.toLowerCase()); n += 1) candidate = `${name} ${n}`;
    taken.add(candidate.toLowerCase());
    return candidate;
  };
  const picked = scanSelected();
  const fallbacks = picked.map(({ host }) => SCAN_KIND_ICONS[host.kind] || SCAN_KIND_ICONS.unknown);
  const sensors = picked.map(({ host, suggestion }) => {
    // A sensor is named after what it watches: the product a template
    // recognised, else the host's name, so a list of them reads without a
    // table of addresses at hand.
    const owner = suggestion.template ? t(suggestion.template) : scanHostName(host);
    const hostName = scanHostName(host);
    const name = suggestion.app
      ? (suggestion.app === hostName ? suggestion.app : `${suggestion.app} (${hostName})`)
      : `${owner} · ${scanLabel(suggestion)}`;
    return {
      name: unique(name, suggestion.label_args?.port),
      type: suggestion.type,
      target: suggestion.target,
      interval: suggestion.interval || 60,
      timeout: 10,
      retries: 1,
      enabled: true,
      group,
      icon: scanSuggestionIcon(host, suggestion),
      options: suggestion.options || {},
    };
  });
  if (!sensors.length) return;
  $('#scan-add-error').textContent = '';
  const button = $('#scan-add');
  button.disabled = true;
  try {
    await scanImportIcons(sensors, fallbacks);
    await api('/api/sensors/bulk', { method: 'POST', body: { sensors } });
    $('#modal-scan-results').close();
    closeCatalog();
    toast(t('catalog.added', { count: sensors.length }));
    await refresh({ background: true });
  } catch (err) {
    $('#scan-add-error').textContent = err.message;
    button.disabled = false;
  }
}

document.addEventListener('click', (event) => {
  const network = event.target.closest('[data-scan-network]');
  if (network) {
    $('#scan-cidr').value = network.dataset.scanNetwork;
    for (const chip of $$('[data-scan-network]')) chip.classList.toggle('active', chip === network);
    return;
  }
  const kind = event.target.closest('[data-scan-kind]');
  if (kind) {
    const k = kind.dataset.scanKind;
    if (scanFilter.kinds.has(k)) scanFilter.kinds.delete(k); else scanFilter.kinds.add(k);
    renderScanResults();
    return;
  }
  const check = event.target.closest('[data-scan-check]');
  if (check) {
    const k = check.dataset.scanCheck;
    if (scanFilter.checks.has(k)) scanFilter.checks.delete(k); else scanFilter.checks.add(k);
    renderScanResults();
    return;
  }
  const select = event.target.closest('[data-scan-select]');
  if (select) {
    const recommended = select.dataset.scanSelect === 'recommended';
    scanHosts.forEach((host, hi) => {
      if (!scanHostVisible(host)) return;
      (host.suggestions || []).forEach((s, si) => scanPicked.set(`${hi}:${si}`, recommended && !s.off));
    });
    renderScanResults();
    return;
  }
  if (event.target.closest('#scan-back')) {
    $('#modal-scan-results').close();
    $('#modal-scan').showModal();
  }
});
document.addEventListener('change', (event) => {
  const one = event.target.closest('#scan-results [data-scan-suggestion]');
  if (one) {
    scanPicked.set(`${one.dataset.scanHost}:${one.dataset.scanSuggestion}`, one.checked);
    renderScanResults();
    return;
  }
  const all = event.target.closest('#scan-results [data-scan-host-all]');
  if (all) {
    const hi = Number(all.dataset.scanHostAll);
    (scanHosts[hi]?.suggestions || []).forEach((s, si) => {
      if (scanSuggestionVisible(s)) scanPicked.set(`${hi}:${si}`, all.checked);
    });
    renderScanResults();
  }
});
document.addEventListener('input', (event) => {
  if (event.target.matches('#scan-search')) {
    scanFilter.query = event.target.value;
    renderScanResults();
  }
});
document.addEventListener('keydown', (event) => {
  if (event.key === 'Enter' && event.target.matches('#scan-cidr')) {
    event.preventDefault();
    runScan();
  }
});

document.addEventListener('click', (event) => {
  if (event.target.closest('#scan-start')) {
    runScan();
    return;
  }
  if (event.target.closest('#scan-add')) {
    applyScan();
    return;
  }
  if (event.target.closest('#status-sensors-apply')) {
    applyStatusSensors();
    return;
  }
  const assignAll = event.target.closest('[data-assign-all]');
  if (assignAll) {
    const on = assignAll.dataset.assignAll === '1';
    // What the filter shows, like every other "all" beside a search box.
    for (const group of $$('#status-sensors-pick [data-status-group]')) {
      if (group.hidden) continue;
      for (const box of $$('input[data-assign-sensor]', group)) {
        if (box.closest('.status-pick').hidden) continue;
        box.checked = on;
      }
    }
    syncStatusAssignCount();
  }
});
document.addEventListener('change', (event) => {
  if (event.target.closest('#scan-options')) {
    syncConditionalOptions(scanCredentialFields, $('#scan-options'));
  }
  if (event.target.closest('#status-sensors-pick [data-assign-sensor]')) syncStatusAssignCount();
  if (event.target.matches('#status-sensors-pick [data-assign-group]')) {
    const group = event.target.closest('[data-status-group]');
    for (const box of $$('input[data-assign-sensor]', group)) box.checked = event.target.checked;
    syncStatusAssignCount();
  }
});
document.addEventListener('input', (event) => {
  if (event.target.id === 'status-sensors-search') filterStatusAssign(event.target.value);
});

// --- the site and dependency choosers ---------------------------------------

const pickFieldOf = (node) => node.closest('[data-pick-field]');
const pickValueOf = (field) => field?.querySelector('input[type="hidden"]')?.value || '';

/** setPickValue writes a choice into the site or dependency picker. */
function setPickValue(field, value) {
  if (!field) return;
  const input = field.querySelector('input[type="hidden"]');
  if (input) input.value = value;

  const label = field.querySelector('[data-pick-label]');
  const icon = field.querySelector('[data-pick-icon]');
  const status = field.querySelector('[data-pick-status]');
  if (field.dataset.pickField === 'site') {
    const site = (state.sites || []).find((s) => s.name === value);
    if (label) label.textContent = value || t('sites.none');
    if (icon) icon.innerHTML = value ? iconUI.iconMarkup(siteIcon(site), { size: 18 }) : '';
  } else if (field.dataset.pickField === 'group') {
    const settings = iconUI.groupOf(state.groups, value);
    if (label) label.textContent = value || t('sensor.groupNone');
    if (icon) {
      icon.innerHTML = value
        ? ((settings && iconUI.groupIcon(settings, 18)) || iconUI.iconMarkup('builtin:tag', { size: 18 }))
        : '';
    }
  } else {
    const sensor = (state.sensors || []).find((c) => c.name === value);
    if (label) label.textContent = value || t('sensor.parentNone');
    if (icon) icon.innerHTML = value ? iconUI.iconMarkup(sensor?.icon || 'builtin:server', { size: 18 }) : '';
    if (status) status.innerHTML = value ? statusPill(sensor) : '';
  }
  for (const tile of field.querySelectorAll('[data-pick-value]')) {
    tile.classList.toggle('is-current', tile.dataset.pickValue === value);
  }
}

/** renderSitePanel redraws the place list after one was made from this form. */
function renderSitePanel(field) {
  const panel = field?.querySelector('.pick-panel');
  if (panel) panel.innerHTML = sitePanelMarkup(pickValueOf(field));
}

/** renderGroupPanel redraws the group list after one was made from this form. */
function renderGroupPanel(field) {
  const panel = field?.querySelector('.pick-panel');
  if (panel) panel.innerHTML = groupPanelMarkup(pickValueOf(field));
}

/** renderTagPanel redraws the tag list after one was made from this form. */
function renderTagPanel(field) {
  const panel = field?.querySelector('.pick-panel');
  if (panel) panel.innerHTML = tagPanelMarkup(tagSelectedNames(field));
}

/** openPickPanel shows one picker, closes any other and focuses its search. */
function openPickPanel(field) {
  const panel = field.querySelector('.pick-panel');
  if (!panel || !panel.hidden) return;
  closePickPanels(field);
  closeTypePanels(null);
  const query = panel.querySelector('[data-pick-query]');
  if (query) {
    query.value = '';
    filterPickTiles(field, '');
  }
  panel.hidden = false;
  field.querySelector('[data-pick-open]')?.setAttribute('aria-expanded', 'true');
  query?.focus();
  placePanel(field, panel);
}

/** closePickPanel hides one picker. */
function closePickPanel(field) {
  const panel = field?.querySelector('.pick-panel');
  if (!panel || panel.hidden) return;
  panel.hidden = true;
  clearPanelPlacement(panel);
  field.querySelector('[data-pick-open]')?.setAttribute('aria-expanded', 'false');
}

/** closePickPanels closes every picker but one, since only one may be open. */
function closePickPanels(except) {
  for (const field of document.querySelectorAll('[data-pick-field]')) {
    if (field !== except) closePickPanel(field);
  }
}

/** filterPickTiles narrows a picker to the entries matching its search box. */
function filterPickTiles(field, term) {
  const panel = field.querySelector('.pick-panel');
  if (!panel) return;
  const kind = field.dataset.pickField;
  const needle = term.trim().toLowerCase();
  let visible = 0;
  for (const tile of panel.querySelectorAll('[data-pick-value]')) {
    const empty = tile.dataset.pickValue === '';
    const haystack = `${tile.dataset.pickValue} ${tile.textContent}`.toLowerCase();
    // A search hides the "none" choice: somebody typing a name is not looking
    // for "No site" or "Nothing", and it would otherwise be the first match for
    // a term it happens to contain.
    const show = !needle || (!empty && haystack.includes(needle));
    tile.hidden = !show;
    if (show) visible++;
  }
  for (const group of panel.querySelectorAll('[data-pick-group]')) {
    group.hidden = ![...group.querySelectorAll('[data-pick-value]')].some((tile) => !tile.hidden);
  }

  const note = panel.querySelector('[data-pick-note]');
  if (note) {
    const key = { site: 'sensor.siteNoMatch', group: 'sensor.groupNoMatch', tags: 'tags.noMatch' }[kind]
      || 'sensor.parentNoMatch';
    note.hidden = visible !== 0;
    note.textContent = visible === 0 ? t(key, { query: term.trim() }) : '';
  }
}

/**
 * mountPickPanels wires the place and dependency pickers once, on the document.
 * They follow the type chooser's keyboard and focus rules: Enter picks the first
 * match and must not submit the form, Escape closes the panel and not the dialog,
 * and focus returns to the button one task later, after the keystroke is done.
 */
function mountPickPanels() {
  document.addEventListener('click', (event) => {
    const open = event.target.closest('[data-pick-open]');
    if (open) {
      const field = pickFieldOf(open);
      const panel = field?.querySelector('.pick-panel');
      if (panel && !panel.hidden) closePickPanel(field);
      else if (field) openPickPanel(field);
      return;
    }

    const freshGroup = event.target.closest('[data-pick-new-group]');
    if (freshGroup) {
      const field = pickFieldOf(freshGroup);
      closePickPanel(field);
      openLabelEditor('group', '', null, { creating: true, onSaved: (name) => {
        renderGroupPanel(field);
        setPickValue(field, name);
        const button = field?.querySelector('[data-pick-open]');
        if (button) setTimeout(() => button.focus(), 0);
      }});
      return;
    }

    const fresh = event.target.closest('[data-pick-new-site]');
    if (fresh) {
      const field = pickFieldOf(fresh);
      closePickPanel(field);
      openSiteFromSensor((name) => {
        renderSitePanel(field);
        setPickValue(field, name);
        const button = field?.querySelector('[data-pick-open]');
        if (button) setTimeout(() => button.focus(), 0);
      });
      return;
    }

    const clearTags = event.target.closest('[data-pick-clear]');
    if (clearTags) {
      setTagValue(pickFieldOf(clearTags), []);
      return;
    }

    const freshTag = event.target.closest('[data-pick-new-tag]');
    if (freshTag) {
      const field = pickFieldOf(freshTag);
      closePickPanel(field);
      openLabelEditor('tag', '', null, { creating: true, onSaved: (name) => {
        const names = new Set(tagSelectedNames(field));
        names.add(name);
        renderTagPanel(field);
        setTagValue(field, [...names]);
        const button = field?.querySelector('[data-pick-open]');
        if (button) setTimeout(() => button.focus(), 0);
      }});
      return;
    }

    const pick = event.target.closest('[data-pick-value]');
    if (pick) {
      const field = pickFieldOf(pick);
      if (field?.dataset.pickMulti === 'true') {
        const names = new Set(tagSelectedNames(field));
        const value = pick.dataset.pickValue;
        if (names.has(value)) names.delete(value);
        else names.add(value);
        setTagValue(field, [...names]);
        // A multi-select stays open: choosing one tag is rarely the whole answer.
        return;
      }
      setPickValue(field, pick.dataset.pickValue);
      closePickPanel(field);
      const button = field?.querySelector('[data-pick-open]');
      if (button) setTimeout(() => button.focus(), 0);
      return;
    }

    if (!event.target.closest('.pick-panel')) closePickPanels(null);
  });

  document.addEventListener('input', (event) => {
    const query = event.target.closest('[data-pick-query]');
    if (!query) return;
    const field = pickFieldOf(query);
    if (field) filterPickTiles(field, query.value);
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      const query = event.target.closest('[data-pick-query]');
      if (!query) return;
      event.preventDefault();
      const field = pickFieldOf(query);
      const term = query.value.trim();

      // In a multi-select Enter toggles the first match and leaves the panel open,
      // because the next thing somebody types is usually another tag.
      if (field?.dataset.pickMulti === 'true') {
        const first = field.querySelector('[data-pick-value]:not([hidden])');
        if (first) {
          const names = new Set(tagSelectedNames(field));
          const value = first.dataset.pickValue;
          if (names.has(value)) names.delete(value);
          else names.add(value);
          setTagValue(field, [...names]);
        }
        return;
      }

      let first = term
        ? [...field.querySelectorAll('[data-pick-value]:not([hidden])')]
          .find((tile) => tile.dataset.pickValue.toLowerCase() === term.toLowerCase())
        : null;
      first = first || field?.querySelector('[data-pick-value]:not([hidden])');
      if (!first) return;
      setPickValue(field, first.dataset.pickValue);
      closePickPanel(field);
      const button = field?.querySelector('[data-pick-open]');
      if (button) setTimeout(() => button.focus(), 0);
      return;
    }
    if (event.key !== 'Escape') return;
    const panel = document.querySelector('.pick-panel:not([hidden])');
    if (!panel) return;
    event.preventDefault();
    const field = panel.closest('[data-pick-field]');
    closePickPanel(field);
    field?.querySelector('[data-pick-open]')?.focus();
  });
}

// --- panel placement ---------------------------------------------------------

// A panel is fixed to the viewport rather than absolute inside the dialog. An
// absolute panel that grows past the dialog is part of the dialog's scrollable
// area, so a long dependency list added a scrollbar to the form and a wide one
// added a horizontal bar. Fixed positioning does not, and the coordinates below
// keep the panel inside the window.
const PANEL_MARGIN = 8;
const PANEL_GAP = 6;

/** placePanel anchors an open panel to its button, clamped to the window. */
function placePanel(field, panel) {
  const button = field.querySelector('[data-type-open], [data-pick-open]');
  if (!button) return;
  const rect = button.getBoundingClientRect();
  // The type chooser is 560 px wide and opens leftwards from its right column;
  // the place, dependency and group pickers are 420 px and open rightwards.
  const wanted = panel.classList.contains('pick-panel') ? 420 : 560;
  const width = Math.min(wanted, window.innerWidth - PANEL_MARGIN * 2);
  const alignRight = !panel.classList.contains('pick-panel');
  let left = alignRight ? rect.right - width : rect.left;
  left = Math.max(PANEL_MARGIN, Math.min(left, window.innerWidth - width - PANEL_MARGIN));

  const below = window.innerHeight - rect.bottom - PANEL_GAP - PANEL_MARGIN;
  const above = rect.top - PANEL_GAP - PANEL_MARGIN;
  const useBelow = below >= 220 || below >= above;
  const available = Math.max(useBelow ? below : above, 160);

  panel.style.position = 'fixed';
  panel.style.width = `${width}px`;
  panel.style.left = `${left}px`;
  panel.style.right = 'auto';
  panel.style.top = useBelow ? `${rect.bottom + PANEL_GAP}px` : 'auto';
  panel.style.bottom = useBelow ? 'auto' : `${window.innerHeight - rect.top + PANEL_GAP}px`;
  panel.style.maxHeight = `${available}px`;
}

/** clearPanelPlacement hands the panel back to the stylesheet. */
function clearPanelPlacement(panel) {
  for (const prop of ['position', 'width', 'left', 'right', 'top', 'bottom', 'maxHeight']) {
    panel.style[prop] = '';
  }
}

/** repositionPanels follows the button after a resize or a scroll of the dialog. */
function repositionPanels() {
  for (const panel of document.querySelectorAll('.type-panel:not([hidden]), .pick-panel:not([hidden])')) {
    const field = panel.closest('[data-type-field], [data-pick-field]');
    if (field) placePanel(field, panel);
  }
}

/** mountPanelPlacement keeps open panels anchored while the window moves. */
function mountPanelPlacement() {
  window.addEventListener('resize', repositionPanels);
  // Only the dialog's own scroll moves the button. A scroll inside the panel must
  // not reposition it, and the event would otherwise arrive here from the panel too.
  document.addEventListener('scroll', (event) => {
    if (event.target && event.target.id === 'modal') repositionPanels();
  }, true);
}

function sensorFormMarkup(sensor) {
  const isNew = !sensor;
  const def = typeDef(sensor?.type || 'http');
  const channels = state.channels.map((c) => {
    const selected = (sensor?.channel_ids || []).includes(c.id);
    return `<label class="sensor-row"><input type="checkbox" name="channel" value="${c.id}"${selected ? ' checked' : ''}>
      <span>${esc(c.name)} <small class="muted">${esc(c.type)}</small></span></label>`;
  }).join('');
  const escalationChannels = state.channels.map((c) => {
    const selected = (sensor?.escalate_channel_ids || []).includes(c.id);
    return `<label class="sensor-row"><input type="checkbox" name="escalate_channel" value="${c.id}"${selected ? ' checked' : ''}>
      <span>${esc(c.name)} <small class="muted">${esc(c.type)}</small></span></label>`;
  }).join('');

  // The name row: the symbol first, then the name. The symbol is a button and not
  // part of the label, because a label forwards its click to the first labelable
  // thing inside it — the button — and then pressing "Name" would open the picker.
  // The label is tied to the input with `for` instead, which is what it was for.
  return `
    <div class="grid-2">
      <div class="field-row">
        <label for="sensor-name">${withHelp(t('sensor.name'), 'help.sensor.name')}</label>
        <div class="field-row-input">
          ${iconUI.iconFieldMarkup(sensor?.icon || '', { compact: true })}
          <input id="sensor-name" name="name" type="text" required value="${esc(sensor?.name || '')}" autocomplete="off">
        </div>
      </div>
      ${sensorTypeFieldMarkup(def)}
    </div>

    <label class="field"><span id="target-label">${withHelp(t(def.targetLabelKey), 'help.sensor.target')}</span>
      <input name="target" type="text" required value="${esc(sensor?.target || '')}" placeholder="${esc(def.placeholder)}" autocomplete="off"></label>

    <div class="grid-3">
      <label class="field"><span>${withHelp(t('sensor.interval'), 'help.sensor.interval')}</span>
        <input name="interval" type="number" min="5" max="86400" value="${sensor?.interval || def.interval || 60}"></label>
      <label class="field"><span>${withHelp(t('sensor.timeout'), 'help.sensor.timeout')}</span>
        <input name="timeout" type="number" min="1" max="600" value="${sensor?.timeout || def.timeout || 10}"></label>
      <label class="field adv-hide"><span>${withHelp(t('sensor.retries'), 'help.sensor.retries')}</span>
        <input name="retries" type="number" min="1" max="10" value="${sensor?.retries || 1}"></label>
    </div>

    <div class="grid-3 adv-hide">
      ${groupFieldMarkup(sensor?.group || '')}
      ${siteFieldMarkup(sensor?.site)}
      ${tagFieldMarkup(sensor?.tags || [])}
      ${parentFieldMarkup(sensor?.parent, sensor?.name)}
    </div>

    <label class="field adv-hide"><span>${withHelp(t('sensor.reminder'), 'help.sensor.reminder')}</span>
      <input name="reminder_every" type="number" min="0" value="${sensor?.reminder_every || 0}"></label>

    <details class="options${needsOptions(def) ? '' : ' adv-hide'}"${isNew || needsOptions(def) ? ' open' : ''}>
      <summary id="option-summary">${esc(t(def.labelKey))}</summary>
      <div id="option-fields" class="grid-2">${def.fields.map((f) => `
        <div class="option-slot" data-option-key="${esc(f.key)}">${optionField(f, sensor?.options)}</div>`).join('')}</div>
    </details>

    <fieldset class="channels-pick adv-hide">
      <legend>${withHelp(t('sensor.channels'), 'help.sensor.channels')}</legend>
      ${channels || emptyBlock(t('channels.emptyBody'))}
    </fieldset>

    <div class="grid-2 adv-hide">
      <label class="field"><span>${withHelp(t('sensor.escalateAfter'), 'help.sensor.escalateAfter')}</span>
        <input name="escalate_after" type="number" min="0" max="43200"
               value="${Math.round((sensor?.escalate_after || 0) / 60)}"></label>
      <fieldset class="channels-pick">
        <legend>${withHelp(t('sensor.escalateChannels'), 'help.sensor.escalateChannels')}</legend>
        ${escalationChannels || emptyBlock(t('channels.emptyBody'))}
      </fieldset>
    </div>

    <label class="sensor-row"><input type="checkbox" name="enabled"${sensor?.enabled === false ? '' : ' checked'}>
      <span>${withHelp(t('sensor.enabled'), 'help.sensor.enabled')}</span></label>`;
}

async function openSensorEditor(existing = null, presetType = null, prefill = null) {
  await loadChannels(existing === null);
  // The tag field draws the symbols and colours from the tag settings, and the
  // picker offers "New tag…"; both need the list before the form is built.
  await loadTags();
  const isNew = existing === null;
  const form = $('#modal-form');
  const draft = existing || (presetType ? { type: presetType, options: prefill?.options || {} } : null);

  modal.open({
    title: isNew ? t('sensor.new') : t('sensor.edit'),
    body: sensorFormMarkup(draft),
    mode: 'sensor',
    id: existing ? existing.id : '',
    showTest: true,
  });

  form.dataset.lastType = presetType || existing?.type || 'http';
  if (prefill) {
    if (prefill.name) form.elements.name.value = prefill.name;
    if (prefill.target && form.elements.target) form.elements.target.value = prefill.target;
    if (prefill.group && form.elements.group) form.elements.group.value = prefill.group;
  }
  syncConditionalOptions(typeDef(form.dataset.lastType).fields);
  // The tiles call applySensorType directly; the hidden input keeps a change
  // from a script — or from a test — working the way the old select did.
  const typeInput = $('#sensor-type');
  typeInput.addEventListener('change', () => applySensorType(form, typeInput.value));

  if (!isNew && !existing.managed) {
    modal.danger(t('sensor.delete'), () => deleteSensor(existing));
  }
}

function readSensorForm(form) {
  const def = typeDef(form.elements.type.value);
  return {
    name: form.elements.name.value.trim(),
    type: form.elements.type.value,
    target: form.elements.target.value.trim(),
    interval: Number(form.elements.interval.value) || 60,
    timeout: Number(form.elements.timeout.value) || 10,
    retries: Number(form.elements.retries.value) || 1,
    enabled: form.elements.enabled.checked,
    group: form.elements.group.value.trim(),
    parent: form.elements.parent.value,
    site: form.elements.site.value,
    icon: iconUI.readIconField(form),
    tags: form.elements.tags.value.split(',').map((v) => v.trim()).filter(Boolean),
    reminder_every: Number(form.elements.reminder_every.value) || 0,
    escalate_after: (Number(form.elements.escalate_after.value) || 0) * 60,
    options: readOptions(form, def),
    channel_ids: $$('input[name="channel"]:checked', form).map((el) => Number(el.value)),
    escalate_channel_ids: $$('input[name="escalate_channel"]:checked', form).map((el) => Number(el.value)),
  };
}

/**
 * openSiteFromSensor opens the site editor over the sensor form.
 *
 * Creating a sensor is often the moment somebody first knows where it stands, so
 * the place picker carries an entry that makes one, rather than sending them to
 * Settings and back — a trip that loses the half-filled form. What answers is the
 * site editor itself, the same window Settings → Sites opens: one dialog makes
 * places, and a second set of fields with its own names and no coordinates would
 * be a copy to keep in step forever.
 *
 * The sensor form is not saved and not rebuilt; it stays behind the window with
 * everything in it, which is the whole reason the site editor is its own dialog.
 * Choosing "New site…" does not touch the field: when the place is made its name
 * is put straight into the picker, and when the window is dismissed the picker
 * still holds whatever it held before.
 *
 * The place is made when this window is saved, not when the sensor is. Abandoning
 * the sensor afterwards therefore leaves the place standing — the one thing this
 * arrangement gives up, and it is worth saying out loud rather than discovering.
 */
function openSiteFromSensor(onSaved) {
  openSiteDialog(null, {
    hint: t('sites.fromSensorHint'),
    onSaved: (name) => {
      // Re-read rather than append: the list is the server's, and the tree behind
      // the window wants to know about it too. The picker is then drawn from that
      // list again, because it was drawn when the form opened and the place was
      // made after that — without the redraw the entry is not there to choose.
      loadSites(true).then(() => onSaved(name));
    },
  });
}

async function saveSensor(payload, id) {
  const saved = id
    ? await api(`/api/sensors/${id}`, { method: 'PUT', body: payload })
    : await api('/api/sensors', { method: 'POST', body: payload });
  await refresh({ background: true });
  return saved;
}

$('#new-sensor').addEventListener('click', () => openSensorCatalog(null));
document.addEventListener('click', (event) => {
  if (event.target.closest('[data-action="new-sensor"]')) openSensorCatalog(null);
});

// Modal plumbing: one form, several modes.
//
// The modes users.js owns are listed rather than probed for, so that the sensor
// path — the one that runs when nothing else matches — cannot quietly swallow a
// typo in a mode name. The site editor is not among them: it has a dialog and a
// form of its own, and its submit handler is below.
const USER_MODES = new Set(['user', 'user-password', 'totp', 'totp-off', 'totp-codes', 'recovery']);

/**
 * fieldError says what is wrong with one field, at that field, and takes the
 * reader there: the form is taller than the window, and the field can be out of
 * sight when Save is pressed. It goes as soon as the field is changed.
 */
function fieldError(input, message) {
  input.closest('.field, .field-row').querySelector('.field-error')?.remove();
  const note = document.createElement('p');
  note.className = 'form-error field-error';
  note.id = `${input.name}-field-error`;
  note.setAttribute('role', 'alert');
  note.textContent = message;
  (input.closest('.field-row-input') || input).after(note);
  input.setAttribute('aria-invalid', 'true');
  input.setAttribute('aria-describedby', note.id);
  input.addEventListener('input', () => {
    note.remove();
    input.removeAttribute('aria-invalid');
    input.removeAttribute('aria-describedby');
  }, { once: true });
  input.focus({ preventScroll: true });
  input.scrollIntoView({ block: 'center' });
}

$('#modal-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.target;
  const error = $('#modal-error');
  error.textContent = '';
  error.classList.remove('is-ok');
  const save = $('#modal-save');
  save.disabled = true;
  try {
    const mode = form.dataset.mode;
    // Only the dialogs that own the submit button get closed by it. Enrolling a
    // second factor ends by putting the recovery codes on screen, and closing
    // here would take them away again in the same tick.
    let done = true;
    if (mode === 'ack') {
      await submitAck(form);
    } else if (mode === 'channel') {
      await submitChannel(form);
    } else if (USER_MODES.has(mode)) {
      done = await users.submit(mode, form);
    } else {
      const id = form.dataset.id ? Number(form.dataset.id) : 0;
      await saveSensor(readSensorForm(form), id);
      toast(t('common.saved'));
    }
    if (done) modal.close();
  } catch (err) {
    const name = form.elements.name;
    if (err.status === 409 && name && /already exists/.test(err.message)) {
      fieldError(name, t('common.nameTaken', { name: name.value.trim() }));
    } else {
      error.textContent = err.message;
    }
  } finally {
    save.disabled = false;
  }
});

// The site editor's own form, handled on its own dialog. It shares no error line
// and no save button with the dialog above it, which is the point of there being
// two: a refusal here is written under this window, and the sensor form behind it
// is exactly as it was.
$('#window-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.target;
  const error = $('#window-error');
  error.textContent = '';
  const save = $('#window-save');
  save.disabled = true;
  try {
    await submitWindow(form);
    windowModal.close();
  } catch (err) {
    // The message goes into the dialog rather than into a toast, because every one
    // of these is about a field in the form in front of you: "a window is for one
    // sensor or for one group" is only useful while the select that chose is still
    // on screen, and a toast that fades leaves somebody guessing which one.
    error.textContent = err.message;
  } finally {
    save.disabled = false;
  }
});

$('#site-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.target;
  const error = $('#site-error');
  error.textContent = '';
  const save = $('#site-save');
  save.disabled = true;
  try {
    await submitSite(form);
    siteModal.close();
  } catch (err) {
    error.textContent = err.message;
  } finally {
    save.disabled = false;
  }
});

$('#group-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.target;
  const error = $('#group-error');
  error.textContent = '';
  const save = $('#group-save');
  save.disabled = true;
  try {
    await submitLabel(form);
    groupModal.close();
  } catch (err) {
    // In the dialog and not in a toast, for the reason the site form gives: these
    // are messages about the fields in front of you — "there is no built-in icon
    // nope" is only useful while the picker that chose it is still on screen.
    error.textContent = err.message;
  } finally {
    save.disabled = false;
  }
});

$('#modal-test').addEventListener('click', async () => {
  const form = $('#modal-form');
  const line = $('#modal-error');
  line.textContent = '';
  const button = $('#modal-test');
  button.disabled = true;
  button.textContent = t('sensor.testing');

  // The answer goes into the footer, beside the button that was just pressed, and
  // stays until the next press. It used to be a strip that took itself away after
  // four seconds, and that is what "the Test button does nothing" was.
  const say = (text, ok) => {
    line.textContent = text;
    line.classList.toggle('is-ok', ok);
  };

  // Test what is on screen, not what is saved: the point is to catch a typo
  // before it becomes a monitored sensor.
  const sensor = form.dataset.mode === 'channel' ? null : readSensorForm(form);
  try {
    if (form.dataset.mode === 'channel') {
      const body = readChannelForm(form);
      const id = form.dataset.id;
      await api(id ? `/api/channels/test?id=${id}` : '/api/channels/test', { method: 'POST', body });
      say(t('channels.testOk'), true);
    } else {
      // The id lets the server put a stored credential back in place of its
      // marker; the form never holds the credential itself.
      const id = form.dataset.id;
      const result = await api(`/api/sensors/validate${id ? `?id=${id}` : ''}`, { method: 'POST', body: { ...sensor, probe: true } });
      if (!result.valid) {
        say(result.error, false);
      } else if (result.result) {
        const { success, latency_ms: latency, message } = result.result;
        say(`${success ? t('sensor.testOk') : t('sensor.testFail')} · ${C.fmtLatency(latency)} · ${message}`, success);
      } else {
        say(t('sensor.testOk'), true);
      }
    }
  } catch (err) {
    say(err.message, false);
  } finally {
    button.disabled = false;
    button.textContent = t('sensor.test');
  }
});

async function deleteSensor(sensor) {
  if (!confirmDialog(t('sensor.deleteConfirm', { name: sensor.name }))) return;
  await api(`/api/sensors/${sensor.id}`, { method: 'DELETE' });
  $('#modal').close();
  $('#detail').close();
  toast(t('common.saved'));
  await refresh({ background: true });
}

// Dialog closing: [data-close] buttons and the channel editor's stale state.
document.addEventListener('click', (event) => {
  if (event.target.closest('[data-close]')) {
    const dialog = event.target.closest('dialog');
    if (dialog) dialog.close();
    return;
  }
  // The recovery codes are the one thing the dashboard shows exactly once, so
  // "Copy all" is a plain button in the dialog body rather than a footer action —
  // it must not be confused with the acknowledgement that ends the dialog.
  if (event.target.closest('[data-action="copy-codes"]')) {
    const codes = $$('#modal-body .recovery-codes code').map((el) => el.textContent).join('\n');
    copyText(codes).then((ok) => ok && toast(t('settings.copied')));
  }
});
// Acknowledging straight from the sensor's dialog. Delegated once, on the
// dialog that persists, so reopening it does not stack handlers.
$('#detail').addEventListener('click', (event) => {
  // The offer to catch up. Pressing it is the only thing that redraws the body
  // while the window is open, which is what makes it the reader's decision.
  if (event.target.closest('#detail-notice')) {
    if (state.detail) void loadDetailBody(state.detail);
    return;
  }
  // The status page's sections are edited in place: their controls carry the
  // section's index rather than an action, because the decision belongs to the
  // form and not to a modal.
  if (onStatusSectionClick(event.target)) return;

  const button = event.target.closest('[data-action]');
  if (!button) return;
  const sensor = state.sensors.find((c) => c.id === state.detail);
  const incident = sensor?.open_incident?.id;
  if (!incident) return;
  if (button.dataset.action === 'ack') openAckDialog(incident);
  else if (button.dataset.action === 'unack') unack(incident);
});

$('#detail').addEventListener('close', () => {
  state.detail = null;
  state.pendingDetail = null;
  // Dismissing the dialog takes the URL back to the dashboard, so a reload does
  // not silently reopen a dialog the person just closed.
  if (parseHash(location.hash).sensor !== null) history.replaceState(null, '', '#/dashboard');
});

// ---------------------------------------------------------------------------
// alert channels
// ---------------------------------------------------------------------------

$('#new-channel').addEventListener('click', () => openChannelEditor(null));

async function openChannelEditor(existing) {
  const [types] = await Promise.all([loadChannelTypes(), loadMessageTexts()]);
  const form = $('#modal-form');

  const def = types.find((x) => x.type === (existing?.type || types[0].type)) || types[0];
  modal.open({
    title: existing ? t('channels.edit') : t('channels.new'),
    mode: 'channel',
    id: existing ? existing.id : '',
    showTest: true,
    body: `
      <div class="grid-2">
        <label class="field"><span>${esc(t('channels.name'))}</span>
          <input name="name" type="text" required value="${esc(existing?.name || '')}" autocomplete="off"></label>
        <label class="field"><span>${esc(t('channels.type'))}</span>
          <select name="type" id="channel-type">
            ${types.map((x) => `<option value="${x.type}"${x.type === def.type ? ' selected' : ''}>${esc(x.label)}</option>`).join('')}
          </select></label>
      </div>
      <div id="channel-fields">${channelFields(def, existing?.config)}</div>
      <label class="sensor-row"><input type="checkbox" name="enabled"${existing?.enabled === false ? '' : ' checked'}>
        <span>${esc(t('channels.enabled'))}</span></label>`,
  });

  fillTextPlaceholders();
  const typeSelect = $('#channel-type');
  typeSelect.addEventListener('change', () => {
    const next = types.find((x) => x.type === typeSelect.value) || types[0];
    // Everything typed so far goes along: the texts are the same for every type, and
    // what the next type has no field for is left out when the form is read.
    const kept = readChannelConfig(form);
    $('#channel-fields').innerHTML = channelFields(next, kept);
    fillTextPlaceholders();
  });

  if (existing && !existing.managed) {
    modal.danger(t('common.delete'), async () => {
      if (!confirmDialog(t('channels.deleteConfirm', { name: existing.name }))) return;
      await api(`/api/channels/${existing.id}`, { method: 'DELETE' });
      modal.close();
      await loadChannels(true);
      renderChannels();
    });
  }
}

/** One field of a channel type, built from the API's spec. */
function channelField(spec, def, config) {
  const override = t(`channels.opt.${def.type}.${spec.key}`);
  const label = override === `channels.opt.${def.type}.${spec.key}` ? spec.label : override;
  // The field's Help and Example are written in Go (internal/notify) and arrive
  // with the type definition, so they need no catalogue entry here.
  const help = helpButtonText(spec.help, spec.example);
  const value = config?.[spec.key];
  const required = spec.required ? ' required' : '';
  const type = spec.secret ? 'password' : 'text';
  const name = `cfg_${spec.key}`;
  const input = `<input name="${esc(name)}" type="${type}"${required}
           value="${value === undefined ? '' : esc(value)}"
           placeholder="${esc(spec.placeholder || '')}" autocomplete="off">`;
  const body = spec.generate
    ? `<span class="secret-field">${input}<button type="button" class="btn btn-small"
         data-generate-secret="${esc(name)}">${esc(t('common.generate'))}</button></span>`
    : input;
  return `<label class="field"><span>${esc(label)}${spec.required ? ' *' : ''} ${help}</span>
    ${body}</label>`;
}

/**
 * Build the type's form from the API's field specs, with i18n overrides. The
 * message texts are folded away: most people never touch them, and they would
 * dominate a form that is otherwise a name and a token.
 */
function channelFields(def, config = {}) {
  const isTemplate = (spec) => spec.key === 'title_template' || spec.key === 'body_template';
  const plain = def.fields.filter((s) => !isTemplate(s)).map((s) => channelField(s, def, config)
    + (def.type === 'telegram' && s.key === 'bot_token' ? telegramPanel() : '')).join('');
  return plain + languageField(def, config)
    + (def.type === 'email' ? mailDesign(config) : messageTexts(config)) + channelSetup(def);
}

/**
 * docsURL is a page of the documentation for this very build: the server knows
 * whether it is a release, whose pages have no version in their address.
 */
const docsURL = (page = '') => state.session.docs_url + page;

/**
 * mailDesign stands where the other types have their message texts: a mail has a look
 * as well, so both are edited in a window of their own. What that window decided is
 * kept here in hidden fields, which makes it part of the form like everything else.
 */
function mailDesign(config) {
  return `<div class="mail-open"><div><strong>${esc(t('mail.title'))}</strong>
      <p class="muted small">${esc(t('mail.hint'))}</p></div>
      <button type="button" class="btn" id="mail-open">${esc(t('mail.open'))}</button>
      <div id="mail-config" hidden>${mailInputs(config)}</div></div>`;
}

const mailInputs = (config) => Object.entries(config).filter(([key]) => isMailSetting(key))
  .map(([key, value]) => `<input type="hidden" name="cfg_${esc(key)}" value="${esc(value)}">`).join('');

let mailEditor = null;

function openMailEditor() {
  const form = $('#modal-form');
  mailModal.open({ title: t('mail.title'), body: '', mode: 'mail', saveLabel: t('mail.apply') });
  mailEditor = mountMailEditor($('#mail-editor'), {
    api, toast, docsURL, linked: !!state.session.base_url, texts: state.messageTexts, config: readChannelConfig(form),
    // Without the mail's own settings: those are the editor's draft.
    channel: () => {
      const channel = readChannelForm(form);
      channel.config = Object.fromEntries(Object.entries(channel.config).filter(([key]) => !isMailSetting(key)));
      return channel;
    },
  });
}

$('#mail-form').addEventListener('submit', (event) => {
  event.preventDefault();
  const config = { ...mailEditor.draft };
  $('#mail-config').innerHTML = mailInputs(config);
  mailModal.close();
  toast(t('mail.applied'));
});
$('#modal').addEventListener('click', (event) => {
  if (event.target.closest('#mail-open')) openMailEditor();
});

// A confirmed Telegram chat proves itself with a test message right away.
bindTelegram($('#modal'), { api, chosen: () => $('#modal-test').click() });

/** loadMessageTexts reads the built-in messages and the variables they may use. */
async function loadMessageTexts() {
  state.messageTexts ??= await api('/api/message-texts');
  return state.messageTexts;
}

/** The language this channel's messages are written in. */
function languageField(def, config) {
  const automatic = nameOf(def.type === 'webhook' ? 'en' : state.messageTexts.language);
  const options = state.messageTexts.languages.map((code) =>
    `<option value="${esc(code)}"${config.language === code ? ' selected' : ''}>${esc(nameOf(code))}</option>`).join('');
  return `<label class="field"><span>${esc(t('channels.language'))}</span>
    <select name="cfg_language" id="channel-language">
      <option value="">${esc(t('channels.language.auto', { language: automatic }))}</option>${options}
    </select></label>`;
}

/** The configuration keys of one message's texts; "" is every alert without its own. */
const textKey = (part, event) => `cfg_${part}_template${event ? `_${event}` : ''}`;

/**
 * messageTexts is where the words of every message can be replaced.
 *
 * All messages are in the form at once and one is shown, so switching between them
 * loses nothing and saving needs no bookkeeping. An empty box means the built-in
 * text, which stands in it as the placeholder.
 */
function messageTexts(config) {
  const events = [...state.messageTexts.messages.map((m) => m.event), ''];
  const label = (event) => {
    const own = config[textKey('title', event).slice(4)] || config[textKey('body', event).slice(4)];
    return t(`channels.message.${event || 'any'}`) + (own ? ` (${t('channels.message.own')})` : '');
  };
  const panels = events.map((event, i) => {
    const vars = (state.messageTexts.messages.find((m) => m.event === event) || state.messageTexts.messages[0]).variables;
    const [title, body] = [textKey('title', event), textKey('body', event)];
    return `<div class="message-text" data-message="${esc(event)}"${i ? ' hidden' : ''}>
        ${event ? '' : `<p class="muted small">${esc(t('channels.message.anyHint'))}</p>`}
        <label class="field"><span>${esc(t('channels.message.title'))}</span>
          <input type="text" name="${title}" value="${esc(config[title.slice(4)] || '')}" autocomplete="off"></label>
        <label class="field"><span>${esc(t('channels.message.body'))}</span>
          <textarea name="${body}" rows="7">${esc(config[body.slice(4)] || '')}</textarea></label>
        <div class="message-actions">
          ${event ? `<button type="button" class="btn btn-small" data-message-act="insert">${esc(t('channels.message.insert'))}</button>
          <button type="button" class="btn btn-small" data-message-act="preview">${esc(t('channels.message.preview'))}</button>` : ''}
          <button type="button" class="btn btn-small" data-message-act="clear">${esc(t('channels.message.clear'))}</button>
        </div>
        <div class="message-preview" role="status" hidden></div>
        <h4>${esc(t('channels.message.variables'))}</h4>
        <p class="muted small">${esc(t('channels.message.variablesHint'))}</p>
        <ul class="message-vars">${vars.map((name) => `<li>
          <button type="button" data-message-var="${name}">%${name}%</button> <span>${esc(t(`channels.var.${name}`))}</span></li>`).join('')}</ul>
      </div>`;
  }).join('');
  return `<details class="adv-fold" id="message-texts">
      <summary>${esc(t('channels.templates'))}</summary>
      <p class="muted small">${esc(t('channels.message.hint'))}
        <a href="${esc(docsURL('concepts/alerts#message-templates'))}" target="_blank" rel="noopener noreferrer">${esc(t('channels.message.docs'))}</a></p>
      <label class="field"><span>${esc(t('channels.message.which'))}</span>
        <select id="message-pick">${events.map((event) => `<option value="${esc(event)}">${esc(label(event))}</option>`).join('')}</select></label>
      ${panels}
    </details>`;
}

/** builtInText is what a message says out of the box, in the language chosen above. */
function builtInText(event) {
  const code = $('#channel-language').value
    || ($('#channel-type').value === 'webhook' ? 'en' : state.messageTexts.language);
  return state.messageTexts.messages.find((m) => m.event === event)?.texts[code];
}

/** Put the built-in texts into the empty boxes as placeholders. */
function fillTextPlaceholders() {
  for (const panel of $$('#message-texts .message-text')) {
    const text = builtInText(panel.dataset.message);
    if (!text) continue;
    panel.querySelector('input').placeholder = text.title;
    panel.querySelector('textarea').placeholder = text.body;
  }
}

async function previewMessage(panel) {
  const box = panel.querySelector('.message-preview');
  const channel = readChannelForm($('#modal-form'));
  try {
    const out = await api('/api/channels/preview', {
      method: 'POST', body: { ...channel, event: panel.dataset.message },
    });
    box.innerHTML = '<strong></strong><pre></pre>';
    box.firstChild.textContent = out.title;
    box.lastChild.textContent = out.body;
  } catch (err) {
    box.textContent = err.message;
  }
  box.hidden = false;
}

// The texts live in a form that is rebuilt whenever the type changes, so their
// handlers sit on the dialog that stays.
$('#modal').addEventListener('change', (event) => {
  if (event.target.id === 'message-pick') {
    for (const panel of $$('#message-texts .message-text')) panel.hidden = panel.dataset.message !== event.target.value;
  }
  if (event.target.id === 'channel-language') fillTextPlaceholders();
});

$('#modal').addEventListener('focusin', (event) => {
  const panel = event.target.closest('.message-text');
  if (panel && event.target.matches('input, textarea')) panel.dataset.last = event.target.name;
});

$('#modal').addEventListener('click', (event) => {
  const button = event.target.closest('[data-message-act], [data-message-var]');
  if (!button) return;
  const panel = button.closest('.message-text');
  const [title, body] = [panel.querySelector('input'), panel.querySelector('textarea')];
  if (button.dataset.messageVar) {
    // Into the box that was typed in last, where the cursor stood.
    const box = panel.dataset.last === title.name ? title : body;
    box.setRangeText(`%${button.dataset.messageVar}%`, box.selectionStart, box.selectionEnd, 'end');
    box.focus();
    return;
  }
  if (button.dataset.messageAct === 'preview') {
    void previewMessage(panel);
    return;
  }
  const text = button.dataset.messageAct === 'insert' ? builtInText(panel.dataset.message) : { title: '', body: '' };
  // Only the empty boxes are filled: a text somebody wrote is not thrown away by a
  // button that promises a starting point.
  if (button.dataset.messageAct === 'clear' || !title.value) title.value = text.title;
  if (button.dataset.messageAct === 'clear' || !body.value) body.value = text.body;
});

/**
 * The recipe for this channel type: where the token comes from, where the chat
 * or the room comes from, in the order somebody does it the first time.
 *
 * It is written in Go beside the field descriptions (internal/notify) for the
 * same reason those are: the recipe names fields, so the two have to travel
 * together, and a recipe that talks about a box the form no longer has is worse
 * than none. It is drawn in full, not behind a fold — the reader who needs it is
 * exactly the reader who does not know it is worth opening — and it is rebuilt
 * with the fields whenever the type changes, so the two can never disagree. A type
 * whose recipe has been translated has it in the catalogue as well, one step a line.
 */
function channelSetup(def) {
  if (!def.setup || !def.setup.length) return '';
  const key = `channels.setup.${def.type}`;
  const translated = t(key);
  const steps = (translated === key ? def.setup : translated.split('\n')).map((step) => `<li>${esc(step)}</li>`).join('');
  return `<div class="channel-setup">
      <h4>${esc(t('channels.setup', { type: def.label }))}</h4>
      <ol>${steps}</ol>
    </div>`;
}

/** Every channel setting on screen that is not empty, by its configuration key. */
function readChannelConfig(form) {
  const config = {};
  for (const input of form.elements) {
    if (input.name?.startsWith('cfg_') && input.value !== '') config[input.name.slice(4)] = input.value;
  }
  return config;
}

function readChannelForm(form) {
  const type = form.elements.type.value;
  const def = state.channelTypes.find((x) => x.type === type);
  const config = readChannelConfig(form);
  const common = type === 'email' ? /^(language$|mail_|(title|body|headline|lead)_template)/ : /^(language$|(title|body)_template)/;
  for (const key of Object.keys(config)) {
    if (!common.test(key) && !def.fields.some((spec) => spec.key === key)) delete config[key];
  }
  return { name: form.elements.name.value.trim(), type, enabled: form.elements.enabled.checked, config };
}

async function submitChannel(form) {
  const payload = readChannelForm(form);
  const id = form.dataset.id ? Number(form.dataset.id) : 0;
  if (id) {
    await api(`/api/channels/${id}`, { method: 'PUT', body: payload });
  } else {
    await api('/api/channels', { method: 'POST', body: payload });
  }
  await loadChannels(true);
  renderChannels();
  toast(t('common.saved'));
}

function renderChannels() {
  const list = $('#channel-list');
  $('#channels-empty').hidden = state.channels.length !== 0;
  list.innerHTML = state.channels.map((c) => `
    <article class="card channel${c.enabled ? '' : ' is-paused'}" data-id="${c.id}">
      <header class="card-head">
        <h3 class="card-name">${esc(c.name)}</h3>
        ${c.managed ? `<span class="pill st-paused"><i class="dot"></i>${esc(t('sensor.managed'))}</span>` : ''}
      </header>
      <p class="card-target">${esc(state.channelTypes.find((x) => x.type === c.type)?.label || c.type)}</p>
      <p class="muted">${c.sensor_count ? esc(t('channels.usedBy', { n: c.sensor_count })) : esc(t('channels.unused'))}</p>
      ${c.last_error ? `<p class="form-error">${esc(t('channels.error'))}: ${esc(c.last_error)}</p>` : ''}
      <div class="card-actions">
        <button class="btn" data-action="test" data-id="${c.id}">${esc(t('channels.test'))}</button>
        <button class="btn" data-action="edit" data-id="${c.id}"${c.managed ? ' disabled' : ''}>${esc(t('channels.edit'))}</button>
      </div>
    </article>`).join('');
  renderReport();
}

// ---------------------------------------------------------------------------
// weekly report
// ---------------------------------------------------------------------------

/** loadReport reads the weekly report's schedule; only administrators see it. */
async function loadReport() {
  if (!can('admin')) {
    state.report = null;
    return;
  }
  try {
    state.report = await api('/api/report');
  } catch {
    state.report = null;
  }
}

/**
 * renderReport is the weekly report block under the channel cards.
 *
 * It sits with the channels rather than in Settings because the question it
 * answers is "who is told what", and the channels it sends through are the
 * cards right above it.
 */
function renderReport() {
  const host = $('#report-panel');
  if (!host) return;
  const r = state.report;
  if (!r) {
    host.innerHTML = '';
    return;
  }
  const c = r.config;
  const st = r.status || {};
  const hours = Array.from({ length: 24 }, (_, h) => `<option value="${h}"${h === c.hour ? ' selected' : ''}>${String(h).padStart(2, '0')}:00</option>`).join('');
  const days = [1, 2, 3, 4, 5, 6, 0].map((d) => `<option value="${d}"${d === c.weekday ? ' selected' : ''}>${esc(new Date(2026, 10, 1 + d).toLocaleDateString(locale(), { weekday: 'long' }))}</option>`).join('');
  const chosen = new Set(c.channel_ids || []);
  const chans = state.channels.length
    ? state.channels.map((ch) => `
          <label class="field check"><input type="checkbox" name="channel" value="${ch.id}"${chosen.has(ch.id) ? ' checked' : ''}>
            <span>${esc(ch.name)}</span></label>`).join('')
    : `<p class="muted small">${esc(t('report.noChannels'))}</p>`;
  let line = t('report.off');
  if (c.enabled && st.next) line = t('report.next', { when: new Date(st.next).toLocaleString(locale()) });
  let last = '';
  if (st.last_at) {
    const when = new Date(st.last_at).toLocaleString(locale());
    last = st.last_error
      ? `<p class="form-error" role="alert">${esc(t('report.lastFailed', { when, error: st.last_error }))}</p>`
      : `<p class="muted small">${esc(t('report.lastOk', { when }))}</p>`;
  }
  host.innerHTML = `
    <section class="panel report-panel">
      <div class="panel-head">
        <h2>${esc(t('report.title'))}</h2>
        <p class="panel-hint">${esc(t('report.hint'))}</p>
      </div>
      <form id="report-form">
        <label class="field check"><input type="checkbox" name="enabled"${c.enabled ? ' checked' : ''}><span>${esc(t('report.enabled'))}</span></label>
        <div class="grid-2">
          <label class="field"><span>${esc(t('report.weekday'))}</span><select name="weekday">${days}</select></label>
          <label class="field"><span>${esc(t('report.hour'))}</span><select name="hour">${hours}</select></label>
        </div>
        <fieldset class="report-channels"><legend>${esc(t('report.channels'))}</legend>${chans}</fieldset>
        <p class="muted small">${esc(line)}</p>
        ${last}
        <div class="form-actions">
          <button class="btn btn-primary" type="submit">${esc(t('report.save'))}</button>
          <button class="btn" type="button" data-report="preview">${esc(t('report.preview'))}</button>
          <button class="btn" type="button" data-report="send">${esc(t('report.sendNow'))}</button>
        </div>
        <pre class="report-preview" hidden></pre>
      </form>
    </section>`;
}

function reportFormBody(form) {
  const f = form.elements;
  return {
    enabled: f.enabled.checked,
    weekday: Number(f.weekday.value),
    hour: Number(f.hour.value),
    channel_ids: [...form.querySelectorAll('input[name="channel"]:checked')].map((i) => Number(i.value)),
  };
}

$('#report-panel').addEventListener('submit', async (event) => {
  if (event.target.id !== 'report-form') return;
  event.preventDefault();
  try {
    state.report = await api('/api/report', { method: 'PUT', body: reportFormBody(event.target) });
    renderReport();
    toast(t('report.saved'));
  } catch (err) {
    toast(err.message, 'error');
  }
});

$('#report-panel').addEventListener('click', async (event) => {
  const button = event.target.closest('[data-report]');
  if (!button) return;
  const form = button.closest('form');
  if (button.dataset.report === 'preview') {
    const pre = form.querySelector('.report-preview');
    try {
      const r = await api('/api/report/preview');
      pre.textContent = `${r.title}\n\n${r.body}`;
      pre.hidden = false;
    } catch (err) {
      toast(err.message, 'error');
    }
    return;
  }
  const ids = reportFormBody(form).channel_ids;
  if (!ids.length) {
    toast(t('report.pickChannel'), 'error');
    return;
  }
  button.disabled = true;
  try {
    await api('/api/report/send', { method: 'POST', body: { channel_ids: ids } });
    toast(t('report.sent'));
  } catch (err) {
    toast(err.message, 'error');
  } finally {
    button.disabled = false;
  }
});

$('#channel-list').addEventListener('click', async (event) => {
  // The status page's sections are edited in place: their controls carry the
  // section's index rather than an action, because the decision belongs to the
  // form and not to a modal.
  if (onStatusSectionClick(event.target)) return;

  const button = event.target.closest('[data-action]');
  if (!button) return;
  const channel = state.channels.find((c) => c.id === Number(button.dataset.id));
  if (!channel) return;
  if (button.dataset.action === 'edit') {
    openChannelEditor(channel);
    return;
  }
  if (button.dataset.action === 'test') {
    button.disabled = true;
    button.textContent = t('channels.testing');
    try {
      await api(`/api/channels/${channel.id}/test`, { method: 'POST' });
      toast(t('channels.testOk'));
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      button.disabled = false;
      button.textContent = t('channels.test');
    }
  }
});

// ---------------------------------------------------------------------------
// settings
// ---------------------------------------------------------------------------

const choice = (name, value, options, extra = '') => `
  <label class="field${extra ? ` ${extra}` : ''}"><span>${esc(t(`settings.${name}`))}</span>
    <select data-setting="${name}">
      ${options.map((o) => `<option value="${o}"${o === value ? ' selected' : ''}>${esc(t(`settings.${name}.${o}`))}</option>`).join('')}
    </select></label>`;

/**
 * apiKeyText is what stands in the key's place.
 *
 * The server leaves the key out of the settings for anyone below administrator,
 * so "None" would be a lie to a viewer — it would read as "this installation has
 * no API key" rather than "this is not yours to see". The role is named instead.
 */
function apiKeyText(key) {
  if (!can('admin')) return esc(t('common.needsRole', { role: roleLabel('admin') }));
  return key ? esc(key) : esc(t('settings.apiKeyNone'));
}

/**
 * widgetPicker is the settings half of the dashboard header.
 *
 * The strip can be arranged on the dashboard itself, by dragging — but dragging
 * is a pointer gesture, and a wall of tiles is a poor place to read what is
 * available in the first place. So the same list, in the same order, appears here
 * as checkboxes and two arrows: it names each widget, it works from the keyboard,
 * and it is where somebody looks for the setting rather than stumbling over it.
 *
 * Both write the same account preference, so the two views of it cannot disagree
 * — and a widget switched off here is off in the strip the moment it is clicked.
 */
/**
 * widgetsPanel is what the top of the dashboard shows, and how it is written.
 *
 * The clock is here rather than in Appearance because it is a widget's setting and not
 * the dashboard's: the format it is written in belongs to the one tile that writes a
 * time. It is a preference like the theme, so it goes through the same write path as the
 * rest — see PrefClock, which is stored per account.
 */
function widgetsPanel() {
  return `
    <section class="panel" data-panel="widgets" data-group="widgets">
      <div class="panel-head">
        <h2>${esc(t('settings.widgets'))}</h2>
        <p class="panel-hint">${esc(t('settings.widgetsHint'))}</p>
      </div>
      <div class="grid-2">
        ${choice('clock', ui.clock, ['auto', '24', '12'])}
      </div>
      <p class="muted small">${esc(t('settings.clockHint'))}</p>
      ${widgetPicker()}
    </section>`;
}

/**
 * widgetPicker is the list of every widget there is, with a place to move it to.
 *
 * It is drawn once, in the Widgets category, and that is the whole answer to where
 * the header is arranged. It used to be drawn twice as well — here and at the bottom
 * of the Dashboard panel under Monitoring — which put one list in two categories and
 * left "which of these two is the real one" to be worked out by whoever found them.
 * Both copies wrote the same preference, so neither was wrong; a setting that appears
 * in two places still reads as two settings.
 *
 * The class is what the redraw goes by.
 */
function widgetPicker() {
  return `
    <ul class="widget-picks" id="widget-picks">${widgetPickRows()}</ul>
    <div class="form-actions">
      <button type="button" class="btn btn-small" data-pick-reset>${esc(t('widgets.reset'))}</button>
    </div>`;
}

/**
 * widgetPickRows draws the picker from the stored list.
 *
 * The rows are in the registry's own order — every widget there is, not only the
 * ones in use — because this list is also the answer to "what else is there". A
 * widget that is not on the strip has no place to move to, which is what disables
 * its arrows rather than hiding them: hiding the control would make the row jump
 * height as widgets are switched on and off.
 */
function widgetPickRows() {
  const chosen = widgetsUI.parse(ui.widgets);
  return widgetsUI.WIDGET_IDS.map((id) => {
    const at = chosen.indexOf(id);
    return `<li class="widget-pick">
      <label class="widget-pick-label">
        <input type="checkbox" data-pick-toggle="${id}"${at >= 0 ? ' checked' : ''}>
        <span>${esc(t(`widgets.${id}`))}</span>
      </label>
      <button type="button" class="icon-btn" data-pick-move="-1" data-pick-id="${id}"${at > 0 ? '' : ' disabled'}
              title="${esc(t('widgets.moveLeft'))}" aria-label="${esc(t('widgets.moveLeft'))}">◀</button>
      <button type="button" class="icon-btn" data-pick-move="1" data-pick-id="${id}"${at >= 0 && at < chosen.length - 1 ? '' : ' disabled'}
              title="${esc(t('widgets.moveRight'))}" aria-label="${esc(t('widgets.moveRight'))}">▶</button>
    </li>`;
  }).join('');
}

/**
 * persistWidgets writes a new header, and keeps the panel in step with it.
 *
 * The strip itself follows from the preference — applyUIPreferences hands the
 * stored value over on every change — so the only thing left to do here is the
 * picker, which is not redrawn by a preference change and would otherwise go on
 * showing the list from before the click. On a refusal persistUI has already put
 * the old value back, so this redraws the truth either way.
 */
async function persistWidgets(list) {
  await persistUI('widgets', list.join(','));
  syncWidgetPicker();
}

/**
 * syncWidgetPicker redraws every copy of the picker's rows from the stored list.
 *
 * "Every", not "the": the list is in the Widgets category as well as in the window
 * the arranging button opens, and the two are on screen at different times — so one
 * is redrawn that nobody is looking at, which is cheaper than working out which.
 */
function syncWidgetPicker() {
  for (const host of $$('.widget-picks')) host.innerHTML = widgetPickRows();
}

/** Move one widget one place along in the stored list. */
function movePickedWidget(id, delta) {
  const list = widgetsUI.parse(ui.widgets);
  const at = list.indexOf(id);
  const to = at + delta;
  if (at < 0 || to < 0 || to >= list.length) return;
  const next = list.slice();
  next.splice(at, 1);
  next.splice(to, 0, id);
  void persistWidgets(next);
}

/**
 * examplePanel is the offer to clear out the sensors the dashboard came with, and
 * to put them back afterwards.
 *
 * It is always there, because both directions are worth offering and a panel that
 * vanishes takes the way back with it. Which button it shows is decided by what
 * is in the table right now: remove while there is something to remove, load once
 * there is not. The delete stays the destructive one and keeps its confirmation.
 */
/**
 * backupPanel is the backup and restore panel.
 *
 * It is an administrator's panel and it is absent — not hidden — for everybody
 * else, the way the users panel is: a control whose request comes back 403 is
 * worse than no control, because it looks like a broken installation rather than
 * like a permission.
 */
function backupPanel() {
  if (!can('admin')) return '';
  return `
    <section class="panel" data-panel="backup" data-group="backup">
      <div class="panel-head">
        <h2>${esc(t('settings.backup'))}</h2>
        <p class="panel-hint">${esc(t('backup.hint'))}</p>
      </div>

      <div class="grid-2">
        <label class="field"><span>${esc(t('backup.scope'))}</span>
          <select id="backup-scope">
            <option value="config" selected>${esc(t('backup.scope.config'))}</option>
            <option value="history">${esc(t('backup.scope.history'))}</option>
          </select></label>

        <label class="field" id="backup-days-field"><span>${esc(t('backup.days'))}</span>
          <select id="backup-days">
            ${['7', '30', '90', 'all'].map((d) => `<option value="${d}"${d === '30' ? ' selected' : ''}>${esc(t(`backup.days.${d}`))}</option>`).join('')}
          </select></label>
      </div>

      <p class="muted small" id="backup-summary">${esc(t('backup.scope.configHint'))}</p>

      <div class="form-actions">
        <button class="btn btn-primary" data-action="backup-download">${esc(t('backup.download'))}</button>
        <button class="btn" data-action="backup-file">${esc(t('backup.restore'))}</button>
      </div>

      ${backupSealBlock()}
      ${backupScheduleBlock()}
      ${backupHistoryBlock()}

      <h3 class="section-title">${esc(t('configExport.title'))}</h3>
      <p class="muted small">${esc(t('configExport.hint'))}</p>
      <div class="form-actions">
        <button class="btn" data-action="config-export">${esc(t('configExport.download'))}</button>
      </div>

      <!-- A plain file input, and the chosen file is sent as the body of one POST.
           Nothing is buffered in the browser: a backup can be a few megabytes, and
           the server streams it into the database rather than reading it whole. -->
      <input type="file" id="restore-file" accept="application/json,.json" hidden>

      <p class="muted small warn-note">${esc(t('backup.secretWarning'))}</p>
      <p class="muted small">${esc(t('backup.epochWarning'))}</p>
      <p class="form-error" id="backup-error"></p>
    </section>`;
}

/**
 * backupSealBlock is the passphrase that encrypts every backup. The passphrase
 * itself is never shown again; the block only says whether one is set.
 */
function backupSealBlock() {
  const sealed = !!state.backups?.sealed;
  return `
      <h3 class="section-title">${esc(t('backupSeal.title'))}</h3>
      <p class="muted small">${esc(t('backupSeal.hint'))}</p>
      ${sealed ? `
      <p class="sec-state is-ok"><i></i>${esc(t('backupSeal.on'))}</p>
      <div class="form-actions">
        <button class="btn" type="button" data-action="backup-seal">${esc(t('backupSeal.change'))}</button>
        <button class="btn btn-danger" type="button" data-action="backup-unseal">${esc(t('backupSeal.remove'))}</button>
      </div>` : `
      <p class="sec-state is-warn"><i></i>${esc(t('backupSeal.off'))}</p>`}
      <div class="grid-2" id="backup-seal-fields"${sealed ? ' hidden' : ''}>
        <label class="field"><span>${esc(t('backupSeal.passphrase'))}</span>
          <input type="password" id="backup-pass" autocomplete="new-password" minlength="12"></label>
        <label class="field"><span>${esc(t('backupSeal.repeat'))}</span>
          <input type="password" id="backup-pass2" autocomplete="new-password" minlength="12"></label>
      </div>
      <div class="form-actions"${sealed ? ' hidden' : ''} id="backup-seal-save">
        <button class="btn btn-primary" type="button" data-action="backup-seal">${esc(t('backupSeal.set'))}</button>
      </div>
      <p class="muted small warn-note"${sealed ? ' hidden' : ''}>${esc(t('backupSeal.keepIt'))}</p>`;
}

/** setBackupPassphrase stores the passphrase, or shows the fields to change it. */
async function setBackupPassphrase() {
  const fields = $('#backup-seal-fields');
  if (fields && fields.hidden) {
    fields.hidden = false;
    $('#backup-seal-save').hidden = false;
    $('#backup-pass')?.focus();
    return;
  }
  const a = $('#backup-pass')?.value || '';
  const b = $('#backup-pass2')?.value || '';
  if (a.length < 12) throw new Error(t('backupSeal.tooShort'));
  if (a !== b) throw new Error(t('backupSeal.mismatch'));
  await api('/api/backups/passphrase', { method: 'PUT', body: { passphrase: a } });
  await loadBackups();
  await renderSettings();
  toast(t('backupSeal.saved'));
}

/**
 * askPassphrase asks for the passphrase of a sealed backup. Resolves to the
 * passphrase, or to null when the dialog is cancelled.
 */
function askPassphrase(wrong) {
  const dialog = $('#modal-passphrase');
  const input = $('#passphrase-input');
  $('#passphrase-text').textContent = t(wrong ? 'backupSeal.askWrong' : 'backupSeal.askText');
  input.value = '';
  return new Promise((resolve) => {
    dialog.addEventListener('close', () => {
      const value = dialog.returnValue === 'ok' ? input.value : null;
      input.value = '';
      resolve(value);
    }, { once: true });
    dialog.returnValue = '';
    dialog.showModal();
    input.focus();
  });
}

/**
 * withPassphrase runs a restore, and when the server says the file is sealed
 * and the passphrase is missing or wrong, asks for it and tries again.
 */
async function withPassphrase(run) {
  let passphrase = '';
  for (let attempt = 0; ; attempt++) {
    const res = await run(passphrase);
    if (res.status !== 422) return res;
    const text = await res.text();
    let body = {};
    try { body = JSON.parse(text); } catch { body = {}; }
    if (!body.passphrase_required) return new Response(text, { status: 422 });
    const asked = await askPassphrase(attempt > 0);
    if (asked === null) throw new Error(t('backupSeal.cancelled'));
    passphrase = asked;
  }
}

/** loadBackups reads the schedule and the files in the backup history. */
async function loadBackups() {
  state.backups = await api('/api/backups');
  return state.backups;
}

/**
 * backupScheduleBlock is the form for the automatic backups.
 *
 * The files land in the data directory, which is also where an external backup
 * tool is usually pointed, so the block says the directory out loud: that is the
 * sentence somebody setting up Duplicati or restic needs.
 */
function backupScheduleBlock() {
  const b = state.backups;
  if (!b) return '';
  const c = b.schedule;
  const st = b.status || {};
  const hours = Array.from({ length: 24 }, (_, h) => `<option value="${h}"${h === c.hour ? ' selected' : ''}>${String(h).padStart(2, '0')}:00</option>`).join('');
  const days = [1, 2, 3, 4, 5, 6, 0].map((d) => `<option value="${d}"${d === c.weekday ? ' selected' : ''}>${esc(new Date(2026, 10, 1 + d).toLocaleDateString(locale(), { weekday: 'long' }))}</option>`).join('');
  let state_ = t('backupSchedule.off');
  if (c.schedule !== 'off' && b.next) state_ = t('backupSchedule.next', { when: new Date(b.next).toLocaleString(locale()) });
  let last = '';
  if (st.last_at) {
    const when = new Date(st.last_at).toLocaleString(locale());
    last = st.last_error
      ? `<p class="form-error" role="alert">${esc(t('backupSchedule.lastFailed', { when, error: st.last_error }))}</p>`
      : `<p class="muted small">${esc(t('backupSchedule.lastOk', { when }))}</p>`;
  }
  return `
      <h3 class="section-title">${esc(t('backupSchedule.title'))}</h3>
      <p class="muted small">${esc(t('backupSchedule.hint', { dir: b.dir }))}</p>
      <form id="backup-schedule-form">
        <div class="grid-2">
          <label class="field"><span>${esc(t('backupSchedule.when'))}</span>
            <select name="schedule">
              ${['off', 'daily', 'weekly'].map((v) => `<option value="${v}"${v === c.schedule ? ' selected' : ''}>${esc(t(`backupSchedule.${v}`))}</option>`).join('')}
            </select></label>
          <label class="field"><span>${esc(t('backupSchedule.hour'))}</span>
            <select name="hour">${hours}</select></label>
          <label class="field" data-weekly${c.schedule === 'weekly' ? '' : ' hidden'}><span>${esc(t('backupSchedule.weekday'))}</span>
            <select name="weekday">${days}</select></label>
          <label class="field"><span>${esc(t('backupSchedule.keep'))}</span>
            <input name="keep" type="number" min="1" max="90" value="${c.keep}" required></label>
          <label class="field"><span>${esc(t('backup.scope'))}</span>
            <select name="scope">
              <option value="config"${c.scope === 'config' ? ' selected' : ''}>${esc(t('backup.scope.config'))}</option>
              <option value="history"${c.scope === 'history' ? ' selected' : ''}>${esc(t('backup.scope.history'))}</option>
            </select></label>
          <label class="field" data-history${c.scope === 'history' ? '' : ' hidden'}><span>${esc(t('backup.days'))}</span>
            <select name="days">
              ${[['7', 7], ['30', 30], ['90', 90], ['all', 0]].map(([k, v]) => `<option value="${v}"${v === c.days ? ' selected' : ''}>${esc(t(`backup.days.${k}`))}</option>`).join('')}
            </select></label>
        </div>
        <p class="muted small">${esc(state_)}</p>
        ${last}
        <div class="form-actions">
          <button class="btn btn-primary" type="submit">${esc(t('backupSchedule.save'))}</button>
          <button class="btn" type="button" data-action="backup-now">${esc(t('backupSchedule.now'))}</button>
        </div>
      </form>`;
}

/** backupHistoryBlock lists the files in the backup directory, newest first. */
function backupHistoryBlock() {
  const b = state.backups;
  if (!b) return '';
  if (!b.files.length) {
    return `
      <h3 class="section-title">${esc(t('backupHistory.title'))}</h3>
      <p class="muted small">${esc(t('backupHistory.none'))}</p>`;
  }
  const size = (n) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`);
  const rows = b.files.map((f) => `
        <tr>
          <td>${esc(new Date(f.created).toLocaleString(locale()))}</td>
          <td>${esc(t(f.auto ? 'backupHistory.auto' : 'backupHistory.manual'))}</td>
          <td>${esc(t(`backup.scope.${f.scope}`))}</td>
          <td class="muted small">${esc(size(f.size))}</td>
          <td class="row-actions">
            <button class="btn btn-small" data-action="backup-get" data-name="${esc(f.name)}">${esc(t('backupHistory.download'))}</button>
            <button class="btn btn-small" data-action="backup-restore" data-name="${esc(f.name)}">${esc(t('backupHistory.restore'))}</button>
            <button class="btn btn-small btn-danger" data-action="backup-delete" data-name="${esc(f.name)}">${esc(t('backupHistory.delete'))}</button>
          </td>
        </tr>`).join('');
  return `
      <h3 class="section-title">${esc(t('backupHistory.title'))}</h3>
      <div class="table-wrap">
        <table class="data-table backups-table">
          <thead><tr>
            <th>${esc(t('backupHistory.created'))}</th>
            <th>${esc(t('backupHistory.kind'))}</th>
            <th>${esc(t('backup.scope'))}</th>
            <th>${esc(t('backupHistory.size'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>`;
}

async function onBackupScheduleSave(event) {
  event.preventDefault();
  const f = event.target.elements;
  const body = {
    schedule: f.schedule.value,
    hour: Number(f.hour.value),
    weekday: Number(f.weekday.value),
    keep: Number(f.keep.value),
    scope: f.scope.value,
    days: Number(f.days.value),
  };
  try {
    state.backups = await api('/api/backups/schedule', { method: 'PUT', body });
    await renderSettings();
    toast(t('backupSchedule.saved'));
  } catch (err) {
    toast(err.message, 'error');
  }
}

/** syncBackupScheduleForm shows the weekday only for weekly, the window only for history. */
function syncBackupScheduleForm(form) {
  const f = form.elements;
  form.querySelector('[data-weekly]').hidden = f.schedule.value !== 'weekly';
  form.querySelector('[data-history]').hidden = f.scope.value !== 'history';
}

/** downloadHistoryBackup hands one file from the history to the browser. */
async function downloadHistoryBackup(name) {
  const res = await fetch(`/api/backups/${encodeURIComponent(name)}`, { credentials: 'same-origin' });
  if (!res.ok) throw new Error(errorFrom(await res.text()) || t('common.error'));
  const blob = await res.blob();
  const link = document.createElement('a');
  link.href = URL.createObjectURL(blob);
  link.download = name;
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

async function restoreHistoryBackup(name) {
  if (!window.confirm(t('backup.confirmRestore', { name }))) return;
  if (!window.confirm(t('backup.confirmRestoreAgain'))) return;
  // A sealed file this installation did not seal itself needs its passphrase.
  let passphrase = '';
  for (let attempt = 0; ; attempt++) {
    try {
      const out = await api(`/api/backups/${encodeURIComponent(name)}/restore`, {
        method: 'POST', headers: passphrase ? { 'X-Backup-Passphrase': passphrase } : {},
      });
      finishRestore(out);
      return;
    } catch (err) {
      if (!(err.status === 422 && err.data?.passphrase_required)) throw err;
      const asked = await askPassphrase(attempt > 0);
      if (asked === null) throw new Error(t('backupSeal.cancelled'));
      passphrase = asked;
    }
  }
}

function examplePanel() {
  // A fresh installation starts empty, so this panel is only for installations
  // that still carry the sample data an older version put there, and it goes
  // away together with that data.
  const data = state.exampleData || { sensors: 0, results: 0, incidents: 0, sites: 0 };
  if (!(data.sensors > 0)) return '';
  return `
    <section class="panel" id="examples-panel" data-panel="examples" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('examples.title'))}</h2>
        <p class="panel-hint">${esc(t('examples.hint'))}</p>
      </div>
      <p class="muted small">${esc(t('examples.count', { sensors: data.sensors, results: data.results, incidents: data.incidents, sites: data.sites || 0 }))}</p>
      <div class="form-actions">
        <button class="btn btn-danger" data-action="drop-examples"${denied('admin')}>${esc(t('examples.remove'))}</button>
      </div>
    </section>`;
}

/**
 * sitesPanel lists the places sensors live, and edits them.
 *
 * A site is small enough to live in a table rather than on a screen of its own,
 * and it sits in Settings next to everything else that is configured once and
 * then forgotten. The count column is the one that matters: it is what turns
 * "delete" into a decision, because a site with sensors on it will be refused
 * and the refusal is easier to understand when the number was already on screen.
 */
function sitesPanel() {
  const sites = state.sites || [];
  const rows = sites.map((site) => `
    <tr data-name="${esc(site.name)}" data-origin="${esc(site.origin || '')}">
      <td><span class="site-kind-cell">
        <i class="legend-dot k-${esc(site.kind)}" aria-hidden="true"></i>
        ${iconUI.iconMarkup(site.icon, { size: 16 })}
        <b>${esc(site.name)}</b>
        ${site.origin === 'example' ? `<span class="pill badge-example" title="${esc(t('sites.exampleHint'))}">${esc(t('examples.badge'))}</span>` : ''}
      </span></td>
      <td>${esc(t(`sites.kind.${site.kind}`))}</td>
      <td class="coord">${site.lat !== undefined && site.lon !== undefined && site.lat !== null && site.lon !== null
        ? `${Number(site.lat).toFixed(4)}, ${Number(site.lon).toFixed(4)}`
        : `<span class="muted">${esc(t('common.none'))}</span>`}</td>
      <td class="num">${site.sensor_count || 0}</td>
      <td class="row-actions">
        <button class="btn" data-action="site-edit" data-name="${esc(site.name)}"${site.managed ? ` disabled title="${esc(t('sites.managed'))}"` : ''}>${esc(t('common.edit'))}</button>
        <button class="btn btn-danger" data-action="site-delete" data-name="${esc(site.name)}"${site.managed ? ` disabled title="${esc(t('sites.managed'))}"` : ''}>${esc(t('common.delete'))}</button>
      </td>
    </tr>`).join('');

  return `
    <section class="panel" id="sites-panel" data-panel="sites" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('sites.title'))}</h2>
        <p class="panel-hint">${esc(t('sites.hint'))}</p>
      </div>
      ${sites.length ? `
      <div class="table-wrap">
        <table class="data-table sites-table">
          <thead><tr>
            <th>${esc(t('sites.name'))}</th>
            <th>${esc(t('sites.kind'))}</th>
            <th>${esc(t('sites.latitude'))} / ${esc(t('sites.longitude'))}</th>
            <th class="num">${esc(t('settings.sensors'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : emptyBlock(t('sites.emptyBody'))}
      <div class="form-actions">
        <button class="btn btn-primary" data-action="site-new"${denied('admin')}>${esc(t('sites.new'))}</button>
      </div>
    </section>`;
}

/**
 * groupsPanel lists the groups this installation has, and what their headings look
 * like.
 *
 * Every row is a word some sensor carries, and some of those rows have settings and
 * some have none — the two are drawn the same way, because a group with no settings
 * is a group, not an unfinished one. "New group" names one before a sensor carries
 * it, which is the same act the sensor form's picker offers; the row can then be
 * given a symbol and a colour before anything is put in it.
 */
/** groupLamps is a group's sensors as the rack draws them: one lamp each. */
function groupLamps(name) {
  return (state.sensors || []).filter((x) => (x.group || '') === name).slice(0, 24).map((x) => {
    const tone = x.excuse ? 'maint' : (x.status === 'down' ? 'down' : x.status === 'warn' ? 'warn' : x.status === 'up' ? 'up' : 'off');
    return `<i class="is-${tone}"></i>`;
  }).join('');
}

function groupsPanel() {
  const groups = state.groups || [];
  const admin = can('admin');
  const rows = groups.map((group) => {
    const settings = iconUI.groupOf(groups, group.name);
    return `
    <tr data-name="${esc(group.name)}"${iconUI.colourAttr(settings)}${admin ? ' draggable="true"' : ''}>
      <td><span class="group-cell">
        ${admin ? `<span class="drag-grip" aria-hidden="true" title="${esc(t('groups.dragHint'))}">⠿</span>` : ''}
        <i class="group-dot" aria-hidden="true"></i>
        ${iconUI.groupIcon(settings) || '<span class="group-icon-blank" aria-hidden="true"></span>'}
        <b>${esc(group.name)}</b>
      </span></td>
      <td class="group-lamps" aria-hidden="true">${groupLamps(group.name)}</td>
      <td class="num"><span class="group-count">${group.sensor_count || 0}</span></td>
      <td class="row-actions">
        <button class="btn" data-action="group-edit" data-name="${esc(group.name)}"${denied('admin')}>${esc(t('common.edit'))}</button>
        <button class="btn btn-danger" data-action="group-forget" data-name="${esc(group.name)}"${denied('admin')}>${esc(t('groups.forget'))}</button>
      </td>
    </tr>`;
  }).join('');

  return `
    <section class="panel" id="groups-panel" data-panel="groups" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('groups.title'))}</h2>
        <p class="panel-hint">${esc(t('groups.hint'))}</p>
      </div>
      ${groups.length ? `
      <div class="table-wrap">
        <table class="data-table groups-table">
          <thead><tr>
            <th>${esc(t('sensor.group'))}</th>
            <th></th>
            <th class="num">${esc(t('settings.sensors'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : emptyBlock(t('groups.empty'))}
      <div class="form-actions">
        <button class="btn btn-primary" data-action="group-new"${denied('admin')}>${esc(t('groups.new'))}</button>
      </div>
    </section>`;
}

/**
 * tagsPanel is groupsPanel's twin for tags. A tag is a word in a sensor's
 * comma-separated list, and the settings are what a word cannot say: the symbol,
 * the colour and the place in the order.
 */
function tagsPanel() {
  const tags = state.tags || [];
  const rows = tags.map((tag) => {
    const settings = iconUI.groupOf(tags, tag.name);
    return `
    <tr data-name="${esc(tag.name)}"${iconUI.colourAttr(settings)}>
      <td><span class="group-cell">
        <i class="group-dot" aria-hidden="true"></i>
        ${iconUI.groupIcon(settings)}
        <b>${esc(tag.name)}</b>
      </span></td>
      <td class="num">${tag.sensor_count || 0}</td>
      <td class="row-actions">
        <button class="btn" data-action="tag-edit" data-name="${esc(tag.name)}"${denied('admin')}>${esc(t('common.edit'))}</button>
        <button class="btn btn-danger" data-action="tag-forget" data-name="${esc(tag.name)}"${denied('admin')}>${esc(t('tags.forget'))}</button>
      </td>
    </tr>`;
  }).join('');

  return `
    <section class="panel" id="tags-panel" data-panel="tags" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('tags.title'))}</h2>
        <p class="panel-hint">${esc(t('tags.hint'))}</p>
      </div>
      ${tags.length ? `
      <div class="table-wrap">
        <table class="data-table groups-table">
          <thead><tr>
            <th>${esc(t('sensor.tags'))}</th>
            <th class="num">${esc(t('settings.sensors'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : emptyBlock(t('tags.emptyBody'))}
      <div class="form-actions">
        <button class="btn btn-primary" data-action="tag-new"${denied('admin')}>${esc(t('tags.new'))}</button>
      </div>
    </section>`;
}

/**
 * metricsPanel manages the read-only token a Prometheus scraper uses.
 *
 * The token is shown rather than hidden: it is a credential, but one that can do
 * nothing except read the numbers on /metrics, and a scraper's configuration is
 * somewhere the person setting it up has to copy it to.
 */
function metricsPanel() {
  if (!can('admin')) return '';
  const token = state.metricsToken || '';
  const endpoint = `${location.origin}/metrics`;
  return `
    <section class="panel" id="metrics-panel" data-panel="metrics" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('metrics.title'))}</h2>
        <p class="panel-hint">${esc(t('metrics.hint'))}</p>
      </div>
      ${token ? `
      <label class="field"><span>${esc(t('metrics.token'))}</span>
        <input id="metrics-token" type="text" readonly value="${esc(token)}" spellcheck="false"></label>
      <p class="muted small">${esc(t('metrics.example', { url: endpoint }))}</p>
      <div class="form-actions">
        <button class="btn" data-action="metrics-copy">${esc(t('settings.copy'))}</button>
        <button class="btn" data-action="metrics-rotate">${esc(t('metrics.rotate'))}</button>
        <button class="btn btn-danger" data-action="metrics-disable">${esc(t('metrics.disable'))}</button>
      </div>` : `
      <p class="muted small">${esc(t('metrics.off'))}</p>
      <div class="form-actions">
        <button class="btn btn-primary" data-action="metrics-rotate">${esc(t('metrics.enable'))}</button>
      </div>`}
      <p class="form-error" id="metrics-error"></p>
    </section>`;
}

async function rotateMetricsToken() {
  if (!confirmDialog(t('metrics.rotateConfirm'))) return;
  const data = await api('/api/metrics-token', { method: 'PUT' });
  state.metricsToken = data.token || '';
  await renderSettings();
  toast(t('metrics.rotated'));
}

async function disableMetricsToken() {
  if (!confirmDialog(t('metrics.disableConfirm'))) return;
  await api('/api/metrics-token', { method: 'DELETE' });
  state.metricsToken = '';
  await renderSettings();
  toast(t('metrics.disabled'));
}

/**
 * statusPanel is the public status page: the link, and what the link shows.
 *
 * The link and the page are two decisions. The link is a switch — generate,
 * rotate, switch off — and rotating it breaks every copy that was handed out, so
 * it cannot happen because somebody edited a title and pressed Save. The page
 * itself is the form under it, and it lives in state.statusPage.config until the
 * Save button sends it.
 */
/**
 * statusPreview is a small drawing of the public page as it stands: its title,
 * its verdict, and the first few sensors it publishes. It is drawn here rather
 * than framed, so it needs nothing from the page and follows every edit in the
 * panel the next time the panel is drawn.
 */
function statusPreview(page, cfg, url) {
  const ids = (cfg.sections || []).flatMap((x) => (x.sensors || []).map((e) => e.id));
  const published = ids.map((id) => state.sensors.find((x) => x.id === id)).filter(Boolean);
  const downs = published.filter((x) => x.status === 'down' && !x.excuse);
  const warns = published.filter((x) => x.status === 'warn' && !x.excuse);
  const down = downs.length;
  const warn = warns.length;
  const tone = !published.length ? 'off' : down ? 'down' : warn ? 'warn' : 'up';
  const verdict = !published.length ? t('status.previewEmpty')
    : down === 1 ? t('verdict.oneDown', { name: downs[0].name })
    : down ? t('verdict.manyDown', { count: down })
    : warn === 1 ? t('verdict.oneWarn', { name: warns[0].name })
    : warn ? t('verdict.manyWarn', { count: warn }) : t('verdict.allGood');
  const strip = (x) => Array.from({ length: 16 }, (_, i) =>
    `<i class="${i === 15 && x.status !== 'up' ? `is-${x.status}` : ''}"></i>`).join('');
  const rows = published.slice(0, 4).map((x) => `
    <div class="sp-row"><span class="sp-name">${esc(x.name)}</span><span class="sp-strip">${strip(x)}</span></div>`).join('');
  return `
    <div class="status-preview${page.enabled ? '' : ' is-off'}" data-tone="${tone}" aria-hidden="true">
      <div class="sp-bar"><i></i><i></i><i></i><span>${esc(url ? url.replace(/^https?:\/\//, '').slice(0, 42) + '…' : t('status.previewOff'))}</span></div>
      <div class="sp-body">
        <div class="sp-title">${esc(cfg.title || t('status.title'))}</div>
        <div class="sp-banner">${esc(verdict)}</div>
        ${rows}
        ${published.length > 4 ? `<div class="sp-more">+${published.length - 4}</div>` : ''}
      </div>
    </div>`;
}

function statusPanel() {
  if (!can('admin')) return '';
  const page = state.statusPage || { enabled: false, token: '', config: null };
  const cfg = statusConfig();
  const url = page.token ? `${location.origin}/status/${page.token}` : '';
  return `
    <section class="panel" id="status-panel" data-panel="status" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('status.title'))}</h2>
        <p class="panel-hint">${esc(t('status.hint'))}</p>
      </div>
      ${statusPreview(page, cfg, url)}
      ${page.enabled ? `
      <label class="field"><span>${esc(t('status.link'))}</span>
        <input id="status-url" type="text" readonly value="${esc(url)}" spellcheck="false"></label>
      <div class="form-actions">
        <button class="btn" data-action="status-copy">${esc(t('status.copy'))}</button>
        <a class="btn" href="${esc(url)}" target="_blank" rel="noopener noreferrer">${esc(t('status.open'))}</a>
        <button class="btn" data-action="status-rotate">${esc(t('status.rotate'))}</button>
        <button class="btn btn-danger" data-action="status-disable">${esc(t('status.disable'))}</button>
      </div>` : `
      <p class="muted small">${esc(t('status.off'))}</p>
      <div class="form-actions">
        <button class="btn btn-primary" data-action="status-enable">${esc(t('status.enable'))}</button>
      </div>`}

      <h3 class="section-title">${esc(t('status.pageTitle'))}</h3>
      <div class="grid-2">
        <label class="field"><span>${esc(t('status.titleLabel'))}</span>
          <input id="status-title" type="text" maxlength="80" value="${esc(cfg.title)}" autocomplete="off"></label>
        <label class="field"><span>${esc(t('status.subtitle'))}</span>
          <input id="status-subtitle" type="text" maxlength="240" value="${esc(cfg.subtitle || '')}" autocomplete="off"></label>
      </div>
      <div class="status-choice-row">
        ${statusChoice('theme', 'status.theme', cfg.theme, ['auto', 'light', 'dark'])}
        ${statusChoice('layout', 'status.layout', cfg.layout, STATUS_LAYOUTS)}
        ${statusAccents(cfg.accent)}
      </div>

      <fieldset class="field">
        <legend>${esc(t('status.branding'))}</legend>
        <div class="grid-2">
          <div class="field">
            <span>${esc(t('status.logo'))}</span>
            <div class="status-logo-field">${iconUI.iconFieldMarkup(cfg.logo || '', { name: 'status_logo', compact: true })}</div>
          </div>
          <label class="field"><span>${esc(t('status.background'))}</span>
            <input id="status-background" type="url" maxlength="500" value="${esc(cfg.background_url || '')}"
                   placeholder="https://…" autocomplete="off" spellcheck="false"></label>
        </div>
        ${statusDimChoice(cfg.background_dim ?? 60)}
        ${statusBackgroundMarkup()}
        <p class="muted small">${esc(t('status.backgroundHint'))}</p>
      </fieldset>

      <fieldset class="field">
        <legend>${esc(t('status.show'))}</legend>
        <div class="status-toggles">
          ${statusToggle('show_uptime_24', cfg.show_uptime_24, t('status.showUptime24'))}
          ${statusToggle('show_uptime_7', cfg.show_uptime_7, t('status.showUptime7'))}
          ${statusToggle('show_uptime_30', cfg.show_uptime_30, t('status.showUptime30'))}
          ${statusToggle('show_uptime_strip', cfg.show_uptime_strip, t('status.showUptimeStrip'))}
          ${statusToggle('show_response_time', cfg.show_response_time, t('status.showResponseTime'))}
          ${statusToggle('show_last_check', cfg.show_last_check, t('status.showLastCheck'))}
          ${statusToggle('show_heartbeat', cfg.show_heartbeat, t('status.showHeartbeat'))}
          ${statusToggle('show_logos', cfg.show_logos, t('status.showLogos'))}
          ${statusToggle('show_incidents', cfg.show_incidents, t('status.showIncidents'))}
          ${statusToggle('show_causes', cfg.show_causes, t('status.showCauses'))}
        </div>
        <div class="status-choice-row">
          ${statusChoice('history', 'status.history', String(cfg.history_days), ['30', '60', '90'])}
        </div>
        <p class="muted small">${esc(t('status.chartsHint'))}</p>
      </fieldset>

      <fieldset class="field">
        <legend>${esc(t('status.notices'))}</legend>
        <p class="muted small">${esc(t('status.noticesHint'))}</p>
        <div class="status-notices" id="status-notices">${statusNoticesMarkup(cfg)}</div>
        <button class="btn btn-small" type="button" data-status-add-notice>+ ${esc(t('status.noticeAdd'))}</button>
      </fieldset>

      <fieldset class="field">
        <legend>${esc(t('status.sections'))}</legend>
        <p class="muted small">${esc(t('status.sectionsHint'))}</p>
        <div class="status-sections" id="status-sections">${statusSectionsMarkup(cfg)}</div>
        <div class="form-actions">
          <button class="btn btn-small" type="button" data-status-add-section>+ ${esc(t('status.sectionAdd'))}</button>
          <button class="btn btn-ghost btn-small" type="button" data-status-from-groups>${esc(t('status.fromGroups'))}</button>
        </div>
      </fieldset>

      <div class="form-actions">
        <button class="btn btn-primary" data-action="status-save">${esc(t('status.save'))}</button>
      </div>
      <p class="form-error" id="status-error"></p>
    </section>`;
}

// LAYOUTS is the layouts the page offers; the labels are status.layout.<name>.
const STATUS_LAYOUTS = ['charts', 'list', 'cards', 'compact'];

/** statusConfig is the page being edited, with the server's defaults filled in. */
function statusConfig() {
  const cfg = state.statusPage?.config;
  if (!cfg) {
    return {
      title: 'Status', subtitle: '', theme: 'auto', accent: 'azure', layout: 'charts',
      show_logos: true, show_uptime_24: true, show_uptime_7: true, show_uptime_30: true,
      show_uptime_strip: true, show_response_time: true, history_days: 90,
      show_last_check: true, show_heartbeat: true, show_incidents: true, show_causes: false,
      incident_days: 30, logo: '', background_url: '', background_dim: 60,
      notices: [], sections: [],
    };
  }
  if (!Array.isArray(cfg.sections)) cfg.sections = [];
  return cfg;
}

/**
 * statusChoice is one row of chips over a radio group. The radios are native so
 * that the keyboard and the form state work the way they do everywhere else.
 */
function statusChoice(kind, labelKey, current, values) {
  return `<div class="status-choice" role="group" aria-label="${esc(t(labelKey))}">
    <span class="status-choice-label">${esc(t(labelKey))}</span>
    <div class="choice-group">${values.map((value) => `
      <label class="chip chip-choice"><input type="radio" name="status-${kind}" value="${value}"
        data-status-${kind}${value === current ? ' checked' : ''}><span>${esc(t(`status.${kind}.${value}`))}</span></label>`).join('')}
    </div></div>`;
}

/** statusAccents is the colour row, drawn with the colour it applies. */
function statusAccents(current) {
  return `<div class="status-choice" role="group" aria-label="${esc(t('status.accent'))}">
    <span class="status-choice-label">${esc(t('status.accent'))}</span>
    <div class="choice-group">${ACCENTS.map((accent) => `
      <label class="chip chip-choice status-swatch"><input type="radio" name="status-accent" value="${accent}"
        data-status-accent${accent === current ? ' checked' : ''}><i class="swatch sw-${accent}" aria-hidden="true"></i><span>${esc(t(`status.colour.${accent}`))}</span></label>`).join('')}
    </div></div>`;
}

/** statusBackgroundLimits is what the server says the upload may be. */
function statusBackgroundLimits() {
  return state.statusPage?.limits || {
    max_bytes: 12 << 20,
    max_side: 4096,
    media_types: ['image/png', 'image/jpeg', 'image/gif'],
  };
}

/** statusBackgroundMarkup draws the upload, its preview and its removal. */
function statusBackgroundMarkup() {
  const bg = state.statusPage?.background || null;
  const limits = statusBackgroundLimits();
  const mib = Math.round(limits.max_bytes / (1 << 20));
  return `
    <div class="status-background" id="status-background-panel">
      <div class="status-background-head">
        <label class="btn btn-ghost status-upload">
          <input type="file" data-status-bg-upload hidden
                 accept="${esc((limits.media_types || []).join(','))}">
          ${esc(t('status.backgroundUpload'))}
        </label>
        <span class="muted small">${esc(t('status.backgroundUploadHint', { side: limits.max_side, mib }))}</span>
      </div>
      ${bg ? `
      <div class="status-background-current">
        <img class="status-bg-preview" src="/api/status-background?v=${encodeURIComponent(bg.digest)}" alt="">
        <div class="status-background-meta">
          <span id="status-bg-meta">${esc(t('status.backgroundMeta', {
            width: bg.width, height: bg.height, type: bg.media_type, size: C.fmtBytes(bg.size),
          }))}</span>
          <button type="button" class="btn btn-danger btn-small"
                  data-action="status-background-remove">${esc(t('status.backgroundRemove'))}</button>
        </div>
      </div>` : ''}
      <p class="form-error" id="status-background-error" role="alert"></p>
    </div>`;
}

/** uploadStatusBackground sends one chosen file; the API validates it with the
 *  larger background limits and stores it in the database. */
async function uploadStatusBackground(file) {
  const limits = statusBackgroundLimits();
  const error = $('#status-background-error');
  if (error) error.textContent = '';
  if (file.size > limits.max_bytes) {
    if (error) {
      error.textContent = t('status.backgroundTooLarge', { mib: Math.round(limits.max_bytes / (1 << 20)) });
    }
    const input = $('[data-status-bg-upload]');
    if (input) input.value = '';
    return;
  }
  const panel = $('#status-background-panel');
  if (panel) panel.classList.add('is-busy');
  try {
    const body = new FormData();
    body.append('file', file, file.name);
    const data = await api('/api/status-background', { method: 'POST', body, timeout: 120000 });
    collectStatusIcons();
    if (!state.statusPage) state.statusPage = { enabled: false, token: '', config: null };
    state.statusPage.background = data;
    await renderSettings();
    toast(t('status.backgroundUploaded'));
  } catch (err) {
    if (error) error.textContent = err.message;
    else toast(err.message, 'error');
    const input = $('[data-status-bg-upload]');
    if (input) input.value = '';
  } finally {
    if (panel) panel.classList.remove('is-busy');
  }
}

/** removeStatusBackground falls back to the configured URL, or to no image. */
async function removeStatusBackground() {
  if (!confirmDialog(t('status.backgroundRemoveConfirm'))) return;
  try {
    await api('/api/status-background', { method: 'DELETE' });
    collectStatusIcons();
    if (state.statusPage) state.statusPage.background = null;
    await renderSettings();
    toast(t('status.backgroundRemoved'));
  } catch (err) {
    const error = $('#status-background-error');
    if (error) error.textContent = err.message;
    else toast(err.message, 'error');
  }
}

/** statusDimChoice is the overlay strength over the background image. */
function statusDimChoice(current) {
  const options = [0, 30, 60, 85];
  return `<div class="status-choice" role="group" aria-label="${esc(t('status.backgroundDim'))}">
    <span class="status-choice-label">${esc(t('status.backgroundDim'))}</span>
    <div class="choice-group">${options.map((value) => `
      <label class="chip chip-choice"><input type="radio" name="status-dim" value="${value}"
        data-status-dim${Number(current) === value ? ' checked' : ''}><span>${esc(t(`status.dim.${value}`))}</span></label>`).join('')}
    </div></div>`;
}

function statusToggle(key, checked, label) {
  return `<label class="chip chip-choice status-toggle"><input type="checkbox"
    data-status-show="${esc(key)}"${checked ? ' checked' : ''}><span>${esc(label)}</span></label>`;
}

// QUICK_NOTICE_ICONS are the signs a status message usually wants. The full
// picker is still beside them; these are the ones worth one press.
const QUICK_NOTICE_ICONS = [
  '', 'builtin:info', 'builtin:warning', 'builtin:error',
  'builtin:success', 'builtin:help', 'builtin:maintenance', 'builtin:bell',
];

/** statusNoticesMarkup draws the messages at the top of the page. */
function statusNoticesMarkup(cfg) {
  const notices = cfg.notices || [];
  if (!notices.length) {
    return `<p class="muted small" id="status-no-notices">${esc(t('status.noNotices'))}</p>`;
  }
  return notices.map((notice, index) => `
    <div class="status-notice" data-notice="${index}">
      <div class="status-notice-head">
        ${iconUI.iconFieldMarkup(notice.icon || '', { name: `notice_icon_${index}`, compact: true })}
        <input type="text" data-notice-text="${index}" maxlength="280"
               value="${esc(notice.text || '')}" placeholder="${esc(t('status.noticePlaceholder'))}"
               aria-label="${esc(t('status.noticeText'))}">
        <button class="btn btn-ghost btn-small" type="button" data-notice-remove="${index}"
                aria-label="${esc(t('status.noticeRemove'))}" title="${esc(t('status.noticeRemove'))}">✕</button>
      </div>
      <div class="status-notice-icons" role="group" aria-label="${esc(t('status.noticeIcon'))}">
        ${QUICK_NOTICE_ICONS.map((ref) => `
          <button type="button" class="btn btn-ghost btn-small status-icon-pick${(notice.icon || '') === ref ? ' is-current' : ''}"
                  data-notice-icon="${index}" data-icon-ref="${ref}"
                  aria-pressed="${(notice.icon || '') === ref ? 'true' : 'false'}"
                  title="${esc(ref ? iconUI.iconLabel(ref) : t('icons.none'))}">
            ${ref ? iconUI.iconMarkup(ref, { size: 16 }) : esc(t('icons.none'))}
          </button>`).join('')}
      </div>
      <div class="choice-group">${['', ...ACCENTS].map((colour) => `
        <label class="chip chip-choice status-swatch"><input type="radio" name="notice-colour-${index}"
          value="${colour}" data-notice-colour="${index}"${(notice.colour || '') === colour ? ' checked' : ''}><i class="swatch ${colour ? `sw-${colour}` : 'sw-accent'}" aria-hidden="true"></i><span>${esc(colour ? t(`status.colour.${colour}`) : t('status.sectionAccent'))}</span></label>`).join('')}
      </div>
    </div>`).join('');
}

function renderStatusNotices() {
  const box = $('#status-notices');
  if (box) box.innerHTML = statusNoticesMarkup(statusConfig());
}

/** collectStatusIcons reads the icon pickers, which change without an input
 *  event on the row itself, back into the page being edited. */
function collectStatusIcons() {
  const cfg = statusConfig();
  const logo = $('input[name="status_logo"]');
  if (logo) cfg.logo = logo.value;
  cfg.notices = (cfg.notices || []).map((notice, index) => {
    const input = $(`input[name="notice_icon_${index}"]`);
    return input ? { ...notice, icon: input.value } : notice;
  });
  cfg.sections = (cfg.sections || []).map((section, index) => {
    const input = $(`input[name="section_icon_${index}"]`);
    return input ? { ...section, icon: input.value } : section;
  });
}

/** statusSectionsFromGroups builds one section per dashboard group, with the
 *  group's own icon and colour and every sensor it holds. */
function statusSectionsFromGroups() {
  const byGroup = new Map();
  for (const sensor of state.sensors) {
    const name = sensor.group || '';
    if (!byGroup.has(name)) byGroup.set(name, []);
    byGroup.get(name).push(sensor);
  }
  const rank = (name) => iconUI.groupOf(state.groups, name)?.sort_order ?? 0;
  const names = [...byGroup.keys()].sort((a, b) => {
    if (!a || !b) return a ? -1 : 1;
    const ra = rank(a);
    const rb = rank(b);
    if (ra !== rb) return ra - rb;
    return a.localeCompare(b);
  });
  return names.map((name) => {
    const settings = iconUI.groupOf(state.groups, name);
    return {
      title: name,
      icon: settings?.icon || '',
      colour: settings?.colour || '',
      sensors: byGroup.get(name).slice()
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((sensor) => ({ id: sensor.id })),
    };
  });
}

/** statusSectionsMarkup draws the sections in their order. */
function statusSectionsMarkup(cfg) {
  if (!cfg.sections.length) {
    return `<p class="muted small" id="status-no-sections">${esc(t('status.noSections'))}</p>`;
  }
  return cfg.sections.map((section, index) => `
    <div class="status-section" data-section="${index}">
      <div class="status-section-head">
        ${iconUI.iconFieldMarkup(section.icon || '', { name: `section_icon_${index}`, compact: true })}
        <input type="text" data-section-title="${index}" maxlength="80"
               value="${esc(section.title || '')}" placeholder="${esc(t('status.sectionPlaceholder'))}"
               aria-label="${esc(t('status.sectionTitle'))}">
        <button class="btn btn-ghost btn-small" type="button" data-section-up="${index}"
                ${index === 0 ? 'disabled' : ''} aria-label="${esc(t('status.sectionUp'))}" title="${esc(t('status.sectionUp'))}">↑</button>
        <button class="btn btn-ghost btn-small" type="button" data-section-down="${index}"
                ${index === cfg.sections.length - 1 ? 'disabled' : ''} aria-label="${esc(t('status.sectionDown'))}" title="${esc(t('status.sectionDown'))}">↓</button>
        <button class="btn btn-ghost btn-small" type="button" data-section-remove="${index}"
                aria-label="${esc(t('status.sectionRemove'))}" title="${esc(t('status.sectionRemove'))}">✕</button>
      </div>
      <div class="status-section-meta">
        <div class="choice-group">${['', ...ACCENTS].map((colour) => `
          <label class="chip chip-choice status-swatch"><input type="radio" name="section-colour-${index}"
            value="${colour}" data-section-colour="${index}"${(section.colour || '') === colour ? ' checked' : ''}><i class="swatch ${colour ? `sw-${colour}` : 'sw-accent'}" aria-hidden="true"></i><span>${esc(colour ? t(`status.colour.${colour}`) : t('status.sectionAccent'))}</span></label>`).join('')}
        </div>
        <button class="btn btn-small" type="button" data-section-sensors="${index}">${esc(t('status.sectionSensors', { count: (section.sensors || []).length }))}</button>
      </div>
    </div>`).join('');
}

/** renderStatusSections redraws only the group of sections, not the whole form. */
function renderStatusSections() {
  const box = $('#status-sections');
  if (box) box.innerHTML = statusSectionsMarkup(statusConfig());
}

/** loadStatusPage fetches the link and the page configuration. */
async function loadStatusPage() {
  if (!can('admin')) {
    state.statusPage = null;
    return;
  }
  const data = await api('/api/status-page');
  state.statusPage = {
    enabled: !!data.enabled,
    token: data.token || '',
    config: data.config || null,
    background: data.background_upload || null,
    limits: data.background_limits || null,
  };
}

// statusAssignSection is the section the sensor picker is editing.
let statusAssignSection = -1;

/** openStatusSensors picks the sensors of one section. */
function openStatusSensors(index) {
  const cfg = statusConfig();
  const section = cfg.sections[index];
  if (!section) return;
  statusAssignSection = index;
  const chosen = new Set((section.sensors || []).map((entry) => Number(entry.id)));
  const byGroup = new Map();
  for (const sensor of state.sensors) {
    const key = sensor.group || '';
    if (!byGroup.has(key)) byGroup.set(key, []);
    byGroup.get(key).push(sensor);
  }
  const names = [...byGroup.keys()].sort((a, b) => {
    if (!a || !b) return a ? -1 : 1;
    return a.localeCompare(b);
  });
  $('#status-sensors-title').textContent = section.title
    ? t('status.assignTitle', { title: section.title })
    : t('status.assignTitleUntitled');
  $('#status-sensors-pick').innerHTML = names.map((name, groupIndex) => {
    const list = byGroup.get(name).slice().sort((a, b) => a.name.localeCompare(b.name));
    return `<section class="status-group" data-status-group="${groupIndex}">
      <h4><label class="status-group-all"><input type="checkbox" data-assign-group="${groupIndex}"> <span>${esc(name || t('sensor.groupNone'))}</span></label></h4>
      ${list.map((sensor) => `
        <label class="status-pick">
          <input type="checkbox" data-assign-sensor="${sensor.id}"${chosen.has(Number(sensor.id)) ? ' checked' : ''}>
          ${iconUI.iconMarkup(sensor.icon, { size: 16, cls: 'icon-lead' })}<span>${esc(sensor.name)}</span>
          ${sensor.enabled === false ? `<span class="pill st-paused">${esc(t('status.paused'))}</span>` : ''}
        </label>`).join('')}
    </section>`;
  }).join('');
  const search = $('#status-sensors-search');
  if (search) search.value = '';
  filterStatusAssign('');
  syncStatusAssignCount();
  $('#modal-status-sensors').showModal();
}

function syncStatusAssignCount() {
  const count = $$('#status-sensors-pick [data-assign-sensor]:checked').length;
  const apply = $('#status-sensors-apply');
  if (apply) apply.textContent = t('status.assignApply', { count });
  // A group's own box shows whether all, some or none of its sensors are ticked.
  for (const group of $$('#status-sensors-pick [data-status-group]')) {
    const boxes = $$('input[data-assign-sensor]', group);
    const checked = boxes.filter((box) => box.checked).length;
    const head = $('input[data-assign-group]', group);
    if (!head) continue;
    head.checked = boxes.length > 0 && checked === boxes.length;
    head.indeterminate = checked > 0 && checked < boxes.length;
  }
}

function filterStatusAssign(query) {
  const needle = String(query || '').trim().toLowerCase();
  for (const group of $$('#status-sensors-pick [data-status-group]')) {
    let shown = 0;
    for (const row of $$('.status-pick', group)) {
      const hit = !needle || row.textContent.toLowerCase().includes(needle);
      row.hidden = !hit;
      if (hit) shown += 1;
    }
    group.hidden = shown === 0;
  }
}

function applyStatusSensors() {
  collectStatusIcons();
  const cfg = statusConfig();
  const section = cfg.sections[statusAssignSection];
  if (!section) return;
  const previous = new Map((section.sensors || []).map((entry) => [Number(entry.id), entry]));
  const ids = $$('#status-sensors-pick [data-assign-sensor]:checked').map((el) => Number(el.dataset.assignSensor));
  section.sensors = ids.map((id) => previous.get(id) || { id });
  $('#modal-status-sensors').close();
  renderStatusSections();
}

async function saveStatusPage() {
  const error = $('#status-error');
  if (error) error.textContent = '';
  collectStatusIcons();
  try {
    const data = await api('/api/status-page', {
      method: 'PUT',
      body: { config: statusConfig() },
    });
    state.statusPage = {
      enabled: !!data.enabled,
      token: data.token || '',
      config: data.config || null,
      background: data.background_upload || null,
      limits: data.background_limits || state.statusPage?.limits || null,
    };
    await renderSettings();
    toast(t('status.saved'));
  } catch (err) {
    if (error) error.textContent = err.message;
    else toast(err.message, 'error');
  }
}

async function setStatusToken(method) {
  const data = await api('/api/status-token', { method });
  state.statusPage = {
    enabled: !!data.enabled,
    token: data.token || '',
    // Keep unsaved edits; the link is a separate decision from the page.
    config: state.statusPage?.config || data.config || null,
    background: state.statusPage?.background || data.background_upload || null,
    limits: state.statusPage?.limits || data.background_limits || null,
  };
  await renderSettings();
}

// --- dragging the group order ----------------------------------------------

let draggedGroup = '';

// The rows in Settings and the headings on the dashboard are the same kind of
// item: both carry a group's name, and both can be dragged into a new order. One
// set of handlers serves them, so the two places cannot drift apart.
const GROUP_DRAG_ITEMS = '#groups-panel tbody tr[data-name], #groups [data-group-heading]';

function groupDragItem(node) {
  return node.closest(GROUP_DRAG_ITEMS);
}

function groupItemName(item) {
  return item?.dataset.name || item?.dataset.groupHeading || '';
}

function clearGroupDrag() {
  draggedGroup = '';
  for (const item of $$(GROUP_DRAG_ITEMS)) item.classList.remove('dragging', 'drag-over');
}

function onGroupDragStart(event) {
  const item = groupDragItem(event.target);
  if (!item || !can('admin')) return;
  draggedGroup = groupItemName(item);
  item.classList.add('dragging');
  if (event.dataTransfer) {
    event.dataTransfer.setData('text/plain', draggedGroup);
    event.dataTransfer.effectAllowed = 'move';
  }
}

function onGroupDragOver(event) {
  const item = groupDragItem(event.target);
  if (!item || !draggedGroup || groupItemName(item) === draggedGroup) return;
  event.preventDefault();
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
  for (const other of $$(GROUP_DRAG_ITEMS)) other.classList.remove('drag-over');
  item.classList.add('drag-over');
}

async function onGroupDrop(event) {
  const target = groupDragItem(event.target);
  const targetName = groupItemName(target);
  if (!target || !draggedGroup || targetName === draggedGroup) return;
  event.preventDefault();

  // The full order, not just the rows on screen: the dashboard shows only the
  // groups that have sensors, and a settings-only group must keep its place
  // rather than be handed a colliding number.
  const names = (state.groups || []).map((g) => g.name);
  for (const item of $$(GROUP_DRAG_ITEMS)) {
    const name = groupItemName(item);
    if (name && !names.includes(name)) names.push(name);
  }
  const from = names.indexOf(draggedGroup);
  const to = names.indexOf(targetName);
  if (from < 0 || to < 0) return;
  const moved = names[from];
  names.splice(from, 1);
  // Drop before the row or heading it was released on, which is where the line is.
  names.splice(from < to ? to - 1 : to, 0, moved);
  clearGroupDrag();
  await saveGroupOrder(names);
}

/**
 * saveGroupOrder writes the whole order, not just the moved row.
 *
 * A gap or a duplicate in the numbers would silently fall back to the alphabet
 * for the rows it leaves at zero, so every row gets its index. Groups without a
 * settings row get one: the order is now something somebody chose for them too.
 */
async function saveGroupOrder(names) {
  try {
    await Promise.all(names.map((name, index) =>
      api(`/api/groups/${encodeURIComponent(name)}`, {
        method: 'PUT',
        body: { sort_order: index },
      })));
    await afterLabelChange('group');
    toast(t('groups.reordered'));
  } catch (err) {
    toast(err.message, 'error');
    await renderSettings();
  }
}

/**
 * mapPanel is the tile source, and the sentence that has to be read with it.
 *
 * Empty is the default and it means "off" rather than "not set": the map draws the
 * coastline that shipped in the binary and no request leaves the machine. So the note
 * under the fields is not a footnote — it says what entering an address here costs,
 * and that is the decision this panel exists to make deliberate.
 */
function mapPanel() {
  const map = (state.settings && state.settings.map) || {};
  const admin = can('admin');
  return `
    <section class="panel" id="map-panel" data-panel="map" data-group="look">
      <div class="panel-head">
        <h2>${esc(t('settings.map'))}</h2>
        <p class="panel-hint">${esc(t('settings.mapHint'))}</p>
      </div>
      <label class="field"><span>${esc(t('settings.tileUrl'))}</span>
        <input name="tile_url" value="${esc(map.tile_url || '')}"
               placeholder="${esc(map.default_tile_url || '')}"${admin ? '' : ' disabled'}></label>
      <p class="muted small">${esc(t('settings.tileHint'))}</p>
      <label class="field"><span>${esc(t('settings.tileAttribution'))}</span>
        <input name="attribution" value="${esc(map.attribution || '')}"${admin ? '' : ' disabled'}></label>
      <label class="field check"><input type="checkbox" name="borders"
             ${map.borders === 'off' ? '' : 'checked'}${admin ? '' : ' disabled'}>
        <span>${esc(t('settings.mapBorders'))}</span></label>
      <p class="muted small">${esc(t('settings.mapBordersHint'))}</p>
      <p class="muted small">${esc(t('settings.tilePrivacy'))}</p>
      <div class="form-actions">
        <button class="btn btn-primary" data-action="map-save"${denied('admin')}>${esc(t('common.save'))}</button>
      </div>
    </section>`;
}

/**
 * openSiteDialog is the small dialog behind "New site", "Edit", and the sensor
 * form's "New site…" entry.
 *
 * The two callers want different things after it closes, so it takes them as
 * options rather than guessing: `onSaved` gets the name of a place that was made,
 * `onClosed` runs when the window went away without one — which is how the sensor
 * form knows to put its picker back to "No site". `hint` is the line that says
 * where the window came from, because a dialog that appears over another one
 * without saying why reads like a mistake.
 */
function openSiteDialog(existing, { onSaved, onClosed, hint } = {}) {
  const site = existing || { name: '', kind: 'local', lat: null, lon: null, icon: '' };
  const coord = (value) => (value === null || value === undefined ? '' : String(value));
  const form = $('#site-form');
  const dialog = $('#modal-site');
  delete form.dataset.saved;
  siteModal.open({
    title: existing ? t('sites.edit') : t('sites.new'),
    mode: 'site',
    id: existing ? existing.name : '',
    body: `
      ${hint ? `<p class="muted small sheet-note">${esc(hint)}</p>` : ''}
      <label class="field"><span>${esc(t('sites.name'))}</span>
        <input type="text" name="site_name" value="${esc(site.name)}" maxlength="64" required></label>
      <p class="muted small adv-hide">${esc(t('sites.nameHint'))}</p>
      ${choiceGroup('kind', site.kind, [
        { value: 'local', label: t('sites.kind.local') },
        { value: 'external', label: t('sites.kind.external') },
      ], esc(t('sites.kind')))}
      <div class="field adv-hide"><span>${withHelp(t('icons.label'), 'help.sites.icon')}</span>
        ${iconUI.iconFieldMarkup(site.icon || '')}</div>
      ${placeUI.markup()}
      <div class="grid-2">
        <label class="field"><span>${esc(t('sites.latitude'))}</span>
          <input name="lat" type="number" step="any" min="-90" max="90" value="${esc(coord(site.lat))}"></label>
        <label class="field"><span>${esc(t('sites.longitude'))}</span>
          <input name="lon" type="number" step="any" min="-180" max="180" value="${esc(coord(site.lon))}"></label>
      </div>
      <p class="muted small">${esc(t('sites.coordsHint'))}</p>`,
  });
  // The dialog element outlives every opening, so this listener is added per
  // opening and taken off again by the first close: a listener left behind would
  // run once for every window that has been closed before.
  // After open(), because the map measures its host and a closed dialog has no size.
  // The other places say where a new one is likely to be.
  const map = (state.settings && state.settings.map) || {};
  const stopPicker = placeUI.mount(form, {
    tileURL: map.tile_url || '',
    attribution: map.attribution || '',
    borders: map.borders !== 'off',
    near: state.sites || [],
  });
  const settled = () => {
    dialog.removeEventListener('close', settled);
    stopPicker();
    const name = form.dataset.saved;
    if (name) onSaved?.(name);
    else onClosed?.();
  };
  dialog.addEventListener('close', settled);
}

/**
 * readSiteForm turns the dialog into what the API takes.
 *
 * Empty coordinates are left out entirely rather than sent as zero: the server
 * reads a missing pair as "not placed" and 0/0 as the Gulf of Guinea, and those
 * have to stay different things. Half a pair is sent as it is so that the server
 * refuses it and says why, instead of this quietly dropping the number somebody
 * typed.
 */
function readSiteForm(form) {
  const value = (name) => form.elements.namedItem(name).value.trim();
  const body = {
    name: value('site_name'),
    kind: value('kind'),
    icon: iconUI.readIconField(form),
  };
  const lat = value('lat');
  const lon = value('lon');
  if (lat !== '' || lon !== '') {
    body.lat = Number(lat);
    body.lon = Number(lon);
  }
  return body;
}

async function submitSite(form) {
  const previous = form.dataset.id;
  const body = readSiteForm(form);
  await api(previous ? `/api/sites/${encodeURIComponent(previous)}` : '/api/sites', {
    method: previous ? 'PUT' : 'POST',
    body,
  });
  // What the window's own close listener reads: the name of the place this
  // dialog just saved, so a caller can put it to use after the window is gone.
  form.dataset.saved = body.name;
  await afterSiteChange();
  toast(previous ? t('sites.updated') : t('sites.created'));
}

/**
 * removeSite deletes a site, and turns the refusal into the next question.
 *
 * The server answers 409 with the number of sensors still on the site, because
 * deleting it is not the only way out — leaving those sensors without a place is
 * often what was meant, and it is one more click rather than a trip to each
 * sensor to move it first.
 */
async function removeSite(site) {
  const count = site.sensor_count || 0;
  if (!confirmDialog(t(count ? 'sites.deleteConfirmUnassign' : 'sites.deleteConfirm',
    { name: site.name, count }))) return;
  try {
    await api(`/api/sites/${encodeURIComponent(site.name)}`, { method: 'DELETE' });
    await afterSiteChange();
    toast(t('sites.deleted'));
  } catch (err) {
    if (err.status !== 409) {
      toast(err.message, 'error');
      return;
    }
    if (!confirmDialog(t('sites.inUse', { count }))) return;
    try {
      await api(`/api/sites/${encodeURIComponent(site.name)}?unassign=1`, { method: 'DELETE' });
      await afterSiteChange();
      toast(t('sites.deleted'));
    } catch (again) {
      toast(again.message, 'error');
    }
  }
}

/**
 * afterSiteChange redraws everything a site can appear in.
 *
 * The dashboard draws the tree from the sites it was last given, so changing one
 * has to reach the summary as well as the panel — otherwise the tree keeps its
 * old shape until the next refresh and looks like the edit did not take.
 */
async function afterSiteChange() {
  await loadSites(true);
  await refresh({ background: true });
  await renderSettings();
}

// ---------------------------------------------------------------------------
// groups
// ---------------------------------------------------------------------------

/**
 * loadGroups reads the groups and what is known about them.
 *
 * The dashboard gets them with the summary; this is for the settings page opened
 * directly, where there is no summary behind it — a bookmark to Settings, or a
 * reload while the tab is already chosen.
 */
async function loadGroups(force = false) {
  if (state.groups.length && !force) return state.groups;
  const data = await api('/api/groups');
  state.groups = data.groups || [];
  // The colours come with the list, and are kept so that the editor offers exactly
  // what the server would accept. ACCENTS is what a build that has not heard from
  // this route yet falls back to, and the two are the same six names.
  if (data.accents && data.accents.length) state.accents = data.accents;
  return state.groups;
}

/**
 * loadTags reads the tag settings. Like groups, the list is the server's and is a
 * superset of the words on the sensors: a tag with no settings is still a tag.
 */
async function loadTags(force = false) {
  if (state.tags.length && !force) return state.tags;
  const data = await api('/api/tags');
  state.tags = data.tags || [];
  if (data.accents && data.accents.length) state.accents = data.accents;
  return state.tags;
}

/** loadReadKeys reads the read-only keys, for an administrator only. */
async function loadReadKeys() {
  state.readKeys = await api('/api/read-keys') || [];
  return state.readKeys;
}

/** loadInvites reads the invitations, for an administrator only. */
async function loadInvites() {
  state.invites = await api('/api/invites') || [];
  return state.invites;
}

/** inviteLink is the address the invited person opens. */
function inviteLink(token) {
  return `${location.origin}${location.pathname}#/invite/${token}`;
}

/**
 * invitesBlock is the invitations' part of the Users panel.
 *
 * The link is shown once, right after it is made, like a read-only key: only its
 * digest is kept. The list says what became of every link — still open, used by
 * whom, or expired — so an administrator can tell which one to withdraw.
 */
function invitesBlock() {
  const when = (iso) => esc(new Date(iso).toLocaleString(locale()));
  const now = Date.now();
  const fresh = state.newInvite;
  const rows = state.invites.map((inv) => {
    let status;
    if (inv.used_at) status = t('invites.usedBy', { name: inv.used_by, when: new Date(inv.used_at).toLocaleString(locale()) });
    else if (new Date(inv.expires_at).getTime() <= now) status = t('invites.expired');
    else status = t('invites.openUntil', { when: new Date(inv.expires_at).toLocaleString(locale()) });
    const open = !inv.used_at && new Date(inv.expires_at).getTime() > now;
    return `
      <tr>
        <td>${inv.note ? `<strong>${esc(inv.note)}</strong>` : '<span class="muted">—</span>'}</td>
        <td>${esc(t(`users.role.${inv.role}`))}</td>
        <td class="muted small">${esc(status)}</td>
        <td class="muted small">${when(inv.created_at)}</td>
        <td class="row-actions">${open ? `<button class="btn btn-small btn-danger" data-action="invite-withdraw" data-id="${inv.id}">${esc(t('invites.withdraw'))}</button>` : ''}</td>
      </tr>`;
  }).join('');
  return `
      <h3 class="section-title">${esc(t('invites.title'))}</h3>
      <p class="muted">${esc(t('invites.hint'))}</p>
      ${fresh ? `
      <div class="readkey-fresh" role="status">
        <p><strong>${esc(t('invites.created'))}</strong> ${esc(t('invites.onlyOnce', { when: new Date(fresh.invite.expires_at).toLocaleString(locale()) }))}</p>
        <div class="key-row">
          <code id="invite-link">${esc(inviteLink(fresh.token))}</code>
          <button class="btn btn-primary" data-action="invite-copy">${esc(t('settings.copy'))}</button>
        </div>
      </div>` : ''}
      ${state.invites.length ? `
      <div class="table-wrap">
        <table class="data-table invites-table">
          <thead><tr>
            <th>${esc(t('invites.note'))}</th>
            <th>${esc(t('users.role'))}</th>
            <th>${esc(t('invites.status'))}</th>
            <th>${esc(t('readKeys.createdAt'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : ''}
      <form id="invite-form" class="invite-form">
        <label class="field"><span>${esc(t('invites.note'))}</span>
          <input name="note" type="text" maxlength="64" placeholder="${esc(t('invites.notePlaceholder'))}" autocomplete="off"></label>
        <label class="field"><span>${esc(t('users.role'))}</span>
          <select name="role">
            ${['viewer', 'operator', 'admin'].map((r) => `<option value="${r}">${esc(t(`users.role.${r}`))}</option>`).join('')}
          </select></label>
        <label class="field"><span>${esc(t('invites.validFor'))}</span>
          <select name="days">
            ${[1, 7, 30].map((d) => `<option value="${d}"${d === 7 ? ' selected' : ''}>${esc(t('invites.days', { n: d }))}</option>`).join('')}
          </select></label>
        <button class="btn" type="submit">${esc(t('invites.create'))}</button>
      </form>`;
}

async function onInviteCreate(event) {
  event.preventDefault();
  const f = event.target.elements;
  try {
    state.newInvite = await api('/api/invites', {
      method: 'POST',
      body: { note: f.note.value.trim(), role: f.role.value, days: Number(f.days.value) },
    });
    await loadInvites();
    await renderSettings();
    $('#invite-link')?.closest('.readkey-fresh')?.scrollIntoView({ block: 'center' });
  } catch (err) {
    toast(err.message, 'error');
  }
}

/**
 * readKeysBlock is the read-only keys' part of the Access panel.
 *
 * A key is shown in full exactly once, in the box above the list, right after it
 * is made: the server keeps only its digest, so there is nothing to show later.
 * The list names each key and its last four characters, which is what tells "the
 * kitchen tablet" from "Home Assistant" when one has to be revoked.
 */
function readKeysBlock() {
  if (!can('admin')) return '';
  const when = (iso) => (iso ? esc(new Date(iso).toLocaleString(locale())) : esc(t('readKeys.never')));
  const fresh = state.newReadKey;
  const rows = state.readKeys.map((k) => `
      <tr data-id="${k.id}">
        <td><strong>${esc(k.name)}</strong></td>
        <td><code>…${esc(k.hint)}</code></td>
        <td class="muted small">${when(k.created_at)}</td>
        <td class="muted small">${when(k.last_used_at)}</td>
        <td class="row-actions"><button class="btn btn-small btn-danger" data-action="readkey-revoke" data-id="${k.id}" data-name="${esc(k.name)}">${esc(t('readKeys.revoke'))}</button></td>
      </tr>`).join('');
  return `
      <h3 class="section-title">${esc(t('readKeys.title'))}</h3>
      <p class="muted">${esc(t('readKeys.hint'))}</p>
      ${fresh ? `
      <div class="readkey-fresh" role="status">
        <p><strong>${esc(t('readKeys.created', { name: fresh.key.name }))}</strong> ${esc(t('readKeys.onlyOnce'))}</p>
        <div class="key-row">
          <code id="readkey-secret">${esc(fresh.secret)}</code>
          <button class="btn btn-primary" data-action="readkey-copy">${esc(t('settings.copy'))}</button>
        </div>
      </div>` : ''}
      ${state.readKeys.length ? `
      <div class="table-wrap">
        <table class="data-table readkeys-table">
          <thead><tr>
            <th>${esc(t('readKeys.name'))}</th>
            <th>${esc(t('readKeys.endsIn'))}</th>
            <th>${esc(t('readKeys.createdAt'))}</th>
            <th>${esc(t('readKeys.lastUsed'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : `<p class="muted small">${esc(t('readKeys.none'))}</p>`}
      <form id="readkey-form" class="key-row">
        <label class="field"><span>${esc(t('readKeys.name'))}</span>
          <input name="name" type="text" maxlength="64" required placeholder="${esc(t('readKeys.namePlaceholder'))}" autocomplete="off"></label>
        <button class="btn" type="submit">${esc(t('readKeys.create'))}</button>
      </form>`;
}

/**
 * loadMetricsToken reads the read-only token /metrics uses. It is loaded with the
 * settings page rather than on the first render of the panel, because the panel
 * decides whether to show a token or the way to make one.
 */
async function loadMetricsToken() {
  const data = await api('/api/metrics-token');
  state.metricsToken = data.token || '';
  return state.metricsToken;
}

let labelSaved = null;

/**
 * openLabelEditor edits what is about a group or a tag: its symbol, its colour and
 * where it stands in the order.
 *
 * One dialog for both because the decision is the same shape; the titles, the words
 * and the endpoint differ. In creating mode the name is a field, because a group or
 * a tag can be named before the first sensor carries it — that is what a "New…"
 * entry in the picker means.
 *
 * Editing keeps the name printed: a group or a tag is a word on sensors, so
 * renaming it here would mean rewriting every sensor that carries it, which is
 * editing sensors and not what this window is for.
 */
function openLabelEditor(kind, name, settings, { creating = false, initialName = '', onSaved = null } = {}) {
  const isTag = kind === 'tag';
  const row = settings || { name, icon: '', colour: '', sort_order: 0 };
  labelSaved = onSaved;
  groupModal.open({
    title: creating
      ? t(isTag ? 'tags.new' : 'groups.new')
      : t(isTag ? 'tags.editorTitle' : 'groups.editorTitle', { name }),
    mode: kind,
    id: creating ? '' : name,
    body: `
      <p class="muted small sheet-note">${esc(creating
        ? t(isTag ? 'tags.newHint' : 'groups.newHint')
        : t(isTag ? 'tags.editorNote' : 'groups.editorNote', { count: row.sensor_count || 0 }))}</p>
      ${creating ? `
      <label class="field"><span>${esc(t(isTag ? 'tags.name' : 'groups.name'))}</span>
        <input name="label_name" type="text" required maxlength="64" autocomplete="off"
               value="${esc(initialName)}"></label>` : ''}
      <div class="field"><span>${withHelp(t('icons.label'), isTag ? 'help.tags.icon' : 'help.groups.icon')}</span>
        ${iconUI.iconFieldMarkup(row.icon || '')}</div>
      ${choiceGroup('colour', row.colour || '', [
        { value: '', label: t('groups.colourNone') },
        ...(state.accents || ACCENTS).map((c) => ({ value: c, label: t(`settings.accent.${c}`) })),
      ], withHelp(t(isTag ? 'tags.colour' : 'groups.colour'),
        isTag ? 'help.tags.colour' : 'help.groups.colour'))}
      <label class="field"><span>${esc(t(isTag ? 'tags.order' : 'groups.order'))}</span>
        <input name="sort_order" type="number" value="${Number(row.sort_order) || 0}"></label>
      <p class="muted small">${esc(t(isTag ? 'tags.orderHint' : 'groups.orderHint'))}</p>`,
  });
  // The kind and the mode have nowhere else to live: the sheet carries the title
  // and the id, and the form needs to know which endpoint to write.
  const form = $('#group-form');
  form.dataset.kind = kind;
  form.dataset.creating = creating ? '1' : '0';
}

/** readLabelForm turns the editor into what the API takes. */
function readLabelForm(form) {
  const body = {
    icon: iconUI.readIconField(form),
    colour: form.elements.colour.value,
    sort_order: Number(form.elements.sort_order.value) || 0,
  };
  if (form.dataset.creating === '1') body.name = form.elements.label_name.value.trim();
  return body;
}

async function submitLabel(form) {
  const kind = form.dataset.kind === 'tag' ? 'tag' : 'group';
  const creating = form.dataset.creating === '1';
  const body = readLabelForm(form);
  const name = creating ? body.name : form.dataset.id;
  delete body.name;
  if (!name) {
    throw new Error(t(kind === 'tag' ? 'tags.nameRequired' : 'groups.nameRequired'));
  }
  await api(`/api/${kind}s/${encodeURIComponent(name)}`, { method: 'PUT', body });
  await afterLabelChange(kind);
  toast(t(kind === 'tag' ? 'tags.saved' : 'groups.saved'));
  const done = labelSaved;
  labelSaved = null;
  if (done) done(name);
}

/**
 * forgetLabel removes what was said about a group or a tag and leaves the word on
 * the sensors. The question says so in as many words, because the button sits in a
 * table of rows that look like things and "delete" next to a row reads like deleting
 * the row. What goes is the symbol, the colour and the place in the order.
 */
async function forgetLabel(kind, name, row) {
  const count = (row && row.sensor_count) || 0;
  const confirmKey = kind === 'tag' ? 'tags.forgetConfirm' : 'groups.forgetConfirm';
  if (!confirmDialog(t(confirmKey, { name, count }))) return;
  await api(`/api/${kind}s/${encodeURIComponent(name)}`, { method: 'DELETE' });
  await afterLabelChange(kind);
  toast(t(kind === 'tag' ? 'tags.forgotten' : 'groups.forgotten'));
}

let groupDeleteName = '';

/** openGroupDelete asks what should happen to a group's sensors. */
async function openGroupDelete(name) {
  groupDeleteName = name;
  let sensors = [];
  try {
    sensors = (await api('/api/sensors')).filter((sensor) => sensor.group === name);
  } catch (err) {
    toast(err.message, 'error');
    return;
  }
  const managed = sensors.filter((sensor) => sensor.managed).length;
  const rows = sensors.map((sensor) => `
    <label class="group-delete-row">
      <input type="checkbox" data-delete-sensor="${sensor.id}"
             ${sensor.managed ? 'disabled' : 'checked'}>
      <span>${esc(sensor.name)}</span>
      ${sensor.managed ? `<span class="pill">${esc(t('groups.deleteManaged'))}</span>` : ''}
    </label>`).join('');
  $('#group-delete-title').textContent = t('groups.deleteTitle', { name });
  $('#group-delete-body').innerHTML = `
    <p class="muted small">${esc(t('groups.deleteHint'))}</p>
    <fieldset class="field">
      <legend>${esc(t('settings.sensors'))}</legend>
      <div class="choice-group">
        <label class="chip chip-choice"><input type="radio" name="group-delete-mode" value="keep" checked><span>${esc(t('groups.deleteKeep'))}</span></label>
        <label class="chip chip-choice"><input type="radio" name="group-delete-mode" value="selected"${sensors.length ? '' : ' disabled'}><span>${esc(t('groups.deleteSelected'))}</span></label>
        <label class="chip chip-choice"><input type="radio" name="group-delete-mode" value="all"${sensors.length ? '' : ' disabled'}><span>${esc(t('groups.deleteAll', { count: sensors.length }))}</span></label>
      </div>
    </fieldset>
    ${sensors.length ? `<div class="group-delete-list" id="group-delete-list" hidden>${rows}</div>` : `<p class="muted small">${esc(t('groups.deleteNoSensors'))}</p>`}
    ${managed ? `<p class="muted small">${esc(t('groups.deleteManaged'))}: ${managed}</p>` : ''}`;
  $('#group-delete-error').textContent = '';
  $('#group-delete-confirm').textContent = t('groups.deleteConfirm');
  $('#modal-group-delete').showModal();
}

async function deleteGroupConfirmed() {
  if (!groupDeleteName) return;
  const mode = document.querySelector('input[name="group-delete-mode"]:checked')?.value || 'keep';
  const ids = mode === 'selected'
    ? $$('#group-delete-list [data-delete-sensor]:checked').map((el) => Number(el.dataset.deleteSensor))
    : [];
  if (mode === 'selected' && ids.length === 0) {
    $('#group-delete-error').textContent = t('groups.deleteSelectedNone');
    return;
  }
  try {
    await api(`/api/groups/${encodeURIComponent(groupDeleteName)}/delete`, {
      method: 'POST', body: { mode, sensor_ids: ids },
    });
    $('#modal-group-delete').close();
    await afterLabelChange('group');
    toast(t('groups.deleted'));
  } catch (err) {
    $('#group-delete-error').textContent = err.message;
  }
}

document.addEventListener('change', (event) => {
  const mode = event.target.closest('input[name="group-delete-mode"]');
  if (!mode) return;
  const list = $('#group-delete-list');
  if (list) list.hidden = mode.value !== 'selected';
});
$('#group-delete-confirm').addEventListener('click', deleteGroupConfirmed);

/**
 * afterLabelChange redraws every place a group or a tag appears.
 *
 * The headings are drawn from the summary the dashboard was last given, so a change
 * to a symbol or colour has to reach the summary as well as this panel — otherwise
 * the tree goes on drawing the old heading and the edit looks like it did not take.
 */
async function afterLabelChange(kind) {
  if (kind === 'tag') await loadTags(true);
  else await loadGroups(true);
  await refresh({ background: true });
  await renderSettings();
}

// ---------------------------------------------------------------------------
// maintenance windows
// ---------------------------------------------------------------------------

/**
 * WEEKDAYS is Monday-first, because that is the order a week is written in most of
 * Europe and the order the checkboxes are laid out in. The names come from Intl
 * rather than from the catalogue: a weekday is a word every language already has in
 * its own calendar, and twenty-eight translations of "Mon" would be twenty-eight
 * chances to disagree with the date shown next to them.
 *
 * 2026-10-05 was a Monday.
 */
const WEEKDAYS = [...Array(7)].map((_, i) => ({
  // Sunday is 0 in both Go and JavaScript, and last in this list.
  value: (i + 1) % 7,
  name: new Intl.DateTimeFormat(locale(), { weekday: 'short', timeZone: 'UTC' })
    .format(new Date(Date.UTC(2026, 9, 5 + i))),
}));

/** HH:MM into minutes past midnight, and back. */
function minutesOf(value) {
  const [h, m] = String(value).split(':').map(Number);
  return (h || 0) * 60 + (m || 0);
}

function clockOf(minutes) {
  return `${String(Math.floor(minutes / 60)).padStart(2, '0')}:${String(minutes % 60).padStart(2, '0')}`;
}

/**
 * windowWhen writes a window the way somebody would say it out loud.
 *
 * A weekly one is a time of day and a list of days; a one-off is two instants. They
 * are different sentences because they are different things, and a table that showed
 * both as a pair of timestamps would make the weekly one look like it expires.
 */
function windowWhen(w) {
  if (w.kind === 'weekly') {
    const days = (w.weekdays || []).slice().sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7))
      .map((d) => (WEEKDAYS.find((x) => x.value === d) || {}).name || d);
    const span = `${clockOf(w.start_min)}–${clockOf(w.end_min)}`;
    if (days.length === 7) return t('windows.everyDay', { span });
    return `${days.join(', ')} ${span}`;
  }
  if (!w.starts_at || !w.ends_at) return '—';
  return `${C.fmtDateTime(w.starts_at)} – ${C.fmtDateTime(w.ends_at)}`;
}

/** windowWhat names what the window is for, in the words the form used. */
function windowWhat(w) {
  if (w.sensor_id) {
    const c = (state.sensors || []).find((x) => x.id === w.sensor_id);
    return c ? c.name : t('windows.sensorGone', { id: w.sensor_id });
  }
  return t('windows.groupName', { group: w.group });
}

/** windowScopeValue is what the form's select carries, and what it is read back as. */
function windowScopeValue(w) {
  return w.sensor_id ? `sensor:${w.sensor_id}` : `group:${w.group}`;
}

/**
 * windowFormMarkup builds the editor.
 *
 * One form for both shapes, with the half that does not apply hidden — the same
 * form, because switching a window from weekly to one-off should be one change of
 * a select and not a second dialog. The blocks are marked with data-kind and
 * toggled by a delegated listener rather than by an inline handler, so the markup
 * stays markup.
 *
 * The time zone is the browser's, filled in when the form is opened and carried
 * along invisibly. It is the one fact this process cannot work out for itself: a
 * server in a container is UTC, and "Sunday at three" is not.
 */
function windowFormMarkup(w) {
  const sensors = state.sensors || [];
  const groups = [...new Set(sensors.map((c) => c.group).filter(Boolean))].sort();
  const options = [
    `<optgroup label="${esc(t('windows.scopeSensors'))}">` +
      sensors.map((c) => `<option value="sensor:${c.id}">${esc(c.name)}</option>`).join('') +
      '</optgroup>',
    groups.length
      ? `<optgroup label="${esc(t('windows.scopeGroups'))}">` +
        groups.map((g) => `<option value="group:${esc(g)}">${esc(g)}</option>`).join('') +
        '</optgroup>'
      : '',
  ].join('');

  const kind = w.kind || 'once';
  const chosen = new Set(w.weekdays || []);
  const days = WEEKDAYS.map((d) => `
    <label class="chip-check"><input type="checkbox" name="window_day_${d.value}"
      ${chosen.has(d.value) ? 'checked' : ''}> <span>${esc(d.name)}</span></label>`).join('');

  // datetime-local wants "YYYY-MM-DDTHH:MM" in the browser's own zone, which is what
  // the Date is read back as. An instant from the server is therefore rendered by
  // shifting it into local time first, and read back the same way round.
  const local = (iso) => {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    const pad = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  };

  return `
    <label class="field"><span>${esc(t('windows.scope'))}</span>
      <select name="window_scope">${options}</select>
    </label>

    <label class="field"><span>${esc(t('windows.kind'))}</span>
      <select name="window_kind">
        <option value="once"${kind === 'once' ? ' selected' : ''}>${esc(t('windows.kindOnce'))}</option>
        <option value="weekly"${kind === 'weekly' ? ' selected' : ''}>${esc(t('windows.kindWeekly'))}</option>
      </select>
    </label>

    <div data-kind="once"${kind === 'once' ? '' : ' hidden'}>
      <label class="field"><span>${esc(t('windows.from'))}</span>
        <input type="datetime-local" name="window_from" value="${esc(local(w.starts_at))}">
      </label>
      <label class="field"><span>${esc(t('windows.to'))}</span>
        <input type="datetime-local" name="window_to" value="${esc(local(w.ends_at))}">
      </label>
    </div>

    <div data-kind="weekly"${kind === 'weekly' ? '' : ' hidden'}>
      <div class="field"><span>${esc(t('windows.days'))}</span>
        <div class="chips">${days}</div>
      </div>
      <label class="field"><span>${esc(t('windows.from'))}</span>
        <input type="time" name="window_start" value="${esc(clockOf(w.start_min || 0))}">
      </label>
      <label class="field"><span>${esc(t('windows.to'))}</span>
        <input type="time" name="window_end" value="${esc(clockOf(w.end_min || 0))}">
      </label>
    </div>

    <label class="field"><span>${esc(t('windows.note'))}</span>
      <input type="text" name="window_note" maxlength="200" value="${esc(w.note || '')}"
             placeholder="${esc(t('windows.notePlaceholder'))}">
    </label>

    <label class="check"><input type="checkbox" name="window_enabled"
      ${w.enabled === false ? '' : 'checked'}> <span>${esc(t('windows.enabled'))}</span></label>
    <p class="panel-hint small">${esc(t('windows.enabledHint'))}</p>`;
}

/**
 * maintenancePanel is the list of periods during which downtime is expected.
 *
 * It sits in the Monitoring category beside the sites, because that is the same kind
 * of thing: something an administrator decides in advance about the installation,
 * rather than something anybody does during an outage.
 *
 * A window that is running right now is marked. It is the only place the dashboard
 * says so outside a card, and it is what somebody checks when a sensor goes quiet and
 * they want to know whether they arranged it.
 */
function maintenancePanel() {
  const windows = state.windows || [];
  const now = Date.now();
  const running = (w) => (w.sensor_id
    ? (state.sensors || []).some((c) => c.id === w.sensor_id && c.excuse === 'maintenance')
    : (state.sensors || []).some((c) => c.group === w.group && c.excuse === 'maintenance'));

  const rows = windows.map((w) => `
    <tr data-id="${w.id}">
      <td><b>${esc(windowWhat(w))}</b></td>
      <td>${esc(windowWhen(w))}</td>
      <td>${w.note ? esc(w.note) : `<span class="muted">${esc(t('common.none'))}</span>`}</td>
      <td>${w.enabled
        ? (running(w)
          ? `<span class="pill pill-down">${esc(t('windows.running'))}</span>`
          : `<span class="muted small">${esc(t('windows.waiting'))}</span>`)
        : `<span class="muted small">${esc(t('windows.off'))}</span>`}</td>
      <td class="row-actions">
        <button class="btn" data-action="window-edit" data-id="${w.id}"${w.managed ? ` disabled title="${esc(t('windows.managed'))}"` : ''}>${esc(t('common.edit'))}</button>
        <button class="btn btn-danger" data-action="window-delete" data-id="${w.id}"${w.managed ? ` disabled title="${esc(t('windows.managed'))}"` : ''}>${esc(t('common.delete'))}</button>
      </td>
    </tr>`).join('');

  return `
    <section class="panel" id="windows-panel" data-panel="maintenance" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('windows.title'))}</h2>
        <p class="panel-hint">${esc(t('windows.hint'))}</p>
      </div>
      ${windows.length ? `
      <div class="table-wrap">
        <table class="data-table windows-table">
          <thead><tr>
            <th>${esc(t('windows.what'))}</th>
            <th>${esc(t('windows.when'))}</th>
            <th>${esc(t('windows.note'))}</th>
            <th>${esc(t('windows.state'))}</th>
            <th></th>
          </tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>` : emptyBlock(t('windows.emptyBody'))}
      <div class="form-actions">
        <button class="btn btn-primary" data-action="window-new"${denied('admin')}>${esc(t('windows.new'))}</button>
      </div>
    </section>`;
}

/**
 * windowModal is the window editor, and it is the third dialog on purpose. Its own
 * element means its own form and its own error line, so the sensor form underneath
 * keeps every value it was holding — see the comment on `sheet`.
 */
const windowModal = sheet({
  dialog: '#modal-window',
  form: '#window-form',
  title: '#window-title',
  body: '#window-body',
  error: '#window-error',
  save: '#window-save',
  cancel: '#window-cancel',
  x: '#window-x',
});

// The kind select switches which half of the form is on screen. Delegated on the
// body, so it survives the body being rebuilt every time the dialog opens.
$('#window-body').addEventListener('change', (event) => {
  if (event.target.name !== 'window_kind') return;
  for (const part of $$('#window-body [data-kind]')) {
    part.hidden = part.dataset.kind !== event.target.value;
  }
});

/** openWindowEditor opens the editor on an existing window or on a new one. */
function openWindowEditor(w) {
  const blank = {
    kind: 'once',
    enabled: true,
    weekdays: [],
    start_min: 3 * 60,
    end_min: 4 * 60,
  };
  const window_ = w || blank;
  windowModal.open({
    title: window_ ? t('windows.editTitle') : t('windows.newTitle'),
    body: windowFormMarkup(window_),
    mode: window_ ? 'window-edit' : 'window-new',
    id: w ? String(w.id) : '',
    saveLabel: t('common.save'),
  });
  const scope = $('#window-body').querySelector('[name="window_scope"]');
  if (scope) {
    // Preselect what the editor was opened for, and on a new one the first sensor —
    // a window for nobody is the one thing the server refuses, so a form that opened
    // with nothing chosen would greet every user with an error on the first Save.
    scope.value = w ? windowScopeValue(w) : scope.options[0]?.value || '';
  }
}

/**
 * readWindowForm turns the dialog into what the API takes.
 *
 * The two shapes are read from the same fields the markup showed, and only the half
 * the kind selected is sent. That is the point of sending exactly one shape: a body
 * carrying both would leave the server guessing which one was meant, and the answer
 * would be a window whose meaning depended on which half won.
 */
function readWindowForm(form) {
  const value = (name) => (form.elements.namedItem(name)?.value || '').trim();
  const scope = value('window_scope');
  const body = {
    note: value('window_note'),
    enabled: form.elements.namedItem('window_enabled').checked,
    kind: value('window_kind'),
  };
  if (scope.startsWith('sensor:')) body.sensor_id = Number(scope.slice('sensor:'.length));
  else body.group = scope.slice('group:'.length);

  // The browser's zone, which is what "3am on Sunday" means to the person typing it.
  // A container is UTC and has no way to know better.
  body.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

  if (body.kind === 'weekly') {
    body.weekdays = WEEKDAYS
      .filter((d) => form.elements.namedItem(`window_day_${d.value}`)?.checked)
      .map((d) => d.value);
    body.start_min = minutesOf(value('window_start'));
    body.end_min = minutesOf(value('window_end') || '24:00');
    // Midnight at the end means the end of the day, which is 1440 and not 0. A form
    // that sent 0 would be refused as "all 24 hours", and the refusal would be right
    // about the number and wrong about what was meant.
    if (body.end_min === 0) body.end_min = 1440;
  } else {
    // datetime-local is read as local time by the Date constructor, which is what was
    // typed; toISOString() then says which instant that was.
    body.starts_at = value('window_from') ? new Date(value('window_from')).toISOString() : '';
    body.ends_at = value('window_to') ? new Date(value('window_to')).toISOString() : '';
  }
  return body;
}

async function submitWindow(form) {
  const previous = form.dataset.id;
  const body = readWindowForm(form);
  await api(previous ? `/api/maintenance/${previous}` : '/api/maintenance', {
    method: previous ? 'PUT' : 'POST',
    body,
  });
  form.dataset.saved = '1';
  await afterWindowChange();
  toast(previous ? t('windows.updated') : t('windows.created'));
}

async function removeWindow(w) {
  if (!confirmDialog(t('windows.deleteConfirm', { what: windowWhat(w) }))) return;
  try {
    await api(`/api/maintenance/${w.id}`, { method: 'DELETE' });
    await afterWindowChange();
    toast(t('windows.deleted'));
  } catch (err) {
    toast(err.message, 'error');
  }
}

/**
 * afterWindowChange redraws everything a window can appear in.
 *
 * The cards are on that list: a window that is running changes what every sensor it
 * covers says about itself, so the summary has to be re-read rather than only the
 * panel redrawn.
 */
async function afterWindowChange() {
  await loadWindows(true);
  await refresh({ background: true });
  await renderSettings();
}

async function saveMap() {
  const panel = $('#map-panel');
  const value = (name) => panel.querySelector(`[name="${name}"]`).value.trim();
  // .checked, not .value: a checkbox's value is the word "on" whatever its state, so
  // reading it would turn the layer off every time somebody pressed Save.
  const borders = panel.querySelector('[name="borders"]');
  await api('/api/map', {
    method: 'PUT',
    body: {
      tile_url: value('tile_url'),
      attribution: value('attribution'),
      borders: borders && borders.checked ? 'on' : 'off',
    },
  });
  await loadSettings(true);
  await renderSettings();
  toast(t('settings.mapSaved'));
}

// The shape of the settings page: five categories, and which panels sit under
// each. The keys are the `data-group` the panels carry and the `data-category`
// the tabs carry, so that showing one category is nothing but an attribute
// lookup — see showSettingsCategory.
const SETTINGS_GROUPS = [
  { key: 'look', panels: ['appearance', 'map'] },
  // Its own category rather than a corner of Monitoring, which is where the header's
  // arrangement used to sit: what the top of the dashboard shows is not what is being
  // monitored, and Monitoring had grown to four panels.
  { key: 'widgets', panels: ['widgets'] },
  { key: 'monitor', panels: ['dashboard', 'sites', 'groups', 'tags', 'metrics', 'status', 'maintenance', 'examples'] },
  { key: 'access', panels: ['access', 'users'] },
  // The security check and the audit log: what the installation should change,
  // and who signed in and changed what. Administrators only.
  { key: 'security', panels: ['securitycheck', 'audit'] },
  { key: 'backup', panels: ['backup'] },
  { key: 'help', panels: ['help', 'diagnostics', 'about'] },
];

// One small drawing per category, drawn the way the layout switcher draws its
// five: inline SVG, no icon font and no image. A settings page of ten identical
// blocks is a page you scroll through rather than read, and the mark is what
// makes the one you want findable at a glance.
const SETTINGS_ICONS = {
  look: '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6"/><path d="M8 2a6 6 0 0 1 0 12Z" fill="currentColor"/></svg>',
  monitor: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M1.5 8h3l2-4.5 3 9 2-4.5h3"/></svg>',
  widgets: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><rect x="1.6" y="1.6" width="5.4" height="5.4" rx="1"/><rect x="9" y="1.6" width="5.4" height="5.4" rx="1"/><rect x="1.6" y="9" width="5.4" height="5.4" rx="1"/><rect x="9" y="9" width="5.4" height="5.4" rx="1"/></svg>',
  access: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><circle cx="5.5" cy="5.5" r="3"/><path d="M7.8 7.8 14 14M11 11l-1.6 1.6M13 13l-1.6 1.6"/></svg>',
  backup: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" aria-hidden="true"><rect x="1.5" y="2.5" width="13" height="3.5" rx="1"/><path d="M3 6v6.5a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1V6M6.5 9.2h3"/></svg>',
  help: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><circle cx="8" cy="8" r="6.2"/><path d="M8 7.2v4M8 4.9v.1"/></svg>',
};

/**
 * settingsTabs is the band of categories at the top of the settings page.
 *
 * A tablist rather than a table of contents: the page shows one category, so a
 * control that scrolls to another one would be a second, quieter way of doing
 * what the tab does. The markup is the same shape as the top bar's own tabs —
 * `role="tab"` with `aria-selected`, and every tab reachable with Tab — because
 * two tab strips that are used differently for no reason is one thing to learn
 * too many.
 */
function settingsTabs() {
  return `
    <aside class="settings-side">
      <button type="button" class="side-home" data-settings-home aria-current="false">
        ${settingsView.bubble('overview', 'home', 'sm')}<span>${esc(t('settings.overview'))}</span>
      </button>
      <nav class="settings-tabs" role="tablist" aria-label="${esc(t('settings.tabsAria'))}">
        ${SETTINGS_GROUPS.map((group) => `
          <button type="button" class="tab-btn" role="tab" data-category="${group.key}"
                  aria-selected="false">
            ${settingsView.bubble(CATEGORY_ICON[group.key], group.key, 'sm')}<span>${esc(t(`settings.group.${group.key}`))}</span>
          </button>
          <div class="side-subs" data-subs-for="${group.key}" hidden></div>`).join('')}
      </nav>
    </aside>`;
}

// The icon each category wears in the sidebar and on the overview.
const CATEGORY_ICON = {
  look: 'look', widgets: 'widgets', monitor: 'monitor', access: 'access', security: 'shield', backup: 'backup', help: 'help',
};

/**
 * panelsOf is the panels of one category that are on screen in the current mode.
 *
 * "On screen" is computed rather than measured. The obvious way — asking the
 * browser, with `offsetParent` — stops working the moment the tabs themselves do
 * the hiding: a panel is then off screen both because its mode folded it away
 * and because its category is not the chosen one, and the two are not the same
 * question. The fold is the `adv-hide` class and the mode is in `ui`, so the
 * question can be answered in full without touching the document — and it gives
 * the same answer while the settings view is hidden, which is what keeps the
 * tabs correct when a mode is switched from the dashboard.
 */
function panelsOf(key) {
  const simple = simpleMode();
  return $$(`#settings-body [data-panel][data-group="${key}"]`)
    .filter((panel) => !(simple && panel.classList.contains('adv-hide')));
}

/**
 * showSettingsCategory puts one category of the settings page on screen.
 *
 * Every panel stays in the document and only the chosen one is shown. Taking the
 * others out would take their behaviour with them: the listeners are delegated
 * from `#settings-body`, and `saveMap` reads the map panel whether or not the
 * person is looking at it.
 *
 * A category that has nothing to show gets no tab and cannot be the chosen one:
 * a viewer has no backup panel and no user panel, and in simple mode the user
 * panel is folded away — so for them the Access tab is the security page alone,
 * and Backup is not there at all.
 */
function showSettingsCategory(key) {
  const body = $('#settings-body');
  if (!body) return;
  // In the order of the table, so "the first one there is" is a stable answer
  // rather than whichever happened to come first in the document.
  const shown = SETTINGS_GROUPS
    .filter((group) => panelsOf(group.key).length)
    .map((group) => group.key);
  // No category is the overview: the page a first visit opens on, and the one
  // the sidebar's first entry goes back to.
  const chosen = !key ? '' : (shown.includes(key) ? key : (shown[0] || ''));
  state.settingsTab = chosen;

  for (const panel of $$('#settings-body [data-panel]')) {
    panel.hidden = panel.dataset.group !== chosen;
  }
  for (const tab of $$('#settings-body [data-category]')) {
    const active = tab.dataset.category === chosen;
    tab.hidden = !shown.includes(tab.dataset.category);
    tab.setAttribute('aria-selected', active ? 'true' : 'false');
  }
  const hub = $('#settings-body [data-hub]');
  if (hub) hub.hidden = chosen !== '';
  // The security category loads its data when it is opened, not with every
  // settings page: the check reads the whole installation.
  if (chosen === 'security') void openSecurity();
  $('#settings-body [data-settings-home]')?.setAttribute('aria-current', chosen ? 'false' : 'page');
  body.dataset.view = chosen || 'overview';

  // Under the chosen category, one link per panel in it: a category of eight
  // panels is a long page, and the list is its table of contents.
  for (const subs of $$('#settings-body [data-subs-for]')) {
    const own = subs.dataset.subsFor === chosen ? panelsOf(chosen) : [];
    subs.hidden = own.length < 2;
    subs.innerHTML = own.length < 2 ? '' : own.map((panel) => `
      <button type="button" class="side-sub" data-jump="${esc(panel.dataset.panel)}">
        ${esc(titleOf(panel))}
      </button>`).join('');
  }
}

/**
 * hubTiles is what the overview says about each area, read from what the page
 * has already loaded. A fact the page does not know is left off rather than
 * guessed.
 */
function hubTiles(settings) {
  const stats = settings.stats || {};
  const runtime = settings.runtime || {};
  const n = (count, key) => t(key, { n: count });
  const lamps = (state.sensors || []).slice(0, 14).map((x) => {
    const tone = x.excuse ? 'maint' : (x.status === 'down' ? 'down' : x.status === 'warn' ? 'warn' : x.status === 'up' ? 'up' : 'off');
    return `<i class="is-${tone}"></i>`;
  }).join('');
  const me = state.session?.user;
  const tiles = [
    { cat: 'look', icon: 'look', category: 'look', title: t('settings.group.look'), text: t('settings.hub.look'),
      facts: [{ text: t(`settings.theme.${ui.theme}`) }, { text: t(`settings.fontShort.${ui.font}`) }] },
    { cat: 'widgets', icon: 'widgets', category: 'widgets', title: t('settings.group.widgets'), text: t('settings.hub.widgets'),
      facts: [{ text: n(widgetsUI.parse(ui.widgets).length, 'settings.hub.nWidgets') }, { text: t(`settings.layout.${ui.layout}`) }] },
    { cat: 'monitor', icon: 'monitor', category: 'monitor', title: t('settings.group.monitor'), text: t('settings.hub.monitor'),
      lamps,
      facts: [{ text: n((state.groups || []).length, 'settings.hub.nGroups') }, { text: n((state.sites || []).length, 'settings.hub.nSites') }] },
    { cat: 'channels', icon: 'channels', route: 'channels', title: t('nav.channels'), text: t('settings.hub.channels'),
      facts: [{ text: n(stats.channels ?? 0, 'settings.hub.nChannels'), tone: stats.channels ? 'ok' : 'warn' }] },
  ];
  if (state.statusPage) {
    const published = (state.statusPage.config?.sections || []).reduce((sum, x) => sum + (x.sensors || []).length, 0);
    tiles.push({ cat: 'status', icon: 'status', category: 'monitor', panel: 'status', title: t('settings.hub.statusTitle'), text: t('settings.hub.status'),
      facts: [state.statusPage.enabled
        ? { text: n(published, 'settings.hub.nPublished'), tone: 'ok' }
        : { text: t('settings.hub.off') }] });
  }
  tiles.push({ cat: 'access', icon: 'access', category: 'access', title: t('settings.group.access'), text: t('settings.hub.access'),
    facts: [
      ...(can('admin') ? [{ text: n((state.users || []).length, 'settings.hub.nUsers') }] : []),
      me ? { text: me.totp_enabled ? t('settings.hub.twoFactorOn') : t('settings.hub.twoFactorOff'), tone: me.totp_enabled ? 'ok' : 'warn' } : null,
    ].filter(Boolean) });
  if (can('admin')) {
    const sc = state.securityCheck?.summary;
    tiles.push({ cat: 'security', icon: 'shield', category: 'security', title: t('settings.group.security'), text: t('settings.hub.security'),
      facts: sc
        ? [sc.fail ? { text: t('settings.hub.secFail', { n: sc.fail }), tone: 'down' }
          : sc.warn ? { text: t('settings.hub.secWarn', { n: sc.warn }), tone: 'warn' }
            : { text: t('settings.hub.secOk'), tone: 'ok' }]
        : [{ text: t('settings.hub.secNotRun') }] });
    tiles.push({ cat: 'backup', icon: 'backup', category: 'backup', title: t('settings.group.backup'), text: t('settings.hub.backup'),
      facts: [{ text: t('settings.hub.dbSize', { size: C.fmtBytes(stats.database_bytes) }) }] });
  }
  tiles.push({ cat: 'help', icon: 'help', category: 'help', title: t('settings.group.help'), text: t('settings.hub.help'),
    facts: [{ text: runtime.version || '—' }, { text: channelWord(runtime.channel) }] });
  return tiles;
}

/**
 * foldHints puts the long explanations of the settings behind a "?".
 *
 * The page used to say everything at once, and most of it is read once. A
 * panel's own sentence moves into a "?" beside its title; a paragraph that
 * explains the field above it moves into a "?" beside that field's name. What
 * has an id is left alone: those are live summaries the page rewrites.
 */
function titleOf(panel) {
  const h2 = panel.querySelector('h2');
  if (!h2) return panel.dataset.panel;
  const copy = h2.cloneNode(true);
  copy.querySelectorAll('button').forEach((b) => b.remove());
  return copy.textContent.trim() || panel.dataset.panel;
}

function foldHints(root) {
  // One "?" per place: a second explanation for the same title is added to the
  // first one's text rather than set beside it as a second button.
  const attach = (anchor, text) => {
    const existing = anchor.querySelector(':scope > .help-dot[data-help-literal]');
    if (existing) existing.dataset.help = `${existing.dataset.help}\n\n${text}`;
    else anchor.insertAdjacentHTML('beforeend', helpButtonText(text));
  };
  for (const head of root.querySelectorAll('.panel-head')) {
    const hint = head.querySelector(':scope > .panel-hint');
    const title = head.querySelector(':scope > h2');
    if (!hint || !title || !hint.textContent.trim()) continue;
    attach(title, hint.textContent.trim());
    hint.hidden = true;
  }
  for (const para of root.querySelectorAll('.panel p.muted')) {
    const text = para.textContent.trim();
    if (para.id || text.length < 60 || para.closest('.sv-panel, [data-hub], .empty, .widget-picks')) continue;
    const before = para.previousElementSibling;
    const anchor = (before && before.matches('label.field') && before.querySelector(':scope > span'))
      || (before && before.matches('h3, .section-title') && before)
      || para.closest('.panel')?.querySelector('.panel-head > h2');
    if (!anchor) continue;
    attach(anchor, text);
    para.hidden = true;
  }
}

async function renderSettings() {
  const settings = await loadSettings(true).catch(() => null);
  if (!settings) return;
  const runtime = settings.runtime || {};
  const stats = settings.stats || {};

  $('#settings-body').innerHTML = `
    ${settingsTabs()}

    <div class="settings-main">
    ${settingsView.hub({ ui, themes: THEMES, tiles: hubTiles(settings), languages: available, nameOf })}

    ${settingsView.appearance({
      ui, themes: THEMES, accents: ACCENTS, fonts: FONTS, layouts: LAYOUTS, layoutIcons: LAYOUT_ICONS,
      languages: available, nameOf, helpButton,
    })}

    ${mapPanel()}

    ${widgetsPanel()}

    <section class="panel" data-panel="dashboard" data-group="monitor">
      <div class="panel-head">
        <h2>${esc(t('settings.dashboard'))}</h2>
        <p class="panel-hint">${esc(t('settings.dashboardHint'))}</p>
      </div>
      <div class="detail-stats">
        <div class="stat"><span class="stat-label">${esc(t('settings.sensors'))}</span><span class="stat-value">${stats.sensors ?? 0}</span></div>
        <div class="stat"><span class="stat-label">${esc(t('settings.channels'))}</span><span class="stat-value">${stats.channels ?? 0}</span></div>
        <div class="stat"><span class="stat-label">${esc(t('settings.probes'))}</span><span class="stat-value">${stats.probes ?? 0}</span></div>
        <div class="stat"><span class="stat-label">${esc(t('settings.openIncidents'))}</span><span class="stat-value">${stats.open_incidents ?? 0}</span></div>
        <div class="stat"><span class="stat-label">${esc(t('settings.dbSize'))}</span><span class="stat-value">${esc(C.fmtBytes(stats.database_bytes))}</span></div>
        <div class="stat"><span class="stat-label">${esc(t('settings.uptime'))}</span><span class="stat-value small">${esc(runtime.uptime || '—')}</span></div>
      </div>
      <dl class="kv">
        <dt>${esc(t('settings.oldest'))}</dt><dd>${esc(stats.oldest_sample ? C.fmtDateTime(stats.oldest_sample) : t('settings.none'))}</dd>
        <dt>${esc(t('settings.newest'))}</dt><dd>${esc(stats.newest_sample ? C.fmtDateTime(stats.newest_sample) : t('settings.none'))}</dd>
        <dt>${esc(t('settings.retentionRaw'))}</dt><dd>${runtime.retention_raw_hours ? `${runtime.retention_raw_hours} h` : '—'}</dd>
        <dt>${esc(t('settings.retentionHourly'))}</dt><dd>${runtime.retention_hourly_hours ? `${runtime.retention_hourly_hours} h` : '—'}</dd>
        <dt>${esc(t('settings.retentionDaily'))}</dt><dd>${esc(t('settings.retentionDailyValue'))}</dd>
      </dl>
    </section>

    ${sitesPanel()}

    ${groupsPanel()}

    ${tagsPanel()}

    ${metricsPanel()}

    ${statusPanel()}

    ${maintenancePanel()}

    ${examplePanel()}

    <section class="panel" data-panel="access" data-group="access">
      <div class="panel-head">
        <h2>${esc(t('settings.security'))}</h2>
        <p class="panel-hint">${esc(t('settings.securityHint'))}</p>
      </div>
      <h3 class="section-title">${esc(t('settings.password'))}</h3>
      <form id="password-form" class="grid-2">
        <label class="field"><span>${esc(t('settings.currentPassword'))}</span>
          <input name="current_password" type="password" autocomplete="current-password" required></label>
        <label class="field"><span>${esc(t('settings.newPassword'))}</span>
          <input name="new_password" type="password" autocomplete="new-password" minlength="8" required>
          <div id="password-meter"></div></label>
        <div class="form-actions"><button class="btn btn-primary" type="submit">${esc(t('settings.password'))}</button></div>
        <p class="form-error" id="password-error"></p>
      </form>

      ${usersUI.twoFactorBlock(state.session?.user)}

      <h3 class="section-title">${esc(t('settings.apiKey'))}</h3>
      <p class="muted">${esc(t('settings.apiKeyHint'))}</p>
      <div class="key-row">
        <code id="api-key">${apiKeyText(settings.api_key)}</code>
        <button class="btn" data-action="copy-key"${settings.api_key && can('admin') ? '' : ' disabled'}>${esc(t('settings.copy'))}</button>
        <button class="btn" data-action="new-key"${denied('admin')}>${esc(t('settings.rotateKey'))}</button>
        <button class="btn btn-danger" data-action="drop-key"${settings.api_key && can('admin') ? '' : ' disabled'}>${esc(t('settings.deleteKey'))}</button>
      </div>
      ${readKeysBlock()}
    </section>

    ${can('admin') ? `
    <section class="panel adv-hide" id="users-panel" data-panel="users" data-group="access">
      <div class="panel-head">
        <h2>${esc(t('users.title'))}</h2>
        <p class="panel-hint">${esc(t('users.panelHint'))}</p>
      </div>
      ${usersUI.panel({ users: state.users, me: state.session?.user })}
      ${invitesBlock()}
    </section>` : ''}

    ${can('admin') ? securityUI.checkPanel(state.securityCheck) + securityUI.auditPanel() : ''}

    ${backupPanel()}

    <section class="panel" data-panel="help" data-group="help">
      <div class="panel-head">
        <h2>${esc(t('settings.help'))}</h2>
        <p class="panel-hint">${esc(t('settings.tourHint'))}</p>
      </div>
      <div class="form-actions">
        <button class="btn" data-action="tour">${esc(t('settings.tourStart'))}</button>
      </div>
    </section>

    <section class="panel" data-panel="diagnostics" data-group="help">
      <div class="panel-head">
        <h2>${esc(t('settings.diagnostics'))}</h2>
        <p class="panel-hint">${esc(t('settings.doctorHint'))}</p>
      </div>
      <div class="form-actions">
        <button class="btn" data-action="doctor-run">${esc(t('settings.doctorRun'))}</button>
      </div>
      <div id="doctor-result"></div>
      <div class="key-row">
        <code id="doctor-command">docker exec probeglass probeglass doctor</code>
        <button class="btn" data-action="copy-doctor">${esc(t('settings.copy'))}</button>
      </div>
    </section>

    <section class="panel" data-panel="about" data-group="help">
      <div class="panel-head">
        <h2>${esc(t('settings.about'))}</h2>
        <p class="panel-hint">${esc(t('settings.aboutHint'))}</p>
      </div>
      <dl class="kv">
        <dt>${esc(t('settings.channel'))}</dt>
        <dd><span class="pill st-${esc(channelTone(runtime.channel))}">${esc(channelWord(runtime.channel))}</span>
          <span class="muted small">${esc(t('settings.channelAbout.' + channelKey(runtime.channel)))}</span></dd>
        <dt>${esc(t('settings.version'))}</dt><dd>${esc(runtime.version || '—')}</dd>
        <dt>${esc(t('settings.built'))}</dt><dd>${esc(when(runtime.build_date))}</dd>
        <dt>${esc(t('settings.baseUrl'))}</dt><dd>${esc(runtime.base_url || '—')}</dd>
        <dt>${esc(t('settings.dataDir'))}</dt><dd>${esc(runtime.data_dir || '—')}</dd>
        <dt>${esc(t('settings.configFile'))}</dt><dd>${esc(runtime.config_file || t('settings.none'))}</dd>
        <dt>${esc(t('settings.logLevel'))}</dt><dd>${esc(runtime.log_level || '—')}</dd>
        <dt>${esc(t('settings.madeHow'))}</dt>
        <dd>${esc(t('settings.madeHowText'))}
          <a href="https://docs.probeglass.dev/about" target="_blank" rel="noopener noreferrer">${esc(t('settings.madeHowLink'))}</a></dd>
      </dl>
    </section>
    </div>`;
  foldHints($('#settings-body'));

  // The folded panels were drawn with the markup above; the mode decides whether
  // they start open. That has to happen before the category is shown, because the
  // fold is a CSS decision and whether a category has anything left to show is
  // read off the class it sets.
  applyFold();
  // The category the person was last in, which is nothing on the first visit —
  // and then showSettingsCategory falls back to the first one there is.
  showSettingsCategory(state.settingsTab);
  syncBackupScope();
  // The panel is rebuilt on every visit, so this mounts onto the fresh input and
  // the listener on the old one goes away with it.
  const newPassword = $('#password-form input[name="new_password"]');
  if (newPassword) mountPasswordMeter(newPassword, $('#password-meter'));
}

// ---------------------------------------------------------------------------
// security: the check and the audit log
// ---------------------------------------------------------------------------

/** openSecurity fills the security category the first time it is shown. */
async function openSecurity() {
  wireAuditTools();
  if (!state.audit) await loadAudit(false);
  else drawAudit();
  if (!state.securityCheck && !state.securityRunning) await runSecurityCheck(null);
}

async function runSecurityCheck(button) {
  if (button) button.disabled = true;
  state.securityRunning = true;
  try {
    state.securityCheck = await api('/api/security-check');
    const host = $('#security-result');
    if (host) host.innerHTML = securityUI.checkMarkup(state.securityCheck);
  } catch (err) {
    const host = $('#security-result');
    if (host) host.innerHTML = `<p class="form-error">${esc(err.message)}</p>`;
  } finally {
    state.securityRunning = false;
    if (button) button.disabled = false;
  }
}

/**
 * loadAudit reads a page of the audit log. more appends the next older page;
 * otherwise the newest page replaces what is shown.
 */
async function loadAudit(more) {
  const q = $('#audit-search')?.value.trim() || '';
  const outcome = $('#audit-outcome')?.value || '';
  const params = new URLSearchParams({ limit: '100' });
  if (q) params.set('q', q);
  if (outcome) params.set('outcome', outcome);
  const old = more && state.audit ? state.audit.entries : [];
  if (old.length) params.set('before', String(old[old.length - 1].id));
  try {
    const out = await api(`/api/audit?${params}`);
    state.audit = { entries: old.concat(out.entries || []), full: (out.entries || []).length < 100 };
  } catch (err) {
    state.audit = { entries: [], full: true, error: err.message };
  }
  drawAudit();
}

function drawAudit() {
  const rows = $('#audit-rows');
  if (!rows || !state.audit) return;
  rows.innerHTML = state.audit.error
    ? `<tr><td colspan="5" class="form-error">${esc(state.audit.error)}</td></tr>`
    : securityUI.auditRows(state.audit.entries);
  const more = $('[data-action="audit-more"]');
  if (more) more.hidden = state.audit.full;
}

/** wireAuditTools hooks the search and the filter; the panel is rebuilt with the page. */
function wireAuditTools() {
  const search = $('#audit-search');
  const outcome = $('#audit-outcome');
  if (!search || search.dataset.wired) return;
  search.dataset.wired = '1';
  let timer = 0;
  search.addEventListener('input', () => {
    clearTimeout(timer);
    timer = setTimeout(() => loadAudit(false), 300);
  });
  outcome.addEventListener('change', () => loadAudit(false));
}

/** Render the diagnostic result: counts, the findings, and the raw output. */
function doctorMarkup(out) {
  const s = out.summary || {};
  const findings = (out.findings || []).map((f) => `
    <li class="finding lv-${esc(f.level)}">
      <span class="pill lv-${esc(f.level)}">${esc(f.level)}</span>
      <span class="finding-label">${esc(f.label)}</span>
      <span class="finding-detail muted">${esc(f.detail)}</span>
      ${f.hint ? `<span class="finding-hint muted">${esc(f.hint)}</span>` : ''}
    </li>`).join('');
  return `
    <div class="doctor-summary">
      <span class="pill lv-ok">${s.ok ?? 0} ${esc(t('settings.doctorOk'))}</span>
      <span class="pill lv-warn">${s.warn ?? 0} ${esc(t('settings.doctorWarn'))}</span>
      <span class="pill lv-fail">${s.fail ?? 0} ${esc(t('settings.doctorFail'))}</span>
      <span class="muted small">${esc(C.fmtDateTime(s.ran_at))}</span>
    </div>
    <ul class="findings">${findings}</ul>
    <details class="adv-fold">
      <summary>${esc(t('settings.doctorOutput'))}</summary>
      <pre class="doctor-text">${esc(out.text || '')}</pre>
    </details>`;
}

// Listeners are delegated from the persistent container, so re-rendering the
// panel never stacks duplicate handlers.
$('#settings-body').addEventListener('change', onSettingsChange);
const settingsBody = $('#settings-body');
settingsBody.addEventListener('click', onSettingsClick);
// The status page is a form, not a preference: its fields edit the page config
// that the Save button sends, so they do not go through persistUI either.
settingsBody.addEventListener('input', (event) => {
  const cfg = statusConfig();
  if (event.target.id === 'status-title') {
    cfg.title = event.target.value;
  } else if (event.target.id === 'status-subtitle') {
    cfg.subtitle = event.target.value;
  } else if (event.target.matches('[data-section-title]')) {
    const index = Number(event.target.dataset.sectionTitle);
    if (cfg.sections[index]) cfg.sections[index].title = event.target.value;
  } else if (event.target.matches('[data-notice-text]')) {
    const index = Number(event.target.dataset.noticeText);
    if ((cfg.notices || [])[index]) cfg.notices[index].text = event.target.value;
  } else if (event.target.id === 'status-background') {
    cfg.background_url = event.target.value;
  }
});
settingsBody.addEventListener('change', (event) => {
  const cfg = statusConfig();
  if (event.target.matches('[data-status-show]')) {
    cfg[event.target.dataset.statusShow] = event.target.checked;
  } else if (event.target.matches('[data-status-theme]')) {
    cfg.theme = event.target.value;
  } else if (event.target.matches('[data-status-accent]')) {
    cfg.accent = event.target.value;
  } else if (event.target.matches('[data-status-layout]')) {
    cfg.layout = event.target.value;
  } else if (event.target.matches('[data-status-history]')) {
    cfg.history_days = Number(event.target.value);
  } else if (event.target.matches('[data-section-colour]')) {
    const index = Number(event.target.dataset.sectionColour);
    if (cfg.sections[index]) cfg.sections[index].colour = event.target.value;
  } else if (event.target.matches('[data-notice-colour]')) {
    const index = Number(event.target.dataset.noticeColour);
    if ((cfg.notices || [])[index]) cfg.notices[index].colour = event.target.value;
  } else if (event.target.matches('[data-status-dim]')) {
    cfg.background_dim = Number(event.target.value);
  } else if (event.target.matches('[data-status-bg-upload]')) {
    const file = event.target.files && event.target.files[0];
    if (file) void uploadStatusBackground(file);
  }
});
// Dragging is the mouse path; the number in the editor stays as the keyboard one.
settingsBody.addEventListener('dragstart', onGroupDragStart);
settingsBody.addEventListener('dragover', onGroupDragOver);
settingsBody.addEventListener('drop', onGroupDrop);
settingsBody.addEventListener('dragend', clearGroupDrag);

// The same order can be arranged on the dashboard itself. The container is
// static; only its contents are redrawn by a refresh.
const dashboardGroups = $('#groups');
dashboardGroups.addEventListener('dragstart', onGroupDragStart);
dashboardGroups.addEventListener('dragover', onGroupDragOver);
dashboardGroups.addEventListener('drop', onGroupDrop);
dashboardGroups.addEventListener('dragend', clearGroupDrag);
$('#settings-body').addEventListener('submit', (event) => {
  if (event.target.id === 'password-form') onPasswordChange(event);
  if (event.target.id === 'readkey-form') onReadKeyCreate(event);
  if (event.target.id === 'backup-schedule-form') onBackupScheduleSave(event);
  if (event.target.id === 'invite-form') onInviteCreate(event);
});

async function onReadKeyCreate(event) {
  event.preventDefault();
  const input = event.target.elements.name;
  const name = input.value.trim();
  if (!name) return;
  try {
    state.newReadKey = await api('/api/read-keys', { method: 'POST', body: { name } });
    await loadReadKeys();
    await renderSettings();
    $('#readkey-secret')?.closest('.readkey-fresh')?.scrollIntoView({ block: 'center' });
  } catch (err) {
    toast(err.message, 'error');
  }
}

async function onSettingsChange(event) {
  // Two controls in this panel are not preferences: the backup scope decides what
  // the download contains, and the file field is the restore. Neither is stored on
  // the account, so neither goes through persistUI.
  if (event.target.id === 'backup-scope') {
    syncBackupScope();
    return;
  }
  const scheduleForm = event.target.closest('#backup-schedule-form');
  if (scheduleForm) {
    syncBackupScheduleForm(scheduleForm);
    return;
  }
  if (event.target.id === 'restore-file') {
    await restoreFromFile(event.target);
    return;
  }

  // A widget's checkbox is a preference, but not one of the `[data-setting]`
  // ones: it does not set a value to the widget's own name, it adds the widget to
  // a list or takes it out.
  const toggle = event.target.closest('[data-pick-toggle]');
  if (toggle) {
    const id = toggle.dataset.pickToggle;
    const list = widgetsUI.parse(ui.widgets);
    const next = toggle.checked
      ? (list.includes(id) ? list : list.concat([id]))
      : list.filter((x) => x !== id);
    await persistWidgets(next);
    return;
  }

  const select = event.target.closest('[data-setting]');
  if (!select) return;
  await persistUI(select.dataset.setting, select.value, select);
  syncSettingControls(select.dataset.setting);
}

/**
 * syncSettingControls puts every control of one preference on the value it
 * now has. The overview's quick switches and the Look pickers are two controls
 * for one value, and each has to show what the other just did — or what a
 * failed write put back.
 */
function syncSettingControls(key) {
  for (const input of $$(`#settings-body [data-setting="${key}"]`)) {
    if (input.type === 'radio') input.checked = input.value === ui[key];
    else input.value = ui[key];
  }
  if (key === 'theme' || key === 'font' || key === 'mode') {
    const hub = $('#settings-body [data-hub]');
    // The overview's facts name the theme and the face, so it is redrawn in
    // place — not the whole page, which would lose the reader's scroll.
    if (hub && state.settings) {
      const wasHidden = hub.hidden;
      hub.outerHTML = settingsView.hub({ ui, themes: THEMES, tiles: hubTiles(state.settings), languages: available, nameOf });
      $('#settings-body [data-hub]').hidden = wasHidden;
    }
  }
}

/**
 * syncBackupScope says what the chosen scope contains.
 *
 * The two choices are named in a sentence under the controls rather than in the
 * option labels, because "config" and "history" are not words that tell anybody
 * whether their outage log is in the file. The day count only means something for
 * the history scope, so it is folded away with it.
 */
function syncBackupScope() {
  const scope = $('#backup-scope');
  if (!scope) return;
  const history = scope.value === 'history';
  const days = $('#backup-days-field');
  if (days) days.hidden = !history;
  const summary = $('#backup-summary');
  if (summary) summary.textContent = t(history ? 'backup.scope.historyHint' : 'backup.scope.configHint');
}

/**
 * runDoctor asks the server for the self-check and shows what came back.
 *
 * The route is the most expensive thing in the API — it re-reads the database
 * and dials the health endpoint — so it gets a longer deadline than the rest and
 * the server caches the run for a few seconds behind a single flight.
 */
async function runDoctor(button) {
  const host = $('#doctor-result');
  button.disabled = true;
  host.innerHTML = `<p class="muted">${esc(t('settings.doctorRunning'))}</p>`;
  try {
    const out = await api('/api/doctor', { method: 'POST', timeout: 30000 });
    host.innerHTML = doctorMarkup(out);
    applyFold();
  } catch (err) {
    host.innerHTML = `<p class="form-error">${esc(err.message)}</p>`;
  } finally {
    button.disabled = false;
  }
}

/**
 * downloadBackup fetches the backup and hands the file to the browser.
 *
 * Through `fetch` and a blob rather than a plain navigation to the URL. The reason
 * is the failure path: a 403 or a 500 that arrives as a navigation replaces the
 * whole page with a JSON error document, and somebody who asked for a backup finds
 * themselves looking at `{"error":"…"}` with no way back. The cost is that the bytes
 * pass through the page once, which for one homelab installation's history is a few
 * megabytes; the server still streams, so nothing is held twice on that side.
 *
 * The filename comes from the server's own `Content-Disposition` rather than being
 * made up here. It is the same string either way, but only one place should decide
 * what a backup file is called.
 */
async function downloadBackup(button) {
  const scope = $('#backup-scope')?.value || 'config';
  const days = $('#backup-days')?.value || '30';
  const query = scope === 'history' ? `?scope=history&days=${encodeURIComponent(days)}` : '?scope=config';
  const error = $('#backup-error');
  if (error) error.textContent = '';

  button.disabled = true;
  try {
    const res = await fetch(`/api/backup${query}`, { credentials: 'same-origin' });
    if (!res.ok) throw new Error(errorFrom(await res.text()) || t('common.error'));
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = filenameFrom(res.headers.get('Content-Disposition')) || 'probeglass-backup.json';
    document.body.append(link);
    link.click();
    link.remove();
    // Revoked on the next turn of the event loop rather than immediately: some
    // browsers have not started reading the blob at the moment `click()` returns.
    setTimeout(() => URL.revokeObjectURL(url), 0);
    toast(t('backup.downloaded'));
  } catch (err) {
    if (error) error.textContent = err.message;
  } finally {
    button.disabled = false;
  }
}

/**
 * downloadConfig writes the installation out as the YAML a file-driven setup is
 * configured from. It is the other direction from the backup: no accounts, no
 * history, no incidents — just the three things a configuration file can hold.
 */
async function downloadConfig(button) {
  const error = $('#backup-error');
  if (error) error.textContent = '';
  button.disabled = true;
  try {
    const res = await fetch('/api/config/export', { credentials: 'same-origin' });
    if (!res.ok) throw new Error(errorFrom(await res.text()) || t('common.error'));
    const text = await res.text();
    const url = URL.createObjectURL(new Blob([text], { type: 'application/yaml' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = 'probeglass.yaml';
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 0);
    toast(t('configExport.downloaded'));
  } catch (err) {
    if (error) error.textContent = err.message;
  } finally {
    button.disabled = false;
  }
}

/**
 * restoreFromFile sends the chosen file as the body of one request.
 *
 * The file object is the body: it is a `Blob`, `fetch` streams it, and nothing is
 * read into a string on the way. `decodeJSON` is deliberately not used here — it
 * caps the body at a megabyte, and a backup with history is several times that.
 *
 * Two confirmations, and the second one is the one that says what is about to
 * happen. A restore replaces sensors, channels, accounts and settings with what the
 * file says; there is no partial restore and no undo beyond the copy the server
 * takes first, and a single "are you sure" is a question people answer reflexively.
 */
async function restoreFromFile(input) {
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;

  const error = $('#backup-error');
  if (error) error.textContent = '';
  if (!window.confirm(t('backup.confirmRestore', { name: file.name }))) return;
  if (!window.confirm(t('backup.confirmRestoreAgain'))) return;

  const button = $('[data-action="backup-file"]');
  if (button) button.disabled = true;
  try {
    const res = await withPassphrase((passphrase) => fetch('/api/restore', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', ...(passphrase ? { 'X-Backup-Passphrase': passphrase } : {}) },
      body: file,
    }));
    const text = await res.text();
    if (!res.ok) throw new Error(errorFrom(text) || t('common.error'));
    finishRestore(JSON.parse(text || '{}'));
  } catch (err) {
    if (error) error.textContent = err.message;
    if (button) button.disabled = false;
  }
}

/**
 * finishRestore reports a restore and reloads the page.
 *
 * What was put back, what happened to the previous state, and — if the file brings
 * back sessions that were signed out after it was written — that. All three go into
 * one sentence, because the page is about to be replaced and a message that arrives
 * after the reload is a message nobody reads. The reload is the only way to be sure
 * nothing of the old installation, the accounts and roles included, is on screen.
 */
function finishRestore(out) {
  const counts = out.counts || {};
  let message = t('backup.restored', { sensors: counts.sensors ?? 0, channels: counts.channels ?? 0 });
  if (out.safety_copy) message += ' ' + t('backup.safetyCopy', { name: out.safety_copy });
  if (out.token_epoch_notice) message += ' ' + t('backup.epochNotice');
  if (out.selection_notice) message += ' ' + t('backup.selectionNotice');
  toast(message);
  setTimeout(() => location.reload(), 4000);
}

/** filenameFrom reads the suggested name out of a Content-Disposition header. */
function filenameFrom(header) {
  const match = /filename="?([^";]+)"?/.exec(header || '');
  return match ? match[1] : '';
}

/** errorFrom pulls the server's sentence out of an error body, if there is one. */
function errorFrom(text) {
  try {
    return JSON.parse(text).error || '';
  } catch {
    return '';
  }
}

async function onPasswordChange(event) {
  event.preventDefault();
  const form = event.target;
  const error = $('#password-error');
  error.textContent = '';
  try {
    await api('/api/password', {
      method: 'PUT',
      body: {
        current_password: form.elements.current_password.value,
        new_password: form.elements.new_password.value,
      },
    });
    form.reset();
    toast(t('settings.passwordChanged'));
  } catch (err) {
    error.textContent = err.message;
  }
}

/**
 * onStatusSectionClick handles the section editor's own controls and returns
 * whether it did. It is one function because the four buttons share the same
 * "find the index, change the draft, redraw the list" shape.
 */
function onStatusSectionClick(target) {
  if (target.closest('[data-status-from-groups]')) {
    const sections = statusSectionsFromGroups();
    if (!sections.length) {
      toast(t('status.fromGroupsNone'));
      return true;
    }
    const cfg = statusConfig();
    if ((cfg.sections || []).length && !confirmDialog(t('status.fromGroupsConfirm'))) return true;
    cfg.sections = sections;
    renderStatusSections();
    return true;
  }
  if (target.closest('[data-status-add-notice]')) {
    collectStatusIcons();
    const cfg = statusConfig();
    cfg.notices = cfg.notices || [];
    cfg.notices.push({ text: '', colour: '', icon: '' });
    renderStatusNotices();
    setTimeout(() => {
      const input = $(`[data-notice-text="${cfg.notices.length - 1}"]`);
      if (input) input.focus();
    }, 0);
    return true;
  }
  const noticeIcon = target.closest('[data-notice-icon]');
  if (noticeIcon) {
    const index = Number(noticeIcon.dataset.noticeIcon);
    const ref = noticeIcon.dataset.iconRef || '';
    const cfg = statusConfig();
    if ((cfg.notices || [])[index]) cfg.notices[index].icon = ref;
    const notice = noticeIcon.closest('.status-notice');
    const hidden = notice?.querySelector('input[type="hidden"]');
    if (hidden) hidden.value = ref;
    const slot = notice?.querySelector('.icon-slot');
    if (slot) slot.innerHTML = ref ? iconUI.iconMarkup(ref, { size: 20 }) : '';
    for (const button of $$('[data-notice-icon]', notice)) {
      const current = (button.dataset.iconRef || '') === ref;
      button.classList.toggle('is-current', current);
      button.setAttribute('aria-pressed', current ? 'true' : 'false');
    }
    return true;
  }
  const removeNotice = target.closest('[data-notice-remove]');
  if (removeNotice) {
    collectStatusIcons();
    const index = Number(removeNotice.dataset.noticeRemove);
    const cfg = statusConfig();
    if ((cfg.notices || [])[index]) {
      cfg.notices.splice(index, 1);
      renderStatusNotices();
    }
    return true;
  }
  if (target.closest('[data-status-add-section]')) {
    collectStatusIcons();
    const cfg = statusConfig();
    cfg.sections.push({ title: '', colour: '', sensors: [] });
    renderStatusSections();
    setTimeout(() => {
      const input = $(`[data-section-title="${cfg.sections.length - 1}"]`);
      if (input) input.focus();
    }, 0);
    return true;
  }
  const pick = target.closest('[data-section-sensors]');
  if (pick) {
    openStatusSensors(Number(pick.dataset.sectionSensors));
    return true;
  }
  const remove = target.closest('[data-section-remove]');
  if (remove) {
    collectStatusIcons();
    const index = Number(remove.dataset.sectionRemove);
    const cfg = statusConfig();
    if (cfg.sections[index]) {
      cfg.sections.splice(index, 1);
      renderStatusSections();
    }
    return true;
  }
  const up = target.closest('[data-section-up]');
  const down = target.closest('[data-section-down]');
  if (up || down) {
    collectStatusIcons();
    const index = Number((up || down).dataset.sectionUp ?? (up || down).dataset.sectionDown);
    const other = up ? index - 1 : index + 1;
    const cfg = statusConfig();
    if (cfg.sections[index] && cfg.sections[other]) {
      [cfg.sections[index], cfg.sections[other]] = [cfg.sections[other], cfg.sections[index]];
      renderStatusSections();
    }
    return true;
  }
  return false;
}

async function onSettingsClick(event) {
  // The category tabs first: they are not an action and carry no data-action, and
  // the two are in the same container so that one delegated listener serves both.
  const tab = event.target.closest('[data-category]');
  if (tab) {
    showSettingsCategory(tab.dataset.category);
    return;
  }
  if (event.target.closest('[data-settings-home]')) {
    showSettingsCategory('');
    return;
  }
  // The overview's tiles: a category of this page, a panel inside one, or
  // another view altogether.
  const tile = event.target.closest('[data-hub-category], [data-hub-route]');
  if (tile) {
    if (tile.dataset.hubRoute) {
      setRoute(tile.dataset.hubRoute);
      return;
    }
    showSettingsCategory(tile.dataset.hubCategory);
    const target = tile.dataset.hubPanel
      ? $(`#settings-body [data-panel="${tile.dataset.hubPanel}"]`)
      : $('#view-settings');
    target?.scrollIntoView({ block: 'start' });
    return;
  }
  const jump = event.target.closest('[data-jump]');
  if (jump) {
    $(`#settings-body [data-panel="${jump.dataset.jump}"]`)?.scrollIntoView({ block: 'start' });
    return;
  }

  // The widget picker's arrows and its reset, likewise: neither is a data-action.
  const pick = event.target.closest('[data-pick-move]');
  if (pick) {
    movePickedWidget(pick.dataset.pickId, Number(pick.dataset.pickMove));
    return;
  }
  if (event.target.closest('[data-pick-reset]')) {
    await persistWidgets(widgetsUI.DEFAULT_IDS.slice());
    return;
  }

  // The status page's sections are edited in place: their controls carry the
  // section's index rather than an action, because the decision belongs to the
  // form and not to a modal.
  if (onStatusSectionClick(event.target)) return;

  const button = event.target.closest('[data-action]');
  if (!button) return;
  const action = button.dataset.action;
  const account = state.users.find((u) => u.id === Number(button.dataset.id));
  try {
    if (action === 'copy-key') {
      if (await copyText($('#api-key').textContent.trim())) toast(t('settings.copied'));
    } else if (action === 'new-key') {
      const result = await api('/api/api-key', { method: 'POST' });
      await renderSettings();
      toast(t('settings.rotateKey'));
      void result;
    } else if (action === 'drop-key') {
      await api('/api/api-key', { method: 'DELETE' });
      await renderSettings();
    } else if (action === 'invite-copy') {
      if (await copyText($('#invite-link').textContent.trim())) toast(t('settings.copied'));
    } else if (action === 'invite-withdraw') {
      if (!confirmDialog(t('invites.confirmWithdraw'))) return;
      await api(`/api/invites/${Number(button.dataset.id)}`, { method: 'DELETE' });
      state.newInvite = null;
      await loadInvites();
      await renderSettings();
      toast(t('invites.withdrawn'));
    } else if (action === 'security-run') {
      await runSecurityCheck(button);
    } else if (action === 'audit-more') {
      await loadAudit(true);
    } else if (action === 'backup-seal') {
      await setBackupPassphrase();
    } else if (action === 'backup-unseal') {
      if (!confirmDialog(t('backupSeal.confirmRemove'))) return;
      await api('/api/backups/passphrase', { method: 'DELETE' });
      await loadBackups();
      await renderSettings();
      toast(t('backupSeal.removed'));
    } else if (action === 'backup-now') {
      const entry = await api('/api/backups', { method: 'POST' });
      await loadBackups();
      await renderSettings();
      toast(t('backupHistory.written', { name: entry.name }));
    } else if (action === 'backup-get') {
      await downloadHistoryBackup(button.dataset.name);
    } else if (action === 'backup-restore') {
      await restoreHistoryBackup(button.dataset.name);
    } else if (action === 'backup-delete') {
      if (!confirmDialog(t('backupHistory.confirmDelete', { name: button.dataset.name }))) return;
      await api(`/api/backups/${encodeURIComponent(button.dataset.name)}`, { method: 'DELETE' });
      await loadBackups();
      await renderSettings();
      toast(t('backupHistory.deleted'));
    } else if (action === 'readkey-copy') {
      if (await copyText($('#readkey-secret').textContent.trim())) toast(t('settings.copied'));
    } else if (action === 'readkey-revoke') {
      if (!confirmDialog(t('readKeys.confirmRevoke', { name: button.dataset.name }))) return;
      await api(`/api/read-keys/${Number(button.dataset.id)}`, { method: 'DELETE' });
      state.newReadKey = null;
      await loadReadKeys();
      await renderSettings();
      toast(t('readKeys.revoked'));
    } else if (action === 'copy-doctor') {
      if (await copyText($('#doctor-command').textContent.trim())) toast(t('settings.copied'));
    } else if (action === 'doctor-run') {
      await runDoctor(button);
    } else if (action === 'backup-download') {
      await downloadBackup(button);
    } else if (action === 'config-export') {
      await downloadConfig(button);
    } else if (action === 'metrics-copy') {
      if (await copyText($('#metrics-token').value)) toast(t('settings.copied'));
    } else if (action === 'metrics-rotate') {
      await rotateMetricsToken();
    } else if (action === 'metrics-disable') {
      await disableMetricsToken();
    } else if (action === 'status-enable') {
      await setStatusToken('PUT');
      toast(t('status.enabled'));
    } else if (action === 'status-copy') {
      if (await copyText($('#status-url').value)) toast(t('settings.copied'));
    } else if (action === 'status-rotate') {
      if (!confirmDialog(t('status.rotateConfirm'))) return;
      await setStatusToken('PUT');
      toast(t('status.rotated'));
    } else if (action === 'status-disable') {
      if (!confirmDialog(t('status.disableConfirm'))) return;
      await setStatusToken('DELETE');
      toast(t('status.disabled'));
    } else if (action === 'status-save') {
      await saveStatusPage();
    } else if (action === 'status-background-remove') {
      await removeStatusBackground();
    } else if (action === 'backup-file') {
      $('#restore-file').click();
    } else if (action === 'tour') {
      await openTour();
    } else if (action === 'logout') {
      // The settings page no longer carries a sign-out button — it lives in the
      // account menu now, where it is looked for — but the branch stays: a stale
      // page still in the browser may be showing the old button.
      await signOut();
    } else if (action === 'user-new') {
      users.openUserEditor(null);
    } else if (action === 'user-edit' && account) {
      users.openUserEditor(account);
    } else if (action === 'user-password' && account) {
      users.openUserPassword(account);
    } else if (action === 'user-toggle' && account) {
      await setUserDisabled(account, !account.disabled);
    } else if (action === 'user-delete' && account) {
      await removeUser(account);
    } else if (action === 'totp-start') {
      await users.startEnrolment();
    } else if (action === 'totp-disable') {
      users.openConfirm({
        title: t('totp.disable'),
        message: t('totp.why'),
        mode: 'totp-off',
      });
    } else if (action === 'totp-recovery') {
      users.openConfirm({
        title: t('totp.renew'),
        message: t('totp.codesBody'),
        mode: 'totp-codes',
      });
    } else if (action === 'drop-examples') {
      await removeExampleData();
    } else if (action === 'site-new') {
      openSiteDialog(null);
    } else if (action === 'site-edit') {
      const site = state.sites.find((s) => s.name === button.dataset.name);
      if (site) openSiteDialog(site);
    } else if (action === 'site-delete') {
      const site = state.sites.find((s) => s.name === button.dataset.name);
      if (site) await removeSite(site);
    } else if (action === 'group-new') {
      openLabelEditor('group', '', null, { creating: true });
    } else if (action === 'group-edit') {
      const group = iconUI.groupOf(state.groups, button.dataset.name);
      openLabelEditor('group', button.dataset.name, group);
    } else if (action === 'group-forget') {
      await openGroupDelete(button.dataset.name);
    } else if (action === 'tag-new') {
      openLabelEditor('tag', '', null, { creating: true });
    } else if (action === 'tag-edit') {
      const tag = iconUI.groupOf(state.tags, button.dataset.name);
      openLabelEditor('tag', button.dataset.name, tag);
    } else if (action === 'tag-forget') {
      const tag = iconUI.groupOf(state.tags, button.dataset.name);
      await forgetLabel('tag', button.dataset.name, tag);
    } else if (action === 'window-new') {
      openWindowEditor(null);
    } else if (action === 'window-edit') {
      const w = (state.windows || []).find((x) => String(x.id) === button.dataset.id);
      if (w) openWindowEditor(w);
    } else if (action === 'window-delete') {
      const w = (state.windows || []).find((x) => String(x.id) === button.dataset.id);
      if (w) await removeWindow(w);
    } else if (action === 'map-save') {
      await saveMap();
    }
  } catch (err) {
    toast(err.message, 'error');
  }
}

/**
 * copyText puts text on the clipboard and reports whether it got there.
 *
 * The dashboard is usually reached over plain HTTP on a home network, where the
 * clipboard API refuses to run — it is restricted to secure contexts. The older
 * execCommand route still works there inside a click, so it is the fallback; if
 * that fails too, the text is left selected in a field for a manual copy and the
 * toast says so instead of claiming success. Callers report success themselves,
 * and only when this returns true.
 */
async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Not a secure context, or permission denied: try the older route.
  }
  const node = document.createElement('textarea');
  node.value = text;
  node.setAttribute('readonly', '');
  node.className = 'offscreen';
  document.body.appendChild(node);
  node.select();
  let copied = false;
  try {
    copied = document.execCommand('copy');
  } catch {
    copied = false;
  }
  if (copied) {
    node.remove();
    return true;
  }
  // Leave the field selected for Ctrl+C, and tidy it away once focus moves on.
  node.addEventListener('blur', () => node.remove(), { once: true });
  node.focus();
  toast(t('settings.copyManual'));
  return false;
}

/**
 * generateSecret returns 128 random bits as hex. Hex on purpose: a community or
 * a passphrase is typed into a device's own form, and a value with punctuation
 * in it is a value some of those forms refuse.
 */
function generateSecret() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return [...bytes].map((b) => b.toString(16).padStart(2, '0')).join('');
}

// One listener for every Generate button. It fills the field, reveals it so the
// value can be read while it is being stored on the device, and copies it. The
// scope is the form or dialog the button lives in, so the named input cannot be
// confused with one of the same name in another open dialog.
document.addEventListener('click', (event) => {
  const button = event.target.closest('[data-generate-secret]');
  if (!button) return;
  const scope = button.closest('form, dialog') || document;
  const input = scope.querySelector(`input[name="${button.dataset.generateSecret}"]`);
  if (!input) return;
  const value = generateSecret();
  input.value = value;
  input.type = 'text';
  input.dispatchEvent(new Event('input', { bubbles: true }));
  input.dispatchEvent(new Event('change', { bubbles: true }));
  input.focus();
  input.select();
  copyText(value).then((copied) =>
    toast(t(copied ? 'common.generatedCopied' : 'common.generatedManual')));
});

async function setUserDisabled(account, disabled) {
  await api(`/api/users/${account.id}`, { method: 'PUT', body: { disabled } });
  await loadUsers(true);
  await renderSettings();
  toast(t('users.updated'));
}

async function removeUser(account) {
  if (!confirmDialog(t('users.deleteConfirm', { name: account.username }))) return;
  await api(`/api/users/${account.id}`, { method: 'DELETE' });
  await loadUsers(true);
  await renderSettings();
  toast(t('users.deleted'));
}

/**
 * removeExampleData clears out everything the dashboard came with.
 *
 * The confirmation carries the counts, because this is the one button in the
 * product that removes history rather than adding configuration, and the numbers
 * are what make it a decision rather than a reflex.
 */
async function removeExampleData() {
  const data = state.exampleData || { sensors: 0, results: 0, incidents: 0, sites: 0 };
  if (!confirmDialog(t('examples.confirm', { sensors: data.sensors, sites: data.sites || 0 }))) return;
  const removed = await api('/api/examples', { method: 'DELETE' });
  // The counts that come back are what was actually there, which is not
  // necessarily what the panel was showing: somebody may have added or removed a
  // sensor in another tab in between.
  toast(t('examples.removed', removed));
  state.exampleData = { sensors: 0, results: 0, incidents: 0, sites: 0 };
  await loadExampleData(true);
  await refresh({ background: true });
  await renderSettings();
}

// ---------------------------------------------------------------------------
// responsive charts
// ---------------------------------------------------------------------------

let resizeTimer = null;
window.addEventListener('resize', () => {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    if (state.detail) loadDetailBody(state.detail);
  }, 250);
});

initHelp();
boot();
