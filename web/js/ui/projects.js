// Project picker: every folder under the projects root that contains book.yaml, as cards with a cover
// thumbnail rendered client-side by the same renderer.

import { h, icon, mount, fmtDate, queue } from '../util/dom.js';
import { api, isMock } from '../api.js';
import { renderThumb } from './thumbs.js';
import { openImportDialog, isPhAName } from './import.js';
import { openNewBookDialog } from './new-book.js';
import { watchFileDrag } from './drag-watch.js';
import { openExportDialog } from '../export/export-dialog.js';
import { deleteBook } from './delete-book.js';
import { updateBanner } from './update-banner.js';
import { t, tn, getLang, setLang, LANGS } from '../i18n.js';

const q = queue(2);

/**
 * @param {HTMLElement} root
 * @param {any} app GET /api/app
 */
export async function showProjects(root, app) {
  // The editor comes first: "New photobook" is the main action. Importing a FotoLibro book (.PhA) is a
  // small secondary action; a dragged .PhA shows the drop overlay only while the drag is over the window.
  const startImport = (file = null) => openImportDialog({
    app, file,
    onImported: () => { if (!location.hash || location.hash === '#/' || location.hash === '#') showProjects(root, app); },
  });
  const startNew = () => openNewBookDialog({ app });
  const header = h('header', { class: 'topbar' },
    h('span', { class: 'brand' }, icon('i-book'), h('span', null, 'Pliego')),
    h('div', { class: 'doc-title' },
      h('div', { class: 'title' }, t('Photobooks')),
      h('div', { class: 'subtitle' }, app?.mode === 'server' ? t('Server workspace') : app?.projects_root ? app.projects_root : '')),
    h('div', { class: 'spacer' }),
    isMock ? h('span', { class: 'badge warn', title: t('Data comes from web/dev/mock-api.js') }, t('Mock data')) : null,
    h('button', { class: 'btn ghost', type: 'button', id: 'import-btn', title: t('Bring in a book made with FotoLibro'), onclick: () => startImport() },
      icon('i-import'), t('Import from FotoLibro (.PhA)…')),
    h('button', { class: 'btn primary', type: 'button', id: 'new-btn', onclick: startNew }, icon('i-plus'), t('New photobook')),
    langSwitch(),
    app ? h(app.update?.enabled ? 'button' : 'span', {
      class: 'version', type: app.update?.enabled ? 'button' : null,
      title: app.update?.enabled ? t('Check for a new version') : null,
      onclick: app.update?.enabled ? () => banner.check(true) : null,
    }, t('v{version} · format {format}', { version: String(app.version), format: String(app.format) })) : null);
  const banner = updateBanner(app);
  const body = h('main', { class: 'projects-main' }, h('div', { class: 'loading-screen' }, h('div', { class: 'spinner' }), t('Loading projects…')));
  const dropHint = h('div', { class: 'drop-overlay', 'aria-hidden': 'true' },
    h('div', { class: 'drop-overlay-card' }, icon('i-import', 'big'), h('strong', null, t('Drop the FotoLibro book (.PhA) to import it'))));
  const screen = h('div', { class: 'projects-screen' }, header, banner.el, body, dropHint);
  banner.check(false);
  watchFileDrag(screen, {
    onChange: (on) => screen.classList.toggle('dragging', on),
    onDrop: (files) => startImport(files.find((f) => isPhAName(f.name)) || files[0] || null),
  });

  mount(root, screen);

  let list;
  try {
    list = (await api.projects()).projects || [];
  } catch (e) {
    mount(body, h('div', { class: 'error-screen' }, h('h1', null, t('Projects could not be listed')), h('p', null, e.message)));
    return;
  }
  if (!list.length) {
    mount(body, h('div', { class: 'empty-state' },
      icon('i-book', 'big'),
      h('h1', null, t('Make your first photobook')),
      h('p', null, t('Choose a size, give it a title and start placing your photos.')),
      h('button', { class: 'btn primary big', type: 'button', id: 'new-empty-btn', onclick: startNew }, icon('i-plus'), t('New photobook')),
      h('p', { class: 'note' }, t('Already have a book made with FotoLibro?'), ' ',
        h('button', { class: 'link-btn', type: 'button', onclick: () => startImport() }, t('Import from FotoLibro (.PhA)…'))),
      app?.projects_root ? h('p', { class: 'note' }, ...withCode(t('Projects are kept in {path}.'), app.projects_root)) : null));
    return;
  }
  const onDeleted = () => showProjects(root, app);
  const cards = list.map((p) => card(p, app, onDeleted));
  const grid = h('ul', { class: 'project-grid' }, cards.map((c) => c.el));
  mount(body, h('h2', { class: 'section-title' }, tn(list.length, '{n} project', '{n} projects')), grid);
  watchThumbs(body, cards.filter((c) => c.draw));
}

/** A translated sentence with one {path} placeholder, the path shown as <code>. */
function withCode(sentence, path) {
  const [a, b = ''] = sentence.split('{path}');
  return [a, h('code', null, path), b];
}

/** Interface language: Català / English. Changing it reloads the page (nothing is open here). */
function langSwitch() {
  const sel = h('select', { class: 'text-input lang-select', id: 'lang-select', 'aria-label': t('Language'),
    onchange: () => setLang(sel.value) },
  LANGS.map((l) => h('option', { value: l.id, selected: l.id === getLang() ? '' : null }, l.label)));
  sel.value = getLang();
  return h('label', { class: 'lang-switch', title: t('Interface language') }, h('span', null, t('Language')), sel);
}

/**
 * Start each card's cover render when the card comes near the visible part of the scroll container.
 * Cards that are already visible start at once: they do not wait for a first IntersectionObserver
 * callback (that callback never came in some browsers / headless runs, which left every card blank).
 * @param {HTMLElement} scroller the element that scrolls the grid
 * @param {{el: HTMLElement, draw: () => void}[]} cards
 */
function watchThumbs(scroller, cards) {
  const MARGIN = 200;
  const pending = new Map(cards.map((c) => [c.el, c]));
  /** @type {IntersectionObserver|null} */
  let io = null;
  const start = (c) => {
    if (!pending.delete(c.el)) return;
    if (io) { io.unobserve(c.el); if (!pending.size) io.disconnect(); }
    c.draw();
  };
  const view = scroller.getBoundingClientRect();
  for (const c of cards) {
    const r = c.el.getBoundingClientRect();
    if (r.bottom >= view.top - MARGIN && r.top <= view.bottom + MARGIN) start(c);
  }
  if (!pending.size) return;
  if (typeof IntersectionObserver === 'undefined') {
    for (const c of [...pending.values()]) start(c);
    return;
  }
  io = new IntersectionObserver((entries) => {
    for (const e of entries) {
      const c = e.isIntersecting ? pending.get(/** @type {HTMLElement} */ (e.target)) : null;
      if (c) start(c);
    }
  }, { root: scroller, rootMargin: `${MARGIN}px 0px` });
  for (const c of pending.values()) io.observe(c.el);
}

function card(p, app = null, onDeleted = () => {}) {
  const href = `#/p/${encodeURIComponent(p.id)}`;
  // "Delete…": shown on hover and on keyboard focus; asks first, then moves the book to the trash.
  const del = () => h('button', { type: 'button', class: 'card-delete', title: t('Delete this photobook…'), 'aria-label': t('Delete {name}…', { name: p.title || p.id }),
    onclick: async () => { if (await deleteBook({ pid: p.id, title: p.title || p.id, app })) onDeleted(); } }, icon('i-delete'));
  if (p.error) {
    return { el: h('li', { class: 'project-card broken' },
      h('a', { href, class: 'card-link' },
        h('div', { class: 'card-thumb broken' }, icon('i-alert', 'big')),
        h('div', { class: 'card-body' },
          h('div', { class: 'card-title' }, p.id),
          h('div', { class: 'card-error' }, `${p.error.file || 'book.yaml'}:${p.error.line ?? '?'}:${p.error.column ?? '?'}`),
          h('div', { class: 'note' }, p.error.message))),
      del()), draw: null };
  }
  const canvas = h('canvas', { class: 'card-canvas', 'aria-hidden': 'true' });
  const thumb = h('div', { class: 'card-thumb' }, canvas);
  const errs = p.problems?.errors || 0, warns = p.problems?.warnings || 0;
  const el = h('li', { class: 'project-card' },
    h('a', { href, class: 'card-link' },
      thumb,
      h('div', { class: 'card-body' },
        h('div', { class: 'card-title', title: p.title }, p.title || p.id),
        h('div', { class: 'card-sub' }, p.product || ''),
        h('div', { class: 'card-meta' },
          p.page ? h('span', null, t('{w} × {h} cm', { w: +(p.page.width / 10).toFixed(1), h: +(p.page.height / 10).toFixed(1) })) : null,
          h('span', null, p.page_count == null ? t('– pages') : tn(p.page_count, '{n} page', '{n} pages')),
          p.cover ? h('span', null, t('cover')) : null),
        h('div', { class: 'card-foot' },
          h('span', { class: 'note' }, fmtDate(p.modified)),
          errs ? h('span', { class: 'chip error' }, tn(errs, '{n} error', '{n} errors')) : null,
          warns ? h('span', { class: 'chip warning' }, tn(warns, '{n} warning', '{n} warnings')) : null))),
    del(),
    h('button', { type: 'button', class: 'card-export', title: t('Export for printing'), onclick: () => openExportDialog({ app, pid: p.id }) }, icon('i-export'), t('Export')));
  // Cover thumbnail: the first spread in book order (the cover when the book has one), drawn by the
  // same renderer as the editor. watchThumbs() decides when to start it.
  const draw = () => {
    q(async () => {
      const project = await api.project(p.id);
      project.id = project.id || p.id;
      const first = project.spreads?.[0];
      if (!first) { thumb.classList.add('empty'); return; }
      const doc = await api.spread(p.id, first.id).catch(() => ({ id: first.id, info: first, spread: null }));
      await renderThumb(canvas, project, doc, { maxW: thumb.clientWidth - 24 || 240, maxH: thumb.clientHeight - 24 || 140 });
      thumb.classList.add('ready');
    }).catch((e) => {
      console.warn('Card thumbnail failed', p.id, e);
      thumb.classList.add('failed');
      thumb.append(icon('i-alert', 'big'));
      thumb.title = t('The cover preview could not be drawn: {error}', { error: e?.message || e });
    });
  };
  return { el, draw };
}
