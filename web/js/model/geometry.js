// Element geometry (format §3, §9.2). Mirrors internal/geometry on the Go side.
//
// x, y = top-left of the UNROTATED box, w, h = unrotated size, rotation = degrees clockwise about the centre.
// On wrap covers the server supplies `_origin` = the panel offset for elements with `on`, so the spread-space
// top-left is (x + _origin[0], y + _origin[1]).
//
// Placement transform (format §9.2), applied to the element's local space [0,w]×[0,h]:
//   T(x0 + w/2, y0 + h/2) · R(rotation) · T(−w/2, −h/2)     with (x0, y0) = (x, y) + _origin

import { DEG } from '../util/units.js';

/** Spread-space top-left of the unrotated box. */
export function elementOrigin(el) {
  const o = el._origin || [0, 0];
  return [(+el.x || 0) + (o[0] || 0), (+el.y || 0) + (o[1] || 0)];
}

/** DOMMatrix mapping local element space to spread space. */
export function elementMatrix(el) {
  const [x0, y0] = elementOrigin(el);
  const w = +el.w || 0, h = +el.h || 0;
  return new DOMMatrix()
    .translateSelf(x0 + w / 2, y0 + h / 2)
    .rotateSelf(+el.rotation || 0)
    .translateSelf(-w / 2, -h / 2);
}

/** Apply the placement transform to a 2D context (in addition to its current transform). */
export function applyElementTransform(ctx, el) {
  const [x0, y0] = elementOrigin(el);
  const w = +el.w || 0, h = +el.h || 0;
  ctx.translate(x0 + w / 2, y0 + h / 2);
  const r = +el.rotation || 0;
  if (r) ctx.rotate(r * DEG);
  ctx.translate(-w / 2, -h / 2);
}

/** The four corners of the rotated box in spread space (TL, TR, BR, BL). */
export function elementCorners(el) {
  const m = elementMatrix(el);
  const w = +el.w || 0, h = +el.h || 0;
  return [[0, 0], [w, 0], [w, h], [0, h]].map(([x, y]) => {
    const p = m.transformPoint(new DOMPoint(x, y));
    return [p.x, p.y];
  });
}

/** Axis-aligned bounding box [x, y, w, h] of the rotated element. */
export function rotatedBBox(el) {
  const c = elementCorners(el);
  const xs = c.map((p) => p[0]), ys = c.map((p) => p[1]);
  const x = Math.min(...xs), y = Math.min(...ys);
  return [x, y, Math.max(...xs) - x, Math.max(...ys) - y];
}

/** True when spread point (px, py) lies inside the rotated box. */
export function containsPoint(el, px, py) {
  const [x0, y0] = elementOrigin(el);
  const w = +el.w || 0, h = +el.h || 0;
  const cx = x0 + w / 2, cy = y0 + h / 2;
  const r = -(+el.rotation || 0) * DEG;
  const dx = px - cx, dy = py - cy;
  const lx = dx * Math.cos(r) - dy * Math.sin(r);
  const ly = dx * Math.sin(r) + dy * Math.cos(r);
  return Math.abs(lx) <= w / 2 && Math.abs(ly) <= h / 2;
}

/** Top-most visible element under the point (list order: first = bottom), or null. */
export function hitTest(elements, px, py) {
  for (let i = elements.length - 1; i >= 0; i--) {
    const el = elements[i];
    if (el.hidden) continue;
    if (typeof el.w !== 'number' || typeof el.h !== 'number') continue;
    if (containsPoint(el, px, py)) return el;
  }
  return null;
}

/**
 * The area of a spread in spread mm: the bleed box, or the trim box.
 * @param {any} info SpreadInfo
 * @param {'bleed'|'trim'} which
 * @returns {[number, number, number, number]}
 */
export function spreadArea(info, which = 'bleed') {
  if (which === 'trim') return [0, 0, info.trim[0], info.trim[1]];
  if (info.bleed_box) return /** @type {any} */ (info.bleed_box);
  const b = info.bleed || 0;
  return [-b, -b, info.trim[0] + 2 * b, info.trim[1] + 2 * b];
}
