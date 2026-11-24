// Graph screen (#/graph): six lenses, canvas interaction, keyboard, table twin, export, states, spacing, performance.
// Runs on the synthetic fixture. Functions, Impact and Trace read definition/callers/callees/impact/trace/tests/owners;
// Folders, Matrix and Risk read `structure`. Where a test needs a tool answer the fixture cannot give (a server without
// `structure`, a 500, thousands of folders) the request is answered by the test itself and the test says so.
import type { Locator, Page, Route } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, clickByRole, expectBackForward, findControl, waitForSettled } from '../helpers';

const FOCUS = 'PaymentService.Capture';
const FOLDER = 'services/checkout-api/internal';

// ---- helpers --------------------------------------------------------------------------------

async function open(page: Page, hash: string): Promise<void> {
  await page.goto('/#/graph' + hash);
  await ready(page);
}

/** Settled, and either a graph is drawn or a state (not available, empty, error, picker) is shown. */
async function ready(page: Page): Promise<void> {
  await waitForSettled(page, { timeout: 30_000 });
  await expect(page.locator('.gx-svg .gx-node, .gx-state:not([hidden]), .gx-twin:not([hidden])').first()).toBeAttached({ timeout: 30_000 });
  await waitForSettled(page, { timeout: 30_000 });
}

async function tool(page: Page, name: string, args: object): Promise<any> {
  const res = await page.request.post(`/api/v1/tools/${name}`, { data: args });
  expect(res.ok(), `${name} answered ${res.status()}`).toBe(true);
  const body = await res.json();
  return body.result ?? body;
}

const lens = (page: Page, name: string): Locator => page.getByRole('group', { name: 'Lens' }).getByRole('button', { name, exact: true });
const inspector = (page: Page): Locator => page.getByRole('complementary', { name: 'Details of the selected item' });
const canvas = (page: Page): Locator => page.getByRole('group', { name: 'Graph', exact: true });
const esc = (s: string): string => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const fn = (page: Page, name: string): Locator => canvas(page).getByRole('button', { name: new RegExp(`^(Function|Test) ${esc(name)},`) });
const folder = (page: Page, path: string): Locator => canvas(page).getByRole('button', { name: new RegExp(`^(Folder|Files directly in) ${esc(path)},`) });
const hash = (page: Page): Promise<string> => page.evaluate(() => window.location.hash);
const param = async (page: Page, key: string): Promise<string | null> => new URLSearchParams((await hash(page)).split('?')[1] || '').get(key);
const transform = (page: Page): Promise<string> => page.locator('.gx-world').getAttribute('transform').then((t) => t || '');
const scale = async (page: Page): Promise<number> => Number(/scale\(([\d.]+)\)/.exec(await transform(page))?.[1] ?? NaN);

/** Make the server look like one without the `structure` tool (the capabilities answer is edited; nothing else changes). */
async function withoutStructure(page: Page): Promise<void> {
  await page.route('**/api/v1/studio/capabilities', async (route: Route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.tools = (body.tools || []).filter((t: string) => t !== 'structure');
    await route.fulfill({ response: res, json: body });
  });
}

// ---- Functions -------------------------------------------------------------------------------

test.describe('Functions', () => {
  test('draws the callers and callees of the focus; every count equals the tool answers', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Graph' })).toHaveCount(1);
    await expect(lens(page, 'Functions')).toHaveAttribute('aria-pressed', 'true');

    const def = await tool(page, 'definition', { name: FOCUS });
    const callers = await tool(page, 'callers', { name: FOCUS, path: def.items[0].path, line: def.items[0].line, limit: 200 });
    const callees = await tool(page, 'callees', { name: FOCUS, path: def.items[0].path, line: def.items[0].line, limit: 200 });
    const tests = await tool(page, 'tests', { symbol: FOCUS, limit: 5 });

    // headers say how many; the distinct callers are boxes
    const headers = await page.locator('.gx-decor .gx-hdr').allTextContents();
    expect(headers.join(' | ')).toContain(`CALLED BY · ${callers.page.total}`);
    expect(headers.join(' | ')).toContain(`${callees.page.total}`);
    const distinct = (rows: any[]): number => new Set(rows.map((r) => r.name)).size;
    const boxes = await page.locator('.gx-node.s-box').count();
    const more = await page.locator('.gx-node.s-more').count();
    expect(boxes).toBeLessThanOrEqual(distinct(callers.items) + distinct(callees.items));
    expect(boxes + (more ? 1 : 0)).toBeGreaterThan(0);
    for (const c of callers.items.slice(0, 3)) await expect(fn(page, c.name)).toBeVisible();

    // the inspector shows the focus with the tools' own totals
    const side = inspector(page);
    await expect(side).toContainText(FOCUS);
    await expect(side.getByText('Callers', { exact: true }).locator('xpath=preceding-sibling::span')).toHaveText(String(callers.page.total));
    await expect(side.getByText('Calls', { exact: true }).locator('xpath=preceding-sibling::span')).toHaveText(String(callees.page.total));
    await expect(side.getByText('Tests', { exact: true }).locator('xpath=preceding-sibling::span')).toHaveText(String(tests.page.total));
    await expect(side.getByRole('link', { name: 'Open full page' })).toHaveAttribute('href', `#/symbol/${FOCUS}`);
    await expect(side.getByRole('link', { name: `All ${callers.page.total} callers`, exact: true })).toBeVisible();
    await expect(side.getByRole('link', { name: 'Plan a safe change' })).toBeVisible();
    await expect(side.getByRole('link', { name: 'Who owns it' })).toBeVisible();
    await expect(side).toContainText('What we couldn’t see.');
  });

  test('a click selects (URL and inspector agree), Back and Forward reproduce the view', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    const before = await captureView(page);
    await fn(page, 'CaptureHandler.Serve').click();
    await expect.poll(() => param(page, 'sel')).toBe('CaptureHandler.Serve');
    await expect(inspector(page).getByText('CaptureHandler.Serve', { exact: true }).first()).toBeVisible();
    await expect(fn(page, 'CaptureHandler.Serve')).toHaveAttribute('aria-current', 'true');
    // the selected link names both ends and what proves it
    await expect(inspector(page)).toContainText('CaptureHandler.Serve → PaymentService.Capture');
    await expect(inspector(page).getByRole('link', { name: /capture\.go:19/ })).toBeVisible();
    await expect(inspector(page).getByText('Exact', { exact: true })).toBeVisible();
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('double-click opens the symbol page', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await fn(page, 'CaptureHandler.Serve').dblclick();
    await expect.poll(() => hash(page)).toBe('#/symbol/CaptureHandler.Serve');
  });

  test('"Follow this function" moves the focus; Esc clears the selection', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`);
    await inspector(page).getByRole('button', { name: 'Follow this function' }).click();
    await expect.poll(() => param(page, 'focus')).toContain('CaptureHandler.Serve');
    expect(await param(page, 'sel')).toBeNull();
    await ready(page);
    await page.locator('.gx-node.s-box').first().click();
    await expect.poll(() => param(page, 'sel')).toBeTruthy();
    await page.keyboard.press('Escape');
    await expect.poll(() => param(page, 'sel')).toBeNull();
  });

  test('a name shared by several definitions asks which one', async ({ page }) => {
    await open(page, '?lens=functions&focus=Get');
    await expect(page.getByRole('heading', { name: /Several functions are named Get/ })).toBeVisible();
    const rows = page.locator('.gx-cand');
    expect(await rows.count()).toBeGreaterThan(1);
    await rows.first().click();
    await ready(page);
    expect(await param(page, 'focus')).toMatch(/^.+@.+:\d+$/);
    await expect(page.getByRole('heading', { name: /Several functions/ })).toHaveCount(0);
  });

  test('an unknown name says so; no focus starts from the most called function', async ({ page }) => {
    await open(page, '?lens=functions&focus=NoSuchThing');
    await expect(page.getByRole('heading', { name: 'No function named NoSuchThing' })).toBeVisible();
    await open(page, '?lens=functions');
    await expect.poll(() => param(page, 'focus')).toBeTruthy();
    await expect(page.locator('.gx-svg .gx-node.s-focus')).toHaveCount(1);
  });

  test('the Links menu hides tests from the callers', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await expect(fn(page, 'TestCapture_Happy')).toBeVisible();
    await page.getByRole('button', { name: 'Links', exact: true }).click();
    await page.getByRole('menuitemcheckbox', { name: 'Tests' }).click();
    await expect.poll(() => param(page, 'links')).toBe('callers,calls');
    await expect(fn(page, 'TestCapture_Happy')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toBeHidden();
  });

  test('the Certainty menu narrows the lines; the legend names every style', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    const legend = page.getByRole('group', { name: 'Legend' });
    for (const w of ['Exact', 'High', 'Medium', 'Low']) await expect(legend).toContainText(w);
    await page.getByRole('button', { name: 'Certainty', exact: true }).click();
    await page.getByRole('menuitemradio', { name: 'Exact only' }).click();
    await expect.poll(() => param(page, 'conf')).toBe('exact');
    await ready(page);
    expect(await page.locator('.gx-edge.t-medium, .gx-edge.t-low').count()).toBe(0);
    expect(await page.locator('.gx-edge.t-exact').count()).toBeGreaterThan(0);
  });
});

// ---- Impact ----------------------------------------------------------------------------------

test.describe('Impact', () => {
  test('rings by distance; counts equal the impact answer', async ({ page }) => {
    await open(page, `?lens=impact&focus=${FOCUS}`);
    const imp = await tool(page, 'impact', { symbol: FOCUS, limit: 200, min_confidence: 'low' });
    const kinds = (k: string): number => imp.items.filter((i: any) => i.kind === k).length;
    const labels = await page.locator('.gx-ring-l').allTextContents();
    expect(labels.find((l) => l.startsWith('DIRECT'))).toBe(`DIRECT · ${kinds('direct')}`);
    if (kinds('dispatch')) expect(labels.join('|')).toContain(`THROUGH AN INTERFACE · ${kinds('dispatch')}`);
    expect(await page.locator('.gx-node.s-dot').count()).toBe(imp.items.length);
    await expect(page.getByRole('region', { name: 'What you’re seeing' })).toContainText('could be affected by a change here');
    // a dot says its certainty in its name, and its shape differs from the others
    const first = page.locator('.gx-node.s-dot').first();
    await expect(first).toHaveAttribute('aria-label', /Exact|High|Medium|Low/);
  });

  test('the chosen dot selects; its name shows on selection', async ({ page }) => {
    await open(page, `?lens=impact&focus=${FOCUS}`);
    await canvas(page).getByRole('button', { name: /^Calls it directly: Serve/ }).click();
    await expect.poll(() => param(page, 'sel')).toBe('Serve');
    await expect(inspector(page)).toContainText('Serve');
  });
});

// ---- Trace -----------------------------------------------------------------------------------

test.describe('Trace', () => {
  test('asks where the path should end, then draws every hop with its certainty', async ({ page }) => {
    await open(page, '?lens=trace&focus=CaptureHandler.Serve');
    await expect(page.getByRole('heading', { name: 'Where should the path end?' })).toBeVisible();
    await page.getByRole('textbox', { name: 'To' }).fill('Post');
    await page.getByRole('button', { name: 'Trace', exact: true }).click();
    await expect.poll(() => param(page, 'to')).toBe('Post');
    await ready(page);
    const tr = await tool(page, 'trace', { from: 'CaptureHandler.Serve', to: 'Post' });
    const hops = tr.items.filter((i: any) => / -> /.test(i.name)).length;
    await expect(page.locator('.gx-edge-g')).toHaveCount(hops);
    await expect(page.locator('.gx-decor .gx-hdr').first()).toContainText(/SHORTEST PATH · \d+ HOPS?/);
    await expect(page.locator('.gx-edge-l').first()).toHaveText(/exact|high|medium|low/);
    await page.locator('.gx-edge-g').first().click();
    await expect.poll(() => param(page, 'sel')).toContain('>');
    await expect(inspector(page)).toContainText('Selected link');
  });

  test('says when there is no route', async ({ page }) => {
    await open(page, '?lens=trace&focus=RetryWorker.Run&to=Post');
    await expect(page.getByRole('heading', { name: /No route found to Post/ })).toBeVisible();
  });
});

// ---- Folders, Matrix, Risk (structure) ---------------------------------------------------------

test.describe('Folders, Matrix and Risk', () => {
  test('Folders: boxes for the folders inside, dashed boxes for the ones outside, counts equal the tool', async ({ page }) => {
    await open(page, `?lens=folders&focus=${FOLDER}`);
    const st = await tool(page, 'structure', { path: FOLDER, depth: 1, include_subfolders: true, limit: 500 });
    expect(await page.locator('.gx-node.s-folder:not(:has(.outside))').count()).toBeGreaterThanOrEqual(st.folders.length);
    for (const f of st.folders) await expect(folder(page, f.path)).toBeVisible();
    // the lines carry the calls: a pill with the count, width follows it
    const maxCalls = Math.max(...st.edges.map((e: any) => e.calls));
    await expect(page.locator('.gx-pill.always', { hasText: String(maxCalls) }).first()).toBeAttached();
    // the inspector sums what it shows
    await expect(inspector(page)).toContainText('This folder holds');
    const symbols = st.folders.reduce((t: number, f: any) => t + f.symbols, 0);
    await expect(inspector(page)).toContainText(`${symbols} symbols`);
  });

  test('click selects a folder; double-click goes inside; the scope bar, URL and Backspace agree', async ({ page }) => {
    await open(page, '?lens=folders&focus=services');
    await folder(page, 'services/checkout-api').click();
    await expect.poll(() => param(page, 'sel')).toBe('services/checkout-api');
    await expect(inspector(page).getByText('services/checkout-api', { exact: true }).first()).toBeVisible();
    await expect(inspector(page)).toContainText('Selected folder');
    const before = await captureView(page);
    await folder(page, 'services/checkout-api').dblclick();
    await expect.poll(() => param(page, 'focus')).toBe('services/checkout-api');
    expect(await param(page, 'sel')).toBeNull();
    await ready(page);
    const scope = page.getByRole('region', { name: 'Folder scope' });
    await expect(scope.getByText('checkout-api', { exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(scope.getByRole('link', { name: 'services', exact: true })).toBeVisible();
    const after = await captureView(page);
    await page.keyboard.press('Backspace');
    await expect.poll(() => param(page, 'focus')).toBe('services');
    await ready(page);
    await expect(scope.getByText('services', { exact: true })).toHaveAttribute('aria-current', 'page');
    await page.goBack();
    await page.goBack();
    await ready(page);
    expect(await captureView(page)).toEqual(before);
    await page.goForward();
    await ready(page);
    expect(await captureView(page)).toEqual(after);
  });

  test('a scope bar link moves up one level and the folder list opens from the bar', async ({ page }) => {
    await open(page, `?lens=folders&focus=${FOLDER}`);
    const scope = page.getByRole('region', { name: 'Folder scope' });
    await scope.getByRole('link', { name: 'services', exact: true }).click();
    await expect.poll(() => param(page, 'focus')).toBe('services');
    await expect(scope.getByRole('link', { name: 'Open folder list' })).toHaveAttribute('href', '#/folders?focus=services');
  });

  test('"Pick a sibling folder" lists the folders next to this one', async ({ page }) => {
    await open(page, '?lens=folders&focus=services/checkout-api');
    await page.getByRole('button', { name: 'Pick a sibling folder' }).click();
    await expect(page.getByRole('menuitemradio', { name: 'ledger' })).toBeVisible();
    await page.getByRole('menuitemradio', { name: 'ledger' }).click();
    await expect.poll(() => param(page, 'focus')).toBe('services/ledger');
  });

  test('Matrix: rows call columns, each cell says how many and how sure', async ({ page }) => {
    await open(page, `?lens=matrix&focus=${FOLDER}`);
    const st = await tool(page, 'structure', { path: FOLDER, depth: 1, include_subfolders: true, limit: 500 });
    const inside = new Set(st.folders.map((f: any) => f.path));
    const edge = st.edges.find((e: any) => inside.has(e.from) && inside.has(e.to));
    const cell = canvas(page).getByRole('button', { name: new RegExp(`^${esc(edge.from.split('/').pop())} calls ${esc(edge.to.split('/').pop())} ${edge.calls} times`) });
    await expect(cell).toBeVisible();
    await cell.click();
    await expect(inspector(page)).toContainText('Selected link');
    await expect(inspector(page)).toContainText(`${edge.calls} times`);
  });

  test('Risk: every box names its risk in words', async ({ page }) => {
    await open(page, '?lens=risk&focus=services');
    const st = await tool(page, 'structure', { path: 'services', depth: 1, include_subfolders: true, limit: 500 });
    for (const f of st.folders) {
      const word = f.risk[0].toUpperCase() + f.risk.slice(1);
      await expect(folder(page, f.path)).toHaveAttribute('aria-label', new RegExp(`${word} risk`));
    }
    await expect(page.getByRole('group', { name: 'Legend' })).toContainText('High risk');
  });

  test('without the structure tool these lenses say "Not available on this server" and nothing else breaks', async ({ page }) => {
    await withoutStructure(page);
    for (const l of ['folders', 'matrix', 'risk']) {
      await open(page, `?lens=${l}`);
      await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
      await expect(page.locator('.gx-state')).toContainText('structure tool');
      await expect(inspector(page)).toContainText('needs a tool this server does not have yet');
    }
    await lens(page, 'Functions').click();
    await expect.poll(() => param(page, 'lens')).toBe('functions');
    await ready(page);
    await expect(page.locator('.gx-svg .gx-node.s-focus')).toHaveCount(1);
  });

  test('a folder with nothing inside says so and offers a way up', async ({ page }) => {
    await open(page, 'focus=nope&lens=folders'.replace(/^/, '?'));
    await expect(page.getByRole('heading', { name: 'No folders inside nope' })).toBeVisible();
    await page.getByRole('button', { name: 'Go up one level' }).click();
    await expect.poll(() => param(page, 'focus')).toBeNull();
  });
});

// ---- Toolbar, keys, pan and zoom --------------------------------------------------------------

test.describe('Controls', () => {
  test('every lens button switches; the keys 1 to 6 do the same; focus and URL stay consistent', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    for (const [name, id] of [['Impact', 'impact'], ['Functions', 'functions'], ['Trace a path', 'trace']] as const) {
      await lens(page, name).click();
      await expect.poll(() => param(page, 'lens')).toBe(id);
      await expect(lens(page, name)).toHaveAttribute('aria-pressed', 'true');
    }
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await page.locator('body').click({ position: { x: 5, y: 5 } });
    await page.keyboard.press('3');
    await expect.poll(() => param(page, 'lens')).toBe('impact');
    await page.keyboard.press('2');
    await expect.poll(() => param(page, 'lens')).toBe('functions');
    await page.keyboard.press('4');
    await expect.poll(() => param(page, 'lens')).toBe('matrix');
    await ready(page);
    await page.keyboard.press('5');
    await expect.poll(() => param(page, 'lens')).toBe('risk');
    await page.keyboard.press('1');
    await expect.poll(() => param(page, 'lens')).toBe('folders');
    await page.keyboard.press('6');
    await expect.poll(() => param(page, 'lens')).toBe('trace');
  });

  test('the zoom buttons, the wheel, a drag and F change the view; Fit puts it back', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await expect.poll(() => scale(page)).toBeGreaterThan(0);
    const fitted = await scale(page);
    await clickByRole(page, 'button', 'Zoom in');
    await expect.poll(() => scale(page)).toBeGreaterThan(fitted);
    await clickByRole(page, 'button', 'Zoom out');
    await clickByRole(page, 'button', 'Zoom out');
    await expect.poll(() => scale(page)).toBeLessThan(fitted);
    await clickByRole(page, 'button', 'Fit to screen');
    await expect.poll(async () => Math.abs((await scale(page)) - fitted) < 0.001).toBe(true);

    const box = (await canvas(page).boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, -400);
    await expect.poll(() => scale(page)).toBeGreaterThan(fitted);

    const t0 = await transform(page);
    await page.mouse.move(box.x + 300, box.y + 200);
    await page.mouse.down();
    await page.mouse.move(box.x + 380, box.y + 260, { steps: 6 });
    await page.mouse.up();
    expect(await transform(page)).not.toBe(t0);
    expect(await param(page, 'sel')).toBeNull();

    await page.keyboard.press('f');
    await expect.poll(async () => Math.abs((await scale(page)) - fitted) < 0.001).toBe(true);
  });

  test('the minimap and the legend are there, named, and the minimap moves the view', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await expect(page.getByRole('group', { name: 'Minimap' })).toBeVisible();
    await clickByRole(page, 'button', 'Zoom in');
    await clickByRole(page, 'button', 'Zoom in');
    const t0 = await transform(page);
    const mm = (await page.locator('.gx-mm-svg').boundingBox())!;
    await page.mouse.click(mm.x + 10, mm.y + 10);
    await expect.poll(() => transform(page)).not.toBe(t0);
  });

  test('keyboard: Tab reaches the canvas, arrows move between boxes, Enter selects, Shift+Enter opens', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await page.getByRole('button', { name: 'Fit to screen' }).focus();
    await fn(page, 'CaptureHandler.Serve').focus();
    // exactly one box is a tab stop (roving focus)
    expect(await page.locator('.gx-node[tabindex="0"]').count()).toBe(1);
    await page.keyboard.press('ArrowRight');
    await expect(page.locator('.gx-node.s-focus')).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(page.locator('.gx-node.s-box:focus')).toHaveCount(1);
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('ArrowLeft');
    await expect(page.locator('.gx-node.s-box[data-key^="L:"]:focus')).toHaveCount(1); // back on a caller
    await fn(page, 'CaptureHandler.Serve').focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => param(page, 'sel')).toBe('CaptureHandler.Serve');
    await page.keyboard.press('Shift+Enter');
    await expect.poll(() => hash(page)).toBe('#/symbol/CaptureHandler.Serve');
    await page.goBack();
    await ready(page);
    await page.keyboard.press('Escape');
  });

  test('"+N more" expands in place and can be reached by keyboard', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    const more = canvas(page).getByRole('button', { name: /^Show \d+ more called functions/ });
    await expect(more).toBeVisible();
    const before = await page.locator('.gx-node.s-box').count();
    await more.focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => page.locator('.gx-node.s-box').count()).toBeGreaterThan(before);
    await expect(canvas(page).getByRole('button', { name: /^Show \d+ more called functions/ })).toHaveCount(0);
  });
});

// ---- Table twin ----------------------------------------------------------------------------------

test.describe('Table twin', () => {
  test('every lens has a real table with a caption; rows equal the edges; Back returns to the canvas', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    const before = await captureView(page);
    await page.getByRole('button', { name: 'Table', exact: true }).click();
    await expect.poll(() => param(page, 'view')).toBe('table');
    const table = page.getByRole('table', { name: /Links of PaymentService\.Capture/ });
    await expect(table).toBeVisible();
    const def = await tool(page, 'definition', { name: FOCUS });
    const args = { name: FOCUS, path: def.items[0].path, line: def.items[0].line, limit: 200 };
    const callers = await tool(page, 'callers', args);
    const callees = await tool(page, 'callees', args);
    await expect(table.locator('tbody tr')).toHaveCount(callers.items.length + callees.items.length);
    await expect(table.getByRole('columnheader', { name: 'How sure' })).toBeVisible();
    await expect(table.locator('.cf').first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Table', exact: true })).toHaveAttribute('aria-pressed', 'true');
    // a row selects, its first link opens
    await table.locator('tbody tr').first().locator('td').nth(3).click();
    await expect.poll(() => param(page, 'sel')).toBeTruthy();
    await page.goBack();
    await page.goBack();
    await ready(page);
    expect(await captureView(page)).toEqual(before);

    for (const l of ['impact', 'matrix', 'risk', 'folders']) {
      await open(page, `?lens=${l}&focus=${l === 'impact' ? FOCUS : FOLDER}&view=table`);
      expect(await page.getByRole('table').count(), `${l} has a table`).toBeGreaterThan(0);
      for (const t of await page.getByRole('table').all()) await expect(t.locator('caption')).not.toBeEmpty();
    }
    await open(page, '?lens=trace&focus=CaptureHandler.Serve&to=Post&view=table');
    await expect(page.getByRole('table', { name: /hop by hop/ })).toBeVisible();
  });

  test('folder tables list the edges with all four certainty counts, and the folders', async ({ page }) => {
    await open(page, `?lens=folders&focus=${FOLDER}&view=table`);
    const st = await tool(page, 'structure', { path: FOLDER, depth: 1, include_subfolders: true, limit: 500 });
    const edges = page.getByRole('table', { name: /Calls between the folders/ });
    for (const h of ['From', 'To', 'Calls', 'Exact', 'High', 'Medium', 'Low']) await expect(edges.getByRole('columnheader', { name: h })).toBeVisible();
    const listed = new Set(st.folders.map((f: any) => f.path));
    const relevant = st.edges.filter((e: any) => e.calls > 0 && e.from !== e.to && (listed.has(e.from) || listed.has(e.to)));
    await expect(edges.locator('tbody tr')).toHaveCount(relevant.length);
    await expect(page.getByRole('table', { name: /^Folders in/ }).locator('tbody tr')).toHaveCount(st.folders.length);
  });
});

// ---- Export, pin -------------------------------------------------------------------------------------

test.describe('Export and pin', () => {
  test('Export saves SVG and PNG, and copies SVG, entirely in the browser', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await open(page, `?lens=functions&focus=${FOCUS}`);
    const exportMenu = page.getByRole('button', { name: 'Export', exact: true });

    await exportMenu.click();
    const svgDl = page.waitForEvent('download');
    await page.getByRole('menuitem', { name: 'Download SVG' }).click();
    const svg = await svgDl;
    expect(svg.suggestedFilename()).toMatch(/^graph-functions-.*\.svg$/);
    const text = (await require('fs').promises.readFile((await svg.path())!, 'utf8')) as string;
    expect(text).toMatch(/^<svg[^>]+xmlns="http:\/\/www\.w3\.org\/2000\/svg"/);
    expect(text).toContain('PaymentService.Capture');
    expect(text).not.toMatch(/var\(--/);
    expect(text).toContain('stroke');

    await exportMenu.click();
    const pngDl = page.waitForEvent('download');
    await page.getByRole('menuitem', { name: 'Download PNG' }).click();
    const png = await pngDl;
    const bytes = (await require('fs').promises.readFile((await png.path())!)) as Buffer;
    expect(bytes.subarray(1, 4).toString()).toBe('PNG');
    expect(bytes.length).toBeGreaterThan(2000);

    await exportMenu.click();
    await page.getByRole('menuitem', { name: 'Copy as SVG' }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toMatch(/^<svg/);
    await expect(page.getByText('Copied the graph as SVG.')).toBeVisible();
  });

  test('Pin view is hidden without the per-user store and shown with it', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await expect(page.getByRole('button', { name: 'Pin view' })).toHaveCount(0);
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.phases = { ...(body.phases || {}), store: true };
      await route.fulfill({ response: res, json: body });
    });
    await page.reload();
    await ready(page);
    await expect(page.getByRole('button', { name: 'Pin view' })).toBeVisible();
  });
});

// ---- States --------------------------------------------------------------------------------------------

test.describe('States', () => {
  test('loading shows a skeleton after 150 ms, never an empty canvas', async ({ page }) => {
    await page.route('**/api/v1/tools/callers', async (route) => {
      await new Promise((r) => setTimeout(r, 900));
      await route.continue();
    });
    await page.goto(`/#/graph?lens=functions&focus=${FOCUS}`);
    await expect(page.locator('.gx-skel')).toBeVisible({ timeout: 5000 });
    await ready(page);
    await expect(page.locator('.gx-skel')).toHaveCount(0);
  });

  test('an error names what failed, hides the detail, and Retry works', async ({ page }) => {
    let fail = true;
    await page.route('**/api/v1/tools/callees', async (route) => {
      if (fail) await route.fulfill({ status: 500, json: { error: 'the index is busy' } });
      else await route.continue();
    });
    page.on('response', () => undefined);
    await page.goto(`/#/graph?lens=functions&focus=${FOCUS}`);
    await expect(page.getByRole('alert')).toContainText('The server could not answer');
    await expect(page.locator('details.err-detail summary')).toBeVisible();
    fail = false;
    await page.getByRole('button', { name: 'Retry' }).click();
    await ready(page);
    await expect(page.locator('.gx-svg .gx-node.s-focus')).toHaveCount(1);
  });
  test.use({ diagOptions: { allowResponses: [{ url: /tools\/callees/, status: 500 }] } });

  test('a function nothing calls and that calls nothing still shows itself', async ({ page }) => {
    await open(page, '?lens=functions&focus=main@services/ledger/cmd/ledger/main.go:23');
    await expect(page.locator('.gx-svg .gx-node.s-focus')).toHaveCount(1);
  });
});

// ---- The click inventory (docs/internal/studio-click-inventory.csv, board Graph, CK-Graph-01 to 26) -----------------
// Every control of the board is clicked once and has to do something visible; the ones that navigate are checked with Back and Forward.

test.describe('Click inventory', () => {
  async function followAndReturn(page: Page, link: Locator, route: RegExp, leaves = false): Promise<void> {
    const before = await captureView(page);
    await link.click();
    await expect.poll(() => hash(page)).toMatch(route);
    if (leaves) await expect(page.getByRole('heading', { level: 1 }).first()).not.toHaveText('Graph'); // the other screen has taken over
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))); // the router has told the screen
    await waitForSettled(page);
    const after = await captureView(page);
    expect(after.hash).not.toBe(before.hash);
    await expectBackForward(page, before, after);
  }

  test('CK-Graph-01 to 03: the scope bar links and "Open folder list"', async ({ page }) => {
    await open(page, `?lens=folders&focus=${FOLDER}`);
    const scope = page.getByRole('region', { name: 'Folder scope' });
    const links = scope.getByRole('link');
    await followAndReturn(page, links.first(), /^#\/graph\?lens=folders$/); // the project: the top of the tree
    await ready(page);
    await open(page, `?lens=folders&focus=${FOLDER}`);
    await followAndReturn(page, scope.getByRole('link', { name: 'services', exact: true }), /focus=services$/);
    await ready(page);
    await followAndReturn(page, scope.getByRole('link', { name: 'Open folder list' }), /^#\/folders\?focus=services$/, true);
  });

  test('CK-Graph-04 to 11: the inspector links go where their words say', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`);
    const side = inspector(page);
    await expect(side.getByRole('link', { name: 'Who owns it' })).toBeVisible();
    await followAndReturn(page, side.getByRole('link', { name: 'Open full page' }), /^#\/symbol\/CaptureHandler\.Serve$/, true);
    const cases: [string, RegExp][] = [
      ['Build context pack', /^#\/pack\?task=CaptureHandler\.Serve$/],
      ['capture.go:19', /^#\/symbol\/CaptureHandler\.Serve$/],
      ['Tables it can reach', /^#\/symbol\/CaptureHandler\.Serve\?tab=tables$/],
      ['Plan a safe change', /^#\/refactor\/rename\?name=CaptureHandler\.Serve$/],
      ['Who owns it', /^#\/people$/],
    ];
    for (const [name, route] of cases) {
      await open(page, `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`);
      await expect(side.getByRole('link', { name: 'Who owns it' })).toBeVisible();
      await followAndReturn(page, side.getByRole('link', { name: new RegExp(`^${esc(name)}`) }).first(), route, true);
    }
    await open(page, `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`);
    await expect(side.getByRole('link', { name: 'Who owns it' })).toBeVisible();
    await followAndReturn(page, side.getByRole('link', { name: /^(All \d+ callers?|Who calls it \(none recorded\))$/ }), /\?tab=callers$/, true);
    await open(page, `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`);
    await expect(side.getByRole('link', { name: 'Who owns it' })).toBeVisible();
    await followAndReturn(page, side.getByRole('link', { name: /tests? that cover it$/ }), /\?tab=tests$/, true);
  });

  test('CK-Graph-12 to 20: the sibling picker, the six lenses and both menus', async ({ page }) => {
    await open(page, '?lens=folders&focus=services/checkout-api');
    await page.getByRole('button', { name: 'Pick a sibling folder' }).click();
    await expect(page.getByRole('menu')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toBeHidden();
    for (const [name, id] of [['Functions', 'functions'], ['Impact', 'impact'], ['Matrix', 'matrix'], ['Risk', 'risk'], ['Trace a path', 'trace'], ['Folders', 'folders']] as const) {
      const before = await captureView(page);
      await clickByRole(page, 'button', name, { within: { role: 'group', name: 'Lens' } });
      await expect.poll(() => param(page, 'lens')).toBe(id);
      await expect(lens(page, name)).toHaveAttribute('aria-pressed', 'true');
      await expect(lens(page, name)).toBeVisible();
      const after = await captureView(page);
      expect(after.hash).not.toBe(before.hash);
    }
    for (const name of ['Certainty', 'Links']) {
      for (const l of ['functions', 'impact', 'folders', 'matrix', 'risk', 'trace']) {
        await open(page, `?lens=${l}&focus=${l === 'folders' || l === 'matrix' || l === 'risk' ? 'services' : FOCUS}${l === 'trace' ? '&to=Post' : ''}`);
        await page.getByRole('button', { name, exact: true }).click();
        await expect(page.getByRole('menu')).toBeVisible();
        expect(await page.getByRole('menu').locator('[role^="menuitem"], p').count(), `${name} in ${l} has something to choose or read`).toBeGreaterThan(0);
        await page.keyboard.press('Escape');
        await expect(page.getByRole('menu')).toBeHidden();
        await expect(page.getByRole('button', { name, exact: true })).toBeFocused();
      }
    }
  });

  test('CK-Graph-21 to 26: Pin view, Export, Trace and the zoom buttons all respond', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.phases = { ...(body.phases || {}), store: true };
      await route.fulfill({ response: res, json: body });
    });
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await page.getByRole('button', { name: 'Pin view' }).click();
    await expect(page.getByText(/pinned view/i)).toBeVisible();
    const s0 = await scale(page);
    await clickByRole(page, 'button', 'Zoom in');
    await expect.poll(() => scale(page)).toBeGreaterThan(s0);
    await clickByRole(page, 'button', 'Fit to screen');
    await expect.poll(async () => Math.abs((await scale(page)) - s0) < 0.001).toBe(true);
    await page.getByRole('button', { name: 'Export', exact: true }).click();
    await expect(page.getByRole('menuitem')).toHaveCount(4);
    await page.keyboard.press('Escape');
    await open(page, '?lens=trace&focus=CaptureHandler.Serve&to=Post');
    await page.getByRole('textbox', { name: 'To' }).fill('Charge');
    await clickByRole(page, 'button', 'Trace', { exact: true });
    await expect.poll(() => param(page, 'to')).toBe('Charge');
  });
});

// ---- Spacing audit, visual -------------------------------------------------------------------------------

test.describe('Spacing', () => {
  for (const [name, q] of [
    ['functions', `?lens=functions&focus=${FOCUS}&sel=CaptureHandler.Serve`],
    ['impact', `?lens=impact&focus=${FOCUS}`],
    ['trace', '?lens=trace&focus=CaptureHandler.Serve&to=Post'],
    ['folders', `?lens=folders&focus=${FOLDER}&sel=${FOLDER}/payments`],
    ['matrix', `?lens=matrix&focus=${FOLDER}`],
    ['risk', '?lens=risk&focus=services'],
    ['table', `?lens=functions&focus=${FOCUS}&view=table`],
  ] as const) {
    test(`${name} passes the spacing audit`, async ({ page, auditSpacing }) => {
      test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
      await open(page, q);
      const v = await auditSpacing();
      expect(v, formatViolations(v)).toEqual([]);
    });
  }
});

// ---- Performance: a very large graph ------------------------------------------------------------------------

test.describe('Large graphs', () => {
  const N = 6000;
  /** This test answers `structure` itself with 6,000 synthetic folders and 20,000 links (the fixture has seven). */
  async function bigStructure(page: Page): Promise<void> {
    await page.route('**/api/v1/tools/structure', async (route) => {
      const folders = Array.from({ length: N }, (_, i) => ({
        path: `big/f${i}`, name: `f${i}`, kind: 'folder', language: 'go', files: 1 + (i % 9), symbols: 6000 - i, calls_out: i % 40, calls_in: i % 25,
        tested_pct: i % 100, risk: ['low', 'medium', 'high'][i % 3], owners: [],
      }));
      const edges = Array.from({ length: 20_000 }, (_, i) => {
        const calls = 1 + (i % 37);
        return { from: `big/f${i % N}`, to: `big/f${(i * 7 + 3) % N}`, calls, exact: calls, high: 0, medium: 0, low: 0 };
      }).filter((e) => e.from !== e.to);
      await route.fulfill({ json: { tool: 'structure', is_error: false, text: '', result: { root: 'big', folders, edges, truncated: false, total_folders: N, notes: [] } } });
    });
  }

  test('never draws more than 300 boxes; the rest is "+N more"; panning stays smooth', async ({ page }, testInfo) => {
    await bigStructure(page);
    await open(page, '?lens=folders&focus=big');
    const drawn = await page.locator('.gx-svg .gx-node').count();
    expect(drawn).toBeLessThanOrEqual(300);
    await expect(canvas(page).getByRole('button', { name: /^Show [\d,]+ more folders/ })).toBeVisible();
    await expect(page.locator('.gx-insight-n')).toContainText(`largest of ${N.toLocaleString('en-US')} folders`);

    // pan with the mouse for two seconds and measure frame times
    await page.evaluate(() => {
      const w = window as unknown as { __frames: number[] };
      w.__frames = [];
      let last = performance.now();
      const tick = (t: number): void => { w.__frames.push(t - last); last = t; requestAnimationFrame(tick); };
      requestAnimationFrame(tick);
    });
    const box = (await canvas(page).boundingBox())!;
    await page.mouse.move(box.x + 400, box.y + 400);
    await page.mouse.down();
    for (let i = 0; i < 120; i++) await page.mouse.move(box.x + 400 + Math.sin(i / 8) * 250, box.y + 400 + Math.cos(i / 8) * 150);
    await page.mouse.up();
    const frames = await page.evaluate(() => (window as unknown as { __frames: number[] }).__frames.slice(5));
    const avg = frames.reduce((a, b) => a + b, 0) / frames.length;
    const sorted = [...frames].sort((a, b) => a - b);
    const p95 = sorted[Math.floor(sorted.length * 0.95)];
    await testInfo.attach('pan-frames.json', { body: JSON.stringify({ drawnNodes: drawn, frames: frames.length, avgMs: +avg.toFixed(2), p95Ms: +p95.toFixed(2), fps: +(1000 / avg).toFixed(1) }), contentType: 'application/json' });
    expect(1000 / avg, `average ${avg.toFixed(1)} ms per frame`).toBeGreaterThan(30);

    // expanding adds boxes but never past the cap
    for (let i = 0; i < 6; i++) {
      const b = canvas(page).getByRole('button', { name: /^Show [\d,]+ more folders/ });
      if (!(await b.count())) break;
      await b.focus(); // a graph this size does not fit the screen: the keyboard reaches what the mouse would have to pan to
      await page.keyboard.press('Enter');
    }
    expect(await page.locator('.gx-svg .gx-node').count()).toBeLessThanOrEqual(300);
  });

  test('the table twin lists every folder of a large graph, a page at a time', async ({ page }) => {
    await bigStructure(page);
    await open(page, '?lens=risk&focus=big&view=table');
    const rows = page.getByRole('table', { name: /by size and risk/ }).locator('tbody tr');
    await expect(rows).toHaveCount(200);
    await expect(page.getByText(`Showing 200 of ${N.toLocaleString('en-US')}.`)).toBeVisible();
    await page.getByRole('button', { name: 'Show 200 more' }).first().click();
    await expect(rows).toHaveCount(400);
  });
});

// ---- the private sandbox walk regressions (g2) ------------------------------------------------------------------------------------------

test.describe('regressions from the large-project walk', () => {
  test('F02: a folder with 120 subfolders that never call each other draws, folded, and never crashes', async ({ page }) => {
    // the fixture has no folder this wide: the structure answer is written by the test (120 subfolders, no lines between them)
    const folders = Array.from({ length: 120 }, (_, i) => ({ path: `wide/f${i}`, name: `f${i}`, kind: 'folder', language: 'typescript', files: 1, symbols: 120 - i, calls_out: 0, calls_in: 0, risk: 'low' }));
    await page.route('**/api/v1/tools/structure', (route) => route.fulfill({ json: { tool: 'structure', is_error: false, text: '', result: { root: 'wide', folders, edges: [], total_folders: 120, truncated: false, notes: [] } } }));
    for (const l of ['folders', 'matrix', 'risk']) {
      await open(page, `?lens=${l}&focus=wide`);
      await expect(page.getByText(/Something went wrong/)).toHaveCount(0);
      expect(await page.locator('.gx-svg .gx-node').count(), `${l} draws something`).toBeGreaterThan(0);
    }
    await open(page, '?lens=folders&focus=wide');
    await expect(page.getByRole('region', { name: 'What you’re seeing' })).toContainText('largest of 120 folders');
    await expect(canvas(page).getByRole('button', { name: /^Show 60 more folders/ })).toHaveCount(1);
  });

  test('F01: double-click on a folder from the bare #/graph address goes inside it, not to a "no function" dead end', async ({ page }) => {
    await page.goto('/#/graph');
    await ready(page);
    const box = folder(page, 'services');
    await box.dblclick();
    await expect.poll(() => param(page, 'focus')).toBe('services');
    expect(await param(page, 'lens')).toBe('folders');
    await ready(page);
    await expect(page.getByText(/No function named/)).toHaveCount(0);
    // the keyboard way does the same
    await page.goto('/#/graph');
    await ready(page);
    await folder(page, 'services').focus();
    await page.keyboard.press('Shift+Enter');
    await expect.poll(() => param(page, 'focus')).toBe('services');
    expect(await param(page, 'lens')).toBe('folders');
  });

  test('F03: Functions -> Matrix -> Functions comes back to the same function', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await lens(page, 'Matrix').click();
    await expect.poll(() => param(page, 'lens')).toBe('matrix');
    await ready(page);
    await lens(page, 'Risk').click();
    await expect.poll(() => param(page, 'lens')).toBe('risk');
    await ready(page);
    await lens(page, 'Functions').click();
    await expect.poll(() => param(page, 'focus')).toBe(FOCUS);
    await ready(page);
    await lens(page, 'Impact').click();
    await expect.poll(() => param(page, 'lens')).toBe('impact');
    expect(await param(page, 'focus')).toBe(FOCUS);
  });

  test('F12: changing the lens with a number key keeps focus on the canvas, not on the page body', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await fn(page, FOCUS).focus();
    await page.keyboard.press('2');
    await page.keyboard.press('3');
    await expect.poll(() => param(page, 'lens')).toBe('impact');
    await ready(page);
    expect(await page.evaluate(() => document.activeElement !== document.body)).toBe(true);
  });

  test('F21: the Certainty button names the chosen level, in the Symbol page’s words', async ({ page }) => {
    await open(page, `?lens=functions&focus=${FOCUS}`);
    await page.getByRole('button', { name: 'Certainty', exact: true }).click();
    await page.getByRole('menuitemradio', { name: /^High and up/ }).click();
    await expect(page.getByRole('button', { name: 'Certainty: high and up' })).toBeVisible();
  });

  test('F17: a lens whose tool the server lacks says Not available without asking it', async ({ page }) => {
    await page.route('**/api/v1/studio/capabilities', async (route: Route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.tools = (body.tools || []).filter((t: string) => !['impact', 'trace'].includes(t));
      await route.fulfill({ response: res, json: body });
    });
    let asked = 0;
    page.on('request', (r) => { if (/tools\/(impact|trace)$/.test(r.url())) asked += 1; });
    await open(page, `?lens=impact&focus=${FOCUS}`);
    await expect(page.locator('.gx-state')).toContainText('Not available on this server');
    await expect(page.locator('.gx-state')).toContainText('impact tool');
    expect(asked).toBe(0);
  });
});
