// Background colour checks (docs/backgrounds.md): hex validation, recent colours, the apply commands
// (double page / one page / all pages / book default), each ONE undo step through the real History, and the
// renderer filling an export canvas ("adapt" mapping: bleed_box larger than the trim) with the new colour.
// Called from test.js: await (await import('./backgrounds-test.js')).run(check)

import {
  parseHex, colourOf, withFill, colourFill, changesFor, backgroundCommand, bookDefaultCommand, partsFor,
  recentColours, addRecent, RECENT_MAX, colourAt, bookColours,
} from '../js/editor/backgrounds.js';
import { History } from '../js/editor/history.js';
import { DocStore } from '../js/editor/doc-store.js';
import { renderSpreadToCanvas } from '../js/render/renderer.js';
import { ImageStore } from '../js/render/images.js';

const PAGES = (id) => ({
  id, type: 'pages', label: id, trim: [402, 147], bleed: 3, bleed_box: [-3, -3, 408, 153],
  pages: [{ role: 'inner', rect: [0, 0, 201, 147], safe: 10 }, { role: 'inner', rect: [201, 0, 201, 147], safe: 10 }], folds: [201],
});
const COVER = {
  id: 'cover', type: 'cover', label: 'Cover', trim: [431, 153], bleed: 6,
  pages: [{ role: 'back-cover', rect: [0, 0, 210, 153] }, { role: 'spine', rect: [210, 0, 11, 153] }, { role: 'front-cover', rect: [221, 0, 210, 153] }], folds: [210, 221],
};
const WHITE = { mode: 'whole', fill: { kind: 'color', color: '#ffffffff' } };
const doc = (info, bg = WHITE) => ({ id: info.id, rev: 'r0', info, spread: { type: info.type, background: structuredClone(bg), elements: [{ id: 'e1', type: 'shape', x: 1, y: 1, w: 5, h: 5 }] } });

function fakeStorage() {
  const m = new Map();
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k) };
}

function setup() {
  const project = { id: 'p', rev: 'b0', book: { cover: { layout: 'wrap' }, defaults: { background: '#ffffffff', font: 'Arial' } }, spreads: [COVER, PAGES('s01'), PAGES('s02')], media: [] };
  const docs = new Map([['cover', doc(COVER)], ['s01', doc(project.spreads[1])], ['s02', doc(project.spreads[2], { mode: 'whole', fill: { kind: 'color', color: '#336699ff' } })]]);
  const store = new DocStore({ project, docs });
  const dirty = [];
  store.onChange((ev) => { if (ev.kind === 'edit') dirty.push(ev.file); });
  return { project, store, hist: new History({ store }), dirty };
}

export async function run(check) {
  // ---- hex validation
  check('bg: hex #abc → #aabbcc', parseHex('#abc') === '#aabbcc');
  check('bg: hex without # and upper case', parseHex(' F4E9D8 ') === '#f4e9d8');
  check('bg: bad hex refused', [null, '', '#12', '#12345', '#1234567', '#ggg000', 'red', '#ffffff80'].every((x) => parseHex(x) === null));
  check('bg: colourOf reads "#rrggbbaa" and refuses images and transparent', colourOf({ kind: 'color', color: '#AABBCCFF' }) === '#aabbcc'
    && colourOf({ kind: 'image', image: 'x.jpg' }) === null && colourOf('#ffffff00') === null);

  // ---- parts
  check('bg: parts of a double page and a wrap cover', partsFor(PAGES('x'), {}).join() === 'left,right'
    && partsFor(COVER, { book: { cover: { layout: 'wrap' } } }).join() === 'back,spine,front'
    && partsFor(COVER, { book: { cover: { layout: 'one-piece' } } }).length === 0);

  // ---- withFill
  const lr = ['left', 'right'];
  const left = withFill(WHITE, 'left', colourFill('#f8dede'), lr, '#ffffff');
  check('bg: one page splits the background and keeps the other page', left.mode === 'split' && colourOf(left.left) === '#f8dede' && colourOf(left.right) === '#ffffff', JSON.stringify(left));
  const back = withFill(left, 'left', colourFill('#ffffff'), lr, '#ffffff');
  check('bg: equal pages collapse back to one colour', back.mode === 'whole' && colourOf(back.fill) === '#ffffff', JSON.stringify(back));
  check('bg: withFill never mutates its input', WHITE.mode === 'whole' && colourOf(WHITE.fill) === '#ffffff');
  check('bg: mixed pages show no single colour', colourAt(left, 'whole', lr, '#ffffff') === null && colourAt(left, 'right', lr, '#ffffff') === '#ffffff');

  // ---- apply to the double page: one undo step, only that file
  {
    const { store, hist, dirty } = setup();
    const ch = changesFor(store, ['s01'], 'whole', colourFill('#dbe9f6'));
    hist.push(backgroundCommand({ label: 'x', changes: ch, sid: 's01' }), { applied: false });
    const bg = store.doc('s01').spread.background;
    check('bg: double page gets the colour', colourOf(bg.fill) === '#dbe9f6' && dirty.join() === 's01', `${JSON.stringify(bg)} ${dirty}`);
    check('bg: items are not touched', store.doc('s01').spread.elements.length === 1 && store.doc('s01').spread.elements[0].x === 1);
    await hist.undo();
    check('bg: undo puts the colour back in one step', colourOf(store.doc('s01').spread.background.fill) === '#ffffff' && !hist.canUndo);
    check('bg: re-applying the same colour changes nothing', changesFor(store, ['s02'], 'whole', colourFill('#336699')).length === 0);
  }

  // ---- apply to one page with a custom hex
  {
    const { store, hist } = setup();
    hist.push(backgroundCommand({ label: 'x', changes: changesFor(store, ['s01'], 'right', colourFill(parseHex('#a5533a'))), sid: 's01' }), { applied: false });
    const bg = store.doc('s01').spread.background;
    check('bg: right page only', bg.mode === 'split' && colourOf(bg.right) === '#a5533a' && colourOf(bg.left) === '#ffffff', JSON.stringify(bg));
    await hist.undo();
    check('bg: undo of a page colour gives the whole background back', store.doc('s01').spread.background.mode === 'whole');
    hist.push(backgroundCommand({ label: 'x', changes: changesFor(store, ['cover'], 'spine', colourFill('#1f2f4d')), sid: 'cover' }), { applied: false });
    const cb = store.doc('cover').spread.background;
    check('bg: a cover panel (wrap cover) splits into back, spine, front', cb.mode === 'split' && colourOf(cb.spine) === '#1f2f4d' && colourOf(cb.front) === '#ffffff' && colourOf(cb.back) === '#ffffff', JSON.stringify(cb));
  }

  // ---- apply to all pages (cover excluded), one step
  {
    const { store, hist, dirty } = setup();
    const ch = changesFor(store, ['s01', 's02'], 'whole', colourFill('#fbf1c7'));
    hist.push(backgroundCommand({ label: 'all', changes: ch, sid: 's01' }), { applied: false });
    const ok = ['s01', 's02'].every((s) => colourOf(store.doc(s).spread.background.fill) === '#fbf1c7');
    check('bg: all pages get the colour, the cover does not', ok && colourOf(store.doc('cover').spread.background.fill) === '#ffffff' && dirty.join() === 's01,s02', dirty.join());
    check('bg: all pages is one undo step', hist.undoStack.length === 1);
    await hist.undo();
    check('bg: undo of all pages restores every page', colourOf(store.doc('s01').spread.background.fill) === '#ffffff' && colourOf(store.doc('s02').spread.background.fill) === '#336699');
  }

  // ---- book default
  {
    const { store, hist, dirty, project } = setup();
    const cmd = bookDefaultCommand(store, '#f6efdf');
    check('bg: book default lists the spreads that show the old default', cmd.following.join() === 'cover,s01', cmd.following.join());
    hist.push(cmd, { applied: false });
    check('bg: book default saves only the book file', dirty.join() === 'book' && project.book.defaults.background === '#f6efdfff' && project.book.defaults.font === 'Arial', dirty.join());
    check('bg: pages on the default follow, pages with their own colour keep it',
      colourOf(store.doc('s01').spread.background.fill) === '#f6efdf' && colourOf(store.doc('s02').spread.background.fill) === '#336699');
    await hist.undo();
    check('bg: undo of the book default', project.book.defaults.background === '#ffffffff' && colourOf(store.doc('s01').spread.background.fill) === '#ffffff');
    check('bg: colours in this book, most used first', bookColours(store).join() === '#ffffff,#336699');
  }

  // ---- recent colours (per user: localStorage)
  {
    const st = fakeStorage();
    check('bg: no recent colours at first', recentColours(st).length === 0);
    addRecent('#ABC', st); addRecent('#ffffff', st); addRecent('#aabbcc', st); addRecent('nope', st);
    check('bg: recent colours, most recent first, no duplicates, invalid ignored', recentColours(st).join() === '#aabbcc,#ffffff');
    for (let i = 0; i < 20; i++) addRecent(`#0000${String(i).padStart(2, '0')}`, st);
    check('bg: recent colours are capped', recentColours(st).length === RECENT_MAX && recentColours(st)[0] === '#000019');
    st.setItem('pliego.recentColours', '{broken');
    check('bg: a broken recent list reads as empty', recentColours(st).length === 0);
  }

  // ---- renderer: an export canvas larger than the spread ("adapt" mapping) is filled with the new colour
  {
    const info = { ...PAGES('s01'), bleed_box: [-20, -10, 442, 167] };
    const project = { id: 'p', book: { defaults: { background: '#ffffffff' } }, spreads: [info], media: [], fonts: [] };
    const d = doc(info, { mode: 'split', left: { kind: 'color', color: '#dcefe2ff' }, right: { kind: 'color', color: '#5c1f2bff' } });
    d.spread.elements = [];
    const canvas = document.createElement('canvas');
    await renderSpreadToCanvas(canvas, project, d, new ImageStore('p'), { scale: 1, area: 'bleed', quality: 'thumb' });
    const ctx = canvas.getContext('2d');
    const px = (x, y) => [...ctx.getImageData(x, y, 1, 1).data].slice(0, 3).join();
    check('bg: adapt canvas — outer left edge has the left page colour', px(1, 1) === '220,239,226', `${canvas.width}x${canvas.height} ${px(1, 1)}`);
    check('bg: adapt canvas — outer right edge has the right page colour', px(canvas.width - 2, canvas.height - 2) === '92,31,43', px(canvas.width - 2, canvas.height - 2));
  }
}
