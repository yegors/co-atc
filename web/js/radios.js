// The Radios page. One radio is always selected and everything follows from
// it: the frequency bar on top shows where it is, the column on the right what
// it does with its signal and sound, the middle its spectrum and the views.
import { $, el, icon, sync, text, api, mhz, store, toast, num } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';
import * as band from './band.js';
import * as split from './split.js';
import * as speakers from './speakers.js';
import * as airband from './airband.js';
import * as datalink from './datalink.js';
import * as adsb from './adsb.js';
import * as satellite from './satellite.js';
import * as receiver from './receiver.js';
import * as sound from './sound.js';

export const modes = {
  am: { name: 'AM', title: 'AM: aircraft voice, ATIS, broadcast', width: 8000, widths: [3000, 5000, 6000, 8000, 10000, 15000] },
  nfm: { name: 'NFM', title: 'Narrow FM: marine, amateur, weather radio', width: 12000, widths: [5000, 8000, 12000, 15000] },
  wfm: { name: 'WFM', title: 'Wide FM: broadcast stations', width: 180000, widths: [80000, 120000, 180000, 220000] },
  usb: { name: 'USB', title: 'Upper sideband: aeronautical HF, amateur', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  lsb: { name: 'LSB', title: 'Lower sideband: amateur below 10 MHz', width: 2700, widths: [1200, 1800, 2400, 2700, 3500, 5000] },
  cw: { name: 'CW', title: 'Morse', width: 500, widths: [100, 250, 500, 1000] },
};
export const khz = v => `${+(v / 1000).toFixed(2)} kHz`;
export const title = r => r.label || r.name;
export const running = r => r?.health.state === 'running';
export const saved = () => state.receivers.filter(r => !r.temp);
export const covers = (r, hz, w = 0) => r.caps.usable && Math.abs(hz - r.freq) + w / 2 <= r.rate / 2 * r.caps.usable;

let active = false, wanted = '', stage = store('view') || 'airband', folded = store('folded') || false;
const isAdsb = r => state.status?.adsb.radio === r.id;
const current = () => state.radios.find(r => r.id === receiver.radio());
const patch = (r, c) => api('PATCH', `/radios/${r.id}`, c);
export const number = r => state.radios.indexOf(r) + 1;
export const badge = r => el('i', { class: 'no', style: `--c:${running(r) ? band.colorOf(r) : 'var(--faint)'}` }, String(number(r)));

/* ---- the views and the radios that feed them ---- */

// name, module, does this radio feed it, what it needs
const views = {
  airband: ['Airband', airband, r => !isAdsb(r) && saved().some(x => covers(r, x.freq, 8000)), 'No radio is on the airband.', 125e6],
  datalink: ['Datalink', datalink, r => !isAdsb(r) && covers(r, 136.8e6, 3e5), 'No radio receives the data link channels, 136.650 to 136.975 MHz.', 136.8e6],
  adsb: ['ADS-B', adsb, isAdsb, 'No radio receives 1090 MHz.', 1090e6],
  satellite: ['Satellites', satellite, r => !isAdsb(r) && satellite.receives(r), 'No radio is tuned to satellites, 1525 to 1627 MHz.', 1545.7e6],
};
if (!views[stage]) stage = 'airband';
const feeds = (r, k) => running(r) && views[k][2](r);
const feeders = k => state.radios.filter(r => feeds(r, k)).sort((a, b) => b.auto - a.auto);
// best is the view for what a radio is tuned to, if there is one.
function best(r) {
  const hz = receiver.vfo(), k = isAdsb(r) ? 'adsb' : hz >= 136.5e6 && hz < 137.1e6 ? 'datalink' : hz >= 117.975e6 && hz < 136.5e6 ? 'airband' : r.freq > 1.5e9 && r.freq < 1.66e9 ? 'satellite' : '';
  return k && feeds(r, k) ? k : stage;
}
function stand(k) {
  stage = k; store('view', k);
  $('radios').dataset.stage = k;
  for (const [v, [, m]] of Object.entries(views)) m.show(active && !folded && v === k);
  drawTabs();
}
// go opens a view, on a radio that feeds it.
export function go(k) {
  if (!views[k]) return;
  if (folded) fold(false);
  const r = current();
  if (!r || !feeds(r, k)) { const f = feeders(k)[0]; if (f) receiver.select(f.id); }
  stand(k);
}
// pick selects a radio, and a view it feeds.
function pick(id) { receiver.select(id); fits(); }
function fits() { const r = current(); if (r && running(r) && r.freq > 1.5e9 && feeds(r, 'satellite')) satellite.open(r.freq); if (r && running(r) && !feeds(r, stage)) stand(best(r)); else drawTabs(); drawCards(); }
function fold(v) {
  folded = v; store('folded', v);
  $('work').classList.toggle('folded', v);
  const b = $('vw-fold'); b.replaceChildren(icon(v ? 'up' : 'down')); b.setAttribute('aria-label', b.dataset.tip = v ? 'Open the panel' : 'Close the panel');
  stand(stage);
}
function drawTabs() {
  for (const b of $('rd-tabs').children) {
    const f = feeders(b.dataset.k), key = f.map(r => number(r) + band.colorOf(r)).join();
    b.setAttribute('aria-selected', !folded && b.dataset.k === stage);
    if (b.key !== key) { b.key = key; b.lastChild.replaceChildren(...f.map(badge)); }
  }
  const none = active && !folded && !feeders(stage).length;
  $('vw-none').hidden = !none;
  if (none) { text($('vw-none').firstChild, views[stage][3]); text($('vw-none').lastChild, 'Choose a radio…'); }
  const s = band.segmentAt(receiver.vfo() || 0); band.marks(current() && s[3]);
}
// assign gives a view a radio.
async function assign(k) {
  const hz = views[k][4], r = await which(`Radio for ${views[k][0]}`, hz);
  if (!r) return;
  if (k === 'airband' ? await change(r, { auto: true }, true) : k === 'adsb' ? await toAdsb(r) : k === 'satellite' ? await change(r, { freq: hz, auto: false }, true) : await receiver.go(hz, {}, r, true)) { receiver.select(r.id); stand(k); }
}
async function openBand(s) {
  const k = { AIRBAND: 'airband', VDL2: 'datalink', 'ADS-B': 'adsb', SATELLITES: 'satellite' }[s[3]];
  if (k) { if (feeders(k).length) { go(k); if (k === 'airband') receiver.whole(); if (k === 'datalink') receiver.look(136.6e6, 137.03e6); } else await assign(k); return; }
  await tuneTo((store('last') || {})[s[3]] || s[6] * 1e6);
}
// tuneTo puts the receiver on a frequency, unless no radio may go there.
// jump: it is another place, so what is heard goes on. use: on this radio.
export async function tuneTo(hz, jump = true, use) {
  if (!await receiver.go(hz, {}, use, jump)) return;
  if (!active) location.hash = 'radios';
  fits();
}
// aim moves a radio as a whole, for signals that fill its window.
export async function aim(hz) {
  const r = state.radios.find(x => running(x) && !x.reservation && x.freq > 1.5e9 && x.freq < 1.7e9) || await which(`Radio for ${mhz(hz, 1)} MHz`, hz);
  if (!r || !await change(r, { freq: Math.round(hz), auto: false })) return false;
  receiver.select(r.id); stand('satellite'); drawCards();
  return true;
}
export function lookAt(hex) { adsb.look(hex); if (active) go('adsb'); else { wanted = 'adsb'; location.hash = 'radios'; } }

/* ---- changing a radio ---- */

export function ask(heading, words, action) {
  return new Promise(done => {
    let yes = false;
    const d = el('dialog', {}, el('h2', {}, heading), el('p', {}, words), el('footer', {}, el('span', { class: 'gap' }), el('button', { type: 'button', onclick: () => d.close() }, 'Cancel'), el('button', { type: 'button', class: 'primary', onclick: () => { yes = true; d.close(); } }, action)));
    d.onclose = () => { d.remove(); done(yes); };
    document.body.append(d); d.showModal();
  });
}
const other = (r, hz) => state.radios.some(o => o !== r && running(o) && covers(o, hz, 8000));
// losses says what a change takes off the air.
export function losses(r, c) {
  const next = { ...r, ...c, ...(c.auto ? { freq: 125.9e6 } : {}) }, off = c.enabled === false;
  const lost = saved().filter(x => !x.minor && x.source === r.id && (off || !covers(next, x.freq, 8000)) && !other(r, x.freq));
  const heard = !running(r) ? [] : receiver.sounds().filter(x => x.radio === r.id && !(x.dial && r.id === receiver.radio()) && (off || !covers(next, x.freq)));
  return [lost.length && (lost.length === 1 ? `the channel ${lost[0].name} ${mhz(lost[0].freq)}` : `${lost.length} main channels`), running(r) && isAdsb(r) && (off || !covers(next, 1090e6, 2e6)) && 'aircraft reception', heard.length && `what you hear on ${heard.map(x => mhz(x.freq)).join(' and ')}`].filter(Boolean).join(' and ');
}
// change alters the radio itself. If that takes something off the air, it asks.
export async function change(r, c, asked) {
  const off = c.enabled === false, what = !asked && losses(r, c);
  if (what && !await ask(off ? `Turn off ${title(r)}?` : `Move ${title(r)}?`, `This takes ${what} off the air.`, off ? 'Turn off' : 'Move')) return false;
  try { Object.assign(r, await patch(r, c)); } catch { return false; }
  drawCards(); drawTabs();
  return true;
}
async function toAdsb(r) {
  const own = state.settings?.adsb?.radio;
  if (own && own !== r.id) await api('PATCH', '/settings/adsb', { radio: '' });
  return change(r, { freq: 1090e6, auto: false });
}
const reaches = (r, hz) => !r.caps.max_freq || hz >= r.caps.min_freq && hz <= r.caps.max_freq;
// which asks for a radio that can go to a frequency. A single free one needs no question.
export async function which(heading, hz) {
  const able = state.radios.filter(r => running(r) && reaches(r, hz)), free = able.filter(r => !r.auto && !r.reservation && !isAdsb(r) && !losses(r, { freq: hz }));
  if (!able.length) { toast(`No running radio reaches ${mhz(hz)} MHz`, 'info'); return null; }
  if (free.length === 1) return free[0];
  return new Promise(done => {
    let r = null;
    const row = x => {
      const lost = losses(x, { freq: hz, auto: false }), why = x.reservation ? `Reserved by ${x.reservation.who}` : isAdsb(x) ? 'Stops aircraft reception' : x.auto ? `Leaves the airband${lost ? ` and takes ${lost} off the air` : ', other radios keep covering its channels'}` : lost ? `Takes ${lost} off the air` : 'Free';
      return el('button', { type: 'button', disabled: !!x.reservation, onclick: () => { r = x; d.close(); } }, badge(x), el('b', {}, title(x)), el('span', {}, windowOf(x)), el('small', {}, why));
    };
    const order = x => x.reservation ? 3 : isAdsb(x) ? 2 : x.auto || losses(x, { freq: hz }) ? 1 : 0;
    const d = el('dialog', { class: 'which' }, el('h2', {}, heading), el('p', {}, `Which radio should go to ${mhz(hz)} MHz?`), el('div', {}, ...[...able].sort((a, b) => order(a) - order(b)).map(row)), el('footer', {}, el('span', { class: 'gap' }), el('button', { type: 'button', onclick: () => d.close() }, 'Cancel')));
    d.onclose = () => { d.remove(); done(r); };
    document.body.append(d); d.showModal();
  });
}

/* ---- the radios ---- */

export const stateWord = r => ({ off: r.connected === false ? 'Off, not connected' : 'Off', missing: 'Not connected', starting: 'Starting', error: r.health.error, running: '' })[r.health.state];
// Aircraft close by reach the limit of the converter on 1090 MHz. Their pulses
// are read all the same, and less gain loses the distant ones.
const clips = r => r.health.clipping > (isAdsb(r) ? .01 : .002);
const until = h => new Date(h.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
const windowOf = r => { const half = r.rate / 2 * (r.caps.usable || 1); return `${mhz(r.freq - half, 1)}–${mhz(r.freq + half, 1)} MHz`; };
const job = r => !running(r) ? '' : r.reservation ? 'Reserved' : isAdsb(r) ? 'ADS-B' : r.auto ? 'Airband' : 'Free';
function doing(r) {
  const h = r.health;
  if (!running(r)) return [stateWord(r), h.state !== 'off'];
  if (h.missing > .001) return [`USB loses ${(h.missing * 100).toFixed(1)}%`, true];
  if (h.overruns > 5) return [`USB too slow, ${num(h.overruns)} gaps/s`, true];
  if (h.gain_cut) return [`Overload, gain −${h.gain_cut}%`, true];
  if (clips(r)) return [`Clipping ${(h.clipping * 100).toFixed(1)}%`, true];
  if (r.reservation) return [`${r.reservation.who}, to ${until(r.reservation)}`];
  if (isAdsb(r)) return [`${state.status.adsb.rate} msg/s`];
  const n = saved().filter(x => covers(r, x.freq, 8000)).length;
  return [[n && `${n} channel${n === 1 ? '' : 's'}`, state.settings?.datalink?.enabled && covers(r, 136.8e6, 3e5) && 'VDL2', satellite.receives(r) && 'Satellites'].filter(Boolean).join(' + ') || band.segmentAt(r.freq)[3]];
}
// The antenna of a radio, as somebody entered it. Nothing here is measured.
const aerial = r => state.antennas.find(a => a.name === r.antenna);
const span = a => a?.high ? `${+(a.low / 1e6).toFixed(3)}–${+(a.high / 1e6).toFixed(3)} MHz` : '';
const reach = r => span(aerial(r));
const deaf = r => { const a = aerial(r); return running(r) && !!a?.high && (r.freq < a.low || r.freq > a.high); };
const outside = r => `Tuned outside the best range of this antenna, ${reach(r)}. Expect weak signals.`;
const front = el('div', { id: 'front' }); // the controls of the selected radio
function drawCards() {
  const sel = receiver.radio();
  let opened; // the card that the controls moved to
  sync($('radio-cards'), state.radios, r => r.id, r => el('li', {}, el('button', { type: 'button', class: 'face', onclick: () => pick(r.id) }, el('span'), el('b'), el('span', { class: 'mode' }), el('span', { class: 'span' }), el('span', { class: 'job' }), el('span', { class: 'ant' }))), (n, r) => {
    const face = n.firstChild, [no, name, m, span, j, ant] = face.children, [words, bad] = doing(r), on = r.id === sel, k = number(r) + (running(r) ? band.colorOf(r) : '');
    n.className = `${r.health.state} ${on ? 'on' : ''}`; n.style.setProperty('--m', running(r) ? band.colorOf(r) : 'var(--faint)');
    face.setAttribute('aria-pressed', on);
    if (no.key !== k) { no.key = k; no.replaceChildren(badge(r)); }
    text(name, title(r)); text(m, job(r)); text(span, running(r) ? windowOf(r) : ''); text(j, words); j.classList.toggle('bad', !!bad);
    text(ant, r.antenna ? `${r.antenna}${reach(r) ? ` · ${reach(r)}` : ''}` : 'No antenna set'); ant.classList.toggle('bad', deaf(r)); ant.title = deaf(r) ? outside(r) : aerial(r)?.note || '';
    if (on && front.parentElement !== n) { n.append(front); opened = n; }
  });
  drawFront();
  if (opened) $('radio-cards').scrollTop += opened.getBoundingClientRect().top - $('radio-cards').getBoundingClientRect().top;
}

const gainNames = { lna: ['LNA', 'First amplifier. It sets the noise figure'], mixer: ['Mixer', 'Mixer gain'], vga: ['VGA', 'Baseband gain ahead of the converter'], amp: ['RF amp', '+11 dB in front of everything. Leave it off with an external LNA'], tuner: ['Tuner', 'Gain of the tuner chip'] };
const more = (id, name, ...kids) => { const open = store('open') || {}, d = el('details', { open: !!open[id], ontoggle: () => store('open', { ...(store('open') || {}), [id]: d.open }) }, el('summary', {}, name), ...kids); return d; };
function setJob(r, k) {
  if (k === job(r)) return;
  if (k === 'Airband') change(r, { auto: true }).then(() => stand('airband'));
  else if (k === 'ADS-B') toAdsb(r).then(ok => ok && stand('adsb'));
  else if (isAdsb(r)) tuneFrom(r, 98.1e6);
  else change(r, { auto: false }, true);
}
// power puts voltage on the antenna line, or takes it off.
async function power(r, on) {
  if (!on || await ask(`Power the antenna line of ${title(r)}?`, 'This puts a direct voltage (bias tee) on the antenna connector, for an amplifier that is fed through its cable. Do not turn it on if the line leads to an antenna or a device that shorts it or cannot take it.', 'Turn on')) await change(r, { bias_tee: on });
  drawFront();
}
async function tuneFrom(r, hz) { if (await change(r, { freq: Math.round(hz), auto: false })) { receiver.select(r.id); fits(); } }
function drawFront() {
  const r = current(), now = current, box = front;
  if (!r || !box.isConnected) return;
  const tuner = !!r.caps.rates?.length, shape = `${r.id} ${tuner}`;
  if (box.shape !== shape) {
    box.shape = shape;
    const rows = [];
    for (const g of r.caps.gains || []) {
      const [name, tip] = gainNames[g.name] || [g.name.toUpperCase(), ''], out = el('output');
      const input = g.max - g.min === g.step ? el('input', { type: 'checkbox', class: 'switch', onchange: () => change(now(), { gains: { [g.name]: input.checked ? g.max : g.min } }) }) : el('input', { type: 'range', min: g.min, max: g.max, step: g.step });
      if (input.type === 'range') { let last = 0; input.oninput = () => { text(out, input.value + (g.unit ? ' ' + g.unit : '')); clearTimeout(last); last = setTimeout(() => patch(now(), { gains: { [g.name]: +input.value } }).catch(() => {}), 60); }; }
      input.dataset.gain = g.name;
      rows.push(el('label', { class: 'gain', title: tip }, el('span', {}, name), input, out));
    }
    box.replaceChildren(...[
      el('label', { class: 'kv' }, el('span', {}, 'Antenna'), el('select', { id: 'fe-ant', onchange: async e => { const v = e.target.value; if (v === 'edit') { drawFront(); antennas(); } else await patch(now(), { antenna: v.slice(1) }).catch(() => {}); drawCards(); } })),
      el('p', { class: 'note', id: 'fe-antsays' }),
      ...(tuner ? [
        el('div', { class: 'seg', id: 'fe-job', role: 'group', ariaLabel: 'What this radio does', 'data-term': 'lock' }, ...['Airband', 'ADS-B', 'Free'].map(k => el('button', { type: 'button', 'data-k': k, onclick: () => setJob(now(), k) }, k))),
        el('p', { class: 'note', id: 'fe-says' }),
        el('form', { class: 'kv', onsubmit: e => { e.preventDefault(); const v = parseFloat($('fe-center').value.replace(',', '.')); $('fe-center').blur(); if (v > 0) tuneFrom(now(), v * 1e6); } }, el('span', {}, 'Centre'), el('input', { id: 'fe-center', inputMode: 'decimal', ariaLabel: 'Centre frequency in MHz', onblur: () => setTimeout(drawFront) }), el('small', {}, 'MHz')),
        el('label', { class: 'kv' }, el('span', { 'data-term': 'bandwidth' }, 'Sample rate'), el('select', { id: 'fe-rate', onchange: async e => { if (!await change(now(), { rate: +e.target.value })) drawFront(); } }, ...r.caps.rates.map(v => el('option', { value: v }, `${v / 1e6} MS/s${v > r.caps.alone_rate ? ', needs its own USB bus' : ''}`)))),
        el('p', { class: 'note warn', id: 'fe-usb' }),
        ...(r.caps.bias_tee ? [el('label', { class: 'gain', title: 'Voltage on the antenna connector (bias tee), for an amplifier fed through its cable' }, el('span', {}, 'Antenna power'), el('input', { type: 'checkbox', class: 'switch', id: 'fe-bias', onchange: e => power(now(), e.target.checked) }), el('output'))] : []),
        more('gain', 'Gain', ...rows, el('div', { class: 'adc', title: 'RMS level at the converter' }, el('span', {}, 'ADC level'), el('div', { class: 'adcbar' }, el('i')), el('output')), el('p', { class: 'note', id: 'fe-advice' })),
        more('health', 'Status', el('dl', { id: 'fe-health' }))] : []),
      el('p', { class: 'row' }, el('button', { type: 'button', id: 'fe-power', onclick: () => { const c = now(); change(c, { enabled: !c.enabled }); } }), el('button', { type: 'button', onclick: () => setup(now()) }, 'Settings…'), el('button', { type: 'button', id: 'fe-release', onclick: () => api('DELETE', `/radios/${now().id}/reservation?who=${encodeURIComponent(now().reservation?.who || '')}`).catch(() => {}) }, 'Release'), el('button', { type: 'button', id: 'fe-gone', class: 'danger', onclick: () => remove(now()) }, 'Remove…'))]);
  }
  text($('fe-power'), r.enabled ? 'Turn off' : 'Turn on'); $('fe-release').hidden = !r.reservation; $('fe-gone').hidden = r.connected || running(r);
  const pickAnt = $('fe-ant'), names = [...new Set([...state.antennas.map(a => a.name), r.antenna].filter(Boolean))], had = JSON.stringify([state.antennas, r.antenna]);
  if (pickAnt.had !== had) {
    pickAnt.had = had;
    pickAnt.replaceChildren(el('option', { value: '=' }, 'Not set'), ...names.map(n => { const s = span(state.antennas.find(a => a.name === n)); return el('option', { value: '=' + n }, s ? `${n} (${s})` : n); }), el('hr'), el('option', { value: 'edit' }, 'Add or edit antennas…'));
  }
  if (document.activeElement !== pickAnt || pickAnt.value === 'edit') pickAnt.value = '=' + r.antenna;
  const a = aerial(r);
  text($('fe-antsays'), deaf(r) ? outside(r) : [!r.antenna ? '' : reach(r) ? `Best at ${reach(r)}.` : 'Best range not known.', a?.note].filter(Boolean).join(' '));
  $('fe-antsays').classList.toggle('warn', deaf(r)); $('fe-antsays').hidden = !$('fe-antsays').textContent;
  if (!tuner) return;
  const j = job(r);
  for (const b of $('fe-job').children) { b.setAttribute('aria-pressed', b.dataset.k === j); b.disabled = !running(r) || !!r.reservation || b.dataset.k === 'ADS-B' && !reaches(r, 1090e6) || b.dataset.k === 'Airband' && !reaches(r, 125e6); }
  text($('fe-says'), { Airband: 'Placed automatically, together with the other airband radios, to cover the most channels.', 'ADS-B': 'Receives aircraft on 1090 MHz.', Free: `Stays where you tune it, ${mhz(r.caps.min_freq, 0)} to ${mhz(r.caps.max_freq, 0)} MHz.`, Reserved: `${r.reservation?.who} uses it until ${r.reservation ? until(r.reservation) : ''}.` }[j] || '');
  if (document.activeElement !== $('fe-center')) $('fe-center').value = mhz(r.freq);
  $('fe-center').disabled = j !== 'Free';
  if (document.activeElement !== $('fe-rate')) $('fe-rate').value = r.rate;
  $('fe-rate').disabled = !!r.reservation;
  const bias = $('fe-bias');
  if (bias) { if (!document.querySelector('dialog[open]')) bias.checked = r.bias_tee; bias.disabled = !!r.reservation; text(bias.nextSibling, r.bias_tee ? 'on' : 'off'); }
  $('fe-usb').hidden = !(r.health.overruns > 5);
  text($('fe-usb'), 'USB cannot carry this rate next to the other devices on its bus. Every gap adds noise around strong signals. Lower the rate, or move another radio to a different USB bus.');
  for (const i of box.querySelectorAll('[data-gain]')) {
    if (document.activeElement === i && i.matches(':active')) continue;
    const g = r.caps.gains.find(o => o.name === i.dataset.gain), v = r.gains[g.name], real = r.gains_now?.[g.name] ?? v;
    if (i.type === 'checkbox') { i.checked = v > g.min; text(i.nextSibling, v > g.min ? 'on' : 'off'); } else { i.value = v; text(i.nextSibling, (real === v ? v : `${v} → ${real}`) + (g.unit ? ' ' + g.unit : '')); i.nextSibling.classList.toggle('cut', real !== v); }
  }
  const h = r.health, lvl = running(r) ? h.level : -80, bar = box.querySelector('.adcbar');
  bar.firstChild.style.width = `${Math.max(0, Math.min(100, (lvl + 60) / 60 * 100))}%`;
  bar.className = `adcbar ${clips(r) ? 'hot' : lvl < -42 ? 'low' : ''}`;
  text(bar.nextSibling, running(r) ? `${lvl.toFixed(0)} dBFS` : '–');
  text($('fe-advice'), !running(r) ? stateWord(r) : clips(r) ? 'Clipping. Lower the gain.' : isAdsb(r) && h.clipping > .0005 ? 'Aircraft close by clip a little. That is normal here.' : lvl < -42 ? 'Low. There is room for more gain.' : h.gain_cut ? `Overload protection holds back ${h.gain_cut}% of the gain. The second number is what is in use now.` : h.broadcasts?.length ? `AM radio on ${h.broadcasts.map(b => Math.round(b.khz)).join(' and ')} kHz overloads the amplifier. ${h.broadcasts.some(b => b.removed) ? 'Its sound is taken out of the airband. ' : ''}A medium wave blocking filter before the amplifier cures it.` : '');
  sync($('fe-health'), !running(r) ? [] : [['Measured rate', `${(h.actual_rate / 1e6).toFixed(3)} MS/s`], ['Missing samples', `${(h.missing * 100).toFixed(2)}%`], ['USB overruns', `${num(h.overruns || 0)} /s`], ['Clipping', `${(h.clipping * 100).toFixed(2)}%`], ['CPU', `${(h.load * 100).toFixed(0)}% of a core`], ['Clock error', `${r.ppm} ppm`], ['Restarts', String(h.restarts)]], v => v[0], v => el('div', {}, el('dt', {}, v[0]), el('dd')), (n, v) => text(n.lastChild, v[1]));
}

// remove forgets a radio that is gone. Its card, its settings and its place
// in the list go with it.
async function remove(r) {
  if (!await ask(`Remove ${title(r)}?`, 'It is not connected. Its name and settings are deleted. If you plug it in again, it comes back as a new radio.', 'Remove')) return;
  try { await api('DELETE', `/radios/${r.id}`); } catch { return; }
  state.radios = state.radios.filter(x => x.id !== r.id);
  if (!current() && state.radios.length) pick(state.radios.find(running)?.id || state.radios[0].id);
  drawCards(); drawTabs();
}

const field = (label, props, hint) => el('label', { class: 'field' }, el('span', {}, label), el(props.tag || 'input', props), hint ? el('small', {}, hint) : null);
function dialog(heading, fields, save, extra) {
  const form = el('form', { method: 'dialog' }, el('h2', {}, heading), ...fields,
    el('footer', {}, extra, el('span', { class: 'gap' }), el('button', { value: 'cancel', formNoValidate: true }, 'Cancel'), el('button', { class: 'primary', value: 'save' }, 'Save')));
  const d = el('dialog', {}, form);
  form.onsubmit = async e => {
    if (e.submitter?.value === 'cancel') return;
    e.preventDefault();
    try { await save(Object.fromEntries(new FormData(form))); d.close(); } catch { /* the message is already shown */ }
  };
  d.onclose = () => d.remove();
  document.body.append(d);
  d.showModal();
  return d;
}
function setup(r) {
  dialog(title(r), [
    field('Name', { name: 'label', value: r.label }),
    field('Clock error (ppm)', { name: 'ppm', value: r.ppm, type: 'number', step: '0.1' }, 'Positive if signals appear above their true frequency.'),
    field('rtl_tcp port', { name: 'tcp_port', value: r.tcp_port, type: 'number', min: 0, max: 65535 }, 'For GQRX, SDR++ and similar programs. 0 turns it off.'),
    el('div', { class: 'field' }, el('span', {}, 'Raw samples for other programs'), el('code', {}, `curl -sN '${location.origin}/api/iq?radio=${r.driver}&format=cs16'`)),
  ], f => patch(r, { label: f.label, ppm: +f.ppm, tcp_port: +f.tcp_port }));
}

/* ---- antennas ---- */

const saveAnt = async (name, a) => { state.antennas = await api(a ? 'PUT' : 'DELETE', `/antennas/${encodeURIComponent(name)}`, a); drawCards(); };
// antennas lists what there is, with the radios on each.
function antennas() {
  const row = a => { const users = state.radios.filter(r => r.antenna === a.name); return el('button', { type: 'button', onclick: () => { d.close(); editAnt(a); } }, icon('edit'), el('b', {}, a.name), el('span', {}, span(a) || 'Range not known'), el('small', {}, [users.length ? users.map(title).join(', ') : 'No radio', a.note].filter(Boolean).join('. '))); };
  const loose = [...new Set(state.radios.map(r => r.antenna))].filter(n => n && !state.antennas.some(a => a.name === n)).map(name => ({ name }));
  const d = el('dialog', { class: 'which' }, el('h2', {}, 'Antennas'), el('p', {}, 'Choose one to change it. Several radios can share an antenna through a splitter.'), el('div', {}, ...[...state.antennas, ...loose].map(row)),
    el('footer', {}, el('button', { type: 'button', onclick: () => { d.close(); editAnt(); } }, 'Add antenna…'), el('span', { class: 'gap' }), el('button', { type: 'button', class: 'primary', onclick: () => d.close() }, 'Done')));
  d.onclose = () => d.remove();
  document.body.append(d); d.showModal();
}
function editAnt(a) {
  const f6 = v => v ? String(+(v / 1e6).toFixed(6)) : '', hz = v => v.trim() ? Math.round(parseFloat(v.replace(',', '.')) * 1e6) : undefined;
  const d = dialog(a ? 'Edit antenna' : 'Add antenna', [
    field('Name', { name: 'name', value: a?.name || '', required: true, maxLength: 80, placeholder: 'Discone, roof' }),
    el('div', { class: 'two' }, field('Best from (MHz)', { name: 'low', value: f6(a?.low), inputMode: 'decimal', pattern: '[0-9]+([.,][0-9]+)?' }), field('to (MHz)', { name: 'high', value: f6(a?.high), inputMode: 'decimal', pattern: '[0-9]+([.,][0-9]+)?' })),
    el('small', {}, 'From its data sheet. Leave both empty if you do not know.'),
    field('Notes', { name: 'note', value: a?.note || '', maxLength: 400, placeholder: 'Filters, amplifier, place' }),
  ], async f => { await saveAnt(a?.name || f.name.trim(), { name: f.name, low: hz(f.low), high: hz(f.high), note: f.note }); setTimeout(antennas); },
  a && state.antennas.includes(a) ? el('button', { type: 'button', class: 'danger', onclick: async () => { if (!await ask(`Remove ${a.name}?`, 'Radios connected to it will show no antenna.', 'Remove')) return; await saveAnt(a.name); d.close(); antennas(); } }, 'Remove…') : null);
}

/* ---- channels ---- */

export function edit(r) {
  const fresh = !r.id || r.temp, groups = [...new Set(saved().map(x => x.group).filter(Boolean))], hint = fresh && receiver.places().find(p => Math.abs(p[0] - r.freq) < 1000)?.[1];
  const d = dialog(fresh ? 'Save as a channel' : 'Edit channel', [
    el('div', { class: 'two' }, field('Frequency (MHz)', { name: 'freq', value: r.freq ? mhz(r.freq, r.freq % 1000 ? 6 : 3) : '', required: true, inputMode: 'decimal' }), field('Mode', { tag: 'select', name: 'mode' })),
    el('div', { class: 'two' }, field('Name', { name: 'name', value: hint || r.name || '', placeholder: 'Tower' }), field('Group', { name: 'group', value: r.group || '', list: 'groups' })), el('datalist', { id: 'groups' }, ...groups.map(g => el('option', { value: g }))),
    el('div', { class: 'two' }, field('Filter (Hz)', { name: 'width', type: 'number', min: 0, max: 220000, value: r.width || 0 }, '0 for the default of the mode.'), field('Squelch (dB)', { name: 'squelch', type: 'number', min: -1, max: 40, value: r.squelch ?? -1 }, '−1 automatic, 0 open.')),
    field('Noise reduction', { tag: 'select', name: 'clean' }),
    el('label', { class: 'check' }, el('input', { type: 'checkbox', name: 'text', checked: fresh ? r.mode === 'am' : r.text }), 'Transcribe, when transcription is on'),
  ], f => api(fresh ? 'POST' : 'PUT', fresh ? '/receivers' : `/receivers/${r.id}`,
    { name: f.name, group: f.group, freq: Math.round(parseFloat(f.freq.replace(',', '.')) * 1e6), mode: f.mode, width: +f.width, squelch: +f.squelch, text: f.text === 'on', clean: f.clean, radio: fresh ? '' : r.radio, minor: !fresh && !!r.minor, nolog: !fresh && !!r.nolog }),
  fresh ? null : el('button', { type: 'button', class: 'danger', onclick: async () => { audio.set(r.id, false); await api('DELETE', `/receivers/${r.id}`); d.close(); } }, 'Remove'));
  const sel = d.querySelector('[name=mode]');
  sel.append(...Object.entries(modes).map(([v, m]) => el('option', { value: v }, m.name)));
  sel.value = r.mode || 'am';
  const cl = d.querySelector('[name=clean]');
  cl.append(...[['off', 'Off'], ['light', 'Light'], ['normal', 'Normal'], ['strong', 'Strong']].map(([v, t]) => el('option', { value: v }, t)));
  cl.value = r.clean || 'normal';
}


/* ---- start ---- */

export function show(v) {
  if (v === active) return;
  active = v;
  receiver.show(v); band.show(v); sound.show(v); stand(stage);
  if (wanted) go(wanted); else if (v) fits();
  wanted = '';
}
export const key = e => receiver.key(e) || !folded && views[stage][1].key(e);
export function start() {
  speakers.start(); split.start($('radios'));
  $('rd-tabs').append(...Object.entries(views).map(([k, [t]]) => el('button', { type: 'button', role: 'tab', 'data-k': k, onclick: () => go(k) }, t, el('span', { class: 'nos' }))));
  for (const [, m] of Object.values(views)) m.start();
  receiver.start();
  band.start({
    band: openBand, radio: pick, tune: hz => tuneTo(receiver.round(hz)), vfo: receiver.vfo, selected: receiver.radio, live: airband.onAir,
    move: async (id, hz) => { const r = state.radios.find(x => x.id === id); if (await change(r, { freq: hz })) pick(id); },
  });
  $('vw-fold').onclick = () => fold(!folded); $('vw-none').lastChild.onclick = () => assign(stage);
  fold(folded);
  sound.start();
  const load = async () => { try { state.antennas = await api('GET', '/antennas'); if (active) drawCards(); } catch { /* tried again when the connection is back */ } };
  on('online', () => { if (state.online) load(); }); load();
  on('antennas', () => { if (active) drawCards(); });
  on('radios status settings', () => { if (active) { if (!receiver.shown()) receiver.show(true); drawCards(); drawTabs(); } });
  // Remember where one was in each band.
  on('tuned', hz => { if (!active) return; const s = band.segmentAt(hz)[3]; if (s) store('last', { ...(store('last') || {}), [s]: hz }); drawTabs(); });
  on('receivers', () => { audio.known(new Set(state.receivers.map(r => r.id))); if (active) { drawTabs(); drawCards(); } });
}
