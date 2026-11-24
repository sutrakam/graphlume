import { test } from 'node:test';
import assert from 'node:assert/strict';
import { number, compact, plural, percent, relativeTime, exactTime, breakPath, fileLine } from '../../../internal/studio/assets/core/format.js';

test('number: thousands separators; missing values give an en dash', () => {
  assert.equal(number(12481), '12,481');
  assert.equal(number(999), '999');
  assert.equal(number(0), '0');
  assert.equal(number(null), '–');
  assert.equal(number('abc'), '–');
});

test('compact: exact under 1,000, then k and M', () => {
  assert.equal(compact(999), '999');
  assert.equal(compact(1000), '1.0k');
  assert.equal(compact(12481), '12.5k');
  assert.equal(compact(2_500_000), '2.5M');
});

test('plural', () => {
  assert.equal(plural(1, 'caller'), '1 caller');
  assert.equal(plural(12, 'caller'), '12 callers');
  assert.equal(plural(2, 'entry', 'entries'), '2 entries');
  assert.equal(plural(1200, 'file'), '1,200 files');
});

test('percent', () => {
  assert.equal(percent(0.624), '62%');
  assert.equal(percent(0.6249, 1), '62.5%');
});

test('relativeTime: relative under 24 hours, a date after', () => {
  const now = Date.UTC(2026, 10, 24, 12, 0, 0);
  assert.equal(relativeTime(now - 10_000, now), 'just now');
  assert.equal(relativeTime(now - 2 * 60_000, now), '2 min ago');
  assert.equal(relativeTime(now - 59 * 60_000, now), '59 min ago');
  assert.equal(relativeTime(now - 60 * 60_000, now), '1 hour ago');
  assert.equal(relativeTime(now - 3 * 3600_000, now), '3 hours ago');
  assert.match(relativeTime(now - 30 * 3600_000, now), /^Nov 23, 2026$/);
  assert.equal(relativeTime('not a date', now), '');
});

test('exactTime gives a readable stamp', () => {
  assert.match(exactTime(Date.UTC(2026, 10, 24, 12, 5, 0)), /2026/);
  assert.equal(exactTime('x'), '');
});

test('breakPath splits after each separator', () => {
  assert.deepEqual(breakPath('internal/payments/service.go'), ['internal/', 'payments/', 'service.go']);
  assert.deepEqual(breakPath('/a/b'), ['/', 'a/', 'b']);
  assert.deepEqual(breakPath(''), []);
  assert.deepEqual(breakPath('single'), ['single']);
});

test('fileLine', () => {
  assert.equal(fileLine('api/capture.go', 61), 'api/capture.go:61');
  assert.equal(fileLine('api/capture.go'), 'api/capture.go');
});
