import { test, expect, open } from '../fixtures/portal';

test('P-2: no visible side-rail heading is clipped on the map', async ({ page }) => {
  await open(page, 'map');
  await expect(page.locator('body.is-map')).toBeVisible();
  const clipped = await page.locator('.side-heading').evaluateAll((hs) =>
    hs.filter((h) => (h as HTMLElement).offsetParent !== null && h.scrollWidth > h.clientWidth + 1).map((h) => h.textContent));
  expect(clipped).toEqual([]);
});
