// Plain-colour backgrounds (docs/backgrounds.md): the palette, hex validation, recent colours and the
// background commands. Pure: no DOM; the drawer tab (drawer-backgrounds.js) and the Properties panel use it.
//
// The format already has everything needed (project-format.md §5.6): a spread `background` is one Fill
// ({mode:'whole', fill}) or one Fill per page / cover panel ({mode:'split', left, right} or back/spine/front,
// wrap covers only), and `book.defaults.background` is used where a spread says nothing.
// Background images, gradients and patterns arrive later: they are other Fill kinds and go through the same
// commands (withFill / backgroundCommand take any Fill object); only the colour helpers are colour-only.

import { t } from '../i18n.js';

/** The palette: whites and creams, greys, black, soft pastels, a few deep tones. */
export const PALETTE = [
  { group: t('Whites'), colours: [[t('White'), '#ffffff'], [t('Snow'), '#fafaf7'], [t('Ivory'), '#fbf8ef'], [t('Cream'), '#f6efdf'], [t('Linen'), '#f3ebe0'], [t('Sand'), '#e9dfcb']] },
  { group: t('Greys'), colours: [[t('Mist'), '#f1f2f3'], [t('Light grey'), '#e3e4e6'], [t('Silver'), '#c9cbce'], [t('Grey'), '#8e9196'], [t('Charcoal'), '#3b3d41'], [t('Black'), '#000000']] },
  { group: t('Pastels'), colours: [[t('Blush'), '#f8dede'], [t('Peach'), '#fbe3cf'], [t('Butter'), '#fbf1c7'], [t('Mint'), '#dcefe2'], [t('Sky'), '#dbe9f6'], [t('Lavender'), '#e6e0f3']] },
  { group: t('Deep'), colours: [[t('Navy'), '#1f2f4d'], [t('Forest'), '#24452f'], [t('Wine'), '#5c1f2b'], [t('Terracotta'), '#a5533a'], [t('Ochre'), '#b8862b'], [t('Slate'), '#3e4c59']] },
];

/** Every palette colour as {name, hex}. */
export const PALETTE_FLAT = PALETTE.flatMap((g) => g.colours.map(([name, hex]) => ({ name, hex })));

/**
 * Validate a typed hex colour. Accepts "#rgb", "#rrggbb", with or without "#", any case, spaces around.
 * Backgrounds are opaque, so alpha forms are refused.
 * @returns {string|null} "#rrggbb" in lower case, or null when it is not a colour
 */
export function parseHex(input) {
  const s = String(input ?? '').trim().replace(/^#/, '').toLowerCase();
  if (/^[0-9a-f]{6}$/.test(s)) return `#${s}`;
  if (/^[0-9a-f]{3}$/.test(s)) return `#${s[0]}${s[0]}${s[1]}${s[1]}${s[2]}${s[2]}`;
  return null;
}

/** A colour Fill object as the API sends it (opaque "#rrggbbaa"). */
export const colourFill = (hex) => ({ kind: 'color', color: `${parseHex(hex)}ff` });

/** "#rrggbb" of a colour Fill (or a colour string); null for image/gradient fills and transparent colours. */
export function colourOf(fill) {
  if (fill == null) return null;
  const c = typeof fill === 'string' ? fill : fill.kind === 'color' || (!fill.kind && fill.color) ? fill.color : null;
  if (typeof c !== 'string') return null;
  const s = c.trim().toLowerCase();
  if (/^#[0-9a-f]{8}$/.test(s)) return s.endsWith('00') ? null : s.slice(0, 7);
  return parseHex(s);
}

/** The book's default background colour ("#rrggbb"; white when unset or not a colour). */
export const bookDefault = (project) => colourOf(project?.book?.defaults?.background) || '#ffffff';

/**
 * The parts a background may be split into on this spread (format §5.6 and the save validation):
 * ['left','right'] on a two-page double page, ['back','spine','front'] on a wrap cover, else [].
 */
export function partsFor(info, project) {
  if (!info) return [];
  if (info.type === 'pages') return (info.pages || []).length === 2 ? ['left', 'right'] : [];
  if (info.type === 'cover' && project?.book?.cover?.layout === 'wrap' && (info.pages || []).length === 3) return ['back', 'spine', 'front'];
  return [];
}

export const PART_LABELS = { left: t('Left page'), right: t('Right page'), back: t('Back cover'), spine: t('Spine'), front: t('Front cover') };

/** The Fill shown on `part` ('whole' = the spread as a whole: the whole fill, or the first part of a split). */
export function fillAt(bg, part, defaultFill) {
  if (!bg) return defaultFill;
  if (bg.mode !== 'split') return bg.fill ?? defaultFill;
  if (part === 'whole') return ['left', 'right', 'back', 'spine', 'front'].map((k) => bg[k]).find(Boolean) ?? defaultFill;
  return bg[part] ?? defaultFill;
}

/** Colour shown on a part, or null when that part is not a plain colour (image, gradient) or is mixed. */
export function colourAt(bg, part, parts, defHex) {
  if (part === 'whole' && bg?.mode === 'split') {
    const cs = parts.map((p) => colourOf(bg[p] ?? colourFill(defHex)));
    return cs.length && cs.every((c) => c && c === cs[0]) ? cs[0] : null;
  }
  return colourOf(fillAt(bg, part, colourFill(defHex)));
}

/** True when two Fills are the same (deep compare of the plain objects). */
const sameFill = (a, b) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
export const sameBackground = (a, b) => sameFill(a, b);

/**
 * The background after putting `fill` on `target` ('whole' or a part name from partsFor()).
 * Never mutates `bg`. A split whose parts all end up the same plain colour collapses to a whole background
 * (one key in YAML instead of two or three).
 * @param {any} bg current background ({mode:'whole', fill} | {mode:'split', …} | null)
 * @param {string} target
 * @param {any} fill a Fill object (a colour now; images / patterns later)
 * @param {string[]} parts partsFor(info)
 * @param {string} defHex book default colour
 */
export function withFill(bg, target, fill, parts, defHex) {
  if (target === 'whole' || !parts.includes(target)) {
    const out = { mode: 'whole', fill: structuredClone(fill) };
    if (bg && bg.mode === 'whole') for (const k of Object.keys(bg)) if (!(k in out)) out[k] = structuredClone(bg[k]);
    return out;
  }
  const out = { mode: 'split' };
  // Unknown keys of a split background are kept (format §7.1).
  if (bg && bg.mode === 'split') for (const k of Object.keys(bg)) out[k] = structuredClone(bg[k]);
  for (const p of parts) if (!out[p]) out[p] = structuredClone(bg && bg.mode === 'whole' && bg.fill ? bg.fill : colourFill(defHex));
  out[target] = structuredClone(fill);
  const extra = Object.keys(out).filter((k) => k !== 'mode' && !parts.includes(k));
  const cs = parts.map((p) => colourOf(out[p]));
  if (!extra.length && cs.every((c) => c && c === cs[0]) && parts.every((p) => sameFill(out[p], out[parts[0]]))) {
    return { mode: 'whole', fill: out[parts[0]] };
  }
  return out;
}

/**
 * One undo step that sets the background of one or more spreads.
 * @param {{label:string, changes:{sid:string, before:any, after:any}[], sid?:string|null}} o
 */
export function backgroundCommand({ label, changes, sid = null }) {
  const put = (store, which) => {
    for (const c of changes) {
      const sp = store.doc(c.sid)?.spread;
      if (!sp) continue;
      const v = c[which];
      if (v == null) delete sp.background; else sp.background = structuredClone(v);
      store.changed(c.sid, null);
    }
  };
  return {
    kind: 'background', label, sid: sid ?? changes[0]?.sid ?? null, files: changes.map((c) => c.sid),
    selBefore: [], selAfter: [],
    do(store) { put(store, 'after'); },
    undo(store) { put(store, 'before'); },
  };
}

/**
 * The changes that put `fill` on `target` of each spread in `sids` (spreads already like that are left out,
 * so their files are not saved again).
 * @param {any} store DocStore
 * @param {string[]} sids
 * @param {string} target 'whole' or a part name
 * @param {any} fill
 */
export function changesFor(store, sids, target, fill) {
  const defHex = bookDefault(store.project);
  const out = [];
  for (const sid of sids) {
    const doc = store.doc(sid);
    if (!doc?.spread) continue;
    const before = doc.spread.background ?? null;
    const after = withFill(before, target, fill, partsFor(doc.info, store.project), defHex);
    const effBefore = before ?? { mode: 'whole', fill: colourFill(defHex) };
    if (sameFill(effBefore, after)) continue;
    out.push({ sid, before, after });
  }
  return out;
}

/**
 * "Use as the book's default": sets book.defaults.background. Pages that have no colour of their own follow
 * the default (format §5.6: an omitted background takes defaults.background), so they change too, and so do
 * new pages. In memory the server gives every spread an explicit background (the default filled in), so the
 * spreads showing the old default colour are updated in memory as well, without saving them: their files say
 * nothing and keep saying nothing (docs/backgrounds.md §3).
 * @param {any} store DocStore
 * @param {string} hex new default "#rrggbb"
 */
export function bookDefaultCommand(store, hex) {
  const book = store.project.book || (store.project.book = {});
  const oldHex = bookDefault(store.project);
  const oldFill = colourFill(oldHex), newFill = colourFill(hex);
  const beforeDefaults = structuredClone(book.defaults ?? null);
  const follow = []; // [sid, before, after] spreads showing the old default
  for (const sid of store.order()) {
    const sp = store.doc(sid)?.spread;
    if (!sp) continue;
    const bg = sp.background;
    let after = null;
    if (!bg) continue;
    if (bg.mode === 'split') {
      after = { ...bg };
      let any = false;
      for (const k of ['left', 'right', 'back', 'spine', 'front']) if (bg[k] && colourOf(bg[k]) === oldHex && sameFill(bg[k], oldFill)) { after[k] = newFill; any = true; }
      if (!any) after = null;
    } else if (sameFill(bg.fill, oldFill) && Object.keys(bg).length === 2) {
      after = { mode: 'whole', fill: newFill };
    }
    if (after) follow.push([sid, structuredClone(bg), after]);
  }
  const put = (which) => {
    book.defaults = which === 'after' ? { ...(beforeDefaults || {}), background: `${hex}ff` } : structuredClone(beforeDefaults);
    if (book.defaults == null) delete book.defaults;
    for (const [sid, b, a] of follow) {
      const sp = store.doc(sid)?.spread;
      if (sp) sp.background = structuredClone(which === 'after' ? a : b);
      store.refreshed(sid, 'background');
    }
    store.changed('book', null);
  };
  return {
    kind: 'book-default', label: t('Book background colour'), sid: null, files: ['book'], selBefore: [], selAfter: [],
    following: follow.map(([sid]) => sid),
    do() { put('after'); },
    undo() { put('before'); },
  };
}

// ------------------------------------------------------------------ recent colours

const RECENT_KEY = 'pliego.recentColours';
export const RECENT_MAX = 12;

/**
 * Recent colours, per user (this browser's localStorage, shared by every book): most recent first.
 * @param {Storage} [storage]
 */
export function recentColours(storage = globalThis.localStorage) {
  try {
    const v = JSON.parse(storage?.getItem(RECENT_KEY) || '[]');
    return Array.isArray(v) ? v.map(parseHex).filter(Boolean).slice(0, RECENT_MAX) : [];
  } catch { return []; }
}

/** Put a colour first in the recent list (no duplicates, at most RECENT_MAX). Returns the new list. */
export function addRecent(hex, storage = globalThis.localStorage) {
  const c = parseHex(hex);
  if (!c) return recentColours(storage);
  const list = [c, ...recentColours(storage).filter((x) => x !== c)].slice(0, RECENT_MAX);
  try { storage?.setItem(RECENT_KEY, JSON.stringify(list)); } catch { /* private mode: keep it for this call only */ }
  return list;
}

/** Plain colours used by the book's backgrounds (most used first): "In this book". */
export function bookColours(store) {
  const n = new Map();
  for (const sid of store.order()) {
    const bg = store.doc(sid)?.spread?.background;
    if (!bg) continue;
    const fills = bg.mode === 'split' ? ['left', 'right', 'back', 'spine', 'front'].map((k) => bg[k]).filter(Boolean) : [bg.fill];
    for (const f of fills) { const c = colourOf(f); if (c) n.set(c, (n.get(c) || 0) + 1); }
  }
  return [...n.entries()].sort((a, b) => b[1] - a[1]).map(([c]) => c);
}
