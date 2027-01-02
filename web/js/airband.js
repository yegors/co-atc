// The airband console: one row of fixed height for every saved channel, with
// its last minutes, and the details of the selected one on the right.
import { $, el, icon, sync, text, api, mhz, ago, store, frames, put, mark } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import { speaker } from './speakers.js';
import * as chat from './chat.js';
import { readability } from './tip.js';
import { fit } from './waterfall.js';
import { badge, edit, tuneTo, title, saved } from './radios.js';

const MONO = '"B612 Mono", ui-monospace, monospace', ROW = 28, NOW = 34;
const live = new Map(); // receiver → { since, at, shape, snr, offset, antennas, end }
let active = false, span = store('river') || 180, spots = [], hover = null, chosen = store('channel'), rows = [], only = store('ab-only') || 'All', set = store('ab-set') || '', order = store('ab-order') || 'freq';

/* ---- who is transmitting ---- */

// Ten times a second the server names the open channels. When it stops
// naming one, or stops talking altogether, that transmission is over.
function levels(list) {
  const t = realNow(), here = performance.now();
  for (const v of list) {
    let s = live.get(v.id);
    const since = v.since ? seconds(v.since) : 0;
    // A new turn begins, though the channel was never quiet.
    if (!s || s.end || since && s.turn && Math.abs(since - s.turn) > .05) live.set(v.id, s = { since: since || t, turn: since, shape: [], snr: 0 });
    s.who = v;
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
export const onAir = id => { const s = live.get(id); return s && !s.end ? s : null; };

/* ---- rows ---- */

let ends = new Map(), endsAt = -1e9; // when each channel was last heard, from the log
export function lastHeard(r) {
  if (r.last_heard) return seconds(r.last_heard);
  if (performance.now() - endsAt > 200) {
    ends = new Map(); endsAt = performance.now();
    for (const t of said.values()) ends.set(t.receiver, Math.max(ends.get(t.receiver) || 0, seconds(t.at) + t.seconds));
  }
  return ends.get(r.id) || 0;
}
const groups = ['Tower', 'Arrivals', 'Departures', 'Terminal', 'Centre', 'Apron and de-ice', 'ATIS', 'Nearby airports', 'Advisory', 'Company', 'Unidentified'];
const rank = g => { const i = groups.indexOf(g); return i < 0 ? 99 : i; }, groupOf = r => r.group || 'Other';
const filters = { All: () => true, Monitored: r => audio.listening.has(r.id), 'Last hour': r => onAir(r.id) || realNow() - lastHeard(r) < 3600 };
const sorts = { freq: (a, b) => a.freq - b.freq, name: (a, b) => a.name.localeCompare(b.name), group: (a, b) => rank(groupOf(a)) - rank(groupOf(b)) || groupOf(a).localeCompare(groupOf(b)) || a.freq - b.freq, last: (a, b) => (onAir(b.id) ? 1e12 : lastHeard(b)) - (onAir(a.id) ? 1e12 : lastHeard(a)) || a.freq - b.freq };
const list = () => saved().filter(r => (!set || groupOf(r) === set) && (filters[only] || filters.All)(r)).sort(sorts[order]);
// pick selects a channel and tunes the receiver to it, if a radio has it.
const pick = id => { chosen = id; store('channel', id); drawRows(); drawPanel(); const r = current(); if (r?.source) tuneTo(r.freq); };

function row() {
  const n = el('li', {}, el('button', { type: 'button', class: 'ear' }), el('button', { type: 'button', class: 'pick' }, el('b', { class: 'cf' }), el('span', { class: 'cn' }), el('small', { class: 'cg' }), el('i', { class: 'lvl' }), el('span', { class: 'db' }), el('span', { class: 'st' })));
  n.children[0].onclick = () => audio.set(+n.dataset.key, !audio.listening.has(+n.dataset.key));
  n.children[1].onclick = () => pick(+n.dataset.key);
  return n;
}
const fill = (lvl, s) => { const v = s ? Math.round(Math.min(1, s.snr / 40) * 100) / 100 : 0; if (lvl.v !== v) lvl.style.setProperty('--v', lvl.v = v); };
function drawRows() {
  if (!active) return;
  rows = list();
  if (!current() && rows.length) chosen = (rows.find(r => r.source && !r.minor) || rows.find(r => r.source) || rows[0]).id;
  sync($('ab-rows'), rows, r => r.id, row, (n, r) => {
    const [ear, main] = n.children, [f, name, group, lvl, db, st] = main.children, s = onAir(r.id), heard = audio.listening.has(r.id), t = lastHeard(r);
    put(n, 'className', `${s ? 'open' : ''} ${heard ? 'heard' : ''} ${r.source ? '' : 'off'} ${r.id === chosen ? 'on' : ''} ${r.ghost ? 'ghost' : ''}`);
    if (ear.on !== heard) { ear.on = heard; ear.replaceChildren(icon(heard ? 'sound' : 'mute')); ear.setAttribute('aria-pressed', heard); ear.dataset.tip = heard ? 'Monitoring. Click to mute' : 'Muted. Click to monitor'; ear.setAttribute('aria-label', heard ? 'Mute' : 'Monitor'); }
    mark(main, 'aria-pressed', r.id === chosen);
    text(f, mhz(r.freq)); text(name, r.name); text(group, r.group && r.group !== r.name ? r.group : '');
    fill(lvl, s); text(db, s ? `${Math.round(s.snr)} dB` : '');
    mark(st, 'data-tip', r.ghost ? `Not a transmission: a copy of ${mhz(r.ghost)} MHz, made in the receiver` : '');
    text(st, !r.source ? 'no RX' : r.ghost && !s ? 'copy' : s ? `RX ${Math.max(0, Math.floor(realNow() - s.since))} s` : t ? `${ago(realNow() - t)}` : '–');
  });
  $('ab-body').style.minHeight = `${rows.length * ROW}px`;
  const every = saved(), names = [...new Set(every.map(groupOf))].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b)), pool = every.filter(r => !set || groupOf(r) === set), box = $('ab-set');
  sync($('ab-groups'), Object.keys(filters), g => g, g => el('button', { type: 'button', onclick: () => { only = g; store('ab-only', g); $('ab-scroll').scrollTop = 0; drawRows(); } }), (n, g) => { text(n, `${g} ${pool.filter(filters[g]).length}`); n.setAttribute('aria-pressed', g === only); });
  if (set && !names.includes(set)) set = '';
  if (box.key !== names.join()) { box.key = names.join(); box.replaceChildren(el('option', { value: '' }, 'All groups'), ...names.map(g => el('option', { value: g }, `${g} (${every.filter(r => groupOf(r) === g).length})`))); box.value = set; }
  $('ab-none').hidden = rows.length > 0;
  const ids = rows.map(r => r.id), all = ids.length > 0 && ids.every(i => audio.listening.has(i));
  text($('ab-all'), all ? 'Mute these' : 'Monitor these'); $('ab-all').disabled = !ids.length; $('ab-all').ids = ids; $('ab-all').all = all;
  for (const b of $('ab-cols').children) if (b.dataset.k) b.setAttribute('aria-pressed', b.dataset.k === order);
}

/* ---- timeline ---- */

const shapes = new WeakMap();
const shapeOf = t => { let s = shapes.get(t); if (!s) { const b = t.shape ? atob(t.shape) : ''; s = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) s[i] = b.charCodeAt(i); shapes.set(t, s); } return s; };
// The time line creeps: half a pixel at a time will do while nobody speaks.
const pace = () => live.size ? 100 : Math.max(100, Math.min(250, 500 * span / $('ab-time').clientWidth));
const frame = () => { timeline(); panelLevel(); };
function timeline() {
  const room = $('ab-scroll'), top0 = room.scrollTop; $('ab-time').style.height = `${room.clientHeight}px`;
  const [g, w, h] = fit($('ab-time')), now = realNow(), X = t => w - NOW - (now - t) / span * (w - NOW);
  g.clearRect(0, 0, w, h); spots = [];
  const every = span <= 200 ? 30 : span <= 700 ? 60 : 600, index = new Map(rows.map((r, i) => [r.id, i]));
  g.fillStyle = '#111b1f';
  for (let t = Math.floor(now / every) * every; t > now - span; t -= every) g.fillRect(Math.round(X(t)), 0, 1, h);
  g.save(); g.translate(0, -top0);
  const i = index.get(chosen); if (i !== undefined) { g.fillStyle = '#ffffff08'; g.fillRect(0, i * ROW, w, ROW); }
  const blob = (r, from, len, shape, color, it) => {
    const mid = index.get(r) * ROW + ROW / 2, a = Math.max(0, X(from)), b = Math.max(a + 2, X(from + len)), top = ROW / 2 - 5;
    if (b <= 0 || mid < top0 - ROW || mid > top0 + h + ROW) return;
    const hot = it && hover === it, n = Math.max(1, Math.min(shape.length || 1, Math.floor((b - a) / 2))), up = [];
    for (let k = 0; k < n; k++) { let m = shape.length ? 0 : 110; for (let j = Math.floor(k / n * shape.length); j < Math.max(Math.floor(k / n * shape.length) + 1, (k + 1) / n * shape.length); j++) m = Math.max(m, shape[j] || 0); up.push(Math.max(1.5, m / 255 * top)); }
    g.fillStyle = color; g.globalAlpha = hot || !it ? 1 : .8;
    for (let k = 0; k < n; k++) { const x = a + k / n * (b - a); g.fillRect(x, mid - up[k], Math.max(1, (b - a) / n - (n > 1 ? .6 : 0)), up[k] * 2); }
    g.globalAlpha = 1;
    if (it && (audio.clip === it.id || hot)) { g.strokeStyle = audio.clip === it.id ? '#fff' : '#ffffff80'; g.lineWidth = 1; g.strokeRect(a - 1.5, mid - top - 1.5, b - a + 3, top * 2 + 3); }
    if (it) spots.push([Math.min(a, (a + b) / 2 - 6), mid - ROW / 2, Math.max(b, (a + b) / 2 + 6), mid + ROW / 2, it]);
  };
  for (const t of said.values()) if (index.has(t.receiver) && seconds(t.at) + t.seconds > now - span) blob(t.receiver, seconds(t.at), t.seconds, shapeOf(t), speaker(t).color, t);
  for (const [id, s] of live) if (index.has(id)) blob(id, s.since, (s.end || now) - s.since, s.shape, s.who?.role || s.who?.tx ? speaker({ ...s.who, freq: rows[index.get(id)].freq }).color : '#4fe08a', null);
  g.restore();
  g.fillStyle = '#4fe08a55'; g.fillRect(w - NOW, 0, 1, h);
  // the scale stays put while the rows scroll
  const [q, aw, ah] = fit($('ab-scale'));
  q.clearRect(0, 0, aw, ah); q.font = `10.5px ${MONO}`; q.textAlign = 'center'; q.fillStyle = '#7f9392';
  const need = span / (w - NOW) * 62, label = [30, 60, 120, 300, 600, 1200, 1800].find(s => s >= need && s >= (span > 700 ? 600 : span > 200 ? 120 : 30)) || 3600; // room for each time
  for (let t = Math.floor(now / label) * label; t > now - span; t -= label) { const x = X(t); if (x > 26 && x < w - NOW - 16) q.fillText(new Date(t * 1000).toISOString().slice(11, label < 60 ? 19 : 16), x, ah - 7); }
  q.fillStyle = '#4fe08a'; q.fillText('NOW', w - NOW / 2, ah - 7);
}
function tip(e, t) {
  const box = $('ab-tip');
  box.hidden = !t;
  if (!t) return;
  const v = speaker(t), key = t.id + (t.text || '');
  if (box.key !== key) { box.key = key; box.style.setProperty('--c', v.color); box.replaceChildren(el('b', {}, `${new Date(t.at).toISOString().slice(11, 19)}Z  ${t.seconds.toFixed(1)} s`), el('span', {}, `${v.name}${t.to_name ? ' → ' + t.to_name : ''}, ${Math.round(t.signal)} dB${t.offset ? `, ${t.offset > 0 ? '+' : '−'}${Math.abs(t.offset)} Hz` : ''}`), ...(t.text ? [el('p', {}, t.text)] : []), el('small', {}, t.audio ? 'Click to play' : 'Audio no longer in memory')); }
  const b = $('airband').getBoundingClientRect();
  box.style.left = `${Math.max(8, Math.min(b.width - box.offsetWidth - 8, e.clientX - b.left - box.offsetWidth / 2))}px`;
  const y = e.clientY - b.top; box.style.top = `${y > box.offsetHeight + 24 ? y - box.offsetHeight - 16 : y + 20}px`;
}

/* ---- the selected channel ---- */

const current = () => state.receivers.find(r => r.id === chosen);
function drawPanel() {
  if (!active) return;
  const r = current();
  $('in-channel').classList.toggle('none', !r);
  if (!r) return;
  text($('ch-name'), `${mhz(r.freq)} ${r.name}`); $('ch-radio').hidden = !!r.source;
  if ($('ch-log').of !== r.id) { $('ch-log').of = r.id; $('ch-log').replaceChildren(); }
  $('ch-solo').setAttribute('aria-pressed', audio.solo === r.id); $('ch-solo').disabled = !audio.listening.has(r.id);
  if (!$('ch-volume').matches(':active')) $('ch-volume').value = audio.levels[r.id] ?? 1;
  text($('ch-gain'), `${Math.round((audio.levels[r.id] ?? 1) * 100)}%`);
  const mine = t => (t.receiver ?? t.id) === r.id, rows = chat.log(mine, 60), now = chat.nowOn(t => t.id === r.id);
  $('ch-none').hidden = rows.length + now.length > 0;
  chat.draw($('ch-log'), rows, { live: now });
}
function panelLevel() {
  const r = current(); if (!r) return;
  const s = onAir(r.id), t = lastHeard(r), v = s?.who?.role || s?.who?.tx ? speaker({ ...s.who, freq: r.freq }) : null;
  $('in-channel').classList.toggle('open', !!s);
  text($('ch-state'), !r.source ? 'No radio covers this channel' : r.ghost && !s ? `Not a transmission: a copy of ${mhz(r.ghost)} MHz` : s ? `RX ${(realNow() - s.since).toFixed(1)} s` : t ? `Idle, last heard ${ago(realNow() - t)} ago` : 'Idle');
  text($('ch-tx'), s ? v?.name && s.who.how && !chat.sure(s.who.how) ? `${v.name}, probably` : v?.name || 'Not heard before' : ''); $('ch-tx').style.setProperty('--c', v?.color || '#8c999b');
  $('ch-meter').style.setProperty('--v', s ? Math.min(1, s.snr / 40) : 0);
  text($('ch-snr'), s ? `${s.snr.toFixed(0)} dB` : '–'); text($('ch-read'), s ? `${readability(s.snr)}/5` : '–'); text($('ch-off'), s ? `${s.offset > 0 ? '+' : '−'}${Math.abs(Math.round(s.offset))} Hz` : '–'); text($('ch-noise'), r.source ? `${r.noise.toFixed(0)} dBFS` : '–');
  const parts = s?.antennas?.length ? s.antennas : r.antennas || [];
  sync($('ch-antennas'), state.radios.filter(x => x.id === r.source || parts.some(a => a.radio === x.id)), x => x.id, () => el('li', {}, el('span'), el('i'), el('b'), el('b')), (n, x) => {
    const a = parts.find(q => q.radio === x.id), share = s ? a?.share ?? 0 : 0;
    const k = title(x) + state.radios.indexOf(x) + s?.end; if (n.k !== k) { n.k = k; n.children[0].replaceChildren(badge(x), title(x)); } n.children[1].style.setProperty('--v', share); text(n.children[2], s && a ? `${a.snr.toFixed(0)} dB` : '–'); text(n.children[3], s ? `${Math.round(share * 100)}%` : '–');
  });
}

export function show(v) { active = v; if (v) { drawRows(); drawPanel(); } }
export function start() {
  const c = $('ab-time'), at = e => { const b = c.getBoundingClientRect(), x = e.clientX - b.left; let y = e.clientY - b.top; y += $('ab-scroll').scrollTop; return [spots.findLast(q => x >= q[0] && x <= q[2] && y >= q[1] && y <= q[3])?.[4], y]; };
  c.onpointermove = e => { const [t] = at(e); hover = t || null; c.style.cursor = t ? 'pointer' : 'default'; tip(e, t); };
  c.onpointerleave = () => { hover = null; tip(null, null); };
  c.onclick = e => { const [t, y] = at(e), r = list()[Math.floor(y / ROW)]; if (r && r.id !== chosen) pick(r.id); if (t?.audio) audio.replay(t.id); };
  $('ab-span').append(...[[180, '3 min'], [600, '10 min'], [3600, '60 min']].map(([v, t]) => el('button', { type: 'button', ariaPressed: String(v === span), onclick: e => { span = v; store('river', v); for (const b of e.target.parentElement.children) b.setAttribute('aria-pressed', b === e.target); } }, t)));
  $('ab-add').prepend(icon('plus')); $('ab-add').onclick = () => edit({ freq: 0, mode: 'am', squelch: -1 });
  $('ch-solo').onclick = () => { audio.setSolo(chosen); drawPanel(); };
  $('ch-volume').oninput = e => { audio.setLevel(chosen, +e.target.value); text($('ch-gain'), `${Math.round(e.target.value * 100)}%`); };
  $('ch-volume').ondblclick = () => { audio.setLevel(chosen, 1); drawPanel(); };
  $('ch-edit').onclick = () => edit(current()); $('ch-radio').onclick = () => tuneTo(current().freq);
  $('ab-set').onchange = e => { set = e.target.value; store('ab-set', set); $('ab-scroll').scrollTop = 0; drawRows(); };
  $('ab-all').onclick = e => audio.set(e.target.ids, !e.target.all);
  $('ab-cols').append(el('span'), ...[['freq', 'MHz'], ['name', 'Channel'], ['group', 'Group'], ['', 'SNR'], ['', ''], ['last', 'Last']].map(([k, t]) => k ? el('button', { type: 'button', 'data-k': k, title: `Sort by ${t}`, onclick: () => { order = k; store('ab-order', k); drawRows(); } }, t) : el('span', t ? { 'data-term': 'snr' } : {}, t)));
  // The list follows the dial.
  on('tuned', hz => { const r = saved().find(x => Math.abs(x.freq - hz) < 1000); if (r && r.id !== chosen) { chosen = r.id; drawRows(); drawPanel(); } });
  on('voices', list => { levels(list); if (active && list.some(v => v.id === chosen)) drawPanel(); });
  on('talking', drawPanel);
  on('transmission', t => { const s = live.get(t.receiver); if (s?.end) live.delete(t.receiver); });
  on('receivers receiver listening clip transmission', () => { drawRows(); drawPanel(); });
  setInterval(() => { prune(); drawRows(); }, 250);
  const wake = frames(pace, () => active, frame);
  $('ab-scroll').addEventListener('scroll', wake); on('voices', () => { if (!active) return; wake(); for (const n of $('ab-rows').children) if (live.has(+n.dataset.key)) fill(n.querySelector('.lvl'), onAir(+n.dataset.key)); });
  for (const k of ['pointermove', 'pointerleave']) c.addEventListener(k, wake);
}
export function key(e) {
  const l = list(), i = l.findIndex(r => r.id === chosen);
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { const r = l[Math.max(0, Math.min(l.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]; if (r) { pick(r.id); $('ab-rows').querySelector('.on')?.scrollIntoView({ block: 'nearest' }); } } else return false;
  e.preventDefault(); return true;
}
