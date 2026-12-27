// A small map in Web Mercator on a canvas, with panning and zooming.
// The base map is decoration. Everything else is drawn by the caller, so the map
// works without internet access.

const TILE = 256;
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
const mercY = lat => 0.5 - Math.asinh(Math.tan(clamp(lat, -85, 85) * Math.PI / 180)) / (2 * Math.PI);
const mercX = lon => lon / 360 + 0.5;

export class SlippyMap {
  constructor(canvas, { lat, lon, zoom, tiles, draw, click, move }) {
    Object.assign(this, { canvas, tiles, draw, click, move, zoom, x: mercX(lon), y: mercY(lat) });
    this.g = canvas.getContext('2d');
    this.pointers = new Map();
    this.goal = null;
    new ResizeObserver(() => this.resize()).observe(canvas);
    this.resize();
    this.listen();
  }
  resize() {
    this.dpr = Math.min(devicePixelRatio, 2);
    this.w = this.canvas.clientWidth;
    this.h = this.canvas.clientHeight;
    this.canvas.width = Math.round(this.w * this.dpr);
    this.canvas.height = Math.round(this.h * this.dpr);
    this.render();
  }
  get size() { return TILE * 2 ** this.zoom; }
  get center() { return this.unproject(this.w / 2, this.h / 2); }
  project(lat, lon) { return [(mercX(lon) - this.x) * this.size + this.w / 2, (mercY(lat) - this.y) * this.size + this.h / 2]; }
  unproject(px, py) {
    const x = (px - this.w / 2) / this.size + this.x, y = (py - this.h / 2) / this.size + this.y;
    return [Math.atan(Math.sinh((0.5 - y) * 2 * Math.PI)) * 180 / Math.PI, (x - 0.5) * 360];
  }
  // pixels per nautical mile at a latitude
  scale(lat) { return this.size / (21639 * Math.cos(lat * Math.PI / 180)); }

  zoomAt(px, py, delta) {
    const before = [(px - this.w / 2) / this.size + this.x, (py - this.h / 2) / this.size + this.y];
    this.zoom = clamp(this.zoom + delta, 4, 17);
    this.x = before[0] - (px - this.w / 2) / this.size;
    this.y = before[1] - (py - this.h / 2) / this.size;
    this.goal = null;
    this.move?.(true);
  }
  // glide moves smoothly to a place.
  glide(lat, lon, zoom = this.zoom) {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
      Object.assign(this, { x: mercX(lon), y: mercY(lat), zoom });
      this.move?.(false);
      return;
    }
    this.goal = { x: mercX(lon), y: mercY(lat), zoom };
  }
  panBy(dx, dy) { this.x -= dx / this.size; this.y -= dy / this.size; this.goal = null; this.move?.(true); }

  listen() {
    const c = this.canvas, at = e => { const b = c.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
    let moved = 0, spread = 0;
    c.addEventListener('wheel', e => {
      e.preventDefault();
      this.zoomAt(...at(e), clamp(-e.deltaY * (e.deltaMode ? 20 : 1), -120, 120) / (e.ctrlKey ? 120 : 260));
    }, { passive: false });
    c.addEventListener('pointerdown', e => {
      c.setPointerCapture(e.pointerId);
      this.pointers.set(e.pointerId, at(e));
      if (this.pointers.size === 1) moved = 0;
      spread = 0;
    });
    c.addEventListener('pointermove', e => {
      const old = this.pointers.get(e.pointerId), p = at(e);
      if (!old) { this.hover?.(...p); return; }
      this.pointers.set(e.pointerId, p);
      if (this.pointers.size === 1) {
        moved += Math.hypot(p[0] - old[0], p[1] - old[1]);
        if (moved > 4) this.panBy(p[0] - old[0], p[1] - old[1]);
      } else {
        const [a, b] = [...this.pointers.values()], d = Math.hypot(a[0] - b[0], a[1] - b[1]);
        if (spread) this.zoomAt((a[0] + b[0]) / 2, (a[1] + b[1]) / 2, Math.log2(d / spread));
        spread = d;
        moved = 99;
      }
    });
    const up = e => {
      const p = this.pointers.get(e.pointerId);
      this.pointers.delete(e.pointerId);
      if (p && e.type === 'pointerup' && moved <= 4 && !this.pointers.size) this.click?.(...p);
    };
    c.addEventListener('pointerup', up);
    c.addEventListener('pointercancel', up);
    c.addEventListener('dblclick', e => this.zoomAt(...at(e), 1));
    c.addEventListener('keydown', e => {
      const pan = { ArrowLeft: [80, 0], ArrowRight: [-80, 0], ArrowUp: [0, 80], ArrowDown: [0, -80] }[e.key];
      if (pan) this.panBy(...pan);
      else if (e.key === '+' || e.key === '=') this.zoomAt(this.w / 2, this.h / 2, 0.5);
      else if (e.key === '-') this.zoomAt(this.w / 2, this.h / 2, -0.5);
      else return;
      e.preventDefault();
    });
  }

  render() {
    if (!this.w) return;
    if (this.goal) {
      const d = this.goal, k = 0.16;
      this.x += (d.x - this.x) * k; this.y += (d.y - this.y) * k; this.zoom += (d.zoom - this.zoom) * k;
      if (Math.abs(d.x - this.x) * this.size < .3 && Math.abs(d.y - this.y) * this.size < .3 && Math.abs(d.zoom - this.zoom) < .003) this.goal = null;
      this.move?.(false);
    }
    const g = this.g;
    g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    g.clearRect(0, 0, this.w, this.h);
    if (this.tiles) this.tiles.draw(g, this.x * this.size - this.w / 2, this.y * this.size - this.h / 2, this.size, this.w, this.h);
    this.draw?.(g, this);
  }
}
