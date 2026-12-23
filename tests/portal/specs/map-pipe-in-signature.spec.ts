import { test, expect, open } from '../fixtures/portal';

test('P5/T33: graph tool structured rows keep A | B in one column', async ({ page }) => {
  await open(page, 'sql');
  const input = page.locator('textarea, input[type="text"]').first();
  await input.fill("SELECT 'fn' AS name, 'A | B' AS signature");
  await page.getByRole('button', { name: 'Execute SQL' }).click();
  const cells = page.locator('table.locked-table tbody tr').first().locator('td');
  await expect(cells).toHaveCount(2);
  await expect(cells.nth(1)).toHaveText('A | B');
});
