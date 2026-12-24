// Photos from a LibrePhotos server (docs/librephotos.md): paste a shared album link, see its photos, sign in
// for the original files (else LibrePhotos gives reduced copies), import the chosen ones into the book. The
// Pliego server does every request to LibrePhotos; this dialog only talks to Pliego (editApi.lp*).

import { h, icon } from '../util/dom.js';
import { editApi } from './edit-api.js';
import { toast } from './dialogs.js';
import { t, tn } from '../i18n.js';

export const REDUCED_NOTE = t('These are reduced copies (about 1530 \u00d7 2040). Sign in to your LibrePhotos to get the original photos.');
const LINK_KEY = 'pliego.lpLink';

/** The note above the grid for an account state ({signed_in, username}). */
export function qualityNote(account) {
  if (account && account.signed_in) {
    return { kind: 'signed', text: account.username ? t('Signed in as {user}. Pliego downloads the original photos.', { user: account.username }) : t('Signed in. Pliego downloads the original photos.') };
  }
  return { kind: 'reduced', text: REDUCED_NOTE };
}

/** "3 of 65 photos selected". */
export function selectionText(selected, total) {
  return tn(total, '{selected} of {n} photo selected', '{selected} of {n} photos selected', { selected: String(selected) });
}

/** The text of the Import button. */
export function importLabel(selected) {
  return selected ? tn(selected, 'Import {n} photo', 'Import {n} photos') : t('Import');
}

/** A user-facing message for a failed LibrePhotos call. */
export function lpMessage(err) {
  const code = err && err.code;
  if (code === 'network' || (err && err.status === 0)) return t('Pliego is not reachable. Try again.');
  if (code === 'locked' || code === 'session_expired') return t('This book is read-only in this window.');
  if (code === 'album_expired') return t('Open the link again (click Show photos).');
  return (err && err.message) ? `${err.message.charAt(0).toUpperCase()}${err.message.slice(1)}.`.replace(/\.\.$/, '.') : t('Something went wrong.');
}

/**
 * The summary of an import: results are the server answers ({quality, width, height, duplicate_of}) or
 * {error}. Returns the lines to show.
 */
export function importSummary(results) {
  const ok = results.filter((r) => !r.error && !r.duplicate_of);
  const dups = results.filter((r) => !r.error && r.duplicate_of).length;
  const errors = results.filter((r) => r.error).length;
  const count = (q) => ok.filter((r) => r.quality === q).length;
  const lines = [];
  if (ok.length) {
    const parts = [];
    if (count('original')) parts.push(t('{n} original', { n: count('original') }));
    if (count('copy')) parts.push(t('{n} full size without details', { n: count('copy') }));
    if (count('reduced')) parts.push(t('{n} reduced', { n: count('reduced') }));
    lines.push(tn(ok.length, '{n} photo added ({list}).', '{n} photos added ({list}).', { list: parts.join(', ') }));
  }
  if (dups) lines.push(tn(dups, '{n} photo was already in this book.', '{n} photos were already in this book.'));
  if (errors) lines.push(tn(errors, '{n} photo was not added.', '{n} photos were not added.'));
  if (!lines.length) lines.push(t('No photos were added.'));
  return lines;
}

/** One line per imported photo, for the tile's tooltip. */
export function qualityText(r) {
  const size = r.width && r.height ? `${r.width} \u00d7 ${r.height} px` : '';
  const q = { original: t('Original'), copy: t('Full size, without the photo details'), reduced: t('Reduced copy') }[r.quality] || '';
  return [q, size].filter(Boolean).join(', ');
}

/** Open the "From LibrePhotos" dialog. @param {any} ed the Editor */
export function openLibrePhotos(ed) {
  if (!ed.session?.editing) { toast(t('This book is read-only in this window.'), 'error'); return null; }
  const prev = /** @type {HTMLElement|null} */ (document.activeElement);
  /** @type {any} */
  let album = null;
  let busy = false;
  const selected = new Set();
  const tiles = new Map(); // hash → li

  const link = h('input', { class: 'text-input', type: 'url', placeholder: 'http://my-librephotos:3000/public/s/abc123def456',
    'aria-label': t('Album link'), value: localStorage.getItem(LINK_KEY) || '' });
  const showBtn = h('button', { type: 'button', class: 'btn primary' }, t('Show photos'));
  const linkErr = h('p', { class: 'form-error', hidden: true });
  const title = h('h3', { class: 'lp-album-title' });
  const note = h('div', { class: 'lp-note' });
  const user = h('input', { class: 'text-input', autocomplete: 'username', 'aria-label': t('User name'), placeholder: t('User name') });
  const pass = h('input', { class: 'text-input', type: 'password', autocomplete: 'current-password', 'aria-label': t('Password'), placeholder: t('Password') });
  const remember = h('input', { type: 'checkbox' });
  const rememberRow = h('label', { class: 'radio' }, remember, h('span', null, t('Stay signed in on this computer')));
  const signInBtn = h('button', { type: 'submit', class: 'btn' }, t('Sign in'));
  const signErr = h('p', { class: 'form-error', hidden: true });
  const signForm = h('form', { class: 'lp-signin', onsubmit: (e) => { e.preventDefault(); signIn(); } },
    h('div', { class: 'lp-signin-row' }, user, pass, signInBtn), rememberRow, signErr);
  const signOutBtn = h('button', { type: 'button', class: 'link-btn', onclick: () => signOut() }, t('Sign out'));
  const count = h('span', { class: 'note' });
  const allBtn = h('button', { type: 'button', class: 'link-btn', onclick: () => selectAll(true) }, t('Select all'));
  const noneBtn = h('button', { type: 'button', class: 'link-btn', onclick: () => selectAll(false) }, t('Select none'));
  const grid = h('ul', { class: 'lp-grid' });
  const progressFill = h('div', { class: 'progress-fill' });
  const progressLabel = h('div', { class: 'progress-label' });
  const progress = h('div', { class: 'lp-progress', hidden: true }, h('div', { class: 'progress-bar' }, progressFill), progressLabel);
  const importBtn = h('button', { type: 'button', class: 'btn primary', disabled: true, onclick: () => runImport() }, t('Import'));
  const closeBtn = h('button', { type: 'button', class: 'btn', onclick: () => close() }, t('Cancel'));
  const albumBox = h('div', { class: 'lp-album', hidden: true },
    title, note, signForm, signOutBtn,
    h('div', { class: 'lp-toolbar' }, count, allBtn, noneBtn), grid);

  const back = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back && !busy) close(); } },
    h('div', { class: 'modal lp-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'lp-title' },
      h('div', { class: 'modal-head' }, icon('i-image'), h('h2', { class: 'import-title', id: 'lp-title' }, t('Photos from LibrePhotos'))),
      h('div', { class: 'import-body' },
        h('form', { class: 'import-form', onsubmit: (e) => { e.preventDefault(); resolve(); } },
          h('label', { class: 'field-label' }, t('Link to a shared album')),
          h('div', { class: 'lp-link-row' }, link, showBtn),
          h('p', { class: 'note' }, t('In LibrePhotos, open the album, choose Share and copy its public link.')),
          linkErr),
        albumBox, progress,
        h('div', { class: 'modal-actions' }, closeBtn, importBtn))));

  const onKey = (e) => {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (!busy) close(); }
    else e.stopPropagation(); // keep the editor's shortcuts out of the form
  };
  function close() {
    back.remove();
    document.removeEventListener('keydown', onKey, true);
    prev?.focus?.({ preventScroll: true });
  }
  const showErr = (el, err) => { el.textContent = err ? lpMessage(err) : ''; el.hidden = !err; };

  function updateSelection() {
    const n = selected.size, total = album ? album.photos.length : 0;
    count.textContent = selectionText(n, total);
    importBtn.textContent = importLabel(n);
    importBtn.disabled = busy || !n;
    for (const [hash, li] of tiles) {
      const on = selected.has(hash);
      li.classList.toggle('on', on);
      li.setAttribute('aria-checked', String(on));
    }
  }
  function selectAll(on) {
    if (!album || busy) return;
    selected.clear();
    if (on) for (const p of album.photos) selected.add(p.hash);
    updateSelection();
  }
  function showAccount(account) {
    album.account = account;
    const q = qualityNote(account);
    note.className = `lp-note ${q.kind}`;
    note.textContent = q.text;
    signForm.hidden = !!account.signed_in;
    signOutBtn.hidden = !account.signed_in;
    rememberRow.hidden = !account.can_remember;
    if (!account.signed_in && account.username) user.value = account.username;
  }

  async function resolve() {
    if (busy) return;
    const v = link.value.trim();
    if (!v) { link.focus(); return; }
    showErr(linkErr, null);
    showBtn.disabled = true;
    showBtn.textContent = t('Opening\u2026');
    try {
      const a = await editApi.lpAlbum(v);
      localStorage.setItem(LINK_KEY, v);
      album = a;
      title.textContent = `${a.title || t('Untitled album')} \u00b7 ${tn(a.photos.length, '{n} photo', '{n} photos')}`
        + (a.videos ? ` ${tn(a.videos, '({n} video left out)', '({n} videos left out)')}` : '');
      grid.textContent = '';
      tiles.clear();
      selected.clear();
      for (const p of a.photos) {
        const li = h('li', { class: 'lp-tile', role: 'checkbox', tabindex: '0', 'aria-checked': 'false', title: p.date ? p.date.slice(0, 10) : '',
          onclick: () => toggle(p.hash),
          onkeydown: (e) => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); toggle(p.hash); } } },
        h('img', { src: p.thumb, alt: '', loading: 'lazy', decoding: 'async', draggable: 'false' }),
        h('span', { class: 'lp-check' }, icon('i-check')));
        tiles.set(p.hash, li);
        grid.append(li);
        selected.add(p.hash);
      }
      showAccount(a.account);
      albumBox.hidden = false;
      progress.hidden = true;
      updateSelection();
    } catch (err) {
      showErr(linkErr, err);
    } finally {
      showBtn.disabled = false;
      showBtn.textContent = t('Show photos');
    }
  }
  function toggle(hash) {
    if (busy) return;
    if (selected.has(hash)) selected.delete(hash); else selected.add(hash);
    updateSelection();
  }

  async function signIn() {
    if (!album || busy) return;
    if (!user.value.trim() || !pass.value) { showErr(signErr, { message: t('type your LibrePhotos user name and password') }); return; }
    showErr(signErr, null);
    signInBtn.disabled = true;
    try {
      const r = await editApi.lpSignIn(album.album, { username: user.value.trim(), password: pass.value, remember: remember.checked });
      pass.value = '';
      showAccount(r.account);
    } catch (err) {
      showErr(signErr, err);
    } finally {
      signInBtn.disabled = false;
    }
  }
  async function signOut() {
    if (!album || busy) return;
    try { showAccount((await editApi.lpSignOut(album.album)).account); } catch (err) { toast(lpMessage(err), 'error'); }
  }

  async function runImport() {
    if (!album || busy || !selected.size) return;
    busy = true;
    const hashes = album.photos.map((p) => p.hash).filter((x) => selected.has(x));
    const n = hashes.length;
    const results = [];
    let done = 0, next = 0;
    progress.hidden = false;
    closeBtn.disabled = true;
    updateSelection();
    const show = () => {
      progressFill.style.width = `${Math.round(100 * done / n)}%`;
      progressLabel.textContent = tn(n, 'Importing {n} photo\u2026 ({done} of {n})', 'Importing {n} photos\u2026 ({done} of {n})', { done });
    };
    show();
    let stop = null;
    const worker = async () => {
      while (next < n && !stop) {
        const hash = hashes[next++];
        try {
          const r = await editApi.lpImport(ed.pid, album.album, hash);
          if (r.media) ed.store.addMedia(r.media);
          results.push(r);
          const li = tiles.get(hash);
          if (li) { li.classList.add('done'); li.title = qualityText(r); }
          selected.delete(hash);
        } catch (err) {
          results.push({ error: lpMessage(err) });
          if (['signed_out', 'album_expired', 'locked', 'session_expired', 'network'].includes(err && err.code)) stop = err;
        }
        done++;
        show();
      }
    };
    await Promise.all([worker(), worker()]);
    busy = false;
    closeBtn.disabled = false;
    closeBtn.textContent = t('Close');
    ed.photos?.update();
    const lines = importSummary(results);
    if (stop) lines.push(lpMessage(stop));
    progressLabel.textContent = lines.join(' ');
    if (stop && stop.code === 'signed_out') showAccount({ ...album.account, signed_in: false });
    const errs = results.filter((r) => r.error).map((r) => r.error);
    if (errs.length && !stop) toast(errs[0], 'error', 12000);
    updateSelection();
    return results;
  }

  showBtn.addEventListener('click', () => resolve());
  document.body.append(back);
  document.addEventListener('keydown', onKey, true);
  link.focus();
  if (link.value) resolve();
  return { close, resolve, runImport, back };
}
