// Parsers and queries of the search and commands overlay. Samples come from the PUBLIC fixture workspace.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { escapeLike, symbolSql, filesSql, displayName, kindBadge, parseSymbolRows, parseFileRows, matches, parseRoutes, parseTables, parseTextHits, parsePreview } from '../../../internal/studio/assets/screens/palette-data/parse.js';

const SYMBOLS = 'Query returned 3 row(s):\n\n| name | fqn | kind | path | line | signature | doc |\n|---|---|---|---|---|---|---|\n| Capture | apps/billing-web/src/clients/payments.ts:BillingClient.Capture | method | apps/billing-web/src/clients/payments.ts | 22 | NULL | NULL |\n| Capture | services/checkout-api/internal/payments/service.go:PaymentService.Capture | method | services/checkout-api/internal/payments/service.go | 49 | NULL | NULL |\n| CaptureHandler | services/checkout-api/internal/api/capture.go:CaptureHandler | class | services/checkout-api/internal/api/capture.go | 11 | NULL | NULL |\n';

test('escapeLike: quotes doubled, wildcards and backslashes escaped', () => {
  assert.equal(escapeLike("a'b"), "a''b");
  assert.equal(escapeLike('50%_x\\'), '50\\%\\_x\\\\');
});

test('symbolSql and filesSql keep the person text inside one quoted literal', () => {
  const q = symbolSql("x' OR 1=1 --", 5);
  assert.ok(q.includes("x'' OR 1=1 --"));
  assert.ok(q.startsWith('SELECT s.name AS name'));
  assert.ok(q.endsWith('LIMIT 5'));
  assert.ok(filesSql('capture').includes("LIKE '%capture%' ESCAPE '\\'"));
});

test('displayName: the qualified name without its file; kindBadge', () => {
  assert.equal(displayName('services/x/service.go:PaymentService.Capture', 'Capture'), 'PaymentService.Capture');
  assert.equal(displayName('', 'Capture'), 'Capture');
  assert.equal(kindBadge('method'), 'fn');
  assert.equal(kindBadge('class'), 'T');
  assert.equal(kindBadge('interface'), 'T');
});

test('parseSymbolRows: NULL columns become empty', () => {
  const rows = parseSymbolRows(SYMBOLS);
  assert.equal(rows.length, 3);
  assert.deepEqual(rows[1], { name: 'Capture', fqn: 'services/checkout-api/internal/payments/service.go:PaymentService.Capture', display: 'PaymentService.Capture', kind: 'method', path: 'services/checkout-api/internal/payments/service.go', line: 49, signature: '', doc: '' });
  assert.equal(parseSymbolRows('').length, 0);
});

test('parseFileRows', () => {
  assert.deepEqual(parseFileRows('| path | language |\n|---|---|\n| services/checkout-api/internal/api/capture.go | go |\n'), [{ path: 'services/checkout-api/internal/api/capture.go', language: 'go' }]);
});

test('matches: every word, any case', () => {
  assert.equal(matches('POST /v1/payments/{id}/capture', 'post capture'), true);
  assert.equal(matches('GET /healthz', 'post'), false);
  assert.equal(matches('anything', ''), true);
});

const ENDPOINTS = { result: { items: [
  { kind: 'endpoint', name: 'POST /v1/payments/{id}/capture', path: 'services/checkout-api/internal/api/routes.go', line: 22, why: 'handler: Serve' },
  { kind: 'endpoint', name: 'GET /healthz', path: 'services/checkout-api/internal/api/routes.go', line: 24, why: 'handler: Health' },
  { kind: 'endpoint', name: 'ANY /admin/', path: 'services/checkout-api/internal/api/routes.go', line: 25, why: 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' },
] } };

test('parseRoutes: filtered by the query, handler named when recorded', () => {
  assert.deepEqual(parseRoutes(ENDPOINTS, 'capture'), [{ name: 'POST /v1/payments/{id}/capture', path: 'services/checkout-api/internal/api/routes.go', line: 22, handler: 'Serve', why: 'handler: Serve' }]);
  assert.equal(parseRoutes(ENDPOINTS, 'admin')[0].handler, '');
  assert.equal(parseRoutes(ENDPOINTS, 'zzz').length, 0);
});

test('parseTables and parseTextHits', () => {
  const t = parseTables({ result: { items: [{ kind: 'table', name: 'payments', why: '4 read(s), 3 write(s); declared in this repository' }, { kind: 'table', name: 'ledger_entries', why: '2 read(s), 2 write(s)' }] } }, 'ledg');
  assert.deepEqual(t, [{ name: 'ledger_entries', why: '2 read(s), 2 write(s)' }]);
  assert.deepEqual(parseTextHits({ result: { items: [{ kind: 'file', path: 'services/checkout-api/internal/api/capture.go', why: 'full-text match' }] } }), [{ path: 'services/checkout-api/internal/api/capture.go', why: 'full-text match' }]);
});

test('parsePreview: counts, the strongest callers first, the risk level from the plan', () => {
  const callers = { result: { page: { total: 3 }, items: [{ name: 'TestCapture_Happy', confidence: 'medium' }, { name: 'CaptureHandler.Serve', confidence: 'exact' }, { name: 'RetryWorker.Run', confidence: 'high' }] } };
  const tests = { result: { page: { total: 4 }, items: [] } };
  const plan = { result: { items: [{ kind: 'target', why: 'target symbol to modify (risk score: 60/100, level: high); definition extracted at high confidence' }] } };
  assert.deepEqual(parsePreview(callers, tests, plan), { callers: 3, tests: 4, risk: 'high', evidence: [{ name: 'CaptureHandler.Serve', grade: 'exact' }, { name: 'RetryWorker.Run', grade: 'high' }, { name: 'TestCapture_Happy', grade: 'medium' }] });
});

test('parsePreview: a tool that did not answer leaves its figure out', () => {
  assert.deepEqual(parsePreview(null, null, null), { callers: null, tests: null, risk: '', evidence: [] });
});

// G1-05: search is answered from the name index (a few range scans), not a scan of every name and qualified name.
import { symbolPrefixSql, symbolContainsSql, caseVariants, prefixEnd, mergeSymbolRows } from '../../../internal/studio/assets/screens/palette-data/parse.js';

test('symbolPrefixSql: range scans over the usual spellings, bounded, the person text quoted', () => {
  assert.deepEqual(caseVariants('handl'), ['handl', 'Handl', 'HANDL']);
  assert.equal(prefixEnd('handl'), 'handm');
  const q = symbolPrefixSql("o'k", 8);
  assert.ok(q.includes("name >= 'o''k' AND name < 'o''l'"));
  assert.ok(!/LIKE '%/.test(q), 'no leading-wildcard scan');
  assert.ok(/LIMIT 200\)/.test(q), 'the inner lookup stops');
  assert.ok(q.endsWith('LIMIT 8'));
  assert.equal(symbolPrefixSql('  ', 8), '');
});

test('symbolContainsSql: the name only (the qualified name when the text has a dot), stopped at 400 matches', () => {
  assert.ok(symbolContainsSql('pay').includes("name LIKE '%pay%'"));
  assert.ok(!symbolContainsSql('pay').includes('fqn LIKE'));
  assert.ok(symbolContainsSql('Client.Cap').includes("fqn LIKE '%Client.Cap%'"));
  assert.ok(symbolContainsSql('pay').includes('LIMIT 400)'));
});

test('mergeSymbolRows: prefix rows first, each definition once', () => {
  const a = [{ fqn: 'x:A', path: 'x', line: 1 }];
  const b = [{ fqn: 'x:A', path: 'x', line: 1 }, { fqn: 'y:B', path: 'y', line: 2 }];
  assert.deepEqual(mergeSymbolRows(a, b, 8).map((r) => r.fqn), ['x:A', 'y:B']);
  assert.equal(mergeSymbolRows(b, b, 1).length, 1);
});
