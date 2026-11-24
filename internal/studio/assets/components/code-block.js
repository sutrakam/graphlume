import { h, cx } from '../core/h.js';

const TOKEN = { kw: 'tk-kw', fx: 'tk-fx', str: 'tk-st', cm: 'tk-cm', ty: 'tk-ty' };

/** Spans of a line: a string, or [token, text] pairs where token is kw, fx, str, cm or ty. */
export function spansOf(spans) {
  if (spans === null || spans === undefined) return [];
  return [].concat(spans).map((s) => (Array.isArray(s) ? h('span', { class: TOKEN[s[0]] }, s[1]) : s));
}

/** The text of a line in ONE flex item: .cl is a flex row, and a space between two flex items (or at the edge of a text item) is dropped. */
export function codeText(spans) { return h('span', { class: 'ct' }, ...spansOf(spans)); }

/**
 * Read-only source listing.
 * @param {{label: string, lines: {n?: number, spans: (string|[string,string])[]|string, hl?: boolean}[], class?: string}} props
 *   label is the accessible name (for example "Source of PaymentService.Capture").
 *   Each line: n (line number), spans (plain string or mixed strings and [token, text]), hl (highlight).
 *   Without `class` the block keeps its full height in a flex column; with one, the caller sizes it (flex: 1; min-height: 0 to scroll).
 */
export function CodeBlock({ label, lines = [], class: cls } = {}) {
  // A block placed in a column of fixed height would otherwise shrink below its content and clip its last line (a scroll
  // container's minimum height is 0). A caller that wants it to fill and scroll passes its own class and sizes it.
  return h('div', { class: cx('code', cls || 'code-fit'), role: 'region', tabindex: 0, aria: { label } },
    lines.map((l) => h('div', { class: cx('cl', { hl: l.hl }) },
      h('span', { class: 'ln', aria: { hidden: true } }, l.n ?? ''), codeText(l.spans))));
}
