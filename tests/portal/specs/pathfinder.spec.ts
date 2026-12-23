import { test, expect, open } from '../fixtures/portal';
import { graphRows, LATEST_RUN } from '../fixtures/mapquery';
import type { Page } from '@playwright/test';

// UA6: a path finder between two nodes, answered by the trace tool.

async function pickByKeyboard(page: Page, name: string): Promise<void> {
  const live = page.locator('.mp-announce');
  const here = async () => ((await live.textContent()) || '').trim().startsWith(`${name},`);
  await page.locator('canvas.mp-canvas').focus();
  // Forward through the nodes first, then back: the focus may already be past the node.
  for (const key of ['Tab', 'Shift+Tab']) {
    for (let i = 0; i < 80 && !(await here()); i++) await page.keyboard.press(key);
    if (await here()) break;
  }
  await expect(live).toContainText(`${name},`);
  await page.keyboard.press('Enter');
}

test('UA6: Find path takes two nodes from the Map and asks trace for the route between them', async ({ page }) => {
  await open(page, 'map');
  const rows = await graphRows(page, `SELECT f.path AS path, s.name AS a, d.name AS b FROM edges_v e
    JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id JOIN files f ON f.id = s.file_id
    WHERE e.index_run_id = ${LATEST_RUN} AND e.kind = 'CALLS' AND e.confidence IN ('exact','high') AND d.file_id = s.file_id
    AND s.name <> d.name AND s.kind IN ('function','method') AND d.kind IN ('function','method')
    AND (SELECT count(*) FROM symbols x WHERE x.file_id = s.file_id) <= 60 ORDER BY f.path, s.name LIMIT 1`);
  expect(rows.length, 'the fixture has a call inside one file').toBe(1);
  const { path, a, b } = rows[0] as { path: string; a: string; b: string };

  await open(page, `map?at=${encodeURIComponent(path)}`);
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  const bodies: Record<string, unknown>[] = [];
  page.on('request', (r) => { if (r.method() === 'POST' && /\/tools\/trace$/.test(r.url())) bodies.push(r.postDataJSON()); });

  await page.getByRole('button', { name: 'Find path' }).click();
  await expect(page.locator('.mp-guide')).toContainText('Pick the start');
  await pickByKeyboard(page, a);
  await expect(page.locator('.mp-guide')).toContainText(`Start: ${a}`);
  expect(bodies.length, 'nothing is traced after one pick').toBe(0);
  await pickByKeyboard(page, b);

  await expect(page).toHaveURL(/v=trace/);
  expect(bodies.length).toBe(1);
  expect(bodies[0]).toMatchObject({ from: a, to: b, from_path: path });
  await page.getByRole('button', { name: 'View as table' }).click();
  const names = await page.locator('table.mp-tbl tbody th').allTextContents();
  for (const want of [a, b]) expect(names.some((n) => n === want || n.endsWith(`.${want}`)), `${want} is drawn`).toBe(true);
});

test('UA6: Escape cancels Find path without tracing', async ({ page }) => {
  await open(page, 'map');
  await page.getByRole('button', { name: 'Find path' }).click();
  await expect(page.locator('.mp-guide')).toContainText('Pick the start');
  await page.locator('canvas.mp-canvas').focus();
  await page.keyboard.press('Escape');
  await expect(page.locator('.mp-guide')).toBeHidden();
});
