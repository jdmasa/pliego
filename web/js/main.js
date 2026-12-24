// Boot, hash router and error boundary.
// Routes: #/  ·  #/p/{pid}  ·  #/p/{pid}/{sid}  ·  #/p/{pid}/{sid}/preview

import { h, mount, isTypingTarget } from './util/dom.js';
import { api, ApiError } from './api.js';
import { showProjects } from './ui/projects.js';
import { Viewer } from './ui/viewer.js';
import { t } from './i18n.js';

// index.html cannot translate: replace its loading text in the interface language.
for (const el of document.querySelectorAll('.loading-screen')) {
  if (el.lastChild && el.lastChild.nodeType === Node.TEXT_NODE) el.lastChild.textContent = t('Starting Pliego…');
}

const root = /** @type {HTMLElement} */ (document.getElementById('app'));
let app = null;
/** @type {Viewer|null} */
let viewer = null;
let routing = Promise.resolve();

function parse(hash) {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean).map((x) => {
    try { return decodeURIComponent(x); } catch { return x; }
  });
  if (parts[0] === 'p' && parts[1]) return { name: 'project', pid: parts[1], sid: parts[2] || null, preview: parts[3] === 'preview' };
  return { name: 'projects' };
}

/** Change the route. `replace` avoids a history entry (used for spread-to-spread navigation). */
function navigate(hash, replace = false) {
  if (location.hash === hash) return;
  if (replace) {
    history.replaceState(null, '', hash);
    route();
  } else {
    location.hash = hash;
  }
}

function route() {
  routing = routing.then(doRoute).catch(fatal);
  return routing;
}

async function doRoute() {
  const r = parse(location.hash);
  if (r.name === 'projects') {
    if (viewer) { viewer.destroy(); viewer = null; }
    document.title = 'Pliego';
    await showProjects(root, app);
    return;
  }
  if (!viewer || viewer.pid !== r.pid) {
    if (viewer) viewer.destroy();
    viewer = new Viewer(root, { app, pid: r.pid, navigate });
    const ok = await viewer.open();
    if (!ok) { viewer = null; return; }
    document.title = `${viewer.project.book?.title || r.pid} · Pliego`;
  }
  await viewer.show(r.sid, r.preview);
}

function fatal(e) {
  console.error(e);
  if (e instanceof ApiError && e.status === 401) {
    mount(root, h('div', { class: 'error-screen' },
      h('h1', null, t('Session expired')),
      h('p', null, t('Open Pliego again from the link printed in its console window (it contains a one-time token).')),
      h('p', { class: 'note' }, t('Server mode: sign in through your reverse proxy, or open the URL with ?t=<token>.'))));
    return;
  }
  toast(e && e.message ? e.message : String(e), 'error');
}

let toastBox = null;
/** Small non-blocking notification. */
export function toast(message, level = 'info') {
  if (!toastBox) { toastBox = h('div', { class: 'toasts', role: 'status', 'aria-live': 'polite' }); document.body.append(toastBox); }
  const el = h('div', { class: `toast ${level}` }, message);
  toastBox.append(el);
  setTimeout(() => el.remove(), 6000);
}

window.addEventListener('error', (e) => { if (e.error) fatal(e.error); });
window.addEventListener('unhandledrejection', (e) => fatal(e.reason));
window.addEventListener('hashchange', () => route());
window.addEventListener('keydown', (e) => {
  if (!viewer || isTypingTarget(e.target)) return;
  // A focused slider keeps its own arrow keys.
  if (e.target instanceof HTMLInputElement && e.target.type === 'range' && /^(Arrow|Page|Home|End)/.test(e.key)) return;
  if (viewer.onKey(e)) e.preventDefault();
});

async function boot() {
  try {
    app = await api.app();
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) { fatal(e); return; }
    mount(root, h('div', { class: 'error-screen' },
      h('h1', null, t('Pliego is not reachable')),
      h('p', null, e.message || String(e)),
      h('p', { class: 'note' }, t('Start pliego and open the link it prints. To try the interface without the server, serve the web/ folder and add ?mock to the URL.'))));
    return;
  }
  route();
}

boot();
