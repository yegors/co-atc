// Entry point: navigation, the top bar and the keyboard.
import { $, el, icon, text, store, typing } from './util.js';
import { state, on, emit, start, now, realNow, choose, filter, filterKeys, setFilter } from './live.js';
import * as scope from './scope.js';
import * as traffic from './traffic.js';
import * as flight from './flight.js';
import * as alerts from './alerts.js';
import * as chat from './chat.js';
import * as deck from './deck.js';
import * as wx from './wx.js';
import * as replay from './replay.js';
import * as tools from './tools.js';
import * as radios from './radios.js';
import * as tip from './tip.js';
import * as assistant from './assistant.js';
import * as settings from './settings.js';

const views = { airspace: ['Airspace', 'target'], radios: ['Radios', 'radio'], settings: ['Setup', 'settings'] };
const view = () => document.body.dataset.view;

function show(v) {
  if (!views[v]) v = 'airspace';
  document.body.dataset.view = v;
  document.title = `${views[v][0]} · co-atc`;
  for (const b of $('nav').children) b.setAttribute('aria-current', b.dataset.key === v ? 'page' : 'false');
  radios.show(v === 'radios');
  settings.show(v === 'settings');
  emit('view', v);
}
for (const [k, [label, i]] of Object.entries(views)) $('nav').append(el('a', { href: '#' + k, 'data-key': k, title: label }, icon(i), el('span', {}, label)));
addEventListener('hashchange', () => show(location.hash.slice(1)));

function bar() {
  const s = state.status, d = new Date(now() * 1000);
  wx.header();
  text($('utc'), d.toISOString().slice(11, 19));
  text($('local'), d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false }));
  const problems = [];
  if (!state.online) problems.push('Reconnecting…');
  else if (s) {
    if (!s.adsb.radio && !s.internet) problems.push('No ADS-B radio');
    for (const r of state.radios) if (r.enabled && r.health.state !== 'running' && r.health.state !== 'starting') problems.push(`${r.label || r.name}: ${r.health.state === 'missing' ? 'not connected' : r.health.error || r.health.state}`);
    if (s.speech_error) problems.push('Transcription paused');
  }
  const h = $('health');
  h.classList.toggle('bad', problems.length > 0);
  text(h.lastChild, problems[0] || (s ? `${s.positions} aircraft${s.internet ? ' (internet)' : ''}` : ''));
  h.title = problems.join('\n') || (s ? `${s.adsb.rate} messages a second, farthest aircraft ${s.range_nm} nm` : '');
}

const fold = open => { document.body.classList.toggle('no-side', !open); $('fold').replaceChildren(icon(open ? 'right' : 'left')); $('fold').setAttribute('aria-label', open ? 'Hide the panel' : 'Show the panel'); store('side', open); };
fold(store('side') ?? true);
$('fold').onclick = () => fold(document.body.classList.contains('no-side'));
$('wx-close').append(icon('close'));

const cycle = (list, v) => list[(list.indexOf(v) + 1) % list.length];
function airspaceKey(e) {
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key, pan = (x, y) => { scope.map.x += x / scope.map.size; scope.map.y += y / scope.map.size; scope.follow.on = false; };
  if (/^[0-9]$/.test(k)) { traffic.togglePhase(filterKeys[(+k + 9) % 10]); return true; }
  const act = {
    Escape: () => { tools.closePops() || (!$('place').hidden && ($('place').hidden = true)) || wx.closeWx() || deck.closeComms() || assistant.close() || scope.clearRulers() || (state.selected ? choose(null) : state.replay && replay.toggleReplay()); },
    Tab: () => traffic.step(e.shiftKey ? -1 : 1), '/': () => { fold(true); choose(null); $('search').focus(); },
    a: () => setFilter({ air: !filter.air }), g: () => setFilter({ ground: !filter.ground }), f: flight.toggleFollow, h: scope.home, m: () => scope.setTool('ruler'), r: replay.toggleReplay, c: tools.nextBase, '?': tools.help,
    l: () => scope.setCfg({ labels: cycle([0, 1, 2, 3], scope.cfg.labels) }), v: () => scope.setCfg({ vector: cycle([0, .5, 1, 2, 5], scope.cfg.vector) }),
    ArrowLeft: () => pan(-80, 0), ArrowRight: () => pan(80, 0), ArrowUp: () => pan(0, -80), ArrowDown: () => pan(0, 80),
    '+': () => scope.map.zoomAt(scope.map.w / 2, scope.map.h / 2, .5), '=': () => scope.map.zoomAt(scope.map.w / 2, scope.map.h / 2, .5), '-': () => scope.map.zoomAt(scope.map.w / 2, scope.map.h / 2, -.5),
  }[k];
  if (!act) return false;
  act();
  return true;
}
addEventListener('keydown', e => {
  if (e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open]')) return;
  if (typing(e)) { if (e.key === 'Escape') e.target.blur(); return; }
  if (e.target.matches?.('input[type=range]') && e.key.startsWith('Arrow')) return;
  // Buttons keep Space and Enter; Tab moves the focus unless the scope has it.
  const free = e.target === document.body || e.target.tagName === 'CANVAS';
  if (e.key === 'Tab' && !free || (e.key === ' ' || e.key === 'Enter') && !free) return;
  if (e.key === 'Escape' && view() !== 'airspace' && wx.closeWx()) return;
  if (view() === 'radios') { radios.key(e); return; }
  if (view() !== 'airspace') return;
  if (e.key === ' ') { if (assistant.enabled()) { e.preventDefault(); if (!e.repeat) assistant.talk(); } return; }
  if (airspaceKey(e)) e.preventDefault();
});
addEventListener('keyup', e => { if (e.key === ' ') assistant.release(); });
addEventListener('blur', () => assistant.release());

on('area', a => { text($('station'), a.home.ident ? a.home.iata || a.home.ident : ''); $('station').title = a.home.name || ''; $('welcome').hidden = !!a.home.ident; });
tip.start(); chat.start();
for (const m of [scope, traffic, flight, alerts, deck, wx, replay, tools, radios, assistant, settings]) m.start();
show(location.hash.slice(1));
start();
bar();
setInterval(bar, 500);
