// The scope: which folder every screen answers for. The URL is the source of truth.
//
//   #/folders?focus=services/checkout-api            the folder (project-relative path, no slashes at the ends)
//   #/folders?focus=services/checkout-api&subfolders=0   without the folders inside it (default: included)
//   #/folders?focus=services&repos=1                 with other repositories (default: this project only)
//
// Other screens import from here instead of re-implementing the convention:
//
//   import { focusOf, scopeFlags, scopeHash, scopeCrumbs } from '../navigation/scope.js';
//   const focus = focusOf(ctx.query);                 // '' means the whole project
//   const link  = scopeHash('/graph', focus, { lens: 'folders' });   // '#/graph?lens=folders&focus=services/checkout-api'
//
// The scope follows the person from screen to screen. Folders keeps it in `focus`; every other screen carries it as `scope`
// (with the same `subfolders` and `repos` flags), because there `focus` can name a symbol:
//
//   #/folders?focus=services        ->  Rail "Health"  ->  #/health?scope=services
//   #/health?scope=services         ->  Rail "Folders" ->  #/folders?focus=services
//
//   import { scopeOfRoute, carryScope, scopedHref } from '../navigation/scope.js';
//   const scope = scopeOfRoute(ctx.path, ctx.query);          // '' means the whole project
//   const link  = scopedHref(ctx, '/data', { tab: 'tables' }); // '#/data?tab=tables&scope=services' while a scope is chosen
//
// The navigation overlay (overlays.js) applies carryScope to every in-app link as it is used, so a screen that only reads
// the scope does not have to build its links with it; a screen that filters by the scope reads it with scopeOfRoute.
//
// Everything here is pure (no DOM) except the recent-scopes helpers, which use localStorage and
// never throw when storage is blocked.

import { formatHash, parseHash } from '../../core/router.js';

/** The query key that carries the folder. */
export const FOCUS = 'focus';
export const SUBFOLDERS = 'subfolders';
export const REPOS = 'repos';
/** The query key that carries the scope on every screen except Folders (which uses `focus`). */
export const SCOPE = 'scope';

/** Routes the scope is not carried into: the first-run wizard answers for the whole project. */
export const UNSCOPED_ROUTES = new Set(['/setup']);

/**
 * Routes that read `focus` as a folder path. The scope picker keeps the person on one of these when a scope is
 * chosen; from any other route it opens Folders and modules. A screen that takes a folder focus adds its path:
 *   SCOPED_ROUTES.add('/graph')
 * (Do not add a route whose `focus` can also name a symbol.)
 */
export const SCOPED_ROUTES = new Set(['/folders']);

/** 'a//b/', './a/b', '/a/b' -> 'a/b'. Anything that is not a string, or '.', '/', gives '' (the whole project). */
export function normalizePath(path) {
  if (typeof path !== 'string') return '';
  const parts = path.replace(/\\/g, '/').split('/').filter((p) => p && p !== '.');
  return parts.join('/');
}

/** The folder in a parsed query (ctx.query). '' is the whole project. */
export function focusOf(query) {
  const v = query && query[FOCUS];
  return normalizePath(Array.isArray(v) ? v[0] : v);
}

const one = (query, k) => { const v = query && query[k]; return Array.isArray(v) ? v[0] : v; };

/** The route part of a path: '/setup/tools' -> '/setup', '/folders' -> '/folders'. */
function routeRoot(path) {
  const seg = String(path || '/').split('/').filter(Boolean);
  return '/' + (seg[0] || '');
}

/** The scope of a view: `focus` on Folders (and any route in SCOPED_ROUTES), `scope` everywhere else. '' is the whole project. */
export function scopeOfRoute(path, query) {
  return SCOPED_ROUTES.has(routeRoot(path)) ? focusOf(query) : normalizePath(one(query, SCOPE));
}

/**
 * A hash for an in-app link that keeps the current scope: the target gets `focus` (Folders) or `scope` (every other screen)
 * and the scope's flags, unless it names a scope of its own, goes to the screen it is on (that screen's links set its own
 * scope), or goes to a route the scope does not apply to.
 * Links outside the app (not starting with '#/') come back unchanged.
 * @param {string} target the link's href ('#/health')
 * @param {{path: string, query: object}} from the current view (router.current())
 */
export function carryScope(target, from) {
  const t = String(target || '');
  if (!t.startsWith('#/')) return t;
  const scope = from ? scopeOfRoute(from.path, from.query) : '';
  if (!scope) return t;
  const to = parseHash(t);
  const root = routeRoot(to.path);
  // Folders' links to itself set its own scope ("the whole project" there is a link without focus); every other screen's links
  // to itself keep the scope (a tab, a page, a row), and a link that leaves the scope says so with data-scope-own (see overlays.js)
  if (UNSCOPED_ROUTES.has(root) || (root === routeRoot(from.path) && SCOPED_ROUTES.has(root))) return t;
  const key = SCOPED_ROUTES.has(root) ? FOCUS : SCOPE;
  if (one(to.query, key) !== undefined && one(to.query, key) !== '') return t;
  const flags = scopeFlags(from.query);
  const q = { ...to.query, [key]: scope };
  if (flags.subfolders === false && one(to.query, SUBFOLDERS) === undefined) q[SUBFOLDERS] = '0';
  if (flags.repos === true && one(to.query, REPOS) === undefined) q[REPOS] = '1';
  return formatHash(to.path, q);
}

/**
 * A hash for `route` (a full path such as '/deps/licenses') scoped to `folder` with the key that route reads: `focus` on
 * Folders, `scope` everywhere else. `extra` is merged first; the scope keys in it are replaced.
 */
export function scopeHashFor(route, folder, extra = {}, flags = {}) {
  if (SCOPED_ROUTES.has(routeRoot(route))) return scopeHash(route, folder, extra, flags);
  const q = { ...extra };
  for (const k of [SCOPE, SUBFOLDERS, REPOS]) delete q[k];
  const f = normalizePath(folder);
  if (f) {
    q[SCOPE] = f;
    if (flags.subfolders === false) q[SUBFOLDERS] = '0';
    if (flags.repos === true) q[REPOS] = '1';
  }
  return formatHash(route, q);
}

/** Routes whose screen answers for the chosen scope (fully or in part): the scope picker keeps the person on them. */
export const SCOPE_AWARE_ROUTES = new Set(['/folders', '/graph', '/data', '/health', '/people', '/deps', '/services', '/rules',
  '/refactor', '/pack', '/prs', '/tour', '/agents', '/symbol']);

/** The scope's three keys from a parsed query, as a signature: a change means the screen answers for another folder. */
export function scopeSig(path, query) {
  const f = scopeFlags(query);
  return [scopeOfRoute(path, query), f.subfolders ? '' : '0', f.repos ? '1' : ''].join('|');
}

/** The scope of a screen's view as a path prefix for a tool's `path` or `within` ('services/api/'), or '' for the whole project. */
export function scopePrefix(ctx) {
  const s = scopeOfRoute(ctx.path || '/', ctx.query || {});
  return s ? s + '/' : '';
}

/** ctx.href with the scope of the current view carried (see carryScope). */
export function scopedHref(ctx, path, query) {
  return carryScope(ctx.href(path, query), { path: ctx.path || '/', query: ctx.query || {} });
}

/** 'services/checkout-api' -> 'services'; 'services' -> ''; '' -> ''. */
export function parentOf(path) {
  const p = normalizePath(path);
  const i = p.lastIndexOf('/');
  return i < 0 ? '' : p.slice(0, i);
}

/** 'services/checkout-api' -> 'checkout-api'. */
export function baseName(path) {
  const p = normalizePath(path);
  return p.slice(p.lastIndexOf('/') + 1);
}

/** 'a/b/c' -> ['a', 'a/b', 'a/b/c']. The whole project gives []. */
export function pathChain(path) {
  const parts = normalizePath(path).split('/').filter(Boolean);
  return parts.map((_, i) => parts.slice(0, i + 1).join('/'));
}

/** True when `path` is `base` or inside it. The whole project ('') contains everything. */
export function isWithin(path, base) {
  const p = normalizePath(path);
  const b = normalizePath(base);
  return !b || p === b || p.startsWith(b + '/');
}

/** Include-subfolders and include-other-repositories as booleans, from a parsed query. */
export function scopeFlags(query) {
  const one = (k) => { const v = query && query[k]; return Array.isArray(v) ? v[0] : v; };
  return { subfolders: one(SUBFOLDERS) !== '0', repos: one(REPOS) === '1' };
}

/** The query entries that describe a scope. Default values are left out so URLs stay short. */
export function scopeQuery(focus, flags = {}) {
  const q = {};
  const f = normalizePath(focus);
  if (f) q[FOCUS] = f;
  if (flags.subfolders === false) q[SUBFOLDERS] = '0';
  if (flags.repos === true) q[REPOS] = '1';
  return q;
}

/**
 * A hash for `route` scoped to `focus`: scopeHash('/graph', 'services', { lens: 'folders' }).
 * `extra` is merged first, so the scope always wins.
 */
export function scopeHash(route, focus, extra = {}, flags = {}) {
  const q = { ...extra };
  delete q[FOCUS];
  return formatHash(route, { ...q, ...scopeQuery(focus, flags) });
}

/**
 * The path shown in the scope bar: the project, each ancestor (links) and the folder itself (last, no link).
 * @param {string} projectName
 * @param {string} focus
 * @param {{route?: string, flags?: {subfolders?: boolean, repos?: boolean}, extra?: object}} [opts]
 * @returns {{label: string, href?: string}[]}
 */
export function scopeCrumbs(projectName, focus, opts = {}) {
  const route = opts.route || '/folders';
  const chain = pathChain(focus);
  const link = (p) => scopeHash(route, p, opts.extra || {}, opts.flags || {});
  const out = [{ label: projectName || 'This project', href: link('') }];
  chain.forEach((p, i) => out.push(i === chain.length - 1 ? { label: baseName(p) } : { label: baseName(p), href: link(p) }));
  if (!chain.length) delete out[0].href;
  return out;
}

/** Words for a scope: the folder path, or the project name for the whole project. */
export function scopeLabel(projectName, focus) {
  return normalizePath(focus) || projectName || 'This project';
}

// ---- recent scopes: folders this person chose in this browser (no server involved) ------------------------

const RECENT_KEY = 'studio.recentScopes';
const RECENT_MAX = 8;

/** Folders chosen recently in this browser, newest first. [] when storage is blocked or empty. */
export function recentScopes() {
  try {
    const raw = JSON.parse(localStorage.getItem(RECENT_KEY) || '[]');
    return Array.isArray(raw) ? raw.filter((r) => r && typeof r.path === 'string').map((r) => ({ path: normalizePath(r.path), at: Number(r.at) || 0 })) : [];
  } catch { return []; }
}

/** Remember a chosen folder ('' is the whole project) at the top of the list. */
export function rememberScope(path, now = Date.now()) {
  try {
    const p = normalizePath(path);
    const next = [{ path: p, at: now }, ...recentScopes().filter((r) => r.path !== p)].slice(0, RECENT_MAX);
    localStorage.setItem(RECENT_KEY, JSON.stringify(next));
  } catch { /* storage unavailable */ }
}
