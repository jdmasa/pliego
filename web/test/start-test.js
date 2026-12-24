// Start screen checks (docs/start-screen.md): the drag-highlight state machine and the "New photobook" dialog logic.
// Called from test.js: await (await import('./start-test.js')).run(check)

import { DragState, DRAG_IDLE_MS } from '../js/ui/drag-watch.js';
import { cm, groupFormats, pageChoices, nearestPages, parseCm, validateNewBook, describeFormat } from '../js/ui/new-book.js';
import { deleteTitle, deleteConfirmText, deleteDoneText, deleteErrorText } from '../js/ui/delete-book.js';
import { endpaperSwitches, endpaperDoneText } from '../js/editor/book-settings.js';
import { t, tn, getLang } from '../js/i18n.js';
import CA from '../js/i18n/ca.js';

export async function run(check) {
  // ---- drag highlight: shows only during a file drag, always clears
  const feed = (st, ...evs) => evs.map(([t, o]) => st.feed(t, o));
  let st = new DragState();
  feed(st, ['enter', { files: false }], ['over', { files: false }]);
  check('start: a drag without files does not highlight', !st.active);
  feed(st, ['enter', { files: true, now: 0 }]);
  check('start: a file drag highlights', st.active);
  feed(st, ['enter', { files: true, now: 1 }], ['leave'], ['leave', { outside: false }]);
  check('start: enter/leave of children keep a balanced depth', !st.active && st.depth === 0);
  feed(st, ['enter', { files: true }], ['enter', { files: true }], ['leave'], ['leave']);
  check('start: leaving the last element clears', !st.active);
  feed(st, ['enter', { files: true }], ['enter', { files: true }], ['leave', { outside: true }]);
  check('start: leaving the window clears at once', !st.active && st.depth === 0);
  for (const t of ['drop', 'end', 'escape', 'blur']) {
    st = new DragState();
    feed(st, ['enter', { files: true }], ['over', { files: true }]);
    feed(st, [t]);
    check(`start: ${t} clears the highlight`, !st.active && st.depth === 0);
  }
  st = new DragState();
  feed(st, ['over', { files: true, now: 100 }]);
  check('start: dragover alone highlights', st.active);
  feed(st, ['tick', { now: 100 + DRAG_IDLE_MS - 1 }]);
  const still = st.active;
  const changed = st.feed('tick', { now: 100 + DRAG_IDLE_MS + 1 });
  check('start: no dragover for a while clears a stuck highlight', still && changed && !st.active);
  check('start: a stray leave when idle changes nothing', !new DragState().feed('leave'));

  // ---- New photobook dialog logic
  check('newbook: cm', cm(210) === '21' && cm(201) === '20.1' && cm(147) === '14.7');
  check('newbook: parseCm', parseCm('21') === 210 && parseCm('20,5') === 205 && Number.isNaN(parseCm('abc')) && Number.isNaN(parseCm('')) && Number.isNaN(parseCm('-3')));
  const pg = { min: 20, max: 60, step: 10, default: 20 };
  check('newbook: page choices follow min/max/step', pageChoices(pg).join() === '20,30,40,50,60' && pageChoices({ min: 2, max: 10, step: 2 }).join() === '2,4,6,8,10');
  check('newbook: nearest page count', nearestPages(34, pg) === 30 && nearestPages(35, pg) === 40 && nearestPages(NaN, pg) === 20 && nearestPages(500, pg) === 60);
  const formats = [
    { id: 'a', group: 'FotoPrix', name: 'A', pages: pg, page: { width: 200, height: 150 }, cover: {}, endpapers: true },
    { id: 'b', group: 'Hofmann', name: 'B', pages: pg },
    { id: 'c', group: 'FotoPrix', name: 'C', pages: pg },
    { id: 'custom', group: 'Other', name: 'Custom', custom: true, pages: { min: 2, max: 500, step: 2, default: 20 } },
  ];
  check('newbook: formats group by provider in order', groupFormats(formats).map((g) => `${g.group}:${g.formats.length}`).join() === 'FotoPrix:2,Hofmann:1,Other:1');
  const ok = validateNewBook({ title: '  Summer  ', format: formats[0], pages: 20 });
  check('newbook: valid request', ok.ok && ok.req.title === 'Summer' && ok.req.format === 'a' && ok.req.pages === 20);
  check('newbook: empty title', validateNewBook({ title: '  ', format: formats[0], pages: 20 }).errors.title);
  check('newbook: long title', validateNewBook({ title: 'x'.repeat(121), format: formats[0], pages: 20 }).errors.title);
  check('newbook: control characters in the title', validateNewBook({ title: 'a\nb', format: formats[0], pages: 20 }).errors.title);
  check('newbook: no format', validateNewBook({ title: 'x', format: null, pages: 20 }).errors.format);
  check('newbook: page count off the step', validateNewBook({ title: 'x', format: formats[0], pages: 25 }).errors.pages
    && validateNewBook({ title: 'x', format: formats[0], pages: 70 }).errors.pages);
  const cu = validateNewBook({ title: 'x', format: formats[3], pages: 20, width: '21', height: '29,7' });
  check('newbook: custom size in cm is sent as mm', cu.ok && cu.req.width === 210 && cu.req.height === 297);
  check('newbook: custom size limits', validateNewBook({ title: 'x', format: formats[3], pages: 20, width: '2', height: '21' }).errors.width
    && validateNewBook({ title: 'x', format: formats[3], pages: 20, width: '21', height: '90' }).errors.height);
  check('newbook: describeFormat', describeFormat(formats[0]).includes('20 × 15 cm') && describeFormat(formats[0]).includes('endpapers')
    && describeFormat(formats[3], '21', '21').includes('21 × 21 cm'));
  // ---- endpapers choice in New photobook
  const epOn = validateNewBook({ title: 'x', format: formats[0], pages: 20, endpapers: true });
  const epOff = validateNewBook({ title: 'x', format: formats[0], pages: 20, endpapers: false });
  check('newbook: endpapers choice is sent', epOn.req.endpapers === true && epOff.req.endpapers === false && !('endpapers' in ok.req));

  // ---- delete a book (web/js/ui/delete-book.js)
  check('delete: title in plain English', deleteTitle('Summer in Menorca') === 'Delete \u201cSummer in Menorca\u201d?');
  const dt = deleteConfirmText('D:\\Books\\.trash');
  check('delete: says where the book goes and where to get it back',
    dt.includes('moved to the Pliego trash folder') && dt.includes('your photos stay in it') && dt.includes('get it back from D:\\Books\\.trash.'));
  check('delete: server mode has no path to show', deleteConfirmText('').includes('.trash folder inside the Pliego projects folder'));
  check('delete: done and error texts', deleteDoneText('A') === '\u201cA\u201d was moved to the Pliego trash.'
    && deleteErrorText({ code: 'locked' }).includes('open in another window') && deleteErrorText({ code: 'x', message: 'boom' }).includes('boom'));

  // ---- book settings: endpapers (web/js/editor/book-settings.js)
  check('settings: switches default to on', endpaperSwitches({}).front && endpaperSwitches({ endpapers: { front: false, back: true } }).back
    && !endpaperSwitches({ endpapers: { front: false, back: true } }).front);
  check('settings: messages', endpaperDoneText({ front: true }, { restored: ['endpaper-front'] }).includes('again, with what it held')
    && endpaperDoneText({ back: false }, {}).includes('last page is no longer a single page')
    && endpaperDoneText({ front: true }, {}) === 'The first page is now a single page.');

  // ---- interface language (docs/i18n.md): the checks pin English; the Catalan dictionary has the start screen
  if (getLang() === 'en') {
    check('i18n: English stays English', t('New photobook') === 'New photobook' && tn(2, '{n} project', '{n} projects') === '2 projects'
      && t('Delete {name}…', { name: 'A' }) === 'Delete A…');
  }
  check('i18n: Catalan entries for the start screen', CA['New photobook'] === 'Fotollibre nou' && CA['Language'] === 'Idioma'
    && CA['Export for printing'] && CA['{n} projects'] === '{n} llibres');
}
