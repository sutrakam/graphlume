import { test, expect, open, toolCalls } from '../fixtures/portal';

test('map: the Architecture overlay outlines the boxes that hold a forbidden call', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'map?arch=1');
  await expect(page.getByRole('checkbox', { name: 'Architecture' })).toBeChecked();
  await expect(page.locator('.mp-legend')).toContainText(/\d+ calls? break the declared architecture/);
  await expect(page.locator('canvas.mp-canvas')).toHaveAttribute('data-arch-marked', /^[1-9]\d*$/);
  expect(calls.get('arch')).toBe(1);

  await page.getByRole('checkbox', { name: 'Architecture' }).uncheck();
  await expect(page.locator('.mp-legend')).not.toContainText('break the declared architecture');
  await expect(page.locator('canvas.mp-canvas')).toHaveAttribute('data-arch-marked', '0');
});

test('map: without the overlay the map does not ask arch', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'map');
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  expect(calls.get('arch')).toBeUndefined();
});
