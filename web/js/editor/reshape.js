// Built-in masks and frames follow the photo's shape (docs/masks.md, "Resizing"). Their files are drawn for one
// aspect ratio (pliego-<id>-<W>x<H>.png); when a photo frame gets another shape, reshaped() points the element at
// the file for the new shape (and moves a frame's caption box onto the new card's strip). The editor stores the new
// files and folds the change into the resize's undo step (refreshShapes in drawer-masks.js).

import { builtinOf, maskPath } from './masks.js';
import { builtinFrameOf, overlayPath, captionFor } from './overlays.js';

/**
 * The element with its built-in mask / frame redrawn for its current size. Returns the same object when nothing
 * changes (no built-in mask or frame, or the file for this shape is already the one in use). Imported FotoLibro
 * masks and overlays are never touched.
 */
export function reshaped(el) {
  if (!el || el.type !== 'photo' || !(el.w > 0 && el.h > 0)) return el;
  let n = el;
  const mk = builtinOf(el.mask);
  if (mk) {
    const p = maskPath(mk, el.w, el.h);
    if (p !== el.mask) n = { ...n, mask: p };
  }
  const fr = builtinFrameOf(el.overlay);
  if (fr) {
    const p = overlayPath(fr, el.w, el.h);
    if (p !== el.overlay) n = { ...n, overlay: p, caption: el.caption ? captionFor(fr, el) : el.caption };
  }
  return n;
}

/** Ids of the elements a command changed in size whose built-in mask or frame needs redrawing. */
export function needsReshape(cmd) {
  const out = [];
  if (!cmd || cmd.kind !== 'elements') return out;
  for (const [id, after] of cmd.after.els) {
    const before = cmd.before.els.get(id);
    if (!after || !before || (after.w === before.w && after.h === before.h)) continue;
    if (reshaped(after) !== after) out.push(id);
  }
  return out;
}
