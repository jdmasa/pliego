// Model ↔ DOM for in-place text editing (docs/text-editing.md). The editable overlay mirrors the paragraphs:
// one <div> per paragraph (data-p = index of its paragraph object), one <span> per run (data-r = index of its run
// object), soft breaks as "\n" text (white-space: pre-wrap). Reading the DOM back gives paragraphs that reuse
// the original objects wherever the text did not change. Positions are model offsets (text-model.js).

import { MM_PER_PT, TAB_MM } from '../util/units.js';
import { cssColor, isTransparent } from '../util/color.js';
import { resolveFont, fontCss } from '../render/fonts.js';
import { mergeRuns, fullStyle } from './text-model.js';

/**
 * CSS for a run style at a zoom.
 * @param {any} project
 * @param {any} st run or paragraph style
 * @param {{s:number, lhMul:number, defaults:any}} v  s = CSS px per mm
 */
export function runCss(project, st, v) {
  const f = fullStyle(st, v.defaults);
  const rf = resolveFont(project, f.font, f.bold, f.italic);
  const sizeMm = (+f.size || 12) * MM_PER_PT;
  const px = sizeMm * v.s;
  const lh = (rf.metrics.asc + rf.metrics.desc + (rf.metrics.gap || 0)) * px * v.lhMul;
  const css = {
    font: fontCss(rf, px, f.bold, f.italic),
    lineHeight: `${lh}px`,
    color: cssColor(f.color, '#000'),
    fontWeight: '', fontStyle: '',
    textDecorationLine: [f.underline ? 'underline' : '', f.strike ? 'line-through' : ''].filter(Boolean).join(' ') || 'none',
    letterSpacing: f.letter_spacing ? `${f.letter_spacing * MM_PER_PT * v.s}px` : '',
    backgroundColor: f.highlight && !isTransparent(f.highlight) ? cssColor(f.highlight) : '',
  };
  // Registered faces carry no style keywords (render/fonts.js): synthetic styles are asked from the browser.
  if (rf.alias && rf.synthBold) css.fontWeight = 'bold';
  if (rf.alias && rf.synthItalic) css.fontStyle = 'oblique 12deg';
  return css;
}

const setCss = (node, css) => { for (const [k, val] of Object.entries(css)) node.style[k] = val; };

/**
 * Build the DOM of paragraphs inside `root` (its children are replaced).
 * @param {HTMLElement} root
 * @param {any[]} paras
 * @param {{project:any, s:number, lhMul:number, defaults:any}} v
 */
export function renderDom(root, paras, v) {
  const refs = { paras: [], runs: [] };
  const frag = document.createDocumentFragment();
  for (const p of paras) {
    const div = document.createElement('div');
    div.className = 'ted-p';
    div.dataset.p = String(refs.paras.push(p) - 1);
    const ind = p.indent || {};
    const runs = (p.runs || []).filter((r) => (r.text || '').length);
    const first = runs[0] || p.style || {};
    setCss(div, runCss(v.project, first, v));
    Object.assign(div.style, {
      textAlign: p.align === 'center' || p.align === 'right' || p.align === 'justify' ? p.align : 'left',
      paddingLeft: `${(+ind.left || 0) * v.s}px`, paddingRight: `${(+ind.right || 0) * v.s}px`,
      textIndent: `${(+ind.first || 0) * v.s}px`,
      paddingTop: `${(+p.space_before || 0) * MM_PER_PT * v.s}px`, paddingBottom: `${(+p.space_after || 0) * MM_PER_PT * v.s}px`,
      backgroundColor: '', textDecorationLine: 'none',
    });
    for (const r of runs) {
      const span = document.createElement('span');
      span.dataset.r = String(refs.runs.push(r) - 1);
      setCss(span, runCss(v.project, r, v));
      span.textContent = r.text;
      div.append(span);
    }
    // An empty paragraph, or one ending in a soft break, needs a placeholder line for the caret.
    if (!runs.length || /\n$/.test(runs[runs.length - 1].text)) {
      const br = document.createElement('br');
      br.dataset.x = '1';
      div.append(br);
    }
    frag.append(div);
  }
  root.textContent = '';
  root.append(frag);
  root.style.tabSize = `${TAB_MM * v.s}px`;
  /** @type {any} */ (root)._refs = refs;
  return refs;
}

/** The paragraph <div>s of the root (in order). */
const paraDivs = (root) => /** @type {HTMLElement[]} */ (Array.from(root.children).filter((c) => c.tagName === 'DIV'));

/**
 * Read the DOM back into paragraphs. Unchanged runs and paragraphs are the original objects; a <div> the
 * browser added (a split paragraph) copies the keys of the paragraph it came from.
 * @param {HTMLElement} root
 * @param {any[]} orig the paragraphs the DOM was built from
 */
export function readDom(root, orig) {
  const refs = /** @type {any} */ (root)._refs || { paras: orig, runs: [] };
  const out = [];
  const used = new Set();
  let lastPara = orig[0] || null;
  const divs = paraDivs(root);
  for (const div of divs) {
    const pi = div.dataset.p !== undefined ? +div.dataset.p : -1;
    const pref = refs.paras[pi] || lastPara || { align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: {}, runs: [] };
    lastPara = pref;
    const pieces = [];
    let lastRef = (pref.runs || [])[0] || null;
    const walker = document.createTreeWalker(div, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      if (n.nodeType === 1) {
        const el = /** @type {HTMLElement} */ (n);
        if (el.tagName === 'BR' && !el.dataset.x && el !== div.lastChild && el.nextSibling) pieces.push({ ref: lastRef, text: '\n' });
        continue;
      }
      const span = n.parentElement?.closest('[data-r]');
      const ref = span && div.contains(span) ? refs.runs[+(/** @type {HTMLElement} */ (span).dataset.r)] : lastRef;
      if (ref) lastRef = ref;
      const text = (n.nodeValue || '').replace(/\u200b/g, '');
      if (!text) continue;
      const last = pieces[pieces.length - 1];
      if (last && last.ref === ref) last.text += text;
      else pieces.push({ ref, text });
    }
    const runs = pieces.map((pc) => (pc.ref && pc.ref.text === pc.text ? pc.ref : { ...(pc.ref || fullStyle(pref.style)), text: pc.text }));
    const same = !used.has(pref) && runs.length === (pref.runs || []).length && runs.every((r, i) => r === pref.runs[i]);
    if (same) { out.push(pref); used.add(pref); continue; }
    used.add(pref);
    const merged = mergeRuns(runs);
    const np = { ...pref, runs: merged };
    if (!merged.length && (pref.runs || []).length) np.style = { ...(pref.style || {}), ...stylePart(lastRef || pref.runs[0]) };
    out.push(np);
  }
  if (!divs.length && orig.length) {
    const p = orig[0];
    out.push({ ...p, runs: [], style: { ...(p.style || {}), ...stylePart((p.runs || [])[0] || {}) } });
  }
  return out;
}

function stylePart(r) {
  const o = { ...(r || {}) };
  delete o.text;
  return o;
}

/**
 * Model offset of a DOM position inside the root.
 * @param {HTMLElement} root
 * @param {Node} node
 * @param {number} off
 */
export function domToOffset(root, node, off) {
  const divs = paraDivs(root);
  if (node === root) {
    let acc = 0;
    for (let i = 0; i < Math.min(off, divs.length); i++) acc += divs[i].textContent.length + 1;
    return off >= divs.length ? Math.max(0, acc - 1) : acc;
  }
  let acc = 0;
  for (const div of divs) {
    if (div === node || div.contains(node)) {
      const r = document.createRange();
      r.setStart(div, 0);
      try { r.setEnd(node, off); } catch { return acc; }
      return acc + r.toString().length;
    }
    acc += div.textContent.length + 1;
  }
  return Math.max(0, acc - 1);
}

/**
 * DOM position of a model offset.
 * @param {HTMLElement} root
 * @param {number} pos
 * @returns {[Node, number]}
 */
export function offsetToDom(root, pos) {
  const divs = paraDivs(root);
  for (let i = 0; i < divs.length; i++) {
    const div = divs[i];
    const len = div.textContent.length;
    if (pos <= len || i === divs.length - 1) {
      pos = Math.min(pos, len);
      const walker = document.createTreeWalker(div, NodeFilter.SHOW_TEXT);
      let lastNode = null;
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const l = (n.nodeValue || '').length;
        if (pos <= l) return [n, pos];
        pos -= l;
        lastNode = n;
      }
      return lastNode ? [lastNode, (lastNode.nodeValue || '').length] : [div, 0];
    }
    pos -= len + 1;
  }
  return [root, 0];
}

/** The current selection inside the root as [anchor, focus] model offsets, or null. */
export function readSelection(root) {
  const sel = root.ownerDocument.getSelection();
  if (!sel || !sel.rangeCount || !sel.anchorNode || !root.contains(sel.anchorNode) || !root.contains(sel.focusNode)) return null;
  return [domToOffset(root, sel.anchorNode, sel.anchorOffset), domToOffset(root, /** @type {Node} */ (sel.focusNode), sel.focusOffset)];
}

/** Select [anchor, focus] model offsets inside the root. */
export function writeSelection(root, anchor, focus = anchor) {
  const sel = root.ownerDocument.getSelection();
  if (!sel) return;
  const [an, ao] = offsetToDom(root, anchor);
  const [fn, fo] = offsetToDom(root, focus);
  try { sel.setBaseAndExtent(an, ao, fn, fo); } catch { /* detached */ }
}

/** Model offsets of a StaticRange (beforeinput target ranges). */
export function rangeOffsets(root, r) {
  return [domToOffset(root, r.startContainer, r.startOffset), domToOffset(root, r.endContainer, r.endOffset)];
}
