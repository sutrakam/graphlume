import { test, expect, open } from '../fixtures/portal';

test.describe('error states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'copy and controls do not depend on width');

  test('W-12: a 500 offers Retry, does not tell the reader to re-index, and Retry recovers', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'health');
    await expect(page.getByText(/could not be loaded/).first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Retry' }).first()).toBeVisible();
    await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);

    await page.unroute('**/api/v1/tools/**');
    await page.getByRole('button', { name: 'Retry' }).first().click();
    await expect(page.locator('.state.bad')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Hotspots' })).toBeVisible();
  });

  test('W-12: a no_index refusal names the command that fixes it', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({ error: 'payments-platform has no index', code: 'no_index', fix: 'graphlume index', project: 'payments-platform' }),
    }));
    await open(page, 'health');
    await expect(page.locator('.state.bad .cmd code').first()).toHaveText('graphlume index');
  });
});
