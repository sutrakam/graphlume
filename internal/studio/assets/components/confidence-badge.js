import { h, cx } from '../core/h.js';

/** The four certainty grades: word, class, and the one-line meaning from the mock. */
export const CONFIDENCE = {
  exact: { word: 'Exact', cls: 'ex', meaning: 'Proved by the compiler. Safe to rely on.' },
  high: { word: 'High', cls: 'hi', meaning: 'Strong match. Rarely wrong.' },
  medium: { word: 'Medium', cls: 'me', meaning: 'Likely. Worth a quick look.' },
  low: { word: 'Low', cls: 'lo', meaning: 'A name match only. Verify it.' },
};

/** Normalise 'Exact', 'EXACT', 'exact' ... to a key of CONFIDENCE; unknown values give 'low'. */
export function gradeKey(grade) {
  const k = String(grade || '').trim().toLowerCase();
  return CONFIDENCE[k] ? k : 'low';
}

/**
 * Certainty badge: its own colour, shape and word, so colour is never the only signal.
 * @param {{grade: 'exact'|'high'|'medium'|'low'|string, title?: string}} props
 */
export function ConfidenceBadge({ grade, title } = {}) {
  const g = CONFIDENCE[gradeKey(grade)];
  return h('span', { class: cx('cf', g.cls), title: title || g.meaning }, h('i', { aria: { hidden: true } }), g.word);
}
