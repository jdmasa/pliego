// Text layout and drawing, format §9.6 (normative).
//
// Layout is done in millimetres at the font's design size and never depends on the output scale:
// advances come from measureText at a fixed 100 px reference size, scaled to the run size; vertical
// metrics come from the server (usWinAscent/usWinDescent per face). The layout of an element is cached
// per (element object, fonts version).
//
//  - Content box = box minus padding [top, right, bottom, left].
//  - Line height = max(asc) + max(desc) + max(gap) over its runs (gap = the font's GDI external leading,
//    below the line); `line_height` multiplies it, extra space below; baseline = line top + max(asc).
//    An empty line/paragraph has the height of its own style.
//  - Greedy first-fit breaking. Break opportunities: after U+0020 runs, after '-', at U+00AD (shown as a
//    hyphen when used), mandatory at '\n' and paragraph end. A word wider than the line breaks at
//    grapheme boundaries. Trailing spaces hang (excluded from fit and alignment), except the spaces at the
//    very end of a paragraph, which count in its last line's width for center/right (WPTools).
//  - Available width subtracts indent.left/right and indent.first on the first line.
//  - left/center/right align the line content; justify spreads the free space over interior U+0020
//    except on a paragraph's last line and on lines ending in '\n'. valign places the block.
//  - letter_spacing is added after each grapheme except the last on a line.
//  - space_before/space_after are added as written, including on the first paragraph.
//  - Underline from the post table, strike from OS/2; both span the run.
//  - Lists: "•" / "N." in the paragraph's first-run style, hanging 6 mm left of the text.
//  - '\t' advances to the next 12.7 mm tab stop, measured from the content box's left edge.

import { MM_PER_PT, TAB_MM } from '../util/units.js';
import { cssColor, isTransparent } from '../util/color.js';
import { resolveFont, fontCss, fontsVersion } from './fonts.js';

const REF_PX = 100;
const LIST_HANG_MM = 6;
const SKEW = Math.tan(12 * Math.PI / 180);

let mctx = null;
function measureCtx() {
  if (mctx) return mctx;
  const c = typeof OffscreenCanvas !== 'undefined' ? new OffscreenCanvas(4, 4) : document.createElement('canvas');
  mctx = c.getContext('2d');
  return mctx;
}

const widthCache = new Map();
/** Advance width in mm of `text` for a resolved font at `sizeMm`. */
function advance(text, rf, bold, italic, sizeMm) {
  if (!text) return 0;
  const font = fontCss(rf, REF_PX, bold, italic);
  const key = font + '\u0000' + text;
  let w = widthCache.get(key);
  if (w === undefined) {
    const ctx = measureCtx();
    ctx.font = font;
    w = ctx.measureText(text).width;
    if (widthCache.size > 20000) widthCache.clear();
    widthCache.set(key, w);
  }
  return w * sizeMm / REF_PX;
}

const segmenter = typeof Intl !== 'undefined' && Intl.Segmenter ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null;
/** Split into grapheme clusters. */
export function graphemes(s) {
  if (!s) return [];
  if (segmenter) return Array.from(segmenter.segment(s), (x) => x.segment);
  return Array.from(s);
}

/**
 * A style as it appears on normalized runs.
 * @typedef {{font:string,size:number,color:string,bold:boolean,italic:boolean,underline:boolean,strike:boolean,
 *            highlight:string|null,letter_spacing:number}} RunStyle
 */

/** Resolved per-style data used by layout and drawing. */
function styleInfo(project, st, defaults) {
  const family = st?.font || defaults?.font || 'Arial';
  const bold = !!st?.bold, italic = !!st?.italic;
  const rf = resolveFont(project, family, bold, italic);
  const sizePt = +(st?.size ?? defaults?.size ?? 12) || 12;
  const sizeMm = sizePt * MM_PER_PT;
  return {
    st: st || {},
    rf, bold, italic,
    sizeMm,
    lsMm: (+(st?.letter_spacing) || 0) * MM_PER_PT,
    asc: rf.metrics.asc * sizeMm,
    desc: rf.metrics.desc * sizeMm,
    gap: (rf.metrics.gap || 0) * sizeMm,
    color: st?.color ?? defaults?.color ?? '#000000ff',
  };
}

function fragWidth(text, si) {
  const n = si.lsMm ? graphemes(text).length : 0;
  return advance(text, si.rf, si.bold, si.italic, si.sizeMm) + si.lsMm * n;
}

/**
 * @typedef {{text:string, si:any, w:number, x:number, space:boolean, tab:boolean, trailing:boolean}} Frag
 * @typedef {{frags:Frag[], top:number, height:number, baseline:number, asc:number, desc:number,
 *            contentW:number, x:number, marker:null|{text:string, si:any, x:number}}} Line
 * @typedef {{lines:Line[], bounds:[number,number,number,number], overflow:boolean, height:number}} TextLayout
 */

const layoutCache = new WeakMap();

/**
 * Lay out a normalized text element. Coordinates are mm in the element's local space.
 * @param {any} project
 * @param {any} el text element (normalized: text is the rich list with resolved runs)
 * @returns {TextLayout}
 */
export function layoutText(project, el) {
  const v = fontsVersion();
  const hit = layoutCache.get(el);
  if (hit && hit.v === v && hit.project === project) return hit.layout;
  const layout = doLayout(project, el);
  layoutCache.set(el, { v, project, layout });
  return layout;
}

function doLayout(project, el) {
  const defaults = project?.book?.defaults || {};
  const pad = normPadding(el.padding);
  const cw = Math.max(0, el.w - pad[1] - pad[3]);
  const ch = Math.max(0, el.h - pad[0] - pad[2]);
  const lhMul = el.line_height === 'normal' || el.line_height == null ? 1 : +el.line_height || 1;
  const paragraphs = Array.isArray(el.text) ? el.text : [];

  /** @type {Line[]} */
  const lines = [];
  let y = 0;
  let listCounter = 0;

  for (const para of paragraphs) {
    const pst = styleInfo(project, para.style, defaults);
    const indent = para.indent || {};
    const iL = +indent.left || 0, iR = +indent.right || 0, iF = +indent.first || 0;
    y += (+para.space_before || 0) * MM_PER_PT;

    if (para.list === 'number') listCounter++; else listCounter = 0;

    const runs = (para.runs || []).filter((r) => r && typeof r.text === 'string');
    const chunks = chunkRuns(project, runs, defaults);
    const firstRunSi = runs.length ? styleInfo(project, runs[0], defaults) : pst;

    const paraLines = [];
    let line = newLine(true);
    let lastSi = pst;

    const availFor = (ln) => Math.max(0, cw - iL - iR - (ln.first ? iF : 0));
    const startFor = (ln) => iL + (ln.first ? iF : 0);

    const finish = (hard, last) => {
      line.hard = hard; line.last = last;
      line.fallbackSi = lastSi;
      paraLines.push(line);
      line = newLine(false);
    };

    for (const ch of chunks) {
      if (ch.tab) {
        const pos = startFor(line) + line.width;
        let stop = (Math.floor(pos / TAB_MM + 1e-9) + 1) * TAB_MM;
        if (line.hasContent && stop - startFor(line) > availFor(line) + 1e-6) {
          finish(false, false);
        }
        const p2 = startFor(line) + line.width;
        stop = (Math.floor(p2 / TAB_MM + 1e-9) + 1) * TAB_MM;
        const w = stop - p2;
        line.frags.push({ text: '', si: ch.si, w, x: 0, space: false, tab: true, trailing: false });
        line.width += w;
        line.contentEnd = line.frags.length; line.contentW = line.width;
        line.hasContent = true; line.endsShy = false;
        lastSi = ch.si;
        continue;
      }
      const contentW = ch.content.reduce((a, f) => a + f.w, 0);
      const trailW = ch.trail.reduce((a, f) => a + f.w, 0);
      const avail = availFor(line);
      if (ch.content.length) {
        if (line.hasContent && line.width + contentW > avail + 1e-6) {
          if (line.endsShy) addHyphen(line);
          finish(false, false);
        }
        if (!line.hasContent && contentW > availFor(line) + 1e-6) {
          // Break the word at grapheme boundaries.
          for (const f of ch.content) {
            for (const g of graphemes(f.text)) {
              const gw = fragWidth(g, f.si);
              if (line.hasContent && line.width + gw > availFor(line) + 1e-6) finish(false, false);
              const lf = line.frags[line.frags.length - 1];
              if (lf && lf.si === f.si && !lf.space && !lf.tab) { lf.text += g; lf.w += gw; }
              else line.frags.push({ text: g, si: f.si, w: gw, x: 0, space: false, tab: false, trailing: false });
              line.width += gw; line.hasContent = true;
              line.contentEnd = line.frags.length; line.contentW = line.width;
            }
          }
        } else {
          for (const f of ch.content) line.frags.push({ ...f, x: 0 });
          line.width += contentW; line.hasContent = true;
          line.contentEnd = line.frags.length; line.contentW = line.width;
        }
        lastSi = ch.content[ch.content.length - 1].si;
      }
      for (const f of ch.trail) { line.frags.push({ ...f, x: 0 }); lastSi = f.si; }
      line.width += trailW;
      if (ch.content.length || ch.trail.length) line.endsShy = !!ch.shy;
      else if (ch.shy) line.endsShy = true;
      if (ch.newline) {
        lastSi = ch.si || lastSi;
        finish(true, false);
      }
    }
    finish(false, true);

    // Vertical metrics, alignment and positions.
    paraLines.forEach((ln, i) => {
      const visible = ln.frags.slice(0, ln.contentEnd);
      ln.frags.forEach((f, k) => { f.trailing = k >= ln.contentEnd; });
      let asc = 0, desc = 0, gap = 0;
      for (const f of ln.frags) {
        if (f.trailing && ln.contentEnd > 0) continue;
        asc = Math.max(asc, f.si.asc); desc = Math.max(desc, f.si.desc); gap = Math.max(gap, f.si.gap);
      }
      if (!ln.frags.length) { const si = ln.fallbackSi || pst; asc = si.asc; desc = si.desc; gap = si.gap; }
      if (!runs.length) { asc = pst.asc; desc = pst.desc; gap = pst.gap; }
      const natural = asc + desc + gap;
      ln.asc = asc; ln.desc = desc;
      ln.top = y;
      ln.height = natural * lhMul;
      ln.baseline = y + asc;
      y += ln.height;

      // Letter spacing is not added after the last grapheme on a line.
      const lastVisible = visible[visible.length - 1];
      if (lastVisible && lastVisible.si.lsMm && !lastVisible.tab) ln.contentW -= lastVisible.si.lsMm;

      const avail = availFor(ln);
      const start = startFor(ln);
      const align = para.align || 'left';
      let alignW = ln.contentW;
      if (ln.last && (align === 'center' || align === 'right')) {
        // Spaces typed at the end of a paragraph stay in its last line's width (WPTools; bookA e429).
        for (const f of ln.frags.slice(ln.contentEnd)) if (f.space) alignW += f.w;
      }
      const free = avail - alignW;
      let off = 0;
      let extra = 0;
      if (align === 'center') off = free / 2;
      else if (align === 'right') off = free;
      else if (align === 'justify' && !ln.last && !ln.hard && free > 0) {
        const nSpaces = visible.reduce((a, f) => a + (f.space ? f.text.length : 0), 0);
        if (nSpaces > 0) extra = free / nSpaces;
      }
      let x = pad[3] + start + off;
      ln.x = x;
      for (const f of ln.frags) {
        f.x = x;
        x += f.w + (f.space && !f.trailing ? extra * f.text.length : 0);
        if (f.space && !f.trailing && extra) f.w += extra * f.text.length;
      }
      ln.marker = null;
      if (i === 0 && (para.list === 'bullet' || para.list === 'number')) {
        const text = para.list === 'bullet' ? '•' : `${listCounter}.`;
        ln.marker = { text, si: firstRunSi, x: pad[3] + start - LIST_HANG_MM };
      }
      lines.push(ln);
    });
    y += (+para.space_after || 0) * MM_PER_PT;
  }

  const total = y;
  let dy = pad[0];
  if (el.valign === 'middle') dy += (ch - total) / 2;
  else if (el.valign === 'bottom') dy += ch - total;
  let minX = 0, minY = 0, maxX = el.w, maxY = el.h;
  for (const ln of lines) {
    ln.top += dy; ln.baseline += dy;
    minY = Math.min(minY, ln.top); maxY = Math.max(maxY, ln.top + ln.height);
    const left = ln.marker ? Math.min(ln.marker.x, ln.x) : ln.x;
    minX = Math.min(minX, left); maxX = Math.max(maxX, ln.x + ln.contentW);
  }
  // Italic and synthetic slant overhang: allow a small margin.
  const margin = 2;
  return {
    lines,
    height: total,
    overflow: total > ch + 0.01 || lines.some((ln) => ln.x + ln.contentW > el.w - pad[1] + 0.01),
    bounds: [minX - margin, minY - margin, maxX - minX + 2 * margin, maxY - minY + 2 * margin],
  };
}

function newLine(first) {
  return { frags: [], width: 0, contentW: 0, contentEnd: 0, hasContent: false, endsShy: false, first,
    hard: false, last: false, top: 0, height: 0, baseline: 0, asc: 0, desc: 0, x: 0, marker: null, fallbackSi: null };
}

function addHyphen(line) {
  const lf = line.frags[line.contentEnd - 1];
  if (!lf) return;
  const w = fragWidth('-', lf.si);
  line.frags.splice(line.contentEnd, 0, { text: '-', si: lf.si, w, x: 0, space: false, tab: false, trailing: false });
  line.contentEnd++;
  line.contentW += w;
  line.width += w;
}

/**
 * Split a paragraph's runs into unbreakable chunks: {content: Frag[], trail: Frag[] (spaces), shy, newline, tab}.
 * A chunk may span several runs ("FA" + "NYS" with different colours stay together).
 */
function chunkRuns(project, runs, defaults) {
  const chunks = [];
  let cur = { content: [], trail: [], shy: false, newline: false, tab: false, si: null };
  const close = (extra = {}) => {
    Object.assign(cur, extra);
    chunks.push(cur);
    cur = { content: [], trail: [], shy: false, newline: false, tab: false, si: null };
  };
  const re = /\r\n|\n|\r|\t|­| +|-|[^\n\r\t­ -]+/g;
  for (const run of runs) {
    const si = styleInfo(project, run, defaults);
    cur.si = cur.si || si;
    const text = run.text;
    let m;
    re.lastIndex = 0;
    while ((m = re.exec(text))) {
      const t = m[0];
      if (t === '\n' || t === '\r\n' || t === '\r') { close({ newline: true, si }); continue; }
      if (t === '\t') {
        if (cur.content.length || cur.trail.length) close();
        chunks.push({ content: [], trail: [], shy: false, newline: false, tab: true, si });
        continue;
      }
      if (t === '­') { if (cur.content.length || cur.trail.length) close({ shy: true }); continue; }
      if (t[0] === ' ') {
        if (!cur.content.length && !cur.trail.length && chunks.length === 0) {
          // Leading spaces of a paragraph are content (they push the text), not hanging.
          cur.content.push({ text: t, si, w: fragWidth(t, si), space: true, tab: false, trailing: false });
          close();
          continue;
        }
        cur.trail.push({ text: t, si, w: fragWidth(t, si), space: true, tab: false, trailing: false });
        continue;
      }
      if (cur.trail.length) close();
      cur.content.push({ text: t, si, w: fragWidth(t, si), space: false, tab: false, trailing: false });
      if (t === '-') close();
    }
  }
  if (cur.content.length || cur.trail.length) close();
  return chunks;
}

/** Padding as [top, right, bottom, left] mm. */
export function normPadding(p) {
  if (Array.isArray(p)) {
    if (p.length === 4) return p.map((v) => +v || 0);
    if (p.length === 2) return [+p[0] || 0, +p[1] || 0, +p[0] || 0, +p[1] || 0];
    if (p.length === 1) return [+p[0] || 0, +p[0] || 0, +p[0] || 0, +p[0] || 0];
  }
  const v = +p || 0;
  return [v, v, v, v];
}

/**
 * Draw a laid-out text in the element's local space (current transform = element space in mm).
 * Glyphs are drawn in a pixel-scaled space so the font size handed to the canvas is in device px.
 * @param {CanvasRenderingContext2D} ctx
 * @param {TextLayout} layout
 */
export function drawTextLayout(ctx, layout) {
  const m = ctx.getTransform();
  const u = Math.hypot(m.a, m.b) || 1;
  ctx.save();
  ctx.scale(1 / u, 1 / u);
  ctx.textBaseline = 'alphabetic';
  ctx.textAlign = 'left';
  if ('textRendering' in ctx) /** @type {any} */ (ctx).textRendering = 'geometricPrecision';
  if ('fontKerning' in ctx) /** @type {any} */ (ctx).fontKerning = 'normal';

  // Pass 1: highlights.
  for (const ln of layout.lines) {
    for (const f of ln.frags) {
      if (f.trailing || isTransparent(f.si.st.highlight)) continue;
      ctx.fillStyle = cssColor(f.si.st.highlight);
      ctx.fillRect(f.x * u, ln.top * u, f.w * u, ln.height * u);
    }
  }
  // Pass 2: glyphs and decorations.
  for (const ln of layout.lines) {
    if (ln.marker) drawFrag(ctx, ln.marker.text, ln.marker.si, ln.marker.x, ln.baseline, u, false, null);
    for (const f of ln.frags) {
      if (f.trailing || f.tab) continue;
      drawFrag(ctx, f.text, f.si, f.x, ln.baseline, u, true, f);
    }
  }
  ctx.restore();
}

function drawFrag(ctx, text, si, x, baseline, u, decorate, frag) {
  const px = si.sizeMm * u;
  const color = cssColor(si.color, '#000');
  ctx.font = fontCss(si.rf, px, si.bold, si.italic);
  ctx.fillStyle = color;
  const X = x * u, Y = baseline * u;
  const glyphs = (t, gx) => {
    if (si.rf.synthItalic) {
      ctx.save();
      ctx.translate(gx, Y);
      ctx.transform(1, 0, -SKEW, 1, 0, 0);
      ctx.fillText(t, 0, 0);
      if (si.rf.synthBold) { ctx.lineWidth = 0.03 * px; ctx.strokeStyle = color; ctx.lineJoin = 'round'; ctx.strokeText(t, 0, 0); }
      ctx.restore();
    } else {
      ctx.fillText(t, gx, Y);
      if (si.rf.synthBold) { ctx.lineWidth = 0.03 * px; ctx.strokeStyle = color; ctx.lineJoin = 'round'; ctx.strokeText(t, gx, Y); }
    }
  };
  if (si.lsMm && !/^ +$/.test(text)) {
    let gx = X;
    for (const g of graphemes(text)) {
      glyphs(g, gx);
      gx += (advance(g, si.rf, si.bold, si.italic, si.sizeMm) + si.lsMm) * u;
    }
  } else if (!/^ +$/.test(text)) {
    glyphs(text, X);
  }
  if (!decorate || !frag) return;
  const w = frag.w * u;
  const mt = si.rf.metrics;
  if (si.st.underline) ctx.fillRect(X, Y - mt.ulPos * px, w, Math.max(mt.ulThick * px, 0.5));
  if (si.st.strike) ctx.fillRect(X, Y - mt.stPos * px, w, Math.max(mt.stThick * px, 0.5));
}

// The text box being edited in place (editor/text-edit.js): its own overlay shows the text, so the canvas
// leaves it out (fill and border are still drawn). Never set outside the editor, so exports are not affected.
let editingEl = null;
/** Mark the element object whose text is being edited in place (null: none). */
export function setEditingText(el) { editingEl = el || null; }
/** True when the canvas must leave out this element's text. */
export const isEditingText = (el) => !!el && el === editingEl;

/** Font requests (family/bold/italic) made by a text element, for preloading faces. */
export function textStyles(el) {
  const out = [];
  for (const p of el.text || []) {
    if (p.style) out.push(p.style);
    for (const r of p.runs || []) out.push(r);
  }
  return out;
}

/**
 * Reuse the cached layout of `fromEl` for `toEl` (the editor's live moves: a moved copy has the same
 * w, h, padding and text, and layouts are in local space, so the layout is identical).
 */
export function carryLayout(fromEl, toEl) {
  const hit = layoutCache.get(fromEl);
  if (hit && toEl && toEl !== fromEl) layoutCache.set(toEl, hit);
}
