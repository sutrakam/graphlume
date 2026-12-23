import { test, expect, open } from '../fixtures/portal';

test('FX14: every map offers a "View as table" toggle that lists nodes and relationships with their tier in words', async ({ page }) => {
  await open(page, 'map');
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  const toggle = page.getByRole('button', { name: 'View as table' });
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  const table = page.locator('.mp-table');
  await expect(table).toBeVisible();
  await expect(page.locator('canvas.mp-canvas')).toBeHidden();
  await expect(table.locator('table').first().locator('tbody tr').first()).toBeVisible();
  await toggle.click();
  await expect(page.locator('canvas.mp-canvas')).toBeVisible();
});
