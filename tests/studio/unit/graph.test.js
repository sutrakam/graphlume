// Unit tests for the Graph screen: parsers (parse.js), layout (layout.js) and scenes (scenes.js).
// Every sample below is text or JSON the tools gave for the public synthetic fixture (payments-platform). Nothing from a private project.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  ancestorsOf, dominantTier, formatRef, groupRows, isTestPath, languageBadge, languageName, outsideTraffic, parentOf, parseItemLines, parseRef,
  qualifiedName, readDefinition, readEnvelope, readImpact, readImpactCounts, readMarkdownTable, readOwners, readProjectName, readRelation, readRisk,
  readStartPoints, readStructure, readTests, readTrace, riskWord, startPointsSql, symbolArgs, tierOf, tiersFrom, weakest,
} from '../../../internal/studio/assets/screens/graph/parse.js';
import {
  boundsOf, capList, centerOn, chainsLayout, columnsLayout, edgeBetween, fitTransform, gridLayout, layeredLayout, lineWidth, neighbour, readingOrder, ringsLayout,
  treemap, viewRect, zoomAt, MAX_NODES,
} from '../../../internal/studio/assets/screens/graph/layout.js';
import {
  buildFoldersScene, buildFunctionsScene, buildImpactScene, buildMatrixScene, buildRiskScene, buildTraceScene, kindBadge,
} from '../../../internal/studio/assets/screens/graph/scenes.js';

// ---- answers from the fixture -------------------------------------------------------------------

const CALLERS = {
  tool: 'callers', is_error: false,
  text: '=== SYSTEM METADATA ===\n3 caller(s) of Capture (services/checkout-api/internal/payments/service.go:49) are recorded.\nverdict: proven (exact=3)\n\n=== INFERRED ===\n'
    + '- calls CaptureHandler.Serve  services/checkout-api/internal/api/capture.go:19  [confidence=exact source=compiler]  (written as payments.PaymentService.Capture; go/types (built in))\n'
    + '- calls TestCapture_Happy  services/checkout-api/internal/payments/service_test.go:61  [confidence=exact source=compiler]  (written as svc.Capture; go/types (built in))\n',
  result: {
    items: [
      { confidence: 'exact', kind: 'calls', line: 19, name: 'CaptureHandler.Serve', path: 'services/checkout-api/internal/api/capture.go', source: 'compiler', why: 'written as payments.PaymentService.Capture; go/types (built in)' },
      { confidence: 'exact', kind: 'calls', line: 61, name: 'TestCapture_Happy', path: 'services/checkout-api/internal/payments/service_test.go', source: 'compiler', why: 'written as svc.Capture; go/types (built in)' },
      { confidence: 'exact', kind: 'calls', line: 73, name: 'TestCapture_Idempotent', path: 'services/checkout-api/internal/payments/service_test.go', source: 'compiler', why: 'written as svc.Capture; go/types (built in)' },
    ],
    notes: ['Interface dispatch: Capture implements Capture (services/checkout-api/internal/worker/retry.go:14), which has 1 recorded caller(s).'],
    page: { limit: 50, offset: 0, returned: 3, total: 3 },
    summary: '3 caller(s) of Capture (services/checkout-api/internal/payments/service.go:49) are recorded.',
    verdict: { counts: { exact: 3 }, status: 'proven' },
  },
};

const CALLEES = {
  tool: 'callees', is_error: false, text: '',
  result: {
    items: [
      { confidence: 'exact', kind: 'calls', line: 50, name: 'Check', path: 'services/checkout-api/internal/payments/service.go', source: 'compiler', why: 'go/types (built in)' },
      { confidence: 'exact', kind: 'calls', line: 53, name: 'Get', path: 'services/checkout-api/internal/payments/service.go', source: 'compiler', why: 'go/types (built in)' },
      { confidence: 'medium', kind: 'calls', line: 55, name: 'Get', path: 'services/checkout-api/internal/payments/service.go', source: 'name', why: 'name match' },
      { confidence: 'exact', kind: 'calls', line: 62, name: 'Charge', path: 'services/checkout-api/internal/payments/service.go', source: 'compiler', why: 'go/types (built in)' },
    ],
    page: { limit: 50, offset: 0, returned: 4, total: 9 },
    summary: 'Capture (services/checkout-api/internal/payments/service.go:49) calls 9 symbol(s) the index could bind.',
  },
};

const IMPACT = {
  tool: 'impact', is_error: false, text: '',
  result: {
    items: [
      { confidence: 'exact', kind: 'direct', line: 19, name: 'Serve', path: 'services/checkout-api/internal/api/capture.go', why: 'calls the target directly' },
      { confidence: 'exact', kind: 'direct', line: 61, name: 'TestCapture_Happy', path: 'services/checkout-api/internal/payments/service_test.go', why: 'calls the target directly' },
      { confidence: 'exact', kind: 'indirect', name: 'NewRouter', path: 'services/checkout-api/internal/api/routes.go', why: 'reaches the target at depth 2 (confidence is the weakest link on that path)' },
      { confidence: 'high', kind: 'indirect', name: 'main', path: 'services/checkout-api/cmd/checkout-api/main.go', why: 'reaches the target at depth 3 (confidence is the weakest link on that path)' },
      { confidence: 'exact', kind: 'dispatch', name: 'Run', path: 'services/checkout-api/internal/worker/retry.go', why: 'NOT a direct call: reached through interface/virtual dispatch' },
    ],
    page: { limit: 50, offset: 0, returned: 5, total: 5 },
    reliability: { level: 'incomplete', lead: 'main, on the path to it, is named in 4 other place(s) not recorded as calls.' },
    summary: 'INCOMPLETE. Capture (services/checkout-api/internal/payments/service.go:49): 3 direct, 3 indirect, 3 reached by interface dispatch. Risk high or higher (60/100; the analysis was cut at depth 3).',
    truncated: true, truncated_reason: 'depth limit 3 reached',
  },
};

const TRACE = {
  tool: 'trace', is_error: false, text: '',
  result: {
    items: [
      { confidence: 'exact', kind: 'calls', line: 19, name: 'Serve -> Capture', path: 'services/checkout-api/internal/api/capture.go', source: 'compiler', why: 'route 1, hop 1 of 2' },
      { confidence: 'high', kind: 'calls', line: 70, name: 'Capture -> Post', path: 'services/checkout-api/internal/payments/service.go', source: 'compiler', why: 'route 1, hop 2 of 2' },
    ],
    summary: '1 shortest route(s) from Serve (services/checkout-api/internal/api/capture.go:17) to Post (services/ledger/ledger/post.go:27), 2 hop(s) each.',
  },
};

const AMBIGUOUS = {
  tool: 'explore', is_error: false,
  text: '=== SYSTEM METADATA ===\nAMBIGUOUS — "Get" names 6 definitions and explore answered for none of them. Pass the path and line of one row below.\noutcome: ambiguous_name\n\n=== INFERRED ===\n- candidate Get  apps/billing-web/src/clients/payments.ts:16  (method, in class BillingClient, 1 parameter(s), lines 16-19; select with path=apps/billing-web/src/clients/payments.ts line=16)\n',
  result: {
    items: [
      { fqn: 'apps/billing-web/src/clients/payments.ts:BillingClient.Get', kind: 'candidate', line: 16, name: 'Get', path: 'apps/billing-web/src/clients/payments.ts', why: 'method, in class BillingClient, 1 parameter(s), lines 16-19; select with path=apps/billing-web/src/clients/payments.ts line=16' },
      { fqn: 'services/checkout-api/internal/payments/service.go:Store.Get', kind: 'candidate', line: 16, name: 'Get', path: 'services/checkout-api/internal/payments/service.go', why: 'method' },
    ],
    summary: 'AMBIGUOUS — "Get" names 6 definitions and explore answered for none of them.',
  },
};

const DEFINITION = {
  tool: 'definition', is_error: false, text: '',
  result: { items: [{ confidence: 'high', fqn: 'services/checkout-api/internal/payments/service.go:PaymentService.Capture', kind: 'method', line: 49, name: 'Capture', path: 'services/checkout-api/internal/payments/service.go', source: 'source_code', why: 'definition', excerpt: 'func (s *PaymentService) Capture(' }], summary: 'Capture (method) at services/checkout-api/internal/payments/service.go:49' },
};

const STRUCTURE = {
  tool: 'structure', is_error: false, text: '',
  result: {
    root: 'services/checkout-api/internal', total_folders: 5, truncated: false,
    folders: [
      { path: 'services/checkout-api/internal/api', name: 'api', kind: 'folder', language: 'go', files: 7, symbols: 36, calls_out: 35, calls_in: 9, tested_pct: 33, risk: 'medium', owners: [{ name: 'J. Okafor', share: 1 }] },
      { path: 'services/checkout-api/internal/payments', name: 'payments', kind: 'folder', language: 'go', files: 4, symbols: 35, calls_out: 44, calls_in: 22, tested_pct: 66, risk: 'high', owners: [{ name: 'A. Rao', share: 0.67 }] },
      { path: 'services/checkout-api/internal/store', name: 'store', kind: 'folder', language: 'go', files: 2, symbols: 17, calls_out: 17, calls_in: 25, tested_pct: 100, risk: 'medium' },
      { path: 'services/checkout-api/internal/gateway', name: 'gateway', kind: 'folder', language: 'go', files: 1, symbols: 13, calls_out: 14, calls_in: 4, tested_pct: 100, risk: 'low' },
      { path: 'services/checkout-api/internal/worker', name: 'worker', kind: 'folder', language: 'go', files: 2, symbols: 12, calls_out: 1, calls_in: 6, tested_pct: 100, risk: 'low' },
    ],
    edges: [
      { from: 'services/checkout-api/internal/payments', to: 'libs', calls: 22, exact: 22, high: 0, medium: 0, low: 0 },
      { from: 'services/checkout-api/internal/api', to: 'services/checkout-api/internal/payments', calls: 12, exact: 10, high: 2, medium: 0, low: 0 },
      { from: 'services/checkout-api/internal/payments', to: 'services/checkout-api/internal/store', calls: 7, exact: 7, high: 0, medium: 0, low: 0 },
      { from: 'services/checkout-api/internal/api', to: 'services/checkout-api/internal/store', calls: 10, exact: 0, high: 10, medium: 0, low: 0 },
      { from: 'services/checkout-api/internal/store', to: 'db', calls: 9, exact: 0, high: 9, medium: 0, low: 0 },
      { from: 'apps', to: 'services/checkout-api/internal/api', calls: 2, exact: 0, high: 1, medium: 0, low: 1 },
    ],
    notes: ['calls_out and calls_in count relationships between files in different folders.', 'tested_pct is a floor.'],
  },
};

// ---- parse.js ---------------------------------------------------------------------------------

test('tiers: unknown reads as low, weakest wins, tiersFrom keeps a floor', () => {
  assert.equal(tierOf('Exact'), 'exact');
  assert.equal(tierOf('nonsense'), 'low');
  assert.equal(weakest('exact', 'medium'), 'medium');
  assert.deepEqual(tiersFrom('high'), ['exact', 'high']);
});

test('readEnvelope reads result when present', () => {
  const env = readEnvelope(CALLERS);
  assert.equal(env.items.length, 3);
  assert.equal(env.page.total, 3);
  assert.match(env.summary, /3 caller\(s\)/);
  assert.equal(env.ambiguous, false);
});

test('readEnvelope falls back to the text lines when there is no result', () => {
  const env = readEnvelope({ tool: 'callers', text: CALLERS.text, is_error: false });
  assert.equal(env.items.length, 2);
  assert.deepEqual(env.items[0], { kind: 'calls', name: 'CaptureHandler.Serve', path: 'services/checkout-api/internal/api/capture.go', line: 19, confidence: 'exact', source: 'compiler', why: 'written as payments.PaymentService.Capture; go/types (built in)' });
  assert.match(env.summary, /caller\(s\) of Capture/);
});

test('parseItemLines reads rows without a confidence', () => {
  const rows = parseItemLines('- impact 3 direct, 3 indirect, 3 reached by interface dispatch  services/checkout-api/internal/payments/service.go:49  (transitive impact)');
  assert.equal(rows.length, 1);
  assert.equal(rows[0].kind, 'impact');
  assert.equal(rows[0].line, 49);
  assert.equal(rows[0].confidence, undefined);
});

test('readRelation: rows, total and completeness', () => {
  const callers = readRelation(CALLERS);
  assert.equal(callers.rows.length, 3);
  assert.equal(callers.total, 3);
  assert.equal(callers.complete, true);
  assert.equal(callers.rows[0].tier, 'exact');
  const callees = readRelation(CALLEES);
  assert.equal(callees.rows.length, 4);
  assert.equal(callees.total, 9);
  assert.equal(callees.complete, false);
});

test('groupRows merges call sites of one name and keeps the weakest certainty', () => {
  const g = groupRows(readRelation(CALLEES).rows);
  assert.equal(g.length, 3);
  const get = g.find((x) => x.name === 'Get');
  assert.equal(get.sites.length, 2);
  assert.equal(get.tier, 'medium');
});

test('readDefinition: one definition, its qualified name, and ambiguity with candidates', () => {
  const d = readDefinition(DEFINITION);
  assert.equal(d.ambiguous, false);
  assert.equal(d.def.qname, 'PaymentService.Capture');
  assert.equal(d.def.line, 49);
  const a = readDefinition(AMBIGUOUS);
  assert.equal(a.ambiguous, true);
  assert.equal(a.def, null);
  assert.equal(a.candidates.length, 2);
  assert.equal(a.candidates[0].qname, 'BillingClient.Get');
  assert.equal(readDefinition({ result: { items: [], summary: 'No symbol named "NoSuchThing" in the index.' } }).notFound, true);
  // the definition tool lists every definition of a shared name instead of answering "ambiguous"
  const several = readDefinition({ result: { items: [
    { fqn: 'a/x.ts:BillingClient.Get', kind: 'method', line: 16, name: 'Get', path: 'a/x.ts', why: 'definition' },
    { fqn: 'b/y.go:Store.Get', kind: 'method', line: 16, name: 'Get', path: 'b/y.go', why: 'definition' },
  ], summary: '6 definitions are named "Get"; 2 are shown.' } });
  assert.equal(several.ambiguous, true);
  assert.deepEqual(several.candidates.map((c) => c.qname), ['BillingClient.Get', 'Store.Get']);
});

test('readImpact splits direct, indirect and dispatch; reads depth and risk', () => {
  const i = readImpact(IMPACT);
  assert.equal(i.direct.length, 2);
  assert.equal(i.indirect.length, 2);
  assert.equal(i.dispatch.length, 1);
  assert.deepEqual(i.indirect.map((r) => r.depth), [2, 3]);
  assert.deepEqual(i.risk, { level: 'high', score: 60, atLeast: true });
  assert.equal(i.truncated, true);
  assert.deepEqual(readImpactCounts(i.summary), { direct: 3, indirect: 3, dispatch: 3 });
});

test('readRisk handles the words the tool uses', () => {
  assert.deepEqual(readRisk('Risk moderate (40/100; x)'), { level: 'moderate', score: 40, atLeast: false });
  assert.equal(readRisk('nothing here').level, 'unknown');
  assert.equal(riskWord('medium'), 'Medium');
  assert.equal(riskWord('moderate'), 'Moderate');
});

test('readTrace: routes, hops and both ends', () => {
  const t = readTrace(TRACE);
  assert.equal(t.found, true);
  assert.equal(t.routes.length, 1);
  assert.deepEqual(t.routes[0].hops.map((h) => [h.from, h.to, h.tier]), [['Serve', 'Capture', 'exact'], ['Capture', 'Post', 'high']]);
  assert.equal(t.from.name, 'Serve');
  assert.equal(t.to.path, 'services/ledger/ledger/post.go');
  assert.equal(readTrace({ result: { items: [], summary: 'No route found from Run to Post within 6 hop(s).' } }).found, false);
});

test('readTests and readOwners', () => {
  const t = readTests({ result: { items: [{ kind: 'test', name: 'TestCapture_Happy', path: 'a_test.go', confidence: 'exact', why: 'calls it directly' }], page: { total: 4 } } });
  assert.equal(t.total, 4);
  assert.equal(t.rows[0].name, 'TestCapture_Happy');
  const o = readOwners({ result: { items: [{ kind: 'person', name: 'M. Chen', why: 'changed 4 of the reached symbol(s)' }, { kind: 'person', name: 'A. Rao', why: 'x' }] } });
  assert.deepEqual(o.people.map((p) => p.name), ['M. Chen', 'A. Rao']);
});

test('readStructure follows the contract and tolerates missing fields', () => {
  const s = readStructure(STRUCTURE);
  assert.equal(s.folders.length, 5);
  assert.equal(s.total, 5);
  assert.equal(s.edges.length, 6);
  const pay = s.folders.find((f) => f.name === 'payments');
  assert.deepEqual([pay.files, pay.symbols, pay.callsOut, pay.callsIn, pay.testedPct, pay.risk, pay.lang], [4, 35, 44, 22, 66, 'high', 'Go']);
  assert.deepEqual(pay.owners, ['A. Rao']);
  const store = s.folders.find((f) => f.name === 'store');
  assert.deepEqual(store.owners, []);
  const bare = readStructure({ result: { folders: [{ path: 'x' }], edges: [{ from: 'x', to: 'y', exact: 2, high: 1 }] } });
  assert.equal(bare.folders[0].risk, 'unknown');
  assert.equal(bare.folders[0].testedPct, null);
  assert.equal(bare.edges[0].calls, 3);
  assert.deepEqual(readStructure({}).folders, []);
});

test('outsideTraffic names the folders outside the view and how they are linked', () => {
  const s = readStructure(STRUCTURE);
  const out = outsideTraffic(s.edges, new Set(s.folders.map((f) => f.path)));
  assert.deepEqual(out.map((o) => [o.path, o.callsIn, o.callsOut]), [['libs', 22, 0], ['db', 9, 0], ['apps', 0, 2]]);
});

test('dominantTier picks where most calls are, and the weaker on a tie', () => {
  assert.equal(dominantTier({ exact: 10, high: 2, medium: 0, low: 0 }), 'exact');
  assert.equal(dominantTier({ exact: 0, high: 1, medium: 0, low: 1 }), 'low');
  assert.equal(dominantTier({ exact: 0, high: 0, medium: 0, low: 0 }), 'low');
});

test('the graph tool answers a markdown table; start points read from it', () => {
  const text = 'Query returned 2 row(s):\n\n| fqn | path | line | callers |\n|---|---|---|---|\n| services/checkout-api/internal/api/json.go:writeJSON | services/checkout-api/internal/api/json.go | 19 | 6 |\n| services/ledger/ledger/post.go:New | services/ledger/ledger/post.go | 24 | 5 |\n';
  assert.equal(readMarkdownTable(text).length, 2);
  assert.deepEqual(readStartPoints({ text }).map((p) => [p.qname, p.line, p.callers]), [['writeJSON', 19, 6], ['New', 24, 5]]);
  assert.equal(readProjectName({ result: { summary: 'fixture-ws — 53 files, 291 symbols, 483 relationships indexed.' } }), 'fixture-ws');
});

test('startPointsSql keeps to path characters', () => {
  assert.doesNotMatch(startPointsSql(), /LIKE '[^%]/);
  const q = startPointsSql("services/x'; DROP TABLE files; --");
  const literal = /AND f\.path LIKE '([^']*)' ESCAPE/.exec(q);
  assert.ok(literal, 'the folder is one string literal with no quote inside it');
  assert.doesNotMatch(literal[1], /[';]/);
  assert.equal(q.split("'").length % 2, 1, 'every quote is paired');
  assert.match(startPointsSql('services/checkout-api/'), /f\.path LIKE 'services\/checkout-api\/%'/);
});

test('refs: name@path:line round-trips and selects one definition', () => {
  assert.deepEqual(parseRef('PaymentService.Capture'), { name: 'PaymentService.Capture' });
  const r = parseRef('Get@apps/billing-web/src/clients/payments.ts:16');
  assert.deepEqual(r, { name: 'Get', path: 'apps/billing-web/src/clients/payments.ts', line: 16 });
  assert.equal(formatRef(r.name, r.path, r.line), 'Get@apps/billing-web/src/clients/payments.ts:16');
  assert.deepEqual(symbolArgs(r), { name: 'Get', path: 'apps/billing-web/src/clients/payments.ts', line: 16 });
  assert.deepEqual(symbolArgs('x', { key: 'symbol' }), { symbol: 'x' });
});

test('paths: qualified name, ancestors, parent, test files, languages', () => {
  assert.equal(qualifiedName({ fqn: 'a/b.go:PaymentService.Capture', path: 'a/b.go', name: 'Capture' }), 'PaymentService.Capture');
  assert.deepEqual(ancestorsOf('services/checkout-api'), [{ label: 'services', path: 'services' }, { label: 'checkout-api', path: 'services/checkout-api' }]);
  assert.equal(parentOf('services/checkout-api'), 'services');
  assert.equal(parentOf('services'), '');
  assert.equal(isTestPath('services/checkout-api/internal/payments/service_test.go'), true);
  assert.equal(isTestPath('services/checkout-api/internal/payments/service.go'), false);
  assert.equal(languageName('typescript'), 'TypeScript');
  assert.equal(languageBadge('go'), 'Go');
  assert.equal(languageBadge('sql'), '');
});

// ---- layout.js ---------------------------------------------------------------------------------

const overlap = (a, b) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

test('capList says how many are hidden', () => {
  assert.deepEqual(capList([1, 2, 3, 4, 5], 3), { visible: [1, 2, 3], hidden: 2 });
  assert.deepEqual(capList([1], 3), { visible: [1], hidden: 0 });
});

test('fit and zoom keep the maths honest', () => {
  const b = { x: 0, y: 0, w: 1000, h: 500 };
  const t = fitTransform(b, 500, 400, { top: 0, right: 0, bottom: 0, left: 0 }, 1);
  assert.ok(Math.abs(t.k - 0.5) < 1e-9);
  const small = fitTransform({ x: 0, y: 0, w: 100, h: 100 }, 800, 600, {}, 1);
  assert.equal(small.k, 1, 'never zooms in past 1 when fitting');
  const z = zoomAt({ k: 1, x: 0, y: 0 }, 2, 100, 50);
  assert.deepEqual(z, { k: 2, x: -100, y: -50 });
  assert.equal(zoomAt({ k: 3, x: 0, y: 0 }, 10, 0, 0).k, 3, 'clamped');
  const v = viewRect({ k: 2, x: -100, y: -40 }, 400, 200);
  assert.deepEqual(v, { x: 50, y: 20, w: 200, h: 100 });
  assert.deepEqual(centerOn({ k: 2, x: 0, y: 0 }, 100, 100, 400, 200), { k: 2, x: 200 - 200, y: 100 - 200 });
  assert.equal(boundsOf([]), null);
});

test('columns: callers left, focus in the middle, callees right, none overlapping', () => {
  const l = columnsLayout(Array.from({ length: 5 }, (_, i) => ({ i })), Array.from({ length: 3 }, (_, i) => ({ i })));
  assert.ok(l.left.every((n) => n.x + n.w < l.focus.x));
  assert.ok(l.right.every((n) => n.x > l.focus.x + l.focus.w));
  const all = [...l.left, ...l.right, l.focus];
  for (let i = 0; i < all.length; i++) for (let j = i + 1; j < all.length; j++) assert.equal(overlap(all[i], all[j]), false);
});

test('layered: sources left of what they call, no overlaps, cycles survive, lone nodes are set apart', () => {
  const nodes = ['a', 'b', 'c', 'd', 'e', 'x'].map((id) => ({ id, w: 100, h: 40 }));
  const edges = [['a', 'b'], ['b', 'c'], ['a', 'c'], ['c', 'd'], ['d', 'b'], ['a', 'e']].map(([from, to]) => ({ from, to, weight: 3 }));
  const r = layeredLayout(nodes, edges);
  const p = (id) => r.positions.get(id);
  assert.ok(p('a').x < p('b').x && p('b').x < p('c').x, 'a calls b calls c');
  assert.deepEqual(r.lone, ['x']);
  assert.ok(p('x').y > Math.max(...['a', 'b', 'c', 'd', 'e'].map((id) => p(id).y + p(id).h)), 'lone node is below the linked ones');
  const all = nodes.map((n) => p(n.id));
  for (let i = 0; i < all.length; i++) for (let j = i + 1; j < all.length; j++) assert.equal(overlap(all[i], all[j]), false, `${i} and ${j} overlap`);
});

test('layered: a long chain wraps into rows instead of running off to the right', () => {
  const ids = 'abcdefgh'.split('');
  const nodes = ids.map((id) => ({ id, w: 200, h: 80 }));
  const edges = ids.slice(1).map((id, i) => ({ from: ids[i], to: id, weight: 1 }));
  const r = layeredLayout(nodes, edges);
  const b = r.bounds;
  assert.ok(b.w < 8 * 320, 'wrapped');
  assert.ok(new Set([...r.positions.values()].map((v) => v.band)).size > 1);
});

test('rings: every ring is farther out than the last, and a crowded ring grows', () => {
  const r = ringsLayout([Array(3).fill({}), Array(5).fill({}), Array(80).fill({})]);
  assert.ok(r.radii[0] < r.radii[1] && r.radii[1] < r.radii[2]);
  assert.ok(r.radii[2] >= (80 * 30) / (2 * Math.PI) - 1, 'room for 80 dots');
  const d = r.rings[1][0];
  assert.ok(Math.abs(Math.hypot(d.x, d.y) - r.radii[1]) < 1e-6);
});

test('grid: n x n cells that do not overlap', () => {
  const g = gridLayout(4);
  assert.equal(g.cells.length, 16);
  for (let i = 0; i < g.cells.length; i++) for (let j = i + 1; j < g.cells.length; j++) assert.equal(overlap(g.cells[i], g.cells[j]), false);
});

test('treemap fills the rectangle and area follows value', () => {
  const rect = { x: 0, y: 0, w: 800, h: 560 };
  const t = treemap([{ id: 'a', value: 100 }, { id: 'b', value: 50 }, { id: 'c', value: 25 }, { id: 'd', value: 25 }], rect, { gap: 0 });
  const area = (id) => t.get(id).w * t.get(id).h;
  assert.ok(Math.abs([...t.keys()].reduce((s, k) => s + area(k), 0) - rect.w * rect.h) < 1);
  assert.ok(Math.abs(area('a') / area('b') - 2) < 0.01);
  const z = treemap([{ id: 'big', value: 1000 }, { id: 'none', value: 0 }], rect);
  assert.ok(z.get('none').w > 1 && z.get('none').h > 1, 'an empty folder still gets a tile');
});

test('chains: one lane per route', () => {
  const c = chainsLayout([['a', 'b', 'c'], ['a', 'x']]);
  assert.equal(c.nodes.length, 5);
  assert.equal(c.nodes.filter((n) => n.lane === 1).length, 2);
});

test('neighbour moves in the direction asked and nowhere if there is nothing', () => {
  const boxes = [{ id: 'a', x: 0, y: 0, w: 10, h: 10 }, { id: 'b', x: 100, y: 0, w: 10, h: 10 }, { id: 'c', x: 0, y: 100, w: 10, h: 10 }];
  assert.equal(neighbour(boxes, 'a', 'right').id, 'b');
  assert.equal(neighbour(boxes, 'a', 'down').id, 'c');
  assert.equal(neighbour(boxes, 'a', 'left'), null);
  assert.deepEqual(readingOrder(boxes).map((b) => b.id), ['a', 'b', 'c']);
});

test('edges leave a box on the side that faces the other one; line width grows with calls', () => {
  const a = { x: 0, y: 0, w: 100, h: 40 }; const b = { x: 300, y: 100, w: 100, h: 40 };
  assert.match(edgeBetween(a, b).d, /^M100 20 /);
  assert.match(edgeBetween({ ...b, y: 0 }, a).d, /^M300 20 /, 'a target to the left in the same row: leave by the left side');
  assert.match(edgeBetween(b, a).d, /^M350 100 /, 'a target above and to the left: leave by the top');
  assert.match(edgeBetween({ x: 0, y: 0, w: 100, h: 40 }, { x: 10, y: 200, w: 100, h: 40 }).d, /^M50 40 /);
  assert.ok(lineWidth(96, 96) > lineWidth(12, 96) && lineWidth(12, 96) > lineWidth(1, 96));
  assert.ok(lineWidth(96, 96) <= 8);
});

// ---- scenes.js ---------------------------------------------------------------------------------

const focus = { id: 'PaymentService.Capture', name: 'PaymentService.Capture', path: 'services/checkout-api/internal/payments/service.go', line: 49, args: {} };

test('functions scene: one box per caller and callee, counts equal the tool totals', () => {
  const sc = buildFunctionsScene({ focus, callers: readRelation(CALLERS), callees: readRelation(CALLEES) }, {});
  const boxes = sc.nodes.filter((n) => n.shape === 'box');
  assert.equal(boxes.length, 3 + 3, 'three callers, three distinct callees');
  assert.equal(sc.counts.callers, 3);
  assert.equal(sc.counts.calls, 9);
  assert.equal(sc.nodes.filter((n) => n.shape === 'more').length, 1, 'callees are paged: 9 calls, 4 loaded');
  assert.match(sc.decor.find((d) => d.text.startsWith('CALLED BY')).text, /^CALLED BY · 3$/);
  assert.match(sc.decor.find((d) => d.text.startsWith('CALLS')).text, /CALLS · 3 functions · 9 calls|CALLS · 9/);
  const get = boxes.find((n) => n.label === 'Get');
  assert.equal(get.tier, 'medium', 'weakest of its two call sites');
  assert.equal(get.evidence.sites, 2);
  assert.equal(boxes.find((n) => n.label === 'TestCapture_Happy').badge, 'T');
  assert.equal(sc.edges.length, 6);
  assert.ok(sc.table.groups[0].rows.length >= 7, 'the table lists every call site');
});

test('functions scene: link filters hide whole kinds', () => {
  const d = { focus, callers: readRelation(CALLERS), callees: readRelation(CALLEES) };
  const noTests = buildFunctionsScene(d, { links: new Set(['callers', 'calls']) });
  assert.equal(noTests.nodes.filter((n) => n.shape === 'box' && n.badge === 'T').length, 0);
  const onlyCallers = buildFunctionsScene(d, { links: new Set(['callers', 'tests']) });
  assert.equal(onlyCallers.edges.every((e) => e.to === 'focus'), true);
});

test('functions scene: never draws more than the cap, and says how many more there are', () => {
  const many = { rows: Array.from({ length: 200 }, (_, i) => ({ name: `Caller${i}`, path: `p/f${i}.go`, line: 1, tier: 'exact', source: 'compiler', why: '', kind: 'calls' })), total: 900, complete: false, notes: [] };
  const sc = buildFunctionsScene({ focus, callers: many, callees: readRelation(CALLEES) }, { expandLeft: 6 });
  assert.equal(sc.nodes.filter((n) => n.shape === 'box' && n.key.startsWith('L:')).length, 6);
  const more = sc.nodes.find((n) => n.key === 'more-L');
  assert.match(more.label, /\+ 89[4-9] more callers/);
  assert.ok(sc.nodes.length < MAX_NODES);
  const wide = buildFunctionsScene({ focus, callers: many, callees: many }, { expandLeft: 5000, expandRight: 5000 });
  assert.ok(wide.nodes.length <= MAX_NODES + 2, `never more than the cap, however far it was expanded (drew ${wide.nodes.length})`);
});

test('impact scene: rings by distance, interface dispatch on its own ring, counts match', () => {
  const sc = buildImpactScene({ focus, impact: readImpact(IMPACT) }, {});
  assert.deepEqual(sc.decor.filter((d) => d.cls === 'gx-ring-l').map((d) => d.text), ['DIRECT · 2', 'TWO STEPS AWAY · 1', 'THREE STEPS AWAY · 1', 'THROUGH AN INTERFACE · 1']);
  assert.equal(sc.nodes.filter((n) => n.shape === 'dot').length, 5);
  assert.equal(sc.nodes.find((n) => n.label === 'Run').dashed, true);
  assert.match(sc.insight, /^4 functions could be affected by a change here: 2 call it directly and 2 reach it/);
  assert.match(sc.insight, /incomplete/);
  const hidden = buildImpactScene({ focus, impact: readImpact(IMPACT) }, { links: new Set(['direct']) });
  assert.equal(hidden.nodes.filter((n) => n.shape === 'dot').length, 2);
});

test('impact scene: a ring with hundreds is folded into "+N" until expanded', () => {
  const rows = Array.from({ length: 400 }, (_, i) => ({ confidence: 'exact', kind: 'direct', name: `F${i}`, path: `a/b${i}.go`, line: i + 1, why: 'calls the target directly' }));
  const imp = readImpact({ result: { items: rows, page: { total: 400, offset: 0, returned: 400 }, summary: 'x' } });
  const sc = buildImpactScene({ focus, impact: imp }, {});
  assert.equal(sc.nodes.filter((n) => n.shape === 'dot').length, 36);
  assert.equal(sc.nodes.filter((n) => n.shape === 'more-dot').length, 1);
  const grown = buildImpactScene({ focus, impact: imp }, { expand: { 0: 300 } });
  assert.ok(grown.nodes.filter((n) => n.shape === 'dot').length <= MAX_NODES);
});

test('trace scene: a lane per route, a certainty on every hop', () => {
  const sc = buildTraceScene({ from: { name: 'Serve' }, to: { name: 'Post' }, trace: readTrace(TRACE) }, {});
  assert.equal(sc.nodes.length, 3);
  assert.equal(sc.edges.length, 2);
  assert.deepEqual(sc.edges.map((e) => e.label), ['exact', 'high']);
  assert.equal(sc.decor[0].text, 'SHORTEST PATH · 2 HOPS');
  assert.match(sc.insight, /weakest hop is high/);
  assert.equal(sc.table.groups[0].rows.length, 2);
  // a hop is written inside the function it leaves, so that is the file to look the function up in
  assert.equal(sc.nodes.find((n) => n.label === 'Capture').ref.path, 'services/checkout-api/internal/payments/service.go');
  assert.equal(sc.nodes.find((n) => n.label === 'Post').ref.path, 'services/ledger/ledger/post.go');
  assert.equal(sc.nodes.find((n) => n.label === 'Serve').ref.line, 17);
});

test('folders scene: boxes for the folders inside, dashed boxes for the folders outside, lines by calls', () => {
  const sc = buildFoldersScene({ focus: 'services/checkout-api/internal', structure: readStructure(STRUCTURE) }, {});
  assert.equal(sc.nodes.filter((n) => n.shape === 'folder' && !n.outside).length, 5);
  assert.deepEqual(sc.nodes.filter((n) => n.outside).map((n) => n.label).sort(), ['apps', 'db', 'libs']);
  assert.equal(sc.edges.length, 6);
  const wide = sc.edges.find((e) => e.id.endsWith('>libs'));
  const thin = sc.edges.find((e) => e.id.startsWith('apps>'));
  assert.ok(wide.width > thin.width);
  assert.equal(thin.tier, 'low', 'one high and one low: drawn as the weaker');
  assert.equal(sc.edges.find((e) => e.id.endsWith('internal/store>db')).tier, 'high');
  assert.equal(sc.table.groups[0].rows.length, 6);
  assert.equal(sc.table.groups[1].rows.length, 5);
  const top = buildFoldersScene({ focus: 'services/checkout-api/internal', structure: readStructure(STRUCTURE) }, { links: 'top10' });
  assert.equal(top.edges.length, 6);
  const few = buildFoldersScene({ focus: 'services/checkout-api/internal', structure: readStructure(STRUCTURE) }, { links: 'top25' });
  assert.equal(few.edges.length, 6);
});

test('folders scene: past the cap the smallest folders fold into one "+N more" box', () => {
  const folders = Array.from({ length: 500 }, (_, i) => ({ path: `d/f${i}`, name: `f${i}`, kind: 'folder', language: 'go', files: 1, symbols: 500 - i, calls_out: 0, calls_in: 0, risk: 'low' }));
  const edges = Array.from({ length: 800 }, (_, i) => ({ from: `d/f${i % 500}`, to: `d/f${(i * 7 + 1) % 500}`, calls: 1 + (i % 9), exact: 1 + (i % 9), high: 0, medium: 0, low: 0 })).filter((e) => e.from !== e.to);
  const sc = buildFoldersScene({ focus: 'd', structure: readStructure({ result: { folders, edges, total_folders: 500 } }) }, {});
  assert.ok(sc.nodes.length <= MAX_NODES, `drew ${sc.nodes.length}`);
  assert.equal(sc.nodes.filter((n) => n.shape === 'more').length, 1);
  assert.match(sc.note, /largest of 500 folders/);
});

test('folders scene: a wide folder whose subfolders never call each other draws instead of crashing (g2 F02)', () => {
  // 120 subfolders, no links between them: the layered layout has no layers at all, which used to throw "col is not iterable".
  const folders = Array.from({ length: 120 }, (_, i) => ({ path: `wide/f${i}`, name: `f${i}`, kind: 'folder', language: 'ts', files: 1, symbols: 1 + i, calls_out: 0, calls_in: 0, risk: 'low' }));
  const s = readStructure({ result: { folders, edges: [], total_folders: 120 } });
  const sc = buildFoldersScene({ focus: 'wide', structure: s }, {});
  assert.ok(sc.nodes.length <= MAX_NODES);
  assert.equal(sc.nodes.filter((n) => n.shape === 'more').length, 1, 'the rest fold into one "+N more" box');
  assert.match(sc.note, /largest of 120 folders/);
  const all = buildFoldersScene({ focus: 'wide', structure: s }, { expand: 300 });
  assert.equal(all.nodes.filter((n) => n.shape === 'folder').length, 120);
  assert.doesNotThrow(() => buildMatrixScene({ focus: 'wide', structure: s }, {}));
  assert.doesNotThrow(() => buildRiskScene({ focus: 'wide', structure: s }));
  // one linked pair among many lone folders still lays out
  const one = readStructure({ result: { folders, edges: [{ from: 'wide/f1', to: 'wide/f2', calls: 3, exact: 3, high: 0, medium: 0, low: 0 }], total_folders: 120 } });
  assert.doesNotThrow(() => buildFoldersScene({ focus: 'wide', structure: one }, {}));
});

test('layered layout: no edges at all gives a grid of lone boxes, not an exception', () => {
  const nodes = Array.from({ length: 5 }, (_, i) => ({ id: `n${i}`, w: 10, h: 10 }));
  const r = layeredLayout(nodes, []);
  assert.equal(r.lone.length, 5);
  assert.equal(r.positions.size, 5);
});

test('matrix scene: rows call columns; the folders outside are added up', () => {
  const sc = buildMatrixScene({ focus: 'services/checkout-api/internal', structure: readStructure(STRUCTURE) }, {});
  const cells = sc.nodes.filter((n) => n.shape === 'cell');
  const api = cells.find((c) => c.data.fromLabel === 'api' && c.data.toLabel === 'payments');
  assert.equal(api.label, '12');
  assert.ok(sc.decor.some((d) => d.text === 'Outside'));
  assert.equal(cells.length, 6);
  assert.equal(sc.nodes.filter((n) => n.shape === 'cell-empty').every((n) => n.decorative && n.noSelect), true);
  assert.match(sc.insight, /more than any other pair/);
});

test('risk scene: one tile per folder, risk and size on it, always a word', () => {
  const sc = buildRiskScene({ focus: 'services/checkout-api/internal', structure: readStructure(STRUCTURE) });
  assert.equal(sc.nodes.length, 5);
  const pay = sc.nodes.find((n) => n.label === 'payments');
  assert.equal(pay.risk, 'high');
  assert.match(pay.sub, /35 symbols · High risk/);
  const gateway = sc.nodes.find((n) => n.label === 'gateway');
  assert.ok(pay.w * pay.h > gateway.w * gateway.h, 'bigger folder, bigger tile');
  for (const a of sc.nodes) for (const b of sc.nodes) if (a !== b) assert.equal(overlap(a, b), false);
  assert.match(sc.insight, /1 folder here is High risk/);
});

test('kindBadge tells tests from functions', () => {
  assert.equal(kindBadge('TestCapture_Happy', 'x/service_test.go'), 'T');
  assert.equal(kindBadge('PaymentService.Capture', 'x/service.go'), 'fn');
});

test('impact headline: the tool\'s own totals, direct and indirect apart, and how many the rings draw (g2 F04)', async () => {
  const { impactInsight } = await import('../../../internal/studio/assets/screens/graph/scenes.js');
  const rows = Array.from({ length: 143 }, (_, i) => ({ confidence: 'high', kind: i < 100 ? 'direct' : 'indirect', name: `f${i}`, path: 'a/b.go', why: i < 100 ? 'calls the target directly' : 'reaches the target at depth 2' }));
  const imp = readImpact({ result: { items: rows, page: { total: 1999, offset: 0, returned: 143 }, summary: 'INCOMPLETE. X (a/x.go:1): 1473 direct, 526 indirect. Risk high or higher (90/100).' } });
  assert.deepEqual(imp.counts, { direct: 1473, indirect: 526, dispatch: 0 });
  const text = impactInsight(imp, imp.direct.length + imp.indirect.length);
  assert.match(text, /^1,999 functions could be affected by a change here: 1,473 call it directly and 526 reach it through other calls\./);
  assert.match(text, /The rings show the first 143/);
  const sc = buildImpactScene({ focus: { id: 'X', name: 'X' }, impact: imp }, {});
  assert.equal(sc.insight, text);
});
