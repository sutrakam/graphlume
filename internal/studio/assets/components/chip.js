import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';

/**
 * Small pill.
 * @param {{label?: string, tone?: 'default'|'acc'|'ok'|'warn'|'crit'|'line', icon?: string, title?: string, fit?: boolean, class?: string}} props
 * @param {...any} kids
 */
export function Chip(props = {}, ...kids) {
  const { label, tone = 'default', icon, title, fit } = props;
  const toneCls = tone === 'default' ? '' : tone;
  return h('span', { class: cx('chip', toneCls, { fit }, props.class), title }, icon ? makeIcon(icon, { size: 's' }) : null, label, ...kids);
}
