import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseItem, parseEstate, memberNote, parseWorkspace, layoutNodes, gradeRank } from '../../../internal/studio/assets/screens/services/parse.js';

// Real rows of the estate tool (action: links) over the synthetic fixture's services, indexed as separate repositories.
const ITEMS = [
  { confidence: 'high', fqn: 'billing-web -> checkout-api POST /v1/payments', kind: 'http_link', line: 8, name: 'billing-web:Create', path: 'src/clients/payments.ts', source: 'heuristic', why: 'billing-web Create calls POST /v1/payments; answered in checkout-api by checkout-api:Serve (internal/api/routes.go:20); literal_path match' },
  { confidence: 'low', fqn: 'billing-web -> checkout-api GET /v1/payments/{id}', kind: 'http_link', line: 17, name: 'billing-web:Get', path: 'src/clients/payments.ts', source: 'heuristic', why: 'billing-web Get calls GET /v1/payments/; answered in checkout-api by checkout-api:Serve (internal/api/routes.go:21); literal_prefix match' },
  { confidence: 'high', fqn: 'checkout-api -> ledger:New', kind: 'go_function_link', line: 37, name: 'checkout-api:main', path: 'cmd/checkout-api/main.go', source: 'go-module', why: 'function calls ledger.New, linked to ledger:New (function) at ledger/post.go:24 through module example.com/payments-platform/services/ledger' },
  { confidence: 'high', fqn: 'checkout-api -> ledger:Ledger.Post', kind: 'go_method_link', line: 70, name: 'checkout-api:PaymentService.Capture', path: 'internal/payments/service.go', source: 'go-module', why: 'method calls (ledger.Ledger).Post, linked to ledger:Ledger.Post (method) at ledger/post.go:27 through module example.com/payments-platform/services/ledger' },
  { confidence: 'high', kind: 'shared_table', name: 'ledger,risk-engine:fraud_flags', source: 'heuristic', why: 'touched by ledger, risk-engine; written by risk-engine; read by ledger; no member of this system declares this table; every one of them merely queries it' },
  { confidence: 'high', kind: 'shared_table', name: 'checkout-api,risk-engine:payments', source: 'heuristic', why: 'touched by checkout-api, risk-engine; written by checkout-api; read by checkout-api, risk-engine; no member of this system declares this table; every one of them merely queries it' },
];
const ANSWER = {
  items: ITEMS,
  notes: ['member billing-web: no commit was recorded for this run, so which revision of this repository the report describes cannot be stated', 'Go module example.com/payments-platform/services/ledger: checkout-api imports it from ledger; function calls linked 3, ambiguous 0, unmatched 0; method calls linked 2, ambiguous 0, not resolvable 1.'],
  page: { limit: 50, offset: 0, returned: 6, total: 6 },
  summary: 'Estate of 5 member(s), 5 readable: 2 HTTP route link(s), 5 Go function or method link(s), 2 table(s) touched by more than one member.',
};

test('an HTTP link yields both ends and the evidence of each', () => {
  const l = parseItem(ITEMS[0]);
  assert.equal(l.from, 'billing-web');
  assert.equal(l.to, 'checkout-api');
  assert.equal(l.method, 'POST');
  assert.equal(l.route, '/v1/payments');
  assert.equal(l.callAt, 'src/clients/payments.ts:8');
  assert.equal(l.routeAt, 'internal/api/routes.go:20');
  assert.equal(l.handler, 'Serve');
  assert.equal(l.match, 'literal_path');
  assert.equal(l.caller, 'Create');
  assert.equal(l.confidence, 'high');
});

test('a Go link yields the caller and the callee', () => {
  const l = parseItem(ITEMS[3]);
  assert.equal(l.from, 'checkout-api');
  assert.equal(l.to, 'ledger');
  assert.equal(l.callee, 'Ledger.Post');
  assert.equal(l.caller, 'PaymentService.Capture');
  assert.equal(l.callAt, 'internal/payments/service.go:70');
});

test('a shared table names its members, writers and readers', () => {
  const t = parseItem(ITEMS[4]);
  assert.equal(t.table, 'fraud_flags');
  assert.deepEqual(t.members, ['ledger', 'risk-engine']);
  assert.deepEqual(t.writers, ['risk-engine']);
  assert.deepEqual(t.readers, ['ledger']);
  const p = parseItem(ITEMS[5]);
  assert.deepEqual(p.readers, ['checkout-api', 'risk-engine']);
});

test('an unknown kind is dropped and counted, not guessed at', () => {
  assert.equal(parseItem({ kind: 'mystery', name: 'x' }), null);
  const e = parseEstate({ items: [...ITEMS, { kind: 'mystery' }], notes: [], page: null });
  assert.equal(e.unknown, 1);
});

test('parseEstate groups links into one line per pair, keeping the weakest grade', () => {
  const e = parseEstate(ANSWER);
  assert.deepEqual(e.pairs.map((p) => p.id), ['billing-web~checkout-api', 'checkout-api~ledger']);
  const web = e.pairs[0];
  assert.equal(web.items.length, 2);
  assert.equal(web.confidence, 'low', 'one low link makes the pair low');
  assert.equal(web.http, 2);
  const ledger = e.pairs[1];
  assert.equal(ledger.go, 2);
  assert.equal(ledger.confidence, 'high');
  assert.deepEqual(e.tables.map((t) => t.id), ['table:fraud_flags', 'table:payments']);
  assert.deepEqual(e.nodes.map((n) => n.name), ['billing-web', 'checkout-api', 'ledger', 'risk-engine']);
  const api = e.nodes.find((n) => n.name === 'checkout-api');
  assert.equal(api.out, 2);
  assert.equal(api.in, 2);
  assert.deepEqual(api.tables, ['payments']);
  assert.equal(e.page.total, 6);
  assert.match(e.summary, /^Estate of 5 member/);
});

test('memberNote reads the per-member notes and ignores others', () => {
  assert.deepEqual(memberNote(ANSWER.notes[0]), { member: 'billing-web', text: ANSWER.notes[0].replace('member billing-web: ', '') });
  assert.equal(memberNote(ANSWER.notes[1]), null);
});

test('gradeRank orders the four grades', () => {
  assert.ok(gradeRank('exact') > gradeRank('high') && gradeRank('high') > gradeRank('medium') && gradeRank('medium') > gradeRank('low'));
  assert.equal(gradeRank('nonsense'), 0);
});

// Real rows of the endpoints tool on the fixture workspace (no estate): used for the single-workspace map.
const ENDPOINTS = {
  items: [
    { kind: 'endpoint', line: 18, name: 'POST /purge-keys', path: 'services/checkout-api/internal/api/admin.go', why: 'handler: PurgeKeys' },
    { kind: 'endpoint', line: 20, name: 'POST /v1/payments', path: 'services/checkout-api/internal/api/routes.go', why: 'handler: Serve' },
    { kind: 'endpoint', line: 25, name: 'ANY /admin/', path: 'services/checkout-api/internal/api/routes.go', why: 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' },
    { kind: 'endpoint', line: 25, name: 'GET /v1/entries/{id}', path: 'services/ledger/cmd/ledger/main.go', why: 'handler: Entries (services/ledger/ledger/http.go)' },
    { kind: 'endpoint', line: 16, name: 'GET /healthz', path: 'services/notify/cmd/notify/main.go', why: 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' },
    { kind: 'endpoint', line: 24, name: 'POST /v1/risk/score', path: 'services/risk-engine/cmd/risk-engine/main.go', why: 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' },
  ],
  notes: ['5 endpoint(s) have no handler recorded.'],
};

test('routes are grouped into services by folder', () => {
  const w = parseWorkspace(ENDPOINTS);
  assert.deepEqual(w.nodes.map((n) => [n.folder, n.name, n.routes]), [
    ['services/checkout-api', 'checkout-api', 3], ['services/ledger', 'ledger', 1], ['services/notify', 'notify', 1], ['services/risk-engine', 'risk-engine', 1],
  ]);
  assert.equal(w.nodes[0].withHandler, 2);
  assert.equal(w.total, 6);
  // one count of routes without a handler, from the rows the boxes count; the server's note saying the same is not repeated (G4-F1)
  assert.equal(w.unhandled, 3, "counted from the rows, not the note (which said 5 for a longer list)");
  assert.equal(w.nodes.reduce((t, n) => t + n.routes - n.withHandler, 0), w.unhandled);
  assert.deepEqual(w.notes, []);
});

test('the workspace map knows how many routes exist beyond the ones it read (Showing n of N)', () => {
  const w = parseWorkspace({ items: [{ kind: 'endpoint', name: 'GET /a', path: 'app/a.go', line: 1, why: 'handler: A' }], page: { total: 2366, returned: 1, offset: 0 } });
  assert.equal(w.total, 1);
  assert.equal(w.all, 2366);
});

test('a single top folder is one service, and a file at the root belongs to the root', () => {
  const w = parseWorkspace({ items: [{ kind: 'endpoint', name: 'GET /a', path: 'app/a.go', line: 1, why: 'handler: A' }, { kind: 'endpoint', name: 'GET /b', path: 'main.go', line: 1, why: 'handler: B' }] });
  assert.deepEqual(w.nodes.map((n) => [n.folder, n.name]), [['', 'Workspace root'], ['app', 'app']]);
  assert.deepEqual(parseWorkspace(undefined).nodes, []);
});

test('layoutNodes puts callers left of callees and table-only nodes under a partner', () => {
  const e = parseEstate(ANSWER);
  const ties = e.tables.flatMap((t) => [{ a: t.members[0], b: t.members[1] }]);
  const L = layoutNodes(e.nodes, e.pairs.map((p) => ({ from: p.from, to: p.to })), ties);
  assert.ok(L.pos['billing-web'].x < L.pos['checkout-api'].x);
  assert.ok(L.pos['checkout-api'].x < L.pos.ledger.x);
  assert.ok(L.pos['risk-engine'].y > L.pos.ledger.y || L.pos['risk-engine'].x !== L.pos.ledger.x, 'the table-only node is not on top of another');
  const taken = new Set(Object.values(L.pos).map((p) => p.x + ',' + p.y));
  assert.equal(taken.size, Object.keys(L.pos).length, 'no two nodes share a place');
});

test('with no lines the nodes form a grid, three across', () => {
  const nodes = ['a', 'b', 'c', 'd'].map((name) => ({ name }));
  const L = layoutNodes(nodes, []);
  assert.equal(L.pos.a.y, L.pos.c.y);
  assert.ok(L.pos.d.y > L.pos.a.y);
});

test('a cycle between two services does not hang the layout', () => {
  const L = layoutNodes([{ name: 'a' }, { name: 'b' }], [{ from: 'a', to: 'b' }, { from: 'b', to: 'a' }]);
  assert.equal(Object.keys(L.pos).length, 2);
});
