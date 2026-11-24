import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';

/**
 * Inline message.
 * @param {{tone?: 'warn'|'info'|'crit'|'ok', title?: string, icon?: string|false, actions?: Node[], live?: boolean, role?: string, class?: string}} props
 * @param {...any} kids body text or nodes
 * Roles: role="status" (polite) for every tone. A crit banner is role="alert" (interrupts a screen reader) ONLY when you pass
 * `live: true`, for one that APPEARS after the page has rendered (a failed save, a lost connection); a crit banner that is
 * part of the page when it loads must not interrupt. `role` overrides both (pass 'none' for a plain region).
 */
export function Banner(props = {}, ...kids) {
  const { tone = 'warn', title, actions } = props;
  const ic = props.icon === false ? null : makeIcon(props.icon || (tone === 'ok' ? 'check' : 'alert'), { size: 's' });
  const role = props.role === 'none' ? undefined : props.role || (tone === 'crit' && props.live ? 'alert' : 'status');
  return h('div', { class: cx('banner', tone === 'warn' ? '' : tone, props.class), role },
    ic,
    h('span', { class: 'banner-body' }, title ? h('b', null, title) : null, ...kids),
    actions && actions.length ? h('span', { class: 'banner-actions' }, actions) : null);
}
