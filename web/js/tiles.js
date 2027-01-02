// Vector map tiles, drawn in our own colours. Data: OpenFreeMap
// (https://openfreemap.org, no key needed) from OpenStreetMap, in the
// OpenMapTiles schema. The format is the Mapbox Vector Tile specification 2.1.

const SOURCE = 'https://tiles.openfreemap.org/planet';
const PX = 512, MAX = 14;
const wanted = new Set(['water', 'transportation', 'aeroway', 'boundary', 'place', 'building', 'park']);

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

// Road widths grow with the class; each theme only sets colours.
const roads = [['minor', .8, 13], ['tertiary', 1, 12], ['secondary', 1.1, 10], ['primary', 1.3, 8], ['trunk', 1.6, 6], ['motorway', 2, 5]];
export const themes = {
  scope: { land: '#05080a', water: '#05080a', coast: '#1d4450', border: '#263238', roads: [null, null, null, null, '#0e1517', '#121b1e'], apron: '#10181a', taxi: '#22302f', building: '#0d1416', city: '#4c5d5e', town: '#364445' },
  dark: { land: '#0c1214', water: '#07202b', coast: '#12313d', border: '#334348', roads: ['#141c1f', '#161f22', '#182226', '#1b272b', '#212f34', '#273840'], apron: '#192427', taxi: '#37494c', building: '#131c1f', park: '#0d1715', city: '#7b8d8e', town: '#5c6d6e' },
  light: { land: '#eceeea', water: '#b9d3df', coast: '#8fb4c4', border: '#8d989b', roads: ['#dfe2dd', '#d6dad4', '#ccd1cb', '#c1c7c0', '#b4bbb5', '#a9b1ab'], apron: '#d9dcd6', taxi: '#a3aba6', building: '#dcdfd9', park: '#dbe6d6', city: '#39474a', town: '#667376', light: true },
};

// paint draws a tile. Beyond the deepest zoom, sub names the part of the
// parent tile to enlarge, so that lines stay sharp.
function paint(layers, z, scale, th, sub) {
  const c = document.createElement('canvas');
  c.width = c.height = PX * scale;
  const g = c.getContext('2d'), f = sub?.f || 1;
  g.scale(scale, scale);
  g.fillStyle = th.land;
  g.fillRect(0, 0, PX, PX);
  if (sub) { g.translate(-sub.x * PX, -sub.y * PX); g.scale(f, f); }
  g.lineJoin = g.lineCap = 'round';
  const collect = (name, test) => {
    const p = new Path2D(), l = layers[name];
    for (const ft of l?.features || []) if (test(ft)) trace(p, ft, PX / l.extent);
    return p;
  };
  if (th.park) { g.fillStyle = th.park; g.fill(collect('park', x => x.type === 3)); }
  const water = collect('water', x => x.type === 3);
  g.fillStyle = th.water;
  g.fill(water);
  if (th.coast) { g.strokeStyle = th.coast; g.lineWidth = (th.water === th.land ? 1.2 : .8) / f; g.stroke(water); }
  g.strokeStyle = th.border;
  g.lineWidth = 1 / f;
  g.setLineDash([5 / f, 4 / f]);
  g.stroke(collect('boundary', x => x.type === 2 && x.tags.admin_level <= 4 && !x.tags.maritime));
  g.setLineDash([]);
  roads.forEach(([cls, width, from], i) => {
    if (z < from || !th.roads[i]) return;
    g.strokeStyle = th.roads[i];
    g.lineWidth = width * (z > 14 ? 3 : z > 11 ? 1.6 : 1) / f;
    g.stroke(collect('transportation', x => x.type === 2 && x.tags.class === cls && x.tags.brunnel !== 'tunnel'));
  });
  g.fillStyle = th.apron;
  g.fill(collect('aeroway', x => x.type === 3 && x.tags.class === 'apron'));
  g.strokeStyle = th.taxi;
  g.lineWidth = Math.max(.6, 2 ** (z - 12)) / f;
  g.stroke(collect('aeroway', x => x.type === 2 && x.tags.class === 'taxiway'));
  if (z >= 13) { g.fillStyle = th.building; g.fill(collect('building', x => x.type === 3)); }
  return c;
}

const zig = v => (v >> 1) ^ -(v & 1);
const rank = { city: 1, town: 2, village: 3 };
function names(l, z, x, y) {
  const out = [];
  for (const f of l?.features || []) {
    if (!rank[f.tags.class]) continue;
    const g = f.geometry, px = zig(g[1]), py = zig(g[2]);
    out.push({ name: f.tags['name:en'] || f.tags['name:latin'] || f.tags.name, big: f.tags.class === 'city', rank: rank[f.tags.class] * 100 + (f.tags.rank || 50), x: (x + px / l.extent) / 2 ** z, y: (y + py / l.extent) / 2 ** z });
  }
  return out;
}
// surface lists taxiway letters and gate numbers.
function surface(l, z, x, y) {
  const out = [];
  for (const f of l?.features || []) {
    if (!f.tags.ref || !['taxiway', 'gate'].includes(f.tags.class)) continue;
    const pts = [];
    let px = 0, py = 0;
    for (let i = 0, g = f.geometry; i < g.length;) {
      const cmd = g[i] & 7, n = g[i++] >> 3;
      if (cmd === 7) continue;
      for (let j = 0; j < n; j++) { px += zig(g[i]); py += zig(g[i + 1]); i += 2; pts.push([px, py]); }
    }
    const m = pts[pts.length >> 1];
    if (m[0] >= 0 && m[1] >= 0 && m[0] <= l.extent && m[1] <= l.extent) out.push({ ref: f.tags.ref, gate: f.tags.class === 'gate', x: (x + m[0] / l.extent) / 2 ** z, y: (y + m[1] / l.extent) / 2 ** z });
  }
  return out;
}

/* ---- loading ---- */

// Called when a tile or picture has come and the map should be drawn again.
let news = () => {};
export const onNews = fn => { news = fn; };

let template;
async function address() {
  const r = await fetch(SOURCE);
  if (!r.ok) throw new Error('no map');
  return (await r.json()).tiles[0];
}

// each calls fn for every tile of zoom z in view, with its place on screen.
function each(z, left, top, size, w, h, fn) {
  const n = 2 ** z, s = size / n;
  for (let ty = Math.max(0, Math.floor(top / s)); ty <= Math.min(n - 1, Math.floor((top + h) / s)); ty++) {
    for (let tx = Math.floor(left / s); tx <= (left + w) / s; tx++) {
      const px = Math.round(tx * s - left), py = Math.round(ty * s - top);
      fn(((tx % n) + n) % n, ty, px, py, Math.round((tx + 1) * s - left) - px, Math.round((ty + 1) * s - top) - py);
    }
  }
}

class Cache {
  constructor(max) { this.map = new Map(); this.max = max; }
  get(k) { const v = this.map.get(k); if (v) { this.map.delete(k); this.map.set(k, v); } return v; } // most recently used last
  set(k, v) { this.map.set(k, v); if (this.map.size > this.max) this.map.delete(this.map.keys().next().value); }
}

export class Tiles {
  constructor(theme) { this.theme = theme; this.images = new Cache(120); this.data = new Cache(60); this.busy = 0; }
  setTheme(t) { if (t !== this.theme) { this.theme = t; this.images = new Cache(120); } }
  // source loads and decodes a tile; the result is shared by all themes.
  source(z, x, y) {
    const key = `${z}/${x}/${y}`;
    let t = this.data.get(key);
    if (t || this.busy >= 6) return t;
    this.data.set(key, t = {});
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
      t.names = names(layers.place, z, x, y);
      t.surface = z === MAX ? surface(layers.aeroway, z, x, y) : [];
      t.layers = layers;
    } catch {
      template = undefined;
      setTimeout(() => { this.data.map.delete(key); news(); }, 15000); // try again later
    } finally { this.busy--; news(); }
  }
  image(z, x, y) {
    const key = `${z}/${x}/${y}`;
    let i = this.images.get(key);
    if (i) return i;
    if (this.painted > 2) { news(); return i; } // a few per frame keeps panning smooth
    const up = Math.max(0, z - MAX), f = 2 ** up, t = this.source(z - up, Math.floor(x / f), Math.floor(y / f));
    if (!t?.layers) return null;
    this.painted++;
    i = paint(t.layers, z, Math.min(2, Math.max(1, Math.ceil(devicePixelRatio))), themes[this.theme], up ? { f, x: x % f, y: y % f } : null);
    this.images.set(key, i);
    return i;
  }
  // draw paints everything visible. left, top and size are in pixels of the
  // whole world at the current zoom.
  draw(g, left, top, size, w, h) {
    const z = Math.max(0, Math.min(MAX + 4, Math.round(Math.log2(size / PX))));
    this.painted = 0;
    each(z, left, top, size, w, h, (x, y, px, py, pw, ph) => {
      const t = this.image(z, x, y);
      if (t) { g.drawImage(t, px, py, pw, ph); return; }
      for (let up = 1; up <= 5 && up <= z; up++) { // a coarser tile until it arrives
        const f = 2 ** up, p = this.images.map.get(`${z - up}/${Math.floor(x / f)}/${Math.floor(y / f)}`);
        if (!p) continue;
        const q = p.width / f;
        g.drawImage(p, (x % f) * q, (y % f) * q, q, q, px, py, pw, ph);
        break;
      }
    });
  }
  // words calls back with what is written in the tiles in view.
  words(left, top, size, w, h) {
    const z = Math.max(0, Math.min(MAX, Math.round(Math.log2(size / PX)))), seen = new Map(), surf = [];
    each(z, left, top, size, w, h, (x, y) => {
      const t = this.data.map.get(`${z}/${x}/${y}`);
      for (const p of t?.names || []) if (!seen.has(p.name)) seen.set(p.name, p);
      if (t?.surface) surf.push(...t.surface);
    });
    return { places: [...seen.values()].sort((a, b) => a.rank - b.rank), surface: surf };
  }
}

/* ---- picture tiles: charts, satellite and weather ---- */

const edge = 20037508.343;
// A source has min and max zoom, url(z, x, y), and for weather the minutes
// after which it is out of date.
export class Pictures {
  constructor(src) { this.src = src; this.cache = new Cache(160); this.busy = 0; this.age = Date.now(); }
  get(z, x, y, night) {
    const key = `${z}/${x}/${y}/${night}`;
    let t = this.cache.get(key);
    if (t || this.busy >= 8) return t;
    this.cache.set(key, t = {});
    const img = new Image();
    this.busy++;
    img.onload = () => {
      this.busy--; news();
      if (!night) { t.image = img; return; }
      const c = document.createElement('canvas');
      c.width = img.width; c.height = img.height;
      const g = c.getContext('2d');
      g.filter = 'invert(1) hue-rotate(180deg) saturate(.75) brightness(.82)';
      g.drawImage(img, 0, 0);
      t.image = c;
    };
    img.onerror = () => { this.busy--; t.none = true; news(); };
    img.src = this.src.url(z, x, y);
    return t;
  }
  draw(g, left, top, size, w, h, alpha = 1, night = false) {
    const s = this.src, want = Math.round(Math.log2(size / 256) + (s.sharp ? Math.log2(Math.min(2, devicePixelRatio)) * .5 : 0));
    if (want < s.min - 1) return;
    if (s.minutes && Date.now() - this.age > s.minutes * 60000) { this.cache = new Cache(160); this.age = Date.now(); }
    const z = Math.max(s.min, Math.min(s.max, want));
    g.globalAlpha = alpha;
    each(z, left, top, size, w, h, (x, y, px, py, pw, ph) => {
      const t = this.get(z, x, y, night);
      if (t?.image) { g.drawImage(t.image, px, py, pw, ph); return; }
      if (t?.none) return;
      for (let up = 1; up <= 4 && z - up >= s.min; up++) {
        const f = 2 ** up, p = this.cache.map.get(`${z - up}/${Math.floor(x / f)}/${Math.floor(y / f)}/${night}`)?.image;
        if (!p) continue;
        const q = p.width / f;
        g.drawImage(p, (x % f) * q, (y % f) * q, q, q, px, py, pw, ph);
        break;
      }
    });
    g.globalAlpha = 1;
  }
}

const faa = (name, min, max) => ({ min, max, sharp: true, chart: true, credit: 'Charts: FAA Aeronautical Information Services', url: (z, x, y) => `https://tiles.arcgis.com/tiles/ssFJjBXIUyZDrSYZ/arcgis/rest/services/${name}/MapServer/tile/${z}/${y}/${x}` });
const wms = (base, layer, extra) => (z, x, y) => {
  const s = 2 * edge / 2 ** z, l = x * s - edge, t = edge - y * s;
  return `${base}?SERVICE=WMS&VERSION=1.3.0&REQUEST=GetMap&LAYERS=${layer}&STYLES=&CRS=EPSG:3857&BBOX=${l},${t - s},${l + s},${t}&WIDTH=256&HEIGHT=256&FORMAT=image/png&TRANSPARENT=true${extra || ''}`;
};
export const sources = {
  sectional: faa('VFR_Sectional', 8, 12), terminal: faa('VFR_Terminal', 10, 12), low: faa('IFR_AreaLow', 7, 12), high: faa('IFR_High', 5, 9),
  satellite: { min: 1, max: 18, sharp: true, credit: 'Imagery: Esri, Maxar, Earthstar Geographics', url: (z, x, y) => `https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/${z}/${y}/${x}` },
  nexrad: { min: 3, max: 10, minutes: 5, credit: 'Radar: NEXRAD via Iowa State University', url: (z, x, y) => `https://mesonet.agron.iastate.edu/cache/tile.py/1.0.0/nexrad-n0q-900913/${z}/${x}/${y}.png?${Math.floor(Date.now() / 300000)}` },
  canada: { min: 3, max: 9, minutes: 6, credit: 'Radar: Environment and Climate Change Canada', url: wms('https://geo.weather.gc.ca/geomet', 'RADAR_1KM_RRAI') },
  clouds: { min: 2, max: 7, minutes: 15, credit: 'Clouds: NOAA nowCOAST', url: wms('https://nowcoast.noaa.gov/geoserver/satellite/wms', 'global_longwave_imagery_mosaic') },
  airspace: { min: 4, max: 11, credit: 'Airspace: openAIP via ADS-B Exchange', url: (z, x, y) => `https://map.adsbexchange.com/mapproxy/tiles/1.0.0/openaip/ul_grid/${z}/${x}/${y}.png` },
};
