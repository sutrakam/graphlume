import { h, cx } from '../core/h.js';
import { icon } from '../core/icons.js';
import { uid } from '../core/a11y.js';

/**
 * Checkbox with a visible label. Click flips it, then calls onChange(next).
 * @param {{label: string, checked?: boolean, onChange?: (next: boolean) => void, disabled?: boolean, hideLabel?: boolean}} props
 *   hideLabel: keep the name for assistive tech but draw only the box.
 * @returns {HTMLElement & {box: HTMLButtonElement, setChecked(v: boolean): void}} a span wrapping role="checkbox" button and the label
 */
export function Checkbox({ label, checked = false, onChange, disabled, hideLabel } = {}) {
  let on = !!checked;
  const lid = uid('chk');
  const box = h('button', { class: cx('chk', { on }), type: 'button', role: 'checkbox', disabled, aria: { checked: on, labelledby: lid } });
  const text = h('span', { id: lid, class: hideLabel ? 'sr-only' : 'chk-label' }, label);
  const paint = () => {
    box.classList.toggle('on', on);
    box.setAttribute('aria-checked', String(on));
    while (box.firstChild) box.removeChild(box.firstChild);
    if (on) box.appendChild(icon('check'));
  };
  paint();
  box.addEventListener('click', () => { on = !on; paint(); if (onChange) onChange(on); });
  text.addEventListener('click', () => { if (!disabled) box.click(); });
  const el = h('span', { class: 'chk-row' }, box, text);
  el.box = box;
  el.setChecked = (v) => { on = !!v; paint(); };
  return el;
}
