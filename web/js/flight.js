// Everything about the selected aircraft.
import { $, el, icon, sync, text, ago, num, deg, mmss, pad, signed, clock, mhz, zulu, store } from './util.js';
import { state, on, name, choose, phase, phases, quiet, now, seconds, emergency } from './live.js';
import { center, follow, detail, heightColor, measureFrom, map } from './scope.js';
import { derive, predict, closest, bearing, country, wake, wrap } from './geo.js';
import { instruments, profile } from './instruments.js';
import { magnetic } from './traffic.js';
import * as chat from './chat.js';
import { lookAt } from './radios.js';

let tab = 'flight', reach = store('reach') ?? 8;

// Sections of facts. Each gives a value, or nothing if it is unknown.
const kt = v => v === undefined ? undefined : `${Math.round(v)} kt`;
const ft = v => v === undefined ? undefined : `${num(v)} ft`;
const sections = [
  ['Flight', true, [
    ['Airline', a => a.airline], ['Type', a => a.type_name || a.type], ['Registration', a => a.reg], ['Squawk', a => a.squawk],
    ['Selected altitude', a => a.sel_alt === undefined ? undefined : ft(Math.round(a.sel_alt / 100) * 100), 'sel'], ['Levels off in', (a, d) => d.levelIn === undefined ? undefined : mmss(d.levelIn)],
    ['From airport', a => a.distance === undefined ? undefined : `${a.distance.toFixed(1)} nm, ${magnetic(a.bearing)}`], ['Airport at this speed', a => a.distance > 1 && a.gs > 60 && !a.on_ground ? mmss(a.distance / a.gs * 3600) : undefined],
  ]],
  ['Speed and path', true, [
    ['Ground speed', a => kt(a.gs)], ['Indicated airspeed', a => kt(a.ias)], ['True airspeed', a => kt(a.tas)], ['Mach', a => a.mach?.toFixed(3)],
    ['Vertical speed', a => a.vrate === undefined ? undefined : `${signed(a.vrate)} ft/min`], ['Path angle', (a, d) => d.angle === undefined ? undefined : `${signed(d.angle, 1)}°`],
    ['Gradient', (a, d) => d.gradient === undefined ? undefined : `${signed(d.gradient)} ft/nm`], ['Track', a => a.track === undefined ? undefined : `${magnetic(a.track)} M, ${deg(a.track)} T`],
    ['Heading', a => a.heading === undefined ? undefined : `${deg(a.heading)} M`], ['Drift', (a, d) => d.drift === undefined ? undefined : `${Math.abs(d.drift).toFixed(1)}° ${d.drift < 0 ? 'left' : 'right'}`],
    ['Turn', (a, d) => d.turnRate === undefined ? undefined : `${signed(d.turnRate, 1)}°/s`], ['Bank', a => a.roll === undefined ? undefined : `${Math.abs(a.roll).toFixed(0)}° ${a.roll < -.5 ? 'left' : a.roll > .5 ? 'right' : ''}`],
  ]],
  ['Air around it', false, [
    ['Wind', (a, d) => d.windKt === undefined ? undefined : `${deg(d.windDir)} T, ${Math.round(d.windKt)} kt`], ['Along track', (a, d) => d.head === undefined ? undefined : `${Math.abs(Math.round(d.head))} kt ${d.head >= 0 ? 'headwind' : 'tailwind'}`],
    ['Across', (a, d) => d.cross === undefined ? undefined : `${Math.abs(Math.round(d.cross))} kt from ${d.cross >= 0 ? 'right' : 'left'}`], ['Outside temperature', (a, d) => d.oat === undefined ? undefined : `${Math.round(d.oat)} °C`],
    ['Against standard', (a, d) => d.isa === undefined ? undefined : `ISA ${signed(d.isa)}`], ['Altimeter setting', a => a.qnh === undefined ? undefined : `${a.qnh.toFixed(1)} hPa, ${(a.qnh / 33.8639).toFixed(2)}″`],
  ]],
  ['Position and altitude', false, [
    ['Latitude', a => a.lat?.toFixed(5)], ['Longitude', a => a.lon?.toFixed(5)], ['Pressure altitude', a => ft(a.alt)], ['GPS altitude', a => ft(a.geom_alt)],
    ['Integrity', a => a.nic === undefined ? undefined : `NIC ${a.nic}${a.sil === undefined ? '' : `, SIL ${a.sil}`}`], ['Accuracy', a => a.nac_p === undefined ? undefined : `NACp ${a.nac_p}`], ['ADS-B version', a => a.version === undefined ? undefined : String(a.version)],
    ['Position from', a => ({ adsb: 'Aircraft (ADS-B)', tisb: 'Ground radar (TIS-B)', adsr: 'Ground relay (ADS-R)', mode_s: 'No position sent', mlat: 'Multilateration', internet: 'Internet' })[a.link]],
  ]],
  ['Identity and reception', false, [
    ['Address', a => a.hex.toUpperCase()], ['Registered in', a => country(a.hex)], ['Owner', a => a.owner], ['Wake category', a => ({ J: 'Super', H: 'Heavy', M: 'Medium', L: 'Light' })[wake(a)]], ['Emitter category', a => a.category],
    ['First heard', a => a.firstAt ? `${zulu(a.firstAt)}Z, ${ago(now() - a.firstAt)} ago` : undefined], ['Last heard', a => `${ago(quiet(a))} ago`], ['Signal', a => a.source === 'internet' || a.signal === undefined ? undefined : `${a.signal.toFixed(1)} dBFS`],
    ['Messages', a => a.messages === undefined ? undefined : num(a.messages)], ['Received by', a => a.source === 'internet' ? 'Internet' : state.radios.find(r => r.id === a.source)?.label || a.source],
  ]],
];
const cells = [];

function build() {
  const open = store('facts') || {};
  for (const [title, def, facts] of sections) {
    const dl = el('dl');
    for (const [label, fn, cls] of facts) { const dd = el('dd', { class: cls || '' }), n = el('div', {}, el('dt', {}, label), dd); cells.push([n, dd, fn]); dl.append(n); }
    const d = el('details', { open: open[title] ?? def }, el('summary', {}, title), dl);
    d.ontoggle = () => store('facts', { ...store('facts'), [title]: d.open });
    $('facts').append(d);
  }
  const tools = [['prev', 'Back to the list (Esc)', () => choose(null), 'left'], ['f-signal', 'Raw ADS-B messages', () => lookAt(state.selected), 'radio'], ['f-center', 'Center', () => center(state.aircraft.get(state.selected)), 'target'], ['f-follow', 'Follow (F)', toggleFollow, 'plane'], ['f-measure', 'Measure to the airport', () => measureFrom(state.selected), 'ruler']];
  $('flight-tools').append(...tools.map(([id, label, fn, i]) => el('button', { type: 'button', class: 'tool', id, title: label, 'aria-label': label, onclick: fn }, icon(i))));
  for (const b of document.querySelectorAll('#flight-tabs button')) b.onclick = () => { tab = b.dataset.tab; detail.mark = null; draw(); };
  $('reach').value = reach;
  $('reach').oninput = e => { reach = +e.target.value; store('reach', reach); draw(); };
  $('track-save').onclick = save;
}
export function toggleFollow() { follow.on = !follow.on && !!state.selected; if (follow.on) center(state.aircraft.get(state.selected)); draw(); }

function save() {
  const a = state.aircraft.get(state.selected);
  if (!a || !detail.path) return;
  const csv = ['time,latitude,longitude,altitude_ft,ground_speed_kt', ...detail.path.map(p => [new Date(p[0] * 1000).toISOString(), p[1], p[2], p[3] ?? '', p[4] === null ? '' : Math.round(p[4])].join())].join('\n');
  const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv' }));
  el('a', { href: url, download: `${name(a)}.csv` }).click();
  setTimeout(() => URL.revokeObjectURL(url), 5000);
}

function drawTrack(a) {
  sync($('phase-history'), [...detail.phases].reverse(), p => p.at, () => el('li', {}, el('span', { class: 'badge' }), el('time'), el('span')), (n, p) => {
    const q = phases[p.phase] || phases.new;
    n.style.setProperty('--c', q[2]);
    text(n.children[0], q[0]); text(n.children[1], `${zulu(seconds(p.at)).slice(0, 5)}Z`); text(n.children[2], q[1] + (p.runway ? ' ' + p.runway : ''));
  });
  const rows = [], home = state.area?.home, t = now();
  if (a.lat !== undefined && !a.on_ground && quiet(a) < 20) for (const p of predict(a, a.lat, a.lon, 120).filter(p => p[0] % 30 === 0).reverse()) rows.push({ key: '+' + p[0], when: `+${p[0]} s`, p: [t + p[0], p[1], p[2], p[3] ?? null, a.gs], ahead: true });
  let last = Infinity;
  for (let i = (detail.path?.length || 0) - 1; i >= 0 && rows.length < 160; i--) { const p = detail.path[i]; if (last - p[0] < 10) continue; last = p[0]; rows.push({ key: p[0], when: `${zulu(p[0])}`, p }); }
  sync($('track-rows'), rows, r => r.key, () => {
    const n = el('tr', {}, el('td'), el('td'), el('td'), el('td'));
    n.onmouseenter = () => { detail.mark = n.p; }; n.onmouseleave = () => { detail.mark = null; };
    return n;
  }, (n, { when, p, ahead }) => {
    n.p = p; n.className = ahead ? 'ahead' : '';
    [when, p[3] === null ? '–' : num(p[3]), p[4] === null || p[4] === undefined ? '–' : String(Math.round(p[4])), home?.ident ? distanceTo(home, p) : ''].forEach((s, i) => text(n.children[i], s));
    n.children[1].style.color = p[3] === null ? '' : heightColor(p[3]);
  });
}
const distanceTo = (h, p) => { const k = Math.cos(h.lat * Math.PI / 180) * 60; return Math.hypot((p[2] - h.lon) * k, (p[1] - h.lat) * 60).toFixed(1); };

function drawNear(a) {
  detail.ring = reach;
  text($('reach-text'), `${reach} nm`);
  const list = a.lat === undefined ? [] : [...state.aircraft.values()].filter(b => b !== a && b.lat !== undefined && !b.on_ground && now() - b.posAt < 30).map(b => ({ b, c: closest(a, b) })).filter(o => o.c.now <= reach).sort((x, y) => x.c.now - y.c.now);
  $('near-none').hidden = list.length > 0;
  sync($('near-rows'), list, o => o.b.hex, () => { const n = el('tr', { tabIndex: 0 }, el('td', {}, el('b'), el('small')), el('td'), el('td'), el('td'), el('td')); n.onclick = () => choose(n.dataset.key); return n; }, (n, { b, c }) => {
    text(n.children[0].children[0], name(b)); text(n.children[0].children[1], ` ${b.type || ''}`);
    text(n.children[1], c.now.toFixed(1));
    text(n.children[2], c.vertical === undefined ? '–' : `${signed(c.vertical / 100)}${b.vrate > 250 ? '↑' : b.vrate < -250 ? '↓' : ''}`);
    text(n.children[3], magnetic(bearing(a.lat, a.lon, b.lat, b.lon)));
    text(n.children[4], c.t > 5 && c.t < 900 ? `${c.near.toFixed(1)} in ${mmss(c.t)}` : 'opening');
    n.className = c.near < 3 && c.t < 120 && Math.abs(c.verticalNear ?? 9999) < 1000 ? 'warn' : '';
  });
}

// Texts between this aircraft and the ground, fetched when the tab is open.
let texts = { hex: '', at: 0, list: [] };
async function fetchTexts(hex) {
  if (texts.hex === hex && Date.now() - texts.at < 10000) return;
  texts = { hex, at: Date.now(), list: texts.hex === hex ? texts.list : [] };
  const d = await fetch(`/api/datalink?hex=${hex}&limit=60`).then(r => r.json()).catch(() => null);
  if (d && texts.hex === hex) texts.list = d.list.flatMap(b => b.texts.map((t, i) => ({ ...t, key: b.time + i, time: b.time }))).filter(t => t.kind === 'text' && t.hex.toLowerCase() === hex.toLowerCase());
}
function drawComms(a) {
  fetchTexts(a.hex);
  $('text-head').hidden = !texts.list.length;
  sync($('text-rows'), texts.list, t => t.key, t => el('li', {}, el('small', {}, `${clock(t.time)}  ${t.down ? 'downlink' : 'uplink'}  ${t.label || ''}`), el('b', {}, t.title), el('p', {}, t.meaning?.summary || t.text || ''), (t.full || t.text) && t.meaning?.summary ? el('details', {}, el('summary', {}, 'Raw'), el('pre', {}, t.full || t.text)) : null), () => {});
  // What it said, what it was told, and where it was named.
  const list = chat.log(t => t.from === a.hex || t.to === a.hex || t.aircraft?.includes(a.hex)), now = chat.talking.get(a.hex);
  $('comms-none').hidden = list.length > 0 || !!now;
  text($('comms-none'), state.settings?.speech.enabled ? 'Not heard on the radio yet.' : 'Transmissions can only be matched to aircraft when transcription is on, under Setup.');
  if ($('comms-rows').of !== a.hex) { $('comms-rows').of = a.hex; $('comms-rows').replaceChildren(); }
  chat.draw($('comms-rows'), list, { channel: true, live: now ? [now] : [] });
}

function draw() {
  const a = state.aircraft.get(state.selected);
  if (!a) { if (state.selected && !state.replay) choose(null); return; }
  if (document.body.dataset.view !== 'airspace') return;
  const p = phase(a), alarm = emergency(a);
  $('flight').style.setProperty('--c', p[2]);
  text($('fl-name'), name(a));
  text($('fl-kind'), [a.type, a.callsign && a.reg, a.airline || a.owner].filter(Boolean).join('  ') || 'Nothing on record');
  text($('fl-phase'), p[0]); $('fl-phase').title = p[1];
  text($('fl-state'), alarm || `${p[1]}${a.runway ? ' runway ' + a.runway : ''}${a.phase_since ? ' for ' + ago(now() - seconds(a.phase_since)) : ''}`);
  $('flight').classList.toggle('alarm', !!alarm);
  const tx = chat.talking.get(a.hex);
  $('fl-tx').hidden = !tx;
  if (tx) { text($('fl-tx'), `TX ${mhz(tx.freq)}${chat.sure(tx.how) ? '' : ' ?'}`); $('fl-tx').title = `Transmitting on ${tx.channel}. ${chat.basis[tx.how] || ''}`; }
  $('f-follow').setAttribute('aria-pressed', follow.on);
  for (const b of document.querySelectorAll('#flight-tabs button')) b.setAttribute('aria-selected', b.dataset.tab === tab);
  for (const k of ['flight', 'track', 'near', 'comms']) $(`tab-${k}`).hidden = k !== tab;
  if (tab !== 'near') detail.ring = 0;
  if (tab === 'track') drawTrack(a);
  else if (tab === 'near') drawNear(a);
  else if (tab === 'comms') drawComms(a);
  else {
    const d = derive(a, state.area?.declination);
    for (const [n, dd, fn] of cells) { const v = fn(a, d); n.hidden = v === undefined || v === '' || v === null; if (!n.hidden) text(dd, v); }
    for (const s of $('facts').children) s.hidden = [...s.querySelectorAll('dl > div')].every(n => n.hidden);
  }
}

export function start() {
  build();
  on('selected', hex => { follow.on = false; detail.mark = null; if (!hex) detail.ring = 0; $('pane').scrollTop = 0; draw(); });
  on('path', () => { if (tab === 'flight') profile($('profile'), detail.path, heightColor); draw(); });
  setInterval(draw, 500);
  let last = 0;
  const frame = t => {
    requestAnimationFrame(frame);
    if (t - last < 50 || $('flight').hidden || tab !== 'flight' || document.body.dataset.view !== 'airspace') return;
    last = t;
    const a = state.aircraft.get(state.selected);
    if (a) instruments($('pfd'), a, derive(a, state.area?.declination), state.area?.declination || 0);
  };
  requestAnimationFrame(frame);
}
