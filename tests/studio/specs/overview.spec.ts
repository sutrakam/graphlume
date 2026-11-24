// Overview (#/): numbers equal the tools' answers, every control does what its label says, and every state is real.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool } from '../audits/read-verify';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

const SQL_MIX = 'SELECT confidence, COUNT(*) AS n FROM edges GROUP BY confidence';

async function open(page: Page, hash = '/') {
  await page.goto('/#' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}

test.describe('Overview: content', () => {
  test('the heading, the project name and the shell are filled from the overview tool', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
    const ov = (await callTool(page, 'overview')).answer as { summary: string };
    const m = /^(.*?) — (\d+) files, (\d+) symbols, (\d+) relationships/.exec(ov.summary)!;
    await expect(page.locator('.head .sub')).toContainText(m[1]);
    // the Rail footer and the top-bar pill say what the tool said
    await expect(page.getByRole('navigation', { name: 'Main navigation' })).toContainText(`${Number(m[3]).toLocaleString('en-US')} symbols`);
    await expect(page.getByText(/^Live · rev \d+/)).toBeVisible();
  });

  test('the index card shows the tool figures and the languages the index proved', async ({ page }) => {
    await open(page);
    const ov = (await callTool(page, 'overview')).answer as { summary: string };
    const m = /— (\d+) files, (\d+) symbols/.exec(ov.summary)!;
    const card = page.getByRole('region', { name: 'Index', exact: true });
    await expect(card.locator('.big')).toHaveText(Number(m[2]).toLocaleString('en-US'));
    await expect(card).toContainText(`symbols across ${m[1]} files`);
    await expect(card.getByText('Up to date')).toBeVisible();
    // one row per language: its proof word follows what proved its links (compiler files, or the built-in Go type checker)
    const files = (await callTool(page, 'graph', { query: 'SELECT f.language AS language, cc.tool AS tool, COUNT(*) AS n FROM compiler_coverage cc JOIN files f ON f.id = cc.file_id GROUP BY f.language, cc.tool' })).text || '';
    const details = (await callTool(page, 'graph', { query: "SELECT detail AS detail, COUNT(*) AS n FROM edges WHERE source = 'compiler' GROUP BY detail" })).text || '';
    const goBuiltIn = details.includes('go/types');
    const tsProved = /\|\s*typescript\s*\|/.test(files);
    if (goBuiltIn) await expect(card.locator('.r.jb', { hasText: /^Go/ }).getByText('Compiler-checked')).toBeVisible();
    if (tsProved) await expect(card.locator('.r.jb', { hasText: /^TypeScript/ }).getByText('Compiler-checked')).toBeVisible();
    await expect(card.locator('.r.jb', { hasText: /^SQL/ }).getByText('Parsed', { exact: true })).toBeVisible();
  });

  test('how sure are the answers: the shares equal the graph tool counts', async ({ page }) => {
    await open(page);
    const t = (await callTool(page, 'graph', { query: SQL_MIX })) as { text?: string };
    const rows = Object.fromEntries([...(t.text || '').matchAll(/\|\s*(exact|high|medium|low)\s*\|\s*(\d+)\s*\|/g)].map((r) => [r[1], Number(r[2])]));
    const total = Object.values(rows).reduce((a, b) => a + b, 0);
    const word = (n: number) => (n === 0 ? '0%' : (n / total) * 100 < 1 ? '<1%' : Math.round((n / total) * 100) + '%');
    const card = page.getByRole('region', { name: 'How sure are the answers?' });
    await expect(card.locator('.big')).toHaveText(word(rows.exact));
    for (const [k, label] of [['exact', 'Exact'], ['high', 'High'], ['medium', 'Medium'], ['low', 'Low']] as const) {
      await expect(card.getByText(`${label} ${word(rows[k] || 0)}`, { exact: true })).toBeVisible();
    }
    await expect(card.getByRole('img')).toHaveAttribute('aria-label', /percent exact/);
  });

  test('needs you and needs attention agree with each other and with blindspots and busfactor', async ({ page }) => {
    await open(page);
    const blind = (await callTool(page, 'blindspots')).answer as { summary: string; items: { kind: string }[]; omitted?: { by_kind: { kind: string; count: number }[] } };
    const count = (kind: string) => blind.items.filter((i) => i.kind === kind).length + (blind.omitted?.by_kind.find((o) => o.kind === kind)?.count ?? 0);
    // G1-03: "At least" only for a kind the detector stopped at its cap; an exact count is said exactly
    const cap = Number((/stopped at (\d+) findings/.exec(blind.summary) || [])[1] || Infinity);
    const bus = (await callTool(page, 'busfactor')).answer as { items: { name: string; why: string }[] };
    const lone = bus.items.filter((i) => /bus factor 1:/.test(i.why));
    const list = page.getByRole('region', { name: 'Needs attention' });
    const n = count('untested_critical');
    if (n) await expect(list.getByRole('link', { name: new RegExp(`^${n >= cap ? 'At least ' : ''}${n} busy functions? with no test`) })).toBeVisible();
    for (const d of lone.slice(0, 2)) await expect(list.getByRole('link', { name: new RegExp(`The ${d.name} folder has one active maintainer`) })).toBeVisible();
    // the card counts every row; the list shows at most five and says "Showing 5 of N" when it cuts
    const shown = await list.locator('a.row-i').count();
    const cut = await list.getByText(/^Showing \d+ of \d+ · click any row/).allInnerTexts();
    const total = cut.length ? Number(/of (\d+) ·/.exec(cut[0])![1]) : shown;
    expect(shown).toBeLessThanOrEqual(5);
    await expect(page.getByRole('region', { name: 'Needs you' }).locator('.big')).toHaveText(String(total));
    // G1-12: the rest of a cut list is one click away
    if (cut.length) {
      await list.getByRole('button', { name: `Show all ${total}` }).click();
      await expect(list.locator('a.row-i')).toHaveCount(total);
      await expect(list.getByText(/^Newest index · click any row/)).toBeVisible();
    }
    // the failing rule of the policy tool is the most urgent row
    const pol = (await callTool(page, 'policy')).answer as { violations: { message: string }[] };
    const ids = new Set(pol.violations.map((v) => /rule (\S+) \(/.exec(v.message)![1]));
    for (const id of ids) await expect(list.getByRole('link', { name: new RegExp(`Rule “${id}” is failing`) })).toBeVisible();
    await expect(list.locator('a.row-i').first()).toContainText('is failing');
  });

  test('where changes are happening lists the structure folders with their file counts and risk', async ({ page }) => {
    await open(page);
    const st = (await callTool(page, 'structure', { depth: 2, owners: false })).answer as { folders: { path: string; files: number; risk: string }[] };
    const card = page.getByRole('region', { name: 'Where changes are happening' });
    const rows = card.locator('a.row-i');
    const n = await rows.count();
    expect(n).toBeGreaterThan(0);
    for (let i = 0; i < n; i++) {
      const text = (await rows.nth(i).innerText()).replace(/\s+/g, ' ');
      const path = text.split(' ')[0];
      const f = st.folders.find((x) => x.path === path)!;
      expect(f, `${path} is a folder of the structure tool`).toBeTruthy();
      expect(text).toContain(`${f.files} ${f.files === 1 ? 'file' : 'files'}`);
      expect(text.toLowerCase()).toContain(f.risk);
    }
  });

  test('the Rail and the pill keep the index facts on a screen other than the overview', async ({ page }) => {
    await open(page, '/help');
    await expect(page.getByRole('navigation', { name: 'Main navigation' })).toContainText('Index up to date');
  });
});

test.describe('Overview: clicks', () => {
  test('Build a context pack opens the pack screen, and Back and Forward return exactly', async ({ page }) => {
    await open(page);
    const before = await captureView(page);
    await clickByRole(page, 'link', 'Build a context pack');
    await waitForSettled(page);
    expect(page.url()).toContain('#/pack');
    await expectFocusOnHeading(page);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('Ask about the code opens the search overlay', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'button', 'Ask about the code');
    await expect(page.getByRole('dialog', { name: 'Search and commands' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog', { name: 'Search and commands' })).toBeHidden();
  });

  test('Open folders & modules goes to the folders screen', async ({ page }) => {
    await open(page);
    await clickByRole(page, 'link', 'Open folders & modules');
    expect(page.url()).toContain('#/folders');
  });

  test('every Needs attention row opens the screen it names', async ({ page }) => {
    await open(page);
    const list = page.getByRole('region', { name: 'Needs attention' });
    const rows = list.locator('a.row-i');
    const n = await rows.count();
    expect(n).toBeGreaterThan(0);
    const targets: string[] = [];
    for (let i = 0; i < n; i++) targets.push((await rows.nth(i).getAttribute('href')) || '');
    // G1-14: the item a row names (a rule, a folder, the one function, who knows a folder), or the group of that kind on Health
    expect(targets.every((t) => /^#\/(health\?kind=\w+|data\?|folders\?.*sel=|people\?scope=|rules\/|deps\/|symbol\/)/.test(t)), targets.join(' ')).toBe(true);
    for (let i = 0; i < n; i++) {
      await open(page);
      await rows.nth(i).click();
      await waitForSettled(page);
      expect(page.url()).toContain(targets[i]);
      await expectFocusOnHeading(page);
    }
  });

  test('a folder row opens that folder in folders and modules', async ({ page }) => {
    await open(page);
    const row = page.getByRole('region', { name: 'Where changes are happening' }).locator('a.row-i').first();
    const href = (await row.getAttribute('href'))!;
    expect(href).toMatch(/^#\/folders\?focus=/);
    await row.click();
    await waitForSettled(page);
    expect(page.url()).toContain(href);
  });
});

test.describe('Overview: Needs you totals', () => {
  // G1-04: the figures are the tools' totals, not the rows the list shows. G1-13: no rules is not "0 failing".
  test('totals come from the answers, a capped kind is a lower bound, and an index with no rules says so', async ({ page }) => {
    const items = [
      ...Array.from({ length: 30 }, (_, i) => ({ kind: 'unmapped_endpoint', name: 'GET /r' + i, path: 'api/r.go', line: i + 1 })),
      ...Array.from({ length: 20 }, (_, i) => ({ kind: 'unresolved_call', name: 'c' + i, path: 'a.go', line: i + 1 })),
    ];
    await page.route('**/api/v1/tools/blindspots', (route) => route.fulfill({ json: { tool: 'blindspots', text: 'x', result: {
      summary: 'INCOMPLETE — 54 result(s) were cut from this answer. At least 104 code intelligence blindspots: 1 categories stopped at 50 findings each, so their counts are lower bounds.',
      truncated: true, omitted: { count: 54, by_kind: [{ kind: 'missing_config', count: 50 }, { kind: 'untested_critical', count: 4 }] }, items } } }));
    await page.route('**/api/v1/tools/busfactor', (route) => route.fulfill({ json: { tool: 'busfactor', text: 'x', result: {
      summary: '2 of 40 measured directory(ies) listed, most concentrated first. Bus factor of 1: 37 of the 40 measured.',
      items: [{ kind: 'directory', name: 'ledger', path: 'services/ledger', why: 'bus factor 1: 5 commit(s) by 1 name(s); A. Rao 100% (last change here 2026-11-21, idle 0d)' },
        { kind: 'directory', name: 'web', path: 'apps/web', why: 'bus factor 1: 5 commit(s) by 1 name(s); B. Lee 100% (last change here 2026-11-20, idle 1d)' }] } } }));
    await page.route('**/api/v1/tools/policy', (route) => route.fulfill({ json: { tool: 'policy', text: 'No policy rule was evaluated: the repository has no policy: block in .graphlume.yml.', result: { passed: true, errors: 0, warnings: 0, evaluated: [], violations: [] } } }));
    await open(page);
    const card = page.getByRole('region', { name: 'Needs you' });
    await expect(card).toContainText('None');
    await expect(card).toContainText('No rules set up');
    await expect(card).not.toContainText('Failing rules');
    // 4 + 30 + 50 + 20 risk findings, one kind capped; 37 folders with one maintainer (not the 2 rows listed)
    await expect(card.getByText('104', { exact: true })).toBeVisible();
    await expect(card.getByText('Risk findings (at least)')).toBeVisible();
    await expect(card.getByText('37', { exact: true })).toBeVisible();
    const list = page.getByRole('region', { name: 'Needs attention' });
    await expect(list.getByRole('link', { name: /^4 busy functions with no test/ })).toBeVisible();
    await expect(list.getByRole('link', { name: /^30 routes with no handler recorded/ })).toBeVisible();
    await list.getByRole('button', { name: /^Show all/ }).click();
    await expect(list.getByRole('link', { name: /^At least 50 settings read but never declared/ })).toBeVisible();
    await expect(list.getByRole('link', { name: /^20 calls could not be traced/ })).toBeVisible();
    // G1-14: the lone-maintainer row opens who knows that folder (the mock's "See who knows it": People, scoped to it)
    await expect(list.getByRole('link', { name: /The ledger folder/ })).toHaveAttribute('href', '#/people?scope=services/ledger');
  });

  // G1-20: no two headings of the screen share a name
  test('the headings of the screen are all different', async ({ page }) => {
    await open(page);
    const names = await page.locator('main').getByRole('heading').allInnerTexts();
    expect(names.length - new Set(names).size, names.join(' | ')).toBe(0);
  });
});

test.describe('Overview: states', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/(blindspots|busfactor|policy|structure|hotspots|overview)/, status: 500 }] } });

  test('Not available: the per-user cards say what turns them on, and say it calmly', async ({ page }) => {
    await open(page);
    for (const name of ['Pick up where you left off', 'Saved views', 'Since you last looked']) {
      const c = page.getByRole('region', { name, exact: true });
      await expect(c.getByText('Not available on this server')).toBeVisible();
      await expect(c.getByText(/^Turns on when/)).toBeVisible();
    }
  });

  test('Not available: with no structure or hotspots tool the card says so', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = body.tools.filter((t: string) => t !== 'structure' && t !== 'hotspots');
      await route.fulfill({ response: res, json: body });
    });
    await open(page);
    const c = page.getByRole('region', { name: 'Where changes are happening' });
    await expect(c.getByText('Not available on this server')).toBeVisible();
    await expect(c.getByText('Turns on when the server registers the structure or hotspots tool.')).toBeVisible();
  });

  test('Error: a failing tool shows what failed, a collapsed detail and Retry that works', async ({ page }) => {
    let failing = true;
    await page.route('**/api/v1/tools/hotspots', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await page.route('**/api/v1/tools/structure', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await page.route('**/api/v1/tools/blindspots', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await page.route('**/api/v1/tools/busfactor', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await page.route('**/api/v1/tools/policy', (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await open(page);
    const c = page.getByRole('region', { name: 'Needs attention' });
    await expect(c.getByRole('alert')).toContainText(/could not answer|Something went wrong/);
    await expect(c.getByText('Details')).toBeVisible();
    failing = false;
    await c.getByRole('button', { name: 'Retry' }).click();
    await waitForSettled(page);
    await expect(c.getByRole('alert')).toHaveCount(0);
    await expect(c.locator('a.row-i').first()).toBeVisible();
  });

  test('Partial: one failing source is named in a banner, the others still show', async ({ page }) => {
    await page.route('**/api/v1/tools/blindspots', (route) => route.fulfill({ status: 500, json: { error: 'boom' } }));
    await open(page);
    const c = page.getByRole('region', { name: 'Needs attention' });
    await expect(c.getByText('Some checks could not run.')).toBeVisible();
    await expect(c.getByText('No answer from blindspots.')).toBeVisible();
    await expect(c.locator('a.row-i').first()).toBeVisible();
  });

  test('Empty: when no tool finds anything the list says why and offers one action', async ({ page }) => {
    await page.route('**/api/v1/tools/blindspots', (route) => route.fulfill({ json: { tool: 'blindspots', text: 'none', result: { items: [] } } }));
    await page.route('**/api/v1/tools/busfactor', (route) => route.fulfill({ json: { tool: 'busfactor', text: 'none', result: { items: [] } } }));
    await page.route('**/api/v1/tools/policy', (route) => route.fulfill({ json: { tool: 'policy', text: 'Policy passed', result: { passed: true, errors: 0, warnings: 0, violations: [] } } }));
    await open(page);
    const c = page.getByRole('region', { name: 'Needs attention' });
    await expect(c.getByRole('heading', { name: 'Nothing needs you right now' })).toBeVisible();
    await expect(c.getByRole('link', { name: 'Open health' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Needs you' }).locator('.big')).toHaveText('0');
  });

  test('Loading: a skeleton shows after a pause, then the real card', async ({ page }) => {
    await page.route('**/api/v1/tools/overview', async (route) => { await new Promise((r) => setTimeout(r, 700)); await route.continue(); });
    await page.goto('/#/');
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Index', exact: true }).getByRole('status')).toBeVisible();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.getByRole('region', { name: 'Index', exact: true }).locator('.big')).toBeVisible();
  });

  test('No index: an unreadable overview offers the setup', async ({ page }) => {
    await page.route('**/api/v1/tools/overview', (route) => route.fulfill({ json: { tool: 'overview', text: 'nothing indexed', result: { summary: 'nothing indexed' } } }));
    await open(page);
    const c = page.getByRole('region', { name: 'Index', exact: true });
    await expect(c.getByRole('heading', { name: 'No index yet' })).toBeVisible();
    await c.getByRole('link', { name: 'Set up this project' }).click();
    expect(page.url()).toContain('#/setup/languages');
  });
});

test.describe('Overview: keyboard, spacing', () => {
  test('tab order follows the page and focus is visible', async ({ page }) => {
    await open(page);
    await expectFocusOnHeading(page, 'Overview');
    await page.keyboard.press('Tab');
    const first = await page.evaluate(() => { const a = document.activeElement as HTMLElement; return { name: a.innerText, ring: getComputedStyle(a).outlineStyle, w: getComputedStyle(a).outlineWidth }; });
    expect(first.name).toBe('Build a context pack');
    expect(first.ring).not.toBe('none');
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).innerText)).toBe('Ask about the code');
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).closest('section')?.getAttribute('aria-label') || (document.activeElement as HTMLElement).closest('section')?.getAttribute('aria-labelledby'))).toBeTruthy();
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await open(page);
    const v = await auditSpacing();
    expect(v, formatViolations(v)).toEqual([]);
  });
});
