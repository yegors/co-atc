// The sound part of the desk in the right column: who is speaking, how loud
// it leaves the computer, which channels are monitored.
import { $, el, icon, sync, text, mhz, ago } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import { onAir } from './airband.js';
import { match, speaker } from './speakers.js';
import * as receiver from './receiver.js';
import { tuneTo } from './radios.js';

let active = false, tap = null, data;
const trace = [], STEP = 50, WIDE = 3; // one bar for each step of time

// playing says what to show: [name, detail, colour, state].
function playing() {
  const mine = state.receivers.filter(r => !r.temp && audio.listening.has(r.id)), clip = audio.clip && said.get(audio.clip), v = receiver.sounding();
  if (clip) return [`${mhz(clip.freq)} ${clip.name}`, `Replay of ${new Date(clip.at).toISOString().slice(11, 19)}Z, ${speaker(clip).name}`, speaker(clip).color, 'live'];
  const open = mine.filter(r => onAir(r.id) && (!audio.solo || audio.solo === r.id)).sort((a, b) => onAir(b.id).since - onAir(a.id).since);
  if (open.length) {
    const r = open[0], s = onAir(r.id), who = match(r.freq, s.offset);
    return [`${mhz(r.freq)} ${r.name}`, `${who?.name || 'New transmitter'}, ${Math.max(0, realNow() - s.since).toFixed(0)} s${open.length > 1 ? `, and ${open.length - 1} more channel${open.length > 2 ? 's' : ''}` : ''}`, who?.color || 'var(--go)', 'live'];
  }
  if (v) return [`${mhz(v.freq)} ${v.mode}`, 'Receiver, not a saved channel', 'var(--dial)', 'live'];
  if (!mine.length) return ['Nothing monitored', 'Press Monitor on a channel to hear it', 'var(--edge)', ''];
  const last = [...said.values()].filter(t => mine.some(r => r.freq === t.freq)).reduce((a, b) => a && a.id > b.id ? a : b, null);
  return ['No one is speaking', last ? `Last: ${last.name}, ${ago(realNow() - seconds(last.at) - last.seconds)} ago` : 'Waiting for the first call', 'var(--edge)', ''];
}

function draw() {
  if (!active) return;
  const [name, detail, color, how] = playing(), v = receiver.sounding();
  text($('now-name'), name); text($('now-who'), detail);
  $('now').className = how; $('now').style.setProperty('--c', color);
  const list = state.receivers.filter(r => !r.temp && audio.listening.has(r.id)).sort((a, b) => a.freq - b.freq).map(r => ({ id: r.id, freq: r.freq, name: r.name, open: !!onAir(r.id) }));
  if (v) list.push({ id: v.id, freq: v.freq, name: `${mhz(v.freq)} ${v.mode}`, open: true });
  sync($('ears'), list, r => r.id, r => el('li', {}, el('button', { type: 'button', class: 'to' }), el('button', { type: 'button', class: 'off', ariaLabel: `Stop monitoring ${r.name}`, title: 'Stop monitoring', onclick: () => audio.set(r.id, false) }, icon('close'))), (n, r) => {
    const to = n.firstChild;
    text(to, r.name); to.title = `Tune to ${mhz(r.freq)} MHz`; to.onclick = () => tuneTo(r.freq);
    n.className = `${r.open ? 'open' : ''} ${audio.solo === r.id ? 'solo' : ''} ${audio.solo && audio.solo !== r.id ? 'held' : ''}`;
  });
  $('ears').hidden = !list.length;
  $('mute-all').disabled = !list.length && !audio.clip;
}

// level traces what leaves the computer, after volume and limiter.
let last = 0;
function level(t) {
  requestAnimationFrame(level);
  if (!active || document.hidden || t - last < STEP) return;
  last = t - last > 1000 ? t : last + STEP;
  if (audio.out && tap !== audio.out) { tap = audio.out; data = new Float32Array(tap.fftSize); }
  let sum = 0;
  if (tap) { tap.getFloatTimeDomainData(data); for (const v of data) sum += v * v; }
  const db = sum ? 10 * Math.log10(sum / data.length) : -99;
  trace.push(Math.max(0, Math.min(1, (db + 54) / 48))); if (trace.length > 400) trace.shift();
  const c = $('now-trace'), d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight, g = c.getContext('2d');
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  for (let i = 0; i * WIDE < w; i++) {
    const v = trace[trace.length - 1 - i] || 0, tall = Math.max(1, v * (h - 2));
    g.globalAlpha = Math.max(.25, 1 - i * WIDE / w * .75); g.fillStyle = v ? '#4fe08a' : '#2c3c42';
    g.fillRect(w - (i + 1) * WIDE, (h - tall) / 2, WIDE - 1, tall);
  }
  g.globalAlpha = 1;
}

export function show(v) { active = v; draw(); }
export function start() {
  $('mute-all').onclick = () => audio.muteAll();
  on('receivers receiver listening clip tuned', draw);
  setInterval(draw, 250);
  requestAnimationFrame(level);
}
