import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';
import { uid } from '../core/a11y.js';

/**
 * Text input. Always has an accessible name: pass `label` (hidden by default; showLabel draws it above).
 * @param {{label: string, value?: string, placeholder?: string, icon?: string, type?: string, name?: string, id?: string,
 *   onInput?: (value: string, e: Event) => void, onEnter?: (value: string) => void, kbd?: string, focused?: boolean,
 *   showLabel?: boolean, disabled?: boolean, multiline?: boolean, rows?: number, class?: string}} props
 *   focused: draws the focus ring (for the gallery); real focus draws it automatically.
 *   multiline: a <textarea> (`rows` lines tall, default 3, 20 px each) instead of the 32 px single line; Enter adds a line and
 *   onEnter fires on Cmd/Ctrl+Enter. `type` and `icon` do not apply.
 * @returns {HTMLElement & {input: HTMLInputElement|HTMLTextAreaElement}} a .inp wrapper (or a .field when showLabel)
 */
export function Input(props = {}) {
  const { label, value, placeholder, icon, type = 'text', name, kbd, focused, showLabel, disabled, multiline, rows = 3, onInput, onEnter } = props;
  const id = props.id || uid('in');
  const input = multiline
    ? h('textarea', { id, name, value, placeholder, disabled, rows, aria: { label: showLabel ? undefined : label } })
    : h('input', { type, id, name, value, placeholder, disabled, aria: { label: showLabel ? undefined : label } });
  if (onInput) input.addEventListener('input', (e) => onInput(input.value, e));
  if (onEnter) input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (!multiline || e.metaKey || e.ctrlKey)) onEnter(input.value); });
  const wrap = h('div', { class: cx('inp', { foc: focused, multi: multiline }, showLabel ? '' : props.class) },
    icon && !multiline ? makeIcon(icon, { size: 's' }) : null, input, kbd ? h('span', { class: 'kbd' }, kbd) : null);
  wrap.input = input;
  if (!showLabel) return wrap;
  const field = h('div', { class: cx('field', props.class) }, h('label', { class: 'lbl', for: id }, label), wrap);
  field.input = input;
  return field;
}
