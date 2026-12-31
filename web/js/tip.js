// Explanations that appear next to whatever the pointer or the keyboard is
// on. Every `title` in the interface goes through here, so that all look and
// behave alike; `data-term` adds what a word means.
import { el } from './util.js';

const terms = {
  satsnr: ['Strength', 'The strongest 500 Hz of the signal above the noise beside it. Slow signals can be read from about 6 dB, fast ones from about 5 dB.'],
  satstation: ['Ground station', 'Its number, as it sends it. co-atc does not know the names.'],
  satshift: ['Frequency shift', 'How far it is from its nominal frequency. The motion of the satellite moves it, and so does the error of the radio’s own clock.'],
  cn0: ['C/N0', 'Carrier to noise density, the usual measure for navigation signals. 45 and more is strong, 35 normal low in the sky, under 30 hard to use.'],
  lock: ['What a radio does', 'Airband: co-atc sets the centre frequency, so that all airband radios together cover the most channels. ADS-B: tuned to 1090 MHz for aircraft positions. Free: the radio stays wherever you tune it.'],
  snr: ['SNR', 'Carrier above the noise in the channel filter, measured by the same code that opens the squelch. The cyan mark is where it opens. 6 dB is barely readable, 10 dB readable with effort, 20 dB and more is clean.'],
  ghost: ['Copies', 'Strong medium wave stations mix with airband signals in the first amplifier. Every strong carrier then has weaker copies up to about 2 MHz away, on other channels. co-atc recognizes them because they come in equal pairs, and keeps them silent. A high-pass filter ahead of the amplifier prevents them.'],
  squelch: ['Squelch', 'Automatic opens on the AM carrier itself, not on loudness, so it works down to very weak stations. A number opens at that many dB above the noise.'],
  clean: ['Noise reduction', 'Spectral noise reduction for AM. The noise is measured continuously from the sideband phase that carries no voice.'],
  antennas: ['Diversity combining', 'Every radio that has the channel in its window contributes. The signals are aligned in phase and weighted by their SNR (maximum-ratio combining), so the sum is better than the best one alone.'],
  speaker: ['Transmitters', 'Transmitters differ by some tens to hundreds of hertz from the nominal frequency. The offset tells speakers on a channel apart. A controller is known by a steady offset and by giving orders, an aircraft by its callsign, or by the same transmitter having given it before. A “?” marks what was concluded and not heard.'],
  gain: ['Gain', 'Front-end gain by stage. Too little and weak signals drown in quantisation noise, too much and strong ones clip. Overload protection lowers it on its own when the converter clips.'],
  bandwidth: ['Sample rate', 'Equal to the width of the window. The outer edges are rolled off by the filter and not used.'],
  ppm: ['Clock error', 'Error of the reference oscillator in parts per million. 1 ppm at 120 MHz is 120 Hz.'],
  mode: ['Demodulator', 'Aviation voice is AM on VHF and UHF, USB on HF. Broadcast is wide FM. Marine, amateur and weather radio are narrow FM.'],
  filter: ['Filter', 'Channel filter bandwidth.'],
  adsb: ['Mode S and ADS-B, 1090 MHz', 'All downlink formats: ADS-B squitters (DF17), replies to radar (DF4, 5, 20, 21), all-call (DF11) and ACAS (DF0, 16).'],
  datalink: ['Where these come from', 'VDL mode 2 on 136.650 to 136.975 MHz. Aircraft talk to ground stations of two networks, ARINC and SITA, which pass the messages on to airlines, manufacturers and air traffic control. Most are written by machines: flight computers, engine monitoring, maintenance computers. Crews type few of them.'],
  symbols: ['Constellation', 'D8PSK, 10,500 symbols a second. Each point is one symbol after removing the turn since the last one. Tight clusters mean a clean signal.'],
  inferred: ['Inferred', 'The format of this field is not published. Its meaning was worked out by comparing messages with what the aircraft was doing.'],
  rds: ['RDS', 'Radio Data System: 1187.5 bit/s on a 57 kHz subcarrier.'],
  vor: ['VOR', 'The radial is the phase difference between the 30 Hz AM and the 30 Hz FM on the 9960 Hz subcarrier.'],
  waterfall: ['Waterfall', 'Power over frequency, newest on top.'],
  clipping: ['Clipping', 'Share of samples at the limit of the converter. Anything above zero makes intermodulation products. On 1090 MHz a few tenths of a percent, from aircraft close by, do no harm.'],
  missing: ['Missing samples', 'Samples lost between radio and computer, usually on a crowded USB bus.'],
  integrity: ['Integrity', 'NIC: containment radius. NACp: accuracy of the position. SIL: probability that the containment is exceeded. Higher is better.'],
};
export const term = k => terms[k];

let box, at = null, timer = 0;
function find(n) {
  n = n?.closest?.('[title], [data-tip], [data-term]');
  if (n?.title) { n.dataset.tip = n.title; n.removeAttribute('title'); }
  return n;
}
function show(n, wait) {
  clearTimeout(timer);
  if (n === at) return;
  at = n;
  box.classList.remove('on');
  if (n) timer = setTimeout(place, wait);
}
function place() {
  if (!at?.isConnected) return;
  const t = terms[at.dataset.term], tip = at.dataset.tip;
  if (!t && !tip) return;
  box.replaceChildren(...(t ? [el('b', {}, t[0]), el('p', {}, t[1])] : []), ...(tip ? [el('p', { class: t ? 'now' : '' }, tip)] : []));
  const r = at.getBoundingClientRect(), w = box.offsetWidth, h = box.offsetHeight;
  if (!r.width) return;
  const above = r.bottom + h + 12 > innerHeight;
  box.style.left = `${Math.max(8, Math.min(innerWidth - w - 8, r.left + r.width / 2 - w / 2))}px`;
  box.style.top = `${above ? Math.max(8, r.top - h - 8) : r.bottom + 8}px`;
  box.classList.add('on');
}
export function start() {
  box = el('div', { id: 'tip', role: 'tooltip' });
  document.body.append(box);
  document.addEventListener('pointerover', e => { if (e.pointerType !== 'touch') show(find(e.target), box.classList.contains('on') ? 60 : 420); });
  document.addEventListener('focusin', e => { if (e.target.matches(':focus-visible')) show(find(e.target), 600); });
  document.addEventListener('focusout', () => show(null));
  addEventListener('pointerdown', () => { clearTimeout(timer); box.classList.remove('on'); }, true);
  addEventListener('keydown', () => { clearTimeout(timer); box.classList.remove('on'); }, true);
  addEventListener('scroll', () => show(null), true);
}

// Readability as given on the air: 1 unreadable, 5 perfectly readable.
export const readability = snr => snr >= 20 ? 5 : snr >= 13 ? 4 : snr >= 8 ? 3 : snr >= 4 ? 2 : 1;
