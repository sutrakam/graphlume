# Audit plan 5: portal parity pages

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the portal (`graphlume ui`) a page or a control for every P1 and P2 row of the parity backlog in `docs/plans/2026-11-30-audit-remediation-index.md` ("Plan 5"): a task brief, the handoff capsule, Policy & CI with an architecture overlay on the map, an Estate page, Dependencies, the difference between runs, an Owners tab, a reading-order tour, "why?" links, a Config page that asks the `config` tool, and the three status-only facts (compiler proof, how the index is kept current, Claude Code registration). P3 rows are planned in an optional section at the end.

**Architecture:** The portal is a static SPA (`internal/portal/assets/{index.html,app.js,map.js,app.css}`) served per project by the hub (`internal/uihub`) at `/p/{id}/`. Every figure is `POST /p/{id}/api/v1/tools/{name}` (`internal/restapi`), answered by the project's full-profile MCP server (`internal/cli/ui_hub.go:147` `portalRuntime`). Almost every row is a frontend change over a tool that already answers. Three are not, and get small Go changes first, each test-first in Go:

- **`upkeep`** (new hidden command and report tool): compiler-proof progress (`.graphlume/enrich/state.json`), how the index is kept current (git hooks, `graphlume watch`), Claude Code registration (`doctor --claude`'s MCP and status-line checks) and the estate file's state. None of these had a tool; the parity matrix marks them ❌.
- **`rundiff`** (new report tool over `graphlume diff --json`): the MCP tool named `diff` is not a run diff. It compresses a unified diff (`internal/mcp/tools.go:1387` `minimizeDiff`). The run comparison is the CLI's `diff --from/--to` (`internal/cli/diff.go`), which no tool reached.
- **Estate errors stay local:** a broken `estate.yml` makes `openAgentServer` fail (`internal/cli/agentserver.go:118-121`), so the hub answers 502 for every page of that project. The portal runtime keeps serving and the Estate page explains the error.

The new pages reuse plan 3's machinery: `call` with `err.code`/`err.status`, `failure(what, err, retry)` with Retry, the `schema_outdated` banner, `pagedInventory` ("Showing N of M" with Load more), `whereCell`, and the `tests/portal` Playwright suite, its fixture and `open()`.

**Tech Stack:** Go 1.26 (`GOARCH=arm64` on this machine: the toolchain is amd64 under Rosetta), vanilla ES modules and CSS (no build step; CSP forbids inline script and style), Playwright `@playwright/test` 1.62.0 (Chromium), TypeScript.

**Ground rules for every task**

- Branch `dev`. Never push, tag or run CI on origin.
- Commit with `git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "<area>: <sentence>"`. No `Co-Authored-By` or AI attribution line.
- Go commands: `GOARCH=arm64 go test ...`. Any command that indexes or opens a hub runs under a throwaway `HOME` (the Playwright global setup already does this; for a manual check use `HOME=$(mktemp -d)` and keep `GOMODCACHE`, `GOCACHE` and `GOPATH` pointing at the real ones, or Go downloads its toolchain again).
- Every rule in `internal/portal/portal_test.go` holds: no inline style or script, no `.innerHTML`/`style:`/`.cssText`/`setAttribute('style'`, every `var(--x)` is a defined token, no literal colour below the dark blocks, both dark blocks define the same tokens, every animation stilled under `prefers-reduced-motion`, every `#/route` the page links to is routed, every tool the page calls is registered. Run `GOARCH=arm64 go test ./internal/portal/ -count=1` in every task that touches assets.
- Web-first assertions only (`await expect(locator)...`, `expect.poll`). No `page.waitForTimeout`.
- **Every page handles:** loading (`loading()`/`pending()`), empty (`nothing()` or the tool's own empty summary), error (plan 3's `failure()` with Retry; `no_index` names the command; `schema_outdated` shows the one banner), lists longer than a page ("Showing N of M" plus "Load 200 more", through `pagedInventory` for tools that page and `clientPaged` below for report tools that answer whole), widths 1280 to 2560 (no horizontal overflow), light and dark tokens.

---

## File structure

| Path | Status | Responsibility |
|---|---|---|
| `internal/cli/upkeep.go` | create | Hidden `upkeep` command: proof, keep-current, Claude Code, estate, processes as JSON |
| `internal/cli/upkeep_test.go` | create | Go tests for `upkeep` |
| `internal/cli/root.go` | modify | Register `newUpkeepCmd` |
| `internal/cli/groups.go` | modify | `upkeep` is ungrouped housekeeping |
| `internal/cli/reports.go` | modify | `upkeep` and `diff` may run as reports |
| `internal/cli/reports_test.go` | modify | Allow-list cases |
| `internal/cli/agentserver.go` | modify | `EstateOptional` option |
| `internal/cli/ui_hub.go` | modify | Portal runtime sets `EstateOptional` |
| `internal/cli/portal_estate_test.go` | create | A broken estate file does not take the project down |
| `internal/mcp/reports.go` | modify | `upkeep` and `rundiff` report tools |
| `internal/mcp/reports_test.go` | modify | Tool tests over `fakeReports` |
| `internal/mcp/tools.go` | modify | Descriptions for `upkeep`, `rundiff` |
| `internal/mcp/names.go` | modify | Valid names |
| `docs/reference/mcp-tools.md`, `docs/USER_GUIDE.md`, `README.md`, `docs/CLI.md`, `docs/reference/cli.md` | modify | Tool rows, sections and counts |
| `internal/portal/assets/app.js` | modify | Pages, helpers, routes, palette commands |
| `internal/portal/assets/map.js` | modify | Architecture overlay, "why?" on edges |
| `internal/portal/assets/index.html` | modify | Nav links, compiler-proof pill |
| `internal/portal/assets/app.css` | modify | A few layout rules, tokens only |
| `internal/portal/portal_test.go` | modify | Guard: map edge rows carry a "why?" link |
| `tests/portal/fixtures/global-setup.ts` | modify | Two more repositories and an estate |
| `tests/portal/fixtures/contract.ts` | create | Shared page-contract checks (Retry, banner, themes) |
| `tests/portal/specs/brief.spec.ts` | create | Brief this task |
| `tests/portal/specs/handoff.spec.ts` | create | Handoff capsule |
| `tests/portal/specs/fixture-estate.spec.ts` | create | The fixture's estate answers |
| `tests/portal/specs/policy.spec.ts` | create | Policy & CI |
| `tests/portal/specs/map-arch.spec.ts` | create | Architecture overlay on the map |
| `tests/portal/specs/estate.spec.ts` | create | Estate page |
| `tests/portal/specs/deps.spec.ts` | create | Dependencies |
| `tests/portal/specs/rundiff.spec.ts` | create | What changed between runs |
| `tests/portal/specs/owners.spec.ts` | create | Owners tab |
| `tests/portal/specs/tour.spec.ts` | create | Find your way around |
| `tests/portal/specs/why.spec.ts` | create | "why?" links |
| `tests/portal/specs/config.spec.ts` | create | Config page on the `config` tool |
| `tests/portal/specs/upkeep.spec.ts` | create | Status pill, keep-current, Claude Code |
| `CHANGELOG.md` | modify | `[1.1.0]` → `### Added` |

---

## Task 0: Baseline

**Files:** none.

- [ ] **Step 1: Plans 1 to 4 are in, and plan 3's suite passes**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git log --oneline -60 | grep -E "tests/portal: a Playwright suite|portal: Endpoints and Tables say|portal: a failed section offers Retry|portal: an index that needs graphlume migrate" | wc -l
GOARCH=arm64 go test ./internal/portal/ ./internal/uihub/ ./internal/restapi/ ./internal/mcp/ -count=1
cd tests/portal && npx playwright test --project=desktop-1440
```

Expected: `4` (plan 3 Tasks 1, 7, 11 and 12 are committed: this plan calls `pagedInventory`, `failure(what, err, retry)`, `upgradeBanner` and `whereCell`, and uses the suite); four `ok` lines; Playwright ends with `0 failed`. If plan 3 is not in, stop: this plan does not stand alone.

- [ ] **Step 2: Note what the fixture answers today** (for comparison in later tasks)

```bash
RUN=$(cat tests/portal/.out/LATEST); G=tests/portal/.out/bin/graphlume; P="$RUN/payments-platform"
HOME="$RUN/home" $G --project "$P" tool call policy | sed -n 2p
HOME="$RUN/home" $G --project "$P" tool call arch | sed -n 2p
HOME="$RUN/home" $G --project "$P" tool call deps | sed -n 2p
HOME="$RUN/home" $G --project "$P" tool call config limit=1 | sed -n 2p
```

Expected (checked on a copy of the fixture on 2026-11-30): `Policy FAILED: 3 error(s), 0 warning(s) from 2 rule type(s) checked...`; `3 violation(s) of the declared architecture across 3 component(s).`; `11 declared dependency(ies)...`; a config line ending `... declared and read.`

---

## Task 1: Fixture: two more repositories and an estate; shared page-contract checks

The Estate page needs an estate whose members link to each other, and plan 6 needs a second attached project for its repo-switch guard. Checked on 2026-11-30: an estate of `services/checkout-api` and `libs/payments-core`, each copied into its own repository and indexed alone, answers `estate action=links` with three `go_method_link` rows (for example `checkout-api:publish` → `payments-core:Writer.WriteMessages`), and `action=callers symbol=payments-core:Gateway.Charge` with `checkout-api:PaymentService.Capture`. An estate that lists `payments-platform` itself next to `payments-core` links nothing, because the module is then defined by both members.

**Files:**
- Modify: `tests/portal/fixtures/global-setup.ts` (plan 3 Task 1, inside `globalSetup`)
- Create: `tests/portal/fixtures/contract.ts`
- Create: `tests/portal/specs/fixture-estate.spec.ts`

- [ ] **Step 1: Failing spec**

`tests/portal/specs/fixture-estate.spec.ts`:

```ts
import { test, expect } from '../fixtures/portal';

test.describe('fixture', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'the fixture does not depend on width');

  test('the estate links checkout-api to payments-core, and both are registered', async ({ request }) => {
    const base = process.env.PORTAL_URL!;
    const res = await request.post(`${base}api/v1/tools/estate`, { data: { action: 'links' } });
    expect(res.status()).toBe(200);
    const body = await res.json();
    expect(body.is_error).toBe(false);
    expect(body.result.page.total).toBeGreaterThanOrEqual(3);
    const names = (body.result.items as { name: string }[]).map((i) => i.name);
    expect(names).toContain('checkout-api:publish');

    const hub = new URL(base).origin;
    const projects = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
    const paths = (projects.projects as { path: string }[]).map((p) => p.path);
    const members = JSON.parse(process.env.PORTAL_MEMBERS!);
    expect(paths).toEqual(expect.arrayContaining([members['checkout-api'], members['payments-core']]));
  });
});
```

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npx playwright test specs/fixture-estate.spec.ts
```

Expected: `1 failed`, `Expected: 200 Received: 404` (no estate is configured, so the `estate` tool is not registered: `unknown_tool`).

- [ ] **Step 3: Global setup builds the members and the estate**

In `tests/portal/fixtures/global-setup.ts`, directly after the line

```ts
  fs.writeFileSync(path.join(project, 'db', 'migrations', '900_bulk.sql'), bulkSQL(BULK_TABLES));
```

insert:

```ts
  // Audit plan 5: two more repositories, each indexed on its own, and an
  // estate in payments-platform that reads them together. checkout-api calls
  // into payments-core's Go module, so the Estate page has links to show.
  // Both are registered in this run's HOME, which gives the hub more than one
  // project (plan 6 switches between them).
  const workspace = path.join(REPO_ROOT, 'internal', 'studio', 'testdata', 'workspace');
  const members: Record<string, string> = {
    'checkout-api': path.join(runDir, 'checkout-api'),
    'payments-core': path.join(runDir, 'payments-core'),
  };
  const memberSources: Record<string, string> = {
    'checkout-api': path.join(workspace, 'services', 'checkout-api'),
    'payments-core': path.join(workspace, 'libs', 'payments-core'),
  };
  for (const [name, dir] of Object.entries(members)) {
    fs.cpSync(memberSources[name], dir, { recursive: true });
    run('git', ['init', '-q', '-b', 'main'], dir);
    run('git', ['add', '-A'], dir);
    run('git', ['-c', 'user.name=AR', '-c', 'user.email=ar@example.invalid', '-c', 'commit.gpgsign=false',
      'commit', '-q', '-m', `${name}: its own repository`], dir);
    run(bin, ['init', '--index', '--project', dir], dir);
  }
  fs.writeFileSync(path.join(project, 'estate.yml'), ['members:',
    ...Object.entries(members).map(([name, dir]) => `  - name: ${name}\n    index: ${path.join(dir, '.graphlume', 'index.db')}`),
    ''].join('\n'));
  fs.appendFileSync(path.join(project, '.graphlume.yml'), '\nestate: estate.yml\n');
  process.env.PORTAL_MEMBERS = JSON.stringify(members);
```

`run`, `bin`, `runDir` and `project` are the ones plan 3 Task 1 declares above this point; the existing `git add -A` and commit that follow commit `estate.yml` and the config line with the bulk files.

- [ ] **Step 4: Shared page-contract checks**

`tests/portal/fixtures/contract.ts`:

```ts
// The checks every parity page shares (audit plan 5). Each takes the route of
// the page and the tool whose failure the page must survive.
import { Page, expect } from '@playwright/test';
import { open, noHorizontalOverflow } from './portal';

/** A 500 from one tool: the section says what failed, offers Retry, suggests no command, and Retry recovers. */
export async function failsThenRetries(page: Page, route: string, tool: string, recovered: () => Promise<void>): Promise<void> {
  const glob = `**/api/v1/tools/${tool}`;
  await page.route(glob, (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
  await open(page, route);
  const bad = page.locator('.state.bad').first();
  await expect(bad).toContainText('could not be loaded');
  await expect(page.getByText(/run graphlume index/i)).toHaveCount(0);
  await page.unroute(glob);
  await bad.getByRole('button', { name: 'Retry' }).click();
  await recovered();
}

/** The hub's 409 schema_outdated (plan 4 Task 3): one banner naming graphlume migrate, and no page error. */
export async function showsTheUpgradeBanner(page: Page, route: string): Promise<void> {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.route('**/api/v1/tools/**', (r) => r.fulfill({
    status: 409, contentType: 'application/json',
    body: JSON.stringify({
      error: 'payments-platform: index schema is v6 but this build of graphlume expects v7',
      code: 'schema_outdated', fix: 'graphlume migrate', project: 'payments-platform', schema: { have: 6, want: 7 },
    }),
  }));
  await open(page, route);
  await expect(page.getByRole('alert')).toHaveCount(1);
  await expect(page.getByRole('alert')).toContainText('graphlume migrate');
  expect(errors).toEqual([]);
}

/** The hub's 409 no_index: the failed section names graphlume index. */
export async function namesTheIndexCommand(page: Page, route: string, tool: string): Promise<void> {
  await page.route(`**/api/v1/tools/${tool}`, (r) => r.fulfill({
    status: 409, contentType: 'application/json',
    body: JSON.stringify({ error: 'payments-platform has no index', code: 'no_index', fix: 'graphlume index', project: 'payments-platform' }),
  }));
  await open(page, route);
  await expect(page.locator('.state.bad .cmd code').first()).toHaveText('graphlume index');
}

const rgb = (hex: string) => {
  const n = parseInt(hex.replace('#', ''), 16);
  return `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`;
};

/** Light and dark: the page's ground is the theme's --ground, a section's sheet its --sheet, and nothing overflows. */
export async function readsInBothThemes(page: Page, route: string, ready: string): Promise<void> {
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await open(page, route);
    await expect(page.locator(ready).first()).toBeVisible();
    const seen = await page.evaluate(() => {
      const css = getComputedStyle(document.documentElement);
      const section = document.querySelector('#view .section');
      return {
        ground: css.getPropertyValue('--ground').trim(), sheet: css.getPropertyValue('--sheet').trim(),
        body: getComputedStyle(document.body).backgroundColor,
        section: section ? getComputedStyle(section).backgroundColor : '',
      };
    });
    expect(seen.body).toBe(rgb(seen.ground));
    if (seen.section) expect(seen.section).toBe(rgb(seen.sheet));
    await noHorizontalOverflow(page);
  }
  await page.emulateMedia({ colorScheme: 'light' });
}

/** Mocks one tool's answer, in the shape /api/v1/tools/{name} sends. */
export async function answer(page: Page, tool: string, result: unknown, text = ''): Promise<void> {
  await page.route(`**/api/v1/tools/${tool}`, (r) => r.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ tool, text, result, is_error: false }),
  }));
}
```

- [ ] **Step 5: Run and pass**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npm run typecheck
npx playwright test specs/fixture-estate.spec.ts specs/smoke.spec.ts
```

Expected: `tsc` prints nothing; `1 passed, 3 skipped` for the fixture spec and the smoke spec passes at four widths. If the estate answers 200 with `total: 0`, read `setup.log` in `.out/<run>/`: the members' `init --index` must have succeeded before the estate file was written.

- [ ] **Step 6: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add tests/portal/fixtures/global-setup.ts tests/portal/fixtures/contract.ts tests/portal/specs/fixture-estate.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/portal: an estate of two more indexed repositories, and the checks every page shares"
```

---

## Task 2: Go: the `upkeep` command and report tool

What keeps the index current and proven was readable only from three commands (`enrich status`, `hooks status`, `doctor --claude`), and the portal had no tool for any of them. `upkeep` reads the same files those commands read and prints one JSON object; the report tool of the same name runs it in-process, the way `deps` runs `graphlume deps`.

**Files:**
- Create: `internal/cli/upkeep.go`, `internal/cli/upkeep_test.go`
- Modify: `internal/cli/root.go` (the `root.AddCommand(` list), `internal/cli/groups.go` (`ungroupedCommands`), `internal/cli/reports.go` (`reportCommands`), `internal/cli/reports_test.go` (`TestOnlyReadOnlyCommandsMayRunAsReports`)
- Modify: `internal/mcp/reports.go` (`reportTools`, `registerReports`, new handler), `internal/mcp/tools.go` (`toolDescriptions`), `internal/mcp/names.go`, `internal/mcp/reports_test.go`
- Modify: `docs/reference/mcp-tools.md`

- [ ] **Step 1: Failing Go tests**

`internal/cli/upkeep_test.go`:

```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

func upkeepOf(t *testing.T, root string) upkeepReport {
	t.Helper()
	out, err := run(t, root, "upkeep")
	if err != nil {
		t.Fatalf("upkeep: %v\n%s", err, out)
	}
	var u upkeepReport
	if err := json.Unmarshal([]byte(out), &u); err != nil {
		t.Fatalf("upkeep printed no JSON: %v\n%s", err, out)
	}
	return u
}

// The portal's header, Index Health and Agents pages read one answer: how far
// compiler proof has got, what keeps the index current, whether Claude Code
// can call GraphLume, and whether an estate is configured.
func TestUpkeepReportsProofKeepCurrentClaudeAndEstate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	if err := enrich.Save(filepath.Join(root, IndexDir), enrich.State{
		Phase: enrich.PhaseDone, Finished: time.Now().Unix(),
		Steps: []enrich.Step{
			{Project: ".", Indexer: "scip-go", Status: "done"},
			{Project: "web", Indexer: "scip-typescript", Status: "failed", Code: "oom"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	u := upkeepOf(t, root)
	p := u.CompilerProof
	if !p.Present || p.Running || p.Phase != "done" || p.Done != 2 || p.Total != 2 || p.Failed != 1 {
		t.Errorf("compiler_proof = %+v; want present, done 2 of 2, 1 failed", p)
	}
	if !strings.Contains(p.Summary, "1 failed") {
		t.Errorf("summary %q does not name the failure", p.Summary)
	}
	if u.KeepCurrent.Mode != "none" || u.KeepCurrent.Watchers != 0 || u.KeepCurrent.Hooks["post_commit"] {
		t.Errorf("keep_current = %+v; a repository with no hooks and no watcher is kept current by nothing", u.KeepCurrent)
	}
	if u.ClaudeCode.MCP.Status != "warn" || !strings.Contains(u.ClaudeCode.MCP.Remedy, "graphlume install") {
		t.Errorf("claude_code.mcp = %+v; nothing registered it", u.ClaudeCode.MCP)
	}
	if u.Estate.Configured {
		t.Errorf("estate = %+v; none is configured", u.Estate)
	}
	if u.Processes == nil {
		t.Error("processes is null; an empty list is []")
	}
}

func TestUpkeepSeesAClaudeRegistrationAndShortensTheHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := isolate(t)
	seedIndex(t, root)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"mcpServers":{"graphlume":{"command":"graphlume","args":["serve"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	u := upkeepOf(t, root)
	if u.ClaudeCode.MCP.Status != "ok" {
		t.Fatalf("claude_code.mcp = %+v; ~/.claude.json registers graphlume", u.ClaudeCode.MCP)
	}
	if strings.Contains(u.ClaudeCode.MCP.Detail, home) || !strings.Contains(u.ClaudeCode.MCP.Detail, "~/.claude.json") {
		t.Errorf("detail %q: the home directory is written as ~", u.ClaudeCode.MCP.Detail)
	}
}

func TestUpkeepReportsABrokenEstateFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	writeFiles(t, root, map[string]string{".graphlume.yml": "estate: estate.yml\n", "estate.yml": "members: []\n"})
	u := upkeepOf(t, root)
	if !u.Estate.Configured || u.Estate.File != "estate.yml" || !strings.Contains(u.Estate.Error, "lists no members") {
		t.Errorf("estate = %+v; want configured, estate.yml, and the loader's error", u.Estate)
	}
}
```

Append to `internal/mcp/reports_test.go`:

```go
func TestUpkeepSaysWhatKeepsTheIndexCurrent(t *testing.T) {
	f := &fakeReports{out: map[string]ReportOutput{
		"upkeep|json": {Stdout: []byte(`{"compiler_proof":{"present":true,"phase":"done","done":2,"total":2,"failed":0,"summary":"finished 3m ago, 2 of 2 indexers"},` +
			`"keep_current":{"mode":"hooks","hooks":{"post_commit":true,"post_merge":true,"post_checkout":true},"watchers":0},` +
			`"claude_code":{"mcp":{"status":"warn","detail":"GraphLume is not registered with Claude Code","remedy":"run 'graphlume install'"},"status_line":{"status":"warn"}},` +
			`"estate":{"configured":false,"members":0},"processes":[]}`)},
	}}
	fs := newFullServer(t, seedChain, withReports(f))
	out, text, isErr := reportResult(t, fs, "upkeep", map[string]any{})
	if isErr {
		t.Fatalf("upkeep failed:\n%s", text)
	}
	for _, want := range []string{"Compiler proof: finished 3m ago, 2 of 2 indexers.", "Kept current by git hooks.", "Claude Code: not registered.", "Estate: none configured."} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if kc, _ := out["keep_current"].(map[string]any); kc["mode"] != "hooks" {
		t.Errorf("structured result is not the command's JSON: %v", out)
	}
	if c := f.jsonCall("upkeep"); c == nil {
		t.Errorf("upkeep did not run the command with --json: %v", f.calls)
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/cli/ -run 'TestUpkeep' -count=1
GOARCH=arm64 go test ./internal/mcp/ -run 'TestUpkeepSaysWhatKeepsTheIndexCurrent' -count=1
```

Expected: `internal/cli` does not build: `undefined: upkeepReport`. `internal/mcp`: `FAIL ... upkeep failed` with the text `no tool named "upkeep"` (the tool is not registered).

- [ ] **Step 3: The command**

`internal/cli/upkeep.go`:

```go
package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// upkeepReport is what keeps this index current and proven, in one read: how
// far the compiler indexers have got, whether git hooks or a watcher follow
// the code, whether Claude Code can call GraphLume here, the estate file, and
// this project's GraphLume processes. The portal's header, Index Health and
// Agents pages show it through the upkeep tool. It reads files and the process
// registry; it starts, stops and writes nothing.
type upkeepReport struct {
	CompilerProof upkeepProof     `json:"compiler_proof"`
	KeepCurrent   upkeepCurrent   `json:"keep_current"`
	ClaudeCode    upkeepClaude    `json:"claude_code"`
	Estate        upkeepEstate    `json:"estate"`
	Processes     []procreg.Entry `json:"processes"`
}

type upkeepProof struct {
	Present     bool   `json:"present"`
	Running     bool   `json:"running"`
	Interrupted bool   `json:"interrupted"`
	Phase       string `json:"phase,omitempty"`
	Done        int    `json:"done"`
	Total       int    `json:"total"`
	Failed      int    `json:"failed"`
	Summary     string `json:"summary"`
}

type upkeepCurrent struct {
	// Mode is "hooks", "watch", "hooks+watch" or "none".
	Mode     string          `json:"mode"`
	Hooks    map[string]bool `json:"hooks"`
	Watchers int             `json:"watchers"`
}

type upkeepCheck struct {
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty"`
	Remedy string `json:"remedy,omitempty"`
}

type upkeepClaude struct {
	MCP        upkeepCheck `json:"mcp"`
	StatusLine upkeepCheck `json:"status_line"`
}

type upkeepEstate struct {
	Configured bool   `json:"configured"`
	File       string `json:"file,omitempty"`
	Members    int    `json:"members"`
	Error      string `json:"error,omitempty"`
}

func newUpkeepCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:    "upkeep",
		Short:  "Report what keeps this index current and proven, as JSON (the portal reads it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return emitJSON(cmd.OutOrStdout(), readUpkeep(g))
		},
	}
}

func readUpkeep(g *Global) upkeepReport {
	root := g.Config().RepoRoot
	r := upkeepReport{Processes: []procreg.Entry{}}

	r.CompilerProof = upkeepProof{Summary: "no compiler enrichment has run for this index"}
	if st, ok := enrich.Load(filepath.Dir(g.DBPath())); ok {
		done, total := st.Done()
		r.CompilerProof = upkeepProof{
			Present: true, Running: st.Running(), Interrupted: st.Interrupted(), Phase: string(st.Phase),
			Done: done, Total: total, Failed: len(st.Failed()), Summary: enrichSummary(st, true),
		}
	}

	hooks := AllHooksStatus(root)
	r.KeepCurrent.Hooks = map[string]bool{
		"post_commit": hooks.PostCommit.Installed, "post_merge": hooks.PostMerge.Installed, "post_checkout": hooks.PostCheckout.Installed,
	}
	if entries, err := procreg.List(); err == nil {
		for _, e := range entries {
			if e.Project != root {
				continue
			}
			r.Processes = append(r.Processes, e)
			if e.Command == "watch" {
				r.KeepCurrent.Watchers++
			}
		}
	}
	hooked, watched := hooks.PostCommit.Installed, r.KeepCurrent.Watchers > 0
	switch {
	case hooked && watched:
		r.KeepCurrent.Mode = "hooks+watch"
	case hooked:
		r.KeepCurrent.Mode = "hooks"
	case watched:
		r.KeepCurrent.Mode = "watch"
	default:
		r.KeepCurrent.Mode = "none"
	}

	if home, err := os.UserHomeDir(); err == nil {
		short := func(c check) upkeepCheck {
			return upkeepCheck{Status: c.Status, Detail: strings.ReplaceAll(c.Detail, home, "~"), Remedy: c.Remedy}
		}
		r.ClaudeCode = upkeepClaude{
			MCP:        short(claudeMCPCheck(home, root)),
			StatusLine: short(claudeStatusLineCheck(home, root, exec.LookPath)),
		}
	} else {
		unknown := upkeepCheck{Status: "warn", Detail: "the home directory could not be read: " + err.Error()}
		r.ClaudeCode = upkeepClaude{MCP: unknown, StatusLine: unknown}
	}

	r.Estate = estateStatus(g.Config())
	return r
}

// estateStatus says whether an estate is configured for this repository and,
// when one is, whether its file can be read: the error the portal's Estate
// page shows when the estate tool is absent because the file is broken.
func estateStatus(cfg config.Config) upkeepEstate {
	path, err := resolveServeEstate(cfg, "")
	if err != nil {
		return upkeepEstate{Configured: true, Error: err.Error()}
	}
	if path == "" {
		return upkeepEstate{}
	}
	file := path
	if real, rerr := filepath.EvalSymlinks(cfg.RepoRoot); rerr == nil {
		if rel, rerr := filepath.Rel(real, path); rerr == nil && !strings.HasPrefix(rel, "..") {
			file = filepath.ToSlash(rel)
		}
	}
	members, err := multirepo.LoadEstate(path)
	if err != nil {
		return upkeepEstate{Configured: true, File: file, Error: err.Error()}
	}
	return upkeepEstate{Configured: true, File: file, Members: len(members)}
}
```

`resolveServeEstate` returns the symlink-resolved path (`policycheck.ResolveEstateKey`), hence `EvalSymlinks` on the root before `Rel` (on macOS `t.TempDir()` is under `/var`, a link to `/private/var`).

`internal/cli/root.go`: in the `root.AddCommand(` list, after `newPsCmd(g),` add `newUpkeepCmd(g),`.

`internal/cli/groups.go`, `ungroupedCommands`: add `"upkeep": true` to the map literal.

`internal/cli/reports.go`, `reportCommands`: add `"upkeep":   {""},` and extend the comment above the map: "`upkeep` reads hook files, the enrichment state and the Claude settings files and writes nothing."

`internal/cli/reports_test.go`, `TestOnlyReadOnlyCommandsMayRunAsReports`: add `{"upkeep", "--json"},` to the `ok` list.

- [ ] **Step 4: The tool**

`internal/mcp/reports.go`:

- `reportTools()` returns `[]string{"policy", "arch", "deps", "licenses", "vulns", "sbom", "tour", "adr", "lessons", "events", "upkeep"}`.
- In `registerReports`, after `addTool(s, allowed, add("events"), s.reportEvents)`, add `addTool(s, allowed, add("upkeep"), s.reportUpkeep)`.
- Append:

```go
// ---------------------------------------------------------------- upkeep

// upkeep says what keeps this index current and proven: compiler proof, git
// hooks or a watcher, Claude Code registration, the estate file. The answer is
// `graphlume upkeep`'s JSON; the text is one sentence built from it.
func (s *Server) reportUpkeep(ctx context.Context, req *sdk.CallToolRequest, _ emptyArgs) (*sdk.CallToolResult, *reportOut, error) {
	return s.runReport(ctx, req, reportRun{
		json: []string{"upkeep", "--json"},
		summary: func(raw json.RawMessage) (string, string) {
			var u struct {
				CompilerProof struct {
					Present bool   `json:"present"`
					Summary string `json:"summary"`
				} `json:"compiler_proof"`
				KeepCurrent struct {
					Mode string `json:"mode"`
				} `json:"keep_current"`
				ClaudeCode struct {
					MCP struct {
						Status string `json:"status"`
					} `json:"mcp"`
				} `json:"claude_code"`
				Estate struct {
					Configured bool   `json:"configured"`
					Members    int    `json:"members"`
					Error      string `json:"error"`
				} `json:"estate"`
			}
			_ = json.Unmarshal(raw, &u)
			proof := "not run"
			if u.CompilerProof.Present && u.CompilerProof.Summary != "" {
				proof = u.CompilerProof.Summary
			}
			kept := map[string]string{"hooks": "git hooks", "watch": "graphlume watch", "hooks+watch": "git hooks and graphlume watch"}[u.KeepCurrent.Mode]
			if kept == "" {
				kept = "nothing: it changes only when graphlume index runs"
			}
			claude := "not registered"
			if u.ClaudeCode.MCP.Status == "ok" {
				claude = "registered"
			}
			estate := "none configured"
			switch {
			case u.Estate.Error != "":
				estate = "configured, but its file cannot be read"
			case u.Estate.Configured:
				estate = fmt.Sprintf("%d member(s)", u.Estate.Members)
			}
			return fmt.Sprintf("Compiler proof: %s. Kept current by %s. Claude Code: %s. Estate: %s. Read-only: nothing was changed.",
				proof, kept, claude, estate), ""
		},
	})
}
```

`internal/mcp/tools.go`, in `toolDescriptions()` after the `"events"` entry:

```go
		"upkeep": "Report what keeps this index current and proven: how far the compiler indexers that turn very likely " +
			"into proven have got, whether git hooks or graphlume watch re-index the code, whether Claude Code is " +
			"registered to call GraphLume here, whether an estate file is configured and readable, and this " +
			"project's running GraphLume processes. Reads files only; changes nothing.",
```

`internal/mcp/names.go`: add `"upkeep":          true,` after `"events":          true,`.

`docs/reference/mcp-tools.md`:
- Line 35 (`| \`full\` | 51: ...`): the report-tool list gains `` `upkeep` ``; the count becomes 52 and the closing phrase "so 51 without an estate".
- In the tools table, after the `events` row, add:

```markdown
| `upkeep` | full | none | Report what keeps this index current and proven: compiler proof progress, git hooks or watch, Claude Code registration, the estate file and this project's GraphLume processes. |
```

- After the `### \`events\`` section's last paragraph and before "All ten run the command...", add:

```markdown
### `upkeep`

What keeps this index current and proven. It takes no parameters. The structured result is `graphlume upkeep`'s JSON: `compiler_proof` (`present`, `running`, `interrupted`, `phase`, `done`, `total`, `failed`, `summary`), `keep_current` (`mode`: `hooks`, `watch`, `hooks+watch` or `none`; `hooks`; `watchers`), `claude_code` (`mcp` and `status_line`, each `status`, `detail`, `remedy`, with the home directory written `~`), `estate` (`configured`, `file`, `members`, `error`) and `processes` (this project's entries from `graphlume ps`). It reads files and the process registry and writes nothing.
```

- "All ten run the command of the same name" becomes "All eleven run the command of the same name".

- [ ] **Step 5: Run and pass**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/cli/ -run 'TestUpkeep|TestOnlyReadOnlyCommandsMayRunAsReports|TestEveryCommandHasAGroup' -count=1
GOARCH=arm64 go test ./internal/mcp/ -count=1
```

Expected: `ok` twice. In `internal/mcp`, `TestToolReferenceMatchesTheServer`, `TestReportToolsAreInTheFullProfileAndOnlyThere` and `TestEveryToolDescriptionIsSubstantial` now cover `upkeep`; a failure there names the doc line or description to fix.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/upkeep.go internal/cli/upkeep_test.go internal/cli/root.go internal/cli/groups.go internal/cli/reports.go internal/cli/reports_test.go \
  internal/mcp/reports.go internal/mcp/reports_test.go internal/mcp/tools.go internal/mcp/names.go docs/reference/mcp-tools.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "upkeep: one read-only answer for compiler proof, keep-current mode, Claude Code registration and the estate file"
```

---

## Task 3: Go: the `rundiff` report tool

**Files:**
- Modify: `internal/cli/reports.go` (`reportCommands`), `internal/cli/reports_test.go`
- Modify: `internal/mcp/reports.go`, `internal/mcp/tools.go`, `internal/mcp/names.go`, `internal/mcp/reports_test.go`
- Modify: `docs/reference/mcp-tools.md`

`graphlume diff` compares two runs of one index by content identity, and fails when a ref matches no run, listing the runs it has (`internal/cli/diff.go:405-420`). An index normally holds one committed run: committing a run deletes the one before it (`internal/registry/registry.go:218`), and an incremental index rewrites its run in place. The tool passes that refusal through unchanged; the page (Task 11) reads the run list first and says so before asking.

- [ ] **Step 1: Failing tests**

Append to `internal/mcp/reports_test.go`:

```go
func TestRunDiffComparesTwoRunsOfThisIndex(t *testing.T) {
	f := &fakeReports{out: map[string]ReportOutput{
		"diff|json": {Stdout: []byte(`{"base":{"run_id":3,"files":10,"symbols":50,"edges":90,"parse_failures":0},` +
			`"head":{"run_id":4,"files":11,"symbols":52,"edges":95,"parse_failures":0},` +
			`"symbols":[{"change":"symbol_added","key":{"path":"a.go","fqn":"a.New","kind":"function"}},` +
			`{"change":"symbol_removed","key":{"path":"a.go","fqn":"a.Old","kind":"function"}}],` +
			`"edges":[{"change":"edge_added"}],"caveats":{"comparable":true,"digests_equal":false,"unreliable_files":0}}`)},
	}}
	fs := newFullServer(t, seedChain, withReports(f))
	out, text, isErr := reportResult(t, fs, "rundiff", map[string]any{"from": "3", "to": "-4"})
	if isErr {
		t.Fatalf("rundiff failed:\n%s", text)
	}
	if !strings.Contains(text, "Run 3 to run 4: 2 definition change(s), 1 relationship change(s), 0 route change(s), 0 table change(s).") {
		t.Errorf("summary:\n%s", text)
	}
	c := f.jsonCall("diff")
	if !containsStr(c, "--from=3") || !containsStr(c, "--to=-4") {
		t.Errorf("the refs are not passed as flag values: %v", c)
	}
	if len(out["symbols"].([]any)) != 2 {
		t.Errorf("structured result is not the command's JSON: %v", out)
	}
}

func TestRunDiffNeedsFromAndSaysWhenRunsAreNotComparable(t *testing.T) {
	fs := newFullServer(t, seedChain, withReports(&fakeReports{}))
	if _, text, isErr := reportResult(t, fs, "rundiff", map[string]any{}); !isErr || !strings.Contains(text, "from is required") {
		t.Errorf("no from: isErr=%v\n%s", isErr, text)
	}
	f := &fakeReports{out: map[string]ReportOutput{
		"diff|json": {Stdout: []byte(`{"base":{"run_id":1},"head":{"run_id":2},"caveats":{"comparable":false}}`)},
	}}
	fs = newFullServer(t, seedChain, withReports(f))
	if _, text, _ := reportResult(t, fs, "rundiff", map[string]any{"from": "1"}); !strings.Contains(text, "not fully comparable") {
		t.Errorf("an incomparable pair is not flagged:\n%s", text)
	}
	for _, a := range f.jsonCall("diff") {
		if strings.HasPrefix(a, "--to") {
			t.Errorf("an empty to must leave the default (the committed run), got %q", a)
		}
	}
}
```

In `internal/cli/reports_test.go`, `TestOnlyReadOnlyCommandsMayRunAsReports`, add `{"diff", "--json", "--from=1"},` to the `ok` list.

- [ ] **Step 2: Run and fail**

```bash
GOARCH=arm64 go test ./internal/mcp/ -run 'TestRunDiff' -count=1
GOARCH=arm64 go test ./internal/cli/ -run 'TestOnlyReadOnlyCommandsMayRunAsReports' -count=1
```

Expected: mcp `FAIL ... rundiff failed: ... no tool named "rundiff"`; cli `FAIL ... [diff --json --from=1] refused: "diff" is not a report command`.

- [ ] **Step 3: Implement**

`internal/cli/reports.go`, `reportCommands`: add `"diff":     {""},` and to the comment: "`diff` opens the index read-only; the tool never passes `--from-index` or `--to-index`, so it compares runs of this index only."

`internal/mcp/reports.go`: `reportTools()` gains `"rundiff"` after `"upkeep"`; `registerReports` gains `addTool(s, allowed, add("rundiff"), s.reportRunDiff)`; append:

```go
// ---------------------------------------------------------------- rundiff

type runDiffArgs struct {
	From string `json:"from" jsonschema:"The older run: its id, or the commit SHA (or a prefix of it) recorded when it was indexed."`
	To   string `json:"to,omitempty" jsonschema:"The newer run, named the same way. Default: the committed run."`
}

// rundiff is graphlume diff between two runs of this index: definitions,
// relationships, routes and tables that changed, by content identity. It
// never names another index file, so it reads only this repository's.
func (s *Server) reportRunDiff(ctx context.Context, req *sdk.CallToolRequest, a runDiffArgs) (*sdk.CallToolResult, *reportOut, error) {
	from := strings.TrimSpace(a.From)
	if from == "" {
		return badArgs(fmt.Errorf("from is required: name the older run by its id or its commit SHA"))
	}
	cmd := []string{"diff", "--json", flag("from", from)}
	if to := strings.TrimSpace(a.To); to != "" {
		cmd = append(cmd, flag("to", to))
	}
	return s.runReport(ctx, req, reportRun{
		json: cmd,
		summary: func(raw json.RawMessage) (string, string) {
			m := jsonFields(raw)
			var base, head struct {
				RunID int64 `json:"run_id"`
			}
			_ = json.Unmarshal(m["base"], &base)
			_ = json.Unmarshal(m["head"], &head)
			n := func(key string) int { return max(jsonLen(m, key), 0) }
			line := fmt.Sprintf("Run %d to run %d: %d definition change(s), %d relationship change(s), %d route change(s), %d table change(s).",
				base.RunID, head.RunID, n("symbols"), n("edges"), n("endpoints"), n("tables"))
			var c struct {
				Comparable bool `json:"comparable"`
			}
			_ = json.Unmarshal(m["caveats"], &c)
			if !c.Comparable {
				line += " The two runs are not fully comparable: read caveats before treating an absence as a deletion."
			}
			return line, ""
		},
	})
}
```

`internal/mcp/tools.go`, `toolDescriptions()`:

```go
		"rundiff": "Compare two runs recorded in this index, by content identity rather than by line: definitions " +
			"added, removed, moved or orphaned; relationships added, removed or re-graded; routes whose handler " +
			"changed; tables that gained or lost a reader or writer. Name each run by its id or commit SHA. An index " +
			"usually holds one run, since each re-index replaces the last; the refusal lists the runs it has.",
```

`internal/mcp/names.go`: add `"rundiff":         true,`.

`docs/reference/mcp-tools.md`: count 52 → 53 (and "so 52 without an estate"), `` `rundiff` `` added to the report-tool list; table row after `upkeep`:

```markdown
| `rundiff` | full | `from`, `to` | Compare two runs recorded in this index: definitions, relationships, routes and tables that changed. |
```

Section after `### \`upkeep\``:

```markdown
### `rundiff`

`graphlume diff --json` between two runs of this index; the structured result is its JSON (`base`, `head`, `symbols`, `edges`, `endpoints`, `tables`, `caveats`, `truncations`). It never reads another index file. An index normally holds one committed run, because committing a run deletes the one before it and an incremental update rewrites its run in place; then the command refuses and lists the runs it holds. To compare two commits, index the other one in its own worktree and run `graphlume diff --from-index` on the command line.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `from` | string | yes | The older run: its id, or the commit SHA (or a prefix of it) recorded when it was indexed. |
| `to` | string | no | The newer run, named the same way. Default: the committed run. |
```

"All eleven run the command" becomes "All twelve run the command".

- [ ] **Step 4: Run and pass**

```bash
GOARCH=arm64 go test ./internal/mcp/ -count=1
GOARCH=arm64 go test ./internal/cli/ -run 'TestOnlyReadOnlyCommandsMayRunAsReports|TestReportToolsRunTheCommandsOverARealIndex' -count=1
```

Expected: `ok` twice.

- [ ] **Step 5: Tool counts in the prose**

```bash
GOARCH=arm64 go run ./cmd/graphlume tool list --profile full 2>/dev/null | tail -3
```

Read the tool count and the token total it prints, then update the places that quote them: `README.md:325` ("50 tools in four profiles"), the README badge `MCP-49_tools` (`README.md:20`, already one behind before this plan), `docs/USER_GUIDE.md:267` ("50 tools in all (51 with an estate...)"), and `docs/CLI.md:4048` (`full` (50 tools, ~14.8k tokens)). Then `sh scripts/sync-cli-reference.sh` and `GOARCH=arm64 go test ./internal/cli/ -run TestTheCLIReferenceCopyMatches -count=1` → `ok`. (Run `tool list` with `HOME=$(mktemp -d)` if this checkout has no index: plan 2 Task 7 makes it work without one.)

- [ ] **Step 6: Commit**

```bash
git add internal/cli/reports.go internal/cli/reports_test.go internal/mcp/reports.go internal/mcp/reports_test.go internal/mcp/tools.go internal/mcp/names.go \
  docs/reference/mcp-tools.md README.md docs/USER_GUIDE.md docs/CLI.md docs/reference/cli.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "rundiff: the run comparison graphlume diff makes, as a read-only report tool"
```

---

## Task 4: Go: a broken estate file does not take the project's portal down

**Files:**
- Modify: `internal/cli/agentserver.go:27-50` (`agentServerOptions`), `:118-121`
- Modify: `internal/cli/ui_hub.go` (`portalRuntime`, the `openAgentServer` call)
- Create: `internal/cli/portal_estate_test.go`

- [ ] **Step 1: Failing test**

`internal/cli/portal_estate_test.go`:

```go
package cli

import (
	stdctx "context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// An estate file that cannot be read made openAgentServer fail, so the hub
// answered 502 for every page of the project. The portal keeps serving; the
// estate tool is absent and upkeep says why, which the Estate page shows.
func TestPortalRuntimeServesAProjectWhoseEstateFileIsBroken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	writeFiles(t, root, map[string]string{".graphlume.yml": "estate: estate.yml\n", "estate.yml": "members: []\n"})

	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	h, closeRT, err := portalRuntime(g)(stdctx.Background(), uihub.Project{ID: "broken-estate", Path: root})
	if err != nil {
		t.Fatalf("the portal runtime refused the project over its estate file: %v", err)
	}
	defer closeRT()

	post := func(tool string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, restapi.BasePath+"/tools/"+tool, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("estate"); rec.Code != http.StatusNotFound {
		t.Errorf("estate = %d; with no readable estate the tool is absent (404 unknown_tool)", rec.Code)
	}
	rec := post("upkeep")
	if rec.Code != http.StatusOK {
		t.Fatalf("upkeep = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Result struct {
			Estate struct {
				Configured bool   `json:"configured"`
				Error      string `json:"error"`
			} `json:"estate"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Result.Estate.Configured || !strings.Contains(body.Result.Estate.Error, "lists no members") {
		t.Errorf("upkeep estate = %+v; the page needs the loader's reason", body.Result.Estate)
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
GOARCH=arm64 go test ./internal/cli/ -run TestPortalRuntimeServesAProjectWhoseEstateFileIsBroken -count=1
```

Expected: `FAIL ... the portal runtime refused the project over its estate file: multirepo: ... lists no members under 'members:' ...`.

- [ ] **Step 3: Implement**

`internal/cli/agentserver.go`, in `agentServerOptions` after the `Estate string` field:

```go
	// EstateOptional serves without the estate tool when the estate file
	// cannot be read, instead of failing. The portal sets it: one broken
	// estate.yml must not turn every page of the project into an error, and
	// the Estate page reads the reason through upkeep. serve leaves it unset,
	// so a server started with --estate fails loudly on a bad file.
	EstateOptional bool
```

Replace

```go
	estate, err := openServeEstate(cfg, opts.Estate)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
```

with

```go
	estate, err := openServeEstate(cfg, opts.Estate)
	if err != nil {
		if !opts.EstateOptional {
			cleanup()
			return nil, nil, err
		}
		g.Log().Warn("the estate file cannot be read; this project is served without the estate tool", "error", err)
		estate = nil
	}
```

`internal/cli/ui_hub.go`, `portalRuntime`: `agentServerOptions{Profile: config.MCPFull}` becomes `agentServerOptions{Profile: config.MCPFull, EstateOptional: true}`.

- [ ] **Step 4: Run and pass**

```bash
GOARCH=arm64 go test ./internal/cli/ -run 'TestPortalRuntime|TestUI' -count=1
```

Expected: `ok` (plan 4's `TestPortalRuntimeOnOutdatedIndexReturnsTheSchemaError` still passes: only the estate error is softened).

- [ ] **Step 5: Commit**

```bash
git add internal/cli/agentserver.go internal/cli/ui_hub.go internal/cli/portal_estate_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ui: a project whose estate file cannot be read is served without the estate tool, not as a 502"
```

---
## Task 5: Refactor Planner: "Brief this task" (`scope`), and the helpers later pages share

**Files:**
- Create: `tests/portal/specs/brief.spec.ts`
- Modify: `internal/portal/assets/app.js`: after `function pending(...)` (the helpers), `changeView` (third way in, `task` param), new `briefSection`
- Modify: `internal/portal/assets/app.css` (end of the `/* page */` block, after `.btn.quiet:hover`)

`scope` takes `{task, max_files}` (`internal/mcp/scoping.go:18-21`) and answers the envelope: `items` of `kind: "file"` (entry files, `why` starts `entry file:`) and `kind: "test"` (`why` `tests <name> (<signal>)`), `notes` (the first is `Understood as: ...`), and `stable_context` with `do_not_read`, `do_not_read_total` and `hotspots` (`internal/mcp/stable.go:23-36`). Checked on the fixture: "add retry to the payment capture" gives 10 entry files, 7 tests and 1 file not to read; "zzzz qqqq wwww" gives 0 files and the note "Nothing matched: ...".

- [ ] **Step 1: Failing spec**

`tests/portal/specs/brief.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, showsTheUpgradeBanner, readsInBothThemes } from '../fixtures/contract';

const TASK = 'add retry to the payment capture';
const ROUTE = `change?task=${encodeURIComponent(TASK)}`;

test('scope: the Refactor Planner briefs a task: files to start in, tests to run, files not to open', async ({ page }) => {
  await open(page, 'change');
  await page.getByRole('searchbox', { name: 'The task, in a sentence' }).fill(TASK);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/change\?task=add%20retry/);
  const brief = page.getByRole('region', { name: `Brief for ${TASK}` });
  await expect(brief.getByRole('heading', { name: `Brief: ${TASK}` })).toBeVisible();
  await expect(brief.getByRole('heading', { name: 'Start in these files' })).toBeVisible();
  await expect(brief.locator('table').first().locator('tbody tr').first()).toBeVisible();
  await expect(brief.getByText('files not to open')).toBeVisible();
  await expect(brief.locator('.cmd code').filter({ hasText: 'graphlume tool call scope task=' })).toBeVisible();
  await noHorizontalOverflow(page);
});

test('scope: a task that names nothing here says so, not an empty table', async ({ page }) => {
  await open(page, `change?task=${encodeURIComponent('zzzz qqqq wwww')}`);
  await expect(page.getByRole('heading', { name: 'No file matched this task' })).toBeVisible();
  await expect(page.getByText(/Nothing matched/).first()).toBeVisible();
});

test.describe('scope: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, ROUTE, 'scope', async () => {
      await expect(page.getByRole('heading', { name: 'Start in these files' })).toBeVisible();
    });
  });
  test('an outdated index shows the one banner', async ({ page }) => { await showsTheUpgradeBanner(page, ROUTE); });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, ROUTE, 'table'); });
});
```

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npx playwright test specs/brief.spec.ts
```

Expected: the two main tests fail at four widths: `getByRole('searchbox', { name: 'The task, in a sentence' })` resolves to nothing; the states fail waiting for the "Start in these files" heading.

- [ ] **Step 3: Shared helpers**

In `app.js`, directly after the `count` helper (`const count = (answer, rows) => ...`, below `pending`), insert:

```js
/* A metric card, as the Index Health and Tool Activity pages draw them. */
const metric = (value, label, sub = '', tone = 'val-ink') => h('div', { class: 'metric-card' },
  h('div', { class: `card-val ${tone}`, text: String(value) }),
  h('div', { class: 'card-lbl', text: label }),
  sub && h('div', { class: 'card-sub', text: sub }));

/* A table of plain cells, for answers that are not the item envelope (the
   report tools answer with their command's own JSON). */
function simpleTable(headings, rows) {
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null, headings.map((c) => h('th', { text: c })))),
    h('tbody', null, rows.map((cells) => h('tr', { class: 'row-52' }, cells.map((c) => h('td', null, c)))))));
}

/* A list a report tool answered whole, shown a page at a time with the same
   sentence and button pagedInventory uses, so no page shows the first rows
   of a list as if they were all of it. */
const FIRST_ROWS = 50;
function clientPaged(rows, noun, draw) {
  const count = h('p', { class: 'sub page-count', role: 'status', 'aria-live': 'polite' });
  const more = h('button', { class: 'btn quiet page-more', type: 'button' }, `Load ${MORE_ROWS} more`);
  const slot = h('div');
  let shown = 0;
  const show = (n) => {
    shown = Math.min(rows.length, n);
    slot.replaceChildren(draw(rows.slice(0, shown)));
    count.textContent = `Showing ${shown.toLocaleString('en-US')} of ${rows.length.toLocaleString('en-US')} ${noun}`;
    more.hidden = shown >= rows.length;
  };
  more.addEventListener('click', () => show(shown + MORE_ROWS));
  show(FIRST_ROWS);
  return h('div', null, count, slot, more);
}
```

(`MORE_ROWS` is plan 3 Task 7's constant, declared above `pagedInventory`. `clientPaged` is called only from view functions, after the module has run, so its position in the file does not matter.)

- [ ] **Step 4: The brief**

Replace the first line of `changeView`, `function changeView({ symbol = '', base = '', head = '' }) {`, with `function changeView({ symbol = '', base = '', head = '', task = '' }) {`. Directly after the `symbolForm` declaration add:

```js
  const taskInput = h('input', { type: 'search', id: 'change-task', value: task, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The task, in a sentence', placeholder: 'For example: add retry to the payment capture' });
  const taskForm = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = taskInput.value.trim();
    if (v) location.hash = `#/change?task=${encodeURIComponent(v)}`;
  } }, taskInput);
```

In the `h('div', { class: 'cols' }, ...)` of `out`, after the "Plan a change to one thing" note, add a third note:

```js
      h('div', { class: 'note' }, h('h3', { text: 'Brief this task' }),
        h('p', { text: 'The files to start in, the tests to run first and the files not to open, before you write a line. Press Enter to run.' }), taskForm)),
```

(move the closing `)` of `cols` after it). Before `return out;` add `if (task) out.push(briefSection(task));`. After `changeView` add:

```js
/* A brief before coding, from scope: where to start, what to run, what not to
   open. The page and an agent ask the same tool, so they get the same brief. */
function briefSection(task) {
  return h('section', { class: 'section', 'aria-label': `Brief for ${task}` },
    h('h2', { text: `Brief: ${task}` }),
    pending(ask('scope', { task }), 'the brief', (a) => {
      if (a.failed) return emptyState(a);
      const items = a.items || [];
      const files = items.filter((i) => i.kind === 'file');
      const tests = items.filter((i) => i.kind === 'test');
      const st = a.stable_context || {};
      const skip = st.do_not_read || [];
      const skipTotal = st.do_not_read_total ?? skip.length;
      const fact = (figure, label) => h('div', { class: 'fact' }, h('b', { text: String(figure) }), h('span', { text: label }));
      const main = h('div', null,
        h('div', { class: 'facts' }, fact(files.length, 'files to start in'), fact(tests.length, 'tests to run first'), fact(skipTotal, 'files not to open')),
        files.length
          ? [h('h3', { class: 'brief-h', text: 'Start in these files' }), itemsTable(files, { relationship: false, why: 'Why this file' })]
          : nothing('No file matched this task', ...(a.notes || []).slice(0, 2)),
        tests.length
          ? [h('h3', { class: 'brief-h', text: 'Run these tests first' }), itemsTable(tests, { relationship: false, why: 'What they test' })]
          : h('p', { class: 'sub', text: 'No test was found for the entry points. That is unresolved, not absent: the index may not bind the calls that reach them.' }),
        skip.length && [h('h3', { class: 'brief-h', text: 'Do not open these in full' }),
          h('p', { class: 'sub page-count', text: `Showing ${skip.length} of ${skipTotal} files` }),
          h('ul', { class: 'rows' }, skip.map((s) => h('li', { class: 'plain-row' }, h('span', { class: 'where', text: s }))))],
        (st.hotspots || []).length && [h('h3', { class: 'brief-h', text: 'Hotspots among them' }),
          h('ul', { class: 'rows' }, st.hotspots.map((s) => h('li', { class: 'plain-row' }, h('span', { class: 'why', text: s }))))]);
      return withAside(main, limitsNote(a), askNote(a),
        note('Then build the context', 'The files and definitions to read for the same task, within a token budget.', copyable(`graphlume context ${JSON.stringify(task)}`)));
    }));
}
```

`do_not_read` carries at most 20 lines (`stableDoNotReadLimit`), so the count line says how many of the total are listed.

In `render()`, the `change` route already passes `params`, so `task` arrives through `changeView(params)`.

- [ ] **Step 5: CSS**

After `.btn.quiet:hover { ... }` add:

```css
.brief-h { margin-top: 20px; font-size: 15px; }
```

- [ ] **Step 6: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/brief.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/brief.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the Refactor Planner briefs a task through scope: files to start in, tests to run, files not to open"
```

Expected: `ok` (`TestThePageCallsOnlyToolsTheServerRegisters` sees `ask('scope'`); all passed.

---

## Task 6: Agents page: the handoff capsule

**Files:**
- Create: `tests/portal/specs/handoff.spec.ts`
- Modify: `internal/portal/assets/app.js` (`agentsView`; new `handoffSection` after it)
- Modify: `internal/portal/assets/app.css` (after `.brief-h`)

`handoff` takes `{base, budget, goal}` (`internal/mcp/handoff.go:28-32`; the parity matrix's `{max_tokens, query}` is wrong). Its answer carries the whole capsule text as `summary` and the lists as `handoff` (`HandoffCapsule`: `line_mapping`, `changed_symbols`, `changed_files`, `index_stale`, `caveats`, `budget_tokens`, `estimated_tokens`, ...). A budget outside 100 to 20000 or a base git cannot resolve is an `invalid_argument` refusal (checked: `base "nonexistent-ref" is not a revision in this repository`).

- [ ] **Step 1: Failing spec**

`tests/portal/specs/handoff.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { readsInBothThemes } from '../fixtures/contract';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test('handoff: the Agents page builds the capsule with a budget and a goal, and copies it', async ({ page }) => {
  await open(page, 'agents');
  const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
  await card.getByLabel('Token budget for the capsule').fill('800');
  await card.getByLabel('What the session is for').fill('finish retries');
  await card.getByRole('button', { name: 'Build the capsule' }).click();
  const capsule = card.locator('.cmd code').first();
  await expect(capsule).toContainText('# Session handoff');
  await expect(capsule).toContainText('Goal: finish retries');
  await expect(card.getByText('tokens used of the budget')).toBeVisible();
  await card.locator('.cmd').first().getByRole('button', { name: 'Copy' }).click();
  await expect(page.locator('#toast')).toHaveText('Copied');
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('Goal: finish retries');
  await noHorizontalOverflow(page);
});

test.describe('handoff: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('a base git cannot resolve is the tool\'s refusal, shown as one', async ({ page }) => {
    await open(page, 'agents');
    const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
    await card.getByLabel('Compare the working tree against this revision').fill('nonexistent-ref');
    await card.getByRole('button', { name: 'Build the capsule' }).click();
    await expect(card.getByRole('heading', { name: 'This question could not be answered' })).toBeVisible();
    await expect(card).toContainText('is not a revision in this repository');
  });

  test('a 500 offers Retry, which builds it again', async ({ page }) => {
    await page.route('**/api/v1/tools/handoff', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'agents');
    const card = page.getByRole('region', { name: 'Hand this session to the next agent' });
    await card.getByRole('button', { name: 'Build the capsule' }).click();
    await expect(card.locator('.state.bad')).toContainText('could not be loaded');
    await page.unroute('**/api/v1/tools/handoff');
    await card.getByRole('button', { name: 'Retry' }).click();
    await expect(card.locator('.cmd code').first()).toContainText('# Session handoff');
  });

  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'agents', '.handoff-form'); });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/handoff.spec.ts` → all fail: no region named "Hand this session to the next agent".

- [ ] **Step 3: JS**

In `agentsView`'s returned array, after the `'Four ways in'` section, insert `handoffSection(),`. After `agentsView` add:

```js
/* The handoff capsule: what this session changed, who calls it, the tests to
   run and what the index could not map, within a token budget. The next
   agent's first message is the capsule; the page builds it and copies it. */
function handoffSection() {
  const budget = h('input', { type: 'number', min: '100', max: '20000', step: '100', value: '1500', class: 'mp-input',
    'aria-label': 'Token budget for the capsule' });
  const goal = h('input', { type: 'text', class: 'mp-input', 'aria-label': 'What the session is for', placeholder: 'Optional, e.g. finish the retry work' });
  const base = h('input', { type: 'text', class: 'mp-input', 'aria-label': 'Compare the working tree against this revision',
    placeholder: 'Optional; default: the indexed commit' });
  const out = h('div', null, h('p', { class: 'sub', text: 'Nothing built yet. Building reads the working tree and the index; it changes neither.' }));
  const build = () => {
    const args = { budget: Number(budget.value) || 1500 };
    if (goal.value.trim()) args.goal = goal.value.trim();
    if (base.value.trim()) args.base = base.value.trim();
    out.replaceChildren(pending(call('handoff', args), 'the capsule', (a) => {
      if (a.failed) return emptyState(a);
      const c = a.handoff || {};
      const fact = (figure, label) => h('div', { class: 'fact' }, h('b', { text: String(figure) }), h('span', { text: label }));
      return withAside(h('div', null,
        h('div', { class: 'facts' },
          fact((c.changed_symbols || []).length, 'changed definitions'),
          fact((c.changed_files || []).length, 'changed files'),
          fact(`${c.estimated_tokens ?? '?'} / ${c.budget_tokens ?? args.budget}`, 'tokens used of the budget')),
        c.index_stale && h('p', { class: 'note caution', text: 'The index is older than the working tree. Re-index before handing over, or the next agent reads stale callers.' }),
        h('p', { class: 'sub', text: `Line mapping: ${c.line_mapping || 'unknown'}. Paste the capsule as the next session's first message.` }),
        copyable(a.summary || '')),
        limitsNote({ ...a, notes: [...(c.caveats || []), ...(a.notes || [])] }), askNote(a));
    }, build));
  };
  const form = h('form', { class: 'handoff-form', onsubmit: (e) => { e.preventDefault(); build(); } },
    h('label', null, 'Budget (tokens)', budget), h('label', null, 'Goal', goal), h('label', null, 'Base', base),
    h('button', { type: 'submit', class: 'btn' }, 'Build the capsule'));
  return h('section', { class: 'section', 'aria-label': 'Hand this session to the next agent' },
    h('h2', { text: 'Hand this session to the next agent' }),
    h('p', { class: 'sub', text: 'A capsule of this session: the definitions it changed, their callers, the tests to run and what the index could not map. The same tree and index give the same capsule.' }),
    form, out);
}
```

`pending` needs the retry to rebuild the capsule rather than redraw the page (a redraw would forget the form's values). Give `pending` a fourth parameter, passed through to `failure`; replace its definition with:

```js
function pending(promise, what, draw, retry) {
  const box = h('div', null, loading(`Reading ${what}`));
  promise.then((value) => box.replaceChildren(...[draw(value)].flat().filter(Boolean)))
    .catch((err) => box.replaceChildren(failure(what.charAt(0).toUpperCase() + what.slice(1), err, retry)));
  return box;
}
```

(`failure(what, err, retry = () => render())` is plan 3 Task 11's; `undefined` keeps its default.)

- [ ] **Step 4: CSS** (after `.brief-h`)

```css
.handoff-form { display: grid; grid-template-columns: 170px minmax(0, 1fr) minmax(0, 1fr) auto; gap: 12px; align-items: end; margin-top: 16px; }
.handoff-form label { display: flex; flex-direction: column; gap: 4px; font-size: 13px; color: var(--ink-2); }
.handoff-form .mp-input { margin-top: 0; }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/handoff.spec.ts specs/errors.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/handoff.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the Agents page builds the handoff capsule with a budget, goal and base, and copies it"
```

---

## Task 7: "Policy & CI" page (`policy`, `arch`, the declared rules)

**Files:**
- Create: `tests/portal/specs/policy.spec.ts`
- Modify: `internal/portal/assets/app.js` (new `policyView` and helpers before `function endpointsView`; `render()`; `COMMANDS`)
- Modify: `internal/portal/assets/index.html` (Health & Quality group)
- Modify: `internal/portal/assets/app.css`

Shapes (from `graphlume policy check --format json` and `arch --json --crossings`, as the report tools return them; Studio's `screens/rules/parse.js` reads the same): `policy` → `{evaluated[], violations[{rule, rule_id, severity, message, path, line, confidence, evidence[]}], base_rev, head_rev, errors, warnings, passed}`; `arch` → `{architecture_declared, components[{name, files, symbols}], crossings[{from, to, count, violation, weakest_confidence}], violations[{rule_id, severity, verdict, from_component, to_component, from_symbol, to_symbol, kind, confidence, file_path, line, detail}], unassigned_symbols, edges_considered, rules_evaluated, note}`. The rule explanations are `overview`'s `rules.policy` (`{policy, rules[{id, name, summary}], source}`, `internal/mcp/resources.go:91-94`); `policy explain` is not a report command (`internal/cli/reports.go`), so the page reads them from `overview`. On the fixture the policy fails with 3 errors from `no_new_cycles` and `architecture`, and `handlers → store` is a forbidden crossing.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/policy.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, showsTheUpgradeBanner, readsInBothThemes, answer } from '../fixtures/contract';

test('policy: the check, its violations, the architecture and the rules, as CI sees them', async ({ page }) => {
  await open(page, 'policy');
  const check = page.getByRole('region', { name: 'Policy check' });
  await expect(check.locator('.verdict')).toContainText(/^Failed for .+\.\.HEAD: \d+ errors?, \d+ warnings? from 2 rule types checked\.$/);
  await expect(check.locator('table tbody tr').filter({ hasText: 'handlers-never-touch-the-database' }).first()).toBeVisible();
  await expect(check.locator('.page-count')).toHaveText(/^Showing \d+ of \d+ violations$/);

  const arch = page.getByRole('region', { name: 'Architecture' });
  const crossing = arch.locator('table').first().locator('tbody tr').filter({ hasText: 'handlers' }).filter({ hasText: 'store' });
  await expect(crossing).toContainText('forbidden');
  await expect(arch.getByRole('link', { name: 'Show them on the map' })).toHaveAttribute('href', '#/map?arch=1');

  const rules = page.getByRole('region', { name: 'What each rule checks' });
  await expect(rules).toContainText('no_new_cycles');
  await expect(rules).toContainText('architecture');
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume policy check --format sarif --out policy.sarif' })).toBeVisible();
  await noHorizontalOverflow(page);
});

test('policy: a base revision is passed to the check and shown in the verdict', async ({ page }) => {
  await open(page, 'policy');
  await page.getByRole('searchbox', { name: 'Compare from this revision' }).fill('HEAD~3');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/policy\?base=HEAD~3/);
  await expect(page.getByRole('region', { name: 'Policy check' }).locator('.verdict')).toContainText('HEAD~3..HEAD');
});

test.describe('policy: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('no policy declared is said plainly, with the command that lists the rule types', async ({ page }) => {
    await answer(page, 'policy', { evaluated: [], violations: [], errors: 0, warnings: 0, passed: true });
    await answer(page, 'arch', { architecture_declared: false, note: 'No architecture: block in .graphlume.yml.' });
    await open(page, 'policy');
    await expect(page.getByRole('heading', { name: 'No policy is declared' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'No architecture is declared' })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: /^graphlume policy explain$/ }).first()).toBeVisible();
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'policy', 'policy', async () => {
      await expect(page.getByRole('region', { name: 'Policy check' }).locator('.verdict')).toBeVisible();
    });
  });
  test('an outdated index shows the one banner', async ({ page }) => { await showsTheUpgradeBanner(page, 'policy'); });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'policy', '.verdict'); });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/policy.spec.ts` → all fail: `#/policy` falls through to Home; no region "Policy check". `GOARCH=arm64 go test ./internal/portal/` still passes (nothing links to `#/policy` yet).

- [ ] **Step 3: JS**

Before `function endpointsView()` insert:

```js
/* Policy & CI: the rules this repository declares for itself (policy: and
   architecture: in .graphlume.yml), checked the way CI checks them, by the
   same commands. Read-only: nothing here gates or changes anything. */
function policyView({ base = '' } = {}) {
  const baseIn = h('input', { type: 'search', id: 'policy-base', value: base, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'Compare from this revision', placeholder: 'Base revision (default: origin/main, main or master)' });
  const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = baseIn.value.trim();
    location.hash = v ? `#/policy?base=${encodeURIComponent(v)}` : '#/policy';
  } }, baseIn);
  const args = base ? { base } : {};
  const section = (title, ...kids) => h('section', { class: 'section', 'aria-label': title }, h('h2', { text: title }), kids);
  return [
    h('h1', { class: 'page-title', text: 'Policy & CI' }),
    h('p', { class: 'lede', text: 'The rules this repository declares for itself, checked as CI checks them: against the change from a base revision, and the committed index.' }),
    form,
    section('Policy check', pending(ask('policy', args), 'the policy check', (a) => policyBody(a, args))),
    section('Architecture',
      h('p', { class: 'sub' }, 'Which declared components call which, and the calls a rule forbids. ', h('a', { href: '#/map?arch=1' }, 'Show them on the map')),
      pending(ask('arch', {}), 'the architecture', archBody)),
    section('What each rule checks', pending(ask('overview'), 'the declared rules', rulesBody)),
    section('Put it in CI',
      h('p', { class: 'sub', text: 'The same check as SARIF for GitHub code scanning. It exits 2 when an error-severity rule is broken.' }),
      copyable(`graphlume policy check${base ? ` --base ${base}` : ''} --format sarif --out policy.sarif`)),
  ];
}

const sevMark = (severity) => h('span', { class: `sev ${/^(error|high|critical)$/.test(severity) ? 'sev-bad' : 'sev-caution'}`, text: severity || 'error' });

function policyBody(a, args) {
  if (a.failed) return emptyState(a);
  const evaluated = a.evaluated || [];
  if (!evaluated.length) {
    return withAside(nothing('No policy is declared',
      'This repository has no policy: block in .graphlume.yml, so the check evaluated no rule. Every rule type, with an example block:',
      copyable('graphlume policy explain')), askNote(a));
  }
  const violations = a.violations || [];
  const range = `${a.base_rev || args.base || 'base'}..${a.head_rev || 'HEAD'}`;
  const errors = a.errors || 0;
  const warnings = a.warnings || 0;
  return withAside(h('div', null,
    h('p', { class: 'verdict' }, h('b', { text: a.passed === false ? 'Failed' : 'Passed' }),
      ` for ${range}: ${plural(errors, 'error')}, ${plural(warnings, 'warning')} from ${plural(evaluated.length, 'rule type')} checked.`),
    h('div', { class: 'metric-cards' },
      metric(errors, 'Errors', 'Fail the check (exit 2)', errors ? 'val-bad' : 'val-good'),
      metric(warnings, 'Warnings', 'Reported; do not fail', warnings ? 'val-caution' : 'val-good'),
      metric(evaluated.length, 'Rule types', evaluated.join(', '), 'val-accent')),
    violations.length
      ? clientPaged(violations, 'violations', (rows) => simpleTable(['Rule', 'Severity', 'Where', 'What', 'How sure'], rows.map((v) => [
        h('span', { class: 'tag', text: v.rule || '' }), sevMark(v.severity),
        v.path ? whereCell(v.path, v.line) : h('span', { class: 'muted', text: 'no single file' }),
        h('span', { class: 'why', text: v.message || '' }), tierMark(v.confidence)])))
      : h('p', { class: 'sub', text: `No rule is broken between ${range}.` })),
    limitsNote(a), askNote(a));
}

function archBody(a) {
  if (a.failed) return emptyState(a);
  if (!a.architecture_declared) {
    return withAside(nothing('No architecture is declared',
      a.note || 'Add an architecture: block to .graphlume.yml: components by path, and rules saying which may not call which.',
      copyable('graphlume policy explain')), askNote(a));
  }
  const comps = a.components || [];
  const crossings = a.crossings || [];
  const violations = a.violations || [];
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(comps.length, 'Components', comps.map((c) => c.name).join(', ')),
      metric(violations.length, 'Forbidden calls', `${plural(a.rules_evaluated || 0, 'rule')} checked`, violations.length ? 'val-bad' : 'val-good'),
      metric(a.unassigned_symbols ?? '—', 'Outside every component', 'Definitions no component includes')),
    h('h3', { class: 'brief-h', text: 'Calls between components' }),
    crossings.length
      ? clientPaged(crossings, 'crossings', (rows) => simpleTable(['From', 'To', 'Calls', 'Allowed', 'Weakest link'], rows.map((c) => [
        h('span', { class: 'name', text: c.from }), h('span', { class: 'name', text: c.to }), h('span', { text: String(c.count) }),
        h('span', { class: `sev ${c.violation ? 'sev-bad' : 'sev-good'}`, text: c.violation ? 'forbidden' : 'allowed' }),
        tierMark(c.weakest_confidence)])))
      : h('p', { class: 'sub', text: 'No component calls another.' }),
    violations.length && [h('h3', { class: 'brief-h', text: 'Forbidden calls' }),
      clientPaged(violations, 'forbidden calls', (rows) => simpleTable(['Rule', 'Call', 'Where', 'How sure'], rows.map((v) => [
        h('span', { class: 'tag', text: v.rule_id }),
        h('span', { class: 'why', text: `${v.from_symbol} (${v.from_component}) ${String(v.kind || 'reaches').toLowerCase()} ${v.to_symbol} (${v.to_component})` }),
        v.file_path ? whereCell(v.file_path, v.line) : '', tierMark(v.confidence)])))]),
    limitsNote(a), askNote(a));
}

function rulesBody(a) {
  if (a.failed) return emptyState(a);
  const p = (a.rules || {}).policy || {};
  const rules = p.rules || [];
  if (!rules.length) return nothing('No rule is configured', 'Every rule type, what it checks and an example block:', copyable('graphlume policy explain'));
  return h('div', null,
    h('ul', { class: 'rows' }, rules.map((r) => h('li', { class: 'plain-row' }, h('b', { text: r.name }), ' ', h('span', { class: 'why', text: r.summary })))),
    p.source && h('p', { class: 'sub', text: `Read from ${p.source}.` }));
}
```

In `render()`, after the `head === 'indexes'` line:

```js
  else if (head === 'policy') { nodes = policyView(params); section = 'policy'; title = 'Policy & CI'; }
```

In `COMMANDS`, after `['Blind spots', '#/blindspots'],` add `['Policy and CI checks', '#/policy'],`.

- [ ] **Step 4: Nav and CSS**

`index.html`, in the "Health &amp; Quality" group after the Invariants link:

```html
      <a href="#/policy" data-section="policy"><svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 11l3 3 8-8"/><path d="M20 12v7a2 2 0 01-2 2H6a2 2 0 01-2-2V5a2 2 0 012-2h9"/></svg><span class="n">Policy &amp; CI</span><span class="d">Rules, boundaries, gates</span></a>
```

`app.css`, after `.handoff-form .mp-input`:

```css
.sev { font: 600 12px var(--mono); white-space: nowrap; }
.sev-bad { color: var(--bad); }
.sev-caution { color: var(--caution); }
.sev-good { color: var(--good); }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/policy.spec.ts specs/dock.spec.ts specs/header.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css internal/portal/assets/index.html tests/portal/specs/policy.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: a Policy & CI page: the policy check, architecture crossings and the declared rules, as CI sees them"
```

Expected: `ok` (`TestEveryAddressThePageLinksToIsRouted` now sees `#/policy` routed; `#/map?arch=1` is the map route); all passed (the dock and header specs confirm the new nav item does not push the rail footer or the search).

---

## Task 8: Architecture overlay on the map

**Files:**
- Create: `tests/portal/specs/map-arch.spec.ts`
- Modify: `internal/portal/assets/map.js`: `mapView` (read `params.arch`), `drawBar` (checkbox), `load()` (mark before `setScene`), `drawNode` (stroke), `drawLegend` (row); new `markArchitecture`
- Modify: `internal/portal/assets/app.css` (after `.mp-box.mp-fill-low`)

- [ ] **Step 1: Failing spec**

`tests/portal/specs/map-arch.spec.ts`:

```ts
import { test, expect, open, toolCalls } from '../fixtures/portal';

test('map: the Architecture overlay outlines the boxes that hold a forbidden call', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'map?arch=1');
  await expect(page.getByRole('checkbox', { name: 'Architecture' })).toBeChecked();
  await expect(page.locator('.mp-legend')).toContainText(/\d+ calls? break the declared architecture/);
  await expect(page.locator('canvas.mp-canvas')).toHaveAttribute('data-arch-marked', /^[1-9]\d*$/);
  expect(calls.get('arch')).toBe(1);

  await page.getByRole('checkbox', { name: 'Architecture' }).uncheck();
  await expect(page.locator('.mp-legend')).not.toContainText('break the declared architecture');
  await expect(page.locator('canvas.mp-canvas')).toHaveAttribute('data-arch-marked', '0');
});

test('map: without the overlay the map does not ask arch', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'map');
  await expect(page.locator('.mp-legend li').first()).toBeVisible();
  expect(calls.get('arch')).toBeUndefined();
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/map-arch.spec.ts` → the first test fails: no checkbox named "Architecture".

- [ ] **Step 3: JS** (`map.js`)

In `mapView`, after `S.view = VIEWS.some(...) ...;` add:

```js
  if ('arch' in params) S.archOn = params.arch === '1';
```

In `drawBar`, after the `refs` label declaration add:

```js
  const arch = h('label', { class: 'mp-check', title: 'Outline the boxes holding a call the declared architecture forbids (the arch tool).' },
    h('input', { type: 'checkbox', checked: !!S.archOn, onchange: (e) => { S.archOn = e.target.checked; reload(); } }), 'Architecture');
```

and in `ui.bar.replaceChildren(...)` put `arch` after `refs`.

In `load()`, directly after `if (scene.redirect) { location.replace(hashFor(scene.redirect)); return; }` add:

```js
    if (S.archOn && S.view === 'map' && scene.nodes.length) {
      await markArchitecture(scene);
      if (seq !== loadSeq) return;
    }
    S.ui.canvas.dataset.archMarked = String(scene.archMarked || 0);
```

Add after `load()`:

```js
/* The architecture overlay. Boxes that hold a call the declared architecture
   forbids are outlined in the "bad" colour and the legend counts the calls.
   Which rule and which call are on the Policy & CI page; the map says where. */
async function markArchitecture(scene) {
  let a;
  try { a = await tool('arch', {}, 'calls the declared architecture forbids'); } catch (err) {
    scene.archNote = `The architecture could not be read: ${err.message}`;
    return;
  }
  if (!a.architecture_declared) { scene.archNote = 'No architecture is declared in .graphlume.yml'; return; }
  const files = (a.violations || []).map((v) => v.file_path).filter(Boolean);
  let marked = 0;
  for (const n of scene.nodes) {
    const k = String(n.id);
    n.arch = files.filter((f) => (isDir(k) ? f.startsWith(k) : f === k)).length;
    if (n.arch) marked++;
  }
  const v = (a.violations || []).length;
  scene.archMarked = marked;
  scene.archNote = `${v} call${v === 1 ? '' : 's'} break the declared architecture`;
}
```

In `drawNode`, the two lines

```js
  c.lineWidth = sel ? 2 : n.target ? 2.2 : 1.2;
  c.strokeStyle = n.weak ? tierCol(n.weak) : sel ? C.accent : n.target ? C.accent : C['line-strong'];
```

become

```js
  c.lineWidth = n.arch ? 2.6 : sel ? 2 : n.target ? 2.2 : 1.2;
  c.strokeStyle = n.arch ? C.bad : n.weak ? tierCol(n.weak) : sel ? C.accent : n.target ? C.accent : C['line-strong'];
```

(`C.bad` is read from `--bad` by `readTokens`, so both themes are covered.) In `drawLegend`, after `if (sc.kind === 'map') rows.push(...)`, add:

```js
    if (sc.archNote) rows.push(h('li', null, h('span', { class: 'mp-box mp-arch' }), sc.archNote));
```

- [ ] **Step 4: CSS** (after `.mp-box.mp-fill-low`)

```css
.mp-box.mp-arch { border: 2.5px solid var(--bad); }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/map-arch.spec.ts specs/dock.spec.ts specs/map-rail.spec.ts
cd ../.. && git add internal/portal/assets/map.js internal/portal/assets/app.css tests/portal/specs/map-arch.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: an Architecture overlay on the map outlines the boxes that hold a forbidden call"
```

---

## Task 9: Estate page

**Files:**
- Create: `tests/portal/specs/estate.spec.ts`
- Modify: `internal/portal/assets/app.js` (new `toolNames`, `estateView`, `estateMissing`, `estateBody`; `render()`; `COMMANDS`), `pagedInventory` (plan 3 Task 7: `onAnswer`)
- Modify: `internal/portal/assets/index.html` (Architecture group)

How the hub behaves without an estate (read in the code and checked on the fixture): `estate` registers only when an estate is configured (`internal/mcp/estate.go:68-77`); otherwise `POST /api/v1/tools/estate` is `404 {"error":{"code":"unknown_tool",...}}` and `GET /api/v1/tools` does not list it. A configured estate whose file cannot be read is absent the same way after Task 4, and `upkeep`'s `estate.error` says why. With an estate, `action: links | callers | impact` pages like every list tool (`page.total`, `next_offset`); `symbol` is `member:name`.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/estate.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes, answer } from '../fixtures/contract';

test('estate: links between the member repositories, counted', async ({ page }) => {
  await open(page, 'estate');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 links$/);
  const row = page.locator('#view table tbody tr').filter({ hasText: 'checkout-api:publish' });
  await expect(row).toHaveCount(1);
  await expect(row).toContainText('payments-core:Writer.WriteMessages');
  await noHorizontalOverflow(page);
});

test('estate: callers of a member\'s symbol from the other repositories', async ({ page }) => {
  await open(page, 'estate');
  await page.getByRole('button', { name: 'Callers from anywhere' }).click();
  await page.getByRole('searchbox', { name: 'Symbol as member:name' }).fill('payments-core:Gateway.Charge');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/action=callers&symbol=payments-core%3AGateway.Charge/);
  await expect(page.locator('#view table tbody tr').filter({ hasText: 'checkout-api:PaymentService.Capture' })).toHaveCount(1);
  await expect(page.locator('.page-count')).toHaveText(/^Showing \d+ of \d+ callers$/);
});

test.describe('estate: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  const noEstateTool = async (page: import('@playwright/test').Page) => {
    await page.route('**/api/v1/tools', (r) => r.fulfill({ status: 200, contentType: 'application/json',
      body: JSON.stringify({ profile: 'full', total_estimated_tokens: 0, tools: [{ name: 'overview' }, { name: 'upkeep' }] }) }));
  };

  test('no estate configured: how to set one up', async ({ page }) => {
    await noEstateTool(page);
    await answer(page, 'upkeep', { estate: { configured: false, members: 0 } });
    await open(page, 'estate');
    await expect(page.getByRole('heading', { name: /^No estate is configured for / })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: /^estate: estate\.yml$/ })).toBeVisible();
    await expect(page.locator('.cmd code').filter({ hasText: 'graphlume ui stop && graphlume ui' })).toBeVisible();
  });

  test('an estate file that cannot be read: the reason, not a blank page', async ({ page }) => {
    await noEstateTool(page);
    await answer(page, 'upkeep', { estate: { configured: true, file: 'estate.yml', members: 0,
      error: "multirepo: estate.yml lists no members under 'members:'" } });
    await open(page, 'estate');
    await expect(page.getByRole('heading', { name: 'The estate file could not be read' })).toBeVisible();
    await expect(page.getByText('lists no members')).toBeVisible();
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'estate', 'estate', async () => {
      await expect(page.locator('.page-count')).toHaveText(/^Showing \d+ of \d+ links$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'estate', '.page-count'); });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/estate.spec.ts` → all fail: `#/estate` falls through to Home.

- [ ] **Step 3: `pagedInventory` reports its fresh answers**

In plan 3's `pagedInventory`, change the parameter list to `function pagedInventory({ tool, noun, controls, filterArgs, head, row, onAnswer })` and, directly after `if (mine !== asking) return; // a newer filter was asked for; its answer draws`, add:

```js
      if (fresh && onAnswer) onAnswer(a);
```

(Task 15 uses it for the Config page's cards.)

- [ ] **Step 4: JS**

Before `function endpointsView()` insert:

```js
/* The names of the tools this project's server registers, asked once per page
   load. A page whose tool is conditional (estate) asks before it calls. */
let toolNamesAsked = null;
function toolNames() {
  if (!toolNamesAsked) {
    toolNamesAsked = fetch(`${API}/tools`, { headers: { Accept: 'application/json' } })
      .then((r) => { if (!r.ok) throw new Error(`The server answered ${r.status}.`); return r.json(); })
      .then((b) => new Set((b.tools || []).map((t) => t.name)))
      .catch((err) => { toolNamesAsked = null; throw err; });
  }
  return toolNamesAsked;
}

/* The estate: repositories read together, each from its own index (estate:
   in .graphlume.yml). The estate tool exists only when one is configured and
   readable; without it the page says how to set one up, or why the file
   could not be read (upkeep reads it). */
function estateView({ action = 'links', symbol = '' } = {}) {
  const body = h('div', null, loading('Looking for an estate'));
  toolNames().then((names) => {
    if (names.has('estate')) { body.replaceChildren(...estateBody(action, symbol)); return null; }
    return ask('upkeep').then((u) => body.replaceChildren(estateMissing(u.estate || {})));
  }).catch((err) => body.replaceChildren(failure('The estate', err)));
  return [
    h('h1', { class: 'page-title', text: 'Estate' }),
    h('p', { class: 'lede', text: 'Several repositories read together: calls from one into another, tables more than one of them touches, and who calls a function from outside its own repository.' }),
    body,
  ];
}

function estateMissing(e) {
  if (e.configured && e.error) {
    return h('div', { class: 'state bad' },
      h('h2', { text: 'The estate file could not be read' }),
      h('p', { text: e.error }),
      h('p', { text: 'Fix the file, then restart the portal so it reads it again:' }),
      copyable('graphlume ui stop && graphlume ui'));
  }
  return nothing(`No estate is configured for ${hub.current || $('#project').textContent}`,
    'An estate lists the repositories to read together, each by the path of its index. Write one in this repository, for example estate.yml:',
    copyable('members:\n  - name: payments\n    index: ../payments/.graphlume/index.db\n  - name: ledger\n    index: ../ledger/.graphlume/index.db'),
    'Name it in .graphlume.yml, then restart the portal:',
    copyable('estate: estate.yml'),
    copyable('graphlume ui stop && graphlume ui'));
}

const ESTATE_ACTIONS = [['links', 'Links between repositories'], ['callers', 'Callers from anywhere'], ['impact', 'What depends on it']];
function estateBody(action, symbol) {
  const go = (next) => { location.hash = withQuery('#/estate', next); };
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'What to ask the estate' },
    ESTATE_ACTIONS.map(([id, label]) => h('button', {
      type: 'button', 'aria-pressed': String(action === id), onclick: () => go({ action: id === 'links' ? '' : id, symbol }),
    }, label)));
  const cellOf = (i) => h('td', null, h('span', { class: 'name', text: i.name || '' }), i.path ? whereCell(i.path, i.line) : '');
  if (action === 'links') {
    const floor = h('select', { 'aria-label': 'Lowest confidence', class: 'inv-method' },
      [['', 'Every row'], ['high', `≥ ${TIERS.high.label}`], ['exact', 'Proven only']].map(([v, t]) => h('option', { value: v, text: t })));
    return [seg, ...pagedInventory({
      tool: 'estate', noun: 'links', controls: [floor],
      filterArgs: () => ({ action: 'links', ...(floor.value ? { min_confidence: floor.value } : {}) }),
      head: [h('thead', null, h('tr', null, ['From', 'To', 'How sure', 'Why'].map((c) => h('th', { text: c }))))],
      row: (i) => h('tr', { class: 'row-52' }, cellOf(i),
        h('td', null, h('span', { class: 'name', text: String(i.fqn || '').split(' -> ').pop() || kindWord(i.kind) })),
        h('td', null, tierMark(i.confidence)),
        h('td', null, h('span', { class: 'why', text: i.why || '' }))),
    })];
  }
  const input = h('input', { type: 'search', class: 'mp-input', value: symbol, 'aria-label': 'Symbol as member:name',
    placeholder: 'member:name, for example payments-core:Gateway.Charge' });
  const form = h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = input.value.trim();
    if (v) go({ action, symbol: v });
  } }, input, h('button', { type: 'submit', class: 'top-action-btn', text: 'Ask' }));
  if (!symbol) return [seg, form, nothing('Name a symbol', 'Write it as member:name, with the member as the estate file names it.')];
  return [seg, form, ...pagedInventory({
    tool: 'estate', noun: action === 'callers' ? 'callers' : 'dependants', controls: [],
    filterArgs: () => ({ action, symbol }),
    head: [h('thead', null, h('tr', null, ['Name', 'How sure', 'Why'].map((c) => h('th', { text: c }))))],
    row: (i) => h('tr', { class: 'row-52' }, cellOf(i), h('td', null, tierMark(i.confidence)), h('td', null, h('span', { class: 'why', text: i.why || '' }))),
  })];
}
```

In `render()`, after the `policy` line: `else if (head === 'estate') { nodes = estateView(params); section = 'estate'; title = 'Estate'; }`. In `COMMANDS`, after `['Explore routes and tables', '#/explore'],` add `['Estate: repositories read together', '#/estate'],`.

- [ ] **Step 5: Nav**

`index.html`, Architecture group, after the Deep Explorer link:

```html
      <a href="#/estate" data-section="estate"><svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="7" height="7" rx="1.5"/><rect x="14" y="4" width="7" height="7" rx="1.5"/><rect x="8.5" y="14" width="7" height="7" rx="1.5"/><path d="M10 7.5h4M7.5 11l2.5 3M16.5 11l-2.5 3"/></svg><span class="n">Estate</span><span class="d">Repositories together</span></a>
```

- [ ] **Step 6: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/estate.spec.ts specs/inventory-paging.spec.ts specs/dock.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/index.html tests/portal/specs/estate.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: an Estate page: links, callers and dependants across repositories, and how to set one up"
```

---

## Task 10: Dependencies page (`deps`, `vulns`, `licenses`, `sbom`)

**Files:**
- Create: `tests/portal/specs/deps.spec.ts`
- Modify: `internal/portal/assets/app.js` (new `depsView` and panels before `function endpointsView`; `render()`; `COMMANDS`)
- Modify: `internal/portal/assets/index.html` (Surface Inventory group)

Shapes (checked on the fixture): `deps` → `{dependencies[{SymbolID, Name, Ecosystem, Version, Scope, Manifest, Line, Indirect, Importers}]}`: `registry.DependencyUsage` has no JSON tags (`internal/registry/configdeps.go:395`), and plan 2 Task 11 does not change it, so the keys are capitalised. `vulns` without advisories → `{checked: false, declared_dependencies, how_to_obtain_advisories[], advisory_data}`; with them → `supplychain.Report` (`summary{affected, not_affected, referenced, ...}`, `findings[{advisory, aliases, summary, severity, package{name, version, ecosystem, manifest, line}, status, reason, fixed_in[], reachability{state}}]`, `caveats[]`). `licenses` → `{total, summary{by_category, by_source}, dependencies[{name, version, ecosystem, license, source, path, category, reason}], note}`. `sbom` → a CycloneDX 1.5 document (`specVersion`, `components[{name, version, purl}]`). The fixture declares 11 dependencies and has no advisories.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/deps.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes, answer } from '../fixtures/contract';

test('deps: declared dependencies, counted, with how many files import each', async ({ page }) => {
  await open(page, 'deps');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 dependencies$/);
  await expect(page.locator('#view table tbody tr').filter({ hasText: '@types/lodash' })).toHaveCount(1);
  await page.getByRole('checkbox', { name: 'Only the ones no indexed file imports' }).check();
  const imported = await page.locator('#view table tbody tr td:last-child').allTextContents();
  expect(imported.length).toBeGreaterThan(0);
  expect(imported.every((t) => t.trim() === '0 files')).toBe(true);
  await noHorizontalOverflow(page);
});

test('deps: without advisories the check says nothing was checked, and how to supply them', async ({ page }) => {
  await open(page, 'deps?tab=vulns');
  await expect(page.getByRole('heading', { name: 'No advisories were given, so nothing was checked' })).toBeVisible();
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume vulns --advisories' })).toBeVisible();
});

test('deps: licences and the SBOM', async ({ page }) => {
  await open(page, 'deps?tab=licences');
  await expect(page.locator('.page-count')).toHaveText(/^Showing (\d+) of \1 licences$/);
  await open(page, 'deps?tab=sbom');
  await expect(page.getByText(/^CycloneDX 1\.\d+: \d+ components?\./)).toBeVisible();
  await expect(page.locator('.cmd code').filter({ hasText: 'graphlume sbom > sbom.cdx.json' })).toBeVisible();
});

test.describe('deps: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('a checked advisory set lists the affected packages and whether they are used', async ({ page }) => {
    await answer(page, 'vulns', {
      checked: true,
      summary: { affected: 1, not_affected: 2, referenced: 0 },
      findings: [{ advisory: 'GHSA-29mw-wpgm-hmr9', severity: 'HIGH', package: { name: 'lodash', version: '4.17.20', ecosystem: 'npm',
        manifest: 'apps/billing-web/package.json', line: 12 }, status: 'affected', reason: '4.17.20 < 4.17.21', fixed_in: ['4.17.21'],
        reachability: { state: 'not_imported' } }],
      caveats: ['Advisories you did not supply were not checked.'],
    });
    await open(page, 'deps?tab=vulns');
    const row = page.locator('#view table tbody tr').filter({ hasText: 'GHSA-29mw-wpgm-hmr9' });
    await expect(row).toContainText('lodash 4.17.20');
    await expect(row).toContainText('4.17.21');
    await expect(row).toContainText('not imported');
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'deps', 'deps', async () => {
      await expect(page.locator('.page-count')).toHaveText(/dependencies$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'deps', '.page-count'); });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/deps.spec.ts` → all fail: `#/deps` falls through to Home.

- [ ] **Step 3: JS**

Before `function endpointsView()` insert:

```js
/* Dependencies: what the manifests declare and how much of it is imported,
   checked against advisories the reader supplies (nothing is downloaded),
   their licences from files on this machine, and the SBOM. Each tab is one
   report tool, asked when its tab is open. */
function depsView(params) {
  const declared = ask('deps');
  const tabs = [
    { id: 'declared', label: 'Declared', lede: 'Every dependency a manifest declares, with how many indexed files import it.',
      count: declared.then((a) => (a.dependencies || []).length), panel: () => pending(declared, 'the declared dependencies', declaredPanel) },
    { id: 'vulns', label: 'Advisories', lede: 'Declared dependencies checked against OSV advisories you supply. Nothing is downloaded.',
      count: null, panel: () => vulnsPanel(params.advisories || '') },
    { id: 'licences', label: 'Licences', lede: 'The licence of each dependency, read from files already on this machine.',
      count: null, panel: () => pending(ask('licenses'), 'the licences', licencesPanel) },
    { id: 'sbom', label: 'SBOM', lede: 'A CycloneDX bill of materials of the declared dependencies.',
      count: null, panel: () => pending(ask('sbom'), 'the bill of materials', sbomPanel) },
  ];
  return [
    h('h1', { class: 'page-title', text: 'Dependencies' }),
    h('p', { class: 'lede', text: 'What this repository depends on, what it actually imports, what advisories say about it and under which licences.' }),
    ...tabbed('#/deps', params, tabs, 'Dependency views'),
  ];
}

function declaredPanel(a) {
  if (a.failed) return emptyState(a);
  const all = a.dependencies || [];
  if (!all.length) return withAside(nothing('No dependency manifest is indexed', a.summary || 'go.mod, package.json, pom.xml, build.gradle, requirements.txt, pyproject.toml and Cargo.toml are read.'), askNote(a));
  const notImported = (d) => !d.Indirect && d.Importers === 0;
  const unused = h('input', { type: 'checkbox' });
  const box = h('div');
  const draw = () => {
    const rows = unused.checked ? all.filter(notImported) : all;
    box.replaceChildren(clientPaged(rows, 'dependencies', (page) => simpleTable(
      ['Package', 'Version', 'Ecosystem', 'Scope', 'Declared in', 'Imported by'], page.map((d) => [
        h('span', { class: 'name', text: d.Name }), h('span', { text: d.Version || '—' }), h('span', { class: 'tag', text: d.Ecosystem }),
        h('span', { text: d.Scope || '—' }), d.Manifest ? whereCell(d.Manifest, d.Line) : '',
        h('span', { class: 'why', text: d.Indirect ? 'indirect (the manifest says so)' : plural(d.Importers, 'file') })]))));
  };
  unused.addEventListener('change', draw);
  draw();
  const runtime = all.filter((d) => d.Scope === 'runtime').length;
  const idle = all.filter(notImported).length;
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(all.length, 'Declared', 'In every manifest the index read'),
      metric(runtime, 'Runtime', `${all.length - runtime} for development or tests`),
      metric(idle, 'Not imported', 'No indexed file imports them', idle ? 'val-caution' : 'val-good')),
    h('label', { class: 'mp-check' }, unused, 'Only the ones no indexed file imports'), box),
    limitsNote(a), askNote(a));
}

function vulnsPanel(advisories) {
  const input = h('input', { type: 'search', class: 'mp-input', value: advisories, 'aria-label': 'Advisory files in this repository',
    placeholder: 'security/osv.json, or a directory of OSV files' });
  const form = h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    location.hash = withQuery('#/deps', { tab: 'vulns', advisories: input.value.trim() });
  } }, input, h('button', { type: 'submit', class: 'top-action-btn', text: 'Check' }));
  const paths = advisories.split(',').map((s) => s.trim()).filter(Boolean);
  return h('div', null, form, pending(ask('vulns', paths.length ? { advisories: paths } : {}), 'the advisory check', vulnsBody));
}

const REACH_WORDS = {
  referenced: 'used: a symbol it names is referenced', imported_symbol_use_unknown: 'imported; use not known',
  import_use_unknown: 'not known', not_imported: 'not imported',
};
function vulnsBody(a) {
  if (a.failed) return emptyState(a);
  if (a.checked === false) {
    return withAside(nothing('No advisories were given, so nothing was checked',
      `${plural(a.declared_dependencies || 0, 'declared dependency', 'declared dependencies')} would be. This is not a clean result.`,
      ...(a.how_to_obtain_advisories || []),
      copyable('graphlume vulns --advisories security/osv.json')), askNote(a));
  }
  const findings = a.findings || [];
  const s = a.summary || {};
  const affected = s.affected ?? findings.length;
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(affected, 'Affected', 'Declared versions an advisory covers', affected ? 'val-bad' : 'val-good'),
      metric(s.referenced ?? 0, 'Used', 'A symbol the advisory names is referenced'),
      metric(s.not_affected ?? 0, 'Not affected', 'Compared and cleared')),
    findings.length
      ? clientPaged(findings, 'findings', (rows) => simpleTable(['Advisory', 'Package', 'Declared in', 'Fixed in', 'Used here'], rows.map((f) => {
        const p = f.package || {};
        return [h('span', { class: 'name', text: [f.advisory, f.severity].filter(Boolean).join(' · ') }),
          h('span', { class: 'name', text: `${p.name || ''} ${p.version || ''}`.trim() }),
          p.manifest ? whereCell(p.manifest, p.line) : '',
          h('span', { class: 'why', text: (f.fixed_in || []).join(', ') || 'no fix listed' }),
          h('span', { class: 'why', text: REACH_WORDS[(f.reachability || {}).state] || 'not known' })];
      })))
      : nothing('No declared dependency is affected', 'By the advisories given. An advisory you did not supply was not checked.')),
    limitsNote({ ...a, notes: [...(a.caveats || []), ...(a.notes || [])] }), askNote(a));
}

function licencesPanel(a) {
  if (a.failed) return emptyState(a);
  const rows = a.dependencies || [];
  if (!rows.length) return withAside(nothing('No dependency manifest is indexed', 'So there are no licences to report.'), askNote(a));
  const cat = (a.summary || {}).by_category || {};
  const copyleft = (cat.weak_copyleft || 0) + (cat.strong_copyleft || 0);
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(cat.permissive || 0, 'Permissive'),
      metric(copyleft, 'Copyleft', `${cat.strong_copyleft || 0} strong`, cat.strong_copyleft ? 'val-caution' : 'val-ink'),
      metric(cat.unknown || 0, 'Unknown', 'No licence found on this machine', cat.unknown ? 'val-caution' : 'val-good')),
    clientPaged(rows, 'licences', (page) => simpleTable(['Package', 'Licence', 'Category', 'Found in'], page.map((d) => [
      h('span', { class: 'name', text: `${d.name} ${d.version || ''}`.trim() }), h('span', { text: d.license }),
      h('span', { class: 'tag', text: String(d.category || '').replace('_', ' ') }),
      h('span', { class: 'why', text: d.source === 'unknown' ? (d.reason || 'not found') : [d.source, d.path].filter(Boolean).join(': ') })])))),
    limitsNote({ ...a, notes: [a.note].filter(Boolean) }), askNote(a));
}

function sbomPanel(a) {
  if (a.failed) return emptyState(a);
  const comps = a.components || [];
  if (!comps.length) return withAside(nothing('The SBOM lists no component', 'The index holds no declared dependency.'), askNote(a));
  return withAside(h('div', null,
    h('p', { class: 'sub', text: `CycloneDX ${a.specVersion || ''}: ${plural(comps.length, 'component')}. Packages only a lockfile names are not listed.` }),
    clientPaged(comps, 'components', (page) => simpleTable(['Component', 'Version', 'Package URL'], page.map((c) => [
      h('span', { class: 'name', text: c.name }), h('span', { text: c.version || '—' }), h('span', { class: 'where', text: c.purl || '' })]))),
    h('p', { class: 'sub', text: 'Write the whole document to a file:' }), copyable('graphlume sbom > sbom.cdx.json')),
    askNote(a));
}
```

In `render()`: `else if (head === 'deps') { nodes = depsView(params); section = 'deps'; title = 'Dependencies'; }`. In `COMMANDS`, after `['Events and topics', '#/events'],` add `['Dependencies, advisories and licences', '#/deps'],`.

- [ ] **Step 4: Nav**

`index.html`, Surface Inventory group, after the Config &amp; Infra link:

```html
      <a href="#/deps" data-section="deps"><svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 8l-9-5-9 5 9 5 9-5z"/><path d="M3 8v8l9 5 9-5V8M12 13v8"/></svg><span class="n">Dependencies</span><span class="d">Packages, advisories, licences</span></a>
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/deps.spec.ts specs/dock.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/index.html tests/portal/specs/deps.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: a Dependencies page: declared and imported packages, advisories you supply, licences and the SBOM"
```

---
## Task 11: Index Health: what changed between runs (`rundiff`)

**Files:**
- Create: `tests/portal/specs/rundiff.spec.ts`
- Modify: `internal/portal/assets/app.js` (`doctorView`; new `runsSection`, `runDiffBody` after it)
- Modify: `internal/portal/assets/app.css`

The run list comes from the `graph` tool, the read-only SQL the Index Health page already uses for parse gaps (`SELECT ... FROM index_runs`, the same four columns `listRuns` reads in `internal/cli/diff.go:330`). With one run (the normal case) the section says so and gives the cross-index command; with two or more it asks `rundiff`.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/rundiff.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';
import { answer } from '../fixtures/contract';

const RUNS = 'FROM index_runs ORDER BY id';

test('runs: an index with one run says there is nothing inside it to compare, and how to compare two commits', async ({ page }) => {
  await open(page, 'doctor');
  const sec = page.getByRole('region', { name: 'What changed between runs' });
  await expect(sec.getByRole('heading', { name: /^This index holds one run \(run \d+/ })).toBeVisible();
  await expect(sec.locator('.cmd code')).toContainText('graphlume diff --from-index ../at-base/.graphlume/index.db');
});

test.describe('runs: with two runs', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test.beforeEach(async ({ page }) => {
    await page.route('**/api/v1/tools/graph', async (r) => {
      const body = r.request().postDataJSON() as { query?: string };
      if (!String(body.query || '').includes(RUNS)) return r.continue();
      return r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
        tool: 'graph', is_error: false, result: {},
        text: '| id | rev | status | committed |\n|---|---|---|---|\n| 3 | 8f3c1abe | ready | 0 |\n| 4 | a19d7e0c | ready | 1 |\n',
      }) });
    });
  });

  test('the newest earlier run is compared with the committed one', async ({ page }) => {
    await answer(page, 'rundiff', {
      base: { run_id: 3 }, head: { run_id: 4 },
      symbols: [{ change: 'symbol_added', key: { path: 'a.go', fqn: 'a.New', kind: 'function' },
        to: { path: 'a.go', fqn: 'a.New', kind: 'function', name: 'New', start: { line: 3, col: 1 }, end: { line: 9, col: 1 } } }],
      edges: [{ change: 'edge_added' }, { change: 'edge_removed' }], caveats: { comparable: true },
    });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec.getByRole('combobox', { name: 'Compare from run' })).toHaveValue('3');
    await expect(sec.locator('.metric-card').filter({ hasText: 'Relationships' })).toContainText('2');
    const row = sec.locator('table tbody tr').filter({ hasText: 'New' });
    await expect(row).toContainText('added');
    await expect(row).toContainText('a.go:3');
  });

  test('runs that are not comparable say so before the rows', async ({ page }) => {
    await answer(page, 'rundiff', { base: { run_id: 3 }, head: { run_id: 4 }, caveats: { comparable: false, notes: ['run 3 is degraded'] } });
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec).toContainText('not fully comparable');
    await expect(sec.getByRole('heading', { name: 'No definition changed' })).toBeVisible();
  });

  // The run list is mocked and the fixture holds no run 3, so the real tool
  // would refuse; one route answers 500 first and the mocked comparison after.
  test('a 500 from rundiff offers Retry, and Retry asks again', async ({ page }) => {
    let fail = true;
    await page.route('**/api/v1/tools/rundiff', (r) => (fail
      ? r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' })
      : r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
        tool: 'rundiff', text: '', is_error: false, result: { base: { run_id: 3 }, head: { run_id: 4 }, caveats: { comparable: true } },
      }) })));
    await open(page, 'doctor');
    const sec = page.getByRole('region', { name: 'What changed between runs' });
    await expect(sec.locator('.state.bad')).toContainText('could not be loaded');
    fail = false;
    await sec.getByRole('button', { name: 'Retry' }).click();
    await expect(sec.locator('.metric-card').first()).toBeVisible();
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/rundiff.spec.ts` → all fail: no region "What changed between runs".

- [ ] **Step 3: JS**

In `doctorView`'s returned array, after the `liveSection('How complete the index is', ...)` entry, add `runsSection(),`. After `doctorView` add:

```js
/* What changed between two runs of this index (rundiff). One index usually
   holds one run: each re-index replaces the last, and an incremental update
   rewrites its run in place. Then there is nothing inside it to compare, and
   the section gives the command that compares two index files. */
const RUN_LIST = "SELECT id, COALESCE(git_revision,'') AS rev, status, committed FROM index_runs ORDER BY id";
function runsSection() {
  return h('section', { class: 'section', 'aria-label': 'What changed between runs' },
    h('h2', { text: 'What changed between runs' }),
    h('p', { class: 'sub', text: 'Facts, not lines: definitions added, removed or moved; relationships added, removed or re-graded; routes and tables.' }),
    pending(ask('graph', { query: RUN_LIST, limit: 50 }), 'the indexed runs', (g) => {
      const runs = parseTable(g.text || '').filter((r) => r.id);
      const committed = runs.find((r) => r.committed === '1') || runs[runs.length - 1];
      if (runs.length < 2) {
        const at = committed ? ` (run ${committed.id}${committed.rev ? ` at ${committed.rev.slice(0, 7)}` : ''})` : '';
        return nothing(`This index holds one run${at}`,
          'Each re-index replaces the run before it, so there is no earlier run inside this index. To compare two commits, index the other one in its own worktree and compare the two index files:',
          copyable(`git worktree add ../at-base main && (cd ../at-base && graphlume init && graphlume index)\ngraphlume diff --from-index ../at-base/.graphlume/index.db --from $(git -C ../at-base rev-parse HEAD) --to ${committed ? committed.id : 1}`));
      }
      const older = runs.filter((r) => r !== committed);
      const pick = h('select', { class: 'inv-method', 'aria-label': 'Compare from run' },
        older.map((r) => h('option', { value: r.id, text: `run ${r.id}${r.rev ? ` · ${r.rev.slice(0, 7)}` : ''} · ${r.status}` })));
      pick.value = older[older.length - 1].id;
      const out = h('div');
      const show = () => out.replaceChildren(pending(ask('rundiff', { from: pick.value, to: committed.id }), 'the comparison', runDiffBody, show));
      pick.addEventListener('change', show);
      show();
      return h('div', null, h('label', { class: 'inline-label' }, `Compare run ${committed.id} with `, pick), out);
    }));
}

const CHANGE_WORDS = {
  symbol_added: 'added', symbol_removed: 'removed', symbol_moved: 'moved', symbol_orphaned: 'lost its last caller',
  edge_added: 'added', edge_removed: 'removed', edge_confidence_changed: 're-graded',
  endpoint_added: 'added', endpoint_removed: 'removed', endpoint_handler_changed: 'handler changed',
  table_access_added: 'gained access', table_access_removed: 'lost access', table_access_changed: 'access changed',
};
function runDiffBody(a) {
  if (a.failed) return emptyState(a);
  const syms = a.symbols || [];
  const caveats = a.caveats || {};
  const notes = [...(caveats.notes || []),
    ...(a.truncations || []).map((t) => `${t.section}: ${t.shown} of ${t.total} shown, ordered by ${t.ordered_by}.`)];
  if (!caveats.comparable) notes.unshift('NOT VISIBLE: the two runs are not fully comparable, so an absence may be an indexing gap rather than a deletion.');
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(syms.length, 'Definitions', 'added, removed or moved'),
      metric((a.edges || []).length, 'Relationships', 'added, removed or re-graded'),
      metric((a.endpoints || []).length, 'Routes', 'added, removed or re-bound'),
      metric((a.tables || []).length, 'Tables', 'readers or writers changed')),
    syms.length
      ? clientPaged(syms, 'definition changes', (rows) => simpleTable(['Change', 'Definition', 'Where'], rows.map((c) => {
        const f = c.to || c.from || {};
        const line = f.start && f.start.line;
        return [h('span', { class: 'tag', text: CHANGE_WORDS[c.change] || c.change }),
          f.name ? symbolLink(f.name, f.path, line) : h('span', { class: 'name', text: (c.key || {}).fqn || '' }),
          f.path ? whereCell(f.path, line) : ''];
      })))
      : nothing('No definition changed')),
    limitsNote({ ...a, notes }), askNote(a));
}
```

- [ ] **Step 4: CSS** (after `.sev-good`)

```css
.inline-label { display: inline-flex; align-items: center; gap: 8px; margin-top: 12px; font-size: 13.5px; color: var(--ink-2); }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/rundiff.spec.ts specs/requests.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/rundiff.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: Index Health says what changed between runs, or that the index holds one and how to compare two"
```

---

## Task 12: Symbol page: an "Owners" tab (`owners`, `busfactor`)

**Files:**
- Create: `tests/portal/specs/owners.spec.ts`
- Modify: `internal/portal/assets/app.js`: `SYMBOL_TABS`, `symbolView` (the symbol lookup kept as a promise; lazy tabs; the panel draws owners); new `ownersPanel`

`owners` takes `{symbol, path, line, limit, months}` and answers `items` of `kind: "person"` (name, a file they changed, `why`), and `history_window` (`months`, `since`, `from`, `to`, `commits`, `covered`, `partial`) (`internal/mcp/owners.go:30-35`, `knowledge.go:159`). No address is ever in the answer. `busfactor` takes `{path, files, min_commits, limit}`; with `path` set to the definition's file, `files: true` and `min_commits: 1` it answers that file's row (`why`: `bus factor N: ...`). `owners` walks the blast radius and reads git history, so the tab is lazy: it is asked when opened, not on every symbol page.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/owners.spec.ts`:

```ts
import { test, expect, open, toolCalls, SYM } from '../fixtures/portal';
import { failsThenRetries } from '../fixtures/contract';

test('owners: the tab names who changed what a change reaches, and the bus factor of its file', async ({ page }) => {
  await open(page, `s/${SYM}?tab=owners`);
  const panel = page.locator('#tabpanel');
  await expect(panel.locator('table tbody tr').first()).toBeVisible();
  await expect(panel.locator('table')).toContainText('J. Okafor');
  await expect(panel.getByText(/From \d+ commits? between \d{4}-\d{2}-\d{2} and \d{4}-\d{2}-\d{2}\./)).toBeVisible();
  await expect(panel.getByRole('heading', { name: 'Bus factor of its file' })).toBeVisible();
  await expect(panel.getByText(/json\.go: bus factor \d+/)).toBeVisible();
  await expect(panel).not.toContainText('@');
});

test('owners: the symbol page asks owners only when the tab is opened', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  expect(calls.get('owners')).toBeUndefined();
  await page.getByRole('tab', { name: /^Owners/ }).click();
  await expect(page.locator('#tabpanel table')).toContainText('J. Okafor');
  expect(calls.get('owners')).toBe(1);
});

test.describe('owners: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, `s/${SYM}?tab=owners`, 'owners', async () => {
      await expect(page.locator('#tabpanel table')).toContainText('J. Okafor');
    });
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/owners.spec.ts` → all fail: no "Owners" tab (`?tab=owners` falls back to Callers).

- [ ] **Step 3: JS**

`SYMBOL_TABS`, after the `types` entry, add:

```js
  { id: 'owners', label: 'Owners', tool: 'owners', arg: 'symbol', lazy: true, lede: 'Who has recently changed the code a change to it reaches, and how many people hold its own file. Names only, never addresses.' },
```

In `symbolView`:

1. Replace `call('symbol', { name }).then((a) => {` with:

```js
  const looked = call('symbol', { name });
  const defined = looked.then((a) => {
    const inPath = (a.items || []).filter((i) => !path || (i.path || '').includes(path));
    return inPath.find((i) => !line || String(i.line) === String(line)) || inPath[0] || (a.items || [])[0] || null;
  }).catch(() => null);
  looked.then((a) => {
```

(the rest of that block is unchanged).

2. `for (const t of SYMBOL_TABS) cache.set(t.id, preload(t));` becomes `for (const t of SYMBOL_TABS) if (!t.lazy) cache.set(t.id, preload(t));`.

3. In the count loop, the first line `for (const t of SYMBOL_TABS) {` is followed by `if (!cache.has(t.id)) continue;`.

4. The panel load (after plan 3 Task 10):

```js
  (level ? call(spec.tool, args) : cache.get(spec.id))
    .then((a) => { panel.lastChild.replaceWith(answerBlock(a)); })
```

becomes

```js
  (level || !cache.has(spec.id) ? call(spec.tool, args) : cache.get(spec.id))
    .then((a) => { panel.lastChild.replaceWith(spec.id === 'owners' ? ownersPanel(a, defined) : answerBlock(a)); })
```

After `symbolView` add:

```js
/* Owners: the people owners names (who changed what a change here reaches)
   and the bus factor of the definition's own file (busfactor). */
function ownersPanel(a, defined) {
  if (a.failed || !(a.items || []).length) return answerBlock(a);
  const w = a.history_window || {};
  const window = w.commits
    ? `From ${plural(w.commits, 'commit')}${w.from ? ` between ${w.from} and ${w.to}` : ''}${w.partial ? ', where the history was cut short' : ''}.`
    : '';
  const bus = h('div', { class: 'note' }, h('h3', { text: 'Bus factor of its file' }), h('p', { class: 'busy', text: 'Reading the history of its file' }));
  defined.then((def) => {
    if (!def || !def.path) { bus.lastChild.replaceWith(h('p', { text: 'The definition was not found, so its file could not be measured.' })); return null; }
    return ask('busfactor', { path: def.path, files: true, min_commits: 1, limit: 1 }).then((b) => {
      const row = (b.items || [])[0];
      bus.lastChild.replaceWith(h('p', { text: row ? `${def.path}: ${row.why}` : `${def.path} has too few commits to measure.` }));
    });
  }).catch((err) => bus.lastChild.replaceWith(h('p', { text: `Its file could not be measured: ${err.message}` })));
  return h('div', { class: 'with-aside' },
    h('div', null, h('p', { class: 'sub', text: `${foundLine(a)} ${window}`.trim() }), itemsTable(a.items, { relationship: false, why: 'What they changed' })),
    h('aside', null, bus, limitsNote(a), askNote(a)));
}
```

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/owners.spec.ts specs/symbol-confidence.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/owners.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: an Owners tab on the symbol page: who changed what it reaches, and its file's bus factor"
```

---

## Task 13: Home: "Find your way around" (`tour`)

**Files:**
- Create: `tests/portal/specs/tour.spec.ts`
- Modify: `internal/portal/assets/app.js` (`homeView`; new `tourSection`, `tourBody`)
- Modify: `internal/portal/assets/app.css`

`tour` takes `{limit, depth, width, min_confidence}` and answers `stops[{entry, where: "path:line", routes[], steps[{name, depth, confidence, called_at: "path:line"}]}]` (`internal/mcp/reports.go:577-636`). It walks every entry point, so Home asks for it on a button, not on load.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/tour.spec.ts`:

```ts
import { test, expect, open, toolCalls } from '../fixtures/portal';
import { failsThenRetries } from '../fixtures/contract';

test('tour: Home offers a reading order and draws it on request', async ({ page }) => {
  const calls = toolCalls(page);
  await open(page, 'home');
  const sec = page.getByRole('region', { name: 'Find your way around' });
  await expect(sec.getByRole('button', { name: 'Show a reading order' })).toBeVisible();
  expect(calls.get('tour')).toBeUndefined();
  await sec.getByRole('button', { name: 'Show a reading order' }).click();
  const first = sec.locator('ol.tour > li').first();
  await expect(first).toBeVisible();
  await expect(first.locator('a.name').first()).toHaveAttribute('href', /^#\/s\//);
  await expect(sec.locator('.tour-steps li').first()).toContainText('called at');
});

test.describe('tour: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await page.route('**/api/v1/tools/tour', (r) => r.fulfill({ status: 500, contentType: 'text/plain', body: 'boom' }));
    await open(page, 'home');
    const sec = page.getByRole('region', { name: 'Find your way around' });
    await sec.getByRole('button', { name: 'Show a reading order' }).click();
    await expect(sec.locator('.state.bad')).toContainText('could not be loaded');
    await page.unroute('**/api/v1/tools/tour');
    await sec.getByRole('button', { name: 'Retry' }).click();
    await expect(sec.locator('ol.tour > li').first()).toBeVisible();
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/tour.spec.ts` → fails: no region "Find your way around".

- [ ] **Step 3: JS**

In `homeView`'s returned array, after the 'Start from a task' section, add `tourSection(),`. In that section's `taskRows`, the row `['#/explore', 'Find your way around', 'The routes this service exposes and the tables it uses.']` becomes `['#/explore', 'See the routes and tables', 'The routes this service exposes and the tables it uses.']` (the heading now belongs to the tour). After `homeView` add:

```js
/* A reading order for an unfamiliar codebase (tour): entry points first,
   each followed by what it calls. It walks every entry point, so it is asked
   for on a button rather than on every visit to Home. */
function tourSection() {
  const out = h('div', null,
    h('p', { class: 'sub', text: 'Entry points first (routes with a handler, main functions), each followed by what it calls, from relationships the index holds. Nothing is guessed.' }));
  const show = () => out.replaceChildren(pending(ask('tour', { limit: 6, depth: 2, width: 4 }), 'a reading order', tourBody, show));
  out.append(h('div', { class: 'actions' }, h('button', { class: 'btn quiet', type: 'button', onclick: show }, 'Show a reading order')));
  return h('section', { class: 'section', 'aria-label': 'Find your way around' }, h('h2', { text: 'Find your way around' }), out);
}

function tourBody(a) {
  if (a.failed) return emptyState(a);
  const stops = a.stops || [];
  if (!stops.length) return nothing('No entry point was found', a.summary || '');
  const at = (where) => { const m = /^(.*):(\d+)$/.exec(where || ''); return m ? [m[1], m[2]] : [where || '', '']; };
  return withAside(h('ol', { class: 'tour' }, stops.map((s) => {
    const [p, l] = at(s.where);
    return h('li', null,
      h('div', { class: 'tour-entry' }, symbolLink(s.entry, p, l), ' ', p ? whereCell(p, l) : ''),
      (s.routes || []).length ? h('p', { class: 'sub', text: `Serves ${s.routes.join(', ')}` }) : null,
      (s.steps || []).length ? h('ul', { class: 'tour-steps' }, s.steps.map((st) => h('li', { class: `depth-${Math.min(st.depth || 1, 3)}` },
        tierMark(st.confidence), ' ', h('span', { class: 'name', text: st.name }), ' ', h('span', { class: 'why', text: `called at ${st.called_at}` })))) : null);
  })), askNote(a));
}
```

- [ ] **Step 4: CSS** (after `.inline-label`)

```css
.tour { margin: 14px 0 0; padding-left: 22px; }
.tour > li + li { margin-top: 14px; }
.tour-entry { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 10px; }
.tour-steps { list-style: none; margin: 6px 0 0; padding: 0; }
.tour-steps li { padding: 2px 0; }
.tour-steps .depth-2 { padding-left: 18px; }
.tour-steps .depth-3 { padding-left: 36px; }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/tour.spec.ts specs/requests.spec.ts specs/width.spec.ts specs/smoke.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/tour.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: Home offers a reading order from the entry points (tour), on request"
```

Expected: all passed (`requests.spec.ts` still sees `overview` and `coverage` asked once: the tour is not asked on load).

---

## Task 14: "why?" links on symbol rows and map edges (via `trace`)

**Files:**
- Create: `tests/portal/specs/why.spec.ts`
- Modify: `internal/portal/assets/app.js` (`pathHref`; `itemsTable` option `whyLink`; `symbolView` passes it for Callers and Calls; `MAP_DEPS`)
- Modify: `internal/portal/assets/map.js` (`tierRow` gains an `extra` argument; edge evidence rows pass a "why?" link)
- Modify: `internal/portal/assets/app.css`
- Modify: `internal/portal/portal_test.go` (guard)

`graphlume why <from> <to>` lists the edges between two symbols; the portal's equivalent is the Path Explorer (`#/path?from&to&from_path&to_path`, `pathView`), which asks `trace` for the hop-by-hop route with each hop's file, line and confidence.

- [ ] **Step 1: Failing spec and guard**

`tests/portal/specs/why.spec.ts`:

```ts
import { test, expect, open, SYM } from '../fixtures/portal';

test('why: a caller row links to the route that connects it, hop by hop', async ({ page }) => {
  await open(page, `s/${SYM}`);
  const link = page.locator('#tabpanel a.why-link').first();
  await expect(link).toHaveAttribute('href', new RegExp(`^#/path\\?from=[^&]+&to=${SYM}(&|$)`));
  await link.click();
  await expect(page.getByRole('heading', { level: 1, name: 'Path Explorer (A → B)' })).toBeVisible();
  await expect(page.locator('#view table tbody tr').first()).toBeVisible();
});

test('why: a Calls row links from this symbol to the one it calls', async ({ page }) => {
  await open(page, 's/PurgeKeys?tab=calls');
  const link = page.locator('#tabpanel tbody tr').filter({ hasText: 'Exec' }).locator('a.why-link');
  await expect(link).toHaveAttribute('href', /^#\/path\?from=PurgeKeys&to=Exec(&|$)/);
});
```

Append to `internal/portal/portal_test.go`:

```go
// A line on the map leads to the route that explains it, as a caller row on
// the symbol page does (audit plan 5: "why?" via trace). Drawn on a canvas,
// so a browser test cannot click one; this holds the wiring.
func TestMapEdgeEvidenceLinksToItsWhy(t *testing.T) {
	js := asset(t, "map.js")
	if !regexp.MustCompile(`tierRow\(x\.c, [^\n]*D\.pathHref\(x\.src, x\.dst, x\.sp, x\.dp\)`).MatchString(js) {
		t.Error("map.js: the edge evidence rows no longer pass a why? link (D.pathHref) to tierRow")
	}
	if !strings.Contains(asset(t, "app.js"), "pathHref") {
		t.Error("app.js no longer defines pathHref, which the map's why? links use")
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -run TestMapEdgeEvidenceLinksToItsWhy -count=1
cd tests/portal && npx playwright test specs/why.spec.ts --project=desktop-1440
```

Expected: Go `FAIL ... the edge evidence rows no longer pass a why? link`; Playwright `2 failed`: no `a.why-link`.

- [ ] **Step 3: JS**

`app.js`, after `const tableHref = ...`:

```js
const pathHref = (from, to, fromPath, toPath) => withQuery('#/path', { from, to, from_path: fromPath, to_path: toPath });
```

`itemsTable`: the options gain `whyLink = null` (`{ showWhy = true, relationship = 'Relationship', why = 'How it was found', pathOnName = false, lineOnly = false, whyLink = null } = {}`), and the first cell of each row becomes:

```js
      h('td', null, nameCell(i, pathOnName ? i.path : ''),
        whyLink && whyLink(i) && h('a', { class: 'why-link', href: whyLink(i), title: 'How the one reaches the other, hop by hop' }, 'why?')),
```

`answerBlock(answer, opts)` already passes `opts` to `itemsTable`. In `symbolView`, the panel's `answerBlock(a)` (as changed in Task 12) becomes `answerBlock(a, { whyLink: whyFor[spec.id] })`, with, before it:

```js
  // A row on Callers or Calls links to the route that connects it to this
  // symbol (trace, on the Path Explorer): "why does this call that?".
  const isSymbol = (i) => hrefFor(i, i.path).startsWith('#/s/');
  const whyFor = {
    callers: (i) => (isSymbol(i) ? pathHref(i.name, name, i.path, path) : ''),
    calls: (i) => (isSymbol(i) ? pathHref(name, i.name, path, i.path) : ''),
  };
```

`MAP_DEPS` gains `pathHref`: `const MAP_DEPS = { h, call, ask, toast, tierMark, TIERS, commandFor, copyable, symbolHref, fileHref, kindWord, pathHref };`.

`map.js`: `tierRow` becomes

```js
function tierRow(conf, name, where, href, why, extra) {
  const { h } = D;
  return h('li', { class: 'mp-row' }, conf ? D.tierMark(conf) : h('span', { class: 'mp-nomark', 'aria-hidden': 'true' }),
    href ? h('a', { class: 'name', href, text: name }) : h('span', { class: 'name', text: name }),
    where ? h('span', { class: 'where', text: where }) : '', why ? h('span', { class: 'why', text: why }) : '', extra || '');
}
```

and in `tabEvidence`'s edge branch the row

```js
          section('Each one, with where it was found', r.rows.map((x) => tierRow(x.c, `${x.src} → ${x.dst}`, `${x.ef}:${x.el}`, D.symbolHref(x.dst, x.dp, { line: String(x.dl) }), `${D.kindWord(x.k.toLowerCase())} · ${x.src_by}`))));
```

becomes

```js
          section('Each one, with where it was found', r.rows.map((x) => tierRow(x.c, `${x.src} → ${x.dst}`, `${x.ef}:${x.el}`, D.symbolHref(x.dst, x.dp, { line: String(x.dl) }), `${D.kindWord(x.k.toLowerCase())} · ${x.src_by}`,
            h('a', { class: 'why-link', href: D.pathHref(x.src, x.dst, x.sp, x.dp), title: 'How the one reaches the other, hop by hop' }, 'why?')))));
```

- [ ] **Step 4: CSS** (after the `.tour-steps` rules)

```css
.why-link { margin-left: 8px; font-size: 12px; white-space: nowrap; }
```

- [ ] **Step 5: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/why.spec.ts specs/where-cell.spec.ts specs/symbol-confidence.spec.ts
cd ../.. && git add internal/portal/assets/app.js internal/portal/assets/map.js internal/portal/assets/app.css internal/portal/portal_test.go tests/portal/specs/why.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: caller, callee and map edge rows link to the route that explains them (why?, via trace)"
```

Expected: `ok`; all passed (`where-cell.spec.ts` confirms rows stay one height with the extra link).

---

## Task 15: Config page asks the `config` tool, not raw SQL

**Files:**
- Create: `tests/portal/specs/config.spec.ts`
- Modify: `internal/portal/assets/app.js` (`configInfraView` replaced; new `infraSection`)

The MCP `config` tool already pages (`limit`, `offset`, `page.total`, `page.next_offset`) and filters (`query`, `status: undeclared | unread | declared`) (`internal/mcp/discovery.go:335-505`); its summary counts the three states. Plan 2 Task 1 pages the CLI's `config --json` the same way and plan 2 Task 11 snake-cases `ConfigKeyUsage`; the page reads only the tool's item envelope (`name`, `path`, `line`, `why`), which neither changes. `infra` has no tool (parity row P3), so the infrastructure section keeps its `graph` query.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/config.spec.ts`:

```ts
import { test, expect, open, noHorizontalOverflow } from '../fixtures/portal';
import { failsThenRetries, readsInBothThemes } from '../fixtures/contract';

test('config: keys come from the config tool, paged and filtered by state, with the counts', async ({ page }) => {
  const sql: string[] = [];
  page.on('request', (r) => { if (r.url().endsWith('/api/v1/tools/graph')) sql.push(r.postData() || ''); });
  await open(page, 'config');
  await expect(page.locator('.page-count').first()).toHaveText(/^Showing \d+ of \d+ keys$/);
  await expect(page.locator('.metric-card').filter({ hasText: 'Read, declared nowhere' })).toContainText(/\d/);

  await page.getByRole('combobox', { name: 'Key state' }).selectOption('undeclared');
  await expect.poll(async () => {
    const states = await page.locator('#view table').first().locator('tbody tr td:nth-child(2)').allTextContents();
    return states.length > 0 && states.every((s) => s.trim() === 'read, declared nowhere');
  }, { message: 'every row is read but declared nowhere' }).toBe(true);

  await page.getByRole('combobox', { name: 'Key state' }).selectOption('');
  await page.getByRole('searchbox', { name: 'Filter keys by name' }).fill('LEDGER');
  await expect(page.locator('#view table').first().locator('tbody tr').filter({ hasText: 'LEDGER_FAST_PATH' })).toHaveCount(1);
  expect(sql.some((q) => q.includes('config_usages'))).toBe(false);
  await noHorizontalOverflow(page);
});

test.describe('config: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');
  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'config', 'config', async () => {
      await expect(page.locator('.page-count').first()).toHaveText(/keys$/);
    });
  });
  test('both themes', async ({ page }) => { await readsInBothThemes(page, 'config', '.page-count'); });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/config.spec.ts` → fails: no `.page-count` (the page draws a 200-row SQL table), and `config_usages` is in a `graph` request.

- [ ] **Step 3: JS**

Replace the whole `configInfraView` function with:

```js
const KEY_STATES = { undeclared: ['read, declared nowhere', 'sev-bad'], unread: ['declared, never read', 'sev-caution'], declared: ['declared and read', 'sev-good'] };
function configInfraView() {
  const state = h('select', { 'aria-label': 'Key state', class: 'inv-method' },
    [['', 'Every key'], ['undeclared', 'Read but declared nowhere'], ['unread', 'Declared, never read'], ['declared', 'Declared and read']]
      .map(([v, t]) => h('option', { value: v, text: t })));
  const text = h('input', { type: 'search', class: 'mp-input', 'aria-label': 'Filter keys by name', placeholder: 'Filter by key name, e.g. DATABASE' });
  const cards = h('div', { class: 'metric-cards' });
  return [
    h('h1', { class: 'page-title', text: 'Configuration Keys & Infrastructure' }),
    h('p', { class: 'lede', text: 'Configuration keys the code reads and the files declare (names only, never values), and the deployment units the manifests describe.' }),
    cards,
    h('section', { class: 'section' }, h('h2', { text: 'Configuration & Environment Keys' }),
      pagedInventory({
        tool: 'config', noun: 'keys', controls: [state, text],
        filterArgs: () => ({ ...(state.value ? { status: state.value } : {}), ...(text.value.trim() ? { query: text.value.trim() } : {}) }),
        onAnswer: (a) => {
          const m = /(\d+) configuration key\(s\): (\d+) read but declared nowhere, (\d+) declared and never read, (\d+) declared and read/.exec(a.summary || '');
          if (!m) return;
          cards.replaceChildren(
            metric(m[1], 'Keys', 'Declared or read anywhere'),
            metric(m[2], 'Read, declared nowhere', 'A service needing one fails at start-up', Number(m[2]) ? 'val-bad' : 'val-good'),
            metric(m[3], 'Declared, never read', 'Dead configuration, or a lookup the scan cannot see', Number(m[3]) ? 'val-caution' : 'val-good'));
        },
        head: [
          h('colgroup', null, h('col', { class: 'col-25' }), h('col', { class: 'col-15' }), h('col', { class: 'col-25' }), h('col', { class: 'col-35' })),
          h('thead', null, h('tr', null, ['Key', 'State', 'Where', 'Detail'].map((c) => h('th', { text: c })))),
        ],
        row: (i) => {
          const st = /^(undeclared|unread|declared):/.exec(i.why || '');
          const [word, tone] = KEY_STATES[st ? st[1] : 'declared'];
          return h('tr', { class: 'row-52' },
            h('td', null, h('span', { class: 'name', text: i.name })),
            h('td', null, h('span', { class: `sev ${tone}`, text: word })),
            h('td', null, i.path ? whereCell(i.path, i.line) : ''),
            h('td', null, h('span', { class: 'why', text: (i.why || '').replace(/^[a-z]+: /, '') })));
        },
      })),
    infraSection(),
  ];
}

/* Deployment units. No tool lists them yet (parity P3: infra), so this reads
   them with the graph tool's read-only SQL, as the page always has. */
function infraSection() {
  const box = h('div', null, loading('Reading the deployment units'));
  const sql = "SELECT u.name, u.kind, f.path FROM infra_units u JOIN files f ON f.id = u.file_id WHERE u.index_run_id = (SELECT id FROM index_runs WHERE committed = 1) ORDER BY u.kind ASC, u.name ASC LIMIT 200";
  ask('graph', { query: sql, limit: 200 }).then((a) => {
    const rows = parseTable(a.text || '').filter((r) => r.name);
    if (!rows.length) { box.replaceChildren(h('p', { class: 'sub', text: 'No deployment or infrastructure unit is recorded in this index.' })); return; }
    box.replaceChildren(clientPaged(rows, 'units', (page) => simpleTable(['Unit', 'Kind', 'Manifest'], page.map((r) => [
      h('span', { class: 'name', text: r.name }), h('span', { class: 'tag', text: r.kind }), fileLink(r.path)]))));
  }).catch((err) => box.replaceChildren(failure('The deployment units', err)));
  return h('section', { class: 'section' }, h('h2', { text: 'Deployment & Infrastructure Units' }), box);
}
```

- [ ] **Step 4: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/config.spec.ts specs/inventory-paging.spec.ts
cd ../.. && git add internal/portal/assets/app.js tests/portal/specs/config.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the Config page asks the config tool: paged, filtered by state and counted, no raw SQL"
```

---

## Task 16: Status-only facts: compiler-proof pill, how the index is kept current, Claude Code registration (`upkeep`)

**Files:**
- Create: `tests/portal/specs/upkeep.spec.ts`
- Modify: `internal/portal/assets/index.html` (`.top-right`), `internal/portal/assets/app.js` (`refreshProof` and the start-up block; `doctorView`; `agentsView`; new `keepCurrentSection`, `claudeSection`), `internal/portal/assets/app.css`

- [ ] **Step 1: Failing spec**

`tests/portal/specs/upkeep.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';
import { answer, failsThenRetries } from '../fixtures/contract';

test('upkeep: the header says how far compiler proof has got, and leads to Index Health', async ({ page, viewport }) => {
  await open(page, 'home');
  const pill = page.locator('#proof-state');
  if (viewport!.width < 1440) {
    await expect(pill).toBeHidden();
    const w = await page.locator('#q').evaluate((el) => el.getBoundingClientRect().width);
    expect(w).toBeGreaterThanOrEqual(280);
    return;
  }
  await expect(pill).toHaveText(/^proof: (done|not run|failed|interrupted|\d+ of \d+)$/);
  await expect(pill).toHaveAttribute('href', '#/doctor');
});

test('upkeep: Index Health says what keeps the index current, and how to start', async ({ page }) => {
  await open(page, 'doctor');
  const sec = page.getByRole('region', { name: 'How this index is kept current' });
  await expect(sec).toContainText('Kept current by nothing yet.');
  await expect(sec).toContainText('git post-commit hook');
  await expect(sec.locator('.cmd code').filter({ hasText: /^graphlume hooks install$/ })).toBeVisible();
  await expect(sec).toContainText('Compiler proof:');
});

test('upkeep: the Agents page says whether Claude Code can call GraphLume here', async ({ page }) => {
  await open(page, 'agents');
  const sec = page.getByRole('region', { name: 'Claude Code on this machine' });
  await expect(sec).toContainText('Claude Code: not registered');
  await expect(sec.locator('.cmd code').filter({ hasText: /^graphlume install$/ })).toBeVisible();
});

test.describe('upkeep: states', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'states do not depend on width');

  test('hooks, a watcher and a registration read as such', async ({ page }) => {
    await answer(page, 'upkeep', {
      compiler_proof: { present: true, running: true, done: 1, total: 3, failed: 0, phase: 'running', summary: 'running, 1 of 3 indexers done' },
      keep_current: { mode: 'hooks+watch', hooks: { post_commit: true, post_merge: true, post_checkout: true }, watchers: 1 },
      claude_code: { mcp: { status: 'ok', detail: '~/.claude.json' }, status_line: { status: 'ok', detail: 'set in ~/.claude/settings.json' } },
      estate: { configured: false, members: 0 }, processes: [],
    });
    await open(page, 'doctor');
    await expect(page.locator('#proof-state')).toHaveText('proof: 1 of 3');
    await expect(page.getByRole('region', { name: 'How this index is kept current' })).toContainText('Kept current by git hooks and graphlume watch.');
    await open(page, 'agents');
    await expect(page.getByRole('region', { name: 'Claude Code on this machine' })).toContainText('Claude Code: registered');
  });

  test('a 500 offers Retry', async ({ page }) => {
    await failsThenRetries(page, 'doctor', 'upkeep', async () => {
      await expect(page.getByRole('region', { name: 'How this index is kept current' })).toContainText('Kept current by');
    });
  });
});
```

- [ ] **Step 2: Run and fail**

`npx playwright test specs/upkeep.spec.ts` → all fail: no `#proof-state`, no region "How this index is kept current".

- [ ] **Step 3: Markup**

`index.html`, in `.top-right`, directly after the `#index-state` anchor:

```html
    <a class="index-chip proof-chip" href="#/doctor" id="proof-state" title="Compiler proof" hidden>proof…</a>
```

- [ ] **Step 4: JS**

After `refreshIndexState` add:

```js
/* The compiler-proof pill: whether the compiler indexers that turn "very
   likely" into "proven" have run, are running or failed (upkeep). Hidden when
   upkeep cannot answer: the pill is a convenience, Index Health says it too. */
function refreshProof() {
  const pill = $('#proof-state');
  if (!pill) return;
  call('upkeep').then((u) => {
    if (u.failed) { pill.hidden = true; return; }
    const p = u.compiler_proof || {};
    const broken = p.interrupted || p.phase === 'failed';
    pill.textContent = !p.present ? 'proof: not run'
      : p.running ? `proof: ${p.done} of ${p.total}`
        : p.interrupted ? 'proof: interrupted'
          : p.phase === 'failed' ? 'proof: failed'
            : p.failed ? `proof: ${p.total - p.failed} of ${p.total}` : 'proof: done';
    pill.title = `Compiler proof: ${p.summary || 'no compiler enrichment has run for this index'}. Index Health says what keeps this index current.`;
    pill.className = `index-chip proof-chip${p.running ? ' running' : (!p.present || p.failed || broken) ? ' stale' : ''}`;
    pill.hidden = false;
  }).catch(() => { pill.hidden = true; });
}
```

In the start-up block, where `refreshIndexState()` is first called, call `refreshProof();` on the next line. (The pill asks once per page load; the console's `refresh` command, which re-reads the index state, also calls `refreshProof()`: in `runTerminalCmd`, next to its `refreshIndexState()` call.)

After `doctorView` add:

```js
function keepCurrentSection() {
  return h('section', { class: 'section', 'aria-label': 'How this index is kept current' },
    h('h2', { text: 'How this index is kept current' }),
    pending(ask('upkeep'), 'how this index is kept current', (u) => {
      if (u.failed) return emptyState(u);
      const k = u.keep_current || {};
      const p = u.compiler_proof || {};
      const hooks = k.hooks || {};
      const by = { hooks: 'git hooks', watch: 'graphlume watch', 'hooks+watch': 'git hooks and graphlume watch' }[k.mode];
      const mark = (on, yes, no) => h('span', { class: `sev ${on ? 'sev-good' : 'sev-caution'}`, text: on ? yes : no });
      return h('div', null,
        h('p', { class: 'verdict' }, by ? ['Kept current by ', h('b', { text: by }), '.'] : [h('b', { text: 'Kept current by nothing yet.' }), ' It changes only when graphlume index runs.']),
        h('ul', { class: 'rows' },
          ['post_commit', 'post_merge', 'post_checkout'].map((name) => h('li', { class: 'plain-row' },
            mark(hooks[name], 'installed', 'not installed'), ` git ${name.replace('_', '-')} hook`)),
          h('li', { class: 'plain-row' }, mark(k.watchers, `${k.watchers} running`, 'not running'), ' graphlume watch')),
        k.mode === 'none' && [h('p', { class: 'sub', text: 'Either keeps every answer here current without a manual re-index:' }), copyable('graphlume hooks install'), copyable('graphlume watch')],
        h('p', { class: 'sub', text: `Compiler proof: ${p.summary || 'no compiler enrichment has run for this index'}.` }),
        (p.interrupted || p.phase === 'failed') && copyable('graphlume resolve'));
    }));
}

function claudeSection() {
  return h('section', { class: 'section', 'aria-label': 'Claude Code on this machine' },
    h('h2', { text: 'Claude Code on this machine' }),
    pending(ask('upkeep'), 'the Claude Code set-up', (u) => {
      if (u.failed) return emptyState(u);
      const c = u.claude_code || {};
      const registered = (c.mcp || {}).status === 'ok';
      const line = (label, chk, fix) => h('li', { class: 'plain-row' },
        h('span', { class: `sev ${chk.status === 'ok' ? 'sev-good' : 'sev-caution'}`, text: chk.status === 'ok' ? 'set up' : 'not set up' }), ` ${label}`,
        chk.detail && h('span', { class: 'why', text: ` · ${chk.detail}` }),
        chk.status !== 'ok' && copyable(fix));
      return h('div', null,
        h('p', { class: 'verdict' }, h('b', { text: registered ? 'Claude Code: registered' : 'Claude Code: not registered' }),
          registered ? '. It can call these tools in this repository.' : '. It cannot call these tools here until GraphLume is registered.'),
        h('ul', { class: 'rows' },
          line('MCP registration', c.mcp || {}, 'graphlume install'),
          line('Status line (prompt cache)', c.status_line || {}, 'graphlume statusline install')),
        h('p', { class: 'sub', text: 'Read from the Claude Code settings files on this machine; nothing is changed. The full check, with the tool list digest:' }),
        copyable('graphlume doctor --claude'));
    }));
}
```

`doctorView`: after `runsSection(),` add `keepCurrentSection(),`. `agentsView`: after `handoffSection(),` add `claudeSection(),`.

- [ ] **Step 5: CSS** (after `.why-link`)

```css
.proof-chip[hidden] { display: none; }
.proof-chip.running { color: var(--accent); }
@media (max-width: 1439px) { .proof-chip { display: none; } }
```

(Below 1440 plan 3 Task 3 turns the header buttons into icons to keep the search at 280px or more; the pill folds away there, and Index Health carries the same line.)

- [ ] **Step 6: Pass and commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/upkeep.spec.ts specs/header.spec.ts specs/requests.spec.ts
cd ../.. && git add internal/portal/assets/index.html internal/portal/assets/app.js internal/portal/assets/app.css tests/portal/specs/upkeep.spec.ts
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: compiler proof in the header, keep-current mode on Index Health, Claude Code registration on Agents"
```

Expected: `ok`; all passed (`header.spec.ts` keeps the 280px search at 1280 and equal header heights).

---

## Task 17: Whole-suite run and changelog

**Files:**
- Modify: `CHANGELOG.md` (`## [1.1.0]` → `### Added`)
- Modify: `docs/guides/portal-guide.md` (the page list), if the guide lists pages by name

- [ ] **Step 1: Everything, twice**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ ./internal/uihub/ ./internal/restapi/ ./internal/mcp/ -count=1
GOARCH=arm64 go test ./internal/cli/ -run 'TestUpkeep|TestPortalRuntime|TestOnlyReadOnly|TestReportTools|TestEveryCommandHasAGroup|TestTheCLIReferenceCopyMatches' -count=1
cd tests/portal && npm run typecheck && npx playwright test && npx playwright test
```

Expected: every Go line `ok`; `tsc` prints nothing; both Playwright runs end with `0 failed`.

- [ ] **Step 2: Changelog**

Under `## [1.1.0]` → `### Added`:

```markdown
- **Portal parity pages:** Policy & CI (the policy check, architecture crossings, the declared rules, a SARIF command; an Architecture overlay on the map), Dependencies (declared and imported packages, advisories you supply, licences, the SBOM), Estate (links, callers and dependants across repositories, and how to configure one), a task brief on the Refactor Planner (`scope`), the handoff capsule on Agents, an Owners tab (`owners`, the file's bus factor), a reading order on Home (`tour`), "why?" links to the route that explains a caller, callee or map edge, and what changed between runs on Index Health. The Config page reads the `config` tool (paged, filtered by state) instead of raw SQL.
- **`upkeep` and `rundiff` tools (full profile):** `upkeep` says how far compiler proof has got, whether git hooks or `graphlume watch` keep the index current, whether Claude Code is registered, and whether the estate file can be read; the portal shows it in the header, on Index Health and on Agents. `rundiff` is `graphlume diff` between two runs of the index.
```

Under `### Fixed`:

```markdown
- **Portal and estates:** a project whose estate file cannot be read is served without the estate tool, and its Estate page says why, instead of every page answering 502.
```

- [ ] **Step 3: Portal guide**

```bash
grep -n "Hotspots & Churn\|Invariants\|Agents & Setup" docs/guides/portal-guide.md
```

If the guide lists the side-rail pages, add one line each for Estate, Dependencies and Policy & CI in the same style; if it does not, change nothing.

- [ ] **Step 4: Commit**

```bash
git add CHANGELOG.md docs/guides/portal-guide.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "changelog: portal parity pages, upkeep and rundiff"
git log -20 --format='%an <%ae> | %s' | grep -v 'Satyendra Singh <hi@satyendra.dev>'; git log -20 --format=%B | grep -ci 'co-authored-by'
```

Expected: the first command prints nothing and the count is `0`. Do not push.

---
## Optional: the P3 rows

These are the parity matrix's P3 rows (`.tmp/graphlume-audit/parity.md`). Each task is complete and test-first, and none blocks v1.1.0. Do them in any order after Task 17; each assumes Tasks 1 to 16.

### Task O1 (optional): Type hierarchy: "Direct subtypes only" (`implementations direct_only`)

**Files:** Create `tests/portal/specs/direct-only.spec.ts`; modify `internal/portal/assets/app.js` (`symbolView`: `direct` param, `go`, the types tab's args and control).

`implementations` takes `direct_only` (`internal/mcp/structure.go:202`): only direct subtypes rather than the closure.

- [ ] **Step 1: Failing spec**

```ts
import { test, expect, open, toolCalls } from '../fixtures/portal';

test('implementations: the Type hierarchy tab can show direct subtypes only', async ({ page }) => {
  await open(page, 's/Gateway?tab=types');
  const calls = toolCalls(page);
  const box = page.getByRole('checkbox', { name: 'Direct subtypes only' });
  await expect(box).not.toBeChecked();
  await box.check();
  await expect(page).toHaveURL(/tab=types&direct=1/);
  await expect(page.getByRole('checkbox', { name: 'Direct subtypes only' })).toBeChecked();
  await expect.poll(() => calls.get('implementations') ?? 0).toBeGreaterThan(0);
});
```

(`Gateway` is the interface in `libs/payments-core/gateway`; the fixture's `Gateway.Charge` is linked in Task 1's estate.)

- [ ] **Step 2: Run and fail** — `npx playwright test specs/direct-only.spec.ts --project=desktop-1440` → no checkbox "Direct subtypes only".

- [ ] **Step 3: JS** — `symbolView({ name, path, line, tab = 'callers', floor = '', direct = '' })`. In `go(change)`: `const next = { tab, floor, direct, ...change };` and after the `floor` line `if (next.direct && next.tab === 'types') p.set('direct', next.direct);`. After `if (spec.floor && level) args.min_confidence = level;` add `if (spec.id === 'types' && direct === '1') args.direct_only = true;`. Change the panel's call condition to `(level || args.direct_only || !cache.has(spec.id) ? call(spec.tool, args) : cache.get(spec.id))`. Next to `filter` declare:

```js
  const directBox = spec.id === 'types' && h('label', { class: 'mp-check' },
    h('input', { type: 'checkbox', checked: direct === '1', onchange: (e) => go({ direct: e.target.checked ? '1' : '' }) }), 'Direct subtypes only');
```

and add it to the panel head: `h('div', { class: 'panel-head' }, h('p', { text: spec.lede }), filter, directBox)`.

- [ ] **Step 4: Pass** — `GOARCH=arm64 go test ./internal/portal/ -count=1 && (cd tests/portal && npx playwright test specs/direct-only.spec.ts specs/symbol-confidence.spec.ts)`.

- [ ] **Step 5: Commit** — `git add internal/portal/assets/app.js tests/portal/specs/direct-only.spec.ts && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the Type hierarchy tab can show direct subtypes only"`

### Task O2 (optional): "Docs that name it" (`mentions` as a full-profile tool)

**Files:** Modify `internal/mcp/tools.go` (`registerTools`, `toolDescriptions`), `internal/mcp/server.go` (`fullOnlyTools`), `internal/mcp/names.go`, `internal/mcp/structure_test.go` or a new `internal/mcp/mentions_tool_test.go`, `tests/scale/graph_scale_test.go` (`calls` map), `docs/reference/mcp-tools.md`; `internal/portal/assets/app.js` (`SYMBOL_TABS`); create `tests/portal/specs/mentions.spec.ts`.

`mentions` is reachable only through the front door (`internal/mcp/frontdoor.go:437`), so the REST endpoint has no such tool. `findMentions` takes `{name, path, line, limit}` and answers items of `kind: "documentation"` (`internal/mcp/mentions.go`).

- [ ] **Step 1: Failing Go test** (`internal/mcp/mentions_tool_test.go`):

```go
package mcp

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestMentionsIsAFullProfileTool(t *testing.T) {
	full := newFullServer(t, seedChain)
	if !containsStr(full.srv.Tools(), "mentions") {
		t.Fatal("the full profile does not register mentions; the portal cannot ask it")
	}
	std := newFullServer(t, seedChain, withProfile(config.MCPStandard))
	if containsStr(std.srv.Tools(), "mentions") {
		t.Error("standard exposes mentions; it is a full-profile tool")
	}
	res := callTool(t, full.sess, "mentions", map[string]any{"name": "Save"})
	if res.IsError {
		t.Errorf("mentions on a seeded index failed:\n%s", resultText(res))
	}
}
```

- [ ] **Step 2: Run and fail** — `GOARCH=arm64 go test ./internal/mcp/ -run TestMentionsIsAFullProfileTool -count=1` → `FAIL ... the full profile does not register mentions`. (`Save` is a symbol `seedChain` defines; check the seed with `grep -n "func seedChain" -A20 internal/mcp/*_test.go` and use one of its names.)

- [ ] **Step 3: Implement** — in `registerTools`, after the `diff` registration (guarded like the other graph tools, since `findMentions` walks `documents` edges through the graph):

```go
	if s.deps.Graph != nil {
		addTool(s, allowed, &sdk.Tool{
			Name:        "mentions",
			Description: descs["mentions"],
		}, s.findMentions)
	}
```

`toolDescriptions()`: `"mentions": "List the documentation and architecture decision records that name a symbol: each Markdown file and line where the index recorded a documents relationship to it. Use it before changing a symbol whose behaviour is described somewhere a reader relies on; an empty answer means no recorded mention, not that no document names it.",`. `fullOnlyTools()`: add `"mentions"` after `"dependency"`. `names.go`: `"mentions":        true,`. `tests/scale/graph_scale_test.go`, `calls` map in `TestEveryToolAnswerStaysBoundedAtScale`: `"mentions":    {"name": ordinary},`. `docs/reference/mcp-tools.md`: the `full` count gains one and lists `` `mentions` ``; a table row `| \`mentions\` | full | \`limit\`, \`line\`, \`name\`, \`path\` | List the documentation and ADRs that name a symbol. |`; a section `### \`mentions\`` with a parameter table for `name` (string, yes), `path` (string, no), `line` (integer, no), `limit` (integer, no), using the descriptions in `findMentionsArgs`. Update the counts in `README.md`, `docs/USER_GUIDE.md`, `docs/CLI.md` as in Task 3 Step 5.

- [ ] **Step 4: Portal tab** — `SYMBOL_TABS` gains `{ id: 'docs', label: 'Docs that name it', tool: 'mentions', arg: 'name', lazy: true, lede: 'Markdown and decision records that name it, each with its file and line.' },`. Spec `tests/portal/specs/mentions.spec.ts`:

```ts
import { test, expect, open, SYM } from '../fixtures/portal';

test('mentions: the symbol page lists the documents that name it, or says none was recorded', async ({ page }) => {
  await open(page, `s/${SYM}?tab=docs`);
  await expect(page.locator('#tabpanel').getByText(/documentation mention|No documentation or ADR mentions/).first()).toBeVisible();
  await expect(page.locator('#tabpanel .state.bad')).toHaveCount(0);
});
```

- [ ] **Step 5: Pass** — `GOARCH=arm64 go test ./internal/mcp/ ./internal/portal/ ./tests/scale/ -count=1` and `npx playwright test specs/mentions.spec.ts`.

- [ ] **Step 6: Commit** — `git add internal/mcp internal/portal/assets/app.js tests/scale/graph_scale_test.go tests/portal/specs/mentions.spec.ts docs/reference/mcp-tools.md README.md docs/USER_GUIDE.md docs/CLI.md docs/reference/cli.md && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "mentions: a full-profile tool, and a Docs tab on the symbol page"`

### Task O3 (optional): workspaces, semantic search and the effective settings (`upkeep` grows; Index Health panel)

**Files:** Modify `internal/cli/upkeep.go`, `internal/cli/upkeep_test.go`, `internal/portal/assets/app.js` (`doctorView`, new `settingsSection`); create `tests/portal/specs/settings.spec.ts`.

Covers three P3 rows: the workspace badge, the semantic pill and the effective-config panel. None has a tool; `upkeep` already reads the configuration, so it reports them.

- [ ] **Step 1: Failing Go test** (append to `internal/cli/upkeep_test.go`):

```go
func TestUpkeepReportsWorkspacesSemanticAndTheEffectiveSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	writeFiles(t, root, map[string]string{
		".graphlume.yml": "mcp:\n  profile: standard\nworkspaces:\n  - name: payments\n    roots: [services/payments]\n",
		"services/payments/.keep": "",
	})
	u := upkeepOf(t, root)
	if len(u.Workspaces) != 1 || u.Workspaces[0] != "payments" {
		t.Errorf("workspaces = %v; want [payments]", u.Workspaces)
	}
	if u.Semantic {
		t.Error("semantic search is on although nobody consented to its model")
	}
	if u.Settings["mcp.profile"] != "standard" || u.Settings["allow_edits"] != "false" {
		t.Errorf("settings = %v", u.Settings)
	}
}
```

- [ ] **Step 2: Run and fail** — `GOARCH=arm64 go test ./internal/cli/ -run TestUpkeepReportsWorkspaces -count=1` → `u.Workspaces undefined`.

- [ ] **Step 3: Implement** — `upkeepReport` gains:

```go
	Workspaces []string          `json:"workspaces"`
	Semantic   bool              `json:"semantic"`
	Settings   map[string]string `json:"settings"`
```

and `readUpkeep`, before `return r`:

```go
	cfg := g.Config()
	r.Workspaces = []string{}
	for _, w := range cfg.Workspaces {
		r.Workspaces = append(r.Workspaces, w.Name)
	}
	r.Semantic = cfg.Semantic.Enabled
	r.Settings = map[string]string{
		"mcp.profile": string(cfg.MCPProfile), "allow_edits": strconv.FormatBool(cfg.AllowEdits),
		"accuracy": string(cfg.Accuracy), "enrichment": string(cfg.Enrichment),
	}
```

(import `strconv`). Index Health gains, after `keepCurrentSection(),`, `settingsSection(),`:

```js
function settingsSection() {
  return h('section', { class: 'section', 'aria-label': 'Effective settings' }, h('h2', { text: 'Effective settings' }),
    pending(ask('upkeep'), 'the effective settings', (u) => {
      if (u.failed) return emptyState(u);
      const s = u.settings || {};
      return h('div', null,
        h('ul', { class: 'rows' }, Object.keys(s).sort().map((k) => h('li', { class: 'plain-row' }, h('code', { text: k }), ' ', h('b', { text: s[k] || 'default' })))),
        h('p', { class: 'sub', text: `Semantic search: ${u.semantic ? 'on' : 'off'}. Workspaces: ${(u.workspaces || []).length ? u.workspaces.join(', ') : 'none declared'}.` }));
    }));
}
```

Spec `tests/portal/specs/settings.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test('settings: Index Health shows the effective settings, semantic search and workspaces', async ({ page }) => {
  await open(page, 'doctor');
  const sec = page.getByRole('region', { name: 'Effective settings' });
  await expect(sec).toContainText('mcp.profile');
  await expect(sec).toContainText(/Semantic search: (on|off)\./);
  await expect(sec).toContainText('Workspaces:');
});
```

- [ ] **Step 4: Pass** — `GOARCH=arm64 go test ./internal/cli/ -run TestUpkeep -count=1 && GOARCH=arm64 go test ./internal/portal/ -count=1 && (cd tests/portal && npx playwright test specs/settings.spec.ts)`.

- [ ] **Step 5: Commit** — `git add internal/cli/upkeep.go internal/cli/upkeep_test.go internal/portal/assets/app.js tests/portal/specs/settings.spec.ts && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: Index Health shows the effective settings, semantic search and the declared workspaces"`

### Task O4 (optional): running processes on the Agents page (`ps`, from `upkeep.processes`)

**Files:** Modify `internal/portal/assets/app.js` (`claudeSection`); create `tests/portal/specs/processes.spec.ts`.

- [ ] **Step 1: Failing spec**

```ts
import { test, expect, open } from '../fixtures/portal';
import { answer } from '../fixtures/contract';

test('ps: the Agents page lists this project\'s GraphLume processes', async ({ page }) => {
  await answer(page, 'upkeep', {
    compiler_proof: { present: false }, keep_current: { mode: 'watch', hooks: {}, watchers: 1 },
    claude_code: { mcp: { status: 'ok' }, status_line: { status: 'ok' } }, estate: { configured: false },
    processes: [{ pid: 4242, command: 'watch', project: '/r', version: 'dev', started_unix: 1796000000 },
      { pid: 4343, command: 'ui', project: '/r', addr: '127.0.0.1:7777', version: 'dev', started_unix: 1796000100 }],
  });
  await open(page, 'agents');
  const rows = page.getByRole('region', { name: 'Claude Code on this machine' }).locator('table tbody tr');
  await expect(rows).toHaveCount(2);
  await expect(rows.first()).toContainText('watch');
  await expect(rows.nth(1)).toContainText('127.0.0.1:7777');
});
```

- [ ] **Step 2: Run and fail** — no table in that region.

- [ ] **Step 3: JS** — in `claudeSection`'s returned `div`, before the final `h('p', ...)`, add:

```js
        (u.processes || []).length
          ? [h('h3', { class: 'brief-h', text: 'GraphLume processes for this project' }),
            simpleTable(['PID', 'Command', 'Address', 'Since'], u.processes.map((p) => [
              h('span', { text: String(p.pid) }), h('span', { class: 'tag', text: p.command }), h('span', { class: 'where', text: p.addr || '—' }),
              h('span', { text: new Date(p.started_unix * 1000).toLocaleString() })]))]
          : h('p', { class: 'sub', text: 'No GraphLume server, watcher or enricher is running for this project besides this portal.' }),
```

- [ ] **Step 4: Pass and commit** — `GOARCH=arm64 go test ./internal/portal/ -count=1 && (cd tests/portal && npx playwright test specs/processes.spec.ts specs/upkeep.spec.ts)`; `git add internal/portal/assets/app.js tests/portal/specs/processes.spec.ts && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the Agents page lists this project's GraphLume processes"`

### Task O5 (optional): "Export this view" on the map

**Files:** Modify `internal/portal/assets/map.js` (`drawBar`); create `tests/portal/specs/export-view.spec.ts`.

`graphlume ui export --view <map|pipeline|radial|cluster|sequence|tables> --at <dir, file or symbol>` writes a standalone page (`internal/cli/ui_export.go:47,134-135`). The portal cannot write a file (it is read-only), so the button copies the command for the view on screen; views the exporter does not draw (impact, matrix, risk, flow, communities, trace) copy the `map` export at the same place.

- [ ] **Step 1: Failing spec**

```ts
import { test, expect, open } from '../fixtures/portal';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test('export: the map copies the command that exports the view on screen', async ({ page }) => {
  await open(page, 'map?v=pipeline&at=services%2F');
  await page.getByRole('button', { name: 'Export this view' }).click();
  await expect(page.locator('#toast')).toHaveText('Copied');
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('graphlume ui export --view pipeline --at services/');
});
```

- [ ] **Step 2: Run and fail** — no button "Export this view".

- [ ] **Step 3: JS** — in `drawBar`, before the `Trace` button:

```js
    h('button', { type: 'button', class: 'quiet-btn', title: 'Copy the command that writes this view as a standalone page', onclick: async () => {
      const view = ['map', 'pipeline', 'radial', 'cluster', 'sequence'].includes(S.view) ? S.view : 'map';
      const at = S.at ? ` --at ${S.at}` : '';
      try { await navigator.clipboard.writeText(`graphlume ui export --view ${view}${at}`); D.toast('Copied'); } catch { D.toast('Copy failed.'); }
    } }, 'Export this view'),
```

- [ ] **Step 4: Pass and commit** — `GOARCH=arm64 go test ./internal/portal/ -count=1 && (cd tests/portal && npx playwright test specs/export-view.spec.ts specs/map-rail.spec.ts specs/dock.spec.ts)`; `git add internal/portal/assets/map.js tests/portal/specs/export-view.spec.ts && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: the map copies the command that exports the view on screen"`

---

## Self-review

**Scope (the index's Plan 5 table) → task:**

| Row | Priority | Task | Test |
|---|---|---|---|
| `scope` task brief on the Refactor Planner | P1 | 5 | `brief.spec.ts` |
| `handoff` capsule with budget, goal, base and Copy | P1 | 6 | `handoff.spec.ts` |
| `policy check` / explain on a Policy & CI page | P1 | 7 (explain from `overview.rules.policy`; `policy explain` is not a report command) | `policy.spec.ts` |
| Multi-repo `estate` page, including the no-estate and broken-estate states | P1 | 1 (fixture), 4 (Go), 9 | `fixture-estate.spec.ts`, `estate.spec.ts`, `TestPortalRuntimeServesAProjectWhoseEstateFileIsBroken` |
| `arch` crossings on Policy & CI plus a map overlay | P2 | 7, 8 | `policy.spec.ts`, `map-arch.spec.ts` |
| `deps`, `vulns`, `licenses`, `sbom` | P2 | 10 | `deps.spec.ts` |
| `diff` between runs | P2 | 3 (Go `rundiff`), 11 | `TestRunDiff*`, `rundiff.spec.ts` |
| `owners`, `bus-factor` on the symbol page | P2 | 12 | `owners.spec.ts` |
| `tour` on Home | P2 | 13 | `tour.spec.ts` |
| `why` via `trace` on map edges and symbol rows | P2 | 14 | `why.spec.ts`, `TestMapEdgeEvidenceLinksToItsWhy` |
| Config page from raw SQL to the `config` tool, paged | P2 | 15 | `config.spec.ts` |
| Status only: compiler proof, keep-current mode, Claude Code registration | P2 | 2 (Go `upkeep`), 16 | `TestUpkeep*`, `upkeep.spec.ts` |
| P3: `--direct-only`, `mentions`, workspace badge, semantic pill, `ps`, effective config, Export this view | P3 | O1 to O5 (optional) | one spec each |

**Every page's contract:** loading (`pending`/`loading`), empty (`nothing` or the tool's summary), error (`failure` with Retry, checked by `failsThenRetries` on each page; `no_index` and `schema_outdated` through plan 3's `call`, checked by `showsTheUpgradeBanner` on the brief and policy pages and by plan 3's `errors.spec.ts` for the shared path), long lists (`pagedInventory` for paged tools: estate, config; `clientPaged` for whole answers: policy violations, crossings, dependencies, findings, licences, components, run changes), widths (every main spec runs at 1280, 1440, 1920 and 2560 and checks `noHorizontalOverflow`), themes (`readsInBothThemes` on brief, handoff, policy, estate, deps, config; every new CSS rule uses tokens, held by `TestEveryColourIsADefinedToken`).

**Placeholder scan:** none. Every step shows the code or the exact command. The fixture's figures (3 links, 11 dependencies, `J. Okafor`) were read from a copy of the fixture on 2026-11-30; the specs match them by pattern where a count could move.

**Names used across tasks:** `metric`, `simpleTable`, `clientPaged`, `FIRST_ROWS` (Task 5), `pending(promise, what, draw, retry)` (Task 6), `sevMark`, `.sev-*` (Task 7), `toolNames`, `pagedInventory({..., onAnswer})` (Task 9), `pathHref` (Task 14), `refreshProof` (Task 16). Plan 3 supplies `call`, `failure(what, err, retry)`, `pagedInventory`, `MORE_ROWS`, `whereCell`, `upgradeBanner`, `.page-count`, `.inv-method`, `.inv-filter`; the specs use plan 3's `open`, `noHorizontalOverflow`, `toolCalls`, `SYM`.

**Findings where the code contradicted the parity notes:** the MCP `diff` tool is a diff compressor, not a run diff (hence `rundiff`); `handoff` takes `budget`/`goal`/`base`, not `max_tokens`/`query`; an index holds one committed run, so "what changed since run N" is usually "nothing to compare inside this index"; a broken estate file took the whole project's portal down (Task 4).

## Dependencies on plans 1 to 4

- **Plan 3 must be merged before any task here** (Task 0 checks): Tasks 5 to 16 call `pagedInventory`, `failure(what, err, retry)`, `whereCell`, the 409 handling in `call` and the banner, and every spec imports `tests/portal/fixtures/portal.ts`. Task 1 edits plan 3's `global-setup.ts`.
- **Plan 4 Task 3** (the hub's 409 contract) is what `showsTheUpgradeBanner` mocks; the mock works without it, the real path needs it. Plan 4 Task 3 also edits `portalRuntime`; Task 4 here changes one line of it, so apply Task 4 after plan 4.
- **Plan 2 Task 7** (`tool list` without an index) is used in Task 3 Step 5; with an index present it is not needed. **Plan 2 Task 11** snake-cases `ConfigKeyUsage`; Task 15 reads only the `config` tool's item envelope, which it does not change.
- **Plan 1** is not needed by any task here.
- Plan 6 Task 12 (repo-switch guard) needs Task 1's second registered project.
