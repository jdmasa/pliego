// Command constructors (editor.md §10.4). Commands never draw; they put element objects in place in the
// shared spread documents (doc.spread.elements) and the DocStore notifies the views and marks files dirty.
//
// Rule used everywhere in the editor: an edit never mutates an element object, it REPLACES it with a new
// object (shallow copy + changed fields). That keeps the renderer's per-object caches (text layout) correct
// and lets diffChange() find the touched elements by object identity.

/**
 * @typedef {{order: string[], els: Map<string, any|null>}} Snapshot
 */

import { refreshOrigin } from './transform.js';

const clone = (v) => (v == null ? v : structuredClone(v));

/** Put a snapshot in place: touched elements from `snap`, the others kept by object. */
export function applySnapshot(store, sid, snap) {
  const info = store.doc(sid)?.info;
  const cur = store.elements(sid);
  const byId = new Map(cur.map((e) => [e.id, e]));
  const out = [];
  const seen = new Set();
  for (const id of snap.order) {
    if (seen.has(id)) continue;
    seen.add(id);
    if (snap.els.has(id)) {
      const e = snap.els.get(id);
      if (e) out.push(refreshOrigin(clone(e), info));
    } else if (byId.has(id)) {
      out.push(byId.get(id));
    }
  }
  // Items that appeared meanwhile (a reload from outside): keep them on top.
  for (const e of cur) if (!seen.has(e.id) && !snap.els.has(e.id)) out.push(e);
  store.setElements(sid, out, [...snap.els.keys()]);
}

/**
 * ElementsChange(sid, before, after): snapshots of only the touched elements plus the element order.
 * @param {{label:string, sid:string, before:Snapshot, after:Snapshot, selBefore?:string[], selAfter?:string[],
 *          mergeKey?:string}} o
 */
export function elementsChange(o) {
  const cmd = {
    kind: 'elements',
    label: o.label, sid: o.sid, files: [o.sid],
    selBefore: o.selBefore || [], selAfter: o.selAfter || [],
    mergeKey: o.mergeKey,
    before: o.before, after: o.after,
    do(store) { applySnapshot(store, cmd.sid, cmd.after); },
    undo(store) { applySnapshot(store, cmd.sid, cmd.before); },
    absorb(other) {
      if (other.kind !== 'elements' || other.sid !== cmd.sid) return false;
      for (const [id, el] of other.before.els) if (!cmd.before.els.has(id)) cmd.before.els.set(id, el);
      for (const [id, el] of other.after.els) cmd.after.els.set(id, el);
      cmd.after.order = other.after.order;
      cmd.selAfter = other.selAfter;
      return true;
    },
  };
  return cmd;
}

/**
 * Build an ElementsChange from the element list before and after a live edit, comparing objects by
 * identity (see the rule above). Returns null when nothing changed.
 * @param {string} sid
 * @param {string} label
 * @param {any[]} prev elements before (the array's objects as they were)
 * @param {any[]} now elements after
 * @param {{selBefore?:string[], selAfter?:string[], mergeKey?:string}} [opts]
 */
export function diffChange(sid, label, prev, now, opts = {}) {
  const pb = new Map(prev.map((e) => [e.id, e]));
  const nb = new Map(now.map((e) => [e.id, e]));
  const touched = new Set();
  for (const [id, e] of pb) if (nb.get(id) !== e) touched.add(id);
  for (const [id, e] of nb) if (pb.get(id) !== e) touched.add(id);
  const po = prev.map((e) => e.id), no = now.map((e) => e.id);
  const sameOrder = po.length === no.length && po.every((id, i) => id === no[i]);
  if (!touched.size && sameOrder) return null;
  const before = { order: po, els: new Map() };
  const after = { order: no, els: new Map() };
  for (const id of touched) {
    before.els.set(id, pb.has(id) ? clone(pb.get(id)) : null);
    after.els.set(id, nb.has(id) ? clone(nb.get(id)) : null);
  }
  return elementsChange({ label, sid, before, after, ...opts });
}

/**
 * SpreadChange(sid, beforeFields, afterFields): spread-level keys (label, background, page_numbers).
 * No UI in M3a; M3b's backgrounds and layouts use it.
 */
export function spreadChange({ label, sid, before, after, selBefore = [], selAfter = [] }) {
  const put = (store, fields) => {
    const sp = store.doc(sid)?.spread;
    if (!sp) return;
    for (const [k, v] of Object.entries(fields)) {
      if (v === undefined) delete sp[k]; else sp[k] = clone(v);
    }
    store.changed(sid, null);
  };
  return {
    kind: 'spread', label, sid, files: [sid], selBefore, selAfter,
    do(store) { put(store, after); },
    undo(store) { put(store, before); },
  };
}
