// Photos from the computer (editor.md §8, §11.6): drag and drop over the window, the Add photos picker, the
// upload queue (two at a time, XMLHttpRequest progress) and its messages (§12.3). Also the drop of Photos tab
// tiles on the canvas. Uploaded files are stored unchanged by the server; duplicates are reported.

import { h } from '../util/dom.js';
import { editApi } from './edit-api.js';
import { toast } from './dialogs.js';
import { t, tn } from '../i18n.js';

export const PHOTO_MIME = 'application/x-pliego-photo';
export const ACCEPT = 'image/jpeg,image/png,image/tiff,image/gif,image/webp,image/bmp,.jpg,.jpeg,.png,.tif,.tiff,.gif,.webp,.bmp,.heic,.heif,.avif';


/** The user-facing message for a failed upload (§12.3). */
export function uploadMessage(name, err, limitMb = 200) {
  const code = err && err.code;
  const x = (err && err.extra) || {};
  if (code === 'unsupported_media') {
    if (x.format === 'heic') return t('{name} is in HEIC format (from an iPhone), which Pliego can\u2019t use yet. Save it as JPEG and add it again. On the iPhone: Settings \u203a Camera \u203a Formats \u203a Most Compatible.', { name });
    if (x.format === 'avif') return t('{name} is in AVIF format, which Pliego can\u2019t use yet. Save it as JPEG and add it again.', { name });
    return t('{name} is not a photo Pliego can use. Use JPEG, PNG, TIFF, GIF, WebP or BMP.', { name });
  }
  if (code === 'too_large') return t('{name} is larger than {mb} MB, the most Pliego accepts. Make a smaller copy and add that.', { name, mb: Math.round((x.limit || limitMb * 1048576) / 1048576) });
  if (code === 'too_many_pixels') return t('{name} is very large ({mp} megapixels). Pliego accepts photos up to {limit} megapixels; make a smaller copy and add that.', { name, mp: x.megapixels || '?', limit: x.limit || 150 });
  if (code === 'damaged') return t('{name} could not be read; the file may be damaged.', { name });
  if (code === 'network' || (err && err.status === 0)) return t('{name} was not added: Pliego is not reachable. Try again.', { name });
  if (code === 'io') return t('{name} was not added: Pliego could not write it (is the disk full?).', { name });
  if (code === 'locked' || code === 'session_expired') return t('{name} was not added: this book is read-only in this window.', { name });
  return t('{name} was not added: {error}.', { name, error: (err && err.message) || t('unknown error') });
}

export class Uploader {
  /** @param {any} ed the Editor */
  constructor(ed) {
    this.ed = ed;
    this.depth = 0;
    this.overlay = h('div', { class: 'ed-drop-overlay', hidden: true }, h('div', null, t('Drop photos to add them to this book')));
    this.input = h('input', { type: 'file', multiple: true, accept: ACCEPT, hidden: true, onchange: () => {
      const files = [...this.input.files];
      this.input.value = '';
      if (files.length) this.upload(files, null);
    } });
    const root = ed.viewer.shell;
    root.append(this.overlay, this.input);
    this.off = [];
    const on = (tg, type, fn) => { tg.addEventListener(type, fn); this.off.push(() => tg.removeEventListener(type, fn)); };
    const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
    const hasPhoto = (e) => [...(e.dataTransfer?.types || [])].includes(PHOTO_MIME);
    on(root, 'dragenter', (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      this.depth++;
      if (ed.session.editing) this.overlay.hidden = false;
    });
    on(root, 'dragleave', (e) => {
      if (!hasFiles(e)) return;
      this.depth = Math.max(0, this.depth - 1);
      if (!this.depth) this.overlay.hidden = true;
    });
    on(root, 'dragover', (e) => {
      if (hasFiles(e) || (hasPhoto(e) && this.overCanvas(e))) {
        e.preventDefault();
        e.dataTransfer.dropEffect = ed.canEdit() || (hasFiles(e) && ed.session.editing) ? 'copy' : 'none';
      }
    });
    on(root, 'drop', (e) => {
      this.depth = 0;
      this.overlay.hidden = true;
      if (hasPhoto(e)) {
        e.preventDefault();
        const path = e.dataTransfer.getData(PHOTO_MIME);
        if (path && this.overCanvas(e)) ed.dropPictures([path], ed.canvas.eventMm(e));
        return;
      }
      if (!hasFiles(e)) return;
      e.preventDefault();
      const files = [...e.dataTransfer.files];
      if (!files.length) return;
      const target = this.overCanvas(e) ? ed.canvas.eventMm(e) : null;
      this.upload(files, target);
    });
  }

  /** True when a drag event is over the canvas area. */
  overCanvas(e) {
    const r = this.ed.canvas.scroller.getBoundingClientRect();
    return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
  }

  pick() {
    if (!this.ed.session.editing) return;
    this.input.click();
  }

  /**
   * Upload files one by one, two at a time; then place them (§11.6): the first on a frame under the drop
   * point, or new frames at the drop point (cascaded 5 mm), or only into Photos.
   * @param {File[]} files
   * @param {[number, number]|null} target spread mm of the drop, or null
   */
  async upload(files, target) {
    const ed = this.ed;
    if (!ed.session.editing) { toast(t('This book is read-only in this window.'), 'error'); return; }
    const pha = files.filter((f) => /\.pha$/i.test(f.name));
    if (pha.length) toast(t('To import a FotoLibro book, go back to All projects.'), 'error', 8000);
    files = files.filter((f) => !/\.pha$/i.test(f.name));
    if (!files.length) return;
    const limitMb = Math.round((ed.app.edit?.max_image_upload || 200 * 1048576) / 1048576);
    const n = files.length;
    const progress = toast(tn(n, 'Adding {n} photo\u2026 ({done} of {n})', 'Adding {n} photos\u2026 ({done} of {n})', { done: 0 }), 'info', 3600000);
    let done = 0;
    const added = [], dups = [], errors = [];
    /** @type {(string|null)[]} */
    const placed = new Array(n).fill(null);
    let next = 0;
    const worker = async () => {
      while (next < n) {
        const i = next++;
        const f = files[i];
        try {
          const res = await editApi.upload(ed.pid, f);
          if (res.media) ed.store.addMedia(res.media);
          placed[i] = res.path;
          if (res.duplicate_of) dups.push(f.name); else added.push(res.path);
        } catch (err) {
          errors.push(uploadMessage(f.name, err, limitMb));
        }
        done++;
        progress.textContent = tn(n, 'Adding {n} photo\u2026 ({done} of {n})', 'Adding {n} photos\u2026 ({done} of {n})', { done });
      }
    };
    await Promise.all([worker(), worker()]);
    progress.remove();
    if (added.length) toast(tn(added.length, '{n} photo added.', '{n} photos added.'), 'ok');
    if (dups.length) toast(tn(dups.length, '{n} photo was already in this book and was not added again: {names}.', '{n} photos were already in this book and were not added again: {names}.', { names: dups.join(', ') }), 'info', 10000);
    for (const m of errors) toast(m, 'error', 12000);
    ed.photos?.update();
    const paths = placed.filter(Boolean);
    if (target && paths.length && ed.canEdit()) await ed.dropPictures(paths, target);
    return { added, dups, errors, paths };
  }

  destroy() {
    for (const f of this.off) f();
    this.overlay.remove();
    this.input.remove();
  }
}
