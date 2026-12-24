// Browser-side preflight checks (export.md §8, the items marked "browser"): every font face the renders
// use is registered and loaded in THIS renderer (the worker, or the page in the fallback) before anything
// is drawn, failures become `font_load_failed`; text that does not fit its box becomes `text_overflow`.
// The server's box-based cover items (`split_by_cut`, `cover_hinge`) are re-checked on the drawn pixels and
// withdrawn when nothing visible is split or on the fold (measureBoxItems). No DOM use: runs in the worker.

import { spreadNeeds, LIVE_TYPES, prepareSpread, drawSpread } from '../render/renderer.js';
import { ImageStore } from '../render/images.js';
import { elementCorners } from '../model/geometry.js';
import { loadFaces, faceLoaded } from '../render/fonts.js';
import { layoutText } from '../render/text.js';
import { wantsBaked } from '../render/baked.js';
import { renderScale } from './band-render.js';
import { t } from '../i18n.js';

/** First 30 characters of a text element (PreflightItem.what.text). */
export function textSnippet(el) {
  const t = (el?.text || []).map((p) => (p.runs || []).map((r) => r.text || '').join('')).join(' ').replace(/\s+/g, ' ').trim();
  return t.slice(0, 30);
}

/**
 * The sentence of a browser finding in the interface language. The findings are made in English (the worker has
 * no interface language: it cannot read localStorage), and the dialog shows them through this function.
 * @returns {string|null} null for a finding it does not know
 */
export function browserMessage(it) {
  if (it?.code === 'text_overflow' && it.what) {
    const snip = String(it.what.text || '');
    return t('The text “{text}” on {where} does not fit in its box. Part of it may overlap other things or be cut off.', { text: snip + (snip.length >= 30 ? '…' : ''), where: it.where || '' });
  }
  if (it?.code === 'font_load_failed' && it.value) {
    return t('The font “{font}” could not be loaded. Its text will be printed with another font. To use the right font, install it on this computer, then press Check again.', { font: it.value });
  }
  return null;
}

const item = (o) => ({ source: 'browser', render: null, sid: null, element: null, where: null, what: null, value: null, fix: null, fix_label: null, ...o });

/**
 * Load every face used by the plan's renders and wait for all of them.
 * @returns {Promise<{faces: any[], failed: any[]}>}
 */
export async function loadPlanFonts(project, plan) {
  const faces = new Map();
  for (const r of plan.renders || []) {
    if (!r.doc) continue;
    for (const f of spreadNeeds(project, r.doc, renderScale(r), 'print').faces) faces.set(f.id, f);
  }
  const list = [...faces.values()];
  await loadFaces(list).catch(() => {});
  return { faces: list, failed: list.filter((f) => !faceLoaded(f.id)) };
}

/**
 * Text elements whose laid-out text does not fit their box, per render.
 * Texts drawn from a baked raster and hidden elements are skipped.
 */
export function overflowItems(project, plan) {
  const out = [];
  for (const r of plan.renders || []) {
    for (const el of r.doc?.spread?.elements || []) {
      if (!el || el.hidden || el.type !== 'text' || !LIVE_TYPES.has(el.type) || wantsBaked(el)) continue;
      if (!(el.w > 0 && el.h > 0)) continue;
      let lay;
      try { lay = layoutText(project, el); } catch { continue; }
      if (!lay.overflow) continue;
      const snip = textSnippet(el);
      out.push(item({ code: 'text_overflow', level: 'warning', render: r.n, sid: r.sid, element: el.id, where: r.label,
        what: { type: 'text', text: snip },
        message: `The text “${snip}${snip.length >= 30 ? '…' : ''}” on ${r.label} does not fit in its box. Part of it may overlap other things or be cut off.` }));
    }
  }
  return out;
}

/**
 * All browser checks for a plan: fonts first (so text layout uses the real faces), then overflow, then the
 * box-based server items measured on the drawn pixels (measureBoxItems).
 * @param {any} project
 * @param {any} plan
 * @param {{makeStore?: () => any}} [opts] makeStore: the image store for the pixel measurements
 * @returns {Promise<{items: any[], dismissed: any[]}>} items: PreflightItems with source "browser";
 *   dismissed: server items withdrawn ({code, render, element})
 */
export async function browserChecks(project, plan, { makeStore = null } = {}) {
  const { failed } = await loadPlanFonts(project, plan);
  const items = [];
  const seen = new Set();
  for (const f of failed) {
    if (seen.has(f.family)) continue;
    seen.add(f.family);
    items.push(item({ code: 'font_load_failed', level: 'warning', value: f.family,
      message: `The font “${f.family}” could not be loaded. Its text will be printed with another font. To use the right font, install it on this computer, then press Check again.` }));
  }
  items.push(...overflowItems(project, plan));
  let dismissed = [];
  try {
    dismissed = await measureBoxItems(project, plan, makeStore || (() => new ImageStore(project.id)));
  } catch (e) {
    console.warn('Measuring the cover elements failed; the box-based findings stay.', e);
  }
  return { items, dismissed };
}

// ------------------------------------------------------------------ visible content (export verification UX-F1)

/** Server items decided on element boxes that the browser re-checks on the drawn pixels. Only "Good to know"
 *  items: withdrawing one never changes whether the export needs a confirmation (Go enforces the same list). */
export const MEASURED_CODES = new Set(['split_by_cut', 'cover_hinge']);
/** Least visible width (target mm) that counts as "on" a piece or a hinge, as Go's box rule (> 0.5 mm). */
const MIN_MM = 0.5;
/** A pixel is changed by the element when a channel differs by more than this. */
const DIFF = 24;

function canvas2d(w, h) {
  const c = typeof OffscreenCanvas !== 'undefined' ? new OffscreenCanvas(w, h) : Object.assign(document.createElement('canvas'), { width: w, height: h });
  return c.getContext('2d', { willReadFrequently: true });
}

/** The x range [a, b) in target mm of each output piece of a render. */
export function pieceRanges(render) {
  const [W] = render.px, [Wmm] = render.mm;
  return (render.outputs || []).map((o) => (Array.isArray(o.mm_rect) && o.mm_rect.length === 4
    ? [o.mm_rect[0], o.mm_rect[0] + o.mm_rect[2]]
    : [o.rect[0] * Wmm / W, (o.rect[0] + o.rect[2]) * Wmm / W]));
}

/**
 * Columns of a render (in target mm) where an element visibly changes the drawn picture: the render's doc is
 * drawn over the element's box with and without the element and the two are compared, so a white frame on a
 * white background, the empty part of a text box or a transparent margin do not count, and parts covered by
 * other elements do not either.
 * @returns {Promise<{x0: number, step: number, cols: Uint8Array} | null>} cols[i] = 1 when column i (centred at
 *   x0 + (i + 0.5)·step mm) shows the element
 */
export async function visibleColumns(project, render, eid, store, { maxPx = 2000, perMM = 8 } = {}) {
  const doc = render.doc;
  const els = doc?.spread?.elements || [];
  const el = els.find((e) => e && e.id === eid);
  if (!el || el.hidden) return null;
  const [ax, ay, aw, ah] = render.area;
  const [Wmm, Hmm] = render.mm;
  const kx = Wmm / aw, ky = Hmm / ah;
  const pts = elementCorners(el).map(([x, y]) => [(x - ax) * kx, (y - ay) * ky]);
  const margin = 4; // shadows
  const rx0 = Math.max(0, Math.min(...pts.map((p) => p[0])) - margin), rx1 = Math.min(Wmm, Math.max(...pts.map((p) => p[0])) + margin);
  const ry0 = Math.max(0, Math.min(...pts.map((p) => p[1])) - margin), ry1 = Math.min(Hmm, Math.max(...pts.map((p) => p[1])) + margin);
  if (!(rx1 > rx0 && ry1 > ry0)) return { x0: rx0, step: 1, cols: new Uint8Array(0) };
  const s = Math.min(perMM, maxPx / (rx1 - rx0), maxPx / (ry1 - ry0));
  const cw = Math.max(1, Math.ceil((rx1 - rx0) * s)), ch = Math.max(1, Math.ceil((ry1 - ry0) * s));
  await prepareSpread(project, doc, store, { scale: kx * s, quality: 'screen' });
  const draw = (d) => {
    const ctx = canvas2d(cw, ch);
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, cw, ch);
    ctx.setTransform(kx * s, 0, 0, ky * s, (-ax * kx - rx0) * s, (-ay * ky - ry0) * s);
    drawSpread(ctx, project, d, store, { clip: 'bleed', placeholders: false, quality: 'screen' });
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    const data = ctx.getImageData(0, 0, cw, ch).data;
    ctx.canvas.width = 1; ctx.canvas.height = 1;
    return data;
  };
  const withEl = draw(doc);
  const without = draw({ ...doc, spread: { ...doc.spread, elements: els.map((e) => (e && e.id === eid ? { ...e, hidden: true } : e)) } });
  const cols = new Uint8Array(cw);
  for (let y = 0; y < ch; y++) {
    for (let x = 0; x < cw; x++) {
      if (cols[x]) continue;
      const i = (y * cw + x) * 4;
      if (Math.abs(withEl[i] - without[i]) > DIFF || Math.abs(withEl[i + 1] - without[i + 1]) > DIFF || Math.abs(withEl[i + 2] - without[i + 2]) > DIFF) cols[x] = 1;
    }
  }
  return { x0: rx0, step: 1 / s, cols };
}

/** Visible width (mm) of measured columns inside [a, b). */
export function visibleWidth(v, a, b) {
  let n = 0;
  for (let i = 0; i < v.cols.length; i++) {
    if (!v.cols[i]) continue;
    const x = v.x0 + (i + 0.5) * v.step;
    if (x >= a && x < b) n++;
  }
  return n * v.step;
}

/**
 * Re-check the plan's box-based items (MEASURED_CODES) on the drawn pixels. An element whose box crosses a
 * cut but whose visible content lies in one piece is not split; a text whose box reaches the strip next to the
 * spine while its letters do not is not on the fold.
 * @returns {Promise<{code: string, render: number, element: string}[]>} the items to withdraw
 */
export async function measureBoxItems(project, plan, makeStore) {
  const todo = (plan.preflight || []).filter((i) => MEASURED_CODES.has(i.code) && i.render != null && i.element);
  if (!todo.length) return [];
  const out = [];
  const byRender = new Map();
  for (const it of todo) {
    if (!byRender.has(it.render)) byRender.set(it.render, []);
    byRender.get(it.render).push(it);
  }
  for (const [n, list] of byRender) {
    const r = (plan.renders || []).find((x) => x.n === n);
    if (!r?.doc) continue;
    const store = makeStore();
    try {
      const cache = new Map();
      for (const it of list) {
        let v = cache.get(it.element);
        if (v === undefined) {
          try { v = await visibleColumns(project, r, it.element, store); } catch (e) { console.warn('visibleColumns', it.element, e); v = null; }
          cache.set(it.element, v);
        }
        if (!v) continue; // not measurable: keep the item
        let keep = true;
        if (it.code === 'split_by_cut') {
          keep = pieceRanges(r).filter(([a, b]) => visibleWidth(v, a, b) > MIN_MM).length > 1;
        } else if (it.code === 'cover_hinge') {
          keep = (r.guides?.hinges || []).some(([x, w]) => visibleWidth(v, x, x + w) > MIN_MM);
        }
        if (!keep) out.push({ code: it.code, render: it.render, element: it.element });
      }
    } finally {
      store.dispose?.();
    }
  }
  return out;
}
