// Renderer unit checks (architecture §10, "Browser"). Runs in any browser; results are written to the page.

import { cropWindow, turnedSize, effectiveDpi } from '../js/model/crop.js';
import { hitTest, elementCorners, spreadArea } from '../js/model/geometry.js';
import { bucketFor } from '../js/render/images.js';
import { adjustPixels, isIdentity } from '../js/render/adjust.js';
import { graphemes, layoutText, normPadding } from '../js/render/text.js';
import { backgroundParts } from '../js/render/fill.js';
import { parseColor, cssColor } from '../js/util/color.js';
import { mmToPx } from '../js/util/units.js';
import { resolveFont, emMetrics } from '../js/render/fonts.js';
import { renderSpreadToCanvas } from '../js/render/renderer.js';
import { ImageStore } from '../js/render/images.js';

const results = document.getElementById('results');
let pass = 0, fail = 0;
const failures = [];
function check(name, ok, detail = '') {
  if (ok) pass++; else { fail++; failures.push(`${name}${detail ? ` — ${detail}` : ''}`); }
  const li = document.createElement('li');
  li.className = ok ? 'pass' : 'fail';
  li.textContent = `${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ` — ${detail}` : ''}`;
  results.append(li);
}
const near = (a, b, eps = 1e-6) => Math.abs(a - b) <= eps;

// ---- crop (format §5.2)
{
  const w = cropWindow(2000, 1000, 100, 100, 'fill', 1, [0.5, 0.5]);
  check('fill: wide picture in a square box crops the sides', near(w.w, 1000) && near(w.h, 1000) && near(w.x, 500) && near(w.y, 0), JSON.stringify(w));
  const c = cropWindow(2000, 1000, 100, 100, 'contain', 1, [0.5, 0.5]);
  check('contain: wide picture letterboxed', near(c.w, 2000) && near(c.h, 2000) && near(c.y, -500), JSON.stringify(c));
  const z = cropWindow(1000, 1000, 50, 50, 'fill', 2, [0.25, 0.25]);
  check('zoom 2 halves the window, focus moves its centre', near(z.w, 500) && near(z.x, 0) && near(z.y, 0), JSON.stringify(z));
  // .PhA Trim → zoom/focus round trip: IW=420, Trim L=0 R=209 (inclusive) → zoom 2, fx = (0+209+1)/2/420 = 0.25
  const IW = 420, IH = 468, L = 0, R = 209, T = 0, B = 233;
  const zoom = IW / (R - L + 1), fx = (L + R + 1) / 2 / IW, fy = (T + B + 1) / 2 / IH;
  const t = cropWindow(IW, IH, 100, 100 * IH / IW, 'fill', zoom, [fx, fy]);
  check('Trim → zoom/focus reproduces the trim window', near(t.x, L, 1e-9) && near(t.w, R - L + 1, 1e-9) && near(t.y, T, 1e-9), JSON.stringify(t));
  check('turnedSize swaps on 90/270', turnedSize(4, 3, 90).join() === '3,4' && turnedSize(4, 3, 180).join() === '4,3');
  const dpi = effectiveDpi({ w: 152.8, h: 114.6, fit: 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0 }, { width: 420, height: 468 });
  check('effective dpi of bookA FrameBox 176 is about 70', Math.round(dpi) === 70, String(dpi));
}

// ---- export pixel size (format §9.7)
check('20x15 inner spread at 300 dpi with bleed = 4819 × 1807', mmToPx(408, 300) === 4819 && mmToPx(153, 300) === 1807);
check('20x15 cover at 300 dpi with bleed = 5232 × 1949', mmToPx(443, 300) === 5232 && mmToPx(165, 300) === 1949);

// ---- image size buckets
check('bucket rounds up', bucketFor(300) === 512 && bucketFor(256) === 256 && bucketFor(5000) === 0);
check('bucket = 0 when it reaches the original', bucketFor(900, 1000) === 0 && bucketFor(300, 1000) === 512);
check('thumb cap at 512', bucketFor(3000, Infinity, 512) === 512);

// ---- colour
check('parseColor #rrggbbaa', JSON.stringify(parseColor('#ff000080')) === JSON.stringify({ r: 255, g: 0, b: 0, a: 128 / 255 }));
check('parseColor names and short hex', parseColor('white').r === 255 && parseColor('#0f0').g === 255);
check('cssColor opaque', cssColor('#102030ff') === 'rgb(16,32,48)');

// ---- adjustments (format §9.5)
{
  const px = (r, g, b) => new Uint8ClampedArray([r, g, b, 255]);
  let d = px(64, 128, 192); adjustPixels(d, {}, 'none');
  check('identity adjustment leaves pixels unchanged', d[0] === 64 && d[1] === 128 && d[2] === 192);
  d = px(64, 64, 64); adjustPixels(d, { brightness: 100 }, 'none');
  check('brightness +100 = gamma 0.5', d[0] === Math.round(Math.sqrt(64 / 255) * 255), String(d[0]));
  d = px(10, 20, 30); adjustPixels(d, {}, 'negative');
  check('negative', d[0] === 245 && d[1] === 235 && d[2] === 225);
  d = px(200, 100, 50); adjustPixels(d, {}, 'bw');
  check('bw makes channels equal', d[0] === d[1] && d[1] === d[2]);
  d = px(100, 100, 100); adjustPixels(d, { contrast: 100 }, 'none');
  check('contrast +100 doubles distance from mid-grey', d[0] === Math.round(((100 / 255 - 0.5) * 2 + 0.5) * 255), String(d[0]));
  check('isIdentity', isIdentity({ brightness: 0 }, 'none') && !isIdentity({ saturation: 5 }, 'none') && !isIdentity({}, 'sepia'));
  // Additive offsets (FotoLibro Red/Green/Blue, test T11a): out = clamp(in + v, 0, 255), exactly.
  const t11a = [[0, 56], [128, 184], [192, 248], [199, 255], [230, 255]];
  check('offset +56 = min(255, in + 56)', t11a.every(([i, o]) => { const p = px(i, i, i); adjustPixels(p, { red: 56, green: 56, blue: 56 }, 'none'); return p[0] === o && p[1] === o && p[2] === o; }));
  d = px(100, 100, 100); adjustPixels(d, { red: -120, green: 30, blue: 0 }, 'none');
  check('offsets per channel, clamped at 0', d[0] === 0 && d[1] === 130 && d[2] === 100, Array.from(d).join());
  check('isIdentity sees offsets', !isIdentity({ red: 1 }, 'none'));
}

// ---- text
{
  check('graphemes keep clusters', graphemes('éa👍🏽').length === 3, String(graphemes('éa👍🏽').length));
  check('padding normalization', normPadding(6).join() === '6,6,6,6' && normPadding([1, 2, 3, 4]).join() === '1,2,3,4');
  const project = { book: { defaults: { font: 'Arial', size: 12, color: '#000000ff' } }, fonts: { faces: [], families: [] } };
  const style = { font: 'monospace', size: 10, color: '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
  const mk = (w, txt, extra = {}) => ({ type: 'text', w, h: 50, padding: [0, 0, 0, 0], valign: 'top', line_height: 'normal', overflow: 'visible',
    text: [{ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style, runs: [{ text: txt, ...style }], ...extra }] });
  const wide = layoutText(project, mk(500, 'aaa bbb ccc'));
  check('one line when it fits', wide.lines.length === 1);
  const oneWord = layoutText(project, mk(500, 'aaa')).lines[0].contentW;
  const two = layoutText(project, mk(oneWord * 2.6, 'aaa bbb ccc'));
  check('greedy breaking: two words per line', two.lines.length === 2, `${two.lines.length} lines`);
  const hang = layoutText(project, mk(oneWord * 1.05, 'aaa bbb'));
  check('trailing spaces hang (word fits exactly)', hang.lines.length === 2 && hang.lines[0].frags.some((f) => f.trailing));
  const hard = layoutText(project, mk(500, 'a\nb\n'));
  check('\\n is a mandatory break (3 lines incl. empty last)', hard.lines.length === 3, `${hard.lines.length}`);
  const long = layoutText(project, mk(oneWord * 0.5, 'aaaaaaaa'));
  check('a word wider than the line breaks at graphemes', long.lines.length >= 4, `${long.lines.length}`);
  const rf = resolveFont(project, 'Nope', false, false);
  const lh = layoutText(project, mk(500, 'x')).lines[0];
  check('line height = (asc + desc + gap) × size', near(lh.height, (rf.metrics.asc + rf.metrics.desc + rf.metrics.gap) * 10 * 25.4 / 72, 1e-9));
  // GDI external leading (FotoLibro line pitch): Nexa Heavy 1.516 em (2024 e823), Komika Text 1.286 em, Arial 2355/2048.
  const nexa = emMetrics({ upem: 1000, win_ascent: 998, win_descent: 298, ascender: 998, descender: -298, line_gap: 220 });
  check('line gap: Nexa Heavy pitch 1.516 em', near(nexa.asc + nexa.desc + nexa.gap, 1.516, 1e-9), String(nexa.asc + nexa.desc + nexa.gap));
  const arial = emMetrics({ upem: 2048, win_ascent: 1854, win_descent: 434, ascender: 1854, descender: -434, line_gap: 67 });
  check('line gap: Arial 67 units', near(arial.gap * 2048, 67, 1e-9));
  const covered = emMetrics({ upem: 1000, win_ascent: 1100, win_descent: 300, ascender: 900, descender: -250, line_gap: 200 });
  check('line gap already covered by win metrics adds nothing', covered.gap === 0, String(covered.gap));
  const ctr = (txt) => layoutText(project, mk(500, txt, { align: 'center' })).lines[0];
  const spaceW = layoutText(project, mk(500, 'aaa ')).lines[0].frags.find((f) => f.trailing)?.w || 0;
  check('center: spaces at the paragraph end count in the width', spaceW > 0 && near(ctr('aaa').x - ctr('aaa ').x, spaceW / 2, 1e-9));
  const just = layoutText(project, mk(oneWord * 2.6, 'aaa bbb ccc ddd', { align: 'justify' }));
  const l0 = just.lines[0];
  check('justify fills all lines but the last', near(l0.frags.filter((f) => !f.trailing).reduce((a, f) => a + f.w, 0), oneWord * 2.6, 1e-6) && !near(just.lines[1].contentW, oneWord * 2.6));
  const shy = layoutText(project, mk(oneWord * 1.4, 'aaa­bbb'));
  check('soft hyphen breaks and shows a hyphen', shy.lines.length === 2 && shy.lines[0].frags.some((f) => f.text === '-'));
}

// ---- geometry
{
  const el = { x: 0, y: 0, w: 100, h: 10, rotation: 90, _origin: [50, 0] };
  const c = elementCorners(el);
  check('rotation is clockwise about the centre', near(c[0][0], 105, 1e-9) && near(c[0][1], -45, 1e-9), JSON.stringify(c[0]));
  check('hitTest uses the rotated box and _origin', hitTest([el], 100, 40) === el && hitTest([el], 60, 2) === null);
  const top = { x: 0, y: 0, w: 10, h: 10 }, bottom = { x: 0, y: 0, w: 10, h: 10 };
  check('hitTest returns the top-most element (last in list)', hitTest([bottom, top], 5, 5) === top);
  const pagesInfo = { type: 'pages', trim: [402, 147], bleed: 3, pages: [{ rect: [0, 0, 201, 147] }, { rect: [201, 0, 201, 147] }] };
  const bp = backgroundParts(pagesInfo);
  check('split background parts meet at the fold, extend into outer bleed', bp.left.join() === '-3,-3,204,153' && bp.right.join() === '201,-3,204,153');
  check('spreadArea bleed', spreadArea({ trim: [402, 147], bleed: 3 }).join() === '-3,-3,408,153');
}

// ---- render smoke test against the mock data
(async () => {
  try {
    const { mockFetch } = await import('../dev/mock-api.js');
    const get = async (u) => (await mockFetch(u)).json();
    const list = (await get('/api/projects')).projects.filter((p) => !p.error);
    const box = document.getElementById('renders');
    for (const p of list) {
      const project = await get(`/api/projects/${p.id}`);
      for (const info of project.spreads) {
        const res = await mockFetch(`/api/projects/${p.id}/spreads/${info.id}`);
        const doc = res.ok ? await res.json() : { id: info.id, info, spread: null };
        const store = new ImageStore(p.id);
        // The store fetches through api.js, which uses the real network unless ?mock is set; patch it.
        store._load = async (path) => {
          const r = await mockFetch(`/api/projects/${p.id}/display/${path}`);
          if (!r.ok) { const e = new Error(String(r.status)); e.permanent = true; throw e; }
          return createImageBitmap(await r.blob());
        };
        const canvas = document.createElement('canvas');
        canvas.title = `${p.id}/${info.id}`;
        let ok = true, detail = '';
        try {
          await renderSpreadToCanvas(canvas, project, doc, store, { scale: 1, area: 'bleed', quality: 'thumb' });
          const exW = Math.floor(spreadArea(info, 'bleed')[2] + 0.5);
          ok = canvas.width === exW;
          detail = `${canvas.width}×${canvas.height}`;
          const px = canvas.getContext('2d').getImageData(1, 1, 1, 1).data;
          ok = ok && px[3] === 255;
        } catch (e) { ok = false; detail = e.message; }
        check(`render ${p.id}/${info.id}`, ok, detail);
        box.append(canvas);
      }
    }
  } catch (e) {
    check('render smoke test', false, e.message);
  }
  try { await (await import('./export-test.js')).run(check); } catch (e) { check('print export checks', false, e.stack || e.message); }
  try { await (await import('./editor-test.js')).run(check); } catch (e) { check('editor checks', false, e.stack || e.message); }
  try { await (await import('./start-test.js')).run(check); } catch (e) { check('start screen checks', false, e.stack || e.message); }
  try { await (await import('./layouts-test.js')).run(check); } catch (e) { check('layout checks', false, e.stack || e.message); }
  try { await (await import('./librephotos-test.js')).run(check); } catch (e) { check('LibrePhotos checks', false, e.stack || e.message); }
  try { await (await import('./text-edit-test.js')).run(check); } catch (e) { check('text editing checks', false, e.stack || e.message); }
  try { await (await import('./backgrounds-test.js')).run(check); } catch (e) { check('background checks', false, e.stack || e.message); }
  try { await (await import('./masks-test.js')).run(check); } catch (e) { check('mask checks', false, e.stack || e.message); }
  try { await (await import('./overlays-test.js')).run(check); } catch (e) { check('frame overlay checks', false, e.stack || e.message); }
try { await (await import('./update-test.js')).run(check); } catch (e) { check('update banner checks', false, e.stack || e.message); }
  try { await (await import('./photos-order-test.js')).run(check); } catch (e) { check('photos order checks', false, e.stack || e.message); }
  try { await (await import('./photo-adjust-test.js')).run(check); } catch (e) { check('photo adjustment checks', false, e.stack || e.message); }
  const s = document.getElementById('summary');
  s.textContent = `${pass} passed, ${fail} failed`;
  s.className = fail ? 'fail' : 'pass';
  document.title = `${fail ? 'FAIL' : 'PASS'} ${pass}/${pass + fail}`;
  // Headless runner (go run ./internal/devtools/webtest) opens the page with ?report=1.
  if (new URLSearchParams(location.search).has('report')) {
    fetch('/__report', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pass, fail, failures }) })
      .catch((e) => console.error('Cannot report results', e));
  }
})();
