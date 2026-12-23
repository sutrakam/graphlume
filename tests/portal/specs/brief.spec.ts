import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, showsTheUpgradeBanner, readsInBothThemes } from '../fixtures/contract';

const TASK = 'add retry to the payment capture';
const ROUTE = `change?task=${encodeURIComponent(TASK)}`;

test('scope: the Refactor Planner briefs a task: files to start in, tests to run, files not to open', async ({ page }) => {
  await open(page, 'change');
  await page.getByRole('searchbox', { name: 'The task, in a sentence' }).fill(TASK);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/change\?task=add%20retry/);
  const brief = page.getByRole('region', { name: `Brief for ${TASK}` });
  await expect(brief.getByRole('heading', { name: `Brief: ${TASK}` })).toBeVisible();
  await expect(brief.getByRole('heading', { name: 'Start in these files' })).toBeVisible();
  await expect(brief.locator('table').first().locator('tbody tr').first()).toBeVisible();
  await expect(brief.getByText('files not to open')).toBeVisible();
  await expect(brief.locator('.cmd code').filter({ hasText: 'graphlume tool call scope task=' })).toBeVisible();
  await noHorizontalOverflow(page);
});

test('scope: a task that names nothing here says so, not an empty table', async ({ page }) => {
  await open(page, `change?task=${encodeURIComponent('zzzz qqqq wwww')}`);
  await expect(page.getByRole('heading', { name: 'No file matched this task' })).toBeVisible();
  await expect(page.getByText(/Nothing matched/).first()).toBeVisible();
});

test.describe('scope: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, ROUTE, 'scope', async () => {
      await expect(page.getByRole('heading', { name: 'Start in these files' })).toBeVisible();
    });
  });
  test('an outdated index shows the one banner', async ({ page }) => { await showsTheUpgradeBanner(page, ROUTE); });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, ROUTE, 'table'); });
});
