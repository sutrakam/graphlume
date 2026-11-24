// People and test coverage. Route #/people?tab=who|tests
// Reads: busfactor, owners, tests, and graph (a read-only SQL query) for the most-called functions and the calls into folders.
import { h, mount } from '../../core/h.js';
import { scopePrefix } from '../navigation/scope.js';
import { loadCss } from '../../core/css.js';
import { dataOf, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { rovingKeys } from '../../core/a11y.js';
import { icons } from '../../core/icons.js';
import { number, plural, pathNodes } from '../../core/format.js';
import { Button, Chip, Card, CardHeader, Page, PageHead, Table, Avatar, EmptyState, NotAvailable, ErrorState, SkeletonLines } from '../../components/index.js';
import {
  parseBusfactor, mergeBusPages, windowWords, leaveWord, agoWords, parseOwners, parseTests, testsWord, CALLED_SQL, CALLED_SQL_PLAIN, FOLDERS_SQL, calledSqlIn, foldersSqlIn, parseCalled, parseFolders,
  scatterPoints, placeLabels, pool,
} from './parse.js';

export const title = 'People and test coverage';

// The history read for who changed what: a period, not a commit count. A fixed count is two days on a busy repository
// and one name everywhere. The server caps the walk with a commit budget and says which bound it hit; the card shows it.
const MONTHS = 12;
// Rows per page of the measured list, and per call when every measured folder is asked for (the tool's page maximum).
const PAGE = 50;
const ALL_PAGE = 200;

const SVG_LABEL = 'Folders plotted by the share of calls into them that come from tests and the number of calls they get from other folders';

export default async function people(ctx) {
  await loadCss(new URL('./people.css', import.meta.url));
  const panelHost = h('div', { class: 'r g16 st fill people-panel' });
  const switcher = h('div', { class: 'seg', role: 'tablist', 'aria-label': 'People and tests views' });
  const el = Page({ class: 'people-page' }, PageHead({ title: 'People and test coverage', sub: 'Who knows each part of the code, and which risky parts have no test.', actions: switcher }), panelHost);
  const state = { who: null, tests: null, called: null, calledSignal: null };
  let tab = tabOf(ctx);

  rovingKeys(switcher, () => [...switcher.querySelectorAll('[role="tab"]')], { orientation: 'horizontal' });
  drawSwitcher();
  show();
  return { el, update: (next) => { ctx = next; const t = tabOf(ctx); if (t !== tab) { tab = t; drawSwitcher(); } show(); }, destroy: () => {} };

  function tabOf(c) { return c.query.tab === 'tests' ? 'tests' : 'who'; }
  function href(t) { return ctx.href('/people', t === 'who' ? {} : { tab: t }); }

  function drawSwitcher() {
    if (!switcher.firstChild) {
      mount(switcher, ...[{ id: 'who', label: 'Who knows it' }, { id: 'tests', label: 'What is tested' }].map((t) => h('a', {
        role: 'tab', href: href(t.id), id: 'people-tab-' + t.id, data: { tab: t.id }, aria: { controls: 'people-panel' },
      }, t.label)));
    }
    // Update in place, so a tab that has focus keeps it when the view changes.
    switcher.querySelectorAll('[role="tab"]').forEach((a) => {
      const on = a.getAttribute('data-tab') === tab;
      a.classList.toggle('on', on);
      a.setAttribute('aria-selected', String(on));
      a.setAttribute('tabindex', on ? '0' : '-1');
    });
  }

  function show() {
    panelHost.setAttribute('role', 'tabpanel');
    panelHost.id = 'people-panel';
    panelHost.setAttribute('aria-labelledby', 'people-tab-' + tab);
    ctx.setTrail([{ label: 'Overview' }, { label: 'People & tests' }]);
    if (tab === 'who') whoTab(); else testsTab();
  }

  function unavailable(feature, tool) { return Card({ pad: true, class: 'f1' }, NotAvailable({ feature, enabledBy: 'Turns on when the server registers the ' + tool + ' tool.' })); }
  function skeleton(label) { return Card({ pad: true, class: 'f1' }, SkeletonLines({ widths: ['40%', '90%', '70%'], label })); }
  function failed(err, retry) { return Card({ pad: true, class: 'f1' }, err instanceof ToolNotRegisteredError ? NotAvailable({ enabledBy: 'Turns on when the server registers the tool.' }) : ErrorState({ error: err, onRetry: retry })); }

  // ---- shared: the most-called functions (feeds the link on the first tab and the table on the second) ----

  // Shared between the two tabs, so it is asked under the view that started it. When the person switches tabs while it
  // is in flight, that view's signal cancels it: the next view asks again under its own signal instead of showing the
  // cancellation. An aborted request is never an error on screen.
  function loadCalled() {
    if (state.called && !(state.calledSignal && state.calledSignal.aborted)) return state.called;
    const c = ctx;
    state.calledSignal = c.signal || null;
    const mine = (async () => {
      if (!c.hasTool('graph')) return { state: 'na' };
      // A schema without the hinted key falls back to the plain query; a query cut by the tool's time limit on a cold
      // index is asked once more, when the pages it read are warm.
      const pfx = scopePrefix(c);
      let query = pfx ? calledSqlIn(pfx) : CALLED_SQL;
      for (let attempt = 0; ; attempt += 1) {
        try {
          const a = await c.ask('graph', { query, limit: 12 }, { strict: true });
          return { state: 'ok', rows: parseCalled(a.text) };
        } catch (err) {
          if (isAbort(err)) throw err;
          const msg = String(err && err.message);
          if (query === CALLED_SQL && /no such index/i.test(msg)) { query = CALLED_SQL_PLAIN; continue; }
          if (attempt < 1 && /deadline exceeded|interrupted/i.test(msg)) continue;
          return { state: 'err', error: err };
        }
      }
    })();
    state.called = mine;
    mine.catch(() => { if (state.called === mine) state.called = null; });
    return mine;
  }

  /** loadCalled for the current view: a cancellation from an earlier view is retried, never returned. */
  async function calledNow() {
    for (let i = 0; i < 3; i += 1) {
      try { return await loadCalled(); } catch (err) {
        if (!isAbort(err) || (ctx.signal && ctx.signal.aborted)) throw err;
      }
    }
    return loadCalled();
  }

  // ---- who knows it --------------------------------------------------------------------------------

  function busPage(offset, limit) {
    return ctx.ask('busfactor', { months: MONTHS, limit, offset, ...(scopePrefix(ctx) ? { path: scopePrefix(ctx) } : {}) }, { strict: true }).then((a) => parseBusfactor(dataOf(a)));
  }

  async function whoTab() {
    if (!ctx.hasTool('busfactor')) { mount(panelHost, unavailable('Who knows it', 'busfactor')); return; }
    if (state.who) { drawWho(state.who); return; }
    mount(panelHost, skeleton('Loading who changed what'));
    try {
      const data = await busPage(0, PAGE);
      state.who = data;
      if (tab === 'who') drawWho(data);
    } catch (err) { if (!isAbort(err) && tab === 'who') mount(panelHost, failed(err, () => { state.who = null; whoTab(); })); }
  }

  /** Every measured folder: the pages after the first, read with the tool's offset until none is left. */
  async function showAllMeasured(btn) {
    if (!state.who) return;
    btn.disabled = true;
    btn.setAttribute('aria-busy', 'true');
    try {
      let d = state.who;
      for (let i = 0; i < 100 && d.nextOffset !== null && d.nextOffset !== undefined; i += 1) {
        d = mergeBusPages(d, await busPage(d.nextOffset, ALL_PAGE));
      }
      state.who = d;
      if (tab === 'who') { drawWho(d); ctx.announce('Showing all ' + number(d.rows.length) + ' measured folders'); }
    } catch (err) {
      if (isAbort(err)) return;
      btn.disabled = false;
      btn.removeAttribute('aria-busy');
      ctx.toast('The rest of the measured folders could not be read: ' + (err && err.message ? err.message : 'unknown error'), { tone: 'crit' });
    }
  }

  function drawWho(d) {
    const main = Card({ column: true, class: 'f1', label: 'Knowledge by module' },
      CardHeader({ title: 'Knowledge by module', sub: windowWords(d, number) }),
      d.rows.length
        ? Table({
          caption: 'Knowledge by module', rows: d.rows, rowKey: (r) => r.path,
          columns: [
            { key: 'module', label: 'Module', render: (r) => h('a', { class: 'c people-mod', href: ctx.href('/graph', { focus: r.path }), title: r.path }, h('span', { class: 'lnk b' }, r.name), h('span', { class: 'sub sm' }, pathNodes(r.path))) },
            { key: 'people', label: 'Main people', render: (r) => r.top ? h('span', { class: 'r ac g8' }, Avatar({ name: r.top.name }), h('span', { class: 'sm' }, r.top.name + ' ' + r.top.share + '%' + (r.people > 1 ? ' · ' + plural(r.people, 'person', 'people') : ''))) : h('span', { class: 'sub sm' }, 'Not measured') },
            { key: 'leave', label: 'If someone leaves', render: (r) => { const w = leaveWord(r.busFactor); return Chip({ tone: w.tone, label: w.label, title: r.raw }); } },
            { key: 'last', label: 'Last changed', render: (r) => h('span', { class: 'sub', title: r.last }, r.last ? agoWords(r.last) : '–') },
          ],
        })
        : h('div', { class: 'pad' }, EmptyState({ icon: 'people', title: 'No folder could be measured', text: 'A folder needs at least ' + d.minCommits + ' commits in the window before its people are counted. An empty list means too little history, not that knowledge is well spread.' })),
      h('div', { class: 'r ac jb people-foot' },
        h('span', { class: 'sub sm' }, 'Showing ' + number(d.rows.length) + ' of ' + number(d.measured) + ' measured folders' + (d.unmeasured ? '. ' + number(d.unmeasured) + ' more have fewer than ' + d.minCommits + ' commits and are not measured.' : '')),
        h('span', { class: 'r ac g12' },
          d.rows.length < d.measured && d.nextOffset !== null ? showAllButton() : null,
          h('a', { class: 'lnk sm', href: ctx.href('/folders') }, 'Browse all folders'))));

    function showAllButton() { const b = Button({ label: 'Show all measured', size: 'sm', onClick: () => showAllMeasured(b) }); return b; }

    const top = d.rows.find((r) => r.busFactor === 1) || null;
    const worth = Card({ pad: true, class: 'c g12', label: 'Worth knowing' },
      h('span', { class: 'lbl' }, 'Worth knowing'),
      h('p', { class: 'people-para' },
        top
          ? [h('b', null, top.name), ' (', h('span', { class: 'mono' }, top.path), ') has a bus factor of 1: ' + top.top.name + ' made ' + top.top.share + '% of its ' + plural(top.commits, 'recent commit') + '.']
          : d.rows.length ? 'No measured folder rests on one person.' : 'Nothing could be measured yet, so nothing can be said about who knows what.'),
      h('p', { class: 'sub sm' }, 'This counts who changed the code, not who understands it.'),
      h('div', { 'data-slot': 'ask-link' }));
    mount(panelHost, main, h('aside', { class: 'c g16 people-aside' }, worth));
    // The link to a function's owners needs a function to point at: the most-called one, once known.
    calledNow().then((c) => {
      if (tab !== 'who' || c.state !== 'ok' || !c.rows.length) return;
      const slot = worth.querySelector('[data-slot="ask-link"]');
      if (slot) mount(slot, Button({ label: 'See who to ask about a function', href: ctx.href(['symbol', c.rows[0].name], { path: c.rows[0].path, line: c.rows[0].line }) }));
    }).catch(() => {});
  }

  // ---- what is tested -----------------------------------------------------------------------------

  function testsTab() {
    const scatterHost = h('div', { class: 'c' }, SkeletonLines({ widths: ['60%', '80%'], label: 'Loading the folder chart' }));
    const tableHost = h('div', { class: 'c' }, SkeletonLines({ widths: ['40%', '90%', '70%'], label: 'Loading untested functions' }));
    const left = h('div', { class: 'c g16 f1 people-left' },
      Card({ column: true, label: 'Risk against testing, by folder' }, CardHeader({ title: 'Risk against testing, by folder', sub: 'Top-left is the danger zone' }), scatterHost),
      Card({ column: true, class: 'f1', label: 'Untested code many things depend on' }, CardHeader({ title: 'Untested code many things depend on', sub: 'Fewer than two proven tests, among the most-called functions' }), tableHost));
    const aside = h('aside', { class: 'c g16 people-aside' },
      ctx.writes ? Card({ pad: true, class: 'c g12', label: 'Add real coverage' },
        h('span', { class: 'lbl' }, 'Add real coverage'),
        h('p', { class: 'people-para' }, 'Drop in a coverage file to see which lines your tests really run, not just which tests reach a function.'),
        h('div', { class: 'c ac jc g8 people-drop' }, icons.box({ size: 'l' }), h('span', { class: 'b' }, 'Drop a file or browse'), h('span', { class: 'sub sm' }, 'lcov, Go cover profile, Cobertura'))) : null,
      Card({ pad: true, class: 'c g8', label: 'How tests are counted' },
        h('span', { class: 'lbl' }, 'How tests are counted'),
        h('p', { class: 'sub' }, 'A test counts when GraphLume can follow a chain of calls from it to the function (exact or high certainty). A test found only by its name or its place in the folder is reported as a name match, not as coverage.'),
        h('p', { class: 'sub' }, 'These are not line-by-line figures: a function reached by a test may still have untested branches.')));
    mount(panelHost, left, aside);
    fillScatter(scatterHost);
    fillTable(tableHost);
  }

  async function fillScatter(host) {
    if (!ctx.hasTool('graph')) { mount(host, h('div', { class: 'pad' }, NotAvailable({ feature: 'Folder chart', enabledBy: 'Turns on when the server registers the graph tool.' }))); return; }
    try {
      if (!state.folders) {
        const a = await ctx.ask('graph', { query: foldersSqlIn(scopePrefix(ctx)), limit: 12 }, { strict: true });
        state.folders = parseFolders(a.text);
      }
      if (tab !== 'tests') return;
      mount(host, state.folders.length ? scatter(state.folders) : h('div', { class: 'pad' }, EmptyState({ icon: 'graph', title: 'No calls between folders to plot', text: 'The index records no calls into any folder.' })));
    } catch (err) { if (!isAbort(err)) mount(host, h('div', { class: 'pad' }, ErrorState({ error: err, onRetry: () => { state.folders = null; mount(host, SkeletonLines({ label: 'Loading' })); fillScatter(host); } }))); }
  }

  function scatter(folders) {
    const S = scatterPoints(folders);
    const b = S.box;
    const spots = placeLabels(S.points, { box: b });
    const label = SVG_LABEL + '. Each folder is a button that opens it on the graph. ' + S.points.map((p) => p.label + ': ' + Math.round(p.testedShare * 100) + '% from tests, ' + plural(p.fromOther, 'call') + ' from other folders').join('; ') + '.';
    const svg = h('svg', { viewBox: '0 0 ' + b.w + ' ' + b.h, width: '100%', height: b.h, class: 'people-svg', role: 'group', aria: { label } },
      h('rect', { x: S.zone.x, y: S.zone.y, width: S.zone.w, height: S.zone.h, rx: 6, class: 'sc-zone' }),
      h('text', { x: S.zone.x + 10, y: S.zone.y + S.zone.h - 10, class: 'sc-zone-t' }, 'Risky and untested'),
      h('path', { d: 'M' + b.left + ' ' + b.top + 'V' + b.bottom + 'H' + b.right, class: 'sc-axis' }),
      h('text', { x: (b.left + b.right) / 2, y: b.h - 6, class: 'sc-ax', 'text-anchor': 'middle' }, 'Share of calls into the folder that come from tests →'),
      h('text', { x: 14, y: (b.top + b.bottom) / 2, class: 'sc-ax', 'text-anchor': 'middle', transform: 'rotate(-90 14 ' + (b.top + b.bottom) / 2 + ')' }, 'Calls from other folders →'),
      // Each point is a button named for its folder and figures: click, Enter or Space opens the folder on the graph.
      S.points.map((p, i) => {
        const name = (p.folder || 'Root') + ': ' + Math.round(p.testedShare * 100) + '% of ' + plural(p.callsIn, 'call') + ' come from tests; ' + plural(p.fromOther, 'call') + ' come from other folders. Show on graph';
        const go = () => ctx.navigate('/graph', { focus: p.folder });
        return h('g', {
          class: 'sc-pt', role: 'button', tabindex: '0', aria: { label: name }, data: { folder: p.folder },
          on: { click: go, keydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go(); } } },
        },
        spots[i].lead ? h('line', { x1: p.x, y1: p.y, x2: spots[i].anchor === 'end' ? spots[i].x + 2 : spots[i].anchor === 'middle' ? spots[i].x : spots[i].x - 2, y2: spots[i].y - 4, class: 'sc-lead' }) : null,
        h('circle', { cx: p.x, cy: p.y, r: 13, class: 'sc-ring' }),
        h('circle', { cx: p.x, cy: p.y, r: 9, class: 'sc-dot sc-' + p.tone }),
        h('text', { x: spots[i].x, y: spots[i].y, class: 'sc-lbl', 'text-anchor': spots[i].anchor }, p.label),
        h('svg:title', null, name));
      }));
    return h('div', { class: 'people-chart' }, svg, h('p', { class: 'sub sm people-chart-note' }, 'Calls are counted between files that GraphLume could bind. Tests are found by file name. A folder with few calls in may look safer than it is.'));
  }

  async function fillTable(host) {
    let called;
    try { called = await calledNow(); } catch (err) {
      if (isAbort(err)) return; // this view was left; the next one asks for itself
      called = { state: 'err', error: err };
    }
    if (tab !== 'tests') return;
    if (called.state === 'na') { mount(host, h('div', { class: 'pad' }, NotAvailable({ feature: 'Untested functions', enabledBy: 'Turns on when the server registers the graph tool.' }))); return; }
    if (called.state === 'err') { mount(host, h('div', { class: 'pad' }, ErrorState({ error: called.error, onRetry: () => { state.called = null; mount(host, SkeletonLines({ label: 'Loading' })); fillTable(host); } }))); return; }
    if (!called.rows.length) { mount(host, h('div', { class: 'pad' }, EmptyState({ icon: 'search', title: 'No function is called by another', text: 'The index records no calls between functions.' }))); return; }
    if (!ctx.hasTool('tests')) { mount(host, h('div', { class: 'pad' }, NotAvailable({ feature: 'Untested functions', enabledBy: 'Turns on when the server registers the tests tool.' }))); return; }
    try {
      if (!state.tests) {
        state.tests = await pool(called.rows.map((r) => async () => {
          try { return { row: r, tests: parseTests(dataOf(await ctx.ask('tests', { symbol: r.name, path: r.path, line: r.line }, { strict: true }))) }; } catch (err) { if (isAbort(err)) throw err; return { row: r, tests: null }; }
        }), 4);
      }
      if (tab !== 'tests') return;
      const rows = state.tests.filter((x) => !x.tests || x.tests.strong <= 1).slice(0, 8);
      if (!rows.length) { mount(host, h('div', { class: 'pad' }, EmptyState({ icon: 'check', title: 'The most-called functions are all tested', text: 'Each of the ' + called.rows.length + ' functions with the most callers has at least two tests that reach it through calls GraphLume can prove.' }))); return; }
      mount(host, tableFor(rows));
      askOwners(host, rows);
    } catch (err) { if (!isAbort(err)) mount(host, h('div', { class: 'pad' }, ErrorState({ error: err, onRetry: () => { state.tests = null; mount(host, SkeletonLines({ label: 'Loading' })); fillTable(host); } }))); }
  }

  function tableFor(rows) {
    return Table({
      caption: 'Untested code many things depend on', dense: true, rows, rowKey: (r) => r.row.path + ':' + r.row.line,
      columns: [
        { key: 'fn', label: 'Function', render: (r) => h('a', { class: 'lnk mono', href: ctx.href(['symbol', r.row.name], { path: r.row.path, line: r.row.line }), title: r.row.path + ':' + r.row.line }, r.row.name) },
        { key: 'callers', label: 'Called by', render: (r) => h('span', { class: 'tnum', title: 'Different functions that call it' }, number(r.row.callers)) },
        { key: 'tests', label: 'Tests', render: (r) => { const w = testsWord(r.tests); return Chip({ tone: w.tone, label: w.label, title: r.tests ? plural(r.tests.total, 'test') + ' found, ' + r.tests.strong + ' proven by a call chain' : undefined }); } },
        { key: 'ask', label: 'Ask', render: (r) => h('span', { class: 'people-ask', 'data-owner': r.row.path + ':' + r.row.line }, '…') },
      ],
    });
  }

  async function askOwners(host, rows) {
    if (!ctx.hasTool('owners')) { host.querySelectorAll('.people-ask').forEach((c) => mount(c, h('span', { class: 'sub sm' }, '–'))); return; }
    await pool(rows.map((x) => async () => {
      let who = null;
      try { who = parseOwners(dataOf(await ctx.ask('owners', { symbol: x.row.name, path: x.row.path, line: x.row.line, limit: 1, months: MONTHS }, { strict: true })))[0] || null; } catch (err) { if (isAbort(err)) throw err; }
      const cell = host.querySelector('[data-owner="' + CSS.escape(x.row.path + ':' + x.row.line) + '"]');
      if (cell) mount(cell, who ? h('span', { class: 'r ac g8' }, Avatar({ name: who.name }), h('span', { class: 'sm' }, who.name)) : h('span', { class: 'sub sm' }, '–'));
    }), 3).catch(() => {});
  }
}
