import { h, cx } from '../core/h.js';
import { icon } from '../core/icons.js';

let host = null;
function region() {
  if (host && host.isConnected) return host;
  host = h('div', { class: 'toasts', role: 'region', aria: { label: 'Notifications', live: 'polite' } });
  document.body.appendChild(host);
  return host;
}

/**
 * One toast element (no timer, no mounting). Use toast() to show one.
 * @param {{message: string, tone?: 'default'|'ok'|'warn'|'crit', onClose?: () => void}} props
 */
export function Toast({ message, tone = 'default', onClose } = {}) {
  return h('div', { class: cx('toast', tone === 'default' ? '' : tone), role: 'status' },
    h('span', { class: 'toast-msg' }, message),
    h('button', { class: 'toast-x', type: 'button', aria: { label: 'Dismiss notification' }, on: { click: onClose } }, icon('close', { size: 's' })));
}

/**
 * Show a toast in the bottom-right region. Returns a function that dismisses it.
 * @param {string} message
 * @param {{tone?: 'default'|'ok'|'warn'|'crit', timeout?: number}} [opts] timeout in ms, 0 keeps it until dismissed (default 5000)
 */
export function toast(message, { tone = 'default', timeout = 5000 } = {}) {
  let timer = null;
  const dismiss = () => { clearTimeout(timer); if (el.parentNode) el.parentNode.removeChild(el); };
  const el = Toast({ message, tone, onClose: dismiss });
  region().appendChild(el);
  if (timeout) timer = setTimeout(dismiss, timeout);
  return dismiss;
}
