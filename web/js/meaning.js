// What the signal under the dial is: a station with its song, a beacon with
// its bearing, a conversation, or at least where one is in the spectrum.
import { $, el, icon, text, connect, wsURL, mhz, deg } from './util.js';
import { state } from './live.js';
import { distance, bearing } from './geo.js';
import { bandAt } from './waterfall.js';

const SANS = 'B612, system-ui, sans-serif';
let key = '', sock = null, shape = '', names = new Set();
const about = [
  [87.5, 108, 'Music stations', 'Wide, busy shapes, always on. Click the middle of one and press Listen.'],
  [108, 117.975, 'Radio beacons', 'Steady lines that never pause. Aircraft find runways and airways with them.'],
  [117.975, 137, 'Aircraft voice', 'Short bright columns: someone is speaking. Between them there is silence.'],
  [137, 138, 'Weather satellites', 'Quiet until a satellite passes overhead, then a wide block drifts through for ten minutes.'],
  [144, 148, 'Radio amateurs', 'Hobby radio. Often quiet, busier in the evening.'], [430, 450, 'Radio amateurs', 'Hobby radio and small remote controls.'],
  [156, 162.03, 'Boats and harbours', 'Ships talk on 156.8 MHz first, then agree on another channel.'],
  [162.03, 162.56, 'Weather radio', 'The forecast, read aloud all day. One of seven channels is always strong.'],
  [225, 400, 'Military aircraft', 'Same sound as other aircraft voice, but rare.'], [462.5, 467.8, 'Family radios', 'Little handheld radios.'],
  [960, 1215, 'Distance and position', 'Very short pulses. Too fast to hear, but the map is made of them.'], [1574, 1577, 'GPS', 'Weaker than the noise. Only a computer that knows the code finds it.'],
];

// show follows the dial. d is null while the page is closed.
export function show(d) {
  const hz = d?.hz || 0, kind = !d || !d.covered ? '' : hz >= 87.5e6 && hz < 108e6 && d.mode === 'wfm' ? 'fm' : hz >= 108e6 && hz < 118e6 ? 'beacon' : '';
  const k = d ? `${kind} ${kind ? hz : bandAt(hz)} ${d.known?.id || ''} ${d.covered}` : '';
  if (k === key) return;
  key = k; sock?.close(); sock = null; shape = ''; names = new Set();
  const box = $('meaning');
  if (!d) return;
  if (!kind) { plain(box, d); return; }
  if (kind === 'fm') station(box, null, hz); else beacon(box, null, hz);
  sock = connect(wsURL(`/api/decode?kind=${kind}&freq=${hz}`), { message: b => { const m = JSON.parse(b); if (m.error) return; kind === 'fm' ? station(box, m, hz) : beacon(box, m, hz); } });
}
function plain(box, d) {
  const f = d.hz / 1e6, a = about.find(x => f >= x[0] && f < x[1]) || [0, 0, bandAt(d.hz) || 'Unlisted territory', 'Nothing is known about this spot. Strong steady lines are often electronics nearby.'];
  const link = f > 136.6 && f < 137 ? ['Read these messages', 'text'] : f > 1088 && f < 1092 ? ['Take these messages apart', 'adsb'] : f >= 117.975 && f < 137 ? ['See all conversations', 'voice'] : null;
  box.replaceChildren(el('p', { class: 'kicker' }, d.known ? 'Your channel' : 'What is here'), el('h3', {}, d.known ? d.known.name : a[2]), el('p', {}, a[3]), ...(link ? [el('button', { type: 'button', onclick: () => $('ribbon-go').querySelector(`[data-key=${link[1]}]`).click() }, link[0], icon('right'))] : []), ...(d.covered ? [] : [el('p', { class: 'note' }, 'No radio is pointed here right now.')]));
}
const canvas = c => { const d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight; if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); } const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h); return [g, w, h]; };

/* ---- music ---- */

function station(box, m, hz) {
  if (shape !== 'fm') {
    shape = 'fm';
    box.replaceChildren(el('p', { class: 'kicker', 'data-term': 'rds' }, 'Music station'), el('h3', { id: 'mn-name' }), el('p', { id: 'mn-text', class: 'song' }), el('p', { id: 'mn-facts' }), el('canvas', { id: 'mn-mpx' }), el('p', { class: 'note' }, 'Everything a station sends at once: the sound, a tone that announces stereo, the difference between left and right, and the text.'));
  }
  // Some stations send the song in pieces where their name belongs.
  if (m?.name) names.add(m.name);
  text($('mn-name'), m?.call || (names.size === 1 ? m?.name : '') || `${mhz(hz, 1)} FM`);
  text($('mn-text'), m?.text || (m ? m.good > .2 ? 'Receiving the station text…' : 'This station sends no text, or it is too weak.' : 'Listening…'));
  text($('mn-facts'), m ? [m.genre, m.stereo ? 'Stereo' : 'Mono', m.call].filter(Boolean).join(', ') : '');
  if (!m) return;
  const v = typeof m.mpx === 'string' ? [...atob(m.mpx)].map(c => c.charCodeAt(0)) : m.mpx || [], [g, w, h] = canvas($('mn-mpx')), X = k => k / 80 * w, low = Math.min(...v.slice(130, 158)) - 6, tall = h - 34;
  const parts = [[0, 15.5, 'Sound', '#e76624'], [18, 20, '', '#d28e05'], [23, 53, 'Stereo difference', '#338ced'], [55, 59.5, 'Text', '#00a888']];
  for (const [a, b, name, color] of parts) {
    g.beginPath(); g.moveTo(X(a), tall);
    for (let i = Math.floor(a * 2); i <= Math.min(159, b * 2); i++) g.lineTo(X(i / 2), tall - Math.max(1, Math.min(tall - 4, (v[i] - low) / 110 * tall)));
    g.lineTo(X(b), tall); g.closePath(); g.fillStyle = color; g.globalAlpha = .75; g.fill(); g.globalAlpha = 1;
    g.fillRect(X(a), tall + 4, X(b) - X(a), 2); g.font = `11px ${SANS}`; g.textAlign = 'center'; g.fillStyle = '#a3b5b3'; if (name) g.fillText(name, Math.min(w - 14, X((a + b) / 2)), tall + 21);
  }
}

/* ---- beacons ---- */

function beacon(box, m, hz) {
  const n = (state.area?.navaids || []).filter(x => Math.abs(x.khz * 1000 - hz) < 6000 && x.khz >= 108000).sort((a, b) => a.distance - b.distance)[0], ils = m?.kind === 'ils', station = state.settings?.station, home = state.area?.home;
  const lat = station?.lat ?? home?.lat, lon = station?.lon ?? home?.lon;
  const expect = n && lat !== undefined ? ((bearing(n.lat, n.lon, lat, lon) - (state.area.declination || 0)) % 360 + 360) % 360 : null, off = n?.outages?.some(o => o.active);
  if (shape !== 'beacon') {
    shape = 'beacon';
    box.replaceChildren(el('p', { class: 'kicker', 'data-term': 'vor' }, 'Radio beacon'), el('h3', { id: 'mn-name' }), el('p', { id: 'mn-text' }), el('canvas', { id: 'mn-rose' }), el('p', { id: 'mn-facts' }), el('p', { id: 'mn-morse', 'data-tip': 'Beacons say their name in Morse code every few seconds, so that pilots know they are on the right one.' }));
  }
  text($('mn-name'), n ? `${n.name}` : ils ? 'Runway beam' : 'Unknown beacon');
  text($('mn-text'), off ? 'Announced as out of service.' : m?.radial !== undefined ? `You are on its ${deg(m.radial)} line.` : ils ? 'An instrument landing system. It shows aircraft the centre line of a runway.' : !m || m.signal < 24 ? 'Too weak here. Beacons need a clear view, and this antenna was built for something else.' : 'The carrier is there. Working out the direction takes up to half a minute…');
  text($('mn-facts'), [expect !== null && m?.radial !== undefined && `The map says ${deg(expect)}, ${Math.round(distance(n.lat, n.lon, lat, lon))} nm away`, m && `Signal ${Math.max(0, Math.round(m.signal))} dB`].filter(Boolean).join('. '));
  text($('mn-morse'), m?.ident ? `${m.ident} in Morse: ${m.morse}` : n?.ident ? `Its name is ${n.ident}` : '');
  const [g, w, h] = canvas($('mn-rose')), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 18;
  g.font = `11px ${SANS}`; g.textAlign = 'center'; g.textBaseline = 'middle';
  for (let a = 0; a < 360; a += 10) { const r = a * Math.PI / 180, long = a % 30 === 0, s = Math.sin(r), c = -Math.cos(r); g.strokeStyle = long ? '#5b706e' : '#2c3c42'; g.lineWidth = 1; g.beginPath(); g.moveTo(cx + s * R, cy + c * R); g.lineTo(cx + s * (R - (long ? 9 : 5)), cy + c * (R - (long ? 9 : 5))); g.stroke(); if (long) { g.fillStyle = a % 90 ? '#7f9392' : '#e4edeb'; g.fillText({ 0: 'N', 90: 'E', 180: 'S', 270: 'W' }[a] || a / 10, cx + s * (R + 11), cy + c * (R + 11)); } }
  const ray = (deg_, color, wide, dash) => { const r = deg_ * Math.PI / 180, x = cx + Math.sin(r) * (R - 12), y = cy - Math.cos(r) * (R - 12); g.setLineDash(dash); g.strokeStyle = color; g.lineWidth = wide; g.beginPath(); g.moveTo(cx, cy); g.lineTo(x, y); g.stroke(); g.setLineDash([]); return [x, y]; };
  if (expect !== null) ray(expect, '#7f9392', 1, [3, 4]);
  if (m?.radial !== undefined) { const [x, y] = ray(m.radial, '#5fe3f5', 2.5, []); g.shadowColor = '#5fe3f5'; g.shadowBlur = 12; g.fillStyle = '#eafcff'; g.beginPath(); g.arc(x, y, 5, 0, 7); g.fill(); g.shadowBlur = 0; }
  if (m?.signal >= 24) { g.strokeStyle = '#6fa8d8'; for (let k = 0; k < 3; k++) { const t = (performance.now() / 1800 + k / 3) % 1; g.globalAlpha = (1 - t) * .5; g.beginPath(); g.arc(cx, cy, 6 + t * (R - 14), 0, 7); g.stroke(); } g.globalAlpha = 1; }
  g.fillStyle = '#6fa8d8'; g.beginPath(); g.arc(cx, cy, 5, 0, 7); g.fill();
}
