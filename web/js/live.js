// The shared live state, kept up to date over one WebSocket.
import { connect, wsURL } from './util.js';

export const state = {
  online: false, skew: 0,
  settings: null, area: null, status: null, weather: null,
  radios: [], receivers: [],
  aircraft: new Map(), trails: new Map(),
  selected: null,
};

const listeners = {};
export function on(kinds, fn) { for (const k of kinds.split(' ')) (listeners[k] ||= []).push(fn); }
export function emit(kind, data) { for (const fn of listeners[kind] || []) fn(data); }

// now is the server's time in seconds.
export const now = () => (Date.now() - state.skew) / 1000;
export const seconds = iso => Date.parse(iso) / 1000;

const TRAIL = 300; // seconds of track shown behind every aircraft

function merge(list) {
  for (const a of list) {
    const old = state.aircraft.get(a.hex);
    a.seenAt = seconds(a.seen);
    a.posAt = a.pos_at ? seconds(a.pos_at) : 0;
    if (a.lat !== undefined && (!old || old.posAt !== a.posAt)) {
      let t = state.trails.get(a.hex);
      if (!t) state.trails.set(a.hex, t = []);
      const last = t[t.length - 1];
      if (!last || a.posAt - last[0] >= 2) t.push([a.posAt, a.lat, a.lon, a.alt ?? null, a.gs ?? null]);
      while (t.length && t[0][0] < a.posAt - TRAIL) t.shift();
    }
    if (old) { a.shown = old.shown; a.error = old.error; }
    state.aircraft.set(a.hex, a);
  }
}

async function loadTrails() {
  try {
    const all = await (await fetch(`/api/history/tracks?from=${now() - TRAIL}`)).json();
    for (const [hex, path] of Object.entries(all)) {
      const fresh = state.trails.get(hex) || [], from = fresh.length ? fresh[0][0] : Infinity;
      state.trails.set(hex, [...path.filter(p => p[0] < from), ...fresh]);
    }
  } catch { /* trails grow by themselves */ }
}

export function start() {
  connect(wsURL('/api/live'), {
    open: () => { state.online = true; emit('online'); loadTrails(); },
    close: () => { state.online = false; emit('online'); },
    message: raw => {
      const { type, data } = JSON.parse(raw);
      switch (type) {
        case 'aircraft':
          if (data.full) state.aircraft = new Map();
          merge(data.changed || []);
          for (const hex of data.gone || []) { state.aircraft.delete(hex); state.trails.delete(hex); }
          break;
        case 'receiver': {
          const i = state.receivers.findIndex(r => r.id === data.id);
          if (i >= 0) state.receivers[i] = data;
          break;
        }
        case 'runways': if (state.status) state.status.runways = data; break;
        case 'status': state.skew = Date.now() - Date.parse(data.now); state.status = data; break;
        case 'settings': case 'area': case 'weather': case 'radios': case 'receivers': state[type] = data;
      }
      emit(type, data);
    },
  });
}

export function choose(hex) {
  if (state.selected === hex) return;
  state.selected = hex;
  emit('selected', hex);
}

// Phases as shown to people, grouped like strips on a controller's desk.
export const phases = {
  approach: ['Approach', 'arr'], arrival: ['Arrival', 'arr'], landed: ['Landed', 'arr'],
  takeoff: ['Take-off', 'dep'], climb: ['Climb-out', 'dep'], departure: ['Departure', 'dep'],
  taxi: ['Taxi', 'gnd'], parked: ['Parked', 'gnd'],
  cruise: ['Cruise', 'ovr'], enroute: ['En route', 'ovr'], new: ['New', 'ovr'],
};
export const name = a => a.callsign || a.reg || a.hex.toUpperCase();
export const quiet = a => now() - a.seenAt;
