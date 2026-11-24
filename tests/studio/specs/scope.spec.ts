// Scope everywhere: a folder chosen in the scope picker follows the person to every screen. Each screen keeps it in the URL,
// shows it in a scope bar, sends it to the tools that can filter by folder (`path` / `within`), says in one line when its
// tools cannot, and Back and Forward bring each scoped view back exactly.
import type { Page, Request } from '@playwright/test';
import { expect, test } from '../fixtures';
import { currentHash, humanClick, waitForSettled } from '../helpers';

const scopeButton = (page: Page) => page.getByRole('button', { name: /^Change project or folder scope/ });
const picker = (page: Page) => page.getByRole('dialog', { name: 'Scope picker' });
const nav = (page: Page) => page.getByRole('navigation', { name: 'Main navigation' });
const scopeBar = (page: Page) => page.getByRole('region', { name: 'Folder scope' });

interface Sent { tool: string; args: Record<string, unknown> }

/** Every tool call the page makes, with its arguments. */
function record(page: Page): Sent[] {
  const sent: Sent[] = [];
  page.on('request', (r: Request) => {
    const m = /\/api\/v1\/tools\/([a-z_]+)$/.exec(r.url());
    if (!m || r.method() !== 'POST') return;
    let args: Record<string, unknown> = {};
    try { args = JSON.parse(r.postData() || '{}'); } catch { /* not JSON */ }
    sent.push({ tool: m[1], args });
  });
  return sent;
}

const under = (v: unknown, folder: string) => typeof v === 'string' && (v === folder || v.startsWith(folder + '/'));

// For each screen: the Rail link, the heading, and either the tool call that must carry the scope or the sentence that says
// the screen's tools cannot filter by folder.
type Check = { applied: (s: Sent, folder: string) => boolean; what: string } | { note: RegExp };
// Routes and data shows the scope in its card header, as the mock does (no scope bar): `inCard`.
const SCREENS: { link: string; heading: RegExp; check: Check; inCard?: boolean }[] = [
  { link: 'Graph', heading: /^Graph$/, check: { what: 'structure path', applied: (s, f) => s.tool === 'structure' && under(s.args.path, f) } },
  { link: 'Routes & data', heading: /^Routes and data$/, check: { what: 'endpoints within', applied: (s, f) => s.tool === 'endpoints' && under(s.args.within, f) }, inCard: true },
  { link: 'Guided tour', heading: /tour/i, check: { note: /tour tool cannot filter by folder/ } },
  { link: 'Pull requests', heading: /review|pull request/i, check: { note: /cannot filter by folder/ } },
  { link: 'Refactor', heading: /refactor|rename/i, check: { note: /cannot filter by folder/ } },
  { link: 'Context packs', heading: /context pack/i, check: { note: /context tool cannot filter by folder/ } },
  { link: 'Rules', heading: /^Rules and architecture$/, check: { note: /policy and arch tools cannot filter by folder/ } },
  { link: 'Services', heading: /services/i, check: { what: 'endpoints within', applied: (s, f) => s.tool === 'endpoints' && under(s.args.within, f) } },
  { link: 'Dependencies', heading: /dependencies/i, check: { note: /cannot filter by folder/ } },
  { link: 'People & tests', heading: /people/i, check: { what: 'busfactor path or a folder query', applied: (s, f) => (s.tool === 'busfactor' && under(s.args.path, f)) || (s.tool === 'graph' && String(s.args.query || '').includes(`LIKE '${f}/%'`)) } },
  { link: 'Health', heading: /^Health$/, check: { what: 'hotspots path', applied: (s, f) => s.tool === 'hotspots' && under(s.args.path, f) } },
  { link: 'Agent activity', heading: /agent activity/i, check: { note: /stats tool does not split calls by folder/ } },
];

test.describe('Scope everywhere', () => {
  test('a folder picked in the scope picker is kept, shown and applied on every screen, and Back and Forward restore it', async ({ page }) => {
    test.setTimeout(240_000);
    const sent = record(page);
    await page.goto('/#/');
    await waitForSettled(page);

    // pick a top-level folder that holds others, with the picker
    await humanClick(page, scopeButton(page));
    const d = picker(page);
    await expect(d).toBeVisible();
    const item = d.getByRole('treeitem', { name: /^services folder/ });
    await humanClick(page, item);
    await expect(item).toHaveAttribute('aria-selected', 'true');
    const folder = 'services';
    await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
    await expect(d).toHaveCount(0);
    await expect.poll(() => currentHash(page)).toBe(`#/folders?focus=${folder}`);
    await waitForSettled(page);

    const visited: string[] = [];
    for (const s of SCREENS) {
      const before = sent.length;
      await humanClick(page, nav(page).getByRole('link', { name: new RegExp('^' + s.link.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')) }));
      await waitForSettled(page);
      const hash = await currentHash(page);
      expect(hash, `${s.link}: the scope is in the URL`).toMatch(new RegExp(`[?&]scope=${folder}(&|$)`));
      await expect(page.getByRole('heading', { level: 1 }).first(), `${s.link}: heading`).toHaveText(s.heading);
      if (s.inCard) await expect(page.locator('main .card-h').first(), `${s.link}: the card header names the scope`).toContainText(`Scope: ${folder}`);
      else await expect(scopeBar(page).locator('[aria-current="page"]'), `${s.link}: the scope bar names the folder`).toHaveText(folder);
      await expect(scopeButton(page), `${s.link}: the sidebar says which folder is the scope`).toContainText(folder);
      if ('note' in s.check) {
        await expect(scopeBar(page), `${s.link}: says the tools cannot filter by folder`).toContainText(s.check.note);
      } else {
        const check = s.check;
        await expect.poll(() => sent.slice(before).some((x) => check.applied(x, folder)), `${s.link}: ${check.what} carries the scope`).toBe(true);
      }
      visited.push(hash);
    }

    // a link inside a screen keeps the scope: the Symbol page, from a function link on Health or People, else the address bar
    const symbolLink = page.locator('main a[href^="#/symbol/"]').first();
    const before = sent.length;
    if (await symbolLink.count()) await humanClick(page, symbolLink);
    else await page.evaluate((f) => { location.hash = `#/symbol/Post?scope=${f}`; }, folder);
    await waitForSettled(page);
    expect(await currentHash(page)).toMatch(new RegExp(`^#/symbol/[^?]+\\?(.*&)?scope=${folder}(&|$)`));
    await expect(scopeBar(page).locator('[aria-current="page"]')).toHaveText(folder);
    await expect.poll(() => sent.slice(before).some((x) => x.tool === 'callers' && under(x.args.within, folder)), 'Symbol: callers within the scope').toBe(true);

    // Back walks the scoped views in reverse, Forward replays them
    for (let i = visited.length - 1; i >= Math.max(0, visited.length - 4); i -= 1) {
      await page.goBack();
      await expect.poll(() => currentHash(page)).toBe(visited[i]);
      await waitForSettled(page);
      if (!/^#\/data/.test(visited[i])) await expect(scopeBar(page).locator('[aria-current="page"]')).toHaveText(folder);
    }
    await page.goForward();
    await expect.poll(() => currentHash(page)).toBe(visited[visited.length - 3]);

    // Clear scope on a screen leaves it for the whole project
    await waitForSettled(page);
    await humanClick(page, scopeBar(page).getByRole('button', { name: 'Clear scope' }));
    await expect.poll(() => currentHash(page)).not.toContain('scope=');
    await expect(scopeBar(page)).toHaveCount(0);
  });

  test('the picker keeps the person on a screen that answers for a scope, with its tab', async ({ page }) => {
    await page.goto('/#/deps/licenses');
    await waitForSettled(page);
    await humanClick(page, scopeButton(page));
    const d = picker(page);
    const item = d.getByRole('treeitem', { name: /^libs folder/ });
    await humanClick(page, item);
    await expect(d.getByRole('link', { name: 'Use this scope' })).toHaveAttribute('href', '#/deps/licenses?scope=libs');
    await humanClick(page, d.getByRole('link', { name: 'Use this scope' }));
    await expect.poll(() => currentHash(page)).toBe('#/deps/licenses?scope=libs');
    await waitForSettled(page);
    await expect(scopeBar(page).locator('[aria-current="page"]')).toHaveText('libs');
    await page.goBack();
    await expect.poll(() => currentHash(page)).toBe('#/deps/licenses');
    await expect(scopeBar(page)).toHaveCount(0);
  });
});
