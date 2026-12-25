import { execFileSync } from 'child_process';
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';

/* The Savings page: the hook's ledger, shown as it changes. */
const line = (events: number, raw: number, shown: number, basis: string) =>
  ({ events, raw_bytes: raw, compressed_bytes: shown, tokens_saved: Math.trunc((raw - shown) / 4), basis });
const day = (back: number) => {
  const d = new Date(Date.now() - back * 86400000);
  return d.toISOString().slice(0, 10);
};
const REPORT = {
  days: 7, since: '', wrapped_commands: line(31, 900000, 120000, 'measured: what the command printed, and what was shown'),
  read_guard: { ...line(12, 480000, 60000, 'net: what the Read would have returned, less what was read'), follow_up_read_bytes: 40000, tokens_saved: 95000 },
  grep_guard: line(4, 0, 2800, 'the answer is added to a search that runs'), kept_output_read_back: line(0, 0, 0, ''),
  repeated_output: line(26, 640000, 90000, 'measured: less the lines the same agent already had'),
  symbol_reads: line(9, 300000, 9000, 'upper bound'), hook_decisions: 410, passed_through: 363,
  total_raw_bytes: 1380000, total_compressed_bytes: 222800, total_tokens_saved: 289300, today_tokens_saved: 41200,
  by_day: [{ date: day(3), events: 8, tokens_saved: 90000 }, { date: day(2), events: 9, tokens_saved: -1200 }, { date: day(0), events: 30, tokens_saved: 41200 }],
  mcp: { calls: 88, result_bytes: 260000, named_file_bytes: 0, skeleton_calls: 0 }, token_basis: 'bytes / 4',
  recent: [{ time: new Date().toISOString(), what: 'shortened a command\'s output', raw_bytes: 40000, shown_bytes: 4000, tokens_saved: 9000 }],
  gaps: [{ code: 'other_hook', what: 'another hook also handles shell commands (squeeze)', do: 'Keep one of them.' }],
  as_of: '', hook_registered: true, indexed: true,
};

test.describe('savings', () => {
  test('the figures, their basis and what holds them back', async ({ page }) => {
    await page.route('**/api/v1/savings?*', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(REPORT) }));
    await open(page, 'savings');
    const view = page.locator('#view');
    await expect(view.getByText('41,200').first()).toBeVisible();
    await expect(view.getByText('289,300').first()).toBeVisible();
    await expect(view).toContainText('a cost, not taken off');
    await expect(view).toContainText('Repeated output left out');
    await expect(view).toContainText('47 of 410');
    await expect(view).toContainText('Another hook also handles shell commands (squeeze).');
    await expect(view.getByRole('img', { name: /Tokens saved per day/ })).toBeVisible();
    await expect(view.locator('.savings-bar.neg')).toHaveCount(1);
    await expect(page.locator('.side a[aria-current="page"]')).toContainText('Savings');
    await noHorizontalOverflow(page);
    if (process.env.SAVINGS_SHOT) await page.screenshot({ path: `${process.env.SAVINGS_SHOT}-${page.viewportSize()!.width}.png`, fullPage: true });
  });

  test('a saving shows by itself, and a failed update keeps the figures', async ({ page }) => {
    test.skip(page.viewportSize()!.width !== 1440, 'it does not depend on width');
    await open(page, 'savings');
    const view = page.locator('#view');
    await expect(view).toContainText('The Claude Code hook is not registered in this project');
    await expect(view).toContainText('Nothing saved in this period');
    // A wrapped command, as Claude Code runs it.
    execFileSync(process.env.PORTAL_BIN!, ['hook', 'wrap', '--', 'for i in $(seq 1 3000); do echo "=== RUN   Test$i"; echo "--- PASS: Test$i (0.00s)"; done'],
      { cwd: process.env.PORTAL_PROJECT, env: { ...process.env, HOME: process.env.PORTAL_HOME } });
    await expect(view).toContainText('Shortened commands', { timeout: 15_000 });
    await expect(view).toContainText('GraphLume shortened a command\'s output');
    await page.route('**/api/v1/savings?*', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"internal","message":"x"}}' }));
    await expect(view).toContainText('The last update failed', { timeout: 15_000 });
    await expect(view).toContainText('Shortened commands');
  });

  test('paused, the page does not ask', async ({ page }) => {
    test.skip(page.viewportSize()!.width !== 1440, 'it does not depend on width');
    let asked = 0;
    await page.route('**/api/v1/savings?*', (r) => { asked += 1; return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(REPORT) }); });
    await open(page, 'savings');
    await page.getByLabel('Refresh').selectOption('0');
    await expect.poll(() => asked).toBe(2);
    await page.waitForTimeout(6000);
    expect(asked).toBe(2);
  });
});
