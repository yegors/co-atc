// Exploring the spectrum with a dial. Every radio has its own dial and view.
// Tuning past the edge of a window borrows a radio for as long as this page
// is open; then it goes back to work by itself.
import { $, el, icon, text, api, mhz, toast, store, num } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';
import { Scope, Channel, sound, palettes, bands, bandAt } from './waterfall.js';
import { distance } from './geo.js';
import { clarity } from './tip.js';
import * as meaning from './meaning.js';
import { placeAt } from './ribbon.js';
import { ask, change, edit, me, modes, khz, title, saved, running, covers, stateWord } from './radios.js';

const steps = [10, 100, 1000, 5000, 25000 / 3, 10000, 12500, 25000, 50000, 100000, 200000, 1000000];
// What is usual at a frequency.
const usual = hz => hz < 108e6 && hz > 87.5e6 ? { mode: 'wfm', step: 100000, squelch: 0 } : hz >= 108e6 && hz < 137e6 || hz >= 225e6 && hz < 400e6 || hz >= 960e6 && hz < 1215e6 ? { mode: 'am', step: 25000, squelch: -1 }
  : hz < 30e6 ? { mode: hz < 1.8e6 ? 'am' : 'usb', step: 1000, squelch: 0 } : { mode: 'nfm', step: 12500, squelch: 6 };

let selected = store('radio'), active = false, scope, channel, analyser = null, tapped = 0;
const sets = {}; // radio → its dial { freq, mode, width, squelch, step }
const own = {}; // radio → id of the receiver that plays it
const views = {}; // radio → visible part of its spectrum
const current = () => state.radios.find(r => r.id === selected);
const playing = id => !!own[id] && audio.listening.has(own[id]) && state.receivers.some(r => r.id === own[id]);
const defaults = { auto: true, span: 60, bottom: -100, palette: 'night', average: 3, peak: false, slow: 1 };
const looks = store('looks') || {};
const look = () => looks[selected] ||= { ...defaults };
const setLook = c => { Object.assign(look(), c); store('looks', looks); drawDisplay(); scope.dirty = true; };

function dial(id = selected) {
  const r = state.radios.find(o => o.id === id);
  if (!r) return null;
  return sets[id] ||= r.vfo ? { ...r.vfo } : { freq: saved().find(x => x.source === id)?.freq || r.freq, width: 0, ...usual(r.freq) };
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
  Object.assign(d, change);
  if (change.mode && change.width === undefined) d.width = 0;
  d.freq = Math.round(d.freq); d.step = Math.round(d.step);
  const p = placeAt(d.freq); if (p && id === selected) { been[p.key] = d.freq; store('been', been); }
  if (id === selected) { drawDial(); scope.dirty = true; retune(); }
  clearTimeout(timers[id]);
  timers[id] = setTimeout(() => patch(id, { vfo: { freq: d.freq, mode: d.mode, width: d.width, squelch: d.squelch, step: d.step } }).catch(() => {}), 600);
  if (own[id] && playing(id)) push(id);
}
// push sends the dial to the receiver, one request at a time, latest wins.
const busy = {};
async function push(id) {
  if (busy[id]) { busy[id] = 2; return; }
  busy[id] = 1;
  const d = dial(id), body = { name: 'Dial', group: '', freq: d.freq, mode: d.mode, width: d.width, squelch: d.squelch, radio: id, temp: true };
  try {
    let rx;
    if (own[id] && state.receivers.some(r => r.id === own[id])) rx = await api('PUT', `/receivers/${own[id]}`, body);
    else { rx = await api('POST', '/receivers', body); own[id] = rx.id; if (!state.receivers.some(r => r.id === rx.id)) state.receivers.push(rx); audio.set(rx.id, true); }
  } catch { /* already reported */ }
  const again = busy[id] === 2;
  busy[id] = 0;
  if (again) push(id);
  drawDial();
}
function listen(id = selected, want = !playing(id)) {
  const r = state.radios.find(o => o.id === id);
  if (!want) { if (own[id]) audio.set(own[id], false); drawDial(); return; }
  audio.start();
  if (!running(r)) { toast(`${title(r)} is not running`); return; }
  if (own[id] && state.receivers.some(o => o.id === own[id])) audio.set(own[id], true);
  push(id);
}

/* ---- borrowing a radio ---- */

const lent = new Set(); // radios this page has borrowed
// borrow takes a radio off its work and points it elsewhere. The reservation
// runs out by itself soon after the page is gone.
async function borrow(r, freq) {
  const h = r.reservation;
  if (h && h.who !== me) { toast(`${title(r)} is lent to ${h.who} until ${new Date(h.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`, 'info'); return false; }
  if (!lent.has(r.id)) {
    const adsb = state.status?.adsb.radio === r.id, only = saved().filter(x => x.source === r.id && !state.radios.some(o => o !== r && running(o) && covers(o, x.freq, 8000)));
    if ((adsb || only.length) && !await ask(`Borrow ${title(r)}?`, adsb ? 'The map gets no aircraft positions while you explore with it.' : `It is the only radio that hears ${only.length === 1 ? only[0].name : only.length + ' of your channels'} now. The others take over what they can. Everything returns when you leave this page.`, 'Borrow it')) return false;
  }
  try {
    await api('POST', `/radios/${r.id}/reservation`, { who: me, minutes: 2 });
    Object.assign(r, await api('PATCH', `/radios/${r.id}`, { freq, auto: true, who: me }));
    if (!lent.has(r.id)) toast(`${title(r)} is yours. It goes back to work when you leave`, 'good');
    lent.add(r.id);
  } catch { return false; }
  return true;
}
export function giveBack() {
  for (const id of lent) { lent.delete(id); fetch(`/api/radios/${id}/reservation?who=${encodeURIComponent(me)}`, { method: 'DELETE', keepalive: true }).catch(() => {}); if (own[id]) audio.set(own[id], false); }
  if (active) drawAll();
}
setInterval(() => { for (const id of lent) fetch(`/api/radios/${id}/reservation`, { method: 'POST', body: JSON.stringify({ who: me, minutes: 2 }) }).catch(() => {}); }, 60000);

// go tunes to a frequency. A radio that has it in its window anyway is best;
// otherwise the one that is missed least is borrowed.
const beside = (r, hz) => Math.max(r.caps.min_freq, Math.round((hz - Math.min(r.rate / 8, 300e3)) / 1e5) * 1e5); // off centre, where the radio's own hum is not in the way
async function go(hz, extra = {}, at) {
  const old = dial();
  if (!(hz > 0)) return false;
  const c = { freq: hz, ...(!old || bandAt(hz) !== bandAt(old.freq) ? { width: 0, ...usual(hz) } : {}), ...extra }, w = c.width || modes[c.mode || old.mode].width;
  const able = state.radios.filter(r => running(r) && reaches(r, hz)), adsb = r => state.status?.adsb.radio === r.id;
  let r = [current(), ...able].find(o => o && running(o) && covers(o, hz, w));
  if (!r) {
    const free = able.filter(o => !o.reservation || o.reservation.who === me);
    r = [...free].sort((a, b) => adsb(a) - adsb(b) || lent.has(b.id) - lent.has(a.id) || a.rate - b.rate)[0];
    if (!r) { toast(able.length ? 'Every radio that reaches this is lent out' : 'No running radio reaches that frequency', 'info'); return false; }
    if (!await borrow(r, at || beside(r, hz))) return false;
  }
  const heard = playing(selected);
  if (r.id !== selected) { if (heard) audio.set(own[selected], false); select(r.id); }
  set(c); scope.show(hz);
  if (heard && !playing(r.id)) listen(r.id, true);
  return true;
}
// tuneTo is for links elsewhere.
export async function tuneTo(hz) {
  audio.start();
  if (await go(hz, usual(hz))) listen(selected, true);
}
// visit goes to a part of the spectrum, to where one was last or to the
// strongest signal there.
const been = store('been') || {};
export async function visit(p) {
  const d = dial();
  if (d && d.freq >= p.lo && d.freq <= p.hi && current() && covers(current(), d.freq)) return;
  if (been[p.key]) { await go(been[p.key]); return; }
  const h = state.area?.home, vor = (state.area?.navaids || []).filter(n => n.khz >= 108000 && n.khz < 118000 && /VOR/.test(n.type) && !(n.outages || []).some(o => o.active)).sort((a, b) => distance(h.lat, h.lon, a.lat, a.lon) - distance(h.lat, h.lon, b.lat, b.lon))[0];
  const first = { fm: 98.1e6, beacon: vor ? vor.khz * 1000 : 113e6, marine: 162.4e6, military: 243e6 }[p.key] || (p.lo + p.hi) / 2;
  if (await go(first, {}, p.key === 'fm' ? 98e6 - 5e4 : undefined) && p.key !== 'beacon') setTimeout(() => strongest(p), 1500);
}
function strongest(p) {
  const f = scope.frame, s = scope.smooth;
  if (!f || !s || !active) return;
  const bin = (f.hi - f.lo) / s.length, r = current(), wide = p.key === 'fm' ? Math.round(6e4 / bin) : 0;
  let best = 0, at = 0;
  for (let i = wide; i < s.length - wide; i++) { const hz = f.lo + (i + .5) * bin; if (hz < (p.key === 'marine' ? 162.39e6 : p.lo) || hz > p.hi || !covers(r, hz, 2e5) || Math.abs(hz - r.freq) < 3 * bin) continue; let m = 0; for (let k = i - wide; k <= i + wide; k++) m += s[k]; m /= 2 * wide + 1; if (m > best) { best = m; at = hz; } }
  if (at) set({ freq: snap(at) });
}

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

function select(id) {
  if (!state.radios.some(r => r.id === id)) return;
  selected = id;
  store('radio', id);
  if (active) { scope.setPalette(); scope.open(id, views[id]); }
  drawAll(); retune();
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
  $('type-freq').append(icon('edit')); $('type-freq').onclick = () => entry('');
  $('freq-entry').onsubmit = e => { e.preventDefault(); const v = parseFloat($('freq').value.replace(',', '.')); entry(null); if (v > 0) go(Math.round((v < 6100 ? v * 1e6 : v < 1e7 ? v * 1e3 : v))); };
  $('freq').onblur = () => entry(null);
  $('freq').onkeydown = e => { if (e.key === 'Escape') { e.stopPropagation(); entry(null); } };
  for (const [k, m] of Object.entries(modes)) $('modes').append(el('button', { type: 'button', 'data-k': k, title: m.title, onclick: () => set({ mode: k, squelch: k === 'wfm' || k === 'cw' ? 0 : k === 'am' ? -1 : 6 }) }, m.name));
  $('width').onchange = e => set({ width: +e.target.value });
  $('step').append(...steps.map(s => el('option', { value: Math.round(s) }, s < 1000 ? `${s} Hz` : khz(s))));
  $('step').onchange = e => set({ step: steps.find(s => Math.round(s) === +e.target.value) });
  $('squelch').oninput = e => set({ squelch: +e.target.value });
  const press = [['listen', 'mute', () => listen()], ['tape', 'record', tape], ['down', 'left', () => stepBy(-1)], ['up', 'right', () => stepBy(1)], ['seek-down', 'prev', () => seek(-1)], ['seek-up', 'next', () => seek(1)], ['keep', 'bookmark', () => edit({ ...dial(), temp: true, radio: '' })], ['goto', 'search', () => toggleGoto()]];
  for (const [id, i, fn] of press) { $(id).prepend(icon(i)); $(id).onclick = fn; }
}
const turnDigit = (p, k) => { const v = dial().freq + k * 10 ** p; if (v > 0) go(v); };
let turned = 0;
function wheel(e, fn) { turned += e.deltaMode ? e.deltaY * 30 : e.deltaY; while (Math.abs(turned) >= 40) { fn(turned > 0 ? -1 : 1); turned -= Math.sign(turned) * 40; } }
function entry(first) {
  const open = first !== null;
  $('freq-entry').hidden = !open; $('digits').hidden = open;
  if (open) { $('freq').value = first; $('freq').focus(); }
}

function drawDial() {
  const d = dial(), r = current();
  if (!d || !r) return;
  const s = String(d.freq).padStart(10, '0');
  let lead = true;
  $('digits').querySelectorAll('.digit').forEach((n, i) => { if (s[i] !== '0' || i > 2) lead = false; text(n, s[i]); n.classList.toggle('lead', lead); n.classList.toggle('first', i === 0); });
  text($('dial-band'), bandAt(d.freq) || 'No band listed');
  const known = saved().find(x => Math.abs(x.freq - d.freq) < 1000) || null, place = known ? null : places().find(p => Math.abs(p[0] - d.freq) < 1000);
  text($('dial-name'), known ? `${known.name}${known.group && known.group !== known.name ? ', ' + known.group : ''}` : place ? place[1] : '');
  for (const b of $('modes').children) b.setAttribute('aria-pressed', b.dataset.k === d.mode);
  const w = $('width'), list = [...new Set([...modes[d.mode].widths, width(d)])].sort((a, b) => a - b), key = list.join();
  if (w.key !== key) { w.key = key; w.replaceChildren(...list.map(v => el('option', { value: v }, khz(v)))); }
  w.value = width(d);
  $('step').value = Math.round(d.step);
  if (document.activeElement !== $('squelch')) $('squelch').value = d.squelch;
  $('squelch').disabled = d.mode === 'wfm';
  text($('squelch-text'), d.mode === 'wfm' ? 'not used' : d.squelch < 0 ? 'automatic' : d.squelch ? `+${d.squelch} dB` : 'open');
  const live = playing(selected), l = $('listen');
  if (l.on !== live) { l.on = live; l.firstChild.replaceWith(icon(live ? 'sound' : 'mute')); }
  l.classList.toggle('on', live); l.setAttribute('aria-pressed', live); text(l.lastChild, live ? 'Listening' : 'Listen'); l.disabled = !running(r);
  $('tape').disabled = !live && !audio.taping;
  $('tape').classList.toggle('taping', !!audio.taping); text($('tape').lastChild, audio.taping ? `Stop ${Math.floor((Date.now() - audio.taping.since) / 1000)} s` : 'Record');
  text($('scope-notice'), running(r) ? '' : { off: 'This radio is off.', missing: 'This radio is not connected.', starting: 'Starting…', error: r.health.error }[r.health.state] || '');
  meaning.show(active ? { hz: d.freq, mode: d.mode, known, covered: running(r) && covers(r, d.freq) } : null);
}
function tape() { const d = dial(); audio.tape(own[selected], `${title(current())} ${mhz(d.freq)} ${new Date().toISOString().slice(0, 19).replace(/:/g, '')}Z`); drawDial(); }
function retune() {
  const r = current(), d = dial();
  if (!active || !r) return;
  const rate = d.mode === 'wfm' ? 240000 : 48000;
  if (running(r) && covers(r, d.freq, rate * .8)) channel.tune(r.id, d.freq, rate); else channel.stop();
}

/* ---- where to go ---- */

function places() { // [frequency, name, kind]
  if (places.of === state.area && places.list) return places.list;
  const h = state.area?.home, out = [];
  places.of = state.area;
  if (h?.ident) {
    for (const f of h.frequencies || []) out.push([Math.round(f.mhz * 1e6), `${h.iata || h.ident} ${f.type}${f.name && f.name !== f.type ? ' ' + f.name : ''}`, 'Airport']);
    for (const n of [...state.area.navaids || []].filter(n => n.khz >= 100000).sort((a, b) => distance(h.lat, h.lon, a.lat, a.lon) - distance(h.lat, h.lon, b.lat, b.lon)).slice(0, 10)) out.push([n.khz * 1000, `${n.ident} ${n.name} ${n.type}`, 'Navaids nearby']);
  }
  out.push([121.5e6, 'Emergency', 'Everywhere'], [123.45e6, 'Pilots air to air', 'Everywhere'], [162.4e6, 'Weather radio', 'Everywhere'], [162.475e6, 'Weather radio', 'Everywhere'], [162.55e6, 'Weather radio', 'Everywhere'], [156.8e6, 'Marine channel 16', 'Everywhere'], [131.55e6, 'ACARS', 'Everywhere'], [136.975e6, 'VDL mode 2', 'Everywhere'], [1090e6, 'ADS-B', 'Everywhere'], [8.891e6, 'HF North Atlantic', 'Everywhere']);
  return places.list = out;
}
function toggleGoto(open = $('goto-pop').hidden) {
  const box = $('goto-pop');
  box.hidden = !open; $('goto').setAttribute('aria-expanded', open);
  if (!open) return;
  const list = el('div'), find = el('input', { type: 'search', placeholder: 'Name or frequency', ariaLabel: 'Find a frequency' });
  const r = current(), fill = () => {
    const q = find.value.trim().toLowerCase(), all = [...saved().map(x => [x.freq, x.name, 'Your channels', x.mode]), ...places(), ...bands.map(b => [Math.round((b[0] + b[1]) / 2 * 1e6), b[2], 'Bands'])].filter(p => reaches(r, p[0]) && (!q || `${p[1]} ${mhz(p[0])}`.toLowerCase().includes(q)));
    const kids = [];
    for (const [g, items] of Map.groupBy(all, p => p[2])) kids.push(el('h3', {}, g), ...items.map(p => el('button', { type: 'button', class: covers(r, p[0], 8000) ? 'near' : '', onclick: () => { toggleGoto(false); go(p[0], p[3] ? { mode: p[3] } : usual(p[0])); } }, el('b', {}, mhz(p[0])), el('span', {}, p[1]))));
    list.replaceChildren(...(kids.length ? kids : [el('p', { class: 'note' }, 'Nothing matches.')]));
  };
  find.oninput = fill;
  find.onkeydown = e => { if (e.key === 'Enter') list.querySelector('button')?.click(); if (e.key === 'Escape') { e.stopPropagation(); toggleGoto(false); } };
  fill();
  box.replaceChildren(find, list, el('p', { class: 'note' }, 'Bright ones are in reach now. Others move the radio.'));
  find.focus();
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
    if (act.kind === 'levels') setLook({ auto: false, bottom: Math.round(act.bottom + (y - act.y) / scope.sh * look().span) });
    else if (act.kind === 'split') { scope.split = Math.max(.15, Math.min(.8, y / c.clientHeight)); store('split', scope.split); scope.dirty = true; }
    else if (act.kind === 'low' || act.kind === 'high') {
      const list = modes[d.mode].widths, w = Math.abs(hz - d.freq) * (d.mode === 'usb' || d.mode === 'lsb' ? 1 : 2), unit = d.mode === 'wfm' ? 5000 : d.mode === 'cw' ? 50 : 100;
      set({ width: Math.max(list[0], Math.min(list[list.length - 1], Math.round(w / unit) * unit)) });
    } else {
      const [a, b] = act.range, dx = (x - act.x) / scope.plot * (b - a), [lo, hi] = scope.window;
      act.over = a - dx < lo ? a - dx - lo : b - dx > hi ? b - dx - hi : 0;
      if (scope.view) scope.setView(a - dx, b - dx);
      text($('scope-hint'), Math.abs(act.over) > scope.frame.rate * .02 ? `Let go to move the radio to ${mhz(moveTo(act.over), 1)} MHz` : '');
    }
    c.style.cursor = act.kind === 'plot' ? 'grabbing' : cursors[act.kind];
  };
  const moveTo = over => Math.round((scope.frame.center + over) / 1e5) * 1e5;
  c.onpointerup = async e => {
    if (!act) return;
    const a = act, [x] = at(e);
    act = null; scope.drag = false;
    text($('scope-hint'), '');
    if (!a.moved && (a.kind === 'plot' || a.kind === 'low' || a.kind === 'high')) go(snap(scope.hz(x)), known(snap(scope.hz(x))));
    else if (a.moved && Math.abs(a.over || 0) > scope.frame.rate * .02) borrow(current(), moveTo(a.over)).then(drawAll);
  };
  c.onpointercancel = () => { act = null; scope.drag = false; text($('scope-hint'), ''); };
  c.onpointerleave = () => { scope.pointer = null; scope.dirty = true; };
  c.ondblclick = e => { if (scope.where(...at(e)) === 'levels') setLook({ auto: true }); };
  c.addEventListener('wheel', e => {
    e.preventDefault();
    const [x, y] = at(e), k = scope.where(x, y);
    if (k === 'levels') setLook({ span: Math.max(20, Math.min(120, look().span + Math.sign(e.deltaY) * 5)) });
    else if (e.shiftKey) wheel({ deltaY: e.deltaY || e.deltaX, deltaMode: e.deltaMode }, stepBy);
    else if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) { const [a, b] = scope.range, d = e.deltaX / scope.plot * (b - a); if (scope.view) scope.setView(a + d, b + d); }
    else scope.zoom(2 ** (Math.max(-120, Math.min(120, e.deltaMode ? e.deltaY * 30 : e.deltaY)) / 240), x);
  }, { passive: false });
  const o = $('overview'), jump = e => { const b = o.getBoundingClientRect(), [lo, hi] = scope.window, [p, q] = scope.range, m = lo + (e.clientX - b.left) / b.width * (hi - lo); if (scope.view) scope.setView(m - (q - p) / 2, m + (q - p) / 2); else scope.setView(m - (hi - lo) / 16, m + (hi - lo) / 16); };
  o.onpointerdown = e => { if (scope.frame) { o.setPointerCapture(e.pointerId); o.held = true; jump(e); } };
  o.onpointermove = e => o.held && jump(e);
  o.onpointerup = o.onpointercancel = () => { o.held = false; };
}
const known = hz => { const r = saved().find(x => x.freq === hz); return r ? { mode: r.mode, width: r.width || 0 } : {}; };

function buildDisplay() {
  const zoomTo = span => scope.show(dial().freq, span);
  $('display-tools').append(
    el('div', { class: 'seg', role: 'group', ariaLabel: 'Zoom' }, el('button', { type: 'button', title: 'Zoom out (−)', onclick: () => scope.zoom(2) }, icon('minus')), el('button', { type: 'button', title: 'Zoom in (+)', onclick: () => scope.zoom(.5) }, icon('plus')), el('button', { type: 'button', onclick: () => scope.setView(0, 1e12) }, 'All'), el('button', { type: 'button', title: 'Zoom to the dial', onclick: () => zoomTo(1e6) }, '1 MHz'), el('button', { type: 'button', title: 'Zoom to the channel', onclick: () => zoomTo(dial().mode === 'wfm' ? 5e5 : 1e5) }, 'Channel')),
    el('label', {}, el('input', { type: 'checkbox', id: 'd-auto', onchange: e => setLook({ auto: e.target.checked, bottom: Math.round(scope.levels[0]) }) }), 'Auto level'),
    el('label', {}, 'Range', el('input', { type: 'range', id: 'd-span', min: 20, max: 120, step: 5, oninput: e => setLook({ span: +e.target.value }) })),
    el('label', {}, 'Smooth', el('input', { type: 'range', id: 'd-average', min: 1, max: 15, step: 1, oninput: e => setLook({ average: +e.target.value }) })),
    el('label', {}, el('input', { type: 'checkbox', id: 'd-peak', onchange: e => setLook({ peak: e.target.checked }) }), 'Peaks'),
    el('label', {}, 'Speed', el('select', { id: 'd-slow', onchange: e => setLook({ slow: +e.target.value }) }, ...[[1, 'Fast'], [3, 'Medium'], [10, 'Slow'], [40, 'Very slow']].map(([v, t]) => el('option', { value: v }, t)))),
    el('label', {}, 'Colours', el('select', { id: 'd-palette', onchange: e => { setLook({ palette: e.target.value }); scope.setPalette(); } }, ...Object.keys(palettes).map(k => el('option', { value: k }, k[0].toUpperCase() + k.slice(1))))),
    el('label', {}, 'Raw samples', el('select', { id: 'd-iq', onchange: e => { recordIQ(e.target.value); e.target.value = ''; } }, ...[['', 'Record…'], ['channel', 'Channel, 60 s'], ['wide', 'Whole window, 5 s']].map(([v, t]) => el('option', { value: v }, t)))));
}
function recordIQ(what) {
  const r = current(), d = dial();
  if (!what || !running(r)) return;
  const q = what === 'wide' ? 'seconds=5' : `freq=${d.freq}&rate=${d.mode === 'wfm' ? 240000 : 48000}&seconds=60`;
  el('a', { href: `/api/iq?radio=${encodeURIComponent(r.id)}&${q}&format=cs16`, download: '' }).click();
  toast('Recording raw samples. The browser saves the file when it is done', 'good');
}
function drawDisplay() { const o = look(); $('d-auto').checked = o.auto; $('d-span').value = o.span; $('d-average').value = o.average; $('d-peak').checked = o.peak; $('d-slow').value = o.slow; $('d-palette').value = o.palette; }

/* ---- meters, ten times a second and more ---- */

let held = 0, heldAt = 0;
function meters() {
  requestAnimationFrame(meters);
  if (!active || document.hidden) return;
  const t = performance.now();
  if (t - (meters.last || 0) < 45) return;
  meters.last = t;
  const l = channel.level && t - channel.level.at < 500 ? channel.level : null, d = dial(), snr = l ? l.snr : 0;
  if (!d) return;
  if (snr >= held || t - heldAt > 1500) { held = snr; heldAt = t; }
  const c = v => `${Math.min(100, v / 60 * 100)}%`;
  $('s-bar').style.width = c(snr); $('s-peak').style.left = c(held); $('s-squelch').style.left = c(d.squelch); $('s-squelch').hidden = !(d.squelch > 0) || d.mode === 'wfm';
  text($('s-text'), l ? `${snr.toFixed(0)} dB` : '–'); text($('s-word'), l ? snr < 2 ? 'Nothing here' : clarity(snr) : ''); text($('s-level'), l ? `${l.signal.toFixed(0)} dBFS` : '');
  const rx = state.receivers.find(r => r.id === own[selected]);
  $('smeter').classList.toggle('open', !!rx?.open && playing(selected)); text($('s-lamp'), playing(selected) ? rx?.open ? 'Sound' : 'Quiet' : 'Off');
  text($('s-offset'), rx?.open && d.mode === 'am' && Math.abs(rx.offset) > 20 ? `carrier ${rx.offset > 0 ? '+' : '−'}${num(Math.abs(rx.offset))} Hz` : '');
  const id = playing(selected) ? own[selected] : 0;
  if (audio.ctx && id !== tapped) {
    if (!analyser) { analyser = audio.ctx.createAnalyser(); analyser.fftSize = 4096; analyser.smoothingTimeConstant = .7; }
    if (tapped) try { audio.strip(tapped).disconnect(analyser); } catch { /* was not connected */ }
    if (id) audio.strip(id).connect(analyser);
    tapped = id;
  }
  sound($('sound'), id ? analyser : null);
}

/* ---- start ---- */

function drawAll() { if (!active) return; drawTabs(); drawDial(); drawDisplay(); }
function drawTabs() {
  const list = state.radios.filter(r => running(r) || r.id === selected), box = $('through'), key = list.map(r => r.id + title(r)).join();
  if (box.key !== key) { box.key = key; box.replaceChildren(...list.map(r => el('button', { type: 'button', 'data-id': r.id, onclick: () => select(r.id) }, title(r)))); }
  for (const b of box.children) b.setAttribute('aria-pressed', b.dataset.id === selected);
  const mine = lent.size > 0;
  $('give-back').hidden = !mine;
}

export function show(on) {
  active = on;
  if (!scope) return;
  if (!on) { scope.close(); channel.stop(); meaning.show(null); giveBack(); return; }
  if (!current() && state.radios.length) selected = (state.radios.find(r => running(r) && state.status?.adsb.radio !== r.id) || state.radios[0]).id;
  if (current()) select(selected);
}

// Keys while the console is open. Returns true if the key was used.
export function key(e) {
  if (/^[0-9.]$/.test(e.key)) { e.preventDefault(); entry(e.key); return true; }
  const act = { ArrowRight: () => stepBy(1), ArrowLeft: () => stepBy(-1), ArrowUp: () => stepBy(10), ArrowDown: () => stepBy(-10), '+': () => scope.zoom(.5), '=': () => scope.zoom(.5), '-': () => scope.zoom(2), ' ': () => listen(), n: () => seek(1), p: () => seek(-1), g: () => toggleGoto(true), m: () => { const k = Object.keys(modes); set({ mode: k[(k.indexOf(dial().mode) + 1) % k.length] }); }, Escape: () => toggleGoto(false), x: () => expert(!$('explore').classList.contains('expert')) }[e.key];
  if (!act || !dial()) return false;
  e.preventDefault(); act();
  return true;
}

const expert = v => { $('explore').classList.toggle('expert', v); $('more-controls').setAttribute('aria-pressed', v); store('expert', v); scope.dirty = true; };

export function start() {
  scope = new Scope($('scope'), $('overview'), {
    opts: look, vfo: () => { const d = dial(); return d && edges(d); }, usable: () => current()?.caps.usable || 1, snap,
    marks: () => saved().map(r => ({ freq: r.freq, name: scope.range[1] - scope.range[0] < 6e6 ? `${r.name} ${mhz(r.freq)}` : r.name, open: r.open && r.source === selected })).sort((a, b) => a.freq - b.freq),
    viewed: v => { views[selected] = v; },
  });
  scope.split = store('split') ?? .4;
  channel = new Channel($('channel'), () => { const d = dial(); return d && edges(d); });
  buildDial(); buildDisplay(); pointing();
  $('more-controls').onclick = () => expert(!$('explore').classList.contains('expert')); expert(store('expert') ?? false);
  $('give-back').onclick = giveBack;
  addEventListener('pagehide', giveBack);
  document.addEventListener('pointerdown', e => { if (!$('goto-pop').hidden && !e.target.closest('#goto-pop, #goto')) toggleGoto(false); });
  on('receivers', () => {
    // After a reload, take back the receivers this browser was hearing.
    for (const r of state.receivers) if (r.temp && r.radio && !own[r.radio] && audio.listening.has(r.id)) { own[r.radio] = r.id; sets[r.radio] = { ...dial(r.radio), freq: r.freq, mode: r.mode, width: r.width || 0, squelch: r.squelch }; }
    for (const id of audio.listening) if (!state.receivers.some(r => r.id === id) && !Object.values(own).includes(id)) audio.listening.delete(id);
  });
  on('radios status', () => { if (active) { if (!current()) show(true); drawTabs(); drawDial(); retune(); } });
  on('receivers receiver listening taping', () => { if (active) drawDial(); });
  setInterval(() => active && audio.taping && drawDial(), 500);
  requestAnimationFrame(meters);
}
