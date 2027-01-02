// The spectrum and waterfall of one radio, and the close-up of the tuned
// channel. Drawing only: what to do with a click is decided in receiver.js.
import { connect, wsURL, mhz, level, soon } from './util.js';

const MONO = '"B612 Mono", ui-monospace, monospace';
export const palettes = {
  night: [[5, 9, 12], [10, 38, 58], [18, 100, 112], [98, 184, 104], [250, 208, 80], [255, 250, 235]],
  phosphor: [[3, 8, 6], [6, 40, 24], [20, 110, 62], [79, 224, 138], [216, 255, 228]],
  thermal: [[4, 4, 10], [50, 12, 84], [152, 38, 96], [238, 104, 40], [255, 214, 92], [255, 255, 240]],
  grey: [[5, 7, 8], [96, 104, 106], [250, 252, 252]],
};
const lut = name => Uint32Array.from({ length: 256 }, (_, i) => {
  const s = palettes[name] || palettes.night, x = i / 255 * (s.length - 1), k = Math.min(Math.floor(x), s.length - 2), f = x - k;
  const c = s[k].map((v, j) => Math.round(v + (s[k + 1][j] - v) * f));
  return (0xff000000 | c[2] << 16 | c[1] << 8 | c[0]) >>> 0;
});

// Band plan: low MHz, high MHz, name, kind.
export const bands = [
  [.19, .535, 'NDB', 'nav'], [.535, 1.705, 'AM BC', 'cast'], [2.85, 22, 'HF AERO', 'air'], [26.96, 27.41, 'CB', 'other'], [28, 29.7, '10 m HAM', 'ham'], [50, 54, '6 m HAM', 'ham'],
  [87.5, 108, 'FM BROADCAST', 'cast'], [108, 112, 'ILS LOC / VOR', 'nav'], [112, 117.975, 'VOR', 'nav'], [117.975, 136.6, 'VHF AIRBAND', 'air'], [136.6, 137, 'VDL2', 'data'], [137, 138, 'WX SAT', 'other'], [144, 148, '2 m HAM', 'ham'],
  [156, 162.025, 'MARINE VHF', 'other'], [162.4, 162.55, 'WX RADIO', 'cast'], [174, 216, 'VHF TV', 'cast'], [225, 328.6, 'MIL UHF AIR', 'air'], [328.6, 335.4, 'ILS GS', 'nav'], [335.4, 399.9, 'MIL UHF AIR', 'air'], [406, 406.1, 'ELT 406', 'nav'],
  [420, 450, '70 cm HAM', 'ham'], [462.55, 467.725, 'FRS / GMRS', 'other'], [470, 608, 'UHF TV', 'cast'], [617, 894, 'CELLULAR', 'other'], [902, 928, 'ISM 900', 'other'],
  [960, 977, 'DME / TACAN', 'nav'], [977, 979, 'UAT 978', 'data'], [979, 1029, 'DME / TACAN', 'nav'], [1029, 1031, 'SSR 1030', 'nav'], [1031, 1087, 'DME / TACAN', 'nav'], [1087, 1093, '1090ES', 'data'], [1093, 1164, 'DME / TACAN', 'nav'], [1164, 1300, 'GNSS L5 / L2', 'nav'],
  [1525, 1559, 'INMARSAT', 'data'], [1559, 1610, 'GNSS L1', 'nav'], [1616, 1626.5, 'IRIDIUM', 'data'], [1710, 2155, 'CELLULAR', 'other'], [2400, 2483.5, 'ISM 2.4', 'other'], [2700, 2900, 'ASR RADAR', 'nav'], [4200, 4400, 'RAD ALT', 'nav'], [5030, 5091, 'MLS', 'nav'], [5725, 5875, 'ISM 5.8', 'other'],
];
export const bandColor = { air: '#4fe08a', data: '#5fe3f5', nav: '#6fa8d8', cast: '#ffb02e', ham: '#b394ff', other: '#8c999b' };
export const bandAt = hz => bands.find(b => hz >= b[0] * 1e6 && hz < b[1] * 1e6)?.[2] || '';

export function fit(c) {
  const d = devicePixelRatio, w = c.clientWidth, h = c.clientHeight;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext('2d');
  g.setTransform(d, 0, 0, d, 0, 0);
  return [g, w, h];
}
const LEFT = 44, AXIS = 24, ROWS = 720;
const nice = (span, room) => { for (let s = 100; ; s *= 10) for (const k of [1, 2, 2.5, 5]) if (span / (s * k) <= room) return s * k; };
const digits = step => { let d = 0; while (d < 6 && Math.abs(step / 1e6 * 10 ** d - Math.round(step / 1e6 * 10 ** d)) > 1e-6) d++; return d; };

export class Scope {
  // o: marks() → channels, vfo() → { freq, low, high, squelch }, opts
  constructor(canvas, overview, o) {
    Object.assign(this, { canvas, overview, o, opts: o.opts, frame: null, split: .4 });
    this.setPalette();
    this.wide = canvas.clientWidth;
    new ResizeObserver(() => { this.wide = canvas.clientWidth; this.dirty = true; }).observe(canvas);
  }
  // Setting dirty draws once, with the next picture of the screen, if the scope is seen.
  set dirty(v) {
    if (!v || this.asked || !this.wide) return;
    this.asked = true;
    (this.drag || this.pointer ? requestAnimationFrame : soon)(() => { this.asked = false; if (this.wide) this.draw(); });
  }
  setPalette() { this.colors = lut(this.opts().palette); this.dirty = true; }
  open(id, view) {
    this.close();
    Object.assign(this, { frame: null, smooth: null, peak: null, floor: null, view: view || null, fall: null, dirty: true });
    this.sock = connect(wsURL(`/api/radios/${id}/spectrum`), { open: () => this.ask(), message: b => this.take(b) });
  }
  close() { this.sock?.close(); this.sock = null; }
  // late is for how many seconds nothing has come from the radio.
  get late() { const s = this.frame ? (performance.now() - this.at) / 1000 : 0; return s > 1.5 ? s : 0; }
  ask() { const v = this.view; this.sock?.send(JSON.stringify(v ? { lo: v[0], hi: v[1] } : { lo: 0, hi: 0 })); }

  /* ---- view ---- */

  get window() { const f = this.frame; return f ? [f.center - f.rate / 2, f.center + f.rate / 2] : [0, 1]; }
  get range() { return this.view || this.window; }
  get plot() { return this.wide - LEFT; }
  x(hz) { const [a, b] = this.range; return LEFT + (hz - a) / (b - a) * this.plot; }
  hz(x) { const [a, b] = this.range; return a + (x - LEFT) / this.plot * (b - a); }
  // setView shows a part of the window; null shows all of it.
  setView(lo, hi) {
    const [a, b] = this.window, span = Math.min(b - a, Math.max(12e3, hi - lo));
    if (!this.frame) return;
    if (span >= (b - a) * .999) this.view = null;
    else { const at = Math.max(a, Math.min(b - span, (lo + hi) / 2 - span / 2)); this.view = [at, at + span]; }
    this.dirty = true;
    clearTimeout(this.later);
    this.later = setTimeout(() => this.ask(), 40);
    this.o.viewed(this.view);
  }
  zoom(factor, x = LEFT + this.plot / 2) { const [a, b] = this.range, at = this.hz(x); this.setView(at - (at - a) * factor, at + (b - at) * factor); }
  show(hz, span) { const [a, b] = this.range, s = span || b - a; if (span || hz < a + s * .04 || hz > b - s * .04) this.setView(hz - s / 2, hz + s / 2); }

  /* ---- data ---- */

  take(buf) {
    const v = new DataView(buf), n = v.getUint32(32, true), f = { lo: v.getFloat64(0, true), hi: v.getFloat64(8, true), center: v.getFloat64(16, true), rate: v.getFloat64(24, true), bins: new Uint8Array(buf, 36, n), all: new Uint8Array(buf, 36 + n, 512) };
    const old = this.frame, o = this.opts();
    this.frame = f; this.at = performance.now();
    if (old && (old.center !== f.center || old.rate !== f.rate)) { this.view = null; this.o.viewed(null); this.ask(); }
    if (!old || old.lo !== f.lo || old.hi !== f.hi || old.bins.length !== n) { this.smooth = this.peak = null; this.remap(f); }
    if (this.smooth) { const k = 1 / o.average; for (let i = 0; i < n; i++) this.smooth[i] += (f.bins[i] - this.smooth[i]) * k; } else this.smooth = Float32Array.from(f.bins);
    if (o.peak) { this.peak ||= Float32Array.from(f.bins); for (let i = 0; i < n; i++) if (f.bins[i] > this.peak[i]) this.peak[i] = f.bins[i]; } else this.peak = null;
    // The floor is the level most of the window lies at.
    const base = level(f.bins, Math.floor(n * .35)) / 2 - 140;
    this.floor = this.floor === null || this.floor === undefined ? base : this.floor + (base - this.floor) * .06;
    this.addRow(f);
    this.o.fresh?.(f);
    this.dirty = true;
  }
  get levels() { const o = this.opts(); return o.auto ? [(this.floor ?? -100) - 8, (this.floor ?? -100) - 8 + o.span] : [o.bottom, o.bottom + o.span]; }

  // The waterfall is a ring of rows, newest at `head`, in the frequencies of
  // the last frame. When the view changes the old rows are stretched to fit.
  remap(f) {
    const old = this.fall, c = document.createElement('canvas');
    c.width = f.bins.length; c.height = ROWS;
    const g = c.getContext('2d');
    g.imageSmoothingEnabled = false;
    if (old) {
      const sx = (f.lo - old.lo) / (old.hi - old.lo) * old.c.width, sw = (f.hi - f.lo) / (old.hi - old.lo) * old.c.width, a = ROWS - old.head;
      g.drawImage(old.c, sx, old.head, sw, a, 0, 0, c.width, a);
      if (old.head) g.drawImage(old.c, sx, 0, sw, old.head, 0, a, c.width, old.head);
    }
    this.fall = { c, g, lo: f.lo, hi: f.hi, head: 0, times: old ? old.times.map((_, i) => old.times[(old.head + i) % ROWS]) : new Array(ROWS).fill(0), row: g.createImageData(c.width, 1), sum: null, n: 0 };
  }
  addRow(f) {
    const w = this.fall, o = this.opts();
    w.sum ||= new Uint8Array(f.bins.length);
    for (let i = 0; i < f.bins.length; i++) if (f.bins[i] > w.sum[i]) w.sum[i] = f.bins[i];
    if (++w.n < o.slow) return;
    const [lo, hi] = this.levels, px = new Uint32Array(w.row.data.buffer), k = 255 / (hi - lo);
    for (let i = 0; i < px.length; i++) px[i] = this.colors[Math.max(0, Math.min(255, Math.round((w.sum[i] / 2 - 140 - lo - 4) * k * 1.15)))];
    w.head = (w.head + ROWS - 1) % ROWS;
    w.g.putImageData(w.row, 0, w.head);
    w.times[w.head] = Date.now();
    w.sum = null; w.n = 0;
  }

  /* ---- drawing ---- */

  draw() {
    const [g, w, h] = fit(this.canvas), f = this.frame, [lo, hi] = this.range, [bot, top] = this.levels;
    const sh = Math.round((h - AXIS) * this.split), fy = sh + AXIS, y = db => sh - (db - bot) / (top - bot) * sh;
    this.sh = sh; this.fy = fy; this.known = this.o.marks();
    g.fillStyle = '#04080a'; g.fillRect(0, 0, w, h);
    if (!f) return;
    const step = nice(hi - lo, this.plot / 84), first = Math.ceil(lo / step) * step, v = this.o.vfo();
    g.save();
    g.beginPath(); g.rect(LEFT, 0, w - LEFT, h); g.clip();
    g.strokeStyle = '#121d21'; g.lineWidth = 1; g.beginPath();
    for (let k = first; k < hi; k += step) { const x = Math.round(this.x(k)) + .5; g.moveTo(x, 0); g.lineTo(x, sh); }
    g.stroke();
    // spectrum: the highest bin of each pixel, so that no carrier is missed
    const line = data => {
      const p = [], n = data.length, bin = (f.hi - f.lo) / n;
      for (let x = LEFT; x < w; x++) {
        const a = Math.floor((this.hz(x) - f.lo) / bin), b = Math.max(a + 1, Math.floor((this.hz(x + 1) - f.lo) / bin));
        let m = -1;
        for (let i = Math.max(0, a); i < Math.min(n, b); i++) if (data[i] > m) m = data[i];
        if (m >= 0) p.push([x + .5, y(m / 2 - 140)]);
      }
      return p;
    };
    if (this.peak) { g.beginPath(); for (const [x, yy] of line(this.peak)) g.lineTo(x, yy); g.strokeStyle = 'rgba(255,176,46,.65)'; g.stroke(); }
    const pts = line(this.smooth);
    if (pts.length) {
      g.beginPath(); for (const [x, yy] of pts) g.lineTo(x, yy);
      g.strokeStyle = '#7df0ad'; g.lineWidth = 1.2; g.stroke();
      g.lineTo(pts[pts.length - 1][0], sh); g.lineTo(pts[0][0], sh);
      const fill = g.createLinearGradient(0, 0, 0, sh); fill.addColorStop(0, 'rgba(79,224,138,.42)'); fill.addColorStop(1, 'rgba(79,224,138,.04)');
      g.fillStyle = fill; g.fill();
    }
    // waterfall
    const q = this.fall, dw = (q.hi - q.lo) / (hi - lo) * this.plot, dx = this.x(q.lo), a = ROWS - q.head;
    g.imageSmoothingEnabled = false;
    g.drawImage(q.c, 0, q.head, q.c.width, a, dx, fy, dw, a);
    if (q.head) g.drawImage(q.c, 0, 0, q.c.width, q.head, dx, fy + a, dw, q.head);
    // the edges of the window, where filters weaken what arrives
    const use = this.o.usable(), edge = f.rate / 2 * use;
    g.fillStyle = 'rgba(4,8,10,.25)';
    if (this.x(f.center - edge) > LEFT) g.fillRect(LEFT, 0, this.x(f.center - edge) - LEFT, h);
    if (this.x(f.center + edge) < w) g.fillRect(this.x(f.center + edge), 0, w, h);
    // axis with band plan
    g.fillStyle = '#0c1417'; g.fillRect(LEFT, sh, w, AXIS);
    for (const [b1, b2, , kind] of bands) { const x1 = Math.max(LEFT, this.x(b1 * 1e6)), x2 = Math.min(w, this.x(b2 * 1e6)); if (x2 > x1) { g.fillStyle = bandColor[kind]; g.globalAlpha = .75; g.fillRect(x1, sh, x2 - x1, 2); g.globalAlpha = 1; } }
    g.font = `10.5px ${MONO}`; g.textAlign = 'center'; g.fillStyle = '#b5c5c3';
    for (let k = first; k < hi; k += step) { const x = this.x(k); if (x > LEFT + 26 && x < w - 26) g.fillText(mhz(k, digits(step)), x, sh + 16); }
    this.marks(g, w, sh);
    if (v) this.passband(g, h, sh, v);
    if (this.pointer && !this.drag) {
      const x = this.pointer[0];
      g.strokeStyle = 'rgba(233,241,239,.35)'; g.beginPath(); g.moveTo(x + .5, 0); g.lineTo(x + .5, h); g.stroke();
      const words = mhz(this.o.snap(this.hz(x)), 4), tw = words.length * 6.6 + 10, tx = Math.min(w - tw - 2, Math.max(LEFT + 2, x + 8));
      g.fillStyle = 'rgba(4,8,10,.9)'; g.fillRect(tx, this.pointer[1] - 22, tw, 16); g.fillStyle = '#e9f1ef'; g.textAlign = 'left'; g.fillText(words, tx + 5, this.pointer[1] - 10);
    }
    if (this.late) { g.fillStyle = 'rgba(4,8,10,.7)'; g.fillRect(LEFT, 0, w, h); } // what is seen is old
    g.restore();
    // level scale
    g.fillStyle = '#0c1417'; g.fillRect(0, 0, LEFT, h);
    g.font = `10px ${MONO}`; g.textAlign = 'right'; g.fillStyle = '#7f9392';
    const ds = top - bot > 70 ? 20 : 10;
    for (let d = Math.ceil(bot / ds) * ds; d < top; d += ds) { const yy = Math.round(y(d)) + .5; if (yy > 8 && yy < sh - 3) { g.fillText(String(d), LEFT - 8, yy + 3); g.fillRect(LEFT - 4, yy, 4, 1); } }
    g.fillText('dBFS', LEFT - 6, sh + 16);
    let last = 0;
    for (let i = 0; i < Math.min(ROWS, h - fy); i++) { // every ten seconds
      const t = q.times[(q.head + i) % ROWS];
      if (!t) break;
      const s = Math.floor(t / 10000);
      if (last && s !== last && i > 12) { g.fillText(new Date((s + 1) * 10000).toISOString().slice(14, 19), LEFT - 6, fy + i + 3); g.fillRect(LEFT - 4, fy + i, 4, 1); }
      last = s;
    }
    if (this.levels[0] !== undefined) this.drawOverview();
  }
  marks(g, w, sh) {
    this.spots = [];
    let row = [-99, -99, -99];
    g.textAlign = 'left'; g.font = `10px ${MONO}`;
    for (const m of this.known) {
      const x = this.x(m.freq);
      if (x < LEFT - 2 || x > w) continue;
      g.strokeStyle = g.fillStyle = m.open ? '#7df0ad' : m.color || 'rgba(140,170,168,.8)';
      g.globalAlpha = m.open ? 1 : .55; g.lineWidth = 1;
      g.setLineDash(m.open ? [] : [2, 3]); g.beginPath(); g.moveTo(Math.round(x) + .5, m.name ? 14 : sh - 7); g.lineTo(Math.round(x) + .5, sh); g.stroke(); g.setLineDash([]);
      this.spots.push([x, m.freq]);
      if (!m.name) { g.globalAlpha = 1; continue; }
      const tw = m.name.length * 6.1 + 8, r = row.findIndex(v => x > v);
      if (r >= 0) {
        g.globalAlpha = 1;
        g.fillStyle = m.open ? '#4fe08a' : 'rgba(20,32,36,.92)'; g.fillRect(x, 2 + r * 15, tw, 13);
        g.fillStyle = m.open ? '#04140b' : '#a9bbb8'; g.fillText(m.name, x + 4, 12 + r * 15);
        row[r] = x + tw + 3;
      }
      g.globalAlpha = 1;
    }
  }
  passband(g, h, sh, v) {
    const x = this.x(v.freq), a = this.x(v.freq + v.low), b = this.x(v.freq + v.high);
    this.edges = [a, b, x];
    g.fillStyle = 'rgba(255,208,66,.14)'; g.fillRect(a, 0, Math.max(1, b - a), h);
    g.fillStyle = 'rgba(255,208,66,.5)';
    if (b - a > 8) { g.fillRect(a, 0, 1, h); g.fillRect(b, 0, 1, h); }
    g.fillStyle = '#ffd042'; g.fillRect(Math.round(x), 0, 1, h);
    g.beginPath(); g.moveTo(x - 5, sh); g.lineTo(x + 6, sh); g.lineTo(x + .5, sh + 7); g.fill();
  }
  // overview is the whole window, with the part that is shown.
  drawOverview() {
    const [g, w, h] = fit(this.overview), f = this.frame, [a, b] = this.window, [bot, top] = this.levels, X = hz => (hz - a) / (b - a) * w;
    g.fillStyle = '#04080a'; g.fillRect(0, 0, w, h);
    g.fillStyle = '#2f7a55';
    for (let x = 0; x < w; x++) { let m = 0; for (let i = Math.floor(x / w * 512); i <= Math.min(511, (x + 1) / w * 512); i++) m = Math.max(m, f.all[i]); const k = Math.max(1, (m / 2 - 140 - bot) / (top - bot) * h); g.fillRect(x, h - k, 1, k); }
    for (const m of this.known) { g.fillStyle = m.open ? '#7df0ad' : 'rgba(140,170,168,.6)'; g.fillRect(X(m.freq), 0, 1, m.open ? h : 5); }
    const v = this.o.vfo();
    if (v) { g.fillStyle = '#ffd042'; g.fillRect(X(v.freq), 0, 1.5, h); }
    if (this.view) { g.fillStyle = 'rgba(4,8,10,.62)'; g.fillRect(0, 0, X(this.view[0]), h); g.fillRect(X(this.view[1]), 0, w, h); g.strokeStyle = '#e9f1ef'; g.lineWidth = 1; g.strokeRect(X(this.view[0]) + .5, .5, X(this.view[1]) - X(this.view[0]) - 1, h - 1); }
  }
  where(x, y) {
    if (x < LEFT) return 'levels';
    if (y > this.sh && y < this.fy) return Math.abs(y - this.fy) < 4 ? 'split' : 'axis';
    const e = this.edges;
    if (e && e[1] - e[0] > 14) { if (Math.abs(x - e[0]) < 5) return 'low'; if (Math.abs(x - e[1]) < 5) return 'high'; }
    return 'plot';
  }
}

/* ---- the channel, close up ---- */

// Fourier transform in place, for power-of-two lengths.
function fft(re, im) {
  const n = re.length;
  for (let i = 1, j = 0; i < n; i++) { let b = n >> 1; for (; j & b; b >>= 1) j ^= b; j ^= b; if (i < j) { [re[i], re[j]] = [re[j], re[i]]; [im[i], im[j]] = [im[j], im[i]]; } }
  for (let len = 2; len <= n; len <<= 1) {
    const ang = -2 * Math.PI / len, half = len >> 1;
    for (let k = 0; k < half; k++) {
      const c = Math.cos(ang * k), s = Math.sin(ang * k);
      for (let i = k; i < n; i += len) { const j = i + half, xr = re[j] * c - im[j] * s, xi = re[j] * s + im[j] * c; re[j] = re[i] - xr; im[j] = im[i] - xi; re[i] += xr; im[i] += xi; }
    }
  }
}

// Channel reads raw samples around the tuned frequency and shows them at a
// resolution the wide spectrum cannot give.
export class Channel {
  constructor(canvas, vfo) { this.canvas = canvas; this.vfo = vfo; this.n = 1024; this.win = Float32Array.from({ length: this.n }, (_, i) => .42 - .5 * Math.cos(2 * Math.PI * i / (this.n - 1)) + .08 * Math.cos(4 * Math.PI * i / (this.n - 1))); }
  tune(radio, freq, rate) {
    const key = `${radio} ${freq} ${rate}`;
    if (key === this.key) return;
    this.stop(); this.key = key;
    this.timer = setTimeout(() => this.read(radio, freq, rate), 250);
  }
  stop() { clearTimeout(this.timer); this.abort?.abort(); this.abort = null; this.key = ''; this.avg = null; this.floor = undefined; const [g, w, h] = fit(this.canvas); g.clearRect(0, 0, w, h); }
  async read(radio, freq, rate) {
    const stop = this.abort = new AbortController();
    try {
      const r = await fetch(`/api/iq?radio=${encodeURIComponent(radio)}&freq=${freq}&rate=${rate}&format=cs16`, { signal: stop.signal });
      if (!r.ok) return;
      const rd = r.body.getReader(), need = this.n * 4, hop = Math.max(need, rate / 20 * 4 & ~3);
      let buf = new Uint8Array(0);
      for (;;) {
        const { value, done } = await rd.read();
        if (done) return;
        const j = new Uint8Array(buf.length + value.length); j.set(buf); j.set(value, buf.length); buf = j;
        while (buf.length >= hop) { this.show(new Int16Array(buf.slice(0, need).buffer), rate); buf = buf.slice(hop); }
      }
    } catch { /* closed */ }
  }
  show(iq, rate) {
    const n = this.n, re = new Float32Array(n), im = new Float32Array(n);
    for (let i = 0; i < n; i++) { re[i] = iq[2 * i] / 32768 * this.win[i]; im[i] = iq[2 * i + 1] / 32768 * this.win[i]; }
    fft(re, im);
    const db = new Float32Array(n);
    for (let i = 0; i < n; i++) { const k = (i + n / 2) % n; db[i] = 10 * Math.log10((re[k] ** 2 + im[k] ** 2) / (n * .42) ** 2 + 1e-14); }
    if (this.avg) for (let i = 0; i < n; i++) this.avg[i] += (db[i] - this.avg[i]) * .3; else this.avg = db;
    const base = Float32Array.from(this.avg).sort()[n >> 2];
    this.floor = this.floor === undefined || Math.abs(base - this.floor) > 25 ? base : this.floor + (base - this.floor) * .1;
    this.draw(rate);
  }
  draw(rate) {
    const [g, w, h] = fit(this.canvas), v = this.vfo(), n = this.n, bot = this.floor - 6, X = hz => (hz / rate + .5) * w;
    if (!w || !v) return;
    g.fillStyle = '#04080a'; g.fillRect(0, 0, w, h);
    g.fillStyle = 'rgba(255,208,66,.13)'; g.fillRect(X(v.low), 0, X(v.high) - X(v.low), h - 14);
    g.font = `9px ${MONO}`; g.fillStyle = '#7f9392'; g.textAlign = 'center';
    const st = nice(rate, w < 240 ? 3 : 6);
    for (let k = -Math.floor(rate / 2 / st) * st; k <= rate / 2; k += st) { const x = X(k); g.fillStyle = '#132024'; g.fillRect(x, 0, 1, h - 14); g.fillStyle = '#7f9392'; if (x > 14 && x < w - 14) g.fillText(k ? `${k > 0 ? '+' : '−'}${Math.abs(k / 1e3)}k` : '0', x, h - 3); }
    g.beginPath();
    for (let i = 0; i < n; i++) g.lineTo((i + .5) / n * w, Math.min(h - 15, (h - 14) * (1 - (this.avg[i] - bot) / 62)));
    g.strokeStyle = '#7df0ad'; g.lineWidth = 1.1; g.stroke();
    g.fillStyle = '#ffd042'; g.fillRect(w / 2, 0, 1, h - 14);
  }
}

// Meter reads what the radio receives at the dial, measured on the server by
// the code that also opens the squelch.
export class Meter {
  tune(radio, d) {
    const key = [radio, d.freq, d.mode, d.width, d.squelch].join();
    if (key === this.key) return;
    this.stop(); this.key = key;
    this.timer = setTimeout(() => { this.sock = connect(wsURL(`/api/decode?kind=level&radio=${encodeURIComponent(radio)}&freq=${d.freq}&mode=${d.mode}&width=${d.width || 0}&squelch=${d.squelch}`), { message: b => { const m = JSON.parse(b); if (!m.error) { this.last = m; this.at = performance.now(); } } }); }, 120);
  }
  stop() { clearTimeout(this.timer); this.sock?.close(); this.sock = this.last = null; this.key = ''; }
  get now() { return this.last && performance.now() - this.at < 700 ? this.last : null; }
}

// sound draws the spectrum of what is heard.
export function sound(canvas, analyser) {
  const [g, w, h] = fit(canvas);
  g.fillStyle = '#04080a'; g.fillRect(0, 0, w, h);
  g.font = `9px ${MONO}`; g.textAlign = 'center';
  const top = 8000, lo = 80, X = hz => Math.log(hz / lo) / Math.log(top / lo) * w;
  for (const k of [100, 300, 1000, 3000]) { g.fillStyle = '#132024'; g.fillRect(X(k), 0, 1, h - 14); g.fillStyle = '#7f9392'; g.fillText(k < 1000 ? String(k) : `${k / 1000}k`, Math.max(12, X(k)), h - 3); }
  if (!analyser) return;
  const d = new Float32Array(analyser.frequencyBinCount), hz = analyser.context.sampleRate / 2 / d.length;
  analyser.getFloatFrequencyData(d);
  g.beginPath(); g.moveTo(0, h - 14);
  for (let x = 0; x < w; x += 2) { const f = lo * (top / lo) ** (x / w), i = Math.round(f / hz); g.lineTo(x, (h - 14) * Math.min(1, Math.max(0, (-25 - (d[i] === -Infinity ? -120 : d[i])) / 75))); }
  g.lineTo(w, h - 14); g.fillStyle = 'rgba(95,227,245,.22)'; g.fill(); g.strokeStyle = '#5fe3f5'; g.stroke();
}
export { LEFT };
