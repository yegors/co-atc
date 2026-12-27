// The airband console: one row of fixed height for every saved channel, with
// its last minutes, and the details of the selected one on the right.
import { $, el, icon, sync, text, api, mhz, ago, store } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import { speaker, match } from './speakers.js';
import { readability } from './tip.js';
import { fit } from './waterfall.js';
import { edit, tuneTo, title, saved } from './radios.js';

const MONO = '"B612 Mono", ui-monospace, monospace', ROW = 34, NOW = 34;
const live = new Map(); // receiver → { since, at, shape, snr, offset, antennas, end }
let active = false, span = store('river') || 180, spots = [], hover = null, chosen = store('channel');

/* ---- who is transmitting ---- */

// Ten times a second the server names the open channels. When it stops
// naming one, or stops talking altogether, that transmission is over.
function levels(list) {
  const t = realNow(), here = performance.now();
  for (const v of list) {
    let s = live.get(v.id);
    if (!s || s.end) live.set(v.id, s = { since: t, shape: [], snr: 0 });
    s.shape.push(v.loud); s.at = t; s.seen = here; s.offset = v.offset;
    s.snr = Math.max(v.snr, s.snr - .15); // follows rises at once and falls slowly
    if (v.snr >= s.snr - 3 || !s.antennas?.length) s.antennas = v.antennas || [];
  }
}
function prune() {
  const here = performance.now();
  for (const [id, s] of live) {
    if (!s.end && here - s.seen > 450) s.end = s.at + .1;
    // The finished transmission arrives from the server a moment later and takes over.
    else if (s.end && here - s.seen > 4000) live.delete(id);
  }
}
export const choose = id => pick(id);
export const onAir = id => { const s = live.get(id); return s && !s.end ? s : null; };

/* ---- rows ---- */

const lastHeard = r => r.last_heard ? seconds(r.last_heard) : Math.max(0, ...[...said.values()].filter(t => t.receiver === r.id).map(t => seconds(t.at) + t.seconds));
const list = () => [...saved()].sort((a, b) => a.freq - b.freq);
const pick = id => { chosen = id; store('channel', id); drawRows(); drawPanel(); };

function row() {
  const n = el('li', {}, el('button', { type: 'button', class: 'ear' }), el('button', { type: 'button', class: 'pick' }, el('b', { class: 'cf' }), el('span', { class: 'cn' }), el('small', { class: 'cg' }), el('i', { class: 'lvl' }), el('span', { class: 'db' }), el('span', { class: 'st' })));
  n.children[0].onclick = () => audio.set(+n.dataset.key, !audio.listening.has(+n.dataset.key));
  n.children[1].onclick = () => pick(+n.dataset.key);
  return n;
}
function drawRows() {
  if (!active) return;
  const rows = list();
  if (!rows.some(r => r.id === chosen) && rows.length) chosen = (rows.find(r => audio.listening.has(r.id)) || rows[0]).id;
  sync($('ab-rows'), rows, r => r.id, row, (n, r) => {
    const [ear, main] = n.children, [f, name, group, lvl, db, st] = main.children, s = onAir(r.id), heard = audio.listening.has(r.id), t = lastHeard(r);
    n.className = `${s ? 'open' : ''} ${heard ? 'heard' : ''} ${r.source ? '' : 'off'} ${r.id === chosen ? 'on' : ''}`;
    if (ear.on !== heard) { ear.on = heard; ear.replaceChildren(icon(heard ? 'sound' : 'mute')); ear.setAttribute('aria-pressed', heard); ear.dataset.tip = heard ? 'Monitoring. Click to mute' : 'Muted. Click to monitor'; ear.setAttribute('aria-label', heard ? 'Mute' : 'Monitor'); }
    main.setAttribute('aria-pressed', r.id === chosen);
    text(f, mhz(r.freq)); text(name, r.name); text(group, r.group && r.group !== r.name ? r.group : '');
    lvl.style.setProperty('--v', s ? Math.min(1, s.snr / 40) : 0); text(db, s ? `${Math.round(s.snr)} dB` : '');
    text(st, !r.source ? 'no RX' : s ? `RX ${Math.max(0, Math.floor(realNow() - s.since))} s` : t ? `${ago(realNow() - t)}` : '–');
  });
  $('ab-body').style.height = `${rows.length * ROW}px`;
  const groups = ['All', ...new Set(rows.map(r => r.group || 'Other'))], open = rows.filter(r => onAir(r.id)).length;
  sync($('ab-groups'), groups, g => g, g => el('button', { type: 'button', title: g === 'All' ? 'Monitor or mute every channel' : `Monitor or mute ${g}`, onclick: () => { const ids = list().filter(r => g === 'All' || (r.group || 'Other') === g).map(r => r.id); audio.set(ids, !ids.every(i => audio.listening.has(i))); } }), (n, g) => {
    const l = rows.filter(r => g === 'All' || (r.group || 'Other') === g), k = l.filter(r => audio.listening.has(r.id)).length;
    text(n, `${g} ${k}/${l.length}`); n.setAttribute('aria-pressed', k === l.length && k > 0 ? 'true' : k ? 'mixed' : 'false');
  });
  text($('ab-state'), `${rows.length} channels, ${open} receiving`);
}

/* ---- timeline ---- */

const shapes = new WeakMap();
const shapeOf = t => { let s = shapes.get(t); if (!s) { const b = t.shape ? atob(t.shape) : ''; s = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) s[i] = b.charCodeAt(i); shapes.set(t, s); } return s; };
let last = 0;
function frame(t) {
  requestAnimationFrame(frame);
  if (!active || document.hidden || t - last < 60) return;
  last = t; timeline(); panelLevel();
}
function timeline() {
  const [g, w, h] = fit($('ab-time')), rows = list(), now = realNow(), X = t => w - NOW - (now - t) / span * (w - NOW);
  g.clearRect(0, 0, w, h); spots = [];
  const every = span <= 200 ? 30 : span <= 700 ? 60 : 600, index = new Map(rows.map((r, i) => [r.id, i]));
  g.fillStyle = '#111b1f';
  for (let t = Math.floor(now / every) * every; t > now - span; t -= every) g.fillRect(Math.round(X(t)), 0, 1, h);
  const i = index.get(chosen); if (i !== undefined) { g.fillStyle = '#ffffff08'; g.fillRect(0, i * ROW, w, ROW); }
  const blob = (r, from, len, shape, color, it) => {
    const mid = index.get(r) * ROW + ROW / 2, a = Math.max(0, X(from)), b = Math.max(a + 2, X(from + len)), top = ROW / 2 - 5;
    if (b <= 0) return;
    const hot = it && hover === it, n = Math.max(1, Math.min(shape.length || 1, Math.floor((b - a) / 2))), up = [];
    for (let k = 0; k < n; k++) { let m = shape.length ? 0 : 110; for (let j = Math.floor(k / n * shape.length); j < Math.max(Math.floor(k / n * shape.length) + 1, (k + 1) / n * shape.length); j++) m = Math.max(m, shape[j] || 0); up.push(Math.max(1.5, m / 255 * top)); }
    g.fillStyle = color; g.globalAlpha = hot || !it ? 1 : .8;
    for (let k = 0; k < n; k++) { const x = a + k / n * (b - a); g.fillRect(x, mid - up[k], Math.max(1, (b - a) / n - (n > 1 ? .6 : 0)), up[k] * 2); }
    g.globalAlpha = 1;
    if (it && (audio.clip === it.id || hot)) { g.strokeStyle = audio.clip === it.id ? '#fff' : '#ffffff80'; g.lineWidth = 1; g.strokeRect(a - 1.5, mid - top - 1.5, b - a + 3, top * 2 + 3); }
    if (it) spots.push([Math.min(a, (a + b) / 2 - 6), mid - ROW / 2, Math.max(b, (a + b) / 2 + 6), mid + ROW / 2, it]);
  };
  for (const t of said.values()) if (index.has(t.receiver) && seconds(t.at) + t.seconds > now - span) blob(t.receiver, seconds(t.at), t.seconds, shapeOf(t), speaker(t).color, t);
  for (const [id, s] of live) if (index.has(id)) blob(id, s.since, (s.end || now) - s.since, s.shape, match(rows[index.get(id)].freq, s.offset)?.color || '#4fe08a', null);
  g.fillStyle = '#4fe08a55'; g.fillRect(w - NOW, 0, 1, h);
  // the scale stays put while the rows scroll
  const [q, aw, ah] = fit($('ab-scale'));
  q.clearRect(0, 0, aw, ah); q.font = `10.5px ${MONO}`; q.textAlign = 'center'; q.fillStyle = '#7f9392';
  const label = span > 700 ? 600 : span > 200 ? 120 : 30;
  for (let t = Math.floor(now / label) * label; t > now - span; t -= label) { const x = X(t); if (x > 26 && x < w - NOW - 16) q.fillText(new Date(t * 1000).toISOString().slice(11, label < 60 ? 19 : 16), x, ah - 7); }
  q.fillStyle = '#4fe08a'; q.fillText('NOW', w - NOW / 2, ah - 7);
}
function tip(e, t) {
  const box = $('ab-tip');
  box.hidden = !t;
  if (!t) return;
  const v = speaker(t), key = t.id + (t.text || '');
  if (box.key !== key) { box.key = key; box.style.setProperty('--c', v.color); box.replaceChildren(el('b', {}, `${new Date(t.at).toISOString().slice(11, 19)}Z  ${t.seconds.toFixed(1)} s`), el('span', {}, `${v.name}, ${Math.round(t.signal)} dB${t.offset ? `, ${t.offset > 0 ? '+' : '−'}${Math.abs(t.offset)} Hz` : ''}`), ...(t.text ? [el('p', {}, t.text)] : []), el('small', {}, t.audio ? 'Click to play' : 'Audio no longer in memory')); }
  const b = $('airband').getBoundingClientRect();
  box.style.left = `${Math.max(8, Math.min(b.width - box.offsetWidth - 8, e.clientX - b.left - box.offsetWidth / 2))}px`;
  const y = e.clientY - b.top; box.style.top = `${y > box.offsetHeight + 24 ? y - box.offsetHeight - 16 : y + 20}px`;
}

/* ---- the selected channel ---- */

const current = () => state.receivers.find(r => r.id === chosen);
async function put(r, c) {
  const { id, name, group, freq, mode, width, squelch, text: tx, radio, clean } = r;
  Object.assign(r, await api('PUT', `/receivers/${id}`, { name, group, freq, mode, width, squelch, text: tx, radio, clean, ...c }));
  drawPanel();
}
function drawPanel() {
  if (!active) return;
  const r = current();
  $('in-channel').classList.toggle('none', !r);
  if (!r) return;
  text($('ch-freq'), mhz(r.freq)); text($('ch-name'), `${r.name}${r.group && r.group !== r.name ? `, ${r.group}` : ''}`);
  const heard = audio.listening.has(r.id), b = $('ch-listen');
  if (b.on !== heard) { b.on = heard; b.replaceChildren(icon(heard ? 'sound' : 'mute'), el('span', {}, heard ? 'Monitoring' : 'Muted')); b.classList.toggle('on', heard); b.setAttribute('aria-pressed', heard); }
  $('ch-solo').setAttribute('aria-pressed', audio.solo === r.id); $('ch-solo').disabled = !heard;
  if (!$('ch-volume').matches(':active')) $('ch-volume').value = audio.levels[r.id] ?? 1;
  text($('ch-gain'), `${Math.round((audio.levels[r.id] ?? 1) * 100)}%`);
  if (!$('ch-squelch').matches(':active')) $('ch-squelch').value = r.squelch;
  text($('ch-sq'), +$('ch-squelch').value < 0 ? 'auto' : +$('ch-squelch').value ? `+${+$('ch-squelch').value} dB` : 'open');
  for (const o of $('ch-clean').children) o.setAttribute('aria-pressed', (r.clean || 'normal') === o.dataset.k);
  const rows = [...said.values()].filter(t => t.receiver === r.id).sort((a, b) => b.id - a.id).slice(0, 40);
  sync($('ch-log'), rows, t => t.id, t => { const n = el('li', {}, el('button', { type: 'button', class: 'tool', ariaLabel: 'Play', onclick: () => audio.replay(t.id) }), el('time', {}, new Date(t.at).toISOString().slice(11, 19)), el('i'), el('span'), el('small', {}, `${t.seconds.toFixed(1)} s`), el('small', {}, `${Math.round(t.signal)} dB`), el('p')); return n; }, (n, t) => {
    const v = speaker(t), on = audio.clip === t.id, key = `${on}${t.audio}${t.text}${v.color}${v.name}`;
    if (n.key === key) return;
    n.key = key; n.children[0].replaceChildren(icon(on ? 'stop' : 'play')); n.children[0].disabled = !t.audio; n.children[2].style.background = v.color; text(n.children[3], v.name); text(n.children[6], t.text || ''); n.children[6].hidden = !t.text;
  });
  $('ch-none').hidden = rows.length > 0;
}
function panelLevel() {
  const r = current(); if (!r) return;
  const s = onAir(r.id), t = lastHeard(r), v = s && match(r.freq, s.offset);
  $('in-channel').classList.toggle('open', !!s);
  text($('ch-state'), !r.source ? 'No radio covers this channel' : s ? `RX ${(realNow() - s.since).toFixed(1)} s` : t ? `Idle, last heard ${ago(realNow() - t)} ago` : 'Idle');
  text($('ch-tx'), s ? v?.name || 'New transmitter' : ''); $('ch-tx').style.setProperty('--c', v?.color || '#8c999b');
  $('ch-meter').style.setProperty('--v', s ? Math.min(1, s.snr / 40) : 0);
  text($('ch-snr'), s ? `${s.snr.toFixed(0)} dB` : '–'); text($('ch-read'), s ? `${readability(s.snr)}/5` : '–'); text($('ch-off'), s ? `${s.offset > 0 ? '+' : '−'}${Math.abs(Math.round(s.offset))} Hz` : '–'); text($('ch-noise'), r.source ? `${r.noise.toFixed(0)} dBFS` : '–');
  const parts = s?.antennas?.length ? s.antennas : r.antennas || [];
  sync($('ch-antennas'), state.radios.filter(x => x.id === r.source || parts.some(a => a.radio === x.id)), x => x.id, () => el('li', {}, el('span'), el('i'), el('b'), el('b')), (n, x) => {
    const a = parts.find(q => q.radio === x.id), share = s ? a?.share ?? 0 : 0;
    text(n.children[0], title(x)); n.children[1].style.setProperty('--v', share); text(n.children[2], s && a ? `${a.snr.toFixed(0)} dB` : '–'); text(n.children[3], s ? `${Math.round(share * 100)}%` : '–');
  });
}

export function show(v) { active = v; if (v) { drawRows(); drawPanel(); } }
export function start() {
  const c = $('ab-time'), at = e => { const b = c.getBoundingClientRect(), x = e.clientX - b.left, y = e.clientY - b.top; return [spots.findLast(q => x >= q[0] && x <= q[2] && y >= q[1] && y <= q[3])?.[4], y]; };
  c.onpointermove = e => { const [t] = at(e); hover = t || null; c.style.cursor = t ? 'pointer' : 'default'; tip(e, t); };
  c.onpointerleave = () => { hover = null; tip(null, null); };
  c.onclick = e => { const [t, y] = at(e), r = list()[Math.floor(y / ROW)]; if (r && r.id !== chosen) pick(r.id); if (t?.audio) audio.replay(t.id); };
  $('ab-span').append(...[[180, '3 min'], [600, '10 min'], [3600, '60 min']].map(([v, t]) => el('button', { type: 'button', ariaPressed: String(v === span), onclick: e => { span = v; store('river', v); for (const b of e.target.parentElement.children) b.setAttribute('aria-pressed', b === e.target); } }, t)));
  $('ab-add').prepend(icon('plus')); $('ab-add').onclick = () => edit({ freq: 0, mode: 'am', squelch: -1 });
  $('ch-listen').onclick = () => audio.set(chosen, !audio.listening.has(chosen));
  $('ch-solo').onclick = () => { audio.setSolo(chosen); drawPanel(); };
  $('ch-volume').oninput = e => { audio.setLevel(chosen, +e.target.value); text($('ch-gain'), `${Math.round(e.target.value * 100)}%`); };
  $('ch-volume').ondblclick = () => { audio.setLevel(chosen, 1); drawPanel(); };
  $('ch-squelch').oninput = drawPanel; $('ch-squelch').onchange = e => put(current(), { squelch: +e.target.value });
  $('ch-clean').append(...[['off', 'Off'], ['light', 'Light'], ['normal', 'Normal'], ['strong', 'Strong']].map(([k, t]) => el('button', { type: 'button', 'data-k': k, onclick: () => put(current(), { clean: k }) }, t)));
  $('ch-edit').onclick = () => edit(current()); $('ch-tune').onclick = () => tuneTo(current().freq);
  on('voices', levels);
  on('transmission', t => { const s = live.get(t.receiver); if (s?.end) live.delete(t.receiver); });
  on('receivers receiver listening clip transmission', () => { drawRows(); drawPanel(); });
  setInterval(() => { prune(); drawRows(); }, 250);
  requestAnimationFrame(frame);
}
export function key(e) {
  const l = list(), i = l.findIndex(r => r.id === chosen);
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { const r = l[Math.max(0, Math.min(l.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]; if (r) pick(r.id); } else if (e.key === ' ' && chosen) audio.set(chosen, !audio.listening.has(chosen)); else return false;
  e.preventDefault(); return true;
}
