// The sound part of the desk in the right column: who is speaking, how loud
// it leaves the computer, which channels are monitored.
import { $, el, icon, sync, text, mhz, ago, store, frames } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import { onAir, lastHeard } from './airband.js';
import { speaker } from './speakers.js';
import * as receiver from './receiver.js';
import { stations } from './meaning.js';
import { bandAt } from './waterfall.js';
import { badge, tuneTo } from './radios.js';

let active = false, tap = null, data;
const trace = [], STEP = 50, WIDE = 3; // one bar for each step of time

// monitored lists everything that is heard: saved channels and frequencies.
function monitored() {
  const free = receiver.sounds().map(x => ({ ...x, name: stations.get(x.freq) || receiver.placeAt(x.freq)?.[1] || (x.mode === 'wfm' ? 'FM station' : bandAt(x.freq) || x.mode.toUpperCase()), free: true, live: !!x.source, note: x.source ? x.pinned ? 'held' : x.mode.toUpperCase() : 'no radio' }));
  return [...state.receivers.filter(r => !r.temp && audio.listening.has(r.id)).map(r => {
    const s = onAir(r.id), who = s?.who?.role || s?.who?.tx ? speaker({ ...s.who, freq: r.freq }) : null, t = lastHeard(r);
    return { id: r.id, freq: r.freq, name: r.name, source: r.source, live: !!s, since: s?.since, color: who?.color, note: s ? who?.name || 'RX' : !r.source ? 'no radio' : t ? ago(realNow() - t) : '–' };
  }), ...free].sort((a, b) => a.freq - b.freq);
}
const held = r => audio.solo && audio.solo !== r.id;
// playing says what to show on top: [name, detail, colour, state].
function playing(list) {
  const clip = audio.clip && said.get(audio.clip);
  if (clip) return [`${mhz(clip.freq)} ${clip.name}`, `Replay of ${new Date(clip.at).toISOString().slice(11, 19)}Z, ${speaker(clip).name}`, speaker(clip).color, 'live'];
  const open = list.filter(r => r.live && !held(r)), voices = open.filter(r => !r.free).sort((a, b) => b.since - a.since), r = voices[0] || open.find(x => x.dial) || open[0];
  if (r) return [`${mhz(r.freq)} ${r.name}`, `${r.free ? 'Playing' : `${r.note}, ${Math.max(0, realNow() - r.since).toFixed(0)} s`}${open.length > 1 ? `, ${open.length - 1} more` : ''}`, r.color || (r.free ? 'var(--dial)' : 'var(--go)'), 'live'];
  if (!list.length) return ['Nothing monitored', 'Press Monitor to listen', 'var(--edge)', ''];
  const last = [...said.values()].filter(t => list.some(r => r.id === t.receiver)).reduce((a, b) => a && a.id > b.id ? a : b, null);
  return ['No one is speaking', last ? `Last: ${last.name}, ${ago(realNow() - seconds(last.at) - last.seconds)} ago` : 'Waiting for the first call', 'var(--edge)', ''];
}
const row = r => {
  const vol = el('input', { type: 'range', min: 0, max: 2, step: .05, ariaLabel: `Volume of ${r.name}`, title: 'Volume, double-click for 100%', oninput: () => audio.setLevel(r.id, +vol.value), ondblclick: () => audio.setLevel(r.id, 1) });
  return el('li', {}, el('span', { class: 'by' }), el('button', { type: 'button', class: 'to' }, el('b'), el('span'), el('small')),
    el('span', { class: 'more-ctl' }, vol, el('button', { type: 'button', class: 'pin', title: 'Hold: stay on this frequency when you tune', ariaLabel: 'Hold', onclick: () => { receiver.pin(r.id, r.radio); draw(); } }, icon('pin')), el('button', { type: 'button', class: 's', title: 'Solo: hear only this', ariaLabel: 'Solo', onclick: () => audio.setSolo(r.id) }, 'S')),
    el('button', { type: 'button', class: 'off', ariaLabel: `Stop monitoring ${r.name}`, title: 'Stop monitoring', onclick: () => audio.set(r.id, false) }, icon('close')));
};

function draw() {
  if (!active) return;
  const list = monitored(), [name, detail, color, how] = playing(list), hz = receiver.vfo();
  text($('now-name'), name); text($('now-who'), detail);
  $('now').className = how; $('now').style.setProperty('--c', color);
  sync($('ears'), list, r => r.id, row, (n, r) => {
    n.id_ = r.id;
    const [by, to, ctl] = n.children, radio = state.radios.find(o => o.id === (r.source || r.radio)), k = radio ? badge(radio).outerHTML : '';
    if (by.key !== k) { by.key = k; by.replaceChildren(...(radio ? [badge(radio)] : [])); }
    text(to.children[0], mhz(r.freq)); text(to.children[1], r.name); text(to.children[2], r.note);
    to.title = `${r.name}, ${mhz(r.freq)} MHz. Click to tune there`; to.onclick = () => tuneTo(r.freq, true, r.free ? radio : undefined);
    n.style.setProperty('--c', r.color || (r.free ? 'var(--dial)' : 'var(--go)'));
    n.className = `${r.live ? 'live' : ''} ${r.source ? '' : 'dead'} ${audio.solo === r.id ? 'solo' : ''} ${held(r) ? 'held' : ''} ${Math.abs(hz - r.freq) < 1000 ? 'tuned' : ''}`;
    const [vol, pin, solo] = ctl.children;
    if (!vol.matches(':active')) vol.value = audio.levels[r.id] ?? 1;
    pin.hidden = !r.free; pin.setAttribute('aria-pressed', !!r.pinned); solo.setAttribute('aria-pressed', audio.solo === r.id);
  });
  $('desk').classList.toggle('busy', list.length > 3);
  $('ears').hidden = !list.length; text($('au-n'), list.length ? `${list.length} monitored` : '');
  $('mute-all').disabled = !list.length && !audio.clip;
}

// level traces what leaves the computer, after volume and limiter.
let last = 0;
function level(t) {
  if (t - last < STEP - 4) return;
  last = t - last > 1000 ? t : last + STEP;
  if (audio.out && tap !== audio.out) { tap = audio.out; data = new Float32Array(tap.fftSize); }
  let sum = 0;
  if (tap) { tap.getFloatTimeDomainData(data); for (const v of data) sum += v * v; }
  const db = sum ? 10 * Math.log10(sum / data.length) : -99;
  trace.push(Math.max(0, Math.min(1, (db + 48) / 44)) ** 2); if (trace.length > 400) trace.shift();
  const c = $('now-trace'), d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight, g = c.getContext('2d');
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  for (let i = 0; i * WIDE < w; i++) {
    const v = trace[trace.length - 1 - i] || 0, tall = Math.max(1, v * (h - 2));
    g.globalAlpha = Math.max(.25, 1 - i * WIDE / w * .75); g.fillStyle = v ? '#4fe08a' : '#2c3c42';
    g.fillRect(w - (i + 1) * WIDE, (h - tall) / 2, WIDE - 1, tall);
  }
  g.globalAlpha = 1;
  for (const n of $('ears').children) n.style.setProperty('--l', Math.min(1, audio.loudness(n.id_) * 2.5).toFixed(2));
}

export function show(v) { active = v; draw(); }
export function start() {
  $('mute-all').onclick = () => audio.muteAll();
  const shut = v => { $('sig').classList.toggle('shut', v); $('sig-fold').replaceChildren(icon(v ? 'up' : 'down')); $('sig-fold').title = $('sig-fold').ariaLabel = v ? 'Show the signal' : 'Hide the signal, for more room below'; store('sig-shut', v); };
  $('sig-fold').onclick = () => shut(!$('sig').classList.contains('shut')); shut(!!store('sig-shut'));
  on('receivers receiver listening clip tuned', draw);
  setInterval(draw, 250);
  frames(STEP / 2, () => active, level); // twice as often, so that every step of time gets its bar
}
