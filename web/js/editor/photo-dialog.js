// The "Edit photo…" dialog (docs/photo-adjustments.md), modelled on FotoLibro's "Editar imagen": a large live
// preview drawn by the real renderer (render/renderer.js drawElement, ADR-009) on the left; colour sliders,
// Auto, effects, border, shadow and rotate/flip on the right; Reset, Cancel, Apply. Apply is ONE undo step
// (Editor.updateElements). Pure logic lives in photo-adjust.js.
//
// Preview speed: while a slider is dragged the preview is drawn from a small proxy of the picture (about half
// the preview size), at most once per animation frame; on release it is drawn again from the full preview
// bitmap. Adjustments are point operations, so the proxy shows the same colours.

import { h, icon } from '../util/dom.js';
import { drawElement, pictureNeed, capFor } from '../render/renderer.js';
import {
  SLIDERS, EFFECTS, BORDER_MAX, SHADOW_MIN, SHADOW_MAX, DEFAULT_BORDER_COLOR, DEFAULT_SHADOW_COLOR,
  draftOf, noChanges, resetDraft, applyChanges, applyToAll, isBaked, clampAdjust, shadowSize, shadowFor,
  histogram, autoLevels, summary,
} from './photo-adjust.js';
import { t } from '../i18n.js';

const PREVIEW_W = 560, PREVIEW_H = 460; // CSS px

function makeCanvas(w, hgt) {
  const c = document.createElement('canvas');
  c.width = w; c.height = hgt;
  return c;
}

const proxies = new WeakMap();
/** A downsampled copy of a bitmap (longest side ≤ max), cached per bitmap. */
function proxyOf(bmp, max) {
  if (!bmp) return bmp;
  const k = Math.max(bmp.width, bmp.height) / max;
  if (k <= 1) return bmp;
  const p = proxies.get(bmp);
  if (p && p.max === max) return p.c;
  const c = makeCanvas(Math.max(1, Math.round(bmp.width / k)), Math.max(1, Math.round(bmp.height / k)));
  const ctx = c.getContext('2d');
  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(bmp, 0, 0, c.width, c.height);
  proxies.set(bmp, { max, c });
  return c;
}

/**
 * Open the dialog for the given photo frames (the first one is shown). Resolves when it closes.
 * The caller has already checked that editing is allowed and asked the baked question.
 * @param {any} ed the Editor
 * @param {string[]} ids photo frames with a picture, in selection order (primary first)
 */
export function openPhotoDialog(ed, ids) {
  return new Promise((resolve) => {
    const els0 = ids.map((id) => ed.element(id)).filter((e) => e && e.type === 'photo' && e.src);
    if (!els0.length) { resolve(null); return; }
    const first = els0[0];
    const draft = draftOf(first);
    const changes = noChanges();
    const store = ed.canvas.store;
    const project = ed.project;
    const dpr = Math.max(1, Math.min(3, window.devicePixelRatio || 1));
    const prevFocus = /** @type {HTMLElement|null} */ (document.activeElement);
    let done = false, raf = 0;

    // ---- preview
    const canvas = h('canvas', { class: 'pd-canvas', 'aria-label': t('Preview of the photo') });
    /** The element as it would be after Apply, placed at the preview origin (unrotated, live). */
    const previewEl = () => {
      const n = applyChanges(first, draft, changes);
      return { ...n, x: 0, y: 0, rotation: 0, on: null, _origin: [0, 0], render: 'live', hidden: false, opacity: n.opacity ?? 1 };
    };
    const layout = (el) => {
      const s = el.shadow;
      const m = Math.max(2, s ? Math.max(Math.abs(+s.x || 0), Math.abs(+s.y || 0)) + 1.5 * (+s.blur || 0) : 0);
      const u = Math.min(PREVIEW_W * dpr / (el.w + 2 * m), PREVIEW_H * dpr / (el.h + 2 * m));
      return { m, u };
    };
    /** @param {boolean} fast draw from the proxy (during a drag) */
    const draw = (fast) => {
      const el = previewEl();
      const { m, u } = layout(el);
      const W = Math.max(1, Math.round((el.w + 2 * m) * u)), H = Math.max(1, Math.round((el.h + 2 * m) * u));
      if (canvas.width !== W) canvas.width = W;
      if (canvas.height !== H) canvas.height = H;
      canvas.style.width = `${W / dpr}px`;
      canvas.style.height = `${H / dpr}px`;
      const ctx = canvas.getContext('2d');
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.fillStyle = '#ffffff';
      ctx.fillRect(0, 0, W, H);
      ctx.setTransform(u, 0, 0, u, m * u, m * u);
      const cap = capFor('screen');
      const need = pictureNeed(project, el, u, cap);
      if (!fast) store.request(el.src, need);
      const pmax = Math.max(64, Math.round(Math.max(el.w, el.h) * u / 2));
      const st = fast ? { best: (p, max) => (p === el.src ? proxyOf(store.best(p, max), pmax) : store.best(p, max)), failed: (p) => store.failed(p), request: () => Promise.resolve(null) } : store;
      try { drawElement(ctx, el, { project, store: st, cap, u, placeholders: true }); } catch (e) { console.error('Preview failed', e); }
    };
    const drawFast = () => { if (!raf) raf = requestAnimationFrame(() => { raf = 0; draw(true); }); };
    const drawFull = () => { if (raf) { cancelAnimationFrame(raf); raf = 0; } draw(false); };
    const unsub = store.onLoad((p) => { if (!done && (p === first.src || p === first.mask || p === first.overlay)) drawFull(); });

    // ---- sliders with number fields
    const sliderRows = SLIDERS.map((s) => {
      const range = h('input', { type: 'range', min: String(s.min), max: String(s.max), step: '1', value: String(draft.adjust[s.key]), class: 'grow', 'aria-label': s.label });
      const num = h('input', { type: 'number', min: String(s.min), max: String(s.max), step: '1', value: String(draft.adjust[s.key]), class: 'num-input small', 'aria-label': t('{name} value', { name: s.label }) });
      const set = (v, fast) => {
        const n = clampAdjust(s.key, v);
        draft.adjust[s.key] = n;
        changes.keys.add(`adjust.${s.key}`);
        range.value = String(n);
        if (document.activeElement !== num || !fast) num.value = String(n);
        if (fast) drawFast(); else drawFull();
      };
      range.addEventListener('input', () => set(range.value, true));
      range.addEventListener('change', () => set(range.value, false));
      num.addEventListener('change', () => set(num.value, false));
      range.addEventListener('dblclick', () => set(0, false));
      return { key: s.key, range, num, row: h('div', { class: 'pd-row', title: t('{name} (double-click the slider for 0)', { name: s.label }) }, h('span', { class: 'pd-name' }, s.label), range, num) };
    });
    const syncSliders = () => { for (const r of sliderRows) { r.range.value = String(draft.adjust[r.key]); r.num.value = String(draft.adjust[r.key]); } };

    // ---- effects
    const effectBtns = EFFECTS.map((e) => h('button', {
      type: 'button', class: 'btn pd-chip', 'data-effect': e.value, 'aria-pressed': String(draft.effect === e.value),
      onclick: () => { draft.effect = e.value; changes.keys.add('effect'); syncEffects(); drawFull(); },
    }, e.label));
    const syncEffects = () => { for (const b of effectBtns) b.setAttribute('aria-pressed', String(b.dataset.effect === draft.effect)); };

    // ---- Auto
    const autoBtn = h('button', { type: 'button', class: 'btn', title: t('Suggest brightness and contrast for this photo (you can change them afterwards)'), onclick: () => {
      const bmp = store.best(first.src);
      if (!bmp) return;
      const p = proxyOf(bmp, 256);
      const c = makeCanvas(p.width, p.height);
      const ctx = c.getContext('2d', { willReadFrequently: true });
      ctx.drawImage(p, 0, 0);
      let data;
      try { data = ctx.getImageData(0, 0, c.width, c.height).data; } catch { return; }
      const a = autoLevels(histogram(data, draft.adjust));
      draft.adjust.brightness = a.brightness; draft.adjust.contrast = a.contrast;
      changes.keys.add('adjust.brightness'); changes.keys.add('adjust.contrast');
      syncSliders();
      drawFull();
    } }, icon('i-auto'), t('Auto'));

    // ---- border
    const masked = els0.some((e) => !!e.mask);
    const bw0 = draft.border ? draft.border.width : 0;
    const bRange = h('input', { type: 'range', min: '0', max: String(BORDER_MAX), step: '0.5', value: String(Math.min(BORDER_MAX, bw0)), class: 'grow', 'aria-label': t('Border width') });
    const bNum = h('input', { type: 'number', min: '0', max: '200', step: '0.5', value: String(bw0), class: 'num-input small', 'aria-label': t('Border width in mm') });
    const bColor = h('input', { type: 'color', value: (draft.border?.color || DEFAULT_BORDER_COLOR).slice(0, 7), 'aria-label': t('Border colour'), title: t('Border colour') });
    const setBorder = (w, fast) => {
      const v = Math.max(0, Math.min(200, Math.round((Number(w) || 0) * 10) / 10));
      const color = `${bColor.value.toLowerCase()}ff`;
      draft.border = v > 0 ? { width: v, color } : null;
      changes.keys.add('border');
      bRange.value = String(Math.min(BORDER_MAX, v));
      if (!fast || document.activeElement !== bNum) bNum.value = String(v);
      if (fast) drawFast(); else drawFull();
    };
    bRange.addEventListener('input', () => setBorder(bRange.value, true));
    bRange.addEventListener('change', () => setBorder(bRange.value, false));
    bNum.addEventListener('change', () => setBorder(bNum.value, false));
    bColor.addEventListener('input', () => { if (draft.border) setBorder(draft.border.width, true); });
    bColor.addEventListener('change', () => { setBorder(draft.border ? draft.border.width : 2, false); });

    // ---- shadow
    const sOn = h('input', { type: 'checkbox', checked: !!draft.shadow, 'aria-label': t('Shadow') });
    const s0 = shadowSize(draft.shadow);
    const sRange = h('input', { type: 'range', min: String(SHADOW_MIN), max: String(SHADOW_MAX), step: '0.5', value: String(s0), class: 'grow', 'aria-label': t('Shadow size'), disabled: !draft.shadow });
    const sNum = h('input', { type: 'number', min: String(SHADOW_MIN), max: String(SHADOW_MAX), step: '0.5', value: String(s0), class: 'num-input small', 'aria-label': t('Shadow size in mm'), disabled: !draft.shadow });
    const setShadow = (size, fast) => {
      const v = Math.max(SHADOW_MIN, Math.min(SHADOW_MAX, Number(size) || 2));
      draft.shadow = sOn.checked ? shadowFor(v, draft.shadow?.color || first.shadow?.color || DEFAULT_SHADOW_COLOR) : null;
      changes.keys.add('shadow');
      sRange.disabled = sNum.disabled = !sOn.checked;
      sRange.value = String(v);
      if (!fast || document.activeElement !== sNum) sNum.value = String(v);
      if (fast) drawFast(); else drawFull();
    };
    sOn.addEventListener('change', () => setShadow(sRange.value, false));
    sRange.addEventListener('input', () => setShadow(sRange.value, true));
    sRange.addEventListener('change', () => setShadow(sRange.value, false));
    sNum.addEventListener('change', () => setShadow(sNum.value, false));

    // ---- rotate / flip (the same maths as the Photo section's buttons)
    const op = (o) => () => { changes.ops.push(o); drawFull(); };
    const geoBtn = (name, label, o) => h('button', { type: 'button', class: 'icon-btn', title: label, 'aria-label': label, onclick: op(o) }, icon(name));

    // ---- reset / close
    const reset = () => { resetDraft(draft, changes); syncSliders(); syncEffects(); drawFull(); };
    const close = (apply) => {
      if (done) return;
      let cmd = null;
      if (apply) {
        const els = ids.map((id) => ed.element(id)).filter((e) => e && e.type === 'photo' && e.src);
        const out = applyToAll(els, draft, changes);
        if (out.size) cmd = ed.updateElements(els.length > 1 ? t('Edit {n} photos', { n: els.length }) : t('Edit photo'), [...out.keys()], (x) => out.get(x.id) || x);
      }
      done = true;
      if (raf) cancelAnimationFrame(raf);
      unsub();
      back.remove();
      document.removeEventListener('keydown', onKey, true);
      prevFocus?.focus?.({ preventScroll: true });
      resolve(cmd);
    };
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(false); }
      else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); e.stopPropagation(); close(true); }
      else e.stopPropagation();
    };

    const n = els0.length;
    const anyBaked = els0.some(isBaked);
    const notes = [];
    if (n > 1) notes.push(h('p', { class: 'note' }, t('Showing the first of {n} photos. What you change here is applied to all {n}; everything you leave alone stays as each photo has it.', { n })));
    if (anyBaked) notes.push(h('p', { class: 'note warn' }, t('Pliego draws this photo itself from now on (FotoLibro\u2019s own picture of it is kept). FotoLibro\u2019s contrast or other settings it couldn\u2019t redo are not in the preview.')));
    const section = (title, ...kids) => h('section', { class: 'pd-section' }, h('h3', null, title), ...kids);

    const back = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back) close(false); } },
      h('div', { class: 'modal photo-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'pd-title' },
        h('div', { class: 'modal-head' }, icon('i-adjust'), h('h2', { class: 'import-title', id: 'pd-title' }, n > 1 ? t('Edit {n} photos', { n }) : t('Edit photo')),
          h('div', { class: 'spacer' }),
          h('button', { type: 'button', class: 'icon-btn', title: t('Cancel (Esc)'), 'aria-label': t('Cancel'), onclick: () => close(false) }, icon('i-close'))),
        h('div', { class: 'pd-body' },
          h('div', { class: 'pd-preview' }, canvas),
          h('div', { class: 'pd-controls' },
            notes,
            section(t('Colour'), sliderRows.map((r) => r.row), h('div', { class: 'pd-row' }, autoBtn)),
            section(t('Effect'), h('div', { class: 'pd-chips' }, effectBtns)),
            section(t('Border'),
              h('div', { class: 'pd-row' }, h('span', { class: 'pd-name' }, t('Width')), bRange, bNum, h('span', { class: 'unit' }, 'mm'), bColor),
              masked ? h('p', { class: 'note' }, t('A frame with a shape has no border; the width is kept for when the shape is removed.')) : null),
            section(t('Shadow'),
              h('div', { class: 'pd-row' }, h('label', { class: 'pd-name check-row' }, sOn, h('span', null, t('Shadow'))), sRange, sNum, h('span', { class: 'unit' }, 'mm'))),
            section(t('Rotate and flip'), h('div', { class: 'tool-row' },
              geoBtn('i-rotate-left', t('Rotate left'), 'left'), geoBtn('i-rotate-right', t('Rotate right'), 'right'),
              geoBtn('i-flip-h', t('Flip left to right'), 'h'), geoBtn('i-flip-v', t('Flip top to bottom'), 'v'))))),
        h('div', { class: 'modal-actions pd-actions' },
          h('button', { type: 'button', class: 'btn', title: t('Colour sliders back to 0, effect Normal, rotate and flip clicks undone'), onclick: reset }, t('Reset')),
          h('div', { class: 'spacer' }),
          h('button', { type: 'button', class: 'btn', title: t('Cancel (Esc)'), onclick: () => close(false) }, t('Cancel')),
          h('button', { type: 'button', class: 'btn primary', title: t('Apply (Ctrl+Enter)'), onclick: () => close(true) }, t('Apply')))));
    document.body.append(back);
    document.addEventListener('keydown', onKey, true);
    drawFull();
    sliderRows[0].range.focus();
  });
}

/**
 * The adjustment rows of Properties (single photo frame, or several): a compact summary such as
 * "Adjusted: brightness +10, sepia" and the button that opens the dialog.
 * @param {any} ed the Editor
 * @param {any[]} els photo frames
 * @param {boolean} disabled
 */
export function renderAdjustRows(ed, els, disabled) {
  const withPic = els.filter((e) => e && e.type === 'photo' && e.src);
  const texts = withPic.map(summary);
  const same = texts.every((x) => x === texts[0]);
  const text = !withPic.length ? '' : same ? (texts[0] || t('No colour changes')) : t('Different on each photo');
  const n = withPic.length;
  return h('div', { class: 'pd-insp', 'data-slot': 'edit-image' },
    n ? h('div', { class: 'note pd-summary', title: text }, text) : null,
    h('button', {
      type: 'button', class: 'btn', disabled: disabled || !n,
      title: t('Brightness, contrast, colours, effects, border and shadow (E, or double-click the photo twice)'),
      onclick: () => ed.editPhoto(withPic.map((e) => e.id)),
    }, icon('i-adjust'), n > 1 ? t('Edit {n} photos\u2026', { n }) : t('Edit photo\u2026')));
}
