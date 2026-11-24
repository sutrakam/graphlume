import { h, cx } from '../core/h.js';
import { icon } from '../core/icons.js';
import { number, relativeTime, exactTime } from '../core/format.js';
import { Avatar } from './avatar.js';

/** The navigation, in the mock's order. `id` is what a route's `nav` field and Rail's `active` prop refer to. */
export const NAV = [
  { title: null, items: [{ id: 'home', label: 'Overview', icon: 'overview', href: '#/' }] },
  { title: 'Explore', items: [
    { id: 'graph', label: 'Graph', icon: 'graph', href: '#/graph' },
    { id: 'structure', label: 'Folders & modules', name: 'Folders and modules', icon: 'folder', href: '#/folders' },
    { id: 'inventory', label: 'Routes & data', name: 'Routes and data', icon: 'routes', href: '#/data' },
    { id: 'tour', label: 'Guided tour', icon: 'tour', href: '#/tour' },
  ] },
  { title: 'Change', items: [
    { id: 'review', label: 'Pull requests', icon: 'pullRequest', href: '#/prs' },
    { id: 'refactor', label: 'Refactor', icon: 'refactor', href: '#/refactor' },
    { id: 'pack', label: 'Context packs', icon: 'pack', href: '#/pack' },
  ] },
  { title: 'Govern', items: [
    { id: 'policy', label: 'Rules', icon: 'rules', href: '#/rules' },
    { id: 'estate', label: 'Services', icon: 'services', href: '#/services' },
    { id: 'supply', label: 'Dependencies', icon: 'dependencies', href: '#/deps' },
    { id: 'ownership', label: 'People & tests', name: 'People and tests', icon: 'people', href: '#/people' },
  ] },
  { title: 'Operate', items: [
    { id: 'health', label: 'Health', icon: 'health', href: '#/health' },
    { id: 'agents', label: 'Agent activity', icon: 'agents', href: '#/agents' },
    { id: 'settings', label: 'Settings & admin', name: 'Settings and admin', icon: 'settings', href: '#/settings' },
  ] },
];

const KEY = 'studio.rail';

/** True when the person collapsed the sidebar (persisted in localStorage). null when they never chose. */
export function getRailCollapsed() {
  try {
    const v = localStorage.getItem(KEY);
    return v === 'collapsed' ? true : v === 'expanded' ? false : null;
  } catch { return null; }
}

/** Persist the choice. Storage can be blocked: failures are ignored. */
export function setRailCollapsed(collapsed) {
  try { localStorage.setItem(KEY, collapsed ? 'collapsed' : 'expanded'); } catch { /* storage unavailable */ }
}

/** The count shown on a nav item: a number, or { n, tone: 'crit' }. Returns { n, tone } or null. */
export function countOf(counts, id) {
  const c = counts && counts[id];
  if (c === undefined || c === null) return null;
  return typeof c === 'object' ? c : { n: c, tone: id === 'policy' ? 'crit' : '' };
}

/** Index status as words: { title, detail, tone }. Used by the Rail footer and the TopBar pill. */
export function indexWords(index = { state: 'unknown' }) {
  const when = index.when ? relativeTime(index.when) : '';
  const detail = [index.symbols !== undefined ? number(index.symbols) + ' symbols' : '', when].filter(Boolean).join(' · ');
  switch (index.state) {
    case 'live': return { title: 'Index up to date', detail, tone: 'ok', pill: index.rev ? 'Live · rev ' + index.rev : 'Live' };
    case 'stale': return { title: 'Index is out of date', detail, tone: 'warn', pill: 'Out of date' };
    case 'indexing': return { title: 'Indexing…', detail, tone: 'acc', pill: 'Indexing…' };
    default: return { title: 'Index status unknown', detail: '', tone: '', pill: 'Index status unknown' };
  }
}

function navItem(it, active, counts) {
  const c = countOf(counts, it.id);
  return h('a', { class: cx('nav', { on: it.id === active }), href: it.href, aria: { current: it.id === active ? 'page' : undefined } },
    icon(it.icon), it.label, c ? h('span', { class: cx('ct', c.tone), aria: { label: c.n + (c.tone === 'crit' ? ' failing' : '') } }, c.n) : null);
}

/**
 * Expanded sidebar (232 px). Dark, with the scope switcher, search entry, grouped navigation and index status.
 * @param {{active?: string, scope?: {name: string, sub?: string}, index?: object, user?: {name: string, role?: string, initials?: string}|null,
 *   counts?: Record<string, number|{n: number, tone?: string}>, onCollapse?: () => void, onScope?: () => void, onSearch?: () => void}} props
 *   active: a NAV id (home, graph, structure, ...). counts: badges by NAV id (policy counts are red).
 *   index: { state: 'live'|'stale'|'indexing'|'unknown', symbols?, when?, rev? }. user: hides the user row when null.
 */
export function Rail({ active, scope = { name: 'This project', sub: 'Whole project' }, index = { state: 'unknown' }, user = null, counts = {}, onCollapse, onScope, onSearch } = {}) {
  const idx = indexWords(index);
  const groups = NAV.map((g) => {
    const items = g.items.map((it) => navItem(it, active, counts));
    if (!g.title) return items;
    const gid = 'navgrp-' + g.title.toLowerCase();
    const body = h('div', { class: 'nav-group', id: gid, role: 'group', aria: { label: g.title } }, items);
    const head = h('button', { class: 'nav-h', type: 'button', aria: { expanded: true, controls: gid } }, g.title, icon('chevronDown'));
    head.addEventListener('click', () => {
      const open = head.getAttribute('aria-expanded') !== 'true';
      head.setAttribute('aria-expanded', String(open));
      body.hidden = !open;
    });
    return [head, body];
  });
  return h('nav', { class: 'rail', aria: { label: 'Main navigation' } },
    h('div', { class: 'rb' },
      h('span', { class: 'lg' }, icon('logo')),
      h('span', { class: 'nm' }, 'GraphLume'),
      h('button', { class: 'rbtn', type: 'button', aria: { label: 'Collapse sidebar' }, on: { click: onCollapse } }, icon('collapse'))),
    h('button', { class: 'scope', type: 'button', aria: { label: 'Change project or folder scope. Now: ' + scope.name + (scope.sub ? ' · ' + scope.sub : '') }, on: { click: onScope } },
      h('span', { class: 'si' }, icon('folder')),
      h('span', { class: 't' }, h('b', null, scope.name), scope.sub ? h('span', null, scope.sub) : null),
      icon('chevronsUpDown', { size: 's' })),
    h('button', { class: 'rsearch', type: 'button', aria: { haspopup: 'dialog' }, on: { click: onSearch } }, icon('search', { size: 's' }), 'Jump to…', h('span', { class: 'kbd' }, '⌘K')),
    groups,
    h('div', { class: 'rfoot' },
      h('a', { class: 'rstat', href: '#/', title: index.when ? exactTime(index.when) : undefined },
        h('span', { class: 'rstat-t' }, h('span', { class: cx('dot', idx.tone) }), idx.title),
        idx.tone === 'ok' || idx.tone === 'warn' ? h('span', { class: 'bar' }, h('i', { class: idx.tone, style: { '--w': '100%' } })) : null,
        idx.detail ? h('span', { class: 'rstat-d' }, idx.detail) : null),
      h('div', { class: 'ruser' },
        user ? [Avatar({ name: user.name, initials: user.initials }), h('span', { class: 't' }, h('b', null, user.name), user.role ? h('span', null, user.role) : null)] : h('span', { class: 'f1' }),
        h('a', { class: 'rbtn', href: '#/help', aria: { label: 'Help and accessibility' } }, icon('help')))));
}
