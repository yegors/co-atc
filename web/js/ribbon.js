// The ribbon at the top of the radio room: the part of the radio spectrum
// that matters here, as a row of places with names. Each place is live. The
// brackets show which radio is listening where.
import { $, el, connect, wsURL, mhz, text } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';

// key, name, what it is, low and high MHz, width on screen, stage, colour
export const places = [
  ['fm', 'Music', 'FM stations', 87.9, 108, 1.15, 'explore', '#e7a23c'],
  ['beacon', 'Beacons', 'Lighthouses for aircraft', 108, 117.95, .95, 'explore', '#6fa8d8'],
  ['voice', 'Pilots and controllers', 'Aircraft voice', 117.95, 136.55, 3.5, 'voices', '#4fe08a'],
  ['text', 'Aircraft texts', 'Data link', 136.6, 137, 1.25, 'texts', '#5fe3f5'],
  ['marine', 'Boats and weather', 'Marine and weather radio', 156, 162.6, .95, 'explore', '#6fa8d8'],
  ['military', 'Military', 'Military aircraft', 225, 400, .9, 'explore', '#8fa3a3'],
  ['adsb', 'Aircraft positions', 'ADS-B', 1088.8, 1091.2, 1.6, 'positions', '#d6a4ff'],
].map(([key, name, what, lo, hi, w, stage, color]) => ({ key, name, what, lo: lo * 1e6, hi: hi * 1e6, w, stage, color }));
const total = places.reduce((n, p) => n + p.w, 0);
const MONO = '"B612 Mono", ui-monospace, monospace', SANS = 'B612, system-ui, sans-serif';

const feeds = new Map(); // radio → { sock, frame, smooth }
let canvas, chosen = 'voice', visible = false, pick = () => {}, sparks = [];
const still = matchMedia('(prefers-reduced-motion: reduce)');

function follow() {
  const want = visible ? state.radios.filter(r => r.health.state === 'running').map(r => r.id) : [];
  for (const [id, f] of feeds) if (!want.includes(id)) { f.sock.close(); feeds.delete(id); }
  for (const id of want) if (!feeds.has(id)) {
    const f = { frame: null, smooth: null };
    f.sock = connect(wsURL(`/api/radios/${id}/spectrum`), { open: () => f.sock?.send('{"lo":0,"hi":0}'), message: b => take(f, b) });
    feeds.set(id, f);
  }
}
function take(f, buf) {
  const v = new DataView(buf), n = v.getUint32(32, true), center = v.getFloat64(16, true), rate = v.getFloat64(24, true), all = new Uint8Array(buf, 36 + n, 512);
  if (!f.smooth || f.center !== center || f.rate !== rate) { f.smooth = Float32Array.from(all); f.floor = null; }
  f.center = center; f.rate = rate;
  for (let i = 0; i < 512; i++) f.smooth[i] += (all[i] - f.smooth[i]) * (all[i] > f.smooth[i] ? .5 : .12);
  const base = Float32Array.from(f.smooth).sort()[150];
  f.floor = f.floor === null ? base : f.floor + (base - f.floor) * .1;
}
export const feed = id => feeds.get(id);

const box = (w, i) => { let a = 0; for (let k = 0; k < i; k++) a += places[k].w; return [a / total * w, places[i].w / total * w]; };
const X = (p, x, w, hz) => x + 8 + (hz - p.lo) / (p.hi - p.lo) * (w - 16);

let last = 0;
function draw(now) {
  requestAnimationFrame(draw);
  if (!visible || document.hidden || now - last < (still.matches ? 250 : 45)) return;
  last = now;
  const d = devicePixelRatio || 1, w = canvas.clientWidth, h = canvas.clientHeight;
  if (!w) return;
  if (canvas.width !== Math.round(w * d) || canvas.height !== Math.round(h * d)) { canvas.width = Math.round(w * d); canvas.height = Math.round(h * d); }
  const g = canvas.getContext('2d');
  g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  const top = 46, base = h - 26, tall = base - top - 6;
  places.forEach((p, i) => {
    const [x, pw] = box(w, i), here = p.key === chosen;
    if (here) { const f = g.createLinearGradient(0, 0, 0, h); f.addColorStop(0, p.color + '26'); f.addColorStop(1, p.color + '05'); g.fillStyle = f; g.fillRect(x, 0, pw, h); g.fillStyle = p.color; g.fillRect(x, h - 2, pw, 2); }
    if (i) { g.fillStyle = '#1b282d'; g.fillRect(x, 10, 1, h - 20); }
    g.save(); g.beginPath(); g.rect(x + 1, 0, pw - 1, h); g.clip();
    let covered = false;
    for (const [id, f] of feeds) {
      if (!f.smooth || f.center + f.rate / 2 < p.lo || f.center - f.rate / 2 > p.hi) continue;
      const reach = f.rate / 2 * (state.radios.find(r => r.id === id)?.caps.usable || .9);
      if (Math.min(p.hi, f.center + reach) - Math.max(p.lo, f.center - reach) > 2e5) covered = true;
      const a = Math.max(x + 8, X(p, x, pw, f.center - f.rate * .46)), b = Math.min(x + pw - 8, X(p, x, pw, f.center + f.rate * .46));
      if (b - a < 2) continue;
      g.beginPath(); g.moveTo(a, base);
      for (let q = a; q <= b; q += 1) {
        const hz = p.lo + (q - x - 8) / (pw - 16) * (p.hi - p.lo), one = (p.hi - p.lo) / (pw - 16), k0 = (hz - f.center + f.rate / 2) / f.rate * 512, k1 = k0 + one / f.rate * 512;
        let m = 0; for (let k = Math.max(0, Math.floor(k0)); k <= Math.min(511, Math.floor(k1)); k++) m = Math.max(m, f.smooth[k]);
        g.lineTo(q, base - Math.max(1, Math.min(tall, (m - f.floor) / 2 / 38 * tall)));
      }
      g.lineTo(b, base); g.closePath();
      const f2 = g.createLinearGradient(0, top, 0, base); f2.addColorStop(0, p.color + 'b0'); f2.addColorStop(1, p.color + '10');
      g.fillStyle = f2; g.globalAlpha = .55; g.fill(); g.globalAlpha = 1; g.strokeStyle = p.color; g.lineWidth = 1; g.stroke();
    }
    if (!covered) { g.strokeStyle = '#223036'; g.setLineDash([1, 5]); g.beginPath(); g.moveTo(x + 10, base - .5); g.lineTo(x + pw - 10, base - .5); g.stroke(); g.setLineDash([]); }
    if (p.key === 'voice') voices(g, p, x, pw, top, base);
    g.restore();
    g.textBaseline = 'alphabetic'; g.textAlign = 'left';
    g.font = `700 13px ${SANS}`; g.fillStyle = here ? '#f2f8f6' : '#c4d2cf'; g.fillText(fits(g, p.name, pw - 20), x + 10, 20);
    g.font = `11.5px ${SANS}`; g.fillStyle = '#7f9392'; g.fillText(fits(g, note(p, covered), pw - 20), x + 10, 36);
  });
  for (const s of sparks) { // something arrived
    const age = (now - s.at) / 900;
    if (age >= 1) continue;
    const i = places.findIndex(p => p.key === s.key), p = places[i], [x, pw] = box(w, i), sx = s.hz ? X(p, x, pw, s.hz) : x + 10 + s.r * (pw - 20);
    g.globalAlpha = 1 - age; g.strokeStyle = p.color; g.lineWidth = 1.5; g.beginPath(); g.arc(sx, base - 8, 3 + age * 15, 0, 7); g.stroke(); g.globalAlpha = 1;
  }
  sparks = sparks.filter(s => now - s.at < 900);
  brackets(g, w, h, base);
}
const fits = (g, s, w) => { if (g.measureText(s).width <= w) return s; while (s.length > 1 && g.measureText(s + '…').width > w) s = s.slice(0, -1); return s.trim() + '…'; };
function note(p, covered) {
  if (p.key === 'voice') { const n = state.receivers.filter(r => !r.temp && r.open).length, all = state.receivers.filter(r => !r.temp && r.source).length; return n ? `${n === 1 ? 'Someone is' : n + ' are'} speaking now` : `Listening to ${all} channels`; }
  if (p.key === 'adsb') return state.status?.adsb.radio ? `${state.status.adsb.rate} messages a second` : 'No radio listens here';
  if (p.key === 'text') return covered ? 'Reading messages' : 'Out of reach just now';
  return covered ? 'A radio is here' : p.what;
}
function voices(g, p, x, pw, top, base) {
  const list = state.receivers.filter(r => !r.temp).sort((a, b) => a.freq - b.freq);
  let label = -99;
  for (const r of list) {
    const q = Math.round(X(p, x, pw, r.freq)) + .5;
    if (r.open) {
      const f = g.createLinearGradient(q - 16, 0, q + 16, 0); f.addColorStop(0, 'transparent'); f.addColorStop(.5, '#4fe08a66'); f.addColorStop(1, 'transparent');
      g.fillStyle = f; g.fillRect(q - 16, top - 4, 32, base - top + 4);
    }
    g.strokeStyle = r.open ? '#d6ffe6' : audio.listening.has(r.id) ? '#4fe08a' : '#5b706e'; g.lineWidth = r.open ? 2 : 1;
    g.beginPath(); g.moveTo(q, base + 1); g.lineTo(q, base - (r.open ? base - top : 9)); g.stroke();
    if (r.open) { g.font = `700 11px ${SANS}`; const t = r.name, tw = g.measureText(t).width; if (q + 6 > label) { g.fillStyle = '#04140bcc'; g.fillRect(q + 4, top - 2, tw + 8, 16); g.fillStyle = '#d6ffe6'; g.textAlign = 'left'; g.fillText(t, q + 8, top + 10); label = q + tw + 16; } }
  }
}
// brackets under the places: where each radio listens.
function brackets(g, w, h, base) {
  g.font = `11px ${SANS}`; g.textAlign = 'left';
  const used = [-99, -99];
  for (const r of state.radios) {
    const f = feeds.get(r.id);
    if (!f?.smooth) continue;
    const half = r.rate / 2 * (r.caps.usable || 1);
    let a = Infinity, b = -Infinity;
    places.forEach((p, i) => { const [x, pw] = box(w, i), lo = Math.max(p.lo, r.freq - half), hi = Math.min(p.hi, r.freq + half); if (hi > lo) { a = Math.min(a, X(p, x, pw, lo)); b = Math.max(b, X(p, x, pw, hi)); } });
    if (b < a) continue;
    b = Math.max(b, a + 8);
    const row = a > used[0] ? 0 : 1, y = base + 5 + row * 7, name = r.label || r.name, tw = g.measureText(name).width;
    g.strokeStyle = r.reservation ? '#ffb02e' : '#a9bdba'; g.lineWidth = 1.5; g.beginPath(); g.moveTo(a, y); g.lineTo(b, y); g.stroke();
    const tx = row ? Math.max(a, b - tw - 4) : a + 6; g.fillStyle = '#0a1114'; g.fillRect(tx - 3, y - 5, tw + 6, 10); g.fillStyle = r.reservation ? '#ffb02e' : '#a9bdba'; g.fillText(name, tx, y + 4);
    used[row] = b + 6;
  }
}

export function select(key) { chosen = key; for (const b of $('ribbon-go').children) b.setAttribute('aria-current', b.dataset.key === key ? 'true' : 'false'); const r = $('ribbon'), b = $('ribbon-go').querySelector('[aria-current=true]'); if (b && r.scrollWidth > r.clientWidth) r.scrollTo({ left: b.offsetLeft - 40, behavior: 'smooth' }); }
export function show(on) { visible = on; follow(); }
export const placeAt = hz => places.find(p => hz >= p.lo && hz <= p.hi);

export function start(onPick) {
  pick = onPick;
  canvas = $('ribbon-view');
  // Real buttons lie over the drawing, for keyboards and screen readers.
  $('ribbon-go').append(...places.map(p => el('button', { type: 'button', 'data-key': p.key, style: `flex:${p.w} 1 0`, ariaLabel: `${p.name}: ${p.what}`, 'data-tip': `${mhz(p.lo, 0)} to ${mhz(p.hi, 0)} MHz`, onclick: () => pick(p) })));
  const tips = { voice: 'Hear and see who is speaking. ', text: 'Read what aircraft and airlines write to each other. ', adsb: 'Watch position messages being taken apart. ', fm: 'Find a station, see its name and song. ', beacon: 'Take a bearing on a radio beacon. ', marine: 'Boats, and the weather forecast that never stops. ', military: 'Mostly quiet. Good for hunting. ' };
  for (const b of $('ribbon-go').children) b.dataset.tip = tips[b.dataset.key] + b.dataset.tip;
  select(chosen);
  on('radios', follow);
  on('datalink', t => { if (visible) sparks.push({ key: 'text', hz: t.freq, at: performance.now() }); });
  let had = 0;
  on('aircraft', () => { const t = performance.now(); if (visible && t - had > 160) { had = t; sparks.push({ key: 'adsb', r: Math.random(), at: t }); } });
  requestAnimationFrame(draw);
}
