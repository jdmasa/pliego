// Polaroid frames (docs/masks.md): overlay names, the window, the element change and the drawn PNG.
// Called from test.js: await (await import('./overlays-test.js')).run(check)

import {
  overlaySize, overlayPath, builtinFrameOf, frameWindow, withFrame, frameChange, neededOverlays, renderFrame, framePreview, captionBox,
} from '../js/editor/overlays.js';
import { captionElement, fitCaption, CAPTION_MIN_SIZE } from '../js/render/renderer.js';
import { layoutText } from '../js/render/text.js';
import { reshaped, needsReshape } from '../js/editor/reshape.js';
import { maskPath } from '../js/editor/masks.js';
import { diffChange } from '../js/editor/commands.js';
import { extractLayout, applyLayout } from '../js/editor/layouts.js';

export async function run(check) {
  check('frames: overlay size keeps the aspect, longest side 2048', overlaySize(150, 100).join() === '2048,1368' && overlaySize(80, 120).join() === '1368,2048');
  const p = overlayPath('polaroid', 150, 100);
  check('frames: path and built-in id', p === 'assets/overlays/pliego-polaroid-2048x1368.png' && builtinFrameOf(p) === 'polaroid' && builtinFrameOf('assets/overlays/gold.png') === null, p);
  const [x, y, w, h] = frameWindow('polaroid', 1000, 1000);
  check('frames: polaroid window has even sides and top, a wide bottom', x === y && x === 55 && w === 890 && h === 1000 - 55 - 200, [x, y, w, h].join());

  const el = { id: 'p1', type: 'photo', w: 150, h: 100, src: 'images/a.jpg', overlay: null, shadow: null, render: 'live' };
  const on = withFrame(el, 'polaroid');
  check('frames: choosing a frame sets the overlay and adds a soft shadow', on.overlay === p && on.shadow && on.shadow.blur > 0);
  const off = withFrame(on, null);
  check('frames: removing takes the overlay and the added shadow away', off.overlay === null && off.shadow === null);
  const own = { ...on, shadow: { x: 3, y: 3, blur: 6, color: '#000000ff' } };
  check('frames: removing keeps a shadow the user chose', withFrame(own, null).shadow.blur === 6);
  const imported = { ...el, overlay: 'assets/overlays/frame-gold.png' };
  check('frames: "No frame" leaves an imported overlay alone', withFrame(imported, null) === imported);
  check('frames: same frame again is no change', withFrame(on, 'polaroid') === on);

  const text = { id: 't1', type: 'text', w: 50, h: 20 };
  const res = frameChange('s01', [el, text], ['p1', 't1'], 'polaroid-cream');
  check('frames: one command, only photo frames change', !!res.cmd && res.changed.length === 1 && res.list[1] === text);
  const need = neededOverlays(res.changed);
  check('frames: needed overlay files', need.length === 1 && need[0].id === 'polaroid-cream' && need[0].W === 2048 && need[0].H === 1368, JSON.stringify(need));

  // Captions (docs/masks.md, "Captions")
  const cap = on.caption;
  const box = captionBox('polaroid', 150, 100);
  check('captions: a polaroid gets an empty caption on its bottom strip', !!cap && cap.text === '' && cap.box.join() === box.join()
    && box[1] > 0.8 && box[1] + box[3] <= 1 && cap.align === 'center' && cap.size >= 6, JSON.stringify(cap));
  const typed = { ...on, caption: { ...cap, text: 'Menorca 2024', color: '#aa0000ff' } };
  const black = withFrame(typed, 'polaroid-black');
  check('captions: another frame keeps the text and a chosen colour, the box follows the card', black.caption.text === 'Menorca 2024' && black.caption.color === '#aa0000ff');
  const plain = withFrame(on, 'polaroid-black');
  check('captions: default ink turns light on the black card', plain.caption.color === '#f2f2f2ff', plain.caption.color);
  check('captions: removing the frame removes the caption', withFrame(typed, null).caption === null);
  const ce = captionElement({ book: { defaults: { font: 'Georgia' } } }, typed);
  check('captions: drawn as a text element in the photo\'s own space', !!ce && Math.abs(ce.x - box[0] * 150) < 1e-6 && Math.abs(ce.y - box[1] * 100) < 1e-6
    && ce.text[0].runs[0].text === 'Menorca 2024' && ce.text[0].style.font === 'Georgia' && ce.valign === 'middle', JSON.stringify(ce && [ce.x, ce.y, ce.w, ce.h]));
  check('captions: two lines become two paragraphs; empty text draws nothing',
    captionElement(null, { ...typed, caption: { ...typed.caption, text: 'a\nb' } }).text.length === 2 && captionElement(null, on) === null);

  // Captions shrink to fit the strip: the chosen size is the largest
  {
    const P = { book: { defaults: { font: 'Arial' } } };
    const sz = (c) => c.text[0].style.size;
    const short = { ...typed, id: 'f1', caption: { ...typed.caption, text: 'Hi', size: 12 } };
    check('captions: short text keeps its size', sz(fitCaption(P, short)) === 12);
    const long = { ...typed, id: 'f2', caption: { ...typed.caption, text: 'Menorca, estiu 2024, amb tota la colla a la platja de sa Mesquida', size: 40 } };
    const fl = fitCaption(P, long);
    check('captions: long text shrinks until it fits the strip', sz(fl) < 40 && sz(fl) >= CAPTION_MIN_SIZE && !layoutText(P, fl).overflow, String(sz(fl)));
    check('captions: shrinking is cached per element', fitCaption(P, long) === fl);
    const word = { ...typed, id: 'f3', caption: { ...typed.caption, text: 'Supercalifragilisticexpialidocious', size: 30 } };
    const fw = fitCaption(P, word);
    check('captions: a long word shrinks instead of breaking', sz(fw) < 30 && layoutText(P, fw).lines.length === 1, String(sz(fw)));
  }

  // Resizing redraws built-in masks and frames for the new shape (docs/masks.md, "Resizing")
  {
    const fr = { ...typed, id: 'r1', mask: maskPath('heart', 150, 100) };
    const wide = { ...fr, w: 200 };
    const r = reshaped(wide);
    check('resize: mask and frame files follow the new shape', r.mask === maskPath('heart', 200, 100) && r.overlay === overlayPath('polaroid', 200, 100), JSON.stringify([r.mask, r.overlay]));
    check('resize: the caption keeps its text and moves to the new strip', r.caption.text === 'Menorca 2024' && r.caption.color === '#aa0000ff'
      && r.caption.box.join() === captionBox('polaroid', 200, 100).join());
    check('resize: same shape or imported files are no change', reshaped(fr) === fr && reshaped({ ...el, w: 300, overlay: 'assets/overlays/gold.png', mask: 'assets/masks/M.tif' }).overlay === 'assets/overlays/gold.png');
    const cmd = diffChange('s01', 'Resize', [fr, el], [wide, { ...el, x: 5 }]);
    check('resize: only resized frames with built-in shapes need redrawing', needsReshape(cmd).join() === 'r1');
    const big = { ...fr, w: 300, h: 200 };
    check('resize: a uniform scale keeps the files', needsReshape(diffChange('s01', 'Resize', [fr], [big])).length === 0);
  }

  // Layouts keep a built-in frame by id and its caption style, never the text (docs/layouts.md)
  {
    const PAGES = { type: 'pages', trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153], folds: [201],
      pages: [{ role: 'inner', rect: [0, 0, 201, 147] }, { role: 'inner', rect: [201, 0, 201, 147] }] };
    const a = { ...typed, id: 'e1', x: 10, y: 10, rotation: 0, caption: { ...typed.caption, font: 'Ink Free', size: 20, align: 'left' } };
    const b = { ...el, id: 'e2', x: 220, y: 10, overlay: 'assets/overlays/frame-gold.png' };
    const l = extractLayout({ elements: [a, b], info: PAGES, rect: [0, 0, 402, 147], kind: 'double', name: 'P' });
    const [i1, i2] = l.items;
    check('layouts: a built-in frame is kept by id with the caption style, no text', i1.frame === 'builtin:polaroid' && i1.caption.font === 'Ink Free'
      && i1.caption.size === 20 && i1.caption.align === 'left' && i1.caption.color === '#aa0000ff' && !('text' in i1.caption), JSON.stringify(i1));
    check('layouts: an imported overlay file is not kept', !('frame' in i2) && !('caption' in i2));
    const BIG = { ...PAGES, trim: [804, 294], pages: [{ role: 'inner', rect: [0, 0, 402, 294] }, { role: 'inner', rect: [402, 0, 402, 294] }], folds: [402] };
    const r = applyLayout(l, { elements: [], info: BIG, rect: [0, 0, 804, 294], defaults: {} });
    const n1 = r.list[0];
    check('layouts: applying redraws the frame for the new shape with an empty caption in the saved style',
      n1.overlay === overlayPath('polaroid', n1.w, n1.h) && n1.caption.text === '' && n1.caption.font === 'Ink Free' && n1.caption.size === 40
      && n1.caption.align === 'left' && n1.caption.box.join() === captionBox('polaroid', n1.w, n1.h).join(), JSON.stringify(n1.caption));
    check('layouts: the overlay file is listed for storing', neededOverlays(r.list).length === 1);
    const unknown = applyLayout({ ...l, items: [{ ...i1, frame: 'builtin:nope' }] }, { elements: [], info: PAGES, rect: [0, 0, 402, 147], defaults: {} });
    check('layouts: an unknown frame id is ignored', unknown.list[0].overlay === null && !unknown.list[0].caption);
  }

  const prev = framePreview('polaroid-black', 108, 72);
  check('frames: the tab preview is a page canvas (it can be styled and shown)', prev instanceof HTMLCanvasElement && !!prev.style && prev.width === 108);

  const c = /** @type {any} */ (renderFrame('polaroid', 200, 200));
  const px = (cx, cy) => c.getContext('2d').getImageData(cx, cy, 1, 1).data;
  check('frames: the window is transparent and the card opaque', px(100, 80)[3] === 0 && px(100, 190)[3] === 255 && px(3, 100)[3] === 255);
}
