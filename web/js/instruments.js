// Cockpit instruments for the selected aircraft: speed and altitude tapes and
// a compass, drawn from what it transmits. Pitch is never transmitted, so
// there is no artificial horizon.
import { pad } from './util.js';
import { wrap } from './geo.js';

const MONO = '"B612 Mono", ui-monospace, monospace';
const smooth = new WeakMap();

function fit(c) {
  const d = devicePixelRatio, w = c.clientWidth, h = c.clientHeight;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext('2d');
  g.setTransform(d, 0, 0, d, 0, 0);
  g.clearRect(0, 0, w, h);
  return [g, w, h];
}
const tri = (g, a, b, c, d, e, f) => { g.beginPath(); g.moveTo(a, b); g.lineTo(c, d); g.lineTo(e, f); g.closePath(); g.fill(); };

function tape(g, x, y, w, h, v, o) {
  g.save();
  g.fillStyle = '#10181b'; g.fillRect(x, y, w, h);
  const mid = y + h / 2, px = o.px, left = o.side === 'left';
  g.beginPath(); g.rect(x, y, w, h); g.clip();
  g.strokeStyle = '#7f9392'; g.fillStyle = '#c5d3d0'; g.font = `10px ${MONO}`; g.lineWidth = 1;
  g.textAlign = left ? 'right' : 'left';
  if (v !== undefined) {
    for (let k = Math.floor((v - h / 2 / px) / o.minor) * o.minor; k <= v + h / 2 / px; k += o.minor) {
      if (k < 0) continue;
      const ty = Math.round(mid - (k - v) * px) + .5, big = k % o.major === 0;
      g.beginPath(); g.moveTo(left ? x + w : x, ty); g.lineTo(left ? x + w - (big ? 7 : 4) : x + (big ? 7 : 4), ty); g.stroke();
      if (big && Math.abs(ty - mid) > 14) g.fillText(o.text(k), left ? x + w - 10 : x + 10, ty + 3.5);
    }
    if (o.bug !== undefined) { // selected on board: cyan, as on the flight deck
      const by = Math.max(y + 6, Math.min(y + h - 6, mid - (o.bug - v) * px));
      g.fillStyle = '#5fe3f5';
      left ? tri(g, x + w - 7, by, x + w, by - 5, x + w, by + 5) : tri(g, x + 7, by, x, by - 5, x, by + 5);
      g.strokeStyle = '#5fe3f5'; g.lineWidth = 1.5; g.strokeRect(left ? x + w - 2 : x, by - 7, 2, 14);
    }
  }
  g.restore();
  g.fillStyle = '#030607'; g.strokeStyle = '#e9f1ef'; g.lineWidth = 1;
  g.fillRect(x - .5, mid - 11, w + 1, 22); g.strokeRect(x - .5, mid - 11, w + 1, 22);
  g.fillStyle = '#58f08f'; g.font = `700 14px ${MONO}`; g.textAlign = 'center';
  g.fillText(v === undefined ? '– –' : o.big(v), x + w / 2, mid + 5);
  g.fillStyle = '#7f9392'; g.font = `9px ${MONO}`;
  g.fillText(o.title, x + w / 2, y - 5);
  if (o.foot) { g.fillStyle = o.footColor || '#7f9392'; g.fillText(o.foot, x + w / 2, y + h + 12); }
}

export function instruments(c, a, d, declination) {
  if (!c.clientWidth) return;
  const [g, w, h] = fit(c);
  // glide between reports like real tapes do
  const s = smooth.get(c)?.hex === a.hex ? smooth.get(c) : { hex: a.hex };
  smooth.set(c, s);
  const ease = (k, v, angle) => {
    if (v === undefined) return s[k] = undefined;
    if (s[k] === undefined) return s[k] = v;
    const diff = angle ? ((v - s[k]) % 360 + 540) % 360 - 180 : v - s[k];
    return s[k] = angle ? wrap(s[k] + diff * .15) : s[k] + diff * .15;
  };
  const top = 16, th = h - 34, tw = 54, ias = a.ias !== undefined;
  tape(g, 1, top, tw, th, ease('v', a.ias ?? a.gs), { side: 'left', px: 1.4, minor: 10, major: 20, title: ias ? 'IAS kt' : 'GS kt', text: String, big: v => String(Math.round(v)), foot: a.mach ? `M ${a.mach.toFixed(2)}` : ias && a.gs !== undefined ? `GS ${Math.round(a.gs)}` : '' });
  tape(g, w - tw - 16, top, tw, th, a.on_ground ? undefined : ease('alt', a.alt), { side: 'right', px: .11, minor: 100, major: 500, title: 'ALT ft', text: v => String(v), big: v => String(Math.round(v / 25) * 25), bug: a.sel_alt, foot: a.sel_alt === undefined ? '' : `SEL ${a.sel_alt}`, footColor: '#5fe3f5' });
  // vertical speed, 3000 ft/min full scale
  const vx = w - 11, mid = top + th / 2, vs = a.on_ground ? 0 : ease('vs', a.vrate);
  g.strokeStyle = '#5b6d6c'; g.lineWidth = 1;
  g.beginPath(); g.moveTo(vx, top); g.lineTo(vx, top + th);
  for (const k of [-3, -2, -1, 0, 1, 2, 3]) { const y = mid - k / 3 * (th / 2 - 3); g.moveTo(vx, y); g.lineTo(vx + 5, y); }
  g.stroke();
  if (vs !== undefined) { const y = mid - Math.max(-3000, Math.min(3000, vs)) / 3000 * (th / 2 - 3); g.fillStyle = Math.abs(vs) < 250 ? '#e9f1ef' : vs > 0 ? '#4fe08a' : '#ffb02e'; g.fillRect(vx + 1, Math.min(mid, y), 4, Math.max(1.5, Math.abs(y - mid))); }

  // compass, heading up if it is known
  const cx = (tw + w - tw - 16) / 2, cy = mid + 6, r = Math.min((w - 2 * tw - 40) / 2, th / 2 - 4);
  const track = a.track === undefined ? undefined : wrap(a.track - declination), hdg = a.heading ?? track;
  const up = ease('hdg', hdg, true);
  g.strokeStyle = '#7f9392'; g.fillStyle = '#c5d3d0'; g.font = `9px ${MONO}`; g.textAlign = 'center';
  if (up === undefined) { g.fillText('NO HEADING', cx, cy); return; }
  const at = (deg, rad) => { const k = (deg - up) * Math.PI / 180; return [cx + Math.sin(k) * rad, cy - Math.cos(k) * rad]; };
  g.beginPath();
  for (let k = 0; k < 360; k += 10) { g.moveTo(...at(k, r)); g.lineTo(...at(k, r - (k % 30 ? 4 : 7))); }
  g.moveTo(cx + r, cy); g.arc(cx, cy, r, 0, 7);
  g.stroke();
  for (let k = 0; k < 360; k += 30) { const [x, y] = at(k, r - 15); g.fillText({ 0: 'N', 90: 'E', 180: 'S', 270: 'W' }[k] || k / 10, x, y + 3); }
  if (track !== undefined) { // the way it really moves
    g.strokeStyle = '#4fe08a'; g.lineWidth = 1.5; g.beginPath(); g.moveTo(cx, cy); g.lineTo(...at(track, r - 1)); g.stroke();
    const [x, y] = at(track, r - 1); g.fillStyle = '#4fe08a'; g.beginPath(); g.moveTo(x, y - 5); g.lineTo(x + 4, y); g.lineTo(x, y + 5); g.lineTo(x - 4, y); g.fill();
  }
  if (d.windKt >= 3) { // arrow blowing the way the wind does
    const wd = wrap(d.windDir - declination), [x1, y1] = at(wd, r * .5), [x2, y2] = at(wd + 180, r * .5), k = Math.atan2(y2 - y1, x2 - x1);
    g.strokeStyle = g.fillStyle = '#5fe3f5'; g.lineWidth = 1.3; g.globalAlpha = .8;
    g.beginPath(); g.moveTo(x1, y1); g.lineTo(x2, y2); g.stroke();
    tri(g, x2, y2, x2 - 7 * Math.cos(k - .45), y2 - 7 * Math.sin(k - .45), x2 - 7 * Math.cos(k + .45), y2 - 7 * Math.sin(k + .45));
    g.globalAlpha = 1;
    g.textAlign = 'left'; g.fillText(`${pad(wd, 3)}/${Math.round(d.windKt)}`, cx - r - 2, top + 3); g.textAlign = 'center';
  }
  g.fillStyle = '#e9f1ef';
  tri(g, cx, cy - r - 1, cx - 5, cy - r - 8, cx + 5, cy - r - 8);
  g.save(); g.translate(cx, cy); // seen from behind, banked as reported
  if (a.roll !== undefined) g.rotate(a.roll * Math.PI / 180);
  g.strokeStyle = '#ffd042'; g.lineWidth = 2; g.beginPath(); g.moveTo(-15, 0); g.lineTo(-5, 0); g.lineTo(0, 4); g.lineTo(5, 0); g.lineTo(15, 0); g.stroke();
  g.restore();
  g.font = `700 11px ${MONO}`; g.fillStyle = a.heading === undefined ? '#4fe08a' : '#e9f1ef';
  g.fillText(`${a.heading === undefined ? 'TRK' : 'HDG'} ${pad(Math.round(hdg) % 360 || 360, 3)}`, cx, h - 4);
}

// profile draws height and speed over time.
export function profile(c, path, color) {
  const pts = (path || []).filter(p => p[3] !== null);
  c.hidden = pts.length < 4;
  if (c.hidden || !c.clientWidth) return;
  const [g, w, h] = fit(c), t0 = pts[0][0], t1 = pts[pts.length - 1][0], top = Math.ceil(Math.max(2000, ...pts.map(p => p[3])) / 5000 + .2) * 5000;
  const x = t => 34 + (t - t0) / (t1 - t0 || 1) * (w - 36), y = v => h - 14 - Math.max(0, v) / top * (h - 20);
  g.font = `9px ${MONO}`; g.fillStyle = '#7f9392'; g.strokeStyle = '#1e2a2e'; g.textAlign = 'right';
  for (const k of [0, .5, 1]) { const yy = Math.round(y(top * k)) + .5; g.beginPath(); g.moveTo(34, yy); g.lineTo(w, yy); g.stroke(); g.fillText(pad(top * k / 100, 3), 29, yy + 3); }
  const fast = Math.max(200, ...pts.map(p => p[4] || 0));
  g.strokeStyle = 'rgba(95,227,245,.45)'; g.lineWidth = 1; g.beginPath();
  pts.forEach((p, i) => { if (p[4] !== null) { const yy = h - 14 - p[4] / fast * (h - 24); i ? g.lineTo(x(p[0]), yy) : g.moveTo(x(p[0]), yy); } });
  g.stroke();
  g.lineWidth = 2;
  for (let i = 1; i < pts.length; i++) {
    if (pts[i][0] - pts[i - 1][0] > 90) continue;
    g.strokeStyle = color(pts[i][3]);
    g.beginPath(); g.moveTo(x(pts[i - 1][0]), y(pts[i - 1][3])); g.lineTo(x(pts[i][0]), y(pts[i][3])); g.stroke();
  }
  const zulu = t => new Date(t * 1000).toISOString().slice(11, 16);
  g.fillStyle = '#7f9392'; g.textAlign = 'left'; g.fillText(zulu(t0), 34, h - 2); g.textAlign = 'right'; g.fillText(`${zulu(t1)}Z`, w - 1, h - 2);
}
