// Explanations that appear next to whatever the pointer or the keyboard is
// on. Every `title` in the interface goes through here, so that all look and
// behave alike; `data-term` adds what a word means.
import { el } from './util.js';

const terms = {
  autopilot: ['Autopilot', 'co-atc places this radio where it is most useful together with the others, and turns it down when a strong signal would overload it. Tune the radio yourself and autopilot lets go of it.'],
  snr: ['How clear it is', 'How much stronger the voice is than the background noise. Above 20 dB it sounds like a phone call. Below 6 dB only words you expect can be understood. Every 3 dB is twice the strength.'],
  squelch: ['Squelch', 'Keeps the loudspeaker silent until somebody speaks. On automatic, co-atc recognises the radio wave of a transmitter itself, which works for far weaker voices than listening for loudness.'],
  clean: ['Noise cleaning', 'Removes hiss from between and behind the words. It knows exactly how much noise there is at each moment, because a voice transmission leaves half of its signal empty. Strong can sound a little hollow.'],
  antennas: ['Two antennas, one voice', 'Both radios hear the same voice, but each has its own noise. Added up exactly in step, the voice grows and the noise does not. It is like having two ears.'],
  speaker: ['Telling voices apart', 'Every transmitter is a tiny bit off its exact frequency, each by its own amount. That works like a fingerprint: the same colour is the same transmitter. co-atc does not know who it is.'],
  gain: ['Gain', 'How much a signal is made stronger before it becomes numbers. Too little and weak signals drown, too much and strong ones distort everything. Autopilot keeps out of trouble.'],
  bandwidth: ['Bandwidth', 'How wide a piece of the spectrum the radio takes in at once. Everything inside can be received at the same time.'],
  ppm: ['Clock error', 'Cheap radios are a little off frequency. This number corrects it. One ppm at 120 MHz is 120 Hz.'],
  mode: ['Kind of transmission', 'How the sound is packed into the radio wave. Aircraft use AM, music stations wide FM, boats and handheld radios narrow FM. co-atc picks the usual one for each part of the spectrum.'],
  filter: ['Filter', 'How wide a slice around the frequency you hear. Narrow keeps neighbours and noise out, wide sounds fuller.'],
  adsb: ['Aircraft positions', 'Aircraft announce who and where they are about six times a second, on one frequency for the whole world: 1090 MHz. That is ADS-B, and it feeds the map.'],
  datalink: ['Aircraft texts', 'Crews and airlines also send each other text messages by radio, much like SMS: gate numbers, fuel, weather, engine reports. The technical name is VDL mode 2.'],
  symbols: ['The eight points', 'The sender turns its wave to one of eight directions, 10,500 times a second. Each turn carries three bits. Tight clusters mean a clean signal; a cloud means noise.'],
  rds: ['Station text', 'Music stations hide a slow data channel above the range of hearing. It carries their name and the song.'],
  vor: ['Radio lighthouse', 'A VOR sends a signal that depends on the direction you are in. Compared with a second one that does not, it gives your bearing from the beacon. Aircraft have found their way with it since the 1940s.'],
  waterfall: ['Waterfall', 'Each line is a snapshot of the spectrum, the newest on top. Brighter is stronger. A voice looks like a bright column with fringes, steady carriers like straight lines.'],
  clipping: ['Overload', 'The signal is larger than the radio can measure, so its tops are cut off and false signals appear everywhere.'],
  missing: ['Missing samples', 'The radio could not deliver everything in time, usually because the USB connection is full. It makes crackles and breaks up data.'],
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

// Words for numbers.
export const clarity = snr => snr >= 25 ? 'Crystal clear' : snr >= 16 ? 'Clear' : snr >= 9 ? 'Easy to follow' : snr >= 4 ? 'Weak' : 'Barely there';
