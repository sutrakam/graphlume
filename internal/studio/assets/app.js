// Studio boot: capability probe, route table, shell (Rail + TopBar + <main id="main">), palette, keyboard.
import './pagekey.js'; // first: it adds the page key to every request
import { h, mount } from './core/h.js';
import { router } from './core/router.js';
import { ask, newRouteScope, capabilities, hasTool, writesEnabled, isAbort } from './core/api.js';
import { announce, focusHeading } from './core/a11y.js';
import { getShell, updateShell, subscribeShell } from './core/shell.js';
import { parseSearch, groupResults } from './core/search.js';
import { parseHash } from './core/router.js';
import { Rail, NAV, getRailCollapsed, setRailCollapsed } from './components/rail.js';
import { RailSlim } from './components/rail-slim.js';
import { TopBar } from './components/topbar.js';
import { Palette } from './screens/palette-data/index.js';
import { openScopePicker, toggleInbox } from './screens/navigation/overlays.js';
import { carryScope, scopeSig, SCOPED_ROUTES } from './screens/navigation/scope.js';
import { ScopeStrip } from './screens/navigation/scope-strip.js'; // installs the scope picker (⌘O, the Rail's scope button) and the inbox (the bell) for every screen
import { loadShellFacts } from './screens/overview/shellfacts.js';
import { NotBuilt } from './components/empty-state.js';
import { ErrorState } from './components/error-state.js';
import { SkeletonLines } from './components/skeleton.js';
import { toast } from './components/toast.js';

const SUFFIX = 'GraphLume Studio';

/**
 * Route table. `nav` is the Rail item to highlight; `trail` is the default breadcrumb (labels resolve to
 * the Rail's own links); `load` imports the screen lazily. Optional params end in `?`.
 * A screen module is `export default async function (ctx) -> Node | { el, update?, destroy?, title? }` (see components/API.md).
 */
export const ROUTES = [
  { name: 'overview', path: '/', title: 'Overview', nav: 'home', trail: ['Overview'], load: () => import('./screens/overview/index.js') },
  { name: 'graph', path: '/graph', title: 'Graph', nav: 'graph', load: () => import('./screens/graph/index.js') },
  { name: 'folders', path: '/folders', title: 'Folders & modules', nav: 'structure', load: () => import('./screens/folders/index.js') },
  { name: 'symbol', path: '/symbol/:name', title: 'Symbol', nav: 'graph', trail: (p) => ['Overview', 'Graph', p.name], scope: 'Callers: this folder. Tests, tables, owners and reach: whole project (their tools cannot filter by folder).', load: () => import('./screens/symbol/index.js') },
  { name: 'data', path: '/data', title: 'Routes & data', nav: 'inventory', load: () => import('./screens/data/index.js') },
  { name: 'tour', path: '/tour/:id?/:n?', title: 'Guided tour', nav: 'tour', scope: 'Whole project: the tour tool cannot filter by folder.', load: () => import('./screens/tour/index.js') },
  { name: 'health', path: '/health', title: 'Health', nav: 'health', scope: 'Hot files and unused code: this folder. Trust checks and queries: whole project (their tools cannot filter by folder).', load: () => import('./screens/health/index.js') },
  { name: 'pack', path: '/pack', title: 'Context packs', nav: 'pack', scope: 'Whole project: the context tool cannot filter by folder.', load: () => import('./screens/pack/index.js') },
  { name: 'refactor', path: '/refactor/:kind?', title: 'Refactor', nav: 'refactor', scope: 'Whole project: the rename, plan and patch tools cannot filter by folder.', load: () => import('./screens/refactor/index.js') },
  { name: 'prs', path: '/prs/:id?', title: 'Pull requests', nav: 'review', scope: 'Every changed file: the changes and policy tools cannot filter by folder.', load: () => import('./screens/prs/index.js') },
  { name: 'rules', path: '/rules/:id?', title: 'Rules', nav: 'policy', scope: 'Whole project: the policy and arch tools cannot filter by folder.', load: () => import('./screens/rules/index.js') },
  { name: 'services', path: '/services', title: 'Services', nav: 'estate', scope: 'Routes: this folder. Links between services: whole estate (the estate tool cannot filter by folder).', load: () => import('./screens/services/index.js') },
  { name: 'deps', path: '/deps/:tab?', title: 'Dependencies', nav: 'supply', scope: 'Whole project: the dependency tools cannot filter by folder.', load: () => import('./screens/deps/index.js') },
  { name: 'people', path: '/people', title: 'People & tests', nav: 'ownership', scope: 'Every list is for this folder; tests and owners follow its functions.', load: () => import('./screens/people/index.js') },
  { name: 'agents', path: '/agents', title: 'Agent activity', nav: 'agents', scope: 'Every call: the stats tool does not split calls by folder.', load: () => import('./screens/agents/index.js') },
  { name: 'admin', path: '/admin/:tab?', title: 'Admin', nav: 'settings', trail: ['Overview', 'Admin'], load: () => import('./screens/admin/index.js') },
  { name: 'setup', path: '/setup/:step?', title: 'First-run setup', nav: null, load: () => import('./screens/setup/index.js') },
  { name: 'settings', path: '/settings/:tab?', title: 'Settings & admin', nav: 'settings', load: () => import('./screens/settings/index.js') },
  { name: 'help', path: '/help', title: 'Help & accessibility', nav: null, load: () => import('./screens/help/index.js') },
  { name: 'gallery', path: '/_gallery', title: 'Component gallery', nav: null, trail: ['Overview', 'Component gallery'], load: () => import('./screens/_gallery/index.js') },
];

const NOT_FOUND = { name: 'not-found', path: '/*rest', title: 'Page not found', nav: null, load: null };

const NAV_HREF = {};
NAV.forEach((g) => g.items.forEach((it) => { NAV_HREF[it.label] = it.href; }));
NAV_HREF['Help & accessibility'] = '#/help';

function resolveTrail(route, params, shellTrail) {
  const raw = shellTrail || (typeof route.trail === 'function' ? route.trail(params) : route.trail) || (route.name === 'overview' ? ['Overview'] : ['Overview', route.title]);
  return raw.map((t, i) => {
    const item = typeof t === 'string' ? { label: t } : t;
    const last = i === raw.length - 1;
    return { label: item.label, href: last ? undefined : item.href || NAV_HREF[item.label] };
  });
}

// ---- state ------------------------------------------------------------------------------------

const root = document.getElementById('app');
const mainEl = h('main', { id: 'main', class: 'main-body', tabindex: -1 });
const chromeTop = h('div', { class: 'slot' });
const railSlot = h('div', { class: 'slot' });
let caps = null;
let paletteHandle = null;
let navToken = 0;
let current = null; // { instance, ev }
let currentEv = null;

// ---- chrome ----------------------------------------------------------------------------------

function useSlim() {
  const pref = getRailCollapsed();
  return pref === null ? window.innerWidth < 1100 : pref;
}

function renderRail() {
  const s = getShell();
  const route = currentEv && currentEv.route;
  const common = {
    active: route && route.nav ? route.nav : undefined,
    scope: s.scope, index: s.index, user: s.user, counts: s.counts,
    onScope: () => openScopePicker(),
    onSearch: () => openPalette(),
  };
  const slim = useSlim();
  const el = slim
    ? RailSlim({ ...common, onExpand: () => { setRailCollapsed(false); renderRail(); focusIn('button[aria-label="Collapse sidebar"]'); } })
    : Rail({ ...common, onCollapse: () => { setRailCollapsed(true); renderRail(); focusIn('button[aria-label="Expand sidebar"]'); } });
  mount(railSlot, el);
}

function focusIn(sel) {
  const el = railSlot.querySelector(sel);
  if (el) el.focus();
}

function renderTop() {
  const s = getShell();
  const route = (currentEv && currentEv.route) || NOT_FOUND;
  const params = (currentEv && currentEv.params) || {};
  mount(chromeTop, TopBar({
    trail: resolveTrail(route, params, s.trail),
    index: s.index,
    canGoBack: router.canGoBack(), canGoForward: router.canGoForward(),
    onBack: () => router.back(), onForward: () => router.forward(),
    onSearch: () => openPalette(),
    writes: s.writes, onReindex: () => toast('Re-index from Studio is not enabled yet; run "graphlume index" in a terminal.'),
    unread: s.unread,
    onInbox: () => { const bell = document.querySelector('.top .bell'); if (bell) toggleInbox(bell); },
  }));
}

function renderChrome() { renderRail(); renderTop(); }

function buildShell() {
  const skip = h('a', { class: 'skip-link', href: '#main', on: { click: (e) => { e.preventDefault(); mainEl.focus(); } } }, 'Skip to main content');
  document.body.insertBefore(skip, root);
  mount(root, railSlot, h('div', { class: 'main' }, chromeTop, mainEl));
}

// ---- capabilities -> shell ---------------------------------------------------------------------

const INDEX_STATES = { live: 'live', fresh: 'live', ready: 'live', stale: 'stale', indexing: 'indexing', running: 'indexing' };

/** Fill the shell from the capabilities answer when it carries project/index facts. Nothing is invented. */
function applyCapabilities(c) {
  const raw = c.raw || {};
  const part = { writes: writesEnabled(c) };
  if (raw.project && raw.project.name) part.scope = { name: String(raw.project.name), sub: raw.project.branch ? 'Whole project · ' + raw.project.branch : 'Whole project' };
  if (raw.index && typeof raw.index === 'object') {
    part.index = { state: INDEX_STATES[String(raw.index.state || '').toLowerCase()] || 'unknown', symbols: raw.index.symbols, when: raw.index.updated_at || raw.index.when, rev: raw.index.rev };
  }
  updateShell(part);
}

// ---- screens ---------------------------------------------------------------------------------

function makeCtx(ev, signal) {
  return {
    route: ev.route, params: ev.params, query: ev.query, path: ev.path, signal, caps,
    ask: (tool, args, opts) => ask(tool, args, { signal, ...opts }),
    hasTool: (name) => hasTool(caps, name),
    writes: writesEnabled(caps),
    setQuery: (partial, opts) => router.setQuery(partial, opts),
    // in-app links and moves keep the chosen folder scope (screens/navigation/scope.js)
    navigate: (path, query, opts) => { const t = parseHash(carryScope(router.href(path, query), router.current())); router.navigate(t.path, t.query, opts); },
    href: (path, query) => carryScope(router.href(path, query), router.current()),
    setTitle: (t) => { document.title = t + ' · ' + SUFFIX; },
    setTrail: (t) => updateShell({ trail: t }),
    announce, toast,
  };
}

function normalise(out) {
  if (out && typeof out.nodeType === 'number') return { el: out };
  return out || {};
}

function isMissingModule(err) {
  const m = String((err && err.message) || '');
  return /Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed/i.test(m);
}

/**
 * Marks <body data-nav="busy|idle" data-nav-hash> so a test (or a person's tooling) can tell when the router has finished
 * the navigation in the address bar: "idle" with the hash that was rendered. A navigation that is replaced by a newer one
 * leaves the marker to the newer one.
 */
async function onNavigate(ev) {
  document.body.dataset.nav = 'busy';
  const run = navigateTo(ev);
  const mine = navToken;
  try { await run; } finally {
    if (mine === navToken) { document.body.dataset.nav = 'idle'; document.body.dataset.navHash = window.location.hash; }
  }
}

async function navigateTo(ev) {
  currentEv = ev;
  const signal = newRouteScope();
  const token = ++navToken;
  const route = ev.route;
  updateShell({ trail: null });

  // Another folder scope is another answer: the screen starts again (Folders moves between folders in place)
  const rescoped = !!(ev.prev && !ev.pathChanged && !SCOPED_ROUTES.has(ev.path) && scopeSig(ev.path, ev.query) !== scopeSig(ev.prev.path, ev.prev.query));
  if (!ev.pathChanged && !rescoped && current && current.instance.update) {
    try { await current.instance.update(makeCtx(ev, signal)); } catch (err) { if (!isAbort(err)) showError(err, ev); }
    paintStrip(ev);
    renderChrome();
    return;
  }

  if (current && current.instance.destroy) { try { current.instance.destroy(); } catch { /* a screen's cleanup must not block navigation */ } }
  current = null;
  renderChrome();

  // under 150 ms show nothing; after that, a skeleton of the final layout
  const slow = setTimeout(() => { if (token === navToken) mount(mainEl, h('div', { class: 'page' }, SkeletonLines({ widths: ['180px', '420px'] }))); }, 150);
  let shown;
  let title = route.title;
  try {
    if (!caps) caps = await capabilities();
    if (!route.load) { shown = h('div', { class: 'page' }, notFoundBody(ev)); } else {
      let mod;
      try { mod = await route.load(); } catch (err) {
        if (token !== navToken) return;
        if (isMissingModule(err)) { shown = h('div', { class: 'page' }, h('h1', { class: 'h1' }, route.title), NotBuilt()); mod = null; } else throw err;
      }
      if (mod) {
        const ctx = makeCtx(ev, signal);
        const out = normalise(await mod.default(ctx));
        if (token !== navToken) { if (out.destroy) out.destroy(); return; }
        current = { instance: out, ev };
        shown = out.el || h('div', { class: 'page' });
        const t = out.title || (typeof mod.title === 'function' ? mod.title(ctx) : mod.title);
        if (t) title = t;
      }
    }
  } catch (err) {
    clearTimeout(slow);
    if (isAbort(err) || token !== navToken) return;
    showError(err, ev);
    return;
  }
  clearTimeout(slow);
  if (token !== navToken) return;
  mount(mainEl, stripHost, shown);
  paintStrip(ev);
  document.title = title + ' · ' + SUFFIX;
  renderChrome();
  if (ev.pathChanged) { mainEl.scrollTop = 0; focusHeading(mainEl); }
}

/** The scope strip above a screen that does not draw its own scope bar (see screens/navigation/scope-strip.js). */
const stripHost = h('div', { class: 'slot' });
function paintStrip(ev) {
  const note = ev && ev.route && ev.route.scope;
  mount(stripHost, note ? ScopeStrip({ path: ev.path, query: ev.query }, note) : null);
}

function notFoundBody(ev) {
  return [h('h1', { class: 'h1' }, 'Page not found'),
    h('p', { class: 'sub' }, 'There is no screen at ' + ev.path + '. Use the sidebar, or press ⌘K to search.')];
}

function showError(err, ev) {
  mount(mainEl, h('div', { class: 'page' }, h('h1', { class: 'h1' }, ev.route.title), ErrorState({ error: err, onRetry: () => onNavigate({ ...router.current(), prev: null, pathChanged: true, type: 'push' }) })));
  document.title = ev.route.title + ' · ' + SUFFIX;
  focusHeading(mainEl);
}

// ---- palette ---------------------------------------------------------------------------------

function pageCommands(q) {
  const items = [];
  NAV.forEach((g) => g.items.forEach((it) => {
    if (!q || it.label.toLowerCase().includes(q) || ('go to ' + it.label.toLowerCase()).includes(q)) {
      items.push({ id: 'go:' + it.id, icon: it.icon, title: 'Go to ' + (it.name || it.label), href: it.href });
    }
  }));
  // Screens the rail does not list are still pages: reach them from here too.
  for (const r of ROUTES) {
    if (r.nav !== null || r.name === 'gallery' || r.path.includes(':name')) continue;
    if (!q || r.title.toLowerCase().includes(q) || ('go to ' + r.title.toLowerCase()).includes(q)) {
      items.push({ id: 'go:' + r.name, icon: 'help', title: 'Go to ' + r.title, href: '#/' + r.name });
    }
  }
  for (const r of ROUTES.filter((x) => x.name === 'admin')) {
    if (!q || 'go to admin'.includes(q) || 'admin'.includes(q)) items.push({ id: 'go:admin', icon: 'settings', title: 'Go to Admin', href: '#/admin' });
  }
  return items;
}

async function paletteResults({ query, filter, signal }) {
  const q = query.trim().toLowerCase();
  const groups = [];
  const wantsData = filter !== 'commands';
  let unavailable = false;
  if (wantsData && q) {
    if (hasTool(caps, 'search')) {
      const answer = await ask('search', { query: query.trim(), ...(filter !== 'all' ? { kind: filter } : {}) }, { signal });
      groups.push(...groupResults(parseSearch(answer.result !== undefined ? answer.result : safeJson(answer.text))));
    } else unavailable = true;
  }
  if (filter === 'all' || filter === 'commands') {
    const cmds = pageCommands(q);
    if (cmds.length) groups.push({ id: 'commands', label: 'Commands', items: cmds });
  }
  if (!groups.length) {
    return { groups, note: unavailable ? { title: 'Search is not available on this server', text: 'Pages and commands still work.' } : q ? { title: 'Nothing matched “' + query.trim() + '”', text: 'Try fewer letters or another filter.' } : undefined };
  }
  return groups;
}

function safeJson(t) { try { return JSON.parse(t); } catch { return []; } }

function onPaletteSelect(item, mode) {
  const sym = item.kind && item.kind !== 'rt' && item.kind !== 'db' ? item.title : null;
  if (mode === 'graph' && sym) router.navigate('/graph', { focus: sym });
  else if (mode === 'impact' && sym) router.navigate('/graph', { lens: 'impact', focus: sym });
  else if (item.href) { window.location.hash = item.href; }
}

function openPalette(initial = {}) {
  if (paletteHandle) return;
  const p = Palette({ getResults: paletteResults, onSelect: onPaletteSelect, onClose: () => { paletteHandle = null; root.inert = false; }, ...initial });
  paletteHandle = p;
  root.inert = true;
  document.body.appendChild(p.el);
  p.focus();
}

function isEditable(t) {
  return !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName));
}

document.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); openPalette(); return; }
  if (e.metaKey || e.ctrlKey || e.altKey || paletteHandle || isEditable(e.target)) return;
  if (e.key === '/') { e.preventDefault(); openPalette(); } else if (e.key === '[') { router.back(); } else if (e.key === ']') { router.forward(); } else if (e.key === '?') { router.navigate('/help'); }
});

// ---- boot ------------------------------------------------------------------------------------

async function boot() {
  document.body.dataset.nav = 'busy';
  buildShell();
  subscribeShell(renderChrome);
  window.addEventListener('resize', () => { if (getRailCollapsed() === null) renderRail(); });
  router.register(ROUTES, { notFound: NOT_FOUND });
  caps = await capabilities();
  applyCapabilities(caps);
  loadShellFacts(); // the one owner of the index pill, the project name and the Rail counts on every screen; not tied to a route
  router.subscribe(onNavigate);
  router.start();
}

boot();
