// The shortcut table (editor.md §11.10). Called by Viewer.onKey before its own keys; returns true when the
// key was handled. main.js never calls it while the user types in a field (Ctrl+S is caught separately).

import { t } from '../i18n.js';

/** Nudge distance for an arrow key: 1 mm, Shift 10 mm, Alt 0.1 mm. */
export function nudgeStep(e) {
  return e.shiftKey ? 10 : e.altKey ? 0.1 : 1;
}

const ARROWS = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };

/**
 * @param {any} ed the Editor
 * @param {KeyboardEvent} e
 * @returns {boolean}
 */
export function onKey(ed, e) {
  if (!ed.started) return false;
  const ctrl = e.ctrlKey || e.metaKey;
  const k = e.key;
  const sel = ed.selection.size > 0;

  if (ctrl && !e.altKey) {
    const lower = k.length === 1 ? k.toLowerCase() : k;
    if (lower === 'z' && !e.shiftKey) { ed.undo(); return true; }
    if ((lower === 'z' && e.shiftKey) || lower === 'y') { ed.redo(); return true; }
    if (lower === 'c') return ed.copy();
    if (lower === 'x') { ed.cut(); return true; }
    if (lower === 'v') { ed.paste(); return true; }
    if (lower === 'd') { ed.duplicate(); return true; }
    if (lower === 'a') { ed.selectAll(); return true; }
    if (lower === 'l' && e.shiftKey) { ed.toggleLock(); return true; }
    const fwd = k === ']' || k === '}' || e.code === 'BracketRight';
    const bwd = k === '[' || k === '{' || e.code === 'BracketLeft';
    if (fwd) { ed.zorder(e.shiftKey ? 'front' : 'forward'); return true; }
    if (bwd) { ed.zorder(e.shiftKey ? 'back' : 'backward'); return true; }
    return false;
  }

  if (k === 'Escape') {
    if (ed.exitCrop()) return true;
    if (ed.interaction.escape()) return true;
    if (sel) { ed.selection.clear(); ed.selectionChanged(); return true; }
    return false;
  }
  if (k === 'Delete' || k === 'Backspace') {
    if (!sel) return false;
    ed.deleteSelection();
    return true;
  }
  if (k === 'Tab') { ed.cycle(e.shiftKey ? -1 : 1); return true; }
  if (k === 'Enter') {
    if (ed.cropping) { ed.exitCrop(); return true; }
    const el = ed.primary();
    if (!el) return false;
    if (el.type === 'text') { ed.editText(el); return true; }
    if (el.type === 'photo' && el.src) { ed.enterCrop(el.id); return true; }
    return false;
  }
  if (ARROWS[k] && sel) {
    const [dx, dy] = ARROWS[k];
    const st = nudgeStep(e);
    ed.nudge(dx * st, dy * st);
    return true;
  }
  if (ARROWS[k] && !e.altKey && ed.session?.editing) {
    // While editing, the arrow keys only move items: a user who pressed Esc and then nudges must not land
    // on another double page. Page Up / Page Down change the double page (review UX-8).
    if (!ed.arrowHintShown) {
      ed.arrowHintShown = true;
      ed.hint?.(t('Select an item to move it with the arrow keys. Page Up and Page Down go to the previous or next double page.'));
    }
    return true;
  }
  if (e.altKey) return false;
  if (k === 't' || k === 'T') { ed.addTextBox(); return true; }
  if (k === 'p' || k === 'P') { ed.addPhotoFrame(); return true; }
  if ((k === 'e' || k === 'E') && (ed.cropping || ed.selected().some((x) => x.type === 'photo' && x.src))) { ed.editPhoto(); return true; }
  return false;
}
