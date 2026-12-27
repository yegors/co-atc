// One position message of an aircraft taken apart: the pulses as they came
// out of the air, the bits in them, and what every group of bits says.
import { $, el, icon, sync, text, connect, wsURL, num } from './util.js';
import { state, on, choose } from './live.js';
import { center } from './scope.js';
import { colors } from './speakers.js';

const SANS = 'B612, system-ui, sans-serif', MONO = '"B612 Mono", ui-monospace, monospace';
// Groups keep their colour everywhere.
const tint = { frame: '#a9bdba', who: colors[0], what: colors[3], altitude: colors[2], position: colors[4], speed: colors[1], check: '#7f9392', spare: '#33464c' };
const STAY = 7000, SWEEP = 1300, LEAD = 5;
const still = matchMedia('(prefers-reduced-motion: reduce)');
let active = false, sock = null, only = '', cur = null, next = null, since = 0, held = false, hot = -1, cards = [], past = [], seen = 0;

function open() {
  sock?.close();
  sock = active ? connect(wsURL(`/api/decode?kind=adsb${only ? '&hex=' + only : ''}`), { message: b => { const m = JSON.parse(b); if (m.wave) arrive(m); } }) : null;
}
const wave = s => { const b = atob(s), o = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) o[i] = b.charCodeAt(i); return o; };
function arrive(m) {
  m.w = typeof m.wave === 'string' ? wave(m.wave) : m.wave; seen++;
  past.unshift(m); past.length = Math.min(past.length, 40);
  // Long messages have more to tell.
  if (!next || m.parts.length >= next.parts.length || m.topic !== cur?.topic) next = m;
  if (!cur && (m.parts.length > 6 || seen > 60)) advance();
  drawPast();
}
function advance(m = next) {
  if (!m) return;
  cur = m; if (m === next) next = null;
  since = performance.now(); hot = -1;
  build();
}
const who = m => m.callsign || state.aircraft.get(m.hex.toLowerCase())?.reg || state.aircraft.get(m.hex)?.reg || m.hex;
const plane = m => state.aircraft.get(m.hex) || state.aircraft.get(m.hex.toLowerCase());

function build() {
  const m = cur;
  text($('ps-who'), who(m)); text($('ps-says'), `“${m.says}”`);
  text($('ps-what'), [m.topic, m.type, `${m.data.length * 4} bits in ${m.data.length / 2 * 8} millionths of a second`].filter(Boolean).join(', '));
  $('ps-map').hidden = !plane(m);
  // Letters of a name become one card, empty parts none.
  cards = [];
  for (const p of m.parts) {
    const l = cards[cards.length - 1];
    if (p.group === 'spare') continue;
    if (/^Letter \d/.test(p.name)) { const c = p.value === 'blank' ? '' : p.value; if (l?.letters) { l.value += c; l.to = p.from + p.bits; continue; } cards.push({ ...p, letters: true, name: 'Name of the flight', value: c, plain: 'Eight letters of six bits each, typed in by the crew before departure.', to: p.from + p.bits }); continue; }
    cards.push({ ...p, to: p.from + p.bits });
  }
  $('ps-cards').replaceChildren(...cards.map((c, i) => {
    const n = el('li', { tabIndex: 0, style: `--c:${tint[c.group]}` }, el('small', {}, c.name), el('b', {}, c.value || 'not given'), el('p', {}, c.plain));
    n.onpointerenter = n.onfocus = () => { hot = i; }; n.onpointerleave = n.onblur = () => { hot = -1; };
    return n;
  }));
}

// a curve through the samples; straight lines would look like teeth
const smooth = (a, b, c, d, f) => b + .5 * f * (c - a + f * (2 * a - 5 * b + 4 * c - d + f * (3 * (b - c) + d - a)));
let last = 0;
function frame(now) {
  requestAnimationFrame(frame);
  if (!active || document.hidden || now - last < (still.matches ? 200 : 28)) return;
  last = now;
  if (cur && !held && hot < 0 && next && now - since > STAY) advance();
  draw(now);
}
function draw(now) {
  const c = $('ps-wave'), d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight;
  if (!w) return;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  $('ps-none').hidden = !!cur;
  if (!cur) return;
  // Layout: pulses, bits below them, then lines to the cards.
  const bits = cur.data.length * 4, pad = 18, us = 8 + bits, X = u => pad + (u + 1) / (us + 2) * (w - 2 * pad), tall = Math.min(150, h * .5), mid = 14 + tall / 2, row = 24 + tall;
  const go = still.matches ? 1 : Math.min(1, (now - since) / SWEEP), edge = X(-1 + go * (us + 2)), groupAt = [];
  for (const p of cur.parts) for (let k = 0; k < p.bits; k++) groupAt[p.from + k] = p;
  const lit = hot >= 0 ? cards[hot] : null, on = b => !lit || b >= lit.from && b < lit.to;
  // the first eight microseconds are the call for attention
  g.fillStyle = '#ffffff08'; g.fillRect(X(0), 10, X(8) - X(0), tall + 8);
  const wv = cur.w, per = 2.4;
  let prev = -1;
  for (let x = Math.floor(X(-1)); x < Math.min(edge, X(us + .6)); x += 1) {
    const u = (x - pad) / (w - 2 * pad) * (us + 2) - 1, at = LEAD + u * per, i = Math.floor(at), f = at - i, a = Math.max(0, smooth(wv[i - 1] || 0, wv[i] || 0, wv[i + 1] || 0, wv[i + 2] || 0, f)) / 255 * (tall / 2);
    const bit = Math.floor(u - 8), p = u >= 8 ? groupAt[bit] : null, col = u < 8 ? '#e4edeb' : tint[p?.group] || '#33464c';
    if (col !== prev) { g.fillStyle = col; prev = col; }
    g.globalAlpha = u < 8 ? (lit ? .25 : .9) : on(bit) ? .95 : .16;
    g.fillRect(x, mid - Math.max(.6, a), 1.05, Math.max(1.2, a * 2));
  }
  g.globalAlpha = 1;
  if (go < 1) { const s = g.createLinearGradient(edge - 90, 0, edge, 0); s.addColorStop(0, '#fff0'); s.addColorStop(1, '#ffffff30'); g.fillStyle = s; g.fillRect(edge - 90, 6, 90, row + 8); g.fillStyle = '#fff'; g.fillRect(edge, 6, 1.5, row + 8); }
  // the bits, read from the pulses: first half or second half
  const cell = X(9) - X(8), size = Math.min(12, cell * 1.5);
  g.textAlign = 'center'; g.font = `${size}px ${MONO}`;
  for (let b = 0; b < bits; b++) {
    const x = X(8 + b + .5); if (x > edge) break;
    const v = parseInt(cur.data[b >> 2], 16) >> (3 - (b & 3)) & 1, p = groupAt[b];
    g.globalAlpha = on(b) ? 1 : .2; g.fillStyle = p?.group === 'spare' ? '#5b706e' : tint[p?.group];
    if (size >= 7) g.fillText(v, x, row + 9); else { g.fillRect(x - cell * .35, row + (v ? 0 : 5), cell * .7, v ? 9 : 4); }
  }
  g.globalAlpha = 1; g.font = `11px ${SANS}`; g.fillStyle = '#a3b5b3';
  if (X(8) - X(0) > 50) g.fillText('“Listen!”', X(4), row + 9);
  // from the bits to their meaning
  const box = c.getBoundingClientRect(), nodes = $('ps-cards').children;
  cards.forEach((k, i) => {
    const a = X(8 + k.from) + 1, b = X(8 + k.to) - 1, n = nodes[i]; if (!n) return;
    const shown = b <= edge; n.classList.toggle('in', shown); n.classList.toggle('dim', !!lit && lit !== k);
    if (!shown) return;
    const r = n.getBoundingClientRect(), x1 = r.left - box.left + 14, x2 = r.right - box.left - 14, y1 = row + 16, y2 = h, my = (y1 + y2) / 2;
    g.fillStyle = tint[k.group]; g.fillRect(a, y1, b - a, 2);
    if (r.top - box.bottom > 24) return; // a second row of cards has no line
    const f = g.createLinearGradient(0, y1, 0, y2); f.addColorStop(0, tint[k.group]); f.addColorStop(1, tint[k.group] + '30');
    g.globalAlpha = lit ? lit === k ? .6 : .05 : .22; g.fillStyle = f;
    g.beginPath(); g.moveTo(a, y1 + 2); g.bezierCurveTo(a, my, x1, my, x1, y2); g.lineTo(x2, y2); g.bezierCurveTo(x2, my, b, my, b, y1 + 2); g.fill(); g.globalAlpha = 1;
  });
}

function drawPast() {
  if (!active) return;
  sync($('ps-past'), past.slice(0, 14), m => m.time + m.data, m => { const b = el('button', { type: 'button', onclick: () => { hold(true); advance(m); } }, el('b'), el('span')); return el('li', {}, b); }, (n, m) => { const [b, s] = n.firstChild.children; text(b, who(m)); text(s, m.topic); n.classList.toggle('on', m === cur); });
}
function hold(v) { held = v; const b = $('ps-hold'); b.replaceChildren(icon(v ? 'play' : 'pause'), el('span', {}, v ? 'Continue' : 'Hold')); b.setAttribute('aria-pressed', v); }
function facts() {
  if (!active || !state.status) return;
  const a = state.status.adsb;
  const list = [[num(a.rate), 'messages every second', 'Every one is checked: a message with a wrong bit is repaired or thrown away.'], [String(state.status.positions), 'aircraft on the map', ''], [`${Math.round(state.status.range_nm)} nm`, 'to the farthest one', `${Math.round(state.status.range_nm * 1.852)} km. These signals travel in straight lines, so the horizon and the height of the antenna set the limit.`], [`${Math.round(a.repaired * 100)}%`, 'needed a repair', 'The checksum tells which bit was damaged, so one or two can be put right.'], [`${Math.round(a.strong * 1000) / 10}%`, 'were almost too strong', 'Above 5% the gain should be lower: near aircraft would drown far ones.']];
  sync($('ps-facts'), a.radio ? list : [], f => f[1], () => el('li', {}, el('b'), el('span')), (n, f) => { text(n.children[0], f[0]); text(n.children[1], f[1]); if (f[2]) n.dataset.tip = f[2]; });
  text($('ps-none'), a.radio ? 'Waiting for the next message…' : 'No radio listens on 1090 MHz, so there are no messages to show.');
}

// look shows the messages of one aircraft, or of all if hex is empty.
export function look(hex) {
  only = hex || ''; cur = next = null; past = [];
  $('ps-cards').replaceChildren(); text($('ps-who'), ''); text($('ps-says'), ''); text($('ps-what'), '');
  const a = hex && state.aircraft.get(hex);
  $('ps-all').hidden = !only; text($('ps-all'), `Only ${a?.callsign || a?.reg || hex}. Show all`);
  hold(false); drawPast(); if (active) open();
}
export function show(on) { if (on === active) return; active = on; open(); if (on) { facts(); drawPast(); } }
export function start() {
  hold(false);
  $('ps-hold').onclick = () => hold(!held);
  $('ps-next').prepend(icon('next')); $('ps-next').onclick = () => { if (next) advance(); else if (past.length) advance(past[(past.indexOf(cur) + 1) % past.length]); };
  $('ps-only').onclick = () => cur && look(plane(cur)?.hex || cur.hex);
  $('ps-map').onclick = () => { const a = plane(cur); if (a) { location.hash = 'airspace'; choose(a.hex); setTimeout(() => center(a), 50); } };
  $('ps-all').onclick = () => look('');
  on('status', facts);
  requestAnimationFrame(frame);
}
