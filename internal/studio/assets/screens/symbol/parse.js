// Symbol screen: pure parsers and builders. No DOM, so `node --test` can run them.
// Every figure the screen shows comes from a tool answer; these functions only reshape one.
//
// Tool answers used (shapes captured from the synthetic fixture):
//   definition / symbol   result.items[]: { name, fqn, kind, path, line, confidence, excerpt? }
//   callers / callees / references
//                         result.items[]: { name, kind, path, line, confidence, source, why }
//                         result.page: { limit, offset, returned, total }
//                         result.notes[], result.reliability: { level, lead?, reasons? }
//   tests                 result.items[]: { name, kind: 'test', path, confidence, why } (no line)
//   owners                result.items[]: { name, kind: 'person', path, why: 'changed 4 of ... (40%) ...' }
//   explore               result.items[]: one has kind 'impact' with the reach sentence in `name`
//   graph                 text only: a markdown table ("| a | b |\n|---|---|\n| 1 | 2 |")

import { formatHash } from '../../core/router.js';

export const PAGE_SIZE = 10;
export const TABS = ['callers', 'tests', 'tables'];
/** Certainty floors offered by the filter. 'all' passes no floor; 'low' is the same as all. */
export const MIN_LEVELS = [
  // the same words as the Graph screen's Certainty menu, so one level reads the same everywhere
  { id: 'all', label: 'Any certainty', hint: 'Every call the index recorded' },
  { id: 'medium', label: 'Medium and up', hint: 'Hide name-only matches' },
  { id: 'high', label: 'High and up', hint: 'Only what GraphLume can defend' },
  { id: 'exact', label: 'Exact only', hint: 'Proved by the compiler' },
];

// ---- generic answer helpers ----------------------------------------------------------------

/** The `result` object of a tool answer, or {} . */
export function resultOf(answer) {
  return answer && answer.result && typeof answer.result === 'object' ? answer.result : {};
}

/** result.items as an array of objects. */
export function itemsOf(answer) {
  const items = resultOf(answer).items;
  return Array.isArray(items) ? items.filter((i) => i && typeof i === 'object') : [];
}

/** result.notes as non-empty strings, verbatim. */
export function notesOf(answer) {
  const n = resultOf(answer).notes;
  return Array.isArray(n) ? n.filter((s) => typeof s === 'string' && s.trim()) : [];
}

/** { offset, limit, returned, total } from result.page; when the tool sent none, derived from the rows. */
export function pageOf(answer, rowCount = 0) {
  const p = resultOf(answer).page;
  if (p && Number.isFinite(Number(p.total))) {
    return { offset: Number(p.offset) || 0, limit: Number(p.limit) || 0, returned: Number(p.returned) || 0, total: Number(p.total) };
  }
  return { offset: 0, limit: rowCount, returned: rowCount, total: rowCount };
}

/** { truncated, omitted, reason } when a list tool cut its answer (result.truncated, result.omitted { count }, result.truncated_reason). */
export function truncationOf(answer) {
  const r = resultOf(answer);
  // the tools send omitted as { count, by_kind } (or a bare number)
  const omitted = Number(r.omitted && typeof r.omitted === 'object' ? r.omitted.count : r.omitted) || 0;
  return { truncated: r.truncated === true || omitted > 0, omitted, reason: typeof r.truncated_reason === 'string' ? r.truncated_reason : '' };
}

/** { level, lead, reasons } from result.reliability. Level 'good' means the tool flagged nothing. */
export function reliabilityOf(answer) {
  const r = resultOf(answer).reliability;
  if (!r || typeof r !== 'object') return { level: '', lead: '', reasons: [] };
  return {
    level: String(r.level || ''),
    lead: typeof r.lead === 'string' ? r.lead : '',
    reasons: Array.isArray(r.reasons) ? r.reasons.filter((s) => typeof s === 'string') : [],
  };
}

/** True when the tool said it could not be sure the list is complete. */
export function isFlagged(rel) { return !!rel && rel.level !== '' && rel.level !== 'good'; }

const GRADES = ['exact', 'high', 'medium', 'low'];
/** 'Exact' / 'HIGH' / unknown -> one of exact, high, medium, low. */
export function gradeOf(v) {
  const k = String(v || '').trim().toLowerCase();
  return GRADES.includes(k) ? k : 'low';
}

/** The name as the page shows it: the fqn after "<path>:" (Type.Method), else the bare name. */
export function qualifiedName(item) {
  const name = String(item.name || '');
  const fqn = typeof item.fqn === 'string' ? item.fqn : '';
  const path = typeof item.path === 'string' ? item.path : '';
  if (fqn && path && fqn.startsWith(path + ':') && fqn.length > path.length + 1) return fqn.slice(path.length + 1);
  if (fqn && path && fqn.startsWith(path + '#') && fqn.length > path.length + 1) return fqn.slice(path.length + 1);
  return name;
}

// ---- links ----------------------------------------------------------------------------------

/**
 * Hash for a symbol page. The name goes in the path (dots and slashes survive: it is encoded),
 * the file and line that pick one definition go in the query.
 * @param {string} name
 * @param {{path?: string, line?: number|string, tab?: string, min?: string}} [opts]
 */
export function symbolHref(name, opts = {}) {
  const q = {};
  if (opts.path) q.path = opts.path;
  if (opts.line) q.line = opts.line;
  if (opts.tab && opts.tab !== 'callers') q.tab = opts.tab;
  if (opts.min && opts.min !== 'all') q.min = opts.min;
  return formatHash(['symbol', name], q);
}

/** "Show on graph": the Functions lens focused on this definition (the Graph screen's focus is "Name@path:line"). */
export function graphHref(def) { return formatHash('/graph', { lens: 'functions', focus: `${def.qualified}@${def.path}:${def.line}` }); }
/** "Plan a change": a rename dry run for this definition (the Refactor screen reads name, path and line). */
export function refactorHref(def) { return formatHash(['refactor', 'rename'], { name: def.qualified, path: def.path, line: def.line }); }
/** "Build context pack": the pack builder with the symbol's name as the task. */
export function packHref(def) { return formatHash('/pack', { task: def.qualified }); }
/** "Details" on who knows it: People and test coverage. */
export function peopleHref() { return formatHash('/people', {}); }
/** "See all untested code": the What is tested tab. */
export function untestedHref() { return formatHash('/people', { tab: 'tests' }); }

/** Link to a table's detail inside Routes and data. */
export function tableHref(name) { return formatHash('/data', { tab: 'tables', sel: name }); }
/** Link to a route's detail inside Routes and data. The key is "<METHOD path> @ <file>:<line>". */
export function routeHref(key) { return formatHash('/data', { tab: 'routes', sel: key }); }

// HTTP verbs, and the kinds of route other protocols declare: gRPC methods, GraphQL root fields,
// WebSocket endpoints and MCP tools.
const HTTP = /^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|ANY|RPC|QUERY|MUTATION|SUBSCRIPTION|WS|TOOL)\s+\S/;
/** True for a route written as "POST /v1/payments" (or "RPC /UserService/GetUser", "TOOL /mcp/tools/x"). */
export function isRouteName(name) { return HTTP.test(String(name || '')); }

/** 'services/a/b.go' -> 'services/a'. */
/**
 * The file a caller name stands for when the call is made by a file's top-level code, not by a function: the tools name
 * such a caller "(top level of <file>)". '' for any other name. There is no symbol page for it, so a row opens its folder.
 */
export function moduleFileOf(name) {
  const m = /^\(top level of (.+)\)$/.exec(String(name || '').trim());
  return m ? m[1] : '';
}

export function dirOf(path) {
  const s = String(path || '');
  const i = s.lastIndexOf('/');
  return i > 0 ? s.slice(0, i) : '';
}

/** Where the file's folder is shown. */
export function folderHref(path) {
  const d = dirOf(path);
  return formatHash('/folders', d ? { focus: d } : {});
}

// ---- what a thing is ------------------------------------------------------------------------

const KIND_WORDS = {
  function: 'Function', method: 'Method', class: 'Class', interface: 'Interface', type_alias: 'Type alias', struct: 'Struct',
  field: 'Field', constant: 'Constant', variable: 'Variable', table: 'Table', endpoint: 'Route', event: 'Event', package: 'Package', column: 'Column',
};

/** 'type_alias' -> 'Type alias'. Unknown kinds are capitalised, never invented. */
export function kindWord(kind) {
  const k = String(kind || '').toLowerCase();
  if (KIND_WORDS[k]) return KIND_WORDS[k];
  const s = k.replace(/_/g, ' ').trim();
  return s ? s[0].toUpperCase() + s.slice(1) : '';
}

const TEST_PATH = /(^|\/)(tests?|__tests__|e2e|spec)\/|(_test\.[a-z]+|\.(test|spec)\.[a-z]+|Tests?\.[a-z]+)$/i;
/** True when the file is a test file by the usual naming conventions. */
export function isTestPath(path) { return TEST_PATH.test(String(path || '')); }

/**
 * The little badge before a name: { badge, cls, title }.
 * fn for functions and methods, T for a test, rt for a route, db for a table, ev for an event.
 */
export function kindBadge(kind, name, path) {
  const k = String(kind || '').toLowerCase();
  if (k === 'test') return { badge: 'T', cls: 'k-t', title: 'Test' };
  if (k === 'endpoint' || isRouteName(name)) return { badge: 'rt', cls: 'k-r', title: 'Route' };
  if (k === 'table') return { badge: 'db', cls: 'k-d', title: 'Table' };
  if (k === 'event') return { badge: 'ev', cls: 'k-e', title: 'Event' };
  if (k === 'class' || k === 'interface' || k === 'type_alias' || k === 'struct') return { badge: 'T', cls: 'k-t', title: kindWord(k) };
  if (isTestPath(path) && (k === 'function' || k === 'method' || k === '' || k === 'calls')) return { badge: 'T', cls: 'k-t', title: 'Test' };
  return { badge: 'fn', cls: '', title: kindWord(k) || 'Function' };
}

const LANGS = {
  go: 'Go', ts: 'TypeScript', tsx: 'TypeScript', js: 'JavaScript', jsx: 'JavaScript', mjs: 'JavaScript', py: 'Python', java: 'Java',
  kt: 'Kotlin', rs: 'Rust', cs: 'C#', rb: 'Ruby', php: 'PHP', c: 'C', h: 'C', cc: 'C++', cpp: 'C++', hpp: 'C++', swift: 'Swift',
  scala: 'Scala', sql: 'SQL', sh: 'Shell', vue: 'Vue', dart: 'Dart', ex: 'Elixir', lua: 'Lua',
};
/** Language name from the file extension, or ''. */
export function languageOf(path) {
  const m = /\.([A-Za-z0-9]+)$/.exec(String(path || ''));
  return m ? LANGS[m[1].toLowerCase()] || '' : '';
}

// ---- definition -----------------------------------------------------------------------------

/**
 * @typedef {{name: string, qualified: string, kind: string, path: string, line: number, confidence: string, excerpt: string}} Def
 * @returns {{state: 'none'|'one'|'several', defs: Def[], note: string}}
 */
export function parseDefinition(answer) {
  const defs = itemsOf(answer)
    .filter((i) => i.path && i.name)
    .map((i) => ({
      name: String(i.name), qualified: qualifiedName(i), kind: String(i.kind || ''), path: String(i.path), line: Number(i.line) || 0,
      confidence: gradeOf(i.confidence), excerpt: typeof i.excerpt === 'string' ? i.excerpt : '',
    }));
  const state = defs.length === 0 ? 'none' : defs.length === 1 ? 'one' : 'several';
  return { state, defs, note: notesOf(answer)[0] || '' };
}

// ---- callers, callees, references -----------------------------------------------------------

/** "How it calls" in plain words, from the relationship kind the tool reported. */
export function howCalls(item) {
  const k = String(item.kind || '').toLowerCase();
  if (k === 'calls' || k === 'call') return 'Direct call';
  if (/dispatch|implement/.test(k)) return 'Through an interface';
  if (k === 'references' || k === 'reference') return 'Used as a value';
  const s = k.replace(/_/g, ' ').trim();
  return s ? s[0].toUpperCase() + s.slice(1) : 'Related';
}

/**
 * @typedef {{key: string, name: string, path: string, line: number, grade: string, how: string, why: string, kind: string, route: boolean}} CallerRow
 * @returns {{rows: CallerRow[], page: ReturnType<typeof pageOf>, notes: string[], rel: ReturnType<typeof reliabilityOf>}}
 */
export function parseCallers(answer) {
  const rows = itemsOf(answer).filter((i) => i.name).map((i) => ({
    key: [i.name, i.path, i.line].join('@'),
    name: String(i.name), path: String(i.path || ''), line: Number(i.line) || 0,
    grade: gradeOf(i.confidence), how: howCalls(i), why: typeof i.why === 'string' ? i.why : '',
    kind: String(i.kind || ''), route: isRouteName(i.name),
  }));
  return { rows, page: pageOf(answer, rows.length), notes: notesOf(answer), rel: reliabilityOf(answer) };
}

// ---- tests ----------------------------------------------------------------------------------

const SIGNALS = {
  graph: 'a call path', naming_convention: 'its name', co_location: 'the same folder', interface_dispatch: 'an interface', import: 'an import',
};

/** "Reaches it" in words from the tool's reason, e.g. "calls it directly; found by graph" -> "Directly". */
export function reachesLabel(why) {
  const s = String(why || '');
  if (/calls it directly/i.test(s)) return 'Directly';
  const deep = /reaches it through (\d+) calls?/i.exec(s);
  if (deep) return Number(deep[1]) === 1 ? 'Through 1 call' : 'Through ' + deep[1] + ' calls';
  const found = /found by ([a-z_, ]+)/i.exec(s);
  if (found) {
    const sig = found[1].split(',').map((x) => x.trim()).filter(Boolean);
    if (sig.includes('interface_dispatch')) return 'Through an interface';
    const words = sig.map((x) => SIGNALS[x] || x.replace(/_/g, ' '));
    return 'Matched by ' + words.join(' and ');
  }
  return s ? s[0].toUpperCase() + s.slice(1) : 'Related';
}

/** @returns {{rows: {key: string, name: string, path: string, grade: string, reaches: string, why: string}[], page: ReturnType<typeof pageOf>, notes: string[], rel: ReturnType<typeof reliabilityOf>}} */
export function parseTests(answer) {
  const rows = itemsOf(answer).filter((i) => i.name).map((i) => ({
    key: [i.name, i.path].join('@'), name: String(i.name), path: String(i.path || ''), grade: gradeOf(i.confidence),
    reaches: reachesLabel(i.why), why: typeof i.why === 'string' ? i.why : '',
  }));
  return { rows, page: pageOf(answer, rows.length), notes: notesOf(answer), rel: reliabilityOf(answer) };
}

// ---- owners ---------------------------------------------------------------------------------

/**
 * People who recently changed the code a change reaches. `share` is the percentage the tool states
 * ("(40%)"); the shares are of different overlapping sets and do not add up to 100.
 * @returns {{name: string, share: number|null, last: string, path: string, why: string}[]}
 */
export function parseOwners(answer) {
  return itemsOf(answer).filter((i) => i.name).map((i) => {
    const why = typeof i.why === 'string' ? i.why : '';
    const pct = /\((\d+(?:\.\d+)?)%\)/.exec(why);
    const last = /most recently (\d{4}-\d{2}-\d{2})/.exec(why);
    return { name: String(i.name), share: pct ? Number(pct[1]) : null, last: last ? last[1] : '', path: String(i.path || ''), why };
  });
}

// ---- explore: how far a change reaches -------------------------------------------------------

/** The reach sentence the tool wrote ("3 direct, 3 indirect, 3 reached by interface dispatch"), or ''. */
/** Bare figures in a tool's sentence ("190 of the 2521 references") written with thousands separators, as every count here is. */
export function withSeparators(text) {
  return String(text || '').replace(/(?<![\d.,:/])\d{4,}(?![\d,])/g, (d) => new Intl.NumberFormat('en-US').format(Number(d)));
}

export function parseReach(answer) {
  const it = itemsOf(answer).find((i) => i.kind === 'impact');
  // the tool writes bare figures ("1473 direct"); the page writes every count with thousands separators
  return it && it.name ? String(it.name).replace(/\b\d{4,}\b/g, (d) => new Intl.NumberFormat('en-US').format(Number(d))) : '';
}

// ---- graph tool (read-only SQL): markdown table in `text` -----------------------------------

/** Parse "| a | b |\n|---|---|\n| 1 | 2 |" into [{a: '1', b: '2'}]. Anything that is not a table gives []. */
export function graphTable(text) {
  const lines = String(text || '').split('\n').map((l) => l.trim()).filter((l) => l.startsWith('|'));
  if (lines.length < 2) return [];
  const cells = (l) => l.replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const head = cells(lines[0]);
  if (!cells(lines[1]).every((c) => /^:?-{2,}:?$/.test(c))) return [];
  return lines.slice(2).map((l) => {
    const c = cells(l);
    const row = {};
    head.forEach((k, i) => { row[k] = c[i] === undefined ? '' : c[i]; });
    return row;
  });
}

/** True when a graph answer is an error rather than a table. */
export function graphFailed(answer) {
  if (!answer) return true;
  if (answer.is_error) return true;
  return /query error|error_code:/i.test(String(answer.text || '')) && graphTable(answer.text).length === 0 && !/Query returned 0 row/.test(String(answer.text || ''));
}

/**
 * A string as a SQL value the read-only guard cannot misread. The graph tool refuses any query whose text contains
 * words such as "DELETE " or "UPDATE ", even inside a quoted route name, so every name and path is sent as hex:
 * CAST(x'48656C6C6F' AS TEXT). The text of the query then holds nothing but the structure.
 */
export function sqlQuote(s) {
  const bytes = new TextEncoder().encode(String(s));
  let hex = '';
  for (const b of bytes) hex += b.toString(16).padStart(2, '0');
  return `CAST(x'${hex}' AS TEXT)`;
}

const CAP = 5000;
/**
 * SQL for "tables this function can reach by following recorded calls and interface implementations" (up to 4 hops).
 * The walk is breadth first and capped, so a very connected function cannot stall the index.
 * Selected columns: tbl, access, depth, chain, conf, how, visited.
 */
export function reachedTablesSql(path, line) {
  const qual = (alias) => `COALESCE(NULLIF(substr(${alias}.fqn, instr(${alias}.fqn, ':') + 1), ''), ${alias}.name)`;
  return `WITH RECURSIVE start(id) AS (
  SELECT s.id FROM symbols s JOIN files f ON f.id = s.file_id
  WHERE f.path = ${sqlQuote(path)} AND s.start_line = ${Number(line) | 0} AND s.kind IN ('function', 'method')
), r(id, depth, chain) AS (
  SELECT s.id, 0, ${qual('s')} FROM symbols s JOIN start ON start.id = s.id
  UNION
  SELECT e.dst_id, r.depth + 1, r.chain || ' > ' || ${qual('d')}
  FROM r JOIN edges e ON e.src_id = r.id AND e.kind = 'CALLS' JOIN symbols d ON d.id = e.dst_id
  WHERE r.depth < 4
  UNION
  SELECT e.src_id, r.depth + 1, r.chain || ' > ' || ${qual('d')} || ' [impl]'
  FROM r JOIN edges e ON e.dst_id = r.id AND e.kind = 'IMPLEMENTS' JOIN symbols d ON d.id = e.src_id JOIN files df ON df.id = d.file_id
  WHERE r.depth < 4 AND df.path NOT LIKE '%_test.%' AND df.path NOT LIKE '%.test.%' AND df.path NOT LIKE '%.spec.%'
  LIMIT ${CAP}
)
SELECT t.name AS tbl, e.kind AS access, r.depth AS depth, r.chain AS chain, e.confidence AS conf, e.detail AS how,
  (SELECT count(*) FROM r) AS visited
FROM r JOIN edges e ON e.src_id = r.id AND e.kind IN ('READS', 'WRITES')
JOIN symbols t ON t.id = e.dst_id AND t.kind = 'table'
ORDER BY t.name, e.kind, r.depth`;
}

/** Turn "A > B > B [impl]" into [A, "B (implementation)"]: a call to an interface method and its implementation read as one step. */
export function collapseChain(parts) {
  const out = [];
  for (const p of parts) {
    const m = /^(.*) \[impl\]$/.exec(p);
    if (m) {
      if (out.length && out[out.length - 1] === m[1]) out.pop();
      out.push(m[1] + ' (implementation)');
    } else out.push(p);
  }
  return out;
}

/**
 * One row per (table, access): the shortest chain of calls.
 * @returns {{tables: {key: string, name: string, access: 'Writes'|'Reads', chain: string[], op: string, grade: string, depth: number}[], capped: boolean}}
 */
export function parseReachedTables(text) {
  const rows = graphTable(text);
  const seen = new Set();
  const tables = [];
  let capped = false;
  for (const r of rows) {
    if (Number(r.visited) >= CAP) capped = true;
    const access = String(r.access).toUpperCase() === 'WRITES' ? 'Writes' : 'Reads';
    const key = r.tbl + '\u0000' + access;
    if (seen.has(key)) continue;
    seen.add(key);
    const op = /^\s*([A-Za-z]+)/.exec(r.how || '');
    const chain = collapseChain(String(r.chain || '').split(' > ').filter(Boolean));
    tables.push({
      key, name: r.tbl, access, chain, op: op ? op[1].toLowerCase() : '',
      grade: gradeOf(r.conf), depth: Number(r.depth) || 0,
    });
  }
  // writes first, then reads, each alphabetically: writing is the weightier fact
  tables.sort((a, b) => (a.access === b.access ? a.name.localeCompare(b.name) : a.access === 'Writes' ? -1 : 1));
  return { tables, capped };
}

/** 'Capture > Ledger.Post > insert' as arrow-joined display text. */
export function chainText(t) {
  const parts = t.chain.concat(t.op ? [t.op] : []);
  return parts.join(' → ');
}

// ---- what we couldn't see --------------------------------------------------------------------

/**
 * What the tools said they could not see, verbatim.
 * @param {{label: string, rel: ReturnType<typeof reliabilityOf>, notes: string[]}[]} parts
 * @returns {{flagged: {label: string, text: string}[], all: {label: string, text: string}[]}}
 */
export function limitsOf(parts) {
  const flagged = [];
  const all = [];
  for (const p of parts) {
    if (!p) continue;
    if (isFlagged(p.rel)) {
      const lead = p.rel.lead || p.rel.reasons[0] || '';
      if (lead) flagged.push({ label: p.label, text: lead });
    }
    for (const n of p.notes || []) all.push({ label: p.label, text: n });
  }
  return { flagged, all };
}

// ---- the one-sentence summary ----------------------------------------------------------------

/**
 * One sentence built only from loaded counts. A part that did not load is left out, never guessed.
 * @param {{callers?: number|null, tests?: number|null, tables?: number|null, callees?: number|null}} n
 */
export function summarize(n = {}) {
  const parts = [];
  const known = (v) => Number.isFinite(v);
  const count = (v, one, many) => `${v.toLocaleString('en-US')} ${v === 1 ? one : many}`;
  if (known(n.callers)) parts.push(n.callers === 0 ? 'no callers are recorded' : 'called from ' + count(n.callers, 'place', 'places'));
  if (known(n.tests)) parts.push(n.tests === 0 ? 'no test covers it' : 'covered by ' + count(n.tests, 'test', 'tests'));
  if (known(n.tables)) parts.push(n.tables === 0 ? 'it reaches no table' : 'it reaches ' + count(n.tables, 'table', 'tables'));
  if (known(n.callees) && !parts.length) parts.push('it calls ' + count(n.callees, 'function', 'functions') + ' in this repository');
  if (!parts.length) return '';
  const s = parts.length === 1 ? parts[0] : parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1];
  return s[0].toUpperCase() + s.slice(1) + '.';
}

// ---- decisions and lessons (adr and lessons tools) --------------------------------------------

/** The adrs array of an adr answer: [{ number, title, status, date, path, summary }]. */
export function parseAdrs(answer) {
  const list = resultOf(answer).adrs;
  return (Array.isArray(list) ? list : []).filter((a) => a && typeof a === 'object' && a.title).map((a) => ({
    number: Number.isFinite(Number(a.number)) && a.number !== '' && a.number !== null ? Number(a.number) : null,
    title: String(a.title), status: String(a.status || ''), date: String(a.date || ''), path: String(a.path || ''), summary: String(a.summary || ''),
  }));
}

/** "ADR-014 \u00b7 Capture must be idempotent": the number padded to three digits, as records are usually written. */
export function adrTitle(a) {
  return (a.number === null ? '' : 'ADR-' + String(a.number).padStart(3, '0') + ' \u00b7 ') + a.title;
}

/**
 * What the recorded lessons say about the given names: how many lessons missed it or used it.
 * @param {any} answer a lessons answer: { top_missed: [{name, count}], top_used: [{name, count}] }
 * @param {string[]} names the spellings of this symbol (bare and qualified)
 * @returns {{kind: 'missed'|'used', name: string, count: number}[]}
 */
export function parseLessons(answer, names) {
  const r = resultOf(answer);
  const want = new Set(names.filter(Boolean).map((n) => String(n).toLowerCase()));
  const pick = (list, kind) => (Array.isArray(list) ? list : []).filter((x) => x && want.has(String(x.name).toLowerCase())).map((x) => ({ kind, name: String(x.name), count: Number(x.count) || 0 }));
  return pick(r.top_missed, 'missed').concat(pick(r.top_used, 'used'));
}

/**
 * Rows for the Decisions and lessons card. A decision opens the folder its record lives in; a lesson opens the tour.
 * @returns {{key: string, title: string, sub: string, href: string}[]}
 */
export function decisionRows({ adrs = [], lessons = [] } = {}) {
  const rows = adrs.map((a) => ({
    key: 'adr:' + a.path + a.title, title: adrTitle(a),
    sub: [a.status, a.summary].filter(Boolean).join(' \u00b7 '), href: formatHash('/folders', a.path ? { focus: dirOf(a.path) } : {}),
  }));
  for (const l of lessons) {
    const n = l.count === 1 ? '1 recorded lesson' : l.count + ' recorded lessons';
    rows.push({ key: 'lesson:' + l.kind + l.name, title: 'Lesson \u00b7 ' + l.name, sub: (l.kind === 'missed' ? 'Missed in ' : 'Helped in ') + n, href: formatHash('/tour', {}) });
  }
  return rows;
}
