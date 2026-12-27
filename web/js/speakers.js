// Tells voices on a channel apart by how far their transmitters are off
// frequency. See the explanation `speaker` in tip.js.
import { on, seconds } from './live.js';
import { said } from './deck.js';

// Colours for voices, checked for colour-blind readers on this background.
export const colors = ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23'];
const OTHER = '#8c999b', near = 24, forget = 2400;
let cache = null, size = -1;

function build() {
  const out = new Map(), pool = colors.slice(1), byFreq = Map.groupBy([...said.values()].sort((a, b) => a.id - b.id), t => t.freq);
  for (const [freq, list] of byFreq) {
    const voices = [];
    for (const t of list) {
      if (!t.offset) continue; // unknown
      const at = seconds(t.at);
      let v = voices.filter(o => at - o.at < forget && Math.abs(o.offset - t.offset) < near).sort((a, b) => Math.abs(a.offset - t.offset) - Math.abs(b.offset - t.offset))[0];
      if (!v) {
        // A new voice takes a free colour, or that of whoever has been silent longest.
        const by = pool.map(c => voices.findLast(o => o.own === c)?.at ?? 0), own = pool[by.indexOf(Math.min(...by))];
        voices.push(v = { freq, n: 0, time: 0, first: at, offset: t.offset, own });
      }
      v.offset += (t.offset - v.offset) * .5; v.at = at; v.n++; v.time += t.seconds;
      out.set(t.id, v);
    }
    // Whoever speaks most often in the last while is probably the controller.
    const now = list.length ? seconds(list[list.length - 1].at) : 0, active = voices.filter(v => now - v.at < 1800);
    const most = active.reduce((a, b) => b.n > (a?.n || 2) ? b : a, null);
    for (const v of voices) v.color = v.own;
    for (const v of active) { v.lead = v === most; if (v.lead) v.color = colors[0]; v.name = v.lead ? 'Controller, probably' : `Voice ${String.fromCharCode(64 + Math.min(26, active.filter(o => o !== most).indexOf(v) + 1))}`; }
    out.set('f' + freq, active);
  }
  return out;
}
const all = () => { if (!cache || size !== said.size) { cache = build(); size = said.size; } return cache; };
export const speaker = t => all().get(t.id) || { color: OTHER, name: 'Unknown voice' };
// match finds who is speaking right now, from the measured offset.
export function match(freq, offset) { return offset ? (all().get('f' + freq) || []).find(v => Math.abs(v.offset - offset) < near) || null : null; }
export function start() { on('transmission', () => { cache = null; }); }
