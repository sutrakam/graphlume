import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  ask, dataOf, describeError, capabilities, normalizeCapabilities, resetCapabilities, newRouteScope, hasTool, hasPhase, writesEnabled,
  ToolNotRegisteredError, NetworkError, ApiError, isAbort, NO_CAPABILITIES, resetAnswers,
} from '../../../internal/studio/assets/core/api.js';

const json = (status, body) => ({ status, ok: status >= 200 && status < 300, text: async () => (typeof body === 'string' ? body : JSON.stringify(body)) });

function mockFetch(handler) {
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, init }); return handler(url, init, calls.length); };
  return calls;
}

beforeEach(() => { resetCapabilities(); resetAnswers(); newRouteScope(); });

/** A response the Studio server marks as kept, under revision `rev`. */
const kept = (body, rev = 'r1', how = 'miss') => ({
  ...json(200, body), headers: { get: (n) => ({ 'x-studio-cache': how, 'x-studio-revision': rev })[n.toLowerCase()] ?? null },
});

test('ask posts JSON to /api/v1/tools/<name> and returns the envelope', async () => {
  const calls = mockFetch(() => json(200, { tool: 'definition', text: 'hi', result: { name: 'Capture' }, is_error: false }));
  const out = await ask('definition', { name: 'Capture' });
  assert.equal(calls[0].url, '/api/v1/tools/definition');
  assert.equal(calls[0].init.method, 'POST');
  assert.equal(calls[0].init.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(calls[0].init.body), { name: 'Capture' });
  assert.deepEqual(out, { tool: 'definition', text: 'hi', result: { name: 'Capture' }, is_error: false });
});

test('ask fills missing envelope fields and encodes the tool name', async () => {
  const calls = mockFetch(() => json(200, { text: 'only text' }));
  const out = await ask('a b');
  assert.equal(calls[0].url, '/api/v1/tools/a%20b');
  assert.equal(out.tool, 'a b');
  assert.equal(out.result, undefined);
  assert.equal(out.is_error, false);
  assert.equal(JSON.parse(calls[0].init.body) !== null, true);
});

test('404 maps to ToolNotRegisteredError carrying tool and args', async () => {
  mockFetch(() => json(404, { error: 'tool not registered' }));
  await assert.rejects(() => ask('busfactor', { path: 'x' }), (e) => {
    assert.ok(e instanceof ToolNotRegisteredError);
    assert.equal(e.tool, 'busfactor');
    assert.deepEqual(e.args, { path: 'x' });
    assert.equal(e.status, 404);
    return true;
  });
});

test('other non-2xx answers map to ApiError with the server message', async () => {
  mockFetch(() => json(500, { error: 'boom' }));
  await assert.rejects(() => ask('callers', {}), (e) => e instanceof ApiError && e.message === 'boom' && e.status === 500);
});

test('a network failure is retried once, then becomes NetworkError', async () => {
  const calls = mockFetch(() => { throw new TypeError('Failed to fetch'); });
  await assert.rejects(() => ask('x', {}, { retryDelay: 0 }), (e) => e instanceof NetworkError && e.cause instanceof TypeError);
  assert.equal(calls.length, 2);
});

test('the retry can succeed', async () => {
  mockFetch((_u, _i, n) => { if (n === 1) throw new TypeError('Failed to fetch'); return json(200, { text: 'ok' }); });
  const out = await ask('x', {}, { retryDelay: 0 });
  assert.equal(out.text, 'ok');
});

test('retries: 0 disables the retry; 404 and 500 are never retried', async () => {
  let calls = mockFetch(() => { throw new TypeError('x'); });
  await assert.rejects(() => ask('x', {}, { retries: 0 }), NetworkError);
  assert.equal(calls.length, 1);
  calls = mockFetch(() => json(500, {}));
  await assert.rejects(() => ask('x', {}), ApiError);
  assert.equal(calls.length, 1);
});

test('an explicit signal aborts the request and the error is an abort, not a NetworkError', async () => {
  mockFetch((_u, init) => new Promise((_res, rej) => init.signal.addEventListener('abort', () => rej(new DOMException('Aborted', 'AbortError')))));
  const c = new AbortController();
  const p = ask('x', {}, { signal: c.signal });
  c.abort();
  await assert.rejects(p, (e) => isAbort(e) && !(e instanceof NetworkError));
});

test('changing route cancels in-flight requests', async () => {
  mockFetch((_u, init) => new Promise((_res, rej) => init.signal.addEventListener('abort', () => rej(new DOMException('Aborted', 'AbortError')))));
  const p = ask('slow', {});
  newRouteScope();
  await assert.rejects(p, isAbort);
});

test('a request started after the route changed is not cancelled by the old scope', async () => {
  newRouteScope();
  mockFetch(() => json(200, { text: 'fine' }));
  const out = await ask('x', {});
  assert.equal(out.text, 'fine');
});

test('strict turns is_error into ApiError; default returns it', async () => {
  mockFetch(() => json(200, { tool: 't', text: 'bad input', is_error: true }));
  assert.equal((await ask('t', {})).is_error, true);
  await assert.rejects(() => ask('t', {}, { strict: true }), (e) => e instanceof ApiError && e.message === 'bad input');
});

test('dataOf prefers result, then parsed text, then text', () => {
  assert.deepEqual(dataOf({ result: { a: 1 }, text: '{"a":2}' }), { a: 1 });
  assert.deepEqual(dataOf({ text: '{"a":2}' }), { a: 2 });
  assert.equal(dataOf({ text: 'plain words' }), 'plain words');
  assert.equal(dataOf(null), undefined);
});

test('describeError gives plain words per error type', () => {
  assert.equal(describeError(new ToolNotRegisteredError('x')).title, 'Not available on this server');
  assert.match(describeError(new NetworkError('x')).title, /reach/);
  assert.equal(describeError(new ApiError('nope')).text, 'nope');
  assert.equal(describeError(new Error('odd')).text, 'odd');
});

test('capabilities: normalises shapes, is cached, and fails soft', async () => {
  const calls = mockFetch(() => json(200, { tools: ['definition', { name: 'callers' }], writes: true, phases: ['structure', 'store'] }));
  const a = await capabilities();
  const b = await capabilities();
  assert.equal(calls.length, 1);
  assert.equal(a, b);
  assert.deepEqual(a.tools, ['definition', 'callers']);
  assert.ok(hasTool(a, 'callers') && !hasTool(a, 'nope'));
  assert.ok(hasPhase(a, 'structure') && !hasPhase(a, 'events'));
  assert.ok(writesEnabled(a));
  assert.equal(a.ok, true);
});

test('capabilities: object-shaped tools and phases; refresh refetches', async () => {
  const caps = normalizeCapabilities({ tools: { a: true, b: false }, phases: { structure: true, events: false }, writes_enabled: 1 });
  assert.deepEqual(caps.tools, ['a']);
  assert.deepEqual(caps.phases, { structure: true, events: false });
  assert.equal(caps.writes, true);
  const calls = mockFetch(() => json(200, { tools: [] }));
  await capabilities();
  await capabilities({ refresh: true });
  assert.equal(calls.length, 2);
});

test('capabilities: a failing probe resolves to an empty, writes-off set', async () => {
  mockFetch(() => { throw new TypeError('Failed to fetch'); });
  const c = await capabilities();
  assert.equal(c.ok, false);
  assert.deepEqual(c.tools, []);
  assert.equal(c.writes, false);
  resetCapabilities();
  mockFetch(() => json(404, 'not found'));
  assert.equal((await capabilities()).ok, false);
  assert.equal(NO_CAPABILITIES.writes, false);
  assert.equal(writesEnabled(NO_CAPABILITIES), false);
});

test('detached: a route change does not cancel it, an explicit signal still does', async () => {
  // A tool the server does not keep, so nothing outlives its callers.
  const hang = () => mockFetch((_u, init) => new Promise((_res, rej) => init.signal.addEventListener('abort', () => rej(new DOMException('Aborted', 'AbortError')))));
  hang();
  const detached = ask('search', { q: 1 }, { detached: true });
  newRouteScope();
  let settled = false;
  detached.then(() => { settled = true; }, () => { settled = true; });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(settled, false, 'the route scope must not reach a detached request');
  const attached = ask('search', { q: 2 });
  newRouteScope();
  await assert.rejects(attached, isAbort, 'an attached request is cancelled by the route change');
  const c = new AbortController();
  const own = ask('search', { q: 3 }, { detached: true, signal: c.signal });
  c.abort();
  await assert.rejects(own, isAbort);
});

test('identical requests in flight share one fetch', async () => {
  const pending = [];
  const release = () => pending.forEach((r) => r(json(200, { text: 'one' })));
  const calls = mockFetch(() => new Promise((r) => { pending.push(r); }));
  const a = ask('overview', {});
  const b = ask('overview', {});
  const c = ask('overview', { x: 1 });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(calls.length, 2, 'two distinct requests, not three');
  release();
  assert.equal((await a).text, 'one');
  assert.equal((await b).text, 'one');
  await c;
});

test('a kept answer is reused while the revision holds, and asked again when it moves', async () => {
  let rev = 'r1';
  const calls = mockFetch((url) => (url.endsWith('/studio/revision') ? json(200, { revision: rev }) : kept({ text: 'answer ' + rev }, rev)));
  const tools = () => calls.filter((c) => c.url.startsWith('/api/v1/tools/')).length;
  assert.equal((await ask('coverage', {})).text, 'answer r1');
  newRouteScope();
  assert.equal((await ask('coverage', {})).text, 'answer r1');
  assert.equal(tools(), 1, 'the second visit is answered from memory');
  rev = 'r2';
  newRouteScope();
  assert.equal((await ask('coverage', {})).text, 'answer r2', 'a re-index is never answered from before it');
  assert.equal(tools(), 2);
  assert.equal((await ask('coverage', {}, { fresh: true })).text, 'answer r2');
  assert.equal(tools(), 3, 'fresh asks the tool again');
  assert.equal(calls.at(-1).init.headers['Cache-Control'], 'no-cache');
});

test('answers the server does not keep, and tool errors, are not remembered', async () => {
  const calls = mockFetch((url) => (url.endsWith('/studio/revision') ? json(200, { revision: 'r1' })
    : url.endsWith('/bad') ? kept({ text: 'no', is_error: true }) : json(200, { text: 'plain' })));
  await ask('coverage', {});
  await ask('coverage', {});
  await ask('bad', {});
  await ask('bad', {});
  assert.equal(calls.filter((c) => c.url.startsWith('/api/v1/tools/')).length, 4);
});

test('leaving a screen keeps a kept tool running (no failed request) and aborts any other', async () => {
  const signals = {};
  mockFetch((url, init) => { signals[url] = init.signal; return new Promise(() => {}); });
  const a = ask('adr', {});
  const b = ask('search', { q: 'x' });
  newRouteScope();
  await assert.rejects(a, isAbort);
  await assert.rejects(b, isAbort);
  assert.equal(signals['/api/v1/tools/adr'].aborted, false, 'the server keeps adr: its fetch finishes and fills the cache');
  assert.equal(signals['/api/v1/tools/search'].aborted, true);
});

test('asking again right after leaving gets a new request, not the aborted one', async () => {
  let n = 0;
  mockFetch((_u, init) => { n += 1; const mine = n; return new Promise((res, rej) => {
    init.signal.addEventListener('abort', () => rej(new DOMException('Aborted', 'AbortError')));
    if (mine === 2) res(json(200, { text: 'second' }));
  }); });
  const c = new AbortController();
  const first = ask('search', { query: 'cap' }, { signal: c.signal });
  c.abort();
  await assert.rejects(first, isAbort);
  const again = await ask('search', { query: 'cap' });
  assert.equal(again.text, 'second');
});
