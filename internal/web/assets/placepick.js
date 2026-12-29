// Saying where a site is, without knowing its coordinates.
//
// The site editor used to ask for a latitude and a longitude, which is a question
// almost nobody can answer about their own house. This puts a map in the editor: search
// for a town and press the spot, and the two number fields fill themselves in. They are
// still there, because they are what is saved, and because somebody who has the exact
// numbers should be able to type them.
//
// The search runs over the names the map already carries, in the browser. Asking a
// geocoding service instead would find every village and street — and would tell a
// stranger where the homelab is, one letter at a time. What the list does not have is
// found by looking: search the next bigger town, then press the right spot.

import { t } from './i18n.js';
import { esc } from './charts.js';
import * as mapUI from './map.js';

const MAX_HITS = 8;

// The two datasets write most places in English or in the local spelling. These are
// the German names of the bigger ones that are in neither, because German is a language
// this dashboard can be read in and "Wien" finding nothing would look like a fault.
const ALIASES = {
  agram: 'Zagreb', athen: 'Athens', belgrad: 'Belgrade', bozen: 'Bolzano', breslau: 'Wrocław',
  brussel: 'Brussels', bukarest: 'Bucharest', danzig: 'Gdańsk', florenz: 'Florence', genf: 'Geneva',
  genua: 'Genoa', kiew: 'Kyiv', kopenhagen: 'Copenhagen', krakau: 'Kraków', laibach: 'Ljubljana',
  lissabon: 'Lisbon', luttich: 'Liège', mailand: 'Milan', meran: 'Merano', moskau: 'Moscow', munchen: 'Munich',
  neapel: 'Naples', nizza: 'Nice', peking: 'Beijing', prag: 'Prague', pressburg: 'Bratislava',
  rom: 'Rome', singapur: 'Singapore', strassburg: 'Strasbourg', tokio: 'Tokyo', triest: 'Trieste',
  turin: 'Turin', venedig: 'Venice', warschau: 'Warsaw', wien: 'Vienna',
};

/** Lower case, no accents, ß as ss — what two spellings of one name have in common. */
function fold(text) {
  return text.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase()
    .replace(/ß/g, 'ss').replace(/ł/g, 'l').replace(/ø/g, 'o').trim();
}

/**
 * readCoordinates understands a pair pasted out of a map: "48.137, 11.575".
 *
 * A comma as the decimal sign is read too, as long as something else separates the two
 * numbers: "48,137 11,575".
 */
export function readCoordinates(text) {
  const match = /^\s*(-?\d{1,2}(?:\.\d+)?)\s*[,;\s]\s*(-?\d{1,3}(?:\.\d+)?)\s*$/.exec(text)
    || /^\s*(-?\d{1,2},\d+)\s*[;\s]\s*(-?\d{1,3},\d+)\s*$/.exec(text);
  if (!match) return null;
  const lat = Number(match[1].replace(',', '.'));
  const lon = Number(match[2].replace(',', '.'));
  return Math.abs(lat) <= 90 && Math.abs(lon) <= 180 ? { lat, lon } : null;
}

let index = null;

/** The list to search, built once and from the module that draws the same names. */
async function loadIndex() {
  if (!index) {
    const { places } = await import('./maplabels.js');
    index = places().map((place) => ({ ...place, folded: fold(place.name) }));
  }
  return index;
}

/** The places matching what was typed: beginnings before middles, big before small. */
function search(list, text) {
  const wanted = fold(text);
  if (wanted.length < 2) return [];
  const hits = [];
  for (const [alias, name] of Object.entries(ALIASES)) {
    if (!alias.startsWith(wanted)) continue;
    const place = list.filter((p) => p.name === name).sort((a, b) => a.zoom - b.zoom)[0];
    if (place) hits.push({ place, score: alias === wanted ? -1 : place.zoom });
  }
  for (const place of list) {
    const at = place.folded.indexOf(wanted);
    // The middle of a word is not a match: "bern" should not offer "Kaiserslauterbern".
    if (at < 0 || (at > 0 && /[a-z0-9]/.test(place.folded[at - 1]))) continue;
    if (hits.some((hit) => hit.place === place)) continue;
    const exact = place.folded === wanted;
    hits.push({ place, score: place.zoom + (exact ? 0 : 20) + (at > 0 ? 40 : 0) });
  }
  return hits.sort((a, b) => a.score - b.score).slice(0, MAX_HITS).map((hit) => hit.place);
}

/** The markup, for the site editor to put between its other fields. */
export function markup() {
  return `
    <div class="place-pick" data-place-pick>
      <label class="field"><span>${esc(t('sites.placeSearch'))}</span>
        <input type="search" data-place-query placeholder="${esc(t('sites.placeSearchPlaceholder'))}"
               autocomplete="off" spellcheck="false"></label>
      <div class="place-hits" data-place-hits hidden></div>
      <p class="muted small" data-place-note role="status" hidden></p>
      <div class="map-host place-map" data-place-map></div>
      <p class="muted small">${esc(t('sites.placeHint'))}</p>
    </div>`;
}

/**
 * mount brings the picker inside `form` to life and returns what stops it.
 *
 * `lat` and `lon` are the two number fields. They hold the answer; the pin only shows
 * it, so typing into them moves the pin and pressing the map writes into them.
 */
export function mount(form, { tileURL, attribution, borders, near = [] } = {}) {
  const query = form.querySelector('[data-place-query]');
  const hits = form.querySelector('[data-place-hits]');
  const note = form.querySelector('[data-place-note]');
  const lat = form.elements.namedItem('lat');
  const lon = form.elements.namedItem('lon');
  let found = [];
  let stopped = false;

  const current = () => {
    if (lat.value.trim() === '' || lon.value.trim() === '') return null;
    const site = {
      name: '', icon: form.elements.namedItem('icon')?.value || '',
      kind: form.elements.namedItem('kind').value,
      lat: Number(lat.value), lon: Number(lon.value),
    };
    return Math.abs(site.lat) <= 90 && Math.abs(site.lon) <= 180 ? site : null;
  };

  const map = mapUI.mount(form.querySelector('[data-place-map]'), {
    sites: [current()].filter(Boolean),
    near, tileURL, attribution, borders,
    onPick: (y, x) => choose({ lat: y, lon: x }),
  });

  function choose(at, options) {
    // Four decimals are eleven metres, which is closer than anybody can press.
    lat.value = String(Number(at.lat.toFixed(4)));
    lon.value = String(Number(at.lon.toFixed(4)));
    map.place(current(), options);
  }

  function showHits(list, message = '') {
    found = list;
    hits.hidden = !list.length;
    hits.innerHTML = list.map((place, i) => `
      <button type="button" class="place-hit" data-place-hit="${i}">
        <span>${esc(place.name)}</span>
        <span class="coord">${place.lat.toFixed(2)}, ${place.lon.toFixed(2)}</span>
      </button>`).join('');
    note.hidden = !message;
    note.textContent = message;
  }

  function take(place) {
    showHits([]);
    choose(place, { show: true });
  }

  let turn = 0;
  async function onQuery() {
    const mine = ++turn;
    const text = query.value;
    const at = readCoordinates(text);
    if (at) {
      take(at);
      return;
    }
    if (fold(text).length < 2) {
      showHits([]);
      return;
    }
    let list;
    try {
      list = await loadIndex();
    } catch {
      if (!stopped) showHits([], t('sites.placeFailed'));
      return;
    }
    // Something else has been typed, or the window closed, while the names loaded.
    if (stopped || mine !== turn) return;
    const result = search(list, text);
    showHits(result, result.length ? '' : t('sites.placeNone'));
  }

  function onQueryKey(event) {
    if (event.key === 'ArrowDown') {
      hits.querySelector('button')?.focus();
      event.preventDefault();
    }
    if (event.key !== 'Enter') return;
    // Enter in a form saves it, and here it means "this place".
    event.preventDefault();
    if (found.length) take(found[0]);
  }

  function onHitKey(event) {
    const button = event.target.closest('[data-place-hit]');
    if (!button || !['ArrowDown', 'ArrowUp'].includes(event.key)) return;
    event.preventDefault();
    const next = event.key === 'ArrowDown' ? button.nextElementSibling : button.previousElementSibling;
    if (next) next.focus();
    else if (event.key === 'ArrowUp') query.focus();
  }

  query.addEventListener('input', onQuery);
  query.addEventListener('keydown', onQueryKey);
  // Browsers submit on the keypress, and a keydown that was handled normally takes it
  // away. Not for every way of typing, so it is said here as well.
  query.addEventListener('keypress', (event) => {
    if (event.key === 'Enter') event.preventDefault();
  });
  hits.addEventListener('keydown', onHitKey);
  hits.addEventListener('click', (event) => {
    const button = event.target.closest('[data-place-hit]');
    if (!button) return;
    take(found[Number(button.dataset.placeHit)]);
    query.focus();
  });
  const onTyped = () => map.place(current(), { show: true });
  lat.addEventListener('change', onTyped);
  lon.addEventListener('change', onTyped);
  const onKind = (event) => {
    if (event.target.name === 'kind' || event.target.name === 'icon') map.place(current());
  };
  form.addEventListener('change', onKind);

  return () => {
    stopped = true;
    form.removeEventListener('change', onKind);
    map.unmount();
  };
}
