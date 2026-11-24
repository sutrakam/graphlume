// Admin: tokens and the audit log need identity data this server does not have, so each panel is Not available.
// The status strip is real: /api/v1 and the capabilities.
import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';

const tab = (page: Page, name: RegExp) => page.getByRole('tab', { name });

test.describe('Admin', () => {
  test('heading, focus, tabs; #/admin shows Access tokens', async ({ page }) => {
    await page.goto('/#/admin');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Admin');
    await expectFocusOnHeading(page, 'Admin');
    await expect(tab(page, /^Access tokens$/)).toHaveAttribute('aria-selected', 'true');
    await expect(tab(page, /^Audit log$/)).toHaveAttribute('aria-selected', 'false');
    await expect(page.getByRole('region', { name: 'Access tokens' })).toBeVisible();
  });

  test('the status strip equals /api/v1 and the capabilities', async ({ page }) => {
    await page.goto('/#/admin/tokens');
    await waitForSettled(page);
    const info = await (await page.request.get('/api/v1')).json();
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    const strip = page.getByRole('region', { name: 'Server status' });
    await expect(strip).toContainText('Server is running');
    await expect(strip).toContainText(`${info.project} · profile ${info.profile} · ${caps.tools.length} tools · version ${info.version}`);
    await expect(strip.getByRole('link', { name: 'API docs (OpenAPI)' })).toHaveAttribute('href', info.links.openapi);
    await expect(strip.getByRole('link', { name: 'Agent connection URL' })).toHaveAttribute('href', '/api/v1');
    // Nothing the server cannot know: no project count, token count or uptime.
    await expect(strip).not.toContainText(/active tokens|up for/);
    const openapi = await page.request.get(info.links.openapi);
    expect(openapi.status()).toBe(200);
  });

  test('both links open the server\'s own documents in a new tab', async ({ page }) => {
    await page.goto('/#/admin/tokens');
    await waitForSettled(page);
    for (const [name, path] of [['API docs (OpenAPI)', '/api/v1/openapi.json'], ['Agent connection URL', '/api/v1']] as const) {
      const [popup] = await Promise.all([page.waitForEvent('popup'), clickByRole(page, 'link', name)]);
      await popup.waitForLoadState();
      expect(new URL(popup.url()).pathname).toBe(path);
      expect(popup.url().startsWith(new URL(page.url()).origin)).toBe(true);
      await popup.close();
      await expect(page).toHaveURL(/#\/admin\/tokens$/);
    }
  });

  test('tokens tab: both panels are Not available, one line each, and nothing can be created', async ({ page }) => {
    await page.goto('/#/admin/tokens');
    await waitForSettled(page);
    const list = page.getByRole('region', { name: 'Access tokens' });
    await expect(list).toContainText('Not available on this server');
    await expect(list).toContainText('Turns on when the server has named users and access tokens');
    const form = page.getByRole('region', { name: 'Create a token' });
    await expect(form).toContainText('Not available on this server');
    for (const name of ['Create token', 'Viewer', 'Editor', 'Admin', 'Minimal', 'Standard', 'All', '30 days', '90 days', '1 year']) {
      await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
    }
    await expect(page.getByRole('textbox')).toHaveCount(0);
    await expect(page.getByRole('table')).toHaveCount(0);
  });

  test('audit tab: Not available, and no filter or export that could not work', async ({ page }) => {
    await page.goto('/#/admin/audit');
    await waitForSettled(page);
    await expect(tab(page, /^Audit log$/)).toHaveAttribute('aria-selected', 'true');
    const card = page.getByRole('region', { name: 'Everything that happened' });
    await expect(card).toContainText('Not available on this server');
    await expect(card).toContainText('Turns on when the server records who did what');
    for (const name of ['All tokens', 'Today', 'Export']) await expect(page.getByRole('button', { name })).toHaveCount(0);
  });

  test('tabs: URL, aria-selected, Back and Forward are exact', async ({ page }) => {
    await page.goto('/#/admin/tokens');
    await waitForSettled(page);
    const before = await captureView(page);
    await clickByRole(page, 'tab', /^Audit log$/);
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/admin\/audit$/);
    await expect(tab(page, /^Audit log$/)).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('region', { name: 'Everything that happened' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Create a token' })).toHaveCount(0);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
    await page.goBack();
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Access tokens' })).toBeVisible();
  });

  test('keyboard: arrows move between the tabs and Enter opens one', async ({ page }) => {
    await page.goto('/#/admin/tokens');
    await waitForSettled(page);
    await tab(page, /^Access tokens$/).focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, /^Audit log$/)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/#\/admin\/audit$/);
  });

  test('the server not answering /api/v1 is said plainly', async ({ page }) => {
    await page.route('**/api/v1', (r) => r.fulfill({ status: 500, json: { error: 'down' } }));
    await page.goto('/#/admin/tokens');
    await expect(page.getByRole('region', { name: 'Server status' })).toContainText('The server did not answer');
  });
  test.use({ diagOptions: { allowResponses: [{ url: /\/api\/v1$/, status: 500 }] } });

  for (const t of ['tokens', 'audit']) {
    test(`spacing audit at 1440x960: ${t}`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await page.goto('/#/admin/' + t);
      await waitForSettled(page);
      const v = (await auditSpacing({ fitsViewport: true })).filter((x) => !/\.sr-only/.test(x.selector));
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});
