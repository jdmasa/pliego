// Thumbnails: the renderer at a small scale (trim area, thumb quality, editor placeholders on).
// Shared by the navigator strip and the project cards. One ImageStore per project is shared by every view.

import { ImageStore } from '../render/images.js';
import { renderSpreadToCanvas } from '../render/renderer.js';

const stores = new Map();
/** The shared image store of a project. */
export function storeFor(pid) {
  let s = stores.get(pid);
  if (!s) { s = new ImageStore(pid); stores.set(pid, s); }
  return s;
}

/** Drop the cached bitmaps of a project (e.g. when it is reopened). */
export function forgetStore(pid) { stores.delete(pid); }

/**
 * Render a spread thumbnail that fits in maxW × maxH CSS px.
 * @param {HTMLCanvasElement} canvas
 * @param {any} project
 * @param {any} doc spread response
 * @param {{maxW:number, maxH:number, scale?:number}} box `scale` (CSS px per mm) overrides the fit
 */
export async function renderThumb(canvas, project, doc, { maxW, maxH, scale }) {
  const [tw, th] = doc.info.trim;
  const k = scale || Math.min(maxW / tw, maxH / th);
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  canvas.style.width = `${Math.round(tw * k)}px`;
  canvas.style.height = `${Math.round(th * k)}px`;
  await renderSpreadToCanvas(canvas, project, doc, storeFor(project.id), { scale: k * dpr, area: 'trim', quality: 'thumb', placeholders: true });
}
