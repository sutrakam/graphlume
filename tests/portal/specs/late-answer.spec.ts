import { test, expect, open, SYM } from '../fixtures/portal';

// P8: the count on a tab belongs to the symbol that was asked about. A slow
// answer for symbol A must not write into the page already showing symbol B.
test('P8: a fast switch from A to B shows only B\'s counts', async ({ page }) => {
  let release!: () => void;
  const gate = new Promise<void>((r) => { release = r; });
  let aAnswered = false;
  let aAsked = false;
  await page.route('**/api/v1/tools/callers', async (route) => {
    const sent = route.request().postDataJSON() || {};
    const total = sent.name === SYM ? 99 : 2;
    if (sent.name === SYM) {
      aAsked = true;
      await gate;
      aAnswered = true;
    }
    return route.fulfill({ json: { text: '', is_error: false, result: { summary: 'x', items: [], page: { total } } } });
  });
  await open(page, `s/${SYM}`);
  await expect.poll(() => aAsked).toBe(true);
  await page.evaluate(() => { location.hash = '#/s/NewScorer'; });
  await expect(page.locator('#count-callers')).toHaveText('2 call sites');
  release();
  await expect.poll(() => aAnswered).toBe(true);
  // Give A's late answer the chance to land, then check B's count held.
  await page.waitForTimeout(300);
  await expect(page.locator('#count-callers')).toHaveText('2 call sites');
});
