// Print-export worker (export.md §12.4): a module worker with OffscreenCanvas. It loads fonts and images,
// renders bands with the same renderer as the page and PUTs the rows itself (same-origin fetch carries the
// session cookie). The page only gets progress messages.
//
// Created by export-runner.js as new Worker(new URL('./export-worker.js' + (mock ? '?mock' : ''), import.meta.url),
// {type: 'module'}) so that ?mock carries over to js/api.js. In mock mode the mock's export jobs live in the
// PAGE, so the worker relays its upload calls to the page ({type: 'io'} → {type: 'io-reply'}).
//
// Messages, page → worker (each with a request id `req` that every reply echoes): {type: 'check', project, plan}
//   · {type: 'export', job, project, plan, relay} · {type: 'band', project, render, y, h} (tests, previews) · {type: 'cancel'} · {type: 'io-reply', id, ok, result, error}
// worker → page: {type: 'hello', ok, reason} · {type: 'checked', items, dismissed} · {type: 'progress', n, rows, rows_total, stage}
//   · {type: 'render-done', n, outputs} · {type: 'finished', status} · {type: 'canceled'} · {type: 'error', message, code, status}
//   · {type: 'band', width, height, buffer} · {type: 'io', id, op, args}

import { browserChecks } from './preflight-browser.js';
import { runExport, Canceled } from './export-core.js';
import { exportApi, putRows } from './export-api.js';
import { renderBand, exportProject } from './band-render.js';
import { ImageStore } from '../render/images.js';

const post = (msg, transfer) => self.postMessage(msg, transfer || []);
let canceled = false;
let ioSeq = 0;
const pending = new Map();

function hello() {
  let ok = true, reason = '';
  try {
    if (typeof OffscreenCanvas === 'undefined') throw new Error('OffscreenCanvas is missing');
    const c = new OffscreenCanvas(4, 4);
    if (!c.getContext('2d')) throw new Error('OffscreenCanvas has no 2D context');
    if (!self.fonts || typeof FontFace === 'undefined') throw new Error('fonts are not available in workers');
    if (typeof createImageBitmap !== 'function') throw new Error('createImageBitmap is missing');
  } catch (e) { ok = false; reason = e.message; }
  post({ type: 'hello', ok, reason });
}

/** An upload call, done here or relayed to the page (mock mode). */
function relayIo(op, args, transfer) {
  const id = ++ioSeq;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    post({ type: 'io', id, op, args }, transfer);
  });
}

function makeIo(job, relay) {
  if (relay) {
    return {
      rows: (n, y, h, data) => relayIo('rows', [job, n, y, h, data], [data]),
      done: (n) => relayIo('done', [job, n]),
      finish: () => relayIo('finish', [job]),
    };
  }
  return {
    rows: (n, y, h, data) => putRows(job, n, y, h, data),
    done: (n) => exportApi.done(job, n),
    finish: () => exportApi.finish(job),
  };
}

self.onmessage = async (e) => {
  const msg = e.data || {};
  const req = msg.req ?? null; // echoed in every reply, so the page matches answers to requests
  try {
    switch (msg.type) {
      case 'check': {
        const { items, dismissed } = await browserChecks(exportProject(msg.project, msg.plan), msg.plan);
        post({ type: 'checked', req, items, dismissed });
        break;
      }
      case 'export': {
        canceled = false;
        const status = await runExport({
          project: msg.project, plan: msg.plan, io: makeIo(msg.job, !!msg.relay),
          onProgress: (p) => post({ type: 'progress', req, ...p }),
          onRenderDone: (r) => post({ type: 'render-done', req, ...r }),
          isCanceled: () => canceled,
        });
        post({ type: 'finished', req, status });
        break;
      }
      case 'band': {
        const project = exportProject(msg.project, msg.plan || null);
        const store = new ImageStore(project.id, { lossless: msg.lossless !== false });
        try {
          const img = await renderBand(project, msg.render, store, msg.y, msg.h, msg.opts || {});
          post({ type: 'band', req, width: img.width, height: img.height, buffer: img.data.buffer }, [img.data.buffer]);
        } finally { store.dispose(); }
        break;
      }
      case 'cancel':
        canceled = true;
        break;
      case 'io-reply': {
        const p = pending.get(msg.id);
        if (!p) break;
        pending.delete(msg.id);
        if (msg.ok) p.resolve(msg.result);
        else p.reject(Object.assign(new Error(msg.error?.message || 'upload failed'), msg.error || {}));
        break;
      }
      default:
        break;
    }
  } catch (err) {
    if (err instanceof Canceled) { post({ type: 'canceled', req }); return; }
    post({ type: 'error', req, message: err?.message || String(err), code: err?.code || null, status: err?.status ?? null });
  }
};

hello();
