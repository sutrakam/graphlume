import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { readsInBothThemes } from '../fixtures/contract';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test('handoff: the Agents page builds the capsule with a budget and a goal, and copies it', async ({ page }) => {
  await open(page, 'agents');
  const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
  await card.getByLabel('Token budget for the capsule').fill('800');
  await card.getByLabel('What the session is for').fill('finish retries');
  await card.getByRole('button', { name: 'Build the capsule' }).click();
  const capsule = card.locator('.cmd code').first();
  await expect(capsule).toContainText('# Session handoff');
  await expect(capsule).toContainText('Goal: finish retries');
  await expect(card.getByText('tokens used of the budget')).toBeVisible();
  await card.locator('.cmd').first().getByRole('button', { name: 'Copy' }).click();
  await expect(page.locator('#toast')).toHaveText('Copied');
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('Goal: finish retries');
  await noHorizontalOverflow(page);
});

test.describe('handoff: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('a base git cannot resolve is the tool\'s refusal, shown as one', async ({ page }) => {
    await open(page, 'agents');
    const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
    await card.getByLabel('Compare the working tree against this revision').fill('nonexistent-ref');
    await card.getByRole('button', { name: 'Build the capsule' }).click();
    await expect(card.getByRole('heading', { name: 'This question could not be answered' })).toBeVisible();
    await expect(card).toContainText('is not a revision in this repository');
  });

  test('a 500 offers Retry, which builds it again', async ({ page }) => {
    await page.route('**/api/v1/tools/handoff', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'agents');
    const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
    await card.getByRole('button', { name: 'Build the capsule' }).click();
    await expect(card.locator('.state.bad')).toContainText('could not be loaded');
    await page.unroute('**/api/v1/tools/handoff');
    await card.getByRole('button', { name: 'Retry' }).click();
    await expect(card.locator('.cmd code').first()).toContainText('# Session handoff');
  });

  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'agents', '.handoff-form'); });
});
