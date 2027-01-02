// VDL mode 2 traffic: a table of messages with what they mean, and the
// selected one with all its values, its text and its signal.
import { $, el, sync, text, mhz, store, api, frames } from './util.js';
import { state, on, choose } from './live.js';
import { center } from './scope.js';
import { fit } from './waterfall.js';
import { running, covers, title } from './radios.js';
import { receives, stars as cross } from './satellite.js';

const MONO = '"B612 Mono", ui-monospace, monospace';
const kinds = { atc: 'ATC', position: 'Position', movement: 'Movement', weather: 'Weather', performance: 'Performance', maintenance: 'Maintenance', company: 'Company', private: 'Encoded', link: 'Link' };
let link = store('dl-link') || '', bursts = [], rows = [], channels = [], enabled = true, active = false, find = '', only = store('dl-kinds') || [], chosen = null, older = false, wait = 0;
const heard = new Map(), flash = new Map();

const plane = t => t.hex && (state.aircraft.get(t.hex) || state.aircraft.get(t.hex.toLowerCase()));
const flight = t => plane(t)?.callsign || t.callsign || t.flight || '';
const kind = t => t.kind === 'text' ? t.meaning?.kind || 'company' : 'link';
const words = t => t.kind === 'text' ? t.meaning?.summary || t.title : [t.title, t.text].filter(Boolean).join('  ');
const utc = iso => new Date(iso).toISOString().slice(11, 19);

// The parts of a long message, and repetitions, make one row.
function build() {
  const seen = new Map(); rows = [];
  for (const b of bursts) b.texts.forEach((t, i) => {
    const k = t.kind === 'text' ? `g${t.group || b.id}-${t.reg}` : `${b.id}-${i}`, r = seen.get(k);
    if (r) { r.bursts.push(b); if (!t.repeat) r.first = b.time; return; }
    const n = { k, t, b, i, bursts: [b], first: b.time };
    seen.set(k, n); rows.push(n);
  });
}
function add(b) {
  if (link && (b.link === 'sat') !== (link === 'sat') || bursts.some(x => x.id === b.id)) return;
  bursts.unshift(b); if (bursts.length > 1500) bursts.length = 1500;
  if (b.link !== 'sat') heard.set(b.freq, (heard.get(b.freq) || 0) + 1); flash.set(b.freq, performance.now());
  if (active) { build(); draw(); }
}
async function load() {
  try {
    const d = await (await fetch(`/api/datalink?limit=800&link=${link}`)).json();
    bursts = d.list; channels = d.channels; enabled = d.enabled; older = d.list.length >= 100;
    heard.clear(); for (const c of channels) heard.set(c.freq, c.heard);
    build(); if (active) draw();
  } catch { /* the next connection tries again */ }
}
async function more() {
  const b = bursts[bursts.length - 1];
  if (!b) return;
  const d = await (await fetch(`/api/datalink?limit=300&link=${link}&before=${b.id}${find ? `&q=${encodeURIComponent(find)}` : ''}`)).json();
  older = d.list.length === 300; bursts.push(...d.list.filter(x => !bursts.some(y => y.id === x.id))); build(); draw();
}
const reached = c => state.radios.some(r => running(r) && covers(r, c.freq, 14000));

function shown() {
  return rows.filter(({ t }) => (t.kind === 'text' || only.includes('link')) && (!only.length || only.includes(kind(t))) && (!find || `${flight(t)} ${t.reg} ${t.flight} ${t.hex} ${t.label} ${words(t)} ${t.full || t.text}`.toLowerCase().includes(find)));
}
function draw() {
  const list = shown().slice(0, 400), reach = channels.some(reached) || state.radios.some(r => running(r) && receives(r));
  sync($('dl-list'), list, r => r.k, r => { const n = el('li', { tabIndex: -1 }, ...['time', 'b', 'span', 'span', 'span', 'span', 'p', 'span', 'span'].map(t => el(t))); n.onclick = () => pick(n.row); return n; }, (n, r) => {
    n.row = r;
    const { t, b } = r, key = `${t.group} ${r.bursts.length} ${chosen === r.k} ${flight(t)}`;
    if (n.key === key) return;
    n.key = key; n.className = `${kind(t)} ${chosen === r.k ? 'on' : ''}`;
    const cells = [utc(r.first), flight(t) || '–', t.reg || t.hex || '–', t.down ? '↓' : '↑', t.label || '', kinds[kind(t)], words(t), mhz(b.freq), b.snr.toFixed(0)];
    cells.forEach((c, i) => text(n.children[i], c));
    n.children[3].title = t.down ? 'Downlink: from the aircraft' : 'Uplink: to the aircraft';
  });
  $('dl-none').hidden = list.length > 0;
  text($('dl-none'), find || only.length ? 'Nothing matches.' : !enabled ? 'Decoding is switched off.' : !reach ? 'No radio covers 136.650 to 136.975 MHz or the satellites at the moment.' : 'No messages yet.');
  $('dl-more').hidden = !older;
  for (const b of $('dl-kinds').children) b.setAttribute('aria-pressed', b.dataset.k ? only.includes(b.dataset.k) : !only.length);
  const texts = rows.filter(r => r.t.kind === 'text').length;
  text($('dl-state'), !enabled ? 'Decoder off' : channels.length && !reach ? 'Not receiving' : `${texts} messages`); $('dl-state').classList.toggle('held', !enabled || channels.length > 0 && !reach);
  panel();
}
function pick(r) { chosen = r.k; draw(); $('insp').scrollTop = 0; }

/* ---- the selected message ---- */

const row = (k, v, tip) => el('div', tip ? { 'data-term': tip } : {}, el('dt', {}, k), el('dd', {}, v));
function panel() {
  const r = rows.find(x => x.k === chosen) || shown()[0], box = $('in-text');
  if (!r) { box.key = ''; box.replaceChildren(el('p', { class: 'note' }, 'Select a message.')); return; }
  const { t, b } = r, m = t.meaning, a = plane(t), key = `${r.k} ${r.bursts.length} ${!!a}`;
  if (box.key === key) return;
  box.key = key;
  const guess = m?.facts?.some(f => f.guess);
  box.replaceChildren(...[
    el('header', {}, el('b', { class: `kind ${kind(t)}` }, kinds[kind(t)]), el('h2', {}, t.title), el('span', { class: 'gap' }), a ? el('button', { type: 'button', onclick: () => { location.hash = 'airspace'; choose(a.hex); setTimeout(() => center(a), 50); } }, 'Map') : null),
    el('p', { class: 'says' }, words(t)),
    el('dl', { class: 'kv2' },
      row(t.down ? 'From' : 'To', [flight(t), t.reg, a?.type].filter(Boolean).join('  ') || t.hex || '–'),
      m?.system ? row('System', m.system) : null,
      ...(m?.facts || []).map(f => row(f.name + (f.guess ? ' *' : ''), f.value, f.guess ? 'inferred' : ''))),
    guess ? el('p', { class: 'note' }, '* inferred, the format is not published') : null,
    t.missing ? el('p', { class: 'note warn' }, 'Part of this message was not received.') : null,
    ...(t.full || t.text ? [el('h3', {}, 'Raw text'), el('pre', {}, t.full || t.text)] : []),
    ...(m?.open ? [el('h3', {}, 'Decompressed'), el('pre', {}, m.open)] : []),
    el('h3', {}, 'Transmission'),
    el('div', { class: 'rf' }, b.symbols?.length ? el('canvas', { id: 'dl-stars', 'data-term': 'symbols' }) : null, el('dl', { class: 'kv2' },
      row('Received', `${utc(b.time)}Z`), row('Frequency', `${mhz(b.freq)} MHz`), row('SNR', `${b.snr.toFixed(1)} dB`), row('Carrier error', `${b.offset > 0 ? '+' : '−'}${Math.abs(b.offset)} Hz`), b.link === 'sat' ? row('Way', 'Through an Inmarsat satellite') : row('Burst', `${b.length.toFixed(1)} ms`), b.link === 'sat' ? null : row('Corrected', `${b.fixed} octets`), row('Symbol error', `${(b.error * 100).toFixed(1)}%`),
      row('Radio', title(state.radios.find(x => x.id === b.radio) || { name: b.radio })), t.label ? row('ACARS label', t.label) : null, t.number ? row('Message no.', `${t.number}${t.parts > 1 ? `, ${t.parts} blocks` : ''}`) : null, t.hex ? row('ICAO address', t.hex) : null, row(t.down ? 'Ground station' : 'From station', String((t.down ? t.to : t.from)?.id?.toString(16).toUpperCase().padStart(b.link === 'sat' ? 2 : 6, '0') || '–'))))].filter(Boolean));
  if (b.symbols?.length) requestAnimationFrame(() => b.link === 'sat' ? cross(b.symbols, 'dl-stars') : stars(b.symbols));
}
function stars(p) {
  const c = $('dl-stars'); if (!c) return;
  const [g, w, h] = fit(c), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 12;
  g.clearRect(0, 0, w, h); g.strokeStyle = '#24353b'; g.lineWidth = 1; g.beginPath(); g.arc(cx, cy, R, 0, 7); g.moveTo(cx - R - 8, cy); g.lineTo(cx + R + 8, cy); g.moveTo(cx, cy - R - 8); g.lineTo(cx, cy + R + 8); g.stroke();
  for (let k = 0; k < 8; k++) { g.beginPath(); g.arc(cx + Math.cos(k * Math.PI / 4) * R, cy - Math.sin(k * Math.PI / 4) * R, 7, 0, 7); g.stroke(); }
  g.fillStyle = '#5fe3f5'; g.globalAlpha = .6;
  for (let i = 0; i + 1 < p.length; i += 2) { g.beginPath(); g.arc(cx + p[i] / 100 * R, cy - p[i + 1] / 100 * R, 1.6, 0, 7); g.fill(); }
  g.globalAlpha = 1;
}

/* ---- the channels ---- */

function frame(now) {
  const [g, w, h] = fit($('dl-channels')), top = Math.max(1, ...heard.values()), one = w / Math.max(1, channels.length);
  g.clearRect(0, 0, w, h);
  channels.forEach((c, i) => {
    const x = i * one + 3, n = heard.get(c.freq) || 0, age = (now - (flash.get(c.freq) ?? -1e9)) / 1000, on = reached(c);
    g.fillStyle = '#0e181b'; g.fillRect(x, 0, one - 6, h); g.fillStyle = on ? '#1f5a64' : '#1b272c'; g.fillRect(x, h - 3, n ? Math.max(3, Math.sqrt(n / top) * (one - 6)) : 0, 3);
    if (age < 1) { g.globalAlpha = 1 - age; g.fillStyle = '#5fe3f5'; g.fillRect(x, 0, one - 6, h); g.globalAlpha = 1; }
    g.font = `10.5px ${MONO}`; g.fillStyle = on ? '#c4d2cf' : '#5b706e'; g.textAlign = 'left'; g.fillText(one > 62 ? mhz(c.freq) : mhz(c.freq).slice(4), x + 5, 14); if (one > 92) { g.textAlign = 'right'; g.fillStyle = '#7f9392'; g.fillText(n, x + one - 11, 14); }
  });
}

export function show(v) { active = v; if (v) { build(); draw(); } }
export function start() {
  on('online', () => state.online && load());
  on('datalink', add);
  on('settings', s => { enabled = s.datalink?.enabled ?? true; $('dl-on').checked = enabled; if (active) draw(); });
  $('dl-on').onchange = e => api('PATCH', '/settings/datalink', { enabled: e.target.checked }).then(load);
  $('dl-find').oninput = e => { find = e.target.value.trim().toLowerCase(); clearTimeout(wait); wait = setTimeout(draw, 80); };
  $('dl-more').onclick = more;
  $('dl-link').value = link; $('dl-link').onchange = e => { link = e.target.value; store('dl-link', link); chosen = null; load(); };
  $('dl-kinds').append(...[['', 'All'], ...Object.entries(kinds)].map(([k, t]) => el('button', { type: 'button', 'data-k': k, onclick: () => { only = !k ? [] : only.includes(k) ? only.filter(x => x !== k) : [...only, k]; store('dl-kinds', only); draw(); } }, t)));
  on('radios', () => active && draw());
  // Quick while a lamp fades, lazy otherwise.
  const wake = frames(() => Math.max(...flash.values(), -1e9) > performance.now() - 1200 ? 100 : 500, () => active, frame);
  on('datalink', wake);
}
export function key(e) {
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return false;
  const l = shown(), i = l.findIndex(r => r.k === chosen), r = l[Math.max(0, Math.min(l.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))];
  if (r) { pick(r); $('dl-list').querySelector('.on')?.scrollIntoView({ block: 'nearest' }); }
  e.preventDefault(); return true;
}
