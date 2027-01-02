// Weather: the header, and the panel with report, forecast, notices, runway
// wind and the wind measured by aircraft.
import { $, el, api, text, sync, ago, pad, deg, num } from './util.js';
import { state, on, emit, now, seconds, realNow } from './live.js';
import { components } from './geo.js';

let levels = null; // wind by altitude, measured by aircraft
let tab = 'metar';

const list = k => (state.status?.runways || []).filter(r => r[k] >= .15).sort((a, b) => b[k] - a[k]).map(r => r.runway);

export function header() {
  const w = state.weather, h = state.area?.home;
  text($('rwy-arr'), list('arrivals').join(' ') || '–');
  text($('rwy-dep'), list('departures').join(' ') || '–');
  const calm = w?.wind_kt === 0, dir = w?.wind_dir;
  text($('wx-wind'), w?.wind_kt === undefined ? '–' : calm ? 'CALM' : `${dir === undefined ? 'VRB' : pad(dir || 360, 3)}/${pad(w.wind_kt, 2)}${w.gust_kt ? 'G' + w.gust_kt : ''}`);
  $('wx-arrow').style.rotate = `${dir ?? 0}deg`;
  $('wx-arrow').style.visibility = calm || dir === undefined ? 'hidden' : '';
  text($('wx-qnh'), w?.qnh ? (w.qnh / 33.8639).toFixed(2) : '–');
  $('wx-qnh').title = w?.qnh ? `${Math.round(w.qnh)} hPa` : '';
  text($('wx-temp'), w?.temp_c === undefined ? '–' : `${Math.round(w.temp_c)}/${w.dew_c === undefined ? '–' : Math.round(w.dew_c)}`);
  text($('wx-cat'), w?.category || '–');
  $('wx-cat').className = `cat ${w?.category || ''}`;
  text($('notam-n'), String(w?.notams?.length || 0));
}

async function measure() {
  if ($('wx').hidden || tab !== 'winds') return;
  try { levels = (await api('GET', '/winds')).levels; } catch { /* shown already */ }
  draw();
}

const table = (head, rows) => el('table', {}, el('thead', {}, el('tr', {}, ...head.map(h => el('th', {}, h)))), el('tbody', {}, ...rows.map(r => el('tr', {}, ...r.map(c => el('td', {}, c))))));
const note = s => el('p', { class: 'note' }, s);
const summary = n => { // the readable part of a notice
  const e = /E\)([\s\S]*?)(?:\n?\s*F\)|$)/.exec(n);
  return { id: /^\s*(\S+\/\d+)/.exec(n)?.[1] || 'NOTAM', text: (e ? e[1] : n).replace(/\r/g, '').replace(/[ \t]+/g, ' ').replace(/\n /g, '\n').trim() };
};
const about = /RWY|RUNWAY/i, nav = /ILS|LOC|VOR|DME|NDB|RNAV|GNSS|APCH|SID|STAR|DEP\b/i;

function draw() {
  const box = $('wx-body'), w = state.weather, h = state.area?.home;
  if ($('wx').hidden) return;
  for (const b of document.querySelectorAll('#wx-tabs button')) b.setAttribute('aria-selected', b.dataset.tab === tab);
  if (!w || !h?.ident) { box.replaceChildren(note('No weather yet.')); return; }
  const kids = [];
  if (tab === 'metar') {
    kids.push(el('p', { class: 'raw' }, w.metar || ''));
    if (w.wind_kt !== undefined && w.wind_dir !== undefined) {
      const arr = list('arrivals'), dep = list('departures');
      kids.push(el('h3', {}, 'Wind on each runway'), table(['Runway', 'Along', 'Across', ''], h.runways.map(r => {
        const c = components(w.wind_dir, w.gust_kt || w.wind_kt, r.course);
        return [r, c];
      }).sort((a, b) => b[1].head - a[1].head).map(([r, c]) => [el('b', {}, r.name), el('span', { class: c.head < -.5 ? 'warn' : '' }, `${Math.abs(Math.round(c.head))} kt ${c.head < -.5 ? 'tail' : 'head'}`), `${Math.abs(Math.round(c.cross))} kt ${Math.abs(c.cross) < .5 ? '' : c.cross > 0 ? 'right' : 'left'}`, [arr.includes(r.name) && 'landing', dep.includes(r.name) && 'departing'].filter(Boolean).join(', ')])));
      if (w.gust_kt) kids.push(note('Worked out from the gusts.'));
    }
    kids.push(note(w.error ? `Last update failed: ${w.error}` : w.observed ? `Observed ${ago(realNow() - seconds(w.observed))} ago` : w.fetched ? 'No report available.' : 'Waiting for the first report.'));
  } else if (tab === 'taf') kids.push(el('p', { class: 'raw' }, w.taf ? w.taf.replace(/ (FM\d|BECMG|TEMPO|PROB|RMK)/g, '\n$1') : 'No forecast available.'));
  else if (tab === 'notam') {
    const all = (w.notams || []).map(summary), groups = [['Runways', n => about.test(n.text)], ['Navigation and procedures', n => nav.test(n.text)], ['Other', () => true]];
    for (const [title, test] of groups) {
      const hit = all.filter(n => !n.used && test(n));
      hit.forEach(n => { n.used = true; });
      if (hit.length) kids.push(el('h3', {}, `${title} (${hit.length})`), ...hit.map(n => el('article', { class: 'notam' }, el('b', {}, n.id), el('p', { class: 'raw' }, n.text))));
    }
    if (!all.length) kids.push(note('No notices.'));
  } else {
    kids.push(note('Measured in the last 30 minutes, within 100 nm, by aircraft that report heading and airspeed. Pressure altitude in hundreds of feet.'));
    kids.push(levels?.length ? table(['Altitude', 'From (true)', 'Wind', 'Temp', 'Samples', 'Aircraft', 'Newest'], [...levels].reverse().map(r => [`${pad(r.from / 100, 3)}–${pad(r.to / 100, 3)}`, deg(r.dir), `${r.kt} kt`, r.temp_c === undefined ? '–' : `${Math.round(r.temp_c)} °C`, String(r.samples), String(r.aircraft), `${ago(r.age_s)} ago`])) : note(levels ? 'No measurements yet.' : 'Loading…'));
  }
  const at = box.scrollTop;
  box.replaceChildren(...kids);
  box.scrollTop = at;
}

export function toggleWx(t) {
  const same = !$('wx').hidden && tab === t;
  tab = t;
  $('wx').hidden = same;
  if (!same) { // below its button, in every view
    const b = document.querySelector(`[data-wx=${t}]`).parentNode.getBoundingClientRect();
    $('wx').style.left = `${Math.max(8, Math.min(b.left, innerWidth - $('wx').offsetWidth - 8))}px`;
    emit('pop', 'wx');
  }
  for (const b of document.querySelectorAll('[data-wx]')) b.setAttribute('aria-expanded', !same && b.dataset.wx === t);
  $('wx-body').scrollTop = 0;
  draw();
  measure();
}
export const closeWx = () => $('wx').hidden ? false : (toggleWx(tab), true);

export function start() {
  on('pop', who => { if (who !== 'wx') closeWx(); });
  for (const b of document.querySelectorAll('[data-wx]')) b.onclick = () => toggleWx(b.dataset.wx);
  for (const b of document.querySelectorAll('#wx-tabs button')) b.onclick = () => { tab = b.dataset.tab; $('wx-body').scrollTop = 0; draw(); measure(); };
  $('wx-close').onclick = closeWx;
  on('weather runways', draw);
  setInterval(measure, 10000);
}
