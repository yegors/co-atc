// The shared live state, kept up to date over one WebSocket.
import { connect, wsURL, store } from './util.js';
import { distance, bearing } from './geo.js';

export const state = {
  online: false, skew: 0,
  settings: null, area: null, status: null, weather: null,
  radios: [], receivers: [], antennas: [],
  aircraft: new Map(), trails: new Map(), // what is shown: live, or a replay
  selected: null,
  replay: null, // { t } while looking at the past
};
export const live = { aircraft: state.aircraft, trails: state.trails };

const listeners = {};
export function on(kinds, fn) { for (const k of kinds.split(' ')) (listeners[k] ||= []).push(fn); }
export function emit(kind, data) { for (const fn of listeners[kind] || []) fn(data); }

// Seconds since 1970 by the server's clock: real, and as shown on screen.
export const realNow = () => (Date.now() - state.skew) / 1000;
export const now = () => state.replay ? state.replay.t : realNow();
export const seconds = iso => Date.parse(iso) / 1000;

export const trail = { minutes: store('trail') ?? 3 };
export function setTrail(minutes) { trail.minutes = minutes; store('trail', minutes); loadTrails(); }

function merge(list) {
  for (const a of list) {
    const old = live.aircraft.get(a.hex);
    a.seenAt = seconds(a.seen);
    a.posAt = a.pos_at ? seconds(a.pos_at) : 0;
    a.firstAt = seconds(a.first);
    // The server measures from the antenna; on a scope the airport counts.
    const home = state.area?.home;
    if (home?.ident && a.lat !== undefined) { a.distance = distance(home.lat, home.lon, a.lat, a.lon); a.bearing = bearing(home.lat, home.lon, a.lat, a.lon); }
    if (a.lat !== undefined && (!old || old.posAt !== a.posAt)) {
      let t = live.trails.get(a.hex);
      if (!t) live.trails.set(a.hex, t = []);
      const last = t[t.length - 1];
      if (!last || a.posAt - last[0] >= 2) t.push([a.posAt, a.lat, a.lon, a.alt ?? null, a.gs ?? null]);
      while (t.length && t[0][0] < a.posAt - Math.max(1, trail.minutes) * 60) t.shift();
    }
    if (old) {
      Object.assign(a, { shown: old.shown, error: old.error, basis: old.basis, turning: old.turning, trackAt: old.trackAt, trackWas: old.trackWas, label: old.label });
      // Turn rate from the reported track, smoothed over a few seconds.
      if (a.track !== undefined && a.seenAt - (a.trackAt || 0) >= 3) {
        if (a.trackWas !== undefined && a.seenAt - a.trackAt < 15) {
          const r = (((a.track - a.trackWas) % 360 + 540) % 360 - 180) / (a.seenAt - a.trackAt);
          a.turning = (a.turning ?? r) * .5 + r * .5;
        }
        a.trackWas = a.track; a.trackAt = a.seenAt;
      }
    }
    live.aircraft.set(a.hex, a);
  }
}

async function loadTrails() {
  if (!trail.minutes) return;
  try {
    const from = realNow() - trail.minutes * 60;
    const all = await (await fetch(`/api/history/tracks?from=${from}`)).json();
    for (const [hex, path] of Object.entries(all)) {
      const fresh = (live.trails.get(hex) || []), last = path.length ? path[path.length - 1][0] : 0;
      live.trails.set(hex, [...path, ...fresh.filter(p => p[0] > last)]);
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
          if (data.full) live.aircraft.clear();
          merge(data.changed || []);
          for (const hex of data.gone || []) { live.aircraft.delete(hex); live.trails.delete(hex); }
          break;
        case 'receiver': {
          const i = state.receivers.findIndex(r => r.id === data.id);
          if (i >= 0) state.receivers[i] = data;
          break;
        }
        case 'runways': if (state.status) state.status.runways = data; break;
        case 'status': state.skew = Date.now() - Date.parse(data.now); state.status = data; break;
        case 'settings': case 'area': case 'weather': case 'radios': case 'receivers': case 'antennas': state[type] = data;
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

// Phases: short code, name, colour, group. The codes and keys 1-0 follow the
// original co-atc.
export const phases = {
  new: ['NEW', 'New', '#9fb0b0', 'ovr'], taxi: ['TAX', 'Taxi', '#b394ff', 'gnd'], parked: ['PRK', 'Parked', '#8c999b', 'gnd'],
  takeoff: ['T/O', 'Take-off', '#ff8f45', 'dep'], climb: ['CLB', 'Climb-out', '#b9e64c', 'dep'], departure: ['DEP', 'Departure', '#4fe08a', 'dep'],
  cruise: ['CRZ', 'Cruise', '#62abff', 'ovr'], arrival: ['ARR', 'Arrival', '#ff92c8', 'arr'], approach: ['APP', 'Approach', '#ffd042', 'arr'],
  landed: ['T/D', 'Landed', '#38d6c6', 'arr'], enroute: ['ENR', 'En route', '#86b7d6', 'ovr'], replay: ['RPL', 'Replay', '#c9b26a', 'ovr'],
};
export const phase = a => phases[a.phase] || phases.new;
export const name = a => a.callsign || a.reg || a.hex.toUpperCase();
export const quiet = a => now() - a.seenAt;
export const emergency = a => ({ 7500: 'HIJACK', 7600: 'RADIO FAIL', 7700: 'EMERGENCY' })[a.squawk];

/* ---- filters, shared by the map and the list ---- */

export const filterKeys = ['new', 'taxi', 'takeoff', 'climb', 'departure', 'cruise', 'arrival', 'approach', 'landed', 'enroute'];
export const filter = Object.assign({ air: true, ground: true, low: 0, high: 60000, off: [] }, store('filter'), { query: '' });
export function setFilter(change) {
  Object.assign(filter, change);
  const { query, ...kept } = filter;
  store('filter', kept);
  emit('filter');
}
export function passes(a) {
  const p = a.phase === 'parked' ? 'taxi' : a.phase;
  if (filter.off.includes(p)) return false;
  if (a.on_ground ? !filter.ground : !filter.air) return false;
  if (!a.on_ground && a.alt !== undefined && (a.alt < filter.low || filter.high < 60000 && a.alt > filter.high)) return false;
  if (!filter.query) return true;
  return [a.callsign, a.reg, a.type, a.type_name, a.airline, a.squawk, a.hex, a.phase, phase(a)[0], a.runway && 'rwy' + a.runway].some(v => v?.toLowerCase().includes(filter.query));
}
