// Fetch wrappers for the print-export API (export.md §9). Kept apart from js/api.js (which stays untouched)
// and free of DOM use, so the export worker can import it too. Every non-GET call carries the
// X-Pliego-Request header (ADR-019); the browser adds the same-origin Origin itself.

import { rawFetch, encPid, ApiError, isMock } from '../api.js';
import { t, getLang } from '../i18n.js';

const HDR = { 'X-Pliego-Request': 'export' };

async function call(method, url, { json, raw, accept = 'application/json' } = {}) {
  const headers = { Accept: accept };
  if (method !== 'GET') Object.assign(headers, HDR);
  let body;
  if (json !== undefined) { headers['Content-Type'] = 'application/json'; body = JSON.stringify(json); }
  if (raw !== undefined) { headers['Content-Type'] = 'application/octet-stream'; body = raw; }
  let res;
  try {
    res = await rawFetch(url, { method, headers, body });
  } catch (e) {
    throw new ApiError(0, 'network', t('Cannot reach the Pliego server ({error}).', { error: e?.message || e }));
  }
  if (res.status === 204) return null;
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { /* not JSON */ }
  if (!res.ok) {
    const e = data && data.error;
    if (e) {
      const { code, message, ...extra } = e;
      throw new ApiError(res.status, code || 'internal', message || res.statusText, extra);
    }
    throw new ApiError(res.status, res.status === 404 ? 'not_found' : 'internal', `${res.status} ${res.statusText || 'error'}`);
  }
  return data;
}

const job = (id) => `/api/exports/${encodeURIComponent(id)}`;
const proj = (pid) => `/api/projects/${encPid(pid)}`;

export const exportApi = {
  /** GET /api/export-presets → {version, presets} */
  presets: () => call('GET', '/api/export-presets'),
  /** POST /api/projects/{pid}/export-plan → Plan (no side effects) */
  plan: (pid, settings) => call('POST', `${proj(pid)}/export-plan`, { json: settings }),
  /** POST /api/projects/{pid}/exports → {job: JobStatus, plan} (202). browser: {items, dismissed} (export.md §9.2) */
  create: (pid, settings, planHash, confirmed, browser = null) => call('POST', `${proj(pid)}/exports`, { json: { settings, plan_hash: planHash, confirmed: !!confirmed, ...(browser ? { browser } : {}) } }),
  /** GET /api/exports/{job} → JobStatus */
  status: (id) => call('GET', job(id)),
  /** PUT rows [y, y + h) of render n: raw RGBA, exactly Wpx·h·4 bytes → 204 */
  rows: (id, n, y, h, data) => call('PUT', `${job(id)}/renders/${n}/rows?y=${y}&h=${h}`, { raw: data }),
  /** POST …/renders/{n}/done → {n, outputs: [FileInfo], status} */
  done: (id, n) => call('POST', `${job(id)}/renders/${n}/done`),
  /** POST …/finish → JobStatus (state: done) */
  finish: (id) => call('POST', `${job(id)}/finish`),
  /** DELETE /api/exports/{job} → JobStatus (a running job is canceled and its temp folder removed) */
  cancel: (id) => call('DELETE', job(id)),
  /** GET /api/projects/{pid}/exports → {exports: [ExportSummary]} newest first */
  list: (pid) => call('GET', `${proj(pid)}/exports`),
  /** URL of the ZIP of a finished export (both modes). */
  zipUrl: (pid, name) => `${proj(pid)}/exports/${encodeURIComponent(name)}/zip`,
  /** POST …/exports/{name}/open: open the folder in the file manager (desktop mode only). */
  open: (pid, name) => call('POST', `${proj(pid)}/exports/${encodeURIComponent(name)}/open`),
  /** DELETE …/exports/{name}: delete a finished export folder → 204 */
  remove: (pid, name) => call('DELETE', `${proj(pid)}/exports/${encodeURIComponent(name)}`),
  /** DELETE /api/exports/{job} that survives the page being closed or reloaded (pagehide). */
  cancelOnUnload: (id) => {
    const init = { method: 'DELETE', headers: { ...HDR, 'X-Pliego-Lang': getLang() }, keepalive: true, credentials: 'same-origin' };
    // A plain fetch, started synchronously: the page may be going away (the mock lives in the page).
    try { return (isMock ? rawFetch(job(id), init) : fetch(job(id), init)).catch(() => {}); } catch { return null; }
  },
};

/**
 * Send rows, retrying network failures (an exact repeat is ignored by the server, export.md §9.2).
 * @returns {Promise<void>}
 */
export async function putRows(id, n, y, h, data, tries = 3) {
  for (let i = 1; ; i++) {
    try {
      await exportApi.rows(id, n, y, h, data);
      return;
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 0 || i >= tries) throw e;
      await new Promise((r) => setTimeout(r, 500 * i));
    }
  }
}
