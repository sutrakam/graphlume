// Data for the search and commands overlay (⌘K or /): symbols, routes, tables, files, text in code and commands, with the
// preview pane. Everything is a tool answer: `graph` (read-only SQL) finds definitions and files by partial name, `endpoints`
// and `tables` list routes and tables, `search` finds text in code, and `callers`, `tests` and `plan` fill the preview.
// A source whose tool is not registered is left out; if none can answer the overlay says so.
//
// Wiring: app.js imports `Palette` from this file instead of from components/palette.js. It is the same component with
// `getResults` and `renderPreview` supplied here (the app's own getResults is not used). `getResults` is also exported.
import { loadCss } from '../../core/css.js';
import '../help/comfort.js'; // applies the saved comfort settings (reduced motion, high contrast, larger text) at boot
import { h, mount } from '../../core/h.js';
import { ask, capabilities, hasTool, writesEnabled, isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { formatHash } from '../../core/router.js';
import { Palette as BasePalette, PALETTE_FILTERS } from '../../components/palette.js';
import { NAV } from '../../components/rail.js';
import { Stat } from '../../components/card.js';
import { ConfidenceBadge } from '../../components/confidence-badge.js';
import { SkeletonLines } from '../../components/skeleton.js';
import { languageName } from '../overview/kit.js';
import { symbolPrefixSql, symbolContainsSql, mergeSymbolRows, filesSql, parseSymbolRows, parseFileRows, parseRoutes, parseTables, parseTextHits, parsePreview, kindBadge } from './parse.js';
import { carryScope } from '../navigation/scope.js';
import { router } from '../../core/router.js';

const LIMIT = 8;
/** The overlay waits this long after the last key before it asks (plan 9.8: results within 150 ms of the last key). */
export const DEBOUNCE = 100;
/** How long a prefix answer waits for the slower "contains" answer before it is shown on its own. */
const CONTAINS_GRACE = 30;

loadCss(new URL('./palette-data.css', import.meta.url));

const symbolHref = (r) => formatHash(['symbol', r.display], { path: r.path || undefined, line: r.line || undefined });

function folderOf(path) { const i = path.lastIndexOf('/'); return i > 0 ? path.slice(0, i) : ''; }

function fileItem(path, sub, prefix) {
  const dir = folderOf(path);
  return { id: prefix + ':' + path, icon: 'box', mono: true, title: path, sub, href: formatHash('/folders', { focus: dir || undefined, sel: path }) };
}

/** Commands that depend on the query: a change plan and a context pack for what was typed, plus the pages. */
function commandItems(q, topSymbol, found, writes) {
  const items = [];
  const needle = q.toLowerCase();
  // offered only when the search found something, so a nonsense query still says "Nothing matched"
  if (q && topSymbol) items.push({ id: 'cmd:plan', icon: 'pencil', mono: false, title: 'Plan a change to ' + topSymbol, href: formatHash('/refactor/rename', { symbol: topSymbol }) });
  if (q && found) items.push({ id: 'cmd:pack', icon: 'pack', title: 'Build a context pack for “' + q + '”', href: formatHash('/pack', { task: q }) });
  if (writes) items.push({ id: 'cmd:reindex', icon: 'refresh', title: 'Re-index changed files', href: formatHash('/') });
  NAV.forEach((g) => g.items.forEach((it) => {
    const title = 'Go to ' + (it.name || it.label);
    if (!q || title.toLowerCase().includes(needle) || it.label.toLowerCase().includes(needle)) items.push({ id: 'go:' + it.id, icon: it.icon, title, href: it.href });
  }));
  const extra = [
    { id: 'go:setup', icon: 'check', title: 'Run setup again', href: formatHash('/setup/languages') },
    { id: 'go:help', icon: 'help', title: 'Help and accessibility', href: formatHash('/help') },
  ];
  extra.forEach((e) => { if (!q || e.title.toLowerCase().includes(needle)) items.push(e); });
  return items;
}

// ---- answers kept for the session of the overlay: the same query is never asked twice --------------------------------

const CACHE_MS = 60_000;
const cache = new Map(); // key -> { at, value }
function cached(key, make) {
  const hit = cache.get(key);
  if (hit && Date.now() - hit.at < CACHE_MS) return hit.value;
  const value = make();
  cache.set(key, { at: Date.now(), value });
  if (cache.size > 200) cache.delete(cache.keys().next().value);
  Promise.resolve(value).catch(() => cache.delete(key));
  return value;
}
/** Test hook. */
export function clearResultCache() { cache.clear(); }

/**
 * Definitions for `q`: the index-backed prefix lookup first (milliseconds), then, when it did not fill the list, the bounded
 * "contains" lookup. When the prefix lookup found something and "contains" is slower than CONTAINS_GRACE, the prefix rows are
 * answered at once and `late` resolves with the full list when "contains" arrives (the overlay then repaints from the cache).
 * @returns {Promise<{rows: object[], late: Promise<object[]>|null}>}
 */
async function findSymbols(q, run) {
  const prefix = cached('sym^' + q, () => run('graph', { query: symbolPrefixSql(q, LIMIT) }, true).then((a) => parseSymbolRows(a.text)));
  const first = await prefix;
  if (first.length >= LIMIT) return { rows: first, late: null };
  // cancelled with the query that asked it: a stale "contains" scan must not keep the server busy
  const full = cached('sym*' + q, () => run('graph', { query: symbolContainsSql(q, LIMIT) }, false).then((a) => mergeSymbolRows(first, parseSymbolRows(a.text), LIMIT)));
  const quick = await Promise.race([full, new Promise((r) => setTimeout(() => r(null), CONTAINS_GRACE))]);
  return quick ? { rows: quick, late: null } : { rows: first, late: full };
}

/** The routes and tables lists do not depend on what was typed: asked once, filtered here. */
const listOnce = (tool, run) => cached('list:' + tool, () => run(tool, {}, true));

/**
 * Results for the overlay.
 * @param {{query: string, filter: string, signal?: AbortSignal, onLate?: (o: {force: boolean}) => void}} p
 *   onLate: called when a slower part of the answer for this query arrived after it was returned; ask again to get it.
 *   An answer with `pending: true` is not final (the list is still being read): the overlay keeps it marked busy.
 */
export async function getResults({ query, filter, signal, onLate }) {
  const caps = await capabilities();
  const q = query.trim();
  const want = (f) => filter === 'all' || filter === f;
  const groups = [];
  // `shared` answers are kept in the cache and must not be cancelled by a newer query: they are reused by it
  const detached = new AbortController();
  const run = async (tool, args, shared) => {
    const a = await ask(tool, args, shared ? { detached: true, signal: detached.signal } : { signal });
    if (a.is_error) throw new Error(a.text || 'The tool reported an error.');
    return a;
  };
  const from = router.current();
  const carry = (href) => carryScope(href, from);

  let reachable = 0;
  let failed = 0;
  let symbols = [];
  let filesFound = false;
  let pending = false;
  if (q) {
    const jobs = [];
    const job = (tool, fn) => {
      if (!hasTool(caps, tool)) return;
      reachable += 1;
      jobs.push(fn().catch((err) => { if (isAbort(err)) throw err; if (!(err instanceof ToolNotRegisteredError)) failed += 1; return null; }));
    };
    let symRows = null, routeRows = null, tableRows = null, fileRows = null, textRows = null;
    // Commands needs to know whether the search finds anything (it offers a change plan and a context pack only then), so it
    // asks the same quick lookups as All and shows only the commands
    const needSymbols = want('symbols') || filter === 'commands';
    if (needSymbols) job('graph', async () => {
      const r = await findSymbols(q, run);
      symRows = r.rows;
      if (r.late) {
        pending = !r.rows.length; // nothing yet: the list says it is still looking, and Enter waits
        if (onLate) r.late.then((rows) => { if ((pending || rows.length > r.rows.length) && !signal?.aborted) onLate({ force: pending }); }, () => { if (pending && onLate && !signal?.aborted) onLate({ force: true }); });
      }
    });
    if (want('routes')) job('endpoints', async () => { routeRows = parseRoutes(await listOnce('endpoints', run), q); });
    if (want('tables')) job('tables', async () => { tableRows = parseTables(await listOnce('tables', run), q); });
    if (want('files') || filter === 'commands') job('graph', async () => { const n = filter === 'files' ? 12 : 4; fileRows = parseFileRows((await cached('file:' + n + ':' + q, () => run('graph', { query: filesSql(q, n) }, true))).text); });
    if (filter === 'text') job('search', async () => { textRows = parseTextHits(await cached('text:' + q, () => run('search', { query: q, limit: 12 }, true))); });
    await Promise.all(jobs);
    if (signal && signal.aborted) throw new DOMException('Aborted', 'AbortError');
    if (reachable && failed === reachable) throw new Error('search failed');

    if (symRows && symRows.length) symbols = symRows;
    filesFound = !!(fileRows && fileRows.length);
    if (filter !== 'commands') {
      if (symRows && symRows.length) {
        groups.push({ id: 'symbols', label: 'Symbols', items: symRows.map((r) => ({
          id: 'sym:' + r.fqn + ':' + r.path + ':' + r.line, kind: kindBadge(r.kind), title: r.display, sub: r.path ? r.path + ':' + r.line : '', href: carry(symbolHref(r)),
          data: { symbol: r },
        })) });
      }
      if (routeRows && routeRows.length) {
        groups.push({ id: 'routes', label: 'Routes', items: routeRows.map((r) => ({
          id: 'rt:' + r.name + ':' + r.path, kind: 'rt', title: r.name, sub: r.handler ? 'Answered by ' + r.handler : 'No handler recorded',
          href: carry(r.handler ? formatHash('/graph', { focus: r.handler }) : formatHash('/data')), data: { route: r },
        })) });
      }
      if (tableRows && tableRows.length) {
        groups.push({ id: 'tables', label: 'Tables', items: tableRows.map((t) => ({
          id: 'db:' + t.name, kind: 'db', title: t.name, sub: t.why, href: carry(formatHash('/data', { sel: t.name })), data: { table: t },
        })) });
      }
      if (fileRows && fileRows.length && want('files')) groups.push({ id: 'files', label: 'Files', items: fileRows.map((f) => fileItem(f.path, f.language ? languageName(f.language) + ' file' : 'File', 'file')) });
      if (textRows && textRows.length) groups.push({ id: 'text', label: 'Text in code', items: textRows.map((f) => fileItem(f.path, 'Mentions “' + q + '”', 'text')) });
    }
  }
  if (want('commands')) {
    const found = groups.length > 0 || symbols.length > 0 || filesFound;
    const cmds = commandItems(q, symbols[0] ? symbols[0].name : '', found, writesEnabled(caps)).map((c) => ({ ...c, href: carry(c.href) }));
    if (cmds.length) groups.push({ id: 'commands', label: 'Commands', items: cmds });
  }

  if (pending) return { groups, note: groups.length ? null : { title: 'Looking inside names for “' + q + '”…', text: 'No name starts with it; names that contain it are being read.' }, pending: true };
  if (!groups.length) {
    if (!q && filter !== 'commands' && filter !== 'all') return { groups, note: { title: 'Type to search', text: 'Start typing a name or some text.' } };
    if (q && !reachable && filter !== 'commands') return { groups, note: { title: 'Search is not available on this server', text: 'Pages and commands still work.' } };
    return { groups, note: { title: 'Nothing matched “' + q + '”', text: filter === 'all' ? 'Try fewer letters, or a part of a name.' : 'Try fewer letters or another filter.' } };
  }
  return groups;
}

// ---- the preview pane ------------------------------------------------------------------------------

const previews = new Map();

const previewLabel = () => h('span', { class: 'lbl' }, 'Preview');

function previewShell(item) {
  return h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, item.title), item.sub ? h('span', { class: 'sub' }, item.sub) : null);
}

function symbolPreview(item) {
  const r = item.data.symbol;
  const root = h('div', { class: 'c g12 pv-root', aria: { busy: true } }, previewLabel(), previewShell(item), SkeletonLines({ widths: ['40%', '60%'] }));
  const args = { name: r.name, ...(r.path ? { path: r.path } : {}), ...(r.line ? { line: r.line } : {}) };
  const tryAsk = (tool, a) => ask(tool, a).then((x) => (x.is_error ? null : x), () => null);
  Promise.all([tryAsk('callers', { ...args, limit: 5 }), tryAsk('tests', { symbol: r.name, ...(r.path ? { path: r.path } : {}), ...(r.line ? { line: r.line } : {}), limit: 1 }), tryAsk('plan', { symbol: r.name, ...(r.path ? { path: r.path } : {}), ...(r.line ? { line: r.line } : {}), limit: 1 })]).then(([c, t, p]) => {
    const d = parsePreview(c, t, p);
    const stats = [];
    if (d.callers !== null) stats.push({ value: d.callers, label: 'Callers' });
    if (d.tests !== null) stats.push({ value: d.tests, label: 'Tests' });
    if (d.risk) stats.push({ value: d.risk[0].toUpperCase() + d.risk.slice(1), label: 'Risk', tone: d.risk === 'high' ? 'crit' : undefined });
    root.removeAttribute('aria-busy');
    mount(root, previewLabel(),
      h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, item.title),
        h('span', { class: 'sub' }, r.doc || r.signature || (r.kind ? r.kind[0].toUpperCase() + r.kind.slice(1) + ' in ' + r.path : r.path))),
      stats.length ? h('div', { class: 'pal-stats pv-stats' }, stats.map((s) => Stat(s))) : null,
      d.evidence.length ? h('div', { class: 'pal-ev' }, h('span', { class: 'lbl' }, 'Strongest evidence'),
        d.evidence.map((e) => h('div', { class: 'pal-line' }, h('span', { class: 'mono' }, e.name), ConfidenceBadge({ grade: e.grade })))) : null,
      actions([['Open full page', '↵'], ['Show on graph', '⌘ ↵'], ['See what a change affects', '⌥ ↵']]));
  });
  return root;
}

function actions(list) {
  return h('div', { class: 'pal-acts' }, list.map(([label, keys]) => h('div', { class: 'pal-line' }, h('span', { class: 'ink2' }, label), h('span', { class: 'kbd' }, keys))));
}

/** The preview of an item: symbols are filled from `callers`, `tests` and `plan`; everything else says where Enter goes. */
export function renderPreview(item) {
  if (!item) return null;
  if (item.data && item.data.symbol) {
    if (!previews.has(item.id)) { if (previews.size > 60) previews.clear(); previews.set(item.id, symbolPreview(item)); }
    return previews.get(item.id);
  }
  if (item.data && item.data.route) {
    const r = item.data.route;
    return h('div', { class: 'c g12 pv-root' }, previewLabel(), h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, r.name), h('span', { class: 'sub' }, r.handler ? 'Answered by ' + r.handler + '.' : 'The route is real, but no handler was recorded.'),
      r.path ? h('span', { class: 'sub mono' }, r.path + (r.line ? ':' + r.line : '')) : null), actions([['Show on graph', '↵']]));
  }
  if (item.data && item.data.table) {
    return h('div', { class: 'c g12 pv-root' }, previewLabel(), h('div', { class: 'c g4' }, h('span', { class: 'pal-pt' }, item.title), h('span', { class: 'sub' }, item.sub)), actions([['Open in routes and data', '↵']]));
  }
  return null; // the component's own preview: title and sub
}

/**
 * The overlay with this file's data. Same props as components/palette.js; `getResults` and `renderPreview` are ours. The
 * shared component debounces, cancels stale requests, holds Enter until the list matches what is typed, and repaints when
 * a slower part of an answer (the "contains" lookup) arrives through `onLate`.
 */
export function Palette(props = {}) {
  return BasePalette({ ...props, getResults, renderPreview, filters: PALETTE_FILTERS, debounce: DEBOUNCE });
}
