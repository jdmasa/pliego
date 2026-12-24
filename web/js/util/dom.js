// Tiny DOM helpers. No framework: explicit element creation and explicit re-render calls.

import { num, locale } from '../i18n.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

/**
 * Create an element. `attrs` keys: `class`, `style` (string or object), `on<event>` (listener),
 * `dataset` (object), any other attribute (false/null/undefined = omitted, true = empty attribute).
 * Children: strings, nodes, arrays, null/false (skipped).
 * @param {string} tag
 * @param {Record<string, any>|null} [attrs]
 * @param {...any} children
 * @returns {HTMLElement}
 */
export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  applyAttrs(el, attrs);
  append(el, children);
  return el;
}

/** Same as h() but in the SVG namespace. */
export function s(tag, attrs, ...children) {
  const el = document.createElementNS(SVG_NS, tag);
  applyAttrs(el, attrs);
  append(el, children);
  return el;
}

function applyAttrs(el, attrs) {
  if (!attrs) return;
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on') && typeof v === 'function') {
      el.addEventListener(k.slice(2).toLowerCase(), v);
    } else if (k === 'style' && typeof v === 'object') {
      Object.assign(el.style, v);
    } else if (k === 'dataset') {
      Object.assign(el.dataset, v);
    } else if (k === 'class' && el instanceof SVGElement) {
      el.setAttribute('class', v);
    } else if (k === 'class') {
      el.className = v;
    } else if (v === true) {
      el.setAttribute(k, '');
    } else {
      el.setAttribute(k, String(v));
    }
  }
}

function append(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false) continue;
    if (Array.isArray(c)) append(el, c);
    else el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

/** An icon from the SVG sprite (img/icons.svg). */
export function icon(name, cls = '') {
  const svg = s('svg', { class: 'icon ' + cls, 'aria-hidden': 'true', focusable: 'false' });
  const use = document.createElementNS(SVG_NS, 'use');
  use.setAttribute('href', `/img/icons.svg#${name}`);
  svg.append(use);
  return svg;
}

/** Remove all children. */
export function clear(el) {
  while (el.firstChild) el.firstChild.remove();
  return el;
}

/** Replace all children of `el`. */
export function mount(el, ...children) {
  clear(el);
  append(el, children);
  return el;
}

/** Format a byte count. */
export function fmtBytes(n) {
  if (n == null) return '';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${num(n / 1024 / 1024, 1)} MB`;
}

/** Format a number of millimetres for display. */
export function fmtMm(v, digits = 1) {
  if (v == null || !isFinite(v)) return '–';
  return `${num(+v.toFixed(digits))} mm`;
}

/** Format an RFC 3339 timestamp ("16 Dec 2026, 10:42"). */
export function fmtDate(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d)) return iso;
  // In the interface language (ca-ES / en-GB), in the day-month-year order of Europe.
  return d.toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
}

/** True when the keyboard event comes from an editable control. */
export function isTypingTarget(t) {
  if (!t || !(t instanceof Element)) return false;
  if (t.isContentEditable) return true;
  const tag = t.tagName;
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (tag === 'INPUT') {
    const type = /** @type {HTMLInputElement} */ (t).type;
    return type !== 'range' && type !== 'checkbox' && type !== 'button';
  }
  return false;
}

/** Debounce a function. */
export function debounce(fn, ms) {
  let t = 0;
  const d = (...args) => { clearTimeout(t); t = setTimeout(() => fn(...args), ms); };
  d.cancel = () => clearTimeout(t);
  return d;
}

/** Run async tasks with limited concurrency. Returns a function that enqueues a task. */
export function queue(concurrency = 3) {
  let running = 0;
  const pending = [];
  const next = () => {
    while (running < concurrency && pending.length) {
      const { task, resolve, reject } = pending.shift();
      running++;
      Promise.resolve().then(task).then(resolve, reject).finally(() => { running--; next(); });
    }
  };
  return (task) => new Promise((resolve, reject) => { pending.push({ task, resolve, reject }); next(); });
}
