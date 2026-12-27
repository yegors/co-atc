// The aircraft list, grouped like strips on a controller's desk, and the card
// of the selected aircraft.
import { $, el, icon, sync, text, ago, altitude, num, clock } from './util.js';
import { state, on, name, choose, phases, quiet, now, seconds } from './live.js';
import { heightColor, center, follow } from './airspace.js';

const groups = [['arr', 'Arrivals'], ['dep', 'Departures'], ['gnd', 'On the ground'], ['ovr', 'Passing']];
const folded = new Set();
let query = '';

const trend = a => a.vrate > 250 ? '↑' : a.vrate < -250 ? '↓' : '';

function matches(a) {
  if (!query) return true;
  return [a.callsign, a.reg, a.type, a.type_name, a.airline, a.squawk, a.hex, a.phase, a.runway && 'rwy' + a.runway].some(v => v?.toLowerCase().includes(query));
}

function drawList() {
  const rows = [], all = [...state.aircraft.values()].filter(a => quiet(a) < 90 || a.phase === 'landed').filter(matches);
  for (const [key, title] of groups) {
    const list = all.filter(a => (phases[a.phase]?.[1] || 'ovr') === key);
    if (!list.length) continue;
    rows.push({ key: 'g' + key, group: key, title, count: list.length });
    if (folded.has(key) && !query) continue;
    list.sort((a, b) => (a.phase === 'approach' ? 0 : 1) - (b.phase === 'approach' ? 0 : 1) || (a.distance ?? 999) - (b.distance ?? 999) || a.hex.localeCompare(b.hex));
    for (const a of list) rows.push({ key: a.hex, a });
  }
  $('no-aircraft').hidden = rows.length > 0;
  text($('no-aircraft'), query ? 'No aircraft match.' : state.status?.adsb.radio || state.status?.internet ? 'No aircraft in range right now.' : 'No radio is tuned to 1090 MHz. Turn one on under Radios.');
  sync($('strips'), rows, r => r.key, r => r.group ? groupRow(r) : strip(), (n, r) => {
    if (r.group) {
      n.setAttribute('aria-expanded', !folded.has(r.group));
      text(n.children[1], r.title);
      text(n.children[2], String(r.count));
      return;
    }
    const a = r.a, p = phases[a.phase] || phases.new;
    n.className = `strip ${p[1]}${quiet(a) > 20 ? ' old' : ''}`;
    n.setAttribute('aria-pressed', a.hex === state.selected);
    const [who, what, high, far] = n.children;
    text(who.children[0], name(a));
    text(who.children[1], [a.type, a.airline || a.owner].filter(Boolean).join(' · ') || 'Unknown type');
    text(what, a.runway ? `${p[0]} ${a.runway}` : p[0]);
    text(high.children[0], a.on_ground ? 'Ground' : a.alt === undefined ? '–' : altitude(a.alt) + trend(a));
    high.children[0].style.color = a.on_ground ? '' : heightColor(a.alt);
    text(high.children[1], a.gs === undefined ? '' : `${Math.round(a.gs)} kt`);
    text(far.children[0], a.distance === undefined ? '–' : a.distance.toFixed(a.distance < 10 ? 1 : 0));
    text(far.children[1], 'nm');
  });
}

function groupRow(r) {
  return el('button', { class: 'fold', type: 'button', onclick: () => { folded.has(r.group) ? folded.delete(r.group) : folded.add(r.group); drawList(); } }, icon('right'), el('span'), el('span', { class: 'count' }));
}

const strip = () => {
  const n = el('button', { type: 'button' },
    el('span', { class: 'who' }, el('b'), el('small')), el('span', { class: 'phase' }),
    el('span', { class: 'pair' }, el('b'), el('small')), el('span', { class: 'pair' }, el('b'), el('small')));
  n.onclick = () => { choose(n.dataset.key); center(state.aircraft.get(n.dataset.key)); };
  return n;
};

/* ---- card ---- */

const fact = label => { const v = el('dd'); return { v, row: el('div', {}, el('dt', {}, label), v) }; };
const facts = {
  alt: fact('Altitude'), speed: fact('Ground speed'), vrate: fact('Vertical speed'), track: fact('Track'),
  sel: fact('Selected altitude'), air: fact('Airspeed'), dist: fact('From airport'), squawk: fact('Squawk'),
};
let path = null;

function buildCard() {
  $('card').append(
    el('header', {}, el('div', {}, el('h2', { id: 'c-name' }), el('p', { id: 'c-kind' })),
      el('button', { class: 'tool', id: 'c-follow', title: 'Keep in view', 'aria-label': 'Keep in view', onclick: () => { follow.on = !follow.on; drawCard(); } }, icon('target')),
      el('button', { class: 'tool', title: 'Close', 'aria-label': 'Close', onclick: () => choose(null) }, icon('close'))),
    el('p', { id: 'c-phase' }),
    el('canvas', { id: 'c-profile', role: 'img', ariaLabel: 'Altitude over time' }),
    el('dl', {}, ...Object.values(facts).map(f => f.row)),
    el('div', { id: 'c-said' }),
    el('p', { id: 'c-foot' }));
}

const angle = v => `${String(Math.round(v) % 360 || 360).padStart(3, '0')}°`;

function drawCard() {
  const a = state.aircraft.get(state.selected), card = $('card');
  card.hidden = !a;
  if (!a) return;
  const p = phases[a.phase] || phases.new;
  text($('c-name'), name(a));
  text($('c-kind'), [a.airline, a.type_name || a.type, a.callsign && a.reg].filter(Boolean).join(' · ') || 'Nothing on record for this aircraft');
  text($('c-phase'), `${p[0]}${a.runway ? ' runway ' + a.runway : ''}${a.phase_since ? `, ${ago(now() - seconds(a.phase_since))}` : ''}`);
  $('c-phase').className = p[1];
  $('c-follow').setAttribute('aria-pressed', follow.on);
  const set = (f, v) => { facts[f].row.hidden = v === null; if (v !== null) text(facts[f].v, v); };
  set('alt', a.on_ground ? 'On the ground' : a.alt === undefined ? 'Not reported' : altitude(a.alt));
  set('speed', a.gs === undefined ? 'Not reported' : `${Math.round(a.gs)} kt`);
  set('vrate', a.vrate === undefined || a.on_ground ? null : `${a.vrate > 0 ? '+' : ''}${num(a.vrate)} ft/min`);
  set('track', a.track === undefined ? null : angle(a.track));
  set('sel', a.sel_alt === undefined || a.on_ground ? null : altitude(Math.round(a.sel_alt / 100) * 100));
  set('air', a.ias !== undefined ? `${Math.round(a.ias)} kt IAS${a.mach ? `, M${a.mach.toFixed(2)}` : ''}` : a.tas !== undefined ? `${Math.round(a.tas)} kt TAS` : null);
  set('dist', a.distance === undefined ? 'Position unknown' : `${a.distance.toFixed(1)} nm, ${angle(a.bearing)}`);
  set('squawk', a.squawk || null);
  text($('c-foot'), `${a.source === 'internet' ? `Internet data, ${ago(quiet(a))} old.` : `Heard ${ago(quiet(a))} ago, ${a.signal.toFixed(0)} dBFS.`} Address ${a.hex.toUpperCase()}${a.owner && a.owner !== a.airline ? `. Owner: ${a.owner}` : ''}`);
}

function drawProfile() {
  const c = $('c-profile'), pts = (path || []).filter(p => p[3] !== null);
  c.hidden = pts.length < 4;
  if (c.hidden || !c.clientWidth) return;
  const dpr = devicePixelRatio, w = c.width = c.clientWidth * dpr, h = c.height = c.clientHeight * dpr, g = c.getContext('2d');
  const t0 = pts[0][0], t1 = pts[pts.length - 1][0], top = Math.max(2000, ...pts.map(p => p[3])) * 1.1;
  const x = t => (t - t0) / (t1 - t0 || 1) * w, y = v => h - 14 * dpr - Math.max(0, v) / top * (h - 20 * dpr);
  g.lineWidth = 1.8 * dpr;
  for (let i = 1; i < pts.length; i++) {
    if (pts[i][0] - pts[i - 1][0] > 90) continue;
    g.strokeStyle = heightColor(pts[i][3]);
    g.beginPath(); g.moveTo(x(pts[i - 1][0]), y(pts[i - 1][3])); g.lineTo(x(pts[i][0]), y(pts[i][3])); g.stroke();
  }
  g.fillStyle = '#7f9294';
  g.font = `${10.5 * dpr}px system-ui`;
  g.fillText(clock(t0 * 1000).slice(0, 5), 0, h - 2 * dpr);
  g.textAlign = 'right';
  g.fillText(clock(t1 * 1000).slice(0, 5), w, h - 2 * dpr);
}

export function start() {
  buildCard();
  $('search').oninput = e => { query = e.target.value.trim().toLowerCase(); drawList(); };
  on('selected', hex => { path = null; follow.on = false; $('c-profile').hidden = true; drawCard(); drawList(); if (hex) document.querySelector(`#strips [data-key="${hex}"]`)?.scrollIntoView({ block: 'nearest' }); });
  on('path', p => { path = p; drawCard(); drawProfile(); });
  setInterval(() => { if (document.body.dataset.view === 'airspace') { drawList(); drawCard(); } }, 500);
}
