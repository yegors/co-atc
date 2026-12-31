// Who speaks on the radio now, and what was said, as a conversation. The
// server tells transmitters apart and, where it can, which aircraft they
// belong to; `how` says what that rests on.
import { el, icon, sync, text, mhz } from './util.js';
import { state, on, emit, choose, realNow, seconds } from './live.js';
import { audio } from './audio.js';
import { said } from './deck.js';
import { center } from './scope.js';
import { speaker } from './speakers.js';

/* ---- now ---- */

export const talking = new Map(); // aircraft → { freq, name, how, since } while it transmits
export const onChannel = new Map(); // receiver → { since, ... } while somebody does
let key = '';
function voices(list) {
  onChannel.clear();
  const now = new Map();
  for (const v of list) {
    const r = state.receivers.find(r => r.id === v.id);
    if (!r) continue;
    const s = { ...v, freq: r.freq, channel: r.name, group: r.group || 'Other', since: v.since ? seconds(v.since) : realNow() };
    onChannel.set(v.id, s);
    // On two channels at once: the one where it is heard best is where it speaks.
    if (v.from && !(now.get(v.from)?.snr >= v.snr)) now.set(v.from, s);
  }
  talking.clear();
  for (const [hex, s] of now) talking.set(hex, s);
  const k = [...onChannel].map(([id, s]) => `${id} ${s.since} ${s.tx} ${s.role} ${s.from} ${s.how}`).join();
  if (k !== key) { key = k; emit('talking'); }
}
export function start() { on('voices', voices); on('online', () => { if (!state.online) voices([]); }); }

/* ---- the conversation ---- */

export const basis = {
  said: 'Named in this transmission', number: 'Only the flight number was understood. It fits one aircraft in range',
  carrier: 'Not named here. Same transmitter as when this aircraft gave its callsign', order: 'Not named here. Taken from the order of the conversation',
};
export const sure = how => how === 'said' || !how;
const plane = (hex, label, how) => {
  const a = state.aircraft.get(hex);
  return el('button', { type: 'button', class: `plane${sure(how) ? '' : ' maybe'}`, disabled: !a, title: `${basis[how] || ''}${a ? '' : '. No longer in range'}`, onclick: e => { e.stopPropagation(); choose(hex); center(state.aircraft.get(hex)); } }, label || hex.toUpperCase());
};
// The parties of a transmission: "ATC → POE754", "POE754", "TX B".
function parties(t) {
  const v = speaker(t);
  if (t.role === 'atc') return [el('b', {}, 'ATC'), ...(t.to ? [el('i', {}, '→'), plane(t.to, t.to_name, t.how)] : [])];
  if (t.from) return [plane(t.from, t.from_name, t.how)];
  return [el('b', { title: t.role === 'aircraft' ? 'An aircraft that has not given its callsign yet' : 'Not known who this is' }, t.role === 'aircraft' ? `Aircraft, ${v.name}` : v.name)];
}
// draw keeps a list of transmissions, oldest first, at its end while the
// reader is there. `live` are those going on now.
export function draw(box, list, { channel = false, live = [], find = '' } = {}) {
  const scroll = box, end = scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight < 40, fresh = !box.childElementCount;
  // The same words over two channels are one line.
  const byId = new Map(list.map(t => [t.id, t])), also = new Map();
  for (const t of list) if (t.same && byId.has(t.same)) also.set(t.same, [...(also.get(t.same) || []), t.freq]);
  const rows = [...list.filter(t => !(t.same && byId.has(t.same))).sort((a, b) => seconds(a.at) - seconds(b.at)), ...live.map(s => ({ ...s, id: `live${s.id}`, live: true }))];
  sync(box, rows, t => t.id, t => {
    const n = el('li', {}, el('button', { type: 'button', class: 'tool' }), el('time'), el('div', { class: 'who' }), el('small'), el('p'));
    if (!t.live) n.firstChild.onclick = () => audio.replay(t.id);
    return n;
  }, (n, t) => {
    const [b, time, who, info, p] = n.children, on = audio.clip === t.id, v = speaker(t);
    if (t.live) text(info, `${Math.max(0, realNow() - t.since).toFixed(1)} s`);
    const k = `${t.state}|${t.text}|${t.audio}|${on}|${t.role}|${t.from}|${t.to}|${t.how}|${t.tx}|${v.color}|${v.name}|${also.get(t.id)}|${state.aircraft.has(t.from || t.to)}`;
    if (n.k === k) return;
    n.k = k;
    n.className = `${t.role === 'atc' ? 'atc' : t.role === 'aircraft' ? 'crew' : 'other'}${t.live ? ' live' : ''}${on ? ' playing' : ''}`;
    n.style.setProperty('--c', v.color);
    b.replaceChildren(icon(on ? 'stop' : 'play')); b.disabled = t.live || !t.audio; b.style.visibility = t.live ? 'hidden' : '';
    b.title = b.ariaLabel = t.audio ? on ? 'Stop' : 'Play' : 'The sound is no longer in memory';
    text(time, t.live ? 'NOW' : new Date(t.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }));
    who.replaceChildren(...parties(t), ...(channel ? [el('span', { class: 'cf' }, [t.freq, ...(also.get(t.id) || [])].map(f => mhz(f).replace(/0$/, '')).join(' + '))] : []));
    if (!t.live) text(info, `${t.seconds.toFixed(1)} s`);
    const words = t.live ? 'Transmitting' : t.text ? t.text : t.state === 'pending' ? 'Transcribing…' : t.state === 'failed' ? 'Could not transcribe' : '';
    text(p, words); p.hidden = !words; p.classList.toggle('faint', t.live || !t.text);
  });
  if (end || fresh) scroll.scrollTop = scroll.scrollHeight;
}
// Everything said on some channels, with what is being said now.
export const log = (test, max = 150) => [...said.values()].filter(test).sort((a, b) => seconds(b.at) - seconds(a.at)).slice(0, max);
export const nowOn = test => [...onChannel.values()].filter(test);
