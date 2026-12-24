// Fills (format §5.6) and spread backgrounds (§5.6, §9.1).
//
// Normalized Fill objects from the API:
//   {kind: "color", color}
//   {kind: "image", image, fit: fill|contain|stretch|tile, tile: mm|null, zoom, focus}
//   {kind: "gradient", stops: [[pos, color], …], angle, radial}
// Plain colour strings are accepted too (photo/text `fill` is a colour).
//
// Gradients use CSS semantics: angle 0 = to top, 90 = to right; the gradient line passes through the
// centre of the painted rect and its length is |w·sin θ| + |h·cos θ|. Radial = an ellipse centred in the
// rect, reaching the farthest corner (CSS `radial-gradient(ellipse farthest-corner)`).
// Image tiles start at the top-left of the painted rect; tile width defaults to the image at 254 dpi.

import { cssColor, parseColor } from '../util/color.js';
import { cropWindow } from '../model/crop.js';
import { DEG } from '../util/units.js';
import { bucketFor, mediaIndex } from './images.js';

/**
 * Normalize loose fill forms (colour string, shorthand maps) to the API object form.
 * @returns {any|null}
 */
export function normFill(f) {
  if (f == null) return null;
  if (typeof f === 'string') return { kind: 'color', color: f };
  if (f.kind) return f;
  if (f.gradient) return { kind: 'gradient', stops: f.gradient, angle: f.angle ?? 180, radial: !!f.radial };
  if (f.pattern) return { kind: 'image', image: f.pattern, fit: 'tile', tile: f.tile ?? null, zoom: 1, focus: [0.5, 0.5] };
  if (f.image) return { kind: 'image', image: f.image, fit: f.fit || 'fill', tile: f.tile ?? null, zoom: f.zoom ?? 1, focus: f.focus || [0.5, 0.5] };
  if (f.color) return { kind: 'color', color: f.color };
  return null;
}

/** Image paths referenced by a fill (for preloading). */
export function fillImages(f) {
  const n = normFill(f);
  return n && n.kind === 'image' && n.image ? [n.image] : [];
}

/**
 * Size bucket needed to paint image fill `n` over a rect of `rw × rh` mm at `u` device px/mm.
 */
export function fillNeed(project, n, rw, rh, u, cap) {
  const media = mediaIndex(project).get(n.image);
  const longest = media ? Math.max(media.width, media.height) : Infinity;
  if (n.fit === 'tile') {
    const tileMm = n.tile || (media ? media.width * 0.1 : rw);
    const need = media ? tileMm * u * Math.max(1, media.height / media.width) : rw * u;
    return bucketFor(need, longest, cap);
  }
  if (!media) return bucketFor(Math.max(rw, rh) * u, longest, cap);
  const win = cropWindow(media.width, media.height, rw, rh, n.fit === 'contain' ? 'contain' : 'fill', n.zoom, n.focus);
  const pxPerSrc = (rw * u) / win.w;
  return bucketFor(longest * pxPerSrc, longest, cap);
}

/**
 * Paint a Fill over rect [x, y, w, h] (current coordinates, mm).
 * @param {CanvasRenderingContext2D} ctx
 * @param {any} fill
 * @param {number[]} rect
 * @param {{project:any, store:import('./images.js').ImageStore, cap?:number}} env
 * @param {Path2D} [clipPath] optional path to fill instead of the rect (shapes)
 */
export function paintFill(ctx, fill, rect, env, clipPath) {
  const n = normFill(fill);
  if (!n) return;
  const [x, y, w, h] = rect;
  if (!(w > 0 && h > 0)) return;
  ctx.save();
  if (clipPath) ctx.clip(clipPath);
  else { ctx.beginPath(); ctx.rect(x, y, w, h); ctx.clip(); }

  if (n.kind === 'color') {
    const c = parseColor(n.color);
    if (c && c.a > 0) { ctx.fillStyle = cssColor(n.color); ctx.fillRect(x, y, w, h); }
  } else if (n.kind === 'gradient') {
    const stops = stopList(n.stops);
    if (n.radial) {
      // Ellipse farthest-corner: radii √2·(w/2, h/2), drawn as a unit circle in a scaled space.
      // In that space the rect's half extents are 1/√2.
      ctx.translate(x + w / 2, y + h / 2);
      ctx.scale(Math.SQRT2 * w / 2, Math.SQRT2 * h / 2);
      const g = ctx.createRadialGradient(0, 0, 0, 0, 0, 1);
      for (const [p, c] of stops) g.addColorStop(p, cssColor(c));
      ctx.fillStyle = g;
      ctx.fillRect(-Math.SQRT1_2, -Math.SQRT1_2, Math.SQRT2, Math.SQRT2);
    } else {
      ctx.fillStyle = linearGradient(ctx, n.angle, stops, x, y, w, h);
      ctx.fillRect(x, y, w, h);
    }
  } else if (n.kind === 'image' && n.image) {
    const m = ctx.getTransform();
    const u = Math.hypot(m.a, m.b) || 1;
    const max = fillNeed(env.project, n, w, h, u, env.cap);
    const img = env.store.best(n.image, max);
    if (img) paintImage(ctx, n, img, x, y, w, h, env);
  }
  ctx.restore();
}

function stopList(stops) {
  const list = Array.isArray(stops) ? stops : [];
  const n = list.length;
  return list.map((s, i) => Array.isArray(s) ? [Math.min(1, Math.max(0, +s[0] || 0)), s[1]] : [n > 1 ? i / (n - 1) : 0, s]);
}

/** CSS linear-gradient(angle) over the rect. */
function linearGradient(ctx, angle, stops, x, y, w, h) {
  const a = (angle ?? 180) * DEG;
  const dx = Math.sin(a), dy = -Math.cos(a);
  const len = Math.abs(w * dx) + Math.abs(h * dy);
  const cx = x + w / 2, cy = y + h / 2;
  const g = ctx.createLinearGradient(cx - dx * len / 2, cy - dy * len / 2, cx + dx * len / 2, cy + dy * len / 2);
  for (const [p, c] of stops) g.addColorStop(p, cssColor(c));
  return g;
}

function paintImage(ctx, n, img, x, y, w, h, env) {
  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = 'high';
  const IW = img.width, IH = img.height;
  if (n.fit === 'stretch') {
    ctx.drawImage(img, x, y, w, h);
    return;
  }
  if (n.fit === 'tile') {
    const media = mediaIndex(env.project).get(n.image);
    const tileMm = n.tile > 0 ? n.tile : (media ? media.width * 0.1 : IW * 0.1);
    const pat = ctx.createPattern(img, 'repeat');
    if (!pat) return;
    const k = tileMm / IW;
    pat.setTransform(new DOMMatrix().translateSelf(x, y).scaleSelf(k, k));
    ctx.fillStyle = pat;
    ctx.fillRect(x, y, w, h);
    return;
  }
  const win = cropWindow(IW, IH, w, h, n.fit === 'contain' ? 'contain' : 'fill', n.zoom, n.focus);
  const k = w / win.w;
  ctx.translate(x, y);
  ctx.scale(k, k);
  ctx.translate(-win.x, -win.y);
  ctx.drawImage(img, 0, 0);
}

/**
 * Painted rect of each background part (format §5.6): the page or panel rect, extended on the outer edges
 * only (edges that lie on the trim box boundary) to the corresponding edge of `info.bleed_box` (export.md
 * §5.6, change R1). For ordinary spreads bleed_box = trim ± bleed, so this is "extended by the bleed"; for
 * print-export renders mapped onto a larger canvas it fills the whole canvas.
 * @param {any} info SpreadInfo
 * @returns {Record<string, number[]>} part name → [x, y, w, h]
 */
export function backgroundParts(info) {
  const b = info.bleed || 0;
  const [TW, TH] = info.trim;
  const bb = Array.isArray(info.bleed_box) && info.bleed_box.length === 4 ? info.bleed_box : [-b, -b, TW + 2 * b, TH + 2 * b];
  const ext = (r) => {
    let [x, y, w, h] = r;
    const eps = 1e-6;
    let x0 = x, y0 = y, x1 = x + w, y1 = y + h;
    if (Math.abs(x0) < eps) x0 = Math.min(x0, bb[0]);
    if (Math.abs(y0) < eps) y0 = Math.min(y0, bb[1]);
    if (Math.abs(x1 - TW) < eps) x1 = Math.max(x1, bb[0] + bb[2]);
    if (Math.abs(y1 - TH) < eps) y1 = Math.max(y1, bb[1] + bb[3]);
    return [x0, y0, x1 - x0, y1 - y0];
  };
  const parts = {};
  const pages = info.pages || [];
  if (info.type === 'pages') {
    if (pages[0]) parts.left = ext(pages[0].rect);
    if (pages[1]) parts.right = ext(pages[1].rect);
  } else {
    for (const p of pages) {
      if (p.role === 'back-cover') parts.back = ext(p.rect);
      else if (p.role === 'spine') parts.spine = ext(p.rect);
      else if (p.role === 'front-cover') parts.front = ext(p.rect);
    }
  }
  return parts;
}

/**
 * Paint a spread background (§9.1 step 1).
 * @param {CanvasRenderingContext2D} ctx current transform = spread mm
 * @param {any} bg normalized Background
 * @param {any} info SpreadInfo
 * @param {any} env
 * @param {string} defaultFill book.defaults.background
 */
export function paintBackground(ctx, bg, info, env, defaultFill) {
  const area = info.bleed_box || [-(info.bleed || 0), -(info.bleed || 0), info.trim[0] + 2 * (info.bleed || 0), info.trim[1] + 2 * (info.bleed || 0)];
  // Output is opaque: start from white.
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(area[0], area[1], area[2], area[3]);
  if (!bg || typeof bg === 'string' || !bg.mode) {
    paintFill(ctx, bg ?? defaultFill, area, env);
    return;
  }
  if (bg.mode === 'whole') {
    paintFill(ctx, bg.fill ?? defaultFill, area, env);
    return;
  }
  const parts = backgroundParts(info);
  const names = Object.keys(parts);
  if (!names.length) {
    // Split form on a single-page spread: use the first part that is present.
    const first = ['left', 'right', 'back', 'spine', 'front'].map((k) => bg[k]).find(Boolean);
    paintFill(ctx, first ?? defaultFill, area, env);
    return;
  }
  for (const name of names) paintFill(ctx, bg[name] ?? defaultFill, parts[name], env);
}
