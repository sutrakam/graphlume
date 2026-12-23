import { test, expect, open } from '../fixtures/portal';

// GF4: Home lists the questions the index itself suggests (context with no
// task), each with the signal it came from.
test('suggested questions: Home lists questions from the index, each with its signal', async ({ page }) => {
  const bodies: unknown[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/api/v1/tools/context')) bodies.push(r.postDataJSON());
  });
  await open(page, 'home');
  const sec = page.getByRole('region', { name: 'Questions to start from' });
  const rows = sec.locator('ol.suggested > li');
  await expect(rows.first()).toBeVisible();
  expect(await rows.count()).toBeLessThanOrEqual(8);
  await expect(rows.first().locator('.qk')).toHaveText(/ambiguous|central|isolated|loosely held/i);
  await expect(rows.first().locator('.qe')).not.toBeEmpty();
  // Asked with no task: the no-task answer, not a context pack.
  expect(bodies.length).toBeGreaterThan(0);
  expect((bodies[0] as Record<string, unknown>).task).toBeUndefined();
});

test.describe('suggested questions: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await page.route('**/api/v1/tools/context', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'home');
    const sec = page.getByRole('region', { name: 'Questions to start from' });
    await expect(sec.locator('.state.bad')).toContainText('could not be loaded');
    await page.unroute('**/api/v1/tools/context');
    await sec.getByRole('button', { name: 'Retry' }).click();
    await expect(sec.locator('ol.suggested > li').first()).toBeVisible();
  });
  test('an index with nothing to ask says so', async ({ page }) => {
    await page.route('**/api/v1/tools/context', (r) => r.fulfill({
      status: 200, contentType: 'application/json',
      body: JSON.stringify({ is_error: false, result: { summary: '0 suggested question(s) to start from.', items: [], notes: ['The index holds nothing to ask about.'] } }),
    }));
    await open(page, 'home');
    const sec = page.getByRole('region', { name: 'Questions to start from' });
    await expect(sec).toContainText('No question to suggest');
  });
});
