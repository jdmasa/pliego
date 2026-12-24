// File drag highlight for the start screen (docs/start-screen.md): the "drop to import" overlay shows ONLY
// while files are being dragged over the window, and always goes away on dragleave, drop, dragend, Escape,
// window blur, or when no dragover has arrived for a while (browsers do not always send dragleave, e.g. when a
// drag is cancelled outside the window; that used to leave the highlight stuck on).
//
// DragState is the pure state machine (tested in web/test/start-test.js); watchFileDrag wires it to the DOM.

/** How long the highlight survives without a dragover event (browsers send one every ~50–350 ms). */
export const DRAG_IDLE_MS = 1000;

export class DragState {
  constructor() {
    this.active = false;
    this.depth = 0;
    this.last = 0; // time of the last enter/over
  }

  /**
   * Feed one event; returns true when `active` changed.
   * @param {'enter'|'over'|'leave'|'drop'|'end'|'escape'|'blur'|'tick'} type
   * @param {{files?: boolean, now?: number, outside?: boolean}} [o] files: the drag carries files;
   *   outside: a dragleave whose relatedTarget is null (the pointer left the window)
   */
  feed(type, o = {}) {
    const was = this.active;
    const now = o.now ?? Date.now();
    switch (type) {
      case 'enter':
        if (!o.files) break;
        this.depth++;
        this.active = true;
        this.last = now;
        break;
      case 'over':
        if (!o.files) break;
        // A dragover without a dragenter (the drag started over a child that was re-rendered) still counts.
        if (!this.active) this.depth = Math.max(this.depth, 1);
        this.active = true;
        this.last = now;
        break;
      case 'leave':
        if (!this.active) break;
        this.depth--;
        if (this.depth <= 0 || o.outside) this.reset();
        break;
      case 'tick':
        if (this.active && now - this.last > DRAG_IDLE_MS) this.reset();
        break;
      case 'drop': case 'end': case 'escape': case 'blur':
        this.reset();
        break;
      default:
        break;
    }
    return was !== this.active;
  }

  reset() {
    this.active = false;
    this.depth = 0;
  }
}

/** True when a drag event carries files. */
export function dragHasFiles(e) {
  return !!e.dataTransfer && Array.from(e.dataTransfer.types || []).includes('Files');
}

/**
 * Watch file drags over `el`. The window-level listeners (Escape, blur) remove themselves when `el` leaves the
 * document or when the returned function is called.
 * @param {HTMLElement} el
 * @param {{onChange: (active: boolean) => void, onDrop: (files: File[]) => void}} opts
 * @returns {() => void} stop watching
 */
export function watchFileDrag(el, { onChange, onDrop }) {
  const st = new DragState();
  const apply = (changed) => { if (changed) onChange(st.active); };
  let timer = 0;
  const tick = () => {
    if (!el.isConnected) { stop(); return; }
    apply(st.feed('tick'));
    if (st.active) timer = setTimeout(tick, DRAG_IDLE_MS / 2);
    else timer = 0;
  };
  const arm = () => { if (!timer) timer = setTimeout(tick, DRAG_IDLE_MS / 2); };
  const onEnter = (e) => { apply(st.feed('enter', { files: dragHasFiles(e) })); if (st.active) arm(); };
  const onOver = (e) => {
    if (!dragHasFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
    apply(st.feed('over', { files: true }));
    arm();
  };
  const onLeave = (e) => apply(st.feed('leave', { outside: e.relatedTarget === null }));
  const onDropEv = (e) => {
    const files = dragHasFiles(e) ? Array.from(e.dataTransfer.files || []) : [];
    apply(st.feed('drop'));
    if (!files.length) return;
    e.preventDefault();
    onDrop(files);
  };
  const gone = () => { if (el.isConnected) return false; stop(); return true; };
  const onEnd = () => { if (!gone()) apply(st.feed('end')); };
  const onKey = (e) => { if (gone()) return; if (e.key === 'Escape' && st.active) apply(st.feed('escape')); };
  const onBlur = () => { if (!gone()) apply(st.feed('blur')); };
  el.addEventListener('dragenter', onEnter);
  el.addEventListener('dragover', onOver);
  el.addEventListener('dragleave', onLeave);
  el.addEventListener('drop', onDropEv);
  window.addEventListener('dragend', onEnd, true);
  window.addEventListener('keydown', onKey, true);
  window.addEventListener('blur', onBlur);
  function stop() {
    clearTimeout(timer);
    timer = 0;
    el.removeEventListener('dragenter', onEnter);
    el.removeEventListener('dragover', onOver);
    el.removeEventListener('dragleave', onLeave);
    el.removeEventListener('drop', onDropEv);
    window.removeEventListener('dragend', onEnd, true);
    window.removeEventListener('keydown', onKey, true);
    window.removeEventListener('blur', onBlur);
    if (st.active) { st.reset(); onChange(false); }
  }
  return stop;
}
