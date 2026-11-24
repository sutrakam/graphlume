// Refactor, Move: #/refactor/move?symbol=…&to=…[&path=…&line=…][&file=…]
// Data: `plan` (risk, callers to update, the steps in order) and `tests`. No tool previews the edited lines of a move, so the
// centre panel lists the plan's steps for the selected file instead of a diff, and says so.
import { h, mount } from '../../core/h.js';
import { isAbort, ApiError, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural } from '../../core/format.js';
import { Card, CardHeader, Input, Button, Chip, EmptyState, NotAvailable, ErrorState, SkeletonLines, Row } from '../../components/index.js';
import { parsePlan, parseTests, testCommand, toolMessage } from './parse.js';
import { arrowIcon, pathLabel, Tiles, FilesNav, LookFirst, lookRow, TestsBox, Actions, copyText } from './shared.js';

const RISK = { low: 'ex', medium: 'me', high: 'crit', critical: 'crit', unknown: 'mut' };

/** @param {ScreenContext} ctx0 @param {HTMLElement} body */
export function moveView(ctx0, body) {
  let ctx = ctx0;
  const st = { key: null, token: 0, res: null };
  const q = () => {
    const x = ctx.query || {};
    const s = (k) => String(x[k] || '').trim();
    return { symbol: s('symbol'), to: s('to'), path: s('path'), line: s('line') ? Number(s('line')) : undefined, file: s('file') };
  };
  const keyOf = () => { const { symbol, to, path, line } = q(); return [symbol, to, path, line].join('|'); };

  const symIn = Input({ label: 'Symbol to move', value: q().symbol, placeholder: 'For example PaymentService.Capture', class: 'mono rf-in', onEnter: () => submit() });
  const toIn = Input({ label: 'Destination folder', value: q().to, placeholder: 'Destination folder', class: 'mono rf-in', onEnter: () => submit() });
  const counts = h('span', { class: 'ink2 rf-counts', role: 'status' });
  const formMsg = h('span', { class: 'crit-ink sm', role: 'alert' });
  const form = Card({ pad: true, label: 'Move', class: 'r ac g16 w rf-form' },
    h('span', { class: 'ink2' }, 'Move'), symIn, arrowIcon(), toIn,
    Button({ label: 'Preview move', variant: 'primary', onClick: () => submit() }), formMsg, h('span', { class: 'sp' }), counts);
  const results = h('div', { class: 'c g16 fill rf-results' });
  mount(body, form, results);

  function submit() {
    const symbol = symIn.input.value.trim();
    const to = toIn.input.value.trim();
    formMsg.textContent = '';
    if (!symbol) { formMsg.textContent = 'Type the symbol to move.'; symIn.input.focus(); return; }
    if (!to) { formMsg.textContent = 'Type the folder to move it to.'; toIn.input.focus(); return; }
    ctx.setQuery({ symbol, to, path: null, line: null, file: null });
  }

  async function load() {
    const { symbol, to, path, line } = q();
    const token = ++st.token;
    st.res = null; st.key = keyOf(); counts.textContent = '';
    if (!symbol || !to) { mount(results, Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'Choose a symbol and where it goes', text: 'Type both above and press Enter. You will see who calls it, how risky the move is and which tests to run. Nothing is written.' }))); return; }
    if (!ctx.hasTool('plan')) { mount(results, Card({ pad: true }, NotAvailable({ feature: 'Move dry run', enabledBy: 'Turns on when the server registers the plan tool.' }))); return; }
    const slow = setTimeout(() => { if (token === st.token) mount(results, Card({ pad: true }, SkeletonLines({ widths: ['30%', '80%', '60%'], label: 'Planning the move' }))); }, 150);
    try {
      const sel = { ...(path ? { path } : {}), ...(line ? { line } : {}) };
      const pa = await ctx.ask('plan', { symbol, ...sel });
      if (token !== st.token) return;
      if (pa.is_error) throw new ApiError(toolMessage(pa.text), { tool: 'plan', args: { symbol } });
      const plan = parsePlan(pa);
      let tests = null;
      if (plan.found && ctx.hasTool('tests')) {
        const ta = await ctx.ask('tests', { symbol, ...sel }).catch((e) => { if (isAbort(e)) throw e; return null; });
        if (token !== st.token) return;
        tests = ta ? parseTests(ta) : null;
      }
      clearTimeout(slow);
      st.res = { plan, tests };
      paint();
    } catch (err) {
      clearTimeout(slow);
      if (isAbort(err) || token !== st.token) return;
      mount(results, err instanceof ToolNotRegisteredError ? Card({ pad: true }, NotAvailable({ feature: 'Move dry run', enabledBy: 'Turns on when the server registers the plan tool.' })) : ErrorState({ error: err, onRetry: load }));
    }
  }

  /** Files: the symbol's own file first, then the files of the callers the plan says to update. */
  function fileEntries(plan) {
    const map = new Map();
    const add = (path, step) => { if (!map.has(path)) map.set(path, []); if (step) map.get(path).push(step); };
    if (plan.target) add(plan.target.path);
    for (const s of plan.steps) if (s.path) add(s.path, s);
    return [...map.entries()].map(([path, steps]) => ({ path, steps, isTarget: !!plan.target && plan.target.path === path }));
  }

  function paint() {
    const { plan, tests } = st.res;
    const { symbol, to } = q();
    ctx.setTrail([{ label: 'Overview' }, { label: 'Refactor' }, { label: 'Move ' + symbol.split('.').pop() }]);
    if (plan.ambiguous) {
      counts.textContent = '';
      mount(results, Card({ column: true, label: 'Which definition?' },
        CardHeader({ title: 'Which “' + symbol + '” do you mean?', sub: plan.candidates.length + ' definitions share this name' }),
        h('div', { class: 'rf-scroll' }, plan.candidates.map((c) => Row({ title: h('span', { class: 'mono' }, c.name), sub: c.path + (c.line ? ':' + c.line : '') + (c.why ? ' · ' + c.why : ''), href: ctx.href('/refactor/move', { symbol, to, path: c.path, line: c.line }) })))));
      return;
    }
    if (!plan.found) {
      counts.textContent = '';
      mount(results, Card({ pad: true, label: 'No such symbol' }, EmptyState({ icon: 'refactor', title: 'No symbol named “' + symbol + '”', text: 'Check the spelling, or use a qualified name such as Type.Method.' })));
      return;
    }
    const entries = fileEntries(plan);
    counts.textContent = plan.direct === undefined ? '' : plural(plan.direct, 'direct caller') + ' · ' + plural(entries.length, 'file');
    const tiles = Tiles([
      { value: plan.risk ? plan.risk[0].toUpperCase() + plan.risk.slice(1) : '–', label: 'Risk of the move' + (plan.score !== undefined ? ' (' + plan.score + ' of 100)' : ''), tone: RISK[plan.risk] || 'mut' },
      { value: plan.direct === undefined ? '–' : number(plan.direct), label: 'Direct callers to update', tone: 'hi' },
      { value: plan.reached === undefined ? '–' : number(plan.reached), label: 'Reached in total', tone: 'mut' },
      { value: tests ? number(new Set(tests.tests.map((t) => t.path)).size) : '–', label: 'Test files that reach it', tone: 'ex' },
    ]);
    const sel = q().file && entries.some((e) => e.path === q().file) ? q().file : entries[0] && entries[0].path;
    const filesHost = h('div', { class: 'f1 c rf-files-host' });
    const diffHost = h('section', { class: 'card f1 c rf-diff', 'aria-label': 'Steps for the selected file' });
    const rows = [];
    if (plan.incomplete) rows.push(lookRow({ tone: 'info', title: 'The call graph may be incomplete', text: plan.incomplete, full: plan.reasons.join(' ') }));
    rows.push(lookRow({ tone: 'info', title: 'Imports and the destination are not checked', text: 'The server lists who calls the symbol. It does not check the folder “' + to + '” or rewrite imports.' }));
    const aside = h('aside', { class: 'c g16 rf-aside', 'aria-label': 'Before you apply' },
      LookFirst({ rows }),
      tests ? TestsBox({ ctx, tests: tests.tests, command: testCommand(tests.tests) }) : null,
      Actions({ ctx, applyLabel: 'Apply the move', onCopy: () => copyText(ctx, brief(plan, symbol, to), 'Brief copied for an agent') }));
    mount(results, tiles, h('div', { class: 'r g16 st fill rf-cols' }, filesHost, diffHost, aside));
    paintFiles(filesHost, entries, sel);
    paintSteps(diffHost, entries.find((e) => e.path === sel), plan);
    st.hosts = { filesHost, diffHost, entries, plan };
  }

  function paintFiles(host, entries, sel) {
    const { symbol, to } = q();
    mount(host, FilesNav({
      entries: entries.map((e) => ({
        path: e.path, sub: e.isTarget ? 'Where it is now' : plural(e.steps.length, 'step'),
        badge: e.isTarget ? Chip({ label: 'Moves' }) : null,
        href: ctx.href('/refactor/move', { symbol, to, path: q().path || null, line: q().line || null, file: e.path }),
      })),
      selected: sel,
    }));
  }

  function paintSteps(host, entry, plan) {
    if (!entry) { mount(host, h('span', { class: 'sub rf-pad' }, 'No files.')); return; }
    const steps = entry.steps.length ? entry.steps : plan.steps.filter((s) => s.path === entry.path);
    mount(host,
      CardHeader({ title: pathLabel(entry.path), sub: plural(steps.length, 'step') + ' from the plan' }),
      h('div', { class: 'rf-scroll' }, steps.length ? steps.map((s) => h('div', { class: 'rf-look' },
        h('div', { class: 'c f1 rf-look-text' }, h('span', { class: 'b' }, s.name.replace(/^Step (\d+): /, 'Step $1, ').replace(/_/g, ' ')), h('span', { class: 'sub sm' }, s.why)))) : h('span', { class: 'sub rf-pad' }, 'The plan lists no step for this file.')),
      h('div', { class: 'rf-foot sub sm' }, 'The server does not preview the edited lines of a move. These are the steps its plan lists, in order.'));
  }

  function brief(plan, symbol, to) {
    const lines = ['# Move ' + symbol + ' to ' + to, '', plan.summary, '', '## Steps'];
    for (const s of plan.steps) lines.push('- ' + s.name + (s.path ? ' (' + s.path + ')' : '') + ': ' + s.why);
    return lines.join('\n') + '\n';
  }

  load();

  return {
    update(ctx2) {
      const prevFile = q().file;
      ctx = ctx2;
      if (st.res && st.res.plan.found) ctx.setTrail([{ label: 'Overview' }, { label: 'Refactor' }, { label: 'Move ' + q().symbol.split('.').pop() }]);
      if (keyOf() !== st.key || !st.res) { symIn.input.value = q().symbol; toIn.input.value = q().to; load(); return; }
      if (q().file !== prevFile && st.hosts) {
        const { filesHost, diffHost, entries, plan } = st.hosts;
        const sel = q().file && entries.some((e) => e.path === q().file) ? q().file : entries[0].path;
        const had = filesHost.contains(document.activeElement);
        paintFiles(filesHost, entries, sel);
        paintSteps(diffHost, entries.find((e) => e.path === sel), plan);
        if (had) { const cur = filesHost.querySelector('[aria-current]'); if (cur) cur.focus(); }
      }
    },
    destroy() { st.token++; },
  };
}
