# Studio test harness

End-to-end, audit and visual tests for Studio, the new GraphLume web application. Test-only: Playwright is a dev dependency and ships nowhere. Plan: `docs/internal/studio-ui-implementation-plan.md` (sections 7 and 9). The mock in `internal-notes/docs/design/studio-mock/` is the specification.

## Setup

```sh
cd tests/studio
npm install                      # @playwright/test 1.62.0 only
# Browsers: 1.62.0 uses the Chromium build already in ~/Library/Caches/ms-playwright.
# Only if it is missing: npx playwright install chromium
```

You also need a `graphlume` binary with the `studio` command: `GRAPHLUME_BIN=/path/to/graphlume`, else `<repo>/graphlume`, else `graphlume` on `PATH`.

## Targets

| | Synthetic (default) | the private sandbox (private acceptance) | Self-test |
|---|---|---|---|
| `STUDIO_TARGET` | `synthetic` | `private` | `selftest` |
| Project | `tests/testdata/payments-platform/workspace`, or `STUDIO_PROJECT` | the sandbox copy, `<acceptance>/sandbox` | `tests/studio/selftest/` (static page) |
| Output | `tests/studio/.out/<run id>/` (git-ignored, one folder per run) | `<acceptance>/results/` only | `tests/studio/.out/<run id>/` |
| Use | public CI, every change | before each milestone and cutover | prove the harness itself |

`<acceptance>` is `~/studio-acceptance`, or `STUDIO_ACCEPTANCE_DIR`.

```sh
# Synthetic fixture (public CI). Each worker gets its own workspace, generated with its git history by
# tests/testdata/payments-platform/make-workspace.sh into .out/<run id>/workspace-<n> and indexed there; the repo tree is not touched.
# Runs never share a folder (STUDIO_RUN_ID, or STUDIO_OUT_DIR to choose one), so two runs can go at once.
npm test                         # both viewports: 1280x800 and 1440x960
npm run test:1440
STUDIO_PROJECT=/path/to/other/project npm test

# the private sandbox (private). Never in public CI.
npm run test:private               # = STUDIO_TARGET=private, one worker, output in <acceptance>/results

# Harness self-test: static page, no GraphLume binary needed
npm run selftest
```

Environment: `STUDIO_PROJECT`, `STUDIO_TARGET`, `STUDIO_ACCEPTANCE_DIR`, `GRAPHLUME_BIN`, `STUDIO_ALLOW_WRITES=1` (adds `--allow-writes`), `STUDIO_NO_COPY=1` (with `STUDIO_PROJECT`: serve that folder in place; ignored for the bundled fixture), `STUDIO_RUN_ID` / `STUDIO_OUT_DIR` (name or place this run's output folder), `STUDIO_SEED` (replay the human-style jitter), `STUDIO_SYMBOL` (symbol for Symbol-board rows), `STUDIO_BOARD=Home,Graph` (limit the inventory to boards), `STUDIO_INVENTORY` (other CSV), `STUDIO_MOCK_DIR`.

### Safety rules for the private sandbox (plan 9.0)

These are enforced in `fixtures/env.ts`, which refuses to run when broken, but they are rules for people too.

1. **Never touch the real checkout.** Nothing reads, writes, indexes or opens anything under `~/Documents/ENHANCEMENT` (the real private checkout). Any path with an `ENHANCEMENT` folder, or a symlink into one, is refused. Tests run against the **sandbox clone** (pinned commit `8641cd070e`) with its own index; the real `.graphlume/` is never opened.
2. **Wait for the sandbox index.** With `STUDIO_TARGET=private` the run refuses to start while `<acceptance>/index.log` still reports indexing progress below 100% (override: `STUDIO_SKIP_INDEX_CHECK=1`).
3. **Nothing from the private sandbox enters this repository.** Screenshots, traces, logs, tool output, spacing-audit output, file and symbol names: all of it goes to `<acceptance>/results/`. The config refuses a results folder inside the repository. Failure messages on the private sandbox print counts and tool names, not text (`redact` is on by default).
4. **No stored goldens for the private sandbox.** Read verification compares the screen with a live call to the same tool. Visual baselines are skipped on the private sandbox.
5. **Writes happen on the sandbox only,** and only with `STUDIO_ALLOW_WRITES=1`. Verify the result by compiling or linting the copy.
6. **Do not paste** the private sandbox output into issues, commits or public CI artifacts.

## Layout

```
playwright.config.ts   projects: studio-1280, studio-1440, selftest, baselines
fixtures/              env (targets, safety), server (starts `graphlume studio`), static-server, index (the `test` to import)
helpers/               human-style interaction, settle, diagnostics, focus and Back/Forward checks
audits/                spacing-audit, read-verify, oracle
inventory/             click-inventory loader, one generated test per row, status script
visual/                baselines script, baseline comparison helper, tolerances and masks
baseline/              the 22 board PNGs and the Rail, RailSlim, TopBar crops (from the mock)
selftest/              a tiny page and specs that prove the harness, incl. a deliberately bad page
specs/                 hand-written screen specs go here (`*.spec.ts`)
unit/                  node --test for core/ helpers (not part of this harness)
```

## Writing a spec

```ts
import { test, expect } from '../fixtures';
import { clickByRole, waitForSettled, expectFocusOnHeading } from '../helpers';

test('Overview opens the graph', async ({ page, auditSpacing }) => {
  await page.goto('/#/');
  await waitForSettled(page);
  await clickByRole(page, 'link', 'Graph', { within: { role: 'navigation', name: 'Main navigation' } });
  await waitForSettled(page);
  await expectFocusOnHeading(page, 'Graph');
  expect(await auditSpacing({ fitsViewport: true })).toEqual([]);
});
```

- The `page` from `../fixtures` fails the test on any console error, page error, CSP violation, failed request or HTTP 400+. A by-design failure (the 404 of an unregistered tool, which shows "Not available on this server") is allowed per test with `test.use({ diagOptions: { allowResponses: [{ url: /tools\/vulns/, status: 404 }] } })`. Requests cancelled by leaving a screen (`ERR_ABORTED`) are ignored.
- Find controls **only by role and accessible name** (`byRoleName`, `findControl`, `clickByRole`). A miss is reported as an accessibility defect, and so is a name shared by two controls.
- `humanClick` moves the mouse along a path, pauses, then clicks. `humanType` types with a per-key delay.
- A test that needs no server or browser should import `test` from `@playwright/test` directly: every test using `../fixtures` starts the server.

## Spacing audit (plan 9.5)

`auditSpacing(options?)` runs on the current page (use 1440x960) and returns `Violation[]` (`rule`, `selector`, `message`, `expected`, `actual`). It checks the 0/4/8/12/16/24/32 scale for padding, margin and gaps; `.page` padding 24 and child gap 16; card padding 16; card header 48; list row 48 (dense 40); table cell 8/16; button 32 (small 28); tab 40; sibling cards equal in a row; clipped text without an ellipsis; elements overflowing their card; `style=""` in the served markup (and non-computed properties inline in the DOM); and colours not in the `:root` token palette. Output has selectors and numbers, never page text.

Class names default to the mock's (`.page`, `.card`, `.card-h`, `.row-i`, `.btn`, `.tabs`); pass `selectors` to override. A deliberate height difference between sibling cards is documented with `data-height-reason="..."`. `fitsViewport: true` adds the "content below the viewport / ends early" rules for screens the mock fits in one view.

## Read verification (plan 9.3)

```ts
await expectPanelMatchesTool(page, page.getByRole('region', { name: 'Callers' }), 'callers', { symbol },
  (answer) => ({
    rows: answer.callers.map((c) => [c.name, `${c.file}:${c.line}`, gradeWord(c.confidence)]),
    showing: { shown: answer.callers.length, total: answer.total },
  }));
```

It calls `POST /api/v1/tools/<name>` and compares rows (nothing missing, nothing extra, same order), figures, "Showing n of N" and tool notes. `audits/oracle.ts` has the independent sources for the private sandbox (git, OpenAPI files, govulncheck) and a set diff in which every difference must be classified, never ignored. It is a skeleton: wire each oracle to its screen when that screen is built.

## Click inventory (plan 9.2)

`inventory/inventory.spec.ts` turns every row of `docs/internal/studio-click-inventory.csv` into one test: arrange, locate by role and name, act, assert route, heading, focus and state, then Back and Forward. Rows with no `expected_effect` are reported as **unspecified** (skipped with an annotation; never passed).

```sh
npm run inventory:status          # runs the inventory, prints pass / fail / unspecified per board
npm run inventory:status:static   # no run: counts only
node inventory/status.mjs --strict   # also exit 1 if any row is unspecified
```

The CSV has `board,id,kind,label,goes_to,state_handler` from the mock, and `expected_effect`, `test_id`, `accessible_name` (use `/regex/` for patterns), `role`, `within` (`navigation:Main navigation`; a role alone, `main:`, for the page's one landmark of that role), `arrange` (`goto=#/graph; press=/; type=capture; click=button:Collapse sidebar`) and `note` (why a data row maps to a different fixture control). Besides the clause grammar, `expected_effect` has two whole-row forms: `not-in-product=<reason>` for mock-only annotations (the cover board, the Backend board; skipped and counted apart, never a pass), and `hidden:<capability>; why=<text>` for a control that is hidden while a capability is off (`writes`, a backend phase such as `store`, `tool:<name>`, or a named data condition). A hidden row's test checks that the server reports the capability off and that the control is absent. `npm run inventory:status` prints pass, hidden, not-in-product, fail and unspecified per board. The grammar of `expected_effect` is at the top of `inventory/effect.ts`, for example `route=#/graph?lens=folders; heading=Graph`, `param.lens=functions; selected=true; visible=region:Callers`, `dialog=Search and commands`. Boards without their own `arrange` start from `inventory/boards.ts`.

## Visual baselines (plan 2.2, 9.5)

```sh
npm run baselines     # renders the mock into baseline/: 22 boards at 1440x960 + Rail, RailSlim, TopBar crops
```

The mock needs its canvas runtime (`support.js`), which is not in `internal-notes/docs/design/studio-mock/`. Baselines render from `STUDIO_MOCK_DIR` (default `<acceptance>/mock-render`) through a tiny static server. Fonts are fetched once from the mock's own links and cached in `.out/fontcache/` (shared by runs). In a spec:

```ts
import { expectMatchesBaseline } from '../visual/compare';
await expectMatchesBaseline(page, 'Home');   // masks from visual/masks.json, tolerance from visual/tolerances.json
```

Dynamic text is masked (`[data-dynamic]`, `time`); tolerance is set once per screen in `visual/tolerances.json`. The comparison skips at any size other than 1440x960 and on the private sandbox. A test run never rewrites baselines (`updateSnapshots: 'none'`).

## Traces and reports

Trace on first retry (`retries: 1`), screenshot on failure, JSON and HTML reports, all under the run's output folder (`.out/<run id>/` or `<acceptance>/results/`; the folder of the latest run is written to `.out/LATEST`). Open a report with `npx playwright show-report $(cat .out/LATEST)/report`.
