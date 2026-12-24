// Colours. The API sends "#rrggbbaa" (lowercase); hand-written values may also be "#rrggbb",
// "#rgb" or a CSS colour name, so the parser accepts those too.

const NAMES = {
  black: '#000000', white: '#ffffff', red: '#ff0000', green: '#008000', blue: '#0000ff',
  yellow: '#ffff00', cyan: '#00ffff', aqua: '#00ffff', magenta: '#ff00ff', fuchsia: '#ff00ff',
  gray: '#808080', grey: '#808080', silver: '#c0c0c0', maroon: '#800000', olive: '#808000',
  lime: '#00ff00', teal: '#008080', navy: '#000080', purple: '#800080', orange: '#ffa500',
  transparent: '#00000000',
};

const cache = new Map();

/**
 * Parse a colour.
 * @param {string|null|undefined} c
 * @returns {{r:number,g:number,b:number,a:number}|null} channels 0–255, alpha 0–1
 */
export function parseColor(c) {
  if (c == null || c === '') return null;
  if (typeof c !== 'string') return null;
  let hit = cache.get(c);
  if (hit !== undefined) return hit;
  let s = c.trim().toLowerCase();
  if (NAMES[s]) s = NAMES[s];
  hit = null;
  if (s[0] === '#') {
    let hex = s.slice(1);
    if (hex.length === 3 || hex.length === 4) hex = [...hex].map((x) => x + x).join('');
    if (/^[0-9a-f]{6}([0-9a-f]{2})?$/.test(hex)) {
      hit = {
        r: parseInt(hex.slice(0, 2), 16),
        g: parseInt(hex.slice(2, 4), 16),
        b: parseInt(hex.slice(4, 6), 16),
        a: hex.length === 8 ? parseInt(hex.slice(6, 8), 16) / 255 : 1,
      };
    }
  }
  cache.set(c, hit);
  return hit;
}

/** CSS colour string for a format colour; `fallback` when it cannot be parsed. */
export function cssColor(c, fallback = 'transparent') {
  const p = parseColor(c);
  if (!p) return fallback;
  return p.a >= 1 ? `rgb(${p.r},${p.g},${p.b})` : `rgba(${p.r},${p.g},${p.b},${+p.a.toFixed(4)})`;
}

/** True when the colour is absent or fully transparent. */
export function isTransparent(c) {
  const p = parseColor(c);
  return !p || p.a <= 0;
}
