// Undo / redo (editor.md §10.4). Unlimited for the session; cleared when a file is replaced by "Use the other
// version" and when the book is closed. Interactions apply their changes live and push an already applied
// command (one step per drag, slider drag or dialog OK); `transaction(fn)` groups everything pushed inside.
// Async commands (spread operations) block undo/redo while they run; a failed async undo/redo leaves the
// stacks as they were and rethrows so the caller can say so.

const MERGE_MS = 1000;

/**
 * @typedef {object} Command
 * @property {string} label
 * @property {string[]} files
 * @property {string|null} sid
 * @property {string[]} selBefore
 * @property {string[]} selAfter
 * @property {string} [mergeKey]
 * @property {(s:any)=>void|Promise<void>} do
 * @property {(s:any)=>void|Promise<void>} undo
 * @property {(other:Command)=>boolean} [absorb] merge a following command into this one
 * @property {number} [time]
 */

/** Several commands as one step. */
export function group(label, cmds) {
  const files = [...new Set(cmds.flatMap((c) => c.files))];
  return {
    label, files, sid: cmds.find((c) => c.sid)?.sid ?? null,
    selBefore: cmds[0]?.selBefore || [], selAfter: cmds[cmds.length - 1]?.selAfter || [],
    async: cmds.some((c) => c.async),
    async do(s) { for (const c of cmds) await c.do(s); },
    async undo(s) { for (const c of cmds.slice().reverse()) await c.undo(s); },
    cmds,
  };
}

export class History {
  /**
   * @param {{store:any, onApply?:(cmd:Command, dir:'undo'|'redo')=>void, onChange?:()=>void}} opts
   */
  constructor({ store, onApply = () => {}, onChange = () => {} }) {
    this.store = store;
    this.onApply = onApply;
    this.onChange = onChange;
    /** @type {Command[]} */ this.undoStack = [];
    /** @type {Command[]} */ this.redoStack = [];
    this.busy = false;
    /** @type {Command[]|null} */ this.tx = null;
    this.txLabel = '';
  }

  get canUndo() { return !this.busy && this.undoStack.length > 0; }
  get canRedo() { return !this.busy && this.redoStack.length > 0; }
  get undoLabel() { return this.undoStack[this.undoStack.length - 1]?.label || ''; }
  get redoLabel() { return this.redoStack[this.redoStack.length - 1]?.label || ''; }

  /**
   * Record a command. With applied: false its `do` runs first (synchronously, or awaited when it is async).
   * @param {Command} cmd
   * @param {{applied?: boolean}} [opts]
   */
  push(cmd, { applied = true } = {}) {
    const record = () => {
      if (this.tx) { this.tx.push(cmd); return; }
      cmd.time = Date.now();
      const top = this.undoStack[this.undoStack.length - 1];
      if (top && cmd.mergeKey && top.mergeKey === cmd.mergeKey && cmd.time - (top.time || 0) < MERGE_MS
          && typeof top.absorb === 'function' && top.absorb(cmd)) {
        top.time = cmd.time;
      } else {
        this.undoStack.push(cmd);
      }
      this.redoStack.length = 0;
      this.onChange();
    };
    if (applied) { record(); return undefined; }
    const r = cmd.do(this.store);
    if (r && typeof r.then === 'function') return r.then(record);
    record();
    return undefined;
  }

  /** Group every command pushed while `fn` runs into one step. */
  transaction(label, fn) {
    if (this.tx) return fn();
    this.tx = [];
    this.txLabel = label;
    let res;
    try { res = fn(); } finally {
      const cmds = this.tx;
      this.tx = null;
      if (cmds.length === 1) this.push(cmds[0]);
      else if (cmds.length > 1) this.push(group(label || cmds[cmds.length - 1].label, cmds));
    }
    return res;
  }

  async undo() { return this.step('undo'); }
  async redo() { return this.step('redo'); }

  async step(dir) {
    if (this.busy) return false;
    const from = dir === 'undo' ? this.undoStack : this.redoStack;
    const to = dir === 'undo' ? this.redoStack : this.undoStack;
    const cmd = from[from.length - 1];
    if (!cmd) return false;
    this.busy = true;
    this.onChange();
    try {
      await (dir === 'undo' ? cmd.undo(this.store) : cmd.do(this.store));
      from.pop();
      cmd.time = 0; // never merge into a command that was undone and redone
      to.push(cmd);
    } finally {
      this.busy = false;
      this.onChange();
    }
    this.onApply(cmd, dir);
    return true;
  }

  /**
   * A file was replaced from disk: steps that touch it would put back old snapshots over the new content.
   * Steps depend on each other, so the whole history goes when any step touches the file (review F7).
   * Returns true when something was cleared.
   */
  forget(file) {
    const touches = (c) => (c.files || []).includes(file);
    if (!this.undoStack.some(touches) && !this.redoStack.some(touches)) return false;
    this.clear();
    return true;
  }

  clear() {
    this.undoStack.length = 0;
    this.redoStack.length = 0;
    this.onChange();
  }
}
