// Double pages (editor.md §9): add, delete (with a question and undo), reorder, the page count popover and the
// spine messages. These are immediate server calls (not autosaved), made after a flush; each is one undo
// step whose undo/redo call the server again. The UI never computes the spine or labels: it applies the
// server's SpreadsChanged answer (DocStore.applySpreadsChanged).

import { h, icon } from '../util/dom.js';
import { editApi } from './edit-api.js';
import { ask, toast } from './dialogs.js';
import { t, tn, num } from '../i18n.js';

const isPages = (info) => info && info.type === 'pages';

/** Plain words for the content of a spread ("3 photos and 1 text"). */
export function describeContent(spread) {
  const els = spread?.elements || [];
  const n = { photo: 0, text: 0, other: 0 };
  for (const e of els) {
    if (e.type === 'photo' || e.type === 'image') n.photo++;
    else if (e.type === 'text') n.text++;
    else n.other++;
  }
  const parts = [];
  if (n.photo) parts.push(tn(n.photo, '{n} photo', '{n} photos'));
  if (n.text) parts.push(tn(n.text, '{n} text', '{n} texts'));
  if (n.other) parts.push(tn(n.other, '{n} other item', '{n} other items'));
  if (!parts.length) return '';
  return parts.length === 1 ? parts[0] : t('{list} and {last}', { list: parts.slice(0, -1).join(', '), last: parts[parts.length - 1] });
}

/**
 * Where "Add double page" puts the new spread (§9.1): after the current pages spread; the first double page
 * when the cover or the front endpaper is current; before the back endpaper (null) when that is current.
 */
export function addAfter(info) {
  if (!info) return null;
  if (info.type === 'endpaper-back') return null;
  return info.id;
}

/**
 * Move a pages spread in a book order (only pages spreads move; the cover, front endpaper and back endpaper
 * stay). Returns the new order or null when the move is not allowed.
 * @param {string[]} order book.spreads
 * @param {(id:string)=>boolean} pagesOf
 * @param {string} id the pages spread to move
 * @param {string|null} beforeId put it before this spread; null (or the back endpaper) = after the last
 *        double page; the cover or the front endpaper = before the first double page
 */
export function moveBefore(order, pagesOf, id, beforeId) {
  if (!pagesOf(id) || id === beforeId) return null;
  const rest = order.filter((x) => x !== id);
  const pageIdx = rest.map((x, i) => (pagesOf(x) ? i : -1)).filter((i) => i >= 0);
  let idx;
  if (beforeId && pagesOf(beforeId)) idx = rest.indexOf(beforeId);
  else if (beforeId && (beforeId === 'cover' || beforeId === 'endpaper-front')) idx = pageIdx.length ? pageIdx[0] : rest.indexOf('endpaper-back') >= 0 ? rest.indexOf('endpaper-back') : rest.length;
  else idx = pageIdx.length ? pageIdx[pageIdx.length - 1] + 1 : rest.length;
  const out = rest.slice();
  out.splice(idx, 0, id);
  return out.join() === order.join() ? null : out;
}

export class SpreadTools {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.busy = false;
  }

  get project() { return this.ed.project; }
  info(sid) { return (this.project.spreads || []).find((s) => s.id === sid) || null; }
  pagesCount() { return (this.project.spreads || []).filter(isPages).length; }

  /** Run a spread operation: flush, call, apply the answer; errors become messages. */
  async run(fn, failText) {
    const ed = this.ed;
    if (!ed.session.editing) { toast(t('This book is read-only in this window.'), 'error'); return null; }
    if (this.busy) return null;
    this.busy = true;
    try {
      if (!(await ed.saver.flush())) { toast(t('Your changes could not be saved, so the double pages were not changed. Try again.'), 'error'); return null; }
      return await fn();
    } catch (err) {
      toast(this.errorText(err, failText), 'error', 9000);
      if (err && err.code === 'conflict') await ed.reloadProject(true);
      return null;
    } finally {
      this.busy = false;
    }
  }

  errorText(err, failText) {
    const code = err && err.code;
    if (code === 'last_spread') return t('A book needs at least one double page.');
    if (code === 'not_pages') return t('The cover and the endpapers can\u2019t be deleted or moved.');
    if (code === 'invalid' && /250|too many/i.test(JSON.stringify(err.extra || {}) + err.message)) return t('Pliego can\u2019t add more double pages (the most is {max}).', { max: String(this.ed.app.edit?.max_spreads || 250) });
    if (code === 'conflict') return t('The book was changed somewhere else. It has been reloaded; try again.');
    if (code === 'network') return t('{what}: Pliego is not reachable.', { what: failText });
    return t('{what}: {error}.', { what: failText, error: (err && err.message) || err });
  }

  /** Apply a SpreadsChanged answer to the documents and every view. */
  apply(res) {
    const ed = this.ed;
    const before = this.project.geometry?.page_count;
    ed.store.applySpreadsChanged(res);
    for (const doc of res.docs || []) ed.putDoc(doc.id, doc);
    if (res.deleted && res.deleted.id) ed.dropDoc(res.deleted.id);
    ed.spreadsRefreshed();
    const after = this.project.geometry?.page_count;
    if (after !== before) this.spineMessage();
  }

  spineMessage() {
    const p = this.project;
    const sp = p.geometry?.spine;
    if (sp == null || !p.book?.cover) return;
    let msg = t('The spine is now {cm} cm wide ({pages} pages).', { cm: fmtCm(sp), pages: String(p.geometry.page_count) });
    const cover = this.ed.store.doc('cover');
    if (cover?.info?.origins) {
      const loose = (cover.spread?.elements || []).filter((e) => !e.on).length;
      if (loose) msg += ' ' + tn(loose, '{n} item on the cover is not attached to the back, spine or front, so it did not move: check the cover.', '{n} items on the cover are not attached to the back, spine or front, so they did not move: check the cover.');
    }
    toast(msg, 'info', 9000);
  }

  // ---------------------------------------------------------------- add

  async add(after = addAfter(this.info(this.ed.sid)), count = 1) {
    const ed = this.ed;
    const max = ed.app.edit?.max_spreads || 250;
    if (this.pagesCount() + count > max) { toast(t('Pliego can\u2019t add more double pages (the most is {max}).', { max: String(max) }), 'error'); return; }
    const res = await this.run(() => editApi.addSpreads(ed.pid, ed.store.rev('book'), { after, count }), t('The double page could not be added'));
    if (!res) return;
    this.apply(res);
    const created = res.created || [];
    const state = { created: created.slice(), trash: [] };
    const cmd = {
      label: count > 1 ? t('Add {n} double pages', { n: count }) : t('Add double page'), files: [], sid: created[0] || null, selBefore: [], selAfter: [], async: true,
      undo: async () => {
        state.trash = [];
        for (const id of state.created.slice().reverse()) {
          const r = await editApi.deleteSpread(ed.pid, ed.store.rev('book'), id, ed.store.rev(id));
          state.trash.unshift({ id, after: r.deleted?.after ?? null, trash: r.deleted?.trash, doc: r.deleted?.doc, comments: r.deleted?.comments });
          this.apply(r);
        }
        cmd.sid = this.neighbour(after);
      },
      do: async () => {
        for (const tr of state.trash) {
          const r = await this.restore(tr);
          this.apply(r);
        }
        cmd.sid = state.created[0];
      },
    };
    ed.history.push(cmd);
    if (created[0]) ed.viewer.go(created[0]);
  }

  neighbour(after) {
    const ids = (this.project.spreads || []).map((s) => s.id);
    return after && ids.includes(after) ? after : ids[0] || null;
  }

  async restore(tr) {
    const ed = this.ed;
    try {
      return await editApi.addSpreads(ed.pid, ed.store.rev('book'), { after: tr.after, restore: tr.trash });
    } catch (err) {
      if (err && err.status === 404 && tr.doc?.spread) {
        return editApi.addSpreads(ed.pid, ed.store.rev('book'), { after: tr.after, id: tr.id, spread: tr.doc.spread, comments: tr.comments || undefined });
      }
      throw err;
    }
  }

  // ---------------------------------------------------------------- delete

  async remove(sid = this.ed.sid) {
    const ed = this.ed;
    const info = this.info(sid);
    if (!isPages(info)) { toast(t('The cover and the endpapers can\u2019t be deleted or moved.'), 'error'); return; }
    if (this.pagesCount() <= 1) { toast(t('A book needs at least one double page.'), 'error'); return; }
    const doc = ed.store.doc(sid);
    const what = describeContent(doc?.spread);
    if (what || !doc?.spread) {
      const lbl = info.label || sid;
      const pages = lbl.charAt(0).toLowerCase() + lbl.slice(1);
      const a = await ask({
        title: t('Delete {pages}?', { pages }),
        text: what ? t('The double page and everything on it will be removed: {content}. You can undo this with Undo (Ctrl+Z).', { content: what })
          : t('The double page and everything on it will be removed. You can undo this with Undo (Ctrl+Z).'),
        icon: 'i-delete',
        buttons: [{ label: t('Cancel'), value: false }, { label: t('Delete pages'), value: true, danger: true }],
        cancelValue: false,
      });
      if (!a.value) return;
    }
    const order = (this.project.spreads || []).map((s) => s.id);
    const idx = order.indexOf(sid);
    const res = await this.run(() => editApi.deleteSpread(ed.pid, ed.store.rev('book'), sid, ed.store.rev(sid)), t('The double page could not be deleted'));
    if (!res) return;
    const tr = { id: sid, after: res.deleted?.after ?? null, trash: res.deleted?.trash, doc: res.deleted?.doc, comments: res.deleted?.comments };
    if (ed.sid === sid) {
      const ids = (res.spreads || []).map((s) => s.id);
      const go = ids[Math.min(idx, ids.length - 1)] || ids[0];
      this.apply(res);
      if (go) ed.viewer.go(go);
    } else {
      this.apply(res);
    }
    const cmd = {
      label: t('Delete double page'), files: [], sid: tr.id, selBefore: [], selAfter: [], async: true,
      undo: async () => { const r = await this.restore(tr); this.apply(r); cmd.sid = tr.id; },
      do: async () => {
        const r = await editApi.deleteSpread(ed.pid, ed.store.rev('book'), tr.id, ed.store.rev(tr.id));
        tr.trash = r.deleted?.trash; tr.doc = r.deleted?.doc; tr.comments = r.deleted?.comments; tr.after = r.deleted?.after ?? tr.after;
        cmd.sid = this.neighbour(tr.after);
        this.apply(r);
      },
    };
    ed.history.push(cmd);
  }

  // ---------------------------------------------------------------- reorder

  /** Reorder at once; on failure the old order comes back with a message. */
  async reorder(order) {
    const ed = this.ed;
    const old = (this.project.book?.spreads || []).slice();
    if (order.join() === old.join()) return;
    const ok = await this.sendOrder(order, old);
    if (!ok) return;
    ed.history.push({
      label: t('Move double page'), files: [], sid: ed.sid, selBefore: [], selAfter: [], async: true,
      undo: async () => { await this.sendOrder(old, order, true); },
      do: async () => { await this.sendOrder(order, old, true); },
    });
  }

  async sendOrder(order, old, rethrow = false) {
    const ed = this.ed;
    // Show the new order at once.
    this.optimistic(order);
    try {
      if (!(await ed.saver.flush())) throw new Error(t('your changes could not be saved first'));
      const res = await editApi.reorder(ed.pid, ed.store.rev('book'), order);
      this.apply(res);
      return true;
    } catch (err) {
      this.optimistic(old);
      toast(t('The double pages could not be moved: {error}. The old order is back.', { error: (err && err.message) || err }), 'error', 9000);
      if (err && err.code === 'conflict') await ed.reloadProject(true);
      if (rethrow) throw err;
      return false;
    }
  }

  optimistic(order) {
    const p = this.project;
    const by = new Map((p.spreads || []).map((s) => [s.id, s]));
    const listed = order.map((id) => by.get(id)).filter(Boolean);
    const rest = (p.spreads || []).filter((s) => !order.includes(s.id));
    p.spreads = [...listed, ...rest];
    if (p.book) p.book.spreads = order.slice();
    this.ed.viewer.refreshSpreads?.();
  }

  /** Drag in the navigator: put `sid` before `beforeId` (null = after the last double page). */
  moveTo(sid, beforeId) {
    const order = (this.project.book?.spreads || []).slice();
    const next = moveBefore(order, (id) => isPages(this.info(id)), sid, beforeId);
    if (next) this.reorder(next);
  }

  /** Move a spread one place earlier (-1) or later (+1) among the pages spreads (Alt+↑/↓, ⋯ menu). */
  step(sid, dir) {
    const order = (this.project.book?.spreads || []).slice();
    const pagesOf = (id) => isPages(this.info(id));
    const pages = order.filter(pagesOf);
    const i = pages.indexOf(sid);
    const j = i + dir;
    if (i < 0 || j < 0 || j >= pages.length) return;
    [pages[i], pages[j]] = [pages[j], pages[i]];
    let k = 0;
    const next = order.map((id) => (pagesOf(id) ? pages[k++] : id));
    this.reorder(next);
  }

  // ---------------------------------------------------------------- status bar and popover

  renderStatus() {
    const v = this.ed.viewer;
    const box = v.statusLeft;
    if (!box) return;
    const p = this.project;
    const pc = p.geometry?.page_count ?? this.pagesCount() * 2;
    const nSpreads = (p.spreads || []).length;
    const btn = h('button', { type: 'button', class: 'stat-btn', title: t('Pages of this book: add or delete double pages'), onclick: (e) => this.popover(e.currentTarget) },
      h('strong', null, String(pc)), ' ', t('pages'), icon('i-chevron-up', 'small flip'));
    box.replaceChildren(btn,
      p.geometry?.spine != null && p.book?.cover ? h('span', { class: 'stat', title: t('The spine width for this page count. Export for printing uses the print shop\u2019s own spine size, which can differ a little.') }, t('spine {cm} cm', { cm: fmtCm(p.geometry.spine) })) : null,
      h('span', { class: 'stat' }, tn(nSpreads, '{n} spread', '{n} spreads')));
    // The delete button in the spread navigation.
    if (!this.delBtn) {
      this.delBtn = h('button', { type: 'button', class: 'icon-btn', title: t('Delete this double page'), 'aria-label': t('Delete this double page'), onclick: () => this.remove() }, icon('i-delete'));
      this.addBtn = h('button', { type: 'button', class: 'icon-btn', title: t('Add a double page after this one'), 'aria-label': t('Add a double page after this one'), onclick: () => this.add() }, icon('i-plus'));
      v.spreadNav?.append(this.addBtn, this.delBtn);
    }
    const info = this.info(this.ed.sid);
    const editing = !!this.ed.session?.editing;
    this.delBtn.disabled = !editing || !isPages(info) || this.pagesCount() <= 1;
    this.addBtn.disabled = !editing;
  }

  popover(anchor) {
    document.querySelector('.ed-popover')?.remove();
    const p = this.project;
    const pc = p.geometry?.page_count ?? this.pagesCount() * 2;
    const rule = p.book?.product?.page_count;
    const editing = !!this.ed.session?.editing;
    const count = h('input', { type: 'number', min: '1', max: '50', value: '1', class: 'num-input small', 'aria-label': t('How many double pages') });
    const info = this.info(this.ed.sid);
    const close = () => { pop.remove(); document.removeEventListener('pointerdown', outside, true); };
    const outside = (e) => { if (!pop.contains(e.target) && e.target !== anchor) close(); };
    const pop = h('div', { class: 'ed-popover', role: 'dialog', 'aria-label': t('Pages') },
      h('p', null, t('This book has {pages} pages ({spreads} double pages).', { pages: pc, spreads: pc / 2 })),
      rule ? h('p', { class: 'note' }, t('Only for your information: FotoLibro sold this product with {min} to {max} pages, in steps of {step}. Your print shop has its own limits; Export for printing shows them and checks the book.', { min: rule.min, max: rule.max, step: rule.step })) : null,
      p.geometry?.spine != null && p.book?.cover ? h('p', { class: 'note' }, t('The spine shown here ({cm} cm) follows the page count. Export for printing uses the print shop\u2019s own spine size, which can differ a little.', { cm: fmtCm(p.geometry.spine) })) : null,
      h('div', { class: 'pop-row' },
        h('button', { type: 'button', class: 'btn', disabled: !editing, onclick: () => { const n = Math.max(1, Math.min(50, Math.round(+count.value || 1))); close(); this.add(null, n); } }, t('Add')),
        count, h('span', null, t('double page(s) at the end'))),
      h('button', { type: 'button', class: 'btn', disabled: !editing || !isPages(info) || this.pagesCount() <= 1, onclick: () => { close(); this.remove(); } }, icon('i-delete'), t('Delete this double page')));
    document.body.append(pop);
    const r = anchor.getBoundingClientRect();
    pop.style.left = `${Math.max(8, r.left)}px`;
    pop.style.bottom = `${window.innerHeight - r.top + 6}px`;
    setTimeout(() => document.addEventListener('pointerdown', outside, true), 0);
    pop.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } });
  }
}

const fmtCm = (mm) => num(Math.round(mm * 10) / 100);
