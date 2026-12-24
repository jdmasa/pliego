// Plain-text edit dialog (editor.md §11.9) and its run-preserving merge.
//
// The model string M joins paragraphs with "\n" (paragraph break) and keeps soft breaks (a "\n" inside a run)
// as U+2028; the textarea shows T = M with U+2028 shown as "\n" (same length, so positions match). On OK the
// common prefix and suffix of T_old and T_new give one changed region, which is replaced in the paragraph
// structure: deleted characters leave their runs (emptied runs disappear; a paragraph left empty keeps the
// style of its last run as its `style`), inserted characters join the run before the insertion point (the
// paragraph's first run at its start), an inserted "\n" starts a new paragraph that copies the paragraph keys
// of the one it splits. Text outside the region keeps its runs exactly. Nothing is ever flattened.

import { h, icon } from '../util/dom.js';
import { t } from '../i18n.js';

export const STYLE_KEYS = ['font', 'size', 'color', 'bold', 'italic', 'underline', 'strike', 'highlight', 'letter_spacing'];

/** The model string M (soft breaks as U+2028). */
export function modelString(paras) {
  return (paras || []).map((p) => (p.runs || []).map((r) => r.text || '').join('').replace(/\n/g, '\u2028')).join('\n');
}

/** The textarea string T (what the user sees). */
export function plainText(paras) {
  return modelString(paras).replace(/\u2028/g, '\n');
}

const isHigh = (c) => c >= 0xd800 && c <= 0xdbff;
const isLow = (c) => c >= 0xdc00 && c <= 0xdfff;
const runStyle = (r) => { const o = { ...r }; delete o.text; return o; };

/**
 * Merge an edited plain text into rich paragraphs.
 * @param {any[]} paras normalized paragraphs (not modified)
 * @param {string} newT the textarea's new value
 * @returns {any[]} new paragraphs (the same array when nothing changed)
 */
export function mergeText(paras, newT) {
  paras = paras || [];
  newT = String(newT ?? '').replace(/\r\n?/g, '\n');
  const oldT = plainText(paras);
  if (oldT === newT) return paras;
  const max = Math.min(oldT.length, newT.length);
  let p = 0;
  while (p < max && oldT.charCodeAt(p) === newT.charCodeAt(p)) p++;
  if (p > 0 && isHigh(oldT.charCodeAt(p - 1))) p--;
  let s = 0;
  while (s < max - p && oldT.charCodeAt(oldT.length - 1 - s) === newT.charCodeAt(newT.length - 1 - s)) s++;
  if (s > 0 && isLow(oldT.charCodeAt(oldT.length - s))) s--;
  const delStart = p, delEnd = oldT.length - s;
  const ins = newT.slice(p, newT.length - s);

  if (!paras.length) {
    // No paragraph at all: build from nothing (the caller gives a box style through an empty paragraph).
    return ins.split('\n').map((line) => ({ align: 'left', list: null, space_before: 0, space_after: 0,
      indent: { left: 0, right: 0, first: 0 }, style: {}, runs: line ? [{ text: line }] : [] }));
  }

  // Paragraph starts in T.
  const starts = [];
  let acc = 0;
  for (const para of paras) {
    starts.push(acc);
    acc += (para.runs || []).reduce((a, r) => a + (r.text || '').length, 0) + 1;
  }
  const lenOf = (i) => (paras[i].runs || []).reduce((a, r) => a + (r.text || '').length, 0);
  const locate = (pos) => {
    for (let i = 0; i < paras.length; i++) if (pos <= starts[i] + lenOf(i)) return [i, pos - starts[i]];
    const last = paras.length - 1;
    return [last, lenOf(last)];
  };
  const [ps, os] = locate(delStart);
  const [pe, oe] = locate(delEnd);

  const split = (para, off) => {
    const head = [], tail = [];
    let a = 0;
    for (const run of para.runs || []) {
      const t = run.text || '';
      const len = t.length;
      if (a + len <= off) head.push({ orig: run, text: t });
      else if (a >= off) tail.push({ orig: run, text: t });
      else { head.push({ orig: run, text: t.slice(0, off - a) }); tail.push({ orig: run, text: t.slice(off - a) }); }
      a += len;
    }
    return [head, tail];
  };
  const sp = paras[ps], ep = paras[pe];
  const [head] = split(sp, os);
  const [, tail] = split(ep, oe);

  // The run the inserted text joins.
  let anchor = null;
  if (os > 0) {
    for (let i = head.length - 1; i >= 0; i--) if (head[i].text.length) { anchor = head[i].orig; break; }
  }
  if (!anchor) anchor = (sp.runs || [])[0] || null;

  const lines = ins.split('\n');
  /** @type {{orig:any, text:string}[][]} */
  const groups = lines.map((line) => [{ orig: anchor, text: line }]);
  groups[0] = [...head, ...groups[0]];
  groups[groups.length - 1] = [...groups[groups.length - 1], ...tail];

  const materialize = (pieces, para) => {
    // Merge neighbouring pieces of the same original run (re-joins a split run, absorbs inserted text).
    const merged = [];
    for (const pc of pieces) {
      const last = merged[merged.length - 1];
      if (last && last.orig === pc.orig) last.text += pc.text;
      else merged.push({ orig: pc.orig, text: pc.text });
    }
    let lastOrig = null;
    for (const pc of merged) if (pc.orig) lastOrig = pc.orig;
    const runs = [];
    for (const pc of merged) {
      if (!pc.text.length && (pc.orig?.text || '').length) continue; // emptied run disappears
      if (!pc.text.length && !pc.orig) continue;
      if (pc.orig && pc.text === pc.orig.text) runs.push(pc.orig);
      else if (pc.orig) runs.push({ ...pc.orig, text: pc.text });
      else runs.push({ ...(para.style || {}), text: pc.text });
    }
    const out = { ...para, runs };
    if (!out.runs.length && lastOrig) out.style = { ...(para.style || {}), ...pick(runStyle(lastOrig)) };
    return out;
  };
  const pick = (st) => { const o = {}; for (const k of STYLE_KEYS) if (k in st) o[k] = st[k]; return o; };

  const newParas = groups.map((g, i) => {
    const base = i === 0 ? sp : structuredClone({ ...sp, runs: [] });
    return materialize(g, base);
  });
  return [...paras.slice(0, ps), ...newParas, ...paras.slice(pe + 1)];
}

/**
 * Open the "Edit text" dialog. Resolves to the new text, or null on Cancel.
 * @param {{text:string, selectAll?:boolean}} o
 * @returns {Promise<string|null>}
 */
export function openTextDialog({ text, selectAll = false }) {
  return new Promise((resolve) => {
    const prevFocus = /** @type {HTMLElement|null} */ (document.activeElement);
    const area = h('textarea', {
      class: 'text-edit-area', rows: '10', spellcheck: 'true', 'aria-label': t('Text'),
      title: t('A line break you type here starts a new paragraph.'),
    });
    area.value = text;
    let done = false;
    const close = (val) => {
      if (done) return;
      done = true;
      back.remove();
      document.removeEventListener('keydown', onKey, true);
      prevFocus?.focus?.({ preventScroll: true });
      resolve(val);
    };
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(null); }
      else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); e.stopPropagation(); close(area.value); }
      else e.stopPropagation();
    };
    const back = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back) close(null); } },
      h('div', { class: 'modal text-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'text-dlg-title' },
        h('div', { class: 'modal-head' }, icon('i-text'), h('h2', { class: 'import-title', id: 'text-dlg-title' }, t('Edit text')),
          h('div', { class: 'spacer' }),
          h('button', { type: 'button', class: 'icon-btn', title: t('Cancel (Esc)'), 'aria-label': t('Cancel'), onclick: () => close(null) }, icon('i-close'))),
        h('div', { class: 'import-body' },
          h('p', { class: 'note' }, t('Fonts, sizes and colours stay as they are. New text takes the style of the text just before it.')),
          area,
          h('div', { class: 'modal-actions' },
            h('button', { type: 'button', class: 'btn', title: t('Cancel (Esc)'), onclick: () => close(null) }, t('Cancel')),
            h('button', { type: 'button', class: 'btn primary', title: t('OK (Ctrl+Enter)'), onclick: () => close(area.value) }, t('OK'))))));
    document.body.append(back);
    document.addEventListener('keydown', onKey, true);
    area.focus();
    if (selectAll) area.select(); else area.setSelectionRange(area.value.length, area.value.length);
  });
}
