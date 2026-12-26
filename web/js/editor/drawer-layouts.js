// The drawer's Layouts tab and "Save as layout…" (docs/layouts.md). The tab lists the user's saved layouts (first) and the starter layouts
// that fit the current spread (Double page / Single page / Cover), as little drawings made
// from the layout's fractions (no thumbnail files). Click a layout, or drag it onto the page, to apply it:
// ONE undo step; the photos already in frames move into the new frames. User layouts have a context menu
// (Rename, Delete). The pure work is in layouts.js.

import { h, s, icon } from '../util/dom.js';
import { api, ApiError } from '../api.js';
import { ask, toast } from './dialogs.js';
import { pageAt } from './transform.js';
import { ensureMasks, ensureOverlays } from './drawer-masks.js';
import { t, tn } from '../i18n.js';
import {
  KIND_LABELS, LAYOUT_MIME, saveAreas, applyArea, kindsFor, extractLayout, applyLayout,
} from './layouts.js';

const THUMB_H = 76;

/** "2 photo frames, 1 text box" (with `always`, the text boxes are named even when there are none). */
function contentsText(photos, texts, always) {
  const a = tn(photos, '{n} photo frame', '{n} photo frames');
  return texts || always ? `${a}, ${tn(texts, '{n} text box', '{n} text boxes')}` : a;
}

/** A little drawing of a layout (SVG, drawn from its fractions). */
export function layoutThumb(layout) {
  const asp = (layout.designed_for?.width || 200) / (layout.designed_for?.height || 150);
  const W = 100 * asp, H = 100;
  const kids = [s('rect', { x: 0, y: 0, width: W, height: H, fill: '#fff' })];
  for (const it of layout.items) {
    const x = it.x * W, y = it.y * H, w = it.w * W, hh = it.h * H;
    const g = s('g', { transform: it.rotation ? `rotate(${it.rotation} ${x + w / 2} ${y + hh / 2})` : null });
    if (it.type === 'photo') {
      g.append(s('rect', { x, y, width: w, height: hh, fill: '#cfd9e6', stroke: '#8497b0', 'stroke-width': 1.2 }),
        s('path', { d: `M${x} ${y + hh} L${x + w * 0.35} ${y + hh * 0.45} L${x + w * 0.6} ${y + hh * 0.75} L${x + w * 0.78} ${y + hh * 0.55} L${x + w} ${y + hh} Z`, fill: '#9fb2cb' }));
    } else {
      g.append(s('rect', { x, y, width: w, height: hh, fill: 'none', stroke: '#c0c6ce', 'stroke-width': 0.8, 'stroke-dasharray': '3 2' }));
      const lines = Math.max(1, Math.min(3, Math.floor(hh / 7)));
      const al = it.text?.align;
      for (let i = 0; i < lines; i++) {
        const lw = w * (i === lines - 1 && lines > 1 ? 0.6 : 0.9);
        const lx = al === 'center' ? x + (w - lw) / 2 : al === 'right' ? x + w - lw : x + w * 0.05;
        g.append(s('rect', { x: lx, y: y + hh / 2 - (lines * 6) / 2 + i * 6, width: lw, height: 2.6, rx: 1.3, fill: '#4b5563' }));
      }
    }
    kids.push(g);
  }
  if (layout.kind === 'double') kids.push(s('line', { x1: W / 2, y1: 0, x2: W / 2, y2: H, stroke: '#00000030', 'stroke-width': 0.8 }));
  const svg = s('svg', { viewBox: `0 0 ${W} ${H}`, width: Math.round(THUMB_H * asp), height: THUMB_H, 'aria-hidden': 'true', class: 'layout-svg' }, ...kids);
  return svg;
}

/** A small modal with one text field (and optional choices). `submit(values)` resolves to an error message or null. */
function formDialog({ title, iconName, intro, name = '', choices = null, confirm, submit }) {
  return new Promise((resolve) => {
    const prev = /** @type {HTMLElement|null} */ (document.activeElement);
    const input = h('input', { type: 'text', class: 'text-input', maxlength: '60', value: name, 'aria-label': t('Layout name'), autocomplete: 'off' });
    const err = h('p', { class: 'form-error', role: 'alert', hidden: true });
    let area = choices ? (choices.find((c) => !c.disabled) || choices[0]).id : null;
    const radios = choices ? choices.map((c) => h('label', { class: 'radio' + (c.disabled ? ' disabled' : '') },
      h('input', { type: 'radio', name: 'layout-area', checked: c.id === area, disabled: !!c.disabled, onchange: () => { area = c.id; } }),
      h('span', null, c.label, c.note ? h('span', { class: 'note inline' }, ` \u2014 ${c.note}`) : null))) : [];
    let done = false;
    const close = (v) => {
      if (done) return;
      done = true;
      back.remove();
      document.removeEventListener('keydown', onKey, true);
      prev?.focus?.({ preventScroll: true });
      resolve(v);
    };
    const go = async () => {
      okBtn.disabled = true;
      let msg = null;
      try { msg = await submit({ name: input.value, area }); } catch (e) { msg = e?.message || String(e); }
      okBtn.disabled = false;
      if (msg) { err.textContent = msg; err.hidden = false; input.focus(); } else close(true);
    };
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(false); }
      else if (e.key === 'Enter' && e.target === input) { e.preventDefault(); e.stopPropagation(); if (!okBtn.disabled) go(); }
      else if (e.key !== 'Tab' && e.key !== 'Enter' && e.key !== ' ') e.stopPropagation();
    };
    const okBtn = h('button', { type: 'button', class: 'btn primary', onclick: go }, confirm);
    const back = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back) close(false); } },
      h('div', { class: 'modal ask-modal', id: 'layout-dialog', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'ld-title' },
        h('div', { class: 'modal-head' }, icon(iconName), h('h2', { class: 'import-title', id: 'ld-title' }, title),
          h('div', { class: 'spacer' }),
          h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: () => close(false) }, icon('i-close'))),
        h('div', { class: 'import-body' },
          intro ? h('p', { class: 'note' }, intro) : null,
          h('div', { class: 'field-label' }, t('Name')), input,
          radios.length ? [h('div', { class: 'field-label' }, t('What to save')), ...radios] : null,
          err,
          h('div', { class: 'modal-actions' },
            h('button', { type: 'button', class: 'btn', onclick: () => close(false) }, t('Cancel')), okBtn))));
    document.body.append(back);
    document.addEventListener('keydown', onKey, true);
    input.focus();
    input.select();
  });
}

const apiMessage = (e) => (e instanceof ApiError ? e.message : t('The layout library could not be reached ({error}).', { error: e?.message || e }));

export class LayoutsTab {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.layouts = [];
    this.loaded = false;
    this.error = null;
    this.root = null;
    this.bindDrop();
  }

  /** Drop of a layout tile on the canvas. */
  bindDrop() {
    const ed = this.ed;
    const root = ed.viewer.shell;
    const has = (e) => [...(e.dataTransfer?.types || [])].includes(LAYOUT_MIME);
    const over = (e) => {
      const r = ed.canvas.scroller.getBoundingClientRect();
      return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
    };
    const dragover = (e) => { if (has(e) && over(e)) { e.preventDefault(); e.dataTransfer.dropEffect = ed.canEdit() ? 'copy' : 'none'; } };
    const drop = (e) => {
      if (!has(e)) return;
      e.preventDefault();
      const id = e.dataTransfer.getData(LAYOUT_MIME);
      const layout = this.layouts.find((l) => l.id === id);
      if (layout && over(e)) this.apply(layout, ed.canvas.eventMm(e));
    };
    root.addEventListener('dragover', dragover);
    root.addEventListener('drop', drop);
    ed.cleanups.push(() => { root.removeEventListener('dragover', dragover); root.removeEventListener('drop', drop); });
  }

  render() {
    this.groups = h('div', { class: 'layout-groups' });
    this.note = h('div', { class: 'note' });
    this.saveBtn = h('button', { type: 'button', class: 'btn primary', title: t('Save the photo frames and text boxes of this page as a layout'),
      onclick: () => this.saveDialog() }, icon('i-save'), t('Save as layout\u2026'));
    this.root = h('div', { class: 'media-browser layouts-tab' },
      h('div', { class: 'media-side' }, this.saveBtn, this.note),
      h('div', { class: 'photos-scroll' }, this.groups));
    this.refreshButtons();
    // render() builds before the drawer puts the tab in the page, so draw even though it is not connected yet.
    if (!this.loaded) this.load(); else this.draw(true);
    return this.root;
  }

  refreshButtons() {
    if (this.saveBtn) this.saveBtn.disabled = !(this.ed.started ? this.ed.canEdit() || !!this.ed.doc()?.spread : false);
  }

  async load() {
    try {
      const r = await api.libraryLayouts();
      this.layouts = r.layouts || [];
      this.error = null;
      this.unreadable = r.unreadable || [];
    } catch (e) {
      this.error = apiMessage(e);
    }
    this.loaded = true;
    this.draw();
  }

  /** The current spread changed (or its kind): show the layouts that fit. */
  onSpread() { this.refreshButtons(); this.draw(); }

  /** @param {boolean} [force] draw even when not in the page yet (see render()) */
  draw(force = false) {
    if (!this.root || (!force && !this.root.isConnected)) return;
    this.refreshButtons();
    const info = this.ed.doc()?.info;
    const kinds = kindsFor(info);
    this.groups.textContent = '';
    if (this.error) { this.groups.append(h('p', { class: 'hint pad' }, this.error)); this.note.textContent = ''; return; }
    for (const kind of kinds) {
      const list = this.layouts.filter((l) => l.kind === kind);
      if (!list.length) continue;
      this.groups.append(h('section', { class: 'layout-group', 'aria-label': KIND_LABELS[kind] },
        h('h3', null, KIND_LABELS[kind]),
        h('div', { class: 'layout-row' }, ...list.map((l) => this.tile(l)))));
    }
    const mine = this.layouts.filter((l) => !l.starter).length;
    const total = this.layouts.length;
    this.note.textContent = mine ? tn(total, '{n} layout, {mine} of yours', '{n} layouts, {mine} of yours', { mine }) : tn(total, '{n} layout', '{n} layouts');
    if (!this.groups.children.length) this.groups.append(h('p', { class: 'hint pad' }, t('No layouts for this kind of page yet.')));
  }

  tile(l) {
    const nPhotos = l.items.filter((i) => i.type === 'photo').length, nText = l.items.length - nPhotos;
    const li = h('div', {
      class: 'layout-tile', role: 'button', tabindex: '0', draggable: 'true', dataset: { id: l.id },
      title: [l.name, contentsText(nPhotos, nText, false), l.starter ? t('Starter layout') : null, t('Click to use it on this page, or drag it onto the page.')].filter(Boolean).join('\n'),
      onclick: () => this.apply(l, null),
      onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); this.apply(l, null); } },
      ondragstart: (e) => { e.dataTransfer.setData(LAYOUT_MIME, l.id); e.dataTransfer.setData('text/plain', l.name); e.dataTransfer.effectAllowed = 'copy'; },
    }, h('div', { class: 'layout-thumb' }, layoutThumb(l)), h('div', { class: 'media-name' }, l.name));
    if (!l.starter) {
      li.addEventListener('contextmenu', (e) => { e.preventDefault(); this.menu(l, e.clientX, e.clientY); });
      li.append(h('button', { type: 'button', class: 'icon-btn layout-more', title: t('Rename or delete this layout'), 'aria-label': t('More for {name}', { name: l.name }),
        onclick: (e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); this.menu(l, r.left, r.bottom); } }, icon('i-more')));
    }
    return li;
  }

  menu(l, x, y) {
    document.querySelector('.ed-popover')?.remove();
    const close = () => { pop.remove(); document.removeEventListener('mousedown', away, true); document.removeEventListener('keydown', key, true); };
    const away = (e) => { if (!pop.contains(e.target)) close(); };
    const key = (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } };
    const item = (label, ic, fn) => h('button', { type: 'button', class: 'menu-item', role: 'menuitem', onclick: () => { close(); fn(); } }, icon(ic), label);
    const pop = h('div', { class: 'ed-popover menu', role: 'menu', 'aria-label': l.name },
      item(t('Rename\u2026'), 'i-text', () => this.rename(l)), item(t('Delete\u2026'), 'i-delete', () => this.remove(l)));
    document.body.append(pop);
    const r = pop.getBoundingClientRect();
    pop.style.left = `${Math.max(4, Math.min(x, innerWidth - r.width - 4))}px`;
    pop.style.top = `${Math.max(4, Math.min(y, innerHeight - r.height - 4))}px`;
    document.addEventListener('mousedown', away, true);
    document.addEventListener('keydown', key, true);
    pop.querySelector('button')?.focus();
  }

  async rename(l) {
    await formDialog({
      title: t('Rename layout'), iconName: 'i-text', name: l.name, confirm: t('Rename'),
      submit: async ({ name }) => {
        try {
          const upd = await api.renameLayout(l.id, name);
          const i = this.layouts.findIndex((x) => x.id === l.id);
          if (i >= 0) this.layouts[i] = upd;
          this.sort();
          this.draw();
          return null;
        } catch (e) { return apiMessage(e); }
      },
    });
  }

  async remove(l) {
    const r = await ask({
      title: t('Delete \u201c{name}\u201d?', { name: l.name }), icon: 'i-delete',
      text: t('This layout will be removed from your library. Books that already use it are not changed.'),
      buttons: [{ label: t('Cancel'), value: false }, { label: t('Delete layout'), value: true, danger: true }], cancelValue: false,
    });
    if (!r.value) return;
    try {
      await api.deleteLayout(l.id);
      this.layouts = this.layouts.filter((x) => x.id !== l.id);
      this.draw();
    } catch (e) { toast(apiMessage(e), 'error'); }
  }

  sort() {
    const st = this.layouts.filter((l) => l.starter), mine = this.layouts.filter((l) => !l.starter);
    mine.sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
    this.layouts = [...mine, ...st]; // the user's own layouts first, then the starters
  }

  // ------------------------------------------------------------------ save

  /** "Save as layout…": name + what to save from the current spread. */
  async saveDialog() {
    const ed = this.ed;
    const doc = ed.doc();
    if (!doc?.spread) return;
    const areas = saveAreas(doc.info);
    const elements = ed.elements();
    const choices = areas.map((a) => {
      const l = extractLayout({ elements, info: doc.info, rect: a.rect, kind: a.kind, name: 'x' });
      const p = l.items.filter((i) => i.type === 'photo').length, nt = l.items.length - p;
      return { ...a, disabled: !l.items.length, note: l.items.length ? contentsText(p, nt, true) : t('nothing to save here') };
    });
    if (!choices.some((c) => !c.disabled)) {
      toast(t('There are no photo frames or text boxes on this page to save as a layout.'), 'info');
      return;
    }
    await formDialog({
      title: t('Save as layout'), iconName: 'i-save', name: '', choices, confirm: t('Save layout'),
      intro: t('A layout keeps the places, sizes and styles of the photo frames and text boxes. Your photos and your text are not saved.'),
      submit: async ({ name, area }) => {
        const a = areas.find((x) => x.id === area);
        const layout = extractLayout({ elements: ed.elements(), info: doc.info, rect: a.rect, kind: a.kind, name });
        if (!layout.items.length) return t('There are no photo frames or text boxes there.');
        try {
          const saved = await api.createLayout(layout);
          if (!this.loaded) await this.load(); else { this.layouts.push(saved); this.sort(); }
          this.draw();
          toast(t('Saved the layout \u201c{name}\u201d. Find it in the Layouts tab of the drawer.', { name: saved.name }), 'ok');
          return null;
        } catch (e) { return apiMessage(e); }
      },
    });
  }

  // ------------------------------------------------------------------ apply

  /**
   * Apply a layout to the current spread: one undo step.
   * @param {any} layout
   * @param {[number, number]|null} mm drop point (spread mm) or null for a click
   */
  async apply(layout, mm) {
    const ed = this.ed;
    if (!ed.canEdit()) { toast(ed.session?.editing ? t('This double page can\u2019t be changed.') : t('This book is read-only in this window.'), 'info'); return; }
    const info = ed.doc().info;
    const page = info.type === 'pages' ? (mm ? pageAt(info, mm[0]) : ed.targetPage()) : null;
    const rect = applyArea(info, layout.kind, page);
    if (!rect) {
      toast(t('A {kind} layout does not fit this kind of page.', { kind: KIND_LABELS[layout.kind].toLowerCase() }), 'info');
      return;
    }
    const res = applyLayout(layout, { elements: ed.elements(), info, rect, defaults: ed.project.book?.defaults || {} });
    if (res.hadContent) {
      const kept = res.placed;
      const r = await ask({
        title: t('Replace the empty frames and text on this page?'), icon: 'i-layout',
        text: layout.kind === 'single' && info.type === 'pages'
          ? t('The photo frames and text boxes on this page are replaced by the layout \u201c{name}\u201d.', { name: layout.name })
          : t('The photo frames and text boxes here are replaced by the layout \u201c{name}\u201d.', { name: layout.name }),
        small: [
          kept ? tn(kept, 'The photo already in a frame moves into the new frame.', 'The {n} photos already in frames move into the new frames.') : null,
          res.leftover.length ? tn(res.leftover.length, '{n} photo does not fit and stays in the Photos tab.', '{n} photos do not fit and stay in the Photos tab.') : null,
          t('Text you typed is not kept. You can undo it.'),
        ].filter(Boolean).join(' '),
        buttons: [{ label: t('Cancel'), value: false }, { label: t('Replace'), value: true, primary: true }], cancelValue: false,
      });
      if (!r.value || !ed.canEdit()) return;
    }
    // Built-in masks of the layout: store their files in the book first (docs/masks.md).
    if (!(await ensureMasks(ed, res.list.slice(-layout.items.length))) || !ed.canEdit()) return;
    if (!(await ensureOverlays(ed, res.list.slice(-layout.items.length))) || !ed.canEdit()) return;
    // Elements may have changed while the question was open: build again from the current list.
    const fresh = applyLayout(layout, { elements: ed.elements(), info: ed.doc().info, rect, defaults: ed.project.book?.defaults || {} });
    const selBefore = ed.selection.ids.slice();
    ed.replaceList(t('Apply layout \u201c{name}\u201d', { name: layout.name }), fresh.list, { selBefore, selAfter: fresh.ids });
    ed.selection.set([]);
    ed.selectionChanged();
    if (fresh.leftover.length) {
      toast(tn(fresh.leftover.length, '{n} photo was left over: the layout has fewer frames. It is still in the Photos tab.', '{n} photos were left over: the layout has fewer frames. They are still in the Photos tab.'), 'info', 9000);
    }
  }
}
