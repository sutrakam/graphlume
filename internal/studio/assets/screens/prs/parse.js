// Pull request review: parse the answers of `changes` and `owners`, aggregate reviewers, build the PR comment.
// Pure functions, unit tested. Prefers the structured `result`; falls back to the text. Nothing here invents a figure.

function resultOf(answer) {
  return answer && answer.result && typeof answer.result === 'object' ? answer.result : null;
}

function textOf(answer) {
  return (answer && typeof answer.text === 'string') ? answer.text : '';
}

/** "- changed Name  path  [confidence=exact]  (why)" rows of the INFERRED section. */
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
    out.push({ kind: m[1], name: m[2], path: m[3], line: m[4] ? Number(m[4]) : undefined, confidence: attrs.confidence, why: m[6] || '' });
  }
  return out;
}

/** The route's range, "base..head", split. A missing head means HEAD. Three dots are read as two. */
export function parseRange(range) {
  const s = String(range || '').trim().replace('...', '..');
  if (!s) return { base: '', head: 'HEAD' };
  const i = s.indexOf('..');
  if (i < 0) return { base: s, head: 'HEAD' };
  return { base: s.slice(0, i), head: s.slice(i + 2) || 'HEAD' };
}

/** The route parameter for a base and head. */
export function rangeOf(base, head) {
  return String(base).trim() + '..' + (String(head).trim() || 'HEAD');
}

const RISK_TONE = { low: 'ex', medium: 'me', moderate: 'me', high: 'crit', critical: 'crit' };

/** Tone name for the risk word. */
export function riskTone(level) {
  return RISK_TONE[String(level || '').toLowerCase()] || 'mut';
}

/** "src/a.go:Type.Method" -> "Type.Method"; "config:a.b" -> "a.b". */
export function qualifiedName(fqn, name) {
  const s = String(fqn || '');
  const i = s.indexOf(':');
  return i >= 0 && s.slice(i + 1) ? s.slice(i + 1) : String(name || '');
}

/**
 * @typedef {{name: string, qualified: string, path: string, why: string, direct: number, further: number, added: boolean, config: boolean}} Changed
 * @typedef {{name: string, qualified: string, path: string, confidence: string, hops?: number}} Reach
 * @returns {{status: 'ok'|'empty'|'bad_range', summary: string, message: string, range: string, symbols: number, files: number, reached: number, tests: number,
 *   risk: string, score?: number, depth?: number, changed: Changed[], reachedItems: Reach[], testItems: Reach[], limits: {kind: string, text: string}[],
 *   notes: string[], listTruncated: boolean, reason: string, verdict: string}}
 */
export function parseChanges(answer) {
  const r = resultOf(answer);
  const text = textOf(answer);
  const summary = String((r && r.summary) || (text.split('\n').find((l) => l && !l.startsWith('===')) || ''));
  const notes = r && Array.isArray(r.notes) ? r.notes.map(String) : text.split('\n').filter((l) => l.startsWith('note: ')).map((l) => l.slice(6));
  const base = { summary, message: '', range: '', symbols: 0, files: 0, reached: 0, tests: 0, risk: '', orHigher: false, changed: [], reachedItems: [], testItems: [], limits: [], notes, listTruncated: false, reason: String((r && r.truncated_reason) || ''), verdict: String((r && r.verdict && r.verdict.status) || ''), page: pageOf(r) };
  const head = /(\S+) changes (\d+) symbol\(s\) in (\d+) file\(s\) and can reach (\d+) more, (\d+) of them tests\./.exec(summary);
  if (!head) return { ...base, status: 'bad_range', message: summary.replace(/^INCOMPLETE — [^.]*\. /, '') };
  const risk = parseRisk(summary.slice(head.index + head[0].length));
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(text);
  const out = { ...base, range: head[1], symbols: Number(head[2]), files: Number(head[3]), reached: Number(head[4]), tests: Number(head[5]), ...risk };
  for (const it of items) {
    const name = String(it.name || '');
    const path = String(it.path || '');
    const qualified = qualifiedName(it.fqn, name);
    if (it.kind === 'changed') {
      const w = String(it.why || '');
      const d = /(\d+) direct, (\d+) further/.exec(w);
      out.changed.push({ name, qualified, path, why: w, direct: d ? Number(d[1]) : 0, further: d ? Number(d[2]) : 0, added: /^added/.test(w), config: String(it.fqn || '').startsWith('config:') });
    } else if (it.kind === 'reached' || it.kind === 'test') {
      const hops = /(\d+) hop/.exec(String(it.why || ''));
      const row = { name, qualified, path, confidence: String(it.confidence || 'low').toLowerCase(), hops: hops ? Number(hops[1]) : undefined };
      (it.kind === 'test' ? out.testItems : out.reachedItems).push(row);
    } else if (it.kind === 'file') {
      (out.fileItems = out.fileItems || []).push({ path, why: String(it.why || '') });
    }
  }
  out.listTruncated = out.changed.length < out.symbols || out.reachedItems.length + out.testItems.length < out.reached;
  const seen = new Set();
  for (const n of notes) {
    const m = /^NOT VISIBLE \((\w+)\): (.*)$/s.exec(n);
    if (m && !seen.has(m[1])) { seen.add(m[1]); out.limits.push({ kind: m[1], text: m[2] }); }
  }
  out.status = out.symbols === 0 && out.files === 0 ? 'empty' : 'ok';
  return out;
}

/** The page block of an answer: { total, nextOffset, offset } or null. */
export function pageOf(r) {
  const p = r && r.page && typeof r.page === 'object' ? r.page : null;
  if (!p || !Number.isFinite(Number(p.total))) return null;
  return { total: Number(p.total), offset: Number(p.offset) || 0, nextOffset: Number(p.next_offset) || 0 };
}

/**
 * The risk clause of the summary, as the tool words it: "Risk high (61/100).", "Risk moderate or higher (score 25 counts only ...)",
 * "Risk low or higher (5/100; cut at depth 3)", "Risk unknown: ...".
 * @returns {{risk: string, orHigher: boolean, score?: number, depth?: number}}
 */
export function parseRisk(text) {
  const m = /Risk (\w+)( or higher)?(?: \((?:score )?(\d+)(?:\/100)?([^)]*)\))?/.exec(String(text || ''));
  if (!m) return { risk: '', orHigher: false };
  const depth = /cut at depth (\d+)/.exec(m[4] || '');
  return { risk: m[1].toLowerCase(), orHigher: !!m[2], score: m[3] !== undefined ? Number(m[3]) : undefined, depth: depth ? Number(depth[1]) : undefined };
}

/** The risk as words for the screen: "Moderate or higher", "Unknown", "Not rated". */
export function riskWord(d) {
  if (!d.risk) return 'Not rated';
  return d.risk[0].toUpperCase() + d.risk.slice(1) + (d.orHigher ? ' or higher' : '');
}

/** A range error in plain words: an unknown revision is named; anything else keeps the tool's first sentence. */
export function plainRangeError(message) {
  const m = String(message || '');
  const rev = /resolve revision "([^"]+)"/.exec(m) || /revision "?([^"\s:]+)"?:? (?:not found|unknown)/.exec(m);
  if (rev) return 'There is no branch, tag or commit called “' + rev[1] + '” in this repository.';
  if (/not a git repository/i.test(m)) return 'This project is not a git repository, so there is no range of commits to read.';
  const first = /^(The range \S+ could not be read)/.exec(m);
  return first ? first[1] + '.' : (m.split(': ')[0] || 'The range could not be read.');
}

/** Rows of one list from a `changes` answer asked with kind=…: changed, file, reached or test. */
export function parseChangesPage(answer, kind) {
  const d = parseChanges(answer);
  const rows = kind === 'changed' ? d.changed : kind === 'file' ? (d.fileItems || []) : kind === 'test' ? d.testItems : d.reachedItems;
  return { rows, page: d.page };
}

/** Group 4+ digit runs of a note with thousands separators (a count, never a year-like id inside a word). */
export function groupDigits(text) {
  return String(text || '').replace(/(^|[^\w.])(\d{4,})(?![\w.])/g, (all, pre, n) => pre + Number(n).toLocaleString('en-US'));
}

/** Changed symbols grouped by file, in the order the tool listed them. */
export function changedByFile(changed) {
  const map = new Map();
  for (const c of changed) {
    if (!map.has(c.path)) map.set(c.path, { path: c.path, symbols: 0 });
    map.get(c.path).symbols++;
  }
  return [...map.values()];
}

/** The changed symbols whose reviewers are worth asking about: most dependents first, one per file, at most n, config keys last. */
export function pickForOwners(changed, n = 3) {
  const seen = new Set();
  const ranked = changed.slice().sort((a, b) => Number(a.config) - Number(b.config) || (b.direct + b.further) - (a.direct + a.further));
  const out = [];
  for (const c of ranked) {
    if (c.config || seen.has(c.path)) continue;
    seen.add(c.path);
    out.push(c);
    if (out.length >= n) break;
  }
  return out;
}

/** @returns {{name: string, path: string, why: string}[]} */
export function parseOwners(answer) {
  const r = resultOf(answer);
  const items = r && Array.isArray(r.items) ? r.items : parseInferred(textOf(answer));
  return items.filter((i) => i.kind === 'person').map((i) => ({ name: String(i.name), path: String(i.path || ''), why: String(i.why || '') }));
}

/**
 * Merge the answers of several `owners` calls: one entry per person, ranked by how many of the changed symbols they have context on.
 * @param {{symbol: string, people: {name: string, why: string}[]}[]} answers
 * @returns {{name: string, symbols: string[], why: string}[]}
 */
export function mergeOwners(answers) {
  const map = new Map();
  answers.forEach(({ symbol, people }, order) => {
    people.forEach((p, rank) => {
      if (!map.has(p.name)) map.set(p.name, { name: p.name, symbols: [], why: p.why, best: rank, first: order });
      const e = map.get(p.name);
      e.symbols.push(symbol);
      e.best = Math.min(e.best, rank);
    });
  });
  return [...map.values()].sort((a, b) => b.symbols.length - a.symbols.length || a.best - b.best || a.first - b.first).map(({ name, symbols, why }) => ({ name, symbols, why }));
}

const LIST_MAX = 10;

function list(rows, fmt) {
  const shown = rows.slice(0, LIST_MAX).map(fmt);
  if (rows.length > LIST_MAX) shown.push('- … and ' + (rows.length - LIST_MAX) + ' more');
  return shown;
}

/** Markdown for "Copy as PR comment", from the parsed answer and the reviewers. */
export function buildComment({ range, changes, reviewers }) {
  const c = changes;
  const lines = ['## GraphLume review of `' + range + '`', ''];
  lines.push('**Risk: ' + (c.risk ? riskWord(c) : 'not rated') + '**' + (c.score !== undefined ? ' (' + c.score + ' of 100)' : '') + '. '
    + 'This change touches ' + c.symbols + ' ' + (c.symbols === 1 ? 'symbol' : 'symbols') + ' in ' + c.files + ' ' + (c.files === 1 ? 'file' : 'files')
    + ' and can reach ' + c.reached + ' more, ' + c.tests + ' of them tests.'
    + (c.depth ? ' The analysis was cut at depth ' + c.depth + ', so the real reach may be wider.' : ''), '');
  const files = c.fileItems && c.fileItems.length
    ? c.fileItems.map((f) => { const m = /(\d+) changed symbol/.exec(f.why || ''); return { path: f.path, symbols: m ? Number(m[1]) : 0 }; })
    : changedByFile(c.changed);
  if (files.length) lines.push('### Changed files', ...list(files, (f) => '- `' + f.path + '` (' + f.symbols + ' ' + (f.symbols === 1 ? 'symbol' : 'symbols') + ')'), '');
  if (c.reachedItems.length) lines.push('### Depend on the changes', ...list(c.reachedItems, (r) => '- `' + r.qualified + '` in `' + r.path + '` (' + r.confidence + ')'), '');
  if (c.testItems.length) lines.push('### Tests that reach them', ...list(c.testItems, (t) => '- `' + t.qualified + '` in `' + t.path + '` (' + t.confidence + ')'), '');
  if (reviewers.length) lines.push('### Who has recent context', ...reviewers.map((p) => '- ' + p.name), '', '_From git history: who changed this code lately, not who must approve._', '');
  if (c.limits.length) lines.push('### What GraphLume could not see', ...c.limits.map((l) => '- ' + shortLimit(l.text)), '');
  if (c.listTruncated) lines.push('_The tool listed ' + (c.changed.length + c.reachedItems.length + c.testItems.length) + ' of the items it found._', '');
  return lines.join('\n').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n';
}

/** The first sentence of a note. */
export function firstSentence(text) {
  const m = /^(.+?[.!?])(\s|$)/s.exec(String(text || ''));
  return m ? m[1] : String(text || '');
}

/** A limit in a few words: its first sentence, cut before the first colon, bracket or dash. The whole note stays in the tooltip. */
export function shortLimit(text) {
  const s = firstSentence(text);
  const cut = s.search(/:\s| \(| —/);
  const short = cut > 20 ? s.slice(0, cut) : s;
  return groupDigits(short.replace(/[.,;:\s]+$/, '') + '.');
}

/** "Wrote 61% of ..." style line from the tool's reason for a person, or a plain fallback. */
export function reviewerLine(person) {
  const m = /changed (\d+) of the reached symbol\(s\) \((\d+)%\) across (\d+) file\(s\), in (\d+) commit\(s\), most recently (\S+)/.exec(person.why);
  if (m) return 'Changed ' + m[1] + ' of the symbols this reaches (' + m[2] + '%), last on ' + m[5];
  return person.symbols && person.symbols.length ? 'Recent changes near ' + person.symbols[0] : 'Recently changed this code';
}

/** A tool's own failure text, in one plain line: no metadata header, no codes. A timeout says so. */
export function toolMessage(text) {
  const lines = String(text || '').split('\n').filter((l) => l && !l.startsWith('=== '));
  const code = (lines.find((l) => l.startsWith('error_code: ')) || '').slice(12);
  const body = lines.filter((l) => !/^(error_code|hint): /.test(l))[0] || '';
  if (code === 'cancelled' || /deadline exceeded/.test(body)) return 'The server ran out of time on this request' + (body ? ' (' + body + ').' : '.');
  return body || 'The tool reported an error.';
}
