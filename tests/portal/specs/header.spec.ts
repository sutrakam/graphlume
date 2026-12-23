import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import type { Page } from '@playwright/test';

async function placeholderFits(page: Page): Promise<boolean> {
  return page.locator('#q').evaluate((el) => {
    const input = el as HTMLInputElement;
    const cs = getComputedStyle(input);
    const ctx = document.createElement('canvas').getContext('2d')!;
    ctx.font = cs.font;
    const room = input.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    return ctx.measureText(input.placeholder).width <= room;
  });
}

for (const route of ['home', 'map', 'health']) {
  test(`C-6: the search box is at least 280px wide and the header fits (${route})`, async ({ page }) => {
    await open(page, route);
    await expect.poll(() => page.locator('#q').evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThanOrEqual(280);
    await expect.poll(() => page.locator('.top-right').evaluate((el) => el.getBoundingClientRect().right <= window.innerWidth)).toBe(true);
    await noHorizontalOverflow(page);
  });
}

test('P-7: the search placeholder is shown whole', async ({ page }) => {
  await open(page, 'home');
  await expect.poll(() => placeholderFits(page)).toBe(true);
});

// A Linux system without the page's own fonts draws its text some 15% wider than
// a Mac does. The hint is checked in such a font on every system, and at the
// widths between the projects' own, where the header changes its form.
test('P-7: the search placeholder is shown whole in a wide font at every header form', async ({ page, viewport }) => {
  test.skip(viewport!.width !== 1280, 'it sets its own widths');
  await open(page, 'home');
  await page.evaluate(() => {
    for (const t of ['--body', '--display']) document.documentElement.style.setProperty(t, 'Verdana, "DejaVu Sans", sans-serif');
  });
  for (const width of [1280, 1366, 1440, 1600, 1760, 1880, 1920]) {
    await page.setViewportSize({ width, height: 800 });
    await expect.poll(() => placeholderFits(page), `at ${width}px`).toBe(true);
    await noHorizontalOverflow(page);
  }
});

test('P-1: every control in the header right cluster is 32px high', async ({ page, viewport }) => {
  await open(page, 'home');
  // The compiler-proof pill (audit plan 5) is drawn from 1440 once upkeep
  // answers; below 1440 it is not rendered, and what is not rendered has no height.
  if (viewport!.width >= 1440) await expect(page.locator('#proof-state')).toBeVisible();
  const heights = await page.locator('.top-right > *').evaluateAll((els) => els
    .filter((e) => e.getClientRects().length > 0).map((e) => e.getBoundingClientRect().height));
  for (const hgt of heights) expect(hgt).toBeCloseTo(32, 0);
});

test.describe('below 1440 the header buttons are icons with their names kept', () => {
  test.skip(({ viewport }) => viewport!.width >= 1440, 'icon-only applies below 1440');
  test('C-6: theme and console are icon buttons, still named for assistive tech', async ({ page }) => {
    await open(page, 'home');
    for (const sel of ['#theme', '#dock-btn', '#reindex-btn', '#doctor-btn']) {
      await expect.poll(() => page.locator(sel).evaluate((el) => el.getBoundingClientRect().width)).toBeLessThanOrEqual(34);
    }
    await expect(page.getByRole('button', { name: 'Switch colour theme' })).toBeVisible();
    await expect(page.getByRole('button', { name: /Console/ })).toBeVisible();
    await expect.poll(() => page.locator('#index-state').evaluate((el) => el.getBoundingClientRect().width)).toBeLessThanOrEqual(34);
  });
});
