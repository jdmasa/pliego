// SVG overlay over the spread canvas (architecture §6): trim box, bleed tint, safe area, fold / spine edges,
// element outlines (hover, selection) and problem badges. Never part of the render.
// The SVG's viewBox is the spread's bleed box in mm, so it scales with the canvas; strokes use
// vector-effect: non-scaling-stroke to keep a constant on-screen width.

import { s } from '../util/dom.js';
import { elementCorners, rotatedBBox, spreadArea } from '../model/geometry.js';

/**
 * Build the overlay SVG content.
 * @param {SVGSVGElement} svg
 * @param {{info:any, doc:any, guides:boolean, hover:any, selected:any, pxPerMm:number}} st
 */
export function drawOverlay(svg, { info, doc, guides, hover, selected, pxPerMm }) {
  const area = spreadArea(info, 'bleed');
  svg.setAttribute('viewBox', area.join(' '));
  while (svg.firstChild) svg.firstChild.remove();
  const [TW, TH] = info.trim;
  const px = (n) => n / pxPerMm; // CSS px → mm

  if (guides) {
    const g = s('g', { class: 'ov-guides' });
    const [bx, by, bw, bh] = area;
    // Bleed: tint everything outside the trim box.
    g.append(s('path', {
      class: 'ov-bleed', 'fill-rule': 'evenodd',
      d: `M${bx} ${by}h${bw}v${bh}h${-bw}z M0 0v${TH}h${TW}v${-TH}z`,
    }));
    g.append(s('rect', { class: 'ov-bleed-edge', x: bx, y: by, width: bw, height: bh }));
    for (const p of info.pages || []) {
      const [x, y, w, h] = p.rect;
      const m = +p.safe || 0;
      if (m > 0 && w > 2 * m && h > 2 * m) {
        g.append(s('rect', { class: 'ov-safe', x: x + m, y: y + m, width: w - 2 * m, height: h - 2 * m }));
      }
    }
    for (const x of info.folds || []) {
      g.append(s('line', { class: 'ov-fold', x1: x, y1: by, x2: x, y2: by + bh }));
    }
    svg.append(g);
  }
  // The trim edge is always shown, faintly when guides are off.
  svg.append(s('rect', { class: guides ? 'ov-trim' : 'ov-trim faint', x: 0, y: 0, width: TW, height: TH }));

  const elements = doc?.spread?.elements || [];
  const outline = (el, cls) => {
    if (typeof el.w !== 'number' || typeof el.h !== 'number') return;
    const pts = elementCorners(el).map((p) => p.join(',')).join(' ');
    svg.append(s('polygon', { class: cls, points: pts }));
  };
  if (hover && hover !== selected) outline(hover, 'ov-hover');
  if (selected) {
    outline(selected, 'ov-selected');
    if (selected.render === 'baked' && selected.baked?.bbox) {
      const o = selected._origin || [0, 0];
      const [x, y, w, h] = selected.baked.bbox;
      svg.append(s('rect', { class: 'ov-baked', x: x + (o[0] || 0), y: y + (o[1] || 0), width: w, height: h }));
    }
  }

  // Problem badges, constant size on screen.
  const problems = doc?.problems || [];
  const byEl = new Map();
  for (const p of problems) {
    if (!p.element) continue;
    const prev = byEl.get(p.element);
    if (!prev || rank(p.level) > rank(prev.level)) byEl.set(p.element, p);
  }
  const r = px(7);
  for (const el of elements) {
    const p = byEl.get(el.id);
    if (!p || typeof el.w !== 'number') continue;
    const [x, y, w] = rotatedBBox(el);
    // Inside the corner, clear of the editor's resize handle (review UX-10), when the item is big enough.
    const inset = w > r * 8 ? r * 2.2 : r * 0.3;
    const cx = x + w - inset, cy = y + inset;
    const g = s('g', { class: `ov-badge ${p.level}` },
      s('title', null, problems.filter((q) => q.element === el.id).map((q) => q.message).join('\n')),
      s('circle', { cx, cy, r }),
      s('text', { x: cx, y: cy + r * 0.42, 'font-size': r * 1.3, 'text-anchor': 'middle' }, p.level === 'info' ? 'i' : '!'));
    svg.append(g);
  }
}

const rank = (l) => (l === 'error' ? 3 : l === 'warning' ? 2 : 1);
