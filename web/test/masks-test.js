// Built-in mask checks (docs/masks.md): stable file names, preview and mask image generation for every shape,
// the apply / remove commands (ONE undo step each through the real History), layouts keeping built-in masks by id,
// and the renderer drawing a masked photo (inside the shape = photo, outside = page).
// Called from test.js: await (await import('./masks-test.js')).run(check)

import {
  MASKS, maskSize, maskName, maskPath, builtinOf, maskLabel, maskPreview, renderMask, maskBlob, maskChange, neededMasks, withMask,
} from '../js/editor/masks.js';
import { extractLayout, applyLayout } from '../js/editor/layouts.js';
import { History } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';
import { renderSpreadToCanvas } from '../js/render/renderer.js';
import { ImageStore } from '../js/render/images.js';

const PAGES = {
  id: 's01', type: 'pages', label: 's01', trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153],
  pages: [{ role: 'inner', rect: [0, 0, 201, 147], safe: 10 }, { role: 'inner', rect: [201, 0, 201, 147], safe: 10 }], folds: [201],
};
const photo = (id, x, y, w, h, more = {}) => ({
  id, type: 'photo', x, y, w, h, rotation: 0, opacity: 1, src: `images/${id}.jpg`, fit: 'fill', zoom: 1, focus: [0.5, 0.5],
  mask: null, mask_invert: false, border: null, shadow: null, render: 'live', ...more,
});

const alphaAt = (c, x, y) => c.getContext('2d').getImageData(x, y, 1, 1).data[3];
const rgbaAt = (c, x, y) => [...c.getContext('2d').getImageData(x, y, 1, 1).data];

export async function run(check) {
  // ---- names
  check('masks: 12 to 16 built-in masks with unique ids', MASKS.length >= 12 && MASKS.length <= 16 && new Set(MASKS.map((m) => m.id)).size === MASKS.length);
  check('masks: size follows the frame aspect, longest side 1024', maskSize(150, 100).join() === '1024,680' && maskSize(100, 150).join() === '680,1024' && maskSize(50, 50).join() === '1024,1024');
  check('masks: nearly equal shapes share a file', maskName('heart', 150, 100) === maskName('heart', 150.4, 100) && maskName('heart', 150, 100) === 'pliego-heart-1024x680.png');
  check('masks: path ↔ id', builtinOf(maskPath('soft-oval', 30, 20)) === 'soft-oval' && builtinOf('assets/masks/Mascara07H.tif') === null
    && builtinOf('assets/masks/pliego-nothing-1024x680.png') === null && builtinOf('../assets/masks/pliego-heart-1024x680.png') === null && builtinOf(null) === null);
  check('masks: labels for built-in and imported masks', maskLabel(maskPath('heart', 1, 1)) === 'Heart' && maskLabel('assets/masks/Mascara07H.tif') === 'Mascara07H.tif');

  // ---- preview and mask image generation
  {
    const bad = [];
    for (const m of MASKS) {
      const c = maskPreview(m.id, 120, 90);
      const centre = alphaAt(c, 60, 48), corner = alphaAt(c, 0, 0);
      const top = c.getContext('2d').getImageData(0, 0, 120, 1).data;
      let clear = 0;
      for (let i = 3; i < top.length; i += 4) if (top[i] < 40) clear++;
      // Edge shapes (scallop, stamp, wave, brush) cut into the edge somewhere along the top row instead.
      const ok = m.group === 'Edges' ? clear > 3 : corner <= 40;
      if (!(centre > 200) || !ok) bad.push(`${m.id} centre ${centre} corner ${corner} clear ${clear}`);
    }
    check('masks: every preview is visible in the middle and clear in the corner', !bad.length, bad.join('; '));
    const circle = maskPreview('circle', 200, 100);
    check('masks: a circle stays round in a wide frame', alphaAt(circle, 100, 50) === 255 && alphaAt(circle, 20, 50) === 0 && alphaAt(circle, 100, 2) > 200);
    const soft = maskPreview('soft-rect', 200, 200);
    const edge = alphaAt(soft, 16, 100);
    check('masks: soft edges fade', edge > 10 && edge < 245 && alphaAt(soft, 100, 100) === 255, `edge ${edge}`);
    const r = maskPreview('rounded-m', 200, 100);
    check('masks: rounded corners cut the corner only', alphaAt(r, 1, 1) === 0 && alphaAt(r, 100, 1) === 255 && alphaAt(r, 1, 50) === 255);
    const img = renderMask('heart', 128, 96);
    const [cr, , , ca] = rgbaAt(img, 64, 50), [kr, , , ka] = rgbaAt(img, 2, 2);
    check('masks: mask image is white on opaque black', cr === 255 && ca === 255 && kr === 0 && ka === 255);
    const blob = await maskBlob('star', 64, 48);
    const bmp = await createImageBitmap(blob);
    check('masks: PNG at the size of the file name', blob.type === 'image/png' && bmp.width === 64 && bmp.height === 48);
  }

  // ---- apply / remove: one undo step each
  {
    const els = [photo('e1', 10, 10, 90, 60, { border: { width: 1, color: '#ffffffff' } }), photo('e2', 110, 10, 60, 90),
      { id: 'e3', type: 'shape', x: 1, y: 1, w: 5, h: 5 }];
    const project = { id: 'p', rev: 'b0', book: {}, spreads: [PAGES], media: [] };
    const store = new DocStore({ project, docs: new Map([['s01', { id: 's01', rev: 'r0', info: PAGES, spread: { type: 'pages', elements: els } }]]) });
    const hist = new History({ store });
    const r1 = maskChange('s01', store.elements('s01'), ['e1', 'e2', 'e3'], 'heart');
    check('masks: apply touches photo frames only and counts hidden borders', r1.changed.length === 2 && r1.borders === 1);
    hist.push(r1.cmd, { applied: false });
    const [a, b, c] = store.elements('s01');
    check('masks: apply sets the path for each frame shape', a.mask === 'assets/masks/pliego-heart-1024x680.png' && b.mask === 'assets/masks/pliego-heart-680x1024.png' && !c.mask);
    check('masks: apply is one undo step', hist.undoStack.length === 1);
    check('masks: needed files listed once each, with pixel sizes', neededMasks(store.elements('s01')).map((m) => `${m.id}:${m.W}x${m.H}`).join() === 'heart:1024x680,heart:680x1024');
    check('masks: applying the same mask again changes nothing', maskChange('s01', store.elements('s01'), ['e1', 'e2'], 'heart').cmd === null);
    const r2 = maskChange('s01', store.elements('s01'), ['e2'], null);
    hist.push(r2.cmd, { applied: false });
    check('masks: remove takes the mask off one frame', store.elements('s01')[1].mask === null && store.elements('s01')[0].mask !== null && hist.undoStack.length === 2);
    await hist.undo();
    check('masks: undo of remove puts it back', store.elements('s01')[1].mask === 'assets/masks/pliego-heart-680x1024.png');
    await hist.undo();
    check('masks: undo of apply clears both', store.elements('s01').every((e) => !e.mask));
    await hist.redo();
    check('masks: redo applies again', store.elements('s01')[0].mask === 'assets/masks/pliego-heart-1024x680.png');
    const inv = withMask({ ...a, mask: a.mask, mask_invert: true }, 'heart');
    check('masks: re-applying clears an inversion', inv.mask_invert === false);
  }

  // ---- layouts keep built-in masks by id, drop file masks
  {
    const src = [photo('e1', 10, 10, 120, 80, { mask: maskPath('heart', 120, 80) }), photo('e2', 210, 10, 100, 100, { mask: 'assets/masks/Mascara07H.tif' }),
      photo('e3', 250, 115, 40, 20, { mask: maskPath('rounded-m', 40, 20), mask_invert: true })];
    const l = extractLayout({ elements: src, info: PAGES, rect: [0, 0, 402, 147], kind: 'double', name: 'M' });
    check('masks: layout keeps built-in masks as builtin:<id>', l.items[0].mask === 'builtin:heart' && l.items[2].mask === 'builtin:rounded-m' && l.items[2].mask_invert === true);
    check('masks: layout drops masks that are files of the book', !('mask' in l.items[1]));
    const BIG = { ...PAGES, trim: [600, 300], pages: [{ role: 'inner', rect: [0, 0, 300, 300] }, { role: 'inner', rect: [300, 0, 300, 300] }], folds: [300] };
    const res = applyLayout(l, { elements: [], info: BIG, rect: [0, 0, 600, 300], defaults: {} });
    const [n1, n2, n3] = res.list;
    check('masks: applying a layout resolves the mask for the new frame shape', n1.mask === maskPath('heart', n1.w, n1.h) && n2.mask === null && n3.mask_invert === true && builtinOf(n3.mask) === 'rounded-m',
      JSON.stringify([n1.mask, n2.mask, n3.mask]));
    const unknown = applyLayout({ ...l, items: [{ ...l.items[0], mask: 'builtin:nope' }] }, { elements: [], info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
    check('masks: an unknown built-in id is ignored', unknown.list[0].mask === null);
  }

  // ---- renderer: inside the mask = photo, outside = page
  {
    const red = document.createElement('canvas');
    red.width = 300; red.height = 200;
    const rc = red.getContext('2d'); rc.fillStyle = '#ff0000'; rc.fillRect(0, 0, 300, 200);
    const el = photo('e1', 0, 0, 150, 100, { src: 'images/red.png', mask: maskPath('circle', 150, 100) });
    const info = { ...PAGES, trim: [150, 100], bleed: 0, bleed_box: [0, 0, 150, 100], pages: [{ role: 'inner', rect: [0, 0, 150, 100] }], folds: [] };
    const store = new ImageStore('p');
    store._entry('images/red.png').loaded.set(0, red);
    const [W, H] = maskSize(150, 100);
    store._entry(el.mask).loaded.set(0, renderMask('circle', W, H));
    const project = { id: 'p', book: { defaults: { background: '#ffffffff' } }, media: [] };
    const doc = { id: 's01', info, spread: { type: 'pages', background: { mode: 'whole', fill: { kind: 'color', color: '#ffffffff' } }, elements: [el] } };
    const canvas = document.createElement('canvas');
    await renderSpreadToCanvas(canvas, project, doc, store, { scale: 2, area: 'trim', quality: 'print' });
    const centre = rgbaAt(canvas, 150, 100), corner = rgbaAt(canvas, 6, 6), side = rgbaAt(canvas, 30, 100);
    check('masks: renderer shows the photo inside the mask and the page outside', centre[0] > 240 && centre[1] < 20 && corner.slice(0, 3).every((v) => v > 240) && side.slice(0, 3).every((v) => v > 240),
      JSON.stringify({ centre, corner, side }));
  }
}
