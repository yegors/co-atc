// What stands between the sky and a radio: antennas, filters, amplifiers,
// splitters. People enter it once and then connect radios to it. Everything
// said here follows from those entries; nothing is measured.
import { $, el, icon, api } from './util.js';
import { state, on } from './live.js';
import { ask, dialog, field, title } from './radios.js';

// kind: name, icons, what its range means
export const kinds = {
  antenna: ['Antenna', ['antenna'], 'Best from'], block: ['Filter that blocks a range', ['block'], 'Blocks from'], pass: ['Filter that passes a range', ['pass'], 'Passes from'],
  amp: ['Amplifier (LNA)', ['amp'], 'Works from'], passamp: ['Filter and amplifier in one', ['pass', 'amp'], 'Passes from'], split: ['Splitter', ['split'], 'Works from'], pad: ['Attenuator', ['pad'], 'Works from'], other: ['Something else', ['other'], 'Works from'],
};
export const find = name => state.gear.find(g => g.name === name);
export const range = g => g?.high ? `${+(g.low / 1e6).toFixed(3)}–${+(g.high / 1e6).toFixed(3)} MHz` : '';
const users = name => state.radios.filter(r => r.antenna === name || r.chain?.includes(name));
// hinders says why a piece is in the way of what a radio is tuned to.
export function hinders(g, hz) {
  if (!g?.high) return '';
  const inside = hz >= g.low && hz <= g.high;
  return g.kind === 'block' ? inside ? `${g.name} blocks ${range(g)}` : '' : inside ? '' : g.kind === 'antenna' ? `Outside the best range of ${g.name}, ${range(g)}` : `Outside the range of ${g.name}, ${range(g)}`;
}
export const about = g => [g.name, kinds[g.kind][0], g.high ? `${kinds[g.kind][2]} ${range(g)}` : ''].filter(Boolean).join(' · ');
// chip is the symbol of one piece.
export const chip = (g, hz) => { const why = hinders(g, hz); return el('span', { class: `chip k-${g.kind} ${why ? 'bad' : ''}`, 'data-tip': why || about(g), ariaLabel: about(g) }, ...kinds[g.kind][1].map(icon), g.tag || (g.kind === 'other' ? g.name.slice(0, 6) : '')); };

const save = async (name, g) => { state.gear = await api(g ? 'PUT' : 'DELETE', `/gear/${encodeURIComponent(name)}`, g); };
export function open() {
  const row = g => { const u = users(g.name); return el('button', { type: 'button', onclick: () => { d.close(); edit(g); } }, el('span', { class: 'icons' }, ...kinds[g.kind][1].map(icon)), el('b', {}, g.name), el('span', {}, range(g)), el('small', {}, u.length ? u.map(title).join(', ') : 'Not in use')); };
  const part = (name, list) => [el('h3', {}, name), list.length ? el('div', {}, ...list.map(row)) : el('p', { class: 'note' }, 'None yet.')];
  const d = el('dialog', { class: 'which gear' }, el('h2', {}, 'Equipment'), ...part('Antennas', state.gear.filter(g => g.kind === 'antenna')), ...part('Filters, amplifiers and splitters', state.gear.filter(g => g.kind !== 'antenna')),
    el('footer', {}, el('button', { type: 'button', onclick: () => { d.close(); edit(null, 'antenna'); } }, icon('plus'), 'Antenna'), el('button', { type: 'button', onclick: () => { d.close(); edit(null, 'block'); } }, icon('plus'), 'Filter, amplifier…'), el('span', { class: 'gap' }), el('button', { type: 'button', class: 'primary', onclick: () => d.close() }, 'Done')));
  d.onclose = () => d.remove();
  document.body.append(d); d.showModal();
}
// edit changes a piece, or adds one. then gets the name of what was added.
export function edit(g, kind, then) {
  const number = { inputMode: 'decimal', pattern: '[0-9]+([.,][0-9]+)?' }, f6 = v => v ? String(+(v / 1e6).toFixed(6)) : '', hz = v => v?.trim() ? Math.round(parseFloat(v.replace(',', '.')) * 1e6) : undefined, ant = (g?.kind || kind) === 'antenna';
  const d = dialog(g ? `Edit ${g.name}` : ant ? 'Add antenna' : 'Add filter, amplifier or splitter', [
    ant ? null : field('What it is', { tag: 'select', name: 'kind' }),
    el('div', { class: ant ? '' : 'name-tag' }, field('Name', { name: 'name', value: g?.name || '', required: true, maxLength: 60 }), ant ? null : field('Short label', { name: 'tag', value: g?.tag || '', maxLength: 6, placeholder: 'FM' })),
    el('div', { class: 'two' }, field('Best from', { name: 'low', value: f6(g?.low), ...number }), field('to (MHz)', { name: 'high', value: f6(g?.high), ...number })),
    el('small', {}, 'Leave the range empty if you do not know it.'),
  ].filter(Boolean), async f => { const name = f.name.trim(); await save(g?.name || name, { name, kind: ant ? 'antenna' : f.kind, tag: f.tag, low: hz(f.low), high: hz(f.high) }); if (then) then(name); else setTimeout(open); },
  g ? el('button', { type: 'button', class: 'danger', onclick: async () => { const u = users(g.name); if (u.length && !await ask(`Remove ${g.name}?`, `It is also taken out of the line of ${u.map(title).join(', ')}.`, 'Remove')) return; try { await save(g.name); } catch { return; } d.close(); open(); } }, 'Remove') : null);
  const sel = d.querySelector('[name=kind]'), low = d.querySelector('[name=low]').previousSibling;
  if (!sel) return;
  sel.append(...Object.entries(kinds).filter(([k]) => k !== 'antenna').map(([k, [name]]) => el('option', { value: k }, name)));
  sel.value = g?.kind || kind;
  (sel.onchange = () => { low.textContent = kinds[sel.value][2]; })();
}
export function start(changed) {
  const load = async () => { try { state.gear = await api('GET', '/gear'); changed(); } catch { /* tried again when the connection is back */ } };
  on('online', () => { if (state.online) load(); }); load();
  on('gear', changed);
  $('rack-gear').append(icon('antenna')); $('rack-gear').onclick = open;
}
