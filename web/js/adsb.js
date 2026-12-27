// 1090 MHz: every message as it arrives, a table of reception per aircraft,
// and the selected message taken apart down to its pulses.
import { $, el, icon, sync, text, connect, wsURL, num, store } from './util.js';
import { state, on, choose } from './live.js';
import { center } from './scope.js';
import { distance } from './geo.js';
import { colors } from './speakers.js';
import { fit } from './waterfall.js';

const MONO = '"B612 Mono", ui-monospace, monospace', LINE = 21, KEEP = 16000, RECENT = 30000;
const tint = { frame: '#a9bdba', who: colors[0], what: colors[3], altitude: colors[2], position: colors[4], speed: colors[1], check: '#7f9392', spare: '#4a5f64' };
const groups = {
  all: ['All formats', () => true], es: ['DF17/18 all', m => m.df === 17 || m.df === 18], pos: ['Positions', m => m.tc >= 5 && m.tc <= 22 && m.tc !== 19], vel: ['Velocity', m => m.tc === 19], id: ['Identification', m => m.tc >= 1 && m.tc <= 4], state: ['Status, target, operational', m => m.tc > 22],
  sur: ['DF4/5 surveillance', m => m.df === 4 || m.df === 5], commb: ['DF20/21 Comm-B', m => m.df === 20 || m.df === 21], acas: ['DF0/16 ACAS', m => m.df === 0 || m.df === 16], all11: ['DF11 all-call', m => m.df === 11], fixed: ['Repaired only', m => m.fix],
};
let sock = null, active = false, log = [], view = [], total = 0, paused = false, held = false, find = '', group = store('ms-group') || 'all', tab = store('ms-tab') || 'feed', chosen = 0, detail = null, hot = null, waiting = 0, sort = store('ms-sort') || ['name', 1];

const plane = hex => state.aircraft.get(hex.toLowerCase()) || state.aircraft.get(hex);
const name = hex => { const a = plane(hex); return a?.callsign || a?.reg || ''; };
const iso = t => new Date(t).toISOString().slice(11, 23);

/* ---- feed ---- */

function open() {
  sock?.close(); sock = null;
  if (!active) return;
  log = []; view = [];
  sock = connect(wsURL('/api/messages/live'), { open: () => { log = []; if (!paused) view = []; }, message: b => { const m = JSON.parse(b); if (m.list) take(m.list); else if (m.detail) { detail = m.detail; panel(); } } });
}
const match = m => (groups[group] || groups.all)[1](m) && (!find || m.hex.toLowerCase().includes(find) || name(m.hex).toLowerCase().includes(find) || m.data.toLowerCase().startsWith(find) || (plane(m.hex)?.reg || '').toLowerCase().includes(find));
function take(list) {
  total += list.length;
  for (const m of list) { m.now = Date.now(); log.push(m); }
  if (log.length > KEEP + 2000) log = log.slice(-KEEP);
  if (tab === 'feed') { if (frozen()) { waiting += list.filter(match).length; status(); } else refresh(list); }
  if (!detail && !chosen) { const m = list.findLast(x => x.df === 17); if (m) pick(m); }
}
const frozen = () => paused || held || $('ms-scroll').scrollTop > LINE;
// refresh brings the table up to date: with new lines, or from the start.
function refresh(list) {
  waiting = 0;
  if (list) { const add = list.filter(match).reverse(); view = add.concat(view); if (view.length > KEEP) view.length = KEEP; } else view = log.filter(match).reverse();
  lines(); status();
}
function status() {
  const why = paused ? 'Paused' : held ? 'Held while pointing' : $('ms-scroll').scrollTop > LINE ? 'Held while scrolled' : 'Live';
  text($('ms-hold'), waiting && why !== 'Live' ? `${why}, ${num(waiting)} new` : why); $('ms-hold').classList.toggle('held', why !== 'Live');
}
// lines draws only what is in sight.
function lines() {
  const box = $('ms-scroll'), from = Math.max(0, Math.floor(box.scrollTop / LINE) - 2), n = Math.ceil(box.clientHeight / LINE) + 4, body = $('ms-lines');
  $('ms-tall').style.height = `${view.length * LINE}px`;
  while (body.children.length < n) { const li = el('li', {}, ...['time', 'span', 'b', 'span', 'span', 'span', 'span', 'code'].map(t => el(t))); li.onpointerdown = e => { if (!e.button && li.m) pick(li.m); }; body.append(li); }
  [...body.children].forEach((li, i) => {
    const m = view[from + i];
    li.hidden = !m; if (!m) return;
    li.style.transform = `translateY(${(from + i) * LINE}px)`;
    li.classList.toggle('on', m.id === chosen);
    if (li.m === m) return;
    li.m = m; li.dataset.g = m.df === 17 || m.df === 18 ? 'es' : m.df > 19 ? 'commb' : 'sur';
    const c = [iso(m.t), m.hex, name(m.hex), `${m.df}${m.tc ? `/${m.tc}` : ''}`, m.topic, m.v + (m.lat !== undefined ? `  ${m.lat.toFixed(4)} ${m.lon.toFixed(4)}` : ''), m.rssi.toFixed(1) + (m.fix ? ' R' : ''), m.data];
    c.forEach((v, k) => text(li.children[k], v));
  });
}

/* ---- reception per aircraft ---- */

const columns = [['hex', 'ICAO'], ['name', 'Flight'], ['type', 'Type'], ['rate', 'Msg/s'], ['rssi', 'RSSI dBFS'], ['mix', 'ADS-B / Mode S / Comm-B'], ['fixed', 'Repaired'], ['age', 'Last'], ['alt', 'Altitude'], ['dist', 'Range nm'], ['nic', 'NIC'], ['nacp', 'NACp'], ['sil', 'SIL'], ['version', 'Ver']];
function reception() {
  const now = Date.now(), by = new Map(), home = state.settings?.station, seen = Math.max(1, Math.min(RECENT, now - (log[0]?.now || now))) / 1000;
  for (let i = log.length - 1; i >= 0 && now - log[i].now < RECENT; i--) {
    const m = log[i]; let a = by.get(m.hex);
    if (!a) by.set(m.hex, a = { hex: m.hex, n: 0, es: 0, sur: 0, commb: 0, fix: 0, sum: 0, last: m.now });
    a.n++; a.sum += m.rssi; if (m.fix) a.fix++; if (m.df === 17 || m.df === 18) a.es++; else if (m.df > 19) a.commb++; else a.sur++;
  }
  const ref = home?.lat !== undefined ? home : state.area?.home, rows = [...by.values()].filter(a => a.n > 1 || plane(a.hex)).map(a => { const p = plane(a.hex) || {}; return { ...a, name: p.callsign || p.reg || '', type: p.type || '', rate: a.n / seen, rssi: a.sum / a.n, mix: a.es / a.n, fixed: a.fix / a.n, age: (now - a.last) / 1000, alt: p.on_ground ? 0 : p.alt, dist: p.lat !== undefined && ref ? distance(ref.lat, ref.lon, p.lat, p.lon) : undefined, nic: p.nic, nacp: p.nac_p, sil: p.sil, version: p.version }; });
  const [k, dir] = sort, q = find;
  return rows.filter(r => !q || `${r.hex} ${r.name} ${r.type}`.toLowerCase().includes(q)).sort((a, b) => { const x = a[k], y = b[k], none = v => v === undefined || v === ''; if (none(x) || none(y)) return none(x) - none(y) || a.hex.localeCompare(b.hex); return (typeof x === 'string' ? x.localeCompare(y) : x - y) * dir || a.hex.localeCompare(b.hex); });
}
function table() {
  if (!active || tab !== 'aircraft') return;
  const rows = reception(), f = (v, d = 0) => v === undefined ? '–' : v.toFixed(d);
  for (const h of $('ac-head').children) h.setAttribute('aria-sort', h.dataset.k === sort[0] ? sort[1] > 0 ? 'ascending' : 'descending' : 'none');
  sync($('ac-rows'), rows, r => r.hex, r => { const n = el('tr', {}, ...columns.map(() => el('td'))); n.children[5].append(el('i', { class: 'mix' }, el('i'), el('i'), el('i'))); n.onclick = () => { $('ms-find').value = r.hex; find = r.hex.toLowerCase(); go('feed'); }; return n; }, (n, r) => {
    const v = [r.hex, r.name || '–', r.type || '–', f(r.rate, 1), f(r.rssi, 1), null, `${f(r.fixed * 100)}%`, `${f(r.age, 0)} s`, r.alt === undefined ? '–' : r.alt === 0 ? 'GND' : num(r.alt), f(r.dist, 1), f(r.nic), f(r.nacp), f(r.sil), f(r.version)];
    v.forEach((x, i) => { if (x !== null) text(n.children[i], x); });
    const b = n.children[5].firstChild.children; b[0].style.flexGrow = r.es; b[1].style.flexGrow = r.sur; b[2].style.flexGrow = r.commb;
    n.children[5].title = `${r.es} ADS-B, ${r.sur} Mode S, ${r.commb} Comm-B in 30 s`;
  });
}

/* ---- one message ---- */

function pick(m) { chosen = m.id; detail = { ...m, parts: null }; sock?.send(JSON.stringify({ open: m.id })); lines(); panel(); }
const wave = s => { const b = atob(s || ''), o = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) o[i] = b.charCodeAt(i); return o; };
function panel() {
  const m = detail, box = $('in-adsb');
  if (!m) return;
  const a = plane(m.hex), wv = m.wave ? wave(m.wave) : null;
  box.replaceChildren(
    el('header', {}, el('b', { class: 'kind' }, `DF${m.df}${m.tc ? ` TC${m.tc}` : ''}`), el('h2', {}, m.topic), el('span', { class: 'gap' }), a ? el('button', { type: 'button', onclick: () => { location.hash = 'airspace'; choose(a.hex); setTimeout(() => center(a), 50); } }, 'Map') : null, el('button', { type: 'button', title: 'Show only this aircraft', onclick: () => { $('ms-find').value = m.hex; find = m.hex.toLowerCase(); go('feed'); } }, icon('filter'))),
    el('p', { class: 'says mono' }, m.v || 'Address only'),
    el('dl', { class: 'kv2' }, ...[['Aircraft', [m.hex, a?.callsign, a?.reg, a?.type].filter(Boolean).join('  ')], ['Received', `${iso(m.t)}Z`], ['RSSI', `${m.rssi.toFixed(1)} dBFS`], ['Repaired', m.fix ? `${m.fix} bit${m.fix > 1 ? 's' : ''}` : 'no'], ...(m.lat !== undefined ? [['Position', `${m.lat.toFixed(5)}, ${m.lon.toFixed(5)}`]] : [])].map(([k, v]) => el('div', {}, el('dt', {}, k), el('dd', {}, v)))),
    el('pre', {}, m.data),
    ...(m.parts ? [wv?.length ? el('canvas', { id: 'ms-wave' }) : null, el('ul', { id: 'ms-parts' }, ...m.parts.map(p => {
      const n = el('li', { style: `--c:${tint[p.group]}`, class: p.group === 'spare' ? 'spare' : '', 'data-tip': p.plain }, el('code', {}, p.bits > 1 ? `${p.from + 1}–${p.from + p.bits}` : p.from + 1), el('span', {}, p.name), el('b', {}, p.value || bits(m.data, p)));
      n.onpointerenter = () => { hot = p; pulses(m, wv); }; n.onpointerleave = () => { hot = null; pulses(m, wv); };
      return n;
    }))].filter(Boolean) : []));
  if (m.parts && wv?.length) { const c = $('ms-wave'); c.style.height = `${Math.ceil((8 + m.data.length * 4) / 40) * 58}px`; requestAnimationFrame(() => pulses(m, wv)); }
}
const bits = (hex, p) => p.bits > 14 ? '' : [...Array(p.bits)].map((_, i) => parseInt(hex[(p.from + i) >> 2], 16) >> (3 - (p.from + i & 3)) & 1).join('');
// pulses draws the message as it came out of the air, 40 microseconds a line,
// with the bit read from each pair of halves below.
function pulses(m, wv) {
  const c = $('ms-wave'); if (!c || !wv?.length) return;
  const [g, w] = fit(c), n = m.data.length * 4, us = w / 40.5, tall = 34, of = [];
  g.clearRect(0, 0, w, c.clientHeight);
  for (const p of m.parts) for (let k = 0; k < p.bits; k++) of[p.from + k] = p;
  g.textAlign = 'center'; g.font = `9.5px ${MONO}`;
  for (let r = 0; r * 40 < 8 + n; r++) {
    const base = r * 58 + tall + 4;
    g.fillStyle = '#1a272b'; g.fillRect(0, base, w, 1);
    for (let x = 0; x < w; x++) {
      const u = r * 40 + x / us; if (u > 8 + n + .2) break;
      const at = m.lead + u * 2.4, i = Math.floor(at), f = at - i, v = ((wv[i] || 0) * (1 - f) + (wv[i + 1] || 0) * f) / 255, p = u >= 8 ? of[Math.floor(u - 8)] : null;
      g.fillStyle = u < 8 ? '#e4edeb' : tint[p?.group] || '#4a5f64'; g.globalAlpha = hot ? p === hot ? 1 : .22 : .92; g.fillRect(x, base - v * tall, 1.05, Math.max(.8, v * tall));
    }
    for (let b = Math.max(0, r * 40 - 8); b < Math.min(n, (r + 1) * 40 - 8); b++) { const p = of[b]; g.fillStyle = tint[p?.group] || '#4a5f64'; g.globalAlpha = hot ? p === hot ? 1 : .3 : 1; g.fillText(parseInt(m.data[b >> 2], 16) >> (3 - (b & 3)) & 1, (b + 8.5 - r * 40) * us, base + 12); }
    if (!r) { g.globalAlpha = 1; g.fillStyle = '#7f9392'; g.fillText('preamble', 4 * us, base + 12); }
  }
  g.globalAlpha = 1;
}

/* ---- controls ---- */

function facts() {
  if (!active || !state.status) return;
  const a = state.status.adsb;
  sync($('ms-facts'), a.radio ? [['msg/s', num(a.rate)], ['aircraft', String(state.status.positions)], ['nm max', String(Math.round(state.status.range_nm))], ['dBFS noise', String(a.noise)], ['repaired', `${Math.round(a.repaired * 100)}%`]] : [['', 'No radio is tuned to 1090 MHz']], f => f[0], () => el('li', {}, el('b'), el('span')), (n, f) => { text(n.children[0], f[1]); text(n.children[1], f[0]); });
}
function go(t) {
  tab = t; store('ms-tab', t);
  for (const b of $('ms-tabs').children) b.setAttribute('aria-pressed', b.dataset.k === t);
  $('ms-feed').hidden = t !== 'feed'; $('ms-aircraft').hidden = t !== 'aircraft'; $('ms-group').hidden = $('ms-pause').hidden = $('ms-hold').hidden = t !== 'feed';
  if (t === 'feed') { $('ms-scroll').scrollTop = 0; refresh(); } else table();
}
function pause(v) { paused = v; $('ms-pause').replaceChildren(icon(v ? 'play' : 'pause'), el('span', {}, v ? 'Resume' : 'Pause')); $('ms-pause').setAttribute('aria-pressed', v); if (!v) { $('ms-scroll').scrollTop = 0; refresh(); } status(); }
export function look(hex) { find = (hex || '').toLowerCase(); $('ms-find').value = hex ? hex.toUpperCase() : ''; chosen = 0; detail = null; if (active) go('feed'); else tab = 'feed'; }
export function show(v) { if (v === active) return; active = v; open(); if (v) { facts(); go(tab); panel(); } }
export function start() {
  $('ms-tabs').append(...[['feed', 'Messages'], ['aircraft', 'Reception by aircraft']].map(([k, t]) => el('button', { type: 'button', 'data-k': k, onclick: () => go(k) }, t)));
  $('ms-group').append(...Object.entries(groups).map(([k, g]) => el('option', { value: k }, g[0]))); $('ms-group').value = group; $('ms-group').onchange = e => { group = e.target.value; store('ms-group', group); refresh(); };
  $('ms-find').oninput = e => { find = e.target.value.trim().toLowerCase(); tab === 'feed' ? refresh() : table(); };
  $('ms-pause').onclick = () => pause(!paused); pause(false);
  const s = $('ms-scroll');
  s.onscroll = () => { lines(); if (!frozen() && waiting) refresh(); status(); };
  s.onpointerenter = e => { if (e.pointerType === 'mouse') { held = true; status(); } }; s.onpointerleave = () => { held = false; if (!frozen()) refresh(); status(); };
  $('ac-head').append(...columns.map(([k, t]) => el('th', { 'data-k': k, onclick: () => { sort = [k, sort[0] === k ? -sort[1] : typeof reception()[0]?.[k] === 'string' ? 1 : -1]; store('ms-sort', sort); table(); }, ...(/nic|nacp|sil/.test(k) ? { 'data-term': 'integrity' } : {}) }, t)));
  on('status', facts);
  new ResizeObserver(() => active && lines()).observe(s);
  setInterval(table, 1000);
}
export function key(e) {
  if (e.key === ' ') pause(!paused);
  else if (tab === 'feed' && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) { if (!paused) pause(true); const i = view.findIndex(m => m.id === chosen), m = view[Math.max(0, Math.min(view.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]; if (m) { pick(m); const s = $('ms-scroll'), y = view.indexOf(m) * LINE; if (y < s.scrollTop || y > s.scrollTop + s.clientHeight - 2 * LINE) s.scrollTop = y - s.clientHeight / 2; } } else return false;
  e.preventDefault(); return true;
}
