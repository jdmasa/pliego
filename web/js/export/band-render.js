// Band renderer for the print export (export.md §12.6). The one function that turns a plan render into
// pixels: used by the export worker, by its main-thread fallback and by the dialog's previews, so the files
// equal what the previews show. It draws the MAPPED doc Go put in the plan with the unchanged renderer
// (render/renderer.js); no geometry is computed here (export.md §2).
//
// A render maps `render.area` (virtual mm) onto Wpx × Hpx with sx = Wpx/area.w, sy = Hpx/area.h, i.e. the
// renderer contract ctx.setTransform(sx, 0, 0, sy, −area.x·sx, −area.y·sy). A band of rows [y, y + h) is
// drawn on a canvas `overlap` rows taller on each side (so shadows and blurs are identical across band
// edges) and the middle rows are read back. Works in a worker (OffscreenCanvas) and in the page.

import { prepareSpread, drawSpread } from '../render/renderer.js';

export const OVERLAP = 128;
/** Band canvases start on device rows that are multiples of this (see renderBand). */
export let ALIGN = 16;
/** Tests only: change the row alignment. */
export function setAlign(a) { ALIGN = a; }

/** Band height for a render width (export.md §12.6): clamp(floor(2^24 / Wpx) − 2·overlap, 64, 1024). */
export function bandHeight(Wpx, overlap = OVERLAP) {
  return Math.min(1024, Math.max(64, Math.floor(16777216 / Wpx) - 2 * overlap));
}

/** The project object the export draws with: page numbers count the target pages (`%2`). */
export function exportProject(project, plan) {
  const pc = plan?.target?.page_count;
  if (pc == null) return project;
  return { ...project, geometry: { ...(project.geometry || {}), page_count: pc } };
}

/** Device px per mm of a render. */
export const renderScale = (render) => render.px[0] / render.area[2];

/**
 * Load the fonts and bitmaps a render needs at its print scale (once per render).
 * @param {any} project
 * @param {any} render a plan Render (export.md §9.3)
 * @param {import('../render/images.js').ImageStore} store
 */
export function prepareRender(project, render, store, quality = 'print') {
  return prepareSpread(project, render.doc, store, { scale: renderScale(render), quality });
}

function makeCanvas(w, h) {
  if (typeof OffscreenCanvas !== 'undefined') return new OffscreenCanvas(w, h);
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  return c;
}

/**
 * A reusable band canvas (one per render keeps memory to one canvas + one ImageData, export.md §12.7).
 */
export class BandCanvas {
  constructor() { this.canvas = null; this.ctx = null; }
  /** A 2D context of at least w × h px (CPU raster: willReadFrequently). */
  get(w, h) {
    if (!this.canvas) {
      this.canvas = makeCanvas(w, h);
      this.ctx = this.canvas.getContext('2d', { willReadFrequently: true });
    } else if (this.canvas.width !== w || this.canvas.height < h) {
      this.canvas.width = w;
      this.canvas.height = h;
    }
    return this.ctx;
  }
  release() {
    if (this.canvas) { this.canvas.width = 1; this.canvas.height = 1; }
    this.canvas = null; this.ctx = null;
  }
}

/**
 * Render rows [y, y + h) of a plan render. Returns ImageData (Wpx × h).
 * @param {any} project the export project (exportProject())
 * @param {any} render plan Render: {px: [W, H], area: [x, y, w, h], doc}
 * @param {import('../render/images.js').ImageStore} store
 * @param {number} y first row
 * @param {number} h number of rows
 * @param {{overlap?: number, prepared?: boolean, band?: BandCanvas, quality?: string}} [opts]
 *   prepared: prepareRender() was already awaited for this store; band: canvas to reuse
 * @returns {Promise<ImageData>}
 */
export async function renderBand(project, render, store, y, h, { overlap = OVERLAP, prepared = false, band = null, quality = 'print' } = {}) {
  const [W, H] = render.px;
  const [ax, ay, aw, ah] = render.area;
  if (!(y >= 0 && h >= 1 && y + h <= H)) throw new RangeError(`rows ${y}…${y + h} outside 0…${H}`);
  if (!prepared) await prepareRender(project, render, store, quality);
  // The band canvas starts on a row that is a multiple of ALIGN, so position-dependent rasterisation
  // (gradient dithering, sampling phases) lines up with a one-shot render of the whole image.
  const top = y - Math.floor(Math.max(0, y - overlap) / ALIGN) * ALIGN;
  const bottom = Math.min(overlap, H - y - h);
  const own = band || new BandCanvas();
  const ctx = own.get(W, h + top + bottom);
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.globalAlpha = 1;
  ctx.globalCompositeOperation = 'source-over';
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, ctx.canvas.width, ctx.canvas.height);
  const sx = W / aw, sy = H / ah;
  ctx.setTransform(sx, 0, 0, sy, snap(-ax * sx), snap(-ay * sy) - (y - top));
  drawSpread(ctx, project, render.doc, store, { clip: 'bleed', placeholders: false, quality });
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  const img = ctx.getImageData(0, top, W, h);
  if (!band) own.release();
  return img;
}

/**
 * Draw a whole render scaled to `scale` device px per mm of TARGET size (previews). Same steps as
 * renderBand (white, area transform, drawSpread clipped to the printable box), at a smaller scale.
 * @param {HTMLCanvasElement|OffscreenCanvas} canvas
 * @param {number} scale device px per target mm
 */
export async function renderPreview(canvas, project, render, store, scale, { quality = 'screen' } = {}) {
  const [ax, ay, aw, ah] = render.area;
  const W = Math.max(1, Math.round(render.mm[0] * scale));
  const H = Math.max(1, Math.round(render.mm[1] * scale));
  const sx = W / aw, sy = H / ah;
  await prepareSpread(project, render.doc, store, { scale: sx, quality });
  // Drawn on the same kind of canvas as the files (a CPU OffscreenCanvas, as renderBand), then copied:
  // Chromium anti-aliases clipped photo edges differently on a visible (GPU) canvas, by up to one pixel row
  // or column along a photo edge that covers part of a pixel (export verification O-F1, export.md §12.8).
  const own = new BandCanvas();
  const ctx = own.get(W, H);
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, W, H);
  ctx.setTransform(sx, 0, 0, sy, snap(-ax * sx), snap(-ay * sy));
  drawSpread(ctx, project, render.doc, store, { clip: 'bleed', placeholders: false, quality });
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  if (canvas.width !== W) canvas.width = W;
  if (canvas.height !== H) canvas.height = H;
  const out = /** @type {CanvasRenderingContext2D} */ (canvas.getContext('2d'));
  out.setTransform(1, 0, 0, 1, 0, 0);
  out.drawImage(own.canvas, 0, 0);
  own.release();
  return canvas;
}

/** Round a translation to 1/256 px, so that band offsets (whole rows) add to it exactly in float32. */
function snap(v) { return Math.round(v * 256) / 256; }
