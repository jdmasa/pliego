// Built-in frame overlays (docs/masks.md, "Polaroid frames"): a card-coloured frame with a window, drawn at the
// photo frame's aspect and stored in the book as assets/overlays/pliego-<id>-<W>x<H>.png (RGBA). The renderer draws
// a photo's `overlay` over the photo, stretched to the box (renderer.js step 4), so the photo shows through the
// window. Pure helpers here; the Masks tab applies them (drawer-masks.js).

import { t } from '../i18n.js';
import { diffChange } from './commands.js';
import { shadowFor } from './photo-adjust.js';

export const OVERLAY_SIDE = 2048;
export const FRAME_MIME = 'application/x-pliego-frame';

/** Built-in frames. Borders are fractions of the frame's SHORTER side: sides/top `side`, bottom `bottom`. */
export const FRAMES = [
  { id: 'polaroid', label: t('Polaroid'), card: '#fbfaf7', side: 0.055, bottom: 0.2 },
  { id: 'polaroid-cream', label: t('Polaroid (cream)'), card: '#f2e9d5', side: 0.055, bottom: 0.2 },
  { id: 'polaroid-black', label: t('Polaroid (black)'), card: '#1f1f22', side: 0.055, bottom: 0.2 },
  { id: 'instant-square', label: t('Instant, even borders'), card: '#fbfaf7', side: 0.07, bottom: 0.07 },
];
const BY_ID = new Map(FRAMES.map((f) => [f.id, f]));
export const frameInfo = (id) => BY_ID.get(id) || null;

/** Pixel size of the overlay for a frame of w × h mm: longest side OVERLAY_SIDE, the other rounded to 8 px. */
export function overlaySize(w, hgt) {
  if (!(w > 0) || !(hgt > 0)) return [OVERLAY_SIDE, OVERLAY_SIDE];
  const r = Math.min(w, hgt) / Math.max(w, hgt);
  const s = Math.max(16, Math.min(OVERLAY_SIDE, Math.round((OVERLAY_SIDE * r) / 8) * 8));
  return w >= hgt ? [OVERLAY_SIDE, s] : [s, OVERLAY_SIDE];
}

export const overlayName = (id, w, hgt) => { const [W, H] = overlaySize(w, hgt); return `pliego-${id}-${W}x${H}.png`; };
export const overlayPath = (id, w, hgt) => `assets/overlays/${overlayName(id, w, hgt)}`;

const PATH_RE = /^assets\/overlays\/pliego-([a-z0-9]+(?:-[a-z0-9]+)*)-(\d{2,4})x(\d{2,4})\.png$/;

/** The built-in frame id of an overlay path, or null (imported FotoLibro overlays, other files). */
export function builtinFrameOf(path) {
  const m = typeof path === 'string' ? PATH_RE.exec(path) : null;
  return m && BY_ID.has(m[1]) ? m[1] : null;
}

/** The window (photo area) of frame `id` in a W × H image: [x, y, w, h] px. */
export function frameWindow(id, W, H) {
  const f = BY_ID.get(id) || FRAMES[0];
  const m = Math.min(W, H);
  const side = Math.round(f.side * m), bottom = Math.round(f.bottom * m);
  return [side, side, Math.max(1, W - 2 * side), Math.max(1, H - side - bottom)];
}

function canvas(W, H) {
  if (typeof OffscreenCanvas === 'undefined') {
    const c = document.createElement('canvas');
    c.width = W; c.height = H;
    return c;
  }
  return new OffscreenCanvas(W, H);
}

/** Draw frame `id` at W × H: the card with a transparent window and a soft shade along the window's edge. */
export function renderFrame(id, W, H) {
  const f = BY_ID.get(id) || FRAMES[0];
  const c = canvas(W, H);
  const ctx = /** @type {CanvasRenderingContext2D} */ (c.getContext('2d'));
  const [x, y, w, hh] = frameWindow(id, W, H);
  ctx.fillStyle = f.card;
  ctx.fillRect(0, 0, W, H);
  ctx.clearRect(x, y, w, hh);
  // A thin shade inside the window edge, as on a real print (the card sits a little above the photo).
  const d = Math.max(2, Math.round(Math.min(W, H) * 0.006));
  const shade = (gx0, gy0, gx1, gy1, rx, ry, rw, rh) => {
    const g = ctx.createLinearGradient(gx0, gy0, gx1, gy1);
    g.addColorStop(0, 'rgba(0,0,0,0.28)');
    g.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = g;
    ctx.fillRect(rx, ry, rw, rh);
  };
  shade(x, y, x, y + d, x, y, w, d);
  shade(x, y, x + d, y, x, y, d, hh);
  shade(x + w, y, x + w - d, y, x + w - d, y, d, hh);
  shade(x, y + hh, x, y + hh - d, x, y + hh - d, w, d);
  return c;
}

/** PNG bytes of frame `id` at W × H px (the size in its file name). */
export async function frameBlob(id, W, H) {
  const c = renderFrame(id, W, H);
  if ('convertToBlob' in c) return /** @type {any} */ (c).convertToBlob({ type: 'image/png' });
  return new Promise((res, rej) => /** @type {HTMLCanvasElement} */ (c).toBlob((b) => (b ? res(b) : rej(new Error('PNG encoding failed'))), 'image/png'));
}

/** A preview tile of frame `id`: the card on a grey "photo", W × H px. */
export function framePreview(id, W = 72, H = 54) {
  // A page element (it goes into the tab), not an OffscreenCanvas.
  const c = document.createElement('canvas');
  c.width = W; c.height = H;
  const ctx = /** @type {CanvasRenderingContext2D} */ (c.getContext('2d'));
  const [x, y, w, hh] = frameWindow(id, W, H);
  ctx.fillStyle = '#9fb2cb';
  ctx.fillRect(x, y, w, hh);
  ctx.drawImage(/** @type {any} */ (renderFrame(id, W, H)), 0, 0);
  ctx.strokeStyle = 'rgba(0,0,0,0.25)';
  ctx.lineWidth = 1;
  ctx.strokeRect(0.5, 0.5, W - 1, H - 1);
  return c;
}

/** Elements a frame can go on: photo frames. */
export const frameable = (el) => !!el && el.type === 'photo' && el.w > 0 && el.h > 0;

/** A soft shadow for a new polaroid that has none (it reads as a print lying on the page). */
const PRINT_SHADOW = shadowFor(2.5);
const sameShadow = (a, b) => !!a && !!b && a.x === b.x && a.y === b.y && a.blur === b.blur && a.color === b.color;

/**
 * The element with built-in frame `id` (null = remove a built-in frame). Returns the same object when nothing
 * changes. Removing leaves an imported FotoLibro overlay alone; choosing a frame replaces it.
 */
export function withFrame(el, id) {
  if (!id) {
    if (!builtinFrameOf(el.overlay)) return el;
    const n = { ...el, overlay: null, caption: null }; // the caption lives on the card: it goes with it
    if (sameShadow(el.shadow, PRINT_SHADOW)) n.shadow = null; // the shadow the frame added goes with it
    return n;
  }
  const path = overlayPath(id, el.w, el.h);
  if (el.overlay === path && el.caption) return el;
  const n = { ...el, overlay: path, caption: captionFor(id, el) };
  if (!el.shadow) n.shadow = { ...PRINT_SHADOW };
  return n;
}

/** Default caption colours: dark ink on light cards, light ink on the black card. */
const INK = { light: '#333333ff', dark: '#f2f2f2ff' };
const luminance = (hex) => {
  const n = parseInt(String(hex).slice(1, 7), 16) || 0;
  return (0.2126 * ((n >> 16) & 255) + 0.7152 * ((n >> 8) & 255) + 0.0722 * (n & 255)) / 255;
};
const inkFor = (id) => (luminance(BY_ID.get(id)?.card || '#ffffff') < 0.5 ? INK.dark : INK.light);

/**
 * The caption box of frame `id` on element `el`: the card's bottom strip, as fractions of the box
 * [x, y, w, h] (docs/masks.md, "Captions"), with a little margin.
 */
export function captionBox(id, w, hgt) {
  const f = BY_ID.get(id) || FRAMES[0];
  const m = Math.min(w, hgt);
  const side = f.side * m, bottom = f.bottom * m;
  const r4 = (v) => Math.round(v * 10000) / 10000;
  return [r4(side / w), r4((hgt - bottom * 0.92) / hgt), r4((w - 2 * side) / w), r4((bottom * 0.84) / hgt)];
}

/**
 * The caption a frame gives a photo: the text, font and alignment the photo already has are kept; the box
 * follows the new card, the ink follows the card colour unless the user chose another, and a new caption gets
 * a size that fills about half the strip.
 */
export function captionFor(id, el) {
  const old = el.caption || null;
  const box = captionBox(id, el.w, el.h);
  const stripMm = box[3] * el.h;
  const size = Math.max(6, Math.min(48, Math.round(stripMm * 0.55 * 2.835))); // mm → pt
  const oldInk = old?.color;
  const color = !oldInk || oldInk === INK.light || oldInk === INK.dark ? inkFor(id) : oldInk;
  return { text: old?.text || '', font: old?.font || '', size: old?.size || size, color, align: old?.align || 'center', box };
}

/** One-step command putting frame `id` (null removes) on photo frames `ids`. Returns {cmd, list, changed}. */
export function frameChange(sid, elements, ids, id, opts = {}) {
  const want = new Set(ids);
  const list = elements.map((e) => {
    if (!want.has(e.id) || !frameable(e)) return e;
    const n = withFrame(e, id);
    return n.render === 'baked' && n !== e ? { ...n, render: 'live' } : n;
  });
  const changed = list.filter((e, i) => e !== elements[i]);
  const label = id ? t('Frame: {name}', { name: frameInfo(id)?.label || id }) : t('Remove frame');
  const cmd = changed.length ? diffChange(sid, label, elements, list, { selBefore: opts.sel || ids, selAfter: opts.sel || ids }) : null;
  return { cmd, list, changed };
}

/** Built-in overlay files `elements` need (unique paths with their frame id and size). */
export function neededOverlays(elements) {
  const out = new Map();
  for (const e of elements) {
    const id = builtinFrameOf(e?.overlay);
    if (!id || out.has(e.overlay)) continue;
    const m = PATH_RE.exec(e.overlay);
    out.set(e.overlay, { id, path: e.overlay, name: e.overlay.slice('assets/overlays/'.length), W: +m[2], H: +m[3] });
  }
  return [...out.values()];
}
