// Development mock of the print-export API (export.md §9). NOT embedded in the binary.
// Plugged into web/dev/mock-api.js: mockFetch() asks exportRoute() first.
//
// Plans come from the reference planner (mock-export-plan.js). Jobs are kept in memory: rows are counted
// and checked like the real server does (order, sizes, the X-Pliego-Request header), files get plausible
// sizes and a fake sha256, and "Download ZIP" returns a small real ZIP holding export.yaml.

import { PRESETS, buildPlan, PlanError } from './mock-export-plan.js';

const jobs = new Map();
const exportsByProject = new Map();
const MAX_BAND = 64 * 1024 * 1024;

const json = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json; charset=utf-8' } });
const err = (status, code, message, extra = {}) => json({ error: { code, message, ...extra } }, status);
const noContent = () => new Response(null, { status: 204 });

function hex(n) {
  const b = new Uint8Array(n);
  crypto.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
}
const pad = (v) => String(v).padStart(2, '0');
function stamp(d = new Date()) {
  return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`;
}

/** Docs of every listed spread of a mock project (sid → spread response). */
function docsOf(entry) {
  const docs = new Map();
  for (const [sid, info] of entry.infos) {
    if (info.error) docs.set(sid, { id: sid, rev: info.rev, info, spread: null, error: info.error });
    else docs.set(sid, { id: sid, rev: info.rev, info, spread: entry.spreads[sid] });
  }
  return docs;
}

async function body(init) {
  if (!init || init.body == null) return null;
  if (typeof init.body === 'string') return JSON.parse(init.body);
  return init.body;
}

function status(j) {
  const rowsDone = j.plan.renders.filter((r) => r.n < j.current).reduce((a, r) => a + r.px[1], 0) + (j.state === 'rendering' ? j.nextY : 0);
  const rowsTotal = j.plan.totals.rows;
  return {
    job: j.id, project: j.pid, state: j.state, preset: j.plan.settings.preset,
    renders_total: j.plan.renders.length, renders_done: Math.min(j.current, j.plan.renders.length),
    rows_total: rowsTotal, rows_done: j.state === 'done' ? rowsTotal : rowsDone,
    progress: j.state === 'done' ? 1 : Math.round((rowsDone / rowsTotal) * 10000) / 10000,
    current: j.state === 'rendering' ? { n: j.current, next_y: j.nextY } : null,
    files: j.files, folder: j.folder, path: j.path, error: j.error, started: j.started, finished: j.finished,
  };
}

const BYTES_PER_PX = { tiff: 3, png: 1.6, jpeg: 0.9 };

/**
 * Answer an export route, or return null when the path is not one.
 * @param {URL} url
 * @param {RequestInit|undefined} init
 * @param {Record<string, any>} db mock projects (id → {project, spreads, infos})
 * @param {any} app GET /api/app answer of the mock
 */
export async function exportRoute(url, init, db, app) {
  const path = url.pathname;
  const method = (init?.method || 'GET').toUpperCase();
  const hdr = (name) => {
    const h = init?.headers;
    if (!h) return null;
    if (typeof h.get === 'function') return h.get(name);
    const k = Object.keys(h).find((x) => x.toLowerCase() === name.toLowerCase());
    return k ? h[k] : null;
  };
  const csrf = () => (method === 'GET' || hdr('X-Pliego-Request') ? null : err(403, 'forbidden', 'missing X-Pliego-Request header'));

  if (path === '/api/export-presets' && method === 'GET') return json(PRESETS);

  let m = path.match(/^\/api\/projects\/([^/]+)\/(export-plan|exports)(?:\/([^/]+)(?:\/(zip|open))?)?$/);
  if (m) {
    const bad = csrf(); if (bad) return bad;
    const pid = decodeURIComponent(m[1]);
    const entry = db[pid];
    if (!entry) return err(404, 'not_found', `project '${pid}' not found`);
    if (m[2] === 'export-plan' && method === 'POST') {
      try {
        return json(buildPlan({ project: entry.project, docs: docsOf(entry), settings: await body(init) }));
      } catch (e) {
        if (e instanceof PlanError) return err(e.status, e.code, e.message);
        throw e;
      }
    }
    if (m[2] === 'exports' && !m[3] && method === 'POST') {
      const req = await body(init);
      let plan;
      try { plan = buildPlan({ project: entry.project, docs: docsOf(entry), settings: req?.settings }); } catch (e) {
        if (e instanceof PlanError) return err(e.status, e.code, e.message);
        throw e;
      }
      if (plan.plan_hash !== req.plan_hash) return err(409, 'plan_changed', 'The book changed since it was checked.', { plan_hash: plan.plan_hash });
      if (plan.preflight.some((p) => p.level === 'error')) return err(422, 'preflight_error', 'The checks found errors.');
      if (plan.preflight.some((p) => p.level === 'warning') && !req.confirmed) return err(422, 'not_confirmed', 'The warnings were not confirmed.');
      const active = [...jobs.values()].filter((j) => j.state === 'rendering' || j.state === 'finishing');
      const mine = active.find((j) => j.pid === pid);
      if (mine || active.length >= 2) return err(409, 'busy', 'Another export is running.', { job: (mine || active[0]).id });
      const j = { id: hex(16), pid, plan, state: 'rendering', current: 0, nextY: 0, files: [], folder: null, path: null, error: null,
        started: new Date().toISOString(), finished: null, confirmed: plan.preflight };
      jobs.set(j.id, j);
      return json({ job: status(j), plan }, 202);
    }
    if (m[2] === 'exports' && !m[3] && method === 'GET') {
      return json({ exports: (exportsByProject.get(pid) || []).slice().reverse() });
    }
    if (m[3]) {
      const name = decodeURIComponent(m[3]);
      const ex = (exportsByProject.get(pid) || []).find((x) => x.name === name);
      if (!ex) return err(404, 'not_found', `export '${name}' not found`);
      if (m[4] === 'zip' && method === 'GET') {
        const zip = makeZip([{ name: 'export.yaml', data: new TextEncoder().encode(ex.yaml) }]);
        return new Response(zip, { status: 200, headers: { 'Content-Type': 'application/zip', 'Content-Disposition': `attachment; filename="${pid}-${name}.zip"` } });
      }
      if (!m[4] && method === 'DELETE') {
        const bad = csrf(); if (bad) return bad;
        exportsByProject.set(pid, (exportsByProject.get(pid) || []).filter((x) => x.name !== name));
        return noContent();
      }
      if (m[4] === 'open' && method === 'POST') {
        if (app?.mode !== 'desktop') return err(403, 'forbidden', 'Open folder is only available in desktop mode.');
        return noContent();
      }
    }
    return err(405, 'method_not_allowed', `${method} ${path}`);
  }

  m = path.match(/^\/api\/exports\/([0-9a-f]{32})(?:\/(renders\/(\d+)\/(rows|done)|finish))?$/);
  if (m) {
    const bad = csrf(); if (bad) return bad;
    const j = jobs.get(m[1]);
    if (!j) return err(404, 'not_found', 'no such export job');
    if (!m[2]) {
      if (method === 'GET') return json(status(j));
      if (method === 'DELETE') {
        if (j.state === 'rendering' || j.state === 'finishing') { j.state = 'canceled'; j.finished = new Date().toISOString(); }
        return json(status(j));
      }
      return err(405, 'method_not_allowed', method);
    }
    if (j.state === 'canceled' || j.state === 'failed') return err(410, 'gone', 'The export was stopped.');
    if (m[2] === 'finish' && method === 'POST') {
      if (j.current < j.plan.renders.length) return err(409, 'out_of_order', 'Not every image is done yet.', { n: j.current, next_y: j.nextY });
      j.state = 'done';
      j.finished = new Date().toISOString();
      const list = exportsByProject.get(j.pid) || [];
      let name = `${stamp()}-${j.plan.settings.preset}`;
      for (let i = 2; list.some((x) => x.name === name); i++) name = `${stamp()}-${j.plan.settings.preset}-${i}`;
      j.folder = name;
      j.path = app?.mode === 'desktop' ? `${app.projects_root}\\${j.pid}\\exports\\${name}` : null;
      const bytes = j.files.reduce((a, f) => a + f.bytes, 0);
      list.push({ name, created: j.finished, preset: j.plan.preset.id, preset_name: j.plan.preset.name, format: j.plan.settings.format,
        dpi: j.plan.settings.dpi, files: j.files.length, bytes, yaml: exportYaml(j), cover_layout: j.plan.settings.cover_layout,
        cover_hinges: j.plan.settings.cover_hinges, endpapers: j.plan.settings.endpapers, add_blank_spreads: j.plan.settings.add_blank_spreads || 0,
        mapping: j.plan.settings.mapping || '', mode: j.plan.target?.mode || '', page_count: j.plan.target?.page_count || 0 });
      exportsByProject.set(j.pid, list);
      return json(status(j));
    }
    const n = +m[3];
    const r = j.plan.renders[n];
    if (!r) return err(404, 'not_found', `no render ${n}`);
    if (m[4] === 'rows' && method === 'PUT') {
      const y = +url.searchParams.get('y'), h = +url.searchParams.get('h');
      const data = init?.body;
      const len = data?.byteLength ?? data?.size ?? 0;
      if (!(h >= 1 && h <= 2048)) return err(400, 'bad_request', 'h must be 1 to 2048');
      if (len > MAX_BAND) return err(413, 'too_large', 'band too large');
      if (n < j.current || (n === j.current && y + h <= j.nextY)) return noContent(); // safe retry
      if (n !== j.current || y !== j.nextY) return err(409, 'out_of_order', 'rows out of order', { n: j.current, next_y: j.nextY });
      if (len !== r.px[0] * h * 4) return err(400, 'wrong_size', `expected ${r.px[0] * h * 4} bytes, got ${len}`);
      if (y + h > r.px[1]) return err(400, 'wrong_size', 'rows past the image');
      j.nextY = y + h;
      return noContent();
    }
    if (m[4] === 'done' && method === 'POST') {
      if (n !== j.current || j.nextY !== r.px[1]) return err(409, 'out_of_order', 'not all rows received', { n: j.current, next_y: j.nextY });
      const outs = r.outputs.map((o) => ({ file: o.file, px: [o.rect[2], o.rect[3]],
        bytes: Math.round(o.rect[2] * o.rect[3] * BYTES_PER_PX[j.plan.settings.format]) + 1200, sha256: hex(32) }));
      j.files.push(...outs);
      j.current++;
      j.nextY = 0;
      if (j.current >= j.plan.renders.length) j.state = 'finishing';
      return json({ n, outputs: outs, status: status(j) });
    }
    return err(405, 'method_not_allowed', method);
  }
  return null;
}

function exportYaml(j) {
  const p = j.plan;
  const lines = ['pliego_export: 1', `created: ${j.finished}`, 'app: {name: pliego, version: 0.1.0 (mock)}',
    `project: {id: ${p.project}, book_rev: ${p.book_rev}}`, `preset: {id: ${p.preset.id}, name: "${p.preset.name}"}`,
    `settings: ${JSON.stringify(p.settings)}`, `target: ${JSON.stringify(p.target)}`, 'files:'];
  for (const f of j.files) lines.push(`  - {file: ${f.file}, px: [${f.px}], dpi: ${p.settings.dpi}, bytes: ${f.bytes}, sha256: ${f.sha256}}`);
  return lines.join('\n') + '\n';
}

// ---------------------------------------------------------------- minimal ZIP (stored)

const CRC = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; t[n] = c >>> 0; }
  return t;
})();
function crc32(d) { let c = 0xffffffff; for (let i = 0; i < d.length; i++) c = CRC[(c ^ d[i]) & 0xff] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; }

function makeZip(files) {
  const parts = [], central = [];
  let off = 0;
  for (const f of files) {
    const name = new TextEncoder().encode(f.name), crc = crc32(f.data);
    const lh = new DataView(new ArrayBuffer(30));
    lh.setUint32(0, 0x04034b50, true); lh.setUint16(4, 20, true); lh.setUint32(14, crc, true);
    lh.setUint32(18, f.data.length, true); lh.setUint32(22, f.data.length, true); lh.setUint16(26, name.length, true);
    parts.push(new Uint8Array(lh.buffer), name, f.data);
    const ch = new DataView(new ArrayBuffer(46));
    ch.setUint32(0, 0x02014b50, true); ch.setUint16(4, 20, true); ch.setUint16(6, 20, true); ch.setUint32(16, crc, true);
    ch.setUint32(20, f.data.length, true); ch.setUint32(24, f.data.length, true); ch.setUint16(28, name.length, true); ch.setUint32(42, off, true);
    central.push(new Uint8Array(ch.buffer), name);
    off += 30 + name.length + f.data.length;
  }
  const csize = central.reduce((a, p) => a + p.length, 0);
  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true); end.setUint16(8, files.length, true); end.setUint16(10, files.length, true);
  end.setUint32(12, csize, true); end.setUint32(16, off, true);
  return new Blob([...parts, ...central, new Uint8Array(end.buffer)], { type: 'application/zip' });
}
