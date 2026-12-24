// Left strip: one live mini-render per spread, in book order (cover, endpapers, inner spreads), the current
// one highlighted. Thumbnails render lazily when scrolled into view and are cached by spread rev.
// With editing (editor.md §9.3, §12.1): double pages can be dragged to reorder them (Alt+↑/↓ on a focused
// thumbnail), each has a "⋯" menu (add after, delete, move earlier/later), and "+ Add double page" sits below.

import { h, icon, queue } from '../util/dom.js';
import { renderThumb } from './thumbs.js';
import { t } from '../i18n.js';

const THUMB_W = 168;
const THUMB_H = 120;

export class Navigator {
  /**
   * @param {{project:any, loadSpread:(sid:string)=>Promise<any>, onPick:(sid:string)=>void}} opts
   */
  constructor({ project, loadSpread, onPick }) {
    this.project = project;
    this.loadSpread = loadSpread;
    this.onPick = onPick;
    this.items = new Map();
    this.rendered = new Map(); // sid → rev drawn
    this.q = queue(2);
    /** @type {null | {canEdit:()=>boolean, onAdd:(after:string)=>void, onDelete:(sid:string)=>void,
     *   onMove:(sid:string, beforeId:string|null)=>void, onStep:(sid:string, dir:number)=>void}} */
    this.edit = null;
    this.el = h('nav', { class: 'navigator', 'aria-label': t('Spreads') });
    this.list = h('ol', { class: 'nav-list', role: 'listbox', 'aria-label': t('Spreads') });
    this.addBtn = h('button', { type: 'button', class: 'btn nav-add', hidden: true, title: t('Add a double page after the current one'),
      onclick: () => this.edit?.onAdd(this.current) }, icon('i-plus'), t('Add double page'));
    this.el.append(h('div', { class: 'panel-title' }, t('Spreads')), this.list, this.addBtn);
    this.io = new IntersectionObserver((entries) => {
      for (const e of entries) if (e.isIntersecting) this.draw(/** @type {HTMLElement} */ (e.target).dataset.sid);
    }, { root: this.list, rootMargin: '200px 0px' });
    this.build();
  }

  /** Turn on the editing features. */
  setEdit(edit) {
    this.edit = edit;
    this.addBtn.hidden = !edit;
    this.rebuild();
  }

  build() {
    const p = this.project;
    const listed = new Set(p.book?.spreads || []);
    const pw = p.book?.page?.width || 200;
    const k = THUMB_W / (2 * pw); // CSS px per mm, so all inner spreads share one width
    for (const info of p.spreads || []) {
      const canvas = h('canvas', { class: 'thumb-canvas', 'aria-hidden': 'true' });
      let frame;
      const kk = Math.min(k, THUMB_W / info.trim[0], THUMB_H / info.trim[1]);
      canvas.style.width = `${Math.round(info.trim[0] * kk)}px`;
      canvas.style.height = `${Math.round(info.trim[1] * kk)}px`;
      if (info.type === 'endpaper-front' || info.type === 'endpaper-back') {
        // Show the single page on its half of the sheet; the other half is the pastedown.
        const ghost = h('div', { class: 'thumb-ghost', style: { width: `${Math.round(info.trim[0] * kk)}px`, height: `${Math.round(info.trim[1] * kk)}px` } });
        frame = h('div', { class: 'thumb-sheet' }, info.type === 'endpaper-front' ? [ghost, canvas] : [canvas, ghost]);
      } else {
        frame = h('div', { class: 'thumb-sheet' }, canvas);
      }
      const unlisted = !listed.has(info.id);
      const bad = !!info.error;
      const movable = !!this.edit && info.type === 'pages' && !unlisted;
      const li = h('li', {
        class: 'nav-item' + (unlisted ? ' unlisted' : '') + (bad ? ' has-error' : '') + (movable ? ' movable' : ''),
        role: 'option', tabindex: '-1', 'aria-selected': 'false', dataset: { sid: info.id },
        title: unlisted ? t('{label}: not listed in book.yaml', { label: info.label }) : bad ? `${info.label}: ${info.error.message}` : movable ? t('{label} (drag to move it)', { label: info.label }) : info.label,
        onclick: () => this.onPick(info.id),
      },
      h('div', { class: 'thumb-frame' }, frame,
        bad ? h('span', { class: 'thumb-badge error', title: info.error.message }, icon('i-alert')) : null),
      h('div', { class: 'nav-label' }, info.label, unlisted ? h('span', { class: 'tag' }, t('unlisted')) : null,
        movable ? h('button', { type: 'button', class: 'icon-btn nav-more', title: t('More: add, delete or move this double page'), 'aria-label': t('More'),
          onclick: (e) => { e.stopPropagation(); this.menu(info.id, e.currentTarget); } }, icon('i-more')) : null));
      if (movable) this.makeDraggable(li, info.id);
      li.addEventListener('keydown', (e) => {
        if (!this.edit || !e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return;
        if (!movable || !this.edit.canEdit()) return;
        e.preventDefault();
        e.stopPropagation();
        this.edit.onStep(info.id, e.key === 'ArrowUp' ? -1 : 1);
      });
      this.items.set(info.id, { li, canvas, info });
      this.list.append(li);
      this.io.observe(li);
    }
  }

  /** Rebuild the list after the spreads changed (add, delete, reorder, labels). */
  rebuild() {
    const scroll = this.list.scrollTop;
    this.io.disconnect();
    this.list.textContent = '';
    this.items.clear();
    this.build();
    this.list.scrollTop = scroll;
    if (this.current) this.setCurrent(this.current, false);
  }

  makeDraggable(li, sid) {
    li.draggable = true;
    li.addEventListener('dragstart', (e) => {
      if (!this.edit?.canEdit()) { e.preventDefault(); return; }
      this.dragging = sid;
      e.dataTransfer.setData('application/x-pliego-spread', sid);
      e.dataTransfer.effectAllowed = 'move';
      li.classList.add('dragging');
    });
    li.addEventListener('dragend', () => { this.dragging = null; li.classList.remove('dragging'); this.clearMarks(); });
    li.addEventListener('dragover', (e) => {
      if (!this.dragging) return;
      e.preventDefault();
      const r = li.getBoundingClientRect();
      const after = e.clientY > r.top + r.height / 2;
      this.clearMarks();
      li.classList.add(after ? 'drop-after' : 'drop-before');
    });
    li.addEventListener('drop', (e) => {
      if (!this.dragging) return;
      e.preventDefault();
      const r = li.getBoundingClientRect();
      const after = e.clientY > r.top + r.height / 2;
      const ids = [...this.items.keys()];
      const i = ids.indexOf(sid);
      const beforeId = after ? (ids[i + 1] ?? null) : sid;
      const moving = this.dragging;
      this.dragging = null;
      this.clearMarks();
      if (moving !== beforeId) this.edit?.onMove(moving, beforeId);
    });
  }

  clearMarks() {
    for (const it of this.items.values()) it.li.classList.remove('drop-before', 'drop-after');
  }

  menu(sid, anchor) {
    document.querySelector('.ed-popover')?.remove();
    const ed = this.edit;
    if (!ed) return;
    const can = ed.canEdit();
    const close = () => { pop.remove(); document.removeEventListener('pointerdown', outside, true); };
    const outside = (e) => { if (!pop.contains(e.target)) close(); };
    const item = (name, label, fn) => h('button', { type: 'button', class: 'menu-item', disabled: !can, onclick: () => { close(); fn(); } }, icon(name), label);
    const pop = h('div', { class: 'ed-popover menu', role: 'menu' },
      item('i-plus', t('Add double page after'), () => ed.onAdd(sid)),
      item('i-delete', t('Delete double page'), () => ed.onDelete(sid)),
      item('i-up', t('Move earlier'), () => ed.onStep(sid, -1)),
      item('i-down', t('Move later'), () => ed.onStep(sid, 1)));
    document.body.append(pop);
    const r = anchor.getBoundingClientRect();
    pop.style.left = `${r.right + 4}px`;
    pop.style.top = `${Math.min(r.top, window.innerHeight - 180)}px`;
    setTimeout(() => document.addEventListener('pointerdown', outside, true), 0);
  }

  draw(sid) {
    const it = this.items.get(sid);
    if (!it || it.busy) return;
    it.busy = true;
    this.q(async () => {
      const doc = await this.loadSpread(sid);
      if (this.rendered.get(sid) === (doc.rev || 'x') && it.done) return;
      const pw = this.project.book?.page?.width || 200;
      const k = Math.min(THUMB_W / (2 * pw), THUMB_W / doc.info.trim[0], THUMB_H / doc.info.trim[1]);
      await renderThumb(it.canvas, this.project, doc, { maxW: THUMB_W, maxH: THUMB_H, scale: k });
      it.done = true;
      this.rendered.set(sid, doc.rev || 'x');
      if (doc.spread?.label) it.li.title = `${it.info.label}: ${doc.spread.label}`;
    }).catch((e) => console.warn('Thumbnail failed', sid, e)).finally(() => { it.busy = false; if (it.again) { it.again = false; it.done = false; this.draw(sid); } });
  }

  /** Re-render a thumbnail (after an edit, or when its images finished loading at a better size). */
  refresh(sid) {
    const it = this.items.get(sid);
    if (!it) return;
    if (it.busy) { it.again = true; return; }
    it.done = false;
    this.draw(sid);
  }

  setCurrent(sid, scroll = true) {
    this.current = sid;
    for (const [id, it] of this.items) {
      const on = id === sid;
      it.li.classList.toggle('current', on);
      it.li.setAttribute('aria-selected', on ? 'true' : 'false');
      if (on && scroll) it.li.scrollIntoView({ block: 'nearest' });
    }
  }

  destroy() { this.io.disconnect(); }
}
