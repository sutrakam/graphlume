// People and test coverage (#/people?tab=who|tests). Verified against the busfactor, owners, tests and graph tools of
// the fixture workspace (26 commits, four authors; ledger rests on one person).

import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { callTool, norm } from '../audits/read-verify';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';

async function serve(page: Page, opts: { hide?: string[]; writes?: boolean; slow?: Record<string, number>; fail?: string[] } = {}): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const r = await route.fetch();
    const j = await r.json();
    await route.fulfill({ response: r, json: { ...j, tools: j.tools.filter((t: string) => !(opts.hide || []).includes(t)), writes: opts.writes ?? j.writes } });
  });
  for (const [name, ms] of Object.entries(opts.slow || {})) {
    await page.route(`**/api/v1/tools/${name}`, async (route) => { await new Promise((r) => setTimeout(r, ms)); await route.fallback(); });
  }
  for (const name of opts.fail || []) await page.route(`**/api/v1/tools/${name}`, (route) => route.fulfill({ status: 500, json: { error: 'boom' } }));
}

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


const switcher = (page: Page) => page.getByRole('tablist', { name: 'People and tests views' });
const sqlRows = (text: string): Record<string, string>[] => {
  const lines = text.split('\n').filter((l) => l.trim().startsWith('|'));
  const cells = (l: string) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const head = cells(lines[0]);
  return lines.slice(2).map((l) => Object.fromEntries(cells(l).map((c, i) => [head[i], c])));
};
const sql = async (page: Page, query: string): Promise<Record<string, string>[]> => {
  const r = await callTool(page, 'graph', { query, limit: 200 });
  return sqlRows(String(r.text));
};

test.describe('who knows it', () => {
  test('the table is the busfactor answer, row for row', async ({ page }) => {
    await page.goto('/#/people');
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'People and test coverage');
    const { answer } = await callTool(page, 'busfactor', { months: 12, limit: 50 });
    const a = answer as { items: { name: string; path: string; why: string }[]; summary: string };
    const rows = page.getByRole('table', { name: 'Knowledge by module' }).locator('tbody tr');
    await expect(rows).toHaveCount(a.items.length);
    for (let i = 0; i < a.items.length; i += 1) {
      const it = a.items[i];
      const m = /bus factor (\d+): (\d+) commit\(s\) by (\d+) name\(s\); (.+?) (\d+)% \(last change here (\S+), idle/.exec(it.why) as RegExpExecArray;
      const cells = (await rows.nth(i).locator('td').allInnerTexts()).map(norm);
      expect(cells[0].replace(/\s/g, '')).toBe((it.name + it.path).replace(/\s/g, ''));
      expect(cells[1].endsWith(`${m[4]} ${m[5]}%${Number(m[3]) > 1 ? ` · ${m[3]} people` : ''}`)).toBe(true);
      await expect(rows.nth(i).getByRole('img', { name: m[4] })).toBeVisible();
      const bf = Number(m[1]);
      expect(cells[2]).toBe(bf <= 1 ? 'Only 1 person has changed it' : bf === 2 ? 'Thin: 2 people carry it' : `Well covered: ${bf} people`);
      expect(cells[3]).toMatch(/^(Today|Yesterday|\d+ (days|weeks|months|years) ago)$/);
      await expect(rows.nth(i).locator('td').nth(3).locator('.sub')).toHaveAttribute('title', m[6]);
      await expect(rows.nth(i).getByRole('link')).toHaveAttribute('href', `#/graph?focus=${it.path}`);
    }
    // the screen says how many were measured and how many were not, from the tool's own summary
    const measured = /^(\d+) of (\d+) measured/.exec(a.summary) as RegExpExecArray;
    const unmeasured = /(\d+) more had fewer than (\d+) commits/.exec(a.summary);
    const foot = `Showing ${measured[1]} of ${measured[2]} measured folders` + (unmeasured ? `. ${unmeasured[1]} more have fewer than ${unmeasured[2]} commits and are not measured.` : '');
    await expect(page.getByText(foot, { exact: true })).toBeVisible();
    // the window is a period, read from the tool's history_window and shown beside the figures
    const hw = (answer as { history_window: { months: number; commits: number; from: string; to: string; covered: boolean } }).history_window;
    expect(hw.months).toBe(12);
    expect(hw.covered).toBe(true);
    await expect(page.getByText(`Who changed it in the last 12 months: ${hw.commits} commits, ${hw.from} to ${hw.to}`, { exact: true })).toBeVisible();
  });

  test('the side card names the folder that rests on one person, with the tool’s caveat', async ({ page }) => {
    await page.goto('/#/people');
    await waitForSettled(page);
    const { answer } = await callTool(page, 'busfactor', { months: 12, limit: 50 });
    const top = (answer as { items: { name: string; path: string; why: string }[] }).items.find((i) => /bus factor 1:/.test(i.why));
    test.skip(!top, 'no folder rests on one person here');
    const m = /bus factor 1: (\d+) commit\(s\) by 1 name\(s\); (.+?) (\d+)%/.exec((top as { why: string }).why) as RegExpExecArray;
    const card = page.getByRole('region', { name: 'Worth knowing' });
    await expect(card).toContainText(`${(top as { name: string }).name} (${(top as { path: string }).path}) has a bus factor of 1: ${m[2]} made ${m[3]}% of its ${m[1]} recent commits.`);
    await expect(card).toContainText('This counts who changed the code, not who understands it.');
    await expect(page.getByRole('link', { name: 'Browse all folders' })).toHaveAttribute('href', '#/folders');
  });

  test('See who to ask about a function opens the symbol page of the most-called function', async ({ page }) => {
    await page.goto('/#/people');
    await waitForSettled(page);
    const link = page.getByRole('link', { name: 'See who to ask about a function' });
    await expect(link).toBeVisible();
    const href = (await link.getAttribute('href')) as string;
    expect(href).toMatch(/^#\/symbol\/[^?]+\?path=.+&line=\d+$/);
    await link.click();
    await expect.poll(() => page.evaluate(() => location.hash)).toBe(href);
  });
});

test.describe('what is tested', () => {
  test('the view switch is a tab list: URL, aria-selected, keyboard, Back and Forward', async ({ page }) => {
    await page.goto('/#/people');
    await waitForSettled(page);
    const who = switcher(page).getByRole('tab', { name: 'Who knows it' });
    const tested = switcher(page).getByRole('tab', { name: 'What is tested' });
    await expect(who).toHaveAttribute('aria-selected', 'true');
    const before = await captureView(page);
    await tested.click();
    await waitForSettled(page);
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/people?tab=tests');
    await expect(tested).toHaveAttribute('aria-selected', 'true');
    await expect(who).toHaveAttribute('aria-selected', 'false');
    await expect(page.getByRole('tabpanel')).toHaveAttribute('aria-labelledby', 'people-tab-tests');
    await expect(page.getByRole('heading', { level: 1, name: 'People and test coverage' })).toHaveCount(1);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
    // keyboard: arrow keys move between the two tabs, Enter opens
    await who.focus();
    await page.keyboard.press('ArrowRight');
    await expect(tested).toBeFocused();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => location.hash)).toBe('#/people?tab=tests');
  });

  test('each untested function is checked against the tests and owners tools', async ({ page }) => {
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    const table = page.getByRole('table', { name: 'Untested code many things depend on' });
    const rows = table.locator('tbody tr');
    const n = await rows.count();
    expect(n).toBeGreaterThan(0);
    let lastCallers = Infinity;
    for (let i = 0; i < n; i += 1) {
      const row = rows.nth(i);
      const link = row.getByRole('link');
      const href = (await link.getAttribute('href')) as string;
      const q = new URL('http://x/' + href.replace(/^#\//, '')).searchParams;
      const name = decodeURIComponent(href.replace(/^#\/symbol\//, '').split('?')[0]);
      const path = q.get('path') as string;
      const line = Number(q.get('line'));
      const cells = (await row.locator('td').allInnerTexts()).map(norm);
      expect(cells[0]).toBe(name);
      // "Called by": the number of different functions that call it, counted independently by symbol position
      const counted = await sql(page, `SELECT COUNT(DISTINCT e.src_id) AS n FROM edges e JOIN symbols s ON s.id = e.dst_id JOIN files f ON f.id = s.file_id WHERE e.kind = 'CALLS' AND s.name = '${name.replace(/'/g, "''")}' AND f.path = '${path}' AND s.start_line = ${line}`);
      expect(Number(cells[1]), `${name} callers`).toBe(Number(counted[0].n));
      expect(Number(cells[1])).toBeLessThanOrEqual(lastCallers);
      lastCallers = Number(cells[1]);
      // "Tests": counted by proof, never by name
      const t = (await callTool(page, 'tests', { symbol: name, path, line })).answer as { items: { confidence: string }[]; page?: { total: number } };
      const strong = (t.items || []).filter((x) => ['exact', 'high'].includes(x.confidence)).length;
      const total = t.page ? t.page.total : (t.items || []).length;
      expect(cells[2], `${name} tests`).toBe(strong === 0 ? (total === 0 ? 'None' : 'Name match only') : strong === 1 ? '1 test' : `${strong} tests`);
      expect(strong).toBeLessThanOrEqual(1);
      // "Ask": the person the owners tool puts first
      const o = (await callTool(page, 'owners', { symbol: name, path, line, limit: 1 })).answer as { items: { name: string }[] };
      await expect(row.locator('td').nth(3)).toContainText(o.items[0] ? o.items[0].name : '–');
    }
  });

  test('the folder chart is described in words and every number is checked against the index', async ({ page }) => {
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    const chart = page.getByRole('group', { name: /^Folders plotted by the share of calls into them that come from tests/ });
    await expect(chart).toBeVisible();
    const label = (await chart.getAttribute('aria-label')) as string;
    // ledger: its calls in, counted by explicit paths rather than by the screen's folder expression
    const rows = await sql(page, `SELECT SUM(fe.n) AS calls_in, SUM(CASE WHEN sf.path LIKE '%\\_test.%' ESCAPE '\\' THEN fe.n ELSE 0 END) AS from_tests, SUM(CASE WHEN sf.path NOT LIKE 'services/ledger/ledger/%' THEN fe.n ELSE 0 END) AS other FROM file_edges fe JOIN files sf ON sf.id = fe.src_file_id JOIN files df ON df.id = fe.dst_file_id WHERE fe.kind = 'CALLS' AND df.path LIKE 'services/ledger/ledger/%' AND df.path NOT LIKE '%\\_test.%' ESCAPE '\\'`);
    const calls = Number(rows[0].calls_in);
    const share = Math.round((Number(rows[0].from_tests) / calls) * 100);
    expect(label).toContain(`ledger: ${share}% from tests, ${Number(rows[0].other)} ${Number(rows[0].other) === 1 ? 'call' : 'calls'} from other folders`);
    await expect(chart.getByText('Risky and untested')).toBeVisible();
    await expect(page.getByText('Top-left is the danger zone')).toBeVisible();
  });

  test('Add real coverage is a write: it is not rendered, and with writes on it renders inert', async ({ page }) => {
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    await expect(page.getByRole('region', { name: 'Add real coverage' })).toHaveCount(0);
    await expect(page.getByText('Drop a file or browse')).toHaveCount(0);
    await expect(page.getByRole('region', { name: 'How tests are counted' })).toBeVisible();
    const page2 = await page.context().newPage();
    await serve(page2, { writes: true });
    await page2.goto(new URL('/#/people?tab=tests', page.url()).toString());
    await waitForSettled(page2);
    await expect(page2.getByRole('region', { name: 'Add real coverage' })).toBeVisible();
    await expect(page2.getByText('lcov, Go cover profile, Cobertura')).toBeVisible();
    await page2.close();
  });

  test('every link on the screen leads somewhere', async ({ page }) => {
    await page.goto('/#/people');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 3);
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    await expectNoDeadLinks(page, 3);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    for (const route of ['/#/people', '/#/people?tab=tests']) {
      await page.goto(route);
      await waitForSettled(page);
      const v = (await auditSpacing({ fitsViewport: route === '/#/people' })).filter((x) => !/\.sr-only$/.test(x.selector));
      expect(v, route + '\n' + formatViolations(v)).toEqual([]);
    }
  });
});

test.describe('states', () => {
  test('without the busfactor tool the first tab says Not available and names the tool', async ({ page }) => {
    await serve(page, { hide: ['busfactor'] });
    await page.goto('/#/people');
    await waitForSettled(page);
    await expect(page.getByText('Turns on when the server registers the busfactor tool.')).toBeVisible();
  });

  test('without the graph tool the second tab says Not available in both panels', async ({ page }) => {
    await serve(page, { hide: ['graph'] });
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    await expect(page.getByText('Turns on when the server registers the graph tool.')).toHaveCount(2);
    await expect(page.getByRole('region', { name: 'How tests are counted' })).toBeVisible();
  });

  test('a slow answer shows a skeleton of the layout, then the table', async ({ page }) => {
    await serve(page, { slow: { busfactor: 700 } });
    await page.goto('/#/people');
    await expect(page.getByRole('heading', { level: 1, name: 'People and test coverage' })).toBeVisible();
    await expect(page.getByText('Loading who changed what')).toBeAttached();
    await expect(page.getByRole('table', { name: 'Knowledge by module' })).toBeVisible();
  });
});

test.describe('a failing tool', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/busfactor/, status: 500 }] } });
  test('shows what failed, in words, with Retry', async ({ page }) => {
    await serve(page, { fail: ['busfactor'] });
    await page.goto('/#/people');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible();
    await expect(page.getByText('The server could not answer')).toBeVisible();
    // the title and what went wrong are two lines, never one run-together string
    expect(await page.getByRole('alert').locator('.banner-body').innerText()).toMatch(/^The server could not answer\n+boom$/);
  });
});

test.describe('regressions from the acceptance walk', () => {
  test('switching tabs while answers load never shows the cancellation as an error', async ({ page }) => {
    await serve(page, { slow: { graph: 600, busfactor: 600, tests: 400 } });
    for (const pause of [0, 150, 350, 700]) {
      await page.goto('/#/people');
      await expect(page.getByRole('heading', { level: 1, name: 'People and test coverage' })).toBeVisible();
      await page.waitForTimeout(pause);
      await switcher(page).getByRole('tab', { name: 'What is tested' }).click();
      await page.waitForTimeout(pause);
      await switcher(page).getByRole('tab', { name: 'Who knows it' }).click();
      await page.waitForTimeout(pause);
      await switcher(page).getByRole('tab', { name: 'What is tested' }).click();
      await waitForSettled(page);
      await expect(page.getByRole('table', { name: 'Untested code many things depend on' }).or(page.getByRole('heading', { name: 'The most-called functions are all tested' }))).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('alert')).toHaveCount(0);
      await expect(page.getByText(/aborted|Something went wrong/)).toHaveCount(0);
    }
  });

  test('Show all measured reads every page the busfactor tool has', async ({ page }) => {
    // The fixture measures few folders at the default minimum, so ask for every folder with one commit, one per page.
    await page.route('**/api/v1/tools/busfactor', async (route) => {
      const body = JSON.parse(route.request().postData() || '{}');
      await route.continue({ postData: JSON.stringify({ ...body, min_commits: 1, limit: body.offset ? body.limit : 1 }) });
    });
    await page.goto('/#/people');
    await waitForSettled(page);
    const { answer } = await callTool(page, 'busfactor', { months: 12, min_commits: 1, limit: 1 });
    const total = (answer as { page: { total: number } }).page.total;
    expect(total).toBeGreaterThan(1);
    const rows = page.getByRole('table', { name: 'Knowledge by module' }).locator('tbody tr');
    await expect(rows).toHaveCount(1);
    await page.getByRole('button', { name: 'Show all measured' }).click();
    await expect(rows).toHaveCount(total);
    await expect(page.getByText(new RegExp(`^Showing ${total} of ${total} measured folders`))).toBeVisible();
    await expect(page.getByRole('button', { name: 'Show all measured' })).toHaveCount(0);
  });

  test('chart points are named buttons that open the folder, and no two labels overlap', async ({ page }) => {
    await page.goto('/#/people?tab=tests');
    await waitForSettled(page);
    const chart = page.getByRole('group', { name: /^Folders plotted/ });
    const points = chart.getByRole('button');
    const n = await points.count();
    expect(n).toBeGreaterThan(0);
    const names = await points.evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') || ''));
    names.forEach((nm) => expect(nm).toMatch(/: \d+% of \d+ calls? come from tests; .* Show on graph$/));
    const boxes = await chart.locator('.sc-lbl').evaluateAll((els) => els.map((e) => { const r = e.getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom, text: e.textContent }; }));
    expect(new Set(boxes.map((b) => b.text)).size).toBe(boxes.length);
    for (let i = 0; i < boxes.length; i += 1) {
      for (let j = i + 1; j < boxes.length; j += 1) {
        const [a, b] = [boxes[i], boxes[j]];
        expect(a.l < b.r - 1 && b.l < a.r - 1 && a.t < b.b - 1 && b.t < a.b - 1, `labels ${a.text} and ${b.text} overlap`).toBe(false);
      }
    }
    // keyboard: focus a point and press Enter
    await points.first().focus();
    await expect(points.first()).toBeFocused();
    const folder = await points.first().getAttribute('data-folder');
    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => decodeURIComponent(location.hash))).toBe(`#/graph?focus=${folder}`);
  });
});
