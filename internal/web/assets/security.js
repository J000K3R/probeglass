// The Security category of the settings page: the security check and the
// audit log. Markup only; app.js loads the data and wires the buttons.

import { t, locale } from './i18n.js';
import { esc } from './charts.js';

const LEVELS = ['fail', 'warn', 'info', 'ok'];

/** checkPanel is the security check: a button, a summary and the findings. */
export function checkPanel(result) {
  return `
    <section class="panel" data-panel="securitycheck" data-group="security">
      <div class="panel-head">
        <h2>${esc(t('security.check.title'))}</h2>
        <p class="panel-hint">${esc(t('security.check.hint'))}</p>
      </div>
      <div class="form-actions">
        <button class="btn btn-primary" data-action="security-run">${esc(t('security.check.run'))}</button>
      </div>
      <div id="security-result">${result ? checkMarkup(result) : `<p class="muted">${esc(t('security.check.notRun'))}</p>`}</div>
    </section>`;
}

/** checkMarkup draws one result of GET /api/security-check. */
export function checkMarkup(out) {
  const s = out.summary || {};
  const items = (f) => (f.items && f.items.length ? f.items.join(', ') : '');
  // A finding with one of several causes names it as its first item, and has
  // a sentence of its own for each: "backups.warn.off", "proxy.warn.behind".
  const text = (f) => {
    const vars = { n: f.n ?? 0, items: items(f), item: (f.items || [])[0] || '' };
    const sub = `security.check.${f.id}.${f.level}.${vars.item}`;
    const own = vars.item ? t(sub, vars) : sub;
    return own !== sub ? own : t(`security.check.${f.id}.${f.level}`, vars);
  };
  const rows = (out.findings || []).map((f) => `
      <li class="sec-finding lv-${esc(f.level)}">
        <span class="pill lv-${esc(f.level)}">${esc(t(`security.level.${f.level}`))}</span>
        <span class="sec-finding-body">
          <b>${esc(t(`security.check.${f.id}.title`))}</b>
          <span class="muted">${esc(text(f))}</span>
        </span>
      </li>`).join('');
  return `
    <div class="sec-summary">
      ${LEVELS.map((l) => `<span class="pill lv-${l}${s[l] ? '' : ' is-zero'}">${s[l] ?? 0} ${esc(t(`security.level.${l}`))}</span>`).join('')}
      <span class="muted small">${esc(new Date(out.ran_at).toLocaleString(locale()))}</span>
    </div>
    <ul class="sec-findings">${rows}</ul>`;
}

/** auditPanel is the audit log: a search, an outcome filter and the table. */
export function auditPanel() {
  return `
    <section class="panel" data-panel="audit" data-group="security">
      <div class="panel-head">
        <h2>${esc(t('audit.title'))}</h2>
        <p class="panel-hint">${esc(t('audit.hint'))}</p>
      </div>
      <div class="audit-tools">
        <input type="search" id="audit-search" placeholder="${esc(t('audit.search'))}" aria-label="${esc(t('audit.search'))}">
        <select id="audit-outcome" aria-label="${esc(t('audit.outcome'))}">
          <option value="">${esc(t('audit.outcome.all'))}</option>
          <option value="failed">${esc(t('audit.outcome.failed'))}</option>
          <option value="denied">${esc(t('audit.outcome.denied'))}</option>
          <option value="ok">${esc(t('audit.outcome.ok'))}</option>
        </select>
      </div>
      <div class="table-wrap">
        <table class="data-table audit-table">
          <thead><tr>
            <th>${esc(t('audit.when'))}</th>
            <th>${esc(t('audit.who'))}</th>
            <th>${esc(t('audit.what'))}</th>
            <th>${esc(t('audit.outcome'))}</th>
            <th>${esc(t('audit.from'))}</th>
          </tr></thead>
          <tbody id="audit-rows"><tr><td colspan="5" class="muted">${esc(t('audit.loading'))}</td></tr></tbody>
        </table>
      </div>
      <div class="form-actions">
        <button class="btn" data-action="audit-more" hidden>${esc(t('audit.more'))}</button>
      </div>
    </section>`;
}

// The words for an action. A sign-in event has its own; a change made
// through the API is its route, which becomes "created / changed / deleted"
// and the thing it was done to.
const VERB = { POST: 'created', PUT: 'changed', PATCH: 'changed', DELETE: 'deleted' };

export function actionLabel(action) {
  const own = t(`audit.action.${action}`);
  if (own !== `audit.action.${action}`) return own;
  const m = /^(POST|PUT|PATCH|DELETE) \/api\/(.+)$/.exec(action || '');
  if (!m) return action;
  const what = m[2].replace(/\/\{[^}]+\}/g, '').replace(/[-/]/g, ' ').trim();
  return t(`audit.verb.${VERB[m[1]]}`, { what });
}

/** auditRows draws entries as table rows. */
export function auditRows(entries) {
  if (!entries.length) return `<tr><td colspan="5" class="muted">${esc(t('audit.empty'))}</td></tr>`;
  return entries.map((e) => `
    <tr class="audit-${esc(e.outcome)}">
      <td class="small">${esc(new Date(e.at).toLocaleString(locale()))}</td>
      <td>${esc(e.actor || '—')}</td>
      <td>${esc(actionLabel(e.action))}${e.target ? ` <span class="muted small">${esc(e.target)}</span>` : ''}
        ${e.detail ? `<div class="muted small">${esc(e.detail)}</div>` : ''}</td>
      <td><span class="pill lv-${e.outcome === 'ok' ? 'ok' : e.outcome === 'denied' ? 'warn' : 'fail'}">${esc(t(`audit.outcome.${e.outcome}`))}</span></td>
      <td class="small muted">${esc(e.client || '')}</td>
    </tr>`).join('');
}
