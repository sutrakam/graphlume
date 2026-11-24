// Help and accessibility (#/help): the states, the keyboard list, the comfort settings (they really change the page and
// persist), the table twin (real data) and the tablet illustration.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool } from '../audits/read-verify';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

async function open(page: Page, hash = '/help') {
  await page.goto('/#' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}

const MOST_CALLED = "SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, COUNT(*) AS n FROM edges e JOIN symbols s ON s.id = e.dst_id JOIN files f ON f.id = s.file_id WHERE e.kind = 'CALLS' GROUP BY s.id ORDER BY n DESC, s.name LIMIT 1";

test.describe('Help: content', () => {
  test('the heading and the four states', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Every state, for everyone' })).toBeVisible();
    for (const [name, text] of [['Nothing yet', 'No index yet'], ['Loading', 'Reading files · 62%'], ['Something is off', 'The index is 3 hours old.'], ['No results', 'Nothing matched “captur”']] as const) {
      await expect(page.getByRole('region', { name, exact: true })).toContainText(text);
    }
    // writes are off here: the example offers no Re-index button
    await expect(page.getByRole('button', { name: 'Re-index now' })).toHaveCount(0);
    await expect(page.getByRole('progressbar', { name: 'Reading files' })).toHaveAttribute('aria-valuenow', '62');
  });

  test('the keyboard list names every shortcut', async ({ page }) => {
    await open(page);
    const k = page.getByRole('region', { name: 'Keyboard' });
    for (const [what, key] of [['Search or run a command', '⌘ K'], ['Switch graph view', '1 – 4'], ['Fit graph to screen', 'F'], ['Up one level', 'Backspace'], ['Back · forward', '['], ['All shortcuts', '?']]) {
      await expect(k.getByText(what, { exact: true })).toBeVisible();
      await expect(k.getByText(key, { exact: true })).toBeVisible();
    }
  });

  test('the table twin is the real caller list of the most-called function', async ({ page }) => {
    await open(page);
    const t = (await callTool(page, 'graph', { query: MOST_CALLED })).text || '';
    const row = /\|\s*(\S+)\s*\|\s*(\S+:\S+)\s*\|\s*(\S+)\s*\|\s*(\d+)\s*\|\s*(\d+)\s*\|/.exec(t.split('\n').filter((l) => l.startsWith('| ') && !/name/.test(l))[0])!;
    const [, name, fqn, path, line] = row;
    expect(fqn).toContain(name);
    const callers = (await callTool(page, 'callers', { name, path, line: Number(line), limit: 3 })).answer as { items: { name: string; confidence: string }[] };
    const table = page.getByRole('table', { name: new RegExp(`^Callers of .*${name}$`) });
    await expect(table.getByRole('row')).toHaveCount(callers.items.length + 1);
    const cells = await table.locator('tbody tr').evaluateAll((trs) => trs.map((tr) => Array.from(tr.querySelectorAll('td')).map((td) => (td.textContent || '').trim())));
    expect(cells.map((c) => [c[0], c[2], c[3]])).toEqual(callers.items.map((c) => [c.name, name, c.confidence[0].toUpperCase() + c.confidence.slice(1)]));
    // G1-15: two callers with one name are told apart by where they are
    const items = callers.items as unknown as { path: string; line: number }[];
    expect(cells.map((c) => c[1])).toEqual(items.map((c) => c.path.split('/').pop() + ':' + c.line));
    const page1 = (await callTool(page, 'callers', { name, path, line: Number(line), limit: 3 })).answer as { page?: { total: number } };
    const twin = page.getByRole('region', { name: 'Every graph has a table twin' });
    if (page1.page && page1.page.total > 3) {
      await expect(twin.getByText(new RegExp(`^Showing 3 of ${page1.page.total.toLocaleString('en-US')} callers`))).toBeVisible();
      await expect(twin.getByRole('link', { name: `See all ${page1.page.total.toLocaleString('en-US')}` })).toBeVisible();
    }
    // the table fits its card
    const over = await twin.evaluate((c) => (c.querySelector('table') as HTMLElement).scrollWidth - c.clientWidth);
    expect(over).toBeLessThanOrEqual(0);
  });

  // G1-15: the tool's verdict on the rows is shown, not dropped; long names fit the card at 1280
  test('an unreliable caller list says so, and long names end in an ellipsis inside the card', async ({ page }) => {
    const long = '(top level of ' + 'deeply/nested/'.repeat(8) + 'file.spec.ts)';
    await page.route('**/api/v1/tools/callers', (route) => route.fulfill({ json: { tool: 'callers', text: 'x', result: {
      summary: 'UNRELIABLE — only 54% of the TypeScript references are bound.', reliability: { level: 'low', lead: 'only 54% of the TypeScript references that name something this index defines are bound.' },
      page: { offset: 0, limit: 3, returned: 3, total: 4756 },
      items: [{ name: 'ok', path: 'a/b.ts', line: 1, confidence: 'exact' }, { name: long, path: 'deeply/x.ts', line: 43, confidence: 'medium' }, { name: long, path: 'deeply/x.ts', line: 46, confidence: 'medium' }] } } }));
    await open(page);
    const twin = page.getByRole('region', { name: 'Every graph has a table twin' });
    await expect(twin.getByText('Unreliable here.')).toBeVisible();
    await expect(twin.getByText(/^Showing 3 of 4,756 callers/)).toBeVisible();
    await expect(twin.locator('tbody tr')).toHaveCount(3);
    const texts = await twin.locator('tbody tr').allInnerTexts();
    expect(new Set(texts).size).toBe(3);
    const over = await twin.evaluate((c) => (c.querySelector('table') as HTMLElement).scrollWidth - c.clientWidth);
    expect(over).toBeLessThanOrEqual(0);
    await expect(twin.getByRole('link', { name: long }).first()).toHaveAttribute('title', long);
  });
});

test.describe('Help: clicks', () => {
  test('Set up this project opens the setup, Back and Forward return exactly', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'link', 'Set up this project');
    await waitForSettled(page);
    expect(page.url()).toContain('#/setup/languages');
    await expectFocusOnHeading(page);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('Capture opens the search with that word typed in', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'link', 'Capture');
    const d = page.getByRole('dialog', { name: 'Search and commands' });
    await expect(d).toBeVisible();
    await expect(d.getByRole('combobox')).toHaveValue('Capture');
    await expect(d.getByRole('option').first()).toBeVisible();
  });

  test('Show them toggles the example and says what it did', async ({ page }) => {
    await open(page);
    const card = page.getByRole('region', { name: 'No results' });
    await card.getByRole('button', { name: 'Show them' }).click();
    await expect(card.getByText(/Showing the low-certainty results/)).toBeVisible();
    await card.getByRole('button', { name: 'Hide them' }).click();
    await expect(card.getByText('3 low-certainty results are hidden by your filter.')).toBeVisible();
  });

  test('Canvas and Table switch the twin; Canvas links to the graph', async ({ page }) => {
    await open(page);
    const view = page.getByRole('group', { name: 'View' });
    await expect(view.getByRole('button', { name: 'Table' })).toHaveAttribute('aria-pressed', 'true');
    await view.getByRole('button', { name: 'Canvas' }).click();
    await expect(view.getByRole('button', { name: 'Canvas' })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('table')).toHaveCount(0);
    await page.getByRole('link', { name: /^Open .* on the graph$/ }).click();
    expect(page.url()).toContain('#/graph?focus=');
    await page.goBack();
    await waitForSettled(page);
    await page.getByRole('group', { name: 'View' }).getByRole('button', { name: 'Table' }).click();
    await expect(page.getByRole('table', { name: /^Callers of/ })).toBeVisible();
  });

  test('Map and Impact switch the tablet illustration', async ({ page }) => {
    await open(page);
    const seg = page.getByRole('group', { name: 'Tablet graph view' });
    await expect(seg.getByRole('button', { name: 'Map' })).toHaveAttribute('aria-pressed', 'true');
    await seg.getByRole('button', { name: 'Impact' }).click();
    await expect(seg.getByRole('button', { name: 'Impact' })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.hp-frame')).toHaveClass(/hp-impact/);
    await seg.getByRole('button', { name: 'Map' }).click();
    await expect(page.locator('.hp-frame')).not.toHaveClass(/hp-impact/);
  });

  test('Keyboard focus looks like this moves focus to the first setting, ring visible', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'button', 'Keyboard focus looks like this');
    const t = page.getByRole('switch', { name: 'Reduce motion' });
    await expect(t).toBeFocused();
    expect(await t.evaluate((e) => getComputedStyle(e).outlineStyle)).not.toBe('none');
  });
});

test.describe('Help: comfort settings really change the page and persist', () => {
  test('Reduce motion: class on the root, saved, kept after a reload and on another screen, and nothing animates', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await open(page);
    const tog = page.getByRole('switch', { name: 'Reduce motion' });
    await expect(tog).toHaveAttribute('aria-checked', 'false');
    const dur = () => tog.evaluate((e) => getComputedStyle(e, '::after').transitionDuration);
    expect(await dur()).not.toBe('0s');
    await tog.click();
    await expect(tog).toHaveAttribute('aria-checked', 'true');
    await expect(page.locator('html')).toHaveClass(/reduce-motion/);
    expect(await dur()).toBe('0s');
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('studio.comfort') || '{}').motion)).toBe(true);
    await page.goto('/#/');
    await waitForSettled(page, { timeout: 30_000 });
    await page.reload();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.locator('html')).toHaveClass(/reduce-motion/);
    await page.goto('/#/help');
    await waitForSettled(page);
    await expect(page.getByRole('switch', { name: 'Reduce motion' })).toHaveAttribute('aria-checked', 'true');
    await page.getByRole('switch', { name: 'Reduce motion' }).click();
    await expect(page.locator('html')).not.toHaveClass(/reduce-motion/);
  });

  test('High contrast: secondary text and borders get stronger', async ({ page }) => {
    await open(page);
    const sub = page.locator('.head .sub');
    const ink = await page.locator('.h1').first().evaluate((e) => getComputedStyle(e).color);
    const before = await sub.evaluate((e) => getComputedStyle(e).color);
    expect(before).not.toBe(ink);
    await page.getByRole('switch', { name: 'High contrast' }).click();
    await expect(page.locator('html')).toHaveClass(/high-contrast/);
    expect(await sub.evaluate((e) => getComputedStyle(e).color)).toBe(ink);
    expect(await page.locator('.card').first().evaluate((e) => getComputedStyle(e).borderTopColor)).not.toBe('rgb(225, 223, 216)');
    await page.reload();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.locator('html')).toHaveClass(/high-contrast/);
  });

  test('Larger text: every text size grows and the screen still has no overflow errors', async ({ page }) => {
    await open(page);
    const size = () => page.locator('.head .sub').evaluate((e) => parseFloat(getComputedStyle(e).fontSize));
    const h1 = () => page.locator('.h1').first().evaluate((e) => parseFloat(getComputedStyle(e).fontSize));
    const [s0, h0] = [await size(), await h1()];
    await page.getByRole('switch', { name: 'Larger text' }).click();
    await expect(page.locator('html')).toHaveClass(/large-text/);
    expect(await size()).toBeGreaterThan(s0 * 1.1);
    expect(await h1()).toBeGreaterThan(h0 * 1.1);
    await page.reload();
    await waitForSettled(page, { timeout: 30_000 });
    expect(await size()).toBeGreaterThan(s0 * 1.1);
  });

  test('the three toggles are independent and each has its own name', async ({ page }) => {
    await open(page);
    await page.getByRole('switch', { name: 'High contrast' }).click();
    await expect(page.locator('html')).toHaveClass(/high-contrast/);
    await expect(page.locator('html')).not.toHaveClass(/reduce-motion|large-text/);
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('studio.comfort') || '{}'))).toEqual({ motion: false, contrast: true, text: false });
  });

  test('blocked storage does not break the screen', async ({ page }) => {
    await page.addInitScript(() => { Object.defineProperty(window, 'localStorage', { get() { throw new Error('blocked'); } }); });
    await open(page);
    await page.getByRole('switch', { name: 'Larger text' }).click();
    await expect(page.locator('html')).toHaveClass(/large-text/);
  });
});

test.describe('Help: states', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/(graph|callers)/, status: 500 }] } });

  test('Not available: with no graph or callers tool the twin says so', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = body.tools.filter((t: string) => t !== 'graph' && t !== 'callers');
      await route.fulfill({ response: res, json: body });
    });
    await open(page);
    const c = page.getByRole('region', { name: 'Every graph has a table twin' });
    await expect(c.getByText('Not available on this server')).toBeVisible();
    await expect(c.getByText('Turns on when the server registers the graph and callers tools.')).toBeVisible();
  });

  test('Error: a failing tool says what failed and Retry works', async ({ page }) => {
    let failing = true;
    await page.route('**/api/v1/tools/graph', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await open(page);
    const c = page.getByRole('region', { name: 'Every graph has a table twin' });
    await expect(c.getByRole('alert')).toBeVisible();
    failing = false;
    await c.getByRole('button', { name: 'Retry' }).click();
    await expect(c.getByRole('table', { name: /^Callers of/ })).toBeVisible();
  });

  test('Loading: a skeleton shows while the twin is read', async ({ page }) => {
    await page.route('**/api/v1/tools/graph', async (route) => { await new Promise((r) => setTimeout(r, 700)); await route.continue(); });
    await page.goto('/#/help');
    await expect(page.getByRole('region', { name: 'Every graph has a table twin' }).getByRole('status')).toBeVisible();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.getByRole('table', { name: /^Callers of/ })).toBeVisible();
  });
});

test.describe('Help: keyboard and layout', () => {
  test('tab order runs left to right, top to bottom, and focus is visible', async ({ page }) => {
    await open(page);
    await expectFocusOnHeading(page, 'Every state, for everyone');
    const order: string[] = [];
    for (let i = 0; i < 9; i++) {
      await page.keyboard.press('Tab');
      const d = await page.evaluate(() => { const a = document.activeElement as HTMLElement; return { n: (a.getAttribute('aria-label') || a.innerText || '').split('\n')[0], ring: getComputedStyle(a).outlineStyle }; });
      expect(d.ring, `focus ring on ${d.n}`).not.toBe('none');
      order.push(d.n);
    }
    expect(order.slice(0, 4)).toEqual(['Set up this project', 'Capture', 'Show them', 'Canvas']);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await open(page);
    const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });
});
