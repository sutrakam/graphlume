import { h, cx } from '../core/h.js';
import { icon } from '../core/icons.js';
import { NAV, countOf, indexWords } from './rail.js';
import { Avatar } from './avatar.js';

/**
 * Collapsed sidebar (64 px): icons only, names on hover (title) and for screen readers (aria-label).
 * A red dot still flags failing rules.
 * @param {{active?: string, scope?: {name: string, sub?: string}, index?: object, user?: {name: string, initials?: string}|null,
 *   counts?: Record<string, number|{n: number, tone?: string}>, onExpand?: () => void, onScope?: () => void, onSearch?: () => void}} props
 *   Same props as Rail, minus the text-only ones.
 */
export function RailSlim({ active, scope = { name: 'This project' }, index = { state: 'unknown' }, user = null, counts = {}, onExpand, onScope, onSearch } = {}) {
  const idx = indexWords(index);
  const items = [];
  NAV.forEach((g, gi) => {
    if (gi > 0) items.push(h('div', { class: 'rsep', role: 'presentation' }));
    for (const it of g.items) {
      const c = countOf(counts, it.id);
      const name = it.name || it.label;
      const label = c ? name + ', ' + c.n + (c.tone === 'crit' ? ' failing' : '') : name;
      items.push(h('a', { class: cx('nav', { on: it.id === active }), href: it.href, title: name, aria: { label, current: it.id === active ? 'page' : undefined } },
        icon(it.icon), c && c.tone === 'crit' && c.n > 0 ? h('span', { class: 'flag', aria: { hidden: true } }) : null));
    }
  });
  return h('nav', { class: 'rail slim', aria: { label: 'Main navigation, collapsed' } },
    h('button', { class: 'rbtn expand', type: 'button', aria: { label: 'Expand sidebar' }, title: 'Expand sidebar', on: { click: onExpand } }, h('span', { class: 'lg' }, icon('logo'))),
    h('button', { class: 'nav scope-b', type: 'button', title: 'Scope: ' + scope.name + (scope.sub ? ' · ' + scope.sub : ''), aria: { label: 'Scope: ' + scope.name + (scope.sub ? ' · ' + scope.sub : '') }, on: { click: onScope } }, icon('folder')),
    h('button', { class: 'nav', type: 'button', title: 'Jump to', aria: { label: 'Jump to', haspopup: 'dialog' }, on: { click: onSearch } }, icon('search')),
    h('div', { class: 'rsep', role: 'presentation' }),
    items,
    h('div', { class: 'rfoot' },
      h('span', { class: cx('dot', idx.tone), role: 'img', title: idx.title, aria: { label: idx.title } }),
      user ? Avatar({ name: user.name, initials: user.initials }) : null));
}
