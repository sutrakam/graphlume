// Health: every figure equals the answer of the tool it comes from; the query box only reads; states and keyboard.
import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { byRoleName, clickByRole, captureView, expectFocusOnHeading, findControl, waitForSettled } from '../helpers';

async function tool(page: Page, name: string, args: object = {}): Promise<any> {
  const r = await page.request.post('/api/v1/tools/' + name, { data: args });
  expect(r.status(), `tool ${name}`).toBe(200);
  return r.json();
}

/** Serve the capabilities without some tools: the screen must show Not available, not an error. */
async function withoutTools(page: Page, ...names: string[]): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const j = await res.json();
    j.tools = (j.tools as string[]).filter((t) => !names.includes(t));
    await route.fulfill({ response: res, json: j });
  });
}

const kpi = (page: Page, label: string) => page.locator('.kpi').filter({ hasText: new RegExp('^' + label, 'i') });

test.describe('Health', () => {
  test('shows its heading, takes focus on it and has one h1', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Health');
    await expectFocusOnHeading(page, 'Health');
    await expect(page.getByText('Is the index trustworthy, where is the code risky, and what is no longer used.')).toBeVisible();
  });

  test('trust checks equal what coverage and blindspots say', async ({ page }) => {
    const cov = await tool(page, 'coverage');
    const blind = await tool(page, 'blindspots');
    await page.goto('/#/health');
    await waitForSettled(page);
    const m = /resolved (\d+) of (\d+) references.*?\((\d+(?:\.\d+)?)%\)/.exec(cov.result.summary)!;
    const card = page.getByRole('region', { name: 'Can you trust the index' });
    await expect(card.getByText(`${m[1]} of ${m[2]} (${m[3]}%)`)).toBeVisible();
    const prov = cov.result.provenance;
    await expect(card.getByText(prov.head_matches_build ? 'Index matches the commit checked out' : 'Index is behind the commit checked out')).toBeVisible();
    await expect(card.getByText('Built at ' + String(prov.built_at_sha).slice(0, 7))).toBeVisible();
    const unparsed = (blind.result.items as any[]).filter((i) => i.kind === 'unparsed_file').length
      + ((blind.result.omitted?.by_kind ?? []) as any[]).filter((o) => o.kind === 'unparsed_file').reduce((n, o) => n + o.count, 0);
    await expect(card.getByText(unparsed === 0 ? 'No files failed to parse' : /failed to parse/)).toBeVisible();
    // The checks that need a doctor tool are said to be missing, not faked.
    await expect(card.getByText(/not shown: the server has no doctor tool yet/)).toBeVisible();
    // The Index card agrees with the rows: every row passes -> Trustworthy, "n of n".
    const dots = card.locator('.dot');
    const passing = await card.locator('.dot.ok').count();
    await expect(kpi(page, 'Index')).toContainText(`${passing} of ${await dots.count()} checks pass`);
  });

  test('KPI figures equal the tools: blind spots, possibly unused, hot files', async ({ page }) => {
    const blind = await tool(page, 'blindspots');
    const dead = await tool(page, 'deadcode', { min_certainty: 'possible', limit: 10 });
    const hot = await tool(page, 'hotspots', { limit: 10 });
    await page.goto('/#/health');
    await waitForSettled(page);
    const total = (blind.result.items as any[]).length + ((blind.result.omitted?.by_kind ?? []) as any[]).reduce((n, o) => n + o.count, 0);
    await expect(kpi(page, 'Blind spots')).toContainText(String(total));
    const deadTotal = Number(/^(\d+) definition/.exec(dead.result.summary)![1]);
    await expect(kpi(page, 'Possibly unused')).toContainText(String(deadTotal));
    await expect(kpi(page, 'Hot files')).toContainText(String((hot.result.items as any[]).filter((i) => i.kind === 'file').length));
  });

  test('hot files: rows, order and commit counts equal the hotspots tool', async ({ page }) => {
    const hot = await tool(page, 'hotspots', { limit: 10 });
    const files = (hot.result.items as any[]).filter((i) => i.kind === 'file');
    test.skip(files.length === 0, 'the project has no git history to rank');
    await page.goto('/#/health');
    await waitForSettled(page);
    const rows = page.getByRole('table', { name: 'Hot files' }).locator('tbody tr');
    await expect(rows).toHaveCount(files.length);
    for (let i = 0; i < files.length; i += 1) {
      const row = rows.nth(i);
      const link = row.getByRole('link', { name: files[i].path, exact: true });
      await expect(link).toHaveAttribute('href', '#/graph?focus=' + files[i].path.replace(/%/g, '%25').replace(/ /g, '%20'));
      await expect(link).toHaveText(files[i].path);
      // every co-changed file the tool lists is a link in the row (none dropped)
      const partners = (hot.result.items as any[]).slice((hot.result.items as any[]).indexOf(files[i]) + 1);
      const next = partners.findIndex((x) => x.kind === 'file');
      const withRows = (next < 0 ? partners : partners.slice(0, next)).filter((x) => x.kind === 'changes_with');
      await expect(row.getByRole('link')).toHaveCount(1 + withRows.length);
      await expect(row.locator('td').nth(1)).toHaveText(/(\d+) commit/.exec(files[i].why)![1]);
    }
  });

  test('every hot-file link opens the graph on that file; Back and Forward are exact', async ({ page }) => {
    const hot = await tool(page, 'hotspots', { limit: 10 });
    const files = (hot.result.items as any[]).filter((i) => i.kind === 'file');
    test.skip(files.length === 0, 'the project has no git history to rank');
    for (const f of files.slice(0, 4)) {
      await page.goto('/#/health');
      await waitForSettled(page);
      const before = await captureView(page);
      await clickByRole(page, 'link', f.path);
      await waitForSettled(page);
      const hash = await page.evaluate(() => window.location.hash);
      expect(hash).toBe('#/graph?focus=' + f.path);
      // Back restores Health exactly; Forward returns to the same graph address.
      await page.goBack();
      await waitForSettled(page);
      expect(await captureView(page)).toEqual(before);
      await page.goForward();
      await waitForSettled(page);
      expect(await page.evaluate(() => window.location.hash)).toBe(hash);
    }
  });

  test('blind spots: one row per kind with the tool\'s count; a row opens its findings', async ({ page }) => {
    const blind = await tool(page, 'blindspots');
    const items = blind.result.items as any[];
    const kinds = new Map<string, number>();
    for (const i of items) kinds.set(i.kind, (kinds.get(i.kind) ?? 0) + 1);
    for (const o of blind.result.omitted?.by_kind ?? []) kinds.set(o.kind, (kinds.get(o.kind) ?? 0) + o.count);
    await page.goto('/#/health');
    await waitForSettled(page);
    const card = page.getByRole('region', { name: 'Blind spots' });
    await expect(card.getByRole('button')).toHaveCount(kinds.size);
    const first = card.getByRole('button').first();
    await expect(first).toHaveAttribute('aria-expanded', 'false');
    await first.click();
    await expect(first).toHaveAttribute('aria-expanded', 'true');
    await expect(card.getByRole('link').first()).toBeVisible();
    await first.press('Enter');
    await expect(first).toHaveAttribute('aria-expanded', 'false');
    await expect(card.getByRole('link')).toHaveCount(0);
  });

  test('possibly unused: rows equal the deadcode tool, and say Showing n of N', async ({ page }) => {
    const dead = await tool(page, 'deadcode', { min_certainty: 'possible', limit: 10 });
    const items = dead.result.items as any[];
    await page.goto('/#/health');
    await waitForSettled(page);
    const total = Number(/^(\d+) definition/.exec(dead.result.summary)![1]);
    const card = page.getByRole('region', { name: 'Possibly unused code' });
    if (items.length === 0) { await expect(card).toContainText('has a caller'); return; }
    await expect(card).toContainText(`Showing ${items.length} of ${total}`);
    const rows = card.getByRole('table', { name: 'Possibly unused code' }).locator('tbody tr');
    await expect(rows).toHaveCount(items.length);
    for (let i = 0; i < items.length; i += 1) {
      await expect(rows.nth(i).getByRole('link').first()).toHaveText(items[i].name);
      await expect(rows.nth(i)).toContainText(items[i].path + ':' + items[i].line);
    }
    await clickByRole(page, 'link', items[0].name);
    await expect(page).toHaveURL(new RegExp('#/symbol/' + encodeURIComponent(items[0].name)));
  });

  test('"Run checks again" stays on Health and asks the tools again', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    let calls = 0;
    page.on('request', (r) => { if (/\/tools\/(coverage|blindspots|hotspots|deadcode)$/.test(r.url())) calls += 1; });
    await clickByRole(page, 'link', 'Run checks again');
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/health$/);
    expect(calls).toBe(4);
    await expect(kpi(page, 'Index')).toContainText('checks pass');
  });

  test('query box: Run executes the shown SELECT and the rows equal the graph tool', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    const box = page.getByRole('textbox', { name: 'SQL query, read only' });
    const sql = await box.inputValue();
    expect(sql).toMatch(/^SELECT /);
    await expect(page.getByRole('region', { name: 'Ask the index directly' })).toContainText('Read-only');
    await expect(page.getByText('Only SELECT and WITH run here.')).toBeVisible();
    const sent: string[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/graph')) sent.push(r.postData() ?? ''); });
    await clickByRole(page, 'button', 'Run');
    const table = page.getByRole('table', { name: 'Query result' });
    await expect(table).toBeVisible();
    const truth = await tool(page, 'graph', { query: sql, limit: 50 });
    const lines = (truth.text as string).split('\n').filter((l) => l.startsWith('|') && !/^\|[-| ]+\|$/.test(l));
    const expected = lines.slice(1).map((l) => l.replace(/^\| /, '').replace(/ \|$/, '').split(' | '));
    expect(expected.length).toBeGreaterThan(0);
    await expect(table.locator('tbody tr')).toHaveCount(expected.length);
    for (let i = 0; i < expected.length; i += 1) {
      for (let j = 0; j < expected[i].length; j += 1) await expect(table.locator('tbody tr').nth(i).locator('td').nth(j)).toHaveText(expected[i][j]);
    }
    await expect(page.getByRole('status').filter({ hasText: /\d+ rows? · \d+ ms/ })).toContainText(`${expected.length} row`);
    expect(sent).toHaveLength(1);
    expect(JSON.parse(sent[0]).query).toBe(sql);
  });

  test('query box never sends anything that is not a SELECT or WITH, and explains why', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    const box = page.getByRole('textbox', { name: 'SQL query, read only' });
    let sent = 0;
    page.on('request', (r) => { if (r.url().endsWith('/tools/graph')) sent += 1; });
    for (const bad of ['DELETE FROM symbols', 'drop table symbols', 'UPDATE symbols SET name = 1', 'PRAGMA writable_schema = 1', '-- hi\nINSERT INTO files VALUES (1)']) {
      await box.fill(bad);
      await clickByRole(page, 'button', 'Run');
      await expect(page.getByRole('alert')).toContainText('This box only reads.');
    }
    await box.fill('   ');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('alert')).toContainText('Nothing to run.');
    // a typo is not called a write
    await box.fill('SELEC name FROM symbols');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('alert')).toContainText('Did you mean SELECT?');
    await expect(page.getByRole('alert')).not.toContainText('only reads');
    expect(sent).toBe(0);
  });

  test('query box: errors from the tool are explained in plain words', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    const box = page.getByRole('textbox', { name: 'SQL query, read only' });
    await box.fill('SELECT nope FROM symbols');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('alert')).toContainText('There is no column called nope.');
    await expect(page.getByRole('status').filter({ hasText: 'Not run' })).toBeVisible();
    await box.fill('SELECT name FROM nowhere');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('alert')).toContainText('There is no table called nowhere.');
    await box.fill('SELECT 1; SELECT 2');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('alert')).toContainText('One statement at a time.');
    await box.fill('SELECT name FROM symbols WHERE name = \'zzzz-none\'');
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByText('No rows matched.')).toBeVisible();
  });

  test('keyboard: the query runs with Ctrl+Enter and the Run button with Enter or Space', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    const box = page.getByRole('textbox', { name: 'SQL query, read only' });
    await box.focus();
    await page.keyboard.press('Control+Enter');
    await expect(page.getByRole('table', { name: 'Query result' })).toBeVisible();
    await box.fill('SELECT name FROM symbols LIMIT 1');
    const run = await findControl(page, 'button', 'Run');
    await run.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('status').filter({ hasText: '1 row ·' })).toBeVisible();
    await box.fill('SELECT name FROM symbols LIMIT 2');
    await run.focus();
    await page.keyboard.press('Space');
    await expect(page.getByRole('status').filter({ hasText: '2 rows ·' })).toBeVisible();
    // Tab order reaches the head link first, then the page content in reading order.
    await page.goto('/#/health');
    await waitForSettled(page);
    await page.locator('#main').focus();
    await page.keyboard.press('Tab');
    await expect(byRoleName(page, 'link', 'Run checks again')).toBeFocused();
  });

  test('a tool that fails shows an error with Retry; Retry brings the data back', async ({ page, diagOptions }) => {
    void diagOptions;
    let fail = true;
    await page.route('**/api/v1/tools/hotspots', (route) => (fail ? route.fulfill({ status: 500, json: { error: { code: 'boom', message: 'boom' } } }) : route.continue()));
    await page.goto('/#/health');
    await waitForSettled(page);
    const card = page.getByRole('region', { name: 'Hot files' });
    await expect(card.getByRole('alert')).toContainText('The server could not answer');
    await expect(kpi(page, 'Hot files')).toContainText('Could not be read');
    fail = false;
    await card.getByRole('button', { name: 'Retry' }).click();
    await expect(card.getByRole('alert')).toHaveCount(0);
  });
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/hotspots/, status: 500 }] } });

  test('tools the server does not register show Not available, one line each, no error', async ({ page }) => {
    await withoutTools(page, 'hotspots', 'deadcode', 'graph');
    await page.goto('/#/health');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Hot files' })).toContainText('Not available on this server');
    await expect(page.getByRole('region', { name: 'Hot files' })).toContainText('Turns on when the server registers the hotspots tool');
    await expect(page.getByRole('region', { name: 'Possibly unused code' })).toContainText('Turns on when the server registers the deadcode tool');
    await expect(page.getByRole('alert')).toHaveCount(0);
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('region', { name: 'Ask the index directly' })).toContainText('Turns on when the server registers the graph tool');
    // The panels that still have their tools keep working.
    await expect(page.getByRole('region', { name: 'Can you trust the index' })).toContainText('Index matches the commit checked out');
  });

  test('a tool that answers with its own error flag is an error with Retry, never an empty list', async ({ page }) => {
    await page.route('**/api/v1/tools/hotspots', (r) => r.fulfill({ json: { tool: 'hotspots', text: 'timed out', is_error: true, result: { index_revision: 0, index_status: '', summary: '' } } }));
    await page.goto('/#/health');
    await waitForSettled(page);
    const card = page.getByRole('region', { name: 'Hot files' });
    await expect(card.getByRole('alert')).toContainText('The server could not answer');
    await expect(card).not.toContainText('No file in the recent history');
    await expect(kpi(page, 'Hot files')).toContainText('Could not be read');
    await expect(card.getByRole('button', { name: 'Retry' })).toBeVisible();
  });

  test('empty answers say why in one sentence', async ({ page }) => {
    const empty = (tool: string, result: object) => page.route('**/api/v1/tools/' + tool, (r) => r.fulfill({ json: { tool, text: '', is_error: false, result } }));
    await empty('hotspots', { items: [], summary: '0 file(s) ranked' });
    await empty('deadcode', { items: [], summary: '0 definition(s) have no caller in the index: 0 likely unused, 0 possibly. Showing 0.' });
    await empty('blindspots', { items: [], summary: 'No blindspots' });
    await page.goto('/#/health');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Hot files' })).toContainText('No file in the recent history has changed enough to rank.');
    await expect(page.getByRole('region', { name: 'Possibly unused code' })).toContainText('Every definition the index tracks has a caller');
    await expect(page.getByRole('region', { name: 'Blind spots' })).toContainText('The index reports no blind spots.');
    await expect(kpi(page, 'Blind spots')).toContainText('0');
    await expect(kpi(page, 'Possibly unused')).toContainText('0');
  });

  test('loading: a slow tool shows a skeleton, then the data', async ({ page }) => {
    await page.route('**/api/v1/tools/hotspots', async (route) => { await new Promise((r) => setTimeout(r, 900)); await route.continue(); });
    await page.goto('/#/health');
    await expect(page.getByRole('region', { name: 'Hot files' }).getByRole('status')).toContainText('Loading');
    await waitForSettled(page);
    await expect(page.getByRole('table', { name: 'Hot files' })).toBeVisible();
  });

  test('spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto('/#/health');
    await waitForSettled(page);
    await clickByRole(page, 'button', 'Run');
    await expect(page.getByRole('table', { name: 'Query result' })).toBeVisible();
    // The shared audit flags every visually hidden (.sr-only) element as clipped text; those are not defects.
    const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });

  test('no horizontal page scroll at 1280', async ({ page }) => {
    await page.goto('/#/health');
    await waitForSettled(page);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(over).toBeLessThanOrEqual(0);
  });
});
