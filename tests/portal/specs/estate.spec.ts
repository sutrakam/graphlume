import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes, answer } from '../fixtures/contract';

test('estate: links between the member repositories, counted', async ({ page }) => {
  await open(page, 'estate');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 links$/);
  // publish also uses two of the library's types on that line, each its own
  // link; the call is the row that names the method, and there is one of it.
  const fromPublish = page.locator('#view table tbody tr').filter({ hasText: 'checkout-api:publish' });
  const row = fromPublish.filter({ hasText: 'payments-core:Writer.WriteMessages' });
  await expect(row).toHaveCount(1);
  await expect(row).toContainText('method calls (kafka.Writer).WriteMessages');
  await expect(fromPublish.filter({ hasText: 'payments-core:Message' })).toContainText('uses the type kafka.Message');
  await noHorizontalOverflow(page);
});

test('estate: callers of a member\'s symbol from the other repositories', async ({ page }) => {
  await open(page, 'estate');
  await page.getByRole('button', { name: 'Callers from anywhere' }).click();
  await page.getByRole('searchbox', { name: 'Symbol as member:name' }).fill('payments-core:Gateway.Charge');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/action=callers&symbol=payments-core%3AGateway.Charge/);
  await expect(page.locator('#view table tbody tr').filter({ hasText: 'checkout-api:PaymentService.Capture' })).toHaveCount(1);
  await expect(page.locator('.page-count')).toHaveText(/^Showing (1 of 1 caller|\d+ of \d+ callers)$/);
});

test.describe('estate: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  const noEstateTool = async (page: import('@playwright/test').Page) => {
    await page.route('**/api/v1/tools', (r) => r.fulfill({ status: 200, contentType: 'application/json',
      body: JSON.stringify({ profile: 'full', total_estimated_tokens: 0, tools: [{ name: 'overview' }, { name: 'upkeep' }] }) }));
  };

  test('no estate configured: how to set one up', async ({ page }) => {
    await noEstateTool(page);
    await answer(page, 'upkeep', { estate: { configured: false, members: 0 } });
    await open(page, 'estate');
    await expect(page.getByRole('heading', { name: /^No estate is configured for / })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: /^estate: estate\.yml$/ })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: 'graphlume ui stop && graphlume ui' })).toBeVisible();
  });

  test('an estate file that cannot be read: the reason, not a blank page', async ({ page }) => {
    await noEstateTool(page);
    await answer(page, 'upkeep', { estate: { configured: true, file: 'estate.yml', members: 0,
      error: "multirepo: estate.yml lists no members under 'members:'" } });
    await open(page, 'estate');
    await expect(page.getByRole('heading', { name: 'The estate file could not be read' })).toBeVisible();
    await expect(page.getByText('lists no members')).toBeVisible();
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'estate', 'estate', async () => {
      await expect(page.locator('.page-count')).toHaveText(/^Showing \d+ of \d+ links$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'estate', '.page-count'); });
});
