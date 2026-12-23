import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, showsTheUpgradeBanner, readsInBothThemes, answer } from '../fixtures/contract';

test('policy: the check, its violations, the architecture and the rules, as CI sees them', async ({ page }) => {
  await open(page, 'policy');
  const check = page.getByRole('region', { name: 'Policy check' });
  await expect(check.locator('.verdict')).toContainText(/^Failed for .+\.\.HEAD: \d+ errors?, \d+ warnings? from 2 rule types checked\.$/);
  await expect(check.locator('table tbody tr').filter({ hasText: 'handlers-never-touch-the-database' }).first()).toBeVisible();
  await expect(check.locator('.page-count')).toHaveText(/^Showing \d+ of \d+ violations$/);

  const arch = page.getByRole('region', { name: 'Architecture' });
  const crossing = arch.locator('table').first().locator('tbody tr').filter({ hasText: 'handlers' }).filter({ hasText: 'store' });
  await expect(crossing).toContainText('forbidden');
  await expect(arch.getByRole('link', { name: 'Show them on the map' })).toHaveAttribute('href', '#/map?arch=1');

  const rules = page.getByRole('region', { name: 'What each rule checks' });
  await expect(rules).toContainText('no_new_cycles');
  await expect(rules).toContainText('architecture');
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume policy check --format sarif --out policy.sarif' })).toBeVisible();
  await noHorizontalOverflow(page);
});

test('policy: a base revision is passed to the check and shown in the verdict', async ({ page }) => {
  await open(page, 'policy');
  await page.getByRole('searchbox', { name: 'Compare from this revision' }).fill('HEAD~3');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/policy\?base=HEAD~3/);
  await expect(page.getByRole('region', { name: 'Policy check' }).locator('.verdict')).toContainText('HEAD~3..HEAD');
});

test.describe('policy: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('no policy declared is said plainly, with the command that lists the rule types', async ({ page }) => {
    await answer(page, 'policy', { evaluated: [], violations: [], errors: 0, warnings: 0, passed: true });
    await answer(page, 'arch', { architecture_declared: false, note: 'No architecture: block in .graphlume.yml.' });
    await open(page, 'policy');
    await expect(page.getByRole('heading', { name: 'No policy is declared' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'No architecture is declared' })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: /^graphlume policy explain$/ }).first()).toBeVisible();
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'policy', 'policy', async () => {
      await expect(page.getByRole('region', { name: 'Policy check' }).locator('.verdict')).toBeVisible();
    });
  });
  test('an outdated index shows the one banner', async ({ page }) => { await showsTheUpgradeBanner(page, 'policy'); });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'policy', '.verdict'); });
});
