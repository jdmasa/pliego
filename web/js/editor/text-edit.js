// In-place text editing (docs/text-editing.md, editor.md §11.9). A contenteditable overlay mirrors the box's
// paragraphs over the canvas, at the box's place, size, rotation and the current zoom; the canvas leaves out that
// box's text while it is edited (render/text.js setEditingText) and draws the result when editing ends.
//
// Every change goes through the model (text-model.js): beforeinput is cancelled and applied to the paragraphs,
// the DOM is rebuilt from them and the caret put back. Only IME composition lets the browser change the DOM; it
// is read back (readDom) when the composition ends. The session keeps its own small undo list (Ctrl+Z while
// typing); the book gets ONE undo step when editing ends (Esc, Ctrl+Enter, a click outside, Done).

import { h, icon } from '../util/dom.js';
import { elementOrigin, elementCorners } from '../model/geometry.js';
import { normPadding, setEditingText } from '../render/text.js';
import { resolveFont, loadFaces, faceLoaded } from '../render/fonts.js';
import * as M from './text-model.js';
import { renderDom, readDom, readSelection, writeSelection, rangeOffsets } from './text-edit-dom.js';
import { normHex, hex6 } from './text-style.js';
import { t } from '../i18n.js';

export const SWATCHES = ['#000000', '#ffffff', '#595959', '#a6a6a6', '#c0392b', '#e67e22', '#f1c40f', '#27ae60', '#2980b9', '#1f3a68', '#8e44ad', '#d35d8f'];
const SIZES = [8, 9, 10, 11, 12, 14, 16, 18, 20, 24, 28, 32, 36, 48, 60, 72, 96];

/** Undo steps while typing merge when they are this close (ms). */
const TYPE_MERGE_MS = 1000;

export class TextEditSession {
  /**
   * @param {any} ed the Editor
   * @param {any} el the text element (the store's object)
   * @param {{selectAll?:boolean, onDone:(paras:any[], how:string)=>void}} opts
   */
  constructor(ed, el, opts) {
    this.ed = ed;
    this.el = el;
    this.id = el.id;
    this.onDone = opts.onDone;
    this.orig = Array.isArray(el.text) ? el.text : [];
    this.paras = this.orig;
    this.defaults = ed.project.book?.defaults || {};
    this.sel = [0, 0];
    this.pending = null;
    this.undoList = [];
    this.redoList = [];
    this.lastType = 0;
    this.composing = false;
    this.done = false;
    this.cleanups = [];

    const sizer = ed.canvas.sizer;
    this.root = h('div', {
      class: 'ted-root', contenteditable: 'true', spellcheck: 'true', role: 'textbox', 'aria-multiline': 'true',
      'aria-label': t('Text of the box. Esc or a click outside when done.'), 'data-gramm': 'false',
    });
    this.box = h('div', { class: 'ted-box' }, this.root);
    this.bar = this.buildBar();
    sizer.append(this.box, this.bar);

    setEditingText(el);
    ed.redraw();
    this.bind();
    this.place();
    this.render();
    const n = M.textLength(this.paras);
    this.root.focus({ preventScroll: true });
    this.setSel(opts.selectAll ? 0 : n, n);
    this.updateBar();
    this.loop();
  }

  // ------------------------------------------------------------------ geometry

  view() {
    const c = this.ed.canvas;
    const lh = this.el.line_height;
    return { project: this.ed.project, s: c.pxPerMm, lhMul: lh === 'normal' || lh == null ? 1 : +lh || 1, defaults: this.defaults };
  }

  /** Put the overlay over the box and the toolbar near it (sizer coordinates). */
  place() {
    const c = this.ed.canvas;
    const el = this.el;
    const s = c.pxPerMm;
    const [bx, by] = c.area();
    const [x0, y0] = elementOrigin(el);
    const pad = normPadding(el.padding);
    const va = el.valign === 'middle' ? 'center' : el.valign === 'bottom' ? 'flex-end' : 'flex-start';
    Object.assign(this.box.style, {
      left: `${c.ox + (x0 - bx) * s}px`, top: `${c.oy + (y0 - by) * s}px`,
      width: `${el.w * s}px`, height: `${el.h * s}px`,
      transform: el.rotation ? `rotate(${+el.rotation}deg)` : '',
      padding: pad.map((p) => `${p * s}px`).join(' '),
      justifyContent: va,
    });
    // Toolbar: above the rotated box, or below it when there is no room; inside the visible part.
    const pts = elementCorners(el).map(([x, y]) => [c.ox + (x - bx) * s, c.oy + (y - by) * s]);
    const minX = Math.min(...pts.map((p) => p[0])), minY = Math.min(...pts.map((p) => p[1]));
    const maxY = Math.max(...pts.map((p) => p[1]));
    const sc = c.scroller;
    const bw = this.bar.offsetWidth || 560, bh = this.bar.offsetHeight || 40;
    let top = minY - bh - 10;
    if (top < sc.scrollTop + 4) top = maxY + 10;
    if (top + bh > sc.scrollTop + sc.clientHeight - 4) top = Math.max(sc.scrollTop + 4, minY - bh - 10);
    const left = Math.max(sc.scrollLeft + 4, Math.min(minX, sc.scrollLeft + sc.clientWidth - bw - 4));
    Object.assign(this.bar.style, { left: `${left}px`, top: `${top}px` });
  }

  /** Follow zoom and scroll while editing (the canvas does not tell). */
  loop() {
    let key = '';
    const tick = () => {
      if (this.done) return;
      const c = this.ed.canvas, sc = c.scroller;
      const k = `${c.pxPerMm}|${c.ox}|${c.oy}|${sc.scrollLeft}|${sc.scrollTop}|${sc.clientWidth}|${sc.clientHeight}`;
      if (k !== key) {
        const zoomed = key && key.split('|')[0] !== k.split('|')[0];
        key = k;
        if (zoomed) { const sel = this.sel; this.render(); this.setSel(sel[0], sel[1]); }
        this.place();
      }
      this.raf = requestAnimationFrame(tick);
    };
    this.raf = requestAnimationFrame(tick);
  }

  // ------------------------------------------------------------------ model ↔ DOM

  render() {
    renderDom(this.root, this.paras, this.view());
    this.loadFaces();
  }

  /** Faces the overlay needs that the canvas never loaded (a style first used now): load, then rebuild. */
  loadFaces() {
    const project = this.ed.project;
    this.tried = this.tried || new Set();
    const want = [];
    const styles = M.textStylesOf(this.paras);
    if (this.pending) styles.push(this.typingStyle());
    for (const st of styles) {
      const f = M.fullStyle(st, this.defaults);
      const rf = resolveFont(project, f.font, f.bold, f.italic);
      if (rf.face && !faceLoaded(rf.face.id) && !this.tried.has(rf.face.id)) { this.tried.add(rf.face.id); want.push(rf.face); }
    }
    if (!want.length) return;
    loadFaces(want).then(() => {
      if (this.done) return;
      const s = this.sel;
      this.render();
      this.setSel(s[0], s[1]);
    });
  }

  setSel(a, b = a) {
    this.sel = [a, b];
    this.caret = b;
    if (document.activeElement === this.root) writeSelection(this.root, a, b);
    this.updateBarSoon();
  }

  /** The selection as [start, end]. */
  range() { return this.sel[0] <= this.sel[1] ? [this.sel[0], this.sel[1]] : [this.sel[1], this.sel[0]]; }

  typingStyle() {
    const [a] = this.range();
    const st = M.styleAt(this.paras, a, this.defaults);
    return this.pending ? { ...st, ...this.pending } : st;
  }

  /** Apply a model change: remember the undo step, rebuild, put the caret. */
  change(paras, a, b = a, kind = 'edit') {
    if (paras === this.paras) { this.setSel(a, b); return; }
    const now = Date.now();
    if (!(kind === 'type' && this.lastKind === 'type' && now - this.lastType < TYPE_MERGE_MS)) {
      this.undoList.push({ paras: this.paras, sel: this.sel.slice() });
    }
    this.redoList = [];
    this.lastKind = kind; this.lastType = now;
    this.paras = paras;
    this.render();
    this.setSel(a, b);
    this.updateBar();
  }

  undo() {
    const st = this.undoList.pop();
    if (!st) return;
    this.redoList.push({ paras: this.paras, sel: this.sel.slice() });
    this.paras = st.paras; this.lastKind = '';
    this.render(); this.setSel(st.sel[0], st.sel[1]); this.updateBar();
  }

  redo() {
    const st = this.redoList.pop();
    if (!st) return;
    this.undoList.push({ paras: this.paras, sel: this.sel.slice() });
    this.paras = st.paras; this.lastKind = '';
    this.render(); this.setSel(st.sel[0], st.sel[1]); this.updateBar();
  }

  // ------------------------------------------------------------------ editing operations

  insert(text, kind = 'type') {
    const [a, b] = this.range();
    const r = M.replaceRange(this.paras, a, b, text, this.typingStyle(), this.defaults);
    this.pending = null;
    this.change(r.paras, r.pos, r.pos, kind);
  }

  deleteBetween(a, b) {
    if (a > b) [a, b] = [b, a];
    if (a === b) return;
    this.change(M.deleteRange(this.paras, a, b, this.defaults), a, a, 'delete');
  }

  /** Set a style key on the selection, or for the next typed text when the selection is collapsed. */
  async applyStyle(key, value) {
    if (key === 'font') await this.ed.ensureFamily(value);
    if (this.done) return;
    const [a, b] = this.range();
    if (a === b) {
      this.pending = { ...(this.pending || {}), [key]: value };
      this.loadFaces();
      this.focus();
      this.updateBar();
      return;
    }
    this.change(M.applyStyle(this.paras, a, b, { [key]: value }), this.sel[0], this.sel[1], 'style');
    this.focus();
  }

  toggle(key) {
    const st = this.currentStyle();
    this.applyStyle(key, st[key] !== true);
  }

  align(a) {
    const [s, e] = this.range();
    this.change(M.setAlign(this.paras, s, e, a), this.sel[0], this.sel[1], 'align');
    this.focus();
  }

  currentStyle() {
    const [a, b] = this.range();
    const st = M.selectionStyle(this.paras, a, b, this.defaults);
    return a === b && this.pending ? { ...st, ...this.pending } : st;
  }

  focus() {
    if (this.done) return;
    this.root.focus({ preventScroll: true });
    writeSelection(this.root, this.sel[0], this.sel[1]);
  }

  // ------------------------------------------------------------------ events

  bind() {
    const on = (target, type, fn, opt) => { target.addEventListener(type, fn, opt); this.cleanups.push(() => target.removeEventListener(type, fn, opt)); };
    const root = this.root;
    // The canvas must not see pointer events of the overlay and the toolbar (no select / drag under them).
    for (const n of [this.box, this.bar]) {
      for (const t of ['pointerdown', 'dblclick', 'contextmenu']) n.addEventListener(t, (e) => e.stopPropagation());
    }
    on(document, 'pointerdown', (e) => {
      const t = /** @type {Node} */ (e.target);
      if (this.box.contains(t) || this.bar.contains(t)) return;
      this.end('outside');
    }, true);
    on(document, 'selectionchange', () => {
      if (this.done || document.activeElement !== root || this.composing) return;
      const s = readSelection(root);
      if (!s) return;
      if (s[0] !== this.sel[0] || s[1] !== this.sel[1]) {
        if (s[1] !== this.caret || s[0] !== s[1]) this.pending = null;
        this.sel = s; this.caret = s[1];
        this.lastKind = '';
        this.updateBarSoon();
      }
    });
    root.addEventListener('keydown', (e) => this.onKey(e));
    root.addEventListener('beforeinput', (e) => this.onBeforeInput(/** @type {InputEvent} */ (e)));
    root.addEventListener('input', () => {
      if (this.composing) return;
      this.resync();
    });
    root.addEventListener('compositionstart', () => {
      this.composing = true;
      this.undoList.push({ paras: this.paras, sel: this.sel.slice() });
      this.redoList = [];
      this.lastKind = '';
    });
    root.addEventListener('compositionend', () => {
      this.composing = false;
      // Let the browser finish its own DOM change first.
      setTimeout(() => this.resync(), 0);
    });
    root.addEventListener('paste', (e) => {
      e.preventDefault();
      const dt = e.clipboardData;
      const pieces = M.sanitizePaste(dt?.getData('text/html') || null, dt?.getData('text/plain') || '');
      if (!pieces.length) return;
      const [a, b] = this.range();
      const st = this.typingStyle();
      const del = M.deleteRange(this.paras, a, b, this.defaults);
      const r = M.insertPieces(del, a, pieces, st, this.defaults);
      this.pending = null;
      this.change(r.paras, r.pos, r.pos, 'paste');
    });
    const copy = (e, cut) => {
      e.preventDefault();
      const [a, b] = this.range();
      if (a === b) return;
      const pieces = M.slicePieces(this.paras, a, b);
      e.clipboardData?.setData('text/plain', M.piecesText(pieces));
      e.clipboardData?.setData('text/html', M.piecesHtml(pieces));
      if (cut) this.deleteBetween(a, b);
    };
    root.addEventListener('copy', (e) => copy(e, false));
    root.addEventListener('cut', (e) => copy(e, true));
  }

  /** The DOM changed under us (IME, or a change the browser made anyway): read it back and rebuild. */
  resync() {
    if (this.done) return;
    const s = readSelection(this.root) || this.sel;
    const paras = readDom(this.root, this.paras);
    const changed = !M.sameParas(paras, this.paras);
    if (changed) this.paras = paras;
    this.render();
    this.setSel(s[0], s[1]);
    if (changed) this.updateBar();
  }

  onKey(e) {
    const ctrl = e.ctrlKey || e.metaKey;
    const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
    if (e.isComposing || this.composing) return;
    if (k === 'Escape') { e.preventDefault(); e.stopPropagation(); this.end('escape'); return; }
    if (k === 'Enter' && ctrl) { e.preventDefault(); e.stopPropagation(); this.end('done'); return; }
    if (k === ' ') e.stopPropagation(); // the canvas uses Space for panning
    if (k === 'Tab' && !ctrl && !e.altKey) { e.preventDefault(); e.stopPropagation(); this.insert('\t'); return; }
    if (!ctrl || e.altKey) return;
    if (k === 'b' || k === 'i' || k === 'u') {
      e.preventDefault(); e.stopPropagation();
      this.toggle(k === 'b' ? 'bold' : k === 'i' ? 'italic' : 'underline');
      return;
    }
    if (k === 'z' && !e.shiftKey) { e.preventDefault(); e.stopPropagation(); this.undo(); return; }
    if ((k === 'z' && e.shiftKey) || k === 'y') { e.preventDefault(); e.stopPropagation(); this.redo(); }
  }

  /** @param {InputEvent} e */
  onBeforeInput(e) {
    const t = e.inputType;
    if (t === 'insertCompositionText' || this.composing) return; // the browser's (not cancelable)
    e.preventDefault();
    const s = readSelection(this.root);
    if (s) this.sel = s;
    const ranges = typeof e.getTargetRanges === 'function' ? e.getTargetRanges() : [];
    if (t === 'insertText' || t === 'insertReplacementText') {
      let data = e.data ?? e.dataTransfer?.getData('text/plain') ?? '';
      data = data.replace(/\r\n?/g, '\n').replace(/\n/g, ' ');
      if (t === 'insertReplacementText' && ranges.length) {
        const [a, b] = rangeOffsets(this.root, ranges[0]);
        this.sel = [a, b];
      }
      if (data) this.insert(data, /\s/.test(data) ? 'word' : 'type');
      return;
    }
    if (t === 'insertParagraph') { this.insert('\n', 'para'); return; }
    if (t === 'insertLineBreak') { this.insert('\u2028', 'para'); return; }
    if (t.startsWith('delete')) {
      const [a, b] = this.range();
      if (a !== b) { this.deleteBetween(a, b); return; }
      if (ranges.length && !ranges[0].collapsed) {
        const [x, y] = rangeOffsets(this.root, ranges[0]);
        this.deleteBetween(x, y);
        return;
      }
      // No target range (rare): one character.
      const n = M.textLength(this.paras);
      if (/Backward/.test(t) && a > 0) this.deleteBetween(a - 1, a);
      else if (/Forward/.test(t) && a < n) this.deleteBetween(a, a + 1);
      return;
    }
    if (t === 'historyUndo') { this.undo(); return; }
    if (t === 'historyRedo') { this.redo(); return; }
    if (t === 'formatBold') { this.toggle('bold'); return; }
    if (t === 'formatItalic') { this.toggle('italic'); return; }
    if (t === 'formatUnderline') { this.toggle('underline'); }
    // Everything else (drops, rich formatting commands) is ignored.
  }

  // ------------------------------------------------------------------ toolbar

  buildBar() {
    const keep = (e) => { if (!(e.target instanceof HTMLSelectElement || e.target instanceof HTMLInputElement)) e.preventDefault(); };
    const btn = (cls, label, title, content, fn) => h('button', { type: 'button', class: `icon-btn ted-btn ${cls}`, title, 'aria-label': label, onclick: fn }, content);

    this.fontSel = h('select', { class: 'ted-font', 'aria-label': t('Font'), title: t('Font of the selected text') });
    this.fontSel.addEventListener('change', () => { if (this.fontSel.value) this.applyStyle('font', this.fontSel.value); });
    this.fillFonts([]);
    this.ed.fontFamilies().then((all) => { if (!this.done) { this.fillFonts(all); this.updateBar(); } });

    const list = h('datalist', { id: 'ted-sizes' }, SIZES.map((v) => h('option', { value: String(v) })));
    this.sizeIn = h('input', { class: 'ted-size num-input', type: 'number', min: '4', max: '400', step: '0.5', list: 'ted-sizes', 'aria-label': t('Size'), title: t('Size in points of the selected text (4 to 400)') });
    const sizeCommit = () => {
      const v = Math.round((+this.sizeIn.value) * 10) / 10;
      if (!(v >= 4 && v <= 400)) { this.updateBar(); return; }
      this.applyStyle('size', v);
    };
    this.sizeIn.addEventListener('change', sizeCommit);
    this.sizeIn.addEventListener('keydown', (e) => {
      e.stopPropagation();
      if (e.key === 'Enter') { e.preventDefault(); sizeCommit(); }
      if (e.key === 'Escape') { e.preventDefault(); this.focus(); }
    });

    this.bBtn = btn('ted-b', t('Bold'), t('Bold (Ctrl+B)'), 'B', () => this.toggle('bold'));
    this.iBtn = btn('ted-i', t('Italic'), t('Italic (Ctrl+I)'), 'I', () => this.toggle('italic'));
    this.uBtn = btn('ted-u', t('Underline'), t('Underline (Ctrl+U)'), 'U', () => this.toggle('underline'));

    this.colorChip = h('span', { class: 'ted-chip' });
    this.colorBtn = btn('ted-color', t('Colour'), t('Colour of the selected text'), this.colorChip, () => this.toggleSwatches());
    this.customIn = h('input', { type: 'color', 'aria-label': t('Custom colour'), title: t('Another colour…') });
    this.customIn.addEventListener('change', () => { this.applyStyle('color', normHex(this.customIn.value)); this.toggleSwatches(false); });
    this.swatches = h('div', { class: 'ted-swatches', hidden: true },
      SWATCHES.map((c) => h('button', { type: 'button', class: 'ted-swatch', style: { background: c }, title: c, 'aria-label': t('Colour {value}', { value: c }),
        onclick: () => { this.applyStyle('color', normHex(c)); this.toggleSwatches(false); } })),
      h('label', { class: 'ted-custom' }, this.customIn, h('span', null, t('Custom…'))));

    this.alignBtns = ['left', 'center', 'right', 'justify'].map((a) => {
      const label = { left: t('Align left'), center: t('Align centre'), right: t('Align right'), justify: t('Align justified') }[a];
      const b = btn(`ted-align-${a}`, label, t('{action} (the paragraphs of the selection)', { action: label }), icon(`i-align-${a}`), () => this.align(a));
      b.dataset.align = a;
      return b;
    });

    const plain = h('button', { type: 'button', class: 'btn ted-plain', title: t('Edit as plain text in a dialog (keeps the formatting of the text you don\u2019t change)'), onclick: () => this.end('plain') }, t('Plain text\u2026'));
    const done = h('button', { type: 'button', class: 'btn primary ted-done', title: t('Done (Esc, or click outside the box)'), onclick: () => this.end('done') }, icon('i-check'), t('Done'));

    const bar = h('div', { class: 'ted-bar', role: 'toolbar', 'aria-label': t('Text formatting'), onmousedown: keep },
      this.fontSel, this.sizeIn, list, h('span', { class: 'ted-sep' }),
      this.bBtn, this.iBtn, this.uBtn,
      h('span', { class: 'ted-colorwrap' }, this.colorBtn, this.swatches), h('span', { class: 'ted-sep' }),
      ...this.alignBtns, h('span', { class: 'ted-sep' }), plain, done);
    bar.addEventListener('keydown', (e) => { e.stopPropagation(); if (e.key === 'Escape' && !(e.target instanceof HTMLInputElement)) { e.preventDefault(); this.focus(); } });
    this.fontSel.addEventListener('blur', () => setTimeout(() => { if (!this.done && !this.bar.contains(document.activeElement)) this.focus(); }, 0));
    return bar;
  }

  toggleSwatches(on) {
    const show = on ?? this.swatches.hidden;
    this.swatches.hidden = !show;
  }

  fillFonts(all) {
    const project = this.ed.project;
    const fams = project.fonts?.families || [];
    const book = [...new Set(fams.map((f) => f.family))].sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }));
    const status = (f) => fams.find((x) => String(x.family).toLowerCase() === String(f).toLowerCase())?.status;
    const sel = this.fontSel;
    sel.textContent = '';
    sel.append(h('option', { value: '', class: 'ted-mixed' }, t('(several)')));
    sel.append(h('optgroup', { label: t('In this book') }, book.map((f) => h('option', { value: f }, status(f) === 'missing' ? t('{font} (missing)', { font: f }) : f))));
    const rest = all.map((f) => f.family).filter((f) => !book.includes(f));
    if (rest.length) sel.append(h('optgroup', { label: t('All fonts') }, rest.map((f) => h('option', { value: f }, f))));
  }

  updateBarSoon() {
    if (this.barRaf) return;
    this.barRaf = requestAnimationFrame(() => { this.barRaf = 0; this.updateBar(); });
  }

  updateBar() {
    if (this.done) return;
    const st = this.currentStyle();
    const fam = st.font;
    if (fam && ![...this.fontSel.options].some((o) => o.value === fam)) {
      this.fontSel.append(h('option', { value: fam }, t('{font} (missing)', { font: fam })));
    }
    if (document.activeElement !== this.fontSel) this.fontSel.value = fam || '';
    if (document.activeElement !== this.sizeIn) this.sizeIn.value = st.size == null ? '' : String(st.size);
    this.sizeIn.placeholder = st.size == null ? t('Mixed') : '';
    const press = (b, v) => { b.setAttribute('aria-pressed', String(v === true)); b.classList.toggle('mixed', v === null); };
    press(this.bBtn, st.bold); press(this.iBtn, st.italic); press(this.uBtn, st.underline);
    this.colorChip.style.background = st.color ? hex6(st.color) : 'linear-gradient(135deg,#000 50%,#fff 50%)';
    this.customIn.value = hex6(st.color || '#000000');
    const [a, b] = this.range();
    const al = M.alignIn(this.paras, a, b);
    for (const btn of this.alignBtns) btn.setAttribute('aria-pressed', String(btn.dataset.align === al));
  }

  // ------------------------------------------------------------------ end

  /**
   * End editing and hand the paragraphs over (the Editor makes the one undo step).
   * @param {string} how 'escape' | 'outside' | 'done' | 'plain' | 'cancel'
   */
  end(how = 'done') {
    if (this.done) return;
    if (this.composing) this.resync();
    this.done = true;
    cancelAnimationFrame(this.raf);
    if (this.barRaf) cancelAnimationFrame(this.barRaf);
    for (const fn of this.cleanups) fn();
    const hadFocus = this.box.contains(document.activeElement) || this.bar.contains(document.activeElement);
    this.box.remove();
    this.bar.remove();
    setEditingText(null);
    if (hadFocus && how !== 'outside') this.ed.canvas.scroller.focus({ preventScroll: true });
    this.ed.redraw();
    this.onDone(M.sameParas(this.paras, this.orig) ? this.orig : M.finishParas(this.orig, this.paras), how);
  }
}
