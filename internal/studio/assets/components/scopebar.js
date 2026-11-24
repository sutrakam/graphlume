import { h } from '../core/h.js';
import { icon } from '../core/icons.js';
import { Button } from './button.js';
import { Checkbox } from './checkbox.js';

/**
 * Scope bar (40 px) under the top bar, on screens that take a folder focus (Folders, Graph).
 * @param {{path: {label: string, href?: string}[], onPickSibling?: () => void, sibling?: Node, includeSubfolders?: boolean,
 *   includeRepos?: boolean, onChange?: (key: 'subfolders'|'repos', value: boolean) => void,
 *   badge?: string, action?: {label: string, href?: string, onClick?: () => void}}} props
 *   path: ancestors then the current folder (last, bold, aria-current). Every ancestor is a link that moves up.
 *   sibling: replaces the default "Pick a sibling folder" caret button with your own node (a menu button); else `onPickSibling` is its click.
 *   The two checkboxes (Folders screen) are drawn only when `onChange` is given. `badge` and `action` are the Graph screen's
 *   right-hand side in the mock: a dashed "New backend" pill and a small button such as "Open folder list".
 *   `note`: one line after the path on what the screen does with the scope (for example that a tool cannot filter by folder);
 *   cut with an ellipsis, the whole sentence on hover and in the accessible name.
 *   Each path link sets the scope itself (data-scope-own), so the navigation overlay does not carry the current scope onto it.
 *   Rendered as a labelled region "Folder scope".
 */
export function ScopeBar({ path = [], onPickSibling, sibling, includeSubfolders = true, includeRepos = false, onChange, badge, action, note } = {}) {
  const parts = [];
  path.forEach((p, i) => {
    const last = i === path.length - 1;
    if (last) parts.push(h('b', { aria: { current: 'page' } }, p.label));
    else parts.push(h('a', { href: p.href || '#/folders', 'data-scope-own': '1' }, p.label), icon('chevronRight', { size: 's' }));
  });
  return h('div', { class: 'scopebar', role: 'region', aria: { label: 'Folder scope' } },
    h('span', { class: 'lbl' }, 'Scope'),
    parts,
    sibling || Button({ label: 'Pick a sibling folder', icon: 'chevronDown', iconOnly: true, variant: 'ghost', size: 'sm', onClick: onPickSibling }),
    note ? h('span', { class: 'note ell', title: note }, note) : null,
    h('span', { class: 'sp' }),
    badge ? h('span', { class: 'bk' }, badge) : null,
    action ? Button({ label: action.label, size: 'sm', href: action.href, onClick: action.onClick }) : null,
    onChange ? Checkbox({ label: 'Include subfolders', checked: includeSubfolders, onChange: (v) => onChange('subfolders', v) }) : null,
    onChange ? Checkbox({ label: 'Include other repositories', checked: includeRepos, onChange: (v) => onChange('repos', v) }) : null);
}
