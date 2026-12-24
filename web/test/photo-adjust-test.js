// Photo adjustment checks (docs/photo-adjustments.md): the §9.5 maths at the extremes, the dialog's apply logic
// (only changed fields, several photos, Reset, the baked rule), ONE undo step through the real History, Auto,
// the Properties summary, and the renderer drawing the adjusted colour into an export-style canvas.
// Called from test.js: await (await import('./photo-adjust-test.js')).run(check)

import { adjustPixels } from '../js/render/adjust.js';
import { renderSpreadToCanvas } from '../js/render/renderer.js';
import {
  ADJUST_KEYS, draftOf, noChanges, resetDraft, applyChanges, applyToAll, clampAdjust, histogram, autoLevels,
  summary, shadowFor, shadowSize,
} from '../js/editor/photo-adjust.js';
import { diffChange } from '../js/editor/commands.js';
import { History } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';

const px = (r, g, b) => new Uint8ClampedArray([r, g, b, 255]);
const adj = (o = {}) => Object.fromEntries(ADJUST_KEYS.map((k) => [k, o[k] || 0]));
const photo = (id, o = {}) => ({ id, type: 'photo', x: 10, y: 10, w: 50, h: 40, rotation: 0, opacity: 1, src: `images/${id}.jpg`,
  fit: 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null, adjust: adj(), effect: 'none', border: null, shadow: null, render: 'live', baked: null, ...o });
const one = (pixel, a, e = 'none') => { const d = pixel.slice(); adjustPixels(d, a, e); return [d[0], d[1], d[2]]; };

export async function run(check) {
  // ---- maths at the extremes (format §9.5)
  check('adjust: brightness +100 lifts mid-grey (γ = 0.5)', one(px(64, 64, 64), { brightness: 100 })[0] === Math.round(Math.sqrt(64 / 255) * 255));
  check('adjust: brightness −100 darkens mid-grey (γ = 2)', one(px(128, 128, 128), { brightness: -100 })[0] === Math.round((128 / 255) ** 2 * 255));
  check('adjust: brightness ±100 keep black and white', one(px(0, 255, 0), { brightness: 100 }).join() === '0,255,0' && one(px(0, 255, 0), { brightness: -100 }).join() === '0,255,0');
  check('adjust: contrast −100 gives flat grey', one(px(10, 128, 250), { contrast: -100 }).every((v) => v === 128));
  check('adjust: contrast +100 doubles the distance from grey, clamped', (() => {
    const o = one(px(100, 160, 250), { contrast: 100 });
    const w = [100, 160].map((v) => ((v / 255 - 0.5) * 2 + 0.5) * 255);
    return Math.abs(o[0] - w[0]) <= 1 && Math.abs(o[1] - w[1]) <= 1 && o[2] === 255;
  })(), String(one(px(100, 160, 250), { contrast: 100 })));
  check('adjust: saturation −100 is grey (Rec. 709 luma)', (() => { const [r, g, b] = one(px(200, 100, 50), { saturation: -100 }); return r === g && g === b && r === Math.round((0.2126 * 200 + 0.7152 * 100 + 0.0722 * 50)); })());
  check('adjust: saturation +100 pushes colours apart', (() => { const [r, , b] = one(px(200, 100, 50), { saturation: 100 }); return r > 200 && b < 50; })());
  check('adjust: red +255 / −255 saturate the channel (ADR-018)', one(px(1, 2, 3), { red: 255 })[0] === 255 && one(px(254, 2, 3), { red: -255 })[0] === 0);
  check('adjust: offsets are exact 8-bit additions', one(px(100, 100, 100), { red: 10, green: -20, blue: 255 }).join() === '110,80,255');
  check('adjust: sepia turns white into the CSS sepia(1) tint', one(px(255, 255, 255), {}, 'sepia').join() === '255,255,239');
  check('adjust: black & white after saturation', (() => { const [r, g, b] = one(px(200, 100, 50), { saturation: 50 }, 'bw'); return r === g && g === b; })());
  check('adjust: values are clamped to the format ranges', clampAdjust('brightness', 140) === 100 && clampAdjust('red', -300) === -255 && clampAdjust('contrast', 12.6) === 13);

  // ---- apply: only changed fields, the baked rule
  {
    const el = photo('a', { adjust: adj({ contrast: -5 }), effect: 'none' });
    const d = draftOf(el), c = noChanges();
    check('dialog: no change returns the same object (nothing saved)', applyChanges(el, d, c) === el);
    d.adjust.brightness = 10; c.keys.add('adjust.brightness');
    d.adjust.saturation = 20; c.keys.add('adjust.saturation');
    d.effect = 'sepia'; c.keys.add('effect');
    const n = applyChanges(el, d, c);
    check('dialog: brightness, saturation and sepia applied; contrast kept; all nine keys written',
      n.adjust.brightness === 10 && n.adjust.saturation === 20 && n.adjust.contrast === -5 && n.effect === 'sepia' && ADJUST_KEYS.every((k) => k in n.adjust), JSON.stringify(n.adjust));
    check('dialog: the input element is never mutated', el.adjust.brightness === 0 && el.effect === 'none');
    check('dialog: summary names the changes', summary(n) === 'Adjusted: brightness +10, contrast \u22125, saturation +20, sepia', summary(n));
    check('dialog: summary of an untouched photo is empty', summary(photo('z')) === '');

    const baked = photo('b', { render: 'baked', baked: { file: 'import/baked/e1136.png', bbox: [1, 2, 3, 4] }, adjust: adj({ red: 6, green: 6, blue: 6 }) });
    check('baked: unchanged baked photo stays baked (same object)', applyChanges(baked, draftOf(baked), noChanges()) === baked);
    const db = draftOf(baked), cb = noChanges();
    db.adjust.brightness = 15; cb.keys.add('adjust.brightness');
    const nb = applyChanges(baked, db, cb);
    check('baked: an adjustment makes it live and keeps the baked raster (format §6.4)', nb.render === 'live' && nb.baked && nb.baked.file === 'import/baked/e1136.png' && nb.adjust.red === 6 && nb.adjust.brightness === 15);
    const same = draftOf(baked), cs = noChanges();
    cs.keys.add('adjust.red'); // touched but set back to the same value
    check('baked: a slider moved back to its old value changes nothing', applyChanges(baked, same, cs) === baked);
  }

  // ---- border, shadow, rotate/flip
  {
    const el = photo('c');
    const d = draftOf(el), c = noChanges();
    d.border = { width: 3, color: '#ff0000ff' }; c.keys.add('border');
    d.shadow = shadowFor(4); c.keys.add('shadow');
    c.ops.push('right', 'h');
    const n = applyChanges(el, d, c);
    check('dialog: border and shadow written in format shape', n.border.width === 3 && n.border.color === '#ff0000ff' && n.shadow.x === 2 && n.shadow.blur === 4 && n.shadow.color === '#00000080');
    check('dialog: shadow size reads back', shadowSize(n.shadow) === 4 && shadowSize(null) === 2);
    check('dialog: rotate right then flip h uses the Photo section maths', n.turn === 90 && n.flip === 'h');
    const d2 = draftOf(n), c2 = noChanges();
    d2.border = null; c2.keys.add('border'); d2.shadow = null; c2.keys.add('shadow');
    const n2 = applyChanges(n, d2, c2);
    check('dialog: border width 0 and shadow off remove them', n2.border === null && n2.shadow === null);
  }

  // ---- several photos: the first's values shown, changed fields applied to all
  {
    const a = photo('a', { adjust: adj({ brightness: 5, contrast: 30 }) });
    const b = photo('b', { adjust: adj({ brightness: -20, saturation: 40 }), effect: 'bw' });
    const d = draftOf(a), c = noChanges();
    check('multi: the dialog shows the first photo', d.adjust.brightness === 5 && d.adjust.contrast === 30);
    d.adjust.brightness = 12; c.keys.add('adjust.brightness');
    const out = applyToAll([a, b], d, c);
    const na = out.get('a'), nb = out.get('b');
    check('multi: the changed field goes to every photo, the rest stays per photo',
      na.adjust.brightness === 12 && nb.adjust.brightness === 12 && na.adjust.contrast === 30 && nb.adjust.saturation === 40 && nb.effect === 'bw' && nb.adjust.contrast === 0);
    const r = draftOf(a), rc = noChanges();
    rc.ops.push('left');
    resetDraft(r, rc);
    const reset = applyToAll([a, b], r, rc);
    check('reset: every colour slider and the effect back to 0 / Normal on all photos, rotate clicks dropped',
      [...reset.values()].every((x) => ADJUST_KEYS.every((k) => x.adjust[k] === 0) && x.effect === 'none' && x.turn === 0) && reset.size === 2);
  }

  // ---- Apply = ONE undo step (the editor's path: putLive + diffChange + History)
  {
    const project = { id: 'p', rev: 'b0', book: { defaults: { background: '#ffffffff' } }, spreads: [], media: [] };
    const info = { id: 's01', type: 'pages', label: 's01', trim: [100, 60], bleed: 0, bleed_box: [0, 0, 100, 60], pages: [{ role: 'inner', rect: [0, 0, 100, 60] }], folds: [] };
    const doc = { id: 's01', rev: 'r0', info, spread: { type: 'pages', elements: [photo('a'), photo('b', { render: 'baked', baked: { file: 'x.png', bbox: [0, 0, 1, 1] } }), photo('t', { type: 'text' })] } };
    const store = new DocStore({ project, docs: new Map([['s01', doc]]) });
    const hist = new History({ store });
    const dirty = [];
    store.onChange((ev) => { if (ev.kind === 'edit') dirty.push(ev.file); });
    const prev = store.elements('s01').slice();
    const d = draftOf(prev[0]), c = noChanges();
    d.adjust.brightness = 10; c.keys.add('adjust.brightness');
    d.adjust.saturation = -30; c.keys.add('adjust.saturation');
    d.effect = 'sepia'; c.keys.add('effect');
    const out = applyToAll(prev.filter((e) => e.type === 'photo'), d, c);
    for (const n of out.values()) store.putLive('s01', n);
    const cmd = diffChange('s01', 'Edit 2 photos', prev, store.elements('s01').slice());
    hist.push(cmd);
    store.changed('s01', [...cmd.after.els.keys()]);
    const els = () => store.elements('s01');
    check('command: both photos changed, the text box untouched', els()[0].effect === 'sepia' && els()[1].adjust.brightness === 10 && els()[1].render === 'live' && els()[2] === prev[2]);
    await hist.undo();
    check('command: one undo puts both photos back (and the baked one baked)', els()[0].effect === 'none' && els()[1].render === 'baked' && els()[1].adjust.brightness === 0 && !hist.canUndo);
    await hist.redo();
    check('command: redo applies it again', els()[0].adjust.saturation === -30 && els()[1].effect === 'sepia' && hist.canUndo && !hist.canRedo);
    check('command: only that spread is marked to save', dirty.every((f) => f === 's01') && dirty.length >= 1);
  }

  // ---- Auto
  {
    const dark = new Uint32Array(256);
    for (let i = 20; i <= 90; i++) dark[i] = 10; // dark, low contrast
    const a = autoLevels(dark);
    check('auto: a dark flat photo gets more brightness and contrast', a.brightness > 0 && a.contrast > 0, JSON.stringify(a));
    const full = new Uint32Array(256).fill(5);
    const f = autoLevels(full);
    check('auto: a full-range photo is left about as it is', Math.abs(f.brightness) <= 1 && f.contrast <= 1, JSON.stringify(f));
    check('auto: empty histogram suggests nothing', autoLevels(new Uint32Array(256)).brightness === 0);
    const hp = histogram(new Uint8ClampedArray([100, 100, 100, 255, 0, 0, 0, 0]), { red: 10 });
    check('auto: histogram skips transparent pixels and applies the offsets first', hp[Math.round(0.2126 * 110 + 0.7152 * 100 + 0.0722 * 100)] === 1 && hp.reduce((s, v) => s + v, 0) === 1);
  }

  // ---- the renderer draws the adjusted photo (the export path uses the same drawSpread)
  {
    const src = document.createElement('canvas');
    src.width = 8; src.height = 8;
    const sctx = src.getContext('2d');
    sctx.fillStyle = 'rgb(100,150,200)';
    sctx.fillRect(0, 0, 8, 8);
    const store = { best: () => src, request: async () => src, failed: () => false };
    const info = { id: 's', type: 'pages', label: 's', trim: [20, 20], bleed: 0, bleed_box: [0, 0, 20, 20], pages: [{ role: 'inner', rect: [0, 0, 20, 20] }], folds: [] };
    const a = adj({ brightness: 10, saturation: -30, red: 12 });
    const el = photo('p', { x: 0, y: 0, w: 20, h: 20, adjust: a, effect: 'sepia' });
    const project = { id: 'p', book: { defaults: { background: '#ffffffff' } }, spreads: [info], media: [{ path: el.src, width: 8, height: 8 }] };
    const out = document.createElement('canvas');
    await renderSpreadToCanvas(out, project, { id: 's', info, spread: { type: 'pages', elements: [el] } }, store, { scale: 2, area: 'bleed', quality: 'print' });
    const p = out.getContext('2d').getImageData(20, 20, 1, 1).data;
    const want = one(px(100, 150, 200), a, 'sepia');
    check('render: the spread shows exactly the §9.5 colour of the adjusted photo', Math.abs(p[0] - want[0]) <= 1 && Math.abs(p[1] - want[1]) <= 1 && Math.abs(p[2] - want[2]) <= 1, `${[...p].slice(0, 3)} vs ${want}`);
  }
}
