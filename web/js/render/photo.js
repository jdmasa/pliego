// Photo and image content (format §5.2, §5.3, §9.3).
//
// The bitmap is already upright (server applies EXIF orientation). Inside the element's local space
// [0,w]×[0,h] the picture is drawn with this transform chain (rightmost applied first to the bitmap):
//   BoxMap · Flip · Turn
//   Turn    : bitmap px → displayed px, clockwise quarter turns
//               90: (x,y) → (SH − y, x)    180: (SW − x, SH − y)    270: (y, SW − x)
//   Flip    : h: u → IW − u;  v: v → IH − v  (on the displayed, turned picture)
//   BoxMap  : uniform scale k = w / window.w, translate −window.(x,y)   (crop window, §5.2)
//             or, for image fit=stretch, a non-uniform scale (w/IW, h/IH)
// Content is clipped to the box; pixels outside the picture stay transparent.

import { cropWindow, turnedSize } from '../model/crop.js';

/**
 * Draw the picture of a photo/image element in local space.
 * @param {CanvasRenderingContext2D} ctx
 * @param {CanvasImageSource & {width:number, height:number}} img upright (and possibly adjusted) bitmap
 * @param {any} el element (w, h, fit, zoom, focus, turn, flip)
 */
export function drawPicture(ctx, img, el) {
  const w = el.w, h = el.h;
  const turn = ((+el.turn || 0) % 360 + 360) % 360;
  const SW = img.width, SH = img.height;
  if (!SW || !SH) return;
  const [IW, IH] = turnedSize(SW, SH, turn);
  ctx.save();
  ctx.beginPath();
  ctx.rect(0, 0, w, h);
  ctx.clip();
  if (el.type === 'image' && el.fit === 'stretch') {
    ctx.scale(w / IW, h / IH);
  } else {
    const fit = el.fit === 'contain' ? 'contain' : 'fill';
    const win = cropWindow(IW, IH, w, h, fit, el.zoom, el.focus);
    const k = w / win.w;
    ctx.scale(k, k);
    ctx.translate(-win.x, -win.y);
  }
  const flip = el.flip || '';
  if (flip.includes('h')) ctx.transform(-1, 0, 0, 1, IW, 0);
  if (flip.includes('v')) ctx.transform(1, 0, 0, -1, 0, IH);
  if (turn === 90) ctx.transform(0, 1, -1, 0, SH, 0);
  else if (turn === 180) ctx.transform(-1, 0, 0, -1, SW, SH);
  else if (turn === 270) ctx.transform(0, -1, 1, 0, 0, SW);
  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(img, 0, 0);
  ctx.restore();
}

/**
 * Editor placeholder for an empty photo slot (format §6.2) or a picture that could not be loaded.
 * Never part of an export.
 * @param {CanvasRenderingContext2D} ctx
 * @param {number} w
 * @param {number} h
 * @param {'empty'|'missing'|'loading'} kind
 */
export function drawPlaceholder(ctx, w, h, kind = 'empty') {
  const m = ctx.getTransform();
  const u = Math.hypot(m.a, m.b) || 1;
  ctx.save();
  ctx.beginPath();
  ctx.rect(0, 0, w, h);
  ctx.clip();
  ctx.fillStyle = kind === 'missing' ? 'rgba(220, 60, 60, 0.14)' : kind === 'loading' ? 'rgba(128,128,128,0.10)' : 'rgba(120, 130, 145, 0.22)';
  ctx.fillRect(0, 0, w, h);
  if (kind !== 'loading') {
    ctx.strokeStyle = kind === 'missing' ? 'rgba(190, 40, 40, 0.7)' : 'rgba(90, 100, 115, 0.55)';
    ctx.lineWidth = 1.2 / u;
    ctx.setLineDash([5 / u, 4 / u]);
    ctx.strokeRect(0.6 / u, 0.6 / u, w - 1.2 / u, h - 1.2 / u);
    ctx.setLineDash([]);
    // A simple glyph: camera for empty slots, a cross for missing files.
    const s = Math.min(w, h) * 0.22;
    const cx = w / 2, cy = h / 2;
    ctx.lineWidth = Math.max(1.5 / u, s * 0.08);
    if (kind === 'missing') {
      ctx.beginPath();
      ctx.moveTo(cx - s / 2, cy - s / 2); ctx.lineTo(cx + s / 2, cy + s / 2);
      ctx.moveTo(cx + s / 2, cy - s / 2); ctx.lineTo(cx - s / 2, cy + s / 2);
      ctx.stroke();
    } else {
      ctx.beginPath();
      roundRect(ctx, cx - s * 0.7, cy - s * 0.4, s * 1.4, s * 0.95, s * 0.12);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(cx, cy + s * 0.08, s * 0.27, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(cx - s * 0.25, cy - s * 0.4); ctx.lineTo(cx - s * 0.15, cy - s * 0.58);
      ctx.lineTo(cx + s * 0.15, cy - s * 0.58); ctx.lineTo(cx + s * 0.25, cy - s * 0.4);
      ctx.stroke();
    }
  }
  ctx.restore();
}

/** Path helper: rounded rectangle (works where ctx.roundRect is unavailable). */
export function roundRect(ctx, x, y, w, h, r) {
  r = Math.max(0, Math.min(r || 0, w / 2, h / 2));
  if (!r) { ctx.rect(x, y, w, h); return; }
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
}
