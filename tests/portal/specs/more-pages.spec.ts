import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import type { Page } from '@playwright/test';

/* Contracts, Languages, Notes, Stack Trace, Commands and the search over every
   attached project: where they are reached from, and what each says when there
   is nothing, when there is more, and when the question could not be answered. */

const only = (page: Page, width: number) =>
  test.skip(page.viewportSize()!.width !== width, 'behaviour does not depend on width');

const json = (page: Page, url: string, body: unknown, status = 200) =>
  page.route(url, (r) => r.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) }));

/* A tool that answered, but with a failure: the call itself does not throw. */
const toolFails = (page: Page, tool: string) => json(page, `**/api/v1/tools/${tool}`,
  { schema_version: 1, tool, text: 'the index is being rebuilt', result: null, is_error: true });

const view = (page: Page) => page.locator('#view');

test('the sidebar and the ⌘K list lead to every page that used to need its address', async ({ page }) => {
  only(page, 1440);
  await open(page, 'home');
  for (const [name, route, heading] of [
    ['Contracts', 'contracts', 'Contracts'], ['Notes', 'notes', 'Notes'], ['Indexes', 'indexes', 'Indexes'],
    ['Settings', 'settings', 'Settings'], ['Commands', 'commands', 'Commands'],
  ]) {
    const link = page.locator(`.side a[data-section="${route}"]`);
    await expect(link.locator('.n')).toHaveText(name);
    await link.click();
    await expect(page).toHaveURL(new RegExp(`#/${route}$`));
    await expect(page.getByRole('heading', { level: 1 })).toContainText(heading);
    await expect(link).toHaveAttribute('aria-current', 'page');
  }
  for (const [word, route] of [['invariants', 'invariants'], ['config', 'config'], ['indexes on', 'indexes'],
    ['languages', 'languages'], ['stack trace', 'trace'], ['lessons', 'notes'], ['breaking', 'contracts'], ['what each one', 'commands']]) {
    await page.locator('#q').fill(word);
    await expect(page.locator(`#jump .jump-item[href="#/${route}"], #jump .jump-item[data-href="#/${route}"]`).first()).toBeVisible();
  }
});

test('Commands lists what only a shell has, says when to use it, and copies it', async ({ page, context }) => {
  only(page, 1440);
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await open(page, 'commands');
  const row = (usage: string) => view(page).locator('.cmd-row').filter({ has: page.locator('.cmd code', { hasText: new RegExp(`^graphlume ${usage}( |$)`) }) });
  for (const name of ['guard', 'verify', 'lock', 'edge', 'docs-check', 'coverage', 'du', 'gc', 'snapshot', 'wiki', 'ui export']) {
    await expect(row(name).first(), name).toBeVisible();
    await expect(row(name).first().locator('.why').first(), `${name} says when`).not.toBeEmpty();
  }
  await page.getByLabel('Filter the commands').fill('disk space');
  await expect(view(page).locator('.cmd-row')).toHaveCount(1);
  await row('du').getByRole('button', { name: 'Copy' }).first().click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('graphlume du');
  await page.getByLabel('Filter the commands').fill('impact');
  await expect(view(page).getByRole('link', { name: 'PR Blast Radius' }).first()).toHaveAttribute('href', '#/impact');
  await page.getByLabel('Filter the commands').fill('nosuchthing');
  await expect(view(page)).toContainText('No command matches');
});

test('Commands says it could not load, and Retry asks again', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/commands', { error: { code: 'internal', message: 'something broke' } }, 500);
  await open(page, 'commands');
  await expect(view(page)).toContainText('The commands could not be loaded');
  await expect(view(page)).toContainText('something broke');
  await page.unroute('**/api/v1/commands');
  await page.getByRole('button', { name: 'Retry' }).click();
  await expect(view(page).locator('.cmd-row').first()).toBeVisible();
});

test('Contracts asks for a revision, and a refusal says how to index it', async ({ page }) => {
  only(page, 1440);
  await open(page, 'contracts');
  await expect(view(page)).toContainText('Name the revision to compare against');
  await page.getByLabel('The revision to compare against').fill('nosuch');
  await page.getByRole('button', { name: 'Compare' }).click();
  await expect(page).toHaveURL(/#\/contracts\?base=nosuch$/);
  await expect(view(page)).toContainText('This index cannot be compared with nosuch');
  await expect(view(page)).toContainText('is not a revision of this repository');
  await expect(view(page)).toContainText('--base-index ../at-base/.graphlume/index.db');
  await expect(view(page)).not.toContainText('No contract change');
});

test('Contracts lists the changes worst first with who still depends on each', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/reports/compat*', {
    verdict: 'BREAKING', breaking: 1, risky: 0, safe: 1, notes: ['big.sql was not compared: it is larger than 1 bytes'],
    changes: [
      { rule: 'r', verdict: 'BREAKING', subject: 'pay.Refund <b>field 3</b>', message: 'the field is gone', path: 'proto/pay.proto', line: 9, readers: ['svc/mail.go:SendWelcome'], readers_omitted: 4 },
      { rule: 'r', verdict: 'SAFE', subject: 'pay.Refund field 4', message: 'a new field' },
    ],
  });
  await open(page, 'contracts?base=main');
  await expect(view(page).locator('tbody tr')).toHaveCount(2);
  const first = view(page).locator('tbody tr').first();
  await expect(first).toContainText('Breaking');
  await expect(first).toContainText('pay.Refund <b>field 3</b>');
  await expect(first.getByRole('link', { name: 'SendWelcome' })).toHaveAttribute('href', '#/s/SendWelcome?path=svc%2Fmail.go');
  await expect(first).toContainText('and 4 more');
  await expect(view(page)).toContainText('big.sql was not compared');
});

test('a tool that failed is never shown as nothing found', async ({ page }) => {
  only(page, 1440);
  for (const [tool, route] of [['deprecated', 'contracts?tab=deprecated'], ['lessons', 'notes?tab=lessons'],
    ['adr', 'notes?tab=decisions'], ['coverage', 'languages']]) {
    await toolFails(page, tool);
    await open(page, route);
    await expect(view(page), tool).toContainText('This question could not be answered');
    await expect(view(page), tool).not.toContainText(/No lessons yet|No decision records found|Nothing found/);
  }
});

test('the deprecated list says when it was cut short', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/tools/deprecated', { schema_version: 1, tool: 'deprecated', text: '', is_error: false, result: {
    index_revision: 1, index_status: 'ready', summary: '120 deprecated definition(s); 3 remaining caller(s) in the index. Showing 100.',
    truncated: true, truncated_reason: 'showing 100 of 120',
    items: [{ kind: 'function', name: 'OldPay', path: 'a.go', line: 3, why: 'marked deprecated; 1 caller(s): use Pay' }, { kind: 'function', name: 'Refund', path: 'b.go', line: 8, confidence: 'exact', why: 'calls deprecated OldPay' }],
  } });
  await open(page, 'contracts?tab=deprecated');
  await expect(view(page).locator('tbody tr')).toHaveCount(2);
  await expect(view(page)).toContainText('Cut short: showing 100 of 120');
});

test('Languages shows the tiers, and what would raise a language’s accuracy', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/reports/indexers', {
    rows: [{ language: 'python', indexer: 'scip-python', status: 'not installed', dir: 'tools', files: 1, checked_files: 0, proof_pct: 0 },
      { language: 'go', indexer: 'go/types', status: 'built in', dir: '.', files: 12, checked_files: 12, proof_pct: 100 }],
    steps: [{ language: 'python', dir: 'tools', missing_tools: ['node'], reason: '' }],
    unplanned: [{ language: 'java', files: 2, dir: 'legacy', why: 'no build file was found' }],
  });
  await open(page, 'languages');
  await expect(view(page)).toContainText('Install node.');
  await expect(view(page)).toContainText('0% of 1 file');
  await expect(view(page)).toContainText('Nothing: every file is proven.');
  await expect(view(page)).toContainText('java: 2 files in legacy. No build file was found.');
  const tiers = view(page).getByRole('region', { name: 'Every language GraphLume reads' });
  await expect(tiers.locator('tbody tr')).toHaveCount(4);
  await expect(view(page)).not.toContainText('[object');
  await tiers.locator('summary').first().click();
  await expect(tiers).toContainText('typescript');
  // Index Health and this page lead to each other and share one sidebar entry.
  await expect(page.locator('.side a[data-section="doctor"]')).toHaveAttribute('aria-current', 'page');
  await page.getByRole('button', { name: 'This index' }).click();
  await expect(page).toHaveURL(/#\/doctor$/);
  await page.getByRole('button', { name: 'Languages and compilers' }).click();
  await expect(page).toHaveURL(/#\/languages$/);
});

test('one part of Languages failing leaves the others', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/reports/indexers', { error: { code: 'refused', message: 'no toolchain could be read' } }, 422);
  await open(page, 'languages');
  await expect(view(page)).toContainText('The compiler indexers could not be loaded');
  await expect(view(page)).toContainText('no toolchain could be read');
  await expect(view(page).getByRole('region', { name: 'Every language GraphLume reads' }).locator('tbody tr')).toHaveCount(4);
});

test('Notes has an empty state, then lists notes as text with what they are about', async ({ page }) => {
  only(page, 1440);
  await open(page, 'notes');
  await expect(view(page)).toContainText('No notes yet');
  await json(page, '**/api/v1/reports/notes*', { more: true, kinds: ['note', 'gotcha'], notes: [
    { id: 1, kind: 'gotcha', text: '<img src=x onerror=alert(1)> retries twice', path: 'svc/pay.go', name: 'Charge', state: 'stale', created_at: 1766000000 },
    { id: 2, kind: 'note', text: 'about the file', path: 'svc/pay.go', state: 'current', created_at: 1766000000 }] });
  await open(page, 'notes?type=gotcha');
  await expect(view(page)).toContainText('Showing 2 of 2 notes');
  await expect(view(page).locator('tbody tr')).toHaveCount(2);
  await expect(view(page)).toContainText('<img src=x onerror=alert(1)> retries twice');
  await expect(view(page).locator('img')).toHaveCount(0);
  await expect(view(page)).toContainText('The code changed since');
  await expect(view(page)).toContainText('2 newest are listed and there are more');
  await expect(view(page).getByRole('link', { name: 'Charge', exact: true })).toHaveAttribute('href', '#/s/Charge?path=svc%2Fpay.go');
  await expect(view(page).getByRole('button', { name: 'Gotcha' })).toHaveAttribute('aria-pressed', 'true');
});

test('a list of one says one', async ({ page }) => {
  only(page, 1440);
  await json(page, '**/api/v1/reports/notes*', { more: false, kinds: ['note'], notes: [{ id: 2, kind: 'note', text: 'one', path: 'a.go', state: 'current', created_at: 1766000000 }] });
  await open(page, 'notes');
  await expect(view(page).getByText(/^Showing/)).toHaveText('Showing 1 of 1 note');
});

test('a stack trace leads to the code, and stays out of the address', async ({ page }) => {
  only(page, 1440);
  await open(page, 'path');
  await page.getByRole('button', { name: 'A stack trace' }).click();
  await expect(page).toHaveURL(/#\/trace$/);
  await page.getByRole('button', { name: 'Find the code' }).click();
  await expect(view(page)).toContainText('Paste a trace first');
  await page.getByLabel('The stack trace').fill('panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\t/x/internal/payments/service.go:30 +0x1');
  await page.getByRole('button', { name: 'Find the code' }).click();
  await expect(view(page).locator('tbody tr').first()).toContainText('service.go');
  await expect(view(page)).toContainText('graphlume trace-lookup crash.txt');
  expect(page.url()).not.toContain('boom');
  await toolFails(page, 'stacktrace');
  await page.getByRole('button', { name: 'Find the code' }).click();
  await expect(view(page)).toContainText('This question could not be answered');
});

test('search reaches every attached project and says which could not answer', async ({ page, request }) => {
  only(page, 1440);
  const origin = new URL(process.env.PORTAL_URL!).origin;
  const { projects } = await (await request.get(`${origin}/api/v1/hub/projects`)).json();
  const other = (projects as { id: string; path: string }[]).find((p) => p.path === JSON.parse(process.env.PORTAL_MEMBERS!)['payments-core'])!;
  expect((await request.post(`${origin}/api/v1/hub/projects/${encodeURIComponent(other.id)}`)).ok()).toBe(true);
  await open(page, 'search?q=payment');
  await page.getByRole('button', { name: 'All projects' }).click();
  await expect(page).toHaveURL(/#\/search\?q=payment&in=all$/);
  const matches = view(page).getByRole('region', { name: 'Matches' });
  await expect(matches.locator('tbody tr').first()).toBeVisible();
  const asked = view(page).getByRole('region', { name: 'Projects asked' });
  expect(await asked.locator('tbody tr').count()).toBeGreaterThan(1);
  await expect(matches.locator('tbody tr td:nth-child(2) a').first()).toHaveAttribute('href', /^\/p\/[^/]+\/#\/f\//);
  await page.getByRole('button', { name: 'This project' }).click();
  await expect(page).toHaveURL(/#\/search\?q=payment$/);

  await json(page, '**/api/v1/hub/search*', { query: 'payment', items: [], truncated: true, projects: [
    { project: 'a', count: 0, index_status: 'ready' }, { project: 'b', count: 0, code: 'no_index', error: 'b has no index yet' }, { project: 'c', count: 0, code: 'not_searched' }] });
  await open(page, 'search?q=payment&in=all');
  await expect(view(page)).toContainText('No attached project that answered mentions payment');
  await expect(view(page)).toContainText('Not searched: b has no index yet');
  await expect(view(page)).toContainText('Not searched: not searched');
  await page.unroute('**/api/v1/hub/search*');
  await json(page, '**/api/v1/hub/search*', { query: 'payment', items: [], truncated: true, projects: [{ project: 'b', count: 0, code: 'no_index', error: 'b has no index yet' }] });
  await open(page, 'search?q=payments&in=all');
  await expect(view(page)).toContainText('No project could answer');
});

test('the new pages fit the window', async ({ page }) => {
  await json(page, '**/api/v1/reports/indexers', { rows: [], steps: [], unplanned: [] });
  for (const route of ['contracts', 'contracts?base=nosuch', 'contracts?tab=deprecated', 'languages', 'notes', 'notes?tab=lessons', 'notes?tab=decisions', 'trace', 'commands', 'search?q=payment&in=all']) {
    await open(page, route);
    await expect(view(page).locator('.busy')).toHaveCount(0);
    await noHorizontalOverflow(page);
  }
});
