// Parsers and query builders for the search and commands overlay. Pure functions: unit-tested in tests/studio/unit/palette.test.js.
import { parseTable, toolItems } from '../overview/parse.js';

/** Escape a user's text for a SQL LIKE pattern inside single quotes (used with ESCAPE '\'). */
export function escapeLike(s) {
  return String(s).replace(/\\/g, '\\\\').replace(/%/g, '\\%').replace(/_/g, '\\_').replace(/'/g, "''");
}

const NOT_SYMBOLS = "'column','configuration','dependency','endpoint','event','file','package','table','variable','constant'";

/** SQL (for the `graph` tool) that finds definitions whose name or qualified name contains `q`, best match first. */
export function symbolSql(q, limit = 8) {
  const e = escapeLike(q.trim());
  return "SELECT s.name AS name, s.fqn AS fqn, s.kind AS kind, f.path AS path, s.start_line AS line, s.signature AS signature, s.doc AS doc FROM symbols s JOIN files f ON f.id = s.file_id"
    + " WHERE s.kind NOT IN (" + NOT_SYMBOLS + ") AND (s.name LIKE '%" + e + "%' ESCAPE '\\' OR s.fqn LIKE '%" + e + "%' ESCAPE '\\')"
    + " ORDER BY (lower(s.name) = lower('" + e + "')) DESC, (s.name LIKE '" + e + "%' ESCAPE '\\') DESC, length(s.name), s.name, f.path LIMIT " + limit;
}

/** Literal for SQL inside single quotes (no LIKE escaping). */
const lit = (s) => "'" + String(s).replace(/'/g, "''") + "'";

/** 'handl' -> ['handl', 'Handl', 'HANDL']: the spellings a name that starts with what was typed is likely to have. */
export function caseVariants(q) {
  const t = String(q || '').trim();
  if (!t) return [];
  const lower = t.toLowerCase();
  return [...new Set([t, lower, lower[0].toUpperCase() + lower.slice(1), t.toUpperCase()])];
}

/** The first string after every string that starts with `p` (for a range scan): 'handl' -> 'handm'. */
export function prefixEnd(p) {
  const last = p.charCodeAt(p.length - 1);
  return p.slice(0, -1) + String.fromCharCode(last + 1);
}

/**
 * SQL for definitions whose name STARTS with `q` (in the usual spellings), answered from the (index_run_id, name) index as a
 * few range scans: milliseconds on a large index, where a "contains" scan reads every name. Best match first.
 */
export function symbolPrefixSql(q, limit = 8) {
  const ranges = caseVariants(q).map((v) => '(s.name >= ' + lit(v) + ' AND s.name < ' + lit(prefixEnd(v)) + ')').join(' OR ');
  if (!ranges) return '';
  // the inner lookup walks the index in name order and stops at 200 definitions, so a short prefix that matches
  // thousands of names costs no more than one that matches ten; the outer query ranks those
  return "SELECT s.name AS name, s.fqn AS fqn, s.kind AS kind, f.path AS path, s.start_line AS line, s.signature AS signature, s.doc AS doc FROM symbols s JOIN files f ON f.id = s.file_id"
    + ' WHERE s.id IN (SELECT id FROM symbols WHERE index_run_id IN (SELECT id FROM index_runs) AND (' + ranges.replace(/s\.name/g, 'name') + ') AND kind NOT IN (' + NOT_SYMBOLS + ') LIMIT 200)'
    + ' ORDER BY (lower(s.name) = lower(' + lit(String(q).trim()) + ')) DESC, length(s.name), s.name, f.path LIMIT ' + limit;
}

/**
 * SQL for definitions whose name CONTAINS `q` (or, when `q` has a dot or colon, whose qualified name does). Reads the name
 * index only (no table rows) and stops at the first 400 matches, so it is bounded; it is asked only when the prefix lookup
 * did not fill the list.
 */
export function symbolContainsSql(q, limit = 8) {
  const e = escapeLike(q.trim());
  const col = /[.:]/.test(q) ? 'fqn' : 'name';
  return "SELECT s.name AS name, s.fqn AS fqn, s.kind AS kind, f.path AS path, s.start_line AS line, s.signature AS signature, s.doc AS doc FROM symbols s JOIN files f ON f.id = s.file_id"
    + " WHERE s.id IN (SELECT id FROM symbols WHERE index_run_id IN (SELECT id FROM index_runs) AND " + col + " LIKE '%" + e + "%' ESCAPE '\\' AND kind NOT IN (" + NOT_SYMBOLS + ') LIMIT 400)'
    + ' ORDER BY (lower(s.name) = lower(' + lit(q.trim()) + ")) DESC, (lower(s.name) LIKE lower('" + e + "%') ESCAPE '\\') DESC, length(s.name), s.name, f.path LIMIT " + limit;
}

/** Rows of two lookups in order, each definition once (by qualified name, path and line), at most `limit`. */
export function mergeSymbolRows(first, second, limit = 8) {
  const seen = new Set();
  const out = [];
  for (const r of [...(first || []), ...(second || [])]) {
    const k = r.fqn + '\u0000' + r.path + '\u0000' + r.line;
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(r);
    if (out.length >= limit) break;
  }
  return out;
}

/** SQL for files whose path contains `q`. */
export function filesSql(q, limit = 6) {
  const e = escapeLike(q.trim());
  return "SELECT path AS path, language AS language FROM files WHERE path LIKE '%" + e + "%' ESCAPE '\\' ORDER BY length(path), path LIMIT " + limit;
}

/** "apps/x.ts:BillingClient.Capture" -> "BillingClient.Capture"; a name with no path prefix is returned as is. */
export function displayName(fqn, name) {
  const f = String(fqn || '');
  const i = f.indexOf(':');
  return i >= 0 && i < f.length - 1 ? f.slice(i + 1) : String(name || f);
}

/** The Kind badge for a definition kind. */
export function kindBadge(kind) {
  const k = String(kind || '').toLowerCase();
  if (['class', 'struct', 'interface', 'type_alias', 'type', 'enum', 'trait'].includes(k)) return 'T';
  return 'fn';
}

const nul = (v) => (v === 'NULL' || v === undefined ? '' : v);

/** Rows of the symbols query. */
export function parseSymbolRows(text) {
  return parseTable(text).map((r) => ({
    name: r.name, fqn: nul(r.fqn), display: displayName(r.fqn, r.name), kind: nul(r.kind), path: nul(r.path),
    line: Number(r.line) || 0, signature: nul(r.signature), doc: nul(r.doc),
  })).filter((r) => r.name);
}

/** Rows of the files query. */
export function parseFileRows(text) {
  return parseTable(text).map((r) => ({ path: r.path, language: nul(r.language) })).filter((r) => r.path);
}

/** Every word of `q` appears in `text`, ignoring case. */
export function matches(text, q) {
  const t = String(text || '').toLowerCase();
  return String(q || '').toLowerCase().split(/\s+/).filter(Boolean).every((w) => t.includes(w));
}

/** `endpoints` items filtered by the query: [{ name, path, line, handler }] */
export function parseRoutes(answer, q, limit = 6) {
  return toolItems(answer).filter((i) => i.name && matches(i.name + ' ' + (i.why || '') + ' ' + (i.path || ''), q)).slice(0, limit).map((i) => {
    const h = /handler: ([^\s(]+)/.exec(i.why || '');
    return { name: i.name, path: i.path || '', line: i.line || 0, handler: h ? h[1] : '', why: i.why || '' };
  });
}

/** `tables` items filtered by the query: [{ name, why }] */
export function parseTables(answer, q, limit = 6) {
  return toolItems(answer).filter((i) => i.name && matches(i.name, q)).slice(0, limit).map((i) => ({ name: i.name, why: i.why || '' }));
}

/** `search` items: [{ path, why }] */
export function parseTextHits(answer, limit = 12) {
  return toolItems(answer).filter((i) => i.path).slice(0, limit).map((i) => ({ path: i.path, why: i.why || '' }));
}

const ORDER = { exact: 0, high: 1, medium: 2, low: 3 };

/** The preview figures of a symbol from its `callers`, `tests` and `plan` answers. Any may be missing (null). */
export function parsePreview(callers, tests, plan) {
  const total = (a) => (a && a.result && a.result.page && typeof a.result.page.total === 'number' ? a.result.page.total : a && a.result && Array.isArray(a.result.items) ? a.result.items.length : null);
  const strongest = callers ? toolItems(callers).filter((i) => i.name).sort((a, b) => (ORDER[a.confidence] ?? 9) - (ORDER[b.confidence] ?? 9)).slice(0, 3).map((i) => ({ name: i.name, grade: i.confidence || 'low' })) : [];
  let risk = '';
  if (plan) {
    const t = toolItems(plan).find((i) => i.kind === 'target');
    const m = t && /level: (\w+)/.exec(t.why || '');
    risk = m ? m[1].toLowerCase() : '';
  }
  return { callers: callers ? total(callers) : null, tests: tests ? total(tests) : null, risk, evidence: strongest };
}
