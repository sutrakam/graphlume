// Small helpers shared by the Overview, Settings and Setup screens: calling a tool once and remembering the answer,
// showing a skeleton only after 150 ms, and turning a failure into the right state (Not available or an error with Retry).
import { h, mount } from '../../core/h.js';
import { isAbort, ToolNotRegisteredError, ApiError } from '../../core/api.js';
import { SkeletonLines } from '../../components/skeleton.js';
import { NotAvailable } from '../../components/empty-state.js';
import { ErrorState } from '../../components/error-state.js';
import { parseLanguageStats, languageRows, languageProof, parseCoverage } from '../settings/parse.js';

/** The read-only SQL these screens send to the `graph` tool. */
export const SQL = {
  mix: 'SELECT confidence, COUNT(*) AS n FROM edges GROUP BY confidence',
  compilerFiles: 'SELECT f.language AS language, cc.tool AS tool, COUNT(*) AS n FROM compiler_coverage cc JOIN files f ON f.id = cc.file_id GROUP BY f.language, cc.tool',
  compilerDetails: "SELECT detail AS detail, COUNT(*) AS n FROM edges WHERE source = 'compiler' GROUP BY detail",
  languageStats: 'SELECT language, files, definitions, relationships FROM run_language_stats WHERE files > 0 ORDER BY files DESC',
};

const LANGUAGE_NAMES = {
  go: 'Go', typescript: 'TypeScript', javascript: 'JavaScript', sql: 'SQL', java: 'Java', python: 'Python', rust: 'Rust', csharp: 'C#',
  kotlin: 'Kotlin', ruby: 'Ruby', php: 'PHP', cpp: 'C++', c: 'C', swift: 'Swift', scala: 'Scala', yaml: 'YAML', json: 'JSON',
  markdown: 'Markdown', gomod: 'Go modules', svelte: 'Svelte', css: 'CSS', scss: 'SCSS', less: 'Less', html: 'HTML', xml: 'XML',
  csv: 'CSV', toml: 'TOML', ini: 'INI', hcl: 'HCL', terraform: 'Terraform', graphql: 'GraphQL', proto: 'Protocol Buffers',
  protobuf: 'Protocol Buffers', make: 'Makefile', makefile: 'Makefile', nginx: 'NGINX', dockerfile: 'Dockerfile', bash: 'Bash',
  shell: 'Shell', sh: 'Shell', powershell: 'PowerShell', vue: 'Vue', tsx: 'TSX', jsx: 'JSX', objc: 'Objective-C', lua: 'Lua',
  dart: 'Dart', elixir: 'Elixir', erlang: 'Erlang', haskell: 'Haskell', ocaml: 'OCaml', perl: 'Perl', r: 'R', zig: 'Zig',
  properties: 'Java properties', requirements: 'Python requirements', hyprlang: 'Hyprlang', solidity: 'Solidity',
};

/** 'typescript' -> 'TypeScript'; unknown ids are capitalised. */
export function languageName(id) {
  const k = String(id || '').toLowerCase();
  return LANGUAGE_NAMES[k] || (k ? k[0].toUpperCase() + k.slice(1) : '');
}

/**
 * A memoised tool caller for one screen. `call(tool, args)` asks once per distinct (tool, args) and returns the same promise
 * afterwards; a failed call is forgotten so Retry asks again. An `is_error` answer is thrown as an ApiError.
 * @param {{ask: Function}} ctx
 * @param {{shared?: Record<string, () => Promise<any>>}} [opts] shared: tools whose answer comes from somewhere else (kept across screens)
 */
export function toolCaller(ctx, { shared } = {}) {
  const memo = new Map();
  return function call(tool, args = {}) {
    // a tool the server did not register is "not available", whether or not asking would have been answered
    if (ctx.hasTool && !ctx.hasTool(tool)) return Promise.reject(new ToolNotRegisteredError('This tool is not registered on this server.', { tool, args, status: 404 }));
    const key = tool + ' ' + JSON.stringify(args);
    if (!memo.has(key)) {
      const asked = shared && shared[tool] && !Object.keys(args).length ? shared[tool]() : ctx.ask(tool, args);
      const p = asked.then((a) => {
        if (a && a.is_error) throw new ApiError(a.text || 'The tool reported an error.', { tool, args, status: 200 });
        return a;
      });
      p.catch(() => memo.delete(key));
      memo.set(key, p);
    }
    return memo.get(key);
  };
}

/**
 * Fill `el` from an async job: nothing for 150 ms, then a skeleton, then `render(result)`; a failure becomes Not available
 * (tool missing) or an error with Retry. Returns a function that runs the job again.
 * @param {HTMLElement} el
 * @param {{job: () => Promise<any>, render: (r: any) => Node|Node[]|null, notAvailable?: {feature?: string, enabledBy: string}, widths?: string[], card?: boolean, pad?: boolean}} o
 *   pad: the skeleton, Not available and error states get 16 px around them (for a list card whose rows are flush).
 */
export function fill(el, { job, render, notAvailable, widths, card, pad }) {
  const wrap = (node) => (pad ? h('div', { class: 'pad' }, node) : node);
  let run = 0;
  const go = () => {
    const mine = ++run;
    const timer = setTimeout(() => { if (mine === run) mount(el, wrap(SkeletonLines({ widths: widths || ['60%', '85%', '45%'] }))); }, 150);
    Promise.resolve().then(job).then((r) => {
      clearTimeout(timer);
      if (mine !== run) return;
      mount(el, render(r));
    }, (err) => {
      clearTimeout(timer);
      if (mine !== run || isAbort(err)) return;
      if (err instanceof ToolNotRegisteredError && notAvailable) mount(el, wrap(NotAvailable({ ...notAvailable, card })));
      else mount(el, wrap(ErrorState({ error: err, onRetry: go })));
    });
  };
  go();
  return go;
}

/** A fixed-copy Not available block. */
export function na(feature, enabledBy) { return NotAvailable({ feature, enabledBy }); }

/** Convenience: a div with classes. */
export const box = (cls, ...kids) => h('div', { class: cls }, ...kids);

/**
 * Like fill(), for an answer that arrives in pieces: nothing for 150 ms, then a skeleton until the first piece, then
 * `render(state)` again every time more is known. `subscribe(fn)` calls fn(state) now and on every change.
 * @param {HTMLElement} el
 * @param {{subscribe: (fn: (state: any) => void) => () => void, render: (state: any) => Node|Node[]|null, widths?: string[], pad?: boolean}} o
 * @returns {() => void} stop listening
 */
export function live(el, { subscribe, render, widths, pad }) {
  let got = false;
  const timer = setTimeout(() => { if (!got) mount(el, pad ? h('div', { class: 'pad' }, SkeletonLines({ widths: widths || ['60%', '85%', '45%'] })) : SkeletonLines({ widths: widths || ['60%', '85%', '45%'] })); }, 150);
  const off = subscribe((state) => { got = true; clearTimeout(timer); mount(el, render(state)); });
  return () => { clearTimeout(timer); off(); };
}

/**
 * The languages of the index with how much of each a compiler read (see languageRows). Needs `coverage` (the per-language
 * table) or `graph`. With the coverage table the two slow proof queries over the edges are not asked at all.
 * Throws ToolNotRegisteredError when neither tool is registered. Never downgrades silently: when what a compiler read cannot
 * be read (a failed or timed-out call) it throws that error, so the screen shows it with Retry instead of calling every
 * language "Parsed".
 * @param {Function} call from toolCaller
 * @param {(tool: string) => boolean} has ctx.hasTool
 */
export async function loadLanguages(call, has) {
  const settle = (p) => p.then((value) => ({ ok: true, value }), (error) => ({ ok: false, error }));
  const g = has('graph');
  const [st, cov] = await Promise.all([
    g ? settle(call('graph', { query: SQL.languageStats })) : null,
    has('coverage') ? settle(call('coverage')) : null,
  ]);
  if (!g && !cov) throw new ToolNotRegisteredError('This tool is not registered on this server.', { tool: 'graph', status: 404 });
  if (cov && !cov.ok && !(cov.error instanceof ToolNotRegisteredError)) throw cov.error;
  if (st && !st.ok && !(st.error instanceof ToolNotRegisteredError) && !(cov && cov.ok)) throw st.error;
  const coverage = cov && cov.ok ? parseCoverage(cov.value) : null;
  const stats = st && st.ok ? parseLanguageStats(st.value.text) : null;
  if (!stats && !coverage) throw (st && st.error) || (cov && cov.error);
  let proof = null;
  if (!(coverage && coverage.tiers) && g) {
    // an older server: what proved each language comes from the compiler tables, and a failure is shown, not guessed
    const [files, det] = await Promise.all([call('graph', { query: SQL.compilerFiles }), call('graph', { query: SQL.compilerDetails })]);
    proof = languageProof(files.text, det.text);
  }
  return languageRows({ stats, proof, coverage }, languageName);
}
