// Properties panel. renderProperties(editor) is the editable panel of M3a (editor.md §11.11): position and
// size in cm, rotation, opacity, lock, the photo frame tools and the whole-box text style; every field is
// disabled when this window can't edit. renderInspector() is the read-only list used when the server does not
// allow editing at all.

import { h, icon } from '../util/dom.js';
import { effectiveDpi } from '../model/crop.js';
import { mediaIndex } from '../render/images.js';
import { api } from '../api.js';
import { cmToMm, fmtCm, fmtNum as fmtN, parseNum, normAngle, round, r3 } from '../editor/units.js';
import { moveBy, clampFocus, roundEl } from '../editor/transform.js';
import { renderPhotoSection } from '../editor/frame-tools.js';
import { renderAdjustRows } from '../editor/photo-dialog.js';
import { MIXED, commonStyle, commonAlign, setTextStyle, setTextAlign, normHex, hex6, showHex } from '../editor/text-style.js';
import { partsFor, bookDefault, colourAt, PART_LABELS } from '../editor/backgrounds.js';
import { openColourPopover } from '../editor/drawer-backgrounds.js';
import { maskSection, captionSection } from '../editor/drawer-masks.js';
import { t, tn, num } from '../i18n.js';

const TYPE_NAMES = { photo: t('Photo frame'), image: t('Image / clipart'), text: t('Text box'), shape: t('Shape') };

/**
 * @param {any} project
 * @param {any} doc spread response
 * @param {any|null} el
 */
export function renderInspector(project, doc, el) {
  if (!el) {
    const n = doc?.spread?.elements?.length ?? 0;
    return h('div', { class: 'inspector empty' },
      h('p', { class: 'hint' }, t('Click an element on the canvas to see its properties.')),
      doc ? h('dl', { class: 'props' },
        row(t('Spread'), `${doc.info.label} (${doc.id})`),
        row(t('Trim'), `${fmt(doc.info.trim[0])} × ${fmt(doc.info.trim[1])} mm`),
        row(t('Bleed'), `${fmt(doc.info.bleed)} mm`),
        row(t('Book size in px'), doc.info.export_px ? `${doc.info.export_px[0]} × ${doc.info.export_px[1]} px` : '–'),
        row(t('Elements'), String(n)),
        doc.spread?.background ? row(t('Background'), bgText(doc.spread.background)) : null,
      ) : null);
  }
  const typeName = TYPE_NAMES[el.type] || (String(el.type).startsWith('x-') ? t('Extension ({type})', { type: el.type }) : el.type);
  const rows = [
    row(t('Type'), typeName),
    row(t('Id'), el.id + (el.name ? ` · ${el.name}` : '')),
    el._line ? row(t('Source'), `${doc.info.file}:${el._line}`) : null,
  ];
  if (typeof el.x === 'number') {
    rows.push(row(t('Position'), (el.on ? t('{x}, {y} mm (on {panel})', { x: fmt(el.x), y: fmt(el.y), panel: PANEL_NAMES[el.on] || el.on }) : t('{x}, {y} mm', { x: fmt(el.x), y: fmt(el.y) }))));
    rows.push(row(t('Size'), `${fmt(el.w)} × ${fmt(el.h)} mm`));
    rows.push(row(t('Rotation'), `${fmt(el.rotation || 0)}°`));
    rows.push(row(t('Opacity'), `${Math.round((el.opacity ?? 1) * 100)} %`));
  }
  const flags = [el.locked && t('locked'), el.hidden && t('hidden'), el.render === 'baked' && t('baked render')].filter(Boolean);
  if (flags.length) rows.push(row(t('Flags'), flags.join(', ')));

  let preview = null;
  if (el.type === 'photo' || el.type === 'image') {
    const media = el.src ? mediaIndex(project).get(el.src) : null;
    rows.push(row(t('Picture'), el.src || t('empty slot')));
    if (media) {
      rows.push(row(t('Pixels'), `${media.width} × ${media.height} (${media.format}${media.icc ? ', ICC' : ''}${media.alpha ? ', alpha' : ''})`));
      if (el.type === 'photo') {
        const dpi = effectiveDpi(el, media);
        if (dpi) {
          const cls = dpi < 150 ? 'bad' : dpi < 200 ? 'warn' : 'ok';
          rows.push(row(t('Resolution'), h('span', { class: `dpi ${cls}` }, `${Math.round(dpi)} dpi`),
            dpi < 150 ? t('Below 150 dpi this photo will look soft in print.') : dpi < 200 ? t('Below 200 dpi; acceptable for small prints.') : null));
        }
      }
    }
    rows.push(row(t('Crop'), t('{fit}, zoom {zoom}, focus {focus}', { fit: el.fit, zoom: fmtNum(el.zoom), focus: (el.focus || [0.5, 0.5]).map(fmtNum).join(' / ') })));
    if (el.turn || el.flip) rows.push(row(t('Turn / flip'), el.flip ? t('{turn}°, flip {flip}', { turn: String(el.turn || 0), flip: el.flip }) : `${el.turn || 0}°`));
    const adj = Object.entries(el.adjust || {}).filter(([, v]) => v);
    if (adj.length) rows.push(row(t('Adjust'), adj.map(([k, v]) => `${k.replace('_', '↔')} ${v > 0 ? '+' : ''}${v}`).join(', ')));
    if (el.effect && el.effect !== 'none') rows.push(row(t('Effect'), el.effect));
    if (el.mask) rows.push(row(t('Mask'), el.mask_invert ? t('{mask} (inverted)', { mask: el.mask }) : el.mask));
    if (el.overlay) rows.push(row(t('Overlay'), el.overlay));
    if (el.src && media) {
      const img = h('img', { alt: '', class: 'insp-thumb' });
      api.imgSrc(project.id, el.src, 256).then((src) => { img.src = src; }).catch(() => img.remove());
      preview = img;
    }
  } else if (el.type === 'text') {
    const fams = new Map();
    for (const p of el.text || []) for (const r of p.runs || []) fams.set(r.font, (fams.get(r.font) || new Set()).add([`${num(r.size)} pt`, r.bold ? t('bold') : '', r.italic ? t('italic') : ''].filter(Boolean).join(' ')));
    for (const [f, sizes] of fams) {
      const info = (project.fonts?.families || []).find((x) => x.family.toLowerCase() === String(f).toLowerCase());
      const status = info ? info.status : 'unknown';
      rows.push(row(t('Font'), h('span', null, `${f} — ${[...sizes].join(', ')} `,
        h('span', { class: `font-status ${status}` }, status === 'missing' && info.substitute ? t('missing → {font}', { font: info.substitute }) : (STATUS[status] || status)))));
    }
    const plain = (el.text || []).map((p) => (p.runs || []).map((r) => r.text).join('')).join('\n');
    rows.push(row(t('Text'), h('div', { class: 'text-preview' }, plain || t('(empty)'))));
    rows.push(row(t('Layout'), t('valign {valign}, line height {lh}, padding {padding}', { valign: el.valign, lh: fmt(el.line_height), padding: (el.padding || []).map(fmt).join(' ') })));
    if (el.overflow) rows.push(row(t('Overflow'), el.overflow));
  } else if (el.type === 'shape') {
    rows.push(row(t('Shape'), el.radius ? t('{shape}, radius {r} mm', { shape: el.shape, r: fmt(el.radius) }) : el.shape));
    rows.push(row(t('Fill'), fillText(el.fill)));
    if (el.stroke) rows.push(row(t('Stroke'), `${fmt(el.stroke.width)} mm ${el.stroke.color}`));
  }
  if (el.border) rows.push(row(t('Border'), `${fmt(el.border.width)} mm ${el.border.color}`));
  if (el.shadow) rows.push(row(t('Shadow'), t('{x}, {y} mm, blur {blur} mm, {color}', { x: fmt(el.shadow.x), y: fmt(el.shadow.y), blur: fmt(el.shadow.blur), color: el.shadow.color })));
  if (el.baked) rows.push(row(t('Baked'), el.render === 'baked' ? t('{file} (shown)', { file: el.baked.file }) : t('{file} (kept for comparison)', { file: el.baked.file })));
  const ext = Object.keys(el).filter((k) => k.startsWith('x-'));
  if (ext.length) rows.push(row(t('Extension data'), ext.join(', ')));

  const probs = (doc.problems || []).filter((p) => p.element === el.id);
  return h('div', { class: 'inspector' },
    preview,
    h('dl', { class: 'props' }, rows),
    probs.length ? h('ul', { class: 'problem-list compact' }, probs.map((p) => h('li', { class: `problem ${p.level}` }, h('span', { class: 'lvl' }, LEVEL[p.level] || p.level), ' ', p.message))) : null);
}

function row(k, v, note) {
  return [h('dt', null, k), h('dd', null, v, note ? h('div', { class: 'note' }, note) : null)];
}

const fmt = (v) => (typeof v === 'number' ? num(+v.toFixed(2)) : String(v ?? '–'));
const STATUS = { missing: t('missing'), project: t('project'), system: t('system'), unknown: t('unknown') };
const fmtNum = (v) => (typeof v === 'number' ? num(+v.toFixed(3)) : String(v));

function fillText(f) {
  if (!f) return t('none');
  if (typeof f === 'string') return f;
  if (f.kind === 'color') return f.color;
  if (f.kind === 'image') return f.tile ? t('{image} ({fit}, tile {tile} mm)', { image: f.image, fit: f.fit, tile: fmt(f.tile) }) : `${f.image} (${f.fit})`;
  if (f.kind === 'gradient') return f.radial ? tn((f.stops || []).length, 'radial gradient, {n} stop', 'radial gradient, {n} stops') : tn((f.stops || []).length, 'linear gradient {angle}°, {n} stop', 'linear gradient {angle}°, {n} stops', { angle: f.angle });
  return JSON.stringify(f);
}

function bgText(bg) {
  if (!bg) return t('default');
  if (bg.mode === 'whole') return fillText(bg.fill);
  return Object.entries(bg).filter(([k]) => k !== 'mode').map(([k, v]) => `${k}: ${fillText(v)}`).join('; ');
}


// ====================================================================== editable panel (M3a)

const KIND_NAMES = { photo: t('Photo frame'), text: t('Text box'), image: t('Image'), shape: t('Shape') };
const kindName = (el) => KIND_NAMES[el.type] || (String(el.type).startsWith('x-') ? t('Extension item') : String(el.type));
const PANEL_NAMES = { back: t('back cover'), spine: t('spine'), front: t('front cover') };
const OF_PANEL = { back: t('of the back cover'), spine: t('of the spine'), front: t('of the front cover') };
const LEVEL = { error: t('error'), warning: t('warning'), info: t('info') };
const INVALID_TIP = t('Type a number, for example 2.5');

/**
 * A number field: commits on Enter or leaving the field, Esc restores, ↑/↓ step (Shift: bigger step),
 * invalid input turns red and is not applied.
 * @param {{value:number, fmt:(v:number)=>string, parse:(s:string)=>number, step:number, bigStep:number,
 *          min?:number, max?:number, commit:(v:number)=>void, label:string, title?:string, disabled?:boolean,
 *          mixed?:boolean}} o
 */
export function numField(o) {
  const input = h('input', {
    type: 'text', class: 'num-input', inputmode: 'decimal', 'aria-label': o.label, title: o.title || o.label,
    disabled: !!o.disabled, value: o.mixed ? '' : o.fmt(o.value), placeholder: o.mixed ? t('Mixed') : null,
  });
  let shown = input.value;
  const ok = (v) => Number.isFinite(v) && (o.min === undefined || v >= o.min - 1e-9) && (o.max === undefined || v <= o.max + 1e-9);
  const commit = () => {
    if (input.value === shown) { input.classList.remove('invalid'); return; }
    const v = o.parse(input.value);
    if (!ok(v)) { input.classList.add('invalid'); input.title = INVALID_TIP; return; }
    input.classList.remove('invalid');
    input.title = o.title || o.label;
    shown = input.value;
    o.commit(v);
  };
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') { e.preventDefault(); commit(); }
    else if (e.key === 'Escape') { e.preventDefault(); input.value = shown; input.classList.remove('invalid'); input.blur(); }
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      e.preventDefault();
      let v = o.parse(input.value);
      if (!Number.isFinite(v)) v = o.value;
      v += (e.key === 'ArrowUp' ? 1 : -1) * (e.shiftKey ? o.bigStep : o.step);
      if (o.min !== undefined) v = Math.max(o.min, v);
      if (o.max !== undefined) v = Math.min(o.max, v);
      input.value = o.fmt(v);
      commit();
    }
  });
  input.addEventListener('blur', commit);
  return input;
}

/**
 * A slider that previews live and commits one undo step on release.
 * @param {any} ed
 * @param {{ids:string[], min:number, max:number, step:number, value:number, label:string, title?:string,
 *          disabled?:boolean, apply:(el:any, v:number)=>any, undoLabel:string, baked?:boolean,
 *          onLive?:(v:number)=>void}} o
 */
function liveSlider(ed, o) {
  let prev = null;
  const input = h('input', {
    type: 'range', min: String(o.min), max: String(o.max), step: String(o.step), value: String(o.value), class: 'grow',
    'aria-label': o.label, title: o.title || o.label, disabled: !!o.disabled,
  });
  input.addEventListener('input', () => {
    if (!prev) prev = ed.elements().slice();
    const v = +input.value;
    for (const id of o.ids) {
      const el0 = prev.find((x) => x.id === id);
      if (el0) ed.store.putLive(ed.sid, o.apply(el0, v));
    }
    o.onLive?.(v);
    ed.redraw();
  });
  input.addEventListener('change', async () => {
    if (!prev) return;
    const p = prev;
    prev = null;
    if (o.baked && o.ids.some((id) => p.find((x) => x.id === id)?.render === 'baked')) {
      if (!(await ed.confirmBaked())) {
        const arr = ed.elements();
        arr.splice(0, arr.length, ...p);
        ed.redraw();
        ed.renderSideSoon();
        return;
      }
      for (const id of o.ids) { const c = ed.element(id); if (c && c.render === 'baked') ed.store.putLive(ed.sid, { ...c, render: 'live' }); }
    }
    for (const id of o.ids) { const c = ed.element(id); if (c) ed.store.putLive(ed.sid, roundEl(c)); }
    ed.commitLive(o.undoLabel, p);
  });
  return input;
}

const fieldRow = (name, ...rest) => h('div', { class: 'field-row' }, h('span', { class: 'field-name' }, name), ...rest);

/**
 * Background colour of the spread (nothing selected; docs/backgrounds.md §4): one swatch for the whole
 * spread, or one per page / cover panel when the background is split. A swatch opens the same colour picker as
 * the drawer's Backgrounds tab.
 */
function backgroundRows(ed, doc, disabled) {
  if (!doc.spread) return null;
  const parts = partsFor(doc.info, ed.project);
  const bg = doc.spread.background;
  const defHex = bookDefault(ed.project);
  const list = bg?.mode === 'split' && parts.length ? parts : ['whole'];
  const rows = list.map((part) => {
    const c = colourAt(bg, part, parts, defHex);
    const label = part === 'whole' ? t('Background') : PART_LABELS[part];
    const btn = h('button', {
      type: 'button', class: 'bg-swatch insp-bg', style: c ? `--sw:${c}` : null, 'data-mixed': c ? null : '1', disabled,
      'aria-label': t('{part} colour', { part: label }), title: disabled ? (c || t('not a plain colour')) : t('Change the background colour'),
      onclick: () => openColourPopover(btn, c, (hex) => ed.backgrounds?.applyColour(hex, part)),
    });
    return fieldRow(label, btn, h('span', { class: 'note' }, c || t('not a plain colour')));
  });
  return h('section', { class: 'insp-section' }, ...rows);
}

/**
 * The editable Properties panel.
 * @param {any} ed the Editor
 */
export function renderProperties(ed) {
  const doc = ed.doc();
  if (!doc) return h('p', { class: 'hint' }, t('Loading…'));
  const project = ed.project;
  const disabled = !ed.canEdit();
  let roNote = null;
  if (disabled) {
    const why = !ed.session?.editing
      ? (ed.banner && !ed.banner.hidden && ed.banner.querySelector('span')?.textContent) || t('This book is read-only in this window.')
      : doc.loadError || !doc.spread ? t('This double page can\u2019t be edited because its file has a mistake.') : t('This double page can\u2019t be changed now.');
    roNote = h('p', { class: 'ro-note' }, icon('i-lock'), h('span', null, why));
  }
  const els = ed.selected();
  if (!els.length) {
    const n = doc.spread?.elements?.length ?? 0;
    return h('div', { class: 'inspector props-panel empty' }, roNote,
      h('p', { class: 'hint' }, t('Click an item to change it.')),
      h('dl', { class: 'props' },
        row(t('Spread'), `${doc.info.label}`),
        row(t('Size'), t('{w} × {h} cm', { w: fmtCm(doc.info.trim[0]), h: fmtCm(doc.info.trim[1]) })),
        row(t('Items'), String(n))),
      backgroundRows(ed, doc, disabled));
  }
  if (els.length > 1) return multiPanel(ed, els, disabled, roNote);
  const el = els[0];
  const id = el.id;
  const geo = typeof el.w === 'number' && typeof el.h === 'number';
  const geoOff = disabled || el.locked;
  const sections = [];

  // ---- header
  sections.push(h('div', { class: 'insp-head' },
    h('div', { class: 'insp-kind' }, kindName(el)),
    el.render === 'baked' ? h('div', { class: 'note', title: t('Pliego shows this item as FotoLibro drew it. Changing it (other than moving) lets Pliego draw it itself.') }, t('Shown as FotoLibro drew it')) : null));

  // ---- the photo or text tools first: what the user came for, above the fold on small screens (review UX-6)
  if (el.type === 'photo') sections.push(renderPhotoSection(ed, el, disabled));
  if (el.type === 'photo') sections.push(maskSection(ed, el, disabled));
  if (el.type === 'photo') sections.push(captionSection(ed, el, disabled));
  if (el.type === 'text') sections.push(textSection(ed, el, disabled));

  // ---- position and size
  if (geo) {
    const where = el.on ? (OF_PANEL[el.on] || el.on) : doc.info.type === 'cover' ? t('of the cover') : t('of the double page');
    const move = (dx, dy) => ed.updateElements(t('Move'), [id], (x) => moveBy(x, dx, dy));
    const keep = ed.keepShape.has(id) ? ed.keepShape.get(id) : (el.type === 'photo' || el.type === 'image' || String(el.type).startsWith('x-'));
    const resize = (w, hgt) => ed.editElements(t('Resize'), [id], (x) => {
      const n = { ...x, w: r3(w), h: r3(hgt) };
      if (n.type === 'photo' && n.src) n.focus = clampFocus(n, ed.mediaFor(n)).map((f) => round(f, 4));
      return n;
    });
    const cm = { fmt: fmtCm, parse: cmToMm, step: 1, bigStep: 10 };
    const xF = numField({ ...cm, value: el.x, label: 'X', title: t('X: from the left edge {where} (cm)', { where }), disabled: geoOff, commit: (v) => move(v - ed.element(id).x, 0) });
    const yF = numField({ ...cm, value: el.y, label: 'Y', title: t('Y: from the top edge {where} (cm)', { where }), disabled: geoOff, commit: (v) => move(0, v - ed.element(id).y) });
    const wF = numField({ ...cm, value: el.w, min: 1, label: t('Width'), title: t('Width (cm, at least 0.1)'), disabled: geoOff, commit: (v) => {
      const c = ed.element(id); resize(v, keepNow() ? c.h * v / c.w : c.h);
    } });
    const hF = numField({ ...cm, value: el.h, min: 1, label: t('Height'), title: t('Height (cm, at least 0.1)'), disabled: geoOff, commit: (v) => {
      const c = ed.element(id); resize(keepNow() ? c.w * v / c.h : c.w, v);
    } });
    const chain = h('button', { type: 'button', class: 'icon-btn chain', 'aria-pressed': String(keep), title: t('Keep shape: change width and height together'), 'aria-label': t('Keep shape'), disabled: geoOff,
      onclick: () => { const k = chain.getAttribute('aria-pressed') !== 'true'; ed.keepShape.set(id, k); chain.setAttribute('aria-pressed', String(k)); } }, icon('i-chain'));
    const keepNow = () => chain.getAttribute('aria-pressed') === 'true';
    const rot = normAngle(el.rotation || 0);
    const rotField = numField({ value: rot, fmt: (v) => fmtN(v, 1), parse: (s) => parseNum(s), step: 1, bigStep: 15, min: -360, max: 360, label: t('Rotation'), title: t('Rotation in degrees (−180 to 180)'), disabled: geoOff,
      commit: (v) => ed.editElements(t('Rotate'), [id], (x) => ({ ...x, rotation: r3(normAngle(v)) })) });
    const rotSlider = liveSlider(ed, { ids: [id], min: -180, max: 180, step: 1, value: rot, label: t('Rotation'), disabled: geoOff, baked: true, undoLabel: t('Rotate'),
      apply: (x, v) => ({ ...x, rotation: v }), onLive: (v) => { rotField.value = fmtN(v, 1); } });
    sections.push(h('section', { class: 'insp-section' },
      h('h3', null, t('Position and size')),
      h('div', { class: 'grid2' },
        h('label', { class: 'cell' }, h('span', null, 'X'), xF, h('span', { class: 'unit' }, 'cm')),
        h('label', { class: 'cell' }, h('span', null, 'Y'), yF, h('span', { class: 'unit' }, 'cm')),
        h('label', { class: 'cell' }, h('span', null, t('W')), wF, h('span', { class: 'unit' }, 'cm')),
        h('label', { class: 'cell' }, h('span', null, t('H')), hF, h('span', { class: 'unit' }, 'cm'))),
      h('div', { class: 'field-row note' }, t('X and Y are measured from the left and top edges {where}.', { where }), chain),
      fieldRow(t('Rotation'), rotSlider, rotField, h('span', { class: 'unit' }, '°'))));
  }
  sections.push(commonSection(ed, [el], disabled));

  const probs = (doc.problems || []).filter((p) => p.element === id);
  if (probs.length) sections.push(h('ul', { class: 'problem-list compact' }, probs.map((p) => h('li', { class: `problem ${p.level}` }, h('span', { class: 'lvl' }, LEVEL[p.level] || p.level), ' ', p.message))));
  return h('div', { class: 'inspector props-panel' }, roNote, sections);
}

/** Opacity and Lock (single and multiple selections). */
function commonSection(ed, els, disabled) {
  const ids = els.map((e) => e.id);
  const ops = els.map((e) => (typeof e.opacity === 'number' ? e.opacity : 1));
  const same = ops.every((o) => Math.abs(o - ops[0]) < 1e-6);
  const pct = Math.round(ops[0] * 100);
  const opField = numField({ value: pct, mixed: !same, fmt: (v) => String(Math.round(v)), parse: parseNum, step: 1, bigStep: 10, min: 0, max: 100, label: t('Opacity'), title: t('Opacity in % (0 to 100)'), disabled,
    commit: (v) => ed.updateElements(t('Opacity'), ids, (x) => ({ ...x, opacity: round(v / 100, 4) })) });
  const opSlider = liveSlider(ed, { ids, min: 0, max: 100, step: 1, value: same ? pct : 100, label: t('Opacity'), disabled, undoLabel: t('Opacity'),
    apply: (x, v) => ({ ...x, opacity: round(v / 100, 4) }), onLive: (v) => { opField.value = String(v); } });
  const locked = els.every((e) => e.locked);
  const some = els.some((e) => e.locked);
  const cb = h('input', { type: 'checkbox', checked: locked, disabled, onchange: () => ed.setLocked(cb.checked) });
  cb.indeterminate = some && !locked;
  return h('section', { class: 'insp-section' },
    fieldRow(t('Opacity'), opSlider, opField, h('span', { class: 'unit' }, '%')),
    h('label', { class: 'check-row', title: t('Locked items can\u2019t be moved, resized or deleted. (Ctrl+Shift+L)') }, cb, h('span', null, t('Lock position'))),
    h('p', { class: 'note' }, t('Locked items can\u2019t be moved, resized or deleted.')));
}

const primaryFirst = (ed, els) => els.slice().sort((a, b) => (b.id === ed.selection.primary) - (a.id === ed.selection.primary));

function multiPanel(ed, els, disabled, roNote) {
  const btn = (name, label, title, fn) => h('button', { type: 'button', class: 'icon-btn', title, 'aria-label': label, disabled, onclick: fn }, icon(name));
  // Two photo frames: swap their photos (review UX-4).
  const two = els.length === 2 && els.every((e) => e.type === 'photo') && els.some((e) => e.src);
  return h('div', { class: 'inspector props-panel' }, roNote,
    h('div', { class: 'insp-head' }, h('div', { class: 'insp-kind' }, tn(els.length, '{n} item selected', '{n} items selected'))),
    two ? h('section', { class: 'insp-section' }, h('h3', null, t('Photos')),
      h('button', { type: 'button', class: 'btn', disabled: disabled || els.some((e) => e.locked), title: t('Put each photo in the other frame'),
        onclick: () => ed.swapPhotos(els[0].id, els[1].id) }, icon('i-swap'), t('Swap photos'))) : null,
    // Several photos: colours and effects together (photo-adjustments.md).
    els.filter((e) => e.type === 'photo' && e.src).length > 1
      ? h('section', { class: 'insp-section' }, h('h3', null, t('Photo colours')), renderAdjustRows(ed, primaryFirst(ed, els), disabled)) : null,
    commonSection(ed, els, disabled),
    h('section', { class: 'insp-section' }, h('h3', null, t('Arrange')),
      h('div', { class: 'tool-row' },
        btn('i-front', t('Bring to front'), t('Bring to front (Ctrl+Shift+])'), () => ed.zorder('front')),
        btn('i-forward', t('Forward'), t('Forward (Ctrl+])'), () => ed.zorder('forward')),
        btn('i-backward', t('Backward'), t('Backward (Ctrl+[)'), () => ed.zorder('backward')),
        btn('i-sendback', t('Send to back'), t('Send to back (Ctrl+Shift+[)'), () => ed.zorder('back')),
        btn('i-duplicate', t('Duplicate'), t('Duplicate (Ctrl+D)'), () => ed.duplicate()),
        btn('i-delete', t('Delete'), t('Delete (Delete)'), () => ed.deleteSelection()))));
}

/** Whole-box text style (§11.11). */
function textSection(ed, el, disabled) {
  const id = el.id;
  const style = (label, key, value) => ed.editElements(label, [id], (x) => setTextStyle(x, key, value));
  const famNow = commonStyle(el, 'font');
  const sizeNow = commonStyle(el, 'size');
  const colorNow = commonStyle(el, 'color');

  // Font list: the book's fonts first, then every font Pliego knows.
  const select = h('select', { class: 'font-select', 'aria-label': t('Font'), title: t('Font'), disabled });
  const bookFams = [...new Set((ed.project.fonts?.families || []).map((f) => f.family))].sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }));
  const statusOf = (f) => (ed.project.fonts?.families || []).find((x) => String(x.family).toLowerCase() === String(f).toLowerCase());
  const fill = (all) => {
    select.textContent = '';
    if (famNow === MIXED) select.append(h('option', { value: '', selected: true }, t('Mixed')));
    else if (famNow && !bookFams.includes(famNow) && !all.some((f) => f.family === famNow)) select.append(h('option', { value: famNow }, t('{font} (missing)', { font: famNow })));
    const g1 = h('optgroup', { label: t('In this book') }, bookFams.map((f) => h('option', { value: f }, statusOf(f)?.status === 'missing' ? t('{font} (missing)', { font: f }) : f)));
    const rest = all.map((f) => f.family).filter((f) => !bookFams.includes(f));
    const g2 = rest.length ? h('optgroup', { label: t('All fonts') }, rest.map((f) => h('option', { value: f }, f))) : null;
    select.append(g1);
    if (g2) select.append(g2);
    if (famNow !== MIXED && famNow) select.value = famNow;
  };
  fill([]);
  ed.fontFamilies().then((all) => { if (select.isConnected || !select.parentNode) fill(all); });
  select.addEventListener('change', async () => {
    const f = select.value;
    if (!f) return;
    await ed.ensureFamily(f);
    style(t('Font'), 'font', f);
  });

  const sizeF = numField({ value: typeof sizeNow === 'number' ? sizeNow : 12, mixed: sizeNow === MIXED, fmt: (v) => fmtN(v, 1), parse: parseNum, step: 0.5, bigStep: 4, min: 4, max: 400, label: t('Size'), title: t('Size in points (4 to 400)'), disabled,
    commit: (v) => style(t('Size'), 'size', round(v, 1)) });

  const toggle = (key, label, text, title) => {
    const v = commonStyle(el, key);
    const on = v === true;
    const b = h('button', { type: 'button', class: `icon-btn fmt-btn fmt-${key}` + (v === MIXED ? ' mixed' : ''), 'aria-pressed': String(on), title, 'aria-label': label, disabled,
      onclick: () => style(label, key, !on) }, text);
    return b;
  };

  const colorIn = h('input', { type: 'color', value: hex6(colorNow === MIXED ? '#000000' : colorNow), 'aria-label': t('Colour'), title: t('Text colour'), disabled,
    onchange: () => style(t('Text colour'), 'color', normHex(colorIn.value)) });
  const hexIn = h('input', { type: 'text', class: 'num-input hex', value: colorNow === MIXED ? '' : showHex(colorNow), placeholder: colorNow === MIXED ? t('Mixed') : '#000000', 'aria-label': t('Colour code'), title: t('Colour code, for example #c0392b'), disabled,
    onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); hexCommit(); } },
    onblur: () => hexCommit() });
  const hexCommit = () => {
    if (hexIn.value === (colorNow === MIXED ? '' : showHex(colorNow))) return;
    const c = normHex(hexIn.value);
    if (!c) { hexIn.classList.add('invalid'); hexIn.title = t('Type a colour code, for example #c0392b'); return; }
    hexIn.classList.remove('invalid');
    style(t('Text colour'), 'color', c);
  };

  const alignNow = commonAlign(el);
  const alignBtn = (a, label) => h('button', { type: 'button', class: 'icon-btn', 'aria-pressed': String(alignNow === a), title: label, 'aria-label': label, disabled,
    onclick: () => ed.editElements(t('Align'), [id], (x) => setTextAlign(x, a)) }, icon(`i-align-${a}`));

  const bg = el.fill;
  const none = !bg || (typeof bg === 'string' && /00$/.test(bg) && bg.length === 9);
  const bgColor = typeof bg === 'string' ? bg : bg && bg.kind === 'color' ? bg.color : '#ffffffff';
  const noneCb = h('input', { type: 'checkbox', checked: none, disabled,
    onchange: () => ed.editElements(t('Background'), [id], (x) => ({ ...x, fill: noneCb.checked ? null : normHex(bgIn.value) })) });
  const bgIn = h('input', { type: 'color', value: hex6(bgColor), 'aria-label': t('Background colour'), title: t('Background colour of the box'), disabled,
    onchange: () => { noneCb.checked = false; ed.editElements(t('Background'), [id], (x) => ({ ...x, fill: normHex(bgIn.value) })); } });

  return h('section', { class: 'insp-section' },
    h('h3', null, t('Text')),
    fieldRow(t('Font'), select),
    fieldRow(t('Size'), sizeF, h('span', { class: 'unit' }, 'pt'),
      h('span', { class: 'fmt-group' },
        toggle('bold', t('Bold'), t('B'), t('Bold')), toggle('italic', t('Italic'), t('I'), t('Italic')), toggle('underline', t('Underline'), t('U'), t('Underline')))),
    fieldRow(t('Colour'), colorIn, hexIn),
    fieldRow(t('Align'), h('span', { class: 'tool-row tight' }, alignBtn('left', t('Align left')), alignBtn('center', t('Centre')), alignBtn('right', t('Align right')), alignBtn('justify', t('Justify')))),
    fieldRow(t('Background'), h('label', { class: 'check-row inline' }, noneCb, h('span', null, 'None')), bgIn),
    h('button', { type: 'button', class: 'btn', disabled, title: t('Edit the text (double-click the box or press Enter)'), onclick: () => ed.editText(ed.element(id)) }, icon('i-text'), t('Edit text…')),
    h('p', { class: 'note' }, t('These settings change the whole box. To format part of the text, double-click the box and select it.')));
}
