// Editor checks (editor.md §13.2): pure geometry and model checks of web/js/editor/, plus the autosave state
// machine and the double page operations against the mock write API (web/dev/mock-edit.js).
// Called from test.js: await (await import('./editor-test.js')).run(check)

import { parseNum, cmToMm, fmtCm, normAngle } from '../js/editor/units.js';
import {
  resizeBox, handlePoint, angleFromPointer, reanchor, moveBy, toLocal, centre, panFocus, clampFocus, zoomPhoto,
  rotatePhoto, flipPhoto, cropReset, zOrder, nextId, roundEl, frameSizeFor, keepInside, displayedSize, rotateVec, safeRect, gridPlace, freeSpot,
} from '../js/editor/transform.js';
import { snapTargets, snapAxis, snapBox, snapEdges } from '../js/editor/snapping.js';
import { hitsElement, hitList, cycleHit, bandSelect, Selection } from '../js/editor/selection.js';
import { modelString, plainText, mergeText } from '../js/editor/text-dialog.js';
import { makeClip, placePaste, writeClip, readClip, CLIP_KEY, pathsOf, rewritePaths } from '../js/editor/clipboard.js';
import { History, group } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';
import { diffChange } from '../js/editor/commands.js';
import { SaveManager } from '../js/editor/save.js';
import { moveBefore, addAfter, describeContent } from '../js/editor/spreads.js';
import { MIXED, commonStyle, setTextStyle, setTextAlign, commonAlign, normHex, showHex } from '../js/editor/text-style.js';
import { nudgeStep } from '../js/editor/keys.js';
import { handleCursor } from '../js/editor/handles.js';
import { zoomToSlider, sliderToZoom } from '../js/editor/frame-tools.js';
import { uploadMessage } from '../js/editor/upload.js';
import { cropWindow } from '../js/model/crop.js';
import { elementCorners } from '../js/model/geometry.js';

const near = (a, b, eps = 1e-6) => Math.abs(a - b) <= eps;
const nearPt = (p, q, eps = 1e-6) => near(p[0], q[0], eps) && near(p[1], q[1], eps);
const box = (x, y, w, h, extra = {}) => ({ type: 'shape', id: extra.id || 'e1', x, y, w, h, rotation: 0, _origin: [0, 0], ...extra });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** A pages SpreadInfo 402 × 147 with a fold at 201. */
const PAGES = {
  id: 's01', type: 'pages', trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153],
  pages: [{ role: 'left', rect: [0, 0, 201, 147], safe: 10 }, { role: 'right', rect: [201, 0, 201, 147], safe: 10 }],
  folds: [201],
};
/** A wrap cover 210 + 11 + 210. */
const COVER = {
  id: 'cover', type: 'cover', trim: [431, 153], bleed: 6, bleed_box: [-6, -6, 443, 165],
  pages: [{ role: 'back-cover', rect: [0, 0, 210, 153], safe: 10 }, { role: 'spine', rect: [210, 0, 11, 153], safe: 0 }, { role: 'front-cover', rect: [221, 0, 210, 153], safe: 10 }],
  folds: [210, 221], origins: { back: [0, 0], spine: [210, 0], front: [221, 0] },
};

const para = (runs, extra = {}) => ({ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: { font: 'Arial', size: 12, bold: false }, runs, ...extra });
const rn = (text, extra = {}) => ({ text, font: 'Arial', size: 12, bold: false, ...extra });

export async function run(check) {
  // ---------------------------------------------------------------- units (§10.5)
  check('editor: "2,5" and "2.5" parse to 2.5', parseNum('2,5') === 2.5 && parseNum(' 2.5 cm') === 2.5 && Number.isNaN(parseNum('abc')) && Number.isNaN(parseNum('')));
  check('editor: cm field → mm and back', cmToMm('2,5') === 25 && fmtCm(25) === '2.5' && fmtCm(123.456) === '12.35' && fmtCm(-3.5) === '-0.35');
  check('editor: angles normalised to (−180, 180]', normAngle(190) === -170 && normAngle(-180) === 180 && normAngle(540) === 180 && normAngle(-0) === 0 && normAngle(359.5) === -0.5);

  // ---------------------------------------------------------------- coordinates under rotation
  {
    const el = box(100, 50, 40, 20, { rotation: 30 });
    const corners = elementCorners(el);
    const ok = corners.every((p) => hitsElement(el, p[0] + (centre(el)[0] - p[0]) * 1e-6, p[1] + (centre(el)[1] - p[1]) * 1e-6));
    const loc = toLocal(el, ...corners[2]); // bottom-right corner
    check('editor: rotated corners map to local (±w/2, ±h/2)', ok && nearPt(loc, [20, 10], 1e-9), JSON.stringify(loc));
    check('editor: hit test respects rotation', hitsElement(el, ...centre(el)) && !hitsElement(el, 100, 50));
    check('editor: small items get a minimum hit area', !hitsElement(box(10, 10, 1, 1), 12, 10.5) && hitsElement(box(10, 10, 1, 1), 12, 10.5, 4));
    const cov = { ...box(10, 10, 20, 20), on: 'front', _origin: [221, 0] };
    check('editor: cover element hit uses _origin', hitsElement(cov, 241, 20) && !hitsElement(cov, 20, 20));
  }

  // ---------------------------------------------------------------- resize with a fixed anchor (§11.3)
  for (const rot of [0, 30, -90]) {
    const el = box(100, 50, 40, 20, { rotation: rot });
    const anchor = handlePoint(el, -1, -1);
    const [px, py] = ((v) => [anchor[0] + v[0], anchor[1] + v[1]])(rotateVec(60, 35, rot)); // the corner after resizing to 60 × 35
    const r = resizeBox(el, 1, 1, px, py, {});
    const n = { ...el, ...r };
    check(`editor: resize at ${rot}° keeps the opposite corner fixed`, nearPt(handlePoint(n, -1, -1), anchor, 1e-6) && near(n.w, 60, 1e-6) && near(n.h, 35, 1e-6), JSON.stringify(r));
    const eAnchor = handlePoint(el, -1, 0);
    const [ex, ey] = ((v) => [eAnchor[0] + v[0], eAnchor[1] + v[1]])(rotateVec(70, 0, rot));
    const re = resizeBox(el, 1, 0, ex, ey, {});
    check(`editor: edge resize at ${rot}° keeps the opposite edge fixed`, nearPt(handlePoint({ ...el, ...re }, -1, 0), eAnchor, 1e-6) && near(re.w, 70, 1e-6) && near(re.h, 20, 1e-9));
  }
  {
    const el = box(0, 0, 40, 20);
    const r = resizeBox(el, 1, 1, 80, 25, { keepAspect: true });
    check('editor: keep aspect on a corner handle', near(r.w / r.h, 2, 1e-9) && near(r.w, 80, 1e-9), JSON.stringify(r));
    const c = resizeBox(el, 1, 0, 30, 10, { centred: true });
    check('editor: Alt resizes about the centre', near(c.w, 20, 1e-9) && near(c.x + c.w / 2, 20, 1e-9), JSON.stringify(c));
    const m = resizeBox(el, 1, 1, -50, -50, {});
    check('editor: minimum size 1 mm', m.w === 1 && m.h === 1);
    const cov = { ...box(10, 10, 20, 20), on: 'front', _origin: [221, 0] };
    const rc = resizeBox(cov, 1, 1, 221 + 40, 40, {});
    check('editor: resize on a cover panel stays relative to the panel', near(rc.x, 10) && near(rc.y, 10) && near(rc.w, 30) && near(rc.h, 30), JSON.stringify(rc));
  }

  // ---------------------------------------------------------------- rotation (§11.3)
  check('editor: pointer straight above the centre = 0°', angleFromPointer(0, 0, 0, -10) === 0);
  check('editor: pointer to the right = 90°', near(angleFromPointer(0, 0, 10, 0), 90));
  check('editor: Shift snaps to 15° steps', angleFromPointer(0, 0, Math.sin(37 * Math.PI / 180), -Math.cos(37 * Math.PI / 180), true) === 30);
  check('editor: sticks to 0° within 2°', angleFromPointer(0, 0, Math.sin(1.5 * Math.PI / 180), -Math.cos(1.5 * Math.PI / 180)) === 0
    && near(angleFromPointer(0, 0, Math.sin(5 * Math.PI / 180), -Math.cos(5 * Math.PI / 180)), 5, 1e-9));
  check('editor: pointer below = 180°', angleFromPointer(0, 0, 0, 10) === 180);
  check('editor: handle cursors follow the rotation', handleCursor(1, 0, 0) === 'ew-resize' && handleCursor(1, 0, 90) === 'ns-resize' && handleCursor(1, 1, 0) === 'nwse-resize' && handleCursor(1, 1, 90) === 'nesw-resize');

  // ---------------------------------------------------------------- cover `on` re-expression (§11.2, ADR-006)
  {
    const el = { ...box(10, 20, 30, 10), on: 'back', _origin: [0, 0], baked: { file: 'b.png', bbox: [10, 20, 30, 10] } };
    const moved = moveBy(el, 240, 0); // centre at 265 → front panel
    const r = reanchor(moved, COVER);
    check('editor: a move onto the front cover sets on: front', r.on === 'front' && near(r.x, 250 - 221) && near(r.y, 20) && r._origin[0] === 221, JSON.stringify(r));
    check('editor: re-expression keeps the absolute position and moves baked.bbox', near(r.x + r._origin[0], 250) && near(r.baked.bbox[0], 250 - 221) && near(r.baked.bbox[1], 20));
    const sp = reanchor({ ...box(212, 0, 6, 10), _origin: [0, 0] }, COVER);
    check('editor: centre on the spine → on: spine', sp.on === 'spine' && near(sp.x, 2));
    const tie = reanchor({ ...box(200, 0, 20, 10), _origin: [0, 0] }, COVER);
    check('editor: centre on a panel edge → the left panel', tie.on === 'back');
    const x = reanchor({ ...box(300, 0, 20, 10), type: 'x-sticker', on: 'back', _origin: [0, 0] }, COVER);
    check('editor: x- items keep their on', x.on === 'back');
    check('editor: pages spreads are not re-anchored', reanchor(box(300, 0, 10, 10), PAGES).on === undefined);
  }

  // ---------------------------------------------------------------- snapping (§11.4)
  {
    const t = snapTargets(PAGES, [box(50, 30, 20, 20, { id: 'a' }), box(0, 0, 5, 5, { id: 'moving' })], ['moving']);
    check('editor: snap targets include the fold, page centres and safe lines', t.x.some((v) => v.v === 201 && v.prio === 0) && t.x.some((v) => v.v === 100.5) && t.x.some((v) => v.v === 10 && v.prio === 2));
    check('editor: snap targets include other items, not the moving ones', t.x.some((v) => v.v === 70 && v.prio === 1) && !t.x.some((v) => v.v === 5 && v.prio === 1));
    const s1 = snapAxis([198.5], t.x, 3);
    check('editor: nearest target within the threshold wins', s1 && near(s1.d, 2.5) && s1.v === 201);
    check('editor: nothing beyond the threshold', snapAxis([195], t.x, 3) === null);
    const tie = snapAxis([65], [{ v: 66, prio: 1 }, { v: 64, prio: 0 }], 3);
    check('editor: a tie prefers page lines over items', tie && tie.v === 64);
    const sb = snapBox([190, 40, 20, 10], t, 2);
    check('editor: a box centred near the fold snaps its centre', near(sb.dx, 1) && sb.gx.includes(201), JSON.stringify(sb));
    const se = snapEdges([199], [], t, 3);
    check('editor: resize snaps only the moving edge', near(se.dx, 2) && se.gy.length === 0);
  }

  // ---------------------------------------------------------------- photo crop (§11.5) with model/crop.js
  {
    const media = { width: 4000, height: 3000 };
    const el = { type: 'photo', id: 'p', x: 0, y: 0, w: 100, h: 100, fit: 'fill', zoom: 1.5, focus: [0.5, 0.5], turn: 0, flip: null, _origin: [0, 0] };
    const before = cropWindow(4000, 3000, el.w, el.h, 'fill', el.zoom, el.focus);
    const f = panFocus(el, media, 10, 0); // drag the picture 10 mm right
    const after = cropWindow(4000, 3000, el.w, el.h, 'fill', el.zoom, f);
    const pxPerMm = before.w / el.w;
    check('editor: pan moves the window by the drag (picture follows the pointer)', near(before.x - after.x, 10 * pxPerMm, 1e-6), `${before.x} → ${after.x}`);
    const far = panFocus(el, media, -1000, -1000);
    const w2 = cropWindow(4000, 3000, el.w, el.h, 'fill', el.zoom, far);
    check('editor: pan is clamped so no gap appears (fill)', near(w2.x + w2.w, 4000, 1e-6) && near(w2.y + w2.h, 3000, 1e-6), JSON.stringify(w2));
    const fit = { ...el, fit: 'contain', zoom: 1 };
    const fc = clampFocus(fit, media, [0.9, 0.5]);
    check('editor: contain keeps the picture inside the window', near(fc[0], 0.5, 1e-9));
    const gap = { ...el, zoom: 0.594, focus: [0.5, 0.5] };
    check('editor: an imported gap is kept until panned', nearPt(clampFocus(gap, media), [0.5, 0.5]));
    const z = zoomPhoto({ ...el, focus: [0.95, 0.5] }, media, 1);
    check('editor: zoom about the centre clamps the focus', z.zoom === 1 && z.focus[0] < 0.95 && near(z.focus[0], 1 - 3000 / 2 / 4000, 1e-9), JSON.stringify(z));
    check('editor: displayed size follows turn', displayedSize({ turn: 90 }, media).join() === '3000,4000');
    // Turn and flip focus maps: the picture point at the box centre stays there.
    const r1 = rotatePhoto({ turn: 0, flip: null, focus: [0.2, 0.3] }, 1);
    check('editor: rotate right: turn +90, focus (1 − fy, fx)', r1.turn === 90 && nearPt(r1.focus, [0.7, 0.2]));
    const l1 = rotatePhoto({ turn: 0, flip: null, focus: [0.2, 0.3] }, -1);
    check('editor: rotate left: turn 270, focus (fy, 1 − fx)', l1.turn === 270 && nearPt(l1.focus, [0.3, 0.8]));
    let st = { turn: 0, flip: null, focus: [0.2, 0.3] };
    for (let i = 0; i < 4; i++) st = { ...st, ...rotatePhoto(st, 1) };
    check('editor: four right turns are the identity', st.turn === 0 && nearPt(st.focus, [0.2, 0.3]));
    const rh = rotatePhoto({ turn: 0, flip: 'h', focus: [0.5, 0.5] }, 1);
    check('editor: with a mirror flip, rotate right adds 270', rh.turn === 270);
    const fh = flipPhoto({ flip: null, focus: [0.2, 0.3] }, 'h');
    const fv = flipPhoto({ flip: 'h', focus: [0.2, 0.3] }, 'v');
    check('editor: flips toggle and mirror the focus', fh.flip === 'h' && nearPt(fh.focus, [0.8, 0.3]) && fv.flip === 'hv' && nearPt(fv.focus, [0.2, 0.7]) && flipPhoto({ flip: 'hv', focus: [0.5, 0.5] }, 'h').flip === 'v');
    const reset = cropReset({ adjust: { brightness: 10, contrast: -5 } });
    check('editor: replace/remove photo resets the crop and adjustments', reset.fit === 'fill' && reset.zoom === 1 && reset.turn === 0 && reset.flip === null && reset.adjust.brightness === 0 && reset.effect === 'none');
    check('editor: zoom slider is logarithmic 50 %–400 %', zoomToSlider(0.5) === 0 && zoomToSlider(4) === 1000 && near(sliderToZoom(zoomToSlider(1.5)), 1.5, 0.005) && zoomToSlider(10) === 1000);
  }

  // ---------------------------------------------------------------- new frames (§11.6), z-order (§11.7), ids
  {
    const [w, h] = frameSizeFor({ width: 4000, height: 3000 }, PAGES.pages[1]);
    check('editor: a new frame has the photo aspect inside half the page width', near(w, 100.5) && near(h, 75.375));
    const [w2, h2] = frameSizeFor({ width: 1000, height: 3000 }, PAGES.pages[1]);
    check('editor: and inside 60 % of the page height', near(h2, 147 * 0.6) && near(w2, h2 / 3));
    const [kx, ky] = keepInside(400, 140, 100, 50, [201, 0, 201, 147]);
    check('editor: a dropped frame is kept inside the page', kx === 302 && ky === 97);
    const els = [box(0, 0, 10, 10, { id: 'a' }), box(100, 100, 10, 10, { id: 'b' }), box(5, 5, 10, 10, { id: 'c' }), box(200, 0, 5, 5, { id: 'd' })];
    check('editor: bring to front / send to back', zOrder(els, ['a'], 'front').join() === 'b,c,d,a' && zOrder(els, ['c'], 'back').join() === 'c,a,b,d');
    check('editor: forward jumps over the next overlapping item', zOrder(els, ['a'], 'forward').join() === 'b,c,a,d');
    check('editor: backward with no overlap moves one step', zOrder(els, ['d'], 'backward').join() === 'a,b,d,c');
    check('editor: a multiple selection keeps its order', zOrder(els, ['a', 'c'], 'front').join() === 'b,d,a,c');
    check('editor: next id = highest e<number> + 1', nextId([{ id: 'e9' }, { id: 'e428' }, { id: 'x7' }]) === 'e429' && nextId([], ['e3']) === 'e4' && nextId([]) === 'e1');
    const rr = roundEl({ x: 1.23456, y: -0.0001, w: 10, h: 10, rotation: 190.00049, zoom: 1.234567, focus: [0.123456, 0.5] });
    check('editor: committed values are rounded (0.001 mm, 4 decimals)', rr.x === 1.235 && rr.y === 0 && rr.rotation === -170 && rr.zoom === 1.2346 && rr.focus[0] === 0.1235);
  }

  // ---------------------------------------------------------------- selection (§11.1)
  {
    const els = [box(0, 0, 50, 50, { id: 'a' }), box(10, 10, 20, 20, { id: 'b' }), box(100, 0, 10, 10, { id: 'c', locked: true }), box(120, 0, 10, 10, { id: 'd', hidden: true })];
    check('editor: hit list is top-most first and skips hidden', hitList(els, 15, 15).map((e) => e.id).join() === 'b,a' && hitList(els, 125, 5).length === 0);
    check('editor: Alt+click cycles to the item underneath', cycleHit(els, 15, 15, 'b').id === 'a' && cycleHit(els, 15, 15, 'a').id === 'b');
    check('editor: rubber band takes unlocked, visible, fully inside items', bandSelect(els, -1, -1, 200, 60).join() === 'a,b' && bandSelect(els, 5, 5, 40, 40).join() === 'b');
    let n = 0;
    const sel = new Selection(() => n++);
    sel.set(['a']); sel.toggle('b'); sel.toggle('a');
    check('editor: Shift/Ctrl+click toggles and the primary is the last one clicked', sel.ids.join() === 'b' && sel.primary === 'b' && n === 3);
    sel.set(['a', 'b']); sel.prune(['b']);
    check('editor: selection drops ids that no longer exist', sel.ids.join() === 'b');
  }

  // ---------------------------------------------------------------- plain-text dialog merge (§11.9)
  {
    const paras = [para([rn('Hello '), rn('big', { bold: true }), rn(' world')]), para([rn('Line\ntwo')])];
    check('editor: model string keeps soft breaks as U+2028, the textarea shows \\n', modelString(paras) === 'Hello big world\nLine\u2028two' && plainText(paras) === 'Hello big world\nLine\ntwo');
    check('editor: unchanged text returns the same paragraphs', mergeText(paras, plainText(paras)) === paras);
    const ins = mergeText(paras, 'Hello bigger world\nLine\ntwo');
    check('editor: inserted text joins the run before it', ins[0].runs.length === 3 && ins[0].runs[1].text === 'bigger' && ins[0].runs[1].bold === true && ins[0].runs[0] === paras[0].runs[0] && ins[1] === paras[1]);
    const del = mergeText(paras, 'Helld\nLine\ntwo');
    check('editor: delete across runs removes emptied runs', del[0].runs.map((r) => r.text).join('|') === 'Hell|d' && del[0].runs[1].bold === false, JSON.stringify(del[0].runs));
    const np = mergeText(paras, 'Hello big\n world\nLine\ntwo');
    check('editor: an inserted line break starts a new paragraph with the same paragraph keys', np.length === 3 && np[0].runs.map((r) => r.text).join('') === 'Hello big' && np[1].runs.map((r) => r.text).join('') === ' world' && np[1].align === 'left');
    const soft = mergeText(paras, 'Hello big world!\nLine\ntwo');
    check('editor: existing soft breaks survive an edit elsewhere', soft[1] === paras[1] && soft[1].runs[0].text === 'Line\ntwo');
    const empty = mergeText([para([rn('abc', { size: 30 })])], '');
    check('editor: a paragraph left empty keeps the style of its last run', empty.length === 1 && empty[0].runs.length === 0 && empty[0].style.size === 30);
    const typed = mergeText(paras, 'Hello big world\nLine\ntwo\nmore');
    check('editor: text typed at the end goes into a new paragraph', typed.length === 3 && typed[2].runs[0].text === 'more');
  }

  // ---------------------------------------------------------------- box-wide text style (§11.11)
  {
    const el = { type: 'text', text: [para([rn('a'), rn('b', { size: 20 })]), para([], { style: { font: 'Arial', size: 12 } })] };
    check('editor: common style shows Mixed', commonStyle(el, 'size') === MIXED && commonStyle(el, 'font') === 'Arial');
    const s = setTextStyle(el, 'size', 30);
    check('editor: a style change applies to every run and paragraph style', s.text.every((p) => p.style.size === 30 && p.runs.every((r) => r.size === 30)) && commonStyle(s, 'size') === 30 && el.text[0].runs[1].size === 20);
    const a = setTextAlign(el, 'center');
    check('editor: alignment applies to every paragraph', commonAlign(a) === 'center' && commonAlign(el) === 'left');
    check('editor: colour codes are normalised', normHex('#ABC') === '#aabbccff' && normHex('c0392b') === '#c0392bff' && normHex('#12345678') === '#12345678' && normHex('red') === null && showHex('#c0392bff') === '#c0392b');
  }

  // ---------------------------------------------------------------- clipboard (§11.8)
  {
    const src = [
      { ...box(20, 20, 30, 30, { id: 'e5' }), type: 'photo', src: 'images/a.jpg', render: 'live', baked: { file: 'import/baked/e5.png', bbox: [20, 20, 30, 30] }, 'x-pha': { id: 5 } },
      { ...box(10, 10, 20, 20, { id: 'e7' }), type: 'photo', src: 'images/b.jpg', on: 'front', _origin: [221, 0], render: 'baked', baked: { file: 'import/baked/e7.png', bbox: [10, 10, 20, 20] } },
    ];
    const clip = makeClip({ pid: 'p1', sid: 's01', info: PAGES, book: { page: { width: 201, height: 147 } }, elements: [src[0]] });
    const same = placePaste(clip, { pid: 'p1', sid: 's01', info: PAGES, elements: [src[0]] });
    const e = same.elements[0];
    check('editor: paste on the same spread offsets 5 mm and gets a new id', e.id === 'e6' && e.x === 25 && e.y === 25 && !('x-pha' in e) && e.baked === null);
    const again = placePaste(clip, { pid: 'p1', sid: 's01', info: PAGES, elements: [src[0], e] });
    check('editor: a further paste offsets again', again.elements[0].x === 30 && again.elements[0].id === 'e7');
    const other = placePaste(clip, { pid: 'p1', sid: 's02', info: PAGES, elements: [] });
    check('editor: paste on another spread keeps the absolute position', other.elements[0].x === 20 && other.elements[0].y === 20);
    const covClip = makeClip({ pid: 'p1', sid: 'cover', info: COVER, book: {}, elements: [src[1]] });
    const toPages = placePaste(covClip, { pid: 'p1', sid: 's01', info: PAGES, elements: [] });
    const tp = toPages.elements[0];
    check('editor: a cover item pasted on a double page uses absolute mm, baked kept in this book', tp.x === 231 && tp.on === null && tp.render === 'baked' && tp.baked.bbox[0] === 231, JSON.stringify(tp));
    const toCover = placePaste(clip, { pid: 'p1', sid: 'cover', info: COVER, elements: [] });
    check('editor: pasted on a wrap cover it gets on', toCover.elements[0].on === 'back' && toCover.elements[0]._origin[0] === 0);
    const otherBook = placePaste(covClip, { pid: 'p2', sid: 's01', info: PAGES, elements: [] });
    check('editor: from another book a baked item becomes live without baked', otherBook.becameLive === 1 && otherBook.elements[0].render === 'live' && otherBook.elements[0].baked === null);
    const outside = placePaste(makeClip({ pid: 'p1', sid: 's01', info: PAGES, book: {}, elements: [box(380, 100, 40, 40, { id: 'e1' })] }), { pid: 'p1', sid: 'x', info: { ...PAGES, trim: [300, 147] }, elements: [] });
    check('editor: on another spread the centre is moved inside the trim box', near(outside.elements[0].x + 20, 300));
    const dup = placePaste(clip, { pid: 'p1', sid: 's01', info: PAGES, elements: [src[0]] }, { offset: 5 });
    check('editor: duplicate places copies 5 mm right and down', dup.elements[0].x === 25 && dup.elements[0].y === 25);
    check('editor: file paths of an item', pathsOf({ src: 'images/a.jpg', mask: 'assets/m.png', fill: { kind: 'image', image: 'assets/bg.jpg' } }).join() === 'images/a.jpg,assets/m.png,assets/bg.jpg'
      && rewritePaths({ src: 'images/a.jpg' }, { 'images/a.jpg': 'images/a (2).jpg' }).src === 'images/a (2).jpg');
    const keep = localStorage.getItem(CLIP_KEY);
    writeClip(clip);
    const back = readClip();
    check('editor: the clipboard goes through localStorage (another tab can paste)', back && back.pid === 'p1' && back.elements[0].id === 'e5' && JSON.parse(localStorage.getItem(CLIP_KEY)).pliego_clipboard === 1);
    if (keep === null) localStorage.removeItem(CLIP_KEY); else localStorage.setItem(CLIP_KEY, keep);
  }

  // ---------------------------------------------------------------- commands and history (§10.4)
  {
    const doc = { id: 's01', rev: 'r0', info: PAGES, spread: { type: 'pages', elements: [box(0, 0, 10, 10, { id: 'a', 'x-foo': { keep: 1 } }), box(20, 0, 10, 10, { id: 'b' })] } };
    const store = new DocStore({ project: { id: 'p', rev: 'b0', spreads: [PAGES], media: [] }, docs: new Map([['s01', doc]]) });
    const events = [];
    store.onChange((ev) => events.push(ev));
    const original = JSON.stringify(doc.spread);
    const hist = new History({ store });
    const commit = (label, mutate, opts) => {
      const prev = store.elements('s01').slice();
      mutate(store.elements('s01'));
      const cmd = diffChange('s01', label, prev, store.elements('s01').slice(), opts);
      if (cmd) { hist.push(cmd); store.changed('s01'); }
      return cmd;
    };
    commit('Move', (arr) => { arr[0] = moveBy(arr[0], 5, 0); });
    check('editor: an edit replaces the element object and keeps unknown keys', store.element('s01', 'a').x === 5 && store.element('s01', 'a')['x-foo'].keep === 1 && store.counter('s01') === 1);
    const objB = store.element('s01', 'b');
    await hist.undo();
    check('editor: undo restores the document exactly', JSON.stringify(doc.spread) === original && store.element('s01', 'b') === objB, JSON.stringify(doc.spread));
    await hist.redo();
    check('editor: redo applies it again', store.element('s01', 'a').x === 5 && hist.canUndo && !hist.canRedo);
    commit('Delete', (arr) => { arr.splice(1, 1); }, { selBefore: ['b'], selAfter: [] });
    await hist.undo();
    check('editor: undo of a delete puts the item back in its place', store.elements('s01').map((e) => e.id).join() === 'a,b');
    commit('Move', (arr) => { arr[0] = moveBy(arr[0], 1, 0); });
    check('editor: a new step clears redo', !hist.canRedo);
    const n0 = hist.undoStack.length;
    commit('Move', (arr) => { arr[0] = moveBy(arr[0], 1, 0); }, { mergeKey: 'nudge:a' });
    commit('Move', (arr) => { arr[0] = moveBy(arr[0], 1, 0); }, { mergeKey: 'nudge:a' });
    commit('Move', (arr) => { arr[0] = moveBy(arr[0], 1, 0); }, { mergeKey: 'nudge:a' });
    check('editor: consecutive nudges merge into one step', hist.undoStack.length === n0 + 1 && store.element('s01', 'a').x === 9);
    await hist.undo();
    check('editor: undo of merged nudges goes back to before the first', store.element('s01', 'a').x === 6);
    hist.transaction('Two things', () => {
      commit('Move', (arr) => { arr[0] = moveBy(arr[0], 0, 3); });
      commit('Move', (arr) => { arr[1] = moveBy(arr[1], 0, 3); });
    });
    check('editor: a transaction is one step', hist.undoLabel === 'Two things' && store.element('s01', 'b').y === 3);
    await hist.undo();
    check('editor: undo of a transaction undoes all of it', store.element('s01', 'a').y === 0 && store.element('s01', 'b').y === 0);
    {
      const h2 = new History({ store });
      h2.push({ label: 'X', files: ['s01'], sid: 's01', selBefore: [], selAfter: [], do: () => {}, undo: () => {} });
      check('editor: a reload of another file keeps the history; of a touched file clears it (review F7)',
        h2.forget('s02') === false && h2.canUndo && h2.forget('s01') === true && !h2.canUndo);
    }
    // Async commands block undo while they run.
    let release;
    const slow = { label: 'Slow', files: [], sid: null, selBefore: [], selAfter: [], do: () => {}, undo: () => new Promise((r) => { release = r; }) };
    hist.push(slow);
    const p = hist.undo();
    check('editor: undo/redo wait while an async command runs', !hist.canUndo && !hist.canRedo && (await hist.undo()) === false);
    release(); await p;
    check('editor: an async undo finishes', hist.canRedo && hist.redoLabel === 'Slow');
    const failing = { label: 'Fails', files: [], sid: null, selBefore: [], selAfter: [], do: () => {}, undo: () => Promise.reject(new Error('server')) };
    hist.push(failing);
    let threw = false;
    try { await hist.undo(); } catch { threw = true; }
    check('editor: a failed async undo leaves the history as it was', threw && hist.undoLabel === 'Fails' && !hist.busy);
    const g = group('Both', [slow, failing]);
    check('editor: a group touches the files of its commands', g.label === 'Both' && Array.isArray(g.files));
    check('editor: edits notify listeners with the file', events.some((e) => e.file === 's01' && e.kind === 'edit'));
  }

  // ---------------------------------------------------------------- autosave state machine (§7)
  {
    const doc = { id: 's01', rev: 'r0', info: PAGES, spread: { type: 'pages', elements: [box(0, 0, 10, 10, { id: 'a' })] } };
    const store = new DocStore({ project: { id: 'p', rev: 'b0', book: {}, spreads: [PAGES], media: [] }, docs: new Map([['s01', doc]]) });
    const calls = [];
    let mode = 'ok';
    const api = {
      putSpread: async (pid, sid, rev, spread) => {
        calls.push({ sid, rev, x: spread.elements[0].x });
        await sleep(5);
        if (mode === 'net') { const e = new Error('offline'); e.status = 0; e.code = 'network'; throw e; }
        if (mode === 'conflict') { mode = 'ok'; const e = new Error('conflict'); e.status = 409; e.code = 'conflict'; e.extra = { current_rev: 'r-out', current: null }; throw e; }
        if (mode === 'bug') { const e = new Error('invalid'); e.status = 422; e.code = 'invalid'; throw e; }
        if (mode === 'conflict-null') { mode = 'ok'; const e = new Error('conflict'); e.status = 409; e.code = 'conflict'; e.extra = { current_rev: null, current: null }; throw e; }
        if (!rev) { const e = new Error('no If-Match'); e.status = 428; e.code = 'precondition_required'; throw e; }
        return { id: sid, rev: `${rev}+`, changed: true, spread: { elements: [{ id: 'a', _line: 7 }] }, notes: [] };
      },
      spread: async (pid, sid) => ({ id: sid, rev: 'r-get' }),
      project: async () => ({ rev: 'b0' }),
      putBook: async () => ({ rev: 'b1', changed: false }),
    };
    const statuses = [];
    let conflictAsked = 0;
    const sm = new SaveManager({ store, api, debounceMs: 30, maxWaitMs: 200, retryS: [0.03, 0.03], onStatus: (s) => statuses.push(s.state), onConflict: async () => { conflictAsked++; return 'mine'; } });
    sm.enabled = true;
    const rescueKey = sm.rescueKey;
    const edit = (x) => { const arr = store.elements('s01'); arr[0] = { ...arr[0], x }; store.changed('s01'); sm.markDirty('s01'); };
    edit(1); edit(2); edit(3);
    check('editor: autosave waits for the debounce', calls.length === 0 && sm.status().state === 'saving');
    await sleep(80);
    check('editor: one save after the last change, with the whole document and the last rev', calls.length === 1 && calls[0].x === 3 && calls[0].rev === 'r0' && store.rev('s01') === 'r0+' && sm.status().state === 'saved', JSON.stringify(calls));
    check('editor: _line is copied from the answer', store.elements('s01')[0]._line === 7);
    edit(4);
    await sm.flush();
    check('editor: flush saves at once', calls.length === 2 && calls[1].rev === 'r0+' && !sm.pending);
    mode = 'net';
    edit(5);
    await sm.flush();
    check('editor: a network failure shows Not saved and keeps the change', sm.status().state === 'failed' && sm.status().kind === 'network' && sm.isDirty('s01'));
    check('editor: a failed save writes the rescue copy', !!localStorage.getItem(rescueKey) && JSON.parse(localStorage.getItem(rescueKey)).files.s01.doc.elements[0].x === 5);
    mode = 'ok';
    await sleep(120);
    check('editor: it retries by itself and then shows Saved', sm.status().state === 'saved' && !sm.isDirty('s01'), JSON.stringify(sm.status()));
    check('editor: the rescue copy is removed after the save', localStorage.getItem(rescueKey) === null);
    mode = 'conflict';
    edit(6);
    await sm.flush();
    check('editor: a conflict asks; Keep my version saves with the new rev', conflictAsked === 1 && calls[calls.length - 1].rev === 'r-out' && !sm.isDirty('s01'), JSON.stringify(calls.slice(-2)));
    mode = 'conflict-null';
    edit(6.5);
    await sm.flush();
    check('editor: a conflict without a rev reads the rev again, never saves without If-Match (review data-F1)',
      calls[calls.length - 1].rev === 'r-get' && !sm.isDirty('s01') && sm.status().state === 'saved', JSON.stringify(calls.slice(-2)));
    mode = 'bug';
    edit(7);
    await sm.flush();
    const nBug = calls.length;
    await sleep(80);
    check('editor: a problem in Pliego is not retried automatically', sm.status().state === 'failed' && sm.status().kind === 'bug' && calls.length === nBug);
    mode = 'ok';
    sm.retryNow();
    await sm.flush();
    check('editor: Retry saves it', sm.status().state === 'saved');
    // A change made during a save makes the file dirty again; the next save follows.
    edit(8);
    const pSave = sm.save('s01');
    edit(9);
    await pSave;
    await sm.flush();
    check('editor: a change during a save is saved next', calls[calls.length - 1].x === 9 && !sm.pending);
    sm.enabled = false;
    edit(10);
    check('editor: read-only keeps changes unsaved and says so', sm.status().state === 'readonly-unsaved');
    sm.destroy();
    localStorage.removeItem(rescueKey);
    check('editor: arrow keys nudge 1 mm, Shift 10 mm, Alt 0.1 mm', nudgeStep({}) === 1 && nudgeStep({ shiftKey: true }) === 10 && nudgeStep({ altKey: true }) === 0.1);
    {
      // review UX-9: new photos go into free space inside the safe area, several as a grid, never a pile.
      const safe = safeRect({ rect: [201, 0, 201, 147], safe: 10 });
      check('editor: safe area of a page', safe.join() === '211,10,181,127');
      const g = gridPlace([1.5, 1.5, 1.5, 1.5], safe);
      const inside = g.every(([x, y, w, hh]) => x >= 211 - 1e-6 && y >= 10 - 1e-6 && x + w <= 392 + 1e-6 && y + hh <= 137 + 1e-6);
      const apart = g.every((a, i) => g.every((b, j) => i === j || !(a[0] < b[0] + b[2] && b[0] < a[0] + a[2] && a[1] < b[1] + b[3] && b[1] < a[1] + a[3])));
      check('editor: several dropped photos form a grid inside the safe area, without overlap', g.length === 4 && inside && apart, JSON.stringify(g));
      const spot = freeSpot(80, 50, safe, [[211, 10, 181, 60]], [300, 40]);
      check('editor: a dropped photo moves to free space near the drop point', spot[1] >= 70 - 1e-6 && spot[1] + 50 <= 137 + 1e-6, JSON.stringify(spot));
      const keep = freeSpot(80, 50, safe, [], [300, 60]);
      check('editor: with free space it stays where it was dropped', Math.abs(keep[0] - 260) < 1e-6 && Math.abs(keep[1] - 35) < 1e-6, JSON.stringify(keep));
    }
    check('editor: HEIC refusal message names the fix', /HEIC format/.test(uploadMessage('IMG_9.HEIC', { code: 'unsupported_media', extra: { format: 'heic' } })) && /not reachable/.test(uploadMessage('a.jpg', { code: 'network', status: 0 })));
  }

  // ---------------------------------------------------------------- double pages (§9) on the document
  {
    const order = ['cover', 'endpaper-front', 's01', 's02', 's03', 'endpaper-back'];
    const pagesOf = (id) => /^s\d+$/.test(id);
    check('editor: move a double page before another', moveBefore(order, pagesOf, 's03', 's01').join() === 'cover,endpaper-front,s03,s01,s02,endpaper-back');
    check('editor: move to the end stays before the back endpaper', moveBefore(order, pagesOf, 's01', null).join() === 'cover,endpaper-front,s02,s03,s01,endpaper-back'
      && moveBefore(order, pagesOf, 's01', 'endpaper-back').join() === 'cover,endpaper-front,s02,s03,s01,endpaper-back');
    check('editor: dropping on the cover puts it first among the double pages', moveBefore(order, pagesOf, 's02', 'cover').join() === 'cover,endpaper-front,s02,s01,s03,endpaper-back');
    check('editor: the cover and endpapers never move', moveBefore(order, pagesOf, 'cover', 's02') === null && moveBefore(order, pagesOf, 's01', 's01') === null && moveBefore(order, pagesOf, 's01', 's02') === null);
    check('editor: add after the current spread (back endpaper: before it)', addAfter({ id: 's02', type: 'pages' }) === 's02' && addAfter({ id: 'cover', type: 'cover' }) === 'cover' && addAfter({ id: 'endpaper-back', type: 'endpaper-back' }) === null);
    check('editor: delete question names the content', describeContent({ elements: [{ type: 'photo' }, { type: 'photo' }, { type: 'image' }, { type: 'text' }] }) === '3 photos and 1 text' && describeContent({ elements: [] }) === '');

    // Against the mock write API: add, delete, restore and reorder change the document as the server says.
    const { mockFetch, mockReset } = await import('../dev/mock-api.js');
    const H = (extra = {}) => ({ 'X-Pliego-Request': 'edit', 'Content-Type': 'application/json', ...extra });
    const call = async (method, url, body, extra) => {
      const r = await mockFetch(url, { method, headers: H(extra), body: body === undefined ? undefined : JSON.stringify(body) });
      return { status: r.status, body: r.status === 204 ? null : await r.json() };
    };
    try {
      const pid = 'sample-20x15';
      const project = (await call('GET', `/api/projects/${pid}`)).body;
      const docs = new Map();
      for (const info of project.spreads) docs.set(info.id, (await call('GET', `/api/projects/${pid}/spreads/${info.id}`)).body);
      const store = new DocStore({ project, docs });
      const ses = (await call('POST', `/api/projects/${pid}/session`, { client: 'ab'.repeat(16), label: 'Test', take_over: false })).body;
      check('editor(mock): a session is granted', ses.mode === 'edit' && !!ses.session, JSON.stringify(ses));
      const S = { 'X-Pliego-Session': ses.session };
      const pagesBefore = project.geometry.page_count;
      const firstPages = project.spreads.find((s) => s.type === 'pages').id;
      const add = await call('POST', `/api/projects/${pid}/spreads`, { after: firstPages, count: 1 }, { ...S, 'If-Match': store.rev('book') });
      check('editor(mock): add answers 201 with the new spread', add.status === 201 && add.body.created.length === 1, JSON.stringify(add.body).slice(0, 200));
      store.applySpreadsChanged(add.body);
      for (const d of add.body.docs) store.docs.set(d.id, d);
      const newId = add.body.created[0];
      const ids = store.order();
      check('editor(mock): the new double page follows the current one and the page count grows by 2',
        ids.indexOf(newId) === ids.indexOf(firstPages) + 1 && store.project.geometry.page_count === pagesBefore + 2 && store.project.book.spreads.includes(newId));
      const cover = store.doc('cover');
      const coverOk = !cover || !cover.info.origins || (cover.spread.elements || []).filter((e) => e.on).every((e) => e._origin[0] === cover.info.origins[e.on][0]);
      check('editor(mock): cover elements follow the new spine', coverOk);
      const noIfMatch = await call('POST', `/api/projects/${pid}/spreads/reorder`, { order: store.project.book.spreads }, S);
      check('editor(mock): spread operations need If-Match', noIfMatch.status === 428);
      const del = await call('DELETE', `/api/projects/${pid}/spreads/${newId}?rev=${store.rev(newId)}`, undefined, { ...S, 'If-Match': store.rev('book') });
      check('editor(mock): delete moves the file to the trash', del.status === 200 && del.body.deleted.id === newId && !!del.body.deleted.trash);
      store.applySpreadsChanged(del.body);
      store.docs.delete(newId);
      check('editor(mock): after delete the page count is back', store.project.geometry.page_count === pagesBefore && !store.order().includes(newId));
      const res = await call('POST', `/api/projects/${pid}/spreads`, { after: del.body.deleted.after, restore: del.body.deleted.trash }, { ...S, 'If-Match': store.rev('book') });
      store.applySpreadsChanged(res.body);
      for (const d of res.body.docs) store.docs.set(d.id, d);
      check('editor(mock): undo of delete restores the same id in the same place', res.status === 201 && store.order().indexOf(newId) === store.order().indexOf(firstPages) + 1);
      const pagesIds = store.project.book.spreads.filter(pagesOf);
      const moved = moveBefore(store.project.book.spreads, pagesOf, pagesIds[pagesIds.length - 1], pagesIds[0]);
      const ro = await call('POST', `/api/projects/${pid}/spreads/reorder`, { order: moved }, { ...S, 'If-Match': store.rev('book') });
      store.applySpreadsChanged(ro.body);
      check('editor(mock): reorder changes the book order and the labels follow', ro.status === 200 && store.project.book.spreads.join() === moved.join() && store.project.spreads.find((s) => s.id === pagesIds[pagesIds.length - 1]).label === 'Pages 1-2',
        JSON.stringify(store.project.spreads.map((s) => `${s.id}:${s.label}`)));
      const bad = await call('POST', `/api/projects/${pid}/spreads/reorder`, { order: ['endpaper-front', 'cover', ...store.project.book.spreads.filter((x) => x !== 'cover' && x !== 'endpaper-front')] }, { ...S, 'If-Match': store.rev('book') });
      check('editor(mock): the cover and endpapers cannot move', bad.status === 422 && bad.body.error.code === 'not_pages');
      // A save of an unedited spread is a no-op; a stale rev is a conflict.
      const sid = pagesIds[0];
      const put = await call('PUT', `/api/projects/${pid}/spreads/${sid}`, { spread: store.doc(sid).spread }, { ...S, 'If-Match': store.rev(sid) });
      check('editor(mock): saving an unedited spread changes nothing', put.status === 200 && put.body.changed === false && put.body.rev === store.rev(sid));
      const stale = await call('PUT', `/api/projects/${pid}/spreads/${sid}`, { spread: { ...store.doc(sid).spread, label: 'x' } }, { ...S, 'If-Match': 'stale' });
      check('editor(mock): a stale rev answers 409 conflict', stale.status === 409 && stale.body.error.code === 'conflict');
      const other = (await call('POST', `/api/projects/${pid}/session`, { client: 'cd'.repeat(16), label: 'Other', take_over: false })).body;
      check('editor(mock): a second window opens read-only', other.mode === 'read_only' && other.reason === 'locked');
      await call('DELETE', `/api/projects/${pid}/session/${ses.session}`, undefined, S);
    } catch (e) {
      check('editor(mock): double page operations', false, e.stack || e.message);
    } finally {
      mockReset();
    }
  }
}
