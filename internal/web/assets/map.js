// The map.
//
// Sites have coordinates, so they can be drawn where they are. This is a
// slippy map written out by hand — Web Mercator, drag and zoom — because the
// alternative is a mapping library, and a mapping library is a build step, a
// dependency and half a megabyte for what is forty lines of arithmetic.
//
// Underneath the markers it draws a world of its own — the coastlines, the lakes and
// rivers, the country and province borders and their names — out of datasets that live
// in this directory rather than off a tile server, and that is a deliberate
// change of direction rather than a missing feature. The free tile servers a
// third-party application used to be able to lean on are gone: OpenStreetMap's
// usage policy stopped allowing them in 2025, and what their servers answer an
// application now is a picture of a refusal — HTTP 200, so the browser counts it
// as a tile that loaded, and the reader gets to look at a block notice where a
// country should be. An operator who does want real tiles can still enter a tile
// address in Settings and this file honours it. An operator who does not gets a
// map, and nobody anywhere hears which addresses a homelab is watching.
//
// Three rules shape the whole file:
//
//   * The markers depend on the projection and on nothing else. Not on a tile
//     having loaded, not on the network being up. A homelab behind a firewall
//     still gets an honest picture: the graticule the stylesheet paints
//     underneath, every place in the right spot relative to every other, and one
//     sentence saying what is missing. An empty grey rectangle with no
//     explanation is the failure mode this is built on avoiding.
//
//   * The map's own world is under the tiles, so a configured tile server covers
//     it and an unreachable one uncovers it — the tile images hide
//     themselves on error, and the world is what is left. The order is the whole
//     mechanism; nothing here decides when to show one or the other.
//
//   * Colour already means status everywhere else in the dashboard, so it means
//     status here too, and the kind of place — in the house or somewhere else —
//     is carried by shape: a round pin against a diamond. Shape also
//     survives being printed, being photographed and being seen by somebody who
//     cannot tell red from green.

import { t } from './i18n.js';
import { esc, fmtLatency, sensorReading } from './charts.js';
import { iconMarkup } from './icons.js';
import { RANK, worstStatus } from './layouts.js';
import { overlayHost } from './tooltip.js';
import { SVG_NS, createOutline } from './outline.js';

const TILE = 256;
const MIN_ZOOM = 1;
const MAX_ZOOM = 19;
// Where a single site (or a cluster of them in one street) starts out. Going
// straight to 15 because the arithmetic allows it would drop the reader onto one
// rooftop with no idea which town it is in.
const START_ZOOM = 11;
// How deep "zoom to these places" may go. Deeper than START_ZOOM because the reader
// asked for it, and it is the zoom that decides whether two places can be told apart.
const SPLIT_ZOOM = 15;

// Two pins closer than this many pixels are drawn as one. It is a little less than the
// width of a pin: nearer than that and the lower one can neither be seen nor pressed.
const CLUSTER_PX = 28;
const CLUSTER_PX_COMPACT = 10;

// The wheel. The first event of a gesture always zooms one step, so a mouse whose
// notches are small still answers; after that a step costs this much scrolling and this
// much time, because a trackpad sends dozens of events for one swipe and used to go
// from a continent to a rooftop on it.
const WHEEL_STEP = 80;
const WHEEL_GAP_MS = 80;
const WHEEL_IDLE_MS = 250;

// A press that moves less than this is a click.
const CLICK_SLOP = 5;

const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);

// --- Web Mercator, in world pixels at a given zoom -------------------------

function lonToX(lon, z) {
  return ((lon + 180) / 360) * TILE * 2 ** z;
}

function latToY(lat, z) {
  const s = Math.sin((clamp(lat, -85.05112878, 85.05112878) * Math.PI) / 180);
  return (0.5 - Math.log((1 + s) / (1 - s)) / (4 * Math.PI)) * TILE * 2 ** z;
}

function xToLon(x, z) {
  return (x / (TILE * 2 ** z)) * 360 - 180;
}

function yToLat(y, z) {
  const n = Math.PI - (2 * Math.PI * y) / (TILE * 2 ** z);
  return (180 / Math.PI) * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n)));
}

/**
 * svgLayer builds an empty map layer.
 *
 * The positioning is the stylesheet's — `position: absolute; inset: 0` — and the
 * contents are the layer module's. Building it here rather than in the module is what
 * lets the layer be in the right place in the stack from the first frame, whether or
 * not the module that fills it has been fetched yet.
 */
function svgLayer(className) {
  const node = document.createElementNS(SVG_NS, 'svg');
  node.setAttribute('class', className);
  node.setAttribute('aria-hidden', 'true');
  node.setAttribute('focusable', 'false');
  return node;
}

/**
 * tileAddress fills in a tile template.
 *
 * {z}, {x} and {y} are the address. {s} is optional and rotates through a, b and
 * c — the convention every tile server that offers subdomains uses, and the
 * reason a template is allowed to carry a placeholder this file otherwise has no
 * use for. The server refuses a template without the first three, so there is
 * nothing to check here.
 */
function tileAddress(template, z, x, y) {
  let url = template;
  if (url.includes('{s}')) {
    const subs = ['a', 'b', 'c'];
    url = url.replace('{s}', subs[Math.abs(x + y) % subs.length]);
  }
  return url.replace('{z}', z).replace('{x}', x).replace('{y}', y);
}

/**
 * mount draws the map into `host` and returns the function that stops it.
 *
 * Everything is built here rather than in a render function elsewhere: a map is
 * stateful in a way markup is not — a centre, a zoom, a transform mid-drag, a
 * popover hanging off a marker — and splitting that across two places is how the
 * two views of it drift apart.
 */
export function mount(host, opts = {}) {
  if (!host) return () => {};

  let sites = (opts.sites || []).filter((s) => placed(s));
  const sensorsBySite = new Map();
  // The header's mini map: 150 pixels, no names, and pins that are dots.
  const compact = opts.labels === false;
  // The map in the site editor: a press on it answers with a coordinate.
  const picking = typeof opts.onPick === 'function';

  function takeSensors(sensors) {
    sensorsBySite.clear();
    for (const sensor of sensors || []) {
      const key = sensor.site || '';
      if (!sensorsBySite.has(key)) sensorsBySite.set(key, []);
      sensorsBySite.get(key).push(sensor);
    }
  }
  takeSensors(opts.sensors);

  const view = { z: START_ZOOM, cx: 0, cy: 0 };
  let dragging = null;
  let pinch = null;
  // The pins as they were last drawn: one entry per pin, with the places behind it.
  let groups = [];
  let settleTimer = null;
  let tilesOK = 0;
  let tilesFailed = 0;

  // --- the furniture -------------------------------------------------------

  const canvas = document.createElement('div');
  canvas.className = `map-canvas${compact ? ' is-compact' : ''}${picking ? ' is-picking' : ''}`;
  canvas.tabIndex = 0;
  canvas.setAttribute('role', 'application');
  canvas.setAttribute('aria-label', t(picking ? 'map.pickAria' : 'map.aria'));

  const outline = createOutline();
  // The water, the border and name layers are built empty here and filled by modules
  // that are fetched afterwards. Those files are nearly two megabytes between them and
  // are needed only in this view, so importing them at the top of this file would make
  // every page load in the dashboard pay for a map nobody opened. They arrive a frame
  // or two after the first draw, and until they do the map is a map: coastlines,
  // graticule and pins, exactly as it was before they existed.
  //
  // `borders: false` is the setting, which is labelled "Draw country, province and
  // district borders" and is about the lines and the names and nothing else. It is
  // decided here rather than after the fetch, because a layer somebody has turned off
  // must not be downloaded either.
  const wanted = opts.borders !== false;
  // The water is not behind that setting. It is the ground: a lake is where the map says
  // there is a lake whether or not the borders are on, and a country whose lakes and
  // rivers disappear when somebody turns the borders off is a map that drew a different
  // world without being asked to. So mapwater.js is imported either way.
  // The names are a second file again, and `labels: false` — which is how the header's
  // mini map mounts — has to keep it out of the browser's queue rather than merely off
  // the screen. A layer that is imported and then not filled still costs the operator
  // 220 KB of names for a 150-pixel widget, and the comment in widgets.js promises it
  // does not. So the import itself is what is conditional here.
  const withLabels = wanted && opts.labels !== false;
  const waterNode = svgLayer('map-water');
  const borderNode = svgLayer('map-borders');
  const labelNode = document.createElement('div');
  labelNode.className = 'map-labels';
  const tiles = document.createElement('div');
  tiles.className = 'map-tiles';
  const markers = document.createElement('div');
  markers.className = 'map-markers';
  // The order is the design: coastlines, then the water inside them, then the country
  // borders, then the province borders, then whatever tiles somebody configured, then
  // the names, then the pins. See the second rule at the top of the file.
  const layers = [outline.node, waterNode, borderNode, tiles, labelNode, markers];
  canvas.append(...layers);

  /** Move every layer at once. One list, so that none can be left behind. */
  function shiftLayers(transform) {
    for (const layer of layers) layer.style.transform = transform;
  }

  // null until the module that fills the layer arrives, and one of them may arrive
  // without the others.
  let water = null;
  let borders = null;
  let labels = null;

  Promise.all([
    import('./mapwater.js'),
    wanted ? import('./mapborders.js') : Promise.resolve(null),
    withLabels ? import('./maplabels.js') : Promise.resolve(null),
  ]).then(([waterMod, borderMod, labelMod]) => {
    // The map may have been unmounted, or replaced by another mount, while the three
    // files were in flight. Filling a layer that is no longer on the page would
    // build 97 000 points for nobody.
    if (!canvas.isConnected) return;
    water = waterMod.fill(waterNode);
    // null when the setting is off, which is why the border layer is asked before it is
    // filled and not merely left off the screen.
    borders = borderMod ? borderMod.fill(borderNode) : null;
    // The names are not drawn in the header's mini map: it is a picture of where
    // things are, 150 pixels wide, and a place name on it is a word on top of the
    // thing it names. labelMod is null there, which is why this asks before it
    // fills.
    labels = labelMod ? labelMod.fill(labelNode, { lonToX, latToY }) : null;
    draw();
  }).catch((error) => {
    // The coastlines, the graticule and the pins are all still here, which is why
    // this is a console line and not a failed map.
    console.error('probeglass: could not draw the water, the borders and the names', error);
  });

  const note = document.createElement('p');
  note.className = 'map-note';
  note.hidden = true;

  const controls = document.createElement('div');
  controls.className = 'map-controls';
  controls.innerHTML = `
    <button type="button" data-map="in" title="${esc(t('map.zoomIn'))}" aria-label="${esc(t('map.zoomIn'))}">+</button>
    <button type="button" data-map="out" title="${esc(t('map.zoomOut'))}" aria-label="${esc(t('map.zoomOut'))}">−</button>
    <button type="button" data-map="fit" title="${esc(t(picking ? 'map.center' : 'map.reset'))}" aria-label="${esc(t(picking ? 'map.center' : 'map.reset'))}">⌂</button>`;

  const legend = document.createElement('div');
  legend.className = 'map-legend';
  legend.innerHTML = `
    <span><i class="legend-dot k-local"></i>${esc(t('map.legend.local'))}</span>
    <span><i class="legend-dot k-external"></i>${esc(t('map.legend.external'))}</span>
    <span><i class="legend-dot st-up"></i>${esc(t('status.up'))}</span>
    <span><i class="legend-dot st-warn"></i>${esc(t('status.warn'))}</span>
    <span><i class="legend-dot st-down"></i>${esc(t('status.down'))}</span>`;

  const credit = document.createElement('div');
  credit.className = 'map-attribution';
  credit.innerHTML = attributionMarkup(opts.attribution, opts.tileURL);
  // With no tile server there is nobody to credit, and an empty bordered box in
  // the corner reads as something that failed to load.
  credit.hidden = credit.innerHTML === '';
  legend.hidden = picking;

  host.append(canvas, controls, legend, note, credit);

  // Anything this module puts outside its own container — the line of sites that
  // could not be drawn — is remembered so that unmount can take it away again.
  const outside = [];
  const unplaced = (opts.sites || []).filter((s) => !placed(s));
  const missing = document.createElement('div');
  missing.className = 'map-unplaced';
  if (!picking) {
    host.after(missing);
    outside.push(missing);
  }

  /**
   * updateMissing says what this map is not showing.
   *
   * Two things can be absent: a place without coordinates, and a sensor that is on no
   * drawn place. The second matters more, because a map whose pins are all green while
   * a sensor that is not on it is down is a map that says "fine" and is wrong.
   */
  function updateMissing() {
    const drawn = new Set(sites.map((s) => s.name));
    let count = 0;
    let down = 0;
    for (const [name, list] of sensorsBySite) {
      if (drawn.has(name)) continue;
      count += list.length;
      down += list.filter(isFailing).length;
    }
    const lines = [];
    if (unplaced.length) {
      lines.push(`<strong>${esc(t('map.unplaced', { count: unplaced.length }))}</strong> ` +
        `${esc(t('map.unplacedHint'))} ${unplaced.map((s) => esc(s.name)).join(', ')}`);
    }
    if (count) {
      const text = t(count === 1 ? 'map.offMapOne' : 'map.offMap', { count });
      lines.push(esc(text) + (down
        ? ` <strong class="is-down">${esc(t('map.offMapDown', { count: down }))}</strong>` : ''));
    }
    missing.hidden = !lines.length;
    missing.innerHTML = lines.map((line) => `<div>${line}</div>`).join('');
  }

  // --- the view ------------------------------------------------------------

  /**
   * fitTo chooses the deepest zoom at which every one of these places is in view.
   *
   * In view means clear of the furniture as well: the legend lies over the bottom of
   * the map and the buttons over its right edge, and on a phone a pin that was fitted
   * under the legend could be seen through it and not pressed.
   */
  function fitTo(list, deepest) {
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    const pad = compact || picking
      ? { x: w * 0.1, top: h * 0.1, bottom: h * 0.1 }
      : { x: Math.min(60, w * 0.18), top: 34, bottom: Math.min(legend.offsetHeight + 60, h * 0.35) };
    for (let z = deepest; z >= MIN_ZOOM; z--) {
      const xs = list.map((s) => lonToX(s.lon, z));
      const ys = list.map((s) => latToY(s.lat, z));
      const dx = Math.max(...xs) - Math.min(...xs);
      const dy = Math.max(...ys) - Math.min(...ys);
      if (z > MIN_ZOOM && (dx > w - 2 * pad.x || dy > h - pad.top - pad.bottom)) continue;
      view.z = z;
      view.cx = (Math.max(...xs) + Math.min(...xs)) / 2;
      view.cy = (Math.max(...ys) + Math.min(...ys)) / 2 + (pad.bottom - pad.top) / 2;
      return;
    }
  }

  function fit() {
    if (sites.length) {
      fitTo(sites, START_ZOOM);
      return;
    }
    // No pin yet. In the site editor that is a new place, and the likeliest spot for
    // it is near the ones there already are.
    const near = (opts.near || []).filter((s) => placed(s));
    if (near.length) {
      fitTo(near, 6);
      return;
    }
    view.z = 2;
    view.cx = TILE * 2;
    view.cy = TILE * 2;
  }

  /** Keep the centre inside the world; centre it when the world is smaller. */
  function clampCentre() {
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    const span = TILE * 2 ** view.z;
    view.cx = span <= w ? span / 2 : clamp(view.cx, w / 2, span - w / 2);
    view.cy = span <= h ? span / 2 : clamp(view.cy, h / 2, span - h / 2);
  }

  function draw() {
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    const span = 2 ** view.z;
    const left = view.cx - w / 2;
    const top = view.cy - h / 2;

    tilesOK = 0;
    tilesFailed = 0;

    outline.setView(view.z, left, top);
    if (water) water.setView(view.z, left, top);
    if (borders) borders.setView(view.z, left, top);

    // Without a tile address there is no image to fetch, and this is not a loop
    // that quietly finds nothing to do: `src=""` resolves to the page's own
    // address, so it would have the browser request the dashboard again, once per
    // tile on the screen, at every zoom step. The tiles layer stays empty instead.
    let tileHTML = '';
    if (opts.tileURL) {
      const x0 = Math.floor(left / TILE);
      const x1 = Math.floor((left + w) / TILE);
      const y0 = Math.floor(top / TILE);
      const y1 = Math.floor((top + h) / TILE);
      for (let x = x0; x <= x1; x++) {
        if (x < 0 || x >= span) continue;
        for (let y = y0; y <= y1; y++) {
          if (y < 0 || y >= span) continue;
          const px = (x * TILE - left).toFixed(1);
          const py = (y * TILE - top).toFixed(1);
          tileHTML += `<img class="map-tile" alt="" draggable="false" loading="lazy" decoding="async"` +
            ` style="left:${px}px;top:${py}px" src="${esc(tileAddress(opts.tileURL, view.z, x, y))}">`;
        }
      }
    }
    tiles.innerHTML = tileHTML;
    // The pins first, although they lie on top: the names give way to them. A pin is
    // the thing the map is actually about, and a town's name half under it is neither
    // a name nor a clean pin.
    drawMarkers();
    if (labels) {
      labels.draw(view.z, left, top, w, h,
        [...markers.querySelectorAll('.site-marker, .site-marker-label'), legend]
          .map((el) => el.getBoundingClientRect()));
    }
    updateNote();
  }

  /**
   * drawMarkers paints the pins, which is the only part of the map a probe can
   * change.
   *
   * Kept apart from draw() because the two are redrawn for different reasons: the
   * tiles move when somebody pans or zooms, the pins also change colour when a
   * sensor goes down. Rebuilding the tiles for that would re-request every image
   * on the screen once a minute, to draw the same pictures.
   *
   * The viewport is measured here rather than handed down from draw(). Both
   * callers want the same rectangle, and the one time it was passed as arguments
   * the height was left out of the list — which cost every pin on the map, because
   * a module is strict and reading a name that was never declared throws instead of
   * yielding undefined. A function that cannot be called with the wrong number of
   * arguments cannot fail that way.
   */
  function drawMarkers() {
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    const left = view.cx - w / 2;
    const top = view.cy - h / 2;

    groups = groupPins();
    let markerHTML = '';
    groups.forEach((group, index) => {
      const px = group.x - left;
      const py = group.y - top;
      if (px < -60 || px > w + 60 || py < -60 || py > h + 60) return;
      const list = sensorsOf(group);
      const status = list.length ? worstStatus(list) : 'unknown';
      // A site whose sensors are all inside maintenance windows is marked as such,
      // so that a pin which is red for a reason somebody arranged does not send
      // anybody to look at the map. Every one of them, not any: one sensor excused
      // among nine that are fine is not what the pin is about.
      const allExpected = list.length > 0 && list.every((c) => c.excuse);
      const many = group.sites.length > 1;
      const kind = group.sites.every((s) => s.kind === 'external') ? 'k-external' : 'k-local';
      const name = groupName(group);
      const failing = list.filter(isFailing).length;
      const face = many
        ? `<b>${group.sites.length}</b>`
        : iconMarkup(siteIcon(group.sites[0]), { size: 15 });
      markerHTML += `<button type="button" class="site-marker ${kind} st-${esc(status)}${many ? ' is-group' : ''}` +
        `${allExpected ? ' in-excused in-maintenance' : ''}"` +
        ` data-pin="${index}" data-site="${esc(group.sites[0].name)}"` +
        ` style="left:${px.toFixed(1)}px;top:${py.toFixed(1)}px"` +
        ` aria-label="${esc(`${group.sites.map((s) => s.name).join(', ')}: ${summaryText(list)}`)}">` +
        `<span class="site-marker-face" aria-hidden="true">${face}</span>` +
        (failing ? `<span class="site-marker-badge" aria-hidden="true">${failing}</span>` : '') +
        (picking ? '' : `<span class="site-marker-label" aria-hidden="true">${esc(name)}` +
          `<small${failing ? ' class="is-down"' : ''}>${esc(summaryText(list))}</small></span>`) +
        '</button>';
    });
    markers.innerHTML = markerHTML;
  }

  /**
   * groupPins gathers the places that would be drawn on top of each other.
   *
   * Two servers in one data centre are one spot on any map, and drawn separately the
   * upper pin hides the lower one completely — including when the lower one is red.
   * The distance is measured in pixels at this zoom, so a pair comes apart as soon as
   * there is room for both, and it does not depend on where the view is, so panning
   * never regroups anything.
   */
  function groupPins() {
    const reach = compact ? CLUSTER_PX_COMPACT : CLUSTER_PX;
    const out = [];
    for (const site of sites) {
      const x = lonToX(site.lon, view.z);
      const y = latToY(site.lat, view.z);
      const near = out.find((g) => Math.hypot(g.x - x, g.y - y) < reach);
      if (near) {
        near.sites.push(site);
        const n = near.sites.length;
        near.x += (x - near.x) / n;
        near.y += (y - near.y) / n;
      } else {
        out.push({ x, y, sites: [site] });
      }
    }
    return out;
  }

  function sensorsOf(group) {
    return group.sites.flatMap((s) => sensorsBySite.get(s.name) || []);
  }

  /**
   * updateNote says out loud that the tiles are missing.
   *
   * The check is deliberately "did any tile fail while none succeeded" rather
   * than "did one tile fail": a refusal by the content policy or an unreachable
   * host makes every tile fail, and a single stray failure is not worth a
   * banner. It runs a moment after the last image settles, because the answer
   * is not known until the browser has stopped asking.
   */
  function updateNote() {
    clearTimeout(settleTimer);
    settleTimer = setTimeout(() => {
      const offline = tilesFailed > 0 && tilesOK === 0;
      note.hidden = !offline;
      if (offline) note.textContent = t('map.offline');
      else if (!sites.length && !picking) {
        note.hidden = false;
        note.textContent = t('map.empty');
      }
    }, 400);
  }

  // The one error listener for every tile there will ever be: images are
  // replaced wholesale on each redraw, so a listener per image would be a
  // listener per redraw. `error` does not bubble, hence the capture phase.
  tiles.addEventListener('error', (event) => {
    const img = event.target;
    if (!img || !img.classList || !img.classList.contains('map-tile')) return;
    img.hidden = true;
    tilesFailed += 1;
    updateNote();
  }, true);

  tiles.addEventListener('load', (event) => {
    const img = event.target;
    if (img && img.classList && img.classList.contains('map-tile')) tilesOK += 1;
  }, true);

  // --- zoom ----------------------------------------------------------------

  /**
   * zoomTo changes the zoom while keeping one point on the screen still.
   *
   * Without the anchor, zooming by wheel moves the thing the pointer was on out
   * from under it, and the reader has to chase it. The world coordinate under
   * the cursor is read at the old zoom and written back at the new one.
   */
  function zoomTo(next, px, py) {
    const z = clamp(Math.round(next), MIN_ZOOM, MAX_ZOOM);
    if (z === view.z) return;
    moveTo(z, px, py, px, py);
  }

  /** Go to zoom z with the point that is now at (px, py) ending up at (toX, toY). */
  function moveTo(z, px, py, toX, toY) {
    const at = pointAt(px, py);
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    view.z = z;
    view.cx = lonToX(at.lon, z) - toX + w / 2;
    view.cy = latToY(at.lat, z) - toY + h / 2;
    clampCentre();
    // The list hangs off a pin, and that pin has just gone somewhere else.
    closePopover();
    draw();
  }

  /** The coordinate under a point of the canvas. */
  function pointAt(px, py) {
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    return {
      lon: xToLon(view.cx - w / 2 + px, view.z),
      lat: yToLat(view.cy - h / 2 + py, view.z),
    };
  }

  const wheel = { sum: 0, last: 0, stepped: 0 };
  function onWheel(event) {
    event.preventDefault();
    if (!event.deltaY) return;
    const now = performance.now();
    // deltaMode 1 counts lines rather than pixels, which is what Firefox sends for a
    // mouse wheel.
    const delta = event.deltaMode === 1 ? event.deltaY * 33 : event.deltaY;
    const fresh = now - wheel.last > WHEEL_IDLE_MS || Math.sign(delta) !== Math.sign(wheel.sum || delta);
    wheel.last = now;
    wheel.sum = fresh ? delta : wheel.sum + delta;
    if (!fresh && (Math.abs(wheel.sum) < WHEEL_STEP || now - wheel.stepped < WHEEL_GAP_MS)) return;
    const step = delta < 0 ? 1 : -1;
    // Not zero: the sign is what the next event is compared with.
    wheel.sum = -step * 0.001;
    wheel.stepped = now;
    const box = canvas.getBoundingClientRect();
    zoomTo(view.z + step, event.clientX - box.left, event.clientY - box.top);
  }
  canvas.addEventListener('wheel', onWheel, { passive: false });

  controls.addEventListener('click', (event) => {
    const button = event.target.closest('[data-map]');
    if (!button) return;
    const w = host.clientWidth || 640;
    const h = host.clientHeight || 400;
    if (button.dataset.map === 'in') zoomTo(view.z + 1, w / 2, h / 2);
    else if (button.dataset.map === 'out') zoomTo(view.z - 1, w / 2, h / 2);
    else {
      fit();
      clampCentre();
      closePopover();
      draw();
    }
  });

  canvas.addEventListener('keydown', (event) => {
    const step = 60;
    const pan = { ArrowLeft: [step, 0], ArrowRight: [-step, 0], ArrowUp: [0, step], ArrowDown: [0, -step] }[event.key];
    if (pan) {
      view.cx += pan[0];
      view.cy += pan[1];
      clampCentre();
      closePopover();
      draw();
      event.preventDefault();
      return;
    }
    if (event.key === '+' || event.key === '=') zoomTo(view.z + 1, canvas.clientWidth / 2, canvas.clientHeight / 2);
    else if (event.key === '-' || event.key === '_') zoomTo(view.z - 1, canvas.clientWidth / 2, canvas.clientHeight / 2);
    else return;
    event.preventDefault();
  });

  // --- drag ----------------------------------------------------------------

  // Every finger that is down on the map, by pointer id. One drags, two pinch.
  const fingers = new Map();

  /** The middle of the two fingers and how far apart they are, in canvas pixels. */
  function span2() {
    const [a, b] = [...fingers.values()];
    const box = canvas.getBoundingClientRect();
    return {
      x: (a.x + b.x) / 2 - box.left,
      y: (a.y + b.y) / 2 - box.top,
      gap: Math.max(1, Math.hypot(a.x - b.x, a.y - b.y)),
    };
  }

  canvas.addEventListener('pointerdown', (event) => {
    // A press that starts on a marker is a press on a button, not a drag: if it
    // were treated as one, the redraw on pointerup would replace the marker
    // before the click could land on it.
    if (event.button !== 0 || event.target.closest('.site-marker')) return;
    fingers.set(event.pointerId, { x: event.clientX, y: event.clientY });
    canvas.setPointerCapture(event.pointerId);
    if (fingers.size === 1) {
      dragging = { x: event.clientX, y: event.clientY, dx: 0, dy: 0 };
      canvas.classList.add('is-dragging');
    } else if (fingers.size === 2) {
      // What the first finger has dragged so far is kept, and the pinch starts there.
      if (dragging) {
        view.cx -= dragging.dx;
        view.cy -= dragging.dy;
        dragging = null;
        shiftLayers('');
        clampCentre();
        draw();
      }
      closePopover();
      const from = span2();
      pinch = { from, to: from };
    }
  });

  canvas.addEventListener('pointermove', (event) => {
    if (!fingers.has(event.pointerId)) return;
    fingers.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (pinch && fingers.size === 2) {
      pinch.to = span2();
      const { from, to } = pinch;
      const scale = to.gap / from.gap;
      shiftLayers(`translate(${to.x - from.x * scale}px, ${to.y - from.y * scale}px) scale(${scale})`);
      return;
    }
    if (!dragging) return;
    dragging.dx = event.clientX - dragging.x;
    dragging.dy = event.clientY - dragging.y;
    // The whole layer moves as one compositor operation; nothing is recomputed
    // and no tile is fetched until the finger comes off. The coastlines move with
    // it, on the same transform: they are a layer of the map like any other, and a
    // view that jumped back to where it started dragging would be worse than no map
    // at all. Every layer the map has takes it — a border or a name left behind
    // would slide against the country it belongs to.
    shiftLayers(`translate(${dragging.dx}px, ${dragging.dy}px)`);
  });

  /**
   * endPinch settles two fingers onto a whole zoom step.
   *
   * The map only has whole zooms, so the scale is rounded to the nearest one — except
   * that a pinch somebody clearly made always counts for at least one step. One that
   * rounded to nothing would snap back and feel like a map that refused.
   */
  function endPinch() {
    const { from, to } = pinch;
    pinch = null;
    canvas.classList.remove('is-dragging');
    shiftLayers('');
    const steps = Math.log2(to.gap / from.gap);
    const whole = Math.abs(steps) > 0.25 ? Math.sign(steps) * Math.max(1, Math.round(Math.abs(steps))) : 0;
    moveTo(clamp(view.z + whole, MIN_ZOOM, MAX_ZOOM), from.x, from.y, to.x, to.y);
  }

  function endDrag(event) {
    if (!fingers.delete(event.pointerId)) return;
    try {
      canvas.releasePointerCapture(event.pointerId);
    } catch {
      /* the pointer was already released */
    }
    if (pinch) {
      endPinch();
      return;
    }
    if (!dragging) return;
    const { dx, dy } = dragging;
    dragging = null;
    canvas.classList.remove('is-dragging');
    shiftLayers('');
    if (picking && event.type === 'pointerup' && Math.hypot(dx, dy) < CLICK_SLOP) {
      const box = canvas.getBoundingClientRect();
      const at = pointAt(event.clientX - box.left, event.clientY - box.top);
      opts.onPick(clamp(at.lat, -85, 85), clamp(at.lon, -180, 180));
      return;
    }
    view.cx -= dx;
    view.cy -= dy;
    clampCentre();
    draw();
  }

  canvas.addEventListener('dblclick', (event) => {
    // Not in the editor: there each of the two clicks has already moved the pin.
    if (picking || event.target.closest('.site-marker')) return;
    const box = canvas.getBoundingClientRect();
    zoomTo(view.z + 1, event.clientX - box.left, event.clientY - box.top);
  });

  canvas.addEventListener('pointerup', endDrag);
  canvas.addEventListener('pointercancel', endDrag);

  // --- markers -------------------------------------------------------------

  let popover = null;

  function closePopover() {
    if (!popover) return;
    // Somebody who walked into the list with the keyboard goes back to the pin it hung
    // off, rather than to the top of the page.
    const inside = popover.node.contains(document.activeElement);
    const { key } = popover;
    popover.node.remove();
    popover = null;
    if (inside) pinFor(key)?.focus();
  }

  /** What identifies a pin across redraws: the places behind it. */
  function groupKey(group) {
    return group.sites.map((s) => s.name).join('\n');
  }

  function pinFor(key) {
    const index = groups.findIndex((g) => groupKey(g) === key);
    return markers.querySelector(`[data-pin="${index}"]`);
  }

  /** Whether zooming in would pull the places behind one pin apart. */
  function canSplit(group) {
    const xs = group.sites.map((s) => lonToX(s.lon, SPLIT_ZOOM));
    const ys = group.sites.map((s) => latToY(s.lat, SPLIT_ZOOM));
    return Math.hypot(Math.max(...xs) - Math.min(...xs), Math.max(...ys) - Math.min(...ys)) > CLUSTER_PX * 2;
  }

  /**
   * popoverMarkup lists what is behind one pin, worst first.
   *
   * A house is easily eighty sensors, and the one that is down is the reason the pin
   * was pressed; in the order they were made it could be the last of the eighty.
   */
  function popoverMarkup(group) {
    const many = group.sites.length > 1;
    const sections = group.sites.map((site) => {
      const list = [...(sensorsBySite.get(site.name) || [])].sort((a, b) =>
        (RANK[b.status] ?? RANK.unknown) - (RANK[a.status] ?? RANK.unknown) || a.name.localeCompare(b.name));
      return `
        <div class="map-pop-head">
          ${iconMarkup(siteIcon(site), { size: 16 })}
          <span class="map-pop-name">${esc(site.name)}</span>
          <span class="map-pop-sum${list.some(isFailing) ? ' is-down' : ''}">${esc(summaryText(list))}</span>
        </div>
        ${list.map((sensor) => `
          <button class="map-pop-item" type="button" data-sensor="${sensor.id}">
            <span class="legend-dot st-${esc(sensor.status)}" aria-hidden="true"></span>
            <span class="map-pop-name">${esc(sensor.name)}</span>
            <span class="map-pop-value">${esc(readingText(sensor))}</span>
          </button>`).join('')}`;
    }).join('');
    return `<div class="map-pop-list">${sections}</div>${many && !compact && canSplit(group)
      ? `<button class="map-pop-item map-pop-zoom" type="button" data-pop-zoom>${esc(t('map.zoomToGroup'))}</button>` : ''}`;
  }

  /**
   * openMarker lists what is at one pin.
   *
   * A marker stands for a site, and a site is usually several sensors, so
   * opening "the" sensor would be picking one at random. The list is the honest
   * answer, and each entry opens that sensor exactly as clicking its card does.
   */
  function openMarker(group, anchor, byKeyboard) {
    closePopover();
    const pop = document.createElement('div');
    pop.className = 'map-pop';
    pop.setAttribute('role', 'group');
    pop.setAttribute('aria-label', group.sites.map((s) => s.name).join(', '));
    pop.innerHTML = popoverMarkup(group);
    overlayHost().append(pop);

    // On whichever side of the pin has more room, and never taller than that room: the
    // list scrolls inside it.
    const at = anchor.getBoundingClientRect();
    const above = at.top - 16;
    const below = window.innerHeight - at.bottom - 16;
    const wants = Math.min(pop.offsetHeight, 420);
    const under = below >= wants || below >= above;
    pop.style.maxHeight = `${Math.max(140, Math.min(420, under ? below : above))}px`;
    const box = pop.getBoundingClientRect();
    pop.style.left = `${clamp(at.left + at.width / 2 - box.width / 2, 8, Math.max(8, window.innerWidth - box.width - 8))}px`;
    pop.style.top = `${under ? at.bottom + 8 : Math.max(8, at.top - 8 - box.height)}px`;

    pop.addEventListener('click', (event) => {
      if (event.target.closest('[data-pop-zoom]')) {
        event.stopPropagation();
        closePopover();
        fitTo(group.sites, SPLIT_ZOOM);
        clampCentre();
        draw();
        return;
      }
      const button = event.target.closest('[data-sensor]');
      if (!button) return;
      closePopover();
      opts.onOpenSensor(Number(button.dataset.sensor));
    });
    popover = { node: pop, key: groupKey(group) };
    if (byKeyboard) pop.querySelector('button')?.focus();
  }

  markers.addEventListener('click', (event) => {
    const button = event.target.closest('.site-marker');
    if (!button || picking) return;
    // Otherwise the click also reaches the canvas, and in a dashboard that is
    // where "dismiss whatever is open" lives.
    event.stopPropagation();
    const group = groups[Number(button.dataset.pin)];
    if (!group) return;
    if (popover && popover.key === groupKey(group)) closePopover();
    // A click that came from Enter or Space carries no press count.
    else openMarker(group, button, event.detail === 0);
  });

  function onDocumentClick(event) {
    if (popover && !event.target.closest('.map-pop')) closePopover();
  }
  function onKey(event) {
    if (event.key === 'Escape') closePopover();
  }
  // The list is fixed to the window and the pin is not, so a page that scrolls would
  // leave it hanging over something else. Its own scrolling is not that.
  function onScroll(event) {
    if (popover && !popover.node.contains(event.target)) closePopover();
  }
  document.addEventListener('click', onDocumentClick);
  document.addEventListener('keydown', onKey);
  document.addEventListener('scroll', onScroll, true);

  function onResize() {
    closePopover();
    clampCentre();
    draw();
  }
  window.addEventListener('resize', onResize);

  // --- go ------------------------------------------------------------------

  fit();
  clampCentre();
  draw();
  updateMissing();

  /**
   * refresh recolours the pins from a fresh sensor list.
   *
   * It touches neither the tiles nor the view. Both of those are where the reader
   * put them, and a probe every minute must not move the map under somebody who is
   * looking at it, nor make it ask its tile server for the same pictures again.
   * What a probe changes on this screen is the colour of a pin, and that is what is
   * redrawn.
   */
  function refresh(sensors) {
    takeSensors(sensors);
    // The pins are replaced, so a focused one would drop the keyboard to the page.
    const focused = document.activeElement?.closest?.('.site-marker');
    const focusKey = focused && markers.contains(focused) ? groupKey(groups[Number(focused.dataset.pin)]) : null;
    drawMarkers();
    if (focusKey !== null) pinFor(focusKey)?.focus();
    updateMissing();
    if (!popover) return;
    // The open list follows as well, and stays where the reader had scrolled it.
    const group = groups.find((g) => groupKey(g) === popover.key);
    if (!group) return;
    const { node } = popover;
    const at = node.querySelector('.map-pop-list').scrollTop;
    const on = node.contains(document.activeElement) ? document.activeElement.dataset.sensor : null;
    node.innerHTML = popoverMarkup(group);
    node.querySelector('.map-pop-list').scrollTop = at;
    if (on) node.querySelector(`[data-sensor="${on}"]`)?.focus({ preventScroll: true });
  }

  /**
   * place puts one pin on the map, or takes it away — the site editor's half of the
   * conversation that onPick is the other half of. `show` brings it into view, which
   * is right after a search and wrong after a click: there it is already under the
   * pointer.
   */
  function place(site, { show = false } = {}) {
    sites = placed(site || {}) ? [site] : [];
    if (show && sites.length) {
      view.z = Math.max(view.z, START_ZOOM);
      view.cx = lonToX(site.lon, view.z);
      view.cy = latToY(site.lat, view.z);
      clampCentre();
    }
    draw();
  }

  /** Stop the map: drop the listeners, the popover and anything it added outside. */
  function unmount() {
    clearTimeout(settleTimer);
    closePopover();
    canvas.removeEventListener('wheel', onWheel);
    window.removeEventListener('resize', onResize);
    document.removeEventListener('click', onDocumentClick);
    document.removeEventListener('keydown', onKey);
    document.removeEventListener('scroll', onScroll, true);
    for (const node of outside) node.remove();
    host.innerHTML = '';
  }

  return { unmount, refresh, place };
}

/** Down for no reason anybody knows of: maintenance and a dead parent do not count. */
function isFailing(sensor) {
  return sensor.status === 'down' && !sensor.excuse;
}

/** The symbol inside a pin: the site's own, or the one its kind stands for. */
function siteIcon(site) {
  return site.icon || (site.kind === 'external' ? 'builtin:cloud' : 'builtin:router');
}

/** The words under a pin that stands for several places: two names, then a number. */
function groupName(group) {
  const names = group.sites.map((s) => s.name);
  return names.length <= 2 ? names.join(', ') : `${names.slice(0, 2).join(', ')} +${names.length - 2}`;
}

/** One line for a set of sensors: what is wrong, or how many there are. */
function summaryText(list) {
  if (!list.length) return t('map.noSensors');
  const failing = list.filter(isFailing).length;
  if (failing) return t('map.sumDown', { count: list.length, down: failing });
  const warn = list.filter((s) => s.status === 'warn' && !s.excuse).length;
  if (warn) return t('map.sumWarn', { count: list.length, warn });
  return t(list.length === 1 ? 'map.sumOne' : 'map.sum', { count: list.length });
}

/** What a row in the list says on its right: the reason, or the last measurement. */
function readingText(sensor) {
  if (sensor.excuse === 'maintenance') return t('map.maintenance');
  if (sensor.status === 'up' || sensor.status === 'warn') {
    return sensorReading(sensor) || fmtLatency(sensor.latency_ms);
  }
  return t({ down: 'status.down', paused: 'status.paused' }[sensor.status] || 'status.unknown');
}

/** A site is drawable when it has both coordinates — half a pair is never stored. */
function placed(site) {
  return typeof site.lat === 'number' && typeof site.lon === 'number';
}

/**
 * attributionMarkup renders the credit line.
 *
 * There is nothing to credit unless somebody configured a tile server, so with no
 * address this returns nothing at all and the corner stays empty. When there is
 * one, the string they configured is written out as plain text: it is their
 * licence to satisfy, not ours to guess at — with one exception. A tile address
 * containing openstreetmap.org is linked to the copyright page, because that
 * attribution is not optional under OSM's terms and a credit that does not link to
 * it does not satisfy them.
 */
function attributionMarkup(attribution, tileURL) {
  if (!tileURL) return '';
  const text = attribution || '© OpenStreetMap contributors';
  if (isOpenStreetMapTileURL(tileURL)) {
    return `<a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener noreferrer">${esc(text)}</a>`;
  }
  return esc(text);
}

/**
 * isOpenStreetMapTileURL says whether a tile address is served by OSM itself.
 *
 * The test is on the parsed host, not on a substring: "openstreetmap.org" may
 * appear in a query string, in a path, or in somebody else's domain such as
 * "openstreetmap.org.example.com". Tile templates also carry {s}, {z}, {x} and
 * {y}, which are not valid host characters, so they are replaced before the
 * address is parsed.
 */
function isOpenStreetMapTileURL(tileURL) {
  try {
    const parsed = new URL(String(tileURL).replace(/\{[^}]*\}/g, 'x'));
    const host = parsed.hostname.toLowerCase();
    return host === 'openstreetmap.org' || host.endsWith('.openstreetmap.org');
  } catch {
    return false;
  }
}
