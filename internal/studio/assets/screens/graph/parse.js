// Parsers for the tool answers the Graph screen reads. Pure functions, unit tested in tests/studio/unit/graph.test.js.
//
// Every tool answers { tool, text, result?, is_error }. `result` carries { items, notes, page, summary, verdict,
// reliability, truncated, ... }; when it is missing the text is read instead (lines of "- kind name  path:line  [confidence=..]").
// Nothing here invents a value: a field the answer does not carry stays undefined / 0 / ''.
import { dataOf } from '../../core/api.js';

export const TIERS = ['exact', 'high', 'medium', 'low'];
const RANK = { exact: 3, high: 2, medium: 1, low: 0 };

/** 'Exact', 'HIGH', 'exact' -> 'exact'; anything unknown reads as 'low' (the cautious end). */
export function tierOf(grade) {
  const k = String(grade || '').trim().toLowerCase();
  return Object.prototype.hasOwnProperty.call(RANK, k) ? k : 'low';
}
/** The weaker of two tiers. A link is as trustworthy as its weakest evidence. */
export function weakest(a, b) { return RANK[tierOf(a)] <= RANK[tierOf(b)] ? tierOf(a) : tierOf(b); }
export function strongest(a, b) { return RANK[tierOf(a)] >= RANK[tierOf(b)] ? tierOf(a) : tierOf(b); }
/** Tiers a minimum certainty keeps: 'high' -> ['exact', 'high']. */
export function tiersFrom(min) { const r = RANK[tierOf(min)]; return TIERS.filter((t) => RANK[t] >= r); }

const num = (v) => { const n = Number(v); return Number.isFinite(n) ? n : 0; };

// ---- the envelope every tool shares ----------------------------------------------------------

const ITEM_LINE = /^- (\S+) (.+?) {2}(\S+?)(?::(\d+))?(?: {2}\[confidence=(\w+)(?: source=([^\]]+))?\])?(?: {2}\((.*)\))?$/;

/** Items from the text form of an answer (only used when `result` is absent). */
export function parseItemLines(text) {
  const out = [];
  for (const raw of String(text || '').split('\n')) {
    const m = ITEM_LINE.exec(raw.trimEnd());
    if (!m) continue;
    const item = { kind: m[1], name: m[2], path: m[3] };
    if (m[4]) item.line = Number(m[4]);
    if (m[5]) item.confidence = m[5];
    if (m[6]) item.source = m[6];
    if (m[7]) item.why = m[7];
    out.push(item);
  }
  return out;
}

/** The summary line, notes and truncation flag of a text answer. */
function parseTextHead(text) {
  const lines = String(text || '').split('\n');
  const notes = [];
  let summary = '';
  let truncated = false;
  let truncatedReason = '';
  for (const l of lines) {
    if (l.startsWith('=== INFERRED') || l.startsWith('=== SOURCE')) break;
    if (l.startsWith('note: ')) notes.push(l.slice(6));
    else if (l.startsWith('truncated: ')) { truncated = true; truncatedReason = l.slice(11); }
    else if (!summary && l && !l.startsWith('===') && !/^[a-z_]+: /.test(l)) summary = l;
  }
  return { summary, notes, truncated, truncatedReason };
}

/**
 * The shared envelope of a tool answer.
 * @returns {{items: any[], notes: string[], summary: string, page: {limit?: number, offset?: number, returned?: number, total?: number}|null,
 *   verdict: any, reliability: any, truncated: boolean, truncatedReason: string, ambiguous: boolean, notFound: boolean, isError: boolean, text: string}}
 */
export function readEnvelope(answer) {
  const text = (answer && answer.text) || '';
  const d = dataOf(answer);
  const obj = d && typeof d === 'object' && !Array.isArray(d) ? d : null;
  let items; let notes; let summary; let truncated; let truncatedReason;
  if (obj && (Array.isArray(obj.items) || 'summary' in obj || 'notes' in obj)) {
    items = Array.isArray(obj.items) ? obj.items : [];
    notes = Array.isArray(obj.notes) ? obj.notes.map(String) : [];
    summary = typeof obj.summary === 'string' ? obj.summary : '';
    truncated = !!obj.truncated;
    truncatedReason = typeof obj.truncated_reason === 'string' ? obj.truncated_reason : '';
  } else {
    const head = parseTextHead(text);
    items = parseItemLines(text);
    notes = head.notes; summary = head.summary; truncated = head.truncated; truncatedReason = head.truncatedReason;
  }
  const ambiguous = (obj && obj.outcome === 'ambiguous_name') || /^AMBIGUOUS/.test(summary || text.split('\n').find((l) => l && !l.startsWith('===')) || '')
    || (items.length > 0 && items.every((i) => i && i.kind === 'candidate'));
  const notFound = !ambiguous && items.length === 0 && /^No symbol named/i.test(summary || text.split('\n').find((l) => l && !l.startsWith('===')) || '');
  return {
    items, notes, summary, truncated, truncatedReason, ambiguous, notFound,
    page: obj && obj.page ? { limit: obj.page.limit, offset: obj.page.offset, returned: obj.page.returned, total: obj.page.total } : null,
    verdict: (obj && obj.verdict) || null,
    reliability: (obj && obj.reliability) || null,
    isError: !!(answer && answer.is_error),
    text,
  };
}

// ---- symbol references -------------------------------------------------------------------------

/** 'Name@path:line' -> { name, path, line }. A bare name has no path. The '@' form is how a focus picks one of several same-named definitions. */
export function parseRef(ref) {
  const s = String(ref || '');
  const at = s.indexOf('@');
  if (at < 0) return { name: s };
  const name = s.slice(0, at);
  const rest = s.slice(at + 1);
  const m = /^(.*?)(?::(\d+))?$/.exec(rest);
  const out = { name, path: m[1] };
  if (m[2]) out.line = Number(m[2]);
  return out;
}
export function formatRef(name, path, line) {
  if (!path) return String(name || '');
  return String(name) + '@' + path + (line ? ':' + line : '');
}
/** The arguments that select a symbol in callers, callees, impact, tests, owners, definition, explore. */
export function symbolArgs(ref, { key = 'name' } = {}) {
  const r = typeof ref === 'string' ? parseRef(ref) : ref;
  const a = { [key]: r.name };
  if (r.path) a.path = r.path;
  if (r.line) a.line = r.line;
  return a;
}

/** The qualified name of a definition row: its fqn without the file ('a/b.go:PaymentService.Capture' -> 'PaymentService.Capture'). */
export function qualifiedName(item) {
  if (!item) return '';
  const fqn = typeof item.fqn === 'string' ? item.fqn : '';
  if (fqn && item.path && fqn.startsWith(item.path + ':')) return fqn.slice(item.path.length + 1);
  const i = fqn.indexOf(':');
  return i >= 0 ? fqn.slice(i + 1) : item.name || '';
}

/**
 * The file a caller name stands for when the call is made by a file's top-level code, not by a function: the tools name
 * such a caller "(top level of <file>)". '' for any other name. There is no symbol page for it, so a row opens its folder.
 */
export function moduleFileOf(name) {
  const m = /^\(top level of (.+)\)$/.exec(String(name || '').trim());
  return m ? m[1] : '';
}

export function dirOf(path) { const i = String(path || '').lastIndexOf('/'); return i < 0 ? '' : path.slice(0, i); }
export function baseOf(path) { const i = String(path || '').lastIndexOf('/'); return i < 0 ? String(path || '') : path.slice(i + 1); }
export function parentOf(path) { return dirOf(String(path || '').replace(/\/+$/, '')); }
/** [{label, path}] for the folders that lead to `path`, root excluded: 'a/b/c' -> a, a/b, a/b/c. */
export function ancestorsOf(path) {
  const parts = String(path || '').split('/').filter(Boolean);
  return parts.map((label, i) => ({ label, path: parts.slice(0, i + 1).join('/') }));
}
const TEST_PATH = /(^|\/)(tests?|__tests__|spec)(\/|$)|(_test|\.test|\.spec|_spec)\.[a-z0-9]+$|(^|\/)test_[^/]+\.py$/i;
export function isTestPath(path) { return TEST_PATH.test(String(path || '')); }

/** 'path/file.go:12' -> 'file.go:12' for tight places; the full text goes in a title. */
export function shortLocation(path, line) { return baseOf(path) + (line ? ':' + line : ''); }

// ---- callers / callees / tests / owners / definition -------------------------------------------

/**
 * Rows of callers, callees or tests: { name, path, line, tier, source, why }. path:line is where the call is written.
 * `total` is the tool's own count; `complete` is true when every row was returned.
 */
export function readRelation(answer) {
  const env = readEnvelope(answer);
  const rows = env.items.filter((i) => i && i.name).map((i) => ({
    name: String(i.name), path: i.path || '', line: i.line || 0, tier: tierOf(i.confidence), hasTier: !!i.confidence,
    source: i.source || '', why: i.why || '', kind: i.kind || '',
  }));
  const total = env.page && Number.isFinite(env.page.total) ? env.page.total : rows.length;
  const offset = env.page && env.page.offset ? env.page.offset : 0;
  return { ...env, rows, total, offset, complete: offset + rows.length >= total };
}

/**
 * Group call-site rows into one entry per name (a function that calls twice is one box with two sites).
 * The tier of the group is its weakest row.
 */
export function groupRows(rows, { keyOf = (r) => r.name } = {}) {
  const map = new Map();
  for (const r of rows) {
    const k = keyOf(r);
    let g = map.get(k);
    if (!g) { g = { key: k, name: r.name, path: r.path, line: r.line, tier: r.tier, sites: [], why: r.why, source: r.source }; map.set(k, g); }
    g.sites.push(r);
    g.tier = weakest(g.tier, r.tier);
  }
  return [...map.values()];
}

/** The first definition of a `definition`, `symbol` or `explore` answer. Also reports candidates when the name is ambiguous. */
export function readDefinition(answer) {
  const env = readEnvelope(answer);
  const toCandidate = (i) => ({ name: i.name, qname: qualifiedName(i), path: i.path || '', line: i.line || 0, why: i.why === 'definition' ? i.kind || '' : i.why || '', fqn: i.fqn || '' });
  const defs = env.items.filter((i) => i && i.why === 'definition');
  // several definitions share the name (the `definition` tool lists them; `explore`, `trace` and friends answer "ambiguous")
  if (env.ambiguous || defs.length > 1) {
    const list = env.ambiguous ? env.items : defs;
    return { ...env, ambiguous: true, def: null, candidates: list.map(toCandidate) };
  }
  const d = defs[0] || env.items.find((i) => i && (['function', 'method', 'class', 'type', 'interface', 'struct', 'field', 'constant', 'type_alias'].includes(i.kind) || i.fqn));
  if (!d) return { ...env, def: null, candidates: [] };
  return {
    ...env, candidates: [],
    def: { name: d.name, qname: qualifiedName(d) || d.name, path: d.path || '', line: d.line || 0, kind: d.kind || '', tier: tierOf(d.confidence), fqn: d.fqn || '', excerpt: d.excerpt || '' },
  };
}

/** Tests covering a symbol: { rows:[{name, path, tier, why}], total }. */
export function readTests(answer) {
  const rel = readRelation(answer);
  return { ...rel, rows: rel.rows.filter((r) => !r.kind || r.kind === 'test') };
}

/** People who recently changed the reached code. The answer deliberately carries no emails. */
export function readOwners(answer) {
  const env = readEnvelope(answer);
  const people = env.items.filter((i) => i && i.kind === 'person').map((i) => ({ name: String(i.name), why: i.why || '', path: i.path || '' }));
  return { ...env, people };
}

// ---- impact ------------------------------------------------------------------------------------

const RISK_WORDS = { low: 'Low', moderate: 'Moderate', medium: 'Medium', high: 'High', unknown: 'Unknown' };
export function riskWord(level) { return RISK_WORDS[String(level || '').toLowerCase()] || 'Unknown'; }

/** 'Risk high or higher (60/100; ...' -> { level: 'high', score: 60, atLeast: true } */
export function readRisk(summary) {
  const m = /Risk (low|moderate|high|unknown)( or higher)?(?:\s*\((\d+)\/100)?/i.exec(String(summary || ''));
  if (!m) return { level: 'unknown', score: null, atLeast: false };
  return { level: m[1].toLowerCase(), score: m[3] !== undefined ? Number(m[3]) : null, atLeast: !!m[2] };
}

/** '3 direct, 3 indirect, 3 reached by interface dispatch' (inside the impact summary) -> { direct: 3, indirect: 3, dispatch: 3 }, or null. */
export function readImpactCounts(summary) {
  const m = /(\d+) direct, (\d+) indirect(?:, (\d+) reached by interface dispatch)?/.exec(String(summary || ''));
  return m ? { direct: Number(m[1]), indirect: Number(m[2]), dispatch: m[3] ? Number(m[3]) : 0 } : null;
}

/** 'reaches the target at depth 3 (...)' -> 3 */
export function depthOf(why) { const m = /depth (\d+)/.exec(String(why || '')); return m ? Number(m[1]) : 0; }

/**
 * Impact: rows split into direct callers, indirect (with their depth) and rows reached only through interface dispatch.
 */
export function readImpact(answer) {
  const env = readEnvelope(answer);
  const rows = env.items.filter((i) => i && i.name).map((i) => ({
    name: String(i.name), path: i.path || '', line: i.line || 0, tier: tierOf(i.confidence), kind: i.kind || '', why: i.why || '',
    depth: i.kind === 'direct' ? 1 : i.kind === 'dispatch' ? 0 : depthOf(i.why) || 2,
  }));
  const direct = rows.filter((r) => r.kind === 'direct');
  const indirect = rows.filter((r) => r.kind === 'indirect');
  const dispatch = rows.filter((r) => r.kind === 'dispatch');
  const total = env.page && Number.isFinite(env.page.total) ? env.page.total : rows.length;
  // counts: the tool's own totals from its summary ("1473 direct, 526 indirect"), which hold however many rows one page carried
  return { ...env, rows, direct, indirect, dispatch, total, counts: readImpactCounts(env.summary), risk: readRisk(env.summary), complete: !env.page || (env.page.offset || 0) + rows.length >= total };
}

// ---- trace -------------------------------------------------------------------------------------

/**
 * Shortest routes. Hops are 'A -> B' rows with the call site of the hop and its certainty.
 * @returns {{routes: {hops: {from: string, to: string, path: string, line: number, tier: string, source: string}[]}[], from: any, to: any, found: boolean}}
 */
export function readTrace(answer) {
  const env = readEnvelope(answer);
  const routes = [];
  for (const i of env.items) {
    if (!i || typeof i.name !== 'string' || !i.name.includes(' -> ')) continue;
    const w = /route (\d+), hop (\d+) of (\d+)/.exec(i.why || '');
    const r = w ? Number(w[1]) : 1;
    const [from, to] = i.name.split(' -> ');
    (routes[r - 1] ||= { hops: [] }).hops.push({ from, to, path: i.path || '', line: i.line || 0, tier: tierOf(i.confidence), source: i.source || '', why: i.why || '' });
  }
  const m = /from (.+?) \((.+?):(\d+)\) to (.+?) \((.+?):(\d+)\)/.exec(env.summary || '');
  const ends = m ? { from: { name: m[1], path: m[2], line: Number(m[3]) }, to: { name: m[4], path: m[5], line: Number(m[6]) } } : { from: null, to: null };
  return { ...env, routes: routes.filter(Boolean), ...ends, found: routes.length > 0 };
}

// ---- structure (the contract agreed with the backend) -----------------------------------------

/**
 * args {path, depth, include_subfolders, min_confidence, limit};
 * result {root, folders:[{path,name,kind,language?,files,symbols,calls_out,calls_in,tested_pct?,risk,owners?}],
 *   edges:[{from,to,calls,exact,high,medium,low}], truncated, next_offset?}
 * Missing numbers read as 0, an unknown risk as 'unknown'. Folders without a path are dropped.
 */
export function readStructure(answer) {
  const d = dataOf(answer);
  const o = d && typeof d === 'object' ? d : {};
  const folders = (Array.isArray(o.folders) ? o.folders : []).filter((f) => f && typeof f.path === 'string').map((f) => ({
    path: f.path, name: f.name || baseOf(f.path) || f.path, kind: f.kind === 'module' ? 'module' : 'folder', language: f.language || '', lang: languageName(f.language),
    files: num(f.files), symbols: num(f.symbols), callsOut: num(f.calls_out), callsIn: num(f.calls_in),
    testedPct: f.tested_pct === undefined || f.tested_pct === null ? null : num(f.tested_pct),
    risk: ['low', 'medium', 'high'].includes(String(f.risk).toLowerCase()) ? String(f.risk).toLowerCase() : 'unknown',
    owners: Array.isArray(f.owners) ? f.owners.map((x) => (typeof x === 'string' ? x : x && x.name)).filter(Boolean) : [],
    self: !!f.self,
  }));
  const edges = (Array.isArray(o.edges) ? o.edges : []).filter((e) => e && typeof e.from === 'string' && typeof e.to === 'string').map((e) => {
    const tiers = { exact: num(e.exact), high: num(e.high), medium: num(e.medium), low: num(e.low) };
    const sum = tiers.exact + tiers.high + tiers.medium + tiers.low;
    return { from: e.from, to: e.to, calls: e.calls === undefined ? sum : num(e.calls), ...tiers };
  });
  return {
    root: typeof o.root === 'string' ? o.root : '', folders, edges, truncated: !!o.truncated,
    total: o.total_folders === undefined ? folders.length : num(o.total_folders),
    notes: Array.isArray(o.notes) ? o.notes.map(String) : [],
    nextOffset: o.next_offset === undefined || o.next_offset === null ? null : num(o.next_offset),
  };
}

const LANGUAGES = { go: 'Go', gomod: 'Go module', typescript: 'TypeScript', javascript: 'JavaScript', python: 'Python', java: 'Java', kotlin: 'Kotlin', rust: 'Rust', csharp: 'C#', cpp: 'C++', c: 'C', ruby: 'Ruby', php: 'PHP', sql: 'SQL', yaml: 'YAML', json: 'JSON', markdown: 'Markdown', shell: 'Shell', swift: 'Swift', scala: 'Scala', proto: 'Protobuf' };
/** 'go' -> 'Go', 'typescript' -> 'TypeScript'. Unknown names get a capital letter; no language gives ''. */
export function languageName(lang) {
  const k = String(lang || '').toLowerCase();
  if (!k) return '';
  return LANGUAGES[k] || k.charAt(0).toUpperCase() + k.slice(1);
}
/** The two-letter badge the Kind component knows: Go, TS; anything else is ''. */
export function languageBadge(lang) { const k = String(lang || '').toLowerCase(); return k === 'go' ? 'Go' : k === 'typescript' ? 'TS' : ''; }

/** What "folders outside this view" an edge list touches: path -> calls in and calls out, for the paths not in `listed`. */
export function outsideTraffic(edges, listed) {
  const m = new Map();
  const add = (p, k, n) => { const e = m.get(p) || { path: p, calls: 0, callsIn: 0, callsOut: 0, tiers: { exact: 0, high: 0, medium: 0, low: 0 } }; e.calls += n; e[k] += n; m.set(p, e); };
  for (const e of edges) {
    if (e.calls <= 0 || e.from === e.to) continue;
    const a = listed.has(e.from); const b = listed.has(e.to);
    if (a && !b) add(e.to, 'callsIn', e.calls);
    else if (!a && b) add(e.from, 'callsOut', e.calls);
  }
  return [...m.values()].sort((x, y) => y.calls - x.calls || x.path.localeCompare(y.path));
}

/** The tier a folder link is drawn in: where most of its calls are; on a tie the weaker. */
export function dominantTier(e) {
  let best = 'low'; let bestN = -1;
  for (const t of ['low', 'medium', 'high', 'exact']) { if (e[t] > bestN) { best = t; bestN = e[t]; } } // weakest first, so a tie keeps the weaker
  return bestN > 0 ? best : 'low';
}

// ---- the `graph` tool (read-only SQL) returns a markdown table ---------------------------------

/** '| a | b |\n|---|---|\n| 1 | 2 |' -> [{a: '1', b: '2'}] */
export function readMarkdownTable(text) {
  const lines = String(text || '').split('\n').filter((l) => l.trim().startsWith('|'));
  if (lines.length < 2) return [];
  const cells = (l) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const head = cells(lines[0]);
  return lines.slice(2).map((l) => { const c = cells(l); const row = {}; head.forEach((k, i) => { row[k] = c[i] ?? ''; }); return row; });
}

/** Functions worth starting from: the most-called ones, from a `graph` SQL answer with columns fqn, path, line, callers. */
export function readStartPoints(answer) {
  const rows = readMarkdownTable(answer && answer.text);
  return rows.filter((r) => r.fqn && r.path).map((r) => ({ qname: r.fqn.startsWith(r.path + ':') ? r.fqn.slice(r.path.length + 1) : r.fqn, path: r.path, line: Number(r.line) || 0, callers: Number(r.callers) || 0 }));
}

/**
 * The SQL behind the start points. Read-only; counts distinct callers of non-test functions and methods, most called first.
 * `prefix` limits it to one folder; anything but path characters is dropped so a crafted address cannot change the query.
 */
export function startPointsSql(prefix = '') {
  const clean = String(prefix || '').replace(/[^A-Za-z0-9_./ -]/g, '').replace(/\/+$/, '');
  const notTest = "f.path NOT LIKE '%\\_test.%' ESCAPE '\\'";
  if (!clean) {
    // whole project: rank the targets first, then look up only the best few (much cheaper than joining every edge)
    return "WITH top AS (SELECT dst_id, COUNT(DISTINCT src_id) AS n FROM edges WHERE kind = 'CALLS' GROUP BY dst_id ORDER BY n DESC LIMIT 60) "
      + 'SELECT s.fqn AS fqn, f.path AS path, s.start_line AS line, top.n AS callers FROM top JOIN symbols s ON s.id = top.dst_id JOIN files f ON f.id = s.file_id '
      + `WHERE s.kind IN ('function','method') AND ${notTest} ORDER BY top.n DESC, s.fqn LIMIT 8`;
  }
  const inFolder = " AND f.path LIKE '" + clean.replace(/[_%]/g, (c) => '\\' + c) + "/%' ESCAPE '\\'";
  return 'SELECT s.fqn AS fqn, f.path AS path, s.start_line AS line, COUNT(DISTINCT e.src_id) AS callers '
    + 'FROM edges e JOIN symbols s ON s.id = e.dst_id JOIN files f ON f.id = s.file_id '
    + `WHERE e.kind = 'CALLS' AND s.kind IN ('function','method') AND ${notTest}${inFolder}`
    + ' GROUP BY s.id ORDER BY callers DESC, s.fqn LIMIT 8';
}

/** The project name from the overview summary: 'fixture-ws — 53 files, 291 symbols, ...' -> 'fixture-ws'. */
export function readProjectName(answer) {
  const env = readEnvelope(answer);
  const m = /^(.+?)\s+[—-]\s+\d/.exec(env.summary || '');
  return m ? m[1].trim() : '';
}
