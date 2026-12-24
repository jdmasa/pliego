// Drop shadows (format §5.1 `shadow`, §9.2).
//
// The element group's alpha silhouette is offset by (shadow.x, shadow.y) in SPREAD mm (not rotated),
// blurred with a Gaussian of σ = blur/2 and tinted with the shadow colour, then composited under the group.
// Implemented with the canvas shadow attributes while the group layer is composited onto the spread:
//   - shadowOffsetX/Y are in device pixels and ignore the current transform, so the offset is not rotated;
//   - the canvas shadow is a Gaussian with σ = shadowBlur / 2, so shadowBlur = blur(mm) · device px/mm;
//   - globalAlpha (the element opacity) multiplies the shadow too, as the format requires.

import { cssColor, isTransparent } from '../util/color.js';

/** True when the element has a visible shadow. */
export function hasShadow(el) {
  const s = el.shadow;
  return !!(s && !isTransparent(s.color));
}

/**
 * Set the shadow attributes on `ctx`.
 * @param {CanvasRenderingContext2D} ctx
 * @param {{x:number,y:number,blur:number,color:string}} shadow
 * @param {number} u device px per spread mm (scale of the spread transform, before element rotation)
 */
export function setShadow(ctx, shadow, u) {
  ctx.shadowColor = cssColor(shadow.color || '#00000080');
  ctx.shadowOffsetX = (+shadow.x || 0) * u;
  ctx.shadowOffsetY = (+shadow.y || 0) * u;
  ctx.shadowBlur = Math.max(0, (+shadow.blur || 0) * u);
}

/** Reset shadow attributes. */
export function clearShadow(ctx) {
  ctx.shadowColor = 'rgba(0,0,0,0)';
  ctx.shadowOffsetX = 0;
  ctx.shadowOffsetY = 0;
  ctx.shadowBlur = 0;
}
