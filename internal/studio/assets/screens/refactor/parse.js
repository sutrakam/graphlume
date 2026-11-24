// Refactor dry run: parse the answers of `rename`, `plan`, `tests`, `patch` and `definition`.
// Pure functions, unit tested. Each parser prefers the structured `result` and falls back to the text, because a tool may answer with text only.
// Nothing here invents a figure: a number is read from the answer or counted from rows the answer contains.

const GRADES = ['exact', 'high', 'medium', 'low'];

/** @param {any} v */
function asNumber(v) {
  const n = Number(v);
  return Number.isFinite(n) ? n : undefined;
}

function resultOf(answer) {
  return answer && answer.result && typeof answer.result === 'object' ? answer.result : null;
}

function textOf(answer) {
  return (answer && typeof answer.text === 'string') ? answer.text : '';
}

/** "- calls Name  path:line  [confidence=exact source=compiler]  (why)" rows of the INFERRED section. */
export function parseInferred(text) {
  const out = [];
  const at = text.indexOf('=== INFERRED ===');
  if (at < 0) return out;
  const re = /^- (\S+) (.+?) {2}(\S+?)(?::(\d+))?(?: {2}\[([^\]]*)\])?(?: {2}\((.*)\))?$/;
  for (const raw of text.slice(at).split('\n')) {
    const m = re.exec(raw);
    if (!m) continue;
    const attrs = {};
    for (const part of (m[5] || '').split(/\s+/)) { const [k, v] = part.split('='); if (k && v) attrs[k] = v; }
    out.push({ kind: m[1], name: m[2], path: m[3], line: m[4] ? Number(m[4]) : undefined, confidence: attrs.confidence, source: attrs.source, why: m[6] || '' });
  }
  return out;
}

/** The SOURCE EVIDENCE blocks of an answer: Map of "path:line" to the verbatim text of the block. */
export function parseEvidence(text) {
  const blocks = new Map();
  const at = String(text || '').indexOf('=== SOURCE EVIDENCE ===');
  if (at < 0) return blocks;
  const parts = text.slice(at).split(/^--- (.+?):(\d+) ---$/m);
  for (let i = 1; i + 2 < parts.length; i += 3) blocks.set(parts[i] + ':' + parts[i + 1], (parts[i + 2] || '').replace(/^\n/, '').replace(/\s+$/, ''));
  return blocks;
}

/** Source lines by number from a `definition` answer: Map of line number to text, from the one definition the answer carries. */
export function definitionLines(answer, path) {
  const out = new Map();
  const put = (first, body) => body.split('\n').forEach((l, i) => out.set(first + i, l));
  const r = resultOf(answer);
  const hit = r && Array.isArray(r.items) ? r.items.find((i) => typeof i.excerpt === 'string' && i.excerpt && (!path || i.path === path) && Number.isFinite(Number(i.line))) : null;
  if (hit) { put(Number(hit.line), hit.excerpt); return out; }
  for (const [key, body] of parseEvidence(textOf(answer))) {
    const m = /^(.+):(\d+)$/.exec(key);
    if (!m || (path && m[1] !== path)) continue;
    put(Number(m[2]), body);
    break;
  }
  return out;
}

function noteLines(answer) {
  const r = resultOf(answer);
  if (r && Array.isArray(r.notes)) return r.notes.map(String);
  return textOf(answer).split('\n').filter((l) => l.startsWith('note: ')).map((l) => l.slice(6));
}

/** The last segment of a qualified name: "PaymentService.Capture" -> "Capture". */
export function shortName(name) {
  const s = String(name || '');
  const i = s.lastIndexOf('.');
  return i >= 0 ? s.slice(i + 1) : s;
}

/** A valid new identifier. The tool does not check; a name with a space would corrupt the code. */
export function identifierOk(name) {
  return /^[\p{L}_$][\p{L}\p{N}_$]*$/u.test(String(name || ''));
}

// ---- rename -------------------------------------------------------------------------------

/**
 * @typedef {{path: string, line: number, confidence: string, why: string, name?: string, source?: string}} Site
 * @returns {{status: 'plan'|'none'|'ambiguous'|'error', summary: string, definition?: {path: string, line: number}, apply: Site[], review: Site[],
 *   total: number, candidates: {name: string, path: string, line?: number, why: string}[], notes: string[], skipped?: number, warning: string, verdict: string}}
 */
export function parseRename(answer) {
  const r = resultOf(answer);
  const text = textOf(answer);
  const summary = String((r && r.summary) || (text.split('\n').find((l) => l && !l.startsWith('===')) || ''));
  const notes = noteLines(answer);
  const base = { summary, apply: [], review: [], total: 0, candidates: [], notes, warning: '', verdict: String((r && r.verdict && r.verdict.status) || '') };
  if (answer && answer.is_error) return { ...base, status: 'error' };
  const outcome = (r && r.outcome) || (/^outcome: (\S+)/m.exec(text) || [])[1];
  if (outcome === 'ambiguous_name') {
    const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
    return { ...base, status: 'ambiguous', candidates: items.filter((i) => i.kind === 'candidate').map((i) => ({ name: i.name, path: i.path, line: asNumber(i.line), why: String(i.why || '') })) };
  }
  const plan = r && r.rename_plan;
  const hasPlan = !!plan || /^rename_apply:/m.test(text);
  if (!hasPlan) return { ...base, status: 'none' };

  const named = new Map();
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
  for (const it of items) named.set(it.path + ':' + it.line, it);
  const site = (s) => {
    const it = named.get(s.path + ':' + s.line) || {};
    return {
      path: String(s.path), line: Number(s.line), confidence: String(s.confidence || it.confidence || 'low').toLowerCase(), why: String(s.why || it.why || ''),
      name: it.name ? String(it.name) : undefined, source: it.source, text: typeof s.text === 'string' ? s.text : undefined,
    };
  };
  let apply; let review;
  if (plan) { apply = (plan.apply || []).map(site); review = (plan.review || []).map(site); } else {
    apply = []; review = [];
    let mode = null;
    for (const l of text.split('\n')) {
      if (l.startsWith('rename_apply:')) mode = apply; else if (l.startsWith('rename_review:')) mode = review; else if (l.startsWith('=== ')) mode = null;
      const m = mode && /^ {2}- (\S+?):(\d+) {2}\[confidence=(\w+)\]/.exec(l);
      if (m) mode.push(site({ path: m[1], line: Number(m[2]), confidence: m[3] }));
    }
  }
  const def = plan && plan.definition && plan.definition.path ? [null, String(plan.definition.path), String(plan.definition.line)] : /\((\S+?):(\d+)\) to "/.exec(summary);
  const defText = plan && plan.definition && typeof plan.definition.text === 'string' ? plan.definition.text : undefined;
  const skippedSites = plan && Array.isArray(plan.skipped) ? plan.skipped.map(site) : [];
  let skipped;
  const refs = notes.map((n) => /References spelled "[^"]+" in this index: \d+\. \d+ bound to this definition, (\d+) bound to other definitions/.exec(n)).find(Boolean);
  if (refs) skipped = Number(refs[1]); else if (notes.some((n) => /^No reference spelled/.test(n))) skipped = 0;
  const page = r && r.page;
  return {
    ...base, status: 'plan', apply, review,
    total: page && asNumber(page.total) !== undefined ? page.total : apply.length + review.length,
    definition: def ? { path: def[1], line: Number(def[2]), ...(defText !== undefined ? { text: defText } : {}) } : undefined,
    skipped, skippedSites, warning: String((plan && plan.warning) || notes.find((n) => /^This plan is NOT complete/.test(n)) || ''),
  };
}

/** Group sites by file: [{path, sites, weakest}] in first-seen order. */
export function groupByFile(sites) {
  const map = new Map();
  for (const s of sites) {
    if (!map.has(s.path)) map.set(s.path, { path: s.path, sites: [] });
    map.get(s.path).sites.push(s);
  }
  return [...map.values()].map((g) => ({ ...g, weakest: weakest(g.sites.map((s) => s.confidence)) }));
}

/** The least certain grade of a list. */
export function weakest(grades) {
  let idx = -1;
  for (const g of grades) idx = Math.max(idx, GRADES.indexOf(g) < 0 ? GRADES.length - 1 : GRADES.indexOf(g));
  return idx < 0 ? 'low' : GRADES[idx];
}

/** The four tiles of the mock, counted from the sites the tool returned (all grades, whichever list they are in). */
export function renameTiles(p) {
  const all = p.apply.concat(p.review);
  const n = (g) => all.filter((s) => g.includes(s.confidence)).length;
  return { exact: n(['exact']), high: n(['high']), decide: n(['medium', 'low']), skipped: p.skipped };
}

// ---- plan, tests ----------------------------------------------------------------------------

/**
 * @returns {{ambiguous: boolean, candidates: {name: string, path: string, line?: number, why: string}[], found: boolean, target?: {path: string, line?: number}, risk: string, score?: number, direct?: number, reached?: number, incomplete: string, reasons: string[], steps: {name: string, path?: string, why: string}[], summary: string, status: string}}
 */
export function parsePlan(answer) {
  const r = resultOf(answer);
  const text = textOf(answer);
  const summary = String((r && r.summary) || (text.split('\n').find((l) => l && !l.startsWith('===')) || ''));
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
  const risk = /Risk (\w+)(?: or higher)? \((\d+)\/100/.exec(summary);
  const direct = /(\d+) direct caller\(s\) found, (\d+) total reached/.exec(summary);
  const target = items.find((i) => i.kind === 'target');
  const rel = r && r.reliability;
  const outcome = (r && r.outcome) || (/^outcome: (\S+)/m.exec(text) || [])[1] || '';
  return {
    ambiguous: outcome === 'ambiguous_name',
    candidates: items.filter((i) => i.kind === 'candidate').map((i) => ({ name: String(i.name), path: String(i.path), line: asNumber(i.line), why: String(i.why || '') })),
    found: !!target,
    status: (rel && rel.level) || '',
    summary,
    target: target ? { path: String(target.path), line: asNumber(target.line) } : undefined,
    risk: risk ? risk[1].toLowerCase() : '',
    score: risk ? Number(risk[2]) : undefined,
    direct: direct ? Number(direct[1]) : undefined,
    reached: direct ? Number(direct[2]) : undefined,
    incomplete: String((rel && rel.lead) || ''),
    reasons: rel && Array.isArray(rel.reasons) ? rel.reasons.map(String) : [],
    steps: items.filter((i) => i.kind === 'plan_step').map((i) => ({ name: String(i.name), path: i.path ? String(i.path) : undefined, why: String(i.why || '') })),
  };
}

/** @returns {{tests: {name: string, path: string, confidence: string, why: string}[], summary: string}} */
export function parseTests(answer) {
  const r = resultOf(answer);
  const text = textOf(answer);
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
  return {
    summary: String((r && r.summary) || ''),
    tests: items.filter((i) => i.kind === 'test').map((i) => ({ name: String(i.name), path: String(i.path), confidence: String(i.confidence || 'low').toLowerCase(), why: String(i.why || '') })),
  };
}

/**
 * A `go test` command for the Go test files among these, or '' when there are none. It runs as given from the project root:
 * each package is tested from its own folder, so the go command finds that folder's module whether the repository has one
 * module at the root, several, or none at the root.
 */
export function testCommand(tests) {
  const byDir = new Map();
  for (const t of tests) {
    if (!/_test\.go$/.test(t.path)) continue;
    const dir = t.path.includes('/') ? t.path.slice(0, t.path.lastIndexOf('/')) : '.';
    if (!byDir.has(dir)) byDir.set(dir, []);
    const names = byDir.get(dir);
    const name = String(t.name).split('.').pop();
    if (!names.includes(name)) names.push(name);
  }
  if (!byDir.size) return '';
  const quote = (d) => (/^[\w./-]+$/.test(d) ? d : "'" + d.replace(/'/g, "'\\''") + "'");
  const run = (names) => "go test -run '^(" + names.join('|') + ")$' .";
  return [...byDir].map(([dir, names]) => (dir === '.' ? run(names) : '(cd ' + quote(dir) + ' && ' + run(names) + ')')).join(' && ');
}

// ---- patch ------------------------------------------------------------------------------------

/**
 * Parse a unified diff the person pasted.
 * @returns {{path: string, adds: number, dels: number, lines: {kind: 'add'|'del'|'ctx'|'gap', n?: number, text: string}[]}[]}
 */
export function parseUnifiedDiff(diff) {
  const files = [];
  let cur = null;
  let oldN = 0;
  let newN = 0;
  for (const raw of String(diff || '').replace(/\r\n/g, '\n').split('\n')) {
    if (raw.startsWith('diff --git ')) { cur = null; continue; }
    if (raw.startsWith('--- ')) { continue; }
    if (raw.startsWith('+++ ')) {
      const p = raw.slice(4).replace(/\t.*$/, '').replace(/^b\//, '');
      cur = { path: p, adds: 0, dels: 0, lines: [] };
      files.push(cur);
      continue;
    }
    if (!cur) continue;
    const h = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(raw);
    if (h) {
      if (cur.lines.length) cur.lines.push({ kind: 'gap', text: '…' });
      oldN = Number(h[1]); newN = Number(h[2]);
      continue;
    }
    if (raw.startsWith('+')) { cur.lines.push({ kind: 'add', n: newN++, text: raw.slice(1) }); cur.adds++; } else if (raw.startsWith('-')) { cur.lines.push({ kind: 'del', n: oldN++, text: raw.slice(1) }); cur.dels++; } else if (raw.startsWith(' ')) { cur.lines.push({ kind: 'ctx', n: newN, text: raw.slice(1) }); oldN++; newN++; }
  }
  return files;
}

/**
 * @returns {{status: 'ok'|'error', message: string, hint: string, verdict: string, summary: string, compileErrors: {path: string, line?: number, why: string}[],
 *   broken: {name: string, path: string, line?: number, why: string}[], notes: string[], newErrors?: number}}
 */
export function parsePatch(answer) {
  const r = resultOf(answer);
  const text = textOf(answer);
  const notes = noteLines(answer);
  if (answer && answer.is_error) {
    const lines = text.split('\n').filter((l) => l && !l.startsWith('===') && !l.startsWith('error_code:'));
    const hint = (lines.find((l) => l.startsWith('hint: ')) || '').slice(6);
    return { status: 'error', message: lines.filter((l) => !l.startsWith('hint: '))[0] || 'The patch could not be checked.', hint, verdict: '', summary: '', compileErrors: [], broken: [], notes };
  }
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
  const verdict = (r && r.verdict && r.verdict.status) || (/^verdict: (\S+)/m.exec(text) || [])[1] || '';
  const first = String((r && r.summary) || text).split('\n').find((l) => l && !l.startsWith('===')) || '';
  const newErr = notes.map((n) => /(\d+) error\(s\) are new with it/.exec(n)).find(Boolean);
  const bucket = (i) => ({ path: String(i.path), line: asNumber(i.line), why: String(i.why || ''), name: String(i.name || '') });
  return {
    status: 'ok', message: '', hint: '', verdict: String(verdict), summary: first, notes,
    compileErrors: items.filter((i) => i.kind === 'compile_error').map(bucket),
    broken: items.filter((i) => i.kind !== 'compile_error').map(bucket),
    newErrors: newErr ? Number(newErr[1]) : undefined,
  };
}

// ---- rendering helpers ------------------------------------------------------------------------

/** Replace the identifier on a line: whole-word matches only. Returns the new text and how many were replaced. */
export function renameLine(text, from, to) {
  if (!from) return { after: text, count: 0 };
  const re = new RegExp('(?<![\\p{L}\\p{N}_$])' + from.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?![\\p{L}\\p{N}_$])', 'gu');
  let count = 0;
  const after = text.replace(re, () => { count++; return to; });
  return { after, count };
}

/** Split a line into plain and highlighted parts around whole-word matches of `word`. */
export function splitAround(text, word) {
  if (!word) return [text];
  const re = new RegExp('(?<![\\p{L}\\p{N}_$])(' + word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')(?![\\p{L}\\p{N}_$])', 'gu');
  const out = [];
  let last = 0;
  for (const m of text.matchAll(re)) {
    if (m.index > last) out.push(text.slice(last, m.index));
    out.push(['fx', m[1]]);
    last = m.index + m[1].length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out.length ? out : [text];
}

/** Markdown for "Copy for agent": the rename as instructions plus every site the tool returned. */
export function agentBrief({ from, to, definition, apply, review, notes }) {
  const row = (s) => '- ' + s.path + ':' + s.line + (s.name ? ' (in ' + s.name + ')' : '') + ' [' + s.confidence + ']';
  const parts = ['# Rename ' + from + ' to ' + to, ''];
  if (definition) parts.push('Definition: ' + definition.path + ':' + definition.line, '');
  parts.push('## Edit these sites (proved by the compiler)', ...(apply.length ? apply.map(row) : ['(none)']), '');
  if (review.length) parts.push('## Check these by hand (not proved)', ...review.map(row), '');
  if (notes.length) parts.push('## Limits', ...notes.map((n) => '- ' + n), '');
  parts.push('Run a search for the old name afterwards: the plan is not complete.');
  return parts.join('\n') + '\n';
}

/**
 * The diff of a rename for one file, from the source lines the server returned.
 * @param {{lines: Map<number, string>, changed: number[], from: string, to: string}} p
 *   lines: known source lines by number; changed: line numbers of the sites; from/to: the old and new identifier.
 * @returns {{rows: {kind: 'ctx'|'del'|'add'|'gap', n?: number, spans: any}[], shown: number, missing: number[]}}
 */
export function buildRenameDiff({ lines, changed, from, to }) {
  const known = new Map();
  const missing = [];
  for (const n of [...new Set(changed)].sort((a, b) => a - b)) {
    const t = lines.get(n);
    const r = t === undefined ? null : renameLine(t, from, to);
    if (r && r.count) known.set(n, { t, after: r.after }); else missing.push(n);
  }
  const order = new Set();
  for (const n of known.keys()) for (const m of [n - 1, n, n + 1]) if (lines.has(m)) order.add(m);
  const rows = [];
  let prev = null;
  for (const n of [...order].sort((a, b) => a - b)) {
    if (prev !== null && n > prev + 1) rows.push({ kind: 'gap', spans: '…' });
    const k = known.get(n);
    if (k) { rows.push({ kind: 'del', n, spans: splitAround(k.t, from) }, { kind: 'add', n, spans: splitAround(k.after, to) }); } else rows.push({ kind: 'ctx', n, spans: lines.get(n) });
    prev = n;
  }
  return { rows, shown: known.size, missing };
}

/** The reason a rename tool refused the new name, or '' when the error is something else. */
export function badNameReason(text) {
  const m = /new_name is not a valid name here: (.+)$/m.exec(String(text || ''));
  if (!m) return '';
  const why = m[1].trim().replace(/\.$/, '');
  return why.charAt(0).toUpperCase() + why.slice(1) + '.';
}

/** Source lines the rename plan carried: Map of "path" -> Map(line -> text), from each site's and the definition's text. */
export function siteLines(p) {
  const out = new Map();
  const put = (path, line, text) => {
    if (typeof text !== 'string' || !path || !line) return;
    if (!out.has(path)) out.set(path, new Map());
    out.get(path).set(line, text);
  };
  for (const s of p.apply.concat(p.review)) put(s.path, s.line, s.text);
  if (p.definition) put(p.definition.path, p.definition.line, p.definition.text);
  return out;
}

/** A tool's own failure text, in one plain line: no metadata header, no codes. A timeout says so. */
export function toolMessage(text) {
  const lines = String(text || '').split('\n').filter((l) => l && !l.startsWith('=== '));
  const code = (lines.find((l) => l.startsWith('error_code: ')) || '').slice(12);
  const body = lines.filter((l) => !/^(error_code|hint): /.test(l))[0] || '';
  if (code === 'cancelled' || /deadline exceeded/.test(body)) return 'The server ran out of time on this request' + (body ? ' (' + body + ').' : '.');
  return body || 'The tool reported an error.';
}
