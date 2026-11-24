// Navigation: the scope picker (sidebar scope button, Cmd/Ctrl+O), the inbox popover (the bell) and the collapsed sidebar.

import type { Page } from '@playwright/test';
import { expect, test } from '../fixtures';
import { formatViolations } from '../audits/spacing-audit';
import { clickByRole, currentHash, findControl, humanClick, humanKey, waitForSettled } from '../helpers';

interface Folder { path: string; name: string; kind: string; self?: boolean; files: number }
const parentOf = (p: string): string => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const asPath = (p: string): string => (p === '.' ? '' : p);

async function structure(page: Page, baseURL: string, args: Record<string, unknown>): Promise<{ folders: Folder[] }> {
  const res = await page.request.post(`${baseURL}/api/v1/tools/structure`, { data: args });
  const body = await res.json();
  expect(body.is_error, body.text).toBeFalsy();
  return body.result;
}
const childrenOf = (a: { folders: Folder[] }, base: string): Folder[] => a.folders.filter((f) => !f.self && parentOf(asPath(f.path)) === base && asPath(f.path) !== base);

const scopeButton = (page: Page) => page.getByRole('button', { name: /^Change project or folder scope/ });
const dialog = (page: Page) => page.getByRole('dialog', { name: 'Scope picker' });
/** Words for screen readers are hidden on purpose, and a closed <details> has no box worth measuring. */
const AUDIT = { ignore: ['.sr-only', 'details:not([open]) > ul'] };
const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

/** Where every test starts. The overlays are installed by the first screen that imports screens/navigation/overlays.js
 *  (today Folders and modules); app.js must import it for the other screens (reported). */
const START = '#/folders';
async function home(page: Page): Promise<void> {
  await page.goto('/' + START);
  await waitForSettled(page);
}

test.beforeEach(async ({ page }) => {
  // a clean browser for each test, cleared once (not again on reload, which is what some tests check)
    await page.addInitScript(() => { try { if (!sessionStorage.getItem('__fresh')) { localStorage.clear(); sessionStorage.setItem('__fresh', '1'); } } catch { /* blocked */ } });
});

test.describe('Scope picker', () => {
  test('opens from the sidebar scope button and from Cmd/Ctrl+O, and closes with Esc, Cancel and the scrim', async ({ page }) => {
    await home(page);
    await humanClick(page, scopeButton(page));
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByRole('heading', { name: 'Choose what you are looking at' })).toBeVisible();
    await expect(page.getByText('Choosing a project or folder is not available'), 'the shell toast is replaced').toHaveCount(0);
    await expect(dialog(page).getByRole('textbox', { name: 'Find a project, folder or module' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toHaveCount(0);
    await expect(scopeButton(page), 'focus goes back to where it was').toBeFocused();

    await page.keyboard.press(`${MOD}+o`);
    await expect(dialog(page)).toBeVisible();
    await humanClick(page, dialog(page).getByRole('button', { name: 'Cancel' }));
    await expect(dialog(page)).toHaveCount(0);

    await humanClick(page, scopeButton(page));
    await page.mouse.click(5, 5);
    await expect(dialog(page)).toHaveCount(0);
    expect(await currentHash(page), 'closing changes nothing').toBe(START);
  });

  test('keeps Tab inside the dialog and makes the page behind it inert', async ({ page }) => {
    await home(page);
    await humanClick(page, scopeButton(page));
    for (let i = 0; i < 25; i++) await page.keyboard.press('Tab');
    expect(await dialog(page).evaluate((d) => d.contains(document.activeElement))).toBe(true);
    for (let i = 0; i < 25; i++) await page.keyboard.press('Shift+Tab');
    expect(await dialog(page).evaluate((d) => d.contains(document.activeElement))).toBe(true);
    expect(await page.evaluate(() => (document.getElementById('app') as HTMLElement & { inert: boolean }).inert)).toBe(true);
    await page.keyboard.press('Escape');
    expect(await page.evaluate(() => (document.getElementById('app') as HTMLElement & { inert: boolean }).inert)).toBe(false);
  });

  test('the Folders tab shows the project and the folders from the structure tool, one level per folder opened', async ({ page, studio }) => {
    await home(page);
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    await expect(d.getByRole('button', { name: 'Folders' })).toHaveAttribute('aria-pressed', 'true');
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '');
    const tree = d.getByRole('tree');
    await expect(tree.getByRole('treeitem')).toHaveCount(top.length);
    const names = await tree.getByRole('treeitem').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.path));
    expect(names).toEqual(top.map((f) => f.path).sort((a, b) => a.localeCompare(b, 'en', { numeric: true })));
    await expect(d.getByRole('listbox', { name: 'Project' }).getByRole('option')).toHaveCount(1);
    // opening a folder is one more call
    const sent: string[] = [];
    page.on('request', (r) => { if (r.url().endsWith('/tools/structure')) sent.push(r.postData() ?? ''); });
    const target = top.find((f) => f.files > 0)!;
    const kids = childrenOf(await structure(page, studio.baseURL, { path: target.path, depth: 1 }), target.path);
    const row = tree.locator(`[role="treeitem"][data-path="${target.path}"]`);
    await row.focus();
    await page.keyboard.press('ArrowRight');
    if (kids.length) {
      await expect(row).toHaveAttribute('aria-expanded', 'true');
      await expect(tree.getByRole('treeitem')).toHaveCount(top.length + kids.length);
      expect(sent.map((s) => JSON.parse(s).path)).toEqual([target.path]);
      await page.keyboard.press('ArrowLeft');
      await expect(row).toHaveAttribute('aria-expanded', 'false');
    }
  });

  test('choosing a folder: Use this scope is a link to Folders with the folder in the URL, and Back undoes it', async ({ page, studio }) => {
    await home(page);
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').sort((a, b) => a.path.localeCompare(b.path));
    const f = top[0];
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    const use = d.getByRole('link', { name: 'Use this scope' });
    await expect(use).toHaveAttribute('href', '#/folders');
    await humanClick(page, d.locator(`[role="treeitem"][data-path="${f.path}"]`));
    await expect(d.locator(`[role="treeitem"][data-path="${f.path}"]`)).toHaveAttribute('aria-selected', 'true');
    await expect(use).toHaveAttribute('href', `#/folders?focus=${f.path}`);
    await humanClick(page, use);
    await expect(dialog(page)).toHaveCount(0);
    await expect.poll(() => currentHash(page)).toBe(`#/folders?focus=${f.path}`);
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Folders and modules' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Folder scope' }).locator('[aria-current="page"]')).toHaveText(f.name);
    await expect(scopeButton(page), 'the sidebar says which folder is the scope').toContainText(f.path);
    await page.goBack();
    await expect.poll(() => currentHash(page)).toBe(START);
    await page.goForward();
    await expect.poll(() => currentHash(page)).toBe(`#/folders?focus=${f.path}`);
  });

  test('on Folders the picker opens on the current scope and keeps the screen; the checkboxes go into the URL', async ({ page, studio }) => {
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').sort((a, b) => a.path.localeCompare(b.path));
    const f = top[0];
    await page.goto(`/#/folders?focus=${f.path}&view=map&sort=name`);
    await waitForSettled(page);
    await humanKey(page, `${MOD}+o`);
    const d = dialog(page);
    await expect(d).toBeVisible();
    await expect(d.locator(`[role="treeitem"][data-path="${f.path}"]`)).toHaveAttribute('aria-selected', 'true');
    const subs = d.getByRole('checkbox', { name: 'Include subfolders' });
    const repos = d.getByRole('checkbox', { name: 'Include other repositories' });
    await expect(subs).toHaveAttribute('aria-checked', 'true');
    await expect(repos).toHaveAttribute('aria-checked', 'false');
    await humanClick(page, subs);
    await humanClick(page, repos);
    await expect(subs).toHaveAttribute('aria-checked', 'false');
    await expect(repos).toHaveAttribute('aria-checked', 'true');
    await expect(d.getByRole('link', { name: 'Use this scope' })).toHaveAttribute('href', `#/folders?view=map&sort=name&focus=${f.path}&subfolders=0&repos=1`);
    await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
    await expect.poll(() => currentHash(page)).toBe(`#/folders?view=map&sort=name&focus=${f.path}&subfolders=0&repos=1`);
  });

  test('search: finds folders by path, one match can be chosen with Enter, and no match is said', async ({ page, studio }) => {
    await home(page);
    const all = (await structure(page, studio.baseURL, { path: '', depth: 8, limit: 1000 })).folders.filter((f) => !f.self && asPath(f.path));
    const sample = all.find((f) => f.path.includes('/')) ?? all[0];
    const needle = sample.name.slice(0, Math.max(3, Math.min(6, sample.name.length)));
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    const box = d.getByRole('textbox', { name: 'Find a project, folder or module' });
    await box.fill(needle);
    const hits = d.getByRole('listbox', { name: 'Matching folders' }).getByRole('option');
    await expect(hits.first()).toBeVisible();
    const wantCount = Math.min(50, all.filter((f) => f.path.toLowerCase().includes(needle.toLowerCase())).length);
    await expect(hits).toHaveCount(wantCount);
    for (const p of await hits.evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.path as string))) expect(p.toLowerCase()).toContain(needle.toLowerCase());
    await box.fill('zzzz-no-such-folder');
    await expect(d.getByText('No folder or module matches “zzzz-no-such-folder”.')).toBeVisible();
    await box.fill(needle);
    await expect(hits.first()).toBeVisible();
    const first = await hits.first().evaluate((e) => (e as HTMLElement).dataset.path as string);
    await box.press('Enter');
    await expect.poll(() => currentHash(page)).toBe(`#/folders?focus=${first}`);
  });

  test('Projects and Recent tabs: the project, the honest line about other projects, and what was chosen here', async ({ page, studio }) => {
    await home(page);
    const f = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '')[0];
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    await humanClick(page, d.getByRole('button', { name: 'Projects' }));
    await expect(d.getByRole('button', { name: 'Projects' })).toHaveAttribute('aria-pressed', 'true');
    await expect(d.getByRole('button', { name: 'Folders' })).toHaveAttribute('aria-pressed', 'false');
    await expect(d.getByRole('option')).toHaveCount(1);
    await expect(d.getByText('Switching to another project is not available on this server yet.')).toBeVisible();
    await humanClick(page, d.getByRole('button', { name: 'Recent' }));
    await expect(d.getByText('Scopes you choose will be listed here.')).toBeVisible();
    await humanClick(page, d.getByRole('button', { name: 'Folders' }));
    await humanClick(page, d.locator(`[role="treeitem"][data-path="${f.path}"]`));
    await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
    await expect.poll(() => currentHash(page)).toBe(`#/folders?focus=${f.path}`);
    await humanKey(page, `${MOD}+o`);
    await humanClick(page, dialog(page).getByRole('button', { name: 'Recent' }));
    await expect(dialog(page).getByRole('option')).toHaveCount(1);
    await expect(dialog(page).getByRole('option').first()).toContainText(f.path);
    // choosing the project is the whole project
    await humanClick(page, dialog(page).getByRole('button', { name: 'Projects' }));
    await humanClick(page, dialog(page).getByRole('option').first());
    await humanClick(page, dialog(page).getByRole('link', { name: 'Use this scope' }));
    await expect.poll(() => currentHash(page)).toBe('#/folders');
    await expect(scopeButton(page)).toContainText('Whole project');
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await home(page);
    await humanClick(page, scopeButton(page));
    await expect(dialog(page).getByRole('tree').getByRole('treeitem').first()).toBeVisible();
    const v = await auditSpacing(AUDIT);
    expect(v, formatViolations(v)).toEqual([]);
  });

  test.describe('without the structure tool', () => {
    test.use({ diagOptions: { allowResponses: [{ url: /tools\/structure/, status: 404 }] } });
    test('the Folders tab says Not available in one line; the project can still be chosen', async ({ page }) => {
      await page.route('**/api/v1/studio/capabilities', async (route) => {
        const res = await route.fetch();
        const body = await res.json();
        body.tools = (body.tools as string[]).filter((t) => t !== 'structure');
        await route.fulfill({ response: res, json: body });
      });
      await home(page);
      await humanClick(page, scopeButton(page));
      const d = dialog(page);
      await expect(d.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
      await expect(d.getByText('Turns on when the server registers the structure tool.')).toBeVisible();
      await expect(d.getByRole('tree')).toHaveCount(0);
      await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
      await expect.poll(() => currentHash(page)).toBe('#/folders');
    });
  });

  test('a failing structure answer shows an error with Retry inside the picker', async ({ page }) => {
    let failing = true;
    await page.route('**/api/v1/tools/structure', (route) => (failing
      ? route.fulfill({ status: 200, json: { tool: 'structure', text: 'boom', is_error: true } })
      : route.fulfill({ json: { tool: 'structure', text: '', is_error: false, result: { root: '.', folders: [{ path: 'alpha', name: 'alpha', kind: 'folder', files: 1, symbols: 1, calls_out: 0, calls_in: 0, risk: 'low' }], edges: [], truncated: false, total_folders: 1 } } })));
    await home(page);
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    await expect(d.getByRole('alert')).toBeVisible();
    failing = false;
    await humanClick(page, d.getByRole('button', { name: 'Retry' }));
    await expect(d.getByRole('treeitem', { name: /alpha/ })).toBeVisible();
  });
});

// G1-08, G1-09, G1-10: the scope follows the person, the scope button says what is chosen, focus is kept, cut lists say so.
test.describe('Scope across screens', () => {
  test('the chosen scope is carried in the URL to other screens and back to Folders', async ({ page, studio }) => {
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').sort((a, b) => a.path.localeCompare(b.path));
    const f = top[0];
    await page.goto(`/#/folders?focus=${f.path}`);
    await waitForSettled(page);
    const nav = page.getByRole('navigation', { name: 'Main navigation' });
    await expect(scopeButton(page)).toHaveAttribute('aria-label', new RegExp(`Now: .* · ${f.path}`));
    for (const [name, route] of [['Health', '#/health'], ['Routes & data', '#/data'], ['Overview', '#/']] as const) {
      await nav.getByRole('link', { name, exact: true }).click();
      await waitForSettled(page);
      expect(await currentHash(page)).toBe(`${route}?scope=${f.path}`);
      await expect(scopeButton(page), 'the scope line still names the folder').toContainText(f.path);
    }
    await nav.getByRole('link', { name: 'Folders & modules', exact: true }).click();
    await waitForSettled(page);
    expect(await currentHash(page)).toBe(`#/folders?focus=${f.path}`);
    // the whole project again: nothing is carried
    await page.getByRole('region', { name: 'Folder scope' }).getByRole('link').first().click();
    await waitForSettled(page);
    expect(await currentHash(page)).toBe('#/folders');
    await nav.getByRole('link', { name: 'Health', exact: true }).click();
    await waitForSettled(page);
    expect(await currentHash(page)).toBe('#/health');
  });

  test('after Use this scope on Folders, focus is on the screen heading, not lost', async ({ page, studio }) => {
    const top = childrenOf(await structure(page, studio.baseURL, { path: '', depth: 1 }), '').sort((a, b) => a.path.localeCompare(b.path));
    await home(page);
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    await humanClick(page, d.locator(`[role="treeitem"][data-path="${top[0].path}"]`));
    await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
    await expect(dialog(page)).toHaveCount(0);
    await waitForSettled(page);
    await expect.poll(() => page.evaluate(() => document.activeElement && document.activeElement.tagName)).toBe('H1');
  });

  test('a search with more than 50 matches says "Showing 50 of N" and shows more on request', async ({ page }) => {
    const folders = Array.from({ length: 120 }, (_, i) => ({ path: 'pkg/m' + String(i).padStart(3, '0'), name: 'm' + String(i).padStart(3, '0'), kind: 'folder', files: 1, symbols: 1 }));
    await page.route('**/api/v1/tools/structure', (route) => route.fulfill({ json: { tool: 'structure', text: 'x', result: { root: '.', folders: [{ path: 'pkg', name: 'pkg', kind: 'folder', files: 120, symbols: 120 }, ...folders], edges: [], truncated: false, total_folders: 121 } } }));
    await home(page);
    await humanClick(page, scopeButton(page));
    const d = dialog(page);
    await d.getByRole('textbox', { name: 'Find a project, folder or module' }).fill('pkg/m');
    await expect(d.getByText('Showing 50 of 120 matches')).toBeVisible();
    await expect(d.getByRole('listbox', { name: 'Matching folders' }).getByRole('option')).toHaveCount(50);
    await d.getByRole('button', { name: 'Show 50 more' }).click();
    await expect(d.getByText('Showing 100 of 120 matches')).toBeVisible();
    await expect(d.getByRole('listbox', { name: 'Matching folders' }).getByRole('option').nth(50)).toBeFocused();
  });
});

test.describe('Inbox popover', () => {
  test('opens from the bell with the Not-available state in one line, and closes with Esc, the close button and a click outside', async ({ page }) => {
    await home(page);
    const bell = page.getByRole('button', { name: /^Inbox/ });
    await humanClick(page, bell);
    const box = page.getByRole('dialog', { name: 'Inbox' });
    await expect(box).toBeVisible();
    await expect(page.getByText('The inbox is not available on this server yet.'), 'the shell toast is replaced').toHaveCount(0);
    await expect(box.getByRole('heading', { name: 'Inbox' })).toBeVisible();
    await expect(box.getByRole('heading', { name: 'Not available on this server' })).toBeVisible();
    await expect(box.getByText('Turns on when the server provides the events backend.')).toBeVisible();
    await expect(bell).toHaveAttribute('aria-expanded', 'true');
    // nothing that could not work: no tabs, no "Mark all read"
    await expect(box.getByRole('button', { name: /^(All|Alerts|Mentions|Digest)$/ })).toHaveCount(0);
    await expect(box.getByRole('link', { name: 'Mark all read' })).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(box).toHaveCount(0);
    await expect(bell).toBeFocused();
    await humanClick(page, bell);
    await humanClick(page, box.getByRole('button', { name: 'Close inbox' }));
    await expect(box).toHaveCount(0);
    await humanClick(page, bell);
    await expect(box).toBeVisible();
    await humanClick(page, bell);
    await expect(box, 'the bell toggles').toHaveCount(0);
    await humanClick(page, bell);
    await page.mouse.click(300, 600);
    await expect(box).toHaveCount(0);
  });

  test('Notification settings goes to the Notifications tab of Settings, and Back returns', async ({ page }) => {
    await home(page);
    await humanClick(page, page.getByRole('button', { name: /^Inbox/ }));
    await humanClick(page, page.getByRole('dialog', { name: 'Inbox' }).getByRole('link', { name: 'Notification settings' }));
    await expect.poll(() => currentHash(page)).toBe('#/settings/notifications');
    await expect(page.getByRole('dialog', { name: 'Inbox' })).toHaveCount(0);
    await page.goBack();
    await expect.poll(() => currentHash(page)).toBe(START);
  });

  test('passes the spacing audit at 1440x960', async ({ page, auditSpacing }) => {
    test.skip(page.viewportSize()?.width !== 1440, 'the audit runs at 1440x960');
    await home(page);
    await humanClick(page, page.getByRole('button', { name: /^Inbox/ }));
    await expect(page.getByRole('dialog', { name: 'Inbox' })).toBeVisible();
    const v = await auditSpacing(AUDIT);
    expect(v, formatViolations(v)).toEqual([]);
  });
});

test.describe('Collapsed sidebar', () => {
  test('collapses to icons, keeps names for assistive tech and hover, remembers the choice, and the scope icon opens the picker', async ({ page }) => {
    await home(page);
    const full = page.getByRole('navigation', { name: 'Main navigation', exact: true });
    await expect(full).toBeVisible();
    await clickByRole(page, 'button', 'Collapse sidebar');
    const slim = page.getByRole('navigation', { name: 'Main navigation, collapsed' });
    await expect(slim).toBeVisible();
    await expect(full).toHaveCount(0);
    expect((await slim.boundingBox())?.width).toBe(64);
    // icons only: every link has a name (aria-label) and a hover title
    const links = slim.getByRole('link');
    expect(await links.count()).toBeGreaterThan(10);
    for (const t of await links.evaluateAll((els) => els.map((e) => [e.getAttribute('aria-label'), e.getAttribute('title')]))) {
      expect(t[0], 'a name for a screen reader').toBeTruthy();
      expect(t[1], 'a name on hover').toBeTruthy();
    }
    await expect(slim.getByRole('link', { name: 'Folders and modules' })).toBeVisible();
    // the choice survives a reload
    await page.reload();
    await waitForSettled(page);
    await expect(page.getByRole('navigation', { name: 'Main navigation, collapsed' })).toBeVisible();
    // the scope icon opens the same picker
    await humanClick(page, page.getByRole('button', { name: /^Scope: / }));
    await expect(dialog(page)).toBeVisible();
    await page.keyboard.press('Escape');
    // expand again; focus lands on the button that now collapses
    await clickByRole(page, 'button', 'Expand sidebar');
    await expect(page.getByRole('navigation', { name: 'Main navigation', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Collapse sidebar' })).toBeFocused();
    await page.reload();
    await waitForSettled(page);
    await expect(page.getByRole('navigation', { name: 'Main navigation', exact: true })).toBeVisible();
  });

  test('a collapsed sidebar still navigates, and the screen under it keeps its own heading', async ({ page }) => {
    await home(page);
    await clickByRole(page, 'button', 'Collapse sidebar');
    await clickByRole(page, 'link', 'Folders and modules', { within: { role: 'navigation', name: 'Main navigation, collapsed' } });
    await waitForSettled(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Folders and modules' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Folders and modules' })).toHaveAttribute('aria-current', 'page');
    await findControl(page, 'button', 'Expand sidebar');
  });
});
