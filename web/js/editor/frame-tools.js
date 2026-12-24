// The photo frame section of Properties and crop mode (editor.md §11.5): move the photo in the frame, zoom
// slider and % field, Fill, Fit, rotate left/right, flip, remove; file name, pixel size and effective dpi.
// The adjustment summary and "Edit photo…" button come from photo-dialog.js (photo-adjustments.md).

import { h, icon } from '../util/dom.js';
import { effectiveDpi } from '../model/crop.js';
import { zoomPhoto, rotatePhoto, flipPhoto } from './transform.js';
import { parseNum, round } from './units.js';
import { renderAdjustRows } from './photo-dialog.js';
import { t } from '../i18n.js';

const SL_MIN = 0.5, SL_MAX = 4, SL_STEPS = 1000;
/** Zoom (0.5–4) ↔ log slider position (0–1000). */
export const zoomToSlider = (z) => Math.round(Math.log(Math.min(SL_MAX, Math.max(SL_MIN, z)) / SL_MIN) / Math.log(SL_MAX / SL_MIN) * SL_STEPS);
export const sliderToZoom = (v) => SL_MIN * Math.pow(SL_MAX / SL_MIN, v / SL_STEPS);

/**
 * @param {any} ed the Editor
 * @param {any} el a photo element
 * @param {boolean} disabled
 */
export function renderPhotoSection(ed, el, disabled) {
  const media = ed.mediaFor(el);
  const id = el.id;
  const tool = (name, label, title, fn, extra = {}) => h('button', {
    type: 'button', class: 'icon-btn', title, 'aria-label': label, disabled: disabled || !el.src, onclick: fn, ...extra,
  }, icon(name));
  const edit = (label, fn) => ed.editElements(label, [id], (x) => ({ ...x, ...fn(x) }));

  const body = [];
  if (!el.src) {
    body.push(h('p', { class: 'note' }, t('This frame is empty. Drag a photo from the Photos tab below onto it.')));
  } else {
    const name = el.src.split('/').pop();
    body.push(h('div', { class: 'photo-file-row' },
      h('div', { class: 'photo-file', title: el.src }, name),
      h('button', { type: 'button', class: 'link-btn', title: t('Show this photo in the Photos tab below'), onclick: () => ed.photos?.reveal(el.src) }, icon('i-find'), t('Show in Photos'))));
    if (media) {
      const dpi = effectiveDpi(el, media);
      const cls = dpi == null ? '' : dpi < 150 ? 'bad' : dpi < 200 ? 'warn' : 'ok';
      body.push(h('div', { class: 'note' }, `${media.width} \u00d7 ${media.height} px`,
        dpi != null ? [' \u00b7 ', h('span', { class: `dpi ${cls}`, title: dpi < 150 ? t('Below 150 dpi this photo will look soft in print.') : dpi < 200 ? t('Below 200 dpi; acceptable for small prints.') : t('Sharp enough for print.') }, `${Math.round(dpi)} dpi`)] : null));
    } else {
      body.push(h('div', { class: 'note warn' }, t('The photo file is missing.')));
    }
  }

  // Zoom slider + % field.
  const zoom = el.zoom || 1;
  let prev = null;
  const slider = h('input', {
    type: 'range', min: '0', max: String(SL_STEPS), value: String(zoomToSlider(zoom)), class: 'grow',
    'aria-label': t('Zoom'), title: t('Zoom the photo in the frame'), disabled: disabled || !el.src,
    oninput: async () => {
      if (prev === 'wait') return;
      if (!prev) {
        const cur = ed.element(id);
        if (cur.render === 'baked') {
          prev = 'wait';
          const ok = await ed.confirmBaked();
          prev = null;
          if (!ok) { slider.value = String(zoomToSlider(cur.zoom || 1)); return; }
        }
        prev = ed.elements().slice();
      }
      const cur = prev.find((x) => x.id === id);
      const z = zoomPhoto(cur, ed.mediaFor(cur), sliderToZoom(+slider.value));
      ed.store.putLive(ed.sid, { ...cur, ...z, render: cur.render === 'baked' ? 'live' : cur.render });
      field.value = `${Math.round(z.zoom * 100)}`;
      ed.redraw();
    },
    onchange: () => {
      if (!prev || prev === 'wait') return;
      const p = prev;
      prev = null;
      const cur = ed.element(id);
      ed.store.putLive(ed.sid, { ...cur, zoom: round(cur.zoom, 4), focus: cur.focus.map((v) => round(v, 4)) });
      ed.commitLive(t('Zoom photo'), p);
    },
  });
  const field = h('input', {
    type: 'text', class: 'num-input small', value: `${Math.round(zoom * 100)}`, 'aria-label': t('Zoom in %'), title: t('Zoom in % (5 to 10000)'),
    disabled: disabled || !el.src, inputmode: 'decimal',
    onkeydown: (e) => {
      if (e.key === 'Enter') { e.preventDefault(); commitField(); }
      else if (e.key === 'Escape') { e.preventDefault(); field.value = `${Math.round((ed.element(id)?.zoom || 1) * 100)}`; field.classList.remove('invalid'); }
    },
    onblur: () => commitField(),
  });
  const commitField = () => {
    const v = parseNum(field.value);
    if (!Number.isFinite(v) || v < 5 || v > 10000) { field.classList.add('invalid'); field.title = t('Type a number, for example 120'); return; }
    field.classList.remove('invalid');
    const cur = ed.element(id);
    if (!cur || Math.abs((cur.zoom || 1) - v / 100) < 1e-6) return;
    edit(t('Zoom photo'), (x) => { const z = zoomPhoto(x, ed.mediaFor(x), v / 100); return { zoom: round(z.zoom, 4), focus: z.focus.map((f) => round(f, 4)) }; });
  };

  const cropBtn = tool('i-hand', t('Move photo in frame'), t('Move the photo inside the frame (double-click)'), () => {
    if (ed.cropping) ed.exitCrop(); else ed.enterCrop(id);
  }, { 'aria-pressed': String(ed.interaction?.cropId === id) });

  return h('section', { class: 'insp-section' },
    h('h3', null, t('Photo')),
    body,
    h('div', { class: 'tool-row' },
      cropBtn,
      tool('i-fill', t('Fill'), t('Fill the frame with the photo'), () => edit(t('Fill frame'), () => ({ fit: 'fill', zoom: 1, focus: [0.5, 0.5] }))),
      tool('i-fit-photo', t('Fit'), t('Show the whole photo'), () => edit(t('Show whole photo'), () => ({ fit: 'contain', zoom: 1, focus: [0.5, 0.5] }))),
      tool('i-rotate-left', t('Rotate left'), t('Rotate the photo left'), () => edit(t('Rotate photo'), (x) => rotatePhoto(x, -1))),
      tool('i-rotate-right', t('Rotate right'), t('Rotate the photo right'), () => edit(t('Rotate photo'), (x) => rotatePhoto(x, 1))),
      tool('i-flip-h', t('Flip left to right'), t('Flip left to right'), () => edit(t('Flip photo'), (x) => flipPhoto(x, 'h'))),
      tool('i-flip-v', t('Flip top to bottom'), t('Flip top to bottom'), () => edit(t('Flip photo'), (x) => flipPhoto(x, 'v'))),
      tool('i-photo-remove', t('Remove photo'), t('Remove the photo (the frame stays)'), () => ed.removePhoto(id))),
    h('div', { class: 'field-row' }, h('span', { class: 'field-name' }, t('Zoom')), slider, field, h('span', { class: 'unit' }, '%')),
    h('p', { class: 'note' }, t('To swap two photos, select both frames (Shift+click) and click Swap photos.')),
    el.src ? renderAdjustRows(ed, [el], disabled) : null);
}
