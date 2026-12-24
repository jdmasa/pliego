// "Book settings" (editor.md §9.4): the first and the last page of the book are single pages (endpapers, glued
// to the cover) or not. Turning a page on adds a blank page in the background colour (or brings back what the
// page held before); turning it off moves the page to the book's trash (.cache/deleted), so switching it on
// again gives it back. The server does the work (POST …/endpapers); this file is the dialog and its texts.

import { h, icon } from '../util/dom.js';
import { editApi } from './edit-api.js';
import { ask, toast } from './dialogs.js';
import { t } from '../i18n.js';

export const ENDPAPER_HINT = t('Hofmann and FotoLibro use a single page after the cover and before the back cover. FotoPrix pages are all double pages. Choose what the print shop you use expects.');

/** {front, back} switches of a book (both on when book.yaml says nothing). */
export function endpaperSwitches(book) {
  const e = book?.endpapers;
  return { front: e ? e.front !== false : true, back: e ? e.back !== false : true };
}

/** The message after a change: what was added or taken away, in plain words. */
export function endpaperDoneText(patch, res) {
  const TEXTS = {
    front: [t('The first page is a single page again, with what it held.'), t('The first page is now a single page.'), t('The first page is no longer a single page. Switch it on again to get it back.')],
    back: [t('The last page is a single page again, with what it held.'), t('The last page is now a single page.'), t('The last page is no longer a single page. Switch it on again to get it back.')],
  };
  const parts = [];
  for (const k of ['front', 'back']) {
    if (patch[k] === undefined) continue;
    const on = patch[k];
    const id = `endpaper-${k}`;
    if (on) parts.push((res?.restored || []).includes(id) ? TEXTS[k][0] : TEXTS[k][1]);
    else parts.push(TEXTS[k][2]);
  }
  return parts.join(' ');
}

/**
 * Change the endpaper switches (front and/or back) through the write API. Asks first when a page that is
 * turned off holds something. Resolves true when the book changed.
 * @param {any} ed the Editor
 * @param {{front?: boolean, back?: boolean}} patch
 */
export async function applyEndpapers(ed, patch) {
  const send = (discard) => ed.spreads.run(async () => {
    try {
      return await editApi.setEndpapers(ed.pid, ed.store.rev('book'), { ...patch, discard });
    } catch (e) {
      if (e && e.code === 'has_content') return { confirm: e.message };
      throw e;
    }
  }, t('The page setting could not be changed'));
  let res = await send(false);
  if (res && res.confirm) {
    const a = await ask({
      title: t('Turn this page off?'), text: res.confirm, icon: 'i-delete',
      buttons: [{ label: t('Cancel'), value: false }, { label: t('Turn it off'), value: true, danger: true }], cancelValue: false,
    });
    if (!a.value) return false;
    res = await send(true);
  }
  if (!res) return false;
  await ed.reloadProject(false);
  const ids = (ed.project.spreads || []).map((s) => s.id);
  if (ids.length && !ids.includes(ed.sid)) ed.viewer.go(ids[0]);
  toast(endpaperDoneText(patch, res), 'info', 8000);
  return true;
}

/** @param {any} ed the Editor */
export function openBookSettings(ed) {
  const prev = /** @type {HTMLElement|null} */ (document.activeElement);
  const sw = endpaperSwitches(ed.project.book);
  let busy = false;
  const box = (key, label) => {
    const input = h('input', { type: 'checkbox', id: `bs-${key}`, checked: sw[key] });
    input.addEventListener('change', async () => {
      if (busy) return;
      busy = true;
      front.disabled = back.disabled = true;
      const want = input.checked;
      const ok = await applyEndpapers(ed, { [key]: want });
      if (!ok) input.checked = !want;
      front.disabled = back.disabled = false;
      oneSide.hidden = front.checked === back.checked;
      busy = false;
    });
    return input;
  };
  const front = box('front'), back = box('back');
  // Shops with single pages (Hofmann) need both or neither (docs/export.md §5.4).
  const oneSide = h('p', { class: 'note', id: 'bs-one-side', hidden: sw.front === sw.back },
    t('Shops with single pages need both on, or neither.'));
  const close = () => { back_.remove(); document.removeEventListener('keydown', onKey, true); prev?.focus?.({ preventScroll: true }); };
  const onKey = (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); } else if (e.key !== 'Tab' && e.key !== 'Enter' && e.key !== ' ') e.stopPropagation(); };
  const closeBtn = h('button', { type: 'button', class: 'btn primary', onclick: close }, t('Done'));
  const back_ = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back_) close(); } },
    h('div', { class: 'modal ask-modal', id: 'book-settings', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'bs-title' },
      h('div', { class: 'modal-head' }, icon('i-book'), h('h2', { class: 'import-title', id: 'bs-title' }, t('Book settings')),
        h('div', { class: 'spacer' }),
        h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: close }, icon('i-close'))),
      h('div', { class: 'import-body' },
        h('div', { class: 'field-label' }, t('Single pages (endpapers)')),
        h('label', { class: 'radio', for: 'bs-front' }, front, h('span', null, t('The first page, after the cover, is a single page'))),
        h('label', { class: 'radio', for: 'bs-back' }, back, h('span', null, t('The last page, before the back cover, is a single page'))),
        oneSide,
        h('p', { class: 'note' }, ENDPAPER_HINT),
        h('p', { class: 'note' }, t('A single page is glued to the cover, so it shows one page instead of two. Turning a page off moves it to the book\u2019s trash; turning it on again brings back what it held.')),
        h('div', { class: 'modal-actions' }, closeBtn))));
  document.body.append(back_);
  document.addEventListener('keydown', onKey, true);
  front.focus();
}
