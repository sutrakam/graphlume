import { test, expect, open } from '../fixtures/portal';

// A repository with many top-level parts, ten of them related: the map opens
// with every name readable, and says what became of the parts it does not draw.
test('a large level opens at a readable zoom and accounts for every part', async ({ page }) => {
  const names = Array.from({ length: 36 }, (_, i) => (i < 12 ? `part${String(i).padStart(2, '0')}/` : `file${i}.yml`));
  const patch = async (r: any, over: (body: any) => any) => {
    const res = await r.fetch();
    const body = await res.json();
    await r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(over(body)) });
  };
  await page.route('**/api/v1/tools/structure', (r) => patch(r, (body) => {
    const at = body.result;
    at.children = names.map((path, i) => ({ path, files: 100 - i, symbols: 1000 - i }));
    at.others = { children: 11, files: 11, symbols: 3 };
    return body;
  }));
  await page.route('**/api/v1/tools/graph', (r) => {
    if (!/file_edges/.test(r.request().postData() ?? '')) return r.continue();
    return patch(r, (body) => {
      const at = body.result;
      const pairs = [[0, 2], [1, 2], [1, 3], [1, 4], [1, 5], [1, 6], [2, 8], [3, 8], [4, 8], [8, 9], [8, 10], [2, 9]];
      at.columns = ['a', 'b', 'c', 'n'];
      at.rows = pairs.map(([a, b]) => [names[a], names[b], 'high', '5']);
      return body;
    });
  });
  await open(page, 'map');
  await expect(page.locator('.mp-note')).toContainText('11 of the 47 parts here, the smallest, are not on this map.');
  await expect(page.locator('.mp-note')).toContainText(/\d+ with no relationship at this level are in the box “\+\d+ more”/);
  const zoom = Number(/zoom (\d+)%/.exec(await page.locator('.mp-zoomlbl').innerText())![1]);
  expect(zoom, 'names are drawn at 11 px down to about 34%').toBeGreaterThanOrEqual(40);
  // The status bar shows whole figures: what has no room is not half there.
  const cut = await page.locator('.mp-figures > span').evaluateAll((els) => {
    const box = els[0].parentElement!.getBoundingClientRect();
    return els.map((e) => e.getBoundingClientRect()).filter((r) => r.top < box.bottom - 2 && r.right > box.right + 0.5).length;
  });
  expect(cut).toBe(0);
});
