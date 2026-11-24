// Services map (#/services?link=). The fixture workspace configures no estate, so on the real server the estate tool is
// not registered: the screen explains how to configure one and draws the workspace's own services from its routes.
// The estate map is exercised with the real `estate` answer for the fixture's services indexed as separate repositories.

import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { callTool } from '../audits/read-verify';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';

/** Every link in the main area leads somewhere: its address is a Studio route, and clicking it lands there. */
async function expectNoDeadLinks(page: Page, min = 1): Promise<number> {
  const hrefs = [...new Set(await page.locator('#main a[href]').evaluateAll((els) => els.map((e) => e.getAttribute('href') as string)))];
  expect(hrefs.length).toBeGreaterThanOrEqual(min);
  const here = await page.evaluate(() => location.hash);
  for (const href of hrefs) {
    expect(href, 'a link must be a Studio route').toMatch(/^#\//);
    await page.goto(new URL('/' + here, page.url()).toString());
    await waitForSettled(page);
    await page.locator('#main a[href="' + href.replace(/"/g, '\\"') + '"]').first().click();
    await expect.poll(() => page.evaluate(() => decodeURIComponent(location.hash)), { message: 'clicking ' + href }).toBe(decodeURIComponent(href));
  }
  return hrefs.length;
}


const ESTATE = {
  index_revision: 0, index_status: 'estate',
  items: [
    { confidence: 'high', fqn: 'billing-web -> checkout-api POST /v1/payments', kind: 'http_link', line: 8, name: 'billing-web:Create', path: 'src/clients/payments.ts', source: 'heuristic', why: 'billing-web Create calls POST /v1/payments; answered in checkout-api by checkout-api:Serve (internal/api/routes.go:20); literal_path match' },
    { confidence: 'low', fqn: 'billing-web -> checkout-api GET /v1/payments/{id}', kind: 'http_link', line: 17, name: 'billing-web:Get', path: 'src/clients/payments.ts', source: 'heuristic', why: 'billing-web Get calls GET /v1/payments/; answered in checkout-api by checkout-api:Serve (internal/api/routes.go:21); literal_prefix match' },
    { confidence: 'high', fqn: 'checkout-api -> ledger:New', kind: 'go_function_link', line: 37, name: 'checkout-api:main', path: 'cmd/checkout-api/main.go', source: 'go-module', why: 'function calls ledger.New, linked to ledger:New (function) at ledger/post.go:24 through module example.com/payments-platform/services/ledger' },
    { confidence: 'high', fqn: 'checkout-api -> ledger:Ledger.Post', kind: 'go_method_link', line: 70, name: 'checkout-api:PaymentService.Capture', path: 'internal/payments/service.go', source: 'go-module', why: 'method calls (ledger.Ledger).Post, linked to ledger:Ledger.Post (method) at ledger/post.go:27 through module example.com/payments-platform/services/ledger' },
    { confidence: 'high', kind: 'shared_table', name: 'ledger,risk-engine:fraud_flags', source: 'heuristic', why: 'touched by ledger, risk-engine; written by risk-engine; read by ledger; no member of this system declares this table; every one of them merely queries it' },
    { confidence: 'high', kind: 'shared_table', name: 'checkout-api,risk-engine:payments', source: 'heuristic', why: 'touched by checkout-api, risk-engine; written by checkout-api; read by checkout-api, risk-engine; no member of this system declares this table; every one of them merely queries it' },
  ],
  notes: [
    'member billing-web: no commit was recorded for this run, so which revision of this repository the report describes cannot be stated',
    'member ledger: no commit was recorded for this run, so which revision of this repository the report describes cannot be stated',
    'This is a LOWER BOUND. Only what the members\' indexes recorded is joined.',
  ],
  page: { limit: 200, offset: 0, returned: 6, total: 6 },
  summary: 'Estate of 5 member(s), 5 readable: 2 HTTP route link(s), 5 Go function or method link(s), 2 table(s) touched by more than one member.',
};

async function serve(page: Page, answers: Record<string, unknown>, opts: { hide?: string[] } = {}): Promise<{ calls: Record<string, number> }> {
  const calls: Record<string, number> = {};
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const r = await route.fetch();
    const j = await r.json();
    const tools = new Set<string>(j.tools.filter((t: string) => !(opts.hide || []).includes(t)));
    for (const k of Object.keys(answers)) tools.add(k);
    await route.fulfill({ response: r, json: { ...j, tools: [...tools] } });
  });
  for (const [name, body] of Object.entries(answers)) {
    await page.route(`**/api/v1/tools/${name}`, (route) => {
      calls[name] = (calls[name] || 0) + 1;
      if (body instanceof Error) return route.fulfill({ status: 500, json: { error: 'boom' } });
      return route.fulfill({ json: { tool: name, text: 'mock', result: body, is_error: false } });
    });
  }
  return { calls };
}

const inspector = (page: Page) => page.getByRole('complementary', { name: 'Selected link' });

test.describe('no estate configured (the real fixture)', () => {
  test('says so, shows how to configure one, and draws the workspace’s own services', async ({ page }) => {
    await page.goto('/#/services');
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'Services map');
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    await expect(inspector(page).getByRole('heading', { name: 'No estate is configured' })).toBeVisible();
    await expect(inspector(page).getByText('graphlume.system.yml', { exact: false }).first()).toBeVisible();
    await expect(page.getByRole('region', { name: 'Estate file example' })).toBeVisible();

    // read verification: one node per service folder, with the route counts of the endpoints tool
    const { answer } = await callTool(page, 'endpoints', {});
    const items = (answer as { items: { path: string }[] }).items;
    const byService = new Map<string, number>();
    for (const i of items) { const m = /^(services\/[^/]+)\//.exec(i.path); if (m) byService.set(m[1], (byService.get(m[1]) || 0) + 1); }
    expect(byService.size).toBeGreaterThan(1);
    for (const [folder, n] of byService) {
      const name = folder.split('/').pop() as string;
      const node = page.getByRole('link', { name: new RegExp(`^${name}, ${n} routes?\\.`) });
      await expect(node, `${name} should show ${n} routes`).toBeVisible();
      await expect(node).toHaveAttribute('href', `#/graph?lens=folders&focus=${folder}`);
    }
    await expect(page.getByText(`${byService.size} services with ${items.length} routes`)).toBeVisible();
  });

  test('a service opens the graph on its folder, and Back returns', async ({ page }) => {
    await page.goto('/#/services');
    await waitForSettled(page);
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    const before = await captureView(page);
    await page.getByRole('link', { name: /^ledger, \d+ routes?\./ }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/graph?lens=folders&focus=services/ledger');
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(before);
  });

  test('every link on the screen leads somewhere', async ({ page }) => {
    await page.goto('/#/services');
    await waitForSettled(page);
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    await expectNoDeadLinks(page, 4);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto('/#/services');
    await waitForSettled(page);
    const v = (await auditSpacing({ fitsViewport: true })).filter((x) => !/\.sr-only$/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });
});

test.describe('an estate (served from the real estate answer)', () => {
  test('draws the members and links, and selects the first link by default', async ({ page }) => {
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByText('4 services and 4 links (2 call links, 2 shared tables).')).toBeVisible();
    await expect(page.getByRole('link', { name: 'billing-web to checkout-api: 2 links, weakest confidence low' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'checkout-api to ledger: 2 links, weakest confidence high' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'fraud_flags is shared by ledger, risk-engine' })).toBeVisible();
    const side = inspector(page);
    await expect(side.getByText('billing-web → checkout-api', { exact: true }).first()).toBeVisible();
    await expect(side.getByText('Weak match', { exact: true })).toBeVisible();
    await expect(side.getByText('billing-web makes 2 HTTP calls that checkout-api answers.')).toBeVisible();
    // evidence: the call and the route of each link, exactly as the answer gives them
    await expect(side.getByText('src/clients/payments.ts:8')).toBeVisible();
    await expect(side.getByText('internal/api/routes.go:20')).toBeVisible();
    await expect(side.getByText('POST /v1/payments', { exact: true })).toBeVisible();
    // the summary and the notes of the estate are on screen word for word
    await expect(side.getByText(ESTATE.summary)).toBeVisible();
    await expect(side.getByText(ESTATE.notes[2])).toBeVisible();
    // members that share a note are listed once
    await expect(side.getByText('billing-web, ledger', { exact: true })).toBeVisible();
    await expect(side.getByText('checkout-api, risk-engine', { exact: true })).toBeVisible();
  });

  test('choosing a line changes the URL and the inspector; Back and Forward restore each view', async ({ page }) => {
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    const before = await captureView(page);
    await page.getByRole('link', { name: 'fraud_flags is shared by ledger, risk-engine' }).click();
    await waitForSettled(page);
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/services?link=table:fraud_flags');
    const side = inspector(page);
    await expect(side.getByText('Shared table', { exact: true }).first()).toBeVisible();
    await expect(side.getByText('Written by risk-engine. Read by ledger.')).toBeVisible();
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('every link is also in the All links list, reachable by keyboard', async ({ page }) => {
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    const list = inspector(page).getByRole('link', { name: /^checkout-api → ledger/ });
    await list.focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/services?link=checkout-api~ledger');
    await expect(inspector(page).getByText('checkout-api makes 2 Go calls into code that ledger defines.')).toBeVisible();
    await expect(inspector(page).getByText('PaymentService.Capture → Ledger.Post')).toBeVisible();
  });

  test('the three views filter the map and live in the URL', async ({ page }) => {
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    const group = page.getByRole('group', { name: 'What to draw' });
    await group.getByRole('link', { name: 'Shared tables only' }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/services?show=tables');
    await expect(page.getByRole('link', { name: /^billing-web to checkout-api/ })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'payments is shared by checkout-api, risk-engine' })).toBeVisible();
    await group.getByRole('link', { name: 'Calls only' }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/services?show=calls');
    await expect(page.getByRole('link', { name: 'fraud_flags is shared by ledger, risk-engine' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'checkout-api to ledger: 2 links, weakest confidence high' })).toBeVisible();
  });

  test('Refresh links asks the estate again, and the next actions are links', async ({ page }) => {
    const { calls } = await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    expect(calls.estate).toBe(1);
    await page.getByRole('button', { name: 'Refresh links' }).click();
    await expect.poll(() => calls.estate).toBe(2);
    await waitForSettled(page);
    await expect(page.getByRole('link', { name: 'Build context pack' })).toHaveAttribute('href', '#/pack?symbol=Create');
    await expect(page.getByRole('link', { name: 'Show on graph' })).toHaveAttribute('href', '#/graph?sel=Create');
  });

  test('every link on the screen leads somewhere', async ({ page }) => {
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 8);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await serve(page, { estate: ESTATE });
    await page.goto('/#/services');
    await waitForSettled(page);
    const v = (await auditSpacing({ fitsViewport: true })).filter((x) => !/\.sr-only$/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });

  test('an estate with no links says what that does and does not mean', async ({ page }) => {
    await serve(page, { estate: { ...ESTATE, items: [], page: { limit: 200, offset: 0, returned: 0, total: 0 }, notes: [] } });
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'No links between these services' })).toBeVisible();
    await expect(page.getByText('This is a lower bound')).toBeVisible();
  });
});

test.describe('states', () => {
  test('with neither estate nor endpoints the screen says Not available', async ({ page }) => {
    await serve(page, {}, { hide: ['estate', 'endpoints'] });
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
  });

  test('a slow estate shows a skeleton, then the map', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const r = await route.fetch();
      const j = await r.json();
      await route.fulfill({ response: r, json: { ...j, tools: [...new Set([...j.tools, 'estate'])] } });
    });
    await page.route('**/api/v1/tools/estate', async (route) => {
      await new Promise((r) => setTimeout(r, 700));
      await route.fulfill({ json: { tool: 'estate', text: 'mock', result: ESTATE, is_error: false } });
    });
    await page.goto('/#/services');
    await expect(page.getByText('Loading the services map')).toBeAttached();
    await expect(page.getByRole('link', { name: /^billing-web to checkout-api/ })).toBeVisible();
  });
});

test.describe('a failing estate', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/estate/, status: 500 }] } });
  test('shows what failed, in words, with Retry', async ({ page }) => {
    await serve(page, { estate: new Error('boom') });
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
    await expect(page.getByText('The server could not answer')).toBeVisible();
  });
});

// ---- regressions from the large-project walk (G4) ------------------------------------------------------------------------

test.describe('the workspace map reads every route', () => {
  test('G4-F1: routes past the first page are read and counted once, with one no-handler figure', async ({ page }) => {
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    // a server whose answers carry 150 rows of 330: the screen must ask for the rest
    const all = Array.from({ length: 330 }, (_, i) => ({ kind: 'endpoint', name: `GET /r${i}`, path: `svc${i % 3}/api/routes.go`, line: i + 1, why: i % 10 === 0 ? 'no handler recorded: the route is real, but the framework\'s syntax did not name the function' : 'handler: H' }));
    const offsets: number[] = [];
    await page.route('**/api/v1/tools/endpoints', async (route) => {
      const a = JSON.parse(route.request().postData() || '{}');
      const off = Number(a.offset) || 0;
      offsets.push(off);
      const items = all.slice(off, off + 150);
      await route.fulfill({ json: { tool: 'endpoints', is_error: false, text: '', result: { items, page: { limit: 200, offset: off, returned: items.length, total: all.length }, notes: ['33 endpoint(s) have no handler recorded.'] } } });
    });
    await page.goto('/#/services');
    await waitForSettled(page);
    expect([...offsets].sort((a, b) => a - b)).toEqual([0, 150, 300]);
    await expect(page.getByText('3 services with 330 routes (33 without a handler)')).toBeVisible();
    await expect(page.getByText('endpoint(s) have no handler recorded')).toHaveCount(0);
    await expect(page.getByRole('link', { name: /^svc0, 110 routes\./ })).toBeVisible();
  });

  test('G4-F13: a workspace with no routes explains why and offers the next step', async ({ page }) => {
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    await page.route('**/api/v1/tools/endpoints', (route) => route.fulfill({ json: { tool: 'endpoints', is_error: false, text: '', result: { items: [], page: { limit: 200, offset: 0, returned: 0, total: 0 }, notes: [] } } }));
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'No services found in this workspace' })).toBeVisible();
    await page.getByRole('link', { name: 'Open routes and data' }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/data');
  });
});

test.describe('a failing endpoints answer', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/endpoints/, status: 500 }] } });
  test('G4-F12: the error keeps the screen heading', async ({ page }) => {
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    test.skip(caps.tools.includes('estate'), 'this server has an estate configured');
    await page.route('**/api/v1/tools/endpoints', (route) => route.fulfill({ status: 500, json: { is_error: true, text: 'boom' } }));
    await page.goto('/#/services');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 2, name: 'Services map' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
  });
});
