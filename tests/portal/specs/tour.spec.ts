import { test, expect, open, toolCalls } from '../fixtures/portal';
import { failsThenRetries } from '../fixtures/contract';

test('tour: Home offers a reading order and draws it on request', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'home');
  const sec = page.getByRole('region', { name: 'Find your way around' });
  await expect(sec.getByRole('button', { name: 'Show a reading order' })).toBeVisible();
  expect(calls.get('tour')).toBeUndefined();
  await sec.getByRole('button', { name: 'Show a reading order' }).click();
  const first = sec.locator('ol.tour > li').first();
  await expect(first).toBeVisible();
  await expect(first.locator('a.name').first()).toHaveAttribute('href', /^#\/s\//);
  await expect(sec.locator('.tour-steps li').first()).toContainText('called at');
});

test.describe('tour: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await page.route('**/api/v1/tools/tour', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'home');
    const sec = page.getByRole('region', { name: 'Find your way around' });
    await sec.getByRole('button', { name: 'Show a reading order' }).click();
    await expect(sec.locator('.state.bad')).toContainText('could not be loaded');
    await page.unroute('**/api/v1/tools/tour');
    await sec.getByRole('button', { name: 'Retry' }).click();
    await expect(sec.locator('ol.tour > li').first()).toBeVisible();
  });
});

// UA6: the guided tour on the Map moves the camera from one entry point to the next.
test('UA6: the Map tour steps through the entry points and moves the camera to each', async ({ page }) => {
  await open(page, 'map');
  await page.getByRole('button', { name: 'Tour', exact: true }).click();
  const guide = page.locator('.mp-guide');
  await expect(guide).toContainText('Stop 1 of');
  const canvas = page.locator('canvas.mp-canvas');
  const live = page.locator('.mp-announce');
  await expect(canvas).toHaveAttribute('data-tour-camera', /.+/);
  const first = await canvas.getAttribute('data-tour-camera');
  const firstTitle = (await guide.locator('.mp-guide-title').textContent()) || '';
  const entry = firstTitle.replace(/^Stop \d+ of \d+: /, '').split(' · ')[0];
  await expect(live).toContainText(entry);

  await guide.getByRole('button', { name: 'Next' }).click();
  await expect(guide).toContainText('Stop 2 of');
  await expect(canvas).not.toHaveAttribute('data-tour-camera', first!);

  await guide.getByRole('button', { name: 'Previous' }).click();
  await expect(guide).toContainText('Stop 1 of');
  await guide.getByRole('button', { name: 'Stop tour' }).click();
  await expect(guide).toBeHidden();
});
