import { test, expect, open } from '../fixtures/portal';

// P10: when the index changes under an open page, a banner stays until the
// reader reloads; a toast alone disappears in under two seconds.
test('P10: a changed revision shows a persistent "Index changed at HH:MM" banner with Reload', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'home');
  let n = 0;
  await page.route('**/api/v1/revision', (route) => route.fulfill({
    contentType: 'application/json',
    body: JSON.stringify({ revision: n++ === 0 ? 'rev-a' : 'rev-b' }),
  }));
  const banner = page.locator('#stale-banner');
  await expect(banner).toBeHidden();
  await page.evaluate(async () => { await (window as any).pollFreshness(); await (window as any).pollFreshness(); });
  await expect(banner).toBeVisible();
  await expect(banner).toContainText(/Index changed at \d{1,2}:\d{2}/);
  await expect(banner.getByRole('button', { name: 'Reload' })).toBeVisible();
  // It stays: the toast timer (1.6 s) has long passed.
  await page.waitForTimeout(2000);
  await expect(banner).toBeVisible();
  await page.evaluate(() => { location.hash = '#/health'; });
  await expect(banner).toBeVisible();
});
