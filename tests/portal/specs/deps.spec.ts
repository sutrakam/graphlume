import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes, answer } from '../fixtures/contract';

test('deps: declared dependencies, counted, with how many files import each', async ({ page }) => {
  await open(page, 'deps');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 dependencies$/);
  await expect(page.locator('#view table tbody tr').filter({ hasText: '@types/lodash' })).toHaveCount(1);
  await page.getByRole('checkbox', { name: 'Only the ones no indexed file imports' }).check();
  const imported = await page.locator('#view table tbody tr td:last-child').allTextContents();
  expect(imported.length).toBeGreaterThan(0);
  expect(imported.every((t) => t.trim() === '0 files')).toBe(true);
  await noHorizontalOverflow(page);
});

test('deps: without advisories the check says nothing was checked, and how to supply them', async ({ page }) => {
  await open(page, 'deps?tab=vulns');
  await expect(page.getByRole('heading', { name: 'No advisories were given, so nothing was checked' })).toBeVisible();
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume vulns --advisories' })).toBeVisible();
});

test('deps: licences and the SBOM', async ({ page }) => {
  await open(page, 'deps?tab=licences');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 licences$/);
  await open(page, 'deps?tab=sbom');
  await expect(page.getByText(/^CycloneDX 1\.\d+: \d+ components?\./)).toBeVisible();
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume sbom > sbom.cdx.json' })).toBeVisible();
});

test.describe('deps: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('a checked advisory set lists the affected packages and whether they are used', async ({ page }) => {
    await answer(page, 'vulns', {
      checked: true,
      summary: { affected: 1, not_affected: 2, referenced: 0 },
      findings: [{ advisory: 'GHSA-29mw-wpgm-hmr9', severity: 'HIGH', package: { name: 'lodash', version: '4.17.20', ecosystem: 'npm',
        manifest: 'apps/billing-web/package.json', line: 12 }, status: 'affected', reason: '4.17.20 < 4.17.21', fixed_in: ['4.17.21'],
        reachability: { state: 'not_imported' } }],
      caveats: ['Advisories you did not supply were not checked.'],
    });
    await open(page, 'deps?tab=vulns');
    const row = page.locator('#view table tbody tr').filter({ hasText: 'GHSA-29mw-wpgm-hmr9' });
    await expect(row).toContainText('lodash 4.17.20');
    await expect(row).toContainText('4.17.21');
    await expect(row).toContainText('not imported');
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'deps', 'deps', async () => {
      await expect(page.locator('.page-count')).toHaveText(/dependencies$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'deps', '.page-count'); });
});
