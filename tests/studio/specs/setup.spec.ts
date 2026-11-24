// First-run setup (#/setup/<step>): five steps with the languages the index really holds. Nothing installs or builds here:
// controls that would are drawn only when the server has writes on.
import { test, expect } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { callTool } from '../audits/read-verify';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';
import type { Page } from '@playwright/test';

async function open(page: Page, hash = '/setup/languages') {
  await page.goto('/#' + hash);
  await waitForSettled(page, { timeout: 30_000 });
}

const STEPS = ['Find your languages', 'Choose your tools', 'Build the index', 'Connect your agents', 'Check it works'];
const rowsOf = (text: string) => {
  const lines = text.split('\n').filter((l) => l.startsWith('|'));
  const cols = lines[0].split('|').slice(1, -1).map((c) => c.trim());
  return lines.slice(2).map((l) => Object.fromEntries(l.split('|').slice(1, -1).map((c, i) => [cols[i], c.trim()])));
};
const NAMES: Record<string, string> = { go: 'Go', sql: 'SQL', typescript: 'TypeScript' };

// The oracle of what a compiler read: the coverage tool's per-language table (G1-01: the tier is the measured share).
async function languages(page: Page) {
  const stats = rowsOf((await callTool(page, 'graph', { query: 'SELECT language, files, definitions, relationships FROM run_language_stats WHERE files > 0 ORDER BY files DESC' })).text || '');
  const cov = ((await callTool(page, 'coverage')).answer as { languages?: { language: string; tier: string; compiler_files: number; compiler_tool?: string }[] }).languages || [];
  const tier = (lang: string) => (cov.find((c) => c.language === lang) || { tier: 'parsed' }).tier;
  const tool = (lang: string) => { const c = cov.find((x) => x.language === lang); return c && c.compiler_tool ? (c.compiler_tool.startsWith('go/types') ? 'Go type checker (built in)' : c.compiler_tool) : ''; };
  return stats.filter((s) => Number(s.definitions) > 0 || Number(s.relationships) > 0 || tier(s.language) !== 'parsed').map((s) => ({
    id: s.language, name: NAMES[s.language] ?? s.language, files: Number(s.files), definitions: Number(s.definitions), tier: tier(s.language), tool: tool(s.language), compiler: tier(s.language) === 'compiler',
  }));
}

test.describe('Setup: the wizard', () => {
  test('five steps, the first current; the shell is out of the way; the privacy note is there', async ({ page }) => {
    await open(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Here is what is in your project' })).toBeVisible();
    const aside = page.getByRole('complementary', { name: 'Setup progress' });
    for (const [i, name] of STEPS.entries()) await expect(aside.getByRole('link', { name: new RegExp(`^${i + 1}?\\s*${name}`) })).toBeVisible();
    await expect(aside.locator('a[aria-current="step"]')).toHaveText(/Find your languages/);
    await expect(aside.getByText('Your code stays on this computer')).toBeVisible();
    await expect(page.getByText('Step 1 of 5')).toBeVisible();
    // the board has no sidebar or top bar: they are hidden, not just covered
    await expect(page.getByRole('navigation', { name: 'Main navigation' })).toBeHidden();
    await expect(page.getByRole('banner')).toBeHidden();
  });

  test('step 1 lists the languages of the index with the files and definitions the tools count', async ({ page }) => {
    await open(page);
    const langs = await languages(page);
    expect(langs.length).toBeGreaterThan(1);
    await expect(page.getByText(`We found ${langs.length} languages.`)).toBeVisible();
    for (const l of langs) {
      const card = page.getByRole('region', { name: l.name, exact: true });
      await expect(card).toContainText(`${l.files} ${l.files === 1 ? 'file' : 'files'}`);
      await expect(card).toContainText(`${l.definitions} ${l.definitions === 1 ? 'definition' : 'definitions'} found.`);
    }
  });

  test('Continue and Back walk the steps; the URL, the heading, the focus and Back and Forward all agree', async ({ page }) => {
    await open(page);
    const first = await captureView(page);
    await clickByRole(page, 'link', 'Continue to choose your tools');
    await waitForSettled(page);
    expect(page.url()).toContain('#/setup/tools');
    await expectFocusOnHeading(page, 'Choose the tools that make answers exact');
    const second = await captureView(page);
    await expectBackForward(page, first, second);
    await clickByRole(page, 'link', 'Back');
    await waitForSettled(page);
    expect(page.url()).toContain('#/setup/languages');
  });

  test('every step is reachable from the list, with the right heading and "Step n of 5"', async ({ page }) => {
    await open(page);
    const ids = ['languages', 'tools', 'index', 'agents', 'check'];
    const headings = ['Here is what is in your project', 'Choose the tools that make answers exact', 'Build the index', 'Connect your agents', 'Check that it works'];
    for (let i = 0; i < 5; i++) {
      await page.getByRole('complementary', { name: 'Setup progress' }).getByRole('link', { name: new RegExp(STEPS[i]) }).click();
      await waitForSettled(page);
      expect(page.url()).toContain('#/setup/' + ids[i]);
      await expect(page.getByRole('heading', { level: 1, name: headings[i] })).toBeVisible();
      await expect(page.getByText(`Step ${i + 1} of 5`)).toBeVisible();
      await expect(page.getByRole('complementary', { name: 'Setup progress' }).locator('a[aria-current="step"]')).toHaveText(new RegExp(STEPS[i]));
    }
  });

  test('an unknown step goes to the first', async ({ page }) => {
    await open(page, '/setup/nonsense');
    expect(page.url()).toContain('#/setup/languages');
  });
});

test.describe('Setup: tools, index, agents, check', () => {
  test('step 2: fully compiler-read languages are Ready and name their tool; partly read ones show the share; the rest are Parsed only', async ({ page }) => {
    await open(page, '/setup/tools');
    const langs = await languages(page);
    for (const l of langs) {
      const card = page.getByRole('region', { name: l.name, exact: true });
      if (l.tier === 'compiler') { await expect(card.getByText('Ready')).toBeVisible(); await expect(card).toContainText(l.tool); await expect(card.getByText('Exact')).toBeVisible(); }
      else if (l.tier === 'partial') { await expect(card.getByText(/^Partly checked · /)).toBeVisible(); await expect(card).not.toContainText('Ready'); await expect(card.getByText('Exact', { exact: true })).toHaveCount(0); }
      else { await expect(card.getByText('Parsed only')).toBeVisible(); await expect(card).toContainText('No compiler tool ran for this language'); }
    }
    const full = langs.filter((l) => l.tier === 'compiler').length;
    await expect(page.getByText(new RegExp(`^${full} of ${langs.length} languages are fully checked by a compiler`))).toBeVisible();
    await expect(page.getByRole('switch')).toHaveCount(0);
  });

  // G1-01: a language a compiler read in a sliver of its files is not Exact or Ready.
  test('step 2: a language a compiler read in 1 of 268 files shows that share, not Exact / Ready', async ({ page }) => {
    await page.route('**/api/v1/tools/coverage', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      const langs = (body.result.languages || []) as Record<string, unknown>[];
      langs.forEach((l) => { if (l.language === 'typescript') Object.assign(l, { files: 268, compiler_files: 1, compiler_share: 1 / 268, tier: 'partial' }); });
      await route.fulfill({ response: res, json: body });
    });
    await open(page, '/setup/tools');
    const card = page.getByRole('region', { name: 'TypeScript', exact: true });
    await expect(card.getByText('Partly checked · <1%')).toBeVisible();
    await expect(card).toContainText('1 of 268 files (under 1%)');
    await expect(card.getByText('Ready', { exact: true })).toHaveCount(0);
    await expect(card.getByText('Exact', { exact: true })).toHaveCount(0);
    await open(page, '/setup/languages');
    await expect(page.getByRole('region', { name: 'TypeScript', exact: true }).getByText('Exact', { exact: true })).toHaveCount(0);
  });

  // G1-02: a timed-out query is an error with Retry, never a silent "Parsed only".
  test('step 2: a coverage call that times out is shown as an error with Retry, and Retry works', async ({ page }) => {
    let failing = true;
    await page.route('**/api/v1/tools/coverage', (route) => (failing
      ? route.fulfill({ json: { tool: 'coverage', text: 'query: context deadline exceeded', is_error: true } })
      : route.continue()));
    await open(page, '/setup/tools');
    await expect(page.getByRole('alert')).toBeVisible();
    await expect(page.getByText('Parsed only')).toHaveCount(0);
    failing = false;
    await page.getByRole('button', { name: 'Retry' }).click();
    await waitForSettled(page);
    await expect(page.getByRole('alert')).toHaveCount(0);
    await expect(page.getByRole('region', { name: 'Go', exact: true })).toBeVisible();
  });

  // G1-16 and G1-18: one main landmark; the action bar stays in view while the list scrolls.
  test('setup has one main landmark and its action bar is pinned to the bottom', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 420 });
    await open(page, '/setup/tools');
    await expect(page.getByRole('main')).toHaveCount(1);
    const pinned = await page.evaluate(() => {
      const root = document.querySelector('.su-root') as HTMLElement;
      root.scrollTop = 0;
      const foot = (document.querySelector('.su-foot') as HTMLElement).getBoundingClientRect();
      return { position: getComputedStyle(document.querySelector('.su-foot') as HTMLElement).position, inView: foot.bottom <= window.innerHeight + 1 };
    });
    expect(pinned).toEqual({ position: 'sticky', inView: true });
  });

  test('step 2 with writes on: a language with no compiler tool offers an inert switch, named for it', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.writes = true;
      await route.fulfill({ response: res, json: body });
    });
    await open(page, '/setup/tools');
    const langs = await languages(page);
    const parsed = langs.filter((l) => l.tier === 'parsed');
    await expect(page.getByRole('switch')).toHaveCount(parsed.length);
    for (const l of parsed) await expect(page.getByRole('switch', { name: `Set up a compiler tool for ${l.name}` })).toHaveAttribute('aria-checked', 'false');
  });

  test('step 3 shows the index figures of the overview tool and tells how to rebuild', async ({ page }) => {
    await open(page, '/setup/index');
    const ov = (await callTool(page, 'overview')).answer as { summary: string };
    const m = /^(.*?) — (\d+) files, (\d+) symbols, (\d+) relationships/.exec(ov.summary)!;
    const card = page.getByRole('region', { name: 'The index' });
    await expect(card).toContainText(m[1]);
    await expect(card).toContainText(`${m[3]} symbols in ${m[2]} files and ${m[4]} links`);
    await expect(card.getByText('Up to date')).toBeVisible();
    await expect(card.getByRole('meter', { name: 'Index built' })).toBeVisible();
    await expect(card.getByText(/graphlume index/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Rebuild the index' })).toHaveCount(0);
  });

  test('step 4 says agent connections are not available and links to agent activity', async ({ page }) => {
    await open(page, '/setup/agents');
    await expect(page.getByText('Not available on this server')).toBeVisible();
    await expect(page.getByText('Turns on when the server can read and write agent connections.')).toBeVisible();
    await clickByRole(page, 'link', 'Open agent activity');
    expect(page.url()).toContain('#/agents');
  });

  test('step 5 runs real checks; the figures equal the coverage tool; Open the overview ends the wizard and brings the shell back', async ({ page }) => {
    await open(page, '/setup/check');
    const cov = (await callTool(page, 'coverage')).answer as { summary: string };
    const m = /resolved (\d+) of (\d+) references.*?\(([\d.]+)%\), (\d+) of them by an imported compiler index/.exec(cov.summary)!;
    const checks = page.getByRole('region', { name: 'Links between code are resolved' });
    await expect(checks).toContainText(`${Math.round(Number(m[3]))}% of ${m[2]} references were bound to a definition, ${m[4]} proved by a compiler.`);
    await expect(checks.getByText('Passed')).toBeVisible();
    await expect(page.getByRole('region', { name: 'The index can be read' }).getByText('Passed')).toBeVisible();
    await expect(page.getByText('Everything GraphLume checked is working.')).toBeVisible();
    await clickByRole(page, 'link', 'Open the overview');
    await waitForSettled(page);
    expect(page.url()).toMatch(/#\/$/);
    await expect(page.getByRole('navigation', { name: 'Main navigation' })).toBeVisible();
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
  });
});

test.describe('Setup: states', () => {
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/(graph|coverage|overview)/, status: 500 }] } });

  test('Not available: with no graph or coverage tool step 1 says so', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = body.tools.filter((t: string) => t !== 'graph' && t !== 'coverage');
      await route.fulfill({ response: res, json: body });
    });
    await open(page);
    await expect(page.getByText('Not available on this server')).toBeVisible();
    await expect(page.getByText('Turns on when the server registers the graph or coverage tool.')).toBeVisible();
  });

  test('Error: a failing tool says what failed and Retry works', async ({ page }) => {
    let failing = true;
    await page.route(/\/api\/v1\/tools\/(graph|coverage)$/, (route) => (failing ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.continue()));
    await open(page);
    await expect(page.getByRole('alert')).toBeVisible();
    failing = false;
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.getByRole('region', { name: 'Go', exact: true })).toBeVisible();
  });

  test('Empty: with no index step 1 and step 3 say so and what to run', async ({ page }) => {
    await page.route('**/api/v1/tools/overview', (route) => route.fulfill({ json: { tool: 'overview', text: 'nothing indexed', result: { summary: 'nothing indexed' } } }));
    await open(page, '/setup/index');
    await expect(page.getByRole('heading', { name: 'No index yet' })).toBeVisible();
    await expect(page.getByText('Build one with “graphlume index” in this project, then come back.')).toBeVisible();
  });

  test('Loading: a skeleton shows while the languages are read', async ({ page }) => {
    await page.route('**/api/v1/tools/graph', async (route) => { await new Promise((r) => setTimeout(r, 700)); await route.continue(); });
    await page.goto('/#/setup/languages');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(page.getByRole('status')).toBeVisible();
    await waitForSettled(page, { timeout: 30_000 });
    await expect(page.getByRole('region', { name: 'Go', exact: true })).toBeVisible();
  });
});

test.describe('Setup: keyboard and layout', () => {
  test('keyboard: focus starts on the heading; Tab reaches Back then Continue; Shift+Tab reaches the step list; focus is visible', async ({ page }) => {
    await open(page, '/setup/tools');
    await expectFocusOnHeading(page, 'Choose the tools that make answers exact');
    const at = () => page.evaluate(() => { const a = document.activeElement as HTMLElement; return { n: (a.innerText || '').replace(/\s+/g, ' ').trim(), ring: getComputedStyle(a).outlineStyle }; });
    const seen: string[] = [];
    for (let i = 0; i < 2; i++) {
      await page.keyboard.press('Tab');
      const d = await at();
      expect(d.ring, `focus ring on ${d.n}`).not.toBe('none');
      seen.push(d.n);
    }
    expect(seen).toEqual(['Back', 'Continue to build the index']);
    await page.getByRole('heading', { level: 1 }).focus();
    await page.keyboard.press('Shift+Tab');
    const back = await at();
    expect(back.n).toBe('5 Check it works');
    expect(back.ring).not.toBe('none');
    for (let i = 0; i < 4; i++) await page.keyboard.press('Shift+Tab');
    expect((await at()).n).toBe('Find your languages (done)');
  });

  for (const step of ['languages', 'tools', 'index', 'agents', 'check']) {
    test(`step ${step} passes the spacing audit at 1440x960`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await open(page, '/setup/' + step);
      const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});
