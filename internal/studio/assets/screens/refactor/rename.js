// Refactor, Rename: #/refactor/rename?name=…&to=…[&path=…&line=…][&file=…]
// Data: `rename` (the sites), `plan` (risk and what is incomplete), `tests`, and `definition` for the text of each line in the diff.
import { h, mount } from '../../core/h.js';
import { isAbort, ApiError, ToolNotRegisteredError } from '../../core/api.js';
import { focusHeading } from '../../core/a11y.js';
import { number, plural } from '../../core/format.js';
import { Card, CardHeader, Input, Button, Chip, ConfidenceBadge, DiffBlock, EmptyState, NotAvailable, ErrorState, SkeletonLines, Row } from '../../components/index.js';
import {
  parseRename, toolMessage, parsePlan, parseTests, testCommand, groupByFile, renameTiles, definitionLines, buildRenameDiff, shortName, identifierOk, agentBrief,
  badNameReason, siteLines,
} from './parse.js';
import { arrowIcon, pathLabel, Tiles, FilesNav, LookFirst, lookRow, TestsBox, Actions, copyText, firstSentences } from './shared.js';

/** @param {ScreenContext} ctx0 @param {HTMLElement} body */
export function renameView(ctx0, body) {
  let ctx = ctx0;
  const st = { key: null, token: 0, res: null, linesByFile: new Map(), diffToken: 0, focusAfter: false };

  const q = () => {
    const x = ctx.query || {};
    const s = (k) => String(x[k] || '').trim();
    return { name: s('name') || s('symbol'), to: s('to'), path: s('path'), line: s('line') ? Number(s('line')) : undefined, file: s('file') };
  };
  const keyOf = () => { const { name, to, path, line } = q(); return [name, to, path, line].join('|'); };

  // ---- the form -------------------------------------------------------------------------------
  const nameIn = Input({ label: 'Symbol to rename', value: q().name, placeholder: 'For example PaymentService.Capture', class: 'mono rf-in', onEnter: () => submit() });
  const toIn = Input({ label: 'New name', value: q().to, placeholder: 'New name', class: 'mono rf-in', onEnter: () => submit() });
  const counts = h('span', { class: 'ink2 rf-counts', role: 'status' });
  const formMsg = h('span', { class: 'crit-ink sm', role: 'alert' });
  const form = Card({ pad: true, label: 'Rename', class: 'r ac g16 w rf-form' },
    h('span', { class: 'ink2' }, 'Rename'), nameIn, arrowIcon(), toIn,
    Button({ label: 'Preview rename', variant: 'primary', onClick: () => submit() }),
    formMsg, h('span', { class: 'sp' }), counts);
  const results = h('div', { class: 'c g16 fill rf-results' });
  mount(body, form, results);

  function submit() {
    const name = nameIn.input.value.trim();
    const to = toIn.input.value.trim();
    formMsg.textContent = '';
    if (!name) { formMsg.textContent = 'Type the symbol to rename.'; nameIn.input.focus(); return; }
    if (!identifierOk(to)) { formMsg.textContent = to ? '“' + to + '” is not a valid name: use letters, digits and underscores.' : 'Type the new name.'; toIn.input.focus(); return; }
    ctx.setQuery({ name, to, path: null, line: null, file: null });
  }

  // ---- loading --------------------------------------------------------------------------------
  const wait = () => mount(results, Card({ pad: true }, SkeletonLines({ widths: ['30%', '80%', '60%'], label: 'Planning the rename' })));

  async function load() {
    const { name, to, path, line } = q();
    const token = ++st.token;
    st.res = null; st.linesByFile = new Map(); st.key = keyOf();
    counts.textContent = '';
    if (!name || !to) { mount(results, Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'Choose a symbol and a new name', text: 'Type both above and press Enter. Nothing is written: you will see every edit and every risk first.' }))); return; }
    if (!identifierOk(to)) { formMsg.textContent = '“' + to + '” is not a valid name: use letters, digits and underscores.'; mount(results, Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'Check the new name', text: 'A name can hold letters, digits and underscores, and cannot start with a digit.' }))); return; }
    formMsg.textContent = '';
    if (!ctx.hasTool('rename')) { mount(results, Card({ pad: true }, NotAvailable({ feature: 'Rename dry run', enabledBy: 'Turns on when the server registers the rename tool.' }))); return; }
    const slow = setTimeout(() => { if (token === st.token) wait(); }, 150);
    try {
      const sel = { ...(path ? { path } : {}), ...(line ? { line } : {}) };
      const ra = await ctx.ask('rename', { name, new_name: to, limit: 200, ...sel });
      if (token !== st.token) return;
      const bad = ra.is_error ? badNameReason(ra.text) : '';
      if (bad) {
        // the tool checked the name against the symbol's language: a reserved word is refused like a name with a space
        clearTimeout(slow);
        formMsg.textContent = bad;
        mount(results, Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'Check the new name', text: bad + ' Choose another name; nothing was planned.' })));
        return;
      }
      if (ra.is_error) throw new ApiError(toolMessage(ra.text), { tool: 'rename', args: { name, new_name: to } });
      const rename = parseRename(ra);
      let plan = null; let tests = null; let planErr = false;
      if (rename.status === 'plan') {
        const side = (tool) => (ctx.hasTool(tool) ? ctx.ask(tool, { symbol: name, ...sel }).catch((e) => { if (isAbort(e)) throw e; return null; }) : Promise.resolve(null));
        const [pa, ta] = await Promise.all([side('plan'), side('tests')]);
        if (token !== st.token) return;
        plan = pa ? parsePlan(pa) : null; tests = ta ? parseTests(ta) : null; planErr = !pa;
      }
      clearTimeout(slow);
      st.res = { rename, plan, tests, planErr };
      paint();
    } catch (err) {
      clearTimeout(slow);
      if (isAbort(err) || token !== st.token) return;
      mount(results, err instanceof ToolNotRegisteredError ? Card({ pad: true }, NotAvailable({ feature: 'Rename dry run', enabledBy: 'Turns on when the server registers the rename tool.' })) : ErrorState({ error: err, onRetry: load }));
    }
  }

  // ---- painting -------------------------------------------------------------------------------
  let diffHost = null; let filesHost = null;

  function fileEntries(p) {
    const groups = groupByFile(p.apply.concat(p.review));
    const entries = groups.map((g) => ({ path: g.path, sites: g.sites, weakest: g.weakest, def: false }));
    if (p.definition) {
      const e = entries.find((x) => x.path === p.definition.path);
      if (e) { e.def = true; entries.splice(entries.indexOf(e), 1); entries.unshift(e); } else entries.unshift({ path: p.definition.path, sites: [], weakest: null, def: true });
    }
    return entries;
  }

  function paint() {
    const { rename: p, plan, tests, planErr } = st.res;
    const { name, to } = q();
    ctx.setTrail([{ label: 'Overview' }, { label: 'Refactor' }, { label: 'Rename ' + shortName(name) }]);
    if (p.status === 'none') {
      counts.textContent = '';
      mount(results, Card({ pad: true, label: 'No such symbol' }, EmptyState({ icon: 'refactor', title: 'No symbol named “' + name + '”', text: (p.notes[0] || 'Check the spelling, or use a qualified name such as Type.Method.') })));
      return;
    }
    if (p.status === 'ambiguous') {
      counts.textContent = '';
      const rows = p.candidates.map((c) => Row({
        title: h('span', { class: 'mono' }, c.name), sub: c.path + (c.line ? ':' + c.line : '') + (c.why ? ' · ' + c.why : ''),
        href: ctx.href('/refactor/rename', { name, to, path: c.path, line: c.line }),
      }));
      mount(results, Card({ column: true, label: 'Which definition?' }, CardHeader({ title: 'Which “' + name + '” do you mean?', sub: p.candidates.length + ' definitions share this name' }), h('div', { class: 'rf-scroll' }, rows)));
      return;
    }
    const entries = fileEntries(p);
    const sites = p.apply.length + p.review.length;
    counts.textContent = number(sites) + ' ' + (sites === 1 ? 'site' : 'sites') + ' · ' + plural(entries.length, 'file') + (p.definition ? ', including the definition' : '');
    const t = renameTiles(p);
    const tiles = Tiles([
      { value: number(t.exact), label: 'Proved exact by the compiler', tone: 'ex' },
      { value: number(t.high), label: 'High certainty, worth a glance', tone: 'hi' },
      { value: number(t.decide), label: 'Needs your decision', tone: 'me' },
      {
        value: t.skipped === undefined ? '–' : number(t.skipped),
        label: t.skipped === undefined ? 'Left alone: not reported by the tool' : 'Left alone: they use another definition',
        tone: 'mut',
        title: t.skipped === undefined ? 'The tool did not say how many same-named references it left alone.' : 'References spelled like this name that the index bound to another definition of it. They are listed under Look at these first.',
      },
    ]);
    const sel = q().file && entries.some((e) => e.path === q().file) ? q().file : (entries[0] && entries[0].path);
    filesHost = h('div', { class: 'f1 c rf-files-host' });
    diffHost = h('section', { class: 'card f1 c rf-diff', 'aria-label': 'Edits in the selected file' });
    const aside = h('aside', { class: 'c g16 rf-aside', 'aria-label': 'Before you apply' },
      LookFirst({ rows: lookRows(p, plan, planErr) }),
      tests || planErr ? TestsBox({ ctx, tests: tests ? tests.tests : [], command: tests ? testCommand(tests.tests) : '', note: tests ? undefined : 'The tests could not be read.' }) : null,
      Actions({ ctx, applyLabel: 'Apply ' + number(p.apply.length) + ' safe ' + (p.apply.length === 1 ? 'edit' : 'edits'), onCopy: () => copyText(ctx, agentBrief({ from: name, to, definition: p.definition, apply: p.apply, review: p.review, notes: p.notes }), 'Brief copied for an agent') }));
    mount(results, tiles, h('div', { class: 'r g16 st fill rf-cols' }, filesHost, diffHost, aside));
    paintFiles(entries, sel, p);
    paintDiff(entries.find((e) => e.path === sel), p);
    if (st.focusAfter) {
      // a definition was chosen from the list: put focus back at the top of the screen, not on the page body
      st.focusAfter = false;
      const page = body.closest('.page');
      if (page) focusHeading(page);
    }
  }

  function paintFiles(entries, sel, p) {
    const { name, to } = q();
    mount(filesHost, FilesNav({
      entries: entries.map((e) => ({
        path: e.path,
        sub: (e.path.includes('/') ? e.path.slice(0, e.path.lastIndexOf('/')) + ' · ' : '') + (e.sites.length ? plural(e.sites.length, 'edit') + (e.def ? ' + the definition' : '') : 'The definition'),
        badge: e.weakest ? ConfidenceBadge({ grade: e.weakest }) : Chip({ label: 'Definition' }),
        href: ctx.href('/refactor/rename', { name, to, path: q().path || null, line: q().line || null, file: e.path }),
      })),
      selected: sel,
      more: p.total > p.apply.length + p.review.length ? 'Showing ' + number(p.apply.length + p.review.length) + ' of ' + number(p.total) + ' sites.' : undefined,
    }));
  }

  function lookRows(p, plan, planErr) {
    const rows = [];
    for (const s of p.review) {
      rows.push(lookRow({ tone: 'warn', title: s.confidence === 'high' ? 'Inferred, worth a look' : 'Not proved, your call', where: s.path + ':' + s.line, text: s.why || 'GraphLume inferred this binding and may be wrong.' }));
    }
    for (const n of p.notes) {
      if (/^This plan is NOT complete/.test(n)) rows.push(lookRow({ tone: 'warn', title: 'The plan is not complete', text: 'References GraphLume could not bind are not listed. Search for the old name after you edit.', full: n }));
      else if (/bound on the member NAME alone/.test(n)) rows.push(lookRow({ tone: 'warn', title: 'Some calls were matched by name only', text: firstSentences(n.slice(n.search(/\d+ of them were made/) >= 0 ? n.search(/\d+ of them were made/) : 0), 1), full: n }));
    }
    if (plan && plan.incomplete) rows.push(lookRow({ tone: 'info', title: 'The call graph may be incomplete', text: plan.incomplete, full: plan.reasons.join(' ') }));
    if (planErr) rows.push(lookRow({ tone: 'info', title: 'The risk check did not answer', text: 'The plan tool could not be read, so its warnings are not shown.' }));
    for (const s of p.skippedSites || []) {
      rows.push(lookRow({ tone: 'info', title: 'Left alone: uses another definition', where: s.path + ':' + s.line, text: s.why || 'Bound to another definition of this name.', full: s.text || undefined }));
    }
    if (p.skipped && p.skippedSites && p.skippedSites.length < p.skipped) {
      rows.push(lookRow({ tone: 'info', title: 'More left alone', text: 'Showing ' + number(p.skippedSites.length) + ' of ' + number(p.skipped) + ' references that use another definition.' }));
    }
    return rows;
  }

  async function paintDiff(entry, p) {
    const token = ++st.diffToken;
    if (!entry) { mount(diffHost, h('span', { class: 'sub rf-pad' }, 'No files to show.')); return; }
    const { name, to } = q();
    const from = shortName(name);
    const changedLines = entry.sites.map((s) => s.line).concat(entry.def && p.definition ? [p.definition.line] : []);
    const header = (sub) => CardHeader({ title: pathLabel(entry.path), sub });
    const slow = setTimeout(() => { if (token === st.diffToken) mount(diffHost, header(''), h('div', { class: 'rf-pad' }, SkeletonLines({ widths: ['80%', '60%', '70%'], label: 'Reading the lines' }))); }, 150);
    let lines = st.linesByFile.get(entry.path);
    if (!lines) {
      // the plan carries each site's own line, so a site deep in a long function still shows its edit
      lines = new Map(siteLines(p).get(entry.path) || []);
      const asks = [];
      const names = new Map();
      for (const s of entry.sites) if (s.name && !names.has(s.name) && !lines.has(s.line)) names.set(s.name, undefined);
      const defMissing = entry.def && p.definition && !lines.has(p.definition.line);
      if (ctx.hasTool('definition') && (names.size || defMissing)) {
        for (const n of names.keys()) asks.push(ctx.ask('definition', { name: n, path: entry.path }).then((a) => definitionLines(a, entry.path)));
        if (defMissing) asks.push(ctx.ask('definition', { name, path: p.definition.path, line: p.definition.line }).then((a) => definitionLines(a, entry.path)));
      }
      try {
        const got = await Promise.all(asks.map((a) => a.catch((e) => { if (isAbort(e)) throw e; return new Map(); })));
        for (const m of got) for (const [k, v] of m) if (!lines.has(k)) lines.set(k, v);
      } catch (err) { clearTimeout(slow); if (!isAbort(err)) throw err; return; }
      if (token !== st.diffToken) return;
      st.linesByFile.set(entry.path, lines);
    }
    clearTimeout(slow);
    const d = buildRenameDiff({ lines, changed: changedLines, from, to });
    const total = changedLines.length;
    const rows = d.rows.map((r) => (r.kind === 'gap' ? { kind: 'ctx', spans: [['cm', '…']] } : r));
    if (d.missing.length) rows.push({ kind: 'ctx', spans: [['cm', '… ' + (d.missing.length === 1 ? 'line ' + d.missing[0] : 'lines ' + d.missing.join(', ')) + ': the server did not return text GraphLume could rename here']] });
    const allProved = entry.sites.length > 0 && entry.sites.every((s) => s.confidence === 'exact');
    const sentence = !entry.sites.length ? 'This is the definition. Its name changes with the rename.'
      : allProved ? 'All edits in this file were proved by the compiler.' : 'Some edits here were inferred, not proved. Check each one by hand.';
    mount(diffHost,
      header(d.shown + ' of ' + total + ' ' + (total === 1 ? 'change' : 'changes') + ' shown'),
      rows.length ? DiffBlock({ label: 'Changes in ' + entry.path, lines: rows, class: 'rf-code' }) : h('span', { class: 'sub rf-pad' }, 'The server returned no text for the lines of this file, so no diff can be shown. The sites are listed on the left.'),
      h('div', { class: 'r ac g8 rf-foot' }, entry.weakest ? ConfidenceBadge({ grade: entry.weakest }) : Chip({ label: 'Definition' }), h('span', { class: 'sub sm' }, sentence)));
  }

  // ---- go -------------------------------------------------------------------------------------
  load();

  return {
    update(ctx2) {
      const prevFile = q().file;
      ctx = ctx2;
      if (st.res && st.res.rename.status === 'plan') ctx.setTrail([{ label: 'Overview' }, { label: 'Refactor' }, { label: 'Rename ' + shortName(q().name) }]);
      if (keyOf() !== st.key || !st.res) {
        // choosing one of several definitions keeps the name and adds path and line: focus goes to the heading after
        st.focusAfter = !!(st.res && st.res.rename.status === 'ambiguous');
        nameIn.input.value = q().name; toIn.input.value = q().to; load(); return;
      }
      if (q().file !== prevFile && st.res.rename.status === 'plan') {
        const p = st.res.rename;
        const entries = fileEntries(p);
        const sel = q().file && entries.some((e) => e.path === q().file) ? q().file : entries[0].path;
        const hadFocus = filesHost && filesHost.contains(document.activeElement);
        paintFiles(entries, sel, p);
        paintDiff(entries.find((e) => e.path === sel), p);
        if (hadFocus) { const cur = filesHost.querySelector('[aria-current]'); if (cur) cur.focus(); }
      }
    },
    destroy() { st.token++; st.diffToken++; },
  };
}
