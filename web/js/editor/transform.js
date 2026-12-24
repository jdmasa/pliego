// Pure editor geometry (editor.md §10.5, §11.2–11.5): move, resize with a fixed anchor under rotation,
// rotate, cover `on` re-expression, crop pan / zoom / turn / flip focus maps. No DOM, no state: every
// function takes plain element objects and returns new values; callers decide what to commit.
//
// Element space (format §3): x, y = top-left of the UNROTATED box (relative to the `on` panel origin on wrap
// covers: absolute = x + _origin[0]), w × h unrotated, rotation clockwise in degrees about the centre.

import { DEG } from '../util/units.js';
import { elementOrigin, rotatedBBox } from '../model/geometry.js';
import { cropWindow, turnedSize } from '../model/crop.js';
import { normAngle, r3, r4 } from './units.js';

export const MIN_SIZE = 1; // mm

/** Spread-space centre of an element. */
export function centre(el) {
  const [x0, y0] = elementOrigin(el);
  return [x0 + (+el.w || 0) / 2, y0 + (+el.h || 0) / 2];
}

/** Rotate a vector clockwise (y down) by `deg`. */
export function rotateVec(x, y, deg) {
  if (!deg) return [x, y];
  const c = Math.cos(deg * DEG), s = Math.sin(deg * DEG);
  return [x * c - y * s, x * s + y * c];
}

/** A spread point in the element's local frame, relative to its centre (unrotated axes). */
export function toLocal(el, px, py) {
  const [cx, cy] = centre(el);
  return rotateVec(px - cx, py - cy, -(+el.rotation || 0));
}

/** A spread-space delta expressed in the element's local axes. */
export function deltaToLocal(el, dx, dy) {
  return rotateVec(dx, dy, -(+el.rotation || 0));
}

/** Move by (dx, dy) mm: x, y and baked.bbox (same space, format §6.4) move together. Returns a new object. */
export function moveBy(el, dx, dy) {
  const out = { ...el, x: (+el.x || 0) + dx, y: (+el.y || 0) + dy };
  if (el.baked && Array.isArray(el.baked.bbox)) {
    const b = el.baked.bbox;
    out.baked = { ...el.baked, bbox: [b[0] + dx, b[1] + dy, b[2], b[3]] };
  }
  return out;
}

/** Wrap-cover panels in left-to-right order: [{on, rect}] (empty for other spreads). */
export function coverPanels(info) {
  if (!info || !info.origins) return [];
  const map = { 'back-cover': 'back', spine: 'spine', 'front-cover': 'front' };
  return (info.pages || []).filter((p) => map[p.role]).map((p) => ({ on: map[p.role], rect: p.rect }))
    .sort((a, b) => a.rect[0] - b.rect[0]);
}

/** The panel containing spread x (ties: the left one); outside: the nearest end panel. */
export function panelAt(info, x) {
  const panels = coverPanels(info);
  if (!panels.length) return null;
  for (const p of panels) if (x >= p.rect[0] && x <= p.rect[0] + p.rect[2]) return p.on;
  return x < panels[0].rect[0] ? panels[0].on : panels[panels.length - 1].on;
}

/**
 * On wrap covers (info.origins), re-express an element relative to the panel that contains its centre
 * (editor.md §11.2, ADR-006): `on`, x, y, baked.bbox and the derived `_origin`. Other spreads: unchanged.
 */
export function reanchor(el, info) {
  // x- items keep their `on` (only x, y, w, h, rotation, opacity, locked, hidden, baked are editable, §4.5).
  if (!info || !info.origins || String(el.type).startsWith('x-')) return el;
  const [cx] = centre(el);
  const on = panelAt(info, cx);
  if (!on) return el;
  const oldO = el._origin || [0, 0];
  const newO = info.origins[on] || [0, 0];
  const dx = (oldO[0] || 0) - newO[0], dy = (oldO[1] || 0) - newO[1];
  const out = { ...el, on, x: (+el.x || 0) + dx, y: (+el.y || 0) + dy, _origin: [newO[0], newO[1]] };
  if (el.baked && Array.isArray(el.baked.bbox)) {
    const b = el.baked.bbox;
    out.baked = { ...el.baked, bbox: [b[0] + dx, b[1] + dy, b[2], b[3]] };
  }
  return out;
}

/** Recompute `_origin` from `on` (after the cover geometry changed). */
export function refreshOrigin(el, info) {
  if (el.on && info?.origins?.[el.on]) { const o = info.origins[el.on]; el._origin = [o[0], o[1]]; }
  return el;
}

/**
 * Resize from a handle with the opposite corner or edge fixed in spread space (editor.md §11.3).
 * @param {any} el the element at the start of the drag
 * @param {number} hx -1 (left), 0, 1 (right)
 * @param {number} hy -1 (top), 0, 1 (bottom)
 * @param {number} px pointer x in spread mm
 * @param {number} py pointer y in spread mm
 * @param {{keepAspect?: boolean, centred?: boolean, min?: number}} [opts]
 * @returns {{x:number, y:number, w:number, h:number}}
 */
export function resizeBox(el, hx, hy, px, py, opts = {}) {
  const min = opts.min ?? MIN_SIZE;
  const w0 = +el.w, h0 = +el.h;
  const [lx, ly] = toLocal(el, px, py);
  const ax = -hx * w0 / 2, ay = -hy * h0 / 2; // anchor (local, from the centre)
  let w = w0, h = h0;
  if (opts.centred) {
    if (hx) w = Math.max(min, 2 * hx * lx);
    if (hy) h = Math.max(min, 2 * hy * ly);
  } else {
    if (hx) w = Math.max(min, hx * (lx - ax));
    if (hy) h = Math.max(min, hy * (ly - ay));
  }
  if (opts.keepAspect && hx && hy && w0 > 0 && h0 > 0) {
    const s = Math.max(w / w0, h / h0, min / w0, min / h0);
    w = w0 * s; h = h0 * s;
  }
  let lcx = 0, lcy = 0;
  if (!opts.centred) {
    if (hx) lcx = ax + hx * w / 2;
    if (hy) lcy = ay + hy * h / 2;
  }
  const [c0x, c0y] = centre(el);
  const [dx, dy] = rotateVec(lcx, lcy, +el.rotation || 0);
  const o = el._origin || [0, 0];
  return { x: c0x + dx - w / 2 - (o[0] || 0), y: c0y + dy - h / 2 - (o[1] || 0), w, h };
}

/** Local positions of the 8 handles: [hx, hy] with hx, hy in {-1, 0, 1}. */
export const HANDLES = [[-1, -1], [0, -1], [1, -1], [1, 0], [1, 1], [0, 1], [-1, 1], [-1, 0]];

/** Spread-space position of a handle (hx, hy) of an element. */
export function handlePoint(el, hx, hy) {
  const [cx, cy] = centre(el);
  const [dx, dy] = rotateVec(hx * el.w / 2, hy * el.h / 2, +el.rotation || 0);
  return [cx + dx, cy + dy];
}

/** Spread-space position of the rotation handle, `offMm` above the top edge's midpoint. */
export function rotationHandlePoint(el, offMm) {
  const [cx, cy] = centre(el);
  const [dx, dy] = rotateVec(0, -el.h / 2 - offMm, +el.rotation || 0);
  return [cx + dx, cy + dy];
}

/**
 * Rotation angle from the centre to the pointer (+90°, so "up" is 0), normalised to (−180, 180].
 * `step` snaps to 15° steps (Shift); otherwise it sticks to 0, ±90, 180 within 2°.
 */
export function angleFromPointer(cx, cy, px, py, step = false) {
  let a = normAngle(Math.atan2(py - cy, px - cx) / DEG + 90);
  if (step) return normAngle(Math.round(a / 15) * 15);
  for (const t of [0, 90, -90, 180, -180]) if (Math.abs(a - t) <= 2) return normAngle(t);
  return a;
}

/** Commit precision (editor.md §10.5): positions 0.001 mm, angles 0.001°, crop 4 decimals. */
export function roundEl(el) {
  const out = { ...el };
  for (const k of ['x', 'y', 'w', 'h']) if (typeof out[k] === 'number') out[k] = r3(out[k]);
  if (typeof out.rotation === 'number') out.rotation = r3(normAngle(out.rotation));
  if (typeof out.zoom === 'number') out.zoom = r4(out.zoom);
  if (Array.isArray(out.focus)) out.focus = [r4(out.focus[0]), r4(out.focus[1])];
  if (typeof out.opacity === 'number') out.opacity = r4(out.opacity);
  if (out.baked && Array.isArray(out.baked.bbox)) out.baked = { ...out.baked, bbox: out.baked.bbox.map(r3) };
  return out;
}

// ---------------------------------------------------------------- photo crop (format §5.2, editor.md §11.5)

const fitOf = (el) => (el.fit === 'contain' ? 'contain' : 'fill');

/** Displayed picture size (upright media size, then `turn`), or null without media. */
export function displayedSize(el, media) {
  if (!media || !(media.width > 0) || !(media.height > 0)) return null;
  return turnedSize(media.width, media.height, el.turn || 0);
}

/** Clamp a focus so no unexpected gap appears (editor.md §11.5). */
export function clampFocus(el, media, focus = el.focus || [0.5, 0.5]) {
  const d = displayedSize(el, media);
  if (!d || !(el.w > 0) || !(el.h > 0)) return [focus[0], focus[1]];
  const [IW, IH] = d;
  const win = cropWindow(IW, IH, el.w, el.h, fitOf(el), el.zoom, focus);
  const lim = (f, vw, I) => {
    const a = vw / (2 * I);
    const lo = Math.min(a, 1 - a), hi = Math.max(a, 1 - a);
    return Math.min(hi, Math.max(lo, f));
  };
  return [lim(focus[0], win.w, IW), lim(focus[1], win.h, IH)];
}

/** Pan the picture by a local-space drag (dx, dy) mm: returns the new (clamped) focus. */
export function panFocus(el, media, dx, dy) {
  const d = displayedSize(el, media);
  const f = el.focus || [0.5, 0.5];
  if (!d) return [f[0], f[1]];
  const [IW, IH] = d;
  const win = cropWindow(IW, IH, el.w, el.h, fitOf(el), el.zoom, f);
  const next = [f[0] - dx * (win.w / el.w) / IW, f[1] - dy * (win.h / el.h) / IH];
  return clampFocus(el, media, next);
}

/** Zoom about the frame centre (focus unchanged, then clamped). */
export function zoomPhoto(el, media, zoom) {
  const z = Math.min(100, Math.max(0.05, zoom));
  const tmp = { ...el, zoom: z };
  return { zoom: z, focus: clampFocus(tmp, media, el.focus || [0.5, 0.5]) };
}

/** Turn the visible picture 90° right (dir = 1) or left (dir = -1): {turn, focus}. */
export function rotatePhoto(el, dir) {
  const mirrored = el.flip === 'h' || el.flip === 'v';
  const add = (dir > 0) !== mirrored ? 90 : 270;
  const turn = (((el.turn || 0) + add) % 360 + 360) % 360;
  const [fx, fy] = el.focus || [0.5, 0.5];
  const focus = dir > 0 ? [1 - fy, fx] : [fy, 1 - fx];
  return { turn, focus };
}

/** Toggle a flip axis ('h' or 'v'): {flip, focus}. */
export function flipPhoto(el, axis) {
  const cur = el.flip || '';
  let h = cur.includes('h'), v = cur.includes('v');
  if (axis === 'h') h = !h; else v = !v;
  const flip = h && v ? 'hv' : h ? 'h' : v ? 'v' : null;
  const [fx, fy] = el.focus || [0.5, 0.5];
  return { flip, focus: axis === 'h' ? [1 - fx, fy] : [fx, 1 - fy] };
}

/** The crop reset used by Replace / Remove photo (editor.md §11.5). */
export function cropReset(el) {
  const adjust = {};
  for (const k of Object.keys(el.adjust || {})) adjust[k] = 0;
  return { fit: 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null, adjust, effect: 'none', redeye: [] };
}

// ---------------------------------------------------------------- placement of new items (editor.md §11.6)

/** The page rect containing spread x (nearest when none). */
export function pageAt(info, x) {
  const pages = info.pages || [];
  let best = pages[0] || { rect: [0, 0, info.trim[0], info.trim[1]] }, bd = Infinity;
  for (const p of pages) {
    const [px, , pw] = p.rect;
    const d = x < px ? px - x : x > px + pw ? x - px - pw : 0;
    if (d < bd) { bd = d; best = p; }
  }
  return best;
}

/** Keep a w × h box with centre (cx, cy) inside a rect: returns the adjusted top-left. */
export function keepInside(cx, cy, w, h, rect) {
  const [rx, ry, rw, rh] = rect;
  let x = cx - w / 2, y = cy - h / 2;
  if (w <= rw) x = Math.min(rx + rw - w, Math.max(rx, x)); else x = rx + (rw - w) / 2;
  if (h <= rh) y = Math.min(ry + rh - h, Math.max(ry, y)); else y = ry + (rh - h) / 2;
  return [x, y];
}

/** Size of a new frame for a picture: its aspect, inside half the page width and 60 % of its height. */
export function frameSizeFor(media, page) {
  const [, , pw, ph] = page.rect;
  const maxW = pw / 2, maxH = ph * 0.6;
  const a = media && media.width > 0 && media.height > 0 ? media.width / media.height : 4 / 3;
  let w = maxW, h = w / a;
  if (h > maxH) { h = maxH; w = h * a; }
  return [w, h];
}

/** Axis-aligned boxes of two element sets overlap? */
export function boxesOverlap(a, b) {
  return a[0] < b[0] + b[2] && b[0] < a[0] + a[2] && a[1] < b[1] + b[3] && b[1] < a[1] + a[3];
}

/** Union of the rotated boxes of elements: [x, y, w, h], or null. */
export function unionBox(els) {
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
  for (const el of els) {
    if (typeof el.w !== 'number' || typeof el.h !== 'number') continue;
    const [x, y, w, h] = rotatedBBox(el);
    x0 = Math.min(x0, x); y0 = Math.min(y0, y); x1 = Math.max(x1, x + w); y1 = Math.max(y1, y + h);
  }
  return x0 === Infinity ? null : [x0, y0, x1 - x0, y1 - y0];
}

/**
 * New z-order (editor.md §11.7) as a list of ids. op: 'front' | 'back' | 'forward' | 'backward'.
 * A multiple selection keeps its internal order. Forward/backward jump over the next item up/down whose
 * box overlaps the selection, or one step when none overlaps.
 */
export function zOrder(elements, selIds, op) {
  const ids = elements.map((e) => e.id);
  const sel = new Set(selIds);
  const picked = ids.filter((id) => sel.has(id));
  const rest = ids.filter((id) => !sel.has(id));
  if (!picked.length) return ids;
  if (op === 'front') return [...rest, ...picked];
  if (op === 'back') return [...picked, ...rest];
  const byId = new Map(elements.map((e) => [e.id, e]));
  const selBox = unionBox(picked.map((id) => byId.get(id)));
  const overlaps = (id) => {
    const e = byId.get(id);
    if (!selBox || typeof e.w !== 'number') return false;
    return boxesOverlap(selBox, rotatedBBox(e));
  };
  if (op === 'forward') {
    const top = Math.max(...picked.map((id) => ids.indexOf(id)));
    const above = ids.slice(top + 1).filter((id) => !sel.has(id));
    if (!above.length) return ids;
    const target = above.find(overlaps) || above[0];
    const out = [];
    for (const id of rest) { out.push(id); if (id === target) out.push(...picked); }
    return out;
  }
  if (op === 'backward') {
    const bottom = Math.min(...picked.map((id) => ids.indexOf(id)));
    const below = ids.slice(0, bottom).filter((id) => !sel.has(id)).reverse();
    if (!below.length) return ids;
    const target = below.find(overlaps) || below[0];
    const out = [];
    for (const id of rest) { if (id === target) out.push(...picked); out.push(id); }
    return out;
  }
  return ids;
}

/** Next free element id: `e` + (highest number among the `e<number>` ids + 1). */
export function nextId(elements, taken = []) {
  let max = 0;
  for (const id of [...elements.map((e) => e.id), ...taken]) {
    const m = /^e(\d+)$/.exec(String(id));
    if (m) max = Math.max(max, +m[1]);
  }
  return `e${max + 1}`;
}

/** The safe area of a page rect ([x, y, w, h]), inset by its safety margin. */
export function safeRect(page) {
  const [x, y, w, h] = page.rect;
  const s = Math.max(0, Math.min(+page.safe || 0, w / 4, h / 4));
  return [x + s, y + s, w - 2 * s, h - 2 * s];
}

/**
 * Boxes for several new photos on one page (review UX-9): a tidy grid inside the safe area, each photo as
 * large as its cell allows with its own aspect (aspects[i] = width / height), centred in the cell.
 * @param {number[]} aspects
 * @param {number[]} rect safe area [x, y, w, h]
 * @param {number} [gap] mm between cells
 * @returns {number[][]} [x, y, w, h] per photo
 */
export function gridPlace(aspects, rect, gap = 4) {
  const n = aspects.length;
  if (!n) return [];
  const [rx, ry, rw, rh] = rect;
  let best = null;
  for (let cols = 1; cols <= n; cols++) {
    const rows = Math.ceil(n / cols);
    const cw = (rw - gap * (cols - 1)) / cols, ch = (rh - gap * (rows - 1)) / rows;
    if (cw <= 0 || ch <= 0) continue;
    // Total photo area for this grid: pick the grid that shows the photos largest.
    let area = 0;
    for (const a of aspects) { const w = Math.min(cw, ch * a); area += w * (w / a); }
    if (!best || area > best.area) best = { cols, rows, cw, ch, area };
  }
  if (!best) return aspects.map(() => [rx, ry, rw, rh]);
  return aspects.map((a, i) => {
    const c = i % best.cols, r = Math.floor(i / best.cols);
    let w = Math.min(best.cw, best.ch * a), h = w / a;
    if (h > best.ch) { h = best.ch; w = h * a; }
    const x = rx + c * (best.cw + gap) + (best.cw - w) / 2;
    const y = ry + r * (best.ch + gap) + (best.ch - h) / 2;
    return [x, y, w, h];
  });
}

/**
 * Top-left corner for a new w × h box in `rect` (the safe area) that covers as little of the existing boxes
 * as possible, as near as possible to the wished centre `pref` (review UX-9). Boxes are [x, y, w, h].
 * @returns {number[]} [x, y]
 */
export function freeSpot(w, h, rect, boxes, pref, step = 5) {
  const [rx, ry, rw, rh] = rect;
  const start = keepInside(pref[0], pref[1], w, h, rect);
  if (w > rw || h > rh) return start;
  const cover = (x, y) => {
    let a = 0;
    for (const b of boxes) {
      const ox = Math.min(x + w, b[0] + b[2]) - Math.max(x, b[0]);
      const oy = Math.min(y + h, b[1] + b[3]) - Math.max(y, b[1]);
      if (ox > 0 && oy > 0) a += ox * oy;
    }
    return a;
  };
  let best = start, bestA = cover(...start), bestD = 0;
  if (bestA === 0) return start;
  const xs = [], ys = [];
  for (let x = rx; x <= rx + rw - w + 1e-9; x += step) xs.push(x);
  for (let y = ry; y <= ry + rh - h + 1e-9; y += step) ys.push(y);
  xs.push(rx + rw - w); ys.push(ry + rh - h);
  for (const x of xs) {
    for (const y of ys) {
      const a = cover(x, y);
      const d = Math.hypot(x - start[0], y - start[1]);
      if (a < bestA - 1e-6 || (Math.abs(a - bestA) <= 1e-6 && d < bestD)) { best = [x, y]; bestA = a; bestD = d; }
    }
  }
  return best;
}
