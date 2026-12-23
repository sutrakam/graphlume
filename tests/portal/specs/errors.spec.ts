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
  test('C-5: an outdated index shows one banner naming graphlume migrate, and no page errors', async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({
        error: 'payments-platform: index schema is v5 but this build of graphlume expects v6',
        code: 'schema_outdated', fix: 'graphlume migrate', project: 'payments-platform', schema: { have: 5, want: 6 },
      }),
    }));
    await open(page, 'home');
    const banner = page.getByRole('alert');
    await expect(banner).toHaveCount(1);
    await expect(banner).toContainText('graphlume migrate');
    await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);
    await page.locator('.side a[data-section="health"]').click();
    await expect(page.getByRole('alert')).toHaveCount(1);
    expect(errors).toEqual([]);
  });

  // The contract (audit plan 4, Task 3): `want` is whatever this build reads
  // (7 after migration 0007), so the banner reads it from the answer.
  test('C-5: the banner states the schema versions the answer gives', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({
        error: 'payments-platform: index schema is v6 but this build of graphlume expects v7',
        code: 'schema_outdated', fix: 'graphlume migrate', project: 'payments-platform', schema: { have: 6, want: 7 },
      }),
    }));
    await open(page, 'home');
    await expect(page.getByRole('alert')).toContainText('schema v6; this GraphLume reads v7');
  });

  test('C-5: an index made by a newer GraphLume shows the fix sentence as it is, not as a command', async ({ page }) => {
    const fix = 'Upgrade GraphLume to the version that built this index, or re-index with this one.';
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({
        error: 'payments-platform: index schema is v8 but this build of graphlume reads v7',
        code: 'schema_newer', fix, project: 'payments-platform', schema: { have: 8, want: 7 },
      }),
    }));
    await open(page, 'home');
    const banner = page.getByRole('alert');
    await expect(banner).toHaveCount(1);
    await expect(banner).toContainText(fix);
    await expect(banner).toContainText('newer GraphLume');
    await expect(banner.locator('.cmd')).toHaveCount(0);
    await expect(banner).not.toContainText('graphlume migrate');
    await expect(page.locator('.state.bad')).toHaveCount(0);
  });

  test('C-5: the code nested under error, as the tool endpoint sends it, also raises the banner', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({ error: { code: 'schema_outdated', message: 'index schema is v5 but this build expects v7' } }),
    }));
    await open(page, 'home');
    const banner = page.getByRole('alert');
    await expect(banner).toHaveCount(1);
    await expect(banner).toContainText('graphlume migrate');
  });
});
