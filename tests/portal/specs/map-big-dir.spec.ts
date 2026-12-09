import { test, expect, open } from '../fixtures/portal';

test('P20: a map level is the server rollup, at most 36 children, not a query the page writes', async ({ page }) => {
  const asked: { tool: string; body: any }[] = [];
  page.on('request', (r) => {
    const m = /\/api\/v1\/tools\/([a-z_]+)$/.exec(new URL(r.url()).pathname);
    if (m && r.method() === 'POST') asked.push({ tool: m[1], body: r.postDataJSON() });
  });
  const answered = page.waitForResponse((r) => /\/api\/v1\/tools\/structure$/.test(r.url()));
  await open(page, 'map');
  const res = await (await answered).json();
  await expect(page.locator('.mp-legend li').first()).toBeVisible();

  const rollup = asked.find((c) => c.tool === 'structure');
  expect(rollup, 'the level asks the structure tool').toBeTruthy();
  expect(JSON.stringify(rollup!.body)).toContain('"top":36');
  // No ad-hoc SQL sizes the children of the level.
  const sizing = asked.filter((c) => c.tool === 'graph' && /FROM files f LEFT JOIN file_symbols/.test(JSON.stringify(c.body)));
  expect(sizing).toHaveLength(0);
  const children = (res.structuredContent ?? res).children ?? [];
  expect(children.length).toBeLessThanOrEqual(36);
});
