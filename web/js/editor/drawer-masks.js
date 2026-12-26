// The drawer's Masks tab (docs/masks.md): Pliego's built-in mask shapes for photo frames. Click a mask to put it
// on the selected photo frame(s), or drag it onto a frame; "No mask" takes it off. Each action is ONE undo step.
// Before the change is made, the mask file the frame needs (assets/masks/pliego-<id>-<W>x<H>.png, drawn here at
// the frame's aspect) is stored in the book through POST …/masks; the server reuses a file that is already
// there. Also: the Properties panel's mask row (maskSection) and ensureMasks() for layouts.

import { h, icon } from '../util/dom.js';
import { toast } from './dialogs.js';
import { t } from '../i18n.js';
import { editApi } from './edit-api.js';
import { hitList } from './selection.js';
import {
  MASKS, MASK_MIME, maskPreview, maskBlob, maskable, maskChange, neededMasks, builtinOf, maskLabel, maskInfo, maskSize, GROUP_LABELS,
} from './masks.js';
import { diffChange } from './commands.js';
import { reshaped, needsReshape } from './reshape.js';
import { FRAMES, FRAME_MIME, frameInfo, framePreview, frameBlob, frameable, frameChange, neededOverlays, builtinFrameOf, captionFor } from './overlays.js';

const BORDER_MSG = t('A frame with a mask has no border: the border is hidden while the mask is on (remove the mask to see it again).');

/**
 * Make sure the built-in mask files `elements` refer to exist in the book (uploads the missing ones).
 * Resolves to true when all are there; shows a message and resolves false otherwise.
 */
export async function ensureMasks(ed, elements) {
  const need = neededMasks(elements);
  if (!need.length) return true;
  ed._maskFiles = ed._maskFiles || new Map();
  try {
    await Promise.all(need.map((m) => {
      const key = `${ed.pid}\n${m.name}`;
      let p = ed._maskFiles.get(key);
      if (!p) {
        p = maskBlob(m.id, m.W, m.H).then((blob) => editApi.storeMask(ed.pid, m.name, blob));
        p.catch(() => ed._maskFiles.delete(key));
        ed._maskFiles.set(key, p);
      }
      return p;
    }));
    return true;
  } catch (e) {
    toast(t('The mask could not be added to the book: {error}', { error: e?.message || e }), 'error');
    return false;
  }
}

/**
 * Put built-in mask `id` (null = remove) on the photo frames `ids` of the current spread: one undo step.
 * Resolves to the command or null.
 */
export async function applyMask(ed, id, ids) {
  if (!ed.canEdit()) { toast(ed.session?.editing ? t('This double page can\u2019t be changed.') : t('This book is read-only in this window.'), 'info'); return null; }
  const frames = ids.map((x) => ed.element(x)).filter(maskable);
  if (!frames.length) {
    toast(ids.length ? t('Masks go on photo frames. Select a photo frame first.') : t('Select a photo frame first, or drag the mask onto one.'), 'info');
    return null;
  }
  const preview = maskChange(ed.sid, ed.elements(), frames.map((e) => e.id), id);
  if (!preview.cmd) return null;
  if (id && !(await ensureMasks(ed, preview.changed))) return null;
  const want = new Map(preview.changed.map((e) => [e.id, e]));
  const label = id ? t('Mask: {name}', { name: maskInfo(id)?.label || id }) : t('Remove mask');
  // editElements: baked frames ask first and become live; the frame list is read again (it may have changed).
  const cmd = await ed.editElements(label, [...want.keys()], (el) => maskChange(ed.sid, [el], [el.id], id).list[0]);
  if (cmd && preview.borders) toast(BORDER_MSG, 'info', 9000);
  return cmd;
}

/** Make sure the built-in frame files (polaroid overlays) `elements` refer to exist in the book. */
export async function ensureOverlays(ed, elements) {
  const need = neededOverlays(elements);
  if (!need.length) return true;
  ed._overlayFiles = ed._overlayFiles || new Map();
  try {
    await Promise.all(need.map((m) => {
      const key = `${ed.pid}\n${m.name}`;
      let p = ed._overlayFiles.get(key);
      if (!p) {
        p = frameBlob(m.id, m.W, m.H).then((blob) => editApi.storeOverlay(ed.pid, m.name, blob));
        p.catch(() => ed._overlayFiles.delete(key));
        ed._overlayFiles.set(key, p);
      }
      return p;
    }));
    return true;
  } catch (e) {
    toast(t('The frame could not be added to the book: {error}', { error: e?.message || e }), 'error');
    return false;
  }
}

/**
 * After a commit that resized photo frames: redraw their built-in masks and frames for the new shape. The files are
 * stored first (until then the old file is shown stretched); the change then joins the resize's undo step when that
 * is still the last step, otherwise it becomes its own.
 */
export async function refreshShapes(ed, cmd) {
  const ids = needsReshape(cmd);
  if (!ids.length || ed.sid !== cmd.sid) return;
  const sid = cmd.sid;
  const fresh = ids.map((id) => ed.element(id)).filter(Boolean).map(reshaped);
  if (!(await ensureMasks(ed, fresh)) || !(await ensureOverlays(ed, fresh))) return;
  if (ed.sid !== sid || !ed.canEdit()) return;
  const prev = ed.elements().slice();
  let any = false;
  for (const id of ids) {
    const cur = ed.element(id);
    const n = reshaped(cur);
    if (cur && n !== cur) { ed.store.putLive(sid, n); any = true; }
  }
  if (!any) return;
  const rc = diffChange(sid, cmd.label, prev, ed.elements().slice(), { selBefore: cmd.selAfter, selAfter: cmd.selAfter });
  if (!rc) return;
  const top = ed.history.undoStack[ed.history.undoStack.length - 1];
  if (top === cmd && cmd.absorb(rc)) ed.store.changed(sid, [...rc.after.els.keys()]);
  else { ed.history.push(rc); ed.store.changed(sid, [...rc.after.els.keys()]); }
}

/** Put built-in frame `id` (null = remove) on the photo frames `ids` of the current spread: one undo step. */
export async function applyFrame(ed, id, ids) {
  if (!ed.canEdit()) { toast(ed.session?.editing ? t('This double page can\u2019t be changed.') : t('This book is read-only in this window.'), 'info'); return null; }
  const frames = ids.map((x) => ed.element(x)).filter(frameable);
  if (!frames.length) {
    toast(ids.length ? t('Frames go on photo frames. Select a photo frame first.') : t('Select a photo frame first, or drag the frame onto one.'), 'info');
    return null;
  }
  const preview = frameChange(ed.sid, ed.elements(), frames.map((e) => e.id), id);
  if (!preview.cmd) return null;
  if (id && !(await ensureOverlays(ed, preview.changed))) return null;
  const label = id ? t('Frame: {name}', { name: frameInfo(id)?.label || id }) : t('Remove frame');
  return ed.editElements(label, preview.changed.map((e) => e.id), (el) => frameChange(ed.sid, [el], [el.id], id).list[0]);
}

export class MasksTab {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.root = null;
    this.bindDrop();
    this.unsub = ed.store.onChange((ev) => { if (ev.file === ed.sid) this.drawSoon(); });
    ed.cleanups.push(() => this.unsub());
    const sel = ed.selection;
    const prev = sel.onChange;
    sel.onChange = () => { prev.call(sel); this.drawSoon(); };
  }

  /** Drop of a mask tile on a photo frame of the canvas. */
  bindDrop() {
    const ed = this.ed;
    const root = ed.viewer.shell;
    const has = (e) => [...(e.dataTransfer?.types || [])].some((x) => x === MASK_MIME || x === FRAME_MIME);
    const target = (e) => {
      const r = ed.canvas.scroller.getBoundingClientRect();
      if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) return null;
      const mm = ed.canvas.eventMm(e);
      if (!mm) return null;
      return hitList(ed.elements().filter((x) => !x.hidden), mm[0], mm[1]).find(maskable) || null;
    };
    const dragover = (e) => {
      if (!has(e)) return;
      const t = target(e);
      if (!t) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = ed.canEdit() ? 'copy' : 'none';
    };
    const drop = (e) => {
      if (!has(e)) return;
      const t = target(e);
      if (!t) return;
      e.preventDefault();
      const fid = e.dataTransfer.getData(FRAME_MIME);
      if (fid) {
        if (!frameInfo(fid) && fid !== 'none') return;
        ed.selection.set([t.id]);
        ed.selectionChanged();
        applyFrame(ed, fid === 'none' ? null : fid, [t.id]);
        return;
      }
      const id = e.dataTransfer.getData(MASK_MIME);
      if (!maskInfo(id) && id !== 'none') return;
      ed.selection.set([t.id]);
      ed.selectionChanged();
      applyMask(ed, id === 'none' ? null : id, [t.id]);
    };
    root.addEventListener('dragover', dragover);
    root.addEventListener('drop', drop);
    ed.cleanups.push(() => { root.removeEventListener('dragover', dragover); root.removeEventListener('drop', drop); });
  }

  render() {
    this.side = h('div', { class: 'media-side mask-side' });
    this.main = h('div', { class: 'mask-sections' });
    this.root = h('div', { class: 'media-browser masks-tab' }, this.side, h('div', { class: 'photos-scroll' }, this.main));
    this.draw(true);
    return this.root;
  }

  onSpread() { this.draw(); }

  drawSoon() {
    if (this.raf || !this.root?.isConnected) return;
    this.raf = requestAnimationFrame(() => { this.raf = 0; this.draw(); });
  }

  /** The aspect (w / h) previews are drawn at: the selected frame's, else 4:3. */
  aspect() {
    const el = this.ed.selected().find(maskable);
    return el ? el.w / el.h : 4 / 3;
  }

  /** @param {boolean} [force] */
  draw(force = false) {
    if (!this.root || (!force && !this.root.isConnected)) return;
    const ed = this.ed;
    const frames = ed.selected().filter(maskable);
    const current = new Set(frames.map((e) => (e.mask ? builtinOf(e.mask) || 'file' : 'none')));
    const cur = current.size === 1 ? [...current][0] : null;
    const canEdit = ed.canEdit();
    const ids = () => ed.selected().filter(maskable).map((e) => e.id);
    const a = this.aspect();
    const [pw, ph] = a >= 1 ? [54, Math.max(20, Math.round(54 / a))] : [Math.max(20, Math.round(54 * a)), 54];
    const tile = (id, label, preview) => h('button', {
      type: 'button', class: 'mask-tile' + (cur === id ? ' current' : ''), title: label, 'aria-label': label,
      'aria-pressed': String(cur === id), dataset: { mask: id }, draggable: 'true', disabled: !canEdit,
      onclick: () => applyMask(ed, id === 'none' ? null : id, ids()),
      ondragstart: (e) => { e.dataTransfer.setData(MASK_MIME, id); e.dataTransfer.effectAllowed = 'copy'; },
    }, h('span', { class: 'mask-prev' }, preview), h('span', { class: 'mask-name' }, label));

    const groups = new Map();
    for (const m of MASKS) {
      if (!groups.has(m.group)) groups.set(m.group, []);
      const c = maskPreview(m.id, pw * 2, ph * 2);
      /** @type {any} */ (c).style.width = `${pw}px`;
      /** @type {any} */ (c).style.height = `${ph}px`;
      groups.get(m.group).push(tile(m.id, m.label, c));
    }
    const fileMask = frames.length === 1 && frames[0].mask && !builtinOf(frames[0].mask) ? frames[0].mask : null;
    this.side.replaceChildren(
      h('div', { class: 'mask-current' },
        h('div', { class: 'bg-current-label' }, frames.length ? (frames.length === 1 ? t('Selected frame') : t('{n} frames', { n: frames.length })) : t('No photo frame selected')),
        h('div', { class: 'note' }, frames.length
          ? (cur === 'none' ? t('No mask') : cur === 'file' ? t('Mask from the book: {name}', { name: maskLabel(fileMask || '') }) : cur ? maskInfo(cur)?.label : t('Different masks'))
          : t('Click a mask after selecting a photo frame, or drag a mask onto a frame.'))),
      tile('none', t('No mask'), h('span', { class: 'mask-none' }, icon('i-close'))),
      h('p', { class: 'hint small' }, t('The photo can still be moved and zoomed inside the shape (double-click the frame, or Alt+drag).')));
    // Frames (polaroid overlays, docs/masks.md): drawn over the photo, so they combine with a mask.
    const curFrames = new Set(frames.map((e) => (e.overlay ? builtinFrameOf(e.overlay) || 'file' : 'none')));
    const curFrame = curFrames.size === 1 ? [...curFrames][0] : null;
    const frameTile = (id, label, preview) => h('button', {
      type: 'button', class: 'mask-tile frame-tile' + (curFrame === id ? ' current' : ''), title: label, 'aria-label': label,
      'aria-pressed': String(curFrame === id), dataset: { frame: id }, draggable: 'true', disabled: !canEdit,
      onclick: () => applyFrame(ed, id === 'none' ? null : id, ids()),
      ondragstart: (e) => { e.dataTransfer.setData(FRAME_MIME, id); e.dataTransfer.effectAllowed = 'copy'; },
    }, h('span', { class: 'mask-prev' }, preview), h('span', { class: 'mask-name' }, label));
    const frameTiles = FRAMES.map((f) => {
      const c = framePreview(f.id, pw * 2, ph * 2);
      /** @type {any} */ (c).style.width = `${pw}px`;
      /** @type {any} */ (c).style.height = `${ph}px`;
      return frameTile(f.id, f.label, c);
    });
    this.main.replaceChildren(
      h('section', { class: 'mask-group frame-group', 'aria-label': t('Frames') },
        h('h3', null, t('Frames')),
        h('div', { class: 'mask-row' }, frameTile('none', t('No frame'), h('span', { class: 'mask-none' }, icon('i-close'))), ...frameTiles)),
      ...[...groups].map(([g, tiles]) => h('section', { class: 'mask-group', 'aria-label': GROUP_LABELS[g] || g },
        h('h3', null, GROUP_LABELS[g] || g), h('div', { class: 'mask-row' }, ...tiles))));
  }
}

/**
 * The mask row of the Properties panel for one photo frame: the current mask, "Change…" (opens the Masks tab)
 * and "Remove". A border that the mask hides gets a note (problem code border_with_mask).
 */
export function maskSection(ed, el, disabled) {
  if (!maskable(el)) return null;
  const id = builtinOf(el.mask);
  const prev = h('span', { class: 'mask-chip' });
  if (id) {
    const [W, H] = maskSize(el.w, el.h);
    const s = 28 / Math.max(W, H);
    const c = maskPreview(id, Math.round(W * s * 2), Math.round(H * s * 2));
    /** @type {any} */ (c).style.width = `${Math.round(W * s)}px`;
    prev.append(/** @type {any} */ (c));
  } else if (el.mask) prev.append(icon('i-mask'));
  const name = el.mask ? (el.mask_invert ? t('{name} (inverted)', { name: maskLabel(el.mask) }) : maskLabel(el.mask)) : t('None');
  const open = () => { ed.viewer.drawer?.setOpen?.(true); ed.viewer.drawer?.select?.('masks'); };
  return h('section', { class: 'insp-section mask-section' },
    h('h3', null, t('Mask')),
    h('div', { class: 'field-row' }, prev, h('span', { class: 'mask-label', title: el.mask || '' }, name),
      h('button', { type: 'button', class: 'btn small', disabled, onclick: open, title: t('Choose a mask in the Masks tab') }, t('Change\u2026')),
      el.mask ? h('button', { type: 'button', class: 'btn small', disabled, onclick: () => applyMask(ed, null, [el.id]) }, t('Remove')) : null),
    el.mask && el.border && el.border.width > 0 ? h('div', { class: 'note warn' }, BORDER_MSG) : null);
}

/** Fonts offered for captions (the book's own text font is the default). Handwriting-like ones first. */
const CAPTION_FONTS = ['Ink Free', 'Segoe Print', 'Segoe Script', 'Comic Sans MS', 'Georgia', 'Arial', 'Courier New', 'Times New Roman'];

/**
 * The caption row of the Properties panel (docs/masks.md, "Captions"): shown for a photo with a polaroid frame
 * (or any caption). The caption belongs to the photo, so it moves, rotates and resizes with it. Each change is one
 * undo step.
 */
export function captionSection(ed, el, disabled) {
  if (!frameable(el) || (!el.caption && !builtinFrameOf(el.overlay))) return null;
  const c = el.caption || captionFor(builtinFrameOf(el.overlay) || 'polaroid', el);
  const set = (label, patch) => ed.editElements(label, [el.id], (x) => ({ ...x, caption: { ...(x.caption || c), ...patch } }));
  const text = h('textarea', {
    class: 'text-input caption-text', rows: '2', maxlength: '500', disabled, placeholder: t('Write a caption…'),
    'aria-label': t('Caption text'),
    onchange: (e) => set(t('Caption text'), { text: e.target.value.replace(/\r/g, '') }),
    onkeydown: (e) => { e.stopPropagation(); if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) e.target.blur(); },
  });
  text.value = c.text || '';
  const listId = `caption-fonts-${el.id}`;
  const font = h('input', {
    class: 'text-input', type: 'text', list: listId, disabled, value: c.font || '', placeholder: t('Book font'),
    'aria-label': t('Caption font'), title: t('Caption font'),
    onchange: (e) => set(t('Caption font'), { font: e.target.value.trim() }),
    onkeydown: (e) => e.stopPropagation(),
  });
  const size = h('input', {
    class: 'text-input num', type: 'number', min: '4', max: '200', step: '1', disabled, value: String(c.size || 10),
    'aria-label': t('Caption size in points'), title: t('Caption size in points'),
    onchange: (e) => { const v = Math.max(4, Math.min(200, Math.round(+e.target.value || 10))); set(t('Caption size'), { size: v }); },
    onkeydown: (e) => e.stopPropagation(),
  });
  const colour = h('input', {
    type: 'color', disabled, value: String(c.color || '#333333ff').slice(0, 7), 'aria-label': t('Caption colour'), title: t('Caption colour'),
    onchange: (e) => set(t('Caption colour'), { color: `${e.target.value}ff` }),
  });
  const alignBtn = (a, label) => h('button', {
    type: 'button', class: 'icon-btn' + ((c.align || 'center') === a ? ' active' : ''), disabled, title: label, 'aria-label': label,
    'aria-pressed': String((c.align || 'center') === a), onclick: () => set(t('Caption alignment'), { align: a }),
  }, icon(`i-align-${a}`));
  return h('section', { class: 'insp-section caption-section' },
    h('h3', null, t('Caption')),
    text,
    h('datalist', { id: listId }, ...CAPTION_FONTS.map((f) => h('option', { value: f }))),
    h('div', { class: 'field-row' }, font, size, h('span', { class: 'unit' }, 'pt'), colour),
    h('div', { class: 'field-row' }, alignBtn('left', t('Align left')), alignBtn('center', t('Centre')), alignBtn('right', t('Align right'))),
    h('p', { class: 'hint small' }, t('The caption is part of the photo: it moves, turns and prints with it.')));
}
