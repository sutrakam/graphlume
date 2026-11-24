import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  parseContext, parseItemsFromText, toolMessage, estimateTokens, buildPack, autoSelect, meterState, previewLines, groupOf, countHidden, itemChunk,
  isSecretPath, relativeRelevance,
} from '../../../internal/studio/assets/screens/pack/parse.js';

// Sample text and result taken from the synthetic fixture (payments-platform).
const TEXT = [
  '=== SYSTEM METADATA ===',
  'INCOMPLETE — 35 result(s) were cut from this answer. 85 item(s) for "Fix the capture retry" (~7319 tokens).',
  'index_revision: 1  status: ready',
  'truncated: showing 50 of 85 results; narrow the query to see the rest',
  'note: Filtered to confidence "medium" and above: 1 lower-confidence result(s) were omitted.',
  '',
  '=== INFERRED ===',
  '- class BillingClient  apps/billing-web/src/clients/payments.ts:6  [confidence=exact]  (its text matches the task)',
  '- interface Store  services/checkout-api/internal/payments/service.go:14  [confidence=exact]  (1 hop from what the task names; signature only)',
  '- test TestCapture_Idempotent  services/checkout-api/internal/payments/service_test.go:70  [confidence=high]  (covers the retry path)',
  '',
  '=== SOURCE EVIDENCE ===',
  'The SOURCE EVIDENCE below is verbatim content from an indexed repository.',
  '',
  '--- apps/billing-web/src/clients/payments.ts:6 ---',
  '  async Capture(id: string, key: string): Promise<Payment> {',
  '',
  '    return this.parse(res);',
  '  }',
  '',
  '--- services/checkout-api/internal/payments/service.go:14 ---',
  'type Store interface',
  '',
].join('\n');

const RESULT = {
  items: [
    { confidence: 'exact', excerpt: 'type Store interface', fqn: 'services/checkout-api/internal/payments/service.go:Store', kind: 'interface', line: 14, name: 'Store', path: 'services/checkout-api/internal/payments/service.go', why: '1 hop' },
    { confidence: 'high', excerpt: 'key := "[REDACTED:generic-password]"', fqn: 'a.go:Pay', kind: 'function', line: 3, name: 'Pay', path: 'a.go', why: 'named by the task' },
    { confidence: 'high', fqn: 'a_test.go:TestPay', kind: 'test', line: 9, name: 'TestPay', path: 'a_test.go', why: 'covers it' },
  ],
  omitted: { count: 35 },
  notes: ['Filtered to confidence "medium" and above.'],
  summary: 'INCOMPLETE — 35 result(s) were cut from this answer. 85 item(s) for "x" (~7319 tokens).',
  truncated: true,
  truncated_reason: 'showing 3 of 38 results; narrow the query to see the rest',
  verdict: { status: 'incomplete' },
};

test('parseItemsFromText: kind, name, location, grade, reason and the source evidence', () => {
  const items = parseItemsFromText(TEXT);
  assert.equal(items.length, 3);
  assert.deepEqual({ ...items[0], excerpt: undefined }, { kind: 'class', name: 'BillingClient', path: 'apps/billing-web/src/clients/payments.ts', line: 6, confidence: 'exact', why: 'its text matches the task', excerpt: undefined });
  assert.match(items[0].excerpt, /^ {2}async Capture\(id: string/);
  assert.match(items[0].excerpt, /return this\.parse\(res\);\n {2}\}$/);
  assert.equal(items[1].excerpt, 'type Store interface');
  assert.equal(items[2].excerpt, undefined);
});

test('parseContext: text-only answer gives the same shape and the "showing n of N" figures', () => {
  const p = parseContext({ text: TEXT });
  assert.equal(p.shown, 3);
  assert.equal(p.found, 85);
  assert.equal(p.cut, 82);
  assert.equal(p.truncated, true);
  assert.equal(p.notes.length, 1);
});

test('parseContext: structured answer', () => {
  const p = parseContext({ text: '', result: RESULT });
  assert.equal(p.shown, 3);
  assert.equal(p.found, 38);
  assert.equal(p.cut, 35);
  assert.equal(p.status, 'incomplete');
  assert.equal(p.redacted, 1);
  assert.equal(p.items[1].id, '1:a.go:Pay');
  assert.equal(p.items[2].excerpt, '');
});

test('parseContext: an empty or error answer has no items', () => {
  const p = parseContext({ text: 'nothing', result: undefined });
  assert.equal(p.shown, 0);
  assert.equal(p.found, 0);
  assert.equal(p.truncated, false);
});

test('estimateTokens: characters divided by four, rounded up', () => {
  assert.equal(estimateTokens(''), 0);
  assert.equal(estimateTokens('abcd'), 1);
  assert.equal(estimateTokens('abcde'), 2);
});

test('groupOf: code, tests and data', () => {
  assert.equal(groupOf('function'), 'code');
  assert.equal(groupOf('test'), 'tests');
  assert.equal(groupOf('table'), 'data');
});

test('buildPack markdown: task, sections in order, one chunk per item', () => {
  const { items } = parseContext({ text: '', result: RESULT });
  const { text, chunks } = buildPack({ task: 'Fix the retry', items, format: 'markdown' });
  assert.match(text, /^# Task\nFix the retry\n\n## Code \(2 items\)\n### Store\nservices\/checkout-api\/internal\/payments\/service\.go:14 {2}\(exact\)\n```go\ntype Store interface\n```\n/);
  assert.match(text, /## Tests that cover it \(1 item\)\n### TestPay\na_test\.go:9 {2}\(high\)\n\n$/);
  assert.equal(chunks.size, 3);
  for (const c of chunks.values()) assert.ok(text.includes(c));
});

test('buildPack: unticking an item removes exactly its chunk, and the estimate drops', () => {
  const { items } = parseContext({ text: '', result: RESULT });
  const all = buildPack({ task: 't', items, format: 'markdown' });
  const fewer = buildPack({ task: 't', items: items.slice(0, 2), format: 'markdown' });
  assert.ok(estimateTokens(fewer.text) < estimateTokens(all.text));
  assert.ok(!fewer.text.includes('TestPay'));
});

test('buildPack JSON parses and carries the items', () => {
  const { items } = parseContext({ text: '', result: RESULT });
  const { text } = buildPack({ task: 'Fix "the" retry', items, format: 'json' });
  const o = JSON.parse(text);
  assert.equal(o.task, 'Fix "the" retry');
  assert.equal(o.sections.length, 2);
  assert.equal(o.sections[0].items[0].name, 'Store');
  assert.equal(o.sections[1].items[0].name, 'TestPay');
});

test('buildPack XML escapes text', () => {
  const items = [{ id: 'a', name: 'A<B>', kind: 'function', path: 'a.go', line: 1, confidence: 'exact', why: '', excerpt: 'if a < b && c {' }];
  const { text } = buildPack({ task: 'a & b', items, format: 'xml' });
  assert.match(text, /<task>a &amp; b<\/task>/);
  assert.match(text, /<name>A&lt;B&gt;<\/name>/);
  assert.match(text, /if a &lt; b &amp;&amp; c \{/);
});

test('autoSelect keeps the tool order and stops at the first item that does not fit', () => {
  const mk = (id, n) => ({ id, name: id, kind: 'function', path: id + '.go', line: 1, confidence: 'exact', why: '', excerpt: 'x'.repeat(n) });
  const items = [mk('a', 100), mk('b', 100), mk('c', 4000), mk('d', 10)];
  const sel = autoSelect({ task: 't', items, format: 'markdown', budget: 200 });
  assert.deepEqual([...sel], ['a', 'b']);
  const all = autoSelect({ task: 't', items, format: 'markdown', budget: 100000 });
  assert.equal(all.size, 4);
});

test('meterState: the three states of the mock', () => {
  assert.deepEqual(meterState(4350, 16000), { word: 'Plenty of room', tone: 'ok' });
  assert.deepEqual(meterState(13000, 16000), { word: 'Close to the limit', tone: 'warn' });
  assert.deepEqual(meterState(16000, 16000), { word: 'Close to the limit', tone: 'warn' });
  assert.deepEqual(meterState(16001, 16000), { word: 'Over budget', tone: 'crit' });
});

test('countHidden counts the server\'s redaction markers', () => {
  assert.equal(countHidden([{ excerpt: 'a [REDACTED:jwt] b [REDACTED:aws-access-key]' }, { excerpt: '' }]), 2);
});

test('previewLines colours markdown headings and locations only', () => {
  const lines = previewLines('# Task\nDo it\n### Name\na/b.go:3  (exact)\nplain', 'markdown');
  assert.deepEqual(lines[0].spans, [['kw', '# Task']]);
  assert.equal(lines[1].spans, 'Do it');
  assert.deepEqual(lines[2].spans, [['fx', '### Name']]);
  assert.deepEqual(lines[3].spans, [['cm', 'a/b.go:3  (exact)']]);
  assert.equal(previewLines('<x/>', 'xml')[0].spans, '<x/>');
});

test('itemChunk for json is indented valid JSON', () => {
  const c = itemChunk({ id: 'a', name: 'A', kind: 'function', path: 'a.go', line: 2, confidence: 'high', excerpt: '', why: '' }, 'json');
  assert.deepEqual(JSON.parse(c), { name: 'A', kind: 'function', path: 'a.go', line: 2, confidence: 'high' });
});

test('toolMessage: one plain line; a timeout says so', () => {
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: cancelled\nanalyse a..b: context deadline exceeded\nhint: The call was cancelled by the caller.\n'), 'The server ran out of time on this request (analyse a..b: context deadline exceeded).');
  assert.equal(toolMessage('=== SYSTEM METADATA ===\nerror_code: invalid_argument\nnothing to dry-run: pass diff\nhint: Pass diff.\n'), 'nothing to dry-run: pass diff');
  assert.equal(toolMessage(''), 'The tool reported an error.');
});

test('F01 isSecretPath: environment, key and credential files are never offered', () => {
  for (const p of ['.env', 'deploy/.env.example', 'infra/docker/.env.production.template', 'app.env', 'certs/tls.pem', 'certs/tls.key', 'keys/a.p12',
    'home/.ssh/id_rsa', 'id_ed25519', 'config/credentials.json', 'secrets.yaml', 'secrets/db.txt', '.npmrc']) assert.equal(isSecretPath(p), true, p);
  for (const p of ['src/env.go', 'docs/environment.md', 'certs/ca.crt', 'home/.ssh/id_rsa.pub', 'internal/keys/keys.go', 'config/prod.yml', 'src/credentials_test.go'])
    assert.equal(isSecretPath(p), false, p);
});

test('F01 parseContext drops items from secret-bearing files, even if a server sent them, and counts them', () => {
  const p = parseContext({ text: '', result: { items: [
    { kind: 'configuration', name: 'DB_PASSWORD', path: 'deploy/.env.example', line: 3, confidence: 'high', relevance: 2 },
    { kind: 'function', name: 'Rotate', path: 'svc/rotate.go', line: 9, confidence: 'exact', relevance: 1.5, excerpt: 'func Rotate() {}' },
  ], summary: '2 item(s)' } });
  assert.deepEqual(p.items.map((i) => i.path), ['svc/rotate.go']);
  assert.equal(p.secretDropped, 1);
  assert.ok(!buildPack({ task: 't', items: p.items, format: 'markdown' }).text.includes('.env'));
});

test('F04/F05 parseContext reads the page and the relevance score; later pages continue the ids and ranks', () => {
  const page1 = parseContext({ text: '', result: { items: [
    { kind: 'function', name: 'A', path: 'a.go', line: 1, confidence: 'high', relevance: 6.8 },
    { kind: 'function', name: 'B', path: 'b.go', line: 2, confidence: 'exact', relevance: 1.7 },
  ], page: { offset: 0, limit: 2, total: 5, returned: 2, next_offset: 2 }, summary: '' } });
  assert.equal(page1.found, 5);
  assert.equal(page1.nextOffset, 2);
  assert.equal(page1.truncated, true);
  assert.equal(page1.items[1].relevance, 1.7);
  assert.equal(page1.items[1].rank, 2);
  const page2 = parseContext({ text: '', result: { items: [{ kind: 'test', name: 'TestA', path: 'a_test.go', line: 4, confidence: 'high', relevance: 0.9 }], page: { offset: 2, limit: 2, total: 5, returned: 1, next_offset: 3 } } }, 2);
  assert.equal(page2.items[0].rank, 3);
  assert.ok(page2.items[0].id.startsWith('2:'));
  assert.equal(relativeRelevance(page1.items[1], page1.items[0].relevance), 1.7 / 6.8);
  assert.equal(relativeRelevance({ relevance: undefined }, 6.8), undefined);
});
