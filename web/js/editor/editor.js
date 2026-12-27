// The editor (editor.md §10). Created by the Viewer when the server allows editing (app.read_only === false).
// It owns the DocStore (the SAME spread documents the Viewer, navigator, preview and renderer use), the
// history, the selection, the save manager, the edit session and the event stream; it wires the canvas
// interaction, the edit toolbar, the Properties panel, the Photos tab, uploads and the double page tools.
// It never draws content: the canvas is still drawSpread (ADR-009); the editor only draws overlays.

import { h, icon } from '../util/dom.js';
import { t, tn, locale } from '../i18n.js';
import { mediaIndex, invalidateMedia } from '../render/images.js';
import { loadFaces, invalidateFonts } from '../render/fonts.js';
import { ApiError } from '../api.js';
import { rotatedBBox } from '../model/geometry.js';
import { DocStore } from './doc-store.js';
import { History } from './history.js';
import { diffChange } from './commands.js';
import { Selection } from './selection.js';
import { SaveManager } from './save.js';
import { EditSession } from './session.js';
import { openEvents } from './events.js';
import { editApi } from './edit-api.js';
import { Interaction } from './handles.js';
import { toast, ask, askBaked, askConflict } from './dialogs.js';
import { openTextDialog, plainText, mergeText } from './text-dialog.js';
import { TextEditSession } from './text-edit.js';
import { textLength } from './text-model.js';
import {
  moveBy, reanchor, roundEl, zOrder, nextId, pageAt, frameSizeFor, cropReset, refreshOrigin, safeRect, gridPlace, freeSpot,
} from './transform.js';
import { makeClip, writeClip, readClip, placePaste, pathsOf, rewritePaths } from './clipboard.js';
import { buildToolbar } from './tools.js';
import { onKey as keyHandler } from './keys.js';
import { Uploader } from './upload.js';
import { SpreadTools } from './spreads.js';
import { openBookSettings } from './book-settings.js';
import { PhotosTab } from './drawer-photos.js';
import { LayoutsTab } from './drawer-layouts.js';
import { BackgroundsTab } from './drawer-backgrounds.js';
import { MasksTab, refreshShapes } from './drawer-masks.js';

// Teardown of an earlier editor of this page, per book: a re-opened book waits for it (save, then release)
// before asking for the lock, so the two never overlap (review F3).
const leaving = new Map();
const LEFT_KEY = (pid) => `pliego.left.${pid}`;
/** True when this tab left the book a moment ago (a reload or a quick re-open). */
function recentlyLeft(pid) {
  try { return Date.now() - Number(sessionStorage.getItem(LEFT_KEY(pid)) || 0) < 15000; } catch { return false; }
}
function markLeft(pid) { try { sessionStorage.setItem(LEFT_KEY(pid), String(Date.now())); } catch { /* ignore */ } }
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const ADJ0 = { brightness: 0, contrast: 0, saturation: 0, cyan_red: 0, magenta_green: 0, yellow_blue: 0, red: 0, green: 0, blue: 0 };

export class Editor {
  /** @param {any} viewer the Viewer (project, docs, canvas, nav, drawer, shell, topbar, statusLeft) */
  constructor(viewer) {
    this.viewer = viewer;
    this.project = viewer.project;
    this.pid = viewer.pid;
    this.app = viewer.app || {};
    this.snapOn = localStorage.getItem('pliego.snap') !== '0';
    this.keepShape = new Map();
    this.cleanups = [];
    this.destroyed = false;
    this.started = false;
    this.navTimers = new Map();
    this.hintShown = new Map();
  }

  get canvas() { return this.viewer.canvas; }
  get sid() { return this.viewer.sid; }

  // ------------------------------------------------------------------ start

  async start() {
    const v = this.viewer;
    // Every spread document, so copy/paste, used counts and spread operations work everywhere (§10.2).
    const ids = (this.project.spreads || []).map((s) => s.id);
    const docs = new Map();
    await Promise.all(ids.map(async (id) => { docs.set(id, await v.loadSpread(id)); }));
    if (this.destroyed) return;
    this.store = new DocStore({ project: this.project, docs });
    this.selection = new Selection(() => this.onSelection());
    this.history = new History({ store: this.store, onApply: (cmd, dir) => this.afterStep(cmd, dir), onChange: () => this.tools?.update() });
    this.session = new EditSession(this.pid);
    this.saver = new SaveManager({
      store: this.store,
      onStatus: (st) => this.showStatus(st),
      onConflict: (file, err) => this.resolveConflict(file, err),
      onSessionExpired: () => this.renewSession(),
      onLocked: () => this.lostLock('taken_over'),
      onYamlError: (file, err) => this.yamlError(file, err),
      onSaved: (file, res) => this.saved(file, res),
      isBusy: () => !!this.interaction?.busy,
    });
    this.store.onChange((ev) => this.onStoreChange(ev));

    this.buildChrome();
    this.interaction = new Interaction(this);
    this.canvas.setInteraction(this.interaction);
    this.spreads = new SpreadTools(this);
    this.photos = new PhotosTab(this);
    v.drawer.override?.('images', { label: t('Photos'), icon: 'i-image', render: () => this.photos.render() });
    this.layouts = new LayoutsTab(this);
    v.drawer.override?.('layouts', { label: t('Layouts'), icon: 'i-layout', render: () => this.layouts.render() });
    this.backgrounds = new BackgroundsTab(this);
    v.drawer.override?.('backgrounds', { label: t('Backgrounds'), icon: 'i-background', render: () => this.backgrounds.render() });
    this.masks = new MasksTab(this);
    v.drawer.override?.('masks', { label: t('Masks and frames'), icon: 'i-mask', render: () => this.masks.render() });
    this.uploader = new Uploader(this);
    this.bindWindow();

    const prev = leaving.get(this.pid);
    if (prev) await Promise.race([prev, sleep(8000)]);
    if (this.destroyed) return;
    await this.acquire(false);
    this.started = true;
    // Hook for the DevTools acceptance drivers (work\editor\…); not used by the UI.
    globalThis.__pliegoEditor = this;
    this.spreads.renderStatus();
    this.tools.update();
    this.offerRescue();
  }

  /** Top-bar save status, edit toolbar, read-only banner. */
  buildChrome() {
    const v = this.viewer;
    this.statusBtn = h('button', { type: 'button', class: 'save-status', onclick: () => this.saver.retryNow() });
    v.topbar?.querySelector('.doc-title')?.after(this.statusBtn);
    this.settingsBtn = h('button', { type: 'button', class: 'btn', id: 'book-settings-btn', title: t('Book settings: single first and last page'),
      onclick: () => openBookSettings(this) }, icon('i-more'), h('span', null, t('Book settings')));
    v.guidesBtn?.after(this.settingsBtn);
    this.tools = buildToolbar(this);
    v.shell.classList.add('editing');
    v.topbar?.after(this.tools.el);
    this.banner = h('div', { class: 'ro-banner', hidden: true, role: 'status' });
    v.shell.querySelector('.center')?.prepend(this.banner);
  }

  bindWindow() {
    const on = (target, type, fn, opts) => { target.addEventListener(type, fn, opts); this.cleanups.push(() => target.removeEventListener(type, fn, opts)); };
    on(window, 'beforeunload', (e) => {
      if (this.saver.pending) { this.saver.writeRescue(); e.preventDefault(); e.returnValue = ''; }
    });
    on(window, 'pagehide', () => {
      markLeft(this.pid);
      const pending = this.saver.pending;
      if (pending) this.saver.writeRescue();
      const sent = this.saver.sendKeepalive();
      // A release could overtake the keepalive saves; the session expires by itself 20 s later.
      if (!sent.length && !pending) this.session.release(true);
    });
    on(document, 'visibilitychange', () => {
      if (document.visibilityState === 'hidden' && this.saver.pending) { this.saver.writeRescue(); this.saver.flush(); }
    });
    // Ctrl+S works even while typing in a field (§11.10).
    on(window, 'keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === 's' || e.key === 'S')) {
        e.preventDefault();
        e.stopPropagation();
        this.saveNow();
      }
    }, true);
  }

  // ------------------------------------------------------------------ session, lock, events

  async acquire(takeOver) {
    let res = null;
    try {
      res = await this.session.acquire(takeOver);
      // The lock is still held by an earlier page of this same tab that is finishing (a reload, or the book
      // re-opened at once): wait for it a few seconds. A duplicated tab never gets the lock this way: it
      // stays read-only (review F2).
      for (let i = 0; i < 12 && !takeOver && !this.destroyed && res?.mode === 'read_only' && res.reason === 'locked'
        && res.holder?.same_tab && (recentlyLeft(this.pid) || leaving.has(this.pid)); i++) {
        await sleep(500);
        res = await this.session.acquire(false);
      }
    } catch (e) {
      console.warn('Edit session failed', e);
      this.session.mode = 'read_only';
      this.session.reason = e instanceof ApiError && e.status === 0 ? 'network' : 'error';
    }
    this.saver.enabled = this.session.editing;
    this.reopenEvents();
    this.updateMode();
    if (this.session.editing) {
      // Files changed while read-only are saved now.
      for (const f of this.saver.dirtyFiles()) this.saver.markDirty(f);
    }
    return res;
  }

  reopenEvents() {
    this.events?.close();
    this.firstHello = true;
    this.events = openEvents(this.pid, this.session.id, (type, data) => this.onEvent(type, data));
  }

  async renewSession() {
    try {
      await this.session.acquire(false);
    } catch { return false; }
    this.saver.enabled = this.session.editing;
    this.reopenEvents();
    this.updateMode();
    if (!this.session.editing) {
      this.showBanner(t('Pliego lost the connection to this book for a while and another window is editing it now.'), t('Edit here instead'), () => this.takeOver());
    }
    return this.session.editing;
  }

  async takeOver() {
    this.showBanner(t('Asking the other window to save and let go…'));
    await this.acquire(true);
    if (this.session.editing) { toast(t('You can edit this book here now.'), 'ok'); this.offerRescue(); }
  }

  /** The lock went elsewhere: read-only now (§6.1, §12.3). */
  lostLock(reason) {
    const unsaved = this.saver.pending;
    if (unsaved) this.saver.writeRescue();
    this.session.drop();
    this.saver.enabled = false;
    this.updateMode();
    this.showBanner(unsaved
      ? t('This book is now being edited in another window. Your last changes here could not be saved.')
      : t('This book is now being edited in another window. Everything you did here was saved.'),
    t('Edit here instead'), () => this.takeOver());
    void reason;
  }

  /** Read-only state: banner text, toolbar, Properties, status. */
  updateMode() {
    const s = this.session;
    this.viewer.shell.classList.toggle('ed-readonly', !s.editing);
    if (s.editing) this.hideBanner();
    else if (s.reason === 'locked') {
      const other = s.holder && s.holder.here === false;
      this.showBanner(other ? t('Read-only: this book is open for editing in another copy of Pliego.') : t('Read-only: this book is open for editing in another window.'),
        t('Edit here instead'), () => this.takeOver());
    } else if (s.reason === 'requires') {
      const f = (s.features || s.extra?.features || []).join(', ');
      this.showBanner(f ? t('This book uses features this version of Pliego does not know ({features}). It opens read-only so nothing is lost.', { features: f })
        : t('This book uses features this version of Pliego does not know. It opens read-only so nothing is lost.'));
    } else if (s.reason === 'book_error') {
      this.showBanner(s.extra?.line
        ? t('This book can\u2019t be edited because book.yaml has a mistake (line {line}). Fix the file, then open the book again.', { line: String(s.extra.line) })
        : t('This book can\u2019t be edited because book.yaml has a mistake. Fix the file, then open the book again.'));
    } else if (s.reason === 'network') {
      this.showBanner(t('Read-only: Pliego is not reachable.'), t('Try again'), () => this.acquire(false));
    } else if (s.reason) {
      this.showBanner(t('Read-only: this book can\u2019t be edited now.'), t('Try again'), () => this.acquire(false));
    }
    this.saver.emit();
    this.tools?.update();
    this.photos?.update();
    this.renderSide();
    this.redrawOverlay();
  }

  showBanner(text, action, fn) {
    this.bannerArgs = [text, action, fn];
    this.banner.hidden = false;
    this.banner.replaceChildren(icon('i-alert'), h('span', null, text),
      action ? h('button', { type: 'button', class: 'btn', onclick: fn }, action) : null);
  }

  hideBanner() { this.banner.hidden = true; this.banner.textContent = ''; this.bannerArgs = null; this.beforeFree = undefined; }

  async onEvent(type, data) {
    if (this.destroyed) return;
    switch (type) {
      case 'hello':
        if (!this.firstHello) await this.checkRevs();
        this.firstHello = false;
        break;
      case 'file-changed': {
        if (!data) return;
        if (data.by === 'app' && data.session && data.session === this.session.id) return;
        if (data.file === 'book.yaml' || !data.sid) { await this.reloadProject(data.by === 'outside'); return; }
        await this.externalChange(data.sid, data.rev, data.by === 'outside');
        break;
      }
      case 'media-changed':
        if (!data) return;
        if (data.removed?.length) this.store.removeMedia(data.removed);
        if (data.added?.some((p) => !mediaIndex(this.project).has(p))) await this.refreshMedia();
        break;
      case 'lock':
        if (!data || this.session.editing) return;
        if (data.state === 'free') {
          // A take-over sends "free" (the old holder let go) right before "held" (the new one): keep the
          // banner that was there so it can come back when the lock is taken again.
          if (!this.beforeFree) this.beforeFree = this.bannerArgs || null;
          this.showBanner(t('The other window closed this book.'), t('Edit here'), () => this.takeOver());
        } else if (data.holder) {
          this.session.holder = data.holder;
          if (this.beforeFree !== undefined) {
            const prev = this.beforeFree;
            this.beforeFree = undefined;
            if (prev) this.showBanner(...prev);
            else this.showBanner(t('Read-only: this book is open for editing in another window.'), t('Edit here instead'), () => this.takeOver());
          }
        }
        break;
      case 'lock-request':
        if (!this.session.editing) return;
        await this.saver.flush();
        await this.session.release(false);
        this.lostLock('taken_over');
        break;
      case 'lock-lost':
        if (this.session.editing) this.lostLock(data?.reason || 'taken_over');
        break;
      case 'book-deleted': // moved to the trash (start screen or another window): back to the start screen
        toast(t('This book was deleted.'), 'info', 6000);
        location.hash = '#/';
        break;
      default: break;
    }
  }

  /** After a reconnect: compare the revs we hold with the server's (§6.4). */
  async checkRevs() {
    let p;
    try { p = await editApi.project(this.pid); } catch { return; }
    if (p.rev !== this.project.rev) { await this.reloadProject(true, p); return; }
    for (const info of p.spreads || []) {
      if (this.store.doc(info.id) && info.rev && info.rev !== this.store.rev(info.id)) await this.externalChange(info.id, info.rev, true);
    }
  }

  async externalChange(sid, rev, outside) {
    if (!this.store.doc(sid)) { await this.reloadProject(outside); return; }
    if (rev && rev === this.store.rev(sid)) return;
    if (this.saver.isDirty(sid) && this.session.editing) {
      const choice = await askConflict(this.store.label(sid));
      if (choice === 'mine') { this.store.setRev(sid, rev); this.saver.save(sid); return; }
      await this.reloadSpread(sid);
      this.history.clear();
      toast(t('Undo history was cleared because the book was changed outside this window.'));
      return;
    }
    await this.reloadSpread(sid);
    // Undo steps on this file would put old snapshots back over the new content (review F7).
    const cleared = this.history.forget(sid);
    const name = this.store.label(sid);
    if (outside || cleared) {
      toast(outside
        ? (cleared ? t('\u201c{name}\u201d was changed outside Pliego and has been reloaded. Undo history was cleared.', { name }) : t('\u201c{name}\u201d was changed outside Pliego and has been reloaded.', { name }))
        : t('\u201c{name}\u201d was changed in another window and has been reloaded. Undo history was cleared.', { name }));
    }
  }

  async reloadSpread(sid, fresh = null) {
    try {
      fresh = fresh || await editApi.spread(this.pid, sid);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) { await this.reloadProject(true); return; }
      if (e instanceof ApiError && e.code === 'yaml_error') { this.yamlError(sid, e); return; }
      console.warn('Reload failed', sid, e);
      return;
    }
    this.store.replaceDoc(sid, fresh);
    this.saver.markClean(sid);
    if (sid === this.sid) { this.selection.prune(this.elements().map((e) => e.id)); this.canvas.load(); }
    this.store.refreshed(sid);
    this.afterDocChange(sid);
  }

  /** book.yaml changed: reload the project, the navigator and every spread whose rev changed. */
  async reloadProject(outside = false, fresh = null) {
    let p = fresh;
    try { p = p || await editApi.project(this.pid); } catch (e) { console.warn('Project reload failed', e); return; }
    const proj = this.project;
    const oldRevs = new Map((proj.spreads || []).map((s) => [s.id, s.rev]));
    for (const k of ['book', 'geometry', 'fonts', 'problems']) if (k in p) proj[k] = p[k];
    proj.rev = p.rev;
    if (p.media) { proj.media = p.media; invalidateMedia(proj); this.store.emit({ file: null, ids: null, kind: 'media' }); }
    this.store.applySpreadsChanged({ book_rev: p.rev, book_spreads: p.book?.spreads, spreads: p.spreads, geometry: p.geometry, problems: p.problems });
    for (const info of p.spreads || []) {
      if (!this.store.doc(info.id)) {
        const doc = await this.viewer.loadSpread(info.id);
        this.putDoc(info.id, doc);
      } else if (info.rev && oldRevs.get(info.id) !== info.rev && info.rev !== this.store.rev(info.id)) {
        await this.externalChange(info.id, info.rev, outside);
      }
    }
    for (const id of [...this.store.docs.keys()]) if (!(p.spreads || []).some((s) => s.id === id)) this.dropDoc(id);
    this.spreadsRefreshed();
  }

  async refreshMedia() {
    try {
      const p = await editApi.project(this.pid);
      const have = mediaIndex(this.project);
      for (const m of p.media || []) if (!have.has(m.path)) this.store.addMedia(m);
    } catch (e) { console.warn('Media refresh failed', e); }
  }

  // ------------------------------------------------------------------ documents

  doc() { return this.store?.doc(this.sid) || null; }
  elements() { return this.store.elements(this.sid); }
  element(id) { return this.elements().find((e) => e.id === id) || null; }
  selected() { return this.selection.ids.map((id) => this.element(id)).filter(Boolean); }
  primary() { return this.selection.primary ? this.element(this.selection.primary) : null; }

  /** True when this tab may change the current spread. */
  canEdit() {
    return !!(this.sid && this.session?.editing && this.store?.editable(this.sid) && !this.saver?.st(this.sid).blocked);
  }

  mediaFor(el) { return el && el.src ? mediaIndex(this.project).get(el.src) || null : null; }

  /** Add a document (new spread, restore) to the store and the Viewer's cache. */
  putDoc(sid, doc) {
    this.store.docs.set(sid, doc);
    this.viewer.docs.set(sid, Promise.resolve(doc));
    this.saver.markClean(sid);
  }

  dropDoc(sid) {
    this.store.docs.delete(sid);
    this.viewer.docs.delete(sid);
    this.saver.files.delete(sid);
  }

  // ------------------------------------------------------------------ change plumbing

  /**
   * Commit a live edit as one undo step: compare the element list from the start of the gesture (`prev`)
   * with the current one (objects compared by identity).
   */
  commitLive(label, prev, opts = {}) {
    const now = this.elements().slice();
    const cmd = diffChange(this.sid, label, prev, now, {
      selBefore: opts.selBefore ?? this.selection.ids.slice(),
      selAfter: opts.selAfter ?? this.selection.ids.slice(),
      mergeKey: opts.mergeKey,
    });
    if (!cmd) { this.redraw(); return null; }
    this.history.push(cmd);
    this.store.changed(this.sid, [...cmd.after.els.keys()]);
    // Resized photos: built-in masks and frames are redrawn for the new shape (docs/masks.md, "Resizing").
    refreshShapes(this, cmd).catch((e) => console.error(e));
    return cmd;
  }

  /** Replace the given elements with fn(el) (objects are replaced, never mutated) and commit. */
  updateElements(label, ids, fn, opts = {}) {
    if (!this.canEdit()) return null;
    const prev = this.elements().slice();
    let any = false;
    for (const id of ids) {
      const el = this.element(id);
      if (!el) continue;
      const n = fn(el);
      if (n && n !== el) { this.store.putLive(this.sid, n); any = true; }
    }
    if (!any) return null;
    return this.commitLive(label, prev, opts);
  }

  /**
   * A non-move edit of items (editor.md §4.8): baked items ask first and become live.
   * Resolves to the command, or null when nothing changed or the user said Cancel.
   */
  async editElements(label, ids, fn, opts = {}) {
    if (!this.canEdit()) return null;
    const els = ids.map((id) => this.element(id)).filter(Boolean);
    if (!els.length) return null;
    if (!opts.pure && els.some((e) => e.render === 'baked')) {
      if (!(await this.confirmBaked())) return null;
    }
    return this.updateElements(label, els.map((e) => e.id), (el) => {
      const n = fn(el);
      if (!n || n === el) return el;
      return !opts.pure && n.render === 'baked' ? { ...n, render: 'live' } : n;
    }, opts);
  }

  /** Replace the whole element list (add, delete, z-order) and commit. */
  replaceList(label, list, opts = {}) {
    if (!this.canEdit()) return null;
    const prev = this.elements().slice();
    const arr = this.elements();
    arr.splice(0, arr.length, ...list);
    return this.commitLive(label, prev, opts);
  }

  confirmBaked() { return askBaked(this.pid); }

  onStoreChange(ev) {
    if (ev.kind === 'edit' && ev.file) this.saver.markDirty(ev.file);
    if (ev.kind === 'media') { this.photos?.update(); this.renderSideSoon(); return; }
    if (ev.file) this.afterDocChange(ev.file);
  }

  /** A spread document changed (edit, undo, reload): redraw, thumbnails, Properties, Photos. */
  afterDocChange(file) {
    if (file === this.sid) { this.redraw(); this.renderSideSoon(); this.canvas.loadQuiet(); }
    if (file && file !== 'book') {
      clearTimeout(this.navTimers.get(file));
      this.navTimers.set(file, setTimeout(() => { this.navTimers.delete(file); this.viewer.nav?.refresh(file); }, 800));
    }
    this.photos?.updateSoon();
    this.tools?.update();
  }

  redraw() {
    this.canvas.schedule();
    this.redrawOverlay();
  }

  redrawOverlay() {
    if (this.ovRaf) return;
    this.ovRaf = requestAnimationFrame(() => { this.ovRaf = 0; this.canvas.drawOverlay(); });
  }

  // ------------------------------------------------------------------ selection, side panel

  onSelection() {
    this.redrawOverlay();
    this.tools?.update();
  }

  /** Called by the interaction after a click or rubber band: show Properties. */
  selectionChanged() {
    this.viewer.selected = this.primary();
    if (this.selection.size && this.viewer.sideTab !== 'element') this.viewer.renderSide('element');
    else this.renderSideSoon();
  }

  renderSideSoon() {
    if (this.sideRaf || this.interaction?.busy) return;
    this.sideRaf = requestAnimationFrame(() => { this.sideRaf = 0; this.renderSide(); });
  }

  renderSide() {
    const v = this.viewer;
    if (v.sideTab !== 'element' && v.sideTab) { if (v.sideTab === 'problems' || v.sideTab === 'fonts') return; }
    // Never rebuild under the user's cursor: wait until the field loses focus. Only fields the user types in
    // (or a slider being dragged) wait; a focused button must not freeze the panel (it would keep showing
    // stale values after the next drop or canvas edit). Their focus is put back after the rebuild.
    const active = document.activeElement;
    const inSide = active && v.sideBody?.contains(active) && active !== v.sideBody;
    const typing = inSide && (active.isContentEditable || active.tagName === 'TEXTAREA' || active.tagName === 'SELECT' ||
      (active.tagName === 'INPUT' && (active.type === 'range' ? active.matches(':active') : !['button', 'checkbox', 'radio', 'color'].includes(active.type))));
    if (inSide && !typing) {
      const label = active.getAttribute('aria-label');
      v.selected = this.primary();
      v.renderSide();
      if (label) {
        const again = [...v.sideBody.querySelectorAll('[aria-label]')].find((x) => x.getAttribute('aria-label') === label && x.tagName === active.tagName);
        again?.focus({ preventScroll: true });
      }
      return;
    }
    if (typing) {
      if (!this.sidePending) {
        this.sidePending = true;
        active.addEventListener('focusout', () => { this.sidePending = false; setTimeout(() => this.renderSideSoon(), 0); }, { once: true });
      }
      return;
    }
    v.selected = this.primary();
    v.renderSide();
  }

  /** The Viewer switched spread. */
  onSpread(sid) {
    this.textEdit?.end('outside');
    this.cropExit(false);
    const pend = this.pendingSel;
    this.pendingSel = null;
    if (pend && pend.sid === sid) this.selection.set(pend.ids.filter((id) => this.element(id)));
    else this.selection.clear();
    this.viewer.selected = this.primary();
    this.tools?.update();
    this.spreads?.renderStatus();
    this.layouts?.onSpread();
    this.backgrounds?.onSpread();
    this.masks?.onSpread();
    this.redrawOverlay();
  }

  afterStep(cmd, dir) {
    const ids = dir === 'undo' ? cmd.selBefore : cmd.selAfter;
    if (cmd.sid && cmd.sid !== this.sid && this.store.doc(cmd.sid)) {
      this.pendingSel = { sid: cmd.sid, ids: ids || [] };
      this.viewer.go(cmd.sid);
    } else {
      this.selection.set((ids || []).filter((id) => this.element(id)));
      this.selectionChanged();
    }
    this.redraw();
  }

  async undo() {
    try { await this.history.undo(); } catch (e) { toast(t('Could not undo: {error}', { error: e.message || e }), 'error'); }
  }

  async redo() {
    try { await this.history.redo(); } catch (e) { toast(t('Could not redo: {error}', { error: e.message || e }), 'error'); }
  }

  /** A short hint, at most once every 4 s per text. */
  hint(text) {
    const last = this.hintShown.get(text) || 0;
    if (Date.now() - last < 4000) return;
    this.hintShown.set(text, Date.now());
    toast(text, 'info', 4000);
  }

  // ------------------------------------------------------------------ actions

  selectAll() {
    this.selection.set(this.elements().filter((e) => !e.locked && !e.hidden && typeof e.w === 'number').map((e) => e.id));
    this.selectionChanged();
  }

  /** Tab / Shift+Tab: next / previous item in list order. */
  cycle(dir) {
    const els = this.elements().filter((e) => !e.hidden && typeof e.w === 'number');
    if (!els.length) return;
    const i = els.findIndex((e) => e.id === this.selection.primary);
    const n = els[(i + dir + els.length) % els.length] || els[0];
    this.selection.set([n.id]);
    this.selectionChanged();
  }

  deleteSelection() {
    if (!this.canEdit() || !this.selection.size) return;
    const chosen = this.selected();
    const del = chosen.filter((e) => !e.locked).map((e) => e.id);
    if (del.length < chosen.length) this.hint(t('Locked items were not deleted.'));
    if (!del.length) return;
    const set = new Set(del);
    const label = del.length > 1 ? t('Delete {n} items', { n: del.length }) : t('Delete');
    this.replaceList(label, this.elements().filter((e) => !set.has(e.id)), { selBefore: del, selAfter: [] });
    this.selection.clear();
    this.selectionChanged();
    toast(tn(del.length, 'Deleted {n} item. Press Ctrl+Z to undo.', 'Deleted {n} items. Press Ctrl+Z to undo.'));
  }

  nudge(dx, dy) {
    if (!this.canEdit()) return;
    const ids = this.selected().filter((e) => !e.locked && typeof e.w === 'number').map((e) => e.id);
    if (!ids.length) { if (this.selection.size) this.hint(t('This item is locked. Unlock it in Properties to move it.')); return; }
    const info = this.doc().info;
    this.updateElements(t('Move'), ids, (el) => reanchor(roundEl(moveBy(el, dx, dy)), info), { mergeKey: `nudge:${ids.join(',')}` });
  }

  zorder(op) {
    if (!this.canEdit() || !this.selection.size) return;
    const els = this.elements();
    const order = zOrder(els, this.selection.ids, op);
    const by = new Map(els.map((e) => [e.id, e]));
    const labels = { front: t('Bring to front'), back: t('Send to back'), forward: t('Forward'), backward: t('Backward') };
    this.replaceList(labels[op], order.map((id) => by.get(id)));
  }

  toggleLock() {
    const chosen = this.selected();
    if (!chosen.length) return;
    const lock = !chosen.every((e) => e.locked);
    this.updateElements(lock ? t('Lock') : t('Unlock'), chosen.map((e) => e.id), (el) => ({ ...el, locked: lock }));
  }

  setLocked(lock) {
    const chosen = this.selected();
    this.updateElements(lock ? t('Lock') : t('Unlock'), chosen.map((e) => e.id), (el) => (!!el.locked === lock ? el : { ...el, locked: lock }));
  }

  clipFor(els) {
    return makeClip({ pid: this.pid, sid: this.sid, info: this.doc().info, book: this.project.book, elements: els, media: mediaIndex(this.project) });
  }

  copy() {
    const els = this.selected();
    if (!els.length) return false;
    writeClip(this.clipFor(els));
    toast(els.length > 1 ? t('{n} items copied.', { n: els.length }) : t('Copied.'), 'info', 2500);
    return true;
  }

  cut() {
    if (!this.canEdit()) return;
    const els = this.selected().filter((e) => !e.locked);
    if (!els.length) { this.hint(t('Locked items were not deleted.')); return; }
    writeClip(this.clipFor(els));
    const set = new Set(els.map((e) => e.id));
    this.replaceList(els.length > 1 ? t('Cut {n} items', { n: els.length }) : t('Cut'), this.elements().filter((e) => !set.has(e.id)), { selBefore: [...set], selAfter: [] });
    this.selection.clear();
    this.selectionChanged();
  }

  async paste() {
    if (!this.canEdit()) return;
    let clip = readClip();
    if (!clip || !clip.elements?.length) { this.hint(t('There is nothing to paste. Copy an item first (Ctrl+C).')); return; }
    if (clip.pid !== this.pid) {
      const paths = [...new Set(clip.elements.flatMap(pathsOf))];
      if (paths.length) {
        const n = paths.length;
        const note = toast(tn(n, 'Copying {n} photo into this book\u2026', 'Copying {n} photos into this book\u2026'), 'info', 60000);
        let res;
        try { res = await editApi.copyFiles(this.pid, clip.pid, paths); } catch (e) {
          note.remove();
          toast(t('The items could not be pasted: {error}', { error: e.message || e }), 'error');
          return;
        }
        note.remove();
        for (const [oldP, newP] of Object.entries(res.paths || {})) {
          const m = clip.media?.[oldP];
          if (!mediaIndex(this.project).has(newP)) this.store.addMedia(m ? { ...m, path: newP, used: 0 } : { path: newP, format: 'unknown', width: 0, height: 0 });
        }
        clip = { ...clip, elements: clip.elements.map((e) => rewritePaths(e, res.paths || {})) };
        if (res.created?.some((p) => !(mediaIndex(this.project).get(p)?.width))) await this.refreshMedia();
        const miss = res.missing?.length || 0;
        if (miss) toast(tn(miss, '{n} photo was already missing in the other book. Its frame shows \u201cmissing photo\u201d here too.', '{n} photos were already missing in the other book. Their frames show \u201cmissing photo\u201d here too.'));
      }
    }
    const { elements, becameLive } = placePaste(clip, { pid: this.pid, sid: this.sid, info: this.doc().info, elements: this.elements() });
    const before = this.selection.ids.slice();
    this.replaceList(elements.length > 1 ? t('Paste {n} items', { n: elements.length }) : t('Paste'), [...this.elements(), ...elements], { selBefore: before, selAfter: elements.map((e) => e.id) });
    this.selection.set(elements.map((e) => e.id));
    this.selectionChanged();
    if (becameLive) toast(tn(becameLive, '{n} pasted item is now drawn by Pliego.', '{n} pasted items are now drawn by Pliego.'));
  }

  duplicate() {
    if (!this.canEdit() || !this.selection.size) return;
    const clip = this.clipFor(this.selected());
    const { elements } = placePaste(clip, { pid: this.pid, sid: this.sid, info: this.doc().info, elements: this.elements() }, { offset: 5 });
    this.replaceList(t('Duplicate'), [...this.elements(), ...elements], { selBefore: this.selection.ids.slice(), selAfter: elements.map((e) => e.id) });
    this.selection.set(elements.map((e) => e.id));
    this.selectionChanged();
  }

  // ------------------------------------------------------------------ new items (§11.6)

  /** The page in the middle of the view (the right page when both are equally visible; the front cover). */
  targetPage() {
    const info = this.doc().info;
    const pages = info.pages || [];
    const front = pages.find((p) => p.role === 'front-cover');
    if (front) return front;
    const sc = this.canvas.scroller;
    const [cx] = this.canvas.clientToMm(sc.clientWidth / 2, sc.clientHeight / 2);
    const fold = (info.folds || [])[0];
    if (pages.length === 2 && fold != null && Math.abs(cx - fold) < info.trim[0] * 0.05) return pages[1];
    return pageAt(info, cx);
  }

  newBase(type, x, y, w, h) {
    const id = nextId(this.elements());
    return { type, id, name: null, x, y, w, h, on: null, rotation: 0, opacity: 1, border: null, shadow: null, locked: false, hidden: false, render: 'live', baked: null, _origin: [0, 0] };
  }

  photoElement(x, y, w, h, src = null) {
    return {
      ...this.newBase('photo', x, y, w, h), src, fit: 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null,
      adjust: { ...ADJ0 }, effect: 'none', redeye: [], mask: null, mask_invert: false, overlay: null, fill: null,
    };
  }

  addPhotoFrame() {
    if (!this.canEdit()) return;
    const page = this.targetPage();
    const [px, py, pw, ph] = page.rect;
    const w = pw / 2, h = w * 3 / 4;
    const el = reanchor(roundEl(this.photoElement(px + (pw - w) / 2, py + (ph - h) / 2, w, h)), this.doc().info);
    this.replaceList(t('Add photo frame'), [...this.elements(), el], { selBefore: this.selection.ids.slice(), selAfter: [el.id] });
    this.selection.set([el.id]);
    this.selectionChanged();
  }

  async addTextBox() {
    if (!this.canEdit()) return;
    const page = this.targetPage();
    const [px, py, pw, ph] = page.rect;
    const w = pw / 2, h = 20;
    const d = this.project.book?.defaults || {};
    const st = { font: d.font || 'Arial', size: 24, color: d.color || '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
    const el0 = {
      ...this.newBase('text', px + (pw - w) / 2, py + (ph - h) / 2, w, h),
      text: [{ align: 'left', list: null, space_before: 0, space_after: 0, indent: { left: 0, right: 0, first: 0 }, style: { ...st }, runs: [{ text: t('Your text'), ...st }] }],
      valign: 'top', line_height: 'normal', padding: [0, 0, 0, 0], fill: null, overflow: 'visible',
    };
    const el = reanchor(roundEl(el0), this.doc().info);
    const prev = this.elements().slice();
    const before = this.selection.ids.slice();
    this.elements().push(el);
    // Edited in place with "Your text" selected; the box and its text are ONE undo step (docs/text-editing.md).
    await this.editText(el, { selectAll: true, prev, selBefore: before, label: t('Add text box'), placeholder: el.text });
  }

  /** A new photo frame for a picture centred on a spread point, kept inside the page under it. */
  frameFor(path, mm, offset = 0) {
    const info = this.doc().info;
    const media = mediaIndex(this.project).get(path);
    const page = pageAt(info, mm[0]);
    const [w, h] = frameSizeFor(media, page);
    // Inside the safe area (not over the fold or the trim), near the drop point, covering as little of the
    // other items as possible (review UX-9).
    const boxes = this.elements().filter((e) => !e.hidden && typeof e.w === 'number' && typeof e.h === 'number').map(rotatedBBox);
    const [x, y] = freeSpot(w, h, safeRect(page), boxes, [mm[0] + offset, mm[1] + offset]);
    return reanchor(roundEl(this.photoElement(x, y, w, h, path)), info);
  }

  /** Drop of pictures (Photos tiles or uploaded files) on the canvas at a spread point. */
  async dropPictures(paths, mm) {
    if (!this.canEdit() || !paths.length) return;
    const hit = this.interaction.hitAt(mm);
    if (hit && hit.type === 'photo') { await this.setPhoto(hit.id, paths[0]); return; }
    const prev = this.elements().slice();
    const made = [];
    // Several photos: a tidy grid in the safe area of the page they were dropped on, never a pile (review UX-9).
    const info = this.doc().info;
    const grid = paths.length > 1 ? gridPlace(paths.map((p) => { const m = mediaIndex(this.project).get(p); return m && m.width > 0 && m.height > 0 ? m.width / m.height : 4 / 3; }), safeRect(pageAt(info, mm[0]))) : null;
    for (const [i, p] of paths.entries()) {
      const base = grid ? reanchor(roundEl(this.photoElement(...grid[i], p)), info) : this.frameFor(p, mm);
      const el = { ...base, id: nextId(this.elements()) };
      this.elements().push(el);
      made.push(el.id);
    }
    this.commitLive(made.length > 1 ? t('Add {n} photos', { n: made.length }) : t('Add photo'), prev, { selBefore: this.selection.ids.slice(), selAfter: made });
    this.selection.set(made);
    this.selectionChanged();
  }

  // ------------------------------------------------------------------ photo frames (§11.5)

  async setPhoto(id, path) {
    return this.editElements(t('Replace photo'), [id], (el) => ({ ...el, src: path, ...cropReset(el) }));
  }

  /** Swap the photos of two frames; each frame keeps its place and size, the crop starts again (review UX-4). */
  async swapPhotos(idA, idB) {
    const a = this.element(idA), b = this.element(idB);
    if (!a || !b || a.type !== 'photo' || b.type !== 'photo' || (!a.src && !b.src)) return null;
    const src = new Map([[idA, b.src || null], [idB, a.src || null]]);
    return this.editElements(t('Swap photos'), [idA, idB], (el) => ({ ...el, src: src.get(el.id), ...cropReset(el) }));
  }

  async removePhoto(id) {
    return this.editElements(t('Remove photo'), [id], (el) => (el.src ? { ...el, src: null, ...cropReset(el) } : el));
  }

  enterCrop(id) {
    const el = this.element(id);
    if (!el || el.type !== 'photo' || !el.src) return;
    if (!this.canEdit()) return;
    const go = async () => {
      if (el.render === 'baked') {
        if (!(await this.confirmBaked())) return;
        this.updateElements(t('Change photo'), [id], (x) => ({ ...x, render: 'live' }));
      }
      this.interaction.cropId = id;
      this.selection.set([id]);
      this.viewer.shell.classList.add('ed-cropping');
      this.showCropHint(true);
      this.selectionChanged();
      this.redraw();
    };
    go();
  }

  cropExit(redraw = true) {
    if (!this.interaction?.cropId) return false;
    this.interaction.cropId = null;
    this.viewer.shell.classList.remove('ed-cropping');
    this.showCropHint(false);
    if (redraw) { this.renderSideSoon(); this.redraw(); }
    return true;
  }

  exitCrop() { return this.cropExit(true); }

  /** The hint bar of crop mode: how it works and how to leave it (review UX-3). */
  showCropHint(on) {
    if (!on) { this.cropHint?.remove(); this.cropHint = null; return; }
    if (this.cropHint) return;
    this.cropHint = h('div', { class: 'ed-crop-hint', role: 'status' },
      h('span', null, t('Drag to move the photo in its frame \u00b7 Scroll to zoom \u00b7 Double-click for colours and effects \u00b7 Enter or click outside when done')),
      h('button', { type: 'button', class: 'btn', title: t('Brightness, contrast, colours, effects, border and shadow (E)'), onclick: () => this.editPhoto() }, t('Edit photo\u2026')),
      h('button', { type: 'button', class: 'btn', onclick: () => this.exitCrop() }, t('Done')));
    this.viewer.shell.querySelector('.center')?.append(this.cropHint);
  }

  get cropping() { return !!this.interaction?.cropId; }

  // ------------------------------------------------------------------ photo adjustments (photo-adjustments.md)

  /**
   * The "Edit photo…" dialog for the given photo frames (default: the selected frames with a picture; in crop
   * mode the cropped frame). A baked photo asks "Change this item?" first (format §6.4). Apply is one undo step.
   */
  async editPhoto(ids = null) {
    if (!this.canEdit() || this.photoDialogOpen) return null;
    if (!ids) ids = this.cropping ? [this.interaction.cropId] : this.selected().map((e) => e.id);
    const els = ids.map((id) => this.element(id)).filter((e) => e && e.type === 'photo' && e.src);
    if (!els.length) return null;
    // Primary (the last one clicked) first: its values are the ones the dialog shows.
    const prim = this.selection.primary;
    els.sort((a, b) => (b.id === prim) - (a.id === prim));
    if (els.some((e) => e.render === 'baked') && !(await this.confirmBaked())) return null;
    this.cropExit(true);
    this.photoDialogOpen = true;
    try {
      const { openPhotoDialog } = await import('./photo-dialog.js');
      return await openPhotoDialog(this, els.map((e) => e.id));
    } finally {
      this.photoDialogOpen = false;
    }
  }

  // ------------------------------------------------------------------ text (§11.9, §11.11)

  /**
   * Edit a text box in place (docs/text-editing.md). Resolves when editing ends; the whole session is ONE undo
   * step. A new text box passes `prev`, `selBefore`, `label` and `placeholder` (the text it keeps when left empty).
   */
  async editText(el0, opts = {}) {
    if (!el0 || el0.type !== 'text') return;
    if (this.textEdit) {
      if (this.textEdit.id === el0.id) return;
      this.textEdit.end('outside');
    }
    if (!this.canEdit()) return;
    if (el0.render === 'baked' && !(await this.confirmBaked())) return;
    let el = this.element(el0.id);
    if (!el) return;
    const sid = this.sid, orig = el;
    const prev = opts.prev || this.elements().slice();
    const selBefore = opts.selBefore || this.selection.ids.slice();
    if (el.render === 'baked') el = this.store.putLive(sid, { ...el, render: 'live' });
    this.cropExit(false);
    this.selection.set([el.id]);
    this.selectionChanged();
    await new Promise((resolve) => {
      this.textEdit = new TextEditSession(this, el, { selectAll: !!opts.selectAll, onDone: (paras, how) => {
        this.textEdit = null;
        const cur = this.store.elements(sid).find((e) => e.id === el.id);
        if (cur) {
          const text = opts.placeholder && !textLength(paras) ? opts.placeholder : paras;
          // Nothing edited: the original object comes back (a baked box stays baked, nothing is saved).
          if (text === orig.text && !opts.prev) this.store.putLive(sid, orig);
          else if (text !== cur.text) this.store.putLive(sid, { ...cur, text });
        }
        const cmd = diffChange(sid, opts.label || t('Edit text'), prev, this.store.elements(sid).slice(), { selBefore, selAfter: [el.id] });
        if (cmd) { this.history.push(cmd); this.store.changed(sid, [...cmd.after.els.keys()]); } else this.redraw();
        if (sid === this.sid) this.selectionChanged();
        resolve();
        if (how === 'plain' && sid === this.sid) this.editTextPlain(this.element(el.id));
      } });
    });
  }

  /** The plain-text dialog (§11.9), kept as a fallback: the in-place toolbar's "Plain text…". */
  async editTextPlain(el0) {
    if (!el0 || el0.type !== 'text') return;
    if (!this.canEdit()) return;
    if (el0.render === 'baked' && !(await this.confirmBaked())) return;
    const typed = await openTextDialog({ text: plainText(el0.text) });
    if (typed === null) return;
    const el = this.element(el0.id);
    if (!el) return;
    const paras = mergeText(el.text, typed);
    if (paras === el.text && el.render !== 'baked') return;
    this.updateElements(t('Edit text'), [el.id], (x) => ({ ...x, text: paras, render: x.render === 'baked' ? 'live' : x.render }));
  }

  /** Every font family for the Font list: the book's first, then all fonts from the server. */
  fontFamilies() {
    if (!this.fontsP) {
      const load = async (tries = 0) => {
        try {
          const r = await editApi.fonts();
          if (r && r.ready === false && tries < 10) { await new Promise((res) => setTimeout(res, 1000)); return load(tries + 1); }
          return (r && r.families) || [];
        } catch (e) { console.warn('Font list failed', e); this.fontsP = null; return []; }
      };
      this.fontsP = load();
    }
    return this.fontsP;
  }

  /**
   * Download a missing family (Google Fonts, then Font Squirrel) into the book's fonts/ folder (docs/fonts.md), then reload the
   * project's font list and redraw with the real font. Resolves true when the font is in the book.
   */
  async fetchFont(family) {
    if (!this.canEdit()) { toast(t('This book is read-only in this window.'), 'info'); return false; }
    try {
      const r = await editApi.fetchFont(this.pid, family);
      await this.reloadProject(false);
      const fam = String(family).toLowerCase();
      await loadFaces((this.project.fonts?.faces || []).filter((f) => String(f.family).toLowerCase() === fam));
      invalidateFonts(this.project);
      this.redraw();
      this.viewer.renderSide?.();
      toast(r && r.added === 0 ? t('The font \u201c{family}\u201d is already in the book.', { family })
        : t('The font \u201c{family}\u201d was downloaded from {source} and added to the book.', { family, source: r?.source || 'Google Fonts' }), 'success');
      return true;
    } catch (e) {
      toast(e?.message || String(e), 'error', 9000);
      return false;
    }
  }

  /** Make sure the faces of a family are registered before drawing with it (§11.11). */
  async ensureFamily(family) {
    const fonts = this.project.fonts || (this.project.fonts = { faces: [], families: [] });
    const fam = String(family).toLowerCase();
    if ((fonts.faces || []).some((f) => String(f.family).toLowerCase() === fam)) return;
    try {
      const r = await editApi.familyFaces(this.pid, family);
      const faces = r.faces || [];
      const known = new Set((fonts.faces || []).map((f) => f.id));
      fonts.faces = [...(fonts.faces || []), ...faces.filter((f) => !known.has(f.id))];
      if (!(fonts.families || []).some((f) => String(f.family).toLowerCase() === fam)) {
        fonts.families = [...(fonts.families || []), { family, status: r.status || (faces.length ? 'system' : 'missing'), substitute: r.substitute || null, used_by: [] }];
      }
      await loadFaces(faces);
    } catch (e) { console.warn('Font faces failed', family, e); }
    invalidateFonts(this.project);
  }

  // ------------------------------------------------------------------ saving

  async saveNow() {
    if (!this.session?.editing) return;
    this.saver.retryNow();
    await this.saver.flush();
  }

  /** Save everything now (before Export for printing and leaving the book). Resolves true when saved. */
  async flush() {
    if (!this.saver) return true;
    if (!this.session.editing) return !this.saver.pending;
    return this.saver.flush();
  }

  showStatus(st) {
    const b = this.statusBtn;
    if (!b) return;
    let text = t('Saved'), cls = 'saved', title = t('All changes are saved in the book\u2019s folder.');
    if (st.state === 'saving') { text = t('Saving\u2026'); cls = 'saving'; title = t('Saving your changes\u2026'); }
    else if (st.state === 'failed') {
      text = t('Not saved \u2013 Retry'); cls = 'failed';
      const label = this.store.label(st.file);
      if (st.kind === 'network') {
        const secs = Math.max(1, Math.round(((st.retryAt || Date.now()) - Date.now()) / 1000));
        title = t('Pliego is not reachable. Your changes are kept in this window and Pliego tries again in {secs} s.', { secs });
      } else if (st.kind === 'auth') {
        title = t('Pliego was closed or started again. Your changes are kept in this window. Start Pliego and let it open its window: this window then saves by itself (or click here to try now).');
      } else if (st.kind === 'yaml') {
        title = t('\u201c{name}\u201d can\u2019t be saved because its file has a mistake. Your changes are kept in this window.', { name: label });
      } else {
        title = t('Pliego could not save \u201c{name}\u201d (a problem in Pliego). Your changes are kept in this window.', { name: label });
      }
    } else if (st.state === 'readonly' || st.state === 'readonly-unsaved') {
      text = t('Read-only'); cls = 'readonly';
      title = st.state === 'readonly-unsaved' ? t('This window can\u2019t save now. Your changes are kept in this window.') : t('This book can\u2019t be changed in this window.');
    }
    b.className = `save-status ${cls}`;
    b.title = title;
    b.disabled = cls !== 'failed';
    b.replaceChildren(icon(cls === 'saved' ? 'i-check' : cls === 'failed' || cls === 'readonly' ? 'i-alert' : 'i-save'), h('span', null, text));
  }

  saved(file, res) {
    for (const n of res.notes || []) {
      if (n.code === 'baked_to_live') toast(t('Pliego now draws \u201c{name}\u201d itself.', { name: n.element }));
    }
    if (file !== 'book') this.store.refreshed(file, 'saved');
    if (file === this.sid) this.redraw();
  }

  async resolveConflict(file, err) {
    const choice = await askConflict(this.store.label(file));
    if (choice === 'theirs') {
      const cur = err.extra?.current;
      if (file === 'book') await this.reloadProject(true);
      else if (cur && cur.spread) await this.reloadSpread(file, cur);
      else await this.reloadProject(true);
      this.history.clear();
      toast(t('Undo history was cleared because the book was changed outside this window.'));
    }
    return choice;
  }

  yamlError(file, err) {
    const name = file === 'book' ? 'book.yaml' : (this.store.doc(file)?.info?.file || `spreads/${file}.yaml`);
    toast(err?.extra?.line
      ? t('This double page can\u2019t be edited because its file has a mistake ({file}, line {line}).', { file: name, line: String(err.extra.line) })
      : t('This double page can\u2019t be edited because its file has a mistake ({file}).', { file: name }), 'error', 10000);
    this.tools?.update();
  }

  // ------------------------------------------------------------------ keyboard

  onKey(e) { return keyHandler(this, e); }

  // ------------------------------------------------------------------ spreads

  /** After any spread operation or project reload: navigator, select list, status, canvas geometry. */
  spreadsRefreshed() {
    this.viewer.refreshSpreads?.();
    this.spreads?.renderStatus();
    const doc = this.doc();
    if (doc?.spread) for (const el of doc.spread.elements || []) refreshOrigin(el, doc.info);
    if (this.canvas.fitMode) this.canvas.fit(); else this.canvas.layout();
    this.photos?.updateSoon();
    this.layouts?.onSpread();
    this.backgrounds?.onSpread();
    this.masks?.onSpread();
    this.tools?.update();
  }

  // ------------------------------------------------------------------ rescue (§7.4)

  async offerRescue() {
    if (!this.session.editing || this.rescueAsked) return;
    const r = this.saver.readRescue();
    if (!r) return;
    this.rescueAsked = true;
    const files = Object.keys(r.files).filter((f) => f === 'book' || this.store.doc(f));
    if (!files.length) { this.saver.dropRescue(); return; }
    const when = new Date(r.saved_at);
    const today = new Date().toDateString() === when.toDateString();
    const clock = when.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });
    const time = today ? t('today {time}', { time: clock }) : `${when.toLocaleDateString(locale())} ${clock}`;
    const names = files.map((f) => this.store.label(f)).join(', ');
    const a = await ask({
      title: t('Put your changes back?'),
      text: t('Pliego found changes to this book that were not saved ({names}, {time}). Put them back?', { names, time }),
      buttons: [{ label: t('Throw them away'), value: false }, { label: t('Put them back'), value: true, primary: true }],
      cancelValue: null,
    });
    if (a.value === false) { this.saver.dropRescue(); return; }
    if (a.value !== true) return;
    for (const f of files) {
      const doc = r.files[f].doc;
      if (f === 'book') { Object.assign(this.project.book, doc); this.store.changed('book'); continue; }
      const d = this.store.doc(f);
      d.spread = structuredClone(doc);
      for (const el of d.spread.elements || []) refreshOrigin(el, d.info);
      this.store.changed(f);
    }
    this.history.clear();
    this.redraw();
  }

  // ------------------------------------------------------------------ teardown

  destroy() {
    if (this.destroyed) return;
    this.destroyed = true;
    this.textEdit?.end('outside');
    if (globalThis.__pliegoEditor === this) delete globalThis.__pliegoEditor;
    for (const fn of this.cleanups) fn();
    this.uploader?.destroy();
    this.canvas?.setInteraction(null);
    this.tools?.el.remove();
    this.statusBtn?.remove();
    this.banner?.remove();
    this.cropHint?.remove();
    this.viewer.shell?.classList.remove('editing', 'ed-readonly', 'ed-cropping');
    for (const tm of this.navTimers.values()) clearTimeout(tm);
    if (!this.saver) return;
    // Leaving the book: save what is pending, then let go of the lock.
    const saver = this.saver, session = this.session, events = this.events, pid = this.pid;
    if (session.editing) markLeft(pid);
    const done = (async () => {
      try { if (session.editing) await saver.flush(); } catch (e) { console.warn(e); }
      if (saver.pending) saver.writeRescue();
      saver.destroy();
      events?.close();
      await session.release(false);
    })();
    leaving.set(pid, done);
    done.finally(() => { if (leaving.get(pid) === done) leaving.delete(pid); });
  }
}
