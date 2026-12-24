// The spread canvas: one spread at a time, fit / zoom / pan, devicePixelRatio, guides overlay.
//
// Zoom is a percentage of real size (100 % = 96 CSS px per inch). The canvas only covers the visible part
// of the spread (architecture §7): on scroll it moves and re-renders. Images are requested at the size the
// current zoom needs; the frame is drawn at once with what is loaded and redrawn as better bitmaps arrive.

import { h, debounce } from '../util/dom.js';
import { CSS_PX_PER_MM } from '../util/units.js';
import { spreadArea, hitTest } from '../model/geometry.js';
import { drawSpread, prepareSpread } from '../render/renderer.js';
import { drawOverlay } from './overlay.js';
import { s as svgEl } from '../util/dom.js';
import { t } from '../i18n.js';

export const ZOOM_MIN = 0.1;
export const ZOOM_MAX = 8;
const MARGIN = 36; // CSS px around the spread

export class CanvasView {
  /**
   * @param {{project:any, store:import('../render/images.js').ImageStore,
   *          onSelect:(el:any)=>void, onZoom:(z:number, fit:boolean)=>void}} opts
   */
  constructor({ project, store, onSelect, onZoom }) {
    this.project = project;
    this.store = store;
    this.onSelect = onSelect;
    this.onZoom = onZoom;
    this.doc = null;
    this.zoom = 1;
    this.fitMode = true;
    this.guides = true;
    this.hover = null;
    this.selected = null;
    this.gen = 0;
    this.raf = 0;
    this.loadSoon = debounce(() => this.load(), 150);
    /** After an edit: fetch new pictures / sizes without the Loading… note (editor.md §10.6). */
    this.loadQuiet = debounce(() => this.load(true), 250);

    this.paper = h('div', { class: 'paper' });
    this.canvas = h('canvas', { class: 'spread-canvas', 'aria-hidden': 'true' });
    this.svg = /** @type {SVGSVGElement} */ (/** @type {unknown} */ (svgEl('svg', { class: 'overlay', preserveAspectRatio: 'none' })));
    this.labels = h('div', { class: 'page-labels' });
    this.sizer = h('div', { class: 'sizer' }, this.paper, this.canvas, this.svg, this.labels);
    this.scroller = h('div', { class: 'scroller', tabindex: '0', 'aria-label': t('Spread canvas') }, this.sizer);
    this.status = h('div', { class: 'canvas-status', role: 'status' });
    this.el = h('div', { class: 'canvas-view' }, this.scroller, this.status);

    this.scroller.addEventListener('scroll', () => this.schedule());
    this.ro = new ResizeObserver(() => { if (this.fitMode) this.fit(); else this.layout(); });
    this.ro.observe(this.scroller);
    this.unsub = store.onLoad(() => this.schedule());
    this.bindPointer();
  }

  /** Show a spread document. */
  setDoc(doc) {
    this.doc = doc;
    this.hover = null;
    this.selected = null;
    if (this.fitMode) this.fit(); else this.layout();
    this.load();
  }

  /** CSS px per mm at the current zoom. */
  get pxPerMm() { return this.zoom * CSS_PX_PER_MM; }

  area() { return this.doc ? spreadArea(this.doc.info, 'bleed') : [0, 0, 100, 100]; }

  fitZoom() {
    const [, , bw, bh] = this.area();
    const vw = this.scroller.clientWidth - 2 * MARGIN;
    const vh = this.scroller.clientHeight - 2 * MARGIN - 18;
    if (vw <= 0 || vh <= 0) return this.zoom;
    return clampZoom(Math.min(vw / (bw * CSS_PX_PER_MM), vh / (bh * CSS_PX_PER_MM)));
  }

  fit() {
    this.fitMode = true;
    this.zoom = this.fitZoom();
    this.layout();
    this.scroller.scrollLeft = 0;
    this.scroller.scrollTop = 0;
    this.onZoom(this.zoom, true);
    this.loadSoon();
  }

  /**
   * Set the zoom, keeping the spread point under (ax, ay) (scroller client coords; default centre) in place.
   */
  setZoom(z, ax, ay) {
    z = clampZoom(z);
    if (!this.doc) { this.zoom = z; return; }
    const sc = this.scroller;
    if (ax === undefined) { ax = sc.clientWidth / 2; ay = sc.clientHeight / 2; }
    const before = this.clientToMm(ax, ay);
    this.fitMode = false;
    this.zoom = z;
    this.layout();
    const [bx, by] = this.area();
    const s = this.pxPerMm;
    sc.scrollLeft = this.ox + (before[0] - bx) * s - ax;
    sc.scrollTop = this.oy + (before[1] - by) * s - ay;
    this.onZoom(this.zoom, false);
    this.schedule();
    this.loadSoon();
  }

  /** Spread mm under a point in scroller client coordinates. */
  clientToMm(cx, cy) {
    const [bx, by] = this.area();
    const s = this.pxPerMm;
    return [bx + (this.scroller.scrollLeft + cx - this.ox) / s, by + (this.scroller.scrollTop + cy - this.oy) / s];
  }

  /** Scroller client coordinates of a spread point (inverse of clientToMm). */
  mmToClient(x, y) {
    const [bx, by] = this.area();
    const s = this.pxPerMm;
    return [(x - bx) * s + this.ox - this.scroller.scrollLeft, (y - by) * s + this.oy - this.scroller.scrollTop];
  }

  /** Spread mm under a pointer / mouse / drag event. */
  eventMm(e) {
    const r = this.scroller.getBoundingClientRect();
    return this.clientToMm(e.clientX - r.left, e.clientY - r.top);
  }

  /**
   * Edit mode (editor.md §10.6): pointer events go to the handler first; panning moves to the middle
   * button, Space+drag, the wheel and the scrollbars. null = read-only behaviour (left drag pans).
   * Handler: {down(e, mm)→bool, move(e, mm), up(e, mm), cancel(), hover(e, mm)→cursor, dblclick(e, mm),
   *           wheel(e, mm)→bool, overlay(svg, {pxPerMm})}
   */
  setInteraction(handler) {
    this.interaction = handler || null;
    this.drawOverlay();
  }

  layout() {
    if (!this.doc) return;
    const [, , bw, bh] = this.area();
    const s = this.pxPerMm;
    const W = bw * s, H = bh * s;
    const vw = this.scroller.clientWidth, vh = this.scroller.clientHeight;
    this.ox = Math.max(MARGIN, (vw - W) / 2);
    this.oy = Math.max(MARGIN + 18, (vh - H) / 2);
    this.sizer.style.width = `${Math.max(vw, W + 2 * MARGIN)}px`;
    this.sizer.style.height = `${Math.max(vh, H + 2 * MARGIN + 18)}px`;
    Object.assign(this.paper.style, { left: `${this.ox}px`, top: `${this.oy}px`, width: `${W}px`, height: `${H}px` });
    Object.assign(this.svg.style, { left: `${this.ox}px`, top: `${this.oy}px`, width: `${W}px`, height: `${H}px` });
    this.layoutLabels();
    this.drawOverlay();
    // Paint now so the canvas never lags behind the paper and overlay after a layout change.
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    this.paint();
  }

  layoutLabels() {
    this.labels.textContent = '';
    if (!this.doc) return;
    const [bx] = this.area();
    const s = this.pxPerMm;
    const info = this.doc.info;
    for (const p of info.pages || []) {
      const [x, , w] = p.rect;
      if (w * s < 30) continue;
      let text = p.label || '';
      this.labels.append(h('div', {
        class: 'page-label',
        style: { left: `${this.ox + (x - bx) * s}px`, top: `${this.oy - 20}px`, width: `${w * s}px` },
      }, text));
    }
  }

  drawOverlay() {
    if (!this.doc) return;
    const it = this.interaction;
    drawOverlay(this.svg, { info: this.doc.info, doc: this.doc, guides: this.guides, hover: it ? null : this.hover, selected: it ? null : this.selected, pxPerMm: this.pxPerMm });
    if (it && it.overlay) it.overlay(this.svg, { pxPerMm: this.pxPerMm });
  }

  /** Show a persistent message over the canvas (null clears it). */
  setMessage(text, isError = false) {
    this.message = text || '';
    this.status.textContent = this.message;
    this.status.classList.toggle('error', !!text && isError);
  }

  setGuides(on) { this.guides = on; this.drawOverlay(); }

  select(el) {
    this.selected = el;
    this.drawOverlay();
  }

  schedule() {
    if (this.raf) return;
    this.raf = requestAnimationFrame(() => { this.raf = 0; this.paint(); });
  }

  /** Request the bitmaps and fonts the current zoom needs; repaint when they are in. */
  load(quiet = false) {
    if (!this.doc) return;
    const gen = ++this.gen;
    const dpr = window.devicePixelRatio || 1;
    if (!quiet && !this.message) this.status.textContent = 'Loading…';
    if (!quiet) this.status.classList.add('busy');
    prepareSpread(this.project, this.doc, this.store, { scale: this.pxPerMm * dpr, quality: 'screen' })
      .then(() => {
        if (gen !== this.gen) return;
        this.status.textContent = this.message || '';
        this.status.classList.remove('busy');
        this.schedule();
      });
  }

  paint() {
    if (!this.doc) return;
    const [bx, by, bw, bh] = this.area();
    const s = this.pxPerMm;
    const sc = this.scroller;
    // Visible part of the spread, in sizer CSS px.
    const vx0 = Math.max(this.ox, sc.scrollLeft), vy0 = Math.max(this.oy, sc.scrollTop);
    const vx1 = Math.min(this.ox + bw * s, sc.scrollLeft + sc.clientWidth);
    const vy1 = Math.min(this.oy + bh * s, sc.scrollTop + sc.clientHeight);
    if (vx1 <= vx0 || vy1 <= vy0) { this.canvas.style.display = 'none'; return; }
    this.canvas.style.display = '';
    const dpr = window.devicePixelRatio || 1;
    const cw = Math.round((vx1 - vx0) * dpr), ch = Math.round((vy1 - vy0) * dpr);
    if (this.canvas.width !== cw) this.canvas.width = cw;
    if (this.canvas.height !== ch) this.canvas.height = ch;
    Object.assign(this.canvas.style, { left: `${vx0}px`, top: `${vy0}px`, width: `${vx1 - vx0}px`, height: `${vy1 - vy0}px` });
    const ctx = this.canvas.getContext('2d');
    const u = s * dpr;
    const mx = bx + (vx0 - this.ox) / s, my = by + (vy0 - this.oy) / s;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, cw, ch);
    ctx.setTransform(u, 0, 0, u, -mx * u, -my * u);
    try {
      drawSpread(ctx, this.project, this.doc, this.store, { clip: 'bleed', placeholders: true, quality: 'screen' });
    } catch (e) {
      console.error('Render failed', e);
    }
  }

  bindPointer() {
    const sc = this.scroller;
    let drag = null;
    this.capture = null;
    this.spaceDown = false;
    const onKey = (e) => {
      if (e.key !== ' ' || (e.target instanceof Element && /^(INPUT|TEXTAREA|SELECT|BUTTON)$/.test(e.target.tagName))) return;
      if (!this.interaction) return;
      this.spaceDown = e.type === 'keydown';
      sc.classList.toggle('space-pan', this.spaceDown);
      if (e.type === 'keydown') e.preventDefault();
    };
    window.addEventListener('keydown', onKey);
    window.addEventListener('keyup', onKey);
    this.unbindKeys = () => { window.removeEventListener('keydown', onKey); window.removeEventListener('keyup', onKey); };
    sc.addEventListener('pointerdown', (e) => {
      const it = this.interaction;
      if (it && e.button === 0 && !this.spaceDown) {
        sc.focus({ preventScroll: true });
        if (it.down(e, this.eventMm(e))) {
          this.capture = e.pointerId;
          try { sc.setPointerCapture(e.pointerId); } catch { /* ignore */ }
          e.preventDefault();
        }
        return;
      }
      if (e.button !== 0 && e.button !== 1) return;
      if (e.button === 1) e.preventDefault();
      drag = { x: e.clientX, y: e.clientY, sl: sc.scrollLeft, st: sc.scrollTop, moved: false, id: e.pointerId };
      sc.focus({ preventScroll: true });
    });
    sc.addEventListener('dblclick', (e) => { if (this.interaction?.dblclick) this.interaction.dblclick(e, this.eventMm(e)); });
    sc.addEventListener('pointermove', (e) => {
      if (this.capture === e.pointerId && this.interaction) { this.interaction.move(e, this.eventMm(e)); return; }
      if (drag && drag.id === e.pointerId && (e.buttons & 5)) {
        const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
        if (!drag.moved && Math.hypot(dx, dy) > 4) {
          drag.moved = true;
          sc.setPointerCapture(e.pointerId);
          sc.classList.add('panning');
        }
        if (drag.moved) { sc.scrollLeft = drag.sl - dx; sc.scrollTop = drag.st - dy; }
        return;
      }
      if (this.interaction) {
        const cur = this.interaction.hover ? this.interaction.hover(e, this.eventMm(e)) : '';
        sc.style.cursor = this.spaceDown ? '' : (cur || '');
        return;
      }
      this.updateHover(e);
    });
    const end = (e) => {
      if (this.capture === e.pointerId) {
        this.capture = null;
        try { sc.releasePointerCapture(e.pointerId); } catch { /* ignore */ }
        if (this.interaction) { if (e.type === 'pointerup') this.interaction.up(e, this.eventMm(e)); else this.interaction.cancel(); }
        return;
      }
      if (!drag || drag.id !== e.pointerId) return;
      const wasClick = !drag.moved && e.type === 'pointerup' && e.button === 0 && !this.interaction;
      drag = null;
      sc.classList.remove('panning');
      if (wasClick) {
        const el = this.hit(e);
        this.select(el);
        this.onSelect(el);
      }
    };
    sc.addEventListener('pointerup', end);
    sc.addEventListener('pointercancel', end);
    sc.addEventListener('pointerleave', () => { if (this.hover) { this.hover = null; this.drawOverlay(); } });
    sc.addEventListener('wheel', (e) => {
      if (this.interaction?.wheel && this.interaction.wheel(e, this.eventMm(e))) { e.preventDefault(); return; }
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      const r = sc.getBoundingClientRect();
      const f = Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0018));
      this.setZoom(this.zoom * f, e.clientX - r.left, e.clientY - r.top);
    }, { passive: false });
  }

  hit(e) {
    if (!this.doc?.spread) return null;
    const r = this.scroller.getBoundingClientRect();
    const [x, y] = this.clientToMm(e.clientX - r.left, e.clientY - r.top);
    return hitTest(this.doc.spread.elements || [], x, y);
  }

  updateHover(e) {
    const el = this.hit(e);
    if (el !== this.hover) {
      this.hover = el;
      this.scroller.classList.toggle('over-element', !!el);
      this.drawOverlay();
    }
  }

  destroy() {
    this.ro.disconnect();
    this.unsub();
    this.unbindKeys?.();
    cancelAnimationFrame(this.raf);
  }
}

export function clampZoom(z) {
  return Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, z));
}
