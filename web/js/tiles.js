// Vector map tiles, drawn in our own colours. Data: OpenFreeMap
// (https://openfreemap.org, no key needed) from OpenStreetMap, in the
// OpenMapTiles schema. The format is the Mapbox Vector Tile specification 2.1.

const SOURCE = 'https://tiles.openfreemap.org/planet';
const PX = 512, MAX = 14;
const wanted = new Set(['water', 'transportation', 'aeroway', 'boundary', 'place', 'landuse']);

/* ---- protobuf ---- */

class Reader {
  constructor(b, at = 0, end = b.length) { this.b = b; this.at = at; this.end = end; }
  varint() {
    let v = 0, m = 1, c;
    do { c = this.b[this.at++]; v += (c & 127) * m; m *= 128; } while (c > 127);
    return v;
  }
  *fields() {
    while (this.at < this.end) {
      const k = this.varint(), wire = k & 7;
      if (wire === 2) { const n = this.varint(), r = new Reader(this.b, this.at, this.at + n); this.at += n; yield [k >> 3, r]; }
      else if (wire === 0) yield [k >> 3, this.varint()];
      else if (wire === 5) { const v = new DataView(this.b.buffer, this.b.byteOffset + this.at, 4).getFloat32(0, true); this.at += 4; yield [k >> 3, v]; }
      else if (wire === 1) { const v = new DataView(this.b.buffer, this.b.byteOffset + this.at, 8).getFloat64(0, true); this.at += 8; yield [k >> 3, v]; }
      else throw new Error('bad tile');
    }
  }
  text() { return new TextDecoder().decode(this.b.subarray(this.at, this.end)); }
  list() { const out = []; while (this.at < this.end) out.push(this.varint()); return out; }
}

function layer(r) {
  const out = { name: '', extent: 4096, features: [] }, keys = [], values = [], raw = [];
  for (const [f, v] of r.fields()) {
    if (f === 1) { out.name = v.text(); if (!wanted.has(out.name)) return null; }
    else if (f === 2) raw.push(v);
    else if (f === 3) keys.push(v.text());
    else if (f === 4) for (const [t, x] of v.fields()) values.push(t === 1 ? x.text() : t === 6 ? (x % 2 ? -(x + 1) / 2 : x / 2) : x);
    else if (f === 5) out.extent = v;
  }
  for (const x of raw) {
    const ft = { type: 0, tags: {}, geometry: [] };
    for (const [f, v] of x.fields()) {
      if (f === 2) { const t = v.list(); for (let i = 0; i < t.length; i += 2) ft.tags[keys[t[i]]] = values[t[i + 1]]; }
      else if (f === 3) ft.type = v;
      else if (f === 4) ft.geometry = v.list();
    }
    out.features.push(ft);
  }
  return out;
}

// trace replays the drawing commands of a feature.
function trace(path, ft, k) {
  const g = ft.geometry;
  let x = 0, y = 0;
  for (let i = 0; i < g.length;) {
    const cmd = g[i] & 7, n = g[i++] >> 3;
    if (cmd === 7) { path.closePath(); continue; }
    for (let j = 0; j < n; j++) {
      x += (g[i] >> 1) ^ -(g[i] & 1); y += (g[i + 1] >> 1) ^ -(g[i + 1] & 1); i += 2;
      cmd === 1 ? path.moveTo(x * k, y * k) : path.lineTo(x * k, y * k);
    }
  }
}

/* ---- drawing ---- */

const land = '#0f1719', water = '#0a1a22';
const roads = [ // class, colour, width, lowest zoom
  ['minor', '#172124', .8, 13], ['tertiary', '#1a2528', 1, 12], ['secondary', '#1c282b', 1.1, 10], ['primary', '#1f2d31', 1.3, 8], ['trunk', '#24343a', 1.6, 6], ['motorway', '#293c42', 2, 5]];

function paint(layers, z, scale) {
  const c = document.createElement('canvas');
  c.width = c.height = PX * scale;
  const g = c.getContext('2d');
  g.scale(scale, scale);
  g.lineJoin = g.lineCap = 'round';
  g.fillStyle = land;
  g.fillRect(0, 0, PX, PX);
  const collect = (name, test) => {
    const p = new Path2D(), l = layers[name];
    for (const f of l?.features || []) if (test(f)) trace(p, f, PX / l.extent);
    return p;
  };
  g.fillStyle = water;
  g.fill(collect('water', f => f.type === 3));
  g.strokeStyle = '#2b3f45';
  g.lineWidth = 1;
  g.setLineDash([5, 4]);
  g.stroke(collect('boundary', f => f.type === 2 && f.tags.admin_level <= 4 && !f.tags.maritime));
  g.setLineDash([]);
  for (const [cls, color, width, from] of roads) {
    if (z < from) continue;
    g.strokeStyle = color;
    g.lineWidth = width * (z > 11 ? 1.6 : 1);
    g.stroke(collect('transportation', f => f.type === 2 && f.tags.class === cls && f.tags.brunnel !== 'tunnel'));
  }
  g.fillStyle = '#1b2629';
  g.fill(collect('aeroway', f => f.type === 3 && f.tags.class === 'apron'));
  g.strokeStyle = '#34474c';
  g.lineWidth = Math.max(.6, 2 ** (z - 12));
  g.stroke(collect('aeroway', f => f.type === 2 && f.tags.class === 'taxiway'));
  return c;
}

const rank = { city: 1, town: 2, village: 3 };
function names(l, z, x, y) {
  const out = [];
  for (const f of l?.features || []) {
    if (!rank[f.tags.class]) continue;
    const g = f.geometry, px = (g[1] >> 1) ^ -(g[1] & 1), py = (g[2] >> 1) ^ -(g[2] & 1);
    out.push({ name: f.tags['name:en'] || f.tags['name:latin'] || f.tags.name, big: f.tags.class === 'city', rank: rank[f.tags.class] * 100 + (f.tags.rank || 50), x: (x + px / l.extent) / 2 ** z, y: (y + py / l.extent) / 2 ** z });
  }
  return out;
}

/* ---- loading ---- */

let template;
async function address() {
  const r = await fetch(SOURCE);
  if (!r.ok) throw new Error('no map');
  return (await r.json()).tiles[0];
}

export class Tiles {
  constructor() { this.cache = new Map(); this.busy = 0; }
  get(z, x, y) {
    const key = `${z}/${x}/${y}`;
    let t = this.cache.get(key);
    if (t) { this.cache.delete(key); this.cache.set(key, t); return t; } // most recently used last
    if (this.busy >= 6) return null; // ask again on the next frame
    t = {};
    this.cache.set(key, t);
    if (this.cache.size > 90) this.cache.delete(this.cache.keys().next().value);
    this.load(t, key, z, x, y);
    return t;
  }
  async load(t, key, z, x, y) {
    this.busy++;
    try {
      const url = await (template ||= address());
      const r = await fetch(url.replace('{z}', z).replace('{x}', x).replace('{y}', y));
      if (!r.ok && r.status !== 404) throw new Error(r.status);
      const layers = {};
      if (r.ok) for (const [f, v] of new Reader(new Uint8Array(await r.arrayBuffer())).fields()) if (f === 3) { const l = layer(v); if (l) layers[l.name] = l; }
      t.image = paint(layers, z, Math.min(2, Math.max(1, Math.ceil(devicePixelRatio))));
      t.names = names(layers.place, z, x, y);
    } catch {
      template = undefined;
      setTimeout(() => this.cache.delete(key), 15000); // try again later
    } finally { this.busy--; }
  }
  // draw paints everything visible. left, top and size are in pixels of the
  // whole world at the current zoom.
  draw(g, left, top, size, w, h) {
    const z = Math.max(0, Math.min(MAX, Math.round(Math.log2(size / PX)))), n = 2 ** z, s = size / n, seen = new Map();
    for (let ty = Math.max(0, Math.floor(top / s)); ty <= Math.min(n - 1, Math.floor((top + h) / s)); ty++) {
      for (let tx = Math.floor(left / s); tx <= (left + w) / s; tx++) {
        const wx = ((tx % n) + n) % n, px = Math.round(tx * s - left), py = Math.round(ty * s - top);
        const pw = Math.round((tx + 1) * s - left) - px, ph = Math.round((ty + 1) * s - top) - py;
        let t = this.get(z, wx, ty);
        if (t?.image) g.drawImage(t.image, px, py, pw, ph);
        else for (let up = 1; up <= 4 && up <= z; up++) { // a coarser tile until it arrives
          const f = 2 ** up, p = this.cache.get(`${z - up}/${Math.floor(wx / f)}/${Math.floor(ty / f)}`);
          if (!p?.image) continue;
          const q = p.image.width / f;
          g.drawImage(p.image, (wx % f) * q, (ty % f) * q, q, q, px, py, pw, ph);
          t = p;
          break;
        }
        for (const p of t?.names || []) if (!seen.has(p.name)) seen.set(p.name, p);
      }
    }
    const boxes = [];
    g.textAlign = 'center';
    for (const p of [...seen.values()].sort((a, b) => a.rank - b.rank)) {
      if (boxes.length > 40) break;
      const x = p.x * size - left, y = p.y * size - top, half = p.name.length * (p.big ? 4.2 : 3.4) + 8;
      if (x < 0 || y < 0 || x > w || y > h || boxes.some(b => Math.abs(b[0] - x) < b[2] + half && Math.abs(b[1] - y) < 26)) continue;
      boxes.push([x, y, half]);
      g.font = p.big ? '600 13px system-ui' : '11.5px system-ui';
      g.fillStyle = p.big ? '#74888b' : '#5b6d70';
      g.fillText(p.name, x, y);
    }
  }
}
