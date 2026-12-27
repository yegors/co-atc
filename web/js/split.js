// Borders between parts of a page that can be dragged. The size goes into a
// CSS variable of the page and is remembered; double-click resets it.
import { store } from './util.js';

// <i class="split" data-size="--name" data-of="id of the part that gets the size" data-dir="x|y" data-from="start|end">
export function start(root) {
  const sizes = store('sizes') || {};
  for (const [k, v] of Object.entries(sizes)) root.style.setProperty(k, `${v}px`);
  for (const s of root.querySelectorAll('.split')) {
    const { size, of, dir, from } = s.dataset, x = dir === 'x', part = document.getElementById(of);
    const now = () => x ? part.offsetWidth : part.offsetHeight;
    const set = v => { sizes[size] = Math.max(60, Math.round(v)); root.style.setProperty(size, `${sizes[size]}px`); };
    const done = () => { sizes[size] = now(); store('sizes', sizes); };
    s.tabIndex = 0; s.setAttribute('role', 'separator'); s.setAttribute('aria-orientation', x ? 'vertical' : 'horizontal'); s.title = 'Drag to resize, double-click to reset';
    let held = null;
    s.onpointerdown = e => { if (e.button) return; e.preventDefault(); s.setPointerCapture(e.pointerId); held = [x ? e.clientX : e.clientY, now()]; s.classList.add('held'); };
    s.onpointermove = e => { if (held) set(held[1] + ((x ? e.clientX : e.clientY) - held[0]) * (from === 'end' ? -1 : 1)); };
    s.onpointerup = s.onpointercancel = () => { if (held) done(); held = null; s.classList.remove('held'); };
    s.ondblclick = () => { delete sizes[size]; root.style.removeProperty(size); store('sizes', sizes); };
    s.onkeydown = e => {
      const k = { ArrowLeft: x && -1, ArrowRight: x && 1, ArrowUp: !x && -1, ArrowDown: !x && 1 }[e.key];
      if (!k) return;
      e.preventDefault(); e.stopPropagation(); set(now() + k * 16 * (from === 'end' ? -1 : 1)); done();
    };
  }
}
