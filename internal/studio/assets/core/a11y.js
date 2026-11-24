// Accessibility helpers: live region announcements, focus management.
import { h } from './h.js';

let polite = null;
let assertive = null;

function region(kind) {
  const existing = kind === 'assertive' ? assertive : polite;
  if (existing && existing.isConnected) return existing;
  const el = h('div', { class: 'sr-only', role: kind === 'assertive' ? 'alert' : 'status', aria: { live: kind, atomic: 'true' } });
  document.body.appendChild(el);
  if (kind === 'assertive') assertive = el; else polite = el;
  return el;
}

/** Say something to screen readers without moving focus. */
export function announce(message, { assertive: loud = false } = {}) {
  const el = region(loud ? 'assertive' : 'polite');
  el.textContent = '';
  // a changed text node is what triggers the announcement
  setTimeout(() => { el.textContent = String(message); }, 30);
}

/** Move focus to the screen heading (or the container) after navigation. Returns the focused element. */
export function focusHeading(root) {
  const target = (root && root.querySelector('h1')) || root;
  if (!target) return null;
  if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1');
  target.focus({ preventScroll: true });
  return target;
}

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** Focusable descendants in DOM order. */
export function focusables(root) {
  return [...root.querySelectorAll(FOCUSABLE)].filter((el) => !el.hasAttribute('hidden') && el.getAttribute('aria-hidden') !== 'true');
}

/** Keep Tab inside `root`. Returns a function that removes the trap. */
export function trapFocus(root) {
  const onKey = (e) => {
    if (e.key !== 'Tab') return;
    const list = focusables(root);
    if (!list.length) { e.preventDefault(); return; }
    const first = list[0];
    const last = list[list.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  };
  root.addEventListener('keydown', onKey);
  return () => root.removeEventListener('keydown', onKey);
}

/** Remember the focused element; the returned function puts focus back on it. */
export function rememberFocus() {
  const el = document.activeElement;
  return () => { if (el && el.isConnected && typeof el.focus === 'function') el.focus(); };
}

let counter = 0;
/** A unique id for aria-labelledby and aria-controls wiring. */
export function uid(prefix = 'id') { counter += 1; return prefix + '-' + counter; }

/** Roving tabindex helper: arrow keys move focus between `items` (elements) inside `container`. */
export function rovingKeys(container, getItems, { orientation = 'horizontal', onMove } = {}) {
  container.addEventListener('keydown', (e) => {
    const prev = orientation === 'horizontal' ? 'ArrowLeft' : 'ArrowUp';
    const next = orientation === 'horizontal' ? 'ArrowRight' : 'ArrowDown';
    if (![prev, next, 'Home', 'End'].includes(e.key)) return;
    const items = getItems();
    const i = items.indexOf(document.activeElement);
    if (i < 0) return;
    let j = i;
    if (e.key === prev) j = (i - 1 + items.length) % items.length;
    else if (e.key === next) j = (i + 1) % items.length;
    else if (e.key === 'Home') j = 0;
    else j = items.length - 1;
    e.preventDefault();
    items[j].focus();
    if (onMove) onMove(items[j], j);
  });
}
