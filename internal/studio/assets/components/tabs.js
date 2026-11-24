import { h, cx } from '../core/h.js';
import { uid, rovingKeys } from '../core/a11y.js';

/**
 * Tab list (40 px). Each item is a real <a role="tab"> when it has an href (route-driven tabs) or a <button role="tab">.
 * @param {{items: {id: string, label: string, count?: number|string, href?: string}[], selected: string,
 *   onSelect?: (id: string, e: Event) => void, label: string, idBase?: string}} props
 *   label: accessible name of the tab list. Each tab gets id `${idBase}-tab-${id}` and aria-controls `${idBase}-panel-${id}`;
 *   give your panel those ids with role="tabpanel" and aria-labelledby. Arrow keys move focus (Home/End too); Enter or click selects.
 * @returns {HTMLElement & {setSelected(id: string): void}}
 */
export function Tabs({ items, selected, onSelect, label, idBase } = {}) {
  const base = idBase || uid('tabs');
  let current = selected;
  const tabs = items.map((it) => {
    const props = {
      class: cx({ on: it.id === current }), role: 'tab', id: `${base}-tab-${it.id}`,
      aria: { selected: it.id === current, controls: `${base}-panel-${it.id}` },
      tabindex: it.id === current ? 0 : -1, data: { tab: it.id },
      on: { click: (e) => { setSelected(it.id); if (onSelect) onSelect(it.id, e); } },
    };
    const kids = [it.label, it.count !== undefined && it.count !== null ? h('span', { class: 'n' }, it.count) : null];
    return it.href ? h('a', { ...props, href: it.href }, ...kids) : h('button', { ...props, type: 'button' }, ...kids);
  });
  const el = h('div', { class: 'tabs', role: 'tablist', aria: { label } }, tabs);
  function setSelected(id) {
    current = id;
    tabs.forEach((t) => {
      const on = t.getAttribute('data-tab') === id;
      t.classList.toggle('on', on);
      t.setAttribute('aria-selected', String(on));
      t.setAttribute('tabindex', on ? '0' : '-1');
    });
  }
  el.setSelected = setSelected;
  rovingKeys(el, () => tabs, { orientation: 'horizontal' });
  return el;
}
