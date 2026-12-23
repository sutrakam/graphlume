import { test, expect, open } from '../fixtures/portal';

test('map: Pipeline under "Proven only" keeps the routes and says why', async ({ page }) => {
  await open(page, 'map?v=pipeline');
  await page.getByRole('button', { name: 'Proven only' }).click();
  await expect(page.getByText(/never compiler-proven/)).toBeVisible();
  // Only once the re-rendered note is up does the absence say anything.
  await expect(page.getByText('No HTTP route is served')).toHaveCount(0);
});
