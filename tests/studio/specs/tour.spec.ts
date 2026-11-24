// Guided tour. Steps come from the `tour` tool (equal to `graphlume tour --json`), code from `definition`, decisions
// from `adr`. A server without these tools is simulated by removing them from the capabilities: the screen shows
// Not available. Stubs are used only for states the fixture cannot produce (no ADR files, an empty tour, a failing tool).
import { execFileSync } from 'child_process';
import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { graphlumeBin } from '../fixtures/env';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, clickByRole, expectBackForward, expectFocusOnHeading, waitForSettled } from '../helpers';

interface Stop { entry: string; where: string; routes?: string[]; steps?: { name: string; depth: number; confidence: string; called_at: string }[] }
interface Doc { index_revision: number; stops: Stop[] }

function cliTour(project: string): Doc {
  return JSON.parse(execFileSync(graphlumeBin(), ['tour', '--json', '--project', project], { encoding: 'utf8' }));
}

/** Register extra tools in the capabilities and answer them from `answers`. */
async function stubTools(page: Page, answers: Record<string, () => object>, extra: string[] = Object.keys(answers)): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const j = await res.json();
    j.tools = [...new Set([...(j.tools as string[]), ...extra])];
    await route.fulfill({ response: res, json: j });
  });
  for (const [name, answer] of Object.entries(answers)) {
    await page.route('**/api/v1/tools/' + name, (route) => route.fulfill({ json: answer() }));
  }
}
const tourAnswer = (doc: Doc) => () => ({ tool: 'tour', text: 'tour', result: doc, is_error: false });

async function requireTools(page: Page, ...names: string[]): Promise<void> {
  const caps = await (await page.request.get('/api/v1/studio/capabilities')).json();
  for (const n of names) test.skip(!(caps.tools as string[]).includes(n), `the server does not register the ${n} tool`);
}
/** Simulates a server that lacks some tools. */
async function withoutTools(page: Page, ...names: string[]): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route) => {
    const res = await route.fetch();
    const j = await res.json();
    j.tools = (j.tools as string[]).filter((t) => !names.includes(t));
    await route.fulfill({ response: res, json: j });
  });
}
const split = (w: string) => { const m = /^(.*):(\d+)$/.exec(w)!; return { path: m[1], line: Number(m[2]) }; };
const stepsNav = (page: Page) => page.getByRole('navigation', { name: 'Tour steps' });

test.describe('Guided tour: a server without the tools', () => {
  test('#/tour opens the tour and says Not available, with no request to the missing tool', async ({ page }) => {
    await withoutTools(page, 'tour', 'adr');
    let asked = 0;
    page.on('request', (r) => { if (/\/tools\/(tour|adr)$/.test(r.url())) asked += 1; });
    await page.goto('/#/tour');
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/tour\/entry-points\/1$/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Guided tour');
    await expectFocusOnHeading(page, 'Guided tour');
    await expect(page.getByRole('region', { name: 'Guided tour' })).toContainText('Not available on this server');
    await expect(page.getByRole('region', { name: 'Guided tour' })).toContainText('Turns on when the server registers the tour tool.');
    await expect(page.getByRole('alert')).toHaveCount(0);
    expect(asked).toBe(0);
  });

  test('decisions are Not available without the adr tool; lessons always are, with no Add button', async ({ page }) => {
    await requireTools(page, 'tour');
    await withoutTools(page, 'adr');
    await page.goto('/#/tour/entry-points/2');
    await waitForSettled(page);
    const dec = page.getByRole('region', { name: 'Decisions' });
    await expect(dec).toContainText('Not available on this server');
    await expect(dec).toContainText('Turns on when the server registers the adr tool.');
    const les = page.getByRole('region', { name: 'Lessons learned' });
    await expect(les).toContainText('Not available on this server');
    await expect(les).toContainText('Turns on when the server stores lessons learned');
    await expect(page.getByRole('button', { name: 'Add' })).toHaveCount(0);
  });
});

test.describe('Guided tour', () => {
  test('steps list: one link per stop, the current one marked, entry and place shown', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/3');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Guided tour: entry points');
    await expectFocusOnHeading(page, 'Guided tour: entry points');
    const nav = stepsNav(page);
    await expect(nav).toContainText(`${doc.stops.length} steps`);
    const links = nav.getByRole('link');
    await expect(links).toHaveCount(doc.stops.length);
    for (let i = 0; i < doc.stops.length; i += 1) {
      await expect(links.nth(i)).toHaveAttribute('href', `#/tour/entry-points/${i + 1}`);
      await expect(links.nth(i)).toContainText(doc.stops[i].entry);
      await expect(links.nth(i)).toContainText(doc.stops[i].where);
      if (i === 2) await expect(links.nth(i)).toHaveAttribute('aria-current', 'step');
      else await expect(links.nth(i)).not.toHaveAttribute('aria-current');
    }
    await expect(nav.locator('[aria-current="step"]')).toHaveCount(1);
    await expect(page.getByText(`Step 3 of ${doc.stops.length}`, { exact: true })).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Breadcrumb' }).or(page.locator('header, [role="banner"]')).first()).toContainText(`Step 3 · ${doc.stops[2].entry}`);
  });

  test('the current step: heading, a reading from the data, and the real code excerpt', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    for (const n of [1, 5, doc.stops.length]) {
      const stop = doc.stops[n - 1];
      await page.goto(`/#/tour/entry-points/${n}`);
      await waitForSettled(page);
      const main = page.getByRole('region', { name: `Step ${n} of ${doc.stops.length}: ${stop.entry}` });
      await expect(main.getByRole('heading', { level: 2, name: stop.entry })).toBeVisible();
      await expect(main).toContainText(`Entry point ${stop.entry} starts at ${stop.where}.`);
      for (const r of stop.routes ?? []) await expect(main).toContainText(r);
      // Code: the same lines, with the same numbers, as the definition tool answers.
      const { path, line } = split(stop.where);
      const def = await (await page.request.post('/api/v1/tools/definition', { data: { name: stop.entry, path, line } })).json();
      const item = (def.result.items as any[]).find((i) => i.excerpt);
      const code = page.getByRole('region', { name: `Source of ${stop.entry}` });
      if (!item) { await expect(code).toContainText('holds no source excerpt'); continue; }
      const lines = (item.excerpt as string).replace(/\n$/, '').split('\n');
      await expect(code.locator('.cl')).toHaveCount(lines.length);
      for (let i = 0; i < lines.length; i += 1) {
        await expect(code.locator('.cl').nth(i).locator('.ln')).toHaveText(String(item.line + i));
        expect((await code.locator('.cl > span').nth(2 * i + 1).innerText()).replace(/\s+$/, '')).toBe(lines[i].replace(/\t/g, '    ').replace(/\s+$/, ''));
      }
      await expect(code.locator('.cl').first()).toHaveClass(/hl/);
      await expect(code).toContainText(path);
    }
  });

  test('"What it calls" lists every call of the stop with its level, certainty and place', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    const n = doc.stops.findIndex((s) => (s.steps ?? []).some((t) => t.depth === 2)) + 1;
    expect(n).toBeGreaterThan(0);
    await requireTools(page, 'tour');
    await page.goto(`/#/tour/entry-points/${n}`);
    await waitForSettled(page);
    const stop = doc.stops[n - 1];
    const table = page.getByRole('table', { name: `What ${stop.entry} calls` });
    const rows = table.locator('tbody tr');
    await expect(rows).toHaveCount(stop.steps!.length);
    for (let i = 0; i < stop.steps!.length; i += 1) {
      const t = stop.steps![i];
      await expect(rows.nth(i).getByRole('link')).toHaveText(t.name);
      await expect(rows.nth(i).locator('td').nth(1)).toHaveText(t.depth === 1 ? 'Direct' : `Level ${t.depth}`);
      await expect(rows.nth(i).locator('td').nth(2)).toContainText(t.confidence.charAt(0).toUpperCase() + t.confidence.slice(1));
      await expect(rows.nth(i).locator('td').nth(3)).toHaveText(t.called_at);
    }
  });

  test('a stop with no calls says so, and shows no empty table', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    const n = doc.stops.findIndex((s) => !s.steps || s.steps.length === 0) + 1;
    test.skip(n === 0, 'every stop of this fixture has calls');
    await requireTools(page, 'tour');
    await page.goto(`/#/tour/entry-points/${n}`);
    await waitForSettled(page);
    await expect(page.getByText('The index holds no call from it')).toBeVisible();
    await expect(page.getByRole('table')).toHaveCount(0);
  });

  test('Previous and Next: disabled at the start, absent at the end, exact with Back and Forward', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/1');
    await waitForSettled(page);
    await expect(page.getByRole('button', { name: 'Previous step' })).toBeDisabled();
    const before = await captureView(page);
    await clickByRole(page, 'link', 'Next step');
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/tour\/entry-points\/2$/);
    await expect(page.getByText(`Step 2 of ${doc.stops.length}`, { exact: true })).toBeVisible();
    await expect(page.getByText('Next: ' + doc.stops[2].entry)).toBeVisible();
    const after = await captureView(page);
    await expectBackForward(page, before, after);
    await clickByRole(page, 'link', 'Previous step');
    await waitForSettled(page);
    await expect(page).toHaveURL(/#\/tour\/entry-points\/1$/);
    await page.goto(`/#/tour/entry-points/${doc.stops.length}`);
    await waitForSettled(page);
    await expect(page.getByRole('link', { name: 'Next step' })).toHaveCount(0);
    await expect(page.getByText('This is the last step')).toBeVisible();
  });

  test('every step link opens its step; Back and Forward are exact', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/1');
    await waitForSettled(page);
    for (let i = 1; i < doc.stops.length; i += 1) {
      const before = await captureView(page);
      await stepsNav(page).getByRole('link').nth(i).click();
      await waitForSettled(page);
      await expect(page).toHaveURL(new RegExp(`#/tour/entry-points/${i + 1}$`));
      await expect(stepsNav(page).locator('[aria-current="step"]')).toContainText(doc.stops[i].where);
      const after = await captureView(page);
      await expectBackForward(page, before, after);
      await page.goForward().catch(() => undefined);
      await waitForSettled(page);
    }
  });

  test('Open symbol page links to the entry\'s symbol page', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/6');
    await waitForSettled(page);
    const stop = doc.stops[5];
    const link = page.getByRole('link', { name: 'Open symbol page' });
    await expect(link).toHaveAttribute('href', `#/symbol/${encodeURIComponent(stop.entry)}?path=${split(stop.where).path}`);
    await link.click();
    await expect(page).toHaveURL(new RegExp(`#/symbol/${encodeURIComponent(stop.entry)}`));
  });

  test('out-of-range steps go to the nearest one; an unknown tour says so', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/99');
    await waitForSettled(page);
    await expect(page).toHaveURL(new RegExp(`#/tour/entry-points/${doc.stops.length}$`));
    await page.goto('/#/tour/nope/1');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: /There is no tour called/ })).toBeVisible();
    await clickByRole(page, 'link', 'Open the tour');
    await expect(page).toHaveURL(/#\/tour\/entry-points\/1$/);
  });

  test('the real tour tool answers exactly what `graphlume tour --json` prints', async ({ page, studio }) => {
    await requireTools(page, 'tour');
    const real = await (await page.request.post('/api/v1/tools/tour', { data: {} })).json();
    expect(real.is_error).toBe(false);
    expect(real.result).toEqual(cliTour(studio.project));
  });

  test('decisions: the real adr tool is asked, and an empty repository says so', async ({ page }) => {
    await requireTools(page, 'tour', 'adr');
    const real = await (await page.request.post('/api/v1/tools/adr', { data: {} })).json();
    const n = (real.result?.adrs ?? []).length;
    await page.goto('/#/tour/entry-points/2');
    await waitForSettled(page);
    const dec = page.getByRole('region', { name: 'Decisions' });
    await expect(dec).toContainText(`${n} decision${n === 1 ? '' : 's'}`);
    if (n === 0) await expect(dec).toContainText('The repository holds no decision records.');
    else await expect(dec.locator('.row-i')).toHaveCount(n);
    await expect(page.getByRole('region', { name: 'Lessons learned' })).toContainText('Not available on this server');
  });

  test('decisions: records are listed with status, title, summary and file (answer shape from the Record struct)', async ({ page }) => {
    await requireTools(page, 'tour');
    await stubTools(page, {
      adr: () => ({ tool: 'adr', text: 'adr', is_error: false, result: { adrs: [
        { number: 14, title: 'Capture must be idempotent', status: 'accepted', date: '2026-03-01', path: 'docs/adr/0014-capture.md', summary: 'A retry must never charge twice.' },
        { number: 0, title: 'Retries', status: 'proposed', date: '', path: 'docs/decisions/retries.md' },
      ] } }),
    });
    await page.goto('/#/tour/entry-points/2');
    await waitForSettled(page);
    const dec = page.getByRole('region', { name: 'Decisions' });
    await expect(dec).toContainText('2 decisions');
    await expect(dec).toContainText('ADR-14 · Capture must be idempotent');
    await expect(dec).toContainText('Accepted');
    await expect(dec).toContainText('A retry must never charge twice.');
    await expect(dec).toContainText('docs/adr/0014-capture.md · 2026-03-01');
    await expect(dec).toContainText('Proposed');
    await expect(dec.getByText('Retries', { exact: true })).toBeVisible();
  });

  test('an empty tour says so; a failing tour shows an error with Retry', async ({ page }) => {
    await stubTools(page, { tour: tourAnswer({ index_revision: 1, stops: [] }) });
    await page.goto('/#/tour/entry-points/1');
    await waitForSettled(page);
    await expect(page.getByRole('heading', { name: 'The index has no entry points to tour' })).toBeVisible();
  });

  test.describe('failing', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/tour/, status: 500 }] } });
    test('error with Retry', async ({ page, studio }) => {
      const doc = cliTour(studio.project);
      let fail = true;
      await page.route('**/api/v1/studio/capabilities', async (route) => {
        const res = await route.fetch();
        const j = await res.json();
        j.tools = [...new Set([...(j.tools as string[]), 'tour'])];
        await route.fulfill({ response: res, json: j });
      });
      await page.route('**/api/v1/tools/tour', (route) => (fail ? route.fulfill({ status: 500, json: { error: { code: 'x', message: 'boom' } } }) : route.fulfill({ json: tourAnswer(doc)() })));
      await page.goto('/#/tour/entry-points/1');
      await waitForSettled(page);
      await expect(page.getByRole('alert')).toContainText('The server could not answer');
      fail = false;
      await page.getByRole('button', { name: 'Retry' }).click();
      await expect(stepsNav(page)).toBeVisible();
    });
  });

  test('loading: a slow tour shows a skeleton first', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await stubTools(page, {}, ['tour']);
    await page.route('**/api/v1/tools/tour', async (route) => { await new Promise((r) => setTimeout(r, 700)); await route.fulfill({ json: tourAnswer(doc)() }); });
    await page.goto('/#/tour/entry-points/1');
    await expect(page.getByRole('status').filter({ hasText: 'Loading the tour' })).toBeAttached();
    await waitForSettled(page);
    await expect(stepsNav(page)).toBeVisible();
  });

  test('keyboard: the step links and Next are reachable in order, Enter follows a link', async ({ page, studio }) => {
    const doc = cliTour(studio.project);
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/1');
    await waitForSettled(page);
    await stepsNav(page).getByRole('link').nth(1).focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/#\/tour\/entry-points\/2$/);
    await waitForSettled(page);
    await page.getByRole('link', { name: 'Next step' }).focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/#\/tour\/entry-points\/3$/);
  });

  test('spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await requireTools(page, 'tour');
    await page.goto('/#/tour/entry-points/3');
    await waitForSettled(page);
    const v = (await auditSpacing()).filter((x) => !/\.sr-only/.test(x.selector));
    expect(v, formatViolations(v)).toEqual([]);
  });
});
