import { test, expect, open } from '../fixtures/portal';

test.describe('repo switch', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'switching does not depend on width');

  test('switching projects shows the new project\'s data and nothing of the last one', async ({ page, request }) => {
    const hub = new URL(process.env.PORTAL_URL!).origin;
    const members = JSON.parse(process.env.PORTAL_MEMBERS!);
    const { token } = await (await request.get(`${hub}/api/v1/hub`)).json();
    const { projects } = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
    const other = (projects as { id: string; path: string }[]).find((p) => p.path === members['checkout-api'])!;
    const attach = await request.post(`${hub}/api/v1/hub/projects/${encodeURIComponent(other.id)}`, { headers: { 'X-GraphLume-Hub-Token': token } });
    expect(attach.ok()).toBe(true);

    // Leave traces of payments-platform: a symbol only it defines, and its routes.
    await open(page, 's/NewScorer');
    await expect(page.getByRole('heading', { level: 1, name: 'NewScorer' })).toBeVisible();
    await open(page, 'endpoints');
    await expect(page.locator('.page-count')).toHaveText(/^Showing 50 of [\d,]+ routes$/);

    await page.locator('#hub-project').selectOption(other.id);
    await expect(page).toHaveURL(new RegExp(`/p/${other.id}/#/endpoints$`));
    await expect(page.locator('#hub-project')).toHaveValue(other.id);
    const count = page.locator('.page-count');
    await expect(count).toHaveText(/^Showing \d+ of \d+ routes$/);
    const total = Number(/of ([\d,]+)/.exec((await count.textContent()) ?? '')![1].replace(/,/g, ''));
    expect(total).toBeLessThan(260);
    await expect(page.locator('#view table tbody tr').filter({ hasText: '/bulk/' })).toHaveCount(0);

    await page.locator('a.brand').click();
    await expect(page.getByRole('heading', { level: 2, name: 'The state of this index' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'NewScorer', exact: true })).toHaveCount(0);
  });
});
