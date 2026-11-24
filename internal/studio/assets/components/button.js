import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';

/**
 * Button or link-button.
 * @param {{label?: string, icon?: string|Node, iconOnly?: boolean, variant?: 'default'|'primary'|'ghost'|'danger',
 *   size?: 'md'|'sm', href?: string, onClick?: (e: Event) => void, disabled?: boolean, wide?: boolean,
 *   type?: string, pressed?: boolean, ariaLabel?: string, title?: string, class?: string, id?: string}} props
 * @param {...any} kids extra content after the label
 */
export function Button(props = {}, ...kids) {
  const { label, icon, iconOnly, variant = 'default', size = 'md', href, onClick, disabled, wide, type = 'button', pressed, ariaLabel, title } = props;
  const cls = cx('btn', {
    pri: variant === 'primary', ghost: variant === 'ghost', dng: variant === 'danger',
    sm: size === 'sm', ico: iconOnly, wide,
  }, props.class);
  const ic = typeof icon === 'string' ? makeIcon(icon, { size: size === 'sm' ? 's' : undefined }) : icon;
  const name = ariaLabel || (iconOnly ? label : undefined);
  const content = [ic, iconOnly ? null : label, ...kids];
  if (href) {
    return h('a', { class: cls, href, id: props.id, title, aria: { label: name, pressed }, on: { click: onClick } }, ...content);
  }
  return h('button', { class: cls, type, id: props.id, disabled, title, aria: { label: name, pressed: pressed === undefined ? undefined : !!pressed }, on: { click: onClick } }, ...content);
}
