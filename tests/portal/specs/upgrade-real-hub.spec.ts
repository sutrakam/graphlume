// C-5 against a real hub, not a mocked answer: an index one migration behind
// is served as a 409 schema_outdated with {have, want}; the portal raises one
// banner naming `graphlume migrate` and the two versions; after the migration
// the same hub, never restarted, serves the page again.
import { execFileSync } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';
import { test, expect } from '../fixtures/portal';
import { REPO_ROOT } from '../fixtures/global-setup';

test.describe('upgrade banner on a real hub', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'the banner does not depend on width');

  test('C-5: an index one schema behind shows the migrate banner, and recovers after migrate without a hub restart', async ({ page, request }) => {
    const hub = new URL(process.env.PORTAL_URL!).origin;
    const home = process.env.PORTAL_HOME!;
    const bin = process.env.PORTAL_BIN!;
    expect(home, 'global setup exports the run\'s HOME').toBeTruthy();
    const env = {
      ...process.env, HOME: home,
      XDG_CONFIG_HOME: path.join(home, '.config'), XDG_CACHE_HOME: path.join(home, '.cache'), XDG_DATA_HOME: path.join(home, '.local', 'share'),
    };

    // A project of its own, so no other spec sees an outdated index.
    const dir = path.join(path.dirname(process.env.PORTAL_PROJECT!), `outdated-${Date.now().toString(36)}`);
    fs.cpSync(path.join(REPO_ROOT, 'tests', 'testdata', 'payments-platform', 'workspace', 'libs', 'payments-core'), dir, { recursive: true });
    const run = (cmd: string, args: string[]) => execFileSync(cmd, args, { cwd: dir, env, encoding: 'utf8', timeout: 120_000 });
    run('git', ['init', '-q', '-b', 'main']);
    run('git', ['add', '-A']);
    run('git', ['-c', 'user.name=AR', '-c', 'user.email=ar@example.invalid', '-c', 'commit.gpgsign=false', 'commit', '-q', '-m', 'outdated: its own repository']);
    run(bin, ['init', '--index', '--project', dir]);

    const before = await (await request.get(`${hub}/api/v1/hub`)).json();
    const { projects } = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
    const p = (projects as { id: string; path: string }[]).find((x) => x.path === dir);
    expect(p, `the hub lists ${dir}`).toBeTruthy();
    const auth = { headers: { 'X-GraphLume-Hub-Token': before.token } };
    expect((await request.post(`${hub}/api/v1/hub/projects/${encodeURIComponent(p!.id)}`, auth)).ok()).toBe(true);

    try {
      // One migration behind: drop the newest applied version's row, as an
      // index built by the previous release would lack it.
      // node:sqlite through getBuiltinModule: Playwright's loader cannot import it statically.
      const { DatabaseSync } = process.getBuiltinModule('node:sqlite') as typeof import('node:sqlite');
      const db = new DatabaseSync(path.join(dir, '.graphlume', 'index.db'));
      const want = (db.prepare('SELECT max(version) AS v FROM schema_migrations').get() as { v: number }).v;
      db.prepare('DELETE FROM schema_migrations WHERE version = ?').run(want);
      db.close();
      const have = want - 1;

      const refused = page.waitForResponse((r) => r.url().startsWith(`${hub}/p/${p!.id}/api/v1/`) && r.status() >= 400);
      await page.goto(`${hub}/p/${p!.id}/#/home`);
      const res = await refused;
      expect(res.status(), 'the hub refuses an outdated index with 409').toBe(409);
      const body = await res.json();
      expect(body).toMatchObject({ code: 'schema_outdated', fix: 'graphlume migrate', schema: { have, want } });

      const banner = page.getByRole('alert');
      await expect(banner).toHaveCount(1);
      await expect(banner).toContainText(`index schema v${have}; this GraphLume reads v${want}`);
      await expect(banner.locator('.cmd code')).toHaveText('graphlume migrate');

      expect(run(bin, ['migrate', '--project', dir])).toContain(String(want));

      const failed: string[] = [];
      page.on('response', (r) => { if (r.url().includes('/api/v1/') && r.status() >= 400) failed.push(`${r.status()} ${r.url()}`); });
      await page.reload();
      await expect(page.getByRole('heading', { level: 2, name: 'The state of this index' })).toBeVisible();
      await expect(page.getByRole('alert')).toHaveCount(0);
      await page.waitForLoadState('networkidle');
      expect(failed, 'no request fails after the migration').toEqual([]);

      const after = await (await request.get(`${hub}/api/v1/hub`)).json();
      expect(after.pid, 'the same hub answered before and after').toBe(before.pid);
    } finally {
      await request.delete(`${hub}/api/v1/hub/projects/${encodeURIComponent(p!.id)}`, auth);
    }
  });
});
