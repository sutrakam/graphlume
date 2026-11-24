// A small pop-up menu anchored under a button: Sort by, and the sibling-folder dropdown of the scope bar.
// role="menu" with menuitem / menuitemradio children. Up/Down/Home/End move, Enter or Space chooses, Esc closes and
// returns focus to the button, a click elsewhere closes. One menu is open at a time.
import { h } from '../../core/h.js';
import { uid } from '../../core/a11y.js';
import { icon } from '../../core/icons.js';

let openMenuHandle = null;

/**
 * @param {{anchor: HTMLElement, label: string, items: {id: string, label: string, href?: string, checked?: boolean, mono?: boolean, current?: boolean, onSelect?: () => void}[],
 *   radio?: boolean, align?: 'left'|'right', empty?: string, onClose?: () => void}} props
 *   radio: items are mutually exclusive choices (menuitemradio with a check). Items with href are links (menuitem).
 * @returns {{close: () => void, el: HTMLElement}}
 */
export function openMenu({ anchor, label, items, radio = false, align = 'left', empty, onClose }) {
  if (openMenuHandle) openMenuHandle.close();
  const id = uid('fo-menu');
  const nodes = items.map((it) => {
    const kids = [h('span', { class: it.mono ? 'mono f1 ell' : 'f1 ell' }, it.label), radio && it.checked ? icon('check', { size: 's' }) : null];
    if (it.href) {
      return h('a', { class: 'fo-mi', role: 'menuitem', href: it.href, tabindex: -1, aria: { current: it.current ? 'true' : undefined }, title: it.label, on: { click: () => close(false) } }, ...kids);
    }
    return h('button', { class: 'fo-mi', type: 'button', role: radio ? 'menuitemradio' : 'menuitem', tabindex: -1, aria: { checked: radio ? !!it.checked : undefined }, on: { click: () => { close(true); if (it.onSelect) it.onSelect(); } } }, ...kids);
  });
  const el = h('div', { class: 'fo-menu float', id, role: 'menu', aria: { label } }, nodes.length ? nodes : h('span', { class: 'sub sm fo-menu-empty' }, empty || 'Nothing to pick.'));
  const rect = anchor.getBoundingClientRect();
  el.style.setProperty('--top', Math.round(rect.bottom + 4) + 'px');
  if (align === 'right') el.style.setProperty('--right', Math.max(0, Math.round(window.innerWidth - rect.right)) + 'px');
  else el.style.setProperty('--left', Math.round(rect.left) + 'px');
  if (align === 'right') el.classList.add('fo-menu-r');

  let closed = false;
  function close(refocus = true) {
    if (closed) return;
    closed = true;
    document.removeEventListener('pointerdown', onOutside, true);
    document.removeEventListener('keydown', onKey, true);
    window.removeEventListener('hashchange', onHash);
    if (el.parentNode) el.parentNode.removeChild(el);
    anchor.setAttribute('aria-expanded', 'false');
    if (openMenuHandle && openMenuHandle.el === el) openMenuHandle = null;
    if (refocus && anchor.isConnected) anchor.focus();
    if (onClose) onClose();
  }
  const onOutside = (e) => { if (!el.contains(e.target) && !anchor.contains(e.target)) close(false); };
  const onHash = () => close(false);
  const onKey = (e) => {
    if (!el.contains(document.activeElement) && e.key !== 'Escape') return;
    const list = [...el.querySelectorAll('[role^="menuitem"]')];
    const i = list.indexOf(document.activeElement);
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); list[(i + 1) % list.length].focus(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); list[(i - 1 + list.length) % list.length].focus(); }
    else if (e.key === 'Home') { e.preventDefault(); list[0].focus(); }
    else if (e.key === 'End') { e.preventDefault(); list[list.length - 1].focus(); }
    else if (e.key === 'Tab') close(false);
  };
  document.body.appendChild(el);
  anchor.setAttribute('aria-expanded', 'true');
  anchor.setAttribute('aria-haspopup', 'menu');
  anchor.setAttribute('aria-controls', id);
  document.addEventListener('pointerdown', onOutside, true);
  document.addEventListener('keydown', onKey, true);
  window.addEventListener('hashchange', onHash);
  const first = el.querySelector('[aria-checked="true"], [aria-current="true"]') || el.querySelector('[role^="menuitem"]');
  if (first) { first.focus(); first.scrollIntoView({ block: 'nearest' }); }
  openMenuHandle = { close, el };
  return { close, el };
}
