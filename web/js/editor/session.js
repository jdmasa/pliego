// One writer per book (editor.md §6): the edit session of this tab. The client id is random per tab and kept
// in sessionStorage (`pliego.client`), so a reloaded tab gets its own lock back (under a new session id) as soon
// as the old page's event stream has closed. A duplicated tab copies sessionStorage, but the server never
// gives the lock to a second live page of the same client id: it opens read-only (review F2).

import { editApi, setSession } from './edit-api.js';

/** This tab's client id (32 hex digits). */
export function clientId() {
  let id = null;
  try { id = sessionStorage.getItem('pliego.client'); } catch { /* private mode */ }
  if (!id || !/^[0-9a-f]{16,64}$/.test(id)) {
    const b = new Uint8Array(16);
    crypto.getRandomValues(b);
    id = [...b].map((x) => x.toString(16).padStart(2, '0')).join('');
    try { sessionStorage.setItem('pliego.client', id); } catch { /* ignore */ }
  }
  return id;
}

/** A short name for this browser, shown to other windows ("Edge"). */
export function browserLabel() {
  const ua = navigator.userAgent || '';
  if (/Edg\//.test(ua)) return 'Edge';
  if (/OPR\//.test(ua)) return 'Opera';
  if (/Firefox\//.test(ua)) return 'Firefox';
  if (/Chrome\//.test(ua)) return 'Chrome';
  if (/Safari\//.test(ua)) return 'Safari';
  return 'Browser';
}

export class EditSession {
  constructor(pid) {
    this.pid = pid;
    this.client = clientId();
    this.label = browserLabel();
    /** @type {string|null} */ this.id = null;
    /** @type {'edit'|'read_only'|'none'} */ this.mode = 'none';
    this.reason = null;
    this.holder = null;
    this.features = [];
    this.extra = {};
  }

  get editing() { return this.mode === 'edit' && !!this.id; }

  /** Ask for the book's edit session. Resolves to the Session answer. */
  async acquire(takeOver = false) {
    const res = await editApi.session(this.pid, { client: this.client, label: this.label, take_over: !!takeOver });
    this.id = res.session || null;
    this.mode = res.mode === 'edit' && this.id ? 'edit' : 'read_only';
    this.reason = res.reason || null;
    this.holder = res.holder || null;
    this.features = res.features || [];
    this.extra = res;
    setSession(this.id);
    return res;
  }

  /** Release the session (keepalive on pagehide). Never throws. */
  async release(keepalive = false) {
    const id = this.id;
    this.id = null;
    this.mode = 'read_only';
    setSession(null);
    if (!id) return;
    try { await editApi.release(this.pid, id, keepalive); } catch (e) { console.warn('Session release failed', e); }
  }

  /** Forget the session without telling the server (it was taken over or expired). */
  drop() {
    this.id = null;
    this.mode = 'read_only';
    setSession(null);
  }
}
