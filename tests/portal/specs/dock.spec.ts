import { test, expect, open, coveredAtCentre } from '../fixtures/portal';

const MAP_CONTROLS = ['Zoom in', 'Zoom out', 'Fit to view', 'Toggle overview'];

test('C-2: the open console leaves the map zoom, fit and overview controls clickable', async ({ page }) => {
  await open(page, 'map');
  await page.locator('#dock-btn').click();
  await expect(page.locator('#dock-drawer')).toBeVisible();
  for (const name of MAP_CONTROLS) {
    const sel = `.mp-zoom button[aria-label="${name}"]`;
    await expect(page.locator(sel)).toBeVisible();
    await expect.poll(() => coveredAtCentre(page, sel), { message: `${name} is under the dock` }).toBe(false);
  }
  await expect.poll(() => coveredAtCentre(page, '.mp-statusbar')).toBe(false);
});

test('C-2: the collapsed console bar does not cover the side rail footer', async ({ page }) => {
  await open(page, 'home');
  // The rail scrolls on its own when its links are taller than the window;
  // the footer is its last item, so bring it into the rail's view first.
  await page.locator('.side-foot').scrollIntoViewIfNeeded();
  await expect.poll(() => coveredAtCentre(page, '.side-foot')).toBe(false);
});
