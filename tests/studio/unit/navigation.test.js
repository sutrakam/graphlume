import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizePath, focusOf, parentOf, baseName, pathChain, isWithin, scopeFlags, scopeQuery, scopeHash, scopeCrumbs, scopeLabel,
  recentScopes, rememberScope, SCOPED_ROUTES,
} from '../../../internal/studio/assets/screens/navigation/scope.js';
import { nameFromSummary } from '../../../internal/studio/assets/screens/navigation/project.js';

test('normalizePath: slashes, dots and non-strings', () => {
  assert.equal(normalizePath('a//b/'), 'a/b');
  assert.equal(normalizePath('./a/b'), 'a/b');
  assert.equal(normalizePath('/a/b'), 'a/b');
  assert.equal(normalizePath('a\\b'), 'a/b');
  for (const whole of ['', '.', '/', './', undefined, null, 7, {}]) assert.equal(normalizePath(whole), '');
});

test('focusOf reads the first focus value of a parsed query', () => {
  assert.equal(focusOf({ focus: 'services/checkout-api' }), 'services/checkout-api');
  assert.equal(focusOf({ focus: ['a', 'b'] }), 'a');
  assert.equal(focusOf({}), '');
  assert.equal(focusOf(undefined), '');
});

test('parentOf, baseName, pathChain', () => {
  assert.equal(parentOf('a/b/c'), 'a/b');
  assert.equal(parentOf('a'), '');
  assert.equal(parentOf(''), '');
  assert.equal(baseName('a/b/c'), 'c');
  assert.deepEqual(pathChain('a/b/c'), ['a', 'a/b', 'a/b/c']);
  assert.deepEqual(pathChain(''), []);
});

test('isWithin: the folder itself and anything inside it; the whole project contains everything', () => {
  assert.equal(isWithin('a/b', 'a'), true);
  assert.equal(isWithin('a', 'a'), true);
  assert.equal(isWithin('ab', 'a'), false, 'a sibling that shares a prefix is not inside');
  assert.equal(isWithin('x', ''), true);
});

test('scope flags: subfolders are on unless subfolders=0; repositories are off unless repos=1', () => {
  assert.deepEqual(scopeFlags({}), { subfolders: true, repos: false });
  assert.deepEqual(scopeFlags({ subfolders: '0', repos: '1' }), { subfolders: false, repos: true });
  assert.deepEqual(scopeFlags({ subfolders: '1', repos: '0' }), { subfolders: true, repos: false });
});

test('scopeQuery leaves default values out, so URLs stay short', () => {
  assert.deepEqual(scopeQuery('', {}), {});
  assert.deepEqual(scopeQuery('a/b', { subfolders: true, repos: false }), { focus: 'a/b' });
  assert.deepEqual(scopeQuery('a', { subfolders: false, repos: true }), { focus: 'a', subfolders: '0', repos: '1' });
});

test('scopeHash puts the scope on any route and the scope wins over a stale focus', () => {
  assert.equal(scopeHash('/folders', 'services/checkout-api'), '#/folders?focus=services/checkout-api');
  assert.equal(scopeHash('/graph', 'services', { lens: 'folders', focus: 'old' }), '#/graph?lens=folders&focus=services');
  assert.equal(scopeHash('/folders', '', { view: 'map' }), '#/folders?view=map');
  assert.equal(scopeHash('/folders', 'a', {}, { subfolders: false }), '#/folders?focus=a&subfolders=0');
});

test('scopeCrumbs: the project, each ancestor as a link, the folder itself last and plain', () => {
  const c = scopeCrumbs('proj', 'services/checkout-api');
  assert.deepEqual(c, [
    { label: 'proj', href: '#/folders' },
    { label: 'services', href: '#/folders?focus=services' },
    { label: 'checkout-api' },
  ]);
  assert.deepEqual(scopeCrumbs('proj', ''), [{ label: 'proj' }]);
  assert.equal(scopeCrumbs('', '')[0].label, 'This project');
  assert.equal(scopeCrumbs('p', 'a/b', { flags: { subfolders: false }, extra: { view: 'map' } })[1].href, '#/folders?view=map&focus=a&subfolders=0');
});

test('scopeLabel', () => {
  assert.equal(scopeLabel('proj', 'a/b'), 'a/b');
  assert.equal(scopeLabel('proj', ''), 'proj');
  assert.equal(scopeLabel('', ''), 'This project');
});

test('SCOPED_ROUTES starts with Folders and modules and other screens may add theirs', () => {
  assert.ok(SCOPED_ROUTES.has('/folders'));
});

test('recent scopes: newest first, no duplicates, capped, and a blocked store never throws', () => {
  const store = new Map();
  globalThis.localStorage = { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => { store.set(k, String(v)); } };
  assert.deepEqual(recentScopes(), []);
  rememberScope('a', 1); rememberScope('b', 2); rememberScope('a', 3);
  assert.deepEqual(recentScopes(), [{ path: 'a', at: 3 }, { path: 'b', at: 2 }]);
  for (let i = 0; i < 20; i++) rememberScope('f' + i, 10 + i);
  assert.equal(recentScopes().length, 8);
  store.set('studio.recentScopes', 'not json');
  assert.deepEqual(recentScopes(), []);
  globalThis.localStorage = { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('blocked'); } };
  assert.deepEqual(recentScopes(), []);
  assert.doesNotThrow(() => rememberScope('x'));
  delete globalThis.localStorage;
});

test('nameFromSummary takes the project name from the overview summary line', () => {
  assert.equal(nameFromSummary('fixture-ws — 53 files, 291 symbols, 483 relationships indexed.'), 'fixture-ws');
  assert.equal(nameFromSummary('no dash here'), '');
  assert.equal(nameFromSummary(undefined), '');
});

// G1-08: the scope follows the person to every screen, in the URL.
import { carryScope, scopeOfRoute, scopedHref, SCOPE } from '../../../internal/studio/assets/screens/navigation/scope.js';

test('scopeOfRoute: focus on Folders, scope everywhere else', () => {
  assert.equal(scopeOfRoute('/folders', { focus: 'services/api' }), 'services/api');
  assert.equal(scopeOfRoute('/health', { scope: 'services/api/' }), 'services/api');
  assert.equal(scopeOfRoute('/graph', { focus: 'Capture' }), '');
  assert.equal(SCOPE, 'scope');
});

test('carryScope: a link without a scope gets the current one; its own scope and the setup wizard are left alone', () => {
  const folders = { path: '/folders', query: { focus: 'services/api', subfolders: '0' } };
  assert.equal(carryScope('#/health', folders), '#/health?scope=services/api&subfolders=0');
  assert.equal(carryScope('#/data?tab=tables', folders), '#/data?tab=tables&scope=services/api&subfolders=0');
  assert.equal(carryScope('#/folders', { path: '/health', query: { scope: 'libs' } }), '#/folders?focus=libs');
  assert.equal(carryScope('#/folders?focus=apps', folders), '#/folders?focus=apps');
  assert.equal(carryScope('#/health?scope=apps', folders), '#/health?scope=apps');
  assert.equal(carryScope('#/setup/tools', folders), '#/setup/tools');
  assert.equal(carryScope('#/health', { path: '/', query: {} }), '#/health');
  assert.equal(carryScope('https://example.com/', folders), 'https://example.com/');
});

test('scopedHref: ctx.href with the scope of the current view', () => {
  const ctx = { path: '/', query: { scope: 'libs' }, href: (p, q) => '#' + p + (q && q.tab ? '?tab=' + q.tab : '') };
  assert.equal(scopedHref(ctx, '/deps', { tab: 'vulns' }), '#/deps?tab=vulns&scope=libs');
});

// Scope everywhere: a screen's own links keep the scope (Folders' do not), the picker stays on a screen that answers for it.
import { scopeHashFor, scopePrefix, scopeSig, SCOPE_AWARE_ROUTES } from '../../../internal/studio/assets/screens/navigation/scope.js';

test('carryScope: links to the same screen keep the scope, except on Folders', () => {
  const health = { path: '/people', query: { scope: 'libs', tab: 'tests' } };
  assert.equal(carryScope('#/people?tab=who', health), '#/people?tab=who&scope=libs');
  assert.equal(carryScope('#/folders', { path: '/folders', query: { focus: 'libs' } }), '#/folders');
});

test('scopeHashFor: focus on Folders, scope elsewhere, old scope keys replaced', () => {
  assert.equal(scopeHashFor('/folders', 'a/b', {}, {}), '#/folders?focus=a/b');
  assert.equal(scopeHashFor('/deps/licenses', 'a/b', { scope: 'x', tab: 'y' }, { subfolders: false }), '#/deps/licenses?tab=y&scope=a/b&subfolders=0');
  assert.equal(scopeHashFor('/health', '', { scope: 'x', subfolders: '0' }), '#/health');
  assert.ok(SCOPE_AWARE_ROUTES.has('/symbol') && !SCOPE_AWARE_ROUTES.has('/setup'));
});

test('scopePrefix and scopeSig', () => {
  assert.equal(scopePrefix({ path: '/health', query: { scope: 'a/b/' } }), 'a/b/');
  assert.equal(scopePrefix({ path: '/health', query: {} }), '');
  assert.notEqual(scopeSig('/health', { scope: 'a' }), scopeSig('/health', { scope: 'a', subfolders: '0' }));
  assert.equal(scopeSig('/health', { scope: 'a', tab: 'x' }), scopeSig('/health', { scope: 'a' }));
});
