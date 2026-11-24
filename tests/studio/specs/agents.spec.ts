// Agent activity: the usage table equals the stats tool; Savings and agent detection are Not available; writes are hidden.
import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, clickByRole, expectFocusOnHeading, waitForSettled } from '../helpers';

async function tool(page: Page, name: string, args: object = {}): Promise<any> {
  const r = await page.request.post('/api/v1/tools/' + name, { data: args });
  expect(r.status(), `tool ${name}`).toBe(200);
  return r.json();
}
async function withoutTools(page: Page, ...names: string[]): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const j = await res.json();
    j.tools = (j.tools as string[]).filter((t) => !names.includes(t));
    await route.fulfill({ response: res, json: j });
  });
}
const tab = (page: Page, name: RegExp) => page.getByRole('tab', { name });
const audit = (v: { selector: string }[]) => v.filter((x) => !/\.sr-only/.test(x.selector));

test.describe('Agent activity', () => {
  test('heading, focus, and the three tabs with their badges', async ({ page }) => {
    await page.goto('/#/agents');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Agent activity');
    await expectFocusOnHeading(page, 'Agent activity');
    const list = page.getByRole('tablist', { name: 'Agent activity views' });
    await expect(list.getByRole('tab')).toHaveCount(3);
    // the mock's "Partial" and "New backend" tags are design annotations, not shipped UI
    await expect(tab(page, /^Live activity/)).toHaveText('Live activity');
    await expect(tab(page, /^Savings/)).toHaveText('Savings');
    await expect(tab(page, /^Connect agents/)).toHaveAttribute('aria-selected', 'false');
    await expect(tab(page, /^Live activity/)).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel')).toBeVisible();
  });

  test('live activity: one row per tool, with the counts of the stats answer the page received', async ({ page }) => {
    const answered = page.waitForResponse((r) => r.url().endsWith('/tools/stats') && r.request().method() === 'POST');
    await page.goto('/#/agents');
    await waitForSettled(page);
    const s = (await (await answered).json()).result.session_stats;
    const table = page.getByRole('table', { name: 'Calls per tool since the server started' });
    const tools = s.tools as any[];
    await expect(table.locator('tbody tr')).toHaveCount(tools.length);
    for (const t of tools) {
      const row = table.locator('tbody tr').filter({ has: page.getByText(t.tool, { exact: true }) });
      await expect(row.locator('td').nth(1)).toHaveText(String(t.calls));
      const failed = (t.tool_errors ?? 0) + (t.protocol_errors ?? 0);
      if (failed) await expect(row.locator('td').nth(0)).toContainText(`${failed} failed`);
      else await expect(row.locator('td').nth(0)).not.toContainText('failed');
      await expect(row.locator('td').nth(2)).toContainText(`${Number(t.estimated_result_tokens).toLocaleString('en-US')} tokens`);
    }
    // The mock's columns, in its order, where the server has the data (When, Agent and Reading files instead need a
    // per-call log this server does not keep).
    await expect(table.locator('thead th')).toHaveText(['What it asked', 'Calls', 'Answer size']);
    await expect(table.locator('tbody tr').filter({ has: page.getByText('stats', { exact: true }) }).locator('td').nth(0)).toContainText('How much has been asked?');
    // Most calls first.
    const counts = await table.locator('tbody tr td:nth-child(2)').allInnerTexts();
    const nums = counts.map((c) => Number(c.replace(/,/g, '')));
    expect([...nums].sort((a, b) => b - a)).toEqual(nums);
    // The footer states the totals of the same answer; the estimate is called an estimate, and the files line an upper bound, not a saving.
    await expect(page.getByText(new RegExp(`^${s.calls} calls?, ${s.failures} failed, answers of about ${Number(s.estimated_result_tokens).toLocaleString('en-US')} tokens since the server started`))).toBeVisible();
    await expect(page.getByText('Token figures are estimates (bytes divided by 4).')).toBeVisible();
    if (s.cited_files) await expect(page.getByText(/not a saving/)).toBeVisible();
  });

  test('refresh asks stats again and the table follows the new answer', async ({ page }) => {
    await page.goto('/#/agents');
    await waitForSettled(page);
    const answered = page.waitForResponse((r) => r.url().endsWith('/tools/stats') && r.request().method() === 'POST');
    await clickByRole(page, 'button', 'Refresh');
    const s = (await (await answered).json()).result.session_stats;
    await waitForSettled(page);
    const row = page.getByRole('table', { name: 'Calls per tool since the server started' }).locator('tbody tr').filter({ has: page.getByText('stats', { exact: true }) });
    const mine = (s.tools as any[]).find((t) => t.tool === 'stats');
    expect(mine, 'the first load was counted').toBeTruthy();
    await expect(row.locator('td').nth(1)).toHaveText(String(mine.calls));
  });

  test('an empty server says so', async ({ page }) => {
    await page.route('**/api/v1/tools/stats', (r) => r.fulfill({ json: { tool: 'stats', text: '', is_error: false, result: { session_stats: { calls: 0, failures: 0, since: '2026-01-01T00:00:00Z', tools: [], tool_definitions: { profile: 'full', tools: 3, estimated_tokens_per_request: 100 } } } } }));
    await page.goto('/#/agents');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'No calls since this server started' })).toBeVisible();
  });

  test('tabs: URL, aria-selected, panels, Back and Forward are exact', async ({ page }) => {
    await page.goto('/#/agents');
    await waitForSettled(page);
    const v0 = await captureView(page);
    await clickByRole(page, 'tab', /^Savings/);
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/agents\?tab=savings$/);
    await expect(tab(page, /^Savings/)).toHaveAttribute('aria-selected', 'true');
    await expect(tab(page, /^Live activity/)).toHaveAttribute('aria-selected', 'false');
    await expect(page.getByRole('table')).toHaveCount(0);
    const v1 = await captureView(page);
    await clickByRole(page, 'tab', /^Connect agents/);
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/agents\?tab=setup$/);
    const v2 = await captureView(page);
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(v1);
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(v0);
    await page.goForward();
    await page.goForward();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(v2);
  });

  test('a deep link opens its tab; an unknown tab falls back to Live activity', async ({ page }) => {
    await page.goto('/#/agents?tab=setup');
    await waitForSettled(page);
    await expect(tab(page, /^Connect agents/)).toHaveAttribute('aria-selected', 'true');
    await page.goto('/#/agents?tab=nonsense');
    await waitForSettled(page);
    await expect(tab(page, /^Live activity/)).toHaveAttribute('aria-selected', 'true');
  });

  test('savings: Not available, with one line saying why and what turns it on', async ({ page }) => {
    await page.goto('/#/agents?tab=savings');
    await waitForSettled(page);
    const panel = page.getByRole('tabpanel');
    await expect(panel).toContainText('Not available on this server');
    await expect(panel).toContainText('Turns on with the savings backend');
    await expect(panel).not.toContainText(/\d+(\.\d+)?[kM]? tokens/);
  });

  test('connect agents: detection is Not available; connect and test are not offered without writes', async ({ page, studio }) => {
    await page.goto('/#/agents?tab=setup');
    await waitForSettled(page);
    const panel = page.getByRole('tabpanel');
    await expect(panel.getByRole('region', { name: 'Agents on this computer' })).toContainText('Not available on this server');
    await expect(panel.getByRole('region', { name: 'Agents on this computer' })).toContainText('agent-detection tool');
    if (!studio.writesEnabled) {
      for (const name of ['Connect', 'Test', 'Setup guide', 'Minimal', 'Standard', 'Full']) await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
    }
    const stats = (await tool(page, 'stats')).result.session_stats.tool_definitions;
    const side = page.getByRole('region', { name: 'How much should agents see?' });
    await expect(side).toContainText(`This server shows agents the ${stats.profile} set: ${stats.tools} tools.`);
    await expect(side).toContainText(`about ${Number(stats.estimated_tokens_per_request).toLocaleString('en-US')} tokens on every request`);
  });

  test('keyboard: arrows move between tabs, Enter opens the focused one', async ({ page }) => {
    await page.goto('/#/agents');
    await waitForSettled(page);
    await tab(page, /^Live activity/).focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, /^Savings/)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/tab=savings/);
    await page.keyboard.press('End');
    await expect(tab(page, /^Connect agents/)).toBeFocused();
    await page.keyboard.press('Home');
    await expect(tab(page, /^Live activity/)).toBeFocused();
  });

  test('stats not registered: Not available; stats failing: error with Retry', async ({ page }) => {
    await withoutTools(page, 'stats');
    await page.goto('/#/agents');
    await waitForSettled(page);
    await expect(page.getByRole('tabpanel')).toContainText('Turns on when the server registers the stats tool');
    await expect(page.getByRole('alert')).toHaveCount(0);
  });

  test.describe('stats failing', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/stats/, status: 500 }] } });
    test('shows what failed and Retry brings the table back', async ({ page }) => {
      let fail = true;
      await page.route('**/api/v1/tools/stats', (r) => (fail ? r.fulfill({ status: 500, json: { error: { code: 'x', message: 'boom' } } }) : r.continue()));
      await page.goto('/#/agents');
      await waitForSettled(page);
      await expect(page.getByRole('alert')).toContainText('The server could not answer');
      fail = false;
      await page.getByRole('button', { name: 'Retry' }).click();
      await expect(page.getByRole('table', { name: 'Calls per tool since the server started' })).toBeVisible();
    });
  });

  for (const t of ['activity', 'savings', 'setup']) {
    test(`spacing audit at 1440x960: ${t}`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await page.goto('/#/agents?tab=' + t);
      await waitForSettled(page);
      const v = audit(await auditSpacing({ fitsViewport: true }));
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});
