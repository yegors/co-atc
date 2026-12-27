// The Radios page: spectrum strip on top, one view for each kind of signal,
// what is audible, and on the right the radios and the selected item.
import { $, el, icon, sync, text, api, mhz, store } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import * as band from './band.js';
import * as speakers from './speakers.js';
import * as airband from './airband.js';
import * as datalink from './datalink.js';
import * as adsb from './adsb.js';
import * as receiver from './receiver.js';

export const modes = {
  am: { name: 'AM', title: 'AM: aircraft voice, ATIS, broadcast', width: 8000, widths: [3000, 5000, 6000, 8000, 10000, 15000] },
  nfm: { name: 'NFM', title: 'Narrow FM: marine, amateur, weather radio', width: 12000, widths: [5000, 8000, 12000, 15000] },
  wfm: { name: 'WFM', title: 'Wide FM: broadcast stations', width: 180000, widths: [80000, 120000, 180000, 220000] },
  usb: { name: 'USB', title: 'Upper sideband: aeronautical HF, amateur', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  lsb: { name: 'LSB', title: 'Lower sideband: amateur below 10 MHz', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  cw: { name: 'CW', title: 'Morse', width: 500, widths: [100, 250, 500, 1000] },
};
export const khz = v => `${+(v / 1000).toFixed(2)} kHz`;
export const title = r => r.label || r.name;
export const running = r => r?.health.state === 'running';
export const saved = () => state.receivers.filter(r => !r.temp);
export const covers = (r, hz, w = 0) => r.caps.usable && Math.abs(hz - r.freq) + w / 2 <= r.rate / 2 * r.caps.usable;

let active = false, stage = store('view') || 'airband', opened = null;
const views = { airband: ['Airband', airband], datalink: ['Datalink', datalink], adsb: ['ADS-B', adsb], receiver: ['Receiver', receiver] };
const now = () => state.radios.find(r => r.id === opened);
const patch = (r, c) => api('PATCH', `/radios/${r.id}`, c);

// go opens one of the views.
export function go(k) {
  stage = views[k] ? k : 'airband'; store('view', stage);
  $('radios').dataset.stage = stage;
  for (const b of $('rd-tabs').children) b.setAttribute('aria-selected', b.dataset.k === stage);
  if (opened) open(null);
  for (const [v, [, m]] of Object.entries(views)) m.show(active && v === stage);
}
// tuneTo opens the receiver on a frequency, unless no radio may go there.
export async function tuneTo(hz) {
  if (!await receiver.tuneTo(hz)) return;
  if (!active) location.hash = 'radios';
  go('receiver');
}
export function lookAt(hex) { adsb.look(hex); if (active) go('adsb'); else { stage = 'adsb'; location.hash = 'radios'; } }

/* ---- changing a radio ---- */

export function ask(heading, words, action) {
  return new Promise(done => {
    let yes = false;
    const d = el('dialog', {}, el('h2', {}, heading), el('p', {}, words), el('footer', {}, el('span', { class: 'gap' }), el('button', { type: 'button', onclick: () => d.close() }, 'Cancel'), el('button', { type: 'button', class: 'primary', onclick: () => { yes = true; d.close(); } }, action)));
    d.onclose = () => { d.remove(); done(yes); };
    document.body.append(d); d.showModal();
  });
}
// change alters the radio itself. If that takes something off the air, it asks.
export async function change(r, c, asked) {
  const next = { ...r, ...c }, off = c.enabled === false;
  const lost = saved().filter(x => x.source === r.id && (off || !covers(next, x.freq, 8000)) && !state.radios.some(o => o !== r && running(o) && covers(o, x.freq, 8000)));
  const adsb = running(r) && state.status?.adsb.radio === r.id && (off || !covers(next, 1090e6, 2e6));
  const what = !asked && [lost.length && (lost.length === 1 ? `the channel ${lost[0].name} ${mhz(lost[0].freq)}` : `${lost.length} saved channels`), adsb && 'aircraft reception'].filter(Boolean).join(' and ');
  if (what && !await ask(off ? `Turn off ${title(r)}?` : `Move ${title(r)}?`, `This takes ${what} off the air.`, off ? 'Turn off' : 'Move')) return false;
  try { Object.assign(r, await patch(r, c)); } catch { return false; }
  drawCards(); drawFront();
  return true;
}


/* ---- the radios ---- */

export const stateWord = r => ({ off: 'Off', missing: 'Not connected', starting: 'Starting', error: r.health.error, running: '' })[r.health.state];
const isAdsb = r => state.status?.adsb.radio === r.id;
const until = h => new Date(h.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
const mode = r => !running(r) ? '' : r.reservation ? 'RESERVED' : isAdsb(r) ? '1090ES' : r.auto ? 'LOCKED' : 'UNLOCKED';
function job(r) {
  if (!running(r)) return stateWord(r);
  if (r.reservation) return `Reserved by ${r.reservation.who} until ${until(r.reservation)}`;
  if (isAdsb(r)) return `${state.status.adsb.rate} msg/s`;
  const n = saved().filter(x => x.source === r.id || x.antennas?.some(a => a.radio === r.id)).length;
  return [`${n} channel${n === 1 ? '' : 's'}`, state.settings?.datalink?.enabled && covers(r, 136.8e6, 3e5) && 'VDL2'].filter(Boolean).join(' + ');
}
function trouble(r) {
  const h = r.health;
  if (!running(r)) return '';
  if (h.missing > .001) return `USB loses ${(h.missing * 100).toFixed(1)}% of samples`;
  if (h.gain_cut) return `Overload, gain −${h.gain_cut}%`;
  if (h.clipping > .002) return `Clipping ${(h.clipping * 100).toFixed(1)}%`;
  return '';
}
const lock = r => change(r, { auto: !r.auto }, true);
function drawCards() {
  sync($('radio-cards'), state.radios, r => r.id, r => {
    const b = el('button', { type: 'button', class: 'lock', 'data-term': 'lock', onclick: () => lock(state.radios.find(o => o.id === r.id)) }, icon('lock'));
    return el('li', {}, el('button', { type: 'button', class: 'face', onclick: () => open(opened === r.id ? null : r.id) }, el('i', { class: 'lamp' }), el('b'), el('span', { class: 'mode' }), el('span', { class: 'span' }), el('span', { class: 'job' })), b);
  }, (n, r) => {
    const [face, b] = n.children, half = r.rate / 2 * (r.caps.usable || 1), m = mode(r), bad = trouble(r);
    n.className = `${r.health.state} ${m.toLowerCase()} ${opened === r.id ? 'on' : ''}`; face.setAttribute('aria-expanded', opened === r.id);
    text(face.children[1], title(r)); text(face.children[2], m);
    text(face.children[3], running(r) ? `${mhz(r.freq - half, 1)}–${mhz(r.freq + half, 1)} MHz` : '');
    text(face.children[4], bad || job(r)); face.children[4].classList.toggle('bad', !!bad || r.health.state === 'error' || r.health.state === 'missing');
    b.style.visibility = m === 'LOCKED' || m === 'UNLOCKED' ? '' : 'hidden'; b.disabled = b.style.visibility === 'hidden';
    if (b.on !== r.auto) { b.on = r.auto; b.replaceChildren(icon(r.auto ? 'lock' : 'unlock')); b.setAttribute('aria-label', r.auto ? 'Unlock from the airband' : 'Lock to the airband'); }
  });
}
function open(id) {
  opened = id; $('front').shape = '';
  $('front').hidden = !id; $('insp').classList.toggle('deep', !!id);
  drawFront(); drawCards();
}

/* ---- the radio's own controls ---- */

const gainNames = { lna: ['LNA', 'First amplifier. It sets the noise figure'], mixer: ['Mixer', 'Mixer gain'], vga: ['VGA', 'Baseband gain ahead of the converter'], amp: ['RF amp', '+11 dB in front of everything. Leave it off with an external LNA'], tuner: ['Tuner', 'Gain of the tuner chip'] };
function drawFront() {
  const r = state.radios.find(x => x.id === opened), box = $('front');
  if (!r) return;
  const shape = `${r.id} ${r.caps.rates?.length || 0}`;
  if (box.shape !== shape) {
    box.shape = shape;
    const rows = [];
    for (const g of r.caps.gains || []) {
      const [name, tip] = gainNames[g.name] || [g.name.toUpperCase(), ''], out = el('output');
      const input = g.max - g.min === g.step ? el('input', { type: 'checkbox', class: 'switch', onchange: () => change(now(), { gains: { [g.name]: input.checked ? g.max : g.min } }) }) : el('input', { type: 'range', min: g.min, max: g.max, step: g.step });
      if (input.type === 'range') {
        let last = 0;
        input.oninput = () => { text(out, input.value + (g.unit ? ' ' + g.unit : '')); clearTimeout(last); last = setTimeout(() => patch(now(), { gains: { [g.name]: +input.value } }).catch(() => {}), 60); };
      }
      input.dataset.gain = g.name;
      rows.push(el('label', { class: 'gain', title: tip }, el('span', {}, name), input, out));
    }
    box.replaceChildren(
      el('header', {}, el('button', { type: 'button', class: 'tool', ariaLabel: 'Close', onclick: () => open(null) }, icon('close')), el('h2', {}, title(r)), el('span', { class: 'gap' }), el('button', { type: 'button', id: 'fe-power', onclick: () => { const c = now(); change(c, { enabled: !c.enabled }); } }, icon('power'), el('span'))),
      ...(r.caps.rates ? [
        el('div', { class: 'lockline', id: 'fe-lock' }, el('div', { class: 'seg', role: 'group', ariaLabel: 'Tuning' }, el('button', { type: 'button', onclick: () => change(now(), { auto: true }, true) }, icon('lock'), 'Airband lock'), el('button', { type: 'button', onclick: () => change(now(), { auto: false }, true) }, icon('unlock'), 'Unlocked')), el('p', { class: 'note' })),
        el('p', { class: 'note', id: 'fe-job' }),
        el('form', { class: 'kv', onsubmit: e => { e.preventDefault(); const v = parseFloat($('fe-center').value.replace(',', '.')); $('fe-center').blur(); if (v > 0) change(now(), { freq: Math.round(v * 1e6) }).then(drawFront); } }, el('span', {}, 'Centre'), el('input', { id: 'fe-center', inputMode: 'decimal', ariaLabel: 'Centre frequency in MHz', onblur: () => setTimeout(drawFront) }), el('small', {}, 'MHz')),
        el('label', { class: 'kv' }, el('span', { 'data-term': 'bandwidth' }, 'Sample rate'), el('select', { id: 'fe-rate', onchange: async e => { if (!await change(now(), { rate: +e.target.value })) drawFront(); } }, ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MS/s`)))),
        el('h3', { 'data-term': 'gain' }, 'Gain'), ...rows,
        el('div', { class: 'adc', title: 'RMS level at the converter' }, el('span', {}, 'ADC level'), el('div', { class: 'adcbar' }, el('i')), el('output')), el('p', { class: 'note', id: 'fe-advice' }),
        el('h3', {}, 'Health'), el('dl', { id: 'fe-health' })] : []),
      el('p', { class: 'row' }, el('button', { type: 'button', onclick: () => setup(now()) }, 'Settings…'), el('button', { type: 'button', id: 'fe-release', onclick: () => api('DELETE', `/radios/${opened}/reservation?who=${encodeURIComponent(now().reservation?.who || '')}`).catch(() => {}) }, 'Release')));
  }
  const p = $('fe-power');
  p.classList.toggle('on', r.enabled); text(p.lastChild, r.enabled ? 'On' : 'Off'); p.setAttribute('aria-pressed', r.enabled);
  $('fe-release').hidden = !r.reservation;
  if (!r.caps.rates) return;
  if (document.activeElement !== $('fe-center')) $('fe-center').value = mhz(r.freq);
  const [seg, says] = $('fe-lock').children, can = running(r) && !r.reservation && !isAdsb(r);
  $('fe-center').disabled = !running(r) || r.auto || !!r.reservation; $('fe-lock').hidden = !can;
  seg.children[0].setAttribute('aria-pressed', !!r.auto); seg.children[1].setAttribute('aria-pressed', !r.auto);
  text(says, r.auto ? 'co-atc sets the centre so that the locked radios together cover the most channels.' : `Stays where you tune it, ${mhz(r.caps.min_freq, 0)} to ${mhz(r.caps.max_freq, 0)} MHz.`); text($('fe-job'), job(r));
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
  text($('fe-advice'), !running(r) ? stateWord(r) : h.clipping > .002 ? 'Clipping. Lower the gain.' : lvl < -42 ? 'Low. There is room for more gain.' : h.gain_cut ? `Overload protection has cut the gain by ${h.gain_cut}%.` : '');
  sync($('fe-health'), !running(r) ? [] : [['Measured rate', `${(h.actual_rate / 1e6).toFixed(3)} MS/s`], ['Missing samples', `${(h.missing * 100).toFixed(2)}%`], ['Clipping', `${(h.clipping * 100).toFixed(2)}%`], ['CPU', `${(h.load * 100).toFixed(0)}% of a core`], ['Clock error', `${r.ppm} ppm`], ['Restarts', String(h.restarts)], ...(state.status?.adsb.radio === r.id ? [['Messages', `${state.status.adsb.rate} /s`], ['Repaired', `${(state.status.adsb.repaired * 100).toFixed(0)}%`], ['Max range', `${state.status.range_nm} nm`]] : []), ...(r.antenna ? [['Antenna', r.antenna]] : [])], v => v[0], v => el('div', {}, el('dt', {}, v[0]), el('dd')), (n, v) => text(n.lastChild, v[1]));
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
  ], f => patch(r, { label: f.label, antenna: f.antenna, ppm: +f.ppm, tcp_port: +f.tcp_port }));
}


/* ---- channels ---- */

export function edit(r) {
  const fresh = !r.id || r.temp, groups = [...new Set(saved().map(x => x.group).filter(Boolean))], hint = fresh && receiver.places().find(p => Math.abs(p[0] - r.freq) < 1000)?.[1];
  const d = dialog(fresh ? 'Save as a channel' : 'Edit channel', [
    el('div', { class: 'two' }, field('Frequency (MHz)', { name: 'freq', value: r.freq ? mhz(r.freq, r.freq % 1000 ? 6 : 3) : '', required: true, inputMode: 'decimal' }), field('Mode', { tag: 'select', name: 'mode' })),
    el('div', { class: 'two' }, field('Name', { name: 'name', value: hint || r.name || '', placeholder: 'Tower' }), field('Group', { name: 'group', value: r.group || '', list: 'groups' })), el('datalist', { id: 'groups' }, ...groups.map(g => el('option', { value: g }))),
    el('div', { class: 'two' }, field('Filter (Hz)', { name: 'width', type: 'number', min: 0, max: 220000, value: r.width || 0 }, '0 for the default of the mode.'), field('Squelch (dB)', { name: 'squelch', type: 'number', min: -1, max: 40, value: r.squelch ?? -1 }, '−1 automatic, 0 open.')),
    field('Noise reduction', { tag: 'select', name: 'clean' }),
    el('label', { class: 'check' }, el('input', { type: 'checkbox', name: 'text', checked: fresh ? r.mode === 'am' : r.text }), 'Transcribe, when transcription is on'),
  ], f => api(fresh ? 'POST' : 'PUT', fresh ? '/receivers' : `/receivers/${r.id}`,
    { name: f.name, group: f.group, freq: Math.round(parseFloat(f.freq.replace(',', '.')) * 1e6), mode: f.mode, width: +f.width, squelch: +f.squelch, text: f.text === 'on', clean: f.clean, radio: fresh ? '' : r.radio }),
  fresh ? null : el('button', { type: 'button', class: 'danger', onclick: async () => { audio.set(r.id, false); await api('DELETE', `/receivers/${r.id}`); d.close(); } }, 'Remove'));
  const sel = d.querySelector('[name=mode]');
  sel.append(...Object.entries(modes).map(([v, m]) => el('option', { value: v }, m.name)));
  sel.value = r.mode || 'am';
  const cl = d.querySelector('[name=clean]');
  cl.append(...[['off', 'Off'], ['light', 'Light'], ['normal', 'Normal'], ['strong', 'Strong']].map(([v, t]) => el('option', { value: v }, t)));
  cl.value = r.clean || 'normal';
}


/* ---- what is audible ---- */

function drawAudio() {
  const list = [...saved()].sort((a, b) => a.freq - b.freq), on_ = list.filter(r => audio.listening.has(r.id)), v = receiver.sounding(), open = on_.filter(r => airband.onAir(r.id)), solo = audio.solo && list.find(r => r.id === audio.solo);
  const clip = audio.clip && said.get(audio.clip);
  text($('au-what'), [clip ? `Replay ${mhz(clip.freq)} ${clip.name}` : '', v ? `VFO ${mhz(v.freq)} ${v.mode}` : '', solo ? `Solo ${solo.name} ${mhz(solo.freq)}` : on_.length ? `${on_.length} channel${on_.length > 1 ? 's' : ''} monitored` : v || clip ? '' : 'Muted'].filter(Boolean).join(', '));
  text($('au-now'), open.map(r => `${mhz(r.freq)} ${r.name}`).join('   '));
  $('au').classList.toggle('live', open.length > 0);
  $('mute-all').disabled = !audio.listening.size && !audio.clip;
}

/* ---- start ---- */

export function show(v) {
  if (v === active) return;
  active = v;
  receiver.room(v); band.show(v);
  if (v) { drawCards(); drawFront(); drawAudio(); }
  go(stage);
}
export function key(e) {
  if (e.key === 'Escape' && opened) { open(null); return true; }
  return views[stage][1].key(e);
}
export function start() {
  speakers.start();
  $('rd-tabs').append(...Object.entries(views).map(([k, [t]]) => el('button', { type: 'button', role: 'tab', 'data-k': k, onclick: () => go(k) }, t)));
  for (const [, m] of Object.values(views)) m.start();
  band.start({
    tune: (hz, known) => { if (known && stage === 'airband') airband.choose(known.id); else tuneTo(hz); },
    move: async (id, hz) => { await change(state.radios.find(r => r.id === id), { freq: hz }); },
    vfo: receiver.vfo, selected: receiver.radio, live: airband.onAir,
  });
  $('mute-all').prepend(icon('mute')); $('mute-all').onclick = () => audio.muteAll();
  on('radios status settings', () => { if (active) { drawCards(); drawFront(); } });
  on('receivers', () => audio.known(new Set(state.receivers.map(r => r.id))));
  on('receivers receiver listening clip', () => active && drawAudio());
  setInterval(() => active && drawAudio(), 250);
}
