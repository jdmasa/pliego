// Reference planner for the print export (export.md §3–§8), used ONLY by the development mock
// (web/dev/mock-export.js) and by the browser checks (web/test/export-test.js). NOT embedded in the binary.
//
// The authoritative implementation is Go (internal/export): the UI never computes geometry, it draws the
// mapped docs of the plan it receives (export.md §2 "single source of geometry"). This file mirrors the
// contract so the dialog, the worker and the band renderer can be built and tested before the Go side
// exists, and so the worked examples of export.md §7 are checked in the browser too. When this file and
// the Go planner disagree, export.md decides.

import { cropWindow, turnedSize } from '../js/model/crop.js';
import { normPadding } from '../js/render/text.js';

// ---------------------------------------------------------------- presets (export.md §3.3)

const FOTOLIBRO = {
  name: 'Fotolibro 20x15, Tapa dura laminada mate',
  measured: '2026-12-16, FotoPrix web editor rulers, ±1 mm',
  pages: { min: 26, max: 170, step: 2 },
  inner: { width: 400, height: 150, source_area: 'bleed', safety: { outer: 5, gutter: 10 } },
  cover: { height: 153, back: 189.5, hinge: 18, front: 189.5, spine: { base: 9.1, per_page: 0.0347, round: 0.1 },
    logo: { rect: [93, 138, 21, 7], margin: 2 }, reference: { sheet: [485, 193] } },
};
const PROBOOK = {
  name: 'ProBook 21x21, Tapa Dura laminada mate',
  measured: '2026-12-16, FotoPrix web editor rulers, ±1 mm; spine confirmed at 50 pages',
  pages: { min: 40, max: 60, step: 2 },
  inner: { width: 420, height: 202, source_area: 'bleed', safety: { outer: 4, gutter: 0 } },
  cover: { height: 208.5, back: 200.5, hinge: 18, front: 200.5, spine: { base: 6.0, per_page: 0.475, round: 0.1 },
    logo: { rect: [99, 194, 20, 7], margin: 2 }, reference: { sheet: [538.5, 242.5] } },
};
const generic = (id, name, notes, book, layouts, endpapers) => ({
  id, name, provider: '', notes, suggest_for: [], target: 'book', book,
  formats: ['tiff', 'png', 'jpeg'], format: 'tiff', dpi: 300, cover_layouts: layouts, cover_layout: layouts[0], cover_hinges: false,
  endpapers_options: endpapers, endpapers: endpapers[0],
});
const fotoprix = (id, name, notes, suggest, product) => ({
  id, name, provider: 'FotoPrix web', notes, suggest_for: suggest, target: 'product', product,
  formats: ['png', 'jpeg'], format: 'png', dpi: 300, cover_layouts: ['one', 'three', 'none'], cover_layout: 'one', cover_hinges: true,
  endpapers_options: ['skip', 'inner'], endpapers: 'skip', mappings: ['auto', 'adapt', 'fill', 'fit'], mapping: 'auto',
});

/** GET /api/export-presets (mock): the table of export.md §3.3. */
export const PRESETS = {
  version: 1,
  presets: [
    generic('generic-bleed', 'Generic: spreads with bleed', "The book's own size, bleed included. One image per double page, the cover in one piece. For any print shop.",
      { area: 'bleed', single_pages: false }, ['one', 'three', 'none'], ['sheet', 'page', 'skip']),
    generic('generic-trim', 'Generic: spreads without bleed', "The book's own size, cut exactly at the page edge (no bleed).",
      { area: 'trim', single_pages: false }, ['one', 'three', 'none'], ['sheet', 'page', 'skip']),
    generic('generic-pages', 'Generic: single pages', 'Every page as its own image, with bleed on all four sides. The cover as back, spine and front.',
      { area: 'bleed', single_pages: true }, ['three', 'one', 'none'], ['page', 'sheet', 'skip']),
    fotoprix('fotoprix-fotolibro-20x15', 'FotoPrix web – Fotolibro 20x15 (Tapa dura laminada mate)',
      "Sizes measured in the FotoPrix web editor (about ±1 mm). FotoPrix accepts PNG and JPEG. Check the result with FotoPrix's 'Vista Previa' before ordering.",
      ['Fotolibro Plus 20x15', 'Fotolibro 20x15'], FOTOLIBRO),
    fotoprix('fotoprix-probook-21x21', 'FotoPrix web – ProBook 21x21 (Tapa Dura laminada mate)',
      'Sizes measured in the FotoPrix web editor (about ±1 mm; the page height 20.2 cm is not confirmed yet). Lay-flat pages: no gutter. FotoPrix accepts PNG and JPEG.',
      ['ProBook 19x19', 'ProBook'], PROBOOK),
  ],
};

// ---------------------------------------------------------------- numbers (export.md §5.1)

export const r6 = (v) => Math.round(v * 1e6) / 1e6;
/** Pixels for mm at dpi, half up (format §9.7). */
export const mmPx = (mm, dpi) => Math.floor(r6(mm) * dpi / 25.4 + 0.5);
const roundHalfUp = (v) => Math.floor(v + 0.5);
const clone = (v) => (v == null ? v : JSON.parse(JSON.stringify(v)));

/** Spine width in mm for a target page count (§3.2): fixed override, else round_to(base + per_page × pages). */
export function spineFor(product, pages, spineMm = null) {
  if (spineMm != null) return +spineMm;
  const s = product.cover.spine;
  const v = s.base + s.per_page * pages;
  const r = s.round || 0;
  return r > 0 ? r6(Math.floor(v / r + 0.5 + 1e-9) * r) : r6(v);
}

export class PlanError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code; }
}

/** Fill missing keys from the preset and validate (export.md §4). */
export function normalizeSettings(raw, presets = PRESETS.presets) {
  const r = raw || {};
  const preset = presets.find((p) => p.id === r.preset);
  if (!preset) throw new PlanError(400, 'bad_request', `Unknown export preset “${r.preset}”.`);
  const product = preset.target === 'product';
  const s = {
    preset: preset.id,
    format: r.format ?? preset.format,
    dpi: r.dpi ?? preset.dpi,
    mapping: product ? (r.mapping ?? preset.mapping) : null,
    cover_layout: r.cover_layout ?? preset.cover_layout,
    cover_hinges: r.cover_hinges ?? preset.cover_hinges,
    endpapers: r.endpapers ?? preset.endpapers,
    add_blank_spreads: r.add_blank_spreads ?? 0,
    spine_mm: r.spine_mm ?? null,
    edge_tolerance: r.edge_tolerance ?? 0.5,
    only: r.only ?? null,
    book: product ? null : { ...preset.book, ...(r.book || {}) },
    product: product ? clone(r.product ?? preset.product) : null,
  };
  const bad = (m) => { throw new PlanError(400, 'bad_request', m); };
  if (!preset.formats.includes(s.format)) bad(`Format “${s.format}” is not offered by this preset.`);
  if (!Number.isInteger(s.dpi) || s.dpi < 72 || s.dpi > 1200) bad('The resolution must be a whole number from 72 to 1200 dpi.');
  if (product && !preset.mappings.includes(s.mapping)) bad(`Unknown mapping “${s.mapping}”.`);
  if (!preset.cover_layouts.includes(s.cover_layout)) bad(`Unknown cover layout “${s.cover_layout}”.`);
  if (!preset.endpapers_options.includes(s.endpapers)) bad(`Endpapers “${s.endpapers}” are not offered by this preset.`);
  if (!Number.isInteger(s.add_blank_spreads) || s.add_blank_spreads < 0 || s.add_blank_spreads > 100) bad('Extra blank double pages: 0 to 100.');
  if (!product && s.add_blank_spreads) bad('Extra blank double pages are only for provider products.');
  if (s.spine_mm != null && (!product || !(s.spine_mm >= 0 && s.spine_mm <= 200))) bad('The fixed spine must be 0 to 200 mm.');
  if (!(s.edge_tolerance >= 0 && s.edge_tolerance <= 5)) bad('Edge tolerance: 0 to 5 mm.');
  if (product) {
    const p = s.product;
    const pos = (v) => typeof v === 'number' && v > 0;
    const nn = (v) => typeof v === 'number' && v >= 0;
    if (!p || !p.inner || !p.cover || !p.pages) bad('Product measurements are incomplete.');
    if (!(p.inner.width >= 20 && p.inner.width <= 2000 && p.inner.height >= 20 && p.inner.height <= 2000)) bad('Page canvas: 20 to 2000 mm.');
    if (!(p.cover.height >= 20 && p.cover.height <= 1000)) bad('Cover height: 20 to 1000 mm.');
    if (![p.cover.back, p.cover.front, p.cover.spine?.base, p.pages.min, p.pages.max, p.pages.step].every(pos)) bad('Every product length must be greater than 0.');
    if (![p.cover.hinge, p.inner.safety?.outer ?? 0, p.inner.safety?.gutter ?? 0, p.cover.spine?.per_page ?? 0].every(nn)) bad('Hinges, safety bands and the spine growth cannot be negative.');
    if ((p.inner.safety?.outer ?? 0) * 2 >= Math.min(p.inner.width, p.inner.height) || (p.inner.safety?.gutter ?? 0) >= p.inner.width / 2) bad('The safety bands are larger than half the page.');
  }
  return { settings: s, preset };
}

// ---------------------------------------------------------------- element geometry (format §3, §9.2)

const DEG = Math.PI / 180;

/** Corners of a box [x, y, w, h] rotated clockwise by `rot` degrees about its centre. */
function corners(x, y, w, h, rot) {
  const cx = x + w / 2, cy = y + h / 2, c = Math.cos(rot * DEG), s = Math.sin(rot * DEG);
  return [[-w / 2, -h / 2], [w / 2, -h / 2], [w / 2, h / 2], [-w / 2, h / 2]].map(([dx, dy]) => [cx + dx * c - dy * s, cy + dx * s + dy * c]);
}
function bboxOf(pts) {
  const xs = pts.map((p) => p[0]), ys = pts.map((p) => p[1]);
  return [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)];
}
/** Rotated bbox [x0, y0, x1, y1] of an element in spread space (with _origin). */
export function elementBox(el) {
  const o = el._origin || [0, 0];
  return bboxOf(corners((+el.x || 0) + (o[0] || 0), (+el.y || 0) + (o[1] || 0), +el.w || 0, +el.h || 0, +el.rotation || 0));
}
/** Content box (box minus padding) of a text element, rotated with the element, as a bbox. */
function contentBox(el) {
  const o = el._origin || [0, 0];
  const [pt, pr, pb, pl] = normPadding(el.padding);
  const x0 = (+el.x || 0) + (o[0] || 0), y0 = (+el.y || 0) + (o[1] || 0), w = +el.w || 0, h = +el.h || 0;
  const cx = x0 + w / 2, cy = y0 + h / 2, c = Math.cos((+el.rotation || 0) * DEG), s = Math.sin((+el.rotation || 0) * DEG);
  const lx0 = pl - w / 2, ly0 = pt - h / 2, lx1 = w / 2 - pr, ly1 = h / 2 - pb;
  return bboxOf([[lx0, ly0], [lx1, ly0], [lx1, ly1], [lx0, ly1]].map(([dx, dy]) => [cx + dx * c - dy * s, cy + dx * s + dy * c]));
}

const isBakedRaster = (el) => String(el.type || '').startsWith('x-') || (el.render === 'baked' && !!el.baked?.file);

/** Growth rule 1–2 of §5.2: may this element grow at all? */
export function canGrow(el) {
  if (!el || el.hidden || isBakedRaster(el)) return false;
  const ok = el.type === 'photo' || (el.type === 'shape' && (el.shape ?? 'rect') === 'rect') || (el.type === 'image' && el.fit === 'fill');
  if (!ok) return false;
  const r = (((+el.rotation || 0) % 90) + 90) % 90;
  return r < 0.01 || r > 89.99;
}

/**
 * Edge growth (§5.2 rules 3–4). `src` = rotated bbox in SOURCE coords, `dx` = horizontal shift into virtual
 * space (cover panels; 0 for spreads). Returns the new unrotated box {x, y, w, h} in virtual coords, or null.
 */
export function growBox(el, src, dx, { TW, TH, tol, gaps, V, sides = { L: true, R: true, T: true, B: true } }) {
  const touch = { L: src[0] <= tol, T: src[1] <= tol, R: src[2] >= TW - tol, B: src[3] >= TH - tol };
  let x0 = src[0] + dx, y0 = src[1], x1 = src[2] + dx, y1 = src[3];
  let grew = false;
  if (sides.L && touch.L && gaps.L > 0.01) { x0 = Math.min(x0 - gaps.L, V[0]); grew = true; }
  if (sides.T && touch.T && gaps.T > 0.01) { y0 = Math.min(y0 - gaps.T, V[1]); grew = true; }
  if (sides.R && touch.R && gaps.R > 0.01) { x1 = Math.max(x1 + gaps.R, V[0] + V[2]); grew = true; }
  if (sides.B && touch.B && gaps.B > 0.01) { y1 = Math.max(y1 + gaps.B, V[1] + V[3]); grew = true; }
  if (!grew) return null;
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2;
  const quarter = ((Math.round((+el.rotation || 0) / 90) % 2) + 2) % 2;
  const w = quarter ? y1 - y0 : x1 - x0, h = quarter ? x1 - x0 : y1 - y0;
  return { x: r6(cx - w / 2), y: r6(cy - h / 2), w: r6(w), h: r6(h) };
}

// ---------------------------------------------------------------- mappings (§5.2, §5.5)

/**
 * Map a spread-like doc onto a canvas Wt × Ht mm (§5.2).
 * @returns {{k:number, V:number[], mode:string, gaps:any, spread:any, grown:string[]}}
 */
export function mapSpread(doc, A, Wt, Ht, mapping, tol, { sides, grow = true } = {}) {
  const [Ax, Ay, Aw, Ah] = A;
  const kFit = Math.min(Wt / Aw, Ht / Ah), kFill = Math.max(Wt / Aw, Ht / Ah);
  const k = mapping === 'fill' ? kFill : kFit;
  let mode = mapping;
  if (mapping === 'auto') mode = Math.abs((Wt / Ht) / (Aw / Ah) - 1) <= 0.002 ? 'scale' : 'adapt';
  const Vw = Wt / k, Vh = Ht / k;
  const V = [r6(Ax - (Vw - Aw) / 2), r6(Ay - (Vh - Ah) / 2), r6(Vw), r6(Vh)];
  const gaps = { L: (Vw - Aw) / 2, R: (Vw - Aw) / 2, T: (Vh - Ah) / 2, B: (Vh - Ah) / 2 };
  const grown = [];
  let spread = doc.spread;
  if (spread && grow && (mode === 'adapt' || mode === 'scale')) {
    const [TW, TH] = doc.info.trim;
    spread = { ...spread, elements: (spread.elements || []).map((el) => {
      if (!canGrow(el)) return el;
      const nb = growBox(el, elementBox(el), 0, { TW, TH, tol, gaps, V, sides });
      if (!nb) return el;
      grown.push(el.id);
      return { ...el, ...nb, _origin: [0, 0] };
    }) };
  }
  return { k, V, mode, gaps, spread, grown };
}

/** Panel of a cover element (§5.5 assignment). */
export function coverPanel(el, cw, s) {
  if (el.on === 'back' || el.on === 'spine' || el.on === 'front') return el.on;
  const bb = elementBox(el);
  const TW = 2 * cw + s;
  const ovBack = Math.min(bb[2], cw) - Math.max(bb[0], 0);
  const ovFront = Math.min(bb[2], TW) - Math.max(bb[0], cw + s);
  if (ovBack > 0.5 && ovFront > 0.5) return 'whole';
  const cx = (bb[0] + bb[2]) / 2;
  if (cx <= cw) return 'back';
  if (cx <= cw + s) return 'spine';
  return 'front';
}

/**
 * Re-lay a wrap cover by panel onto the product's white area (§5.5).
 * @param {any} doc source cover doc; panels from info.pages
 * @param {{B:number,H:number,S:number,F:number,Ht:number}} t target white area
 */
export function mapCover(doc, t, tol) {
  const pages = doc.info.pages || [];
  const back = pages.find((p) => p.role === 'back-cover')?.rect, spine = pages.find((p) => p.role === 'spine')?.rect;
  const cw = back[2], ch = back[3], s = spine ? spine[2] : 0;
  const TW = 2 * cw + s;
  const { B, H, S, F, Ht } = t;
  const Wt = B + 2 * H + S + F;
  const k = Ht / ch;
  const Vw = Wt / k, Vh = Ht / k;
  const V = [0, 0, r6(Vw), r6(Vh)];
  const mids = { back: (B + H) / 2, spine: B + H + S / 2, front: (B + H + S + Wt) / 2 };
  const src = { back: cw / 2, spine: cw + s / 2, front: cw + s + cw / 2 };
  const delta = {
    back: mids.back / k - src.back, spine: mids.spine / k - src.spine, front: mids.front / k - src.front,
    whole: (Wt / 2) / k - TW / 2,
  };
  const gL = delta.back, gR = Vw - (TW + delta.front);
  const grown = [];
  const panels = {};
  const elements = (doc.spread?.elements || []).map((el) => {
    const p = coverPanel(el, cw, s);
    panels[el.id] = p;
    const d = delta[p];
    const o = el._origin || [0, 0];
    const out = { ...el, x: r6((+el.x || 0) + (o[0] || 0) + d), y: r6((+el.y || 0) + (o[1] || 0)), _origin: [0, 0] };
    if (el.baked && Array.isArray(el.baked.bbox)) {
      const bb = el.baked.bbox;
      out.baked = { ...el.baked, bbox: [r6(bb[0] + (o[0] || 0) + d), r6(bb[1] + (o[1] || 0)), bb[2], bb[3]] };
    }
    if (canGrow(el)) {
      const gaps = { L: p === 'back' || p === 'whole' ? gL : 0, R: p === 'front' || p === 'whole' ? gR : 0, T: 0, B: 0 };
      const nb = growBox(el, elementBox(el), d, { TW, TH: ch, tol, gaps, V });
      if (nb) { grown.push(el.id); Object.assign(out, nb); }
    }
    return out;
  });
  const z = (a, b, role, label) => ({ role, label, number: null, rect: [r6(a / k), 0, r6((b - a) / k), r6(Vh)], safe: 0 });
  const info = {
    ...doc.info, type: 'cover', trim: [r6(Vw), r6(Vh)], bleed: 0, bleed_box: V,
    pages: [z(0, B + H, 'back-cover', 'Back cover'), z(B + H, B + H + S, 'spine', 'Spine'), z(B + H + S, Wt, 'front-cover', 'Front cover')],
    folds: [r6((B + H) / k), r6((B + H + S) / k)],
    origins: { back: [0, 0], spine: [r6((B + H) / k), 0], front: [r6((B + H + S) / k), 0] },
  };
  return { k, V, Wt, delta, gaps: { L: gL, R: gR }, spread: doc.spread ? { ...doc.spread, elements } : null, info, grown, panels, cw, s, ch };
}

/** Cover pieces (§6): column ranges [x0, x1) of the cover render. */
export function coverPieces(layout, Wpx, Hpx, Wt, cuts) {
  const X = (x) => roundHalfUp(x * Wpx / Wt);
  if (layout === 'one') return [{ piece: 'whole', rect: [0, 0, Wpx, Hpx], mm: [0, Wt] }];
  // cuts = {back: [x0, x1], spine: [x0, x1], front: [x0, x1]} in target mm
  return ['back', 'spine', 'front'].map((p) => {
    const [a, b] = cuts[p];
    const x0 = a <= 0 ? 0 : X(a), x1 = b >= Wt ? Wpx : X(b);
    return { piece: p, rect: [x0, 0, x1 - x0, Hpx], mm: [a, b] };
  });
}

// ---------------------------------------------------------------- the plan (§9.3)

function fnv(s) {
  let h1 = 0x811c9dc5, h2 = 0x1234567;
  for (let i = 0; i < s.length; i++) { h1 = Math.imul(h1 ^ s.charCodeAt(i), 16777619); h2 = Math.imul(h2 + s.charCodeAt(i), 2654435761); }
  return ((h1 >>> 0).toString(16).padStart(8, '0') + (h2 >>> 0).toString(16).padStart(8, '0')).slice(0, 16);
}

const EXT = { tiff: 'tif', png: 'png', jpeg: 'jpg' };
const cm1 = (mm) => (mm / 10).toFixed(1);

function textOf(el) {
  if (el.type !== 'text') return null;
  const t = (el.text || []).map((p) => (p.runs || []).map((r) => r.text || '').join('')).join(' ').replace(/\s+/g, ' ').trim();
  return t.slice(0, 30);
}
function itemName(el) {
  if (el.type === 'text') return `the text “${textOf(el)}${textOf(el).length >= 30 ? '…' : ''}”`;
  if (el.type === 'photo') return 'a photo';
  if (el.type === 'shape') return 'a coloured shape';
  return 'a picture';
}
const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1);

/**
 * Compute the plan for a project (export.md §5–§9).
 * @param {{project:any, docs:Map<string, any>, settings:any, presets?:any[]}} args docs: sid → spread response
 *   ({id, rev, info, spread}); an unreadable spread is {id, info, spread: null, error}
 */
export function buildPlan({ project, docs, settings: raw, presets = PRESETS.presets }) {
  const { settings: s, preset } = normalizeSettings(raw, presets);
  const book = project.book || {};
  const pw = book.page.width, ph = book.page.height, b = book.page.bleed || 0;
  const dpi = s.dpi, tol = s.edge_tolerance, ext = EXT[s.format];
  const isProduct = preset.target === 'product';
  const P = s.product;
  const infos = new Map((project.spreads || []).map((x) => [x.id, x]));
  const listed = (book.spreads || []).filter((sid) => infos.has(sid));
  const docOf = (sid) => docs.get(sid) || { id: sid, info: infos.get(sid), spread: null, error: { message: 'not loaded' } };
  const typeOf = (sid) => infos.get(sid).type;
  const coverSid = listed.find((sid) => typeOf(sid) === 'cover') || null;
  const endF = listed.find((sid) => typeOf(sid) === 'endpaper-front') || null;
  const endB = listed.find((sid) => typeOf(sid) === 'endpaper-back') || null;
  const inner = listed.filter((sid) => typeOf(sid) === 'pages');
  const preflight = [];
  const add = (it) => preflight.push({ source: 'server', render: null, sid: null, element: null, where: null, what: null, value: null, fix: null, fix_label: null, ...it });

  const endpapersExported = s.endpapers === 'skip' ? [] : [endF, endB].filter(Boolean);
  const N = isProduct ? s.add_blank_spreads : 0;
  const Pt = 2 * inner.length + 2 * N + (s.endpapers === 'inner' ? 2 * endpapersExported.length : 0);
  const spine = isProduct ? spineFor(P, Pt, s.spine_mm) : (project.geometry?.spine ?? null);

  /** @type {any[]} */
  const renders = [];
  const pushRender = (r) => { renders.push(r); return r; };
  const innerMode = { label: null, k: null };

  // ---- cover
  let coverRender = null;
  if (s.cover_layout !== 'none' && coverSid) {
    const doc = docOf(coverSid);
    const info = doc.info;
    if (isProduct && (book.cover?.layout ?? 'wrap') === 'wrap' && doc.spread) {
      const t = { B: P.cover.back, H: P.cover.hinge, S: spine, F: P.cover.front, Ht: P.cover.height };
      const m = mapCover(doc, t, tol);
      const Wt = r6(m.Wt), Ht = t.Ht;
      const px = [mmPx(Wt, dpi), mmPx(Ht, dpi)];
      const { B, H, S } = t;
      const cuts = s.cover_hinges
        ? { back: [0, B + H], spine: [B + H, B + H + S], front: [B + H + S, Wt] }
        : { back: [0, B], spine: [B + H, B + H + S], front: [B + 2 * H + S, Wt] };
      coverRender = pushRender({ kind: 'cover', sid: coverSid, label: 'Cover', mode: 'panels', px, mm: [Wt, Ht], k: m.k, area: m.V,
        doc: { id: coverSid, rev: doc.rev, info: m.info, spread: m.spread },
        _pieces: coverPieces(s.cover_layout, px[0], px[1], Wt, cuts), _map: m,
        guides: { safety: [], gutter: null, folds: [r6(B + H), r6(B + H + S)], hinges: [[B, H], [r6(B + H + S), H]],
          cuts: s.cover_layout === 'three' ? (s.cover_hinges ? [r6(B + H), r6(B + H + S)] : [B, r6(B + H), r6(B + H + S), r6(B + 2 * H + S)]) : [],
          logo: P.cover.logo?.rect || null } });
      add({ code: 'cover_relayout', level: 'info', render: 0, sid: coverSid, where: 'Cover',
        message: `The cover is rearranged for the new size: back cover, spine and front cover each keep their content. The spine is ${(spine / 10).toFixed(2)} cm (for ${Pt} pages).` });
    } else if (isProduct && doc.spread) {
      // one-piece cover (or no wrap): mapped as a whole, A = trim (§5.5)
      const t = { Wt: P.cover.back + 2 * P.cover.hinge + spine + P.cover.front, Ht: P.cover.height };
      const m = mapSpread(doc, [0, 0, info.trim[0], info.trim[1]], t.Wt, t.Ht, s.mapping, tol);
      const px = [mmPx(t.Wt, dpi), mmPx(t.Ht, dpi)];
      coverRender = pushRender({ kind: 'cover', sid: coverSid, label: 'Cover', mode: m.mode, px, mm: [r6(t.Wt), t.Ht], k: m.k, area: m.V,
        doc: { id: coverSid, rev: doc.rev, info: { ...info, bleed_box: m.V }, spread: m.spread },
        _pieces: coverPieces('one', px[0], px[1], t.Wt), guides: { safety: [], gutter: null, folds: [], hinges: [], cuts: [], logo: P.cover.logo?.rect || null } });
      add({ code: 'cover_one_piece', level: 'info', render: 0, sid: coverSid, where: 'Cover',
        message: "This book's cover is one piece without a spine. It is scaled as a whole; check the spine area." });
    } else {
      // book preset (or unreadable cover): identity
      const A = s.book?.area === 'trim' ? [0, 0, info.trim[0], info.trim[1]] : spreadBox(info);
      const px = [mmPx(A[2], dpi), mmPx(A[3], dpi)];
      const back = (info.pages || []).find((p) => p.role === 'back-cover')?.rect, sp = (info.pages || []).find((p) => p.role === 'spine')?.rect;
      const cw = back ? back[2] : info.trim[0] / 2, ss = sp ? sp[2] : 0;
      const c1 = cw - A[0], c2 = cw + ss - A[0];
      coverRender = pushRender({ kind: 'cover', sid: coverSid, label: 'Cover', mode: 'identity', px, mm: [r6(A[2]), r6(A[3])], k: 1, area: A,
        doc: { id: coverSid, rev: doc.rev, info: doc.info, spread: doc.spread },
        _pieces: coverPieces(s.cover_layout, px[0], px[1], A[2], { back: [0, c1], spine: [c1, c2], front: [c2, A[2]] }),
        guides: { safety: [], gutter: null, folds: [r6(c1), r6(c2)], hinges: [], cuts: s.cover_layout === 'three' ? [r6(c1), r6(c2)] : [], logo: null } });
    }
  } else if (isProduct && !coverSid) {
    add({ code: 'no_cover', level: 'info', message: 'This book has no cover. Make the cover in FotoPrix.' });
  }

  // ---- inner canvas helper
  const innerRender = (kind, sid, doc, label, A, opts = {}) => {
    if (isProduct) {
      const Wt = P.inner.width, Ht = P.inner.height;
      const m = mapSpread(doc, A, Wt, Ht, s.mapping, tol, opts);
      innerMode.label = innerMode.label || m.mode; innerMode.k = innerMode.k ?? m.k; innerMode.A = innerMode.A || A; innerMode.gaps = innerMode.gaps || m.gaps;
      const o = P.inner.safety?.outer || 0, g = P.inner.safety?.gutter || 0;
      const info = opts.printable ? { ...doc.info, bleed_box: opts.printable(m.V) } : { ...doc.info, bleed_box: m.V };
      return { kind, sid, label, mode: m.mode, px: [mmPx(Wt, dpi), mmPx(Ht, dpi)], mm: [Wt, Ht], k: m.k, area: m.V,
        doc: { id: doc.id, rev: doc.rev, info, spread: m.spread }, _grown: m.grown,
        guides: { safety: o > 0 ? [[0, 0, Wt, o], [0, Ht - o, Wt, o], [0, 0, o, Ht], [Wt - o, 0, o, Ht]] : [], gutter: g > 0 ? [Wt / 2 - g / 2, 0, g, Ht] : null,
          folds: [Wt / 2], hinges: [], cuts: [], logo: null } };
    }
    const info = opts.printable ? { ...doc.info, bleed_box: opts.printable(A) } : doc.info;
    return { kind, sid, label, mode: 'identity', px: [mmPx(A[2], dpi), mmPx(A[3], dpi)], mm: [r6(A[2]), r6(A[3])], k: 1, area: A,
      doc: { id: doc.id, rev: doc.rev, info, spread: doc.spread },
      guides: { safety: [], gutter: null, folds: (doc.info.folds || []).map((f) => r6(f - A[0])), hinges: [], cuts: [], logo: null } };
  };

  // ---- endpapers (§5.4)
  const endpaperRender = (sid) => {
    const doc = docOf(sid);
    const front = typeOf(sid) === 'endpaper-front';
    const bleed = s.endpapers === 'inner' ? (P.inner.source_area !== 'trim') : s.book?.area !== 'trim';
    const bb = bleed ? b : 0;
    const label = front ? 'Front endpaper' : 'Back endpaper';
    if (s.endpapers === 'page') {
      const A = [-bb, -bb, pw + 2 * bb, ph + 2 * bb];
      return innerRender(typeOf(sid), sid, doc, label, A, { printable: () => A });
    }
    const A = front ? [-pw - bb, -bb, 2 * pw + 2 * bb, ph + 2 * bb] : [-bb, -bb, 2 * pw + 2 * bb, ph + 2 * bb];
    if (s.endpapers === 'inner') {
      return innerRender(typeOf(sid), sid, doc, label, A, {
        sides: front ? { L: false, R: true, T: true, B: true } : { L: true, R: false, T: true, B: true },
        printable: (V) => (front ? [-bb, V[1], V[0] + V[2] + bb, V[3]] : [V[0], V[1], pw + bb - V[0], V[3]]),
      });
    }
    return innerRender(typeOf(sid), sid, doc, label, A, { printable: () => [-bb, -bb, pw + 2 * bb, ph + 2 * bb] });
  };

  if (endF && endpapersExported.includes(endF)) pushRender(endpaperRender(endF));
  for (const sid of inner) {
    const doc = docOf(sid);
    const area = isProduct ? (P.inner.source_area === 'trim' ? 'trim' : 'bleed') : s.book.area;
    const A = area === 'trim' ? [0, 0, doc.info.trim[0], doc.info.trim[1]] : spreadBox(doc.info);
    const r = pushRender(innerRender('spread', sid, doc, doc.info.label || sid, A));
    if (!isProduct && s.book.single_pages) r._single = true;
  }
  let firstInner = renders.find((r) => r.kind === 'spread');
  for (let i = 1; i <= N; i++) {
    const tmplInfo = firstInner ? firstInner.doc.info : null;
    const info = tmplInfo ? { ...tmplInfo, id: `blank-${i}`, label: `Blank double page ${i}`, pages: (tmplInfo.pages || []).map((p) => ({ ...p, number: null })) }
      : { id: `blank-${i}`, type: 'pages', label: `Blank double page ${i}`, trim: [2 * pw, ph], bleed: b, folds: [pw],
        pages: [{ role: 'inner', number: null, rect: [0, 0, pw, ph] }, { role: 'inner', number: null, rect: [pw, 0, pw, ph] }] };
    const spread = { type: 'pages', background: { mode: 'whole', fill: { kind: 'color', color: book.defaults?.background || '#ffffffff' } }, elements: [], page_numbers: { left: false, right: false } };
    const doc = { id: `blank-${i}`, rev: null, info, spread };
    const A = P.inner.source_area === 'trim' ? [0, 0, info.trim[0], info.trim[1]] : [-b, -b, 2 * pw + 2 * b, ph + 2 * b];
    const r = pushRender(innerRender('blank', null, doc, `Blank double page ${i}`, A));
    r._blank = i;
  }
  if (endB && endpapersExported.includes(endB)) pushRender(endpaperRender(endB));

  // ---- numbering, outputs
  const digits = renders.length > 100 ? 3 : 2;
  let dp = 0; // double pages of the target book (provider presets), as Go's target_label
  renders.forEach((r, i) => {
    const NN = String(i).padStart(digits, '0');
    r.n = i;
    r.target_label = r.label;
    if (isProduct && r.kind !== 'cover') { dp++; r.target_label = `Double page ${dp} (pages ${2 * dp - 1}-${2 * dp})`; }
    if (r.kind === 'cover') {
      const names = { whole: `${NN}_cover`, back: `${NN}a_cover-back`, spine: `${NN}b_cover-spine`, front: `${NN}c_cover-front` };
      r.outputs = r._pieces.map((p) => ({ file: `${names[p.piece]}.${ext}`, piece: p.piece, rect: p.rect, mm: [r6(p.mm[1] - p.mm[0]), r.mm[1]] }));
    } else if (r._single) {
      // one render per spread, two outputs: each page with bleed on all four sides (§5.3)
      const X = (x) => roundHalfUp((x - r.area[0]) * r.px[0] / r.area[2]);
      const L = [X(-b), X(pw + b)], R = [X(pw - b), X(2 * pw + b)];
      r.outputs = [
        { file: `${NN}_${r.sid}-left.${ext}`, piece: 'left', rect: [L[0], 0, L[1] - L[0], r.px[1]], mm: [pw + 2 * b, ph + 2 * b] },
        { file: `${NN}_${r.sid}-right.${ext}`, piece: 'right', rect: [R[0], 0, R[1] - R[0], r.px[1]], mm: [pw + 2 * b, ph + 2 * b] },
      ];
    } else {
      const name = r.kind === 'blank' ? `blank-${r._blank}` : r.sid;
      r.outputs = [{ file: `${NN}_${name}.${ext}`, piece: 'whole', rect: [0, 0, r.px[0], r.px[1]], mm: r.mm }];
    }
  });

  // ---- preflight (server-side items, §8)
  preflightItems({ project, s, preset, P, renders, coverRender, inner, docOf, add, Pt, N, endF, endB, isProduct, innerMode, tol });

  // ---- "only"
  let out = renders;
  if (Array.isArray(s.only) && s.only.length) out = renders.filter((r) => r.sid && s.only.includes(r.sid));
  const pub = out.map(({ _pieces, _map, _grown, _single, _blank, ...r }, i) => ({ ...r, n: i }));
  const pixels = pub.reduce((a, r) => a + r.px[0] * r.px[1], 0);
  const rows = pub.reduce((a, r) => a + r.px[1], 0);
  const files = pub.reduce((a, r) => a + r.outputs.length, 0);
  const revs = listed.map((sid) => docOf(sid).rev || null);
  const plan_hash = fnv(JSON.stringify({ settings: s, book_rev: project.rev, revs, renders: pub.map(({ doc, ...r }) => r) }));
  const coverR = renders.find((r) => r.kind === 'cover');
  const innerR = renders.find((r) => r.kind === 'spread' || r.kind === 'blank');
  return {
    plan_hash, project: project.id, book_rev: project.rev, settings: s,
    preset: { id: preset.id, name: preset.name, provider: preset.provider, target: preset.target },
    product: P,
    book: { page_count: project.geometry?.page_count ?? 2 * inner.length, page: [pw, ph], bleed: b,
      cover: book.cover ? { width: book.cover.width, height: book.cover.height, spine: project.geometry?.spine ?? null, bleed: book.cover.bleed } : null },
    target: { page_count: Pt, spine_mm: spine, inner_mm: innerR ? innerR.mm : null, inner_px: innerR ? innerR.px : null,
      cover_mm: coverR ? coverR.mm : null, cover_px: coverR ? coverR.px : null, mode: isProduct ? innerMode.label : 'identity',
      k_inner: innerR ? innerR.k : null, k_cover: coverR ? coverR.k : null },
    renders: pub,
    preflight,
    totals: { renders: pub.length, files, pixels, rows, estimated_bytes: pixels * 3 },
  };
}

function spreadBox(info) {
  if (Array.isArray(info.bleed_box)) return info.bleed_box.slice();
  const b = info.bleed || 0;
  return [-b, -b, info.trim[0] + 2 * b, info.trim[1] + 2 * b];
}

// ---------------------------------------------------------------- preflight (§8, server-side items)

function preflightItems({ project, s, preset, P, renders, coverRender, inner, docOf, add, Pt, N, endF, endB, isProduct, innerMode }) {
  const media = new Map((project.media || []).map((m) => [m.path, m]));
  const pname = isProduct ? P.name : 'This export';
  const exportedSids = new Set(renders.map((r) => r.sid).filter(Boolean));

  // unreadable spreads, size limits
  for (const r of renders) {
    const d = r.sid ? docOf(r.sid) : null;
    if (d && (d.error || !r.doc.spread)) {
      add({ code: 'unreadable_spread', level: 'error', render: r.n, sid: r.sid, where: r.label,
        message: `${r.label} cannot be read (${r.doc.info.file || `spreads/${r.sid}.yaml`}${d.error?.line ? ` line ${d.error.line}` : ''}). Fix the file first.` });
    }
    if (r.px[0] > 30000 || r.px[1] > 30000 || r.px[0] * r.px[1] > 100000000) {
      add({ code: 'too_large', level: 'error', render: r.n, sid: r.sid, where: r.label, value: r.px[0] * r.px[1],
        message: `These settings make an image of ${r.px[0]} × ${r.px[1]} pixels, more than Pliego can export. Choose a lower dpi.` });
    }
  }
  // fonts
  for (const f of project.fonts?.families || []) {
    if (f.status !== 'missing') continue;
    if (!(f.used_by || []).some((u) => exportedSids.has(String(u).split('/')[0]))) continue;
    add({ code: 'missing_font', level: 'warning', message: `The font “${f.family}” is not on this computer. Its text will be printed with ${!f.substitute || /^go( |$)/i.test(f.substitute) ? "Pliego's standard font" : `“${f.substitute}”`} instead. To use the right font, install “${f.family}” on this computer, then press Check again.`, value: f.family });
  }
  // page count (product presets)
  if (isProduct) {
    const pg = P.pages;
    if (Pt < pg.min) {
      const n = Math.ceil((pg.min - Pt) / 2);
      add({ code: 'page_count_low', level: 'warning', value: Pt, fix: { add_blank_spreads: N + n }, fix_label: `Add ${n} blank double page${n === 1 ? '' : 's'} at the end`,
        message: `This book has ${Pt} pages. ${P.name} needs at least ${pg.min}. Add ${n} blank double page${n === 1 ? '' : 's'} at the end (in the background colour), or add pages in FotoPrix.` });
    } else if (Pt > pg.max) {
      add({ code: 'page_count_high', level: 'warning', value: Pt, message: `This book has ${Pt} pages; ${P.name} allows at most ${pg.max}. Choose another product or remove pages.` });
    } else if (pg.step > 0 && (Pt - pg.min) % pg.step !== 0) {
      add({ code: 'page_count_step', level: 'warning', value: Pt, fix: { add_blank_spreads: N + 1 }, fix_label: 'Add 1 blank double page',
        message: `${P.name} needs a page count in steps of ${pg.step}. Add 1 blank double page.` });
    }
  }
  // endpapers
  if (s.endpapers === 'skip') {
    const has = [endF, endB].filter(Boolean).some((sid) => {
      const sp = docOf(sid).spread;
      if (!sp) return false;
      const bg = sp.background;
      const fill = bg && (bg.mode === 'whole' ? bg.fill : bg.mode ? null : bg);
      const white = !bg || (fill && fill.kind === 'color' && /^#ffffff(ff)?$/i.test(fill.color));
      return (sp.elements || []).some((e) => !e.hidden) || !white;
    });
    if (has) {
      add({ code: 'endpapers_skipped', level: 'warning',
        message: `Your book has endpaper pages with photos or text. ${pname === 'This export' ? 'They are left out of this export' : `${pname} has no endpaper pages, so they are not exported`}. To keep them, choose “Endpapers: as double pages” (each adds 2 pages).` });
    }
  } else if (s.endpapers === 'inner') {
    const n = 2 * [endF, endB].filter(Boolean).length;
    add({ code: 'endpapers_as_pages', level: 'info', value: n,
      message: `The endpapers are exported as double pages (one half white). Use them as the first and last double page in FotoPrix. They add ${n} pages.` });
  }
  // mapping
  if (isProduct && innerMode.label) {
    const k = innerMode.k, p = Math.round(k * 100), A = innerMode.A, g = innerMode.gaps;
    const shape = `The pages of this book (${cm1(A[2])} × ${cm1(A[3])} cm) have a different shape.`;
    const lr = Math.abs(g.L) > Math.abs(g.T);
    let message;
    if (innerMode.label === 'scale') message = `The pages are scaled to ${p} % to fit the canvas exactly. Nothing is cut and no margins are added.`;
    else if (innerMode.label === 'adapt') message = `${shape} They are scaled to ${p} % to the ${lr ? 'height' : 'width'}; photos touching the ${lr ? 'left and right' : 'top and bottom'} edges are extended, the rest gets the background colour.`;
    else if (innerMode.label === 'fill') message = `${shape} They are scaled to ${p} % to cover the canvas; about ${(Math.max(-g.L, -g.T) * k).toFixed(1)} mm is cut at the ${-g.L > -g.T ? 'left and right' : 'top and bottom'}.`;
    else message = `${shape} They are scaled to ${p} %; bands of background colour are added at the ${lr ? 'left and right' : 'top and bottom'}.`;
    add({ code: 'mapping_used', level: 'info', value: innerMode.label, message });
  }
  let grownCount = 0;

  // per element
  for (const r of renders) {
    const sp = r.doc.spread;
    if (!sp) continue;
    if (r._grown) grownCount += r._grown.length;
    if (r._map) grownCount += r._map.grown.length;
    const [Vx, Vy] = r.area, k = r.k;
    const T = (bb) => [k * (bb[0] - Vx), k * (bb[1] - Vy), k * (bb[2] - Vx), k * (bb[3] - Vy)];
    const [Wt, Ht] = r.mm;
    const gd = r.guides || {};
    const isCover = r.kind === 'cover';
    const zoneOf = (bb) => {
      if (!isCover || !gd.hinges?.length) return '';
      const cx = (bb[0] + bb[2]) / 2;
      const [[B, H], [x2]] = gd.hinges;
      return cx < B + H ? 'back' : cx < x2 ? 'spine' : 'front';
    };
    const whereOf = (bb) => (isCover && r.mode === 'panels' ? `Cover (${zoneOf(bb)})` : r.label);
    const src = r.sid ? docOf(r.sid).spread : null;
    const srcEls = new Map((src?.elements || []).map((e) => [e.id, e]));
    for (const el of sp.elements || []) {
      if (!el || el.hidden) continue;
      const bbV = elementBox(el), bb = T(bbV);
      const where = whereOf(bb);
      const what = { type: el.type, text: textOf(el) };
      const base = { render: r.n, sid: r.sid, element: el.id, where, what };
      const name = itemName(el);
      // photos
      if (el.type === 'photo' && !el.src && !isBakedRaster(el)) {
        add({ ...base, code: 'empty_photo', level: 'warning', message: `Empty photo frame on ${where}. It will not be printed; the background shows there.` });
      }
      const files = isBakedRaster(el) ? [el.baked?.file] : [el.src, el.mask].filter(Boolean);
      for (const f of files) {
        if (f && !media.has(f)) add({ ...base, code: 'missing_photo', level: 'warning', value: f, message: `The file ${f} is missing or cannot be read. ${cap(name)} on ${where} will not be printed.` });
      }
      let dpiV = null;
      if ((el.type === 'photo' || el.type === 'image') && el.src && media.has(el.src) && !isBakedRaster(el)) {
        const m = media.get(el.src);
        const [IW, IH] = turnedSize(m.width, m.height, el.turn || 0);
        const fit = el.type === 'image' && el.fit === 'stretch' ? 'fill' : el.fit;
        const win = cropWindow(IW, IH, el.w, el.h, fit === 'contain' ? 'contain' : 'fill', el.zoom, el.focus);
        dpiV = win.w / (el.w * k / 25.4);
      } else if (isBakedRaster(el) && media.has(el.baked.file)) {
        dpiV = media.get(el.baked.file).width / ((el.baked.bbox?.[2] || el.w) * k / 25.4);
      }
      if (dpiV != null && el.type !== 'text') {
        const n = Math.round(dpiV);
        if (dpiV < 150) add({ ...base, code: 'low_resolution', level: 'warning', value: n, message: `${cap(name)} on ${where} is only ${n} dpi at this size. It will look blurry when printed.` });
        else if (dpiV < 200) add({ ...base, code: 'soft_resolution', level: 'info', value: n, message: `${cap(name)} on ${where} is ${n} dpi at this size. It may look a little soft.` });
      }
      // geometry vs provider guides (product presets)
      if (!isProduct) continue;
      const box = el.type === 'text' ? T(contentBox(el)) : bb;
      const o = isCover ? 0 : (P.inner.safety?.outer || 0);
      if (o > 0) {
        if (el.type === 'text') {
          const ov = Math.max(o - box[0], box[2] - (Wt - o), o - box[1], box[3] - (Ht - o));
          const inside = box[2] > 0 && box[0] < Wt && box[3] > 0 && box[1] < Ht;
          if (inside && ov > 0.1) add({ ...base, code: 'text_in_safety_band', level: 'warning', value: +ov.toFixed(2),
            message: `${cap(name)} on ${where} is very close to the edge (in the hatched area of the provider's editor). It may be cut off.` });
        } else {
          const d = [box[0], box[1], Wt - box[2], Ht - box[3]];
          if (d.some((x) => x > 0.1 && x < o)) add({ ...base, code: 'edge_in_safety_band', level: 'info',
            message: `${cap(name)} on ${where} ends ${+Math.min(...d.filter((x) => x > 0.1 && x < o)).toFixed(2)} mm from the page edge, inside the provider's hatched band. After cutting, a white strip of up to ${+Math.min(...d.filter((x) => x > 0.1 && x < o)).toFixed(2)} mm may show. Move it in, or make it reach the edge.` });
        }
      }
      if (gd.gutter) {
        const [gx, , gw] = gd.gutter;
        const ov = Math.min(box[2], gx + gw) - Math.max(box[0], gx);
        if (ov > 0.1) {
          if (el.type === 'text') add({ ...base, code: 'text_in_safety_band', level: 'warning', value: +ov.toFixed(2),
            message: `${cap(name)} on ${where} is in the middle fold. It may disappear into the binding.` });
          else add({ ...base, code: 'crosses_gutter', level: 'info', value: +(ov / 10).toFixed(1),
            message: `${cap(name)} on ${where} crosses the middle fold. The part in the fold (${(ov / 10).toFixed(1)} cm) will be hard to see.` });
        }
      }
      // cut off by the new size: elements that did not touch the source edges
      const s0 = srcEls.get(el.id);
      if (s0) {
        const sb = elementBox(s0), [TW, TH] = (src && r.sid ? docOf(r.sid).info.trim : [0, 0]);
        const tol = s.edge_tolerance;
        const touches = sb[0] <= tol || sb[1] <= tol || sb[2] >= TW - tol || sb[3] >= TH - tol;
        const past = { left: -bb[0], top: -bb[1], right: bb[2] - Wt, bottom: bb[3] - Ht };
        const side = Object.keys(past).find((kk) => past[kk] > 0.5);
        if (!touches && side) add({ ...base, code: 'cut_off', level: el.type === 'text' ? 'warning' : 'info',
          message: `Part of ${name} on ${where} is cut off at the ${side} by the new page size.` });
      }
      if (isCover && r.mode === 'panels') {
        const lg = gd.logo, mg = P.cover.logo?.margin || 0;
        if (lg) {
          const L = [lg[0] - mg, lg[1] - mg, lg[0] + lg[2] + mg, lg[1] + lg[3] + mg];
          if (bb[2] > L[0] && bb[0] < L[2] && bb[3] > L[1] && bb[1] < L[3]) add({ ...base, code: 'logo_zone', level: 'warning',
            message: `FotoPrix prints its logo at the bottom centre of the back cover. Part of ${name} is under it and will be covered.` });
        }
        const hz = (gd.hinges || []).map(([x, w]) => [x, x + w]);
        if (el.type === 'text' && hz.some(([a, c]) => Math.min(box[2], c) - Math.max(box[0], a) > 0.5)) {
          add({ ...base, code: 'cover_hinge', level: 'info', message: `${cap(name)} is on the fold next to the spine. It may be hard to read there.` });
        }
        if (s.cover_layout === 'three') {
          const B = gd.hinges[0][0], H = gd.hinges[0][1], x2 = gd.hinges[1][0];
          const cutsAt = [[B + H, 'back cover', 'spine', 0, 1], [x2, 'spine', 'front cover', 1, 2]];
          const crossed = cutsAt.filter(([x]) => bb[0] < x - 0.5 && bb[2] > x + 0.5);
          if (crossed.length) {
            const a = crossed[0], z = crossed[crossed.length - 1];
            add({ ...base, code: 'split_by_cut', level: 'info',
              message: `${cap(name)} ${crossed.length === 2 ? 'reaches over the spine into the back and front covers' : `crosses from the ${a[1]} into the ${z[2]}`}. It is split between ${crossed.length === 2 ? `${r.outputs[0].file}, ${r.outputs[1].file}` : r.outputs[a[3]].file} and ${r.outputs[z[4]].file}; put the images edge to edge to join it.` });
          }
          if (!s.cover_hinges && hz.some(([a, c]) => Math.min(bb[2], c) - Math.max(bb[0], a) > 0.5)) {
            add({ ...base, code: 'hinges_dropped', level: 'warning', message: `${cap(name)} is partly on the strip next to the spine, which is left out. That part will be missing.` });
          }
        }
      }
    }
  }
  if (coverRender && s.cover_layout === 'three' && !s.cover_hinges && isProduct) {
    add({ code: 'hinges_dropped', level: 'info', render: coverRender.n, sid: coverRender.sid, where: 'Cover',
      message: `The ${cm1(P.cover.hinge)} cm strips next to the spine are left out of the three images.` });
  }
  if (grownCount) add({ code: 'grown', level: 'info', value: grownCount, message: `${grownCount} photo${grownCount === 1 ? '' : 's'} or shape${grownCount === 1 ? '' : 's'} touching the page edge ${grownCount === 1 ? 'was' : 'were'} extended to the new edge.` });
}
