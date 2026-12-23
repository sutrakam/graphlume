import { test, expect, open } from '../fixtures/portal';
import { graphRows, LATEST_RUN } from '../fixtures/mapquery';
import type { Page } from '@playwright/test';

// UA6: a persona switch on the Map. "Architect" hides function and method nodes.

async function nodeRows(page: Page): Promise<string[][]> {
  const t = page.locator('table.mp-tbl', { has: page.locator('caption', { hasText: /^Nodes/ }) });
  await expect(t.locator('tbody tr').first()).toBeVisible();
  return t.locator('tbody tr').evaluateAll((trs) => trs.map((tr) => [...tr.querySelectorAll('th,td')].map((c) => (c.textContent || '').trim())));
}

async function mixedFile(page: Page): Promise<string> {
  await open(page, 'map');
  const rows = await graphRows(page, `SELECT f.path AS path FROM files f JOIN symbols s ON s.file_id = f.id
    WHERE f.index_run_id = ${LATEST_RUN} AND s.kind IN ('function','method','class','interface','type_alias','table','endpoint','event')
    GROUP BY f.id HAVING sum(s.kind IN ('function','method')) > 0 AND sum(s.kind IN ('class','interface','type_alias')) > 0
    AND count(*) <= 60 ORDER BY f.path LIMIT 1`);
  expect(rows.length, 'the fixture has a file holding both functions and types').toBe(1);
  return String(rows[0].path);
}

test('UA6: the Architect persona hides function and method nodes and keeps types; Everyone brings them back', async ({ page }) => {
  const path = await mixedFile(page);
  await open(page, `map?at=${encodeURIComponent(path)}`);
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  await page.getByRole('button', { name: 'View as table' }).click();
  const before = await nodeRows(page);
  const isFn = (r: string[]) => /^(function|method) ·/.test(r[2]);
  expect(before.some(isFn), 'Everyone shows functions').toBe(true);

  const persona = page.getByRole('group', { name: 'Persona' });
  await persona.getByRole('button', { name: 'Architect' }).click();
  await expect(persona.getByRole('button', { name: 'Architect' })).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(async () => (await nodeRows(page)).some(isFn)).toBe(false);
  const after = await nodeRows(page);
  expect(after.length, 'types stay').toBeGreaterThan(0);
  expect(after.length).toBeLessThan(before.length);

  await persona.getByRole('button', { name: 'Everyone' }).click();
  await expect.poll(async () => (await nodeRows(page)).length).toBe(before.length);
});
