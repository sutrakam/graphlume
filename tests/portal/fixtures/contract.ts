// The checks every parity page shares (audit plan 5). Each takes the route of
// the page and the tool whose failure the page must survive.
import { Page, expect } from '@playwright/test';
import { open, noHorizontalOverflow } from './portal';

/** A 500 from one tool: the section says what failed, offers Retry, suggests no command, and Retry recovers. */
export async function failsThenRetries(page: Page, route: string, tool: string, recovered: () => Promise<void>): Promise<void> {
  const glob = `**/api/v1/tools/${tool}`;
  await page.route(glob, (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
  await open(page, route);
  const bad = page.locator('.state.bad').first();
  await expect(bad).toContainText('could not be loaded');
  await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);
  await page.unroute(glob);
  await bad.getByRole('button', { name: 'Retry' }).click();
  await recovered();
}

/** The hub's 409 schema_outdated (plan 4 Task 3): one banner naming graphlume migrate, and no page error. */
export async function showsTheUpgradeBanner(page: Page, route: string): Promise<void> {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.route('**/api/v1/tools/**', (r) => r.fulfill({
    status: 409, contentType: 'application/json',
    body: JSON.stringify({
      error: 'payments-platform: index schema is v6 but this build of graphlume expects v7',
      code: 'schema_outdated', fix: 'graphlume migrate', project: 'payments-platform', schema: { have: 6, want: 7 },
    }),
  }));
  await open(page, route);
  await expect(page.getByRole('alert')).toHaveCount(1);
  await expect(page.getByRole('alert')).toContainText('graphlume migrate');
  expect(errors).toEqual([]);
}

/** The hub's 409 no_index: the failed section names graphlume index. */
export async function namesTheIndexCommand(page: Page, route: string, tool: string): Promise<void> {
  await page.route(`**/api/v1/tools/${tool}`, (r) => r.fulfill({
    status: 409, contentType: 'application/json',
    body: JSON.stringify({ error: 'payments-platform has no index', code: 'no_index', fix: 'graphlume index', project: 'payments-platform' }),
  }));
  await open(page, route);
  await expect(page.locator('.state.bad .cmd code').first()).toHaveText('graphlume index');
}

const rgb = (hex: string) => {
  const n = parseInt(hex.replace('#', ''), 16);
  return `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`;
};

/** Light and dark: the page's ground is the theme's --ground, a section's sheet its --sheet, and nothing overflows. */
export async function readsInBothThemes(page: Page, route: string, ready: string): Promise<void> {
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await open(page, route);
    await expect(page.locator(ready).first()).toBeVisible();
    const seen = await page.evaluate(() => {
      const css = getComputedStyle(document.documentElement);
      const section = document.querySelector('#view .section');
      return {
        ground: css.getPropertyValue('--ground').trim(), sheet: css.getPropertyValue('--sheet').trim(),
        body: getComputedStyle(document.body).backgroundColor,
        section: section ? getComputedStyle(section).backgroundColor : '',
      };
    });
    expect(seen.body).toBe(rgb(seen.ground));
    if (seen.section) expect(seen.section).toBe(rgb(seen.sheet));
    await noHorizontalOverflow(page);
  }
  await page.emulateMedia({ colorScheme: 'light' });
}

/** Mocks one tool's answer, in the shape /api/v1/tools/{name} sends. */
export async function answer(page: Page, tool: string, result: unknown, text = ''): Promise<void> {
  await page.route(`**/api/v1/tools/${tool}`, (r) => r.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ tool, text, result, is_error: false }),
  }));
}
