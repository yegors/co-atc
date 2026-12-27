// The map view: aircraft, tracks, runways and range rings.
import { $, el, icon, store, api } from './util.js';
import { state, on, emit, now, name, choose, phases } from './live.js';
import { SlippyMap } from './map.js';
import { Tiles } from './tiles.js';

const layers = Object.assign({ map: true, trails: true, labels: true, rings: true, lines: true, airports: false, navaids: false }, store('layers'));
const layerNames = { map: 'Base map', trails: 'Tracks', labels: 'Labels', rings: 'Range rings', lines: 'Approach paths', airports: 'Airports', navaids: 'Navaids' };

// Colour by height, the one thing a flat map cannot show.
const stops = [[0, 255, 138, 76], [4000, 250, 196, 72], [10000, 130, 214, 96], [18000, 64, 200, 190], [30000, 96, 158, 255], [42000, 190, 134, 255]];
export function heightColor(ft, alpha = 1) {
  if (ft === null || ft === undefined) return `rgba(168,182,184,${alpha})`;
  let i = 1;
  while (i < stops.length - 1 && ft > stops[i][0]) i++;
  const [a, b] = [stops[i - 1], stops[i]], f = Math.max(0, Math.min(1, (ft - a[0]) / (b[0] - a[0])));
  return `rgba(${[1, 2, 3].map(k => Math.round(a[k] + (b[k] - a[k]) * f)).join(',')},${alpha})`;
}

// Silhouettes, nose up, about 24 units tall.
const shapes = {
  jet: new Path2D('M0-12c1 0 1.6 1.6 1.6 3.4v4.8L11 3.2v2.3L1.6 2.7v5.1l3 2.4v1.7L0 10.8l-4.6 1.1v-1.7l3-2.4V2.7L-11 5.5V3.2l9.4-7V-8.6C-1.6-10.4-1-12 0-12Z'),
  heavy: new Path2D('M0-14c1.4 0 2.1 1.9 2.1 4v4.6L13.5 3.6v2.6L2.1 3v6l3.9 3v2L0 12.6-6 14v-2l3.9-3V3l-11.4 3.2V3.6L-2.1-5.4V-10c0-2.1.7-4 2.1-4Z'),
  prop: new Path2D('M0-9c.9 0 1.4 1 1.4 2.4v2.2H10v2.7L1.4-.5v5.6l2.9 1.7v1.6L0 7.6l-4.3.8V6.8l2.9-1.7V-.5L-10-1.7v-2.7h8.6v-2.2C-1.4-8-.9-9 0-9Z'),
  heli: new Path2D('M-9.4-8.2-8.2-9.4-1.3-2.5C-1-4.4-.6-5 0-5s1 .6 1.3 2.5l6.9-6.9 1.2 1.2L2.4-1.2c.2.8.2 1.6 0 2.4l7 7-1.2 1.2-6.6-6.6L1-.2V9h1.6v1.6h-5.2V9H-1V2.8l-7.2 6.6-1.2-1.2 7-7c-.2-.8-.2-1.6 0-2.4Z'),
};
const shape = a => a.category === 'A7' ? shapes.heli : a.category === 'A5' ? shapes.heavy
  : a.category === 'A1' || a.category?.[0] === 'B' ? shapes.prop : shapes.jet;

const tiles = new Tiles();
let map, full = null; // full is the complete track of the selected aircraft
export const follow = { on: false };

// place moves an aircraft on from its last report, and blends in corrections
// so that it never jumps.
function place(a, t) {
  const age = t - a.posAt;
  let { lat, lon } = a;
  if (a.gs > 30 && a.track !== undefined && age < 20) {
    const nm = a.gs * age / 3600, r = a.track * Math.PI / 180;
    lat += nm * Math.cos(r) / 60;
    lon += nm * Math.sin(r) / 60 / Math.cos(lat * Math.PI / 180);
  }
  if (a.basis !== a.posAt) {
    if (a.shown) a.error = [a.shown[0] - lat, a.shown[1] - lon, performance.now()];
    if (a.error && Math.hypot(a.error[0], a.error[1]) > .02) a.error = null;
    a.basis = a.posAt;
  }
  if (a.error) {
    const k = Math.exp(-(performance.now() - a.error[2]) / 350);
    if (k < .02) a.error = null; else { lat += a.error[0] * k; lon += a.error[1] * k; }
  }
  a.shown = [lat, lon];
  return a.shown;
}

function trail(g, m, path, width) {
  g.lineWidth = width;
  g.lineJoin = g.lineCap = 'round';
  let color = '', px, py;
  for (let i = 0; i < path.length; i++) {
    const [x, y] = m.project(path[i][1], path[i][2]);
    const gap = i && path[i][0] - path[i - 1][0] > 90; // out of reception: do not invent a line
    const c = heightColor(path[i][3] === null ? null : Math.round(path[i][3] / 500) * 500, .75);
    if (i && !gap) {
      if (c !== color) { if (color) g.stroke(); g.beginPath(); g.strokeStyle = color = c; g.moveTo(px, py); }
      g.lineTo(x, y);
    } else {
      if (color) g.stroke();
      color = '';
    }
    [px, py] = [x, y];
  }
  if (color) g.stroke();
}

function ground(g, m) {
  const home = state.area?.home;
  if (!home?.ident) return;
  const [cx, cy] = m.project(home.lat, home.lon), nm = m.scale(home.lat);
  g.textAlign = 'center';
  g.font = '11px system-ui';
  if (layers.rings) {
    g.strokeStyle = 'rgba(150,180,180,.16)';
    g.fillStyle = 'rgba(150,180,180,.55)';
    g.lineWidth = 1;
    for (const r of nm > 14 ? [2, 5, 10, 20] : nm > 4 ? [10, 20, 40, 60] : [25, 50, 100, 150, 200]) {
      g.beginPath(); g.arc(cx, cy, r * nm, 0, 7); g.stroke();
      g.fillText(`${r} nm`, cx, cy - r * nm - 4);
    }
  }
  if (layers.lines) {
    const used = new Map((state.status?.runways || []).map(r => [r.runway, r]));
    for (const r of home.runways || []) {
      const u = used.get(r.name);
      if (!u?.arrivals) continue;
      const c = (r.course + 180) * Math.PI / 180, far = 10;
      const [x, y] = m.project(r.lat, r.lon), k = far * nm;
      g.strokeStyle = 'rgba(94,214,140,.5)';
      g.setLineDash([8, 7]);
      g.beginPath(); g.moveTo(x, y); g.lineTo(x + Math.sin(c) * k, y - Math.cos(c) * k); g.stroke();
      g.setLineDash([]);
    }
  }
  const strips = new Set();
  for (const r of home.runways || []) {
    const [x, y] = m.project(r.lat, r.lon), [ex, ey] = m.project(r.end_lat, r.end_lon);
    const id = [r.lat + r.end_lat, r.lon + r.end_lon].map(v => v.toFixed(2)).join();
    if (!strips.has(id)) {
      strips.add(id);
      g.strokeStyle = '#d5dfdf';
      g.lineWidth = Math.max(1.5, r.width_ft / 6076 * nm);
      g.beginPath(); g.moveTo(x, y); g.lineTo(ex, ey); g.stroke();
    }
    if (nm > 22) {
      const len = Math.hypot(ex - x, ey - y) || 1;
      g.fillStyle = '#d5dfdf';
      g.font = '600 11px system-ui';
      g.fillText(r.name, x - (ex - x) / len * 15, y - (ey - y) / len * 15 + 4);
    }
  }
}

function places(g, m) {
  g.font = '10px system-ui';
  g.textAlign = 'left';
  const seen = (x, y) => x > -20 && y > -20 && x < m.w + 20 && y < m.h + 20;
  if (layers.airports) for (const p of state.area?.nearby || []) {
    if (p.kind === 'heliport' && m.zoom < 10 || p.kind === 'small_airport' && m.zoom < 8) continue;
    const [x, y] = m.project(p.lat, p.lon);
    if (!seen(x, y)) continue;
    g.strokeStyle = g.fillStyle = p.kind === 'heliport' ? '#8a7fb5' : '#8fa3b8';
    g.lineWidth = 1.2;
    g.beginPath(); g.arc(x, y, p.kind === 'small_airport' || p.kind === 'heliport' ? 2.5 : 4, 0, 7); g.stroke();
    if (m.zoom > 8.5 || p.kind.startsWith('l') || p.kind.startsWith('m')) g.fillText(p.ident, x + 7, y + 3);
  }
  if (layers.navaids) for (const n of state.area?.navaids || []) {
    const [x, y] = m.project(n.lat, n.lon);
    if (!seen(x, y)) continue;
    g.strokeStyle = g.fillStyle = '#7fa8c9';
    g.lineWidth = 1.2;
    g.beginPath();
    for (let i = 0; i < 7; i++) g.lineTo(x + 5 * Math.cos(i * Math.PI / 3), y + 5 * Math.sin(i * Math.PI / 3));
    g.stroke();
    if (m.zoom > 7.5) g.fillText(n.ident, x + 8, y + 3);
  }
}

const overlaps = (a, b) => a[0] < b[0] + b[2] && b[0] < a[0] + a[2] && a[1] < b[1] + b[3] && b[1] < a[1] + a[3];

function traffic(g, m) {
  const t = now(), list = [];
  for (const a of state.aircraft.values()) {
    if (a.lat === undefined) continue;
    const old = t - a.posAt;
    if (old > 90 && a.hex !== state.selected && a.phase !== 'landed') continue;
    const [x, y] = m.project(...place(a, t));
    if (x < -60 || y < -60 || x > m.w + 60 || y > m.h + 60) { a.px = null; continue; }
    a.px = [x, y];
    list.push([a, x, y, Math.max(.35, 1 - Math.max(0, old - 15) / 60)]);
  }
  if (layers.trails) for (const [a, x, y, alpha] of list) {
    if (a.hex === state.selected && full) continue;
    const path = state.trails.get(a.hex);
    if (!path?.length) continue;
    g.globalAlpha = alpha * .8;
    trail(g, m, [...path, [t, ...a.shown, a.alt ?? null]], 1.6);
  }
  g.globalAlpha = 1;
  const sel = state.aircraft.get(state.selected);
  if (sel?.shown && full) trail(g, m, [...full, [Math.max(sel.posAt, t - 60), ...sel.shown, sel.alt ?? null]], 2.6);

  const boxes = [];
  const size = Math.max(.62, Math.min(1.15, (m.zoom - 4) / 6));
  const order = a => a.hex === state.selected ? 0 : a.phase === 'approach' || a.phase === 'takeoff' || a.phase === 'climb' ? 1 : phases[a.phase]?.[1] === 'ovr' ? 3 : 2;
  list.sort((a, b) => order(b[0]) - order(a[0]));
  for (const [a, x, y, alpha] of list) {
    const chosen = a.hex === state.selected, emergency = ['7500', '7600', '7700'].includes(a.squawk);
    g.save();
    g.translate(x, y);
    if (chosen || emergency) {
      g.strokeStyle = emergency ? '#ff5d5d' : '#eafff3';
      g.lineWidth = 1.5;
      g.beginPath(); g.arc(0, 0, 19, 0, 7); g.stroke();
    }
    g.rotate((a.track ?? a.heading ?? 0) * Math.PI / 180);
    const k = size * (a.on_ground ? .7 : 1);
    g.scale(k, k);
    g.globalAlpha = alpha;
    g.lineWidth = 2.4 / k;
    g.strokeStyle = '#05090a';
    g.fillStyle = a.on_ground ? '#a8b6b8' : heightColor(a.alt);
    const p = shape(a);
    g.stroke(p); g.fill(p);
    g.restore();
    boxes.push([x - 9, y - 9, 18, 18]);
  }
  if (!layers.labels) return;
  list.reverse(); // the most important ones choose their place first
  g.textAlign = 'left';
  for (const [a, x, y, alpha] of list) {
    const chosen = a.hex === state.selected;
    const arrow = a.vrate > 250 ? '↑' : a.vrate < -250 ? '↓' : '';
    const line = [a.alt === undefined ? '' : String(Math.round(a.alt / 100)).padStart(3, '0') + arrow, a.gs === undefined ? '' : `${Math.round(a.gs)}`].filter(Boolean).join('  ');
    g.font = '600 11.5px system-ui';
    const head = name(a), w = Math.max(g.measureText(head).width, line.length * 6.2) + 4;
    const spots = [[13, -13], [13, 3], [-13 - w, -13], [-13 - w, 3], [-w / 2, 14], [-w / 2, -40]];
    let at = spots.map(([dx, dy]) => [x + dx, y + dy, w, 26]).find(b => !boxes.some(o => overlaps(b, o)));
    if (!at) { if (!chosen) continue; at = [x + 13, y - 13, w, 26]; }
    boxes.push(at);
    g.globalAlpha = Math.max(alpha, .5);
    g.lineWidth = 3;
    g.strokeStyle = 'rgba(5,9,10,.85)';
    g.fillStyle = chosen ? '#fff' : '#dce7e6';
    g.strokeText(head, at[0] + 2, at[1] + 11); g.fillText(head, at[0] + 2, at[1] + 11);
    g.font = '11px system-ui';
    g.fillStyle = a.on_ground ? '#a8b6b8' : heightColor(a.alt);
    g.strokeText(line, at[0] + 2, at[1] + 24); g.fillText(line, at[0] + 2, at[1] + 24);
  }
  g.globalAlpha = 1;
}

function draw(g, m) {
  ground(g, m);
  places(g, m);
  traffic(g, m);
}

export function center(a, zoom) { if (a?.lat !== undefined) map.glide(a.lat, a.lon, zoom ?? Math.max(map.zoom, 9.5)); }

function home() {
  const h = state.area?.home;
  follow.on = false;
  if (h?.ident) map.glide(h.lat, h.lon, 9.6);
}

async function loadFull(hex) {
  full = null;
  if (!hex) return;
  try {
    const a = await (await fetch(`/api/aircraft/${hex}`)).json();
    if (state.selected === hex && a.path) { full = a.path; emit('path', full); }
  } catch { /* the short trail remains */ }
}

export function start() {
  const saved = store('view');
  map = new SlippyMap($('map'), {
    lat: saved?.lat ?? 43.68, lon: saved?.lon ?? -79.63, zoom: saved?.zoom ?? 9.2, draw,
    tiles: layers.map ? tiles : null,
    move: byHand => {
      if (byHand) follow.on = false;
      clearTimeout(map.saving);
      map.saving = setTimeout(() => { const [lat, lon] = map.center; store('view', { lat, lon, zoom: map.zoom }); }, 500);
    },
    click: (x, y) => {
      let best = null, dist = 24;
      for (const a of state.aircraft.values()) if (a.px) {
        const d = Math.hypot(a.px[0] - x, a.px[1] - y);
        if (d < dist) { best = a; dist = d; }
      }
      choose(best?.hex ?? null);
    },
  });
  map.hover = (x, y) => { $('map').style.cursor = [...state.aircraft.values()].some(a => a.px && Math.hypot(a.px[0] - x, a.px[1] - y) < 18) ? 'pointer' : ''; };
  let first = !saved;
  on('area', () => { if (first && state.area?.home.ident) { first = false; home(); } });
  on('selected', loadFull);
  on('aircraft', d => {
    if (!full || !state.selected) return;
    for (const a of d.changed || []) if (a.hex === state.selected && a.lat !== undefined && (!full.length || a.posAt - full[full.length - 1][0] >= 2)) {
      full.push([a.posAt, a.lat, a.lon, a.alt ?? null, a.gs ?? null]);
      emit('path', full);
    }
  });

  $('map-tools').append(
    el('button', { class: 'tool', title: 'Zoom in', 'aria-label': 'Zoom in', onclick: () => map.zoomAt(map.w / 2, map.h / 2, .7) }, icon('plus')),
    el('button', { class: 'tool', title: 'Zoom out', 'aria-label': 'Zoom out', onclick: () => map.zoomAt(map.w / 2, map.h / 2, -.7) }, icon('minus')),
    el('button', { class: 'tool', title: 'Back to the airport', 'aria-label': 'Back to the airport', onclick: home }, icon('target')),
    el('button', { class: 'tool', title: 'Layers', 'aria-label': 'Layers', popoverTargetElement: $('layers') }, icon('layers')));
  for (const [k, label] of Object.entries(layerNames)) {
    $('layers').append(el('label', { class: 'check' }, el('input', {
      type: 'checkbox', checked: layers[k], onchange: e => {
        layers[k] = e.target.checked;
        store('layers', layers);
        if (k === 'map') map.tiles = layers.map ? tiles : null;
      },
    }), label));
  }

  let last = 0;
  const frame = t => {
    requestAnimationFrame(frame);
    if (document.body.dataset.view !== 'airspace' || t - last < 30) return; // 30 frames a second is smooth enough
    last = t;
    const a = state.aircraft.get(state.selected);
    if (follow.on && a?.shown && !map.goal) { const m = map; [m.x, m.y] = [m.x + (a.shown[1] / 360 + .5 - m.x) * .1, m.y + (0.5 - Math.asinh(Math.tan(a.shown[0] * Math.PI / 180)) / (2 * Math.PI) - m.y) * .1]; }
    map.render();
  };
  requestAnimationFrame(frame);
}

