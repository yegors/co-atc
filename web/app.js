// co-atc radio panel. Plain ES modules: no framework, no build step.

const $ = id => document.getElementById(id);
const ws = path => `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;
const mhz = (hz, digits = 3) => (hz / 1e6).toFixed(digits);

const state = {
  radios: [], receivers: [], selected: localStorage.radio || '',
  listening: new Set(JSON.parse(localStorage.listening || '[]')),
  vfo: null,        // id of the temporary receiver behind "Listen"
  frame: null,      // latest spectrum
};

// el builds DOM nodes; text is always set as text, never as HTML.
function el(tag, props = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k in n && k !== 'list') n[k] = v;
    else n.setAttribute(k, v);
  }
  n.append(...kids);
  return n;
}

let toastTimer;
function toast(msg) {
  $('toast').textContent = msg;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $('toast').textContent = '', 5000);
}

async function api(method, path, body) {
  const r = await fetch('/api' + path, { method, body: body && JSON.stringify(body) });
  const v = await r.json();
  if (!r.ok) { toast(v.error); throw new Error(v.error); }
  return v;
}

// connect keeps a WebSocket open for as long as the page lives.
function connect(url, handlers) {
  let sock, closed = false, wait = 500;
  const open = () => {
    if (closed) return;
    sock = new WebSocket(url);
    sock.binaryType = 'arraybuffer';
    sock.onopen = () => { wait = 500; handlers.open?.(sock); };
    sock.onmessage = e => handlers.message(e.data);
    sock.onclose = () => { handlers.close?.(); setTimeout(open, wait); wait = Math.min(wait * 2, 8000); };
  };
  open();
  return { send: s => sock.readyState === 1 && sock.send(s), close: () => { closed = true; sock.close(); } };
}

/* ---- live state ---- */

connect(ws('/api/live'), {
  open: () => { $('link').textContent = 'live'; $('link').className = 'ok'; },
  close: () => { $('link').textContent = 'reconnecting'; $('link').className = ''; },
  message: raw => {
    const { type, data } = JSON.parse(raw);
    if (type === 'radios') { state.radios = data; drawRadios(); drawControls(); }
    if (type === 'receivers') { state.receivers = data; drawReceivers(); }
    if (type === 'receiver') {
      const i = state.receivers.findIndex(r => r.id === data.id);
      if (i >= 0) { state.receivers[i] = data; drawReceivers(); }
    }
  },
});

const current = () => state.radios.find(r => r.id === state.selected);

/* ---- radios ---- */

const stateText = r => ({
  off: 'off', missing: 'not connected', starting: 'starting',
  error: r.health.error,
  running: `${(r.health.actual_rate / 1e6).toFixed(2)} MS/s` +
    (r.health.lost_samples ? `, ${r.health.lost_samples} lost` : '') +
    (r.health.missing > 0.001 ? `, USB losing ${(r.health.missing * 100).toFixed(1)}%` : '') +
    (r.health.clipping > 0.001 ? ', overloaded' : ''),
})[r.health.state] + (r.reservation ? `, held by ${r.reservation.who}` : '');

function drawRadios() {
  if (!current() && state.radios.length) select((state.radios.find(r => r.enabled) || state.radios[0]).id);
  sync($('radios'), state.radios, r => r.id, () => {
    const b = el('button', { className: 'radio', type: 'button' }, el('b'), el('span', { className: 'num' }), el('small'));
    b.onclick = () => select(b.dataset.key);
    return b;
  }, (b, r) => {
    b.className = `radio state-${r.health.state}`;
    b.setAttribute('aria-pressed', r.id === state.selected);
    b.children[0].textContent = r.label || r.name;
    b.children[1].textContent = `${mhz(r.freq)} MHz`;
    b.children[2].textContent = stateText(r);
  });
}

// sync reuses existing nodes so that focus and pointer presses survive updates.
function sync(parent, items, key, make, update) {
  const have = new Map([...parent.children].map(n => [n.dataset.key, n]));
  items.forEach((it, i) => {
    const k = String(key(it));
    let n = have.get(k);
    if (!n) { n = make(it); n.dataset.key = k; }
    have.delete(k);
    if (parent.children[i] !== n) parent.insertBefore(n, parent.children[i] || null);
    update(n, it);
  });
  have.forEach(n => n.remove());
}

let scope;
function select(id) {
  state.selected = localStorage.radio = id;
  state.frame = null;
  floor = null;
  $('waterfall').width = 1; // clears it
  scope?.close();
  scope = connect(ws(`/api/radios/${id}/spectrum`), { message: onSpectrum });
  $('controls').dataset.radio = '';
  drawRadios();
  drawControls();
}

const tune = change => api('PATCH', `/radios/${state.selected}`, change);

function drawControls() {
  const r = current(), box = $('controls');
  if (!r) return;
  const notice = { running: '', off: 'This radio is off.', missing: 'This radio is not connected.', starting: 'Starting…', error: r.health.error }[r.health.state];
  $('notice').textContent = notice;
  const shape = `${r.id} ${r.enabled} ${r.caps.rates?.length || 0}`;
  if (box.dataset.radio !== shape) {
    box.dataset.radio = shape;
    box.replaceChildren(el('button', { type: 'button', onclick: () => tune({ enabled: !r.enabled }) }, r.enabled ? 'Turn off' : 'Turn on'));
    if (r.caps.rates) {
      const rate = el('select', { id: 'rate', onchange: e => tune({ rate: +e.target.value }) },
        ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MS/s`)));
      box.append(el('label', {}, 'Span', rate));
      for (const g of r.caps.gains) {
        const out = el('output');
        const input = el('input', { type: 'range', min: g.min, max: g.max, step: g.step, name: g.name });
        input.oninput = () => out.textContent = input.value;
        input.onchange = () => tune({ gains: { [g.name]: +input.value } });
        box.append(el('label', {}, g.name.toUpperCase(), input, out));
      }
    }
    box.append(el('span', { id: 'antenna' }), el('code', { id: 'iqcmd', title: 'Raw samples for other programs' }));
  }
  if ($('rate') && document.activeElement !== $('rate')) $('rate').value = r.rate;
  for (const i of box.querySelectorAll('input[type=range]')) {
    if (document.activeElement !== i) { i.value = r.gains[i.name]; i.nextSibling.textContent = r.gains[i.name]; }
  }
  $('antenna').textContent = r.antenna;
  $('iqcmd').textContent = `curl -sN '${location.origin}/api/iq?radio=${r.id}&format=cs16'`;
}

/* ---- spectrum ---- */

let floor = null;
const palette = Uint32Array.from({ length: 256 }, (_, i) => {
  // Near-black to teal to amber to white.
  const stops = [[5, 8, 10], [12, 48, 58], [38, 128, 122], [255, 180, 84], [255, 246, 226]];
  const x = i / 255 * (stops.length - 1), k = Math.min(Math.floor(x), stops.length - 2), f = x - k;
  const c = stops[k].map((v, j) => Math.round(v + (stops[k + 1][j] - v) * f));
  return 0xff000000 | c[2] << 16 | c[1] << 8 | c[0];
});

function fit(canvas) {
  const w = Math.round(canvas.clientWidth * devicePixelRatio), h = Math.round(canvas.clientHeight * devicePixelRatio);
  if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
  return canvas.getContext('2d');
}

function onSpectrum(buf) {
  const v = new DataView(buf);
  const f = { center: v.getUint32(0, true) * 1000, rate: v.getUint32(4, true), bins: new Uint8Array(buf, 8) };
  state.frame = f;
  const sorted = Uint8Array.from(f.bins).sort(), base = sorted[sorted.length >> 1];
  floor = floor === null ? base : floor + (base - floor) * 0.05;

  // Waterfall: shift down one row and paint the newest at the top.
  const wf = $('waterfall');
  if (wf.width !== f.bins.length) { wf.width = f.bins.length; wf.height = 400; }
  const g = wf.getContext('2d');
  g.drawImage(wf, 0, 1);
  const row = g.createImageData(wf.width, 1), px = new Uint32Array(row.data.buffer);
  for (let i = 0; i < px.length; i++) px[i] = palette[Math.max(0, Math.min(255, (f.bins[i] - floor + 6) * 3))];
  g.putImageData(row, 0, 0);
  requestAnimationFrame(drawScope);
}

const xOf = (hz, f, w) => ((hz - f.center) / f.rate + 0.5) * w;
const hzOf = (x, f, w) => f.center + (x / w - 0.5) * f.rate;

function drawScope() {
  const f = state.frame;
  if (!f) return;
  const c = $('spectrum'), g = fit(c), w = c.width, h = c.height, dpr = devicePixelRatio;
  const y = b => h - (b - floor + 12) / 110 * h; // 55 dB from top to bottom
  g.clearRect(0, 0, w, h);
  g.font = `${11 * dpr}px system-ui`;
  g.fillStyle = '#8a9a9c';
  g.strokeStyle = '#1b2428';
  for (let db = 0; db <= 40; db += 10) {
    const yy = y(floor + db * 2);
    g.beginPath(); g.moveTo(0, yy); g.lineTo(w, yy); g.stroke();
    if (db) g.fillText(`+${db} dB`, 6 * dpr, yy - 3 * dpr);
  }
  g.beginPath();
  for (let i = 0; i < f.bins.length; i++) g.lineTo((i + .5) / f.bins.length * w, y(f.bins[i]));
  g.strokeStyle = '#6fc7bd';
  g.lineWidth = dpr;
  g.stroke();

  const o = $('overlay'), k = fit(o), W = o.width, H = o.height;
  k.clearRect(0, 0, W, H);
  k.font = `${11 * dpr}px system-ui`;
  k.textAlign = 'center';
  const step = [.1, .2, .5, 1, 2, 5].map(v => v * 1e6).find(s => f.rate / s < W / dpr / 80) || 5e6;
  k.fillStyle = '#8a9a9c';
  for (let hz = Math.ceil(hzOf(0, f, W) / step) * step; hz < hzOf(W, f, W); hz += step) {
    const x = xOf(hz, f, W);
    if (x > 24 * dpr && x < W - 24 * dpr) k.fillText(mhz(hz, step < 1e6 ? 1 : 0), x, H * .38 - 5 * dpr);
  }
  for (const r of state.receivers) {
    if (r.source !== state.selected && r.source) continue;
    const x = xOf(r.freq, f, W);
    if (x < 0 || x > W) continue;
    k.fillStyle = r.temp ? '#ffb454' : r.open ? '#7fe0a3' : '#53656a';
    k.fillRect(x - dpr / 2, 0, dpr, r.temp || r.open ? H : H * .38);
    if (r.temp || r.open) k.fillText(r.temp ? mhz(r.freq) : r.name, Math.max(40 * dpr, Math.min(W - 40 * dpr, x)), 13 * dpr);
  }
}

/* Click to listen, drag to move the radio. */
{
  const view = $('view');
  let down = null;
  const at = e => { const b = view.getBoundingClientRect(); return hzOf(e.clientX - b.left, state.frame, b.width); };
  view.onpointerdown = e => { if (state.frame) { down = { x: e.clientX, center: state.frame.center }; view.setPointerCapture(e.pointerId); } };
  view.onpointermove = e => {
    if (!state.frame) return;
    if (!down) $('cursor').textContent = `${mhz(at(e))} MHz`;
    else $('cursor').textContent = `center ${mhz(dragged(e))} MHz`;
  };
  const dragged = e => Math.round((down.center - (e.clientX - down.x) / view.clientWidth * state.frame.rate) / 1e5) * 1e5;
  view.onpointerup = e => {
    if (!down) return;
    if (Math.abs(e.clientX - down.x) > 6) tune({ freq: dragged(e) });
    else {
      // Snap to a nearby receiver, else to the channel raster of the band.
      const hz = at(e), near = state.receivers.filter(r => !r.temp && Math.abs(r.freq - hz) < state.frame.rate / 250)
        .sort((a, b) => Math.abs(a.freq - hz) - Math.abs(b.freq - hz))[0];
      const raster = hz > 108e6 && hz < 137e6 ? 25e3 : 12.5e3;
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
  let rx;
  if (state.vfo && state.receivers.some(r => r.id === state.vfo)) rx = await api('PUT', `/receivers/${state.vfo}`, body);
  else rx = await api('POST', '/receivers', body);
  state.vfo = rx.id;
  $('save').disabled = false;
  audio.start();
  setListening(rx.id, true);
  return rx;
}

const typed = () => {
  const v = parseFloat($('freq').value.replace(',', '.'));
  if (!(v > 0)) { toast('Type a frequency in MHz, for example 118.35'); return null; }
  return Math.round(v * 1e6);
};

$('tune').onsubmit = async e => {
  e.preventDefault();
  const hz = typed();
  if (!hz) return;
  const rx = await listen(hz);
  if (!rx.source) await tune({ enabled: true, freq: hz });
};
$('center').onclick = () => { const hz = typed(); if (hz) tune({ freq: hz }); };
$('mode').onchange = $('squelch').onchange = () => { if (state.vfo && $('freq').value) listen(typed()); };
$('save').onclick = async () => {
  const hz = typed(), name = hz && prompt('Name for this receiver', mhz(hz));
  if (!name) return;
  const group = prompt('Group', 'Other') || 'Other';
  await api('POST', '/receivers', { name, group, freq: hz, mode: $('mode').value, squelch: +$('squelch').value });
};

/* ---- receivers ---- */

const ago = t => {
  if (!t) return '';
  const s = (Date.now() - new Date(t)) / 1000;
  return s < 5 ? 'now' : s < 60 ? `${Math.round(s)} s ago` : s < 3600 ? `${Math.round(s / 60)} min ago` : `${Math.round(s / 3600)} h ago`;
};

function drawReceivers() {
  const rows = [];
  const groups = Map.groupBy(state.receivers, r => r.temp ? 'Tuned now' : r.group || 'Other');
  for (const [name, list] of [...groups].sort((a, b) => (b[0] === 'Tuned now') - (a[0] === 'Tuned now'))) {
    rows.push({ key: 'g' + name, group: name, list });
    list.sort((a, b) => a.freq - b.freq).forEach(r => rows.push({ key: r.id, rx: r }));
  }
  sync($('receivers'), rows, r => r.key, row => row.group ? groupNode() : rxNode(), (n, row) => {
    if (row.group) {
      n.list = row.list;
      n.children[0].textContent = row.group;
      const on = row.list.every(r => state.listening.has(r.id));
      n.children[1].setAttribute('aria-pressed', on);
      n.children[1].textContent = on ? 'Listening' : 'Listen to all';
      return;
    }
    const r = row.rx, snr = r.source ? Math.max(0, r.signal - r.noise) : 0;
    n.rx = r;
    n.className = `rx ${r.open ? 'open' : ''} ${r.source ? '' : 'off'}`;
    n.children[0].textContent = mhz(r.freq);
    n.children[1].replaceChildren(r.name + ' ', el('small', {}, r.source ? (r.open ? `${snr.toFixed(0)} dB` : ago(r.last_heard)) : 'no radio on this frequency'));
    const on = state.listening.has(r.id);
    n.children[2].children[0].setAttribute('aria-pressed', on);
    n.children[3].firstChild.style.width = `${Math.min(100, snr / 40 * 100)}%`;
  });
}

function groupNode() {
  const n = el('div', { className: 'group' }, el('h2'), el('button', { type: 'button' }));
  n.children[1].onclick = () => {
    audio.start();
    const on = !n.list.every(r => state.listening.has(r.id));
    n.list.forEach(r => setListening(r.id, on));
  };
  return n;
}

function rxNode() {
  const n = el('div', {},
    el('button', { className: 'num', type: 'button', title: 'Show on the spectrum' }), el('span', { className: 'name' }),
    el('span', { className: 'acts' }, el('button', { type: 'button' }, 'Listen'), el('button', { type: 'button', ariaLabel: 'Remove', title: 'Remove' }, '×')),
    el('div', { className: 'meter' }, el('i')));
  n.children[0].onclick = () => { $('freq').value = mhz(n.rx.freq); $('mode').value = n.rx.mode; if (n.rx.source) select(n.rx.source); };
  n.children[2].children[0].onclick = () => { audio.start(); setListening(n.rx.id, !state.listening.has(n.rx.id)); };
  n.children[2].children[1].onclick = () => {
    if (n.rx.temp || confirm(`Remove ${n.rx.name} (${mhz(n.rx.freq)} MHz)?`)) { setListening(n.rx.id, false); api('DELETE', `/receivers/${n.rx.id}`); }
  };
  return n;
}

function setListening(id, on) {
  on ? state.listening.add(id) : state.listening.delete(id);
  localStorage.listening = JSON.stringify([...state.listening]);
  audio.update();
  drawReceivers();
}

/* ---- audio ----
   Each receiver has its own playhead. Frames are scheduled back to back a
   short time ahead; if they arrive late the playhead jumps to live again,
   so delay can never build up. AudioWorklet would need HTTPS. */
const audio = {
  lead: 0.08,
  start() {
    if (this.ctx) { this.ctx.resume(); return; }
    this.ctx = new AudioContext({ latencyHint: 'interactive' });
    this.gain = this.ctx.createGain();
    this.gain.gain.value = +$('volume').value;
    this.gain.connect(this.ctx.destination);
    this.heads = new Map();
    this.sock = connect(ws('/api/audio'), { open: () => this.update(), message: b => this.play(b) });
  },
  update() { this.sock?.send(JSON.stringify({ listen: [...state.listening] })); },
  play(buf) {
    const id = new DataView(buf).getUint32(0, true), pcm = new Int16Array(buf, 4);
    const b = this.ctx.createBuffer(1, pcm.length, 16000), d = b.getChannelData(0);
    for (let i = 0; i < d.length; i++) d[i] = pcm[i] / 32768;
    const now = this.ctx.currentTime;
    let at = this.heads.get(id) || 0;
    if (at < now + 0.005 || at > now + 0.5) at = now + this.lead;
    const s = this.ctx.createBufferSource();
    s.buffer = b;
    s.connect(this.gain);
    s.start(at);
    this.heads.set(id, at + b.duration);
  },
};
$('volume').oninput = e => { if (audio.gain) audio.gain.gain.value = +e.target.value; };
// Browsers only allow sound after a click, so resume listening on the first one.
addEventListener('pointerdown', () => { if (state.listening.size) audio.start(); }, { once: true });
