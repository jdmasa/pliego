// Snapping and smart guides (editor.md §11.4). Pure: targets are built from the SpreadInfo and the other
// items; the search returns the correction and the guide lines to draw.
//
// Priorities (lower wins a tie): 0 = bleed/trim/page edges and centres, folds and spine edges, spread centre;
// 1 = other items' edges and centres; 2 = safe-area lines.

import { rotatedBBox, spreadArea } from '../model/geometry.js';

export const SNAP_PX = 6; // threshold in CSS px
const EPS = 1e-6;

/**
 * @typedef {{v:number, prio:number}} Target
 * @param {any} info SpreadInfo
 * @param {any[]} elements the spread's elements
 * @param {Set<string>|string[]} exclude ids that move (not targets)
 * @returns {{x: Target[], y: Target[]}}
 */
export function snapTargets(info, elements, exclude = []) {
  const ex = exclude instanceof Set ? exclude : new Set(exclude);
  const x = [], y = [];
  const add = (arr, v, prio) => { if (Number.isFinite(v)) arr.push({ v, prio }); };
  const [bx, by, bw, bh] = spreadArea(info, 'bleed');
  add(x, bx, 0); add(x, bx + bw, 0); add(y, by, 0); add(y, by + bh, 0);
  const [TW, TH] = info.trim;
  add(x, 0, 0); add(x, TW, 0); add(x, TW / 2, 0);
  add(y, 0, 0); add(y, TH, 0); add(y, TH / 2, 0);
  for (const p of info.pages || []) {
    const [px, py, pw, ph] = p.rect;
    add(x, px, 0); add(x, px + pw, 0); add(x, px + pw / 2, 0);
    add(y, py, 0); add(y, py + ph, 0); add(y, py + ph / 2, 0);
    const m = +p.safe || 0;
    if (m > 0 && pw > 2 * m && ph > 2 * m) {
      add(x, px + m, 2); add(x, px + pw - m, 2); add(y, py + m, 2); add(y, py + ph - m, 2);
    }
  }
  for (const f of info.folds || []) add(x, f, 0);
  for (const el of elements || []) {
    if (!el || el.hidden || ex.has(el.id) || typeof el.w !== 'number' || typeof el.h !== 'number') continue;
    const [ex0, ey0, ew, eh] = rotatedBBox(el);
    add(x, ex0, 1); add(x, ex0 + ew / 2, 1); add(x, ex0 + ew, 1);
    add(y, ey0, 1); add(y, ey0 + eh / 2, 1); add(y, ey0 + eh, 1);
  }
  return { x, y };
}

/**
 * Nearest target for any of the candidate lines on one axis.
 * @param {number[]} cands candidate positions (mm)
 * @param {Target[]} targets
 * @param {number} thr threshold in mm
 * @returns {{d:number, v:number, prio:number}|null} d = correction to add
 */
export function snapAxis(cands, targets, thr) {
  let best = null;
  for (const c of cands) {
    for (const t of targets) {
      const d = t.v - c;
      const ad = Math.abs(d);
      if (ad > thr + EPS) continue;
      if (!best || ad < Math.abs(best.d) - EPS || (Math.abs(ad - Math.abs(best.d)) <= EPS && t.prio < best.prio)) {
        best = { d, v: t.v, prio: t.prio };
      }
    }
  }
  return best;
}

/** Target lines that coincide with any of the candidate lines (for the guides). */
function guideLines(cands, targets) {
  const out = new Set();
  for (const c of cands) for (const t of targets) if (Math.abs(t.v - c) <= 1e-4) out.add(t.v);
  return [...out];
}

/**
 * Snap a moving box [x, y, w, h] (axis-aligned) to the targets.
 * @returns {{dx:number, dy:number, gx:number[], gy:number[]}}
 */
export function snapBox(box, targets, thr) {
  const [x, y, w, h] = box;
  const sx = snapAxis([x, x + w / 2, x + w], targets.x, thr);
  const sy = snapAxis([y, y + h / 2, y + h], targets.y, thr);
  const dx = sx ? sx.d : 0, dy = sy ? sy.d : 0;
  return {
    dx, dy,
    gx: sx ? guideLines([x + dx, x + dx + w / 2, x + dx + w], targets.x) : [],
    gy: sy ? guideLines([y + dy, y + dy + h / 2, y + dy + h], targets.y) : [],
  };
}

/**
 * Snap only the given edges (resizing): xs / ys are the moving edge positions.
 * @returns {{dx:number, dy:number, gx:number[], gy:number[]}}
 */
export function snapEdges(xs, ys, targets, thr) {
  const sx = xs.length ? snapAxis(xs, targets.x, thr) : null;
  const sy = ys.length ? snapAxis(ys, targets.y, thr) : null;
  return {
    dx: sx ? sx.d : 0, dy: sy ? sy.d : 0,
    gx: sx ? [sx.v] : [], gy: sy ? [sy.v] : [],
  };
}
