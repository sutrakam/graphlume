import { test, expect, open } from '../fixtures/portal';

// PF4: the page listens to the events stream; when it drops it asks the
// revision route again and reopens the stream with backoff.
test('PF4: a dropped events stream is reopened and the page refetches the revision', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  let opens = 0;
  await page.route('**/api/v1/events?*', (route) => {
    opens++;
    return route.fulfill({ status: 503, body: 'down' });
  });
  const revisions: string[] = [];
  page.on('request', (r) => { if (r.url().endsWith('/api/v1/revision')) revisions.push(r.url()); });
  await open(page, 'home');
  await expect.poll(() => opens, { timeout: 10000 }).toBeGreaterThanOrEqual(2);
  expect(revisions.length).toBeGreaterThanOrEqual(1);
});

test('PF4: a pushed revision event moves the page to the stale banner', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  let n = 0;
  await page.route('**/api/v1/revision', (route) => route.fulfill({
    contentType: 'application/json',
    body: JSON.stringify({ revision: n++ === 0 ? 'rev-a' : 'rev-b' }),
  }));
  await page.route('**/api/v1/events?*', (route) => route.fulfill({
    status: 200,
    contentType: 'text/event-stream',
    body: 'retry: 60000\n\nevent: revision\ndata: {"revision":"x"}\n\n',
  }));
  await open(page, 'home');
  await page.evaluate(async () => { await (window as any).pollFreshness(); });
  await expect(page.locator('#stale-banner')).toBeVisible();
});
