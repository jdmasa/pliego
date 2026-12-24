// The drawer's Backgrounds tab (docs/backgrounds.md): plain colours for now. A palette, the recent colours
// (per user, this browser), the colours already in this book and a custom picker with a hex field.
// Click a swatch to colour the chosen target of the current spread (the double page, one page, the whole cover
// or one cover panel), or drag it onto a page. "Apply to all pages…" and "Use as the book's default…" ask
// first. Every action is ONE undo step (backgrounds.js commands) and saves through the normal autosave.
// Extension point: background images / patterns / gradients become more sections in `this.sections()` that
// hand a Fill object to applyFill(); the commands already take any Fill.

import { h } from '../util/dom.js';
import { ask, toast } from './dialogs.js';
import { t, tn } from '../i18n.js';
import { pageAt } from './transform.js';
import {
  PALETTE, PART_LABELS, parseHex, colourFill, colourAt, partsFor, bookDefault, changesFor, backgroundCommand,
  bookDefaultCommand, recentColours, addRecent, bookColours,
} from './backgrounds.js';

export const COLOUR_MIME = 'application/x-pliego-colour';

const ROLE_PART = { 'back-cover': 'back', spine: 'spine', 'front-cover': 'front' };

/** A colour swatch button. */
function swatch(hex, title, onPick, { draggable = true, current = false } = {}) {
  return h('button', {
    type: 'button', class: 'bg-swatch' + (current ? ' current' : ''), title: `${title ? `${title} ` : ''}${hex}`,
    'aria-label': `${title || t('Colour')} ${hex}`, dataset: { hex }, draggable: draggable ? 'true' : null,
    style: `--sw:${hex}`,
    onclick: () => onPick(hex),
    ondragstart: draggable ? (e) => { e.dataTransfer.setData(COLOUR_MIME, hex); e.dataTransfer.setData('text/plain', hex); e.dataTransfer.effectAllowed = 'copy'; } : null,
  });
}

/** Custom colour: a colour input and a hex field with validation. `onPick(hex)` on Apply / Enter. */
export function customPicker(value, onPick) {
  const start = parseHex(value) || '#ffffff';
  const err = h('div', { class: 'form-error bg-hex-error', role: 'alert', hidden: true });
  const hex = h('input', {
    type: 'text', class: 'text-input bg-hex', value: start, maxlength: '9', spellcheck: 'false', autocomplete: 'off',
    'aria-label': t('Hex colour'), placeholder: '#rrggbb',
    oninput: () => { const c = parseHex(hex.value); err.hidden = !!c || !hex.value.trim(); err.textContent = t('Type a colour like #f4e9d8 or #fff.'); if (c) wheel.value = c; },
    onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); go(); } },
  });
  const wheel = h('input', { type: 'color', class: 'bg-wheel', value: start, 'aria-label': t('Pick a colour'), title: t('Pick any colour'),
    oninput: () => { hex.value = wheel.value; err.hidden = true; } });
  const go = () => {
    const c = parseHex(hex.value);
    if (!c) { err.textContent = t('Type a colour like #f4e9d8 or #fff.'); err.hidden = false; hex.focus(); return; }
    hex.value = c;
    onPick(c);
  };
  const btn = h('button', { type: 'button', class: 'btn', onclick: go }, t('Apply'));
  return h('div', { class: 'bg-custom' }, h('div', { class: 'bg-custom-row' }, wheel, hex, btn), err);
}

export class BackgroundsTab {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.root = null;
    this.target = 'whole';
    this.bindDrop();
    this.unsub = ed.store.onChange((ev) => { if (ev.file === ed.sid || ev.file === 'book') this.drawSoon(); });
    ed.cleanups.push(() => this.unsub());
  }

  get store() { return this.ed.store; }

  /** Drop of a colour swatch on a page of the canvas. */
  bindDrop() {
    const ed = this.ed;
    const root = ed.viewer.shell;
    const has = (e) => [...(e.dataTransfer?.types || [])].includes(COLOUR_MIME);
    const over = (e) => {
      const r = ed.canvas.scroller.getBoundingClientRect();
      return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
    };
    const dragover = (e) => { if (has(e) && over(e)) { e.preventDefault(); e.dataTransfer.dropEffect = ed.canEdit() ? 'copy' : 'none'; } };
    const drop = (e) => {
      if (!has(e) || !over(e)) return;
      e.preventDefault();
      const hex = parseHex(e.dataTransfer.getData(COLOUR_MIME));
      if (hex) this.applyColour(hex, this.partAt(ed.canvas.eventMm(e)));
    };
    root.addEventListener('dragover', dragover);
    root.addEventListener('drop', drop);
    ed.cleanups.push(() => { root.removeEventListener('dragover', dragover); root.removeEventListener('drop', drop); });
  }

  /** The background part under a point (spread mm): a page or a cover panel, else 'whole'. */
  partAt(mm) {
    const info = this.ed.doc()?.info;
    const parts = partsFor(info, this.ed.project);
    if (!info || !parts.length || !mm) return 'whole';
    const page = pageAt(info, mm[0]);
    if (info.type === 'pages') return info.pages.indexOf(page) === 1 ? 'right' : 'left';
    return ROLE_PART[page?.role] || 'whole';
  }

  /** Targets offered for the current spread. */
  targets() {
    const info = this.ed.doc()?.info;
    const parts = partsFor(info, this.ed.project);
    const whole = info?.type === 'cover' ? t('Whole cover') : info?.type === 'pages' && (info.pages || []).length === 2 ? t('Double page') : t('This page');
    return [{ id: 'whole', label: whole }, ...parts.map((p) => ({ id: p, label: PART_LABELS[p] }))];
  }

  render() {
    this.side = h('div', { class: 'media-side bg-side' });
    this.main = h('div', { class: 'bg-sections' });
    this.root = h('div', { class: 'media-browser backgrounds-tab' }, this.side, h('div', { class: 'photos-scroll' }, this.main));
    this.draw(true);
    return this.root;
  }

  onSpread() {
    if (!this.targets().some((x) => x.id === this.target)) this.target = 'whole';
    this.draw();
  }

  drawSoon() {
    if (this.raf) return;
    this.raf = requestAnimationFrame(() => { this.raf = 0; this.draw(); });
  }

  /** @param {boolean} [force] draw even when not in the page yet (render() builds before the drawer appends) */
  draw(force = false) {
    if (!this.root || (!force && !this.root.isConnected)) return;
    const ed = this.ed;
    const doc = ed.doc();
    const canEdit = ed.canEdit();
    const targets = this.targets();
    if (!targets.some((x) => x.id === this.target)) this.target = 'whole';
    const defHex = bookDefault(ed.project);
    const parts = partsFor(doc?.info, ed.project);
    const cur = doc?.spread ? colourAt(doc.spread.background, this.target, parts, defHex) : null;
    const curLabel = targets.find((x) => x.id === this.target)?.label || '';

    // ---- side: current colour, target, actions
    const seg = targets.length > 1 ? h('div', { class: 'bg-targets', role: 'radiogroup', 'aria-label': t('Apply to') },
      ...targets.map((x) => h('label', { class: 'seg' + (x.id === this.target ? ' on' : '') },
        h('input', { type: 'radio', name: 'bg-target', value: x.id, checked: x.id === this.target, onchange: () => { this.target = x.id; this.draw(); } }), x.label))) : null;
    this.side.replaceChildren(
      h('div', { class: 'bg-current' },
        h('span', { class: 'bg-chip', style: cur ? `--sw:${cur}` : null, 'data-mixed': cur ? null : '1' }),
        h('div', null, h('div', { class: 'bg-current-label' }, curLabel), h('div', { class: 'note' }, cur || (doc?.spread ? t('mixed or not a colour') : '\u2013')))),
      seg,
      h('button', { type: 'button', class: 'btn', disabled: !canEdit, title: t('Use the current colour on every page of the book'), onclick: () => this.applyAllDialog(cur) }, t('Apply to all pages\u2026')),
      h('button', { type: 'button', class: 'btn', disabled: !(ed.session?.editing), title: t('Pages without a colour of their own, and new pages, use the book\u2019s default'), onclick: () => this.bookDefaultDialog(cur) }, t('Use as book default\u2026')),
      h('div', { class: 'note' }, t('Book default: {colour}', { colour: defHex })));

    // ---- main: recent, in this book, palette, custom
    const pick = (hex) => this.applyColour(hex, this.target);
    const row = (title, list, extra = null) => h('section', { class: 'bg-group', 'aria-label': title },
      h('h3', null, title), h('div', { class: 'bg-row' }, ...list.map(([hex, name]) => swatch(hex, name, pick, { current: hex === cur }))), extra);
    const recent = recentColours();
    const inBook = bookColours(this.store).slice(0, 12);
    this.main.replaceChildren(
      h('div', { class: 'bg-col' },
        row(t('Recent'), recent.map((c) => [c, t('Recent')])),
        recent.length ? null : h('p', { class: 'hint small' }, t('Colours you use appear here.')),
        inBook.length ? row(t('In this book'), inBook.map((c) => [c, t('In this book')])) : null),
      h('div', { class: 'bg-col' }, ...PALETTE.map((g) => row(g.group, g.colours.map(([n, c]) => [c, n])))),
      h('div', { class: 'bg-col' }, h('section', { class: 'bg-group', 'aria-label': t('Custom colour') },
        h('h3', null, t('Custom colour')), customPicker(cur || defHex, pick),
        h('p', { class: 'hint small' }, t('Click a colour to use it on the chosen part, or drag it onto a page.')))));
  }

  // ------------------------------------------------------------------ actions

  guard() {
    const ed = this.ed;
    if (ed.canEdit()) return true;
    toast(ed.session?.editing ? t('This double page can\u2019t be changed.') : t('This book is read-only in this window.'), 'info');
    return false;
  }

  /** Colour `target` of the current spread: one undo step. */
  applyColour(hex, target = 'whole') { return this.applyFill(colourFill(hex), target, hex); }

  /** Put a Fill on the current spread (colours now; images / patterns later). */
  applyFill(fill, target = 'whole', hex = null) {
    if (!this.guard()) return null;
    const ed = this.ed;
    const changes = changesFor(this.store, [ed.sid], target, fill);
    if (hex) addRecent(hex);
    if (!changes.length) { this.draw(); return null; }
    const label = target === 'whole' ? (ed.doc().info.type === 'cover' ? t('Background colour (cover)') : t('Background colour (page)'))
      : t('Background colour ({part})', { part: PART_LABELS[target].toLowerCase() });
    const cmd = backgroundCommand({ label, changes, sid: ed.sid });
    ed.history.push(cmd, { applied: false });
    return cmd;
  }

  /** "Apply to all pages…": asks, states whether the cover is included. */
  async applyAllDialog(hex) {
    const ed = this.ed;
    if (!this.guard()) return;
    let colour = parseHex(hex);
    if (!colour) { toast(t('Choose a colour first: the current part is not a plain colour.'), 'info'); return; }
    const hasCover = this.store.order().some((sid) => this.store.doc(sid)?.info?.type === 'cover');
    const r = await ask({
      title: t('Use {colour} on every page?', { colour }), icon: 'i-background',
      text: hasCover ? t('Every double page and single page gets this background colour. The cover is not included unless you tick the box below.')
        : t('Every double page and single page gets this background colour.'),
      small: t('Photos, text and other items do not change. You can undo it in one step.'),
      checkbox: hasCover ? t('Include the cover') : undefined,
      buttons: [{ label: t('Cancel'), value: false }, { label: t('Apply to all pages'), value: true, primary: true }], cancelValue: false,
    });
    if (!r.value) return;
    const res = this.applyAll(colour, { cover: !!r.checked });
    if (res.skipped) toast(tn(res.skipped, '{n} double page could not be changed (the file has a mistake or is not saved).', '{n} double pages could not be changed (the file has a mistake or is not saved).'), 'info');
  }

  /** Apply a colour to every spread (cover only when asked): one undo step. */
  applyAll(hex, { cover = false } = {}) {
    const ed = this.ed;
    const store = this.store;
    const sids = [];
    let skipped = 0;
    for (const sid of store.order()) {
      const info = store.doc(sid)?.info;
      if (!cover && info?.type === 'cover') continue;
      if (!store.editable(sid) || ed.saver?.st(sid).blocked) { skipped++; continue; }
      sids.push(sid);
    }
    const changes = changesFor(store, sids, 'whole', colourFill(hex));
    addRecent(hex);
    if (changes.length) {
      ed.history.push(backgroundCommand({ label: cover ? t('Background colour (all pages and cover)') : t('Background colour (all pages)'), changes, sid: ed.sid }), { applied: false });
    }
    this.draw();
    return { changed: changes.length, skipped };
  }

  /** "Use as book default…": explains which pages follow the default. */
  async bookDefaultDialog(hex) {
    const ed = this.ed;
    if (!ed.session?.editing) return;
    const colour = parseHex(hex);
    if (!colour) { toast(t('Choose a colour first: the current part is not a plain colour.'), 'info'); return; }
    if (colour === bookDefault(ed.project)) { toast(t('{colour} is already the book\u2019s default background colour.', { colour }), 'info'); return; }
    const preview = bookDefaultCommand(this.store, colour);
    const n = preview.following.length;
    const r = await ask({
      title: t('Make {colour} the book\u2019s default background?', { colour }), icon: 'i-background',
      text: n ? tn(n, 'New pages get this colour. Pages without a colour of their own follow the default, so {n} part of the book that shows the current default ({old}) changes too. Pages with their own colour keep it.',
        'New pages get this colour. Pages without a colour of their own follow the default, so {n} parts of the book that show the current default ({old}) change too. Pages with their own colour keep it.', { old: bookDefault(ed.project) })
        : t('New pages get this colour. Pages without a colour of their own follow the default, so no page changes now. Pages with their own colour keep it.'),
      small: t('Only the book settings file is saved. You can undo it in one step.'),
      buttons: [{ label: t('Cancel'), value: false }, { label: t('Use as default'), value: true, primary: true }], cancelValue: false,
    });
    if (!r.value || !ed.session?.editing) return;
    addRecent(colour);
    ed.history.push(bookDefaultCommand(this.store, colour), { applied: false });
    this.draw();
  }
}

/**
 * The colour popover of the Properties panel (nothing selected): recent colours, the palette and the custom
 * picker. `onPick(hex)` is called with the chosen colour.
 */
export function openColourPopover(anchor, value, onPick) {
  document.querySelector('.ed-popover')?.remove();
  const close = () => { pop.remove(); document.removeEventListener('mousedown', away, true); document.removeEventListener('keydown', key, true); };
  const away = (e) => { if (!pop.contains(e.target) && e.target !== anchor) close(); };
  const key = (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } else if (pop.contains(e.target)) e.stopPropagation(); };
  const pick = (hex) => { close(); onPick(hex); };
  const recent = recentColours();
  const pop = h('div', { class: 'ed-popover bg-popover', role: 'dialog', 'aria-label': t('Background colour') },
    recent.length ? h('div', { class: 'bg-group' }, h('h3', null, t('Recent')), h('div', { class: 'bg-row' }, ...recent.map((c) => swatch(c, t('Recent'), pick, { draggable: false, current: c === value })))) : null,
    h('div', { class: 'bg-group' }, h('h3', null, t('Palette')), h('div', { class: 'bg-row wrap' },
      ...PALETTE.flatMap((g) => g.colours.map(([n, c]) => swatch(c, n, pick, { draggable: false, current: c === value }))))),
    h('div', { class: 'bg-group' }, h('h3', null, t('Custom colour')), customPicker(value, pick)));
  document.body.append(pop);
  const r = anchor.getBoundingClientRect(), pr = pop.getBoundingClientRect();
  pop.style.left = `${Math.max(4, Math.min(r.right - pr.width, innerWidth - pr.width - 4))}px`;
  pop.style.top = `${Math.max(4, Math.min(r.bottom + 4, innerHeight - pr.height - 4))}px`;
  document.addEventListener('mousedown', away, true);
  document.addEventListener('keydown', key, true);
  pop.querySelector('.bg-swatch')?.focus();
  return pop;
}
