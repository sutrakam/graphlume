import { test, expect, open } from '../fixtures/portal';
import { answer } from '../fixtures/contract';

const RUNS = 'FROM index_runs ORDER BY id';

test('runs: an index with one run says there is nothing inside it to compare, and how to compare two commits', async ({ page }) => {
  await open(page, 'doctor');
  const sec = page.getByRole('region', { name: 'What changed between runs' });
  await expect(sec.getByRole('heading', { name: /^This index holds one run \(run \d+/ })).toBeVisible();
  await expect(sec.locator('.cmd code')).toContainText('graphlume diff --from-index ../at-base/.graphlume/index.db');
});

test.describe('runs: with two runs', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test.beforeEach(async ({ page }) => {
    await page.route('**/api/v1/tools/graph', async (r) => {
      const body = r.request().postDataJSON() as { query?: string };
      if (!String(body.query || '').includes(RUNS)) return r.continue();
      return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
        tool: 'graph', is_error: false,
        result: { columns: ['id', 'rev', 'status', 'committed'], rows: [[3, '8f3c1abe', 'ready', 0], [4, 'a19d7e0c', 'ready', 1]] },
        text: '| id | rev | status | committed |\n|---|---|---|---|\n| 3 | 8f3c1abe | ready | 0 |\n| 4 | a19d7e0c | ready | 1 |\n',
      }) });
    });
  });

  test('the newest earlier run is compared with the committed one', async ({ page }) => {
    await answer(page, 'rundiff', {
      base: { run_id: 3 }, head: { run_id: 4 },
      symbols: [{ change: 'symbol_added', key: { path: 'a.go', fqn: 'a.New', kind: 'function' },
        to: { path: 'a.go', fqn: 'a.New', kind: 'function', name: 'New', start: { line: 3, col: 1 }, end: { line: 9, col: 1 } } }],
      edges: [{ change: 'edge_added' }, { change: 'edge_removed' }], caveats: { comparable: true },
    });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec.getByRole('combobox', { name: 'Compare from run' })).toHaveValue('3');
    await expect(sec.locator('.metric-card').filter({ hasText: 'Relationships' })).toContainText('2');
    const row = sec.locator('table tbody tr').filter({ hasText: 'New' });
    await expect(row).toContainText('added');
    await expect(row).toContainText('a.go:3');
  });

  test('runs that are not comparable say so before the rows', async ({ page }) => {
    await answer(page, 'rundiff', { base: { run_id: 3 }, head: { run_id: 4 }, caveats: { comparable: false, notes: ['run 3 is degraded'] } });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec).toContainText('not fully comparable');
    await expect(sec.getByRole('heading', { name: 'No definition changed' })).toBeVisible();
  });

  // The run list is mocked and the fixture holds no run 3, so the real tool
  // would refuse; one route answers 500 first and the mocked comparison after.
  test('a 500 from rundiff offers Retry, and Retry asks again', async ({ page }) => {
    let fail = true;
    await page.route('**/api/v1/tools/rundiff', (r) => (fail
      ? r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' })
      : r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
        tool: 'rundiff', text: '', is_error: false, result: { base: { run_id: 3 }, head: { run_id: 4 }, caveats: { comparable: true } },
      }) })));
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec.locator('.state.bad')).toContainText('could not be loaded');
    fail = false;
    await sec.getByRole('button', { name: 'Retry' }).click();
    await expect(sec.locator('.metric-card').first()).toBeVisible();
  });
});
