// Parsers for the Health screen. Every figure shown comes from a tool answer: `result` when the tool sends one,
// the rendered `text` otherwise (the `graph` tool sends its rows only as a text table).
// Tools used: coverage, blindspots, hotspots, deadcode, graph.
import { number } from '../../core/format.js';

/** Passing mark for the "references are bound" check. A presentation choice, shown in the row's title. */
export const BIND_PASS_PERCENT = 90;

/** The per-kind cap the blindspots tool searches to; a kind at the cap is a lower bound. */
export const BLINDSPOT_CAP = 50;

const toInt = (s) => Number(String(s).replace(/,/g, ''));

/** The structured part of an answer, or an empty object. */
const resultOf = (answer) => (answer && answer.result && typeof answer.result === 'object' ? answer.result : {});

/** @returns {{headMatches: boolean|null, builtSha: string, headSha: string, ageSeconds: number|null, caveat: string}} */
export function parseProvenance(result) {
  const p = (result && result.provenance) || {};
  return {
    headMatches: typeof p.head_matches_build === 'boolean' ? p.head_matches_build : null,
    builtSha: String(p.built_at_sha || ''),
    headSha: String(p.head_sha || ''),
    ageSeconds: typeof p.age_seconds === 'number' ? p.age_seconds : null,
    caveat: String(p.caveat || ''),
  };
}

/**
 * The coverage answer: how many references that name something the index defines are bound to a definition.
 * @returns {{resolved: number|null, total: number|null, percent: number|null, ambiguous: number|null, unmatched: number|null,
 *   byCompiler: number|null, languages: {name: string, resolved: number|null, total: number|null, percent: number|null, why: string}[],
 *   provenance: ReturnType<typeof parseProvenance>}}
 */
export function parseCoverage(answer) {
  const r = resultOf(answer);
  const s = String(r.summary || '');
  const m = /resolved (\d[\d,]*) of (\d[\d,]*) references/.exec(s);
  const pct = /\((\d+(?:\.\d+)?)%\)/.exec(s);
  const amb = /(\d[\d,]*) ambiguous/.exec(s);
  const unm = /(\d[\d,]*) matched no definition/.exec(s);
  const cmp = /(\d[\d,]*) of them by an imported compiler index/.exec(s);
  const languages = (Array.isArray(r.items) ? r.items : []).filter((i) => i && i.kind === 'language').map((i) => {
    const w = String(i.why || '');
    const lm = /resolved (\d[\d,]*) of (\d[\d,]*) references/.exec(w);
    const lp = /\((\d+(?:\.\d+)?)%\)/.exec(w);
    return { name: String(i.name || ''), resolved: lm ? toInt(lm[1]) : null, total: lm ? toInt(lm[2]) : null, percent: lp ? Number(lp[1]) : null, why: w };
  });
  return {
    resolved: m ? toInt(m[1]) : null,
    total: m ? toInt(m[2]) : null,
    percent: pct ? Number(pct[1]) : null,
    ambiguous: amb ? toInt(amb[1]) : null,
    unmatched: unm ? toInt(unm[1]) : null,
    byCompiler: cmp ? toInt(cmp[1]) : null,
    languages,
    provenance: parseProvenance(r),
  };
}

export const BLINDSPOT_LABEL = {
  unresolved_call: { title: 'Calls we could not follow', tone: 'warn', unit: 'call' },
  untested_critical: { title: 'Busy code with no test reaching it', tone: 'warn', unit: 'function' },
  unmapped_endpoint: { title: 'Routes with no handler found', tone: 'warn', unit: 'route' },
  orphan_table: { title: 'Tables nothing reads or writes', tone: '', unit: 'table' },
  missing_config: { title: 'Settings read but never declared', tone: 'warn', unit: 'setting' },
  unparsed_file: { title: 'Files that could not be parsed', tone: 'warn', unit: 'file' },
};

/**
 * The blindspots answer, grouped by kind. `count` is what the index found: the listed items plus the ones
 * the answer cut (`omitted.by_kind`). A kind that reached the per-kind cap is a lower bound (`atLeast`).
 * @returns {{total: number, atLeast: boolean, truncated: boolean, summary: string,
 *   groups: {kind: string, title: string, tone: string, unit: string, count: number, atLeast: boolean,
 *     examples: {name: string, path: string, line: number|null, why: string}[]}[],
 *   provenance: ReturnType<typeof parseProvenance>}}
 */
export function parseBlindspots(answer) {
  const r = resultOf(answer);
  const items = Array.isArray(r.items) ? r.items : [];
  const byKind = new Map();
  const bucket = (kind) => {
    if (!byKind.has(kind)) byKind.set(kind, { kind, listed: 0, omitted: 0, examples: [] });
    return byKind.get(kind);
  };
  for (const it of items) {
    if (!it || !it.kind) continue;
    const b = bucket(String(it.kind));
    b.listed += 1;
    b.examples.push({ name: String(it.name || ''), path: String(it.path || ''), line: typeof it.line === 'number' ? it.line : null, why: String(it.why || '') });
  }
  const omitted = (r.omitted && Array.isArray(r.omitted.by_kind)) ? r.omitted.by_kind : [];
  for (const o of omitted) if (o && o.kind) bucket(String(o.kind)).omitted += Number(o.count) || 0;
  const groups = [...byKind.values()].map((b) => {
    const meta = BLINDSPOT_LABEL[b.kind] || { title: b.kind.replace(/_/g, ' '), tone: 'warn', unit: 'finding' };
    const count = b.listed + b.omitted;
    return { kind: b.kind, title: meta.title, tone: meta.tone, unit: meta.unit, count, atLeast: count >= BLINDSPOT_CAP, examples: b.examples };
  }).sort((a, b) => b.count - a.count || a.title.localeCompare(b.title));
  const total = groups.reduce((n, g) => n + g.count, 0);
  return {
    total,
    atLeast: groups.some((g) => g.atLeast),
    truncated: !!r.truncated,
    summary: String(r.summary || ''),
    groups,
    provenance: parseProvenance(r),
  };
}

/** Number of files that failed to parse, from a parsed blindspots answer: `{ count, atLeast }`. */
export function unparsedFiles(blind) {
  const g = blind.groups.find((x) => x.kind === 'unparsed_file');
  return g ? { count: g.count, atLeast: g.atLeast } : { count: 0, atLeast: false };
}

/**
 * The checks of the "Can you trust the index?" card, built only from what the tools state.
 * Environment checks (compiler tools, live updates, database health) are not here: no registered tool reports them.
 * @param {ReturnType<typeof parseCoverage>|null} cov
 * @param {ReturnType<typeof parseBlindspots>|null} blind
 * @returns {{id: string, label: string, detail: string, tone: 'ok'|'warn', title?: string}[]}
 */
export function trustChecks(cov, blind) {
  const checks = [];
  if (cov) {
    const p = cov.provenance;
    if (p.headMatches !== null) {
      const built = p.builtSha.slice(0, 7);
      checks.push(p.headMatches
        ? { id: 'head', label: 'Index matches the commit checked out', detail: built ? 'Built at ' + built : 'Same commit', tone: 'ok', title: p.caveat }
        : { id: 'head', label: 'Index is behind the commit checked out', detail: (built ? 'Built at ' + built : 'Older commit') + (p.headSha ? ', now at ' + p.headSha.slice(0, 7) : ''), tone: 'warn', title: p.caveat });
    }
    if (cov.percent !== null && cov.resolved !== null && cov.total !== null) {
      checks.push({
        id: 'bound', label: 'References are bound to their definitions',
        detail: number(cov.resolved) + ' of ' + number(cov.total) + ' (' + cov.percent + '%)',
        tone: cov.percent >= BIND_PASS_PERCENT ? 'ok' : 'warn',
        title: 'Passes at ' + BIND_PASS_PERCENT + '% or more of the references that name something this index defines.',
      });
    }
  }
  if (blind) {
    const u = unparsedFiles(blind);
    checks.push(u.count === 0
      ? { id: 'parse', label: 'No files failed to parse', detail: 'None reported', tone: 'ok' }
      : { id: 'parse', label: (u.atLeast ? 'At least ' : '') + number(u.count) + (u.count === 1 ? ' file' : ' files') + ' failed to parse', detail: 'See blind spots', kind: 'unparsed_file', tone: 'warn' });
  }
  return checks;
}

/** The verdict of the Index card: from the checks only. */
export function indexVerdict(checks) {
  if (!checks.length) return null;
  const passing = checks.filter((c) => c.tone === 'ok').length;
  return { word: passing === checks.length ? 'Trustworthy' : 'Check these', passing, total: checks.length, ok: passing === checks.length };
}

const COMMITS = /(\d[\d,]*) commit\(s\)/;

/**
 * The hotspots answer: one row per file, with the files usually committed with it.
 * The tool lists a `file` item followed by its `changes_with` items.
 * @returns {{files: {name: string, path: string, commits: number|null, score: number|null, why: string, partners: {path: string, together: number|null}[]}[],
 *   summary: string, notes: string[]}}
 */
export function parseHotspots(answer) {
  const r = resultOf(answer);
  const items = Array.isArray(r.items) ? r.items : [];
  const files = [];
  for (const it of items) {
    if (!it) continue;
    if (it.kind === 'file') {
      const why = String(it.why || '');
      const c = COMMITS.exec(why);
      const sc = /score (\d+)/.exec(why);
      files.push({ name: String(it.name || ''), path: String(it.path || ''), commits: c ? toInt(c[1]) : null, score: sc ? Number(sc[1]) : null, why, partners: [] });
    } else if (it.kind === 'changes_with' && files.length) {
      const t = /in (\d[\d,]*) of its/.exec(String(it.why || ''));
      files[files.length - 1].partners.push({ path: String(it.path || ''), together: t ? toInt(t[1]) : null });
    }
  }
  return { files, summary: String(r.summary || ''), notes: Array.isArray(r.notes) ? r.notes.map(String) : [] };
}

/**
 * The deadcode answer. The summary gives the totals: "4 definition(s) have no caller in the index: 0 likely unused, 4 possibly. Showing 4."
 * @returns {{total: number|null, likely: number|null, possible: number|null, shown: number|null,
 *   items: {name: string, kind: string, path: string, line: number|null, why: string, grade: 'likely'|'possible'}[], notes: string[]}}
 */
export function parseDeadcode(answer) {
  const r = resultOf(answer);
  const s = String(r.summary || '');
  const m = /(\d[\d,]*) definition\(s\) have no caller in the index: (\d[\d,]*) likely unused, (\d[\d,]*) possibly\. Showing (\d[\d,]*)/.exec(s);
  const items = (Array.isArray(r.items) ? r.items : []).filter((i) => i && i.name).map((i) => {
    const why = String(i.why || '');
    return { name: String(i.name), kind: String(i.kind || ''), path: String(i.path || ''), line: typeof i.line === 'number' ? i.line : null, why, grade: /^likely/i.test(why) ? 'likely' : 'possible' };
  });
  return {
    total: m ? toInt(m[1]) : null,
    likely: m ? toInt(m[2]) : null,
    possible: m ? toInt(m[3]) : null,
    shown: m ? toInt(m[4]) : null,
    items,
    notes: Array.isArray(r.notes) ? r.notes.map(String) : [],
  };
}

/**
 * The `graph` tool sends its rows only as a markdown table in `text`:
 *   Query returned 3 row(s):  /  | name | kind |  /  |---|---|  /  | a | b |
 * Cells are joined with " | " and not escaped, so a value that contains " | " shifts a row: those rows are flagged.
 * @returns {{columns: string[], rows: string[][], count: number|null, capped: number|null, ambiguous: number}}
 */
export function parseGraphTable(text) {
  const lines = String(text || '').split('\n');
  const head = /Query returned (\d[\d,]*) row\(s\)(?: \(capped at limit (\d[\d,]*)\))?/.exec(text || '');
  const tableLines = lines.filter((l) => l.startsWith('|'));
  const cells = (l) => l.replace(/^\|\s?/, '').replace(/\s?\|$/, '').split(' | ');
  const isSep = (l) => /^\|(\s*:?-+:?\s*\|)+$/.test(l.trim());
  if (!tableLines.length) return { columns: [], rows: [], count: head ? toInt(head[1]) : null, capped: head && head[2] ? toInt(head[2]) : null, ambiguous: 0 };
  const columns = cells(tableLines[0]);
  const rows = [];
  let ambiguous = 0;
  for (const l of tableLines.slice(1)) {
    if (isSep(l)) continue;
    const c = cells(l);
    if (c.length !== columns.length) ambiguous += 1;
    rows.push(c);
  }
  return { columns, rows, count: head ? toInt(head[1]) : rows.length, capped: head && head[2] ? toInt(head[2]) : null, ambiguous };
}

/** The first statement word of a query, ignoring leading whitespace and comments. */
export function leadingWord(sql) {
  let s = String(sql || '');
  for (;;) {
    s = s.replace(/^\s+/, '');
    if (s.startsWith('--')) { const i = s.indexOf('\n'); s = i < 0 ? '' : s.slice(i + 1); continue; }
    if (s.startsWith('/*')) { const i = s.indexOf('*/'); s = i < 0 ? '' : s.slice(i + 2); continue; }
    break;
  }
  const m = /^[A-Za-z]+/.exec(s);
  return m ? m[0].toUpperCase() : '';
}

/** True when the query may be sent: it starts with SELECT or WITH. The tool enforces read-only again on the server. */
export function isReadOnlyQuery(sql) {
  const w = leadingWord(sql);
  return w === 'SELECT' || w === 'WITH';
}

export const GRAPH_TABLES = ['symbols', 'edges', 'files', 'file_edges', 'file_symbols', 'references', 'http_routes', 'data_access'];

/** Statements that change something: the box refuses these with "This box only reads." */
const WRITE_WORDS = new Set(('insert update delete drop create alter pragma attach detach replace vacuum reindex analyze begin commit ' +
  'rollback savepoint release upsert truncate end').split(' '));

/**
 * Why a statement was not sent: a write is refused as a write; a word that is neither SELECT, WITH nor a write (a typo such
 * as SELEC) is said to be unknown, with SELECT suggested, rather than told it would change the index.
 */
export function explainNotRun(sql) {
  const w = leadingWord(sql).toLowerCase();
  if (!w) return explainQueryError('empty query');
  if (WRITE_WORDS.has(w)) return explainQueryError('query error: only read-only SELECT and WITH queries are permitted');
  const near = (a, b) => { // at most two edits apart
    const d = Array.from({ length: a.length + 1 }, (_, i) => [i]);
    for (let j = 1; j <= b.length; j += 1) d[0][j] = j;
    for (let i = 1; i <= a.length; i += 1) for (let j = 1; j <= b.length; j += 1) d[i][j] = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
    return d[a.length][b.length] <= 2;
  };
  const guess = near(w, 'select') ? 'SELECT' : near(w, 'with') ? 'WITH' : null;
  return { title: guess ? 'Did you mean ' + guess + '?' : 'That is not a query this box can run.',
    text: '“' + w + '” is not a statement it knows. A query here starts with SELECT or WITH.', raw: '' };
}

/**
 * Plain words for a failed query. The tool's message looks like "query error: query: SQL logic error: no such column: path (1)".
 * @returns {{title: string, text: string, raw: string}}
 */
export function explainQueryError(text) {
  const raw = String(text || '').split('\n').map((l) => l.trim()).filter((l) => l && !l.startsWith('===') && !/^(error_code|hint):/.test(l)).join(' ');
  const msg = raw.replace(/^query error:\s*/i, '').replace(/^query:\s*/i, '');
  let m;
  if (/empty query|query is required/i.test(raw)) return { title: 'Nothing to run.', text: 'Type a SELECT statement first.', raw };
  if (/only read-only/i.test(msg)) return { title: 'This box only reads.', text: 'Only SELECT and WITH statements can run here. Nothing can change the index.', raw };
  if (/multi-statement/i.test(msg)) return { title: 'One statement at a time.', text: 'Remove the ; between statements and run them one by one.', raw };
  if ((m = /no such column: ([^\s()]+)/i.exec(msg))) return { title: 'There is no column called ' + m[1] + '.', text: 'Run SELECT * FROM <table> LIMIT 1 to see a table\'s columns.', raw };
  if ((m = /no such table: ([^\s()]+)/i.exec(msg))) return { title: 'There is no table called ' + m[1] + '.', text: 'The tables are ' + GRAPH_TABLES.join(', ') + '.', raw };
  if (/syntax error/i.test(msg)) return { title: 'The SQL could not be read.', text: msg.replace(/^SQL logic error:\s*/i, ''), raw };
  return { title: 'The query did not run.', text: msg.replace(/^SQL logic error:\s*/i, '') || 'The server refused it.', raw };
}

const SQL_KEYWORDS = new Set(('select from where and or not in is null like glob between limit offset order by group having join left right inner outer cross on as distinct union all except intersect with ' +
  'case when then else end exists asc desc count sum min max avg true false').split(' '));

/**
 * A query as spans for the highlighted copy behind the text box: strings and [token, text] pairs, token one of kw str cm.
 * It never changes the text: joining the spans gives the input back.
 * @returns {(string|[string, string])[]}
 */
export function highlightSql(sql) {
  const out = [];
  const re = /(--[^\n]*|\/\*[\s\S]*?(?:\*\/|$))|('(?:''|[^'])*'?)|([A-Za-z_][A-Za-z0-9_]*)|([\s\S])/g;
  let m;
  while ((m = re.exec(String(sql || ''))) !== null) {
    if (m[1]) out.push(['cm', m[1]]);
    else if (m[2]) out.push(['str', m[2]]);
    else if (m[3]) out.push(SQL_KEYWORDS.has(m[3].toLowerCase()) ? ['kw', m[3]] : m[3]);
    else out.push(m[4]);
  }
  return out;
}
