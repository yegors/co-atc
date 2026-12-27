// Alerts: aircraft too close to each other, emergencies, and what is
// happening at the airport. Conflict warnings are advisory: they come from
// ADS-B positions, not from radar.
import { $, el, sync, text, ago, toast } from './util.js';
import { state, on, now, name, choose, phase, emergency, seconds, live } from './live.js';
import { setConflicts, conflicts, cfg, center } from './scope.js';
import { closest } from './geo.js';

const items = new Map(), was = new Map();
export const events = new Map();
let muted = false;

function add(key, hex, code, words, color, hold = 60) {
  items.delete(key);
  items.set(key, { key, hex, code, words, color, until: performance.now() + hold * 1000 });
  while (items.size > 6) items.delete(items.keys().next().value);
}

// Both flying, neither on final approach together nor just off the ground.
function check() {
  const h = state.area?.home, t = now(), found = [];
  const list = !cfg.conflicts || state.replay ? [] : [...state.aircraft.values()].filter(a => a.lat !== undefined && !a.on_ground && a.alt !== undefined && t - a.posAt < 12 && a.alt - (h?.elevation_ft || 0) > 1200 && a.gs > 60);
  for (let i = 0; i < list.length; i++) for (let j = i + 1; j < list.length; j++) {
    const a = list[i], b = list[j];
    if (Math.abs(a.lat - b.lat) > .5 || Math.abs(a.lon - b.lon) > .7 || Math.abs(a.alt - b.alt) > 6000) continue;
    if (a.phase === 'approach' && b.phase === 'approach') continue;
    const c = closest(a, b), side = Math.min(a.alt, b.alt) > 18000 ? 4.5 : 2.8;
    const present = c.now < side && Math.abs(c.vertical) < 800;
    if (!present && !(c.t < 75 && c.near < side * .8 && Math.abs(c.verticalNear) < 800)) continue;
    const pair = [a.hex, b.hex].sort(), key = pair.join();
    const old = conflicts.find(o => o.key === key), hits = Math.min(9, (old?.hits || 0) + 1);
    found.push({ key, pair, hits, text: present ? `${c.now.toFixed(1)}nm ${Math.round(Math.abs(c.vertical) / 100) * 100}ft` : `${c.near.toFixed(1)}nm in ${Math.round(c.t)}s` });
    if (hits === 4) add('c' + key, a.hex, 'CONFLICT', `${name(a)} and ${name(b)}`, '#ff5c5c', 45);
  }
  setConflicts(found);
}
// Only warnings that persist are drawn; see scope.js.

function watch() {
  for (const a of live.aircraft.values()) {
    const p = was.get(a.hex);
    was.set(a.hex, a.phase);
    const e = emergency(a);
    if (e && !items.has('e' + a.hex)) add('e' + a.hex, a.hex, e, `${name(a)} squawks ${a.squawk}`, '#ff5c5c', 300);
    if (p && p !== a.phase && ['approach', 'arrival', 'departure'].includes(a.phase)) add('p' + a.hex, a.hex, phase(a)[0], `${name(a)}${a.runway ? ' ' + a.runway : ''}`, phase(a)[2]);
  }
  for (const k of was.keys()) if (!live.aircraft.has(k)) was.delete(k);
}

function draw() {
  const t = performance.now();
  for (const [k, v] of items) if (v.until < t) items.delete(k);
  $('alerts').hidden = !items.size || muted || !!state.replay;
  sync($('alerts'), [...items.values()].reverse(), i => i.key, i => el('button', { type: 'button', onclick: () => { if (state.aircraft.has(i.hex)) { choose(i.hex); center(state.aircraft.get(i.hex)); } } }, el('b'), el('span')), (n, i) => {
    n.style.setProperty('--c', i.color);
    n.classList.toggle('red', i.color === '#ff5c5c');
    text(n.children[0], i.code); text(n.children[1], i.words);
  });
}

function drawEvents() {
  const list = [...events.values()].sort((a, b) => b.id - a.id).slice(0, 150);
  $('events-none').hidden = list.length > 0;
  sync($('events'), list, e => e.id, e => el('li', { class: e.kind }, el('time', { title: e.at }, new Date(e.at).toISOString().slice(11, 16) + 'Z'), el('button', { type: 'button', class: 'link', onclick: () => state.aircraft.has(e.hex) ? choose(e.hex) : toast('That aircraft is out of range', 'info') }, e.callsign || e.hex?.toUpperCase()),
    el('span', {}, ({ landing: 'landed', takeoff: 'took off', 'go-around': 'went around', emergency: e.text })[e.kind] || e.text, e.runway && e.kind !== 'emergency' ? ` ${e.runway}` : '', e.inferred ? el('small', { title: 'Concluded from its path; the moment itself was not received' }, ' inferred') : null)), () => {});
}

export function start() {
  on('event', e => {
    events.set(e.id, e); drawEvents();
    const c = { landing: ['LANDED', '#38d6c6'], takeoff: ['T/O', '#ff8f45'], 'go-around': ['GO-AROUND', '#ff5c5c'] }[e.kind];
    if (c) add('p' + e.hex, e.hex, c[0], `${e.callsign || ''} ${e.runway || ''}`, c[1], e.kind === 'go-around' ? 180 : 60);
  });
  on('online', async () => { if (!state.online) return; try { for (const e of await (await fetch('/api/events?limit=150')).json()) events.set(e.id, e); drawEvents(); } catch { /* later */ } });
  setInterval(() => { if (document.hidden) return; check(); watch(); draw(); }, 1000);
}
