// The export loop (export.md §12.4–§12.7), shared by the module worker (export-worker.js) and the
// main-thread fallback (export-runner.js). No DOM use.
//
// For every render in order: a fresh lossless ImageStore, fonts and bitmaps loaded once, then bands of
// rows rendered by renderBand() and handed to `io.rows` (which PUTs them, or relays them to the page in
// mock mode), then `io.done(n)`; the store is disposed before the next render. Finally `io.finish()`.

import { ImageStore } from '../render/images.js';
import { renderBand, prepareRender, bandHeight, BandCanvas, exportProject, OVERLAP } from './band-render.js';
import { loadPlanFonts } from './preflight-browser.js';

export class Canceled extends Error {
  constructor() { super('canceled'); this.name = 'Canceled'; }
}

/**
 * Check the plan's outputs before anything is rendered: every output must be a full-height column range
 * inside its render, and a cover cut into pieces must tile it (the pieces side by side = the render,
 * except the hinge columns the "panels without hinges" option drops). Returns a list of problems.
 * @param {any} plan
 * @returns {string[]}
 */
export function validatePlan(plan) {
  const out = [];
  for (const r of plan?.renders || []) {
    const [W, H] = r.px || [];
    if (!(W >= 1 && H >= 1)) { out.push(`render ${r.n}: bad size`); continue; }
    if (!Array.isArray(r.area) || r.area.length !== 4 || !(r.area[2] > 0 && r.area[3] > 0)) out.push(`render ${r.n}: bad area`);
    const outs = r.outputs || [];
    if (!outs.length) out.push(`render ${r.n}: no output`);
    for (const o of outs) {
      const [x, y, w, h] = o.rect || [];
      if (!(x >= 0 && y === 0 && w >= 1 && h === H && x + w <= W)) out.push(`${o.file}: rect ${o.rect} outside ${W}×${H}`);
    }
    if (r.kind === 'cover' && outs.length === 3) {
      const [b, s, f] = outs;
      const ends = b.rect[0] === 0 && f.rect[0] + f.rect[2] === W;
      const ordered = b.rect[0] + b.rect[2] <= s.rect[0] && s.rect[0] + s.rect[2] <= f.rect[0];
      if (!ends || !ordered) out.push(`${r.label}: cover pieces do not line up`);
    }
  }
  return out;
}

/** True when a cover's three pieces join exactly into the whole render (hinges kept). */
export function piecesStitch(render) {
  const o = render.outputs || [];
  if (o.length !== 3) return false;
  return o[0].rect[0] === 0 && o[0].rect[0] + o[0].rect[2] === o[1].rect[0] && o[1].rect[0] + o[1].rect[2] === o[2].rect[0]
    && o[2].rect[0] + o[2].rect[2] === render.px[0];
}

/**
 * Render and send every render of a plan.
 * @param {{project:any, plan:any, io:{rows:(n:number,y:number,h:number,data:ArrayBuffer)=>Promise<any>,
 *   done:(n:number)=>Promise<any>, finish:()=>Promise<any>}, onProgress?:(p:any)=>void,
 *   onRenderDone?:(r:any)=>void, isCanceled?:()=>boolean, yieldBetweenBands?:boolean, lossless?:boolean,
 *   storeFactory?:(project:any)=>any}} job  storeFactory: tests supply their own image store
 * @returns {Promise<any>} the final JobStatus from io.finish()
 */
export async function runExport({ project: baseProject, plan, io, onProgress = () => {}, onRenderDone = () => {}, isCanceled = () => false,
  yieldBetweenBands = false, lossless = true, storeFactory = null }) {
  const project = exportProject(baseProject, plan);
  const rowsTotal = plan.totals?.rows || plan.renders.reduce((a, r) => a + r.px[1], 0);
  let rowsDone = 0;
  const check = () => { if (isCanceled()) throw new Canceled(); };
  await loadPlanFonts(project, plan);
  for (const render of plan.renders) {
    check();
    const store = storeFactory ? storeFactory(project) : new ImageStore(project.id, { lossless });
    const band = new BandCanvas();
    try {
      onProgress({ n: render.n, rows: rowsDone, rows_total: rowsTotal, stage: 'loading' });
      await prepareRender(project, render, store);
      const [W, H] = render.px;
      const bh = bandHeight(W);
      for (let y = 0; y < H; y += bh) {
        check();
        const h = Math.min(bh, H - y);
        const img = await renderBand(project, render, store, y, h, { overlap: OVERLAP, prepared: true, band });
        check();
        await io.rows(render.n, y, h, img.data.buffer);
        rowsDone += h;
        onProgress({ n: render.n, rows: rowsDone, rows_total: rowsTotal, stage: 'rendering' });
        if (yieldBetweenBands) await new Promise((r) => setTimeout(r, 0));
      }
      check();
      const res = await io.done(render.n);
      onRenderDone({ n: render.n, outputs: res?.outputs || [] });
    } finally {
      band.release();
      store.dispose();
    }
  }
  check();
  return io.finish();
}
