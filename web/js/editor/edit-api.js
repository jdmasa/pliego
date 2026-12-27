// Write API client (editor.md §3). Every non-GET call carries X-Pliego-Request (CSRF guard, ADR-019) and the
// book's edit session (X-Pliego-Session); writes to an existing file carry If-Match = the file's `rev` field.
// Keys starting with "_" (derived: _origin, _line) are left out of every body (the server ignores them).
// Errors are ApiError(status, code, message, extra) like api.js; a network failure is status 0, code 'network'.

import { rawFetch, ApiError, encPid, isMock } from '../api.js';
import { t, getLang } from '../i18n.js';

let session = null;
/** Set the edit session sent with every write (null = none). */
export function setSession(s) { session = s || null; }
export function currentSession() { return session; }

const base = (pid) => `/api/projects/${encPid(pid)}`;
const strip = (k, v) => (typeof k === 'string' && k.startsWith('_') ? undefined : v);

/** JSON body without derived keys (exported for the keepalive size check). */
export const bodyJSON = (obj) => JSON.stringify(obj, strip);

async function parse(res) {
  let body = null;
  const text = res.status === 204 ? '' : await res.text();
  try { body = text ? JSON.parse(text) : null; } catch { /* not JSON */ }
  if (!res.ok) {
    const err = body && body.error;
    if (err) {
      const { code, message, ...extra } = err;
      throw new ApiError(res.status, code || 'internal', message || res.statusText, extra);
    }
    throw new ApiError(res.status, res.status >= 500 ? 'internal' : 'bad_request', `${res.status} ${res.statusText || 'error'}`);
  }
  return body;
}

/**
 * @param {string} method
 * @param {string} url
 * @param {{body?:any, rev?:string|null, keepalive?:boolean, raw?:BodyInit}} [o]
 */
async function call(method, url, o = {}) {
  const headers = { Accept: 'application/json', 'X-Pliego-Request': 'edit' };
  if (o.body !== undefined) headers['Content-Type'] = 'application/json';
  if (session) headers['X-Pliego-Session'] = session;
  if (o.rev) headers['If-Match'] = `"${o.rev}"`;
  let res;
  try {
    res = await rawFetch(url, {
      method, headers, keepalive: !!o.keepalive,
      body: o.raw !== undefined ? o.raw : o.body === undefined ? undefined : bodyJSON(o.body),
    });
  } catch (e) {
    throw new ApiError(0, 'network', t('Cannot reach the Pliego server ({error}).', { error: e && e.message || e }));
  }
  return parse(res);
}

const get = async (url) => {
  let res;
  try { res = await rawFetch(url, { headers: { Accept: 'application/json' } }); } catch (e) {
    throw new ApiError(0, 'network', t('Cannot reach the Pliego server ({error}).', { error: e && e.message || e }));
  }
  return parse(res);
};

export const editApi = {
  /** POST …/session {client, label, take_over} → Session */
  session: (pid, body) => call('POST', `${base(pid)}/session`, { body }),
  /** DELETE …/session/{id} (keepalive on pagehide). */
  release: (pid, id, keepalive = false) => call('DELETE', `${base(pid)}/session/${encodeURIComponent(id)}`, { keepalive }),
  /** GET /api/projects/{pid} */
  project: (pid) => get(base(pid)),
  /** GET …/spreads/{sid} */
  spread: (pid, sid) => get(`${base(pid)}/spreads/${encodeURIComponent(sid)}`),
  /** PUT …/spreads/{sid} {spread} → SpreadSaved */
  putSpread: (pid, sid, rev, spread, keepalive = false) =>
    call('PUT', `${base(pid)}/spreads/${encodeURIComponent(sid)}`, { body: { spread }, rev, keepalive }),
  /** PUT …/book {book} → BookSaved */
  putBook: (pid, rev, book, keepalive = false) => call('PUT', `${base(pid)}/book`, { body: { book }, rev, keepalive }),
  /** POST …/spreads SpreadAdd → SpreadsChanged */
  addSpreads: (pid, bookRev, body) => call('POST', `${base(pid)}/spreads`, { body, rev: bookRev }),
  /** DELETE …/spreads/{sid}?rev= → SpreadsChanged */
  deleteSpread: (pid, bookRev, sid, spreadRev) =>
    call('DELETE', `${base(pid)}/spreads/${encodeURIComponent(sid)}?rev=${encodeURIComponent(spreadRev || '')}`, { rev: bookRev }),
  /** POST …/endpapers {front?, back?, discard?} → SpreadsChanged + {endpapers, removed, restored} */
  setEndpapers: (pid, bookRev, body) => call('POST', `${base(pid)}/endpapers`, { body, rev: bookRev }),
  /** POST …/spreads/reorder {order} → SpreadsChanged */
  reorder: (pid, bookRev, order) => call('POST', `${base(pid)}/spreads/reorder`, { body: { order }, rev: bookRev }),
  /** POST …/files/copy {from, paths} → {paths, created} */
  copyFiles: (pid, from, paths) => call('POST', `${base(pid)}/files/copy`, { body: { from, paths } }),
  /** POST …/masks?name= with PNG bytes → {path, created} (docs/masks.md) */
  storeMask: (pid, name, blob) => call('POST', `${base(pid)}/masks?name=${encodeURIComponent(name)}`, { raw: blob }),
  /** POST …/overlays?name=pliego-<id>-<W>x<H>.png (PNG body) → {path, created}: a built-in frame (polaroid) */
  storeOverlay: (pid, name, blob) => call('POST', `${base(pid)}/overlays?name=${encodeURIComponent(name)}`, { raw: blob }),
  /** POST …/fonts/fetch {family} → {family, files, added}: download a family from Google Fonts into the book (docs/fonts.md). */
  fetchFont: (pid, family) => call('POST', `${base(pid)}/fonts/fetch`, { body: { family } }),
  /** GET /api/fonts → {ready, families} */
  fonts: () => get('/api/fonts'),
  /** GET …/fonts?family= → {family, status, substitute, faces} */
  familyFaces: (pid, family) => get(`${base(pid)}/fonts?family=${encodeURIComponent(family)}`),

  /** LibrePhotos (docs/librephotos.md): POST /api/librephotos/albums {link} → {album, title, photos, account} */
  lpAlbum: (link) => call('POST', '/api/librephotos/albums', { body: { link } }),
  /** POST …/albums/{key}/signin {username, password, remember} → {account} */
  lpSignIn: (key, body) => call('POST', `/api/librephotos/albums/${encodeURIComponent(key)}/signin`, { body }),
  /** POST …/albums/{key}/signout → {account} */
  lpSignOut: (key) => call('POST', `/api/librephotos/albums/${encodeURIComponent(key)}/signout`, { body: {} }),
  /** POST …/librephotos {album, hash} → Uploaded + {quality, width, height} */
  lpImport: (pid, album, hash) => call('POST', `${base(pid)}/librephotos`, { body: { album, hash } }),

  /**
   * POST …/images (multipart, one part `file`) with upload progress.
   * @param {string} pid
   * @param {File} file
   * @param {(fraction:number)=>void} [onProgress]
   * @returns {Promise<any>} Uploaded
   */
  upload(pid, file, onProgress = () => {}) {
    const url = `${base(pid)}/images`;
    const form = new FormData();
    form.append('file', file, file.name);
    if (isMock || typeof XMLHttpRequest === 'undefined') {
      return call('POST', url, { raw: form }).then((r) => { onProgress(1); return r; });
    }
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', url);
      xhr.setRequestHeader('Accept', 'application/json');
      xhr.setRequestHeader('X-Pliego-Request', 'edit');
      xhr.setRequestHeader('X-Pliego-Lang', getLang());
      if (session) xhr.setRequestHeader('X-Pliego-Session', session);
      xhr.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total); };
      xhr.onerror = () => reject(new ApiError(0, 'network', t('Cannot reach the Pliego server.')));
      xhr.onload = () => {
        const res = new Response(xhr.status === 204 ? null : xhr.responseText, { status: xhr.status, statusText: xhr.statusText });
        parse(res).then(resolve, reject);
      };
      xhr.send(form);
    });
  },
};
