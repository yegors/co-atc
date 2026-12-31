// One colour for each transmitter on a channel. The server tells them apart by
// how far they are off frequency. See the explanation `speaker` in tip.js.
import { on, seconds } from './live.js';
import { said } from './deck.js';

// Colours for voices, checked for colour-blind readers on this background.
export const colors = ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23'];
const OTHER = '#8c999b';
let cache = null, size = -1;

// The controller is always blue. Everybody else takes the colour that has been
// out of use the longest, and an aircraft keeps its colour while it is on the channel.
function build() {
  const out = new Map(), used = new Map();
  for (const t of [...said.values()].sort((a, b) => seconds(a.at) - seconds(b.at))) {
    if (!t.tx || t.role === 'atc') continue;
    const id = `${t.freq} ${t.from || 't' + t.tx}`, pool = used.get(t.freq) || used.set(t.freq, new Map(colors.slice(1).map(c => [c, 0]))).get(t.freq);
    if (!out.has(id)) out.set(id, [...pool].reduce((a, b) => b[1] < a[1] ? b : a)[0]);
    pool.set(out.get(id), seconds(t.at));
    out.set(`${t.freq} t${t.tx}`, out.get(id));
  }
  return out;
}
const all = () => { if (!cache || size !== said.size) { cache = build(); size = said.size; } return cache; };
// speaker describes who sent a transmission, finished or not.
export function speaker(t) {
  if (t.role === 'atc') return { color: colors[0], name: 'ATC' };
  const color = t.tx ? all().get(`${t.freq} ${t.from}`) || all().get(`${t.freq} t${t.tx}`) || OTHER : OTHER;
  return { color, name: t.from_name || (t.tx ? `TX ${t.tx}` : 'Unknown TX') };
}
export function start() { on('transmission', () => { cache = null; }); }
