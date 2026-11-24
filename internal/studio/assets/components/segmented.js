import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';
import { uid, rovingKeys } from '../core/a11y.js';

/**
 * Segmented control: a small set of mutually exclusive views (lens, canvas/table, filter, page tabs).
 * Default: a group of buttons using aria-pressed (or links with aria-current when an item has href).
 * With `tabs: true` it is a tab list drawn as segments (the page tabs of Agent activity and Admin): role="tablist",
 * each item role="tab" with aria-selected, a roving tabindex (only the selected tab is a tab stop; arrow keys, Home and
 * End move), ids `${idBase}-tab-${id}` and aria-controls `${idBase}-panel-${id}` (give your panel role="tabpanel" and those ids).
 * @param {{items: {id: string, label: string, icon?: string, href?: string, badge?: {text: string, tone?: 'part'|'new'}}[], selected: string,
 *   onSelect?: (id: string, e: Event) => void, label: string, fit?: boolean, tabs?: boolean, idBase?: string}} props
 *   label: accessible name of the group. Without `tabs`, arrow keys are not captured: each segment is a normal tab stop.
 *   badge (tabs only): a small dashed pill after the label ("Partial", "New backend").
 * @returns {HTMLElement & {setSelected(id: string): void}}
 */
export function Segmented({ items, selected, onSelect, label, fit, tabs, idBase } = {}) {
  let current = selected;
  const base = tabs ? idBase || uid('seg') : '';
  const segs = items.map((it) => {
    const on = it.id === current;
    const kids = [it.icon ? makeIcon(it.icon, { size: 's' }) : null, it.label,
      tabs && it.badge ? h('span', { class: cx('bk', it.badge.tone === 'part' ? 'part' : '') }, it.badge.text) : null];
    const click = (e) => { setSelected(it.id); if (onSelect) onSelect(it.id, e); };
    if (tabs) {
      const props = {
        class: cx({ on }), role: 'tab', id: `${base}-tab-${it.id}`, data: { seg: it.id }, tabindex: on ? 0 : -1,
        aria: { selected: on, controls: `${base}-panel-${it.id}` }, on: { click },
      };
      return it.href ? h('a', { ...props, href: it.href }, ...kids) : h('button', { ...props, type: 'button' }, ...kids);
    }
    return it.href
      ? h('a', { class: cx({ on }), href: it.href, data: { seg: it.id }, aria: { current: on ? 'true' : undefined }, on: { click } }, ...kids)
      : h('button', { class: cx({ on }), type: 'button', data: { seg: it.id }, aria: { pressed: on }, on: { click } }, ...kids);
  });
  const el = h('div', { class: cx('seg', { fit }), role: tabs ? 'tablist' : 'group', aria: { label } }, segs);
  function setSelected(id) {
    current = id;
    segs.forEach((s) => {
      const on = s.getAttribute('data-seg') === id;
      s.classList.toggle('on', on);
      if (tabs) { s.setAttribute('aria-selected', String(on)); s.setAttribute('tabindex', on ? '0' : '-1'); } else if (s.tagName === 'A') { if (on) s.setAttribute('aria-current', 'true'); else s.removeAttribute('aria-current'); } else s.setAttribute('aria-pressed', String(on));
    });
  }
  el.setSelected = setSelected;
  if (tabs) rovingKeys(el, () => segs, { orientation: 'horizontal' });
  return el;
}
