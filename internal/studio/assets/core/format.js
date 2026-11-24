// Formatting helpers. Rules come from section 8 of the implementation plan.

const nf = () => new Intl.NumberFormat('en-US');

/** 12481 -> '12,481'. Non-numbers give an en dash. */
export function number(n) {
  if (n === null || n === undefined || n === '' || Number.isNaN(Number(n))) return '–';
  return nf().format(Number(n));
}

/** Dense columns only: under 1,000 exact, otherwise 1.0k, 12.5k, 1.2M. Put the exact figure in a title. */
export function compact(n) {
  if (n === null || n === undefined || Number.isNaN(Number(n))) return '–';
  const v = Number(n);
  const a = Math.abs(v);
  if (a < 1000) return nf().format(v);
  if (a < 1e6) return (v / 1e3).toFixed(1) + 'k';
  return (v / 1e6).toFixed(1) + 'M';
}

/** plural(1, 'caller') -> '1 caller'; plural(12, 'caller') -> '12 callers'. */
export function plural(n, word, pluralWord) {
  return number(n) + ' ' + (Number(n) === 1 ? word : pluralWord || word + 's');
}

/** 0.624 -> '62%'. */
export function percent(fraction, digits = 0) {
  if (fraction === null || fraction === undefined || Number.isNaN(Number(fraction))) return '–';
  return (Number(fraction) * 100).toFixed(digits) + '%';
}

const toDate = (d) => (d instanceof Date ? d : new Date(d));

/** 'just now', '2 min ago', '3 hours ago' under 24 hours, then 'Nov 24, 2026'. */
export function relativeTime(when, now = Date.now()) {
  const d = toDate(when);
  const t = d.getTime();
  if (Number.isNaN(t)) return '';
  const secs = Math.round((Number(now instanceof Date ? now.getTime() : now) - t) / 1000);
  if (secs < 0) return 'in the future';
  if (secs < 45) return 'just now';
  const mins = Math.round(secs / 60);
  if (mins < 60) return mins + ' min ago';
  const hours = Math.round(mins / 60);
  if (hours < 24) return hours + (hours === 1 ? ' hour ago' : ' hours ago');
  return new Intl.DateTimeFormat('en-US', { year: 'numeric', month: 'short', day: 'numeric' }).format(d);
}

/** Exact time for a title attribute: 'Nov 24, 2026, 2:44 PM'. */
export function exactTime(when) {
  const d = toDate(when);
  if (Number.isNaN(d.getTime())) return '';
  return new Intl.DateTimeFormat('en-US', { year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }).format(d);
}

/** Split a path after each separator so it can wrap there: 'a/b/c.go' -> ['a/', 'b/', 'c.go']. */
export function breakPath(path) {
  const s = String(path ?? '');
  const out = s.match(/[^/\\]+[/\\]?|[/\\]/g);
  return out || [];
}

/** Path as DOM: segments with <wbr> after each separator, so long paths wrap at '/' and never mid-word. */
export function pathNodes(path) {
  const parts = breakPath(path);
  const out = [];
  parts.forEach((p, i) => {
    out.push(document.createTextNode(p));
    if (i < parts.length - 1) out.push(document.createElement('wbr'));
  });
  return out;
}

/** 'file.go:142' style location. */
export function fileLine(file, line) {
  return line ? file + ':' + line : file;
}
