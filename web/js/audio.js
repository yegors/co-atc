// Live sound of any number of receivers, and replay of single transmissions.
import { connect, wsURL, store, toast } from './util.js';
import { emit } from './live.js';

const LEAD = 0.08; // seconds between arrival and playing

export const audio = {
  listening: new Set(store('listening') || []),
  volume: store('volume') ?? 0.8,
  clip: null, // id of the transmission being replayed

  start() {
    if (this.ctx) { this.ctx.resume(); return; }
    this.ctx = new AudioContext({ latencyHint: 'interactive' });
    this.gain = this.ctx.createGain();
    this.gain.gain.value = this.volume;
    this.gain.connect(this.ctx.destination);
    this.heads = new Map();
    this.sock = connect(wsURL('/api/audio'), { open: () => this.update(), message: b => this.play(b) });
  },
  update() { this.sock?.send(JSON.stringify({ listen: [...this.listening] })); },
  set(ids, on) {
    this.start();
    for (const id of [].concat(ids)) on ? this.listening.add(id) : this.listening.delete(id);
    store('listening', [...this.listening]);
    this.update();
    emit('listening');
  },
  setVolume(v) {
    this.volume = v;
    store('volume', v);
    if (this.gain) this.gain.gain.value = v;
  },
  // Frames of one receiver play back to back. If they come late, playback
  // jumps to live again, so delay never builds up.
  play(buf) {
    const id = new DataView(buf).getUint32(0, true), pcm = new Int16Array(buf, 4);
    const b = this.ctx.createBuffer(1, pcm.length, 16000), d = b.getChannelData(0);
    for (let i = 0; i < d.length; i++) d[i] = pcm[i] / 32768;
    const t = this.ctx.currentTime;
    let at = this.heads.get(id) || 0;
    if (at < t + 0.005 || at > t + 0.5) at = t + LEAD;
    const s = this.ctx.createBufferSource();
    s.buffer = b;
    s.connect(this.gain);
    s.start(at);
    this.heads.set(id, at + b.duration);
  },
  async replay(id) {
    this.start();
    this.source?.stop();
    if (this.clip === id) { this.clip = null; emit('clip'); return; }
    const r = await fetch(`/api/transmissions/${id}/audio`);
    if (!r.ok) { toast('That recording is no longer in memory'); return; }
    const b = await this.ctx.decodeAudioData(await r.arrayBuffer());
    const s = this.ctx.createBufferSource();
    s.buffer = b;
    s.connect(this.gain);
    s.onended = () => { if (this.source === s) { this.clip = null; emit('clip'); } };
    this.source = s;
    this.clip = id;
    s.start();
    emit('clip');
  },
};

// Browsers allow sound only after a click, so earlier choices resume then.
addEventListener('pointerdown', () => { if (audio.listening.size) audio.start(); }, { once: true });
