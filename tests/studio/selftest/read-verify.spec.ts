// Proves read verification: the panel is compared with a direct tool call, and any difference is caught.

import { expect, test } from '../fixtures';
import { SELFTEST_DIR } from '../fixtures/env';
import { PanelExpectation, compareExpectation, expectPanelMatchesTool, fmtInt } from '../audits/read-verify';
import { diffSets, unexplained } from '../audits/oracle';
import { SELFTEST_CALLERS } from '../fixtures/selftest-tools';
import { waitForSettled } from '../helpers';

test.use({ staticRoot: SELFTEST_DIR });

type Callers = { callers: typeof SELFTEST_CALLERS; total: number };
const mapper = (a: Callers): PanelExpectation => ({
  rows: a.callers.map((c) => [c.name, `${c.file}:${c.line}`, c.confidence]),
  showing: { shown: a.callers.length, total: a.total },
  figures: [fmtInt(a.total)],
});

test('the Callers panel equals the callers tool answer', async ({ page }) => {
  await page.goto('/#/symbol');
  await waitForSettled(page);
  await expectPanelMatchesTool(page, page.getByRole('region', { name: 'Callers' }), 'callers', { symbol: 'Checkout.Pay' }, mapper);
});

test('a missing row, an extra row and a wrong order are each caught', async ({ page }) => {
  await page.goto('/#/symbol');
  await waitForSettled(page);
  const panel = page.getByRole('region', { name: 'Callers' });
  const dropOne = (a: Callers): PanelExpectation => ({ ...mapper(a), rows: mapper(a).rows!.slice(1) }); // screen has one MORE than the tool
  const addOne = (a: Callers): PanelExpectation => ({ ...mapper(a), rows: [...mapper(a).rows!, ['Ghost.Caller', 'nowhere.go:1', 'Exact']] }); // screen is MISSING one
  const reversed = (a: Callers): PanelExpectation => ({ ...mapper(a), rows: [...mapper(a).rows!].reverse() });
  const wrongCount = (a: Callers): PanelExpectation => ({ ...mapper(a), showing: { shown: 2, total: a.total } });

  await expect(expectPanelMatchesTool(page, panel, 'callers', {}, dropOne)).rejects.toThrow(/extra rows on screen/);
  await expect(expectPanelMatchesTool(page, panel, 'callers', {}, addOne)).rejects.toThrow(/missing 1 of 4 rows/);
  await expect(expectPanelMatchesTool(page, panel, 'callers', {}, reversed)).rejects.toThrow(/order differs/);
  await expect(expectPanelMatchesTool(page, panel, 'callers', {}, wrongCount)).rejects.toThrow(/Showing n of N/);
});

test('an unregistered tool fails with the tool name', async ({ page, diag }) => {
  await page.goto('/#/symbol');
  await waitForSettled(page);
  await expect(expectPanelMatchesTool(page, page.getByRole('region', { name: 'Callers' }), 'nope', {}, () => ({}))).rejects.toThrow(/tool nope answered HTTP 404/);
  await diag.clear();
});

test('redaction keeps values out of failure text (the private sandbox mode)', () => {
  const exp: PanelExpectation = { rows: [['secret-name', '1']], figures: ['secret-figure'] };
  const report = compareExpectation(exp, { rows: [['other', '2']], text: 'nothing' }, true);
  expect(report.ok).toBe(false);
  expect(report.problems.join(' ')).not.toMatch(/secret|other/);
});

test('oracle helpers: set diff and explained differences', () => {
  const d = diffSets(['a', 'b', 'x'], ['a', 'b', 'c']);
  expect(d).toEqual({ missing: ['c'], extra: ['x'] });
  const left = unexplained(d, new Map([['c', { cls: 'tool-gap' as const, reason: 'not indexed yet' }]]), 'selftest');
  expect(left).toEqual(['extra:x']);
});
