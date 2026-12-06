// Parsers of the Health screen. Samples are the answers of the public fixture workspace (tests/testdata/payments-platform, indexed).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseCoverage, parseBlindspots, parseHotspots, parseDeadcode, parseGraphTable, trustChecks, indexVerdict, unparsedFiles,
  isReadOnlyQuery, leadingWord, explainQueryError, highlightSql, BLINDSPOT_CAP, explainNotRun } from '../../../internal/studio/assets/screens/health/parse.js';

const PROV = { age_seconds: 170, built_at_sha: '4da3a32142a961c925084b350485909a2d51cab3', head_sha: '4da3a32142a961c925084b350485909a2d51cab3', head_matches_build: true, exact_share: 1, caveat: 'This compares commits only.' };

const COVERAGE = {
  result: {
    summary: 'resolved 120 of 122 references that name something this index defines (98.4%), 120 of them by an imported compiler index; 2 ambiguous, 212 matched no definition here at all (mostly calls into libraries), 334 references in total.',
    items: [
      { kind: 'language', name: 'Go', why: '170 definition(s) in 34 file(s); resolved 115 of 117 references that name something this index defines (98.3%), 2 ambiguous, 196 matched no definition here' },
      { kind: 'language', name: 'TypeScript', why: '9 definition(s) in 3 file(s); resolved 5 of 5 references that name something this index defines (100.0%), 0 ambiguous, 7 matched no definition here; no extends or implements relationship is recorded for it' },
    ],
    provenance: PROV,
  },
};

const BLINDSPOTS = {
  result: {
    summary: 'INCOMPLETE — 11 result(s) were cut from this answer. At least 61 code intelligence blindspots: 1 categories stopped at 50 findings each, so their counts are lower bounds.',
    truncated: true,
    omitted: { count: 11, by_kind: [{ kind: 'unmapped_endpoint', count: 5 }, { kind: 'untested_critical', count: 5 }, { kind: 'missing_config', count: 1 }] },
    items: Array.from({ length: 50 }, (_, i) => ({ kind: 'unresolved_call', name: i === 0 ? 'cmd' : 'call' + i, path: 'README.md', line: 8 + i, why: '[medium] Call could not be bound to any definition' })),
    provenance: PROV,
  },
};

test('parseCoverage: figures from the summary and the per-language rows', () => {
  const c = parseCoverage(COVERAGE);
  assert.equal(c.resolved, 120);
  assert.equal(c.total, 122);
  assert.equal(c.percent, 98.4);
  assert.equal(c.ambiguous, 2);
  assert.equal(c.unmatched, 212);
  assert.equal(c.byCompiler, 120);
  assert.deepEqual(c.languages.map((l) => [l.name, l.resolved, l.total, l.percent]), [['Go', 115, 117, 98.3], ['TypeScript', 5, 5, 100]]);
  assert.equal(c.provenance.headMatches, true);
  assert.equal(c.provenance.builtSha.slice(0, 7), '4da3a32');
});

test('parseCoverage: an answer it cannot read gives nulls, never invented numbers', () => {
  const c = parseCoverage({ result: { summary: 'something else' } });
  assert.equal(c.percent, null);
  assert.equal(c.resolved, null);
  assert.deepEqual(c.languages, []);
  assert.equal(parseCoverage(null).total, null);
});

test('parseBlindspots: counts add the omitted ones; a kind at the cap is a lower bound', () => {
  const b = parseBlindspots(BLINDSPOTS);
  assert.equal(b.total, 61);
  assert.equal(b.atLeast, true);
  assert.equal(b.truncated, true);
  const byKind = Object.fromEntries(b.groups.map((g) => [g.kind, g]));
  assert.equal(byKind.unresolved_call.count, 50);
  assert.equal(byKind.unresolved_call.atLeast, true);
  assert.equal(BLINDSPOT_CAP, 50);
  assert.equal(byKind.unmapped_endpoint.count, 5);
  assert.equal(byKind.unmapped_endpoint.atLeast, false);
  assert.equal(byKind.unmapped_endpoint.examples.length, 0);
  assert.deepEqual(b.groups.map((g) => g.kind), ['unresolved_call', 'untested_critical', 'unmapped_endpoint', 'missing_config']);
  assert.equal(b.groups[0].kind, 'unresolved_call');
  assert.deepEqual(b.groups[0].examples[0], { name: 'cmd', path: 'README.md', line: 8, why: '[medium] Call could not be bound to any definition' });
});

test('trustChecks and indexVerdict: only what the tools state', () => {
  const cov = parseCoverage(COVERAGE);
  const blind = parseBlindspots(BLINDSPOTS);
  const checks = trustChecks(cov, blind);
  assert.deepEqual(checks.map((c) => [c.id, c.tone]), [['head', 'ok'], ['bound', 'ok'], ['parse', 'ok']]);
  assert.equal(checks[0].detail, 'Built at 4da3a32');
  assert.equal(checks[1].detail, '120 of 122 (98.4%)');
  assert.deepEqual(indexVerdict(checks), { word: 'Trustworthy', passing: 3, total: 3, ok: true });
});

test('trustChecks: a stale index, a low binding rate and unparsed files each fail their own check', () => {
  const stale = parseCoverage({ result: { ...COVERAGE.result, summary: 'resolved 50 of 100 references that name something this index defines (50.0%), 0 ambiguous', provenance: { ...PROV, head_matches_build: false, head_sha: 'ffff0000aaaa' } } });
  const blind = parseBlindspots({ result: { items: [{ kind: 'unparsed_file', name: 'a.go', path: 'a.go' }], omitted: { by_kind: [{ kind: 'unparsed_file', count: 2 }] } } });
  assert.deepEqual(unparsedFiles(blind), { count: 3, atLeast: false });
  const checks = trustChecks(stale, blind);
  assert.deepEqual(checks.map((c) => c.tone), ['warn', 'warn', 'warn']);
  assert.match(checks[0].detail, /now at ffff000/);
  assert.equal(checks[2].label, '3 files failed to parse');
  const v = indexVerdict(checks);
  assert.equal(v.word, 'Check these');
  assert.equal(v.passing, 0);
  assert.equal(indexVerdict([]), null);
});

test('trustChecks: missing inputs give fewer checks, not made-up ones', () => {
  assert.deepEqual(trustChecks(null, null), []);
  assert.equal(trustChecks(parseCoverage(COVERAGE), null).length, 2);
});

test('parseHotspots: one row per file, with the commit count from its why', () => {
  const h = parseHotspots({ result: {
    summary: '10 file(s) ranked by change frequency x size, from the last 26 commit(s) touching 43 indexed file(s).',
    items: [
      { kind: 'file', name: 'service.go', path: 'services/checkout-api/internal/payments/service.go', why: 'score 100: 2 commit(s), 3.2 KB, 12 symbol(s), 36 inbound relationship(s), last changed 2026-04-14' },
      { kind: 'file', name: 'store.go', path: 'services/checkout-api/internal/store/store.go', why: 'score 89: 2 commit(s), 2.9 KB, 11 symbol(s), 10 inbound relationship(s), last changed 2026-02-24' },
    ],
  } });
  assert.equal(h.files.length, 2);
  assert.deepEqual([h.files[0].commits, h.files[0].score, h.files[1].commits], [2, 100, 2]);
  assert.deepEqual(h.files[0].partners, []);
});

test('parseHotspots: changes_with rows attach to the file above them (shape from internal/mcp/structure.go)', () => {
  const h = parseHotspots({ result: { items: [
    { kind: 'file', name: 'a.go', path: 'pkg/a.go', why: 'score 100: 5 commit(s), 1.0 KB' },
    { kind: 'changes_with', name: 'a_test.go', path: 'pkg/a_test.go', why: 'committed with a.go in 4 of its 5 commit(s)' },
    { kind: 'changes_with', name: 'b.go', path: 'pkg/b.go', why: 'committed with a.go in 3 of its 5 commit(s)' },
    { kind: 'file', name: 'c.go', path: 'pkg/c.go', why: 'score 40: 2 commit(s), 1.0 KB' },
  ] } });
  assert.deepEqual(h.files.map((f) => f.partners.map((p) => [p.path, p.together])), [[['pkg/a_test.go', 4], ['pkg/b.go', 3]], []]);
});

test('parseDeadcode: totals from the summary line, grade from the why', () => {
  const d = parseDeadcode({ result: {
    summary: '4 definition(s) have no caller in the index: 0 likely unused, 4 possibly. Showing 4.',
    notes: ['A definition with no caller in the index is not proven unused.'],
    items: [
      { kind: 'method', name: 'Create', path: 'apps/billing-web/src/clients/payments.ts', line: 7, why: 'possibly unused, 8 line(s): no caller in the index' },
      { kind: 'function', name: 'gone', path: 'x.go', line: 3, why: 'likely unused, 2 line(s): nothing names it' },
    ],
  } });
  assert.deepEqual([d.total, d.likely, d.possible, d.shown], [4, 0, 4, 4]);
  assert.deepEqual(d.items.map((i) => i.grade), ['possible', 'likely']);
  assert.equal(d.items[0].line, 7);
  assert.equal(d.notes.length, 1);
});

const TABLE = 'Query returned 3 row(s):\n\n| name | kind |\n|---|---|\n| capturePayment | constant |\n| Capture | method |\n| CaptureHandler | class |\n';

test('parseGraphTable: columns, rows and the row count from the text', () => {
  const t = parseGraphTable(TABLE);
  assert.deepEqual(t.columns, ['name', 'kind']);
  assert.deepEqual(t.rows, [['capturePayment', 'constant'], ['Capture', 'method'], ['CaptureHandler', 'class']]);
  assert.equal(t.count, 3);
  assert.equal(t.capped, null);
  assert.equal(t.ambiguous, 0);
});

test('parseGraphTable: empty cells, a capped answer, no rows, a pipe inside a value', () => {
  const t = parseGraphTable('Query returned 2 row(s) (capped at limit 2):\n\n| a | b | c |\n|---|---|---|\n| 1 |  | NULL |\n| x|y | 2 | 3 |\n');
  assert.deepEqual(t.rows, [['1', '', 'NULL'], ['x|y', '2', '3']]);
  assert.equal(t.capped, 2);
  assert.equal(t.ambiguous, 0);
  const none = parseGraphTable('Query returned 0 row(s):\n\n| name | kind |\n|---|---|\n');
  assert.deepEqual(none.rows, []);
  assert.deepEqual(none.columns, ['name', 'kind']);
  const shifted = parseGraphTable('Query returned 1 row(s):\n\n| a | b |\n|---|---|\n| x | y | z |\n');
  assert.equal(shifted.ambiguous, 1);
  assert.deepEqual(parseGraphTable('').columns, []);
});

test('isReadOnlyQuery: only SELECT and WITH may be sent', () => {
  assert.equal(isReadOnlyQuery('SELECT 1'), true);
  assert.equal(isReadOnlyQuery('  select name from symbols;'), true);
  assert.equal(isReadOnlyQuery('-- find it\nWITH x AS (SELECT 1) SELECT * FROM x'), true);
  assert.equal(isReadOnlyQuery('/* c */ SELECT 1'), true);
  for (const bad of ['DELETE FROM symbols', 'drop table symbols', 'UPDATE symbols SET name = 1', 'INSERT INTO symbols VALUES (1)', 'PRAGMA table_info(symbols)', 'ATTACH DATABASE x AS y', '', '   ', '-- only a comment', 'EXPLAIN SELECT 1']) {
    assert.equal(isReadOnlyQuery(bad), false, JSON.stringify(bad));
  }
  assert.equal(leadingWord('  Select 1'), 'SELECT');
});

test('explainQueryError: the tool\'s messages in plain words', () => {
  const text = (m) => '=== SYSTEM METADATA ===\nerror_code: bad_request\nquery error: ' + m + '\nhint: Query rejected or failed: ' + m + '\n';
  assert.equal(explainQueryError(text('query: SQL logic error: no such column: path (1)')).title, 'There is no column called path.');
  assert.match(explainQueryError(text('query: SQL logic error: no such table: nope (1)')).text, /symbols, edges, files/);
  assert.equal(explainQueryError(text('query: only read-only SELECT and WITH queries are permitted')).title, 'This box only reads.');
  assert.equal(explainQueryError(text("query: multi-statement queries containing ';' are not permitted")).title, 'One statement at a time.');
  assert.equal(explainQueryError('=== SYSTEM METADATA ===\nerror_code: invalid_argument\nempty query\nhint: query is required\n').title, 'Nothing to run.');
  const other = explainQueryError(text('query: SQL logic error: near "FROM": syntax error (1)'));
  assert.equal(other.title, 'The SQL could not be read.');
  assert.match(other.raw, /syntax error/);
});

test('highlightSql: keeps the text exactly; marks keywords, strings and comments', () => {
  const sql = "SELECT name, kind FROM symbols\nWHERE name LIKE 'Capture%' LIMIT 3; -- done";
  const spans = highlightSql(sql);
  assert.equal(spans.map((s) => (Array.isArray(s) ? s[1] : s)).join(''), sql);
  const by = (tok) => spans.filter((s) => Array.isArray(s) && s[0] === tok).map((s) => s[1]);
  assert.deepEqual(by('kw'), ['SELECT', 'FROM', 'WHERE', 'LIKE', 'LIMIT']);
  assert.deepEqual(by('str'), ["'Capture%'"]);
  assert.deepEqual(by('cm'), ['-- done']);
  assert.deepEqual(highlightSql(''), []);
  assert.equal(highlightSql("x = 'it''s").map((s) => (Array.isArray(s) ? s[1] : s)).join(''), "x = 'it''s");
});

test('explainNotRun: writes are refused as writes, typos are not', () => {
  assert.equal(explainNotRun('DELETE FROM symbols').title, 'This box only reads.');
  assert.equal(explainNotRun('-- hi\nINSERT INTO files VALUES (1)').title, 'This box only reads.');
  assert.equal(explainNotRun('pragma writable_schema = 1').title, 'This box only reads.');
  assert.equal(explainNotRun('SELEC name FROM symbols').title, 'Did you mean SELECT?');
  assert.equal(explainNotRun('wiht x AS (SELECT 1) SELECT * FROM x').title, 'Did you mean WITH?');
  assert.match(explainNotRun('show tables').title, /not a query this box can run/);
  assert.equal(explainNotRun('   ').title, 'Nothing to run.');
});
