import { test, expect, open, toolCalls, SYM } from '../fixtures/portal';
import { failsThenRetries } from '../fixtures/contract';

test('owners: the tab names who changed what a change reaches, and the bus factor of its file', async ({ page }) => {
  await open(page, `s/${SYM}?tab=owners`);
  const panel = page.locator('#tabpanel');
  await expect(panel.locator('table tbody tr').first()).toBeVisible();
  await expect(panel.locator('table')).toContainText('J. Okafor');
  await expect(panel.getByText(/From \d+ commits? between \d{4}-\d{2}-\d{2} and \d{4}-\d{2}-\d{2}\./)).toBeVisible();
  await expect(panel.getByRole('heading', { name: 'Bus factor of its file' })).toBeVisible();
  await expect(panel.getByText(/json\.go: bus factor \d+/)).toBeVisible();
  await expect(panel).not.toContainText('@');
});

test('owners: the symbol page asks owners only when the tab is opened', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  expect(calls.get('owners')).toBeUndefined();
  await page.getByRole('tab', { name: /^Owners/ }).click();
  await expect(page.locator('#tabpanel table')).toContainText('J. Okafor');
  expect(calls.get('owners')).toBe(1);
});

test.describe('owners: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, `s/${SYM}?tab=owners`, 'owners', async () => {
      await expect(page.locator('#tabpanel table')).toContainText('J. Okafor');
    });
  });
});
