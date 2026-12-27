// The conversation: who speaks on which channel, as it happens, with the last
// minutes behind it.
import { $, el, icon, sync, text, api, mhz, clock, ago, store } from './util.js';
import { state, on, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said, short } from './deck.js';
import { speaker, match } from './speakers.js';
import { clarity } from './tip.js';

const SANS = 'B612, system-ui, sans-serif', MONO = '"B612 Mono", ui-monospace, monospace';
const live = new Map(); // receiver → { since, shape, at, snr, offset, antennas }
let active = false, hero = null, span = store('river') || 180, hover = null, spots = [], wave = [];
const saved = () => state.receivers.filter(r => !r.temp);
const still = matchMedia('(prefers-reduced-motion: reduce)');
const GAP = 172, TALL = 84; // room for names; tallest row

function levels(list) {
  const t = realNow(), now = new Set();
  for (const v of list) {
    now.add(v.id);
    let s = live.get(v.id);
    if (!s) live.set(v.id, s = { since: t, shape: [] });
    s.shape.push(v.loud); s.at = t; s.offset = v.offset;
    // Follow rises at once and falls slowly, so that pauses and the end do not count.
    s.snr = Math.max(v.snr, (s.snr ?? 0) - .15);
    if (v.snr >= s.snr - 3 || !s.antennas?.length) s.antennas = v.antennas || [];
  }
  for (const [id, s] of live) if (!now.has(id) && t - s.at > .9) live.delete(id);
}

// The hero shows the clearest voice now, preferring channels that are heard.
// It stays with one speaker until that one stops.
function pickHero() {
  if (hero && live.has(hero.id)) return;
  const rank = ([id, s]) => (audio.listening.has(id) ? 100 : 0) + s.snr, best = [...live].filter(([id]) => saved().some(r => r.id === id)).sort((a, b) => rank(b) - rank(a))[0];
  if (best) { hero = { id: best[0] }; wave = []; return; }
  const last = [...said.values()].filter(t => t.audio && saved().some(r => r.id === t.receiver)).sort((a, b) => b.id - a.id)[0];
  if (last && (!hero || hero.id !== last.receiver || hero.last !== last)) { hero = { id: last.receiver, last }; wave = [...bytes(last.shape)]; }
}
const bytes = s => { if (!s) return []; if (typeof s !== 'string') return s; const b = atob(s), out = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) out[i] = b.charCodeAt(i); return out; };
const shapes = new WeakMap();
const shapeOf = t => { let s = shapes.get(t); if (!s) shapes.set(t, s = bytes(t.shape)); return s; };

function drawNow() {
  pickHero();
  const r = hero && state.receivers.find(x => x.id === hero.id), box = $('now');
  box.classList.toggle('empty', !r);
  if (!r) { text($('now-name'), 'Quiet'); text($('now-about'), 'Nobody has spoken yet. Voices appear here by themselves.'); return; }
  const s = live.get(r.id), on = !!s, v = on ? match(r.freq, s.offset) : hero.last && speaker(hero.last), snr = on ? s.snr : hero.last?.signal || 0;
  box.classList.toggle('talking', on);
  text($('now-state'), on ? 'Speaking now' : hero.last ? `${ago(realNow() - seconds(hero.last.at))} ago` : 'Just now');
  text($('now-name'), r.name); text($('now-freq'), mhz(r.freq));
  const twins = on ? [...live].filter(([id, o]) => id !== hero.id && alike(s, o)).map(([id]) => state.receivers.find(x => x.id === id)).filter(Boolean) : [];
  text($('now-about'), [on && !v ? 'A new voice' : v?.name, twins.length && `also on ${twins.map(x => `${x.name} ${short(x.freq)}`).join(' and ')}`].filter(Boolean).join(', ')); $('now-voice').style.setProperty('--c', v?.color || '#8c999b');
  text($('now-clear'), clarity(snr)); text($('now-snr'), snr < 1.5 ? 'About as strong as the noise' : `${Math.round(snr)} dB above the noise`);
  $('now-clear').parentElement.style.setProperty('--level', `${Math.min(100, snr / 35 * 100)}%`);
  const heard = audio.listening.has(r.id), b = $('now-listen');
  if (b.on !== heard) { b.on = heard; b.replaceChildren(icon(heard ? 'sound' : 'mute'), el('span', {}, heard ? 'You hear this' : 'Listen')); b.classList.toggle('on', heard); b.setAttribute('aria-pressed', heard); }
  const p = $('now-play'), t = hero.last || [...said.values()].filter(x => x.receiver === r.id && x.audio).pop();
  p.hidden = !t; p.clip = t?.id;
  const playing = t && audio.clip === t.id;
  if (p.was !== playing) { p.was = playing; p.replaceChildren(icon(playing ? 'stop' : 'history'), el('span', {}, playing ? 'Stop' : 'Play the last one')); }
  text($('now-text'), !on && hero.last?.text || '');
  for (const o of $('now-clean').children) o.setAttribute('aria-pressed', (r.clean || 'normal') === o.dataset.k);
  ears(r, on ? s.antennas : r.antennas || [], on);
}
// alike tells that two channels carry the same voice: controllers who work
// several positions speak on all of them at once.
function alike(a, b) {
  const n = Math.min(a.shape.length, b.shape.length, 30);
  if (n < 10) return false;
  const x = a.shape.slice(-n), y = b.shape.slice(-n), m = v => v.reduce((s, q) => s + q, 0) / n, mx = m(x), my = m(y);
  let xy = 0, xx = 1, yy = 1;
  for (let i = 0; i < n; i++) { xy += (x[i] - mx) * (y[i] - my); xx += (x[i] - mx) ** 2; yy += (y[i] - my) ** 2; }
  return xy / Math.sqrt(xx * yy) > .8;
}
// ears shows how much each antenna adds to what is heard.
function ears(r, list, on) {
  const rows = list.length ? list : r.source ? [{ radio: r.source, share: 1, snr: 0 }] : [];
  sync($('ears'), rows, a => a.radio, () => el('li', {}, el('span'), el('i'), el('b')), (n, a) => {
    const x = state.radios.find(q => q.id === a.radio);
    text(n.children[0], x ? x.label || x.name : ''); n.style.setProperty('--share', on ? a.share : 0);
    text(n.children[2], on ? `${Math.round(a.share * 100)}%` : '');
  });
  const best = Math.max(...rows.map(a => a.snr)), both = rows.filter(a => a.snr > 0).length > 1 && on;
  text($('ears-note'), rows.length > 1 ? both ? `Together ${Math.max(0, 10 * Math.log10(rows.reduce((s, a) => s + 10 ** (a.snr / 10), 0)) - best).toFixed(1)} dB clearer than the better one alone` : on ? Math.min(...rows.map(a => a.share)) > .1 ? 'Added up in step, because one alone would hardly do' : 'One antenna hears it, the other helps when it can' : 'Two antennas listen together' : 'One antenna reaches this channel');
}

/* ---- the live outline of the voice ---- */

let last = 0;
function frame(now) {
  requestAnimationFrame(frame);
  if (!active || document.hidden) return;
  if (now - last < (still.matches ? 200 : 30)) return;
  last = now;
  outline(now); river();
}
function fit(c) {
  const d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  return [g, w, h];
}
let bars = [];
function outline(now) {
  const [g, w, h] = fit($('now-wave')), s = hero && live.get(hero.id), n = Math.floor(w / 5), mid = h / 2;
  const from = s ? s.shape : wave, v = s ? match(state.receivers.find(r => r.id === hero.id)?.freq, s.offset) : hero?.last && speaker(hero.last), color = v?.color || (s ? '#4fe08a' : '#8c999b');
  if (bars.length !== n) bars = new Array(n).fill(0);
  for (let i = 0; i < n; i++) {
    let t;
    if (s) { const k = from.length - 1 - Math.floor((n - 1 - i) / 2); t = k >= 0 ? from[k] / 255 : 0; if (k >= 0) t *= .72 + .28 * Math.sin(i * 1.7 + now / 90) ** 2; } else { const k = Math.floor(i / n * from.length); t = from.length ? from[k] / 255 * (.75 + .25 * Math.sin(i * 2.1) ** 2) : 0; }
    bars[i] += (t - bars[i]) * .35;
    const a = Math.max(1, bars[i] * (mid - 4));
    g.fillStyle = color; g.globalAlpha = s ? .35 + .65 * i / n : .4;
    g.beginPath(); g.roundRect(i * 5, mid - a, 3, a * 2, 1.5); g.fill();
  }
  g.globalAlpha = 1;
}

/* ---- the river: every channel, the last minutes ---- */

function lanes() {
  const t0 = realNow() - span, seen = new Map();
  for (const t of said.values()) if (seconds(t.at) + t.seconds > t0) seen.set(t.receiver, Math.max(seen.get(t.receiver) || 0, seconds(t.at)));
  for (const id of live.keys()) seen.set(id, Infinity);
  return saved().filter(r => seen.has(r.id)).sort((a, b) => a.freq - b.freq);
}
function river() {
  const [g, w, h] = fit($('river')), list = lanes(), now = realNow(), X = t => w - 26 - (now - t) / span * (w - GAP - 26);
  spots = [];
  $('river-none').hidden = list.length > 0;
  if (!list.length) return;
  const row = Math.min(TALL, (h - 24) / list.length);
  g.font = `10.5px ${MONO}`; g.textAlign = 'center'; g.fillStyle = '#7f9392';
  const every = span <= 200 ? 30 : span <= 700 ? 120 : 600;
  for (let t = Math.floor(now / every) * every; t > now - span; t -= every) { const x = Math.round(X(t)) + .5; g.fillStyle = '#132024'; g.fillRect(x, 0, 1, h - 20); g.fillStyle = '#7f9392'; g.fillText(new Date(t * 1000).toISOString().slice(11, every < 60 ? 19 : 16), x, h - 6); }
  list.forEach((r, i) => {
    const y = i * row, mid = y + row / 2, s = live.get(r.id), heard = audio.listening.has(r.id);
    if (i) { g.fillStyle = '#111b1f'; g.fillRect(0, Math.round(y), w, 1); }
    if (s) { const f = g.createLinearGradient(0, 0, w, 0); f.addColorStop(0, '#4fe08a1c'); f.addColorStop(1, '#4fe08a06'); g.fillStyle = f; g.fillRect(0, y, w, row); }
    g.textAlign = 'left'; g.font = `700 13px ${SANS}`; g.fillStyle = s ? '#d6ffe6' : heard ? '#e4edeb' : '#a3b5b3'; g.fillText(r.name.length > 19 ? r.name.slice(0, 18) + '…' : r.name, 14, mid - 1);
    g.font = `11.5px ${MONO}`; g.fillStyle = '#7f9392'; g.fillText(short(r.freq), 14, mid + 14);
    if (heard) { g.fillStyle = '#4fe08a'; g.beginPath(); g.arc(5, mid - 5, 2.5, 0, 7); g.fill(); }
    g.fillStyle = '#1a272b'; g.fillRect(GAP, Math.round(mid), w - GAP, 1);
    const top = row / 2 - 5;
    const blob = (t, len, shape, color, it) => {
      const a = Math.max(GAP, X(t)), b = Math.max(a + 3, X(t + len)), hot = hover && it && hover.t === it;
      if (b < GAP) return;
      g.fillStyle = color; g.globalAlpha = hot || !it ? 1 : .82; g.beginPath(); g.moveTo(a, mid);
      const n = Math.max(2, Math.min(shape.length, Math.floor((b - a) / 2))), up = [];
      for (let k = 0; k < n; k++) { let m = 0; for (let j = Math.floor(k / n * shape.length); j < Math.max(Math.floor(k / n * shape.length) + 1, (k + 1) / n * shape.length); j++) m = Math.max(m, shape[j] || 0); up.push(Math.max(1.5, m / 255 * top)); }
      if (!shape.length) up.push(top * .45, top * .45);
      up.forEach((u, k) => g.lineTo(a + (k + .5) / up.length * (b - a), mid - u)); g.lineTo(b, mid); up.reverse().forEach((u, k) => g.lineTo(b - (k + .5) / up.length * (b - a), mid + u)); g.closePath();
      if (hot || !it) { g.shadowColor = color; g.shadowBlur = 14; } g.fill(); g.shadowBlur = 0; g.globalAlpha = 1;
      if (audio.clip === it?.id) { g.strokeStyle = '#fff'; g.lineWidth = 1.5; g.stroke(); }
      if (it) spots.push([Math.min(a, (a + b) / 2 - 7), y, Math.max(b, (a + b) / 2 + 7), y + row, it, r]);
    };
    for (const t of said.values()) if (t.receiver === r.id && seconds(t.at) + t.seconds > now - span) blob(seconds(t.at), t.seconds, shapeOf(t), speaker(t).color, t);
    if (s) blob(s.since, now - s.since, s.shape, match(r.freq, s.offset)?.color || '#4fe08a', null);
  });
  const e = g.createLinearGradient(w - 26, 0, w, 0); e.addColorStop(0, '#4fe08a00'); e.addColorStop(1, '#4fe08a18'); g.fillStyle = e; g.fillRect(w - 26, 0, 26, h - 20);
  g.fillStyle = '#4fe08a'; g.fillRect(w - 26, 0, 1, h - 20); g.textAlign = 'center'; g.font = `10.5px ${SANS}`; g.fillText('now', w - 14, h - 6);
}
function card() {
  const box = $('river-card');
  box.hidden = !hover;
  if (!hover) return;
  const t = hover.t, v = speaker(t), key = `${t.id}${t.state}${t.text}`;
  if (box.key !== key) {
    box.key = key; box.style.setProperty('--c', v.color);
    box.replaceChildren(el('b', {}, v.name), el('span', {}, `${clock(t.at)}, ${t.seconds.toFixed(1)} seconds`), el('span', {}, `${clarity(t.signal)}, ${Math.round(t.signal)} dB`), ...(t.text ? [el('p', {}, t.text)] : []), el('small', {}, t.audio ? 'Click to play' : 'The sound is no longer in memory'));
  }
  const w = $('river').clientWidth;
  box.style.left = `${Math.max(8, Math.min(w - box.offsetWidth - 8, hover.x - box.offsetWidth / 2))}px`; box.style.top = `${hover.y > box.offsetHeight + 14 ? hover.y - box.offsetHeight - 10 : hover.y + 18}px`;
}

export function show(on) { active = on; if (on) { drawNow(); river(); } }
export function start() {
  const c = $('river');
  const at = e => { const b = c.getBoundingClientRect(), x = e.clientX - b.left, y = e.clientY - b.top, s = spots.findLast(q => x >= q[0] && x <= q[2] && y >= q[1] && y <= q[3]); return [s, x, y]; };
  c.onpointermove = e => { const [s, x, y] = at(e); hover = s ? { t: s[4], r: s[5], x, y } : null; c.style.cursor = s ? 'pointer' : x < GAP ? 'pointer' : 'default'; card(); };
  c.onpointerleave = () => { hover = null; card(); };
  c.onclick = e => {
    const [s, x, y] = at(e);
    if (s) { if (s[4].audio) audio.replay(s[4].id); return; }
    const list = lanes(), r = x < GAP && list[Math.floor(y / Math.min(TALL, (c.clientHeight - 24) / list.length))];
    if (r) audio.set(r.id, !audio.listening.has(r.id));
  };
  $('river-span').append(...[[180, '3 min'], [600, '10 min'], [3600, '1 hour']].map(([v, t]) => el('button', { type: 'button', ariaPressed: String(v === span), onclick: e => { span = v; store('river', v); for (const b of e.target.parentElement.children) b.setAttribute('aria-pressed', b === e.target); } }, t)));
  $('now-listen').onclick = () => hero && audio.set(hero.id, !audio.listening.has(hero.id));
  $('now-play').onclick = () => $('now-play').clip && audio.replay($('now-play').clip);
  $('now-clean').append(...[['off', 'Raw'], ['light', 'Light'], ['normal', 'Clean'], ['strong', 'Strong']].map(([k, t]) => el('button', { type: 'button', 'data-k': k, onclick: () => clean(k) }, t)));
  on('voices', levels);
  on('listening clip receivers transmission', () => { if (active) { drawNow(); card(); } });
  on('transmission', t => { if (hero?.last?.id === t.id) hero.last = t; });
  setInterval(() => active && drawNow(), 200);
  requestAnimationFrame(frame);
}
async function clean(k) {
  const r = hero && state.receivers.find(x => x.id === hero.id);
  if (!r) return;
  const { id, name: n, group, freq, mode, width, squelch, text: tx, radio } = r;
  Object.assign(r, await api('PUT', `/receivers/${id}`, { name: n, group, freq, mode, width, squelch, text: tx, radio, clean: k }));
  drawNow();
}
