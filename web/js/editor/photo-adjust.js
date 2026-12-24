// Pure logic of the "Edit photo…" dialog (docs/photo-adjustments.md): the draft, which fields the user
// changed, applying them to one or several photo frames, the baked rule (format §6.4, editor.md §4.8), the
// "Auto" suggestion and the Properties summary. No DOM here; photo-dialog.js is the UI.
//
// Only existing format keys are written: `adjust` (§5.2, maths in §9.5 / render/adjust.js), `effect`,
// `border`, `shadow` (§5.1), `turn` / `flip` (+ the focus map of editor.md §11.5).

import { rotatePhoto, flipPhoto } from './transform.js';
import { t, num } from '../i18n.js';

/** The nine `adjust` keys, in the format's order (the server's read-back wants all nine). */
export const ADJUST_KEYS = ['brightness', 'contrast', 'saturation', 'cyan_red', 'magenta_green', 'yellow_blue', 'red', 'green', 'blue'];
/** The sliders the dialog shows, with their ranges (format §5.2). */
export const SLIDERS = [
  { key: 'brightness', label: t('Brightness'), min: -100, max: 100 },
  { key: 'contrast', label: t('Contrast'), min: -100, max: 100 },
  { key: 'saturation', label: t('Saturation'), min: -100, max: 100 },
  { key: 'red', label: t('Red'), min: -255, max: 255 },
  { key: 'green', label: t('Green'), min: -255, max: 255 },
  { key: 'blue', label: t('Blue'), min: -255, max: 255 },
];
export const EFFECTS = [
  { value: 'none', label: t('Normal') },
  { value: 'bw', label: t('Black & white') },
  { value: 'sepia', label: t('Sepia') },
  { value: 'negative', label: t('Negative') },
];
export const DEFAULT_BORDER_COLOR = '#ffffffff';
export const DEFAULT_SHADOW_COLOR = '#00000080';
export const BORDER_MAX = 20; // mm in the dialog (the format allows more; hand edits keep theirs)
export const SHADOW_MIN = 0.5, SHADOW_MAX = 10; // mm

const RANGE = Object.fromEntries(ADJUST_KEYS.map((k) => [k, ['red', 'green', 'blue'].includes(k) ? 255 : 100]));

/** Clamp and round one adjust value to its range. */
export function clampAdjust(key, v) {
  const m = RANGE[key] ?? 100;
  const n = Math.round(Number(v) || 0);
  return Math.max(-m, Math.min(m, n));
}

/** Shadow "size" in mm, as the dialog shows it: blur, else twice the offset. */
export function shadowSize(s) {
  if (!s) return 2;
  const b = +s.blur || 0;
  return b > 0 ? b : Math.max(SHADOW_MIN, 2 * Math.max(Math.abs(+s.x || 0), Math.abs(+s.y || 0)));
}

/** The shadow written for a size: offset size/2 down-right, blur = size, colour kept. */
export function shadowFor(size, color = DEFAULT_SHADOW_COLOR) {
  const s = Math.max(SHADOW_MIN, Math.min(SHADOW_MAX, +size || 2));
  const r = (v) => Math.round(v * 1000) / 1000;
  return { x: r(s / 2), y: r(s / 2), blur: r(s), color };
}

/**
 * The dialog's draft, read from one element (the first of the selection).
 * @returns {{adjust:Record<string,number>, effect:string, border:{width:number,color:string}|null, shadow:any|null}}
 */
export function draftOf(el) {
  const adjust = {};
  for (const k of ADJUST_KEYS) adjust[k] = clampAdjust(k, el?.adjust?.[k]);
  const b = el?.border && el.border.width > 0 ? { width: +el.border.width, color: el.border.color || DEFAULT_BORDER_COLOR } : null;
  return { adjust, effect: el?.effect || 'none', border: b, shadow: el?.shadow ? { ...el.shadow } : null };
}

/**
 * What the user changed in the dialog. `keys` names the changed fields ('adjust.<k>', 'effect', 'border',
 * 'shadow'); `ops` is the list of rotate/flip clicks, applied to each photo in order.
 * @typedef {{keys:Set<string>, ops:('left'|'right'|'h'|'v')[]}} Changes
 */
export function noChanges() { return { keys: new Set(), ops: [] }; }

/** Reset (the dialog's "Reset"): colour sliders to 0, effect Normal, pending rotate/flip clicks dropped. */
export function resetDraft(draft, changes) {
  for (const k of ADJUST_KEYS) { draft.adjust[k] = 0; changes.keys.add(`adjust.${k}`); }
  draft.effect = 'none';
  changes.keys.add('effect');
  changes.ops.length = 0;
}

/** True when the element draws as FotoLibro's raster (format §6.4). */
export const isBaked = (el) => el?.render === 'baked';

/**
 * Apply the changed fields of the draft to one element. Returns the same object when nothing would change
 * (so a photo that already has these values, and a baked photo nobody changed, are left alone and not saved).
 * The baked rule: a changed baked photo comes back with `render: 'live'`; its `baked` key is kept so the
 * imported look can return (format §6.4, editor.md §4.8). The caller asks the "Change this item?" question.
 */
export function applyChanges(el, draft, changes) {
  if (!el || el.type !== 'photo') return el;
  let n = { ...el };
  let changed = false;
  const adjKeys = ADJUST_KEYS.filter((k) => changes.keys.has(`adjust.${k}`));
  if (adjKeys.length) {
    const adjust = {};
    for (const k of ADJUST_KEYS) adjust[k] = clampAdjust(k, el.adjust?.[k]);
    for (const k of adjKeys) adjust[k] = clampAdjust(k, draft.adjust[k]);
    // All nine keys are written, but only when a value really changes.
    if (ADJUST_KEYS.some((k) => adjust[k] !== (+el.adjust?.[k] || 0))) { n.adjust = adjust; changed = true; }
  }
  if (changes.keys.has('effect') && (el.effect || 'none') !== draft.effect) { n.effect = draft.effect; changed = true; }
  if (changes.keys.has('border')) {
    const b = draft.border && draft.border.width > 0 ? { width: round3(draft.border.width), color: draft.border.color || DEFAULT_BORDER_COLOR } : null;
    if (!sameBorder(el.border, b)) { n.border = b; changed = true; }
  }
  if (changes.keys.has('shadow')) {
    const s = draft.shadow ? { ...draft.shadow } : null;
    if (!sameShadow(el.shadow, s)) { n.shadow = s; changed = true; }
  }
  for (const op of changes.ops) {
    n = { ...n, ...(op === 'left' || op === 'right' ? rotatePhoto(n, op === 'right' ? 1 : -1) : flipPhoto(n, op)) };
    changed = true;
  }
  if (changes.ops.length) n.focus = (n.focus || [0.5, 0.5]).map((f) => Math.round(f * 10000) / 10000);
  if (!changed) return el;
  if (isBaked(n)) n.render = 'live';
  return n;
}

/** The elements the dialog would change (by id → new object); unchanged ones are left out. */
export function applyToAll(els, draft, changes) {
  const out = new Map();
  for (const el of els) {
    const n = applyChanges(el, draft, changes);
    if (n !== el) out.set(el.id, n);
  }
  return out;
}

const round3 = (v) => Math.round(v * 1000) / 1000;
function sameBorder(a, b) {
  const wa = a && a.width > 0 ? a : null, wb = b && b.width > 0 ? b : null;
  if (!wa || !wb) return !wa && !wb;
  return Math.abs(wa.width - wb.width) < 1e-6 && String(wa.color).toLowerCase() === String(wb.color).toLowerCase();
}
function sameShadow(a, b) {
  if (!a || !b) return !a && !b;
  return ['x', 'y', 'blur'].every((k) => Math.abs((+a[k] || 0) - (+b[k] || 0)) < 1e-6) && String(a.color).toLowerCase() === String(b.color).toLowerCase();
}

// ---------------------------------------------------------------- Auto

/**
 * Luminance histogram (256 bins, Rec. 709 weights) of RGBA pixels, optionally after the 8-bit offsets of
 * format §9.5 step 0 (the red/green/blue sliders), so Auto works on what the other sliders already did.
 */
export function histogram(data, adjust = {}) {
  const hist = new Uint32Array(256);
  const off = [+(adjust.red || 0), +(adjust.green || 0), +(adjust.blue || 0)];
  const cl = (v) => (v < 0 ? 0 : v > 255 ? 255 : v);
  for (let i = 0; i < data.length; i += 4) {
    if (data[i + 3] === 0) continue;
    const r = cl(data[i] + off[0]), g = cl(data[i + 1] + off[1]), b = cl(data[i + 2] + off[2]);
    hist[Math.round(0.2126 * r + 0.7152 * g + 0.0722 * b)]++;
  }
  return hist;
}

/**
 * "Auto": a simple auto-levels suggestion expressed with the existing sliders (no new pixel algorithm).
 * Brightness (a gamma, §9.5 step 2) moves the median luminance to mid-grey; contrast (§9.5 step 3, about 0.5)
 * then stretches the 0.5 %–99.5 % range as far as it goes without clipping either end.
 * Brightness is kept within ±60 and contrast within 0…+60, so the suggestion stays gentle.
 * @param {ArrayLike<number>} hist 256 bins
 * @returns {{brightness:number, contrast:number}}
 */
export function autoLevels(hist) {
  let total = 0;
  for (let i = 0; i < 256; i++) total += hist[i];
  if (!total) return { brightness: 0, contrast: 0 };
  const at = (q) => {
    let acc = 0;
    const want = q * total;
    for (let i = 0; i < 256; i++) { acc += hist[i]; if (acc >= want) return i / 255; }
    return 1;
  };
  const lo = at(0.005), mid = at(0.5), hi = at(0.995);
  let brightness = 0;
  if (mid > 0.02 && mid < 0.98) {
    const gamma = Math.log(0.5) / Math.log(mid); // mid^γ = 0.5
    brightness = Math.max(-60, Math.min(60, Math.round(-100 * Math.log2(gamma))));
  }
  const g = Math.pow(2, -brightness / 100);
  const lo2 = Math.pow(lo, g), hi2 = Math.pow(hi, g);
  const room = Math.min(lo2 < 0.5 ? 0.5 / (0.5 - lo2) : Infinity, hi2 > 0.5 ? 0.5 / (hi2 - 0.5) : Infinity);
  const k = Number.isFinite(room) ? room : 1;
  const contrast = Math.max(0, Math.min(60, Math.floor((k - 1) * 100)));
  return { brightness, contrast };
}

// ---------------------------------------------------------------- Properties summary

const NAMES = { brightness: t('brightness'), contrast: t('contrast'), saturation: t('saturation'), cyan_red: t('cyan/red'), magenta_green: t('magenta/green'), yellow_blue: t('yellow/blue'), red: t('red'), green: t('green'), blue: t('blue') };
const EFFECT_NAMES = { bw: t('black & white'), sepia: t('sepia'), negative: t('negative') };

/** "Adjusted: brightness +10, sepia" / "" when the photo has no adjustment, effect, border or shadow. */
export function summary(el) {
  if (!el) return '';
  const parts = [];
  for (const k of ADJUST_KEYS) {
    const v = Math.round(+el.adjust?.[k] || 0);
    if (v) parts.push(`${NAMES[k]} ${v > 0 ? '+' : '\u2212'}${Math.abs(v)}`);
  }
  if (el.effect && el.effect !== 'none') parts.push(EFFECT_NAMES[el.effect] || el.effect);
  if (el.border && el.border.width > 0) parts.push(t('border {mm} mm', { mm: num(round3(el.border.width)) }));
  if (el.shadow) parts.push(t('shadow'));
  return parts.length ? t('Adjusted: {list}', { list: parts.join(', ') }) : '';
}
