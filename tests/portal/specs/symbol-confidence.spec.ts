import { test, expect, open, SYM } from '../fixtures/portal';

test('W-11: the callers tab offers the map\'s four levels', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const group = page.getByRole('group', { name: 'Which relationships to show' });
  for (const name of ['Proven only', '≥ very likely', '≥ uncertain', 'All']) {
    await expect(group.getByRole('button', { name, exact: true })).toBeVisible();
  }
  await expect(group.getByRole('button', { name: 'All', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await group.getByRole('button', { name: '≥ uncertain', exact: true }).click();
  await expect(page).toHaveURL(/floor=medium/);
  await expect(page.getByRole('group', { name: 'Which relationships to show' }).getByRole('button', { name: '≥ uncertain', exact: true }))
    .toHaveAttribute('aria-pressed', 'true');
});

test('W-11: the callers tab says call sites and callers apart', async ({ page }) => {
  await open(page, `s/${SYM}`);
  await expect(page.locator('#count-callers')).toHaveText(/^\d+ call sites? · \d+ callers?$/);
  await expect(page.locator('.verdict')).toContainText('Used directly by');
});

test('W-11: the callers count is the server\'s caller_counts, not one counted from a page', async ({ page }) => {
  const answered = page.waitForResponse((r) => r.url().endsWith('/api/v1/tools/callers') && r.request().method() === 'POST');
  await open(page, `s/${SYM}`);
  const body = await (await answered).json();
  const cc = body.result && body.result.caller_counts;
  expect(cc, 'the callers answer carries caller_counts {callers, call_sites}').toBeTruthy();
  expect(typeof cc.callers).toBe('number');
  expect(typeof cc.call_sites).toBe('number');
  const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;
  await expect(page.locator('#count-callers')).toHaveText(`${plural(cc.call_sites, 'call site')} · ${plural(cc.callers, 'caller')}`);
});
