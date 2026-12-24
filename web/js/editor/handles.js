// The canvas interaction handler and the SVG handle layer (editor.md §10.6, §11.1–11.5). CanvasView calls
// down / move / up / cancel / hover / dblclick / wheel and asks for the overlay. Every gesture applies its
// change live (element objects REPLACED in the spread list, never mutated) and commits one undo step on
// release through editor.commitLive(); Esc (cancel) puts the start objects back.

import { s } from '../util/dom.js';
import { api } from '../api.js';
import { elementCorners, elementMatrix } from '../model/geometry.js';
import { cropWindow } from '../model/crop.js';
import { carryLayout } from '../render/text.js';
import {
  HANDLES, handlePoint, rotationHandlePoint, resizeBox, angleFromPointer, centre, moveBy, roundEl, reanchor,
  unionBox, deltaToLocal, panFocus, clampFocus, displayedSize, zoomPhoto,
} from './transform.js';
import { snapTargets, snapBox, snapEdges, SNAP_PX } from './snapping.js';
import { hitList, cycleHit, bandSelect } from './selection.js';
import { fmtNum } from './units.js';
import { t } from '../i18n.js';

const DRAG_PX = 3;          // a drag starts after 3 CSS px
const HANDLE_PX = 9;        // handle squares
const ROT_PX = 24;          // rotation handle distance above the top edge
const HIT_PX = 8;           // minimum hit area of small items
const CURSORS = ['nwse-resize', 'ns-resize', 'nesw-resize', 'ew-resize'];

/** Cursor for a handle direction (hx, hy) under a rotation. */
export function handleCursor(hx, hy, rotation) {
  const a = (Math.atan2(hy, hx) * 180 / Math.PI + (+rotation || 0) + 360) % 180; // 0..180
  // 0 = ew, 45 = nwse, 90 = ns, 135 = nesw
  const idx = Math.round(a / 45) % 4;
  return [CURSORS[3], CURSORS[0], CURSORS[1], CURSORS[2]][idx];
}

const isPicture = (el) => el.type === 'photo' || el.type === 'image';
const keepsAspect = (el) => el.type === 'photo' || el.type === 'image' || String(el.type).startsWith('x-');

export class Interaction {
  /** @param {any} editor */
  constructor(editor) {
    this.ed = editor;
    this.state = null;
    this.hoverId = null;
    this.guides = { gx: [], gy: [] };
    this.cropId = null;
    this.confirming = false;
  }

  // Busy also while the "Change this item?" question is open: the live, uncommitted geometry is in the
  // element list then and must not be autosaved (review F6).
  get busy() { return this.confirming || (!!this.state && this.state.kind !== 'press'); }

  px(n) { return n / this.ed.canvas.pxPerMm; }

  els() { return this.ed.elements(); }

  byId(id) { return this.els().find((e) => e.id === id) || null; }

  // ------------------------------------------------------------ hit tests

  /** Which handle of the single selection is under the point: {kind:'resize', hx, hy} | {kind:'rotate'} | null. */
  handleAt(mm) {
    const sel = this.ed.selection;
    if (sel.size !== 1 || this.cropId) return null;
    const el = this.byId(sel.primary);
    if (!el || typeof el.w !== 'number' || el.locked || !this.ed.canEdit()) return null;
    const tol = this.px(HANDLE_PX / 2 + 3);
    const [rx, ry] = rotationHandlePoint(el, this.px(ROT_PX));
    if (Math.hypot(mm[0] - rx, mm[1] - ry) <= this.px(8)) return { kind: 'rotate' };
    for (const [hx, hy] of HANDLES) {
      // Edge handles of tiny boxes overlap the corners: skip them below 3 handle sizes.
      if ((hx === 0 || hy === 0) && Math.min(el.w, el.h) < this.px(HANDLE_PX * 3)) continue;
      const [x, y] = handlePoint(el, hx, hy);
      if (Math.abs(mm[0] - x) <= tol && Math.abs(mm[1] - y) <= tol) return { kind: 'resize', hx, hy };
    }
    return null;
  }

  hitAt(mm) {
    return hitList(this.els(), mm[0], mm[1], this.px(HIT_PX))[0] || null;
  }

  // ------------------------------------------------------------ pointer protocol

  down(e, mm) {
    const ed = this.ed;
    if (!ed.doc()?.spread) return false;
    const st = { kind: 'press', start: mm, sx: e.clientX, sy: e.clientY, shift: e.shiftKey, ctrl: e.ctrlKey || e.metaKey, alt: e.altKey };

    // Crop mode: drag inside pans, a click outside ends it.
    if (this.cropId) {
      const el = this.byId(this.cropId);
      if (el && hitList([el], mm[0], mm[1], 0).length) {
        this.state = { ...st, kind: 'pan', id: el.id, el0: el, prev: this.els().slice() };
        return true;
      }
      ed.exitCrop();
    }

    const hd = this.handleAt(mm);
    if (hd) {
      const el = this.byId(ed.selection.primary);
      this.state = { ...st, kind: hd.kind, hx: hd.hx, hy: hd.hy, id: el.id, el0: el, prev: this.els().slice(), targets: this.targets([el.id]) };
      return true;
    }

    const sel = ed.selection;
    let hit = this.hitAt(mm);
    if (st.alt && hit && sel.has(hit.id) && hit.type === 'photo' && hit.src) {
      // Alt+drag inside a selected frame pans the photo; Alt+click cycles (decided on release).
      this.state = { ...st, altPhoto: hit.id, hitId: hit.id };
      return true;
    }
    if (st.alt && hit) hit = cycleHit(this.els(), mm[0], mm[1], sel.primary, this.px(HIT_PX)) || hit;

    if (hit) {
      if (st.shift || st.ctrl) {
        sel.toggle(hit.id);
        st.toggled = true;
      } else if (!sel.has(hit.id)) {
        sel.set([hit.id]);
      } else {
        sel.set(sel.ids, hit.id);
      }
      st.hitId = hit.id;
      st.hitLocked = !!hit.locked;
    } else {
      st.empty = true;
    }
    this.state = st;
    ed.selectionChanged();
    return true;
  }

  move(e, mm) {
    const st = this.state;
    if (!st) return;
    const ed = this.ed;
    if (st.kind === 'press') {
      if (Math.hypot(e.clientX - st.sx, e.clientY - st.sy) < DRAG_PX) return;
      if (st.altPhoto && ed.canEdit()) {
        const el = this.byId(st.altPhoto);
        this.state = { ...st, kind: 'pan', id: el.id, el0: el, prev: this.els().slice() };
      } else if (st.empty || st.hitLocked) {
        // Dragging on a locked item keeps it selected (so Unlock is one click away) and adds the band to it.
        const base = st.shift || st.ctrl || st.hitLocked ? ed.selection.ids.slice() : [];
        this.state = { ...st, kind: 'band', base };
        if (st.hitLocked && !st.shift && !st.ctrl) ed.hint(t('This item is locked. Unlock it in Properties to move it.'));
      } else if (!ed.canEdit()) {
        this.state = null;
        return;
      } else {
        if (st.hitId && !ed.selection.has(st.hitId)) { this.state = null; return; } // Shift-click removed it
        const ids = ed.selection.ids.filter((id) => { const el = this.byId(id); return el && !el.locked && typeof el.w === 'number'; });
        if (!ids.length) { this.state = null; return; }
        if (ids.length < ed.selection.size) ed.hint(t('Locked items were not moved.'));
        const els0 = new Map(ids.map((id) => [id, this.byId(id)]));
        this.state = { ...st, kind: 'move', ids, els0, prev: this.els().slice(), box0: unionBox([...els0.values()]), targets: this.targets(ids) };
      }
    }
    const s2 = this.state;
    if (!s2) return;
    const dx = mm[0] - s2.start[0], dy = mm[1] - s2.start[1];
    const snapping = ed.snapOn && !e.altKey;
    const thr = this.px(SNAP_PX);
    this.guides = { gx: [], gy: [] };

    if (s2.kind === 'move') {
      let ddx = dx, ddy = dy;
      if (snapping && s2.box0) {
        const b = s2.box0;
        const r = snapBox([b[0] + dx, b[1] + dy, b[2], b[3]], s2.targets, thr);
        ddx += r.dx; ddy += r.dy;
        this.guides = { gx: r.gx, gy: r.gy };
      }
      for (const [id, el0] of s2.els0) {
        const n = moveBy(el0, ddx, ddy);
        if (el0.type === 'text') carryLayout(el0, n);
        ed.store.putLive(ed.sid, n);
      }
      s2.moved = [ddx, ddy];
    } else if (s2.kind === 'resize') {
      const el0 = s2.el0;
      let keep = keepsAspect(el0);
      if (e.shiftKey) keep = !keep;
      const opts = { keepAspect: keep && s2.hx !== 0 && s2.hy !== 0, centred: e.altKey };
      let px = mm[0], py = mm[1];
      let box = resizeBox(el0, s2.hx, s2.hy, px, py, opts);
      if (snapping && !opts.centred && !((+el0.rotation || 0) % 360)) {
        const o = el0._origin || [0, 0];
        const xs = s2.hx ? [s2.hx < 0 ? box.x + (o[0] || 0) : box.x + (o[0] || 0) + box.w] : [];
        const ys = s2.hy ? [s2.hy < 0 ? box.y + (o[1] || 0) : box.y + (o[1] || 0) + box.h] : [];
        const r = snapEdges(opts.keepAspect ? xs : xs, opts.keepAspect ? [] : ys, s2.targets, thr);
        if (r.dx || r.dy) { box = resizeBox(el0, s2.hx, s2.hy, px + r.dx, py + r.dy, opts); }
        this.guides = { gx: r.gx, gy: r.gy };
      }
      let n = { ...el0, ...box };
      if (el0.type === 'photo' && el0.src) n.focus = clampFocus(n, ed.mediaFor(n));
      ed.store.putLive(ed.sid, n);
      s2.size = [box.w, box.h];
    } else if (s2.kind === 'rotate') {
      const [cx, cy] = centre(s2.el0);
      const a = angleFromPointer(cx, cy, mm[0], mm[1], e.shiftKey);
      const n = { ...s2.el0, rotation: a };
      if (s2.el0.type === 'text') carryLayout(s2.el0, n);
      ed.store.putLive(ed.sid, n);
      s2.angle = a;
      s2.at = mm;
    } else if (s2.kind === 'band') {
      s2.cur = mm;
      const ids = bandSelect(this.els(), s2.start[0], s2.start[1], mm[0], mm[1]);
      ed.selection.set([...new Set([...s2.base, ...ids])]);
    } else if (s2.kind === 'pan') {
      const [ldx, ldy] = deltaToLocal(s2.el0, dx, dy);
      const focus = panFocus(s2.el0, ed.mediaFor(s2.el0), ldx, ldy);
      ed.store.putLive(ed.sid, { ...s2.el0, focus });
      s2.panned = true;
    }
    ed.redraw();
  }

  async up(e, mm) {
    const st = this.state;
    this.state = null;
    this.guides = { gx: [], gy: [] };
    if (!st) return;
    const ed = this.ed;
    if (st.kind === 'press') {
      if (st.altPhoto) {
        const next = cycleHit(this.els(), mm[0], mm[1], ed.selection.primary, this.px(HIT_PX));
        if (next) ed.selection.set([next.id]);
      } else if (st.empty && !st.shift && !st.ctrl) {
        ed.selection.clear();
      }
      ed.selectionChanged();
      ed.redraw();
      return;
    }
    if (st.kind === 'band') { ed.selectionChanged(); ed.redraw(); return; }
    if (st.kind === 'move') {
      if (!st.moved || (!st.moved[0] && !st.moved[1])) { this.restore(st); return; }
      const info = ed.doc().info;
      for (const id of st.ids) {
        const cur = this.byId(id);
        const n = reanchor(roundEl(cur), info);
        if (cur.type === 'text') carryLayout(cur, n);
        ed.store.putLive(ed.sid, n);
      }
      ed.commitLive(st.ids.length > 1 ? t('Move {n} items', { n: st.ids.length }) : t('Move'), st.prev);
      return;
    }
    if (st.kind === 'resize' || st.kind === 'rotate') {
      const cur = this.byId(st.id);
      if (!cur || cur === st.el0) { this.restore(st); return; }
      let n = roundEl(cur);
      if (st.kind === 'rotate') n = reanchor(n, ed.doc().info);
      if (st.el0.render === 'baked') {
        this.confirming = true;
        let ok = false;
        try { ok = await ed.confirmBaked(); } finally { this.confirming = false; }
        if (!ok) { this.restore(st); return; }
        n = { ...n, render: 'live' };
      }
      ed.store.putLive(ed.sid, n);
      ed.commitLive(st.kind === 'rotate' ? t('Rotate') : t('Resize'), st.prev);
      return;
    }
    if (st.kind === 'pan') {
      if (!st.panned) { ed.redraw(); return; }
      const cur = this.byId(st.id);
      ed.store.putLive(ed.sid, roundEl(cur));
      ed.commitLive(t('Move photo in frame'), st.prev);
    }
  }

  /** Put the objects from the start of the gesture back (Esc, no movement, Cancel). */
  restore(st) {
    if (st && st.prev) {
      const arr = this.ed.elements();
      arr.splice(0, arr.length, ...st.prev);
    }
    this.ed.redraw();
  }

  cancel() {
    const st = this.state;
    this.state = null;
    this.guides = { gx: [], gy: [] };
    if (st && st.kind === 'band') this.ed.selection.set(st.base || []);
    if (st) this.restore(st);
  }

  /** Esc while dragging: cancel. Returns true when there was something to cancel. */
  escape() {
    if (this.state && this.state.kind !== 'press') { this.cancel(); return true; }
    return false;
  }

  hover(e, mm) {
    const ed = this.ed;
    if (this.cropId) {
      const el = this.byId(this.cropId);
      return el && hitList([el], mm[0], mm[1], 0).length ? 'grab' : 'default';
    }
    const hd = this.handleAt(mm);
    if (hd) {
      const el = this.byId(ed.selection.primary);
      return hd.kind === 'rotate' ? 'crosshair' : handleCursor(hd.hx, hd.hy, el.rotation);
    }
    const hit = this.hitAt(mm);
    const id = hit ? hit.id : null;
    if (id !== this.hoverId) { this.hoverId = id; ed.redrawOverlay(); }
    if (!hit) return 'default';
    return hit.locked || !ed.canEdit() ? 'pointer' : 'move';
  }

  dblclick(e, mm) {
    // First double-click on a photo: move it in its frame (crop mode); a double-click in that mode on the same
    // photo opens Edit photo… (photo-adjustments.md).
    if (this.cropId) {
      const c = this.byId(this.cropId);
      if (c && hitList([c], mm[0], mm[1], 0).length) { this.ed.editPhoto([c.id]); return; }
    }
    const hit = this.hitAt(mm);
    if (!hit) return;
    if (hit.type === 'text') this.ed.editText(hit);
    else if (hit.type === 'photo' && hit.src) this.ed.enterCrop(hit.id);
  }

  wheel(e, mm) {
    if (!this.cropId || e.ctrlKey || e.metaKey) return false;
    const el = this.byId(this.cropId);
    if (!el || !this.ed.canEdit()) return false;
    const f = Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0015));
    const z = zoomPhoto(el, this.ed.mediaFor(el), (el.zoom || 1) * f);
    this.ed.updateElements(t('Zoom photo'), [el.id], (x) => ({ ...x, ...z }), { mergeKey: `cropzoom:${el.id}` });
    return true;
  }

  targets(exclude) {
    const doc = this.ed.doc();
    return snapTargets(doc.info, this.els(), exclude);
  }

  // ------------------------------------------------------------ overlay

  overlay(svg, { pxPerMm }) {
    const ed = this.ed;
    const doc = ed.doc();
    if (!doc || !doc.spread) return;
    const px = (n) => n / pxPerMm;
    const els = this.els();
    const sel = ed.selection;
    const poly = (el, cls) => s('polygon', { class: cls, points: elementCorners(el).map((p) => p.join(',')).join(' ') });
    const g = s('g', { class: 'ed-layer' });

    // Empty photo frames: "Drop a photo here".
    for (const el of els) {
      if (el.type !== 'photo' || el.src || el.hidden || typeof el.w !== 'number') continue;
      if (el.w * pxPerMm < 90 || el.h * pxPerMm < 40) continue;
      const [cx, cy] = centre(el);
      g.append(s('text', { class: 'ed-empty-text', x: cx, y: cy + el.h * 0.22 + px(14), 'font-size': px(12), 'text-anchor': 'middle',
        transform: el.rotation ? `rotate(${el.rotation} ${cx} ${cy})` : null }, t('Drop a photo here')));
    }

    const hover = this.hoverId && !sel.has(this.hoverId) ? els.find((e) => e.id === this.hoverId) : null;
    if (hover && typeof hover.w === 'number' && !this.state) g.append(poly(hover, 'ed-hover'));

    const chosen = sel.ids.map((id) => els.find((e) => e.id === id)).filter((e) => e && typeof e.w === 'number');
    for (const el of chosen) g.append(poly(el, el.locked ? 'ed-sel locked' : 'ed-sel'));

    // Crop mode ghost: the whole picture, faintly, around the frame.
    if (this.cropId) {
      const el = els.find((e) => e.id === this.cropId);
      if (el) this.cropGhost(g, el, px);
    }

    if (chosen.length > 1) {
      const b = unionBox(chosen);
      if (b) g.append(s('rect', { class: 'ed-group', x: b[0], y: b[1], width: b[2], height: b[3] }));
    } else if (chosen.length === 1 && !this.cropId && (!this.state || this.state.kind === 'press' || this.state.kind === 'resize' || this.state.kind === 'rotate')) {
      const el = chosen[0];
      const editable = ed.canEdit() && !el.locked;
      const hs = px(HANDLE_PX);
      // Rotation handle and its stem.
      if (editable) {
        const [tx, ty] = handlePoint(el, 0, -1);
        const [rx, ry] = rotationHandlePoint(el, px(ROT_PX));
        g.append(s('line', { class: 'ed-stem', x1: tx, y1: ty, x2: rx, y2: ry }));
        g.append(s('circle', { class: 'ed-rot', cx: rx, cy: ry, r: px(5) }, s('title', null, t('Rotate (hold Shift for 15° steps)'))));
      }
      for (const [hx, hy] of HANDLES) {
        if ((hx === 0 || hy === 0) && Math.min(el.w, el.h) < px(HANDLE_PX * 3)) continue;
        const [x, y] = handlePoint(el, hx, hy);
        g.append(s('rect', { class: editable ? 'ed-handle' : 'ed-handle off', x: x - hs / 2, y: y - hs / 2, width: hs, height: hs,
          transform: el.rotation ? `rotate(${el.rotation} ${x} ${y})` : null }));
      }
      if (el.locked) {
        const c = elementCorners(el)[1];
        g.append(s('g', { class: 'ed-lock' }, s('title', null, t('Locked: unlock it in Properties to move it')),
          s('circle', { cx: c[0], cy: c[1], r: px(9) }),
          s('text', { x: c[0], y: c[1] + px(4), 'font-size': px(11), 'text-anchor': 'middle' }, '🔒')));
      }
    }

    // Smart guides.
    const [bx, by, bw, bh] = doc.info.bleed_box || [-(doc.info.bleed || 0), -(doc.info.bleed || 0), doc.info.trim[0] + 2 * (doc.info.bleed || 0), doc.info.trim[1] + 2 * (doc.info.bleed || 0)];
    for (const x of this.guides.gx) g.append(s('line', { class: 'ed-guide', x1: x, y1: by, x2: x, y2: by + bh }));
    for (const y of this.guides.gy) g.append(s('line', { class: 'ed-guide', x1: bx, y1: y, x2: bx + bw, y2: y }));

    const st = this.state;
    if (st && st.kind === 'band' && st.cur) {
      const x = Math.min(st.start[0], st.cur[0]), y = Math.min(st.start[1], st.cur[1]);
      g.append(s('rect', { class: 'ed-band', x, y, width: Math.abs(st.cur[0] - st.start[0]), height: Math.abs(st.cur[1] - st.start[1]) }));
    }
    if (st && st.kind === 'rotate' && st.at) {
      g.append(this.label(st.at[0] + px(16), st.at[1] - px(10), `${fmtNum(st.angle, 1)}°`, px));
    }
    if (st && st.kind === 'resize' && st.size) {
      const el = els.find((e) => e.id === st.id);
      if (el) { const [cx, cy] = centre(el); g.append(this.label(cx, cy, `${fmtNum(st.size[0] / 10, 2)} × ${fmtNum(st.size[1] / 10, 2)} cm`, px)); }
    }
    svg.append(g);
  }

  label(x, y, text, px) {
    const w = px(8 + text.length * 7), hgt = px(18);
    return s('g', { class: 'ed-tip' },
      s('rect', { x: x - w / 2, y: y - hgt / 2, width: w, height: hgt, rx: px(4) }),
      s('text', { x, y: y + px(4), 'font-size': px(12), 'text-anchor': 'middle' }, text));
  }

  cropGhost(g, el, px) {
    const media = this.ed.mediaFor(el);
    const d = displayedSize(el, media);
    if (!d || !(el.w > 0)) return;
    const [IW, IH] = d;
    const win = cropWindow(IW, IH, el.w, el.h, el.fit === 'contain' ? 'contain' : 'fill', el.zoom, el.focus || [0.5, 0.5]);
    const k = el.w / win.w;
    const lx = -win.x * k, ly = -win.y * k, lw = IW * k, lh = IH * k;
    const m = elementMatrix(el);
    const pts = [[lx, ly], [lx + lw, ly], [lx + lw, ly + lh], [lx, ly + lh]].map(([x, y]) => {
      const p = m.transformPoint(new DOMPoint(x, y));
      return `${p.x},${p.y}`;
    }).join(' ');
    const frame = elementCorners(el).map((p) => p.join(',')).join(' ');
    // The hidden part of the photo, dimmed, around the frame (the frame itself shows the real picture), so the
    // user sees what the crop leaves out (review UX-3). Same transforms as render/photo.js drawPicture.
    const url = this.ghostUrl(el.src);
    if (url && media.width > 0 && media.height > 0) {
      const SW = media.width, SH = media.height;
      const turn = ((+el.turn || 0) % 360 + 360) % 360;
      const tf = [`matrix(${m.a} ${m.b} ${m.c} ${m.d} ${m.e} ${m.f})`, `scale(${k})`, `translate(${-win.x} ${-win.y})`];
      const flip = el.flip || '';
      if (flip.includes('h')) tf.push(`matrix(-1 0 0 1 ${IW} 0)`);
      if (flip.includes('v')) tf.push(`matrix(1 0 0 -1 0 ${IH})`);
      if (turn === 90) tf.push(`matrix(0 1 -1 0 ${SH} 0)`);
      else if (turn === 180) tf.push(`matrix(-1 0 0 -1 ${SW} ${SH})`);
      else if (turn === 270) tf.push(`matrix(0 -1 1 0 0 ${SW})`);
      const path = (str) => `M${str.split(' ').join(' L')} Z`;
      g.append(s('clipPath', { id: 'ed-crop-clip' }, s('path', { d: `${path(pts)} ${path(frame)}`, 'clip-rule': 'evenodd' })));
      g.append(s('g', { class: 'ed-crop-hidden', 'clip-path': 'url(#ed-crop-clip)' },
        s('image', { href: url, x: 0, y: 0, width: SW, height: SH, preserveAspectRatio: 'none', transform: tf.join(' ') })));
    }
    g.append(s('polygon', { class: 'ed-crop-ghost', points: pts }));
    g.append(s('polygon', { class: 'ed-crop-frame', points: frame }));
    void px;
  }

  /** A display URL of a photo for the crop ghost; null until known (the overlay is then drawn again). */
  ghostUrl(path) {
    if (!path) return null;
    if (this.ghost?.path === path) return this.ghost.url;
    const g = { path, url: null };
    this.ghost = g;
    api.imgSrc(this.ed.pid, path, 1024).then((u) => { g.url = u; if (this.ghost === g) this.ed.redrawOverlay(); }).catch(() => {});
    return null;
  }
}

export { isPicture };
