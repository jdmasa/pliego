// Editor units (editor.md §10.5): lengths are stored in mm and shown in cm with up to 2 decimals; the user
// may type a comma or a point ("2,5" = "2.5"). Degrees with one decimal, opacity in % (0–100).

import { num } from '../i18n.js';

/** Round to `d` decimals, turning -0 into 0. */
export function round(v, d = 3) {
  const k = 10 ** d;
  const r = Math.round(v * k) / k;
  return Object.is(r, -0) ? 0 : r;
}

/** Round a length or angle to 0.001 (the stored precision). */
export const r3 = (v) => round(v, 3);
/** Round zoom / focus / opacity to 4 decimals. */
export const r4 = (v) => round(v, 4);

/**
 * Parse a number the user typed: "2,5", "2.5", " -3 ", "2,5 cm". Returns NaN when it is not a number.
 * @param {string|number} s
 */
export function parseNum(s) {
  if (typeof s === 'number') return s;
  const t = String(s ?? '').trim().replace(/\s*(cm|mm|pt|°|%)$/i, '').replace(',', '.');
  if (!/^[-+]?(\d+\.?\d*|\.\d+)$/.test(t)) return NaN;
  return +t;
}

/** cm text (as typed) → mm, NaN when invalid. */
export const cmToMm = (s) => { const v = parseNum(s); return Number.isFinite(v) ? v * 10 : NaN; };

/** mm → cm text with up to 2 decimals ("2.5", "12", "-0.35"). */
export function fmtCm(mm) {
  if (typeof mm !== 'number' || !Number.isFinite(mm)) return '';
  return num(round(mm / 10, 2));
}

/** A number for a field with up to `d` decimals. */
export function fmtNum(v, d = 1) {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '';
  return num(round(v, d));
}

/** Normalise an angle to (−180, 180]. */
export function normAngle(deg) {
  let a = ((+deg || 0) % 360 + 360) % 360;
  if (a > 180) a -= 360;
  return a === -180 ? 180 : (Object.is(a, -0) ? 0 : a);
}
