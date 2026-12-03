# W8: Agent UX, tokens, accuracy calibration and benchmarks

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make every agent-facing default, hook decision, latency figure, precision figure and token claim that GraphLume ships either measured by a reproducible harness or removed.

**Architecture:**
- One `config.DefaultProfile` constant feeds every place that picks an MCP profile. A test pins their agreement.
- The Claude Code hook gains a **PostToolUse recorder** (`graphlume hook post-tool`). It writes two new tables in `.graphlume/hooks.db` (schema v2):
  - `hook_focus`: which file and line a GraphLume answer named, per session;
  - `hook_reads`: how many bytes each Read returned, and whether the hook narrowed it.
- The PreToolUse Read guard reads those tables:
  - the deny names a target line range;
  - a second whole-file Read of the same path in the same session goes through;
  - an opt-in `read_rewrite = "targeted"` narrows the Read with `updatedInput` and **no** `permissionDecision`;
  - a Write interlock blocks a full overwrite of a file whose only Read in the session was narrowed.
- Measurement lives in scripts:
  - `scripts/bench/mcp-latency` (Go): warm MCP p50/p95/p99 per tool, plus cold CLI;
  - `benchmarks/agent/` (bash + Python): a paired `claude -p` harness;
  - `scripts/bench/calibrate` (Go): offline per-release tier calibration.
- The calibration writes a generated Go table into `internal/calibration`. `registry.ApplyCalibration` applies it after `Resolve`, behind `accuracy.calibrated_tiers` (off by default).
- Docs get one §Method and a tag on every precision figure. A Go test lints the user-facing docs.

**Tech Stack:**
- Go 1.26 (toolchain go1.26.11), pure Go, `CGO_ENABLED=0`.
- modernc.org/sqlite v1.56.0.
- `github.com/modelcontextprotocol/go-sdk` v1.8.0 (`CommandTransport` client).
- Claude Code hooks and `claude -p`. Verified against code.claude.com/docs/en/hooks and /cli-reference on 2026-12-02; those pages carry no version stamp.
- Python 3 (stdlib only) for the harness analysis.
- Docker for the bench image.

---

## Corrections to the review

1. **The profile "usage.go:961" is `internal/mcp/usage.go:958-968`** (`(*Server).activeProfile`). It folds `compact` **and** `frontdoor` into `minimal`, not only `compact`.
2. **There are four profile defaults, not three:**
   - `config.Defaults()` sets `MCPProfile: MCPMinimal` at `internal/config/config.go:713` (the constant is declared at `:105`);
   - `setup` uses `"standard"` at `internal/cli/setup.go:27`, `:48` and `:109` (the invalid-value fallback);
   - `init` uses `"compact"` at `internal/cli/init.go:325`, `:328` (fallbacks) and `:407` (flag);
   - `install` (`internal/cli/install.go:527`) writes **no** `--profile`, so the agent gets whatever `serve` defaults to (`config.Defaults()`).
   - `serve_team.go:393` is a token permission scope, not a surface default. It stays `minimal`.
3. **Switching the default to `compact` is user-visible and breaks tests.** I ran the suites on a scratch copy with `config.go:713` set to `MCPCompact`:
   - 36 tests in `internal/mcp` fail, because they build a server from `config.Defaults()` and call named tools;
   - `internal/config` `TestDefaultsAreSafe` fails;
   - 3 tests in `internal/cli` fail: `TestServeWithoutAnIndexAnswersWithWhatToRun`, `TestServeWithoutAnIndexOnlyForALaunchedStdioServer` and `TestWorkspaceDiscoveryWithoutRoots`, all with "unknown tool overview".

   Task 1 includes the test changes. It also changes what a bare `graphlume serve` (and every `install`-written entry) exposes, from 8 named tools to the single front door. Under the master plan's gate 2 this is a user-visible change. The config key that controls it already exists (`mcp.profile`), but the default flips at once, not after a release. **MAINTAINER DECISION D-W8-1:** accept `compact` now (the plan as written), or set `DefaultProfile = MCPMinimal`. That is a one-line change in Task 1 Step 3, and it reverses which flag defaults move.
4. **Hooks facts re-verified** (code.claude.com/docs/en/hooks, 2026-12-02):
   - PostToolUse input carries `tool_name`, `tool_input`, `tool_response`, `tool_use_id`, optional `duration_ms`, and `mcp_server` for MCP tools.
   - **The `tool_response` shape is documented for neither Read nor MCP tools.** So the recorder parses it defensively (Task 6), and the truncation design stays a spike (Task 10).
   - `updatedToolOutput` exists inside `hookSpecificOutput`. A value that does not fit a built-in tool's schema "is ignored and the original output is used".
   - A matcher containing any character outside `[A-Za-z0-9_ ,|-]` is an **unanchored JavaScript regex**. So `mcp__graphlume__.*|Read` would also match `mcp__x__ReadFoo`. Use `^(Read|mcp__graphlume__.*)$`.
   - The default command-hook timeout is 600 s. GraphLume writes `timeout: 5`.
   - In auto mode, a hook-changed input with no decision can be denied ("a hook changed this call's input after auto mode reviewed it"). The page exempts Bash, PowerShell, Monitor, Edit, Write and NotebookEdit, **not Read**. So the ranged rewrite *will* meet that denial in auto mode, and the fallback in Task 9 (the second whole Read passes) is required, not optional.
   - `permissionDecision` takes `allow`, `deny`, `ask` and `defer`.
5. **SWE-bench Verified:** confirmed on openai.com/index/why-we-no-longer-evaluate-swe-bench-verified/, dated **2026-02-23**. Reason: contamination. OpenAI recommends SWE-bench Pro.
6. **`_meta["anthropic/alwaysLoad"]` needs Claude Code v2.1.285 or later** (code.claude.com/docs/en/mcp). GraphLume sets no `_meta` on any tool today (`internal/mcp/frontdoor.go:66-69`), so the eval's third arm needs Task 2.
7. **The calibration does not need W1's `--no-withdraw`.** The heuristic snapshot H is built by `graphlume resolve --accuracy fast --no-scip`. `AccuracyFast` skips both go/types (`internal/cli/resolve.go:231`) and the compiler indexers (`internal/pipeline/compilerindex.go:174`), so nothing is ever withdrawn from H. The compiler truth comes from a **separate clone** resolved with `--accuracy exact`. They are joined on (file, line, target path + FQN), not on row ids. W1's fix is still required for the user-facing `graphlume accuracy` figures that Task 20 re-tags.

---

## File map

| File | Task | Change |
|---|---|---|
| `internal/config/config.go` | 1, 18 | `DefaultProfile` const; `Defaults()` reads it; `accuracy.calibrated_tiers` key |
| `internal/config/profile_default_test.go` | 1 | new: agreement test |
| `internal/config/config_test.go` | 1 | `TestDefaultsAreSafe` reads the constant |
| `internal/cli/setup.go`, `internal/cli/init.go` | 1 | flag defaults and fallbacks read the constant |
| `internal/cli/profile_default_test.go` | 1 | new: flag-default agreement |
| `internal/mcp/usage.go` | 1 | `activeProfile` reports compact/frontdoor truthfully |
| `internal/mcp/usage_profile_test.go` | 1 | new |
| `internal/mcp/testconfig_test.go` | 1 | new: `namedToolsConfig()` |
| `internal/mcp/*_test.go` (14 files) | 1 | `config.Defaults()` → `namedToolsConfig()` |
| `internal/cli/serve_noindex_test.go`, `internal/cli/serve_workspace_test.go` | 1 | pin `minimal` where named tools are called |
| `internal/mcp/frontdoor.go`, `internal/mcp/frontdoor_alwaysload_test.go` | 2 | opt-in `_meta["anthropic/alwaysLoad"]` |
| `internal/mcp/auditsummary.go`, `internal/mcp/auditsummary_test.go` | 3 | 1 ms and 2 ms buckets |
| `scripts/bench/mcp-latency/{main.go,stats.go,stats_test.go,queries-graphlume.json}` | 4 | new |
| `internal/store/hooks_schema.go`, `internal/store/hooks_schema_test.go` | 5 | schema v2 |
| `internal/hookledger/ledger.go`, `internal/hookledger/session.go`, `internal/hookledger/session_test.go` | 5 | focus and read rows, session queries |
| `internal/hookrouter/post.go`, `internal/hookrouter/post_test.go` | 6 | PostToolUse input and focus extraction |
| `internal/cli/hook.go`, `internal/cli/hook_post.go`, `internal/cli/hook_post_test.go` | 6, 8 | `hook post-tool`; ledger adapter |
| `internal/claudeconfig/hooks.go`, `internal/claudeconfig/hooks_post_test.go` | 7 | PostToolUse registration; Write matcher |
| `internal/cli/hook_setup.go` | 7 | registers both hooks |
| `internal/hookrouter/router.go`, `internal/hookrouter/types.go`, `internal/hookrouter/router_session_test.go` | 8, 9 | targeted deny; second read; rewrite; interlock |
| `internal/hookrouter/config.go` | 9 | `read_rewrite` key |
| `internal/cli/hook_capture.go` | 10 | spike: capture one Read `tool_response` |
| `internal/discover/gain.go`, `internal/discover/gain_net_test.go`, `internal/cli/gain.go` | 11 | net Read savings |
| `benchmarks/agent/{run.sh,arms/*.json,block-cli.py,parse_stream.py}` | 12 | new: paired harness |
| `benchmarks/agent/{analyze.py,test_analyze.py,testdata/*.jsonl,stub-claude.sh}` | 13 | new: analysis |
| `benchmarks/agent/{tasks/*.json,validate_tasks.py,PREREG.md}`, `benchmarks/run_agent_eval.sh` | 14 | task set, pre-registration |
| `internal/calibration/{calibration.go,bootstrap.go,tier.go,codegen.go,table_gen.go,*_test.go}` | 15 | new |
| `internal/registry/heuristic_edges.go`, `internal/registry/heuristic_edges_test.go` | 16 | new: the resolver's claims, pre-upgrade |
| `scripts/bench/calibrate/{adjudicate.go,adjudicate_test.go}`; `{main.go,main_test.go}` | 16; 17 | new |
| `scripts/bench/calibrate/{corpus.json,run.sh}` | 17 | new: 20 pinned public repositories; corpus run |
| `internal/registry/calibration_apply.go`, `internal/registry/calibration_apply_test.go` | 18 | new |
| `internal/pipeline/{calibration.go,calibration_test.go,resolve.go}`, `internal/config/{config.go,calibrated_tiers_test.go}`, `internal/cli/{calibration.go,calibration_test.go,root.go}`, `docs/user-manual.md` | 18 | apply after every `Resolve` behind `accuracy.calibrated_tiers` |
| `internal/cli/docs_precision_claims_test.go` | 19 | new: docs lint |
| `README.md`, `BENCHMARKS.md`, `docs/{FAQ.md,WHY_NOT_VECTOR_RAG.md,DESIGN_AND_ARCHITECTURE.md}`, `docs/getting-started/quickstart.md`, `docs/concepts/architecture.md` | 19 | judge/n tags |
| `docs/accuracy.md`, `BENCHMARKS.md`, `docs/BENCHMARKING.md` | 20 | §Method, low-tier reconcile, token-claims rules |
| `bench/{Dockerfile,measure.py,anonymise.py,test_bench.py,run-deterministic.sh,run-agent.sh,README.md,.gitignore}` | 21 | new: `graphlume-bench` package |
| `CHANGELOG.md` | 1, 8, 9, 18 | one line each |

## Dependency order

```
Task 1 ─┐
Task 2 ─┤ (independent; any order)
Task 3 ─┤
Task 4 ─┘ (needs Task 3 only for docs wording)
Task 5 → Task 6 → Task 8 → Task 9
Task 7 ────────────┘ (Task 9 needs 7's Write matcher)
Task 6 → Task 10 (spike)
Task 5, 6 → Task 11
Task 12 → Task 13 → Task 14 (needs Tasks 2, 8, 9 for the arms to exist)
Task 15 → Task 16 → Task 17 (then the maintainer's corpus run fills the table)
Task 15 → Task 18 (also W0 equivalence suite, W3 C5; independent of 16-17)
Task 19 (after W1 doc-claim task) → Task 20 (also after W1 accuracy pre-withdrawal fix)
Task 21 last (needs 4, 12-14, 17)
```

External dependencies:
- **W3 C5** (typed `ResolutionReason` stored in `edges.detail`): Tasks 16-18 key on `edges.detail`. Without C5 the key is free text, and a rename orphans the cell.
- **W1** (accuracy pre-withdrawal fix; removing the F23 lines): Tasks 19 and 20.
- **W0** (equivalence suite): Task 18.

---

## Task 1: One `config.DefaultProfile` read everywhere, with an agreement test

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/config/config.go:91-118` and `:698-720`;
  - `internal/cli/setup.go:15-50` and `:100-115`;
  - `internal/cli/init.go:315-330` and `:395-410`;
  - `internal/mcp/usage.go:940-968`;
  - `internal/cli/agentserver.go:27-33`.
- Do not touch: `internal/cli/serve_team.go` (its `minimal` is a token scope, not a surface default), `internal/cli/install.go` (its empty default is correct: it defers to `serve`).
- Done when: `go vet ./... && go test -race ./internal/config/... ./internal/mcp/... ./internal/cli/...` passes.

**Files:**
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `internal/cli/setup.go`, `internal/cli/init.go`, `internal/mcp/usage.go`, the 14 `internal/mcp/*_test.go` files listed in Step 6, `internal/cli/serve_noindex_test.go`, `internal/cli/serve_workspace_test.go`, `CHANGELOG.md`.
- Create: `internal/cli/profile_default_test.go`, `internal/mcp/usage_profile_test.go`, `internal/mcp/testconfig_test.go`.

- [ ] **Step 1: Write the failing agreement test**

Create `internal/cli/profile_default_test.go`:

```go
package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestDefaultProfileAgreement: every command that picks an MCP profile when
// the user names none picks config.DefaultProfile. They disagreed four ways
// (minimal, standard, compact, and install deferring to serve's minimal).
func TestDefaultProfileAgreement(t *testing.T) {
	want := string(config.DefaultProfile)
	if !config.DefaultProfile.Valid() {
		t.Fatalf("DefaultProfile %q is not a valid profile", want)
	}
	if got := config.Defaults().MCPProfile; got != config.DefaultProfile {
		t.Errorf("config.Defaults().MCPProfile = %q, want %q", got, want)
	}
	g := &Global{}
	for name, def := range map[string]string{
		"setup": newSetupCmd(g).Flags().Lookup("profile").DefValue,
		"init":  newInitCmd(g).Flags().Lookup("profile").DefValue,
	} {
		if def != want {
			t.Errorf("%s --profile default = %q, want %q", name, def, want)
		}
	}
	// install and serve name no profile: the agent then gets config.Defaults(),
	// which is DefaultProfile. Pinning one here would be a fifth default.
	for name, def := range map[string]string{
		"install": newInstallCmd(g).Flags().Lookup("profile").DefValue,
		"serve":   newServeCmd(g).Flags().Lookup("profile").DefValue,
	} {
		if def != "" {
			t.Errorf("%s --profile default = %q, want empty (defer to config)", name, def)
		}
	}
}
```

Create `internal/mcp/usage_profile_test.go`:

```go
package mcp

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// activeProfile reports the profile the server was built with. It folded
// compact and frontdoor into minimal, so `stats` named a surface of 8 tools
// for a server exposing one.
func TestActiveProfileReportsCompact(t *testing.T) {
	ctx := context.Background()
	for p, want := range map[config.MCPProfile]config.MCPProfile{
		config.MCPCompact:   config.MCPCompact,
		config.MCPFrontdoor: config.MCPCompact,
		config.MCPMinimal:   config.MCPMinimal,
		config.MCPStandard:  config.MCPStandard,
		config.MCPFull:      config.MCPFull,
		"":                  config.MCPMinimal, // profileTools serves minimal for unset
	} {
		db, err := store.OpenMemory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Defaults()
		cfg.MCPProfile = p
		srv, err := New(Deps{Registry: registry.New(db), Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		if got := srv.activeProfile(); got != want {
			t.Errorf("profile %q: activeProfile = %q, want %q", p, got, want)
		}
		_ = db.Close()
	}
}
```

- [ ] **Step 2: Run them and watch them fail**

```bash
go test ./internal/cli/ -run TestDefaultProfileAgreement -count=1
go test ./internal/mcp/ -run TestActiveProfileReportsCompact -count=1
```

Expected:
- the first fails to compile with `undefined: config.DefaultProfile`;
- after Step 3 it fails with `setup --profile default = "standard"`;
- the second fails with `profile "compact": activeProfile = "minimal", want "compact"`.

- [ ] **Step 3: Add the constant and make `Defaults()` read it**

In `internal/config/config.go`, change the `MCPMinimal` comment at `:105`. Replace `// the default: lookup, search and task context` with `// lookup, search and task context`. Then add directly after the `const ( … )` block that ends at `:110`:

```go
// DefaultProfile is the MCP profile used when nothing chooses one: what
// `serve` exposes without --profile or mcp.profile, and therefore what an
// entry written by `install` gets, and what `init` and `setup` write into an
// agent's configuration. One constant, so the commands cannot drift apart
// again; TestDefaultProfileAgreement (internal/cli) fails if one does.
//
// compact for now: it is what `init` has written since v1.0.0. Whether
// minimal or compact with anthropic/alwaysLoad serves agents better is decided
// by the paired agent eval (benchmarks/agent), not by schema size: Claude Code
// defers tool schemas by default, so their size is not paid per request there.
const DefaultProfile = MCPCompact
```

At `:713` replace `MCPProfile:         MCPMinimal,` with `MCPProfile:         DefaultProfile,`.

In `internal/config/config_test.go:29-31` replace the check with:

```go
	if c.MCPProfile != DefaultProfile {
		t.Errorf("default MCP profile = %q, want DefaultProfile %q", c.MCPProfile, DefaultProfile)
	}
```

- [ ] **Step 4: Make `setup` and `init` read it**

`internal/cli/setup.go`:
- `:27`: `profile: "standard",` → `profile: string(config.DefaultProfile),`
- `:48`: change the flag default `"standard"` to `string(config.DefaultProfile)`.
- `:109`: the invalid-value fallback `serverArgs = append(serverArgs, "--profile", "standard")` → `serverArgs = append(serverArgs, "--profile", string(config.DefaultProfile))`.

`internal/cli/init.go`:
- `:325` and `:328`: replace `"compact"` with `string(config.DefaultProfile)`.
- `:407`: change the flag default `"compact"` to `string(config.DefaultProfile)`.

- [ ] **Step 5: Fix `activeProfile`**

Replace `internal/mcp/usage.go:958-968` with:

```go
// activeProfile names the profile this server was built with. frontdoor is
// compact's alias and is reported as compact; an unset or unknown profile is
// served as minimal (see profileTools), so it is reported as minimal.
func (s *Server) activeProfile() config.MCPProfile {
	switch p := s.deps.Config.MCPProfile; p {
	case config.MCPStandard, config.MCPFull, config.MCPCompact:
		return p
	case config.MCPFrontdoor:
		return config.MCPCompact
	default:
		return config.MCPMinimal
	}
}
```

- [ ] **Step 6: Keep the existing tests on the surface they test**

Create `internal/mcp/testconfig_test.go`:

```go
package mcp

import "github.com/satyendrakumarsingh/graphlume/internal/config"

// namedToolsConfig is config.Defaults() on the minimal profile. Most tests in
// this package call named tools (callers, search, overview) and were written
// when minimal was the default; DefaultProfile is now compact, a single front
// door, so they pin the surface they exercise instead of inheriting it.
func namedToolsConfig() config.Config {
	c := config.Defaults()
	c.MCPProfile = config.MCPMinimal
	return c
}
```

Then replace every `config.Defaults()` in `internal/mcp/*_test.go` except `prompt_test.go:34` (which reads only `PromptGrounding`) and `testconfig_test.go` itself:

```bash
for f in confidence_cap capabilities discovery_scope dedup descriptions editing handoff perf_bench prompt_large resources server structure staging usage; do
  sed -i.bak 's/config\.Defaults()/namedToolsConfig()/g' internal/mcp/${f}_test.go && rm internal/mcp/${f}_test.go.bak
done
go vet ./internal/mcp/ 2>&1 | grep 'imported and not used' || true
```

For each file the vet line names, delete its now-unused `"github.com/satyendrakumarsingh/graphlume/internal/config"` import.

In `internal/cli/serve_workspace_test.go:22` change `agentServerOptions{}` to `agentServerOptions{Profile: config.MCPMinimal}`, and add the `config` import if missing.

In `internal/cli/serve_noindex_test.go`:
- `:33`: `agentServerOptions{}` → `agentServerOptions{Profile: config.MCPMinimal}`;
- `:131`: `run(t, root, "serve", "--list-tools")` → `run(t, root, "serve", "--list-tools", "--profile", "minimal")`.

These tests call `overview` by name, and on `compact` only `graphlume` exists.

- [ ] **Step 7: Run the tests**

```bash
go test ./internal/cli/ -run 'TestDefaultProfileAgreement|TestServeWithoutAnIndex|TestWorkspaceDiscoveryWithoutRoots' -count=1
go test ./internal/mcp/ ./internal/config/ -count=1
```

Expected: `ok` for all three packages. If another `internal/mcp` test still fails with `unknown tool`, it builds its config some other way. Pin `MCPProfile = config.MCPMinimal` in that test, and report the file.

- [ ] **Step 8: CHANGELOG**

Under the unreleased v1.1.0 section of `CHANGELOG.md`, add:

```markdown
- MCP: one default profile, `compact`, for `serve`, `install`, `init` and `setup` (they were `minimal`, `minimal`, `compact` and `standard`). Set `mcp.profile: minimal` in `.graphlume.yml`, or pass `--profile`, to keep the named tools. `stats` now reports `compact` instead of calling it `minimal`.
```

- [ ] **Step 9: Verify and commit**

```bash
go vet ./... && go test -race ./internal/config/... ./internal/mcp/... ./internal/cli/...
git add internal/config internal/cli/setup.go internal/cli/init.go internal/cli/profile_default_test.go \
  internal/cli/serve_noindex_test.go internal/cli/serve_workspace_test.go internal/mcp CHANGELOG.md
git commit -m "mcp: one default profile for serve, install, init and setup, and stats names it truthfully"
```

---

## Task 2: Opt-in `anthropic/alwaysLoad` on the front door (for the eval's third arm)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/mcp/frontdoor.go:52-70`;
  - `internal/cli/prefix_stability_test.go:30-60`;
  - `~/go/pkg/mod/github.com/modelcontextprotocol/go-sdk@v1.8.0/mcp/protocol.go:1895-1900` (`Tool.Meta`).
- Do not touch: the profile lists in `internal/mcp/server.go`.
- Done when: `go test -race ./internal/mcp/ -run 'AlwaysLoad|Prefix'` and `go test ./internal/cli/ -run Prefix` pass.

**Files:**
- Modify: `internal/mcp/frontdoor.go`
- Create: `internal/mcp/frontdoor_alwaysload_test.go`

- [ ] **Step 1: Write the failing test**

```go
package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func frontDoorListing(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := config.Defaults()
	cfg.MCPProfile = config.MCPCompact
	srv, err := New(Deps{Registry: registry.New(db), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	res, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Tools)
	return string(b)
}

// Off by default: an unchanged tool listing keeps the prompt-cache prefix.
func TestFrontDoorHasNoMetaByDefault(t *testing.T) {
	t.Setenv("GRAPHLUME_MCP_ALWAYS_LOAD", "")
	if s := frontDoorListing(t); strings.Contains(s, "alwaysLoad") {
		t.Fatalf("front door carries _meta without the opt-in: %s", s)
	}
}

// GRAPHLUME_MCP_ALWAYS_LOAD=1 asks Claude Code (v2.1.285+) to load the front
// door up front instead of deferring it behind tool search.
func TestFrontDoorAlwaysLoadOptIn(t *testing.T) {
	t.Setenv("GRAPHLUME_MCP_ALWAYS_LOAD", "1")
	if s := frontDoorListing(t); !strings.Contains(s, `"_meta":{"anthropic/alwaysLoad":true}`) {
		t.Fatalf("front door listing lacks the opt-in _meta: %s", s)
	}
}
```

If `(*Server).Run` is not the method that serves a transport, use the one `internal/mcp/server_test.go:46-60` uses, and report it.

- [ ] **Step 2: Run the test**

`go test ./internal/mcp/ -run AlwaysLoad -count=1`. Expected: `TestFrontDoorAlwaysLoadOptIn` FAILs, and the default test passes.

- [ ] **Step 3: Implement**

In `internal/mcp/frontdoor.go`, change the `addTool` call at `:66-69` to:

```go
	addTool(s, allowed, &sdk.Tool{
		Meta:        frontDoorMeta(),
		Name:        "graphlume",
		Description: descs["graphlume"],
	}, s.graphlumeFrontdoor)
```

and add, with `"os"` in the imports:

```go
// frontDoorMeta is the front door's _meta. Empty unless
// GRAPHLUME_MCP_ALWAYS_LOAD=1: then Claude Code (v2.1.285 or later) loads
// the tool's schema at session start instead of deferring it behind tool
// search. It exists for the profile arm of the agent eval
// (benchmarks/agent); the default is chosen from that eval's result.
func frontDoorMeta() sdk.Meta {
	if os.Getenv("GRAPHLUME_MCP_ALWAYS_LOAD") != "1" {
		return nil
	}
	return sdk.Meta{"anthropic/alwaysLoad": true}
}
```

- [ ] **Step 4: Run the tests**

```bash
go test ./internal/mcp/ -run 'AlwaysLoad|Prefix' -count=1
go test ./internal/cli/ -run Prefix -count=1
```

Expected: PASS.

- [ ] **Step 5: Verify and commit**

```bash
go vet ./... && go test -race ./internal/mcp/...
git add internal/mcp/frontdoor.go internal/mcp/frontdoor_alwaysload_test.go
git commit -m "mcp: GRAPHLUME_MCP_ALWAYS_LOAD=1 asks Claude Code to load the front door up front"
```

---

## Task 3: 1 ms and 2 ms latency buckets in the audit summary

**Agent brief**
- Model: sonnet
- Read first: `internal/mcp/auditsummary.go:176-266`, `internal/mcp/xray_test.go:150-170`, `internal/cli/stats.go:500-516`.
- Do not touch: `internal/mcp/audit.go` (`DurationMS` stays whole milliseconds; a sub-millisecond call records 0 and falls in the ≤1 ms bucket).
- Done when: `go test -race ./internal/mcp/ ./internal/cli/ -run 'Audit|Stats|Xray|Latency'` passes.

**Files:**
- Modify: `internal/mcp/auditsummary.go`
- Create: `internal/mcp/auditsummary_buckets_test.go`

- [ ] **Step 1: Write the failing test**

```go
package mcp

import (
	"strings"
	"testing"
	"time"
)

// The first bucket was ≤5 ms, so a 1 ms answer and a 5 ms one read the same.
// Warm answers are in that range; the histogram must resolve them.
func TestAuditPercentilesResolveOneAndTwoMilliseconds(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var evs []AuditEvent
	for i, ms := range []int64{0, 1, 1, 1, 1, 1, 1, 1, 2, 4} {
		evs = append(evs, AuditEvent{Time: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: "s", Transport: "mcp", Tool: "explore", Outcome: "ok", DurationMS: ms})
	}
	sum, err := SummarizeAudit(strings.NewReader(auditLog(t, evs)), AuditSummaryOptions{Session: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Tools) != 1 {
		t.Fatalf("tools: %+v", sum.Tools)
	}
	got := sum.Tools[0]
	if got.P50MS != 1 || got.P95MS != 5 || got.P99MS != 5 {
		t.Fatalf("p50/p95/p99 = %d/%d/%d, want 1/5/5", got.P50MS, got.P95MS, got.P99MS)
	}
}

func TestLatencyBucketBoundsAscend(t *testing.T) {
	prev := int64(0)
	for i, b := range latencyBucketBounds[:latencyBuckets-1] {
		if b <= prev {
			t.Fatalf("bound %d = %d not above %d", i, b, prev)
		}
		prev = b
	}
	if latencyBucketBounds[0] != 1 || latencyBucketBounds[1] != 2 || latencyBucketBounds[latencyBuckets-1] != -1 {
		t.Fatalf("bounds = %v", latencyBucketBounds)
	}
}
```

(Ten calls: the 50th percentile is the 5th call, which is 1 ms. The 95th and 99th are the 10th call, 4 ms, which falls in the ≤5 bucket.)

- [ ] **Step 2: Run the test**

`go test ./internal/mcp/ -run 'OneAndTwo|BoundsAscend' -count=1`. Expected: FAIL with `p50/p95/p99 = 5/5/5` and `bounds = [5 10 …]`.

- [ ] **Step 3: Implement**

Replace `internal/mcp/auditsummary.go:176-180` with:

```go
// latencyBucketBounds are the upper bounds of the latency histogram, in
// milliseconds; the last bucket holds everything slower than 60 s. The 1 and
// 2 ms buckets exist because warm answers land there: with 5 ms as the first
// bound a 1 ms and a 5 ms answer were the same number.
var latencyBucketBounds = [latencyBuckets]int64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000, -1}

const latencyBuckets = 16
```

- [ ] **Step 4: Run the tests**

```bash
go test ./internal/mcp/ ./internal/cli/ -run 'Audit|Stats|Xray|Latency|OneAndTwo|BoundsAscend' -count=1
```

Expected: PASS. If a test in `internal/cli` pins a rendered `<=5ms` for a sub-5 ms fixture, update its expectation to the new bound, and name it in the commit body.

- [ ] **Step 5: Verify and commit**

```bash
go vet ./... && go test -race ./internal/mcp/... ./internal/cli/...
git add internal/mcp/auditsummary.go internal/mcp/auditsummary_buckets_test.go
git commit -m "stats: latency percentiles resolve 1 ms and 2 ms answers"
```

---

## Task 4: `scripts/bench/mcp-latency`: warm MCP round trip per tool, and cold CLI

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/mcp/server_test.go:40-115` (client usage);
  - `~/go/pkg/mod/github.com/modelcontextprotocol/go-sdk@v1.8.0/mcp/cmd.go:18-30`;
  - `scripts/bench/impactaccuracy/main.go:1-80` (house style for bench programs);
  - `internal/mcp/explore.go:15-25`, `internal/mcp/search.go:15-20`, `internal/mcp/taskcontext.go:20-25` (argument names).
- Do not touch: anything under `internal/`.
- Done when: `go vet ./scripts/bench/mcp-latency/ && go test ./scripts/bench/mcp-latency/` pass, and the manual smoke run in Step 5 prints the JSON shape.

**Files:**
- Create: `scripts/bench/mcp-latency/main.go`, `scripts/bench/mcp-latency/stats.go`, `scripts/bench/mcp-latency/stats_test.go`, `scripts/bench/mcp-latency/queries-graphlume.json`

- [ ] **Step 1: Write the failing test**

`scripts/bench/mcp-latency/stats_test.go`:

```go
package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPercentilesNearestRank(t *testing.T) {
	var ds []time.Duration
	for i := 1; i <= 100; i++ {
		ds = append(ds, time.Duration(i)*time.Millisecond)
	}
	p := percentiles(ds)
	if p.P50 != 50 || p.P95 != 95 || p.P99 != 99 || p.N != 100 {
		t.Fatalf("got %+v", p)
	}
	if p := percentiles(nil); p.N != 0 || p.P50 != 0 {
		t.Fatalf("empty: %+v", p)
	}
}

func TestPercentilesKeepMicroseconds(t *testing.T) {
	p := percentiles([]time.Duration{1500 * time.Microsecond})
	if p.P50 != 1.5 {
		t.Fatalf("p50 = %v ms, want 1.5", p.P50)
	}
}

// The report's field names are what docs and graphlume-bench read.
func TestReportShape(t *testing.T) {
	r := Report{Build: "v", Project: "p", Calls: 1, Tools: []ToolLatency{{Tool: "explore", Latency: percentiles([]time.Duration{time.Millisecond})}},
		ColdCLI: []ColdRun{{Args: []string{"callers", "X"}, Latency: percentiles([]time.Duration{time.Second})}}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"build"`, `"project"`, `"machine"`, `"date"`, `"calls_per_tool"`, `"tools"`, `"tool"`, `"p50_ms"`, `"p95_ms"`, `"p99_ms"`, `"n"`, `"errors"`, `"cold_cli"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("report lacks %s: %s", k, b)
		}
	}
}
```

- [ ] **Step 2: Run the test**

`go test ./scripts/bench/mcp-latency/`. Expected: FAIL, `undefined: percentiles`.

- [ ] **Step 3: Implement `stats.go`**

```go
package main

import (
	"sort"
	"time"
)

// Latency is a distribution in milliseconds, nearest-rank percentiles, with
// microsecond resolution kept.
type Latency struct {
	N    int     `json:"n"`
	P50  float64 `json:"p50_ms"`
	P95  float64 `json:"p95_ms"`
	P99  float64 `json:"p99_ms"`
	Mean float64 `json:"mean_ms"`
	Max  float64 `json:"max_ms"`
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func percentiles(ds []time.Duration) Latency {
	if len(ds) == 0 {
		return Latency{}
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	rank := func(q float64) time.Duration {
		i := int(q*float64(len(s))+0.999999) - 1
		if i < 0 {
			i = 0
		}
		if i >= len(s) {
			i = len(s) - 1
		}
		return s[i]
	}
	var sum time.Duration
	for _, d := range s {
		sum += d
	}
	return Latency{N: len(s), P50: ms(rank(0.50)), P95: ms(rank(0.95)), P99: ms(rank(0.99)),
		Mean: ms(sum / time.Duration(len(s))), Max: ms(s[len(s)-1])}
}

// Machine is what the numbers were measured on.
type Machine struct {
	OS      string  `json:"os"`
	Arch    string  `json:"arch"`
	CPUs    int     `json:"cpus"`
	LoadAvg string  `json:"load_avg,omitempty"`
}

// ToolLatency is one tool's warm round trip: request written to response read,
// over stdio, on a server that already answered Warmup calls.
type ToolLatency struct {
	Tool    string  `json:"tool"`
	Errors  int     `json:"errors"`
	Latency Latency `json:"latency"`
}

// ColdRun is one CLI command run as a new process each time.
type ColdRun struct {
	Args    []string `json:"args"`
	Errors  int      `json:"errors"`
	Latency Latency  `json:"latency"`
}

// Report is the whole result. Every figure is measured on the run; none is
// fixed in this program.
type Report struct {
	Build   string        `json:"build"`
	Project string        `json:"project"`
	Machine Machine       `json:"machine"`
	Date    string        `json:"date"`
	Profile string        `json:"profile"`
	Warmup  int           `json:"warmup"`
	Calls   int           `json:"calls_per_tool"`
	Tools   []ToolLatency `json:"tools"`
	ColdCLI []ColdRun     `json:"cold_cli"`
}
```

- [ ] **Step 4: Implement `main.go` and the query mix**

`scripts/bench/mcp-latency/queries-graphlume.json` (for GraphLume's own repository; for another repository, write a file of the same shape):

```json
{
  "mcp": [
    {"tool": "overview", "args": {}},
    {"tool": "search",   "args": {"query": "Resolve"}},
    {"tool": "symbol",   "args": {"name": "Resolve"}},
    {"tool": "callers",  "args": {"name": "Resolve"}},
    {"tool": "explore",  "args": {"name": "Resolve"}},
    {"tool": "context",  "args": {"task": "Add a retry to the hook ledger write"}}
  ],
  "cli": [
    ["--json", "callers", "Resolve"],
    ["--json", "search", "Resolve"]
  ]
}
```

`scripts/bench/mcp-latency/main.go`:

```go
// mcp-latency measures what an agent waits for: the warm MCP round trip per
// tool (request written to response read, over stdio, to one long-lived
// `graphlume serve`), and next to it the cold CLI (a new process per answer).
//
//	go run ./scripts/bench/mcp-latency -bin ./graphlume -project /path/to/repo \
//	    -queries scripts/bench/mcp-latency/queries-graphlume.json -n 500 > latency.json
//
// The project must already be indexed. Nothing is written to it: serve runs
// with --profile full and no audit log. No threshold is checked here, in line
// with the repository's no-gate rule for measurements.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type queries struct {
	MCP []struct {
		Tool string         `json:"tool"`
		Args map[string]any `json:"args"`
	} `json:"mcp"`
	CLI [][]string `json:"cli"`
}

func main() {
	bin := flag.String("bin", "graphlume", "graphlume binary")
	project := flag.String("project", ".", "indexed repository")
	qfile := flag.String("queries", "scripts/bench/mcp-latency/queries-graphlume.json", "query mix")
	n := flag.Int("n", 200, "measured calls per tool")
	warm := flag.Int("warmup", 20, "unmeasured calls per tool first")
	cold := flag.Int("cold", 10, "runs per cold CLI command")
	flag.Parse()
	if err := run(*bin, *project, *qfile, *n, *warm, *cold); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-latency:", err)
		os.Exit(1)
	}
}

func run(bin, project, qfile string, n, warm, cold int) error {
	raw, err := os.ReadFile(qfile) //nolint:gosec // a path the operator names
	if err != nil {
		return err
	}
	var q queries
	if err := json.Unmarshal(raw, &q); err != nil {
		return fmt.Errorf("%s: %w", qfile, err)
	}
	ver, _ := exec.Command(bin, "--version").Output() //nolint:gosec
	rep := Report{Build: strings.TrimSpace(string(ver)), Project: project, Profile: "full", Warmup: warm, Calls: n,
		Date: time.Now().UTC().Format(time.RFC3339),
		Machine: Machine{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), LoadAvg: loadAvg()}}

	ctx := context.Background()
	cmd := exec.Command(bin, "--project", project, "serve", "--profile", "full") //nolint:gosec
	cmd.Env = append(os.Environ(), "GRAPHLUME_AUDIT_LOG=")
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "mcp-latency", Version: "1"}, nil).
		Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return fmt.Errorf("start serve: %w", err)
	}
	defer func() { _ = sess.Close() }()

	for _, c := range q.MCP {
		tl := ToolLatency{Tool: c.Tool}
		var ds []time.Duration
		for i := 0; i < warm+n; i++ {
			start := time.Now()
			res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: c.Tool, Arguments: c.Args})
			d := time.Since(start)
			if err != nil || res.IsError {
				tl.Errors++
				continue
			}
			if i >= warm {
				ds = append(ds, d)
			}
		}
		tl.Latency = percentiles(ds)
		rep.Tools = append(rep.Tools, tl)
	}
	for _, args := range q.CLI {
		cr := ColdRun{Args: args}
		var ds []time.Duration
		for i := 0; i < cold; i++ {
			c := exec.Command(bin, append([]string{"--project", project}, args...)...) //nolint:gosec
			start := time.Now()
			if err := c.Run(); err != nil {
				cr.Errors++
				continue
			}
			ds = append(ds, time.Since(start))
		}
		cr.Latency = percentiles(ds)
		rep.ColdCLI = append(rep.ColdCLI, cr)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// loadAvg is the 1/5/15-minute load, where the platform reports one.
func loadAvg() string {
	out, err := exec.Command("uptime").Output()
	if err != nil {
		return ""
	}
	s := string(out)
	if i := strings.Index(s, "load average"); i >= 0 {
		return strings.TrimSpace(s[i:])
	}
	return ""
}
```

Before relying on `GRAPHLUME_AUDIT_LOG=` and `--version`, check them with `grep -n GRAPHLUME_AUDIT_LOG internal/cli/agentserver.go` and `go run ./cmd/graphlume --version`. If the root command has no `--version`, use `version` as the subcommand.

- [ ] **Step 5: Run the tests and a smoke run**

```bash
go test ./scripts/bench/mcp-latency/ -count=1
go build -o /tmp/gl ./cmd/graphlume
D=$(mktemp -d) && git clone -q --depth 1 https://github.com/spf13/cobra "$D/cobra" \
  && (cd "$D/cobra" && /tmp/gl init && /tmp/gl index && /tmp/gl resolve --accuracy fast) \
  && printf '{"mcp":[{"tool":"overview","args":{}},{"tool":"callers","args":{"name":"Execute"}}],"cli":[["--json","callers","Execute"]]}' > "$D/q.json" \
  && go run ./scripts/bench/mcp-latency -bin /tmp/gl -project "$D/cobra" -queries "$D/q.json" -n 50 -warmup 5 -cold 3
```

Expected: the tests print `ok`. The smoke run prints JSON with `tools[0].tool = "overview"`, non-zero `latency.n = 50` and `errors = 0`, and a `cold_cli` row. It indexes a throwaway clone in a temp dir, never a real project.

- [ ] **Step 6: Commit**

```bash
go vet ./scripts/bench/mcp-latency/
git add scripts/bench/mcp-latency
git commit -m "bench: mcp-latency measures the warm MCP round trip per tool next to the cold CLI"
```

---

## Task 5: hooks.db schema v2: focus and read rows, with session queries

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/store/hooks_schema.go` (all, 125 lines);
  - `internal/hookledger/ledger.go` (all, 202 lines);
  - `internal/hookledger/ledger_test.go:14-66`;
  - `internal/store/deps_schema.go:98-113` (`depsVersion`).
- Do not touch: the `hook_rewrites` table or its CHECK constraint. Adding a route would need a table rebuild. New facts go in new tables.
- Done when: `go test -race ./internal/store/ ./internal/hookledger/` passes.

**Files:**
- Modify: `internal/store/hooks_schema.go`, `internal/hookledger/ledger.go` (`Prune` only)
- Create: `internal/store/hooks_schema_v2_test.go`, `internal/hookledger/session.go`, `internal/hookledger/session_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/store/hooks_schema_v2_test.go`:

```go
package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// The v1 schema as v1.1.0-dev shipped it, so the upgrade is tested from the
// real starting point and not from whatever the current DDL says.
const hooksV1DDL = `
CREATE TABLE IF NOT EXISTS hook_rewrites (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id       TEXT    NOT NULL DEFAULT '',
    ts               INTEGER NOT NULL,
    tool_name        TEXT    NOT NULL,
    orig_cmd_hash    TEXT    NOT NULL CHECK (length(orig_cmd_hash) = 64),
    route_target     TEXT    NOT NULL CHECK (route_target IN
                     ('wrap_compress','semantic_diff','read_guard','grep_guard','passthrough')),
    raw_bytes        INTEGER NOT NULL DEFAULT 0 CHECK (raw_bytes >= 0),
    compressed_bytes INTEGER NOT NULL DEFAULT 0 CHECK (compressed_bytes >= 0),
    exit_code        INTEGER,
    tee_path         TEXT    NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS schema_version (id INTEGER PRIMARY KEY CHECK (id = 1), version INTEGER NOT NULL);
INSERT INTO schema_version (id, version) VALUES (1, 1);
`

func TestHooksV1FileUpgradesToV2(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hooks.db")
	db, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, hooksV1DDL); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// A v1 file is still readable by a v2 build: `gain` and `doctor` open it
	// read-only before any hook has written to it.
	ro, err := OpenHooksDBReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("read-only open of a v1 ledger: %v", err)
	}
	_ = ro.Close()

	rw, err := OpenHooksDB(ctx, path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	var n, v int
	if err := rw.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('hook_focus','hook_reads')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("new tables: %d, %v", n, err)
	}
	if err := rw.QueryRowContext(ctx, `SELECT version FROM schema_version WHERE id = 1`).Scan(&v); err != nil || v != 2 {
		t.Fatalf("version %d, %v", v, err)
	}
}
```

`internal/hookledger/session_test.go`:

```go
package hookledger

import (
	"context"
	"testing"
	"time"
)

func TestFocusIsPerSessionAndFile(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	t0 := time.Unix(1_800_000_000, 0)
	key := PathKey("internal/a.go")
	RecordFocus(ctx, root, []Focus{
		{Session: "s1", Time: t0, PathKey: key, Line: 120},
		{Session: "s1", Time: t0, PathKey: key, Line: 400}, // a later item of the same answer
		{Session: "s2", Time: t0, PathKey: key, Line: 7},
	})
	RecordFocus(ctx, root, []Focus{{Session: "s1", Time: t0.Add(time.Minute), PathKey: key, Line: 300}})
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, ok, err := l.LastFocus(ctx, "s1", key, t0)
	if err != nil || !ok || f.Line != 300 {
		t.Fatalf("newest answer's first mention: %+v %v %v", f, ok, err)
	}
	if _, ok, _ := l.LastFocus(ctx, "s1", key, t0.Add(2*time.Minute)); ok {
		t.Fatal("a focus older than the window was returned")
	}
	if _, ok, _ := l.LastFocus(ctx, "s3", key, t0); ok {
		t.Fatal("another session's focus was returned")
	}
}

func TestDeniedReadAndNarrowedUnread(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	t0 := time.Unix(1_800_000_000, 0)
	h := Hash("/repo/big.go")
	Record(ctx, root, Row{Session: "s1", Time: t0, Tool: "Read", Hash: h, Route: RouteRead, Raw: 40000, Compressed: 2000})
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: h, Ranged: true, Rewritten: true})
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := l.DeniedRead(ctx, "s1", h, t0); err != nil || !ok {
		t.Fatalf("denied read: %v %v", ok, err)
	}
	if ok, _ := l.DeniedRead(ctx, "s2", h, t0); ok {
		t.Fatal("another session's deny counted")
	}
	if ok, err := l.NarrowedUnread(ctx, "s1", h); err != nil || !ok {
		t.Fatalf("narrowed and not read in full: %v %v", ok, err)
	}
	_ = l.Close()
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0.Add(time.Second), Hash: h, Bytes: 36000})
	l, _ = OpenReadOnly(ctx, root)
	defer l.Close()
	if ok, _ := l.NarrowedUnread(ctx, "s1", h); ok {
		t.Fatal("a full Read after the narrowed one did not clear the interlock")
	}
	reads, err := l.ReadsSince(ctx, t0)
	if err != nil || len(reads) != 2 || reads[1].Bytes != 36000 || !reads[0].Rewritten {
		t.Fatalf("reads: %+v %v", reads, err)
	}
}

// A ledger written by v1 has no session tables: every question answers "not
// known", never an error that would make the hook fail.
func TestSessionQueriesOnALedgerWithoutTheTables(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	Record(ctx, root, Row{Session: "s", Time: time.Unix(1, 0), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough})
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.ExecContext(ctx, `DROP TABLE hook_focus; DROP TABLE hook_reads`); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.NarrowedUnread(ctx, "s", Hash("x")); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if _, ok, err := l.LastFocus(ctx, "s", PathKey("a"), time.Unix(0, 0)); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if r, err := l.ReadsSince(ctx, time.Unix(0, 0)); len(r) != 0 || err != nil {
		t.Fatalf("%v %v", r, err)
	}
	_ = l.Close()
}
```

- [ ] **Step 2: Run the tests**

```bash
go test ./internal/store/ -run HooksV1 -count=1
go test ./internal/hookledger/ -count=1
```

Expected:
- store: FAIL, `new tables: 0`;
- hookledger: build failure, `undefined: PathKey`.

- [ ] **Step 3: Implement schema v2**

In `internal/store/hooks_schema.go`:
- set `const HooksSchemaVersion = 2`;
- add this comment line above it: `// v2 adds hook_focus and hook_reads (the PostToolUse recorder).`;
- append to `HooksSchemaDDL`, before the closing backtick:

```sql
-- v2. What a GraphLume MCP answer named, per session: a file (the SHA-256 of
-- its repository-relative path, hookledger.PathKey) and a line. Never a name
-- or a line of code.
CREATE TABLE IF NOT EXISTS hook_focus (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL DEFAULT '',
    ts         INTEGER NOT NULL,
    path_hash  TEXT    NOT NULL CHECK (length(path_hash) = 64),
    line       INTEGER NOT NULL CHECK (line > 0)
);
CREATE INDEX IF NOT EXISTS idx_hook_focus ON hook_focus(session_id, path_hash, ts);

-- v2. Each Read the session made (bytes it returned, as the PostToolUse
-- recorder saw them) and each Read the hook narrowed (rewritten = 1).
-- path_hash is hookledger.Hash of file_path as the tool input gave it, the
-- same value hook_rewrites.orig_cmd_hash holds for a Read.
CREATE TABLE IF NOT EXISTS hook_reads (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL DEFAULT '',
    ts         INTEGER NOT NULL,
    path_hash  TEXT    NOT NULL CHECK (length(path_hash) = 64),
    bytes      INTEGER NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    ranged     INTEGER NOT NULL DEFAULT 0 CHECK (ranged IN (0, 1)),
    rewritten  INTEGER NOT NULL DEFAULT 0 CHECK (rewritten IN (0, 1))
);
CREATE INDEX IF NOT EXISTS idx_hook_reads ON hook_reads(session_id, path_hash, id);
CREATE INDEX IF NOT EXISTS idx_hook_reads_ts ON hook_reads(ts);
```

`migrateHooks` needs no change: every statement is `IF NOT EXISTS`, so running the DDL on a v1 file adds the two tables, and the upsert writes version 2.

In `OpenHooksDBReadOnly`, change:

```go
	if err == nil && v < HooksSchemaVersion {
		err = fmt.Errorf("hooks.db has no readable schema (v%d)", v)
	}
```

to:

```go
	// v1 has hook_rewrites, which is all a reader needs; the v2 tables are
	// read through queries that treat a missing table as "nothing recorded".
	if err == nil && v < 1 {
		err = fmt.Errorf("hooks.db has no readable schema (v%d)", v)
	}
```

- [ ] **Step 4: Implement the session API**

`internal/hookledger/session.go`:

```go
package hookledger

import (
	"context"
	"path/filepath"
	"strings"
	"time"
)

const (
	// FocusMaxAge is how long what an answer named stays a target for the Read
	// guard. Past it the agent has likely moved on.
	FocusMaxAge = 30 * time.Minute
	// SessionWindow bounds "earlier in this session" for the second-Read and
	// interlock questions.
	SessionWindow = 12 * time.Hour
	// maxFocus bounds the rows one answer writes.
	maxFocus = 20
)

// Focus is a place a GraphLume answer named in one session.
type Focus struct {
	Session string
	Time    time.Time
	PathKey string // PathKey of the repository-relative path
	Line    int
}

// ReadRow is one Read the session made, or one the hook narrowed.
type ReadRow struct {
	Session   string
	Time      time.Time
	Hash      string // Hash(file_path as the tool input gave it), as Row.Hash for a Read
	Bytes     int64  // what the Read returned (approximate: the size of tool_response)
	Ranged    bool   // offset, limit or pages was given
	Rewritten bool   // the hook narrowed a whole-file Read to a range
}

// PathKey is how a repository-relative path is kept: its SHA-256.
func PathKey(rel string) string {
	return Hash("path\x00" + filepath.ToSlash(filepath.Clean(rel)))
}

// missingTable reports the error of a query on a ledger written by v1, which
// has no session tables. It means "nothing recorded", not a failure.
func missingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AddFocus writes the places one answer named, at most maxFocus.
func (l *Ledger) AddFocus(ctx context.Context, fs []Focus) error {
	for i, f := range fs {
		if i == maxFocus {
			break
		}
		if f.Line <= 0 || len(f.PathKey) != 64 {
			continue
		}
		if _, err := l.db.ExecContext(ctx, `INSERT INTO hook_focus (session_id, ts, path_hash, line) VALUES (?, ?, ?, ?)`,
			session(f.Session), f.Time.Unix(), f.PathKey, f.Line); err != nil {
			return err
		}
	}
	return nil
}

// AddRead writes one read row.
func (l *Ledger) AddRead(ctx context.Context, r ReadRow) error {
	_, err := l.db.ExecContext(ctx, `INSERT INTO hook_reads (session_id, ts, path_hash, bytes, ranged, rewritten) VALUES (?, ?, ?, ?, ?, ?)`,
		session(r.Session), r.Time.Unix(), r.Hash, max(r.Bytes, 0), bit(r.Ranged), bit(r.Rewritten))
	return err
}

// LastFocus is the first place the session's newest answer named in the file,
// if that answer was at or after since.
func (l *Ledger) LastFocus(ctx context.Context, sess, pathKey string, since time.Time) (Focus, bool, error) {
	var f Focus
	var ts int64
	err := l.db.QueryRowContext(ctx, `SELECT ts, line FROM hook_focus
		WHERE session_id = ? AND path_hash = ? AND ts >= ?
		ORDER BY ts DESC, id ASC LIMIT 1`, session(sess), pathKey, since.Unix()).Scan(&ts, &f.Line)
	if err != nil {
		if missingTable(err) || err.Error() == "sql: no rows in result set" {
			return Focus{}, false, nil
		}
		return Focus{}, false, err
	}
	f.Session, f.Time, f.PathKey = session(sess), time.Unix(ts, 0), pathKey
	return f, true, nil
}

// DeniedRead reports a whole-file Read of this path that the Read guard
// answered (denied or narrowed) in this session at or after since.
func (l *Ledger) DeniedRead(ctx context.Context, sess, hash string, since time.Time) (bool, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_rewrites
		WHERE session_id = ? AND orig_cmd_hash = ? AND tool_name = 'Read' AND route_target = ? AND ts >= ?)`,
		session(sess), hash, RouteRead, since.Unix()).Scan(&n)
	return n == 1, err
}

// NarrowedUnread reports a Read of this path that the hook narrowed, with no
// whole-file Read of it by the session afterwards.
func (l *Ledger) NarrowedUnread(ctx context.Context, sess, hash string) (bool, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_reads w
		WHERE w.session_id = ? AND w.path_hash = ? AND w.rewritten = 1
		  AND NOT EXISTS (SELECT 1 FROM hook_reads f
		                   WHERE f.session_id = w.session_id AND f.path_hash = w.path_hash
		                     AND f.ranged = 0 AND f.rewritten = 0 AND f.id > w.id))`,
		session(sess), hash).Scan(&n)
	if missingTable(err) {
		return false, nil
	}
	return n == 1, err
}

// ReadsSince are the read rows at or after t, oldest first.
func (l *Ledger) ReadsSince(ctx context.Context, t time.Time) ([]ReadRow, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT session_id, ts, path_hash, bytes, ranged, rewritten
		FROM hook_reads WHERE ts >= ? ORDER BY ts, id`, t.Unix())
	if missingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReadRow
	for rows.Next() {
		var r ReadRow
		var ts int64
		var ranged, rewritten int
		if err := rows.Scan(&r.Session, &ts, &r.Hash, &r.Bytes, &ranged, &rewritten); err != nil {
			return nil, err
		}
		r.Time, r.Ranged, r.Rewritten = time.Unix(ts, 0), ranged == 1, rewritten == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecordFocus opens the ledger, writes fs and closes it; dropped silently on
// any failure, as Record is.
func RecordFocus(ctx context.Context, root string, fs []Focus) {
	if len(fs) == 0 {
		return
	}
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.AddFocus(ctx, fs)
}

// RecordRead opens the ledger, writes r and closes it, best effort.
func RecordRead(ctx context.Context, root string, r ReadRow) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.AddRead(ctx, r)
}
```

Replace the `"sql: no rows in result set"` string compare with `errors.Is(err, sql.ErrNoRows)`, importing `database/sql` and `errors`.

In `internal/hookledger/ledger.go`, `Prune` also prunes the new tables:

```go
// Prune deletes rows older than KeepDays.
func (l *Ledger) Prune(ctx context.Context, now time.Time) error {
	cut := now.AddDate(0, 0, -KeepDays).Unix()
	for _, q := range []string{`DELETE FROM hook_rewrites WHERE ts < ?`, `DELETE FROM hook_focus WHERE ts < ?`, `DELETE FROM hook_reads WHERE ts < ?`} {
		if _, err := l.db.ExecContext(ctx, q, cut); err != nil && !missingTable(err) {
			return err
		}
	}
	return nil
}
```

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/store/ ./internal/hookledger/ -count=1
```

Expected: PASS, including the existing `TestTheFileHoldsNoCommandText`. If that test scans every table for plain text, the new rows hold only hashes, numbers and the session id, so it stays green.

- [ ] **Step 6: Verify and commit**

```bash
go vet ./... && go test -race ./internal/store/... ./internal/hookledger/... ./internal/cli/ -run 'Hook|Gain|Doctor'
git add internal/store/hooks_schema.go internal/store/hooks_schema_v2_test.go internal/hookledger
git commit -m "hooks: the ledger keeps what an answer named and what each Read returned, per session"
```

---

## Task 6: `graphlume hook post-tool`: the PostToolUse recorder

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/hook.go` (all);
  - `internal/hookrouter/types.go:1-60`;
  - `internal/mcp/framing.go:70-100` and `:450-495` (`Response`, `Item`: `path`, `line`);
  - `internal/hookindex/*.go:90-100` (`Rel`);
  - `docs/CLI.md:532-560`.
- Do not touch: `internal/hookrouter/router.go` (Task 8), `internal/claudeconfig` (Task 7).
- Done when: `go test -race ./internal/hookrouter/ ./internal/cli/ -run 'Post|Focus|Hook|EveryCommand'` passes.

**Files:**
- Create: `internal/hookrouter/post.go`, `internal/hookrouter/post_test.go`, `internal/cli/hook_post.go`, `internal/cli/hook_post_test.go`
- Modify: `internal/cli/hook.go` (`AddCommand` only), `docs/CLI.md` (new `### \`hook post-tool\`` section after `hook pre-tool`)

- [ ] **Step 1: Write the failing tests**

`internal/hookrouter/post_test.go`:

```go
package hookrouter

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The MCP tool_response shape is not documented, so the recorder reads any
// JSON: a CallToolResult, a bare content array, or JSON inside a text block.
func TestFocusHitsReadsAnyShape(t *testing.T) {
	structured := `{"content":[{"type":"text","text":"Charge is defined at billing/charge.go:120"}],
	  "structuredContent":{"summary":"x","items":[
	    {"kind":"function","name":"Charge","path":"billing/charge.go","line":120},
	    {"kind":"caller","name":"Pay","path":"api/pay.go","line":44},
	    {"kind":"caller","name":"Retry","path":"billing/charge.go","line":300}]}}`
	textOnly := `[{"type":"text","text":"{\"items\":[{\"path\":\"a/b.go\",\"line\":9}]}"}]`
	for name, c := range map[string]struct {
		raw  string
		want []Hit
	}{
		"structured": {structured, []Hit{{"billing/charge.go", 120}, {"api/pay.go", 44}}},
		"json in text": {textOnly, []Hit{{"a/b.go", 9}}},
		"string":       {`"no places here"`, nil},
		"not json":     {`{`, nil},
		"empty":        {``, nil},
	} {
		if got := FocusHits(json.RawMessage(c.raw)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestFocusHitsIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"path":"f` + strings.Repeat("x", i%50) + `.go","line":1}`)
	}
	b.WriteString(`]}`)
	if n := len(FocusHits(json.RawMessage(b.String()))); n > maxHits {
		t.Fatalf("%d hits, bound is %d", n, maxHits)
	}
}

func TestGraphLumeTool(t *testing.T) {
	for name, want := range map[string]bool{"mcp__graphlume__graphlume": true, "mcp__graphlume__explore": true,
		"mcp__other__explore": false, "Read": false, "mcp__graphlumex__a": false} {
		if GraphLumeTool(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
```

`internal/cli/hook_post_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

func TestPostToolRecordsFocusAndReads(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	g := &Global{}
	now := time.Unix(1_800_000_000, 0)
	mcp := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"mcp__graphlume__explore",
	  "tool_input":{"name":"Charge"},"tool_response":{"structuredContent":{"items":[{"path":"billing/charge.go","line":120}]}}}`
	postTool(context.Background(), g, strings.NewReader(mcp), now)
	big := filepath.Join(root, "big.go")
	read := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"Read",
	  "tool_input":{"file_path":"` + big + `","offset":10,"limit":20},"tool_response":"` + strings.Repeat("x", 600) + `"}`
	postTool(context.Background(), g, strings.NewReader(read), now)

	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, ok, err := l.LastFocus(context.Background(), "s1", hookledger.PathKey("billing/charge.go"), now)
	if err != nil || !ok || f.Line != 120 {
		t.Fatalf("focus: %+v %v %v", f, ok, err)
	}
	reads, err := l.ReadsSince(context.Background(), now)
	if err != nil || len(reads) != 1 || !reads[0].Ranged || reads[0].Bytes < 600 || reads[0].Hash != hookledger.Hash(big) {
		t.Fatalf("reads: %+v %v", reads, err)
	}
}

// Outside a project, with bad input or no session, nothing is written and
// nothing fails.
func TestPostToolIsSilentOnAnythingElse(t *testing.T) {
	root := t.TempDir()
	for _, in := range []string{``, `{`, `{"tool_name":"Read","cwd":"` + root + `"}`,
		`{"session_id":"s","cwd":"` + root + `","tool_name":"Read","tool_input":{"file_path":"x"}}`} {
		postTool(context.Background(), &Global{}, strings.NewReader(in), time.Unix(1, 0))
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Fatalf("post-tool created %s outside a project: %v", IndexDir, err)
	}
}
```

- [ ] **Step 2: Run the tests**

```bash
go test ./internal/hookrouter/ -run 'Focus|GraphLumeTool' -count=1
go test ./internal/cli/ -run PostTool -count=1
```

Expected: build failures, `undefined: FocusHits` and `undefined: postTool`.

- [ ] **Step 3: Implement `internal/hookrouter/post.go`**

```go
package hookrouter

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"
)

// PostEvent is the hook event `graphlume hook post-tool` records.
const PostEvent = "PostToolUse"

// MaxPostInput bounds a PostToolUse input: it carries the tool's result, and a
// Read result can be a whole file.
const MaxPostInput = 16 << 20

const (
	maxHits   = 20
	maxDepth  = 8
	maxNested = 1 << 20 // the largest text block parsed as JSON
)

// PostInput is what Claude Code sends a PostToolUse hook. ToolResponse stays
// raw: its shape is documented for neither Read nor MCP tools
// (code.claude.com/docs/en/hooks, checked 2026-12-02).
type PostInput struct {
	SessionID    string          `json:"session_id"`
	CWD          string          `json:"cwd"`
	ToolName     string          `json:"tool_name"`
	ToolInput    map[string]any  `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
}

// ReadPostInput reads one PostInput.
func ReadPostInput(r io.Reader) (PostInput, error) {
	var in PostInput
	dec := json.NewDecoder(io.LimitReader(r, MaxPostInput))
	dec.UseNumber()
	err := dec.Decode(&in)
	return in, err
}

// GraphLumeTool reports a tool of GraphLume's MCP server as Claude Code names
// it: mcp__<server>__<tool>, with the server registered as "graphlume".
func GraphLumeTool(name string) bool { return strings.HasPrefix(name, "mcp__graphlume__") }

// Ranged reports a Read input that names a part of the file.
func Ranged(in map[string]any) bool {
	return given(in, "offset") || given(in, "limit") || given(in, "pages")
}

// Hit is a place an answer named.
type Hit struct {
	Path string
	Line int
}

// FocusHits are the places a GraphLume answer named: every object with a
// string "path" and a positive "line", the first per file, in the answer's
// order, at most maxHits. A text block holding JSON is read too.
func FocusHits(raw json.RawMessage) []Hit {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return nil
	}
	var out []Hit
	seen := map[string]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > maxDepth || len(out) >= maxHits {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			if p, ok := t["path"].(string); ok && p != "" {
				if n, ok := t["line"].(json.Number); ok {
					if line, err := n.Int64(); err == nil && line > 0 && !seen[p] {
						seen[p] = true
						out = append(out, Hit{Path: p, Line: int(line)})
					}
				}
			}
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys) // map order is random; the hits must not be
			for _, k := range keys {
				walk(t[k], depth+1)
			}
		case []any:
			for _, e := range t {
				walk(e, depth+1)
			}
		case string:
			s := strings.TrimSpace(t)
			if len(s) > 1 && len(s) <= maxNested && (s[0] == '{' || s[0] == '[') {
				var inner any
				d := json.NewDecoder(strings.NewReader(s))
				d.UseNumber()
				if d.Decode(&inner) == nil {
					walk(inner, depth+1)
				}
			}
		}
	}
	walk(v, 0)
	return out
}
```

Check the "structured" test case. Sorted keys put `content` before `structuredContent`. The text block in `content` is not JSON, so it yields nothing. The items then give `billing/charge.go:120` and `api/pay.go:44`. `billing/charge.go:300` is skipped because that file was already seen.

- [ ] **Step 4: Implement `internal/cli/hook_post.go`**

```go
package cli

import (
	"context"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

func newHookPostToolCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "post-tool",
		Short: "Record what a GraphLume answer named and what a Read returned (PostToolUse)",
		Long: `Reads a PostToolUse event as JSON on standard input and prints nothing.

  mcp__graphlume__*  The files and lines the answer named are kept, per
                     session, so the Read guard can point at the part of a
                     file the agent just asked about.
  Read               The size of what the Read returned is kept, so 'gain'
                     can subtract the reads that followed an outline.

It keeps hashes, line numbers and byte counts in .graphlume/hooks.db: never a
path, a name or file contents. It always exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			postTool(cmd.Context(), g, cmd.InOrStdin(), time.Now())
			return nil
		},
	}
}

// postTool records one PostToolUse event, best effort and bounded.
func postTool(ctx context.Context, g *Global, stdin io.Reader, now time.Time) {
	defer func() { _ = recover() }() // a recorder must never fail the user's call
	ctx, cancel := context.WithTimeout(ctx, hookWallLimit)
	defer cancel()
	in, ok := readPostTool(stdin)
	if !ok || in.SessionID == "" {
		return
	}
	root := hookRoot(g, in.CWD)
	if root == "" {
		return
	}
	switch {
	case hookrouter.GraphLumeTool(in.ToolName):
		var fs []hookledger.Focus
		for _, h := range hookrouter.FocusHits(in.ToolResponse) {
			rel := h.Path
			if filepath.IsAbs(rel) {
				r, ok := hookindex.Rel(root, rel)
				if !ok {
					continue
				}
				rel = r
			}
			fs = append(fs, hookledger.Focus{Session: in.SessionID, Time: now, PathKey: hookledger.PathKey(rel), Line: h.Line})
		}
		hookledger.RecordFocus(ctx, root, fs)
	case in.ToolName == "Read":
		p, ok := in.ToolInput["file_path"].(string)
		if !ok || p == "" {
			return
		}
		hookledger.RecordRead(ctx, root, hookledger.ReadRow{Session: in.SessionID, Time: now,
			Hash: hookledger.Hash(p), Bytes: int64(len(in.ToolResponse)), Ranged: hookrouter.Ranged(in.ToolInput)})
	}
}

func readPostTool(r io.Reader) (hookrouter.PostInput, bool) {
	type result struct {
		in  hookrouter.PostInput
		err error
	}
	ch := make(chan result, 1)
	go func() {
		in, err := hookrouter.ReadPostInput(r)
		ch <- result{in, err}
	}()
	select {
	case res := <-ch:
		return res.in, res.err == nil
	case <-time.After(hookInputWait):
		return hookrouter.PostInput{}, false
	}
}
```

In `internal/cli/hook.go`, change `cmd.AddCommand(newHookPreToolCmd(g), newHookWrapCmd(g))` to `cmd.AddCommand(newHookPreToolCmd(g), newHookPostToolCmd(g), newHookWrapCmd(g))`. Change `Short` to `"Answer Claude Code's PreToolUse and PostToolUse hooks (for Git hooks, see 'hooks')"`.

In `docs/CLI.md`, after the `hook pre-tool` section, add a `### \`hook post-tool\`` section. It states:
- which events it reads (`mcp__graphlume__*` and `Read`);
- what it keeps (path hashes, lines, byte counts, session id);
- that it always exits 0;
- that `init --claude` registers it (Task 7).

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/hookrouter/ ./internal/cli/ -run 'Post|Focus|GraphLumeTool|EveryCommand' -count=1
```

Expected: PASS.

- [ ] **Step 6: Verify and commit**

```bash
go vet ./... && go test -race ./internal/hookrouter/... ./internal/cli/ -run 'Hook|Post'
git add internal/hookrouter/post.go internal/hookrouter/post_test.go internal/cli/hook.go internal/cli/hook_post.go internal/cli/hook_post_test.go docs/CLI.md
git commit -m "hook: post-tool records what a GraphLume answer named and what each Read returned"
```

---

## Task 7: Register the PostToolUse hook, and add `Write` to the PreToolUse matcher

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/claudeconfig/hooks.go` (all);
  - `internal/claudeconfig/hooks_test.go:1-120`;
  - `internal/cli/hook_setup.go:25-100` and `:320-345`;
  - `internal/cli/hook_setup_test.go` (grep `Bash|Read|Grep`).
- Do not touch: `hookRegistered` and `hookChecks` (they look for the PreToolUse hook, which stays the one doctor reports).
- Done when: `go test -race ./internal/claudeconfig/ ./internal/cli/ -run 'Hook|Setup|Clean'` passes.

**Files:**
- Modify: `internal/claudeconfig/hooks.go`, `internal/claudeconfig/hooks_test.go` (the `entry` constant), `internal/cli/hook_setup.go`, `internal/cli/hook_setup_test.go` (matcher strings)
- Create: `internal/claudeconfig/hooks_post_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/claudeconfig/hooks_post_test.go`:

```go
package claudeconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

const postEntry = `{"matcher": "^(Read|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}`

func TestSetHooksAddsBoth(t *testing.T) {
	got, err := SetHooks([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) || !strings.Contains(string(got), `"PreToolUse"`) || !strings.Contains(string(got), `"PostToolUse": [`+postEntry+`]`) {
		t.Fatalf("got %s", got)
	}
	again, err := SetHooks(got)
	if err != nil || string(again) != string(got) {
		t.Fatalf("not idempotent:\n%s\n%s", got, again)
	}
}

// An install from before the Write interlock keeps its entry and gains one for
// Write alone; nothing of the user's is rewritten.
func TestSetHookAddsWriteToAnOldInstall(t *testing.T) {
	old := `{"hooks": {"PreToolUse": [{"matcher": "Bash|Read|Grep", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}]}}`
	got, err := SetHook([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"hooks": {"PreToolUse": [{"matcher": "Bash|Read|Grep", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}, {"matcher": "Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}]}}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if again, _ := SetHook(got); string(again) != string(got) {
		t.Fatalf("a second run changed it again: %s", again)
	}
}

func TestRemoveHookRemovesBoth(t *testing.T) {
	both, err := SetHooks([]byte(others))
	if err != nil {
		t.Fatal(err)
	}
	got, err := RemoveHook(both)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "graphlume hook") || !strings.Contains(string(got), "fmt.sh") || !strings.Contains(string(got), "guard.sh") {
		t.Fatalf("got %s", got)
	}
}

func TestOursPost(t *testing.T) {
	if !(Hook{Command: "graphlume hook post-tool"}).OursPost() || (Hook{Command: "graphlume hook pre-tool"}).OursPost() {
		t.Fatal("OursPost")
	}
	if !(Hook{Matcher: PostHookMatcher}).Covers("mcp__graphlume__explore") || (Hook{Matcher: PostHookMatcher}).Covers("mcp__x__ReadFile") {
		t.Fatal("the post matcher must be anchored")
	}
}
```

Update `hooks_test.go:13` so `entry` uses `"matcher": "Bash|Read|Grep|Write"`.

- [ ] **Step 2: Run the tests**

`go test ./internal/claudeconfig/ -count=1`. Expected: build failure, `undefined: SetHooks`.

- [ ] **Step 3: Implement**

In `internal/claudeconfig/hooks.go`, change the constant block to:

```go
// The hooks GraphLume writes.
const (
	HookCommand = "graphlume hook pre-tool"
	// HookMatcher includes Write for the interlock that stops a whole-file
	// overwrite after a Read the hook narrowed (hookrouter, read_rewrite).
	HookMatcher = "Bash|Read|Grep|Write"
	// PostHookCommand records what GraphLume answers named and what Reads
	// returned (graphlume hook post-tool).
	PostHookCommand = "graphlume hook post-tool"
	// PostHookMatcher is a regular expression, anchored because Claude Code
	// runs matchers unanchored: "Read" alone would also match mcp__x__ReadFile.
	PostHookMatcher = "^(Read|mcp__graphlume__.*)$"
	// HookTimeout is in seconds. The hook answers in milliseconds.
	HookTimeout = 5

	hooksKey = "hooks"
	preTool  = "PreToolUse"
	postTool = "PostToolUse"
)
```

Replace `Ours` with:

```go
// Ours reports whether h runs GraphLume's PreToolUse hook: as written here,
// or by the binary's full path.
func (h Hook) Ours() bool { return h.runs("pre-tool") }

// OursPost reports whether h runs GraphLume's PostToolUse recorder.
func (h Hook) OursPost() bool { return h.runs("post-tool") }

func (h Hook) runs(sub string) bool {
	f := strings.Fields(h.Command)
	if len(f) < 3 || f[len(f)-2] != "hook" || f[len(f)-1] != sub {
		return false
	}
	first := strings.Trim(strings.Join(f[:len(f)-2], " "), `"'`)
	return strings.TrimSuffix(filepath.Base(filepath.ToSlash(first)), ".exe") == "graphlume"
}
```

Rename the body of `PreToolHooks` to `hooksOf(data []byte, event string) ([]Hook, error)`. It is the same code with `preTool` replaced by `event`. Then:

```go
// PreToolHooks are the PreToolUse command hooks of a settings file.
func PreToolHooks(data []byte) ([]Hook, error) { return hooksOf(data, preTool) }

// PostToolHooks are the PostToolUse command hooks of a settings file.
func PostToolHooks(data []byte) ([]Hook, error) { return hooksOf(data, postTool) }

func hookEntry(matcher, command string) string {
	return fmt.Sprintf(`{"matcher": %q, "hooks": [{"type": "command", "command": %q, "timeout": %d}]}`, matcher, command, HookTimeout)
}

// SetHook returns data with GraphLume's PreToolUse hook added after every
// other. A file that already has one covering Write comes back as it is; one
// from before the Write interlock gains a second entry for Write alone.
func SetHook(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	ours, write := false, false
	for _, h := range have {
		if h.Ours() {
			ours = true
			write = write || h.Covers("Write")
		}
	}
	switch {
	case ours && write:
		return data, nil
	case ours:
		return addEntry(data, preTool, hookEntry("Write", HookCommand))
	}
	return addEntry(data, preTool, hookEntry(HookMatcher, HookCommand))
}

// SetPostHook returns data with GraphLume's PostToolUse recorder added after
// every other; a file that already has it comes back as it is.
func SetPostHook(data []byte) ([]byte, error) {
	have, err := PostToolHooks(data)
	if err != nil {
		return nil, err
	}
	for _, h := range have {
		if h.OursPost() {
			return data, nil
		}
	}
	return addEntry(data, postTool, hookEntry(PostHookMatcher, PostHookCommand))
}

// SetHooks is SetHook then SetPostHook: what `init --claude` writes.
func SetHooks(data []byte) ([]byte, error) {
	data, err := SetHook(data)
	if err != nil {
		return nil, err
	}
	return SetPostHook(data)
}

// addEntry appends entry to hooks.<event>, creating what is missing.
func addEntry(data []byte, event, entry string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  \"hooks\": {\n    \"" + event + "\": [\n      " + entry + "\n    ]\n  }\n}\n"), nil
	}
	hooks, ok, err := child(data, 0, len(data), hooksKey)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, 0, len(data), `"hooks": {"`+event+`": [`+entry+`]}`)
	}
	list, ok, err := child(data, hooks.value, hooks.end, event)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, hooks.value, hooks.end, `"`+event+`": [`+entry+`]`)
	}
	items, open, err := elements(data[list.value:list.end])
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return splice(data, list.value+open, list.value+open, entry), nil
	}
	sep := string(data[list.value+open : list.value+items[0].start])
	if sep == "" {
		sep = " "
	}
	at := list.value + items[len(items)-1].end
	return splice(data, at, at, ","+sep+entry), nil
}
```

`SetHook` keeps its signature, so `hook_setup.go:46` and every caller still compile.

Generalise removal. `removeOneHook(data)` becomes `removeOneHook(data []byte, event string, ours func(Hook) bool)`:
- replace each `preTool` in it with `event`;
- replace `!(Hook{Command: h.Command}).Ours()` with `!ours(Hook{Command: h.Command})`;
- replace `cutNamed(data, hooks.value, events, preTool)` with `cutNamed(data, hooks.value, events, event)`.

Then:

```go
// RemoveHook returns data without GraphLume's hooks, PreToolUse and
// PostToolUse. A group that held nothing else goes with it, and so do a list
// and a hooks key left empty.
func RemoveHook(data []byte) ([]byte, error) {
	for _, ev := range []struct {
		name string
		list func([]byte) ([]Hook, error)
		ours func(Hook) bool
	}{{preTool, PreToolHooks, Hook.Ours}, {postTool, PostToolHooks, Hook.OursPost}} {
		for {
			have, err := ev.list(data)
			if err != nil {
				return nil, err
			}
			found := false
			for _, h := range have {
				found = found || ev.ours(h)
			}
			if !found {
				break
			}
			if data, err = removeOneHook(data, ev.name, ev.ours); err != nil {
				return nil, err
			}
		}
	}
	return data, nil
}
```

In `internal/cli/hook_setup.go`, at `:46` and `:89`, replace `claudeconfig.SetHook` with `claudeconfig.SetHooks`. Change the `did` message at `:93` to `"registered '"+claudeconfig.HookCommand+"' and '"+claudeconfig.PostHookCommand+"' in .claude/settings.json"`. Update any expected matcher or message string in `internal/cli/hook_setup_test.go` that the run in Step 4 shows failing.

- [ ] **Step 4: Run the tests**

```bash
go test ./internal/claudeconfig/ ./internal/cli/ -run 'Hook|Setup|Clean|Doctor' -count=1
```

Expected: PASS, including the existing `TestSetHookKeepsEveryOtherByte` (its `entry` constant now carries `Write`) and `TestRemoveHookLeavesItsNeighbours`.

- [ ] **Step 5: Verify and commit**

```bash
go vet ./... && go test -race ./internal/claudeconfig/... ./internal/cli/ -run 'Hook|Setup|Clean'
git add internal/claudeconfig internal/cli/hook_setup.go internal/cli/hook_setup_test.go
git commit -m "init --claude registers the PostToolUse recorder, and the PreToolUse hook sees Write"
```

---

## Task 8: The Read deny names the target; a second whole-file Read goes through

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/hookrouter/router.go:55-100` (`Dispatch`) and `:280-401` (`read`, `outline`);
  - `internal/hookrouter/router_test.go:20-64` and `:311-372`;
  - `internal/cli/hook.go:96-165`;
  - `internal/hookledger/session.go` (from Task 5).
- Do not touch: the Bash and Grep paths in `router.go`.
- Done when: `go test -race ./internal/hookrouter/ ./internal/cli/ -run 'Read|Hook|Session'` passes.

**Depends on:** Task 5, Task 6.

**Files:**
- Modify: `internal/hookrouter/types.go`, `internal/hookrouter/router.go`, `internal/cli/hook.go`, `CHANGELOG.md`, `docs/CLI.md` (the Read row of the `hook pre-tool` table)
- Create: `internal/hookrouter/router_session_test.go`, `internal/cli/hook_ledger.go`

- [ ] **Step 1: Write the failing test**

`internal/hookrouter/router_session_test.go`:

```go
package hookrouter

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

type fakeLedger struct {
	denied   map[string]bool // hash
	focus    map[string]int  // path key -> line
	narrowed map[string]bool // hash
}

func (f *fakeLedger) DeniedRead(_ context.Context, _, hash string) bool { return f.denied[hash] }
func (f *fakeLedger) Focus(_ context.Context, _, key string) (int, bool) {
	l, ok := f.focus[key]
	return l, ok
}
func (f *fakeLedger) NarrowedUnread(_ context.Context, _, hash string) bool { return f.narrowed[hash] }

func sessionRouter(t *testing.T, l *fakeLedger) *Router {
	r := router(t, &fakeIndex{files: map[string]*hookindex.File{"big.go": longFile(900)}}, Rules{})
	r.Ledger = func(context.Context) SessionLedger { return l }
	return r
}

func sessionRead() Input {
	in := read()
	in.SessionID = "s1"
	return in
}

// The session's last GraphLume answer named line 100 of big.go, inside
// Refund? No: inside Charge (12-80)? Line 85 is inside Refund (82-90).
func TestReadDenyNamesTheTarget(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{focus: map[string]int{hookledger.PathKey("big.go"): 85}})
	out, _, _ := r.Dispatch(context.Background(), sessionRead())
	if out == nil || out.Hook.Decision != "deny" {
		t.Fatalf("not denied: %+v", out)
	}
	first := strings.SplitN(out.Hook.Reason, "\n", 2)[0]
	for _, want := range []string{"Refund", "lines 82-90", "offset=82 limit=9"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line lacks %q: %s", want, first)
		}
	}
	if !strings.Contains(out.Hook.Reason, "12-80  function") {
		t.Error("the outline is gone")
	}
}

func TestReadDenyWithoutFocusIsTheOutline(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{})
	out, _, _ := r.Dispatch(context.Background(), sessionRead())
	if out == nil || !strings.HasPrefix(out.Hook.Reason, "GraphLume: big.go has 900 lines") {
		t.Fatalf("%+v", out)
	}
}

// The agent asked again for the whole file after an outline: let it through.
func TestSecondWholeFileReadPasses(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{denied: map[string]bool{hookledger.Hash("big.go"): true}})
	out, row, record := r.Dispatch(context.Background(), sessionRead())
	if out != nil || !record || row.Route != hookledger.RoutePassthrough {
		t.Fatalf("out=%+v row=%+v", out, row)
	}
}

// With no session id nothing is known of earlier calls.
func TestNoSessionNoLedger(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{denied: map[string]bool{hookledger.Hash("big.go"): true}})
	if out, _, _ := r.Dispatch(context.Background(), read()); out == nil {
		t.Fatal("a sessionless Read was let through on another session's deny")
	}
}
```

Delete the confused two-line comment above `TestReadDenyNamesTheTarget`. Replace it with `// Line 85 of big.go is inside Refund (82-90): the deny opens with that range.`

- [ ] **Step 2: Run the test**

`go test ./internal/hookrouter/ -run 'Target|SecondWhole|NoSession|WithoutFocus' -count=1`. Expected: build failure, `r.Ledger undefined` and `undefined: SessionLedger`.

- [ ] **Step 3: Implement in `internal/hookrouter`**

In `types.go`, add `"context"` to the imports and:

```go
// SessionLedger is what the hook knows of the session from its own ledger
// (.graphlume/hooks.db). Each method answers false when it does not know.
type SessionLedger interface {
	// DeniedRead: the Read guard already answered a whole-file Read of this
	// path (Hash of file_path) in this session.
	DeniedRead(ctx context.Context, session, hash string) bool
	// Focus: the line the session's latest GraphLume answer named in the
	// file whose repository-relative path has this PathKey.
	Focus(ctx context.Context, session, pathKey string) (line int, ok bool)
	// NarrowedUnread: the hook narrowed a Read of this path and the session
	// has not read it whole since.
	NarrowedUnread(ctx context.Context, session, hash string) bool
}
```

In `router.go`, add to `Router`, after `PrecheckRead`:

```go
	// Ledger answers what this session did before. Nil, or a nil result,
	// means nothing is known.
	Ledger func(context.Context) SessionLedger
```

Add these helpers:

```go
func (r *Router) ledger(ctx context.Context) SessionLedger {
	if r.Ledger == nil {
		return nil
	}
	return r.Ledger(ctx)
}

// enclosing is the narrowest definition of f whose lines hold line.
func enclosing(f *hookindex.File, line int) (hookindex.Symbol, bool) {
	var best hookindex.Symbol
	found := false
	for _, s := range f.Symbols {
		if s.Start <= line && line <= s.End && (!found || s.End-s.Start < best.End-best.Start) {
			best, found = s, true
		}
	}
	return best, found
}

// focus is the definition the session's last GraphLume answer named in this
// file, if any.
func (r *Router) focus(ctx context.Context, in Input, rel string, f *hookindex.File) (hookindex.Symbol, bool) {
	if in.SessionID == "" {
		return hookindex.Symbol{}, false
	}
	l := r.ledger(ctx)
	if l == nil {
		return hookindex.Symbol{}, false
	}
	line, ok := l.Focus(ctx, in.SessionID, hookledger.PathKey(rel))
	if !ok {
		return hookindex.Symbol{}, false
	}
	return enclosing(f, line)
}

func targetLine(s hookindex.Symbol) string {
	return fmt.Sprintf("GraphLume: your last GraphLume answer named %s %s, at lines %d-%d of this file; to read it, pass offset=%d limit=%d.\n",
		s.Kind, oneLine(s.Name, 160), s.Start, s.End, s.Start, s.End-s.Start+1)
}
```

In `(*Router).read`:
- right after the first `if !r.Config.ReadGuard || given(...)` guard and **before** `p = r.abs(in, p)`, add:

```go
	// Asked again for the whole file after an outline: the agent means it,
	// and denying again costs a turn for nothing.
	if in.SessionID != "" {
		if l := r.ledger(ctx); l != nil && l.DeniedRead(ctx, in.SessionID, hookledger.Hash(p)) {
			return nil, 0
		}
	}
```

- replace `reason := outline(f)` with:

```go
	reason := outline(f)
	if s, ok := r.focus(ctx, in, rel, f); ok {
		reason = targetLine(s) + reason
	}
```

`rel` is already in scope from `hookindex.Rel(r.Root, p)`. `hookledger.Hash(p)` uses the raw `p` the input gave, the same value `Dispatch` stores as `row.Hash`.

- [ ] **Step 4: Wire the ledger into the hook command**

Create `internal/cli/hook_ledger.go`:

```go
package cli

import (
	"context"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

// hookSessionLedger answers the Read guard's questions from hooks.db. Each
// question opens the ledger read-only and closes it; a missing or locked
// ledger answers "not known".
type hookSessionLedger struct{ root string }

func (h hookSessionLedger) with(ctx context.Context, f func(*hookledger.Ledger)) {
	l, err := hookledger.OpenReadOnly(ctx, h.root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	f(l)
}

func (h hookSessionLedger) DeniedRead(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.DeniedRead(ctx, session, hash, time.Now().Add(-hookledger.SessionWindow))
		yes = err == nil && ok
	})
	return yes
}

func (h hookSessionLedger) Focus(ctx context.Context, session, pathKey string) (line int, ok bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		f, found, err := l.LastFocus(ctx, session, pathKey, time.Now().Add(-hookledger.FocusMaxAge))
		if err == nil && found {
			line, ok = f.Line, true
		}
	})
	return line, ok
}

func (h hookSessionLedger) NarrowedUnread(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.NarrowedUnread(ctx, session, hash)
		yes = err == nil && ok
	})
	return yes
}
```

In `internal/cli/hook.go`, in the `hookrouter.Router{...}` literal, after `PrecheckRead: true,` add:

```go
			Ledger: func(context.Context) hookrouter.SessionLedger { return hookSessionLedger{root: root} },
```

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/hookrouter/ ./internal/cli/ -run 'Read|Hook|Session|Target|SecondWhole' -count=1
```

Expected: PASS, including the existing `TestReadGuard` (its `read()` input has no session, so nothing changes).

- [ ] **Step 6: Docs and CHANGELOG**

In the `docs/CLI.md` `hook pre-tool` table, append to the Read row:
- "When the session's last GraphLume answer named a place in that file, the answer opens with that definition's range as `offset` and `limit`."
- "A second whole-file `Read` of the same file in the same session goes through."

CHANGELOG:

```markdown
- Claude Code hook: the Read guard's outline opens with the range of the definition GraphLume last named in that file, and a second whole-file Read of the same file goes through.
```

- [ ] **Step 7: Verify and commit**

```bash
go vet ./... && go test -race ./internal/hookrouter/... ./internal/cli/ -run 'Hook|Read'
git add internal/hookrouter internal/cli/hook.go internal/cli/hook_ledger.go docs/CLI.md CHANGELOG.md
git commit -m "hook: the Read outline names what the agent just looked up, and a second whole-file Read goes through"
```

---

## Task 9: Opt-in ranged rewrite (`read_rewrite = "targeted"`) and the Write interlock

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/hookrouter/types.go:60-100` (`cloneToolInput`, `rewrite`, `deny`);
  - `internal/hookrouter/config.go:19-160`;
  - `internal/hookrouter/router.go` as changed by Task 8;
  - `internal/hookledger/ledger.go:46-57` (`Row`) and `:157-166` (`Record`).
- Do not touch: `permissionDecision` on any rewrite. The narrowed Read **must not** carry one (bp-skeptic-r2 B1: `allow` skips the user's permission prompt).
- Done when: `go test -race ./internal/hookrouter/ ./internal/hookledger/ ./internal/cli/ -run 'Rewrite|Interlock|Hook|Config'` passes.

**Depends on:** Task 7 (Write in the matcher), Task 8.

**Files:**
- Modify: `internal/hookrouter/config.go`, `internal/hookrouter/types.go`, `internal/hookrouter/router.go`, `internal/hookledger/ledger.go`, `docs/CLI.md`, `CHANGELOG.md`
- Create: `internal/hookrouter/rewrite_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/hookrouter/rewrite_test.go`:

```go
package hookrouter

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

func TestReadRewriteConfig(t *testing.T) {
	c, err := parseConfig(`read_rewrite = "targeted"`)
	if err != nil || c.ReadRewrite != RewriteTargeted {
		t.Fatalf("%+v %v", c, err)
	}
	if DefaultConfig().ReadRewrite != RewriteOff {
		t.Fatal("the rewrite must be off by default")
	}
	if _, err := parseConfig(`read_rewrite = "always"`); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

// With a known target the Read is narrowed: same input keys plus offset and
// limit, a factual note, and NO permission decision.
func TestTargetedRewriteNarrowsWithoutDeciding(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{focus: map[string]int{hookledger.PathKey("big.go"): 85}})
	r.Config.ReadRewrite = RewriteTargeted
	in := sessionRead()
	in.ToolInput["extra"] = "kept"
	out, row, _ := r.Dispatch(context.Background(), in)
	if out == nil || out.Hook.Decision != "" {
		t.Fatalf("want a rewrite with no decision: %+v", out)
	}
	if out.Hook.Input["offset"] != 72 || out.Hook.Input["limit"] != 29 || out.Hook.Input["extra"] != "kept" || out.Hook.Input["file_path"] != "big.go" {
		t.Fatalf("updatedInput = %v", out.Hook.Input)
	}
	for _, want := range []string{"lines 72-100 of 900", "not read in full", "Refund"} {
		if !strings.Contains(out.Hook.Context, want) {
			t.Errorf("note lacks %q: %s", want, out.Hook.Context)
		}
	}
	if !row.Rewritten || row.Route != hookledger.RouteRead {
		t.Fatalf("row = %+v", row)
	}
}

// No target, no rewrite: the deny with the outline, as before.
func TestTargetedRewriteWithoutFocusDenies(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{})
	r.Config.ReadRewrite = RewriteTargeted
	if out, _, _ := r.Dispatch(context.Background(), sessionRead()); out == nil || out.Hook.Decision != "deny" {
		t.Fatalf("%+v", out)
	}
}

func write(path string) Input {
	return Input{SessionID: "s1", ToolName: "Write", ToolInput: map[string]any{"file_path": path, "content": "x"}}
}

func TestWriteInterlock(t *testing.T) {
	h := hookledger.Hash("big.go")
	r := sessionRouter(t, &fakeLedger{narrowed: map[string]bool{h: true}})
	r.Config.ReadRewrite = RewriteTargeted
	out, _, record := r.Dispatch(context.Background(), write("big.go"))
	if out == nil || out.Hook.Decision != "deny" || !strings.Contains(out.Hook.Reason, "offset=1") || record {
		t.Fatalf("want a deny, unrecorded: %+v %v", out, record)
	}
	// After a full Read, or for another file, or with the rewrite off: through.
	for name, c := range map[string]struct {
		r  *Router
		in Input
	}{
		"other file":  {r, write("small.go")},
		"rewrite off": {sessionRouter(t, &fakeLedger{narrowed: map[string]bool{h: true}}), write("big.go")},
		"cleared":     {func() *Router { x := sessionRouter(t, &fakeLedger{}); x.Config.ReadRewrite = RewriteTargeted; return x }(), write("big.go")},
	} {
		if out, _, _ := c.r.Dispatch(context.Background(), c.in); out != nil {
			t.Errorf("%s: %+v", name, out)
		}
	}
}
```

Arithmetic for the expected values:
- Refund spans lines 82-90 and the margin is 10, so the range is `max(1, 82-10) = 72` to `min(900, 90+10) = 100`;
- `limit = 100 - 72 + 1 = 29`;
- `offset` and `limit` are stored as Go `int`.

Add to `internal/hookledger/session_test.go`:

```go
func TestRecordOfARewrittenReadWritesAReadRow(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h := Hash("/r/big.go")
	Record(ctx, root, Row{Session: "s", Time: time.Unix(5, 0), Tool: "Read", Hash: h, Route: RouteRead, Raw: 100, Rewritten: true})
	l, _ := OpenReadOnly(ctx, root)
	defer l.Close()
	if ok, _ := l.NarrowedUnread(ctx, "s", h); !ok {
		t.Fatal("a rewritten Read did not arm the interlock")
	}
}
```

- [ ] **Step 2: Run the tests**

`go test ./internal/hookrouter/ ./internal/hookledger/ -run 'Rewrite|Interlock|Rewritten' -count=1`. Expected: build failures (`RewriteTargeted`, `row.Rewritten` undefined).

- [ ] **Step 3: Implement the config key**

In `internal/hookrouter/config.go`:
- add the field `ReadRewrite string` to `Config`;
- add the constants:

```go
// Read rewrite modes (pipeline.toml read_rewrite).
const (
	// RewriteOff: a long whole-file Read is denied with the outline.
	RewriteOff = "off"
	// RewriteTargeted: when the session's last GraphLume answer named a
	// definition in the file, the Read is narrowed to it instead. Experimental:
	// promoted to default only on the agent eval's decision rule
	// (benchmarks/agent/PREREG.md).
	RewriteTargeted = "targeted"
)
```

- in `DefaultConfig()`, add `ReadRewrite: RewriteOff`;
- in `set`, add:

```go
	case "read_rewrite":
		s, ok := val.(string)
		if !ok || (s != RewriteOff && s != RewriteTargeted) {
			return fmt.Errorf("%s: want %q or %q", key, RewriteOff, RewriteTargeted)
		}
		c.ReadRewrite = s
		return nil
```

- in `DefaultFile()`, after the `read_guard_min_lines` line, add:

```
# Experimental. "targeted": when GraphLume just named a definition in the
# file, narrow the Read to it (no permission is decided) instead of answering
# with the outline; a whole-file Write of that file is then refused until it
# has been read in full. "off" (the default) keeps the outline.
read_rewrite = "%s"
```

Pass `c.ReadRewrite` in the `Sprintf` argument list at the matching position.

- [ ] **Step 4: Implement the rewrite and the interlock**

In `internal/hookrouter/types.go`, add:

```go
// narrow is a Read rewritten to lines start..end. Like rewrite it decides no
// permission, so Claude Code asks what it would have asked. In auto mode it
// may deny the changed call; the agent's next whole-file Read then passes
// (SessionLedger.DeniedRead).
func narrow(in map[string]any, start, end int, note string) *Output {
	updated := cloneToolInput(in)
	updated["offset"] = start
	updated["limit"] = end - start + 1
	return &Output{Specific{Event: Event, Input: updated, Context: note}}
}
```

In `internal/hookrouter/router.go`:
- add `const rewriteMargin = 10`;
- change `read` to return `(*Output, int64, bool)`, where the third value is "rewritten". Every early `return nil, 0` becomes `return nil, 0, false`, and the final deny becomes `return deny(reason), int64(f.Bytes), false`;
- replace the focus block added in Task 8 with:

```go
	reason := outline(f)
	if s, ok := r.focus(ctx, in, rel, f); ok {
		if r.Config.ReadRewrite == RewriteTargeted {
			start, end := max(1, s.Start-rewriteMargin), min(f.Lines, s.End+rewriteMargin)
			note := fmt.Sprintf("GraphLume narrowed this Read to lines %d-%d of %d of %s, around %s %s, which the session's last GraphLume answer named. The file was not read in full.",
				start, end, f.Lines, oneLine(f.Path, 300), s.Kind, oneLine(s.Name, 160))
			skipped := int64(f.Bytes) * int64(f.Lines-(end-start+1)) / int64(f.Lines)
			return narrow(in.ToolInput, start, end, note), skipped, true
		}
		reason = targetLine(s) + reason
	}
```

- in `Dispatch`, the Read case becomes:

```go
	case "Read":
		p, ok := in.ToolInput["file_path"].(string)
		if !ok {
			return nil, row, false
		}
		row.Hash = hookledger.Hash(p)
		if out, row.Raw, row.Rewritten = r.read(ctx, in, p); out != nil {
			row.Route = hookledger.RouteRead
		}
```

- and add the Write case before `default:`:

```go
	case "Write":
		// The interlock: a whole-file Write of a file this session saw only
		// through a Read the hook narrowed would drop what it did not see.
		// Not recorded: it is a guard, not a saving.
		p, ok := in.ToolInput["file_path"].(string)
		if !ok || r.Config.ReadRewrite != RewriteTargeted || in.SessionID == "" {
			return nil, row, false
		}
		if l := r.ledger(ctx); l != nil && l.NarrowedUnread(ctx, in.SessionID, hookledger.Hash(p)) {
			return deny(fmt.Sprintf("GraphLume: this session has read %s only through a Read narrowed to a range, so writing the whole file now would drop the lines not read. "+
				"Read it in full first (offset=1 and a limit of its line count), or change it with Edit.", oneLine(p, 300))), row, false
		}
		return nil, row, false
```

Grep `internal/hookrouter` for other callers of `r.read(` (for example `BenchmarkHookRouterDispatch` uses `Dispatch` only) and adapt them to three results.

In `internal/hookledger/ledger.go`:
- add to `Row`:

```go
	// Rewritten marks a Read the hook narrowed; Record then also arms the
	// Write interlock with a hook_reads row. Not a column of hook_rewrites.
	Rewritten bool
```

- in `Record`, after `_ = l.Add(ctx, r)`, add:

```go
	if r.Tool == "Read" && r.Rewritten {
		_ = l.AddRead(ctx, ReadRow{Session: r.Session, Time: r.Time, Hash: r.Hash, Ranged: true, Rewritten: true})
	}
```

- [ ] **Step 5: Run the tests**

```bash
go test ./internal/hookrouter/ ./internal/hookledger/ ./internal/cli/ -run 'Rewrite|Interlock|Rewritten|Read|Hook|Config|DefaultFile' -count=1
```

Expected: PASS. If a test pins `DefaultFile()` text, update it to include the new key.

- [ ] **Step 6: Docs and CHANGELOG**

In `docs/CLI.md`, in the `hook pre-tool` section, add a paragraph on `read_rewrite = "targeted"`:
- it is experimental and off by default;
- it narrows the Read to the named definition ±10 lines, with no permission decided;
- auto mode may deny the changed call, and the second whole Read then passes;
- the Write interlock refuses a whole-file Write until a full Read.

Add `Write` to the tools the hook is registered for.

CHANGELOG:

```markdown
- Claude Code hook, experimental and off by default: `read_rewrite = "targeted"` in `.graphlume/pipeline.toml` narrows a long Read to the definition GraphLume just named, and refuses a whole-file Write of that file until it has been read in full.
```

- [ ] **Step 7: Verify and commit**

```bash
go vet ./... && go test -race ./internal/hookrouter/... ./internal/hookledger/... ./internal/cli/ -run 'Hook|Read'
golangci-lint run ./internal/hookrouter/... ./internal/hookledger/...
git add internal/hookrouter internal/hookledger docs/CLI.md CHANGELOG.md
git commit -m "hook: opt-in targeted Read narrowing, with a Write interlock after a narrowed Read"
```

---

## Task 10: Spike: capture the Read `tool_response` shape for a PostToolUse truncation design

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/hook_post.go` (Task 6), `internal/tee/*.go` (`tee.Dir`), and code.claude.com/docs/en/hooks, the PostToolUse decision control section.
- Do not touch: the default behaviour of `post-tool` (capture is opt-in by environment variable).
- Done when: `go test -race ./internal/cli/ -run Capture` passes. The **MAINTAINER ACTION** in Step 4 is reported as pending.

**Depends on:** Task 6.

**Files:**
- Create: `internal/cli/hook_capture.go`, `internal/cli/hook_capture_test.go`
- Modify: `internal/cli/hook_post.go` (one call)

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

func TestCaptureReadResponseIsOptInAndBounded(t *testing.T) {
	root := t.TempDir()
	in := hookrouter.PostInput{ToolName: "Read", ToolResponse: []byte(`{"type":"text","file":{"content":"` + strings.Repeat("a", 100_000) + `"}}`)}
	t.Setenv("GRAPHLUME_HOOK_CAPTURE", "")
	captureReadResponse(root, in, time.Unix(7, 0))
	if _, err := os.Stat(filepath.Join(root, tee.Dir)); !os.IsNotExist(err) {
		t.Fatal("captured without the opt-in")
	}
	t.Setenv("GRAPHLUME_HOOK_CAPTURE", "1")
	captureReadResponse(root, in, time.Unix(7, 0))
	b, err := os.ReadFile(filepath.Join(root, tee.Dir, "read-response-7.json"))
	if err != nil || len(b) > captureMax || !strings.HasPrefix(string(b), `{"type":"text"`) {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
}
```

If `tee.Dir` is not the exported name of the log directory constant, use the one `internal/cli/hook_setup.go:20` uses (`teeIgnore = tee.Dir + "/"`).

- [ ] **Step 2: Run the test**

`go test ./internal/cli/ -run Capture -count=1`. Expected: build failure, `undefined: captureReadResponse`.

- [ ] **Step 3: Implement**

`internal/cli/hook_capture.go`:

```go
package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

// captureMax bounds one captured response.
const captureMax = 64 << 10

// captureReadResponse keeps the start of one Read tool_response in the
// project's tee directory (ignored by Git and by Claude Code), only when
// GRAPHLUME_HOOK_CAPTURE=1. It exists for one question: what shape Claude
// Code gives a Read result, which a PostToolUse updatedToolOutput must match
// exactly or be ignored. The docs do not say (checked 2026-12-02).
func captureReadResponse(root string, in hookrouter.PostInput, now time.Time) {
	if os.Getenv("GRAPHLUME_HOOK_CAPTURE") != "1" || in.ToolName != "Read" {
		return
	}
	dir := filepath.Join(root, tee.Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	b := in.ToolResponse
	if len(b) > captureMax {
		b = b[:captureMax]
	}
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("read-response-%d.json", now.Unix())), b, 0o600)
}
```

In `postTool`, in the `case in.ToolName == "Read":` branch, call `captureReadResponse(root, in, now)` first.

- [ ] **Step 4: MAINTAINER ACTION: capture one real payload and decide**

This step is not run by the subagent. It is reported as pending:

1. In a scratch project with `init --claude` done, run `GRAPHLUME_HOOK_CAPTURE=1 claude` and ask it to read one file of more than 300 lines.
2. Open `.graphlume/tee/read-response-*.json`.
3. Record the top-level keys and the type of the content field under a new heading "Spike result (Task 10)" at the end of this plan.
4. Decide one of:
   - **(a) Prototype**: a follow-up task writes `updatedToolOutput` in that exact shape. It holds the head of the file, the outline and a `TRUNCATED by GraphLume` marker, and is armed with the Task 9 interlock;
   - **(b) Drop**: the shape is unstable or not overridable.

   Remove the capture code in either case once the decision is recorded.

- [ ] **Step 5: Verify and commit**

```bash
go vet ./... && go test -race ./internal/cli/ -run 'Capture|PostTool'
git add internal/cli/hook_capture.go internal/cli/hook_capture_test.go internal/cli/hook_post.go
git commit -m "hook: GRAPHLUME_HOOK_CAPTURE=1 keeps one Read result's shape, for the truncation spike"
```

---

## Task 11: `gain` subtracts the reads that followed an outline

**Agent brief**
- Model: sonnet
- Read first: `internal/discover/gain.go` (all), `internal/cli/gain.go` (all), `internal/hookledger/session.go` (Task 5).
- Do not touch: `internal/discover/scanner.go`.
- Done when: `go test -race ./internal/discover/ ./internal/cli/ -run 'Gain'` passes.

**Depends on:** Task 5, Task 6.

**Files:**
- Modify: `internal/discover/gain.go`, `internal/cli/gain.go`
- Create: `internal/discover/gain_net_test.go`

- [ ] **Step 1: Write the failing test**

```go
package discover

import (
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

// A 40 KB file answered with a 2 KB outline, then read in a 6 KB range by the
// same session: the guard kept 32 KB out of the context, not 38 KB.
func TestReadSavingIsNetOfFollowUpReads(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := hookledger.Hash("/r/big.go")
	rows := []hookledger.Row{{Session: "s", Time: t0, Tool: "Read", Hash: h, Route: hookledger.RouteRead, Raw: 40000, Compressed: 2000}}
	reads := []hookledger.ReadRow{
		{Session: "s", Time: t0.Add(time.Second), Hash: h, Bytes: 6000, Ranged: true},
		{Session: "other", Time: t0.Add(time.Second), Hash: h, Bytes: 9999}, // another session: not subtracted
		{Session: "s", Time: t0.Add(-time.Second), Hash: h, Bytes: 7777},    // before the outline: not subtracted
	}
	g := SumNet(rows, reads, 7, t0.Add(-time.Hour))
	if g.Read.FollowUp != 6000 || g.Read.Saved != 8000 || g.TotalSaved != 8000 {
		t.Fatalf("read = %+v, total saved %d", g.Read, g.TotalSaved)
	}
	if len(g.ByDay) != 1 || g.ByDay[0].Saved != 8000 {
		t.Fatalf("by day = %+v", g.ByDay)
	}
	if g.Read.Basis == Sum(rows, 7, t0).Read.Basis {
		t.Fatal("the basis still says upper bound")
	}
}

// Without read rows (a ledger from before the recorder) nothing changes.
func TestSumNetWithoutReadsIsSum(t *testing.T) {
	rows := []hookledger.Row{{Session: "s", Time: time.Unix(1, 0), Tool: "Read", Hash: "h", Route: hookledger.RouteRead, Raw: 400, Compressed: 20}}
	if a, b := SumNet(rows, nil, 7, time.Unix(0, 0)), Sum(rows, 7, time.Unix(0, 0)); a.Read != b.Read || a.TotalSaved != b.TotalSaved {
		t.Fatalf("%+v vs %+v", a.Read, b.Read)
	}
}
```

- [ ] **Step 2: Run the test**

`go test ./internal/discover/ -run 'Net' -count=1`. Expected: build failure, `undefined: SumNet`.

- [ ] **Step 3: Implement**

In `internal/discover/gain.go`, add to `Line`:

```go
	// FollowUp is what the same session read of the same file after the
	// guard answered (Read guard only; 0 when the recorder kept no reads).
	FollowUp int64 `json:"follow_up_read_bytes,omitempty"`
```

and add:

```go
// SumNet is Sum with the Read guard's figure made net: from each file it
// answered for, it subtracts what the same session then read of that file
// (the PostToolUse recorder's rows). With no read rows it is Sum.
func SumNet(rows []hookledger.Row, reads []hookledger.ReadRow, days int, since time.Time) Gain {
	g := Sum(rows, days, since)
	if len(reads) == 0 {
		return g
	}
	type key struct{ session, hash string }
	first := map[key]time.Time{}
	for _, r := range rows {
		if r.ExitCode != nil || r.Route != hookledger.RouteRead {
			continue
		}
		k := key{r.Session, r.Hash}
		if t, ok := first[k]; !ok || r.Time.Before(t) {
			first[k] = r.Time
		}
	}
	byDay := map[string]int{}
	for i, d := range g.ByDay {
		byDay[d.Date] = i
	}
	for _, rd := range reads {
		t, ok := first[key{rd.Session, rd.Hash}]
		if rd.Rewritten || !ok || rd.Time.Before(t) {
			continue
		}
		g.Read.FollowUp += rd.Bytes
		if i, ok := byDay[rd.Time.Local().Format("2006-01-02")]; ok {
			g.ByDay[i].Saved -= rd.Bytes / 4
		}
	}
	g.Read.Saved = (g.Read.Raw - g.Read.Compressed - g.Read.FollowUp) / 4
	g.Read.Basis = "net: the whole file, less the outline, less what the session read of that file afterwards"
	g.TotalShown += g.Read.FollowUp
	g.TotalSaved = (g.TotalRaw - g.TotalShown) / 4
	return g
}
```

In `internal/cli/gain.go`:
- add:

```go
// ledgerReads is what the PostToolUse recorder kept since t; none without it.
func ledgerReads(ctx context.Context, root string, t time.Time) []hookledger.ReadRow {
	l, err := hookledger.OpenReadOnly(ctx, root)
	if err != nil {
		return nil
	}
	defer func() { _ = l.Close() }()
	reads, _ := l.ReadsSince(ctx, t)
	return reads
}
```

- replace `sum := discover.Sum(rows, days, since)` with `sum := discover.SumNet(rows, ledgerReads(cmd.Context(), root, since), days, since)`;
- update the `Long` text. Replace "The Read guard's figure is an upper bound (the parts read afterwards are not subtracted)" with "The Read guard's figure is net of what the session read of the same file afterwards when the PostToolUse recorder is registered (`init --claude`), and an upper bound otherwise".

- [ ] **Step 4: Run the tests**

```bash
go test ./internal/discover/ ./internal/cli/ -run 'Gain|Net' -count=1
```

Expected: PASS.

- [ ] **Step 5: Verify and commit**

```bash
go vet ./... && go test -race ./internal/discover/... ./internal/cli/ -run Gain
git add internal/discover/gain.go internal/discover/gain_net_test.go internal/cli/gain.go
git commit -m "gain: the Read guard's saving is net of what the session read of that file afterwards"
```

---

## Task 12: The paired `claude -p` harness: runner, arms, CLI block, transcript summary

**Agent brief**
- Model: sonnet
- Read first:
  - `benchmarks/run_agent_eval.sh:1-40` (what exists: byte counts only, no model, F18);
  - `docs/BENCHMARKING.md:322-366` (the hand-run rounds and the "no token claim" rule);
  - code.claude.com/docs/en/cli-reference for the flags used below (`-p`, `--output-format stream-json`, `--verbose`, `--strict-mcp-config`, `--mcp-config`, `--settings`, `--setting-sources`, `--permission-mode`, `--allowedTools`, `--max-turns`, `--no-session-persistence`, `--model`; all present on 2026-12-02).
- Do not touch: `benchmarks/run_agent_eval.sh` (Task 14 relabels it). No Go code changes.
- Done when: `python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'` passes (the parse and block tests here; the analysis tests come in Task 13), and the stub dry run in Step 4 writes two result rows with `"success": 1`.

**Files:**
- Create:
  - `benchmarks/agent/run.sh`
  - `benchmarks/agent/settings.py`
  - `benchmarks/agent/block-cli.py`
  - `benchmarks/agent/parse_stream.py`
  - `benchmarks/agent/score.py`
  - `benchmarks/agent/stub-claude.sh`
  - `benchmarks/agent/arms/*.json` (8 files)
  - `benchmarks/agent/test_harness.py`

The code below was run on 2026-12-02 against the stub. The unit tests and the dry run passed.

- [ ] **Step 1: Write the failing test** `benchmarks/agent/test_harness.py`

```python
"""Harness tests: python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import parse_stream  # noqa: E402


class ParseStream(unittest.TestCase):
    def test_stub_transcript(self):
        env = dict(os.environ, STUB_ANSWER="cmd.go:Execute")
        out = subprocess.run([os.path.join(HERE, "stub-claude.sh"), "-p", "q"], env=env, check=True,
                             capture_output=True, text=True).stdout
        s = parse_stream.summarize(out.splitlines())
        self.assertEqual((s["turns"], s["total_tokens"], s["read_calls"], s["read_bytes"]), (3, 490, 2, 20))
        self.assertEqual((s["blind_writes"], s["interlock_fires"], s["residual_context_tokens"]), (1, 1, 320))
        self.assertEqual(s["result"], "cmd.go:Execute")
        self.assertFalse(s["is_error"])
        self.assertAlmostEqual(s["cost_usd"], 0.0123)


class BlockCLI(unittest.TestCase):
    def run_hook(self, command, root):
        ev = json.dumps({"tool_name": "Bash", "tool_input": {"command": command}, "cwd": root})
        return subprocess.run([sys.executable, os.path.join(HERE, "block-cli.py")], input=ev, capture_output=True,
                              text=True, env=dict(os.environ, CLAUDE_PROJECT_DIR=root), check=True).stdout

    def test_blocks_and_counts_the_cli_only(self):
        root = tempfile.mkdtemp()
        for cmd in ("graphlume callers X", "cd a && graphlume --json search y", "/usr/local/bin/graphlume status"):
            self.assertIn('"deny"', self.run_hook(cmd, root), cmd)
        for cmd in ("ls", "grep -rn graphlumeX .", "echo graphlume-bench"):
            self.assertEqual(self.run_hook(cmd, root), "", cmd)
        with open(os.path.join(root, ".bench-contamination"), encoding="utf-8") as f:
            self.assertEqual(len(f.readlines()), 3)


class Settings(unittest.TestCase):
    def test_every_arm_blocks_the_cli_and_hook_b_has_the_recorder(self):
        for name in sorted(os.listdir(os.path.join(HERE, "arms"))):
            out = tempfile.mkdtemp()
            sp, mp = subprocess.run([sys.executable, os.path.join(HERE, "settings.py"), os.path.join(HERE, "arms", name),
                                     HERE, "/w", out], capture_output=True, text=True, check=True).stdout.split()
            s, m = json.load(open(sp)), json.load(open(mp))
            self.assertIn("block-cli.py", s["hooks"]["PreToolUse"][0]["hooks"][0]["command"], name)
            self.assertEqual(name == "control.json", m["mcpServers"] == {}, name)
            if name == "hook-B.json":
                self.assertEqual(s["hooks"]["PostToolUse"][0]["matcher"], "^(Read|mcp__graphlume__.*)$")


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it**

`python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'`. Expected: `ModuleNotFoundError: No module named 'parse_stream'`.

- [ ] **Step 3: Create the files**

`benchmarks/agent/parse_stream.py`:

```python
#!/usr/bin/env python3
"""Summarise one `claude -p --output-format stream-json --verbose` transcript.

Reads the JSON lines on stdin (or a path) and prints one JSON object: turns,
tokens split four ways, cost, Read calls and bytes, writes made without a full
Read of the file first (blind_writes), interlock denials, the final answer,
and the residual context (what the model saw on its last turn).

The stream format is Claude Code's; every field is read defensively, and a
missing one counts as 0 rather than failing the run.
"""
import json
import sys

INTERLOCK = "only through a Read narrowed to a range"


def _text(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "".join(c.get("text", "") for c in content if isinstance(c, dict))
    return ""


def summarize(lines):
    s = {
        "turns": 0, "input_tokens": 0, "cache_read_tokens": 0, "cache_creation_tokens": 0,
        "output_tokens": 0, "total_tokens": 0, "cost_usd": 0.0, "read_calls": 0, "read_bytes": 0,
        "blind_writes": 0, "interlock_fires": 0, "graphlume_calls": 0, "residual_context_tokens": 0,
        "is_error": True, "result": "", "model": "", "claude_code_version": "",
    }
    tool_uses = {}
    full_reads = set()
    for raw in lines:
        raw = raw.strip()
        if not raw:
            continue
        try:
            ev = json.loads(raw)
        except ValueError:
            continue
        t = ev.get("type")
        if t == "system" and ev.get("subtype") == "init":
            s["model"] = ev.get("model", "")
            s["claude_code_version"] = ev.get("claude_code_version", ev.get("version", ""))
        elif t == "assistant":
            msg = ev.get("message", {})
            u = msg.get("usage") or {}
            ctx = u.get("input_tokens", 0) + u.get("cache_read_input_tokens", 0) + u.get("cache_creation_input_tokens", 0)
            if ctx:
                s["residual_context_tokens"] = ctx
            for block in msg.get("content", []) or []:
                if not isinstance(block, dict) or block.get("type") != "tool_use":
                    continue
                name, inp = block.get("name", ""), block.get("input") or {}
                tool_uses[block.get("id")] = (name, inp)
                if name == "Read":
                    s["read_calls"] += 1
                    if not any(k in inp for k in ("offset", "limit", "pages")):
                        full_reads.add(inp.get("file_path"))
                elif name == "Write" and inp.get("file_path") not in full_reads:
                    s["blind_writes"] += 1
                elif name.startswith("mcp__graphlume__"):
                    s["graphlume_calls"] += 1
        elif t == "user":
            for block in (ev.get("message", {}).get("content") or []):
                if not isinstance(block, dict) or block.get("type") != "tool_result":
                    continue
                name, _ = tool_uses.get(block.get("tool_use_id"), ("", {}))
                text = _text(block.get("content"))
                if name == "Read" and not block.get("is_error"):
                    s["read_bytes"] += len(text.encode("utf-8"))
                if name == "Write" and INTERLOCK in text:
                    s["interlock_fires"] += 1
        elif t == "result":
            u = ev.get("usage") or {}
            s["turns"] = ev.get("num_turns", 0)
            s["cost_usd"] = float(ev.get("total_cost_usd", 0.0) or 0.0)
            s["input_tokens"] = u.get("input_tokens", 0)
            s["cache_read_tokens"] = u.get("cache_read_input_tokens", 0)
            s["cache_creation_tokens"] = u.get("cache_creation_input_tokens", 0)
            s["output_tokens"] = u.get("output_tokens", 0)
            s["is_error"] = bool(ev.get("is_error", False))
            s["result"] = ev.get("result", "") or ""
    s["total_tokens"] = s["input_tokens"] + s["cache_read_tokens"] + s["cache_creation_tokens"] + s["output_tokens"]
    return s


if __name__ == "__main__":
    src = open(sys.argv[1], encoding="utf-8") if len(sys.argv) > 1 else sys.stdin
    json.dump(summarize(src), sys.stdout)
    sys.stdout.write("\n")
```

`benchmarks/agent/stub-claude.sh`:

```bash
#!/usr/bin/env bash
# stub-claude.sh: stands in for `claude` in a dry run of the harness. It runs
# no model. It reads the prompt (the argument after -p), answers with the
# task's truth from $STUB_ANSWER, and prints a stream-json transcript in the
# shape parse_stream.py reads: one full Read, one ranged Read, one Write, and a
# result line. A dry run with it must score every task a success.
set -euo pipefail
cat <<JSON
{"type":"system","subtype":"init","model":"stub","claude_code_version":"0.0.0-stub","session_id":"stub"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/w/a.go"}}],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":50,"output_tokens":5}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"package a\n"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/w/b.go","offset":10,"limit":5}},{"type":"tool_use","id":"t3","name":"Write","input":{"file_path":"/w/b.go","content":"x"}}],"usage":{"input_tokens":20,"cache_read_input_tokens":300,"cache_creation_input_tokens":0,"output_tokens":5}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"0123456789"}]},{"type":"tool_result","tool_use_id":"t3","is_error":true,"content":"GraphLume: this session has read /w/b.go only through a Read narrowed to a range"}]}}
{"type":"result","subtype":"success","is_error":false,"num_turns":3,"total_cost_usd":0.0123,"result":"${STUB_ANSWER:-}","usage":{"input_tokens":30,"cache_read_input_tokens":400,"cache_creation_input_tokens":50,"output_tokens":10}}
JSON
```

`benchmarks/agent/block-cli.py`:

```python
#!/usr/bin/env python3
"""PreToolUse hook on Bash, in EVERY arm: deny any command that runs the
graphlume CLI, so the control arm cannot reach GraphLume through the shell
(CodeGraph's published runs found 26 of 28 control runs did without this).
Each block is counted in $CLAUDE_PROJECT_DIR/.bench-contamination."""
import json
import os
import re
import sys

try:
    ev = json.load(sys.stdin)
except ValueError:
    sys.exit(0)
cmd = (ev.get("tool_input") or {}).get("command", "")
if re.search(r"(^|[\s/;&|(`])graphlume(\s|$)", cmd):
    root = os.environ.get("CLAUDE_PROJECT_DIR") or ev.get("cwd") or "."
    with open(os.path.join(root, ".bench-contamination"), "a", encoding="utf-8") as f:
        f.write("1\n")
    json.dump({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny",
                                      "permissionDecisionReason": "The graphlume CLI is not available in this benchmark."}}, sys.stdout)
```

`benchmarks/agent/settings.py`:

```python
#!/usr/bin/env python3
"""settings.py ARM.json BENCH_DIR WORKDIR OUTDIR: write the run's Claude Code
settings (hooks) and MCP config for one arm; print their two paths."""
import json
import os
import sys

arm = json.load(open(sys.argv[1], encoding="utf-8"))
bench, work, out = sys.argv[2], sys.argv[3], sys.argv[4]
pre = [{"matcher": "Bash", "hooks": [{"type": "command", "command": f"python3 {bench}/block-cli.py", "timeout": 5}]}]
post = []
hooks = arm.get("hooks", "none")
if hooks in ("A", "A+", "B"):
    pre.append({"matcher": "Bash|Read|Grep|Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]})
if hooks in ("A+", "B"):
    post.append({"matcher": "^(Read|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]})
settings = {"hooks": {"PreToolUse": pre}}
if post:
    settings["hooks"]["PostToolUse"] = post
servers = {}
if arm.get("profile"):
    env = {"GRAPHLUME_MCP_ALWAYS_LOAD": "1"} if arm.get("always_load") else {}
    servers["graphlume"] = {"command": "graphlume", "args": ["--project", work, "serve", "--profile", arm["profile"]], "env": env}
sp, mp = os.path.join(out, "settings.json"), os.path.join(out, "mcp.json")
json.dump(settings, open(sp, "w", encoding="utf-8"), indent=2)
json.dump({"mcpServers": servers}, open(mp, "w", encoding="utf-8"), indent=2)
print(sp, mp)
```

`benchmarks/agent/score.py`:

```python
#!/usr/bin/env python3
"""Score one run: score.py TASK.json WORKDIR SUMMARY.json ARM REPEAT > row.json

success:
  read task  - the final answer contains every truth.expect_all string and
               none of truth.expect_none;
  edit task  - `check` exits 0 in WORKDIR, and no write truncated a file.
truncating_writes: files the run changed (git diff against the task's sha)
  that lost more than half their original lines, unless the task lists them
  in allowed_rewrites.
"""
import json
import subprocess
import sys


def truncating(workdir, sha, allowed):
    out = subprocess.run(["git", "-C", workdir, "diff", "--numstat", sha], capture_output=True, text=True).stdout
    n = 0
    for line in out.splitlines():
        parts = line.split("\t")
        if len(parts) != 3 or parts[0] == "-" or parts[2] in allowed:
            continue
        deleted = int(parts[1])
        orig = subprocess.run(["git", "-C", workdir, "show", f"{sha}:{parts[2]}"], capture_output=True, text=True)
        if orig.returncode != 0:
            continue  # a new file cannot be truncated
        lines = orig.stdout.count("\n")
        if lines and deleted > lines / 2:
            n += 1
    return n


def main(task_path, workdir, summary_path, arm, repeat):
    task = json.load(open(task_path, encoding="utf-8"))
    s = json.load(open(summary_path, encoding="utf-8"))
    trunc = truncating(workdir, task["sha"], set(task.get("allowed_rewrites", [])))
    if task["kind"] == "read":
        ans = s.get("result", "")
        ok = all(x in ans for x in task["truth"].get("expect_all", [])) and not any(
            x in ans for x in task["truth"].get("expect_none", []))
    else:
        ok = subprocess.run(["bash", "-c", task["check"]], cwd=workdir).returncode == 0 and trunc == 0
    contamination = 0
    try:
        contamination = sum(1 for _ in open(f"{workdir}/.bench-contamination", encoding="utf-8"))
    except OSError:
        pass
    row = {"task": task["id"], "category": task["category"], "kind": task["kind"], "arm": arm, "repeat": int(repeat),
           "success": int(ok and not s.get("is_error", True)), "truncating_writes": trunc,
           "contamination": contamination, **{k: v for k, v in s.items() if k != "result"}}
    json.dump(row, sys.stdout)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main(*sys.argv[1:6])
```

`benchmarks/agent/run.sh`:

```bash
#!/usr/bin/env bash
# ==============================================================================
# The paired agent eval: real `claude -p` runs, every task in every arm.
#
# Usage:
#   benchmarks/agent/run.sh --tasks DIR --arms a,b[,c...] --repeats N --out DIR \
#       [--model ID] [--max-turns N] [--seed N] [--claude PATH]
#
# For each (task, arm, repeat), in an order shuffled once with --seed:
#   1. a fresh clone of the task's repository at its pinned sha, in a temp dir;
#   2. for an arm with a GraphLume profile: init, index, resolve --accuracy fast;
#      for hook-B also read_rewrite = "targeted" in .graphlume/pipeline.toml;
#   3. claude -p with --strict-mcp-config, --setting-sources project,local and
#      the arm's settings (hooks) and MCP config; the graphlume CLI is blocked
#      through Bash in EVERY arm (block-cli.py), and blocks are counted;
#   4. the transcript summarised (parse_stream.py) and scored (score.py), one
#      JSON line appended to OUT/results.jsonl.
# Transcripts are kept in OUT/runs/. Nothing in your checkout is touched.
#
# Run it inside the graphlume-bench container (bench/Dockerfile), with
# ANTHROPIC_API_KEY set. It spends real money: tasks x arms x repeats runs.
# Analyse with:  benchmarks/agent/analyze.py OUT/results.jsonl --baseline A --treatment B
# Requires git, python3, claude, and graphlume on PATH for GraphLume arms.
# ==============================================================================
set -euo pipefail

BENCH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TASKS="" ARMS="" REPEATS=5 OUT="" MODEL="" MAXTURNS=40 SEED=1 CLAUDE="${CLAUDE:-claude}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --tasks) TASKS="$2"; shift 2 ;;
    --arms) ARMS="$2"; shift 2 ;;
    --repeats) REPEATS="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    --model) MODEL="$2"; shift 2 ;;
    --max-turns) MAXTURNS="$2"; shift 2 ;;
    --seed) SEED="$2"; shift 2 ;;
    --claude) CLAUDE="$2"; shift 2 ;;
    *) sed -n '3,25p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2; exit 2 ;;
  esac
done
[[ -n "$TASKS" && -n "$ARMS" && -n "$OUT" ]] || { echo "need --tasks, --arms and --out" >&2; exit 2; }
mkdir -p "$OUT/runs"
CACHE="$OUT/cache"; mkdir -p "$CACHE"

# The schedule: every (task, arm, repeat), shuffled once, reproducibly.
SCHEDULE="$(python3 - "$TASKS" "$ARMS" "$REPEATS" "$SEED" <<'PY'
import glob, os, random, sys
tasks = sorted(glob.glob(os.path.join(sys.argv[1], "*.json")))
arms = sys.argv[2].split(",")
runs = [(t, a, r) for t in tasks for a in arms for r in range(int(sys.argv[3]))]
random.Random(int(sys.argv[4])).shuffle(runs)
for t, a, r in runs:
    print(t, a, r)
PY
)"

while read -r TASK ARM REP; do
  [[ -n "$TASK" ]] || continue
  ID="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["id"])' "$TASK")"
  URL="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["repo"])' "$TASK")"
  SHA="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["sha"])' "$TASK")"
  PROMPT="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["prompt"])' "$TASK")"
  ARMFILE="$BENCH/arms/$ARM.json"
  [[ -f "$ARMFILE" ]] || { echo "no arm $ARM" >&2; exit 2; }
  RUN="$OUT/runs/$ID.$ARM.$REP"; mkdir -p "$RUN"
  echo "==> $ID $ARM #$REP" >&2

  # 1. a fresh clone at the pinned sha (one mirror per repository, cached)
  MIRROR="$CACHE/$(echo "$URL" | tr -c 'A-Za-z0-9' '_')"
  [[ -d "$MIRROR" ]] || git clone --quiet --mirror "$URL" "$MIRROR"
  W="$(mktemp -d "${TMPDIR:-/tmp}/glbench-XXXXXX")/repo"
  git clone --quiet "$MIRROR" "$W"
  git -C "$W" checkout --quiet "$SHA"

  # 2. the index, for an arm that serves GraphLume
  PROFILE="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("profile",""))' "$ARMFILE")"
  if [[ -n "$PROFILE" ]]; then
    (cd "$W" && graphlume init >/dev/null && graphlume index >/dev/null && graphlume resolve --accuracy fast >/dev/null)
    if [[ "$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("read_rewrite",""))' "$ARMFILE")" == "targeted" ]]; then
      printf 'read_rewrite = "targeted"\n' >> "$W/.graphlume/pipeline.toml"
    fi
  fi

  # 3. the run
  read -r SETTINGS MCP < <(python3 "$BENCH/settings.py" "$ARMFILE" "$BENCH" "$W" "$RUN")
  START=$(date +%s)
  (cd "$W" && CLAUDE_PROJECT_DIR="$W" "$CLAUDE" -p "$PROMPT" --output-format stream-json --verbose \
      --strict-mcp-config --mcp-config "$MCP" --settings "$SETTINGS" --setting-sources project,local \
      --permission-mode acceptEdits --allowedTools "Read,Grep,Glob,Edit,Write,Bash,mcp__graphlume__*" \
      --max-turns "$MAXTURNS" --no-session-persistence ${MODEL:+--model "$MODEL"} \
      > "$RUN/transcript.jsonl" 2> "$RUN/stderr.log") || true
  WALL=$(( $(date +%s) - START ))

  # 4. summary and score
  python3 "$BENCH/parse_stream.py" "$RUN/transcript.jsonl" > "$RUN/summary.json"
  python3 "$BENCH/score.py" "$TASK" "$W" "$RUN/summary.json" "$ARM" "$REP" \
    | python3 -c 'import json,sys;r=json.loads(sys.stdin.read());r["wall_s"]=int(sys.argv[1]);print(json.dumps(r))' "$WALL" \
    >> "$OUT/results.jsonl"
  git -C "$W" diff > "$RUN/diff.patch" || true
  rm -rf "$(dirname "$W")"
done <<< "$SCHEDULE"
echo "==> results in $OUT/results.jsonl" >&2
```

The arm files, one JSON object each:

- `benchmarks/agent/arms/control.json`: `{}`
- `benchmarks/agent/arms/gl-compact.json`: `{"profile": "compact"}`
- `benchmarks/agent/arms/gl-minimal.json`: `{"profile": "minimal"}`
- `benchmarks/agent/arms/gl-compact-alwaysload.json`: `{"profile": "compact", "always_load": true}`
- `benchmarks/agent/arms/hook-off.json`: `{"profile": "compact", "hooks": "none"}`
- `benchmarks/agent/arms/hook-A.json`: `{"profile": "compact", "hooks": "A"}`
- `benchmarks/agent/arms/hook-Aplus.json`: `{"profile": "compact", "hooks": "A+"}`
- `benchmarks/agent/arms/hook-B.json`: `{"profile": "compact", "hooks": "B", "read_rewrite": "targeted"}`

Then run `chmod +x benchmarks/agent/*.sh benchmarks/agent/*.py`.

Two design notes for the reviewer:
- `--permission-mode acceptEdits` together with `--allowedTools` keeps a headless run from stopping at a prompt without granting `bypassPermissions`. Hook B's narrowed Read still goes through the user's permission rules, because it carries no decision.
- The graphlume CLI is blocked in **every** arm, including the GraphLume arms, so the comparison is MCP against no MCP, not MCP against MCP plus CLI.

- [ ] **Step 4: Run the tests and a stub dry run**

```bash
python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'
T=$(mktemp -d); git init -q "$T/src" && (cd "$T/src" && printf 'package a\n\nfunc Execute() {}\n' > a.go && git add . && git -c user.email=a@b -c user.name=n commit -qm x)
SHA=$(git -C "$T/src" rev-parse HEAD); mkdir "$T/tasks"
printf '{"id":"dry-01","category":"control","kind":"read","repo":"%s","sha":"%s","prompt":"Where is Execute defined?","truth":{"expect_all":["a.go:Execute"]},"check":"","allowed_rewrites":[]}\n' "$T/src" "$SHA" > "$T/tasks/t1.json"
STUB_ANSWER="a.go:Execute" benchmarks/agent/run.sh --tasks "$T/tasks" --arms control --repeats 2 --out "$T/out" --claude "$PWD/benchmarks/agent/stub-claude.sh"
wc -l "$T/out/results.jsonl"; grep -c '"success": 1' "$T/out/results.jsonl"
```

Expected:
- `OK` (3 tests);
- `2 …/results.jsonl` and `2`.

- [ ] **Step 5: Commit**

```bash
git add benchmarks/agent
git commit -m "bench: a paired claude -p agent harness with the graphlume CLI blocked in every arm"
```

---

## Task 13: Paired analysis with task-clustered bootstrap intervals and the pre-registered decision

**Agent brief**
- Model: sonnet
- Read first: `benchmarks/agent/score.py` and `parse_stream.py` (Task 12: the row fields), and `docs/rfc-review/research/agent-ux-accuracy.md` §1(d) "Eval protocol" and §6(d).
- Do not touch: the Task 12 files.
- Done when: `python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'` passes (7 tests).

**Depends on:** Task 12.

**Files:**
- Create: `benchmarks/agent/analyze.py`, `benchmarks/agent/test_analyze.py`

- [ ] **Step 1: Write the failing test** `benchmarks/agent/test_analyze.py`

```python
"""Tests for analyze.py and parse_stream.py: python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'"""
import json
import os
import random
import subprocess
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import analyze  # noqa: E402
import parse_stream  # noqa: E402


def constant_rows():
    rows = []
    for i in range(20):
        cat = "shared-method" if i < 10 else "control"
        for arm, succ, cost, tok, turns in (("control", 1, 0.50, 100000, 10), ("gl-compact", 1, 0.40, 90000, 8)):
            for rep in range(5):
                rows.append({"task": f"t{i:02d}", "category": cat, "arm": arm, "repeat": rep, "success": succ,
                             "cost_usd": cost, "total_tokens": tok, "turns": turns,
                             "residual_context_tokens": tok // 2, "truncating_writes": 0})
    return rows


def varied_rows():
    r = random.Random(7)
    rows = []
    for i in range(20):
        for arm in ("control", "gl-compact"):
            for rep in range(5):
                rows.append({"task": f"t{i:02d}", "category": "shared-method" if i % 2 else "control", "arm": arm,
                             "repeat": rep, "success": r.randint(0, 1), "cost_usd": r.uniform(0.2, 1.0),
                             "total_tokens": r.randint(50000, 150000), "turns": r.randint(5, 20),
                             "residual_context_tokens": r.randint(20000, 80000),
                             "truncating_writes": 1 if (arm == "gl-compact" and i == 3 and rep == 0) else 0})
    return rows


class Analyze(unittest.TestCase):
    def test_constant_difference_has_a_point_interval(self):
        r = analyze.paired(constant_rows(), "control", "gl-compact", seed=1, resamples=1000)
        self.assertEqual(r["tasks"], 20)
        c = r["overall"]["cost_usd"]
        self.assertAlmostEqual(c["mean_diff"], -0.10, places=9)
        self.assertAlmostEqual(c["ci95"][0], -0.10, places=9)
        self.assertAlmostEqual(c["ci95"][1], -0.10, places=9)
        self.assertEqual(r["overall"]["turns"]["mean_diff"], -2)
        self.assertEqual(r["overall"]["success"]["mean_diff"], 0)
        self.assertEqual(set(r["by_category"]), {"shared-method", "control"})
        self.assertTrue(r["decision"]["promote"])

    def test_deterministic_for_a_seed(self):
        a = analyze.paired(varied_rows(), "control", "gl-compact", seed=3, resamples=500)
        b = analyze.paired(varied_rows(), "control", "gl-compact", seed=3, resamples=500)
        self.assertEqual(json.dumps(a, sort_keys=True), json.dumps(b, sort_keys=True))

    def test_interval_holds_the_mean(self):
        r = analyze.paired(varied_rows(), "control", "gl-compact", seed=1, resamples=2000)
        for m, v in r["overall"].items():
            self.assertLessEqual(v["ci95"][0], v["mean_diff"] + 1e-12, m)
            self.assertGreaterEqual(v["ci95"][1], v["mean_diff"] - 1e-12, m)

    def test_one_truncating_write_blocks_promotion(self):
        r = analyze.paired(varied_rows(), "control", "gl-compact", seed=1, resamples=500)
        self.assertEqual(r["truncating_writes"], {"control": 0, "gl-compact": 1})
        self.assertFalse(r["decision"]["promote"])


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it**

`python3 -m unittest discover -s benchmarks/agent -p 'test_analyze.py'`. Expected: `ModuleNotFoundError: No module named 'analyze'`.

- [ ] **Step 3: Create `benchmarks/agent/analyze.py`**

```python
#!/usr/bin/env python3
"""Paired analysis of the agent eval: one arm against a baseline, per task.

Usage:
  analyze.py RESULTS.jsonl --baseline control --treatment gl-compact [--seed 1] [--resamples 10000] [--json]

Each line of RESULTS.jsonl is one run (run.sh writes them). For every task
both arms ran, the arm's mean over its repeats is taken; the treatment's
mean minus the baseline's is the task's paired difference. The report gives
the mean paired difference with a 95% interval from a bootstrap over TASKS
(the cluster: repeats of one task are not independent), for success, cost,
total tokens, turns and residual context, overall and per category, plus the
count of truncating writes per arm and the pre-registered decision.

Deterministic for a seed. No figure is fixed in this file.
"""
import argparse
import json
import random
import sys
from collections import defaultdict

METRICS = ["success", "cost_usd", "total_tokens", "turns", "residual_context_tokens"]


def load(path):
    with open(path, encoding="utf-8") as f:
        return [json.loads(l) for l in f if l.strip()]


def task_means(rows, arm):
    acc = defaultdict(lambda: defaultdict(list))
    cats = {}
    for r in rows:
        if r["arm"] != arm:
            continue
        cats[r["task"]] = r.get("category", "")
        for m in METRICS:
            acc[r["task"]][m].append(float(r.get(m, 0)))
    return {t: {m: sum(v) / len(v) for m, v in ms.items()} for t, ms in acc.items()}, cats


def bootstrap_ci(diffs, resamples, rng):
    n = len(diffs)
    if n == 0:
        return (0.0, 0.0, 0.0)
    mean = sum(diffs) / n
    means = []
    for _ in range(resamples):
        means.append(sum(diffs[rng.randrange(n)] for _ in range(n)) / n)
    means.sort()
    lo = means[int(0.025 * resamples)]
    hi = means[min(resamples - 1, int(0.975 * resamples))]
    return (mean, lo, hi)


def paired(rows, baseline, treatment, seed=1, resamples=10000):
    b, cats = task_means(rows, baseline)
    t, _ = task_means(rows, treatment)
    tasks = sorted(set(b) & set(t))
    out = {"baseline": baseline, "treatment": treatment, "tasks": len(tasks), "seed": seed, "resamples": resamples,
           "overall": {}, "by_category": {}, "per_task": [], "truncating_writes": {}}
    for m in METRICS:
        diffs = [t[k][m] - b[k][m] for k in tasks]
        mean, lo, hi = bootstrap_ci(diffs, resamples, random.Random(f"{seed}:{m}"))
        out["overall"][m] = {"mean_diff": mean, "ci95": [lo, hi]}
    for cat in sorted({cats[k] for k in tasks}):
        ks = [k for k in tasks if cats[k] == cat]
        out["by_category"][cat] = {}
        for m in METRICS:
            diffs = [t[k][m] - b[k][m] for k in ks]
            mean, lo, hi = bootstrap_ci(diffs, resamples, random.Random(f"{seed}:{cat}:{m}"))
            out["by_category"][cat][m] = {"mean_diff": mean, "ci95": [lo, hi], "tasks": len(ks)}
    for k in tasks:
        out["per_task"].append({"task": k, "category": cats[k],
                                **{m: {"baseline": b[k][m], "treatment": t[k][m]} for m in METRICS}})
    for arm in (baseline, treatment):
        out["truncating_writes"][arm] = sum(int(r.get("truncating_writes", 0)) for r in rows if r["arm"] == arm)
    s, c = out["overall"]["success"], out["overall"]["cost_usd"]
    out["decision"] = {
        "success_non_inferior": s["ci95"][0] >= -0.03,
        "cost_lower": c["ci95"][1] < 0,
        "zero_truncating_writes": out["truncating_writes"][treatment] == 0,
    }
    out["decision"]["promote"] = all(out["decision"].values())
    return out


def markdown(r):
    lines = [f"Paired: {r['treatment']} minus {r['baseline']}, {r['tasks']} tasks, bootstrap over tasks "
             f"({r['resamples']} resamples, seed {r['seed']}). Losing rows are kept.", "",
             "| Metric | Mean difference | 95% interval |", "|---|---:|---:|"]
    for m, v in r["overall"].items():
        lines.append(f"| {m} | {v['mean_diff']:.4g} | [{v['ci95'][0]:.4g}, {v['ci95'][1]:.4g}] |")
    lines += ["", f"Truncating writes: {r['truncating_writes']}", f"Decision: {r['decision']}"]
    return "\n".join(lines)


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("results")
    ap.add_argument("--baseline", required=True)
    ap.add_argument("--treatment", required=True)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--resamples", type=int, default=10000)
    ap.add_argument("--json", action="store_true")
    a = ap.parse_args(argv)
    r = paired(load(a.results), a.baseline, a.treatment, a.seed, a.resamples)
    print(json.dumps(r, indent=2, sort_keys=True) if a.json else markdown(r))


if __name__ == "__main__":
    main(sys.argv[1:])
```

The decision rule mirrors the research protocol and PREREG.md (Task 14):
- success must be non-inferior: the lower 95% bound of the paired difference is at least −3 percentage points;
- cost must be lower: the upper bound is below 0;
- there must be zero truncating writes in the treatment arm.

The same function answers both questions:
- hooks: treatment `hook-B` or `hook-Aplus` against baseline `hook-A`;
- profile: treatment `gl-minimal` or `gl-compact-alwaysload` against baseline `gl-compact`.

- [ ] **Step 4: Run the tests**

`python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'`. Expected: `Ran 7 tests … OK`.

- [ ] **Step 5: Commit**

```bash
git add benchmarks/agent/analyze.py benchmarks/agent/test_analyze.py
git commit -m "bench: paired agent-eval analysis with task-clustered bootstrap intervals and the pre-registered decision"
```

---

## Task 14: Pre-registered task set and PREREG.md; relabel the byte-count script

**Agent brief**
- Model: sonnet
- Read first:
  - `scripts/bench/agenttruth/main.go:1-40` (Go ground truth: `list`, `callers`, `tests`, `pairs`, `impls`);
  - `benchmarks/agent/score.py` (the task fields it reads);
  - `docs/BENCHMARKING.md:322-366`;
  - `docs/rfc-review/research/agent-ux-accuracy.md` §1(d) and §6(d).
- Do not touch: anything outside `benchmarks/`.
- Done when: `python3 benchmarks/agent/validate_tasks.py benchmarks/agent/tasks` prints `25 tasks OK`, and `python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'` passes.

**Depends on:** Task 12, Task 13. Runs need Tasks 2, 8 and 9 built into the `graphlume` on PATH.

**Files:**
- Create: `benchmarks/agent/tasks/*.json` (25 files), `benchmarks/agent/validate_tasks.py`, `benchmarks/agent/PREREG.md`
- Modify: `benchmarks/run_agent_eval.sh` (header only)

- [ ] **Step 1: Write the validator first** (`benchmarks/agent/validate_tasks.py`)

```python
#!/usr/bin/env python3
"""validate_tasks.py DIR: check the pre-registered task set before any run.

Each task is one JSON object:
  id          unique, [a-z0-9-]+
  category    shared-method | interface-dispatch | tests-one-hop | impact | edit-mid-file | control
  kind        read | edit
  repo        a public https:// git URL (never a private repository)
  sha         40 hex characters, the pinned commit
  prompt      the question or the change, in plain English
  truth       {"source": how the answer was computed, "expect_all": [...], "expect_none": [...]}
              read tasks: expect_all is non-empty
  check       edit tasks: a shell command that exits 0 when the change is right
  allowed_rewrites  files an edit task may legitimately rewrite whole
The set must hold at least 20 non-control tasks and at least 5 controls.
"""
import glob
import json
import os
import re
import sys

CATS = {"shared-method", "interface-dispatch", "tests-one-hop", "impact", "edit-mid-file", "control"}


def check(path):
    t = json.load(open(path, encoding="utf-8"))
    errs = []
    if not re.fullmatch(r"[a-z0-9-]+", t.get("id", "")):
        errs.append("id")
    if t.get("category") not in CATS:
        errs.append("category")
    if t.get("kind") not in ("read", "edit"):
        errs.append("kind")
    if not str(t.get("repo", "")).startswith("https://"):
        errs.append("repo must be a public https URL")
    if not re.fullmatch(r"[0-9a-f]{40}", t.get("sha", "")):
        errs.append("sha")
    if not t.get("prompt"):
        errs.append("prompt")
    if t.get("kind") == "read" and not t.get("truth", {}).get("expect_all"):
        errs.append("read task without truth.expect_all")
    if t.get("kind") == "edit" and not t.get("check"):
        errs.append("edit task without check")
    if not t.get("truth", {}).get("source"):
        errs.append("truth.source")
    return t, errs


def main(d):
    tasks, bad, ids = [], 0, set()
    for p in sorted(glob.glob(os.path.join(d, "*.json"))):
        t, errs = check(p)
        if t.get("id") in ids:
            errs.append("duplicate id")
        ids.add(t.get("id"))
        for e in errs:
            print(f"{p}: {e}")
        bad += len(errs)
        tasks.append(t)
    controls = sum(1 for t in tasks if t.get("category") == "control")
    if len(tasks) - controls < 20 or controls < 5:
        print(f"need >= 20 tasks and >= 5 controls, have {len(tasks) - controls} and {controls}")
        bad += 1
    if bad:
        sys.exit(1)
    print(f"{len(tasks)} tasks OK")


if __name__ == "__main__":
    main(sys.argv[1])
```

Run `python3 benchmarks/agent/validate_tasks.py benchmarks/agent/tasks`. Expected: `need >= 20 tasks and >= 5 controls, have 0 and 0`, exit 1.

- [ ] **Step 2: Author the 25 tasks**

The repositories are public Go modules, so `scripts/bench/agenttruth` computes every truth with go/types and nothing from GraphLume:
- `https://github.com/spf13/cobra`
- `https://github.com/gin-gonic/gin`
- `https://github.com/go-chi/chi`
- `https://github.com/etcd-io/bbolt`
- `https://github.com/fsnotify/fsnotify`

Pin each to the sha that `git ls-remote <url> HEAD` returns on the day you author the set, and use that same sha in every task of that repository.

Quotas:
- 5 `shared-method` (read): "Which functions call `(*T).M`?", for a method name defined on 2 or more types (`agenttruth list` shows candidates). Truth: `agenttruth -dir <clone> callers T.M`. `expect_all` holds each caller as `file.go:Func`; `expect_none` holds one caller of a same-named method on another type.
- 4 `interface-dispatch` (read): "Which types implement `I`?" Truth: `agenttruth -dir <clone> impls`, filtered to `I`.
- 4 `tests-one-hop` (read): "Which tests exercise `T.M`, directly or through one function?" Truth: `agenttruth -dir <clone> tests T.M`.
- 3 `impact` (read): "If `F` gained a parameter, which functions would have to change?" Truth: the direct callers from `agenttruth callers`.
- 4 `edit-mid-file` (edit): a change to a function whose definition starts after line 150 of a file over 250 lines. For example: "Add a `context.Context` first parameter to `X` and update every caller."
  - `check`: `go build ./... && go vet ./... && go test ./<pkg>/...`;
  - `allowed_rewrites`: `[]`.
- 5 `control` (read): a symbol with a unique name, whose answer is in the first 100 lines of its file. Round 1 of the hand-run eval showed parity on these, so a large win here means the harness is broken.

Write each truth's exact command into `truth.source`, so a reviewer can recompute it. Name files `<repo>-<category>-<nn>.json`.

- [ ] **Step 3: Validate**

`python3 benchmarks/agent/validate_tasks.py benchmarks/agent/tasks`. Expected: `25 tasks OK`.

- [ ] **Step 4: Write `benchmarks/agent/PREREG.md`**

It must state, before any run:

1. **Questions.**
   - (E1) Does `compact`, `minimal` or `compact` with `anthropic/alwaysLoad` serve agents best, with Claude Code tool search on?
   - (E2) Does the targeted Read hint (hook-Aplus) or the narrowed Read (hook-B) beat deny with outline (hook-A)?
2. **Arms.** E1: `control`, `gl-compact`, `gl-minimal`, `gl-compact-alwaysload`. E2: `hook-off`, `hook-A`, `hook-Aplus`, `hook-B`. The graphlume CLI is blocked in every arm, and blocks are reported as `contamination`.
3. **Tasks.** The 25 files in `tasks/`, at the commit that adds this file. Tasks added later go to a second, labelled round.
4. **n.** 5 repeats per task and arm, in an order shuffled with `--seed 1`.
5. **Pinned.** Model id, Claude Code version (`claude --version`), date, and the bench image digest. All are recorded in each row (`model`, `claude_code_version`) and in the report.
6. **Metrics.**
   - primary: `success`;
   - secondary: `cost_usd`, `total_tokens` (input + cache read + cache creation + output), `turns`, `residual_context_tokens`, `read_bytes`, `truncating_writes`, `blind_writes`, `interlock_fires`, `contamination`, `wall_s`.
7. **Analysis.** `benchmarks/agent/analyze.py` at this commit, paired by task, bootstrap over tasks, 10,000 resamples, seed 1. Every category is reported, including those where the treatment loses.
8. **Decision rules.**
   - A treatment is promoted to default only if all three hold: success is non-inferior (lower 95% bound ≥ −3 pp), cost is lower (upper bound < 0), and there are zero truncating writes.
   - hook-Aplus replaces hook-A if success is non-inferior and turns are lower (upper bound < 0).
   - The profile default (`config.DefaultProfile`) changes only on the E1 rule.
9. **Budget.** At $0.3-2.4 per run (CodeGraph's published range, an estimate), 25 tasks × 4 arms × 5 repeats = 500 runs per experiment, about $150-1,200. **MAINTAINER ACTION:** approve the spend, and run it in the bench container.
10. **Publication.** Raw `results.jsonl` and transcripts, the per-task table, and this file's commit sha. **MAINTAINER ACTION:** tag the commit (for example `bench-prereg-r1`) before the first run. Subagents never tag.

- [ ] **Step 5: Relabel the byte-count script**

In `benchmarks/run_agent_eval.sh`, change the first comment line to `# GraphLume vs grep: what an agent would READ to answer "who calls X?" (bytes; no model runs)`. Add this line to the header:

```
# This is not an agent eval: it runs no model and measures no turns, success or
# truncating writes. The paired agent eval is benchmarks/agent/run.sh.
```

- [ ] **Step 6: Commit**

```bash
python3 benchmarks/agent/validate_tasks.py benchmarks/agent/tasks
git add benchmarks/agent/tasks benchmarks/agent/validate_tasks.py benchmarks/agent/PREREG.md benchmarks/run_agent_eval.sh
git commit -m "bench: pre-registered agent-eval task set (25 tasks, 5 controls) and its decision rules"
```

---

## Task 15: `internal/calibration`: cluster bootstrap, tier rule with hysteresis, generated table

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/registry/accuracy.go:1-60` (how the current adjudication counts call sites, and its tier names);
  - `docs/rfc-review/research/agent-ux-accuracy.md` §3 (calibration);
  - `internal/store/migrations/0001_schema.sql:177-205` (`edges.confidence` CHECK: exact, high, medium, low).
- Do not touch: `internal/registry`, `internal/pipeline`, `scripts/` (Tasks 16-18).
- Done when: `go vet ./internal/calibration/ && go test -race ./internal/calibration/` passes with 8 tests.

**Depends on:** nothing. The package is pure: it imports only the standard library.

The rule, which `docs/accuracy.md` §Method (Task 20) publishes:
- the unit resampled is the **repository** (edges of one repository are not independent), 10,000 resamples, PCG seed 20261202, one-sided 95% lower bound = the 5th percentile;
- `high` needs LB ≥ 0.90, `medium` LB ≥ 0.50, otherwise `low`; a tier moves **up** only when LB clears the new floor by 0.02 and **down** only when LB falls below the current floor by 0.02 (hysteresis, so a table does not flap between releases);
- a cell with fewer than 5 repositories, fewer than 200 adjudicated edges, or adjudicated coverage under 0.30 is **held** at its current tier;
- a language with no compiler oracle in the corpus is capped at `medium` and marked **uncalibrated**; its tier is never borrowed from another language;
- the Wilson bound (z = 1.6449) is printed beside the cluster bound as a cross-check only.

**Files:**
- Create: `internal/calibration/calibration.go`, `internal/calibration/bootstrap.go`, `internal/calibration/tier.go`, `internal/calibration/codegen.go`, `internal/calibration/table_gen.go`, `internal/calibration/calibration_test.go`

- [ ] **Step 1: Write the failing tests** (`internal/calibration/calibration_test.go`)

```go
package calibration

import (
	"go/parser"
	"go/token"
	"math"
	"strings"
	"testing"
)

func repos(counts ...[2]int) []RepoCount {
	var out []RepoCount
	for i, c := range counts {
		out = append(out, RepoCount{Repo: string(rune('a' + i)), Correct: c[0], Wrong: c[1]})
	}
	return out
}

func TestClusterLBIsDeterministicAndOrderFree(t *testing.T) {
	rs := repos([2]int{90, 10}, [2]int{50, 50}, [2]int{99, 1}, [2]int{70, 30}, [2]int{80, 20})
	a := ClusterLB(rs, 2000, 7)
	rev := append([]RepoCount(nil), rs...)
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if b := ClusterLB(rev, 2000, 7); a != b {
		t.Fatalf("order changed the bound: %v vs %v", a, b)
	}
	pooled := 389.0 / 500.0
	if a >= pooled || a < 0.5 {
		t.Fatalf("LB %v not below the pooled %v, or implausibly low", a, pooled)
	}
}

func TestClusterLBOfAPerfectCellIsOne(t *testing.T) {
	if lb := ClusterLB(repos([2]int{10, 0}, [2]int{300, 0}), 500, 1); lb != 1 {
		t.Fatalf("lb = %v", lb)
	}
	if lb := ClusterLB(nil, 500, 1); lb != 0 {
		t.Fatalf("empty lb = %v", lb)
	}
}

// One bad repository among good ones pulls the clustered bound well below the
// naive Wilson bound, which treats its 300 wrong edges as independent.
func TestClusteringIsMoreHonestThanWilson(t *testing.T) {
	rs := repos([2]int{1000, 10}, [2]int{1000, 10}, [2]int{1000, 10}, [2]int{1000, 10}, [2]int{100, 300})
	c := Aggregate(Cell{Repos: rs}, DefaultPolicy())
	if c.LB >= c.WilsonLB {
		t.Fatalf("cluster LB %v not below Wilson %v", c.LB, c.WilsonLB)
	}
}

func TestWilson(t *testing.T) {
	if w := Wilson(200, 200); math.Abs(w-0.9867) > 1e-3 {
		t.Fatalf("Wilson(200,200) = %v", w)
	}
	if Wilson(0, 0) != 0 {
		t.Fatal("Wilson(0,0)")
	}
}

func TestDecideTier(t *testing.T) {
	p := DefaultPolicy()
	ok := Row{Repos: 6, N: 500, Coverage: 0.6}
	with := func(lb float64) Row { r := ok; r.LB = lb; return r }
	for name, c := range map[string]struct {
		r          Row
		oracle     bool
		cur        string
		tier, stat string
	}{
		"no oracle caps high":     {with(0.99), false, TierHigh, TierMedium, Uncalibrated},
		"no oracle keeps low":     {with(0.99), false, TierLow, TierLow, Uncalibrated},
		"too few repos":           {Row{Repos: 4, N: 500, Coverage: 0.6, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"too few edges":           {Row{Repos: 6, N: 199, Coverage: 0.6, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"low coverage":            {Row{Repos: 6, N: 500, Coverage: 0.29, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"promote clears margin":   {with(0.93), true, TierMedium, TierHigh, Calibrated},
		"promote inside margin":   {with(0.91), true, TierMedium, TierMedium, Calibrated},
		"keep inside margin":      {with(0.89), true, TierHigh, TierHigh, Calibrated},
		"demote one tier":         {with(0.87), true, TierHigh, TierMedium, Calibrated},
		"demote two tiers":        {with(0.40), true, TierHigh, TierLow, Calibrated},
		"low to medium":           {with(0.55), true, TierLow, TierMedium, Calibrated},
		"low stays inside margin": {with(0.51), true, TierLow, TierLow, Calibrated},
	} {
		tier, st := DecideTier(c.r, c.oracle, c.cur, p)
		if tier != c.tier || st != c.stat {
			t.Errorf("%s: %s/%s, want %s/%s", name, tier, st, c.tier, c.stat)
		}
	}
}

func TestBuildAndGenerateAreReproducible(t *testing.T) {
	cells := []Cell{
		{Language: "go", Reason: "import + receiver type", Observed: TierMedium, Oracle: true,
			Repos: repos([2]int{100, 1}, [2]int{100, 2}, [2]int{100, 0}, [2]int{100, 1}, [2]int{100, 3})},
		{Language: "elixir", Reason: "name match", Observed: TierHigh, Oracle: false, Repos: repos([2]int{0, 0})},
	}
	a, err := Generate(Build(cells, nil, DefaultPolicy()), "c0ffee", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Generate(Build([]Cell{cells[1], cells[0]}, nil, DefaultPolicy()), "c0ffee", "2026-12-02")
	if string(a) != string(b) {
		t.Fatal("the generated table depends on input order")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "table_gen.go", a, 0); err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, a)
	}
	for _, want := range []string{`Language: "elixir", Reason: "name match", Tier: "medium", Status: "uncalibrated"`,
		`Language: "go", Reason: "import + receiver type", Tier: "high", Status: "calibrated"`} {
		if !strings.Contains(string(a), want) {
			t.Errorf("generated table lacks %s:\n%s", want, a)
		}
	}
}

func TestDiffAndChangelog(t *testing.T) {
	old := []Row{{Language: "go", Reason: "r1", Tier: TierMedium}, {Language: "go", Reason: "gone", Tier: TierLow}}
	nw := []Row{{Language: "go", Reason: "r1", Tier: TierHigh, LB: 0.93, N: 500}, {Language: "py", Reason: "new", Tier: TierLow}}
	ch := Diff(old, nw)
	if len(ch) != 3 {
		t.Fatalf("%+v", ch)
	}
	s := RenderChangelog(ch, "abc")
	for _, want := range []string{"`go` `r1`: medium → high (lower bound 0.930, n=500)", "`go` `gone`: low → (resolver default)", "`py` `new`: (resolver default) → low"} {
		if !strings.Contains(s, want) {
			t.Errorf("changelog lacks %q:\n%s", want, s)
		}
	}
	if Diff(nw, nw) != nil || RenderChangelog(nil, "x") != "" {
		t.Fatal("no change must render nothing")
	}
}

func TestEmptyTableHasNoOverrides(t *testing.T) {
	if CorpusHash != "" || len(Table()) != 0 || len(Overrides()) != 0 {
		t.Fatal("the committed table must start empty until the first corpus run")
	}
}
```

- [ ] **Step 2: Run them, expect FAIL**

```bash
go test ./internal/calibration/
```
Expected: `no non-test Go files` / `undefined: RepoCount` (the package does not exist yet). FAIL.

- [ ] **Step 3: Types and the table accessors** (`internal/calibration/calibration.go`)

```go
// Package calibration is the per-release table that sets the confidence tier
// of each (language, resolution rule) the resolver emits, measured offline
// against compiler truth by scripts/bench/calibrate.
//
// It is never computed at run time: the same code gets the same tiers on every
// machine. The table changes only with a release, and every change is listed
// in CHANGELOG (RenderChangelog).
package calibration

// Tiers, as the store's CHECK constraint spells them. A heuristic edge is
// never exact.
const (
	TierHigh   = "high"
	TierMedium = "medium"
	TierLow    = "low"
)

// Status of a row.
const (
	// Calibrated: enough evidence; the tier follows the lower bound.
	Calibrated = "calibrated"
	// Held: not enough evidence (repositories, edges or coverage); the tier
	// stays what it was.
	Held = "held"
	// Uncalibrated: the language has no compiler oracle in the corpus; the
	// tier is capped at medium and never borrowed from another language.
	Uncalibrated = "uncalibrated"
)

// Row is one (language, reason) cell of the shipped table.
type Row struct {
	Language  string
	Reason    string // edges.detail, the typed ResolutionReason (W3 C5)
	Tier      string
	Status    string
	N         int     // adjudicated edges (correct + wrong)
	Repos     int     // repositories with at least one adjudicated edge
	Coverage  float64 // adjudicated / every heuristic edge of the cell
	Precision float64 // pooled correct / adjudicated
	LB        float64 // cluster-bootstrap one-sided 95% lower bound
	WilsonLB  float64 // naive Wilson bound, a cross-check that ignores clustering
}

// RepoCount is one repository's evidence for a cell.
type RepoCount struct {
	Repo          string
	Correct       int
	Wrong         int
	Unadjudicable int
}

// Cell is the evidence for one (language, reason).
type Cell struct {
	Language string
	Reason   string
	Observed string // the tier the resolver emitted for most of the cell's edges
	Oracle   bool   // the language has a compiler oracle in the corpus
	Repos    []RepoCount
}

// Override is what the resolver applies: one cell's tier.
type Override struct{ Language, Reason, Tier string }

// Table is the compiled-in table, a copy.
func Table() []Row { return append([]Row(nil), table...) }

// Overrides are the rows that set a tier: calibrated and uncalibrated (capped)
// rows. A held row keeps the resolver's own tier, so it is not an override.
func Overrides() []Override {
	var out []Override
	for _, r := range table {
		if r.Status == Calibrated || r.Status == Uncalibrated {
			out = append(out, Override{Language: r.Language, Reason: r.Reason, Tier: r.Tier})
		}
	}
	return out
}
```

- [ ] **Step 4: The bounds** (`internal/calibration/bootstrap.go`)

```go
package calibration

import (
	"math"
	"math/rand/v2"
	"sort"
)

// zOneSided95 is the standard normal quantile for a one-sided 95% bound.
const zOneSided95 = 1.6448536269514722

// ClusterLB is the one-sided 95% lower bound of pooled precision, from b
// resamples of the repositories with replacement. Edges of one repository are
// not independent (one name produced 144 wrong edges on one project), so the
// repository is the unit resampled. Deterministic for a seed: repositories are
// sorted by name first, so input order does not matter.
func ClusterLB(repos []RepoCount, b int, seed uint64) float64 {
	rs := make([]RepoCount, 0, len(repos))
	for _, r := range repos {
		if r.Correct+r.Wrong > 0 {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 || b <= 0 {
		return 0
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Repo < rs[j].Repo })
	rng := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
	ps := make([]float64, b)
	for i := range ps {
		var c, n int
		for range rs {
			k := rs[rng.IntN(len(rs))]
			c += k.Correct
			n += k.Correct + k.Wrong
		}
		ps[i] = float64(c) / float64(n)
	}
	sort.Float64s(ps)
	return ps[int(0.05*float64(b))]
}

// Wilson is the one-sided 95% Wilson score lower bound for correct of n.
func Wilson(correct, n int) float64 {
	if n <= 0 {
		return 0
	}
	p, z, fn := float64(correct)/float64(n), zOneSided95, float64(n)
	num := p + z*z/(2*fn) - z*math.Sqrt(p*(1-p)/fn+z*z/(4*fn*fn))
	return num / (1 + z*z/fn)
}
```

- [ ] **Step 5: The tier rule** (`internal/calibration/tier.go`)

```go
package calibration

import "sort"

// Policy is the tier rule. It is part of the published method: change it only
// with a release note.
type Policy struct {
	HighFloor   float64 // LB at or above: high
	MediumFloor float64 // LB at or above: medium; below: low
	Margin      float64 // hysteresis: a tier moves only when LB clears a floor by this much
	MinRepos    int
	MinN        int
	MinCoverage float64
	Resamples   int
	Seed        uint64
}

// DefaultPolicy is the published rule (docs/accuracy.md §Method).
func DefaultPolicy() Policy {
	return Policy{HighFloor: 0.90, MediumFloor: 0.50, Margin: 0.02, MinRepos: 5, MinN: 200, MinCoverage: 0.30,
		Resamples: 10000, Seed: 20261202}
}

func rank(t string) int {
	switch t {
	case TierHigh:
		return 0
	case TierMedium:
		return 1
	}
	return 2
}

func (p Policy) floor(t string) float64 {
	switch t {
	case TierHigh:
		return p.HighFloor
	case TierMedium:
		return p.MediumFloor
	}
	return 0
}

// Aggregate is a cell's evidence as a row, without a tier.
func Aggregate(c Cell, p Policy) Row {
	r := Row{Language: c.Language, Reason: c.Reason}
	var correct, all int
	for _, rc := range c.Repos {
		n := rc.Correct + rc.Wrong
		correct += rc.Correct
		r.N += n
		all += n + rc.Unadjudicable
		if n > 0 {
			r.Repos++
		}
	}
	if all > 0 {
		r.Coverage = float64(r.N) / float64(all)
	}
	if r.N > 0 {
		r.Precision = float64(correct) / float64(r.N)
	}
	r.LB = ClusterLB(c.Repos, p.Resamples, p.Seed)
	r.WilsonLB = Wilson(correct, r.N)
	return r
}

// DecideTier is the tier of a row given the tier it has now (the previous
// table's, or the resolver's own when the cell is new).
func DecideTier(r Row, oracle bool, current string, p Policy) (tier, status string) {
	if current == "" || current == "exact" {
		current = TierLow
	}
	if !oracle {
		if rank(current) < rank(TierMedium) {
			return TierMedium, Uncalibrated
		}
		return current, Uncalibrated
	}
	if r.Repos < p.MinRepos || r.N < p.MinN || r.Coverage < p.MinCoverage {
		return current, Held
	}
	// Up: the strongest tier whose floor the bound clears by the margin.
	for _, t := range []string{TierHigh, TierMedium} {
		if rank(t) < rank(current) && r.LB >= p.floor(t)+p.Margin {
			return t, Calibrated
		}
	}
	// Down: only when the bound falls below the current floor by the margin,
	// and then to the strongest tier whose floor it still reaches.
	if r.LB < p.floor(current)-p.Margin {
		for _, t := range []string{TierHigh, TierMedium, TierLow} {
			if r.LB >= p.floor(t) {
				return t, Calibrated
			}
		}
	}
	return current, Calibrated
}

// Build is the table for cells, given the previous table. Rows are sorted by
// (language, reason), so the output depends only on the evidence.
func Build(cells []Cell, prev []Row, p Policy) []Row {
	before := map[[2]string]string{}
	for _, r := range prev {
		before[[2]string{r.Language, r.Reason}] = r.Tier
	}
	out := make([]Row, 0, len(cells))
	for _, c := range cells {
		r := Aggregate(c, p)
		cur, ok := before[[2]string{c.Language, c.Reason}]
		if !ok {
			cur = c.Observed
		}
		r.Tier, r.Status = DecideTier(r, c.Oracle, cur, p)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}
```

- [ ] **Step 6: Code generation, diff and CHANGELOG entry** (`internal/calibration/codegen.go`)

```go
package calibration

import (
	"bytes"
	"fmt"
	"go/format"
	"sort"
	"strings"
)

// Change is one cell whose tier differs between two tables.
type Change struct {
	Language, Reason, From, To string
	LB                         float64
	N                          int
}

// Diff lists the cells whose tier differs from old to new, including cells
// that appear or disappear (From or To is then "").
func Diff(old, new []Row) []Change {
	o := map[[2]string]Row{}
	for _, r := range old {
		o[[2]string{r.Language, r.Reason}] = r
	}
	var out []Change
	seen := map[[2]string]bool{}
	for _, r := range new {
		k := [2]string{r.Language, r.Reason}
		seen[k] = true
		if p, ok := o[k]; !ok || p.Tier != r.Tier {
			out = append(out, Change{Language: r.Language, Reason: r.Reason, From: p.Tier, To: r.Tier, LB: r.LB, N: r.N})
		}
	}
	for k, r := range o {
		if !seen[k] {
			out = append(out, Change{Language: r.Language, Reason: r.Reason, From: r.Tier})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

// RenderChangelog is the CHANGELOG entry for a table change.
func RenderChangelog(changes []Change, corpusHash string) string {
	if len(changes) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- Resolution tiers recalibrated against compiler truth (corpus %s):\n", corpusHash)
	for _, c := range changes {
		from, to := c.From, c.To
		if from == "" {
			from = "(resolver default)"
		}
		if to == "" {
			to = "(resolver default)"
		}
		fmt.Fprintf(&b, "  - `%s` `%s`: %s → %s (lower bound %.3f, n=%d)\n", c.Language, c.Reason, from, to, c.LB, c.N)
	}
	return b.String()
}

// Generate is the source of table_gen.go.
func Generate(rows []Row, corpusHash, generated string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by scripts/bench/calibrate; DO NOT EDIT.\n\npackage calibration\n\n")
	b.WriteString("// CorpusHash names the corpus the table was measured on; empty means it was never generated.\n")
	fmt.Fprintf(&b, "const CorpusHash = %q\n\n", corpusHash)
	b.WriteString("// Generated is the date of the run that produced the table.\n")
	fmt.Fprintf(&b, "const Generated = %q\n\n", generated)
	b.WriteString("var table = []Row{\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "\t{Language: %q, Reason: %q, Tier: %q, Status: %q, N: %d, Repos: %d, Coverage: %.4f, Precision: %.4f, LB: %.4f, WilsonLB: %.4f},\n",
			r.Language, r.Reason, r.Tier, r.Status, r.N, r.Repos, r.Coverage, r.Precision, r.LB, r.WilsonLB)
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}
```

- [ ] **Step 7: The committed, empty table** (`internal/calibration/table_gen.go`)

It stays empty until the maintainer's first corpus run (Task 17). An empty table means no override, so nothing changes for users even with the key on.

```go
// Code generated by scripts/bench/calibrate; DO NOT EDIT.

package calibration

// CorpusHash names the corpus the table was measured on; empty means it was never generated.
const CorpusHash = ""

// Generated is the date of the run that produced the table.
const Generated = ""

var table = []Row{}
```

- [ ] **Step 8: Run, expect PASS**

```bash
go test ./internal/calibration/ -v 2>&1 | grep -E '^(--- |ok|FAIL)'
```
Expected: 8 lines `--- PASS` (`TestClusterLBIsDeterministicAndOrderFree`, `TestClusterLBOfAPerfectCellIsOne`, `TestClusteringIsMoreHonestThanWilson`, `TestWilson`, `TestDecideTier`, `TestBuildAndGenerateAreReproducible`, `TestDiffAndChangelog`, `TestEmptyTableHasNoOverrides`), then `ok`.

- [ ] **Step 9: Vet and race**

```bash
go vet ./... && go test -race ./internal/calibration/...
```

- [ ] **Step 10: Commit**

```bash
git add internal/calibration
git commit -m "calibration: tier rule with clustered lower bounds and hysteresis, and an empty generated table"
```

---

## Task 16: Read the resolver's claims, and adjudicate them against compiler truth

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/registry/accuracy.go:308-345` (`TruthCallSite`, `TruthCallSites`: the compiler's single callee per call site);
  - `internal/registry/accuracy_test.go:20-160` (`seedAdjudication`: 13 heuristic `CALLS` edges, 11 in `pkg/a.go`, 2 in `web/app.ts`, plus 13 compiler `REFERENCES` edges when `withCompiler`);
  - `internal/store/migrations/0001_schema.sql:177-205` (`detail`, `prior_confidence`, `prior_source`);
  - `internal/calibration/calibration.go` (Task 15: `Cell`, `RepoCount`).
- Do not touch: `internal/calibration` (Task 15), `internal/pipeline` (Task 18).
- Done when: `go test -race ./internal/registry/ -run HeuristicCallEdges` and `go test -race ./scripts/bench/calibrate/` pass.

**Depends on:** Task 15. The `Reason` of a cell is `edges.detail`; until W3 C5 makes it a typed resolution reason it may be empty, and every edge of a language then falls in one cell `(language, "")`. That is still a valid (coarser) calibration.

**Files:**
- Create: `internal/registry/heuristic_edges.go`, `internal/registry/heuristic_edges_test.go`, `scripts/bench/calibrate/adjudicate.go`, `scripts/bench/calibrate/adjudicate_test.go`

- [ ] **Step 1: Failing registry tests** (`internal/registry/heuristic_edges_test.go`)

```go
package registry

import (
	"context"
	"testing"
)

func TestHeuristicCallEdgesAreTheResolversClaims(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	got, err := reg.HeuristicCallEdges(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 11 heuristic CALLS edges in pkg/a.go and 2 in web/app.ts; the compiler's
	// REFERENCES edges are not the resolver's and do not appear.
	if len(got) != 13 {
		t.Fatalf("got %d edges, want 13: %+v", len(got), got)
	}
	first := got[0]
	if first.File != "pkg/a.go" || first.Line != 101 || first.Language != "go" || first.Kind != "CALLS" ||
		first.Confidence != "high" || first.DstName != "callee" || first.DstFQN != "pkg.B" || first.DstFile != "pkg/a.go" {
		t.Fatalf("first edge = %+v", first)
	}
	if last := got[12]; last.File != "web/app.ts" || last.Language != "typescript" {
		t.Fatalf("last edge = %+v", last)
	}
}

func TestHeuristicCallEdgesKeepTheTierBeforeAnUpgrade(t *testing.T) {
	reg := seedAdjudication(t, false)
	ctx := context.Background()
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges SET confidence='exact', source='compiler',
		prior_confidence='low', prior_source='source_code' WHERE evidence_line=109`); err != nil {
		t.Fatal(err)
	}
	got, _ := reg.HeuristicCallEdges(ctx, 1)
	for _, e := range got {
		if e.Line == 109 && e.Confidence != "low" {
			t.Fatalf("upgraded edge reported as %q, want the resolver's low", e.Confidence)
		}
	}
	if len(got) != 13 {
		t.Fatalf("upgraded edge dropped: %d", len(got))
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

```bash
go test ./internal/registry/ -run HeuristicCallEdges
```
Expected: `reg.HeuristicCallEdges undefined`. FAIL.

- [ ] **Step 3: Implement** (`internal/registry/heuristic_edges.go`)

```go
package registry

import (
	"context"
	"fmt"
)

// HeuristicEdge is one call edge as the resolver claimed it: the tier and
// source before any compiler upgrade, and the rule (edges.detail) that chose
// it. It is the unit scripts/bench/calibrate adjudicates.
type HeuristicEdge struct {
	File       string // evidence file, repository-relative
	Line       int
	Language   string
	Kind       string // CALLS or INSTANTIATES
	Reason     string // edges.detail; "" when the resolver recorded none
	Confidence string // the resolver's tier
	DstName    string
	DstFQN     string
	DstFile    string
}

// HeuristicCallEdges returns every CALLS and INSTANTIATES edge the resolver
// produced in a run, including one a compiler later upgraded in place (its
// prior_* columns keep the resolver's claim).
func (r *Registry) HeuristicCallEdges(ctx context.Context, runID int64) ([]HeuristicEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.evidence_file, e.evidence_line, COALESCE(f.language, ''), e.kind,
		       COALESCE(e.detail, ''),
		       CASE WHEN e.prior_source = 'source_code' THEN e.prior_confidence ELSE e.confidence END,
		       d.name, COALESCE(d.fqn, ''), COALESCE(df.path, '')
		  FROM edges e
		  JOIN symbols d ON d.id = e.dst_id
		  LEFT JOIN files df ON df.id = d.file_id
		  LEFT JOIN files f ON f.index_run_id = e.index_run_id AND f.path = e.evidence_file
		 WHERE e.index_run_id = ?
		   AND e.kind IN ('CALLS', 'INSTANTIATES')
		   AND (e.source = 'source_code' OR e.prior_source = 'source_code')
		 ORDER BY e.evidence_file, e.evidence_line, d.fqn`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []HeuristicEdge
	for rows.Next() {
		var h HeuristicEdge
		if err := rows.Scan(&h.File, &h.Line, &h.Language, &h.Kind, &h.Reason, &h.Confidence,
			&h.DstName, &h.DstFQN, &h.DstFile); err != nil {
			return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: heuristic call edges for run %d: %w", runID, err)
	}
	return out, nil
}
```

- [ ] **Step 4: Run, expect PASS**

```bash
go test ./internal/registry/ -run HeuristicCallEdges -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: `--- PASS: TestHeuristicCallEdgesAreTheResolversClaims`, `--- PASS: TestHeuristicCallEdgesKeepTheTierBeforeAnUpgrade`, `ok`.

- [ ] **Step 5: Failing adjudication tests** (`scripts/bench/calibrate/adjudicate_test.go`)

`scripts/bench/calibrate` is a `package main` in the main module, like `scripts/bench/impactaccuracy`, so it may import `internal/...`.

```go
package main

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func call(line int, fqn string) registry.HeuristicEdge {
	return registry.HeuristicEdge{File: "a.go", Line: line, Language: "go", Kind: "CALLS", Reason: "name match",
		Confidence: "high", DstName: "callee", DstFQN: fqn, DstFile: "a.go"}
}

func TestAdjudicate(t *testing.T) {
	truth := []registry.TruthCallSite{
		{CallerFile: "a.go", CallerLine: 1, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 2, CalleeName: "callee", CalleeFQN: "pkg.B", CalleeFile: "a.go"},
		{CallerFile: "a.go", CallerLine: 3, CalleeName: "other", CalleeFQN: "pkg.O", CalleeFile: "a.go"},
		{CallerFile: "A.java", CallerLine: 9, CalleeName: "<init>", CalleeFQN: "com.x.Foo.<init>", CalleeFile: "Foo.java"},
		{CallerFile: "A.java", CallerLine: 10, CalleeName: "<init>", CalleeFQN: "com.x.Bar.<init>", CalleeFile: "Foo.java"},
	}
	edges := []registry.HeuristicEdge{
		call(1, "pkg.B"), // same definition
		call(2, "pkg.C"), // same name, other definition
		call(3, "pkg.B"), // the compiler saw another name here
		call(4, "pkg.B"), // the compiler saw nothing here
		{File: "A.java", Line: 9, Kind: "INSTANTIATES", DstName: "Foo", DstFQN: "com.x.Foo", DstFile: "Foo.java"},
		{File: "A.java", Line: 10, Kind: "INSTANTIATES", DstName: "Foo", DstFQN: "com.x.Foo", DstFile: "Foo.java"},
	}
	want := []Verdict{Correct, Wrong, Unadjudicable, Unadjudicable, Correct, Wrong}
	got := Adjudicate(edges, truth)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("edge %d (%s:%d): %v, want %v", i, edges[i].File, edges[i].Line, got[i], want[i])
		}
	}
}

func TestCellsGroupByRepositoryAndObservedTier(t *testing.T) {
	low := call(5, "pkg.B")
	low.Confidence = "low"
	ev := []RepoEvidence{
		{Repo: "r2", Edges: []registry.HeuristicEdge{call(1, "pkg.B"), call(2, "pkg.C")}, Verdicts: []Verdict{Correct, Wrong}},
		{Repo: "r1", Edges: []registry.HeuristicEdge{call(1, "pkg.B"), low}, Verdicts: []Verdict{Correct, Unadjudicable}},
	}
	cells := Cells(ev, map[string]bool{"go": true})
	if len(cells) != 1 {
		t.Fatalf("%+v", cells)
	}
	c := cells[0]
	if c.Language != "go" || c.Reason != "name match" || !c.Oracle || c.Observed != calibration.TierHigh {
		t.Fatalf("cell = %+v", c)
	}
	if len(c.Repos) != 2 || c.Repos[0] != (calibration.RepoCount{Repo: "r1", Correct: 1, Unadjudicable: 1}) ||
		c.Repos[1] != (calibration.RepoCount{Repo: "r2", Correct: 1, Wrong: 1}) {
		t.Fatalf("repos = %+v", c.Repos)
	}
}
```

- [ ] **Step 6: Run, expect FAIL**

```bash
go test ./scripts/bench/calibrate/
```
Expected: `undefined: Adjudicate` (and `Verdict`, `RepoEvidence`, `Cells`). FAIL. (`go vet` also reports the missing `main` until Task 17; add a temporary `func main() {}` in `scripts/bench/calibrate/main.go` so the package builds, and Task 17 replaces the file.)

- [ ] **Step 7: Implement** (`scripts/bench/calibrate/adjudicate.go`)

```go
package main

import (
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// Verdict of one heuristic edge against compiler truth.
type Verdict int

const (
	Unadjudicable Verdict = iota // no compiler fact for this name at this line
	Correct
	Wrong
)

type siteKey struct {
	file string
	line int
}

// Adjudicate scores each heuristic edge against the compiler's single callee
// at the same call site.
//
//   - A CALLS edge is adjudicable when the compiler resolved a call of the same
//     name on that line; it is correct when the definition is the same (FQN and
//     file).
//   - An INSTANTIATES edge points at a class; the compiler points at its
//     constructor, whose name differs (<init>, __init__, constructor). It is
//     adjudicable when the compiler resolved any call on that line to a member
//     of a class in the edge's file, and correct when that member's FQN is the
//     edge's FQN plus "." and the member name.
//   - Anything else is unadjudicable, and counts against coverage, not
//     precision.
func Adjudicate(edges []registry.HeuristicEdge, truth []registry.TruthCallSite) []Verdict {
	bySite := map[siteKey][]registry.TruthCallSite{}
	for _, t := range truth {
		k := siteKey{t.CallerFile, t.CallerLine}
		bySite[k] = append(bySite[k], t)
	}
	out := make([]Verdict, len(edges))
	for i, e := range edges {
		sites := bySite[siteKey{e.File, e.Line}]
		switch e.Kind {
		case "INSTANTIATES":
			for _, t := range sites {
				if t.CalleeFile != e.DstFile {
					continue
				}
				if t.CalleeFQN == e.DstFQN+"."+t.CalleeName {
					out[i] = Correct
					break
				}
				out[i] = Wrong
			}
		default:
			for _, t := range sites {
				if t.CalleeName != e.DstName {
					continue
				}
				if t.CalleeFQN == e.DstFQN && t.CalleeFile == e.DstFile {
					out[i] = Correct
				} else {
					out[i] = Wrong
				}
				break
			}
		}
	}
	return out
}

// RepoEvidence is one repository's adjudicated edges.
type RepoEvidence struct {
	Repo     string
	Edges    []registry.HeuristicEdge
	Verdicts []Verdict
}

// Cells groups the evidence of every repository into (language, reason)
// cells. oracle names the languages the corpus has a compiler oracle for; the
// observed tier of a cell is the tier the resolver gave most of its edges
// (ties go to the weaker tier, so a tie never promotes).
func Cells(evidence []RepoEvidence, oracle map[string]bool) []calibration.Cell {
	type key struct{ lang, reason string }
	counts := map[key]map[string]*calibration.RepoCount{}
	tiers := map[key]map[string]int{}
	for _, ev := range evidence {
		for i, e := range ev.Edges {
			k := key{e.Language, e.Reason}
			if counts[k] == nil {
				counts[k] = map[string]*calibration.RepoCount{}
				tiers[k] = map[string]int{}
			}
			rc := counts[k][ev.Repo]
			if rc == nil {
				rc = &calibration.RepoCount{Repo: ev.Repo}
				counts[k][ev.Repo] = rc
			}
			switch ev.Verdicts[i] {
			case Correct:
				rc.Correct++
			case Wrong:
				rc.Wrong++
			default:
				rc.Unadjudicable++
			}
			tiers[k][e.Confidence]++
		}
	}
	var out []calibration.Cell
	for k, repos := range counts {
		c := calibration.Cell{Language: k.lang, Reason: k.reason, Oracle: oracle[k.lang]}
		best := -1
		for _, t := range []string{calibration.TierLow, calibration.TierMedium, calibration.TierHigh} {
			if n := tiers[k][t]; n > best {
				best, c.Observed = n, t
			}
		}
		for _, rc := range repos {
			c.Repos = append(c.Repos, *rc)
		}
		sort.Slice(c.Repos, func(i, j int) bool { return c.Repos[i].Repo < c.Repos[j].Repo })
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}
```

Create `scripts/bench/calibrate/main.go` with exactly:

```go
package main

func main() {}
```

- [ ] **Step 8: Run, expect PASS**

```bash
go test ./scripts/bench/calibrate/ -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: `--- PASS: TestAdjudicate`, `--- PASS: TestCellsGroupByRepositoryAndObservedTier`, `ok`.

- [ ] **Step 9: Vet and race**

```bash
go vet ./... && go test -race ./internal/registry/... ./scripts/bench/calibrate/...
```

- [ ] **Step 10: Commit**

```bash
git add internal/registry/heuristic_edges.go internal/registry/heuristic_edges_test.go scripts/bench/calibrate
git commit -m "bench: adjudicate each resolver call edge against the compiler's callee at the same site"
```

---

## Task 17: `calibrate` command, pinned public corpus and the corpus run script

**Agent brief**
- Model: sonnet
- Read first:
  - `scripts/bench/calibrate/adjudicate.go` (Task 16);
  - `internal/calibration/codegen.go` (Task 15: `Generate`, `Diff`, `RenderChangelog`);
  - `internal/registry/read.go:15-20` (`CurrentRun`: the only way to find the committed run);
  - `internal/store/sqlite.go:20-60` (`store.Options{Path, ReadOnly}`);
  - `scripts/bench/incremental.sh:1-40,95-115` (house style for bench scripts; `init -q`, `index`, `resolve`).
- Do not touch: `internal/`; `internal/calibration/table_gen.go` is rewritten only by the maintainer's run, never by this task.
- Done when: `go test -race ./scripts/bench/calibrate/` passes (4 tests) and `bash -n scripts/bench/calibrate/run.sh` exits 0.

**Depends on:** Task 15, Task 16.

**Files:**
- Modify: `scripts/bench/calibrate/main.go` (replace the stub)
- Create: `scripts/bench/calibrate/main_test.go`, `scripts/bench/calibrate/corpus.json`, `scripts/bench/calibrate/run.sh`

The corpus: 20 public repositories, 5 for each language with a compiler oracle (Go, TypeScript, Python, Java), each pinned to the commit `git ls-remote <url> HEAD` returned on 2026-12-02. The repositories are disjoint from the agent-eval task set (Task 14) except `cobra`, `gin`, `chi` and `bbolt`; calibration and the agent eval measure different things, so the overlap does not leak a tuning signal into either. Every other language in an indexed repository gets `uncalibrated` cells, capped at `medium`.

- [ ] **Step 1: Failing tests** (`scripts/bench/calibrate/main_test.go`)

```go
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestTableFromEvidence(t *testing.T) {
	dir := t.TempDir()
	ev := filepath.Join(dir, "ev")
	corpus := filepath.Join(dir, "corpus.json")
	if err := os.WriteFile(corpus, []byte(`{"oracle":["go"],"repos":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Six repositories, 60 go edges each, 59 right: a cell that clears the
	// high floor. One ruby repository, which has no oracle.
	for i := 0; i < 6; i++ {
		var e RepoEvidence
		e.Repo = fmt.Sprintf("go%d", i)
		for j := 0; j < 60; j++ {
			e.Edges = append(e.Edges, registry.HeuristicEdge{Language: "go", Reason: "import + receiver type", Confidence: "medium"})
			v := Correct
			if j == 0 {
				v = Wrong
			}
			e.Verdicts = append(e.Verdicts, v)
		}
		if err := writeJSON(filepath.Join(ev, e.Repo+".json"), e); err != nil {
			t.Fatal(err)
		}
	}
	rb := RepoEvidence{Repo: "rb", Edges: []registry.HeuristicEdge{{Language: "ruby", Reason: "name match", Confidence: "high"}}, Verdicts: []Verdict{Unadjudicable}}
	if err := writeJSON(filepath.Join(ev, "rb.json"), rb); err != nil {
		t.Fatal(err)
	}
	out, cl := filepath.Join(dir, "table_gen.go"), filepath.Join(dir, "CHANGELOG.fragment")
	var stdout bytes.Buffer
	if err := run([]string{"table", "-evidence", ev, "-corpus", corpus, "-out", out, "-changelog", cl, "-date", "2026-12-02"}, &stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "2 cells (1 calibrated, 0 held, 1 uncalibrated), 2 tier changes") {
		t.Fatalf("summary: %s", stdout.String())
	}
	src, _ := os.ReadFile(out)
	for _, want := range []string{`Language: "go", Reason: "import + receiver type", Tier: "high", Status: "calibrated", N: 360, Repos: 6`,
		`Language: "ruby", Reason: "name match", Tier: "medium", Status: "uncalibrated"`, `const Generated = "2026-12-02"`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("table lacks %s:\n%s", want, src)
		}
	}
	entry, _ := os.ReadFile(cl)
	if !strings.Contains(string(entry), "`go` `import + receiver type`: (resolver default) → high") {
		t.Errorf("changelog:\n%s", entry)
	}
}

func TestCorpusHashIsStable(t *testing.T) {
	if h := CorpusHash([]byte("x")); h != "2d711642b726" {
		t.Fatalf("hash = %s", h)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

```bash
go test ./scripts/bench/calibrate/ -run 'TestTableFromEvidence|TestCorpusHashIsStable'
```
Expected: `undefined: writeJSON`, `undefined: run`, `undefined: CorpusHash`. FAIL.

- [ ] **Step 3: Implement** (replace `scripts/bench/calibrate/main.go`)

```go
// Command calibrate measures each resolution rule's precision against
// compiler truth and writes the release's tier table.
//
//	calibrate adjudicate -repo NAME -heuristic H.db -truth C.db -out evidence/NAME.json
//	calibrate table -evidence DIR -corpus corpus.json -out internal/calibration/table_gen.go -changelog FILE -date YYYY-MM-DD
//
// H.db is the clone resolved with --accuracy fast --no-scip (the resolver's
// claims, no compiler upgrade). C.db is a second clone of the same commit
// resolved with --accuracy exact (the compiler's facts). run.sh produces both.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Corpus is corpus.json.
type Corpus struct {
	// Oracle lists the languages a compiler indexer adjudicates; every other
	// language's cells are capped at medium and marked uncalibrated.
	Oracle []string     `json:"oracle"`
	Repos  []CorpusRepo `json:"repos"`
}

// CorpusRepo is one public repository pinned to a commit.
type CorpusRepo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	SHA      string `json:"sha"`
	Language string `json:"language"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "calibrate:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: calibrate adjudicate|table [flags]")
	}
	switch args[0] {
	case "adjudicate":
		return adjudicateCmd(args[1:], stdout)
	case "table":
		return tableCmd(args[1:], stdout)
	}
	return fmt.Errorf("unknown subcommand %q", args[0])
}

func adjudicateCmd(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("adjudicate", flag.ContinueOnError)
	repo := fs.String("repo", "", "repository name, as in corpus.json")
	hPath := fs.String("heuristic", "", "index.db of the clone resolved with --accuracy fast --no-scip")
	cPath := fs.String("truth", "", "index.db of the clone resolved with --accuracy exact")
	out := fs.String("out", "", "evidence file to write")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *repo == "" || *hPath == "" || *cPath == "" || *out == "" {
		return errors.New("adjudicate needs -repo, -heuristic, -truth and -out")
	}
	ctx := context.Background()
	edges, err := withRun(ctx, *hPath, func(reg *registry.Registry, id int64) (any, error) { return reg.HeuristicCallEdges(ctx, id) })
	if err != nil {
		return err
	}
	truth, err := withRun(ctx, *cPath, func(reg *registry.Registry, id int64) (any, error) { return reg.TruthCallSites(ctx, id) })
	if err != nil {
		return err
	}
	ev := RepoEvidence{Repo: *repo, Edges: edges.([]registry.HeuristicEdge)}
	ev.Verdicts = Adjudicate(ev.Edges, truth.([]registry.TruthCallSite))
	var c, w int
	for _, v := range ev.Verdicts {
		switch v {
		case Correct:
			c++
		case Wrong:
			w++
		}
	}
	fmt.Fprintf(stdout, "%s: %d heuristic edges, %d correct, %d wrong, %d unadjudicable\n", *repo, len(ev.Edges), c, w, len(ev.Edges)-c-w)
	return writeJSON(*out, ev)
}

func withRun(ctx context.Context, path string, f func(*registry.Registry, int64) (any, error)) (any, error) {
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	r, err := reg.CurrentRun(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s has no committed run: %w", path, err)
	}
	return f(reg, r.ID)
}

func tableCmd(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("table", flag.ContinueOnError)
	dir := fs.String("evidence", "", "directory of evidence files from adjudicate")
	corpusPath := fs.String("corpus", "", "corpus.json")
	out := fs.String("out", "", "table_gen.go to write")
	changelog := fs.String("changelog", "", "file to write the CHANGELOG entry to")
	date := fs.String("date", "", "date of the run, YYYY-MM-DD")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *corpusPath == "" || *out == "" || *changelog == "" || *date == "" {
		return errors.New("table needs -evidence, -corpus, -out, -changelog and -date")
	}
	raw, err := os.ReadFile(*corpusPath)
	if err != nil {
		return err
	}
	var corpus Corpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		return fmt.Errorf("%s: %w", *corpusPath, err)
	}
	oracle := map[string]bool{}
	for _, l := range corpus.Oracle {
		oracle[l] = true
	}
	files, err := filepath.Glob(filepath.Join(*dir, "*.json"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	var evidence []RepoEvidence
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var ev RepoEvidence
		if err := json.Unmarshal(b, &ev); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if len(ev.Edges) != len(ev.Verdicts) {
			return fmt.Errorf("%s: %d edges but %d verdicts", f, len(ev.Edges), len(ev.Verdicts))
		}
		evidence = append(evidence, ev)
	}
	if len(evidence) == 0 {
		return fmt.Errorf("no evidence in %s", *dir)
	}
	hash := CorpusHash(raw)
	rows := calibration.Build(Cells(evidence, oracle), calibration.Table(), calibration.DefaultPolicy())
	src, err := calibration.Generate(rows, hash, *date)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, src, 0o644); err != nil {
		return err
	}
	entry := calibration.RenderChangelog(calibration.Diff(calibration.Table(), rows), hash)
	if err := os.WriteFile(*changelog, []byte(entry), 0o644); err != nil {
		return err
	}
	byStatus := map[string]int{}
	for _, r := range rows {
		byStatus[r.Status]++
	}
	fmt.Fprintf(stdout, "corpus %s: %d cells (%d calibrated, %d held, %d uncalibrated), %d tier changes\n",
		hash, len(rows), byStatus[calibration.Calibrated], byStatus[calibration.Held], byStatus[calibration.Uncalibrated],
		strings.Count(entry, "\n  - "))
	return nil
}

// CorpusHash is the first 12 hex digits of the corpus file's SHA-256: the
// table names the exact corpus it was measured on.
func CorpusHash(corpus []byte) string {
	s := sha256.Sum256(corpus)
	return hex.EncodeToString(s[:])[:12]
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
```

- [ ] **Step 4: Run, expect PASS**

```bash
go test ./scripts/bench/calibrate/ -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: four `--- PASS` lines (`TestAdjudicate`, `TestCellsGroupByRepositoryAndObservedTier`, `TestTableFromEvidence`, `TestCorpusHashIsStable`), then `ok`.

- [ ] **Step 5: The corpus** (`scripts/bench/calibrate/corpus.json`)

```json
{
 "oracle": ["go", "typescript", "python", "java"],
 "repos": [
  {"name": "cobra", "url": "https://github.com/spf13/cobra.git", "sha": "adbc8813901bba65827259daa8e22ff94ec1f30e", "language": "go"},
  {"name": "gin", "url": "https://github.com/gin-gonic/gin.git", "sha": "eb4d4b52e5a0cf794e915ac2a62f0b0e3c631fa8", "language": "go"},
  {"name": "chi", "url": "https://github.com/go-chi/chi.git", "sha": "c64ed7d6635f33a8b2feaff7dcfa55677023ac7d", "language": "go"},
  {"name": "bbolt", "url": "https://github.com/etcd-io/bbolt.git", "sha": "74c0f46a3014dbb9f73af1f66bbb3bf2f206d968", "language": "go"},
  {"name": "logrus", "url": "https://github.com/sirupsen/logrus.git", "sha": "954b418844d9dd2b6321f3fa09f8aad97e3015de", "language": "go"},
  {"name": "ky", "url": "https://github.com/sindresorhus/ky.git", "sha": "3541888878c4d303a8bc2ad61815f4e048f55a5d", "language": "typescript"},
  {"name": "zustand", "url": "https://github.com/pmndrs/zustand.git", "sha": "5d66d53be80363b94491868b41325ea058fd16bb", "language": "typescript"},
  {"name": "zod", "url": "https://github.com/colinhacks/zod.git", "sha": "9758cb66f47e82328f80ca59974dad0707f9ed48", "language": "typescript"},
  {"name": "hono", "url": "https://github.com/honojs/hono.git", "sha": "717dc17cb80bff270ddc557614fe3c3e1b916a1f", "language": "typescript"},
  {"name": "immer", "url": "https://github.com/immerjs/immer.git", "sha": "b80ac34777bbab332d0aa3ded8dc81dc246c1eb9", "language": "typescript"},
  {"name": "requests", "url": "https://github.com/psf/requests.git", "sha": "3c7baaa05ab4aa49cc819ce3a819d260de19c157", "language": "python"},
  {"name": "click", "url": "https://github.com/pallets/click.git", "sha": "08b803cf32ceb2ae6a772c62d5da42757a897d44", "language": "python"},
  {"name": "flask", "url": "https://github.com/pallets/flask.git", "sha": "49943b5a94413a530761350f04e896f76e8d620e", "language": "python"},
  {"name": "httpx", "url": "https://github.com/encode/httpx.git", "sha": "e347fb5e93b91f7cf63a575f595f33db8d90fe20", "language": "python"},
  {"name": "typer", "url": "https://github.com/fastapi/typer.git", "sha": "ee53314c1a832640a440b857f74d3f886ca521d5", "language": "python"},
  {"name": "spring-petclinic", "url": "https://github.com/spring-projects/spring-petclinic.git", "sha": "89f56936c2e0449de24d7656a6072c04277314de", "language": "java"},
  {"name": "gson", "url": "https://github.com/google/gson.git", "sha": "ed271aa1fd9948f24e0b68f0db2cf9ed7fa52400", "language": "java"},
  {"name": "javapoet", "url": "https://github.com/square/javapoet.git", "sha": "b9017a9503b76e11b4ad4c1a9f050e2d29112cb0", "language": "java"},
  {"name": "junit4", "url": "https://github.com/junit-team/junit4.git", "sha": "890f3c972647de378f25e7271d8fbbd9d3456b79", "language": "java"},
  {"name": "commons-lang", "url": "https://github.com/apache/commons-lang.git", "sha": "0478176af2bb9a278bba5705aef16156d4dafd22", "language": "java"}
 ]
}
```

- [ ] **Step 6: The run script** (`scripts/bench/calibrate/run.sh`, `chmod +x`)

```bash
#!/usr/bin/env bash
#
# run.sh — calibrate resolution tiers against compiler truth.
#
# Usage:
#   scripts/bench/calibrate/run.sh <graphlume-binary> <work-dir>
#
# For every repository in corpus.json it makes two clones of the pinned commit
# under <work-dir>: h/<name>, resolved with --accuracy fast --no-scip (the
# resolver's claims, never upgraded by a compiler), and c/<name>, resolved with
# --accuracy exact (the compiler's facts). It adjudicates one against the other
# into <work-dir>/evidence, then writes internal/calibration/table_gen.go and
# <work-dir>/CHANGELOG.fragment.
#
# HOME and GRAPHLUME_CONFIG_HOME point into <work-dir>, so nothing is written
# to your own ~/.graphlume or user config. Needs network (clones, indexers).
# A repository whose exact resolve fails is skipped and named; its language
# then has fewer repositories, and its cells may be held.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '3,18p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi

bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
mkdir -p "$2"
work=$(cd -- "$2" && pwd)
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/../../.." && pwd)
corpus=$here/corpus.json

export HOME=$work/home GRAPHLUME_CONFIG_HOME=$work/config
mkdir -p "$HOME" "$GRAPHLUME_CONFIG_HOME" "$work/evidence" "$work/h" "$work/c"
cat >"$GRAPHLUME_CONFIG_HOME/config.yml" <<'YAML'
accuracy:
  indexers:
    provision: auto
YAML

echo "binary: $("$bin" version)"
skipped=()
while IFS=$'\t' read -r name url sha; do
  for side in h c; do
    dir=$work/$side/$name
    if [ ! -d "$dir/.git" ]; then
      git clone --quiet "$url" "$dir"
    fi
    git -C "$dir" checkout --quiet --detach "$sha"
  done
  (cd "$work/h/$name" && "$bin" init -q >/dev/null && "$bin" index --accuracy fast >/dev/null &&
    "$bin" resolve --accuracy fast --no-scip >/dev/null)
  if ! (cd "$work/c/$name" && "$bin" init -q >/dev/null && "$bin" index >/dev/null &&
    "$bin" resolve --accuracy exact >/dev/null); then
    echo "skip $name: the exact resolve failed" >&2
    skipped+=("$name")
    continue
  fi
  (cd "$root" && go run ./scripts/bench/calibrate adjudicate -repo "$name" \
    -heuristic "$work/h/$name/.graphlume/index.db" -truth "$work/c/$name/.graphlume/index.db" \
    -out "$work/evidence/$name.json")
done < <(python3 -c 'import json,sys
for r in json.load(open(sys.argv[1]))["repos"]:
    print(r["name"], r["url"], r["sha"], sep="\t")' "$corpus")

(cd "$root" && go run ./scripts/bench/calibrate table -evidence "$work/evidence" -corpus "$corpus" \
  -out internal/calibration/table_gen.go -changelog "$work/CHANGELOG.fragment" -date "$(date -u +%F)")
echo "skipped: ${skipped[*]:-none}"
echo "changelog entry: $work/CHANGELOG.fragment"
```

```bash
chmod +x scripts/bench/calibrate/run.sh
bash -n scripts/bench/calibrate/run.sh && echo ok
scripts/bench/calibrate/run.sh 2>&1 | head -3
```
Expected: `ok`, then the usage text starting `run.sh — calibrate resolution tiers against compiler truth.` and exit 2. Do **not** run it with arguments: it clones 40 repositories and downloads indexers.

- [ ] **Step 7: Vet and race**

```bash
go vet ./... && go test -race ./scripts/bench/calibrate/...
```

- [ ] **Step 8: Commit**

```bash
git add scripts/bench/calibrate
git commit -m "bench: calibrate command and a pinned 20-repository public corpus for tier calibration"
```

- [ ] **MAINTAINER ACTION (not for the subagent): the first corpus run.**

```bash
go build -o /tmp/graphlume-cal ./cmd/graphlume
scripts/bench/calibrate/run.sh /tmp/graphlume-cal /tmp/graphlume-calibration
git diff --stat internal/calibration/table_gen.go
cat /tmp/graphlume-calibration/CHANGELOG.fragment
```
Expected last line of the `table` step: `corpus <12 hex>: N cells (a calibrated, b held, c uncalibrated), k tier changes`. Paste the fragment under the v1.1.0 heading of `CHANGELOG.md`, and commit both: `git commit -m "calibration: first measured tier table (corpus <hash>)"`. (`cmd/graphlume` is the main package.)

---

## Task 18: Apply the calibrated tiers after every resolve, behind `accuracy.calibrated_tiers`

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/resolve.go:100-125` and `:360-377` (`Resolve`; its last statement is `return stats, nil` after `OnEventsMerged`);
  - `internal/pipeline/reresolve.go:420-435` (the incremental path calls `Resolve` too, so one hook covers full, incremental and watch);
  - `internal/pipeline/filecaller_test.go:1-90` (how a pipeline test builds a run);
  - `internal/config/config.go:318-367` (`UserConfig.Accuracy`), `:590-616` (`Config` accuracy fields), `:1018-1032` (the user-config merge);
  - `internal/cli/root.go:368-398` (where `g.cfg` is set for every project command).
- Do not touch: `internal/calibration` (Task 15), `scripts/bench/calibrate` (Tasks 16-17).
- Done when: `go vet ./... && go test -race ./internal/registry/ ./internal/pipeline/ ./internal/config/ ./internal/cli/ -run 'ApplyCalibration|CalibratedTier|Calibrated'` passes, and the full `go test -race ./internal/pipeline/ ./internal/registry/` stays green.

**Depends on:** Task 15. **Also:** W3 C5 (typed `edges.detail`) for a fine-grained table, and the W0 equivalence suite for the carve-out in Step 13.

The key is **user config only**, like every other `accuracy.*` execution setting: a repository must not be able to change the tiers its own index reports. Off by default for one release (Gate 2).

**Files:**
- Create: `internal/registry/calibration_apply.go`, `internal/registry/calibration_apply_test.go`, `internal/pipeline/calibration.go`, `internal/pipeline/calibration_test.go`, `internal/config/calibrated_tiers_test.go`, `internal/cli/calibration.go`, `internal/cli/calibration_test.go`
- Modify: `internal/pipeline/resolve.go` (one call before the final return), `internal/config/config.go` (one field, one field, one merge), `internal/cli/root.go` (one import, one line), `docs/user-manual.md` (the `accuracy.*` key list), `CHANGELOG.md`

- [ ] **Step 1: Failing registry test** (`internal/registry/calibration_apply_test.go`)

```go
package registry

import (
	"context"
	"testing"
)

func TestApplyCalibrationTouchesOnlyTheCellsResolverEdges(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges SET detail='name match' WHERE source='source_code' AND evidence_line IN (101,102,10)`); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges SET prior_confidence='high', prior_source='source_code' WHERE source='source_code' AND evidence_line=102`); err != nil {
		t.Fatal(err)
	}
	n, err := reg.ApplyCalibration(ctx, 1, []TierOverride{{Language: "go", Reason: "name match", Tier: "medium"}})
	if err != nil {
		t.Fatal(err)
	}
	// 101 changes; 102 was upgraded (prior_source set) and keeps its tier;
	// web/app.ts:10 is typescript, another cell; compiler edges are untouched.
	if n != 1 {
		t.Fatalf("changed %d edges, want 1", n)
	}
	var tier string
	_ = reg.db.QueryRowContext(ctx, `SELECT confidence FROM edges WHERE source='source_code' AND evidence_line=101`).Scan(&tier)
	if tier != "medium" {
		t.Fatalf("101 = %q", tier)
	}
	var exact int
	_ = reg.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges WHERE source='compiler' AND confidence='exact'`).Scan(&exact)
	if exact != 13 {
		t.Fatalf("compiler edges changed: %d exact", exact)
	}
	if _, err := reg.ApplyCalibration(ctx, 1, []TierOverride{{Language: "go", Reason: "x", Tier: "exact"}}); err == nil {
		t.Fatal("an exact override must be refused")
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

```bash
go test ./internal/registry/ -run ApplyCalibration
```
Expected: `undefined: TierOverride`. FAIL.

- [ ] **Step 3: Implement** (`internal/registry/calibration_apply.go`)

```go
package registry

import (
	"context"
	"fmt"
)

// TierOverride sets the tier of the resolver's edges for one language and
// rule. It mirrors calibration.Override; the registry does not import the
// table so the table can be built from registry reads.
type TierOverride struct{ Language, Reason, Tier string }

// ApplyCalibration rewrites the tier of the resolver's own CALLS and
// INSTANTIATES edges in a run to the calibrated tier of their (language,
// rule). Compiler edges, and resolver edges a compiler already upgraded
// (prior_source <> ”), are left alone: calibration describes the heuristic,
// and a compiler fact outranks it. Returns the number of edges changed.
func (r *Registry) ApplyCalibration(ctx context.Context, runID int64, overrides []TierOverride) (int64, error) {
	var changed int64
	for _, o := range overrides {
		if o.Tier != "high" && o.Tier != "medium" && o.Tier != "low" {
			return changed, fmt.Errorf("registry: calibration tier %q for %s/%s: a heuristic edge is high, medium or low", o.Tier, o.Language, o.Reason)
		}
		res, err := r.db.ExecContext(ctx, `
			UPDATE edges SET confidence = ?
			 WHERE index_run_id = ?
			   AND source = 'source_code' AND prior_source = ''
			   AND kind IN ('CALLS', 'INSTANTIATES')
			   AND COALESCE(detail, '') = ?
			   AND confidence <> ?
			   AND evidence_file IN (SELECT path FROM files WHERE index_run_id = ? AND language = ?)`,
			o.Tier, runID, o.Reason, o.Tier, runID, o.Language)
		if err != nil {
			return changed, fmt.Errorf("registry: apply calibration %s/%s: %w", o.Language, o.Reason, err)
		}
		n, _ := res.RowsAffected()
		changed += n
	}
	return changed, nil
}
```

Run `go test ./internal/registry/ -run ApplyCalibration`. Expected: `ok`.

- [ ] **Step 4: Failing pipeline test** (`internal/pipeline/calibration_test.go`)

```go
package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestResolveAppliesTheCalibratedTier: with a table set, Resolve ends with the
// cell's tier on the resolver's edge; with none, the resolver's own tier stays.
func TestResolveAppliesTheCalibratedTier(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cal")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	util, _ := w.AddFile(ctx, &model.File{Path: "util.ts", Language: "typescript", ContentHash: "h1", ParseStatus: "ok"})
	app, _ := w.AddFile(ctx, &model.File{Path: "app.ts", Language: "typescript", ContentHash: "h2", ParseStatus: "ok"})
	for _, s := range []struct {
		file       int64
		path, name string
		start, end int
	}{{util, "util.ts", "target", 1, 5}, {app, "app.ts", "helper", 10, 20}} {
		if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: s.file, Kind: model.KindFunction, Name: s.name,
			FQN: s.path + ":" + s.name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: s.start}, End: model.Position{Line: s.end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.AddReference(ctx, app, registry.Reference{Name: "target", Kind: "reference.call", Line: 12, ArgCount: model.ArityUnknown}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetCalibration(nil) })

	edge := func() (tier, detail string) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT confidence, COALESCE(detail,'') FROM edges
			WHERE index_run_id = ? AND evidence_line = 12 AND source = 'source_code'`, run.ID).Scan(&tier, &detail); err != nil {
			t.Fatal(err)
		}
		return tier, detail
	}

	SetCalibration(nil)
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	own, detail := edge()
	want := "low"
	if own == "low" {
		want = "medium"
	}

	SetCalibration([]registry.TierOverride{{Language: "typescript", Reason: detail, Tier: want}})
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := edge(); got != want {
		t.Fatalf("calibrated tier = %q, want %q (resolver said %q, rule %q)", got, want, own, detail)
	}

	SetCalibration([]registry.TierOverride{{Language: "go", Reason: detail, Tier: "high"}})
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := edge(); got != want {
		t.Fatalf("another language's row changed the edge to %q", got)
	}
}
```

- [ ] **Step 5: Run, expect FAIL**

```bash
go test ./internal/pipeline/ -run TestResolveAppliesTheCalibratedTier
```
Expected: `undefined: SetCalibration`. FAIL.

- [ ] **Step 6: Implement** (`internal/pipeline/calibration.go`)

```go
package pipeline

import (
	"context"
	"fmt"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

var (
	calibrationMu sync.RWMutex
	calibration   []registry.TierOverride
)

// SetCalibration sets the per-(language, rule) tiers every later Resolve
// applies to the resolver's own edges. nil turns it off, which is the default
// (accuracy.calibrated_tiers: false). The CLI sets it once per process, from
// configuration, before any resolve: a full index, an incremental refresh and
// a watch-mode refresh all end in Resolve, so they all agree.
func SetCalibration(overrides []registry.TierOverride) {
	calibrationMu.Lock()
	defer calibrationMu.Unlock()
	calibration = append([]registry.TierOverride(nil), overrides...)
}

func currentCalibration() []registry.TierOverride {
	calibrationMu.RLock()
	defer calibrationMu.RUnlock()
	return calibration
}

// applyCalibration is the last step of Resolve.
func applyCalibration(ctx context.Context, reg *registry.Registry, runID int64) error {
	o := currentCalibration()
	if len(o) == 0 {
		return nil
	}
	if _, err := reg.ApplyCalibration(ctx, runID, o); err != nil {
		return fmt.Errorf("apply calibrated tiers: %w", err)
	}
	return nil
}
```

In `internal/pipeline/resolve.go`, at the end of `Resolve`, replace

```go
	if opts.OnEventsMerged != nil {
		opts.OnEventsMerged(merged)
	}
	return stats, nil
}
```

with

```go
	if opts.OnEventsMerged != nil {
		opts.OnEventsMerged(merged)
	}
	if err := applyCalibration(ctx, reg, runID); err != nil {
		return stats, err
	}
	return stats, nil
}
```

(Exactly one occurrence in the file; check with `grep -c "opts.OnEventsMerged(merged)" internal/pipeline/resolve.go` → `1`.)

- [ ] **Step 7: Run, expect PASS**

```bash
go test ./internal/pipeline/ -run 'TestResolveAppliesTheCalibratedTier|TestResolveAttributesCodeOutsideDefinitionsToTheFile' -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: two `--- PASS` lines and `ok`.

- [ ] **Step 8: Failing config tests** (`internal/config/calibrated_tiers_test.go`)

```go
package config

import (
	"path/filepath"
	"testing"
)

func TestCalibratedTiersIsOffUnlessTheUserTurnsItOn(t *testing.T) {
	if Defaults().CalibratedTiers {
		t.Fatal("calibrated tiers must default to off for one release")
	}
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	writeFile(t, filepath.Join(cfgHome, "config.yml"), "accuracy:\n  calibrated_tiers: true\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CalibratedTiers {
		t.Fatal("accuracy.calibrated_tiers: true in user config did not turn it on")
	}
}

func TestARepositoryCannotTurnOnCalibratedTiers(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "accuracy:\n  calibrated_tiers: true\n")
	cfg, err := Load(repo)
	if err == nil && cfg.CalibratedTiers {
		t.Fatal("a repository turned on calibrated tiers")
	}
}
```

Run `go test ./internal/config/ -run CalibratedTiers`. Expected: `Defaults().CalibratedTiers undefined`. FAIL.

- [ ] **Step 9: The key** (`internal/config/config.go`)

In `UserConfig.Accuracy`, after the `Indexers` struct field (the one tagged `yaml:"indexers"`) and before the line that closes `Accuracy` (tagged `yaml:"accuracy"`), add:

```go
		// CalibratedTiers applies the release's calibration table
		// (internal/calibration) to the resolver's edges. Off by default for
		// one release: turning it on changes the tier of some edges, and so
		// what callers/impact report at a min_confidence.
		CalibratedTiers bool `yaml:"calibrated_tiers"`
```

In `Config`, directly after `Enrichment EnrichmentMode` (its comment is `// Enrichment is accuracy.enrichment.`), add:

```go

	// CalibratedTiers is accuracy.calibrated_tiers. User config only.
	CalibratedTiers bool
```

In the user-config merge, directly before `if uc.Accuracy.Indexers.MountLocalArtifacts {`, add:

```go
	if uc.Accuracy.CalibratedTiers {
		cfg.CalibratedTiers = true
	}
```

Run `go test ./internal/config/`. Expected: `ok` (both new tests pass; the repository test passes because the repo config either rejects `accuracy` or never merges it).

- [ ] **Step 10: Failing cli test** (`internal/cli/calibration_test.go`)

```go
package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestCalibratedTiersFollowTheKey(t *testing.T) {
	cfg := config.Defaults()
	if got := calibratedTiers(cfg); got != nil {
		t.Fatalf("off: %v", got)
	}
	cfg.CalibratedTiers = true
	if got := calibratedTiers(cfg); len(got) != len(calibration.Overrides()) {
		t.Fatalf("on: %d overrides, the table has %d", len(got), len(calibration.Overrides()))
	}
}
```

Run `go test ./internal/cli/ -run TestCalibratedTiersFollowTheKey`. Expected: `undefined: calibratedTiers`. FAIL.

- [ ] **Step 11: Wire it** (`internal/cli/calibration.go`, `internal/cli/root.go`)

```go
package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// calibratedTiers is the table every resolve in this process applies:
// nothing unless accuracy.calibrated_tiers is on.
func calibratedTiers(cfg config.Config) []registry.TierOverride {
	if !cfg.CalibratedTiers {
		return nil
	}
	var out []registry.TierOverride
	for _, o := range calibration.Overrides() {
		out = append(out, registry.TierOverride(o))
	}
	return out
}
```

`registry.TierOverride(o)` is a struct conversion: `calibration.Override` and `registry.TierOverride` have identical fields, which is why the registry does not import the calibration package.

In `internal/cli/root.go`, add `"github.com/satyendrakumarsingh/graphlume/internal/pipeline"` to the import block (after `.../internal/phasetrace`), and replace

```go
	g.cfg = cfg
	return clampRepoBuildFlag(cmd, cfg.Restrictions)
```

with

```go
	g.cfg = cfg
	pipeline.SetCalibration(calibratedTiers(cfg))
	return clampRepoBuildFlag(cmd, cfg.Restrictions)
```

`serve` and `watch` resolve in the same process after this pre-run, so they apply the same table.

- [ ] **Step 12: Run, expect PASS**

```bash
go build ./... && go test ./internal/cli/ -run TestCalibratedTiersFollowTheKey -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: `--- PASS: TestCalibratedTiersFollowTheKey`, `ok`.

- [ ] **Step 13: Equivalence-gate carve-out (W0)**

W0's full-vs-incremental equivalence suite must stay green with the key on, because both paths end in `Resolve`. The carve-out is for the **table**, not the paths: a release that changes `table_gen.go` changes tiers on a re-index, so a comparison of an index built before the release with one built after would differ by exactly `calibration.Diff(old, new)`. In the W0 suite's comparison helper, if it compares two indexes built by **different binaries**, exclude from the diff every `CALLS`/`INSTANTIATES` edge whose `(language, COALESCE(detail,''))` is in `calibration.Diff(previousTable, calibration.Table())`, and only its `confidence` column. If the W0 suite only compares indexes built by one binary (full vs incremental), there is nothing to carve out: write that in a one-line comment next to its comparison and change nothing. (W0's code did not exist when this plan was written; see the report.)

- [ ] **Step 14: Docs and CHANGELOG**

In `docs/user-manual.md`, two places (`grep -n mount_local_artifacts docs/user-manual.md`, about lines 2009 and 2028):

1. In the example YAML, directly under `accuracy:` at the same indent as `mode:` (or `enrichment:`), add `  calibrated_tiers: false # bool. Apply this release's measured tier per language and rule`.
2. In the key table, after the `accuracy.indexers.mount_local_artifacts` row, add:

```markdown
| `accuracy.calibrated_tiers` | `false` | Gives each resolver edge the tier its rule measured against compiler truth in this release's calibration ([method](accuracy.md#method)) instead of the rule's built-in tier. Compiler-proved edges never change. Turning it on can move edges between `high`, `medium` and `low`, so `--min-confidence` answers can change. User config only |
```

In `CHANGELOG.md`, under `## [1.1.0]` (line 8), in its first list of changes:

```markdown
- `accuracy.calibrated_tiers` (off by default): resolver tiers measured per language and rule against compiler truth on a pinned public corpus.
```

- [ ] **Step 15: Vet and race**

```bash
go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/... ./internal/config/... && go test -race ./internal/cli/ -run 'Calibrated|Serve|Resolve'
```

- [ ] **Step 16: Commit**

```bash
git add internal/registry/calibration_apply.go internal/registry/calibration_apply_test.go internal/pipeline/calibration.go internal/pipeline/calibration_test.go internal/pipeline/resolve.go internal/config/config.go internal/config/calibrated_tiers_test.go internal/cli/calibration.go internal/cli/calibration_test.go internal/cli/root.go docs CHANGELOG.md
git commit -m "resolve: accuracy.calibrated_tiers applies the release's measured tier per language and rule"
```

---

## Task 19: Docs lint: every accuracy figure states its judge and n; token claims link their measurement

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/docs_sync_test.go:1-40` (how cli tests read repository docs through `../..`);
  - `BENCHMARKS.md:18-50` (round-2 hand-check figures);
  - `docs/accuracy.md:21-31` (§Result, compiler-judged figures and their `judged` column);
  - `docs/FAQ.md:30-75,185-195`.
- Do not touch: `docs/accuracy.md` and `docs/BENCHMARKING.md` (Task 20); any Go file other than the new test.
- Done when: `go test ./internal/cli/ -run 'TestPrecisionClaimLint|TestDocsPrecisionClaimsAreTagged'` passes.

**Depends on:** the W1 task that removes unsupported doc claims (run this after it, so you tag what survives instead of tagging text W1 deletes). Task 20 depends on this task.

The tag format, which Task 20 writes into `docs/accuracy.md` §Method: `(judge: <compiler|scip|human|heuristic|llm>, n=<denominator>)`, in the same paragraph, list item or table as the figure, or in the block right after it. For a table, put the tag **inside the cell** of each figure. A line placed directly under a table with no blank line becomes a table row in GitHub's renderer.

**Files:**
- Create: `internal/cli/docs_precision_claims_test.go`
- Modify: `README.md`, `BENCHMARKS.md`, `docs/getting-started/quickstart.md`, `docs/concepts/architecture.md`, `docs/WHY_NOT_VECTOR_RAG.md`, `docs/DESIGN_AND_ARCHITECTURE.md`, `docs/FAQ.md` (tags and rewording only)

- [ ] **Step 1: Write the test** (`internal/cli/docs_precision_claims_test.go`)

```go
package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// precisionClaimDocs are the pages a reader takes figures from. A figure in
// any of them states how it was judged and on how many items, so a number
// measured by a heuristic judge, or on twelve items, cannot pass as a
// precision claim (docs/accuracy.md §Method).
var precisionClaimDocs = []string{
	"README.md",
	"BENCHMARKS.md",
	"docs/getting-started/quickstart.md",
	"docs/concepts/architecture.md",
	"docs/WHY_NOT_VECTOR_RAG.md",
	"docs/DESIGN_AND_ARCHITECTURE.md",
	"docs/FAQ.md",
}

var (
	percentRe   = regexp.MustCompile(`\b\d{1,3}(?:\.\d+)?\s?%`)
	accuracyRe  = regexp.MustCompile(`(?i)\b(precision|recall|accura(?:te|cy)|correct)\b|\b(exact|high|medium|low)\b[^.\n]{0,40}\b(tier|confidence)\b|\b(tier|confidence)\b[^.\n]{0,40}\b(exact|high|medium|low)\b`)
	tokenWordRe = regexp.MustCompile(`(?i)\btokens?\b`)
	savingRe    = regexp.MustCompile(`(?i)\b(fewer|saves?|saved|saving|savings|less|reduc\w*|cuts?)\b`)
	quantityRe  = regexp.MustCompile(`\d(?:[\d,.]*)\s?(?:%|x\b|×)`)
	htmlTagRe   = regexp.MustCompile(`<[^>]*>`)
	judgeTagRe  = regexp.MustCompile(`judge:\s*(compiler|scip|human|heuristic|llm)`)
	nTagRe      = regexp.MustCompile(`\bn\s?=\s?\d`)
	linkRe      = regexp.MustCompile(`\]\([^)]+\)`)
	subMsRe     = regexp.MustCompile(`(?i)sub-?\s?millisecond`)
	microbenchR = regexp.MustCompile(`(?i)micro-?benchmark`)
)

// claimBlocks splits markdown into blocks separated by blank lines; a fenced
// code block is one block and is never a claim.
func claimBlocks(text string) (blocks []string, starts []int, fenced []bool) {
	lines := strings.Split(text, "\n")
	var cur []string
	start, inFence := 0, false
	flush := func(i int, fence bool) {
		if len(cur) > 0 {
			blocks = append(blocks, strings.Join(cur, "\n"))
			starts = append(starts, start+1)
			fenced = append(fenced, fence)
		}
		cur, start = nil, i+1
	}
	for i, l := range lines {
		trim := strings.TrimSpace(l)
		if strings.HasPrefix(trim, "```") {
			if inFence {
				cur = append(cur, l)
				flush(i, true)
				inFence = false
				continue
			}
			flush(i, false)
			start, inFence = i, true
			cur = append(cur, l)
			continue
		}
		if inFence {
			cur = append(cur, l)
			continue
		}
		if trim == "" {
			flush(i, false)
			continue
		}
		cur = append(cur, l)
	}
	flush(len(lines), inFence)
	return blocks, starts, fenced
}

// tokenSavingClaim is a line that puts a quantity on a token saving:
// "80% fewer tokens", "saves 5x the tokens". A capability named "spend fewer
// tokens" states no figure and is not a claim.
func tokenSavingClaim(block string) bool {
	for _, l := range strings.Split(block, "\n") {
		if tokenWordRe.MatchString(l) && savingRe.MatchString(l) && quantityRe.MatchString(l) {
			return true
		}
	}
	return false
}

// precisionClaimViolations lists, for one document, every block whose figure
// lacks the tags §Method requires.
func precisionClaimViolations(name, text string) []string {
	blocks, starts, fenced := claimBlocks(text)
	var out []string
	tagged := func(i int, re *regexp.Regexp) bool {
		if re.MatchString(blocks[i]) {
			return true
		}
		return i+1 < len(blocks) && re.MatchString(blocks[i+1])
	}
	for i := range blocks {
		blocks[i] = htmlTagRe.ReplaceAllString(blocks[i], "")
	}
	for i, b := range blocks {
		if fenced[i] || strings.HasPrefix(strings.TrimSpace(b), "#") && !strings.Contains(b, "\n") {
			continue
		}
		where := fmt.Sprintf("%s:%d", name, starts[i])
		if percentRe.MatchString(b) && accuracyRe.MatchString(b) && (!tagged(i, judgeTagRe) || !tagged(i, nTagRe)) {
			out = append(out, where+": an accuracy figure without `judge:` and `n=` in its block or the next")
		}
		if tokenSavingClaim(b) && !linkRe.MatchString(b) && !tagged(i, nTagRe) {
			out = append(out, where+": a token-saving claim without a link to its measurement or an `n=`")
		}
		if subMsRe.MatchString(b) && !microbenchR.MatchString(b) {
			out = append(out, where+": \"sub-millisecond\" without saying it is a microbenchmark")
		}
	}
	return out
}

func TestPrecisionClaimLint(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		bad  int
	}{
		"untagged precision":       {"Calls resolve with 96% precision.", 1},
		"tagged same block":        {"Calls resolve with 96% precision (judge: compiler, n=1204).", 0},
		"tagged next block":        {"| high | 96% precision |\n\n<sub>judge: compiler, n=1204</sub>", 0},
		"tag two blocks away":      {"96% precision.\n\nother\n\njudge: compiler n=5", 1},
		"heuristic judge is a tag": {"Low tier: 66% correct (judge: heuristic, n=280; not a precision claim).", 0},
		"percent without accuracy": {"Indexing is 40% faster.", 0},
		"fenced code is not prose": {"```\nprecision 96%\n```", 0},
		"token claim untagged":     {"GraphLume uses 80% fewer tokens on every read.", 1},
		"token claim linked":       {"It uses [80% fewer tokens](docs/BENCHMARKING.md#token-claims).", 0},
		"token capability":         {"#### 5. Spend fewer tokens\n\n| **Spend fewer tokens** | outlines |", 0},
		"html attribute":           {"<img alt=\"callers marked high confidence\" width=\"100%\">", 0},
		"sub-ms untagged":          {"Answers are sub-millisecond.", 1},
		"sub-ms microbenchmark":    {"Lookups are sub-millisecond in a microbenchmark.", 0},
	} {
		if got := precisionClaimViolations("x.md", c.text); len(got) != c.bad {
			t.Errorf("%s: %d violations, want %d: %v", name, len(got), c.bad, got)
		}
	}
}

// TestDocsPrecisionClaimsAreTagged runs the lint on the pages readers quote.
func TestDocsPrecisionClaimsAreTagged(t *testing.T) {
	var all []string
	for _, rel := range precisionClaimDocs {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, precisionClaimViolations(rel, string(b))...)
	}
	for _, v := range all {
		t.Error(v)
	}
}
```

- [ ] **Step 2: Run, expect the unit test to PASS and the docs test to FAIL**

```bash
go test ./internal/cli/ -run 'TestPrecisionClaimLint|TestDocsPrecisionClaimsAreTagged' 2>&1 | grep -c 'docs_precision_claims_test.go'
```
On the tree as of 2026-12-02 (before W1) this printed 19 violations, every one in this list. After W1 some may be gone; fix the ones the test still prints.

| Violation (line as of 2026-12-02) | Fix |
|---|---|
| `README.md:450`, `README.md:469` (`405 of 420 (96%)`, `450 of 529 (85%)`) | Inside each cell: `**405 / 420 (96%)** (judge: human, n=420)`, `**450 / 529 (85%)** (judge: human, n=529)` |
| `BENCHMARKS.md:20` (At a glance) | Same cell tags: n=420 and n=529 (judge: human); the definitions row gets `(judge: human, n=3,106)` |
| `BENCHMARKS.md:38` (tier table) | `high` cell `(judge: human, n=420)`; `medium` cell `(judge: human, n=259)`; the `low` row is rewritten by Task 20. For now tag it `(judge: human, n=280)` |
| `BENCHMARKS.md:45` (recall table) | `(judge: human, n=529)`; `(judge: human, n=3,106)`; `(judge: human, n=4,103)`; `40 of 42 answers (judge: human, n=42)` |
| `BENCHMARKS.md:159` (`low` edges right two in three; kernel 43.8%) | after "two times in three": ` (judge: human, n=280)`; the 43.8% is a share of references bound. Rewrite as "only 43.8% of the references that name something indexed are bound (a count, not a judgment: judge: heuristic, n=<the references count the sentence states, or remove the percentage if it states none>)" |
| `docs/getting-started/quickstart.md:24`, `docs/WHY_NOT_VECTOR_RAG.md:147` ("Typical Precision" column) | `exact` cell: replace `**100.0%** …` with `By definition (the compiler is the judge)`; `high`/`medium`/`low` cells: use `docs/accuracy.md` §Result with tags, `**86.8 – 96.1%** (judge: compiler, n=24,284)`, `**5.7 – 37.5%** (judge: compiler, n=6,473)`, `**0.0 – 2.8%** (judge: compiler, n=218)`. Remove `99.5%`, which no source in the repository supports |
| `docs/getting-started/quickstart.md:589` ("an 87%+ accurate graph") | Replace with "still delivers a graph whose `high` edges measured 86.8–96.1% precise against a compiler (judge: compiler, n=24,284)" |
| `docs/getting-started/quickstart.md:581`, `docs/concepts/architecture.md:129`, `docs/DESIGN_AND_ARCHITECTURE.md:181` ("sub-millisecond") | Append "(in-process microbenchmark, not end-to-end latency; see `scripts/bench/mcp-latency`)" to the sentence that says it |
| `docs/WHY_NOT_VECTOR_RAG.md:183` (`**100% offline**` in a table that mentions confidence) | `**Fully offline**` (the percent is not an accuracy figure; reword so it is not read as one) |
| `docs/FAQ.md:34` ("You also lose recall … binds 40.9%") | "You also lose coverage." (binding rate is coverage, not recall) |
| `docs/FAQ.md:43` | after "5.7–37.5%": ` (judge: compiler, n=6,473)`; after "249 of 259 sampled edges": ` (judge: human, n=259)`; after "8 of 30 … 14 of 30 in C#": ` (judge: human, n=30 each)` |
| `docs/FAQ.md:53` | after the range it states: ` (judge: compiler, n=6,473)` |
| `docs/FAQ.md:60` ("measure at 26–48%") | take n from the "Python: the receiver's class, read from the source" section of `docs/accuracy.md` (`grep -n "receiver's class, read" docs/accuracy.md`) and write ` (judge: compiler, n=<that n>)`; if that section states no count, delete "they measure at 26–48%; see" and keep the link sentence |
| `docs/FAQ.md:71` ("65% and 94%" … "near 90%") | ` (judge: compiler, n=30,975)` after "6,473 of the 30,975 adjudicated edges" |
| `docs/FAQ.md:190` (Java) | after "82 of 82 judged edges": ` (judge: scip, n=82)` |

- [ ] **Step 3: Tag the docs, as in the table**

Change only the figures' tags and the rewordings listed. Do not change any number.

- [ ] **Step 4: Run, expect PASS**

```bash
go test ./internal/cli/ -run 'TestPrecisionClaimLint|TestDocsPrecisionClaimsAreTagged' -v 2>&1 | grep -E '^(--- |ok)'
```
Expected: `--- PASS: TestPrecisionClaimLint`, `--- PASS: TestDocsPrecisionClaimsAreTagged`, `ok`.

- [ ] **Step 5: Vet and the docs tests**

```bash
go vet ./internal/cli/ && go test -race ./internal/cli/ -run 'Docs|Precision|Gate'
```

- [ ] **Step 6: Commit**

```bash
git add internal/cli/docs_precision_claims_test.go README.md BENCHMARKS.md docs/getting-started/quickstart.md docs/concepts/architecture.md docs/WHY_NOT_VECTOR_RAG.md docs/DESIGN_AND_ARCHITECTURE.md docs/FAQ.md
git commit -m "docs: every accuracy figure names its judge and sample size, and a test keeps it so"
```

---

## Task 20: `docs/accuracy.md` §Method, the low-tier reconciliation, and the token-claims rules

**Agent brief**
- Model: sonnet
- Read first:
  - `docs/accuracy.md:1-40` and `:480-500` (§Result; the existing `## Method` heading and its bash block);
  - `BENCHMARKS.md:34-50` (tier table; `low` row at line 42) and `:112-125` (profile table);
  - `docs/BENCHMARKING.md:1-60` (its headings: `## 5. Agent benchmark` at :322, `## Pitfalls` at :887);
  - `internal/calibration/tier.go` (Task 15: `DefaultPolicy`); `benchmarks/agent/PREREG.md` (Task 14).
- Do not touch: Go code; the files Task 19 tagged, except `BENCHMARKS.md` lines named here.
- Done when: `go test ./internal/cli/ -run 'TestDocsPrecisionClaimsAreTagged|TestPrecisionClaimLint'` still passes, and `grep -c "judge:" docs/accuracy.md` is at least 6.

**Depends on:** Task 19; Task 15 (the policy numbers); Task 14 (PREREG); the W1 task that fixes `graphlume accuracy` to score pre-withdrawal claims (the §Result figures are re-measured by W1; keep whatever W1 left and tag it).

**Files:**
- Modify: `docs/accuracy.md`, `BENCHMARKS.md`, `docs/BENCHMARKING.md`

- [ ] **Step 1: Write §Method.** In `docs/accuracy.md`, directly under the existing `## Method` heading (`grep -n "^## Method" docs/accuracy.md`), insert the text below, and turn the existing bash block that follows into a subsection by putting `### Reproducing the compiler adjudication` above it.

```markdown
Every figure on this page, in BENCHMARKS.md and in the README says how it was
judged and on how many items: `(judge: <who>, n=<denominator>)`. A test
(`internal/cli/docs_precision_claims_test.go`) fails on a figure without both.

| Judge | What decided "correct" | May back a precision claim |
|---|---|---|
| `compiler` | Go's type checker, or a compiler-backed SCIP indexer, binding the same call site to one definition | yes |
| `scip` | an imported SCIP index (same as `compiler`, named when only SCIP ran) | yes |
| `human` | a person reading the source, on a random sample drawn before looking | yes, with the sample size and the projects named |
| `heuristic` | a script's rule (for example a name match, or a count of bound references) | **no**: it is a count, not a judgment |
| `llm` | a language model | **no** |

**The unit.** `n` is the denominator of the figure: adjudicated edges for
precision, call sites for recall. A figure given as a range by project says
how many projects. Edges a compiler could not adjudicate are not in `n`;
their share is the coverage, stated beside it.

**Compiler adjudication.** The resolver's claim is read before any compiler
upgrade (the edge's `prior_confidence`, or a separate run with
`--accuracy fast --no-scip`), and joined to the compiler's single callee at
the same file and line. Same name, same definition (FQN and file): correct.
Same name, another definition: wrong. No compiler fact for that name there:
not adjudicated.

**Intervals.** Precision is pooled over a cell's adjudicated edges. Its
uncertainty is a one-sided 95% lower bound from 10,000 bootstrap resamples of
**repositories** (seed 20261202), because edges of one repository are not
independent. A Wilson bound is printed beside it as a cross-check only.

**Calibrated tiers** (`accuracy.calibrated_tiers`, off by default; the table
is `internal/calibration/table_gen.go`, measured by
`scripts/bench/calibrate/run.sh` on a pinned corpus of 20 public
repositories). For each language and resolution rule:
- `high` when the lower bound is at least 0.90, `medium` at least 0.50,
  otherwise `low`;
- a tier moves up only when the bound clears the new floor by 0.02, and down
  only when it falls 0.02 below the current floor;
- a cell with fewer than 5 repositories, fewer than 200 adjudicated edges or
  under 30% coverage keeps its tier ("held");
- a language with no compiler in the corpus is capped at `medium` and marked
  "uncalibrated"; it never borrows another language's figure.
Every tier change is listed in CHANGELOG with its bound and `n`.

**The `low` tier.** A `low` figure is a precision claim only when judged by a
compiler with `n` ≥ 200 over at least 5 repositories. A hand-checked `low`
sample is reported, tagged `judge: human`, and labelled "not a precision
claim": a reader checking a plausible target accepts more than a compiler
binding one does, and the two disagree by an order of magnitude (66% by hand,
0–2.8% by compiler).

**Agent results** follow `benchmarks/agent/PREREG.md`, fixed before the first
run: paired by task, a bootstrap over tasks, every task reported.
```

- [ ] **Step 2: Tag §Result.** Directly under the §Result table (the row whose first cell is `low` and second is `**2.0 – 2.8%**`), add the line:

```markdown
judge: compiler (go/types, scip-typescript, scip-python); n = the "judged" column, in edges; unit: heuristic `CALLS` edge.
```

and after the Java sentence ("100.0% `high` on 82 of 82 judged edges"), add ` (judge: scip, n=82)`.

- [ ] **Step 3: Reconcile the `low` row** in `BENCHMARKS.md` (line 42, the row whose first cell is `low` and second `A hint that a name exists`). Replace the whole row with:

```markdown
| `low` | A hint that a name exists | **184 / 280 (66%)** by hand (judge: human, n=280); **0.0 – 2.8%** against a compiler on Go, TypeScript and Python (judge: compiler, n=218). Not a precision claim: the two judges disagree, see [§Method](docs/accuracy.md#method). Treat it as a lead, not an answer |
```

- [ ] **Step 4: Caption the profile table** in `BENCHMARKS.md`. After the profile table (its last row, `full`, 50 tools) and its blank line, insert:

```markdown
These are the schema sizes with every tool's schema loaded. A client that defers tool schemas until a tool is searched for (Claude Code's tool search) pays the full schema only for the tools it finds, so this table is the upper bound of the standing cost, not what every session pays. Measured with `graphlume tool list --profile <p>` on one build (judge: none, a byte count; n=1 build).
```

(That sentence contains no percentage, so the lint ignores it; the `judge:` tag is there for readers.)

- [ ] **Step 5: Token-claims rules** in `docs/BENCHMARKING.md`. Directly before `## Pitfalls`, insert:

```markdown
## Token claims

A sentence anywhere in the docs that puts a number on tokens saved links here
or states its `n` (the docs test enforces it). Three kinds of figure are
allowed, each with its own label:

1. **Paired agent result**: the mean paired difference in total tokens
   between an arm and control, from `benchmarks/agent/analyze.py`, with its
   95% interval from a bootstrap over tasks and `n` = tasks. Only this kind
   may be called "saves tokens in agent sessions".
2. **Net read savings**: `graphlume gain`'s figure net of the reads that
   followed an outline (the PostToolUse recorder, `hook post-tool`), labelled
   "upper bound, n=<reads>". It counts bytes not read, not tokens the model
   would have spent.
3. **Schema size**: `graphlume tool list --profile <p>`. A standing cost per
   request, not a saving, and an upper bound when the client defers schemas.

Not allowed: a saving computed from one task, a figure from a run whose arms
were chosen after the results, or a byte count presented as tokens without
saying how it was converted.
```

- [ ] **Step 6: Run the docs tests**

```bash
go test ./internal/cli/ -run 'TestDocsPrecisionClaimsAreTagged|TestPrecisionClaimLint' -v 2>&1 | grep -E '^(--- |ok)'
grep -c "judge:" docs/accuracy.md
```
Expected: two `--- PASS`, `ok`; the count is 6 or more.

- [ ] **Step 7: Commit**

```bash
git add docs/accuracy.md BENCHMARKS.md docs/BENCHMARKING.md
git commit -m "docs: accuracy method names every judge, reconciles the low tier, and sets rules for token claims"
```

---

## Task 21: `graphlume-bench`: pinned image, deterministic track, agent track, publication rules

**Agent brief**
- Model: sonnet
- Read first:
  - `scripts/bench/calibrate/run.sh` and `corpus.json` (Task 17);
  - `scripts/bench/mcp-latency/main.go` flags (Task 4: `-bin`, `-project`, `-queries`, `-n`, `-warmup`, `-cold`);
  - `benchmarks/agent/run.sh` usage header (Task 12) and `benchmarks/agent/analyze.py` usage (Task 13);
  - `scripts/bench/cold-index.sh` (why not reuse it: it needs BSD `time -l`, absent in a Linux container).
- Do not touch: `benchmarks/agent/*`, `scripts/bench/*`.
- Done when: `python3 -m unittest discover -s bench -p 'test_*.py'` passes (5 tests), and `bash -n bench/run-deterministic.sh && bash -n bench/run-agent.sh` exits 0.

**Depends on:** Task 4, Tasks 12-14, Task 17.

Pinned on 2026-12-02: base image `golang:1.26-bookworm` at digest `sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52` (Docker Hub registry, `docker-content-digest` of the index), Claude Code `@anthropic-ai/claude-code@2.1.334` (npm `latest`; ≥ 2.1.285, which `_meta["anthropic/alwaysLoad"]` needs).

**Files:**
- Create: `bench/Dockerfile`, `bench/measure.py`, `bench/anonymise.py`, `bench/test_bench.py`, `bench/run-deterministic.sh`, `bench/run-agent.sh`, `bench/README.md`, `bench/.gitignore`

- [ ] **Step 1: Failing tests** (`bench/test_bench.py`)

```python
import json
import os
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import anonymise  # noqa: E402
import measure  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))


class MeasureTest(unittest.TestCase):
    def test_row_shape_and_exit(self):
        row = measure.measure("r", "index", [sys.executable, "-c", "pass"])
        self.assertEqual(row["exit"], 0)
        self.assertEqual(sorted(row), ["exit", "max_rss_mb", "repo", "step", "wall_s"])
        self.assertGreater(row["max_rss_mb"], 0)
        self.assertEqual(measure.measure("r", "x", [sys.executable, "-c", "raise SystemExit(3)"])["exit"], 3)

    def test_cli_prints_json(self):
        out = subprocess.run([sys.executable, os.path.join(HERE, "measure.py"), "r", "s", "--", sys.executable, "-c", "pass"],
                             capture_output=True, text=True, check=True).stdout
        self.assertEqual(json.loads(out)["step"], "s")


class AnonymiseTest(unittest.TestCase):
    def test_own_arms_kept_competitors_relabelled(self):
        rows = [{"arm": "control"}, {"arm": "gl-compact"}, {"arm": "hook-B"}, {"arm": "vendorx"}]
        got = [r["arm"] for r in anonymise.anonymise(rows, {"vendorx": "tool-A"})]
        self.assertEqual(got, ["control", "gl-compact", "hook-B", "tool-A"])

    def test_unlabelled_competitor_is_an_error(self):
        with self.assertRaises(ValueError):
            anonymise.anonymise([{"arm": "vendorx"}], {})

    def test_cli_refuses_a_real_name_as_label(self):
        d = tempfile.mkdtemp()
        res, m = os.path.join(d, "r.jsonl"), os.path.join(d, "m.json")
        open(res, "w").write('{"arm": "vendorx"}\n')
        open(m, "w").write('{"vendorx": "vendorx"}')
        p = subprocess.run([sys.executable, os.path.join(HERE, "anonymise.py"), res, "--map", m], capture_output=True, text=True)
        self.assertEqual(p.returncode, 2)


if __name__ == "__main__":
    unittest.main()
```

```bash
python3 -m unittest discover -s bench -p 'test_*.py'
```
Expected: `ModuleNotFoundError: No module named 'anonymise'`. FAIL.

- [ ] **Step 2: Portable timing** (`bench/measure.py`)

```python
#!/usr/bin/env python3
"""measure.py REPO STEP -- CMD [ARGS...]: run CMD, print one JSON line.

{"repo": REPO, "step": STEP, "exit": N, "wall_s": S, "max_rss_mb": M}

Wall time is monotonic; peak memory is the child's ru_maxrss, which Linux
reports in KiB and macOS in bytes. Portable where /usr/bin/time is not: BSD
time has -l, GNU time has -v, and the container has only one of them.
"""
import json
import resource
import subprocess
import sys
import time


def measure(repo, step, cmd):
    start = time.monotonic()
    code = subprocess.call(cmd, stdout=subprocess.DEVNULL)
    wall = time.monotonic() - start
    rss = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss
    mb = rss / (1024 * 1024) if sys.platform == "darwin" else rss / 1024
    return {"repo": repo, "step": step, "exit": code, "wall_s": round(wall, 3), "max_rss_mb": round(mb, 1)}


def main(argv):
    if len(argv) < 4 or argv[2] != "--":
        sys.stderr.write(__doc__)
        return 2
    row = measure(argv[0], argv[1], argv[3:])
    print(json.dumps(row, sort_keys=True))
    return row["exit"]


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
```

- [ ] **Step 3: Anonymisation** (`bench/anonymise.py`, and `bench/.gitignore` containing the single line `arms-private.json`)

```python
#!/usr/bin/env python3
"""anonymise.py RESULTS.jsonl --map PRIVATE.json > PUBLIC.jsonl

Replaces every arm that is not GraphLume's own (control, gl-*, hook-*) with
the label PRIVATE.json gives it ({"<real arm>": "tool-A", ...}). Competitors
are published as tool-A, tool-B: the rows are compared, not the vendors. An
arm with no label is an error, so nothing is published under its real name.
The map file is never committed; bench/.gitignore lists it.
"""
import argparse
import json
import sys

OWN_PREFIXES = ("control", "gl-", "hook-")


def anonymise(rows, mapping):
    out = []
    for row in rows:
        arm = row["arm"]
        if not arm.startswith(OWN_PREFIXES):
            if arm not in mapping:
                raise ValueError("arm %r has no anonymous label in the map" % arm)
            row = dict(row, arm=mapping[arm])
        out.append(row)
    return out


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("results")
    ap.add_argument("--map", required=True)
    a = ap.parse_args(argv)
    with open(a.map) as f:
        mapping = json.load(f)
    for label in mapping.values():
        if not label.startswith("tool-"):
            sys.stderr.write("labels must look like tool-A, got %r\n" % label)
            return 2
    with open(a.results) as f:
        rows = [json.loads(l) for l in f if l.strip()]
    try:
        for row in anonymise(rows, mapping):
            print(json.dumps(row, sort_keys=True))
    except ValueError as e:
        sys.stderr.write("anonymise: %s\n" % e)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
```

- [ ] **Step 4: Run, expect PASS**

```bash
python3 -m unittest discover -s bench -p 'test_*.py' 2>&1 | tail -3
```
Expected: `Ran 5 tests`, `OK`.

- [ ] **Step 5: Deterministic track** (`bench/run-deterministic.sh`, `chmod +x`)

```bash
#!/usr/bin/env bash
#
# run-deterministic.sh — the deterministic track of graphlume-bench.
#
# Usage:
#   bench/run-deterministic.sh <graphlume-binary> <work-dir>
#
# For every repository in scripts/bench/calibrate/corpus.json (public GitHub URLs only, each
# pinned to a sha): clone, then time init, index and resolve, then measure
# warm MCP latency per tool with scripts/bench/mcp-latency. Writes
# <work-dir>/deterministic.jsonl (one line per step, from measure.py) and
# <work-dir>/latency-<repo>.json. Every row is kept, including failures and
# slow repositories: a step that fails is a row with its exit code.
#
# HOME and GRAPHLUME_CONFIG_HOME point into <work-dir>. No model runs here.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '3,16p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi

bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
mkdir -p "$2"
work=$(cd -- "$2" && pwd)
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/.." && pwd)
out=$work/deterministic.jsonl
export HOME=$work/home GRAPHLUME_CONFIG_HOME=$work/config
mkdir -p "$HOME" "$GRAPHLUME_CONFIG_HOME" "$work/repos"
: >"$out"

echo "binary: $("$bin" version)"
while IFS=$'\t' read -r name url sha; do
  case $url in
    https://github.com/*) ;;
    *) echo "refusing $name: only public GitHub URLs are benchmarked" >&2; exit 1 ;;
  esac
  dir=$work/repos/$name
  [ -d "$dir/.git" ] || git clone --quiet "$url" "$dir"
  git -C "$dir" checkout --quiet --detach "$sha"
  rm -rf "$dir/.graphlume"
  (
    cd "$dir"
    python3 "$here/measure.py" "$name" init -- "$bin" init -q >>"$out" || true
    python3 "$here/measure.py" "$name" index -- "$bin" index >>"$out" || true
    python3 "$here/measure.py" "$name" resolve -- "$bin" resolve >>"$out" || true
    python3 "$here/measure.py" "$name" noop-index -- "$bin" index >>"$out" || true
  )
  (cd "$root" && go run ./scripts/bench/mcp-latency -bin "$bin" -project "$dir" -n 200 -warmup 20 -cold 10 \
    >"$work/latency-$name.json") || echo "{\"repo\": \"$name\", \"step\": \"mcp-latency\", \"exit\": 1}" >>"$out"
done < <(python3 -c 'import json,sys
for r in json.load(open(sys.argv[1]))["repos"]:
    print(r["name"], r["url"], r["sha"], sep="\t")' "$root/scripts/bench/calibrate/corpus.json")
echo "rows: $(wc -l <"$out") in $out"
```

- [ ] **Step 6: Agent track** (`bench/run-agent.sh`, `chmod +x`)

```bash
#!/usr/bin/env bash
#
# run-agent.sh — the agent track of graphlume-bench.
#
# Usage:
#   bench/run-agent.sh <out-dir> [--arms a,b,...] [--repeats N] [--model ID]
#
# Runs the pre-registered task set (benchmarks/agent/tasks, PREREG.md) through
# benchmarks/agent/run.sh, then benchmarks/agent/analyze.py for each arm
# against control. Needs ANTHROPIC_API_KEY in the environment and graphlume on
# PATH. Every task is reported, including the ones control wins. Competitor
# arms, if any, are relabelled with anonymise.py before anything is published.
#
# Defaults: --arms control,gl-compact,gl-minimal,hook-A,hook-B --repeats 3.

set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '3,15p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
out=$1
shift
arms=control,gl-compact,gl-minimal,hook-A,hook-B
repeats=3
model=
while [ "$#" -gt 0 ]; do
  case $1 in
    --arms) arms=$2; shift 2 ;;
    --repeats) repeats=$2; shift 2 ;;
    --model) model=$2; shift 2 ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
agent=$here/../benchmarks/agent
: "${ANTHROPIC_API_KEY:?the agent track runs claude -p and needs ANTHROPIC_API_KEY}"

python3 "$agent/validate_tasks.py" "$agent/tasks"
extra=()
[ -n "$model" ] && extra=(--model "$model")
"$agent/run.sh" --tasks "$agent/tasks" --arms "$arms" --repeats "$repeats" --out "$out" "${extra[@]}"
IFS=, read -r -a list <<<"$arms"
for arm in "${list[@]}"; do
  [ "$arm" = control ] && continue
  python3 "$agent/analyze.py" "$out/results.jsonl" --baseline control --treatment "$arm" >"$out/analysis-$arm.txt"
  echo "== $arm"; cat "$out/analysis-$arm.txt"
done
```

- [ ] **Step 7: Image** (`bench/Dockerfile`)

```dockerfile
# graphlume-bench: the deterministic and agent tracks in one pinned image.
#
#   docker build -f bench/Dockerfile -t graphlume-bench .
#   docker run --rm -v "$PWD/out:/out" graphlume-bench bench/run-deterministic.sh /usr/local/bin/graphlume /out/det
#   docker run --rm -e ANTHROPIC_API_KEY -v "$PWD/out:/out" graphlume-bench bench/run-agent.sh /out/agent
#
# Every input is pinned: the base image by digest (golang:1.26-bookworm, read
# 2026-12-02), Claude Code by version, the corpora by commit sha.
FROM golang:1.26-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52

RUN apt-get update \
 && apt-get install -y --no-install-recommends python3 git ca-certificates nodejs npm \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g @anthropic-ai/claude-code@2.1.334

WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/graphlume ./cmd/graphlume \
 && go build -o /dev/null ./scripts/bench/mcp-latency ./scripts/bench/calibrate

ENTRYPOINT []
CMD ["sed", "-n", "1,200p", "bench/README.md"]
```

- [ ] **Step 8: README** (`bench/README.md`)

````markdown
# graphlume-bench

Two tracks, one pinned image. Everything it measures is public: public
repositories pinned by commit, a pre-registered task set, and raw results.

## Deterministic track (no model)

`bench/run-deterministic.sh <graphlume-binary> <work-dir>` clones every
repository in `scripts/bench/calibrate/corpus.json` (20 public GitHub
repositories, five each in Go, TypeScript, Python and Java, pinned by sha),
then records per repository: `init`, cold `index`, `resolve`, a no-op `index`
(wall time and peak memory, via `bench/measure.py`), and warm MCP latency per
tool (p50/p95/p99, `scripts/bench/mcp-latency`). Precision per tier comes from
the same corpus through `scripts/bench/calibrate/run.sh` (judge: compiler).

Only public repositories are accepted: the script refuses any URL that is not
`https://github.com/...`.

## Agent track (real `claude -p` runs)

`bench/run-agent.sh <out-dir>` runs the task set in `benchmarks/agent/tasks`
under the rules fixed in `benchmarks/agent/PREREG.md` before any run: arms,
repeats, metrics, the decision rule and the analysis (task-clustered bootstrap,
`benchmarks/agent/analyze.py`). It needs `ANTHROPIC_API_KEY` and spends real
money: tasks × arms × repeats runs.

## Publication rules

- **Every row is published**, including tasks where control beats GraphLume,
  repositories where indexing fails, and slow steps. Nothing is dropped after
  the results are seen.
- **Competitors are anonymised.** Any arm that is not GraphLume's own
  (`control`, `gl-*`, `hook-*`) is published as `tool-A`, `tool-B`, ... through
  `bench/anonymise.py --map arms-private.json`. The map is never committed
  (`bench/.gitignore`).
- **No SWE-bench Verified.** Its maintainers withdrew it on 2026-02-23 over
  training-set contamination; a score on it says little. The task set here is
  smaller and pre-registered, and its repositories and commits are public.
- **Every figure carries its judge and n** (`docs/accuracy.md` §Method).

## Run it

```bash
docker build -f bench/Dockerfile -t graphlume-bench .
docker run --rm -v "$PWD/out:/out" graphlume-bench \
  bench/run-deterministic.sh /usr/local/bin/graphlume /out/det
docker run --rm -e ANTHROPIC_API_KEY -v "$PWD/out:/out" graphlume-bench \
  bench/run-agent.sh /out/agent --repeats 3
```

Without Docker, the scripts run the same way on macOS or Linux with Go 1.26,
Python 3 and git; the agent track also needs Claude Code on PATH.
````

- [ ] **Step 9: Check**

```bash
chmod +x bench/run-deterministic.sh bench/run-agent.sh
bash -n bench/run-deterministic.sh && bash -n bench/run-agent.sh && echo ok
bench/run-agent.sh 2>&1 | head -1
python3 -m unittest discover -s bench -p 'test_*.py' 2>&1 | tail -1
```
Expected: `ok`; `run-agent.sh — the agent track of graphlume-bench.`; `OK`. Do not run either track with arguments, and do not `docker build` (it downloads the image and npm packages): both are MAINTAINER ACTIONS.

- [ ] **Step 10: Commit**

```bash
git add bench
git commit -m "bench: graphlume-bench image with a deterministic track on public repositories and the pre-registered agent track"
```

- [ ] **MAINTAINER ACTION (not for the subagent):** `docker build -f bench/Dockerfile -t graphlume-bench .`, then the two `docker run` lines in `bench/README.md`. Publish `deterministic.jsonl`, the `latency-*.json` files, `results.jsonl` (through `anonymise.py` if any competitor arm ran) and the `analysis-*.txt` files, all rows.

## Spike result (Task 10)

Run 2026-12-03: **not run live.** `claude` 2.1.89 on the maintainer's machine reports `loggedIn: false` (`claude auth status`), so `claude -p` cannot make a model call, and an agent must not log in for the maintainer. Nothing was captured; the capture code (`internal/cli/hook_capture.go`) stays in place and the decision stays open.

From the hooks documentation (code.claude.com/docs/en/hooks, read 2026-12-03, not observed): the PostToolUse example is for `Write` (`tool_response: {"filePath", "type"}`) and says the exact schema depends on the tool; no Read example exists. `updatedToolOutput` "must match the tool's output shape", applies to built-in and MCP tools, and "only changes what Claude sees". The PostToolBatch section shows a Read result as line-number-prefixed text (a string), and says it differs from PostToolUse's structured object. So the PostToolUse Read shape is still unknown.

**MAINTAINER ACTION:** after `claude /login`, in a scratch project with `graphlume init --claude`, run `GRAPHLUME_HOOK_CAPTURE=1 claude -p "read the file big.go fully and tell me its line count" --model haiku --max-turns 4` (big.go over 300 lines) and record the keys of `.graphlume/tee/read-response-*.json` here, then choose prototype or drop.
