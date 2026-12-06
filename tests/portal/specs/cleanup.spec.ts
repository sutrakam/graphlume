import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import type { APIRequestContext, Page } from '@playwright/test';

/* C-16. The hub's clean routes are mocked: nothing in this run's projects is
   removed, and the other specs keep their indexes. */
type Proj = { id: string; name: string; path: string; attached: boolean };
const DETACH = ['processes', 'claude', 'hooks', 'guidance', 'ignore', 'mcp'];

async function target(request: APIRequestContext): Promise<Proj> {
  const hub = new URL(process.env.PORTAL_URL!).origin;
  const members = JSON.parse(process.env.PORTAL_MEMBERS!);
  const { projects } = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
  return (projects as Proj[]).find((p) => p.path === members['payments-core'])!;
}

async function mockClean(page: Page, request: APIRequestContext, planStatus = 200) {
  const hub = new URL(process.env.PORTAL_URL!).origin;
  const { projects } = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
  const calls = { plan: [] as any[], apply: [] as any[], tokens: [] as string[] };
  await page.route('**/api/v1/hub/clean', (r) => r.fulfill({ json: {
    parts: [...DETACH, 'index', 'cache', 'registry'],
    projects: (projects as Proj[]).map((p) => ({ id: p.id, name: p.name, path: p.path, attached: p.attached, present: ['index', 'hooks'], index_bytes: 2097152 })),
  } }));
  await page.route('**/api/v1/hub/clean/plan', (r) => {
    const body = r.request().postDataJSON();
    calls.plan.push(body); calls.tokens.push(r.request().headers()['x-graphlume-hub-token'] ?? '');
    if (planStatus !== 200) return r.fulfill({ status: planStatus, json: { error: 'payments-core changed since it was read; preview again' } });
    return r.fulfill({ json: { plan_id: 'plan-1', parts: body.parts, expires: '2099-01-01T00:00:00Z',
      projects: body.projects.map((id: string) => ({ id, name: (projects as Proj[]).find((p) => p.id === id)!.name, path: '/x',
        actions: body.parts.map((part: string) => ({ part, text: `would remove ${part}` })) })) } });
  });
  await page.route('**/api/v1/hub/clean/apply', (r) => {
    calls.apply.push(r.request().postDataJSON()); calls.tokens.push(r.request().headers()['x-graphlume-hub-token'] ?? '');
    const plan = calls.plan[calls.plan.length - 1];
    return r.fulfill({ json: { parts: plan.parts, failed: 0,
      projects: plan.projects.map((id: string) => ({ id, name: (projects as Proj[]).find((p) => p.id === id)!.name, path: '/x', actions: plan.parts.map((part: string) => ({ part, text: 'removed' })) })) } });
  });
  return calls;
}

test.describe('cleanup', () => {
  test('the panel fits at every width', async ({ page, request }) => {
    const t = await target(request);
    await mockClean(page, request);
    await open(page, 'indexes');
    await page.getByRole('button', { name: `Clean ${t.name}`, exact: true }).click();
    await expect(page.getByRole('region', { name: 'Cleanup' })).toBeVisible();
    await noHorizontalOverflow(page);
  });

  test.describe('flows', () => {
    test.skip(({ viewport }) => viewport!.width !== 1440, 'the flows do not depend on width');

    test('a cleanup is previewed first and applied on a second click', async ({ page, request }) => {
      const t = await target(request);
      const calls = await mockClean(page, request);
      await open(page, 'indexes');
      await expect(page.getByRole('columnheader', { name: 'Holds' }).first()).toBeVisible();
      await page.getByRole('button', { name: `Clean ${t.name}`, exact: true }).click();
      const panel = page.getByRole('region', { name: 'Cleanup' });
      await expect(panel.getByRole('heading', { name: 'Clean 1 project' })).toBeVisible();
      await expect(panel.getByRole('radio', { name: 'Detach from tools, keep the index' })).toBeChecked();
      await expect(panel.getByRole('checkbox', { name: 'index', exact: true })).not.toBeChecked();
      await expect(panel.getByRole('checkbox', { name: 'index', exact: true })).toBeDisabled();
      await panel.getByRole('button', { name: 'Preview what would be removed' }).click();
      const preview = page.getByRole('region', { name: 'Cleanup preview' });
      await expect(preview).toContainText('would remove hooks');
      expect(calls.plan).toEqual([{ projects: [t.id], parts: DETACH }]);
      // The name changes to 'Click again to clean' once armed, so match either.
      const go = preview.getByRole('button', { name: /^(Clean 1 project|Click again to clean)$/ });
      await go.click();
      await expect(go).toHaveText('Click again to clean');
      expect(calls.apply).toHaveLength(0);
      await go.click();
      const result = page.getByRole('region', { name: 'Cleanup result' });
      await expect(result.getByRole('heading', { name: 'Cleaned', exact: true })).toBeVisible();
      await expect(result).toContainText(`${t.name} ${DETACH.length} things removed`);
      expect(calls.apply).toEqual([{ plan_id: 'plan-1' }]);
      expect(calls.tokens.every((tok) => tok !== '')).toBe(true);
      await result.getByRole('button', { name: 'Done' }).click();
      await expect(result).toHaveCount(0);
    });

    test('deleting an index waits for the project name to be typed', async ({ page, request }) => {
      const t = await target(request);
      const calls = await mockClean(page, request);
      await open(page, 'indexes');
      await page.getByRole('button', { name: `Clean ${t.name}`, exact: true }).click();
      const panel = page.getByRole('region', { name: 'Cleanup' });
      await panel.getByRole('radio', { name: 'Delete the index and its cache only' }).check();
      await panel.getByRole('button', { name: 'Preview what would be removed' }).click();
      const preview = page.getByRole('region', { name: 'Cleanup preview' });
      const go = preview.getByRole('button', { name: 'Clean 1 project' });
      await expect(go).toBeDisabled();
      const confirm = preview.getByRole('textbox', { name: `Type ${t.name} to confirm` });
      await confirm.fill(`${t.name}x`);
      await expect(go).toBeDisabled();
      await confirm.fill(t.name);
      await expect(go).toBeEnabled();
      await go.click();
      await expect(page.getByRole('region', { name: 'Cleanup result' })).toBeVisible();
      expect(calls.plan[0].parts).toEqual(['index', 'cache']);
      expect(calls.apply).toHaveLength(1);
    });

    test('a refused preview says why and removes nothing', async ({ page, request }) => {
      const t = await target(request);
      const calls = await mockClean(page, request, 409);
      await open(page, 'indexes');
      await page.getByRole('button', { name: `Clean ${t.name}`, exact: true }).click();
      const panel = page.getByRole('region', { name: 'Cleanup' });
      await panel.getByRole('button', { name: 'Preview what would be removed' }).click();
      await expect(panel.getByRole('alert')).toHaveText('payments-core changed since it was read; preview again');
      expect(calls.apply).toHaveLength(0);
    });

    test('choosing the parts sends exactly those', async ({ page, request }) => {
      const t = await target(request);
      const calls = await mockClean(page, request);
      await open(page, 'indexes');
      await page.getByRole('button', { name: `Clean ${t.name}`, exact: true }).click();
      const panel = page.getByRole('region', { name: 'Cleanup' });
      await panel.getByRole('radio', { name: 'Choose the parts' }).check();
      const preview = panel.getByRole('button', { name: 'Preview what would be removed' });
      await expect(preview).toBeDisabled();
      await panel.getByRole('checkbox', { name: 'hooks', exact: true }).check();
      await panel.getByRole('checkbox', { name: 'mcp', exact: true }).check();
      await preview.click();
      await expect(page.getByRole('region', { name: 'Cleanup preview' })).toBeVisible();
      expect(calls.plan[0]).toEqual({ projects: [t.id], parts: ['hooks', 'mcp'] });
    });

    test('a hub without cleanup shows no cleanup controls', async ({ page }) => {
      await page.route('**/api/v1/hub/clean', (r) => r.fulfill({ status: 404, json: { error: 'cleanup is not available in this hub' } }));
      await open(page, 'indexes');
      await expect(page.getByRole('heading', { name: /^Attached \(\d+\)$/ })).toBeVisible();
      await expect(page.getByRole('columnheader', { name: 'Holds' })).toHaveCount(0);
      await expect(page.getByRole('button', { name: /^Clean / })).toHaveCount(0);
    });
  });
});
