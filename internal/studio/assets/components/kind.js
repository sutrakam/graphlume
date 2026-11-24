import { h, cx } from '../core/h.js';

const MAP = { fn: '', Go: '', rt: 'k-r', PR: 'k-r', T: 'k-t', pk: 'k-t', db: 'k-d', ev: 'k-e', TS: 'k-e', lib: 'k-f' };
const NAMES = { fn: 'Function', rt: 'Route', T: 'Type', db: 'Table', ev: 'Event', Go: 'Go', TS: 'TypeScript', PR: 'Pull request', pk: 'Package', lib: 'Library' };

/**
 * Small mono badge for what a thing is.
 * @param {{kind: 'fn'|'rt'|'T'|'db'|'ev'|'Go'|'TS'|'PR'|'pk'|'lib'|string, label?: string}} props label overrides the text
 */
export function Kind({ kind, label } = {}) {
  return h('span', { class: cx('kind', MAP[kind]), title: NAMES[kind] || undefined }, label ?? kind);
}
