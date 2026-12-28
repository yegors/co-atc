// What is known about the tuned frequency: RDS of a broadcast station, radial
// and ident of a VOR, or the use of the band.
import { $, el, text, connect, wsURL, mhz, deg } from './util.js';
import { state } from './live.js';
import { distance, bearing } from './geo.js';
import { bandAt } from './waterfall.js';
import { go } from './radios.js';

const SANS = 'B612, system-ui, sans-serif';
export const stations = new Map(); // frequency → call sign from RDS
let key = '', sock = null, shape = '', names = new Set(), since = 0;
const about = [
  [.19, .535, 'AM carrier keyed with a Morse ident', 'NDB, airport locators'], [.535, 1.705, 'AM, 10 kHz channels', 'Broadcast'], [2.85, 22, 'USB, SELCAL', 'Oceanic control, VOLMET, HFDL'],
  [87.5, 108, 'Wide FM, 200 kHz channels, RDS on 57 kHz', 'Broadcast'], [108, 112, 'AM, 50 kHz channels. Localizers on odd 100 kHz', 'ILS localizer, terminal VOR, ATIS'], [112, 117.975, 'AM, 50 kHz channels, 30 Hz AM and FM on 9960 Hz', 'VOR, some with voice'],
  [117.975, 136.6, 'AM, 25 kHz channels (8.33 kHz in Europe)', 'Air traffic control, ATIS, company'], [136.6, 137, 'VDL mode 2, D8PSK, 31.5 kbit/s', 'ACARS over AVLC, CPDLC'], [137, 138, 'LRPT, 72 kbaud QPSK', 'Meteor-M, on passes only'], [144, 148, 'FM, SSB, CW, APRS on 144.390', 'Amateur'],
  [156, 162.025, 'Narrow FM, 25 kHz channels. Channel 16 on 156.800', 'Marine, AIS on 161.975 and 162.025'], [162.4, 162.56, 'Narrow FM, 7 channels', 'Environment Canada and NOAA weather'], [225, 400, 'AM, 25 kHz channels. Guard on 243.000', 'Military air, SATCOM downlinks'], [328.6, 335.4, 'AM, paired with the localizer', 'ILS glide slope'],
  [406, 406.1, 'BPSK bursts', 'Emergency locator beacons'], [420, 450, 'FM, DMR, SSB', 'Amateur'], [462.5, 467.8, 'Narrow FM', 'FRS and GMRS handhelds'], [960, 1215, 'Pulse pairs, 1 MHz channels', 'DME, TACAN, secondary radar on 1030 and 1090'], [1525, 1559, 'QPSK and BPSK', 'Inmarsat, Aero ACARS on 1545'], [1559, 1610, 'Spread spectrum, below the noise', 'GPS L1, Galileo E1, GLONASS'],
];

// show follows the dial. d is null while the page is closed.
export function show(d) {
  const hz = d?.hz || 0, kind = !d || !d.covered ? '' : hz >= 87.5e6 && hz < 108e6 && d.mode === 'wfm' ? 'fm' : hz >= 108e6 && hz < 118e6 ? 'beacon' : '';
  const k = d ? `${kind} ${kind ? hz : bandAt(hz)} ${d.known?.id || ''} ${d.covered}` : '';
  if (k === key) return;
  key = k; sock?.close(); sock = null; shape = ''; names = new Set(); since = performance.now();
  const box = $('meaning');
  box.className = kind;
  if (!d) { box.replaceChildren(); return; }
  if (!kind) { plain(box, d); return; }
  if (kind === 'fm') station(box, null, hz); else beacon(box, null, hz);
  sock = connect(wsURL(`/api/decode?kind=${kind}&freq=${hz}`), { message: b => { const m = JSON.parse(b); if (m.error) return; kind === 'fm' ? station(box, m, hz) : beacon(box, m, hz); } });
}
function plain(box, d) {
  if (d.known) { box.replaceChildren(); return; }
  const f = d.hz / 1e6, a = about.find(x => f >= x[0] && f < x[1]), row = (k, v) => el('div', {}, el('dt', {}, k), el('dd', {}, v));
  const link = f > 136.6 && f < 137 ? ['Open Datalink', 'datalink'] : f > 1088 && f < 1092 ? ['Open ADS-B', 'adsb'] : null;
  box.replaceChildren(...(a ? [el('dl', { class: 'kv2' }, row('Use', a[3]), row('Signals', a[2]))] : []), ...(link ? [el('button', { type: 'button', onclick: () => go(link[1]) }, link[0])] : []));
}
const canvas = c => { const d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight; if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); } const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h); return [g, w, h]; };

/* ---- music ---- */

function station(box, m, hz) {
  if (shape !== 'fm') {
    shape = 'fm';
    box.replaceChildren(el('h3', { id: 'mn-name', 'data-term': 'rds' }), el('p', { id: 'mn-text', class: 'song' }), el('p', { id: 'mn-facts' }), el('canvas', { id: 'mn-mpx', 'data-tip': 'Baseband 0 to 80 kHz: mono, 19 kHz pilot, stereo difference, RDS' }));
  }
  if (m?.call) stations.set(hz, m.call);
  // Some stations send the song in pieces where their name belongs.
  if (m?.name) names.add(m.name);
  text($('mn-name'), m?.call || (names.size === 1 && performance.now() - since > 12e3 ? m?.name : '') || `${mhz(hz, 1)} FM`);
  text($('mn-text'), m?.text || (m ? m.good > .2 ? 'RDS locked, waiting for radio text' : 'No RDS' : 'Decoding…'));
  text($('mn-facts'), m ? [m.genre, m.stereo ? 'Stereo pilot' : 'Mono'].filter(Boolean).join(', ') : '');
  if (!m) return;
  const v = typeof m.mpx === 'string' ? [...atob(m.mpx)].map(c => c.charCodeAt(0)) : m.mpx || [], [g, w, h] = canvas($('mn-mpx')), X = k => k / 80 * w, low = Math.min(...v.slice(130, 158)) - 6, tall = h - 34;
  const parts = [[0, 15.5, 'L+R', '#e76624'], [18, 20, '', '#d28e05'], [23, 53, 'L−R', '#338ced'], [55, 59.5, 'RDS', '#00a888']];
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
    box.replaceChildren(el('canvas', { id: 'mn-rose' }), el('h3', { id: 'mn-name', 'data-term': 'vor' }), el('p', { id: 'mn-text' }), el('p', { id: 'mn-facts' }), el('p', { id: 'mn-morse', 'data-tip': 'Ident, 1020 Hz tone' }));
  }
  text($('mn-name'), n ? `${n.name}` : ils ? 'ILS localizer' : 'Unlisted station');
  text($('mn-text'), off ? 'NOTAM: out of service' : m?.radial !== undefined ? `Radial ${deg(m.radial)} measured` : ils ? '90 and 150 Hz tones found' : !m || m.signal < 24 ? 'Carrier too weak to decode' : 'Carrier found, measuring the radial (up to 30 s)');
  text($('mn-facts'), [expect !== null && m?.radial !== undefined && `Expected ${deg(expect)}, distance ${Math.round(distance(n.lat, n.lon, lat, lon))} nm`, m && `SNR ${Math.max(0, Math.round(m.signal))} dB`].filter(Boolean).join('. '));
  text($('mn-morse'), m?.ident ? `Ident ${m.ident}  ${m.morse}` : n?.ident ? `Published ident ${n.ident}` : '');
  const [g, w, h] = canvas($('mn-rose')), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 18;
  g.font = `11px ${SANS}`; g.textAlign = 'center'; g.textBaseline = 'middle';
  for (let a = 0; a < 360; a += 10) { const r = a * Math.PI / 180, long = a % 30 === 0, s = Math.sin(r), c = -Math.cos(r); g.strokeStyle = long ? '#5b706e' : '#2c3c42'; g.lineWidth = 1; g.beginPath(); g.moveTo(cx + s * R, cy + c * R); g.lineTo(cx + s * (R - (long ? 9 : 5)), cy + c * (R - (long ? 9 : 5))); g.stroke(); if (long) { g.fillStyle = a % 90 ? '#7f9392' : '#e4edeb'; g.fillText({ 0: 'N', 90: 'E', 180: 'S', 270: 'W' }[a] || a / 10, cx + s * (R + 11), cy + c * (R + 11)); } }
  const ray = (deg_, color, wide, dash) => { const r = deg_ * Math.PI / 180, x = cx + Math.sin(r) * (R - 12), y = cy - Math.cos(r) * (R - 12); g.setLineDash(dash); g.strokeStyle = color; g.lineWidth = wide; g.beginPath(); g.moveTo(cx, cy); g.lineTo(x, y); g.stroke(); g.setLineDash([]); return [x, y]; };
  if (expect !== null) ray(expect, '#7f9392', 1, [3, 4]);
  if (m?.radial !== undefined) { const [x, y] = ray(m.radial, '#5fe3f5', 2.5, []); g.shadowColor = '#5fe3f5'; g.shadowBlur = 12; g.fillStyle = '#eafcff'; g.beginPath(); g.arc(x, y, 5, 0, 7); g.fill(); g.shadowBlur = 0; }
  if (m?.signal >= 24) { g.strokeStyle = '#6fa8d8'; for (let k = 0; k < 3; k++) { const t = (performance.now() / 1800 + k / 3) % 1; g.globalAlpha = (1 - t) * .5; g.beginPath(); g.arc(cx, cy, 6 + t * (R - 14), 0, 7); g.stroke(); } g.globalAlpha = 1; }
  g.fillStyle = '#6fa8d8'; g.beginPath(); g.arc(cx, cy, 5, 0, 7); g.fill();
}
