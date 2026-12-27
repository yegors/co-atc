// Station-wide settings. Everything applies at once; there is no restart.
import { $, el, api, toast, ago, num } from './util.js';
import { state, on, now, seconds } from './live.js';

const field = (label, input, hint) => el('label', { class: 'field' }, el('span', {}, label), input, hint ? el('small', {}, hint) : null);
let dirty = false;

function section(title, intro, name, fields, read) {
  const form = el('form', {}, el('h2', {}, title), el('p', {}, intro), ...fields, el('footer', {}, el('button', { class: 'primary' }, 'Save')));
  form.oninput = () => { dirty = true; };
  form.onsubmit = async e => {
    e.preventDefault();
    dirty = false;
    try { await api('PATCH', `/settings/${name}`, read(form.elements)); toast('Saved', 'good'); } catch { dirty = true; }
  };
  return form;
}
const check = (name, checked, label) => el('label', { class: 'check' }, el('input', { type: 'checkbox', name, checked }), label);
const orNull = v => v.trim() === '' ? null : +v;

function draw() {
  const s = state.settings;
  if (!s || dirty) return;
  const st = state.status;
  $('settings-forms').replaceChildren(
    section('Station', 'The airport that phases, runways and distances refer to.', 'station', [
      field('Airport', el('input', { name: 'airport', value: s.station.airport, placeholder: 'CYYZ', required: true, autocapitalize: 'characters' }), state.area?.home.name),
      el('div', { class: 'two' }, field('Antenna latitude', el('input', { name: 'lat', value: s.station.lat ?? '', inputMode: 'decimal' })), field('Antenna longitude', el('input', { name: 'lon', value: s.station.lon ?? '', inputMode: 'decimal' }))),
      el('small', {}, 'Leave the position empty to use the airport’s.'),
    ], f => ({ airport: f.airport.value, lat: orNull(f.lat.value), lon: orNull(f.lon.value) })),

    section('Transcription', 'Writes down what is said on receivers marked “Transcribe”. Only speech is sent, never silence. OpenAI charges for each minute of speech; a local Whisper server works too.', 'speech', [
      st?.speech_error ? el('p', { class: 'problem' }, `Paused: ${st.speech_error}`) : null,
      check('enabled', s.speech.enabled, 'Transcribe radio traffic'),
      field('Service address', el('input', { name: 'url', type: 'url', value: s.speech.url, required: true }), 'Any service with an OpenAI-compatible API.'),
      field('Model', el('input', { name: 'model', value: s.speech.model })),
      field('API key', el('input', { name: 'key', type: 'password', autocomplete: 'off', placeholder: s.speech.has_key ? 'Saved. Type to replace it' : 'None' })),
      st?.old_key && !s.speech.has_key ? el('button', { type: 'button', onclick: async () => { await api('POST', '/settings/import-key'); toast('Key copied', 'good'); } }, 'Use the key from the old config.toml') : null,
      field('Instructions', el('textarea', { name: 'prompt', rows: 3, value: s.speech.prompt }), 'Runways and airlines in range are added automatically.'),
    ].filter(Boolean), f => ({ enabled: f.enabled.checked, url: f.url.value, model: f.model.value, prompt: f.prompt.value, ...(f.key.value ? { key: f.key.value } : {}) })),

    section('Assistant', 'Answers questions about the traffic, by text or voice. It uses the key above.', 'assistant', [
      check('enabled', s.assistant.enabled, 'Show the assistant'),
      el('div', { class: 'two' }, field('Model', el('input', { name: 'model', value: s.assistant.model })), field('Voice', el('input', { name: 'voice', value: s.assistant.voice }))),
    ], f => ({ enabled: f.enabled.checked, model: f.model.value, voice: f.voice.value })),

    section('Aircraft reception', 'Which radio decodes ADS-B on 1090 MHz.', 'adsb', [
      field('Radio', el('select', { name: 'radio' }, el('option', { value: '' }, 'Any that is tuned to 1090 MHz'), ...state.radios.map(r => el('option', { value: r.id, selected: r.id === s.adsb.radio }, r.label || r.name)))),
      field('Beast output port', el('input', { name: 'beast_port', type: 'number', min: 0, max: 65535, value: s.adsb.beast_port }), 'For programs that expect readsb or dump1090. Takes effect after a restart; 0 turns it off.'),
      check('internet', s.adsb.internet, 'Without a 1090 MHz radio, use aircraft data from the internet'),
      el('small', {}, 'From adsb.lol, a free volunteer network. Updates every 5 seconds, within 100 nm. Never mixed with your own reception.'),
    ], f => ({ radio: f.radio.value, beast_port: +f.beast_port.value, internet: f.internet.checked })),

    section('Aircraft texts', 'Reads the text messages that aircraft and airlines exchange by radio near 136.9 MHz (VDL mode 2). They appear under Radios.', 'datalink', [check('enabled', s.datalink?.enabled ?? true, 'Read aircraft texts')], f => ({ enabled: f.enabled.checked })),

    section('Weather', 'Airport reports from aviationweather.gov, every ten minutes.', 'weather', [check('enabled', s.weather.enabled, 'Fetch weather')], f => ({ enabled: f.enabled.checked })),

    section('Recordings', 'Raw radio recordings made on this machine through the API.', 'recordings', [field('Space for all recordings (GB)', el('input', { name: 'max_gb', type: 'number', min: 0, step: 'any', value: s.recordings.max_gb, required: true }), 'A new recording that would not fit is refused. Nothing is deleted by itself.')], f => ({ max_gb: +f.max_gb.value })),

    st ? el('section', { class: 'about' }, el('h2', {}, 'About'), el('p', {}, `Running for ${ago(now() - seconds(st.started))}. ${num(st.aircraft)} aircraft in view, the farthest ${num(st.range_nm)} nm away. History is kept for 7 days.`)) : null);
}

export function start() {
  on('settings area', draw);
  draw();
}
export const show = v => { if (v) { dirty = false; draw(); } };
