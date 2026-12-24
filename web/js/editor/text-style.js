// Box-wide text style changes (editor.md §11.11): a change applies to every run and every paragraph `style` of
// the box; the panel shows the common value or "Mixed". Pure functions (used by Properties and the tests).

export const MIXED = Symbol('mixed');

/** Every style holder of a text box: the paragraphs' `style` and every run. */
function holders(el) {
  const out = [];
  for (const p of el.text || []) {
    if (p.runs && p.runs.length) out.push(...p.runs);
    else if (p.style) out.push(p.style);
  }
  return out;
}

/** The common value of a style key, MIXED, or undefined when the box has no text. */
export function commonStyle(el, key) {
  let v;
  let first = true;
  for (const r of holders(el)) {
    const x = r[key] ?? null;
    if (first) { v = x; first = false; } else if (x !== v) return MIXED;
  }
  return first ? undefined : v;
}

/** The common paragraph alignment, or MIXED. */
export function commonAlign(el) {
  const vals = new Set((el.text || []).map((p) => p.align || 'left'));
  if (!vals.size) return 'left';
  return vals.size === 1 ? [...vals][0] : MIXED;
}

/** A new element with `key` = `value` on every run and paragraph style. */
export function setTextStyle(el, key, value) {
  const text = (el.text || []).map((p) => ({
    ...p,
    style: { ...(p.style || {}), [key]: value },
    runs: (p.runs || []).map((r) => (r[key] === value ? r : { ...r, [key]: value })),
  }));
  return { ...el, text };
}

/** A new element with every paragraph aligned. */
export function setTextAlign(el, align) {
  return { ...el, text: (el.text || []).map((p) => (p.align === align ? p : { ...p, align })) };
}

/** '#rrggbbaa' (or '#rgb', '#rrggbb') → '#rrggbbaa' lowercase, or null when it is not a colour. */
export function normHex(s) {
  let t = String(s || '').trim().toLowerCase();
  if (!t.startsWith('#')) t = `#${t}`;
  if (/^#[0-9a-f]{3}$/.test(t)) t = `#${t[1]}${t[1]}${t[2]}${t[2]}${t[3]}${t[3]}`;
  if (/^#[0-9a-f]{6}$/.test(t)) return `${t}ff`;
  if (/^#[0-9a-f]{8}$/.test(t)) return t;
  return null;
}

/** '#rrggbbaa' → '#rrggbb' for <input type=color>. */
export const hex6 = (c) => (typeof c === 'string' && /^#[0-9a-f]{6}/i.test(c) ? c.slice(0, 7).toLowerCase() : '#000000');

/** What the hex field shows: '#rrggbb' when opaque, else '#rrggbbaa'. */
export const showHex = (c) => (typeof c !== 'string' ? '' : /ff$/i.test(c) && c.length === 9 ? c.slice(0, 7) : c);
