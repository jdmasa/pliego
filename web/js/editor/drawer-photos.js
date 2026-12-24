// The drawer's Photos tab (editor.md §8.4): Add photos…, a filter All / Not used yet, the thumbnail size
// slider and one tile per file of images/ with a "used" count chip or "unused". "Used" counts the references
// in the in-memory documents, so it changes as soon as a photo is placed or removed. Tiles are draggable onto
// the canvas (new frame) or onto a frame (replace).

import { h, icon, fmtBytes } from '../util/dom.js';
import { api } from '../api.js';
import { PHOTO_MIME } from './upload.js';
import { openLibrePhotos } from './librephotos.js';
import { t, tn } from '../i18n.js';

/**
 * When a photo was shot, in ms: the EXIF shot date (camera local time, read as local), else the file date.
 * Photos with neither go last.
 */
export function photoTime(m) {
  const v = Date.parse(m.taken || m.modified || '');
  return Number.isNaN(v) ? Number.MAX_SAFE_INTEGER : v;
}

export class PhotosTab {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.filter = localStorage.getItem('pliego.photoFilter') || 'all';
    this.order = localStorage.getItem('pliego.photoOrder') === 'name' ? 'name' : 'date';
    this.size = +(localStorage.getItem('pliego.thumbSize') || 96);
    this.tiles = new Map(); // path → {li, chip}
    this.root = null;
    this.timer = 0;
  }

  /** The photos of images/, by shot date (oldest first) or by name ("IMG_2" before "IMG_10"). */
  media() {
    const byName = (a, b) => a.path.localeCompare(b.path, undefined, { numeric: true, sensitivity: 'base' });
    const list = (this.ed.project.media || []).filter((m) => m.path.startsWith('images/'));
    if (this.order === 'name') return list.sort(byName);
    return list.sort((a, b) => (photoTime(a) - photoTime(b)) || byName(a, b));
  }

  /** Build the tab content (called by the drawer). */
  render() {
    this.tiles.clear();
    this.grid = h('ul', { class: 'media-grid photos-grid' });
    this.grid.style.setProperty('--thumb', `${this.size}px`);
    const slider = h('input', {
      type: 'range', min: '64', max: '200', value: String(this.size), 'aria-label': t('Thumbnail size'), title: t('Thumbnail size'),
      oninput: (e) => { this.size = +e.target.value; this.grid.style.setProperty('--thumb', `${this.size}px`); localStorage.setItem('pliego.thumbSize', String(this.size)); },
    });
    const radio = (value, label) => h('label', { class: 'seg' + (this.filter === value ? ' on' : '') },
      h('input', { type: 'radio', name: 'photo-filter', value, checked: this.filter === value, onchange: () => this.setFilter(value) }), label);
    const orderRadio = (value, label, title) => h('label', { class: 'seg' + (this.order === value ? ' on' : ''), title },
      h('input', { type: 'radio', name: 'photo-order', value, checked: this.order === value, onchange: () => this.setOrder(value) }), label);
    this.count = h('div', { class: 'media-count' });
    this.unusedNote = h('div', { class: 'note' });
    this.empty = h('p', { class: 'hint pad', hidden: true });
    this.addBtn = h('button', { type: 'button', class: 'btn primary', title: t('Add photos from your computer'), onclick: () => this.ed.uploader.pick() }, icon('i-import'), t('Add photos\u2026'));
    this.lpBtn = h('button', { type: 'button', class: 'btn lp-open', title: t('Import photos from a shared album of your LibrePhotos server'), onclick: () => openLibrePhotos(this.ed) }, icon('i-image'), t('From LibrePhotos\u2026'));
    this.root = h('div', { class: 'media-browser photos-tab' },
      h('div', { class: 'media-side' },
        this.addBtn, this.lpBtn,
        this.filterGroup = h('div', { class: 'seg-group', role: 'radiogroup', 'aria-label': t('Show') }, radio('all', t('All')), radio('unused', t('Not used yet'))),
        this.orderGroup = h('div', { class: 'seg-group', role: 'radiogroup', 'aria-label': t('Sort photos by') },
          orderRadio('date', t('Date'), t('Sort by the date the photo was shot, oldest first')),
          orderRadio('name', t('Name'), t('Sort by file name'))),
        this.count, this.unusedNote,
        h('label', { class: 'slider-label' }, icon('i-image'), slider)),
      h('div', { class: 'photos-scroll' }, this.empty, this.grid));
    this.refill();
    return this.root;
  }

  refill() {
    if (!this.grid) return;
    this.grid.textContent = '';
    this.tiles.clear();
    for (const m of this.media()) this.addTile(m);
    this.update();
    // On first render the tab is not in the page yet (update() skips it): count, chips and the empty
    // message are filled in once it is.
    requestAnimationFrame(() => this.update());
  }

  addTile(m) {
    const img = h('img', { alt: '', loading: 'lazy', decoding: 'async', draggable: 'false' });
    if (m.format !== 'unknown') {
      api.imgSrc(this.ed.pid, m.path, 256).then((src) => { img.src = src; }).catch(() => img.replaceWith(h('div', { class: 'media-broken' }, icon('i-alert'))));
    }
    const name = m.path.replace(/^images\//, '');
    const chip = h('span', { class: 'chip' });
    const li = h('li', {
      class: 'media-item', draggable: 'true', dataset: { path: m.path },
      title: `${name}\n${m.width} \u00d7 ${m.height} px \u00b7 ${String(m.format).toUpperCase()} \u00b7 ${fmtBytes(m.bytes)}\n${t('Drag it onto the page to place it, or onto a photo frame to replace its photo.')}`,
      ondragstart: (e) => {
        e.dataTransfer.setData(PHOTO_MIME, m.path);
        e.dataTransfer.setData('text/plain', name);
        e.dataTransfer.effectAllowed = 'copy';
        if (img.complete && img.naturalWidth) e.dataTransfer.setDragImage(img, 20, 20);
      },
      ondblclick: () => this.place(m.path),
    },
    h('div', { class: 'media-thumb' }, img, chip,
      !m.browser_native ? h('span', { class: 'chip right' }, String(m.format).toUpperCase()) : null),
    h('div', { class: 'media-name' }, name));
    this.tiles.set(m.path, { li, chip });
    this.grid.append(li);
  }

  /** Double-click a tile: replace the photo of the selected empty frame, else place it in the middle. */
  place(path) {
    const ed = this.ed;
    if (!ed.canEdit()) return;
    const sel = ed.primary();
    if (sel && sel.type === 'photo' && ed.selection.size === 1) { ed.setPhoto(sel.id, path); return; }
    const page = ed.targetPage();
    const [x, y, w, hgt] = page.rect;
    ed.dropPictures([path], [x + w / 2, y + hgt / 2]);
  }

  updateSoon() {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.update(), 150);
  }

  /** Used counts and new files (no rebuild of the tiles that exist). */
  update() {
    if (!this.root || !this.root.isConnected) return;
    const media = this.media();
    for (const m of media) if (!this.tiles.has(m.path)) this.addTile(m);
    for (const [p, tile] of this.tiles) if (!media.some((m) => m.path === p)) { tile.li.remove(); this.tiles.delete(p); }
    // New photos go to their place in the order, not at the end (append moves a tile that is out of place).
    let prev = null;
    for (const m of media) {
      const li = this.tiles.get(m.path).li;
      if (li.previousElementSibling !== prev) this.grid.insertBefore(li, prev ? prev.nextElementSibling : this.grid.firstChild);
      prev = li;
    }
    const used = this.ed.store.usedCounts();
    let unused = 0, shown = 0;
    for (const m of media) {
      const tile = this.tiles.get(m.path);
      const n = used.get(m.path) || 0;
      if (!n) unused++;
      tile.chip.className = n ? 'chip used' : 'chip';
      tile.chip.textContent = n ? t('used {n}\u00d7', { n }) : t('unused');
      tile.li.classList.toggle('unused', !n);
      const hide = this.filter === 'unused' && n > 0;
      tile.li.hidden = hide;
      if (!hide) shown++;
    }
    this.count.textContent = tn(media.length, '{n} photo', '{n} photos');
    this.unusedNote.textContent = unused ? t('{n} not used yet', { n: unused }) : '';
    this.empty.hidden = shown > 0;
    this.empty.textContent = media.length ? t('Every photo is used in the book.') : t('No photos yet. Drop photos from a folder onto this window, or click Add photos\u2026');
    this.addBtn.disabled = !this.ed.session?.editing;
    this.lpBtn.disabled = this.addBtn.disabled;
  }

  /** Show a photo's tile: open the Photos tab, scroll to it and highlight it (review UX-4). */
  /** Show all photos or only the unused ones; keeps the two buttons and their radios in step. */
  setFilter(value) {
    this.filter = value;
    localStorage.setItem('pliego.photoFilter', value);
    for (const input of this.filterGroup?.querySelectorAll('input[name="photo-filter"]') || []) {
      input.checked = input.value === value;
      input.closest('label')?.classList.toggle('on', input.checked);
    }
    this.refill();
  }

  /** Sort by shot date or by name; remembered in the browser. */
  setOrder(value) {
    this.order = value === 'name' ? 'name' : 'date';
    localStorage.setItem('pliego.photoOrder', this.order);
    for (const input of this.orderGroup?.querySelectorAll('input[name="photo-order"]') || []) {
      input.checked = input.value === this.order;
      input.closest('label')?.classList.toggle('on', input.checked);
    }
    this.refill();
  }

  reveal(path) {
    const d = this.ed.viewer.drawer;
    d?.setOpen?.(true);
    d?.select?.('images');
    requestAnimationFrame(() => {
      if (this.filter === 'unused') this.setFilter('all');
      const t = this.tiles.get(path);
      if (!t) return;
      t.li.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
      t.li.classList.remove('flash');
      void t.li.offsetWidth;
      t.li.classList.add('flash');
      setTimeout(() => t.li.classList.remove('flash'), 1600);
    });
  }
}
