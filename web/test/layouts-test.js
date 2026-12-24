// Layout checks (docs/layouts.md): extractLayout / applyLayout are pure; the undo step uses the real History.
// Called from test.js: await (await import('./layouts-test.js')).run(check)

import { extractLayout, applyLayout, saveAreas, applyArea, kindsFor, readingOrder, PLACEHOLDER } from '../js/editor/layouts.js';
import { History } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';
import { diffChange } from '../js/editor/commands.js';
import { elementOrigin } from '../js/model/geometry.js';

const PAGES = {
  id: 's01', type: 'pages', trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153],
  pages: [{ role: 'inner', rect: [0, 0, 201, 147], safe: 10 }, { role: 'inner', rect: [201, 0, 201, 147], safe: 10 }], folds: [201],
};
const BIG = { ...PAGES, trim: [600, 300], pages: [{ role: 'inner', rect: [0, 0, 300, 300], safe: 10 }, { role: 'inner', rect: [300, 0, 300, 300], safe: 10 }], folds: [300] };
const COVER = {
  id: 'cover', type: 'cover', trim: [431, 153], bleed: 6,
  pages: [{ role: 'back-cover', rect: [0, 0, 210, 153], safe: 10 }, { role: 'spine', rect: [210, 0, 11, 153], safe: 0 }, { role: 'front-cover', rect: [221, 0, 210, 153], safe: 10 }],
  folds: [210, 221], origins: { back: [0, 0], spine: [210, 0], front: [221, 0] },
};
const ENDP = { id: 'endpaper-front', type: 'endpaper-front', trim: [201, 147], bleed: 3, pages: [{ role: 'endpaper-front', rect: [0, 0, 201, 147], safe: 10 }], folds: [] };

const base = (type, id, x, y, w, h, extra = {}) => ({ type, id, name: 'secret name', x, y, w, h, on: null, rotation: 0, opacity: 1, border: null, shadow: null, locked: false, hidden: false, render: 'live', baked: null, _origin: [0, 0], ...extra });
const photo = (id, x, y, w, h, src = null, extra = {}) => base('photo', id, x, y, w, h, { src, fit: 'fill', zoom: 1.7, focus: [0.2, 0.3], turn: 0, flip: null, mask: 'assets/masks/oval.png', overlay: null, fill: null, ...extra });
const style = { font: 'Georgia', size: 30, color: '#112233ff', bold: true, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
const textBox = (id, x, y, w, h, words = 'My private caption', extra = {}) => base('text', id, x, y, w, h, {
  text: [{ align: 'center', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style, runs: [{ text: words, ...style }] }],
  valign: 'middle', line_height: 'normal', padding: [2, 2, 2, 2], fill: '#ffeecc', overflow: 'visible', ...extra,
});
const near = (a, b, eps) => Math.abs(a - b) <= eps;
const geo = (e) => { const [x, y] = elementOrigin(e); return [x, y, e.w, e.h]; };

export async function run(check) {
  const src = [
    photo('e1', 10, 12, 80, 60, 'images/a.jpg', { rotation: 5, border: { width: 1.5, color: '#ffffffff' }, shadow: { x: 1, y: 1, blur: 2, color: '#00000080' }, opacity: 0.9 }),
    photo('e2', 100, 12, 90, 60, 'images/b.jpg'),
    textBox('e3', 210, 100, 150, 30),
    base('image', 'e4', 20, 90, 30, 30, { src: 'assets/cliparts/globus.png' }),
    photo('e5', 215, 10, 80, 60, 'images/c.jpg', { hidden: true }),
    base('shape', 'e6', 0, 0, 402, 10, { fill: '#c0392b' }),
  ];
  const layout = extractLayout({ elements: src, info: PAGES, rect: [0, 0, 402, 147], kind: 'double', name: 'Test' });
  const json = JSON.stringify(layout);

  // ---- what is kept and what never leaks
  check('layouts: extract keeps photo frames and text boxes only (clipart, shape, hidden left out)',
    layout.items.length === 3 && layout.items.map((i) => i.type).join() === 'photo,photo,text' && layout.kind === 'double'
    && layout.designed_for.width === 402 && layout.designed_for.height === 147, json);
  check('layouts: no photo path, book text, element name, mask or clipart leaks into a layout',
    !/images\/|assets\/|private caption|secret name|oval|globus|\.jpg|"src"|"mask"/.test(json), json);
  check('layouts: text boxes keep a short placeholder and their style',
    layout.items[2].text.placeholder === PLACEHOLDER && layout.items[2].text.font === 'Georgia' && layout.items[2].text.size === 30
    && layout.items[2].text.align === 'center' && layout.items[2].text.background === '#ffeecc' && layout.items[2].text.bold === true, json);
  check('layouts: border, shadow, opacity and rotation are kept',
    layout.items[0].border.width === 1.5 && layout.items[0].shadow.blur === 2 && layout.items[0].opacity === 0.9 && layout.items[0].rotation === 5, json);
  check('layouts: geometry is stored as fractions of the area', near(layout.items[1].x, 100 / 402, 1e-4) && near(layout.items[1].h, 60 / 147, 1e-4));

  // ---- round trip on the same size
  const blank = [base('shape', 'e1', 0, 0, 402, 10, { fill: '#c0392b' })];
  const res = applyLayout(layout, { elements: blank, info: PAGES, rect: [0, 0, 402, 147], defaults: { font: 'Arial' } });
  const made = res.list.filter((e) => res.ids.includes(e.id));
  const want = [src[0], src[1], src[2]];
  check('layouts: round trip reproduces the frames within 0.1 mm',
    made.length === 3 && made.every((m, i) => geo(m).every((v, k) => near(v, geo(want[i])[k], 0.1)) && near(m.rotation, want[i].rotation, 0.01)),
    JSON.stringify(made.map(geo)));
  check('layouts: applied frames are empty, ids are new and unique, existing items stay below',
    made.filter((m) => m.type === 'photo').every((m) => m.src === null) && new Set(res.list.map((e) => e.id)).size === res.list.length
    && res.list[0] === blank[0] && !res.hadContent);
  check('layouts: a new text box holds the placeholder text, in the layout\u2019s style',
    made[2].text[0].runs[0].text === PLACEHOLDER && made[2].text[0].style.font === 'Georgia' && made[2].text[0].align === 'center' && made[2].padding[0] === 2);
  check('layouts: border and shadow come back', made[0].border.width === 1.5 && made[0].shadow.x === 1 && made[0].opacity === 0.9);

  // ---- another format (aspect change)
  const r2 = applyLayout(layout, { elements: [], info: BIG, rect: [0, 0, 600, 300], defaults: {} });
  const m2 = r2.list;
  check('layouts: another format scales the fractions to the target area',
    near(m2[1].x, 600 * 100 / 402, 0.1) && near(m2[1].w, 600 * 90 / 402, 0.1) && near(m2[1].h, 300 * 60 / 147, 0.1), JSON.stringify(m2.map(geo)));
  const hs = 300 / 147;
  check('layouts: font size, border and shadow scale with the page height ratio',
    near(m2[2].text[0].style.size, Math.round(30 * hs * 2) / 2, 0.01) && near(m2[0].border.width, 1.5 * hs, 0.001) && near(m2[0].shadow.blur, 2 * hs, 0.001));

  // ---- single page of a double page
  const right = extractLayout({ elements: src, info: PAGES, rect: [201, 0, 201, 147], kind: 'single', name: 'Right' });
  check('layouts: a single page layout keeps only the items on that page',
    right.items.length === 1 && right.items[0].type === 'text' && near(right.items[0].x, (210 - 201) / 201, 1e-4) && right.designed_for.width === 201);
  const left = extractLayout({ elements: src, info: PAGES, rect: [0, 0, 201, 147], kind: 'single', name: 'Left' });
  check('layouts: the left page layout has the two frames', left.items.length === 2 && left.items.every((i) => i.type === 'photo'));
  const onRight = applyLayout(left, { elements: [], info: PAGES, rect: applyArea(PAGES, 'single', PAGES.pages[1]), defaults: {} });
  check('layouts: a single page layout goes on the chosen page (right page starts at the fold)',
    near(onRight.list[0].x, 201 + 10, 0.1) && near(onRight.list[1].x, 201 + 100, 0.1));
  check('layouts: kinds fit the right spreads',
    applyArea(PAGES, 'double') && applyArea(PAGES, 'cover') === null && applyArea(COVER, 'double') === null && applyArea(COVER, 'single') === null
    && applyArea(ENDP, 'single') && applyArea(ENDP, 'double') === null && kindsFor(PAGES).join() === 'double,single' && kindsFor(COVER).join() === 'cover' && kindsFor(ENDP).join() === 'single');
  check('layouts: save areas: double page + each page / cover front / endpaper page',
    saveAreas(PAGES).map((a) => a.id).join() === 'spread,left,right' && saveAreas(COVER).length === 1 && saveAreas(COVER)[0].kind === 'cover' && saveAreas(ENDP)[0].kind === 'single');

  // ---- cover: front panel, `on` and relative coordinates
  const cov = [photo('e1', 20, 10, 150, 100, 'images/x.jpg', { on: 'front', _origin: [221, 0] })];
  const cl = extractLayout({ elements: cov, info: COVER, rect: applyArea(COVER, 'cover'), kind: 'cover', name: 'C' });
  const ca = applyLayout(cl, { elements: [], info: COVER, rect: applyArea(COVER, 'cover'), defaults: {} });
  check('layouts: a cover layout round-trips on the front panel with `on: front`',
    cl.items.length === 1 && near(cl.items[0].x, 20 / 210, 1e-4) && ca.list[0].on === 'front' && near(ca.list[0].x, 20, 0.1) && near(elementOrigin(ca.list[0])[0], 241, 0.1), JSON.stringify(ca.list[0]));

  // ---- photo refill order
  const filled = [
    photo('e1', 120, 80, 50, 50, 'images/d.jpg'), photo('e2', 10, 10, 50, 50, 'images/a.jpg'), photo('e3', 70, 12, 50, 50, 'images/b.jpg'),
    textBox('e4', 10, 100, 80, 20, 'old words'),
  ];
  const three = { name: 'Three', kind: 'double', designed_for: { width: 402, height: 147 }, items: [
    { type: 'photo', x: 0.5, y: 0.5, w: 0.2, h: 0.4 }, { type: 'photo', x: 0.1, y: 0.05, w: 0.2, h: 0.4 }, { type: 'photo', x: 0.4, y: 0.06, w: 0.2, h: 0.4 }] };
  const rf = applyLayout(three, { elements: filled, info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
  const newFrames = rf.list.filter((e) => rf.ids.includes(e.id));
  const byPos = [...newFrames].sort((a, b) => a.y - b.y || a.x - b.x);
  check('layouts: reading order: first row left to right, then the next row',
    byPos.map((f) => f.src).join() === 'images/a.jpg,images/b.jpg,images/d.jpg', byPos.map((f) => f.src).join());
  check('layouts: old frames and text are replaced, the text is gone', rf.list.length === 3 && rf.removed === 4 && rf.hadContent && !JSON.stringify(rf.list).includes('old words'));
  const two = { ...three, items: three.items.slice(0, 2) };
  const rf2 = applyLayout(two, { elements: filled, info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
  check('layouts: photos that find no frame are left over (they stay in the Photos tab)',
    rf2.placed === 2 && rf2.leftover.join() === 'images/d.jpg' && !JSON.stringify(rf2.list).includes('images/d.jpg'), JSON.stringify(rf2.leftover));
  const four = { ...three, items: [...three.items, { type: 'photo', x: 0.8, y: 0.1, w: 0.1, h: 0.1 }, { type: 'text', x: 0.1, y: 0.8, w: 0.3, h: 0.1, text: { placeholder: 'T', size: 12 } }] };
  const rf4 = applyLayout(four, { elements: filled, info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
  check('layouts: more frames than photos leaves the extra frames empty', rf4.frames === 4 && rf4.placed === 3 && rf4.leftover.length === 0
    && rf4.list.filter((e) => e.type === 'photo' && !e.src).length === 1);

  // ---- what stays: locked items, cliparts, other page
  const mixed = [photo('e1', 10, 10, 50, 50, 'images/a.jpg', { locked: true }), base('image', 'e2', 100, 10, 20, 20, { src: 'assets/c.png' }),
    photo('e3', 250, 10, 50, 50, 'images/z.jpg'), photo('e4', 20, 70, 50, 50, 'images/y.jpg')];
  const rp = applyLayout(two, { elements: mixed, info: PAGES, rect: applyArea(PAGES, 'single', PAGES.pages[0]), defaults: {} });
  check('layouts: locked items, cliparts and the other page are not touched; only the page\u2019s own photos refill',
    rp.list.some((e) => e.id === 'e1') && rp.list.some((e) => e.id === 'e2') && rp.list.some((e) => e.id === 'e3') && !rp.list.some((e) => e.id === 'e4')
    && rp.placed === 1 && rp.removed === 1);
  check('layouts: readingOrder groups a row', readingOrder([{ p: [50, 12] }, { p: [10, 10] }, { p: [5, 40] }], (v) => v.p, 5).map((v) => v.p[0]).join() === '10,50,5');

  // ---- one undo step
  {
    const doc = { id: 's01', rev: 'r0', info: PAGES, spread: { type: 'pages', elements: structuredClone(filled) } };
    const store = new DocStore({ project: { id: 'p', rev: 'b0', spreads: [PAGES], media: [] }, docs: new Map([['s01', doc]]) });
    const hist = new History({ store });
    const before = JSON.stringify(doc.spread);
    const prev = store.elements('s01').slice();
    const out = applyLayout(three, { elements: prev, info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
    const arr = store.elements('s01');
    arr.splice(0, arr.length, ...out.list);
    const cmd = diffChange('s01', 'Apply layout', prev, arr.slice(), { selBefore: [], selAfter: out.ids });
    hist.push(cmd);
    store.changed('s01');
    check('layouts: applying a layout is exactly one undo step', hist.undoStack.length === 1 && store.elements('s01').length === 3);
    await hist.undo();
    check('layouts: one undo brings back the old frames, photos and text', JSON.stringify(doc.spread) === before && hist.undoStack.length === 0, JSON.stringify(doc.spread).slice(0, 200));
    await hist.redo();
    check('layouts: redo applies the layout again', store.elements('s01').length === 3 && store.elements('s01').every((e) => out.ids.includes(e.id)));
  }
}
