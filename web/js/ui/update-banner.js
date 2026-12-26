// "A new version of Pliego is available" on the start screen (docs/desktop.md, "Updates"). The server asks GitHub
// at most every 12 hours; this only shows its answer. "Not now" hides the banner until a later version comes out.
// Clicking the version number in the top bar checks again.

import { h, icon, mount } from '../util/dom.js';
import { api } from '../api.js';
import { t } from '../i18n.js';

const SKIP_KEY = 'pliego.updateSkip';

/** True when the banner should be shown for this answer (a newer release the user has not put off). */
export function wantsBanner(info, skipped = localStorage.getItem(SKIP_KEY)) {
  return !!(info && info.enabled && info.newer && info.latest && info.url && skipped !== info.latest);
}

/**
 * The banner element (empty until there is something to say) and `check(force)`, which asks the server.
 * @param {any} app GET /api/app
 */
export function updateBanner(app) {
  const el = h('div', { class: 'update-banner', role: 'status', hidden: '' });
  const show = (...kids) => { mount(el, ...kids); el.hidden = false; };
  const hide = () => { el.hidden = true; mount(el); };

  const offer = (info) => show(
    icon('i-import'),
    h('span', { class: 'update-text' }, t('Pliego {latest} is available (you have {current}).', { latest: info.latest, current: info.current })),
    h('button', { type: 'button', class: 'btn primary small', onclick: async () => {
      try { await api.openUpdate(); } catch { window.open(info.url, '_blank', 'noopener'); }
    } }, t('Download')),
    h('button', { type: 'button', class: 'btn ghost small', onclick: () => { localStorage.setItem(SKIP_KEY, info.latest); hide(); } }, t('Not now')));

  async function check(force = false) {
    if (!app?.update?.enabled) return null;
    let info;
    try { info = await api.update(force); } catch { info = null; }
    if (!info) { if (force) show(t('Pliego could not look for a new version.')); return null; }
    if (force) localStorage.removeItem(SKIP_KEY);
    if (wantsBanner(info)) offer(info);
    else if (force) {
      show(info.error ? t('Pliego could not look for a new version.') : t('You have the latest version of Pliego ({current}).', { current: info.current }),
        h('button', { type: 'button', class: 'btn ghost small', onclick: hide }, t('Close')));
    }
    return info;
  }
  return { el, check };
}
