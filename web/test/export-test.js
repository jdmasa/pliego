// Print-export checks (export.md §13.2): the worked examples of §7 against the reference planner
// (web/dev/mock-export-plan.js, the mirror of the Go planner used by the mock), cover pieces, preflight
// rules, renderer change R1, banded rendering = one-shot rendering, cover pieces joined = one-image cover,
// worker = page, fonts load in the worker, and the export loop against the mock job API.
// Called from test.js: await (await import('./export-test.js')).run(check)

import { PRESETS, mmPx, spineFor, mapSpread, mapCover, coverPieces, buildPlan, normalizeSettings } from '../dev/mock-export-plan.js';
import { backgroundParts } from '../js/render/fill.js';
import { ImageStore } from '../js/render/images.js';
import { renderBand, bandHeight, exportProject } from '../js/export/band-render.js';
import { validatePlan, piecesStitch, runExport } from '../js/export/export-core.js';
import { overflowItems, browserChecks, measureBoxItems } from '../js/export/preflight-browser.js';
import { ExportRunner } from '../js/export/export-runner.js';
import { suggestPreset, groupKey, sortItems, earlierDetails } from '../js/export/export-dialog.js';

const near = (a, b, eps = 0.006) => Math.abs(a - b) <= eps;
const T = (k, x, vx) => k * (x - vx);

function photo(id, x, y, w, h, extra = {}) {
  return { type: 'photo', id, x, y, w, h, rotation: 0, hidden: false, render: 'live', baked: null, _origin: [0, 0], src: null, fit: 'fill', zoom: 1, focus: [0.5, 0.5], ...extra };
}
function text(id, x, y, w, h, extra = {}) {
  return { type: 'text', id, x, y, w, h, rotation: 0, hidden: false, render: 'live', baked: null, _origin: [0, 0], padding: [0, 0, 0, 0], text: [], ...extra };
}

/** Compare two ImageData: {max, diffPx, ratio identical}. */
function compare(a, b) {
  if (a.width !== b.width || a.height !== b.height) return { max: 255, same: 0, size: false };
  const d1 = a.data, d2 = b.data;
  let max = 0, diffPx = 0, big = 0;
  for (let i = 0; i < d1.length; i += 4) {
    const m = Math.max(Math.abs(d1[i] - d2[i]), Math.abs(d1[i + 1] - d2[i + 1]), Math.abs(d1[i + 2] - d2[i + 2]), Math.abs(d1[i + 3] - d2[i + 3]));
    if (m) { diffPx++; if (m > max) max = m; if (m > 8) big++; }
  }
  return { max, same: 1 - diffPx / (d1.length / 4), big: big / (d1.length / 4), size: true };
}

/** Stack bands (ImageData list) into one ImageData. */
function stack(bands, W) {
  const H = bands.reduce((a, b) => a + b.height, 0);
  const out = new ImageData(W, H);
  let off = 0;
  for (const b of bands) { out.data.set(b.data, off); off += b.data.length; }
  return out;
}

/** Cut columns [x, x + w) of an ImageData. */
function cutColumns(img, x, w) {
  const out = new ImageData(w, img.height);
  for (let y = 0; y < img.height; y++) out.data.set(img.data.subarray((y * img.width + x) * 4, (y * img.width + x + w) * 4), y * w * 4);
  return out;
}
/** Join ImageData side by side. */
function joinColumns(parts) {
  const W = parts.reduce((a, p) => a + p.width, 0), H = parts[0].height;
  const out = new ImageData(W, H);
  for (let y = 0; y < H; y++) {
    let x = 0;
    for (const p of parts) { out.data.set(p.data.subarray(y * p.width * 4, (y + 1) * p.width * 4), (y * W + x) * 4); x += p.width; }
  }
  return out;
}

export async function run(check) {
  const { mockFetch } = await import('../dev/mock-api.js');
  const getJSON = async (u, init) => { const r = await mockFetch(u, init); return { status: r.status, body: r.status === 204 ? null : await r.json() }; };
  const post = (u, body) => getJSON(u, { method: 'POST', headers: { 'X-Pliego-Request': 'export', 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const mockStore = (pid) => {
    const st = new ImageStore(pid, { lossless: true });
    st._load = async (path) => {
      const r = await mockFetch(`/api/projects/${pid}/display/${path}`);
      if (!r.ok) { const e = new Error(String(r.status)); /** @type {any} */ (e).permanent = true; throw e; }
      return createImageBitmap(await r.blob());
    };
    return st;
  };
  const P = (id) => PRESETS.presets.find((p) => p.id === id);
  const FL = P('fotoprix-fotolibro-20x15').product, PB = P('fotoprix-probook-21x21').product;

  // ---------------------------------------------------------------- R1: backgrounds fill bleed_box
  {
    const base = { type: 'pages', trim: [380, 190], bleed: 3, pages: [{ rect: [0, 0, 190, 190] }, { rect: [190, 0, 190, 190] }] };
    const same = backgroundParts({ ...base, bleed_box: [-3, -3, 386, 196] });
    check('R1: ordinary spread unchanged (bleed_box = trim ± bleed)', same.left.join() === '-3,-3,193,196' && same.right.join() === '190,-3,193,196', JSON.stringify(same));
    const v = backgroundParts({ ...base, bleed_box: [-13.762, -3, 407.525, 196] });
    check('R1: split background extends to the mapped canvas V', near(v.left[0], -13.762, 1e-9) && near(v.right[0] + v.right[2], 393.763, 1e-6) && v.left[1] === -3, JSON.stringify(v));
  }

  // ---------------------------------------------------------------- §3.4 sizes, spine
  check('px: Fotolibro inner 4724 × 1772, cover 26 p 5020 × 1807', mmPx(400, 300) === 4724 && mmPx(150, 300) === 1772 && mmPx(425, 300) === 5020 && mmPx(153, 300) === 1807);
  check('px: ProBook inner 4961 × 2386, cover 50 p 5513 × 2463', mmPx(420, 300) === 4961 && mmPx(202, 300) === 2386 && mmPx(466.8, 300) === 5513 && mmPx(208.5, 300) === 2463);
  check('px: reference sheets 5728 × 2280 and 6360 × 2864; 600 dpi cover 11027 × 4925',
    mmPx(485, 300) === 5728 && mmPx(193, 300) === 2280 && mmPx(538.5, 300) === 6360 && mmPx(242.5, 300) === 2864 && mmPx(466.8, 600) === 11027 && mmPx(208.5, 600) === 4925);
  check('spine Fotolibro: 20 → 9.8, 26 → 10.0, 170 → 15.0 mm', spineFor(FL, 20) === 9.8 && spineFor(FL, 26) === 10 && spineFor(FL, 170) === 15, [spineFor(FL, 20), spineFor(FL, 26), spineFor(FL, 170)].join());
  check('spine ProBook: 40 → 25.0, 50 → 29.8, 60 → 34.5 mm; fixed override wins', spineFor(PB, 40) === 25 && spineFor(PB, 50) === 29.8 && spineFor(PB, 60) === 34.5 && spineFor(PB, 50, 31) === 31);
  check('settings: missing keys from the preset; TIFF refused by FotoPrix', normalizeSettings({ preset: 'fotoprix-probook-21x21' }).settings.format === 'png'
    && (() => { try { normalizeSettings({ preset: 'fotoprix-probook-21x21', format: 'tiff' }); return false; } catch (e) { return e.status === 400; } })());

  // ---------------------------------------------------------------- §7.1 bookA spread s01
  {
    const info = { type: 'pages', trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153], pages: [{ rect: [0, 0, 201, 147] }, { rect: [201, 0, 201, 147] }], folds: [201] };
    const doc = { id: 's01', info, spread: { elements: [photo('e176', 15.4, 15.3, 152.8, 114.6), text('e428', 227.1, 54.7, 154.8, 34.3), photo('e452', -26.9, -3, 431.9, 153)] } };
    const m = mapSpread(doc, info.bleed_box, 400, 150, 'auto', 0.5);
    check('bookA s01: aspect 8:3 → mode scale, k = 400/408, V = A', m.mode === 'scale' && near(m.k, 0.980392, 1e-6) && m.V.join() === '-3,-3,408,153', `${m.mode} ${m.k} ${m.V}`);
    const e = m.spread.elements[0];
    check('bookA s01: e176 → [18.04, 17.94] – [167.84, 130.29] target mm', near(T(m.k, e.x, -3), 18.04) && near(T(m.k, e.y, -3), 17.94) && near(T(m.k, e.x + e.w, -3), 167.84) && near(T(m.k, e.y + e.h, -3), 130.29));
    const e452 = m.spread.elements[2];
    check('bookA s08 e452: touches both edges but gaps are 0 → not grown; target −23.43 … 400.0',
      m.grown.length === 0 && e452.x === -26.9 && near(T(m.k, e452.x, -3), -23.43) && near(T(m.k, e452.x + e452.w, -3), 400.0));
  }

  // ---------------------------------------------------------------- §7.2 2024 spreads (adapt, growth, fill, fit)
  {
    const info = { type: 'pages', trim: [380, 190], bleed: 3, bleed_box: [-3, -3, 386, 196], pages: [{ rect: [0, 0, 190, 190] }, { rect: [190, 0, 190, 190] }], folds: [190] };
    const doc = { id: 's12', info, spread: { elements: [photo('full', -3, -3, 386, 196), photo('left', 0, 20, 190, 100), text('e645', 223.3, 120, 159.7, 40),
      photo('rot', 30, 40, 50, 30, { rotation: 15 }), { type: 'shape', id: 'oval', shape: 'ellipse', x: -3, y: 50, w: 40, h: 40, rotation: 0, _origin: [0, 0] }] } };
    const m = mapSpread(doc, info.bleed_box, 420, 202, 'auto', 0.5);
    check('2024: aspect differs → adapt, k = 1.030612, V = [−13.762, −3, 407.525, 196]',
      m.mode === 'adapt' && near(m.k, 1.030612, 1e-6) && near(m.V[0], -13.762, 1e-3) && near(m.V[2], 407.525, 1e-3) && m.V[1] === -3 && m.V[3] === 196, `${m.mode} ${m.k} ${m.V}`);
    const [full, left, txt, rot, oval] = m.spread.elements;
    check('2024 growth: full-bleed photo → x −13.762, w 407.525 (y, h unchanged)', near(full.x, -13.762, 1e-3) && near(full.w, 407.525, 1e-3) && full.y === -3 && full.h === 196, JSON.stringify([full.x, full.w, full.y, full.h]));
    check('2024 growth: photo ending at the trim (x 0, w 190) → x −13.762, w 203.762', near(left.x, -13.762, 1e-3) && near(left.w, 203.762, 1e-3) && left.y === 20);
    check('2024 growth: text, rotated photos and ellipses never grow', txt.x === 223.3 && rot.x === 30 && oval.x === -3 && m.grown.join() === 'full,left', m.grown.join());
    check('2024 e645 text: target 244.32 … 408.91', near(T(m.k, 223.3, m.V[0]), 244.32, 0.01) && near(T(m.k, 383.0, m.V[0]), 408.91, 0.01));
    const fill = mapSpread(doc, info.bleed_box, 420, 202, 'fill', 0.5), fit = mapSpread(doc, info.bleed_box, 420, 202, 'fit', 0.5);
    check('2024 fill: k = 1.088083, about 5.6 mm cut top and bottom; nothing grows', near(fill.k, 1.088083, 1e-6) && near(-fill.gaps.T * fill.k, 5.6, 0.05) && fill.grown.length === 0);
    check('2024 fit: bands of 11.09 mm left and right; nothing grows', near(fit.gaps.L * fit.k, 11.09, 0.01) && fit.grown.length === 0 && fit.spread === doc.spread);
  }

  // ---------------------------------------------------------------- §7.1 bookA cover, §6 pieces
  {
    const info = { type: 'cover', trim: [431, 153], bleed: 6, pages: [{ role: 'back-cover', rect: [0, 0, 210, 153] }, { role: 'spine', rect: [210, 0, 11, 153] }, { role: 'front-cover', rect: [221, 0, 210, 153] }], folds: [210, 221] };
    const doc = { id: 'cover', info, spread: { elements: [
      photo('e489', -4.6, 0, 20.7, 153, { on: 'spine', _origin: [210, 0] }),
      text('e425', -84.2, 60, 196, 32, { on: 'spine', rotation: -90, _origin: [210, 0] }),
      text('e172', 9, 115, 191, 30, { on: 'front', _origin: [221, 0], padding: [0, 0, 0, 11], baked: { file: 'import/baked/e172.png', bbox: [9, 115, 191, 30] } })] } };
    const m = mapCover(doc, { B: 189.5, H: 18, S: 10, F: 189.5, Ht: 153 }, 0.5);
    check('bookA cover: k 1, V [0, 0, 425, 153], Δ back/spine/front = −1.25/−3.0/−4.75, gaps −1.25',
      m.k === 1 && m.V.join() === '0,0,425,153' && near(m.delta.back, -1.25, 1e-9) && near(m.delta.spine, -3, 1e-9) && near(m.delta.front, -4.75, 1e-9) && near(m.gaps.L, -1.25, 1e-9) && near(m.gaps.R, -1.25, 1e-9));
    const [e489, e425, e172] = m.spread.elements;
    check('bookA cover: e489 (spine photo) → 202.4 … 223.1, not grown', near(e489.x, 202.4, 1e-6) && near(e489.x + e489.w, 223.1, 1e-6) && m.grown.length === 0 && e489._origin.join() === '0,0');
    check('bookA cover: e425 spine text → x 122.8, rotated bbox 204.8 … 236.8', near(e425.x, 122.8, 1e-6) && near(e425.x + e425.w / 2 - e425.h / 2, 204.8, 1e-6) && near(e425.x + e425.w / 2 + e425.h / 2, 236.8, 1e-6));
    check('bookA cover: e172 title → 225.25 … 416.25, baked bbox shifted the same way', near(e172.x, 225.25, 1e-6) && near(e172.x + e172.w, 416.25, 1e-6) && near(e172.baked.bbox[0], 225.25, 1e-6));
    check('bookA cover: mapped info has zones as panels, folds at 207.5 and 217.5', m.info.pages.map((p) => p.rect[0]).join() === '0,207.5,217.5' && m.info.folds.join() === '207.5,217.5' && m.info.bleed === 0);
    const three = coverPieces('three', 5020, 1807, 425, { back: [0, 207.5], spine: [207.5, 217.5], front: [217.5, 425] });
    check('bookA pieces with hinges: 2451 / 118 / 2451 px (cuts 2451, 2569), sum 5020',
      three.map((p) => p.rect.join(':')).join() === '0:0:2451:1807,2451:0:118:1807,2569:0:2451:1807', JSON.stringify(three.map((p) => p.rect)));
    const noH = coverPieces('three', 5020, 1807, 425, { back: [0, 189.5], spine: [207.5, 217.5], front: [235.5, 425] });
    check('bookA pieces without hinges: [0, 2238), [2451, 2569), [2782, 5020)',
      noH.map((p) => `${p.rect[0]}-${p.rect[0] + p.rect[2]}`).join() === '0-2238,2451-2569,2782-5020', JSON.stringify(noH.map((p) => p.rect)));
    const r3 = { kind: 'cover', px: [5020, 1807], outputs: three.map((p) => ({ rect: p.rect })) }, rN = { kind: 'cover', px: [5020, 1807], outputs: noH.map((p) => ({ rect: p.rect })) };
    check('pieces: with hinges they stitch into the one-image cover; without hinges they do not', piecesStitch(r3) && !piecesStitch(rN));

    // The same cover in a whole (synthetic) bookA-like book: preflight of §7.1
    const s01info = { id: 's01', type: 'pages', label: 'Pages 1-2', trim: [402, 147], bleed: 3, pages: [{ role: 'inner', number: 1, rect: [0, 0, 201, 147] }, { role: 'inner', number: 2, rect: [201, 0, 201, 147] }], folds: [201] };
    const project = { id: 'bookA-like', rev: 'r1', book: { page: { width: 201, height: 147, bleed: 3 }, cover: { layout: 'wrap', width: 210, height: 153, bleed: 6 }, spreads: ['cover', 's01'], defaults: { background: '#ffffffff' }, product: { name: 'Fotolibro Plus 20x15' } },
      geometry: { page_count: 2, spine: 11 }, spreads: [{ ...info, id: 'cover', label: 'Cover' }, s01info], media: [], fonts: { families: [] } };
    const docs = new Map([['cover', { ...doc, rev: 'c1', info: { ...info, id: 'cover', label: 'Cover' } }], ['s01', { id: 's01', rev: 's1', info: s01info, spread: { background: null, elements: [photo('e176', 15.4, 15.3, 152.8, 114.6)] } }]]);
    const plan = buildPlan({ project, docs, settings: { preset: 'fotoprix-fotolibro-20x15', cover_layout: 'three', spine_mm: 10 } });
    const by = (code) => plan.preflight.filter((i) => i.code === code).map((i) => i.element).sort().join();
    check('bookA-like book, three-image cover: split_by_cut for e425 and e489, cover_hinge for e425, nothing under the logo',
      by('split_by_cut') === 'e425,e489' && by('cover_hinge') === 'e425' && by('logo_zone') === '' && plan.renders[0].px.join() === '5020,1807',
      JSON.stringify({ split: by('split_by_cut'), hinge: by('cover_hinge'), logo: by('logo_zone'), px: plan.renders[0].px }));
    check('bookA-like book: the cut message names the three files', plan.preflight.some((i) => i.code === 'split_by_cut' && /reaches over the spine into the back and front covers\. It is split between 00a_cover-back\.png, 00b_cover-spine\.png and 00c_cover-front\.png/.test(i.message)));

    // Box-based cover items re-checked on the drawn pixels (export verification UX-F1): a white-filled photo
    // frame on white and texts with nothing drawn do not count as split or on the fold; a visible bar does.
    {
      const cov = docs.get('cover');
      const docsM = new Map(docs);
      docsM.set('cover', { ...cov, spread: { ...cov.spread, elements: [
        ...cov.spread.elements.map((e) => (e.id === 'e489' ? { ...e, src: 'images/none.jpg', fill: '#ffffffff' } : e)),
        { type: 'shape', id: 'bar', x: -10, y: 20, w: 31, h: 10, rotation: 0, hidden: false, render: 'live', baked: null, _origin: [210, 0], on: 'spine', shape: 'rect', fill: '#d0312dff' }] } });
      const planM = buildPlan({ project, docs: docsM, settings: { preset: 'fotoprix-fotolibro-20x15', cover_layout: 'three', spine_mm: 10 } });
      let gone = null, merr = '';
      try { gone = await measureBoxItems(project, planM, () => mockStore('bookA-like')); } catch (e) { merr = e.stack || e.message; }
      const key = (l) => (l || []).map((d) => `${d.code}:${d.element}`).sort().join();
      const boxSplit = planM.preflight.filter((i) => i.code === 'split_by_cut').map((i) => i.element).sort().join();
      check('visible content: invisible e489/e425/e172 withdrawn (split_by_cut, cover_hinge), the visible bar stays split',
        boxSplit === 'bar,e425,e489' && key(gone) === 'cover_hinge:e425,split_by_cut:e425,split_by_cut:e489', merr || JSON.stringify({ boxSplit, gone: key(gone) }));
    }
  }

  // ---------------------------------------------------------------- §7.2 2024 cover
  {
    const info = { type: 'cover', trim: [427, 196], bleed: 6, pages: [{ role: 'back-cover', rect: [0, 0, 199, 196] }, { role: 'spine', rect: [199, 0, 29, 196] }, { role: 'front-cover', rect: [228, 0, 199, 196] }], folds: [199, 228] };
    const doc = { id: 'cover', info, spread: { elements: [
      text('e450', 27.9, 82.1, 142.1, 27.4, { on: 'front', _origin: [228, 0] }),
      text('e8', -56, 30, 141, 6, { on: 'spine', rotation: -90, _origin: [199, 0] }),
      photo('bg', -6, -6, 439, 208)] } };
    const m = mapCover(doc, { B: 200.5, H: 18, S: 29.8, F: 200.5, Ht: 208.5 }, 0.5);
    check('2024 cover: k = 1.063776, Δ = 3.200 / 5.907 / 8.614, gL = gR = 3.200',
      near(m.k, 1.063776, 1e-6) && near(m.delta.back, 3.2, 1e-3) && near(m.delta.spine, 5.907, 1e-3) && near(m.delta.front, 8.614, 1e-3) && near(m.gaps.L, 3.2, 1e-3) && near(m.gaps.R, 3.2, 1e-3),
      `${m.k} ${m.delta.back} ${m.delta.spine} ${m.delta.front} ${m.gaps.L} ${m.gaps.R}`);
    const [e450, e8, bg] = m.spread.elements;
    check('2024 cover: e450 title → 264.514, target 281.38 … 432.55, y 87.34', near(e450.x, 264.514, 1e-3) && near(e450.x * m.k, 281.38, 0.01) && near((e450.x + e450.w) * m.k, 432.55, 0.01) && near(e450.y * m.k, 87.34, 0.01));
    check('2024 cover: spine text centred on the target spine (233.40)', near((e8.x + e8.w / 2) * m.k, 233.40, 0.01));
    check('2024 cover: a full-cover photo (whole) grows past both canvas edges (gaps 3.2)', m.panels.bg === 'whole' && near(bg.x, -6 + m.delta.whole - 3.2, 1e-3) && bg.x + bg.w >= m.V[2] && m.grown.includes('bg'), `${bg.x} ${bg.x + bg.w} vs ${m.V[2]}`);
    const p = coverPieces('three', 5513, 2463, 466.8, { back: [0, 218.5], spine: [218.5, 248.3], front: [248.3, 466.8] });
    check('2024 pieces: cuts 2581 / 2932 → 2581 / 351 / 2581 px', p.map((x) => x.rect[2]).join() === '2581,351,2581' && p[1].rect[0] === 2581 && p[2].rect[0] === 2932);
    const q = coverPieces('three', 5513, 2463, 466.8, { back: [0, 200.5], spine: [218.5, 248.3], front: [266.3, 466.8] });
    check('2024 pieces without hinges: [0, 2368), front [3145, 5513)', q[0].rect[2] === 2368 && q[2].rect[0] === 3145 && q[2].rect[0] + q[2].rect[2] === 5513);
  }

  // ---------------------------------------------------------------- whole plans on the mock projects
  const sample = await getJSON('/api/projects/sample-20x15');
  const bookb = await getJSON('/api/projects/bookb-2024');
  check('preset suggestion: Fotolibro Plus 20x15 → FotoPrix Fotolibro, ProBook → FotoPrix ProBook, else generic-bleed',
    suggestPreset(PRESETS.presets, sample.body).id === 'fotoprix-fotolibro-20x15' && suggestPreset(PRESETS.presets, bookb.body).id === 'fotoprix-probook-21x21'
    && suggestPreset(PRESETS.presets, { book: { product: { name: 'Something else' } } }).id === 'generic-bleed');
  const plan0 = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15' })).body;
  const codes = (pl) => pl.preflight.map((i) => i.code);
  const low = plan0.preflight.find((i) => i.code === 'page_count_low');
  check('sample → Fotolibro: 10 pages → page_count_low with the fix "Add 8 blank double pages"', !!low && low.fix?.add_blank_spreads === 8 && /Add 8 blank double pages/.test(low.fix_label), JSON.stringify(low?.fix));
  check('sample → Fotolibro: unreadable spread is an error, endpapers_skipped a warning, mapping "scale", cover re-laid',
    plan0.preflight.some((i) => i.code === 'unreadable_spread' && i.level === 'error' && i.sid === 's05') && codes(plan0).includes('endpapers_skipped')
    && plan0.target.mode === 'scale' && codes(plan0).includes('cover_relayout'), codes(plan0).join());
  const plan1 = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8 })).body;
  check('with the fix: 26 pages, 14 renders, cover 5020 × 1807, spreads 4724 × 1772, rows 24843, pixels 117893204',
    plan1.target.page_count === 26 && plan1.renders.length === 14 && plan1.target.cover_px.join() === '5020,1807' && plan1.target.inner_px.join() === '4724,1772'
    && plan1.totals.rows === 24843 && plan1.totals.pixels === 117893204 && !codes(plan1).includes('page_count_low'), JSON.stringify(plan1.totals));
  check('with the fix: files 00_cover.png, 01_s01.png … 06_blank-1.png … 13_blank-8.png',
    plan1.renders[0].outputs[0].file === '00_cover.png' && plan1.renders[1].outputs[0].file === '01_s01.png' && plan1.renders[6].outputs[0].file === '06_blank-1.png' && plan1.renders[13].outputs[0].file === '13_blank-8.png',
    plan1.renders.map((r) => r.outputs.map((o) => o.file).join('+')).join(' '));
  check('cover_relayout says "The spine is 1.00 cm (for 26 pages)"', plan1.preflight.some((i) => i.code === 'cover_relayout' && /1\.00 cm \(for 26 pages\)/.test(i.message)));
  check('target labels: each image says which double page of the product it is (blanks counted)',
    plan1.renders[0].target_label === 'Cover' && plan1.renders[1].target_label === 'Double page 1 (pages 1-2)' && plan1.renders[6].target_label === 'Double page 6 (pages 11-12)',
    plan1.renders.map((r) => r.target_label).join(' | '));
  const plan3 = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8, cover_layout: 'three' })).body;
  const c3 = plan3.renders[0];
  check('three-image cover: 00a_cover-back / 00b_cover-spine / 00c_cover-front, stitch = 5020 px', c3.outputs.map((o) => o.file).join() === '00a_cover-back.png,00b_cover-spine.png,00c_cover-front.png'
    && piecesStitch(c3) && c3.guides.cuts.join() === '207.5,217.5', JSON.stringify(c3.outputs.map((o) => o.rect)));
  const planNH = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8, cover_layout: 'three', cover_hinges: false })).body;
  check('panels without hinges: hinges_dropped info, pieces do not stitch but are valid', planNH.preflight.some((i) => i.code === 'hinges_dropped' && i.level === 'info') && !piecesStitch(planNH.renders[0]) && !validatePlan(planNH).length);
  check('validatePlan accepts every mock plan', [plan0, plan1, plan3].every((p) => validatePlan(p).length === 0), JSON.stringify([plan0, plan1, plan3].map(validatePlan)));
  check('validatePlan rejects an output outside its render', validatePlan({ renders: [{ n: 0, px: [100, 50], area: [0, 0, 10, 5], outputs: [{ file: 'x', rect: [60, 0, 50, 50] }] }] }).length === 1);
  const pb = (await post('/api/projects/bookb-2024/export-plan', { preset: 'fotoprix-probook-21x21' })).body;
  check('bookb → ProBook: 4 pages → fix "Add 18 blank double pages", no_cover, adapt, the left full-bleed photo grows',
    pb.preflight.find((i) => i.code === 'page_count_low')?.fix?.add_blank_spreads === 18 && codes(pb).includes('no_cover') && pb.target.mode === 'adapt' && codes(pb).includes('grown')
    && pb.renders[0].outputs[0].file === '00_s01.png', codes(pb).join());
  const gen = (await post('/api/projects/sample-20x15/export-plan', { preset: 'generic-pages' })).body;
  check('generic single pages: identity, cover in three pieces at the folds, spreads give -left/-right files',
    gen.renders[0].mode === 'identity' && gen.renders[0].outputs.length === 3 && gen.renders.find((r) => r.kind === 'spread').outputs.map((o) => o.file.replace(/^\d+_/, '')).join() === 's01-left.tif,s01-right.tif');

  // ---------------------------------------------------------------- browser preflight
  {
    const st0 = { font: 'Arial', size: 12, color: '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
    const para = (t) => ({ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: st0, runs: [{ text: t, ...st0 }] });
    const tx = (id, w, h, t, extra = {}) => text(id, 10, 10, w, h, { text: [para(t)], valign: 'top', line_height: 'normal', overflow: 'visible', ...extra });
    const oplan = { renders: [{ n: 3, kind: 'spread', sid: 's04', label: 'Pages 7-8', px: [10, 10], mm: [10, 10], area: [0, 0, 10, 10],
      doc: { id: 's04', info: { type: 'pages', trim: [100, 50], bleed: 0, pages: [] }, spread: { elements: [
        tx('long', 30, 8, 'A sentence that is much too long for this little box. '.repeat(4)), tx('clip', 30, 8, 'Clipped and also far too long for its box. '.repeat(4), { overflow: 'clip' }),
        tx('fits', 120, 30, 'Short'), tx('hid', 5, 5, 'Hidden and long long long long', { hidden: true }),
        tx('baked', 5, 5, 'Baked long long long long long', { render: 'baked', baked: { file: 'import/baked/x.png', bbox: [0, 0, 5, 5] } })] } } }] };
    const items = overflowItems({ book: { defaults: st0 }, fonts: { faces: [], families: [] } }, oplan);
    check('text_overflow: overflowing texts (clipped or not) are reported; fitting, hidden and baked texts are not',
      items.map((i) => i.element).join() === 'long,clip' && items.every((i) => i.level === 'warning' && i.render === 3 && i.where === 'Pages 7-8' && /“A sentence that is much too lo…”|“Clipped and also far too long …”/.test(i.message)),
      JSON.stringify(items.map((i) => [i.element, i.message])));
    const project = { id: 'fonttest', book: { defaults: { font: 'Arial', size: 12, color: '#000000ff' } },
      fonts: { faces: [{ id: 'bogus1', family: 'Bogus Sans', url: '/nope/bogus-sans.ttf', weight: 400, style: 'normal', metrics: null }], families: [{ family: 'Bogus Sans', status: 'project' }] } };
    const style = { font: 'Bogus Sans', size: 12, color: '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
    const el = text('t1', 10, 10, 80, 20, { text: [{ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style, runs: [{ text: 'Hola', ...style }] }], valign: 'top', line_height: 'normal', overflow: 'visible' });
    const fplan = { target: { page_count: 2 }, renders: [{ n: 0, kind: 'spread', sid: 's1', label: 'Pages 1-2', px: [100, 50], mm: [100, 50], area: [0, 0, 100, 50],
      doc: { id: 's1', info: { type: 'pages', trim: [100, 50], bleed: 0, pages: [] }, spread: { background: null, elements: [el] } }, outputs: [{ file: 'x', rect: [0, 0, 100, 50] }] }] };
    const pageItems = (await browserChecks(project, fplan)).items;
    check('font_load_failed in the page renderer', pageItems.some((i) => i.code === 'font_load_failed' && i.value === 'Bogus Sans'), JSON.stringify(pageItems.map((i) => i.code)));
    let workerItems = null, workerErr = '';
    const wr = new ExportRunner({ mode: 'worker', search: '?mock' });
    try { workerItems = (await wr.check(project, fplan)).items; } catch (e) { workerErr = e.message; }
    check('fonts load in the worker (R2): a broken face becomes font_load_failed there too', !!workerItems && workerItems.some((i) => i.code === 'font_load_failed'), workerErr || JSON.stringify(workerItems));
    // Two checks at once: every answer goes to its own request (export verification R-F7).
    {
      const quiet = { ...fplan, renders: [{ ...fplan.renders[0], doc: { ...fplan.renders[0].doc, spread: { background: null, elements: [] } } }] };
      let res = null, cerr = '';
      try {
        res = await Promise.race([Promise.all([wr.check(project, fplan), wr.check(project, quiet)]),
          new Promise((_, rej) => setTimeout(() => rej(new Error('a check never answered')), 15000))]);
      } catch (e) { cerr = e.message; }
      check('worker: two checks at once each get their own answer', !!res && res[0].items.some((i) => i.code === 'font_load_failed') && res[1].items.length === 0,
        cerr || JSON.stringify(res && res.map((r) => r.items.map((i) => i.code))));
    }
    // The dialog's grouping and order of findings (UX-F4, UX-F5), earlier-export descriptions (UX-F9).
    {
      const a = { code: 'low_resolution', level: 'warning', where: 'Pages 1-2', message: 'A photo on Pages 1-2 is only 71 dpi at this size. It will look blurry when printed.' };
      const b = { code: 'low_resolution', level: 'warning', where: 'Pages 5-6', message: 'A photo on Pages 5-6 is only 98 dpi at this size. It will look blurry when printed.' };
      const o = { code: 'text_in_safety_band', level: 'warning', where: 'Pages 1-2', message: 'The text “A” on Pages 1-2 is very close to the edge (in the hatched area of the provider\'s editor). It may be cut off.' };
      const g = { code: 'text_in_safety_band', level: 'warning', where: 'Pages 3-4', message: 'The text “B” on Pages 3-4 is in the middle fold. It may disappear into the binding.' };
      check('findings: the same sentence on other pages is grouped; edge and fold findings are not', groupKey(a) === groupKey(b) && groupKey(o) !== groupKey(g));
      const sorted = sortItems([{ code: 'grown', level: 'info' }, o, { code: 'page_count_low', level: 'warning' }, { code: 'too_large', level: 'error' }]);
      check('findings: errors first, then the page count among the warnings', sorted.map((i) => i.code).join() === 'too_large,page_count_low,text_in_safety_band,grown', sorted.map((i) => i.code).join());
      const d = earlierDetails({ page_count: 26, cover_layout: 'three', cover_hinges: true, add_blank_spreads: 3, endpapers: 'skip', mode: 'scale' });
      check('earlier exports: plain description', d === '26 pages · cover in 3 images · +3 blank double pages', d);
    }

    // ---------------------------------------------------------------- pixels
    try {
      const proj = exportProject(sample.body, plan1);
      // banded = one-shot (bands of 37 rows at 100 dpi, bands of 1024 rows at 300 dpi)
      const p100 = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8, dpi: 100 })).body;
      const store = mockStore('sample-20x15');
      const bandVsOne = async (r, rows) => {
        const [W, H] = r.px;
        const one = await renderBand(proj, r, store, 0, H);
        const bands = [];
        for (let y = 0; y < H; y += rows) bands.push(await renderBand(proj, r, store, y, Math.min(rows, H - y), { prepared: true }));
        return compare(stack(bands, W), one);
      };
      const noShadow = (r) => ({ ...r, doc: { ...r.doc, spread: { ...r.doc.spread, elements: r.doc.spread.elements.map((e) => ({ ...e, shadow: null })) } } });
      const pct = (c) => `max ${c.max}, identical ${(c.same * 100).toFixed(4)} %, off by more than 8 levels ${(c.big * 100).toFixed(4)} %`;
      // export.md §13.2 asks for max difference ≤ 1 and ≥ 99.99 % identical. Plain fills, gradients and
      // upright images meet it exactly. Rotated edges and clips are anti-aliased by the browser in float32
      // device coordinates, which differ by whole rows between a band and a one-shot render: a few edge
      // pixels may then get another coverage (§13.6). Those are allowed on at most 0.05 % of the pixels,
      // and at most 0.002 % may differ by more than 8 levels.
      const strict = (c) => c.size && c.max <= 1 && c.same >= 0.9999;
      const edges = (c) => c.size && c.same >= 0.9995 && c.big <= 0.00002;
      const r100 = p100.renders.find((r) => r.sid === 's02'), g100 = p100.renders.find((r) => r.sid === 's04');
      const c37g = await bandVsOne(g100, 37);
      check(`banded render (37 rows) = one-shot render, gradients and images (s04, ${g100.px[0]} × ${g100.px[1]})`, strict(c37g), pct(c37g));
      const c37n = await bandVsOne(noShadow(r100), 37);
      check('banded render (37 rows) ≈ one-shot render, rotated and masked photos (s02 without shadows)', edges(c37n), pct(c37n));
      const c37 = await bandVsOne(r100, 37);
      check(`banded render (37 rows) ≈ one-shot render with soft shadows (s02, ${r100.px[0]} × ${r100.px[1]})`, edges(c37), pct(c37));
      const r300 = plan1.renders.find((r) => r.sid === 's02');
      const [W3] = r300.px;
      const bh = bandHeight(W3);
      const c1024n = await bandVsOne(noShadow(r300), bh);
      check(`banded render (${bh} rows) ≈ one-shot render at 300 dpi (s02 without shadows, ${r300.px[0]} × ${r300.px[1]})`, bh === 1024 && edges(c1024n), pct(c1024n));
      const c1024 = await bandVsOne(r300, bh);
      check(`banded render (${bh} rows) ≈ one-shot render at 300 dpi with soft shadows`, edges(c1024) && c1024.same >= 0.9999, pct(c1024));
      check('band canvas stays under 2^24 px at 300 dpi and for 11027 px wide covers', W3 * (bandHeight(W3) + 256) <= 16777216 && 11027 * (bandHeight(11027) + 256) <= 16777216 + 11027 * 256);

      // three pieces joined = one-image cover, pixel for pixel
      const p72one = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8, dpi: 72 })).body;
      const p72three = (await post('/api/projects/sample-20x15/export-plan', { preset: 'fotoprix-fotolibro-20x15', add_blank_spreads: 8, dpi: 72, cover_layout: 'three' })).body;
      const cOne = p72one.renders[0], cThree = p72three.renders[0];
      const full1 = await renderBand(proj, cOne, store, 0, cOne.px[1]);
      const full3 = await renderBand(proj, cThree, store, 0, cThree.px[1]);
      const joined = joinColumns(cThree.outputs.map((o) => cutColumns(full3, o.rect[0], o.rect[2])));
      const cj = compare(joined, full1);
      check(`three cover pieces joined = the one-image cover (${cOne.px[0]} × ${cOne.px[1]})`, cj.size && cj.max === 0, `max ${cj.max}, size ${cj.size}`);

      // worker = page
      const r72 = p72one.renders.find((r) => r.sid === 's01');
      let wb = null; let werr = '';
      try { wb = await wr.band(proj, r72, 0, r72.px[1]); } catch (e) { werr = e.message; }
      const pg = await renderBand(proj, r72, store, 0, r72.px[1]);
      const cw = wb ? compare(wb, pg) : { max: 255, same: 0, size: false };
      check(`worker render = page render of s01 (${r72.px[0]} × ${r72.px[1]})`, cw.size && cw.max <= 1 && cw.same >= 0.999, werr || `max ${cw.max}, identical ${(cw.same * 100).toFixed(4)} %`);
      store.dispose();
    } catch (e) {
      check('pixel checks', false, e.stack || e.message);
    } finally {
      wr.dispose();
    }
  }

  // ---------------------------------------------------------------- the export loop against the mock job API
  try {
    const settings = { preset: 'fotoprix-probook-21x21', dpi: 72 };
    const plan = (await post('/api/projects/bookb-2024/export-plan', settings)).body;
    const wrongHash = await post('/api/projects/bookb-2024/exports', { settings, plan_hash: '0000', confirmed: true });
    const unconfirmed = await post('/api/projects/bookb-2024/exports', { settings, plan_hash: plan.plan_hash, confirmed: false });
    check('create: a changed plan → 409 plan_changed; warnings not confirmed → 422 not_confirmed', wrongHash.status === 409 && wrongHash.body.error.code === 'plan_changed' && unconfirmed.status === 422 && unconfirmed.body.error.code === 'not_confirmed');
    const created = await post('/api/projects/bookb-2024/exports', { settings, plan_hash: plan.plan_hash, confirmed: true });
    const job = created.body.job.job;
    const busy = await post('/api/projects/bookb-2024/exports', { settings, plan_hash: plan.plan_hash, confirmed: true });
    check('create: 202 with the job; a second export of the same book → 409 busy', created.status === 202 && /^[0-9a-f]{32}$/.test(job) && busy.status === 409 && busy.body.error.code === 'busy');
    const X = { 'X-Pliego-Request': 'export' };
    const call = async (method, url, body) => {
      const r = await mockFetch(url, { method, headers: body instanceof ArrayBuffer ? { ...X, 'Content-Type': 'application/octet-stream' } : X, body });
      const data = r.status === 204 ? null : await r.json();
      if (!r.ok) throw Object.assign(new Error(data?.error?.message || r.status), { status: r.status, code: data?.error?.code });
      return data;
    };
    const bad = await mockFetch(`/api/exports/${job}/renders/0/rows?y=0&h=2`, { method: 'PUT', headers: X, body: new ArrayBuffer(16) });
    const ooo = await mockFetch(`/api/exports/${job}/renders/0/rows?y=8&h=1`, { method: 'PUT', headers: X, body: new ArrayBuffer(plan.renders[0].px[0] * 4) });
    check('rows: wrong length → 400 wrong_size, a gap → 409 out_of_order', bad.status === 400 && ooo.status === 409);
    const progress = [];
    const st = await runExport({
      project: bookb.body, plan,
      io: { rows: (n, y, h, d) => call('PUT', `/api/exports/${job}/renders/${n}/rows?y=${y}&h=${h}`, d), done: (n) => call('POST', `/api/exports/${job}/renders/${n}/done`), finish: () => call('POST', `/api/exports/${job}/finish`) },
      onProgress: (p) => progress.push(p.rows), storeFactory: () => mockStore('bookb-2024'),
    });
    check('export loop: every render sent in order, finished with the files 00_s01.png and 01_s02.png',
      st.state === 'done' && st.files.map((f) => f.file).join() === '00_s01.png,01_s02.png' && progress[progress.length - 1] === plan.totals.rows && /^\d{8}-\d{6}-fotoprix-probook-21x21$/.test(st.folder),
      JSON.stringify({ state: st.state, files: st.files.map((f) => f.file), folder: st.folder }));
    const list = await getJSON('/api/projects/bookb-2024/exports');
    const zip = await mockFetch(`/api/projects/bookb-2024/exports/${st.folder}/zip`);
    const zb = new Uint8Array(await zip.arrayBuffer());
    check('the export is listed and its ZIP downloads (PK header)', list.body.exports[0]?.name === st.folder && zip.status === 200 && zb[0] === 0x50 && zb[1] === 0x4b);
    const del = await mockFetch(`/api/projects/bookb-2024/exports/${st.folder}`, { method: 'DELETE', headers: X });
    const after = await getJSON('/api/projects/bookb-2024/exports');
    check('an earlier export can be deleted', del.status === 204 && !after.body.exports.some((x) => x.name === st.folder));
  } catch (e) {
    check('export loop against the mock', false, e.stack || e.message);
  }
}
