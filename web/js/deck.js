// The radio strip below the scope: one unit per group of channels, and the
// log of what was said on them.
import { $, el, icon, sync, text, mhz, clock, ago } from './util.js';
import { state, on, emit, choose, name, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { center } from './scope.js';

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
const snr = r => Math.max(0, r.signal - r.noise);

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
    text(what.children[1], !list.some(r => r.source) ? 'off air' : on.length === 0 ? 'muted' : on.length === list.length ? `${list.length} channels` : `${on.length} of ${list.length} channels`);
    text(freq, recent ? short(recent.freq) : '');
    meter.firstChild.style.width = `${talking ? Math.min(100, snr(talking) * 2.5) : 0}%`;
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
    n.children[3].firstChild.style.width = `${r.open ? Math.min(100, snr(r) * 2.5) : 0}%`;
  });
}

const plane = hex => { const a = state.aircraft.get(hex); return el('button', { type: 'button', class: 'plane', disabled: !a, onclick: () => { choose(hex); center(state.aircraft.get(hex)); } }, a ? name(a) : hex.toUpperCase()); };
function drawLog() {
  if (!open) return;
  const rows = [...said.values()].filter(r => (r.group || 'Other') === open && (!query || `${r.text || ''} ${r.name} ${mhz(r.freq)}`.toLowerCase().includes(query))).sort((a, b) => b.id - a.id).slice(0, 150);
  $('log-none').hidden = rows.length > 0;
  text($('log-none'), query ? 'Nothing matches.' : 'Nobody has spoken yet.');
  sync($('log'), rows, r => r.id, r => el('li', {}, el('button', { type: 'button', class: 'tool', 'aria-label': 'Play', onclick: () => audio.replay(r.id) }), el('time', {}, clock(r.at)), el('span', { class: 'cf' }, short(r.freq)), el('span', { class: 'bar' }, el('i', { style: `width:${Math.min(100, r.seconds * 8)}%` })), el('small', {}, `${r.seconds.toFixed(1)} s`), el('p')), (n, r) => {
    const on = audio.clip === r.id, key = `${r.state}|${r.text}|${r.audio}|${on}`;
    if (n.key === key) return;
    n.key = key;
    n.classList.toggle('playing', on);
    const b = n.firstChild, p = n.lastChild;
    b.replaceChildren(icon(on ? 'stop' : 'play'));
    b.disabled = !r.audio;
    b.title = r.audio ? 'Play' : 'The sound is no longer in memory';
    p.replaceChildren(...(r.text ? [r.text, ...(r.aircraft || []).map(plane)] : r.state === 'pending' ? ['Transcribing…'] : r.state === 'failed' ? ['Could not transcribe'] : []));
    p.hidden = !p.childNodes.length;
  });
}

export function start() {
  on('pop', who => { if (who !== 'comms' && open) toggle(open); });
  on('receivers receiver listening', () => { draw(); drawPanel(); });
  on('online', async () => { if (!state.online) return; try { for (const t of await (await fetch('/api/transmissions?limit=300')).json()) said.set(t.id, t); drawLog(); } catch { /* later */ } });
  on('clip', drawLog);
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
