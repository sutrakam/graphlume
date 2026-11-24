// Routes and data: web routes, database tables, events and settings keys, each filterable and paged.
// Route: #/data?tab=routes|tables|events|config&q=&method=&page=&sel=&within=
// Reads: endpoints, tables and config (paged and filtered by the server), events, references, tests; graph (read-only SQL)
// for what no list tool returns yet (the function behind each route, tables a route reaches, who calls a route). See parse.js.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural } from '../../core/format.js';
import {
  Page, PageHead, Card, Button, Chip, Tabs, Table, Segmented, Input, ConfidenceBadge, EmptyState, NotAvailable, ErrorState, Banner, DeferredSkeleton,
} from '../../components/index.js';
import * as P from '../symbol/parse.js';
import { loadUiCss, NameLink, KindBadge, dotted, followFocus } from '../symbol/ui.js';
import * as D from './parse.js';

const idle = () => ({ status: 'idle', value: null, error: null });
const FILTER_LABEL = { routes: 'Filter routes', tables: 'Filter tables', events: 'Filter events' };
const METHOD_TONE = { GET: 'ok', POST: 'warn', PUT: 'warn', PATCH: 'warn', DELETE: 'crit' };

/** @param {import('../../app.js').ScreenContext} ctx0 */
export default async function data(ctx0) {
  await Promise.all([loadUiCss(), loadCss(new URL('./data.css', import.meta.url))]);
  let ctx = ctx0;
  let destroyed = false;
  const idBase = 'data';

  const S = {
    // one page of each server-paged list, for the filter and page in the URL (sig)
    lists: { routes: { ...idle(), sig: '' }, tables: { ...idle(), sig: '' }, config: { ...idle(), sig: '' } },
    events: idle(),
    // whole-list facts: the unfiltered totals for the tab counts, and the methods the routes use
    totals: { routes: null, tables: null, config: null }, facets: idle(), methods: [],
    // every row seen on any page, so a selection survives paging and a deep link resolves
    cache: { routes: new Map(), tables: new Map(), config: new Map() }, resolving: new Set(), resolved: new Set(),
    handlers: new Map(), tableCounts: new Map(), asked: new Set(), enrichFailed: false,
    looked: [], lookup: { key: '', busy: false },
    detail: { key: '', tab: '', gen: 0, parts: {} },
  };

  const q = () => ctx.query || {};
  const tabNow = () => (D.TABS.includes(q().tab) ? q().tab : 'routes');
  const textQ = () => (typeof q().q === 'string' ? q().q : '');
  const methodQ = () => (typeof q().method === 'string' ? q().method : '');
  const pageQ = () => Math.max(1, Number(q().page) || 1);
  const selQ = () => (typeof q().sel === 'string' ? q().sel : '');
  // the folder the lists answer for: `within` when this screen names one, else the scope chosen in the shell (g2 F10)
  const withinQ = () => (typeof q().within === 'string' && q().within ? q().within : typeof q().scope === 'string' ? q().scope : '');
  // only the endpoints and tables tools filter by folder; events and settings keys cover the whole project (the scope bar says so)
  const FOLDER_TABS = new Set(['routes', 'tables']);
  const withinFor = (tab) => (FOLDER_TABS.has(tab) ? withinQ() : '');

  // ---- skeleton of the page -------------------------------------------------------------------

  const exportBtn = Button({ label: 'Export CSV', onClick: () => exportCsv() });
  const head = PageHead({
    title: 'Routes and data',
    sub: 'Everything your code exposes or stores: web routes, database tables, events and settings. Open any one to see what touches it.',
    actions: [exportBtn, Button({ label: 'Run a custom query', href: ctx.href('/health') })],
  });
  const tabsSlot = h('div', { class: 'data-tabs' });
  const bodySlot = h('div', { class: 'data-body fill' });
  const el = Page({ class: 'data' }, head, tabsSlot, bodySlot);

  let tabsSig = '';
  let tabsEl = null;
  let builtTab = '';
  let mainCard = null;
  let cardHead = null;
  let tableSlot = null;
  let footSlot = null;
  let detailEl = null;
  let filterInput = null;
  let segEl = null;
  let panelEl = null;
  let debounce = 0;
  let lastSel = '';
  let segSig = '';
  let tabFocus = false;
  let footSig = '';

  // ---- loading --------------------------------------------------------------------------------

  const askTool = (tool, a) => (ctx.hasTool(tool) ? ctx.ask(tool, a) : Promise.reject(new ToolNotRegisteredError(tool + ' is not registered', { tool })));

  const TOOL_FOR = { routes: 'endpoints', tables: 'tables', config: 'config' };
  const ROW_KEY = { routes: (r) => r.key, tables: (r) => r.name, config: (r) => r.key };
  const PARSE = { routes: D.parseEndpoints, tables: D.parseTables, config: D.parseConfigList };
  const BIG = 200; // the most rows one call returns

  /** The arguments that decide one page of a tab; equal signatures share an answer. */
  function listSig(tab) { return JSON.stringify([tab, textQ(), tab === 'routes' ? methodQ() : '', pageQ(), withinFor(tab)]); }

  function failState(err) { return err instanceof ToolNotRegisteredError ? 'na' : 'error'; }
  const repaint = (tab) => { if (destroyed) return; paintTabs(); if (tabNow() === tab) paintBody(); };

  /** One page of a server-paged list. A method filter on routes with text as well is applied here, over up to 200 rows. */
  async function loadList(tab) {
    const L = S.lists[tab];
    const sig = listSig(tab);
    if (L.sig === sig && L.status !== 'idle') return;
    Object.assign(L, { sig, status: 'loading', error: null });
    const myCtx = ctx;
    try {
      const tool = TOOL_FOR[tab];
      if (!ctx.hasTool(tool)) throw new ToolNotRegisteredError(tool + ' is not registered', { tool });
      const page = pageQ();
      const method = tab === 'routes' ? methodQ() : '';
      // the server filters by method (a real filter, not text in the name: g2 F05), by text and by folder, and pages
      const v = PARSE[tab](await ctx.ask(tool, D.pageArgs({ page, q: textQ(), within: withinFor(tab), method })));
      const value = { ...v, slice: v.paged ? D.serverSlice(v, v.rows.length) : D.pageSlice(v.rows, 1, Math.max(1, v.rows.length)), partial: v.truncated ? { loaded: v.rows.length, total: v.total } : null };
      if (!textQ() && !method) S.totals[tab] = v.total;
      if (L.sig !== sig || destroyed) return;
      for (const r of value.rows) S.cache[tab].set(ROW_KEY[tab](r), r);
      Object.assign(L, { status: 'ok', value });
    } catch (err) {
      if (destroyed || L.sig !== sig) return;
      if (isAbort(err)) { L.status = 'idle'; if (ctx !== myCtx) loadList(tab); return; }
      Object.assign(L, { status: failState(err), error: err });
    }
    repaint(tab);
  }

  /** Whole-list facts, once: the unfiltered totals for every tab's count, and the methods the routes use. */
  async function loadFacets() {
    if (S.facets.status !== 'idle') return;
    S.facets.status = 'loading';
    const one = async (tab, args, after) => {
      if (!ctx.hasTool(TOOL_FOR[tab])) return;
      try {
        const v = PARSE[tab](await ctx.ask(TOOL_FOR[tab], { ...args, ...(withinFor(tab) ? { within: withinFor(tab) } : {}) }));
        S.totals[tab] = v.total;
        if (after) after(v);
      } catch (err) { if (isAbort(err)) aborted = true; /* else the count stays unknown; the tab itself reports the failure */ }
    };
    let aborted = false;
    await Promise.all([
      one('routes', { limit: BIG }, (v) => { S.methods = D.methodsOf(v.rows); }),
      one('tables', { limit: 1 }),
      one('config', { limit: 1 }),
    ]);
    if (destroyed) return;
    S.facets.status = aborted ? 'idle' : 'ok'; // a navigation cancelled a call: the next update asks again
    if (aborted) { setTimeout(() => { if (!destroyed) loadFacets(); }, 0); return; }
    paintTabs();
    if (tabNow() === 'routes' && segEl && segSig !== S.methods.join(',')) { builtTab = ''; paintBody(); }
  }

  async function loadEvents() {
    const s = S.events;
    if (s.status !== 'idle') return;
    s.status = 'loading';
    const myCtx = ctx;
    try {
      if (!ctx.hasTool('events')) throw new ToolNotRegisteredError('events is not registered', { tool: 'events' });
      s.value = D.parseEvents(await ctx.ask('events', {}));
      s.status = 'ok';
      s.error = null;
    } catch (err) {
      if (destroyed) return;
      if (isAbort(err)) { s.status = 'idle'; if (ctx !== myCtx) loadEvents(); return; }
      s.status = failState(err);
      s.error = err;
    }
    repaint('events');
  }

  function loadAll() {
    loadFacets();
    loadEvents(); // small, and its count is on its tab
    const tab = tabNow();
    if (tab !== 'events') loadList(tab);
  }

  /** A selection the current page does not hold (a deep link, or a route named without its file): ask the server for it. */
  async function resolveSel() {
    const tab = tabNow();
    const key = selQ();
    if (!key || tab === 'events' || S.cache[tab].has(key) || S.resolving.has(tab + key)) return;
    if (tab === 'routes' && S.cache.routes.size && [...S.cache.routes.values()].some((r) => r.name === key)) return;
    if (tab === 'config') return; // a key is looked up by name (lookup)
    S.resolving.add(tab + key);
    const name = tab === 'routes' ? ((D.splitRouteKey(key) || {}).name || key) : key;
    try {
      const v = PARSE[tab](await askTool(TOOL_FOR[tab], { query: tab === 'routes' ? D.splitRoute(name).route : name, limit: BIG }));
      for (const r of v.rows) S.cache[tab].set(ROW_KEY[tab](r), r);
    } catch (err) {
      if (isAbort(err)) { S.resolving.delete(tab + key); return; }
    }
    S.resolved.add(tab + key);
    if (!destroyed && selQ() === key) paintBody();
  }

  /** Handlers and reached-table counts for the rows on screen (cached by route key). */
  async function enrich(rows) {
    if (!ctx.hasTool('graph')) return;
    const todo = rows.filter((r) => !S.asked.has(r.key));
    if (!todo.length) return;
    todo.forEach((r) => S.asked.add(r.key));
    const myCtx = ctx;
    const undo = () => todo.forEach((r) => S.asked.delete(r.key));
    try {
      const [hs, cs] = await Promise.allSettled([
        ctx.ask('graph', { query: D.handlersSql(todo), limit: 200 }),
        ctx.ask('graph', { query: D.routeTableCountsSql(todo), limit: 200 }),
      ]);
      if (destroyed) return;
      if ([hs, cs].some((r) => r.status === 'rejected' && isAbort(r.reason))) { undo(); if (ctx !== myCtx) enrich(rows); return; }
      if (hs.status === 'fulfilled' && !P.graphFailed(hs.value)) for (const [k, v] of D.parseHandlers(hs.value.text)) S.handlers.set(k, v);
      if (cs.status === 'fulfilled' && !P.graphFailed(cs.value)) for (const [k, v] of D.parseTableCounts(cs.value.text)) S.tableCounts.set(k, v);
      todo.forEach((r) => { if (!S.handlers.has(r.key)) S.handlers.set(r.key, null); if (!S.tableCounts.has(r.key)) S.tableCounts.set(r.key, null); });
    } catch (err) {
      if (!isAbort(err)) { todo.forEach((r) => { S.handlers.set(r.key, null); S.tableCounts.set(r.key, null); }); } else { undo(); return; }
    }
    if (!destroyed && tabNow() === 'routes') paintRows();
  }

  // ---- tabs -----------------------------------------------------------------------------------

  function counts() {
    return { routes: S.totals.routes, tables: S.totals.tables, events: S.events.status === 'ok' ? S.events.value.total : null, config: S.totals.config };
  }

  function paintTabs() {
    const c = counts();
    const sig = JSON.stringify(c);
    if (sig === tabsSig && tabsEl) { tabsEl.setSelected(tabNow()); return; }
    const had = tabsEl && tabsEl.contains(document.activeElement);
    const item = (id) => ({ id, label: D.TAB_LABELS[id], count: c[id] === undefined || c[id] === null ? undefined : number(c[id]), href: ctx.href('/data', { tab: id === 'routes' ? undefined : id }) });
    tabsEl = followFocus(Tabs({ items: D.TABS.map(item), selected: tabNow(), label: 'What to look at', idBase }));
    tabsSig = sig;
    mount(tabsSlot, tabsEl);
    if (had) tabsEl.querySelector('[aria-selected="true"]').focus();
  }

  // ---- body -----------------------------------------------------------------------------------

  function paintBody() {
    const tab = tabNow();
    paintTabs();
    const state = stateOf(tab);
    // a page change keeps the table on screen (the rows swap when the page arrives); a first load shows the skeleton
    const keep = state.status === 'loading' && builtTab === tab && mainCard && mainCard.isConnected && state.value;
    if (!keep && (state.status === 'idle' || state.status === 'loading')) { builtTab = ''; mount(bodySlot, DeferredSkeleton({ rows: 6, label: 'Loading ' + D.TAB_LABELS[tab].toLowerCase() })); return; }
    if (state.status === 'na') {
      builtTab = '';
      const what = { routes: 'the endpoints tool', tables: 'the tables tool', events: 'the events tool', config: 'the config tool' }[tab];
      mount(bodySlot, Card({ pad: true }, NotAvailable({ feature: D.TAB_LABELS[tab], enabledBy: `Turns on when the server registers ${what}.` })));
      return;
    }
    if (state.status === 'error') { builtTab = ''; mount(bodySlot, ErrorState({ error: state.error, onRetry: () => { if (tab === 'events') S.events = idle(); else S.lists[tab] = { ...idle(), sig: '' }; loadAll(); paintBody(); } })); return; }
    if (tab === 'routes' && selQ() && !S.cache.routes.has(selQ())) {
      // a link that names a route without its file ("POST /v1/x") selects the first route of that name
      const byName = [...S.cache.routes.values()].find((r) => r.name === selQ());
      if (byName) { ctx.setQuery({ sel: byName.key }, { replace: true }); return; }
    }
    resolveSel();
    if (builtTab !== tab || !mainCard || !mainCard.isConnected) buildTab(tab);
    syncControls();
    paintRows();
    paintDetail();
    exportBtn.disabled = !exportable();
    if (tabFocus) { tabFocus = false; }
  }

  /** The load state behind a tab: the events answer, or the page of a server-paged list. */
  function stateOf(tab) { return tab === 'events' ? S.events : S.lists[tab]; }

  function buildTab(tab) {
    builtTab = tab;
    filterInput = null; segEl = null;
    let controls;
    if (tab === 'routes') {
      const methods = S.methods;
      segSig = methods.join(',');
      filterInput = Input({ label: FILTER_LABEL.routes, placeholder: FILTER_LABEL.routes, icon: 'search', value: textQ(), class: 'data-filter', onInput: typed });
      segEl = Segmented({ label: 'Filter by method', selected: methodQ() || 'all', items: [{ id: 'all', label: 'All' }, ...methods.map((m) => ({ id: m, label: m }))], onSelect: (id) => ctx.setQuery({ method: id === 'all' ? null : id, page: null, sel: null }) });
      controls = [filterInput, segEl];
    } else if (tab === 'tables' || tab === 'events') {
      filterInput = Input({ label: FILTER_LABEL[tab], placeholder: FILTER_LABEL[tab], icon: 'search', value: textQ(), class: 'data-filter', onInput: typed });
      controls = [filterInput];
    } else {
      // the list filters as you type; Look up (or Enter) asks for one exact key, read and declared, even one no list row shows
      filterInput = Input({ label: 'Filter settings keys', placeholder: 'Filter keys, or look one up, for example DATABASE_URL', icon: 'search', value: textQ(), class: 'data-filter wide', onInput: typed, onEnter: (v) => lookup(v) });
      controls = [filterInput, Button({ label: 'Look up', onClick: () => lookup(filterInput.input.value) })];
    }
    const sub = withinFor(tab) ? 'Scope: ' + withinFor(tab) : withinQ() ? `Scope ${withinQ()} not applied: the ${TOOL_FOR[tab] || tab} tool cannot filter by folder.` : {
      routes: 'Routes the code registers, and the function the index says answers each one.',
      tables: 'Who reads and who writes each table, from the code that touches it.',
      events: 'Messages your services send and listen for.',
      config: 'Settings your code reads, and whether they are declared anywhere.',
    }[tab];
    cardHead = h('div', { class: 'card-h' }, h('div', { class: 'r ac g8 data-controls' }, ...controls), h('span', { class: 'sub sm data-sub ell', title: sub }, sub));
    tableSlot = h('div', { class: 'data-table f1' });
    footSlot = h('div', { class: 'data-foot' });
    panelEl = h('div', { class: 'c f1 data-panel', role: 'tabpanel', id: `${idBase}-panel-${tab}`, aria: { labelledby: `${idBase}-tab-${tab}` } }, cardHead, tableSlot, footSlot);
    mainCard = Card({ column: true, class: 'data-main f1' }, panelEl);
    detailEl = null;
    mount(bodySlot, mainCard);
  }

  /** Keep the controls in step with the URL (Back and Forward), without stealing focus while typing. */
  function syncControls() {
    if (filterInput && document.activeElement !== filterInput.input && filterInput.input.value !== textQ()) filterInput.input.value = textQ();
    if (segEl) segEl.setSelected(methodQ() || 'all');
  }

  function typed(value) {
    clearTimeout(debounce);
    debounce = setTimeout(() => ctx.setQuery({ q: value || null, page: null, sel: null }, { replace: true }), 200);
  }

  // ---- rows -----------------------------------------------------------------------------------

  /** The rows on screen: one server page, or (events) the filtered answer. */
  function currentList() {
    const tab = tabNow();
    if (tab === 'events') return D.filterRows(S.events.value.events, { q: textQ() }, (r) => `${r.name} ${r.broker}`);
    const L = S.lists[tab];
    return L.value ? L.value.rows : [];
  }

  function selectHref(key) { return ctx.href('/data', { ...q(), tab: tabNow() === 'routes' ? undefined : tabNow(), sel: key }); }

  /** When the rows on screen are a part of the matches no page can reach: { loaded, total, noun }. */
  function truncInfo(tab) {
    const L = tab === 'events' ? null : S.lists[tab];
    const cut = L && L.value && L.value.partial;
    return cut ? { ...cut, noun: { routes: 'routes', tables: 'tables', config: 'keys' }[tab] } : null;
  }

  function paintRows() {
    if (!tableSlot) return;
    const tab = tabNow();
    const filtering = !!(textQ() || (tab === 'routes' && methodQ()));
    let list; let ps;
    if (tab === 'events') { list = currentList(); ps = D.pageSlice(list, pageQ()); list = ps.rows; } else { list = currentList(); ps = S.lists[tab].value.slice; }
    const cut = truncInfo(tab);
    const banner = cut ? Banner({ tone: 'warn', class: 'data-note' }, h('b', null, 'Only part of the matches is shown. '),
      `The server matched ${number(cut.total)} ${cut.noun} and returned ${number(cut.loaded)}; the method filter looks only at those. Narrow the text to see the rest.`) : null;
    if (!list.length) {
      const noun = { routes: 'web routes', tables: 'database tables', events: 'events', config: 'settings keys' }[tab];
      mount(tableSlot, h('div', { class: 'c' }, banner ? h('div', { class: 'pad-s' }, banner) : null, h('div', { class: 'pad' }, EmptyState({
        icon: 'search', title: filtering ? 'Nothing matches that filter' : 'No ' + noun + ' found',
        text: filtering ? D.noMatchText(tab, { text: textQ(), method: tab === 'routes' ? methodQ() : '', within: withinFor(tab) }) : { routes: 'The index found no route registered by a supported framework.', tables: 'The index found no table that code reads or writes.', events: 'The index found no event that code sends or listens for.', config: 'The index found no setting that code reads or a settings file declares.' }[tab],
        action: filtering ? { label: 'Clear filter', onClick: () => ctx.setQuery({ q: null, method: null, page: null, sel: null }) } : undefined,
      }))));
    } else {
      const table = tab === 'config' ? configTable(list) : buildTable(tab, list);
      mount(tableSlot, banner ? h('div', { class: 'c' }, h('div', { class: 'pad-s' }, banner), table) : table);
      if (tab === 'routes') enrich(list);
    }
    // the pager is rebuilt only when what it says changes: a repaint for handlers arriving must not swap the buttons under a click
    const fsig = JSON.stringify([tab, ps.page, ps.pages, ps.from, ps.to, ps.total, (S.lists[tab] && S.lists[tab].value && S.lists[tab].value.notes) || []]);
    if (fsig !== footSig || !footSlot.firstChild) { footSig = fsig; mount(footSlot, foot(ps, tab)); }
  }

  function buildTable(tab, rows) {
    const common = { rowKey: (r) => r.key || r.name, selectedKey: selQ() || undefined, class: 'data-tbl', onRowActivate: (r) => ctx.setQuery({ sel: r.key || r.name }) };
    if (tab === 'routes') {
      return Table({
        ...common, caption: 'Web routes', rows,
        columns: [
          { key: 'route', label: 'Route', nowrap: true, render: (r) => h('span', { class: 'r ac g8' }, r.method ? Chip({ label: r.method, tone: METHOD_TONE[r.method] || 'default' }) : Chip({ label: '?' }), h('a', { class: 'lnk mono', href: selectHref(r.key), title: r.name + ' declared at ' + r.path + ':' + r.line }, r.route)) },
          { key: 'by', label: 'Answered by', render: (r) => answeredBy(r) },
          ...(selQ() ? [] : [{ key: 'declared', label: 'Declared in', render: (r) => h('a', { class: 'mono mut nw lnk-mut', href: P.folderHref(r.path), title: r.path + ':' + r.line }, short(r.path) + ':' + r.line) }]),
          { key: 'tables', label: 'Reaches tables', render: (r) => tablesCell(r) },
          { key: 'sure', label: 'How sure', render: (r) => sureCell(r) },
        ],
      });
    }
    if (tab === 'tables') {
      return Table({
        ...common, caption: 'Database tables', rows,
        columns: [
          { key: 'name', label: 'Table', nowrap: true, render: (r) => h('span', { class: 'r ac g8' }, KindBadge('table', r.name), h('a', { class: 'lnk mono', href: selectHref(r.name) }, r.name)) },
          // one unit in both columns and in the detail: statements that write or read the table (g2 F16)
          { key: 'writes', label: 'Writes', align: 'right', render: (r) => h('span', { class: 'ink2 tnum', title: r.writes === null ? undefined : `${plural(r.writes, 'statement')} write this table` }, r.writes === null ? '–' : number(r.writes)) },
          { key: 'reads', label: 'Reads', align: 'right', render: (r) => h('span', { class: 'ink2 tnum', title: r.reads === null ? undefined : `${plural(r.reads, 'statement')} read this table` }, r.reads === null ? '–' : number(r.reads)) },
          { key: 'declared', label: 'Declared', render: (r) => (r.declared === null ? h('span', { class: 'mut' }, '–') : r.declared ? Chip({ label: 'In this repository', tone: 'ok' }) : Chip({ label: 'Declared elsewhere', tone: 'warn' })) },
        ],
      });
    }
    return Table({
      ...common, caption: 'Events', rows,
      columns: [
        { key: 'name', label: 'Event', nowrap: true, render: (r) => h('span', { class: 'r ac g8' }, KindBadge('event', r.name), h('a', { class: 'lnk mono', href: selectHref(r.name) }, r.name)) },
        { key: 'senders', label: 'Sent by', render: (r) => actors(r.senders, 'Nothing sends it') },
        { key: 'listeners', label: 'Listened to by', render: (r) => actors(r.listeners, 'Nothing listens') },
        { key: 'sure', label: 'How sure', render: (r) => (r.grade ? ConfidenceBadge({ grade: r.grade, title: 'The weakest of the links the index found for this event.' }) : h('span', { class: 'mut' }, '–')) },
      ],
    });
  }

  function answeredBy(r) {
    const hnd = S.handlers.get(r.key);
    if (hnd) return h('a', { class: 'lnk mono sm', href: P.symbolHref(hnd.name, { path: hnd.path, line: hnd.line }), title: hnd.path + ':' + hnd.line }, ...dotted(hnd.name));
    if (hnd === undefined && ctx.hasTool('graph')) return h('span', { class: 'sub' }, '…');
    return h('span', { class: 'sub', title: r.why }, r.noHandler ? 'No handler recorded' : r.handlerName ? r.handlerName : '–');
  }
  function tablesCell(r) {
    const n = S.tableCounts.get(r.key);
    if (n === undefined && ctx.hasTool('graph')) return h('span', { class: 'sub' }, '…');
    if (n === null || n === undefined) return h('span', { class: 'mut' }, 'Unknown');
    return h('span', { class: 'ink2' }, n === 0 ? 'None' : plural(n, 'table'));
  }
  function sureCell(r) {
    const hnd = S.handlers.get(r.key);
    if (hnd) return ConfidenceBadge({ grade: hnd.grade, title: 'How sure the index is that this function answers the route.' });
    return h('span', { class: 'mut' }, '–');
  }
  function actors(list, none) {
    if (!list.length) return h('span', { class: 'sub' }, none);
    return h('span', { class: 'c g4' }, ...list.map((a) => h('span', { class: 'r ac g8' }, h('a', { class: 'lnk mono sm', href: P.symbolHref(a.name, { path: a.path, line: a.line }), title: a.path + ':' + a.line }, a.name), h('span', { class: 'mono mut sm', title: a.path }, a.path.split('/').pop()))));
  }

  function foot(ps, tab) {
    const prev = Button({ label: 'Previous', size: 'sm', disabled: ps.page <= 1, onClick: () => ctx.setQuery({ page: ps.page - 1 <= 1 ? null : ps.page - 1, sel: null }) });
    const next = Button({ label: 'Next', size: 'sm', disabled: ps.page >= ps.pages, onClick: () => ctx.setQuery({ page: ps.page + 1, sel: null }) });
    const L = tab === 'events' ? null : S.lists[tab];
    const notes = L && L.value ? L.value.notes : [];
    // the tool's own advice on an empty match is for an agent ("call endpoints without them"); the empty state says it plainly
    const shown = notes.filter((n) => !/^No endpoint matches|repeated listing/.test(n));
    const extra = tab === 'routes' && shown.length ? ' ' + shown[0] : '';
    return h('div', { class: 'card-foot' }, h('span', { class: 'sub sm' }, D.showingText(ps) + '.' + extra + (ps.pages > 1 ? ' Long lists are paged.' : '')), h('div', { class: 'r ac g8' }, prev, next));
  }

  // ---- settings keys --------------------------------------------------------------------------

  function configTable(list) {
    return Table({
      caption: 'Settings keys', rows: list, rowKey: (r) => r.key, selectedKey: selQ() || undefined, class: 'data-tbl', onRowActivate: (r) => ctx.setQuery({ sel: r.key }),
      columns: [
        { key: 'key', label: 'Key', nowrap: true, render: (r) => h('a', { class: 'lnk mono', href: selectHref(r.key) }, r.key) },
        { key: 'declared', label: 'Declared in', render: (r) => (r.declared ? h('a', { class: 'mono sm lnk-mut', href: P.folderHref(r.declared.path), title: r.declared.path + ':' + r.declared.line }, short(r.declared.path) + ':' + r.declared.line) : h('span', { class: 'sub' }, 'Not declared')) },
        { key: 'read', label: 'Read in', render: (r) => h('span', { class: 'ink2' }, readWord(r)) },
        { key: 'status', label: 'Status', render: (r) => { const st = D.configStatus(r.status); return Chip({ label: st.word, tone: st.tone, title: D.configMeaning(r.status) }); } },
      ],
    });
  }

  function readWord(r) {
    if (r.byTool) return 'By GraphLume';
    return r.readers === null ? '–' : r.readers === 0 ? 'Nowhere' : plural(r.readers, 'place');
  }

  /** A key from the list or from a look-up. */
  function configRow(key) { return S.looked.find((x) => x.key === key) || S.cache.config.get(key) || null; }

  async function lookup(raw, { quiet } = {}) {
    const key = String(raw || '').trim();
    if (!key) return;
    if (S.looked.some((k) => k.key === key)) { if (!quiet) ctx.setQuery({ sel: key }); return; }
    if (S.lookup.busy && S.lookup.key === key) return;
    if (!ctx.hasTool('config')) { ctx.toast('Looking up a setting needs the config tool, which this server does not offer.', { tone: 'warn' }); return; }
    S.lookup = { key, busy: true };
    const myCtx = ctx;
    try {
      const a = await ctx.ask('config', { key });
      if (destroyed) return;
      const parsed = D.parseConfigKey(a, key);
      S.lookup = { key: '', busy: false };
      S.looked.unshift({ ...parsed, key });
      if (!quiet && selQ() !== key) ctx.setQuery({ sel: key });
      else paintBody();
      ctx.announce(`${key}: ${D.configStatus(parsed.status).word}`);
    } catch (err) {
      if (destroyed) return;
      S.lookup = { key: '', busy: false };
      if (isAbort(err)) { if (ctx !== myCtx) lookup(raw, { quiet }); return; }
      ctx.toast(err instanceof ToolNotRegisteredError ? 'The config tool is not available on this server.' : 'Could not look that key up. Try again.', { tone: 'warn' });
    }
  }

  // ---- detail ("what touches it") -------------------------------------------------------------

  function section(label, ...kids) { return h('div', { class: 'c g8 detail-sec' }, h('h3', { class: 'lbl' }, label), ...kids); }

  function refRow(r) {
    return h('div', { class: 'detail-ref' },
      h('a', { class: 'lnk mono sm', href: P.symbolHref(r.name, { path: r.path, line: r.line }), title: r.path + ':' + r.line }, r.name),
      h('span', { class: 'mono mut sm', title: r.path + ':' + r.line }, short(r.path) + (r.line ? ':' + r.line : '')),
      r.grade ? ConfidenceBadge({ grade: r.grade }) : null);
  }

  function refList(rows, none) { return rows.length ? h('div', { class: 'c detail-list' }, ...rows.map(refRow)) : h('p', { class: 'sub sm' }, none); }

  function detailShell(title, lead, ...secs) {
    return Card({ column: true, label: 'Detail: ' + title, class: 'data-detail' },
      h('div', { class: 'card-h' }, h('div', { class: 'r ac g8 detail-title' }, lead, h('h2', { class: 'h2 mono ell', title }, title)),
        Button({ label: 'Close detail', icon: 'close', iconOnly: true, size: 'sm', variant: 'ghost', onClick: () => ctx.setQuery({ sel: null }) })),
      h('div', { class: 'c g16 detail-body' }, ...secs));
  }

  function partState(part, render, label) {
    const p = S.detail.parts[part];
    if (!p || p.status === 'loading') return DeferredSkeleton({ rows: 2, label: 'Loading ' + label });
    if (p.status === 'na') return h('p', { class: 'sub sm' }, p.message || 'Not available on this server.');
    if (p.status === 'error') return h('p', { class: 'sub sm' }, 'Could not load this. Select it again to retry.');
    return render(p.value);
  }

  function setPart(key, part, status, value, message) {
    if (S.detail.key !== key || destroyed) return;
    S.detail.parts[part] = { status, value, message };
    paintDetail(true);
  }

  async function part(key, name, fn) {
    S.detail.parts[name] = { status: 'loading' };
    const myCtx = ctx;
    try {
      const v = await fn();
      setPart(key, name, 'ok', v);
    } catch (err) {
      if (isAbort(err)) { if (ctx !== myCtx && S.detail.key === key) part(key, name, fn); return; }
      if (err instanceof ToolNotRegisteredError) setPart(key, name, 'na', null, 'Turns on when the server registers the ' + (err.tool || 'needed') + ' tool.');
      else setPart(key, name, 'error', null);
    }
  }

  function startDetail() {
    const key = selQ();
    const tab = tabNow();
    if (!key) { S.detail = { key: '', tab, gen: S.detail.gen + 1, parts: {} }; return; }
    if (S.detail.key === key && S.detail.tab === tab) return;
    S.detail = { key, tab, gen: S.detail.gen + 1, parts: {} };
    if (tab === 'routes') {
      const r = S.cache.routes.get(key);
      if (!r) { S.detail.key = ''; return; }
      part(key, 'handler', async () => {
        const known = S.handlers.get(key);
        if (known) return known;
        if (!ctx.hasTool('graph')) throw new ToolNotRegisteredError('graph', { tool: 'graph' });
        const a = await ctx.ask('graph', { query: D.handlersSql([r]), limit: 10 });
        const m = D.parseHandlers(a.text);
        return m.get(key) || null;
      }).then(() => {
        const hnd = S.detail.parts.handler && S.detail.parts.handler.value;
        if (S.detail.key !== key) return;
        if (hnd) {
          part(key, 'tables', async () => {
            const a = await ctx.ask('graph', { query: P.reachedTablesSql(hnd.path, hnd.line), limit: 200 });
            if (P.graphFailed(a)) throw new Error('graph failed');
            return P.parseReachedTables(a.text);
          });
          part(key, 'tests', async () => P.parseTests(await askTool('tests', { symbol: hnd.name, path: hnd.path, line: hnd.line, limit: 5 })));
        } else {
          S.detail.parts.tables = { status: 'ok', value: { tables: [] } };
          S.detail.parts.tests = { status: 'ok', value: null };
          paintDetail(true);
        }
      });
      part(key, 'consumers', async () => {
        if (!ctx.hasTool('graph')) throw new ToolNotRegisteredError('graph', { tool: 'graph' });
        const a = await ctx.ask('graph', { query: D.routeConsumersSql(r), limit: 100 });
        if (P.graphFailed(a)) throw new Error('graph failed');
        return D.parseConsumers(a.text);
      });
    } else if (tab === 'tables') {
      part(key, 'refs', async () => D.parseReferences(await askTool('references', { name: key, limit: 25 })));
      part(key, 'decl', async () => D.firstDefinition(await askTool('symbol', { name: key })));
    } else if (tab === 'config') {
      part(key, 'refs', async () => D.parseReferences(await askTool('references', { name: key, limit: 25 })));
    }
  }

  async function moreRefs(key) {
    const p = S.detail.parts.refs;
    if (!p || p.status !== 'ok' || p.more) return;
    p.more = true;
    paintDetail(true);
    const have = p.value.writers.length + p.value.readers.length + p.value.others.length;
    try {
      const next = D.parseReferences(await askTool('references', { name: key, limit: 25, offset: have }));
      if (S.detail.key !== key) return;
      p.value = { ...next, writers: p.value.writers.concat(next.writers), readers: p.value.readers.concat(next.readers), others: p.value.others.concat(next.others) };
    } catch (err) {
      if (!isAbort(err)) ctx.toast('Could not load more. Try again.', { tone: 'warn' });
    }
    p.more = false;
    paintDetail(true);
  }

  function refsSections(key) {
    return partState('refs', (v) => {
      const shown = v.writers.length + v.readers.length + v.others.length;
      const left = v.page.total - shown;
      return h('div', { class: 'c g16' },
        section('Written by', refList(v.writers, left > 0 ? 'None among the places listed so far. Show more to read on.' : 'No code writes it that the index found.')),
        section('Read by', refList(v.readers, left > 0 ? 'None among the places listed so far. Show more to read on.' : 'No code reads it that the index found.')),
        v.others.length ? section('Also referenced by', refList(v.others, '')) : null,
        h('div', { class: 'r ac jb' }, h('span', { class: 'sub sm' }, `Showing ${number(shown)} of ${number(v.page.total)} places.`),
          left > 0 ? Button({ label: `Show ${Math.min(25, left)} more`, size: 'sm', disabled: !!S.detail.parts.refs.more, onClick: () => moreRefs(key) }) : null),
        v.rel && v.rel.level && v.rel.level !== 'good' && v.rel.lead ? Banner({ tone: 'warn' }, h('b', null, 'What we couldn’t see. '), v.rel.lead) : null);
    }, 'what touches it');
  }

  function paintDetail(keepFocus) {
    const key = selQ();
    if (!key || !mainCard) {
      if (detailEl) { detailEl.remove(); detailEl = null; }
      bodySlot.classList.remove('has-detail');
      S.detail = { key: '', tab: tabNow(), gen: S.detail.gen, parts: {} };
      return;
    }
    startDetail();
    const tab = tabNow();
    let node;
    if (tab === 'routes') node = routeDetail(key);
    else if (tab === 'tables') node = tableDetail(key);
    else if (tab === 'events') node = eventDetail(key);
    else node = configDetail(key);
    const had = detailEl && detailEl.contains(document.activeElement);
    const hadId = had ? document.activeElement.getAttribute('aria-label') || document.activeElement.textContent : '';
    if (detailEl) detailEl.replaceWith(node); else bodySlot.append(node);
    detailEl = node;
    bodySlot.classList.add('has-detail');
    if (had && keepFocus) { const again = [...node.querySelectorAll('button, a')].find((b) => (b.getAttribute('aria-label') || b.textContent) === hadId); if (again) again.focus(); }
  }

  function routeDetail(key) {
    const r = S.cache.routes.get(key);
    if (!r) return detailShell(key, KindBadge('endpoint', key), S.resolved.has('routes' + key) ? h('p', { class: 'sub sm' }, 'This route is not in the index any more.') : DeferredSkeleton({ rows: 2, label: 'Finding the route' }));
    return detailShell(r.route, r.method ? Chip({ label: r.method, tone: METHOD_TONE[r.method] || 'default' }) : null,
      section('Declared in', h('a', { class: 'lnk mono sm', href: P.folderHref(r.path) }, r.path + ':' + r.line)),
      section('Answered by', partState('handler', (v) => (v
        ? h('div', { class: 'c g8' }, refRow({ ...v, grade: v.grade }))
        : h('p', { class: 'sub sm' }, r.noHandler ? 'No handler is recorded: the route is real, but the framework’s syntax did not name the function.' : 'The index has no function recorded for this route.')), 'the handler')),
      section('Reaches tables', partState('tables', (v) => (v.tables.length
        ? h('div', { class: 'c detail-list' }, ...v.tables.map((t) => h('div', { class: 'detail-ref' }, NameLink({ kind: 'table', name: t.name, href: P.tableHref(t.name) }), Chip({ label: t.access, tone: t.access === 'Writes' ? 'warn' : 'default' }), ConfidenceBadge({ grade: t.grade }))))
        : h('p', { class: 'sub sm' }, 'No table within four hops of the recorded calls.')), 'tables')),
      section('Tests that cover its handler', partState('tests', (v) => (v && v.rows.length
        ? h('div', { class: 'c detail-list' }, ...v.rows.map((t) => h('div', { class: 'detail-ref' }, NameLink({ kind: 'test', name: t.name, path: t.path, href: P.symbolHref(t.name, { path: t.path }) }), ConfidenceBadge({ grade: t.grade }))),
          h('span', { class: 'sub sm' }, `Showing ${number(v.rows.length)} of ${number(v.page.total)}.`))
        : h('p', { class: 'sub sm' }, v ? 'No test covers the handler that the index found.' : 'No handler, so no tests to look for.')), 'tests')),
      section('Called from other services', partState('consumers', (v) => refList(v, 'No other service calls it that the index found.'), 'callers')));
  }

  function tableSentence(r) {
    const parts = [];
    if (r.writes !== null) parts.push(`${plural(r.writes, 'statement')} ${r.writes === 1 ? 'writes' : 'write'} it`);
    if (r.reads !== null) parts.push(`${plural(r.reads, 'statement')} ${r.reads === 1 ? 'reads' : 'read'} it`);
    const head = parts.length ? parts.join(' and ') + '. ' : '';
    return head + (r.declared ? 'Declared in this repository. ' : '') + 'The places below are where code names the table, a page at a time.';
  }

  function tableDetail(key) {
    const rowT = S.cache.tables.get(key);
    if (!rowT && !S.resolved.has('tables' + key)) return detailShell(key, KindBadge('table', key), DeferredSkeleton({ rows: 2, label: 'Finding the table' }));
    const decl = S.detail.parts.decl;
    return detailShell(key, KindBadge('table', key),
      rowT ? h('p', { class: 'sub sm' }, tableSentence(rowT)) : h('p', { class: 'sub sm' }, 'This table is not in the index any more.'),
      section('Declared in', decl && decl.status === 'ok' && decl.value ? h('a', { class: 'lnk mono sm', href: P.folderHref(decl.value.path) }, decl.value.path + ':' + decl.value.line) : decl && decl.status === 'loading' ? DeferredSkeleton({ rows: 1, label: 'Loading' }) : h('p', { class: 'sub sm' }, 'No declaration found in this repository.')),
      refsSections(key));
  }

  function eventDetail(key) {
    const ev = S.events.value && S.events.value.events.find((x) => x.name === key);
    if (!ev) return detailShell(key, KindBadge('event', key), h('p', { class: 'sub sm' }, 'This event is not in the index any more.'));
    const row = (a) => h('div', { class: 'detail-ref' }, h('a', { class: 'lnk mono sm', href: P.symbolHref(a.name, { path: a.path, line: a.line }), title: a.path + ':' + a.line }, a.name), h('span', { class: 'mono mut sm', title: a.at }, a.at ? short(a.at) : short(a.path)), ConfidenceBadge({ grade: a.grade }));
    return detailShell(key, KindBadge('event', key),
      ev.broker ? h('p', { class: 'sub sm' }, 'Broker: ' + ev.broker + '.') : null,
      section('Sent by', ev.senders.length ? h('div', { class: 'c detail-list' }, ...ev.senders.map(row)) : h('p', { class: 'sub sm' }, 'Nothing sends it that the index found.')),
      section('Listened to by', ev.listeners.length ? h('div', { class: 'c detail-list' }, ...ev.listeners.map(row)) : h('p', { class: 'sub sm' }, 'Nothing listens for it that the index found.')));
  }

  function configDetail(key) {
    const k = configRow(key);
    if (!k) return detailShell(key, null, DeferredSkeleton({ rows: 2, label: 'Looking up the key' }));
    const st = D.configStatus(k.status);
    return detailShell(k.key, Chip({ label: st.word, tone: st.tone }),
      h('p', { class: 'sub sm' }, D.configMeaning(k.status)),
      section('Declared in', k.declared ? h('a', { class: 'lnk mono sm', href: P.folderHref(k.declared.path) }, k.declared.path + ':' + k.declared.line) : h('p', { class: 'sub sm' }, 'Not declared in any settings file the index reads.')),
      section('Read by', k.byTool ? h('p', { class: 'sub sm' }, 'GraphLume reads it, not your code.')
        : k.found && k.status !== 'undeclared' ? refsSections(key)
          : k.readAt ? h('div', { class: 'c g8' }, h('a', { class: 'lnk mono sm', href: P.folderHref(k.readAt.path) }, k.readAt.path + ':' + k.readAt.line), k.readers > 1 ? h('p', { class: 'sub sm' }, `and ${plural(k.readers - 1, 'other place')}.`) : null)
            : h('p', { class: 'sub sm' }, k.readers === null ? 'The index does not say.' : `${plural(k.readers, 'place')} read it. The index cannot name them for a key no file declares.`)),
      k.notes.length ? h('div', { class: 'c g8' }, ...k.notes.map((n) => h('p', { class: 'sub sm' }, n))) : null);
  }

  // ---- export ---------------------------------------------------------------------------------

  function exportable() {
    const st = stateOf(tabNow());
    return st.status === 'ok' && !!st.value;
  }

  /**
   * Every row that matches the filter, not only this page, read from the server a page at a time (several at once) with
   * progress, until the list ends or the person cancels. A list of tens of thousands of keys takes a while: the button says
   * how far it is and stops it (g2 F06).
   */
  async function allRows(tab, signal, onProgress) {
    if (tab === 'events') return { rows: currentList(), total: null };
    const tool = TOOL_FOR[tab];
    const method = tab === 'routes' ? methodQ() : '';
    const base = D.pageArgs({ q: textQ(), within: withinFor(tab), method, size: BIG });
    const got = await D.readAllPages(async (offset) => PARSE[tab](await ctx.ask(tool, { ...base, offset }, { signal })), { signal, onProgress, concurrency: 4 });
    return { rows: got.rows, total: got.total };
  }

  let exporting = null; // { controller } while an export reads its pages
  function exportLabel(text) { exportBtn.textContent = text; }
  async function exportCsv() {
    if (exporting) { exporting.controller.abort(); return; } // the button reads "Cancel export" while it runs
    const tab = tabNow();
    if (!exportable()) { ctx.toast('There is nothing to export on this tab yet.'); return; }
    const controller = new AbortController();
    exporting = { controller };
    exportLabel('Cancel export');
    let lastSaid = 0;
    const onProgress = (done, total) => {
      exportLabel(`Cancel export (${number(done)} of ${number(total)})`);
      if (done - lastSaid >= 5000 || done === total) { lastSaid = done; ctx.announce(`Export: read ${number(done)} of ${number(total)} rows.`); }
    };
    let got;
    try { got = await allRows(tab, controller.signal, onProgress); } catch (err) {
      if (isAbort(err)) { if (!destroyed) ctx.toast('Export cancelled. Nothing was saved.'); } else ctx.toast('Could not read the whole list. Try again.', { tone: 'warn' });
      return;
    } finally {
      exporting = null;
      if (!destroyed) exportLabel('Export CSV');
    }
    if (destroyed) return;
    const list = got.rows;
    let header; let rows;
    if (tab === 'routes') {
      header = ['Method', 'Route', 'Declared in', 'Answered by', 'Reaches tables', 'How sure'];
      rows = list.map((r) => { const hd = S.handlers.get(r.key); const n = S.tableCounts.get(r.key); return [r.method, r.route, r.path + ':' + r.line, hd ? hd.name : r.why, n === null || n === undefined ? '' : n, hd ? hd.grade : '']; });
    } else if (tab === 'tables') {
      header = ['Table', 'Writes', 'Reads', 'Declared in this repository'];
      rows = list.map((r) => [r.name, r.writes === null ? '' : r.writes, r.reads === null ? '' : r.reads, r.declared === null ? '' : r.declared ? 'yes' : 'no']);
    } else if (tab === 'events') {
      header = ['Event', 'Broker', 'Sent by', 'Listened to by', 'How sure'];
      rows = list.map((r) => [r.name, r.broker, r.senders.map((a) => a.name).join('; '), r.listeners.map((a) => a.name).join('; '), r.grade]);
    } else {
      header = ['Key', 'Declared in', 'Read in', 'Status'];
      rows = list.map((r) => [r.key, r.declared ? r.declared.path + ':' + r.declared.line : '', r.byTool ? 'GraphLume' : r.readers === null ? '' : r.readers, D.configStatus(r.status).word]);
    }
    const blob = new Blob([D.toCsv(header, rows)], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = h('a', { href: url, download: `studio-${tab}.csv`, hidden: true });
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    ctx.toast(`Saved ${plural(rows.length, 'row')} to studio-${tab}.csv.`, { tone: 'ok' });
  }

  function short(p) {
    const parts = String(p || '').split('/');
    return parts.length > 3 ? '…/' + parts.slice(-3).join('/') : String(p || '');
  }

  // ---- lifecycle ------------------------------------------------------------------------------

  paintBody();
  loadAll();
  if (tabNow() === 'config' && selQ()) lookup(selQ(), { quiet: true });

  return {
    el,
    destroy() { destroyed = true; clearTimeout(debounce); },
    update(next) {
      const prevTab = tabNow();
      const prevSel = selQ();
      ctx = next;
      loadAll();
      if (tabNow() !== prevTab) { builtTab = ''; S.detail = { key: '', tab: '', gen: S.detail.gen + 1, parts: {} }; }
      paintBody();
      // the one-key answer carries the tool's own notes on that key, so a selected key is asked for once
      if (tabNow() === 'config' && selQ() && !S.looked.some((k) => k.key === selQ())) lookup(selQ(), { quiet: true });
      if (prevSel && !selQ()) {
        lastSel = prevSel;
        const row = [...el.querySelectorAll('tbody tr')].find((tr) => tr.getAttribute('data-key') === prevSel);
        const link = row && row.querySelector('a');
        if (link && document.activeElement === document.body) link.focus();
      }
    },
  };
}
