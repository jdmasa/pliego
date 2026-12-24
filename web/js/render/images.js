// Image cache for the renderer (architecture §6: images.js).
//
// Bitmaps come from GET /api/projects/{pid}/display/{path}?max=N, which always returns UPRIGHT pixels
// (EXIF orientation applied by the server) in a browser-decodable format. One store per project is shared
// by the canvas, the navigator thumbnails and the preview, so a bitmap is fetched once.
// For each path the store keeps the bitmaps it has loaded per size bucket and hands out the smallest
// loaded one that is at least as large as needed (or the largest available while a better one loads).

import { api, rawFetch } from '../api.js';

export const BUCKETS = [256, 512, 1024, 2048, 4096];

/**
 * The `max` to request for a picture whose longest side must be `needPx` device px.
 * 0 (= full size) when the need exceeds the largest bucket or reaches the original's longest side.
 * @param {number} needPx
 * @param {number} [fullLongest] upright longest side of the original, if known
 * @param {number} [cap] largest bucket allowed (thumbnails use 512)
 */
export function bucketFor(needPx, fullLongest = Infinity, cap = Infinity) {
  const need = Math.max(1, Math.ceil(needPx));
  for (const b of BUCKETS) {
    if (b > cap) break;
    if (b >= need) return b >= fullLongest ? 0 : b;
  }
  if (cap !== Infinity) {
    const top = BUCKETS.filter((b) => b <= cap).pop() || BUCKETS[0];
    return top >= fullLongest ? 0 : top;
  }
  return 0;
}

const size = (max) => (max === 0 ? Infinity : max);

export class ImageStore {
  /**
   * @param {string} pid
   * @param {{lossless?: boolean}} [opts] lossless: ask the server for lossless (PNG) derivatives
   *   (`&lossless=1`, print export, export.md §12 change R3)
   */
  constructor(pid, opts = {}) {
    this.pid = pid;
    this.lossless = !!opts.lossless;
    /** @type {Map<string, {loaded: Map<number, ImageBitmap|HTMLCanvasElement>, loads: Map<number, Promise<any>>, error: any}>} */
    this.entries = new Map();
    /** @type {Set<(path:string)=>void>} */
    this.listeners = new Set();
  }

  _entry(path) {
    let e = this.entries.get(path);
    if (!e) { e = { loaded: new Map(), loads: new Map(), error: null }; this.entries.set(path, e); }
    return e;
  }

  /** Call `fn(path)` whenever a bitmap finishes loading. Returns an unsubscribe function. */
  onLoad(fn) { this.listeners.add(fn); return () => this.listeners.delete(fn); }

  /**
   * Ensure a bitmap of at least bucket `max` is loaded (or being loaded). Resolves to the bitmap or null.
   * @param {string} path
   * @param {number} max 0 = full size
   */
  request(path, max) {
    const e = this._entry(path);
    // Already satisfied by a loaded bitmap of that size or larger?
    for (const [m, bmp] of e.loaded) if (size(m) >= size(max)) return Promise.resolve(bmp);
    for (const [m, p] of e.loads) if (size(m) >= size(max)) return p;
    if (e.error && e.error.permanent) return Promise.resolve(null);
    const p = this._load(path, max).then((bmp) => {
      e.loads.delete(max);
      if (bmp) {
        e.loaded.set(max, bmp);
        e.error = null;
        for (const fn of this.listeners) { try { fn(path); } catch (err) { console.error(err); } }
      }
      return bmp;
    }, (err) => {
      e.loads.delete(max);
      e.error = err;
      console.warn('Image failed to load', path, err && err.message);
      return null;
    });
    e.loads.set(max, p);
    return p;
  }

  async _load(path, max) {
    let src = api.displayUrl(this.pid, path, max);
    if (this.lossless) src += `${src.includes('?') ? '&' : '?'}lossless=1`;
    const res = await rawFetch(src);
    if (!res.ok) {
      const err = new Error(`${res.status} ${res.statusText}`);
      /** @type {any} */ (err).status = res.status;
      /** @type {any} */ (err).permanent = res.status === 404 || res.status === 415 || res.status === 403;
      throw err;
    }
    const blob = await res.blob();
    if (typeof createImageBitmap === 'function') {
      try {
        return await createImageBitmap(blob, { imageOrientation: 'none', premultiplyAlpha: 'default', colorSpaceConversion: 'default' });
      } catch { /* fall through to <img> decoding */ }
    }
    const url = URL.createObjectURL(blob);
    try {
      const img = new Image();
      img.src = url;
      await img.decode();
      const c = document.createElement('canvas');
      c.width = img.naturalWidth; c.height = img.naturalHeight;
      c.getContext('2d').drawImage(img, 0, 0);
      return c;
    } finally {
      URL.revokeObjectURL(url);
    }
  }

  /**
   * Best loaded bitmap for a need: the smallest loaded ≥ max, else the largest loaded, else null.
   * @param {string} path
   * @param {number} [max]
   */
  best(path, max = 0) {
    const e = this.entries.get(path);
    if (!e || !e.loaded.size) return null;
    let best = null, bestSize = Infinity, largest = null, largestSize = -1;
    for (const [m, bmp] of e.loaded) {
      const s = size(m);
      if (s >= size(max) && s < bestSize) { best = bmp; bestSize = s; }
      if (s > largestSize) { largest = bmp; largestSize = s; }
    }
    return best || largest;
  }

  /** True when loading this path failed for good (missing, forbidden, undecodable). */
  failed(path) {
    const e = this.entries.get(path);
    return !!(e && e.error && !e.loaded.size && !e.loads.size);
  }

  /** The last load error for a path, if any. */
  error(path) { return this.entries.get(path)?.error || null; }

  /** Free every loaded bitmap (print export: one store per render, disposed after it). */
  dispose() {
    for (const e of this.entries.values()) {
      for (const bmp of e.loaded.values()) {
        try { if (bmp && typeof (/** @type {any} */ (bmp)).close === 'function') /** @type {any} */ (bmp).close(); } catch { /* ignore */ }
      }
      e.loaded.clear();
    }
    this.entries.clear();
    this.listeners.clear();
  }
}

const mediaCache = new WeakMap();
/** Map path → Media entry of a project. */
export function mediaIndex(project) {
  let m = mediaCache.get(project);
  if (!m) {
    m = new Map((project?.media || []).map((x) => [x.path, x]));
    mediaCache.set(project, m);
  }
  return m;
}

/** Forget the cached path → Media index of a project (after an upload added an entry; editor.md §10.6). */
export function invalidateMedia(project) {
  if (project) mediaCache.delete(project);
}
