import { test, expect, open } from '../fixtures/portal';

test('P25: the map canvas takes keyboard focus, moves over nodes, announces them and opens the inspector', async ({ page }) => {
  await open(page, 'map');
  const canvas = page.locator('canvas.mp-canvas');
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  await expect(canvas).toHaveAttribute('tabindex', '0');
  const live = page.locator('.mp-announce');
  await expect(live).toHaveAttribute('aria-live', 'polite');

  await canvas.focus();
  await page.keyboard.press('Tab');
  const first = (await live.textContent()) || '';
  expect(first.trim()).not.toBe('');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowDown');
  const moved = (await live.textContent()) || '';
  expect(moved.trim()).not.toBe('');

  await page.keyboard.press('Enter');
  await expect(page.locator('.mp-insp')).toContainText(moved.split(',')[0].trim().slice(0, 12));
});
