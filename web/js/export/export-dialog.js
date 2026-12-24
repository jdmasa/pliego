// "Export for printing" dialog (export.md §1): choose a preset, change any value, Check (the server plans
// the export, the export renderer loads every font and lays out the texts), read the findings in plain
// words with one-click fixes and small previews with the provider's hatched areas, Export (progress, Stop),
// then the result with Open folder (desktop) and Download ZIP. Everything happens in the browser.
//
// The dialog never computes geometry: sizes, pieces and guides come from the plan (export.md §2).

import { h, icon, mount, fmtBytes, fmtDate } from '../util/dom.js';
import { api, ApiError, isMock, rawFetch } from '../api.js';
import { elementCorners } from '../model/geometry.js';
import { storeFor } from '../ui/thumbs.js';
import { exportApi } from './export-api.js';
import { ExportRunner, Canceled } from './export-runner.js';
import { validatePlan } from './export-core.js';
import { renderPreview, exportProject } from './band-render.js';
import { browserMessage } from './preflight-browser.js';
import { t, tn, num } from '../i18n.js';

const LS_KEY = (pid) => `pliego.export.${pid}`;
const FORMAT_LABEL = { tiff: 'TIFF', png: 'PNG', jpeg: 'JPEG' };
const FORMAT_NOTE = {
  tiff: t('Uncompressed, the largest files. Accepted by every print shop.'),
  png: t('Lossless and smaller than TIFF.'),
  jpeg: t('Maximum quality (100, no colour subsampling). The smallest files.'),
};
const COVER_LABEL = {
  one: [t('One image'), t('The whole cover in one picture.')],
  three: [t('Three images: back, spine and front'), t('Drag each picture where it belongs in the provider’s editor.')],
  none: [t('No cover'), t('Make the cover in the provider’s editor.')],
};
const ENDPAPER_LABEL = {
  sheet: t('As a double page (the other half white)'),
  page: t('As single pages'),
  inner: t('As double pages of the book (each adds 2 pages)'),
  skip: t('Leave them out'),
};
const MAPPING_LABEL = {
  auto: t('Automatic (recommended)'),
  adapt: t('Adapt: keep everything, extend the photos at the edges'),
  fill: t('Fill: cover the whole page, cut a little at the edges'),
  fit: t('Fit: show everything, add bands of the background colour'),
};
const LEVELS = [
  ['error', t('Must be fixed before exporting')],
  ['warning', t('Please check')],
  ['info', t('Good to know')],
];

const clone = (v) => (v == null ? v : JSON.parse(JSON.stringify(v)));
/** Findings in the order they are shown: by level, and within a level the page-count items first (they decide
 *  whether the provider accepts the book at all). */
const FIRST = ['page_count_low', 'page_count_high', 'page_count_step', 'empty_piece', 'too_large', 'bad_size'];
export function sortItems(items) {
  const lv = { error: 0, warning: 1, info: 2 };
  const rank = (i) => (lv[i.level] ?? 3) * 100 + (FIRST.includes(i.code) ? FIRST.indexOf(i.code) : 50);
  return items.map((it, k) => [it, k]).sort((a, b) => rank(a[0]) - rank(b[0]) || a[1] - b[1]).map((x) => x[0]);
}
/** The grouping key of a finding: its code and its sentence with the place, quoted texts and numbers left out,
 *  so only findings that say the same thing are grouped (export verification UX-F4). */
export function groupKey(it) {
  let m = String(it.message || '');
  if (it.where) m = m.split(it.where).join('◇');
  m = m.replace(/“[^”]*”|«[^»]*»/g, '“”').replace(/\d+([.,]\d+)?/g, '#');
  return `${it.level}|${it.code}|${m}`;
}
const cm = (mm, d = 1) => (typeof mm === 'number' ? num(+(mm / 10).toFixed(d)) : '–');
/** The text shown for a finding: browser findings are written again in the interface language. */
const msgOf = (it) => (it.source === 'browser' && browserMessage(it)) || it.message;

/** The preset pre-selected for a book: suggest_for prefix of product.name, else "Generic: spreads with bleed". */
export function suggestPreset(presets, project) {
  const name = String(project?.book?.product?.name || '').toLowerCase();
  if (name) {
    for (const p of presets) if ((p.suggest_for || []).some((s) => name.startsWith(String(s).toLowerCase()))) return p;
  }
  return presets.find((p) => p.id === 'generic-bleed') || presets[0];
}

/** What sets an earlier export apart (ExportSummary fields), in plain words. */
export function earlierDetails(x) {
  const out = [];
  if (x.page_count) out.push(tn(x.page_count, '{n} page', '{n} pages'));
  if (x.cover_layout === 'three') out.push(x.cover_hinges === false ? t('cover in 3 images (without the strips next to the spine)') : t('cover in 3 images'));
  else if (x.cover_layout === 'one') out.push(t('cover in 1 image'));
  else if (x.cover_layout === 'none') out.push(t('no cover'));
  if (x.add_blank_spreads > 0) out.push(tn(x.add_blank_spreads, '+{n} blank double page', '+{n} blank double pages'));
  if (x.endpapers === 'inner') out.push(t('endpapers as double pages'));
  else if (x.endpapers === 'sheet' || x.endpapers === 'page') out.push(t('with endpapers'));
  if (x.mode && !['identity', 'scale'].includes(x.mode)) out.push(t('pages: {mode}', { mode: x.mode }));
  return out.join(' · ');
}

/** Editable ExportSettings for a preset (export.md §4). */
export function defaultSettings(preset) {
  return {
    preset: preset.id, format: preset.format, dpi: preset.dpi, mapping: preset.target === 'product' ? preset.mapping : null,
    cover_layout: preset.cover_layout, cover_hinges: preset.cover_hinges, endpapers: preset.endpapers,
    add_blank_spreads: 0, spine_mm: null, edge_tolerance: 0.5, only: null,
    book: preset.target === 'book' ? clone(preset.book) : null,
    product: preset.target === 'product' ? clone(preset.product) : null,
  };
}

/** Saved settings, made valid for the current preset table (unknown values fall back to the preset's). */
function restoreSettings(saved, presets) {
  const preset = saved && presets.find((p) => p.id === saved.preset);
  if (!preset) return null;
  const s = { ...defaultSettings(preset), ...saved };
  if (!preset.formats.includes(s.format)) s.format = preset.format;
  if (!preset.cover_layouts.includes(s.cover_layout)) s.cover_layout = preset.cover_layout;
  if (!preset.endpapers_options.includes(s.endpapers)) s.endpapers = preset.endpapers;
  if (preset.target === 'product' && !(preset.mappings || []).includes(s.mapping)) s.mapping = preset.mapping;
  if (preset.target !== 'product') { s.product = null; s.add_blank_spreads = 0; s.spine_mm = null; s.mapping = null; }
  if (preset.target !== 'book') s.book = null;
  if (!Number.isInteger(s.dpi)) s.dpi = preset.dpi;
  s.only = null;
  return { preset, settings: s };
}

/**
 * Open the export dialog.
 * @param {{app?: any, pid: string, project?: any}} opts project = GET /api/projects/{pid} (fetched when absent)
 */
export function openExportDialog(opts) {
  const dlg = new ExportDialog(opts);
  dlg.open();
  return dlg;
}

class ExportDialog {
  constructor({ app = null, pid, project = null }) {
    this.app = app;
    this.pid = pid;
    this.project = project;
    this.presets = [];
    this.preset = null;
    this.settings = null;
    this.plan = null;
    this.items = [];
    this.busy = false;
    this.stopping = false;
    this.closed = false;
    this.gen = 0;
    this.runner = new ExportRunner();
    this.body = h('div', { class: 'import-body export-body' });
    this.title = h('h2', { class: 'import-title', id: 'export-title' }, t('Export for printing'));
    this.closeBtn = h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: () => this.requestClose() }, icon('i-close'));
    this.card = h('div', { class: 'modal export-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'export-title' },
      h('div', { class: 'modal-head' }, icon('i-export'), this.title, h('div', { class: 'spacer' }), this.closeBtn),
      this.body);
    this.backdrop = h('div', { class: 'modal-backdrop', onmousedown: (e) => { if (e.target === this.backdrop && !this.busy) this.requestClose(); } }, this.card);
    this.onKey = (e) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      if (this.zoomed) { this.zoomed.remove(); this.zoomed = null; return; }
      this.requestClose();
    };
    // Closing or reloading the tab during an export: stop the job on the server at once, so the book is not
    // blocked and no unfinished files stay behind (export verification R-F2). The browser asks first.
    this.onBeforeUnload = (e) => { if (this.busy && this.job) { e.preventDefault(); e.returnValue = ''; } };
    this.onPageHide = () => {
      if (!this.busy || !this.job || this.closed) return;
      this.runner.cancel();
      exportApi.cancelOnUnload(this.job);
    };
  }

  async open() {
    document.body.append(this.backdrop);
    document.addEventListener('keydown', this.onKey, true);
    window.addEventListener('beforeunload', this.onBeforeUnload);
    window.addEventListener('pagehide', this.onPageHide);
    mount(this.body, h('div', { class: 'export-wait' }, h('div', { class: 'spinner' }), t('Opening the export…')));
    try {
      const [table, project] = await Promise.all([exportApi.presets(), this.project ? Promise.resolve(this.project) : api.project(this.pid)]);
      this.presets = table?.presets || [];
      this.project = project;
      this.project.id = this.project.id || this.pid;
    } catch (e) {
      this.showError(t('Export is not available'), e.message || String(e), false);
      return;
    }
    if (!this.presets.length) { this.showError(t('Export is not available'), t('No export presets were found.'), false); return; }
    let saved = null;
    try { saved = JSON.parse(localStorage.getItem(LS_KEY(this.pid)) || 'null'); } catch { saved = null; }
    const restored = restoreSettings(saved, this.presets);
    if (restored) { this.preset = restored.preset; this.settings = restored.settings; } else this.choosePreset(suggestPreset(this.presets, this.project));
    this.showSettings();
  }

  close() {
    this.closed = true;
    this.gen++;
    this.runner.dispose();
    clearTimeout(this.summaryTimer);
    clearInterval(this.etaTimer);
    document.removeEventListener('keydown', this.onKey, true);
    window.removeEventListener('beforeunload', this.onBeforeUnload);
    window.removeEventListener('pagehide', this.onPageHide);
    this.backdrop.remove();
  }

  requestClose() {
    if (this.stopping) return;
    if (this.busy) { this.askStop(); return; }
    this.close();
  }

  choosePreset(p) {
    this.preset = p;
    this.settings = defaultSettings(p);
  }

  get hasCover() { return (this.project.spreads || []).some((s) => s.type === 'cover'); }
  get hasEndpapers() { return (this.project.spreads || []).some((s) => s.type === 'endpaper-front' || s.type === 'endpaper-back'); }

  // ================================================================ step 1: settings
  showSettings(message = null) {
    this.busy = false;
    this.gen++;
    this.title.textContent = t('Export for printing');
    const p = this.preset, s = this.settings;
    const isProduct = p.target === 'product';
    const book = this.project.book || {};

    const groups = new Map();
    for (const x of this.presets) {
      const g = x.provider || t('Generic');
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g).push(x);
    }
    const presetSel = h('select', { class: 'text-input', id: 'export-preset', onchange: (e) => {
      this.choosePreset(this.presets.find((x) => x.id === e.target.value));
      this.showSettings();
    } }, [...groups].map(([g, list]) => h('optgroup', { label: g }, list.map((x) => h('option', { value: x.id, selected: x.id === p.id }, x.name)))));

    const radios = (name, options, value, labelOf, onPick) => h('div', { class: 'choice-list', role: 'radiogroup' },
      options.map((o) => {
        const [title, note] = labelOf(o);
        return h('label', { class: 'choice' + (o === value ? ' on' : '') },
          h('input', { type: 'radio', name, value: o, checked: o === value, onchange: () => onPick(o) }),
          h('span', { class: 'choice-text' }, h('strong', null, title), note ? h('span', { class: 'note' }, note) : null));
      }));

    const format = radios('export-format', p.formats, s.format, (f) => [FORMAT_LABEL[f] || f, FORMAT_NOTE[f]], (f) => { s.format = f; this.showSettings(); });
    this.summaryNodes = [];
    const dpi = h('input', { type: 'number', class: 'text-input small', id: 'export-dpi', min: '72', max: '1200', step: '1', value: String(s.dpi),
      oninput: (e) => { s.dpi = Math.round(+e.target.value || 0); this.scheduleSummary(); } });

    const coverBlock = this.hasCover ? [
      h('div', { class: 'field-label' }, t('Cover')),
      radios('export-cover', p.cover_layouts, s.cover_layout, (o) => COVER_LABEL[o] || [o, ''], (o) => { s.cover_layout = o; this.showSettings(); }),
      s.cover_layout === 'three' && isProduct && s.product?.cover?.hinge > 0 ? h('label', { class: 'radio check' },
        h('input', { type: 'checkbox', id: 'export-nohinges', checked: !s.cover_hinges, onchange: (e) => { s.cover_hinges = !e.target.checked; } }),
        h('span', null, t('Panels without hinges (leave out the {cm} cm strips next to the spine). By default the back and front images include them, so the three images side by side are exactly the one-image cover.', { cm: cm(s.product?.cover?.hinge) }))) : null,
    ] : [h('div', { class: 'field-label' }, t('Cover')), h('p', { class: 'note' }, t('This book has no cover.'))];

    const endpaperBlock = this.hasEndpapers ? [
      h('label', { class: 'field-label', for: 'export-endpapers' }, t('Endpapers')),
      h('select', { class: 'text-input', id: 'export-endpapers', onchange: (e) => { s.endpapers = e.target.value; this.scheduleSummary(); } },
        p.endpapers_options.map((o) => h('option', { value: o, selected: o === s.endpapers }, ENDPAPER_LABEL[o] || o))),
    ] : null;

    const productBlock = isProduct ? [
      h('label', { class: 'field-label', for: 'export-mapping' }, t('Different page shape')),
      h('select', { class: 'text-input', id: 'export-mapping', onchange: (e) => { s.mapping = e.target.value; } },
        (p.mappings || ['auto']).map((o) => h('option', { value: o, selected: o === s.mapping }, MAPPING_LABEL[o] || o))),
      h('p', { class: 'note' }, t('Used when the book’s pages and the product’s pages have a different shape. The check tells you what happens.')),
      h('label', { class: 'field-label', for: 'export-blank' }, t('Extra blank double pages at the end')),
      h('div', { class: 'inline' },
        h('input', { type: 'number', class: 'text-input small', id: 'export-blank', min: '0', max: '100', step: '1', value: String(s.add_blank_spreads || 0),
          oninput: (e) => { s.add_blank_spreads = Math.max(0, Math.round(+e.target.value || 0)); this.scheduleSummary(); } }),
        h('span', { class: 'note' }, (s.endpapers === 'page' && this.hasEndpapers
          ? t('In the background colour. {product} needs {min}–{max} pages; this book has {pages} pages (plus the 2 single pages).', { product: s.product?.name || t('The product'), min: String(s.product?.pages?.min), max: String(s.product?.pages?.max), pages: String(this.project.geometry?.page_count ?? '?') })
          : t('In the background colour. {product} needs {min}–{max} pages; this book has {pages} pages.', { product: s.product?.name || t('The product'), min: String(s.product?.pages?.min), max: String(s.product?.pages?.max), pages: String(this.project.geometry?.page_count ?? '?') })))),
      this.summaryNode(),
    ] : [
      h('div', { class: 'field-label' }, t('Size')),
      h('label', { class: 'radio check' }, h('input', { type: 'checkbox', id: 'export-bleed', checked: s.book?.area !== 'trim', onchange: (e) => { s.book = { ...(s.book || {}), area: e.target.checked ? 'bleed' : 'trim' }; } }),
        h('span', null, t('Include the bleed ({mm} mm extra on every side, cut off by the printer)', { mm: book.page?.bleed ?? 0 }))),
      h('label', { class: 'radio check' }, h('input', { type: 'checkbox', id: 'export-single', checked: !!s.book?.single_pages, onchange: (e) => { s.book = { ...(s.book || {}), single_pages: e.target.checked }; } }),
        h('span', null, t('Every page as its own image (instead of double pages)'))),
    ];

    const earlier = h('div', { class: 'earlier' });
    this.loadEarlier(earlier);

    const checkBtn = h('button', { class: 'btn primary big', type: 'submit' }, icon('i-check'), t('Check'));
    const form = h('form', { class: 'export-form', onsubmit: (e) => { e.preventDefault(); this.runCheck(); } },
      message ? this.errorBox(message.title, message.text) : null,
      h('div', { class: 'book-chip' }, icon('i-book'), h('span', null, h('strong', null, book.title || this.pid),
        h('span', { class: 'note' }, ` · ${[book.product?.name, t('{n} pages', { n: String(this.project.geometry?.page_count ?? '?') })].filter(Boolean).join(' · ')}`))),
      h('label', { class: 'field-label', for: 'export-preset' }, t('Print for')),
      presetSel,
      p.notes ? h('p', { class: 'note preset-note' }, p.notes) : null,
      h('div', { class: 'export-grid' },
        h('div', { class: 'export-col' },
          h('div', { class: 'field-label' }, t('File format')), format,
          h('label', { class: 'field-label', for: 'export-dpi' }, t('Resolution')),
          h('div', { class: 'inline' }, dpi, h('span', null, t('dpi')), h('span', { class: 'note' }, t('300 dpi is the standard for photo printing.')))),
        h('div', { class: 'export-col' }, coverBlock, endpaperBlock, productBlock)),
      isProduct ? this.measurements() : null,
      earlier,
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Cancel')),
        checkBtn));
    mount(this.body, form);
    if (isProduct) this.scheduleSummary(0);
  }

  /** A line that shows what the current settings give (page count, spine, sizes), from the server's plan. */
  summaryNode() {
    const n = h('p', { class: 'note live-summary', 'aria-live': 'polite' }, this.lastSummary || '');
    this.summaryNodes.push(n);
    return n;
  }

  /** Ask the server for the plan of the current settings (debounced; the plan has no side effects). */
  scheduleSummary(delay = 400) {
    if (!this.summaryNodes?.length) return;
    clearTimeout(this.summaryTimer);
    this.summaryTimer = setTimeout(() => this.updateSummary(), delay);
  }

  async updateSummary() {
    const seq = (this.summarySeq = (this.summarySeq || 0) + 1);
    let text;
    try {
      const plan = await exportApi.plan(this.pid, { ...clone(this.settings), only: [] });
      const tg = plan.target || {}, pr = plan.product;
      const n = String(tg.page_count);
      const parts = [pr && tg.page_count < pr.pages.min
        ? t('With these settings: {n} pages ({product} needs at least {min})', { n, product: pr.name ? pr.name.split(',')[0] : t('the product'), min: String(pr.pages.min) })
        : pr && tg.page_count > pr.pages.max
          ? t('With these settings: {n} pages (at most {max})', { n, max: String(pr.pages.max) })
          : t('With these settings: {n} pages', { n })];
      if (tg.spine_mm != null && plan.preset?.target === 'product') parts.push(t('spine {cm} cm', { cm: cm(tg.spine_mm, 2) }));
      if (tg.cover_mm) parts.push(t('cover {w} × {h} cm ({pw} × {ph} px)', { w: cm(tg.cover_mm[0], 2), h: cm(tg.cover_mm[1], 2), pw: String(tg.cover_px[0]), ph: String(tg.cover_px[1]) }));
      if (tg.inner_mm) parts.push(t('double pages {w} × {h} cm ({pw} × {ph} px)', { w: cm(tg.inner_mm[0], 2), h: cm(tg.inner_mm[1], 2), pw: String(tg.inner_px[0]), ph: String(tg.inner_px[1]) }));
      text = `${parts.join(' · ')}.`;
    } catch (e) {
      text = e.status === 400 ? t('This value is not accepted: {error}', { error: e.message }) : '';
    }
    if (seq !== this.summarySeq || this.closed) return;
    this.lastSummary = text;
    for (const n of this.summaryNodes || []) n.textContent = text;
  }

  /** "Measurements": every product number, editable (export.md §1 step 3). Lengths shown in cm. */
  measurements() {
    const s = this.settings;
    const pr = s.product;
    const preset = this.preset;
    const field = (label, get, set, { unit = 'cm', int = false } = {}) => {
      const v = get();
      // 6 decimals: the spine growth per page is a few hundredths of a mm (Fotolibro 0.0347 mm = 0.00347 cm).
      const shown = unit === 'cm' ? +(v / 10).toFixed(6) : v;
      return h('label', { class: 'mfield' }, h('span', { class: 'mlabel' }, label),
        h('span', { class: 'minput' },
          h('input', { type: 'number', class: 'text-input small', step: int ? '1' : 'any', value: String(shown),
            oninput: (e) => {
              const x = +e.target.value;
              if (!isFinite(x)) return;
              set(int ? Math.round(x) : unit === 'cm' ? Math.round(x * 10 * 1e6) / 1e6 : x);
              this.scheduleSummary();
            } }),
          h('span', { class: 'unit' }, unit === 'none' ? '' : unit)));
    };
    const fixed = s.spine_mm != null;
    const spineRow = h('div', { class: 'mrow' },
      h('label', { class: 'radio' }, h('input', { type: 'radio', name: 'spine-mode', checked: !fixed, onchange: () => { s.spine_mm = null; this.openMeasure = true; this.showSettings(); } }),
        h('span', null, t('Spine from the page count:'))),
      field(t('base'), () => pr.cover.spine.base, (v) => { pr.cover.spine.base = v; }),
      field(t('per page'), () => pr.cover.spine.per_page, (v) => { pr.cover.spine.per_page = v; }),
      field(t('rounded to'), () => pr.cover.spine.round, (v) => { pr.cover.spine.round = v; }),
      h('label', { class: 'radio' }, h('input', { type: 'radio', name: 'spine-mode', checked: fixed, onchange: () => { s.spine_mm = 10; this.openMeasure = true; this.showSettings(); } }),
        h('span', null, t('Fixed spine:'))),
      fixed ? field(t('width'), () => s.spine_mm, (v) => { s.spine_mm = v; }) : null);
    const logo = pr.cover.logo || (pr.cover.logo = { rect: [0, 0, 0, 0], margin: 0 });
    const details = h('details', { class: 'result-section measurements', open: !!this.openMeasure, ontoggle: (e) => { this.openMeasure = e.target.open; } },
      h('summary', null, t('Measurements')),
      h('p', { class: 'note' }, t('{product}. Measured: {date}. Change a number if a test upload shows a difference.', { product: pr.name, date: pr.measured || t('unknown') })),
      h('div', { class: 'msection' }, h('div', { class: 'mtitle' }, t('Inside pages (one double page)')),
        h('div', { class: 'mrow' },
          field(t('width'), () => pr.inner.width, (v) => { pr.inner.width = v; }),
          field(t('height'), () => pr.inner.height, (v) => { pr.inner.height = v; }),
          field(t('hatched band at the edges'), () => pr.inner.safety.outer, (v) => { pr.inner.safety.outer = v; }),
          field(t('hatched band in the middle'), () => pr.inner.safety.gutter, (v) => { pr.inner.safety.gutter = v; })),
        h('div', { class: 'mrow' },
          field(t('pages from'), () => pr.pages.min, (v) => { pr.pages.min = v; }, { unit: 'none', int: true }),
          field(t('to'), () => pr.pages.max, (v) => { pr.pages.max = v; }, { unit: 'none', int: true }),
          field(t('in steps of'), () => pr.pages.step, (v) => { pr.pages.step = v; }, { unit: 'none', int: true }))),
      h('div', { class: 'msection' }, h('div', { class: 'mtitle' }, t('Cover (the white area only)')),
        h('div', { class: 'mrow' },
          field(t('height'), () => pr.cover.height, (v) => { pr.cover.height = v; }),
          field(t('back'), () => pr.cover.back, (v) => { pr.cover.back = v; }),
          field(t('hinge (each)'), () => pr.cover.hinge, (v) => { pr.cover.hinge = v; }),
          field(t('front'), () => pr.cover.front, (v) => { pr.cover.front = v; })),
        spineRow,
        h('div', { class: 'mrow' },
          h('span', { class: 'mlabel strong' }, t('Logo zone on the back:')),
          field(t('from left'), () => logo.rect[0], (v) => { logo.rect[0] = v; }),
          field(t('from top'), () => logo.rect[1], (v) => { logo.rect[1] = v; }),
          field(t('width'), () => logo.rect[2], (v) => { logo.rect[2] = v; }),
          field(t('height'), () => logo.rect[3], (v) => { logo.rect[3] = v; }),
          field(t('margin'), () => logo.margin, (v) => { logo.margin = v; }))),
      h('div', { class: 'msection' },
        h('div', { class: 'mrow' },
          field(t('Photos this close to an edge are extended'), () => s.edge_tolerance, (v) => { s.edge_tolerance = v; }, { unit: 'mm' }))),
      this.summaryNode(),
      h('div', { class: 'modal-actions left' },
        h('button', { class: 'btn', type: 'button', onclick: () => { s.product = clone(preset.product); s.spine_mm = null; s.edge_tolerance = 0.5; this.openMeasure = true; this.showSettings(); } },
          t('Reset to the preset’s values'))));
    return details;
  }

  async loadEarlier(box) {
    const gen = this.gen;
    let list;
    try { list = (await exportApi.list(this.pid))?.exports || []; } catch { return; }
    if (gen !== this.gen) return;
    if (!list.length) { box.replaceChildren(); return; }
    mount(box, h('details', { class: 'result-section', open: !!this.openEarlier, ontoggle: (e) => { this.openEarlier = e.target.open; } },
      h('summary', null, t('Earlier exports ({n})', { n: list.length })),
      h('ul', { class: 'earlier-list' }, list.slice(0, 20).map((x) => {
        const actions = h('span', { class: 'earlier-actions' },
          this.canOpen ? h('button', { class: 'link-btn', type: 'button', onclick: () => this.openFolder(x.name) }, t('Open folder')) : null,
          h('button', { class: 'link-btn', type: 'button', onclick: () => this.downloadZip(x.name) }, t('Download ZIP')),
          h('button', { class: 'link-btn danger', type: 'button', onclick: () => askDelete() }, t('Delete')));
        const askDelete = () => mount(actions, h('span', { class: 'confirm-text' }, tn(x.files, 'Delete this {n} file ({size})?', 'Delete these {n} files ({size})?', { size: fmtBytes(x.bytes) })),
          h('button', { class: 'link-btn', type: 'button', onclick: () => this.loadEarlier(box) }, t('Keep')),
          h('button', { class: 'link-btn danger', type: 'button', onclick: async () => {
            try { await exportApi.remove(this.pid, x.name); } catch (e) { this.flash(t('The export could not be deleted: {error}', { error: e.message || e })); }
            this.openEarlier = true;
            this.loadEarlier(box);
          } }, t('Delete')));
        return h('li', null,
          h('span', { class: 'earlier-name' }, h('strong', null, x.preset_name || x.preset), h('span', { class: 'note' },
            ` · ${fmtDate(x.created)} · ${tn(x.files, '{n} file', '{n} files')} · ${String(x.format || '').toUpperCase()} ${t('{dpi} dpi', { dpi: String(x.dpi) })} · ${fmtBytes(x.bytes)}`),
          earlierDetails(x) ? h('span', { class: 'note earlier-details' }, earlierDetails(x)) : null),
          actions);
      }))));
  }

  get canOpen() { return this.app?.mode !== 'server' && this.app?.export?.open_folder !== false; }

  // ================================================================ step 2: check
  async runCheck(note = null) {
    const s = this.settings;
    if (!(Number.isInteger(s.dpi) && s.dpi >= 72 && s.dpi <= 1200)) {
      this.showSettings({ title: t('Check the resolution'), text: t('The resolution must be a whole number from 72 to 1200 dpi.') });
      return;
    }
    const gen = ++this.gen;
    this.busy = false;
    this.title.textContent = t('Checking the book');
    const steps = h('ol', { class: 'stage-list' },
      h('li', { class: 'stage active', dataset: { stage: 'plan' } }, h('span', { class: 'stage-icon' }), t('Working out the pages for this product')),
      h('li', { class: 'stage', dataset: { stage: 'fonts' } }, h('span', { class: 'stage-icon' }), t('Loading the fonts and checking the texts')));
    mount(this.body, note ? h('div', { class: 'callout warn' }, icon('i-alert'), note) : null, steps,
      h('div', { class: 'modal-actions' }, h('button', { class: 'btn', type: 'button', onclick: () => this.showSettings() }, t('Back'))));
    const mark = (id, state) => {
      for (const li of steps.children) if (li.dataset.stage === id) { li.className = `stage ${state}`; li.firstChild.replaceChildren(state === 'done' ? icon('i-check') : ''); }
    };
    const sent = clone(s);
    let plan;
    try {
      plan = await exportApi.plan(this.pid, sent);
    } catch (e) {
      if (gen !== this.gen) return;
      this.showSettings({ title: e.status === 400 ? t('A value is not accepted') : t('The check did not work'), text: e.message || String(e) });
      return;
    }
    if (gen !== this.gen) return;
    const bad = validatePlan(plan);
    if (bad.length) {
      this.showSettings({ title: t('The export plan is not usable'), text: bad.slice(0, 3).join('; ') });
      return;
    }
    mark('plan', 'done'); mark('fonts', 'active');
    let browser = { items: [], dismissed: [] };
    try {
      const res = await this.runner.check(this.project, plan);
      browser = { items: res?.items || [], dismissed: res?.dismissed || [] };
    } catch (e) {
      console.warn('Browser checks failed', e);
      browser.items = [{ code: 'font_load_failed', level: 'warning', source: 'browser', render: null, sid: null, element: null, where: null, what: null,
        message: t('The fonts could not be checked ({error}). Texts may be printed with another font.', { error: e.message || e }), value: null, fix: null, fix_label: null }];
    }
    if (gen !== this.gen) return;
    mark('fonts', 'done');
    try { localStorage.setItem(LS_KEY(this.pid), JSON.stringify(sent)); } catch { /* storage full or blocked */ }
    this.sent = sent;
    this.plan = plan;
    this.browser = browser;
    // Box-based server items the browser measured as not applying (nothing visible split or on the fold).
    const gone = new Set(browser.dismissed.map((d) => `${d.code}|${d.render}|${d.element}`));
    const server = (plan.preflight || []).filter((i) => !gone.has(`${i.code}|${i.render}|${i.element}`));
    this.items = sortItems([...server, ...browser.items]);
    this.showReview();
  }

  // ================================================================ step 3: review
  showReview(message = null) {
    this.busy = false;
    const gen = ++this.gen;
    const plan = this.plan, items = this.items, tg = plan.target || {};
    const errors = items.filter((i) => i.level === 'error').length;
    const warnings = items.filter((i) => i.level === 'warning').length;
    const pname = plan.preset?.name || plan.settings?.preset;
    // The title says honestly where things stand (export verification UX-F5).
    this.title.textContent = errors ? t('Fix before exporting: {preset}', { preset: pname })
      : warnings ? tn(warnings, 'Check before exporting: {preset} ({n} thing to look at)', 'Check before exporting: {preset} ({n} things to look at)', { preset: pname }) : t('Ready to export: {preset}', { preset: pname });
    const files = plan.totals?.files ?? plan.renders.reduce((a, r) => a + r.outputs.length, 0);
    const dpi = plan.settings?.dpi;
    const tile = (n, label) => h('div', { class: 'tile' }, h('div', { class: 'tile-n' }, String(n)), h('div', { class: 'tile-l' }, label));
    const sizes = [];
    if (tg.inner_mm) {
      const v = { w: cm(tg.inner_mm[0], 2), h: cm(tg.inner_mm[1], 2), pw: String(tg.inner_px[0]), ph: String(tg.inner_px[1]) };
      sizes.push(plan.settings?.book?.single_pages
        ? t('Double pages {w} × {h} cm ({pw} × {ph} px), each cut into a left and a right page', v)
        : t('Double pages {w} × {h} cm ({pw} × {ph} px)', v));
    }
    if (tg.cover_mm) {
      const v = { w: cm(tg.cover_mm[0], 2), h: cm(tg.cover_mm[1], 2), pw: String(tg.cover_px[0]), ph: String(tg.cover_px[1]), spine: cm(tg.spine_mm, 2) };
      sizes.push(tg.spine_mm != null && plan.preset?.target === 'product'
        ? t('Cover {w} × {h} cm ({pw} × {ph} px), spine {spine} cm', v)
        : t('Cover {w} × {h} cm ({pw} × {ph} px)', v));
    }

    const confirm = h('input', { type: 'checkbox', id: 'export-confirm', onchange: () => refresh() });
    const go = h('button', { class: 'btn primary big', type: 'button', onclick: () => this.startExport(confirm.checked) }, icon('i-export'), tn(files, 'Export {n} file', 'Export {n} files'));
    const refresh = () => { go.disabled = errors > 0 || (warnings > 0 && !confirm.checked); };
    refresh();

    this.previewCards = new Map();
    const guidesToggle = h('input', { type: 'checkbox', checked: this.showGuides !== false, onchange: (e) => {
      this.showGuides = e.target.checked;
      this.backdrop.classList.toggle('no-guides', !e.target.checked);
    } });
    this.backdrop.classList.toggle('no-guides', this.showGuides === false);
    const previews = h('div', { class: 'preview-grid' }, plan.renders.map((r) => this.previewCard(r)));

    mount(this.body,
      message ? h('div', { class: 'callout warn' }, icon('i-alert'), message) : null,
      h('div', { class: 'tiles' }, tile(files, files === 1 ? t('file') : t('files')), tile(tg.page_count ?? '–', t('pages')),
        tile(`${FORMAT_LABEL[plan.settings?.format] || ''}`, t('{dpi} dpi', { dpi: String(dpi) })),
        // Only TIFF has a size known in advance (uncompressed). PNG and JPEG depend on the pictures and are
        // usually many times smaller than the uncompressed size, so no number is shown (UX-F6).
        plan.settings?.format === 'tiff' ? tile(fmtBytes(plan.totals?.estimated_bytes || 0), t('about')) : null),
      h('ul', { class: 'plain-list sizes' }, sizes.map((x) => h('li', null, x))),
      this.preflightList(items),
      h('div', { class: 'preview-head' }, h('strong', null, t('What will be exported')),
        h('label', { class: 'radio check small' }, guidesToggle, h('span', null, t('Show the provider’s hatched areas, folds and cuts')))),
      previews,
      warnings && !errors ? h('label', { class: 'radio check confirm' }, confirm, h('span', null, t('I have read the warnings and want to export anyway.'))) : null,
      errors ? h('div', { class: 'import-error' }, icon('i-alert'), h('div', null, h('strong', null, t('The export cannot start yet')),
        h('p', null, tn(errors, 'Fix the {n} problem marked “Must be fixed” first.', 'Fix the {n} problems marked “Must be fixed” first.')))) : null,
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.showSettings() }, t('Change settings')),
        go));
    this.drawPreviews(gen);
  }

  preflightList(items) {
    if (!items.length) return h('div', { class: 'callout ok' }, icon('i-check'), t('Everything looks fine.'));
    const groups = LEVELS.map(([lvl, title]) => [lvl, title, items.filter((i) => i.level === lvl)]).filter((g) => g[2].length);
    return h('div', { class: 'preflight' }, groups.map(([lvl, title, list]) => {
      // Group only findings that say the same thing (same code and sentence apart from place, texts, numbers).
      const byKey = new Map();
      for (const it of list) { const k = groupKey(it); if (!byKey.has(k)) byKey.set(k, []); byKey.get(k).push(it); }
      const rows = [...byKey.values()];
      return h('section', { class: `pf-group ${lvl}` },
        h('div', { class: 'pf-title' }, t('{title} ({n})', { title, n: rows.length })),
        h('ul', { class: 'problem-list' }, rows.map((same) => {
          if (same.length === 1) return this.preflightRow(same[0]);
          // Every finding of the group keeps its own place link.
          return h('li', { class: `problem ${lvl} pf-many` },
            h('details', null, h('summary', null, h('span', { class: 'pf-msg' }, msgOf(same[0])), h('span', { class: 'chip' }, tn(same.length, 'in {n} place', 'in {n} places'))),
              h('ul', { class: 'problem-list compact' }, same.map((it) => this.preflightRow(it, true)))),
            same[0].fix ? this.fixButton(same[0]) : null);
        })));
    }));
  }

  /** One finding; `inGroup`: shown under a group's sentence, so only the place (and the text it names) is listed. */
  preflightRow(it, inGroup = false) {
    const show = it.render != null ? h('button', { class: 'link-btn', type: 'button', onclick: () => this.focusRender(it) }, it.where || t('Show')) : (it.where ? h('span', { class: 'note' }, it.where) : null);
    const dpiCodes = ['low_resolution', 'soft_resolution'];
    const msg = !inGroup ? msgOf(it)
      : [it.what?.text ? t('“{text}”', { text: it.what.text }) : '', dpiCodes.includes(it.code) && typeof it.value === 'number' ? t('{dpi} dpi', { dpi: String(it.value) }) : ''].filter(Boolean).join(' · ');
    return h('li', { class: `problem ${it.level}` },
      h('div', { class: 'pf-row' }, msg ? h('span', { class: 'pf-msg' }, msg) : null, show),
      it.fix && !inGroup ? this.fixButton(it) : null);
  }

  fixButton(it) {
    return h('button', { class: 'btn primary', type: 'button', onclick: () => {
      Object.assign(this.settings, clone(it.fix));
      this.runCheck(t('Applied: {fix}. Checking again…', { fix: it.fix_label || t('the suggested change') }));
    } }, icon('i-check'), it.fix_label || t('Fix it'));
  }

  previewCard(r) {
    const canvas = h('canvas', { class: 'pv-canvas' });
    const overlay = this.guidesSvg(r);
    const frame = h('div', { class: 'pv-frame', style: { aspectRatio: `${r.mm[0]} / ${r.mm[1]}` } }, canvas, overlay);
    const card = h('figure', { class: 'pv-card', dataset: { n: String(r.n) }, tabindex: '0', title: t('Click to enlarge'),
      onclick: () => this.zoom(r), onkeydown: (e) => { if (e.key === 'Enter') this.zoom(r); } },
    frame,
    h('figcaption', null, h('strong', null, r.target_label || r.label),
      r.target_label && r.target_label !== r.label ? h('span', { class: 'note' }, ' · ' + (r.kind === 'blank' ? t('added blank') : t('from the book’s {label}', { label: r.label }))) : null,
      h('span', { class: 'note' }, ` · ${r.px[0]} × ${r.px[1]} px`),
      h('div', { class: 'pv-files' }, r.outputs.map((o) => h('span', { class: 'mono' }, o.file)))));
    this.previewCards.set(r.n, { card, canvas, overlay, frame });
    return card;
  }

  /** SVG overlay in target mm with the plan's guides (never part of the files). */
  guidesSvg(r, highlight = null) {
    const [W, H] = r.mm;
    const g = r.guides || {};
    const NS = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('class', 'pv-guides');
    svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
    svg.setAttribute('preserveAspectRatio', 'none');
    const id = `hatch-${Math.random().toString(36).slice(2, 9)}`;
    const el = (tag, attrs) => { const e = document.createElementNS(NS, tag); for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v)); svg.append(e); return e; };
    const defs = el('defs', {});
    const pat = document.createElementNS(NS, 'pattern');
    for (const [k, v] of Object.entries({ id, patternUnits: 'userSpaceOnUse', width: 3, height: 3, patternTransform: 'rotate(45)' })) pat.setAttribute(k, String(v));
    const line = document.createElementNS(NS, 'rect');
    for (const [k, v] of Object.entries({ x: 0, y: 0, width: 1.1, height: 3, fill: 'rgba(200, 40, 40, 0.45)' })) line.setAttribute(k, String(v));
    pat.append(line); defs.append(pat);
    for (const [x, y, w, hh] of g.safety || []) el('rect', { x, y, width: w, height: hh, fill: `url(#${id})`, class: 'g-safety' });
    if (g.gutter) { const [x, y, w, hh] = g.gutter; el('rect', { x, y, width: w, height: hh, fill: `url(#${id})`, class: 'g-safety' }); }
    for (const [x, w] of g.hinges || []) el('rect', { x, y: 0, width: w, height: H, class: 'g-hinge' });
    for (const x of g.folds || []) el('line', { x1: x, y1: 0, x2: x, y2: H, class: 'g-fold' });
    for (const x of g.cuts || []) el('line', { x1: x, y1: 0, x2: x, y2: H, class: 'g-cut' });
    if (g.logo) { const [x, y, w, hh] = g.logo; el('rect', { x, y, width: w, height: hh, class: 'g-logo' }); }
    if (highlight) {
      const pts = this.elementPoints(r, highlight);
      if (pts) el('polygon', { points: pts.map((p) => p.join(',')).join(' '), class: 'g-hl' });
    }
    return svg;
  }

  /** Corners of an element of a render's doc in target mm (a plain change of units, for highlighting). */
  elementPoints(r, eid) {
    const e = (r.doc?.spread?.elements || []).find((x) => x.id === eid);
    if (!e || !(e.w > 0 && e.h > 0)) return null;
    const [ax, ay, aw, ah] = r.area;
    return elementCorners(e).map(([x, y]) => [(x - ax) * r.mm[0] / aw, (y - ay) * r.mm[1] / ah]);
  }

  async drawPreviews(gen) {
    const project = exportProject(this.project, this.plan);
    const store = storeFor(this.pid);
    for (const r of this.plan.renders) {
      if (gen !== this.gen) return;
      const c = this.previewCards.get(r.n);
      if (!c) continue;
      const cssW = c.frame.clientWidth || 220;
      const scale = (cssW * Math.min(2, window.devicePixelRatio || 1)) / r.mm[0];
      try {
        await renderPreview(c.canvas, project, r, store, scale);
        c.card.classList.add('ready');
      } catch (e) {
        console.warn('Preview failed', r.label, e);
        c.card.classList.add('failed');
      }
    }
  }

  focusRender(it) {
    const c = this.previewCards?.get(it.render);
    const r = this.plan.renders.find((x) => x.n === it.render);
    if (!c || !r) return;
    this.zoom(r, it.element);
  }

  /** A larger view of one render, with the guides and an optional highlighted element. */
  async zoom(r, eid = null) {
    if (this.zoomed) this.zoomed.remove();
    const g = r.guides || {};
    const canvas = h('canvas', { class: 'pv-canvas' });
    const frame = h('div', { class: 'pv-frame big', style: { aspectRatio: `${r.mm[0]} / ${r.mm[1]}` } }, canvas, this.guidesSvg(r, eid));
    const close = () => { box.remove(); this.zoomed = null; };
    const box = h('div', { class: 'pv-zoom', onmousedown: (e) => { if (e.target === box) close(); } },
      h('div', { class: 'pv-zoom-card' },
        h('div', { class: 'modal-head' }, h('strong', null, `${r.target_label || r.label} · ${t('{w} × {h} cm', { w: cm(r.mm[0], 2), h: cm(r.mm[1], 2) })} · ${r.px[0]} × ${r.px[1]} px`),
          h('div', { class: 'spacer' }), h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: close }, icon('i-close'))),
        frame,
        // Only the guides this image has (UX-F10).
        h('div', { class: 'pv-legend note' },
          (g.safety?.length || g.gutter) ? [h('span', { class: 'lg lg-safety' }), t('hatched area of the provider’s editor')] : null,
          g.folds?.length ? [h('span', { class: 'lg lg-fold' }), t('fold')] : null,
          g.cuts?.length ? [h('span', { class: 'lg lg-cut' }), t('cut between images')] : null,
          g.logo ? [h('span', { class: 'lg lg-logo' }), t('logo zone')] : null,
          eid ? [h('span', { class: 'lg lg-hl' }), t('the element of the finding')] : null)));
    this.zoomed = box;
    this.backdrop.append(box);
    const scale = (Math.min(1400, frame.clientWidth || 1000) * Math.min(2, window.devicePixelRatio || 1)) / r.mm[0];
    try { await renderPreview(canvas, exportProject(this.project, this.plan), r, storeFor(this.pid), scale); } catch (e) { console.warn(e); }
  }

  // ================================================================ step 4: export
  async startExport(confirmed) {
    if (this.busy) return;
    this.busy = true;
    this.gen++;
    this.title.textContent = t('Exporting');
    mount(this.body, h('div', { class: 'export-wait' }, h('div', { class: 'spinner' }), t('Starting the export…')));
    let res;
    try {
      res = await exportApi.create(this.pid, this.sent, this.plan.plan_hash, confirmed, this.browserFindings());
      if (!res?.job?.job) throw new Error(t('the server gave no export job'));
    } catch (e) {
      this.busy = false;
      if (e instanceof ApiError && e.code === 'plan_changed') { this.runCheck(t('The book changed since the check, so it was checked again. Please look at the results once more.')); return; }
      if (e instanceof ApiError && e.code === 'busy') { this.showBusy(e.extra?.job || null, confirmed); return; }
      if (e instanceof ApiError && (e.code === 'not_confirmed' || e.code === 'preflight_error')) { this.runCheck(t('The checks changed. Please look at them again.')); return; }
      this.showReview(t('The export could not start: {error}', { error: e.message || e }));
      return;
    }
    this.job = res.job.job;
    this.plan = res.plan || this.plan;
    this.files = [];
    this.showProgress();
    const t0 = performance.now();
    try {
      const status = await this.runner.export({
        job: this.job, project: this.project, plan: this.plan,
        onProgress: (p) => this.onProgress(p, t0),
        onRenderDone: (r) => this.onRenderDone(r),
      });
      if (this.closed || this.stopping) return;
      this.busy = false;
      clearInterval(this.etaTimer);
      this.showResult(status);
    } catch (e) {
      clearInterval(this.etaTimer);
      if (this.stopping || this.closed) return;
      if (e instanceof Canceled) return;
      console.error('Export failed', e);
      this.busy = false;
      let st = null;
      try { st = await exportApi.cancel(this.job); } catch { /* the job may be gone already */ }
      this.showError(t('The export did not finish'), `${e.message || e}${st?.state === 'canceled' ? ' ' + t('The unfinished files were deleted.') : ''}`);
    }
  }

  /** The browser's findings for export.yaml, and the server items it withdrew (export.md §9.2). */
  browserFindings() {
    const b = this.browser;
    if (!b) return null;
    const items = (b.items || []).map((i) => ({ code: i.code, level: i.level, render: i.render ?? null, element: i.element ?? null,
      where: String(i.where || '').slice(0, 200), message: String(i.message || '').slice(0, 600) }));
    return { items, dismissed: b.dismissed || [] };
  }

  /** Another export of this book is running (or Pliego's limit of two is reached). When the server names the
   *  job, the user can stop it (it may be left over from a closed or reloaded tab) and start this one. */
  showBusy(otherJob, confirmed) {
    this.showReview(otherJob
      ? t('Another export of this book is still running, perhaps from a tab that was closed or reloaded. You can stop it and start this one.')
      : t('Two exports are already running in Pliego. Wait until one has finished, then try again.'));
    if (!otherJob) return;
    const btn = h('button', { class: 'btn danger', type: 'button', onclick: async () => {
      btn.disabled = true;
      try { await exportApi.cancel(otherJob); } catch { /* gone already */ }
      this.startExport(confirmed);
    } }, t('Stop the other export and start this one'));
    const callout = this.body.querySelector('.callout.warn');
    if (callout) callout.append(btn);
  }

  showProgress() {
    const plan = this.plan;
    const nFiles = plan.totals?.files ?? plan.renders.reduce((a, r) => a + r.outputs.length, 0);
    const bar = h('div', { class: 'progress-bar' }, h('div', { class: 'progress-fill' }));
    const label = h('div', { class: 'progress-label' }, t('Making image 1 of {total}…', { total: String(plan.renders.length) }));
    const eta = h('div', { class: 'note' }, '');
    const list = h('ul', { class: 'file-list' });
    const cancel = h('button', { class: 'btn', type: 'button', onclick: () => this.askStop() }, t('Stop'));
    const actions = h('div', { class: 'modal-actions' }, cancel);
    const cover3 = plan.renders.some((r) => r.kind === 'cover' && r.outputs.length === 3);
    mount(this.body,
      h('div', { class: 'file-chip' }, icon('i-book'), h('span', { class: 'file-name' }, this.project.book?.title || this.pid),
        h('span', { class: 'note' }, `${plan.preset?.name || ''} · ${FORMAT_LABEL[plan.settings?.format] || ''} ${t('{dpi} dpi', { dpi: String(plan.settings?.dpi) })}`)),
      bar, label, eta,
      h('p', { class: 'note' }, tn(plan.renders.length, '{n} image', '{n} images') + ' → ' + tn(nFiles, '{n} file', '{n} files')
        + (cover3 ? ' ' + t('(the cover image is cut into 3 files)') : '')
        + (plan.renders.some((r) => r.kind === 'page') ? ' ' + t('(each double page is cut into a left and a right page)') : '') + '.'),
      list,
      // The dialog stays open while it works (closing it asks to stop); the browser stays responsive (UX-F7).
      h('p', { class: 'note' }, this.runner.kind === 'worker'
        ? t('Keep this window open until the export has finished. The pages are drawn in the background, so the browser stays responsive.')
        : t('Keep this window open until the export has finished. This browser draws the pages in this tab, so it may feel slower until then.')),
      actions);
    this.ui = { bar, label, eta, list, actions, cancel, files: 0, nFiles };
    this.rate = { samples: [] };
    clearInterval(this.etaTimer);
    this.etaTimer = setInterval(() => this.showEta(), 1000);
  }

  onProgress(p, t0) {
    if (!this.ui || this.stopping) return;
    const r = this.plan.renders.find((x) => x.n === p.n);
    const frac = p.rows_total ? p.rows / p.rows_total : 0;
    this.ui.bar.firstChild.style.width = `${Math.round(frac * 1000) / 10}%`;
    this.ui.label.textContent = t('Making image {n} of {total}', { n: String(p.n + 1), total: String(this.plan.renders.length) })
      + (r ? ` · ${r.target_label || r.label}` : '') + (p.stage === 'loading' ? ' ' + t('(loading the photos)') : '') + `… ${Math.floor(frac * 100)}%`;
    // Time left from the speed of the last 20 seconds, so it follows slow and fast images (UX-F7).
    const now = performance.now();
    const s = this.rate.samples;
    s.push([now, frac]);
    while (s.length > 2 && now - s[0][0] > 20000) s.shift();
    this.rate.t0 = t0;
    this.rate.frac = frac;
    this.showEta();
  }

  showEta() {
    if (!this.ui || this.stopping || !this.rate) return;
    const s = this.rate.samples, frac = this.rate.frac || 0, now = performance.now();
    if (s.length < 2 || frac <= 0.02 || (now - (this.rate.t0 || now)) < 3000) return;
    const [t1, f1] = s[0], [t2, f2] = s[s.length - 1];
    const speed = (f2 - f1) / Math.max(1, t2 - t1); // fraction per ms
    const overall = frac / Math.max(1, now - this.rate.t0);
    const v = speed > 0 ? speed : overall;
    const left = Math.max(0, (1 - frac) / v - (now - t2)) / 1000;
    this.ui.eta.textContent = left < 1 ? t('Almost done…') : left < 60
      ? t('About {n} seconds left', { n: String(Math.max(5, Math.ceil(left / 5) * 5)) })
      : tn(Math.ceil(left / 60), 'About {n} minute left', 'About {n} minutes left');
  }

  onRenderDone(r) {
    if (!this.ui) return;
    for (const f of r.outputs || []) {
      this.files.push(f);
      this.ui.files++;
      this.ui.list.append(this.fileRow(f));
    }
  }

  /** The plan output (and its render) of a file name. */
  outputOf(file) {
    for (const r of this.plan?.renders || []) for (const o of r.outputs || []) if (o.file === file) return { r, o };
    return null;
  }

  /** Where a cover piece goes, in plain words (from the plan's mm_rect). */
  pieceText(r, o) {
    const W = r.mm[0], hinge = this.plan?.product?.cover?.hinge;
    const [x, , w] = o.mm_rect || [o.rect[0] * r.mm[0] / r.px[0], 0, o.rect[2] * r.mm[0] / r.px[0]];
    const withHinges = !!(hinge && this.plan?.settings?.cover_hinges !== false && r.guides?.hinges?.length);
    const pos = (a) => (a < 0.05 ? t('from the left edge of the cover') : t('from {cm} cm', { cm: cm(a, 2) }));
    const v = { hinge: cm(hinge, 2), from: pos(x), w: cm(w, 2) };
    switch (o.piece) {
      case 'back': return withHinges
        ? t('Back cover and the {hinge} cm strip next to the spine: {from}, {w} cm wide', v)
        : t('Back cover: {from}, {w} cm wide', v);
      case 'spine': return t('Spine: {from}, {w} cm wide', v);
      case 'front': {
        const to = x + w >= W - 0.05 ? t('the right edge') : t('{cm} cm', { cm: cm(x + w, 2) });
        return withHinges
          ? t('Front cover and the {hinge} cm strip next to the spine: {from} to {to}, {w} cm wide', { ...v, to })
          : t('Front cover: {from} to {to}, {w} cm wide', { ...v, to });
      }
      case 'left': return t('Left page');
      case 'right': return t('Right page');
      default: return '';
    }
  }

  fileRow(f) {
    const dpi = this.plan?.settings?.dpi || 300;
    const found = this.outputOf(f.file);
    // The nominal size from the plan (the provider's numbers, e.g. 46.68 × 20.85 cm); px ÷ dpi otherwise.
    const mm = found?.o?.mm || null;
    const size = mm ? mm.map((v) => cm(v, 2)) : f.px.map((px) => num(px / dpi * 2.54, 1));
    const r = found?.r;
    const what = r ? (r.outputs.length > 1 ? this.pieceText(r, found.o) : (r.target_label || r.label)) : '';
    return h('li', null, icon('i-file'), h('span', { class: 'mono' }, f.file),
      what ? h('span', { class: 'file-what' }, what) : null,
      h('span', { class: 'note' }, `${f.px[0]} × ${f.px[1]} px · ${size[0]} × ${size[1]} cm`),
      h('span', { class: 'note right' }, fmtBytes(f.bytes)));
  }

  /** A small drawing of the cover with the three pieces marked (UX-F2). */
  coverDiagram(r) {
    const [W, H] = r.mm;
    const NS = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('class', 'cover-diagram');
    svg.setAttribute('viewBox', `-1 -1 ${W + 2} ${H + 2}`);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', t('The cover with its three images'));
    const add = (tag, attrs, text) => { const e = document.createElementNS(NS, tag); for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v)); if (text) e.textContent = text; svg.append(e); return e; };
    add('rect', { x: 0, y: 0, width: W, height: H, class: 'cd-cover' });
    const names = { back: t('a · back'), spine: 'b', front: t('c · front') };
    for (const o of r.outputs) {
      const [x, , w] = o.mm_rect || [o.rect[0] * W / r.px[0], 0, o.rect[2] * W / r.px[0]];
      add('rect', { x, y: 0, width: w, height: H, class: `cd-piece cd-${o.piece}` });
      add('text', { x: x + w / 2, y: H / 2, class: 'cd-label', 'text-anchor': 'middle', 'dominant-baseline': 'middle', 'font-size': Math.min(H / 6, 14) }, names[o.piece] || o.piece);
    }
    return svg;
  }

  askStop() {
    if (!this.ui || this.stopping || !this.busy) return;
    const { actions, cancel } = this.ui;
    const keep = h('button', { class: 'btn', type: 'button', onclick: () => mount(actions, cancel) }, t('Keep exporting'));
    const stop = h('button', { class: 'btn danger', type: 'button', onclick: () => this.stopNow() }, t('Stop exporting'));
    mount(actions, h('span', { class: 'confirm-text' }, t('Stop exporting? The files made so far are deleted.')), keep, stop);
    keep.focus();
  }

  async stopNow() {
    if (this.stopping) return;
    this.stopping = true;
    if (this.ui) { mount(this.ui.actions, h('span', { class: 'confirm-text' }, t('Stopping…'))); this.ui.label.textContent = t('Stopping the export…'); }
    this.runner.cancel();
    let st = null;
    try { st = await exportApi.cancel(this.job); } catch { /* read below */ }
    if (!st || (st.state !== 'canceled' && st.state !== 'done' && st.state !== 'failed')) {
      try { st = await exportApi.status(this.job); } catch { /* unknown */ }
    }
    this.stopping = false;
    this.busy = false;
    if (this.closed) return;
    if (st?.state === 'done') { this.showResult(st, t('The export had already finished when you pressed Stop, so the files were kept.')); return; }
    this.showSettings({ title: t('Export stopped'), text: st?.state === 'canceled' || !st ? t('No files were kept.') : t('The export ended as “{state}”.', { state: st.state }) });
  }

  // ================================================================ step 5: result
  showResult(st, note = null) {
    this.busy = false;
    const files = st.files?.length ? st.files : this.files;
    this.title.textContent = tn(files.length, '{n} file saved', '{n} files saved');
    const total = files.reduce((a, f) => a + (f.bytes || 0), 0);
    const where = st.path || (st.folder ? `exports/${st.folder}` : '');
    const open = this.canOpen && st.folder ? h('button', { class: 'btn', type: 'button', onclick: () => this.openFolder(st.folder) }, icon('i-file'), t('Open folder')) : null;
    const zip = st.folder ? h('button', { class: 'btn primary big', type: 'button', onclick: () => this.downloadZip(st.folder) }, icon('i-import'), t('Download ZIP')) : null;
    const list = h('ul', { class: 'file-list' }, files.map((f) => this.fileRow(f)));
    const provider = this.plan?.preset?.provider;
    const ext = (files[0]?.file || '').replace(/^.*\./, '').toUpperCase();
    const cover3 = (this.plan?.renders || []).find((r) => r.kind === 'cover' && r.outputs.length === 3);
    mount(this.body,
      note ? h('div', { class: 'callout warn' }, icon('i-alert'), note) : null,
      h('div', { class: 'result-ok' }, icon('i-check'), h('span', null, tn(files.length, '{n} file saved ({size})', '{n} files saved ({size})', { size: fmtBytes(total) }))),
      where ? h('div', { class: 'file-chip' }, icon('i-file'), h('span', { class: 'mono folder' }, where)) : null,
      provider ? h('p', { class: 'note' }, tn(files.length, 'Upload the {n} {ext} image to {provider} in this order: the number at the start of each name is its place, and the list below says which double page each one is. Check the result with the provider’s preview (“Vista Previa”) before ordering.', 'Upload the {n} {ext} images to {provider} in this order: the number at the start of each name is its place, and the list below says which double page each one is. Check the result with the provider’s preview (“Vista Previa”) before ordering.', { ext, provider })) : null,
      // export.yaml is Pliego's record, next to the images (UX-F8).
      h('p', { class: 'note' }, st.folder
        ? t('The folder and the ZIP also hold export.yaml, Pliego’s record of this export (sizes, settings, checks). It is not a picture: do not upload it.')
        : t('The folder also holds export.yaml, Pliego’s record of this export (sizes, settings, checks). It is not a picture: do not upload it.')),
      cover3 ? h('div', { class: 'cover-pieces' },
        h('p', { class: 'note' }, t('The cover is in three images. In the provider’s editor, drag each one onto its place, edge to edge (left to right):')),
        this.coverDiagram(cover3),
        h('ol', { class: 'plain-list' }, cover3.outputs.map((o) => h('li', null, h('span', { class: 'mono' }, o.file), ` · ${this.pieceText(cover3, o)}`)))) : null,
      list,
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Close')),
        h('button', { class: 'btn', type: 'button', onclick: () => this.showSettings() }, t('Export again')),
        open, zip));
    zip?.focus();
  }

  async openFolder(name) {
    try { await exportApi.open(this.pid, name); } catch (e) { this.flash(t('The folder could not be opened: {error}', { error: e.message || e })); }
  }

  async downloadZip(name) {
    const url = exportApi.zipUrl(this.pid, name);
    let href = url, revoke = null;
    if (isMock) {
      const res = await rawFetch(url);
      if (!res.ok) { this.flash(t('The ZIP could not be made.')); return; }
      href = revoke = URL.createObjectURL(await res.blob());
    }
    const a = h('a', { href, download: `${this.pid}-${name}.zip`, style: { display: 'none' } });
    document.body.append(a);
    a.click();
    a.remove();
    if (revoke) setTimeout(() => URL.revokeObjectURL(revoke), 30000);
  }

  flash(text) {
    const box = h('div', { class: 'callout warn' }, icon('i-alert'), text);
    this.body.prepend(box);
    setTimeout(() => box.remove(), 6000);
  }

  // ================================================================ errors
  errorBox(title, text) {
    return h('div', { class: 'import-error', role: 'alert' }, icon('i-alert'), h('div', null, h('strong', null, title), h('p', null, text)));
  }

  showError(title, text, canRetry = true) {
    this.busy = false;
    this.title.textContent = t('Export for printing');
    mount(this.body, this.errorBox(title, text),
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Close')),
        canRetry && this.preset ? h('button', { class: 'btn primary', type: 'button', onclick: () => this.showSettings() }, t('Back to the settings')) : null));
  }
}
