import { h, cx } from '../core/h.js';

const TONES = ['a', 'b', 'c', 'd', 'e'];

/** 'Ada Lovelace' -> 'AL'. */
export function initialsOf(name) {
  const parts = String(name || '').trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return '?';
  return ((parts[0][0] || '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase();
}

function toneOf(name) {
  let n = 0;
  for (const ch of String(name || '')) n = (n * 31 + ch.charCodeAt(0)) >>> 0;
  return TONES[n % TONES.length];
}

/**
 * Round initials badge.
 * @param {{name?: string, initials?: string, tone?: 'a'|'b'|'c'|'d'|'e', size?: 'md'|'lg'}} props
 *   tone defaults to a stable colour derived from `name`; `name` becomes the accessible name.
 */
export function Avatar({ name, initials, tone, size = 'md' } = {}) {
  const t = tone || toneOf(name || initials);
  return h('span', { class: cx('av', t !== 'a' && 'av-' + t, { lg: size === 'lg' }), role: 'img', aria: { label: name || initials } }, initials || initialsOf(name));
}

/**
 * Overlapping avatars.
 * @param {{people: {name: string, initials?: string, tone?: string}[], max?: number, label?: string}} props
 */
export function AvatarStack({ people = [], max = 4, label } = {}) {
  const shown = people.slice(0, max);
  const rest = people.length - shown.length;
  return h('span', { class: 'avs', role: 'group', aria: { label: label || people.map((p) => p.name).join(', ') } },
    shown.map((p) => Avatar(p)),
    rest > 0 ? h('span', { class: 'av av-more', aria: { label: rest + ' more' } }, '+' + rest) : null);
}
