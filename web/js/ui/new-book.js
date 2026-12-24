// "New photobook" dialog (docs/start-screen.md): title, size, number of pages, then POST /api/projects and
// open the new book in the editor. The sizes come from GET /api/book-formats (the print shop products of the
// export presets, the old FotoLibro sizes and "Custom size"). The pure helpers below are tested in
// web/test/start-test.js.

import { h, icon, mount } from '../util/dom.js';
import { api, ApiError } from '../api.js';
import { t, num } from '../i18n.js';

/** "19,7" style centimetres from mm (one decimal, trailing ",0" dropped; decimal comma in Catalan). */
export function cm(mm) {
  const v = Math.round(mm) / 10;
  return num(+v.toFixed(1));
}

/** Formats grouped for <optgroup>, in list order: [{group, formats}]. */
export function groupFormats(formats) {
  const out = [];
  for (const f of formats || []) {
    let g = out.find((x) => x.group === f.group);
    if (!g) { g = { group: f.group, formats: [] }; out.push(g); }
    g.formats.push(f);
  }
  return out;
}

/** Every allowed page count of a range (even, min..max on the step). */
export function pageChoices(p) {
  const step = Math.max(2, p.step || 2);
  const out = [];
  for (let n = p.min; n <= p.max && out.length < 1000; n += step) if (n % 2 === 0) out.push(n);
  return out;
}

/** The allowed page count nearest to n (ties go up), or the range's default when n is not a number. */
export function nearestPages(n, p) {
  const all = pageChoices(p);
  if (!all.length) return p.default || 0;
  if (!Number.isFinite(n)) return p.default ?? all[0];
  let best = all[0];
  for (const c of all) if (Math.abs(c - n) < Math.abs(best - n) || (Math.abs(c - n) === Math.abs(best - n) && c > best)) best = c;
  return best;
}

/** Parse a length typed in cm ("21", "20,5", "20.5") to mm, or NaN. */
export function parseCm(s) {
  const t = String(s ?? '').trim().replace(',', '.');
  if (!/^\d+(\.\d+)?$/.test(t)) return NaN;
  return Math.round(parseFloat(t) * 100) / 10; // 0.1 mm
}

/**
 * Check the form like the server does. Returns {ok, errors: {field: message}, req} where req is the POST body.
 * @param {{title: string, format: any, pages: number, width?: string, height?: string, endpapers?: boolean}} v
 * @param {{title_max?: number, custom_min_mm?: number, custom_max_mm?: number}} [limits]
 */
export function validateNewBook(v, limits = {}) {
  const errors = {};
  const title = String(v.title ?? '').trim();
  const max = limits.title_max || 120;
  if (!title) errors.title = t('Give the photobook a title.');
  else if ([...title].length > max) errors.title = t('The title is too long (at most {max} characters).', { max });
  // eslint-disable-next-line no-control-regex
  else if (/[\u0000-\u001f\u007f]/.test(title)) errors.title = t('The title cannot contain line breaks or tabs.');
  const f = v.format;
  const req = { title, format: f?.id || '', pages: v.pages };
  if (!f) errors.format = t('Choose a size for the photobook.');
  if (f?.custom) {
    const lo = limits.custom_min_mm || 50, hi = limits.custom_max_mm || 600;
    for (const k of ['width', 'height']) {
      const mm = parseCm(v[k]);
      if (!(mm >= lo && mm <= hi)) {
        errors[k] = k === 'width'
          ? t('Type a width between {lo} and {hi} cm.', { lo: lo / 10, hi: hi / 10 })
          : t('Type a height between {lo} and {hi} cm.', { lo: lo / 10, hi: hi / 10 });
      }
      req[k] = mm;
    }
  }
  if (typeof v.endpapers === 'boolean') req.endpapers = v.endpapers;
  if (f && !pageChoices(f.pages).includes(v.pages)) {
    const step = Math.max(2, f.pages.step || 2);
    errors.pages = step === 2
      ? t('Choose between {min} and {max} pages (an even number).', { min: f.pages.min, max: f.pages.max })
      : t('Choose between {min} and {max} pages, in steps of {step}.', { min: f.pages.min, max: f.pages.max, step });
  }
  return { ok: Object.keys(errors).length === 0, errors, req };
}

/** One plain-English line about a format: page size, cover, endpapers, page range. */
export function describeFormat(f, width = '', height = '') {
  const parts = [];
  if (f.custom) {
    const w = parseCm(width), hh = parseCm(height);
    if (w > 0 && hh > 0) parts.push(t('Pages {w} × {h} cm', { w: cm(w), h: cm(hh) }));
  } else if (f.page) {
    parts.push(t('Pages {w} × {h} cm', { w: cm(f.page.width), h: cm(f.page.height) }));
  }
  parts.push(f.cover || f.custom ? t('hard cover with spine') : t('no printed cover'));
  if (f.endpapers) parts.push(t('endpapers'));
  parts.push(t('{min}–{max} pages', { min: f.pages.min, max: f.pages.max }));
  return parts.join(' · ');
}

/**
 * Open the dialog.
 * @param {{app?: any, onCreated?: (pid: string) => void}} [opts]
 */
export function openNewBookDialog(opts = {}) {
  const dlg = new NewBookDialog(opts);
  dlg.open();
  return dlg;
}

class NewBookDialog {
  constructor(opts) {
    this.opts = opts;
    this.busy = false;
    this.body = h('div', { class: 'import-body' }, h('div', { class: 'loading-inline' }, h('div', { class: 'spinner' }), t('Loading the sizes…')));
    this.card = h('div', { class: 'modal newbook-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'newbook-title' },
      h('div', { class: 'modal-head' }, icon('i-book'), h('h2', { class: 'import-title', id: 'newbook-title' }, t('New photobook')),
        h('div', { class: 'spacer' }),
        h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: () => this.close() }, icon('i-close'))),
      this.body);
    this.backdrop = h('div', { class: 'modal-backdrop', onmousedown: (e) => { if (e.target === this.backdrop && !this.busy) this.close(); } }, this.card);
    this.onKey = (e) => { if (e.key === 'Escape' && !this.busy) { e.stopPropagation(); this.close(); } };
  }

  async open() {
    document.body.append(this.backdrop);
    document.addEventListener('keydown', this.onKey, true);
    let data;
    try {
      data = await api.bookFormats();
    } catch (e) {
      mount(this.body, h('div', { class: 'import-error', role: 'alert' }, icon('i-alert'),
        h('div', null, h('strong', null, t('The sizes could not be loaded')), h('p', null, e.message || String(e)))),
      h('div', { class: 'modal-actions' }, h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Close'))));
      return;
    }
    if (this.closed) return;
    this.showForm(data.formats || [], data.limits || {});
  }

  close() {
    this.closed = true;
    document.removeEventListener('keydown', this.onKey, true);
    this.backdrop.remove();
  }

  showForm(formats, limits) {
    const groups = groupFormats(formats);
    const title = h('input', { type: 'text', class: 'text-input', id: 'nb-title', maxlength: String(limits.title_max || 120),
      autocomplete: 'off', placeholder: t('For example: Summer in Menorca') });
    const size = h('select', { class: 'text-input', id: 'nb-format' },
      groups.map((g) => h('optgroup', { label: g.group }, g.formats.map((f) => h('option', { value: f.id }, f.name)))));
    const width = h('input', { type: 'text', class: 'text-input short', id: 'nb-width', inputmode: 'decimal', value: '21', 'aria-label': t('Page width in cm') });
    const height = h('input', { type: 'text', class: 'text-input short', id: 'nb-height', inputmode: 'decimal', value: '21', 'aria-label': t('Page height in cm') });
    const customRow = h('div', { class: 'nb-custom', hidden: true },
      h('label', { class: 'field-label', for: 'nb-width' }, t('Page size')),
      h('div', { class: 'nb-wh' }, width, h('span', null, '×'), height, h('span', { class: 'note' }, t('cm (one page, without bleed)'))));
    const endpapers = h('input', { type: 'checkbox', id: 'nb-endpapers' });
    const endpapersNote = h('span', { class: 'note' });
    const pages = h('select', { class: 'text-input short', id: 'nb-pages' });
    const pagesNote = h('span', { class: 'note' });
    const desc = h('p', { class: 'nb-desc' });
    const note = h('p', { class: 'note nb-note' });
    const errBox = h('div', { class: 'import-error', role: 'alert', hidden: true });
    const fieldErr = {};
    for (const k of ['title', 'format', 'width', 'height', 'pages']) fieldErr[k] = h('div', { class: 'field-error', id: `nb-${k}-error`, hidden: true });
    const create = h('button', { class: 'btn primary big', type: 'submit', id: 'nb-create' }, icon('i-plus'), t('Create photobook'));

    const current = () => formats.find((f) => f.id === size.value) || null;
    const fillPages = (keep) => {
      const f = current();
      if (!f) return;
      const choices = pageChoices(f.pages);
      const want = keep ? nearestPages(keep, f.pages) : f.pages.default;
      mount(pages, choices.map((n) => h('option', { value: String(n), selected: n === want }, String(n))));
      pages.value = String(want);
      pagesNote.textContent = (f.pages.step || 2) > 2
        ? t('{min}–{max} pages, in steps of {step}. You can add or remove double pages later.', { min: f.pages.min, max: f.pages.max, step: f.pages.step })
        : t('{min}–{max} pages. You can add or remove double pages later.', { min: f.pages.min, max: f.pages.max });
    };
    let shownFormat = '';
    const refresh = () => {
      const f = current();
      if (!f) return;
      customRow.hidden = !f.custom;
      if (f.id !== shownFormat) { shownFormat = f.id; endpapers.checked = !!f.endpapers; }  // each size starts with what it uses
      endpapersNote.textContent = f.endpaper_pages && endpapers.checked
        ? t('This shop counts these two single pages: for example 24 pages = 1 + 11 double pages + 1.')
        : t('Hofmann and FotoLibro use a single page after the cover and before the back cover.');
      desc.textContent = describeFormat(f, width.value, height.value);
      note.textContent = f.note || '';
    };
    const showErrors = (errors) => {
      for (const [k, el] of Object.entries(fieldErr)) {
        el.textContent = errors[k] || '';
        el.hidden = !errors[k];
      }
      title.setAttribute('aria-invalid', errors.title ? 'true' : 'false');
    };
    let touched = false; // keep the page count a user chose; otherwise each size starts at its minimum
    pages.addEventListener('change', () => { touched = true; });
    size.addEventListener('change', () => { fillPages(touched ? +pages.value : 0); refresh(); });
    endpapers.addEventListener('change', refresh);
    width.addEventListener('input', refresh);
    height.addEventListener('input', refresh);
    title.addEventListener('input', () => { if (!fieldErr.title.hidden) showErrors({}); });

    const form = h('form', { class: 'import-form', novalidate: true, onsubmit: async (e) => {
      e.preventDefault();
      if (this.busy) return;
      const v = validateNewBook({ title: title.value, format: current(), pages: +pages.value, width: width.value, height: height.value, endpapers: endpapers.checked }, limits);
      showErrors(v.errors);
      errBox.hidden = true;
      if (!v.ok) { (v.errors.title ? title : v.errors.width ? width : v.errors.height ? height : pages).focus(); return; }
      this.busy = true;
      create.disabled = true;
      create.lastChild.textContent = t('Creating…');
      try {
        const res = await api.createProject(v.req);
        this.close();
        if (this.opts.onCreated) this.opts.onCreated(res.project);
        else location.hash = `#/p/${encodeURIComponent(res.project)}`;
      } catch (err) {
        this.busy = false;
        create.disabled = false;
        create.lastChild.textContent = t('Create photobook');
        if (err instanceof ApiError && err.code === 'invalid' && err.extra?.field && fieldErr[err.extra.field]) {
          showErrors({ [err.extra.field]: err.message });
          return;
        }
        mount(errBox, icon('i-alert'), h('div', null, h('strong', null, t('The photobook could not be created')), h('p', null, err.message || String(err))));
        errBox.hidden = false;
      }
    } },
    h('label', { class: 'field-label', for: 'nb-title' }, t('Title')),
    title, fieldErr.title,
    h('label', { class: 'field-label', for: 'nb-format' }, t('Size')),
    size, fieldErr.format,
    desc, note,
    customRow, fieldErr.width, fieldErr.height,
    h('label', { class: 'field-label', for: 'nb-pages' }, t('Number of pages')),
    h('div', { class: 'nb-wh' }, pages, pagesNote), fieldErr.pages,
    h('label', { class: 'radio nb-endpapers', for: 'nb-endpapers' }, endpapers, h('span', null, t('First and last page are single pages (endpapers)'))),
    h('p', { class: 'note nb-note' }, endpapersNote),
    h('p', { class: 'note' }, t('The pages start white. Add photos and text in the editor.')),
    errBox,
    h('div', { class: 'modal-actions' },
      h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Cancel')),
      create));
    mount(this.body, form);
    fillPages(0);
    refresh();
    title.focus();
  }
}
