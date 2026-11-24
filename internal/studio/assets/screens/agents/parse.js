// Parser for the Agent activity screen. One tool: `stats`, which reports what this server has answered since it started,
// per tool: calls, failures, answer size (estimated tokens) and time. It reports usage and never a saving.
// The structured answer is `result.session_stats`; the rendered text carries the same figures as `key=value` lines,
// used when a client forwards only the text.

const num = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : null);
const toNum = (s) => { const n = Number(s); return Number.isFinite(n) ? n : null; };

/** @param {string} line e.g. "usage: blindspots calls=1 failed=0 answer_bytes=10824 est_answer_tokens=2706 time_ms=52.4 slowest_ms=52.4" */
function kv(line) {
  const out = {};
  for (const m of line.matchAll(/([a-z_]+)=(\S+)/g)) out[m[1]] = m[2];
  return out;
}

/**
 * @returns {null | {calls: number|null, failures: number|null, emptyAnswers: number|null, answerTokens: number|null, answerBytes: number|null,
 *   timeMs: number|null, since: string, transport: string,
 *   tools: {tool: string, calls: number, failed: number, answerTokens: number|null, answerBytes: number|null, timeMs: number|null, slowestMs: number|null, empty: number}[],
 *   definitions: {profile: string, tools: number|null, tokensPerRequest: number|null} | null,
 *   citedFiles: {files: number|null, tokens: number|null, meaning: string} | null,
 *   notes: string[]}}
 */
export function parseStats(answer) {
  if (!answer) return null;
  const r = answer.result && typeof answer.result === 'object' ? answer.result : {};
  const s = r.session_stats;
  if (s && typeof s === 'object') {
    const td = s.tool_definitions;
    const cf = s.cited_files;
    return {
      calls: num(s.calls), failures: num(s.failures), emptyAnswers: num(s.empty_answers),
      answerTokens: num(s.estimated_result_tokens), answerBytes: num(s.result_bytes), timeMs: num(s.duration_ms),
      since: String(s.since || ''), transport: String(s.transport || ''),
      tools: (Array.isArray(s.tools) ? s.tools : []).filter((t) => t && t.tool).map((t) => ({
        tool: String(t.tool), calls: num(t.calls) || 0, failed: (num(t.tool_errors) || 0) + (num(t.protocol_errors) || 0),
        answerTokens: num(t.estimated_result_tokens), answerBytes: num(t.result_bytes), timeMs: num(t.duration_ms), slowestMs: num(t.slowest_ms), empty: num(t.empty_answers) || 0,
      })).sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool)),
      definitions: td ? { profile: String(td.profile || ''), tools: num(td.tools), tokensPerRequest: num(td.estimated_tokens_per_request) } : null,
      citedFiles: cf ? { files: num(cf.files), tokens: num(cf.estimated_tokens), meaning: String(cf.meaning || '') } : null,
      notes: Array.isArray(r.notes) ? r.notes.map(String) : [],
    };
  }
  return parseStatsText(answer.text);
}

/** Text form: "session: transport=studio calls=3 failed=0 answer_bytes=14402 est_answer_tokens=3602 ... since=2026-11-24T09:38:19Z". */
export function parseStatsText(text) {
  const lines = String(text || '').split('\n');
  const session = lines.find((l) => l.startsWith('session:'));
  if (!session) return null;
  const k = kv(session);
  const defs = lines.find((l) => l.startsWith('tool_definitions:'));
  const cited = lines.find((l) => l.startsWith('cited_files:'));
  const dk = defs ? kv(defs) : null;
  const ck = cited ? kv(cited) : null;
  return {
    calls: toNum(k.calls), failures: toNum(k.failed), emptyAnswers: null,
    answerTokens: toNum(k.est_answer_tokens), answerBytes: toNum(k.answer_bytes), timeMs: toNum(k.time_ms),
    since: k.since || '', transport: k.transport || '',
    tools: lines.filter((l) => l.startsWith('usage:')).map((l) => {
      const name = /^usage:\s+(\S+)/.exec(l)[1];
      const u = kv(l);
      return { tool: name, calls: toNum(u.calls) || 0, failed: toNum(u.failed) || 0, answerTokens: toNum(u.est_answer_tokens), answerBytes: toNum(u.answer_bytes), timeMs: toNum(u.time_ms), slowestMs: toNum(u.slowest_ms), empty: toNum(u.empty) || 0 };
    }).sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool)),
    definitions: dk ? { profile: dk.profile || '', tools: toNum(dk.tools), tokensPerRequest: toNum(dk.est_tokens_per_request) } : null,
    citedFiles: ck ? { files: toNum(ck.files), tokens: toNum(ck.est_tokens), meaning: '' } : null,
    notes: lines.filter((l) => l.startsWith('note:')).map((l) => l.slice(5).trim()),
  };
}

/** "123.4" ms -> "123 ms"; under 10 ms keep one decimal; null -> an en dash. */
export function formatMs(ms) {
  if (ms === null || ms === undefined) return '–';
  if (ms < 10) return ms.toFixed(1) + ' ms';
  return Math.round(ms).toLocaleString('en-US') + ' ms';
}

// What an agent asks with each tool, in the words of the mock's "What it asked" column. The per-call question is not
// recorded (the server keeps counts per tool, not a log of calls), so the column names the kind of question.
const ASKED = {
  context: 'Context for a task', overview: 'What is this project?', search: 'Search the code', symbol: 'Where is this symbol?',
  definition: 'Show me this definition', references: 'Where is this used?', callers: 'Who calls this function?',
  tests: 'Which tests cover this?', impact: 'What breaks if I change this?', coverage: 'Is this answer complete?',
  rename: 'Plan a rename', endpoints: 'Which routes does the service expose?', tables: 'Which code reads or writes this table?',
  config: 'Where is this setting read?', outline: 'Outline this file', diff: 'Summarise this diff', plan: 'Plan a change',
  blindspots: 'What can GraphLume not see?', explore: 'Explain this symbol', changes: 'What does this change put at risk?',
  patch: 'Check this edit before writing it', owners: 'Who knows this code?', callees: 'What does this call?',
  implementations: 'What implements this?', trace: 'How does a request get here?', deadcode: 'What is never called?',
  hotspots: 'What changes most?', busfactor: 'Where does one person hold the knowledge?', communities: 'Which files belong together?',
  graph: 'A query on the code graph', structure: 'How is the code organised?', stats: 'How much has been asked?',
  estate: 'What crosses between repositories?', policy: 'Does the change follow the rules?', arch: 'Does the code follow the architecture?',
  deps: 'What does the project depend on?', licenses: 'Which licences apply?', vulns: 'Which advisories affect us?',
  sbom: 'The software bill of materials', tour: 'Where do I start reading?', adr: 'Which decisions were recorded?',
  lessons: 'What did earlier tasks miss?', events: 'Which events are published or consumed?',
};

/** The question a tool answers, for the "What it asked" column; the tool's own name when it has no entry. */
export function askedWords(tool) { return ASKED[String(tool)] || String(tool); }
