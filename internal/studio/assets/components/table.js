import { h, cx } from '../core/h.js';

/**
 * Real <table>. Header 36 px, cells 8/16, rows 48 px (dense 40 px).
 * @param {{caption: string, columns: {key: string, label: string, align?: 'right', mono?: boolean, nowrap?: boolean,
 *     render?: (row: any, index: number) => Node|string|number|null}[],
 *   rows: any[], dense?: boolean, rowKey?: (row: any, i: number) => string, selectedKey?: string,
 *   onRowActivate?: (row: any, i: number) => void, class?: string}} props
 *   caption: the accessible name of the table (hidden visually, always present).
 *   render(row) builds a cell; without it the cell shows String(row[key]). Put the primary link in the first column.
 *   The selected row (selectedKey) gets aria-current="true". When onRowActivate is set, Enter or a click on a row calls it,
 *   and ArrowUp/ArrowDown move focus between the rows' first link or button.
 */
export function Table({ caption, columns, rows = [], dense, rowKey, selectedKey, onRowActivate, class: cls } = {}) {
  const head = h('thead', null, h('tr', null, columns.map((c) => h('th', { scope: 'col', class: cx({ tr: c.align === 'right' }) }, c.label))));
  const body = h('tbody', null, rows.map((row, i) => {
    const key = rowKey ? rowKey(row, i) : String(i);
    const sel = selectedKey !== undefined && key === selectedKey;
    const tr = h('tr', { class: cx({ sel }), aria: { current: sel ? 'true' : undefined }, data: { key } },
      columns.map((c) => {
        const v = c.render ? c.render(row, i) : row[c.key];
        return h('td', { class: cx({ tr: c.align === 'right', mono: c.mono, nw: c.nowrap }) }, v === undefined ? null : v);
      }));
    if (onRowActivate) {
      tr.addEventListener('click', (e) => { if (!e.target.closest('a, button')) onRowActivate(row, i); });
    }
    return tr;
  }));
  const table = h('table', { class: cx('tbl', { dense }, cls) }, h('caption', { class: 'sr-only' }, caption), head, body);
  table.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const tr = e.target.closest && e.target.closest('tbody tr');
    if (!tr) return;
    const next = e.key === 'ArrowDown' ? tr.nextElementSibling : tr.previousElementSibling;
    const target = next && next.querySelector('a, button');
    if (target) { e.preventDefault(); target.focus(); }
  });
  return table;
}
