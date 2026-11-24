// Smoke test of the real application: the shell loads, has one h1, is CSP-clean and settles.
// Runs on the synthetic fixture (default) or the private sandbox (STUDIO_TARGET=private).

import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { waitForSettled } from '../helpers';

test('the shell loads without console errors or failed requests', async ({ page, diag }) => {
  await page.goto('/#/');
  await waitForSettled(page, { timeout: 30_000 });
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
  await expect(page.getByRole('navigation').first()).toBeVisible();
  await diag.collectCsp();
  expect(diag.problems).toEqual([]);
});

test('the overview passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
  test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
  await page.goto('/#/');
  await waitForSettled(page, { timeout: 30_000 });
  const v = await auditSpacing({ fitsViewport: true });
  expect(v, formatViolations(v)).toEqual([]);
});
