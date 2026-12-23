import { test, expect, open, SYM } from '../fixtures/portal';

// P22: a symbol page asks every tab for its count, and only the open tab for
// its rows. A tab's rows are fetched when it is opened.
test('P22: closed tabs ask for counts only; opening one fetches its rows', async ({ page }) => {
  const sent: Record<string, Array<Record<string, unknown>>> = {};
  await page.route('**/api/v1/tools/*', async (route) => {
    const tool = route.request().url().split('/').pop() as string;
    (sent[tool] ||= []).push(route.request().postDataJSON() || {});
    return route.continue();
  });
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await expect(page.locator('#count-calls')).not.toHaveText('');
  // The open tab (callers) asked for rows; Calls and Type hierarchy for counts.
  expect(sent.callers.some((a) => !a.count_only)).toBe(true);
  expect(sent.callees.every((a) => a.count_only === true)).toBe(true);
  expect(sent.implementations.every((a) => a.count_only === true)).toBe(true);
  await page.getByRole('tab', { name: /^Calls/ }).click();
  await expect(page.locator('#tab-calls')).toHaveAttribute('aria-selected', 'true');
  await expect.poll(() => sent.callees.some((a) => !a.count_only)).toBe(true);
});
