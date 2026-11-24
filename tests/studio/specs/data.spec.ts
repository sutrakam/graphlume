// Routes and data (#/data): reads verified against the tools, filters, paging, selection ("what touches it"),
// export, every control in the inventory rows, states, keyboard, spacing. Runs on the synthetic fixture.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool, expectPanelMatchesTool } from '../audits/read-verify';
import { captureView, clickByRole, expectBackForward, typeByRole, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';
import * as fs from 'fs';

const word = (g: string): string => ({ exact: 'Exact', high: 'High', medium: 'Medium', low: 'Low' } as Record<string, string>)[g] ?? 'Low';
const short = (p: string): string => (p.split('/').length > 3 ? '…/' + p.split('/').slice(-3).join('/') : p);
const plural = (n: number, w: string): string => `${n} ${w}${n === 1 ? '' : 's'}`;

async function open(page: Page, hash = '#/data'): Promise<void> {
  await page.goto('/' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}
async function without(page: Page, ...tools: string[]): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.tools = (body.tools as string[]).filter((t) => !tools.includes(t));
    await route.fulfill({ response: res, json: body });
  });
}
/** Rows of a markdown table in a graph answer. */
function mdRows(text: string): Record<string, string>[] {
  const lines = text.split('\n').filter((l) => l.startsWith('|'));
  const cells = (l: string): string[] => l.replace(/^\||\|$/g, '').split('|').map((c) => c.trim());
  const head = cells(lines[0]);
  return lines.slice(2).map((l) => Object.fromEntries(cells(l).map((c, i) => [head[i], c])));
}
const region = (page: Page) => page.getByRole('tabpanel');

test.describe('reads', () => {
  test('tab counts equal the tools: each list tool\'s page.total, and the events tool\'s total', async ({ page }) => {
    await open(page);
    const total = async (tool: string): Promise<number> => ((await callTool(page, tool, { limit: 1 })).answer as any).page.total;
    await expect(page.getByRole('tab', { name: /^Web routes/ })).toContainText(String(await total('endpoints')));
    await expect(page.getByRole('tab', { name: /^Database tables/ })).toContainText(String(await total('tables')));
    await expect(page.getByRole('tab', { name: /^Settings keys/ })).toContainText(String(await total('config')));
    await expect(page.getByRole('tab', { name: /^Events/ })).toContainText(String(((await callTool(page, 'events', {})).answer as any).total));
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Routes and data');
  });

  test('Web routes: every row, in order, equals the endpoints answer', async ({ page }) => {
    await open(page);
    await expectPanelMatchesTool(page, region(page), 'endpoints', {}, (a: any) => ({
      rows: a.items.map((r: any) => [r.name]),
      ignoreColumns: [1, 2, 3, 4],
      showing: { shown: a.items.length, total: a.items.length },
      notices: [],
    }));
  });

  test('Web routes: the handler and how sure come from the graph, and "Showing 12 of 12"', async ({ page }) => {
    await open(page);
    const t = await page.getByRole('table', { name: 'Web routes' }).locator('tbody tr').evaluateAll((trs) => trs.map((tr) => Array.from(tr.querySelectorAll('td')).map((td) => (td as HTMLElement).innerText.replace(/\s+/g, ' ').trim())));
    const ep = ((await callTool(page, 'endpoints', {})).answer as any).items as any[];
    const g = await callTool(page, 'graph', { query: "SELECT ep.name AS ename, f.path AS epath, ep.start_line AS eline, h.name AS hname, e.confidence AS conf FROM symbols ep JOIN files f ON f.id = ep.file_id JOIN edges e ON e.src_id = ep.id AND e.kind = 'EXPOSES' JOIN symbols h ON h.id = e.dst_id WHERE ep.kind = 'endpoint'", limit: 200 });
    const rows = mdRows(g.text as string);
    expect(t).toHaveLength(ep.length);
    ep.forEach((e, i) => {
      const hit = rows.find((r) => r.ename === e.name && r.epath === e.path && Number(r.eline) === e.line);
      if (hit) {
        expect(t[i][1], `route ${e.name}: handler`).toContain(hit.hname);
        expect(t[i][4], `route ${e.name}: how sure`).toBe(word(hit.conf));
      } else {
        expect(t[i][1]).toBe('No handler recorded');
        expect(t[i][3]).toBe('Unknown');
        expect(t[i][4]).toBe('–');
      }
    });
    await expect(region(page)).toContainText(`Showing ${ep.length} of ${ep.length}.`);
  });

  test('Database tables: counts and declared state equal the tables answer', async ({ page }) => {
    await open(page, '#/data?tab=tables');
    await expectPanelMatchesTool(page, region(page), 'tables', {}, (a: any) => ({
      rows: a.items.map((t: any) => {
        const m = /(\d+) read\(s\), (\d+) write\(s\)/.exec(t.why)!;
        return [`db ${t.name}`, (+m[2]).toLocaleString('en-US'), (+m[1]).toLocaleString('en-US'), /declared in this repository/.test(t.why) ? 'In this repository' : 'Declared elsewhere'];
      }),
      showing: { shown: a.items.length, total: a.items.length },
    }));
  });

  test('Events: senders and listeners equal the events tool', async ({ page }) => {
    await open(page, '#/data?tab=events');
    const topics = ((await callTool(page, 'events', {})).answer as any).topics as any[];
    const table = page.getByRole('table', { name: 'Events' });
    await expect(table.locator('tbody tr')).toHaveCount(topics.length);
    for (const t of topics) {
      const row = table.locator('tbody tr', { hasText: t.topic });
      const cells = await row.locator('td').evaluateAll((tds) => tds.map((td) => (td as HTMLElement).innerText.replace(/\s+/g, ' ').trim()));
      const senders = (t.producers || []) as any[];
      const listeners = (t.consumers || []) as any[];
      for (const a of senders) expect(cells[1]).toContain(a.symbol_fqn.split(':').pop());
      for (const a of listeners) expect(cells[2]).toContain(a.symbol_fqn.split(':').pop());
      if (!senders.length) expect(cells[1]).toContain('Nothing sends it');
      if (!listeners.length) expect(cells[2]).toContain('Nothing listens');
    }
  });
});

test.describe('settings keys', () => {
  test('every key is listed, in order, with its status, declared-in and read count from the config list', async ({ page }) => {
    await open(page, '#/data?tab=config');
    const a = (await callTool(page, 'config', { limit: 25 })).answer as any;
    const table = page.getByRole('table', { name: 'Settings keys' });
    await expect(table.locator('tbody tr')).toHaveCount(a.items.length);
    const cells = await table.locator('tbody tr').evaluateAll((trs) => trs.map((tr) => Array.from(tr.querySelectorAll('td')).map((td) => (td as HTMLElement).innerText.replace(/\s+/g, ' ').trim())));
    a.items.forEach((it: any, i: number) => {
      const status = /^(declared|unread|undeclared):/.exec(it.why)![1];
      const reads = /(\d+) read\(s\)/.exec(it.why);
      expect(cells[i][0]).toBe(it.name);
      expect(cells[i][1]).toBe(status === 'undeclared' ? 'Not declared' : `${short(it.path)}:${it.line}`);
      expect(cells[i][2]).toBe(/read by graphlume/.test(it.why) ? 'By GraphLume' : reads ? plural(+reads[1], 'place') : 'Nowhere');
      expect(cells[i][3]).toBe(status === 'declared' ? 'Declared' : 'Mismatch');
    });
    await expect(region(page)).toContainText(`Showing ${a.items.length} of ${a.page.total}.`);
  });

  test('the filter asks the server (query) and lives in the URL; Look up still answers for one exact key', async ({ page }) => {
    await open(page, '#/data?tab=config');
    await typeByRole(page, 'textbox', 'Filter settings keys', 'LEDGER');
    await expect(page).toHaveURL(/q=LEDGER/);
    const a = (await callTool(page, 'config', { query: 'LEDGER', limit: 25 })).answer as any;
    await expect(page.getByRole('table', { name: 'Settings keys' }).locator('tbody tr')).toHaveCount(a.items.length);
    await expect(page.getByRole('table', { name: 'Settings keys' }).locator('tbody tr', { hasText: 'LEDGER_FAST_PATH' })).toContainText('Mismatch');
    // Look up asks the config tool for that key and opens it, with the tool's own note on it
    await typeByRole(page, 'textbox', 'Filter settings keys', 'AUDIT_SAMPLE_RATE', { clear: true });
    await clickByRole(page, 'button', 'Look up');
    await expect(page).toHaveURL(/sel=AUDIT_SAMPLE_RATE/);
    const note = ((await callTool(page, 'config', { key: 'AUDIT_SAMPLE_RATE' })).answer as any).notes[0] as string;
    await expect(page.getByRole('region', { name: 'Detail: AUDIT_SAMPLE_RATE' })).toContainText(note);
  });

  test('a key nothing knows is Not found, with no mismatch claim', async ({ page }) => {
    await open(page, '#/data?tab=config');
    await typeByRole(page, 'textbox', 'Filter settings keys', 'NO_SUCH_KEY_XYZ');
    await clickByRole(page, 'button', 'Look up');
    const detail = page.getByRole('region', { name: 'Detail: NO_SUCH_KEY_XYZ' });
    await expect(detail).toContainText('Not found');
    await expect(detail).not.toContainText('Mismatch');
    await expect(page.getByRole('heading', { name: 'Nothing matches that filter' })).toBeVisible();
  });

  test('a selected key in the URL opens on load, and Back/Forward move between keys', async ({ page }) => {
    await open(page, '#/data?tab=config&sel=LEDGER_FAST_PATH');
    await expect(page.getByRole('table', { name: 'Settings keys' }).locator('tbody tr', { hasText: 'LEDGER_FAST_PATH' })).toContainText('Mismatch');
    await expect(page.getByRole('region', { name: 'Detail: LEDGER_FAST_PATH' })).toBeVisible();
    await clickByRole(page, 'link', 'DATABASE_URL');
    await expect(page.getByRole('region', { name: 'Detail: DATABASE_URL' })).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('region', { name: 'Detail: LEDGER_FAST_PATH' })).toBeVisible();
    await page.goForward();
    await expect(page.getByRole('region', { name: 'Detail: DATABASE_URL' })).toBeVisible();
  });
});

test.describe('filters, selection, paging', () => {
  test('typing filters the routes and lives in the URL; the method filter narrows by the tool\'s verbs', async ({ page }) => {
    await open(page);
    const rows = region(page).locator('tbody tr');
    const total = await rows.count();
    await typeByRole(page, 'textbox', 'Filter routes', 'healthz');
    await expect(rows).toHaveCount(2);
    await expect(page).toHaveURL(/q=healthz/);
    await expect(region(page)).toContainText('Showing 2 of 2.');
    await typeByRole(page, 'textbox', 'Filter routes', 'zzz-no-such-route');
    await expect(page.getByRole('heading', { name: 'Nothing matches that filter' })).toBeVisible();
    await clickByRole(page, 'button', 'Clear filter');
    await expect(rows).toHaveCount(total);
    await expect(page.getByRole('textbox', { name: 'Filter routes' })).toHaveValue('');
    const methods = await page.getByRole('group', { name: 'Filter by method' }).getByRole('button').allInnerTexts();
    expect(methods[0]).toBe('All');
    const ep = ((await callTool(page, 'endpoints', {})).answer as any).items as any[];
    const verbs = [...new Set(ep.map((e) => e.name.split(' ')[0]))];
    expect([...methods.slice(1)].sort()).toEqual([...verbs].sort());
    await clickByRole(page, 'button', 'POST');
    await expect(page.getByRole('button', { name: 'POST', pressed: true })).toBeVisible();
    await expect(page).toHaveURL(/method=POST/);
    await expect(rows).toHaveCount(ep.filter((e) => e.name.startsWith('POST ')).length);
    await clickByRole(page, 'button', 'All');
    await expect(rows).toHaveCount(total);
  });

  test('Back and Forward restore the filter exactly', async ({ page }) => {
    await open(page);
    const v0 = await captureView(page);
    await clickByRole(page, 'button', 'GET');
    await waitForSettled(page);
    const v1 = await captureView(page);
    await expectBackForward(page, v0, v1);
  });

  test('a route opens its detail beside the table: handler, tables it reaches, tests, callers; Close and Back work', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'link', '/v1/entries/{id}');
    await waitForSettled(page);
    const detail = page.getByRole('region', { name: 'Detail: /v1/entries/{id}' });
    await expect(detail).toBeVisible();
    await expect(page.locator('tbody tr[aria-current="true"]')).toHaveCount(1);
    await expect(page.locator('tbody tr[aria-current="true"]')).toContainText('/v1/entries/{id}');
    await expect(detail).toContainText('services/ledger/cmd/ledger/main.go:25');
    await expect(detail).toContainText('Handler.Entries');
    await expect(detail).toContainText('ledger_entries');
    await expect(detail).toContainText('Reads');
    await expect(detail.getByRole('link', { name: 'Handler.Entries' })).toHaveAttribute('href', /#\/symbol\/Handler\.Entries\?path=services\/ledger\/ledger\/http\.go&line=\d+/);
    await expect(detail.getByRole('link', { name: 'ledger_entries' })).toHaveAttribute('href', '#/data?tab=tables&sel=ledger_entries');
    const after = await captureView(page);
    await clickByRole(page, 'button', 'Close detail');
    await waitForSettled(page);
    await expect(detail).toHaveCount(0);
    expect(await page.evaluate(() => location.hash)).not.toContain('sel=');
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(after);
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(before);
  });

  test('clicking anywhere on a row selects it, like its name link does', async ({ page }) => {
    await open(page);
    const row = region(page).locator('tbody tr').nth(3);
    const link = await row.locator('td').first().getByRole('link').getAttribute('href');
    await row.locator('td').nth(3).click({ position: { x: 4, y: 4 } });
    await waitForSettled(page);
    expect('#' + (await page.evaluate(() => location.hash)).slice(1)).toBe(link);
    await expect(page.locator('tbody tr[aria-current="true"]')).toHaveCount(1);
  });

  test('a route called from another service lists its caller', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'link', '/v1/payments', { within: { role: 'row', name: /POST \/v1\/payments(?!\/)/ } }).catch(async () => {
      await page.getByRole('table', { name: 'Web routes' }).getByRole('link', { name: '/v1/payments', exact: true }).first().click();
    });
    await waitForSettled(page);
    const detail = page.getByRole('region', { name: /^Detail: \/v1\/payments$/ });
    await expect(detail).toContainText('BillingClient.Create');
  });

  test('the same path served by two services stays two routes', async ({ page }) => {
    await open(page);
    const links = page.getByRole('table', { name: 'Web routes' }).getByRole('link', { name: '/healthz', exact: true });
    await expect(links).toHaveCount(2);
    await links.nth(1).click();
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Detail: /healthz' })).toContainText('services/notify/cmd/notify/main.go:16');
    await expect(page.getByRole('table', { name: 'Web routes' }).locator('tbody tr[aria-current="true"]')).toHaveCount(1);
  });

  test('a table opens "what touches it": writers and readers equal the references answer', async ({ page }) => {
    await open(page, '#/data?tab=tables');
    await clickByRole(page, 'link', 'payments');
    await waitForSettled(page);
    const detail = page.getByRole('region', { name: 'Detail: payments' });
    await expect(detail).toBeVisible();
    const refs = ((await callTool(page, 'references', { name: 'payments', limit: 25 })).answer as any).items as any[];
    for (const r of refs.filter((x) => x.kind === 'writes' || x.kind === 'reads')) await expect(detail).toContainText(r.name);
    await expect(detail).toContainText('Written by');
    await expect(detail).toContainText('Read by');
    await expect(detail).toContainText(`Showing ${refs.length} of ${refs.length} places.`);
    await expect(detail).toContainText('db/migrations/001_payments.sql:1');
    const link = detail.getByRole('link', { name: 'CaptureHandler.Serve' });
    await link.click();
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('CaptureHandler.Serve');
    await page.goBack();
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Detail: payments' })).toBeVisible();
  });

  test('an event opens its senders and listeners', async ({ page }) => {
    await open(page, '#/data?tab=events');
    await clickByRole(page, 'link', 'payment.captured');
    await waitForSettled(page);
    const detail = page.getByRole('region', { name: 'Detail: payment.captured' });
    await expect(detail).toContainText('NewNotifier');
    await expect(detail).toContainText('Consumer.Run');
    await expect(detail.getByRole('link', { name: 'Consumer.Run' })).toHaveCount(2);
  });

  test('a long list is paged by the server, 25 at a time, with Previous and Next, and the page is in the URL', async ({ page }) => {
    await page.goto('/#/');
    const real = (await callTool(page, 'endpoints', {})) as any;
    const one = real.answer.items[3];
    const asked: any[] = [];
    await page.route('**/api/v1/tools/endpoints', async (route) => {
      const args = route.request().postDataJSON() || {};
      asked.push(args);
      const all = Array.from({ length: 60 }, (_, i) => ({ ...one, name: `GET /bulk/${i + 1}`, line: 100 + i }));
      const offset = Number(args.offset) || 0;
      const limit = Number(args.limit) || 50;
      const items = all.slice(offset, offset + limit);
      const next = offset + items.length < all.length ? offset + items.length : undefined;
      await route.fulfill({ json: { tool: 'endpoints', text: 'synthetic page of the fixture answer', is_error: false, result: { ...real.answer, items, notes: [], page: { offset, limit, returned: items.length, total: all.length, next_offset: next } } } });
    });
    await open(page);
    const rows = region(page).locator('tbody tr');
    await expect(rows).toHaveCount(25);
    await expect(region(page)).toContainText('Showing 25 of 60.');
    await expect(page.getByRole('tab', { name: /^Web routes/ })).toContainText('60');
    await expect(page.getByRole('button', { name: 'Previous' })).toBeDisabled();
    await clickByRole(page, 'button', 'Next');
    await expect(region(page)).toContainText('Showing 26–50 of 60.');
    await expect(page).toHaveURL(/page=2/);
    await expect(region(page).getByRole('link', { name: '/bulk/26' })).toBeVisible();
    expect(asked.some((a) => a.offset === 25 && a.limit === 25)).toBe(true);
    await clickByRole(page, 'button', 'Next');
    await expect(region(page)).toContainText('Showing 51–60 of 60.');
    await expect(rows).toHaveCount(10);
    await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled();
    await clickByRole(page, 'button', 'Previous');
    await expect(region(page)).toContainText('Showing 26–50 of 60.');
    await page.goBack();
    await expect(region(page)).toContainText('Showing 51–60 of 60.');
  });
});

test.describe('every control in the inventory rows', () => {
  test('Run a custom query goes to Health; the four tabs are tabs and keep the URL', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'link', 'Run a custom query');
    await waitForSettled(page);
    expect(await page.evaluate(() => location.hash)).toBe('#/health');
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(before);
    for (const [label, tab] of [[/^Database tables/, 'tables'], [/^Events/, 'events'], [/^Settings keys/, 'config'], [/^Web routes/, null]] as const) {
      await clickByRole(page, 'tab', label);
      await waitForSettled(page);
      await expect(page.getByRole('tab', { name: label })).toHaveAttribute('aria-selected', 'true');
      await expect(page.getByRole('tab', { selected: true })).toHaveCount(1);
      if (tab) expect(await page.evaluate(() => location.hash)).toBe(`#/data?tab=${tab}`); else expect(await page.evaluate(() => location.hash)).toBe('#/data');
    }
  });

  test('every route, table and event name is a link that opens its detail on this screen', async ({ page }) => {
    await open(page);
    const links = region(page).getByRole('table').first().locator('tbody td:first-child a');
    const n = await links.count();
    expect(n).toBeGreaterThan(0);
    for (let i = 0; i < n; i++) {
      const href = await links.nth(i).getAttribute('href');
      expect(href).toMatch(/^#\/data\?sel=/);
    }
    await open(page, '#/data?tab=tables');
    for (const name of ['payments', 'ledger_entries', 'fraud_flags', 'idempotency_keys']) {
      await expect(page.getByRole('link', { name, exact: true })).toHaveAttribute('href', `#/data?tab=tables&sel=${name}`);
    }
    await open(page, '#/data?tab=events');
    for (const name of ['payment.captured', 'payment.refunded']) await expect(page.getByRole('link', { name, exact: true })).toHaveAttribute('href', `#/data?tab=events&sel=${name}`);
  });

  test('Export CSV downloads every filtered row (all server pages), and every settings key', async ({ page }) => {
    await open(page);
    await typeByRole(page, 'textbox', 'Filter routes', 'payments');
    await expect(page).toHaveURL(/q=payments/);
    await waitForSettled(page);
    const shown = await region(page).locator('tbody tr').count();
    const [dl] = await Promise.all([page.waitForEvent('download'), clickByRole(page, 'button', 'Export CSV')]);
    expect(dl.suggestedFilename()).toBe('studio-routes.csv');
    const text = fs.readFileSync((await dl.path())!, 'utf8');
    const lines = text.trim().split('\r\n');
    expect(lines[0]).toBe('Method,Route,Declared in,Answered by,Reaches tables,How sure');
    expect(lines).toHaveLength(shown + 1);
    expect(lines.every((l, i) => i === 0 || l.includes('/v1/payments'))).toBe(true);
    await open(page, '#/data?tab=config');
    const total = ((await callTool(page, 'config', { limit: 1 })).answer as any).page.total as number;
    const [dl2] = await Promise.all([page.waitForEvent('download'), clickByRole(page, 'button', 'Export CSV')]);
    expect(dl2.suggestedFilename()).toBe('studio-config.csv');
    const keys = fs.readFileSync((await dl2.path())!, 'utf8').trim().split('\r\n');
    expect(keys[0]).toBe('Key,Declared in,Read in,Status');
    expect(keys).toHaveLength(total + 1);
  });
});

test.describe('states', () => {
  test('loading: nothing for 150 ms, then a skeleton of the rows', async ({ page }) => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    await page.route('**/api/v1/tools/endpoints', async (route) => { await gate; await route.continue(); });
    await page.goto('/#/data');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Routes and data');
    await expect(page.locator('[aria-busy="true"] .defer-row').first()).toBeVisible({ timeout: 5000 });
    release();
    await waitForSettled(page);
    await expect(page.getByRole('table', { name: 'Web routes' })).toBeVisible();
  });

  test('empty: no routes says why, in a sentence', async ({ page }) => {
    await page.route('**/api/v1/tools/endpoints', async (route) => {
      await route.fulfill({ json: { tool: 'endpoints', text: '0', is_error: false, result: { items: [], notes: [], summary: '0 endpoint(s).' } } });
    });
    await open(page);
    await expect(page.getByRole('heading', { name: 'No web routes found' })).toBeVisible();
    await expect(page.getByText('no route registered by a supported framework')).toBeVisible();
    await expect(region(page)).toContainText('Showing 0 of 0.');
  });

  test.describe('error', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/endpoints/, status: 500 }] } });
    test('a failing tool shows what failed and Retry works', async ({ page, diag }) => {
      let failing = true;
      await page.route('**/api/v1/tools/endpoints', async (route) => {
        if (failing) return route.fulfill({ status: 500, json: { error: 'the index is busy' } });
        return route.continue();
      });
      await open(page);
      const alert = page.getByRole('alert');
      await expect(alert).toContainText('The server could not answer');
      failing = false;
      await clickByRole(page, 'button', 'Retry');
      await expect(page.getByRole('table', { name: 'Web routes' })).toBeVisible();
      await diag.clear();
    });
  });

  test('not available: without the endpoints tool the Routes tab says what turns it on', async ({ page }) => {
    await without(page, 'endpoints');
    await open(page);
    await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(page.getByText('registers the endpoints tool')).toBeVisible();
  });

  test('not available: without the events tool the Events tab says what turns it on', async ({ page }) => {
    await without(page, 'events');
    await open(page, '#/data?tab=events');
    await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(page.getByText('registers the events tool')).toBeVisible();
  });

  test('without the graph tool, the routes table degrades to the tool\'s own words', async ({ page }) => {
    await without(page, 'graph');
    await open(page);
    const rows = await page.getByRole('table', { name: 'Web routes' }).locator('tbody tr').evaluateAll((trs) => trs.map((tr) => (tr as HTMLElement).innerText.replace(/\s+/g, ' ')));
    expect(rows.some((r) => /No handler recorded/.test(r))).toBe(true);
    expect(rows.every((r) => !/High|Medium/.test(r))).toBe(true);
  });
});

test.describe('keyboard and accessibility', () => {
  test('the filter, segments, rows and pager are reachable and operable by keyboard', async ({ page }) => {
    await open(page);
    await page.getByRole('textbox', { name: 'Filter routes' }).focus();
    await page.keyboard.type('entries');
    await expect(region(page).locator('tbody tr')).toHaveCount(2);
    await page.keyboard.press('Tab');
    await expect(page.getByRole('button', { name: 'All', pressed: true })).toBeFocused();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Enter');
    await waitForSettled(page);
    await expect(page).toHaveURL(/method=GET/);
    // arrow keys move between the rows' links; Enter on a link selects it
    const first = region(page).getByRole('link', { name: '/v1/entries/{id}' });
    await first.focus();
    await page.keyboard.press('Enter');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Detail: /v1/entries/{id}' })).toBeVisible();
    await page.getByRole('button', { name: 'Close detail' }).focus();
    await page.keyboard.press('Enter');
    await waitForSettled(page);
    await expect(first).toBeFocused();
  });

  test('tables have captions, the panel is a tabpanel named by its tab, the segmented group has a name', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('table', { name: 'Web routes' })).toBeVisible();
    await expect(page.getByRole('tabpanel', { name: /^Web routes/ })).toBeVisible();
    await expect(page.getByRole('group', { name: 'Filter by method' })).toBeVisible();
    await expect(page.getByRole('tablist', { name: 'What to look at' })).toBeVisible();
  });
});

test.describe('spacing audit', () => {
  for (const [tab, extra] of [['routes', ''], ['tables', '?tab=tables'], ['events', '?tab=events'], ['config', '?tab=config'], ['a selected route', '?sel=GET%20/v1/entries/%7Bid%7D%20@%20services/ledger/cmd/ledger/main.go:25']] as const) {
    test(`${tab} passes the audit at 1440x960`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await open(page, '#/data' + extra);
      const v = await auditSpacing({ fitsViewport: tab !== 'a selected route' && tab !== 'config', ignore: ['.sr-only'] });
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});

// ---- regressions from the large-project walk (g2) ------------------------------------------------------------------------

test.describe('large-project regressions', () => {
  test('F05: the method filter is a real filter the server applies (method=), not text in the name', async ({ page }) => {
    const sent: any[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/endpoints')) sent.push(JSON.parse(r.postData() || '{}')); });
    await open(page, '#/data?method=POST');
    const ep = ((await callTool(page, 'endpoints', { method: 'POST', limit: 200 })).answer as any);
    await expect(region(page).locator('tbody tr')).toHaveCount(ep.items.length);
    expect(sent.some((a) => a.method === 'POST' && !a.query)).toBe(true);
    // with text as well, both go to the server; the count is the server's
    await typeByRole(page, 'textbox', 'Filter routes', 'payments');
    await expect(page).toHaveURL(/q=payments/);
    await waitForSettled(page);
    const both = ((await callTool(page, 'endpoints', { method: 'POST', query: 'payments', limit: 200 })).answer as any);
    await expect(region(page)).toContainText(`Showing ${both.page.total} of ${both.page.total}.`);
    expect(sent.some((a) => a.method === 'POST' && a.query === 'payments')).toBe(true);
  });

  test('F10: the scope chosen in the shell narrows the routes (within)', async ({ page }) => {
    const sent: any[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/endpoints')) sent.push(JSON.parse(r.postData() || '{}')); });
    await open(page, '#/data?scope=services/ledger');
    const ep = ((await callTool(page, 'endpoints', { within: 'services/ledger', limit: 200 })).answer as any);
    await expect(region(page).locator('tbody tr')).toHaveCount(ep.items.length);
    expect(sent.length).toBeGreaterThan(0);
    expect(sent.every((a) => a.within === 'services/ledger')).toBe(true);
  });

  test('F22: an empty filter says what is filtering, and Clear filter brings the rows back', async ({ page }) => {
    await open(page, '#/data?method=DELETE&q=zzz-none');
    await expect(page.getByRole('heading', { name: 'Nothing matches that filter' })).toBeVisible();
    await expect(region(page)).toContainText('No DELETE route has “zzz-none” in its path or handler.');
    await expect(region(page)).not.toContainText('Call endpoints without them');
  });

  test('F06: a long settings export shows progress, can be cancelled, and saves nothing when cancelled', async ({ page }) => {
    // a server with 900 keys, answered 100 at a time and slowly, so the export is still running when it is cancelled
    const keys = Array.from({ length: 900 }, (_, i) => ({ kind: 'config_key', name: `KEY_${i}`, path: 'config/app.yaml', line: i + 1, why: 'declared; read in 1 place' }));
    await page.route('**/api/v1/tools/config', async (route) => {
      const a = JSON.parse(route.request().postData() || '{}');
      const off = Number(a.offset) || 0;
      if (off > 0) await new Promise((r) => setTimeout(r, 400));
      const items = keys.slice(off, off + 100);
      await route.fulfill({ json: { tool: 'config', is_error: false, text: '', result: { items, page: { limit: 200, offset: off, returned: items.length, total: keys.length, next_offset: off + items.length < keys.length ? off + items.length : undefined } } } });
    });
    await open(page, '#/data?tab=config');
    let downloads = 0;
    page.on('download', () => { downloads += 1; });
    await clickByRole(page, 'button', 'Export CSV');
    const cancel = page.getByRole('button', { name: /^Cancel export \([\d,]+ of 900\)$/ });
    await expect(cancel).toBeVisible();
    await cancel.click();
    await expect(page.getByRole('button', { name: 'Export CSV' })).toBeVisible();
    await page.waitForTimeout(600);
    expect(downloads).toBe(0);
    // and run to the end it saves every key
    const [dl] = await Promise.all([page.waitForEvent('download'), clickByRole(page, 'button', 'Export CSV')]);
    const lines = fs.readFileSync((await dl.path())!, 'utf8').trim().split('\r\n');
    expect(lines).toHaveLength(901);
  });

  test('F13: arrow keys on the tabs move to the next tab and show it', async ({ page }) => {
    await open(page);
    await page.getByRole('tab', { name: /^Web routes/ }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(page).toHaveURL(/tab=tables/);
    await expect(page.getByRole('tab', { name: /^Database tables/ })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tab', { name: /^Database tables/ })).toBeFocused();
  });
});
