// The radio bench: spectrum, tuning, gains and the list of receivers.
import { $, el, icon, sync, text, api, connect, wsURL, mhz, ago, toast, store } from './util.js';
import { state, on, now, seconds } from './live.js';
import { audio } from './audio.js';

let selected = store('radio'), sock, frame = null, floor = null, vfo = null, active = false;
const current = () => state.radios.find(r => r.id === selected);
const title = r => r.label || r.name;

const health = r => ({
  off: 'Off', missing: 'Not connected', starting: 'Starting', error: r.health.error,
  running: `${(r.health.actual_rate / 1e6).toFixed(2)} MS/s`,
})[r.health.state];
function warning(r) {
  const h = r.health, out = [];
  if (r.reservation) out.push(`Held by ${r.reservation.who}`);
  if (h.state !== 'running') return out.join('. ');
  if (h.missing > .001) out.push(`USB is losing ${(h.missing * 100).toFixed(1)}% of samples`);
  if (h.lost_samples) out.push(`${h.lost_samples} samples lost`);
  if (h.clipping > .002) out.push('Overloaded: lower the gain');
  return out.join('. ');
}

function drawCards() {
  if (!current() && state.radios.length) select((state.radios.find(r => r.enabled) || state.radios[0]).id);
  sync($('radio-cards'), state.radios, r => r.id, () => {
    const b = el('button', { type: 'button' }, el('i'), el('b'), el('span'), el('small'), el('em'));
    b.onclick = () => select(b.dataset.key);
    return b;
  }, (b, r) => {
    b.className = `radio ${r.health.state}`;
    b.setAttribute('aria-pressed', r.id === selected);
    const use = state.status?.adsb.radio === r.id ? `ADS-B, ${state.status.adsb.rate} messages/s` : (n => n ? `${n} receivers` : 'Free')(state.receivers.filter(x => x.source === r.id).length);
    [title(r), `${mhz(r.freq)} MHz`, r.health.state === 'running' ? `${health(r)}, ${use}` : health(r), warning(r)].forEach((s, i) => text(b.children[i + 1], s));
  });
}

function select(id) {
  selected = id;
  store('radio', id);
  frame = floor = null;
  $('waterfall').width = 1; // clears it
  sock?.close();
  sock = active ? connect(wsURL(`/api/radios/${id}/spectrum`), { message: onSpectrum }) : null;
  $('bench-controls').dataset.shape = '';
  drawCards();
  drawControls();
}

const tune = change => api('PATCH', `/radios/${selected}`, change);

function drawControls() {
  const r = current(), box = $('bench-controls');
  if (!r) return;
  text($('scope-notice'), { running: '', off: 'This radio is off.', missing: 'This radio is not connected.', starting: 'Starting…', error: r.health.error }[r.health.state]);
  const shape = `${r.id} ${r.enabled} ${r.caps.rates?.length || 0}`;
  if (box.dataset.shape !== shape) {
    box.dataset.shape = shape;
    box.replaceChildren(el('button', { type: 'button', class: r.enabled ? '' : 'primary', onclick: () => tune({ enabled: !r.enabled }) }, r.enabled ? 'Turn off' : 'Turn on'));
    if (r.caps.rates) {
      box.append(el('label', {}, 'Span', el('select', { id: 'rate', onchange: e => tune({ rate: +e.target.value }) }, ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MHz`)))));
      for (const g of r.caps.gains) {
        const out = el('output'), input = el('input', { type: 'range', min: g.min, max: g.max, step: g.step, name: g.name });
        input.oninput = () => text(out, input.value);
        input.onchange = () => tune({ gains: { [g.name]: +input.value } });
        box.append(el('label', {}, `${g.name.toUpperCase()} gain`, input, out));
      }
    }
    box.append(el('button', { type: 'button', class: 'quiet', onclick: () => setup(current()) }, 'More…'));
  }
  const rate = $('rate');
  if (rate && document.activeElement !== rate) rate.value = r.rate;
  for (const i of box.querySelectorAll('input[type=range]')) if (document.activeElement !== i) { i.value = r.gains[i.name]; text(i.nextSibling, String(r.gains[i.name])); }
}

const field = (label, props, hint) => el('label', { class: 'field' }, el('span', {}, label), el(props.tag || 'input', props), hint ? el('small', {}, hint) : null);

function dialog(heading, fields, save, extra) {
  const form = el('form', { method: 'dialog' }, el('h2', {}, heading), ...fields,
    el('footer', {}, extra, el('span', { class: 'gap' }), el('button', { value: 'cancel', formNoValidate: true }, 'Cancel'), el('button', { class: 'primary', value: 'save' }, 'Save')));
  const d = el('dialog', {}, form);
  form.onsubmit = async e => {
    if (e.submitter?.value !== 'save') return;
    e.preventDefault();
    try { await save(Object.fromEntries(new FormData(form)), form); d.close(); } catch { /* the message is already shown */ }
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
  ], f => tune({ label: f.label, antenna: f.antenna, ppm: +f.ppm, tcp_port: +f.tcp_port }));
}

/* ---- spectrum ---- */

const palette = Uint32Array.from({ length: 256 }, (_, i) => {
  const s = [[8, 13, 15], [14, 52, 56], [40, 136, 112], [250, 196, 72], [255, 248, 230]];
  const x = i / 255 * (s.length - 1), k = Math.min(Math.floor(x), s.length - 2), f = x - k;
  const c = s[k].map((v, j) => Math.round(v + (s[k + 1][j] - v) * f));
  return (0xff000000 | c[2] << 16 | c[1] << 8 | c[0]) >>> 0;
});

function fit(canvas) {
  const w = Math.round(canvas.clientWidth * devicePixelRatio), h = Math.round(canvas.clientHeight * devicePixelRatio);
  if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
  return canvas.getContext('2d');
}

function onSpectrum(buf) {
  const v = new DataView(buf), f = { center: v.getUint32(0, true) * 1000, rate: v.getUint32(4, true), bins: new Uint8Array(buf, 8) };
  if (frame && (frame.center !== f.center || frame.rate !== f.rate)) $('waterfall').width = 1; // old rows are at other frequencies
  frame = f;
  const sorted = Uint8Array.from(f.bins).sort(), base = sorted[sorted.length >> 1];
  floor = floor === null ? base : floor + (base - floor) * .05;
  const wf = $('waterfall');
  if (wf.width !== f.bins.length) { wf.width = f.bins.length; wf.height = 400; }
  const g = wf.getContext('2d');
  g.drawImage(wf, 0, 1);
  const row = g.createImageData(wf.width, 1), px = new Uint32Array(row.data.buffer);
  for (let i = 0; i < px.length; i++) px[i] = palette[Math.max(0, Math.min(255, Math.round((f.bins[i] - floor + 5) * 3.2)))];
  g.putImageData(row, 0, 0);
  requestAnimationFrame(drawScope);
}

const xOf = (hz, f, w) => ((hz - f.center) / f.rate + .5) * w;
const hzOf = (x, f, w) => f.center + (x / w - .5) * f.rate;

function drawScope() {
  const f = frame;
  if (!f) return;
  const c = $('spectrum'), g = fit(c), w = c.width, h = c.height, dpr = devicePixelRatio;
  const y = b => h - (b - floor + 12) / 110 * h;
  g.clearRect(0, 0, w, h);
  g.font = `${11 * dpr}px system-ui`;
  g.lineWidth = 1;
  for (let db = 0; db <= 40; db += 10) {
    const yy = y(floor + db * 2);
    g.strokeStyle = '#1a2528';
    g.beginPath(); g.moveTo(0, yy); g.lineTo(w, yy); g.stroke();
    g.fillStyle = '#7f9294';
    if (db) g.fillText(`+${db} dB`, 8 * dpr, yy - 4 * dpr);
  }
  g.beginPath();
  for (let i = 0; i < f.bins.length; i++) g.lineTo((i + .5) / f.bins.length * w, y(f.bins[i]));
  g.strokeStyle = '#5ed68c';
  g.lineWidth = dpr;
  g.stroke();
  g.lineTo(w, h); g.lineTo(0, h);
  g.fillStyle = 'rgba(94,214,140,.1)';
  g.fill();

  const o = $('overlay'), k = fit(o), W = o.width, H = o.height;
  k.clearRect(0, 0, W, H);
  k.font = `${11 * dpr}px system-ui`;
  k.textAlign = 'center';
  const step = [.1, .2, .5, 1, 2, 5].map(v => v * 1e6).find(s => f.rate / s < W / dpr / 80) || 5e6;
  k.fillStyle = '#9fb0b1';
  for (let hz = Math.ceil(hzOf(0, f, W) / step) * step; hz < hzOf(W, f, W); hz += step) {
    const x = xOf(hz, f, W);
    if (x > 24 * dpr && x < W - 24 * dpr) k.fillText(mhz(hz, step < 1e6 ? 1 : 0), x, H * .38 - 6 * dpr);
  }
  for (const r of state.receivers) {
    if (r.source && r.source !== selected) continue;
    const x = xOf(r.freq, f, W);
    if (x < 0 || x > W) continue;
    const lit = r.temp || r.open;
    k.fillStyle = r.temp ? '#fac448' : r.open ? '#5ed68c' : 'rgba(150,180,180,.35)';
    k.fillRect(x - dpr / 2, 0, dpr, lit ? H : H * .38);
    if (lit) k.fillText(r.temp ? mhz(r.freq) : `${r.name} ${mhz(r.freq)}`, Math.max(60 * dpr, Math.min(W - 60 * dpr, x)), 14 * dpr);
  }
}

function pointing() {
  const view = $('scope');
  let down = null;
  const at = e => { const b = view.getBoundingClientRect(); return hzOf(e.clientX - b.left, frame, b.width); };
  const dragged = e => Math.round((down.center - (e.clientX - down.x) / view.clientWidth * frame.rate) / 1e5) * 1e5;
  view.onpointerdown = e => { if (frame) { down = { x: e.clientX, center: frame.center }; view.setPointerCapture(e.pointerId); } };
  view.onpointermove = e => { if (frame) text($('cursor'), down && Math.abs(e.clientX - down.x) > 6 ? `Move radio to ${mhz(dragged(e))} MHz` : `${mhz(at(e))} MHz`); };
  view.onpointerleave = () => text($('cursor'), '');
  view.onpointerup = e => {
    if (!down) return;
    if (Math.abs(e.clientX - down.x) > 6) tune({ freq: dragged(e) });
    else { // the nearest receiver if one is close, else the channel raster
      const hz = at(e), near = state.receivers.filter(r => !r.temp && Math.abs(r.freq - hz) < frame.rate / 250).sort((a, b) => Math.abs(a.freq - hz) - Math.abs(b.freq - hz))[0];
      const raster = hz > 108e6 && hz < 137e6 ? 25e3 : hz > 87e6 && hz < 108e6 ? 1e5 : 12.5e3;
      if (!near) $('mode').value = hz > 87e6 && hz < 108e6 ? 'wfm' : hz > 108e6 && hz < 137e6 ? 'am' : $('mode').value;
      listen(near ? near.freq : Math.round(hz / raster) * raster);
    }
    down = null;
  };
  view.onpointercancel = () => down = null;
}

/* ---- tuning ---- */

async function listen(hz) {
  $('freq').value = mhz(hz);
  const body = { name: 'Tuned', group: '', freq: Math.round(hz), mode: $('mode').value, squelch: +$('squelch').value, temp: true };
  const known = vfo && state.receivers.some(r => r.id === vfo);
  const rx = await api(known ? 'PUT' : 'POST', known ? `/receivers/${vfo}` : '/receivers', body);
  vfo = rx.id;
  audio.set(rx.id, true);
  return rx;
}
function typed() {
  const v = parseFloat($('freq').value.replace(',', '.'));
  if (v > 0) return Math.round(v * 1e6);
  toast('Type a frequency in MHz, for example 118.35');
  return null;
}

/* ---- receivers ---- */

function drawReceivers() {
  const list = [...state.receivers].sort((a, b) => !!b.temp - !!a.temp || a.freq - b.freq);
  sync($('rx-rows'), list, r => r.id, rxRow, (n, r) => {
    n.rx = r;
    const snr = r.source ? Math.max(0, r.signal - r.noise) : 0, live = audio.listening.has(r.id);
    n.className = r.open ? 'open' : r.source ? '' : 'off';
    text(n.children[0].firstChild, mhz(r.freq));
    text(n.children[1].children[0], r.name);
    text(n.children[1].children[1], [r.temp ? 'Tuned now' : r.group, r.source ? r.open ? `${snr.toFixed(0)} dB` : r.last_heard ? `${ago(now() - seconds(r.last_heard))} ago` : 'Not heard yet' : 'No radio covers it'].filter(Boolean).join(', '));
    n.children[1].children[2].firstChild.style.width = `${Math.min(100, snr / 40 * 100)}%`;
    const b = n.children[2].firstChild;
    if (b.on !== live) { b.on = live; b.replaceChildren(icon(live ? 'sound' : 'mute')); b.setAttribute('aria-pressed', live); b.setAttribute('aria-label', live ? 'Stop listening' : 'Listen'); }
  });
}
function rxRow() {
  const n = el('li', {},
    el('button', { type: 'button', class: 'freq', title: 'Show on the spectrum' }, ''),
    el('div', {}, el('b'), el('small'), el('div', { class: 'meter' }, el('i'))),
    el('div', {}, el('button', { type: 'button', class: 'tool' }), el('button', { type: 'button', class: 'tool', 'aria-label': 'Edit', title: 'Edit' }, icon('edit'))));
  n.children[0].append(document.createTextNode(''));
  n.children[0].onclick = () => { $('freq').value = mhz(n.rx.freq); $('mode').value = n.rx.mode; if (n.rx.source) select(n.rx.source); };
  n.children[2].children[0].onclick = () => audio.set(n.rx.id, !audio.listening.has(n.rx.id));
  n.children[2].children[1].onclick = () => edit(n.rx);
  return n;
}
function edit(r) {
  const fresh = !r.id || r.temp;
  const groups = [...new Set(state.receivers.map(x => x.group).filter(Boolean))];
  const d = dialog(fresh ? 'New receiver' : 'Edit receiver', [
    field('Frequency (MHz)', { name: 'freq', value: r.freq ? mhz(r.freq) : '', required: true, inputMode: 'decimal' }),
    field('Name', { name: 'name', value: r.temp ? '' : r.name || '', placeholder: 'Tower' }),
    field('Group', { name: 'group', value: r.group || '', list: 'groups' }), el('datalist', { id: 'groups' }, ...groups.map(g => el('option', { value: g }))),
    field('Mode', { tag: 'select', name: 'mode' }),
    field('Squelch (dB above noise)', { name: 'squelch', type: 'number', min: 0, max: 40, value: r.squelch ?? 6 }, '0 keeps it always open.'),
    el('label', { class: 'check' }, el('input', { type: 'checkbox', name: 'text', checked: fresh || r.text }), 'Transcribe, when transcription is on'),
  ], f => api(fresh ? 'POST' : 'PUT', fresh ? '/receivers' : `/receivers/${r.id}`,
    { name: f.name, group: f.group, freq: Math.round(parseFloat(f.freq.replace(',', '.')) * 1e6), mode: f.mode, squelch: +f.squelch, text: f.text === 'on', radio: r.radio }),
  fresh ? null : el('button', { type: 'button', class: 'danger', onclick: async () => { audio.set(r.id, false); await api('DELETE', `/receivers/${r.id}`); d.close(); } }, 'Remove'));
  const sel = d.querySelector('[name=mode]');
  sel.append(...[['am', 'AM (aircraft)'], ['nfm', 'Narrow FM'], ['wfm', 'Wide FM (broadcast)']].map(([v, t]) => el('option', { value: v }, t)));
  sel.value = r.mode || 'am';
}

export function show(on) {
  active = on;
  sock?.close();
  sock = null;
  if (on) { current() ? select(selected) : drawCards(); drawReceivers(); }
}

export function start() {
  on('radios status', () => { if (active) { drawCards(); drawControls(); } });
  on('receivers receiver listening', () => active && drawReceivers());
  pointing();
  $('tune').onsubmit = async e => {
    e.preventDefault();
    const hz = typed();
    if (!hz) return;
    const rx = await listen(hz);
    if (!rx.source) await tune({ enabled: true, freq: hz });
  };
  $('center').onclick = () => { const hz = typed(); if (hz) tune({ freq: hz }); };
  $('mode').onchange = $('squelch').onchange = () => { if (vfo && $('freq').value) listen(typed()); };
  $('add-rx').onclick = () => edit({ freq: vfo ? typed() : 0, mode: $('mode').value, squelch: +$('squelch').value });
}
