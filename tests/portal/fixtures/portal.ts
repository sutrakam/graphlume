import { test as base, expect, Page } from '@playwright/test';

export { expect };
export const SYM = 'writeJSON'; // services/checkout-api/internal/api/json.go: 8 call sites in the fixture

export const test = base.extend({
  // The hub's URL is only known after global setup started it.
  baseURL: async ({}, use) => { await use(process.env.PORTAL_URL); },
  // Every page holds the hub's session cookie, as one opened from `graphlume
  // ui`'s link does: the hub trades the token in that link for the cookie.
  page: async ({ page }, use) => {
    await page.context().addCookies([{ name: 'graphlume_hub', value: process.env.PORTAL_HUB_COOKIE ?? '', domain: new URL(process.env.PORTAL_URL!).hostname, path: '/', httpOnly: true, sameSite: 'Strict' }]);
    await page.context().addInitScript((k) => localStorage.setItem('graphlume.page_key', k), process.env.PORTAL_PAGE_KEY ?? '');
    await use(page);
  },
  // A script reads the hub with its token in the header, as the CLI does.
  request: async ({ playwright }, use) => {
    const ctx = await playwright.request.newContext({ extraHTTPHeaders: { 'X-GraphLume-Hub-Token': process.env.PORTAL_HUB_TOKEN ?? '' } });
    await use(ctx);
    await ctx.dispose();
  },
});

/** Opens a route (`home`, `map`, `s/writeJSON`) and waits for the view to draw something. */
export async function open(page: Page, route: string): Promise<void> {
  await page.goto(`${process.env.PORTAL_URL}#/${route}`);
  await expect(page.locator('#view > *').first()).toBeVisible();
}

export async function noHorizontalOverflow(page: Page): Promise<void> {
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth),
    { message: 'horizontal overflow in px' }).toBeLessThanOrEqual(0);
}

/** True when the element under the centre of `selector`'s box is not inside it. */
export function coveredAtCentre(page: Page, selector: string): Promise<boolean> {
  return page.locator(selector).evaluate((el) => {
    const r = el.getBoundingClientRect();
    const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return !el.contains(top);
  });
}

/** Counts POSTs to each tool from now on, by tool name. */
export function toolCalls(page: Page): Map<string, number> {
  const counts = new Map<string, number>();
  page.on('request', (r) => {
    const m = /\/api\/v1\/tools\/([a-z_]+)$/.exec(new URL(r.url()).pathname);
    if (m && r.method() === 'POST') counts.set(m[1], (counts.get(m[1]) ?? 0) + 1);
  });
  return counts;
}
