import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseChanges, parseRange, toolMessage, rangeOf, riskTone, qualifiedName, changedByFile, pickForOwners, parseOwners, mergeOwners, buildComment, firstSentence, reviewerLine, shortLimit,
  parseRisk, riskWord, plainRangeError, parseChangesPage, groupDigits,
} from '../../../internal/studio/assets/screens/prs/parse.js';

// Samples are answers of the synthetic fixture (payments-platform), range HEAD~4..HEAD.
const SUMMARY = 'HEAD~4..HEAD changes 28 symbol(s) in 4 file(s) and can reach 21 more, 4 of them tests. Risk high or higher (81/100; the analysis was cut at depth 3).';
const CHANGES = {
  summary: SUMMARY,
  notes: [
    'NOT VISIBLE (unresolved_references): 214 reference(s) in this run were never bound to a definition: 212 matched no definition in this index at all. Any one of them could be a use of this symbol.',
    'NOT VISIBLE (unexpanded_frontier): The traversal stopped before exhausting the reachable set (depth limit 3 reached). Symbols beyond that boundary are affected-status unknown, not unaffected.',
    'NOT VISIBLE (unexpanded_frontier): The traversal stopped before exhausting the reachable set (depth limit 3 reached, and 9 node(s) at the limit were not expanded).',
  ],
  verdict: { status: 'incomplete' },
  items: [
    { fqn: 'libs/payments-core/kafka/kafka.go:Writer', kind: 'changed', name: 'Writer', path: 'libs/payments-core/kafka/kafka.go', why: 'modified in this range; 3 direct, 16 further' },
    { fqn: 'services/ledger/ledger/consumer.go:Consumer.Run', kind: 'changed', name: 'Run', path: 'services/ledger/ledger/consumer.go', why: 'modified in this range; 1 direct, 0 further' },
    { fqn: 'config:policy.no_new_cycles', kind: 'changed', name: 'policy.no_new_cycles', path: '.graphlume.yml', why: 'added in this range; 0 direct, 0 further' },
    { confidence: 'exact', fqn: 'services/checkout-api/internal/api/capture_test.go:TestCaptureRoute_201', kind: 'test', name: 'TestCaptureRoute_201', path: 'services/checkout-api/internal/api/capture_test.go', why: '2 hop(s) from a changed symbol' },
    { confidence: 'exact', fqn: 'services/checkout-api/internal/payments/notifier.go:Notifier', kind: 'reached', name: 'Notifier', path: 'services/checkout-api/internal/payments/notifier.go', why: '1 hop(s) from a changed symbol' },
  ],
  truncated_reason: 'depth limit 3 reached',
};

test('parseChanges: figures come from the summary, rows from the items', () => {
  const c = parseChanges({ text: '', result: CHANGES });
  assert.equal(c.status, 'ok');
  assert.equal(c.range, 'HEAD~4..HEAD');
  assert.deepEqual([c.symbols, c.files, c.reached, c.tests], [28, 4, 21, 4]);
  assert.equal(c.risk, 'high');
  assert.equal(c.score, 81);
  assert.equal(c.depth, 3);
  assert.equal(c.changed.length, 3);
  assert.deepEqual({ ...c.changed[0] }, { name: 'Writer', qualified: 'Writer', path: 'libs/payments-core/kafka/kafka.go', why: 'modified in this range; 3 direct, 16 further', direct: 3, further: 16, added: false, config: false });
  assert.equal(c.changed[1].qualified, 'Consumer.Run');
  assert.equal(c.changed[2].config, true);
  assert.equal(c.changed[2].added, true);
  assert.equal(c.testItems.length, 1);
  assert.equal(c.reachedItems[0].hops, 1);
  assert.equal(c.reachedItems[0].confidence, 'exact');
  assert.equal(c.listTruncated, true);
});

test('parseChanges: limits are kept once per kind, with the tool\'s words', () => {
  const c = parseChanges({ text: '', result: CHANGES });
  assert.deepEqual(c.limits.map((l) => l.kind), ['unresolved_references', 'unexpanded_frontier']);
  assert.match(c.limits[0].text, /^214 reference\(s\)/);
});

test('parseChanges: text-only answer', () => {
  const text = ['=== SYSTEM METADATA ===', SUMMARY, 'index_revision: 1  status: ready', '', '=== INFERRED ===',
    '- changed Writer  libs/payments-core/kafka/kafka.go  (modified in this range; 3 direct, 16 further)',
    '- test TestCaptureRoute_201  services/checkout-api/internal/api/capture_test.go  [confidence=exact]  (2 hop(s) from a changed symbol)', ''].join('\n');
  const c = parseChanges({ text });
  assert.equal(c.status, 'ok');
  assert.equal(c.changed[0].direct, 3);
  assert.equal(c.testItems[0].name, 'TestCaptureRoute_201');
});

test('parseChanges: an unreadable range and an empty range', () => {
  const bad = parseChanges({ text: '', result: { summary: 'The range nope..HEAD could not be read: impact: changed files nope..HEAD: git: resolve revision "nope": reference not found.', notes: ['Check that both revisions exist in this repository.'] } });
  assert.equal(bad.status, 'bad_range');
  assert.match(bad.message, /^The range nope\.\.HEAD could not be read/);
  const empty = parseChanges({ text: '', result: { summary: 'HEAD..HEAD changes 0 symbol(s) in 0 file(s) and can reach 0 more, 0 of them tests. Risk  (0/100).' } });
  assert.equal(empty.status, 'empty');
  assert.equal(empty.risk, '');
});

test('parseChanges: a cut list is flagged and the figures still come from the summary', () => {
  const c = parseChanges({ text: '', result: { summary: 'INCOMPLETE — 100 result(s) were cut from this answer. HEAD~12..HEAD changes 128 symbol(s) in 25 file(s) and can reach 36 more, 5 of them tests. Risk high or higher (85/100; the analysis was cut at depth 2).', items: CHANGES.items.slice(0, 2) } });
  assert.equal(c.range, 'HEAD~12..HEAD');
  assert.equal(c.symbols, 128);
  assert.equal(c.listTruncated, true);
});

test('parseRange and rangeOf', () => {
  assert.deepEqual(parseRange('main..feature'), { base: 'main', head: 'feature' });
  assert.deepEqual(parseRange('main'), { base: 'main', head: 'HEAD' });
  assert.deepEqual(parseRange('main..'), { base: 'main', head: 'HEAD' });
  assert.deepEqual(parseRange('a...b'), { base: 'a', head: 'b' });
  assert.deepEqual(parseRange('origin/main..HEAD~2'), { base: 'origin/main', head: 'HEAD~2' });
  assert.deepEqual(parseRange(''), { base: '', head: 'HEAD' });
  assert.equal(rangeOf(' main ', ''), 'main..HEAD');
});

test('riskTone, qualifiedName', () => {
  assert.equal(riskTone('high'), 'crit');
  assert.equal(riskTone('Low'), 'ex');
  assert.equal(riskTone(''), 'mut');
  assert.equal(qualifiedName('a/b.go:Type.Method', 'Method'), 'Type.Method');
  assert.equal(qualifiedName('', 'x'), 'x');
});

test('changedByFile and pickForOwners', () => {
  const c = parseChanges({ text: '', result: CHANGES });
  assert.deepEqual(changedByFile(c.changed).map((f) => [f.path, f.symbols]), [['libs/payments-core/kafka/kafka.go', 1], ['services/ledger/ledger/consumer.go', 1], ['.graphlume.yml', 1]]);
  const pick = pickForOwners(c.changed, 3);
  assert.deepEqual(pick.map((p) => p.qualified), ['Writer', 'Consumer.Run']);
});

test('parseOwners reads people; mergeOwners ranks by how many symbols they have context on', () => {
  const people = parseOwners({ text: '', result: { items: [{ kind: 'person', name: 'A. Rao', path: 'x.go', why: 'changed 2 of the reached symbol(s) (100%) across 2 file(s), in 2 commit(s), most recently 2026-11-21' }] } });
  assert.equal(people.length, 1);
  assert.equal(people[0].name, 'A. Rao');
  const merged = mergeOwners([
    { symbol: 'Writer', people: [{ name: 'M. Chen', why: 'a' }, { name: 'A. Rao', why: 'b' }] },
    { symbol: 'Consumer.Run', people: [{ name: 'A. Rao', why: 'c' }] },
  ]);
  assert.deepEqual(merged.map((m) => [m.name, m.symbols]), [['A. Rao', ['Writer', 'Consumer.Run']], ['M. Chen', ['Writer']]]);
  assert.equal(reviewerLine({ ...people[0], symbols: ['Writer'] }), 'Changed 2 of the symbols this reaches (100%), last on 2026-11-21');
  assert.equal(reviewerLine({ why: 'x', symbols: ['Writer'] }), 'Recent changes near Writer');
});

test('buildComment: Markdown with the figures, the lists, the reviewers and the limits', () => {
  const c = parseChanges({ text: '', result: CHANGES });
  const md = buildComment({ range: 'HEAD~4..HEAD', changes: c, reviewers: [{ name: 'A. Rao' }] });
  assert.match(md, /^## GraphLume review of `HEAD~4\.\.HEAD`\n\n\*\*Risk: High or higher\*\* \(81 of 100\)\. This change touches 28 symbols in 4 files and can reach 21 more, 4 of them tests\./);
  assert.match(md, /### Changed files\n- `libs\/payments-core\/kafka\/kafka\.go` \(1 symbol\)/);
  assert.match(md, /### Tests that reach them\n- `TestCaptureRoute_201` in `services\/checkout-api\/internal\/api\/capture_test\.go` \(exact\)/);
  assert.match(md, /### Who has recent context\n- A\. Rao\n/);
  assert.match(md, /### What GraphLume could not see\n- 214 reference\(s\) in this run were never bound to a definition\.\n- The traversal stopped before exhausting the reachable set\./);
  assert.ok(md.endsWith('\n'));
  assert.ok(!/\n{3,}/.test(md));
});

test('firstSentence', () => {
  assert.equal(firstSentence('One thing. Another.'), 'One thing.');
  assert.equal(firstSentence('No full stop'), 'No full stop');
});

test('shortLimit keeps the first clause of a long note', () => {
  assert.equal(shortLimit('214 reference(s) in this run were never bound to a definition: 212 matched no definition. Any one could matter.'), '214 reference(s) in this run were never bound to a definition.');
  assert.equal(shortLimit('The traversal stopped before exhausting the reachable set (depth limit 3 reached). Symbols beyond are unknown.'), 'The traversal stopped before exhausting the reachable set.');
  assert.equal(shortLimit('Short one.'), 'Short one.');
});

test('toolMessage: one plain line; a timeout says so', () => {
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: cancelled\nanalyse a..b: context deadline exceeded\nhint: The call was cancelled by the caller.\n'), 'The server ran out of time on this request (analyse a..b: context deadline exceeded).');
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: invalid_argument\nnothing to dry-run: pass diff\nhint: Pass diff.\n'), 'nothing to dry-run: pass diff');
  assert.equal(toolMessage(''), 'The tool reported an error.');
});

test('F16 parseRisk reads the risk as the tool states it, "or higher" and score included', () => {
  assert.deepEqual(parseRisk('Risk moderate or higher (score 25 counts only the callers that were bound).'), { risk: 'moderate', orHigher: true, score: 25, depth: undefined });
  assert.deepEqual(parseRisk('Risk high (61/100).'), { risk: 'high', orHigher: false, score: 61, depth: undefined });
  assert.deepEqual(parseRisk('Risk low or higher (5/100; the analysis was cut at depth 3).'), { risk: 'low', orHigher: true, score: 5, depth: 3 });
  assert.equal(parseRisk('Risk unknown: nothing was bound.').risk, 'unknown');
  const c = parseChanges({ text: '', result: { summary: 'HEAD~1..HEAD changes 13 symbol(s) in 2 file(s) and can reach 1 more, 1 of them tests. Risk moderate or higher (score 25 counts only the callers that were bound).', items: [] } });
  assert.equal(riskWord(c), 'Moderate or higher');
  assert.equal(c.score, 25);
  assert.equal(riskTone(c.risk), 'me');
});

test('F18 plainRangeError names the missing revision instead of the internal chain', () => {
  assert.equal(plainRangeError('The range nosuch..HEAD could not be read: impact: changed files nosuch..HEAD: git: resolve revision "nosuch": reference not found.'), 'There is no branch, tag or commit called “nosuch” in this repository.');
  assert.equal(plainRangeError('The range a..b could not be read: something odd.'), 'The range a..b could not be read.');
});

test('F14/F15 parseChangesPage: one list per answer, with its page', () => {
  const ans = (kind, items, page) => ({ text: '', result: { summary: 'a..b changes 300 symbol(s) in 40 file(s) and can reach 9 more, 3 of them tests. Risk high (70/100).', items, page } });
  const f = parseChangesPage(ans('file', [{ kind: 'file', name: 'x.go', path: 'svc/x.go', why: 'changed in this range; 2 changed symbol(s)' }], { offset: 0, limit: 25, total: 40, returned: 1, next_offset: 25 }), 'file');
  assert.deepEqual(f.rows, [{ path: 'svc/x.go', why: 'changed in this range; 2 changed symbol(s)' }]);
  assert.deepEqual(f.page, { total: 40, offset: 0, nextOffset: 25 });
  const t = parseChangesPage(ans('test', [{ kind: 'test', name: 'TestX', fqn: 'svc/x_test.go:TestX', path: 'svc/x_test.go', confidence: 'exact', why: '2 hop(s) from a changed symbol' }], { offset: 0, limit: 25, total: 3, returned: 1 }), 'test');
  assert.equal(t.rows[0].qualified, 'TestX');
  assert.equal(t.rows[0].path, 'svc/x_test.go');
  assert.equal(t.page.nextOffset, 0);
});

test('F19 groupDigits puts separators in counts, not inside identifiers', () => {
  assert.equal(groupDigits('6400 changed files, 1234567 references'), '6,400 changed files, 1,234,567 references');
  assert.equal(groupDigits('commit abc12345 and v1.2345'), 'commit abc12345 and v1.2345');
  assert.equal(shortLimit('1234567 reference(s) in this run were never bound to a definition: x.'), '1,234,567 reference(s) in this run were never bound to a definition.');
});
