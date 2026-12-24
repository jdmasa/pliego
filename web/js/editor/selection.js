// Selection model (editor.md §10.7, §11.1): a list of element ids of the current spread; the primary item
// is the last one clicked. Hit testing with a minimum hit area, Alt+click cycling and the rubber band.

import { elementCorners } from '../model/geometry.js';
import { toLocal } from './transform.js';

export class Selection {
  constructor(onChange = () => {}) {
    /** @type {string[]} */ this.ids = [];
    /** @type {string|null} */ this.primary = null;
    this.onChange = onChange;
  }

  get size() { return this.ids.length; }
  has(id) { return this.ids.includes(id); }

  set(ids, primary = ids[ids.length - 1] ?? null) {
    const next = [...new Set(ids)];
    const same = next.length === this.ids.length && next.every((id, i) => id === this.ids[i]) && primary === this.primary;
    this.ids = next;
    this.primary = next.includes(primary) ? primary : next[next.length - 1] ?? null;
    if (!same) this.onChange();
  }

  /** Shift/Ctrl+click: add or remove. */
  toggle(id) {
    if (this.has(id)) this.set(this.ids.filter((x) => x !== id));
    else this.set([...this.ids, id], id);
  }

  clear() { this.set([]); }

  /** Keep only ids that still exist. */
  prune(existing) {
    const ok = new Set(existing);
    if (this.ids.some((id) => !ok.has(id))) this.set(this.ids.filter((id) => ok.has(id)), ok.has(this.primary) ? this.primary : undefined);
  }
}

/** True when (px, py) lies in the element's rotated box grown to at least `minMm` on each side. */
export function hitsElement(el, px, py, minMm = 0) {
  if (typeof el.w !== 'number' || typeof el.h !== 'number') return false;
  const [lx, ly] = toLocal(el, px, py);
  return Math.abs(lx) <= Math.max(el.w, minMm) / 2 && Math.abs(ly) <= Math.max(el.h, minMm) / 2;
}

/** Visible elements under a point, top-most first. */
export function hitList(elements, px, py, minMm = 0) {
  const out = [];
  for (let i = elements.length - 1; i >= 0; i--) {
    const el = elements[i];
    if (!el || el.hidden) continue;
    if (hitsElement(el, px, py, minMm)) out.push(el);
  }
  return out;
}

/**
 * Alt+click: the item underneath the selected one at this point (cycles back to the top).
 * @returns {any|null}
 */
export function cycleHit(elements, px, py, selectedId, minMm = 0) {
  const list = hitList(elements, px, py, minMm);
  if (!list.length) return null;
  const i = list.findIndex((e) => e.id === selectedId);
  return list[(i + 1) % list.length];
}

/** Rubber band: unlocked, visible items whose rotated box lies fully inside [x0, y0, x1, y1]. */
export function bandSelect(elements, x0, y0, x1, y1) {
  const lx = Math.min(x0, x1), hx = Math.max(x0, x1), ly = Math.min(y0, y1), hy = Math.max(y0, y1);
  return elements.filter((el) => !el.hidden && !el.locked && typeof el.w === 'number' && typeof el.h === 'number'
    && elementCorners(el).every(([x, y]) => x >= lx && x <= hx && y >= ly && y <= hy)).map((e) => e.id);
}
