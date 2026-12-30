// What the tuned signal says about itself: RDS of a broadcast station, radial
// and ident of a VOR, tones of a localizer. Only what the decoder reads off the
// air at this moment is shown. Nothing here comes from a database.
import { $, el, text, connect, wsURL, deg } from './util.js';
import { go } from './radios.js';

const SANS = 'B612, system-ui, sans-serif', FRESH = 1500; // ms a reading counts as current
export const stations = new Map(); // frequency → call sign from RDS
let key = '', sock = null, shape = '', names = new Set(), since = 0, last = null, lastAt = 0, kind = '', at = 0, box;

// show follows the dial. d is null while the page is closed.
export function show(d) {
  const hz = d?.hz || 0, what = !d || !d.covered ? '' : hz >= 87.5e6 && hz < 108e6 && d.mode === 'wfm' ? 'fm' : hz >= 108e6 && hz < 118e6 ? 'beacon' : '';
  const link = !d || what ? null : hz > 136.6e6 && hz < 137e6 ? ['Open Datalink', 'datalink'] : hz > 1088e6 && hz < 1092e6 ? ['Open ADS-B', 'adsb'] : null;
  const k = what ? `${what} ${hz} ${d.radio}` : link?.[1] || '';
  if (k === key) return;
  key = k; sock?.close(); sock = null; shape = ''; names = new Set(); since = performance.now(); last = null; lastAt = 0; kind = what; at = hz;
  box = $('meaning'); box.className = what;
  box.replaceChildren(...(link ? [el('button', { type: 'button', onclick: () => go(link[1]) }, link[0])] : []));
  if (!what) return;
  draw(null);
  sock = connect(wsURL(`/api/decode?kind=${what}&freq=${hz}&radio=${encodeURIComponent(d.radio)}`), { message: b => { const m = JSON.parse(b); if (m.error) return; last = m; lastAt = performance.now(); } });
}
// draw runs with the meter. level is what the radio measures there, or null.
export function draw(level) {
  if (!kind) return;
  const m = last && performance.now() - lastAt < FRESH ? last : null;
  kind === 'fm' ? station(box, m, at, level) : beacon(box, m);
}
const canvas = c => { const d = devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight; if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); } const g = c.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h); return [g, w, h]; };

/* ---- music ---- */

function station(box, m, hz, level) {
  if (shape !== 'fm') {
    shape = 'fm';
    box.replaceChildren(el('h3', { id: 'mn-name', 'data-term': 'rds' }), el('p', { id: 'mn-text', class: 'song' }), el('p', { id: 'mn-facts' }), el('canvas', { id: 'mn-mpx', 'data-tip': 'Baseband 0 to 80 kHz, as received: mono, 19 kHz pilot, stereo difference, RDS' }));
  }
  const on = m && level?.carrier, data = on && m.good > .2;
  if (data && m.call) stations.set(hz, m.call);
  // Some stations send the song in pieces where their name belongs.
  if (data && m.name) names.add(m.name);
  text($('mn-name'), data ? m.call || (names.size === 1 && performance.now() - since > 12e3 ? m.name : '') || 'RDS' : on ? 'FM station' : 'No station');
  text($('mn-text'), data ? m.text || 'RDS received, no radio text yet' : on ? 'No RDS received' : !m || !level ? 'Waiting for the radio' : 'Only noise on this frequency');
  text($('mn-facts'), on ? [data && m.genre, m.stereo ? `Stereo, pilot ${m.pilot.toFixed(1)} kHz` : 'Mono, no pilot'].filter(Boolean).join(', ') : '');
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

function beacon(box, m) {
  if (shape !== 'beacon') {
    shape = 'beacon';
    box.replaceChildren(el('canvas', { id: 'mn-rose' }), el('h3', { id: 'mn-name', 'data-term': 'vor' }), el('p', { id: 'mn-text' }), el('p', { id: 'mn-facts', 'data-tip': 'Depth of the navigation signals on the carrier. A VOR sends 30% of each' }), el('p', { id: 'mn-morse', 'data-tip': 'Morse on a 1020 Hz tone, decoded from this signal. Shown once it was heard twice' }));
  }
  const vor = m?.kind === 'vor', ils = m?.kind === 'ils', pc = v => `${Math.round(v * 100)}%`, known = m?.radial !== undefined;
  box.classList.toggle('bare', !vor);
  text($('mn-name'), vor ? 'VOR' : ils ? 'ILS localizer' : 'No beacon decoded');
  text($('mn-text'), known ? `Radial ${deg(m.radial)}` : vor ? 'Radial not readable yet' : ils ? `DDM ${Math.abs(m.ddm ?? 0).toFixed(3)}, ${(m.ddm ?? 0) > 0 ? '90' : '150'} Hz side` : !m ? 'Waiting for the radio' : m.signal < 24 ? 'No carrier strong enough to read' : 'Carrier received, but no VOR or ILS signals on it');
  text($('mn-facts'), vor ? `Depth: AM ${pc(m.var)}${m.ref ? `, FM ${pc(m.ref)}` : ''}` : ils ? `90 Hz ${pc(m.m90)}, 150 Hz ${pc(m.m150)}` : '');
  text($('mn-morse'), m?.ident ? `Ident ${m.ident}  ${m.morse}, ${m.ident_age < 5 ? 'now' : `${Math.round(m.ident_age)} s ago`}` : vor || ils ? 'Ident not received' : '');
  if (!vor) return;
  const [g, w, h] = canvas($('mn-rose')), cx = w / 2, cy = h / 2, R = Math.min(w, h) / 2 - 18;
  g.font = `11px ${SANS}`; g.textAlign = 'center'; g.textBaseline = 'middle';
  for (let a = 0; a < 360; a += 10) { const r = a * Math.PI / 180, long = a % 30 === 0, s = Math.sin(r), c = -Math.cos(r); g.strokeStyle = long ? '#5b706e' : '#2c3c42'; g.lineWidth = 1; g.beginPath(); g.moveTo(cx + s * R, cy + c * R); g.lineTo(cx + s * (R - (long ? 9 : 5)), cy + c * (R - (long ? 9 : 5))); g.stroke(); if (long) { g.fillStyle = a % 90 ? '#7f9392' : '#e4edeb'; g.fillText({ 0: 'N', 90: 'E', 180: 'S', 270: 'W' }[a] || a / 10, cx + s * (R + 11), cy + c * (R + 11)); } }
  if (known) { const r = m.radial * Math.PI / 180, x = cx + Math.sin(r) * (R - 12), y = cy - Math.cos(r) * (R - 12); g.strokeStyle = g.fillStyle = '#5fe3f5'; g.lineWidth = 2.5; g.beginPath(); g.moveTo(cx, cy); g.lineTo(x, y); g.stroke(); g.beginPath(); g.arc(x, y, 4.5, 0, 7); g.fill(); }
  g.fillStyle = '#6fa8d8'; g.beginPath(); g.arc(cx, cy, 4, 0, 7); g.fill();
}
