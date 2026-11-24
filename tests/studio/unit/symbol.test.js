// Unit tests for the Symbol screen parsers. Samples are answers captured from the synthetic fixture only.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as P from '../../../internal/studio/assets/screens/symbol/parse.js';

const SVC = 'services/checkout-api/internal/payments/service.go';

const definitionOne = { result: { items: [{ confidence: 'high', excerpt: 'func (s *PaymentService) Capture(ctx context.Context) {', fqn: `${SVC}:PaymentService.Capture`, kind: 'method', line: 49, name: 'Capture', path: SVC, source: 'source_code', why: 'definition' }], summary: 'Capture (method) at ' + SVC + ':49' } };
const definitionNone = { result: { notes: ['The index has no definition under that exact name. Try search for a partial match.'], summary: 'No symbol named "NoSuchThing" in the index.' } };
const definitionMany = { result: { items: [
  { confidence: 'high', fqn: 'services/checkout-api/internal/api/capture.go:CaptureHandler.Serve', kind: 'method', line: 17, name: 'Serve', path: 'services/checkout-api/internal/api/capture.go' },
  { confidence: 'high', fqn: 'services/checkout-api/internal/api/create.go:GetHandler.Serve', kind: 'method', line: 37, name: 'Serve', path: 'services/checkout-api/internal/api/create.go' },
] } };

const callers = { result: {
  items: [
    { confidence: 'exact', kind: 'calls', line: 19, name: 'CaptureHandler.Serve', path: 'services/checkout-api/internal/api/capture.go', source: 'compiler', why: 'written as payments.PaymentService.Capture; go/types (built in)' },
    { confidence: 'exact', kind: 'calls', line: 61, name: 'TestCapture_Happy', path: 'services/checkout-api/internal/payments/service_test.go', source: 'compiler', why: 'written as svc.Capture; go/types (built in)' },
  ],
  notes: ['Interface dispatch: Capture implements Capture (services/checkout-api/internal/worker/retry.go:14), which has 1 recorded caller(s).'],
  page: { limit: 10, offset: 0, returned: 2, total: 12 }, reliability: { level: 'good' },
} };

const testsAnswer = { result: {
  items: [
    { confidence: 'exact', kind: 'test', name: 'TestCapture_Happy', path: 'services/checkout-api/internal/payments/service_test.go', why: 'calls it directly; found by graph, naming_convention, co_location' },
    { confidence: 'exact', kind: 'test', name: 'TestCaptureRoute_201', path: 'services/checkout-api/internal/api/capture_test.go', why: 'reaches it through 3 calls; found by graph' },
    { confidence: 'medium', kind: 'test', name: 'TestRetryWorker_Backoff', path: 'services/checkout-api/internal/worker/retry_test.go', why: 'found by interface_dispatch' },
  ],
  notes: ['11 helper function(s) in test files also reach Capture and are not listed.'],
  page: { limit: 50, offset: 0, returned: 3, total: 3 },
  reliability: { level: 'incomplete', lead: 'main, on the path to it, is named in 4 other place(s) not recorded as calls (it may be passed as a value), so what reaches main is not listed.', reasons: ['INCOMPLETE FOR THIS SYMBOL: ...'] },
} };

const owners = { result: { items: [
  { kind: 'person', name: 'M. Chen', path: 'services/checkout-api/cmd/checkout-api/main.go', why: 'changed 4 of the reached symbol(s) (40%) across 3 file(s), in 2 commit(s), most recently 2026-09-15' },
  { kind: 'person', name: 'A. Rao', path: SVC, why: 'changed 3 of the reached symbol(s) (30%) across 2 file(s), in 2 commit(s), most recently 2026-03-12' },
] } };

const REACHED_TEXT = `Query returned 5 row(s):

| tbl | access | depth | chain | conf | how | visited |
|---|---|---|---|---|---|---|
| idempotency_keys | READS | 3 | PaymentService.Capture > Idempotency.Check > Store.LookupKey > Store.LookupKey [impl] | high | SELECT (literal SQL) | 25 |
| idempotency_keys | WRITES | 3 | PaymentService.Capture > Idempotency.Record > Store.InsertKey > Store.InsertKey [impl] | high | INSERT (literal SQL) | 25 |
| ledger_entries | WRITES | 1 | PaymentService.Capture > Ledger.Post | high | INSERT (literal SQL) | 25 |
| payments | READS | 2 | PaymentService.Capture > Store.Get > Store.Get [impl] | high | SELECT (literal SQL) | 25 |
| payments | WRITES | 2 | PaymentService.Capture > Store.Update > Store.Update [impl] | high | UPDATE (literal SQL) | 25 |
`;

test('symbolHref round-trips names with dots and slashes through the router', async () => {
  const { parseHash } = await import('../../../internal/studio/assets/core/router.js');
  for (const name of ['PaymentService.Capture', 'pkg/sub.Handler.Serve', 'a b?c#d%e', 'POST /v1/x']) {
    const href = P.symbolHref(name, { path: 'a/b c.go', line: 7, tab: 'tests', min: 'high' });
    const parsed = parseHash(href);
    assert.equal(parsed.segments[0], 'symbol');
    assert.equal(parsed.segments[1], name, href);
    assert.equal(parsed.segments.length, 2, 'the name must stay one path segment: ' + href);
    assert.deepEqual(parsed.query, { path: 'a/b c.go', line: '7', tab: 'tests', min: 'high' });
  }
  assert.equal(P.symbolHref('X'), '#/symbol/X');
  assert.equal(P.symbolHref('X', { tab: 'callers', min: 'all' }), '#/symbol/X');
});

test('parseDefinition tells none, one and several apart and qualifies names from the fqn', () => {
  const one = P.parseDefinition(definitionOne);
  assert.equal(one.state, 'one');
  assert.equal(one.defs[0].qualified, 'PaymentService.Capture');
  assert.equal(one.defs[0].name, 'Capture');
  assert.equal(one.defs[0].line, 49);
  assert.equal(one.defs[0].confidence, 'high');
  const none = P.parseDefinition(definitionNone);
  assert.equal(none.state, 'none');
  assert.match(none.note, /no definition under that exact name/);
  const many = P.parseDefinition(definitionMany);
  assert.equal(many.state, 'several');
  assert.deepEqual(many.defs.map((d) => d.qualified), ['CaptureHandler.Serve', 'GetHandler.Serve']);
  assert.equal(P.parseDefinition(undefined).state, 'none');
  assert.equal(P.parseDefinition({ text: 'plain text only' }).state, 'none');
});

test('parseCallers keeps order, grades, paging and verbatim notes', () => {
  const c = P.parseCallers(callers);
  assert.deepEqual(c.rows.map((r) => r.name), ['CaptureHandler.Serve', 'TestCapture_Happy']);
  assert.deepEqual(c.rows.map((r) => r.how), ['Direct call', 'Direct call']);
  assert.equal(c.rows[0].grade, 'exact');
  assert.deepEqual(c.page, { offset: 0, limit: 10, returned: 2, total: 12 });
  assert.equal(c.notes.length, 1);
  assert.equal(c.rel.level, 'good');
  assert.equal(P.isFlagged(c.rel), false);
  assert.equal(c.rows[0].route, false);
});

test('parseCallers without a page object derives one from the rows', () => {
  const c = P.parseCallers({ result: { items: [{ name: 'A', kind: 'calls', confidence: 'weird' }] } });
  assert.deepEqual(c.page, { offset: 0, limit: 1, returned: 1, total: 1 });
  assert.equal(c.rows[0].grade, 'low', 'an unknown grade reads as low, never higher');
  assert.deepEqual(P.parseCallers({}).rows, []);
});

test('howCalls and reachesLabel say it in words', () => {
  assert.equal(P.howCalls({ kind: 'calls' }), 'Direct call');
  assert.equal(P.howCalls({ kind: 'interface_dispatch' }), 'Through an interface');
  assert.equal(P.howCalls({ kind: 'configured_by' }), 'Configured by');
  assert.equal(P.reachesLabel('calls it directly; found by graph, naming_convention'), 'Directly');
  assert.equal(P.reachesLabel('reaches it through 3 calls; found by graph'), 'Through 3 calls');
  assert.equal(P.reachesLabel('reaches it through 1 call; found by graph'), 'Through 1 call');
  assert.equal(P.reachesLabel('found by interface_dispatch'), 'Through an interface');
  assert.equal(P.reachesLabel('found by naming_convention, co_location'), 'Matched by its name and the same folder');
  assert.equal(P.reachesLabel(''), 'Related');
});

test('parseTests reads rows, grades and the reliability lead', () => {
  const t = P.parseTests(testsAnswer);
  assert.deepEqual(t.rows.map((r) => [r.name, r.reaches, r.grade]), [
    ['TestCapture_Happy', 'Directly', 'exact'], ['TestCaptureRoute_201', 'Through 3 calls', 'exact'], ['TestRetryWorker_Backoff', 'Through an interface', 'medium'],
  ]);
  assert.equal(t.page.total, 3);
  assert.equal(P.isFlagged(t.rel), true);
  assert.match(t.rel.lead, /^main, on the path to it/);
});

test('limitsOf returns the tool wording verbatim, flagged ones first, and all notes', () => {
  const c = P.parseCallers(callers);
  const t = P.parseTests(testsAnswer);
  const lim = P.limitsOf([{ label: 'Callers', rel: c.rel, notes: c.notes }, { label: 'Tests', rel: t.rel, notes: t.notes }]);
  assert.equal(lim.flagged.length, 1);
  assert.equal(lim.flagged[0].label, 'Tests');
  assert.equal(lim.flagged[0].text, testsAnswer.result.reliability.lead);
  assert.equal(lim.all.length, 2);
  assert.deepEqual(P.limitsOf([null, undefined]), { flagged: [], all: [] });
});

test('parseOwners reads the stated share and the last date', () => {
  const o = P.parseOwners(owners);
  assert.deepEqual(o.map((p) => [p.name, p.share, p.last]), [['M. Chen', 40, '2026-09-15'], ['A. Rao', 30, '2026-03-12']]);
  assert.deepEqual(P.parseOwners({ result: { items: [{ name: 'X', why: 'no percentage here' }] } })[0].share, null);
  assert.deepEqual(P.parseOwners({}), []);
});

test('graphTable parses a markdown table and rejects everything else', () => {
  const rows = P.graphTable(REACHED_TEXT);
  assert.equal(rows.length, 5);
  assert.equal(rows[2].tbl, 'ledger_entries');
  assert.equal(rows[2].chain, 'PaymentService.Capture > Ledger.Post');
  assert.deepEqual(P.graphTable('error_code: bad_request\nquery error: no such table'), []);
  assert.deepEqual(P.graphTable(''), []);
  assert.deepEqual(P.graphTable('| a | b |\n| x | y |'), [], 'a table needs its separator row');
});

test('graphFailed spots an error answer but not an empty table', () => {
  assert.equal(P.graphFailed({ text: 'error_code: bad_request\nquery error: query: SQL logic error: no such table: x (1)' }), true);
  assert.equal(P.graphFailed({ text: 'Query returned 0 row(s):\n\n| a |\n|---|\n' }), false);
  assert.equal(P.graphFailed({ text: REACHED_TEXT }), false);
  assert.equal(P.graphFailed({ is_error: true, text: '' }), true);
  assert.equal(P.graphFailed(null), true);
});

test('parseReachedTables keeps the shortest chain per table and access, writes first', () => {
  const r = P.parseReachedTables(REACHED_TEXT);
  assert.equal(r.capped, false);
  assert.deepEqual(r.tables.map((t) => `${t.name}:${t.access}`), ['idempotency_keys:Writes', 'ledger_entries:Writes', 'payments:Writes', 'idempotency_keys:Reads', 'payments:Reads']);
  const pay = r.tables.find((t) => t.name === 'payments' && t.access === 'Writes');
  assert.deepEqual(pay.chain, ['PaymentService.Capture', 'Store.Update (implementation)']);
  assert.equal(pay.op, 'update');
  assert.equal(P.chainText(pay), 'PaymentService.Capture → Store.Update (implementation) → update');
  assert.equal(new Set(r.tables.map((t) => t.name)).size, 3);
  assert.equal(P.parseReachedTables(REACHED_TEXT.replace(/\| 25 \|/g, '| 5000 |')).capped, true);
  assert.deepEqual(P.parseReachedTables('nothing').tables, []);
});

test('collapseChain folds an interface call and its implementation into one step', () => {
  assert.deepEqual(P.collapseChain(['A', 'Store.Get', 'Store.Get [impl]']), ['A', 'Store.Get (implementation)']);
  assert.deepEqual(P.collapseChain(['A', 'B', 'C [impl]']), ['A', 'B', 'C (implementation)']);
});

test('reachedTablesSql quotes paths and forces an integer line', () => {
  const sql = P.reachedTablesSql("a/it's.go", '49; DROP TABLE x');
  assert.ok(sql.includes(P.sqlQuote("a/it's.go")), 'the path is sent as hex, so no quote can break out of it');
  assert.ok(!/DROP/.test(sql));
  assert.ok(sql.includes('s.start_line = 0') || /start_line = \d+/.test(sql));
  assert.ok(/^WITH RECURSIVE/.test(sql));
  assert.equal(P.sqlQuote("x'y"), "CAST(x'782779' AS TEXT)");
  assert.equal(P.sqlQuote(''), "CAST(x'' AS TEXT)");
  assert.equal(P.sqlQuote('é'), "CAST(x'c3a9' AS TEXT)");
  // the graph tool refuses any query whose text holds words like "DELETE " or "UPDATE ": a route called "DELETE /x" must not
  const guarded = P.reachedTablesSql('services/UPDATE and DELETE /x.go', 5);
  for (const w of ['INSERT ', 'UPDATE ', 'DELETE ', 'DROP ', 'ALTER ', 'ATTACH ', 'DETACH ', 'CREATE ', 'REPLACE ', 'TRUNCATE ', 'PRAGMA ', 'VACUUM ', 'REINDEX ']) assert.ok(!guarded.toUpperCase().includes(w), 'forbidden word in the query text: ' + w);
});

test('truncationOf reads what a list tool cut from its answer', () => {
  assert.deepEqual(P.truncationOf({ result: { truncated: true, omitted: 2316, truncated_reason: 'The answer is capped at 50 rows.' } }), { truncated: true, omitted: 2316, reason: 'The answer is capped at 50 rows.' });
  assert.deepEqual(P.truncationOf({ result: { truncated: true, omitted: { count: 7, by_kind: [{ kind: 'endpoint', count: 7 }] }, truncated_reason: 'showing 50 of 57 results; narrow the query to see the rest' } }),
    { truncated: true, omitted: 7, reason: 'showing 50 of 57 results; narrow the query to see the rest' });
  assert.deepEqual(P.truncationOf({ result: { items: [] } }), { truncated: false, omitted: 0, reason: '' });
  assert.deepEqual(P.truncationOf(undefined), { truncated: false, omitted: 0, reason: '' });
});

test('summarize builds one sentence from the counts that loaded and leaves the rest out', () => {
  assert.equal(P.summarize({ callers: 3, tests: 4, tables: 3 }), 'Called from 3 places, covered by 4 tests and it reaches 3 tables.');
  assert.equal(P.summarize({ callers: 1, tests: 1, tables: 1 }), 'Called from 1 place, covered by 1 test and it reaches 1 table.');
  assert.equal(P.summarize({ callers: 0, tests: 0 }), 'No callers are recorded and no test covers it.');
  assert.equal(P.summarize({ tests: 2 }), 'Covered by 2 tests.');
  assert.equal(P.summarize({ callers: null, tests: undefined, tables: null }), '');
  assert.equal(P.summarize({ callees: 9 }), 'It calls 9 functions in this repository.');
  assert.equal(P.summarize({ callers: 1200 }), 'Called from 1,200 places.');
});

test('parseReach reads the impact sentence from explore', () => {
  assert.equal(P.parseReach({ result: { items: [{ kind: 'caller', name: 'X' }, { kind: 'impact', name: '3 direct, 3 indirect, 3 reached by interface dispatch', why: 'transitive impact' }] } }), '3 direct, 3 indirect, 3 reached by interface dispatch');
  assert.equal(P.parseReach({ result: { items: [] } }), '');
});

test('kinds, languages, routes and paths', () => {
  assert.deepEqual(P.kindBadge('method', 'X.Y', 'a/b.go'), { badge: 'fn', cls: '', title: 'Method' });
  assert.equal(P.kindBadge('test', 'TestX', 'a_test.go').badge, 'T');
  assert.equal(P.kindBadge('function', 'TestX', 'a/b_test.go').badge, 'T');
  assert.equal(P.kindBadge('endpoint', 'POST /x').badge, 'rt');
  assert.equal(P.kindBadge('', 'GET /healthz').badge, 'rt');
  assert.equal(P.kindBadge('table', 'payments').badge, 'db');
  assert.equal(P.kindWord('type_alias'), 'Type alias');
  assert.equal(P.kindWord(''), '');
  assert.equal(P.languageOf('a/b.go'), 'Go');
  assert.equal(P.languageOf('a/b.tsx'), 'TypeScript');
  assert.equal(P.languageOf('Makefile'), '');
  assert.equal(P.isRouteName('POST /v1/payments'), true);
  assert.equal(P.isRouteName('Post'), false);
  assert.equal(P.dirOf('services/a/b.go'), 'services/a');
  assert.equal(P.dirOf('b.go'), '');
  assert.equal(P.isTestPath('services/x/service_test.go'), true);
  assert.equal(P.isTestPath('apps/web/src/a.spec.ts'), true);
  assert.equal(P.isTestPath('services/x/service.go'), false);
});

test('parseAdrs, adrTitle, parseLessons and decisionRows turn the adr and lessons answers into rows', () => {
  // shapes follow the tools' JSON: adrs [{number,title,status,date,path,summary}], lessons top_missed/top_used [{name,count}]
  const adrs = P.parseAdrs({ result: { adrs: [
    { number: 14, title: 'Capture must be idempotent', status: 'Accepted', date: '2026-01-02', path: 'docs/adr/0014-capture.md', summary: 'Why retries are safe' },
    { number: 'x', title: 'Unnumbered', path: 'docs/decisions/unnumbered.md' },
    { title: '' },
  ] } });
  assert.equal(adrs.length, 2);
  assert.equal(P.adrTitle(adrs[0]), 'ADR-014 \u00b7 Capture must be idempotent');
  assert.equal(adrs[1].number, null);
  assert.equal(P.adrTitle(adrs[1]), 'Unnumbered');
  const lessons = P.parseLessons({ result: { top_missed: [{ name: 'PaymentService.Capture', count: 2 }, { name: 'Other', count: 9 }], top_used: [{ name: 'capture', count: 1 }] } }, ['Capture', 'PaymentService.Capture']);
  assert.deepEqual(lessons, [{ kind: 'missed', name: 'PaymentService.Capture', count: 2 }, { kind: 'used', name: 'capture', count: 1 }]);
  const rows = P.decisionRows({ adrs, lessons });
  assert.deepEqual(rows.map((r) => [r.title, r.sub, r.href]), [
    ['ADR-014 \u00b7 Capture must be idempotent', 'Accepted \u00b7 Why retries are safe', '#/folders?focus=docs/adr'],
    ['Unnumbered', '', '#/folders?focus=docs/decisions'],
    ['Lesson \u00b7 PaymentService.Capture', 'Missed in 2 recorded lessons', '#/tour'],
    ['Lesson \u00b7 capture', 'Helped in 1 recorded lesson', '#/tour'],
  ]);
  assert.deepEqual(P.parseAdrs({}), []);
  assert.deepEqual(P.parseLessons({}, ['x']), []);
  assert.deepEqual(P.decisionRows(), []);
});

test('moduleFileOf: a caller that is a file\'s top-level code is told apart, so its row opens the folder (g2 F09)', () => {
  assert.equal(P.moduleFileOf('(top level of services/notify/app/main.py)'), 'services/notify/app/main.py');
  assert.equal(P.moduleFileOf('Serve'), '');
  assert.equal(P.folderHref(P.moduleFileOf('(top level of services/notify/app/main.py)')), '#/folders?focus=services/notify/app');
});

test('parseReach writes thousands separators (g2 F14)', () => {
  assert.equal(P.parseReach({ result: { items: [{ kind: 'impact', name: '1473 direct, 526 indirect' }] } }), '1,473 direct, 526 indirect');
});

test('certainty words match the Graph screen (g2 F21)', () => {
  assert.deepEqual(P.MIN_LEVELS.map((m) => m.label), ['Any certainty', 'Medium and up', 'High and up', 'Exact only']);
});

test('withSeparators formats bare figures in a tool sentence, and leaves lines and paths alone (g2 F14)', () => {
  assert.equal(P.withSeparators('190 of the 2521 references'), '190 of the 2,521 references');
  assert.equal(P.withSeparators('a/b.go:1234 and 12,345 and 3.14159'), 'a/b.go:1234 and 12,345 and 3.14159');
});
