// Symbol page (#/symbol/<name>): reads verified against the tools, every control in the inventory rows,
// states (loading, empty, error, not available), URL round-trips, keyboard, spacing. Runs on the synthetic fixture.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool, expectPanelMatchesTool } from '../audits/read-verify';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, humanKey, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

const NAME = 'PaymentService.Capture';
const PATH = 'services/checkout-api/internal/payments/service.go';
const LINE = 49;
const HASH = `#/symbol/${NAME}?path=${PATH}&line=${LINE}`;

const word = (g: string): string => ({ exact: 'Exact', high: 'High', medium: 'Medium', low: 'Low' } as Record<string, string>)[g] ?? 'Low';
const short = (p: string): string => (p.split('/').length > 2 ? '…/' + p.split('/').slice(-2).join('/') : p);
const badge = (name: string, path: string): string => (/^(GET|POST|PUT|PATCH|DELETE|ANY) /.test(name) ? 'rt' : /(_test\.|\.test\.|\.spec\.)/.test(path) ? 'T' : 'fn');

async function open(page: Page, hash = HASH): Promise<void> {
  await page.goto('/' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}

/** Capabilities with some tools taken away, to see how a screen behaves on a smaller server. */
async function without(page: Page, ...tools: string[]): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.tools = (body.tools as string[]).filter((t) => !tools.includes(t));
    await route.fulfill({ response: res, json: body });
  });
}

const panel = (page: Page) => page.getByRole('tabpanel');

test.describe('reads', () => {
  test('header, chips, tabs and counts come from the tools', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(NAME);
    const def = await callTool(page, 'definition', { name: NAME, path: PATH, line: LINE });
    const item = (def.answer as any).items[0];
    await expect(page.getByText('Method', { exact: true })).toBeVisible();
    await expect(page.getByText('Go', { exact: true })).toBeVisible();
    await expect(page.getByRole('link', { name: `${PATH}:${item.line}` })).toBeVisible();
    const callers = (await callTool(page, 'callers', { name: NAME, path: PATH, line: LINE })).answer as any;
    const tests = (await callTool(page, 'tests', { symbol: NAME, path: PATH, line: LINE })).answer as any;
    await expect(page.getByRole('tab', { name: /^Who calls it/ })).toContainText(String(callers.page.total));
    await expect(page.getByRole('tab', { name: /^Tests that cover it/ })).toContainText(String(tests.page.total));
    await expect(page.getByRole('tab', { name: /^Tables it reaches/ })).toContainText('3');
    await expect(page.getByRole('tab', { name: /^Who calls it/ })).toHaveAttribute('aria-selected', 'true');
  });

  test('Who calls it: rows, order, certainty and "Showing n of N" equal the callers answer', async ({ page }) => {
    await open(page);
    await expectPanelMatchesTool(page, panel(page), 'callers', { name: NAME, path: PATH, line: LINE, limit: 10, offset: 0 }, (a: any) => ({
      rows: a.items.map((c: any) => [`${badge(c.name, c.path)} ${c.name}`, `${short(c.path)}:${c.line}`, 'Direct call', word(c.confidence)]),
      showing: { shown: a.items.length, total: a.page.total },
    }));
  });

  test('Tests that cover it: rows equal the tests answer, in words', async ({ page }) => {
    await open(page, HASH + '&tab=tests');
    await expect(page.getByRole('tab', { name: /^Tests that cover it/ })).toHaveAttribute('aria-selected', 'true');
    const reaches = (why: string): string => {
      if (/calls it directly/.test(why)) return 'Directly';
      const m = /reaches it through (\d+) calls?/.exec(why);
      if (m) return `Through ${m[1]} call${m[1] === '1' ? '' : 's'}`;
      if (/interface_dispatch/.test(why)) return 'Through an interface';
      return why;
    };
    await expectPanelMatchesTool(page, panel(page), 'tests', { symbol: NAME, path: PATH, line: LINE, limit: 10, offset: 0 }, (a: any) => ({
      rows: a.items.map((t: any) => [`T ${t.name}`, short(t.path), reaches(t.why), word(t.confidence)]),
      showing: { shown: a.items.length, total: a.page.total },
    }));
  });

  test('Tables it reaches: tables, what happens and the path equal what the graph says', async ({ page }) => {
    await open(page, HASH + '&tab=tables');
    const panelEl = panel(page);
    await expect(panelEl.getByRole('table', { name: `Tables reached by ${NAME}` })).toBeVisible();
    const rows = await panelEl.locator('tbody tr').evaluateAll((trs) => trs.map((tr) => Array.from(tr.querySelectorAll('td')).map((td) => (td as HTMLElement).innerText.replace(/\s+/g, ' ').trim())));
    // the fixture's capture flow: writes ledger_entries, payments, idempotency_keys; reads payments, idempotency_keys
    const byTable = Object.fromEntries(rows.map((r) => [`${r[0].replace(/^db /, '')}:${r[1]}`, r[2]]));
    expect(Object.keys(byTable).sort()).toEqual(['idempotency_keys:Reads', 'idempotency_keys:Writes', 'ledger_entries:Writes', 'payments:Reads', 'payments:Writes']);
    expect(byTable['ledger_entries:Writes']).toBe(`${NAME} → Ledger.Post → insert`);
    // the count on the tab is the number of distinct tables
    await expect(page.getByRole('tab', { name: /^Tables it reaches/ })).toContainText('3');
    // independent check with the tables tool: every table named here is a table the index knows
    const known = ((await callTool(page, 'tables', {})).answer as any).items.map((i: any) => i.name);
    for (const r of rows) expect(known).toContain(r[0].replace(/^db /, ''));
  });

  test('the summary, reach and what we could not see are the tools\' words', async ({ page }) => {
    await open(page);
    const tests = (await callTool(page, 'tests', { symbol: NAME, path: PATH, line: LINE })).answer as any;
    const owners = (await callTool(page, 'owners', { symbol: NAME, path: PATH, line: LINE })).answer as any;
    const sentence = page.getByRole('region', { name: 'In one sentence' });
    await expect(sentence).toContainText('Called from 3 places, covered by 4 tests and it reaches 3 tables.');
    await expect(sentence).toContainText('3 direct, 3 indirect, 3 reached by interface dispatch');
    const limits = page.locator('.sym-limits');
    if (tests.reliability?.lead) await expect(limits).toContainText(tests.reliability.lead);
    await limits.getByText(/All notes from the index/).click();
    for (const n of tests.notes as string[]) await expect(limits).toContainText(n.slice(0, 60));
    const who = page.getByRole('region', { name: 'Who knows it' });
    if (((owners.items as any[]) ?? []).length) {
      for (const p of owners.items as any[]) await expect(who).toContainText(p.name);
    } else {
      await expect(who).toContainText(owners.summary);
    }
  });

  test('Decisions and lessons: with the adr and lessons tools and nothing naming this symbol, it says so', async ({ page }) => {
    await open(page);
    const card = page.getByRole('region', { name: 'Decisions and lessons' });
    const adr = (await callTool(page, 'adr', { query: 'Capture' })).answer as any;
    if ((adr.adrs as any[]).length === 0) await expect(card).toContainText('No decision record or lesson names this symbol.');
  });

  test('Decisions and lessons: records and lessons that name it are rows with their facts', async ({ page }) => {
    // shapes follow the adr and lessons tools' JSON (internal/arch/adr, internal/cli/lessons); the fixture keeps none
    await page.route('**/api/v1/tools/adr', (route) => route.fulfill({ json: { tool: 'adr', text: 'synthetic', is_error: false, result: { adrs: [
      { number: 14, title: 'Capture must be idempotent', status: 'Accepted', date: '2026-01-02', path: 'docs/adr/0014-capture-idempotent.md', summary: 'Why retries are safe' },
    ] } } }));
    await page.route('**/api/v1/tools/lessons', (route) => route.fulfill({ json: { tool: 'lessons', text: 'synthetic', is_error: false, result: { lessons: 3, lessons_with_misses: 2, recent_notes: [], top_missed: [{ name: 'PaymentService.Capture', count: 2 }, { name: 'Other', count: 9 }], top_used: [{ name: 'Capture', count: 1 }] } } }));
    await open(page);
    const card = page.getByRole('region', { name: 'Decisions and lessons' });
    await expect(card.getByRole('link', { name: /ADR-014 · Capture must be idempotent/ })).toHaveAttribute('href', '#/folders?focus=docs/adr');
    await expect(card).toContainText('Accepted · Why retries are safe');
    await expect(card.getByRole('link', { name: /Lesson · PaymentService.Capture/ })).toContainText('Missed in 2 recorded lessons');
    await expect(card.getByRole('link', { name: /Lesson · Capture/ })).toContainText('Helped in 1 recorded lesson');
    await expect(card).not.toContainText('Other');
    await expect(card.getByRole('link', { name: 'All' })).toHaveAttribute('href', '#/tour');
    await card.getByRole('link', { name: /ADR-014/ }).click();
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toBe('#/folders?focus=docs/adr');
  });

  test('Decisions and lessons says Not available, naming the tools that turn it on', async ({ page }) => {
    await without(page, 'adr', 'lessons');
    await open(page);
    const card = page.getByRole('region', { name: 'Decisions and lessons' });
    await expect(card).toContainText('Not available on this server');
    await expect(card).toContainText('adr and lessons tools');
  });
});

test.describe('names, URLs and history', () => {
  test('a symbol name with dots and slashes round-trips through the URL', async ({ page }) => {
    await open(page, '#/symbol/pkg%2Fsub.Handler.Serve');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('pkg/sub.Handler.Serve');
    expect(await page.evaluate(() => location.hash)).toBe('#/symbol/pkg%2Fsub.Handler.Serve');
    await expect(page.getByRole('heading', { name: 'No symbol named “pkg/sub.Handler.Serve”' })).toBeVisible();
    await open(page, `#/symbol/${NAME}?path=${PATH}&line=${LINE}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(NAME);
  });

  test('a bare name is resolved, and several definitions are listed to choose from', async ({ page }) => {
    await open(page, '#/symbol/Serve');
    await expect(page.getByRole('heading', { name: /5 definitions are named “Serve”/ })).toBeVisible();
    const defs = ((await callTool(page, 'definition', { name: 'Serve' })).answer as any).items as any[];
    const links = page.getByRole('region', { name: 'Definitions' }).getByRole('link');
    await expect(links).toHaveCount(defs.length);
    const before = await captureView(page);
    await links.filter({ hasText: 'RefundHandler.Serve' }).click();
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('RefundHandler.Serve');
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toContain('path=services/checkout-api/internal/api/refund.go');
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('an unknown name says so, in the tool\'s words, with a way out', async ({ page }) => {
    await open(page, '#/symbol/NoSuchThing');
    await expect(page.getByRole('heading', { name: 'No symbol named “NoSuchThing”' })).toBeVisible();
    await expect(page.getByText('no definition under that exact name')).toBeVisible();
    await clickByRole(page, 'link', 'Back to Graph');
    expect(await page.evaluate(() => location.hash)).toBe('#/graph');
  });

  test('a caller opens its own symbol page, and Back and Forward restore each view exactly', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'link', 'CaptureHandler.Serve', { within: { role: 'tabpanel', name: /Who calls it/ } });
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('CaptureHandler.Serve');
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'CaptureHandler.Serve');
    expect(await page.evaluate(() => location.hash)).toBe('#/symbol/CaptureHandler.Serve?path=services/checkout-api/internal/api/capture.go');
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('tabs are in the URL: Back leaves a tab, Forward returns to it', async ({ page }) => {
    await open(page);
    const v0 = await captureView(page);
    await clickByRole(page, 'tab', /^Tests that cover it/);
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toContain('tab=tests');
    const v1 = await captureView(page);
    await clickByRole(page, 'tab', /^Tables it reaches/);
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toContain('tab=tables');
    const v2 = await captureView(page);
    await page.goBack(); await waitForSettled(page);
    expect(await captureView(page)).toEqual(v1);
    await page.goBack(); await waitForSettled(page);
    expect(await captureView(page)).toEqual(v0);
    await page.goForward(); await page.goForward(); await waitForSettled(page);
    expect(await captureView(page)).toEqual(v2);
    await clickByRole(page, 'tab', /^Who calls it/);
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).not.toContain('tab=');
  });
});

test.describe('every control in the inventory rows', () => {
  const go = async (page: Page, role: 'link' | 'button' | 'tab', name: string | RegExp, hashPart: string | RegExp, opts: Record<string, unknown> = {}) => {
    await open(page, (opts.start as string) ?? HASH);
    const before = await captureView(page);
    await clickByRole(page, role, name, opts.within ? { within: opts.within as any } : {});
    await waitForSettled(page);
    const hash = await page.evaluate(() => location.hash);
    if (typeof hashPart === 'string') expect(hash).toContain(hashPart); else expect(hash).toMatch(hashPart);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  };

  test('Show on graph, Plan a change, Build context pack, and the path link', async ({ page }) => {
    await go(page, 'link', 'Show on graph', `#/graph?lens=functions&focus=${NAME}@${PATH}:${LINE}`);
    await go(page, 'link', 'Plan a change', `#/refactor/rename?name=${NAME}&path=${PATH}&line=${LINE}`);
    await go(page, 'link', 'Build context pack', `#/pack?task=${NAME}`);
    await go(page, 'link', `${PATH}:${LINE}`, '#/folders?focus=services/checkout-api/internal/payments');
  });

  test('caller and test links open their symbol pages; a table opens its detail in Routes and data', async ({ page }) => {
    await go(page, 'link', 'TestCapture_Happy', '#/symbol/TestCapture_Happy?path=services/checkout-api/internal/payments/service_test.go');
    await go(page, 'link', 'TestCapture_Idempotent', '#/symbol/TestCapture_Idempotent', { start: HASH + '&tab=tests' });
    await go(page, 'link', 'TestCaptureRoute_201', '#/symbol/TestCaptureRoute_201', { start: HASH + '&tab=tests' });
    await go(page, 'link', 'TestRetryWorker_Backoff', '#/symbol/TestRetryWorker_Backoff', { start: HASH + '&tab=tests' });
    await go(page, 'link', 'ledger_entries', '#/data?tab=tables&sel=ledger_entries', { start: HASH + '&tab=tables' });
    // a table that is both read and written appears twice in the list; its link in the first row is the one found
    await go(page, 'link', 'payments', '#/data?tab=tables&sel=payments', { start: HASH + '&tab=tables', within: { role: 'row', name: /payments Writes/ } });
  });

  test('See all untested code and Details go to People and tests', async ({ page }) => {
    await go(page, 'link', 'See all untested code', '#/people?tab=tests', { start: HASH + '&tab=tests' });
    await go(page, 'link', 'Details', /#\/people$/);
  });

  test('the three tabs are tabs: selected state, panel and URL', async ({ page }) => {
    await open(page);
    for (const [label, tab] of [[/^Tests that cover it/, 'tests'], [/^Tables it reaches/, 'tables'], [/^Who calls it/, 'callers']] as const) {
      await clickByRole(page, 'tab', label);
      await waitForSettled(page);
      await expect(page.getByRole('tab', { name: label })).toHaveAttribute('aria-selected', 'true');
      await expect(page.getByRole('tab', { selected: true })).toHaveCount(1);
      await expect(panel(page)).toHaveAttribute('id', new RegExp(`panel-${tab}$`));
    }
  });

  test('Certainty menu: opens, filters the callers by the tool, closes on Esc, keeps focus', async ({ page }) => {
    await open(page);
    const btn = page.getByRole('button', { name: /^Certainty: all/ });
    await expect(btn).toHaveAttribute('aria-expanded', 'false');
    await btn.click();
    await expect(btn).toHaveAttribute('aria-expanded', 'true');
    const items = page.getByRole('menuitemradio');
    await expect(items).toHaveCount(4);
    await expect(page.getByRole('menuitemradio', { name: /^Any certainty/ })).toHaveAttribute('aria-checked', 'true');
    await page.keyboard.press('Escape');
    await expect(btn).toHaveAttribute('aria-expanded', 'false');
    await expect(btn).toBeFocused();
    // keyboard: arrow down opens, End goes to the last, Enter picks it
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('End');
    const req = page.waitForRequest((r) => r.url().endsWith('/tools/callers') && /"min_confidence":"exact"/.test(r.postData() ?? ''));
    await page.keyboard.press('Enter');
    await req;
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toContain('min=exact');
    const exact = (await callTool(page, 'callers', { name: NAME, path: PATH, line: LINE, min_confidence: 'exact', limit: 10 })).answer as any;
    await expect(page.getByRole('button', { name: 'Certainty: exact only' })).toBeFocused();
    await expect(panel(page)).toContainText(`Showing ${exact.items.length} of ${exact.page.total}`);
    // the choice is in the URL: Back restores "all"
    await page.goBack();
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: /^Certainty: all/ })).toBeVisible();
  });

  test('Certainty: a floor that hides every caller says so and offers the way back', async ({ page }) => {
    await page.route('**/api/v1/tools/callers', async (route) => {
      const body = route.request().postDataJSON();
      if (body.min_confidence !== 'exact') return route.continue();
      await route.fulfill({ json: { tool: 'callers', text: 'none', is_error: false, result: { items: [], page: { limit: 10, offset: 0, returned: 0, total: 0 }, reliability: { level: 'good' } } } });
    });
    await open(page, HASH + '&min=exact');
    await expect(page.getByRole('heading', { name: 'No callers at this certainty' })).toBeVisible();
    await clickByRole(page, 'button', 'Show all certainties');
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).not.toContain('min=');
  });

  test('Show more pages the callers by the tool: "Showing n of N", offset, focus on the first new row', async ({ page }) => {
    const calls: number[] = [];
    await page.goto('/#/');
    const real = (await callTool(page, 'callers', { name: NAME, path: PATH, line: LINE })) as any;
    const one = real.answer.items[0];
    await page.route('**/api/v1/tools/callers', async (route) => {
      const body = route.request().postDataJSON();
      const offset = body.offset ?? 0;
      calls.push(offset);
      const total = 12;
      const n = Math.min(body.limit ?? 50, total - offset);
      const items = Array.from({ length: n }, (_, i) => ({ ...one, name: `Caller${offset + i + 1}`, line: 100 + offset + i }));
      await route.fulfill({ json: { tool: 'callers', text: 'synthetic page of the fixture answer', is_error: false, result: { ...real.answer, items, page: { limit: body.limit, offset, returned: n, total } } } });
    });
    await open(page);
    await expect(panel(page)).toContainText('Showing 10 of 12.');
    await expect(panel(page).locator('tbody tr')).toHaveCount(10);
    await expect(page.getByRole('tab', { name: /^Who calls it/ })).toContainText('12');
    await clickByRole(page, 'button', 'Show 2 more');
    await expect(panel(page)).toContainText('Showing 12 of 12.');
    await expect(panel(page).locator('tbody tr')).toHaveCount(12);
    await expect(page.getByRole('button', { name: /Show .* more/ })).toHaveCount(0);
    await expect(panel(page).getByRole('link', { name: 'Caller11' })).toBeFocused();
    expect(calls.filter((o) => o === 10)).toHaveLength(1);
  });
});

test.describe('states', () => {
  test('loading: nothing for the first 150 ms, then a skeleton, then the rows', async ({ page }) => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    await page.route('**/api/v1/tools/callers', async (route) => { await gate; await route.continue(); });
    await page.goto('/' + HASH);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(NAME);
    await expect(panel(page).locator('[aria-busy="true"] .defer-row').first()).toBeVisible({ timeout: 5000 });
    release();
    await waitForSettled(page);
    await expect(panel(page).getByRole('table')).toBeVisible();
  });

  test('empty: a symbol nothing calls says why, and the way on', async ({ page }) => {
    await page.route('**/api/v1/tools/callers', async (route) => {
      await route.fulfill({ json: { tool: 'callers', text: 'none', is_error: false, result: { items: [], page: { limit: 10, offset: 0, returned: 0, total: 0 }, reliability: { level: 'good' } } } });
    });
    await open(page);
    await expect(page.getByRole('heading', { name: 'No callers recorded' })).toBeVisible();
    await expect(page.getByText('An empty list is not proof that nothing calls it')).toBeVisible();
    await expect(panel(page).getByRole('link', { name: 'Show on graph' })).toBeVisible();
    await expect(page.getByRole('tab', { name: /^Who calls it/ })).toContainText('0');
  });

  test('empty: no test covers it shows the gap, with a way to all untested code', async ({ page }) => {
    await page.route('**/api/v1/tools/tests', async (route) => {
      await route.fulfill({ json: { tool: 'tests', text: 'none', is_error: false, result: { items: [], page: { limit: 10, offset: 0, returned: 0, total: 0 }, reliability: { level: 'good' } } } });
    });
    await open(page, HASH + '&tab=tests');
    await expect(panel(page)).toContainText('Gap: no test covers this method.');
    await expect(panel(page).getByRole('link', { name: 'See all untested code' })).toBeVisible();
    await expect(panel(page)).toContainText('Showing 0 of 0.');
  });

  test.describe('error', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/(callers|owners)/, status: 500 }] } });
    test('a failing tool shows what failed, collapsed details, and Retry works', async ({ page, diag }) => {
      let failing = true;
      await page.route('**/api/v1/tools/callers', async (route) => {
        if (failing) return route.fulfill({ status: 500, json: { error: 'the index is busy' } });
        return route.continue();
      });
      await open(page);
      const alert = panel(page).getByRole('alert');
      await expect(alert).toContainText('The server could not answer');
      await expect(alert.getByText('Details')).toBeVisible();
      await alert.getByText('Details').click();
      await expect(alert).toContainText('tool: callers');
      failing = false;
      await clickByRole(page, 'button', 'Retry');
      await expect(panel(page).getByRole('table')).toBeVisible();
      await diag.clear();
    });
  });

  test('not available: without the graph tool the Tables tab says what turns it on', async ({ page }) => {
    await without(page, 'graph');
    await open(page, HASH + '&tab=tables');
    await expect(panel(page).getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(panel(page)).toContainText('registers the graph tool');
    await expect(page.getByRole('tab', { name: /^Tables it reaches/ })).toHaveText('Tables it reaches');
  });

  test('not available: without the definition tool the whole page says so', async ({ page }) => {
    await without(page, 'definition');
    await open(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(NAME);
    await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(page.getByText('registers the definition tool')).toBeVisible();
  });

  test('not available: without the owners tool, Who knows it says so', async ({ page }) => {
    await without(page, 'owners');
    await open(page);
    const who = page.getByRole('region', { name: 'Who knows it' });
    // the tool is called anyway (the page asks, the server answers 404): the card shows Not available
    await expect(who).toContainText(/Not available|nobody can be named|No recent changes/);
  });
});

test.describe('keyboard and accessibility', () => {
  test('tabs move with the arrow keys and Home/End; Enter opens the focused tab', async ({ page }) => {
    await open(page);
    await page.getByRole('tab', { name: /^Who calls it/ }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('tab', { name: /^Tests that cover it/ })).toBeFocused();
    await page.keyboard.press('End');
    await expect(page.getByRole('tab', { name: /^Tables it reaches/ })).toBeFocused();
    await page.keyboard.press('Enter');
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toContain('tab=tables');
    await expect(page.getByRole('tab', { name: /^Tables it reaches/ })).toBeFocused();
    await page.keyboard.press('Home');
    await expect(page.getByRole('tab', { name: /^Who calls it/ })).toBeFocused();
  });

  test('every control is reachable by Tab and shows a focus ring', async ({ page }) => {
    await open(page);
    await page.getByRole('heading', { level: 1 }).evaluate((h) => (h as HTMLElement).focus());
    const seen = new Set<string>();
    for (let i = 0; i < 40; i++) {
      await humanKey(page, 'Tab');
      const info = await page.evaluate(() => {
        const a = document.activeElement as HTMLElement | null;
        if (!a || a === document.body) return null;
        const cs = getComputedStyle(a);
        return { name: (a.getAttribute('aria-label') || a.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 40), ring: cs.outlineStyle !== 'none' && parseFloat(cs.outlineWidth) > 0 };
      });
      if (info) { seen.add(info.name); expect(info.ring, `focus ring on "${info.name}"`).toBe(true); }
    }
    for (const want of ['Show on graph', 'Plan a change', 'Build context pack', 'Certainty: all', 'Details']) expect([...seen].some((s) => s.startsWith(want)), `"${want}" is reachable by Tab`).toBe(true);
  });

  test('tables have captions, tabs have a name, the context column is a labelled landmark', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('table', { name: `Callers of ${NAME}` })).toBeVisible();
    await expect(page.getByRole('tablist', { name: 'What to look at' })).toBeVisible();
    await expect(page.getByRole('complementary', { name: 'Context' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'In one sentence' })).toBeVisible();
  });
});

test.describe('spacing audit', () => {
  for (const tab of ['callers', 'tests', 'tables']) {
    test(`the ${tab} tab passes the audit at 1440x960`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await open(page, HASH + (tab === 'callers' ? '' : `&tab=${tab}`));
      const v = await auditSpacing({ fitsViewport: true, ignore: ['.sr-only'] });
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});

// ---- regressions from the large-project walk (g2) ------------------------------------------------------------------------

test.describe('large-project regressions', () => {
  test('F23: a long list grows in big steps and opens whole with Show all', async ({ page }) => {
    await page.goto('/#/');
    const real = (await callTool(page, 'tests', { symbol: NAME, path: PATH, line: LINE })) as any;
    const one = real.answer.items && real.answer.items[0];
    test.skip(!one, 'the fixture has no test for this symbol');
    const total = 130;
    await page.route('**/api/v1/tools/tests', async (route) => {
      const body = route.request().postDataJSON();
      const offset = body.offset ?? 0;
      const n = Math.max(0, Math.min(body.limit ?? 10, total - offset));
      const items = Array.from({ length: n }, (_, i) => ({ ...one, name: `TestCase${offset + i + 1}`, line: 10 + offset + i }));
      await route.fulfill({ json: { tool: 'tests', text: 'synthetic pages', is_error: false, result: { ...real.answer, items, page: { limit: body.limit, offset, returned: n, total } } } });
    });
    await open(page, HASH + '&tab=tests');
    await expect(panel(page)).toContainText('Showing 10 of 130.');
    await clickByRole(page, 'button', 'Show 50 more');
    await expect(panel(page)).toContainText('Showing 60 of 130.');
    await clickByRole(page, 'button', 'Show all 130');
    await expect(panel(page)).toContainText('Showing 130 of 130.');
    await expect(panel(page).locator('tbody tr')).toHaveCount(130);
  });

  test('F09: a caller that is a file’s top-level code opens its folder, never a dead end', async ({ page }) => {
    await page.goto('/#/');
    const real = (await callTool(page, 'callers', { name: NAME, path: PATH, line: LINE })) as any;
    const top = { ...real.answer.items[0], name: '(top level of services/notify/cmd/notify/main.go)', path: 'services/notify/cmd/notify/main.go', line: 3 };
    await page.route('**/api/v1/tools/callers', async (route) => {
      const body = route.request().postDataJSON();
      const items = (body.offset ?? 0) === 0 ? [top, ...real.answer.items] : [];
      await route.fulfill({ json: { tool: 'callers', text: 'fixture answer plus a top-level caller', is_error: false, result: { ...real.answer, items, page: { limit: body.limit, offset: 0, returned: items.length, total: items.length } } } });
    });
    await open(page);
    const link = panel(page).getByRole('link', { name: 'Top level of main.go' });
    await expect(link).toHaveAttribute('href', '#/folders?focus=services/notify/cmd/notify');
    // an old link to such a "symbol" explains itself and offers the folder
    await open(page, '#/symbol/' + encodeURIComponent('(top level of services/notify/cmd/notify/main.go)'));
    await expect(page.getByRole('heading', { name: 'This is the top-level code of a file, not a function' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open the folder' })).toHaveAttribute('href', '#/folders?focus=services/notify/cmd/notify');
  });

  test('F13: arrow keys on the tabs show the next tab', async ({ page }) => {
    await open(page);
    await page.getByRole('tab', { name: /^Who calls it/ }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(page).toHaveURL(/tab=tests/);
    await expect(page.getByRole('tab', { name: /^Tests that cover it/ })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tab', { name: /^Tests that cover it/ })).toBeFocused();
  });
});
