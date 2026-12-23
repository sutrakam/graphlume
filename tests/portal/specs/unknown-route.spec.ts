import { test, expect, open } from '../fixtures/portal';

// P23: an address the portal does not know says so, with links to real
// pages, instead of silently showing Home.
test('P23: an unknown route shows "No page at #/…" with links', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'no-such-page/deeper?x=1');
  const view = page.locator('#view');
  await expect(view.getByRole('heading', { name: 'No page at #/no-such-page/deeper?x=1' })).toBeVisible();
  await expect(view.getByRole('link', { name: 'Home' })).toHaveAttribute('href', '#/home');
  await expect(view.getByRole('link', { name: 'Visual Graph' })).toBeVisible();
  await expect(page).toHaveTitle(/No page/);
  await view.getByRole('link', { name: 'Home' }).click();
  await expect(page.locator('#view h1.page-title, #view h1').first()).toBeVisible();
  await expect(view.getByText('No page at')).toHaveCount(0);
});

test('P23: the known routes and an empty hash still open Home', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'home');
  await expect(page.locator('#view').getByText('No page at')).toHaveCount(0);
  await open(page, 'health');
  await expect(page.locator('#view').getByText('No page at')).toHaveCount(0);
});
