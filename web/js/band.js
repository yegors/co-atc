// The frequency bar: where every radio is, from 1.8 MHz to 6 GHz in one line.
// The scale is stretched where there is something to hear. Band names lead to
// the band, a window belongs to a radio, anything else tunes there.
import { $, el, connect, wsURL, mhz, text, frames, level } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';
import { bandAt, bandColor, fit } from './waterfall.js';

const MONO = '"B612 Mono", ui-monospace, monospace', SANS = 'B612, system-ui, sans-serif', FOOT = 16;
// Low and high MHz, share of the width, name, kind, what is there, where to start.
export const segments = [
  [1.8, 30, 6, 'HF', 'air', 'HF: oceanic control, shortwave, amateur', 8.891], [30, 87.5, 3, '', 'other', '30 to 87.5 MHz', 50], [87.5, 108, 11, 'FM', 'cast', 'FM broadcast', 98.1],
  [108, 117.975, 9, 'VOR / ILS', 'nav', 'Navigation aids', 112.15], [117.975, 136.5, 24, 'AIRBAND', 'air', 'Aircraft voice', 125], [136.5, 137.1, 6, 'VDL2', 'data', 'Aircraft data link, VDL mode 2', 136.8],
  [137.1, 156, 5, '2 m', 'ham', 'Weather satellites, 2 m amateur', 146.52], [156, 163, 7, 'MARINE / WX', 'other', 'Marine VHF and weather radio', 162.4], [163, 225, 3, 'TV', 'cast', 'VHF television', 174], [225, 400, 9, 'MIL UHF', 'air', 'Military aircraft voice', 243],
  [400, 960, 7, 'UHF', 'other', '70 cm amateur, handhelds, television, cellular', 446], [960, 1087, 4, 'DME', 'nav', 'DME, TACAN, UAT', 978], [1087, 1093, 7, 'ADS-B', 'data', 'Mode S and ADS-B on 1090 MHz', 1090], [1093, 1215, 2, '', 'nav', 'DME', 1100], [1215, 1525, 2, '', 'other', 'GPS L2, radar', 1300],
  [1525, 1660, 7, 'SATELLITES', 'data', 'Inmarsat, GPS and Iridium', 1545.7], [1660, 6000, 4, '1.7 – 6 GHz', 'other', 'Cellular, Wi-Fi, radar', 2450],
];
const total = segments.reduce((n, s) => n + s[2], 0);
{ let at = 0; for (const s of segments) { s.at = at / total; s.share = s[2] / total; at += s[2]; } }
export const segmentAt = hz => segments.find(s => hz < s[1] * 1e6) || segments.at(-1);
const place = hz => { const s = segmentAt(hz); return s.at + Math.max(0, (hz / 1e6 - s[0]) / (s[1] - s[0])) * s.share; };
const inverse = p => { const s = segments.findLast(q => p >= q.at) || segments[0]; return (s[0] + Math.min(1, (p - s.at) / s.share) * (s[1] - s[0])) * 1e6; };

const feeds = new Map(); // radio → { sock, smooth, floor, center, rate }
let canvas, visible = false, o = {}, cursor = null, drag = null, boxes = [];
const running = r => r.health.state === 'running';
const half = r => r.rate / 2;
export const colorOf = r => r.reservation ? '#ffb02e' : state.status?.adsb.radio === r.id ? '#5fe3f5' : r.auto ? '#4fe08a' : '#b9b4dc';

function follow() {
  const want = visible ? state.radios.filter(running).map(r => r.id) : [];
  for (const [id, f] of feeds) if (!want.includes(id)) { f.sock.close(); feeds.delete(id); }
  for (const id of want) if (!feeds.has(id)) { const f = {}; feeds.set(id, f); f.sock = connect(wsURL(`/api/radios/${id}/spectrum?bins=0`), { message: b => take(f, b) }); }
}
function take(f, buf) { // only the coarse picture of the whole window
  const v = new DataView(buf), all = new Uint8Array(buf, 36 + v.getUint32(32, true), 512), center = v.getFloat64(16, true);
  if (!f.smooth || f.center !== center) f.smooth = Float32Array.from(all);
  f.at = performance.now(); f.center = center; f.rate = v.getFloat64(24, true);
  for (let i = 0; i < 512; i++) f.smooth[i] += (all[i] - f.smooth[i]) * (all[i] > f.smooth[i] ? .6 : .15);
  const base = level(all, 170);
  f.floor = f.floor === undefined || Math.abs(f.floor - base) > 30 ? base : f.floor + (base - f.floor) * .08;
}

/* ---- drawing ---- */

const nice = (span, room) => { for (let s = .1; ; s *= 10) for (const k of [1, 2, 2.5, 5]) if (span / (s * k) <= room) return s * k; };
// layout gives each radio a box, in a second or third lane if they overlap.
function layout(w, h) {
  const ends = [];
  boxes = state.radios.map((r, i) => ({ r, n: i + 1 })).filter(b => running(b.r)).sort((a, b) => a.r.freq - b.r.freq).map(b => {
    const f = drag?.radio === b.r.id ? drag.freq : b.r.freq;
    let a = place(f - half(b.r)) * w, e = place(f + half(b.r)) * w;
    if (e - a < 22) { const m = Math.max(11, Math.min(w - 11, (a + e) / 2)); a = m - 11; e = m + 11; }
    let lane = ends.findIndex(x => x < a - 1); if (lane < 0) lane = ends.length;
    ends[lane] = e;
    return { ...b, f, a, e, lane };
  });
  const tall = (h - FOOT) / Math.max(1, ends.length);
  for (const b of boxes) { b.y = b.lane * tall + 1; b.h = tall - 3; }
}
function frame() {
  if (!canvas.clientWidth) return;
  const [g, w, h] = fit(canvas), base = h - FOOT, X = hz => place(hz) * w;
  g.fillStyle = '#060b0d'; g.fillRect(0, 0, w, h);
  let right = -9;
  for (const s of segments) {
    const a = s.at * w, sw = s.share * w;
    g.fillStyle = bandColor[s[4]]; g.globalAlpha = .07; g.fillRect(a, 0, sw - 1, base); g.globalAlpha = .7; g.fillRect(a, base, sw - 1, 2); g.globalAlpha = 1;
    g.font = `10px ${MONO}`; g.textAlign = 'center';
    const st = nice(s[1] - s[0], sw / 46);
    for (let k = Math.ceil(s[0] / st - 1e-6) * st; k < s[1]; k += st) { const x = X(k * 1e6), t = k >= 1000 && s[3] !== 'ADS-B' ? `${+(k / 1000).toFixed(2)}G` : String(+k.toFixed(1)), tw = t.length * 6; g.fillStyle = '#17242a'; g.fillRect(Math.round(x), 0, 1, base); if (x - tw / 2 > right + 6 && x + tw / 2 < w) { g.fillStyle = '#8fa3a1'; g.fillText(t, x, h - 2.5); right = x + tw / 2; } }
  }
  layout(w, h);
  const chosen = o.selected?.();
  for (const b of boxes) window_(g, b, b.r.id === chosen);
  // saved channels: a tick each, bright while somebody speaks
  for (const r of state.receivers) {
    if (r.temp) continue;
    const x = Math.round(X(r.freq)), live = o.live?.(r.id);
    if (live) { const k = g.createLinearGradient(x - 9, 0, x + 9, 0); k.addColorStop(0, '#4fe08a00'); k.addColorStop(.5, '#4fe08a80'); k.addColorStop(1, '#4fe08a00'); g.fillStyle = k; g.fillRect(x - 9, 0, 18, base); }
    g.fillStyle = live ? '#d6ffe6' : audio.listening.has(r.id) ? '#4fe08a' : '#4b5e60'; g.fillRect(x, live ? 0 : base - 5, 1, live ? base : 5);
  }
  const v = o.vfo?.(), sel = boxes.find(b => b.r.id === chosen);
  if (v) { const x = Math.round(X(v)); g.fillStyle = '#ffd042'; g.fillRect(x, sel ? sel.y : 0, 1.5, sel ? sel.h : base); g.beginPath(); g.moveTo(x - 4, base); g.lineTo(x + 5.5, base); g.lineTo(x + .7, base - 6); g.fill(); }
  if (cursor && !drag) { g.fillStyle = '#e9f1ef66'; g.fillRect(Math.round(cursor[0]), 0, 1, base); }
  readout(w);
}
// outline makes a path of what a radio receives across its window, if that is fresh.
export function outline(g, r, a, y, w, h) {
  const f = feeds.get(r.id);
  if (!f?.smooth || performance.now() - f.at > 2000) return false; // nothing old is drawn
  let top = 0; for (const v of f.smooth) if (v > top) top = v;
  const want = Math.max(30, (top - f.floor) / 2 + 4); f.tall = f.tall ? f.tall + (want - f.tall) * .05 : want;
  g.beginPath(); g.moveTo(a, y + h);
  for (let x = 0; x <= w; x++) { const i0 = Math.min(511, Math.floor(x / w * 512)), i1 = Math.max(i0 + 1, Math.ceil((x + 1) / w * 512)); let m = 0; for (let i = i0; i < Math.min(512, i1); i++) m = Math.max(m, f.smooth[i]); g.lineTo(a + x, y + h - Math.max(0, Math.min(1, (m - f.floor + 4) / 2 / f.tall)) * (h - 3)); }
  g.lineTo(a + w, y + h); g.closePath();
  return true;
}
function window_(g, b, chosen) {
  const { r, a, e, y, h } = b, c = colorOf(r), w = e - a;
  g.fillStyle = chosen ? '#12201f' : '#0b1417'; g.fillRect(a, y, w, h);
  if (outline(g, r, a, y, w, h)) { g.fillStyle = c; g.globalAlpha = chosen ? .42 : .2; g.fill(); g.globalAlpha = 1; }
  g.strokeStyle = c; g.lineWidth = chosen ? 2 : 1; g.globalAlpha = chosen ? 1 : .6; g.strokeRect(a + .5, y + .5, w - 1, h - 1); g.globalAlpha = 1;
  const name = r.label || r.name, y2 = y + 2;
  g.fillStyle = c; g.fillRect(a + 2, y2, 14, Math.min(14, h - 4)); g.fillStyle = '#04100a'; g.font = `700 11px ${SANS}`; g.textAlign = 'center'; g.fillText(b.n, a + 9, y2 + 11);
  g.textAlign = 'left'; g.font = `${chosen ? 700 : 400} 11px ${SANS}`; const tw = g.measureText(name).width;
  if (tw + 26 < w) { g.fillStyle = '#060b0db0'; g.fillRect(a + 18, y2, tw + 6, 14); g.fillStyle = chosen ? '#fff' : '#c4d2cf'; g.fillText(name, a + 21, y2 + 11); }
}
function near(x, w) { return state.receivers.filter(r => !r.temp && Math.abs(place(r.freq) * w - x) < 4).sort((a, b) => Math.abs(place(a.freq) * w - x) - Math.abs(place(b.freq) * w - x))[0]; }
function readout(w) {
  if (!cursor) { text($('bd-at'), ''); return; }
  const at = $('bd-at'), far = cursor[0] > w / 2; // beside the pointer, on the side with more room
  at.style.left = far ? '' : `${cursor[0] + 12}px`; at.style.right = far ? `${w - cursor[0] + 12}px` : '';
  const b = over(...cursor), k = near(cursor[0], w), hz = drag?.radio ? drag.freq : k ? k.freq : inverse(cursor[0] / w);
  text($('bd-at'), drag?.radio ? `Let go to tune radio ${b?.n ?? ''} to ${mhz(hz, 1)} MHz` : [`${mhz(hz, k ? 3 : 1)} MHz`, k ? k.name : bandAt(hz) || segmentAt(hz)[5], b ? `${b.n} ${b.r.label || b.r.name}` : 'no radio here, click to tune one'].join('   '));
}
const over = (x, y) => boxes.filter(b => x >= b.a && x <= b.e && y >= b.y && y <= b.y + b.h).at(-1);

/* ---- pointer ---- */

export const show = v => { visible = v; follow(); };
export function marks(name) { for (const b of $('bd-names').children) b.setAttribute('aria-pressed', b.dataset.k === name); }
// options: band(segment), radio(id), tune(hz), move(radio, hz), vfo(), selected(), live(id)
export function start(options) {
  o = options; canvas = $('band-view');
  $('bd-names').append(...segments.map(s => el('button', { type: 'button', 'data-k': s[3], title: `${s[5]}, ${s[0]} to ${s[1]} MHz`, ariaLabel: s[5], style: `left:${s.at * 100}%;width:${s.share * 100}%`, onclick: () => o.band(s) }, s[3])));
  // Half a name is worse than none; the title still has it.
  const words = document.createRange(), names = $('bd-names');
  const tight = () => { for (const b of names.children) { words.selectNodeContents(b); b.classList.toggle('tight', words.getBoundingClientRect().width > b.clientWidth); } };
  new ResizeObserver(tight).observe(names); document.fonts.addEventListener('loadingdone', tight);
  const pos = e => { const b = canvas.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; }, W = () => canvas.clientWidth;
  const loose = r => !r.auto && !r.reservation && state.status?.adsb.radio !== r.id;
  canvas.onpointerdown = e => {
    if (e.button) return;
    const [x, y] = cursor = pos(e), b = over(x, y);
    canvas.setPointerCapture(e.pointerId);
    drag = { x, box: b };
  };
  canvas.onpointermove = e => {
    const [x, y] = cursor = pos(e), b = over(x, y);
    if (!drag) { canvas.style.cursor = b ? b.r.id === o.selected() ? loose(b.r) ? 'grab' : 'crosshair' : 'pointer' : 'crosshair'; return; }
    if (!drag.moved && Math.abs(x - drag.x) < 5) return;
    drag.moved = true;
    const r = drag.box?.r;
    if (!r || !loose(r)) return;
    if (!drag.radio) Object.assign(drag, { radio: r.id, from: place(r.freq) });
    canvas.style.cursor = 'grabbing';
    drag.freq = Math.max(r.caps.min_freq, Math.min(r.caps.max_freq, Math.round(inverse(Math.max(0, Math.min(1, drag.from + (x - drag.x) / W()))) / 1e5) * 1e5));
  };
  canvas.onpointerup = e => {
    const d = drag, [x] = pos(e); drag = null;
    if (!d) return;
    if (d.radio) { o.move(d.radio, d.freq); return; }
    if (d.moved) return;
    if (d.box && d.box.r.id !== o.selected()) { o.radio(d.box.r.id); return; }
    o.tune(near(x, W())?.freq || inverse(x / W()));
  };
  canvas.onpointercancel = () => { drag = null; };
  canvas.onpointerleave = () => { cursor = null; };
  on('radios', follow);
  const wake = frames(100, () => visible, frame);
  for (const k of ['pointermove', 'pointerleave', 'pointerup']) canvas.addEventListener(k, wake);
}
