// Rich text operations for in-place text editing (docs/text-editing.md). Pure functions on normalized paragraphs
// (format §9): {align, list, space_before, space_after, indent, style, runs: [{text, ...style}], ...}.
//
// Positions are offsets in the model string: paragraphs joined by one separator character, a soft break is
// the "\n" inside a run (one character). Every operation returns new paragraphs and never mutates its input:
// paragraphs and runs that are not touched keep their object identity, so an edit of one character leaves the
// rest of an imported text exactly as it was (runs, unknown keys, indents), and an untouched box compares
// equal and is not saved at all.

export const STYLE_KEYS = ['font', 'size', 'color', 'bold', 'italic', 'underline', 'strike', 'highlight', 'letter_spacing'];

/** Characters of a paragraph. */
export const paraLen = (p) => (p.runs || []).reduce((a, r) => a + (r.text || '').length, 0);

/** Length of the whole model string. */
export function textLength(paras) {
  return (paras || []).reduce((a, p) => a + paraLen(p), 0) + Math.max(0, (paras || []).length - 1);
}

/** The model string: paragraphs joined with "\n", soft breaks as U+2028. */
export function modelText(paras) {
  return (paras || []).map((p) => (p.runs || []).map((r) => r.text || '').join('').replace(/\n/g, '\u2028')).join('\n');
}

/** Paragraph index and offset inside it of a model position (clamped). */
export function locate(paras, pos) {
  let acc = 0;
  for (let i = 0; i < paras.length; i++) {
    const n = paraLen(paras[i]);
    if (pos <= acc + n) return [i, Math.max(0, pos - acc)];
    acc += n + 1;
  }
  const last = paras.length - 1;
  return [last, last >= 0 ? paraLen(paras[last]) : 0];
}

/** Model position of the start of paragraph i. */
export function paraStart(paras, i) {
  let acc = 0;
  for (let k = 0; k < i; k++) acc += paraLen(paras[k]) + 1;
  return acc;
}

/** A run's style: every key but `text`. */
export function styleOf(run) {
  const o = { ...(run || {}) };
  delete o.text;
  return o;
}

/** A complete style (every STYLE_KEY present): missing keys from the book defaults or the format defaults. */
export function fullStyle(st, defaults = {}) {
  const s = { ...(st || {}) };
  delete s.text;
  if (s.font == null) s.font = defaults.font || 'Arial';
  if (s.size == null) s.size = defaults.size ?? 12;
  if (s.color == null) s.color = defaults.color || '#000000ff';
  for (const k of ['bold', 'italic', 'underline', 'strike']) s[k] = !!s[k];
  if (s.highlight === undefined) s.highlight = null;
  s.letter_spacing = +s.letter_spacing || 0;
  return s;
}

const norm = (k, v) => {
  if (k === 'bold' || k === 'italic' || k === 'underline' || k === 'strike') return !!v;
  if (k === 'highlight') return v ?? null;
  if (k === 'letter_spacing') return +v || 0;
  return v ?? null;
};

function deepEq(a, b) {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const ka = Object.keys(a), kb = Object.keys(b);
  if (ka.length !== kb.length) return false;
  return ka.every((k) => deepEq(a[k], b[k]));
}

/** True when two runs (or styles) look the same: the style keys and every other key but `text`. */
export function sameStyle(a, b) {
  for (const k of STYLE_KEYS) if (norm(k, a?.[k]) !== norm(k, b?.[k])) return false;
  const keys = new Set([...Object.keys(a || {}), ...Object.keys(b || {})]);
  for (const k of keys) {
    if (k === 'text' || STYLE_KEYS.includes(k)) continue;
    if (!deepEq(a[k], b[k])) return false;
  }
  return true;
}

const pickStyle = (st) => { const o = {}; for (const k of STYLE_KEYS) if (k in st) o[k] = st[k]; return o; };

/** Drop empty runs and merge neighbours with the same style. Runs that are not merged keep their identity. */
export function mergeRuns(runs) {
  const out = [];
  for (const r of runs) {
    if (!r || !(r.text || '').length) continue;
    const last = out[out.length - 1];
    if (last && sameStyle(last, r)) out[out.length - 1] = { ...last, text: last.text + r.text };
    else out.push(r);
  }
  return out;
}

/** The runs of a paragraph between two offsets (runs fully inside keep their identity). */
export function sliceRuns(para, from, to) {
  const out = [];
  let a = 0;
  for (const r of para.runs || []) {
    const t = r.text || '';
    const b = a + t.length;
    const s = Math.max(from, a), e = Math.min(to, b);
    if (e > s) out.push(s === a && e === b ? r : { ...r, text: t.slice(s - a, e - a) });
    a = b;
  }
  return out;
}

/** The style of the character at offset `off` of a paragraph (the one after it), or null. */
function styleAfter(para, off) {
  let a = 0;
  for (const r of para.runs || []) {
    const n = (r.text || '').length;
    if (n && off < a + n) return styleOf(r);
    a += n;
  }
  return null;
}

/**
 * The style text typed at `pos` gets: the run before the caret in its paragraph, the paragraph's first run at
 * its start, the paragraph's `style` when it is empty.
 */
export function styleAt(paras, pos, defaults = {}) {
  if (!paras.length) return fullStyle({}, defaults);
  const [pi, off] = locate(paras, pos);
  const p = paras[pi];
  let a = 0, before = null;
  for (const r of p.runs || []) {
    const n = (r.text || '').length;
    if (n && a < off) before = r;
    a += n;
    if (a >= off && before) break;
  }
  if (before) return fullStyle(styleOf(before), defaults);
  const first = (p.runs || []).find((r) => (r.text || '').length);
  if (first) return fullStyle(styleOf(first), defaults);
  return fullStyle(p.style, defaults);
}

function rebuilt(para, runs, emptyStyle) {
  const merged = mergeRuns(runs);
  const out = { ...para, runs: merged };
  if (!merged.length && emptyStyle) out.style = { ...(para.style || {}), ...pickStyle(emptyStyle) };
  return out;
}

/**
 * Delete the characters between a and b. A paragraph left empty keeps the style of the first deleted
 * character as its `style`.
 */
export function deleteRange(paras, a, b, defaults = {}) {
  if (a > b) [a, b] = [b, a];
  if (a === b || !paras.length) return paras;
  const [ps, os] = locate(paras, a);
  const [pe, oe] = locate(paras, b);
  const sp = paras[ps], ep = paras[pe];
  const head = sliceRuns(sp, 0, os);
  const tail = sliceRuns(ep, oe, paraLen(ep));
  const emptyStyle = styleAfter(sp, os) || fullStyle(sp.style, defaults);
  const np = rebuilt(sp, [...head, ...tail], emptyStyle);
  return [...paras.slice(0, ps), np, ...paras.slice(pe + 1)];
}

/**
 * Insert text at pos with a style. "\n" in `text` starts a new paragraph (copying the paragraph keys of the
 * one it splits), U+2028 is a soft break. Returns {paras, pos} (pos = the caret after the text).
 */
export function insertText(paras, pos, text, style, defaults = {}) {
  text = String(text ?? '');
  if (!text) return { paras, pos };
  if (!paras.length) {
    paras = [{ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: pickStyle(fullStyle(style, defaults)), runs: [] }];
    pos = 0;
  }
  const st = fullStyle(style, defaults);
  const [pi, off] = locate(paras, pos);
  const p = paras[pi];
  const head = sliceRuns(p, 0, off);
  const tail = sliceRuns(p, off, paraLen(p));
  const lines = text.split('\n').map((l) => l.replace(/\u2028/g, '\n'));
  const mk = (t) => (t ? [{ text: t, ...st }] : []);
  const out = [];
  if (lines.length === 1) {
    out.push(rebuilt(p, [...head, ...mk(lines[0]), ...tail], st));
  } else {
    const tailStyle = styleAfter(p, off) || st;
    out.push(rebuilt(p, [...head, ...mk(lines[0])], st));
    for (let i = 1; i < lines.length - 1; i++) out.push(rebuilt({ ...p, runs: [] }, mk(lines[i]), st));
    const last = lines[lines.length - 1];
    out.push(rebuilt({ ...p, runs: [] }, [...mk(last), ...tail], last ? st : tailStyle));
  }
  return { paras: [...paras.slice(0, pi), ...out, ...paras.slice(pi + 1)], pos: pos + text.length };
}

/** Replace the range [a, b) with text: the usual "type over a selection". */
export function replaceRange(paras, a, b, text, style, defaults = {}) {
  if (a > b) [a, b] = [b, a];
  const del = deleteRange(paras, a, b, defaults);
  return insertText(del, a, text, style, defaults);
}

/**
 * Set style keys on the characters between a and b (runs are split at the ends, neighbours with the same style
 * merge). Empty paragraphs inside the range take the change in their `style`. Paragraphs that do not change
 * keep their identity.
 */
export function applyStyle(paras, a, b, patch) {
  if (a > b) [a, b] = [b, a];
  if (a === b) return paras;
  const [ps, os] = locate(paras, a);
  const [pe, oe] = locate(paras, b);
  const keys = Object.keys(patch);
  const differs = (r) => keys.some((k) => norm(k, r[k]) !== norm(k, patch[k]));
  return paras.map((p, i) => {
    if (i < ps || i > pe) return p;
    const n = paraLen(p);
    const from = i === ps ? os : 0, to = i === pe ? oe : n;
    if (!n) {
      if (!differs(p.style || {})) return p;
      return { ...p, style: { ...(p.style || {}), ...patch } };
    }
    if (to <= from) return p;
    const inner = sliceRuns(p, from, to);
    if (!inner.some(differs)) return p;
    const runs = [...sliceRuns(p, 0, from), ...inner.map((r) => (differs(r) ? { ...r, ...patch } : r)), ...sliceRuns(p, to, n)];
    return { ...p, runs: mergeRuns(runs) };
  });
}

/** Indices of the paragraphs a selection touches. */
export function parasIn(paras, a, b) {
  if (a > b) [a, b] = [b, a];
  const [ps] = locate(paras, a);
  const [pe] = locate(paras, b);
  return [ps, pe];
}

/** Align the paragraphs a selection touches. */
export function setAlign(paras, a, b, align) {
  const [ps, pe] = parasIn(paras, a, b);
  return paras.map((p, i) => (i < ps || i > pe || (p.align || 'left') === align ? p : { ...p, align }));
}

/**
 * The style shown in the toolbar for a selection: the common value of each style key over the selected
 * characters (null = mixed); a collapsed selection shows the typing style.
 */
export function selectionStyle(paras, a, b, defaults = {}) {
  if (a > b) [a, b] = [b, a];
  if (a === b || !paras.length) return styleAt(paras, a, defaults);
  const [ps, os] = locate(paras, a);
  const [pe, oe] = locate(paras, b);
  const out = {};
  let first = true;
  const take = (st) => {
    const s = fullStyle(st, defaults);
    for (const k of STYLE_KEYS) {
      if (first) out[k] = s[k];
      else if (out[k] !== null && norm(k, out[k]) !== norm(k, s[k])) out[k] = null;
    }
    first = false;
  };
  for (let i = ps; i <= pe; i++) {
    const p = paras[i];
    const n = paraLen(p);
    const from = i === ps ? os : 0, to = i === pe ? oe : n;
    for (const r of sliceRuns(p, from, to)) take(styleOf(r));
  }
  if (first) return styleAt(paras, a, defaults);
  return out;
}

/** The common alignment of the paragraphs in a selection, or null when mixed. */
export function alignIn(paras, a, b) {
  if (!paras.length) return 'left';
  const [ps, pe] = parasIn(paras, a, b);
  const vals = new Set(paras.slice(ps, pe + 1).map((p) => p.align || 'left'));
  return vals.size === 1 ? [...vals][0] : null;
}

/**
 * Pieces of a selection for the clipboard: [{text, bold, italic}] with "\n" between paragraphs and U+2028 for
 * soft breaks.
 */
export function slicePieces(paras, a, b) {
  if (a > b) [a, b] = [b, a];
  const out = [];
  if (!paras.length || a === b) return out;
  const [ps, os] = locate(paras, a);
  const [pe, oe] = locate(paras, b);
  for (let i = ps; i <= pe; i++) {
    const p = paras[i];
    if (i > ps) out.push({ text: '\n', bold: false, italic: false });
    const from = i === ps ? os : 0, to = i === pe ? oe : paraLen(p);
    for (const r of sliceRuns(p, from, to)) out.push({ text: r.text.replace(/\n/g, '\u2028'), bold: !!r.bold, italic: !!r.italic });
  }
  return out;
}

/** Insert clipboard pieces at a position: each piece in the typing style, keeping only its bold/italic. */
export function insertPieces(paras, pos, pieces, style, defaults = {}) {
  let cur = { paras, pos };
  for (const pc of pieces) {
    if (!pc.text) continue;
    const st = { ...style };
    if (pc.bold !== undefined) st.bold = !!pc.bold;
    if (pc.italic !== undefined) st.italic = !!pc.italic;
    cur = insertText(cur.paras, cur.pos, pc.text, st, defaults);
  }
  return cur;
}

const BLOCK = /^(P|DIV|LI|H[1-6]|TR|BLOCKQUOTE|PRE|UL|OL|TABLE|SECTION|ARTICLE|HEADER|FOOTER)$/;

/**
 * The paste sanitiser: clipboard HTML (or plain text) → pieces. Only the characters, paragraph breaks
 * (block elements, and line breaks of plain text) and bold/italic are kept; every other formatting is dropped.
 * @param {string|null} html
 * @param {string} plain
 * @returns {{text:string, bold?:boolean, italic?:boolean}[]}
 */
export function sanitizePaste(html, plain) {
  if (!html) {
    const t = String(plain || '').replace(/\r\n?/g, '\n').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '');
    return t ? [{ text: t }] : [];
  }
  const doc = new DOMParser().parseFromString(String(html), 'text/html');
  doc.querySelectorAll('script,style,head,title,meta,template,noscript').forEach((n) => n.remove());
  const out = [];
  let pendingBreak = false;
  const push = (text, bold, italic) => {
    if (!text) return;
    if (pendingBreak && out.length) out.push({ text: '\n', bold: false, italic: false });
    pendingBreak = false;
    const last = out[out.length - 1];
    if (last && last.text !== '\n' && last.bold === bold && last.italic === italic) last.text += text;
    else out.push({ text, bold, italic });
  };
  const walk = (node, bold, italic) => {
    if (node.nodeType === 3) {
      // HTML collapses white space; newlines in the source are spaces.
      const t = node.nodeValue.replace(/[\t\r\n ]+/g, ' ').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '');
      push(t, bold, italic);
      return;
    }
    if (node.nodeType !== 1) return;
    const el = /** @type {HTMLElement} */ (node);
    const tag = el.tagName;
    if (tag === 'BR') { push('\u2028', bold, italic); return; }
    let b = bold, i = italic;
    if (tag === 'B' || tag === 'STRONG') b = true;
    if (tag === 'I' || tag === 'EM') i = true;
    const fw = el.style?.fontWeight;
    if (fw) b = fw === 'bold' || fw === 'bolder' || (+fw >= 600);
    const fs = el.style?.fontStyle;
    if (fs) i = fs === 'italic' || fs === 'oblique';
    const block = BLOCK.test(tag);
    if (block && out.length) pendingBreak = true;
    for (const c of el.childNodes) walk(c, b, i);
    if (block && out.length) pendingBreak = true;
  };
  walk(doc.body, false, false);
  // Leading/trailing spaces that HTML would not show.
  if (out.length) {
    out[0].text = out[0].text.replace(/^ +/, '');
    const l = out[out.length - 1];
    l.text = l.text.replace(/ +$/, '');
  }
  return out.filter((p) => p.text);
}

/** Plain text of pieces (soft breaks as "\n"). */
export const piecesText = (pieces) => pieces.map((p) => p.text).join('').replace(/\u2028/g, '\n');

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/** HTML of pieces for the clipboard (bold/italic only, so a paste back keeps them). */
export function piecesHtml(pieces) {
  const paras = [[]];
  for (const p of pieces) {
    if (p.text === '\n') { paras.push([]); continue; }
    let t = esc(p.text).replace(/\u2028/g, '<br>');
    if (p.bold) t = `<b>${t}</b>`;
    if (p.italic) t = `<i>${t}</i>`;
    paras[paras.length - 1].push(t);
  }
  return paras.map((x) => `<p>${x.join('')}</p>`).join('');
}

/**
 * At the end of editing: a paragraph that was changed takes, as its `style`, the style of most of its characters
 * (the saved file then writes only the runs that differ, and a text without formatting gets the simple form,
 * editor.md §4.5.1). Untouched paragraphs keep their identity.
 */
export function finishParas(orig, paras) {
  const keep = new Set(orig || []);
  let changed = false;
  const out = paras.map((p) => {
    if (keep.has(p) || !(p.runs || []).length) return p;
    const counts = [];
    for (const r of p.runs) {
      const n = (r.text || '').trim().length;
      if (!n) continue;
      const c = counts.find((x) => sameStyle(x.r, r));
      if (c) c.n += n; else counts.push({ r, n });
    }
    if (!counts.length) return p;
    const best = counts.reduce((a, b) => (b.n > a.n ? b : a));
    const st = { ...(p.style || {}), ...pickStyle(styleOf(best.r)) };
    if (p.style && STYLE_KEYS.every((k) => norm(k, p.style[k]) === norm(k, st[k]))) return p;
    changed = true;
    return { ...p, style: st };
  });
  return changed ? out : paras;
}

/** Every style a text uses (paragraph styles and runs), for loading font faces. */
export function textStylesOf(paras) {
  const out = [];
  for (const p of paras || []) {
    if (p.style) out.push(p.style);
    for (const r of p.runs || []) out.push(r);
  }
  return out;
}

/** True when two paragraph lists are the same objects one by one (nothing was edited). */
export function sameParas(a, b) {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  return a.every((p, i) => p === b[i]);
}
