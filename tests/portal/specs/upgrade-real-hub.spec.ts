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
    const auth = { headers: { 'X-GraphLume-Hub-Token': process.env.PORTAL_HUB_TOKEN! } };
    expect((await request.post(`${hub}/api/v1/hub/projects/${encodeURIComponent(p!.id)}`, auth)).ok()).toBe(true);

    try {
      // One migration behind, as an index built by the previous release is:
      // undo the newest migration and its row. A migration that ships a
      // .down.sql (an ALTER TABLE has no CREATE to drop) is undone by it;
      // otherwise drop what its CREATE statements made. Deleting the row alone
      // leaves its tables behind, which no older index has, and the migration
      // then fails on "already exists".
      // node:sqlite through getBuiltinModule: Playwright's loader cannot import it statically.
      const { DatabaseSync } = process.getBuiltinModule('node:sqlite') as typeof import('node:sqlite');
      const db = new DatabaseSync(path.join(dir, '.graphlume', 'index.db'));
      const newest = db.prepare('SELECT version AS v, name FROM schema_migrations ORDER BY version DESC LIMIT 1').get() as { v: number; name: string };
      const want = newest.v;
      const file = path.join(REPO_ROOT, 'internal', 'store', 'migrations', `${String(want).padStart(4, '0')}_${newest.name}.sql`);
      const down = file.replace(/\.sql$/, '.down.sql');
      if (fs.existsSync(down)) {
        db.exec(fs.readFileSync(down, 'utf8'));
      } else {
        const sql = fs.readFileSync(file, 'utf8').replace(/--[^\n]*/g, '');
        const statements = sql.split(';').map((x) => x.trim()).filter(Boolean);
        const undo = statements.map((st) => {
          const m = /^CREATE\s+(?:UNIQUE\s+|VIRTUAL\s+)?(TABLE|INDEX|TRIGGER|VIEW)\s+(?:IF\s+NOT\s+EXISTS\s+)?(\w+)/i.exec(st);
          if (!m) throw new Error(`cannot undo migration ${file}: it has no .down.sql, and only CREATE statements are understood here, not: ${st.slice(0, 80)}`);
          return `DROP ${m[1].toUpperCase()} IF EXISTS ${m[2]}`;
        });
        for (const st of undo.reverse()) db.exec(st);
      }
      db.prepare('DELETE FROM schema_migrations WHERE version = ?').run(want);
      db.close();
      // An index the previous release built carries no stamp; GraphLume
      // reads it because it was on this machine when the machine key was
      // made, which put it on the legacy list. Without that entry the hub
      // would rightly refuse it as an index from elsewhere.
      const legacyFile = path.join(home, '.graphlume', 'index-trust-legacy.json');
      const legacy = fs.existsSync(legacyFile) ? JSON.parse(fs.readFileSync(legacyFile, 'utf8')) : { indexes: [] };
      legacy.indexes = [...(legacy.indexes ?? []), fs.realpathSync(path.join(dir, '.graphlume', 'index.db'))];
      fs.writeFileSync(legacyFile, JSON.stringify(legacy, null, 2) + '\n', { mode: 0o600 });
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

      // Only requests sent after the migration count: one the old page sent
      // while migrate ran read the index before it, and rightly heard 409.
      // execFileSync blocks this process, so the events of those requests are
      // delivered only now; the request's own start time tells them apart.
      const migrated = Date.now();
      const failed: string[] = [];
      page.on('response', (r) => {
        if (r.request().timing().startTime < migrated) return;
        if (r.url().includes('/api/v1/') && r.status() >= 400) failed.push(`${r.status()} ${r.url()}`);
      });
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
