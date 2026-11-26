// Routes and data: pure parsers and builders. No DOM, so `node --test` can run them.
//
// Tool answers used (shapes captured from the synthetic fixture):
//   endpoints   args { limit, offset, query, within }. result.items[]: { kind: 'endpoint', name: 'POST /v1/payments', path, line,
//               why: 'handler: Serve' | 'no handler recorded: ...' }, result.page { offset, limit, returned, total, next_offset }
//   tables      same paging. result.items[]: { kind: 'table', name, why: '4 read(s), 3 write(s); declared in this repository' }
//   config      no key: every key, paged (limit, offset, query). result.items[]: { kind: 'config_key', name, path, line,
//               why: 'declared: 3 read(s); declared in config/prod.yml:3' | 'unread: declared in X:7, ...' | 'undeclared: 1 read(s), ...' }
//               with key: that one key. result.items[0].why: '3 reader(s); declared at config/prod.yml:3'
//   events      result.topics[]: { topic, broker, fqn, producers[], consumers[] } (each { symbol_name, symbol_fqn, file_path, line,
//               confidence }), result.total; filters topic and broker
//   references  result.items[]: { kind: 'reads' | 'writes' | 'depends_on' | 'configured_by', name, path, line, why }
//   graph       text only: a markdown table (read-only SQL). Used for what no list tool returns yet:
//               route handlers, tables a handler reaches, who consumes a route.
import { formatHash } from '../../core/router.js';
import { graphTable, gradeOf, itemsOf, notesOf, pageOf, reliabilityOf, resultOf, sqlQuote, qualifiedName, truncationOf } from '../symbol/parse.js';

export const PAGE_SIZE = 25;
export const TABS = ['routes', 'tables', 'events', 'config'];
export const TAB_LABELS = { routes: 'Web routes', tables: 'Database tables', events: 'Events', config: 'Settings keys' };

/** Hash for a tab of this screen. */
export function dataHref(tab, extra = {}) { return formatHash('/data', { tab: tab && tab !== 'routes' ? tab : undefined, ...extra }); }

// ---- routes ---------------------------------------------------------------------------------

/** "<METHOD path> @ <file>:<line>": one route, unique even when two services both serve GET /healthz. */
export function routeKey(r) { return `${r.name} @ ${r.path}:${r.line}`; }

/** Inverse of routeKey: { name, path, line } or null. */
export function splitRouteKey(key) {
  const m = /^(.*) @ (.*):(\d+)$/.exec(String(key || ''));
  return m ? { name: m[1], path: m[2], line: Number(m[3]) } : null;
}

const VERBS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS', 'ANY', 'RPC', 'QUERY', 'MUTATION', 'SUBSCRIPTION', 'WS', 'TOOL'];

/** @returns {{method: string, route: string}} "POST /v1/x" -> { method: 'POST', route: '/v1/x' }; no verb gives method '' */
export function splitRoute(name) {
  const m = /^([A-Za-z]+)\s+(.*)$/.exec(String(name || '').trim());
  if (m && VERBS.includes(m[1].toUpperCase())) return { method: m[1].toUpperCase(), route: m[2] };
  return { method: '', route: String(name || '') };
}

/**
 * @typedef {{key: string, name: string, method: string, route: string, path: string, line: number, why: string, handlerName: string, noHandler: boolean}} RouteRow
 * @returns {{rows: RouteRow[], notes: string[], summary: string, total: number, truncated: boolean, reason: string}}
 *   total is every route the index has: the rows plus those the tool cut from its answer (it returns at most 50).
 */
export function parseEndpoints(answer) {
  const rows = itemsOf(answer).filter((i) => i.name).map((i) => {
    const { method, route } = splitRoute(i.name);
    const why = typeof i.why === 'string' ? i.why : '';
    const h = /^handler:\s*([^\s(]+)/.exec(why);
    const row = { name: String(i.name), method, route, path: String(i.path || ''), line: Number(i.line) || 0, why, handlerName: h ? h[1] : '', noHandler: /no handler recorded/i.test(why) };
    return { ...row, key: routeKey(row) };
  });
  return { rows, notes: notesOf(answer), summary: String(resultOf(answer).summary || ''), ...listPage(answer, rows.length) };
}

/**
 * The paging of a list answer. With result.page (the server pages): total is page.total, offset the first row's index,
 * nextOffset where the next page starts (null on the last). Without it (older servers cut at 50): total counts what was cut.
 * truncated is true only when rows exist that no page of this answer can reach (an older server's cut).
 * @returns {{total: number, offset: number, nextOffset: number|null, paged: boolean, truncated: boolean, reason: string}}
 */
export function listPage(answer, rowCount) {
  const p = resultOf(answer).page;
  if (p && Number.isFinite(Number(p.total))) {
    const next = p.next_offset === undefined || p.next_offset === null ? null : Number(p.next_offset);
    return { total: Number(p.total), offset: Number(p.offset) || 0, nextOffset: Number.isFinite(next) ? next : null, paged: true, truncated: false, reason: '' };
  }
  const t = truncationOf(answer);
  return { total: rowCount + t.omitted, offset: 0, nextOffset: null, paged: false, truncated: t.truncated, reason: t.reason };
}

/** Arguments for one page of a list tool: the server pages and filters (query = text in the name, within = a folder). */
export function pageArgs({ page = 1, size = PAGE_SIZE, q = '', within = '', method = '' } = {}) {
  const a = { limit: size, offset: (Math.max(1, Number(page) || 1) - 1) * size };
  if (String(q || '').trim()) a.query = String(q).trim();
  if (String(within || '').trim()) a.within = String(within).trim();
  if (String(method || '').trim()) a.method = String(method).trim().toUpperCase();
  return a;
}

/**
 * Every row of a server-paged list. `fetchPage(offset)` answers { rows, total, paged }. The first page gives the total and
 * how many rows a page carries; the rest are asked `concurrency` at a time. A page that carries fewer rows than asked for
 * (the server caps an answer by size) leaves a gap, which is asked for next, so no row is missed and none is read twice.
 * onProgress(done, total) after each page. Throws the AbortError when `signal` fires.
 */
export async function readAllPages(fetchPage, { signal, onProgress, concurrency = 4, maxPages = 2000 } = {}) {
  const abortIf = () => { if (signal && signal.aborted) throw new DOMException('Aborted', 'AbortError'); };
  abortIf();
  const first = await fetchPage(0);
  const total = Number(first.total) || first.rows.length;
  const pages = new Map([[0, first.rows]]);
  let done = first.rows.length;
  if (onProgress) onProgress(Math.min(done, total), total);
  if (!first.paged || !first.rows.length || done >= total) return { rows: first.rows, total };
  const step = first.rows.length;
  const queue = [];
  for (let o = step; o < total; o += step) queue.push({ o, end: Math.min(o + step, total) });
  let asked = 1;
  async function worker() {
    while (queue.length) {
      abortIf();
      if (asked++ >= maxPages) throw new Error('The list is too long to read in one go.');
      const t = queue.shift();
      const v = await fetchPage(t.o);
      abortIf();
      const rows = v.rows.slice(0, t.end - t.o);
      pages.set(t.o, rows);
      done += rows.length;
      if (rows.length && t.o + rows.length < t.end) queue.unshift({ o: t.o + rows.length, end: t.end });
      if (onProgress) onProgress(Math.min(done, total), total);
    }
  }
  await Promise.all(Array.from({ length: Math.max(1, concurrency) }, worker));
  const rows = [...pages.keys()].sort((a, b) => a - b).flatMap((k) => pages.get(k));
  return { rows, total };
}

/** The empty-list sentence when a filter is on: names what is filtering, so the action that fixes it is plain (g2 F22). */
export function noMatchText(tab, { text = '', method = '', within = '' } = {}) {
  const noun = { routes: 'route', tables: 'table', events: 'event', config: 'settings key' }[tab] || 'row';
  const what = [method ? `${method} ` : '', noun].join('');
  const bits = [];
  if (text) bits.push(tab === 'routes' ? `has “${text}” in its path or handler` : `has “${text}” in its name`);
  const where = within ? ` under ${within}` : '';
  const head = bits.length ? `No ${what}${where} ${bits.join(' and ')}.` : `No ${what} found${where}.`;
  if (tab === 'config') return head + ' Try a shorter part of the name, or press Look up to ask for one exact key.';
  const fix = [text ? 'try a shorter part of the name' : '', method ? 'pick All methods' : ''].filter(Boolean).join(', or ');
  return head + (fix ? ` To see more, ${fix}.` : '');
}

/** Footer numbers for a server page: { page, pages, from, to, total }. */
export function serverSlice({ offset, total }, count, size = PAGE_SIZE) {
  const pages = Math.max(1, Math.ceil(total / size));
  const page = Math.min(pages, Math.floor(offset / size) + 1);
  return { page, pages, from: count ? offset + 1 : 0, to: offset + count, total };
}

/** Methods present in the rows, common verbs first, so the filter offers only what exists. */
export function methodsOf(rows) {
  const present = new Set(rows.map((r) => r.method).filter(Boolean));
  const ordered = VERBS.filter((v) => present.has(v));
  return ordered.concat([...present].filter((m) => !ordered.includes(m)).sort());
}

/** Case-insensitive filter on any visible text of a row. */
export function filterRows(rows, { q = '', method = '' } = {}, text = (r) => r.name) {
  const needle = String(q || '').trim().toLowerCase();
  return rows.filter((r) => (!method || r.method === method) && (!needle || String(text(r)).toLowerCase().includes(needle)));
}

/** Slice for a page (1-based) and the numbers the footer shows. */
export function pageSlice(rows, page, size = PAGE_SIZE) {
  const total = rows.length;
  const pages = Math.max(1, Math.ceil(total / size));
  const p = Math.min(Math.max(1, Number(page) || 1), pages);
  const from = total === 0 ? 0 : (p - 1) * size + 1;
  const to = Math.min(total, p * size);
  return { page: p, pages, from, to, total, rows: rows.slice((p - 1) * size, p * size) };
}

/** The footer count. The first page reads "Showing 25 of 140" (n of N); later pages name their rows: "Showing 26–50 of 140". */
export function showingText({ from, to, total }) {
  const n = (v) => v.toLocaleString('en-US');
  if (total === 0) return 'Showing 0 of 0';
  return from === 1 ? `Showing ${n(to)} of ${n(total)}` : `Showing ${n(from)}–${n(to)} of ${n(total)}`;
}

// ---- route handlers and the tables they reach (graph tool) ------------------------------------

/** WHERE clause matching a set of endpoint rows by name, file and line. */
function routeWhere(rows) {
  return rows.map((r) => `(ep.name = ${sqlQuote(r.name)} AND f.path = ${sqlQuote(r.path)} AND ep.start_line = ${Number(r.line) | 0})`).join(' OR ');
}

const QUAL = (a) => `COALESCE(NULLIF(substr(${a}.fqn, instr(${a}.fqn, ':') + 1), ''), ${a}.name)`;

/**
 * The function that answers each route (the EXPOSES edge) and how sure the index is.
 * Columns: ename, epath, eline, hname, hpath, hline, conf
 */
export function handlersSql(rows) {
  return `SELECT ep.name AS ename, f.path AS epath, ep.start_line AS eline, ${QUAL('h')} AS hname, hf.path AS hpath, h.start_line AS hline, e.confidence AS conf
FROM symbols ep JOIN files f ON f.id = ep.file_id
JOIN edges e ON e.src_id = ep.id AND e.kind = 'EXPOSES'
JOIN symbols h ON h.id = e.dst_id JOIN files hf ON hf.id = h.file_id
WHERE ep.kind = 'endpoint' AND (${routeWhere(rows) || '0'})`;
}

/** @returns {Map<string, {name: string, path: string, line: number, grade: string}>} keyed by routeKey */
export function parseHandlers(text) {
  const out = new Map();
  for (const r of graphTable(text)) {
    const key = routeKey({ name: r.ename, path: r.epath, line: r.eline });
    if (!out.has(key)) out.set(key, { name: r.hname, path: r.hpath, line: Number(r.hline) || 0, grade: gradeOf(r.conf) });
  }
  return out;
}

/** How many distinct tables each route's handler reaches within four hops (calls and interface implementations). */
export function routeTableCountsSql(rows) {
  return `WITH RECURSIVE ep(eid, ename, epath, eline, hid) AS (
  SELECT ep.id, ep.name, f.path, ep.start_line, e.dst_id FROM symbols ep JOIN files f ON f.id = ep.file_id
  JOIN edges e ON e.src_id = ep.id AND e.kind = 'EXPOSES'
  WHERE ep.kind = 'endpoint' AND (${routeWhere(rows) || '0'})
), r(root, id, depth) AS (
  SELECT eid, hid, 0 FROM ep
  UNION
  SELECT r.root, e.dst_id, r.depth + 1 FROM r JOIN edges e ON e.src_id = r.id AND e.kind = 'CALLS' WHERE r.depth < 4
  UNION
  SELECT r.root, e.src_id, r.depth + 1 FROM r JOIN edges e ON e.dst_id = r.id AND e.kind = 'IMPLEMENTS' JOIN symbols d ON d.id = e.src_id JOIN files df ON df.id = d.file_id
  WHERE r.depth < 4 AND df.path NOT LIKE '%_test.%' AND df.path NOT LIKE '%.test.%' AND df.path NOT LIKE '%.spec.%'
  LIMIT 20000
)
SELECT ep.ename AS ename, ep.epath AS epath, ep.eline AS eline,
  (SELECT count(DISTINCT t.dst_id) FROM r JOIN edges t ON t.src_id = r.id AND t.kind IN ('READS', 'WRITES') WHERE r.root = ep.eid) AS ntables
FROM ep`;
}

/** @returns {Map<string, number>} keyed by routeKey */
export function parseTableCounts(text) {
  const out = new Map();
  for (const r of graphTable(text)) out.set(routeKey({ name: r.ename, path: r.epath, line: r.eline }), Number(r.ntables) || 0);
  return out;
}

/** Who calls this route from another service (CONSUMES edges). Columns: who, path, line, conf, efile, eline */
export function routeConsumersSql(route) {
  return `SELECT ${QUAL('s')} AS who, sf.path AS path, s.start_line AS line, e.confidence AS conf, e.evidence_file AS efile, e.evidence_line AS eline
FROM symbols ep JOIN files f ON f.id = ep.file_id
JOIN edges e ON e.dst_id = ep.id AND e.kind = 'CONSUMES'
JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
WHERE ep.kind = 'endpoint' AND ep.name = ${sqlQuote(route.name)} AND f.path = ${sqlQuote(route.path)} AND ep.start_line = ${Number(route.line) | 0}
ORDER BY sf.path, s.start_line`;
}

/** @returns {{name: string, path: string, line: number, grade: string, at: string}[]} */
export function parseConsumers(text) {
  return graphTable(text).map((r) => ({ name: r.who, path: r.path, line: Number(r.line) || 0, grade: gradeOf(r.conf), at: r.efile ? `${r.efile}:${r.eline}` : '' }));
}

// ---- tables ---------------------------------------------------------------------------------

/**
 * @typedef {{name: string, reads: number|null, writes: number|null, declared: boolean|null, why: string}} TableRow
 * @returns {{rows: TableRow[], notes: string[], total: number, truncated: boolean, reason: string}} total counts the rows the tool cut (it returns at most 50)
 */
export function parseTables(answer) {
  const rows = itemsOf(answer).filter((i) => i.name).map((i) => {
    const why = typeof i.why === 'string' ? i.why : '';
    const reads = /(\d+)\s+read\(s\)/.exec(why);
    const writes = /(\d+)\s+write\(s\)/.exec(why);
    let declared = null;
    if (/declared in this repository/i.test(why) && !/not declared/i.test(why)) declared = true;
    else if (/not declared|no migration|declared elsewhere|owned by another/i.test(why)) declared = false;
    return { name: String(i.name), reads: reads ? Number(reads[1]) : null, writes: writes ? Number(writes[1]) : null, declared, why };
  });
  return { rows, notes: notesOf(answer), ...listPage(answer, rows.length) };
}

/**
 * People of the code that touches a table or a setting, from references rows.
 * @returns {{writers: Ref[], readers: Ref[], others: Ref[], page: ReturnType<typeof pageOf>, notes: string[], rel: ReturnType<typeof reliabilityOf>}}
 * @typedef {{key: string, name: string, path: string, line: number, kind: string, why: string, grade: string}} Ref
 */
export function parseReferences(answer) {
  const refs = itemsOf(answer).filter((i) => i.name).map((i) => ({
    key: [i.name, i.path, i.line, i.kind].join('@'), name: String(i.name), path: String(i.path || ''), line: Number(i.line) || 0,
    kind: String(i.kind || ''), why: typeof i.why === 'string' ? i.why : '', grade: gradeOf(i.confidence),
  }));
  return {
    writers: refs.filter((r) => r.kind === 'writes'), readers: refs.filter((r) => r.kind === 'reads' || r.kind === 'configured_by'),
    others: refs.filter((r) => !['writes', 'reads', 'configured_by'].includes(r.kind)), page: pageOf(answer, refs.length),
    notes: notesOf(answer), rel: reliabilityOf(answer),
  };
}

/** First definition of a name (path and line), from a symbol/definition answer; null when none. */
export function firstDefinition(answer) {
  const it = itemsOf(answer).find((i) => i.path && i.name);
  return it ? { name: qualifiedName(it), path: String(it.path), line: Number(it.line) || 0, kind: String(it.kind || '') } : null;
}

// ---- events (events tool) -------------------------------------------------------------------

const ORDER = ['exact', 'high', 'medium', 'low'];
const actorOf = (a) => ({
  name: qualifiedName({ name: a.symbol_name, fqn: a.symbol_fqn, path: a.file_path }) || String(a.symbol_name || ''),
  path: String(a.file_path || ''), line: Number(a.line) || 0, grade: gradeOf(a.confidence), at: a.file_path ? `${a.file_path}:${Number(a.line) || 0}` : '',
});
/**
 * One row per topic. `grade` is the weakest link across its producers and consumers, so a badge never claims more than the
 * least certain edge; '' when nothing sends or listens.
 * @returns {{events: {key: string, name: string, broker: string, senders: Actor[], listeners: Actor[], grade: string}[], total: number, note: string}}
 * @typedef {{name: string, path: string, line: number, grade: string, at: string}} Actor
 */
export function parseEvents(answer) {
  const r = resultOf(answer);
  const topics = Array.isArray(r.topics) ? r.topics : [];
  const events = topics.filter((t) => t && t.topic).map((t) => {
    const senders = (Array.isArray(t.producers) ? t.producers : []).map(actorOf);
    const listeners = (Array.isArray(t.consumers) ? t.consumers : []).map(actorOf);
    let grade = '';
    for (const a of [...senders, ...listeners]) if (!grade || ORDER.indexOf(a.grade) > ORDER.indexOf(grade)) grade = a.grade;
    return { key: String(t.topic), name: String(t.topic), broker: String(t.broker || ''), senders, listeners, grade };
  });
  return { events, total: Number.isFinite(Number(r.total)) ? Number(r.total) : events.length, note: typeof r.note === 'string' ? r.note : '' };
}

// ---- settings keys --------------------------------------------------------------------------

/**
 * One configuration key as the config tool answered.
 * status: 'declared' (declared and read), 'unread' (declared, never read), 'undeclared' (read, not declared), 'unknown' (neither).
 * @returns {{key: string, found: boolean, declared: {path: string, line: number}|null, readers: number|null, status: 'declared'|'unread'|'undeclared'|'unknown', notes: string[], summary: string, why: string}}
 */
export function parseConfigKey(answer, key) {
  const it = itemsOf(answer).find((i) => i.kind === 'config_key');
  const notes = notesOf(answer);
  const summary = String(resultOf(answer).summary || '');
  if (!it) return { key, found: false, declared: null, readers: null, status: 'unknown', notes, summary, why: '' };
  const why = typeof it.why === 'string' ? it.why : '';
  const rd = /(\d+)\s+reader\(s\)/.exec(why);
  const readers = rd ? Number(rd[1]) : null;
  const isDeclared = /declared at /i.test(why) && !/not declared/i.test(why);
  const status = !isDeclared ? 'undeclared' : readers === 0 ? 'unread' : 'declared';
  return { key: String(it.name || key), found: true, declared: isDeclared ? { path: String(it.path || ''), line: Number(it.line) || 0 } : null, readers, status, notes, summary, why };
}

/**
 * Every key, from config with no key (paged). Each row has the shape parseConfigKey returns.
 * why: 'declared: 3 read(s); declared in config/prod.yml:3' | 'declared: declared in .graphlume.yml:3, read by graphlume rather than by code'
 *      | 'unread: declared in config/prod.yml:7, read by no code ...' | 'undeclared: 1 read(s), declared nowhere; read at <file>:<line>'
 * For an undeclared key, path and line are where it is read; for the others, where it is declared.
 */
export function parseConfigList(answer) {
  const rows = itemsOf(answer).filter((i) => i.kind === 'config_key' && i.name).map((i) => {
    const why = typeof i.why === 'string' ? i.why : '';
    const m = /^(declared|unread|undeclared):/i.exec(why);
    const status = m ? m[1].toLowerCase() : 'unknown';
    const rd = /(\d+)\s+read\(s\)/.exec(why);
    const byTool = /read by graphlume/i.test(why);
    const readers = rd ? Number(rd[1]) : status === 'unread' ? 0 : null;
    const at = { path: String(i.path || ''), line: Number(i.line) || 0 };
    return {
      key: String(i.name), found: true, status, readers, byTool, why, notes: [], summary: '',
      declared: status === 'undeclared' ? null : at, readAt: status === 'undeclared' ? at : null,
    };
  });
  return { rows, notes: notesOf(answer), summary: String(resultOf(answer).summary || ''), ...listPage(answer, rows.length) };
}

/** Chip tone and word for a key's status. Declared and read is fine; anything else is a mismatch worth a look. */
export function configStatus(status) {
  if (status === 'declared') return { word: 'Declared', tone: 'ok' };
  if (status === 'unknown') return { word: 'Not found', tone: 'default' };
  return { word: 'Mismatch', tone: 'warn' };
}

/** One sentence for what the mismatch is, in words. */
export function configMeaning(status) {
  if (status === 'undeclared') return 'Read by the code but not declared in any settings file.';
  if (status === 'unread') return 'Declared in a settings file but never read by code the index recognises.';
  if (status === 'declared') return 'Declared in a settings file and read by code.';
  return 'No setting with this name is declared or read anywhere the index looked.';
}

// ---- CSV export -----------------------------------------------------------------------------

/** One CSV cell: quoted when needed, and a leading = + - @ is neutralised so a spreadsheet will not run it as a formula. */
export function csvCell(v) {
  let s = v === null || v === undefined ? '' : String(v);
  if (/^[=+\-@]/.test(s)) s = "'" + s;
  return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}

/** @param {string[]} header @param {any[][]} rows */
export function toCsv(header, rows) {
  return [header, ...rows].map((r) => r.map(csvCell).join(',')).join('\r\n') + '\r\n';
}
