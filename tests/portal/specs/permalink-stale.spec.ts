import { test, expect, open } from '../fixtures/portal';

// PF8: a copied permalink names the index revision that answered, and a
// reader who opens one after the index moved is told so.
test('PF8: a permalink carries @rev, and a stale one says which revision answered', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'home');
  await expect.poll(() => page.evaluate(() => (window as any).indexRevision())).not.toBeNull();
  const rev = await page.evaluate(() => (window as any).indexRevision());

  // The link carries the revision, after the page's own query.
  const link = await page.evaluate(() => (window as any).permalinkFor('#/s/writeJSON?path=a.go', 7));
  expect(link).toBe('#/s/writeJSON?path=a.go&%40rev=7');
  expect(await page.evaluate(() => (window as any).permalinkFor('#/home', 7))).toBe('#/home?%40rev=7');

  // A link from the current revision shows no notice.
  await page.goto(`${process.env.PORTAL_URL}#/doctor?%40rev=${rev}`);
  await expect(page.locator('#view > *').first()).toBeVisible();
  await expect(page.locator('#rev-note')).toHaveCount(0);

  // A link from another revision says so, and the page still draws.
  await page.goto(`${process.env.PORTAL_URL}#/health?%40rev=${rev}-old`);
  const note = page.locator('#rev-note');
  await expect(note).toBeVisible();
  await expect(note).toHaveText(`Answer from revision ${rev}-old; current is ${rev}.`);
});
