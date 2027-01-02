// The radios in the right column. Closed, a card says what a radio is, where
// it is tuned, what it is connected to and how it does, each in its place.
// Open, it holds everything that can be set. Any number may be open.
import { $, el, icon, sync, text, api, mhz, store, num, frames } from './util.js';
import { state } from './live.js';
import { fit } from './waterfall.js';
import * as band from './band.js';
import * as satellite from './satellite.js';
import * as receiver from './receiver.js';
import * as airband from './airband.js';
import * as gear from './gear.js';
import { ask, badge, change, covers, fits, isAdsb, number, patch, pick, reaches, remove, running, saved, stand, title, toAdsb } from './radios.js';

let active = false, chosen = '';
const opened = new Set(store('rack') || []), past = new Map(); // radio → what its health was, once a second
const byId = id => state.radios.find(r => r.id === id);

export const stateWord = r => ({ off: r.connected === false ? 'Off, not connected' : 'Off', missing: 'Not connected', starting: 'Starting', error: r.health.error, running: '' })[r.health.state];
export const windowOf = r => { const half = r.rate / 2; return `${mhz(r.freq - half, 1)}–${mhz(r.freq + half, 1)} MHz`; };
// Aircraft close by reach the limit of the converter on 1090 MHz. Their pulses
// are read all the same, and less gain loses the distant ones.
const clips = r => r.health.clipping > (isAdsb(r) ? .01 : .002);
const until = h => new Date(h.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
const job = r => !running(r) ? '' : r.reservation ? 'Reserved' : isAdsb(r) ? 'ADS-B' : r.auto ? 'Airband' : 'Free';
const line = r => [r.antenna, ...(r.chain || [])].map(gear.find).filter(Boolean);

// doing is the most important thing to know now, and whether it is a fault.
function doing(r) {
  const h = r.health;
  if (!running(r)) return [stateWord(r), h.state !== 'off'];
  if (h.missing > .001) return [`USB loses ${(h.missing * 100).toFixed(1)}%`, true];
  if (h.overruns > 5) return [`${num(h.overruns)} USB gaps/s`, true];
  if (h.gain_cut) return [`Gain −${h.gain_cut}%`, true];
  if (clips(r)) return [`Clipping ${(h.clipping * 100).toFixed(1)}%`, true];
  if (r.reservation) return [`${r.reservation.who}, to ${until(r.reservation)}`];
  if (isAdsb(r)) return [`${state.status.adsb.rate} msg/s`];
  const n = saved().filter(x => covers(r, x.freq, 8000)).length;
  return [[n && `${n} ch`, state.settings?.datalink?.enabled && covers(r, 136.8e6, 3e5) && 'VDL2', satellite.receives(r) && 'Satellites'].filter(Boolean).join(' + ') || band.segmentAt(r.freq)[3]];
}
// trouble is what somebody can do something about.
function trouble(r) {
  if (!running(r)) return r.health.state === 'error' ? [r.health.error] : [];
  const h = r.health, am = h.broadcasts || [];
  return [...line(r).map(g => gear.hinders(g, r.freq)),
    h.overruns > 5 && 'USB cannot carry this rate next to the other devices on its bus. Lower it, or move a radio to another bus.',
    h.gain_cut ? `Signals are too strong: ${h.gain_cut}% of the gain is held back.` : clips(r) && 'Clipping. Lower the gain.',
    am.length && `AM radio on ${am.map(b => Math.round(b.khz)).join(' and ')} kHz overloads the amplifier${am.some(b => b.removed) ? '. Its sound is taken out of the airband' : ''}.`].filter(Boolean);
}

/* ---- closed ---- */

const toggle = (id, v = !opened.has(id)) => { opened[v ? 'add' : 'delete'](id); store('rack', [...opened]); draw(); };
function card(r) {
  return el('li', {},
    el('div', { class: 'face' },
      el('button', { type: 'button', class: 'pick', onclick: () => pick(r.id) }),
      el('span', { class: 'num' }), el('span', { class: 'who' }, el('b'), el('small')), el('span', { class: 'job' }),
      el('span', { class: 'at' }, el('b'), el('small')), el('canvas', { ariaHidden: 'true' }),
      el('span', { class: 'line' }, el('span', { class: 'ant' }, icon('antenna'), el('span')), el('span', { class: 'chips' }), el('span', { class: 'does' })),
      el('button', { type: 'button', class: 'tool fold', onclick: () => toggle(r.id) })));
}
function update(n, r) {
  const q = s => n.querySelector(s), on = r.id === receiver.radio(), open = opened.has(r.id), live = running(r), c = live ? band.colorOf(r) : 'var(--faint)', [words, bad] = doing(r);
  n.className = `${r.health.state} ${on ? 'on' : ''} ${open ? 'open' : ''}`; n.style.setProperty('--m', c);
  const face = n.firstChild, key = JSON.stringify([number(r), c, line(r), r.antenna, r.chain, r.freq, r.bias_tee, r.notes, live]);
  const btn = q('.pick'); btn.setAttribute('aria-pressed', on); btn.setAttribute('aria-label', `Select ${title(r)}`);
  text(q('.who b'), title(r)); text(q('.who small'), r.model || r.name);
  const kind = job(r), jb = q('.job'); if (jb.k !== kind) { jb.k = kind; jb.replaceChildren(...(kind === 'Airband' || kind === 'Reserved' ? [icon('lock')] : []), kind); }
  if (kind === 'Airband') jb.dataset.tip = r.stay ? 'Locked to the airband, held on this frequency' : 'Locked to the airband, placed automatically'; else delete jb.dataset.tip;
  text(q('.at b'), r.freq ? mhz(r.freq) : '–'); text(q('.at small'), live ? windowOf(r).replace(' MHz', '') : 'MHz'); q('.at small').title = live ? `Receives ${windowOf(r)}. The outer ${Math.round(r.rate * (1 - r.caps.usable) / 2e5) / 10} MHz on each side is weaker.` : '';
  const does = q('.does'); text(does, words); does.classList.toggle('bad', !!bad); if (bad) does.dataset.tip = trouble(r).join(' ') || words; else delete does.dataset.tip;
  if (face.key !== key) {
    face.key = key;
    q('.num').replaceChildren(badge(r));
    const a = gear.find(r.antenna), why = live && gear.hinders(a, r.freq), ant = q('.ant');
    text(ant.lastChild, r.antenna || 'No antenna set'); ant.classList.toggle('none', !r.antenna); ant.classList.toggle('bad', !!why); ant.dataset.tip = why || (a ? gear.about(a) : 'Open the card to choose one');
    q('.chips').replaceChildren(...(r.chain || []).map(gear.find).filter(Boolean).map(g => gear.chip(g, live ? r.freq : NaN)), ...(r.bias_tee ? [el('span', { class: 'chip k-power', 'data-tip': 'Antenna power (bias tee) is on', ariaLabel: 'Antenna power is on' }, icon('bolt'))] : []), ...(r.notes ? [el('span', { class: 'chip k-memo', 'data-tip': r.notes, ariaLabel: 'Has notes' }, icon('note'))] : []));
  }
  const f = q('.fold'); if (f.open !== open) { f.open = open; f.replaceChildren(icon(open ? 'up' : 'down')); f.setAttribute('aria-expanded', open); }
  f.setAttribute('aria-label', f.dataset.tip = `${open ? 'Close' : 'Open'} ${title(r)}`);
  let b = q('.inside');
  const shape = JSON.stringify(r.caps);
  if (b && (!open || b.shape !== shape)) { b.remove(); b = null; }
  if (open) { if (!b) { b = inside(r); b.shape = shape; n.append(b); } b.update(r); }
}

/* ---- open ---- */

const gainNames = { lna: ['LNA', 'First amplifier of the radio. It sets the noise figure'], mixer: ['Mixer', 'Mixer gain'], vga: ['VGA', 'Baseband gain ahead of the converter'], amp: ['RF amp', '+11 dB in front of everything. Leave it off with an external amplifier'], tuner: ['Tuner', 'Gain of the tuner chip'] };
const jobs = { Airband: 'Locked to the airband. Placed automatically, together with the other airband radios, to cover the most channels, unless Hold is on', 'ADS-B': 'Receives aircraft on 1090 MHz', Free: 'Stays where you tune it' };
function setJob(r, k) {
  if (k === job(r)) return;
  if (k === 'Airband') change(r, { auto: true }).then(() => stand('airband'));
  else if (k === 'ADS-B') toAdsb(r).then(ok => ok && stand('adsb'));
  else if (isAdsb(r)) tuneFrom(r, 98.1e6);
  else change(r, { auto: false }, true);
}
// place puts the centre where somebody typed it. A radio held on the airband
// remains locked as long as it still receives some of it.
const place = (r, hz) => r.auto && r.stay && hz + r.rate / 2 > 118e6 && hz - r.rate / 2 < 137e6 ? change(r, { freq: Math.round(hz), auto: true, stay: true }) : tuneFrom(r, hz);
async function tuneFrom(r, hz) { if (await change(r, { freq: Math.round(hz), auto: false })) { receiver.select(r.id); fits(); } }
// power puts voltage on the antenna line, or takes it off.
async function power(r, on) {
  if (!on || await ask(`Power the antenna line of ${title(r)}?`, 'This puts a direct voltage (bias tee) on the antenna connector, for an amplifier that is fed through its cable. Do not turn it on if the line leads to an antenna or a device that shorts it or cannot take it.', 'Turn on')) await change(r, { bias_tee: on });
  draw();
}
const set = (r, c) => patch(r, c).then(x => { Object.assign(r, x); draw(); }).catch(draw);
// What is worth a curve: name, value, text, what is a fault.
const stats = [
  ['Level, dB', h => h.level, h => h.level.toFixed(0), () => false, -80, 0, 'RMS level at the converter, in dB below full scale'],
  ['CPU', h => h.load * 100, h => `${(h.load * 100).toFixed(0)}%`, h => h.load > .9, 0, 100, 'Share of one processor core'],
  ['Gaps/s', h => h.overruns || 0, h => num(h.overruns || 0), h => h.overruns > 5, 0, 10, 'How often USB fetched the samples too late, counted by the radio'],
  ['Lost', h => h.missing * 100, h => `${(h.missing * 100).toFixed(2)}%`, h => h.missing > .001, 0, 1, 'Samples that never arrived, last 10 seconds'],
  ['Clipping', h => h.clipping * 100, h => `${(h.clipping * 100).toFixed(2)}%`, h => h.clipping > .002, 0, 1, 'Samples at the limit of the converter'],
  ['MS/s', h => h.actual_rate / 1e6, h => (h.actual_rate / 1e6).toFixed(3), () => false, null, null, 'Samples per second, measured'],
];
function inside(r0) {
  const now = () => byId(r0.id), caps = r0.caps, tuner = !!caps.rates?.length, sec = (name, cls, ...kids) => el('section', { class: cls }, el('h3', {}, name), ...kids);
  const row = (name, ...kids) => el('label', { class: 'kv' }, el('span', {}, name), ...kids);
  const warn = el('ul', { class: 'trouble' });
  // the way of the signal
  const ant = el('select', { ariaLabel: 'Antenna', onchange: () => { const v = ant.value; ant.key = ''; if (v === '+') { draw(); gear.edit(null, 'antenna', name => set(now(), { antenna: name })); } else set(now(), { antenna: v.slice(1) }); } });
  const parts = el('ol', { class: 'parts' });
  const add = el('select', { class: 'add', ariaLabel: 'Add to the signal path', onchange: () => { const v = add.value, put = name => set(now(), { chain: [...(now().chain || []), name] }); add.value = ''; if (v === '+') gear.edit(null, 'block', put); else if (v) put(v.slice(1)); } });
  const shift = (i, j) => { const c = [...now().chain]; if (j < 0 || j >= c.length || i === j) return; c.splice(j, 0, ...c.splice(i, 1)); set(now(), { chain: c }); };
  let held = null;
  const piece = (name, i, hz) => {
    const g = gear.find(name);
    return el('li', { draggable: true, tabIndex: 0, 'data-tip': 'Drag to change the order, or use the arrow keys', ondragstart: e => { held = i; e.dataTransfer.setData('text/plain', name); e.dataTransfer.effectAllowed = 'move'; }, ondragend: () => { held = null; }, ondragover: e => { if (held !== null) e.preventDefault(); }, ondrop: e => { e.preventDefault(); if (held !== null) shift(held, i); },
      onkeydown: e => { const d = { ArrowLeft: -1, ArrowRight: 1 }[e.key]; if (d && e.target === e.currentTarget) { e.preventDefault(); e.stopPropagation(); shift(i, i + d); } } },
    g ? gear.chip(g, hz) : null, el('span', {}, name), el('button', { type: 'button', ariaLabel: `Take out ${name}`, onclick: () => set(now(), { chain: now().chain.filter((_, k) => k !== i) }) }, icon('close')));
  };
  // where it is
  const seg = el('div', { class: 'seg', role: 'group', ariaLabel: 'What this radio does', 'data-term': 'lock' }, ...Object.keys(jobs).map(k => el('button', { type: 'button', 'data-k': k, 'data-tip': jobs[k], onclick: () => setJob(now(), k) }, k)));
  const center = el('input', { inputMode: 'decimal', ariaLabel: 'Centre frequency in MHz', onchange: () => { const v = parseFloat(center.value.replace(',', '.')); center.blur(); if (v > 0) place(now(), v * 1e6).then(draw); else draw(); } });
  const rate = el('select', { title: caps.alone_rate ? `More than ${caps.alone_rate / 1e6} MS/s needs a USB bus of its own` : '', onchange: async () => { if (!await change(now(), { rate: +rate.value })) draw(); } }, ...(caps.rates || []).map(v => el('option', { value: v }, `${v / 1e6} MS/s`)));
  const bias = el('input', { type: 'checkbox', class: 'switch', onchange: () => power(now(), bias.checked) }), biasSays = el('output');
  const stay = el('input', { type: 'checkbox', class: 'switch', onchange: () => change(now(), { stay: stay.checked }, true).then(draw) }), staySays = el('output');
  const stayRow = el('label', { class: 'gain', title: 'On: this radio stays on its centre frequency, and the other airband radios are placed around it. Off: co-atc moves it to where it helps most' }, el('span', {}, 'Hold'), stay, staySays);
  // gain
  const gains = (caps.gains || []).map(g => {
    const [name, tip] = gainNames[g.name] || [g.name.toUpperCase(), ''], out = el('output'), toggles = g.max - g.min === g.step, unit = g.unit ? ' ' + g.unit : '';
    const input = toggles ? el('input', { type: 'checkbox', class: 'switch', onchange: () => change(now(), { gains: { [g.name]: input.checked ? g.max : g.min } }) }) : el('input', { type: 'range', min: g.min, max: g.max, step: g.step });
    if (!toggles) { let wait = 0; input.oninput = () => { text(out, input.value + unit); clearTimeout(wait); wait = setTimeout(() => patch(now(), { gains: { [g.name]: +input.value } }).catch(() => {}), 60); }; }
    const show = r => {
      if (document.activeElement === input && input.matches(':active')) return;
      const v = r.gains[g.name], real = r.gains_now?.[g.name] ?? v;
      if (toggles) { input.checked = v > g.min; text(out, v > g.min ? 'on' : 'off'); } else { input.value = v; text(out, (real === v ? v : `${v} → ${real}`) + unit); out.classList.toggle('cut', real !== v); }
      input.disabled = !!r.reservation;
    };
    return { show, node: el('label', { class: 'gain', title: tip }, el('span', {}, name), input, out) };
  });
  const adc = el('i'), adcBar = el('div', { class: 'adcbar' }, adc), adcSays = el('output');
  // how it does
  const tiles = stats.map(([name, , , , , , tip]) => el('div', { title: tip }, el('dt', {}, name), el('dd'), el('canvas', { ariaHidden: 'true' })));
  // the rest
  const own = (props, key, read) => { const i = el('input', { ...props, onchange: () => { const v = read(i.value); if (v === undefined) draw(); else set(now(), { [key]: v }); }, onkeydown: e => { if (e.key === 'Enter') i.blur(); } }); i.show = r => { if (document.activeElement !== i) i.value = r[key]; }; return i; };
  const whole = v => v.trim() !== '' && Number.isFinite(+v) ? +v : undefined;
  const name = own({ maxLength: 60 }, 'label', v => v.trim()), ppm = own({ type: 'number', step: .1, min: -200, max: 200 }, 'ppm', whole), port = own({ type: 'number', min: 0, max: 65535 }, 'tcp_port', whole);
  const notes = el('textarea', { rows: 3, maxLength: 8000, placeholder: 'Anything worth remembering about this radio', ariaLabel: 'Notes', onchange: () => set(now(), { notes: notes.value.trim() }) });
  const onOff = el('button', { type: 'button', onclick: () => { const r = now(); change(r, { enabled: !r.enabled }).then(draw); } }), onOffSays = el('span');
  onOff.append(icon('power'), onOffSays);
  const release = el('button', { type: 'button', onclick: () => api('DELETE', `/radios/${r0.id}/reservation?who=${encodeURIComponent(now().reservation?.who || '')}`).catch(() => {}) }, 'Release');
  const gone = el('button', { type: 'button', class: 'danger', onclick: () => remove(now()) }, 'Remove…'), where = el('small');

  const box = el('div', { class: 'inside' }, warn,
    sec('Signal path', 'wide path', el('div', { class: 'way' }, el('span', { class: 'from' }, icon('antenna'), ant), parts, add)),
    ...(tuner ? [
      sec('Tuning', '', seg, row('Centre', center, el('small', {}, 'MHz')), row('Rate', rate), stayRow, ...(caps.bias_tee ? [el('label', { class: 'gain', title: 'Voltage on the antenna connector (bias tee), for an amplifier fed through its cable' }, el('span', {}, 'Power'), bias, biasSays)] : [])),
      sec('Gain', '', ...gains.map(g => g.node), el('div', { class: 'gain', title: 'RMS level at the converter' }, el('span', {}, 'Level'), adcBar, adcSays)),
      sec('Health, last minute', 'wide', el('dl', { class: 'tiles' }, ...tiles))] : []),
    sec('Identity', 'wide three', el('label', { class: 'field' }, el('span', {}, 'Name'), name), el('label', { class: 'field', title: 'Clock error. Positive if signals appear above their true frequency' }, el('span', {}, 'Clock, ppm'), ppm), el('label', { class: 'field', title: 'For GQRX, SDR++ and similar programs. 0 turns it off' }, el('span', {}, 'rtl_tcp port'), port)),
    sec('Notes', 'wide', notes),
    el('footer', { class: 'wide' }, onOff, release, gone, el('span', { class: 'gap' }), where));

  box.update = r => {
    const list = trouble(r), on = running(r), h = r.health, j = job(r);
    sync(warn, list, x => x, () => el('li'), text); warn.hidden = !list.length;
    const key = JSON.stringify([state.gear, r.antenna, r.chain, on && r.freq]);
    if (box.key !== key) {
      box.key = key;
      const opt = g => el('option', { value: '=' + g.name }, [g.name, range(g)].filter(Boolean).join(', ')), range = gear.range;
      ant.replaceChildren(el('option', { value: '=' }, 'No antenna set'), ...(r.antenna && !gear.find(r.antenna) ? [opt({ name: r.antenna })] : []), ...state.gear.filter(g => g.kind === 'antenna').map(opt), el('option', { value: '+' }, 'New antenna…'));
      ant.value = '=' + r.antenna; ant.classList.toggle('bad', on && !!gear.hinders(gear.find(r.antenna), r.freq));
      parts.replaceChildren(...(r.chain || []).map((n, i) => piece(n, i, on ? r.freq : NaN)));
      add.replaceChildren(el('option', { value: '' }, '+ Add'), ...state.gear.filter(g => g.kind !== 'antenna').map(opt), el('option', { value: '+' }, 'New…'));
    }
    for (const i of [name, ppm, port]) i.show(r);
    name.placeholder = r.model || r.name;
    if (document.activeElement !== notes) notes.value = r.notes || '';
    text(onOffSays, r.enabled ? 'Turn off' : 'Turn on'); release.hidden = !r.reservation; gone.hidden = r.connected || on;
    text(where, [r.port && `USB ${r.port}`, caps.bits && `${caps.bits} bit`, caps.max_freq && `${mhz(caps.min_freq, 0)}–${mhz(caps.max_freq, 0)} MHz`].filter(Boolean).join(' · ')); where.title = r.id;
    if (!tuner) return;
    for (const b of seg.children) { b.setAttribute('aria-pressed', b.dataset.k === j); b.disabled = !on || !!r.reservation || b.dataset.k === 'ADS-B' && !reaches(r, 1090e6) || b.dataset.k === 'Airband' && !reaches(r, 125e6); }
    if (document.activeElement !== center) center.value = mhz(r.freq);
    center.disabled = j !== 'Free' && !(j === 'Airband' && r.stay);
    stayRow.hidden = j !== 'Airband'; if (!stay.matches(':active')) stay.checked = r.stay; text(staySays, r.stay ? 'on' : 'off');
    if (document.activeElement !== rate) rate.value = r.rate;
    rate.disabled = !!r.reservation;
    if (!document.querySelector('dialog[open]')) bias.checked = r.bias_tee;
    bias.disabled = !!r.reservation; text(biasSays, r.bias_tee ? 'on' : 'off');
    for (const g of gains) g.show(r);
    const lvl = on ? h.level : -80;
    adc.style.width = `${Math.max(0, Math.min(100, (lvl + 60) / 60 * 100))}%`; adcBar.className = `adcbar ${clips(r) ? 'hot' : lvl < -42 ? 'low' : ''}`; text(adcSays, on ? `${lvl.toFixed(0)} dB` : '–');
    stats.forEach(([, value, words, bad, lo, hi], i) => { const [, dd, c] = tiles[i].children; text(dd, on ? words(h) : '–'); dd.classList.toggle('bad', on && !(i === 4 && isAdsb(r)) && bad(h)); curve(c, (past.get(r.id) || []).map(x => x && value(x)), lo, hi); });
  };
  return box;
}

/* ---- pictures ---- */

// curve draws one value over the last minute. A gap is a time without data.
function curve(c, list, lo, hi) {
  if (!c.clientWidth) return;
  const [g, w, h] = fit(c), known = list.filter(v => v !== null);
  g.clearRect(0, 0, w, h);
  if (!known.length) return;
  if (lo === null) { const mid = known.reduce((a, b) => a + b) / known.length; lo = mid * .98; hi = mid * 1.02; }
  hi = Math.max(hi, ...known);
  g.strokeStyle = '#5b8f86'; g.lineWidth = 1.2; g.beginPath();
  let pen = false;
  list.forEach((v, i) => { if (v === null) { pen = false; return; } const x = w - (list.length - 1 - i) * w / 59, y = h - 1 - Math.max(0, Math.min(1, (v - lo) / (hi - lo))) * (h - 2); if (pen) g.lineTo(x, y); else g.moveTo(x, y); pen = true; });
  g.stroke();
}
// What each radio receives now: its spectrum, bright lines where somebody
// speaks, and the level at the converter on the right.
function pictures() {
  const view = $('radio-cards').getBoundingClientRect();
  for (const n of $('radio-cards').children) {
    const c = n.querySelector('.face canvas'), r = byId(n.dataset.key), b = c.getBoundingClientRect();
    if (!r || !b.width || b.bottom < view.top || b.top > view.bottom) continue;
    const [g, w, h] = fit(c), color = band.colorOf(r), wide = w - 7;
    g.clearRect(0, 0, w, h);
    if (!running(r)) continue;
    g.fillStyle = '#05090b'; g.fillRect(0, 0, wide, h);
    if (band.outline(g, r, 0, 0, wide, h)) { g.fillStyle = color; g.globalAlpha = .4; g.fill(); g.globalAlpha = .9; g.strokeStyle = color; g.lineWidth = 1; g.stroke(); g.globalAlpha = 1; }
    const span = r.rate;
    g.fillStyle = '#e6fff0';
    for (const x of state.receivers) if (!x.temp && x.source === r.id && airband.onAir(x.id)) g.fillRect(Math.round((x.freq - r.freq) / span * wide + wide / 2), 0, 1.5, h);
    const v = Math.max(0, Math.min(1, (r.health.level + 60) / 60)) * h;
    g.fillStyle = '#1b272c'; g.fillRect(w - 4, 0, 4, h); g.fillStyle = clips(r) ? '#ff5c5c' : r.health.level < -42 ? '#a3b5b3' : '#4fe08a'; g.fillRect(w - 4, h - v, 4, v);
  }
}

/* ---- all of them ---- */

export function draw() {
  if (!active) return;
  const sel = receiver.radio(), list = $('radio-cards');
  sync(list, state.radios, r => r.id, card, update);
  if (sel !== chosen) { chosen = sel; [...list.children].find(n => n.dataset.key === sel)?.firstChild.scrollIntoView({ block: 'nearest' }); }
  const on = state.radios.filter(running).length, all = state.radios.length && state.radios.every(r => opened.has(r.id)), b = $('rack-all');
  text($('rack-sum'), on === state.radios.length ? `${on} on` : `${on} of ${state.radios.length} on`);
  if (b.all !== all) { b.all = all; b.replaceChildren(icon(all ? 'up' : 'down')); b.setAttribute('aria-label', b.dataset.tip = all ? 'Close all' : 'Open all'); }
}
// remember keeps a minute of how every radio did, whether or not it is shown.
export function remember() {
  for (const r of state.radios) { const p = past.get(r.id) || []; p.push(running(r) ? r.health : null); while (p.length > 60) p.shift(); past.set(r.id, p); }
  for (const id of past.keys()) if (!byId(id)) past.delete(id);
}
export function show(v) { active = v; draw(); }
export function start() {
  gear.start(draw);
  $('rack-all').onclick = () => { const close = state.radios.every(r => opened.has(r.id)); for (const r of state.radios) opened[close ? 'delete' : 'add'](r.id); store('rack', [...opened]); draw(); };
  frames(150, () => active, pictures);
}
