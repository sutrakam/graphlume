import { test, expect, open } from '../fixtures/portal';

test('FX14: under forced colours and more contrast the map keeps its canvas, outline and tier glyph legend usable', async ({ page }) => {
  await page.emulateMedia({ forcedColors: 'active', contrast: 'more' });
  await open(page, 'map');
  const canvas = page.locator('canvas.mp-canvas');
  await expect(canvas).toBeVisible();
  expect(await page.evaluate(() => matchMedia('(forced-colors: active)').matches)).toBe(true);
  await expect(canvas).toHaveCSS('border-top-style', 'solid');
  await page.getByRole('button', { name: 'View as table' }).click();
  await expect(page.locator('.mp-table')).toContainText(/proven|very likely|uncertain|a guess|not graded/);
});
