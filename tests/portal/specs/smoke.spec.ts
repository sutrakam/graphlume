import { test, expect, open, noHorizontalOverflow, SYM } from '../fixtures/portal';

test('core path: home shows the index counts, search finds a symbol, its page lists callers', async ({ page }) => {
  await open(page, 'home');
  await expect(page.getByText(/[\d,]+ files, [\d,]+ definitions and [\d,]+ relationships are indexed/)).toBeVisible();
  await noHorizontalOverflow(page);
  await page.locator('#q').fill(SYM);
  await expect(page.locator('#jump .jump-item').first()).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`#/(s|search)`));
  await open(page, `s/${SYM}`);
  await expect(page.getByRole('heading', { level: 1, name: SYM })).toBeVisible();
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await noHorizontalOverflow(page);
});

test('guard: the SQL page refuses a write statement with a clear message', async ({ page }) => {
  await open(page, 'sql');
  const input = page.locator('#view input.term-input');
  await input.fill('delete from symbols');
  await input.press('Enter');
  await expect(page.locator('#sql-result-container')).toContainText(/read-only|not allowed|only SELECT/i);
});
