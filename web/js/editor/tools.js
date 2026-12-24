// The edit toolbar under the top bar (editor.md §12.1, §12.2): Undo / Redo │ Add photos · Add photo frame ·
// Add text box │ Bring to front · Forward · Backward · Send to back │ Duplicate · Delete │ Lock │ Snap.
// Every button has a tooltip with its shortcut; in read-only mode the buttons are disabled and say why.

import { h, icon } from '../util/dom.js';
import { t } from '../i18n.js';

/**
 * @param {any} ed the Editor
 * @returns {{el: HTMLElement, update: () => void}}
 */
export function buildToolbar(ed) {
  const buttons = [];
  const btn = (name, label, title, fn, opts = {}) => {
    const b = h('button', { type: 'button', class: 'icon-btn' + (opts.text ? ' with-text' : ''), title, 'aria-label': label, onclick: fn },
      icon(name), opts.text ? h('span', null, label) : null);
    buttons.push({ b, title, ...opts });
    return b;
  };
  const sep = () => h('span', { class: 'tb-sep', 'aria-hidden': 'true' });

  const undo = btn('i-undo', t('Undo'), t('Undo (Ctrl+Z)'), () => ed.undo(), { need: 'undo' });
  const redo = btn('i-redo', t('Redo'), t('Redo (Ctrl+Y)'), () => ed.redo(), { need: 'redo' });
  const addPhotos = btn('i-import', t('Add photos'), t('Add photos from your computer'), () => ed.uploader.pick(), { text: true, need: 'edit' });
  const addFrame = btn('i-frame', t('Add photo frame'), t('Add an empty photo frame (P)'), () => ed.addPhotoFrame(), { text: true, need: 'spread' });
  const addText = btn('i-text', t('Add text box'), t('Add a text box (T)'), () => ed.addTextBox(), { text: true, need: 'spread' });
  const front = btn('i-front', t('Bring to front'), t('Bring to front (Ctrl+Shift+])'), () => ed.zorder('front'), { need: 'sel' });
  const fwd = btn('i-forward', t('Forward'), t('Forward (Ctrl+])'), () => ed.zorder('forward'), { need: 'sel' });
  const bwd = btn('i-backward', t('Backward'), t('Backward (Ctrl+[)'), () => ed.zorder('backward'), { need: 'sel' });
  const back = btn('i-sendback', t('Send to back'), t('Send to back (Ctrl+Shift+[)'), () => ed.zorder('back'), { need: 'sel' });
  const dup = btn('i-duplicate', t('Duplicate'), t('Duplicate (Ctrl+D)'), () => ed.duplicate(), { need: 'sel' });
  const del = btn('i-delete', t('Delete'), t('Delete (Delete)'), () => ed.deleteSelection(), { need: 'sel' });
  const lock = btn('i-lock', t('Lock'), t('Lock or unlock the position (Ctrl+Shift+L)'), () => ed.toggleLock(), { need: 'sel' });
  const saveLayout = btn('i-layout', t('Save as layout'), t('Save the photo frames and text boxes of this page as a layout\u2026'), () => ed.layouts?.saveDialog(), { text: true, need: 'layoutsave' });
  const snap = btn('i-magnet', t('Snap'), t('Snap to guides and items (hold Alt to stop snapping while dragging)'), () => {
    ed.snapOn = !ed.snapOn;
    localStorage.setItem('pliego.snap', ed.snapOn ? '1' : '0');
    update();
  }, { need: 'none' });

  const el = h('div', { class: 'edit-toolbar', role: 'toolbar', 'aria-label': t('Editing tools') },
    h('div', { class: 'tb-group' }, undo, redo), sep(),
    h('div', { class: 'tb-group' }, addPhotos, addFrame, addText), sep(),
    h('div', { class: 'tb-group' }, front, fwd, bwd, back), sep(),
    h('div', { class: 'tb-group' }, dup, del), sep(),
    h('div', { class: 'tb-group' }, lock), sep(),
    h('div', { class: 'tb-group' }, saveLayout), sep(),
    h('div', { class: 'tb-group' }, snap));

  function update() {
    const editing = !!ed.session?.editing;
    const canSpread = ed.started && ed.canEdit?.();
    const sel = ed.started ? ed.selection.size : 0;
    const why = !editing ? t('This book is read-only in this window.') : !canSpread ? t('This double page can\u2019t be changed.') : '';
    const hist = ed.history;
    for (const { b, title, need } of buttons) {
      let ok = true, tip = title;
      if (need === 'undo') { ok = editing && !!hist?.canUndo; tip = hist?.undoLabel ? t('Undo {action} (Ctrl+Z)', { action: hist.undoLabel }) : t('Undo (Ctrl+Z)'); }
      else if (need === 'redo') { ok = editing && !!hist?.canRedo; tip = hist?.redoLabel ? t('Redo {action} (Ctrl+Y)', { action: hist.redoLabel }) : t('Redo (Ctrl+Y)'); }
      else if (need === 'edit') ok = editing;
      else if (need === 'spread') ok = !!canSpread;
      else if (need === 'layoutsave') ok = ed.started && !!ed.doc()?.spread; // saving only reads the page: allowed read-only too
      else if (need === 'sel') ok = !!canSpread && sel > 0;
      b.disabled = !ok;
      b.title = !ok && why && need !== 'none' ? `${tip} \u2014 ${why}` : tip;
    }
    const chosen = ed.started ? ed.selected() : [];
    const allLocked = chosen.length > 0 && chosen.every((e) => e.locked);
    lock.setAttribute('aria-pressed', String(allLocked));
    lock.replaceChildren(icon(allLocked ? 'i-lock' : 'i-unlock'));
    snap.setAttribute('aria-pressed', String(!!ed.snapOn));
  }

  return { el, update };
}
