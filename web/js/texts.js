// Text messages between aircraft and the ground: the newest one with the
// signal it was made of, and all recent ones.
import { $, el, sync, text, clock, mhz, store, api } from './util.js';
import { state, on, choose } from './live.js';
import { center } from './scope.js';
import { clarity } from './tip.js';
import { running, covers } from './radios.js';

const MONO = '"B612 Mono", ui-monospace, monospace', SANS = 'B612, system-ui, sans-serif';
const list = []; // newest first
let active = false, cur = null, since = 0, pinned = false, quiet = store('texts-quiet') ?? true, find = '';
const still = matchMedia('(prefers-reduced-motion: reduce)');
const heard = new Map(), flash = new Map();
export const messages = hex => list.flatMap(b => b.texts.filter(t => t.hex && t.hex.toLowerCase() === hex.toLowerCase() && t.kind === 'text').map(t => ({ ...t, time: b.time, freq: b.freq })));

const plane = t => t.hex && (state.aircraft.get(t.hex) || state.aircraft.get(t.hex.toLowerCase()));
const who = t => plane(t)?.callsign || t.callsign || t.flight || t.reg || (t.hex ? t.hex : 'Ground station');
const best = b => b.texts.find(t => t.kind === 'text') || b.texts[0];

function add(b, old) {
  if (list.some(x => x.id === b.id && x.time === b.time)) return;
  if (old) list.push(b); else list.unshift(b);
  if (list.length > 600) list.length = 600;
  if (old) return;
  heard.set(b.freq, (heard.get(b.freq) || 0) + 1); flash.set(b.freq, performance.now());
  const t = best(b), better = t && (t.kind === 'text' || !cur || best(cur)?.kind !== 'text' || performance.now() - since > 15000);
  if (active && !pinned && better && performance.now() - since > 2500) { cur = b; since = performance.now(); drawHero(); }
  if (active) drawList();
}
async function load() {
  try {
    const d = await (await fetch('/api/datalink?limit=400')).json();
    list.length = 0;
    for (const b of d.list) add(b, true);
    heard.clear(); for (const c of d.channels) heard.set(c.freq, c.heard);
    channels = d.channels; enabled = d.enabled;
    if (!cur) { cur = list.find(b => best(b)?.kind === 'text') || list.find(b => b.texts.length) || null; since = performance.now(); }
    if (active) { drawHero(); drawList(); }
  } catch { /* the next connection tries again */ }
}
let channels = [], enabled = true;
const reached = c => state.radios.some(r => running(r) && covers(r, c.freq, 14000));

function drawHero() {
  const b = cur, t = b && best(b);
  $('tx-hero').classList.toggle('empty', !t);
  if (!t) { text($('tx-title'), 'Waiting for a message'); text($('tx-about'), ''); $('tx-text').replaceChildren(); text($('tx-signal'), ''); return; }
  const a = plane(t), air = who(t);
  text($('tx-title'), t.title); text($('tx-from'), t.down ? air : 'The ground'); text($('tx-to'), t.down ? 'the ground' : air);
  $('tx-hero').classList.toggle('up', !t.down);
  text($('tx-about'), [t.reg && t.reg !== air && `Aircraft ${t.reg}`, a?.type_name, a?.airline].filter(Boolean).join(', '));
  $('tx-map').hidden = !a;
  text($('tx-signal'), `${clarity(b.snr)}, ${Math.round(b.snr)} dB. ${b.length.toFixed(0)} milliseconds on ${mhz(b.freq)} MHz${b.fixed ? `, ${b.fixed} damaged letter${b.fixed > 1 ? 's' : ''} repaired` : ', nothing damaged'}`);
  $('tx-text').replaceChildren(el('span', {}, t.text || (t.kind === 'ack' ? 'No words: this only confirms that a message arrived.' : 'No readable text in this one.')));
  $('tx-text').classList.toggle('none', !t.text);
}
let last = 0;
function frame(now) {
  requestAnimationFrame(frame);
  if (!active || document.hidden || now - last < (still.matches ? 200 : 30)) return;
  last = now; stars(now); meters(now);
}
function fit(c) {
  const d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  return [g, w, h];
}
const points = b => { if (b.p) return b.p; return b.p = Array.isArray(b.symbols) ? b.symbols : []; };
// stars draws every symbol where the wave pointed. A slow sweep repeats the
// transmission a thousand times slower than it was.
function stars(now) {
  const [g, w, h] = fit($('tx-stars')), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 30;
  for (let k = 0; k < 8; k++) {
    const a = k * Math.PI / 4, x = cx + Math.cos(a) * R, y = cy - Math.sin(a) * R;
    g.strokeStyle = '#24353b'; g.lineWidth = 1; g.beginPath(); g.moveTo(cx + Math.cos(a) * 16, cy - Math.sin(a) * 16); g.lineTo(cx + Math.cos(a) * (R - 12), cy - Math.sin(a) * (R - 12)); g.stroke();
    g.beginPath(); g.arc(x, y, 12, 0, 7); g.stroke();
  }
  g.strokeStyle = '#17242a'; g.beginPath(); g.arc(cx, cy, R, 0, 7); g.stroke();
  if (!cur) return;
  const p = points(cur), n = p.length / 2, head = still.matches ? n : (now - since) / 14, all = head > n;
  const at = i => [cx + p[2 * i] / 100 * R, cy - p[2 * i + 1] / 100 * R], loop = all ? (now / 60) % n : head;
  g.fillStyle = '#5fe3f5';
  for (let i = 0; i < Math.min(n, head); i++) { const [x, y] = at(i); g.globalAlpha = .5; g.beginPath(); g.arc(x, y, 1.7, 0, 7); g.fill(); }
  g.globalAlpha = 1;
  if (!still.matches && n > 2) { // the path of the wave
    const e = Math.floor(loop);
    for (let k = 0; k < 9; k++) { const i = e - k; if (i < 1 || i >= n) continue; const [x1, y1] = at(i - 1), [x2, y2] = at(i); g.strokeStyle = '#5fe3f5'; g.globalAlpha = (1 - k / 9) * .7; g.lineWidth = 1.4; g.beginPath(); g.moveTo(x1, y1); g.quadraticCurveTo(cx + (x1 + x2 - 2 * cx) * .28, cy + (y1 + y2 - 2 * cy) * .28, x2, y2); g.stroke(); }
    if (e < n && e >= 0) { const [x, y] = at(e); g.globalAlpha = 1; g.shadowColor = '#5fe3f5'; g.shadowBlur = 14; g.fillStyle = '#eafcff'; g.beginPath(); g.arc(x, y, 4, 0, 7); g.fill(); g.shadowBlur = 0; }
  }
  g.globalAlpha = 1;
}
function meters(now) {
  const [g, w, h] = fit($('tx-channels')), list = channels.length ? channels : [], top = Math.max(1, ...heard.values()), one = w / Math.max(1, list.length);
  list.forEach((c, i) => {
    const x = i * one + one / 2, n = heard.get(c.freq) || 0, tall = n ? 4 + Math.sqrt(n / top) * (h - 52) : 2, age = (now - (flash.get(c.freq) ?? -1e9)) / 1200;
    g.fillStyle = reached(c) ? '#2d7f8c' : '#24353b'; g.beginPath(); g.roundRect(x - Math.min(9, one * .3), h - 20 - tall, Math.min(18, one * .6), tall, [3, 3, 0, 0]); g.fill();
    if (age < 1) { g.globalAlpha = 1 - age; g.fillStyle = '#bdf5ff'; g.fill(); g.globalAlpha = 1; }
    g.textAlign = 'center'; g.font = `10.5px ${MONO}`; g.fillStyle = '#7f9392'; if (one > 32 || i % 2 === 1) g.fillText((c.freq / 1e6).toFixed(3).slice(3), x, h - 6);
    if (n && one > 26) { g.fillStyle = '#a3b5b3'; g.font = `10.5px ${SANS}`; g.fillText(n, x, h - 25 - tall); }
  });
}
function drawList() {
  const rows = [];
  for (const b of list) { for (const [i, t] of b.texts.entries()) { if (quiet && t.kind !== 'text') continue; if (find && !`${who(t)} ${t.reg} ${t.flight} ${t.title} ${t.text}`.toLowerCase().includes(find)) continue; rows.push({ k: `${b.time}${b.id}-${i}`, b, t }); } if (rows.length >= 120) break; }
  $('tx-none').hidden = rows.length > 0;
  const reach = channels.some(reached);
  text($('tx-none'), find ? 'Nothing matches.' : !enabled ? 'Reading aircraft texts is switched off.' : !reach ? 'No radio reaches 136.9 MHz at the moment. Radios on autopilot come here when they can be spared.' : 'Nothing yet. A few messages arrive every minute when aircraft are around.');
  sync($('tx-list'), rows, r => r.k, r => {
    const n = el('li', {}, el('time', {}, clock(r.b.time)), el('button', { type: 'button', class: 'who' }), el('div', {}, el('b'), el('p')), el('small'));
    n.children[1].onclick = e => { e.stopPropagation(); go(r.t); };
    n.onclick = () => { pinned = true; cur = r.b; since = performance.now(); drawHero(); drawList(); };
    return n;
  }, (n, r) => {
    n.classList.toggle('on', r.b === cur); text(n.children[1], who(r.t)); n.children[1].disabled = !plane(r.t); n.children[1].title = plane(r.t) ? 'Show on the map' : '';
    text(n.children[2].children[0], `${r.t.down ? '' : 'To the aircraft: '}${r.t.title}`); text(n.children[2].children[1], r.t.text || ''); n.children[2].children[1].hidden = !r.t.text;
    text(n.children[3], `${Math.round(r.b.snr)} dB`);
  });
  $('tx-live').hidden = !pinned;
}
function go(t) { const a = plane(t); if (a) { location.hash = 'airspace'; choose(a.hex); setTimeout(() => center(a), 50); } }

export function show(on) { active = on; if (on) { load(); drawHero(); drawList(); } }
export function start() {
  on('online', () => state.online && load());
  on('datalink', b => add(b));
  on('settings', s => { enabled = s.datalink?.enabled ?? true; $('tx-on').checked = enabled; if (active) drawList(); });
  $('tx-on').onchange = e => api('PATCH', '/settings/datalink', { enabled: e.target.checked }).then(load);
  $('tx-quiet').checked = !quiet; $('tx-quiet').onchange = e => { quiet = !e.target.checked; store('texts-quiet', quiet); drawList(); };
  $('tx-find').oninput = e => { find = e.target.value.trim().toLowerCase(); drawList(); };
  $('tx-live').onclick = () => { pinned = false; cur = list.find(b => best(b)?.kind === 'text') || cur; since = performance.now(); drawHero(); drawList(); };
  $('tx-map').onclick = () => cur && go(best(cur));
  requestAnimationFrame(frame);
}
