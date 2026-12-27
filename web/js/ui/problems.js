// Project-wide problem list and font status list for the side panel.
// Clicking a problem goes to its spread and selects the element.

import { h } from '../util/dom.js';
import { t, tn } from '../i18n.js';

const ORDER = { error: 0, warning: 1, info: 2 };
const LEVEL = { error: t('error'), warning: t('warning'), info: t('info') };
const FONT_STATUS = { missing: t('missing'), project: t('project'), fotoprix: 'FotoPrix', system: t('system') };

/**
 * @param {any[]} problems
 * @param {(p:any)=>void} onPick
 */
export function renderProblems(problems, onPick, labelOf = null) {
  if (!problems || !problems.length) return h('p', { class: 'hint' }, t('No problems found.'));
  const sorted = problems.slice().sort((a, b) => (ORDER[a.level] ?? 3) - (ORDER[b.level] ?? 3));
  return h('ul', { class: 'problem-list' }, sorted.map((p) => {
    // Plain words for the user ("Pages 3-4"); file, line, element id and code only in the tooltip (review UX-7).
    const where = (p.spread && labelOf && labelOf(p.spread)) || (p.spread ? '' : p.file === 'book.yaml' ? t('The whole book') : '');
    const loc = [p.file ? `${p.file}${p.line ? `:${p.line}` : ''}` : '', [p.spread, p.element].filter(Boolean).join(' / '), p.code].filter(Boolean).join(' \u00b7 ');
    return h('li', { class: `problem ${p.level}` },
      h('button', { type: 'button', class: 'problem-btn', disabled: !p.spread, onclick: () => onPick(p), title: loc },
        h('span', { class: 'lvl' }, LEVEL[p.level] || p.level),
        h('span', { class: 'msg' }, p.message),
        where ? h('span', { class: 'where' }, where) : null));
  }));
}

/** Count problems by level. */
export function countProblems(problems) {
  const c = { error: 0, warning: 0, info: 0 };
  for (const p of problems || []) c[p.level] = (c[p.level] || 0) + 1;
  return c;
}

/**
 * Fonts used by the project and how each was resolved. With `onFetch` (the editor, when the book can be changed), a
 * missing font gets a "Download the font" button (Google Fonts, then Font Squirrel) (docs/fonts.md); onFetch(family) resolves true on success.
 */
export function renderFonts(project, onFetch = null) {
  const fams = project.fonts?.families || [];
  if (!fams.length) return h('p', { class: 'hint' }, t('This project uses no fonts.'));
  const faces = project.fonts?.faces || [];
  return h('ul', { class: 'font-list' }, fams.map((f) => {
    const n = faces.filter((x) => x.family.toLowerCase() === f.family.toLowerCase()).length;
    return h('li', null,
      h('div', { class: 'font-name' }, f.family, ' ',
        h('span', { class: `font-status ${f.status}` }, FONT_STATUS[f.status] || f.status)),
      h('div', { class: 'note' },
        f.status === 'missing' ? (f.substitute ? t('Not found. Drawn with {font}.', { font: f.substitute }) : t('Not found. Drawn with a fallback font.')) :
          f.status === 'project' ? tn(n, '{n} face from the project fonts/ folder.', '{n} faces from the project fonts/ folder.')
            : f.status === 'fotoprix' ? tn(n, '{n} face from the FotoPrix fonts folder.', '{n} faces from the FotoPrix fonts folder.')
              : tn(n, '{n} face from the system.', '{n} faces from the system.'),
        f.used_by?.length ? ' ' + tn(f.used_by.length, 'Used by {n} element.', 'Used by {n} elements.') : ''),
      f.status === 'missing' && onFetch ? fetchButton(f.family, onFetch) : null);
  }));
}

function fetchButton(family, onFetch) {
  const label = t('Download the font');
  const b = h('button', {
    type: 'button', class: 'btn small font-fetch', 'data-family': family, title: t('Looks on Google Fonts, then Font Squirrel (free fonts only). Only the font name is sent.'),
    onclick: async () => {
      b.disabled = true; b.textContent = t('Downloading\u2026');
      const ok = await onFetch(family);
      if (!ok && b.isConnected) { b.disabled = false; b.textContent = label; }
    },
  }, label);
  return b;
}
