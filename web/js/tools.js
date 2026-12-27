// Tools beside the scope: layers, display options, what lies under the
// pointer, and the keyboard.
import { $, el, icon, text, api, deg, mhz, toast } from './util.js';
import { state, on, emit, trail, setTrail } from './live.js';
import { cfg, setCfg, map, home, setTool, credits, freqText, show, detail } from './scope.js';
import { bearing, distance, inMorse, wrap } from './geo.js';
import { toggleReplay } from './replay.js';
import { tuneTo } from './radios.js';

/* ---- layers ---- */

const bases = [['dark', 'Dark'], ['scope', 'Scope'], ['light', 'Light'], ['satellite', 'Satellite'], ['sectional', 'VFR sectional'], ['terminal', 'VFR terminal'], ['low', 'IFR low'], ['high', 'IFR high']];
const minZoom = { sectional: 7, terminal: 9, low: 6, high: 4 };
const range = (key, max = 1) => el('input', { type: 'range', min: 0, max, step: .05, value: cfg[key], ariaLabel: 'Strength', 'data-k': key, oninput: e => setCfg({ [key]: +e.target.value }) });
const check = (key, label, extra) => el('div', { class: 'opt' }, el('label', {}, el('input', { type: 'checkbox', checked: cfg[key], 'data-k': key, onchange: e => setCfg({ [key]: e.target.checked }) }), label), extra || null);
const pick = (key, label, options, get = () => cfg[key], set = v => setCfg({ [key]: v })) => el('div', { class: 'opt' }, el('span', {}, label), el('div', { class: 'seg', role: 'group', ariaLabel: label }, ...options.map(([v, t]) => el('button', { type: 'button', 'aria-pressed': get() === v, onclick: e => { set(v); for (const b of e.target.parentNode.children) b.setAttribute('aria-pressed', b === e.target); } }, t))));

function layers() {
  $('layers').replaceChildren(
    el('h3', {}, 'Map'),
    el('div', { class: 'bases' }, ...bases.map(([k, label]) => el('button', { type: 'button', 'aria-pressed': cfg.base === k, class: `base-${k}`, onclick: () => { setCfg({ base: k }); if (map.zoom < (minZoom[k] || 0)) show(...map.center, minZoom[k] + 1); layers(); } }, el('i'), label))),
    minZoom[cfg.base] ? check('night', 'Night colours for charts') : '',
    el('div', { class: 'opt' }, el('span', {}, 'Dim the map'), range('dim', .8)),
    el('h3', {}, 'Weather and airspace'),
    check('radar', 'Rain radar, US', range('radarOp')), check('canada', 'Rain radar, Canada', range('canadaOp')), check('clouds', 'Clouds, infrared', range('cloudsOp')),
    check('airspace', 'Airspace', range('airspaceOp')), check('stations', 'Wind and flight category'),
    el('h3', {}, 'Chart'),
    el('div', { class: 'pairs' }, check('airports', 'Airports'), check('navaids', 'Navaids'), check('heliports', 'Heliports'), check('strips', 'Other runways'), check('rings', 'Range rings'), check('rose', 'Compass'), check('names', 'Place names'), check('surface', 'Taxiways, gates')),
    pick('lines', 'Final approach lines', [['off', 'Off'], ['used', 'In use'], ['all', 'All']]),
  );
}
function display() {
  $('display').replaceChildren(
    pick('labels', 'Data blocks', [[0, 'Off'], [1, 'Small'], [2, 'Normal'], [3, 'Full']]),
    pick('vector', 'Speed vector', [[0, 'Off'], [.5, '30 s'], [1, '1 min'], [2, '2 min'], [5, '5 min']]),
    pick('trail', 'Trail', [[0, 'Off'], [1, '1'], [3, '3'], [10, '10'], [30, '30 min']], () => trail.minutes, setTrail),
    pick('symbol', 'Symbols', [['plane', 'Aircraft'], ['radar', 'Radar']]),
    pick('color', 'Colour by', [['altitude', 'Altitude'], ['phase', 'Phase']]),
    check('conflicts', 'Warn when aircraft get close'),
    el('p', { class: 'note' }, 'Drag a data block to move it. Shift and drag anywhere to measure.'));
}

const pops = { layers, display };
export function togglePop(id) {
  if (id && $(id).hidden) emit('pop', 'tools');
  for (const k in pops) {
    const open = k === id && $(k).hidden;
    if (open) pops[k]();
    $(k).hidden = !open;
    $(`t-${k}`).setAttribute('aria-expanded', open);
  }
}
export const closePops = () => { const any = Object.keys(pops).some(k => !$(k).hidden); if (any) togglePop(null); return any; };

/* ---- places ---- */

const kinds = { large_airport: 'Large airport', medium_airport: 'Airport', small_airport: 'Airfield', heliport: 'Heliport', seaplane_base: 'Seaplane base' };
function where(p) {
  const h = state.area?.home;
  return h?.ident ? `${distance(h.lat, h.lon, p.lat, p.lon).toFixed(1)} nm, ${deg(wrap(bearing(h.lat, h.lon, p.lat, p.lon) - state.area.declination))} from ${h.iata || h.ident}` : '';
}
const tuneButton = (hz, label) => el('button', { type: 'button', class: 'link', title: 'Listen on a radio', onclick: () => tuneTo(hz) }, label);
function place(p) {
  const box = $('place');
  box.hidden = !p;
  if (!p) return;
  const it = p.it, rows = [];
  let title = it.ident, sub = '';
  if (p.kind === 'airport') {
    sub = `${it.name}${it.city && !it.name.includes(it.city) ? ', ' + it.city : ''}`;
    rows.push(el('p', {}, `${kinds[it.kind] || it.kind}, elevation ${Math.round(it.elevation_ft)} ft`));
    const strips = (it.runways || []).filter((r, i) => i % 2 === 0);
    if (strips.length) rows.push(el('dl', {}, ...strips.map(r => el('div', {}, el('dt', {}, `${r.name}/${it.runways[it.runways.indexOf(r) + 1]?.name || ''}`), el('dd', {}, `${Math.round(r.length_ft).toLocaleString('en-US')} × ${Math.round(r.width_ft)} ft`)))));
    if (it.frequencies?.length) rows.push(el('dl', {}, ...it.frequencies.map(f => el('div', {}, el('dt', { title: f.name }, f.type), el('dd', {}, tuneButton(f.mhz * 1e6, f.mhz.toFixed(3)))))));
  } else if (p.kind === 'navaid') {
    sub = `${it.name} ${it.type}`;
    rows.push(el('p', { class: 'morse' }, inMorse(it.ident)), el('p', {}, it.khz >= 100000 ? tuneButton(it.khz * 1000, `${freqText(it)} MHz`) : `${freqText(it)} kHz`));
    const day = t => new Date(t).toISOString().slice(0, 16).replace('T', ' ') + 'Z';
    for (const o of it.outages || []) rows.push(el('p', { class: o.active ? 'warn' : 'note' }, `${o.part} out of service ${o.active ? '' : `from ${day(o.from)} `}${o.permanent ? 'permanently' : o.to ? `until ${o.estimated ? 'about ' : ''}${day(o.to)}` : ''} (${o.notam})`));
  } else if (p.kind === 'station') { sub = it.category || ''; rows.push(el('p', { class: 'raw' }, it.metar)); }
  else { title = `${Math.abs(it.lat).toFixed(4)}${it.lat < 0 ? 'S' : 'N'} ${Math.abs(it.lon).toFixed(4)}${it.lon < 0 ? 'W' : 'E'}`; }
  if (p.kind === 'point' && state.area?.navaids?.length) { const n = [...state.area.navaids].filter(o => o.type.startsWith('VOR')).sort((a, b) => distance(it.lat, it.lon, a.lat, a.lon) - distance(it.lat, it.lon, b.lat, b.lon))[0]; if (n) rows.push(el('p', {}, `${distance(n.lat, n.lon, it.lat, it.lon).toFixed(1)} nm, ${deg(wrap(bearing(n.lat, n.lon, it.lat, it.lon) - state.area.declination))} from ${n.ident}`)); }
  box.replaceChildren(el('header', {}, el('b', {}, title), el('button', { type: 'button', class: 'tool', 'aria-label': 'Close', onclick: () => emit('place', null) }, icon('close'))), sub ? el('p', { class: 'sub' }, sub) : '', el('p', { class: 'note' }, where(it)), ...rows);
  const w = $('airspace').clientWidth, h = $('airspace').clientHeight;
  box.style.left = `${Math.max(60, Math.min(p.x + 14, w - box.offsetWidth - 12))}px`;
  box.style.top = `${Math.max(8, Math.min(p.y - 20, h - box.offsetHeight - 8))}px`;
}

export function start() {
  const rail = [
    ['t-layers', 'layers', 'Map and layers', () => togglePop('layers')], ['t-display', 'tag', 'Aircraft display', () => togglePop('display')], ['t-ruler', 'ruler', 'Measure (M)', () => setTool('ruler')], ['t-replay', 'history', 'Replay (R)', toggleReplay], null,
    ['t-in', 'plus', 'Zoom in (+)', () => map.zoomAt(map.w / 2, map.h / 2, .7)], ['t-out', 'minus', 'Zoom out (−)', () => map.zoomAt(map.w / 2, map.h / 2, -.7)], ['t-home', 'home', 'Back to the airport (H)', home], null, ['t-help', 'help', 'Keyboard (?)', help]];
  $('rail').append(...rail.map(r => r ? el('button', { type: 'button', id: r[0], class: 'tool', title: r[2], 'aria-label': r[2], onclick: r[3] }, icon(r[1])) : el('hr')));
  on('tool', t => $('t-ruler').setAttribute('aria-pressed', t === 'ruler'));
  on('replay', () => $('t-replay').setAttribute('aria-pressed', !!state.replay));
  on('place', place);
  on('pop', who => { if (who !== 'tools') togglePop(null); });
  on('moved', () => { if (!$('place').hidden) $('place').hidden = true; });
  on('cfg', () => text($('credit'), credits()));
  text($('credit'), credits());
}

const keys = [['Tab, Shift Tab', 'Next or previous aircraft'], ['Esc', 'Close, or drop the selection'], ['/', 'Search'], ['1 to 9, 0', 'Show or hide a flight phase'], ['A, G', 'Show or hide aircraft in the air, on the ground'], ['F', 'Follow the selected aircraft'], ['H', 'Back to the airport'], ['L', 'Data block size'], ['V', 'Speed vector length'], ['C', 'Next map'], ['M', 'Measure'], ['R', 'Replay'], ['Space, held', 'Talk to the assistant'], ['+ − and arrows', 'Move the map'], ['Shift and drag', 'Measure at once'], ['Right click', 'Position and nearest beacon']];
export function help() {
  const d = el('dialog', { class: 'help' }, el('h2', {}, 'Keyboard and mouse'), el('dl', {}, ...keys.map(([k, v]) => el('div', {}, el('dt', {}, k), el('dd', {}, v)))), el('footer', {}, el('button', { type: 'button', class: 'primary', onclick: () => d.close() }, 'Close')));
  d.onclose = () => d.remove();
  document.body.append(d); d.showModal();
}
export function nextBase() { const i = bases.findIndex(b => b[0] === cfg.base), k = bases[(i + 1) % bases.length]; setCfg({ base: k[0] }); if (map.zoom < (minZoom[k[0]] || 0)) show(...map.center, minZoom[k[0]] + 1); toast(k[1], 'info'); if (!$('layers').hidden) layers(); }
