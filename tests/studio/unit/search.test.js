import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseSearch, groupResults } from '../../../internal/studio/assets/core/search.js';

test('parseSearch accepts arrays and wrapped lists and maps kinds', () => {
  const items = parseSearch({ results: [
    { name: 'PaymentService.Capture', kind: 'function', file: 'internal/payments/service.go', line: 142 },
    { name: 'POST /v1/payments/{id}/capture', kind: 'route' },
    { name: 'payments', kind: 'table' },
    { path: 'api/capture.go' },
    null, { kind: 'function' },
  ] });
  assert.equal(items.length, 4);
  assert.equal(items[0].kind, 'fn');
  assert.equal(items[0].sub, 'internal/payments/service.go:142');
  assert.equal(items[0].href, '#/symbol/PaymentService.Capture');
  assert.equal(items[1].group, 'Routes');
  assert.equal(items[2].group, 'Tables');
  assert.equal(items[3].group, 'Files');
  assert.equal(items[3].icon, 'box');
  assert.deepEqual(parseSearch(undefined), []);
});

test('groupResults orders groups and drops empty ones', () => {
  const groups = groupResults(parseSearch([{ name: 'a.go' }, { name: 'F', kind: 'function' }]));
  assert.deepEqual(groups.map((g) => g.label), ['Symbols', 'Files']);
  assert.ok(groups[0].items[0].id);
});
