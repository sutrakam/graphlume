// Parsers for the Guided tour screen.
//   tour       { index_revision, stops: [{ entry, where: "path:line", routes?: [..], steps?: [{ name, depth, confidence, called_at }] }] }
//              (the same document as `graphlume tour --json`)
//   definition items[0] = { name, path, line, kind, excerpt }  (a bounded excerpt starting at `line`)
//   adr        read-only list of architecture decision records (shape not fixed yet: parsed tolerantly)

export const TOUR_ID = 'entry-points';

/** "services/api/routes.go:33" -> { path, line }. A value with no trailing :number is all path. */
export function splitWhere(where) {
  const s = String(where || '');
  const m = /^(.*):(\d+)$/.exec(s);
  return m ? { path: m[1], line: Number(m[2]) } : { path: s, line: null };
}

/**
 * @param {any} data the `result` of the tour tool
 * @returns {null | {stops: {n: number, entry: string, path: string, line: number|null, where: string, routes: string[],
 *   steps: {name: string, depth: number, confidence: string, path: string, line: number|null, calledAt: string}[]}[]}}
 */
export function parseTour(data) {
  if (!data || typeof data !== 'object' || !Array.isArray(data.stops)) return null;
  const stops = data.stops.filter((s) => s && s.entry).map((s, i) => {
    const w = splitWhere(s.where);
    return {
      n: i + 1, entry: String(s.entry), path: w.path, line: w.line, where: String(s.where || ''),
      routes: Array.isArray(s.routes) ? s.routes.map(String) : [],
      steps: (Array.isArray(s.steps) ? s.steps : []).filter((t) => t && t.name).map((t) => {
        const c = splitWhere(t.called_at);
        return { name: String(t.name), depth: Number(t.depth) || 1, confidence: String(t.confidence || ''), path: c.path, line: c.line, calledAt: String(t.called_at || '') };
      }),
    };
  });
  return { stops };
}

/** A factual one-paragraph reading of a stop, from its data only: what it serves and what it calls. */
export function describeStop(stop) {
  const parts = [];
  parts.push('Entry point ' + stop.entry + ' starts at ' + (stop.line ? stop.path + ':' + stop.line : stop.path) + '.');
  if (stop.routes.length === 1) parts.push('It serves ' + stop.routes[0] + '.');
  else if (stop.routes.length > 1) parts.push('It serves ' + stop.routes.length + ' routes: ' + stop.routes.join(', ') + '.');
  const direct = uniq(stop.steps.filter((t) => t.depth === 1).map((t) => t.name));
  const deeper = uniq(stop.steps.filter((t) => t.depth > 1).map((t) => t.name));
  if (direct.length) {
    parts.push('It calls ' + list(direct) + (deeper.length ? ', and those go on to call ' + list(deeper) : '') + '.');
  } else {
    parts.push('The index holds no call from it at the confidence this tour follows.');
  }
  return parts.join(' ');
}

const uniq = (a) => [...new Set(a)];
function list(names) {
  const shown = names.slice(0, 6);
  const more = names.length - shown.length;
  const text = shown.length > 1 ? shown.slice(0, -1).join(', ') + ' and ' + shown[shown.length - 1] : shown[0];
  return text + (more > 0 ? ' and ' + more + ' more' : '');
}

/**
 * The `definition` answer for one stop: the excerpt as numbered lines.
 * @returns {null | {path: string, line: number|null, kind: string, lines: {n: number|null, text: string}[]}}
 */
export function parseDefinition(answer) {
  const r = answer && answer.result && typeof answer.result === 'object' ? answer.result : null;
  const it = r && Array.isArray(r.items) ? r.items.find((x) => x && typeof x.excerpt === 'string' && x.excerpt) : null;
  if (!it) return null;
  const start = typeof it.line === 'number' ? it.line : null;
  const lines = it.excerpt.replace(/\n$/, '').split('\n').map((text, i) => ({ n: start === null ? null : start + i, text: text.replace(/\t/g, '    ') }));
  return { path: String(it.path || ''), line: start, kind: String(it.kind || ''), lines };
}

const KEYWORDS = new Set(('func package import return if else for range switch case default go defer select chan map struct interface type var const break continue fallthrough ' +
  'function let class extends implements new this async await export from as try catch finally throw typeof instanceof in of void null nil true false undefined ' +
  'def lambda pass with yield not and or is None True False public private protected static final abstract fn pub mut impl use mod enum trait match while do').split(' '));

/**
 * One source line as spans for CodeBlock-style rendering: strings and [token, text] pairs, token one of kw fx str cm ty.
 * Deliberately small: comments, strings, keywords and call names. It never changes the text.
 */
export function highlightLine(line) {
  const out = [];
  const re = /(\/\/.*$|#.*$|\/\*.*?\*\/)|("(?:\\.|[^"\\])*"|`[^`]*`|'(?:\\.|[^'\\])*')|([A-Za-z_][A-Za-z0-9_]*)|(\s+|[^A-Za-z_"`'/#\s]+|.)/g;
  let m;
  while ((m = re.exec(line)) !== null) {
    if (m[1]) out.push(['cm', m[1]]);
    else if (m[2]) out.push(['str', m[2]]);
    else if (m[3]) {
      const word = m[3];
      const next = line[m.index + word.length];
      if (KEYWORDS.has(word)) out.push(['kw', word]);
      else if (next === '(') out.push(['fx', word]);
      else out.push(word);
    } else out.push(m[4]);
    if (m[0] === '') re.lastIndex += 1;
  }
  return out;
}

/**
 * The `adr` answer: `{ adrs: [{ number, title, status, date, path, supersedes?, summary? }] }` (the output of
 * `graphlume arch adr --json`). `status` is lowercase: proposed, accepted, rejected, deprecated, superseded or empty;
 * `number` is 0 when the file name carries none. Records carry no link to code.
 * @returns {{number: number, title: string, status: string, date: string, path: string, supersedes: number[], summary: string}[]}
 */
export function parseAdrs(data) {
  const list = data && typeof data === 'object' && Array.isArray(data.adrs) ? data.adrs : [];
  return list.filter((x) => x && typeof x === 'object' && (x.title || x.path)).map((x) => ({
    number: Number(x.number) > 0 ? Number(x.number) : 0,
    title: String(x.title || x.path),
    status: String(x.status || ''),
    date: String(x.date || ''),
    path: String(x.path || ''),
    supersedes: Array.isArray(x.supersedes) ? x.supersedes.map(Number).filter((n) => n > 0) : [],
    summary: String(x.summary || ''),
  }));
}

/** "ADR-14" for a numbered record, "" for an unnumbered one. */
export const adrLabel = (a) => (a.number > 0 ? 'ADR-' + a.number : '');

/** The chip tone for an ADR status word. */
export function adrTone(status) {
  const s = String(status || '').toLowerCase();
  if (s === 'accepted') return 'ok';
  if (s === 'deprecated' || s === 'superseded' || s === 'rejected') return 'warn';
  return 'default';
}
