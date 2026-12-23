import { test, expect, open } from '../fixtures/portal';

// The symbol tool is answered here with two pages of names that start with the
// query, so the test does not depend on how many names the fixture holds.
test('P21: a search lists names that start with the query and pages them', async ({ page }) => {
  const asked: Array<{ match?: string; offset?: number }> = [];
  await page.route('**/api/v1/tools/symbol', async (route) => {
    const sent = route.request().postDataJSON() || {};
    if (!sent.match) return route.continue();
    asked.push({ match: sent.match, offset: sent.offset || 0 });
    const second = (sent.offset || 0) > 0;
    const items = second
      ? [{ name: 'handleLate', kind: 'function', path: 'late/late.go', line: 3 }]
      : [{ name: 'handleFirst', kind: 'function', path: 'first/first.go', line: 1 }];
    const result: Record<string, unknown> = { summary: 'names', items };
    if (!second) result.page = { offset: 0, limit: 25, total: 2, returned: 1, next_offset: 1 };
    return route.fulfill({ json: { text: '', is_error: false, result } });
  });
  await open(page, 'search?q=handle');
  const section = page.locator('#similar-names');
  await expect(section).toContainText('Names starting with handle');
  await expect(section).toContainText('handleFirst');
  const more = section.getByRole('button', { name: 'Show more names' });
  await more.click();
  await expect(section).toContainText('handleLate');
  await expect(more).toBeHidden();
  expect(asked).toEqual([{ match: 'prefix', offset: 0 }, { match: 'prefix', offset: 1 }]);
});

test('P21: with no name starting that way, a search offers close spellings', async ({ page }) => {
  await page.route('**/api/v1/tools/symbol', async (route) => {
    const sent = route.request().postDataJSON() || {};
    if (!sent.match) return route.continue();
    const items = sent.match === 'fuzzy' ? [{ name: 'writeJSON', kind: 'function', path: 'json.go', line: 8 }] : [];
    return route.fulfill({ json: { text: '', is_error: false, result: { summary: 'names', items } } });
  });
  await open(page, 'search?q=writJSON');
  await expect(page.locator('#similar-names')).toContainText('Names resembling writJSON');
  await expect(page.locator('#similar-names')).toContainText('writeJSON');
  await expect(page.locator('#similar-names').getByRole('button', { name: 'Show more names' })).toBeHidden();
});
