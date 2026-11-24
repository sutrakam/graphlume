import { h, cx } from '../core/h.js';

/**
 * Horizontal bar. The width is set through the --w custom property from script.
 * @param {{value?: number, max?: number, tone?: 'acc'|'ok'|'warn'|'crit', size?: 'md'|'lg', label: string,
 *   progress?: boolean, segments?: {value: number, tone?: string, label?: string}[]}} props
 *   label is the accessible name. progress: true uses role="progressbar" (something is loading), otherwise role="meter".
 *   segments draws a stacked bar (for example the certainty mix); each value is a share of `max`.
 */
export function Meter({ value = 0, max = 100, tone = 'acc', size = 'md', label, progress = false, segments } = {}) {
  const pct = (v) => Math.max(0, Math.min(100, max ? (v / max) * 100 : 0));
  const total = segments ? segments.reduce((a, s) => a + s.value, 0) : value;
  const bars = segments
    ? segments.map((s) => h('i', { class: s.tone && s.tone !== 'acc' ? s.tone : '', title: s.label, style: { '--w': pct(s.value) + '%' } }))
    : [h('i', { class: tone === 'acc' ? '' : tone, style: { '--w': pct(value) + '%' } })];
  return h('div', {
    class: cx('bar', { l: size === 'lg' }),
    role: progress ? 'progressbar' : 'meter',
    aria: { label, valuemin: 0, valuemax: max, valuenow: Math.round(total * 10) / 10 },
  }, bars);
}
