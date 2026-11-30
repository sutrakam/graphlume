import { test, expect, open } from '../fixtures/portal';

test('P-8: a toast is dismissed when the route changes', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'sql');
  await expect(page.locator('#sql-result-container table')).toBeVisible();
  await page.getByRole('button', { name: 'Execute SQL' }).click();
  await expect(page.locator('#toast')).toHaveClass(/\bon\b/);
  // Change route and read the toast in the same task as render(), before its own 1.6 s timer could hide it.
  const stillOn = await page.evaluate(() => new Promise<boolean>((resolve) => {
    addEventListener('hashchange', () => resolve(document.getElementById('toast')!.classList.contains('on')), { once: true });
    location.hash = '#/home';
  }));
  expect(stillOn).toBe(false);
});
