// Page side of the export pipeline (export.md §12.4): runs the checks and the export in the module worker
// when the browser supports it (module workers, OffscreenCanvas 2D, fonts in workers), otherwise on the
// main thread with the same code (export-core.js), yielding between bands so the page stays responsive.

import { isMock } from '../api.js';
import { exportApi, putRows } from './export-api.js';
import { runExport, Canceled } from './export-core.js';
import { browserChecks } from './preflight-browser.js';
import { exportProject } from './band-render.js';

export { Canceled };

/** Start the worker and wait for its hello. Resolves to the worker, or null when it cannot be used. */
function startWorker(search = '', timeoutMs = 8000) {
  if (typeof Worker === 'undefined' || typeof OffscreenCanvas === 'undefined') return Promise.resolve(null);
  let w;
  try {
    w = new Worker(new URL(`./export-worker.js${search}`, import.meta.url), { type: 'module' });
  } catch {
    return Promise.resolve(null);
  }
  return new Promise((resolve) => {
    const t = setTimeout(() => { w.terminate(); resolve(null); }, timeoutMs);
    w.onerror = (e) => { e.preventDefault?.(); clearTimeout(t); w.terminate(); resolve(null); };
    w.onmessage = (e) => {
      if (e.data?.type !== 'hello') return;
      clearTimeout(t);
      if (e.data.ok) resolve(w);
      else { console.warn('Export worker not usable:', e.data.reason); w.terminate(); resolve(null); }
    };
  });
}

export class ExportRunner {
  /** @param {{mode?: 'auto'|'worker'|'page', search?: string}} [opts] search: query string for the worker URL (tests) */
  constructor({ mode = 'auto', search = isMock ? '?mock' : '' } = {}) {
    this.search = search;
    this.mode = mode;
    this.worker = null;
    this.ready = null;
    this.canceled = false;
    /** Pending worker requests by id: every reply carries the id of its request (export verification R-F7). */
    this.pending = new Map();
    this.seq = 0;
  }

  /** 'worker' or 'page' (after init()). */
  get kind() { return this.worker ? 'worker' : 'page'; }

  init() {
    if (!this.ready) {
      this.ready = (this.mode === 'page' ? Promise.resolve(null) : startWorker(this.search)).then((w) => {
        this.worker = w;
        if (!w && this.mode === 'worker') throw new Error('The export worker is not available in this browser.');
        if (w) {
          w.onmessage = (e) => this._route(e.data);
          w.onerror = (e) => { e.preventDefault?.(); this._failAll(Object.assign(new Error(e.message || 'The export worker stopped.'), { code: 'worker' })); };
        }
        return this.kind;
      });
    }
    return this.ready;
  }

  /** Hand a worker message to the request it answers (relay calls carry no request id: they go to the export). */
  _route(m) {
    if (!m) return;
    const h = m.type === 'io' ? [...this.pending.values()].find((p) => p.kind === 'export') : this.pending.get(m.req);
    h?.on(m);
  }

  _failAll(err) {
    const all = [...this.pending.values()];
    this.pending.clear();
    for (const p of all) p.reject(err);
  }

  /** One request/response round with the worker; `on` sees every message of this request until it returns a value. */
  _talk(msg, on, transfer) {
    const req = ++this.seq;
    return new Promise((resolve, reject) => {
      const done = (fn, v) => { this.pending.delete(req); fn(v); };
      this.pending.set(req, {
        kind: msg.type,
        reject: (e) => done(reject, e),
        on: (m) => {
          if (m.type === 'error') { done(reject, Object.assign(new Error(m.message), { code: m.code, status: m.status })); return; }
          if (m.type === 'canceled') { done(reject, new Canceled()); return; }
          try {
            const r = on(m);
            if (r !== undefined) done(resolve, r);
          } catch (err) { done(reject, err); }
        },
      });
      this.worker.postMessage({ ...msg, req }, transfer || []);
    });
  }

  /**
   * Browser checks (fonts loaded in the export renderer, text overflow, box-based cover items measured on pixels).
   * @returns {Promise<{items: any[], dismissed: any[]}>}
   */
  async check(project, plan) {
    await this.init();
    if (!this.worker) return browserChecks(exportProject(project, plan), plan);
    return this._talk({ type: 'check', project, plan }, (m) => (m.type === 'checked' ? { items: m.items, dismissed: m.dismissed || [] } : undefined));
  }

  /**
   * Render and upload every render of the plan for a created job.
   * @param {{job:string, project:any, plan:any, onProgress?:(p:any)=>void, onRenderDone?:(r:any)=>void}} a
   * @returns {Promise<any>} final JobStatus; rejects with Canceled when stopped
   */
  async export({ job, project, plan, onProgress = () => {}, onRenderDone = () => {} }) {
    await this.init();
    this.canceled = false;
    if (!this.worker) {
      return runExport({
        project, plan, onProgress, onRenderDone, isCanceled: () => this.canceled, yieldBetweenBands: true,
        io: { rows: (n, y, h, d) => putRows(job, n, y, h, d), done: (n) => exportApi.done(job, n), finish: () => exportApi.finish(job) },
      });
    }
    const relay = isMock;
    return this._talk({ type: 'export', job, project, plan, relay }, (m) => {
      switch (m.type) {
        case 'progress': onProgress(m); return undefined;
        case 'render-done': onRenderDone(m); return undefined;
        case 'finished': return m.status;
        case 'canceled': throw new Canceled();
        case 'io': this._relay(m); return undefined;
        default: return undefined;
      }
    });
  }

  /** Mock mode: do the worker's upload call with the page's mock and answer it. */
  async _relay(m) {
    const fn = { rows: (id, n, y, h, d) => putRows(id, n, y, h, d), done: exportApi.done, finish: exportApi.finish }[m.op];
    try {
      const result = await fn(...m.args);
      this.worker?.postMessage({ type: 'io-reply', id: m.id, ok: true, result });
    } catch (e) {
      this.worker?.postMessage({ type: 'io-reply', id: m.id, ok: false, error: { message: e.message, code: e.code, status: e.status } });
    }
  }

  /**
   * Render one band in the export renderer (tests and the dialog's 1:1 check).
   * @returns {Promise<ImageData>}
   */
  async band(project, render, y, h, opts = {}) {
    await this.init();
    if (!this.worker) throw new Error('no worker');
    return this._talk({ type: 'band', project, render, y, h, opts }, (m) => (m.type === 'band'
      ? new ImageData(new Uint8ClampedArray(m.buffer), m.width, m.height) : undefined));
  }

  /** Stop at once: the worker is terminated (the caller deletes the job on the server). */
  cancel() {
    this.canceled = true;
    if (this.worker) {
      this.worker.terminate();
      this.worker = null;
      this.ready = null;
      this._failAll(new Canceled());
    }
  }

  dispose() {
    this.pending.clear();
    if (this.worker) this.worker.terminate();
    this.worker = null;
    this.ready = null;
  }
}
