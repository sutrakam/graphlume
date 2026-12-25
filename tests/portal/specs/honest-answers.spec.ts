import type { Page } from '@playwright/test';
import { test, expect, open } from '../fixtures/portal';

/* A page may show only what was answered: a check that failed is not a "none",
   a list that was cut says of how many, and a figure nobody worked out is not
   a zero. The tools answer for themselves here unless a test needs one to fail
   or needs a state the fixture does not have. */

const FAILED = { status: 200, contentType: 'application/json',
  body: JSON.stringify({ text: 'error_code: internal\nThe index could not be read.', is_error: true, result: null }) };

/** Makes one tool answer with an error, as a deleted index does. */
const breaks = (page: Page, tool: string) => page.route(`**/api/v1/tools/${tool}`, (r) => r.fulfill(FAILED));

test.describe('routes and tables', () => {
  test.slow(); // each route or table is asked about by itself

  test('a handler that touches no table is not listed as leading to one', async ({ page }) => {
    await open(page, 't/payments?tab=routes');
    const panel = page.getByRole('tabpanel');
    // Its own handlers are found although a struct field has the table's name.
    await expect(panel.locator('table')).toContainText('capture', { timeout: 90_000 });
    // The /bulk/ handlers touch nothing.
    await expect(panel).not.toContainText('/bulk/');
    await expect(page.locator('.verdict').first()).not.toContainText(/\b[2-9]\d+ routes? leads? to it/);
  });

  test('a table one route reaches says so, and every route is read', async ({ page }) => {
    await open(page, 't/fraud_flags?tab=routes');
    await expect(page.getByRole('tabpanel').locator('table tbody tr').first()).toBeVisible({ timeout: 90_000 });
    await expect(page.locator('#view')).not.toContainText('No route is known');
    await expect(page.locator('#view')).not.toContainText('of 50 ');
  });

  test('a route claims no table it was not shown to reach, and no “none” from a part of them', async ({ page }) => {
    await open(page, 'explore');
    const link = page.locator('a[href^="#/r/"][href*="bulk"]').first();
    await expect(link).toBeVisible({ timeout: 60_000 });
    await link.click();
    await expect(page.locator('.verdict').first()).toContainText('Not every table was checked, so it may reach one', { timeout: 90_000 });
    // The page asks about the first 40 of the fixture's 64 tables.
    await page.getByRole('tab', { name: /Tables it reaches/ }).click();
    await expect(page.getByRole('tabpanel')).toContainText(/None of the \d+ tables checked is within reach of Serve/);
    await expect(page.getByRole('tabpanel')).toContainText('so this is not a “none”');
  });

  test('when the check fails, the table page does not say none', async ({ page }) => {
    await breaks(page, 'trace');
    await open(page, 't/payments?tab=routes');
    await expect(page.locator('#view')).toContainText(/could not be checked/, { timeout: 90_000 });
    await expect(page.locator('#view')).not.toContainText(/No route is known|leads? to it, as far/);
  });

  test('Deep Explorer lists every route and counts them', async ({ page }) => {
    await open(page, 'explore');
    await expect(page.locator('#view')).toContainText(/2\d\d/, { timeout: 60_000 });
    const total = await page.evaluate(async () => {
      const r = await fetch('/api/v1/tools/endpoints', { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{"limit":1}' });
      return (await r.json()).result.page.total as number;
    });
    expect(total).toBeGreaterThan(200);
    await expect(page.locator('#view')).toContainText(String(total));
  });
});

test.describe('search', () => {
  test('part of a name finds the whole one', async ({ page }) => {
    await open(page, 'search?q=write');
    await expect(page.locator('#similar-names')).toContainText('writeJSON');
  });

  test('the search box offers names that start with what is typed', async ({ page }) => {
    await open(page, 'home');
    await page.keyboard.press('/');
    await page.keyboard.type('writeJ');
    await expect(page.locator('[role="listbox"]').first()).toContainText('writeJSON');
  });

  test('a search that could not be asked does not say nothing was found', async ({ page }) => {
    // The server stopped while the page stayed open.
    await open(page, 'home');
    await page.route('**/api/v1/tools/**', (r) => r.abort());
    await page.goto(`${process.env.PORTAL_URL}#/search?q=writeJSON`);
    await expect(page.locator('.state.bad').first()).toContainText('This search could not be loaded');
    await expect(page.locator('#view')).not.toContainText('Nothing named');
    // The server runs and its index is gone.
    await page.unroute('**/api/v1/tools/**');
    for (const tool of ['symbol', 'search', 'graph']) await breaks(page, tool);
    await page.goto(`${process.env.PORTAL_URL}#/search?q=writeJSO`);
    await expect(page.locator('.state.bad').first()).toContainText('The index could not be read');
    await expect(page.locator('#view')).not.toContainText('Nothing named');
  });
});

test.describe('project pages', () => {
  test('Config & Infra lists the deployment units', async ({ page }) => {
    // The fixture declares no unit. The index still has to accept the page's
    // query; only then is it answered with one, in the columns it asked for.
    await page.route('**/api/v1/tools/graph', async (r) => {
      if (!/infra_units/.test(r.request().postData() || '')) return r.continue();
      const res = await r.fetch(); const a = await res.json();
      if (!a.is_error) {
        const unit: Record<string, unknown> = { name: 'checkout-api', unit_type: 'deployment', path: 'deploy/checkout.yaml', total: 1 };
        a.result.rows = [(a.result.columns as string[]).map((c) => unit[c] ?? '')];
      }
      return r.fulfill({ response: res, json: a });
    });
    await open(page, 'config');
    const row = page.locator('#view tr', { hasText: 'deploy/checkout.yaml' });
    await expect(row).toContainText('checkout-api');
    await expect(row).toContainText('deployment');
    await expect(page.locator('#view')).not.toContainText('No deployment or infrastructure unit');
  });

  test('blind spots are counted in full, grouped, placed and explained', async ({ page }) => {
    await open(page, 'blindspots');
    const view = page.locator('#view');
    await expect(view.locator('.verdict')).toContainText(/(\d+) blind spots in \d+ kinds?/);
    const said = Number(/(\d+) blind spot/.exec((await view.locator('.verdict').textContent()) || '')![1]);
    expect(said).toBeGreaterThan(50);
    expect(await view.locator('h2').count()).toBeGreaterThan(1);
    await expect(view.locator('td a', { hasText: /\.\w+:\d+/ }).first()).toBeVisible();
    await expect(view).toContainText('Fix: ');
    // The search stops at 50 of one kind: the box beside it may not say there are no gaps.
    await expect(view).not.toContainText('reported no gaps');
  });

  test('a failed read is a failure on Index Health and Invariants, not a clean result', async ({ page }) => {
    await breaks(page, 'graph');
    await open(page, 'doctor');
    await expect(page.locator('.state.bad').first()).toContainText('The index could not be read');
    await expect(page.locator('#view')).not.toContainText('parsed cleanly');
    await open(page, 'invariants');
    await expect(page.locator('.state.bad').first()).toContainText('The index could not be read');
    await expect(page.locator('.metric-cards')).toHaveCount(0);
  });

  test('without git, Index Health does not say HEAD moved', async ({ page }) => {
    await page.route('**/api/v1/tools/overview', async (r) => {
      const res = await r.fetch(); const a = await res.json();
      a.result.provenance = { ...a.result.provenance, built_at_sha: '', head_sha: '', head_matches_build: false };
      await r.fulfill({ response: res, json: a });
    });
    await open(page, 'doctor');
    await expect(page.locator('.metric-cards')).toContainText('No commit was recorded');
    await expect(page.locator('body')).not.toContainText('HEAD has moved');
  });

  test('SQL columns with one name keep their own values', async ({ page }) => {
    await open(page, 'sql');
    await page.locator('#view input.term-input').fill("SELECT 'left' AS name, 'right' AS name");
    await page.locator('#view input.term-input').press('Enter');
    const cells = page.locator('#sql-result-container tbody td');
    await expect(cells).toHaveText(['left', 'right']);
    await expect(page.locator('#sql-result-container thead th')).toHaveText(['name', 'name']);
  });

  test('a failed "load more" keeps the rows and says so', async ({ page }) => {
    await open(page, 'endpoints');
    const rows = page.locator('#view tbody tr');
    await expect(rows.first()).toBeVisible();
    const before = await rows.count();
    await breaks(page, 'endpoints');
    await page.getByRole('button', { name: /load|more/i }).first().click();
    await expect(page.locator('#view')).toContainText('could not be loaded');
    expect(await rows.count()).toBe(before);
  });
});

test.describe('PR Blast Radius', () => {
  test('a range that was not analysed shows no zeros', async ({ page }) => {
    await open(page, 'impact?base=HEAD~99&head=HEAD');
    const cards = page.locator('.metric-cards');
    await expect(cards).toContainText('—');
    await expect(cards.locator('.metric-value, .val-ink').filter({ hasText: /^0$/ })).toHaveCount(0);
    await expect(page.locator('#view')).toContainText('This range was not analysed');
  });
});

test.describe('the hub', () => {
  test('a hub that forgot this session asks for a new link and keeps the address', async ({ page }) => {
    const lost = { status: 401, contentType: 'application/json', body: JSON.stringify({ error: 'open the portal from its link', code: 'hub_login', fix: 'graphlume ui --open' }) };
    // The hub says what it is to anyone, and answers nothing else.
    await page.route('**/api/**', (r) => (new URL(r.request().url()).pathname === '/api/v1/hub' ? r.continue() : r.fulfill(lost)));
    await page.goto(`${process.env.PORTAL_URL}#/s/writeJSON?tab=calls`);
    await expect(page.locator('#view')).toContainText('The hub does not know this page any more');
    await expect(page.locator('#view')).toContainText('graphlume ui --open');
    await expect(page.locator('body')).not.toContainText('not a registered project');
    expect(page.url()).toContain('#/s/writeJSON?tab=calls');
    await page.unroute('**/api/**');
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.locator('#view')).toContainText('writeJSON');
    await expect(page.locator('#view')).not.toContainText('does not know this page');
  });
});

test.describe('Savings', () => {
  const line = (events: number, saved = 0) => ({ events, raw_bytes: saved * 4, compressed_bytes: 0, tokens_saved: saved, basis: 'measured' });
  const local = (back: number) => { const d = new Date(); d.setDate(d.getDate() - back); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`; };
  const report = {
    days: 1, since: '', wrapped_commands: line(3, 10664), read_guard: line(0), grep_guard: line(0), kept_output_read_back: line(0),
    repeated_output: line(2), symbol_reads: line(0), hook_decisions: 3, passed_through: 0, total_raw_bytes: 42656, total_compressed_bytes: 0,
    total_tokens_saved: 10664, today_tokens_saved: 4130, by_day: [{ date: local(1), events: 1, tokens_saved: 6534 }, { date: local(0), events: 2, tokens_saved: 4130 }],
    mcp: { calls: 0, result_bytes: 0 }, token_basis: 'bytes / 4', recent: [], gaps: [], as_of: '', hook_registered: true, indexed: true,
  };

  test('the bars add up to the total, and no more calls are shortened than were made', async ({ page }) => {
    await page.route('**/api/v1/savings?*', (r) => r.fulfill({ json: report }));
    await open(page, 'savings');
    const view = page.locator('#view');
    await expect(view).toContainText('10,664');
    // The last 24 hours touch two calendar days, so both are drawn.
    const titles = await view.locator('.savings-bar').evaluateAll((els) => els.map((e) => e.getAttribute('title') || e.textContent || ''));
    expect(titles.join(' ')).toMatch(/6,534/);
    expect(titles.join(' ')).toMatch(/4,130/);
    await expect(view).toContainText('3 of 3');
    await expect(view).not.toContainText('5 of 3');
  });
});

test.describe('the map', () => {
  test('a list cut at 200 says of how many', async ({ page }) => {
    await open(page, 'map?v=pipeline&at=services/bulk/');
    await expect(page.locator('#view')).toContainText(/2[0-9]{2} routes under services\/bulk\//, { timeout: 60_000 });
    await expect(page.locator('#view')).not.toContainText(/\b200 routes under/);
  });
});
