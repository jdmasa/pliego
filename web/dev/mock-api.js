// Development mock of the milestone 1 API (architecture §4.1). NOT embedded in the Go binary
// (web/embed.go embeds only index.html, css, js and img).
//
// Use: serve the web/ folder with any static file server and open it with ?mock, for example
//   cd app/web && python -m http.server 8000      → http://localhost:8000/?mock
// or any equivalent (`npx serve`, a tiny Go file server…). Without ?mock the UI talks to the real server.
//
// It answers GET /api/app, /api/projects, /api/projects/{pid}, /api/projects/{pid}/spreads/{sid},
// /display/{path} and /files/{path} with NORMALIZED data (every key present, colours #rrggbbaa, rich text
// with resolved runs, Fill objects), generating the pictures on the fly with a canvas. It exercises every
// element type, `on:` anchoring with _origin, masks, shadows, baked rasters, an x- element, a hidden element,
// an empty slot, a missing file, an unlisted spread, an unreadable spread and a broken book.yaml.

import { exportRoute } from './mock-export.js';
import { editRoute } from './mock-edit.js';

const DPI = 300;
const rnd = (v) => Math.floor(v + 0.5);
const pxAt = (mm) => rnd(mm * DPI / 25.4);

// ---------------------------------------------------------------- geometry (format §3, §9.7)

function spineWidth(cover, pageCount) {
  const s = cover.spine;
  if (typeof s === 'number') return s;
  return +(s.base + s.per_page * pageCount).toFixed(3);
}

function spreadInfos(book, typeOf, pageCount) {
  const pw = book.page.width, ph = book.page.height, b = book.page.bleed, safe = book.page.safe;
  const ex = book.export;
  let page = 0;
  return (sid) => {
    const type = typeOf(sid);
    const base = { id: sid, file: `spreads/${sid}.yaml`, type, rev: hash(sid + type), error: null };
    if (type === 'cover') {
      const c = book.cover, s = spineWidth(c, pageCount), cw = c.width, ch = c.height, cb = c.bleed;
      const W = 2 * cw + s;
      return { ...base, label: 'Cover', trim: [W, ch], bleed: cb, bleed_box: [-cb, -cb, W + 2 * cb, ch + 2 * cb],
        pages: [
          { role: 'back-cover', label: 'Back cover', number: null, rect: [0, 0, cw, ch], safe: c.safe },
          { role: 'spine', label: 'Spine', number: null, rect: [cw, 0, s, ch], safe: 0 },
          { role: 'front-cover', label: 'Front cover', number: null, rect: [cw + s, 0, cw, ch], safe: c.safe },
        ],
        folds: [cw, cw + s], origins: { back: [0, 0], spine: [cw, 0], front: [cw + s, 0] },
        export_px: ex.bleed ? [pxAt(W + 2 * cb), pxAt(ch + 2 * cb)] : [pxAt(W), pxAt(ch)] };
    }
    if (type === 'endpaper-front' || type === 'endpaper-back') {
      const front = type === 'endpaper-front';
      const w = ex.single_pages === 'spread' ? 2 * pw : pw;
      return { ...base, label: front ? 'Front endpaper' : 'Back endpaper', trim: [pw, ph], bleed: b, bleed_box: [-b, -b, pw + 2 * b, ph + 2 * b],
        pages: [{ role: type, label: front ? 'Front endpaper' : 'Back endpaper', number: null, rect: [0, 0, pw, ph], safe }],
        folds: [], export_px: ex.bleed ? [pxAt(w + 2 * b), pxAt(ph + 2 * b)] : [pxAt(w), pxAt(ph)] };
    }
    const n = page + 1;
    page += 2;
    return { ...base, label: `Pages ${n}-${n + 1}`, trim: [2 * pw, ph], bleed: b, bleed_box: [-b, -b, 2 * pw + 2 * b, ph + 2 * b],
      pages: [
        { role: 'inner', label: `Page ${n}`, number: n, rect: [0, 0, pw, ph], safe },
        { role: 'inner', label: `Page ${n + 1}`, number: n + 1, rect: [pw, 0, pw, ph], safe },
      ],
      folds: [pw], export_px: ex.bleed ? [pxAt(2 * pw + 2 * b), pxAt(ph + 2 * b)] : [pxAt(2 * pw), pxAt(ph)] };
  };
}

function hash(s) {
  let h1 = 0x811c9dc5, h2 = 0x1234567;
  for (let i = 0; i < s.length; i++) { h1 = Math.imul(h1 ^ s.charCodeAt(i), 16777619); h2 = Math.imul(h2 + s.charCodeAt(i), 2654435761); }
  return ((h1 >>> 0).toString(16).padStart(8, '0') + (h2 >>> 0).toString(16).padStart(8, '0')).slice(0, 16);
}

// ---------------------------------------------------------------- normalized element builders

let LINE = 4;
const STYLE = { font: 'Arial', size: 12, color: '#000000ff', bold: false, italic: false, underline: false, strike: false, highlight: null, letter_spacing: 0 };
const ADJ0 = { brightness: 0, contrast: 0, saturation: 0, cyan_red: 0, magenta_green: 0, yellow_blue: 0, red: 0, green: 0, blue: 0 };

function base(type, id, x, y, w, h, extra = {}) {
  LINE += 7;
  return { type, id, name: null, x, y, w, h, on: null, rotation: 0, opacity: 1, border: null, shadow: null,
    locked: false, hidden: false, render: 'live', baked: null, _origin: [0, 0], _line: LINE, ...extra };
}
function photo(id, x, y, w, h, extra = {}) {
  return base('photo', id, x, y, w, h, { src: null, fit: 'fill', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null,
    adjust: { ...ADJ0, ...(extra.adjust || {}) }, effect: 'none', redeye: [], mask: null, mask_invert: false, overlay: null, fill: null,
    ...extra, adjust: { ...ADJ0, ...(extra.adjust || {}) } });
}
function image(id, x, y, w, h, extra = {}) {
  return base('image', id, x, y, w, h, { src: null, fit: 'contain', zoom: 1, focus: [0.5, 0.5], turn: 0, flip: null,
    effect: 'none', mask: null, mask_invert: false, ...extra, adjust: { ...ADJ0, ...(extra.adjust || {}) } });
}
function para(runs, opts = {}) {
  const style = { ...STYLE, ...(opts.style || {}) };
  return { align: opts.align || 'left', list: opts.list || null, space_before: opts.space_before || 0, space_after: opts.space_after || 0,
    indent: { left: 0, right: 0, first: 0, ...(opts.indent || {}) }, style,
    runs: runs.map((r) => (typeof r === 'string' ? { text: r, ...style } : { ...style, ...r })) };
}
function text(id, x, y, w, h, paragraphs, extra = {}) {
  return base('text', id, x, y, w, h, { text: paragraphs, valign: 'top', line_height: 'normal', padding: [0, 0, 0, 0],
    fill: null, overflow: 'visible', ...extra });
}
function shape(id, x, y, w, h, extra = {}) {
  return base('shape', id, x, y, w, h, { shape: 'rect', fill: { kind: 'color', color: '#000000ff' }, stroke: null, radius: 0, ...extra });
}
const col = (c) => ({ kind: 'color', color: c });
const on = (panel, info) => ({ on: panel, _origin: info.origins[panel] });

// ---------------------------------------------------------------- generated pictures

const PICS = {
  'images/party.jpg': { w: 1800, h: 1200, kind: 'photo', seed: 1, label: 'party.jpg' },
  'images/portrait.jpg': { w: 420, h: 468, kind: 'portrait', seed: 2, label: 'portrait.jpg' },
  'images/beach.jpg': { w: 1600, h: 1067, kind: 'photo', seed: 3, label: 'beach.jpg' },
  'images/city.jpg': { w: 1200, h: 1600, kind: 'photo', seed: 4, label: 'city.jpg' },
  'images/garden.jpg': { w: 2400, h: 1600, kind: 'photo', seed: 5, label: 'garden.jpg' },
  'images/scan.tif': { w: 1500, h: 1000, kind: 'photo', seed: 6, label: 'scan.tif (TIFF)', format: 'tiff', native: false },
  'images/unused.jpg': { w: 1024, h: 768, kind: 'photo', seed: 7, label: 'unused.jpg' },
  'assets/backgrounds/kraft.jpg': { w: 256, h: 256, kind: 'kraft' },
  'assets/backgrounds/paper.jpg': { w: 300, h: 300, kind: 'paper' },
  'assets/cliparts/balloons.png': { w: 500, h: 600, kind: 'balloons', alpha: true, format: 'png' },
  'assets/masks/vignette.png': { w: 600, h: 400, kind: 'vignette', format: 'png' },
  'assets/masks/heart.png': { w: 500, h: 500, kind: 'heart', alpha: true, format: 'png' },
  'import/baked/e301.png': { w: 1610, h: 120, kind: 'baked-text', alpha: true, format: 'png' },
  'import/baked/e900.png': { w: 700, h: 500, kind: 'calendar', alpha: true, format: 'png' },
};

const blobCache = new Map();

function canvasOf(w, h) {
  if (typeof OffscreenCanvas !== 'undefined') return new OffscreenCanvas(w, h);
  const c = document.createElement('canvas'); c.width = w; c.height = h; return c;
}
async function toBlob(c, type) {
  if (c.convertToBlob) return c.convertToBlob({ type, quality: 0.9 });
  return new Promise((r) => c.toBlob(r, type, 0.9));
}

function hsl(seed, k, s = 60, l = 55) { return `hsl(${(seed * 67 + k * 40) % 360} ${s}% ${l}%)`; }

function paint(ctx, spec) {
  const { w, h } = spec;
  switch (spec.kind) {
    case 'photo': case 'portrait': {
      const g = ctx.createLinearGradient(0, 0, 0, h);
      g.addColorStop(0, hsl(spec.seed, 0, 70, 72)); g.addColorStop(0.6, hsl(spec.seed, 1, 55, 85)); g.addColorStop(1, hsl(spec.seed, 3, 45, 40));
      ctx.fillStyle = g; ctx.fillRect(0, 0, w, h);
      ctx.fillStyle = 'rgba(255, 220, 120, 0.9)';
      ctx.beginPath(); ctx.arc(w * 0.75, h * 0.25, Math.min(w, h) * 0.1, 0, Math.PI * 2); ctx.fill();
      for (let i = 0; i < 3; i++) {
        ctx.fillStyle = hsl(spec.seed, 4 + i, 40, 30 + i * 8);
        ctx.beginPath(); ctx.moveTo(0, h);
        for (let x = 0; x <= w; x += w / 24) ctx.lineTo(x, h * (0.62 + 0.1 * i) - Math.sin(x / w * Math.PI * (2 + i) + spec.seed) * h * 0.06);
        ctx.lineTo(w, h); ctx.fill();
      }
      if (spec.kind === 'portrait') {
        ctx.fillStyle = '#f2b28c'; ctx.beginPath(); ctx.ellipse(w / 2, h * 0.42, w * 0.18, h * 0.2, 0, 0, Math.PI * 2); ctx.fill();
        ctx.fillStyle = '#e8562a'; ctx.beginPath(); ctx.ellipse(w / 2, h * 0.95, w * 0.42, h * 0.32, 0, 0, Math.PI * 2); ctx.fill();
        ctx.strokeStyle = '#222'; ctx.lineWidth = 3; ctx.beginPath(); ctx.arc(w * 0.44, h * 0.4, 12, 0, 7); ctx.arc(w * 0.56, h * 0.4, 12, 0, 7); ctx.stroke();
      }
      // Grid and corner markers make crop / turn / flip visible.
      ctx.strokeStyle = 'rgba(255,255,255,0.35)'; ctx.lineWidth = Math.max(1, w / 600);
      for (let i = 1; i < 4; i++) { ctx.beginPath(); ctx.moveTo(w * i / 4, 0); ctx.lineTo(w * i / 4, h); ctx.moveTo(0, h * i / 4); ctx.lineTo(w, h * i / 4); ctx.stroke(); }
      const m = Math.min(w, h) * 0.08;
      ctx.fillStyle = '#d0312d'; ctx.fillRect(0, 0, m, m);
      ctx.fillStyle = '#1f6fd0'; ctx.fillRect(w - m, h - m, m, m);
      ctx.fillStyle = 'rgba(0,0,0,0.55)'; ctx.font = `600 ${Math.round(Math.min(w, h) / 14)}px sans-serif`;
      ctx.fillText(`${spec.label}  ${w}×${h}`, m * 1.3, m * 0.9);
      break;
    }
    case 'kraft': {
      ctx.fillStyle = '#c8a273'; ctx.fillRect(0, 0, w, h);
      let s = 7;
      for (let i = 0; i < 1800; i++) {
        s = (s * 16807) % 2147483647;
        const x = s % w; s = (s * 16807) % 2147483647; const y = s % h;
        ctx.fillStyle = i % 2 ? 'rgba(90,60,30,0.18)' : 'rgba(255,240,210,0.16)';
        ctx.fillRect(x, y, 2 + (i % 5), 1);
      }
      break;
    }
    case 'paper': {
      ctx.fillStyle = '#f6efe2'; ctx.fillRect(0, 0, w, h);
      ctx.strokeStyle = 'rgba(180,150,110,0.25)';
      for (let y = 10; y < h; y += 20) { ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y + 3); ctx.stroke(); }
      break;
    }
    case 'balloons': {
      const cs = ['#e74c3c', '#f1c40f', '#3498db'];
      cs.forEach((c, i) => {
        const cx = w * (0.3 + 0.2 * i), cy = h * (0.3 + 0.08 * (i % 2));
        ctx.strokeStyle = '#555'; ctx.lineWidth = 3; ctx.beginPath(); ctx.moveTo(cx, cy + 110); ctx.quadraticCurveTo(cx - 20, h * 0.75, w / 2, h * 0.95); ctx.stroke();
        ctx.fillStyle = c; ctx.beginPath(); ctx.ellipse(cx, cy, 85, 110, 0, 0, Math.PI * 2); ctx.fill();
        ctx.fillStyle = 'rgba(255,255,255,0.45)'; ctx.beginPath(); ctx.ellipse(cx - 30, cy - 40, 18, 30, -0.4, 0, Math.PI * 2); ctx.fill();
      });
      break;
    }
    case 'vignette': {
      ctx.fillStyle = '#000'; ctx.fillRect(0, 0, w, h);
      ctx.save(); ctx.translate(w / 2, h / 2); ctx.scale(w / 2, h / 2);
      const g = ctx.createRadialGradient(0, 0, 0.55, 0, 0, 1);
      g.addColorStop(0, '#fff'); g.addColorStop(1, '#000');
      ctx.fillStyle = g; ctx.fillRect(-1, -1, 2, 2); ctx.restore();
      break;
    }
    case 'heart': {
      ctx.fillStyle = '#000';
      ctx.beginPath(); ctx.moveTo(w / 2, h * 0.9);
      ctx.bezierCurveTo(-w * 0.1, h * 0.5, w * 0.15, -h * 0.05, w / 2, h * 0.28);
      ctx.bezierCurveTo(w * 0.85, -h * 0.05, w * 1.1, h * 0.5, w / 2, h * 0.9); ctx.fill();
      break;
    }
    case 'baked-text': {
      ctx.fillStyle = '#7a3b12'; ctx.font = `italic 700 ${Math.round(h * 0.6)}px Georgia, serif`;
      ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
      ctx.fillText("For everyone who came along", w / 2, h / 2);
      break;
    }
    case 'calendar': {
      ctx.fillStyle = 'rgba(255,255,255,0.92)'; ctx.fillRect(0, 0, w, h);
      ctx.strokeStyle = '#999'; ctx.strokeRect(1, 1, w - 2, h - 2);
      ctx.fillStyle = '#c0392b'; ctx.fillRect(0, 0, w, 80);
      ctx.fillStyle = '#fff'; ctx.font = 'bold 44px sans-serif'; ctx.fillText('DESEMBRE 2026', 24, 56);
      ctx.fillStyle = '#333'; ctx.font = '28px sans-serif';
      for (let d = 1; d <= 31; d++) { const i = d + 1; ctx.fillText(String(d), 30 + (i % 7) * 95, 140 + Math.floor(i / 7) * 70); }
      break;
    }
    default:
      ctx.fillStyle = '#ccc'; ctx.fillRect(0, 0, w, h);
  }
}

async function pictureBlob(path) {
  let p = blobCache.get(path);
  if (!p) {
    const spec = PICS[path];
    if (!spec) return null;
    const c = canvasOf(spec.w, spec.h);
    paint(c.getContext('2d'), spec);
    p = toBlob(c, spec.alpha || spec.kind === 'vignette' || spec.format === 'png' || spec.format === 'tiff' ? 'image/png' : 'image/jpeg');
    blobCache.set(path, p);
  }
  return p;
}

// ---------------------------------------------------------------- projects

function makeSample() {
  const book = {
    pliego: '1.0', requires: [], title: "Summer holidays (sample)", language: 'ca',
    product: { name: 'Fotolibro Plus 20x15, Tapa acolchada', page_count: { min: 20, max: 60, step: 20 } },
    page: { width: 201, height: 147, bleed: 3, safe: 10 },
    cover: { layout: 'wrap', width: 210, height: 153, bleed: 6, safe: 10, spine: { base: 7, per_page: 0.2 } },
    endpapers: { front: true, back: true },
    spreads: ['cover', 'endpaper-front', 's01', 's02', 's03', 's04', 's05', 'endpaper-back'],
    page_numbers: { style: 'arabic', format: '%1', position: 'bottom-outside', offset: 6, first: 1, font: 'Arial', size: 9, color: '#555555ff' },
    defaults: { font: 'Arial', size: 12, color: '#000000ff', background: '#ffffffff' },
    export: { format: 'tiff', dpi: 300, bleed: true, single_pages: 'spread', jpeg_quality: 100 },
    'x-pha': { product_id: 38, cover_id: 7, source_sha256: '3f9a0c00mock' },
  };
  const pageCount = 2 * book.spreads.filter((s) => /^s\d/.test(s)).length;
  const typeOf = (sid) => (sid === 'cover' ? 'cover' : sid.startsWith('endpaper-') ? sid : 'pages');
  const mk = spreadInfos(book, typeOf, pageCount);
  const ids = [...book.spreads, 's99'];
  const infos = new Map(ids.map((id) => [id, mk(id)]));
  const spine = spineWidth(book.cover, pageCount);
  const cv = infos.get('cover');
  infos.get('s05').error = { code: 'yaml_error', message: 'mapping values are not allowed in this context', line: 12, column: 9 };
  infos.get('s99').label = 'Unlisted (s99)';

  const spreads = {};
  LINE = 4;
  spreads.cover = {
    type: 'cover', label: null,
    background: { mode: 'split', back: col('#f4e9d8ff'), spine: col('#c0392bff'),
      front: { kind: 'image', image: 'assets/backgrounds/paper.jpg', fit: 'tile', tile: 30, zoom: 1, focus: [0.5, 0.5] } },
    page_numbers: { left: true, right: true },
    elements: [
      photo('e1', 20, 15, 170, 95, { ...on('front', cv), src: 'images/party.jpg', zoom: 1.12, focus: [0.46, 0.4],
        adjust: { brightness: 6, saturation: -10 }, border: { width: 1.5, color: '#ffffffff' }, shadow: { x: 1, y: 1.5, blur: 2.5, color: '#00000066' } }),
      text('e172', 9, 115, 191, 30, [
        para([], { style: { font: 'Arial', size: 8 } }),
        para([{ text: "SUMMER HOLIDAYS", font: 'Georgia', size: 36, bold: true, color: '#7a2318ff' }], { align: 'center', style: { font: 'Georgia', size: 36, bold: true } }),
      ], { ...on('front', cv), baked: { file: 'import/baked/e172.png', bbox: [9, 115, 191, 30] }, 'x-pha': { id: 172, class: 'RTFBox', v: 13 } }),
      text('e8', -54.5 + spine / 2 - 5.5, 72, 120, 9, [para([{ text: "SUMMER HOLIDAYS", font: 'Georgia', size: 16, color: '#ffffffff' }], { align: 'center', style: { font: 'Georgia', size: 16, color: '#ffffffff' } })],
        { ...on('spine', cv), name: 'Spine title', rotation: -90, valign: 'middle', padding: [0.5, 0.5, 0.5, 0.5], locked: true }),
      text('e9', 20, 120, 170, 16, [para(['Made with Pliego · ', { text: 'an open photobook editor', italic: true }], { align: 'center', style: { size: 10, color: '#6b5a44ff' } })],
        { ...on('back', cv) }),
      image('e10', 150, 20, 45, 54, { ...on('back', cv), src: 'assets/cliparts/balloons.png', rotation: -8 }),
    ],
    'x-pha': { id: 5, class: 'Sheet', v: 14 },
  };
  spreads['endpaper-front'] = {
    type: 'endpaper-front', label: null, background: { mode: 'whole', fill: col('#f4e9d8ff') }, page_numbers: { left: true, right: true },
    elements: [
      photo('e2', 40, 25, 121, 87),
      text('e301', 20, 120, 161, 12, [para(["For everyone who came along"], { align: 'center', style: { font: 'Nexa Heavy', size: 14 } })],
        { render: 'baked', baked: { file: 'import/baked/e301.png', bbox: [20, 120, 161, 12] }, 'x-pha': { id: 301, class: 'RTFBox', v: 13 } }),
    ],
  };
  spreads.s01 = {
    type: 'pages', label: null,
    background: { mode: 'split', left: col('#ffffffff'), right: { kind: 'image', image: 'assets/backgrounds/kraft.jpg', fit: 'tile', tile: 40, zoom: 1, focus: [0.5, 0.5] } },
    page_numbers: { left: true, right: true },
    elements: [
      shape('e3', 201, 117, 204, 33, { fill: { kind: 'gradient', stops: [[0, '#ffffff00'], [1, '#f3c08aff']], angle: 180, radial: false } }),
      photo('e176', 15.4, 15.3, 152.8, 114.6, { src: 'images/portrait.jpg', adjust: { brightness: 10 },
        baked: { file: 'import/baked/e176.png', bbox: [15.4, 15.3, 152.8, 114.6] }, 'x-pha': { id: 176, class: 'FrameBox', v: 13 } }),
      text('e428', 227.1, 30.7, 154.8, 60, [para(["A L'BOOKA LI AGRADA..."], { style: { font: 'Georgia', size: 40, bold: true } })],
        { padding: [6, 6, 6, 6], 'x-pha': { id: 428, class: 'RTFBox', v: 13 } }),
      image('e4', 330, 85, 55, 45, { name: 'Balloons', src: 'assets/cliparts/balloons.png', rotation: 8, opacity: 0.9,
        shadow: { x: 0.8, y: 0.8, blur: 1.5, color: '#00000040' } }),
    ],
    'x-pha': { id: 17, class: 'Sheet', v: 14 },
  };
  spreads.s02 = {
    type: 'pages', label: 'Summer', background: { mode: 'whole', fill: col('#fbfaf7ff') }, page_numbers: { left: true, right: false },
    elements: [
      photo('e20', 18, 20, 110, 75, { src: 'images/beach.jpg', rotation: 5, border: { width: 2.5, color: '#ffffffff' },
        shadow: { x: 1.2, y: 1.6, blur: 3, color: '#00000059' } }),
      photo('e21', 70, 75, 90, 60, { src: 'images/garden.jpg', rotation: -10, mask: 'assets/masks/vignette.png', zoom: 1.4, focus: [0.3, 0.6] }),
      photo('e22', 222, 18, 70, 60, { src: 'images/city.jpg', turn: 90, flip: 'h' }),
      photo('e23', 300, 18, 80, 60, { src: 'images/beach.jpg', effect: 'sepia', mask: 'assets/masks/heart.png' }),
      text('e24', 222, 86, 160, 52, [
        para([{ text: 'Summer ', bold: true, size: 16 }, { text: 'at the beach', italic: true, size: 16, color: '#c0392bff' }], { style: { size: 16 }, space_after: 3 }),
        para(['Rich text: ', { text: 'bold', bold: true }, ', ', { text: 'italic', italic: true }, ', ', { text: 'underline', underline: true }, ', ',
          { text: 'strike', strike: true }, ', ', { text: 'highlight', highlight: '#fff176ff' }, ' and a long sentence that wraps across several lines to check greedy breaking and justification.'],
          { align: 'justify', style: { size: 10 } }),
        para(['A bulleted item'], { list: 'bullet', indent: { left: 6 }, style: { size: 10 }, space_before: 2 }),
        para(['Another bulleted item'], { list: 'bullet', indent: { left: 6 }, style: { size: 10 } }),
      ]),
    ],
  };
  spreads.s03 = {
    type: 'pages', label: null, background: { mode: 'whole', fill: col('#ffffffff') }, page_numbers: { left: false, right: false },
    elements: [
      photo('e452', -3, -3, 408, 153, { src: 'images/garden.jpg', locked: true, adjust: { contrast: 15, saturation: 20 } }),
      text('e30', 240, 95, 140, 30, [para([{ text: 'Al jardí', size: 26, bold: true }], { align: 'center', style: { size: 26, color: '#ffffffff' } })],
        { fill: '#00000080', valign: 'middle', padding: [3, 4, 3, 4], opacity: 0.95 }),
      shape('e31', 30, 30, 60, 60, { shape: 'ellipse', fill: { kind: 'gradient', stops: [[0, '#ffffffcc'], [1, '#ffffff00']], angle: 180, radial: true },
        stroke: { width: 1.5, color: '#ffffffff' } }),
      base('x-pha-calendar', 'e900', 120, 20, 70, 50, { baked: { file: 'import/baked/e900.png', bbox: [120, 20, 70, 50] }, render: 'baked',
        'x-pha': { id: 900, class: 'CalendarBox', v: 3 } }),
      photo('e32', 300, 20, 60, 40, { src: 'images/beach.jpg', hidden: true }),
    ],
  };
  spreads.s04 = {
    type: 'pages', label: null,
    background: { mode: 'split', left: { kind: 'gradient', stops: [[0, '#eef3faff'], [1, '#c9d8eeff']], angle: 135, radial: false }, right: col('#ffffffff') },
    page_numbers: { left: true, right: true },
    elements: [
      photo('e40', 20, 20, 160, 70, { src: 'images/city.jpg', fit: 'contain', fill: '#2d3436ff' }),
      photo('e41', 20, 96, 76, 40, { src: 'images/beach.jpg', effect: 'bw' }),
      photo('e42', 104, 96, 76, 40, { src: 'images/beach.jpg', effect: 'negative' }),
      photo('e43', 221, 20, 80, 55, { src: 'images/missing.jpg' }),
      photo('e44', 310, 20, 75, 55, { src: 'images/scan.tif', adjust: { cyan_red: 40, yellow_blue: -30 } }),
      text('e45', 221, 85, 164, 22, [para([{ text: 'LETTER SPACING', letter_spacing: 4, size: 14, color: '#2b5fd9ff' }], { align: 'center' })], { valign: 'middle', border: { width: 0.5, color: '#2b5fd9ff' } }),
      text('e46', 221, 112, 164, 20, [para(['This box clips its overflow. ' + 'Lorem ipsum dolor sit amet, consectetur adipiscing elit. '.repeat(4)], { style: { size: 9 } })],
        { overflow: 'clip', fill: '#f4f4f4ff', padding: [2, 2, 2, 2] }),
    ],
  };
  spreads['endpaper-back'] = {
    type: 'endpaper-back', label: null, background: { mode: 'whole', fill: { kind: 'gradient', stops: [[0, '#fdf6e3ff'], [1, '#e0c9a6ff']], angle: 180, radial: true } },
    page_numbers: { left: true, right: true }, elements: [
      text('e50', 30, 60, 141, 20, [para([{ text: 'Fi', font: 'Georgia', size: 28, italic: true, color: '#7a3b12ff' }], { align: 'center' })], { valign: 'middle' }),
    ],
  };
  spreads.s99 = { type: 'pages', label: null, background: { mode: 'whole', fill: col('#ffffffff') }, page_numbers: { left: true, right: true },
    elements: [text('e60', 20, 60, 160, 20, [para(['This spread file is not listed in book.yaml.'], { align: 'center' })])] };

  const used = {};
  for (const sp of Object.values(spreads)) for (const el of sp.elements) for (const k of ['src', 'mask']) if (el[k]) used[el[k]] = (used[el[k]] || 0) + 1;
  const media = Object.entries(PICS).map(([path, s]) => ({
    path, format: s.format || 'jpeg', width: s.w, height: s.h, orientation: 1, icc: false, alpha: !!s.alpha,
    bytes: s.w * s.h / 4 | 0, modified: '2026-12-13T19:05:12Z', browser_native: s.native !== false, used: used[path] || 0,
  }));

  const problems = [
    { level: 'warning', code: 'page_count', file: 'book.yaml', line: 9, spread: null, element: null, message: `The book has ${pageCount} pages; the product allows 20–60 in steps of 20.` },
    { level: 'warning', code: 'low_resolution', file: 'spreads/s01.yaml', line: 18, spread: 's01', element: 'e176', message: 'Photo is 70 dpi at this size (300 dpi export); below 150 dpi it will look soft.' },
    { level: 'warning', code: 'missing_file', file: 'spreads/s04.yaml', line: 30, spread: 's04', element: 'e43', message: 'images/missing.jpg does not exist.' },
    { level: 'warning', code: 'missing_font', file: 'spreads/endpaper-front.yaml', line: 12, spread: 'endpaper-front', element: 'e301', message: "Font 'Nexa Heavy' not found; drawn with Go." },
    { level: 'warning', code: 'unlisted_spread', file: 'spreads/s99.yaml', line: 1, spread: 's99', element: null, message: 'spreads/s99.yaml is not listed in book.yaml; shown after the last spread.' },
    { level: 'error', code: 'yaml_error', file: 'spreads/s05.yaml', line: 12, spread: 's05', element: null, message: 'mapping values are not allowed in this context' },
    { level: 'warning', code: 'baked_missing', file: 'spreads/cover.yaml', line: 20, spread: 'cover', element: 'e172', message: 'import/baked/e172.png is missing (kept for comparison only).' },
    { level: 'info', code: 'unused_image', file: 'images/unused.jpg', line: null, spread: null, element: null, message: 'images/unused.jpg is not used by any spread.' },
  ];

  const project = {
    id: 'sample-20x15', rev: hash('book'), book,
    geometry: { page_count: pageCount, spine },
    spreads: ids.map((id) => infos.get(id)),
    media,
    fonts: {
      faces: [],
      families: [
        { family: 'Arial', status: 'system', used_by: ['cover/e172', 's02/e24'] },
        { family: 'Georgia', status: 'system', used_by: ['cover/e172', 'cover/e8', 's01/e428'] },
        { family: 'Nexa Heavy', status: 'missing', substitute: 'Go', used_by: ['endpaper-front/e301'] },
      ],
    },
    problems,
  };
  return { project, spreads, infos };
}

function makeProBook() {
  const book = {
    pliego: '1.0', requires: [], title: 'BookB 2024', language: 'ca',
    product: { name: 'ProBook 20x20', page_count: { min: 20, max: 100, step: 2 } },
    page: { width: 200, height: 200, bleed: 3, safe: 10 }, cover: null, endpapers: { front: false, back: false },
    spreads: ['s01', 's02'], page_numbers: null,
    defaults: { font: 'Arial', size: 12, color: '#000000ff', background: '#ffffffff' },
    export: { format: 'jpeg', dpi: 300, bleed: true, single_pages: 'spread', jpeg_quality: 100 },
  };
  const mk = spreadInfos(book, () => 'pages', 4);
  const infos = new Map(book.spreads.map((id) => [id, mk(id)]));
  LINE = 4;
  const spreads = {
    s01: { type: 'pages', label: null, background: { mode: 'whole', fill: col('#1e272eff') }, page_numbers: { left: true, right: true },
      elements: [
        photo('p1', -3, -3, 206, 206, { src: 'images/city.jpg' }),
        photo('p2', 215, 15, 170, 120, { src: 'images/party.jpg', border: { width: 3, color: '#ffffffff' } }),
        text('p3', 215, 145, 170, 40, [para([{ text: 'BookB 2024', size: 30, bold: true, color: '#ffffffff' }], { align: 'right' })], { valign: 'bottom' }),
      ] },
    s02: { type: 'pages', label: null, background: { mode: 'whole', fill: col('#ffffffff') }, page_numbers: { left: true, right: true },
      elements: [
        photo('p4', 15, 15, 85, 85, { src: 'images/beach.jpg' }), photo('p5', 100, 15, 85, 85, { src: 'images/garden.jpg' }),
        photo('p6', 15, 100, 85, 85, { src: 'images/party.jpg' }), photo('p7', 100, 100, 85, 85),
        photo('p8', 215, 15, 170, 170, { src: 'images/garden.jpg', mask: 'assets/masks/heart.png' }),
      ] },
  };
  const media = Object.entries(PICS).filter(([p]) => p.startsWith('images/') || p.startsWith('assets/masks')).map(([path, s]) => ({
    path, format: s.format || 'jpeg', width: s.w, height: s.h, orientation: 1, icc: false, alpha: !!s.alpha,
    bytes: s.w * s.h / 4 | 0, modified: '2026-11-02T10:00:00Z', browser_native: s.native !== false, used: 1,
  }));
  const project = { id: 'bookb-2024', rev: hash('probook'), book, geometry: { page_count: 4, spine: null },
    spreads: book.spreads.map((id) => infos.get(id)), media,
    fonts: { faces: [], families: [{ family: 'Arial', status: 'system', used_by: ['s01/p3'] }] },
    problems: [{ level: 'warning', code: 'page_count', file: 'book.yaml', line: 6, spread: null, element: null, message: 'The book has 4 pages; the product allows 20–100.' }] };
  return { project, spreads, infos };
}

let DB = null;
function db() {
  if (!DB) {
    const a = makeSample(), b = makeProBook();
    DB = { [a.project.id]: a, [b.project.id]: b };
  }
  return DB;
}

// ---------------------------------------------------------------- routing

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json; charset=utf-8', ETag: `"${hash(JSON.stringify(body).slice(0, 2000))}"` } });
const err = (status, code, message, extra = {}) => json({ error: { code, message, ...extra } }, status);
const delay = (ms) => new Promise((r) => setTimeout(r, ms));

/**
 * fetch() replacement used by js/api.js when the page URL has ?mock.
 * @param {string} input
 * @param {RequestInit} [init]
 */
export async function mockFetch(input, init) {
  const url = new URL(input, location.href);
  const path = url.pathname;
  await delay(40 + Math.random() * 80);
  const APP = { name: 'pliego', version: '0.1.0', format: '1.0', mode: 'desktop', read_only: false, edit: { max_image_upload: 209715200, autosave_ms: 2000, max_spreads: 250 }, projects_root: '<workspace>\\projects (mock)',
    export: { open_folder: true, max_render_px: 100000000, max_band_bytes: 67108864 } };
  if (path === '/api/app') return json(APP);
  // Print export (export.md §9): web/dev/mock-export.js
  // Editing (editor.md §3): web/dev/mock-edit.js
  const ed = await editRoute(url, init);
  if (ed) return ed;
  const ex = await exportRoute(url, init, db(), APP);
  if (ex) return ex;
  if (path === '/api/projects') {
    const list = Object.values(db()).map(({ project: p }) => ({
      id: p.id, title: p.book.title, product: p.book.product.name, page: { width: p.book.page.width, height: p.book.page.height },
      page_count: p.geometry.page_count, spread_count: p.spreads.length, cover: !!p.book.cover, modified: '2026-12-13T19:05:12Z',
      problems: { errors: p.problems.filter((x) => x.level === 'error').length, warnings: p.problems.filter((x) => x.level === 'warning').length }, error: null,
    }));
    list.push({ id: 'broken-book', title: null, product: null, page: null, page_count: null, spread_count: null, cover: null, modified: null, problems: null,
      error: { code: 'yaml_error', message: 'did not find expected key', file: 'book.yaml', line: 7, column: 3 } });
    list.sort((x, y) => String(x.title ?? x.id).localeCompare(String(y.title ?? y.id), undefined, { sensitivity: 'base' }));
    return json({ projects: list });
  }
  let m = path.match(/^\/api\/projects\/([^/]+)(?:\/(.*))?$/);
  if (!m) return err(404, 'not_found', `no route ${path}`);
  const pid = decodeURIComponent(m[1]);
  const rest = m[2] || '';
  if (pid === 'broken-book') return err(422, 'yaml_error', 'did not find expected key', { file: 'book.yaml', line: 7, column: 3 });
  const entry = db()[pid];
  if (!entry) return err(404, 'not_found', `project '${pid}' not found`);
  if (!rest) return json(entry.project);
  if ((m = rest.match(/^spreads\/([A-Za-z0-9_-]{1,40})$/))) {
    const sid = m[1];
    const info = entry.infos.get(sid);
    if (!info) return err(404, 'not_found', `spread '${sid}' not found`);
    if (info.error) return err(422, 'yaml_error', info.error.message, { file: info.file, line: info.error.line, column: info.error.column });
    const spread = entry.spreads[sid];
    return json({ id: sid, rev: info.rev, info, spread, problems: entry.project.problems.filter((p) => p.spread === sid) });
  }
  if ((m = rest.match(/^(display|files)\/(.+)$/))) {
    const file = m[2].split('/').map(decodeURIComponent).join('/');
    if (m[1] === 'files' && !/^(images|assets|fonts|import)\//.test(file)) return err(403, 'forbidden', 'not an allowed folder');
    const blob = await pictureBlob(file);
    if (!blob) return err(404, 'not_found', `${file} not found`);
    const spec = PICS[file];
    return new Response(blob, { status: 200, headers: { 'Content-Type': blob.type, 'X-Pliego-Display': 'derived', 'X-Pliego-Width': String(spec.w), 'X-Pliego-Height': String(spec.h) } });
  }
  if (rest.startsWith('fonts/')) return err(404, 'not_found', 'the mock has no font files');
  return err(404, 'not_found', `no route ${path}`);
}

// ---------------------------------------------------------------- hooks for web/dev/mock-edit.js (editor.md §10.8)

export { hash as mockHash, spreadInfos as mockSpreadInfos, spineWidth as mockSpine };
/** The in-memory projects (pid → {project, spreads, infos}). */
export function mockDb() { return db(); }
/** Forget every change (tests start from the built-in sample data). */
export function mockReset() { DB = null; }
/** Register an uploaded picture so display/ and files/ serve it. */
export function registerPicture(path, blob, w, h, format = 'jpeg') {
  PICS[path] = { w, h, kind: 'upload', format, label: path };
  blobCache.set(path, Promise.resolve(blob));
}
/** The generated picture spec of a path (or undefined). */
export function pictureSpec(path) { return PICS[path]; }
