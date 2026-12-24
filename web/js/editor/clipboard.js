// Copy / cut / paste / duplicate (editor.md §11.8). The clipboard lives in memory and in localStorage
// `pliego.clipboard`, so another tab or another book can paste. Pure placement helpers are exported for the
// tests; the Editor does the file copy between books (POST …/files/copy) and pushes one undo step per paste.

import { elementOrigin } from '../model/geometry.js';
import { reanchor, nextId, centre } from './transform.js';

export const CLIP_KEY = 'pliego.clipboard';
export const PASTE_OFFSET = 5; // mm

let memory = null;

/**
 * Build a clipboard record from selected elements.
 * @param {{pid:string, sid:string, info:any, book:any, elements:any[], media?:Map<string, any>}} o
 */
export function makeClip({ pid, sid, info, book, elements, media }) {
  const els = elements.map((e) => structuredClone(e));
  const paths = new Set(els.flatMap(pathsOf));
  const mediaOut = {};
  if (media) for (const p of paths) if (media.get(p)) mediaOut[p] = media.get(p);
  return {
    pliego_clipboard: 1, pid, sid, spread_type: info?.type || null,
    page: { width: book?.page?.width ?? null, height: book?.page?.height ?? null },
    origins: info?.origins || null, elements: els, media: mediaOut, copied: new Date().toISOString(),
  };
}

export function writeClip(clip) {
  memory = clip;
  try { localStorage.setItem(CLIP_KEY, JSON.stringify(clip)); } catch (e) { console.warn('Clipboard too large for localStorage', e); }
}

/** The newest clipboard (another tab may have copied since). */
export function readClip() {
  try {
    const raw = localStorage.getItem(CLIP_KEY);
    if (raw) {
      const c = JSON.parse(raw);
      if (c && c.pliego_clipboard === 1 && Array.isArray(c.elements)) {
        if (!memory || (c.copied || '') >= (memory.copied || '')) return c;
      }
    }
  } catch { /* ignore */ }
  return memory;
}

/** Project files an element refers to (photos, masks, overlays, fill images). */
export function pathsOf(el) {
  const out = [];
  for (const k of ['src', 'mask', 'overlay']) if (typeof el[k] === 'string' && el[k]) out.push(el[k]);
  const f = el.fill;
  if (f && typeof f === 'object' && f.kind === 'image' && f.image) out.push(f.image);
  return out;
}

/** Rewrite file paths after a cross-book copy. */
export function rewritePaths(el, map) {
  const out = { ...el };
  for (const k of ['src', 'mask', 'overlay']) if (typeof out[k] === 'string' && map[out[k]]) out[k] = map[out[k]];
  if (out.fill && typeof out.fill === 'object' && out.fill.kind === 'image' && map[out.fill.image]) out.fill = { ...out.fill, image: map[out.fill.image] };
  return out;
}

const samePlace = (a, b) => Math.abs(a.x - b.x) < 0.01 && Math.abs(a.y - b.y) < 0.01 && Math.abs(a.w - b.w) < 0.01 && Math.abs(a.h - b.h) < 0.01;
const absBox = (el) => { const [x, y] = elementOrigin(el); return { x, y, w: el.w, h: el.h }; };

/**
 * Turn clipboard elements into new elements for a target spread (new ids, absolute positions, `on` on wrap
 * covers, `x-pha` removed, `baked` removed when the item is live or comes from another book).
 * @param {any} clip
 * @param {{pid:string, sid:string, info:any, elements:any[]}} target
 * @param {{offset?: number|null}} [opts] offset: force this offset (duplicate); default: the §11.8 rule
 * @returns {{elements:any[], becameLive:number}}
 */
export function placePaste(clip, target, opts = {}) {
  const otherBook = clip.pid !== target.pid;
  const sameSpread = !otherBook && clip.sid === target.sid;
  const taken = [];
  let becameLive = 0;
  // Absolute positions first.
  let els = clip.elements.map((src) => {
    const el = structuredClone(src);
    const [ax, ay] = elementOrigin(el);
    const o = el._origin || [0, 0];
    delete el['x-pha'];
    if (otherBook && el.render === 'baked') { el.render = 'live'; becameLive++; }
    if (el.render !== 'baked' || otherBook) el.baked = null;
    else if (el.baked && Array.isArray(el.baked.bbox)) el.baked = { ...el.baked, bbox: [el.baked.bbox[0] + (o[0] || 0), el.baked.bbox[1] + (o[1] || 0), el.baked.bbox[2], el.baked.bbox[3]] };
    el.x = ax; el.y = ay; el._origin = [0, 0]; el.on = null;
    return el;
  });
  // Offsets.
  let ox = 0, oy = 0;
  if (typeof opts.offset === 'number') {
    ox = oy = opts.offset;
  } else if (sameSpread) {
    const existing = target.elements.map(absBox);
    const clash = () => els.some((e) => existing.some((x) => samePlace(x, { x: e.x + ox, y: e.y + oy, w: e.w, h: e.h })));
    let guard = 0;
    while (clash() && guard++ < 200) { ox += PASTE_OFFSET; oy += PASTE_OFFSET; }
  }
  els = els.map((e) => shift(e, ox, oy));
  if (!sameSpread && typeof opts.offset !== 'number') {
    const [TW, TH] = target.info.trim;
    els = els.map((e) => {
      const [cx, cy] = centre(e);
      const nx = Math.min(TW, Math.max(0, cx)), ny = Math.min(TH, Math.max(0, cy));
      return shift(e, nx - cx, ny - cy);
    });
  }
  // Ids and cover anchoring.
  els = els.map((e) => {
    const id = nextId(target.elements, taken);
    taken.push(id);
    const out = reanchor({ ...e, id }, target.info);
    return out;
  });
  return { elements: els, becameLive };
}

function shift(e, dx, dy) {
  if (!dx && !dy) return e;
  const out = { ...e, x: e.x + dx, y: e.y + dy };
  if (out.baked && Array.isArray(out.baked.bbox)) out.baked = { ...out.baked, bbox: [out.baked.bbox[0] + dx, out.baked.bbox[1] + dy, out.baked.bbox[2], out.baked.bbox[3]] };
  return out;
}
