import { test, expect, open } from '../fixtures/portal';

const total = (s: string | null) => Number(/of ([\d,]+)/.exec(s ?? '')![1].replace(/,/g, ''));

test('C-3: Endpoints says "Showing 50 of N", loads 200 more, and filters', async ({ page }) => {
  await open(page, 'endpoints');
  const count = page.locator('.page-count');
  const rows = page.locator('#view table tbody tr');
  await expect(count).toHaveText(/^Showing 50 of [\d,]+ routes$/);
  expect(total(await count.textContent())).toBeGreaterThanOrEqual(260);
  await expect(rows).toHaveCount(50);

  await page.getByRole('button', { name: 'Load 200 more' }).click();
  await expect(rows).toHaveCount(250);
  await expect(count).toHaveText(/^Showing 250 of [\d,]+ routes$/);

  await page.getByRole('searchbox', { name: 'Filter routes by path or handler' }).fill('/bulk/r00');
  await expect(count).toHaveText('Showing 9 of 9 routes');
  await expect(rows).toHaveCount(9);
  await expect(page.getByRole('button', { name: 'Load 200 more' })).toBeHidden();

  await page.getByRole('searchbox', { name: 'Filter routes by path or handler' }).fill('');
  await page.getByRole('combobox', { name: 'Method' }).selectOption('POST');
  // The rows already drawn stay until the filtered answer replaces them, so wait for it.
  await expect.poll(async () => {
    const methods = await rows.locator('td:first-child').allTextContents();
    return methods.length > 0 && methods.every((m) => m.trim() === 'POST');
  }, { message: 'only POST routes are listed' }).toBe(true);
});

test('C-3: Tables says "Showing 50 of N", loads the rest, and filters', async ({ page }) => {
  await open(page, 'tables');
  const count = page.locator('.page-count');
  const rows = page.locator('#view table tbody tr');
  await expect(count).toHaveText(/^Showing 50 of [\d,]+ tables$/);
  const n = total(await count.textContent());
  expect(n).toBeGreaterThanOrEqual(60);
  await page.getByRole('button', { name: 'Load 200 more' }).click();
  await expect(rows).toHaveCount(n);
  await expect(page.getByRole('button', { name: 'Load 200 more' })).toBeHidden();
  await page.getByRole('searchbox', { name: 'Filter tables by name' }).fill('bulk_t00');
  await expect(count).toHaveText('Showing 9 of 9 tables');
});
