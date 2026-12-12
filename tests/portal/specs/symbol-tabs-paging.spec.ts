import { test, expect, open, SYM } from '../fixtures/portal';

// The callers answer is rewritten to say more rows follow (next_cursor), and
// the continuation is answered with one more row, so the test does not depend
// on a fixture symbol with more rows than one page.
test('P4: a symbol tab with a next_cursor offers Load more and appends the next rows', async ({ page }) => {
  const cursors: unknown[] = [];
  await page.route('**/api/v1/tools/callers', async (route) => {
    const sent = route.request().postDataJSON() || {};
    if (sent.cursor) {
      cursors.push(sent.cursor);
      const body = { text: '', is_error: false, result: { summary: 'more', items: [{ name: 'lateCaller', kind: 'function', path: 'late/late.go', line: 7, why: 'calls it' }] } };
      return route.fulfill({ json: body });
    }
    const res = await route.fetch();
    const body = await res.json();
    body.result = { ...body.result, next_cursor: 'cursor-2' };
    return route.fulfill({ response: res, json: body });
  });
  await open(page, `s/${SYM}`);
  const rows = page.locator('#tabpanel table tbody tr');
  await expect(rows.first()).toBeVisible();
  const before = await rows.count();
  const more = page.getByRole('button', { name: 'Load more' });
  await more.click();
  await expect(rows).toHaveCount(before + 1);
  await expect(page.locator('#tabpanel')).toContainText('lateCaller');
  expect(cursors).toEqual(['cursor-2']);
  // The continuation carried no next_cursor, so there is nothing more to load.
  await expect(more).toBeHidden();
});

test('P4: a symbol tab without a next_cursor shows no Load more', async ({ page }) => {
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0);
});
