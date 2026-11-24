// Rules and architecture (#/rules/<id>). The fixture workspace has two rules and three layering violations.
//
// The policy and arch tools may not be registered yet on the server under test. Every test that needs their answers
// serves them from the real CLI output on the fixture (`policy check --format json`, `arch --json`), through the same
// endpoints the page calls; the "real server" tests use the live tools when they are registered and otherwise check
// the honest Not available state.

import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { callTool, norm } from '../audits/read-verify';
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


const POLICY = {
  evaluated: ['no_new_cycles', 'architecture'],
  violations: [
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, PurgeKeys CALLS Exec', path: 'services/checkout-api/internal/api/admin.go', line: 25, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/admin.go', line: 25, detail: 'go/types (built in)' }] },
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Exec', path: 'services/checkout-api/internal/api/capture.go', line: 25, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/capture.go', line: 25, detail: 'go/types (built in)' }] },
    { rule: 'architecture', rule_id: 'graphlume.policy.architecture', severity: 'error', message: 'architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, Serve CALLS Query', path: 'services/checkout-api/internal/api/refund.go', line: 20, confidence: 'exact', evidence: [{ path: 'services/checkout-api/internal/api/refund.go', line: 20, detail: 'go/types (built in)' }] },
  ],
  base_rev: 'main', head_rev: 'HEAD', errors: 3, warnings: 0, passed: false,
};
const viol = (from: string, to: string, file: string, line: number) => ({ rule_id: 'handlers-never-touch-the-database', severity: 'high', verdict: 'forbidden', from_component: 'handlers', to_component: 'store', from_symbol: from, to_symbol: to, kind: 'CALLS', confidence: 'exact', file_path: file, line, detail: 'go/types (built in)' });
const ARCH = {
  architecture_declared: true,
  components: [{ name: 'handlers', symbols: 26, files: 6 }, { name: 'services', symbols: 35, files: 4 }, { name: 'store', symbols: 17, files: 2 }],
  crossings: [
    { from: 'handlers', to: 'store', count: 3, violation: true, weakest_confidence: 'exact' },
    { from: 'handlers', to: 'services', count: 9, violation: false, weakest_confidence: 'exact' },
    { from: 'services', to: 'handlers', count: 1, violation: false, weakest_confidence: 'exact' },
    { from: 'services', to: 'store', count: 3, violation: false, weakest_confidence: 'exact' },
    { from: 'store', to: 'services', count: 1, violation: false, weakest_confidence: 'exact' },
  ],
  violations: [viol('PurgeKeys', 'Exec', 'services/checkout-api/internal/api/admin.go', 25), viol('Serve', 'Exec', 'services/checkout-api/internal/api/capture.go', 25), viol('Serve', 'Query', 'services/checkout-api/internal/api/refund.go', 20)],
  data_paths: null, data_violations: null, unassigned_symbols: 213, edges_considered: 17, rules_evaluated: 1,
};

/** Serve tool answers (and the capability for them) from the given bodies. */
async function serve(page: Page, answers: Record<string, unknown>, opts: { writes?: boolean; hide?: string[] } = {}): Promise<{ calls: string[] }> {
  const calls: string[] = [];
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const r = await route.fetch();
    const j = await r.json();
    const tools = new Set<string>(j.tools.filter((t: string) => !(opts.hide || []).includes(t)));
    for (const k of Object.keys(answers)) tools.add(k);
    await route.fulfill({ response: r, json: { ...j, tools: [...tools], writes: opts.writes ?? j.writes } });
  });
  for (const [name, body] of Object.entries(answers)) {
    await page.route(`**/api/v1/tools/${name}`, (route) => {
      calls.push(name);
      if (body instanceof Error) return route.fulfill({ status: 500, json: { error: 'boom' } });
      return route.fulfill({ json: { tool: name, text: 'mock', result: body, is_error: false } });
    });
  }
  return { calls };
}

const rulesNav = (page: Page) => page.getByRole('navigation', { name: 'Rules' });

test.describe('with the fixture answers', () => {
  test.beforeEach(async ({ page }) => {
    await serve(page, { policy: POLICY, arch: ARCH });
  });

  test('lists the rules grouped, with their state and counts', async ({ page }) => {
    await page.goto('/#/rules');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Rules and architecture' })).toBeVisible();
    await expect(page.getByRole('heading', { level: 2, name: 'Structure' })).toBeVisible();
    const layering = rulesNav(page).getByRole('link', { name: /Handlers never touch the database/ });
    await expect(layering).toHaveAttribute('aria-current', 'true');
    await expect(layering).toContainText('3');
    await expect(rulesNav(page).getByRole('link', { name: /No new dependency cycles/ })).toBeVisible();
    // header chips equal the rule list: 1 fail, 1 pass, 0 warnings
    await expect(page.getByText('1 fail', { exact: true })).toBeVisible();
    await expect(page.getByText('1 pass', { exact: true })).toBeVisible();
    await expect(page.getByText('0 warnings', { exact: true })).toBeVisible();
    // writes are off: the control that edits the rules file is not rendered
    await expect(page.getByRole('button', { name: 'Edit rules file' })).toHaveCount(0);
  });

  test('Download SARIF saves every violation of the check as SARIF 2.1.0', async ({ page }) => {
    await page.goto('/#/rules');
    await waitForSettled(page);
    const arch = (await callTool(page, 'arch', {})).answer as any;
    const [dl] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Download SARIF' }).click()]);
    expect(dl.suggestedFilename()).toBe('graphlume-rules.sarif');
    const sarif = JSON.parse(require('fs').readFileSync((await dl.path())!, 'utf8'));
    expect(sarif.version).toBe('2.1.0');
    const got = sarif.runs[0].results.map((r: any) => `${r.ruleId} ${r.locations[0].physicalLocation.artifactLocation.uri}:${r.locations[0].physicalLocation.region.startLine}`).sort();
    expect(got).toEqual((arch.violations as any[]).map((v) => `${v.rule_id} ${v.file_path}:${v.line}`).sort());
  });

  test('the selected rule shows its violations exactly as the tool answered them', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    const region = page.getByRole('region', { name: 'Selected rule' });
    await expect(region.getByRole('heading', { level: 2, name: 'Handlers never touch the database' })).toBeVisible();
    await expect(region.getByText('Failing', { exact: true })).toBeVisible();
    await expect(region.getByRole('heading', { level: 2, name: '3 places that break the rule' })).toBeVisible();
    const rows = region.getByRole('table', { name: 'Places that break Handlers never touch the database' }).locator('tbody tr');
    await expect(rows).toHaveCount(ARCH.violations.length);
    for (let i = 0; i < ARCH.violations.length; i += 1) {
      const v = ARCH.violations[i];
      const cells = (await rows.nth(i).locator('td').allInnerTexts()).map(norm);
      expect(cells[0].replace(/\s/g, '')).toBe(`${v.file_path}:${v.line}`);
      expect(cells[1]).toContain(`${v.from_symbol} calls ${v.to_symbol} in store`);
      expect(cells[1]).toContain('Exact');
      expect(cells[2]).toBe('Go through services, which already calls store.');
    }
    await expect(region.getByText('Checked on every pull request')).toBeVisible();
    await expect(region.getByText(/last check compared main with HEAD/)).toBeVisible();
  });

  test('the layer diagram is drawn from the arch answer and described in words', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    const diagram = page.getByRole('img', { name: /^Layers: handlers, services, store\./ });
    await expect(diagram).toBeVisible();
    const label = (await diagram.getAttribute('aria-label')) || '';
    expect(label).toContain('handlers calls services (9)');
    expect(label).toContain('handlers calls store directly (3 calls)');
    await expect(diagram.getByText('3 direct calls')).toBeVisible();
    for (const name of ['handlers', 'services', 'store']) await expect(diagram.getByText(name, { exact: true })).toBeVisible();
  });

  test('every violation opens the graph on its folder and function', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    const links = page.getByRole('link', { name: /^Show on graph: / });
    await expect(links).toHaveCount(3);
    const first = links.first();
    await expect(first).toHaveAttribute('href', '#/graph?focus=services/checkout-api/internal/api&sel=PurgeKeys');
    const before = await captureView(page);
    await first.click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/graph?focus=services/checkout-api/internal/api&sel=PurgeKeys');
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(before);
  });

  test('choosing another rule changes the URL, the selection and the heading, and Back restores it', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    const before = await captureView(page);
    await rulesNav(page).getByRole('link', { name: /No new dependency cycles/ }).click();
    await waitForSettled(page);
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/rules/no_new_cycles');
    const region = page.getByRole('region', { name: 'Selected rule' });
    await expect(region.getByRole('heading', { level: 2, name: 'A change must not sit inside a dependency cycle' })).toBeVisible();
    await expect(region.getByText('Passing', { exact: true })).toBeVisible();
    await expect(region.getByText('Nothing breaks this rule')).toBeVisible();
    const after = await captureView(page);
    expect(after.active.some((a) => /No new dependency cycles/.test(a))).toBe(true);
    await expectBackForward(page, before, after);
  });

  test('View rule definition shows the rule’s own facts and toggles', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    const btn = page.getByRole('button', { name: 'View rule definition' });
    await expect(btn).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByRole('region', { name: 'Rule definition' })).toBeHidden();
    await btn.click();
    await expect(btn).toHaveAttribute('aria-pressed', 'true');
    const def = page.getByRole('region', { name: 'Rule definition' });
    await expect(def).toContainText('handlers-never-touch-the-database');
    await expect(def).toContainText('handlers → store (forbidden)');
    await expect(def).toContainText('handlers (6 files, 26 symbols)');
    await btn.click();
    await expect(def).toBeHidden();
  });

  test('an unknown rule id falls back to the first failing rule, and the list is reachable by keyboard', async ({ page }) => {
    await page.goto('/#/rules/not-a-rule');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Selected rule' }).getByRole('heading', { level: 2, name: 'Handlers never touch the database' })).toBeVisible();
    const cycles = rulesNav(page).getByRole('link', { name: /No new dependency cycles/ });
    await cycles.focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/rules/no_new_cycles');
  });

  test('every link on the screen leads somewhere', async ({ page }) => {
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 4);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await page.goto('/#/rules/handlers-never-touch-the-database');
    await waitForSettled(page);
    // The Table component's caption and column labels are screen-reader-only (.sr-only clips by design); the audit reports
    // that as clipped text. Shared fix needed in audits/spacing-audit.ts: skip .sr-only. Everything else must be clean.
    const v = (await auditSpacing({ fitsViewport: true })).filter((x) => !/\.sr-only$/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });

  test('with writes on, the rules file can be edited (the control only renders then)', async ({ page }) => {
    await serve(page, { policy: POLICY, arch: ARCH }, { writes: true });
    await page.goto('/#/rules');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Edit rules file' })).toBeVisible();
  });
});

test.describe('states', () => {
  test('without the policy and arch tools the screen says so and offers nothing to click', async ({ page }) => {
    await serve(page, {}, { hide: ['policy', 'arch'] });
    await page.goto('/#/rules');
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'Rules and architecture');
    await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(page.getByText('Turns on when the server registers the policy and arch tools.')).toBeVisible();
  });

  test('a project with no rules explains how to add them', async ({ page }) => {
    await serve(page, { policy: { evaluated: [], violations: [], base_rev: 'main', head_rev: 'HEAD', errors: 0, warnings: 0, passed: true }, arch: { architecture_declared: false, components: [], crossings: [], violations: [], unassigned_symbols: 0, edges_considered: 0, rules_evaluated: 0 } });
    await page.goto('/#/rules');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'No rules are configured for this project' })).toBeVisible();
    // the empty state has one action that moves the person forward: the rules block to add, ready to copy
    const show = page.getByRole('button', { name: 'Show an example rules block' });
    await expect(show).toBeVisible();
    await expect(page.getByRole('region', { name: 'Example rules block' })).toBeHidden();
    await show.click();
    await expect(show).toHaveAttribute('aria-expanded', 'true');
    const example = page.getByRole('region', { name: 'Example rules block' });
    await expect(example).toBeVisible();
    await expect(example).toContainText('policy:');
    await expect(example).toContainText('max_blast_radius:');
    await expect(example.getByRole('button', { name: 'Copy the example' })).toBeVisible();
  });


  test('a slow answer shows a skeleton of the layout, then the rules', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const r = await route.fetch();
      const j = await r.json();
      await route.fulfill({ response: r, json: { ...j, tools: [...new Set([...j.tools, 'policy', 'arch'])] } });
    });
    for (const [name, body] of [['policy', POLICY], ['arch', ARCH]] as const) {
      await page.route(`**/api/v1/tools/${name}`, async (route) => {
        await new Promise((r) => setTimeout(r, 700));
        await route.fulfill({ json: { tool: name, text: 'mock', result: body, is_error: false } });
      });
    }
    await page.goto('/#/rules');
    await expect(page.getByRole('heading', { level: 1, name: 'Rules and architecture' })).toBeVisible();
    await expect(page.getByText('Loading rules')).toBeAttached();
    await expect(rulesNav(page)).toBeVisible();
  });
});

test.describe('a failing tool', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/policy/, status: 500 }], allowConsole: [/500/] } });
  test('shows what failed, in words, with Retry', async ({ page }) => {
    await serve(page, { policy: new Error('boom'), arch: ARCH });
    await page.goto('/#/rules');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
    await expect(page.getByText('The server could not answer')).toBeVisible();
  });
});

test.describe('the real server', () => {
  test('shows the live policy answer, or says plainly that the tool is not registered', async ({ page }) => {
    await page.goto('/#/rules');
    await waitForSettled(page);
    const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
    if (!caps.tools.includes('policy')) {
      await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
      return;
    }
    const { answer } = await callTool(page, 'policy', {});
    const a = answer as { violations: unknown[]; evaluated: string[] };
    const arch = caps.tools.includes('arch') ? ((await callTool(page, 'arch', {})).answer as { violations: unknown[] }) : null;
    const total = arch ? arch.violations.length : a.violations.length;
    await expect(page.getByRole('navigation', { name: 'Rules' }).getByRole('link').first()).toBeVisible();
    if (total) await expect(page.getByRole('heading', { level: 2, name: new RegExp(`^${total} places? that (breaks?|break) the rule$`) })).toBeVisible();
  });
});
