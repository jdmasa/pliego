// Development mock of the M3a write API (editor.md §3, §6, §8, §9, §10.8). NOT embedded in the Go binary.
// Called from mock-api.js for every request; answers the edit routes in memory with the §3.3 shapes
// (revs = hash of the JSON; real conflict and would_drop_data logic on the mock documents), and provides
// openMockEvents(pid, session), an EventSource look-alike.
//
// Switches in the page URL: ?mock&readonly (another window holds the lock), ?mock&fail=save (saves fail
// with a network error), ?mock&conflict (the next save answers 409), ?mock&slow (2 s per request).
// Tests flip the same switches through `mockSwitches`.

import { mockDb, mockHash, mockSpreadInfos, mockSpine, registerPicture, pictureSpec } from './mock-api.js';

const q = typeof location !== 'undefined' ? new URLSearchParams(location.search) : new URLSearchParams();
export const mockSwitches = {
  readonly: q.has('readonly'),
  failSave: q.get('fail') === 'save',
  conflict: q.has('conflict'),
  slow: q.has('slow'),
};

const json = (body, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json; charset=utf-8' } });
const err = (status, code, message, extra = {}) => json({ error: { code, message, ...extra } }, status);
const delay = (ms) => new Promise((r) => setTimeout(r, ms));
const strip = (v) => JSON.parse(JSON.stringify(v, (k, x) => (typeof k === 'string' && k.startsWith('_') ? undefined : x)));
const canon = (v) => JSON.stringify(sortKeys(strip(v)));
function sortKeys(v) {
  if (Array.isArray(v)) return v.map(sortKeys);
  if (v && typeof v === 'object') { const o = {}; for (const k of Object.keys(v).sort()) o[k] = sortKeys(v[k]); return o; }
  return v;
}
const revOf = (v) => mockHash(canon(v));

// ---------------------------------------------------------------- locks and events

/** pid → {session, client, label, since} */
const LOCKS = new Map();
/** pid → Set of streams */
const STREAMS = new Map();
const TRASH = new Map(); // pid → Map(name → {id, rev, spread})
const HASHES = new Map(); // path → sha256 of uploaded bytes
let seq = 0;

function newId() {
  const b = new Uint8Array(16);
  crypto.getRandomValues(b);
  return [...b].map((x) => x.toString(16).padStart(2, '0')).join('');
}

class MockStream {
  constructor(pid, session) {
    this.pid = pid;
    this.session = session;
    this.listeners = new Map();
    this.closed = false;
    if (!STREAMS.has(pid)) STREAMS.set(pid, new Set());
    STREAMS.get(pid).add(this);
    setTimeout(() => {
      const l = LOCKS.get(pid);
      this.emit('hello', { server: 'mock', pid, session, lock: { state: l ? 'held' : 'free', mine: !!(l && l.session === session), holder: l ? holderOf(l) : null } });
    }, 10);
  }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(fn);
  }
  removeEventListener(type, fn) { this.listeners.get(type)?.delete(fn); }
  emit(type, data) {
    if (this.closed) return;
    for (const fn of this.listeners.get(type) || []) fn({ type, data: JSON.stringify(data) });
  }
  close() {
    this.closed = true;
    STREAMS.get(this.pid)?.delete(this);
    // A session is alive while its stream is open (and 20 s after); the mock releases at once.
    const l = LOCKS.get(this.pid);
    if (l && l.session === this.session && l.session) {
      setTimeout(() => {
        const still = [...(STREAMS.get(this.pid) || [])].some((s) => s.session === this.session);
        if (!still && LOCKS.get(this.pid) === l) { LOCKS.delete(this.pid); broadcast(this.pid, 'lock', { pid: this.pid, state: 'free', mine: false, holder: null }); }
      }, 200);
    }
  }
}

/** EventSource look-alike for a book (editor.md §10.8). */
export function openMockEvents(pid, session) { return new MockStream(pid, session || null); }

function broadcast(pid, type, data, only = null) {
  for (const s of STREAMS.get(pid) || []) {
    if (only && !only(s)) continue;
    const d = type === 'lock' ? { ...data, mine: !!(data.session_id && data.session_id === s.session) } : data;
    if (type === 'lock') delete d.session_id;
    s.emit(type, d);
  }
}

const holderOf = (l) => ({ label: l.label, since: l.since, here: true });

/** Simulate an outside edit of a spread file (tests, and the developer console: mockOutsideChange('sample-20x15','s01')). */
export function mockOutsideChange(pid, sid, mutate = (sp) => { sp.label = `Changed outside ${++seq}`; }) {
  const e = mockDb()[pid];
  const sp = e?.spreads[sid];
  if (!sp) return null;
  mutate(sp);
  const info = e.infos.get(sid);
  info.rev = revOf(sp);
  broadcast(pid, 'file-changed', { pid, file: `spreads/${sid}.yaml`, sid, rev: info.rev, by: 'outside', session: null });
  return info.rev;
}
if (typeof window !== 'undefined') /** @type {any} */ (window).mockOutsideChange = mockOutsideChange;

// ---------------------------------------------------------------- helpers

function bookOf(entry) { return entry.project.book; }
const isPagesId = (entry, sid) => (entry.infos.get(sid)?.type || 'pages') === 'pages';

function typeOfFn(entry) {
  return (sid) => (sid === 'cover' ? 'cover' : sid.startsWith('endpaper-') ? sid : 'pages');
}

/** Rebuild every SpreadInfo (labels, page numbers, cover geometry) after the spread list changed. */
function rebuildInfos(entry) {
  const book = bookOf(entry);
  const listed = book.spreads;
  const pageCount = 2 * listed.filter((s) => typeOfFn(entry)(s) === 'pages').length;
  const mk = mockSpreadInfos(book, typeOfFn(entry), pageCount);
  const unlisted = [...entry.infos.keys()].filter((id) => !listed.includes(id));
  const next = new Map();
  for (const id of [...listed, ...unlisted]) {
    const old = entry.infos.get(id);
    const info = mk(id);
    if (old) { info.rev = old.rev; info.error = old.error; if (!listed.includes(id)) info.label = old.label; }
    else info.rev = revOf(entry.spreads[id] || {});
    if (old) { for (const k of Object.keys(old)) delete old[k]; Object.assign(old, info); next.set(id, old); } else next.set(id, info);
  }
  entry.infos = next;
  entry.project.spreads = [...next.values()];
  entry.project.geometry = { page_count: pageCount, spine: book.cover ? mockSpine(book.cover, pageCount) : null };
  // Cover elements follow their panel.
  const cv = next.get('cover');
  if (cv && cv.origins && entry.spreads.cover) for (const el of entry.spreads.cover.elements || []) if (el.on && cv.origins[el.on]) el._origin = cv.origins[el.on].slice();
  entry.project.rev = revOf(book);
}

function spreadResponse(entry, sid) {
  const info = entry.infos.get(sid);
  return { id: sid, rev: info.rev, info, spread: entry.spreads[sid], problems: entry.project.problems.filter((p) => p.spread === sid) };
}

function changedAnswer(entry, extra = {}) {
  const book = bookOf(entry);
  return { book_rev: entry.project.rev, book_spreads: book.spreads.slice(), spreads: entry.project.spreads, geometry: entry.project.geometry,
    problems: entry.project.problems.filter((p) => !p.spread), ...extra };
}

function nextSid(entry) {
  let max = 0;
  const names = [...bookOf(entry).spreads, ...Object.keys(entry.spreads), ...[...(TRASH.get(entry.project.id)?.values() || [])].map((t) => t.id)];
  for (const n of names) { const m = /^s(\d+)$/.exec(n); if (m) max = Math.max(max, +m[1]); }
  return max;
}

function insertAfter(entry, after, ids) {
  const list = bookOf(entry).spreads;
  let at;
  if (after == null) {
    const back = list.indexOf('endpaper-back');
    at = back >= 0 ? back : list.length;
  } else {
    const i = list.indexOf(after);
    at = i < 0 ? list.length : i + 1;
  }
  list.splice(at, 0, ...ids);
}

function normalizeIn(entry, sid, spread) {
  const sp = strip(spread);
  const info = entry.infos.get(sid);
  let line = 4;
  for (const el of sp.elements || []) {
    el._origin = el.on && info?.origins?.[el.on] ? info.origins[el.on].slice() : [0, 0];
    el._line = (line += 7);
  }
  return sp;
}

/** x- keys on disk that the input lacks (by element id; the spread root). */
function droppedKeys(old, next) {
  const missing = [];
  const keysOf = (o) => Object.keys(o || {}).filter((k) => k.startsWith('x-'));
  for (const k of keysOf(old)) if (!(k in next)) missing.push({ element: null, path: k });
  const byId = new Map((next.elements || []).map((e) => [e.id, e]));
  for (const el of old.elements || []) {
    const n = byId.get(el.id);
    if (!n) continue;
    for (const k of keysOf(el)) if (!(k in n)) missing.push({ element: el.id, path: k });
  }
  return missing;
}

function sniff(bytes) {
  const b = bytes;
  const str = (i, n) => String.fromCharCode(...b.slice(i, i + n));
  if (b[0] === 0xff && b[1] === 0xd8) return 'jpeg';
  if (b[0] === 0x89 && str(1, 3) === 'PNG') return 'png';
  if (str(0, 4) === 'GIF8') return 'gif';
  if (str(0, 2) === 'BM') return 'bmp';
  if (str(0, 4) === 'II*\0' || str(0, 4) === 'MM\0*') return 'tiff';
  if (str(0, 4) === 'RIFF' && str(8, 4) === 'WEBP') return 'webp';
  if (str(4, 4) === 'ftyp') {
    const brand = str(8, 4);
    if (['avif', 'avis'].includes(brand)) return 'avif';
    if (['heic', 'heix', 'hevc', 'hevx', 'heim', 'heis', 'mif1', 'msf1'].includes(brand)) return 'heic';
  }
  if (str(0, 4) === '%PDF') return 'pdf';
  if (str(0, 4) === '8BPS') return 'psd';
  return 'unknown';
}

function cleanName(name) {
  const base = String(name || 'photo').split(/[\\/]/).pop().replace(/[\u0000-\u001f<>:"|?*]/g, '_').trim();
  return base || 'photo';
}

function freeName(entry, name) {
  const taken = new Set((entry.project.media || []).map((m) => m.path.toLowerCase()));
  const dot = name.lastIndexOf('.');
  const stem = dot > 0 ? name.slice(0, dot) : name, ext = dot > 0 ? name.slice(dot) : '';
  let p = `images/${name}`, n = 2;
  while (taken.has(p.toLowerCase())) p = `images/${stem} (${n++})${ext}`;
  return p;
}

async function sha256(buf) {
  const d = await crypto.subtle.digest('SHA-256', buf);
  return [...new Uint8Array(d)].map((x) => x.toString(16).padStart(2, '0')).join('');
}

const FAMILIES = [
  { family: 'Arial', source: 'system', faces: [{ weight: 400, style: 'normal' }, { weight: 700, style: 'normal' }] },
  { family: 'Comic Sans MS', source: 'system', faces: [{ weight: 400, style: 'normal' }] },
  { family: 'Courier New', source: 'system', faces: [{ weight: 400, style: 'normal' }] },
  { family: 'Georgia', source: 'system', faces: [{ weight: 400, style: 'normal' }, { weight: 700, style: 'normal' }] },
  { family: 'Komika Text', source: 'fotoprix', faces: [{ weight: 400, style: 'normal' }, { weight: 700, style: 'normal' }] },
  { family: 'Times New Roman', source: 'system', faces: [{ weight: 400, style: 'normal' }] },
  { family: 'Verdana', source: 'system', faces: [{ weight: 400, style: 'normal' }] },
];

// ---------------------------------------------------------------- routing

/**
 * Answer an edit route, or null when the request is not one.
 * @param {URL} url
 * @param {RequestInit|undefined} init
 */
export async function editRoute(url, init) {
  const method = (init?.method || 'GET').toUpperCase();
  const path = url.pathname;
  const headers = new Headers(init?.headers || {});
  if (path === '/api/fonts' && method === 'GET') return json({ ready: true, families: FAMILIES });
  const m = path.match(/^\/api\/projects\/([^/]+)\/(session(?:\/[^/]+)?|spreads(?:\/[^/]+)?|book|images|files\/copy|fonts)$/);
  if (!m) return null;
  const pid = decodeURIComponent(m[1]);
  const route = m[2];
  if (route === 'fonts' && method === 'GET') {
    const fam = url.searchParams.get('family') || '';
    return json({ family: fam, status: FAMILIES.some((f) => f.family.toLowerCase() === fam.toLowerCase()) ? 'system' : 'missing', substitute: null, faces: [] });
  }
  if (route.startsWith('spreads/') && method === 'GET') return null; // mock-api.js answers GET spread
  if (method === 'GET') return null;
  if (mockSwitches.slow) await delay(2000);
  if (!headers.get('X-Pliego-Request')) return err(403, 'forbidden', 'missing X-Pliego-Request');
  const entry = mockDb()[pid];
  if (!entry) return err(404, 'not_found', `project '${pid}' not found`);
  const book = bookOf(entry);

  // ---- session
  if (route === 'session' && method === 'POST') {
    const body = JSON.parse(init.body || '{}');
    let l = LOCKS.get(pid);
    if (mockSwitches.readonly && !l) {
      l = { session: 'other-' + newId(), client: 'other', label: 'Edge', since: new Date().toISOString() };
      LOCKS.set(pid, l);
    }
    if (l && l.client !== body.client && !body.take_over) {
      return json({ session: null, mode: 'read_only', reason: 'locked', holder: holderOf(l) });
    }
    if (l && l.client !== body.client && body.take_over) {
      broadcast(pid, 'lock-request', { pid, from: { label: body.label || 'Browser' }, deadline_ms: 5000 }, (s) => s.session === l.session);
      await delay(300);
      broadcast(pid, 'lock-lost', { pid, reason: 'taken_over' }, (s) => s.session === l.session);
    }
    const nl = { session: l && l.client === body.client ? l.session : newId(), client: body.client, label: body.label || 'Browser', since: new Date().toISOString() };
    LOCKS.set(pid, nl);
    mockSwitches.readonly = false;
    broadcast(pid, 'lock', { pid, state: 'held', session_id: nl.session, holder: holderOf(nl) });
    return json({ session: nl.session, mode: 'edit', holder: null });
  }
  if (route.startsWith('session/') && method === 'DELETE') {
    const id = decodeURIComponent(route.slice(8));
    const l = LOCKS.get(pid);
    if (l && l.session === id) { LOCKS.delete(pid); broadcast(pid, 'lock', { pid, state: 'free', holder: null }); }
    return json(null, 204);
  }

  // ---- every other write needs the session
  const sess = headers.get('X-Pliego-Session');
  const lock = LOCKS.get(pid);
  if (!lock || lock.session !== sess) return err(423, 'locked', 'this book is being edited in another window', { holder: lock ? holderOf(lock) : null });
  const ifMatch = (headers.get('If-Match') || '').replace(/"/g, '');

  // ---- PUT spread
  let mm;
  if ((mm = route.match(/^spreads\/([A-Za-z0-9_-]{1,40})$/)) && method === 'PUT') {
    if (mockSwitches.failSave) throw new TypeError('Failed to fetch (mock fail=save)');
    const sid = mm[1];
    const info = entry.infos.get(sid);
    const old = entry.spreads[sid];
    if (!info || !old) return err(409, 'conflict', 'the file is gone', { current_rev: null, current: null });
    if (!ifMatch) return err(428, 'precondition_required', 'If-Match is required');
    if (mockSwitches.conflict) {
      mockSwitches.conflict = false;
      old.label = old.label || null;
      info.rev = mockHash(info.rev + 'outside');
    }
    if (ifMatch !== info.rev) return err(409, 'conflict', 'the file changed', { current_rev: info.rev, current: spreadResponse(entry, sid) });
    const body = JSON.parse(init.body || '{}');
    const next = body.spread;
    if (!next || next.type !== old.type) return err(422, 'invalid', 'a spread cannot change type', { problems: [{ path: 'type', element: null, message: 'type changed' }] });
    const ids = new Set();
    for (const [i, el] of (next.elements || []).entries()) {
      if (!el.id || ids.has(el.id)) return err(422, 'invalid', 'duplicate id', { problems: [{ path: `elements[${i}].id`, element: el.id, message: 'duplicate or missing id' }] });
      ids.add(el.id);
      if (!(el.w > 0) || !(el.h > 0)) return err(422, 'invalid', 'bad size', { problems: [{ path: `elements[${i}].w`, element: el.id, message: 'w and h must be > 0' }] });
    }
    const missing = droppedKeys(old, next);
    if (missing.length) return err(422, 'would_drop_data', 'the input lacks data present on disk', { missing });
    if (canon(old) === canon(next)) return json({ id: sid, rev: info.rev, changed: false, info, spread: old, problems: spreadResponse(entry, sid).problems, notes: [] });
    const stored = normalizeIn(entry, sid, next);
    entry.spreads[sid] = stored;
    info.rev = revOf(stored);
    broadcast(pid, 'file-changed', { pid, file: `spreads/${sid}.yaml`, sid, rev: info.rev, by: 'app', session: sess });
    return json({ id: sid, rev: info.rev, changed: true, info, spread: stored, problems: spreadResponse(entry, sid).problems, notes: [] });
  }

  // ---- PUT book
  if (route === 'book' && method === 'PUT') {
    if (mockSwitches.failSave) throw new TypeError('Failed to fetch (mock fail=save)');
    if (!ifMatch) return err(428, 'precondition_required', 'If-Match is required');
    if (ifMatch !== entry.project.rev) return err(409, 'conflict', 'book.yaml changed', { current_rev: entry.project.rev, current: { rev: entry.project.rev, book } });
    const next = JSON.parse(init.body || '{}').book;
    for (const k of ['pliego', 'requires', 'page', 'cover', 'endpapers', 'spreads']) {
      if (canon(next[k] ?? null) !== canon(book[k] ?? null)) return err(422, 'invalid', `${k} cannot change here`, { problems: [{ path: k, element: null, message: k === 'spreads' ? 'use the double page tools' : 'fixed for the life of the project' }] });
    }
    if (canon(next) === canon(book)) return json({ rev: entry.project.rev, changed: false, book, geometry: entry.project.geometry, spreads: entry.project.spreads, problems: [] });
    Object.assign(book, strip(next));
    entry.project.rev = revOf(book);
    broadcast(pid, 'file-changed', { pid, file: 'book.yaml', sid: null, rev: entry.project.rev, by: 'app', session: sess });
    return json({ rev: entry.project.rev, changed: true, book, geometry: entry.project.geometry, spreads: entry.project.spreads, problems: [] });
  }

  // ---- spread operations (If-Match = book rev)
  const isSpreadOp = (route === 'spreads' && method === 'POST') || (route === 'spreads/reorder' && method === 'POST') || (route.startsWith('spreads/') && method === 'DELETE');
  if (isSpreadOp) {
    if (!ifMatch) return err(428, 'precondition_required', 'If-Match is required');
    if (ifMatch !== entry.project.rev) return err(409, 'conflict', 'book.yaml changed', { current_rev: entry.project.rev, current: { rev: entry.project.rev, book } });
  }
  if (route === 'spreads' && method === 'POST') {
    const body = JSON.parse(init.body || '{}');
    const after = body.after ?? null;
    if (after !== null && (after === 'endpaper-back' || !book.spreads.includes(after))) return err(422, 'invalid', 'bad after', { problems: [{ path: 'after', element: null, message: 'not a place for double pages' }] });
    const pagesNow = book.spreads.filter((s) => isPagesId(entry, s)).length;
    if (body.restore || body.spread) {
      const trash = TRASH.get(pid) || new Map();
      let id, spread, rev = null;
      if (body.restore) {
        const t = trash.get(body.restore);
        if (!t) return err(404, 'not_found', `${body.restore} is not in the trash`);
        trash.delete(body.restore);
        ({ id, spread, rev } = t);
      } else {
        id = body.id;
        if (entry.spreads[id]) return err(409, 'exists', `${id} exists`, { id });
        spread = normalizeIn(entry, id, body.spread);
      }
      entry.spreads[id] = spread;
      insertAfter(entry, after, [id]);
      entry.deleted?.delete(id);
      rebuildInfos(entry);
      const info = entry.infos.get(id);
      info.rev = rev || revOf(spread);
      broadcast(pid, 'file-changed', { pid, file: 'book.yaml', sid: null, rev: entry.project.rev, by: 'app', session: sess });
      return json(changedAnswer(entry, { created: [id], docs: [spreadResponse(entry, id)] }), 201);
    }
    const count = Math.max(1, Math.min(50, +body.count || 1));
    if (pagesNow + count > 250) return err(422, 'invalid', 'too many double pages', { problems: [{ path: 'count', element: null, message: 'at most 250 double pages' }] });
    let n = nextSid(entry);
    const ids = [];
    for (let i = 0; i < count; i++) {
      const id = `s${String(++n).padStart(2, '0')}`;
      ids.push(id);
      entry.spreads[id] = { type: 'pages', label: null, background: { mode: 'whole', fill: { kind: 'color', color: book.defaults.background } }, page_numbers: { left: true, right: true }, elements: [] };
    }
    insertAfter(entry, after, ids);
    rebuildInfos(entry);
    broadcast(pid, 'file-changed', { pid, file: 'book.yaml', sid: null, rev: entry.project.rev, by: 'app', session: sess });
    return json(changedAnswer(entry, { created: ids, docs: ids.map((id) => spreadResponse(entry, id)) }), 201);
  }
  if ((mm = route.match(/^spreads\/([A-Za-z0-9_-]{1,40})$/)) && method === 'DELETE') {
    const sid = mm[1];
    const info = entry.infos.get(sid);
    if (!info || !entry.spreads[sid]) return err(404, 'not_found', `spread '${sid}' not found`);
    if (info.type !== 'pages') return err(422, 'not_pages', 'the cover and the endpapers cannot be deleted');
    const pages = book.spreads.filter((s) => isPagesId(entry, s));
    if (pages.length <= 1 && pages.includes(sid)) return err(422, 'last_spread', 'a book needs at least one double page');
    const srev = url.searchParams.get('rev') || '';
    if (srev !== info.rev) return err(409, 'conflict', 'the spread changed', { current_rev: info.rev, current: spreadResponse(entry, sid) });
    const doc = structuredClone(spreadResponse(entry, sid));
    const index = book.spreads.indexOf(sid);
    const after = index > 0 ? book.spreads[index - 1] : null;
    const d = new Date();
    const stamp = `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, '0')}${String(d.getDate()).padStart(2, '0')}-${String(d.getHours()).padStart(2, '0')}${String(d.getMinutes()).padStart(2, '0')}${String(d.getSeconds()).padStart(2, '0')}`;
    const trash = TRASH.get(pid) || new Map();
    TRASH.set(pid, trash);
    let name = `${stamp}-${sid}.yaml`, k = 2;
    while (trash.has(name)) name = `${stamp}-${sid}-${k++}.yaml`;
    trash.set(name, { id: sid, rev: info.rev, spread: entry.spreads[sid] });
    delete entry.spreads[sid];
    if (index >= 0) book.spreads.splice(index, 1);
    (entry.deleted || (entry.deleted = new Set())).add(sid);
    entry.infos.delete(sid);
    rebuildInfos(entry);
    broadcast(pid, 'file-changed', { pid, file: 'book.yaml', sid: null, rev: entry.project.rev, by: 'app', session: sess });
    return json(changedAnswer(entry, { deleted: { id: sid, after, index, trash: name, doc } }));
  }
  if (route === 'spreads/reorder' && method === 'POST') {
    const order = JSON.parse(init.body || '{}').order || [];
    const cur = book.spreads;
    if (order.length !== cur.length || [...order].sort().join() !== [...cur].sort().join()) return err(422, 'invalid', 'the order must list the same spreads', { problems: [{ path: 'order', element: null, message: 'not the same spreads' }] });
    for (const fixed of ['cover', 'endpaper-front', 'endpaper-back']) {
      if (cur.includes(fixed) && order.indexOf(fixed) !== cur.indexOf(fixed)) return err(422, 'not_pages', 'the cover and the endpapers cannot be moved');
    }
    book.spreads = order.slice();
    rebuildInfos(entry);
    broadcast(pid, 'file-changed', { pid, file: 'book.yaml', sid: null, rev: entry.project.rev, by: 'app', session: sess });
    return json(changedAnswer(entry));
  }

  // ---- uploads
  if (route === 'images' && method === 'POST') {
    const form = init.body;
    const file = form && typeof form.get === 'function' ? form.get('file') : null;
    if (!file || typeof file === 'string') return err(400, 'bad_request', 'exactly one part "file" is needed');
    if (file.size > 200 * 1024 * 1024) return err(413, 'too_large', `${file.name} is too large`, { limit: 200 * 1024 * 1024 });
    const buf = await file.arrayBuffer();
    const format = sniff(new Uint8Array(buf.slice(0, 16)));
    if (['heic', 'avif', 'pdf', 'psd', 'unknown'].includes(format)) return err(415, 'unsupported_media', `${file.name}: ${format}`, { format });
    const hash = await sha256(buf);
    const original = file.name;
    for (const [p, h] of HASHES) {
      if (h === hash && (entry.project.media || []).some((x) => x.path === p)) {
        const media = entry.project.media.find((x) => x.path === p);
        return json({ path: p, created: false, duplicate_of: p, original_name: original, media });
      }
    }
    let w = 0, hgt = 0, blob = file;
    try {
      const bmp = await createImageBitmap(file);
      w = bmp.width; hgt = bmp.height;
      bmp.close?.();
    } catch {
      if (format !== 'tiff') return err(422, 'damaged', `${file.name} could not be read`);
      w = 1200; hgt = 900;
      const c = new OffscreenCanvas(w, hgt);
      const ctx = c.getContext('2d');
      ctx.fillStyle = '#8a9bb0'; ctx.fillRect(0, 0, w, hgt);
      ctx.fillStyle = '#fff'; ctx.font = '80px sans-serif'; ctx.fillText('TIFF', 60, 140);
      blob = await c.convertToBlob({ type: 'image/png' });
    }
    if (w * hgt > 150e6) return err(413, 'too_many_pixels', `${file.name} is very large`, { megapixels: Math.round(w * hgt / 1e6), limit: 150 });
    const path = freeName(entry, cleanName(original));
    HASHES.set(path, hash);
    registerPicture(path, blob, w, hgt, format);
    const media = { path, format, width: w, height: hgt, orientation: 1, icc: false, alpha: format === 'png', bytes: file.size,
      modified: new Date().toISOString(), browser_native: !['tiff', 'bmp'].includes(format), used: 0 };
    entry.project.media.push(media);
    broadcast(pid, 'media-changed', { pid, added: [path], removed: [], by: 'app' });
    return json({ path, created: true, duplicate_of: null, original_name: original, media }, 201);
  }
  if (route === 'files/copy' && method === 'POST') {
    const body = JSON.parse(init.body || '{}');
    const from = mockDb()[body.from];
    if (!from) return err(404, 'not_found', `project '${body.from}' not found`);
    const paths = {}, created = [], missing = [];
    for (const p of body.paths || []) {
      if (!/^(images|assets)\//.test(p)) return err(403, 'forbidden', `${p}: only images/ and assets/`);
      const spec = pictureSpec(p);
      if (!spec) { missing.push(p); continue; }
      const have = (entry.project.media || []).find((x) => x.path === p);
      if (have) { paths[p] = p; continue; } // same generated picture: a duplicate
      const src = (from.project.media || []).find((x) => x.path === p);
      entry.project.media.push({ ...(src || { path: p, format: 'jpeg', width: spec.w, height: spec.h }), path: p, used: 0 });
      paths[p] = p;
      created.push(p);
    }
    if (created.length) broadcast(pid, 'media-changed', { pid, added: created, removed: [], by: 'app' });
    return json({ paths, created, missing });
  }
  return null;
}
