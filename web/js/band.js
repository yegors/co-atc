// The spectrum strip: 1 MHz to 6 GHz in one line, and below it a window of
// any width with what the radios receive there right now.
import { $, el, icon, connect, wsURL, mhz, text, store } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';
import { bands, bandAt, bandColor, fit } from './waterfall.js';

const MONO = '"B612 Mono", ui-monospace, monospace', SANS = 'B612, system-ui, sans-serif';
const TOP = 17, BARS = 19, FOOT = 31, LO = 1e6, HI = 6e9;
// Quick views: label, low and high MHz, what is there.
const views = [
  ['AIRBAND', 117.7, 137.2, 'VHF aeronautical voice, and VDL2 at the top'], ['VDL2', 136.6, 137.03, 'Data link channels'], ['VOR / ILS', 107.8, 118.2, 'Navigation aids'], ['FM', 87.3, 108.3, 'FM broadcast'], ['MARINE / WX', 155.8, 162.8, 'Marine VHF and weather radio'],
  ['MIL UHF', 224, 401, 'Military aeronautical voice'], ['1090ES', 1088.6, 1091.4, 'Mode S and ADS-B'], ['UAT', 976.5, 979.5, 'UAT, used in the United States'], ['HF', 2, 30, 'HF aeronautical, amateur and shortwave'],
];
const feeds = new Map(); // radio → { sock, lo, hi, center, rate, smooth, floor }
let canvas, visible = false, view = store('band-view') || [117.7e6, 137.2e6], o = {}, last = 0, cursor = null, drag = null, dirty = 0;

export const feed = id => feeds.get(id);
const running = r => r.health.state === 'running';
const half = r => r.rate / 2 * (r.caps.usable || .9);

/* ---- data ---- */

function follow() {
  const want = visible ? state.radios.filter(running).map(r => r.id) : [];
  for (const [id, f] of feeds) if (!want.includes(id)) { f.sock.close(); feeds.delete(id); }
  for (const id of want) if (!feeds.has(id)) {
    const f = { smooth: null };
    feeds.set(id, f);
    f.sock = connect(wsURL(`/api/radios/${id}/spectrum`), { open: () => ask(f, id), message: b => take(f, b, id) });
  }
}
// ask requests only the visible part, so that zooming in brings detail.
function ask(f, id) {
  const r = state.radios.find(x => x.id === id);
  if (!r) return;
  const a = Math.max(view[0], r.freq - r.rate / 2), b = Math.min(view[1], r.freq + r.rate / 2);
  f.asked = `${r.freq} ${view}`;
  f.sock?.send(JSON.stringify(b - a > 2e4 ? { lo: a, hi: b } : { lo: 0, hi: 0 }));
}
function take(f, buf, id) {
  const v = new DataView(buf), n = v.getUint32(32, true), lo = v.getFloat64(0, true), hi = v.getFloat64(8, true), bins = new Uint8Array(buf, 36, n), r = state.radios.find(x => x.id === id);
  if (!f.smooth || f.lo !== lo || f.hi !== hi || f.smooth.length !== n) f.smooth = Float32Array.from(bins);
  f.lo = lo; f.hi = hi; f.center = v.getFloat64(16, true); f.rate = v.getFloat64(24, true);
  for (let i = 0; i < n; i++) f.smooth[i] += (bins[i] - f.smooth[i]) * (bins[i] > f.smooth[i] ? .6 : .15);
  const all = new Uint8Array(buf, 36 + n, 512), base = Uint8Array.from(all).sort()[170];
  f.floor = f.floor === undefined || Math.abs(f.floor - base) > 30 ? base : f.floor + (base - f.floor) * .08;
  if (r && f.asked !== `${r.freq} ${view}`) { clearTimeout(f.later); f.later = setTimeout(() => ask(f, id), 60); f.asked = `${r.freq} ${view}`; }
}

/* ---- view ---- */

const W = () => canvas.clientWidth, H = () => canvas.clientHeight;
const X = hz => (hz - view[0]) / (view[1] - view[0]) * W();
const at = x => view[0] + x / W() * (view[1] - view[0]);
const LX = hz => Math.log(hz / LO) / Math.log(HI / LO) * W();
const lat = x => LO * (HI / LO) ** (x / W());
export function look(lo, hi) {
  const span = Math.min(3e9, Math.max(2e5, hi - lo)), a = Math.max(0, Math.min(HI - span, (lo + hi) / 2 - span / 2));
  view = [Math.round(a), Math.round(a + span)];
  clearTimeout(dirty); dirty = setTimeout(() => { store('band-view', view); for (const [id, f] of feeds) ask(f, id); }, 60);
  buttons();
}
// reveal moves the view only if the frequency is outside it.
export function reveal(hz) { const s = view[1] - view[0]; if (hz < view[0] || hz > view[1]) { const v = views.find(b => hz >= b[1] * 1e6 && hz <= b[2] * 1e6); v ? look(v[1] * 1e6, v[2] * 1e6) : look(hz - Math.min(s, 2e7) / 2, hz + Math.min(s, 2e7) / 2); } }
const zoom = (k, x = W() / 2) => { const c = at(x); look(c - (c - view[0]) * k, c + (view[1] - c) * k); };
function buttons() { for (const b of $('bd-views').children) { const v = b.view; b.setAttribute('aria-pressed', Math.abs(v[1] * 1e6 - view[0]) < 1e4 && Math.abs(v[2] * 1e6 - view[1]) < 1e4); } }

/* ---- drawing ---- */

const nice = (span, room) => { for (let s = 1e3; ; s *= 10) for (const k of [1, 2, 2.5, 5]) if (span / (s * k) <= room) return s * k; };
const digits = s => { let d = 0; while (d < 4 && Math.abs(s / 1e6 * 10 ** d - Math.round(s / 1e6 * 10 ** d)) > 1e-6) d++; return d; };
function frame(now) {
  requestAnimationFrame(frame);
  if (!visible || document.hidden || now - last < 45 || !canvas.clientWidth) return;
  last = now;
  const [g, w, h] = fit(canvas), base = h - FOOT, y0 = TOP + BARS, tall = base - y0 - 2;
  g.fillStyle = '#060b0d'; g.fillRect(0, 0, w, h);
  overview(g, w);
  // where a radio listens is bright, the rest is dark
  g.fillStyle = '#04070866'; g.fillRect(0, TOP, w, base - TOP);
  const st = nice(view[1] - view[0], w / 86);
  g.font = `10.5px ${MONO}`; g.textAlign = 'center';
  for (let k = Math.ceil(view[0] / st) * st; k <= view[1]; k += st) { const x = Math.round(X(k)) + .5; g.fillStyle = '#121c20'; g.fillRect(x, y0, 1, base - y0); g.fillStyle = '#8fa3a1'; if (x > 24 && x < w - 24) g.fillText(mhz(k, digits(st)), x, h - 4); }
  // spectrum of every radio
  for (const r of state.radios) {
    const f = feeds.get(r.id);
    if (!f?.smooth || !running(r)) continue;
    const a = Math.max(0, X(Math.max(f.lo, r.freq - half(r)))), b = Math.min(w, X(Math.min(f.hi, r.freq + half(r))));
    if (b - a < 1) continue;
    // Strong signals widen the scale, slowly, so that nothing runs off the top.
    let top = 0; for (const v of f.smooth) if (v > top) top = v;
    const want = Math.max(38, (top - f.floor) / 2 + 8); f.tall = f.tall ? f.tall + (want - f.tall) * (want > f.tall ? .3 : .02) : want;
    const n = f.smooth.length, one = (view[1] - view[0]) / w;
    g.fillStyle = '#0c1619'; g.fillRect(a, y0, b - a, base - y0);
    g.beginPath(); g.moveTo(a, base);
    for (let x = a; x <= b; x++) {
      const hz = at(x), i0 = Math.max(0, Math.floor((hz - f.lo) / (f.hi - f.lo) * n)), i1 = Math.min(n, Math.max(i0 + 1, Math.floor((hz + one - f.lo) / (f.hi - f.lo) * n)));
      let m = 0; for (let i = i0; i < i1; i++) if (f.smooth[i] > m) m = f.smooth[i];
      g.lineTo(x, base - Math.max(0, Math.min(tall, (m - f.floor + 6) / 2 / f.tall * tall)));
    }
    g.lineTo(b, base); g.closePath();
    const c = r.id === o.selected?.() ? '#ffd042' : '#4fe08a', k = g.createLinearGradient(0, y0, 0, base);
    k.addColorStop(0, c + '99'); k.addColorStop(1, c + '14'); g.fillStyle = k; g.globalAlpha = .55; g.fill(); g.globalAlpha = .9; g.strokeStyle = c; g.lineWidth = 1; g.stroke(); g.globalAlpha = 1;
  }
  if (!state.radios.some(r => running(r) && r.freq + half(r) > view[0] && r.freq - half(r) < view[1])) { g.font = `13px ${SANS}`; g.fillStyle = '#7f9392'; g.fillText('No radio is tuned to this range. Click to tune one here.', w / 2, (y0 + base) / 2); }
  windows(g, w);
  channels(g, y0, base);
  plan(g, w, base);
  const v = o.vfo?.();
  if (v) { const x = X(v); if (x >= 0 && x <= w) { g.fillStyle = '#ffd042'; g.fillRect(Math.round(x), y0, 1.5, base - y0); g.beginPath(); g.moveTo(x - 5, y0); g.lineTo(x + 6, y0); g.lineTo(x + .7, y0 + 7); g.fill(); } }
  if (cursor && !drag && cursor[1] > TOP) { g.fillStyle = '#e9f1ef55'; g.fillRect(Math.round(cursor[0]), y0, 1, base - y0); }
  readout();
}
function overview(g, w) {
  g.fillStyle = '#0a1113'; g.fillRect(0, 0, w, TOP - 3);
  for (const [a, b, , kind] of bands) { const x = Math.max(0, LX(a * 1e6)), e = Math.max(x + 1.5, LX(b * 1e6)); g.fillStyle = bandColor[kind]; g.globalAlpha = .38; g.fillRect(x, 8, e - x, 5); }
  g.globalAlpha = 1; g.font = `9px ${MONO}`; g.textAlign = 'center'; g.fillStyle = '#7f9392';
  for (const [f, t] of [[2e6, '2'], [5e6, '5'], [1e7, '10'], [2e7, '20'], [5e7, '50'], [1e8, '100'], [2e8, '200'], [5e8, '500'], [1e9, '1 GHz'], [2e9, '2 GHz'], [5e9, '5 GHz']]) g.fillText(t, LX(f), 7);
  for (const r of state.radios) if (running(r)) { const x = LX(r.freq - half(r)), e = Math.max(x + 3, LX(r.freq + half(r))); g.fillStyle = tint(r); g.fillRect(x, 7, e - x, 7); }
  const a = LX(Math.max(LO, view[0])), b = Math.max(a + 5, LX(view[1]));
  g.strokeStyle = '#e9f1ef'; g.lineWidth = 1; g.strokeRect(a - 1.5, .5, b - a + 3, TOP - 3);
}
const tint = r => r.reservation ? '#ffb02e' : state.status?.adsb.radio === r.id ? '#5fe3f5' : r.auto ? '#4fe08a' : '#ffd042';
// windows shows what each radio takes in. Those that are unlocked can be dragged.
let grips = [];
function windows(g, w) {
  grips = [];
  const ends = [-9, -9];
  for (const r of [...state.radios].filter(running).sort((a, b) => a.freq - b.freq)) {
    const f = drag?.radio === r.id ? drag.freq : r.freq, a = X(f - half(r)), b = X(f + half(r)), row = a > ends[0] ? 0 : 1, c = tint(r);
    if (b < 0 || a > w) continue;
    ends[row] = b;
    const y = TOP + 1 + row * 9, x0 = Math.max(0, a), x1 = Math.min(w, Math.max(b, a + 3)), name = `${r.label || r.name}${r.reservation ? `, reserved by ${r.reservation.who}` : ''}`;
    g.fillStyle = c; g.globalAlpha = .25; g.fillRect(x0, y, x1 - x0, 8); g.globalAlpha = 1;
    if (a >= 0) g.fillRect(a, y, 2, 8); if (b <= w) g.fillRect(b - 2, y, 2, 8);
    g.font = `700 9.5px ${SANS}`; g.textAlign = 'left';
    const words = `${name}  ${r.auto ? 'LOCKED' : state.status?.adsb.radio === r.id ? 'ADS-B' : 'UNLOCKED'}`, tw = g.measureText(words).width;
    if (x1 - x0 > tw + 12) { g.fillStyle = '#dfe9e6'; g.fillText(words, x0 + (x1 - x0 - tw) / 2, y + 7.5); }
    grips.push([x0, x1, y, y + 9, r]);
  }
}
function channels(g, y0, base) {
  const list = state.receivers.filter(r => !r.temp).sort((a, b) => a.freq - b.freq), wide = (view[1] - view[0]) / W() * 62 < 3e5;
  let right = -9;
  g.textAlign = 'left';
  for (const r of list) {
    const x = Math.round(X(r.freq)) + .5;
    if (x < 0 || x > W()) continue;
    const live = o.live?.(r.id), heard = audio.listening.has(r.id);
    if (live) { const k = g.createLinearGradient(x - 13, 0, x + 13, 0); k.addColorStop(0, '#4fe08a00'); k.addColorStop(.5, '#4fe08a70'); k.addColorStop(1, '#4fe08a00'); g.fillStyle = k; g.fillRect(x - 13, y0, 26, base - y0); }
    g.strokeStyle = live ? '#d6ffe6' : heard ? '#4fe08a' : '#5b706e'; g.lineWidth = live ? 1.6 : 1; g.beginPath(); g.moveTo(x, base); g.lineTo(x, live ? y0 : base - 10); g.stroke();
    if (live || wide) { g.font = `${live ? 700 : 400} 10.5px ${SANS}`; const t = `${mhz(r.freq)} ${r.name}`, tw = g.measureText(t).width; if (x + 4 > right) { g.fillStyle = live ? '#0b2a19e0' : '#060b0dc0'; g.fillRect(x + 3, y0 + 2, tw + 7, 14); g.fillStyle = live ? '#d6ffe6' : '#8fa3a1'; g.fillText(t, x + 6, y0 + 13); right = x + tw + 14; } }
  }
}
function plan(g, w, base) {
  g.font = `700 9.5px ${SANS}`; g.textAlign = 'center';
  for (const [a, b, name, kind] of bands) {
    const x = Math.max(0, X(a * 1e6)), e = Math.min(w, X(b * 1e6));
    if (e <= 0 || x >= w || e - x < 1) continue;
    g.fillStyle = bandColor[kind]; g.globalAlpha = .2; g.fillRect(x, base, e - x - 1, 13); g.globalAlpha = .9; g.fillRect(x, base, e - x - 1, 1.5); g.globalAlpha = 1;
    if (g.measureText(name).width < e - x - 8) { g.fillStyle = '#c4d2cf'; g.fillText(name, (x + e) / 2, base + 10.5); }
  }
}
function readout() {
  if (!cursor) { text($('bd-at'), ''); return; }
  const top = cursor[1] < TOP, hz = drag?.radio ? drag.freq : top ? lat(cursor[0]) : at(cursor[0]), known = !top && state.receivers.find(r => !r.temp && Math.abs(X(r.freq) - cursor[0]) < 5);
  let level = '';
  for (const f of feeds.values()) if (!top && f.smooth && hz > f.lo && hz < f.hi) level = `${(f.smooth[Math.floor((hz - f.lo) / (f.hi - f.lo) * f.smooth.length)] / 2 - 140).toFixed(0)} dBFS`;
  text($('bd-at'), [`${mhz(known ? known.freq : hz, 3)} MHz`, known ? known.name : bandAt(hz), drag?.radio ? 'let go to tune' : level].filter(Boolean).join('   '));
}

/* ---- pointer ---- */

export const show = v => { visible = v; follow(); };
// options: tune(hz), move(radio, hz), vfo(), selected(), live(id)
export function start(options) {
  o = options; canvas = $('band-view');
  $('bd-views').append(...views.map(v => { const b = el('button', { type: 'button', title: `${v[3]}, ${v[1] < 100 ? v[1] : Math.round(v[1])} to ${Math.round(v[2])} MHz`, onclick: () => look(v[1] * 1e6, v[2] * 1e6) }, v[0]); b.view = v; return b; }));
  $('bd-zoom').append(el('button', { type: 'button', class: 'tool', title: 'Zoom out', ariaLabel: 'Zoom out', onclick: () => zoom(1.6) }, icon('minus')), el('button', { type: 'button', class: 'tool', title: 'Zoom in', ariaLabel: 'Zoom in', onclick: () => zoom(1 / 1.6) }, icon('plus')));
  buttons();
  const pos = e => { const b = canvas.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  const grip = (x, y) => grips.find(q => x >= q[0] && x <= q[1] && y >= q[2] && y < q[3])?.[4];
  canvas.onpointerdown = e => {
    if (e.button) return;
    const [x, y] = pos(e), r = y > TOP && grip(x, y);
    canvas.setPointerCapture(e.pointerId);
    drag = { x, y, view: [...view], over: y < TOP, moved: false };
    if (r && !r.auto && state.status?.adsb.radio !== r.id) Object.assign(drag, { radio: r.id, from: r.freq, freq: r.freq, min: r.caps.min_freq, max: r.caps.max_freq });
    if (drag.over) { const c = lat(x), s = view[1] - view[0]; look(c - s / 2, c + s / 2); }
  };
  canvas.onpointermove = e => {
    const [x, y] = cursor = pos(e);
    if (!drag) { const r = y > TOP && grip(x, y); canvas.style.cursor = r ? r.auto || state.status?.adsb.radio === r.id ? 'default' : 'grab' : y < TOP ? 'ew-resize' : 'crosshair'; return; }
    if (!drag.moved && Math.abs(x - drag.x) < 4) return;
    drag.moved = true; canvas.style.cursor = 'grabbing';
    const s = drag.view[1] - drag.view[0], d = (x - drag.x) / W() * s;
    if (drag.radio) drag.freq = Math.max(drag.min, Math.min(drag.max, Math.round((drag.from + d) / 1e5) * 1e5));
    else if (drag.over) { const c = lat(Math.max(0, Math.min(W(), x))); look(c - s / 2, c + s / 2); }
    else look(drag.view[0] - d, drag.view[1] - d);
  };
  canvas.onpointerup = e => {
    const d = drag, [x, y] = pos(e); drag = null;
    if (!d) return;
    if (d.radio && d.moved) { o.move(d.radio, d.freq); return; }
    if (d.moved || d.over || y < TOP + BARS) return;
    const known = state.receivers.find(r => !r.temp && Math.abs(X(r.freq) - x) < 5);
    o.tune(known ? known.freq : Math.round(at(x)), known);
  };
  canvas.onpointercancel = () => { drag = null; };
  canvas.onpointerleave = () => { cursor = null; };
  canvas.addEventListener('wheel', e => { e.preventDefault(); const [x] = pos(e), k = e.deltaMode ? 30 : 1; if (Math.abs(e.deltaX) > Math.abs(e.deltaY) || e.shiftKey) { const d = (e.deltaX || e.deltaY) * k / W() * (view[1] - view[0]); look(view[0] + d, view[1] + d); } else zoom(2 ** (Math.max(-120, Math.min(120, e.deltaY * k)) / 240), x); }, { passive: false });
  on('radios', follow);
  requestAnimationFrame(frame);
}
