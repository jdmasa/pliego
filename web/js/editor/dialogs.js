// Small modal dialogs and toasts for the editor (texts: editor.md §12.3). They reuse the modal styles of
// app.css (.modal-backdrop, .modal) and the toast container of main.js (.toasts).

import { h, icon } from '../util/dom.js';
import { t } from '../i18n.js';

let toastBox = null;
/**
 * Non-blocking notification (same look as main.js toast()).
 * @param {string} message
 * @param {'info'|'error'|'ok'} [level]
 * @param {number} [ms]
 */
export function toast(message, level = 'info', ms = 6000) {
  toastBox = document.querySelector('.toasts') || toastBox;
  if (!toastBox || !toastBox.isConnected) {
    toastBox = h('div', { class: 'toasts', role: 'status', 'aria-live': 'polite' });
    document.body.append(toastBox);
  }
  const el = h('div', { class: `toast ${level}` }, message);
  toastBox.append(el);
  setTimeout(() => el.remove(), ms);
  return el;
}

/**
 * A question with buttons. Resolves to the chosen button's value (Esc / backdrop = the cancel value).
 * @param {{title:string, text?:string|Node, small?:string, icon?:string,
 *          buttons:{label:string, value:any, primary?:boolean, danger?:boolean, title?:string}[],
 *          cancelValue?:any, checkbox?:string}} o
 * @returns {Promise<{value:any, checked:boolean}>}
 */
export function ask(o) {
  return new Promise((resolve) => {
    const prev = /** @type {HTMLElement|null} */ (document.activeElement);
    let done = false;
    const cb = o.checkbox ? h('input', { type: 'checkbox' }) : null;
    const close = (value) => {
      if (done) return;
      done = true;
      back.remove();
      document.removeEventListener('keydown', onKey, true);
      prev?.focus?.({ preventScroll: true });
      resolve({ value, checked: !!cb?.checked });
    };
    const onKey = (e) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(o.cancelValue ?? null); }
      else if (e.key !== 'Tab' && e.key !== 'Enter' && e.key !== ' ') e.stopPropagation();
    };
    const buttons = o.buttons.map((b) => h('button', {
      type: 'button', class: 'btn' + (b.primary ? ' primary' : '') + (b.danger ? ' danger' : ''), title: b.title || null,
      onclick: () => close(b.value),
    }, b.label));
    const back = h('div', { class: 'modal-backdrop editor-modal', onmousedown: (e) => { if (e.target === back) close(o.cancelValue ?? null); } },
      h('div', { class: 'modal ask-modal', role: 'alertdialog', 'aria-modal': 'true', 'aria-labelledby': 'ask-title' },
        h('div', { class: 'modal-head' }, icon(o.icon || 'i-alert'), h('h2', { class: 'import-title', id: 'ask-title' }, o.title)),
        h('div', { class: 'import-body' },
          o.text ? h('p', { class: 'ask-text' }, o.text) : null,
          o.small ? h('p', { class: 'note' }, o.small) : null,
          cb ? h('label', { class: 'radio' }, cb, h('span', null, o.checkbox)) : null,
          h('div', { class: 'modal-actions' }, buttons))));
    document.body.append(back);
    document.addEventListener('keydown', onKey, true);
    (buttons.find((b) => b.classList.contains('primary') || b.classList.contains('danger')) || buttons[0])?.focus();
  });
}

/** "Change this item?" for baked items (editor.md §4.8, §12.3). Resolves true to change it. */
export async function askBaked(pid) {
  const key = `pliego.bakedOk.${pid}`;
  try { if (sessionStorage.getItem(key) === '1') return true; } catch { /* ignore */ }
  const r = await ask({
    title: t('Change this item?'),
    text: t('Pliego shows this item as FotoLibro drew it, because Pliego can\u2019t redo some of its settings exactly (for example FotoLibro\u2019s contrast). If you change it, Pliego draws it itself and it may look a little different. Moving it keeps FotoLibro\u2019s picture.'),
    checkbox: t('Don\u2019t ask again for this book'),
    buttons: [{ label: t('Cancel'), value: false }, { label: t('Change it'), value: true, primary: true }],
    cancelValue: false,
  });
  if (r.value && r.checked) { try { sessionStorage.setItem(key, '1'); } catch { /* ignore */ } }
  return !!r.value;
}

/** Conflict dialog (editor.md §6.4, §12.3): 'mine' | 'theirs'. */
export async function askConflict(label) {
  const r = await ask({
    title: t('This book was changed somewhere else'),
    text: t('\u201c{name}\u201d was changed in another window or program while you were working on it. Which version do you want to keep?', { name: label }),
    small: t('Keep my version replaces the other changes on this double page. Use the other version undoes your recent changes on it.'),
    buttons: [{ label: t('Use the other version'), value: 'theirs' }, { label: t('Keep my version'), value: 'mine', primary: true }],
    cancelValue: 'mine',
  });
  return r.value;
}
