import { h, cx } from '../core/h.js';

/** One grey bar. @param {{width?: string, height?: string}} props CSS lengths such as '70%' or '22px' */
export function Skeleton({ width = '100%', height } = {}) {
  return h('div', { class: 'sk', aria: { hidden: true }, style: { '--w': width, height } });
}

/**
 * A few lines of skeleton, announced once as "Loading".
 * @param {{widths?: string[], label?: string, class?: string}} props
 */
export function SkeletonLines({ widths = ['70%', '90%', '55%'], label = 'Loading', class: cls } = {}) {
  return h('div', { class: cx('sk-lines', cls), role: 'status', aria: { busy: true } },
    h('span', { class: 'sr-only' }, label),
    widths.map((w) => Skeleton({ width: w })));
}

/**
 * A list-sized loading state that shows NOTHING for the first 150 ms, then `rows` grey rows of the final layout (never a
 * spinner over empty space). role="status", aria-busy. `stop()` cancels the timers when the real content arrives first.
 * @param {{rows?: number, label?: string, slowNote?: string}} [props]
 *   slowNote: a sentence added after 4 s of waiting, so a long wait says so in words.
 * @returns {HTMLElement & {stop(): void}}
 */
export function DeferredSkeleton({ rows = 4, label = 'Loading', slowNote = '' } = {}) {
  const el = h('div', { class: 'defer', role: 'status', aria: { label, busy: true } });
  const t = setTimeout(() => {
    for (let i = 0; i < rows; i += 1) el.appendChild(h('div', { class: 'defer-row' }, Skeleton({ width: i % 2 ? '60%' : '80%', height: '12px' })));
  }, 150);
  const slow = slowNote ? setTimeout(() => el.appendChild(h('p', { class: 'sub sm' }, slowNote)), 4000) : 0;
  el.stop = () => { clearTimeout(t); clearTimeout(slow); };
  return el;
}
