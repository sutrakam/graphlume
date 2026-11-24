// Unit tests for the Routes and data parsers. Samples are answers captured from the synthetic fixture only.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as D from '../../../internal/studio/assets/screens/data/parse.js';
import * as P from '../../../internal/studio/assets/screens/symbol/parse.js';

const endpoints = { result: {
  items: [
    { kind: 'endpoint', line: 22, name: 'POST /v1/payments/{id}/capture', path: 'services/checkout-api/internal/api/routes.go', why: 'handler: Serve' },
    { kind: 'endpoint', line: 24, name: 'GET /healthz', path: 'services/checkout-api/internal/api/routes.go', why: 'handler: Health' },
    { kind: 'endpoint', line: 25, name: 'ANY /admin/', path: 'services/checkout-api/internal/api/routes.go', why: "no handler recorded: the route is real, but the framework's syntax did not name the function" },
    { kind: 'endpoint', line: 16, name: 'GET /healthz', path: 'services/notify/cmd/notify/main.go', why: 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' },
    { kind: 'endpoint', line: 25, name: 'GET /v1/entries/{id}', path: 'services/ledger/cmd/ledger/main.go', why: 'handler: Entries (services/ledger/ledger/http.go)' },
  ],
  notes: ['5 endpoint(s) have no handler recorded.'],
  summary: '12 endpoint(s). Discovery covers spring, go-http.',
} };

const tables = { result: { items: [
  { kind: 'table', name: 'payments', why: '4 read(s), 3 write(s); declared in this repository' },
  { kind: 'table', name: 'ledger_entries', why: '2 read(s), 2 write(s); declared in this repository' },
  { kind: 'table', name: 'orders', why: '1 read(s), 0 write(s); not declared by any migration here' },
  { kind: 'table', name: 'odd', why: 'something else entirely' },
] } };

const HANDLERS = `Query returned 2 row(s):

| ename | epath | eline | hname | hpath | hline | conf |
|---|---|---|---|---|---|---|
| POST /v1/payments/{id}/capture | services/checkout-api/internal/api/routes.go | 22 | Health.Serve | services/checkout-api/internal/api/routes.go | 33 | high |
| GET /v1/entries/{id} | services/ledger/cmd/ledger/main.go | 25 | Handler.Entries | services/ledger/ledger/http.go | 12 | medium |
`;
const COUNTS = `Query returned 2 row(s):

| ename | epath | eline | ntables |
|---|---|---|---|
| POST /v1/payments/{id}/capture | services/checkout-api/internal/api/routes.go | 22 | 0 |
| GET /v1/entries/{id} | services/ledger/cmd/ledger/main.go | 25 | 1 |
`;
// events tool answer (captured from the synthetic fixture; one consumer's grade lowered to test the weakest-grade rule)
const EVENTS = { result: { matched: 2, total: 2, note: 'Topics are recognised from broker client calls.', topics: [
  { topic: 'payment.captured', broker: 'kafka', fqn: 'event:kafka:payment.captured',
    producers: [{ confidence: 'high', file_path: 'services/checkout-api/internal/payments/notifier.go', line: 20, symbol_fqn: 'services/checkout-api/internal/payments/notifier.go:NewNotifier', symbol_name: 'NewNotifier' }],
    consumers: [
      { confidence: 'high', file_path: 'services/ledger/ledger/consumer.go', line: 23, symbol_fqn: 'services/ledger/ledger/consumer.go:Consumer.Run', symbol_name: 'Run' },
      { confidence: 'low', file_path: 'services/notify/notify/consume.go', line: 39, symbol_fqn: 'services/notify/notify/consume.go:Consumer.Run', symbol_name: 'Run' },
    ] },
  { topic: 'payment.refunded', broker: 'kafka', fqn: 'event:kafka:payment.refunded',
    producers: [{ confidence: 'high', file_path: 'services/checkout-api/internal/payments/notifier.go', line: 23, symbol_fqn: 'services/checkout-api/internal/payments/notifier.go:NewNotifier', symbol_name: 'NewNotifier' }] },
] } };

test('parseEndpoints reads method, route, handler hints and the tool notes', () => {
  const e = D.parseEndpoints(endpoints);
  assert.equal(e.rows.length, 5);
  assert.deepEqual(e.rows.map((r) => [r.method, r.route]), [['POST', '/v1/payments/{id}/capture'], ['GET', '/healthz'], ['ANY', '/admin/'], ['GET', '/healthz'], ['GET', '/v1/entries/{id}']]);
  assert.equal(e.rows[0].handlerName, 'Serve');
  assert.equal(e.rows[2].noHandler, true);
  assert.equal(e.rows[4].handlerName, 'Entries');
  assert.deepEqual(e.notes, ['5 endpoint(s) have no handler recorded.']);
  assert.equal(new Set(e.rows.map((r) => r.key)).size, 5, 'two services serving GET /healthz keep distinct keys');
  assert.deepEqual(D.parseEndpoints({}).rows, []);
});

test('a list the tool cut keeps its true total and says why', () => {
  const cut = { result: { items: endpoints.result.items, truncated: true, omitted: 2316, truncated_reason: 'capped at 50 rows', notes: [], summary: 'INCOMPLETE: 2316 result(s) were cut from this answer. 2366 endpoint(s).' } };
  const e = D.parseEndpoints(cut);
  assert.deepEqual([e.rows.length, e.total, e.truncated, e.reason], [5, 2321, true, 'capped at 50 rows']);
  const t = D.parseTables({ result: { items: tables.result.items, truncated: true, omitted: 1186 } });
  assert.deepEqual([t.rows.length, t.total, t.truncated], [4, 1190, true]);
  assert.deepEqual([D.parseEndpoints(endpoints).total, D.parseEndpoints(endpoints).truncated], [5, false]);
  assert.deepEqual([D.parseTables(tables).total, D.parseTables(tables).truncated], [4, false]);
});

test('routeKey and splitRouteKey are inverses, including names with spaces and braces', () => {
  const r = D.parseEndpoints(endpoints).rows[0];
  assert.equal(r.key, 'POST /v1/payments/{id}/capture @ services/checkout-api/internal/api/routes.go:22');
  assert.deepEqual(D.splitRouteKey(r.key), { name: 'POST /v1/payments/{id}/capture', path: 'services/checkout-api/internal/api/routes.go', line: 22 });
  assert.equal(D.splitRouteKey('nonsense'), null);
});

test('route keys survive the URL', async () => {
  const { formatHash, parseHash } = await import('../../../internal/studio/assets/core/router.js');
  const key = D.parseEndpoints(endpoints).rows[0].key;
  const href = D.dataHref('routes', { sel: key, q: 'a&b=c' });
  const back = parseHash(href);
  assert.equal(back.query.sel, key);
  assert.equal(back.query.q, 'a&b=c');
  assert.equal(formatHash('/data', {}), '#/data');
  assert.equal(D.dataHref('tables'), '#/data?tab=tables');
  assert.equal(D.dataHref('routes'), '#/data');
});

test('splitRoute and methodsOf', () => {
  assert.deepEqual(D.splitRoute('get /x'), { method: 'GET', route: '/x' });
  assert.deepEqual(D.splitRoute('/just/a/path'), { method: '', route: '/just/a/path' });
  assert.deepEqual(D.splitRoute('FETCH /x'), { method: '', route: 'FETCH /x' });
  assert.deepEqual(D.methodsOf(D.parseEndpoints(endpoints).rows), ['GET', 'POST', 'ANY']);
  assert.deepEqual(D.methodsOf([]), []);
});

test('filterRows matches text case-insensitively and by method', () => {
  const rows = D.parseEndpoints(endpoints).rows;
  assert.equal(D.filterRows(rows, {}).length, 5);
  assert.equal(D.filterRows(rows, { q: 'HEALTHZ' }).length, 2);
  assert.equal(D.filterRows(rows, { method: 'GET' }).length, 3);
  assert.equal(D.filterRows(rows, { method: 'GET', q: 'entries' }).length, 1);
  assert.equal(D.filterRows(rows, { q: 'nothing like this' }).length, 0);
  assert.equal(D.filterRows(rows, { q: '  ' }).length, 5);
});

test('pageSlice clamps the page and the footer text says which rows are shown', () => {
  const rows = Array.from({ length: 60 }, (_, i) => i);
  const p1 = D.pageSlice(rows, 1);
  assert.deepEqual([p1.page, p1.pages, p1.from, p1.to, p1.total, p1.rows.length], [1, 3, 1, 25, 60, 25]);
  assert.equal(D.showingText(p1), 'Showing 25 of 60');
  const p3 = D.pageSlice(rows, 3);
  assert.equal(D.showingText(p3), 'Showing 51–60 of 60');
  assert.deepEqual([p3.from, p3.to, p3.rows.length], [51, 60, 10]);
  assert.equal(D.pageSlice(rows, 99).page, 3);
  assert.equal(D.pageSlice(rows, 'x').page, 1);
  const none = D.pageSlice([], 1);
  assert.equal(D.showingText(none), 'Showing 0 of 0');
  assert.equal(D.showingText(D.pageSlice(Array.from({ length: 1234 }, (_, i) => i), 1)), 'Showing 25 of 1,234');
});

test('parseTables reads the read and write counts and whether it is declared here', () => {
  const t = D.parseTables(tables);
  assert.deepEqual(t.rows.map((r) => [r.name, r.reads, r.writes, r.declared]), [['payments', 4, 3, true], ['ledger_entries', 2, 2, true], ['orders', 1, 0, false], ['odd', null, null, null]]);
});

test('parseHandlers and parseTableCounts are keyed by route key', () => {
  const rows = D.parseEndpoints(endpoints).rows;
  const hs = D.parseHandlers(HANDLERS);
  assert.deepEqual(hs.get(rows[0].key), { name: 'Health.Serve', path: 'services/checkout-api/internal/api/routes.go', line: 33, grade: 'high' });
  assert.equal(hs.get(rows[4].key).grade, 'medium');
  assert.equal(hs.get(rows[1].key), undefined);
  const cs = D.parseTableCounts(COUNTS);
  assert.equal(cs.get(rows[0].key), 0);
  assert.equal(cs.get(rows[4].key), 1);
  assert.equal(D.parseHandlers('error_code: bad_request').size, 0);
});

test('the route queries quote every name and path and cover each row', () => {
  const rows = D.parseEndpoints(endpoints).rows.slice(0, 2);
  const sql = D.handlersSql(rows);
  assert.ok(sql.includes('ep.name = ' + P.sqlQuote('POST /v1/payments/{id}/capture')));
  assert.equal((sql.match(/ep\.name = /g) || []).length, 2);
  const tricky = D.handlersSql([{ name: "GET /it's", path: "a'b.go", line: '5; DROP' }]);
  assert.ok(tricky.includes(P.sqlQuote("GET /it's")) && tricky.includes(P.sqlQuote("a'b.go")) && !/DROP/.test(tricky));
  // route names such as "DELETE /v1/x" would trip the graph tool's keyword guard if written as text
  const verbs = D.handlersSql([{ name: 'DELETE /v1/x', path: 'api/update and create things.go', line: 1 }]);
  for (const w of ['INSERT ', 'UPDATE ', 'DELETE ', 'CREATE ', 'REPLACE ']) assert.ok(!verbs.toUpperCase().includes(w), w);
  for (const q of [D.routeTableCountsSql(rows), D.routeConsumersSql({ name: 'DELETE /a', path: 'p', line: 1 })]) for (const w of ['INSERT ', 'UPDATE ', 'DELETE ', 'DROP ', 'CREATE ', 'REPLACE ']) assert.ok(!q.toUpperCase().includes(w), w);
  assert.ok(/WHERE ep.kind = 'endpoint' AND \(0\)/.test(D.handlersSql([])), 'no rows matches nothing');
  assert.ok(D.routeTableCountsSql(rows).startsWith('WITH RECURSIVE'));
  assert.ok(D.routeConsumersSql(rows[0]).includes("e.kind = 'CONSUMES'"));
});

test('parseConsumers reads who calls a route from another service', () => {
  const text = `Query returned 1 row(s):

| who | path | line | conf | efile | eline |
|---|---|---|---|---|---|
| BillingClient.Get | apps/billing-web/src/clients/payments.ts | 16 | low | apps/billing-web/src/clients/payments.ts | 17 |
`;
  assert.deepEqual(D.parseConsumers(text), [{ name: 'BillingClient.Get', path: 'apps/billing-web/src/clients/payments.ts', line: 16, grade: 'low', at: 'apps/billing-web/src/clients/payments.ts:17' }]);
});

test('parseEvents reads the events tool: topics, broker, senders and listeners, weakest grade', () => {
  const { events, total, note } = D.parseEvents(EVENTS);
  assert.equal(total, 2);
  assert.ok(note.length > 0);
  assert.deepEqual(events.map((e) => [e.name, e.broker, e.senders.length, e.listeners.length, e.grade]), [['payment.captured', 'kafka', 1, 2, 'low'], ['payment.refunded', 'kafka', 1, 0, 'high']]);
  assert.deepEqual(events[0].listeners[0], { name: 'Consumer.Run', path: 'services/ledger/ledger/consumer.go', line: 23, grade: 'high', at: 'services/ledger/ledger/consumer.go:23' });
  const lonely = D.parseEvents({ result: { topics: [{ topic: 'lonely', broker: 'sqs' }] } });
  assert.deepEqual(lonely.events.map((e) => [e.name, e.senders.length, e.listeners.length, e.grade]), [['lonely', 0, 0, '']]);
  assert.deepEqual(D.parseEvents({}).events, []);
});

test('listPage reads the server page; pageArgs and serverSlice ask for and count one page', () => {
  const paged = D.parseEndpoints({ result: { items: endpoints.result.items.slice(0, 2), page: { limit: 2, offset: 2, returned: 2, total: 12, next_offset: 4 }, truncated: true, omitted: { count: 10 } } });
  assert.deepEqual([paged.total, paged.offset, paged.nextOffset, paged.paged, paged.truncated], [12, 2, 4, true, false]);
  const last = D.parseTables({ result: { items: tables.result.items, page: { limit: 25, offset: 0, returned: 4, total: 4 } } });
  assert.deepEqual([last.total, last.nextOffset, last.paged], [4, null, true]);
  assert.deepEqual(D.pageArgs({ page: 3, q: ' pay ', within: 'services/' }), { limit: 25, offset: 50, query: 'pay', within: 'services/' });
  assert.deepEqual(D.pageArgs({}), { limit: 25, offset: 0 });
  const s2 = D.serverSlice({ offset: 25, total: 60 }, 25);
  assert.deepEqual(s2, { page: 2, pages: 3, from: 26, to: 50, total: 60 });
  assert.equal(D.showingText(s2), 'Showing 26–50 of 60');
  assert.equal(D.showingText(D.serverSlice({ offset: 0, total: 12 }, 12)), 'Showing 12 of 12');
});

test('parseConfigList reads every key with its status, readers and where it is declared or read', () => {
  const list = D.parseConfigList({ result: { items: [
    { kind: 'config_key', line: 79, name: 'LEDGER_FAST_PATH', path: 'services/checkout-api/internal/payments/service.go', why: 'undeclared: 1 read(s), declared nowhere; read at services/checkout-api/internal/payments/service.go:79' },
    { kind: 'config_key', line: 7, name: 'AUDIT_SAMPLE_RATE', path: 'config/prod.yml', why: 'unread: declared in config/prod.yml:7, read by no code this scan recognises' },
    { kind: 'config_key', line: 3, name: 'DATABASE_URL', path: 'config/prod.yml', why: 'declared: 3 read(s); declared in config/prod.yml:3' },
    { kind: 'config_key', line: 19, name: 'policy', path: '.graphlume.yml', why: 'declared: declared in .graphlume.yml:19, read by graphlume rather than by code' },
  ], page: { limit: 25, offset: 0, returned: 4, total: 46, next_offset: 25 } } });
  assert.deepEqual(list.rows.map((r) => [r.key, r.status, r.readers, r.byTool, r.declared && r.declared.line, r.readAt && r.readAt.line]), [
    ['LEDGER_FAST_PATH', 'undeclared', 1, false, null, 79],
    ['AUDIT_SAMPLE_RATE', 'unread', 0, false, 7, null],
    ['DATABASE_URL', 'declared', 3, false, 3, null],
    ['policy', 'declared', null, true, 19, null],
  ]);
  assert.deepEqual([list.total, list.nextOffset], [46, 25]);
});

test('parseReferences splits writers, readers and the rest and keeps paging', () => {
  const r = D.parseReferences({ result: {
    items: [
      { confidence: 'high', kind: 'depends_on', line: 10, name: 'payments_status_idx', path: 'db/migrations/001_payments.sql', why: 'CREATE (literal SQL)' },
      { confidence: 'high', kind: 'writes', line: 25, name: 'CaptureHandler.Serve', path: 'services/checkout-api/internal/api/capture.go', why: 'UPDATE (literal SQL)' },
      { confidence: 'high', kind: 'reads', line: 20, name: 'RefundHandler.Serve', path: 'services/checkout-api/internal/api/refund.go', why: 'SELECT (literal SQL)' },
      { confidence: 'high', kind: 'configured_by', line: 26, name: 'main', path: 'services/checkout-api/cmd/checkout-api/main.go', why: 'env lookup' },
    ],
    page: { limit: 25, offset: 0, returned: 4, total: 8 }, reliability: { level: 'incomplete', lead: 'one is missing' }, notes: ['n1'],
  } });
  assert.deepEqual([r.writers.length, r.readers.length, r.others.length], [1, 2, 1]);
  assert.equal(r.page.total, 8);
  assert.equal(r.rel.lead, 'one is missing');
  assert.equal(r.writers[0].grade, 'high');
});

test('parseConfigKey tells declared, unread, undeclared and unknown apart', () => {
  const declared = D.parseConfigKey({ result: { items: [{ kind: 'config_key', line: 3, name: 'DATABASE_URL', path: 'config/prod.yml', why: '3 reader(s); declared at config/prod.yml:3' }], summary: 'DATABASE_URL: 3 reader(s), declared at config/prod.yml:3.' } }, 'DATABASE_URL');
  assert.deepEqual([declared.status, declared.readers, declared.declared], ['declared', 3, { path: 'config/prod.yml', line: 3 }]);
  const unread = D.parseConfigKey({ result: { items: [{ kind: 'config_key', line: 7, name: 'AUDIT_SAMPLE_RATE', path: 'config/prod.yml', why: '0 reader(s); declared at config/prod.yml:7' }], notes: ['Declared and never read by any code this scan recognises.'] } }, 'AUDIT_SAMPLE_RATE');
  assert.deepEqual([unread.status, unread.readers], ['unread', 0]);
  assert.equal(unread.notes.length, 1);
  const undeclared = D.parseConfigKey({ result: { items: [{ kind: 'config_key', line: 79, name: 'LEDGER_FAST_PATH', path: 'services/checkout-api/internal/payments/service.go', why: '1 reader(s); not declared anywhere in this repository' }] } }, 'LEDGER_FAST_PATH');
  assert.deepEqual([undeclared.status, undeclared.readers, undeclared.declared], ['undeclared', 1, null]);
  const missing = D.parseConfigKey({ result: { summary: 'No configuration key named "NOPE_X".' } }, 'NOPE_X');
  assert.deepEqual([missing.found, missing.status, missing.readers], [false, 'unknown', null]);
});

test('configStatus: only declared-and-read is fine, everything else is a mismatch worth a look', () => {
  assert.deepEqual(D.configStatus('declared'), { word: 'Declared', tone: 'ok' });
  assert.deepEqual(D.configStatus('undeclared'), { word: 'Mismatch', tone: 'warn' });
  assert.deepEqual(D.configStatus('unread'), { word: 'Mismatch', tone: 'warn' });
  assert.deepEqual(D.configStatus('unknown'), { word: 'Not found', tone: 'default' });
  for (const s of ['declared', 'undeclared', 'unread', 'unknown']) assert.ok(D.configMeaning(s).length > 10);
});

test('CSV: quoting, and formulas are neutralised', () => {
  assert.equal(D.csvCell('plain'), 'plain');
  assert.equal(D.csvCell('a,b'), '"a,b"');
  assert.equal(D.csvCell('say "hi"'), '"say ""hi"""');
  assert.equal(D.csvCell('=1+1'), "'=1+1");
  assert.equal(D.csvCell('@SUM(A1)'), "'@SUM(A1)");
  assert.equal(D.csvCell(null), '');
  assert.equal(D.csvCell(0), '0');
  assert.equal(D.toCsv(['a', 'b'], [[1, 'x,y'], ['', 2]]), 'a,b\r\n1,"x,y"\r\n,2\r\n');
});

test('pageArgs sends the method as a real filter, upper-cased (g2 F05)', () => {
  assert.deepEqual(D.pageArgs({ page: 2, size: 25, q: 'orders', method: 'patch', within: 'services/' }), { limit: 25, offset: 25, query: 'orders', within: 'services/', method: 'PATCH' });
  assert.equal('method' in D.pageArgs({}), false);
});

test('readAllPages reads every row once, fills gaps left by short pages, reports progress and can be cancelled (g2 F06)', async () => {
  const total = 1003;
  const all = Array.from({ length: total }, (_, i) => i);
  // a server that caps each answer at 120 rows, but now and then returns fewer (a size cap)
  const fetchPage = async (offset) => {
    const n = offset % 7 === 3 ? 50 : 120;
    return { rows: all.slice(offset, offset + n), total, paged: true };
  };
  const seen = [];
  const got = await D.readAllPages(fetchPage, { onProgress: (d, t) => seen.push([d, t]), concurrency: 3 });
  assert.deepEqual(got.rows, all);
  assert.equal(got.total, total);
  assert.deepEqual(seen[seen.length - 1], [total, total]);
  assert.ok(seen.every(([d], i) => i === 0 || d >= seen[i - 1][0]), 'progress only grows');
  const c = new AbortController();
  let calls = 0;
  await assert.rejects(D.readAllPages(async (o) => { calls += 1; if (calls === 2) c.abort(); return fetchPage(o); }, { signal: c.signal, concurrency: 1 }), (e) => e.name === 'AbortError');
  assert.ok(calls < 4, 'stops soon after the cancel');
  // a list that fits one page needs one call
  let one = 0;
  const small = await D.readAllPages(async () => { one += 1; return { rows: [1, 2], total: 2, paged: true }; });
  assert.deepEqual(small.rows, [1, 2]);
  assert.equal(one, 1);
});

test('noMatchText names what is filtering and the fix (g2 F22)', () => {
  assert.equal(D.noMatchText('routes', { text: 'zzq' }), 'No route has “zzq” in its path or handler. To see more, try a shorter part of the name.');
  assert.equal(D.noMatchText('routes', { method: 'PATCH' }), 'No PATCH route found. To see more, pick All methods.');
  assert.match(D.noMatchText('routes', { method: 'GET', text: 'x', within: 'services/a' }), /^No GET route under services\/a has “x”.*shorter part of the name, or pick All methods\.$/);
  assert.match(D.noMatchText('config', { text: 'X' }), /Look up/);
  assert.doesNotMatch(D.noMatchText('tables', { text: 'x' }), /method/);
});
