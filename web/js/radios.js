// The receiver console. Every radio is its own receiver with its own dial,
// mode, filter, squelch, step and view; they can all play at once.
import { $, el, icon, sync, text, api, mhz, ago, toast, store, num } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { Scope, Channel, sound, palettes, bands, bandAt } from './waterfall.js';
import { distance } from './geo.js';

const modes = {
  am: { name: 'AM', title: 'AM: aircraft voice, ATIS, broadcast', width: 8000, widths: [3000, 5000, 6000, 8000, 10000, 15000] },
  nfm: { name: 'NFM', title: 'Narrow FM: marine, amateur, weather radio', width: 12000, widths: [5000, 8000, 12000, 15000] },
  wfm: { name: 'WFM', title: 'Wide FM: broadcast stations', width: 180000, widths: [80000, 120000, 180000, 220000] },
  usb: { name: 'USB', title: 'Upper sideband: aeronautical HF, amateur', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  lsb: { name: 'LSB', title: 'Lower sideband: amateur below 10 MHz', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  cw: { name: 'CW', title: 'Morse', width: 500, widths: [100, 250, 500, 1000] },
};
const steps = [10, 100, 1000, 5000, 25000 / 3, 10000, 12500, 25000, 50000, 100000, 200000, 1000000];
const khz = v => `${+(v / 1000).toFixed(2)} kHz`;
// What is usual at a frequency.
const usual = hz => hz < 108e6 && hz > 87.5e6 ? { mode: 'wfm', step: 100000, squelch: 0 } : hz >= 108e6 && hz < 137e6 || hz >= 225e6 && hz < 400e6 || hz >= 960e6 && hz < 1215e6 ? { mode: 'am', step: 25000, squelch: 6 }
  : hz < 30e6 ? { mode: hz < 1.8e6 ? 'am' : 'usb', step: 1000, squelch: 0 } : { mode: 'nfm', step: 12500, squelch: 6 };

let selected = store('radio'), active = false, scope, channel, analyser = null, tapped = 0;
const sets = {}; // radio → its dial { freq, mode, width, squelch, step }
const own = {}; // radio → id of the receiver that plays it
const views = {}; // radio → visible part of its spectrum
const title = r => r.label || r.name;
const current = () => state.radios.find(r => r.id === selected);
const running = r => r?.health.state === 'running';
const saved = () => state.receivers.filter(r => !r.temp);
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
const covers = (r, hz, w = 0) => r.caps.usable && Math.abs(hz - r.freq) + w / 2 <= r.rate / 2 * r.caps.usable;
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
  drawRack(); drawDial();
}
function listen(id = selected, want = !playing(id)) {
  const r = state.radios.find(o => o.id === id);
  if (!want) { if (own[id]) audio.set(own[id], false); drawDial(); return; }
  audio.start();
  if (!running(r)) { toast(`${title(r)} is not running`); return; }
  if (own[id] && state.receivers.some(o => o.id === own[id])) audio.set(own[id], true);
  push(id);
}

function ask(heading, words, action) {
  return new Promise(done => {
    let yes = false;
    const d = el('dialog', {}, el('h2', {}, heading), el('p', {}, words), el('footer', {}, el('span', { class: 'gap' }), el('button', { type: 'button', onclick: () => d.close() }, 'Cancel'), el('button', { type: 'button', class: 'primary', onclick: () => { yes = true; d.close(); } }, action)));
    d.onclose = () => { d.remove(); done(yes); };
    document.body.append(d); d.showModal();
  });
}
// change alters the radio itself. If that takes something off the air, it asks.
async function change(r, c) {
  const next = { ...r, ...c }, off = c.enabled === false;
  const lost = saved().filter(x => x.source === r.id && (off || !covers(next, x.freq, 8000)));
  const adsb = running(r) && state.status?.adsb.radio === r.id && (off || !covers(next, 1090e6, 2e6));
  const what = [lost.length && (lost.length === 1 ? `the channel ${lost[0].name} ${mhz(lost[0].freq)}` : `${lost.length} saved channels`), adsb && 'aircraft reception'].filter(Boolean).join(' and ');
  if (what && !await ask(off ? `Turn off ${title(r)}?` : `Move ${title(r)}?`, `This takes ${what} off the air.`, off ? 'Turn off' : 'Move')) return false;
  try { Object.assign(r, await patch(r.id, c)); } catch { return false; }
  drawAll();
  return true;
}

// go tunes to a frequency and moves the radio there if its window does not
// reach. In another band the usual mode of that band is set.
async function go(hz, extra = {}) {
  const r = current(), d = dial();
  if (!r || !(hz > 0)) return;
  if (!reaches(r, hz)) { toast(`${title(r)} covers ${mhz(r.caps.min_freq, 0)} to ${mhz(r.caps.max_freq, 0)} MHz`); return; }
  const c = { freq: hz, ...(bandAt(hz) !== bandAt(d.freq) ? { width: 0, ...usual(hz) } : {}), ...extra }, w = c.width || modes[c.mode || d.mode].width;
  if (!covers(r, hz, w)) {
    // A little off centre, where the radio's own hum is not in the way.
    const at = Math.max(r.caps.min_freq, Math.round((hz - Math.min(r.rate / 8, 300e3)) / 1e5) * 1e5);
    if (!await change(r, { freq: at })) return;
  }
  set(c);
  scope.show(hz);
}
// tuneTo is for links elsewhere: it picks the radio that disturbs least.
export async function tuneTo(hz) {
  const free = r => state.status?.adsb.radio !== r.id && !saved().some(x => x.source === r.id);
  const able = state.radios.filter(r => running(r) && reaches(r, hz)), r = able.find(o => covers(o, hz, 8000) && free(o)) || able.find(o => covers(o, hz, 8000)) || able.find(free) || able[0];
  if (!r) { toast('No running radio reaches that frequency'); return; }
  audio.start();
  location.hash = 'radios';
  select(r.id);
  await go(hz, usual(hz));
  if (dial().freq === Math.round(hz)) listen(r.id, true);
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

/* ---- rack ---- */

const stateWord = r => ({ off: 'Off', missing: 'Not connected', starting: 'Starting', error: r.health.error, running: '' })[r.health.state];
function job(r) {
  if (!running(r)) return stateWord(r);
  if (state.status?.adsb.radio === r.id) return `ADS-B, ${state.status.adsb.rate} messages/s`;
  const n = saved().filter(x => x.source === r.id).length;
  return n ? `${n} channels` : 'Free';
}
function trouble(r) {
  const h = r.health, out = [];
  if (r.reservation) out.push(`Held by ${r.reservation.who}`);
  if (running(r)) {
    if (h.missing > .001) out.push(`USB is losing ${(h.missing * 100).toFixed(1)}% of samples`);
    if (h.clipping > .002) out.push('Overloaded: lower the gain');
  }
  return out.join('. ');
}
function drawRack() {
  sync($('rack'), state.radios, r => r.id, r => {
    const main = el('button', { type: 'button', class: 'set', onclick: () => select(r.id) }, el('span', { class: 'lamp' }), el('b'), el('span', { class: 'mode' }), el('span', { class: 'big' }), el('small'), el('em'));
    return el('li', {}, main, el('button', { type: 'button', class: 'tool', onclick: () => listen(r.id) }));
  }, (n, r) => {
    const [main, b] = n.children, d = dial(r.id), live = playing(r.id);
    n.className = `${r.health.state} ${live ? 'live' : ''}`;
    main.setAttribute('aria-pressed', r.id === selected);
    [title(r), `${modes[d.mode].name} ${khz(width(d))}`, mhz(d.freq), job(r), trouble(r)].forEach((s, i) => text(main.children[i + 1], s));
    if (b.on !== live) { b.on = live; b.replaceChildren(icon(live ? 'sound' : 'mute')); b.setAttribute('aria-pressed', live); b.setAttribute('aria-label', `${live ? 'Mute' : 'Listen to'} ${title(r)}`); }
    b.disabled = !running(r);
  });
}

function select(id) {
  if (!state.radios.some(r => r.id === id)) return;
  selected = id;
  store('radio', id);
  $('front').shape = '';
  if (active) { scope.setPalette(); scope.open(id, views[id]); }
  drawAll(); retune();
}

/* ---- the radio's own controls ---- */

const gainNames = { lna: ['LNA', 'First amplifier. Raise this first'], mixer: ['Mixer', 'Second stage'], vga: ['VGA', 'Last stage before the converter'], amp: ['RF amp', 'Extra 11 dB in front. Leave off with an external amplifier'], tuner: ['Tuner', 'Gain of the tuner chip'] };
function drawFront() {
  const r = current(), box = $('front');
  if (!r) return;
  const shape = `${r.id} ${r.caps.rates?.length || 0}`;
  if (box.shape !== shape) {
    box.shape = shape;
    const rows = [];
    for (const g of r.caps.gains || []) {
      const [name, tip] = gainNames[g.name] || [g.name.toUpperCase(), ''], out = el('output');
      const input = g.max - g.min === g.step ? el('input', { type: 'checkbox', class: 'switch', onchange: () => change(current(), { gains: { [g.name]: input.checked ? g.max : g.min } }) }) : el('input', { type: 'range', min: g.min, max: g.max, step: g.step });
      if (input.type === 'range') {
        let last = 0;
        input.oninput = () => { text(out, input.value + (g.unit ? ' ' + g.unit : '')); clearTimeout(last); last = setTimeout(() => patch(r.id, { gains: { [g.name]: +input.value } }).catch(() => {}), 60); };
      }
      input.dataset.gain = g.name;
      rows.push(el('label', { class: 'gain', title: tip }, el('span', {}, name), input, out));
    }
    box.replaceChildren(
      el('header', {}, el('h2', {}, 'Front end'), el('button', { type: 'button', id: 'fe-power', onclick: () => { const c = current(); change(c, { enabled: !c.enabled }); } }, icon('power'), el('span'))),
      ...(r.caps.rates ? [
        el('div', { class: 'kv' }, el('span', {}, 'Centre'), el('b', { id: 'fe-center' }), el('button', { type: 'button', class: 'link', title: 'Move the radio so that the dial is near the middle', onclick: () => { const c = current(); change(c, { freq: Math.round((dial().freq - Math.min(c.rate / 8, 300e3)) / 1e5) * 1e5 }); } }, 'to dial')),
        el('label', { class: 'kv' }, el('span', {}, 'Bandwidth'), el('select', { id: 'fe-rate', onchange: async e => { if (!await change(current(), { rate: +e.target.value })) drawFront(); } }, ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MHz`)))),
        el('h3', {}, 'Gain'), ...rows,
        el('div', { class: 'adc', title: 'How much of the converter is used. Aim for the green part' }, el('span', {}, 'Input level'), el('div', { class: 'adcbar' }, el('i')), el('output')), el('p', { class: 'note', id: 'fe-advice' }),
        el('h3', {}, 'Health'), el('dl', { id: 'fe-health' })] : []),
      el('p', { class: 'row' }, el('button', { type: 'button', onclick: () => setup(current()) }, 'Set up…'), el('button', { type: 'button', id: 'fe-release', onclick: () => api('DELETE', `/radios/${selected}/reservation?who=${encodeURIComponent(current().reservation?.who || '')}`).catch(() => {}) }, 'Release')));
  }
  const p = $('fe-power');
  p.classList.toggle('on', r.enabled); text(p.lastChild, r.enabled ? 'On' : 'Off'); p.setAttribute('aria-pressed', r.enabled);
  $('fe-release').hidden = !r.reservation;
  if (!r.caps.rates) return;
  text($('fe-center'), mhz(r.freq));
  if (document.activeElement !== $('fe-rate')) $('fe-rate').value = r.rate;
  for (const i of box.querySelectorAll('[data-gain]')) {
    if (document.activeElement === i && i.matches(':active')) continue;
    const g = r.caps.gains.find(o => o.name === i.dataset.gain), v = r.gains[g.name];
    if (i.type === 'checkbox') { i.checked = v > g.min; text(i.nextSibling, v > g.min ? 'on' : 'off'); } else { i.value = v; text(i.nextSibling, v + (g.unit ? ' ' + g.unit : '')); }
  }
  const h = r.health, lvl = running(r) ? h.level : -80, bar = box.querySelector('.adcbar');
  bar.firstChild.style.width = `${Math.max(0, Math.min(100, (lvl + 60) / 60 * 100))}%`;
  bar.className = `adcbar ${h.clipping > .002 ? 'hot' : lvl < -42 ? 'low' : ''}`;
  text(bar.nextSibling, running(r) ? `${lvl.toFixed(0)} dBFS` : '–');
  text($('fe-advice'), !running(r) ? stateWord(r) : h.clipping > .002 ? 'Overloaded. Lower the gain.' : lvl < -42 ? 'Weak. There is room for more gain.' : 'Good level.');
  sync($('fe-health'), !running(r) ? [] : [['Delivered', `${(h.actual_rate / 1e6).toFixed(2)} MS/s`], ['Missing', `${(h.missing * 100).toFixed(2)}%`], ['Processor', `${(h.load * 100).toFixed(0)}% of a core`], ['Restarts', String(h.restarts)], ...(state.status?.adsb.radio === r.id ? [['Messages', `${state.status.adsb.rate} /s`], ['Repaired', `${(state.status.adsb.repaired * 100).toFixed(0)}%`], ['Farthest', `${state.status.range_nm} nm`]] : []), ...(r.antenna ? [['Antenna', r.antenna]] : [])], v => v[0], v => el('div', {}, el('dt', {}, v[0]), el('dd')), (n, v) => text(n.lastChild, v[1]));
}

const field = (label, props, hint) => el('label', { class: 'field' }, el('span', {}, label), el(props.tag || 'input', props), hint ? el('small', {}, hint) : null);
function dialog(heading, fields, save, extra) {
  const form = el('form', { method: 'dialog' }, el('h2', {}, heading), ...fields,
    el('footer', {}, extra, el('span', { class: 'gap' }), el('button', { value: 'cancel', formNoValidate: true }, 'Cancel'), el('button', { class: 'primary', value: 'save' }, 'Save')));
  const d = el('dialog', {}, form);
  form.onsubmit = async e => {
    if (e.submitter?.value === 'cancel') return;
    e.preventDefault();
    try { await save(Object.fromEntries(new FormData(form))); d.close(); } catch { /* the message is already shown */ }
  };
  d.onclose = () => d.remove();
  document.body.append(d);
  d.showModal();
  return d;
}
function setup(r) {
  dialog(title(r), [
    field('Name', { name: 'label', value: r.label }),
    field('Antenna', { name: 'antenna', value: r.antenna }, 'What it is connected to. For your information only.'),
    field('Clock error (ppm)', { name: 'ppm', value: r.ppm, type: 'number', step: '0.1' }, 'Positive if signals appear above their true frequency.'),
    field('rtl_tcp port', { name: 'tcp_port', value: r.tcp_port, type: 'number', min: 0, max: 65535 }, 'For GQRX, SDR++ and similar programs. 0 turns it off.'),
    el('div', { class: 'field' }, el('span', {}, 'Raw samples for other programs'), el('code', {}, `curl -sN '${location.origin}/api/iq?radio=${r.driver}&format=cs16'`)),
  ], f => patch(r.id, { label: f.label, antenna: f.antenna, ppm: +f.ppm, tcp_port: +f.tcp_port }));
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
  for (const [k, m] of Object.entries(modes)) $('modes').append(el('button', { type: 'button', 'data-k': k, title: m.title, onclick: () => set({ mode: k, squelch: k === 'wfm' || k === 'cw' ? 0 : dial().squelch }) }, m.name));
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
  $('digits').querySelectorAll('.digit').forEach((n, i) => { if (s[i] !== '0' || i > 2) lead = false; text(n, s[i]); n.classList.toggle('lead', lead); });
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
  text($('squelch-text'), d.mode === 'wfm' ? 'not used' : d.squelch ? `+${d.squelch} dB` : 'open');
  const live = playing(selected), l = $('listen');
  if (l.on !== live) { l.on = live; l.firstChild.replaceWith(icon(live ? 'sound' : 'mute')); }
  l.classList.toggle('on', live); l.setAttribute('aria-pressed', live); text(l.lastChild, live ? 'Listening' : 'Listen'); l.disabled = !running(r);
  $('tape').disabled = !live && !audio.taping;
  $('tape').classList.toggle('taping', !!audio.taping); text($('tape').lastChild, audio.taping ? `Stop ${Math.floor((Date.now() - audio.taping.since) / 1000)} s` : 'Record');
  text($('scope-notice'), running(r) ? '' : { off: 'This radio is off.', missing: 'This radio is not connected.', starting: 'Starting…', error: r.health.error }[r.health.state] || '');
  $('set-title').firstChild.textContent = title(r); text($('set-title').lastChild, r.antenna || '');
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
    else if (a.moved && Math.abs(a.over || 0) > scope.frame.rate * .02) change(current(), { freq: moveTo(a.over) });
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
  $('s-bar').style.width = c(snr); $('s-peak').style.left = c(held); $('s-squelch').style.left = c(d.squelch); $('s-squelch').hidden = !d.squelch || d.mode === 'wfm';
  text($('s-text'), l ? `${snr.toFixed(0)} dB` : '–'); text($('s-level'), l ? `${l.signal.toFixed(0)} dBFS` : '');
  const rx = state.receivers.find(r => r.id === own[selected]);
  $('smeter').classList.toggle('open', !!rx?.open && playing(selected)); text($('s-lamp'), playing(selected) ? rx?.open ? 'RX' : 'SQL' : 'OFF');
  text($('s-offset'), rx?.open && d.mode === 'am' && Math.abs(rx.offset) > 20 ? `carrier ${rx.offset > 0 ? '+' : '−'}${num(Math.abs(rx.offset))} Hz` : '');
  const id = playing(selected) ? own[selected] : 0;
  if (audio.ctx && id !== tapped) {
    if (!analyser) { analyser = audio.ctx.createAnalyser(); analyser.fftSize = 4096; analyser.smoothingTimeConstant = .7; }
    if (tapped) try { audio.strip(tapped).disconnect(analyser); } catch { /* was not connected */ }
    if (id) audio.strip(id).connect(analyser);
    tapped = id;
  }
  sound($('sound'), id ? analyser : null);
  for (const n of $('mixer').querySelectorAll('li')) { const v = audio.loudness(+n.dataset.key), i = n.querySelector('.vu i'); i.style.width = `${v ? Math.max(0, Math.min(100, (20 * Math.log10(v) + 50) * 2)) : 0}%`; }
}

/* ---- channels ---- */

let find = '';
function drawMixer() {
  const list = [...saved()].sort((a, b) => a.freq - b.freq).filter(r => !find || `${r.name} ${r.group} ${mhz(r.freq)}`.toLowerCase().includes(find));
  text($('mixer-count'), String(saved().length));
  sync($('mixer'), list, r => r.id, strip, (n, r) => {
    n.rx = r;
    const live = audio.listening.has(r.id), [b, main, vol, solo] = n.children, snr = Math.max(0, r.signal - r.noise);
    n.className = `${r.open ? 'open' : ''} ${r.source ? '' : 'off'} ${live ? 'live' : ''}`;
    if (b.on !== live) { b.on = live; b.replaceChildren(icon(live ? 'sound' : 'mute')); b.setAttribute('aria-pressed', live); b.setAttribute('aria-label', live ? `Mute ${r.name}` : `Listen to ${r.name}`); }
    text(main.children[0], mhz(r.freq)); text(main.children[1], r.name);
    text(main.children[2], !r.source ? 'no radio covers it' : r.open ? `${snr.toFixed(0)} dB` : r.last_heard ? `${ago(realNow() - seconds(r.last_heard))} ago` : 'not heard yet');
    main.title = `Tune the dial here. Group: ${r.group || 'none'}`;
    vol.disabled = !live;
    solo.setAttribute('aria-pressed', audio.solo === r.id); solo.disabled = !live;
  });
}
function strip() {
  const n = el('li', {},
    el('button', { type: 'button', class: 'tool' }), el('button', { type: 'button', class: 'chan', title: 'Tune the dial here' }, el('b'), el('span'), el('small'), el('span', { class: 'vu' }, el('i'))),
    el('input', { type: 'range', min: 0, max: 2, step: .05, ariaLabel: 'Volume', title: 'Volume. Double-click for normal' }), el('button', { type: 'button', class: 'solo', title: 'Hear only this one' }, 'S'), el('button', { type: 'button', class: 'tool', title: 'Edit', 'aria-label': 'Edit' }, icon('edit')));
  const [b, main, vol, solo, ed] = n.children;
  setTimeout(() => { vol.value = audio.levels[n.dataset.key] ?? 1; });
  b.onclick = () => audio.set(n.rx.id, !audio.listening.has(n.rx.id));
  main.onclick = () => { const r = n.rx; if (r.source && r.source !== selected) select(r.source); go(r.freq, { mode: r.mode, width: r.width || 0, squelch: r.squelch }); };
  vol.oninput = () => audio.setLevel(n.rx.id, +vol.value);
  vol.ondblclick = () => { vol.value = 1; audio.setLevel(n.rx.id, 1); };
  solo.onclick = () => audio.setSolo(n.rx.id);
  ed.onclick = () => edit(n.rx);
  return n;
}
function edit(r) {
  const fresh = !r.id || r.temp, groups = [...new Set(saved().map(x => x.group).filter(Boolean))], hint = fresh && places().find(p => Math.abs(p[0] - r.freq) < 1000)?.[1];
  const d = dialog(fresh ? 'Save as a channel' : 'Edit channel', [
    el('div', { class: 'two' }, field('Frequency (MHz)', { name: 'freq', value: r.freq ? mhz(r.freq, r.freq % 1000 ? 6 : 3) : '', required: true, inputMode: 'decimal' }), field('Mode', { tag: 'select', name: 'mode' })),
    el('div', { class: 'two' }, field('Name', { name: 'name', value: hint || r.name || '', placeholder: 'Tower' }), field('Group', { name: 'group', value: r.group || '', list: 'groups' })), el('datalist', { id: 'groups' }, ...groups.map(g => el('option', { value: g }))),
    el('div', { class: 'two' }, field('Filter (Hz)', { name: 'width', type: 'number', min: 0, max: 220000, value: r.width || 0 }, '0 is usual for the mode.'), field('Squelch (dB)', { name: 'squelch', type: 'number', min: 0, max: 40, value: r.squelch ?? 6 }, 'Above noise. 0 is always open.')),
    el('label', { class: 'check' }, el('input', { type: 'checkbox', name: 'text', checked: fresh ? r.mode === 'am' : r.text }), 'Transcribe, when transcription is on'),
  ], f => api(fresh ? 'POST' : 'PUT', fresh ? '/receivers' : `/receivers/${r.id}`,
    { name: f.name, group: f.group, freq: Math.round(parseFloat(f.freq.replace(',', '.')) * 1e6), mode: f.mode, width: +f.width, squelch: +f.squelch, text: f.text === 'on', radio: fresh ? '' : r.radio }),
  fresh ? null : el('button', { type: 'button', class: 'danger', onclick: async () => { audio.set(r.id, false); await api('DELETE', `/receivers/${r.id}`); d.close(); } }, 'Remove'));
  const sel = d.querySelector('[name=mode]');
  sel.append(...Object.entries(modes).map(([v, m]) => el('option', { value: v }, m.name)));
  sel.value = r.mode || 'am';
}

/* ---- start ---- */

function drawAll() { if (!active) return; drawRack(); drawFront(); drawDial(); drawDisplay(); drawMixer(); }

export function show(on) {
  active = on;
  if (!scope) return;
  if (!on) { scope.close(); channel.stop(); return; }
  if (!current() && state.radios.length) selected = (state.radios.find(r => running(r) && state.status?.adsb.radio !== r.id) || state.radios[0]).id;
  if (current()) select(selected);
}

// Keys while the console is open. Returns true if the key was used.
export function key(e) {
  if (/^[0-9.]$/.test(e.key)) { e.preventDefault(); entry(e.key); return true; }
  const act = { ArrowRight: () => stepBy(1), ArrowLeft: () => stepBy(-1), ArrowUp: () => stepBy(10), ArrowDown: () => stepBy(-10), '+': () => scope.zoom(.5), '=': () => scope.zoom(.5), '-': () => scope.zoom(2), ' ': () => listen(), n: () => seek(1), p: () => seek(-1), g: () => toggleGoto(true), m: () => { const k = Object.keys(modes); set({ mode: k[(k.indexOf(dial().mode) + 1) % k.length] }); }, Escape: () => toggleGoto(false) }[e.key];
  if (!act || !dial()) return false;
  e.preventDefault(); act();
  return true;
}

export function start() {
  scope = new Scope($('scope'), $('overview'), {
    opts: look, vfo: () => { const d = dial(); return d && edges(d); }, usable: () => current()?.caps.usable || 1, snap,
    marks: () => saved().map(r => ({ freq: r.freq, name: scope.range[1] - scope.range[0] < 6e6 ? `${r.name} ${mhz(r.freq)}` : r.name, open: r.open && r.source === selected })).sort((a, b) => a.freq - b.freq),
    viewed: v => { views[selected] = v; },
  });
  scope.split = store('split') ?? .4;
  channel = new Channel($('channel'), () => { const d = dial(); return d && edges(d); });
  buildDial(); buildDisplay(); pointing();
  $('mixer-find').oninput = e => { find = e.target.value.trim().toLowerCase(); drawMixer(); };
  $('mixer-add').prepend(icon('plus'));
  $('mixer-add').onclick = () => edit({ freq: 0, mode: 'am', squelch: 6 });
  $('mute-all').onclick = () => audio.set([...audio.listening], false);
  document.addEventListener('pointerdown', e => { if (!$('goto-pop').hidden && !e.target.closest('#goto-pop, #goto')) toggleGoto(false); });
  on('receivers', () => {
    // After a reload, take back the receivers this browser was hearing.
    for (const r of state.receivers) if (r.temp && r.radio && !own[r.radio] && audio.listening.has(r.id)) { own[r.radio] = r.id; sets[r.radio] = { ...dial(r.radio), freq: r.freq, mode: r.mode, width: r.width || 0, squelch: r.squelch }; }
    for (const id of audio.listening) if (!state.receivers.some(r => r.id === id) && !Object.values(own).includes(id)) audio.listening.delete(id);
  });
  on('radios status', () => { if (active) { if (!current()) show(true); drawRack(); drawFront(); drawDial(); retune(); } });
  on('receivers receiver listening taping', () => { if (active) { drawRack(); drawDial(); drawMixer(); } });
  setInterval(() => active && audio.taping && drawDial(), 500);
  requestAnimationFrame(meters);
}
