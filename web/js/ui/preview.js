// Full-screen preview (ui-reference §5): one spread at a time, no guides, no editor placeholders, the trim
// area only (what the printed, trimmed book shows). ←/→/PageUp/PageDown/Home/End navigate, Esc or F closes.

import { h, icon } from '../util/dom.js';
import { renderSpreadToCanvas } from '../render/renderer.js';
import { t } from '../i18n.js';

export class Preview {
  /**
   * @param {{project:any, store:any, loadSpread:(sid:string)=>Promise<any>, order:string[],
   *          onNavigate:(sid:string)=>void, onClose:()=>void}} opts
   */
  constructor(opts) {
    Object.assign(this, opts);
    this.sid = null;
    this.gen = 0;
    this.canvas = h('canvas', { class: 'preview-canvas' });
    this.label = h('span', { class: 'preview-label' });
    const btn = (name, title, fn) => h('button', { type: 'button', class: 'icon-btn', title, 'aria-label': title, onclick: fn }, icon(name));
    this.bar = h('div', { class: 'preview-bar' },
      btn('i-first', t('First spread (Home)'), () => this.go(0)),
      btn('i-prev', t('Previous spread (←)'), () => this.step(-1)),
      this.label,
      btn('i-next', t('Next spread (→)'), () => this.step(1)),
      btn('i-last', t('Last spread (End)'), () => this.go(this.order.length - 1)),
      h('span', { class: 'sep' }),
      btn('i-close', t('Close preview (Esc)'), () => this.onClose()));
    this.el = h('div', { class: 'preview', role: 'dialog', 'aria-modal': 'true', 'aria-label': t('Full-screen preview'), tabindex: '-1' },
      h('div', { class: 'preview-stage' }, this.canvas), this.bar);
    this.idle = 0;
    this.el.addEventListener('pointermove', () => this.wake());
    this.ro = new ResizeObserver(() => this.draw());
    this.onFs = () => { if (!document.fullscreenElement && this.wasFs) this.onClose(); };
    document.addEventListener('fullscreenchange', this.onFs);
  }

  mount(parent) {
    parent.append(this.el);
    this.ro.observe(this.el);
    this.el.focus();
    this.wake();
    if (this.el.requestFullscreen && !document.fullscreenElement) {
      this.el.requestFullscreen().then(() => { this.wasFs = true; }, () => { /* not allowed without a gesture: stay windowed */ });
    }
  }

  wake() {
    this.bar.classList.remove('hidden');
    this.el.classList.remove('idle');
    clearTimeout(this.idle);
    this.idle = setTimeout(() => { this.bar.classList.add('hidden'); this.el.classList.add('idle'); }, 2500);
  }

  show(sid) {
    this.sid = sid;
    const info = this.project.spreads.find((s) => s.id === sid);
    this.label.textContent = info ? info.label : sid;
    this.draw();
  }

  step(d) {
    const i = this.order.indexOf(this.sid);
    this.go(Math.min(this.order.length - 1, Math.max(0, i + d)));
  }

  go(i) {
    const sid = this.order[i];
    if (sid && sid !== this.sid) this.onNavigate(sid);
  }

  async draw() {
    if (!this.sid) return;
    const gen = ++this.gen;
    const doc = await this.loadSpread(this.sid);
    if (gen !== this.gen) return;
    const [tw, th] = doc.info.trim;
    const stage = this.el;
    const vw = stage.clientWidth - 48, vh = stage.clientHeight - 48;
    if (vw <= 0 || vh <= 0) return;
    const k = Math.min(vw / tw, vh / th);
    const dpr = window.devicePixelRatio || 1;
    const off = document.createElement('canvas');
    await renderSpreadToCanvas(off, this.project, doc, this.store, { scale: k * dpr, area: 'trim', quality: 'screen', placeholders: false });
    if (gen !== this.gen) return;
    this.canvas.width = off.width;
    this.canvas.height = off.height;
    this.canvas.getContext('2d').drawImage(off, 0, 0);
    this.canvas.style.width = `${off.width / dpr}px`;
    this.canvas.style.height = `${off.height / dpr}px`;
  }

  onKey(e) {
    switch (e.key) {
      case 'ArrowLeft': case 'ArrowUp': case 'PageUp': this.step(-1); break;
      case 'ArrowRight': case 'ArrowDown': case 'PageDown': case ' ': this.step(1); break;
      case 'Home': this.go(0); break;
      case 'End': this.go(this.order.length - 1); break;
      case 'Escape': case 'f': case 'F': this.onClose(); break;
      default: return false;
    }
    this.wake();
    return true;
  }

  destroy() {
    clearTimeout(this.idle);
    this.ro.disconnect();
    document.removeEventListener('fullscreenchange', this.onFs);
    if (document.fullscreenElement === this.el) document.exitFullscreen().catch(() => {});
    this.el.remove();
  }
}
