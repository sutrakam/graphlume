import { test, expect, open } from '../fixtures/portal';

test.describe('wide desktop', () => {
  test.skip(({ viewport }) => viewport!.width < 2560, 'measured at 2560x1440');

  for (const route of ['health', 'endpoints', 'tables']) {
    test(`W-6: data page ${route} uses at least 70% of the width beside the rail`, async ({ page }) => {
      await open(page, route);
      const ratio = await page.evaluate(() => {
        const main = document.querySelector('main')!.getBoundingClientRect().width;
        const side = document.querySelector('.side')!.getBoundingClientRect().width;
        return main / (innerWidth - side);
      });
      expect(ratio).toBeGreaterThanOrEqual(0.7);
    });
  }

  test('W-6: prose keeps its measure', async ({ page }) => {
    await open(page, 'health');
    const lede = await page.locator('.lede').first().evaluate((el) => el.getBoundingClientRect().width);
    expect(lede).toBeLessThanOrEqual(900);
  });
});

test('P-6: the "Ask it as a picture" cards fill every row they use', async ({ page }) => {
  await open(page, 'home');
  const cards = page.locator('.qgrid .qcard');
  await expect(cards).toHaveCount(6);
  const lefts = await cards.evaluateAll((cs) => cs.map((c) => Math.round(c.getBoundingClientRect().left)));
  const columns = new Set(lefts).size;
  expect(6 % columns, `${columns} columns leave orphans`).toBe(0);
});
