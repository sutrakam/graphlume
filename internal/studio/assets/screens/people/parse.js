// Parsers for People and test coverage. Pure functions, no DOM.
//
// Tools read:
//   busfactor  folders where recent work sits with the fewest people. Each row is one folder; the figures are in `why`.
//   owners     who has recently changed the code a change to one symbol reaches (the "Ask" column).
//   tests      the tests that reach one symbol, each with a confidence.
//   graph      a read-only SQL query against the index: used for the two lists the other tools cannot give, the
//              most-called functions and the calls into each folder. Its answer is a text table, parsed below.
// Nothing is invented: a figure is read from an answer or counted in one.

const arr = (v) => (Array.isArray(v) ? v : []);
const str = (v) => (typeof v === 'string' ? v : '');
const num = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0);

// ---------------------------------------------------------------- busfactor

const BF = /^bus factor (\d+): (\d+) commit\(s\) by (\d+) name\(s\); (.+?) (\d+)% \(last change here (\d{4}-\d{2}-\d{2}), idle (\d+)d\)$/;

/** One busfactor row: { name, path, busFactor, commits, people, top: {name, share}, last, idleDays, raw }. */
export function parseBusRow(item) {
  const why = str(item.why);
  const m = BF.exec(why);
  const path = str(item.path);
  const base = {
    name: str(item.name) || path.split('/').filter(Boolean).pop() || path, path, raw: why,
  };
  if (!m) return { ...base, busFactor: null, commits: null, people: null, top: null, last: '', idleDays: null };
  return { ...base, busFactor: num(m[1]), commits: num(m[2]), people: num(m[3]), top: { name: m[4], share: num(m[5]) }, last: m[6], idleDays: num(m[7]) };
}

/**
 * @param {any} data the `result` of the busfactor tool. A current server sends `page` (offset, total, next_offset) and
 * `history_window` (months, since, from, to, commits, budget, covered); an older one only the summary sentence.
 */
export function parseBusfactor(data) {
  const rows = arr(data && data.items).filter((i) => str(i.kind) === 'directory' || str(i.path)).map(parseBusRow);
  const summary = str(data && data.summary);
  const win = /(\d+) commit\(s\)(?: in the last \d+ month\(s\))?(?: \([^)]*\))? by (\d+) author name\(s\)/.exec(summary);
  const unmeasured = /(\d+) more had fewer than (\d+) commits/.exec(summary);
  const listed = /^(\d+) of (\d+) measured/.exec(summary);
  const range = arr(data && data.notes).map(str).map((n) => /\((\d{4}-\d{2}-\d{2}) to (\d{4}-\d{2}-\d{2})\)/.exec(n)).find(Boolean);
  const page = data && data.page && typeof data.page === 'object' ? data.page : null;
  const hw = data && data.history_window && typeof data.history_window === 'object' ? data.history_window : null;
  const offset = page ? num(page.offset) : 0;
  return {
    rows, summary, notes: arr(data && data.notes).map(str),
    commits: hw ? num(hw.commits) : win ? num(win[1]) : null, authors: win ? num(win[2]) : null,
    listed: page ? offset + rows.length : listed ? num(listed[1]) : rows.length,
    measured: page ? num(page.total) : listed ? num(listed[2]) : rows.length,
    offset, nextOffset: page && num(page.next_offset) > 0 ? num(page.next_offset) : null,
    unmeasured: unmeasured ? num(unmeasured[1]) : 0, minCommits: unmeasured ? num(unmeasured[2]) : 5,
    from: hw && str(hw.from) ? str(hw.from) : range ? range[1] : '', to: hw && str(hw.to) ? str(hw.to) : range ? range[2] : '',
    window: hw ? {
      months: num(hw.months), since: str(hw.since), commits: num(hw.commits), budget: num(hw.budget),
      covered: hw.covered === true, partial: hw.partial === true, shallow: hw.shallow === true,
    } : null,
  };
}

/** Join the pages of busfactor answers into one: rows in order, the last page's position. */
export function mergeBusPages(first, ...more) {
  return more.reduce((acc, p) => ({ ...acc, rows: acc.rows.concat(p.rows), listed: p.listed, nextOffset: p.nextOffset, measured: p.measured || acc.measured }), first);
}

/**
 * The history the figures come from, in words, for the card's sub line:
 *   'Who changed it in the last 12 months: 1,204 commits, 2025-11-24 to 2026-11-24'
 *   'Who changed it in the newest 5,000 commits (2026-10-27 to 2026-11-24): the commit budget ran out before 12 months'
 */
export function windowWords(d, fmt = (n) => String(n)) {
  const span = d.from && d.to ? d.from + ' to ' + d.to : '';
  const w = d.window;
  const commits = (n) => fmt(n) + (n === 1 ? ' commit' : ' commits');
  if (w && w.months) {
    const months = w.months === 1 ? '1 month' : w.months + ' months';
    if (w.covered) return 'Who changed it in the last ' + months + ': ' + commits(w.commits) + (span ? ', ' + span : '') + (w.shallow ? ' (shallow clone)' : '');
    const why = w.partial ? 'the history is still being read; open this view again to read further' : 'the commit budget ran out before ' + months;
    return 'Who changed it in the newest ' + commits(w.commits) + (span ? ' (' + span + ')' : '') + ': ' + why;
  }
  if (d.commits) return 'Based on who changed it in the last ' + commits(d.commits) + (span ? ' (' + span + ')' : '');
  return 'Based on who changed it in recent commits';
}

/** What losing someone means, from the bus factor: 1 -> only one person; 2 -> thin; 3 or more -> covered. */
export function leaveWord(bf) {
  if (bf === null || bf === undefined) return { label: 'Not measured', tone: '' };
  if (bf <= 1) return { label: 'Only 1 person has changed it', tone: 'crit' };
  if (bf === 2) return { label: 'Thin: 2 people carry it', tone: 'warn' };
  return { label: 'Well covered: ' + bf + ' people', tone: 'ok' };
}

/** 'Nov 21, 2026' style days since a date: 'Today', 'Yesterday', '3 days ago', '2 weeks ago', '5 months ago'. */
export function agoWords(dateStr, now = Date.now()) {
  const t = Date.parse(dateStr + 'T12:00:00Z');
  if (Number.isNaN(t)) return '';
  const days = Math.round((now - t) / 86400000);
  if (days <= 0) return 'Today';
  if (days === 1) return 'Yesterday';
  if (days < 14) return days + ' days ago';
  if (days < 60) return Math.round(days / 7) + ' weeks ago';
  if (days < 730) return Math.round(days / 30) + ' months ago';
  return Math.round(days / 365) + ' years ago';
}

// ---------------------------------------------------------------- owners

/** @param {any} data the `result` of the owners tool -> people, most context first */
export function parseOwners(data) {
  return arr(data && data.items).filter((i) => str(i.kind) === 'person').map((i) => {
    const why = str(i.why);
    const share = /\((\d+)%\)/.exec(why);
    return { name: str(i.name), share: share ? num(share[1]) : null, why };
  });
}

// ---------------------------------------------------------------- tests

/** @param {any} data the `result` of the tests tool */
export function parseTests(data) {
  const items = arr(data && data.items).filter((i) => str(i.kind) === 'test');
  const total = data && data.page && Number.isFinite(Number(data.page.total)) ? num(data.page.total) : items.length;
  const strong = items.filter((i) => ['exact', 'high'].includes(str(i.confidence).toLowerCase())).length;
  const ambiguous = str(data && data.outcome) === 'ambiguous_name';
  return { total, strong, weak: items.length - strong, ambiguous, items };
}

/** The chip for a function's tests: None, Name match only, or the number proven. */
export function testsWord(t) {
  if (!t || t.ambiguous) return { label: 'Not known', tone: '' };
  if (t.strong === 0 && t.total === 0) return { label: 'None', tone: 'crit' };
  if (t.strong === 0) return { label: 'Name match only', tone: 'warn' };
  return { label: t.strong === 1 ? '1 test' : t.strong + ' tests', tone: t.strong === 1 ? 'warn' : 'ok' };
}

// ---------------------------------------------------------------- graph (SQL) answers

/** Parse the markdown table a graph answer prints: '| a | b |\n|---|---|\n| 1 | 2 |' -> [{a: '1', b: '2'}]. */
export function parseSqlTable(text) {
  const lines = str(text).split('\n').filter((l) => l.trim().startsWith('|'));
  if (lines.length < 2) return [];
  const cells = (l) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const head = cells(lines[0]);
  return lines.slice(2).map((l) => { const c = cells(l); return Object.fromEntries(head.map((k, i) => [k, c[i] === undefined ? '' : c[i]])); });
}

const TEST_PATH = `(@@ LIKE '%\\_test.%' ESCAPE '\\' OR @@ LIKE '%.test.%' OR @@ LIKE '%.spec.%' OR @@ LIKE '%/tests/%' OR @@ LIKE '%/test/%' OR @@ LIKE '%/__tests__/%' OR @@ LIKE 'test/%' OR @@ LIKE 'tests/%')`;
const isTest = (col) => TEST_PATH.replace(/@@/g, col);

const calledSql = (hint) => `SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, s.kind AS kind, c.callers AS callers
FROM (SELECT e.dst_id AS id, COUNT(DISTINCT e.src_id) AS callers FROM edges e${hint} WHERE e.kind = 'CALLS' GROUP BY e.dst_id ORDER BY callers DESC LIMIT 400) c
JOIN symbols s ON s.id = c.id JOIN files f ON f.id = s.file_id
WHERE s.kind IN ('function', 'method') AND NOT ${isTest('f.path')}
ORDER BY c.callers DESC, s.name LIMIT 12`;

/**
 * The most-called functions and methods, by how many different callers each has.
 *
 * Callers are counted from the edges alone, through the edges table's unique key (run, src, dst, kind, evidence),
 * which holds every column the count needs, so no table row is read; only the 400 most-called targets are then joined
 * to their symbols and files. Joining first, or letting SQLite read the table rows, took longer than the graph tool's
 * 3 s query limit on a large, cold index (430,000 calls). The answer is the same unless more than 388 of the 400
 * most-called targets are tests or not functions.
 */
export const CALLED_SQL = calledSql(' INDEXED BY sqlite_autoindex_edges_1');
/** The same without the index hint, for an index whose schema names that key differently. */
export const CALLED_SQL_PLAIN = calledSql('');

/** A SQL string literal for a LIKE pattern matching every path under `prefix` ('services/api/'), with % and _ escaped by '\\'. */
export function likePrefix(prefix) {
  const p = String(prefix || '').replace(/[\\%_]/g, (c) => '\\' + c).replace(/'/g, "''");
  return `'${p}%' ESCAPE '\\'`;
}

/**
 * The most-called functions and methods defined under a folder (the chosen scope). The folder's own symbols are found first
 * and only the calls into them counted, through the edges' destination index.
 */
export function calledSqlIn(prefix) {
  return `SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, s.kind AS kind, COUNT(DISTINCT e.src_id) AS callers
FROM files f JOIN symbols s ON s.file_id = f.id JOIN edges e ON e.dst_id = s.id AND e.kind = 'CALLS'
WHERE f.path LIKE ${likePrefix(prefix)} AND s.kind IN ('function', 'method') AND NOT ${isTest('f.path')}
GROUP BY s.id ORDER BY callers DESC, s.name LIMIT 12`;
}

/** FOLDERS_SQL for the folders under `prefix` (the chosen scope); '' is the whole project. */
export function foldersSqlIn(prefix) {
  return prefix ? FOLDERS_SQL.replace("WHERE fe.kind = 'CALLS'", `WHERE fe.kind = 'CALLS' AND df.path LIKE ${likePrefix(prefix)}`) : FOLDERS_SQL;
}

/** Calls into each folder, from other folders, and how many of all calls into it come from tests. Uses the per-file sums. */
export const FOLDERS_SQL = `SELECT rtrim(df.path, replace(df.path, '/', '')) AS folder,
  SUM(fe.n) AS calls_in,
  SUM(CASE WHEN ${isTest('sf.path')} THEN fe.n ELSE 0 END) AS from_tests,
  SUM(CASE WHEN rtrim(sf.path, replace(sf.path, '/', '')) <> rtrim(df.path, replace(df.path, '/', '')) THEN fe.n ELSE 0 END) AS from_other_folders
FROM file_edges fe JOIN files sf ON sf.id = fe.src_file_id JOIN files df ON df.id = fe.dst_file_id
WHERE fe.kind = 'CALLS' AND NOT ${isTest('df.path')}
GROUP BY folder HAVING SUM(fe.n) > 0 ORDER BY from_other_folders DESC, folder LIMIT 12`;

export function parseCalled(text) {
  return parseSqlTable(text).map((r) => ({ name: r.name, fqn: r.fqn, path: r.path, line: num(r.line), kind: r.kind, callers: num(r.callers) })).filter((r) => r.name && r.path);
}

export function parseFolders(text) {
  const rows = parseSqlTable(text).map((r) => {
    const calls = num(r.calls_in);
    const folder = String(r.folder || '').replace(/\/$/, '');
    return { folder, label: folder.split('/').filter(Boolean).pop() || folder || 'Root', callsIn: calls, fromTests: num(r.from_tests), fromOther: num(r.from_other_folders), testedShare: calls ? num(r.from_tests) / calls : 0 };
  }).filter((r) => r.callsIn > 0);
  uniqueLabels(rows);
  return rows;
}

/**
 * Give each folder the shortest label that no other folder shares, by adding parent segments only where needed:
 * 'gateway' stays 'gateway' unless another folder ends in it, then 'payments-core/gateway' and 'internal/gateway', and
 * so on up the path until the two differ ('a/app/services' and 'b/app/services').
 */
export function uniqueLabels(rows) {
  const parts = rows.map((r) => r.folder.split('/').filter(Boolean));
  const depth = rows.map(() => 1);
  for (let round = 0; round < 32; round += 1) {
    const labels = rows.map((r, i) => (parts[i].length ? parts[i].slice(-depth[i]).join('/') : 'Root'));
    const count = {};
    labels.forEach((l) => { count[l] = (count[l] || 0) + 1; });
    let grew = false;
    labels.forEach((l, i) => { if (count[l] > 1 && depth[i] < parts[i].length) { depth[i] += 1; grew = true; } });
    rows.forEach((r, i) => { r.label = labels[i]; });
    if (!grew) break;
  }
  return rows;
}

/**
 * Place point labels so none overlaps another label, any dot, or the axis captions. For each point (in order) the spots
 * around its dot are tried nearest first: right and left of it at the dot's height, then above and below, then rows
 * further up and down; the first spot clear of everything already placed wins. A label placed away from its dot is
 * marked `lead` so a thin line can tie the two. Returns { x, y, anchor, w, lead } per label (dots stay where the data
 * puts them). Text width is estimated at `charW` px per character (12 px semibold), which errs wide.
 * `box` is the plot area: labels stay inside it, above the x axis and right of the y-axis caption.
 */
export function placeLabels(points, { charW = 7.2, lineH = 16, r = 10, box = null } = {}) {
  const placed = [];
  const rect = (x, y, w, anchor) => {
    const left = anchor === 'end' ? x - w : anchor === 'middle' ? x - w / 2 : x;
    return { l: left, r: left + w, t: y - lineH + 4, b: y + 4 };
  };
  const hit = (a, b) => a.l < b.r && b.l < a.r && a.t < b.b && b.t < a.b;
  const dots = points.map((p) => ({ l: p.x - r, r: p.x + r, t: p.y - r, b: p.y + r }));
  const inside = (q) => !box || (q.l >= (box.left || 0) - 24 && q.r <= box.w - 2 && q.t >= 2 && q.b <= (box.bottom || box.h) - 2);
  const spots = (p) => {
    const out = [];
    for (let k = 0; k <= 12; k += 1) {
      for (const dy of k ? [k, -k] : [0]) {
        const y = p.y + 4 + dy * (lineH / 2);
        out.push([p.x + r + 5, y, 'start'], [p.x - r - 5, y, 'end']);
        if (Math.abs(dy) >= 2) out.push([p.x, y + (dy > 0 ? r : -r), 'middle']);
      }
    }
    return out;
  };
  return points.map((p) => {
    const w = String(p.label || '').length * charW + 4;
    for (const [x, y, anchor] of spots(p)) {
      const q = rect(x, y, w, anchor);
      if (inside(q) && !placed.some((o) => hit(o, q)) && !dots.some((o) => hit(o, q))) {
        placed.push(q);
        return { x, y, anchor, w, lead: Math.abs(y - (p.y + 4)) > lineH };
      }
    }
    // Nowhere near is clear: the first row below everything placed that clears the dots, tied to its dot by a line.
    const x = p.x + r + 5;
    let y = p.y + 4;
    for (let n = 0; n < 200; n += 1) {
      const q = rect(x, y, w, 'start');
      if (!placed.some((o) => hit(o, q)) && !dots.some((o) => hit(o, q))) break;
      y += lineH / 2;
    }
    placed.push(rect(x, y, w, 'start'));
    return { x, y, anchor: 'start', w, lead: true };
  });
}

/** Nudge point labels down so two never sit on one another. Returns a y per label (dots stay where the data puts them). */
export function labelRows(points, lineHeight = 14, width = 96) {
  const placed = [];
  return points.map((p) => {
    let y = p.y + 4;
    for (let i = 0; i < 20; i += 1) {
      const clash = placed.find((q) => Math.abs(q.y - y) < lineHeight && Math.abs(q.x - p.x) < width);
      if (!clash) break;
      y = clash.y + lineHeight;
    }
    placed.push({ x: p.x, y });
    return y;
  });
}

/**
 * Scatter positions. x is the share of calls into the folder that come from tests (0 to 1), y the calls from other folders.
 * Returns plain numbers for the SVG plus a tone per point: danger zone (low share, high calls), caution (share under half), fine.
 */
export function scatterPoints(folders, { w = 600, h = 290, left = 50, right = 570, top = 20, bottom = 260 } = {}) {
  const maxY = Math.max(1, ...folders.map((f) => f.fromOther));
  return {
    maxY,
    zone: { x: left, y: top, w: (right - left) / 3, h: (bottom - top) / 3 },
    box: { w, h, left, right, top, bottom },
    points: folders.map((f) => {
      const x = left + f.testedShare * (right - left - 90);
      const y = bottom - 12 - (f.fromOther / maxY) * (bottom - top - 40);
      const danger = f.testedShare <= 1 / 3 && f.fromOther >= (2 / 3) * maxY;
      return { ...f, x, y, tone: danger ? 'crit' : f.testedShare < 0.5 ? 'warn' : 'ok' };
    }),
  };
}

/** Run async tasks at most `n` at a time, keeping order. Errors reject the whole run. */
export async function pool(tasks, n = 4) {
  const out = new Array(tasks.length);
  let next = 0;
  async function worker() { for (;;) { const i = next; next += 1; if (i >= tasks.length) return; out[i] = await tasks[i](); } }
  await Promise.all(Array.from({ length: Math.min(n, tasks.length) }, worker));
  return out;
}
