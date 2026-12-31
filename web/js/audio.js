// Live sound of any number of receivers, each with its own volume, and replay
// and recording of what was heard.
import { connect, wsURL, store, toast, el } from './util.js';
import { emit } from './live.js';

const LEAD = 0.08; // seconds between arrival and playing

export const audio = {
  listening: new Set(store('listening') || []),
  volume: store('volume') ?? 0.8,
  levels: store('levels') || {}, // volume of single receivers, 1 = normal
  muted: false, // the master switch, keeps what is monitored
  solo: null,
  clip: null, // id of the transmission being replayed
  taping: null, // { id, parts, rate, since }
  heard: new Map(), // receiver → loudness of the last frame, for meters

  start() {
    if (this.ctx) { this.ctx.resume(); return; }
    this.ctx = new AudioContext({ latencyHint: 'interactive' });
    this.gain = this.ctx.createGain();
    this.gain.gain.value = this.muted ? 0 : this.volume;
    // A gentle limiter: several people may speak at once.
    const lim = this.ctx.createDynamicsCompressor();
    Object.assign(lim.threshold, { value: -8 }); lim.knee.value = 6; lim.ratio.value = 8; lim.attack.value = .003; lim.release.value = .15;
    this.out = this.ctx.createAnalyser(); this.out.fftSize = 2048;
    this.gain.connect(lim).connect(this.out).connect(this.ctx.destination);
    // What is heard live goes through here, so that a replay is heard alone.
    this.live = this.ctx.createGain(); this.live.connect(this.gain);
    this.heads = new Map();
    this.strips = new Map();
    this.sock = connect(wsURL('/api/audio'), { open: () => this.update(), message: b => this.play(b) });
  },
  // keep stores what to listen to next time: saved channels only. The dial's
  // receiver ends with the page.
  temp: new Set(),
  keep() { store('listening', [...this.listening].filter(id => !this.temp.has(id))); },
  update() { this.sock?.send(JSON.stringify({ listen: [...this.listening] })); },
  set(ids, on) {
    this.start();
    for (const id of [].concat(ids)) on ? this.listening.add(id) : this.listening.delete(id);
    if (this.solo && !this.listening.has(this.solo)) this.solo = null;
    this.keep(); this.update(); this.mix();
    emit('listening');
  },
  // muteAll silences everything: channels, the dial and replays.
  muteAll() { this.end(); this.set([...this.listening], false); },
  // known drops what no longer exists on the server.
  known(ids) {
    let gone = false;
    for (const id of this.listening) if (!ids.has(id)) { this.listening.delete(id); gone = true; }
    if (gone) { this.keep(); this.update(); emit('listening'); }
  },
  setVolume(v, muted = false) { this.volume = v; this.muted = muted; store('volume', v); this.gain?.gain.setTargetAtTime(muted ? 0 : v, this.ctx.currentTime, .015); emit('volume'); },
  mute() { this.setVolume(this.volume, !this.muted); },
  setLevel(id, v) { this.levels[id] = v; store('levels', this.levels); this.mix(); },
  setSolo(id) { this.solo = this.solo === id ? null : id; this.mix(); emit('listening'); },
  mix() { for (const [id, g] of this.strips || []) g.gain.value = !this.listening.has(id) || this.solo && this.solo !== id ? 0 : this.levels[id] ?? 1; },
  strip(id) {
    let g = this.strips.get(id);
    if (!g) { g = this.ctx.createGain(); g.connect(this.live); this.strips.set(id, g); this.mix(); }
    return g;
  },
  // Frames of one receiver play back to back. If they come late, playback
  // jumps to live again, so delay never builds up. A frame is always 20 ms;
  // its length gives the sample rate.
  play(buf) {
    const id = new DataView(buf).getUint32(0, true);
    if (!this.listening.has(id)) return; // muted while this was on its way
    const pcm = new Int16Array(buf, 4), rate = pcm.length * 50;
    const b = this.ctx.createBuffer(1, pcm.length, rate), d = b.getChannelData(0);
    let sum = 0;
    for (let i = 0; i < d.length; i++) { d[i] = pcm[i] / 32768; sum += d[i] * d[i]; }
    this.heard.set(id, [Math.sqrt(sum / d.length), performance.now()]);
    if (this.taping?.id === id) { this.taping.parts.push(pcm); this.taping.rate = rate; }
    const t = this.ctx.currentTime;
    let at = this.heads.get(id) || 0;
    if (at < t + 0.005 || at > t + 0.5) at = t + LEAD;
    const s = this.ctx.createBufferSource();
    s.buffer = b;
    s.connect(this.strip(id));
    s.start(at);
    this.heads.set(id, at + b.duration);
  },
  loudness(id) { const h = this.heard.get(id); return h && performance.now() - h[1] < 120 ? h[0] : 0; },
  // tape records a receiver to a WAV file until called again.
  tape(id, title) {
    const r = this.taping;
    if (r) {
      this.taping = null;
      emit('taping');
      if (!r.parts.length) { toast('Nothing was heard, so there is nothing to save', 'info'); return; }
      const n = r.parts.reduce((k, p) => k + p.length, 0), v = new DataView(new ArrayBuffer(44)), s = (at, w) => [...w].forEach((c, i) => v.setUint8(at + i, c.charCodeAt(0)));
      s(0, 'RIFF'); v.setUint32(4, 36 + 2 * n, true); s(8, 'WAVEfmt '); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true); v.setUint32(24, r.rate, true); v.setUint32(28, 2 * r.rate, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true); s(36, 'data'); v.setUint32(40, 2 * n, true);
      const url = URL.createObjectURL(new Blob([v, ...r.parts], { type: 'audio/wav' }));
      el('a', { href: url, download: `${r.title}.wav` }).click();
      setTimeout(() => URL.revokeObjectURL(url), 10000);
      return;
    }
    this.taping = { id, parts: [], since: Date.now(), title };
    emit('taping');
  },
  end() {
    const s = this.source;
    this.source = null; this.clip = null; this.asked = null;
    s?.stop();
    this.live?.gain.setTargetAtTime(1, this.ctx.currentTime, .03);
    emit('clip');
  },
  async replay(id) {
    this.start();
    const again = this.clip === id;
    this.end();
    if (again) return;
    const mine = this.asked = {};
    const r = await fetch(`/api/transmissions/${id}/audio`);
    if (!r.ok) { toast('That recording is no longer in memory'); return; }
    const b = await this.ctx.decodeAudioData(await r.arrayBuffer());
    if (this.asked !== mine) return; // another one was chosen while this was loading
    const s = this.ctx.createBufferSource();
    s.buffer = b;
    s.connect(this.gain);
    s.onended = () => { if (this.source === s) this.end(); };
    this.live.gain.setTargetAtTime(0, this.ctx.currentTime, .015);
    this.source = s;
    this.clip = id;
    s.start();
    emit('clip');
  },
};

// Browsers allow sound only after a click, so earlier choices resume then.
addEventListener('pointerdown', () => { if (audio.listening.size) audio.start(); }, { once: true });
