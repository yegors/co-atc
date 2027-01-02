// The receiver: the spectrum of the selected radio and a VFO on it. On a saved
// channel the controls are those of the channel, anywhere else the VFO has
// settings and a sound of its own.
import { $, el, icon, text, api, mhz, toast, store, num } from './util.js';
import { state, on, emit } from './live.js';
import { audio } from './audio.js';
import { Scope, Channel, Meter, sound, palettes, bands, bandAt } from './waterfall.js';
import { distance } from './geo.js';
import * as meaning from './meaning.js';
import { tuneTo as tune, ask, badge, change, edit, losses, modes, khz, title, saved, running, covers, which } from './radios.js';
import { stateWord } from './rack.js';

const steps = [10, 100, 1000, 5000, 25000 / 3, 10000, 12500, 25000, 50000, 100000, 200000, 1000000];
// What is usual at a frequency.
const usual = hz => hz < 108e6 && hz > 87.5e6 ? { mode: 'wfm', step: 100000, squelch: 0 } : hz >= 108e6 && hz < 137e6 || hz >= 225e6 && hz < 400e6 || hz >= 960e6 && hz < 1215e6 ? { mode: 'am', step: 25000, squelch: -1 }
  : hz < 30e6 ? { mode: hz < 1.8e6 ? 'am' : 'usb', step: 1000, squelch: 0 } : { mode: 'nfm', step: 12500, squelch: 6 };

let selected = store('radio'), active = false, scope, channel, meter, analyser = null, tapped = 0;
const sets = {}; // radio → its dial { freq, mode, width, squelch, step }
const own = {}; // radio → id of the receiver that plays it
const views = {}; // radio → visible part of its spectrum
const current = () => state.radios.find(r => r.id === selected);
const playing = id => !!own[id] && audio.listening.has(own[id]) && state.receivers.some(r => r.id === own[id]);
const defaults = { auto: true, span: 60, bottom: -100, palette: 'night', average: 3, peak: false, slow: 1 };
const looks = store('looks') || {};
const style = () => looks[selected] ||= { ...defaults };
const setLook = c => { Object.assign(style(), c); store('looks', looks); drawDisplay(); scope.dirty = true; };

function dial(id = selected) {
  const r = state.radios.find(o => o.id === id);
  if (!r) return null;
  if (!sets[id]) { sets[id] = r.vfo ? { ...r.vfo } : { freq: r.freq, width: 0, ...usual(r.freq) }; settle(r); }
  return sets[id];
}
// channelAt is the saved channel the dial is on, if any.
const channelAt = d => d && saved().find(x => Math.abs(x.freq - d.freq) < 1000) || null;
const ofChannel = c => ({ mode: c.mode, width: c.width || 0, squelch: c.squelch, clean: c.clean || '' });
// settle puts the dial back into the window after the radio went elsewhere.
let went = 0;
function settle(r) {
  const d = sets[r.id];
  if (!d || !running(r) || adsb(r) || covers(r, d.freq) || performance.now() - went < 1500) return;
  const near = saved().filter(x => covers(r, x.freq, 8000)).sort((a, b) => !!a.minor - !!b.minor || Math.abs(a.freq - d.freq) - Math.abs(b.freq - d.freq))[0], hz = near?.freq || r.freq + Math.min(r.rate / 8, 300e3), u = usual(hz);
  Object.assign(d, { width: 0, clean: '', ...u, freq: near ? hz : Math.round(Math.round(hz / u.step) * u.step) }, near ? ofChannel(near) : {});
  quiet(r.id);
}
const width = d => d.width || modes[d.mode].width;
function edges(d) {
  const w = width(d);
  return { freq: d.freq, squelch: d.squelch, low: d.mode === 'usb' ? 0 : d.mode === 'lsb' ? -w : -w / 2, high: d.mode === 'usb' ? w : d.mode === 'lsb' ? 0 : w / 2 };
}
const reaches = (r, hz) => !r.caps.max_freq || hz >= r.caps.min_freq && hz <= r.caps.max_freq;

/* ---- changing things ---- */

const patch = (id, change) => api('PATCH', `/radios/${id}`, change);
const timers = {};
// set changes the dial of a radio, its sound, and what the server remembers.
function set(change, id = selected) {
  const d = dial(id);
  if (!d) return;
  const before = channelAt(d);
  Object.assign(d, change);
  if (change.mode && change.width === undefined) d.width = 0;
  d.freq = Math.round(d.freq); d.step = Math.round(d.step);
  const c = channelAt(d);
  if (c && change.freq !== undefined) Object.assign(d, ofChannel(c)); else if (c) keep(c, d);
  if (before?.id !== c?.id) carry(id, before, c);
  if (change.freq !== undefined && !c) adopt(id, d);
  if (id === selected) { drawDial(); scope.dirty = true; retune(); if (change.freq !== undefined) emit('tuned', d.freq); }
  clearTimeout(timers[id]);
  timers[id] = setTimeout(() => patch(id, { vfo: { freq: d.freq, mode: d.mode, width: d.width, squelch: d.squelch, step: d.step } }).catch(() => {}), 600);
  if (!c && (playing(id) || busy[id] && busy[id] !== 3)) push(id);
}
// keep changes the saved channel the dial is on.
let keeping = 0;
function keep(c, d) {
  const body = { name: c.name, group: c.group, freq: c.freq, mode: c.mode, text: c.text, radio: c.radio, minor: c.minor, nolog: c.nolog, width: d.width, squelch: d.squelch, clean: d.clean };
  Object.assign(c, { width: d.width, squelch: d.squelch, clean: d.clean });
  clearTimeout(keeping); keeping = setTimeout(() => { keeping = 0; api('PUT', `/receivers/${c.id}`, body).catch(() => {}); }, 300);
}
// carry takes the sound along when the dial moves on or off a saved channel.
const lent = {}; // radio → channel that is heard only because the dial came by
function carry(id, from, to) {
  const was = playing(id) || from && lent[id] === from.id;
  if (from && lent[id] === from.id) audio.set(from.id, false);
  lent[id] = 0;
  if (!was) return;
  if (!to) { listen(id, true); return; }
  if (playing(id)) audio.set(own[id], false);
  if (!audio.listening.has(to.id)) { audio.set(to.id, true); lent[id] = to.id; }
}
// Tuning (steps, seek, the spectrum) takes the sound along. Jumping to another
// place does not: hold leaves the sound where it is, as a receiver of its own.
export function hold(id) {
  if (busy[id]) busy[id] = 3;
  if (playing(id)) own[id] = 0;
  lent[id] = 0;
}
const mine = r => r.temp && audio.temp.has(r.id) && audio.listening.has(r.id);
const left = (id, d) => state.receivers.find(r => mine(r) && r.radio === id && Math.abs(r.freq - d.freq) < 1000 && !Object.values(own).includes(r.id));
// pin holds a sound for good, also when the dial comes back to it.
const pinned = new Set();
export function pin(id, radio) {
  if (pinned.delete(id)) adopt(radio, dial(radio)); else { pinned.add(id); if (own[radio] === id) hold(radio); }
  if (radio === selected) drawDial();
}
// adopt makes a held receiver the dial's again when the dial comes back to it.
function adopt(id, d) {
  const h = left(id, d);
  if (!h || pinned.has(h.id)) return;
  if (playing(id)) { audio.set(h.id, false); return; }
  own[id] = h.id; Object.assign(d, { mode: h.mode, width: h.width || 0, squelch: h.squelch, clean: h.clean || '' });
}
// sounds lists what plays besides saved channels. dial: it follows the dial.
export const sounds = () => state.receivers.filter(mine).map(r => { const at = Object.keys(own).find(k => own[k] === r.id), d = at ? dial(at) : r; return { id: r.id, radio: r.radio, source: r.source, freq: d.freq, mode: d.mode, dial: !!at, pinned: pinned.has(r.id) }; });
// heard is the receiver that sounds at the dial: a channel's, or the VFO's.
function heard(id = selected) { const c = channelAt(dial(id)); return c ? audio.listening.has(c.id) ? c.id : 0 : playing(id) ? own[id] : left(id, dial(id) || {})?.id || 0; }
// push sends the dial to the receiver, one request at a time, latest wins.
// busy: 1 under way, 2 send again, 3 the dial has left it behind.
const busy = {};
async function push(id) {
  if (busy[id]) { busy[id] = 2; return; }
  busy[id] = 1;
  const d = dial(id), body = { name: 'VFO', group: '', freq: d.freq, mode: d.mode, width: d.width, squelch: d.squelch, clean: d.clean || '', radio: id, temp: true };
  try {
    let rx;
    if (own[id] && state.receivers.some(r => r.id === own[id])) rx = await api('PUT', `/receivers/${own[id]}`, body);
    else { rx = await api('POST', '/receivers', body); own[id] = rx.id; audio.temp.add(rx.id); if (!state.receivers.some(r => r.id === rx.id)) state.receivers.push(rx); audio.set(rx.id, true); }
  } catch { /* already reported */ }
  const again = busy[id] === 2;
  if (busy[id] === 3) own[id] = 0;
  busy[id] = 0;
  if (again) push(id);
  drawDial();
}
function listen(id = selected, want = !heard(id)) {
  const r = state.radios.find(o => o.id === id), c = channelAt(dial(id));
  if (r && adsb(r)) return;
  if (c) { lent[id] = 0; audio.set(c.id, want); drawDial(); return; }
  if (!want) { const h = heard(id); if (h) audio.set(h, false); drawDial(); return; }
  audio.start();
  if (!r) return;
  if (!running(r)) { toast(`${title(r)} is not running`); return; }
  if (own[id] && state.receivers.some(o => o.id === own[id])) audio.set(own[id], true);
  push(id);
}

/* ---- moving a radio ---- */

const adsb = r => state.status?.adsb.radio === r.id;
// move points a radio elsewhere. known: the consequences were already accepted.
async function move(r, freq, known) {
  if (r.reservation) { toast(`${title(r)} is reserved by ${r.reservation.who}`, 'info'); return false; }
  if (adsb(r) && !known) { toast(`${title(r)} receives ADS-B. Give it another job first`, 'info'); return false; }
  if (r.auto && !known) {
    const rest = state.radios.filter(o => o !== r && running(o) && o.auto).map(title);
    if (!await ask(`Take ${title(r)} off the airband?`, `It then stays where you tune it, until you give it the job Airband again. ${rest.length ? `${rest.join(' and ')} ${rest.length > 1 ? 'keep' : 'keeps'} covering the airband.` : 'No other radio covers the airband.'}`, 'Tune it')) return false;
    known = true;
  }
  went = performance.now();
  return change(r, { freq, auto: false }, known);
}

// go tunes to a frequency: on a radio that has it in its window, else on the
// selected one if it is free, else on one the user picks. use: this radio.
// jump: what is heard stays where it is.
const beside = (r, hz) => Math.max(r.caps.min_freq, Math.round((hz - Math.min(r.rate / 8, 300e3)) / 1e5) * 1e5); // off centre, where the radio's own hum is not in the way
let going = false;
export async function go(hz, extra = {}, use, jump = false) {
  const old = dial();
  if (!(hz > 0) || going) return false;
  if (Math.abs(hz - 1090e6) < 2e6 && !use && state.status?.adsb.radio) { select(state.status.adsb.radio); return true; }
  const c = { freq: hz, ...(!old || bandAt(hz) !== bandAt(old.freq) ? { width: 0, clean: '', ...usual(hz) } : {}), ...extra }, w = c.width || modes[c.mode || old?.mode || 'am'].width;
  const has = o => o && running(o) && !adsb(o) && covers(o, hz, w), cur = current(), source = state.radios.find(o => o.id === saved().find(x => x.freq === hz)?.source);
  let r = use || [cur, source, ...state.radios].find(has);
  if (use || !r) {
    going = true;
    try {
      const free = cur && running(cur) && !cur.auto && !cur.reservation && !adsb(cur) && reaches(cur, hz) && !losses(cur, { freq: beside(cur, hz) });
      r = use || (free ? cur : await which('Tune a radio', hz));
      if (!r || !has(r) && !await move(r, beside(r, hz), !free)) return false;
    } finally { going = false; }
  }
  const sound = !jump && selected && r.id !== selected && (playing(selected) || lent[selected]), d = dial(r.id);
  if (jump) {
    if (selected) lent[selected] = 0;
    if (d.freq !== hz) { if (covers(r, d.freq)) hold(r.id); else if (r.id !== selected) quiet(r.id); }
  }
  went = performance.now();
  if (r.id !== selected) { if (sound) quiet(selected); select(r.id); }
  set(c); scope.show(hz);
  if (sound && !heard(r.id)) listen(r.id, true);
  return true;
}
function quiet(id) { if (playing(id)) audio.set(own[id], false); if (lent[id]) audio.set(lent[id], false); lent[id] = 0; }
export const vfo = () => active && (adsb(current() || {}) ? 1090e6 : dial()?.freq);
export const radio = () => selected;
export const whole = () => scope.setView(0, 1e12);
export const look = (lo, hi) => { const r = current(); if (scope.frame && r && covers(r, (lo + hi) / 2, hi - lo)) scope.setView(lo, hi); else soon = [lo, hi]; };
let soon = null; // a view to open as soon as the radio's spectrum arrives
export const round = hz => { const s = usual(hz).step; return Math.round(Math.round(hz / s) * s); };
function snap(hz) {
  const near = saved().map(r => r.freq).concat(places().map(p => p[0])).filter(f => Math.abs(scope.x(f) - scope.x(hz)) < 7).sort((a, b) => Math.abs(a - hz) - Math.abs(b - hz))[0];
  const s = bandAt(hz) === bandAt(dial().freq) ? dial().step : usual(hz).step;
  return near || Math.round(Math.round(hz / s) * s);
}
const stepBy = n => { const d = dial(), k = d.freq / d.step, near = Math.round(k), at = Math.abs(k - near) < .002 ? near + n : n > 0 ? Math.floor(k) + n : Math.ceil(k) + n; go(Math.round(at * d.step)); };

// seek finds the next carrier in view, up or down.
function seek(dir) {
  const f = scope.frame, d = dial();
  if (!f) return;
  const bin = (f.hi - f.lo) / f.bins.length, data = scope.smooth, away = Math.max(width(d) * .75, bin * 2), found = [], bar = 2 * (scope.floor + 140 + 9);
  for (let i = 1; i < data.length - 1; i++) if (data[i] > bar && data[i] >= data[i - 1] && data[i] > data[i + 1]) found.push([f.lo + (i + .5) * bin, data[i]]);
  const r = current(), list = found.filter(p => Math.abs(p[0] - d.freq) > away && Math.abs(p[0] - r.freq) > 3 * bin && covers(r, p[0], width(d)));
  const side = list.filter(p => (p[0] - d.freq) * dir > 0), pool = side.length ? side : list; // around the end
  if (!pool.length) { toast('No other signal in view right now', 'info'); return; }
  let best = pool.reduce((a, b) => (b[0] - a[0]) * dir < 0 ? b : a);
  for (const p of pool) if (Math.abs(p[0] - best[0]) < away && p[1] > best[1]) best = p; // its strongest part
  set({ freq: snap(best[0]) });
  scope.show(dial().freq);
}

export function select(id) {
  if (!state.radios.some(r => r.id === id)) return;
  const same = id === selected && scope.sock;
  selected = id; store('radio', id);
  settle(current());
  if (active && !same) { scope.setPalette(); scope.open(id, views[id]); }
  drawAll(); retune();
  if (dial()) emit('tuned', vfo() || 0);
}

/* ---- dial ---- */

const places10 = [9, 8, 7, 6, 5, 4, 3, 2, 1, 0];
function buildDial() {
  for (const p of places10) {
    const n = el('span', { class: 'digit', 'data-p': p }, '0');
    n.onclick = e => { const b = n.getBoundingClientRect(); turnDigit(p, e.clientY < b.top + b.height / 2 ? 1 : -1); };
    n.addEventListener('wheel', e => { e.preventDefault(); e.stopPropagation(); wheel(e, k => turnDigit(p, k)); }, { passive: false });
    $('digits').append(n);
    if (p === 6) $('digits').append(el('span', { class: 'dot' }, '.')); else if (p === 9 || p === 3) $('digits').append(el('span', { class: 'thin' }));
  }
  $('modes').append(...Object.entries(modes).map(([k, m]) => el('option', { value: k }, m.name)));
  $('modes').onchange = e => setMode(e.target.value);
  $('clean').append(...[['off', 'Off'], ['light', 'Light'], ['', 'Normal'], ['strong', 'Strong']].map(([v, t]) => el('option', { value: v }, t)));
  $('clean').onchange = e => set({ clean: e.target.value });
  $('width').onchange = e => set({ width: +e.target.value });
  $('step').append(...steps.map(s => el('option', { value: Math.round(s) }, s < 1000 ? `${s} Hz` : khz(s))));
  $('step').onchange = e => set({ step: steps.find(s => Math.round(s) === +e.target.value) });
  $('squelch').oninput = e => set({ squelch: +e.target.value });
  $('sq-auto').onclick = () => set({ squelch: dial().squelch < 0 ? 10 : -1 });
  const press = [['listen', 'mute', () => listen()], ['tape', 'record', tape], ['down', 'left', () => stepBy(-1)], ['up', 'right', () => stepBy(1)], ['seek-down', 'prev', () => seek(-1)], ['seek-up', 'next', () => seek(1)], ['keep', 'bookmark', () => edit(channelAt(dial()) || { ...dial(), temp: true, radio: '' })]];
  for (const [id, i, fn] of press) { $(id).prepend(icon(i)); $(id).onclick = fn; }
}
const setMode = k => set({ mode: k, squelch: k === 'wfm' || k === 'cw' ? 0 : k === 'am' ? -1 : 6 });
const turnDigit = (p, k) => { const v = dial().freq + k * 10 ** p; if (v > 0) go(v); };
let turned = 0;
function wheel(e, fn) { turned += e.deltaMode ? e.deltaY * 30 : e.deltaY; while (Math.abs(turned) >= 40) { fn(turned > 0 ? -1 : 1); turned -= Math.sign(turned) * 40; } }
const show_ = (id, v) => { $(id).hidden = !v; };
function drawDial() {
  const d = dial(), r = current();
  if (!d || !r || !active) return;
  const beacon = adsb(r), hz = beacon ? 1090e6 : d.freq, s = String(hz).padStart(10, '0'), key = badge(r).outerHTML + title(r);
  let lead = true;
  const on = $('rx-radio');
  if (on.key !== key) { on.key = key; on.replaceChildren(badge(r), title(r)); }
  for (const n of [$('rx'), $('desk')]) { n.classList.toggle('adsb', beacon); n.classList.toggle('dark', !running(r)); }
  text($('s-of'), `${mhz(hz)} MHz`);
  const by = $('s-by'); if (by.key !== key) { by.key = key; by.replaceChildren(badge(r)); by.title = `Measured by ${title(r)}`; }
  $('digits').querySelectorAll('.digit').forEach((n, i) => { if (s[i] !== '0' || i > 2) lead = false; text(n, s[i]); n.classList.toggle('lead', lead); n.classList.toggle('first', i === 0); });
  const known = channelAt(d), place = known ? null : placeAt(d.freq);
  text($('dial-name'), beacon ? 'Mode S and ADS-B' : known ? known.name : place ? place[1] : bandAt(d.freq) || 'Unallocated');
  text($('dial-band'), beacon ? '1090ES' : known ? known.group || '' : place ? bandAt(d.freq) : 'Not saved');
  if (beacon) { text($('scope-notice'), ''); meaning.show(null); return; }
  $('modes').value = d.mode; $('modes').disabled = !!known; $('modes').parentElement.dataset.tip = known ? 'This is a saved channel. Edit it to change the mode.' : '';
  const w = $('width'), list = [...new Set([...modes[d.mode].widths, width(d)])].sort((a, b) => a - b), k = list.join();
  if (w.key !== k) { w.key = k; w.replaceChildren(...list.map(v => el('option', { value: v }, khz(v)))); }
  w.value = width(d);
  $('step').value = Math.round(d.step);
  if (!$('squelch').matches(':active')) $('squelch').value = Math.max(0, d.squelch);
  show_('sq-box', d.mode !== 'wfm'); show_('clean-box', d.mode === 'am'); show_('sq-auto', d.mode === 'am'); $('sq-auto').setAttribute('aria-pressed', d.squelch < 0);
  $('clean').value = d.clean === 'normal' ? '' : d.clean || '';
  text($('squelch-text'), d.squelch < 0 ? 'auto' : d.squelch ? `${d.squelch} dB` : 'open');
  const live = !!heard(), l = $('listen');
  if (l.on !== live) { l.on = live; l.firstChild.replaceWith(icon(live ? 'sound' : 'mute')); }
  l.classList.toggle('on', live); l.setAttribute('aria-pressed', live); text(l.lastChild, live ? 'Monitoring' : 'Monitor'); l.disabled = !running(r);
  if ($('keep').known !== !!known) { $('keep').known = !!known; $('keep').replaceChildren(icon(known ? 'edit' : 'bookmark'), el('span', {}, known ? 'Edit' : 'Save')); $('keep').dataset.tip = known ? 'Edit this channel' : 'Save as a channel'; }
  show_('tape', live || audio.taping);
  $('tape').classList.toggle('taping', !!audio.taping); text($('tape').lastChild, audio.taping ? `${Math.floor((Date.now() - audio.taping.since) / 1000)} s` : 'Record');
  text($('scope-notice'), running(r) ? scope.late ? `No data from this radio for ${Math.floor(scope.late)} s` : covers(r, d.freq) ? '' : `${mhz(d.freq)} MHz is outside this radio's window. Click the spectrum to tune within it.` : { off: 'This radio is off.', missing: 'This radio is not connected.', starting: 'Starting…', error: r.health.error }[r.health.state] || '');
  meaning.show({ hz: d.freq, mode: d.mode, radio: r.id, covered: running(r) && covers(r, d.freq) });
}
function tape() { const d = dial(); audio.tape(heard(), `${title(current())} ${mhz(d.freq)} ${new Date().toISOString().slice(0, 19).replace(/:/g, '')}Z`); drawDial(); }
function retune() {
  const r = current(), d = dial();
  if (!active || !r) return;
  if (adsb(r)) { channel.stop(); meter.stop(); return; }
  const rate = d.mode === 'wfm' ? 240000 : 48000;
  if (running(r) && covers(r, d.freq, rate * .8)) channel.tune(r.id, d.freq, rate); else channel.stop();
  if (running(r) && covers(r, d.freq)) meter.tune(r.id, d); else meter.stop();
}

/* ---- where to go ---- */

export function places() { // [frequency, name, kind]
  if (places.of === state.area && places.list) return places.list;
  const h = state.area?.home, out = [];
  places.of = state.area;
  if (h?.ident) {
    for (const f of h.frequencies || []) out.push([Math.round(f.mhz * 1e6), `${h.iata || h.ident} ${f.type}${f.name && f.name !== f.type ? ' ' + f.name : ''}`, 'Airport']);
    for (const n of [...state.area.navaids || []].filter(n => n.khz >= 100000).sort((a, b) => distance(h.lat, h.lon, a.lat, a.lon) - distance(h.lat, h.lon, b.lat, b.lon)).slice(0, 10)) out.push([n.khz * 1000, `${n.ident} ${n.name} ${n.type}`, 'Navaids nearby']);
  }
  out.push([121.5e6, 'Emergency', 'Everywhere'], [123.45e6, 'Air to air', 'Everywhere'], [162.4e6, 'Weather radio', 'Everywhere'], [162.475e6, 'Weather radio', 'Everywhere'], [162.55e6, 'Weather radio', 'Everywhere'], [156.8e6, 'Marine channel 16', 'Everywhere'], [131.55e6, 'ACARS', 'Everywhere'], [136.975e6, 'VDL mode 2', 'Everywhere'], [1090e6, 'ADS-B', 'Everywhere'], [8.891e6, 'HF North Atlantic', 'Everywhere']);
  return places.list = out;
}
// placeAt names a frequency. On the navigation band a beacon goes first.
export function placeAt(hz) { const all = places().filter(p => Math.abs(p[0] - hz) < 1000); return hz >= 108e6 && hz < 118e6 && all.find(p => p[2] === 'Navaids nearby') || all[0]; }
// parse reads a frequency as people type it: MHz, kHz from 6100 up, or hertz.
const parse = q => { const v = parseFloat(q.replace(',', '.')); return /^[0-9.,]+( *[mk]?hz)?$/i.test(q) && v > 0 ? Math.round(/k/i.test(q) ? v * 1e3 : v < 6100 ? v * 1e6 : v < 1e7 ? v * 1e3 : v) : 0; };
function finder(open) {
  const box = $('find-list'), input = $('find-text');
  box.hidden = !open; input.setAttribute('aria-expanded', !!open);
  if (!open) return;
  const q = input.value.trim().toLowerCase(), hz = parse(q), all = [...[...saved()].sort((a, b) => !!a.minor - !!b.minor || a.freq - b.freq).map(x => [x.freq, x.name, 'Saved channels', x.group]), ...places()].filter(p => !q || `${p[1]} ${p[3] || ''} ${mhz(p[0])}`.toLowerCase().includes(q));
  const row = (p, name) => { const r = state.radios.find(o => running(o) && covers(o, p[0], 8000)); return el('button', { type: 'button', onclick: () => { input.value = ''; input.blur(); finder(false); tune(p[0]); } }, el('b', {}, mhz(p[0])), el('span', {}, name), r ? badge(r) : el('small', {}, 'tunes a radio')); }, kids = [];
  if (hz && !all.some(p => p[0] === hz)) kids.push(row([hz], `Tune here${bandAt(hz) ? `, ${bandAt(hz)}` : ''}`));
  for (const [g, items] of Map.groupBy(all, p => p[2])) kids.push(el('h3', {}, g), ...items.slice(0, q ? 60 : 24).map(p => row(p, p[1])));
  box.replaceChildren(...(kids.length ? kids : [el('p', { class: 'note' }, 'Nothing matches.')]));
}
function buildFind() {
  const input = $('find-text');
  $('find').prepend(icon('search'));
  input.onfocus = input.oninput = () => finder(true);
  input.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); $('find-list').querySelector('button')?.click(); } if (e.key === 'Escape') { e.stopPropagation(); input.value = ''; input.blur(); finder(false); } };
}

/* ---- pointer on the spectrum ---- */

function pointing() {
  const c = scope.canvas;
  let act = null;
  const at = e => { const b = c.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  const cursors = { levels: 'ns-resize', split: 'row-resize', axis: 'ew-resize', low: 'ew-resize', high: 'ew-resize', plot: 'crosshair' };
  c.onpointerdown = e => {
    if (!scope.frame || e.button) return;
    const [x, y] = at(e);
    c.setPointerCapture(e.pointerId);
    act = { kind: scope.where(x, y), x, y, range: scope.range, bottom: scope.levels[0], moved: false };
    document.activeElement?.blur();
  };
  c.onpointermove = e => {
    const [x, y] = at(e);
    if (!act) { scope.pointer = x > 44 && scope.frame ? [x, y] : null; c.style.cursor = cursors[scope.where(x, y)]; scope.dirty = true; return; }
    if (!act.moved && Math.hypot(x - act.x, y - act.y) < 5) return;
    act.moved = true; scope.drag = true;
    const d = dial(), hz = scope.hz(x);
    if (act.kind === 'levels') setLook({ auto: false, bottom: Math.round(act.bottom + (y - act.y) / scope.sh * style().span) });
    else if (act.kind === 'split') { scope.split = Math.max(.15, Math.min(.8, y / c.clientHeight)); store('split', scope.split); scope.dirty = true; }
    else if (act.kind === 'low' || act.kind === 'high') {
      const list = modes[d.mode].widths, w = Math.abs(hz - d.freq) * (d.mode === 'usb' || d.mode === 'lsb' ? 1 : 2), unit = d.mode === 'wfm' ? 5000 : d.mode === 'cw' ? 50 : 100;
      set({ width: Math.max(list[0], Math.min(list[list.length - 1], Math.round(w / unit) * unit)) });
    } else {
      const [a, b] = act.range, dx = (x - act.x) / scope.plot * (b - a), [lo, hi] = scope.window;
      act.over = a - dx < lo ? a - dx - lo : b - dx > hi ? b - dx - hi : 0;
      if (scope.view) scope.setView(a - dx, b - dx);
      text($('scope-hint'), Math.abs(act.over) > scope.frame.rate * .02 ? `Release to tune the radio to ${mhz(moveTo(act.over), 1)} MHz` : '');
    }
    c.style.cursor = act.kind === 'plot' ? 'grabbing' : cursors[act.kind];
  };
  const moveTo = over => Math.round((scope.frame.center + over) / 1e5) * 1e5;
  c.onpointerup = async e => {
    if (!act) return;
    const a = act, [x] = at(e);
    act = null; scope.drag = false;
    text($('scope-hint'), '');
    if (adsb(current())) return;
    if (!a.moved && (a.kind === 'plot' || a.kind === 'low' || a.kind === 'high')) tune(snap(scope.hz(x)), false);
    else if (a.moved && Math.abs(a.over || 0) > scope.frame.rate * .02) move(current(), moveTo(a.over)).then(ok => { if (ok) { went = 0; settle(current()); drawAll(); retune(); } });
  };
  c.onpointercancel = () => { act = null; scope.drag = false; text($('scope-hint'), ''); };
  c.onpointerleave = () => { scope.pointer = null; scope.dirty = true; };
  c.ondblclick = e => { if (scope.where(...at(e)) === 'levels') setLook({ auto: true }); };
  c.addEventListener('wheel', e => {
    e.preventDefault();
    const [x, y] = at(e), k = scope.where(x, y);
    if (k === 'levels') setLook({ span: Math.max(20, Math.min(120, style().span + Math.sign(e.deltaY) * 5)) });
    else if (e.shiftKey) wheel({ deltaY: e.deltaY || e.deltaX, deltaMode: e.deltaMode }, stepBy);
    else if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) { const [a, b] = scope.range, d = e.deltaX / scope.plot * (b - a); if (scope.view) scope.setView(a + d, b + d); }
    else scope.zoom(2 ** (Math.max(-120, Math.min(120, e.deltaMode ? e.deltaY * 30 : e.deltaY)) / 240), x);
  }, { passive: false });
  const o = $('overview'), jump = e => { const b = o.getBoundingClientRect(), [lo, hi] = scope.window, [p, q] = scope.range, m = lo + (e.clientX - b.left) / b.width * (hi - lo); if (scope.view) scope.setView(m - (q - p) / 2, m + (q - p) / 2); else scope.setView(m - (hi - lo) / 16, m + (hi - lo) / 16); };
  o.onpointerdown = e => { if (scope.frame) { o.setPointerCapture(e.pointerId); o.held = true; jump(e); } };
  o.onpointermove = e => o.held && jump(e);
  o.onpointerup = o.onpointercancel = () => { o.held = false; };
}
function buildDisplay() {
  const pop = $('display-tools'), tool = (i, t, fn) => el('button', { type: 'button', title: t, ariaLabel: t, onclick: fn }, icon(i));
  $('zoom').append(tool('minus', 'Zoom out (−)', () => scope.zoom(2)), tool('plus', 'Zoom in (+)', () => scope.zoom(.5)), el('button', { type: 'button', title: 'The whole window of the radio', onclick: whole }, 'Full'), el('button', { type: 'button', title: 'Close-up of the tuned channel', onclick: () => scope.show(dial().freq, dial().mode === 'wfm' ? 5e5 : 1e5) }, 'Channel'), tool('settings', 'Display and recording', () => { pop.hidden = !pop.hidden; }));
  pop.append(
    el('label', {}, 'Auto level', el('input', { type: 'checkbox', id: 'd-auto', onchange: e => setLook({ auto: e.target.checked, bottom: Math.round(scope.levels[0]) }) })),
    el('label', {}, 'Range', el('input', { type: 'range', id: 'd-span', min: 20, max: 120, step: 5, oninput: e => setLook({ span: +e.target.value }) })),
    el('label', {}, 'Averaging', el('input', { type: 'range', id: 'd-average', min: 1, max: 15, step: 1, oninput: e => setLook({ average: +e.target.value }) })),
    el('label', {}, 'Peak hold', el('input', { type: 'checkbox', id: 'd-peak', onchange: e => setLook({ peak: e.target.checked }) })),
    el('label', {}, 'Waterfall', el('select', { id: 'd-slow', onchange: e => setLook({ slow: +e.target.value }) }, ...[[1, 'Fast'], [3, 'Medium'], [10, 'Slow'], [40, 'Very slow']].map(([v, t]) => el('option', { value: v }, t)))),
    el('label', {}, 'Colours', el('select', { id: 'd-palette', onchange: e => { setLook({ palette: e.target.value }); scope.setPalette(); } }, ...Object.keys(palettes).map(k => el('option', { value: k }, k[0].toUpperCase() + k.slice(1))))),
    el('label', {}, 'Record IQ', el('select', { id: 'd-iq', onchange: e => { recordIQ(e.target.value); e.target.value = ''; } }, ...[['', 'Record…'], ['channel', 'Channel, 60 s'], ['wide', 'Full bandwidth, 5 s']].map(([v, t]) => el('option', { value: v }, t)))));
}
function recordIQ(what) {
  const r = current(), d = dial();
  if (!what || !running(r)) return;
  const q = what === 'wide' ? 'seconds=5' : `freq=${d.freq}&rate=${d.mode === 'wfm' ? 240000 : 48000}&seconds=60`;
  el('a', { href: `/api/iq?radio=${encodeURIComponent(r.id)}&${q}&format=cs16`, download: '' }).click();
  toast('Recording raw samples. The browser saves the file when it is done', 'good');
}
function drawDisplay() { const o = style(); $('d-auto').checked = o.auto; $('d-span').value = o.span; $('d-average').value = o.average; $('d-peak').checked = o.peak; $('d-slow').value = o.slow; $('d-palette').value = o.palette; }

/* ---- meters, ten times a second and more ---- */

let held = 0, heldAt = 0;
function meters() {
  requestAnimationFrame(meters);
  if (!active || document.hidden) return;
  const t = performance.now();
  if (t - (meters.last || 0) < 45) return;
  meters.last = t;
  const d = dial(), l = meter.now, on = l?.carrier, snr = on ? Math.max(0, l.snr) : 0;
  if (!d || adsb(current() || {})) return;
  if (snr >= held || t - heldAt > 1500) { held = snr; heldAt = t; }
  const c = v => `${Math.max(0, Math.min(100, v / 60 * 100))}%`, sig = $('sig');
  $('s-bar').style.width = c(snr); $('s-peak').style.left = c(held); $('s-peak').hidden = !held;
  $('s-squelch').hidden = !l || !(l.need > 0); if (l) $('s-squelch').style.left = c(l.need);
  sig.classList.toggle('quiet', !on);
  text($('s-text'), on ? snr.toFixed(0) : l ? 'No signal' : '–'); text($('s-unit'), on ? 'dB SNR' : l ? '' : 'no data');
  text($('s-level'), l ? l.signal.toFixed(0) : '–'); text($('s-noise'), l ? l.noise.toFixed(0) : '–');
  text($('s-offset'), on && d.mode === 'am' ? `${l.offset > 0 ? '+' : l.offset < 0 ? '−' : ''}${num(Math.abs(l.offset))} Hz` : '–');
  $('s-ghost').hidden = !l?.ghost; if (l?.ghost) text($('s-ghost'), `Not a transmission: a copy of ${mhz(l.ghost)} MHz, made in the receiver`);
  const hears = heard(), rx = state.receivers.find(r => r.id === (channelAt(d)?.id || hears));
  sig.classList.toggle('open', !!rx?.open && rx.source === selected);
  text($('s-lamp'), !rx?.source ? '' : rx.source !== selected ? `Sound from ${title(state.radios.find(r => r.id === rx.source) || { name: 'another radio' })}` : rx.open ? 'Squelch open' : 'Squelch closed');
  text($('snd-cap'), hears ? 'Audio' : 'Audio, not monitored');
  meaning.draw(l);
  const id = hears;
  if (audio.ctx && id !== tapped) {
    if (!analyser) { analyser = audio.ctx.createAnalyser(); analyser.fftSize = 4096; analyser.smoothingTimeConstant = .7; }
    if (tapped) try { audio.strip(tapped).disconnect(analyser); } catch { /* was not connected */ }
    if (id) audio.strip(id).connect(analyser);
    tapped = id;
  }
  sound($('sound'), id ? analyser : null);
}

/* ---- start ---- */

function drawAll() { if (!active) return; drawDial(); drawDisplay(); show_('overview', !!scope.view); }

// shown is whether the spectrum of a radio is open. The remembered radio is
// chosen before the radios are known, so being chosen says nothing.
export const shown = () => !!(current() && scope.sock);
export function show(on) {
  active = on;
  if (!scope) return;
  if (!on) { scope.close(); channel.stop(); meter.stop(); meaning.show(null); return; }
  if (!current() && state.radios.length) selected = (state.radios.find(r => running(r) && !adsb(r)) || state.radios[0]).id;
  if (current()) select(selected);
}

// Keys while the console is open. Returns true if the key was used.
export function key(e) {
  if (/^[0-9.]$/.test(e.key)) { e.preventDefault(); $('find-text').value = e.key; $('find-text').focus(); return true; }
  const act = { ArrowRight: () => stepBy(1), ArrowLeft: () => stepBy(-1), '+': () => scope.zoom(.5), '=': () => scope.zoom(.5), '-': () => scope.zoom(2), ' ': () => listen(), n: () => seek(1), p: () => seek(-1), g: () => $('find-text').focus(), '/': () => $('find-text').focus(), m: () => { if (channelAt(dial())) return; const k = Object.keys(modes); setMode(k[(k.indexOf(dial().mode) + 1) % k.length]); } }[e.key];
  if (!act || !dial() || adsb(current()) && ' np'.includes(e.key) || adsb(current()) && e.key.startsWith('Arrow')) return false;
  e.preventDefault(); act();
  return true;
}

export function start() {
  scope = new Scope($('scope'), $('overview'), {
    opts: style, vfo: () => { const d = dial(); return d && !adsb(current()) ? edges(d) : null; }, usable: () => current()?.caps.usable || 1, snap,
    marks: () => saved().map(r => ({ freq: r.freq, name: r.minor && !r.open && scope.range[1] - scope.range[0] > 2.5e6 ? '' : scope.range[1] - scope.range[0] < 6e6 ? `${r.name} ${mhz(r.freq)}` : r.name, open: r.open && r.source === selected })).sort((a, b) => a.freq - b.freq),
    viewed: v => { views[selected] = v; show_('overview', !!v); scope.dirty = true; },
    fresh: () => { if (soon) { const [a, b] = soon; soon = null; scope.setView(a, b); } },
  });
  scope.split = store('split') ?? .4;
  channel = new Channel($('channel'), () => { const d = dial(); return d && edges(d); });
  meter = new Meter();
  buildDial(); buildDisplay(); buildFind(); pointing();
  document.addEventListener('pointerdown', e => { if (!e.target.closest('#find')) finder(false); if (!e.target.closest('#display-tools, #zoom')) $('display-tools').hidden = true; });
  // A radio that was locked again has left what the VFO was playing.
  on('radios', () => { for (const r of state.radios) if (r.auto && playing(r.id) && !covers(r, dial(r.id).freq)) audio.set(own[r.id], false); });
  on('radios status', () => { if (active && current()) { settle(current()); drawDial(); retune(); } });
  // Somebody may have changed the channel elsewhere.
  on('receivers receiver', () => { if (keeping) return; for (const d of Object.values(sets)) { const c = channelAt(d); if (c) Object.assign(d, ofChannel(c)); } });
  on('receivers receiver listening taping', () => { if (active) drawDial(); });
  let was = 0;
  setInterval(() => { if (active && (audio.taping || scope.late || was)) { was = scope.late; scope.dirty = true; drawDial(); } }, 500);
  requestAnimationFrame(meters);
}
