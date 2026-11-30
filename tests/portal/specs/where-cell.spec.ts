import { test, expect, open, SYM } from '../fixtures/portal';

test('W-7: callers rows are one height and the file:line is shown whole', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const rows = page.locator('#tabpanel table tbody tr');
  await expect(rows.first()).toBeVisible();
  const heights = await rows.evaluateAll((rs) => rs.map((r) => r.getBoundingClientRect().height));
  expect(heights.length).toBeGreaterThan(2);
  expect(Math.max(...heights) - Math.min(...heights)).toBeLessThanOrEqual(1);
  expect(Math.max(...heights)).toBeLessThanOrEqual(64);

  const files = page.locator('#tabpanel .where-cell .where-file');
  await expect(files.first()).toHaveText(/^[\w.-]+\.go:\d+$/);
  const cut = await files.evaluateAll((fs) => fs.filter((f) => f.scrollWidth > f.clientWidth + 1).length);
  expect(cut, 'file:line cells cut by an ellipsis').toBe(0);
  await expect(page.locator('#tabpanel .where-cell').first()).toHaveAttribute('title', /\/[\w.-]+\.go:\d+$/);
});
