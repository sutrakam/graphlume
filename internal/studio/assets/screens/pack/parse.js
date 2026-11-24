// Context pack: parse the `context` tool answer, pick items for a budget, render the pack text.
// Pure functions (no DOM) so they are unit tested with node --test. Nothing here invents data:
// every figure comes from the tool's answer, or is counted from the text we build from it.

/** Grade -> how many of four steps a certainty bar fills. Certainty is how sure the link is, not how much the item matters. */
export const GRADE_STEPS = { exact: 4, high: 3, medium: 2, low: 1 };

/** Items asked for per page; the server pages the pack in the order it ranked it. */
export const PAGE_SIZE = 50;

// ---- secret-bearing files ----------------------------------------------------------------------
// The server never offers these (internal/security.IsSecretBearingPath); the screen refuses them too, so a pack
// from an older server cannot put one in the list, the preview or the download.
const PUBLIC_HALF = /\.(pub|crt|cer|csr)$/i;
const SECRET_BASE = [
  /^\.env$/i, /^\.env[.\-_]/i, /\.env$/i, /\.env\./i, /^\.envrc$/i,
  /\.(pem|key|p12|pfx|jks|keystore|ppk|gpg|asc|kdbx|tfvars)$/i, /\.(pem|key|p12|pfx|jks)\./i,
  /^id_(rsa|dsa|ecdsa|ed25519)/i, /^(credentials?|secrets)(\.|$)/i, /^service-account.*\.json$/i,
  /^(\.npmrc|\.netrc|_netrc|\.pgpass|\.htpasswd|\.git-credentials|\.dockercfg|\.pypirc|\.boto|\.s3cfg|\.?kubeconfig|master\.key)$/i,
];
const SECRET_DIRS = new Set(['secrets', '.secrets', '.ssh', '.gnupg', '.aws', '.gcloud', '.azure']);

/** True for an environment, key or credential file: never listed, previewed or downloaded. */
export function isSecretPath(path) {
  const parts = String(path || '').replace(/\\/g, '/').split('/');
  const base = parts[parts.length - 1] || '';
  if (!base || PUBLIC_HALF.test(base)) return false;
  if (SECRET_BASE.some((re) => re.test(base))) return true;
  return parts.slice(0, -1).some((d) => SECRET_DIRS.has(d.toLowerCase()));
}

export const BUDGETS = { '8k': 8000, '16k': 16000, '32k': 32000 };
export const DEFAULT_BUDGET = '16k';
export const FORMATS = { markdown: 'Markdown', xml: 'XML', json: 'JSON' };
export const DEFAULT_FORMAT = 'markdown';

const TEST_KINDS = new Set(['test']);
const DATA_KINDS = new Set(['table', 'column', 'endpoint', 'event', 'configuration']);

/** 'code', 'tests' or 'data': the section of the pack an item goes in. */
export function groupOf(kind) {
  if (TEST_KINDS.has(kind)) return 'tests';
  if (DATA_KINDS.has(kind)) return 'data';
  return 'code';
}

const GROUP_TITLE = { code: 'Code', tests: 'Tests that cover it', data: 'Data and configuration' };

/** Method shown to the person: tokens are estimated from the length of the text, not counted by a model. */
export const TOKEN_METHOD = 'Estimated as the number of characters in the pack text divided by 4, rounded up. A real tokenizer will differ.';

/** @param {string} text */
export function estimateTokens(text) {
  return Math.ceil(String(text || '').length / 4);
}

// ---- parsing the answer ---------------------------------------------------------------------

function num(v) {
  const n = Number(v);
  return Number.isFinite(n) ? n : undefined;
}

/** Items from the plain-text answer: "- kind name  path:line  [confidence=x ...]  (why)" plus SOURCE EVIDENCE blocks. */
export function parseItemsFromText(text) {
  const items = [];
  const t = String(text || '');
  const inferredAt = t.indexOf('=== INFERRED ===');
  if (inferredAt < 0) return items;
  const evidenceAt = t.indexOf('=== SOURCE EVIDENCE ===');
  const inferred = t.slice(inferredAt, evidenceAt > inferredAt ? evidenceAt : undefined);
  const line = /^- (\S+) (.+?) {2}(\S+?)(?::(\d+))? {2}\[confidence=(\w+)[^\]]*\](?: {2}\((.*)\))?$/;
  for (const raw of inferred.split('\n')) {
    const m = line.exec(raw);
    if (!m) continue;
    items.push({ kind: m[1], name: m[2], path: m[3], line: m[4] ? Number(m[4]) : undefined, confidence: m[5], why: m[6] || '' });
  }
  if (evidenceAt > 0) {
    const blocks = new Map();
    const parts = t.slice(evidenceAt).split(/^--- (.+?):(\d+) ---$/m);
    for (let i = 1; i + 2 < parts.length; i += 3) {
      const body = (parts[i + 2] || '').replace(/^\n/, '').replace(/\s+$/, '');
      blocks.set(parts[i] + ':' + parts[i + 1], body);
    }
    for (const it of items) {
      const b = blocks.get(it.path + ':' + it.line);
      if (b !== undefined) it.excerpt = b;
    }
  }
  return items;
}

/**
 * Normalise the `context` answer.
 * @param {{text?: string, result?: any}} answer
 * @returns {{items: Item[], found: number, shown: number, cut: number, truncated: boolean, reason: string, notes: string[], summary: string, status: string, redacted: number}}
 * @typedef {{id: string, name: string, kind: string, path: string, line?: number, confidence: string, why: string, excerpt: string}} Item
 */
export function parseContext(answer, base = 0) {
  const result = answer && answer.result && typeof answer.result === 'object' ? answer.result : null;
  const text = (answer && answer.text) || '';
  const raw = result && Array.isArray(result.items) ? result.items : parseItemsFromText(text);
  const kept = raw.filter((it) => !isSecretPath(it.path));
  const items = kept.map((it, i) => ({
    id: (base + i) + ':' + (it.fqn || it.path + ':' + it.name),
    rank: base + i + 1,
    name: String(it.name || ''),
    kind: String(it.kind || ''),
    path: String(it.path || ''),
    line: num(it.line),
    confidence: String(it.confidence || 'low').toLowerCase(),
    relevance: num(it.relevance),
    why: String(it.why || ''),
    excerpt: typeof it.excerpt === 'string' ? it.excerpt : '',
  }));
  const secretDropped = raw.length - kept.length;
  const page = result && result.page && typeof result.page === 'object' ? result.page : null;
  if (page && num(page.total) !== undefined) {
    const total = Math.max(0, Number(page.total) - secretDropped);
    const next = num(page.next_offset) || 0;
    const notes = Array.isArray(result.notes) ? result.notes.map(String) : [];
    return {
      items, found: total, shown: base + items.length, cut: Math.max(0, total - base - items.length), truncated: next > 0, nextOffset: next,
      reason: String(result.truncated_reason || ''), notes, summary: String(result.summary || ''), status: String((result.verdict && result.verdict.status) || ''),
      redacted: countHidden(items), secretDropped,
    };
  }
  const summary = String((result && result.summary) || (text.split('\n').find((l) => /item\(s\) for/.test(l)) || ''));
  let found = items.length;
  let cut = 0;
  if (result && result.omitted && num(result.omitted.count) !== undefined) cut = result.omitted.count;
  const showing = /showing (\d+) of (\d+)/.exec((result && result.truncated_reason) || text);
  if (showing) { found = Number(showing[2]); cut = Math.max(cut, found - items.length); } else if (cut) found = items.length + cut;
  const notes = result && Array.isArray(result.notes) ? result.notes.map(String)
    : text.split('\n').filter((l) => l.startsWith('note: ')).map((l) => l.slice(6));
  const status = String((result && result.verdict && result.verdict.status) || '');
  return {
    items, found, shown: items.length, cut, truncated: cut > 0, nextOffset: 0, reason: String((result && result.truncated_reason) || ''),
    notes, summary, status, redacted: countHidden(items), secretDropped,
  };
}

/** Count of "[REDACTED:" markers in the excerpts of these items: what the server hid. */
export function countHidden(items) {
  let n = 0;
  for (const it of items) n += (it.excerpt.match(/\[REDACTED:/g) || []).length;
  return n;
}

// ---- rendering the pack --------------------------------------------------------------------

const LANG = { go: 'go', ts: 'ts', tsx: 'tsx', js: 'js', py: 'python', sql: 'sql', yml: 'yaml', yaml: 'yaml', java: 'java', rs: 'rust' };

function fence(path) {
  const ext = String(path).split('.').pop().toLowerCase();
  return LANG[ext] || '';
}

function where(it) {
  return it.line ? it.path + ':' + it.line : it.path;
}

function xmlEscape(s) {
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

/** One item as it appears in the pack, for a format. This is also what the per-item token cost counts. */
export function itemChunk(it, format) {
  if (format === 'xml') {
    return '    <item kind="' + xmlEscape(it.kind) + '" confidence="' + xmlEscape(it.confidence) + '" path="' + xmlEscape(it.path) + '"' + (it.line ? ' line="' + it.line + '"' : '') + '>\n'
      + '      <name>' + xmlEscape(it.name) + '</name>\n'
      + (it.excerpt ? '      <excerpt>' + xmlEscape(it.excerpt) + '</excerpt>\n' : '')
      + '    </item>\n';
  }
  if (format === 'json') {
    const o = { name: it.name, kind: it.kind, path: it.path, line: it.line, confidence: it.confidence };
    if (it.excerpt) o.excerpt = it.excerpt;
    return JSON.stringify(o, null, 2).split('\n').map((l) => '    ' + l).join('\n');
  }
  return '### ' + it.name + '\n' + where(it) + '  (' + it.confidence + ')\n'
    + (it.excerpt ? '```' + fence(it.path) + '\n' + it.excerpt + '\n```\n' : '') + '\n';
}

/**
 * Build the pack text for the ticked items, in the tool's order.
 * @param {{task: string, items: Item[], format: string}} p
 * @returns {{text: string, chunks: Map<string, string>}}
 */
export function buildPack({ task, items, format }) {
  const chunks = new Map(items.map((it) => [it.id, itemChunk(it, format)]));
  const groups = ['code', 'tests', 'data'].map((g) => ({ g, list: items.filter((it) => groupOf(it.kind) === g) })).filter((x) => x.list.length);
  let text;
  if (format === 'xml') {
    text = '<context_pack>\n  <task>' + xmlEscape(task) + '</task>\n'
      + groups.map(({ g, list }) => '  <section name="' + xmlEscape(GROUP_TITLE[g]) + '" items="' + list.length + '">\n' + list.map((it) => chunks.get(it.id)).join('') + '  </section>\n').join('')
      + '</context_pack>\n';
  } else if (format === 'json') {
    const body = groups.map(({ g, list }) => '    {\n      "section": ' + JSON.stringify(GROUP_TITLE[g]) + ',\n      "items": [\n' + list.map((it) => chunks.get(it.id).split('\n').map((l) => '    ' + l).join('\n')).join(',\n') + '\n      ]\n    }').join(',\n');
    text = '{\n  "task": ' + JSON.stringify(task) + ',\n  "sections": [\n' + body + '\n  ]\n}\n';
  } else {
    text = '# Task\n' + task + '\n\n'
      + groups.map(({ g, list }) => '## ' + GROUP_TITLE[g] + ' (' + list.length + (list.length === 1 ? ' item' : ' items') + ')\n' + list.map((it) => chunks.get(it.id)).join('')).join('');
  }
  return { text, chunks };
}

/** Pick items in the tool's order until the next one would not fit the budget. Returns a Set of ids. */
export function autoSelect({ task, items, format, budget }) {
  const chosen = [];
  for (const it of items) {
    const next = chosen.concat(it);
    if (estimateTokens(buildPack({ task, items: next, format }).text) > budget) break;
    chosen.push(it);
  }
  return new Set(chosen.map((it) => it.id));
}

/** Status of the meter: the three states in the mock. */
export function meterState(total, budget) {
  const ratio = budget ? total / budget : 0;
  if (ratio > 1) return { word: 'Over budget', tone: 'crit' };
  if (ratio > 0.8) return { word: 'Close to the limit', tone: 'warn' };
  return { word: 'Plenty of room', tone: 'ok' };
}

/** Preview lines with the mock's colouring: headings, locations, code. */
export function previewLines(text, format) {
  return String(text).split('\n').map((l) => {
    if (format !== 'markdown') return { spans: l };
    if (/^### /.test(l)) return { spans: [['fx', l]] };
    if (/^#{1,2} /.test(l)) return { spans: [['kw', l]] };
    if (/^\S+\.\w+(?::\d+)?  \(\w+\)$/.test(l)) return { spans: [['cm', l]] };
    return { spans: l };
  });
}

/** A tool's own failure text, in one plain line: no metadata header, no codes. A timeout says so. */
export function toolMessage(text) {
  const lines = String(text || '').split('\n').filter((l) => l && !l.startsWith('=== '));
  const code = (lines.find((l) => l.startsWith('error_code: ')) || '').slice(12);
  const body = lines.filter((l) => !/^(error_code|hint): /.test(l))[0] || '';
  if (code === 'cancelled' || /deadline exceeded/.test(body)) return 'The server ran out of time on this request' + (body ? ' (' + body + ').' : '.');
  return body || 'The tool reported an error.';
}

/** Relevance of an item as a share of the top item's, 0..1, or undefined when the tool gave no score. */
export function relativeRelevance(item, top) {
  if (item.relevance === undefined || !top || top <= 0) return undefined;
  return Math.max(0, Math.min(1, item.relevance / top));
}
