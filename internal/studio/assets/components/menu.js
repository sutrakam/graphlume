import { h } from '../core/h.js';
import { icon } from '../core/icons.js';
import { uid } from '../core/a11y.js';

/**
 * A button that opens a small menu of mutually exclusive choices (aria menuitemradio).
 * Arrow keys, Home/End and Esc work; Esc and an outside click close it and focus returns to the button.
 * @param {{label: string, value: string, items: {id: string, label: string, hint?: string}[], onPick: (id: string) => void, buttonText: (item: any) => string}} p
 */
export function Menu({ label, value, items, onPick, buttonText }) {
  const id = uid('menu');
  let current = value;
  let open = false;
  const current0 = () => items.find((i) => i.id === current) || items[0];
  const btn = h('button', { class: 'btn sm', type: 'button', id: id + '-btn', aria: { haspopup: 'menu', expanded: false, controls: id } },
    h('span', { class: 'menu-text' }, buttonText(current0())), icon('chevronDown', { size: 's' }));
  const opts = items.map((it) => h('button', {
    type: 'button', role: 'menuitemradio', class: 'menu-i', data: { id: it.id }, aria: { checked: it.id === current }, tabindex: -1,
    on: { click: () => pick(it.id) },
  }, h('span', { class: 'menu-check' }, it.id === current ? icon('check', { size: 's' }) : null), h('span', { class: 'c' }, h('span', null, it.label), it.hint ? h('span', { class: 'sub sm' }, it.hint) : null)));
  const pop = h('div', { class: 'menu', id, role: 'menu', hidden: true, aria: { label, labelledby: undefined } }, opts);
  const wrap = h('div', { class: 'menu-wrap' }, btn, pop);

  function setOpen(next, focusItem) {
    open = next;
    pop.hidden = !next;
    btn.setAttribute('aria-expanded', String(next));
    if (next) {
      const on = opts.find((o) => o.getAttribute('aria-checked') === 'true') || opts[0];
      if (focusItem !== false) on.focus();
      document.addEventListener('mousedown', outside, true);
      document.addEventListener('focusin', outside, true);
    } else {
      document.removeEventListener('mousedown', outside, true);
      document.removeEventListener('focusin', outside, true);
    }
  }
  function outside(e) { if (!wrap.contains(e.target)) setOpen(false); }
  function pick(next) {
    current = next;
    opts.forEach((o, i) => {
      const on = items[i].id === next;
      o.setAttribute('aria-checked', String(on));
      o.querySelector('.menu-check').replaceChildren(...(on ? [icon('check', { size: 's' })] : []));
    });
    btn.querySelector('.menu-text').textContent = buttonText(current0());
    setOpen(false);
    btn.focus();
    onPick(next);
  }
  btn.addEventListener('click', () => setOpen(!open));
  btn.addEventListener('keydown', (e) => { if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); setOpen(true); } });
  pop.addEventListener('keydown', (e) => {
    const i = opts.indexOf(document.activeElement);
    const go = (n) => { e.preventDefault(); opts[(n + opts.length) % opts.length].focus(); };
    if (e.key === 'ArrowDown') go(i + 1);
    else if (e.key === 'ArrowUp') go(i - 1);
    else if (e.key === 'Home') go(0);
    else if (e.key === 'End') go(opts.length - 1);
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setOpen(false); btn.focus(); } else if (e.key === 'Tab') setOpen(false);
  });
  wrap.setValue = (v) => { current = v; btn.querySelector('.menu-text').textContent = buttonText(current0()); opts.forEach((o, i) => o.setAttribute('aria-checked', String(items[i].id === v))); };
  wrap.destroy = () => { document.removeEventListener('mousedown', outside, true); document.removeEventListener('focusin', outside, true); };
  return wrap;
}
