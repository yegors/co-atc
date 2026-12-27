// Conversation with the assistant, typed or spoken (hold the button).
import { $, el, icon, connect, wsURL } from './util.js';
import { state, on } from './live.js';
import { audio } from './audio.js';

const RATE = 24000;
let sock, answer = null, waiting = null, head = 0, mic = null, playing = [];

function say(cls, words) {
  const p = el('p', { class: cls }, words);
  $('ask-log').append(p);
  while ($('ask-log').children.length > 40) $('ask-log').firstChild.remove();
  $('ask-log').scrollTop = 1e9;
  return p;
}
function open() {
  sock ||= connect(wsURL('/api/assistant'), {
    message: raw => {
      const m = JSON.parse(raw);
      if (m.type === 'text') { answer ||= say('', ''); answer.textContent += m.text; $('ask-log').scrollTop = 1e9; }
      if (m.type === 'heard' && waiting) { waiting.textContent = m.text.trim() || '(nothing understood)'; waiting = null; }
      if (m.type === 'audio') play(m.audio);
      if (m.type === 'error') say('bad', m.text);
      if (m.type === 'done') answer = null;
    },
    close: () => { answer = null; },
  });
}
// send waits for the connection when it is the first message.
function send(m, tries = 30) { open(); if (sock.send(JSON.stringify(m)) === false && tries) setTimeout(() => send(m, tries - 1), 100); }

function play(b64) {
  audio.start();
  const raw = atob(b64), n = raw.length >> 1, b = audio.ctx.createBuffer(1, n, RATE), d = b.getChannelData(0);
  for (let i = 0; i < n; i++) d[i] = ((raw.charCodeAt(2 * i) | raw.charCodeAt(2 * i + 1) << 8) << 16 >> 16) / 32768;
  const s = audio.ctx.createBufferSource();
  s.buffer = b;
  s.connect(audio.gain);
  head = Math.max(head, audio.ctx.currentTime + .06);
  s.start(head);
  head += b.duration;
  playing.push(s);
  s.onended = () => { playing = playing.filter(x => x !== s); };
}
function hush() { for (const s of playing) s.stop(); playing = []; head = 0; }

export async function talk() {
  if (mic) return;
  $('ask').hidden = false;
  if (!isSecureContext) {
    say('bad', 'Browsers only allow the microphone on secure pages.').append(' ', el('a', { href: `https://${location.hostname}:8443/` }, 'Open the secure address'), ' and accept its certificate.');
    return;
  }
  hush();
  if (answer) send({ type: 'cancel' });
  mic = {};
  $('talk').classList.add('live');
  try {
    const m = mic;
    m.stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
    if (mic !== m) { m.stream.getTracks().forEach(t => t.stop()); return; } // already released
    m.ctx = new AudioContext({ sampleRate: RATE });
    const code = 'registerProcessor("tap",class extends AudioWorkletProcessor{process(i){if(i[0][0])this.port.postMessage(i[0][0].slice());return true}})';
    await m.ctx.audioWorklet.addModule(URL.createObjectURL(new Blob([code], { type: 'text/javascript' })));
    const tap = new AudioWorkletNode(m.ctx, 'tap');
    let pend = [];
    m.flush = () => {
      if (!pend.length) return;
      const bytes = new Uint8Array(Int16Array.from(pend, v => Math.max(-1, Math.min(1, v)) * 32767).buffer);
      pend = [];
      let s = '';
      for (const b of bytes) s += String.fromCharCode(b);
      send({ type: 'audio', audio: btoa(s) });
    };
    tap.port.onmessage = e => { for (const v of e.data) pend.push(v); if (pend.length >= RATE / 20) m.flush(); };
    m.ctx.createMediaStreamSource(m.stream).connect(tap);
  } catch (e) { say('bad', `The microphone cannot be used: ${e.message}`); release(); }
}
export function release() {
  const m = mic;
  if (!m) return;
  mic = null;
  $('talk').classList.remove('live');
  m.stream?.getTracks().forEach(t => t.stop());
  m.ctx?.close();
  if (!m.flush) return;
  m.flush();
  waiting = say('me', '…');
  send({ type: 'end' });
}

export const enabled = () => !!state.settings?.assistant.enabled;
function show(on) { $('ask').hidden = !on; $('ask-open').setAttribute('aria-expanded', on); if (on) $('ask-text').focus({ preventScroll: true }); }
export const close = () => $('ask').hidden ? false : (show(false), true);

export function start() {
  $('ask-close').append(icon('close'));
  $('ask-close').onclick = close;
  $('ask-open').onclick = () => show($('ask').hidden);
  $('talk').append(icon('mic'));
  $('ask-send').append(icon('send'));
  on('settings', s => { $('advisory').hidden = !s.assistant.enabled; if (!s.assistant.enabled) $('ask').hidden = true; });
  $('ask').querySelector('form').onsubmit = e => {
    e.preventDefault();
    const q = $('ask-text').value.trim();
    if (!q) return;
    $('ask-text').value = '';
    hush();
    say('me', q);
    send({ type: 'text', text: q });
  };
  const b = $('talk');
  b.onpointerdown = e => { b.setPointerCapture(e.pointerId); talk(); };
  b.onpointerup = b.onpointercancel = release;
  b.onkeydown = e => { if (e.key === ' ' && !e.repeat) { e.preventDefault(); talk(); } };
  b.onkeyup = e => { if (e.key === ' ') release(); };
}
