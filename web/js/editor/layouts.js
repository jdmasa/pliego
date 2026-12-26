// Layouts as pure functions (docs/layouts.md): extractLayout() turns the photo frames and text boxes of a
// page / double page / cover into a layout (fractions of the area, no photos, no book text), and
// applyLayout() builds the new element list of a spread from a layout. No DOM, no state: the editor wraps the
// result in ONE ElementsChange (diffChange), so applying a layout is a single undo step.
//
// Areas ("rect") are [x, y, w, h] in spread mm: the whole spread (double page), one page of it, or the
// front cover panel. Layout items hold x, y, w, h as fractions of that rect (0..1; bleed is slightly
// outside), so a layout works in every format. Borders, shadows, padding and font sizes are stored for
// `designed_for` (the mm size of the area it was drawn for) and scale with the height ratio.

import { elementOrigin } from '../model/geometry.js';
import { centre, roundEl, reanchor } from './transform.js';
import { r3, r4 } from './units.js';
import { builtinOf, maskPath, maskInfo } from './masks.js';
import { builtinFrameOf, frameInfo, withFrame } from './overlays.js';
import { t } from '../i18n.js';

export const PLACEHOLDER = t('Your text');
export const LAYOUT_MIME = 'application/x-pliego-layout';
export const KIND_LABELS = { double: t('Double page'), single: t('Single page'), cover: t('Cover') };

const ADJ0 = { brightness: 0, contrast: 0, saturation: 0, cyan_red: 0, magenta_green: 0, yellow_blue: 0, red: 0, green: 0, blue: 0 };
const COLOR = /^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$/;
const colour = (c) => (typeof c === 'string' && COLOR.test(c) ? c : null);
const num = (v, d = 0) => (Number.isFinite(+v) ? +v : d);

// ------------------------------------------------------------------ areas

/**
 * What the "Save as layout" dialog can save from a spread: [{id, label, kind, rect}].
 * @param {any} info SpreadInfo
 */
export function saveAreas(info) {
  if (!info) return [];
  const [W, H] = info.trim;
  if (info.type === 'pages') {
    const pages = info.pages || [];
    const out = [{ id: 'spread', label: t('This double page'), kind: 'double', rect: [0, 0, W, H] }];
    if (pages.length === 2) {
      out.push({ id: 'left', label: t('Left page only'), kind: 'single', rect: pages[0].rect });
      out.push({ id: 'right', label: t('Right page only'), kind: 'single', rect: pages[1].rect });
    }
    return out;
  }
  if (info.type === 'cover') {
    const front = (info.pages || []).find((p) => p.role === 'front-cover' || p.role === 'one-piece-cover');
    return front ? [{ id: 'cover', label: t('The cover (front panel)'), kind: 'cover', rect: front.rect }] : [];
  }
  const p = (info.pages || [])[0];
  return p ? [{ id: 'page', label: t('This page'), kind: 'single', rect: p.rect }] : [];
}

/**
 * The rect a layout of `kind` applies to on this spread, or null when it does not fit this kind of spread.
 * `page` (a SpreadInfo page) says which page of a double page a single-page layout goes on.
 */
export function applyArea(info, kind, page = null) {
  if (!info) return null;
  const pages = info.pages || [];
  if (kind === 'double') return info.type === 'pages' ? [0, 0, info.trim[0], info.trim[1]] : null;
  if (kind === 'cover') return info.type === 'cover' ? (pages.find((p) => p.role === 'front-cover' || p.role === 'one-piece-cover') || {}).rect || null : null;
  if (kind === 'single') {
    if (info.type === 'pages') return (page && pages.includes(page) ? page : pages[1] || pages[0])?.rect || null;
    if (info.type === 'cover') return null;
    return pages[0]?.rect || null;
  }
  return null;
}

/** The kinds that fit a spread, in display order. */
export function kindsFor(info) {
  if (!info) return [];
  if (info.type === 'pages') return ['double', 'single'];
  if (info.type === 'cover') return ['cover'];
  return ['single'];
}

/** The rect plus the bleed on the sides that lie on the spread's outer edge (an element centred there still belongs). */
function hitRect(info, rect) {
  const [W, H] = info.trim;
  const b = num(info.bleed);
  const [x, y, w, h] = rect;
  const l = x <= 0.001 ? -b : x, t = y <= 0.001 ? -b : y;
  const r = x + w >= W - 0.001 ? W + b : x + w, bt = y + h >= H - 0.001 ? H + b : y + h;
  return [l, t, r - l, bt - t];
}

const inside = (e, hit) => {
  const [cx, cy] = centre(e);
  return cx >= hit[0] && cx <= hit[0] + hit[2] && cy >= hit[1] && cy <= hit[1] + hit[3];
};

/** Reading order: rows from the top (boxes whose tops are within `tol` share a row), then left to right. */
export function readingOrder(list, pos, tol) {
  const a = list.map((v) => ({ v, p: pos(v) })).sort((m, n) => m.p[1] - n.p[1] || m.p[0] - n.p[0]);
  const rows = [];
  for (const it of a) {
    const row = rows[rows.length - 1];
    if (row && it.p[1] - row.y <= tol) row.items.push(it); else rows.push({ y: it.p[1], items: [it] });
  }
  return rows.flatMap((r) => r.items.sort((m, n) => m.p[0] - n.p[0]).map((i) => i.v));
}

// ------------------------------------------------------------------ extract

function paddingOf(p) {
  if (Array.isArray(p) && p.length === 4) return p.map((v) => r3(Math.max(0, num(v))));
  if (typeof p === 'number') return [r3(p), r3(p), r3(p), r3(p)];
  return [0, 0, 0, 0];
}

function textStyleOf(el) {
  const p = (Array.isArray(el.text) ? el.text : [])[0] || {};
  const run = (p.runs || [])[0] || {};
  const s = { ...(p.style || {}), ...Object.fromEntries(Object.entries(run).filter(([k]) => k !== 'text')) };
  const t = {
    placeholder: PLACEHOLDER, size: Math.max(1, Math.min(1000, r3(num(s.size, 12)))),
    align: ['left', 'center', 'right', 'justify'].includes(p.align) ? p.align : 'left',
    valign: ['top', 'middle', 'bottom'].includes(el.valign) ? el.valign : 'top',
    padding: paddingOf(el.padding),
  };
  if (typeof s.font === 'string' && s.font && s.font.length <= 100) t.font = s.font;
  if (colour(s.color)) t.color = s.color;
  for (const k of ['bold', 'italic', 'underline', 'strike']) if (s[k]) t[k] = true;
  if (colour(s.highlight)) t.highlight = s.highlight;
  if (num(s.letter_spacing)) t.letter_spacing = r3(Math.max(-50, Math.min(50, num(s.letter_spacing))));
  if (typeof el.line_height === 'number' && el.line_height > 0 && el.line_height <= 10) t.line_height = r3(el.line_height);
  if (colour(el.fill)) t.background = el.fill;
  return t;
}

/**
 * The layout of the photo frames and text boxes inside `rect`: positions as fractions, style, nothing else.
 * Never copied: photo paths, text content, cliparts / shapes / overlays and masks from files of the book, names,
 * ids, the page background. Hidden items are skipped. A built-in mask is kept by id (`mask: builtin:<id>`,
 * docs/masks.md); so is a built-in frame (`frame: builtin:<id>`) with its caption's style, never its text.
 * @param {{elements:any[], info:any, rect:number[], kind:string, name:string}} o
 */
export function extractLayout({ elements, info, rect, kind, name }) {
  const hit = hitRect(info, rect);
  const [rx, ry, rw, rh] = rect;
  const items = [];
  for (const e of elements) {
    if ((e.type !== 'photo' && e.type !== 'text') || e.hidden) continue;
    if (!Number.isFinite(+e.w) || !Number.isFinite(+e.h) || !(e.w > 0) || !(e.h > 0) || !inside(e, hit)) continue;
    const [ox, oy] = elementOrigin(e);
    const it = {
      type: e.type, x: r4((ox - rx) / rw), y: r4((oy - ry) / rh), w: r4(e.w / rw), h: r4(e.h / rh),
    };
    if (num(e.rotation)) it.rotation = r3(num(e.rotation));
    if (typeof e.opacity === 'number' && e.opacity < 1) it.opacity = r4(Math.max(0, e.opacity));
    if (e.locked) it.locked = true;
    if (e.border && num(e.border.width) > 0 && colour(e.border.color)) it.border = { width: r3(Math.min(200, e.border.width)), color: e.border.color };
    if (e.shadow && colour(e.shadow.color)) {
      it.shadow = { x: r3(num(e.shadow.x)), y: r3(num(e.shadow.y)), blur: r3(Math.max(0, num(e.shadow.blur))), color: e.shadow.color };
    }
    if (e.type === 'photo') {
      it.fit = e.fit === 'contain' ? 'contain' : 'fill';
      if (colour(e.fill)) it.fill = e.fill;
      const mk = builtinOf(e.mask);
      if (mk) { it.mask = `builtin:${mk}`; if (e.mask_invert) it.mask_invert = true; }
      const fr = builtinFrameOf(e.overlay);
      if (fr) {
        it.frame = `builtin:${fr}`;
        const c = e.caption;
        if (c && typeof c === 'object') {
          const cap = { size: Math.max(1, Math.min(400, r3(num(c.size, 10)))) };
          if (typeof c.font === 'string' && c.font && c.font.length <= 100) cap.font = c.font;
          if (colour(c.color)) cap.color = c.color;
          if (['left', 'right'].includes(c.align)) cap.align = c.align;
          it.caption = cap;
        }
      }
    } else {
      it.text = textStyleOf(e);
    }
    items.push(it);
  }
  return { name, kind, designed_for: { width: r3(rw), height: r3(rh) }, items };
}

// ------------------------------------------------------------------ apply

function idCounter(elements) {
  let max = 0;
  for (const e of elements) { const m = /^e(\d+)$/.exec(String(e.id)); if (m) max = Math.max(max, +m[1]); }
  return () => `e${++max}`;
}

function buildElement(item, rect, hs, defaults, id, info) {
  const [rx, ry, rw, rh] = rect;
  const base = {
    type: item.type, id, name: null, x: rx + item.x * rw, y: ry + item.y * rh, w: item.w * rw, h: item.h * rh,
    on: null, rotation: num(item.rotation), opacity: typeof item.opacity === 'number' ? item.opacity : 1,
    border: item.border ? { width: item.border.width * hs, color: item.border.color } : null,
    shadow: item.shadow ? { x: item.shadow.x * hs, y: item.shadow.y * hs, blur: item.shadow.blur * hs, color: item.shadow.color } : null,
    locked: !!item.locked, hidden: false, render: 'live', baked: null, _origin: [0, 0],
  };
  let el;
  if (item.type === 'photo') {
    el = {
      ...base, src: null, fit: item.fit === 'contain' ? 'contain' : 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null,
      adjust: { ...ADJ0 }, effect: 'none', redeye: [], mask: null, mask_invert: false, overlay: null, fill: item.fill || null,
    };
  } else {
    const t = item.text || {};
    const st = {
      font: t.font || defaults.font || 'Arial', size: Math.round(num(t.size, 12) * hs * 2) / 2 || 1, color: t.color || defaults.color || '#000000ff',
      bold: !!t.bold, italic: !!t.italic, underline: !!t.underline, strike: !!t.strike, highlight: t.highlight || null,
      letter_spacing: num(t.letter_spacing),
    };
    const pad = paddingOf(t.padding).map((v) => r3(v * hs));
    el = {
      ...base,
      text: [{ align: t.align || 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: { ...st },
        runs: [{ text: t.placeholder || PLACEHOLDER, ...st }] }],
      valign: t.valign || 'top', line_height: t.line_height > 0 ? t.line_height : 'normal', padding: pad,
      fill: t.background || null, overflow: 'visible',
    };
  }
  if (el.border) el.border.width = r3(el.border.width);
  const out = reanchor(roundEl(el), info);
  // A built-in mask is drawn for the new frame's shape; the caller stores the file (ensureMasks) before committing.
  if (item.type === 'photo' && typeof item.mask === 'string' && item.mask.startsWith('builtin:')) {
    const mk = item.mask.slice(8);
    if (maskInfo(mk)) { out.mask = maskPath(mk, out.w, out.h); out.mask_invert = !!item.mask_invert; }
  }
  // A built-in frame is redrawn for the new frame's shape (the caller stores it, ensureOverlays); its caption
  // keeps the layout's style and starts empty.
  if (item.type === 'photo' && typeof item.frame === 'string' && item.frame.startsWith('builtin:') && frameInfo(item.frame.slice(8))) {
    const shadow = out.shadow;
    let f = withFrame(out, item.frame.slice(8));
    if (!item.shadow) f = { ...f, shadow }; // the layout's shadow (or none) wins over the frame's default one
    const c = item.caption;
    if (c && typeof c === 'object') {
      f.caption = {
        ...f.caption, text: '',
        size: Math.max(1, Math.round(num(c.size, f.caption.size) * hs * 2) / 2),
        ...(typeof c.font === 'string' && c.font ? { font: c.font } : {}),
        ...(colour(c.color) ? { color: c.color } : {}),
        align: ['left', 'right'].includes(c.align) ? c.align : 'center',
      };
    }
    return f;
  }
  return out;
}

/**
 * Put a layout on `rect` of a spread.
 *
 * Removes the photo frames and text boxes inside the rect (locked ones, cliparts, shapes and everything outside stay),
 * adds the layout's frames and text boxes on top, and refills the photos the removed frames held, in reading
 * order, into the new frames in reading order. Photos that find no frame are left over (they stay in the book's
 * Photos tab as unused).
 *
 * @param {any} layout
 * @param {{elements:any[], info:any, rect:number[], defaults?:any}} o
 * @returns {{list:any[], ids:string[], hadContent:boolean, removed:number, placed:number, leftover:string[], frames:number}}
 */
export function applyLayout(layout, { elements, info, rect, defaults = {} }) {
  const hit = hitRect(info, rect);
  const old = elements.filter((e) => (e.type === 'photo' || e.type === 'text') && !e.locked && inside(e, hit));
  const oldSet = new Set(old);
  const photos = readingOrder(old.filter((e) => e.type === 'photo' && e.src), (e) => elementOrigin(e), 0.1 * rect[3]).map((e) => e.src);
  const hs = rect[3] / (layout.designed_for?.height > 0 ? layout.designed_for.height : rect[3]);
  const next = idCounter(elements);
  const made = layout.items.map((it) => buildElement(it, rect, hs, defaults, next(), info));
  const frames = readingOrder(made.filter((e) => e.type === 'photo'), (e) => elementOrigin(e), 0.1 * rect[3]);
  let placed = 0;
  for (const f of frames) {
    if (placed >= photos.length) break;
    f.src = photos[placed++];
  }
  return {
    list: [...elements.filter((e) => !oldSet.has(e)), ...made], ids: made.map((e) => e.id),
    hadContent: old.length > 0, removed: old.length, placed, leftover: photos.slice(placed), frames: frames.length,
  };
}
