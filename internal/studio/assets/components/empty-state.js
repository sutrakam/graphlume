import { h, cx } from '../core/h.js';
import { icon as makeIcon } from '../core/icons.js';
import { Button } from './button.js';

/**
 * Nothing to show yet: one sentence on why, one action to fix it.
 * @param {{caption?: string, icon?: string, title: string, text?: string, action?: {label: string, href?: string, onClick?: () => void},
 *   center?: boolean, card?: boolean, headingLevel?: 2|3}} props
 *   caption: the small uppercase label above (for example "Nothing yet"). center: centred, for filling a whole panel.
 *   card: fixed 196 px height with the action pinned to the bottom (the Accessibility board layout).
 *   The title is a heading (h2 by default) so screen readers can find it.
 */
export function EmptyState({ caption, icon = 'logo', title, text, action, center, card, headingLevel = 2 } = {}) {
  return h('div', { class: cx('empty', { center, 'empty-card': card }) },
    caption ? h('span', { class: 'lbl' }, caption) : null,
    h('span', { class: 'ico-b acc' }, makeIcon(icon)),
    h('h' + headingLevel, { class: 'h3' }, title),
    text ? h('p', { class: 'sub sm' }, text) : null,
    action ? h('div', { class: 'empty-act' }, Button({ label: action.label, href: action.href, onClick: action.onClick, variant: 'primary', size: 'sm' })) : null);
}

/**
 * "Not available on this server": the panel for a feature whose backend is missing. Plain and calm, never an error.
 * @param {{feature?: string, enabledBy: string, center?: boolean, card?: boolean}} props
 *   enabledBy: ONE line saying what turns it on, in plain words (for example "Turns on when the index includes folder roll-ups.").
 *   feature: optional caption naming the feature.
 */
export function NotAvailable({ feature, enabledBy, center, card } = {}) {
  return EmptyState({ caption: feature, icon: 'settings', title: 'Not available on this server', text: enabledBy, center, card });
}

/** Placeholder for a route whose screen file does not exist yet. */
export function NotBuilt({ name } = {}) {
  return EmptyState({ caption: name, icon: 'logo', title: 'This screen is not built yet', text: 'It is part of Studio and will appear here once it ships.', action: { label: 'Back to Overview', href: '#/' }, center: true });
}
