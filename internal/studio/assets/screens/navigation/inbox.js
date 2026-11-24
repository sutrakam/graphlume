// The inbox popover, opened from the bell in the top bar. Alerts, mentions and digests need the events backend,
// which this server does not have: the popover says so in one line and offers the one thing that works, the settings link.
import { h } from '../../core/h.js';
import { Button, NotAvailable } from '../../components/index.js';

/**
 * @param {{anchor: HTMLElement, onClose: () => void}} props
 * @returns {{el: HTMLElement, close: (refocus?: boolean) => void}}
 */
export function Inbox({ anchor, onClose }) {
  let closed = false;
  const closeBtn = Button({ label: 'Close inbox', icon: 'close', iconOnly: true, variant: 'ghost', size: 'sm', onClick: () => close(true) });
  const el = h('section', { class: 'card c float nv-inbox', role: 'dialog', aria: { label: 'Inbox' } },
    h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, 'Inbox'), closeBtn),
    h('div', { class: 'nv-inbox-body' }, NotAvailable({ feature: 'Alerts, mentions and digests', enabledBy: 'Turns on when the server provides the events backend.', center: true })),
    h('div', { class: 'card-h nv-inbox-foot' }, h('span', { class: 'sub sm' }, 'Choose what to be told about'), Button({ label: 'Notification settings', size: 'sm', href: '#/settings/notifications', onClick: () => setTimeout(() => close(false), 0) })));
  const rect = anchor.getBoundingClientRect();
  el.style.setProperty('--top', Math.max(64, Math.round(rect.bottom + 8)) + 'px');
  el.style.setProperty('--right', Math.max(0, Math.round(window.innerWidth - rect.right)) + 'px');

  const onOutside = (e) => { if (!el.contains(e.target) && !anchor.contains(e.target)) close(false); };
  const onKey = (e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(true); } };
  const onFocusOut = (e) => { if (e.relatedTarget && !el.contains(e.relatedTarget) && !anchor.contains(e.relatedTarget)) close(false); };
  const onHash = () => close(false);

  function close(refocus) {
    if (closed) return;
    closed = true;
    document.removeEventListener('pointerdown', onOutside, true);
    document.removeEventListener('keydown', onKey, true);
    window.removeEventListener('hashchange', onHash);
    if (el.parentNode) el.parentNode.removeChild(el);
    anchor.setAttribute('aria-expanded', 'false');
    if (refocus && anchor.isConnected) anchor.focus();
    onClose();
  }

  document.body.appendChild(el);
  anchor.setAttribute('aria-expanded', 'true');
  anchor.setAttribute('aria-haspopup', 'dialog');
  document.addEventListener('pointerdown', onOutside, true);
  document.addEventListener('keydown', onKey, true);
  window.addEventListener('hashchange', onHash);
  el.addEventListener('focusout', onFocusOut);
  closeBtn.focus();
  return { el, close };
}

