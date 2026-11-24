// Settings (#/settings/<tab>): indexing, notifications, connections. Languages and tools are real tool answers; every other
// setting this server cannot read or change says "Not available" and what turns it on.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool } from '../audits/read-verify';
import { captureView, clickByRole, expectFocusOnHeading, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

async function open(page: Page, hash = '/settings/indexing') {
  await page.goto('/#' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}

/** Rows of a markdown table in a graph answer. */
const rowsOf = (text: string) => {
  const lines = text.split('\n').filter((l) => l.startsWith('|'));
  const cols = lines[0].split('|').slice(1, -1).map((c) => c.trim());
  return lines.slice(2).map((l) => Object.fromEntries(l.split('|').slice(1, -1).map((c, i) => [cols[i], c.trim()])));
};

test.describe('Settings: tabs and links', () => {
  test('Indexing is the default tab; the tab list has the three sections and a link to Admin', async ({ page }) => {
    await open(page, '/settings');
    await expect(page.getByRole('heading', { level: 1, name: 'Settings and admin' })).toBeVisible();
    const tabs = page.getByRole('tablist', { name: 'Settings sections' });
    await expect(tabs.getByRole('tab', { name: 'Indexing' })).toHaveAttribute('aria-selected', 'true');
    await expect(tabs.getByRole('tab')).toHaveCount(3);
    await expect(page.getByRole('link', { name: 'Access and audit Admin' })).toHaveAttribute('href', '#/admin');
    await expect(page.getByRole('tabpanel')).toBeVisible();
  });

  test('each tab shows its own cards, the URL keeps the tab, and Back and Forward return exactly', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'tab', 'Notifications');
    await waitForSettled(page);
    expect(page.url()).toContain('#/settings/notifications');
    await expectFocusOnHeading(page);
    await expect(page.getByRole('region', { name: 'What to be told about' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Where to send it' })).toBeVisible();
    const mid = await captureView(page);
    await clickByRole(page, 'tab', 'Connections');
    await waitForSettled(page);
    expect(page.url()).toContain('#/settings/connections');
    await expect(page.getByRole('region', { name: 'Pull requests' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Editors and agents' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Single sign-on and teams' })).toBeVisible();
    await clickByRole(page, 'tab', 'Indexing');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Languages and tools' })).toBeVisible();
    const after = await captureView(page);
    expect(after.hash).toBe('#/settings/indexing');
    await page.goBack();
    await waitForSettled(page);
    expect((await captureView(page)).hash).toBe('#/settings/connections');
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(mid);
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(before);
  });

  test('a direct address opens the right tab and an unknown tab falls back to Indexing', async ({ page }) => {
    await open(page, '/settings/connections');
    await expect(page.getByRole('tab', { name: 'Connections' })).toHaveAttribute('aria-selected', 'true');
    await open(page, '/settings/nonsense');
    await expect(page.getByRole('tab', { name: 'Indexing' })).toHaveAttribute('aria-selected', 'true');
    expect(page.url()).toContain('#/settings/indexing');
  });

  test('arrow keys move between the tabs', async ({ page }) => {
    await open(page);
    await page.getByRole('tab', { name: 'Indexing' }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('tab', { name: 'Notifications' })).toBeFocused();
    await page.keyboard.press('End');
    await expect(page.getByRole('tab', { name: 'Connections' })).toBeFocused();
    await page.keyboard.press('Home');
    await expect(page.getByRole('tab', { name: 'Indexing' })).toBeFocused();
  });

  test('Access and audit opens the admin screen', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'link', 'Access and audit Admin');
    expect(page.url()).toContain('#/admin');
  });

  test('Run setup again opens the first step', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'link', 'Run setup again');
    await waitForSettled(page);
    expect(page.url()).toContain('#/setup/languages');
  });

  test('Manage opens agent activity', async ({ page }) => {
    await open(page, '/settings/connections');
    await clickByRole(page, 'link', 'Manage');
    expect(page.url()).toContain('#/agents');
  });
});

test.describe('Settings: content equals the tools', () => {
  test('languages and tools: one row per language the index holds code of, with the tool and the proof the tools report', async ({ page }) => {
    await open(page);
    const stats = rowsOf((await callTool(page, 'graph', { query: 'SELECT language, files, definitions, relationships FROM run_language_stats WHERE files > 0 ORDER BY files DESC' })).text || '');
    // the oracle of what a compiler read: the coverage tool's per-language table (G1-01)
    const cov = ((await callTool(page, 'coverage')).answer as { languages?: { language: string; tier: string; compiler_tool?: string }[] }).languages || [];
    const tierOf = (lang: string) => (cov.find((c) => c.language === lang) || { tier: 'parsed' }).tier;
    const toolOf = (lang: string) => { const c = cov.find((x) => x.language === lang); return c && c.compiler_tool ? (c.compiler_tool.startsWith('go/types') ? 'Go type checker (built in)' : c.compiler_tool) : ''; };
    const langs = stats.filter((s) => Number(s.definitions) > 0 || Number(s.relationships) > 0 || tierOf(s.language) !== 'parsed');
    const table = page.getByRole('table', { name: 'Languages and tools' });
    await expect(table.locator('tbody tr')).toHaveCount(langs.length);
    for (const l of langs) {
      const display = { go: 'Go', sql: 'SQL', typescript: 'TypeScript' }[l.language as string] ?? l.language;
      const row = table.locator('tbody tr').filter({ has: page.getByText(new RegExp(`^${display}$`, 'i')) });
      await expect(row).toHaveCount(1);
      const tier = tierOf(l.language);
      if (tier === 'compiler') {
        await expect(row.getByText('Ready')).toBeVisible();
        await expect(row.getByText(new RegExp(`^${toolOf(l.language).replace(/[()]/g, '\\$&')} · every file$`))).toBeVisible();
        await expect(row.locator('.cf')).toContainText('Exact');
      } else if (tier === 'partial') {
        await expect(row.getByText('Partly checked')).toBeVisible();
        await expect(row.locator('.cf')).toHaveCount(0);
      } else {
        await expect(row.getByText('Parsed only')).toBeVisible();
        await expect(row.getByText('Read from the code (no compiler tool ran)')).toBeVisible();
        await expect(row.locator('.cf')).toHaveCount(0);
      }
    }
  });

  // G1-17: a row never does nothing: it opens that language in setup step 2.
  test('a language row opens its language in setup step 2, by click and by keyboard', async ({ page }) => {
    await open(page);
    const table = page.getByRole('table', { name: 'Languages and tools' });
    const first = table.locator('tbody tr').first();
    const name = (await first.locator('td').first().innerText()).trim();
    await first.locator('td').nth(1).click();
    await waitForSettled(page);
    expect(page.url()).toMatch(/#\/setup\/tools\?lang=/);
    await expect(page.getByRole('region', { name, exact: true })).toHaveAttribute('aria-current', 'true');
    await page.goBack();
    await waitForSettled(page);
    await table.getByRole('link', { name: new RegExp(`^${name}: set up its compiler tool$`) }).press('Enter');
    await waitForSettled(page);
    expect(page.url()).toMatch(/#\/setup\/tools\?lang=/);
  });

  test('Not available: the settings the server cannot read say so, with what turns them on', async ({ page }) => {
    await open(page);
    for (const name of ['Update as files change', 'Update after every git pull or checkout', 'Pull the index CI built', 'Patterns to skip']) {
      const row = page.locator('a.row-i, div.row-i').filter({ hasText: name });
      await expect(row.getByText('Not available')).toBeVisible();
      await expect(row.getByText(/^Turns on when/)).toBeVisible();
    }
    // nothing here writes: no switch, no Add a pattern, no Remove
    await expect(page.getByRole('switch')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add a pattern' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Remove' })).toHaveCount(0);
    await clickByRole(page, 'tab', 'Notifications');
    await expect(page.getByText('Not available')).toHaveCount(8);
    await expect(page.getByRole('switch')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Connect' })).toHaveCount(0);
  });
});

test.describe('Settings: states', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/(graph|coverage)/, status: 500 }] } });

  test('Not available: with no graph or coverage tool the table says so', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = body.tools.filter((t: string) => t !== 'graph' && t !== 'coverage');
      await route.fulfill({ response: res, json: body });
    });
    await open(page);
    const c = page.getByRole('region', { name: 'Languages and tools' });
    await expect(c.getByText('Not available on this server')).toBeVisible();
    await expect(c.getByText('Turns on when the server registers the graph or coverage tool.')).toBeVisible();
  });

  test('Error: a failing tool says what failed and Retry works', async ({ page }) => {
    let failing = true;
    await page.route(/\/api\/v1\/tools\/(graph|coverage)$/, (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await open(page);
    const c = page.getByRole('region', { name: 'Languages and tools' });
    await expect(c.getByRole('alert')).toBeVisible();
    await expect(c.getByText('Details')).toBeVisible();
    failing = false;
    await c.getByRole('button', { name: 'Retry' }).click();
    await expect(c.getByRole('table', { name: 'Languages and tools' })).toBeVisible();
  });

  test('Loading: a skeleton shows while the languages are read', async ({ page }) => {
    await page.route('**/api/v1/tools/graph', async (route) => { await new Promise((r) => setTimeout(r, 700)); await route.continue(); });
    await page.goto('/#/settings/indexing');
    await expect(page.getByRole('region', { name: 'Languages and tools' }).getByRole('status')).toBeVisible();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.getByRole('table', { name: 'Languages and tools' })).toBeVisible();
  });

  test('Empty: an index with no code definitions says why and offers the setup', async ({ page }) => {
    await page.route('**/api/v1/tools/graph', (route) => route.fulfill({ json: { tool: 'graph', text: 'Query returned 0 row(s).', result: {} } }));
    await page.route('**/api/v1/tools/coverage', (route) => route.fulfill({ json: { tool: 'coverage', text: 'nothing', result: { items: [] } } }));
    await open(page);
    const c = page.getByRole('region', { name: 'Languages and tools' });
    await expect(c.getByRole('heading', { name: 'No languages found yet' })).toBeVisible();
    await expect(c.getByRole('link', { name: 'Set up this project' })).toBeVisible();
  });
});

test.describe('Settings: keyboard and layout', () => {
  test('tab order: the tabs, Admin, then the first link of the screen; focus is visible', async ({ page }) => {
    await open(page);
    await expectFocusOnHeading(page, 'Settings and admin');
    const seen: string[] = [];
    for (let i = 0; i < 3; i++) {
      await page.keyboard.press('Tab');
      const d = await page.evaluate(() => { const a = document.activeElement as HTMLElement; return { n: (a.innerText || '').replace(/\s+/g, ' ').trim(), ring: getComputedStyle(a).outlineStyle }; });
      expect(d.ring, `focus ring on ${d.n}`).not.toBe('none');
      seen.push(d.n);
    }
    expect(seen).toEqual(['Indexing', 'Access and audit Admin', 'Run setup again']);
  });

  for (const tab of ['indexing', 'notifications', 'connections']) {
    test(`the ${tab} tab passes the spacing audit at 1440x960`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await open(page, '/settings/' + tab);
      const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});
