// Colour adjustments, format §9.5 (normative). Point operations on c ∈ [0,1], in this order:
//   0. Offsets:    R = clamp(R + red/255); G = clamp(G + green/255); B = clamp(B + blue/255)
//                  (additive 8-bit offsets, FotoLibro FrameBox Red/Green/Blue; exact on 8-bit values)
//   1. Balance:    R += 0.15·cyan_red/100; G += 0.15·magenta_green/100; B += 0.15·yellow_blue/100
//   2. Brightness: c = c^γ, γ = 2^(−brightness/100)
//   3. Contrast:   c = (c − 0.5)·(1 + contrast/100) + 0.5
//   4. Saturation: c = Y + (c − Y)·(1 + saturation/100), Y = 0.2126R + 0.7152G + 0.0722B
//   5. Effect:     bw: c = Y; sepia: the CSS sepia(1) matrix; negative: c = 1 − c
//   6. Clamp to [0,1]
// Steps 1–3 are per channel and compiled to three float LUTs; 4–6 run per pixel.
// Our own math, not ctx.filter (architecture §7). Results are cached per (source bitmap, parameters).
// Also: mask alpha extraction (format §5.2 `mask`).

const KEYS = ['brightness', 'contrast', 'saturation', 'cyan_red', 'magenta_green', 'yellow_blue', 'red', 'green', 'blue'];

/** True when the adjustment does nothing. */
export function isIdentity(adjust, effect) {
  if (effect && effect !== 'none') return false;
  if (!adjust) return true;
  return KEYS.every((k) => !adjust[k]);
}

export function adjustKey(adjust, effect) {
  return KEYS.map((k) => +(adjust?.[k] || 0)).join(',') + '|' + (effect || 'none');
}

function makeCanvas(w, h) {
  if (typeof OffscreenCanvas !== 'undefined') return new OffscreenCanvas(w, h);
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  return c;
}

/** Build the three per-channel LUTs (steps 0–3), as floats (no clamping between steps 1 and 6). */
export function buildLuts(adjust) {
  const a = adjust || {};
  const bal = [0.15 * (a.cyan_red || 0) / 100, 0.15 * (a.magenta_green || 0) / 100, 0.15 * (a.yellow_blue || 0) / 100];
  const off = [+(a.red || 0), +(a.green || 0), +(a.blue || 0)];
  const gamma = Math.pow(2, -(a.brightness || 0) / 100);
  const k = 1 + (a.contrast || 0) / 100;
  return bal.map((b, ch) => {
    const lut = new Float32Array(256);
    for (let i = 0; i < 256; i++) {
      // Step 0: additive offset in 8-bit levels, clamped (out = clamp(in + v, 0, 255)).
      let c = Math.min(255, Math.max(0, i + off[ch])) / 255;
      c += b;
      // c^γ is undefined for c < 0: negative values are taken as 0 before the power.
      c = Math.pow(Math.max(0, c), gamma);
      c = (c - 0.5) * k + 0.5;
      lut[i] = c;
    }
    return lut;
  });
}

/** Apply §9.5 to one RGBA pixel buffer in place. */
export function adjustPixels(data, adjust, effect) {
  const [lr, lg, lb] = buildLuts(adjust);
  const sat = 1 + ((adjust && adjust.saturation) || 0) / 100;
  const eff = effect || 'none';
  for (let i = 0; i < data.length; i += 4) {
    let r = lr[data[i]], g = lg[data[i + 1]], b = lb[data[i + 2]];
    if (sat !== 1) {
      const Y = 0.2126 * r + 0.7152 * g + 0.0722 * b;
      r = Y + (r - Y) * sat; g = Y + (g - Y) * sat; b = Y + (b - Y) * sat;
    }
    if (eff === 'bw') {
      r = g = b = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    } else if (eff === 'sepia') {
      const R = 0.393 * r + 0.769 * g + 0.189 * b;
      const G = 0.349 * r + 0.686 * g + 0.168 * b;
      const B = 0.272 * r + 0.534 * g + 0.131 * b;
      r = R; g = G; b = B;
    } else if (eff === 'negative') {
      r = 1 - r; g = 1 - g; b = 1 - b;
    }
    data[i] = r <= 0 ? 0 : r >= 1 ? 255 : Math.round(r * 255);
    data[i + 1] = g <= 0 ? 0 : g >= 1 ? 255 : Math.round(g * 255);
    data[i + 2] = b <= 0 ? 0 : b >= 1 ? 255 : Math.round(b * 255);
  }
}

const adjustCache = new WeakMap();

/**
 * The adjusted version of a bitmap (cached). Returns the source itself when the adjustment is the identity.
 * @param {CanvasImageSource & {width:number,height:number}} src
 */
export function adjusted(src, adjust, effect) {
  if (!src || isIdentity(adjust, effect)) return src;
  const key = adjustKey(adjust, effect);
  let m = adjustCache.get(src);
  if (!m) { m = new Map(); adjustCache.set(src, m); }
  let out = m.get(key);
  if (out) return out;
  const c = makeCanvas(src.width, src.height);
  const ctx = c.getContext('2d', { willReadFrequently: true });
  ctx.drawImage(src, 0, 0);
  try {
    const img = ctx.getImageData(0, 0, c.width, c.height);
    adjustPixels(img.data, adjust, effect);
    ctx.putImageData(img, 0, 0);
  } catch (e) {
    console.warn('Adjustments could not be applied', e);
  }
  if (m.size > 4) m.delete(m.keys().next().value);
  m.set(key, c);
  return c;
}

const maskCache = new WeakMap();

/**
 * Alpha mask from a mask image: a file with alpha uses its alpha, otherwise its luminance. White/opaque =
 * visible. The result is a canvas whose alpha channel holds the mask (colour channels black).
 */
export function maskAlpha(src, invert = false) {
  if (!src) return null;
  let m = maskCache.get(src);
  if (!m) { m = {}; maskCache.set(src, m); }
  const k = invert ? 'inv' : 'norm';
  if (m[k]) return m[k];
  const c = makeCanvas(src.width, src.height);
  const ctx = c.getContext('2d', { willReadFrequently: true });
  ctx.drawImage(src, 0, 0);
  try {
    const img = ctx.getImageData(0, 0, c.width, c.height);
    const d = img.data;
    let hasAlpha = false;
    for (let i = 3; i < d.length; i += 4) if (d[i] < 255) { hasAlpha = true; break; }
    for (let i = 0; i < d.length; i += 4) {
      let a = hasAlpha ? d[i + 3] : Math.round(0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]);
      if (invert) a = 255 - a;
      d[i] = d[i + 1] = d[i + 2] = 0;
      d[i + 3] = a;
    }
    ctx.putImageData(img, 0, 0);
  } catch (e) {
    console.warn('Mask could not be read', e);
  }
  m[k] = c;
  return c;
}
