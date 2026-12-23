import { test, expect, open } from '../fixtures/portal';
import { answer } from '../fixtures/contract';

// The forms inside a page once took the header search's style: room for an
// icon they do not have, and no space between their fields. The impact page
// also split its answer in two halves, which left the table some 145px.
test('a page form sets its fields and its button in one row, apart from each other', async ({ page }) => {
  for (const route of ['impact?base=HEAD~1&head=HEAD', 'path']) {
    await open(page, route);
    const form = page.locator('main form.search');
    const [a, b, go] = await Promise.all([
      form.locator('input').nth(0).boundingBox(), form.locator('input').nth(1).boundingBox(), form.locator('button').boundingBox(),
    ]);
    expect(b!.y, `${route}: the fields share a row`).toBeCloseTo(a!.y, 0);
    expect(b!.x - (a!.x + a!.width), `${route}: space between the fields`).toBeGreaterThanOrEqual(6);
    expect(go!.x - (b!.x + b!.width), `${route}: space before the button`).toBeGreaterThanOrEqual(6);
    expect(go!.height, `${route}: the button is as tall as the fields`).toBeCloseTo(a!.height, 0);
    const lede = await page.locator('main .lede').boundingBox();
    expect(a!.y - (lede!.y + lede!.height), `${route}: space above the form`).toBeGreaterThanOrEqual(10);
    expect(await form.locator('input').first().evaluate((e) => parseFloat(getComputedStyle(e).paddingLeft)), `${route}: no room for an icon`).toBeLessThan(24);
  }
});

test('the impact page gives its table room to be read', async ({ page }) => {
  await answer(page, 'changes', {
    items: [
      { kind: 'changed', name: 'writeJSON', fqn: 'api.writeJSON', path: 'services/api/json.go', why: 'modified in this range' },
      { kind: 'reached', name: 'Handler', fqn: 'api.Handler', path: 'a.go', confidence: 'exact', why: '1 hop(s) from a changed symbol' },
    ],
  }, '');
  await open(page, 'impact?base=HEAD~1&head=HEAD');
  const table = await page.locator('.diff-reach .table-wrap').boundingBox();
  expect(table!.width).toBeGreaterThanOrEqual(600);
});
