import { h } from '../core/h.js';
import { describeError } from '../core/api.js';
import { Button } from './button.js';
import { icon } from '../core/icons.js';

/**
 * Something failed: what failed in plain words, the tool and arguments in a collapsed detail, and Retry.
 * @param {{error?: Error, title?: string, text?: string, tool?: string, args?: object, onRetry?: () => void}} props
 *   Pass `error` (the exception from ask()) and the words, tool and arguments are derived from it; title/text/tool/args override.
 */
export function ErrorState({ error, title, text, tool, args, onRetry } = {}) {
  const d = describeError(error);
  const t = tool || (error && error.tool);
  const a = args || (error && error.args);
  const lines = [];
  if (t) lines.push('tool: ' + t);
  if (a && Object.keys(a).length) lines.push('arguments: ' + JSON.stringify(a));
  if (error && error.status) lines.push('status: ' + error.status);
  if (error && error.message) lines.push('message: ' + error.message);
  return h('div', { class: 'err', role: 'alert' },
    h('div', { class: 'banner crit' }, icon('alert', { size: 's' }), h('span', { class: 'banner-body err-body' }, h('b', { class: 'err-title' }, title || d.title), h('span', { class: 'err-text' }, text || d.text))),
    lines.length ? h('details', { class: 'err-detail' }, h('summary', null, 'Details'), h('pre', null, lines.join('\n'))) : null,
    onRetry ? Button({ label: 'Retry', icon: 'refresh', size: 'sm', onClick: onRetry }) : null);
}
