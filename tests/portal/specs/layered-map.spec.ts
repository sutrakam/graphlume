import { test, expect, open } from '../fixtures/portal';
import type { Page } from '@playwright/test';

// UA1: the Layers view shows folders, then the communities inside a folder, with
// portals to other layers and edges summed between containers.

async function tableRows(page: Page, caption: RegExp): Promise<string[][]> {
  const t = page.locator('table.mp-tbl', { has: page.locator('caption', { hasText: caption }) });
  await expect(t.locator('tbody tr').first()).toBeVisible();
  return t.locator('tbody tr').evaluateAll((trs) => trs.map((tr) => [...tr.querySelectorAll('th,td')].map((c) => (c.textContent || '').trim())));
}

async function showTable(page: Page): Promise<void> {
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  const toggle = page.getByRole('button', { name: 'View as table' });
  if ((await toggle.getAttribute('aria-pressed')) !== 'true') await toggle.click();
}

/** Asks the graph tool directly: the sum of file relationships between two folders at the default floor. */
async function filesBetween(page: Page, from: string, to: string): Promise<number> {
  const q = `SELECT sum(r.n) AS n FROM file_edges r JOIN files sf ON sf.id = r.src_file_id JOIN files df ON df.id = r.dst_file_id
    WHERE r.index_run_id = (SELECT max(id) FROM index_runs WHERE status IN ('ready','degraded'))
    AND r.kind IN ('CALLS','INSTANTIATES','IMPLEMENTS','EXTENDS','READS','WRITES','PUBLISHES','CONSUMES','DEPENDS_ON','EXPOSES','CONFIGURED_BY')
    AND r.confidence IN ('medium','high','exact') AND sf.path LIKE '${from}%' AND df.path LIKE '${to}%'`;
  return page.evaluate(async (query) => {
    const r = await fetch('/api/v1/tools/graph', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ query, limit: 200 }) });
    const a = await r.json();
    const body = a.result ?? a.structuredContent ?? a;
    if (!body.rows) throw new Error('the graph tool returned no rows');
    return Number(body.rows?.[0]?.[0] ?? 0);
  }, q.replace(/\s+/g, ' '));
}

test('UA1: the root layer draws folders as containers; each line is the sum of the file relationships between two folders', async ({ page }) => {
  await open(page, 'map?v=layers');
  await showTable(page);
  const nodes = await tableRows(page, /^Nodes/);
  expect(nodes.some((r) => r[1] === 'dir'), 'a folder is a container').toBe(true);
  const edges = await tableRows(page, /^Relationships/);
  const folderEdges = edges.filter((r) => r[0] !== r[1]);
  expect(folderEdges.length).toBeGreaterThan(0);
  let checked = 0;
  for (const [from, to, , count] of folderEdges.slice(0, 5)) {
    const want = await filesBetween(page, `${from}/`, `${to}/`);
    expect(Number(count), `${from} → ${to}`).toBe(want);
    checked++;
  }
  expect(checked).toBeGreaterThan(0);
});

test('UA1: drilling into a folder shows its communities by name, with portals to other layers; the crumb goes back up', async ({ page }) => {
  await open(page, 'map?v=layers');
  await showTable(page);
  const nodes = await tableRows(page, /^Nodes/);
  const folder = nodes.find((r) => r[1] === 'dir' && /^services$/.test(r[0]));
  expect(folder, 'the fixture has a services folder').toBeTruthy();

  // Drill in with the keyboard: select the container, then open it.
  const canvas = page.locator('canvas.mp-canvas');
  const live = page.locator('.mp-announce');
  await page.getByRole('button', { name: 'View as table' }).click();
  await canvas.focus();
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press('Tab');
    if (((await live.textContent()) || '').trim().startsWith('services')) break;
  }
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/at=services%2F/);
  await expect(page.locator('.mp-path')).toContainText('services');

  await showTable(page);
  const inner = await tableRows(page, /^Nodes/);
  const communities = inner.filter((r) => r[1] === 'dir');
  expect(communities.length, 'communities are containers').toBeGreaterThan(0);
  for (const c of communities) expect(c[2], `${c[0]} carries its counts`).toMatch(/inside · \d+ crossing/);
  expect(communities.every((r) => r[0].trim() !== ''), 'every community has a readable name').toBe(true);
  expect(inner.some((r) => r[1] === 'boundary' && /portal/.test(r[2])), 'a portal leads to another layer').toBe(true);

  // Up again through the crumb.
  await page.locator('.mp-path .mp-crumb', { hasText: 'repository' }).click();
  await expect(page).not.toHaveURL(/at=/);
  await showTable(page);
  expect((await tableRows(page, /^Nodes/)).some((r) => r[0] === 'services' && r[1] === 'dir')).toBe(true);
});
