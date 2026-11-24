// Search and commands (the ⌘K overlay): results come from tools, filters work, keys do what the footer says.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool } from '../audits/read-verify';
import { waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

const dialog = (page: Page) => page.getByRole('dialog', { name: 'Search and commands' });
const options = (page: Page) => dialog(page).getByRole('option');

async function openPalette(page: Page, query?: string, key = 'Control+k') {
  await page.goto('/#/');
  await waitForSettled(page, { timeout: 30_000 });
  await page.keyboard.press(key);
  await expect(dialog(page)).toBeVisible();
  if (query) {
    await page.keyboard.type(query, { delay: 15 });
    await expect(dialog(page).getByRole('option').first()).toBeVisible();
    await page.waitForTimeout(250);
  }
}
const titles = async (page: Page) => (await options(page).locator('.pal-t').allInnerTexts()).map((s) => s.trim());
const group = (page: Page, name: string) => dialog(page).getByRole('group', { name, exact: true });

test.describe('Palette: opening and closing', () => {
  test('Ctrl+K and / open it, Esc closes it and focus goes back', async ({ page }) => {
    await page.goto('/#/');
    await waitForSettled(page, { timeout: 30_000 });
    const before = await page.evaluate(() => (document.activeElement as HTMLElement).tagName);
    await page.keyboard.press('Control+k');
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByRole('combobox')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toBeHidden();
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).tagName)).toBe(before);
    await page.keyboard.press('/');
    await expect(dialog(page)).toBeVisible();
  });

  test('with nothing typed it offers the pages and commands', async ({ page }) => {
    await openPalette(page);
    await expect(group(page, 'Commands')).toBeVisible();
    await expect(options(page).filter({ hasText: 'Go to Graph' })).toHaveCount(1);
    await expect(options(page).filter({ hasText: 'Help and accessibility' })).toHaveCount(1);
    // writes are off: nothing re-indexes
    await expect(options(page).filter({ hasText: 'Re-index changed files' })).toHaveCount(0);
  });
});

test.describe('Palette: results equal the tools', () => {
  test('symbols: every definition the symbol tool lists for Capture is a result, with file and line', async ({ page }) => {
    await openPalette(page, 'capture');
    const sym = (await callTool(page, 'symbol', { name: 'Capture' })).answer as { items: { path: string; line: number; fqn: string }[] };
    const shown = await group(page, 'Symbols').getByRole('option').allInnerTexts();
    for (const d of sym.items) {
      const display = d.fqn.slice(d.fqn.indexOf(':') + 1);
      const row = shown.find((t) => t.includes(display) && t.includes(`${d.path}:${d.line}`));
      expect(row, `${display} at ${d.path}:${d.line} is listed`).toBeTruthy();
    }
    // a partial name finds longer names too
    expect((await titles(page)).some((t) => t === 'CaptureHandler')).toBe(true);
  });

  test('routes: the routes that mention the query, each with its handler', async ({ page }) => {
    await openPalette(page, 'capture');
    const eps = (await callTool(page, 'endpoints')).answer as { items: { name: string; why: string }[] };
    const want = eps.items.filter((e) => e.name.toLowerCase().includes('capture'));
    const got = group(page, 'Routes').getByRole('option');
    await expect(got).toHaveCount(want.length);
    for (const e of want) {
      const handler = /handler: ([^\s(]+)/.exec(e.why)?.[1];
      await expect(got.filter({ hasText: e.name })).toContainText(handler ? `Answered by ${handler}` : 'No handler recorded');
    }
  });

  test('commands for what was typed: a change plan and a context pack', async ({ page }) => {
    await openPalette(page, 'capture');
    await expect(options(page).filter({ hasText: 'Plan a change to Capture' })).toHaveCount(1);
    await expect(options(page).filter({ hasText: 'Build a context pack for “capture”' })).toHaveCount(1);
  });

  test('the preview of a symbol: callers and tests equal the tools, strongest evidence has a grade word', async ({ page }) => {
    await openPalette(page, 'PaymentService.Capture');
    const first = options(page).first();
    await expect(first).toHaveAttribute('aria-selected', 'true');
    const label = (await first.locator('.pal-t').innerText()).trim();
    expect(label).toBe('PaymentService.Capture');
    const [path, line] = (await first.locator('.pal-s').innerText()).trim().split(':');
    const args = { name: 'Capture', path, line: Number(line) };
    const callers = (await callTool(page, 'callers', { ...args, limit: 5 })).answer as { page: { total: number }; items: { confidence: string }[] };
    const tests = (await callTool(page, 'tests', { symbol: 'Capture', path, line: Number(line), limit: 1 })).answer as { page: { total: number } };
    const prev = dialog(page).getByLabel('Preview');
    await expect(prev.getByText('Callers', { exact: true })).toBeVisible();
    await expect(prev.locator('.stat').filter({ hasText: 'Callers' }).locator('.med')).toHaveText(String(callers.page.total));
    await expect(prev.locator('.stat').filter({ hasText: 'Tests' }).locator('.med')).toHaveText(String(tests.page.total));
    await expect(prev.getByText('Strongest evidence')).toBeVisible();
    await expect(prev.locator('.cf').first()).toHaveText(/Exact|High|Medium|Low/);
    await expect(prev.getByText('Open full page')).toBeVisible();
    await expect(prev.getByText('See what a change affects')).toBeVisible();
  });

  test('nothing matched: says so and what to try', async ({ page }) => {
    await page.goto('/#/');
    await waitForSettled(page, { timeout: 30_000 });
    await page.keyboard.press('Control+k');
    await page.keyboard.type('zzzqqq', { delay: 15 });
    await expect(dialog(page).getByText('Nothing matched “zzzqqq”')).toBeVisible();
    await expect(dialog(page).getByText(/Try fewer letters/)).toBeVisible();
  });
});

test.describe('Palette: filters', () => {
  const chips = ['All', 'Symbols', 'Files', 'Routes', 'Tables', 'Commands', 'Text in code'];

  test('seven chips, one pressed at a time, and Tab cycles them', async ({ page }) => {
    await openPalette(page, 'capture');
    for (const c of chips) await expect(dialog(page).getByRole('button', { name: c, exact: true })).toBeVisible();
    for (const c of chips) {
      await dialog(page).getByRole('button', { name: c, exact: true }).click();
      await expect(dialog(page).getByRole('button', { name: c, exact: true })).toHaveAttribute('aria-pressed', 'true');
      await expect(dialog(page).locator('button[aria-pressed="true"]')).toHaveCount(1);
    }
    await dialog(page).getByRole('button', { name: 'All', exact: true }).click();
    await page.keyboard.press('Tab');
    await expect(dialog(page).getByRole('button', { name: 'Symbols', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await page.keyboard.press('Shift+Tab');
    await expect(dialog(page).getByRole('button', { name: 'All', exact: true })).toHaveAttribute('aria-pressed', 'true');
  });

  test('Symbols shows only symbols, Routes only routes, Files only files', async ({ page }) => {
    await openPalette(page, 'capture');
    await dialog(page).getByRole('button', { name: 'Symbols', exact: true }).click();
    await expect(dialog(page).getByLabel('Results').getByRole('group')).toHaveCount(1);
    await expect(group(page, 'Symbols')).toBeVisible();
    await dialog(page).getByRole('button', { name: 'Routes', exact: true }).click();
    await expect(group(page, 'Routes')).toBeVisible();
    await expect(dialog(page).getByLabel('Results').getByRole('group')).toHaveCount(1);
    await dialog(page).getByRole('button', { name: 'Files', exact: true }).click();
    await expect(group(page, 'Files')).toBeVisible();
    const files = (await callTool(page, 'graph', { query: "SELECT path FROM files WHERE path LIKE '%capture%' LIMIT 12" })).text || '';
    for (const row of await group(page, 'Files').getByRole('option').locator('.pal-t').allInnerTexts()) expect(files).toContain(row.trim());
  });

  test('Tables lists the tables that match', async ({ page }) => {
    await openPalette(page);
    await dialog(page).getByRole('button', { name: 'Tables', exact: true }).click();
    await page.keyboard.type('ledger', { delay: 15 });
    await expect(group(page, 'Tables').getByRole('option')).toHaveCount(1);
    await expect(group(page, 'Tables').getByRole('option')).toContainText('ledger_entries');
  });

  test('Text in code lists the files the search tool finds', async ({ page }) => {
    await openPalette(page);
    await dialog(page).getByRole('button', { name: 'Text in code', exact: true }).click();
    await page.keyboard.type('PaymentService', { delay: 15 });
    await expect(group(page, 'Text in code')).toBeVisible();
    const s = (await callTool(page, 'search', { query: 'PaymentService', limit: 12 })).answer as { items: { path: string }[] };
    const shown = (await group(page, 'Text in code').getByRole('option').locator('.pal-t').allInnerTexts()).map((t) => t.trim());
    expect(shown).toEqual(s.items.map((i) => i.path));
  });

  test('/ on an empty input jumps to Commands', async ({ page }) => {
    await openPalette(page);
    await page.keyboard.type('/');
    await expect(dialog(page).getByRole('button', { name: 'Commands', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(dialog(page).getByRole('combobox')).toHaveValue('');
  });
});

test.describe('Palette: choosing', () => {
  test('Enter opens the symbol page, Ctrl+Enter the graph, Alt+Enter the impact', async ({ page }) => {
    await openPalette(page, 'PaymentService.Capture');
    await page.keyboard.press('Enter');
    await expect.poll(() => page.url()).toMatch(/#\/symbol\/PaymentService\.Capture\?.*path=services/);
    await expect(dialog(page)).toBeHidden();
    await openPalette(page, 'PaymentService.Capture');
    await page.keyboard.press('Control+Enter');
    await expect.poll(() => page.url()).toContain('#/graph?focus=PaymentService.Capture');
    await openPalette(page, 'PaymentService.Capture');
    await page.keyboard.press('Alt+Enter');
    await expect.poll(() => page.url()).toMatch(/#\/graph\?.*lens=impact/);
  });

  test('clicking a route opens the graph at its handler', async ({ page }) => {
    await openPalette(page, 'capture');
    await group(page, 'Routes').getByRole('option').first().click();
    await expect.poll(() => page.url()).toContain('#/graph?focus=Serve');
  });

  test('clicking the commands goes where they say', async ({ page }) => {
    await openPalette(page, 'capture');
    await options(page).filter({ hasText: 'Plan a change to Capture' }).click();
    await expect.poll(() => page.url()).toContain('#/refactor/rename?symbol=Capture');
    await openPalette(page, 'capture');
    await options(page).filter({ hasText: 'Build a context pack for “capture”' }).click();
    await expect.poll(() => page.url()).toContain('#/pack?task=capture');
  });

  test('a page command goes to the page and Back returns', async ({ page }) => {
    await openPalette(page);
    await options(page).filter({ hasText: 'Go to Graph' }).click();
    await expect.poll(() => page.url()).toContain('#/graph');
    await page.goBack();
    await expect.poll(() => page.url()).toMatch(/#\/$/);
  });

  test('arrow keys move the selection', async ({ page }) => {
    await openPalette(page, 'capture');
    await expect(options(page).nth(0)).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowDown');
    await expect(options(page).nth(1)).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowUp');
    await expect(options(page).nth(0)).toHaveAttribute('aria-selected', 'true');
  });
});

// G1-05: fast search; a stale list is never chosen with Enter.
test.describe('Palette: speed and stale results', () => {
  test('the symbol lookup is a range scan of the name index, not a scan of every name', async ({ page }) => {
    const asked: string[] = [];
    page.on('request', (r) => { if (/tools\/graph$/.test(r.url())) asked.push(String((r.postDataJSON() || {}).query || '')); });
    await openPalette(page, 'Capt');
    const sym = asked.filter((q) => /FROM symbols s/.test(q));
    expect(sym.length).toBeGreaterThan(0);
    expect(sym.some((q) => /name >= 'Capt' AND name < 'Capu'/.test(q))).toBe(true);
    expect(sym.every((q) => !/fqn LIKE '%/.test(q))).toBe(true);
  });

  test('Enter pressed while the list is still for older text waits and opens a result of what was typed', async ({ page }) => {
    // the answer for the final text is slow; Enter is pressed before it arrives
    await page.route('**/api/v1/tools/graph', async (route) => {
      const q = String((route.request().postDataJSON() || {}).query || '');
      if (/'Capture'/.test(q)) await new Promise((r) => setTimeout(r, 900));
      await route.continue();
    });
    await page.goto('/#/help');
    await waitForSettled(page, { timeout: 30_000 });
    await page.keyboard.press('Control+k');
    await expect(dialog(page)).toBeVisible();
    await page.keyboard.type('Capture', { delay: 15 });
    await page.waitForTimeout(150);
    await expect(dialog(page).getByRole('listbox')).toHaveAttribute('aria-busy', 'true');
    await page.keyboard.press('Enter');
    // nothing happened yet: the old list was not chosen
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page)).toBeHidden({ timeout: 10_000 });
    await waitForSettled(page);
    expect(decodeURIComponent(page.url())).toMatch(/#\/symbol\/[^?]*Capture/);
  });

  // G1-11: Commands keeps every command the All view offers for the same text.
  test('the Commands filter lists the same commands as All', async ({ page }) => {
    await openPalette(page, 'Capture');
    await expect(group(page, 'Commands')).toBeVisible();
    const all = (await group(page, 'Commands').locator('.pal-t').allInnerTexts()).map((t) => t.trim());
    expect(all.some((t) => /^Plan a change to/.test(t))).toBe(true);
    await dialog(page).getByRole('button', { name: 'Commands', exact: true }).click();
    await expect(dialog(page).getByRole('listbox')).not.toHaveAttribute('aria-busy', 'true');
    await page.waitForTimeout(200);
    const cmds = (await group(page, 'Commands').locator('.pal-t').allInnerTexts()).map((t) => t.trim());
    expect(cmds).toEqual(all);
  });
});

test.describe('Palette: states', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\//, status: 500 }] } });

  test('Not available: with no search tools the overlay says so and still offers commands', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = body.tools.filter((t: string) => !['graph', 'search', 'symbol', 'endpoints', 'tables'].includes(t));
      await route.fulfill({ response: res, json: body });
    });
    await page.goto('/#/');
    await waitForSettled(page, { timeout: 30_000 });
    await page.keyboard.press('Control+k');
    await dialog(page).getByRole('button', { name: 'Symbols', exact: true }).click();
    await page.keyboard.type('capture', { delay: 15 });
    await expect(dialog(page).getByText('Search is not available on this server')).toBeVisible();
    await dialog(page).getByRole('combobox').fill('');
    await dialog(page).getByRole('button', { name: 'Commands', exact: true }).click();
    await expect(options(page).filter({ hasText: 'Go to Graph' })).toHaveCount(1);
  });

  test('Error: when every tool fails the overlay says search is not available right now', async ({ page }) => {
    await page.goto('/#/');
    await waitForSettled(page, { timeout: 30_000 });
    await page.route(/\/api\/v1\/tools\/(graph|endpoints|tables)$/, (route) => route.fulfill({ status: 500, json: { error: 'boom' } }));
    await page.keyboard.press('Control+k');
    await page.keyboard.type('capture', { delay: 15 });
    await expect(dialog(page).getByText('Search is not available right now')).toBeVisible();
  });
});

test.describe('Palette: layout', () => {
  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await openPalette(page, 'capture');
    await expect(dialog(page).getByText('Strongest evidence')).toBeVisible();
    // the screen-reader live region (class sr-only, from announce()) is clipped on purpose: the audit should skip it
    const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });
});
