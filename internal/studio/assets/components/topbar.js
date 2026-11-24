import { h, cx } from '../core/h.js';
import { icon } from '../core/icons.js';
import { Button } from './button.js';
import { indexWords } from './rail.js';

/**
 * Top bar (56 px): back/forward, breadcrumb trail, search entry, index pill, Re-index, inbox bell.
 * @param {{trail?: {label: string, href?: string}[], index?: object, canGoBack?: boolean, canGoForward?: boolean,
 *   onBack?: () => void, onForward?: () => void, onSearch?: () => void,
 *   writes?: boolean, onReindex?: () => void, writesBanner?: boolean, unread?: number, onInbox?: () => void}} props
 *   trail: the last item is the current page (aria-current="page"); earlier items with an href are links.
 *   writes: Re-index renders only when true (writes are off by default). unread: 0 hides the red dot.
 *   index: { state, symbols?, when?, rev? } as for Rail; the pill links to the Overview.
 */
export function TopBar({ trail = [], index = { state: 'unknown' }, canGoBack = false, canGoForward = false, onBack, onForward, onSearch, writes = false, onReindex, unread = 0, onInbox } = {}) {
  const idx = indexWords(index);
  const crumbs = trail.map((t, i) => {
    const last = i === trail.length - 1;
    return h('span', { class: 'crumb-i' },
      i > 0 ? icon('chevronRight', { size: 's' }) : null,
      last ? h('b', { aria: { current: 'page' } }, t.label) : t.href ? h('a', { href: t.href }, t.label) : h('span', null, t.label));
  });
  return h('header', { class: 'top' },
    h('div', { class: 'nav-btns' },
      Button({ label: 'Back', icon: 'chevronLeft', iconOnly: true, variant: 'ghost', disabled: !canGoBack, onClick: onBack }),
      Button({ label: 'Forward', icon: 'chevronRight', iconOnly: true, variant: 'ghost', disabled: !canGoForward, onClick: onForward })),
    h('nav', { class: 'crumb', aria: { label: 'Where you are' } }, crumbs),
    h('button', { class: 'search', type: 'button', aria: { label: 'Search symbols, files, routes, tables, or run a command', haspopup: 'dialog' }, on: { click: onSearch } },
      icon('search'), h('span', { class: 'search-t' }, 'Search or run a command'), h('span', { class: 'kbd' }, '⌘K')),
    h('a', { class: 'pill', href: '#/' }, h('span', { class: cx('dot', idx.tone) }), idx.pill),
    writes ? Button({ label: 'Re-index', icon: 'refresh', size: 'sm', onClick: onReindex }) : null,
    h('button', { class: 'btn ico ghost bell', type: 'button', aria: { label: unread > 0 ? 'Inbox, ' + unread + ' unread' : 'Inbox' }, on: { click: onInbox } },
      icon('bell'), unread > 0 ? h('span', { class: 'flag', aria: { hidden: true } }) : null));
}
