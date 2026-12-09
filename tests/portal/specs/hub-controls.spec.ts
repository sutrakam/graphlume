import { test, expect, open } from '../fixtures/portal';

/* PF9. The hub's stop route is mocked: the hub running this suite keeps running. */
test('PF9: the Indexes page shows the hub version and stops it on request', async ({ page }) => {
  const calls: string[] = [];
  await page.route('**/api/v1/hub/stop', (r) => {
    calls.push(r.request().method());
    return r.fulfill({ status: 202, json: { stopping: true, version: 'x' } });
  });
  await page.route('**/api/v1/hub', (r) => {
    if (r.request().method() !== 'GET') return r.continue();
    return r.fetch().then(async (res) => {
      const body = await res.json();
      return r.fulfill({ json: { ...body, authorised: true, can_stop: true, version: '1.2.3' } });
    });
  });
  await open(page, 'indexes');
  await expect(page.locator('.hub-controls')).toContainText('Hub version 1.2.3');
  await page.getByRole('button', { name: 'Restart hub' }).click();
  await expect(page.locator('.hub-controls [role=status]')).toContainText('stopping');
  expect(calls).toEqual(['POST']);
});
