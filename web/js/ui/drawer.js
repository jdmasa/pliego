// Bottom drawer with resource browsers (ui-reference §4): Photos / Layouts / Backgrounds / Cliparts / Masks.
// The Photos tab lists the project's photos (read-only list here; the editor replaces it with its own tab,
// editor.md §8.4). The library tabs arrive in a later version. Tabs can be added or replaced through
// registerDrawerTab() (before a drawer is built) or Drawer.override() (on a live drawer), editor.md §10.9.

import { h, icon, fmtBytes } from '../util/dom.js';
import { api } from '../api.js';
import { t, tn } from '../i18n.js';

const TABS = [
  { id: 'images', label: t('Photos'), icon: 'i-image' },
  { id: 'layouts', label: t('Layouts'), icon: 'i-layout' },
  { id: 'backgrounds', label: t('Backgrounds'), icon: 'i-background' },
  { id: 'cliparts', label: t('Cliparts'), icon: 'i-clipart' },
  { id: 'masks', label: t('Masks'), icon: 'i-mask' },
];

/** id → {id, label, icon, render: (drawer) => Node} registered by later features. */
const REGISTRY = new Map();

/**
 * Add or replace a drawer tab for drawers built from now on.
 * @param {{id:string, label:string, icon:string, render:(drawer:Drawer)=>Node}} tab
 */
export function registerDrawerTab(tab) { REGISTRY.set(tab.id, tab); }

export class Drawer {
  /** @param {{project:any}} opts */
  constructor({ project }) {
    this.project = project;
    this.tabs = TABS.map((t) => ({ ...t, ...(REGISTRY.get(t.id) || {}) }));
    for (const t of REGISTRY.values()) if (!this.tabs.some((x) => x.id === t.id)) this.tabs.push({ ...t });
    this.tab = localStorage.getItem('pliego.drawerTab') || 'images';
    if (!this.tabs.some((t) => t.id === this.tab)) this.tab = 'images';
    this.open = localStorage.getItem('pliego.drawerOpen') !== '0';
    this.size = +(localStorage.getItem('pliego.thumbSize') || 96);
    this.body = h('div', { class: 'drawer-body', role: 'tabpanel' });
    this.tabBar = h('div', { class: 'drawer-tabs', role: 'tablist' });
    this.toggleBtn = h('button', { type: 'button', class: 'icon-btn drawer-toggle', title: t('Show or hide the drawer'), 'aria-expanded': String(this.open), onclick: () => this.setOpen(!this.open) }, icon('i-chevron-up'));
    this.el = h('section', { class: 'drawer', 'aria-label': t('Resources') }, this.tabBar, this.body);
    this.body.id = 'drawer-body';
    this.buildTabs();
    this.setOpen(this.open);
    this.select(this.tab);
  }

  buildTabs() {
    this.tabButtons = this.tabs.map((t) => h('button', {
      type: 'button', class: 'drawer-tab', role: 'tab', 'aria-controls': 'drawer-body', dataset: { tab: t.id },
      onclick: () => this.select(t.id),
    }, icon(t.icon), h('span', null, t.label)));
    this.tabBar.replaceChildren(this.toggleBtn, ...this.tabButtons);
  }

  /** Replace a tab's label / icon / content on this drawer (the editor's Photos tab). */
  override(id, tab) {
    const i = this.tabs.findIndex((t) => t.id === id);
    if (i >= 0) this.tabs[i] = { ...this.tabs[i], ...tab, id };
    else this.tabs.push({ ...tab, id });
    this.buildTabs();
    const cur = this.tab;
    this.rendered = false;
    this.select(cur);
  }

  setOpen(open) {
    this.open = open;
    this.el.classList.toggle('open', open);
    this.toggleBtn.setAttribute('aria-expanded', String(open));
    localStorage.setItem('pliego.drawerOpen', open ? '1' : '0');
  }

  select(id) {
    if (this.tab === id && this.rendered) { if (!this.open) this.setOpen(true); return; }
    this.tab = id;
    this.rendered = true;
    localStorage.setItem('pliego.drawerTab', id);
    for (const b of this.tabButtons) {
      const on = b.dataset.tab === id;
      b.classList.toggle('active', on);
      b.setAttribute('aria-selected', String(on));
    }
    if (!this.open && this.tabButtons.length && this.userSelected) this.setOpen(true);
    this.userSelected = true;
    this.body.textContent = '';
    const tab = this.tabs.find((x) => x.id === id) || this.tabs[0];
    if (tab.render) this.body.append(tab.render(this));
    else if (id === 'images') this.body.append(this.images());
    else this.body.append(h('div', { class: 'coming-soon' }, icon(tab.icon, 'big'),
      h('div', null, h('strong', null, tab.label),
        h('p', null, t('This arrives in a later version of Pliego.')))));
  }

  images() {
    const media = (this.project.media || []).filter((m) => m.path.startsWith('images/'));
    if (!media.length) return h('p', { class: 'hint pad' }, t('This project has no photos in images/.'));
    const grid = h('ul', { class: 'media-grid' });
    grid.style.setProperty('--thumb', `${this.size}px`);
    const slider = h('input', {
      type: 'range', min: '64', max: '200', value: String(this.size), 'aria-label': t('Thumbnail size'),
      oninput: (e) => { this.size = +e.target.value; grid.style.setProperty('--thumb', `${this.size}px`); localStorage.setItem('pliego.thumbSize', String(this.size)); },
    });
    const unused = media.filter((m) => !m.used).length;
    for (const m of media) {
      const img = h('img', { alt: '', loading: 'lazy', decoding: 'async' });
      if (m.format !== 'unknown') {
        api.imgSrc(this.project.id, m.path, 256).then((src) => { img.src = src; }).catch(() => img.replaceWith(h('div', { class: 'media-broken' }, icon('i-alert'))));
      }
      const name = m.path.replace(/^images\//, '');
      grid.append(h('li', { class: 'media-item' + (m.used ? '' : ' unused'), title: `${m.path}\n${m.width} × ${m.height} px · ${m.format} · ${fmtBytes(m.bytes)}\n${m.used ? t('used {n}×', { n: m.used }) : t('unused')}` },
        h('div', { class: 'media-thumb' }, img,
          !m.used ? h('span', { class: 'chip' }, t('unused')) : h('span', { class: 'chip used' }, `${m.used}×`),
          !m.browser_native ? h('span', { class: 'chip right' }, m.format.toUpperCase()) : null),
        h('div', { class: 'media-name' }, name)));
    }
    return h('div', { class: 'media-browser' },
      h('div', { class: 'media-side' },
        h('div', { class: 'media-count' }, tn(media.length, '{n} photo', '{n} photos')),
        unused ? h('div', { class: 'note' }, tn(unused, '{n} unused', '{n} unused')) : null,
        h('label', { class: 'slider-label' }, icon('i-image'), slider)),
      grid);
  }
}
