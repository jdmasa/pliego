// Built-in masks (docs/masks.md): Pliego's own shapes for photo frames.
//
// The format stores a mask as a grey image file stretched to the box (format §5.2 `mask`; white = visible). A
// built-in mask is drawn here, at the frame's aspect ratio so circles stay round and corners stay even, and
// stored in the book by the server as assets/masks/pliego-<id>-<W>x<H>.png (8-bit grey, longest side 1024 px).
// The name is stable: the same shape at the same aspect always gives the same path, the server reuses a file
// that is already there, and a layout can keep "builtin:<id>" and get the file again when it is applied.
//
// Pure apart from canvas drawing; tested in web/test/masks-test.js.

import { diffChange } from './commands.js';
import { t } from '../i18n.js';

export const MASK_MIME = 'application/x-pliego-mask';
/** Longest side of a generated mask, px. */
export const MASK_SIDE = 1024;

/**
 * The catalogue. `fit`: 'box' fills the frame; 'contain' keeps the shape's own proportions, centred.
 * Ids are part of file names and layouts: never change what an id draws; add a new id instead.
 */
export const MASKS = [
  { id: 'rounded-s', label: t('Rounded corners, small'), group: 'Corners' },
  { id: 'rounded-m', label: t('Rounded corners'), group: 'Corners' },
  { id: 'rounded-l', label: t('Rounded corners, large'), group: 'Corners' },
  { id: 'pill', label: t('Pill'), group: 'Corners' },
  { id: 'circle', label: t('Circle'), group: 'Shapes' },
  { id: 'ellipse', label: t('Oval'), group: 'Shapes' },
  { id: 'heart', label: t('Heart'), group: 'Shapes' },
  { id: 'star', label: t('Star'), group: 'Shapes' },
  { id: 'hexagon', label: t('Hexagon'), group: 'Shapes' },
  { id: 'soft-rect', label: t('Soft edges'), group: 'Soft' },
  { id: 'soft-oval', label: t('Vignette oval'), group: 'Soft' },
  { id: 'scallop', label: t('Scalloped edge'), group: 'Edges' },
  { id: 'stamp', label: t('Stamp edge'), group: 'Edges' },
  { id: 'wave', label: t('Wavy edge'), group: 'Edges' },
  { id: 'brush', label: t('Brush edge'), group: 'Edges' },
];
/** Shown names of the catalogue groups (`group` itself is an id). */
export const GROUP_LABELS = { Corners: t('Corners'), Shapes: t('Shapes'), Soft: t('Soft'), Edges: t('Edges') };
const BY_ID = new Map(MASKS.map((m) => [m.id, m]));

export const maskInfo = (id) => BY_ID.get(id) || null;

/**
 * Pixel size of the mask for a frame of w × h mm: longest side MASK_SIDE, the other rounded to 8 px (so frames
 * of nearly the same shape share one file).
 */
export function maskSize(w, hgt) {
  if (!(w > 0) || !(hgt > 0)) return [MASK_SIDE, MASK_SIDE];
  const r = Math.min(w, hgt) / Math.max(w, hgt);
  const s = Math.max(16, Math.min(MASK_SIDE, Math.round((MASK_SIDE * r) / 8) * 8));
  return w >= hgt ? [MASK_SIDE, s] : [s, MASK_SIDE];
}

/** File name of a built-in mask for a frame of w × h mm. */
export function maskName(id, w, hgt) {
  const [W, H] = maskSize(w, hgt);
  return `pliego-${id}-${W}x${H}.png`;
}

/** Project path of a built-in mask for a frame. */
export const maskPath = (id, w, hgt) => `assets/masks/${maskName(id, w, hgt)}`;

const PATH_RE = /^assets\/masks\/pliego-([a-z0-9]+(?:-[a-z0-9]+)*)-(\d{2,4})x(\d{2,4})\.png$/;

/** The built-in mask id of a mask path, or null (imported FotoLibro masks, other files). */
export function builtinOf(path) {
  const m = typeof path === 'string' ? PATH_RE.exec(path) : null;
  return m && BY_ID.has(m[1]) ? m[1] : null;
}

/** Human name of an element's mask: the built-in label or the file name. */
export function maskLabel(path) {
  const id = builtinOf(path);
  if (id) return BY_ID.get(id).label;
  return typeof path === 'string' ? path.replace(/^.*\//, '') : '';
}

// ------------------------------------------------------------------ drawing

/** Deterministic pseudo-noise in [-1, 1] for organic edges. */
function wobble(t, seed) {
  return (Math.sin(t * 7 + seed) * 0.5 + Math.sin(t * 13 + seed * 2.1) * 0.3 + Math.sin(t * 29 + seed * 3.7) * 0.2);
}

function heartPath(p, cx, cy, s) {
  // Fits a box of s × s centred on (cx, cy).
  const x = (u) => cx + (u - 0.5) * s, y = (v) => cy + (v - 0.5) * s;
  p.moveTo(x(0.5), y(0.97));
  p.bezierCurveTo(x(0.36), y(0.84), x(0.02), y(0.62), x(0.02), y(0.33));
  p.bezierCurveTo(x(0.02), y(0.13), x(0.17), y(0.03), x(0.31), y(0.03));
  p.bezierCurveTo(x(0.41), y(0.03), x(0.47), y(0.09), x(0.5), y(0.17));
  p.bezierCurveTo(x(0.53), y(0.09), x(0.59), y(0.03), x(0.69), y(0.03));
  p.bezierCurveTo(x(0.83), y(0.03), x(0.98), y(0.13), x(0.98), y(0.33));
  p.bezierCurveTo(x(0.98), y(0.62), x(0.64), y(0.84), x(0.5), y(0.97));
  p.closePath();
}

function polygon(p, pts) {
  pts.forEach(([x, y], i) => (i ? p.lineTo(x, y) : p.moveTo(x, y)));
  p.closePath();
}

/** Points around the box edge (inset by `ins`), displaced outwards/inwards by `off(t)` (t = 0..1 around). */
function edgeShape(p, W, H, ins, n, off) {
  const pts = [];
  const per = 2 * (W - 2 * ins) + 2 * (H - 2 * ins);
  for (let i = 0; i < n; i++) {
    let d = (i / n) * per;
    const w = W - 2 * ins, hh = H - 2 * ins;
    let x, y, nx, ny;
    if (d < w) { x = ins + d; y = ins; nx = 0; ny = -1; } else if ((d -= w) < hh) { x = W - ins; y = ins + d; nx = 1; ny = 0; } else if ((d -= hh) < w) { x = W - ins - d; y = H - ins; nx = 0; ny = 1; } else { d -= w; x = ins; y = H - ins - d; nx = -1; ny = 0; }
    const o = off(i / n);
    pts.push([x + nx * o, y + ny * o]);
  }
  polygon(p, pts);
}

/**
 * Draw built-in mask `id` into `ctx` over [0,W]×[0,H] px: the visible part white, the rest left transparent.
 * @returns {boolean} false for an unknown id
 */
export function drawMaskShape(ctx, id, W, H) {
  if (!BY_ID.has(id)) return false;
  const m = Math.min(W, H);
  const p = new Path2D();
  ctx.save();
  ctx.fillStyle = '#ffffff';
  const round = (r) => /** @type {any} */ (p).roundRect(0, 0, W, H, Math.min(r, m / 2));
  switch (id) {
    case 'rounded-s': round(m * 0.06); break;
    case 'rounded-m': round(m * 0.14); break;
    case 'rounded-l': round(m * 0.28); break;
    case 'pill': round(m / 2); break;
    case 'circle': p.ellipse(W / 2, H / 2, m / 2, m / 2, 0, 0, Math.PI * 2); break;
    case 'ellipse': p.ellipse(W / 2, H / 2, W / 2, H / 2, 0, 0, Math.PI * 2); break;
    case 'heart': heartPath(p, W / 2, H / 2, m); break;
    case 'star': {
      const pts = [];
      for (let i = 0; i < 10; i++) {
        const a = -Math.PI / 2 + (i * Math.PI) / 5;
        const r = (i % 2 ? 0.4 : 1) * m * 0.5;
        pts.push([W / 2 + r * Math.cos(a), H / 2 + 0.05 * m + r * Math.sin(a)]);
      }
      polygon(p, pts);
      break;
    }
    case 'hexagon': {
      const r = Math.min(W / 2, H / Math.sqrt(3));
      polygon(p, [0, 1, 2, 3, 4, 5].map((i) => [W / 2 + r * Math.cos((i * Math.PI) / 3), H / 2 + r * Math.sin((i * Math.PI) / 3)]));
      break;
    }
    case 'soft-rect': case 'soft-oval': {
      const f = m * 0.09;
      if (id === 'soft-rect') p.rect(f * 1.2, f * 1.2, W - f * 2.4, H - f * 2.4);
      else p.ellipse(W / 2, H / 2, W / 2 - f * 1.4, H / 2 - f * 1.4, 0, 0, Math.PI * 2);
      ctx.filter = `blur(${(f * 0.6).toFixed(2)}px)`;
      break;
    }
    case 'scallop': {
      const r = m * 0.035;
      p.rect(r, r, W - 2 * r, H - 2 * r);
      const nx = Math.max(2, Math.round((W - 2 * r) / (2 * r))), ny = Math.max(2, Math.round((H - 2 * r) / (2 * r)));
      const sx = (W - 2 * r) / nx, sy = (H - 2 * r) / ny;
      const dot = (x, y, rr) => { p.moveTo(x + rr, y); p.arc(x, y, rr, 0, Math.PI * 2); };
      for (let i = 0; i <= nx; i++) { dot(r + i * sx, r, Math.min(r, sx / 1.9)); dot(r + i * sx, H - r, Math.min(r, sx / 1.9)); }
      for (let j = 1; j < ny; j++) { dot(r, r + j * sy, Math.min(r, sy / 1.9)); dot(W - r, r + j * sy, Math.min(r, sy / 1.9)); }
      break;
    }
    case 'stamp': {
      const r = m * 0.018;
      p.rect(0, 0, W, H);
      ctx.fill(p, 'nonzero');
      ctx.globalCompositeOperation = 'destination-out';
      const holes = new Path2D();
      const nx = Math.max(2, Math.round(W / (3.2 * r))), ny = Math.max(2, Math.round(H / (3.2 * r)));
      const hole = (x, y) => { holes.moveTo(x + r, y); holes.arc(x, y, r, 0, Math.PI * 2); };
      for (let i = 0; i <= nx; i++) { hole((i * W) / nx, 0); hole((i * W) / nx, H); }
      for (let j = 1; j < ny; j++) { hole(0, (j * H) / ny); hole(W, (j * H) / ny); }
      ctx.fill(holes);
      ctx.restore();
      return true;
    }
    case 'wave': {
      const a = m * 0.018, ins = a * 1.6;
      const per = 2 * (W + H);
      const k = Math.max(8, Math.round(per / (m * 0.09)));
      edgeShape(p, W, H, ins, 720, (t) => a * Math.sin(t * Math.PI * 2 * k));
      break;
    }
    case 'brush': {
      const a = m * 0.03, ins = a * 1.5;
      edgeShape(p, W, H, ins, 900, (t) => a * wobble(t * 9, 1.3) + a * 0.35 * wobble(t * 61, 4.2));
      break;
    }
    default: break;
  }
  ctx.fill(p, 'nonzero');
  ctx.restore();
  return true;
}

/** A canvas of W × H px (OffscreenCanvas when there is no document). */
function canvas(W, H) {
  if (typeof document !== 'undefined') {
    const c = document.createElement('canvas');
    c.width = W; c.height = H;
    return c;
  }
  return new OffscreenCanvas(W, H);
}

/** The mask image of a built-in mask: white shape on black, W × H px. */
export function renderMask(id, W, H) {
  const c = canvas(W, H);
  const ctx = /** @type {CanvasRenderingContext2D} */ (c.getContext('2d'));
  drawMaskShape(ctx, id, W, H);
  ctx.globalCompositeOperation = 'destination-over';
  ctx.fillStyle = '#000000';
  ctx.fillRect(0, 0, W, H);
  return c;
}

/** PNG bytes of built-in mask `id` at W × H px (the size in its file name). */
export async function maskBlob(id, W, H) {
  const c = renderMask(id, W, H);
  if ('convertToBlob' in c) return /** @type {any} */ (c).convertToBlob({ type: 'image/png' });
  return new Promise((res, rej) => /** @type {HTMLCanvasElement} */ (c).toBlob((b) => (b ? res(b) : rej(new Error('PNG encoding failed'))), 'image/png'));
}

/**
 * A preview tile of mask `id`: the shape in `colour` on transparent, W × H px.
 * @returns {HTMLCanvasElement|OffscreenCanvas}
 */
export function maskPreview(id, W = 72, H = 54, colour = '#5b6b82') {
  const c = canvas(W, H);
  const ctx = /** @type {CanvasRenderingContext2D} */ (c.getContext('2d'));
  drawMaskShape(ctx, id, W, H);
  ctx.globalCompositeOperation = 'source-in';
  ctx.fillStyle = colour;
  ctx.fillRect(0, 0, W, H);
  return c;
}

// ------------------------------------------------------------------ element changes

/** Elements a mask can go on: photo frames (filled or empty). */
export const maskable = (el) => !!el && el.type === 'photo' && el.w > 0 && el.h > 0;

/** The element with built-in mask `id` (null = no mask). Returns the same object when nothing changes. */
export function withMask(el, id) {
  const path = id ? maskPath(id, el.w, el.h) : null;
  if ((el.mask || null) === path && (!path || !el.mask_invert)) return el;
  return { ...el, mask: path, mask_invert: false };
}

/**
 * The one-step command that puts built-in mask `id` (null removes) on the maskable elements `ids` of `elements`.
 * Returns {cmd, list, changed, borders} — cmd is null when nothing changes. The caller pushes cmd onto History
 * with {applied: false} or applies `list` itself.
 */
export function maskChange(sid, elements, ids, id, opts = {}) {
  const want = new Set(ids);
  let borders = 0;
  const list = elements.map((e) => {
    if (!want.has(e.id) || !maskable(e)) return e;
    const n = withMask(e, id);
    if (n !== e && id && e.border && e.border.width > 0) borders++;
    return n.render === 'baked' && n !== e ? { ...n, render: 'live' } : n;
  });
  const changed = list.filter((e, i) => e !== elements[i]);
  const label = id ? t('Mask: {name}', { name: maskInfo(id)?.label || id }) : t('Remove mask');
  const cmd = changed.length ? diffChange(sid, label, elements, list, { selBefore: opts.sel || ids, selAfter: opts.sel || ids }) : null;
  return { cmd, list, changed, borders };
}

/** Built-in mask files `elements` need (unique paths with their shape id and size). */
export function neededMasks(elements) {
  const out = new Map();
  for (const e of elements) {
    const id = builtinOf(e?.mask);
    if (!id || out.has(e.mask)) continue;
    const m = PATH_RE.exec(e.mask);
    out.set(e.mask, { id, path: e.mask, name: e.mask.slice('assets/masks/'.length), W: +m[2], H: +m[3] });
  }
  return [...out.values()];
}
