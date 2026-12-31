// The traffic panel: every target in a table, or the arrival and departure
// sequence of the airport.
import { $, el, icon, sync, text, mmss, pad, deg, store, ago } from './util.js';
import { state, on, name, choose, phases, phase, quiet, now, seconds, filter, filterKeys, setFilter, passes } from './live.js';
import { center } from './scope.js';
import { talking, sure } from './chat.js';
import { distance, spacingNeeded, wake, wrap } from './geo.js';

let view = store('list') || 'targets', sort = store('sort') || { by: 'distance', up: true }, lost = false;
const columns = [['phase', 'PH'], ['name', 'CALLSIGN'], ['alt', 'ALT'], ['track', 'TRK'], ['gs', 'GS'], ['distance', 'NM']];
const phaseOrder = Object.keys(phases);
const value = {
  phase: a => phaseOrder.indexOf(a.phase), name, alt: a => a.on_ground ? -1 : a.alt ?? -2, track: a => a.track ?? 999, gs: a => a.gs ?? -1, distance: a => a.distance ?? 9999,
};
const gone = a => quiet(a) > 60;
export const magnetic = v => deg(wrap(v - (state.area?.declination || 0)));

/* ---- filters ---- */

const chips = {};
function buildFilters() {
  $('search').oninput = e => setFilter({ query: e.target.value.trim().toLowerCase() });
  for (const [k, id] of [['air', 'f-air'], ['ground', 'f-ground']]) $(id).onclick = () => setFilter({ [k]: !filter[k] });
  filterKeys.forEach((k, i) => {
    const p = phases[k], b = chips[k] = el('button', { type: 'button', class: 'chip', title: `${p[1]} (key ${(i + 1) % 10})`, style: `--c:${p[2]}`, onclick: () => togglePhase(k) }, el('span', {}, p[0]), el('small'));
    b.ondblclick = () => setFilter({ off: filterKeys.filter(o => o !== k) }); // only this one
    $('phases').append(b);
  });
  const lo = $('alt-lo'), hi = $('alt-hi');
  lo.value = filter.low; hi.value = Math.min(45000, filter.high);
  lo.oninput = () => { if (+lo.value > +hi.value - 1000) lo.value = +hi.value - 1000; setFilter({ low: +lo.value }); };
  hi.oninput = () => { if (+hi.value < +lo.value + 1000) hi.value = +lo.value + 1000; setFilter({ high: +hi.value >= 45000 ? 60000 : +hi.value }); };
  $('f-reset').onclick = () => { $('search').value = ''; lo.value = 0; hi.value = 45000; setFilter({ air: true, ground: true, low: 0, high: 60000, off: [], query: '' }); };
  for (const b of document.querySelectorAll('#list-tabs button')) b.onclick = () => { view = b.dataset.tab; store('list', view); draw(); };
  $('f-lost').onclick = () => { lost = !lost; draw(); };
  $('columns').append(...columns.map(([k, label]) => el('button', { type: 'button', 'data-k': k, onclick: () => { sort = { by: k, up: sort.by === k ? !sort.up : k !== 'alt' && k !== 'gs' }; store('sort', sort); draw(); } }, label)));
}
export const togglePhase = k => setFilter({ off: filter.off.includes(k) ? filter.off.filter(o => o !== k) : [...filter.off, k] });

function drawFilters() {
  const all = [...state.aircraft.values()].filter(a => !gone(a)), count = {};
  for (const a of all) { const k = a.phase === 'parked' ? 'taxi' : a.phase; count[k] = (count[k] || 0) + 1; }
  for (const k of filterKeys) { chips[k].setAttribute('aria-pressed', !filter.off.includes(k)); text(chips[k].lastChild, String(count[k] || 0)); chips[k].classList.toggle('none', !count[k]); }
  const ground = all.filter(a => a.on_ground).length;
  for (const [id, k, n] of [['f-air', 'air', all.length - ground], ['f-ground', 'ground', ground]]) { $(id).setAttribute('aria-pressed', filter[k]); text($(id).lastChild, String(n)); }
  text($('alt-text'), `${pad(filter.low / 100, 3)}–${filter.high >= 60000 ? 'UNL' : pad(filter.high / 100, 3)}`);
  $('alt').style.setProperty('--a', `${filter.low / 450}%`);
  $('alt').style.setProperty('--b', `${Math.min(100, filter.high / 450)}%`);
  const active = filter.off.length || !filter.air || !filter.ground || filter.low > 0 || filter.high < 60000 || filter.query;
  $('f-reset').hidden = !active;
}

/* ---- targets ---- */

const badge = a => { const p = phase(a); return [p[0], p[2]]; };
function row() {
  const n = el('button', { type: 'button', class: 'target' },
    el('span', { class: 'badge' }), el('span', { class: 'who' }, el('b'), el('small')), el('span', { class: 'n' }, el('b'), el('small')),
    el('span', { class: 'n' }, el('b'), el('small')), el('span', { class: 'n' }, el('b'), el('small')), el('span', { class: 'n' }, el('b'), el('small')));
  n.onclick = () => { choose(n.dataset.key); const a = state.aircraft.get(n.dataset.key); if (!a?.px) center(a); };
  return n;
}
function fill(n, a) {
  for (const k of [3, 4]) text(n.children[k].children[1], ' ');
  const [ph, who, alt, trk, gs, dist] = n.children, [code, color] = badge(a), q = quiet(a), dir = a.on_ground ? 0 : a.vrate > 250 ? 1 : a.vrate < -250 ? -1 : 0;
  n.classList.toggle('old', q > 15);
  n.setAttribute('aria-pressed', a.hex === state.selected);
  n.style.setProperty('--c', color);
  text(ph, q > 15 ? `−${ago(q).replace(' min', 'm').replace(' ', '')}` : code);
  ph.title = `${phase(a)[1]}${a.runway ? ' ' + a.runway : ''}`;
  text(who.children[0], name(a));
  const tx = talking.get(a.hex);
  n.classList.toggle('talks', !!tx);
  text(who.children[1], tx ? `TX ${(tx.freq / 1e6).toFixed(3)}${sure(tx.how) ? '' : ' ?'}` : [a.type || '?', a.runway && 'RWY ' + a.runway].filter(Boolean).join('  '));
  text(alt.children[0], a.on_ground ? 'GND' : a.alt === undefined ? '–' : String(a.alt));
  alt.children[0].className = dir > 0 ? 'rise' : dir < 0 ? 'sink' : '';
  text(alt.children[1], a.on_ground || a.sel_alt === undefined || Math.abs(a.sel_alt - a.alt) < 200 ? ' ' : `sel ${Math.round(a.sel_alt / 100) * 100}`);
  text(trk.children[0], a.track === undefined ? '–' : magnetic(a.track));
  text(gs.children[0], a.gs === undefined ? '–' : String(Math.round(a.gs)));
  text(dist.children[0], a.distance === undefined ? '–' : a.distance.toFixed(a.distance < 100 ? 1 : 0));
  text(dist.children[1], a.bearing === undefined ? '' : magnetic(a.bearing));
}
export function listed() {
  const v = value[sort.by] || value.distance, k = sort.up ? 1 : -1;
  return [...state.aircraft.values()].filter(a => gone(a) === lost && (passes(a) || a.hex === state.selected))
    .sort((a, b) => { const x = v(a), y = v(b); return (x < y ? -1 : x > y ? 1 : 0) * k || a.hex.localeCompare(b.hex); });
}
function drawTargets() {
  const list = listed(), total = [...state.aircraft.values()].filter(a => gone(a) === lost).length;
  for (const b of $('columns').children) b.setAttribute('aria-sort', b.dataset.k === sort.by ? (sort.up ? 'ascending' : 'descending') : 'none');
  text($('shown'), `${list.length} of ${total}`);
  sync($('targets'), list, a => a.hex, row, fill);
  $('nothing').hidden = list.length > 0;
  text($('nothing'), total ? 'All aircraft are hidden by the filter.' : lost ? 'No aircraft lost in the last five minutes.' : state.status?.adsb.radio || state.status?.internet ? 'No aircraft in range right now.' : 'No radio is tuned to 1090 MHz. Turn one on under Radios.');
}

/* ---- sequence ---- */

function drawSequence() {
  const h = state.area?.home, all = [...state.aircraft.values()].filter(a => !gone(a) || a.phase === 'landed'), t = now();
  const bays = [];
  if (h?.ident) {
    const byRunway = Map.groupBy(all.filter(a => a.phase === 'approach' && a.runway && a.lat !== undefined), a => a.runway);
    for (const [rwy, list] of [...byRunway].sort()) {
      const r = h.runways.find(o => o.name === rwy);
      if (!r) continue;
      const items = list.map(a => ({ a, to: distance(a.lat, a.lon, r.lat, r.lon) })).sort((x, y) => x.to - y.to);
      items.forEach((it, i) => {
        it.no = i + 1; it.eta = it.a.gs > 40 ? it.to / it.a.gs * 3600 : null;
        if (i) { it.gap = it.to - items[i - 1].to; it.need = spacingNeeded(items[i - 1].a, it.a); }
      });
      bays.push({ key: 'app' + rwy, title: `Final ${rwy}`, kind: 'arr', items });
    }
    const inbound = all.filter(a => a.phase === 'arrival').map(a => ({ a, to: a.distance, eta: a.gs > 40 && a.distance ? a.distance / a.gs * 3600 : null })).sort((x, y) => (x.to ?? 999) - (y.to ?? 999));
    bays.push({ key: 'in', title: 'Inbound', kind: 'arr', items: inbound });
    const landed = all.filter(a => a.phase === 'landed').map(a => ({ a, since: t - seconds(a.phase_since) })).sort((x, y) => x.since - y.since);
    if (landed.length) bays.push({ key: 'land', title: 'Landed', kind: 'arr', items: landed });
    const out = all.filter(a => phase(a)[3] === 'dep').map(a => ({ a, to: a.distance, since: t - seconds(a.phase_since) })).sort((x, y) => (x.to ?? 0) - (y.to ?? 0));
    bays.push({ key: 'out', title: 'Departures', kind: 'dep', items: out });
    const gnd = all.filter(a => phase(a)[3] === 'gnd').map(a => ({ a }));
    if (gnd.length) bays.push({ key: 'gnd', title: 'On the ground', kind: 'gnd', items: gnd });
  }
  sync($('bays'), bays, b => b.key, () => el('section', { class: 'bay' }, el('h3', {}, el('span'), el('small')), el('div')), (n, b) => {
    n.className = `bay ${b.kind}`;
    text(n.firstChild.firstChild, b.title);
    text(n.firstChild.lastChild, b.items.length ? String(b.items.length) : 'none');
    sync(n.lastChild, b.items, i => i.a.hex, strip, (s, i) => {
      const a = i.a, [no, who, mid, end] = s.children;
      s.style.setProperty('--c', phase(a)[2]);
      s.setAttribute('aria-pressed', a.hex === state.selected);
      text(no, i.no ? String(i.no) : phase(a)[0]);
      text(who.children[0], name(a));
      text(who.children[1], `${a.type || '?'}/${wake(a)}${a.airline ? '  ' + a.airline : ''}`);
      text(mid.children[0], a.on_ground ? a.gs === undefined ? 'GND' : `${Math.round(a.gs)} kt` : a.alt === undefined ? '–' : `${pad(a.alt / 100, 3)} ${a.gs === undefined ? '' : pad(a.gs, 3)}`);
      const gap = mid.children[1];
      gap.className = i.gap === undefined ? '' : i.gap < i.need - .3 ? 'tight' : 'ok';
      text(gap, i.gap !== undefined ? `${i.gap.toFixed(1)} nm behind` : i.since !== undefined ? `${ago(i.since)} ago` : a.sel_alt !== undefined && !a.on_ground ? `sel ${pad(a.sel_alt / 100, 3)}` : ' ');
      gap.title = i.gap === undefined ? '' : `Usual minimum behind this type: ${i.need} nm`;
      text(end.children[0], i.to === undefined ? '' : i.to.toFixed(1));
      text(end.children[1], i.eta ? mmss(i.eta) : i.to === undefined ? '' : 'nm');
    });
  });
}
const strip = () => {
  const n = el('button', { type: 'button', class: 'strip' }, el('span', { class: 'no' }), el('span', { class: 'who' }, el('b'), el('small')), el('span', { class: 'mid' }, el('b'), el('small')), el('span', { class: 'n' }, el('b'), el('small')));
  n.onclick = () => { choose(n.dataset.key); const a = state.aircraft.get(n.dataset.key); if (!a?.px) center(a); };
  return n;
};

function draw() {
  if (document.body.dataset.view !== 'airspace' || $('list').hidden) return;
  for (const b of document.querySelectorAll('#list-tabs button')) b.setAttribute('aria-selected', b.dataset.tab === view);
  $('targets-view').hidden = view !== 'targets';
  $('bays').hidden = view !== 'sequence';
  $('events-view').hidden = view !== 'events';
  if (view !== 'targets') text($('shown'), '');
  $('f-lost').setAttribute('aria-pressed', lost);
  drawFilters();
  if (view === 'targets') drawTargets(); else if (view === 'sequence') drawSequence();
}

// step selects the next or previous aircraft in the order of the list.
export function step(d) {
  const l = listed();
  if (!l.length) return;
  const i = l.findIndex(a => a.hex === state.selected), a = l[i < 0 ? (d > 0 ? 0 : l.length - 1) : (i + d + l.length) % l.length];
  choose(a.hex);
  if (!a.px) center(a);
}

export function start() {
  buildFilters();
  on('selected', hex => { $('list').hidden = !!hex; $('flight').hidden = !hex; draw(); });
  on('filter replay', draw);
  setInterval(draw, 500);
}
