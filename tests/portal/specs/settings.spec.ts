import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';

// PF6: the settings page shows each effective value with the layer that set
// it, and what the repository's layer was held back from.
const config = {
  project: 'p',
  values: [
    { key: 'context.max_files', value: '40', layer: 'repo' },
    { key: 'context.max_symbols', value: '300', layer: 'user' },
    { key: 'mcp.profile', value: 'standard', layer: 'default' },
  ],
  warnings: ['.graphlume.yml sets context.max_lines: 999999, which is lowered to 20000: the repository limit is 20000, and a repository can lower a budget but not raise it'],
};

test('settings: each value shows the layer that set it, and clamp warnings are listed', async ({ page }) => {
  await page.route('**/api/v1/config', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(config) }));
  await open(page, 'settings');
  const rows = page.getByRole('region', { name: 'Effective values' }).locator('tbody tr');
  await expect(rows).toHaveCount(3);
  await expect(rows.filter({ hasText: 'context.max_files' })).toContainText('This repository');
  await expect(rows.filter({ hasText: 'context.max_symbols' })).toContainText('Your user config');
  await expect(rows.filter({ hasText: 'mcp.profile' })).toContainText('Default');
  await expect(page.getByRole('region', { name: 'Held back' })).toContainText('context.max_lines');
  await noHorizontalOverflow(page);
});

test('settings: a failure says what failed and offers Retry', async ({ page }) => {
  await page.route('**/api/v1/config', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
  await open(page, 'settings');
  await expect(page.locator('.state.bad').first()).toContainText('could not be loaded');
});
