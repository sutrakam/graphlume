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

test('the SQL page keeps the answer to the last query run, whichever arrives last', async ({ page }) => {
  // The page runs its default query when it opens. Hold that answer back until
  // the reader's own query has been answered.
  let release = () => {};
  const held = new Promise<void>((r) => { release = r; });
  await page.route('**/api/v1/tools/graph', async (r) => {
    if (!(r.request().postData() ?? '').includes('GROUP BY kind')) return r.continue();
    const answer = await r.fetch();
    await held;
    await r.fulfill({ response: answer });
  });
  await open(page, 'sql');
  const input = page.locator('#view input.term-input');
  await input.fill('delete from symbols');
  await input.press('Enter');
  const box = page.locator('#sql-result-container');
  await expect(box).toContainText(/read-only|not allowed|only SELECT/i);
  const response = page.waitForResponse((x) => (x.request().postData() ?? '').includes('GROUP BY kind'));
  release();
  await (await response).finished();
  // Give the page time to handle the late answer.
  await page.evaluate(() => new Promise((r) => { setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(r)), 100); }));
  await expect(box).toContainText(/read-only|not allowed|only SELECT/i);
});
