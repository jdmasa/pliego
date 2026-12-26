// THE renderer (architecture §1, §6, §7; format §9). Used by the editor canvas, the navigator thumbnails,
// the project cards, the full-screen preview and (M4) the print export.
//
// It is split in two so the drawing itself is a pure, synchronous function:
//   prepareSpread(project, doc, store, {scale, quality})  → Promise   loads fonts and bitmaps
//   drawSpread(ctx, project, doc, store, opts)                         draws, using only loaded resources
// The output of drawSpread depends only on (project, doc, ctx transform, opts) and the resources in the
// store; resources that are not loaded yet are skipped (or drawn as editor placeholders).
//
// Coordinate contract: before calling drawSpread the caller sets ctx's transform so that it maps SPREAD
// space (mm, origin = top-left of the trim box, y down) to device pixels, without rotation:
//   ctx.setTransform(sx, 0, 0, sy, −areaX·sx, −areaY·sy)
// renderSpreadToCanvas() does this for a whole area with sx = Wpx/Wmm, sy = Hpx/Hmm (format §9.7).
//
// Paint order (format §9.1):
//   1. background over the output area (split backgrounds per page/panel, extended into the outer bleed);
//   2. elements in list order (first = bottom), skipping hidden elements and empty photo slots;
//   3. page numbers (inner pages only);
//   4. clip to the output area (bleed box, or trim box) — applied up front, which is equivalent.
//
// One element (format §9.2) is painted into a group in local, unrotated space [0,w]×[0,h]:
//   1. content: fill colour, then the picture / glyphs / shape   (content clipped to the box;
//      text with overflow: visible is not clipped)
//   2. mask: photo/image content alpha × mask value (destination-in, mask stretched to the box)
//   3. border: ring inside the box edge (ignored when the element has a mask)
//   4. overlay: RGBA artwork stretched to the box (photo)
// then the group is composited with
//   - shadow: silhouette offset by (shadow.x, shadow.y) spread mm (not rotated), Gaussian σ = blur/2;
//   - placement transform  T(x0 + w/2, y0 + h/2) · R(rotation) · T(−w/2, −h/2),  (x0,y0) = (x,y) + _origin;
//   - group opacity.
// An offscreen layer is used only when needed: a mask, a shadow, or opacity < 1 with several parts.

import { applyElementTransform, spreadArea } from '../model/geometry.js';
import { cropWindow, turnedSize } from '../model/crop.js';
import { cssColor, isTransparent } from '../util/color.js';
import { bucketFor, mediaIndex } from './images.js';
import { paintBackground, paintFill, fillNeed, normFill, backgroundParts } from './fill.js';
import { drawPicture, drawPlaceholder, roundRect } from './photo.js';
import { adjusted, maskAlpha } from './adjust.js';
import { layoutText, drawTextLayout, textStyles, isEditingText } from './text.js';
import { resolveFont, loadFaces, fontsVersion } from './fonts.js';
import { hasShadow, setShadow } from './shadow.js';
import { wantsBaked, drawBaked, clamp01 } from './baked.js';

export const LIVE_TYPES = new Set(['photo', 'image', 'text', 'shape']);
const MAX_LAYER = 8192;

/** Largest image bucket for a quality mode. */
export function capFor(quality) {
  return quality === 'thumb' ? 512 : Infinity;
}

function makeCanvas(w, h) {
  if (typeof OffscreenCanvas !== 'undefined') return new OffscreenCanvas(w, h);
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  return c;
}

/**
 * Size bucket needed for the picture of a photo/image element at `u` device px per mm.
 */
export function pictureNeed(project, el, u, cap = Infinity) {
  const media = mediaIndex(project).get(el.src);
  if (!media || !media.width || !media.height) return bucketFor(Math.max(el.w, el.h) * u * 1.5, Infinity, cap);
  const [IW, IH] = turnedSize(media.width, media.height, el.turn || 0);
  let pxPerSrc;
  if (el.type === 'image' && el.fit === 'stretch') pxPerSrc = Math.max((el.w * u) / IW, (el.h * u) / IH);
  else {
    const win = cropWindow(IW, IH, el.w, el.h, el.fit === 'contain' ? 'contain' : 'fill', el.zoom, el.focus);
    pxPerSrc = (el.w * u) / win.w;
  }
  const longest = Math.max(IW, IH);
  return bucketFor(longest * pxPerSrc, longest, cap);
}

/** Size bucket for an image stretched to the element box (masks, overlays). */
function boxNeed(project, path, el, u, cap) {
  const media = mediaIndex(project).get(path);
  const longest = media ? Math.max(media.width, media.height) : Infinity;
  return bucketFor(Math.max(el.w, el.h) * u, longest, cap);
}

/** Size bucket for a baked raster drawn into its bbox. */
function bakedNeed(project, el, u, cap) {
  const bb = el.baked.bbox || [0, 0, el.w, el.h];
  const media = mediaIndex(project).get(el.baked.file);
  const longest = media ? Math.max(media.width, media.height) : Infinity;
  return bucketFor(Math.max(bb[2], bb[3]) * u, longest, cap);
}

/** Synthetic page-number text element for one page. */
function pageNumberElement(project, pn, page, side) {
  const [x, y, w, h] = page.rect;
  const count = project?.geometry?.page_count ?? 0;
  const fmt = typeof pn.format === 'string' ? pn.format : '%1';
  const text = fmt.replace(/%1/g, formatNumber(page.number, pn.style)).replace(/%2/g, formatNumber(count, pn.style));
  const [vert, horiz] = String(pn.position || 'bottom-outside').split('-');
  const off = +pn.offset || 0;
  let align = 'center';
  if (horiz === 'outside') align = side === 'left' ? 'left' : 'right';
  else if (horiz === 'inside') align = side === 'left' ? 'right' : 'left';
  const d = project?.book?.defaults || {};
  const style = { font: pn.font || d.font || 'Arial', size: pn.size || 9, color: pn.color || d.color || '#000000ff',
    bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
  return {
    type: 'text', id: `_pn_${side}`, x, y, w, h, rotation: 0, opacity: 1,
    text: [{ align, list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style, runs: [{ text, ...style }] }],
    valign: vert === 'top' ? 'top' : 'bottom', line_height: 'normal',
    padding: vert === 'top' ? [off, off, 0, off] : [0, off, off, off], fill: null, overflow: 'visible',
  };
}

function formatNumber(n, style) {
  if (style === 'roman' || style === 'ROMAN') {
    let v = Math.max(0, Math.floor(n)), out = '';
    const t = [[1000, 'm'], [900, 'cm'], [500, 'd'], [400, 'cd'], [100, 'c'], [90, 'xc'], [50, 'l'], [40, 'xl'], [10, 'x'], [9, 'ix'], [5, 'v'], [4, 'iv'], [1, 'i']];
    for (const [k, s] of t) while (v >= k) { out += s; v -= k; }
    return style === 'ROMAN' ? out.toUpperCase() : out;
  }
  return String(n);
}

/** Where a caption sits when the photo has no box of its own: the bottom strip of a polaroid. */
export const DEFAULT_CAPTION_BOX = [0.05, 0.8, 0.9, 0.18];

/**
 * A photo's caption (docs/masks.md, "Captions") as a text element in the photo's LOCAL space
 * (x, y relative to the photo's top-left, unrotated), or null when there is no text.
 * @param {any} project @param {any} el
 */
export function captionElement(project, el, size = 0) {
  const c = el?.caption;
  if (!c || typeof c.text !== 'string' || !c.text.trim() || !(el.w > 0 && el.h > 0)) return null;
  const box = Array.isArray(c.box) && c.box.length === 4 ? c.box : DEFAULT_CAPTION_BOX;
  const d = project?.book?.defaults || {};
  const style = { font: c.font || d.font || 'Arial', size: size > 0 ? size : +c.size > 0 ? +c.size : 10, color: c.color || '#333333ff',
    bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
  const text = c.text.split('\n').map((line) => ({
    align: c.align || 'center', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style,
    runs: [{ text: line, ...style }],
  }));
  return {
    type: 'text', id: `_cap_${el.id}`, x: box[0] * el.w, y: box[1] * el.h, w: box[2] * el.w, h: box[3] * el.h,
    rotation: 0, opacity: 1, text, valign: 'middle', line_height: 'normal', padding: [0, 0, 0, 0], fill: null, overflow: 'visible',
  };
}

/** The smallest size (pt) a caption shrinks to; below it the text overflows the strip. */
export const CAPTION_MIN_SIZE = 4;

const fitCache = new WeakMap();

/** True when no single word of `cap` is wider than its box (the layout would break it mid-word). */
function wordsFit(project, cap) {
  const words = cap.text.flatMap((p) => p.runs[0].text.split(/\s+/).filter(Boolean));
  if (!words.length) return true;
  const probe = { ...cap, w: 1e6, text: words.map((wd) => ({ ...cap.text[0], runs: [{ ...cap.text[0].runs[0], text: wd }] })) };
  return layoutText(project, probe).lines.every((ln) => ln.contentW <= cap.w + 0.01);
}

const fits = (project, cap) => !layoutText(project, cap).overflow && wordsFit(project, cap);

/**
 * The caption as drawn: like captionElement(), but the chosen size is the LARGEST size. Text that does not fit
 * the strip (too many lines, or a word wider than the strip) is made smaller, down to CAPTION_MIN_SIZE, in half-point
 * steps. Cached per element, project and loaded fonts.
 * @param {any} project @param {any} el
 */
export function fitCaption(project, el) {
  const cap = captionElement(project, el);
  if (!cap) return null;
  const v = fontsVersion();
  const hit = fitCache.get(el);
  if (hit && hit.v === v && hit.project === project && hit.caption === el.caption && hit.w === el.w && hit.h === el.h) return hit.cap;
  let out = cap;
  const max = cap.text[0].style.size;
  if (!fits(project, cap) && max > CAPTION_MIN_SIZE) {
    // Binary search on half points: the largest size that fits.
    let lo = CAPTION_MIN_SIZE * 2, hi = Math.floor(max * 2) - 1;
    out = captionElement(project, el, CAPTION_MIN_SIZE);
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const c = captionElement(project, el, mid / 2);
      if (fits(project, c)) { out = c; lo = mid + 1; } else hi = mid - 1;
    }
  }
  fitCache.set(el, { v, project, caption: el.caption, w: el.w, h: el.h, cap: out });
  return out;
}

function pageNumberElements(project, doc) {
  const pn = project?.book?.page_numbers;
  const info = doc?.info;
  if (!pn || typeof pn !== 'object' || pn.style === 'none' || !info || info.type !== 'pages') return [];
  const out = [];
  (info.pages || []).forEach((p, i) => {
    if (p.number == null) return;
    const side = i === 0 ? 'left' : 'right';
    if (doc.spread?.page_numbers && doc.spread.page_numbers[side] === false) return;
    out.push(pageNumberElement(project, pn, p, side));
  });
  return out;
}

/**
 * Resources a spread needs at `scale` device px per mm.
 * @returns {{images: Map<string, number>, faces: any[]}}
 */
export function spreadNeeds(project, doc, scale, quality = 'screen') {
  const cap = capFor(quality);
  const u = scale;
  /** @type {Map<string, number>} */
  const images = new Map();
  const big = (m) => (m === 0 ? Infinity : m);
  const add = (path, max) => {
    if (!path || typeof path !== 'string') return;
    const prev = images.get(path);
    if (prev === undefined || big(max) > big(prev)) images.set(path, max);
  };
  const styles = [];
  const spread = doc?.spread;
  const info = doc?.info;
  if (spread && info) {
    const bg = spread.background;
    const area = spreadArea(info, 'bleed');
    const addFill = (f, rect) => {
      const n = normFill(f);
      if (n && n.kind === 'image' && n.image) add(n.image, fillNeed(project, n, rect[2], rect[3], u, cap));
    };
    if (bg && bg.mode === 'split') {
      const parts = backgroundParts(info);
      for (const [k, r] of Object.entries(parts)) addFill(bg[k], r);
      if (!Object.keys(parts).length) for (const k of ['left', 'right', 'back', 'spine', 'front']) addFill(bg[k], area);
    } else if (bg) addFill(bg.mode ? bg.fill : bg, area);

    for (const el of spread.elements || []) {
      if (!el || el.hidden) continue;
      if (wantsBaked(el)) add(el.baked.file, bakedNeed(project, el, u, cap));
      if (!LIVE_TYPES.has(el.type) || !(el.w > 0 && el.h > 0)) continue;
      if (el.type === 'text') styles.push(...textStyles(el));
      const capEl = el.type === 'photo' && !wantsBaked(el) ? captionElement(project, el) : null;
      if (capEl) styles.push(...textStyles(capEl));
      // Baked elements: live content is loaded only if the raster turns out to be missing (prepareSpread).
      if (wantsBaked(el)) continue;
      if ((el.type === 'photo' || el.type === 'image') && el.src) {
        add(el.src, pictureNeed(project, el, u, cap));
        if (el.mask) add(el.mask, boxNeed(project, el.mask, el, u, cap));
        if (el.type === 'photo' && el.overlay) add(el.overlay, boxNeed(project, el.overlay, el, u, cap));
      } else if (el.type === 'photo') {
        // empty slot: its mask shapes the placeholder and its frame (polaroid) is still drawn (docs/masks.md)
        if (el.mask) add(el.mask, boxNeed(project, el.mask, el, u, cap));
        if (el.overlay) add(el.overlay, boxNeed(project, el.overlay, el, u, cap));
      }
      if (el.type === 'photo' && el.fill && typeof el.fill === 'object') addFill(el.fill, [0, 0, el.w, el.h]);
      if (el.type === 'shape' || el.type === 'text') addFill(el.fill, [0, 0, el.w, el.h]);
    }
  }
  for (const pnEl of pageNumberElements(project, doc)) styles.push(...textStyles(pnEl));
  const defaults = project?.book?.defaults || {};
  const faces = new Map();
  for (const st of styles) {
    const rf = resolveFont(project, st.font || defaults.font, !!st.bold, !!st.italic);
    if (rf.face) faces.set(rf.face.id, rf.face);
  }
  return { images, faces: [...faces.values()] };
}

/**
 * Load everything a spread needs at a scale. Never rejects (failures are drawn as missing).
 * @param {any} project
 * @param {any} doc spread response {id, rev, info, spread}
 * @param {import('./images.js').ImageStore} store
 * @param {{scale:number, quality?:string}} opts
 */
export async function prepareSpread(project, doc, store, { scale, quality = 'screen' }) {
  const needs = spreadNeeds(project, doc, scale, quality);
  const jobs = [loadFaces(needs.faces).catch(() => {})];
  for (const [path, max] of needs.images) jobs.push(store.request(path, max));
  await Promise.all(jobs);
  // Baked elements whose raster failed fall back to live content: load that too.
  const extra = [];
  for (const el of doc?.spread?.elements || []) {
    if (el && !el.hidden && wantsBaked(el) && LIVE_TYPES.has(el.type) && store.failed(el.baked.file) && el.src) {
      extra.push(store.request(el.src, pictureNeed(project, el, scale, capFor(quality))));
    }
  }
  if (extra.length) await Promise.all(extra);
}

/**
 * Draw a spread (synchronous, pure given the loaded resources).
 * @param {CanvasRenderingContext2D} ctx transform maps spread mm → device px (see header)
 * @param {any} project
 * @param {any} doc spread response {id, rev, info, spread}; `spread` may be null when the file is unreadable
 * @param {import('./images.js').ImageStore} store
 * @param {{clip?: 'bleed'|'trim'|null, placeholders?: boolean, quality?: string}} [opts]
 *   placeholders: draw editor-only hints (empty photo slots, missing/loading pictures). Never in exports.
 */
export function drawSpread(ctx, project, doc, store, opts = {}) {
  const { clip = 'bleed', placeholders = false, quality = 'screen' } = opts;
  const info = doc.info;
  const spread = doc.spread;
  const m = ctx.getTransform();
  const u = Math.hypot(m.a, m.b) || 1;
  const env = { project, store, cap: capFor(quality), u, placeholders };
  const area = spreadArea(info, clip === 'trim' ? 'trim' : 'bleed');
  ctx.save();
  if (clip) { ctx.beginPath(); ctx.rect(area[0], area[1], area[2], area[3]); ctx.clip(); }
  if (!spread) {
    drawUnreadable(ctx, spreadArea(info, 'bleed'), u);
    ctx.restore();
    return;
  }
  paintBackground(ctx, spread.background, info, env, project?.book?.defaults?.background ?? '#ffffffff');
  for (const el of spread.elements || []) {
    try {
      drawElement(ctx, el, env);
    } catch (e) {
      console.error('Element failed to render', el && el.id, e);
    }
  }
  for (const pnEl of pageNumberElements(project, doc)) {
    ctx.save();
    applyElementTransform(ctx, pnEl);
    drawTextLayout(ctx, layoutText(project, pnEl));
    ctx.restore();
  }
  ctx.restore();
}

function drawUnreadable(ctx, area, u) {
  const [x, y, w, h] = area;
  ctx.fillStyle = '#f3f3f3';
  ctx.fillRect(x, y, w, h);
  ctx.save();
  ctx.beginPath(); ctx.rect(x, y, w, h); ctx.clip();
  ctx.strokeStyle = 'rgba(200, 50, 50, 0.25)';
  ctx.lineWidth = 2 / u;
  for (let d = -h; d < w; d += 8) { ctx.beginPath(); ctx.moveTo(x + d, y + h); ctx.lineTo(x + d + h, y); ctx.stroke(); }
  ctx.restore();
}

/** Number of separately painted parts (decides whether opacity needs a group layer). */
function partCount(el) {
  const vis = (c) => !!c && !isTransparent(typeof c === 'string' ? c : c.color || '#000');
  let n = 1;
  if (el.border && el.border.width > 0) n++;
  if (el.type === 'photo' || el.type === 'image') {
    if (el.type === 'photo' && vis(el.fill)) n++;
    if (el.overlay) n++;
  } else if (el.type === 'text') {
    if (el.fill && vis(el.fill)) n++;
    if ((el.text || []).some((p) => (p.runs || []).some((r) => r.highlight))) n++;
    if ((el.text || []).reduce((a, p) => a + (p.runs || []).length, 0) > 1) n++;
  } else if (el.type === 'shape') {
    if (el.stroke && el.stroke.width > 0) n++;
  }
  return n;
}

/**
 * Draw one element onto the spread.
 * @param {CanvasRenderingContext2D} ctx spread-space transform
 */
export function drawElement(ctx, el, env) {
  if (!el || el.hidden) return;
  const type = String(el.type || '');
  if (wantsBaked(el)) {
    const img = env.store.best(el.baked.file);
    if (img) { drawBaked(ctx, el, img); return; }
    if (!LIVE_TYPES.has(type)) return;
    // Baked raster missing or not loaded yet: draw live.
  }
  if (!LIVE_TYPES.has(type)) return;
  if (!(el.w > 0 && el.h > 0)) return;
  if (type === 'photo' && !el.src) {
    if (env.placeholders) {
      ctx.save(); applyElementTransform(ctx, el);
      const mimg = el.mask ? env.store.best(el.mask) : null;
      if (mimg) drawMaskedPlaceholder(ctx, el, env, maskAlpha(mimg, !!el.mask_invert));
      else drawPlaceholder(ctx, el.w, el.h, 'empty');
      ctx.restore();
    }
    return;
  }
  const opacity = clamp01(el.opacity ?? 1);
  if (opacity <= 0) return;
  const shadow = hasShadow(el);
  const masked = (type === 'photo' || type === 'image') && !!el.mask;
  const layout = type === 'text' ? layoutText(env.project, el) : null;
  const needLayer = masked || shadow || (opacity < 1 && partCount(el) > 1);

  if (!needLayer) {
    ctx.save();
    applyElementTransform(ctx, el);
    ctx.globalAlpha *= opacity;
    drawGroup(ctx, el, env, layout);
    ctx.restore();
    return;
  }

  // Group layer in local space; text that may overflow gets a larger layer.
  const b = layout && el.overflow !== 'clip' ? layout.bounds : [0, 0, el.w, el.h];
  let lu = env.u;
  const longest = Math.max(b[2], b[3]) * lu;
  if (longest > MAX_LAYER) lu *= MAX_LAYER / longest;
  const W = Math.max(1, Math.ceil(b[2] * lu));
  const H = Math.max(1, Math.ceil(b[3] * lu));
  const layer = makeCanvas(W, H);
  const lctx = layer.getContext('2d');
  lctx.setTransform(W / b[2], 0, 0, H / b[3], -b[0] * W / b[2], -b[1] * H / b[3]);
  drawGroup(lctx, el, { ...env, u: env.u }, layout);

  ctx.save();
  applyElementTransform(ctx, el);
  ctx.globalAlpha *= opacity;
  if (shadow) setShadow(ctx, el.shadow, env.u);
  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(layer, b[0], b[1], b[2], b[3]);
  ctx.restore();
}

/** An empty photo slot with a mask shows its placeholder in the mask's shape (editor only; docs/masks.md). */
function drawMaskedPlaceholder(ctx, el, env, alpha) {
  let lu = env.u;
  const longest = Math.max(el.w, el.h) * lu;
  if (longest > MAX_LAYER) lu *= MAX_LAYER / longest;
  const layer = makeCanvas(Math.max(1, Math.ceil(el.w * lu)), Math.max(1, Math.ceil(el.h * lu)));
  const lctx = layer.getContext('2d');
  lctx.setTransform(layer.width / el.w, 0, 0, layer.height / el.h, 0, 0);
  drawPlaceholder(lctx, el.w, el.h, 'empty');
  lctx.globalCompositeOperation = 'destination-in';
  lctx.drawImage(alpha, 0, 0, el.w, el.h);
  ctx.drawImage(layer, 0, 0, el.w, el.h);
}

/** Paint the element group (content, mask, border, overlay) in local space. */
function drawGroup(ctx, el, env, layout) {
  const w = el.w, h = el.h;
  const type = el.type;
  if (type === 'photo' || type === 'image') {
    if (type === 'photo' && el.fill) paintFill(ctx, el.fill, [0, 0, w, h], env);
    const img = env.store.best(el.src, pictureNeed(env.project, el, env.u, env.cap));
    if (img) drawPicture(ctx, adjusted(img, el.adjust, el.effect), el);
    else if (env.placeholders) drawPlaceholder(ctx, w, h, env.store.failed(el.src) ? 'missing' : 'loading');
    if (el.mask) {
      const mimg = env.store.best(el.mask);
      if (mimg) {
        const a = maskAlpha(mimg, !!el.mask_invert);
        ctx.save();
        ctx.globalCompositeOperation = 'destination-in';
        ctx.imageSmoothingEnabled = true;
        ctx.imageSmoothingQuality = 'high';
        ctx.drawImage(a, 0, 0, w, h);
        ctx.restore();
      }
    } else {
      drawBorder(ctx, el);
    }
    if (type === 'photo' && el.overlay) {
      const o = env.store.best(el.overlay);
      if (o) ctx.drawImage(o, 0, 0, w, h);
    }
    // The caption is part of the photo: drawn last, in its local space, so it moves and rotates with it.
    const capEl = type === 'photo' ? fitCaption(env.project, el) : null;
    if (capEl) {
      ctx.save();
      ctx.translate(capEl.x, capEl.y);
      drawTextLayout(ctx, layoutText(env.project, capEl));
      ctx.restore();
    }
    return;
  }
  if (type === 'text') {
    if (el.fill) paintFill(ctx, el.fill, [0, 0, w, h], env);
    ctx.save();
    if (el.overflow === 'clip') { ctx.beginPath(); ctx.rect(0, 0, w, h); ctx.clip(); }
    if (!isEditingText(el)) drawTextLayout(ctx, layout || layoutText(env.project, el));
    ctx.restore();
    drawBorder(ctx, el);
    return;
  }
  if (type === 'shape') {
    const path = new Path2D();
    if (el.shape === 'ellipse') path.ellipse(w / 2, h / 2, w / 2, h / 2, 0, 0, Math.PI * 2);
    else {
      const p = /** @type {any} */ (path);
      roundRect(p, 0, 0, w, h, +el.radius || 0);
    }
    paintFill(ctx, el.fill ?? '#000000ff', [0, 0, w, h], env, path);
    const st = el.stroke;
    if (st && st.width > 0 && !isTransparent(st.color)) {
      // Inside stroke: clip to the shape and stroke twice the width.
      ctx.save();
      ctx.clip(path);
      ctx.strokeStyle = cssColor(st.color);
      ctx.lineWidth = st.width * 2;
      ctx.stroke(path);
      ctx.restore();
    }
    drawBorder(ctx, el);
  }
}

function drawBorder(ctx, el) {
  const b = el.border;
  if (!b || !(b.width > 0) || isTransparent(b.color)) return;
  const bw = Math.min(b.width, el.w / 2, el.h / 2);
  ctx.save();
  ctx.strokeStyle = cssColor(b.color);
  ctx.lineWidth = bw;
  ctx.strokeRect(bw / 2, bw / 2, el.w - bw, el.h - bw);
  ctx.restore();
}

/**
 * Convenience: prepare and draw a whole area of a spread into a canvas.
 * Pixel size follows format §9.7: W = round(Wmm·scale), H = round(Hmm·scale), mapped with sx = W/Wmm,
 * sy = H/Hmm so the trim box lands on the pixel grid.
 * @param {HTMLCanvasElement|OffscreenCanvas} canvas
 * @param {any} project
 * @param {any} doc
 * @param {import('./images.js').ImageStore} store
 * @param {{scale:number, area?:'bleed'|'trim', quality?:string, placeholders?:boolean}} opts
 */
export async function renderSpreadToCanvas(canvas, project, doc, store, { scale, area = 'bleed', quality = 'screen', placeholders = false }) {
  const a = spreadArea(doc.info, area);
  const W = Math.max(1, Math.floor(a[2] * scale + 0.5));
  const H = Math.max(1, Math.floor(a[3] * scale + 0.5));
  await prepareSpread(project, doc, store, { scale, quality });
  if (canvas.width !== W) canvas.width = W;
  if (canvas.height !== H) canvas.height = H;
  const ctx = /** @type {CanvasRenderingContext2D} */ (canvas.getContext('2d'));
  const sx = W / a[2], sy = H / a[3];
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.clearRect(0, 0, W, H);
  ctx.setTransform(sx, 0, 0, sy, -a[0] * sx, -a[1] * sy);
  drawSpread(ctx, project, doc, store, { clip: area, placeholders, quality });
  return canvas;
}
