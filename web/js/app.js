// Entry point: navigation and the top bar.
import { $, el, icon, text, ago, store } from './util.js';
import { state, on, start, now, seconds, choose } from './live.js';
import * as airspace from './airspace.js';
import * as strips from './strips.js';
import * as comms from './comms.js';
import * as radios from './radios.js';
import * as assistant from './assistant.js';
import * as settings from './settings.js';

const views = { airspace: ['Airspace', 'map'], radios: ['Radios', 'radio'], settings: ['Settings', 'settings'] };

function show(view) {
  if (!views[view]) view = 'airspace';
  document.body.dataset.view = view;
  document.title = `${views[view][0]} · co-atc`;
  for (const b of $('nav').children) b.setAttribute('aria-current', b.dataset.key === view ? 'page' : 'false');
  radios.show(view === 'radios');
  settings.show(view === 'settings');
}
for (const [k, [label, i]] of Object.entries(views)) $('nav').append(el('a', { href: '#' + k, 'data-key': k }, icon(i), el('span', {}, label)));
addEventListener('hashchange', () => show(location.hash.slice(1)));

function bar() {
  const s = state.status, w = state.weather;
  const list = k => (s?.runways || []).filter(r => r[k] >= .15).sort((a, b) => b[k] - a[k]).map(r => r.runway).join(' ');
  text($('rwy-arr'), list('arrivals') || '–');
  text($('rwy-dep'), list('departures') || '–');
  const wind = w?.wind_kt === undefined ? '' : w.wind_kt === 0 ? 'Calm' : `${w.wind_dir === undefined ? 'VRB' : String(w.wind_dir).padStart(3, '0') + '°'} ${w.wind_kt}${w.gust_kt ? 'G' + w.gust_kt : ''} kt`;
  $('wx').hidden = !wind;
  text($('wx-wind'), wind);
  text($('wx-qnh'), w?.qnh ? `${(w.qnh / 33.8639).toFixed(2)}″` : '');
  text($('wx-cat'), w?.category || '');
  $('wx-cat').className = `cat ${w?.category || ''}`;
  text($('utc'), new Date(now() * 1000).toISOString().slice(11, 19));

  const problems = [];
  if (!state.online) problems.push('Reconnecting…');
  else if (s) {
    if (!s.adsb.radio && !s.internet) problems.push('No ADS-B radio');
    for (const r of state.radios) if (r.enabled && r.health.state !== 'running' && r.health.state !== 'starting') problems.push(`${r.label || r.name}: ${r.health.state === 'missing' ? 'not connected' : r.health.error || r.health.state}`);
    if (s.speech_error) problems.push('Transcription paused');
  }
  const h = $('health');
  h.classList.toggle('bad', problems.length > 0);
  text(h.lastChild, problems[0] || `${s?.positions ?? 0} aircraft${s?.internet ? ' (internet)' : ''}`);
  h.title = problems.join('\n') || (s ? `${s.adsb.rate} messages a second, farthest aircraft ${s.range_nm} nm` : '');
}

function weather() {
  const w = state.weather, box = $('wx-pop');
  if (!w) return;
  const part = (t, body) => body ? [el('h3', {}, t), el('p', { class: 'raw' }, body)] : [];
  box.replaceChildren(...part('Report', w.metar), ...part('Forecast', w.taf?.replace(/ (FM\d|BECMG|TEMPO|PROB|RMK)/g, '\n$1')),
    ...(w.notams?.length ? [el('details', {}, el('summary', {}, `${w.notams.length} notices (NOTAM)`), ...w.notams.map(n => el('p', { class: 'raw' }, n)))] : []),
    el('p', { class: 'note' }, w.error ? `Last update failed: ${w.error}` : w.fetched ? `Fetched ${ago(now() - seconds(w.fetched))} ago` : ''));
}

// Side panels fold away; the choice is remembered. A phone has room for one.
const narrow = matchMedia('(max-width: 900px)'), folds = {};
for (const side of ['left', 'right']) {
  const b = $(`fold-${side}`), key = `panel-${side}`;
  const set = open => {
    document.body.classList.toggle(`no-${side}`, !open);
    b.replaceChildren(icon(open === (side === 'left') ? 'left' : 'right'));
    b.setAttribute('aria-expanded', open);
    if (!narrow.matches) store(key, open);
    if (open && narrow.matches) folds[side === 'left' ? 'right' : 'left']?.(false);
  };
  folds[side] = set;
  set(narrow.matches ? side === 'right' : store(key) ?? true);
  b.onclick = () => set(document.body.classList.contains(`no-${side}`));
}

addEventListener('keydown', e => {
  if (e.target.matches('input, textarea, select') || e.ctrlKey || e.metaKey) return;
  if (e.key === 'Escape') choose(null);
  if (e.key === '/' && document.body.dataset.view === 'airspace') { e.preventDefault(); $('search').focus(); }
});

narrow.onchange = () => { folds.left(!narrow.matches && (store('panel-left') ?? true)); folds.right(narrow.matches || (store('panel-right') ?? true)); };
on('weather', weather);
on('area', a => { text($('station'), a.home.ident ? a.home.iata || a.home.ident : ''); $('station').title = a.home.name || ''; $('welcome').hidden = !!a.home.ident; });
airspace.start();
strips.start();
comms.start();
radios.start();
assistant.start();
settings.start();
show(location.hash.slice(1));
start();
bar();
setInterval(bar, 500);
