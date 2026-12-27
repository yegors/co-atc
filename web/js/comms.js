// Channels, and the log of what was said and what happened.
import { $, el, icon, sync, text, mhz, clock } from './util.js';
import { state, on, choose, name } from './live.js';
import { audio } from './audio.js';
import { center } from './airspace.js';

let tab = 'said', query = '';
const said = new Map(), happened = new Map();

function drawChannels() {
  const groups = Map.groupBy(state.receivers.filter(r => !r.temp), r => r.group || 'Other');
  const loose = state.receivers.filter(r => r.temp);
  if (loose.length) groups.set('Tuned now', loose);
  sync($('channels'), [...groups], ([g]) => g, () => {
    const n = el('section', {}, el('header', {}, el('h3'), el('button', { type: 'button', class: 'listen' })), el('div', { class: 'chips' }));
    n.querySelector('button').onclick = () => { const ids = n.list.map(r => r.id); audio.set(ids, !ids.every(i => audio.listening.has(i))); };
    return n;
  }, (n, [g, list]) => {
    n.list = list.sort((a, b) => a.freq - b.freq);
    const all = list.every(r => audio.listening.has(r.id));
    text(n.querySelector('h3'), g);
    const b = n.querySelector('button');
    text(b, all ? 'Listening' : 'Listen');
    b.setAttribute('aria-pressed', all);
    b.setAttribute('aria-label', `Listen to all of ${g}`);
    sync(n.lastChild, n.list, r => r.id, r => {
      const c = el('button', { type: 'button', class: 'chip' }, el('i'), el('span'));
      c.onclick = () => audio.set(r.id, !audio.listening.has(r.id));
      return c;
    }, (c, r) => {
      const live = audio.listening.has(r.id);
      c.classList.toggle('open', r.open);
      c.classList.toggle('off', !r.source);
      c.setAttribute('aria-pressed', live);
      c.title = `${r.name} ${mhz(r.freq)}${r.source ? '' : ', no radio covers this frequency'}`;
      text(c.lastChild, mhz(r.freq).replace(/0$/, ''));
      c.firstChild.style.setProperty('--level', r.open ? Math.min(1, (r.signal - r.noise) / 35) : 0);
    });
  });
}

const plane = hex => {
  const a = state.aircraft.get(hex);
  return el('button', { type: 'button', class: 'plane', disabled: !a, onclick: () => { choose(hex); center(state.aircraft.get(hex)); } }, a ? name(a) : hex.toUpperCase());
};

function drawLog() {
  const list = tab === 'said' ? said : happened;
  const rows = [...list.values()].filter(r => !query || JSON.stringify([r.text, r.name, r.group, r.callsign, mhz(r.freq || 0)]).toLowerCase().includes(query)).sort((a, b) => b.id - a.id).slice(0, 200);
  $('log-empty').hidden = rows.length > 0;
  text($('log-empty'), query ? 'Nothing matches.' : tab === 'said' ? 'Nobody has spoken yet.' : 'No take-offs or landings yet.');
  sync($('log'), rows, r => tab + r.id, r => tab === 'said' ? saidRow(r) : eventRow(r), (n, r) => {
    if (tab !== 'said') return;
    const on = audio.clip === r.id, key = `${r.state}|${r.text}|${r.audio}|${on}`;
    if (n.key === key) return;
    n.key = key;
    const b = n.querySelector('button');
    b.replaceChildren(icon(on ? 'stop' : 'play'));
    b.disabled = !r.audio;
    b.title = r.audio ? 'Play' : 'The sound is no longer in memory';
    const words = n.querySelector('.words');
    words.replaceChildren(...(r.text ? [r.text, ...(r.aircraft || []).map(plane)] : r.state === 'pending' ? [el('em', {}, 'Transcribing…')] : r.state === 'failed' ? [el('em', {}, 'Could not transcribe')] : []));
    words.hidden = !words.childNodes.length;
  });
}

const saidRow = r => el('li', { class: 'said' },
  el('button', { type: 'button', class: 'tool', 'aria-label': 'Play', onclick: () => audio.replay(r.id) }),
  el('div', {}, el('p', { class: 'meta' }, el('b', {}, r.name), ` ${mhz(r.freq)} `, el('time', {}, clock(r.at)), ` ${r.seconds.toFixed(0)} s`), el('p', { class: 'words' })));

const eventRow = r => el('li', { class: `event ${r.kind}` }, el('time', {}, clock(r.at)),
  el('p', {}, r.text, r.inferred ? el('em', { title: 'Concluded from its path; the moment itself was not received' }, ' (inferred)') : null), r.hex ? plane(r.hex) : null);

function trim(m) { while (m.size > 500) m.delete(Math.min(...m.keys())); }

async function load() {
  const [t, e] = await Promise.all(['/api/transmissions?limit=200', '/api/events?limit=200'].map(u => fetch(u).then(r => r.json()).catch(() => [])));
  t.forEach(r => said.set(r.id, r));
  e.forEach(r => happened.set(r.id, r));
  drawLog();
}

export function start() {
  on('receivers receiver listening', drawChannels);
  on('online', () => state.online && load());
  on('clip', drawLog);
  on('transmission', t => { said.set(t.id, t); trim(said); if (tab === 'said') drawLog(); });
  on('event', e => { happened.set(e.id, e); trim(happened); if (tab === 'happened') drawLog(); });
  $('log-search').oninput = e => { query = e.target.value.trim().toLowerCase(); drawLog(); };
  for (const b of document.querySelectorAll('#log-tabs button')) b.onclick = () => {
    tab = b.dataset.tab;
    document.querySelectorAll('#log-tabs button').forEach(o => o.setAttribute('aria-selected', o === b));
    $('log').replaceChildren();
    drawLog();
  };
  $('volume').value = audio.volume;
  $('volume').oninput = e => audio.setVolume(+e.target.value);
}
