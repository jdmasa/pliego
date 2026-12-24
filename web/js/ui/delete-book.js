// "Delete…" on a book card of the start screen (docs/start-screen.md). The book is not erased: the server
// moves its folder to <projects folder>/.trash, so a wrong click can be undone. The texts are plain
// functions (tested in web/test/start-test.js); deleteBook() asks, calls DELETE /api/projects/{pid} and says
// what happened.

import { api } from '../api.js';
import { ask, toast } from '../editor/dialogs.js';
import { t } from '../i18n.js';

/** The question under the title: where the book goes and how to get it back. */
export function deleteConfirmText(trashDir) {
  const back = trashDir
    ? t('You can get it back from {path}.', { path: trashDir })
    : t('You can get it back from the .trash folder inside the Pliego projects folder.');
  return t('The book is moved to the Pliego trash folder, your photos stay in it. {back}', { back });
}

export function deleteTitle(title) { return t('Delete \u201c{name}\u201d?', { name: title }); }

export function deleteDoneText(title) { return t('\u201c{name}\u201d was moved to the Pliego trash.', { name: title }); }

/** A plain sentence for a failed delete. */
export function deleteErrorText(err) {
  if (err && err.code === 'locked') return t('This book is open in another window. Close it there, then try again.');
  if (err && err.code === 'network') return t('The book was not deleted: Pliego is not reachable.');
  return t('The book was not deleted: {error}', { error: (err && err.message) || err });
}

/**
 * Ask, delete, announce. Resolves true when the book was moved to the trash.
 * @param {{pid: string, title: string, app?: any}} o
 */
export async function deleteBook({ pid, title, app }) {
  const trashDir = app?.edit?.trash_dir || (app?.projects_root ? `${app.projects_root}\\.trash` : '');
  const a = await ask({
    title: deleteTitle(title || pid),
    text: deleteConfirmText(trashDir),
    icon: 'i-delete',
    buttons: [{ label: t('Cancel'), value: false }, { label: t('Delete'), value: true, danger: true }],
    cancelValue: false,
  });
  if (!a.value) return false;
  try {
    await api.deleteProject(pid);
  } catch (err) {
    toast(deleteErrorText(err), 'error', 9000);
    return false;
  }
  toast(deleteDoneText(title || pid), 'ok');
  return true;
}
