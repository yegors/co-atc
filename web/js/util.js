// Small helpers shared by all views.

export const $ = id => document.getElementById(id);

// el builds DOM nodes. Text is always set as text, never parsed as HTML.
export function el(tag, props = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null) continue;
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k === 'class') n.className = v;
    else if (k === 'style') n.style.cssText = v;
    else if (k in n && k !== 'list' && k !== 'form') n[k] = v;
    else n.setAttribute(k, v);
  }
  n.append(...kids.filter(k => k !== null && k !== undefined && k !== false));
  return n;
}

const paths = {
  map: 'M9 4 3 6.5v13L9 17l6 2.5 6-2.5V4l-6 2.5L9 4Zm0 0v13m6-10.5v13',
  radio: 'M12 13v7M8.5 16.5a5 5 0 1 1 7 0M5.6 19a9 9 0 1 1 12.8 0',
  settings: 'M4 7h10m4 0h2M4 17h2m4 0h10M14 7a2 2 0 1 0 4 0 2 2 0 0 0-4 0ZM6 17a2 2 0 1 0 4 0 2 2 0 0 0-4 0Z',
  play: 'M8 5.5v13l10.5-6.5L8 5.5Z',
  stop: 'M7 7h10v10H7z', pause: 'M8 6v12M16 6v12',
  sound: 'M4 10v4h3.5L12 18V6L7.5 10H4Zm11.5-1.5a5 5 0 0 1 0 7M18 6a8.5 8.5 0 0 1 0 12',
  pin: 'M9 4h6l-1 6 3 3H7l3-3-1-6Zm3 9v7',
  mute: 'M4 10v4h3.5L12 18V6L7.5 10H4Zm12 0 4 4m0-4-4 4',
  close: 'm6 6 12 12M18 6 6 18',
  search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14Zm5-2 4 4',
  target: 'M12 3v4m0 10v4M3 12h4m10 0h4M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8Z',
  layers: 'm12 4 9 5-9 5-9-5 9-5Zm-9 9.5 9 5 9-5',
  plus: 'M12 5v14M5 12h14',
  minus: 'M5 12h14',
  edit: 'm4 20 .8-4L16 4.8a1.5 1.5 0 0 1 2.1 0l1.1 1.1a1.5 1.5 0 0 1 0 2.1L8 19.2 4 20Z',
  chat: 'M4 5h16v11H9l-5 4V5Z',
  mic: 'M12 14a3 3 0 0 0 3-3V7a3 3 0 0 0-6 0v4a3 3 0 0 0 3 3Zm-6-3a6 6 0 0 0 12 0m-6 6v3',
  send: 'M4 12 20 4l-5 16-3.5-6.5L4 12Z',
  ruler: 'M4 16 16 4l4 4L8 20l-4-4Zm4-4 2 2m1-5 2 2m1-5 2 2',
  history: 'M4 12a8 8 0 1 0 2.5-5.800M4 4v4h4m4-1v5l3.500 2',
  tag: 'M4 5h16v9h-9l-5 5v-5H4V5Zm3.500 3.200h9m-9 2.800h5.500',
  vector: 'M5 19 18 6m0 0h-6m6 0v6M5 19h.010',
  plane: 'M12 3c.800 0 1.200 1.200 1.200 2.500V9.500L21 14v1.800l-7.800-2.300v4.500l2.300 1.600v1.200L12 20l-3.500.800v-1.200l2.300-1.600v-4.500L3 15.800V14l7.800-4.500V5.500C10.800 4.200 11.200 3 12 3Z',
  home: 'M12 4v16M4 12h16M12 8a4 4 0 1 1 0 8 4 4 0 0 1 0-8Z',
  help: 'M9 9.200a3 3 0 1 1 4.300 2.700c-.900.500-1.300 1-1.300 2.100m0 3v.100M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Z',
  record: 'M12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10Z', power: 'M12 4v8M7.500 6.800a7 7 0 1 0 9 0',
  download: 'M12 4v11m-4.500-4.500L12 15l4.500-4.500M5 19.500h14', trails: 'M4 18c4 0 4-5 8-5s4-7 8-7M4 18h.010',
  filter: 'M4 6h16l-6.500 7.500V19l-3-1.500v-4L4 6Z', up: 'm6 14 6-6 6 6', down: 'm6 10 6 6 6-6', next: 'M6 6v12l8-6-8-6Zm11 0v12', prev: 'M18 6v12l-8-6 8-6ZM7 6v12', bookmark: 'M7 4h10v16l-5-4-5 4V4Z', lock: 'M6 11h12v9H6v-9Zm2.500 0V8a3.500 3.500 0 0 1 7 0v3', unlock: 'M6 11h12v9H6v-9Zm2.500 0V7.500a3.500 3.500 0 0 1 6.800-1.200',
  antenna: 'M12 21V4M4.500 4 12 13l7.500-9h-15Z', block: 'M2.500 7.500H8l4 10 4-10h5.500', pass: 'M2.500 17.500H8l4-10 4 10h5.500', amp: 'M7 5.500v13L18.500 12 7 5.500ZM2.500 12H7m11.500 0h3',
  split: 'M2.500 12H9l5-6h7.500M9 12l5 6h7.500', pad: 'M2 12h3l1.700-5 3.500 10 3.500-10 3.500 10L19 12h3', other: 'M6 7h12v10H6V7Zm-3.500 5H6m12 0h3.500', bolt: 'M13 3 6 13.500h5L10.500 21 18 10.500h-5L13 3Z', note: 'M6 4h12v16H6V4Zm3 5h6m-6 3.500h6M9 16h3',
  left: 'm14 6-6 6 6 6', right: 'm10 6 6 6-6 6',
};

export function icon(name) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('class', 'icon');
  s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  p.setAttribute('d', paths[name]);
  s.append(p);
  return s;
}

// sync updates a list in place, reusing nodes so that focus, scrolling and
// pointer presses survive.
export function sync(parent, items, key, make, update) {
  const have = new Map([...parent.children].map(n => [n.dataset.key, n]));
  items.forEach((it, i) => {
    const k = String(key(it));
    let n = have.get(k);
    if (!n) { n = make(it); n.dataset.key = k; }
    have.delete(k);
    if (parent.children[i] !== n) parent.insertBefore(n, parent.children[i] || null);
    update(n, it);
  });
  have.forEach(n => n.remove());
}

// Everything that draws keeps to one beat, twenty a second, so that the browser
// puts the page together once for all of it and not once for each.
const BEAT = 50;
const beat = ms => { const t = performance.now(); return ms < BEAT ? Math.max(0, ms - 8) : Math.ceil((t + ms - 25) / BEAT) * BEAT - t; };
let waiting = null;
// soon calls fn on the next beat.
export function soon(fn) {
  if (waiting) { waiting.add(fn); return; }
  waiting = new Set([fn]);
  setTimeout(() => requestAnimationFrame(() => { const all = waiting; waiting = null; for (const f of all) f(); }), beat(BEAT));
}
// frames calls fn(time) about every gap milliseconds while on() holds and the
// page is seen. In between nothing runs, so a hidden view costs nothing. gap
// may be a function. What it returns draws at the next chance, for things the
// hand moves.
export function frames(gap, on, fn) {
  let timer = 0, asked = false;
  const wait = ms => { clearTimeout(timer); timer = setTimeout(ask, ms); };
  const ask = () => {
    if (asked) return;
    if (document.hidden || !on()) { wait(150); return; }
    asked = true;
    requestAnimationFrame(t => { asked = false; wait(beat(typeof gap === 'function' ? gap() : gap)); fn(t); });
  };
  wait(0);
  return ask;
}
// level is the value below which k of these bytes lie.
export function level(bytes, k) {
  const n = new Uint32Array(256);
  for (let i = 0; i < bytes.length; i++) n[bytes[i]]++;
  let v = 0;
  for (let sum = n[0]; sum <= k && v < 255;) sum += n[++v];
  return v;
}

// put and mark change a property or an attribute only when needed.
export const put = (n, k, v) => { if (n[k] !== v) n[k] = v; };
export const mark = (n, k, v) => { if (n.getAttribute(k) !== String(v)) n.setAttribute(k, v); };
// text changes a node only when needed, which keeps selections alive.
export const text = (n, s) => { if (n.textContent !== s) n.textContent = s; };

export function toast(msg, kind = 'error') {
  const n = el('div', { class: `toast ${kind}`, role: kind === 'error' ? 'alert' : 'status' }, msg);
  $('toasts').append(n);
  setTimeout(() => n.remove(), 6000);
}

export async function api(method, path, body) {
  let r;
  try {
    r = await fetch('/api' + path, { method, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch {
    toast('co-atc is not answering');
    throw new Error('offline');
  }
  const v = await r.json();
  if (!r.ok) { toast(v.error); throw new Error(v.error); }
  return v;
}

export const wsURL = path => `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${path}`;

// connect keeps a WebSocket open until closed on purpose.
export function connect(url, handlers) {
  let sock, closed = false, wait = 500, timer;
  const open = () => {
    if (closed) return;
    sock = new WebSocket(url);
    sock.binaryType = 'arraybuffer';
    sock.onopen = () => { wait = 500; handlers.open?.(); };
    sock.onmessage = e => handlers.message(e.data);
    sock.onclose = () => {
      handlers.close?.();
      if (!closed) timer = setTimeout(open, wait);
      wait = Math.min(wait * 2, 8000);
    };
  };
  open();
  return {
    send: s => { if (sock.readyState !== 1) return false; sock.send(s); return true; },
    close: () => { closed = true; clearTimeout(timer); sock.close(); },
  };
}

export const mhz = (hz, digits = 3) => (hz / 1e6).toFixed(digits);
export const clock = t => new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
export const ago = s => s < 60 ? `${Math.max(0, Math.round(s))} s` : s < 3600 ? `${Math.round(s / 60)} min` : `${Math.round(s / 3600)} h`;
export const num = v => Math.round(v).toLocaleString('en-US');
// Above the transition altitude pilots speak in flight levels.
export const altitude = ft => ft >= 18000 ? `FL${String(Math.round(ft / 100)).padStart(3, '0')}` : `${num(ft)} ft`;

export function store(key, value) {
  if (value === undefined) { try { return JSON.parse(localStorage.getItem(key)); } catch { return null; } }
  localStorage.setItem(key, JSON.stringify(value));
}

export const pad = (v, n) => String(Math.round(v)).padStart(n, '0');
export const deg = v => `${pad(Math.round(v) % 360 || 360, 3)}°`;
export const mmss = s => `${Math.floor(s / 60)}:${pad(Math.floor(s % 60), 2)}`;
export const signed = (v, d = 0) => `${v >= 0 ? '+' : '−'}${Math.abs(v).toFixed(d)}`;
export const typing = e => e.target.matches?.('input:not([type=checkbox], [type=range]), textarea, select');
export const zulu = t => new Date(t * 1000).toISOString().slice(11, 19);
