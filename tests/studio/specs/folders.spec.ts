// Folders and modules (#/folders): reads, tree behaviour, keyboard, scope bar, drill down and up, size map, states.
// Controls are found by role and accessible name. Every figure on screen is compared with a direct call of the same
// `structure` tool, so a mismatch means the screen changed a number, not that the fixture moved.

import type { Page, Route } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { captureView, clickByRole, currentHash, expectBackForward, expectFocusOnHeading, findControl, humanClick, humanKey, waitForSettled } from '../helpers';

interface Folder { path: string; name: string; kind: string; self?: boolean; language?: string; files: number; symbols: number; calls_out: number; calls_in: number; tested_pct?: number; risk: string; owners?: { name: string; share: number }[] }
interface Edge { from: string; to: string; calls: number }
interface Answer { root: string; folders: Folder[]; edges: Edge[]; truncated: boolean; next_offset?: number; total_folders: number; notes?: string[] }

const BASE = '#/folders';
/** Words for screen readers are hidden on purpose, and a closed <details> has no box worth measuring. */
const AUDIT = { ignore: ['.sr-only', 'details:not([open]) > ul'] };
const asPath = (p: string): string => (p === '.' ? '' : p);
const parentOf = (p: string): string => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const esc = (s: string): string => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const n = (s: string): number => Number(s.replace(/,/g, ''));

/** The tool, called directly (the oracle for everything on screen). */
async function structure(page: Page, baseURL: string, args: Record<string, unknown> = {}): Promise<Answer> {
  const res = await page.request.post(`${baseURL}/api/v1/tools/structure`, { data: args });
  expect(res.ok(), 'the structure tool answers').toBeTruthy();
  const body = await res.json();
  expect(body.is_error, body.text).toBeFalsy();
  return body.result as Answer;
}

const childrenOf = (a: Answer, base: string): Folder[] => a.folders.filter((f) => !f.self && asPath(f.path) !== base && parentOf(asPath(f.path)) === base);

/** What the default sort ("Most depended on") shows: calls in, most first, ties by name. */
const byUsed = (list: Folder[]): Folder[] => [...list].sort((a, b) => b.calls_in - a.calls_in || a.name.localeCompare(b.name, 'en', { numeric: true }));

interface UiRow { path: string; level: number; expanded: string | null; selected: boolean; current: boolean; placeholder: string | null; name: string }

/** Rows of the tree with their accessible names (the text a screen reader hears). */
async function uiRows(page: Page): Promise<UiRow[]> {
  const meta = await page.getByRole('tree', { name: 'Folders and modules' }).evaluate((tree) =>
    [...tree.querySelectorAll('[role="treeitem"]')].map((el) => ({
      path: (el as HTMLElement).dataset.path ?? '', level: Number(el.getAttribute('aria-level')), expanded: el.getAttribute('aria-expanded'),
      selected: el.getAttribute('aria-selected') === 'true', current: el.getAttribute('aria-current') === 'true', placeholder: (el as HTMLElement).dataset.placeholder ?? null,
    })));
  const snap = await page.getByRole('tree', { name: 'Folders and modules' }).ariaSnapshot();
  const names = [...snap.matchAll(/treeitem "(.*?)"(?: \[[^\]]+\])*'?:?$/gm)].map((m) => m[1]);
  return meta.map((m, i) => ({ ...m, name: names[i] ?? '' }));
}

/** The figures in a row's accessible name. */
function figures(name: string): { files: number; symbols: number; callsOut: number; callsIn: number; risk: string; tested: number | null } {
  const m = /([\d,]+) files? ([\d,]+) symbols? ([\d,]+) calls out ([\d,]+) used by (\w+) risk/.exec(name);
  if (!m) throw new Error('row name has no figures: ' + name);
  const t = /(\d+)% tested/.exec(name);
  return { files: n(m[1]), symbols: n(m[2]), callsOut: n(m[3]), callsIn: n(m[4]), risk: m[5].toLowerCase(), tested: t ? Number(t[1]) : null };
}

const treeRow = (page: Page, name: string, level?: number) =>
  page.getByRole('treeitem', { name: new RegExp(`(^|\\s)${esc(name)} (folder|module) \\d`), ...(level ? { level } : {}) });

const scopeBar = (page: Page) => page.getByRole('region', { name: 'Folder scope' });

async function crumbs(page: Page): Promise<string[]> {
  return scopeBar(page).evaluate((bar) => [...bar.querySelectorAll(':scope > a, :scope > b')].map((e) => e.textContent ?? ''));
}
async function currentRowPath(page: Page): Promise<string | null> {
  const rows = await uiRows(page);
  return rows.find((r) => r.current)?.path ?? null;
}

async function open(page: Page, hash = BASE): Promise<void> {
  await page.goto('/' + hash);
  await waitForSettled(page);
  await expect(page.getByRole('tree', { name: 'Folders and modules' })).toBeVisible();
}

/** The deepest chain of folders (by most symbols at each level) up to `levels` deep. */
async function deepPath(page: Page, baseURL: string, levels: number): Promise<string[]> {
  const chain: string[] = [];
  let base = '';
  for (let i = 0; i < levels; i++) {
    const a = await structure(page, baseURL, { path: base, depth: 1 });
    const kids = childrenOf(a, base).filter((f) => f.symbols > 0).sort((x, y) => y.symbols - x.symbols);
    if (!kids.length) break;
    base = asPath(kids[0].path);
    chain.push(base);
  }
  return chain;
}

test.describe('Folders and modules', () => {
  test.beforeEach(async ({ page }) => {
    // a clean browser for each test, cleared once (not again on reload, which is what some tests check)
    await page.addInitScript(() => { try { if (!sessionStorage.getItem('__fresh')) { localStorage.clear(); sessionStorage.setItem('__fresh', '1'); } } catch { /* blocked */ } });
  });

  test('shows the folders of the project exactly as the structure tool answers them', async ({ page, studio }) => {
    await open(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Folders and modules' })).toBeVisible();
    await expect(scopeBar(page)).toBeVisible();
    const want = byUsed(childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), ''));
    expect(want.length).toBeGreaterThan(0);
    const rows = (await uiRows(page)).filter((r) => r.level === 1);
    expect(rows.map((r) => r.path), 'same folders in the same order').toEqual(want.map((f) => f.path));
    rows.forEach((r, i) => {
      const f = want[i];
      const got = figures(r.name);
      expect(got, f.path).toMatchObject({ files: f.files, symbols: f.symbols, callsOut: f.calls_out, callsIn: f.calls_in, risk: f.risk });
      expect(got.tested, f.path + ' tested').toBe(f.tested_pct ?? null);
      expect(r.name, f.path + ' kind').toContain(f.kind === 'module' ? ' module ' : ' folder ');
    });
    for (const o of ['No folders in the index yet', 'Not available on this server']) await expect(page.getByText(o)).toHaveCount(0);
  });

  test('passes the spacing audit at 1440x960 and has no console problems', async ({ page, auditSpacing, diag }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await open(page, BASE + '?focus=' + 'services');
    const v = await auditSpacing(AUDIT);
    expect(v, formatViolations(v)).toEqual([]);
    await diag.collectCsp();
    expect(diag.problems).toEqual([]);
  });

  test('a row opens and closes with its caret and the folders inside come from one more call', async ({ page, studio }) => {
    await open(page);
    const top = byUsed(childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), ''));
    let target: Folder | undefined;
    let inside: Folder[] = [];
    for (const f of top) {
      inside = childrenOf(await structure(page, studio.baseURL, { path: f.path, depth: 1 }), f.path);
      if (inside.length) { target = f; break; }
    }
    expect(target, 'a folder with folders inside').toBeTruthy();
    const row = treeRow(page, target!.name, 1);
    await expect(row).toHaveAttribute('aria-expanded', 'false');
    const calls: string[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/structure')) calls.push(r.postData() ?? ''); });
    await humanClick(page, row.locator('.fo-caret'));
    await expect(row).toHaveAttribute('aria-expanded', 'true');
    await expect.poll(() => uiRows(page).then((rs) => rs.filter((r) => r.level === 2).map((r) => r.path))).toEqual(byUsed(inside).map((f) => f.path));
    expect(calls.map((c) => JSON.parse(c)), 'one level, one call').toEqual([{ path: target!.path, depth: 1, include_subfolders: true, limit: 200 }]);
    expect(await currentHash(page), 'opening a row does not touch the URL').toBe(BASE);
    await humanClick(page, row.locator('.fo-caret'));
    await expect(row).toHaveAttribute('aria-expanded', 'false');
    await expect(treeRow(page, byUsed(inside)[0].name, 2)).toHaveCount(0);
  });

  test('keyboard: arrows move, Right opens, Left closes and goes to the parent, Home and End jump, Space selects, Enter goes inside', async ({ page, studio }) => {
    await open(page);
    const top = byUsed(childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), ''));
    const withKids = [];
    for (const f of top) if (childrenOf(await structure(page, studio.baseURL, { path: f.path, depth: 1 }), f.path).length) withKids.push(f);
    expect(withKids.length).toBeGreaterThan(0);
    const first = treeRow(page, top[0].name, 1);
    await first.focus();
    await expect(first).toBeFocused();
    await expect(page.getByRole('treeitem', { selected: false }).first(), 'one tab stop in the tree').toHaveAttribute('tabindex', '0');
    // End and Home
    await page.keyboard.press('End');
    const rows1 = await uiRows(page);
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).dataset.path)).toBe(rows1[rows1.length - 1].path);
    await page.keyboard.press('Home');
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).dataset.path)).toBe(rows1[0].path);
    // Right opens a closed folder, a second Right goes to its first child
    const folder = withKids[0];
    await treeRow(page, folder.name, 1).focus();
    await page.keyboard.press('ArrowRight');
    await expect(treeRow(page, folder.name, 1)).toHaveAttribute('aria-expanded', 'true');
    await expect.poll(() => uiRows(page).then((rs) => rs.filter((r) => r.level === 2 && !r.placeholder).length), 'the folders inside have loaded').toBeGreaterThan(0);
    await page.keyboard.press('ArrowRight');
    const rows2 = await uiRows(page);
    const iFolder = rows2.findIndex((r) => r.path === folder.path);
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).dataset.path), 'Right on an open folder goes to its first child').toBe(rows2[iFolder + 1].path);
    // Down then Up
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowUp');
    expect(await page.evaluate(() => (document.activeElement as HTMLElement).dataset.path)).toBe(rows2[iFolder + 1].path);
    // Left on a child goes to the parent; Left again closes it
    await page.keyboard.press('ArrowLeft');
    await expect(treeRow(page, folder.name, 1)).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(treeRow(page, folder.name, 1)).toHaveAttribute('aria-expanded', 'false');
    await expect(treeRow(page, folder.name, 1)).toBeFocused();
    // Space selects: the panel and the URL follow
    await page.keyboard.press('Space');
    await expect(page.getByRole('complementary', { name: 'Selected folder' }).getByText(folder.path, { exact: true }).first()).toBeVisible();
    expect(await currentHash(page)).toBe(`${BASE}?sel=${folder.path}`);
    await expect(treeRow(page, folder.name, 1)).toHaveAttribute('aria-selected', 'true');
    // Enter goes inside
    await page.keyboard.press('Enter');
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?focus=${folder.path}`);
    await expect(treeRow(page, folder.name, 1)).toBeFocused();
    await expect(treeRow(page, folder.name, 1)).toHaveAttribute('aria-current', 'true');
  });

  test('double click goes inside the folder; Back and Forward restore each view exactly', async ({ page, studio }) => {
    await open(page);
    const top = byUsed(childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), ''));
    const f = top[0];
    const before = await captureView(page);
    await treeRow(page, f.name, 1).dblclick();
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?focus=${f.path}`);
    await waitForSettled(page);
    expect(await crumbs(page)).toEqual([expect.any(String), f.name]);
    const after = await captureView(page);
    await expectBackForward(page, before, after);
  });

  test('drilling several levels deep and back up by the scope bar and by Backspace keeps URL, scope bar and tree in agreement', async ({ page, studio }) => {
    const chain = await deepPath(page, studio.baseURL, 4);
    test.skip(chain.length < 3, 'the project has no folder three levels deep');
    await open(page);
    const names = (upto: number): string[] => chain.slice(0, upto).map((p) => p.split('/').pop() as string);
    const agree = async (depth: number): Promise<void> => {
      const focus = depth === 0 ? '' : chain[depth - 1];
      await waitForSettled(page);
      expect(await currentHash(page), 'URL').toBe(focus ? `${BASE}?focus=${focus}` : BASE);
      const c = await crumbs(page);
      expect(c.slice(1), 'scope bar').toEqual(names(depth));
      if (depth > 0) expect(await currentRowPath(page), 'tree marks the scope').toBe(focus);
      else expect(await currentRowPath(page)).toBeNull();
      await expect(page.getByRole('region', { name: 'Folder scope' }).locator('[aria-current="page"]'), 'the last part of the path is the current one').toHaveText(c[c.length - 1]);
    };
    const views = [await captureView(page)];
    // down: open each level with the keyboard (Right to open, then Enter inside)
    for (let i = 0; i < chain.length; i++) {
      const row = page.locator(`[role="treeitem"][data-path="${chain[i]}"]`);
      await expect(row).toBeVisible();
      await row.focus();
      await page.keyboard.press('Enter');
      await agree(i + 1);
      views.push(await captureView(page));
    }
    // up: by the scope bar for the first step, then Backspace
    const up = chain.length - 2;
    const bar = scopeBar(page);
    const parentLink = bar.getByRole('link', { name: names(chain.length - 1).pop() as string, exact: true });
    await humanClick(page, parentLink);
    await agree(chain.length - 1);
    for (let d = chain.length - 2; d >= 0; d--) {
      await page.locator('[role="treeitem"][aria-current="true"], [role="treeitem"]').first().focus();
      await humanKey(page, 'Backspace');
      await agree(d);
    }
    expect(up).toBeGreaterThanOrEqual(0);
    // the first scope-bar link is the whole project
    await open(page, BASE + '?focus=' + chain[chain.length - 1]);
    await humanClick(page, bar.getByRole('link').first());
    await agree(0);
    // Back walks the same way in reverse: every step is a history entry
    await page.goBack();
    await agree(chain.length);
  });

  test('the sibling dropdown lists the folders next to the scope and moves sideways', async ({ page, studio }) => {
    const chain = await deepPath(page, studio.baseURL, 2);
    test.skip(chain.length < 2, 'no folder two levels deep');
    const focus = chain[1];
    const sibs = childrenOf(await structure(page, studio.baseURL, { path: parentOf(focus), depth: 1 }), parentOf(focus));
    test.skip(sibs.length < 2, 'the folder has no siblings');
    await open(page, `${BASE}?focus=${focus}`);
    const btn = await findControl(page, 'button', 'Pick a sibling folder');
    await humanClick(page, btn);
    const menu = page.getByRole('menu', { name: 'Folders next to ' + focus.split('/').pop() });
    await expect(menu).toBeVisible();
    await expect(btn).toHaveAttribute('aria-expanded', 'true');
    const items = await menu.getByRole('menuitem').allInnerTexts();
    expect(items.sort()).toEqual(sibs.map((f) => f.name).sort());
    await expect(menu.getByRole('menuitem', { name: focus.split('/').pop() as string, exact: true })).toHaveAttribute('aria-current', 'true');
    // Esc closes and gives focus back
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(btn).toBeFocused();
    // choose another
    const other = sibs.find((f) => asPath(f.path) !== focus)!;
    await humanClick(page, btn);
    await humanClick(page, menu.getByRole('menuitem', { name: other.name, exact: true }));
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?focus=${asPath(other.path)}`);
    expect((await crumbs(page)).pop()).toBe(other.name);
    await page.goBack();
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?focus=${focus}`);
  });

  test('include subfolders: off asks the tool with include_subfolders false and shows its figures; on restores them', async ({ page, studio }) => {
    await open(page);
    const box = page.getByRole('checkbox', { name: 'Include subfolders' });
    await expect(box).toHaveAttribute('aria-checked', 'true');
    const wantOff = byUsed(childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1, include_subfolders: false }), ''));
    const sent: string[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/structure')) sent.push(r.postData() ?? ''); });
    await humanClick(page, box);
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?subfolders=0`);
    await expect(page.getByRole('checkbox', { name: 'Include subfolders' })).toHaveAttribute('aria-checked', 'false');
    await expect(page.locator('.fo-list')).toHaveAttribute('aria-busy', 'false');
    await expect.poll(() => uiRows(page).then((rs) => rs.filter((r) => r.level === 1).map((r) => r.path))).toEqual(wantOff.map((f) => f.path));
    expect(sent.some((s) => JSON.parse(s).include_subfolders === false), 'the tool was asked without subfolders').toBeTruthy();
    const rows = (await uiRows(page)).filter((r) => r.level === 1);
    rows.forEach((r, i) => expect(figures(r.name)).toMatchObject({ files: wantOff[i].files, symbols: wantOff[i].symbols }));
    await page.goBack();
    await expect(page.getByRole('checkbox', { name: 'Include subfolders' })).toHaveAttribute('aria-checked', 'true');
    await page.goForward();
    await expect(page.getByRole('checkbox', { name: 'Include subfolders' })).toHaveAttribute('aria-checked', 'false');
  });

  // G1-07: switching "Include subfolders" keeps the rows on screen while the figures are asked again (the folder in view
  // first), says it is updating, and switching back uses the answers it already has.
  test('include subfolders: the rows stay while the figures update, and switching back asks nothing', async ({ page, studio }) => {
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').filter((f) => f.kind !== 'file');
    const deep = top[0].path;
    await page.goto(`/${BASE}?focus=${deep}`);
    await waitForSettled(page);
    const before = (await uiRows(page)).length;
    const sent: string[] = [];
    await page.route('**/api/v1/tools/structure', async (route) => { sent.push(route.request().postData() ?? ''); await new Promise((r) => setTimeout(r, 400)); await route.continue(); });
    await humanClick(page, page.getByRole('checkbox', { name: 'Include subfolders' }));
    await expect(page.getByRole('status').filter({ hasText: 'Updating the figures for “Include subfolders off”' })).toBeVisible();
    expect((await uiRows(page)).length, 'the rows are still there').toBe(before);
    await expect(page.locator('[role="tree"] .fo-skel')).toHaveCount(0);
    await expect(page.locator('.fo-list')).toHaveAttribute('aria-busy', 'false', { timeout: 15_000 });
    expect(JSON.parse(sent[0]).path, 'the folder in view is asked first').toBe(deep);
    const asked = sent.length;
    await humanClick(page, page.getByRole('checkbox', { name: 'Include subfolders' }));
    await expect(page.getByRole('checkbox', { name: 'Include subfolders' })).toHaveAttribute('aria-checked', 'true');
    await expect(page.locator('.fo-list')).toHaveAttribute('aria-busy', 'false');
    await page.waitForTimeout(300);
    expect(sent.length, 'switching back asks nothing').toBe(asked);
  });

  test('include other repositories: toggles, is in the URL, and says what this server does not cover', async ({ page }) => {
    await open(page);
    const box = page.getByRole('checkbox', { name: 'Include other repositories' });
    await expect(box).toHaveAttribute('aria-checked', 'false');
    await humanClick(page, box);
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?repos=1`);
    await expect(page.getByRole('checkbox', { name: 'Include other repositories' })).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByText('Other repositories are not included.')).toBeVisible();
    await page.goBack();
    await expect(page.getByText('Other repositories are not included.')).toHaveCount(0);
  });

  test('Sort by: the menu has every order, changes the rows and the URL, and Esc closes it', async ({ page, studio }) => {
    await open(page);
    const want = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '');
    const btn = await findControl(page, 'button', 'Most depended on');
    await humanClick(page, btn);
    const menu = page.getByRole('menu', { name: 'Sort by' });
    await expect(menu.getByRole('menuitemradio')).toHaveText(['Most depended on', 'Most symbols', 'Most files', 'Most calls out', 'Highest risk', 'Least tested', 'Name']);
    await expect(menu.getByRole('menuitemradio', { name: 'Most depended on' })).toHaveAttribute('aria-checked', 'true');
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(btn).toBeFocused();
    await humanClick(page, btn);
    await humanClick(page, menu.getByRole('menuitemradio', { name: 'Name' }));
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?sort=name`);
    await expect(page.getByRole('button', { name: 'Name', exact: true })).toBeVisible();
    await expect.poll(() => uiRows(page).then((rs) => rs.filter((r) => r.level === 1).map((r) => r.path))).toEqual(want.map((f) => f.path).sort((a, b) => a.localeCompare(b, 'en', { numeric: true })));
    await humanClick(page, page.getByRole('button', { name: 'Name', exact: true }));
    await humanClick(page, menu.getByRole('menuitemradio', { name: 'Most symbols' }));
    await expect.poll(() => uiRows(page).then((rs) => rs.filter((r) => r.level === 1).map((r) => r.path))).toEqual([...want].sort((a, b) => b.symbols - a.symbols || a.name.localeCompare(b.name, 'en', { numeric: true })).map((f) => f.path));
    await page.goBack();
    await page.goBack();
    expect(await currentHash(page)).toBe(BASE);
  });

  test('Size map: a tile for every folder with symbols, area order follows symbols, click selects and double click goes inside', async ({ page, studio }) => {
    await open(page);
    const want = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').filter((f) => f.symbols > 0).sort((a, b) => b.symbols - a.symbols);
    const mapBtn = await findControl(page, 'button', 'Size map');
    await humanClick(page, mapBtn);
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?view=map`);
    await expect(mapBtn).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('button', { name: 'Tree', exact: true })).toHaveAttribute('aria-pressed', 'false');
    const group = page.getByRole('group', { name: /^Size map:/ });
    await expect(group).toBeVisible();
    const tiles = group.getByRole('button');
    await expect(tiles).toHaveCount(want.length);
    const labels = await tiles.evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') ?? ''));
    expect(labels.map((l) => l.split(',')[0]).sort()).toEqual(want.map((f) => f.name).sort());
    for (const f of want) {
      const label = labels.find((l) => l.startsWith(f.name + ','))!;
      expect(label).toContain(`${f.symbols.toLocaleString('en-US')} symbols`);
      expect(label.toLowerCase()).toContain(`${f.risk} risk`);
    }
    // area follows symbols
    const areas = await tiles.evaluateAll((els) => els.map((e) => { const r = e.getBoundingClientRect(); return { name: (e.getAttribute('aria-label') ?? '').split(',')[0], area: r.width * r.height }; }));
    const ordered = [...areas].sort((a, b) => b.area - a.area).map((a) => a.name);
    expect(ordered.slice(0, 1)).toEqual([want[0].name]);
    // select, then go inside
    const t = tiles.filter({ hasText: '' }).and(page.getByRole('button', { name: new RegExp('^' + esc(want[0].name) + ',') }));
    await humanClick(page, t);
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?view=map&sel=${want[0].path}`);
    await expect(t).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('complementary', { name: 'Selected folder' }).getByText(want[0].path, { exact: true }).first()).toBeVisible();
    await t.dblclick();
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?view=map&focus=${want[0].path}`);
    await page.goBack();
    await expect.poll(() => currentHash(page), 'the double click is one step back, not two').toBe(`${BASE}?view=map`);
    await humanClick(page, page.getByRole('button', { name: 'Tree', exact: true }));
    await expect(page.getByRole('tree', { name: 'Folders and modules' })).toBeVisible();
  });

  test('the panel: It calls and Used by come from the answer, Set as scope and View as graph act on the selected folder', async ({ page, studio }) => {
    await open(page);
    const a = await structure(page, studio.baseURL, { path: '', depth: 1 });
    const top = byUsed(childrenOf(a, ''));
    const f = top.find((x) => a.edges.some((e) => e.from === x.path || e.to === x.path)) ?? top[0];
    await humanClick(page, treeRow(page, f.name, 1));
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?sel=${f.path}`);
    const side = page.getByRole('complementary', { name: 'Selected folder' });
    await expect(side.getByRole('region', { name: f.path })).toBeVisible();
    const real = (e: Edge): boolean => e.from !== '.' && e.to !== '.';
    const outgoing = a.edges.filter((e) => real(e) && e.from === f.path).sort((x, y) => y.calls - x.calls || x.to.localeCompare(y.to)).slice(0, 5);
    const incoming = a.edges.filter((e) => real(e) && e.to === f.path).sort((x, y) => y.calls - x.calls || x.from.localeCompare(y.from)).slice(0, 5);
    const line = (p: string, c: number): string => `${p}|${p}${c} ${c === 1 ? 'call' : 'calls'}`;
    const shown = async (name: string): Promise<string[]> => {
      const list = side.getByRole('list', { name });
      return (await list.count()) ? list.getByRole('link').evaluateAll((els) => els.map((e) => `${e.getAttribute('title') ?? ''}|${(e.textContent ?? '').replace(/\s+/g, ' ').trim()}`)) : [];
    };
    expect(await shown('It calls')).toEqual(outgoing.map((e) => line(e.to, e.calls)));
    expect(await shown('Used by')).toEqual(incoming.map((e) => line(e.from, e.calls)));
    expect(await side.getByText(new RegExp(`${f.symbols.toLocaleString('en-US')} symbols? in ${f.files.toLocaleString('en-US')} files?`)).count()).toBeGreaterThan(0);
    const graph = await findControl(page, 'link', 'View as graph');
    await expect(graph).toHaveAttribute('href', `#/graph?lens=folders&focus=${f.path}`);
    // the links go to the graph of that folder, and Back comes home exactly
    const view = await captureView(page);
    await humanClick(page, graph);
    await expect.poll(() => currentHash(page)).toBe(`#/graph?lens=folders&focus=${f.path}`);
    await page.goBack();
    await waitForSettled(page);
    expect(await captureView(page)).toEqual(view);
    const firstRel = [...outgoing, ...incoming][0];
    if (firstRel) {
      const target = firstRel.from === f.path ? firstRel.to : firstRel.from;
      await humanClick(page, side.getByRole('link', { name: new RegExp('^' + esc(target) + ' \\d') }).first());
      await expect.poll(() => currentHash(page)).toBe(`#/graph?lens=folders&focus=${target}`);
      await page.goBack();
      await waitForSettled(page);
      expect(await captureView(page)).toEqual(view);
    }
    const setScope = await findControl(page, 'button', 'Set as scope');
    await expect(setScope).toBeEnabled();
    await humanClick(page, setScope);
    await expect.poll(() => currentHash(page)).toBe(`${BASE}?focus=${f.path}`);
    await expect(page.getByRole('button', { name: 'Set as scope' }), 'nothing to set when the selection is the scope').toBeDisabled();
    expect((await crumbs(page)).pop()).toBe(f.name);
    await page.goBack();
    await expect.poll(() => currentHash(page), 'Back returns to the selection').toBe(`${BASE}?sel=${f.path}`);
    await expect(page.getByRole('button', { name: 'Set as scope' })).toBeEnabled();
  });

  test('the scope bar and the crumbs name the whole project, and a folder not in the index is said so', async ({ page }) => {
    await open(page, `${BASE}?focus=no/such/folder`);
    await expect(page.getByText('no/such/folder is not in the index.')).toBeVisible();
    const link = page.getByRole('link', { name: 'Show the whole project' });
    await humanClick(page, link);
    await expect.poll(() => currentHash(page)).toBe(BASE);
    await expect(page.getByText('is not in the index.')).toHaveCount(0);
  });

  test('navigating to Folders from the sidebar focuses the heading', async ({ page }) => {
    await page.goto('/#/');
    await waitForSettled(page);
    await clickByRole(page, 'link', 'Folders & modules', { within: { role: 'navigation', name: 'Main navigation' } });
    await waitForSettled(page);
    await expectFocusOnHeading(page, 'Folders and modules');
  });
});

// ---- states, with the tool's answer shaped by the test --------------------------------------------------------

const ok = (result: unknown) => ({ tool: 'structure', text: '', result, is_error: false });
const folder = (path: string, extra: Partial<Folder> = {}): Folder => ({ path, name: path.split('/').pop() as string, kind: 'folder', files: 3, symbols: 30, calls_out: 1, calls_in: 2, risk: 'low', ...extra });

async function answerWith(page: Page, handler: (route: Route, args: Record<string, unknown>) => Promise<void> | void): Promise<void> {
  await page.route('**/api/v1/tools/structure', async (route) => {
    const args = JSON.parse(route.request().postData() || '{}');
    await handler(route, args);
  });
}

test.describe('Folders and modules: states', () => {
  test('loading: nothing for 150 ms, then a skeleton of the rows, then the rows', async ({ page }) => {
    await answerWith(page, async (route) => {
      await new Promise((r) => setTimeout(r, 900));
      await route.fulfill({ json: ok({ root: '.', folders: [folder('alpha')], edges: [], truncated: false, total_folders: 1 }) });
    });
    await page.goto('/' + BASE);
    await expect(page.getByRole('heading', { level: 1, name: 'Folders and modules' })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'Loading folders' })).toBeVisible();
    await expect(page.getByRole('treeitem', { name: /alpha/ })).toBeVisible({ timeout: 5000 });
    await expect(page.getByRole('status').filter({ hasText: 'Loading folders' })).toHaveCount(0);
  });

  test('big figures use the dense form with the exact figure on hover and in the name', async ({ page }) => {
    await answerWith(page, (route) => route.fulfill({
      json: ok({ root: '.', folders: [folder('big', { files: 1204, symbols: 12481, calls_out: 1000, calls_in: 999, tested_pct: 61.4, risk: 'high', owners: [{ name: 'Ada Lovelace', share: 0.5 }] })], edges: [], truncated: false, total_folders: 1 }),
    }));
    await open2(page);
    const row = page.getByRole('treeitem', { name: /big/ });
    await expect(row).toHaveAccessibleName(/1,204 files 12,481 symbols 1,000 calls out 999 used by High risk 61% tested Owners: Ada Lovelace/);
    await expect(row.getByTitle('12,481')).toHaveText('12.5k12,481 symbols');
    await expect(row.getByTitle('1,000')).toBeAttached();
    await expect(row.getByRole('img', { name: 'Ada Lovelace (50%)' })).toBeVisible();
  });

  test('empty: one sentence and one action', async ({ page }) => {
    await answerWith(page, (route) => route.fulfill({ json: ok({ root: '.', folders: [], edges: [], truncated: false, total_folders: 0 }) }));
    await open2(page);
    await expect(page.getByRole('heading', { name: 'No folders in the index yet' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open Overview' })).toHaveAttribute('href', '#/');
  });

  test.describe('error', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/structure/, status: 500 }] } });
    test('what failed, the tool in a collapsed detail, and Retry that works', async ({ page }) => {
      let failing = true;
      await answerWith(page, (route) => (failing
        ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'boom' } } })
        : route.fulfill({ json: ok({ root: '.', folders: [folder('alpha')], edges: [], truncated: false, total_folders: 1 }) })));
      await page.goto('/' + BASE);
      const alert = page.getByRole('alert');
      await expect(alert).toBeVisible();
      await expect(alert.getByText('The server could not answer')).toBeVisible();
      await expect(alert.getByText('tool: structure')).toBeHidden();
      await alert.getByText('Details').click();
      await expect(alert.getByText('tool: structure')).toBeVisible();
      failing = false;
      await humanClick(page, page.getByRole('button', { name: 'Retry' }));
      await expect(page.getByRole('treeitem', { name: /alpha/ })).toBeVisible();
    });
  });

  test.describe('not available', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/structure/, status: 404 }] } });
    test('without the tool the screen says so in one line and has no scope bar or numbers', async ({ page }) => {
      await page.route('**/api/v1/studio/capabilities', async (route) => {
        const res = await route.fetch();
        const body = await res.json();
        body.tools = (body.tools as string[]).filter((t) => t !== 'structure');
        await route.fulfill({ response: res, json: body });
      });
      await page.goto('/' + BASE);
      await expect(page.getByRole('heading', { level: 1, name: 'Folders and modules' })).toBeVisible();
      await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
      await expect(page.getByText('Turns on when the server registers the structure tool.')).toBeVisible();
      await expect(page.getByRole('region', { name: 'Folder scope' })).toHaveCount(0);
      await expect(page.getByRole('tree')).toHaveCount(0);
    });

    test('a 404 from the tool (registered in the capabilities, gone at call time) is the same state', async ({ page }) => {
      await answerWith(page, (route) => route.fulfill({ status: 404, json: { error: { code: 'unknown_tool' } } }));
      await page.goto('/' + BASE);
      await expect(page.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    });
  });

  test('a long level says "Showing n of N", offers the next page, and asks with the offset', async ({ page }) => {
    const sent: Record<string, unknown>[] = [];
    await answerWith(page, (route, args) => {
      sent.push(args);
      const second = args.offset === 2;
      return route.fulfill({
        json: ok(second
          ? { root: '.', folders: [folder('gamma')], edges: [], truncated: false, total_folders: 3 }
          : { root: '.', folders: [folder('alpha'), folder('beta')], edges: [], truncated: true, next_offset: 2, total_folders: 3 }),
      });
    });
    await page.goto('/' + BASE);
    const more = page.getByRole('treeitem', { name: 'Showing 2 of 3 folders here. Show more' });
    await expect(more).toBeVisible();
    await humanClick(page, more);
    await expect(page.getByRole('treeitem', { name: /gamma/ })).toBeVisible();
    await expect(page.getByRole('treeitem', { name: /alpha/ })).toBeVisible();
    await expect(more).toHaveCount(0);
    expect(sent.map((s) => s.offset)).toEqual([undefined, 2]);
  });

  test('the answer is shown as given: a folder without tests, owners or a grade says so and invents nothing', async ({ page }) => {
    await answerWith(page, (route) => route.fulfill({
      json: ok({ root: '.', folders: [{ path: 'bare', name: 'bare', kind: 'folder', files: 1, symbols: 0, calls_out: 0, calls_in: 0, risk: 'low' }], edges: [], truncated: false, total_folders: 1 }),
    }));
    await open2(page);
    const row = page.getByRole('treeitem', { name: /bare/ });
    await expect(row.getByText('n/a')).toBeVisible();
    await expect(row.getByTitle('No owners in the answer')).toBeVisible();
    await expect(page.getByRole('complementary', { name: 'Selected folder' }).getByText('Pick a folder in the list')).toBeVisible();
  });

  test('the notes the tool sends are there to read, and an older answer without edges says so in the panel', async ({ page }) => {
    await answerWith(page, (route) => route.fulfill({
      json: ok({ root: '.', folders: [folder('alpha', { files: 2, symbols: 5 })], truncated: false, total_folders: 1, notes: ['risk orders the list; it is not a quality measure.'] }),
    }));
    await open2(page);
    await page.getByText('What these figures mean').click();
    await expect(page.getByText('risk orders the list; it is not a quality measure.')).toBeVisible();
    await humanClick(page, page.getByRole('treeitem', { name: /alpha/ }));
    await expect(page.getByText('This server does not list calls between folders.').first()).toBeVisible();
  });
});

async function open2(page: Page): Promise<void> {
  await page.goto('/' + BASE);
  await waitForSettled(page);
}
