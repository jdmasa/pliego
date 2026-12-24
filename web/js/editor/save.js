// Autosave (editor.md §7). The unit is a file: 'book' or a spread id. A command marks the files it touches
// dirty; a save sends the WHOLE current document of that file (PUT with its last rev). At most one request
// per file is in flight; a change made during a save makes the file dirty again and the next save starts
// when the answer arrives (change counters tell whether newer changes exist). Failures never lose an edit:
// the documents stay in memory, a rescue copy goes to localStorage, and the status says what happened.

import { editApi, bodyJSON } from './edit-api.js';

export const DEBOUNCE_MS = 2000;
export const MAX_WAIT_MS = 10000;
export const RETRY_S = [2, 4, 8, 16, 30];
const KEEPALIVE_MAX = 60 * 1024;

/**
 * @typedef {{saved:number, inflight:Promise<boolean>|null, timer:any, firstDirty:number, error:any,
 *            retryTimer:any, retryIdx:number, retryAt:number, blocked:boolean}} FileState
 */

export class SaveManager {
  /**
   * @param {{store:any, api?:any, debounceMs?:number, maxWaitMs?:number, retryS?:number[],
   *          onStatus?:(st:any)=>void, onConflict?:(file:string, err:any)=>Promise<'mine'|'theirs'|null>,
   *          onSessionExpired?:()=>Promise<boolean>, onLocked?:(err:any)=>void, onYamlError?:(file:string, err:any)=>void,
   *          onSaved?:(file:string, res:any)=>void, isBusy?:()=>boolean}} o
   */
  constructor(o) {
    this.store = o.store;
    this.api = o.api || editApi;
    this.debounceMs = o.debounceMs ?? DEBOUNCE_MS;
    this.maxWaitMs = o.maxWaitMs ?? MAX_WAIT_MS;
    this.retryS = o.retryS || RETRY_S;
    this.onStatus = o.onStatus || (() => {});
    this.onConflict = o.onConflict || (async () => null);
    this.onSessionExpired = o.onSessionExpired || (async () => false);
    this.onLocked = o.onLocked || (() => {});
    this.onYamlError = o.onYamlError || (() => {});
    this.onSaved = o.onSaved || (() => {});
    this.isBusy = o.isBusy || (() => false);
    /** @type {Map<string, FileState>} */
    this.files = new Map();
    this.enabled = false; // true while this tab holds the edit session
    this.lastFailure = null;
    this.destroyed = false;
  }

  get pid() { return this.store.pid; }

  st(file) {
    let s = this.files.get(file);
    if (!s) {
      s = { saved: 0, inflight: null, timer: 0, firstDirty: 0, error: null, retryTimer: 0, retryIdx: 0, retryAt: 0, blocked: false };
      this.files.set(file, s);
    }
    return s;
  }

  /** Start tracking a file as clean at its current counter (after a load or reload). */
  markClean(file) {
    const s = this.st(file);
    s.saved = this.store.counter(file);
    s.error = null;
    s.blocked = false;
    clearTimeout(s.timer); s.timer = 0; s.firstDirty = 0;
    clearTimeout(s.retryTimer); s.retryTimer = 0; s.retryIdx = 0;
    this.emit();
  }

  isDirty(file) { return this.store.counter(file) > this.st(file).saved; }

  /** Files with unsaved changes. */
  dirtyFiles() { return [...this.files.keys()].filter((f) => this.isDirty(f)); }

  /** True while anything is unsaved or being saved. */
  get pending() { return [...this.files.entries()].some(([f, s]) => s.inflight || this.isDirty(f)); }

  /** A command changed a file. */
  markDirty(file) {
    const s = this.st(file);
    if (!s.firstDirty) s.firstDirty = Date.now();
    this.schedule(file);
    this.emit();
  }

  schedule(file, delay = null) {
    const s = this.st(file);
    if (!this.enabled || s.blocked || this.destroyed) return;
    clearTimeout(s.timer);
    const wait = delay ?? Math.max(0, Math.min(this.debounceMs, s.firstDirty + this.maxWaitMs - Date.now()));
    s.timer = setTimeout(() => {
      s.timer = 0;
      if (this.isBusy()) { this.schedule(file, 300); return; } // never during a drag
      this.save(file);
    }, wait);
  }

  /**
   * Save one file now (waits for a request in flight first). Resolves true when the file is clean.
   * @param {string} file
   * @returns {Promise<boolean>}
   */
  async save(file) {
    const s = this.st(file);
    if (s.inflight) { await s.inflight.catch(() => false); return this.isDirty(file) ? this.save(file) : !s.error; }
    if (!this.isDirty(file)) return !s.error;
    if (!this.enabled || s.blocked) return false;
    clearTimeout(s.timer); s.timer = 0;
    clearTimeout(s.retryTimer); s.retryTimer = 0;
    s.inflight = this.request(file).finally(() => { s.inflight = null; this.emit(); });
    this.emit();
    const ok = await s.inflight;
    if (ok && this.isDirty(file)) return this.save(file);
    return ok;
  }

  async request(file, retried = false) {
    const s = this.st(file);
    const counter = this.store.counter(file);
    const rev = this.store.rev(file);
    let res;
    try {
      if (file === 'book') res = await this.api.putBook(this.pid, rev, this.store.project.book);
      else res = await this.api.putSpread(this.pid, file, rev, this.store.doc(file).spread);
    } catch (err) {
      return this.failed(file, err, retried);
    }
    // Success.
    this.store.setRev(file, res.rev);
    s.saved = Math.max(s.saved, counter);
    s.error = null; s.retryIdx = 0; s.retryAt = 0;
    if (!this.isDirty(file)) s.firstDirty = 0;
    this.applyAnswer(file, res, this.store.counter(file) === counter);
    this.clearRescue([file]);
    this.lastFailure = null;
    try { this.onSaved(file, res); } catch (e) { console.error(e); }
    return true;
  }

  /** Copy `_line` (and the notes' effects) from a save answer into the in-memory document. */
  applyAnswer(file, res, current) {
    if (file === 'book') { if (Array.isArray(res.problems)) this.store.project.problems = res.problems; return; }
    const doc = this.store.doc(file);
    if (!doc) return;
    if (Array.isArray(res.problems)) doc.problems = res.problems;
    if (res.info && doc.info) Object.assign(doc.info, res.info, { rev: res.rev });
    const els = this.store.elements(file);
    if (current && res.spread && Array.isArray(res.spread.elements)) {
      const lines = new Map(res.spread.elements.map((e) => [e.id, e._line]));
      for (const el of els) if (lines.has(el.id) && lines.get(el.id) != null) el._line = lines.get(el.id);
    }
    for (const n of res.notes || []) {
      if (n.code === 'baked_to_live' && n.element) {
        const i = els.findIndex((e) => e.id === n.element);
        if (i >= 0 && els[i].render === 'baked') els[i] = { ...els[i], render: 'live' };
      }
    }
  }

  async failed(file, err, retried) {
    const s = this.st(file);
    const code = err && err.code;
    const status = err && err.status;
    this.writeRescue();
    if (code === 'conflict') {
      s.error = { kind: 'conflict', err };
      this.emit();
      const choice = await this.onConflict(file, err);
      if (choice === 'mine') {
        let rev = err.extra?.current_rev ?? null;
        if (rev == null) {
          // The answer carried no revision (the file could not be read): ask for it again instead of
          // saving without If-Match, which the server refuses (review data-F1).
          try {
            const cur = file === 'book' ? await this.api.project(this.pid) : await this.api.spread(this.pid, file);
            rev = cur?.rev ?? null;
          } catch { rev = null; }
        }
        s.error = null;
        if (rev == null) return this.failed(file, { status: 503, code: 'io', message: 'the file could not be read' }, retried);
        this.store.setRev(file, rev);
        return this.request(file, true);
      }
      s.error = null;
      return choice === 'theirs';
    }
    if (code === 'session_expired' && !retried) {
      const ok = await this.onSessionExpired();
      if (ok) return this.request(file, true);
      s.error = { kind: 'locked', err };
      return false;
    }
    if (code === 'locked' || code === 'session_expired') {
      s.error = { kind: 'locked', err };
      this.onLocked(err);
      return false;
    }
    if (code === 'yaml_error') {
      s.error = { kind: 'yaml', err };
      s.blocked = true;
      this.onYamlError(file, err);
      this.lastFailure = { file, kind: 'yaml', err };
      return false;
    }
    // 401: Pliego was stopped and started again (a new sign-in). Retried like a network failure: once the
    // new Pliego window is open, the browser has the new sign-in and the next try works (review UX-2).
    const auth = status === 401;
    if (status === 0 || auth || (status >= 500 && code !== 'internal')) {
      const delay = this.retryS[Math.min(s.retryIdx, this.retryS.length - 1)];
      s.retryIdx++;
      s.retryAt = Date.now() + delay * 1000;
      const kind = auth ? 'auth' : 'network';
      s.error = { kind, err };
      this.lastFailure = { file, kind, err, retryAt: s.retryAt };
      clearTimeout(s.retryTimer);
      s.retryTimer = setTimeout(() => { s.retryTimer = 0; this.save(file); }, delay * 1000);
      return false;
    }
    // invalid, would_drop_data, internal, anything else: a problem in Pliego; no automatic retry.
    console.error(`Pliego could not save ${file}`, err);
    s.error = { kind: 'bug', err };
    this.lastFailure = { file, kind: 'bug', err };
    return false;
  }

  /** Retry every failed file now (the status button). */
  retryNow() {
    for (const [file, s] of this.files) {
      if (s.error && s.error.kind !== 'yaml') { s.error = null; s.blocked = false; s.retryIdx = 0; }
      if (this.isDirty(file)) this.save(file);
    }
    this.emit();
  }

  /**
   * Save the given files (default: every dirty file) now. Resolves true when all are saved.
   * @param {string[]} [files]
   */
  async flush(files) {
    const list = (files || [...this.files.keys()]).filter((f) => this.isDirty(f) || this.st(f).inflight);
    if (!list.length) return true;
    if (!this.enabled) return false;
    const res = await Promise.all(list.map((f) => this.save(f)));
    return res.every(Boolean);
  }

  /** Overall state for the top bar. */
  status() {
    if (!this.enabled) return { state: this.pending ? 'readonly-unsaved' : 'readonly' };
    let failed = null, busy = false;
    for (const [f, s] of this.files) {
      if (s.inflight || this.isDirty(f)) busy = true;
      if (s.error && s.error.kind !== 'conflict' && this.isDirty(f)) failed = failed || { file: f, ...s.error, retryAt: s.retryAt };
    }
    if (failed) return { state: 'failed', ...failed };
    return { state: busy ? 'saving' : 'saved' };
  }

  emit() { try { this.onStatus(this.status()); } catch (e) { console.error(e); } }

  /** pagehide: send what is unsaved with keepalive (small bodies only); returns the files sent. */
  sendKeepalive() {
    const sent = [];
    if (!this.enabled) return sent;
    for (const f of this.dirtyFiles()) {
      if (this.st(f).inflight) continue;
      const doc = f === 'book' ? this.store.project.book : this.store.doc(f)?.spread;
      if (!doc) continue;
      const size = bodyJSON(f === 'book' ? { book: doc } : { spread: doc }).length;
      if (size >= KEEPALIVE_MAX) continue;
      const rev = this.store.rev(f);
      const p = f === 'book' ? this.api.putBook(this.pid, rev, doc, true) : this.api.putSpread(this.pid, f, rev, doc, true);
      p.catch(() => {});
      sent.push(f);
    }
    return sent;
  }

  // ---------------------------------------------------------------- rescue copy (§7.4)

  get rescueKey() { return `pliego.unsaved.${this.pid}`; }

  /** Write the unsaved documents to localStorage. */
  writeRescue() {
    const files = {};
    for (const f of this.dirtyFiles()) {
      const doc = f === 'book' ? this.store.project.book : this.store.doc(f)?.spread;
      if (doc) files[f] = { base_rev: this.store.rev(f), doc: JSON.parse(bodyJSON(doc)) };
    }
    try {
      if (Object.keys(files).length) localStorage.setItem(this.rescueKey, JSON.stringify({ saved_at: new Date().toISOString(), files }));
    } catch (e) { console.warn('Cannot write the rescue copy', e); }
  }

  clearRescue(files) {
    let r;
    try { r = JSON.parse(localStorage.getItem(this.rescueKey) || 'null'); } catch { r = null; }
    if (!r || !r.files) return;
    for (const f of files) delete r.files[f];
    try {
      if (Object.keys(r.files).length) localStorage.setItem(this.rescueKey, JSON.stringify(r));
      else localStorage.removeItem(this.rescueKey);
    } catch { /* ignore */ }
  }

  readRescue() {
    try {
      const r = JSON.parse(localStorage.getItem(this.rescueKey) || 'null');
      return r && r.files && Object.keys(r.files).length ? r : null;
    } catch { return null; }
  }

  dropRescue() { try { localStorage.removeItem(this.rescueKey); } catch { /* ignore */ } }

  destroy() {
    this.destroyed = true;
    for (const s of this.files.values()) { clearTimeout(s.timer); clearTimeout(s.retryTimer); }
  }
}
