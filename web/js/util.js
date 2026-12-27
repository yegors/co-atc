// Small helpers shared by all views.

export const $ = id => document.getElementById(id);

// el builds DOM nodes. Text is always set as text, never parsed as HTML.
export function el(tag, props = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null) continue;
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k === 'class') n.className = v;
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
  stop: 'M7 7h10v10H7z',
  sound: 'M4 10v4h3.5L12 18V6L7.5 10H4Zm11.5-1.5a5 5 0 0 1 0 7M18 6a8.5 8.5 0 0 1 0 12',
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
