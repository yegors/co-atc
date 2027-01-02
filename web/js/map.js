// A small map in Web Mercator on a canvas, with panning and zooming.
// The base map is decoration. Everything else is drawn by the caller, so the map
// works without internet access.

const TILE = 256;
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
const mercY = lat => 0.5 - Math.asinh(Math.tan(clamp(lat, -85, 85) * Math.PI / 180)) / (2 * Math.PI);
const mercX = lon => lon / 360 + 0.5;

export class SlippyMap {
  constructor(canvas, { lat, lon, zoom, ground, draw, click, move, grab, menu }) {
    Object.assign(this, { canvas, ground, draw, click, move, grab, menu, zoom, x: mercX(lon), y: mercY(lat) });
    this.g = canvas.getContext('2d');
    this.back = document.createElement('canvas').getContext('2d'); // the ground, kept until it changes
    this.stale = true;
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
    this.back.canvas.width = this.canvas.width;
    this.back.canvas.height = this.canvas.height;
    this.stale = true;
    this.render();
  }
  get size() { return TILE * 2 ** this.zoom; }
  get center() { return this.unproject(this.w / 2, this.h / 2); }
  project(lat, lon) { return [(mercX(lon) - this.x) * this.size + this.w / 2, (mercY(lat) - this.y) * this.size + this.h / 2]; }
  // along projects a point of a path, [time, lat, lon, ...], and remembers where
  // in the world it is.
  along(p) {
    const w = p.world ||= [mercX(p[2]), mercY(p[1])], size = this.size;
    return [(w[0] - this.x) * size + this.w / 2, (w[1] - this.y) * size + this.h / 2];
  }
  unproject(px, py) {
    const x = (px - this.w / 2) / this.size + this.x, y = (py - this.h / 2) / this.size + this.y;
    return [Math.atan(Math.sinh((0.5 - y) * 2 * Math.PI)) * 180 / Math.PI, (x - 0.5) * 360];
  }
  // frame is what tile layers need to know, in pixels of the whole world.
  get frame() { return [this.x * this.size - this.w / 2, this.y * this.size - this.h / 2, this.size, this.w, this.h]; }
  // pixels per nautical mile at a latitude
  scale(lat) { return this.size / (21639 * Math.cos(lat * Math.PI / 180)); }

  zoomAt(px, py, delta) {
    const before = [(px - this.w / 2) / this.size + this.x, (py - this.h / 2) / this.size + this.y];
    this.zoom = clamp(this.zoom + delta, 4, 18);
    this.x = before[0] - (px - this.w / 2) / this.size;
    this.y = before[1] - (py - this.h / 2) / this.size;
    this.goal = null;
    this.move?.(true);
    this.wake?.();
  }
  // glide moves smoothly to a place.
  glide(lat, lon, zoom = this.zoom) {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
      Object.assign(this, { x: mercX(lon), y: mercY(lat), zoom });
      this.move?.(false);
      this.wake?.();
      return;
    }
    this.goal = { x: mercX(lon), y: mercY(lat), zoom };
    this.wake?.();
  }
  panBy(dx, dy) { this.x -= dx / this.size; this.y -= dy / this.size; this.goal = null; this.move?.(true); this.wake?.(); }

  listen() {
    const c = this.canvas, at = e => { const b = c.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
    let moved = 0, spread = 0;
    c.addEventListener('wheel', e => {
      e.preventDefault();
      this.zoomAt(...at(e), clamp(-e.deltaY * (e.deltaMode ? 20 : 1), -120, 120) / (e.ctrlKey ? 120 : 260));
    }, { passive: false });
    c.addEventListener('pointerdown', e => {
      if (e.button === 2) return;
      document.activeElement?.blur(); // so that the keys work the scope
      c.setPointerCapture(e.pointerId);
      // Something under the pointer may want the drag: a data block, a ruler.
      const hold = this.pointers.size ? null : this.grab?.(...at(e), e);
      if (hold) { this.held = hold; return; }
      this.pointers.set(e.pointerId, at(e));
      if (this.pointers.size === 1) moved = 0;
      spread = 0;
    });
    c.addEventListener('pointermove', e => {
      const old = this.pointers.get(e.pointerId), p = at(e);
      if (this.held) { this.held.move(...p); this.wake?.(); return; }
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
    c.addEventListener('contextmenu', e => { e.preventDefault(); this.menu?.(...at(e)); });
    const up = e => {
      if (this.held) { this.held.up?.(...at(e)); this.held = null; this.wake?.(); return; }
      const p = this.pointers.get(e.pointerId);
      this.pointers.delete(e.pointerId);
      if (p && e.type === 'pointerup' && moved <= 4 && !this.pointers.size) this.click?.(...p);
    };
    c.addEventListener('pointerup', up);
    c.addEventListener('pointercancel', up);
    c.addEventListener('dblclick', e => { if (!e.shiftKey) this.zoomAt(...at(e), 1); });
    c.addEventListener('keydown', e => {
      const pan = { ArrowLeft: [80, 0], ArrowRight: [-80, 0], ArrowUp: [0, 80], ArrowDown: [0, -80] }[e.key];
      if (pan) this.panBy(...pan);
      else if (e.key === '+' || e.key === '=') this.zoomAt(this.w / 2, this.h / 2, 0.5);
      else if (e.key === '-') this.zoomAt(this.w / 2, this.h / 2, -0.5);
      else return;
      e.preventDefault();
    });
  }

  // busy is while the picture moves by itself or by hand.
  get busy() { return !!(this.goal || this.held || this.pointers.size); }
  render() {
    if (!this.w) return;
    if (this.goal) {
      const d = this.goal, k = 0.16;
      this.x += (d.x - this.x) * k; this.y += (d.y - this.y) * k; this.zoom += (d.zoom - this.zoom) * k;
      if (Math.abs(d.x - this.x) * this.size < .3 && Math.abs(d.y - this.y) * this.size < .3 && Math.abs(d.zoom - this.zoom) < .003) this.goal = null;
      this.move?.(false);
    }
    const g = this.g, b = this.back, place = [this.x, this.y, this.zoom].join(), t = performance.now();
    // Ten seconds: weather pictures get old and lost tiles are tried again.
    if (this.stale || place !== this.place || t - this.drawn > 10000) {
      this.stale = false; this.place = place; this.drawn = t;
      b.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
      b.clearRect(0, 0, this.w, this.h);
      this.ground?.(b, this);
    }
    g.setTransform(1, 0, 0, 1, 0, 0);
    g.clearRect(0, 0, this.canvas.width, this.canvas.height);
    if (b.canvas.width && b.canvas.height) g.drawImage(b.canvas, 0, 0);
    g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    this.draw?.(g, this);
  }
}
