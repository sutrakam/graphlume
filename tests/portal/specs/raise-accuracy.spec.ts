import { test, expect, open } from '../fixtures/portal';
import type { Page } from '@playwright/test';

/* U-7. Every write is mocked: the enrich POST never reaches the hub, so no
   indexer runs. upkeep answers in phases: not run, running, done. */
const upkeep = (proof: Record<string, unknown>) => ({
  compiler_proof: { present: true, running: false, interrupted: false, phase: 'done', done: 0, total: 0, failed: 0, summary: '', steps: [], ...proof },
  keep_current: { mode: 'none', hooks: { post_commit: false, post_merge: false, post_checkout: false }, watchers: 0 },
  claude_code: { mcp: { status: 'warn' }, status_line: { status: 'warn' } },
  estate: { configured: false, members: 0 }, processes: [],
});
const PHASES = [
  upkeep({ present: false, phase: '', summary: 'no compiler enrichment has run for this index' }),
  upkeep({ running: true, phase: 'running', done: 1, total: 2, summary: 'running, 1 of 2 indexers done',
    steps: [{ project: '.', indexer: 'scip-go', status: 'done' }, { project: 'web', indexer: 'scip-typescript', status: 'running' }] }),
  upkeep({ phase: 'done', done: 2, total: 2, summary: 'finished 1s ago, 2 of 2 indexers',
    steps: [{ project: '.', indexer: 'scip-go', status: 'done' }, { project: 'web', indexer: 'scip-typescript', status: 'done' }] }),
];

async function phasedUpkeep(page: Page): Promise<{ start: () => void }> {
  let phase = 0; let runningServed = 0;
  await page.route('**/api/v1/tools/upkeep', (r) => {
    if (phase === 1 && ++runningServed > 1) phase = 2;
    return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tool: 'upkeep', text: '', result: PHASES[phase], is_error: false }) });
  });
  return { start: () => { phase = 1; } };
}

test.describe('raise accuracy', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'the flow does not depend on width');

  test('the button starts compiler proof and the section follows it to the end', async ({ page }) => {
    const up = await phasedUpkeep(page);
    const tokens: string[] = [];
    await page.route('**/api/v1/hub/projects/*/enrich', (r) => {
      tokens.push(r.request().headers()['cookie'] ?? '');
      up.start();
      return r.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ project: 'p', started: true, already_running: false }) });
    });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'How this index is kept current' });
    await sec.getByRole('button', { name: 'Raise accuracy' }).click();
    const status = sec.getByRole('status');
    await expect(status).toContainText('running, 1 of 2 indexers done');
    await expect(status).toContainText('scip-typescript on web');
    await expect(sec.getByRole('button', { name: 'Raise accuracy' })).toHaveCount(0);
    await expect(page.locator('#proof-state')).toHaveText('proof: 1 of 2');
    await expect(status).toContainText('finished 1s ago, 2 of 2 indexers', { timeout: 10_000 });
    await expect(sec.getByRole('button', { name: 'Raise accuracy' })).toBeVisible();
    await expect(page.locator('#proof-state')).toHaveText('proof: done');
    expect(tokens).toHaveLength(1);
    expect(tokens[0]).toContain('graphlume_hub=');
  });

  test('a refused start says why and offers the button again', async ({ page }) => {
    await phasedUpkeep(page);
    await page.route('**/api/v1/hub/projects/*/enrich', (r) => r.fulfill({
      status: 403, contentType: 'application/json', body: JSON.stringify({ error: 'missing or wrong hub token' }) }));
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'How this index is kept current' });
    await sec.getByRole('button', { name: 'Raise accuracy' }).click();
    await expect(page.locator('#toast')).toContainText('This page cannot make changes');
    await expect(sec.getByRole('button', { name: 'Raise accuracy' })).toBeEnabled();
  });

  test('a hub that cannot start enrichment shows no button', async ({ page }) => {
    await phasedUpkeep(page);
    await page.route('**/api/v1/hub', async (r) => {
      const res = await r.fetch();
      const body = await res.json();
      delete body.enrich;
      await r.fulfill({ response: res, json: body });
    });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'How this index is kept current' });
    await expect(sec).toContainText('Compiler proof: no compiler enrichment has run for this index.');
    await expect(sec.getByRole('button', { name: 'Raise accuracy' })).toHaveCount(0);
  });
});

/* Index Health opened while a run is in progress follows it without a click.
   upkeep answers running until the test says the run is over. */
async function runningUpkeep(page: Page): Promise<{ finish: () => void }> {
  let over = false;
  await page.route('**/api/v1/tools/upkeep', (r) => r.fulfill({ status: 200, contentType: 'application/json',
    body: JSON.stringify({ tool: 'upkeep', text: '', result: PHASES[over ? 2 : 1], is_error: false }) }));
  return { finish: () => { over = true; } };
}

test.describe('raise accuracy: following a run', () => {
  test.skip(({ viewport }) => viewport!.width !== 1280, 'the flow does not depend on width');

  test('a section drawn again during a run keeps following it', async ({ page }) => {
    const up = await runningUpkeep(page);
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'How this index is kept current' });
    await expect(sec.getByRole('status')).toContainText('running, 1 of 2 indexers done');
    // Leave and come back before the first box's poll is due, then let that poll fire.
    await page.evaluate(() => { location.hash = '#/home'; });
    await expect(sec).toHaveCount(0);
    await page.evaluate(() => { location.hash = '#/doctor'; });
    await expect(sec.getByRole('status')).toContainText('running, 1 of 2 indexers done');
    await page.waitForTimeout(2500);
    up.finish();
    await expect(sec.getByRole('status')).toContainText('finished 1s ago, 2 of 2 indexers', { timeout: 10_000 });
  });

  test('a failed read during a run is asked again until the run ends', async ({ page }) => {
    // running, then a 500, then an answer that failed, then done.
    let step = 0;
    await page.route('**/api/v1/tools/upkeep', (r) => {
      if (step === 1) { step = 2; return r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }); }
      const failed = step === 2;
      if (failed) step = 3;
      return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
        tool: 'upkeep', text: failed ? 'upkeep could not read the index' : '', result: failed ? {} : PHASES[step === 3 ? 2 : 1], is_error: failed }) });
    });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'How this index is kept current' });
    await expect(sec.getByRole('status')).toContainText('running, 1 of 2 indexers done');
    step = 1;
    // 2 s, then 4 s after the 500, then 8 s after the failed answer.
    await expect(sec.getByRole('status')).toContainText('finished 1s ago, 2 of 2 indexers', { timeout: 25_000 });
    expect(step).toBe(3);
  });
});
