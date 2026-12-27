// Geometry and the figures derived from what aircraft report.

const R = Math.PI / 180;
export const wrap = d => ((d % 360) + 360) % 360;
// turn is the shortest way from one direction to another, right positive.
export const turn = (from, to) => { const d = wrap(to - from); return d > 180 ? d - 360 : d; };

export function distance(lat1, lon1, lat2, lon2) { // nm
  const a = Math.sin((lat2 - lat1) * R / 2) ** 2 + Math.cos(lat1 * R) * Math.cos(lat2 * R) * Math.sin((lon2 - lon1) * R / 2) ** 2;
  return 2 * Math.asin(Math.min(1, Math.sqrt(a))) * 3440.065;
}
export function bearing(lat1, lon1, lat2, lon2) {
  const d = (lon2 - lon1) * R, y = Math.sin(d) * Math.cos(lat2 * R);
  return wrap(Math.atan2(y, Math.cos(lat1 * R) * Math.sin(lat2 * R) - Math.sin(lat1 * R) * Math.cos(lat2 * R) * Math.cos(d)) / R);
}
export function project(lat, lon, brg, nm) {
  const d = nm / 3440.065, b = brg * R, p = lat * R;
  const q = Math.asin(Math.sin(p) * Math.cos(d) + Math.cos(p) * Math.sin(d) * Math.cos(b));
  return [q / R, lon + Math.atan2(Math.sin(b) * Math.sin(d) * Math.cos(p), Math.cos(d) - Math.sin(p) * Math.sin(q)) / R];
}

// components splits a wind into headwind (+) and crosswind from the right (+).
export function components(dir, kt, course) {
  const r = turn(course, dir) * R;
  return { head: kt * Math.cos(r), cross: kt * Math.sin(r) };
}

// derive works out what the aircraft does not say itself. Unknown stays undefined.
export function derive(a, declination = 0) {
  const d = {};
  if (a.heading !== undefined) d.heading = wrap(a.heading + declination); // true
  if (a.track !== undefined && d.heading !== undefined) d.drift = turn(d.heading, a.track);
  if (a.gs > 40 && a.tas > 40 && a.track !== undefined && d.heading !== undefined && Math.abs(a.roll ?? 0) < 8 && Math.abs(d.drift) < 45) {
    // Wind is the difference between movement over ground and through the air.
    const x = a.gs * Math.sin(a.track * R) - a.tas * Math.sin(d.heading * R);
    const y = a.gs * Math.cos(a.track * R) - a.tas * Math.cos(d.heading * R);
    d.windKt = Math.hypot(x, y);
    d.windDir = wrap(Math.atan2(-x, -y) / R);
    const c = components(d.windDir, d.windKt, a.track);
    d.head = c.head; d.cross = c.cross;
  }
  if (a.tas > 150 && a.mach > .3) {
    d.oat = (a.tas / a.mach / 38.967854) ** 2 - 273.15;
    if (a.alt !== undefined) d.isa = d.oat - Math.max(-56.5, 15 - 1.98 * a.alt / 1000);
  }
  if (a.vrate !== undefined && a.gs > 40 && !a.on_ground) {
    d.angle = Math.atan2(a.vrate, a.gs * 101.2686) / R;
    d.gradient = a.vrate * 60 / a.gs;
  }
  if (a.sel_alt !== undefined && a.alt !== undefined && a.vrate && Math.abs(a.vrate) > 200 && Math.sign(a.sel_alt - a.alt) === Math.sign(a.vrate) && Math.abs(a.sel_alt - a.alt) > 200) d.levelIn = (a.sel_alt - a.alt) / a.vrate * 60;
  d.turnRate = Math.abs(a.roll ?? 0) > 3 && (a.tas || a.gs) > 60 ? 1091 * Math.tan(a.roll * R) / (a.tas || a.gs) : a.turning;
  return d;
}

// predict follows the present turn and climb. Turns are assumed to end after
// 40 seconds and climbs at the altitude selected on board.
export function predict(a, lat, lon, seconds, step = 5) {
  if (a.track === undefined || !(a.gs > 30)) return [];
  const out = [];
  let trk = a.track, alt = a.alt, rate = derive(a).turnRate || 0;
  if (Math.abs(rate) < .25) rate = 0;
  rate = Math.max(-4, Math.min(4, rate));
  for (let t = step; t <= seconds; t += step) {
    if (t <= 40) trk += rate * step;
    [lat, lon] = project(lat, lon, trk, a.gs * step / 3600);
    if (alt !== undefined && a.vrate) {
      const next = alt + a.vrate * step / 60, s = a.sel_alt;
      alt = s !== undefined && (s - alt) * (s - next) <= 0 ? s : Math.max(0, next);
    }
    out.push([t, lat, lon, alt]);
  }
  return out;
}

// closest finds how near two aircraft will come if both carry on as they are.
export function closest(a, b) {
  const k = Math.cos(a.lat * R) * 60;
  const x = (b.lon - a.lon) * k, y = (b.lat - a.lat) * 60;
  const v = o => o.gs > 0 && o.track !== undefined ? [o.gs * Math.sin(o.track * R) / 3600, o.gs * Math.cos(o.track * R) / 3600] : [0, 0];
  const [ax, ay] = v(a), [bx, by] = v(b), vx = bx - ax, vy = by - ay, vv = vx * vx + vy * vy;
  const t = vv > 1e-9 ? Math.max(0, -(x * vx + y * vy) / vv) : 0;
  const high = (o, s) => {
    if (o.alt === undefined) return undefined;
    const h = o.alt + (o.vrate || 0) * s / 60, sel = o.sel_alt;
    return sel !== undefined && (sel - o.alt) * (sel - h) <= 0 ? sel : h;
  };
  const gap = s => { const p = high(a, s), q = high(b, s); return p === undefined || q === undefined ? undefined : q - p; };
  return { t, now: Math.hypot(x, y), near: Math.hypot(x + vx * t, y + vy * t), vertical: gap(0), verticalNear: gap(t) };
}

// wake category letters as used between controllers.
export function wake(a) {
  if (/^A38/.test(a.type || '')) return 'J';
  if (a.category === 'A5' || /^(B74|B77|B78|A33|A34|A35|B76|MD11|A30|A31[0]|IL|C17|C5|KC)/.test(a.type || '')) return 'H';
  if (a.category === 'A1' || /^(C1[5-8]|C20|PA|SR2|DA[24]|BE3|P28)/.test(a.type || '')) return 'L';
  return 'M';
}
export function spacingNeeded(ahead, behind) {
  const a = wake(ahead), b = wake(behind);
  if (a === 'J') return { J: 4, H: 6, M: 7, L: 8 }[b];
  if (a === 'H') return { J: 4, H: 4, M: 5, L: 6 }[b];
  return a === 'M' && b === 'L' ? 4 : 3;
}

// Blocks of aircraft addresses by country, ICAO Annex 10 Volume III.
const blocks = [['a00000', 'afffff', 'United States'], ['c00000', 'c3ffff', 'Canada'], ['0d0000', '0d7fff', 'Mexico'], ['400000', '43ffff', 'United Kingdom'], ['380000', '3bffff', 'France'], ['3c0000', '3fffff', 'Germany'],
  ['300000', '33ffff', 'Italy'], ['340000', '37ffff', 'Spain'], ['480000', '487fff', 'Netherlands'], ['440000', '447fff', 'Austria'], ['448000', '44ffff', 'Belgium'], ['458000', '45ffff', 'Denmark'], ['460000', '467fff', 'Finland'],
  ['468000', '46ffff', 'Greece'], ['470000', '477fff', 'Hungary'], ['478000', '47ffff', 'Norway'], ['488000', '48ffff', 'Poland'], ['490000', '497fff', 'Portugal'], ['498000', '49ffff', 'Czechia'], ['4a0000', '4a7fff', 'Romania'],
  ['4a8000', '4affff', 'Sweden'], ['4b0000', '4b7fff', 'Switzerland'], ['4b8000', '4bffff', 'Türkiye'], ['4ca000', '4cafff', 'Ireland'], ['4cc000', '4ccfff', 'Iceland'], ['4d0000', '4d03ff', 'Luxembourg'], ['4d2000', '4d2fff', 'Malta'],
  ['508000', '50ffff', 'Ukraine'], ['100000', '1fffff', 'Russia'], ['010000', '017fff', 'Egypt'], ['020000', '027fff', 'Morocco'], ['008000', '00ffff', 'South Africa'], ['040000', '040fff', 'Ethiopia'], ['06a000', '06afff', 'Qatar'],
  ['710000', '717fff', 'Saudi Arabia'], ['718000', '71ffff', 'South Korea'], ['738000', '73ffff', 'Israel'], ['740000', '747fff', 'Jordan'], ['750000', '757fff', 'Malaysia'], ['758000', '75ffff', 'Philippines'], ['760000', '767fff', 'Pakistan'],
  ['768000', '76ffff', 'Singapore'], ['780000', '7bffff', 'China'], ['7c0000', '7fffff', 'Australia'], ['800000', '83ffff', 'India'], ['840000', '87ffff', 'Japan'], ['880000', '887fff', 'Thailand'], ['888000', '88ffff', 'Vietnam'], ['896000', '896fff', 'United Arab Emirates'],
  ['c80000', 'c87fff', 'New Zealand'], ['e00000', 'e3ffff', 'Argentina'], ['e40000', 'e7ffff', 'Brazil'], ['e80000', 'e80fff', 'Chile'], ['0ac000', '0acfff', 'Colombia'], ['0b0000', '0b0fff', 'Cuba'], ['0be000', '0befff', 'Jamaica'], ['0c2000', '0c2fff', 'Panama']];
export const country = hex => blocks.find(b => hex >= b[0] && hex <= b[1])?.[2];

// Morse code of navaid identifiers.
const morse = { A: '·–', B: '–···', C: '–·–·', D: '–··', E: '·', F: '··–·', G: '––·', H: '····', I: '··', J: '·–––', K: '–·–', L: '·–··', M: '––', N: '–·', O: '–––', P: '·––·', Q: '––·–', R: '·–·', S: '···', T: '–', U: '··–', V: '···–', W: '·––', X: '–··–', Y: '–·––', Z: '––··', 0: '–––––', 1: '·––––', 2: '··–––', 3: '···––', 4: '····–', 5: '·····', 6: '–····', 7: '––···', 8: '–––··', 9: '––––·' };
export const inMorse = s => [...s.toUpperCase()].map(c => morse[c] || '').join('  ');
