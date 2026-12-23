import { Page } from '@playwright/test';
import { test, expect, open, SYM } from '../fixtures/portal';

// A click opens a 500 ms window in which shifts are marked hadRecentInput and
// left out of CLS, so each switch is driven by setting location.hash from
// script (not input): every shift the redraw causes is counted.
// The page's own first answer may be in the document and not yet painted; its
// shift is not the switch's, so the watch starts once that frame has been drawn.
async function watchShifts(page: Page): Promise<void> {
  await page.evaluate(async () => {
    for (let i = 0; i < 3; i++) await new Promise((r) => requestAnimationFrame(r));
    const w = window as unknown as { __cls: number };
    w.__cls = 0;
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as { value: number; hadRecentInput: boolean }[]) {
        if (!e.hadRecentInput) w.__cls += e.value;
      }
    }).observe({ type: 'layout-shift', buffered: false });
  });
}
const shifted = (page: Page) => page.evaluate(() => (window as unknown as { __cls: number }).__cls);
const go = (page: Page, hash: string) => page.evaluate((h) => { location.hash = h; }, hash);

test('CLS: switching the map\'s view moves nothing around the canvas', async ({ page }) => {
  await open(page, 'map');
  await expect(page.locator('canvas.mp-canvas')).not.toHaveClass(/loading/);
  await watchShifts(page);
  for (const v of ['matrix', 'risk', 'communities', 'map']) {
    await go(page, `#/map?v=${v}`);
    await expect(page.locator('.mp-views [aria-selected="true"]')).toHaveText(new RegExp(v === 'map' ? '^Map$' : v, 'i'));
    await expect(page.locator('canvas.mp-canvas')).not.toHaveClass(/loading/);
  }
  await page.waitForLoadState('networkidle');
  expect(await shifted(page)).toBeLessThanOrEqual(0.05);
});

test('CLS: switching a symbol\'s tab moves nothing above the panel', async ({ page }) => {
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await expect(page.locator('.verdict')).not.toBeEmpty();
  await watchShifts(page);
  for (const tab of ['calls', 'reach', 'tests', 'callers']) {
    await go(page, `#/s/${SYM}${tab === 'callers' ? '' : `?tab=${tab}`}`);
    await expect(page.locator(`#tab-${tab}`)).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#tabpanel .busy')).toHaveCount(0);
  }
  await page.waitForLoadState('networkidle');
  expect(await shifted(page)).toBeLessThanOrEqual(0.05);
});
