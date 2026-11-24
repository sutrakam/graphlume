// Dependencies and security (#/deps/advisories | packages | licenses). The fixture declares 11 dependencies in two
// ecosystems and supplies no advisories, so on the real server "Is it reached?" has nothing to say and the screen says why.
// The checked state is exercised with the real `vulns` answer for two synthetic advisory files over the fixture.

import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { callTool, norm } from '../audits/read-verify';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';
import * as fs from 'fs';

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


const VULNS_CHECKED = {
  index_revision: 1,
  summary: { dependencies: 11, advisories: 2, advisories_naming_no_declared_dependency: 0, affected: 2, could_not_compare: 0, not_affected: 0, referenced: 0, imported_symbol_use_unknown: 2, not_imported: 0, import_use_unknown: 0 },
  findings: [
    {
      advisory: 'FIXTURE-GO-0001', summary: 'Synthetic advisory for the fixture: a crafted HTTP/2 request can exhaust memory', severity: 'high', advisory_file: 'a1.json',
      package: { ecosystem: 'go', name: 'golang.org/x/net', declared: 'v0.17.0', version: 'v0.17.0', scope: 'runtime', manifest: 'services/checkout-api/go.mod', line: 8 },
      status: 'affected', reason: 'v0.17.0 is in a range affected from the first release and before the fix 0.23.0', fixed_in: ['0.23.0'],
      reachability: { state: 'imported_symbol_use_unknown', detail: 'the vulnerable package is imported', import_mapping: 'exact', importing_files: [{ file: 'services/checkout-api/cmd/checkout-api/main.go', line: 19, import: 'golang.org/x/net/http2' }], importing_file_count: 1, advisory_symbols: ['golang.org/x/net/http2.Server.ServeConn'] },
    },
    {
      advisory: 'FIXTURE-NPM-0001', summary: 'Synthetic advisory for the fixture: prototype pollution in a utility', severity: 'moderate', advisory_file: 'a2.json',
      package: { ecosystem: 'npm', name: 'lodash', declared: '4.17.15', version: '4.17.15', scope: 'runtime', manifest: 'apps/billing-web/package.json', line: 10 },
      status: 'affected', reason: '4.17.15 is in a range affected from the first release and before the fix 4.17.21', fixed_in: ['4.17.21'],
      reachability: { state: 'imported_symbol_use_unknown', detail: 'imported; the advisory names no symbols', import_mapping: 'exact', importing_files: [{ file: 'apps/billing-web/src/pages/checkout.ts', line: 1, import: 'lodash/debounce' }], importing_file_count: 1 },
    },
  ],
  not_affected: [], advisories: { files_read: 2, records: 2 },
  caveats: ['Only DECLARED dependencies were checked: the ones a manifest names.'],
};

async function serve(page: Page, answers: Record<string, unknown>, opts: { hide?: string[]; writes?: boolean } = {}): Promise<{ calls: Record<string, number> }> {
  const calls: Record<string, number> = {};
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const r = await route.fetch();
    const j = await r.json();
    const tools = new Set<string>(j.tools.filter((t: string) => !(opts.hide || []).includes(t)));
    for (const k of Object.keys(answers)) tools.add(k);
    await route.fulfill({ response: r, json: { ...j, tools: [...tools], writes: opts.writes ?? j.writes } });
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

const tab = (page: Page, name: string | RegExp) => page.getByRole('tablist', { name: 'Dependencies sections' }).getByRole('tab', { name });
const needTools = async (page: Page, ...tools: string[]) => {
  const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
  test.skip(!tools.every((t) => caps.tools.includes(t)), 'this server does not register ' + tools.join(', '));
};

test.describe('the real fixture', () => {
  test('without advisories the first tab says nothing was checked, and why, in the tool’s own words', async ({ page }) => {
    await needTools(page, 'vulns');
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'Dependencies and security');
    await expect(tab(page, /^Security advisories/)).toHaveAttribute('aria-selected', 'true');
    const v = (await callTool(page, 'vulns', {})).answer as { checked: boolean; declared_dependencies: number; how_to_obtain_advisories: string[] };
    test.skip(v.checked, 'advisories were supplied to this server');
    await expect(page.getByRole('heading', { name: 'No advisories have been supplied' })).toBeVisible();
    await expect(page.getByText(`${v.declared_dependencies} declared dependencies are ready to check.`, { exact: false })).toBeVisible();
    const items = page.getByRole('region', { name: 'Advisory check' }).getByRole('listitem');
    await expect(items).toHaveCount(v.how_to_obtain_advisories.length);
    for (let i = 0; i < v.how_to_obtain_advisories.length; i += 1) expect(norm(await items.nth(i).innerText())).toBe(norm(v.how_to_obtain_advisories[i]));
    // no figure is invented for an advisory check that did not run
    await expect(page.getByText('Critical, and reachable from your routes')).toHaveCount(0);
  });

  test('All dependencies lists exactly what the deps tool declares, in its order', async ({ page }) => {
    await needTools(page, 'deps');
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    const { answer } = await callTool(page, 'deps', {});
    const deps = (answer as { dependencies: { Name: string; Version: string; Ecosystem: string; Scope: string; Manifest: string; Line: number; Importers: number; Indirect: boolean }[] }).dependencies;
    const table = page.getByRole('table', { name: 'All declared dependencies' });
    const rows = table.locator('tbody tr');
    await expect(rows).toHaveCount(deps.length);
    for (let i = 0; i < deps.length; i += 1) {
      const d = deps[i];
      const cells = (await rows.nth(i).locator('td').allInnerTexts()).map(norm);
      expect(cells[0]).toBe(`${d.Name} ${d.Version}${d.Indirect ? ' · indirect' : ''}`);
      expect(cells[1]).toBe(d.Ecosystem);
      expect(cells[2]).toBe(d.Scope);
      expect(cells[3].replace(/\s/g, '')).toBe(`${d.Manifest}:${d.Line}`);
      expect(cells[4]).toBe(d.Importers ? (d.Importers === 1 ? '1 file' : `${d.Importers} files`) : 'No file');
    }
    await expect(page.getByText(`Showing ${deps.length} of ${deps.length}`)).toBeVisible();
    await expect(tab(page, /^All dependencies/)).toContainText(String(deps.length));
    // tiles are counts of the same answer
    await expect(page.getByText('Declared dependencies in 2 ecosystems (go, npm)')).toBeVisible();
    const imported = deps.filter((d) => d.Importers > 0).length;
    await expect(page.locator('.kpi', { hasText: 'Imported by at least one indexed file' }).locator('.med')).toHaveText(String(imported));
    await expect(page.locator('.kpi', { hasText: 'Imported by no indexed file' }).locator('.med')).toHaveText(String(deps.length - imported));
  });

  test('the filter narrows the table and says how many match', async ({ page }) => {
    await needTools(page, 'deps');
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    await page.getByRole('textbox', { name: 'Filter dependencies' }).fill('lodash');
    const rows = page.getByRole('table', { name: 'All declared dependencies' }).locator('tbody tr');
    await expect(rows).toHaveCount(2);
    await expect(page.getByText(/^Showing 2 of 2 matching \(of \d+\)$/)).toBeVisible();
    await page.getByRole('textbox', { name: 'Filter dependencies' }).fill('no-such-package');
    await expect(page.getByRole('heading', { name: 'No dependency matches that filter' })).toBeVisible();
  });

  test('Licences: every row equals the licenses answer, with certainty and source, and the reason when unknown', async ({ page }) => {
    await needTools(page, 'licenses');
    await page.goto('/#/deps/licenses');
    await waitForSettled(page);
    type Dep = { name: string; license: string; confidence?: string; source: string; reason?: string };
    const l = (await callTool(page, 'licenses', {})).answer as { note: string; by_ecosystem: Record<string, number>; dependencies: Dep[]; summary?: { by_source: Record<string, number> } };
    await expect(page.getByText(l.note)).toBeVisible();
    for (const [eco, n] of Object.entries(l.by_ecosystem)) await expect(page.getByText(`${eco} ${n}`, { exact: true })).toBeVisible();
    const table = page.getByRole('table', { name: 'Declared dependencies and their licences' });
    const rows = table.locator('tbody tr');
    await expect(rows).toHaveCount(Math.min(l.dependencies.length, 50));
    const word: Record<string, string> = { exact: 'Exact', high: 'High', medium: 'Medium', low: 'Low' };
    for (const [i, d] of l.dependencies.slice(0, 50).entries()) {
      const row = rows.nth(i);
      await expect(row).toContainText(d.name);
      if (d.license && d.license !== 'unknown') {
        await expect(row).toContainText(d.license);
        if (d.confidence) await expect(row).toContainText(word[d.confidence]);
        await expect(row).toContainText(d.source === 'license-file' ? 'Licence file' : d.source === 'first-party' ? 'This repository' : 'Package metadata');
      } else {
        // a module of this repository with no licence file says so, never a bare Unknown
        await expect(row).toContainText(d.source === 'first-party' ? 'First-party, no licence file' : 'Unknown');
        if (d.reason) await expect(row).toContainText(d.reason);
      }
    }
    const known = l.dependencies.filter((d) => d.license && d.license !== 'unknown').length;
    if (known) await expect(page.getByRole('meter', { name: /^Licence mix of/ }).first()).toBeVisible();
    else await expect(page.getByText('Licences at a glance')).toHaveCount(0);
  });

  test('Export SBOM saves the sbom tool’s document', async ({ page }) => {
    await needTools(page, 'sbom');
    await page.goto('/#/deps');
    await waitForSettled(page);
    const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Export SBOM' }).click()]);
    expect(download.suggestedFilename()).toBe('sbom.cdx.json');
    const file = await download.path();
    const saved = JSON.parse(fs.readFileSync(file as string, 'utf8'));
    const { answer } = await callTool(page, 'sbom', {});
    expect(saved).toEqual(answer);
    expect(saved.bomFormat).toBe('CycloneDX');
  });

  test('the tabs are real tabs: URL, aria-selected, keyboard, Back and Forward', async ({ page }) => {
    await needTools(page, 'deps');
    await page.goto('/#/deps');
    await waitForSettled(page);
    const before = await captureView(page);
    await tab(page, /^All dependencies/).click();
    await waitForSettled(page);
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/deps/packages');
    await expect(tab(page, /^All dependencies/)).toHaveAttribute('aria-selected', 'true');
    await expect(tab(page, /^Security advisories/)).toHaveAttribute('aria-selected', 'false');
    await expect(page.getByRole('tabpanel')).toHaveAttribute('aria-labelledby', 'deps-tab-packages');
    const after = await captureView(page);
    await expectBackForward(page, before, after);
    // keyboard: arrow keys move between tabs, Enter opens
    await tab(page, /^Security advisories/).focus();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, /^All dependencies/)).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(tab(page, 'Licences')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/deps/licenses');
  });

  test('Licence report opens the Licences tab', async ({ page }) => {
    await needTools(page, 'licenses');
    await page.goto('/#/deps');
    await waitForSettled(page);
    await page.getByRole('link', { name: 'Licence report' }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/deps/licenses');
    await expect(tab(page, 'Licences')).toHaveAttribute('aria-selected', 'true');
  });

  for (const route of ['#/deps', '#/deps/packages', '#/deps/licenses']) {
    test(`${route} passes the spacing audit at 1440x960`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await needTools(page, 'deps', 'vulns', 'licenses');
      await page.goto('/' + route);
      await waitForSettled(page);
      const v = (await auditSpacing()).filter((x) => !/\.sr-only$/.test(x.selector));
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});

test.describe('with advisories supplied (served from the real vulns answer)', () => {
  test('the figures, the table and the selected advisory come from the answer', async ({ page }) => {
    await serve(page, { vulns: VULNS_CHECKED });
    await page.goto('/#/deps');
    await waitForSettled(page);
    const s = VULNS_CHECKED.summary;
    await expect(page.locator('.kpi', { hasText: 'An affected package whose advisory symbol your code uses' }).locator('.med')).toHaveText(String(s.referenced));
    await expect(page.locator('.kpi', { hasText: 'Affected, imported or not known to be unused' }).locator('.med')).toHaveText(String(s.imported_symbol_use_unknown + s.import_use_unknown));
    await expect(page.locator('.kpi', { hasText: 'Affected but not imported by your code' }).locator('.med')).toHaveText(String(s.not_imported));
    await expect(tab(page, /^Security advisories/)).toContainText('2');
    const rows = page.getByRole('table', { name: 'Advisories' }).locator('tbody tr');
    await expect(rows).toHaveCount(2);
    expect(norm(await rows.nth(0).innerText())).toBe('golang.org/x/net v0.17.0 · FIXTURE-GO-0001 High Imported · 1 file 0.23.0');
    expect(norm(await rows.nth(1).innerText())).toBe('lodash 4.17.15 · FIXTURE-NPM-0001 Medium Imported · 1 file 4.17.21');
    const sel = page.getByRole('region', { name: 'Selected advisory' });
    await expect(sel.getByText('golang.org/x/net v0.17.0', { exact: true })).toBeVisible();
    await expect(sel.getByText('Synthetic advisory for the fixture: a crafted HTTP/2 request can exhaust memory')).toBeVisible();
    // reachability: the sites the index recorded, and no invented request chain
    await expect(sel.getByText('How your code reaches it')).toBeVisible();
    await expect(sel.getByRole('link', { name: 'services/checkout-api/cmd/checkout-api/main.go:19' })).toHaveAttribute('href', '#/graph?focus=services/checkout-api/cmd/checkout-api');
    await expect(sel.getByText('Fixed in 0.23.0')).toBeVisible();
    await expect(sel.getByRole('link', { name: 'Context pack for the fix' })).toBeVisible();
    await expect(page.getByRole('button', { name: /^Upgrade to/ })).toHaveCount(0);
  });

  test('choosing another advisory is a URL change that Back undoes', async ({ page }) => {
    await serve(page, { vulns: VULNS_CHECKED });
    await page.goto('/#/deps');
    await waitForSettled(page);
    const before = await captureView(page);
    await page.getByRole('link', { name: 'lodash 4.17.15, FIXTURE-NPM-0001' }).click();
    await expect.poll(() => page.evaluate(() => location.hash)).toContain('advisory=FIXTURE-NPM-0001');
    const sel = page.getByRole('region', { name: 'Selected advisory' });
    await expect(sel.getByText('lodash 4.17.15', { exact: true })).toBeVisible();
    await expect(sel.getByText('Fixed in 4.17.21')).toBeVisible();
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('the order can be changed and is announced as pressed', async ({ page }) => {
    await serve(page, { vulns: VULNS_CHECKED });
    await page.goto('/#/deps');
    await waitForSettled(page);
    const menu = page.getByRole('button', { name: 'Show: reachable first' });
    await expect(menu).toHaveAttribute('aria-expanded', 'false');
    await menu.click();
    await expect(menu).toHaveAttribute('aria-expanded', 'true');
    await page.getByRole('button', { name: 'Package name' }).click();
    await expect(page.getByRole('button', { name: 'Show: package name' })).toBeVisible();
    const first = page.getByRole('table', { name: 'Advisories' }).locator('tbody tr').first();
    await expect(first).toContainText('golang.org/x/net');
  });

  test('Upgrade only renders when writes are on', async ({ page }) => {
    await serve(page, { vulns: VULNS_CHECKED }, { writes: true });
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Upgrade to 0.23.0' })).toBeVisible();
  });

  test('every link on the screen leads somewhere', async ({ page }) => {
    await serve(page, { vulns: VULNS_CHECKED });
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 6);
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 5);
  });

  test('a finding whose symbol is used lists the symbol and the file, and each is a link', async ({ page }) => {
    const referenced = JSON.parse(JSON.stringify(VULNS_CHECKED));
    referenced.summary.referenced = 1; referenced.summary.imported_symbol_use_unknown = 1;
    referenced.findings[0].reachability.state = 'referenced';
    referenced.findings[0].reachability.symbol_references = [{ symbol: 'CaptureHandler.Serve', file: 'services/checkout-api/internal/api/capture.go', line: 31, evidence: 'http2.Server.ServeConn(...)' }];
    await serve(page, { vulns: referenced });
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expect(page.locator('.kpi', { hasText: 'An affected package whose advisory symbol your code uses' }).locator('.med')).toHaveText('1');
    const sel = page.getByRole('region', { name: 'Selected advisory' });
    const sym = sel.getByRole('link', { name: /CaptureHandler\.Serve/ });
    await expect(sym).toHaveAttribute('href', '#/symbol/CaptureHandler.Serve');
    await sym.click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/symbol/CaptureHandler.Serve');
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await serve(page, { vulns: VULNS_CHECKED });
    await page.goto('/#/deps');
    await waitForSettled(page);
    const v = (await auditSpacing({ fitsViewport: true })).filter((x) => !/\.sr-only$/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });
});

test.describe('states', () => {
  test('without the deps, vulns and licenses tools each tab says Not available and names the tool', async ({ page }) => {
    await serve(page, {}, { hide: ['deps', 'vulns', 'licenses', 'sbom'] });
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expect(page.getByText('Turns on when the server registers the vulns tool.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Export SBOM' })).toHaveCount(0);
    await tab(page, /^All dependencies/).click();
    await expect(page.getByText('Turns on when the server registers the deps tool.')).toBeVisible();
    await tab(page, 'Licences').click();
    await expect(page.getByText('Turns on when the server registers the licenses tool.')).toBeVisible();
  });

  test('a project with no declared dependencies says what GraphLume reads', async ({ page }) => {
    await serve(page, { deps: { dependencies: [], index_revision: 1 } });
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'No dependencies are declared' })).toBeVisible();
  });

  test('a slow answer shows a skeleton, then the tab', async ({ page }) => {
    await page.route('**/api/v1/tools/deps', async (route) => {
      await new Promise((r) => setTimeout(r, 700));
      await route.fallback();
    });
    await page.goto('/#/deps/packages');
    await expect(page.getByRole('heading', { level: 1, name: 'Dependencies and security' })).toBeVisible();
    await expect(page.getByText('Loading dependencies')).toBeAttached();
    await expect(page.getByRole('table', { name: 'All declared dependencies' })).toBeVisible();
  });
});

test.describe('a failing tool', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/vulns/, status: 500 }] } });
  test('shows what failed, in words, with Retry', async ({ page }) => {
    await serve(page, { vulns: new Error('boom') });
    await page.goto('/#/deps');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
    await expect(page.getByText('The server could not answer')).toBeVisible();
  });
});

test.describe('regressions from the acceptance walk', () => {
  test('a filter that matches nothing offers Clear filter, and Escape clears it too', async ({ page }) => {
    await needTools(page, 'deps');
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    const table = page.getByRole('table', { name: 'All declared dependencies' });
    const all = await table.locator('tbody tr').count();
    const box = page.getByRole('textbox', { name: 'Filter dependencies' });
    await box.fill('zz-no-such-package');
    await expect(page.getByRole('heading', { name: 'No dependency matches that filter' })).toBeVisible();
    await page.getByRole('button', { name: 'Clear filter' }).click();
    await expect(box).toHaveValue('');
    await expect(box).toBeFocused();
    await expect(table.locator('tbody tr')).toHaveCount(all);
    await box.fill('zz-no-such-package');
    await box.press('Escape');
    await expect(box).toHaveValue('');
    await expect(table.locator('tbody tr')).toHaveCount(all);
  });

  test('a package row opens that declaration, never a chooser', async ({ page }) => {
    await needTools(page, 'deps', 'definition');
    await page.goto('/#/deps/packages');
    await waitForSettled(page);
    const link = page.getByRole('table', { name: 'All declared dependencies' }).locator('tbody tr').first().getByRole('link');
    const href = decodeURIComponent((await link.getAttribute('href')) as string);
    expect(href).toMatch(/^#\/symbol\/.+\?(.*&)?path=[^&]+(&|$)/);
    expect(href).toMatch(/[?&]line=\d+/);
    await link.click();
    await waitForSettled(page);
    await expect(page.getByText('Pick the one you mean.')).toHaveCount(0);
    await expect(page.getByRole('heading', { level: 1 })).not.toHaveText('');
  });

  test('a licence row opens its evidence: licence, where it was read, the file, how sure', async ({ page }) => {
    await needTools(page, 'licenses');
    await page.goto('/#/deps/licenses');
    await waitForSettled(page);
    type Dep = { name: string; license: string; confidence?: string; source: string; path?: string; reason?: string };
    const deps = ((await callTool(page, 'licenses', {})).answer as { dependencies: Dep[] }).dependencies;
    const evidence = page.getByRole('region', { name: 'Licence evidence' });
    await expect(evidence).toContainText('Select a dependency');
    const rows = page.getByRole('table', { name: 'Declared dependencies and their licences' }).locator('tbody tr');
    for (const i of [0, deps.findIndex((d) => d.source === 'first-party')].filter((n) => n >= 0 && n < 50)) {
      const d = deps[i];
      await rows.nth(i).getByRole('link').click();
      await expect.poll(() => page.evaluate(() => location.hash)).toMatch(/^#\/deps\/licenses\?licence=/);
      await expect(rows.nth(i)).toHaveAttribute('aria-current', 'true');
      await expect(evidence).toContainText(d.name);
      await expect(evidence).toContainText(d.license && d.license !== 'unknown' ? d.license : d.source === 'first-party' ? 'First-party, no licence file' : 'Unknown');
      await expect(evidence).toContainText(d.source === 'license-file' ? 'Licence file' : d.source === 'declared-metadata' ? 'Package metadata' : d.source === 'first-party' ? 'This repository' : 'Not found');
      if (d.path) await expect(evidence).toContainText(d.path);
      if (d.confidence) await expect(evidence).toContainText(d.confidence[0].toUpperCase() + d.confidence.slice(1));
      if (d.reason) await expect(evidence).toContainText(d.reason);
    }
    await page.goBack();
    await expect.poll(() => page.evaluate(() => location.hash)).toMatch(/^#\/deps\/licenses/);
  });

  test('one control per name: there is a single Export SBOM button on every tab', async ({ page }) => {
    await needTools(page, 'sbom', 'licenses');
    for (const route of ['#/deps/advisories', '#/deps/packages', '#/deps/licenses']) {
      await page.goto('/' + route);
      await waitForSettled(page);
      await expect(page.getByRole('button', { name: 'Export SBOM' })).toHaveCount(1);
    }
  });

  test('the exported SBOM carries the licences the licenses tool found, with their source', async ({ page }) => {
    await needTools(page, 'sbom', 'licenses');
    await page.goto('/#/deps/licenses');
    await waitForSettled(page);
    const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Export SBOM' }).click()]);
    const saved = JSON.parse(fs.readFileSync((await download.path()) as string, 'utf8'));
    type Comp = { name: string; group?: string; licenses?: { license?: { id: string }; expression?: string }[]; properties: { name: string; value: string }[] };
    const comps = saved.components as Comp[];
    const deps = ((await callTool(page, 'licenses', {})).answer as { dependencies: { name: string; license: string; source: string }[] }).dependencies;
    let checked = 0;
    for (const d of deps) {
      const c = comps.find((x) => (x.group ? x.group + (d.name.includes(':') ? ':' : '/') + x.name : x.name) === d.name);
      if (!c) continue;
      const prop = (n: string) => c.properties.find((p) => p.name === n)?.value;
      expect(prop('graphlume:licenseSource'), d.name).toBe(d.source);
      if (d.license && d.license !== 'unknown') {
        const lic = (c.licenses || []).map((l) => (l.license ? l.license.id : l.expression));
        expect(lic, d.name).toEqual([d.license]);
      } else {
        expect(c.licenses || [], d.name).toEqual([]);
        expect(prop('graphlume:licenseReason'), d.name).toBeTruthy();
      }
      checked += 1;
    }
    expect(checked).toBeGreaterThan(0);
  });

  test('licence shares add up to 100%', async ({ page }) => {
    await needTools(page, 'licenses');
    await page.goto('/#/deps/licenses');
    await waitForSettled(page);
    const meter = page.getByRole('meter', { name: /^Licence mix of/ });
    test.skip((await meter.count()) === 0, 'no licence was read on this machine');
    const legend = await page.getByRole('region', { name: 'Licence status' }).getByText(/ \d+%$/).allInnerTexts();
    const sum = legend.map((t) => Number(/(\d+)%$/.exec(t)![1])).reduce((a, b) => a + b, 0);
    expect(sum).toBe(100);
  });
});
