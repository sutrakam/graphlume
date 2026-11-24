// A small menu button for the toolbar (Certainty, Links, Export, Pick a sibling folder). Screen-local: the shared components have no menu yet.
// The button announces haspopup and expanded; the list is a role="menu" with radio or checkbox items; arrows move, Esc closes and returns focus.
import { h, cx } from '../../core/h.js';
import { icon } from '../../core/icons.js';
import { uid } from '../../core/a11y.js';

let openMenu = null;
function closeOpen() { if (openMenu) openMenu.close(false); }
document.addEventListener('pointerdown', (e) => { if (openMenu && !openMenu.root.contains(e.target)) openMenu.close(false); }, true);
// Esc closes an open menu wherever focus is, and is not also taken as "clear the selection"
document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && openMenu) { e.preventDefault(); e.stopPropagation(); openMenu.close(true); } }, true);

/**
 * @param {{label: string, icon?: Node|null, chevron?: boolean, heading?: string, items: () => ({type: 'radio'|'check'|'item'|'note', id?: string, label: string, checked?: boolean, hint?: string, onSelect?: () => void})[],
 *   align?: 'left'|'right', onOpen?: () => void, iconOnly?: boolean, class?: string}} p
 *   items is a function so a menu always shows the current choices when it opens.
 */
export function MenuButton(p) {
  const id = uid('gxm');
  const btn = h('button', {
    class: cx('btn sm', { ico: p.iconOnly, ghost: p.ghost }), type: 'button', id: id + '-b', aria: { haspopup: 'menu', expanded: false, controls: id, label: p.iconOnly ? p.label : undefined },
  }, typeof p.icon === 'string' ? icon(p.icon, { size: 's' }) : p.icon || null, p.iconOnly ? null : h('span', { class: 'gx-menu-bt' }, p.text ? p.text() : p.label), p.chevron === false ? null : icon('chevronDown', { size: 's' }));
  const list = h('div', { class: cx('gx-menu', p.align === 'right' && 'right'), role: 'menu', id, hidden: true, aria: { labelledby: id + '-b' } });
  const root = h('span', { class: cx('gx-menu-wrap', p.class) }, btn, list);
  let open = false;

  function build() {
    while (list.firstChild) list.removeChild(list.firstChild);
    if (p.heading) list.appendChild(h('div', { class: 'gx-menu-h lbl', role: 'presentation' }, p.heading));
    for (const it of p.items()) {
      if (it.type === 'note') { list.appendChild(h('p', { class: 'gx-menu-note', role: 'none' }, it.label)); continue; }
      const role = it.type === 'radio' ? 'menuitemradio' : it.type === 'check' ? 'menuitemcheckbox' : 'menuitem';
      const el = h('button', {
        class: 'gx-menu-i', type: 'button', role, tabindex: -1, aria: { checked: it.type === 'item' ? undefined : !!it.checked },
        on: { click: () => {
          const keep = it.type === 'check';
          const at = items().indexOf(el);
          if (it.onSelect) it.onSelect();
          if (keep) { build(); const again = items()[at]; if (again) again.focus(); } else close(true);
        } },
      }, h('span', { class: 'gx-menu-tick', aria: { hidden: true } }, it.checked ? icon('check', { size: 's' }) : null), h('span', { class: 'gx-menu-t' }, it.label), it.hint ? h('span', { class: 'gx-menu-hint' }, it.hint) : null);
      list.appendChild(el);
    }
  }
  const items = () => [...list.querySelectorAll('[role^="menuitem"]')];
  function show() {
    closeOpen();
    build();
    list.hidden = false; open = true; btn.setAttribute('aria-expanded', 'true');
    openMenu = api;
    if (p.onOpen) p.onOpen();
    const els = items();
    const first = els.find((e) => e.getAttribute('aria-checked') === 'true') || els[0];
    if (first) first.focus();
  }
  function close(refocus) {
    if (!open) return;
    open = false; list.hidden = true; btn.setAttribute('aria-expanded', 'false');
    if (openMenu === api) openMenu = null;
    if (refocus) btn.focus();
  }
  btn.addEventListener('click', () => (open ? close(true) : show()));
  btn.addEventListener('keydown', (e) => { if (e.key === 'ArrowDown' && !open) { e.preventDefault(); show(); } });
  list.addEventListener('keydown', (e) => {
    const els = items();
    const i = els.indexOf(document.activeElement);
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); return; }
    if (e.key === 'Tab') { close(false); return; }
    if (!els.length) return;
    let j = i;
    if (e.key === 'ArrowDown') j = (i + 1) % els.length;
    else if (e.key === 'ArrowUp') j = (i - 1 + els.length) % els.length;
    else if (e.key === 'Home') j = 0;
    else if (e.key === 'End') j = els.length - 1;
    else return;
    e.preventDefault();
    els[j].focus();
  });
  // relabel: the button names the current choice (Certainty: high and up), as the Symbol page's menu does
  const relabel = () => { const t = btn.querySelector('.gx-menu-bt'); if (t && p.text) t.textContent = p.text(); };
  const api = { root, button: btn, close, isOpen: () => open, refresh: () => { if (open) build(); }, relabel };
  return api;
}
