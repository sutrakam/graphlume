import { h, cx } from '../core/h.js';

/**
 * White card with a 1 px border and 10 px radius.
 * @param {{pad?: boolean|'s', column?: boolean, clip?: boolean, as?: string, label?: string, href?: string, class?: string, id?: string}} props
 *   pad: true = 16 px padding, 's' = 12 px. column: flex column (use when it has a header and rows).
 *   label: accessible name (the card becomes a region). href: the whole card is a link.
 * @param {...any} kids
 */
export function Card(props = {}, ...kids) {
  const tag = props.href ? 'a' : props.as || (props.label ? 'section' : 'div');
  return h(tag, {
    class: cx('card', { pad: props.pad === true, 'pad-s': props.pad === 's', c: props.column, clip: props.clip }, props.class),
    id: props.id, href: props.href, aria: { label: props.label },
  }, ...kids);
}

/**
 * 48 px card header: a heading on the left, actions on the right.
 * @param {{title: string|Node, level?: 2|3, sub?: string, actions?: Node|Node[], lead?: Node}} props
 *   lead: a node drawn before the title inside the left cluster (for example a Chip). Heading level defaults to h2.
 *   sub: a short note. As in the mock, it sits on the right of the header when there are no actions, and
 *   beside the title when there are.
 */
export function CardHeader({ title, level = 2, sub, actions, lead } = {}) {
  const note = sub ? h('span', { class: 'sub sm card-h-sub', title: typeof sub === 'string' ? sub : undefined }, sub) : null;
  if (note && !actions) {
    return h('div', { class: 'card-h' },
      h('div', { class: 'card-h-title' }, h('h' + level, { class: 'h2' }, title), lead || null), note);
  }
  return h('div', { class: 'card-h' },
    h('div', { class: 'card-h-title' }, h('h' + level, { class: 'h2' }, title), lead || null, note),
    actions ? h('div', { class: 'card-h-actions' }, actions) : null);
}

/**
 * The pinned footer of a card: a count or a sentence on the left ("Showing 25 of 140."), actions on the right.
 * Put it as the last child of a column card; it sticks to the bottom (margin-top: auto) and is at least 48 px.
 * @param {{text: string|Node, class?: string}} props text: usually 'Showing n of N.'
 * @param {...Node} actions buttons, drawn on the right
 */
export function CardFoot({ text, class: cls } = {}, ...actions) {
  return h('div', { class: cx('card-foot', cls) }, h('span', { class: 'sub sm' }, text), actions.length ? h('div', { class: 'r ac g8' }, actions) : null);
}

/**
 * The standard screen wrapper: padding 24, gap 16 between direct children.
 * @param {{class?: string}} props
 * @param {...any} kids
 */
export function Page(props = {}, ...kids) {
  return h('div', { class: cx('page', props.class) }, ...kids);
}

/**
 * The screen heading. The router moves focus to this h1 on every navigation, so every screen renders one immediately.
 * @param {{title: string, sub?: string, actions?: Node|Node[]}} props
 */
export function PageHead({ title, sub, actions } = {}) {
  return h('div', { class: 'head' },
    h('div', { class: 'c' }, h('h1', { class: 'h1' }, title), sub ? h('p', { class: 'sub' }, sub) : null),
    actions ? h('div', { class: 'r ac g8' }, actions) : null);
}

/**
 * A figure with a caption: the "12 Callers" blocks. `tone: 'crit'` colours the figure red (always with a word).
 * @param {{value: string|number, label: string, tone?: 'crit', size?: 'med'|'big'}} props
 */
export function Stat({ value, label, tone, size = 'med' } = {}) {
  return h('div', { class: 'stat' }, h('span', { class: cx(size, { 'crit-ink': tone === 'crit' }) }, value), h('span', { class: 'sub sm' }, label));
}
