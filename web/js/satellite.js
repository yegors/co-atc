// What satellites send between 1.5 and 1.7 GHz: messages to aircraft and
// safety broadcasts to ships through Inmarsat, the ring alerts of Iridium, and
// how well navigation satellites are heard. Everything here was received; a
// signal nobody could read is listed as just that.
import { $, el, sync, text, mhz, num, store, ago } from './util.js';
import { state, on, choose, realNow } from './live.js';
import { center } from './scope.js';
import { country } from './geo.js';
import { fit } from './waterfall.js';
import { running, covers, title, aim } from './radios.js';

const MONO = '"B612 Mono", ui-monospace, monospace';
// name, centre to tune to, is a radio receiving it, what one sees when not
const topics = {
  aero: ['Aircraft', 1545.7e6, r => overlap(r, 1544e6, 1546.7e6), 'Messages that ground stations send to aircraft over oceans and continents.', ['Last', 'Flight', 'Reg', 'Type', 'Country', 'Sent to it', 'Texts', 'MHz'], 'No aircraft yet.'],
  ships: ['Ship safety', 1537.8e6, r => covers(r, 1537.7e6, 6000), 'Weather, navigation and distress broadcasts to all ships.', ['UTC', 'Priority', 'Kind', 'Text'], 'No broadcast yet. There are a few in an hour.'],
  iridium: ['Iridium', 1626.27e6, r => covers(r, 1626.270833e6, 11e4), 'Satellites passing over, by their own reports.', ['Last', 'Satellite', 'Direction', 'Height', 'Beam', 'dB', 'Shift', 'Alerts'], 'No satellite yet. One passes every few minutes.'],
  gps: ['GPS', 1575.42e6, r => covers(r, 1575.42e6, 1.9e6), 'Which navigation satellites arrive, and how strong.', ['Number', 'System', 'Strength', 'dB-Hz', 'Shift'], 'No satellite heard in the last look.'],
  signals: ['All signals', 0, r => overlap(r, 1525e6, 1559e6), 'Every steady Inmarsat signal in the window, read or not.', ['MHz', 'What', 'bit/s', 'dB', 'Width', 'Good', 'Bad', 'Station', 'Texts'], 'No signal yet.'],
};
const overlap = (r, lo, hi) => Math.min(r.freq + r.rate / 2 * r.caps.usable, hi) - Math.max(r.freq - r.rate / 2 * r.caps.usable, lo) > 2e5;
export const receives = r => Object.values(topics).some(t => t[2](r));
const on_ = k => state.radios.find(r => running(r) && topics[k][2](r));

let active = false, topic = store('sat') || 'aero', data = null, chosen = {}, find = '', timer = 0, texts = { hex: '', list: null, at: 0 };
if (!topics[topic]) topic = 'aero';

const since = t => ago(Math.max(0, realNow() - new Date(t) / 1000));
const utc = t => new Date(t).toISOString().slice(11, 19);
const deg = v => `${String(Math.round(v) % 360).padStart(3, '0')}°`;
const khz = v => `${v < 0 ? '−' : '+'}${(Math.abs(v) / 1000).toFixed(1)} kHz`;
const plane = hex => state.aircraft.get(hex) || state.aircraft.get(hex.toLowerCase());
const what = c => c.kind === 'aero' ? 'Aircraft data' : c.kind === 'ships' ? 'Inmarsat-C, ships' : c.state === 'testing' ? 'Trying to read…' : 'Not identified';

async function load() {
  clearTimeout(timer);
  if (!active || document.hidden) return;
  try {
    const f = topic === 'signals' && picked()?.freq;
    data = await (await fetch(`/api/satellite${f ? `?symbols=${f}` : ''}`)).json();
    draw();
  } catch { /* tried again below */ }
  clearTimeout(timer); timer = setTimeout(load, 2000);
}

/* ---- the lists ---- */

const lists = {
  aero: d => d.aircraft, ships: d => d.notices, iridium: d => d.iridium, signals: d => d.carriers, gps: d => [...d.sky].sort((a, b) => b.cn0 - a.cn0),
};
const keys = { aero: x => x.hex, ships: x => x.id, iridium: x => x.number, signals: x => x.id, gps: x => x.prn };
const cells = {
  aero: a => [since(a.last), plane(a.hex)?.callsign || a.callsign || '–', a.reg || a.hex, a.type || '–', country(a.hex.toLowerCase()) || country(a.hex) || '–', a.what, a.texts || '', mhz(a.freq)],
  ships: n => [utc(n.time), n.priority, n.area || n.service, n.text.replace(/\s+/g, ' ').slice(0, 300)],
  iridium: s => [since(s.last), s.number, s.pos ? deg(s.pos.az) : '–', s.pos ? `${Math.round(s.pos.el)}°` : '–', s.beam, s.snr.toFixed(0), khz(s.shift), s.count],
  gps: s => [s.system === 'GPS' ? `G${String(s.prn).padStart(2, '0')}` : `S${s.prn}`, s.system === 'GPS' ? 'GPS' : 'Corrections', '', s.cn0.toFixed(0), khz(s.doppler)],
  signals: c => [mhz(c.freq, 4), what(c), c.baud || '–', c.snr.toFixed(0), `${(c.width / 1000).toFixed(1)}k`, c.good || '', c.baud ? c.bad : '', c.station || '', c.texts || ''],
};
const rows = () => !data ? [] : lists[topic](data).filter(x => !find || `${Object.values(x).join(' ')} ${cells[topic](x).join(' ')}`.toLowerCase().includes(find));
const picked = () => { const l = rows(); return l.find(x => String(keys[topic](x)) === String(chosen[topic])) || l[0]; };

function draw() {
  const [, hz, , about, head, none] = topics[topic], r = on_(topic), list = rows().slice(0, 500), sel = picked(), box = $('sat-list');
  for (const b of $('sat-tabs').children) { b.setAttribute('aria-pressed', b.dataset.k === topic); b.classList.toggle('live', !!on_(b.dataset.k)); }
  $('sat-body').dataset.topic = topic;
  sync($('sat-cols'), head, h => h, h => el('span', {}, h), () => {});
  if (box.topic !== topic) { box.replaceChildren(); box.topic = topic; }
  sync(box, list, keys[topic], () => { const n = el('li', {}, ...head.map(() => el('span'))); n.onclick = () => { chosen[topic] = keys[topic](n.x); draw(); if (topic === 'signals') load(); $('insp').scrollTop = 0; }; return n; }, (n, x) => {
    n.x = x; n.className = `${x === sel ? 'on' : ''} ${x.priority ? x.priority.toLowerCase() : ''} ${topic === 'signals' && !x.kind ? 'dim' : ''}`;
    cells[topic](x).forEach((c, i) => text(n.children[i], String(c)));
    if (topic === 'gps') { const b = n.children[2]; b.className = 'bar-of'; b.style.setProperty('--v', Math.max(0, Math.min(1, (x.cn0 - 25) / 30))); }
    if (topic === 'aero') n.children[5].title = x.what;
  });
  $('sat-none').hidden = list.length > 0;
  text($('sat-none'), !data ? 'Loading…' : find ? 'Nothing matches.' : r ? none : `${about} No radio is tuned to it.`);
  const go = $('sat-tune'); go.hidden = !!r || !hz;
  text(go, `Tune to ${mhz(hz, 1)} MHz`);
  text($('sat-state'), !data ? '' : r ? `${title(r)}: ${say(list)}` : list.length ? 'Not receiving now, earlier results' : 'Not receiving');
  $('sat-state').classList.toggle('held', !r);
  panel(sel, r);
}
function say() {
  const d = data, reading = d.carriers.filter(c => c.state === 'reading');
  if (topic === 'aero') return `${reading.filter(c => c.kind === 'aero').length} channels, ${num(d.aircraft.length)} aircraft`;
  if (topic === 'ships') return reading.some(c => c.kind === 'ships') ? 'reading' : 'looking for the signal';
  if (topic === 'iridium') return `${num(d.alerts)} alerts read`;
  if (topic === 'gps') return d.sky_at ? `${d.sky.length} heard, ${since(d.sky_at)} ago` : 'listening';
  return `${d.carriers.length} signals, ${reading.length} read`;
}

/* ---- the details ---- */

const row = (k, v, tip) => el('div', tip ? { 'data-term': tip } : {}, el('dt', {}, k), el('dd', {}, String(v)));
const kv = (...r) => el('dl', { class: 'kv2' }, ...r.filter(Boolean));
const note = t => el('p', { class: 'note' }, t);
const name = id => title(state.radios.find(r => r.id === id) || { name: id });
const heading = (t, ...more) => el('header', {}, el('h2', {}, t), el('span', { class: 'gap' }), ...more);

function panel(x, r) {
  const box = $('in-sat');
  if (!x) { set(box, 'none', () => [note(topics[topic][3])]); return; }
  const v = views[topic](x, r);
  set(box, v[0], v[1]);
  if (topic === 'iridium') sky(x);
  if (topic === 'signals' && x.symbols) stars(x.symbols);
}
function set(box, key, make) {
  key = `${topic} ${key}`;
  if (box.key === key) return;
  box.key = key; box.replaceChildren(...make().filter(Boolean));
}
const views = {
  aero: a => {
    if (texts.hex !== a.hex || a.texts !== texts.count) {
      texts = { hex: a.hex, count: a.texts, list: a.texts ? null : [] };
      const mine = texts;
      if (a.texts) fetch(`/api/datalink?limit=100&link=sat&hex=${a.hex}`).then(q => q.json()).then(d => { mine.list = d.list; if (active && texts === mine) draw(); }).catch(() => { mine.count = -1; });
    }
    const p = plane(a.hex);
    return [`${a.hex} ${a.count} ${!!p} ${texts.list?.length}`, () => [
      heading([a.callsign || p?.callsign, a.reg].filter(Boolean).join('  ') || a.hex, p?.lat !== undefined ? el('button', { type: 'button', onclick: () => { location.hash = 'airspace'; choose(p.hex); setTimeout(() => center(p), 50); } }, 'Map') : null),
      kv(row('ICAO address', a.hex), row('Aircraft', a.type || '–'), row('Registered in', country(a.hex.toLowerCase()) || country(a.hex) || '–'), row('Ground station', a.station, 'satstation'), row('Channel', `${mhz(a.freq, 4)} MHz`), row('Last heard', `${utc(a.last)}Z, ${a.what}`), a.text_at ? row('Last text', `${utc(a.text_at)}Z`) : null, row('First heard', `${utc(a.first)}Z`), row('Addressed', `${num(a.count)} times`), row('Here', p ? 'Also received directly' : 'Not in range of our antennas')),
      note('Only what is sent to the aircraft can be heard. Its answers go up to the satellite, away from us.'),
      el('h3', {}, 'Texts to this aircraft'),
      ...(!texts.list ? [note('Loading…')] : !texts.list.length ? [note('None. Most of what is sent only manages the connection.')] : texts.list.flatMap(b => b.texts.map(t => el('div', { class: 'sat-text' }, el('small', {}, `${utc(b.time)}Z  ${t.title}${t.missing ? '  (part missing)' : ''}`), t.meaning?.summary && t.meaning.summary !== t.title ? el('p', {}, t.meaning.summary) : null, t.full || t.text ? el('pre', {}, t.full || t.text) : null))))]];
  },
  ships: n => [`${n.id} ${n.text.length} ${n.whole}`, () => [heading(n.area || n.service), kv(row('Priority', n.priority), row('Kind', n.service), row('Received', `${utc(n.time)}Z`), row('Channel', `${mhz(n.freq, 4)} MHz`)), n.whole ? null : el('p', { class: 'note warn' }, 'Not complete: part of it was not received, or is still to come.'), el('pre', { class: 'tall' }, n.text), note('Broadcasts to all ships. Private messages on the same channel are not shown.')]],
  iridium: s => [`${s.number} ${s.last}`, () => [
    heading(`Iridium satellite ${s.number}`), el('canvas', { id: 'sat-sky', role: 'img', ariaLabel: 'Satellites in the sky, north up, the horizon outside' }),
    kv(row('Last heard', `${utc(s.last)}Z`), row('Direction', s.pos ? `${deg(s.pos.az)}, ${Math.round(s.pos.el)}° above the horizon` : 'Not sent yet'), row('Over', s.pos ? place(s.pos) : '–'), row('Altitude', s.pos ? `${num(s.pos.altitude)} km` : '–'), row('Beam', `${s.beam}, aimed at ${s.ground ? place(s.ground) : 'an unknown place'}`), row('Beams heard', s.beams.length), row('Frequency', khz(s.shift), 'satshift'), row('This pass', `${s.count} alerts since ${utc(s.first)}Z`)),
    note('The number and the positions are what the satellite sends. Calls and messages are encrypted or private and are not read.')]],
  gps: s => [`${s.prn} ${s.cn0} ${data.sky_at}`, () => [heading(s.system === 'GPS' ? `GPS satellite ${s.prn}` : `Correction satellite ${s.prn}`), kv(row('Strength', `${s.cn0.toFixed(1)} dB-Hz`, 'cn0'), row('Frequency', khz(s.doppler), 'satshift'), row('Received', `${utc(s.last)}Z`)), note(s.system === 'GPS' ? 'If all satellites get weak at once, something is disturbing GPS here, or the antenna is covered.' : 'A satellite fixed over the equator. It sends corrections that let aircraft fly approaches by GPS (WAAS, EGNOS and others).'), note('co-atc searches for the satellites’ codes about every ten seconds. It does not work out a position.')]],
  signals: c => [`${c.id} ${c.state} ${c.good} ${c.symbols?.length}`, () => [
    heading(what(c)), c.symbols ? el('canvas', { id: 'sat-stars', 'data-term': 'symbols' }) : null,
    kv(row('Frequency', `${mhz(c.freq, 4)} MHz`), row('Radio', name(c.radio)), row('SNR', `${c.snr.toFixed(1)} dB`, 'satsnr'), row('Width', `${(c.width / 1000).toFixed(1)} kHz`), c.baud ? row('Speed', `${num(c.baud)} bit/s`) : null, c.baud ? row('Checksums', `${num(c.good)} good, ${num(c.bad)} bad`) : null, c.station ? row('Ground station', c.station, 'satstation') : null, row('First seen', `${utc(c.since)}Z`), c.baud ? row('Last data', `${utc(c.last)}Z`) : null, c.state === 'lost' ? row('State', 'Lost') : null),
    c.kind ? null : note(c.state === 'testing' ? 'Trying every format co-atc knows.' : 'None of the formats co-atc knows gave valid data. Voice, internet and private links look like this.')]],
};
const place = p => `${Math.abs(p.lat).toFixed(1)}°${p.lat < 0 ? 'S' : 'N'} ${Math.abs(p.lon).toFixed(1)}°${p.lon < 0 ? 'W' : 'E'}`;

function sky(sel) {
  const c = $('sat-sky'); if (!c) return;
  const [g, w, h] = fit(c), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 14, at = p => { const k = (90 - Math.max(0, p.el)) / 90 * R, a = p.az * Math.PI / 180; return [cx + k * Math.sin(a), cy - k * Math.cos(a)]; };
  g.clearRect(0, 0, w, h); g.strokeStyle = '#24353b'; g.lineWidth = 1;
  for (const k of [1, 2 / 3, 1 / 3]) { g.beginPath(); g.arc(cx, cy, R * k, 0, 7); g.stroke(); }
  g.beginPath(); g.moveTo(cx - R, cy); g.lineTo(cx + R, cy); g.moveTo(cx, cy - R); g.lineTo(cx, cy + R); g.stroke();
  g.font = `10.5px ${MONO}`; g.fillStyle = '#7f9392'; g.textAlign = 'center'; g.textBaseline = 'middle';
  for (const [t, a] of [['N', 0], ['E', 90], ['S', 180], ['W', 270]]) { const q = a * Math.PI / 180; g.fillText(t, cx + (R + 8) * Math.sin(q), cy - (R + 8) * Math.cos(q)); }
  for (const s of data.iridium) {
    if (!s.pos) continue;
    const mine = s.number === sel.number, old = realNow() - new Date(s.pos.at) / 1000 > 60;
    g.globalAlpha = mine ? 1 : old ? .3 : .7; g.strokeStyle = g.fillStyle = mine ? '#5fe3f5' : '#a3b5b3';
    g.beginPath(); s.track.forEach((p, i) => g[i ? 'lineTo' : 'moveTo'](...at(p))); g.stroke();
    const [x, y] = at(s.pos); g.beginPath(); g.arc(x, y, 4, 0, 7); g.fill(); g.textAlign = 'left'; g.fillText(s.number, x + 7, y);
  }
  g.globalAlpha = 1; g.textBaseline = 'alphabetic';
}
export function stars(p, id = 'sat-stars') {
  const c = $(id); if (!c) return;
  const [g, w, h] = fit(c), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 12;
  g.clearRect(0, 0, w, h); g.strokeStyle = '#24353b'; g.lineWidth = 1; g.beginPath(); g.moveTo(cx - R, cy); g.lineTo(cx + R, cy); g.moveTo(cx, cy - R); g.lineTo(cx, cy + R); g.stroke();
  for (const [x, y] of [[1, 0], [0, 1], [-1, 0], [0, -1]]) { g.beginPath(); g.arc(cx + x * R * .63, cy + y * R * .63, 8, 0, 7); g.stroke(); }
  g.fillStyle = '#5fe3f5'; g.globalAlpha = .6;
  for (let i = 0; i + 1 < p.length; i += 2) { g.beginPath(); g.arc(cx + p[i] / 127 * R, cy - p[i + 1] / 127 * R, 1.6, 0, 7); g.fill(); }
  g.globalAlpha = 1;
}

/* ---- start ---- */

export function show(v) { active = v; if (v) load(); else clearTimeout(timer); }
// open shows the topic a frequency belongs to.
export function open(hz) { const k = hz > 1626e6 ? 'iridium' : hz > 1570e6 ? 'gps' : hz < 1540e6 ? 'ships' : 'aero'; if (topic !== k && !(topic === 'signals' && hz < 1559e6)) pick(k); }
function pick(k) { topic = k; store('sat', k); if (active) { draw(); load(); } }
export function start() {
  $('sat-tabs').append(...Object.entries(topics).map(([k, t]) => el('button', { type: 'button', 'data-k': k, title: t[3], onclick: () => pick(k) }, t[0])));
  $('sat-tune').onclick = async () => { const k = topic; if (await aim(topics[k][1])) pick(k); };
  $('sat-find').oninput = e => { find = e.target.value.trim().toLowerCase(); draw(); };
  document.addEventListener('visibilitychange', () => load());
  on('radios', () => active && data && draw());
}
export function key(e) {
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return false;
  const l = rows(), i = l.indexOf(picked()), x = l[Math.max(0, Math.min(l.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))];
  if (x) { chosen[topic] = keys[topic](x); draw(); $('sat-list').querySelector('.on')?.scrollIntoView({ block: 'nearest' }); }
  e.preventDefault(); return true;
}
