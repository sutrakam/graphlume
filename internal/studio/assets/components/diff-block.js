import { h, cx } from '../core/h.js';
import { codeText } from './code-block.js';

const SIGN = { add: '+', del: '−', ctx: '' };
const SIGN_WORD = { add: 'added', del: 'removed', ctx: '' };

/**
 * Unified diff listing. The sign is real text and each changed line has a hidden word, so colour is never the only signal.
 * @param {{label: string, lines: {kind: 'add'|'del'|'ctx', n?: number, spans: (string|[string,string])[]|string}[], class?: string}} props
 */
export function DiffBlock({ label, lines = [], class: cls } = {}) {
  return h('div', { class: cx('code', 'diff', cls), role: 'region', tabindex: 0, aria: { label } },
    lines.map((l) => h('div', { class: cx('cl', l.kind) },
      h('span', { class: 'ln', aria: { hidden: true } }, l.n ?? ''),
      h('span', { class: 'sign', aria: { hidden: true } }, SIGN[l.kind] || ''),
      SIGN_WORD[l.kind] ? h('span', { class: 'sr-only' }, SIGN_WORD[l.kind] + ': ') : null,
      codeText(l.spans))));
}
