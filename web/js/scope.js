// The radar scope: map, airport, aircraft with their data blocks, and the
// tools that work directly on it.
import { talking, sure } from './chat.js';
import { $, store, deg, mmss, pad, frames } from './util.js';
import { state, on, emit, now, name, choose, phase, passes, emergency, trail } from './live.js';
import { SlippyMap } from './map.js';
import { Tiles, Pictures, sources, themes, onNews } from './tiles.js';
import { bearing, distance, project, predict, derive, wrap } from './geo.js';

export const cfg = Object.assign({
  base: 'dark', night: true, dim: 0,
  radar: false, radarOp: .6, canada: false, canadaOp: .7, clouds: false, cloudsOp: .35, airspace: false, airspaceOp: .6,
  rings: true, rose: true, lines: 'used', airports: true, heliports: false, strips: true, navaids: true, stations: false, names: true, surface: true,
  labels: 2, vector: 1, trails: true, symbol: 'plane', color: 'altitude', conflicts: true,
}, store('scope'));
export function setCfg(change) { Object.assign(cfg, change); store('scope', cfg); emit('cfg'); }

const MONO = '"B612 Mono", ui-monospace, monospace', SANS = 'B612, system-ui, sans-serif';
export let map;
export const follow = { on: false };
const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
export const detail = { path: null, phases: [], mark: null, ring: 0 }; // about the selected aircraft
export let conflicts = [];
export const setConflicts = c => { conflicts = c; };
let stations = [], tool = null, measures = [], blocks = [], spots = [], speed = 0; // of the fastest thing on the screen, pixels a second

/* ---- colours ---- */

const stops = [[0, 255, 138, 76], [4000, 250, 196, 72], [10000, 130, 214, 96], [18000, 64, 200, 190], [30000, 96, 158, 255], [42000, 190, 134, 255]];
export function heightColor(ft, alpha = 1) {
  if (ft === null || ft === undefined) return `rgba(168,182,184,${alpha})`;
  let i = 1;
  while (i < stops.length - 1 && ft > stops[i][0]) i++;
  const [a, b] = [stops[i - 1], stops[i]], f = Math.max(0, Math.min(1, (ft - a[0]) / (b[0] - a[0])));
  return `rgba(${[1, 2, 3].map(k => Math.round(a[k] + (b[k] - a[k]) * f)).join(',')},${alpha})`;
}
const tint = a => a.on_ground ? '#a5b1b2' : cfg.color === 'phase' ? phase(a)[2] : heightColor(a.alt);
const isLight = () => cfg.base === 'light' || !!sources[cfg.base]?.chart && !cfg.night;
let ink; // colours of the overlay for the present background
function chooseInk() {
  ink = isLight()
    ? { ring: 'rgba(20,45,50,.38)', text: 'rgba(15,35,40,.85)', line: 'rgba(8,110,60,.85)', idle: 'rgba(20,45,50,.35)', runway: '#0d1719', port: '#39506a', heli: '#6a5a9a', nav: '#1c5f8f', halo: 'rgba(255,255,255,.8)' }
    : { ring: 'rgba(130,175,170,.17)', text: 'rgba(150,185,180,.62)', line: 'rgba(79,224,138,.6)', idle: 'rgba(130,175,170,.24)', runway: '#e9f1ef', port: '#7c93ab', heli: '#8d80bd', nav: '#5fa5cf', halo: 'rgba(4,8,9,.85)' };
}

/* ---- symbols ---- */

// outline mirrors a half silhouette, nose up.
const outline = pts => new Path2D(`M${[...pts, ...pts.slice().reverse().map(([x, y]) => [-x, y])].map(p => p.join(' ')).join('L')}Z`);
const shapes = {
  jet: outline([[0, -12.5], [.8, -11.8], [1.35, -9.6], [1.35, -4.3], [3.4, -2.6], [3.4, -4.3], [4.9, -4.3], [4.9, -1.4], [11.6, 3.7], [11.6, 5.1], [4.6, 2.500], [1.35, 2.300], [1.05, 7.700], [4.500, 10.300], [4.500, 11.500], [0, 10.700]]),
  heavy: outline([[0, -15], [1.1, -14], [1.8, -11.300], [1.800, -5], [4.200, -3.200], [4.200, -5.400], [6.300, -5.400], [6.300, -1.700], [14.500, 4.900], [14.500, 6.300], [5.800, 3.300], [1.800, 3], [1.400, 9.400], [5.700, 12.400], [5.700, 13.800], [0, 12.800]]),
  quad: outline([[0, -15.500], [1.300, -14.300], [2, -11.500], [2, -5.200], [4.100, -3.600], [4.100, -5.600], [5.900, -5.600], [5.900, -2.300], [8.800, -.100], [8.800, -2.100], [10.500, -2.100], [10.500, 1.200], [15, 4.700], [15, 6.200], [6, 3.400], [2, 3], [1.500, 9.400], [6, 12.600], [6, 14], [0, 13]]),
  regional: outline([[0, -12], [.700, -11.200], [1.100, -9.300], [1.100, -2.600], [9.400, 2.500], [9.400, 3.800], [1.100, 2], [1.100, 3.700], [2.700, 3.700], [2.700, 7], [1.100, 7], [.900, 8.700], [3.900, 10.300], [3.900, 11.500], [0, 10.900]]),
  prop: outline([[0, -11], [.900, -10], [1.200, -8], [1.200, -3.700], [3.400, -3.600], [3.400, -6.200], [4.900, -6.200], [4.900, -3.500], [12, -3], [12, -1.500], [1.200, -.600], [.900, 7], [4.300, 8], [4.300, 9.600], [0, 9.200]]),
  light: outline([[0, -8], [1, -7.300], [1.200, -4], [9.500, -3.800], [9.500, -1.600], [1.200, -1], [.700, 5], [3.300, 5.600], [3.300, 7.200], [0, 7]]),
  heli: new Path2D('M-9.4-8.2-8.2-9.4-1.3-2.5C-1-4.4-.6-5 0-5s1 .6 1.300 2.500l6.900-6.900 1.200 1.200L2.400-1.200c.200.800.200 1.600 0 2.400l7 7-1.200 1.200-6.600-6.600L1-.200V9h1.600v1.600h-5.200V9H-1V2.800l-7.200 6.600-1.200-1.200 7-7c-.200-.800-.200-1.600 0-2.400Z'),
  car: new Path2D('M-3-4h6v8h-6Z'),
};
function shape(a) {
  const t = a.type || '', c = a.category || '';
  if (c.startsWith('C')) return shapes.car;
  if (c === 'A7' || /^(H60|EC\d|B06|B407|R44|R22|A139|AS\d\d|S76|B429|B412)/.test(t)) return shapes.heli;
  if (/^(B74|A38|A34|C17|C5)/.test(t)) return shapes.quad;
  if (c === 'A5' || /^(B76|B77|B78|A33|A35|MD11)/.test(t)) return shapes.heavy;
  if (/^(DH8|AT[4-7]|SF34|B190|C130|SW4|JS|D328|BE[12349]|PC12|C208)/.test(t)) return shapes.prop;
  if (/^(CRJ|E13|E14|E45|CL|GL|LJ|C[2567]\d|F2|F9|FA|H25|E5|MD8|B71|F100)/.test(t)) return shapes.regional;
  if (c === 'A1' || c === 'B1' || c === 'B4') return shapes.light;
  return shapes.jet;
}

/* ---- positions ---- */

// place moves an aircraft on from its last report, so that motion is smooth,
// and fades out the small jump when the next report arrives.
function place(a, t) {
  const age = Math.max(0, t - a.posAt);
  let { lat, lon } = a;
  if (a.gs > 30 && a.track !== undefined && age < 20 && !state.replay) [lat, lon] = project(lat, lon, a.track + (Math.abs(a.turning || 0) > .3 ? a.turning * age / 2 : 0), a.gs * age / 3600);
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

/* ---- background ---- */

const vector = new Tiles('dark');
const pictures = Object.fromEntries(Object.entries(sources).map(([k, s]) => [k, new Pictures(s)]));
const overlays = [['clouds', 'clouds'], ['radar', 'nexrad'], ['canada', 'canada'], ['airspace', 'airspace']];
let words = { places: [], surface: [] };

function base(g, m) {
  const pic = pictures[cfg.base];
  vector.setTheme(themes[cfg.base] ? cfg.base : isLight() ? 'light' : 'dark');
  if (cfg.base !== 'satellite') vector.draw(g, ...m.frame);
  if (pic) pic.draw(g, ...m.frame, 1, !!pic.src.chart && cfg.night);
  if (cfg.dim) { g.fillStyle = `rgba(2,5,6,${cfg.dim})`; g.fillRect(0, 0, m.w, m.h); }
  for (const [k, src] of overlays) if (cfg[k]) pictures[src].draw(g, ...m.frame, cfg[k + 'Op']);
  words = vector.words(...m.frame);
}
export function credits() {
  const c = [];
  if (cfg.base !== 'satellite') c.push('Map: OpenFreeMap © OpenMapTiles, OpenStreetMap');
  if (sources[cfg.base]?.credit) c.push(sources[cfg.base].credit);
  for (const [k, src] of overlays) if (cfg[k]) c.push(sources[src].credit);
  return c.join(' · ');
}

const overlaps = (a, b) => a[0] < b[0] + b[2] && b[0] < a[0] + a[2] && a[1] < b[1] + b[3] && b[1] < a[1] + a[3];
const outside = (x, y, m, pad = 30) => x < -pad || y < -pad || x > m.w + pad || y > m.h + pad;

function writing(g, m) {
  const [left, top, size] = m.frame, th = themes[vector.theme];
  g.textAlign = 'center';
  if (cfg.names && !sources[cfg.base]?.chart) {
    const boxes = [];
    for (const p of words.places) {
      if (boxes.length > 34) break;
      const x = p.x * size - left, y = p.y * size - top, half = p.name.length * (p.big ? 5 : 3.6) + 8;
      if (outside(x, y, m, 0) || boxes.some(b => Math.abs(b[0] - x) < b[2] + half && Math.abs(b[1] - y) < 26)) continue;
      boxes.push([x, y, half]);
      g.font = p.big ? `700 12px ${SANS}` : `10.5px ${SANS}`;
      g.letterSpacing = p.big ? '1.5px' : '0px';
      g.fillStyle = cfg.base === 'satellite' ? 'rgba(230,238,236,.75)' : p.big ? th.city : th.town;
      g.fillText(p.big ? p.name.toUpperCase() : p.name, x, y);
    }
    g.letterSpacing = '0px';
  }
  if (cfg.surface && m.zoom > 14) {
    const boxes = [];
    for (const p of words.surface) {
      if (p.gate && m.zoom < 16) continue;
      const x = p.x * size - left, y = p.y * size - top, w = p.ref.length * 6.5 + 6;
      if (outside(x, y, m, 0) || boxes.some(b => overlaps(b, [x - w / 2, y - 7, w, 14]))) continue;
      boxes.push([x - w / 2, y - 7, w, 14]);
      g.font = `${p.gate ? '9px' : '700 10px'} ${MONO}`;
      if (!p.gate) { g.fillStyle = 'rgba(8,10,8,.85)'; g.fillRect(x - w / 2, y - 7, w, 14); }
      g.fillStyle = p.gate ? (isLight() ? '#52605f' : '#7c9091') : '#ffd042';
      g.fillText(p.ref, x, y + 3.5);
    }
  }
}

/* ---- airport ---- */

function halo(g, s, x, y, color) {
  g.lineWidth = 3;
  g.strokeStyle = ink.halo;
  g.strokeText(s, x, y);
  g.fillStyle = color;
  g.fillText(s, x, y);
}

function airport(g, m) {
  const h = state.area?.home;
  if (!h?.ident) return;
  const [cx, cy] = m.project(h.lat, h.lon), nm = m.scale(h.lat), dec = state.area.declination || 0;
  g.textAlign = 'center';
  if (cfg.rings || cfg.rose) {
    const rings = nm > 60 ? [1, 2, 3, 5] : nm > 14 ? [2, 5, 10, 20] : nm > 4 ? [10, 20, 40, 60] : nm > 1.4 ? [25, 50, 100, 150] : [50, 100, 200, 300];
    g.strokeStyle = ink.ring;
    g.lineWidth = 1;
    g.font = `10px ${MONO}`;
    if (cfg.rings) for (const r of rings) {
      g.beginPath(); g.arc(cx, cy, r * nm, 0, 7); g.stroke();
      const s = r * nm * Math.SQRT1_2; // away from the bearing figures
      g.fillStyle = ink.text;
      if (!outside(cx + s, cy + s, m, 0)) g.fillText(`${r}`, cx + s + 9, cy + s + 9);
    }
    if (cfg.rose) { // magnetic, like headings on the radio
      const r = rings[nm > 60 ? 2 : 1] * nm;
      g.beginPath();
      for (let d = 0; d < 360; d += 5) {
        const a = (d + dec) * Math.PI / 180, k = d % 30 ? d % 10 ? 4 : 7 : 11, s = Math.sin(a), c = -Math.cos(a);
        g.moveTo(cx + s * r, cy + c * r); g.lineTo(cx + s * (r - k), cy + c * (r - k));
      }
      g.strokeStyle = ink.text;
      g.stroke();
      g.fillStyle = ink.text;
      for (let d = 30; d <= 360; d += 30) { const a = (d + dec) * Math.PI / 180; g.fillText(pad(d, 3), cx + Math.sin(a) * (r - 21), cy - Math.cos(a) * (r - 21) + 4); }
    }
  }
  const used = new Map((state.status?.runways || []).map(r => [r.runway, r]));
  if (cfg.lines !== 'off') for (const r of h.runways || []) {
    const arrivals = used.get(r.name)?.arrivals >= .1;
    if (!arrivals && cfg.lines !== 'all') continue;
    const c = (r.course + 180) * Math.PI / 180, sx = Math.sin(c) * nm, sy = -Math.cos(c) * nm, [x, y] = m.project(r.lat, r.lon);
    g.strokeStyle = arrivals ? ink.line : ink.idle;
    g.lineWidth = arrivals ? 1.3 : 1;
    g.setLineDash(arrivals ? [] : [7, 6]);
    g.beginPath(); g.moveTo(x, y); g.lineTo(x + sx * 12, y + sy * 12); g.stroke();
    g.setLineDash([]);
    if (nm < 7) continue;
    g.beginPath(); // a tick for each mile to the threshold
    for (let d = 1; d <= 12; d++) {
      const k = (d % 5 ? 3.5 : 7) / nm;
      g.moveTo(x + sx * d - sy * k, y + sy * d + sx * k); g.lineTo(x + sx * d + sy * k, y + sy * d - sx * k);
    }
    g.stroke();
  }
  const strip = (r, color, thin) => {
    const [x, y] = m.project(r.lat, r.lon), [ex, ey] = m.project(r.end_lat, r.end_lon);
    g.strokeStyle = color;
    g.lineWidth = Math.max(thin, r.width_ft / 6076 * nm);
    g.beginPath(); g.moveTo(x, y); g.lineTo(ex, ey); g.stroke();
    return [x, y, ex, ey, Math.hypot(ex - x, ey - y) || 1];
  };
  g.lineCap = 'butt';
  if (cfg.strips && m.zoom > 8.5) for (const p of state.area.nearby || []) for (const r of p.runways || []) {
    const [x, y] = m.project(r.lat, r.lon);
    if (!outside(x, y, m, 200)) strip(r, isLight() ? '#54636a' : '#8fa0a8', 1.2);
  }
  const near = nm > 110, picture = cfg.base === 'satellite';
  for (const r of h.runways || []) {
    const [x, y, ex, ey, len] = near && picture ? strip(r, 'transparent', 1) : strip(r, near ? (isLight() ? '#4a5356' : '#39464b') : ink.runway, 1.8);
    if (nm < 16) continue;
    const ux = (ex - x) / len, uy = (ey - y) / len, u = used.get(r.name), wide = r.width_ft / 6076 * nm;
    if (near && !picture) { // edges, centreline and threshold bars, each half drawn from its own end
      g.strokeStyle = 'rgba(233,241,239,.8)'; g.lineWidth = 1;
      const px = -uy * wide / 2, py = ux * wide / 2;
      g.beginPath(); for (const k of [1, -1]) { g.moveTo(x + px * k, y + py * k); g.lineTo(ex + px * k, ey + py * k); } g.stroke();
      g.lineWidth = Math.max(1, wide * .05); g.setLineDash([wide * .9, wide * .6]);
      g.beginPath(); g.moveTo(x + ux * wide * 2, y + uy * wide * 2); g.lineTo((x + ex) / 2, (y + ey) / 2); g.stroke(); g.setLineDash([]);
      g.lineWidth = Math.max(1, wide * .08); g.beginPath();
      for (const k of [-.75, -.5, -.25, .25, .5, .75]) { g.moveTo(x + ux * wide * .3 + px * k, y + uy * wide * .3 + py * k); g.lineTo(x + ux * wide * 1.2 + px * k, y + uy * wide * 1.2 + py * k); }
      g.stroke();
    }
    g.font = `700 11px ${MONO}`;
    halo(g, r.name, x - ux * 17, y - uy * 17 + 4, u?.arrivals >= .1 ? '#ffd042' : u?.departures >= .1 ? '#4fe08a' : ink.runway);
  }
}

/* ---- places on the chart ---- */

function hexagon(g, x, y, r) { g.beginPath(); for (let i = 0; i < 6; i++) g.lineTo(x + r * Math.cos(i * Math.PI / 3), y + r * Math.sin(i * Math.PI / 3)); g.closePath(); }
// Navaid symbols as on aeronautical charts.
function navaid(g, n, x, y) {
  const dot = (a, b, r) => { g.beginPath(); g.arc(a, b, r, 0, 7); g.fill(); };
  if (n.type.startsWith('NDB')) {
    dot(x, y, 1.6);
    for (const [r, c] of [[4, 8], [6.8, 13]]) for (let i = 0; i < c; i++) dot(x + r * Math.cos(i / c * 6.283), y + r * Math.sin(i / c * 6.283), .65);
    if (n.type.includes('DME')) g.strokeRect(x - 8.5, y - 8.5, 17, 17);
    return;
  }
  if (n.type === 'DME') { g.strokeRect(x - 5, y - 5, 10, 10); dot(x, y, 1.2); return; }
  hexagon(g, x, y, 6);
  g.stroke();
  dot(x, y, 1.3);
  if (n.type === 'VOR-DME') g.strokeRect(x - 7.5, y - 6.5, 15, 13);
  if (n.type === 'VORTAC' || n.type === 'TACAN') for (const a of [30, 150, 270]) { const c = Math.cos(a * Math.PI / 180), s = Math.sin(a * Math.PI / 180); g.save(); g.translate(x + c * 7, y + s * 7); g.rotate(a * Math.PI / 180); g.fillRect(-1.5, -3, 3, 6); g.restore(); }
}

const catColor = { VFR: '#4fe08a', MVFR: '#62abff', IFR: '#ff5c5c', LIFR: '#f07bff' };
function barb(g, s, x, y) {
  g.strokeStyle = g.fillStyle = catColor[s.category] || '#9fb0b0';
  g.beginPath(); g.arc(x, y, 4, 0, 7); g.fill();
  if (!s.wind_kt || s.wind_dir === undefined) return;
  g.save();
  g.translate(x, y);
  g.rotate(s.wind_dir * Math.PI / 180);
  g.lineWidth = 1.4;
  g.beginPath(); g.moveTo(0, -4); g.lineTo(0, -26);
  let v = Math.round(s.wind_kt / 5) * 5, at = -26;
  for (; v >= 50; v -= 50) { g.moveTo(0, at); g.lineTo(9, at + 2); g.lineTo(0, at + 5); at += 6; }
  for (; v >= 10; v -= 10) { g.moveTo(0, at); g.lineTo(9, at - 3); at += 4; }
  if (v >= 5) { if (at === -26) at += 4; g.moveTo(0, at); g.lineTo(5, at - 1.700); }
  g.stroke();
  g.restore();
}

function places(g, m) {
  spots = [];
  g.textAlign = 'left';
  g.font = `10px ${MONO}`;
  const boxes = [], printed = !!sources[cfg.base]?.chart; // charts show these already; they only stay clickable
  const label = (s, x, y, color) => {
    const b = [x + 9, y - 6, s.length * 6.2, 12];
    if (boxes.some(o => overlaps(o, b))) return;
    boxes.push(b);
    halo(g, s, x + 9, y + 3.5, color);
  };
  if (cfg.airports || cfg.heliports) for (const p of state.area?.nearby || []) {
    const heli = p.kind === 'heliport', small = p.kind === 'small_airport' || p.kind === 'seaplane_base';
    if (heli ? !cfg.heliports || m.zoom < 9.500 : !cfg.airports || small && m.zoom < 10) continue;
    const [x, y] = m.project(p.lat, p.lon);
    if (outside(x, y, m)) continue;
    spots.push([x, y, 'airport', p]);
    if (printed) continue;
    g.strokeStyle = g.fillStyle = heli ? ink.heli : ink.port;
    g.lineWidth = 1.2;
    if (heli) { g.font = `700 8px ${MONO}`; g.beginPath(); g.arc(x, y, 5.500, 0, 7); g.stroke(); g.fillText('H', x - 2.500, y + 3); g.font = `10px ${MONO}`; }
    else {
      const r = small ? 3 : 5;
      g.beginPath(); g.arc(x, y, r, 0, 7); g.stroke();
      if (!small) { g.beginPath(); for (const [dx, dy] of [[0, -1], [1, 0], [0, 1], [-1, 0]]) { g.moveTo(x + dx * r, y + dy * r); g.lineTo(x + dx * (r + 3), y + dy * (r + 3)); } g.stroke(); }
    }
    if (heli ? m.zoom > 11.500 : small ? m.zoom > 10.2 : true) label(p.ident, x, y, g.strokeStyle === ink.halo ? ink.port : heli ? ink.heli : ink.port);
  }
  if (cfg.navaids) for (const n of state.area?.navaids || []) {
    if (m.zoom < 6.500) break;
    const [x, y] = m.project(n.lat, n.lon), h = state.area.home;
    if (outside(x, y, m)) continue;
    // The airport's own beacons would cover its runways from afar.
    if (m.zoom < 11 && (n.type === 'DME' || h.ident && Math.hypot(n.lat - h.lat, (n.lon - h.lon) * .72) < .07)) continue;
    spots.push([x, y, 'navaid', n]);
    if (printed) continue;
    g.strokeStyle = g.fillStyle = ink.nav;
    g.lineWidth = 1.2;
    navaid(g, n, x, y);
    const out = n.outages?.some(o => o.active);
    if (out) { g.strokeStyle = '#ffb02e'; g.lineWidth = 2; g.beginPath(); g.moveTo(x - 9, y - 9); g.lineTo(x + 9, y + 9); g.moveTo(x + 9, y - 9); g.lineTo(x - 9, y + 9); g.stroke(); }
    if (m.zoom > 8) label((m.zoom > 10.500 ? `${n.ident} ${freqText(n)}` : n.ident) + (out ? ' U/S' : ''), x, y, out ? '#ffb02e' : ink.nav);
  }
  if (cfg.stations) for (const s of stations) {
    const [x, y] = m.project(s.lat, s.lon);
    if (outside(x, y, m)) continue;
    spots.push([x, y, 'station', s]);
    barb(g, s, x, y);
    if (!cfg.airports && m.zoom > 7) { g.font = `10px ${MONO}`; label(s.ident, x, y, catColor[s.category] || ink.text); }
  }
}
export const freqText = n => n.khz >= 100000 ? (n.khz / 1000).toFixed(2) : `${Math.round(n.khz)}`;

/* ---- traffic ---- */

function drawPath(g, m, path, width, alpha) {
  g.lineJoin = g.lineCap = 'round';
  g.lineWidth = width;
  let color = '', px, py, c, step;
  for (let i = 0; i < path.length; i++) {
    const [x, y] = m.along(path[i]);
    const gap = i && path[i][0] - path[i - 1][0] > 90; // out of reception: do not invent a line
    const s = path[i][3] === null ? null : Math.round(path[i][3] / 500) * 500;
    if (s !== step) { step = s; c = heightColor(s, alpha); }
    if (i && !gap) {
      if (c !== color) { if (color) g.stroke(); g.beginPath(); g.strokeStyle = color = c; g.moveTo(px, py); }
      g.lineTo(x, y);
    } else { if (color) g.stroke(); color = ''; }
    [px, py] = [x, y];
  }
  if (color) g.stroke();
}
// afterglow shows earlier positions as fading dots, as radar screens do.
function afterglow(g, m, path, t, color) {
  g.fillStyle = color;
  let next = t - 8, n = 0;
  for (let i = path.length - 1; i >= 0 && n < 9; i--) {
    if (path[i][0] > next) continue;
    const [x, y] = m.along(path[i]);
    g.globalAlpha = .75 - n * .075;
    g.beginPath(); g.arc(x, y, 1.900, 0, 7); g.fill();
    next -= 10; n++;
  }
  g.globalAlpha = 1;
}

function selectedTrack(g, m, a, t) {
  g.font = `10px ${MONO}`;
  g.textAlign = 'left';
  const mark = (lat, lon, words, color, r = 2.500) => {
    const [x, y] = m.project(lat, lon);
    if (outside(x, y, m)) return;
    g.beginPath(); g.arc(x, y, r, 0, 7); g.fillStyle = color; g.fill();
    halo(g, words, x + 7, y + 3.500, color);
  };
  if (detail.path) {
    drawPath(g, m, [...detail.path, ...(state.replay ? [] : [[Math.max(a.posAt, t - 60), ...a.shown, a.alt ?? null]])], 2.600, .95);
    let next = t - 60, last = null; // every minute, if there is room
    for (let i = detail.path.length - 1; i >= 0; i--) {
      const p = detail.path[i];
      if (p[0] > next) continue;
      const min = Math.round((t - p[0]) / 60), xy = m.project(p[1], p[2]);
      if (!last || Math.hypot(xy[0] - last[0], xy[1] - last[1]) > 58) { mark(p[1], p[2], `−${min}m ${p[3] === null ? '' : pad(p[3] / 100, 3)}`, isLight() ? '#3e4f50' : '#93a5a5', 2); last = xy; }
      next = p[0] - 60;
    }
  }
  if (!a.on_ground && t - a.posAt < 20) { // where it is going, in the colour cockpits use for it
    const ahead = predict(a, ...a.shown, 120);
    g.strokeStyle = '#ee82ff';
    g.lineWidth = 1.500;
    g.setLineDash([5, 4]);
    g.beginPath(); g.moveTo(...m.project(...a.shown));
    for (const p of ahead) g.lineTo(...m.project(p[1], p[2]));
    g.stroke();
    g.setLineDash([]);
    let [lx, ly] = m.project(...a.shown);
    for (const p of ahead) {
      if (p[0] % 30) continue;
      const [x, y] = m.project(p[1], p[2]);
      if (Math.hypot(x - lx, y - ly) < 24) continue; // no room for the words
      [lx, ly] = [x, y];
      mark(p[1], p[2], `+${p[0]}s ${p[3] === undefined ? '' : pad(p[3] / 100, 3)}`, '#ee82ff', 2);
    }
  }
  if (detail.mark) mark(detail.mark[1], detail.mark[2], '', '#ffffff', 5);
  if (detail.ring) {
    const [x, y] = m.project(...a.shown);
    g.beginPath(); g.arc(x, y, detail.ring * m.scale(a.shown[0]), 0, 7);
    g.fillStyle = 'rgba(255,176,46,.06)'; g.fill();
    g.strokeStyle = '#ffb02e'; g.setLineDash([6, 5]); g.lineWidth = 1.200; g.stroke(); g.setLineDash([]);
  }
}

function blockText(a) {
  const p = phase(a), lines = [], tx = talking.get(a.hex);
  if (tx) lines.push([[`TX ${(tx.freq / 1e6).toFixed(3)}${sure(tx.how) ? '' : ' ?'}`, TX, 1]]);
  const alt = a.on_ground ? 'GND' : a.alt === undefined ? '---' : pad(a.alt / 100, 3);
  const dir = a.on_ground ? 0 : a.vrate > 250 ? 1 : a.vrate < -250 ? -1 : 0;
  const gs = a.gs === undefined ? '' : pad(a.gs, 3);
  if (cfg.labels === 1) return [...lines, [[name(a), '#f2f8f6', 1]], [[alt, '#9fe9bd'], dir, [gs, '#9fe9bd']]];
  lines.push([[p[0], p[2]], [name(a), '#f2f8f6', 1], [a.type || '', '#93a8a6']]);
  lines.push([[alt, '#9fe9bd'], dir, [gs, '#9fe9bd'], [a.runway || '', '#ffd042']]);
  if (cfg.labels === 3 && !a.on_ground) lines.push([[a.sel_alt === undefined ? '' : 'S' + pad(a.sel_alt / 100, 3), '#5fe3f5'], [a.track === undefined ? '' : 'T' + pad(wrap(a.track - (state.area?.declination || 0)) || 360, 3), '#93a8a6'], [a.ias ? 'I' + pad(a.ias, 3) : a.squawk || '', '#93a8a6']]);
  return lines;
}

const TX = '#7ce7ff'; // whoever transmits, everywhere on the map
const CH = 6.62, LINE = 13; // B612 Mono at 11 px
const width = line => line.reduce((n, s) => n + (typeof s === 'number' ? 9 : s[0] ? s[0].length * CH + 6 : 0), 0) - 6;

function block(g, a, x, y, alpha) {
  const lines = blockText(a), chosen = a.hex === state.selected, alarm = emergency(a), hit = conflicts.some(c => c.hits > 3 && c.pair.includes(a.hex));
  if (alarm) lines.unshift([[alarm, '#ff5c5c', 1]]);
  const w = Math.max(...lines.map(width)) + 13, h = lines.length * LINE + 5;
  const l = a.label ||= { dx: 20, dy: -h - 12, pinned: false };
  const at = (dx, dy) => [x + dx, y + dy, w, h];
  const free = b => !blocks.some(o => overlaps(b, o.box)) && !targets.some(o => o[0] !== a.hex && overlaps(b, [o[1] - 7, o[2] - 7, 14, 14]));
  // A data block stays where it is until something gets in its way.
  if (!l.pinned && !free(at(l.dx, l.dy))) {
    for (const [dx, dy] of [[20, -h - 12], [20, 12], [-w - 20, -h - 12], [-w - 20, 12], [28, -h / 2], [-w - 28, -h / 2], [34, -h - 34], [-w - 34, -h - 34], [34, 34], [-w - 34, 34]]) if (free(at(dx, dy))) { l.dx = dx; l.dy = dy; break; }
    if (!free(at(l.dx, l.dy)) && !chosen && !alarm && !hit && !talking.has(a.hex)) return;
  }
  const b = at(l.dx, l.dy), edge = hit || alarm ? '#ff5c5c' : chosen ? '#ffffff' : phase(a)[2];
  blocks.push({ box: b, a });
  // leader line to the nearest side
  const lx = Math.max(b[0], Math.min(b[0] + w, x)), ly = Math.max(b[1], Math.min(b[1] + h, y)), d = Math.hypot(lx - x, ly - y) || 1;
  g.globalAlpha = alpha;
  if (d > 13) { g.strokeStyle = isLight() ? 'rgba(20,40,40,.6)' : 'rgba(160,190,186,.45)'; g.lineWidth = 1; g.beginPath(); g.moveTo(x + (lx - x) / d * 12, y + (ly - y) / d * 12); g.lineTo(lx, ly); g.stroke(); }
  g.fillStyle = chosen ? 'rgba(18,28,30,.95)' : isLight() ? 'rgba(10,16,18,.9)' : 'rgba(8,13,15,.78)';
  g.fillRect(...b);
  g.fillStyle = edge;
  g.fillRect(b[0], b[1], 2, h);
  if (chosen || hit || alarm) { g.strokeStyle = edge; g.lineWidth = 1; g.strokeRect(b[0] + .5, b[1] + .5, w - 1, h - 1); }
  g.textAlign = 'left';
  lines.forEach((line, i) => {
    let tx = b[0] + 8;
    const ty = b[1] + 13 + i * LINE;
    for (const s of line) {
      if (typeof s === 'number') {
        if (s) { g.fillStyle = s > 0 ? '#4fe08a' : '#ffb02e'; g.beginPath(); g.moveTo(tx - 4, ty - 4 + s * 3); g.lineTo(tx + 2, ty - 4 + s * 3); g.lineTo(tx - 1, ty - 4 - s * 3); g.fill(); }
        tx += 6;
        continue;
      }
      if (!s[0]) continue;
      g.font = `${s[2] ? '700 ' : ''}11px ${MONO}`;
      g.fillStyle = s[1];
      g.fillText(s[0], tx, ty);
      tx += s[0].length * CH + 6;
    }
  });
  g.globalAlpha = 1;
}

let targets = [];
function traffic(g, m) {
  const t = now(), list = [], sel = state.aircraft.get(state.selected);
  targets = []; blocks = []; speed = 0;
  const knot = m.scale(m.center[0]) / 3600;
  for (const a of state.aircraft.values()) {
    a.px = null;
    if (a.lat === undefined) continue;
    const old = t - a.posAt, chosen = a.hex === state.selected;
    if (old > 90 && !chosen && a.phase !== 'landed') continue;
    if (!chosen && !emergency(a) && !passes(a) && !talking.has(a.hex)) continue;
    const [x, y] = m.project(...place(a, t));
    if (outside(x, y, m, 60)) continue;
    a.px = [x, y];
    speed = Math.max(speed, (a.gs > 30 && old < 20 ? a.gs * knot : 0) + (a.error ? Math.hypot(a.error[0], a.error[1]) * 60 * 3600 * knot / .35 * Math.exp(-(performance.now() - a.error[2]) / 350) : 0));
    targets.push([a.hex, x, y]);
    list.push([a, x, y, Math.max(.35, 1 - Math.max(0, old - 15) / 60)]);
  }
  const radar = cfg.symbol === 'radar';
  if (cfg.trails && trail.minutes) for (const [a, , , alpha] of list) {
    const path = state.trails.get(a.hex);
    if (!path?.length) continue;
    if (radar) { afterglow(g, m, path, t, tint(a)); continue; }
    if (a === sel && detail.path) continue;
    drawPath(g, m, [...path, [t, ...a.shown, a.alt ?? null]], isLight() ? 2.400 : 1.500, alpha * (isLight() ? .9 : .6));
  }
  if (sel?.px || sel?.shown) selectedTrack(g, m, sel, t);
  if (cfg.vector) for (const [a, x, y] of list) {
    if (!(a.gs > 40) || a.track === undefined || a.on_ground || t - a.posAt > 25) continue;
    const [ex, ey] = m.project(...project(...a.shown, a.track, a.gs * cfg.vector / 60));
    g.strokeStyle = tint(a);
    g.globalAlpha = .75;
    g.lineWidth = 1.200;
    g.beginPath(); g.moveTo(x, y); g.lineTo(ex, ey); g.stroke();
    g.globalAlpha = 1;
  }
  if (cfg.conflicts) for (const c of conflicts) {
    if (c.hits < 4) continue; // must persist, so that single bad reports do not alarm
    const [a, b] = c.pair.map(h => state.aircraft.get(h)?.px);
    if (!a || !b) continue;
    g.strokeStyle = '#ff5c5c'; g.lineWidth = 1.500;
    g.setLineDash([4, 3]); g.beginPath(); g.moveTo(...a); g.lineTo(...b); g.stroke(); g.setLineDash([]);
    g.font = `700 10.500px ${MONO}`; g.textAlign = 'center';
    halo(g, c.text, (a[0] + b[0]) / 2, (a[1] + b[1]) / 2 - 6, '#ff7d7d');
  }
  const order = a => a.hex === state.selected ? 0 : emergency(a) ? 1 : { approach: 2, takeoff: 2, climb: 2, arrival: 3, departure: 3, landed: 4 }[a.phase] || 5;
  list.sort((p, q) => order(q[0]) - order(p[0]) || (q[0].distance ?? 999) - (p[0].distance ?? 999));
  const size = Math.max(.7, Math.min(1.3, (m.zoom - 3) / 6.500));
  for (const [a, x, y, alpha] of list) {
    const chosen = a.hex === state.selected, alarm = emergency(a) || conflicts.some(c => c.hits > 3 && c.pair.includes(a.hex));
    g.save();
    g.translate(x, y);
    if (chosen || alarm) { g.strokeStyle = alarm ? '#ff5c5c' : '#ffffff'; g.lineWidth = 1.500; g.beginPath(); g.arc(0, 0, 18, 0, 7); g.stroke(); }
    if (talking.has(a.hex)) { // rings that travel outwards, as the waves do
      g.strokeStyle = TX; g.lineWidth = 2;
      for (const k of calm ? [.35] : [0, .5]) { const f = calm ? k : (performance.now() / 1400 + k) % 1; g.globalAlpha = 1 - f; g.beginPath(); g.arc(0, 0, 9 + f * 26, 0, 7); g.stroke(); }
    }
    g.globalAlpha = alpha;
    g.fillStyle = tint(a);
    if (radar) {
      g.strokeStyle = tint(a); g.lineWidth = 1.600;
      if (a.on_ground) g.strokeRect(-3, -3, 6, 6);
      else { g.beginPath(); g.arc(0, 0, 4.500, 0, 7); g.moveTo(-1.500, 0); g.lineTo(1.500, 0); g.moveTo(0, -1.500); g.lineTo(0, 1.500); g.stroke(); }
    } else {
      g.rotate((a.track ?? a.heading ?? 0) * Math.PI / 180);
      const k = size * (a.on_ground ? (m.zoom > 14 ? 1 : .7) : 1);
      g.scale(k, k);
      g.lineWidth = 2.400 / k; g.lineJoin = 'round';
      g.strokeStyle = 'rgba(3,7,8,.9)';
      const p = shape(a);
      g.stroke(p); g.fill(p);
    }
    g.restore();
  }
  if (cfg.labels) for (let i = list.length - 1; i >= 0; i--) block(g, ...list[i].slice(0, 3), Math.max(list[i][3], .55));
  else for (const [a, x, y] of list) if (a === sel || talking.has(a.hex)) block(g, a, x, y, 1);
}

/* ---- ruler ---- */

const spot = e => e.hex ? state.aircraft.get(e.hex)?.shown : e.at;
function rulers(g, m) {
  measures = measures.filter(r => spot(r.from) && spot(r.to));
  for (const r of measures) {
    const a = spot(r.from), b = spot(r.to), p = m.project(...a), q = m.project(...b);
    const d = distance(...a, ...b), brg = wrap(bearing(...a, ...b) - (state.area?.declination || 0));
    const gs = state.aircraft.get(r.from.hex)?.gs;
    g.strokeStyle = '#5fe3f5'; g.lineWidth = 1.300;
    g.beginPath(); g.moveTo(...p); g.lineTo(...q); g.stroke();
    for (const e of [p, q]) { g.beginPath(); g.arc(...e, 3.500, 0, 7); g.stroke(); }
    const words = `${deg(brg)} ${d.toFixed(d < 10 ? 1 : 0)}nm${gs > 40 ? ' ' + mmss(d / gs * 3600) : ''}`, w = words.length * CH + 10;
    r.box = [(p[0] + q[0]) / 2 - w / 2, (p[1] + q[1]) / 2 - 9, w, 18];
    g.fillStyle = 'rgba(6,20,24,.92)'; g.fillRect(...r.box);
    g.strokeRect(r.box[0] + .5, r.box[1] + .5, w - 1, 17);
    g.font = `11px ${MONO}`; g.textAlign = 'center'; g.fillStyle = '#5fe3f5';
    g.fillText(words, r.box[0] + w / 2, r.box[1] + 13);
  }
}
export function setTool(t) { tool = tool === t ? null : t; $('map').classList.toggle('measuring', tool === 'ruler'); emit('tool', tool); }
export const clearRulers = () => { const had = measures.length > 0 || tool; measures = []; if (tool) setTool(tool); return had; };
export const measureFrom = hex => { const h = state.area?.home; if (h) measures.push({ from: { hex }, to: { at: [h.lat, h.lon] } }); };

const nearest = (x, y, reach) => {
  let best = null, dist = reach;
  for (const a of state.aircraft.values()) if (a.px) { const d = Math.hypot(a.px[0] - x, a.px[1] - y); if (d < dist) { best = a; dist = d; } }
  return best;
};
const inside = (b, x, y) => x >= b[0] && y >= b[1] && x <= b[0] + b[2] && y <= b[1] + b[3];
const anchor = (x, y) => { const a = nearest(x, y, 18); return a ? { hex: a.hex } : { at: map.unproject(x, y) }; };

function grab(x, y, e) {
  if (tool === 'ruler' || e.shiftKey) {
    const r = { from: anchor(x, y), to: { at: map.unproject(x, y) } };
    measures.push(r);
    return { move: (mx, my) => { r.to = { at: map.unproject(mx, my) }; }, up: (mx, my) => { if (Math.hypot(mx - x, my - y) < 6) measures.pop(); else r.to = anchor(mx, my); if (tool) setTool('ruler'); } };
  }
  const ruler = measures.find(r => r.box && inside(r.box, x, y));
  if (ruler) return { move() {}, up() { measures = measures.filter(r => r !== ruler); } };
  const b = blocks.findLast(k => inside(k.box, x, y));
  if (!b) return null;
  let moved = false;
  const l = b.a.label, from = [l.dx, l.dy];
  return {
    move: (mx, my) => { if (moved ||= Math.hypot(mx - x, my - y) > 4) Object.assign(l, { dx: from[0] + mx - x, dy: from[1] + my - y, pinned: true }); },
    up: () => { if (!moved) choose(b.a.hex); },
  };
}

/* ---- control ---- */

export function center(a, zoom) { if (a?.lat !== undefined) map.glide(...(a.shown || [a.lat, a.lon]), zoom ?? Math.max(map.zoom, 9.500)); }
export function show(lat, lon, zoom) { map.glide(lat, lon, zoom ?? map.zoom); }
export function home() { const h = state.area?.home; follow.on = false; if (h?.ident) map.glide(h.lat, h.lon, 9.600); }

async function loadStations() {
  if (!cfg.stations) return;
  try { const r = await fetch('/api/weather/nearby'); if (r.ok) { stations = await r.json(); map.stale = true; } } catch { /* next time */ }
}
async function loadPath(hex) {
  Object.assign(detail, { path: null, phases: [], mark: null, ring: 0 });
  if (!hex || state.replay) { detail.path = state.trails.get(hex) || null; emit('path'); return; }
  try {
    const a = await (await fetch(`/api/aircraft/${hex}`)).json();
    if (state.selected === hex && a.path) { detail.path = a.path; detail.phases = a.phases || []; emit('path'); }
  } catch { /* the short trail remains */ }
}

export function start() {
  chooseInk();
  const saved = store('view');
  map = new SlippyMap($('map'), {
    lat: saved?.lat ?? 43.68, lon: saved?.lon ?? -79.63, zoom: saved?.zoom ?? 9.200, grab,
    ground: (g, m) => { base(g, m); writing(g, m); airport(g, m); places(g, m); },
    draw: (g, m) => { g.lineCap = 'butt'; traffic(g, m); rulers(g, m); },
    move: byHand => {
      if (byHand) follow.on = false;
      emit('moved');
      clearTimeout(map.saving);
      map.saving = setTimeout(() => { const [lat, lon] = map.center; store('view', { lat, lon, zoom: map.zoom }); }, 500);
    },
    click: (x, y) => {
      const a = nearest(x, y, 22);
      if (a) { choose(a.hex); return; }
      const s = spots.map(p => [Math.hypot(p[0] - x, p[1] - y), p]).filter(p => p[0] < 12).sort((p, q) => p[0] - q[0])[0];
      emit('place', s ? { kind: s[1][2], it: s[1][3], x, y } : null);
      if (!s) choose(null);
    },
    menu: (x, y) => { const [lat, lon] = map.unproject(x, y); emit('place', { kind: 'point', it: { lat, lon }, x, y }); },
  });
  map.hover = (x, y) => { $('map').style.cursor = tool ? 'crosshair' : blocks.some(b => inside(b.box, x, y)) ? 'grab' : nearest(x, y, 18) || spots.some(p => Math.hypot(p[0] - x, p[1] - y) < 10) ? 'pointer' : ''; };
  let first = !saved;
  on('area', () => { if (first && state.area?.home.ident) { first = false; home(); } });
  // The ground is drawn again only when something in it has changed.
  const stale = () => { map.stale = true; map.wake?.(); };
  onNews(() => { map.stale = true; });
  on('area', stale); document.fonts.addEventListener('loadingdone', stale);
  let used = '';
  on('status runways', () => { const r = JSON.stringify(state.status?.runways); if (r !== used) { used = r; stale(); } });
  on('selected', loadPath);
  on('cfg', () => { chooseInk(); loadStations(); stale(); });
  loadStations();
  setInterval(loadStations, 600000);
  setInterval(() => { if (state.selected && !state.replay) fetch(`/api/aircraft/${state.selected}`).then(r => r.json()).then(a => { if (a.hex === state.selected) { detail.phases = a.phases || []; emit('path'); } }).catch(() => {}); }, 5000);
  on('aircraft', d => {
    if (!detail.path || state.replay) return;
    for (const a of d.changed || []) if (a.hex === state.selected && a.lat !== undefined && (!detail.path.length || a.posAt - detail.path[detail.path.length - 1][0] >= 2)) { detail.path.push([a.posAt, a.lat, a.lon, a.alt ?? null, a.gs ?? null]); emit('path'); }
  });

  // Most of the time aircraft creep: half a pixel at a time looks smooth,
  // and needs only a few pictures a second. At least five show new reports soon.
  const pace = () => map.busy || state.replay ? 33 : follow.on || talking.size && !calm ? 50 : map.stale ? 60 : Math.max(33, Math.min(200, 500 / speed));
  let last = 0;
  map.wake = frames(pace, () => document.body.dataset.view === 'airspace', t => {
    const a = state.aircraft.get(state.selected), k = 1 - .9 ** (Math.min(200, t - last) / 33);
    last = t;
    if (follow.on && a?.shown && !map.goal) { map.x += (a.shown[1] / 360 + .5 - map.x) * k; map.y += (.5 - Math.asinh(Math.tan(a.shown[0] * Math.PI / 180)) / (2 * Math.PI) - map.y) * k; }
    map.render();
  });
  on('selected filter replay tool talking view', map.wake);
}
