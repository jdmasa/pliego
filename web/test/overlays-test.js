// Polaroid frames (docs/masks.md): overlay names, the window, the element change and the drawn PNG.
// Called from test.js: await (await import('./overlays-test.js')).run(check)

import {
  overlaySize, overlayPath, builtinFrameOf, frameWindow, withFrame, frameChange, neededOverlays, renderFrame, framePreview,
} from '../js/editor/overlays.js';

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

  const prev = framePreview('polaroid-black', 108, 72);
  check('frames: the tab preview is a page canvas (it can be styled and shown)', prev instanceof HTMLCanvasElement && !!prev.style && prev.width === 108);

  const c = /** @type {any} */ (renderFrame('polaroid', 200, 200));
  const px = (cx, cy) => c.getContext('2d').getImageData(cx, cy, 1, 1).data;
  check('frames: the window is transparent and the card opaque', px(100, 80)[3] === 0 && px(100, 190)[3] === 255 && px(3, 100)[3] === 255);
}
