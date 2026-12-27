// Project screen (FotoLibro-like editor shell, read-only in M1):
//   top bar     — back to projects, title/product, zoom −, slider, zoom +, 100 %, fit, guides, preview
//   left        — spread navigator (live thumbnails)
//   centre      — spread canvas with fold line, bleed and safe-area overlays
//   right       — Element (inspector) / Problems / Fonts
//   bottom bar  — page count, spread navigation (first/prev/current/next/last), page numbering, export size
//   drawer      — Images / Layouts / Backgrounds / Cliparts / Masks

import { h, icon, mount } from '../util/dom.js';
import { api, ApiError } from '../api.js';
import { CanvasView, ZOOM_MIN, ZOOM_MAX } from './canvas-view.js';
import { Navigator } from './navigator.js';
import { Drawer } from './drawer.js';
import { Preview } from './preview.js';
import { renderInspector, renderProperties } from './inspector.js';
import { renderProblems, renderFonts, countProblems } from './problems.js';
import { storeFor } from './thumbs.js';
import { openExportDialog } from '../export/export-dialog.js';
import { Editor } from '../editor/editor.js';
import { t, tn, num } from '../i18n.js';

const SLIDER_STEPS = 1000;
const zToSlider = (z) => Math.round(Math.log(z / ZOOM_MIN) / Math.log(ZOOM_MAX / ZOOM_MIN) * SLIDER_STEPS);
const sliderToZ = (v) => ZOOM_MIN * Math.pow(ZOOM_MAX / ZOOM_MIN, v / SLIDER_STEPS);

export class Viewer {
  /**
   * @param {HTMLElement} root
   * @param {{app:any, pid:string, navigate:(hash:string, replace?:boolean)=>void}} opts
   */
  constructor(root, { app, pid, navigate }) {
    this.root = root;
    this.app = app;
    this.pid = pid;
    this.navigate = navigate;
    this.docs = new Map();
    this.sid = null;
    this.preview = null;
    this.selected = null;
    this.sideTab = localStorage.getItem('pliego.sideTab') || 'element';
    this.guides = localStorage.getItem('pliego.guides') !== '0';
  }

  async open() {
    mount(this.root, h('div', { class: 'loading-screen' }, h('div', { class: 'spinner' }), t('Opening project…')));
    try {
      this.project = await api.project(this.pid);
    } catch (e) {
      this.showOpenError(e);
      return false;
    }
    this.project.id = this.project.id || this.pid;
    this.store = storeFor(this.pid);
    this.order = (this.project.spreads || []).map((s) => s.id);
    this.build();
    if (this.app?.read_only === false) {
      // M3a: the browser edits and saves the book (editor.md §10).
      try {
        this.editor = new Editor(this);
        await this.editor.start();
        this.nav.setEdit({
          canEdit: () => !!this.editor?.session?.editing,
          onAdd: (after) => this.editor.spreads.add(after ?? undefined),
          onDelete: (sid) => this.editor.spreads.remove(sid),
          onMove: (sid, beforeId) => this.editor.spreads.moveTo(sid, beforeId),
          onStep: (sid, dir) => this.editor.spreads.step(sid, dir),
        });
      } catch (e) {
        console.error('The editor could not start', e);
        this.editor?.destroy();
        this.editor = null;
      }
    }
    return true;
  }

  showOpenError(e) {
    const err = e instanceof ApiError ? e : new ApiError(0, 'internal', String(e));
    mount(this.root, h('div', { class: 'error-screen' },
      h('h1', null, err.status === 404 ? t('Project not found') : t('This project cannot be opened')),
      h('p', null, err.message),
      err.extra?.file ? h('p', { class: 'mono' }, `${err.extra.file}:${err.extra.line ?? '?'}:${err.extra.column ?? '?'}`) : null,
      h('a', { class: 'btn', href: '#/' }, icon('i-back'), t('All projects'))));
  }

  /** Load a spread document (cached). Unreadable spreads resolve to {info, spread: null, loadError}. */
  loadSpread(sid) {
    let p = this.docs.get(sid);
    if (!p) {
      p = api.spread(this.pid, sid).catch((err) => {
        const info = this.project.spreads.find((s) => s.id === sid);
        if (!info) throw err;
        return { id: sid, rev: null, info, spread: null, problems: [], loadError: err };
      });
      this.docs.set(sid, p);
    }
    return p;
  }

  build() {
    const p = this.project;
    const book = p.book || {};
    const btn = (name, title, fn, extra = {}) =>
      h('button', { type: 'button', class: 'icon-btn', title, 'aria-label': title, onclick: fn, ...extra }, icon(name));

    // Top bar
    this.zoomSlider = h('input', {
      type: 'range', class: 'zoom-slider', min: '0', max: String(SLIDER_STEPS), value: '500', 'aria-label': t('Zoom'),
      oninput: (e) => this.canvas.setZoom(sliderToZ(+e.target.value)),
    });
    this.zoomLabel = h('button', { type: 'button', class: 'zoom-label', title: t('Actual size (1)'), onclick: () => this.canvas.setZoom(1) }, '100 %');
    this.fitBtn = btn('i-fit', t('Fit spread (0)'), () => this.canvas.fit());
    this.guidesBtn = btn('i-guides', t('Bleed, safe area and fold guides (G)'), () => this.toggleGuides(), { 'aria-pressed': String(this.guides) });
    const size = t('{w} × {h} cm', { w: fmtCm(book.page?.width), h: fmtCm(book.page?.height) });
    const top = this.topbar = h('header', { class: 'topbar' },
      h('a', { class: 'brand', href: '#/', title: t('All projects') }, icon('i-book'), h('span', null, 'Pliego')),
      h('div', { class: 'doc-title' },
        h('div', { class: 'title', title: book.title }, book.title || p.id),
        h('div', { class: 'subtitle' }, [book.product?.name, size].filter(Boolean).join(' · '))),
      this.app?.read_only !== false ? h('span', { class: 'badge', title: t('Milestone 1 is a read-only viewer') }, t('Read-only')) : null,
      h('div', { class: 'spacer' }),
      h('div', { class: 'toolgroup', role: 'group', 'aria-label': t('Zoom') },
        btn('i-zoom-out', t('Zoom out (−)'), () => this.canvas.setZoom(this.canvas.zoom / 1.25)),
        this.zoomSlider,
        btn('i-zoom-in', t('Zoom in (+)'), () => this.canvas.setZoom(this.canvas.zoom * 1.25)),
        this.zoomLabel, this.fitBtn),
      h('div', { class: 'toolgroup' }, this.guidesBtn,
        h('button', { type: 'button', class: 'btn', title: t('Make the image files to print this book'), onclick: () => this.openExport() }, icon('i-export'), h('span', null, t('Export for printing'))),
        h('button', { type: 'button', class: 'btn primary', title: t('Full-screen preview (F)'), onclick: () => this.openPreview() }, icon('i-preview'), h('span', null, t('Preview')))));

    // Canvas
    this.canvas = new CanvasView({
      project: p, store: this.store,
      onSelect: (el) => { this.selected = el; this.renderSide(el ? 'element' : null); },
      onZoom: (z, fit) => {
        this.zoomSlider.value = String(zToSlider(z));
        this.zoomLabel.textContent = `${Math.round(z * 100)} %`;
        this.fitBtn.classList.toggle('active', fit);
      },
    });
    this.canvas.guides = this.guides;

    // Navigator
    this.nav = new Navigator({ project: p, loadSpread: (sid) => this.loadSpread(sid), onPick: (sid) => this.go(sid) });

    // Side panel
    this.sideTabs = h('div', { class: 'side-tabs', role: 'tablist' });
    this.sideBody = h('div', { class: 'side-body' });
    const side = h('aside', { class: 'side' }, this.sideTabs, this.sideBody);

    // Bottom bar
    this.spreadSelect = h('select', { class: 'spread-select', 'aria-label': t('Current spread'), onchange: (e) => this.go(e.target.value) },
      (p.spreads || []).map((s) => h('option', { value: s.id }, s.label)));
    const pc = p.geometry?.page_count;
    const rule = book.product?.page_count;
    const status = h('footer', { class: 'statusbar' },
      this.statusLeft = h('div', { class: 'status-left' },
        h('span', { class: 'stat', title: rule ? t('Product allows {min}–{max} pages in steps of {step}', { min: rule.min, max: rule.max, step: rule.step }) : '' },
          ...withStrong(pc == null ? t('{n} pages', { n: '–' }) : tn(pc, '{n} page', '{n} pages'), String(pc ?? '–'))),
        p.geometry?.spine != null && book.cover ? h('span', { class: 'stat' }, t('spine {mm} mm', { mm: fmtNum(p.geometry.spine) })) : null,
        h('span', { class: 'stat' }, tn((p.spreads || []).length, '{n} spread', '{n} spreads'))),
      this.spreadNav = h('div', { class: 'spread-nav', role: 'group', 'aria-label': t('Spread navigation') },
        btn('i-first', t('First spread (Home)'), () => this.goIndex(0)),
        btn('i-prev', t('Previous spread (Page Up)'), () => this.step(-1)),
        this.spreadSelect,
        btn('i-next', t('Next spread (Page Down)'), () => this.step(1)),
        btn('i-last', t('Last spread (End)'), () => this.goIndex(this.order.length - 1))),
      h('div', { class: 'status-right' },
        h('span', { class: 'stat' }, t('Page numbers: {style}', { style: book.page_numbers && book.page_numbers.style !== 'none' ? ({ arabic: '1, 2, 3', roman: 'i, ii, iii', ROMAN: 'I, II, III' }[book.page_numbers.style] || book.page_numbers.style) : t('none') })),
        this.exportStat = h('span', { class: 'stat' })));

    this.drawer = new Drawer({ project: p });

    this.shell = h('div', { class: 'viewer' }, top, this.nav.el, h('main', { class: 'center' }, this.canvas.el), side, status, this.drawer.el);
    mount(this.root, this.shell);
    this.renderSide();
  }

  renderSide(forceTab) {
    if (forceTab) this.sideTab = forceTab;
    localStorage.setItem('pliego.sideTab', this.sideTab);
    const c = countProblems(this.project.problems);
    const n = c.error + c.warning;
    const tabs = [
      ['element', this.editor ? t('Properties') : t('Element')],
      ['problems', n ? t('Problems ({n})', { n }) : t('Problems')],
      ['fonts', t('Fonts')],
    ];
    mount(this.sideTabs, tabs.map(([id, label]) => h('button', {
      type: 'button', role: 'tab', class: 'side-tab' + (this.sideTab === id ? ' active' : '') + (id === 'problems' && c.error ? ' has-errors' : ''),
      'aria-selected': String(this.sideTab === id), onclick: () => this.renderSide(id),
    }, label)));
    let body;
    if (this.sideTab === 'problems') body = renderProblems(this.project.problems, (pr) => this.pickProblem(pr), (sid) => (this.project.spreads || []).find((s) => s.id === sid)?.label);
    else if (this.sideTab === 'fonts') body = renderFonts(this.project, this.editor?.started && this.editor.canEdit() ? (fam) => this.editor.fetchFont(fam) : null);
    else if (this.editor?.started) body = renderProperties(this.editor);
    else body = this.currentDoc ? renderInspector(this.project, this.currentDoc, this.selected) : h('p', { class: 'hint' }, t('Loading…'));
    mount(this.sideBody, body);
  }

  async pickProblem(pr) {
    if (!pr.spread) return;
    await this.go(pr.spread);
    if (pr.element) {
      const el = (this.currentDoc?.spread?.elements || []).find((e) => e.id === pr.element);
      if (el) { this.selected = el; this.canvas.select(el); this.renderSide('problems'); }
    }
  }

  /** Route entry: show a spread (default: the first), optionally in preview. */
  async show(sid, preview = false) {
    if (!sid || !this.order.includes(sid)) {
      sid = this.order[0];
      if (!sid) {
        mount(this.canvas.el, h('p', { class: 'hint pad' }, t('This project has no spreads.')));
        return;
      }
      this.navigate(`#/p/${encodeURIComponent(this.pid)}/${encodeURIComponent(sid)}${preview ? '/preview' : ''}`, true);
      return;
    }
    if (sid !== this.sid) await this.setSpread(sid);
    if (preview && !this.preview) this.mountPreview();
    else if (!preview && this.preview) { this.preview.destroy(); this.preview = null; }
    if (this.preview) this.preview.show(sid);
  }

  async setSpread(sid) {
    this.sid = sid;
    this.nav.setCurrent(sid);
    this.spreadSelect.value = sid;
    const doc = await this.loadSpread(sid);
    if (this.sid !== sid) return;
    this.currentDoc = doc;
    this.selected = null;
    this.canvas.setDoc(doc);
    this.editor?.onSpread(sid);
    const ex = doc.info.export_px;
    const book = this.project.book || {};
    this.exportStat.textContent = ex ? t('Book size at {dpi} dpi: {w} × {h} px', { dpi: String(book.export?.dpi || 300), w: String(ex[0]), h: String(ex[1]) }) : ''; // the book's own size; a print product's size is in Export for printing
    if (doc.loadError) {
      const e = doc.loadError;
      this.canvas.setMessage(e.extra?.line
        ? t('Cannot read {file} (line {line}): {error}', { file: doc.info.file, line: String(e.extra.line), error: e.message })
        : t('Cannot read {file}: {error}', { file: doc.info.file, error: e.message }), true);
    } else {
      this.canvas.setMessage(null);
    }
    this.renderSide();
  }

  go(sid) {
    const suffix = this.preview ? '/preview' : '';
    this.navigate(`#/p/${encodeURIComponent(this.pid)}/${encodeURIComponent(sid)}${suffix}`, true);
  }

  goIndex(i) { const sid = this.order[i]; if (sid) this.go(sid); }

  step(d) {
    const i = this.order.indexOf(this.sid);
    this.goIndex(Math.min(this.order.length - 1, Math.max(0, i + d)));
  }

  toggleGuides() {
    this.guides = !this.guides;
    localStorage.setItem('pliego.guides', this.guides ? '1' : '0');
    this.guidesBtn.setAttribute('aria-pressed', String(this.guides));
    this.canvas.setGuides(this.guides);
  }

  openPreview() {
    if (!this.sid) return;
    this.navigate(`#/p/${encodeURIComponent(this.pid)}/${encodeURIComponent(this.sid)}/preview`, false);
  }

  closePreview() {
    this.navigate(`#/p/${encodeURIComponent(this.pid)}/${encodeURIComponent(this.sid)}`, true);
  }

  mountPreview() {
    this.preview = new Preview({
      project: this.project, store: this.store, order: this.order,
      loadSpread: (sid) => this.loadSpread(sid),
      onNavigate: (sid) => this.go(sid),
      onClose: () => this.closePreview(),
    });
    this.preview.mount(document.body);
  }

  /** Global keyboard handling. Returns true when handled. */
  onKey(e) {
    if (this.preview) return this.preview.onKey(e);
    if (this.editor && this.editor.onKey(e)) return true;
    if (e.ctrlKey || e.metaKey || e.altKey) return false;
    switch (e.key) {
      case 'ArrowLeft': case 'ArrowUp': case 'PageUp': this.step(-1); return true;
      case 'ArrowRight': case 'ArrowDown': case 'PageDown': this.step(1); return true;
      case 'Home': this.goIndex(0); return true;
      case 'End': this.goIndex(this.order.length - 1); return true;
      case 'f': case 'F': this.openPreview(); return true;
      case '+': case '=': this.canvas.setZoom(this.canvas.zoom * 1.25); return true;
      case '-': case '_': this.canvas.setZoom(this.canvas.zoom / 1.25); return true;
      case '0': this.canvas.fit(); return true;
      case '1': this.canvas.setZoom(1); return true;
      case 'g': case 'G': this.toggleGuides(); return true;
      case 'Escape':
        if (this.selected) { this.selected = null; this.canvas.select(null); this.renderSide(); return true; }
        return false;
      default: return false;
    }
  }

  /** Export for printing reads the files: save everything first (editor.md §10.2). */
  async openExport() {
    if (this.editor && !(await this.editor.flush())) {
      toastMsg(t('Your latest changes are not saved yet, so the export uses the last saved version of the book.'));
    }
    openExportDialog({ app: this.app, pid: this.pid, project: this.project });
  }

  /** The spreads changed (added, deleted, reordered): select list, order, navigator. */
  refreshSpreads() {
    const p = this.project;
    this.order = (p.spreads || []).map((s) => s.id);
    mount(this.spreadSelect, (p.spreads || []).map((s) => h('option', { value: s.id }, s.label)));
    if (this.sid && this.order.includes(this.sid)) this.spreadSelect.value = this.sid;
    this.nav.rebuild();
    if (this.preview) this.preview.order = this.order;
    if (this.sid && !this.order.includes(this.sid) && this.order[0]) this.go(this.order[0]);
  }

  destroy() {
    this.editor?.destroy();
    this.editor = null;
    this.preview?.destroy();
    this.canvas?.destroy();
    this.nav?.destroy();
  }
}

function toastMsg(text) {
  let box = document.querySelector('.toasts');
  if (!box) { box = h('div', { class: 'toasts', role: 'status', 'aria-live': 'polite' }); document.body.append(box); }
  const el = h('div', { class: 'toast error' }, text);
  box.append(el);
  setTimeout(() => el.remove(), 8000);
}

/** A translated sentence whose {n} is shown in bold (the page count of the status bar). */
function withStrong(sentence, value) {
  const i = sentence.indexOf(value);
  if (i < 0) return [sentence];
  return [sentence.slice(0, i), h('strong', null, value), sentence.slice(i + value.length)];
}

const fmtCm = (mm) => (typeof mm === 'number' ? num(+(mm / 10).toFixed(1)) : '?');
const fmtNum = (v) => num(+(+v).toFixed(2));
