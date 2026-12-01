# Audit plan 3: portal UI fixes, with a real Playwright suite for `graphlume ui`

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Every task is test-first: write the Playwright (or Go) test, watch it fail for the reason stated, make the change, watch it pass, commit. Do not batch tasks into one commit.

**Goal:** Fix the desktop portal defects found by the 2026-11-30 audit (`.tmp/graphlume-audit/AUDIT_REPORT.md` section 5: C-2, C-3, C-5 UI part, C-6, W-6, W-7, W-9, W-11, W-12, W-13, P-1, P-2, P-6, P-7, P-8), and give `graphlume ui` the browser test suite it has never had, so these fixes stay fixed.

**Architecture:** The portal is a static SPA (`internal/portal/assets/{index.html,app.js,map.js,app.css}`) embedded in the binary and served per project by the hub (`internal/uihub`) at `/p/{id}/`. Every figure on a page is `POST /p/{id}/api/v1/tools/{name}`. Today the only portal tests are Go tests that grep the asset sources (`internal/portal/portal_test.go`); the 24-spec Playwright suite in `tests/studio` drives the hidden `studio` command, not `graphlume ui`, and no JavaScript in `app.js`/`map.js` is executed by any automated test (TEST_GAPS.md). This plan adds `tests/portal/`: a Playwright suite whose global setup builds the binary from the working tree, generates the synthetic payments-platform workspace (with its git history) plus enough bulk routes and tables to exceed one page, indexes it under an isolated `HOME`, and starts `graphlume ui --foreground --port 0` on a free loopback port. Each fix then lands as: failing spec, CSS/JS change, passing spec, commit. One server-side change (W-9: `hotspots` tool answers through the existing per-revision `hotspotCache`) is Go TDD in `internal/mcp`.

**Tech Stack:** Go 1.26 (`go build`, `go test`), vanilla ES modules + CSS (no build step; CSP forbids inline script/style), Playwright `@playwright/test` 1.62.0 (Chromium only; same pin as `tests/studio`), Node 22, TypeScript (type-checked by Playwright's loader, `tsc --noEmit` for CI).

**Dependency on audit plan 4 (backend, upgrade path):** C-5's server half belongs to plan 4. This plan implements only the SPA half against this agreed contract, and tests it with routed (mocked) responses, so it does not wait for plan 4 to merge:

```
HTTP 409 Conflict, Content-Type: application/json, from the hub for /p/{id}/api/v1/...
{"error":"pay-core: index schema is v5 but this build expects v6","code":"schema_outdated","fix":"graphlume migrate","project":"pay-core","schema":{"have":5,"want":6}}

> **Reconciled with plan 4 (Task 3):** the hub sends exactly this shape. `want` becomes **7** once plan 4's migration 0007 lands, so the banner must read `schema.want`, never hard-code 6. Plan 4 also sends `code:"schema_newer"` (same shape, `fix` is a sentence, not a command) for an index made by a newer build; show it through the same banner with the `fix` text as-is. `no_index` has no `schema` member.

HTTP 409 Conflict, same shape, for a project with no index
{"error":"beta has no index","code":"no_index","fix":"graphlume index","project":"beta"}
```

The SPA reads only `code` and `fix` (falling back to `body.error.code` for errors from the tool endpoint itself, which nests them as `{"error":{"code","message"}}`, see `internal/restapi/restapi.go:88-96`). `schema` is optional. Plan 4 owns the hub-side Go test (`internal/uihub`: `TestOutdatedSchemaServesUpgradeBanner`) and the real v5-index integration check.

**Ground rules for every task**

- Branch `dev`. Never push, tag, or run CI on origin (owner's standing rule).
- Commit author is exactly `Satyendra Singh <hi@satyendra.dev>`. No `Co-Authored-By` or any AI attribution line, in any commit of this plan. Use: `git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "<area>: <sentence>"` (repo style: lowercase area, colon, plain sentence).
- The assets are embedded in the binary. The Playwright global setup rebuilds the binary on every run, so a run always serves the current assets. Do not point `GRAPHLUME_BIN` at an old binary while doing these tasks.
- Every rule in `internal/portal/portal_test.go` still holds: no inline style or script, no `.innerHTML`/`style:`/`.cssText`/`setAttribute('style'` in JS, every `var(--x)` must be a defined token, no literal hex colour below the dark block, every animation stilled under `prefers-reduced-motion`. Run `go test ./internal/portal/ -count=1` in every task that touches assets.
- Web-first assertions only (`await expect(locator).toX()`, `expect.poll`). No `page.waitForTimeout`, no fixed sleeps in specs.

---

## File structure

| Path | Status | Responsibility |
|---|---|---|
| `tests/portal/package.json` | create | Test-only package; `@playwright/test` 1.62.0; scripts |
| `tests/portal/package-lock.json` | create (by `npm install`) | Locked install for `npm ci` |
| `tests/portal/.gitignore` | create | `node_modules/`, `.out/` |
| `tests/portal/tsconfig.json` | create | Strict TS for specs and fixtures |
| `tests/portal/playwright.config.ts` | create | Four desktop projects 1280/1440/1920/2560, global setup |
| `tests/portal/fixtures/global-setup.ts` | create | Build binary, build fixture workspace + bulk files, index, start hub, teardown |
| `tests/portal/fixtures/portal.ts` | create | `test`/`expect` with `baseURL` from the hub, helpers (`open`, `noHorizontalOverflow`, `coveredAtCentre`, `toolCalls`) |
| `tests/portal/README.md` | create | How to run, what the fixture contains |
| `tests/portal/specs/smoke.spec.ts` | create | Core path + guards migrated from the audit draft |
| `tests/portal/specs/dock.spec.ts` | create | C-2, collapsed-dock overlap |
| `tests/portal/specs/header.spec.ts` | create | C-6, P-1, P-7 |
| `tests/portal/specs/map-rail.spec.ts` | create | P-2 |
| `tests/portal/specs/width.spec.ts` | create | W-6, P-6 |
| `tests/portal/specs/where-cell.spec.ts` | create | W-7 |
| `tests/portal/specs/inventory-paging.spec.ts` | create | C-3 |
| `tests/portal/specs/requests.spec.ts` | create | W-9 (client) |
| `tests/portal/specs/symbol-confidence.spec.ts` | create | W-11 |
| `tests/portal/specs/errors.spec.ts` | create | W-12, C-5 (UI) |
| `tests/portal/specs/console.spec.ts` | create | W-13 |
| `tests/portal/specs/toast.spec.ts` | create | P-8 |
| `internal/portal/assets/app.css` | modify | Layout, header, tables, banner, console styles |
| `internal/portal/assets/app.js` | modify | Dock height, paging, memo, retry, banner, console, toast |
| `internal/portal/assets/index.html` | modify | Placeholder, banner slot, console Copy/Clear |
| `internal/portal/portal_test.go` | modify | Allow the one layout token `--dock-h` |
| `internal/mcp/hotspotcache.go` | modify | Key rankings by options; `rankHotspotsFor` |
| `internal/mcp/structure.go` | modify | `findHotspots` answers through the cache |
| `internal/mcp/hotspotcache_test.go` | modify | `TestHotspotsToolReusesTheRankingForOneRevision` |
| `.github/workflows/ci.yml` | modify | `portal-e2e` job (committed, not run) |
| `CHANGELOG.md` | modify | `[1.1.0]` → `### Fixed` lines |

Mapping of the audit draft `.tmp/graphlume-audit/tests/portal-desktop-qa.spec.ts` into the suite (the draft stays in `.tmp`, untracked; it is superseded by these files):

| Draft test | Lands in | Task |
|---|---|---|
| core path: home → search → symbol | `smoke.spec.ts` | 1 |
| UI-POL-12 SQL refuses writes (passes today; guard) | `smoke.spec.ts` | 1 |
| UI-CRIT-01 dock covers map controls | `dock.spec.ts` (labels fixed: the buttons are named `Zoom in`, `Zoom out`, `Fit to view`, `Toggle overview`, `map.js:205-209`) | 2 |
| UI-WARN-02 collapsed bar hides side footer | `dock.spec.ts` | 2 |
| UI-POL-04 header heights | `header.spec.ts` | 3 |
| UI-WARN-05 search ≥ 200px at 1280 | `header.spec.ts` (raised to 280px) | 3 |
| UI-POL-06 rail headings clipped | `map-rail.spec.ts` | 4 |
| UI-WARN-07 width at 2560 | `width.spec.ts` | 5 |
| UI-WARN-03 uneven rows | `where-cell.spec.ts` | 6 |
| UI-WARN-10 four confidence levels | `symbol-confidence.spec.ts` | 10 |
| UI-WARN-09 500 says retry | `errors.spec.ts` | 11 |
| UI-CRIT-08 schema mismatch banner | `errors.spec.ts` (mocked contract instead of `skip`) | 12 |
| UI-POL-11 unknown verb hint | `console.spec.ts` | 13 |

---

## Task 0: Baseline

**Files:** none.

- [ ] **Step 1: Confirm a clean starting point**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git status --short -- internal/ tests/ .github/
go test ./internal/portal/ ./internal/uihub/ -count=1
go test ./internal/mcp/ -run 'Hotspot' -count=1
```

Expected: `git status` prints nothing for those paths; each `go test` prints `ok  	github.com/satyendrakumarsingh/graphlume/internal/...`. If anything fails, stop and fix or report before Task 1.

---

## Task 1: Establish the `tests/portal` Playwright suite

**Files:**
- Create: `tests/portal/package.json`, `tests/portal/.gitignore`, `tests/portal/tsconfig.json`, `tests/portal/playwright.config.ts`, `tests/portal/fixtures/global-setup.ts`, `tests/portal/fixtures/portal.ts`, `tests/portal/specs/smoke.spec.ts`, `tests/portal/README.md`

- [ ] **Step 1: Package, ignore file, tsconfig**

`tests/portal/package.json`:

```json
{
  "name": "graphlume-portal-tests",
  "private": true,
  "version": "0.0.0",
  "description": "End-to-end tests for the graphlume ui portal. Test-only; never shipped.",
  "scripts": {
    "test": "playwright test",
    "test:1280": "playwright test --project=desktop-1280",
    "test:ci": "playwright test --project=desktop-1280 --project=desktop-1440 --project=desktop-1920",
    "typecheck": "tsc --noEmit -p ."
  },
  "devDependencies": {
    "@playwright/test": "1.62.0",
    "typescript": "5.9.3"
  }
}
```

`tests/portal/.gitignore`:

```
node_modules/
.out/
```

`tests/portal/tsconfig.json` (same compiler options as `tests/studio/tsconfig.json`):

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "CommonJS",
    "moduleResolution": "Node",
    "lib": ["ES2022", "DOM"],
    "strict": true,
    "esModuleInterop": true,
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["**/*.ts"],
  "exclude": ["node_modules", ".out"]
}
```

- [ ] **Step 2: Global setup: binary, fixture, index, hub**

`tests/portal/fixtures/global-setup.ts`:

```ts
// Builds what the portal suite runs against, once per run:
//   1. the graphlume binary from this working tree (the portal's assets are embedded in it);
//   2. the synthetic payments-platform workspace with its git history
//      (internal/studio/testdata/make-workspace.sh), plus a generated package with
//      260 routes and 60 tables so every inventory has more rows than one page (50);
//   3. its index, under a HOME that belongs to this run, so the developer's
//      ~/.graphlume (registry, hub.json) is never read or written;
//   4. the hub: `graphlume --json ui --foreground --port 0`, whose JSON line names the URL.
// PORTAL_URL and PORTAL_PROJECT are set for the workers. The returned function stops the hub.

import { ChildProcess, execFileSync, spawn } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';

export const SUITE_ROOT = path.resolve(__dirname, '..');
export const REPO_ROOT = path.resolve(SUITE_ROOT, '..', '..');
export const BULK_ROUTES = 260;
export const BULK_TABLES = 60;

const id3 = (i: number) => String(i).padStart(3, '0');

export function bulkGo(routes: number, tables: number): string {
  const out = [
    '// Package bulk exists for the portal tests: enough routes and tables that',
    '// every inventory page has more rows than one page of an answer.',
    'package bulk',
    '',
    'import (',
    '\t"context"',
    '\t"database/sql"',
    '\t"net/http"',
    ')',
    '',
    '// Register adds the bulk routes.',
    'func Register(mux *http.ServeMux) {',
  ];
  for (let i = 1; i <= routes; i++) out.push(`\tmux.HandleFunc("GET /bulk/r${id3(i)}", Serve)`);
  out.push('}', '', '// Serve answers every bulk route.',
    'func Serve(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }', '',
    '// Touch writes one row to every bulk table.', 'func Touch(ctx context.Context, db *sql.DB) error {');
  for (let i = 1; i <= tables; i++) {
    out.push(`\tif _, err := db.ExecContext(ctx, "INSERT INTO bulk_t${id3(i)} (id) VALUES (1)"); err != nil {`, '\t\treturn err', '\t}');
  }
  out.push('\treturn nil', '}', '');
  return out.join('\n');
}

export function bulkSQL(tables: number): string {
  const out: string[] = [];
  for (let i = 1; i <= tables; i++) out.push(`CREATE TABLE bulk_t${id3(i)} (\n    id bigint PRIMARY KEY\n);`);
  return out.join('\n') + '\n';
}

function readJSON(child: ChildProcess, timeoutMs: number): Promise<{ url: string; project: string }> {
  return new Promise((resolve, reject) => {
    let buf = '';
    const timer = setTimeout(() => reject(new Error(`the hub printed no JSON within ${timeoutMs} ms: ${buf}`)), timeoutMs);
    child.once('exit', (code) => { clearTimeout(timer); reject(new Error(`the hub exited with ${code} before it was ready: ${buf}`)); });
    child.stdout!.on('data', (chunk: Buffer) => {
      buf += chunk.toString('utf8');
      try {
        const v = JSON.parse(buf);
        clearTimeout(timer);
        resolve(v);
      } catch { /* not a whole JSON value yet */ }
    });
  });
}

async function waitReady(url: string, timeoutMs: number): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  let last = '';
  while (Date.now() < deadline) {
    try {
      const r = await fetch(url, { signal: AbortSignal.timeout(2000) });
      if (r.ok) { await r.arrayBuffer(); return; }
      last = `HTTP ${r.status}`;
    } catch (e) { last = (e as Error).message; }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`the portal at ${url} was not ready within ${timeoutMs} ms (${last})`);
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  const runDir = path.resolve(process.env.PORTAL_OUT_DIR || path.join(SUITE_ROOT, '.out', `${Date.now().toString(36)}-${process.pid}`));
  fs.mkdirSync(runDir, { recursive: true });
  fs.mkdirSync(path.join(SUITE_ROOT, '.out'), { recursive: true });
  fs.writeFileSync(path.join(SUITE_ROOT, '.out', 'LATEST'), runDir + '\n');
  const home = path.join(runDir, 'home');
  const project = path.join(runDir, 'payments-platform');
  fs.mkdirSync(home, { recursive: true });
  const logFile = path.join(runDir, 'setup.log');
  const log = fs.openSync(logFile, 'a');
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    HOME: home,
    XDG_CONFIG_HOME: path.join(home, '.config'),
    XDG_CACHE_HOME: path.join(home, '.cache'),
    XDG_DATA_HOME: path.join(home, '.local', 'share'),
    GIT_AUTHOR_DATE: '2026-01-02T00:00:00Z',
    GIT_COMMITTER_DATE: '2026-01-02T00:00:00Z',
  };
  const run = (cmd: string, args: string[], cwd: string) =>
    execFileSync(cmd, args, { cwd, env: { ...env, HOME: cmd === 'go' ? process.env.HOME : home }, stdio: ['ignore', log, log], timeout: 300_000 });

  const bin = process.env.GRAPHLUME_BIN ? path.resolve(process.env.GRAPHLUME_BIN) : path.join(SUITE_ROOT, '.out', 'bin', 'graphlume');
  if (!process.env.GRAPHLUME_BIN) run('go', ['build', '-o', bin, './cmd/graphlume'], REPO_ROOT);

  run('bash', [path.join(REPO_ROOT, 'internal', 'studio', 'testdata', 'make-workspace.sh'), project], REPO_ROOT);
  fs.mkdirSync(path.join(project, 'services', 'bulk'), { recursive: true });
  fs.writeFileSync(path.join(project, 'services', 'bulk', 'go.mod'), 'module example.com/payments-platform/services/bulk\n\ngo 1.22\n');
  fs.writeFileSync(path.join(project, 'services', 'bulk', 'bulk.go'), bulkGo(BULK_ROUTES, BULK_TABLES));
  fs.writeFileSync(path.join(project, 'db', 'migrations', '900_bulk.sql'), bulkSQL(BULK_TABLES));
  run('git', ['add', '-A'], project);
  run('git', ['-c', 'user.name=AR', '-c', 'user.email=ar@example.invalid', 'commit', '-q', '-m', 'bulk: routes and tables for the portal tests'], project);
  run(bin, ['init', '--index', '--project', project], project);
  fs.closeSync(log);

  const hubLog = fs.openSync(path.join(runDir, 'hub.log'), 'a');
  const hub = spawn(bin, ['--json', 'ui', '--foreground', '--port', '0', '--project', project], {
    cwd: project, env, stdio: ['ignore', 'pipe', hubLog],
  });
  let info: { url: string; project: string };
  try {
    info = await readJSON(hub, 60_000);
    await waitReady(info.url, 30_000);
  } catch (e) {
    hub.kill('SIGTERM');
    throw new Error(`${(e as Error).message}\nsee ${logFile} and ${path.join(runDir, 'hub.log')}`);
  }
  process.env.PORTAL_URL = info.url.endsWith('/') ? info.url : info.url + '/';
  process.env.PORTAL_PROJECT = project;
  process.env.PORTAL_BIN = bin;

  return async () => {
    if (hub.exitCode === null) {
      const gone = new Promise((r) => hub.once('exit', r));
      hub.kill('SIGTERM');
      await gone;
    }
    fs.closeSync(hubLog);
  };
}
```

- [ ] **Step 3: Config**

`tests/portal/playwright.config.ts`:

```ts
import { defineConfig } from '@playwright/test';
import * as path from 'path';

const OUT = path.join(__dirname, '.out');

export default defineConfig({
  testDir: './specs',
  globalSetup: require.resolve('./fixtures/global-setup'),
  outputDir: path.join(OUT, 'test-results'),
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: true,
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: [['list'], ['html', { open: 'never', outputFolder: path.join(OUT, 'report') }]],
  use: {
    browserName: 'chromium',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    deviceScaleFactor: 1,
    colorScheme: 'light',
    reducedMotion: 'reduce',
    timezoneId: 'UTC',
    locale: 'en-US',
  },
  projects: [
    { name: 'desktop-1280', use: { viewport: { width: 1280, height: 800 } } },
    { name: 'desktop-1440', use: { viewport: { width: 1440, height: 900 } } },
    { name: 'desktop-1920', use: { viewport: { width: 1920, height: 1080 } } },
    { name: 'desktop-2560', use: { viewport: { width: 2560, height: 1440 } } },
  ],
});
```

- [ ] **Step 4: Test fixture and helpers**

`tests/portal/fixtures/portal.ts`:

```ts
import { test as base, expect, Page } from '@playwright/test';

export { expect };
export const SYM = 'writeJSON'; // services/checkout-api/internal/api/json.go: 8 call sites in the fixture

export const test = base.extend({
  // The hub's URL is only known after global setup started it.
  baseURL: async ({}, use) => { await use(process.env.PORTAL_URL); },
});

/** Opens a route (`home`, `map`, `s/writeJSON`) and waits for the view to draw something. */
export async function open(page: Page, route: string): Promise<void> {
  await page.goto(`${process.env.PORTAL_URL}#/${route}`);
  await expect(page.locator('#view > *').first()).toBeVisible();
}

export async function noHorizontalOverflow(page: Page): Promise<void> {
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth),
    { message: 'horizontal overflow in px' }).toBeLessThanOrEqual(0);
}

/** True when the element under the centre of `selector`'s box is not inside it. */
export function coveredAtCentre(page: Page, selector: string): Promise<boolean> {
  return page.locator(selector).evaluate((el) => {
    const r = el.getBoundingClientRect();
    const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return !el.contains(top);
  });
}

/** Counts POSTs to each tool from now on, by tool name. */
export function toolCalls(page: Page): Map<string, number> {
  const counts = new Map<string, number>();
  page.on('request', (r) => {
    const m = /\/api\/v1\/tools\/([a-z_]+)$/.exec(new URL(r.url()).pathname);
    if (m && r.method() === 'POST') counts.set(m[1], (counts.get(m[1]) ?? 0) + 1);
  });
  return counts;
}
```

- [ ] **Step 5: Smoke spec (migrated from the draft; passes today)**

`tests/portal/specs/smoke.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow, SYM } from '../fixtures/portal';

test('core path: home shows the index counts, search finds a symbol, its page lists callers', async ({ page }) => {
  await open(page, 'home');
  await expect(page.getByText(/[\d,]+ files, [\d,]+ definitions and [\d,]+ relationships are indexed/)).toBeVisible();
  await noHorizontalOverflow(page);
  await page.locator('#q').fill(SYM);
  await expect(page.locator('#jump .jump-item').first()).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`#/(s|search)`));
  await open(page, `s/${SYM}`);
  await expect(page.getByRole('heading', { level: 1, name: SYM })).toBeVisible();
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await noHorizontalOverflow(page);
});

test('guard: the SQL page refuses a write statement with a clear message', async ({ page }) => {
  await open(page, 'sql');
  const input = page.locator('#view input.term-input');
  await input.fill('delete from symbols');
  await input.press('Enter');
  await expect(page.locator('#sql-result-container')).toContainText(/read-only|not allowed|only SELECT/i);
});
```

- [ ] **Step 6: Install and run**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npm install
npx playwright install chromium   # only if ~/Library/Caches/ms-playwright lacks the 1.62.0 build
npx playwright test specs/smoke.spec.ts
```

Expected: `8 passed` (2 tests x 4 projects). If global setup fails, read `.out/<run>/setup.log` and `hub.log` (path in `.out/LATEST`).

- [ ] **Step 7: Check the fixture has what later tasks rely on**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
RUN=$(cat tests/portal/.out/LATEST); G=tests/portal/.out/bin/graphlume; P="$RUN/payments-platform"
HOME="$RUN/home" $G --project "$P" tool call endpoints limit=1 | sed -n 2p
HOME="$RUN/home" $G --project "$P" tool call tables limit=1 | sed -n 2p
HOME="$RUN/home" $G --project "$P" tool call callers name=writeJSON | grep -cE 'api/[a-z_]+\.go:[0-9]+'
```

Expected: the endpoints summary names a total of at least 260 (`... of 26x ...`); the tables summary a total of at least 60; the `grep -c` prints a number ≥ 5. If tables shows fewer than 60, the bulk `ExecContext` strings were not recognised: change them to `db.QueryContext(ctx, "SELECT id FROM bulk_tNNN")` in `bulkGo` and rerun before continuing.

- [ ] **Step 8: README**

`tests/portal/README.md`:

```markdown
# Portal tests (`graphlume ui`)

Playwright tests for the portal the `ui` command serves (`internal/portal/assets`). Not the hidden
`studio` command: that suite is `tests/studio`.

    cd tests/portal
    npm install
    npm test                 # 1280, 1440, 1920 and 2560 wide
    npm run test:1280        # the 13-inch floor only

Global setup builds `graphlume` from this working tree into `.out/bin/`, generates the synthetic
payments-platform workspace (`internal/studio/testdata/make-workspace.sh`) plus `services/bulk`
(260 routes, 60 tables) under `.out/<run>/`, indexes it with `HOME` set to `.out/<run>/home`, and
starts `graphlume ui --foreground --port 0`. Your own `~/.graphlume` is never touched.
`GRAPHLUME_BIN` uses another binary instead of building one. `.out/LATEST` names the last run.
```

- [ ] **Step 9: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add tests/portal/package.json tests/portal/package-lock.json tests/portal/.gitignore tests/portal/tsconfig.json \
  tests/portal/playwright.config.ts tests/portal/fixtures tests/portal/specs/smoke.spec.ts tests/portal/README.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/portal: a Playwright suite for graphlume ui over an isolated, indexed fixture"
```

---

## Task 2: C-2, the console dock takes room instead of covering the page

**Files:**
- Create: `tests/portal/specs/dock.spec.ts`
- Modify: `internal/portal/assets/app.css:15-27` (new `:root` block after line 49), `:118-119`, `:140`, `:283`
- Modify: `internal/portal/assets/app.js:2409-2412` (`toggleDock`) and start-up block
- Modify: `internal/portal/portal_test.go:313` (`TestEveryColourIsADefinedToken`)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/dock.spec.ts`:

```ts
import { test, expect, open, coveredAtCentre } from '../fixtures/portal';

const MAP_CONTROLS = ['Zoom in', 'Zoom out', 'Fit to view', 'Toggle overview'];

test('C-2: the open console leaves the map zoom, fit and overview controls clickable', async ({ page }) => {
  await open(page, 'map');
  await page.locator('#dock-btn').click();
  await expect(page.locator('#dock-drawer')).toBeVisible();
  for (const name of MAP_CONTROLS) {
    const sel = `.mp-zoom button[aria-label="${name}"]`;
    await expect(page.locator(sel)).toBeVisible();
    await expect.poll(() => coveredAtCentre(page, sel), { message: `${name} is under the dock` }).toBe(false);
  }
  await expect.poll(() => coveredAtCentre(page, '.mp-statusbar')).toBe(false);
});

test('C-2: the collapsed console bar does not cover the side rail footer', async ({ page }) => {
  await open(page, 'home');
  await expect.poll(() => coveredAtCentre(page, '.side-foot')).toBe(false);
});
```

- [ ] **Step 2: Run it and watch it fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal && npx playwright test specs/dock.spec.ts
```

Expected: `8 failed`, with messages `Zoom in is under the dock` (first test) and `Expected: false Received: true` for `.side-foot` (second test).

- [ ] **Step 3: CSS: one height token for the dock, and the layout subtracts it**

In `app.css`, directly after the third theme block (after line 49 `}`), add:

```css
/* The console dock is part of the layout, not laid over it. --dock-h is its
   height, kept current by app.js (ResizeObserver on #cli-dock): the collapsed
   bar, or the bar and the open drawer. Everything sized to the viewport
   subtracts it, so nothing on the page sits under the dock. */
:root { --dock-h: 37px; }
```

Change line 53 to add the padding:

```css
body { margin: 0; background: var(--ground); color: var(--ink); font: 15px/1.55 var(--body); -webkit-font-smoothing: antialiased; padding-bottom: var(--dock-h); }
```

Lines 118-119 become:

```css
.shell { display: grid; grid-template-columns: 240px minmax(0, 1fr); min-height: calc(100vh - 56px - var(--dock-h)); }
.side { position: sticky; top: 56px; height: calc(100vh - 56px - var(--dock-h)); overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding: 12px 8px; background: var(--sheet); border-right: 1px solid var(--line); }
```

Line 140 becomes:

```css
body.is-map main { padding: 0; max-width: none; height: calc(100vh - 56px - var(--dock-h)); overflow: hidden; }
```

Line 283 (toast) keeps clear of the dock:

```css
.toast { position: fixed; bottom: calc(var(--dock-h) + 16px); left: 50%; transform: translateX(-50%); background: var(--ink); color: var(--sheet); padding: 8px 16px; border-radius: 6px; font-size: 14px; opacity: 0; pointer-events: none; z-index: 101; }
```

- [ ] **Step 4: JS: keep `--dock-h` equal to the dock's real height**

In `app.js`, replace `toggleDock` (lines 2409-2412) with:

```js
function toggleDock() {
  const drawer = $('#dock-drawer');
  if (drawer) drawer.classList.toggle('hidden');
}

/* The dock's height is a layout fact: the bar alone, or the bar and the open
   drawer. The page reads it as --dock-h (app.css), measured rather than
   assumed, so a drawer of another height still leaves the page clear. */
const dockEl = $('#cli-dock');
if (dockEl) {
  const dockHeight = () => document.documentElement.style.setProperty('--dock-h', `${Math.ceil(dockEl.getBoundingClientRect().height)}px`);
  new ResizeObserver(dockHeight).observe(dockEl);
  dockHeight();
}
```

(`style.setProperty` goes through the CSSOM, which the CSP permits; it contains none of the strings `TestThePageNeedsNothingThePolicyForbids` bans.)

- [ ] **Step 5: Let the token test accept the one layout token**

`internal/portal/portal_test.go` line 313 becomes:

```go
	defined := map[string]bool{"display": true, "body": true, "mono": true, "dock-h": true} // the three type stacks, and the console dock's height (a length, set by app.js)
```

- [ ] **Step 6: Run everything for this task**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/dock.spec.ts specs/smoke.spec.ts
```

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/portal`; Playwright `16 passed`.

- [ ] **Step 7: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add internal/portal/assets/app.css internal/portal/assets/app.js internal/portal/portal_test.go tests/portal/specs/dock.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the console dock takes its own room, so the map controls and the rail footer stay clickable"
```

---

## Task 3: C-6, P-1, P-7, a usable search box at 1280

**Files:**
- Create: `tests/portal/specs/header.spec.ts`
- Modify: `internal/portal/assets/app.css:85` (`.search`), `:104` (`.top-right`), new media block after line 115
- Modify: `internal/portal/assets/index.html:37` (placeholder)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/header.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import type { Page } from '@playwright/test';

async function placeholderFits(page: Page): Promise<boolean> {
  return page.locator('#q').evaluate((el) => {
    const input = el as HTMLInputElement;
    const cs = getComputedStyle(input);
    const ctx = document.createElement('canvas').getContext('2d')!;
    ctx.font = cs.font;
    const room = input.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    return ctx.measureText(input.placeholder).width <= room;
  });
}

for (const route of ['home', 'map', 'health']) {
  test(`C-6: the search box is at least 280px wide and the header fits (${route})`, async ({ page }) => {
    await open(page, route);
    await expect.poll(() => page.locator('#q').evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThanOrEqual(280);
    await expect.poll(() => page.locator('.top-right').evaluate((el) => el.getBoundingClientRect().right <= window.innerWidth)).toBe(true);
    await noHorizontalOverflow(page);
  });
}

test('P-7: the search placeholder is shown whole', async ({ page }) => {
  await open(page, 'home');
  await expect.poll(() => placeholderFits(page)).toBe(true);
});

test('P-1: every control in the header right cluster is 32px high', async ({ page }) => {
  await open(page, 'home');
  const heights = await page.locator('.top-right > *').evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
  for (const hgt of heights) expect(hgt).toBeCloseTo(32, 0);
});

test.describe('below 1440 the header buttons are icons with their names kept', () => {
  test.skip(({ viewport }) => viewport!.width >= 1440, 'icon-only applies below 1440');
  test('C-6: theme and console are icon buttons, still named for assistive tech', async ({ page }) => {
    await open(page, 'home');
    for (const sel of ['#theme', '#dock-btn', '#reindex-btn', '#doctor-btn']) {
      await expect.poll(() => page.locator(sel).evaluate((el) => el.getBoundingClientRect().width)).toBeLessThanOrEqual(34);
    }
    await expect(page.getByRole('button', { name: 'Switch colour theme' })).toBeVisible();
    await expect(page.getByRole('button', { name: /Console/ })).toBeVisible();
    await expect.poll(() => page.locator('#index-state').evaluate((el) => el.getBoundingClientRect().width)).toBeLessThanOrEqual(34);
  });
});
```

- [ ] **Step 2: Run it and watch it fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal && npx playwright test specs/header.spec.ts
```

Expected failures: at 1280 the search width poll (`Received: 79` on map, `123` on home, matching the audit); the placeholder test at 1280 and 1440; P-1 (`Expected: 32 Received: 31` or `29`); the icon-button test at 1280. Wider projects pass the width checks.

- [ ] **Step 3: CSS**

Line 85 gets a floor:

```css
.search { position: relative; max-width: 680px; min-width: 280px; width: 100%; flex: 1; }
```

Line 104 becomes two rules (one height for every control in the cluster):

```css
.top-right { display: flex; align-items: center; gap: 8px; white-space: nowrap; }
.top-right > * { height: 32px; box-sizing: border-box; display: inline-flex; align-items: center; }
```

After line 115 (`.quiet-btn:hover`), add:

```css
/* At a 13-inch width the search is what the bar is for. Below 1440 the
   buttons lose their words on screen and keep them for a screen reader (the
   text is still the accessible name; only its size is zero), and the index
   chip keeps its coloured dot. The chip's title still gives the revision. */
@media (max-width: 1439px) {
  #reindex-btn, #doctor-btn, #theme, #dock-btn { font-size: 0; width: 32px; padding: 0; justify-content: center; }
  #reindex-btn::before { content: "↻"; font: 600 16px var(--body); }
  #doctor-btn::before { content: "✚"; font: 600 13px var(--body); }
  #theme::before { content: "◐"; font: 600 15px var(--body); }
  #dock-btn::before { content: "$_"; font: 700 12px var(--mono); }
  .index-chip { font-size: 0; gap: 0; width: 32px; padding: 0; justify-content: center; }
  .top-crumb { max-width: 18ch; overflow: hidden; text-overflow: ellipsis; }
}
```

(The id selectors start with letters that are not all hex digits followed by a word boundary, so `TestEveryColourIsADefinedToken`'s `#[0-9a-fA-F]{3,8}\b` does not read them as colours.)

- [ ] **Step 4: Shorter placeholder (P-7)**

`index.html` line 37:

```html
           placeholder="Search a symbol, file, route or table">
```

The `aria-label` on line 36 still says that commands can be typed; the `⌘K` hint stays.

- [ ] **Step 5: Run and pass**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/header.spec.ts specs/dock.spec.ts
```

Expected: `ok`; Playwright all passed (`header.spec.ts` icon test reports `skipped` at 1440/1920/2560).

- [ ] **Step 6: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add internal/portal/assets/app.css internal/portal/assets/index.html tests/portal/specs/header.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: below 1440 the header buttons become icons, so search keeps 280px; one 32px control height"
```

---

## Task 4: P-2, map rail headings are not clipped

**Files:**
- Create: `tests/portal/specs/map-rail.spec.ts`
- Modify: `internal/portal/assets/app.css:137`

- [ ] **Step 1: Failing spec**

`tests/portal/specs/map-rail.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test('P-2: no visible side-rail heading is clipped on the map', async ({ page }) => {
  await open(page, 'map');
  await expect(page.locator('body.is-map')).toBeVisible();
  const clipped = await page.locator('.side-heading').evaluateAll((hs) =>
    hs.filter((h) => (h as HTMLElement).offsetParent !== null && h.scrollWidth > h.clientWidth + 1).map((h) => h.textContent));
  expect(clipped).toEqual([]);
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/map-rail.spec.ts` → `4 failed`, `Received: ["Architecture", "Surface Inventory", "Health & Quality", ...]`.

- [ ] **Step 3: CSS**

Line 137 becomes:

```css
body.is-map .side a .d, body.is-map .side-foot, body.is-map .side-heading { display: none; }
```

(The 64px icon rail has no room for a heading; each link's own short name `.n` stays.)

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal && npx playwright test specs/map-rail.spec.ts
cd ../.. && go test ./internal/portal/ -count=1
git add internal/portal/assets/app.css tests/portal/specs/map-rail.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the map's icon rail drops its section headings instead of clipping them"
```

Expected: `4 passed`; `ok`.

---

## Task 5: W-6 and P-6, use the width at 2560 and no orphan cards

**Files:**
- Create: `tests/portal/specs/width.spec.ts`
- Modify: `internal/portal/assets/app.css:138`, `:286`
- Modify: `internal/portal/assets/app.js:2241` (`render`)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/width.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test.describe('wide desktop', () => {
  test.skip(({ viewport }) => viewport!.width < 2560, 'measured at 2560x1440');

  for (const route of ['health', 'endpoints', 'tables']) {
    test(`W-6: data page ${route} uses at least 70% of the width beside the rail`, async ({ page }) => {
      await open(page, route);
      const ratio = await page.evaluate(() => {
        const main = document.querySelector('main')!.getBoundingClientRect().width;
        const side = document.querySelector('.side')!.getBoundingClientRect().width;
        return main / (innerWidth - side);
      });
      expect(ratio).toBeGreaterThanOrEqual(0.7);
    });
  }

  test('W-6: prose keeps its measure', async ({ page }) => {
    await open(page, 'health');
    const lede = await page.locator('.lede').first().evaluate((el) => el.getBoundingClientRect().width);
    expect(lede).toBeLessThanOrEqual(900);
  });
});

test('P-6: the "Ask it as a picture" cards fill every row they use', async ({ page }) => {
  await open(page, 'home');
  const cards = page.locator('.qgrid .qcard');
  await expect(cards).toHaveCount(6);
  const lefts = await cards.evaluateAll((cs) => cs.map((c) => Math.round(c.getBoundingClientRect().left)));
  const columns = new Set(lefts).size;
  expect(6 % columns, `${columns} columns leave orphans`).toBe(0);
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/width.spec.ts` → at 2560: the three W-6 tests fail (`Received: 0.58...`), P-6 fails (`4 columns leave orphans`). At 1280-1920 P-6 passes or fails depending on columns; the wide-only tests are skipped.

- [ ] **Step 3: CSS**

Line 138 becomes two rules:

```css
main { padding: 24px 32px 64px; min-width: 0; max-width: min(100%, 1800px); }
/* A page that is mostly prose keeps a reading width; data pages take the room. */
body.is-prose main { max-width: 1360px; }
```

Line 286 (`.qgrid`) becomes at most three columns, so six cards are 3+3 or 2+2+2:

```css
.qgrid { display: grid; grid-template-columns: repeat(auto-fit, minmax(max(280px, calc((100% - 24px) / 3)), 1fr)); gap: 12px; margin-top: 14px; }
```

(`.lede` keeps `max-width: 80ch`, `.sub` 74ch and `.page-title` 48ch, lines 143-148: the prose measure is per element, so data pages can widen without long lines.)

- [ ] **Step 4: JS: mark prose pages**

In `render()`, after line 2241 (`document.body.classList.toggle('is-map', head === 'map');`), add:

```js
  document.body.classList.toggle('is-prose', head === 'agents');
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/width.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.css internal/portal/assets/app.js tests/portal/specs/width.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: data pages widen to 1800px, prose keeps its measure, and the question cards never leave orphans"
```

Expected: `ok`; all Playwright tests passed or skipped.

---

## Task 6: W-7, one-height rows and a "Where" cell that keeps `:line`

**Files:**
- Create: `tests/portal/specs/where-cell.spec.ts`
- Modify: `internal/portal/assets/app.js:184-186` (add `whereCell` after `fileLink`), `:248` (`itemsTable`), `:1609` (endpoints row)
- Modify: `internal/portal/assets/app.css` (after line 211)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/where-cell.spec.ts`:

```ts
import { test, expect, open, SYM } from '../fixtures/portal';

test('W-7: callers rows are one height and the file:line is shown whole', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const rows = page.locator('#tabpanel table tbody tr');
  await expect(rows.first()).toBeVisible();
  const heights = await rows.evaluateAll((rs) => rs.map((r) => r.getBoundingClientRect().height));
  expect(heights.length).toBeGreaterThan(2);
  expect(Math.max(...heights) - Math.min(...heights)).toBeLessThanOrEqual(1);
  expect(Math.max(...heights)).toBeLessThanOrEqual(64);

  const files = page.locator('#tabpanel .where-cell .where-file');
  await expect(files.first()).toHaveText(/^[\w.-]+\.go:\d+$/);
  const cut = await files.evaluateAll((fs) => fs.filter((f) => f.scrollWidth > f.clientWidth + 1).length);
  expect(cut, 'file:line cells cut by an ellipsis').toBe(0);
  await expect(page.locator('#tabpanel .where-cell').first()).toHaveAttribute('title', /\/[\w.-]+\.go:\d+$/);
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/where-cell.spec.ts` → `4 failed`: `locator('#tabpanel .where-cell .where-file')` not found.

- [ ] **Step 3: JS**

After `fileLink` (line 186) add:

```js
/* A place in a table: the file and line on one line that is never cut, the
   folder under it, muted, cut from the left when it is long, so the end of
   the path (the part that tells files apart) stays. The whole place is the
   title. fileLink stays for prose, where the path may wrap. */
function whereCell(path, line) {
  const p = String(path);
  const slash = p.lastIndexOf('/');
  const file = slash >= 0 ? p.slice(slash + 1) : p;
  const dir = slash >= 0 ? p.slice(0, slash + 1) : './';
  const place = line ? `${p}:${line}` : p;
  return h('a', { class: 'where where-cell', href: fileHref(p), title: place },
    h('span', { class: 'where-file', text: line ? `${file}:${line}` : file }),
    // The trailing mark keeps the final '/' at the end in a right-to-left box.
    h('span', { class: 'where-dir', text: `${dir}‎` }));
}
```

In `itemsTable`, line 248 becomes:

```js
      h('td', null, lineOnly ? h('span', { class: 'where', text: i.line || '' }) : (i.path ? whereCell(i.path, i.line) : '')),
```

In `endpointsView`, the "Source File & Line" cell (line 1609) becomes:

```js
              h('td', null, whereCell(r.declPath, r.declLine)),
```

(`fileLink` and its `href: fileHref(path) }, breakablePath(` text stay, so `TestTablesBreakNamesAndPathsAtTheirSeparators` still holds.)

- [ ] **Step 4: CSS**

After line 211 (`a.where:hover`), add:

```css
/* The place in a table (whereCell in app.js): file:line on its own line and
   never cut; the folder below it, cut from the left (direction: rtl) so its
   end stays visible. Two short lines fit the 52px row of a locked table. */
.table-wrap td a.where-cell { display: grid; max-width: 100%; line-height: 1.3; text-decoration: none; }
.table-wrap td a.where-cell > span { display: block; max-width: 100%; }
.where-cell .where-file { color: var(--ink-2); overflow: visible; text-overflow: clip; }
.where-cell .where-dir { font-size: 11.5px; color: var(--ink-3); direction: rtl; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.where-cell:hover .where-file { color: var(--accent); text-decoration: underline; }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/where-cell.spec.ts specs/smoke.spec.ts specs/width.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/where-cell.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: table places show file:line whole with the folder muted beneath, so rows keep one height"
```

---

## Task 7: C-3, Endpoints and Tables say how much they show, page on, and filter

**Files:**
- Create: `tests/portal/specs/inventory-paging.spec.ts`
- Modify: `internal/portal/assets/app.js:1583-1660` (`endpointsView`, `tablesInventoryView`; new `pagedInventory` before them)
- Modify: `internal/portal/assets/app.css` (after line 162)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/inventory-paging.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

const total = (s: string | null) => Number(/of ([\d,]+)/.exec(s ?? '')![1].replace(/,/g, ''));

test('C-3: Endpoints says "Showing 50 of N", loads 200 more, and filters', async ({ page }) => {
  await open(page, 'endpoints');
  const count = page.locator('.page-count');
  const rows = page.locator('#view table tbody tr');
  await expect(count).toHaveText(/^Showing 50 of [\d,]+ routes$/);
  expect(total(await count.textContent())).toBeGreaterThanOrEqual(260);
  await expect(rows).toHaveCount(50);

  await page.getByRole('button', { name: 'Load 200 more' }).click();
  await expect(rows).toHaveCount(250);
  await expect(count).toHaveText(/^Showing 250 of [\d,]+ routes$/);

  await page.getByRole('searchbox', { name: 'Filter routes by path or handler' }).fill('/bulk/r00');
  await expect(count).toHaveText('Showing 9 of 9 routes');
  await expect(rows).toHaveCount(9);
  await expect(page.getByRole('button', { name: 'Load 200 more' })).toBeHidden();

  await page.getByRole('searchbox', { name: 'Filter routes by path or handler' }).fill('');
  await page.getByRole('combobox', { name: 'Method' }).selectOption('POST');
  await expect(rows.first()).toBeVisible();
  const methods = await rows.locator('td:first-child').allTextContents();
  expect(methods.every((m) => m.trim() === 'POST')).toBe(true);
});

test('C-3: Tables says "Showing 50 of N", loads the rest, and filters', async ({ page }) => {
  await open(page, 'tables');
  const count = page.locator('.page-count');
  const rows = page.locator('#view table tbody tr');
  await expect(count).toHaveText(/^Showing 50 of [\d,]+ tables$/);
  const n = total(await count.textContent());
  expect(n).toBeGreaterThanOrEqual(60);
  await page.getByRole('button', { name: 'Load 200 more' }).click();
  await expect(rows).toHaveCount(n);
  await expect(page.getByRole('button', { name: 'Load 200 more' })).toBeHidden();
  await page.getByRole('searchbox', { name: 'Filter tables by name' }).fill('bulk_t00');
  await expect(count).toHaveText('Showing 9 of 9 tables');
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/inventory-paging.spec.ts --project=desktop-1440` → `2 failed`: `.page-count` not found (the views draw 50 rows and say nothing).

- [ ] **Step 3: JS: one paged inventory, used by both views**

Insert before `function endpointsView()` (line 1583):

```js
/* An inventory the tool pages: the first rows, a sentence that says how much
   of the whole they are, a filter the tool applies, and a button that asks
   for the next rows by offset. A page never shows part of a list as if it
   were all of it. */
const MORE_ROWS = 200;
function pagedInventory({ tool, noun, controls, filterArgs, head, row }) {
  const tbody = h('tbody');
  const count = h('p', { class: 'sub page-count', role: 'status', 'aria-live': 'polite' });
  const more = h('button', { class: 'btn quiet page-more', type: 'button', hidden: true }, `Load ${MORE_ROWS} more`);
  const table = h('div', { class: 'table-wrap' }, h('table', { class: 'locked-table' }, head, tbody));
  const box = h('div', null, loading(`Reading the ${noun}`));
  let shown = 0;
  let next = 0;
  let asking = 0;
  async function load(fresh) {
    const mine = ++asking;
    more.disabled = true;
    try {
      const a = await ask(tool, { ...filterArgs(), ...(fresh ? {} : { offset: next, limit: MORE_ROWS }) });
      if (mine !== asking) return; // a newer filter was asked for; its answer draws
      const items = a.items || [];
      if (fresh) { tbody.replaceChildren(); shown = 0; }
      if (fresh && !items.length) { box.replaceChildren(emptyState(a)); return; }
      tbody.append(...items.map(row));
      shown += items.length;
      const page = a.page || {};
      const total = typeof page.total === 'number' ? page.total : shown;
      next = page.next_offset || 0;
      count.textContent = `Showing ${shown.toLocaleString('en-US')} of ${total.toLocaleString('en-US')} ${noun}`;
      more.hidden = !next;
      more.disabled = false;
      if (fresh) box.replaceChildren(count, table, more);
    } catch (err) {
      if (mine === asking) box.replaceChildren(failure(`The ${noun}`, err));
    }
  }
  more.addEventListener('click', () => load(false));
  let wait = 0;
  const refilter = () => { clearTimeout(wait); wait = setTimeout(() => load(true), 250); };
  for (const c of controls) c.addEventListener(c.tagName === 'SELECT' ? 'change' : 'input', refilter);
  load(true);
  return [h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => { e.preventDefault(); load(true); } }, controls), box];
}
```

Replace `endpointsView` (lines 1583-1619) with:

```js
function endpointsView() {
  const method = h('select', { 'aria-label': 'Method', class: 'inv-method' },
    ['', 'GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => h('option', { value: m, text: m || 'Any method' })));
  const text = h('input', { type: 'search', class: 'mp-input', 'aria-label': 'Filter routes by path or handler', placeholder: 'Filter by path or handler, e.g. /payments' });
  return [
    h('h1', { class: 'page-title', text: 'HTTP Endpoints & API Surface' }),
    h('p', { class: 'lede', text: 'Every HTTP route the index found, with the function that answers it and where it is declared.' }),
    pagedInventory({
      tool: 'endpoints',
      noun: 'routes',
      controls: [method, text],
      filterArgs: () => ({ ...(method.value ? { method: method.value } : {}), ...(text.value.trim() ? { query: text.value.trim() } : {}) }),
      head: [
        h('colgroup', null, h('col', { class: 'col-10' }), h('col', { class: 'col-30' }), h('col', { class: 'col-25' }), h('col', { class: 'col-25' }), h('col', { class: 'col-10' })),
        h('thead', null, h('tr', null,
          h('th', { text: 'Method' }), h('th', { text: 'Route Path' }), h('th', { text: 'Handler Function' }),
          h('th', { text: 'Source File & Line' }), h('th', { text: 'Confidence' }))),
      ],
      row: (item) => {
        const r = endpointOf(item);
        return h('tr', { class: 'row-52' },
          h('td', null, h('span', { class: 'tag', text: r.method })),
          h('td', null, h('a', { class: 'name', href: routeHref(r.signature, r.declPath) }, breakableName(r.routePath))),
          h('td', null, r.handler && r.handler !== '—' ? symbolLink(r.handler) : h('span', { class: 'why', text: '—' })),
          h('td', null, whereCell(r.declPath, r.declLine)),
          h('td', null, tierMark(r.confidence)));
      },
    }),
  ];
}
```

Replace `tablesInventoryView` (lines 1621-1660) with:

```js
function tablesInventoryView() {
  const text = h('input', { type: 'search', class: 'mp-input', 'aria-label': 'Filter tables by name', placeholder: 'Filter by table name, e.g. payments' });
  return [
    h('h1', { class: 'page-title', text: 'Database Tables & Storage Surface' }),
    h('p', { class: 'lede', text: 'Relational tables, document collections, and storage stores accessed by repository queries and mutations.' }),
    pagedInventory({
      tool: 'tables',
      noun: 'tables',
      controls: [text],
      filterArgs: () => (text.value.trim() ? { query: text.value.trim() } : {}),
      head: [
        h('colgroup', null, h('col', { class: 'col-30' }), h('col', { class: 'col-15' }), h('col', { class: 'col-15' }), h('col', { class: 'col-25' }), h('col', { class: 'col-15' })),
        h('thead', null, h('tr', null,
          h('th', { text: 'Table Name' }), h('th', { class: 'num', text: 'Reading Statements' }), h('th', { class: 'num', text: 'Writing Statements' }),
          h('th', { text: 'Declaration' }), h('th', { text: 'Action' }))),
      ],
      row: (i) => {
        const m = /(\d+) read\(s\), (\d+) write\(s\); (.*)/.exec(i.why || '');
        return h('tr', { class: 'row-52' },
          h('td', null, h('a', { class: 'name', href: tableHref(i.name) }, breakableName(i.name))),
          h('td', { class: 'num', text: m ? m[1] : '—' }),
          h('td', { class: 'num', text: m ? m[2] : '—' }),
          h('td', null, h('span', { class: 'why', text: m ? (/^declared/.test(m[3]) ? 'in this repository' : 'used but not declared here: probably owned by another service') : (i.why || '') })),
          h('td', null, h('button', { type: 'button', class: 'top-action-btn', onclick: () => { location.hash = tableHref(i.name); }, text: 'Inspect' })));
      },
    }),
  ];
}
```

(`tool: 'endpoints'` and `tool: 'tables'` are matched by the `tool: '([a-z_]+)'` pattern in `TestThePageCallsOnlyToolsTheServerRegisters`. The unfiltered first page asks `ask('endpoints', {})`, the same question the symbol page asks at `app.js:579`, so the two share one answer.)

- [ ] **Step 4: CSS**

After line 162 (`.plain-row`), add:

```css
.inv-filter { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 18px; max-width: 720px; }
.inv-filter .mp-input { margin-top: 0; flex: 1; min-width: 240px; }
.inv-method { font: inherit; height: 34px; padding: 0 8px; border: 1.5px solid var(--line-strong); border-radius: 7px; background: var(--ground); color: var(--ink); }
.page-count { margin-top: 14px; }
.page-more { margin-top: 14px; }
.page-more[hidden] { display: none; }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/inventory-paging.spec.ts specs/where-cell.spec.ts specs/width.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/inventory-paging.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: Endpoints and Tables say how many of how many they show, load more by offset, and filter"
```

Expected: `ok`; all passed.

---

## Task 8: W-9 (client), ask each per-revision question once

**Files:**
- Create: `tests/portal/specs/requests.spec.ts`
- Modify: `internal/portal/assets/app.js:76-87` (`ask`), `:380` (`liveSection`), `:419` (`statusRow`), `:1421` (`coverageSection`), `:2365-2381` (`refreshIndexState`)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/requests.spec.ts`:

```ts
import { test, expect, open, toolCalls } from '../fixtures/portal';

test.describe('one question per index revision', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'request counting does not depend on width');

  test('W-9: Home asks overview and coverage once, and a return visit asks neither again', async ({ page }) => {
    const calls = toolCalls(page);
    await open(page, 'home');
    await expect(page.getByText(/definitions and [\d,]+ relationships are indexed/)).toBeVisible();
    await expect(page.getByText(/% of the references the index could connect are connected/)).toBeVisible();
    expect(calls.get('overview')).toBe(1);
    expect(calls.get('coverage')).toBe(1);

    await page.locator('.side a[data-section="health"]').click();
    await expect(page.getByRole('heading', { name: 'How complete the index is' })).toBeVisible();
    await expect(page.locator('#view .busy')).toHaveCount(0);
    await page.locator('a.brand').click();
    await expect(page.getByText(/definitions and [\d,]+ relationships are indexed/)).toBeVisible();
    expect(calls.get('overview')).toBe(1);
    expect(calls.get('coverage')).toBe(1);
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/requests.spec.ts` → `1 failed`, `Expected: 1 Received: 2` for `overview` (render's status row and `refreshIndexState` at start-up) — and `coverage` is also 2 (`statusRow` calls it and line 443 asks it again).

- [ ] **Step 3: JS: a per-revision memo under `ask`**

Replace lines 76-87 with:

```js
/* ask is call, remembered for as long as the reader stays on one page. A tab
   change redraws the page, and a page that follows a route to forty tables
   must not ask forty questions again to show the next tab. render() empties
   this when the reader moves to another page, so nothing outlives its page.

   Some answers change only when the index is rebuilt: what is indexed, how
   complete it is, the inventories, the rankings. Those are kept for the
   index revision (kept, below) and shared by every page, so Home and Health
   ask coverage once between them, and two parts of one page asking at once
   share the request in flight. refreshIndexState empties kept when the
   revision changes. A failure, or an answer that failed, is never kept. */
const asked = new Map();
const PER_REVISION = new Set(['overview', 'coverage', 'blindspots', 'hotspots', 'deadcode', 'endpoints', 'tables']);
const kept = new Map();
const keptKey = (tool, args) => `${tool} ${JSON.stringify(args)}`;
function keep(tool, args = {}) {
  const key = keptKey(tool, args);
  if (!kept.has(key)) {
    kept.set(key, call(tool, args).then(
      (a) => { if (a.failed) kept.delete(key); return a; },
      (err) => { kept.delete(key); throw err; }));
  }
  return kept.get(key);
}
function ask(tool, args = {}) {
  if (PER_REVISION.has(tool)) return keep(tool, args);
  const key = `${tool} ${JSON.stringify(args)}`;
  if (!asked.has(key)) {
    asked.set(key, call(tool, args).catch((err) => { asked.delete(key); throw err; }));
  }
  return asked.get(key);
}
```

`liveSection` line 380: `call(tool, args)` → `ask(tool, args)`.
`statusRow` line 419: `call(tool).then((a) => {` → `ask(tool).then((a) => {`.
`coverageSection` line 1421: `call('coverage').then((a) => {` → `ask('coverage').then((a) => {`.

Replace the body of `refreshIndexState` (lines 2365-2381) with:

```js
function refreshIndexState() {
  // Resolves with what the index said, so the console can report it; never
  // fills in a revision or status the index did not give. The first reading
  // shares the page's own overview question; later ones ask afresh, since
  // they are how a rebuilt index is noticed.
  const asking = indexState.rev == null ? keep('overview') : call('overview');
  return asking.then((a) => {
    const chip = $('#index-state');
    if (a.failed) throw new Error(a.text || 'overview could not answer');
    const p = a.provenance || {};
    const sha = String(p.built_at_sha || '').slice(0, 7);
    const status = p.head_matches_build === false ? 'HEAD moved' : (a.index_status || 'status unknown');
    chip.textContent = `rev ${a.index_revision ?? '?'}${sha ? ' · ' + sha : ''} · ${status}`;
    chip.className = `index-chip${p.head_matches_build === false ? ' stale' : ''}`;
    chip.title = p.caveat || `Index revision ${a.index_revision ?? 'unknown'}; ${p.exact_share == null ? 'the share proven by a compiler is unknown' : `${Math.round(p.exact_share * 100)}% of bound references proven by a compiler`}.`;
    if (indexState.rev != null && indexState.rev !== a.index_revision) {
      kept.clear();
      toast('The index was rebuilt. Answers below may be from the previous revision; reload the page to refresh them.');
    }
    kept.set(keptKey('overview', {}), Promise.resolve(a));
    indexState.rev = a.index_revision;
    return { rev: a.index_revision, status, sha };
  }).catch((e) => { const chip = $('#index-state'); chip.textContent = 'index unreachable'; chip.className = 'index-chip down'; throw e; });
}
```

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/requests.spec.ts specs/smoke.spec.ts specs/inventory-paging.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/requests.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: answers that change only with the index are asked once per revision and shared in flight"
```

Expected: `ok`; all passed (`requests.spec.ts` skipped at three widths).

---

## Task 9: W-9 (server), the `hotspots` tool answers from the per-revision ranking cache

The cache exists (`internal/mcp/hotspotcache.go`: one ranking per `{repo, HEAD, index run}`, in-flight sharing, failures not kept) but only `context`'s advisories use it (`rankHotspots`, line 116). `findHotspots` (`internal/mcp/structure.go:921-998`) calls `hotspots.Rank` directly, so Health re-reads git log (3.2 s on pulse) on every visit. The hub keeps each project's runtime, and so its `*Server` and cache, open across requests (`uihub.NewRuntimes`, closed after 15 idle minutes), so a server-side cache serves the portal.

**Files:**
- Modify: `internal/mcp/hotspotcache.go:31-35` (key), `:22-23` (size), `:114-131` (`rankHotspots` → `rankHotspotsFor`)
- Modify: `internal/mcp/structure.go:943-958` (`findHotspots`), imports
- Test: `internal/mcp/hotspotcache_test.go` (append)

- [ ] **Step 1: Failing Go test**

Append to `internal/mcp/hotspotcache_test.go`:

```go
// countingHistory is a git log that answers at once and counts its calls.
type countingHistory struct {
	commits fixedHistory
	calls   atomic.Int32
}

func (c *countingHistory) Commits(ctx context.Context, limit int) ([]hotspots.Commit, error) {
	c.calls.Add(1)
	return c.commits.Commits(ctx, limit)
}

// The hotspots tool answers from the server's ranking cache: on one index
// revision and one HEAD, the same arguments read git log once. Other
// arguments are another ranking, and answering from a kept ranking does not
// change it.
func TestHotspotsToolReusesTheRankingForOneRevision(t *testing.T) {
	t.Setenv("PATH", "")
	hist := &countingHistory{commits: fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go"}},
	}}
	fs := newFullServer(t, seedScope, withHistory(hist))
	root := fs.srv.deps.Config.RepoRoot
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("a2dbf38767bd469088e94ee97a761b92deddefc8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(args map[string]any) Response {
		t.Helper()
		res := callTool(t, fs.sess, "hotspots", args)
		if res.IsError {
			t.Fatalf("hotspots failed:\n%s", resultText(res))
		}
		return structured(t, res.StructuredContent)
	}
	first := ask(map[string]any{})
	second := ask(map[string]any{})
	if n := hist.calls.Load(); n != 1 {
		t.Fatalf("git log ran %d times for two identical questions on one revision, want 1", n)
	}
	if len(first.Items) == 0 || len(first.Items) != len(second.Items) || len(first.Notes) != len(second.Notes) {
		t.Fatalf("the second answer differs from the first: %d/%d items, %d/%d notes",
			len(first.Items), len(second.Items), len(first.Notes), len(second.Notes))
	}
	ask(map[string]any{"commits": 2})
	if n := hist.calls.Load(); n != 2 {
		t.Fatalf("git log ran %d times after a different window was asked for, want 2", n)
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/mcp/ -run 'TestHotspotsToolReusesTheRankingForOneRevision' -count=1
```

Expected: `FAIL ... git log ran 2 times for two identical questions on one revision, want 1`.

- [ ] **Step 3: Key the cache by options too**

In `hotspotcache.go`, lines 22-23:

```go
	// hotspotCacheSize is how many rankings are kept: the advisories' one and
	// a few the hotspots tool was asked for, per HEAD and index run.
	hotspotCacheSize = 8
```

Lines 31-35, the key:

```go
type hotspotKey struct {
	repo  string
	head  string
	runID int64
	// opts is what was ranked: window, limit, path, tests. Every field is
	// comparable, so two questions share a ranking only when they asked the
	// same one.
	opts hotspots.Options
}
```

Replace `rankHotspots` (lines 114-131) with:

```go
// rankHotspots ranks the repository's change hotspots for the advisories,
// through the cache, keyed by the HEAD read from the repository's files.
func (s *Server) rankHotspots(ctx context.Context, runID int64, wait time.Duration) (*hotspots.Report, bool, error) {
	return s.rankHotspotsFor(ctx, runID, hotspots.Options{
		Limit: hotspotAdvisoryRank, CommitWindow: hotspotAdvisoryWindow,
	}, wait)
}

// rankHotspotsFor is one ranking through the cache: the same options on the
// same HEAD and index run are ranked once, and calls that arrive while it runs
// share it. A kept Report is shared by every caller and must not be modified.
func (s *Server) rankHotspotsFor(ctx context.Context, runID int64, opts hotspots.Options, wait time.Duration) (*hotspots.Report, bool, error) {
	key := hotspotKey{repo: s.deps.Config.RepoRoot, runID: runID, opts: opts}
	if key.repo != "" {
		head, err := acquiregit.ResolveHeadSHA(ctx, key.repo)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}
		if err == nil {
			key.head = head
		}
	}
	return s.hotspots.rank(ctx, key, wait, func(ctx context.Context) (*hotspots.Report, error) {
		return hotspots.Rank(ctx, s.deps.History, s.deps.Registry, runID, opts)
	})
}
```

In `structure.go`, add `"slices"` to the standard-library imports (after `"path"`), and replace lines 943-958 (from `rep, err := hotspots.Rank(` through the `resp := &Response{ ... Notes: rep.Notes, }` literal) with:

```go
	// Through the server's ranking cache: the portal's Health page and an
	// agent asking twice on one revision read git log once.
	rep, _, err := s.rankHotspotsFor(ctx, runID, hotspots.Options{
		Limit:        limit,
		CommitWindow: args.Commits,
		PathPrefix:   strings.TrimSpace(args.Path),
		IncludeTests: args.IncludeTests,
	}, 0)
	if err != nil {
		return failFrom(err, "hotspot ranking: %v", err)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("%d file(s) ranked by change frequency x size, from the last %d commit(s) "+
			"touching %d indexed file(s)%s.", len(rep.Hotspots), rep.CommitsRead, rep.FilesChanged,
			mergesPhrase(rep.MergesSkipped)),
		// A copy: the notes below are appended, and the report is the cache's.
		Notes: slices.Clone(rep.Notes),
	}
```

(Wait 0 means "until it finishes or ctx is done", `hotspotcache.go:59-62`; a ranking cut short by its walk budget, `rep.Partial`, is returned and not kept, line 104.)

- [ ] **Step 4: Run the cache tests and the hotspots tests**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/mcp/ -run 'Hotspot' -count=1 -race
go vet ./internal/mcp/
```

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/mcp`. `TestHotspotCacheBoundsAndForgetsFailures` uses `hotspotCacheSize`, so it follows the new size.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/hotspotcache.go internal/mcp/structure.go internal/mcp/hotspotcache_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "mcp: the hotspots tool answers from the per-revision ranking cache, so git log is read once per question"
```

---

## Task 10: W-11, four confidence levels on symbol tabs; call sites vs callers

**Files:**
- Create: `tests/portal/specs/symbol-confidence.spec.ts`
- Modify: `internal/portal/assets/app.js:624` (verdict), `:640-653` (counts), `:676-680` (filter)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/symbol-confidence.spec.ts`:

```ts
import { test, expect, open, SYM } from '../fixtures/portal';

test('W-11: the callers tab offers the map\'s four levels', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const group = page.getByRole('group', { name: 'Which relationships to show' });
  for (const name of ['Proven only', '≥ very likely', '≥ uncertain', 'All']) {
    await expect(group.getByRole('button', { name, exact: true })).toBeVisible();
  }
  await expect(group.getByRole('button', { name: 'All', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await group.getByRole('button', { name: '≥ uncertain', exact: true }).click();
  await expect(page).toHaveURL(/floor=medium/);
  await expect(page.getByRole('group', { name: 'Which relationships to show' }).getByRole('button', { name: '≥ uncertain', exact: true }))
    .toHaveAttribute('aria-pressed', 'true');
});

test('W-11: the callers tab says call sites and callers apart', async ({ page }) => {
  await open(page, `s/${SYM}`);
  await expect(page.locator('#count-callers')).toHaveText(/^\d+ call sites? · \d+ callers?$/);
  await expect(page.locator('.verdict')).toContainText('Used directly by');
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/symbol-confidence.spec.ts --project=desktop-1440` → `2 failed`: no `Proven only` button (only `Everything` / `Very likely or better`); `#count-callers` is `8`.

- [ ] **Step 3: JS**

Line 624-625 (verdict) becomes:

```js
    const parts = ['Used directly by ', h('b', { text: `${atLeast}${direct} symbol${direct === '1' ? '' : 's'}` }),
      '. A change can reach ', h('b', { text: `${atLeast}${Number(direct) + Number(indirect)} symbols` })];
```

In the count loop (lines 649-651), insert a callers branch before the generic `page.total` branch:

```js
      if (a.outcome === 'ambiguous_name' || a.outcome === 'kind_not_indexed') slot.textContent = '?';
      else if (t.id === 'callers' && a.page && typeof a.page.total === 'number') {
        // A row is a call site; a caller can call from several. Callers are
        // counted only when every call site is in hand, so a count from part
        // of them never reads as the whole.
        const total = a.page.total;
        const items = a.items || [];
        const sites = `${total} call site${total === 1 ? '' : 's'}`;
        // Prefer the server's count (plan 1 Task 9 adds `caller_counts`
        // {callers, call_sites}); fall back to counting a complete page.
        const cc = a.caller_counts;
        const callers = cc && typeof cc.callers === 'number' ? cc.callers
          : items.length >= total && !a.truncated ? new Set(items.map((i) => `${i.name}\u0000${i.path}`)).size : 0;
        slot.textContent = callers ? `${sites} · ${callers} caller${callers === 1 ? '' : 's'}` : sites;
      }
      else if (a.page && typeof a.page.total === 'number') slot.textContent = String(a.page.total);
```

Replace lines 676-680 (`args.min_confidence` and the two-button `filter`) with:

```js
  // The same four levels as the map's control (map.js drawBar): proven only,
  // at least very likely, at least uncertain, everything. 'low' is everything.
  const level = floor === 'low' ? '' : floor;
  if (spec.floor && level) args.min_confidence = level;

  const FLOORS = [['exact', 'Proven only'], ['high', `≥ ${TIERS.high.label}`], ['medium', `≥ ${TIERS.medium.label}`], ['', 'All']];
  const filter = spec.floor && h('div', { class: 'seg', role: 'group', 'aria-label': 'Which relationships to show' },
    FLOORS.map(([value, label]) => h('button', {
      type: 'button', title: TIERS[value || 'low'].use, 'aria-pressed': String(level === value), onclick: () => go({ floor: value }),
    }, label)));
```

Line 685 `(floor ? call(spec.tool, args) : cache.get(spec.id))` becomes `(level ? call(spec.tool, args) : cache.get(spec.id))`.

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/symbol-confidence.spec.ts specs/smoke.spec.ts specs/where-cell.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/symbol-confidence.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: symbol tabs offer the map's four confidence levels and count call sites and callers apart"
```

Expected: `ok` (`TestTheReachSentenceReadsEveryShapeTheToolWrites` reads `REACH_SENTENCE`, unchanged); all passed.

---

## Task 11: W-12, failures offer Retry and suggest re-indexing only when that is the fix

**Files:**
- Create: `tests/portal/specs/errors.spec.ts`
- Modify: `internal/portal/assets/app.js:57-74` (`call`), `:308-314` (`failure`), `:424` (`statusRow` catch)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/errors.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test.describe('error states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'copy and controls do not depend on width');

  test('W-12: a 500 offers Retry, does not tell the reader to re-index, and Retry recovers', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'health');
    await expect(page.getByText(/could not be loaded/).first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Retry' }).first()).toBeVisible();
    await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);

    await page.unroute('**/api/v1/tools/**');
    await page.getByRole('button', { name: 'Retry' }).first().click();
    await expect(page.locator('.state.bad')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Hotspots' })).toBeVisible();
  });

  test('W-12: a no_index refusal names the command that fixes it', async ({ page }) => {
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({ error: 'payments-platform has no index', code: 'no_index', fix: 'graphlume index', project: 'payments-platform' }),
    }));
    await open(page, 'health');
    await expect(page.locator('.state.bad .cmd code').first()).toHaveText('graphlume index');
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/errors.spec.ts` → `2 failed`: no `Retry` button; `run graphlume index` count is 4 (one per section); no `.cmd code` in the failure.

- [ ] **Step 3: JS: errors carry the server's code; failure offers Retry**

`call` (lines 57-74) becomes (the `signal` option is used by Task 13):

```js
async function call(tool, args = {}, { signal } = {}) {
  const res = await fetch(`${API}/tools/${tool}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(args),
    signal,
  });
  if (!res.ok) {
    let body = null;
    try { body = await res.json(); } catch { /* keep the status */ }
    if (body && body.detached) throw new DetachedError(body);
    // The tool endpoint nests its message; the hub's own errors do not.
    const message = (body && (body.error && body.error.message || (typeof body.error === 'string' && body.error)))
      || `The server answered ${res.status}.`;
    const err = new Error(message);
    err.status = res.status;
    // The hub names its refusals at the top level ({code, fix}: schema_outdated,
    // no_index); the tool endpoint inside error ({error: {code}}).
    err.code = (body && (body.code || (body.error && body.error.code))) || '';
    err.fix = (body && body.fix) || '';
    if (err.code === 'schema_outdated') upgradeBanner(err);
    throw err;
  }
  const body = await res.json();
  return { tool, args, text: body.text, failed: body.is_error, ...(body.result || {}) };
}
```

`failure` (lines 308-314) becomes:

```js
/* A part of a page that could not be read: what failed, the server's words,
   and a Retry that draws the page again (failed answers are never kept, so it
   asks again). A command is suggested only when the server named the cause it
   fixes; a 500 is not a missing index. */
function failure(what, err, retry = () => render()) {
  if (err instanceof DetachedError) return detachedCard(err.project);
  if (err.code === 'schema_outdated') {
    return h('div', { class: 'state' }, h('p', { text: `${what} waits for the index to be upgraded: see the note at the top of the page.` }));
  }
  return h('div', { class: 'state bad' },
    h('h2', { text: `${what} could not be loaded` }),
    h('p', { text: err.message }),
    err.code === 'no_index' && [h('p', { text: 'This project has no index yet. Run this in the project, then press Retry:' }), copyable(err.fix || 'graphlume index')],
    h('div', { class: 'actions' }, h('button', { class: 'btn quiet', type: 'button', onclick: retry }, 'Retry')));
}
```

`statusRow`'s catch (line 424) becomes:

```js
    }).catch(() => {
      li.className = 'plain-row';
      li.replaceChildren(`${waiting}: could not be read. `, h('button', { class: 'linklike', type: 'button', onclick: () => render() }, 'Retry'));
    });
```

Add a stub so this task's code runs before Task 12 fills it in, directly after `failure`:

```js
function upgradeBanner() { /* Task 12 */ }
```

> Note for the executor: the stub is replaced in Task 12, Step 3, within this plan; it is never committed alone past Task 12.

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/errors.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/errors.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: a failed section offers Retry and names a command only when the server said what fixes it"
```

---

## Task 12: C-5 (UI), one upgrade banner for `schema_outdated`

**Files:**
- Modify: `tests/portal/specs/errors.spec.ts` (append)
- Modify: `internal/portal/assets/index.html:49` (banner slot)
- Modify: `internal/portal/assets/app.js` (`upgradeBanner`)
- Modify: `internal/portal/assets/app.css` (after line 115)

- [ ] **Step 1: Failing spec**

Append inside the `test.describe('error states', ...)` block of `errors.spec.ts`:

```ts
  test('C-5: an outdated index shows one banner naming graphlume migrate, and no page errors', async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.route('**/api/v1/tools/**', (r) => r.fulfill({
      status: 409, contentType: 'application/json',
      body: JSON.stringify({
        error: 'payments-platform: index schema is v5 but this build of graphlume expects v6',
        code: 'schema_outdated', fix: 'graphlume migrate', project: 'payments-platform', schema: { have: 5, want: 6 },
      }),
    }));
    await open(page, 'home');
    const banner = page.getByRole('alert');
    await expect(banner).toHaveCount(1);
    await expect(banner).toContainText('graphlume migrate');
    await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);
    await page.locator('.side a[data-section="health"]').click();
    await expect(page.getByRole('alert')).toHaveCount(1);
    expect(errors).toEqual([]);
  });
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/errors.spec.ts -g C-5` → `1 failed`: `getByRole('alert')` count 0.

- [ ] **Step 3: Markup, script, style**

`index.html`: after line 49 (`</header>`), insert:

```html
<div class="banner" id="banner" role="alert" hidden></div>
```

`app.js`: replace the Task 11 stub with:

```js
/* An index built by an older GraphLume cannot be read until it is upgraded,
   which takes a second (graphlume migrate), not a re-index. Every request
   fails the same way, so the page says it once, at the top, and each section
   points at it. The hub's 409 names the command in `fix` (contract: audit
   plan 4). */
function upgradeBanner(err) {
  const b = $('#banner');
  if (!b || !b.hidden) return;
  b.replaceChildren(
    h('p', null, h('strong', { text: 'This index was built by an older GraphLume. ' }),
      'Upgrade it in place (it takes about a second, nothing is re-indexed), then reload this page:'),
    copyable(err.fix || 'graphlume migrate'));
  b.hidden = false;
}
```

`app.css`, after line 115:

```css
.banner { margin: 0; padding: 12px 24px; background: var(--caution-soft); border-bottom: 1px solid var(--caution); color: var(--ink); }
.banner[hidden] { display: none; }
.banner p { max-width: 90ch; }
.banner .cmd { max-width: 60ch; }
```

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/errors.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/index.html internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/errors.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: an index that needs graphlume migrate gets one banner instead of an error in every section"
```

Expected: `ok` (`TestThemesMeetContrast` covers `--ink` on `--caution-soft` only if listed; the banner text is `--ink`, the strongest ink, on a soft ground both themes define); all passed.

---

## Task 13: W-13, a console with Copy, Clear, Cancel, a timer, links and quiet metadata

**Files:**
- Create: `tests/portal/specs/console.spec.ts`
- Modify: `internal/portal/assets/index.html:100-102` (dock controls)
- Modify: `internal/portal/assets/app.js:2414-2575` (`runTerminalCmd`), `:2596-2605` (dock handlers)
- Modify: `internal/portal/assets/app.css` (after line 606)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/console.spec.ts`:

```ts
import { test, expect, open, SYM } from '../fixtures/portal';
import type { Page } from '@playwright/test';

async function run(page: Page, cmd: string) {
  const input = page.locator('#terminal-input');
  await input.fill(cmd);
  await input.press('Enter');
}

test.describe('console', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'console behaviour does not depend on width');
  test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

  test.beforeEach(async ({ page }) => {
    await open(page, 'home');
    await page.locator('#dock-btn').click();
    await expect(page.locator('#terminal-input')).toBeVisible();
  });

  test('W-13: Copy puts the output on the clipboard; Clear empties it', async ({ page }) => {
    await run(page, 'help');
    await expect(page.locator('#terminal-body')).toContainText('Available commands');
    // By id: a page can also carry "Copy" buttons beside its commands.
    await expect(page.locator('#dock-copy-btn')).toHaveAccessibleName('Copy');
    await page.locator('#dock-copy-btn').click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain('Available commands');
    await page.locator('#dock-clear-btn').click();
    await expect(page.locator('#terminal-body .term-line')).toHaveCount(0);
  });

  test('W-13: a running command shows a live timer and Esc cancels it', async ({ page }) => {
    await page.route('**/api/v1/tools/context', () => { /* never answered: it runs until cancelled */ });
    await run(page, 'context change how a payment is captured');
    await expect(page.locator('#dock-status-text')).toHaveText(/Running: .* \d+\.\ds/);
    await page.keyboard.press('Escape');
    await expect(page.locator('#terminal-body .term-none').last()).toContainText('Cancelled');
  });

  test('W-13: file:line in an answer is a link to the file page', async ({ page }) => {
    await run(page, `callers ${SYM}`);
    const link = page.locator('#terminal-body a.term-link').first();
    await expect(link).toHaveText(/\/[\w.-]+\.go:\d+$/);
    await link.click();
    await expect(page).toHaveURL(/#\/f\/services\/checkout-api\/internal\/api\//);
  });

  test('W-13: SYSTEM METADATA is folded under its first line', async ({ page }) => {
    await run(page, 'overview');
    await expect(page.locator('#terminal-body details.term-meta')).toHaveCount(1);
    await expect(page.locator('#terminal-body details.term-meta')).not.toHaveAttribute('open', '');
    await expect(page.locator('#terminal-body')).not.toContainText('=== SYSTEM METADATA ===');
  });

  test('W-13: a name that is not indexed is "Not found", not a green tick', async ({ page }) => {
    await run(page, 'symbol ZzzNoSuchSymbolQq');
    await expect(page.locator('#terminal-body .term-none').last()).toContainText('Not found');
    await expect(page.locator('#terminal-body .term-good')).toHaveCount(0);
  });

  test('UI-POL-11: an unknown verb gets a hint, not a raw tool error', async ({ page }) => {
    await run(page, 'bogusverb foo');
    await expect(page.locator('#terminal-body .term-err').last()).toContainText("Unknown command 'bogusverb'. Type help");
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/console.spec.ts` → `6 failed` (no Copy/Clear buttons; status has no seconds and Esc does nothing; no `a.term-link`; no `details.term-meta`; `✓ Command completed` for the missing symbol; the unknown verb prints the tool endpoint's `unknown_tool` message).

- [ ] **Step 3: Markup**

`index.html` lines 100-102 become:

```html
    <div class="dock-controls">
      <button class="dock-action-btn" type="button" id="dock-copy-btn" title="Copy the console's output">Copy</button>
      <button class="dock-action-btn" type="button" id="dock-clear-btn" title="Clear the console">Clear</button>
      <button class="dock-action-btn" type="button" id="dock-expand-btn">Expand</button>
    </div>
```

- [ ] **Step 4: Script**

Before `async function runTerminalCmd` (line 2414), add:

```js
/* The console's one running command: Esc, or a new command, stops it. */
let consoleRun = null;

/* A path with a folder and a line, "services/api/json.go:19", becomes a link
   to the file's page. Everything else stays text (h() never parses markup). */
const PATH_LINE = /((?:[\w@.-]+\/)+[\w@.-]+\.[A-Za-z0-9]{1,8}):(\d+)/g;
function linkified(text) {
  const s = String(text);
  const out = [];
  let at = 0;
  for (const m of s.matchAll(PATH_LINE)) {
    if (m.index > at) out.push(s.slice(at, m.index));
    out.push(h('a', { class: 'term-link', href: fileHref(m[1]), title: `Open ${m[1]}` }, m[0]));
    at = m.index + m[0].length;
  }
  if (at < s.length) out.push(s.slice(at));
  return out;
}

/* A tool's text answer in its sections ("=== SYSTEM METADATA ===" and the
   rest). The metadata's first line is the answer's summary and is shown; the
   remaining lines (revision, notes) fold under it. */
function consoleAnswer(text) {
  const sections = [];
  let cur = null;
  for (const line of String(text).split('\n')) {
    const m = /^=== (.+) ===$/.exec(line);
    if (m) { cur = { title: m[1], lines: [] }; sections.push(cur); continue; }
    if (!cur) { cur = { title: '', lines: [] }; sections.push(cur); }
    cur.lines.push(line);
  }
  return sections.flatMap((s) => {
    if (s.title === 'SYSTEM METADATA') {
      const [first, ...rest] = s.lines.filter((l) => l.trim());
      return [
        first && h('pre', { class: 'term-line term-pre' }, linkified(first)),
        rest.length && h('details', { class: 'term-meta' },
          h('summary', { text: `Index details (${rest.length} line${rest.length === 1 ? '' : 's'})` }),
          h('pre', { class: 'term-pre' }, linkified(rest.join('\n')))),
      ];
    }
    const body = s.lines.join('\n').trim();
    return [s.title && h('div', { class: 'term-line term-dim', text: s.title.toLowerCase() }),
      body && h('pre', { class: 'term-line term-pre' }, linkified(body))];
  }).filter(Boolean);
}

const LOOKUPS = new Set(['symbol', 'callers', 'callees', 'impact', 'explore']);
```

Inside `runTerminalCmd`, make these replacements:

1. `appendOutput` (lines 2442-2449) draws answers through `consoleAnswer`:

```js
  const appendOutput = (text, isErr = false) => {
    if (isErr) body.append(h('pre', { class: 'term-line term-err', text }));
    else body.append(...consoleAnswer(text));
    body.scrollTop = body.scrollHeight;
  };

  const appendNeutral = (msg) => {
    body.append(h('div', { class: 'term-line term-none', text: `○ ${msg}` }));
    body.scrollTop = body.scrollHeight;
    if (status) status.textContent = msg;
  };
```

2. Replace `const t0 = performance.now();` and the `try {` that follows (lines 2488-2489) with:

```js
  const t0 = performance.now();
  if (consoleRun) consoleRun.abort();
  const run = new AbortController();
  consoleRun = run;
  const tick = setInterval(() => {
    if (status) status.textContent = `Running: $ ${trimmed} · ${((performance.now() - t0) / 1000).toFixed(1)}s · Esc to cancel`;
  }, 100);
  try {
```

3. Replace from `const res = await call(toolName, toolArgs);` to the end of the function (lines 2554-2575) with:

```js
    const res = await call(toolName, toolArgs, { signal: run.signal });
    const elapsed = Math.round(performance.now() - t0);
    if (notFound(res) || (LOOKUPS.has(toolName) && !res.failed && !(res.items || []).length)) {
      if (res.text) appendOutput(res.text);
      appendNeutral(`Not found: ${rest} (${elapsed}ms)`);
    } else if (res.failed) {
      appendOutput(res.text || 'Error executing tool', true);
      appendError(`Command failed (${elapsed}ms)`);
    } else {
      appendOutput(res.text || JSON.stringify(res, null, 2));
      if (verb === 'doctor') {
        appendOutput('This is the state of the index. For the full check of the runtime, SQLite and the graph\'s invariants, run in a shell:\n  graphlume doctor --verify-index');
      }
      appendSuccess(`Command completed: ${clean} (${elapsed}ms)`);
    }
  } catch (err) {
    const elapsed = Math.round(performance.now() - t0);
    if (err.name === 'AbortError') appendNeutral(`Cancelled after ${elapsed}ms: ${trimmed}`);
    else if (err.code === 'unknown_tool') appendError(`Unknown command '${verb}'. Type help to see the commands.`);
    else {
      appendOutput(`Error: ${err.message}`, true);
      appendError(`Command failed (${elapsed}ms)`);
    }
  } finally {
    clearInterval(tick);
    if (consoleRun === run) consoleRun = null;
  }
}

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && consoleRun) { e.preventDefault(); consoleRun.abort(); }
});
```

(The early `return`s for `help`, `clear`, usage errors and `index` stay above `t0` or inside the `try`; a `return` inside `try` runs `finally`, so the timer always stops. The `refresh` branch is inside the `try` and returns through `finally` too.)

4. Dock handlers (lines 2596-2605): the header toggles only when the click was not on one of its buttons, and Copy/Clear are wired:

```js
const dockToggle = $('#dock-toggle');
if (dockToggle) dockToggle.addEventListener('click', (e) => {
  if (!e.target.closest('.dock-action-btn')) toggleDock();
});

const dockExpandBtn = $('#dock-expand-btn');
if (dockExpandBtn) dockExpandBtn.addEventListener('click', () => toggleDock());

const dockCopyBtn = $('#dock-copy-btn');
if (dockCopyBtn) dockCopyBtn.addEventListener('click', async () => {
  try { await navigator.clipboard.writeText($('#terminal-body').innerText); toast('Copied the console'); }
  catch { toast('Copy failed. Select the text instead.'); }
});

const dockClearBtn = $('#dock-clear-btn');
if (dockClearBtn) dockClearBtn.addEventListener('click', () => {
  $('#terminal-body').replaceChildren();
  const s = $('#dock-status-text'); if (s) s.textContent = 'Ready';
});
```

- [ ] **Step 5: Style**

After line 606 (`.term-err`), add:

```css
.term-none { color: var(--ink-2); }
.term-link { color: var(--accent); }
.term-meta { margin: 0 0 6px; }
.term-meta summary { cursor: pointer; color: var(--ink-3); }
.dock-controls { display: flex; gap: 6px; }
```

- [ ] **Step 6: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/console.spec.ts specs/dock.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/index.html internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/console.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the console copies, clears, cancels on Esc, times while running, links file:line and folds metadata"
```

Expected: `ok` (`.innerText` is not in the banned list; only `.innerHTML`/`.outerHTML` are); all passed.

---

## Task 14: P-8, a toast does not follow the reader to another page

**Files:**
- Create: `tests/portal/specs/toast.spec.ts`
- Modify: `internal/portal/assets/app.js:2210-2215` (`render`)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/toast.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test('P-8: a toast is dismissed when the route changes', async ({ page }) => {
  test.skip(page.viewportSize()!.width !== 1440, 'behaviour does not depend on width');
  await open(page, 'sql');
  await expect(page.locator('#sql-result-container table')).toBeVisible();
  await page.getByRole('button', { name: 'Execute SQL' }).click();
  await expect(page.locator('#toast')).toHaveClass(/\bon\b/);
  // Change route and read the toast in the same task as render(), before its own 1.6 s timer could hide it.
  const stillOn = await page.evaluate(() => new Promise<boolean>((resolve) => {
    addEventListener('hashchange', () => resolve(document.getElementById('toast')!.classList.contains('on')), { once: true });
    location.hash = '#/home';
  }));
  expect(stillOn).toBe(false);
});
```

(The `hashchange` listener added here runs after the app's own `render` listener, registered at start-up, so it observes the state `render()` left.)

- [ ] **Step 2: Run and fail**

`npx playwright test specs/toast.spec.ts` → `1 failed`, `Expected: false Received: true`.

- [ ] **Step 3: JS**

In `render()`, after line 2215 (`if (render.last !== \`${head}/${tail}\`) asked.clear();`), add:

```js
  // A toast belongs to the page that raised it.
  if (render.last !== `${head}/${tail}`) { clearTimeout(toast.timer); $('#toast').classList.remove('on'); }
```

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/toast.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/toast.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: a toast is dismissed when the reader moves to another page"
```

---

## Task 15: Whole-suite run, CI job, changelog

**Files:**
- Modify: `.github/workflows/ci.yml` (new job after `test-cli`, before `build`)
- Modify: `CHANGELOG.md` (`## [1.1.0]` → `### Fixed`, line 169)

- [ ] **Step 1: Full local run at all four sizes, and the Go packages touched**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go test ./internal/portal/ ./internal/uihub/ ./internal/restapi/ -count=1
go test ./internal/mcp/ -count=1
cd tests/portal && npm run typecheck && npx playwright test
```

Expected: three `ok` lines, one `ok` for mcp; `tsc` prints nothing; Playwright ends with `N passed, M skipped` and `0 failed`. Run the Playwright command a second time; it must pass again (no order or timing dependence).

- [ ] **Step 2: CI job (committed only; do not trigger CI)**

Add to `.github/workflows/ci.yml` after the `test-cli` job:

```yaml
  portal-e2e:
    name: portal end-to-end (graphlume ui)
    needs: lint
    runs-on: ubuntu-latest
    timeout-minutes: 20
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - uses: actions/setup-node@v6
        with: { node-version: "22", cache: npm, cache-dependency-path: tests/portal/package-lock.json }
      - name: install
        working-directory: tests/portal
        run: |
          npm ci
          npx playwright install --with-deps chromium
      - name: typecheck
        working-directory: tests/portal
        run: npm run typecheck
      - name: portal tests at 1280, 1440 and 1920
        working-directory: tests/portal
        env: { CI: "1" }
        run: npm run test:ci
```

Add `portal-e2e` to the `build` job's `needs`: `needs: [test, test-cli, portal-e2e]`.

- [ ] **Step 3: Changelog**

Under `## [1.1.0] - 2026-11-30` → `### Fixed` (line 169), add:

```markdown
- **Portal layout:** The console dock takes its own room, so the map's zoom, fit and overview controls and the side rail's footer are never under it. Below 1440px the header buttons become icons and the search keeps at least 280px. Data pages widen to 1800px on large screens; the home question cards never leave orphans; table places show `file:line` whole.
- **Portal lists:** HTTP Endpoints and Database Tables say "Showing 50 of N", load 200 more by offset, and filter by method, path or name, instead of silently showing the first 50.
- **Portal speed:** Answers that change only with the index (overview, coverage, inventories, rankings) are asked once per index revision and shared; the `hotspots` tool answers from the server's per-revision ranking cache.
- **Portal errors and console:** A failed section offers Retry and suggests a command only when the server named the cause; an index that needs `graphlume migrate` gets one banner. The console copies, clears, cancels with Esc, times a running command, links `file:line`, folds metadata, and says "Not found" instead of a green tick. Symbol tabs offer the map's four confidence levels and count call sites and callers apart.
```

- [ ] **Step 4: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add .github/workflows/ci.yml CHANGELOG.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ci: a portal end-to-end job for graphlume ui; changelog for the portal fixes"
git log -16 --format='%an <%ae> | %s' | grep -v 'Satyendra Singh <hi@satyendra.dev>' ; git log -16 --format=%B | grep -ci 'co-authored-by'
```

Expected: the first `grep -v` prints nothing (every commit has the right author) and the count prints `0`. Do not push.

---

## Self-review

**Spec coverage (each audit item → task):**

| Item | Task | Test |
|---|---|---|
| C-2 dock covers map controls; collapsed bar covers rail footer | 2 | `dock.spec.ts` (4 viewports) |
| C-3 Endpoints/Tables silently 50 | 7 | `inventory-paging.spec.ts` |
| C-5 UI banner for `schema_outdated` (backend in plan 4, contract above) | 11 (error codes), 12 (banner) | `errors.spec.ts` C-5 |
| C-6 search 79-123px at 1280; icon buttons; rev pill dot; min-width 280 | 3 | `header.spec.ts` |
| P-7 placeholder truncation | 3 | `header.spec.ts` P-7 |
| P-1 header 31 vs 32px | 3 | `header.spec.ts` P-1 |
| W-6 1360px cap at 2560; prose measure kept | 5 | `width.spec.ts` |
| P-6 orphan cards | 5 | `width.spec.ts` P-6 |
| W-7 uneven rows, `:line` cut | 6 | `where-cell.spec.ts` |
| W-9 client memo + in-flight dedupe; coverage twice; overview per page | 8 | `requests.spec.ts` |
| W-9 server cache of hotspots per revision | 9 | `TestHotspotsToolReusesTheRankingForOneRevision` |
| W-11 two vs four levels; call sites vs callers label | 10 | `symbol-confidence.spec.ts` |
| W-12 Retry; reindex hint only on `no_index`/`schema_outdated` | 11 | `errors.spec.ts` W-12 |
| W-13 Copy/Clear, AbortController + Esc, live timer, linkify, metadata `<details>`, neutral Not found | 13 | `console.spec.ts` |
| P-2 rail headings clipped | 4 | `map-rail.spec.ts` |
| P-8 toast across routes | 14 | `toast.spec.ts` |
| Test infrastructure: real suite for `graphlume ui`, draft migrated | 1 (+ mapping table) | `smoke.spec.ts` |

**Placeholder scan:** The only stub is `upgradeBanner` in Task 11, which Task 12 replaces with real code in the next task; it is called out explicitly. No "TBD", "add error handling" or "similar to Task N" steps; every code step shows the code.

**Type and name consistency:** `call(tool, args, { signal })` is introduced in Task 11 and used in Task 13. `keep`/`kept`/`keptKey` are defined in Task 8 and used only in `ask` and `refreshIndexState`. `whereCell` is defined in Task 6 and reused by Task 7's endpoints row. `failure(what, err, retry)` keeps its two-argument call sites working (retry defaults to `render`). `rankHotspotsFor(ctx, runID, opts, wait)` replaces the body of `rankHotspots`, which keeps its signature for `stable.go:176`. Spec helpers (`open`, `noHorizontalOverflow`, `coveredAtCentre`, `toolCalls`, `SYM`) are all exported from `fixtures/portal.ts` in Task 1.

**Risks the executor should watch:**
- Task 1 Step 7 confirms the fixture's routes, tables and callers text before any spec relies on them. Do not skip it.
- `TestEveryColourIsADefinedToken` is relaxed for exactly one token, `dock-h`. Any new `var(--x)` must be a colour token or be added there with a reason.
- Task 9's cache returns a shared `*hotspots.Report`; `findHotspots` clones `Notes` before appending. Do not append to any other slice of `rep`.
- The C-5 spec uses mocked responses. The real v5-index check is plan 4's; run it there after both plans land.
