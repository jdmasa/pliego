// Font faces (architecture §5.2, §5.4).
//
// Every face from `project.fonts.faces` is registered as a FontFace under a UNIQUE alias family
// "pf-<id>", with default descriptors. The renderer always asks for exactly that alias with no bold/italic
// keywords, so the browser can never substitute another installed font or synthesise a style on its own.
// Face choice and synthetic styles are done here, following the CSS font-matching algorithm:
//   - italic requested: italic faces if any, otherwise normal faces + synthetic oblique (skew −12°);
//   - weight: 400 → 400, 500, lighter descending, heavier ascending; 700 → ≥700 ascending, then lighter
//     descending; synthetic bold (stroke 0.03 em) when bold is requested and the face is lighter than 600.
// A family with no face at all (e.g. the mock, or a server that could not resolve anything) falls back to
// the CSS family name, so the browser's own font of that name (or sans-serif) is used.

/** @typedef {{asc:number, desc:number, gap:number, ulPos:number, ulThick:number, stPos:number, stThick:number}} EmMetrics */

/** Metrics as fractions of the em, used when a face is unknown (Arial-like). */
export const DEFAULT_METRICS = Object.freeze({ asc: 0.905, desc: 0.212, gap: 0.033, ulPos: -0.106, ulThick: 0.073, stPos: 0.259, stThick: 0.05 });

/** @type {Map<string, {ff: FontFace|null, promise: Promise<boolean>}>} face id → registration */
const registry = new Map();
let version = 0;

/** Increments whenever a face finishes loading; text layouts are cached per version. */
export const fontsVersion = () => version;

/** Alias family for a face id. */
export const faceAlias = (id) => `pf-${id}`;

/**
 * Normalize server metrics (font units) to em fractions (format §9.6: win metrics, hhea fallback).
 * `gap` is the line gap GDI adds below each line (TEXTMETRIC tmExternalLeading), which WPTools and so
 * FotoLibro include in the line pitch: hhea.lineGap minus the part of it the win metrics already cover.
 * @returns {EmMetrics}
 */
export function emMetrics(m) {
  if (!m || !(m.upem > 0)) return DEFAULT_METRICS;
  const u = m.upem;
  let asc = m.win_ascent, desc = m.win_descent;
  const lineGap = Math.max(0, +m.line_gap || 0);
  let gap = lineGap;
  if (!(asc > 0 || desc > 0)) { asc = m.ascender; desc = -(m.descender || 0); }
  else gap = Math.max(0, lineGap - ((asc + Math.abs(desc || 0)) - ((m.ascender || 0) - (m.descender || 0))));
  if (!(asc > 0)) asc = DEFAULT_METRICS.asc * u;
  return {
    asc: asc / u,
    desc: Math.abs(desc || 0) / u,
    gap: gap / u,
    ulPos: (m.underline_position || DEFAULT_METRICS.ulPos * u) / u,
    ulThick: (m.underline_thickness || DEFAULT_METRICS.ulThick * u) / u,
    stPos: (m.strike_position || DEFAULT_METRICS.stPos * u) / u,
    stThick: (m.strike_thickness || DEFAULT_METRICS.stThick * u) / u,
  };
}

/**
 * Resolved font for one (family, bold, italic) request.
 * @typedef {{key:string, family:string, face:any|null, alias:string|null, synthBold:boolean,
 *            synthItalic:boolean, metrics:EmMetrics, missing:boolean}} ResolvedFont
 */

const resolveCache = new WeakMap(); // project → Map

/**
 * Choose the face for a style request.
 * @param {any} project GET /api/projects/{pid} response
 * @param {string} family
 * @param {boolean} bold
 * @param {boolean} italic
 * @returns {ResolvedFont}
 */
export function resolveFont(project, family, bold, italic) {
  let cache = resolveCache.get(project);
  if (!cache) { cache = new Map(); resolveCache.set(project, cache); }
  const key = `${family}|${bold ? 1 : 0}|${italic ? 1 : 0}`;
  let r = cache.get(key);
  if (r) return r;

  const faces = project?.fonts?.faces || [];
  const fam = String(family || '').toLowerCase();
  const info = (project?.fonts?.families || []).find((f) => String(f.family).toLowerCase() === fam);
  let candidates = faces.filter((f) => String(f.family).toLowerCase() === fam);
  let missing = info ? info.status === 'missing' : false;
  if (!candidates.length && info && info.substitute) {
    const sub = String(info.substitute).toLowerCase();
    candidates = faces.filter((f) => String(f.family).toLowerCase() === sub);
  }
  if (!candidates.length && missing) candidates = faces.filter((f) => f.source === 'fallback');

  const face = candidates.length ? matchFace(candidates, bold ? 700 : 400, italic) : null;
  r = {
    key,
    family: family || 'sans-serif',
    face,
    alias: face ? faceAlias(face.id) : null,
    synthBold: !!face && bold && (face.weight || 400) < 600,
    synthItalic: !!face && italic && face.style !== 'italic',
    metrics: face ? emMetrics(face.metrics) : DEFAULT_METRICS,
    missing,
  };
  cache.set(key, r);
  return r;
}

function matchFace(faces, weight, italic) {
  let pool = faces.filter((f) => (f.style === 'italic') === !!italic);
  if (!pool.length) pool = faces;
  const w = (f) => f.weight || 400;
  const order = (f) => {
    const fw = w(f);
    if (weight <= 500) {
      if (fw === weight) return 0;
      if (weight === 400 && fw === 500) return 1;
      if (fw < weight) return 1000 + (weight - fw);
      return 2000 + (fw - weight);
    }
    if (fw >= weight) return fw - weight;
    return 1000 + (weight - fw);
  };
  return pool.slice().sort((a, b) => order(a) - order(b))[0];
}

/**
 * CSS font shorthand to draw/measure with a resolved font at `px` size.
 * For registered faces no weight/style keywords are used (synthetic styles are drawn by the renderer).
 */
export function fontCss(rf, px, bold = false, italic = false) {
  if (rf.alias && registry.get(rf.face.id)?.ok) return `${px}px "${rf.alias}"`;
  const fam = String(rf.family).replace(/["\\]/g, '');
  return `${italic ? 'italic ' : ''}${bold ? 'bold ' : ''}${px}px "${fam}", sans-serif`;
}

/**
 * Register and load faces. Resolves when every face has loaded or failed (failures fall back to CSS).
 * @param {any[]} faces FontFace descriptors from the API
 */
export function loadFaces(faces) {
  // Works in the page (document.fonts) and in a worker (self.fonts), export.md §12 change R2.
  const fontSet = globalThis.document?.fonts ?? /** @type {any} */ (globalThis).fonts;
  if (typeof FontFace === 'undefined' || !fontSet) return Promise.resolve();
  const waits = [];
  for (const f of faces) {
    if (!f || !f.id || !f.url) continue;
    let reg = registry.get(f.id);
    if (!reg) {
      let ff = null;
      try { ff = new FontFace(faceAlias(f.id), `url("${f.url}")`); } catch { ff = null; }
      const entry = { ff, ok: false, promise: Promise.resolve(false) };
      if (ff) {
        fontSet.add(ff);
        entry.promise = ff.load().then(() => { entry.ok = true; version++; return true; },
          (e) => { console.warn('Font face failed to load', f.family, f.url, e); version++; return false; });
      }
      registry.set(f.id, entry);
      reg = entry;
    }
    waits.push(reg.promise);
  }
  return Promise.all(waits);
}

/** Load state of a registered face: true (loaded), false (failed or not registered). */
export function faceLoaded(id) {
  return !!registry.get(id)?.ok;
}

/** Forget the resolved fonts of a project (after the editor added faces of a newly chosen family). */
export function invalidateFonts(project) {
  if (project) resolveCache.delete(project);
  version++;
}
