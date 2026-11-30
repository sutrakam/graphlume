import { test, expect, open, SYM } from '../fixtures/portal';

test('why: a caller row links to the route that connects it, hop by hop', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const link = page.locator('#tabpanel a.why-link').first();
  await expect(link).toHaveAttribute('href', new RegExp(`^#/path\\?from=[^&]+&to=${SYM}(&|$)`));
  await link.click();
  await expect(page.getByRole('heading', { level: 1, name: 'Path Explorer (A → B)' })).toBeVisible();
  await expect(page.locator('#view table tbody tr').first()).toBeVisible();
});

test('why: a Calls row links from this symbol to the one it calls', async ({ page }) => {
  await open(page, 's/PurgeKeys?tab=calls');
  const link = page.locator('#tabpanel tbody tr').filter({ hasText: 'Exec' }).locator('a.why-link');
  await expect(link).toHaveAttribute('href', /^#\/path\?from=PurgeKeys&to=Exec(&|$)/);
});
