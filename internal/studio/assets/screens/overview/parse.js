// Parsers for the tool answers the Overview, Settings, Setup and Palette read. Pure functions, no DOM: unit-tested in
// tests/studio/unit/{overview,settings,palette}.test.js with answers captured from the public fixture.
// A tool answer is { tool, text, result?, is_error }. Prefer `result` (structured); fall back to the text.

const num = (s) => Number(String(s).replace(/,/g, ''));

/** Items of a tool answer: result.items when present, otherwise parsed from the "- kind name  path:line  (why)" text lines. */
export function toolItems(answer) {
  if (!answer) return [];
  const r = answer.result;
  if (r && Array.isArray(r.items)) return r.items.filter((i) => i && typeof i === 'object');
  return itemsFromText(answer.text);
}

/** "- endpoint POST /purge-keys  services/x/admin.go:18  (handler: PurgeKeys)" -> { kind, name, path, line, why } */
export function itemsFromText(text) {
  const out = [];
  for (const raw of String(text || '').split('\n')) {
    if (!raw.startsWith('- ')) continue;
    const parts = raw.slice(2).trim().split(/\s{2,}/);
    const head = parts.shift() || '';
    const sp = head.indexOf(' ');
    const kind = sp < 0 ? head : head.slice(0, sp);
    const name = sp < 0 ? '' : head.slice(sp + 1).trim();
    const item = { kind, name };
    for (const p of parts) {
      if (p.startsWith('(') || p.startsWith('[')) item.why = p.replace(/^[([]/, '').replace(/[)\]]$/, '');
      else {
        const m = /^(.*?):(\d+)$/.exec(p);
        if (m) { item.path = m[1]; item.line = Number(m[2]); } else item.path = p;
      }
    }
    out.push(item);
  }
  return out;
}

/** The first markdown table in a `graph` answer's text as an array of { column: value } rows. */
export function parseTable(text) {
  const lines = String(text || '').split('\n').map((l) => l.trim());
  const start = lines.findIndex((l) => l.startsWith('|'));
  if (start < 0 || !lines[start + 1] || !/^\|[\s:|-]+\|$/.test(lines[start + 1])) return [];
  const cells = (l) => l.replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const cols = cells(lines[start]);
  const rows = [];
  for (let i = start + 2; i < lines.length && lines[i].startsWith('|'); i++) {
    const v = cells(lines[i]);
    const row = {};
    cols.forEach((c, k) => { row[c] = v[k] === undefined ? '' : v[k]; });
    rows.push(row);
  }
  return rows;
}

function metaLine(text, key) {
  const m = new RegExp('(?:^|\\s)' + key + ':\\s*([^\\s]+)', 'm').exec(String(text || ''));
  return m ? m[1] : undefined;
}

/**
 * `overview`: what is indexed and how old it is.
 * @returns {{project: string, files: number, symbols: number, relationships: number, status: string, revision?: number,
 *   ageSeconds?: number, headMatches?: boolean, exactShare?: number, builtAtSha?: string, ok: boolean}}
 */
export function parseOverview(answer) {
  const r = (answer && answer.result) || {};
  const text = (answer && answer.text) || '';
  const summary = typeof r.summary === 'string' ? r.summary : (/^(.*? — .*?indexed\.)/m.exec(text) || [])[1] || '';
  const m = /^(.*?) — ([\d,]+) files?, ([\d,]+) symbols?, ([\d,]+) relationships? indexed/.exec(summary);
  const prov = r.provenance || {};
  const revision = r.index_revision !== undefined ? r.index_revision : metaLine(text, 'index_revision');
  return {
    ok: !!m,
    project: m ? m[1] : '',
    files: m ? num(m[2]) : 0,
    symbols: m ? num(m[3]) : 0,
    relationships: m ? num(m[4]) : 0,
    status: String(r.index_status || metaLine(text, 'status') || ''),
    revision: revision === undefined || revision === '' ? undefined : Number(revision),
    ageSeconds: typeof prov.age_seconds === 'number' ? prov.age_seconds : undefined,
    headMatches: typeof prov.head_matches_build === 'boolean' ? prov.head_matches_build : undefined,
    exactShare: typeof prov.exact_share === 'number' ? prov.exact_share : undefined,
    builtAtSha: prov.built_at_sha,
  };
}

/** The state the shell and the Index card show: live | stale | indexing | unknown. */
export function indexState(o) {
  if (!o || !o.ok) return 'unknown';
  const s = o.status.toLowerCase();
  if (s && s !== 'ready' && s !== 'complete' && s !== 'fresh') return /index|run|build/.test(s) ? 'indexing' : 'unknown';
  return o.headMatches === false ? 'stale' : 'live';
}

/** The moment the index was built, from its age in seconds. */
export function builtAt(o, now = Date.now()) {
  return o && typeof o.ageSeconds === 'number' ? new Date(now - o.ageSeconds * 1000) : undefined;
}

/**
 * `coverage`: how much of the code could be resolved, overall and per language.
 * `tiers` is the answer's per-language table (result.languages) when the server sends it, else null.
 * @returns {{languages: {name: string, definitions: number, files: number, resolved: number, named: number, pct: number|null}[],
 *   tiers: {id: string, files: number, definitions: number, compilerFiles: number, share: number, tool: string, tier: 'compiler'|'partial'|'parsed'|'unknown'}[]|null,
 *   resolved?: number, named?: number, pct?: number, byCompiler?: number, ok: boolean}}
 */
export function parseCoverage(answer) {
  const r = (answer && answer.result) || {};
  const items = toolItems(answer).filter((i) => i.kind === 'language');
  const languages = items.map((i) => {
    const why = String(i.why || '');
    const d = /([\d,]+) definition\(s\) in ([\d,]+) file\(s\)/.exec(why);
    const q = /resolved ([\d,]+) of ([\d,]+) references/.exec(why);
    return {
      name: i.name, definitions: d ? num(d[1]) : 0, files: d ? num(d[2]) : 0,
      resolved: q ? num(q[1]) : 0, named: q ? num(q[2]) : 0, pct: q && num(q[2]) ? num(q[1]) / num(q[2]) : null,
    };
  });
  const summary = typeof r.summary === 'string' ? r.summary : (/^resolved .*$/m.exec((answer && answer.text) || '') || [])[0] || '';
  const s = /resolved ([\d,]+) of ([\d,]+) references.*?, ([\d,]+) of them by an imported compiler index/.exec(summary);
  const s2 = /resolved ([\d,]+) of ([\d,]+) references/.exec(summary);
  // the per-language table in numbers (newer servers): how many of each language's files a compiler read, and the tier
  const tiers = Array.isArray(r.languages) ? r.languages.filter((l) => l && typeof l.language === 'string').map((l) => ({
    id: String(l.language).toLowerCase(), files: Number(l.files) || 0, definitions: Number(l.definitions) || 0,
    compilerFiles: Number(l.compiler_files) || 0, share: typeof l.compiler_share === 'number' ? l.compiler_share : 0,
    tool: typeof l.compiler_tool === 'string' ? l.compiler_tool : '',
    tier: ['compiler', 'partial', 'parsed', 'unknown'].includes(l.tier) ? l.tier : 'unknown',
  })) : null;
  return {
    ok: languages.length > 0 || !!s2,
    languages,
    tiers,
    resolved: s2 ? num(s2[1]) : undefined,
    named: s2 ? num(s2[2]) : undefined,
    pct: s2 && num(s2[2]) ? num(s2[1]) / num(s2[2]) : undefined,
    byCompiler: s ? num(s[3]) : undefined,
  };
}

/** `graph` over edges: SELECT confidence, COUNT(*) n -> { exact, high, medium, low, total, share: {…} } */
export function parseConfidenceMix(text) {
  const out = { exact: 0, high: 0, medium: 0, low: 0, total: 0 };
  for (const row of parseTable(text)) {
    const k = String(row.confidence || '').toLowerCase();
    if (k in out && k !== 'total') out[k] += num(row.n);
  }
  out.total = out.exact + out.high + out.medium + out.low;
  out.share = {};
  for (const k of ['exact', 'high', 'medium', 'low']) out.share[k] = out.total ? out[k] / out.total : 0;
  return out;
}

/** A share as words that never round a real count to nothing: "91%", "<1%", "0%". */
export function shareWords(count, total) {
  if (!total || !count) return '0%';
  const p = (count / total) * 100;
  return p < 1 ? '<1%' : Math.round(p) + '%';
}

/** "scip: scip-typescript v0.3.14" -> "scip-typescript"; "go/types (built in)" -> "Go type checker (built in)". */
export function toolName(detail) {
  const d = String(detail || '').trim();
  if (!d) return '';
  if (/^go\/types/.test(d)) return 'Go type checker (built in)';
  const m = /^scip:\s*(\S+)/.exec(d);
  return m ? m[1] : d;
}

/**
 * What proved each language's links, from two cheap `graph` queries (no join over the edges):
 *   files:   SELECT f.language, cc.tool, COUNT(*) FROM compiler_coverage cc JOIN files f ...  (files a compiler indexer covered)
 *   details: SELECT detail, COUNT(*) FROM edges WHERE source = 'compiler' GROUP BY detail      (the tools that produced edges)
 * The Go type checker is built in and leaves no file rows: its edges name it, and it only ever reads Go.
 * @returns {Map<string, {tools: string[], files: number}>} keyed by the lower-case language id
 */
export function languageProof(filesText, detailsText) {
  const by = new Map();
  const add = (lang, tool, files) => {
    const k = String(lang).toLowerCase();
    if (!by.has(k)) by.set(k, { tools: [], files: 0 });
    const e = by.get(k);
    if (tool && !e.tools.includes(tool)) e.tools.push(tool);
    e.files += files;
  };
  for (const r of parseTable(filesText)) if (r.language) add(r.language, toolName('scip: ' + r.tool), num(r.n));
  for (const r of parseTable(detailsText)) if (/^go\/types/.test(r.detail || '')) add('go', toolName(r.detail), 0);
  return by;
}

/**
 * `blindspots`: findings by kind. The tool lists at most 50 items in all and reports the rest under omitted.by_kind, so each
 * kind's count is items + omitted. Separately, the detector stops each KIND at a per-kind cap ("3 categories stopped at 50
 * findings each"): only a kind whose count reached that cap is a lower bound. A cut list (truncated) does not make the other
 * counts uncertain: their omitted rows are counted.
 * @returns {{byKind: Record<string, number>, total: number, truncated: boolean, first: Record<string, object>,
 *   items: Record<string, object[]>, cap: number|null, capped: string[], atLeast: (kind: string) => boolean, anyCapped: boolean}}
 */
export function parseBlindspots(answer) {
  const r = (answer && answer.result) || {};
  const byKind = {};
  const first = {};
  const items = {};
  for (const i of toolItems(answer)) {
    byKind[i.kind] = (byKind[i.kind] || 0) + 1;
    if (!first[i.kind]) first[i.kind] = i;
    (items[i.kind] = items[i.kind] || []).push(i);
  }
  const omitted = r.omitted && Array.isArray(r.omitted.by_kind) ? r.omitted.by_kind : [];
  for (const o of omitted) byKind[o.kind] = (byKind[o.kind] || 0) + Number(o.count || 0);
  if (!omitted.length && !r.omitted) {
    const m = /omitted: \d+ \(([^)]*)\)/.exec((answer && answer.text) || '');
    if (m) m[1].split(/\s+/).forEach((p) => { const [k, n] = p.split('='); if (k && n) byKind[k] = (byKind[k] || 0) + Number(n); });
  }
  const total = Object.values(byKind).reduce((a, b) => a + b, 0);
  const summary = typeof r.summary === 'string' ? r.summary : String((answer && answer.text) || '');
  const cm = /(\d+) categor(?:y|ies) stopped at (\d+) findings?/.exec(summary);
  const cap = cm ? Number(cm[2]) : null;
  const capped = Array.isArray(r.capped_kinds) ? r.capped_kinds.map(String)
    : cap ? Object.keys(byKind).filter((k) => byKind[k] >= cap) : [];
  const set = new Set(capped);
  return { byKind, total, truncated: !!(r.truncated || omitted.length), first, items, cap, capped, anyCapped: set.size > 0, atLeast: (kind) => set.has(kind) };
}

/** `busfactor` summary: "Bus factor of 1: 139 of the 146 measured." -> { ones: 139, measured: 146 }, or null. */
export function parseBusfactorSummary(answer) {
  const r = (answer && answer.result) || {};
  const s = typeof r.summary === 'string' ? r.summary : String((answer && answer.text) || '');
  const m = /Bus factor of 1: (\d+) of the (\d+) measured/.exec(s);
  return m ? { ones: Number(m[1]), measured: Number(m[2]) } : null;
}

/**
 * `hotspots`: files ranked by change frequency x size.
 * @returns {{name: string, path: string, score: number, commits: number, symbols: number, last: string}[]}
 */
export function parseHotspots(answer) {
  return toolItems(answer).filter((i) => i.path).map((i) => {
    const why = String(i.why || '');
    const sc = /score (\d+)/.exec(why);
    const c = /(\d+) commit\(s\)/.exec(why);
    const sy = /(\d+) symbol\(s\)/.exec(why);
    const l = /last changed (\d{4}-\d{2}-\d{2})/.exec(why);
    return { name: i.name || i.path.split('/').pop(), path: i.path, score: sc ? Number(sc[1]) : 0, commits: c ? Number(c[1]) : 0, symbols: sy ? Number(sy[1]) : 0, last: l ? l[1] : '' };
  });
}

/** The folder a path belongs to for the "Where changes are happening" card: its first two segments (one when shallower). */
export function folderOf(path) {
  const seg = String(path || '').split('/').filter(Boolean);
  if (seg.length <= 1) return '(project root)';
  return seg.length === 2 ? seg[0] : seg.slice(0, 2).join('/');
}

/**
 * Roll the hotspot files up to folders. share is the folder's score as a share of the busiest folder's (0..1);
 * level is High at two thirds of it or more, Medium at one third, else Low. These are relative to this project only.
 * @returns {{folder: string, files: number, score: number, share: number, level: 'High'|'Medium'|'Low', top: string}[]}
 */
export function foldersFromHotspots(files, limit = 4) {
  const by = new Map();
  for (const f of files) {
    const k = folderOf(f.path);
    if (!by.has(k)) by.set(k, { folder: k, files: 0, score: 0, top: f.path });
    const e = by.get(k);
    e.files += 1;
    e.score += f.score;
  }
  const list = [...by.values()].sort((a, b) => b.score - a.score || a.folder.localeCompare(b.folder));
  const max = list.length ? list[0].score : 0;
  return list.slice(0, limit).map((e) => {
    const share = max ? e.score / max : 0;
    return { ...e, share, level: share >= 2 / 3 ? 'High' : share >= 1 / 3 ? 'Medium' : 'Low' };
  });
}

/**
 * `structure` (called with depth 2): one row per folder or module.
 * @returns {{path: string, name: string, kind: string, files: number, symbols: number, risk: 'high'|'medium'|'low'|'', tested: number|null}[]}
 */
export function parseStructure(answer) {
  const r = (answer && answer.result) || {};
  const rows = Array.isArray(r.folders) ? r.folders : [];
  return rows.map((f) => ({
    path: String(f.path ?? f.name ?? ''), name: String(f.name ?? f.path ?? ''), kind: String(f.kind || 'folder'),
    files: Number(f.files) || 0, symbols: Number(f.symbols) || 0,
    risk: ['high', 'medium', 'low'].includes(String(f.risk).toLowerCase()) ? String(f.risk).toLowerCase() : '',
    tested: typeof f.tested_pct === 'number' ? f.tested_pct : null,
  })).filter((f) => f.path);
}

/**
 * Where changes are happening, from `structure` folders and the `hotspots` files: each hotspot file counts toward the
 * deepest folder that contains it; the bar is that folder's change score as a share of the busiest folder's. With no
 * hotspots the bar is absent (share null) and folders are ordered by risk. Relative to this project only.
 * @returns {{path: string, files: number, risk: string, share: number|null}[]}
 */
export function rankChangeFolders(folders, hotFiles, limit = 4) {
  const score = new Map();
  if (hotFiles) {
    const real = folders.filter((f) => f.path !== '.').sort((a, b) => b.path.length - a.path.length);
    for (const f of hotFiles) {
      const home = real.find((d) => f.path.startsWith(d.path.replace(/\/$/, '') + '/')) || folders.find((d) => d.path === '.');
      if (home) score.set(home.path, (score.get(home.path) || 0) + f.score);
    }
  }
  const max = Math.max(0, ...score.values());
  const order = { high: 0, medium: 1, low: 2, '': 3 };
  return folders
    .map((f) => ({ path: f.path, files: f.files, risk: f.risk, symbols: f.symbols, share: hotFiles ? (max ? (score.get(f.path) || 0) / max : 0) : null, score: score.get(f.path) || 0 }))
    .sort((a, b) => (hotFiles ? b.score - a.score : 0) || order[a.risk] - order[b.risk] || b.symbols - a.symbols || a.path.localeCompare(b.path))
    .slice(0, limit);
}

/**
 * `busfactor`: directories whose recent work sits with few people.
 * @returns {{name: string, path: string, busFactor: number, commits: number, authors: number, topAuthor: string, topShare: number, last: string, idleDays: number|null}[]}
 */
export function parseBusfactor(answer) {
  const rows = toolItems(answer).filter((i) => i.path || i.name).map((i) => {
    const why = String(i.why || '');
    const bf = /bus factor (\d+): (\d+) commit\(s\) by (\d+) name\(s\); (.*?) (\d+)% \(last change here (\d{4}-\d{2}-\d{2}), idle (\d+)d\)/.exec(why);
    return {
      name: i.name || '', path: i.path || i.name || '',
      busFactor: bf ? Number(bf[1]) : NaN, commits: bf ? Number(bf[2]) : 0, authors: bf ? Number(bf[3]) : 0,
      topAuthor: bf ? bf[4] : '', topShare: bf ? Number(bf[5]) : 0, last: bf ? bf[6] : '', idleDays: bf ? Number(bf[7]) : null,
    };
  });
  // the real number of folders with one maintainer, from the summary; the rows are only the most concentrated few
  const sum = parseBusfactorSummary(answer);
  rows.ones = sum ? sum.ones : rows.filter((d) => d.busFactor === 1).length;
  rows.onesExact = !!sum;
  return rows;
}

/**
 * `policy`: violations grouped by the rule that failed. The answer carries `result.violations` ({ message, severity, rule_id }),
 * and its text has one block per violation ("ERROR graphlume.policy.architecture" then "architecture rule <id> (…)"); the
 * structured list is used when present, the text otherwise.
 * @returns {{rules: {id: string, violations: number, severity: 'error'|'warning'}[], failing: number, violations: number, ok: boolean}}
 */
export function parsePolicy(answer) {
  const by = new Map();
  const add = (id, sev) => {
    if (!by.has(id)) by.set(id, { id, violations: 0, severity: sev });
    by.get(id).violations += 1;
  };
  const list = answer && answer.result && Array.isArray(answer.result.violations) ? answer.result.violations : null;
  if (list) {
    for (const v of list) {
      const m = /rule (\S+) \(/.exec(String(v.message || ''));
      add(m ? m[1] : String(v.rule_id || v.rule || 'policy'), String(v.severity).toLowerCase() === 'error' ? 'error' : 'warning');
    }
  } else {
    const lines = String((answer && answer.text) || '').split('\n');
    for (let i = 0; i < lines.length; i++) {
      const head = /^(ERROR|WARN|WARNING)\b/.exec(lines[i].trim());
      if (!head) continue;
      const m = /rule (\S+) \(/.exec((lines[i + 1] || '').trim());
      add(m ? m[1] : lines[i].trim().split(/\s+/).slice(1).join(' ') || 'policy', head[1] === 'ERROR' ? 'error' : 'warning');
    }
  }
  const rules = [...by.values()];
  const res = (answer && answer.result) || {};
  // "No policy rule was evaluated": there are no rules, which is not the same as none failing
  const evaluated = Array.isArray(res.evaluated) ? res.evaluated.length : null;
  const noRules = !rules.length && (evaluated === 0 || /No policy rule was evaluated|No policy: block/i.test(String((answer && answer.text) || '')));
  return { rules, failing: rules.length, violations: rules.reduce((a, r) => a + r.violations, 0), evaluated, noRules, ok: !(answer && answer.is_error) };
}

/** A link to one symbol a blind spot names, when it names one with a path. */
function symbolRoute(item) {
  if (!item || !item.name || !item.path) return null;
  return { route: '/symbol/' + encodeURIComponent(item.name), query: { path: item.path, ...(item.line ? { line: item.line } : {}) } };
}

/**
 * Compose the "Needs attention" list from what the tools answered. `src` has a key only for a tool that answered:
 * { policy, blindspots, busfactor, vulns }. Most urgent first; a tool that did not answer contributes nothing.
 * Each row names its destination as { route, query }: the item itself when the row is about one thing (a rule, a folder, the
 * one function), else the list of that kind (`kind` on Health, which picks the blind-spot group).
 * "At least" is said only where the count is a lower bound: a blind-spot kind the detector stopped at its cap.
 */
export function attentionRows(src, limit = Infinity) {
  const rows = [];
  const plural = (n, w) => n + ' ' + w + (n === 1 ? '' : 's');
  if (src.policy) {
    for (const r of src.policy.rules.filter((x) => x.severity === 'error')) {
      rows.push({ id: 'rule:' + r.id, group: 'rule', tone: 'crit', icon: 'alert', title: 'Rule “' + r.id + '” is failing',
        sub: plural(r.violations, 'violation') + ' in the latest index.', label: 'See violations', route: '/rules/' + encodeURIComponent(r.id) });
    }
  }
  if (src.vulns && src.vulns.count > 0) {
    rows.push({ id: 'vulns', group: 'advisory', tone: 'crit', icon: 'dependencies', title: plural(src.vulns.count, 'dependency') + ' fall in an affected range',
      sub: 'Advisories you supplied name versions you use.', label: 'Open advisories', route: '/deps/vulns' });
  }
  const bs = src.blindspots;
  const lb = (k) => (bs && bs.atLeast && bs.atLeast(k) ? 'At least ' : '');
  // one finding: open it; several: open that group of blind spots
  const target = (kind, n) => {
    const one = n === 1 && bs.items && bs.items[kind] && bs.items[kind].length === 1 ? symbolRoute(bs.items[kind][0]) : null;
    return one || { route: '/health', query: { kind } };
  };
  if (bs) {
    const b = bs.byKind;
    if (b.untested_critical) rows.push({ id: 'untested', group: 'risk', count: b.untested_critical, atLeast: !!lb('untested_critical'), tone: 'warn', icon: 'alert', title: lb('untested_critical') + plural(b.untested_critical, 'busy function') + ' with no test',
      sub: 'Many other functions depend on them and nothing tests them.', label: b.untested_critical === 1 ? 'Open it' : 'See them', ...target('untested_critical', b.untested_critical) });
    if (b.unmapped_endpoint) {
      const one = b.unmapped_endpoint === 1 && bs.items && bs.items.unmapped_endpoint && bs.items.unmapped_endpoint[0];
      rows.push({ id: 'unmapped', group: 'risk', count: b.unmapped_endpoint, atLeast: !!lb('unmapped_endpoint'), tone: 'warn', icon: 'routes', title: lb('unmapped_endpoint') + plural(b.unmapped_endpoint, 'route') + ' with no handler recorded',
        sub: 'The route is real, but the framework’s syntax did not name the function.', label: one ? 'Open the route' : 'See them',
        ...(one && one.name ? { route: '/data', query: { tab: 'routes', q: one.name } } : { route: '/health', query: { kind: 'unmapped_endpoint' } }) });
    }
  }
  if (src.busfactor) {
    for (const d of src.busfactor.filter((x) => x.busFactor === 1).slice(0, 2)) {
      rows.push({ id: 'bus:' + d.path, group: 'ownership', tone: '', icon: 'people', title: 'The ' + d.name + ' folder has one active maintainer',
        sub: d.topAuthor + ' made ' + d.topShare + '% of the recent changes there' + (d.last ? ', last on ' + d.last : '') + '.', label: 'See who knows it',
        // "See who knows it" (the mock's target, People) for that folder: People answers for the scope it is given
        route: '/people', query: { scope: d.path } });
    }
  }
  if (bs) {
    const b = bs.byKind;
    if (b.missing_config) rows.push({ id: 'config', group: 'risk', count: b.missing_config, atLeast: !!lb('missing_config'), tone: 'warn', icon: 'settings', title: lb('missing_config') + plural(b.missing_config, 'setting') + ' read but never declared',
      sub: 'A service can fail at start-up when a key it reads is missing.', label: 'See them', route: '/health', query: { kind: 'missing_config' } });
    if (b.unresolved_call) rows.push({ id: 'unresolved', group: 'risk', count: b.unresolved_call, atLeast: !!lb('unresolved_call'), tone: '', icon: 'graph', title: lb('unresolved_call') + plural(b.unresolved_call, 'call') + ' could not be traced',
      sub: 'Answers about what calls what may be missing these.', label: 'See them', ...target('unresolved_call', b.unresolved_call) });
  }
  return rows.slice(0, limit);
}

/**
 * The "Needs you" figures as real totals, not the rows shown: failing rules (null when no rule is set), advisories, risk
 * findings (the blind spots the list names, summed; atLeast when one of them is capped) and folders with one maintainer
 * (from the busfactor summary). Only groups whose tool answered are present.
 * @returns {{failing?: number|null, advisories?: number, risks?: number, risksAtLeast?: boolean, ownership?: number, ownershipAtLeast?: boolean}}
 */
export function needsTotals(src) {
  const out = {};
  if (src.policy) out.failing = src.policy.noRules ? null : src.policy.failing;
  if (src.vulns) out.advisories = src.vulns.count;
  if (src.blindspots) {
    const risk = attentionRows({ blindspots: src.blindspots }).filter((r) => r.group === 'risk');
    out.risks = risk.reduce((a, r) => a + (r.count || 0), 0);
    out.risksAtLeast = risk.some((r) => r.atLeast);
  }
  if (src.busfactor) { out.ownership = src.busfactor.ones; out.ownershipAtLeast = !src.busfactor.onesExact; }
  return out;
}

/** Counts of the rows by group (the list, not the totals: see needsTotals). */
export function attentionCounts(rows) {
  const n = (g) => rows.filter((r) => r.group === g).length;
  return { failing: n('rule'), advisories: n('advisory'), risks: n('risk'), ownership: n('ownership') };
}

/** `hotspots` summary: "10 file(s) ranked ..., from the last 26 commit(s) touching 43 indexed file(s)." */
export function parseHotspotsSummary(answer) {
  const r = (answer && answer.result) || {};
  const s = typeof r.summary === 'string' ? r.summary : String((answer && answer.text) || '');
  const m = /(\d+) file\(s\) ranked.*?from the last (\d+) commit\(s\) touching (\d+) indexed file\(s\)/.exec(s);
  return m ? { ranked: Number(m[1]), commits: Number(m[2]), files: Number(m[3]) } : null;
}
