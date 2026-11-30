import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes, answer } from '../fixtures/contract';

test('config: keys come from the config tool, paged and filtered by state, with the counts', async ({ page }) => {
  const sql: string[] = [];
  page.on('request', (r) => { if (r.url().endsWith('/api/v1/tools/graph')) sql.push(r.postData() || ''); });
  await open(page, 'config');
  await expect(page.locator('.page-count').first()).toHaveText(/^Showing \d+ of \d+ keys$/);
  await expect(page.locator('.metric-card').filter({ hasText: 'Read, declared nowhere' })).toContainText(/\d/);

  await page.getByRole('combobox', { name: 'Key state' }).selectOption('undeclared');
  await expect.poll(async () => {
    const states = await page.locator('#view table').first().locator('tbody tr td:nth-child(2)').allTextContents();
    return states.length > 0 && states.every((s) => s.trim() === 'read, declared nowhere');
  }, { message: 'every row is read but declared nowhere' }).toBe(true);

  await page.getByRole('combobox', { name: 'Key state' }).selectOption('');
  await page.getByRole('searchbox', { name: 'Filter keys by name' }).fill('LEDGER');
  await expect(page.locator('#view table').first().locator('tbody tr').filter({ hasText: 'LEDGER_FAST_PATH' })).toHaveCount(1);
  expect(sql.some((q) => q.includes('config_usages'))).toBe(false);
  await noHorizontalOverflow(page);
});

test.describe('config: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'config', 'config', async () => {
      await expect(page.locator('.page-count').first()).toHaveText(/keys$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'config', '.page-count'); });
  // Plan 2 (C-4) pages the CLI's JSON with top-level limit/offset/total/
  // truncated. Should the tool answer that way, with no page object, the
  // count still reads the whole and Load more still offers the rest.
  test('an answer paged without a page object still counts the whole', async ({ page }) => {
    const items = Array.from({ length: 50 }, (_, i) => ({ kind: 'config_key', name: `KEY_${i}`, path: 'a.go', line: i + 1, why: 'declared: read 1 time(s)' }));
    await answer(page, 'config', { items, limit: 50, offset: 0, total: 120, truncated: true,
      summary: '120 configuration key(s): 0 read but declared nowhere, 20 declared and never read, 100 declared and read.' });
    await open(page, 'config');
    await expect(page.locator('.page-count').first()).toHaveText('Showing 50 of 120 keys');
    await expect(page.getByRole('button', { name: 'Load 200 more' })).toBeVisible();
  });
});
