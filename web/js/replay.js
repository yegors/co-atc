// Looking at the past: tracks from the history, played like live traffic.
import { $, el, icon, text, api, zulu, pad } from './util.js';
import { state, live, emit, realNow, choose, phases } from './live.js';
import { bearing, distance } from './geo.js';

let tracks = null, who = new Map(), from = 0, to = 0, speed = 10, playing = false, last = 0;

const at = (path, t) => { // the last point not after t
  let lo = 0, hi = path.length - 1;
  while (lo < hi) { const m = (lo + hi + 1) >> 1; path[m][0] <= t ? lo = m : hi = m - 1; }
  return lo;
};

function picture(t) {
  const home = state.area?.home;
  for (const [hex, path] of tracks) {
    if (path[0][0] > t || path[path.length - 1][0] < t - 20) { state.aircraft.delete(hex); continue; }
    const i = at(path, t), p = path[i], q = path[i + 1], a = state.aircraft.get(hex) || { hex, phase: 'replay', source: 'replay', ...who.get(hex) };
    const near = q && q[0] - p[0] < 90, f = near ? (t - p[0]) / (q[0] - p[0] || 1) : 0, mix = k => p[k] === null ? undefined : near && q[k] !== null ? p[k] + (q[k] - p[k]) * f : p[k];
    if (!near && t - p[0] > 60) { state.aircraft.delete(hex); continue; }
    a.lat = mix(1); a.lon = mix(2); a.alt = mix(3); a.gs = mix(4);
    if (a.alt !== undefined) a.alt = Math.round(a.alt / 25) * 25;
    const b = near ? [p, q] : i ? [path[i - 1], p] : null;
    if (b && distance(b[0][1], b[0][2], b[1][1], b[1][2]) > .02) a.track = bearing(b[0][1], b[0][2], b[1][1], b[1][2]);
    a.vrate = near && p[3] !== null && q[3] !== null && q[0] - p[0] > 2 ? Math.round((q[3] - p[3]) / (q[0] - p[0]) * 60 / 64) * 64 : undefined;
    a.on_ground = undefined;
    a.posAt = a.seenAt = near ? t : p[0]; a.firstAt = path[0][0]; a.basis = a.posAt; a.error = null;
    if (home?.ident) { a.distance = distance(home.lat, home.lon, a.lat, a.lon); a.bearing = bearing(home.lat, home.lon, a.lat, a.lon); }
    state.aircraft.set(hex, a);
    state.trails.set(hex, path.slice(Math.max(0, i - 60), i + 1).filter(o => t - o[0] < 300));
  }
}

async function load(hours) {
  to = realNow(); from = to - hours * 3600;
  text($('rp-time'), 'Loading…');
  const [all, flights] = await Promise.all([api('GET', `/history/tracks?from=${from}&to=${to}`), api('GET', '/history/flights?limit=2000').catch(() => [])]);
  who = new Map(flights.map(f => [f.hex, { callsign: f.callsign, reg: f.reg, type: f.type }]));
  for (const a of live.aircraft.values()) who.set(a.hex, { callsign: a.callsign, reg: a.reg, type: a.type, type_name: a.type_name, airline: a.airline, category: a.category, owner: a.owner });
  tracks = Object.entries(all).filter(([, p]) => p.length > 1);
  if (!state.replay) return;
  state.aircraft = new Map(); state.trails = new Map();
  seek(from); playing = true; draw();
  // how busy each part was
  const n = 120, bins = new Array(n).fill(0);
  for (const [, p] of tracks) for (let i = Math.max(0, Math.floor((p[0][0] - from) / (to - from) * n)); i <= Math.min(n - 1, (p[p.length - 1][0] - from) / (to - from) * n); i++) bins[i]++;
  const top = Math.max(1, ...bins);
  $('rp-busy').replaceChildren(...bins.map(b => el('i', { style: `height:${b / top * 100}%` })));
}
function seek(t) { state.replay.t = Math.max(from, Math.min(to, t)); picture(state.replay.t); draw(); }

function draw() {
  if (!state.replay) return;
  const t = state.replay.t;
  text($('rp-time'), tracks ? `${new Date(t * 1000).toISOString().slice(5, 10)}  ${zulu(t)}Z` : 'Loading…');
  $('rp-at').value = tracks ? (t - from) / (to - from) * 1000 : 0;
  const b = $('rp-play');
  if (b.on !== playing) { b.on = playing; b.replaceChildren(icon(playing ? 'pause' : 'play')); b.setAttribute('aria-label', playing ? 'Pause' : 'Play'); }
}

export function toggleReplay() {
  const on = !state.replay;
  choose(null);
  if (on) { state.replay = { t: realNow() - 3600 }; tracks = null; load(+$('rp-span').value); }
  else { state.replay = null; playing = false; state.aircraft = live.aircraft; state.trails = live.trails; }
  $('replay').hidden = !on;
  document.body.classList.toggle('past', on);
  emit('replay');
}

export function start() {
  $('rp-play').onclick = () => { if (state.replay.t >= to - 1) seek(from); playing = !playing; draw(); };
  $('rp-at').oninput = e => tracks && seek(from + e.target.value / 1000 * (to - from));
  $('rp-span').onchange = e => { tracks = null; load(+e.target.value); };
  $('rp-speed').onchange = e => { speed = +e.target.value; };
  $('rp-close').onclick = toggleReplay;
  const tick = t => {
    requestAnimationFrame(tick);
    const dt = Math.min(.2, (t - last) / 1000);
    if (t - last < 40) return;
    last = t;
    if (!state.replay || !tracks || !playing) return;
    if (state.replay.t >= to - 1) { playing = false; draw(); return; }
    seek(state.replay.t + dt * speed);
  };
  requestAnimationFrame(tick);
}
