import { h, cx } from '../core/h.js';

/**
 * On/off switch. Click flips it, then calls onChange(next). Works uncontrolled; call el.setChecked(v) to set it from outside.
 * @param {{label: string, checked?: boolean, onChange?: (next: boolean) => void, disabled?: boolean, id?: string}} props
 *   label is the accessible name (visible text next to it is the caller's job).
 * @returns {HTMLButtonElement & {setChecked(v: boolean): void}}
 */
export function Toggle({ label, checked = false, onChange, disabled, id } = {}) {
  let on = !!checked;
  const el = h('button', { class: cx('tog', { on }), type: 'button', role: 'switch', id, disabled, aria: { checked: on, label } });
  const paint = () => { el.classList.toggle('on', on); el.setAttribute('aria-checked', String(on)); };
  el.addEventListener('click', () => { on = !on; paint(); if (onChange) onChange(on); });
  el.setChecked = (v) => { on = !!v; paint(); };
  return el;
}
