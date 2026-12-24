// Interface language (docs/i18n.md). Catalan is the default; English is the source language.
// Texts are written in English in the code and wrapped in t(); the Catalan dictionaries map the
// English text to Catalan. A text with no Catalan entry is shown in English.
//
//   t('Save as layout\u2026')
//   t('{n} photos in {name}', { n: 3, name })          // placeholders: {name}
//   tn(n, '{n} photo', '{n} photos')                    // plural: n === 1 → first form
//   num(20.5, 1) → "20,5" in Catalan, "20.5" in English
//
// The language is read once when the page loads; changing it reloads the page.

import CA from './i18n/ca.js';

export const LANGS = [
  { id: 'ca', label: 'Català' },
  { id: 'en', label: 'English' },
];
export const DEFAULT_LANG = 'ca';
const KEY = 'pliego.lang';
const DICTS = { ca: CA };

function readLang() {
  try {
    const v = localStorage.getItem(KEY);
    if (LANGS.some((l) => l.id === v)) return v;
  } catch { /* storage blocked */ }
  return DEFAULT_LANG;
}

const lang = readLang();
if (typeof document !== 'undefined') document.documentElement.lang = lang;

/** The interface language: 'ca' or 'en'. */
export function getLang() { return lang; }

/** Change the language and reload the page (nothing unsaved may be open: callers check). */
export function setLang(id, { reload = true } = {}) {
  if (!LANGS.some((l) => l.id === id)) return;
  localStorage.setItem(KEY, id);
  if (reload && id !== lang) location.reload();
}

/** Locale for Intl / toLocaleString. */
export function locale() { return lang === 'ca' ? 'ca-ES' : 'en-GB'; }

/**
 * A number for display: decimal comma in Catalan. `digits` = fixed decimals (default: as is).
 * @param {number} x @param {number} [digits]
 */
export function num(x, digits) {
  if (typeof x !== 'number' || !isFinite(x)) return String(x);
  const s = digits == null ? String(x) : x.toFixed(digits);
  return lang === 'ca' ? s.replace('.', ',') : s;
}

/**
 * Translate an English text. Placeholders {name} are filled from `vars` (numbers through num()).
 * @param {string} en @param {Record<string, any>} [vars]
 */
export function t(en, vars) {
  let s = (lang !== 'en' && DICTS[lang]?.[en]) || en;
  if (vars) s = s.replace(/\{(\w+)\}/g, (m, k) => (k in vars ? (typeof vars[k] === 'number' ? num(vars[k]) : String(vars[k])) : m));
  return s;
}

/**
 * Plural: `one` when n === 1, else `other`; {n} is filled in.
 * @param {number} n @param {string} one @param {string} other @param {Record<string, any>} [vars]
 */
export function tn(n, one, other, vars) {
  return t(n === 1 ? one : other, { n, ...(vars || {}) });
}
