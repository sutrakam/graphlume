// Parsers for the Services map. Pure functions, no DOM.
//
// Two sources:
//   estate     { action: 'links' }  the links between the members of a multi-repository estate. Registered only when an
//              estate is configured, so a server without the tool has no estate.
//   endpoints  the HTTP routes of THIS workspace, used to draw a single-workspace map when there is no estate.
// Nothing is invented: a node exists because a link or a route names it, a line exists because a link names it.

const arr = (v) => (Array.isArray(v) ? v : []);
const str = (v) => (typeof v === 'string' ? v : '');
const num = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0);

const GRADE_RANK = { exact: 4, high: 3, medium: 2, low: 1 };
export const gradeRank = (g) => GRADE_RANK[String(g || '').toLowerCase()] || 0;
const weakest = (items) => items.reduce((w, i) => (gradeRank(i.confidence) < gradeRank(w) || !w ? i.confidence : w), '');

/** Split 'a/b/c.ts:30' style location parts. */
function loc(path, line) { return path ? path + (line ? ':' + line : '') : ''; }

/**
 * One row of the estate answer -> a link item, or null for a kind this screen does not know.
 * http_link         fqn 'A -> B METHOD /path', name 'A:Caller', path:line = the call, why names the route.
 * go_function_link  fqn 'A -> B:Func' (also go_method_link)
 * shared_table      name 'm1,m2:table', why says who writes and who reads.
 */
export function parseItem(it) {
  const kind = str(it.kind);
  const confidence = str(it.confidence);
  const why = str(it.why);
  if (kind === 'http_link') {
    const m = /^(\S+) -> (\S+) (\S+) (.*)$/.exec(str(it.fqn));
    if (!m) return null;
    const route = /answered in (\S+) by (\S+?) \((.+?):(\d+)\)/.exec(why);
    const match = /; (\w+) match\s*$/.exec(why);
    const caller = str(it.name).includes(':') ? str(it.name).slice(str(it.name).indexOf(':') + 1) : str(it.name);
    return {
      kind, from: m[1], to: m[2], method: m[3], route: m[4], confidence, why,
      caller, callFile: str(it.path), callLine: num(it.line), callAt: loc(str(it.path), num(it.line)),
      handler: route ? route[2].slice(route[2].indexOf(':') + 1) : '', routeFile: route ? route[3] : '', routeLine: route ? num(route[4]) : 0,
      routeAt: route ? route[3] + ':' + route[4] : '', match: match ? match[1] : '',
    };
  }
  if (kind === 'go_function_link' || kind === 'go_method_link') {
    const m = /^(\S+) -> ([^:\s]+):(.+)$/.exec(str(it.fqn));
    if (!m) return null;
    const caller = str(it.name).includes(':') ? str(it.name).slice(str(it.name).indexOf(':') + 1) : str(it.name);
    return {
      kind, from: m[1], to: m[2], callee: m[3], confidence, why, caller,
      callFile: str(it.path), callLine: num(it.line), callAt: loc(str(it.path), num(it.line)),
    };
  }
  if (kind === 'shared_table') {
    const name = str(it.name);
    const colon = name.indexOf(':');
    if (colon < 0) return null;
    const members = name.slice(0, colon).split(',').map((s) => s.trim()).filter(Boolean);
    const written = /written by ([^;]+)/.exec(why);
    const read = /read by ([^;]+)/.exec(why);
    const split = (m) => (m ? m[1].split(',').map((s) => s.trim()).filter(Boolean) : []);
    return { kind, table: name.slice(colon + 1), members, writers: split(written), readers: split(read), confidence, why };
  }
  return null;
}

/** @param {any} data the `result` of one or more estate answers: { items, notes, summary, page } */
export function parseEstate(data) {
  const items = arr(data && data.items).map(parseItem).filter(Boolean);
  const unknown = arr(data && data.items).length - items.length;
  const page = data && data.page ? { total: num(data.page.total), returned: num(data.page.returned), offset: num(data.page.offset), next: data.page.next_offset } : null;
  const notes = arr(data && data.notes).map(str);
  const links = items.filter((i) => i.kind !== 'shared_table');
  const tables = items.filter((i) => i.kind === 'shared_table');

  // One line per ordered pair of members, whatever mix of HTTP and Go calls it carries.
  const pairMap = new Map();
  for (const l of links) {
    const id = l.from + '~' + l.to;
    if (!pairMap.has(id)) pairMap.set(id, { id, from: l.from, to: l.to, items: [] });
    pairMap.get(id).items.push(l);
  }
  const pairs = [...pairMap.values()].map((p) => ({ ...p, confidence: weakest(p.items), http: p.items.filter((i) => i.kind === 'http_link').length, go: p.items.filter((i) => i.kind !== 'http_link').length }));
  const sharedLinks = tables.map((t) => ({ ...t, id: 'table:' + t.table }));

  const names = new Set();
  pairs.forEach((p) => { names.add(p.from); names.add(p.to); });
  sharedLinks.forEach((t) => t.members.forEach((m) => names.add(m)));
  const nodes = [...names].sort().map((name) => ({
    name,
    out: pairs.filter((p) => p.from === name).reduce((a, p) => a + p.items.length, 0),
    in: pairs.filter((p) => p.to === name).reduce((a, p) => a + p.items.length, 0),
    tables: sharedLinks.filter((t) => t.members.includes(name)).map((t) => t.table),
  }));
  return { summary: str(data && data.summary), notes, pairs, tables: sharedLinks, nodes, page, unknown };
}

/** 'member billing-web: no commit was recorded ...' -> { member, text }; other notes -> null. */
export function memberNote(note) {
  const m = /^member (\S+?): (.*)$/.exec(note);
  return m ? { member: m[1], text: m[2] } : null;
}

// ---------------------------------------------------------------- single-workspace map (no estate)

/**
 * Group the routes of this workspace into services by folder: the first two path segments when a top folder holds
 * several services that each have routes (services/a, services/b), otherwise the top folder. A route without a folder
 * belongs to the workspace root. This is a reading of where routes live, not a declared architecture.
 * @param {any} data the `result` of the endpoints tool
 */
export function parseWorkspace(data) {
  const items = arr(data && data.items).filter((i) => str(i.kind) === 'endpoint' || str(i.name)).map((i) => ({ name: str(i.name), path: str(i.path), line: num(i.line), why: str(i.why) }));
  const seg = (p) => p.split('/').filter(Boolean);
  const second = new Map();
  for (const it of items) {
    const s = seg(it.path);
    if (s.length > 1) { if (!second.has(s[0])) second.set(s[0], new Set()); if (s.length > 2) second.get(s[0]).add(s[1]); }
  }
  const keyOf = (p) => {
    const s = seg(p);
    if (s.length < 2) return '';
    return second.has(s[0]) && second.get(s[0]).size > 1 ? s[0] + '/' + s[1] : s[0];
  };
  const by = new Map();
  for (const it of items) {
    const k = keyOf(it.path);
    if (!by.has(k)) by.set(k, []);
    by.get(k).push(it);
  }
  const nodes = [...by.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([folder, routes]) => ({
    folder, name: folder ? folder.split('/').pop() : 'Workspace root', routes: routes.length,
    withHandler: routes.filter((r) => /^handler:/.test(r.why)).length,
  }));
  // One count of routes without a handler, from the same rows the boxes count, so the sentence and the boxes agree. The
  // server's own note says the same for the whole list; it is left out here rather than shown as a second figure.
  const unhandled = nodes.reduce((t, n) => t + n.routes - n.withHandler, 0);
  const all = Math.max(items.length, num(data && data.page && data.page.total));
  const notes = arr(data && data.notes).map(str).filter((n) => !/have no handler recorded/.test(n) && !/^\d+ repeated listing/.test(n));
  return { nodes, total: items.length, all, unhandled, notes, summary: str(data && data.summary) };
}

// ---------------------------------------------------------------- layout

/**
 * Place nodes in columns by call direction (sources left) and rows within a column. Plain numbers for the SVG.
 * `edges` are directed and decide the column. `ties` (shared tables) never move a node's column: a node that has only
 * ties goes under its first partner. Nodes with neither are laid out in a grid below.
 * @param {{name: string}[]} nodes @param {{from: string, to: string}[]} edges @param {{a: string, b: string}[]} [ties]
 */
export function layoutNodes(nodes, edges, ties = [], { w = 190, h = 84, gapX = 140, gapY = 40, x0 = 40, y0 = 40 } = {}) {
  const names = nodes.map((n) => n.name);
  const inCalls = new Set();
  edges.forEach((e) => { inCalls.add(e.from); inCalls.add(e.to); });
  const called = names.filter((n) => inCalls.has(n));
  const rank = Object.fromEntries(called.map((n) => [n, 0]));
  for (let pass = 0; pass < called.length; pass += 1) {
    let changed = false;
    for (const e of edges) {
      if (e.from === e.to || rank[e.from] === undefined || rank[e.to] === undefined) continue;
      if (rank[e.to] < rank[e.from] + 1 && rank[e.from] + 1 < called.length) { rank[e.to] = rank[e.from] + 1; changed = true; }
    }
    if (!changed) break;
  }
  const colCount = new Map(); // column -> rows used
  const col = {};
  const row = {};
  const place = (n, c) => { col[n] = c; row[n] = colCount.get(c) || 0; colCount.set(c, row[n] + 1); };
  called.forEach((n) => place(n, rank[n]));
  const free = names.filter((n) => col[n] === undefined);
  // Table-only nodes sit under the first partner that is already placed.
  for (const n of free) {
    const partner = ties.map((t) => (t.a === n ? t.b : t.b === n ? t.a : null)).find((o) => o && col[o] !== undefined);
    if (partner !== undefined && partner !== null) place(n, col[partner]);
  }
  const rest = names.filter((n) => col[n] === undefined);
  const maxCol = Math.max(-1, ...Object.values(col));
  const per = Math.max(1, Math.min(3, rest.length));
  const usedRows = Math.max(0, ...[...colCount.values()]);
  rest.forEach((n, i) => { col[n] = i % per; row[n] = usedRows + Math.floor(i / per) + (usedRows ? 0 : 0); });
  const pos = {};
  let height = 0; let cols = 0;
  names.forEach((n) => {
    pos[n] = { x: x0 + col[n] * (w + gapX), y: y0 + row[n] * (h + gapY), w, h };
    height = Math.max(height, pos[n].y + h);
    cols = Math.max(cols, col[n] + 1);
  });
  void maxCol;
  return { pos, width: x0 * 2 + cols * w + Math.max(0, cols - 1) * gapX, height: height + y0 };
}
