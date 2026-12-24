// The in-memory book (editor.md §10.2): the project (book, spread infos, media, fonts, geometry) and every
// spread document. These are THE SAME objects the Viewer, the navigator, the preview and the renderer use;
// there is no second model. Commands put element objects in place through setElements(); every change
// notifies the listeners (redraw, thumbnails, Properties, autosave) with the file it touched.

import { invalidateMedia } from '../render/images.js';
import { refreshOrigin } from './transform.js';
import { t } from '../i18n.js';

export class DocStore {
  /**
   * @param {{project:any, docs:Map<string, any>}} o docs: sid → resolved spread document
   */
  constructor({ project, docs }) {
    this.project = project;
    this.docs = docs;
    /** @type {Map<string, number>} file → change counter */
    this.counters = new Map();
    /** @type {Set<(ev:{file:string, ids:string[]|null, kind?:string})=>void>} */
    this.listeners = new Set();
  }

  get pid() { return this.project.id; }

  /** @param {(ev:{file:string, ids:string[]|null, kind?:string})=>void} fn */
  onChange(fn) { this.listeners.add(fn); return () => this.listeners.delete(fn); }

  emit(ev) { for (const fn of this.listeners) { try { fn(ev); } catch (e) { console.error(e); } } }

  /** The spread document, or null. */
  doc(sid) { return this.docs.get(sid) || null; }

  /** True when the spread's file could be read (it can be edited). */
  editable(sid) { const d = this.doc(sid); return !!(d && d.spread && !d.loadError); }

  /** The live element list of a spread ([] when unreadable). */
  elements(sid) {
    const sp = this.doc(sid)?.spread;
    if (!sp) return [];
    if (!Array.isArray(sp.elements)) sp.elements = [];
    return sp.elements;
  }

  element(sid, id) { return this.elements(sid).find((e) => e.id === id) || null; }

  /** Replace the element list in place (keeps the array object) and notify. */
  setElements(sid, arr, ids = null) {
    const cur = this.elements(sid);
    if (cur !== arr) cur.splice(0, cur.length, ...arr);
    this.changed(sid, ids);
  }

  /** Replace one element object (by id) without notifying (live previews); returns the new object. */
  putLive(sid, el) {
    const arr = this.elements(sid);
    const i = arr.findIndex((e) => e.id === el.id);
    if (i >= 0) arr[i] = el;
    return el;
  }

  /** A file changed: bump its counter and notify (autosave marks it dirty). */
  changed(file, ids = null) {
    this.counters.set(file, (this.counters.get(file) || 0) + 1);
    this.emit({ file, ids, kind: 'edit' });
  }

  /** Notify a view-only change (reload from disk, spread operation): no dirty mark. */
  refreshed(file, kind = 'reload') { this.emit({ file, ids: null, kind }); }

  counter(file) { return this.counters.get(file) || 0; }

  /** Current rev of a file ('book' or a spread id). */
  rev(file) { return file === 'book' ? this.project.rev : this.doc(file)?.rev ?? null; }

  setRev(file, rev) {
    if (file === 'book') this.project.rev = rev;
    else { const d = this.doc(file); if (d) { d.rev = rev; if (d.info) d.info.rev = rev; } }
  }

  /** Human label of a file for messages ("Pages 3-4", "Cover", "the book settings"). */
  label(file) {
    if (file === 'book') return t('the book settings');
    return this.doc(file)?.info?.label || this.project.spreads?.find((s) => s.id === file)?.label || file;
  }

  /** Spread ids in book order. */
  order() { return (this.project.spreads || []).map((s) => s.id); }

  /** References per picture path in the in-memory documents (Photos tab "used"). */
  usedCounts() {
    const m = new Map();
    for (const doc of this.docs.values()) {
      for (const el of doc?.spread?.elements || []) {
        if ((el.type === 'photo' || el.type === 'image') && el.src) m.set(el.src, (m.get(el.src) || 0) + 1);
      }
    }
    return m;
  }

  /** Add (or update) a media entry after an upload or a file copy. */
  addMedia(entry) {
    if (!entry || !entry.path) return;
    const media = this.project.media || (this.project.media = []);
    const i = media.findIndex((m) => m.path === entry.path);
    if (i >= 0) media[i] = { ...media[i], ...entry }; else media.push(entry);
    invalidateMedia(this.project);
    this.emit({ file: null, ids: null, kind: 'media' });
  }

  removeMedia(paths) {
    const set = new Set(paths);
    const media = this.project.media || [];
    const keep = media.filter((m) => !set.has(m.path));
    if (keep.length !== media.length) {
      media.splice(0, media.length, ...keep);
      invalidateMedia(this.project);
      this.emit({ file: null, ids: null, kind: 'media' });
    }
  }

  /**
   * Replace a spread document's content with a fresh GET response, keeping the object (views hold it).
   * @param {string} sid
   * @param {any} fresh
   */
  replaceDoc(sid, fresh) {
    const d = this.doc(sid);
    if (!d) { this.docs.set(sid, fresh); return fresh; }
    for (const k of Object.keys(d)) if (!(k in fresh)) delete d[k];
    Object.assign(d, fresh);
    return d;
  }

  /**
   * Apply a SpreadsChanged answer (editor.md §9.4): book rev and spread list, SpreadInfos, geometry, problems;
   * the documents' infos are updated in place and the cover elements' `_origin` recomputed.
   */
  applySpreadsChanged(res) {
    const p = this.project;
    if (res.book_rev) p.rev = res.book_rev;
    if (Array.isArray(res.book_spreads) && p.book) p.book.spreads = res.book_spreads.slice();
    if (res.geometry) p.geometry = { ...(p.geometry || {}), ...res.geometry };
    if (Array.isArray(res.problems)) p.problems = res.problems;
    if (Array.isArray(res.spreads)) {
      const old = new Map((p.spreads || []).map((s) => [s.id, s]));
      const next = res.spreads.map((info) => {
        const o = old.get(info.id);
        if (o) { for (const k of Object.keys(o)) if (!(k in info)) delete o[k]; return Object.assign(o, info); }
        return info;
      });
      p.spreads = next;
      for (const info of next) {
        const d = this.doc(info.id);
        if (d && d.info !== info) {
          if (d.info) { for (const k of Object.keys(d.info)) if (!(k in info)) delete d.info[k]; Object.assign(d.info, info); }
          else d.info = info;
        }
        if (d && info.origins && d.spread) for (const el of d.spread.elements || []) refreshOrigin(el, d.info);
      }
    }
  }
}
