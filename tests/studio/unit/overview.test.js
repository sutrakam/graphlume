// Parsers of the Overview. Samples are answers of the PUBLIC fixture workspace (never any private project).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  toolItems, itemsFromText, parseTable, parseOverview, indexState, builtAt, parseCoverage, parseConfidenceMix, shareWords,
  languageProof, toolName, parseBlindspots, parseHotspots, parseHotspotsSummary, folderOf, foldersFromHotspots,
  parseStructure, rankChangeFolders, parseBusfactor, parsePolicy, attentionRows, needsTotals, parseBusfactorSummary,
} from '../../../internal/studio/assets/screens/overview/parse.js';

const OVERVIEW = { text: '', result: { index_revision: 1, index_status: 'ready', summary: 'fixture-ws — 53 files, 291 symbols, 483 relationships indexed.', provenance: { age_seconds: 180, head_matches_build: true, exact_share: 1, built_at_sha: '4da3a32' } } };
const OVERVIEW_TEXT = { text: '=== SYSTEM METADATA ===\nfixture-ws — 53 files, 291 symbols, 483 relationships indexed.\nindex_revision: 1  status: ready\nnote: x\n' };

test('parseOverview: the summary, status, revision and provenance', () => {
  const o = parseOverview(OVERVIEW);
  assert.deepEqual([o.ok, o.project, o.files, o.symbols, o.relationships, o.status, o.revision, o.ageSeconds, o.headMatches, o.exactShare], [true, 'fixture-ws', 53, 291, 483, 'ready', 1, 180, true, 1]);
});

test('parseOverview: falls back to the text of the answer', () => {
  const o = parseOverview(OVERVIEW_TEXT);
  assert.deepEqual([o.ok, o.project, o.symbols, o.status, o.revision], [true, 'fixture-ws', 291, 'ready', 1]);
});

test('parseOverview: an unreadable answer is not ok, nothing is invented', () => {
  const o = parseOverview({ text: 'no index here' });
  assert.equal(o.ok, false);
  assert.equal(o.symbols, 0);
  assert.equal(indexState(o), 'unknown');
});

test('indexState: live, stale when HEAD moved, indexing for other statuses', () => {
  const base = parseOverview(OVERVIEW);
  assert.equal(indexState(base), 'live');
  assert.equal(indexState({ ...base, headMatches: false }), 'stale');
  assert.equal(indexState({ ...base, status: 'indexing' }), 'indexing');
});

test('builtAt: now minus the age of the index', () => {
  const o = parseOverview(OVERVIEW);
  assert.equal(builtAt(o, 1_000_000).getTime(), 1_000_000 - 180_000);
  assert.equal(builtAt({ ok: true }), undefined);
});

const COVERAGE = { result: {
  summary: 'resolved 120 of 122 references that name something this index defines (98.4%), 120 of them by an imported compiler index; 2 ambiguous, 212 matched no definition here at all (mostly calls into libraries), 334 references in total.',
  items: [
    { kind: 'language', name: 'Go', why: '170 definition(s) in 34 file(s); resolved 115 of 117 references that name something this index defines (98.3%), 2 ambiguous, 196 matched no definition here' },
    { kind: 'language', name: 'TypeScript', why: '9 definition(s) in 3 file(s); resolved 5 of 5 references that name something this index defines (100.0%), 0 ambiguous, 7 matched no definition here; no extends or implements relationship is recorded for it' },
  ] } };

test('parseCoverage: overall and per language', () => {
  const c = parseCoverage(COVERAGE);
  assert.equal(c.ok, true);
  assert.deepEqual([c.resolved, c.named, c.byCompiler], [120, 122, 120]);
  assert.equal(Math.round(c.pct * 1000), 984);
  assert.deepEqual(c.languages.map((l) => [l.name, l.definitions, l.files, l.resolved, l.named]), [['Go', 170, 34, 115, 117], ['TypeScript', 9, 3, 5, 5]]);
});

const MIX = 'Query returned 4 row(s):\n\n| confidence | n |\n|---|---|\n| exact | 439 |\n| high | 42 |\n| low | 1 |\n| medium | 1 |\n';

test('parseTable reads a markdown table, parseConfidenceMix totals it', () => {
  assert.deepEqual(parseTable(MIX)[0], { confidence: 'exact', n: '439' });
  const m = parseConfidenceMix(MIX);
  assert.deepEqual([m.exact, m.high, m.medium, m.low, m.total], [439, 42, 1, 1, 483]);
  assert.ok(Math.abs(m.share.exact - 439 / 483) < 1e-9);
});

test('parseTable: no table gives no rows', () => {
  assert.deepEqual(parseTable('Query returned 0 row(s).'), []);
  assert.equal(parseConfidenceMix('').total, 0);
});

test('shareWords never rounds a real count down to nothing', () => {
  assert.equal(shareWords(439, 483), '91%');
  assert.equal(shareWords(1, 483), '<1%');
  assert.equal(shareWords(0, 483), '0%');
  assert.equal(shareWords(5, 0), '0%');
});

const COMPILER_FILES = 'Query returned 1 row(s):\n\n| language | tool | n |\n|---|---|---|\n| typescript | scip-typescript | 3 |\n';
const COMPILER_DETAILS = 'Query returned 2 row(s):\n\n| detail | n |\n|---|---|\n| go/types (built in) | 425 |\n| scip: scip-typescript v0.3.14 | 14 |\n';

test('languageProof: the tools that proved each language, from compiler files and the edges detail', () => {
  const p = languageProof(COMPILER_FILES, COMPILER_DETAILS);
  assert.deepEqual([...p.keys()].sort(), ['go', 'typescript']);
  assert.deepEqual(p.get('typescript'), { tools: ['scip-typescript'], files: 3 });
  assert.deepEqual(p.get('go'), { tools: ['Go type checker (built in)'], files: 0 });
  assert.equal(p.get('sql'), undefined);
});

test('languageProof: nothing recorded proves nothing', () => {
  assert.equal(languageProof('', '').size, 0);
  assert.equal(languageProof(COMPILER_FILES, 'Query returned 0 row(s).').has('go'), false);
});

test('toolName', () => {
  assert.equal(toolName('scip: scip-typescript v0.3.14'), 'scip-typescript');
  assert.equal(toolName('go/types (built in)'), 'Go type checker (built in)');
  assert.equal(toolName(''), '');
});

const BLIND = { result: { truncated: true, omitted: { count: 11, by_kind: [{ kind: 'unmapped_endpoint', count: 5 }, { kind: 'untested_critical', count: 5 }, { kind: 'missing_config', count: 1 }] },
  items: [{ kind: 'unresolved_call', name: 'cmd', path: 'README.md', line: 8, why: '[medium] Call to "cmd" could not be bound' }, { kind: 'unresolved_call', name: 'notify', path: 'README.md', line: 9 }] } };

test('parseBlindspots: shown plus omitted counts per kind, a lower bound when truncated', () => {
  const b = parseBlindspots(BLIND);
  assert.deepEqual(b.byKind, { unresolved_call: 2, unmapped_endpoint: 5, untested_critical: 5, missing_config: 1 });
  assert.equal(b.total, 13);
  assert.equal(b.truncated, true);
  assert.equal(b.first.unresolved_call.name, 'cmd');
});

test('parseBlindspots: the omitted line of the text is used when the answer has no structure', () => {
  const b = parseBlindspots({ text: 'x\nomitted: 11 (unmapped_endpoint=5 untested_critical=5 missing_config=1)\n\n=== INFERRED ===\n- unresolved_call cmd  README.md:8  ([medium] Call to "cmd" could not be bound)\n' });
  assert.deepEqual(b.byKind, { unresolved_call: 1, unmapped_endpoint: 5, untested_critical: 5, missing_config: 1 });
});

const HOT = { result: { summary: '30 file(s) ranked by change frequency x size, from the last 26 commit(s) touching 43 indexed file(s).', items: [
  { kind: 'file', name: 'service.go', path: 'services/checkout-api/internal/payments/service.go', why: 'score 100: 2 commit(s), 3.2 KB, 12 symbol(s), 36 inbound relationship(s), last changed 2026-04-14' },
  { kind: 'file', name: 'store.go', path: 'services/checkout-api/internal/store/store.go', why: 'score 89: 2 commit(s), 2.9 KB, 11 symbol(s), 10 inbound relationship(s), last changed 2026-02-24' },
  { kind: 'file', name: 'kafka.go', path: 'libs/payments-core/kafka/kafka.go', why: 'score 49: 2 commit(s), 1.6 KB, 9 symbol(s), 13 inbound relationship(s), last changed 2026-10-06' },
  { kind: 'file', name: 'post.go', path: 'services/ledger/ledger/post.go', why: 'score 48: 2 commit(s), 1.6 KB, 7 symbol(s), 27 inbound relationship(s), last changed 2026-05-06' },
] } };

test('parseHotspots and its summary', () => {
  const f = parseHotspots(HOT);
  assert.deepEqual(f[0], { name: 'service.go', path: 'services/checkout-api/internal/payments/service.go', score: 100, commits: 2, symbols: 12, last: '2026-04-14' });
  assert.deepEqual(parseHotspotsSummary(HOT), { ranked: 30, commits: 26, files: 43 });
});

test('folderOf: two segments, one when shallower, a root label for a top-level file', () => {
  assert.equal(folderOf('services/checkout-api/internal/x.go'), 'services/checkout-api');
  assert.equal(folderOf('db/schema.sql'), 'db');
  assert.equal(folderOf('README.md'), '(project root)');
});

test('foldersFromHotspots: score roll-up, share of the busiest, relative level', () => {
  const rows = foldersFromHotspots(parseHotspots(HOT));
  assert.deepEqual(rows.map((r) => [r.folder, r.files, r.score]), [['services/checkout-api', 2, 189], ['libs/payments-core', 1, 49], ['services/ledger', 1, 48]]);
  assert.deepEqual(rows.map((r) => r.level), ['High', 'Low', 'Low']);
  assert.equal(rows[0].share, 1);
});

const STRUCT = { result: { folders: [
  { path: 'services/checkout-api', name: 'checkout-api', kind: 'module', files: 19, symbols: 118, risk: 'medium', tested_pct: 53 },
  { path: 'libs/payments-core', name: 'payments-core', kind: 'module', files: 5, symbols: 28, risk: 'high', tested_pct: 33 },
  { path: 'services/ledger', name: 'ledger', kind: 'module', files: 7, symbols: 26, risk: 'medium', tested_pct: 16 },
  { path: '.', name: '.', kind: 'folder', files: 2, symbols: 15, risk: 'medium', tested_pct: 0 },
] } };

test('parseStructure: folders with files and risk', () => {
  const f = parseStructure(STRUCT);
  assert.deepEqual(f[0], { path: 'services/checkout-api', name: 'checkout-api', kind: 'module', files: 19, symbols: 118, risk: 'medium', tested: 53 });
  assert.equal(f.length, 4);
});

test('rankChangeFolders: each hotspot counts toward the deepest folder holding it; bars are relative', () => {
  const rows = rankChangeFolders(parseStructure(STRUCT), parseHotspots(HOT));
  assert.deepEqual(rows.map((r) => r.path), ['services/checkout-api', 'libs/payments-core', 'services/ledger', '.']);
  assert.equal(rows[0].share, 1);
  assert.equal(Math.round(rows[1].share * 100), 26);
  assert.equal(rows[3].share, 0);
});

test('rankChangeFolders: with no hotspots there is no bar and folders are ordered by risk', () => {
  const rows = rankChangeFolders(parseStructure(STRUCT), null);
  assert.equal(rows[0].path, 'libs/payments-core');
  assert.ok(rows.every((r) => r.share === null));
});

const BUS = { result: { items: [{ kind: 'directory', name: 'ledger', path: 'services/ledger/ledger', source: 'git', why: 'bus factor 1: 5 commit(s) by 1 name(s); A. Rao 100% (last change here 2026-11-21, idle 0d)' }] } };

test('parseBusfactor', () => {
  assert.deepEqual(parseBusfactor(BUS)[0], { name: 'ledger', path: 'services/ledger/ledger', busFactor: 1, commits: 5, authors: 1, topAuthor: 'A. Rao', topShare: 100, last: '2026-11-21', idleDays: 0 });
});

test('itemsFromText: the "- kind name  path:line  (why)" lines of a text-only answer', () => {
  const t = '=== INFERRED ===\n- endpoint POST /purge-keys  services/checkout-api/internal/api/admin.go:18  (handler: PurgeKeys)\n- table payments  (4 read(s), 3 write(s); declared in this repository)\n- method Capture  apps/billing-web/src/clients/payments.ts:22  [confidence=high source=source_code]\n';
  assert.deepEqual(itemsFromText(t), [
    { kind: 'endpoint', name: 'POST /purge-keys', path: 'services/checkout-api/internal/api/admin.go', line: 18, why: 'handler: PurgeKeys' },
    { kind: 'table', name: 'payments', why: '4 read(s), 3 write(s); declared in this repository' },
    { kind: 'method', name: 'Capture', path: 'apps/billing-web/src/clients/payments.ts', line: 22, why: 'confidence=high source=source_code' },
  ]);
  assert.equal(toolItems({ text: t }).length, 3);
  assert.deepEqual(toolItems(null), []);
});

// The text of `graphlume policy check` on the fixture. The registered `policy` tool is assumed to carry the same blocks.
const POLICY = { text: 'Policy check, main..HEAD, 0 changed file(s)\n\nERROR   graphlume.policy.architecture\n        architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, PurgeKeys CALLS Exec\n        at services/checkout-api/internal/api/admin.go:25, exact confidence\n\nERROR   graphlume.policy.architecture\n        architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Exec\n        at services/checkout-api/internal/api/capture.go:25, exact confidence\n\nERROR   graphlume.policy.architecture\n        architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Query\n        at services/checkout-api/internal/api/refund.go:20, exact confidence\n\npolicy FAILED: 3 error(s), 0 warning(s); rules checked: no_new_cycles, architecture\n' };

test('parsePolicy: violations counted per rule', () => {
  const p = parsePolicy(POLICY);
  assert.deepEqual(p.rules, [{ id: 'handlers-never-touch-the-database', violations: 3, severity: 'error' }]);
  assert.deepEqual([p.failing, p.violations], [1, 3]);
  assert.deepEqual(parsePolicy({ text: 'policy passed' }).rules, []);
});

test('parsePolicy: the structured violations of the tool answer are preferred', () => {
  const v = (message) => ({ message, severity: 'error', rule: 'architecture', rule_id: 'graphlume.policy.architecture' });
  const p = parsePolicy({ text: 'ignored', result: { passed: false, errors: 2, violations: [v('architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, A CALLS Exec'), v('architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, B CALLS Exec'), { message: 'a new cycle', severity: 'warning', rule: 'no_new_cycles', rule_id: 'graphlume.policy.no_new_cycles' }] } });
  assert.deepEqual(p.rules, [{ id: 'handlers-never-touch-the-database', violations: 2, severity: 'error' }, { id: 'graphlume.policy.no_new_cycles', violations: 1, severity: 'warning' }]);
  assert.equal(p.failing, 2);
});

test('attentionRows: most urgent first, only from tools that answered; each row opens the item it names', () => {
  const rows = attentionRows({ policy: parsePolicy(POLICY), blindspots: parseBlindspots(BLIND), busfactor: parseBusfactor(BUS) });
  assert.deepEqual(rows.map((r) => r.group), ['rule', 'risk', 'risk', 'ownership', 'risk', 'risk']);
  assert.equal(rows[0].title, 'Rule “handlers-never-touch-the-database” is failing');
  assert.equal(rows[0].route, '/rules/handlers-never-touch-the-database');
  assert.equal(rows[0].sub, '3 violations in the latest index.');
  // a cut list does not make these counts lower bounds: the omitted rows are counted
  assert.equal(rows[1].title, '5 busy functions with no test');
  assert.deepEqual([rows[1].route, rows[1].query], ['/health', { kind: 'untested_critical' }]);
  assert.equal(rows[3].title, 'The ledger folder has one active maintainer');
  // G1-14: the named folder: who knows it (People), scoped to that folder
  assert.deepEqual([rows[3].route, rows[3].query], ['/people', { scope: 'services/ledger/ledger' }]);
  assert.equal(attentionRows({}).length, 0);
  assert.equal(attentionRows({ blindspots: { byKind: { unresolved_call: 1 }, truncated: false } })[0].title, '1 call could not be traced');
  // one finding with a place opens that finding
  const one = attentionRows({ blindspots: parseBlindspots({ result: { items: [{ kind: 'untested_critical', name: 'Capture', path: 'svc/pay.go', line: 12 }] } }) });
  assert.deepEqual([one[0].route, one[0].query], ['/symbol/Capture', { path: 'svc/pay.go', line: 12 }]);
});

// G1-03: "At least" only on a kind the detector stopped at its cap; never on exact counts.
const CAPPED = { result: { truncated: true, summary: 'INCOMPLETE — 96 result(s) were cut from this answer. At least 146 code intelligence blindspots: 2 categories stopped at 50 findings each, so their counts are lower bounds.',
  omitted: { count: 96, by_kind: [{ kind: 'missing_config', count: 50 }, { kind: 'orphan_table', count: 42 }, { kind: 'untested_critical', count: 4 }] },
  items: [...Array.from({ length: 8 }, (_, i) => ({ kind: 'orphan_table', name: 't' + i })), ...Array.from({ length: 32 }, (_, i) => ({ kind: 'unmapped_endpoint', name: 'GET /r' + i, path: 'api.py', line: i + 1 })), ...Array.from({ length: 10 }, (_, i) => ({ kind: 'unresolved_call', name: 'c' + i, path: 'a.py', line: i + 1 }))] } };

test('parseBlindspots: per-kind lower bounds from the detector cap', () => {
  const b = parseBlindspots(CAPPED);
  assert.equal(b.cap, 50);
  assert.deepEqual(b.capped.sort(), ['missing_config', 'orphan_table']);
  assert.equal(b.atLeast('untested_critical'), false);
  const rows = attentionRows({ blindspots: b });
  const title = (id) => rows.find((r) => r.id === id).title;
  assert.equal(title('untested'), '4 busy functions with no test');
  assert.equal(title('unmapped'), '32 routes with no handler recorded');
  assert.equal(title('config'), 'At least 50 settings read but never declared');
  assert.equal(title('unresolved'), '10 calls could not be traced');
});

// G1-04 and G1-13: the Needs you figures are real totals; no rules is not "0 failing".
test('needsTotals: totals from the answers, not the rows shown', () => {
  const bus = parseBusfactor({ result: { summary: '15 of 146 measured directory(ies) listed, most concentrated first. Bus factor of 1: 139 of the 146 measured.', items: BUS.result.items } });
  assert.deepEqual(parseBusfactorSummary({ result: { summary: 'Bus factor of 1: 139 of the 146 measured.' } }), { ones: 139, measured: 146 });
  const t = needsTotals({ blindspots: parseBlindspots(CAPPED), busfactor: bus, policy: parsePolicy({ result: { passed: true, evaluated: [], violations: [] }, text: 'No policy rule was evaluated: the repository has no policy: block.' }) });
  assert.equal(t.ownership, 139);
  assert.equal(t.ownershipAtLeast, false);
  assert.equal(t.risks, 4 + 32 + 50 + 10);
  assert.equal(t.risksAtLeast, true);
  assert.equal(t.failing, null);
  assert.equal(needsTotals({ policy: parsePolicy(POLICY) }).failing, 1);
});
