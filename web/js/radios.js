// The radio room: the ribbon of the spectrum on top, one stage below it for
// each kind of signal, and on the right the radios and the channels.
import { $, el, icon, sync, text, api, mhz, ago, toast, store } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { clarity } from './tip.js';
import { said } from './deck.js';
import * as ribbon from './ribbon.js';
import * as speakers from './speakers.js';
import * as voices from './voices.js';
import * as texts from './texts.js';
import * as positions from './positions.js';
import * as explore from './explore.js';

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
// me is the name under which this browser borrows radios.
export const me = store('me') || (n => (store('me', n), n))(`Explorer ${Math.random().toString(36).slice(2, 6)}`);

let active = false, stage = store('stage') || 'voice', opened = null, find = '';
const stages = { voices, texts, positions, explore };
const now = () => state.radios.find(r => r.id === opened);
const patch = (r, c) => api('PATCH', `/radios/${r.id}`, r.reservation?.who === me ? { ...c, who: me } : c);

/* ---- stages ---- */

function go(p) {
  stage = p.key; store('stage', stage);
  ribbon.select(p.key);
  $('radios').dataset.stage = p.stage;
  for (const [k, s] of Object.entries(stages)) s.show(active && k === p.stage);
  if (active && p.stage === 'explore') explore.visit(p);
}
const place = () => ribbon.places.find(p => p.key === stage) || ribbon.places[2];
export async function tuneTo(hz) {
  const p = ribbon.placeAt(hz) || ribbon.places[0];
  stage = p.key; location.hash = 'radios';
  ribbon.select(p.key); $('radios').dataset.stage = 'explore';
  for (const [k, s] of Object.entries(stages)) s.show(k === 'explore');
  active = true;
  await explore.tuneTo(hz);
}
export function lookAt(hex) { positions.look(hex); location.hash = 'radios'; setTimeout(() => go(ribbon.places.find(p => p.key === 'adsb'))); }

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
export async function change(r, c) {
  const next = { ...r, ...c }, off = c.enabled === false;
  const lost = saved().filter(x => x.source === r.id && (off || !covers(next, x.freq, 8000)) && !state.radios.some(o => o !== r && running(o) && covers(o, x.freq, 8000)));
  const adsb = running(r) && state.status?.adsb.radio === r.id && (off || !covers(next, 1090e6, 2e6));
  const what = [lost.length && (lost.length === 1 ? `the channel ${lost[0].name} ${mhz(lost[0].freq)}` : `${lost.length} saved channels`), adsb && 'aircraft reception'].filter(Boolean).join(' and ');
  if (what && !await ask(off ? `Turn off ${title(r)}?` : `Move ${title(r)}?`, `This takes ${what} off the air.`, off ? 'Turn off' : 'Move')) return false;
  try { Object.assign(r, await patch(r, c)); } catch { return false; }
  draw();
  return true;
}


/* ---- the radios ---- */

export const stateWord = r => ({ off: 'Switched off', missing: 'Not connected. Check its USB plug.', starting: 'Starting…', error: r.health.error, running: '' })[r.health.state];
const until = h => new Date(h.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
function job(r) {
  if (!running(r)) return stateWord(r);
  if (r.reservation) return r.reservation.who === me ? 'Yours while you explore' : `Lent to ${r.reservation.who} until ${until(r.reservation)}`;
  if (state.status?.adsb.radio === r.id) return `Receives aircraft positions, ${state.status.adsb.rate} messages a second`;
  const n = saved().filter(x => x.source === r.id || x.antennas?.some(a => a.radio === r.id)).length, shared = saved().filter(x => x.antennas?.length > 1 && x.antennas.some(a => a.radio === r.id)).length, data = state.settings?.datalink?.enabled && covers(r, 136.8e6, 3e5);
  if (!n) return data ? 'Reads aircraft texts' : 'Free for exploring';
  return `Hears ${n} channel${n > 1 ? 's' : ''}${shared ? `, ${shared === n ? 'all' : shared} of them together with another radio` : ''}${data ? ', and reads aircraft texts' : ''}`;
}
function trouble(r) {
  const h = r.health;
  if (!running(r)) return '';
  if (h.missing > .001) return `USB is losing ${(h.missing * 100).toFixed(1)}% of the signal`;
  if (h.gain_cut) return `Turned down ${h.gain_cut}%, because something nearby is very strong`;
  if (h.clipping > .002) return r.auto ? 'Too strong. Autopilot is turning it down' : 'Overloaded. Open it and lower the gain';
  return '';
}
function drawCards() {
  sync($('radio-cards'), state.radios, r => r.id, r => {
    const sw = el('button', { type: 'button', class: 'switch', role: 'switch', 'data-term': 'autopilot', onclick: () => { const x = state.radios.find(o => o.id === r.id); change(x, { auto: !x.auto }); } }, el('i'), el('span', {}, 'Autopilot'));
    return el('li', {}, el('button', { type: 'button', class: 'face', onclick: () => open(r.id) }, el('i', { class: 'lamp' }), el('b'), el('span', { class: 'span' }), el('p'), el('em')), sw);
  }, (n, r) => {
    const [face, sw] = n.children, half = r.rate / 2 * (r.caps.usable || 1);
    n.className = r.health.state + (r.reservation ? ' lent' : '');
    text(face.children[1], title(r)); text(face.children[2], running(r) ? `${mhz(r.freq - half, 1)} to ${mhz(r.freq + half, 1)} MHz` : '');
    text(face.children[3], job(r)); text(face.children[4], trouble(r));
    sw.hidden = !running(r) || state.status?.adsb.radio === r.id;
    sw.setAttribute('aria-checked', !!r.auto);
  });
}
function open(id) {
  opened = id; $('front').shape = '';
  $('front').hidden = !id; $('crew').classList.toggle('deep', !!id);
  drawFront();
}

/* ---- the radio's own controls ---- */

const gainNames = { lna: ['First stage', 'The first amplifier (LNA). It decides most about weak signals'], mixer: ['Second stage', 'Mixer gain'], vga: ['Last stage', 'The last amplifier before the signal becomes numbers (VGA)'], amp: ['Extra 11 dB', 'An amplifier in front of everything. Leave it off with an external one'], tuner: ['Tuner', 'Gain of the tuner chip'] };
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
      el('header', {}, el('button', { type: 'button', class: 'tool', ariaLabel: 'Back', onclick: () => open(null) }, icon('left')), el('h2', {}, title(r)), el('span', { class: 'gap' }), el('button', { type: 'button', id: 'fe-power', onclick: () => { const c = now(); change(c, { enabled: !c.enabled }); } }, icon('power'), el('span'))),
      ...(r.caps.rates ? [
        el('p', { class: 'job', id: 'fe-job' }),
        el('div', { class: 'kv' }, el('span', { title: 'The middle of what the radio takes in' }, 'Centre'), el('b', { id: 'fe-center' })),
        el('label', { class: 'kv' }, el('span', { 'data-term': 'bandwidth' }, 'Bandwidth'), el('select', { id: 'fe-rate', onchange: async e => { if (!await change(now(), { rate: +e.target.value })) drawFront(); } }, ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MHz`)))),
        el('h3', { 'data-term': 'gain' }, 'Gain'), ...rows,
        el('div', { class: 'adc', title: 'How much of the converter is used. Aim for the green part' }, el('span', {}, 'Input level'), el('div', { class: 'adcbar' }, el('i')), el('output')), el('p', { class: 'note', id: 'fe-advice' }),
        el('h3', {}, 'How it is doing'), el('dl', { id: 'fe-health' })] : []),
      el('p', { class: 'row' }, el('button', { type: 'button', onclick: () => setup(now()) }, 'Set up…'), el('button', { type: 'button', id: 'fe-release', onclick: () => api('DELETE', `/radios/${opened}/reservation?who=${encodeURIComponent(now().reservation?.who || '')}`).catch(() => {}) }, 'Release')));
  }
  const p = $('fe-power');
  p.classList.toggle('on', r.enabled); text(p.lastChild, r.enabled ? 'On' : 'Off'); p.setAttribute('aria-pressed', r.enabled);
  $('fe-release').hidden = !r.reservation;
  if (!r.caps.rates) return;
  text($('fe-center'), `${mhz(r.freq)} MHz`); text($('fe-job'), job(r));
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
  text($('fe-advice'), !running(r) ? stateWord(r) : h.clipping > .002 ? r.auto ? 'Too strong. Autopilot is turning it down.' : 'Overloaded. Lower the gain.' : lvl < -42 ? 'Weak. There is room for more gain.' : 'Good level.');
  sync($('fe-health'), !running(r) ? [] : [['Samples a second', `${(h.actual_rate / 1e6).toFixed(2)} million`], ['Lost on the way', `${(h.missing * 100).toFixed(2)}%`], ['Computing power', `${(h.load * 100).toFixed(0)}% of one core`], ['Restarts', String(h.restarts)], ...(state.status?.adsb.radio === r.id ? [['Messages', `${state.status.adsb.rate} /s`], ['Repaired', `${(state.status.adsb.repaired * 100).toFixed(0)}%`], ['Farthest', `${state.status.range_nm} nm`]] : []), ...(r.antenna ? [['Antenna', r.antenna]] : [])], v => v[0], v => el('div', {}, el('dt', {}, v[0]), el('dd')), (n, v) => text(n.lastChild, v[1]));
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

// The server forgets when a channel was last heard; the log does not.
const lastHeard = r => r.last_heard ? seconds(r.last_heard) : Math.max(0, ...[...said.values()].filter(t => t.receiver === r.id).map(t => seconds(t.at) + t.seconds));
const bars = snr => snr >= 22 ? 4 : snr >= 13 ? 3 : snr >= 6 ? 2 : snr > 0 ? 1 : 0;
function drawChannels() {
  const list = [...saved()].sort((a, b) => a.freq - b.freq).filter(r => !find || `${r.name} ${r.group} ${mhz(r.freq)}`.toLowerCase().includes(find)), groups = [...new Set(saved().map(r => r.group || 'Other'))];
  sync($('groups'), ['Everything', ...groups], g => g, g => el('button', { type: 'button', onclick: () => { const ids = saved().filter(r => g === 'Everything' || (r.group || 'Other') === g).map(r => r.id); audio.set(ids, !ids.every(i => audio.listening.has(i))); } }), (n, g) => {
    const l = saved().filter(r => g === 'Everything' || (r.group || 'Other') === g), k = l.filter(r => audio.listening.has(r.id)).length;
    text(n, g); n.setAttribute('aria-pressed', k === l.length ? 'true' : k ? 'mixed' : 'false'); n.classList.toggle('open', g !== 'Everything' && l.some(r => r.open));
  });
  sync($('mixer'), list, r => r.id, strip, (n, r) => {
    n.rx = r;
    const heard = audio.listening.has(r.id), [main, tools] = n.children, snr = Math.max(0, r.signal - r.noise), [lamp, name, freq, level, note] = main.children;
    n.className = `${r.open ? 'open' : ''} ${r.source ? '' : 'off'} ${heard ? 'live' : ''}`;
    if (lamp.on !== heard) { lamp.on = heard; lamp.replaceChildren(icon(heard ? 'sound' : 'mute')); }
    main.setAttribute('aria-pressed', heard); main.dataset.tip = heard ? 'You hear this channel. Click to mute it' : 'Click to listen';
    text(name, r.name); text(freq, mhz(r.freq));
    level.className = `bars b${r.open ? bars(snr) : 0}`;
    text(note, !r.source ? 'Out of reach' : r.open ? clarity(snr) : lastHeard(r) ? `${ago(realNow() - lastHeard(r))} ago` : 'Silent so far');
    tools.children[0].hidden = !heard; tools.children[1].hidden = !heard; tools.children[1].setAttribute('aria-pressed', audio.solo === r.id);
  });
  $('mute-all').disabled = !audio.listening.size;
}
function strip() {
  const n = el('li', {},
    el('button', { type: 'button', class: 'chan' }, el('span', { class: 'ear' }), el('b'), el('span', { class: 'cf' }), el('span', { class: 'bars' }, el('i'), el('i'), el('i'), el('i')), el('small')),
    el('div', { class: 'extra' }, el('input', { type: 'range', min: 0, max: 2, step: .05, ariaLabel: 'Volume', title: 'Volume of this channel. Double-click for normal' }), el('button', { type: 'button', class: 'solo', title: 'Hear only this one' }, 'Only'), el('span', { class: 'gap' }), el('button', { type: 'button', class: 'tool', title: 'Look at the signal', 'aria-label': 'Look at the signal' }, icon('search')), el('button', { type: 'button', class: 'tool', title: 'Change this channel', 'aria-label': 'Change this channel' }, icon('edit'))));
  const [main, tools] = n.children, [vol, solo, , look, ed] = tools.children;
  setTimeout(() => { vol.value = audio.levels[n.dataset.key] ?? 1; });
  main.onclick = () => audio.set(n.rx.id, !audio.listening.has(n.rx.id));
  vol.oninput = () => audio.setLevel(n.rx.id, +vol.value);
  vol.ondblclick = () => { vol.value = 1; audio.setLevel(n.rx.id, 1); };
  solo.onclick = () => audio.setSolo(n.rx.id);
  look.onclick = () => tuneTo(n.rx.freq);
  ed.onclick = () => edit(n.rx);
  return n;
}
export function edit(r) {
  const fresh = !r.id || r.temp, groups = [...new Set(saved().map(x => x.group).filter(Boolean))], hint = fresh && places().find(p => Math.abs(p[0] - r.freq) < 1000)?.[1];
  const d = dialog(fresh ? 'Save as a channel' : 'Edit channel', [
    el('div', { class: 'two' }, field('Frequency (MHz)', { name: 'freq', value: r.freq ? mhz(r.freq, r.freq % 1000 ? 6 : 3) : '', required: true, inputMode: 'decimal' }), field('Mode', { tag: 'select', name: 'mode' })),
    el('div', { class: 'two' }, field('Name', { name: 'name', value: hint || r.name || '', placeholder: 'Tower' }), field('Group', { name: 'group', value: r.group || '', list: 'groups' })), el('datalist', { id: 'groups' }, ...groups.map(g => el('option', { value: g }))),
    el('div', { class: 'two' }, field('Filter (Hz)', { name: 'width', type: 'number', min: 0, max: 220000, value: r.width || 0 }, '0 is usual for the mode.'), field('Squelch (dB)', { name: 'squelch', type: 'number', min: -1, max: 40, value: r.squelch ?? -1 }, '−1 is automatic, the best choice for aircraft. 0 is always open.')),
    field('Noise cleaning', { tag: 'select', name: 'clean' }),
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


/* ---- start ---- */

function draw() { if (active) { drawCards(); drawFront(); drawChannels(); } }
export function show(v) {
  if (v === active) return;
  active = v;
  ribbon.show(v);
  if (v) { draw(); go(place()); } else for (const s of Object.values(stages)) s.show(false);
}
export function key(e) {
  if (e.key === 'Escape' && opened) { open(null); return true; }
  if ($('radios').dataset.stage === 'explore') return explore.key(e);
  return false;
}
export function start() {
  ribbon.start(go); speakers.start();
  for (const s of Object.values(stages)) s.start();
  $('mixer-find').oninput = e => { find = e.target.value.trim().toLowerCase(); drawChannels(); };
  $('mixer-add').prepend(icon('plus')); $('mixer-add').onclick = () => edit({ freq: 0, mode: 'am', squelch: -1 });
  $('mute-all').onclick = () => audio.set([...audio.listening], false);
  on('radios status settings', () => { if (active) { drawCards(); drawFront(); } });
  on('receivers receiver listening', () => { if (active) drawChannels(); });
}
