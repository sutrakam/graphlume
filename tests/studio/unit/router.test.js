import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseHash, formatHash, parseQuery, formatQuery, compileRoute, matchSegments, matchRoute, createRouter } from '../../../internal/studio/assets/core/router.js';

test('parseHash: root forms', () => {
  for (const hsh of ['', '#', '#/', '/']) {
    const p = parseHash(hsh);
    assert.equal(p.path, '/');
    assert.deepEqual(p.segments, []);
    assert.deepEqual(p.query, {});
  }
});

test('parseHash: path, decoded segments and query', () => {
  const p = parseHash('#/symbol/PaymentService.Capture?lens=impact&sel=a%2Fb');
  assert.equal(p.path, '/symbol/PaymentService.Capture');
  assert.deepEqual(p.segments, ['symbol', 'PaymentService.Capture']);
  assert.deepEqual(p.query, { lens: 'impact', sel: 'a/b' });
});

test('parseHash: an encoded slash stays inside one segment', () => {
  const p = parseHash('#/symbol/a%2Fb');
  assert.deepEqual(p.segments, ['symbol', 'a/b']);
});

test('parseHash: trailing slash, missing leading slash, bad escapes do not throw', () => {
  assert.equal(parseHash('#/graph/').path, '/graph');
  assert.equal(parseHash('#graph').path, '/graph');
  assert.deepEqual(parseHash('#/x/%E0%A4%A').segments, ['x', '%E0%A4%A']);
});

test('parseQuery: repeats become arrays, plus is a space, bare keys are empty', () => {
  assert.deepEqual(parseQuery('a=1&a=2&b=x+y&c'), { a: ['1', '2'], b: 'x y', c: '' });
  assert.deepEqual(parseQuery(''), {});
});

test('formatQuery: omits empty values, repeats arrays, keeps paths readable', () => {
  assert.equal(formatQuery({ lens: 'folders', focus: 'services/checkout-api', empty: '', no: null, x: undefined, f: false }), 'lens=folders&focus=services/checkout-api');
  assert.equal(formatQuery({ k: ['a', 'b c'] }), 'k=a&k=b%20c');
});

test('format then parse round-trips', () => {
  const q = { lens: 'impact', focus: 'a b/c&d', tags: ['x', 'y'] };
  assert.deepEqual(parseQuery(formatQuery(q)), q);
});

test('formatHash: string and array paths', () => {
  assert.equal(formatHash('/graph', { lens: 'folders' }), '#/graph?lens=folders');
  assert.equal(formatHash(['symbol', 'a/b']), '#/symbol/a%2Fb');
  assert.equal(formatHash('graph'), '#/graph');
  assert.equal(formatHash('/', {}), '#/');
});

test('matchSegments: literals, params, optional params, splat', () => {
  assert.deepEqual(matchSegments(compileRoute('/symbol/:name'), ['symbol', 'Foo']), { name: 'Foo' });
  assert.equal(matchSegments(compileRoute('/symbol/:name'), ['symbol']), null);
  assert.deepEqual(matchSegments(compileRoute('/tour/:id?/:n?'), ['tour']), {});
  assert.deepEqual(matchSegments(compileRoute('/tour/:id?/:n?'), ['tour', 'start', '2']), { id: 'start', n: '2' });
  assert.equal(matchSegments(compileRoute('/tour/:id?/:n?'), ['tour', 'a', 'b', 'c']), null);
  assert.deepEqual(matchSegments(compileRoute('/'), []), {});
  assert.equal(matchSegments(compileRoute('/'), ['x']), null);
  assert.deepEqual(matchSegments(compileRoute('/f/*rest'), ['f', 'a', 'b']), { rest: 'a/b' });
});

test('matchRoute: first match wins and returns params', () => {
  const routes = [{ name: 'a', path: '/' }, { name: 'sym', path: '/symbol/:name' }, { name: 'deps', path: '/deps/:tab?' }];
  assert.equal(matchRoute(routes, ['symbol', 'X']).route.name, 'sym');
  assert.deepEqual(matchRoute(routes, ['deps']).params, {});
  assert.equal(matchRoute(routes, ['nope']), null);
});

// ---- the router against a fake browser history ------------------------------------------------

function fakeWindow(startHash = '') {
  const entries = [{ hash: startHash, state: null }];
  let i = 0;
  const handlers = {};
  const win = {
    location: { get hash() { return entries[i].hash; }, set hash(v) { entries.splice(i + 1); entries.push({ hash: v, state: null }); i += 1; win.fire('hashchange'); } },
    history: {
      get state() { return entries[i].state; },
      replaceState(state, _t, url) { entries[i].state = state; if (url !== undefined) entries[i].hash = url; },
      back() { if (i > 0) { i -= 1; win.fire('hashchange'); } },
      forward() { if (i < entries.length - 1) { i += 1; win.fire('hashchange'); } },
    },
    addEventListener(t, fn) { handlers[t] = fn; },
    removeEventListener(t) { delete handlers[t]; },
    fire(t) { if (handlers[t]) handlers[t](); },
    entries: () => entries.map((e) => e.hash),
  };
  return win;
}

const TABLE = [{ name: 'overview', path: '/' }, { name: 'graph', path: '/graph' }, { name: 'symbol', path: '/symbol/:name' }];

function setup(start) {
  const win = fakeWindow(start);
  const r = createRouter({ window: win }).register(TABLE);
  const events = [];
  r.subscribe((e) => events.push(e));
  r.start();
  return { win, r, events };
}

test('router: initial event resolves the current hash', () => {
  const { events } = setup('#/graph?lens=folders');
  assert.equal(events.length, 1);
  assert.equal(events[0].type, 'initial');
  assert.equal(events[0].route.name, 'graph');
  assert.deepEqual(events[0].query, { lens: 'folders' });
});

test('router: unknown paths use the not-found route', () => {
  const { events } = setup('#/nope/x');
  assert.equal(events[0].route.name, 'not-found');
});

test('router: navigate pushes; query-only change is not a path change', () => {
  const { r, events, win } = setup('#/graph');
  r.setQuery({ lens: 'impact' });
  const e = events.at(-1);
  assert.equal(e.type, 'push');
  assert.equal(e.pathChanged, false);
  assert.deepEqual(e.query, { lens: 'impact' });
  r.navigate('/symbol/Foo');
  assert.equal(events.at(-1).pathChanged, true);
  assert.deepEqual(events.at(-1).params, { name: 'Foo' });
  assert.deepEqual(win.entries(), ['#/graph', '#/graph?lens=impact', '#/symbol/Foo']);
});

test('router: setQuery merges, removes with null or empty, and replace does not add history', () => {
  const { r, win } = setup('#/graph?lens=folders&sel=a');
  r.setQuery({ sel: null, tab: 'x' }, { replace: true });
  assert.deepEqual(r.current().query, { lens: 'folders', tab: 'x' });
  assert.equal(win.entries().length, 1);
  assert.equal(win.entries()[0], '#/graph?lens=folders&tab=x');
  r.setQuery({ tab: '' }, { replace: true });
  assert.deepEqual(r.current().query, { lens: 'folders' });
});

test('router: Back and Forward reproduce each view exactly', () => {
  const { r, events } = setup('#/');
  r.navigate('/graph', { lens: 'folders' });
  r.setQuery({ lens: 'impact' });
  r.navigate('/symbol/Foo');
  assert.equal(r.canGoBack(), true);
  assert.equal(r.canGoForward(), false);
  r.back();
  let e = events.at(-1);
  assert.equal(e.type, 'traverse');
  assert.equal(e.route.name, 'graph');
  assert.deepEqual(e.query, { lens: 'impact' });
  r.back();
  e = events.at(-1);
  assert.deepEqual(e.query, { lens: 'folders' });
  assert.equal(e.pathChanged, false); // same route, only the query differed
  assert.equal(r.canGoForward(), true);
  r.forward();
  r.forward();
  e = events.at(-1);
  assert.equal(e.route.name, 'symbol');
  assert.equal(r.canGoForward(), false);
});

test('router: navigating after going back drops the forward entries', () => {
  const { r } = setup('#/');
  r.navigate('/graph');
  r.navigate('/symbol/A');
  r.back();
  r.navigate('/symbol/B');
  assert.equal(r.canGoForward(), false);
  assert.equal(r.canGoBack(), true);
});

test('router: navigating to the current URL is a no-op', () => {
  const { r, events } = setup('#/graph');
  const n = events.length;
  r.navigate('/graph');
  assert.equal(events.length, n);
});
