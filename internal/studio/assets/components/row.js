import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';
import { Kind } from './kind.js';

/**
 * A 48 px list row (dense: 40 px). Opens the thing it names: pass href (a link) or onClick (a button).
 * @param {{title: string|Node, sub?: string|Node, icon?: string, iconTone?: 'acc'|'crit'|'warn'|'ok'|'', kind?: string,
 *   mono?: boolean, trailing?: Node|Node[], href?: string, onClick?: (e: Event) => void, dense?: boolean,
 *   selected?: boolean, top?: boolean, lead?: Node, class?: string}} props
 *   icon: icon name drawn in a 32 px tinted box. kind: a Kind badge before the title. mono: title and sub in mono.
 *   lead: any node drawn first (a dot, a checkbox). trailing: chips, badges, a chevron.
 *   top: align to the top (for multi-line rows). selected: highlighted, aria-current.
 */
export function Row(props = {}) {
  const { title, sub, icon, iconTone = '', kind, mono, trailing, href, onClick, dense, selected, top, lead } = props;
  const tag = href ? 'a' : onClick ? 'button' : 'div';
  const kids = [
    lead || null,
    icon ? h('span', { class: cx('ico-b', iconTone) }, makeIcon(icon)) : null,
    kind ? Kind({ kind }) : null,
    h('span', { class: 'row-main' },
      h('span', { class: cx('row-title', { mono }) }, title),
      sub ? h('span', { class: cx('row-sub', { mono }) }, sub) : null),
    trailing ? [].concat(trailing) : null,
  ];
  return h(tag, {
    class: cx('row-i', { tight: dense, on: selected, top }, props.class),
    href, type: onClick && !href ? 'button' : undefined,
    aria: { current: selected ? 'true' : undefined },
    on: { click: onClick },
  }, ...kids);
}
