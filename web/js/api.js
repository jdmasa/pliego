// HTTP API client for the milestone 1 contract (architecture §4.1).
//
// By default every call goes to the real Go server (same origin, session cookie). Adding `?mock` to the
// page URL (e.g. http://localhost:8000/?mock when serving web/ with any static server) swaps the
// transport for web/dev/mock-api.js, which answers the same routes from built-in sample data.

import { getLang } from './i18n.js';

/** Error from the API: {error: {code, message, ...}} plus the HTTP status. */
export class ApiError extends Error {
  /**
   * @param {number} status
   * @param {string} code
   * @param {string} message
   * @param {Record<string, any>} [extra] e.g. file/line/column on yaml_error
   */
  constructor(status, code, message, extra = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.extra = extra;
  }
}

const MOCK = new URLSearchParams(location.search).has('mock');

/** @type {(input: string, init?: RequestInit) => Promise<Response>} */
let transport = (input, init) => {
  // The server writes its messages in the interface language (docs/i18n.md).
  const headers = new Headers(init?.headers);
  if (!headers.has('X-Pliego-Lang')) headers.set('X-Pliego-Lang', getLang());
  return fetch(input, { credentials: 'same-origin', ...init, headers });
};
let ready = Promise.resolve();
if (MOCK) {
  ready = import('../dev/mock-api.js').then((m) => { transport = m.mockFetch; });
}

/** True when the UI runs against the built-in mock instead of the server. */
export const isMock = MOCK;

/** Path-escape a project id ({pid}). */
export const encPid = (pid) => encodeURIComponent(pid);
/** Path-escape a project-relative path ({path...}): each segment separately, keeping '/'. */
export const encPath = (p) => String(p).split('/').map(encodeURIComponent).join('/');

/** Raw fetch through the active transport (real server or mock). */
export async function rawFetch(url, init) {
  await ready;
  return transport(url, init);
}

async function getJSON(url, init = {}) {
  let res;
  try {
    res = await rawFetch(url, { ...init, headers: { Accept: 'application/json', ...(init.headers || {}) } });
  } catch (e) {
    throw new ApiError(0, 'network', `Cannot reach the Pliego server (${e.message || e}).`);
  }
  let body = null;
  const text = await res.text();
  try { body = text ? JSON.parse(text) : null; } catch { /* not JSON */ }
  if (!res.ok) {
    const err = body && body.error;
    if (err) {
      const { code, message, ...extra } = err;
      throw new ApiError(res.status, code || 'internal', message || res.statusText, extra);
    }
    throw new ApiError(res.status, statusCode(res.status), `${res.status} ${res.statusText || 'error'}`);
  }
  return body;
}

function statusCode(status) {
  return ({ 400: 'bad_request', 401: 'unauthorized', 403: 'forbidden', 404: 'not_found', 415: 'unsupported_media',
    421: 'misdirected', 422: 'yaml_error' })[status] || 'internal';
}

export const api = {
  /** GET /api/app */
  app: () => getJSON('/api/app'),
  /** GET /api/projects */
  projects: () => getJSON('/api/projects'),
  /** GET /api/update[?force=1] → {enabled, current, latest, newer, url, name, error?} (docs/desktop.md, "Updates"). */
  update: (force = false) => getJSON(`/api/update${force ? '?force=1' : ''}`),
  /** POST /api/update/open: the server opens the release page in the default browser. */
  openUpdate: () => getJSON('/api/update/open', { method: 'POST', headers: { 'X-Pliego-Request': 'update' } }),
  /** GET /api/book-formats → {formats, limits} ("New photobook" dialog, web/js/ui/new-book.js). */
  bookFormats: () => getJSON('/api/book-formats'),
  /** POST /api/projects {title, format, pages, width?, height?} → {project, title, format, pages}. */
  createProject: (req) => getJSON('/api/projects', { method: 'POST',
    headers: { 'X-Pliego-Request': 'new', 'Content-Type': 'application/json' }, body: JSON.stringify(req) }),
  /** DELETE /api/projects/{pid}: move the whole book to <projects folder>/.trash → {project, title, trash}. */
  deleteProject: (pid) => getJSON(`/api/projects/${encPid(pid)}`, { method: 'DELETE', headers: { 'X-Pliego-Request': 'delete' } }),
  /** User library (docs/layouts.md): GET/POST /api/library/layouts, PATCH/DELETE /api/library/layouts/{id}. */
  libraryLayouts: () => getJSON('/api/library/layouts'),
  createLayout: (layout) => getJSON('/api/library/layouts', { method: 'POST',
    headers: { 'X-Pliego-Request': 'layout', 'Content-Type': 'application/json' }, body: JSON.stringify(layout) }),
  renameLayout: (id, name) => getJSON(`/api/library/layouts/${encodeURIComponent(id)}`, { method: 'PATCH',
    headers: { 'X-Pliego-Request': 'layout', 'Content-Type': 'application/json' }, body: JSON.stringify({ name }) }),
  deleteLayout: (id) => getJSON(`/api/library/layouts/${encodeURIComponent(id)}`, { method: 'DELETE', headers: { 'X-Pliego-Request': 'layout' } }),
  /** GET /api/projects/{pid} */
  project: (pid) => getJSON(`/api/projects/${encPid(pid)}`),
  /** GET /api/projects/{pid}/spreads/{sid} */
  spread: (pid, sid) => getJSON(`/api/projects/${encPid(pid)}/spreads/${encodeURIComponent(sid)}`),

  /** GET /api/imports/check?name= → {title, folder, exists, suggestion} (FotoLibro import, web/js/ui/import.js). */
  importCheck: (name) => getJSON(`/api/imports/check?name=${encodeURIComponent(name)}`),
  /** GET /api/imports/{job} → job status with stage, progress, project and report. */
  importStatus: (job) => getJSON(`/api/imports/${encodeURIComponent(job)}`),
  /** DELETE /api/imports/{job}: cancel a running import. */
  importCancel: (job) => getJSON(`/api/imports/${encodeURIComponent(job)}`,
    { method: 'DELETE', headers: { 'X-Pliego-Request': 'import' } }),

  /** URL of the original bytes of a project file. */
  fileUrl: (pid, path) => `/api/projects/${encPid(pid)}/files/${encPath(path)}`,
  /** URL of an upright, browser-decodable version (max = longest side; 0 = full size). */
  displayUrl: (pid, path, max = 0) =>
    `/api/projects/${encPid(pid)}/display/${encPath(path)}${max ? `?max=${max}` : ''}`,

  /**
   * A URL usable as <img src> for a display image. With the real server this is the display URL itself;
   * with the mock it is an object URL, because the mock lives inside the page.
   */
  async imgSrc(pid, path, max = 0) {
    const url = api.displayUrl(pid, path, max);
    if (!MOCK) return url;
    const res = await rawFetch(url);
    if (!res.ok) throw new ApiError(res.status, statusCode(res.status), res.statusText);
    return URL.createObjectURL(await res.blob());
  },
};
