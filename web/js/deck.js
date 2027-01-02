// The radio strip below the scope: one unit per group of channels, and the
// log of what was said on them.
import { $, el, icon, sync, text, mhz, ago } from './util.js';
import { state, on, emit, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import * as chat from './chat.js';

export const said = new Map();
let open = null, query = '';
const unread = {}, units = () => {
  // Main channels, and others while they are monitored. The Radios page has all.
  const g = Map.groupBy(state.receivers.filter(r => !r.temp && (!r.minor || audio.listening.has(r.id))), r => r.group || 'Other');
  for (const l of g.values()) l.sort((a, b) => a.freq - b.freq);
  const free = state.receivers.filter(r => r.temp && audio.temp.has(r.id) && audio.listening.has(r.id)); // from the dial of the Radios page
  return [...g, ...(free.length ? [['Receiver', free]] : [])];
};
export const short = hz => mhz(hz).replace(/0$/, '');
let heights = new Map(); // SNR of the open channels, ten times a second
const snr = r => Math.max(0, heights.get(r.id) ?? r.signal - r.noise);
const fill = (n, r) => { const v = r ? Math.round(Math.min(100, snr(r) * 2.5)) / 100 : 0; if (n.level !== v) n.style.transform = `scaleX(${n.level = v})`; };
function meters() {
  if (document.body.dataset.view === 'airspace') for (const n of $('units').children) fill(n.querySelector('.meter i'), n.list.filter(r => r.open).sort((a, b) => snr(b) - snr(a))[0]);
  if (open) for (const n of $('comms-channels').children) { const r = state.receivers.find(x => x.id === +n.dataset.key); fill(n.querySelector('.meter i'), r?.open && r); }
}

function unit() {
  const n = el('section', { class: 'unit' },
    el('button', { type: 'button', class: 'main' }, el('span', { class: 'lamp' }), el('span', { class: 'what' }, el('b'), el('small')), el('span', { class: 'freq' }), el('span', { class: 'meter' }, el('i')), el('span', { class: 'since' })),
    el('button', { type: 'button', class: 'more', 'aria-haspopup': 'dialog' }, icon('chat'), el('em')));
  n.children[0].onclick = () => { const ids = n.list.map(r => r.id); audio.set(ids, !ids.some(i => audio.listening.has(i))); };
  n.children[1].onclick = () => toggle(n.dataset.key);
  return n;
}

function draw() {
  if (document.body.dataset.view !== 'airspace') return;
  sync($('units'), units(), ([g]) => g, unit, (n, [g, list]) => {
    n.list = list;
    const on = list.filter(r => audio.listening.has(r.id)), talking = list.filter(r => r.open).sort((a, b) => snr(b) - snr(a))[0];
    const recent = talking || [...list].sort((a, b) => (b.last_heard ? seconds(b.last_heard) : 0) - (a.last_heard ? seconds(a.last_heard) : 0))[0];
    const [lamp, what, freq, meter, since] = n.children[0].children;
    n.classList.toggle('open', !!talking);
    n.classList.toggle('on', on.length > 0);
    n.classList.toggle('dead', !list.some(r => r.source));
    n.children[0].setAttribute('aria-pressed', on.length > 0);
    n.children[0].title = on.length ? 'Listening. Click to mute' : 'Click to listen';
    lamp.className = 'lamp';
    text(what.children[0], g);
    const who = talking && chat.onChannel.get(talking.id);
    text(what.children[1], who?.role ? (who.role === 'atc' ? 'ATC speaking' : `${who.from_name || 'Aircraft'} speaking`) : !list.some(r => r.source) ? 'off air' : on.length === 0 ? 'muted' : on.length === list.length ? `${list.length} channels` : `${on.length} of ${list.length} channels`);
    text(freq, recent ? short(recent.freq) : '');
    fill(meter.firstChild, talking);
    text(since, talking ? 'RX' : recent?.last_heard ? ago(realNow() - seconds(recent.last_heard)).replace(' min', 'm').replace(' ', '') : '–');
    const e = n.children[1].lastChild;
    e.hidden = !unread[g];
    text(e, unread[g] > 99 ? '99' : String(unread[g] || ''));
    n.children[1].setAttribute('aria-expanded', open === g);
    n.children[1].setAttribute('aria-label', `${g}: channels and log`);
  });
}

function toggle(g) {
  open = open === g ? null : g;
  if (open) { unread[open] = 0; emit('pop', 'comms'); }
  $('comms').hidden = !open;
  document.body.classList.toggle('comms-open', !!open);
  $('log').replaceChildren();
  drawPanel(); drawLog(); draw();
}

function drawPanel() {
  if (!open) return;
  const list = units().find(([g]) => g === open)?.[1] || [];
  text($('comms-title'), open);
  sync($('comms-channels'), list, r => r.id, () => {
    const n = el('li', {}, el('button', { type: 'button', class: 'mute' }), el('span', { class: 'cf' }), el('span', { class: 'cn' }), el('span', { class: 'meter' }, el('i')), el('input', { type: 'range', min: 0, max: 2, step: .05, ariaLabel: 'Volume' }));
    n.children[0].onclick = () => audio.set(+n.dataset.key, !audio.listening.has(+n.dataset.key));
    n.children[4].oninput = e => audio.setLevel(+n.dataset.key, +e.target.value);
    n.children[4].ondblclick = () => { audio.setLevel(+n.dataset.key, 1); n.children[4].value = 1; };
    n.children[4].value = audio.levels[n.dataset.key] ?? 1;
    return n;
  }, (n, r) => {
    const live = audio.listening.has(r.id), b = n.children[0];
    n.classList.toggle('open', r.open); n.classList.toggle('off', !r.source);
    if (b.on !== live) { b.on = live; b.replaceChildren(icon(live ? 'sound' : 'mute')); b.setAttribute('aria-pressed', live); b.setAttribute('aria-label', live ? 'Mute' : 'Listen'); }
    text(n.children[1], mhz(r.freq)); text(n.children[2], r.source ? r.name : `${r.name}, no radio covers it`);
    fill(n.children[3].firstChild, r.open && r);
  });
}

function drawLog() {
  if (!open) return;
  const here = t => (t.group || 'Other') === open, rows = chat.log(r => here(r) && (!query || `${r.text || ''} ${r.name} ${r.from_name || ''} ${r.to_name || ''} ${mhz(r.freq)}`.toLowerCase().includes(query)));
  const live = query ? [] : chat.nowOn(here);
  $('log-none').hidden = rows.length + live.length > 0;
  text($('log-none'), query ? 'Nothing matches.' : 'Nobody has spoken yet.');
  chat.draw($('log'), rows, { channel: true, live });
}

export function start() {
  on('pop', who => { if (who !== 'comms' && open) toggle(open); });
  on('voices', list => { heights = new Map(list.map(v => [v.id, v.snr])); meters(); });
  on('receivers receiver listening', () => { draw(); drawPanel(); });
  on('online', async () => { if (!state.online) return; try { for (const t of await (await fetch('/api/transmissions?limit=300')).json()) said.set(t.id, t); drawLog(); } catch { /* later */ } });
  on('clip talking', drawLog); on('talking', draw);
  setInterval(() => { if (open && chat.nowOn(t => t.group === open).length) drawLog(); }, 100);
  on('transmission', t => {
    if (!said.has(t.id) && open !== (t.group || 'Other')) unread[t.group || 'Other'] = (unread[t.group || 'Other'] || 0) + 1;
    said.set(t.id, t);
    while (said.size > 800) said.delete(Math.min(...said.keys()));
    drawLog(); draw();
  });
  $('log-search').oninput = e => { query = e.target.value.trim().toLowerCase(); drawLog(); };
  $('comms-close').append(icon('close'));
  $('comms-close').onclick = () => toggle(open);
  const loud = () => {
    for (const v of document.querySelectorAll('.master')) { v.value = audio.volume; v.style.setProperty('--v', audio.volume / v.max); v.classList.toggle('muted', audio.muted); }
    for (const b of document.querySelectorAll('.master-mute')) { b.setAttribute('aria-pressed', audio.muted); b.title = b.ariaLabel = audio.muted ? 'Sound on' : 'Mute'; b.replaceChildren(icon(audio.muted ? 'mute' : 'sound')); }
    for (const o of document.querySelectorAll('.loud')) text(o, audio.muted ? 'Muted' : `${Math.round(audio.volume * 100)}%`);
  };
  for (const v of document.querySelectorAll('.master')) v.oninput = () => audio.setVolume(+v.value);
  for (const b of document.querySelectorAll('.master-mute')) b.onclick = () => audio.mute();
  on('volume', loud); loud();
}
export const closeComms = () => open ? (toggle(open), true) : false;
