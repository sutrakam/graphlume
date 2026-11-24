// Symbol page: one definition, who calls it, the tests that cover it, the tables it reaches, and who knows it.
// Route: #/symbol/<name>?path=&line=&tab=callers|tests|tables&min=exact|high|medium
// Every figure is a tool answer (definition, callers, callees, tests, owners, explore, graph); see parse.js.
import { scopePrefix } from '../navigation/scope.js';
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural, pathNodes } from '../../core/format.js';
import {
  Page, Card, Button, Chip, Tabs, Table, ConfidenceBadge, Banner, EmptyState, NotAvailable, ErrorState, Avatar, Row, DeferredSkeleton, CardFoot, Menu,
} from '../../components/index.js';
import * as P from './parse.js';
import { loadUiCss, KindBadge, NameLink, PanelIntro, followFocus } from './ui.js';

export const title = (ctx) => ctx.params.name || 'Symbol';

const idle = () => ({ status: 'idle', value: null, error: null });

/** @param {import('../../app.js').ScreenContext} ctx0 */
export default async function symbol(ctx0) {
  await Promise.all([loadUiCss(), loadCss(new URL('./symbol.css', import.meta.url))]);
  let ctx = ctx0;
  let destroyed = false;
  let gen = 0;
  const routeName = ctx0.params.name;
  const idBase = 'sym';

  /** @type {{def: ReturnType<typeof P.parseDefinition>['defs'][number]|null, callers: any, tests: any, tables: any, owners: any, callees: any, reach: any, adr: any, resolved: string}} */
  let S;
  const fresh = () => ({ def: null, callers: idle(), tests: idle(), tables: idle(), owners: idle(), callees: idle(), reach: idle(), adr: idle(), resolved: 'loading' });
  S = fresh();

  const q = () => ctx.query || {};
  const tabNow = () => (P.TABS.includes(q().tab) ? q().tab : 'callers');
  const minNow = () => (P.MIN_LEVELS.some((m) => m.id === q().min) ? q().min : 'all');
  const lineNow = () => (Number(q().line) > 0 ? Number(q().line) : 0);
  const pathNow = () => (typeof q().path === 'string' ? q().path : '');

  const h1 = h('h1', { class: 'h1 mono sym-name' }, routeName);
  const chipsSlot = h('div', { class: 'r ac g8 w' });
  const subSlot = h('p', { class: 'sub sym-sub' });
  const actionsSlot = h('div', { class: 'r g8 sym-actions' });
  const head = h('header', { class: 'sym-head' }, h('div', { class: 'c g8 sym-id' }, chipsSlot, h1, subSlot), actionsSlot);
  const bodySlot = h('div', { class: 'sym-body' });
  const el = Page({ class: 'sym' }, head, bodySlot);

  let tabsEl = null;
  let tabsSig = '';
  let mainCard = null;
  let panelSlot = null;
  let sideEl = null;
  let menu = null;
  let startedKey = '';
  let focusMenu = false;

  const keyOf = () => [routeName, pathNow(), lineNow()].join('|');

  // ---- loading ------------------------------------------------------------------------------

  function args(extra = {}) {
    const d = S.def;
    return { name: d.qualified, path: d.path, line: d.line, ...extra };
  }

  /** Run one loader; keeps going if only the query changed under it (its request was cancelled). */
  async function run(slot, fn, myGen, retry) {
    const s = S[slot];
    s.status = 'loading';
    const myCtx = ctx;
    try {
      const value = await fn();
      if (destroyed || myGen !== gen) return;
      s.value = value; s.status = 'ok'; s.error = null;
    } catch (err) {
      if (destroyed || myGen !== gen) return;
      if (isAbort(err)) {
        s.status = 'idle';
        if (ctx !== myCtx) retry();
        return;
      }
      s.status = err instanceof ToolNotRegisteredError ? 'na' : 'error';
      s.error = err;
    }
    paint(slot);
  }

  /** Ask a tool, or say "not available" (the capabilities probe listed no such tool) without a request. */
  const askTool = (tool, a) => {
    if (!ctx.hasTool(tool)) return Promise.reject(new ToolNotRegisteredError(tool + ' is not registered', { tool }));
    return ctx.ask(tool, a);
  };

  const loaders = {
    callers: (offset = 0, limit = P.PAGE_SIZE) => async () => {
      const m = minNow();
      return P.parseCallers(await askTool('callers', args({ limit, offset, ...(m !== 'all' ? { min_confidence: m } : {}), ...(scopePrefix(ctx) ? { within: scopePrefix(ctx) } : {}) })));
    },
    tests: (offset = 0, limit = P.PAGE_SIZE) => async () => P.parseTests(await askTool('tests', { symbol: S.def.qualified, path: S.def.path, line: S.def.line, limit, offset })),
    tables: () => async () => {
      const a = await askTool('graph', { query: P.reachedTablesSql(S.def.path, S.def.line), limit: 200 });
      if (P.graphFailed(a)) throw new Error('The index could not follow calls to tables for this symbol.');
      return P.parseReachedTables(a.text);
    },
    owners: () => async () => {
      const a = await askTool('owners', { symbol: S.def.qualified, path: S.def.path, line: S.def.line });
      return { people: P.parseOwners(a), summary: plainLine(a), isError: a.is_error, notes: P.notesOf(a) };
    },
    callees: () => async () => P.pageOf(await askTool('callees', args({ limit: 1 }))).total,
    reach: () => async () => P.parseReach(await askTool('explore', args({ limit: 1 }))),
    adr: () => async () => {
      const names = [S.def.name, S.def.qualified];
      const [a, l] = await Promise.allSettled([
        ctx.hasTool('adr') ? ctx.ask('adr', { query: S.def.name }) : Promise.reject(new ToolNotRegisteredError('adr', { tool: 'adr' })),
        ctx.hasTool('lessons') ? ctx.ask('lessons', { top: 100 }) : Promise.reject(new ToolNotRegisteredError('lessons', { tool: 'lessons' })),
      ]);
      for (const r of [a, l]) if (r.status === 'rejected' && isAbort(r.reason)) throw r.reason;
      if (a.status === 'rejected' && l.status === 'rejected') {
        throw a.reason instanceof ToolNotRegisteredError && l.reason instanceof ToolNotRegisteredError ? a.reason : a.reason;
      }
      return P.decisionRows({ adrs: a.status === 'fulfilled' ? P.parseAdrs(a.value) : [], lessons: l.status === 'fulfilled' ? P.parseLessons(l.value, names) : [] });
    },
  };

  function load(slot, ...a) {
    const myGen = gen;
    return run(slot, loaders[slot](...a), myGen, () => { if (S[slot].status === 'idle') load(slot, ...a); });
  }

  function loadAll() {
    if (!S.def) return;
    ['callers', 'tests', 'tables', 'owners', 'callees', 'reach'].forEach((s) => load(s));
    if (ctx.hasTool('adr') || ctx.hasTool('lessons')) load('adr'); else S.adr.status = 'na';
    paintAll();
  }

  async function start() {
    gen += 1;
    const myGen = gen;
    startedKey = keyOf();
    S = fresh();
    h1.textContent = routeName;
    mount(chipsSlot);
    mount(subSlot);
    mount(actionsSlot);
    mount(bodySlot, DeferredSkeleton({ rows: 6, label: 'Loading the symbol' }));
    tabsEl = null; tabsSig = ''; mainCard = null; sideEl = null;
    const moduleFile = P.moduleFileOf(routeName);
    if (moduleFile) {
      // an old link to a caller that is a file's top-level code: say what it is and open its folder, never a dead end
      S.resolved = 'none';
      mount(bodySlot, Card({ pad: true }, EmptyState({
        icon: 'folder', title: 'This is the top-level code of a file, not a function',
        text: `The call is made by code that runs when ${moduleFile} is loaded. Open its folder to see the file.`,
        action: { label: 'Open the folder', href: P.folderHref(moduleFile) },
      })));
      return;
    }
    if (!ctx.hasTool('definition')) {
      S.resolved = 'na';
      mount(bodySlot, NotAvailable({ feature: 'Symbol page', enabledBy: 'Turns on when the server registers the definition tool.', center: true }));
      return;
    }
    let answer;
    try {
      answer = await ctx.ask('definition', { name: routeName, ...(pathNow() ? { path: pathNow() } : {}), ...(lineNow() ? { line: lineNow() } : {}) });
    } catch (err) {
      if (destroyed || myGen !== gen) return;
      if (isAbort(err)) { if (ctx !== ctx0 && !destroyed) start(); return; }
      mount(bodySlot, err instanceof ToolNotRegisteredError
        ? NotAvailable({ feature: 'Symbol page', enabledBy: 'Turns on when the server registers the definition tool.', center: true })
        : ErrorState({ error: err, onRetry: start }));
      return;
    }
    if (destroyed || myGen !== gen) return;
    const d = P.parseDefinition(answer);
    if (d.state === 'none') {
      S.resolved = 'none';
      mount(bodySlot, Card({ pad: true }, EmptyState({
        icon: 'search', title: `No symbol named “${routeName}”`,
        text: (d.note || 'The index has no definition under that exact name.') + ' Press ⌘K to search for a similar name.',
        action: { label: 'Back to Graph', href: ctx.href('/graph') },
      })));
      return;
    }
    if (d.state === 'several') {
      S.resolved = 'several';
      renderChooser(d.defs);
      return;
    }
    S.def = d.defs[0];
    S.resolved = 'ok';
    ctx.setTitle(S.def.qualified);
    renderHead();
    mount(bodySlot);
    loadAll();
  }

  // ---- header ---------------------------------------------------------------------------------

  function renderChooser(defs) {
    const rows = defs.map((d) => Row({
      lead: KindBadge(d.kind, d.qualified, d.path), title: d.qualified, mono: true,
      sub: d.path + ':' + d.line, href: P.symbolHref(d.qualified, { path: d.path, line: d.line }),
    }));
    mount(bodySlot, Card({ column: true, label: 'Definitions' },
      h('div', { class: 'card-h' }, h('h2', { class: 'h2' }, `${number(defs.length)} definitions are named “${routeName}”`), h('span', { class: 'sub sm' }, 'Pick the one you mean.')),
      ...rows));
  }

  function renderHead() {
    const d = S.def;
    h1.textContent = d.qualified;
    const lang = P.languageOf(d.path);
    mount(chipsSlot, KindBadge(d.kind, d.qualified, d.path), Chip({ label: P.kindWord(d.kind) || 'Symbol' }), lang ? Chip({ label: lang }) : null);
    mount(subSlot, 'Defined at ', h('a', { class: 'lnk mono', href: P.folderHref(d.path), title: 'Open the folder this file is in' }, ...pathNodes(d.path), ':' + d.line));
    mount(actionsSlot,
      Button({ label: 'Show on graph', href: P.graphHref(d) }),
      Button({ label: 'Plan a change', href: P.refactorHref(d) }),
      Button({ label: 'Build context pack', href: P.packHref(d), variant: 'primary' }));
  }

  // ---- painting -------------------------------------------------------------------------------

  function paint(slot) {
    if (!S.def) return;
    if (['callers', 'tests', 'tables'].includes(slot)) paintMain(slot === tabNow());
    paintSide();
  }

  function paintAll() { if (S.def) { paintMain(); paintSide(); } }

  function counts() {
    const c = S.callers.status === 'ok' ? S.callers.value.page.total : null;
    const t = S.tests.status === 'ok' ? S.tests.value.page.total : null;
    const tb = S.tables.status === 'ok' ? new Set(S.tables.value.tables.map((x) => x.name)).size : null;
    return { callers: c, tests: t, tables: tb };
  }

  function paintMain(updatePanel = true) {
    const c = counts();
    const sig = JSON.stringify(c) + tabNow();
    const hadFocus = tabsEl && tabsEl.contains(document.activeElement);
    if (!mainCard) {
      panelSlot = h('div', { class: 'sym-panel c f1' });
      mainCard = Card({ column: true, class: 'sym-main f1' });
      mainCard.append(h('div', { class: 'sym-tabs' }), panelSlot);
      ensureBody();
      bodySlot.prepend(mainCard);
    }
    if (sig !== tabsSig) {
      const was = mainCard.firstChild;
      const items = [
        { id: 'callers', label: 'Who calls it', count: c.callers === null ? undefined : number(c.callers), href: tabHref('callers') },
        { id: 'tests', label: 'Tests that cover it', count: c.tests === null ? undefined : number(c.tests), href: tabHref('tests') },
        { id: 'tables', label: 'Tables it reaches', count: c.tables === null ? undefined : number(c.tables), href: tabHref('tables') },
      ];
      tabsEl = Tabs({ items, selected: tabNow(), label: 'What to look at', idBase });
      tabsEl.classList.add('sym-tablist');
      followFocus(tabsEl);
      was.replaceWith(tabsEl);
      tabsSig = sig;
      if (hadFocus) tabsEl.querySelector('[aria-selected="true"]').focus();
    }
    if (!updatePanel && panelSlot.firstChild) return;
    const tab = tabNow();
    // a re-render replaces the certainty button: put focus on its replacement
    const onMenu = document.activeElement && document.activeElement.parentElement && document.activeElement.parentElement.classList.contains('menu-wrap') && panelSlot.contains(document.activeElement);
    panelSlot.setAttribute('role', 'tabpanel');
    panelSlot.id = `${idBase}-panel-${tab}`;
    panelSlot.setAttribute('aria-labelledby', `${idBase}-tab-${tab}`);
    const body = { callers: callersPanel, tests: testsPanel, tables: tablesPanel }[tab]();
    mount(panelSlot, body);
    if (onMenu) { const b = panelSlot.querySelector('.menu-wrap > button'); if (b) b.focus(); }
  }

  function ensureBody() {
    if (!sideEl) { sideEl = h('aside', { class: 'sym-side c g16', aria: { label: 'Context' } }); bodySlot.append(sideEl); }
  }

  function tabHref(tab) { return P.symbolHref(routeName, { path: pathNow(), line: lineNow(), tab, min: minNow() }); }

  function paintSide() {
    ensureBody();
    mount(sideEl, summaryCard(), ownersCard(), decisionsCard(), limitsBanner());
  }

  // ---- panels ---------------------------------------------------------------------------------

  function slotState(slot, feature, enabledBy) {
    const s = S[slot];
    if (s.status === 'idle' || s.status === 'loading') return DeferredSkeleton({ rows: 5, label: 'Loading ' + feature, slowNote: 'Still working. Large projects can take a few seconds here.' });
    if (s.status === 'na') return NotAvailable({ feature, enabledBy, center: true });
    if (s.status === 'error') return h('div', { class: 'pad' }, ErrorState({ error: s.error, onRetry: () => { S[slot] = idle(); load(slot); paintAll(); } }));
    return null;
  }

  // the first page is short so the page is quick; after that each step is bigger, and a list of up to ALL_MAX rows can be
  // opened whole, so a long list is never stuck behind dozens of clicks (g2 F23)
  const STEP = 50;
  const ALL_MAX = 1000;
  const BATCH = 200;
  function moreButton(slot, v, label) {
    const left = v.page.total - v.rows.length;
    if (left <= 0) return null;
    const busy = S[slot].more;
    const step = Math.min(STEP, left);
    const more = Button({
      label: busy ? 'Loading…' : `Show ${number(step)} more`, size: 'sm', disabled: !!busy,
      ariaLabel: busy ? 'Loading more' : undefined,
      onClick: () => showMore(slot, label, step),
    });
    if (busy || left <= step || v.page.total > ALL_MAX) return more;
    return h('span', { class: 'r ac g8' }, more, Button({ label: `Show all ${number(v.page.total)}`, size: 'sm', onClick: () => showMore(slot, label, left) }));
  }

  async function showMore(slot, label, want = STEP) {
    const s = S[slot];
    if (s.more) return;
    s.more = true;
    paintMain();
    const myGen = gen;
    const myCtx = ctx;
    let before = 0;
    try {
      before = s.value.rows.length;
      const goal = Math.min(s.value.page.total, before + want);
      while (s.value.rows.length < goal) {
        const next = await loaders[slot](s.value.rows.length, Math.min(BATCH, goal - s.value.rows.length))();
        if (destroyed || myGen !== gen) return;
        s.value = { ...next, rows: s.value.rows.concat(next.rows) };
        if (!next.rows.length) break;
      }
      ctx.announce(`${label}: showing ${number(s.value.rows.length)} of ${number(s.value.page.total)}`);
    } catch (err) {
      if (destroyed || myGen !== gen) return;
      if (!isAbort(err)) ctx.toast('Could not load more. Try again.', { tone: 'warn' });
      else if (ctx !== myCtx) { s.more = false; showMore(slot, label, want); return; }
    }
    s.more = false;
    paintMain();
    const first = panelSlot.querySelectorAll('tbody tr')[before];
    const link = first && first.querySelector('a');
    if (link) link.focus();
  }

  function showing(v) {
    return `Showing ${number(v.rows.length)} of ${number(v.page.total)}. Long lists are paged so this page stays fast.`;
  }

  function callersPanel() {
    const early = slotState('callers', 'Who calls it', 'Turns on when the server registers the callers tool.');
    const kind = (P.kindWord(S.def.kind) || 'symbol').toLowerCase();
    const filter = certaintyMenu();
    if (early) return h('div', { class: 'c' }, PanelIntro(`Everything that calls this ${kind}.`, filter), early);
    const v = S.callers.value;
    const intro = PanelIntro(`Everything that calls this ${kind}.`, filter);
    if (!v.rows.length) {
      const filtered = minNow() !== 'all';
      return h('div', { class: 'c' }, intro, h('div', { class: 'pad' }, EmptyState({
        icon: 'graph', title: filtered ? 'No callers at this certainty' : 'No callers recorded',
        text: filtered ? 'Try a lower certainty to see weaker matches.' : 'An empty list is not proof that nothing calls it: calls the index could not bind are not shown here.',
        action: filtered ? { label: 'Show all certainties', onClick: () => ctx.setQuery({ min: null }) } : { label: 'Show on graph', href: P.graphHref(S.def) },
      })));
    }
    const table = Table({
      caption: `Callers of ${S.def.qualified}`, rowKey: (r) => r.key, class: 'sym-tbl sym-tbl-c',
      columns: [
        { key: 'name', label: 'Caller', nowrap: true, render: (r) => NameLink({ kind: r.route ? 'endpoint' : r.kind === 'calls' ? '' : r.kind, name: r.name, path: r.path, href: r.route ? P.routeHref(r.name) : P.moduleFileOf(r.name) ? P.folderHref(P.moduleFileOf(r.name)) : P.symbolHref(r.name, { path: r.path }), label: P.moduleFileOf(r.name) ? `Top level of ${P.moduleFileOf(r.name).split('/').pop()}` : undefined }) },
        { key: 'where', label: 'Where', render: (r) => h('span', { class: 'mono mut cell-where', title: r.path + ':' + r.line }, h('span', { class: 'cell-ell' }, shortPath(r.path)), ':' + r.line) },
        { key: 'how', label: 'How it calls', render: (r) => h('span', { class: 'ink2', title: r.why || undefined }, r.how) },
        { key: 'sure', label: 'How sure', render: (r) => ConfidenceBadge({ grade: r.grade }) },
      ],
      rows: v.rows,
    });
    return h('div', { class: 'c' }, intro, h('div', { class: 'tbl-wrap' }, table), CardFoot({ text: showing(v) }, moreButton('callers', v, 'Callers')));
  }

  function testsPanel() {
    const early = slotState('tests', 'Tests that cover it', 'Turns on when the server registers the tests tool.');
    const intro = PanelIntro('Tests that exercise this function, directly or through something it calls.');
    if (early) return h('div', { class: 'c' }, intro, early);
    const v = S.tests.value;
    const gap = v.page.total === 0
      ? Banner({ tone: v.rel.level && v.rel.level !== 'good' ? 'warn' : 'info', class: 'sym-gap' },
        h('b', null, v.rel.level && v.rel.level !== 'good' ? 'Unknown: ' : 'Gap: '),
        v.rel.level && v.rel.level !== 'good' && v.rel.lead ? v.rel.lead : `no test covers this ${(P.kindWord(S.def.kind) || 'symbol').toLowerCase()}.`)
      : null;
    const table = v.rows.length ? Table({
      caption: `Tests that cover ${S.def.qualified}`, rowKey: (r) => r.key, class: 'sym-tbl sym-tbl-c',
      columns: [
        { key: 'name', label: 'Test', nowrap: true, render: (r) => NameLink({ kind: 'test', name: r.name, path: r.path, href: P.symbolHref(r.name, { path: r.path }) }) },
        { key: 'where', label: 'Where', render: (r) => h('span', { class: 'mono mut cell-where', title: r.path }, h('span', { class: 'cell-ell cell-full' }, shortPath(r.path))) },
        { key: 'reaches', label: 'Reaches it', render: (r) => h('span', { class: 'ink2', title: r.why || undefined }, r.reaches) },
        { key: 'sure', label: 'How sure', render: (r) => ConfidenceBadge({ grade: r.grade }) },
      ],
      rows: v.rows,
    }) : null;
    const untested = h('a', { class: 'lnk sm', href: P.untestedHref() }, 'See all untested code');
    return h('div', { class: 'c' }, intro, table ? h('div', { class: 'tbl-wrap' }, table) : null, gap ? h('div', { class: 'pad' }, gap) : null,
      CardFoot({ text: v.rows.length ? showing(v) : 'Showing 0 of 0.' }, moreButton('tests', v, 'Tests'), untested));
  }

  function tablesPanel() {
    const early = slotState('tables', 'Tables it reaches', 'Turns on when the server registers the graph tool, which this view uses to follow calls to tables.');
    const intro = PanelIntro('Database tables this function can reach by following calls, and the path it takes.');
    if (early) return h('div', { class: 'c' }, intro, early);
    const v = S.tables.value;
    if (!v.tables.length) {
      return h('div', { class: 'c' }, intro, h('div', { class: 'pad' }, EmptyState({
        icon: 'box', title: 'No table reached', text: 'No read or write of a table was found within four hops of the calls the index recorded. Statements built at run time are not visible.',
        action: { label: 'Open routes and data', href: ctx.href('/data', { tab: 'tables' }) },
      })));
    }
    const table = Table({
      caption: `Tables reached by ${S.def.qualified}`, rowKey: (r) => r.key, class: 'sym-tbl sym-tbl-t',
      columns: [
        { key: 'name', label: 'Table', render: (r) => NameLink({ kind: 'table', name: r.name, href: P.tableHref(r.name) }) },
        { key: 'what', label: 'What happens', render: (r) => Chip({ label: r.access, tone: r.access === 'Writes' ? 'warn' : 'default' }) },
        { key: 'path', label: 'Path', render: (r) => h('span', { class: 'mono mut sm', title: P.chainText(r) }, P.chainText(r)) },
        { key: 'sure', label: 'How sure', render: (r) => ConfidenceBadge({ grade: r.grade }) },
      ],
      rows: v.tables,
    });
    return h('div', { class: 'c' }, intro, h('div', { class: 'tbl-wrap' }, table),
      CardFoot({ text: 'Follows up to four hops of recorded calls and interface implementations.' + (v.capped ? ' The search stopped early on a very connected function, so more tables may be reachable.' : '') }));
  }

  function certaintyMenu() {
    if (menu && menu.destroy) menu.destroy();
    menu = Menu({
      label: 'Certainty', value: minNow(), items: P.MIN_LEVELS,
      buttonText: (it) => 'Certainty: ' + (it.id === 'all' ? 'all' : it.label.toLowerCase()),
      onPick: (id) => { focusMenu = true; ctx.setQuery({ min: id === 'all' ? null : id }); },
    });
    return menu;
  }

  // ---- side column ----------------------------------------------------------------------------

  function summaryCard() {
    const c = counts();
    const callees = S.callees.status === 'ok' ? S.callees.value : null;
    const text = P.summarize({ callers: c.callers, tests: c.tests, tables: c.tables, callees });
    const reach = S.reach.status === 'ok' ? S.reach.value : '';
    const loading = !text && ['idle', 'loading'].includes(S.callers.status);
    return Card({ pad: true, column: true, class: 'g8', label: 'In one sentence' },
      h('h2', { class: 'lbl' }, 'In one sentence'),
      loading ? DeferredSkeleton({ rows: 2, label: 'Loading the summary' } ) : h('p', { class: 'sym-sentence' }, text || 'The index could not summarise this symbol.'),
      reach ? h('span', { class: 'sym-reach', title: 'From the explore tool' }, 'Reach ', h('b', null, reach)) : null);
  }

  function ownersCard() {
    const o = S.owners;
    const head = h('div', { class: 'r ac jb' }, h('h2', { class: 'lbl' }, 'Who knows it'), h('a', { class: 'lnk sm', href: P.peopleHref() }, 'Details'));
    let body;
    if (o.status === 'idle' || o.status === 'loading') body = DeferredSkeleton({ rows: 3, label: 'Loading who knows it', slowNote: 'Reading the commit history. This can take a minute on a large project.' });
    else if (o.status === 'na') body = NotAvailable({ enabledBy: 'Turns on when the server registers the owners tool.' });
    else if (o.status === 'error') body = ErrorState({ error: o.error, onRetry: () => { S.owners = idle(); load('owners'); paintSide(); } });
    else if (!o.value.people.length) body = h('p', { class: 'sub sm' }, o.value.summary || 'No recent changes were found for the code this reaches.');
    else {
      body = h('div', { class: 'c g12' },
        ...o.value.people.map((p) => h('div', { class: 'r ac g12 sym-person' },
          Avatar({ name: p.name, size: 'lg' }), h('span', { class: 'f1 ell', title: p.why }, p.name),
          p.share === null ? null : h('span', { class: 'b tnum', title: p.why }, p.share + '%'))),
        h('span', { class: 'sub sm' }, 'Share of the code a change here reaches that they changed recently. People overlap, so shares do not add up to 100%.'));
    }
    return Card({ pad: true, column: true, class: 'g12', label: 'Who knows it' }, head, body);
  }

  function decisionsCard() {
    const a = S.adr;
    const head = h('div', { class: 'r ac jb' }, h('h2', { class: 'lbl' }, 'Decisions and lessons'), a.status === 'ok' ? h('a', { class: 'lnk sm', href: '#/tour' }, 'All') : null);
    let body;
    if (a.status === 'na') body = NotAvailable({ enabledBy: 'Turns on when the server registers the adr and lessons tools.' });
    else if (a.status === 'idle' || a.status === 'loading') body = DeferredSkeleton({ rows: 2, label: 'Loading decisions' });
    else if (a.status === 'error') body = ErrorState({ error: a.error, onRetry: () => { S.adr = idle(); load('adr'); paintSide(); } });
    else if (!a.value.length) body = h('p', { class: 'sub sm' }, 'No decision record or lesson names this symbol.');
    else body = h('div', { class: 'c g12' }, ...a.value.map((d) => h('a', { class: 'c sym-decision', href: d.href }, h('span', { class: 'b' }, d.title), d.sub ? h('span', { class: 'sub sm sym-clamp' }, d.sub) : null)));
    return Card({ pad: true, column: true, class: 'g12', label: 'Decisions and lessons' }, head, body);
  }

  function limitsBanner() {
    const parts = [];
    const c = S.callers; const t = S.tests; const tb = S.tables;
    if (c.status === 'ok') parts.push({ label: 'Callers', rel: c.value.rel, notes: c.value.notes });
    if (t.status === 'ok') parts.push({ label: 'Tests', rel: t.value.rel, notes: t.value.notes });
    const lim = P.limitsOf(parts);
    const pending = ['idle', 'loading'].includes(c.status) || ['idle', 'loading'].includes(t.status);
    const flagged = lim.flagged.slice();
    if (tb.status === 'ok' && tb.value.capped) flagged.push({ label: 'Tables', text: 'The search for tables stopped early on a very connected function, so more may be reachable.' });
    const body = flagged.length
      ? flagged.map((f) => h('span', { class: 'c' }, h('span', null, h('b', null, f.label + ': '), P.withSeparators(f.text))))
      : [pending ? 'Checking what the index could not see.' : 'The index flagged nothing it could not see for this symbol.'];
    const details = lim.all.length ? h('details', { class: 'sym-notes' }, h('summary', null, `All notes from the index (${number(lim.all.length)})`),
      h('ul', null, ...lim.all.map((n) => h('li', null, h('b', null, n.label + ': '), P.withSeparators(n.text))))) : null;
    return Banner({ tone: flagged.length ? 'warn' : 'info', icon: 'alert', class: 'sym-limits' }, h('b', null, 'What we couldn’t see. '), h('span', { class: 'c g4' }, ...body), details);
  }

  // ---- lifecycle ------------------------------------------------------------------------------

  start();

  return {
    el,
    destroy() { destroyed = true; if (menu && menu.destroy) menu.destroy(); },
    update(next) {
      const prevMin = minNow();
      ctx = next;
      if (keyOf() !== startedKey) { start(); return; }
      if (!S.def) return;
      if (minNow() !== prevMin) {
        S.callers = idle();
        load('callers');
      }
      // requests the navigation cancelled (they were still running) are retried by their own handlers
      for (const slot of ['callers', 'tests', 'tables', 'owners', 'callees', 'reach', 'adr']) {
        if (S[slot].status === 'idle' && !(slot === 'adr' && !ctx.hasTool('adr') && !ctx.hasTool('lessons'))) load(slot);
      }
      if (tabsEl) tabsEl.setSelected(tabNow());
      paintAll();
      if (focusMenu) { focusMenu = false; const b = el.querySelector('.menu-wrap > button'); if (b) b.focus(); }
    },
  };
}

/** The last two parts of a path ("api/capture.go"), as the mock shows them; the full path is in the title. */
function shortPath(p) {
  const parts = String(p || '').split('/');
  return parts.length > 2 ? '\u2026/' + parts.slice(-2).join('/') : String(p || '');
}

/** One plain line from a tool answer: result.summary, else the first non-metadata text line. */
function plainLine(answer) {
  const r = answer && answer.result;
  if (r && typeof r.summary === 'string' && r.summary) return r.summary;
  const t = String((answer && answer.text) || '').split('\n').map((l) => l.trim()).find((l) => l && !l.startsWith('===') && !/^[a-z_]+:/.test(l));
  return t || '';
}
