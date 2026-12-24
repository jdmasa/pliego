// "Photos from LibrePhotos" dialog checks (docs/librephotos.md). The Pliego API is stubbed on editApi.
// Called from test.js: await (await import('./librephotos-test.js')).run(check)

import { qualityNote, selectionText, importLabel, importSummary, qualityText, lpMessage, openLibrePhotos, REDUCED_NOTE } from '../js/editor/librephotos.js';
import { editApi } from '../js/editor/edit-api.js';

const tick = () => new Promise((r) => setTimeout(r, 0));

export async function run(check) {
  check('lp: not signed in → reduced note', qualityNote({ signed_in: false }).kind === 'reduced' && qualityNote(null).text === REDUCED_NOTE);
  check('lp: reduced note says how to get originals', /1530 \u00d7 2040/.test(REDUCED_NOTE) && /Sign in/.test(REDUCED_NOTE));
  check('lp: signed in → originals note', qualityNote({ signed_in: true, username: 'ana' }).text.includes('ana'));
  check('lp: selection text', selectionText(3, 65) === '3 of 65 photos selected' && selectionText(0, 1) === '0 of 1 photo selected');
  check('lp: import label', importLabel(0) === 'Import' && importLabel(1) === 'Import 1 photo' && importLabel(2) === 'Import 2 photos');
  const sum = importSummary([{ quality: 'original' }, { quality: 'reduced' }, { quality: 'original', duplicate_of: 'images/a.jpg' }, { error: 'x' }]);
  check('lp: import summary', sum[0] === '2 photos added (1 original, 1 reduced).' && sum[1] === '1 photo was already in this book.' && sum[2] === '1 photo was not added.', JSON.stringify(sum));
  check('lp: nothing imported', importSummary([])[0] === 'No photos were added.');
  check('lp: quality text', qualityText({ quality: 'reduced', width: 1530, height: 2040 }) === 'Reduced copy, 1530 \u00d7 2040 px');
  check('lp: messages', lpMessage({ code: 'sign_in_failed', message: 'the user name or password is not right' }) === 'The user name or password is not right.'
    && lpMessage({ status: 0, code: 'network' }).startsWith('Pliego is not reachable'));

  // The dialog against a stubbed API.
  const saved = { ...editApi };
  const oldLink = localStorage.getItem('pliego.lpLink');
  localStorage.removeItem('pliego.lpLink');
  const calls = [];
  const account = { server: 'http://lp', signed_in: false, username: '', can_remember: true };
  editApi.lpAlbum = async (link) => { calls.push(['album', link]); return { album: 'k1', title: 'Summer', videos: 1, account,
    photos: [{ hash: 'a1', thumb: 'data:,' }, { hash: 'b2', thumb: 'data:,' }, { hash: 'c3', thumb: 'data:,' }] }; };
  editApi.lpSignIn = async (key, body) => { calls.push(['signin', key, body.username, body.password]); return { account: { ...account, signed_in: true, username: body.username } }; };
  editApi.lpSignOut = async () => ({ account });
  editApi.lpImport = async (pid, album, hash) => { calls.push(['import', pid, album, hash]); return { path: `images/${hash}.jpg`, quality: 'original', width: 4000, height: 3000, media: { path: `images/${hash}.jpg` } }; };
  const added = [];
  let updated = 0;
  const ed = { pid: 'book', session: { editing: true }, store: { addMedia: (m) => added.push(m.path) }, photos: { update: () => updated++ } };
  let dlg = null;
  try {
    dlg = openLibrePhotos(ed);
    const q = (s) => dlg.back.querySelector(s);
    q('.lp-link-row input').value = ' http://lp/public/s/abc ';
    await dlg.resolve();
    check('lp dialog: link sent trimmed', calls[0] && calls[0][1] === 'http://lp/public/s/abc');
    check('lp dialog: title and grid', /Summer · 3 photos \(1 video left out\)/.test(q('.lp-album-title').textContent) && dlg.back.querySelectorAll('.lp-tile').length === 3);
    check('lp dialog: all selected at first', dlg.back.querySelectorAll('.lp-tile.on').length === 3 && /Import 3 photos/.test(q('.modal-actions .primary').textContent));
    check('lp dialog: reduced note and sign-in form', q('.lp-note').textContent === REDUCED_NOTE && !q('.lp-signin').hidden);
    const links = [...dlg.back.querySelectorAll('.lp-toolbar .link-btn')];
    links.find((b) => b.textContent === 'Select none').click();
    check('lp dialog: select none disables Import', q('.modal-actions .primary').disabled && /0 of 3/.test(q('.lp-toolbar .note').textContent));
    dlg.back.querySelectorAll('.lp-tile')[1].click();
    check('lp dialog: click selects one', q('.modal-actions .primary').textContent === 'Import 1 photo');
    const [user, pass] = dlg.back.querySelectorAll('.lp-signin input.text-input');
    user.value = 'ana'; pass.value = 'pw';
    q('.lp-signin').dispatchEvent(new Event('submit', { cancelable: true }));
    await tick(); await tick();
    check('lp dialog: sign in', calls.some((c) => c[0] === 'signin' && c[1] === 'k1' && c[2] === 'ana') && q('.lp-signin').hidden
      && q('.lp-note').classList.contains('signed') && pass.value === '');
    const res = await dlg.runImport();
    check('lp dialog: imports the selection only', res.length === 1 && calls.filter((c) => c[0] === 'import').map((c) => c[3]).join() === 'b2'
      && calls.find((c) => c[0] === 'import')[1] === 'book');
    check('lp dialog: photos added to the book', added.join() === 'images/b2.jpg' && updated === 1);
    check('lp dialog: done tile and summary', dlg.back.querySelector('.lp-tile.done')?.title === 'Original, 4000 \u00d7 3000 px'
      && /1 photo added \(1 original\)/.test(q('.progress-label').textContent));
  } finally {
    dlg?.close();
    Object.assign(editApi, saved);
    if (oldLink === null) localStorage.removeItem('pliego.lpLink'); else localStorage.setItem('pliego.lpLink', oldLink);
  }
  check('lp dialog: read-only book refuses', openLibrePhotos({ session: { editing: false } }) === null);
}
