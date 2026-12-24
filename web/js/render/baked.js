// Baked fallback rasters (format §6.4).
//
// `render: baked` draws `baked.file` stretched to `baked.bbox` (axis-aligned, already rotated, in the same
// space as x, y: spread space, or relative to `on`, hence + _origin), with the element's opacity and
// nothing else. If the file is missing the element is drawn live (and the server reports baked_missing).
// x- element types are drawn baked when a baked raster exists, otherwise not at all.

/** True when the element should be drawn from its baked raster (given the raster is available). */
export function wantsBaked(el) {
  if (!el.baked || !el.baked.file) return false;
  if (String(el.type).startsWith('x-')) return true;
  return el.render === 'baked';
}

/**
 * @param {CanvasRenderingContext2D} ctx current transform = spread mm
 * @param {any} el
 * @param {CanvasImageSource} img
 */
export function drawBaked(ctx, el, img) {
  const bb = el.baked.bbox || [el.x, el.y, el.w, el.h];
  const o = el._origin || [0, 0];
  ctx.save();
  ctx.globalAlpha = clamp01(el.opacity ?? 1);
  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(img, bb[0] + (o[0] || 0), bb[1] + (o[1] || 0), bb[2], bb[3]);
  ctx.restore();
}

export const clamp01 = (v) => Math.min(1, Math.max(0, +v));
