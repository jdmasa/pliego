// "Import FotoLibro book" dialog: choose or drop a .PhA, name the project, upload it (with a percentage),
// follow the import stages, then show a plain-language result built from the project's import/report.yaml
// (the same file `pliego import` prints). Works the same in desktop and server mode: the file always
// travels as a browser upload, never as a path on the server.

import { h, icon, mount, fmtBytes, debounce } from '../util/dom.js';
import { api, ApiError } from '../api.js';
import { t, tn, getLang } from '../i18n.js';

const MAGIC = 'AB#3aZ10';
const STAGES = [
  ['reading', t('Reading the book')],
  ['photos', t('Copying the original photos')],
  ['spreads', t('Building the pages')],
  ['fonts', t('Finding the fonts')],
  ['writing', t('Writing the project')],
];

/** True when a drag carries files. */
export function dragHasFiles(e) {
  return !!e.dataTransfer && Array.from(e.dataTransfer.types || []).includes('Files');
}

/** True when a file name looks like a FotoLibro book. */
export function isPhAName(name) {
  return /\.pha$/i.test(name || '');
}

/**
 * Open the import dialog.
 * @param {{app?: any, file?: File|null, onImported?: (pid: string) => void, navigate?: (hash: string) => void}} opts
 */
export function openImportDialog(opts = {}) {
  const dlg = new ImportDialog(opts);
  dlg.open();
  if (opts.file) dlg.pick(opts.file);
  return dlg;
}

class ImportDialog {
  constructor(opts) {
    this.opts = opts;
    this.file = null;
    this.xhr = null;
    this.job = null;
    this.jobId = null; // chosen here and sent with the upload, so Stop can always reach the import
    this.stopping = false;
    this.timer = 0;
    this.closed = false;
    this.busy = false;
    this.body = h('div', { class: 'import-body' });
    this.title = h('h2', { class: 'import-title', id: 'import-title' }, t('Import a FotoLibro book'));
    this.closeBtn = h('button', { class: 'icon-btn', type: 'button', title: t('Close'), 'aria-label': t('Close'), onclick: () => this.requestClose() }, icon('i-close'));
    this.card = h('div', { class: 'modal import-modal', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'import-title' },
      h('div', { class: 'modal-head' }, icon('i-import'), this.title, h('div', { class: 'spacer' }), this.closeBtn),
      this.body);
    this.backdrop = h('div', { class: 'modal-backdrop', onmousedown: (e) => { if (e.target === this.backdrop && !this.busy) this.requestClose(); } }, this.card);
    this.onKey = (e) => { if (e.key === 'Escape') { e.stopPropagation(); this.requestClose(); } };
    // A file dropped anywhere on the dialog is taken (and never opened by the browser itself).
    this.backdrop.addEventListener('dragover', (e) => { if (dragHasFiles(e)) e.preventDefault(); });
    this.backdrop.addEventListener('drop', (e) => {
      if (!dragHasFiles(e)) return;
      e.preventDefault();
      const f = e.dataTransfer.files?.[0];
      if (f && !this.busy) this.pick(f);
    });
  }

  open() {
    document.body.append(this.backdrop);
    document.addEventListener('keydown', this.onKey, true);
    this.showChoose();
  }

  close() {
    this.closed = true;
    clearTimeout(this.timer);
    if (this.xhr) this.xhr.abort();
    document.removeEventListener('keydown', this.onKey, true);
    this.backdrop.remove();
  }

  /** Close; while an upload or import runs, ask first (in the page) and stop it. */
  requestClose() {
    if (this.stopping) return;
    if (this.busy) { this.askStop(); return; }
    this.close();
  }

  // ---------------------------------------------------------------- step 1: choose a file
  showChoose(message = null) {
    this.busy = false;
    this.title.textContent = t('Import a FotoLibro book');
    const input = h('input', { type: 'file', accept: '.pha,.PhA,.PHA', class: 'visually-hidden', id: 'pha-input',
      onchange: () => { if (input.files && input.files[0]) this.pick(input.files[0]); } });
    const zone = h('label', { class: 'drop-zone', for: 'pha-input', tabindex: '0',
      onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); input.click(); } } },
      icon('i-book', 'big'),
      h('strong', null, t('Drop your FotoLibro book here')),
      h('span', null, t('or')),
      h('span', { class: 'btn primary' }, icon('i-file'), t('Choose a .PhA file…')),
      h('span', { class: 'note' }, t('FotoLibro books end in .PhA. They are usually in Documents › Mis Proyectos.')));
    zone.addEventListener('dragover', (e) => { if (dragHasFiles(e)) { e.preventDefault(); zone.classList.add('over'); } });
    zone.addEventListener('dragleave', () => zone.classList.remove('over'));
    zone.addEventListener('drop', (e) => {
      e.preventDefault(); e.stopPropagation();
      zone.classList.remove('over');
      const f = e.dataTransfer?.files?.[0];
      if (f) this.pick(f);
    });
    mount(this.body,
      message ? this.errorBox(message.title, message.text) : null,
      zone, input,
      h('p', { class: 'note center' }, t('Your photos are copied into the new project exactly as they are. The FotoLibro file is not changed.')));
  }

  // ---------------------------------------------------------------- step 2: check the file, name the project
  async pick(file) {
    this.file = file;
    if (!isPhAName(file.name)) {
      this.showChoose({ title: t('This is not a FotoLibro book'), text: t('“{name}” does not end in .PhA. Choose the .PhA file of your FotoLibro book.', { name: file.name }) });
      return;
    }
    let head;
    try {
      head = new TextDecoder('latin1').decode(await file.slice(0, 8).arrayBuffer());
    } catch {
      this.showChoose({ title: 'The file cannot be read', text: t('“{name}” is in use by another program. If FotoLibro has this book open, close FotoLibro and try again.', { name: file.name }) });
      return;
    }
    if (head !== MAGIC) {
      this.showChoose({ title: t('This is not a FotoLibro book'), text: t('“{name}” is not a book saved by FotoPrix FotoLibro, so it cannot be imported.', { name: file.name }) });
      return;
    }
    const max = this.opts.app?.import?.max_upload;
    if (max && file.size > max) {
      this.showChoose({ title: t('The file is too large'), text: t('“{name}” is {size}; this Pliego accepts files up to {max}.', { name: file.name, size: fmtBytes(file.size), max: fmtBytes(max) }) });
      return;
    }
    this.showName(file.name.replace(/\.pha$/i, ''));
  }

  showName(name, conflictFromServer = null) {
    this.busy = false;
    this.title.textContent = t('Import a FotoLibro book');
    const file = this.file;
    const nameInput = h('input', { type: 'text', class: 'text-input', id: 'import-name', value: name, maxlength: '120', autocomplete: 'off', spellcheck: 'false' });
    const conflictBox = h('div', { class: 'conflict', hidden: true });
    const go = h('button', { class: 'btn primary big', type: 'submit' }, icon('i-import'), t('Import'));
    let state = { exists: false, folder: name, suggestion: null };
    let choice = 'copy';
    let confirmed = false;
    const refresh = () => {
      if (!state.exists) {
        conflictBox.hidden = true;
        go.disabled = !nameInput.value.trim();
        return;
      }
      conflictBox.hidden = false;
      const copyRadio = h('input', { type: 'radio', name: 'conflict', value: 'copy', checked: choice === 'copy', onchange: () => { choice = 'copy'; refresh(); } });
      const replRadio = h('input', { type: 'radio', name: 'conflict', value: 'replace', checked: choice === 'replace', onchange: () => { choice = 'replace'; confirmed = false; refresh(); } });
      const confirmBox = h('input', { type: 'checkbox', checked: confirmed, onchange: (e) => { confirmed = e.target.checked; go.disabled = choice === 'replace' && !confirmed; } });
      mount(conflictBox,
        h('p', { class: 'conflict-title' }, icon('i-alert'), ' ' + t('A project called “{name}” already exists.', { name: state.folder })),
        h('label', { class: 'radio' }, copyRadio, ' ' + t('Import as a copy named “{name}”', { name: state.suggestion })),
        h('label', { class: 'radio' }, replRadio, ' ' + t('Replace the existing project')),
        choice === 'replace' ? h('label', { class: 'radio danger' }, confirmBox,
          ' ' + t('Yes, delete the old “{name}” project and replace it with this book.', { name: state.folder })) : null);
      go.disabled = choice === 'replace' && !confirmed;
    };
    const check = async () => {
      const value = nameInput.value.trim();
      if (!value) { state = { exists: false }; refresh(); return; }
      try {
        const r = await api.importCheck(value);
        if (nameInput.value.trim() !== value) return;
        state = r;
      } catch { state = { exists: false }; }
      refresh();
    };
    const debounced = debounce(check, 250);
    nameInput.addEventListener('input', () => { go.disabled = true; debounced(); });
    if (conflictFromServer) { state = conflictFromServer; refresh(); } else check();
    const form = h('form', { class: 'import-form', onsubmit: (e) => {
      e.preventDefault();
      if (go.disabled) return;
      this.start(nameInput.value.trim(), state.exists ? choice : 'fail');
    } },
      h('div', { class: 'file-chip' }, icon('i-file'), h('span', { class: 'file-name' }, file.name), h('span', { class: 'note' }, fmtBytes(file.size)),
        h('button', { class: 'link-btn', type: 'button', onclick: () => this.showChoose() }, t('Choose another file'))),
      h('label', { class: 'field-label', for: 'import-name' }, t('Name of the new project')),
      nameInput,
      conflictBox,
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Cancel')),
        go));
    mount(this.body, form);
    nameInput.focus();
    nameInput.select();
  }

  // ---------------------------------------------------------------- step 3: upload, then follow the import
  start(name, conflict) {
    this.busy = true;
    this.title.textContent = t('Importing “{name}”', { name });
    const bar = h('div', { class: 'progress-bar' }, h('div', { class: 'progress-fill' }));
    const label = h('div', { class: 'progress-label' }, t('Uploading the book… 0%'));
    const steps = h('ol', { class: 'stage-list' },
      h('li', { class: 'stage active', dataset: { stage: 'upload' } }, h('span', { class: 'stage-icon' }), t('Uploading the file')),
      STAGES.map(([id, text]) => h('li', { class: 'stage', dataset: { stage: id } }, h('span', { class: 'stage-icon' }), text)));
    const cancel = h('button', { class: 'btn', type: 'button', onclick: () => this.askStop() }, t('Stop'));
    const actions = h('div', { class: 'modal-actions' }, cancel);
    mount(this.body,
      h('div', { class: 'file-chip' }, icon('i-file'), h('span', { class: 'file-name' }, this.file.name), h('span', { class: 'note' }, fmtBytes(this.file.size))),
      bar, label, steps,
      h('p', { class: 'note' }, t('You can keep using Pliego in another tab while this runs.')),
      actions);
    this.ui = { bar, label, steps, actions, cancel };
    this.stopping = false;
    this.jobId = newJobId();

    const xhr = new XMLHttpRequest();
    this.xhr = xhr;
    const q = new URLSearchParams({ name, conflict, release: 'current', job: this.jobId });
    xhr.open('POST', `/api/imports?${q}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader('X-Pliego-Request', 'import');
    xhr.setRequestHeader('Accept', 'application/json');
    xhr.setRequestHeader('X-Pliego-Lang', getLang());
    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable) return;
      const p = e.loaded / e.total;
      this.setProgress(p * 0.5, t('Uploading the book… {pct}% ({done} of {total})', { pct: String(Math.floor(p * 100)), done: fmtBytes(e.loaded), total: fmtBytes(e.total) }));
    };
    xhr.upload.onload = () => this.setProgress(0.5, t('Upload complete. Starting the import…'));
    xhr.onerror = () => {
      if (this.closed || this.stopping) return;
      this.xhr = null;
      this.showError('upload_failed', t('The upload did not finish. If FotoLibro has this book open, close FotoLibro and try again. Also check that Pliego is still running.'));
    };
    xhr.onabort = () => { this.xhr = null; };
    xhr.onload = () => {
      this.xhr = null;
      if (this.closed || this.stopping) return; // stopNow() reads the final state itself
      let body = null;
      try { body = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
      if (xhr.status === 202 && body?.job) {
        this.job = body.job;
        this.markStage('upload', 'done');
        this.poll();
        return;
      }
      const err = body?.error || {};
      if (err.code === 'exists') {
        this.showName(name, { exists: true, folder: err.folder, suggestion: err.suggestion });
        return;
      }
      if (xhr.status === 401) {
        this.showError('unauthorized', t('Your Pliego session has ended. Open Pliego again from its window, then retry.'));
        return;
      }
      this.showError(err.code || 'internal', err.message || t('The server answered {status}.', { status: String(xhr.status) }));
    };
    const form = new FormData();
    form.append('file', this.file, this.file.name);
    xhr.send(form);
  }

  setProgress(p, text) {
    if (!this.ui) return;
    this.ui.bar.firstChild.style.width = `${Math.round(Math.min(1, Math.max(0, p)) * 1000) / 10}%`;
    if (text) this.ui.label.textContent = text;
  }

  markStage(id, state) {
    if (!this.ui) return;
    for (const li of this.ui.steps.children) {
      if (li.dataset.stage === id) {
        li.classList.remove('active', 'done');
        li.classList.add(state);
        li.firstChild.replaceChildren(state === 'done' ? icon('i-check') : '');
      }
    }
  }

  async poll() {
    if (this.closed || !this.job || this.stopping) return;
    let st;
    try {
      st = await api.importStatus(this.job);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        this.showError('internal', t('The import was lost (was Pliego restarted?). Please try again.'));
        return;
      }
      this.timer = setTimeout(() => this.poll(), 1500);
      return;
    }
    if (this.closed || this.stopping) return;
    const idx = STAGES.findIndex(([id]) => id === st.stage);
    STAGES.forEach(([id], i) => {
      if (st.state === 'done' || i < idx) this.markStage(id, 'done');
      else if (i === idx && st.state === 'running') this.markStage(id, 'active');
    });
    const stageText = idx >= 0 ? STAGES[idx][1] : t('Waiting for another import to finish');
    const count = st.total > 1 ? ' ' + t('({done} of {total})', { done: String(st.done), total: String(st.total) }) : '';
    this.setProgress(0.5 + 0.5 * (st.progress || 0), st.state === 'queued' ? t('Waiting for another import to finish…') : `${stageText}${count}…`);
    if (st.state === 'done') { this.showResult(st); return; }
    if (st.state === 'failed') { this.showError(st.error?.code, st.error?.message); return; }
    if (st.state === 'canceled') { this.showChoose({ title: t('Import stopped'), text: t('Nothing was added to your projects.') }); return; }
    this.timer = setTimeout(() => this.poll(), 400);
  }

  /** Ask, inside the dialog, whether to stop. The upload and the import keep running meanwhile
   *  (a native confirm() would freeze the page's own progress handling). */
  askStop() {
    if (!this.ui || this.stopping || !this.busy) return;
    const { actions, cancel } = this.ui;
    const keep = h('button', { class: 'btn', type: 'button', onclick: () => mount(actions, cancel) }, t('Keep importing'));
    const stop = h('button', { class: 'btn danger', type: 'button', onclick: () => this.stopNow() }, t('Stop importing'));
    mount(actions, h('span', { class: 'confirm-text' }, t('Stop importing this book?')), keep, stop);
    keep.focus();
  }

  /** Stop the upload or the import, then report what really happened (the import may have finished first). */
  async stopNow() {
    if (this.stopping) return;
    this.stopping = true;
    clearTimeout(this.timer);
    if (this.ui) {
      mount(this.ui.actions, h('span', { class: 'confirm-text' }, t('Stopping…')));
      this.ui.label.textContent = t('Stopping the import…');
    }
    if (this.xhr) { this.xhr.abort(); this.xhr = null; }
    const id = this.job || this.jobId;
    let st = null;
    if (id) {
      try { st = await api.importCancel(id); } catch { /* answered below by the status */ }
      st = await this.finalState(id, st);
    }
    this.stopping = false;
    this.busy = false;
    this.job = null;
    if (this.closed) return;
    if (!st || st.state === 'canceled') {
      this.showChoose({ title: t('Import stopped'), text: t('Nothing was added to your projects.') });
    } else if (st.state === 'done') {
      this.showResult(st, t('The import had already finished when you pressed Stop, so the book was added to your projects.'));
    } else if (st.state === 'failed') {
      this.showError(st.error?.code, st.error?.message);
    } else {
      this.showError('internal', t('Pliego is still stopping the import. Look at your projects list in a minute to see whether the book was added.'));
    }
  }

  /** Poll an import until it has finished, been cancelled or failed (at most about a minute). */
  async finalState(id, st) {
    for (let i = 0; i < 150; i++) {
      if (st && st.state !== 'queued' && st.state !== 'running') return st;
      await new Promise((r) => setTimeout(r, 400));
      try {
        st = await api.importStatus(id);
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null; // never started
      }
    }
    return st;
  }

  // ---------------------------------------------------------------- errors
  errorBox(title, text) {
    return h('div', { class: 'import-error', role: 'alert' }, icon('i-alert'), h('div', null, h('strong', null, title), h('p', null, text)));
  }

  showError(code, message) {
    this.busy = false;
    this.job = null;
    const titles = {
      not_pha: t('This is not a FotoLibro book'),
      not_photobook: t('This is not a photobook'),
      locked: t('The book is open in FotoLibro'),
      damaged: t('The file looks damaged'),
      too_large: t('The file is too large'),
      upload_failed: t('The upload did not finish'),
      unauthorized: t('Session ended'),
      exists: t('That name is taken'),
      canceled: t('Import stopped'),
    };
    this.title.textContent = t('The book could not be imported');
    mount(this.body,
      this.errorBox(titles[code] || t('Something went wrong'), message || t('The import failed.')),
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => this.close() }, t('Close')),
        h('button', { class: 'btn primary', type: 'button', onclick: () => this.showChoose() }, t('Choose another file')),
        this.file && code !== 'not_pha' && code !== 'not_photobook'
          ? h('button', { class: 'btn', type: 'button', onclick: () => this.pick(this.file) }, t('Try again')) : null));
  }

  // ---------------------------------------------------------------- step 4: result
  showResult(st, note = null) {
    this.busy = false;
    this.opts.onImported?.(st.project);
    const rep = st.report || {};
    const sum = rep.summary || {};
    const els = rep.elements || [];
    const baked = els.filter((e) => e.result === 'baked');
    const dropped = (rep.dropped || []).filter((d) => d.pha);
    const missing = sum.missing_fonts || [];
    const photosOK = sum.photos_identical !== false;
    const checks = (rep.check?.items || []).filter((c) => c.level === 'warning' || c.level === 'error');
    this.title.textContent = t('“{name}” is ready', { name: rep.title || st.title });
    const tile = (n, label) => h('div', { class: 'tile' }, h('div', { class: 'tile-n' }, String(n ?? 0)), h('div', { class: 'tile-l' }, label));
    const list = (items) => h('ul', { class: 'plain-list' }, items.map((x) => h('li', null, x)));
    const where = (sid) => (rep.spreads || []).find((s) => s.id === sid)?.label || sid;
    const kind = { photo: t('Photo'), text: t('Text'), image: t('Picture'), shape: t('Shape') };
    const open = h('button', { class: 'btn primary big', type: 'button', onclick: () => {
      this.close();
      const hash = `#/p/${encodeURIComponent(st.project)}`;
      if (this.opts.navigate) this.opts.navigate(hash); else location.hash = hash;
    } }, icon('i-book'), t('Open book'));
    mount(this.body,
      note ? h('div', { class: 'callout warn' }, icon('i-alert'), note) : null,
      h('div', { class: 'result-ok' }, icon('i-check'), h('span', null, t('Imported from {source}', { source: rep.source?.name || st.source }) + (rep.product?.name ? ` · ${rep.product.name}` : ''))),
      h('div', { class: 'tiles' },
        tile(sum.spreads, t('spreads')), tile(sum.pages, t('pages')), tile(sum.photos, t('photos')), tile(sum.texts, t('texts'))),
      h('ul', { class: 'message-list' }, (sum.messages || []).map((m) => h('li', null, m))),
      h('div', { class: photosOK ? 'callout ok' : 'callout warn' }, icon(photosOK ? 'i-check' : 'i-alert'),
        photosOK ? t('All photos were kept exactly as the originals.') : t('Some photos could not be kept exactly; see the list below.')),
      checks.length ? h('details', { class: 'result-section', open: true },
        h('summary', null, t('Worth checking ({n})', { n: checks.length })),
        h('p', { class: 'note' }, t('The project list shows the same notes on the book\u2019s card.')),
        list(checks.map((c) => `${c.spread ? `${where(c.spread)}: ` : ''}${c.message}`))) : null,
      baked.length ? h('details', { class: 'result-section' },
        h('summary', null, t('Shown with FotoLibro\u2019s own picture ({n})', { n: baked.length })),
        h('p', { class: 'note' }, t('These look exactly as in FotoLibro. Pliego cannot draw them itself yet.')),
        list(baked.map((e) => t('{kind} on {where}: {reason}.', { kind: kind[e.type] || t('Item'), where: where(e.spread), reason: e.reason })))) : null,
      dropped.length ? h('details', { class: 'result-section' },
        h('summary', null, t('Removed ({n})', { n: dropped.length })),
        list(dropped.map((d) => `${where(d.spread)}: ${d.reason}.`))) : null,
      missing.length ? h('details', { class: 'result-section', open: true },
        h('summary', null, t('Missing fonts ({n})', { n: missing.length })),
        h('p', { class: 'note' }, t('Install these fonts on this computer, then reopen the book; until then FotoLibro’s picture of those texts is shown.')),
        list(missing)) : null,
      (rep.warnings || []).length ? h('details', { class: 'result-section' },
        h('summary', null, t('Notes ({n})', { n: rep.warnings.length })), list(rep.warnings)) : null,
      h('div', { class: 'modal-actions' },
        h('button', { class: 'btn', type: 'button', onclick: () => { this.file = null; this.showChoose(); } }, t('Import another')),
        open));
    open.focus();
  }
}

/** A random import id (24 hex digits), sent with the upload so Stop can cancel the import at any moment. */
function newJobId() {
  const b = new Uint8Array(12);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
}
