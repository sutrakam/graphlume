# W3: Security Hardening and CI/Edge Correctness: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the security leaks (RFC B1-B7), make CI gates and edge provenance honest (C1-C6), and make the CLI and `status` say what the index is actually doing (E2, E3).

**Architecture:**
- Security fixes (B1-B7) go into the narrowest choke point that every caller already passes through:
  - redaction in `registry` (both symbol INSERT sites);
  - contained reads in `security.ReadFileContained`;
  - build consent in `indexer.Executor.Run`;
  - token checks in a new `security.CheckSecretFile`.
  They are fixes, not behaviour switches, so they ship on.
- Answer-changing correctness work (C1 cap, C2 mapping rule, C3 strict tests, C4 floor provenance) sits behind one repository config key, `engine.edge_correctness`. It is off in v1.1.0 (master plan hard gate 2, README M18). Task 0 adds the key and a process-wide switch, `internal/engine`, that each of those tasks reads.
- The go/types scope (C6) has its own key, `engine.gotypes_scope: full|affected`, default `full`.
- Bookkeeping fixes (C5) and CLI/status fixes (E2, E3) have no key.
- Two schema changes: a Go data step that redacts stored symbol text, and `edges.prior_detail`. Both are additive migrations, numbered at execution time (see "Migration numbers").

**Tech Stack:** Go 1.26 (toolchain go1.26.11), stdlib + `golang.org/x/sys` only (M19), modernc.org/sqlite v1.56.0, cobra, GitHub Actions.

**Sources:** `docs/rfc-review/README.md` §2.4 (B1-B7), §2.5 (C1-C6), §2.6 (E2, E3), §6 M20/M21; `docs/rfc-review/final-review.md` §2.1/§2.2; `docs/rfc-review/advocate-r1.md` and `skeptic-r1.md` (code references).

---

## Corrections to the review

Each was verified against the tree at `47d53ce` plus the uncommitted work on `dev`.

1. **B2: `O_NONBLOCK` is already build-tagged.**
   - `internal/security/open_unix.go:14` (`//go:build unix`) opens with `O_NONBLOCK`.
   - `open_other.go:9` (`//go:build !unix`) does a plain open.
   - B2 only has to route the full path through `security.ReadFileContained` (`readroot.go:56`). No new build-tagged code is needed.
2. **B3: use `security.ValidatePath` for service paths, not `ContainedPath`.**
   - `security.ContainedPath` (`containment.go:73`) returns `KindNotFound` for a path that does not exist.
   - `workspace.yaml` may name services that are not checked out yet. The existing test `TestDetectExplicitWorkspaceManifest` (`detect_test.go:22`) uses two directories that do not exist and expects both services.
   - `security.ValidatePath` (`paths.go:227`) rejects absolute paths, `..` and symlink escapes, and accepts a path that does not exist yet. Use it.
   - The 1 MiB manifest read goes through `ReadFileContained(..., WithMaxBytes(1<<20))`.
3. **B4: the GitHub Action uploads `.graphlume/scip` from inside the repository** (`action.yml:145-151`).
   - Relocating the cache to `os.UserCacheDir()` alone would break `upload-scip`.
   - The plan adds a user-controlled override, `GRAPHLUME_SCIP_CACHE_DIR`. The Action sets it to `${{ github.workspace }}/.graphlume/scip`.
   - An environment variable is set by the user or the CI author, never by the repository, so the override does not reopen the poisoning hole.
4. **B5: changing `AllowRepoBuild bool` to `func(lang) bool` breaks 44 test sites** (`grep -rn AllowRepoBuild --include=*_test.go | wc -l`).
   - The plan instead **adds** `BuildAllowedFor func(indexer.Language) bool` next to the bool.
   - The effective rule is: restrictions permit, and (the bool is set or `BuildAllowedFor(lang)` is true).
   - This gives the same per-language semantics with a small diff.
5. **B1: the redaction placeholder is `[REDACTED:<category>]`** (`security/redact.go:18`), not «redacted».
   - It is already idempotent and is what every other surface shows. The plan reuses it, so a value is never dropped silently.
6. **B6: `security.checkSDDL` (`sddl.go:14`) enforces the *policy-file* rule (owner must be an administrator).**
   - A token file needs a different rule: the owner is the current user, and nobody else may read it.
   - The plan adds `checkSecretSDDL` beside it and reuses the SDDL parsers (`sddlParts`, `sddlACEs`, `sddlRights`).
7. **B7: most recover sites already count panics.**
   - Only three do not: `parse/generic.go:1301` (parser panic), `generic.go:1361` (tags query), `parse/backend_cgo.go:259`.
   - The real per-pass defects are elsewhere:
     - the full index commits the **process-cumulative** counter (`cli/index.go:563`);
     - `status` (`commands.go:124`), `doctor` (`commands.go:1041`) and MCP `context` (`mcp/tools.go:942`) report the current process's counter, which in a fresh CLI process is always 0.
8. **E3: there is no `index_health` MCP tool.** The health record is added to `status --json` and to the MCP provenance block (`mcp/provenance.go`, field `index_health`).
9. **C6: scoping `gotypes.Check` alone would delete proof.**
   - `CheckGoTypes` lands facts through `ImportFacts` with detail `gotypes.Detail`.
   - The importer then calls `RetractStaleNoting` (`scipimport/import.go:911`), which deletes **every** compiler edge of that detail in the run that the import did not write (`registry/retract.go:50-53`).
   - A scoped check must therefore also scope the retraction to the checked files. Task 22 does both.
10. **C5: candidate reasons are free text with suffixes appended** (`resolver.go:904`, `:1357` use `+=`).
    - The plan adds a typed `ResolutionReason` enum, a classification table built from the rule constants, and switches every *consumer* (`claimsRepositoryUniqueness`) to the enum.
    - Threading the enum through every rule site in `internal/resolve/infer` is out of scope. It would touch about 20 files. W8 calibration needs only the classifier.
11. **C5 comments:** "MaxCandidates+1" is claimed at `resolve/infer/language.go:424-427` and `resolve/infer/resolver.go:50-54`. The cache is `registry.DefaultPerNameLimit = 1_000` (`registry/candidates.go:51`). `pipeline/resolve.go:129-132` is already correct. W1 "stale comments" may already have fixed these. If so, skip that step.
12. **E2: `init --all --json` returns at `init.go:209-228`, before index, agents and rules.** This is confirmed, not "unverified" as the architecture document says.
13. **Uncommitted work.** These are modified on `dev` but not committed:
    - `internal/cli/{autoindex,index,root,watch}.go`;
    - `internal/pipeline/{incremental,reresolve}.go`.

    These are new and untracked:
    - `internal/pipeline/incremental_slices.go`;
    - `internal/pipeline/incremental_slices_test.go`;
    - `internal/pipeline/resolvebacklog.go`.

    Tasks 22, 25 and 26 build on them (master plan pre-flight D1).

## Migration numbers

- W2 and W5 add migrations too. Never hard-code a number.
- At execution time, run `ls internal/store/migrations/` and use max+1. At plan time the max is `0007`, so this plan writes `00NN` for the number.
- **Never edit a shipped migration:** `Migrate` refuses a checksum change (`store/migrate.go:181-187`).

## File map

| File | Task | Responsibility |
|---|---|---|
| `internal/engine/engine.go` (new) | 0 | process-wide switch for `engine.edge_correctness` |
| `internal/config/config.go` (modify) | 0 | `engine:` block in `RepoConfig`; `Config.EdgeCorrectness`, `Config.GoTypesScope`; validation |
| `internal/cli/root.go` (modify, one line) | 0 | set the switch after the config loads |
| `internal/security/symboltext.go` (new) | 1 | `RedactSymbolText` |
| `internal/registry/writer.go`, `replace.go` (modify) | 1 | redact signature/doc at both INSERT sites |
| `internal/store/datasteps.go` (new), `migrate.go` (modify), `migrations/00NN_redact_symbol_text.sql` (new) | 2 | Go data step run inside a migration's transaction |
| `internal/pipeline/pipeline.go` (modify) | 3 | contained bounded read; `ContentHash = sha256(bytes parsed)` |
| `internal/acquire/fs/walk.go` (modify), `internal/cli/index.go` (modify) | 4 | `WithDeferredHash`: one read per file on a full build |
| `internal/acquire/workspace/detect.go` (modify) | 5 | contained manifest read, validated service paths |
| `internal/pipeline/scipcache.go` (new), `compilerindex.go`, `compilerpull.go`, `compilerrestore.go`, `gotypes.go` (modify); `internal/cli/scip_pull.go`, `commands.go`, `clean.go` (modify); `action.yml` (modify) | 6 | relocate the SCIP cache; `clean` removes it |
| `internal/indexer/consent.go` (new), `run.go`, `orchestrate.go` (modify); `internal/pipeline/compilerindex.go` (modify); `internal/cli/enrich.go` (modify) | 7 | per-language consent; `Executor.Run` fails closed |
| `internal/config/ciproved.go` (new), `internal/cli/indexer_setup.go` (modify), `internal/indexer/orchestrate.go` (modify) | 8 | `[c] CI-only` answer |
| `internal/security/secretfile*.go` (new), `internal/cli/serve_http.go` (modify) | 9 | token file check; atomic token write |
| `internal/cli/serve_httpserver.go` (new), `serve_http.go` (modify) | 10 | timeouts, header cap, per-request deadline, concurrency cap |
| `internal/parse/heapceiling.go`, `generic.go`, `backend_cgo.go` (modify); `cmd/graphlume/main.go`; `internal/cli/index.go`, `commands.go`; `internal/mcp/tools.go` (modify) | 11 | explicit heap-ceiling call; per-pass panic counts |
| `.github/workflows/ci.yml` (modify) | 12 | CGO differential job |
| `internal/policy/policy.go`, `internal/policy/check/check.go`, `internal/report/sarif.go`, `internal/cli/ci.go` (modify) | 13 | C1 |
| `internal/lsp/bridge.go`, `internal/resolve/scip/facts.go`, `internal/resolve/scipimport/import.go` (modify) | 14 | C2 |
| `internal/capability/testfiles.go`, `internal/capability/tests/tests.go` (modify) | 15 | C3 |
| `internal/cli/rename.go`, `internal/cli/rename_check.go` (new) | 16 | C4 rename via `CommitChecked` |
| `internal/compile/compile.go`, `internal/verify/verify.go` (modify) | 17 | C4 advisory exclusions |
| `internal/graph/floors.go` (new), `traverse.go` (modify) | 18 | C4 four floor passes |
| `internal/resolve/infer/reason.go` (new), `guided.go` (modify) | 19 | C5 typed reason |
| `internal/store/migrations/00NN_edges_prior_detail.sql` (new), `internal/registry/guided.go`, `compilerproof.go`, `candidates.go` (modify), `internal/resolve/infer/{language,resolver}.go` (comments), `internal/pipeline/resolve.go` | 20 | C5 `prior_detail`, `ClearCompilerProof`, truncation |
| `internal/pipeline/gotypesscope.go` (new) | 21 | C6 scope rule |
| `internal/pipeline/gotypes.go`, `incremental.go`, `incremental_slices.go`; `internal/resolve/scipimport/import.go`; `internal/cli/index.go` (modify) | 22 | C6 wiring and scoped retraction |
| `internal/cli/init.go` (modify) | 23 | E2 `init --all --json` |
| `internal/cli/setup.go`, `workspace_scope.go`, `root.go` (modify) | 24 | E2 setup registers; `--workspace` persisted |
| `internal/autorun/autorun.go`, `internal/cli/autoindex.go` (modify) | 25 | E3 partial outcome |
| `internal/indexhealth/health.go` (new), `internal/cli/commands.go`, `internal/mcp/provenance.go`, `internal/mcp/server.go` (modify) | 26 | E3 states |

## Dependency order

```
Task 0 ─┬─ 13 (C1) ─┐
        ├─ 14 (C2)  │
        ├─ 15 (C3)  ├─ (independent of each other)
        ├─ 18 (C4 BFS)
        └─ 22 (C6 wiring) ── needs 21, and D1 (uncommitted work committed)
1 (B1 write) ── 2 (B1 migration)
3 (B2) ── 4 (B2 double read)
5, 6, 9, 10, 11, 12, 16, 17, 19, 23, 24 ── independent
7 (B5) ── 8 (B5 [c])
20 (C5 bookkeeping) ── after 19
25 (E3 outcome) ── 26 (E3 states) ── needs D1 (resolvebacklog.go committed)
```

Coordination with other workstreams:
- Task 6 touches `compilerpull.go`, which W1 "pulled-proof floor check" also edits. Run Task 6 after that W1 task, or rebase onto it.
- Task 11 touches `cli/index.go:563`, near W2 "Resolve before `CommitRun`". Whichever lands second rebases.
- W5 depends on Tasks 19-22 (C5/C6).
- W8 calibration depends on Task 19.

---

## Task 0: `engine.edge_correctness` and `engine.gotypes_scope` switches

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/config/config.go:120-170` (`RepoConfig.Index`);
  - `:557-575` (`Config`);
  - `:1085-1105` (`applyRepo`);
  - `:1148-1165` (`Validate`);
  - `internal/cli/root.go:385-397`.
- Do not touch: anything outside the three files below.
- Done when: `go test -race ./internal/engine/... ./internal/config/... && go vet ./...` passes.

**Files:**
- Create: `internal/engine/engine.go`, `internal/engine/engine_test.go`, `internal/config/engine_test.go`
- Modify: `internal/config/config.go`, `internal/cli/root.go`

- [ ] **Step 1: Write the failing tests**

`internal/engine/engine_test.go`:
```go
package engine

import "testing"

func TestEdgeCorrectnessIsOffUntilSet(t *testing.T) {
	if EdgeCorrectness() {
		t.Fatal("edge correctness is on by default; it must be off for one release")
	}
	restore := SwapEdgeCorrectness(true)
	if !EdgeCorrectness() {
		t.Fatal("SwapEdgeCorrectness(true) did not turn it on")
	}
	restore()
	if EdgeCorrectness() {
		t.Fatal("restore did not put the previous value back")
	}
}
```

`internal/config/engine_test.go`:
```go
package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEngineKeysAreReadFromTheRepositoryConfig(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "engine:\n  edge_correctness: true\n  gotypes_scope: affected\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EdgeCorrectness || cfg.GoTypesScope != GoTypesScopeAffected {
		t.Fatalf("EdgeCorrectness=%v GoTypesScope=%q, want true and affected", cfg.EdgeCorrectness, cfg.GoTypesScope)
	}
}

func TestEngineDefaultsAreTheOldBehaviour(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EdgeCorrectness || cfg.GoTypesScope != GoTypesScopeFull {
		t.Fatalf("defaults EdgeCorrectness=%v GoTypesScope=%q, want false and full", cfg.EdgeCorrectness, cfg.GoTypesScope)
	}
}

func TestEngineRejectsAnUnknownScope(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "engine:\n  gotypes_scope: some\n")
	_, err := Load(repo)
	if err == nil || !strings.Contains(err.Error(), "engine.gotypes_scope") {
		t.Fatalf("err = %v, want one naming engine.gotypes_scope", err)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/engine/ ./internal/config/ -run 'Engine|EdgeCorrectness'`
Expected: FAIL. Package `engine` does not exist; `cfg.EdgeCorrectness` is undefined.

- [ ] **Step 3: Implement**

`internal/engine/engine.go`:
```go
// Package engine holds the switches for behaviour that ships off for one
// release before it becomes the default (docs/rfc-review/README.md M18).
//
// The switch is process-wide because the code it gates (graph traversal,
// the LSP bridge, the SCIP importer, the tests capability) has no
// configuration of its own, and one process serves one repository's
// configuration. cli sets it once, after the configuration is loaded.
package engine

import "sync/atomic"

var edgeCorrectness atomic.Bool

// EdgeCorrectness reports whether engine.edge_correctness is on: SARIF and
// policy capped by confidence (C1), compiler locations mapped to a symbol by
// a heuristic stamped high rather than exact (C2), the stricter test
// predicate and medium floor (C3), and four-floor traversal provenance (C4).
func EdgeCorrectness() bool { return edgeCorrectness.Load() }

// SetEdgeCorrectness sets the switch for this process.
func SetEdgeCorrectness(on bool) { edgeCorrectness.Store(on) }

// SwapEdgeCorrectness sets the switch and returns a function that restores
// the previous value, for tests.
func SwapEdgeCorrectness(on bool) (restore func()) {
	prev := edgeCorrectness.Swap(on)
	return func() { edgeCorrectness.Store(prev) }
}
```

In `internal/config/config.go`:

1. In `RepoConfig`, directly after the closing `} \`yaml:"index"\`` of the `Index` block, add:
```go
	// Engine switches on behaviour that ships off for one release before it
	// becomes the default (docs/rfc-review/README.md M18).
	//
	// SAFE IN UNTRUSTED CONFIG: each switch only makes answers more
	// conservative (fewer exact claims, fewer test matches, a capped CI
	// level) or narrows which packages the Go type check re-reads. None
	// chooses what runs.
	Engine struct {
		EdgeCorrectness *bool  `yaml:"edge_correctness"`
		GoTypesScope    string `yaml:"gotypes_scope"`
	} `yaml:"engine"`
```
2. Next to `DefaultMaxFileBytes` (around line 674), add:
```go
// GoTypesScopeFull and GoTypesScopeAffected are the values of
// engine.gotypes_scope. Full re-checks every Go package after a Go edit;
// affected re-checks the dirty packages, their reverse importers and the
// packages a changed method name could make implement an interface
// (pipeline.GoTypesScope).
const (
	GoTypesScopeFull     = "full"
	GoTypesScopeAffected = "affected"
)
```
3. In `type Config struct`, add:
```go
	// EdgeCorrectness is engine.edge_correctness; see internal/engine.
	EdgeCorrectness bool
	// GoTypesScope is engine.gotypes_scope: GoTypesScopeFull or
	// GoTypesScopeAffected.
	GoTypesScope string
```
4. In `Defaults()` (line 698), add `GoTypesScope: GoTypesScopeFull,` to the returned literal.
5. In `applyRepo` (line 1085), after the `rc.Index.AutoCompact` block, add:
```go
	if rc.Engine.EdgeCorrectness != nil {
		cfg.EdgeCorrectness = *rc.Engine.EdgeCorrectness
	}
	if s := strings.TrimSpace(rc.Engine.GoTypesScope); s != "" {
		cfg.GoTypesScope = s
	}
```
6. In `Validate` (line 1148), before `return nil` at the end, add:
```go
	switch c.GoTypesScope {
	case "", GoTypesScopeFull, GoTypesScopeAffected:
	default:
		return fmt.Errorf("engine.gotypes_scope %q: want %s or %s", c.GoTypesScope, GoTypesScopeFull, GoTypesScopeAffected)
	}
```

In `internal/cli/root.go`, add one line directly before `g.cfg = cfg` (line ~395):
```go
	engine.SetEdgeCorrectness(cfg.EdgeCorrectness)
```
and the import `"github.com/satyendrakumarsingh/graphlume/internal/engine"`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/engine/ ./internal/config/`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/engine/... ./internal/config/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/engine internal/config/config.go internal/config/engine_test.go internal/cli/root.go
git commit -m "config: engine.edge_correctness and engine.gotypes_scope switches, off by default"
```

---

## Task 1: B1 redact signatures and docs on both write paths

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/security/redact.go:10-95`;
  - `internal/registry/writer.go:125-155` (`AddSymbol`);
  - `internal/registry/replace.go:186-200` (the symbol INSERT in `ReplaceFile`);
  - `internal/registry/registry_test.go:24-35` (`newTestRegistry`).
- Do not touch: `internal/pipeline/*` (the full and incremental paths both reach these two INSERTs).
- Done when: `go test -race ./internal/security/... ./internal/registry/...` passes.

**Files:**
- Create: `internal/security/symboltext.go`, `internal/security/symboltext_test.go`, `internal/registry/redact_symbols_test.go`
- Modify: `internal/registry/writer.go:140-144`, `internal/registry/replace.go:192-196`

- [ ] **Step 1: Write the failing tests**

`internal/security/symboltext_test.go`:
```go
package security

import (
	"strings"
	"testing"
)

func TestRedactSymbolTextRemovesCredentials(t *testing.T) {
	for _, in := range []string{
		`def connect(key="AKIAIOSFODNN7EXAMPLE")`,
		"GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB",
	} {
		out := RedactSymbolText(in)
		if strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(out, "ghp_0123456789") {
			t.Errorf("RedactSymbolText(%q) = %q, still holds the credential", in, out)
		}
		if !strings.Contains(out, redactPrefix) {
			t.Errorf("RedactSymbolText(%q) = %q, want a visible placeholder, never a silent drop", in, out)
		}
		if again := RedactSymbolText(out); again != out {
			t.Errorf("not idempotent: %q then %q", out, again)
		}
	}
	if got := RedactSymbolText(""); got != "" {
		t.Errorf("RedactSymbolText(\"\") = %q", got)
	}
	if got := RedactSymbolText("func Add(a, b int) int"); got != "func Add(a, b int) int" {
		t.Errorf("a plain signature changed: %q", got)
	}
}
```

`internal/registry/redact_symbols_test.go`:
```go
package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const (
	awsKey   = "AKIAIOSFODNN7EXAMPLE"
	ghToken  = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
	sigLeak  = `def connect(key="` + awsKey + `")`
	docLeak  = "GITHUB_TOKEN=" + ghToken
)

// TestSymbolTextIsRedactedOnBothWritePaths: the full build (Writer.AddSymbol)
// and an incremental update (ReplaceFile) both store signatures and docs
// redacted, because a credential that never enters the index cannot leak
// from it.
func TestSymbolTextIsRedactedOnBothWritePaths(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}

	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.py", Language: "python", ContentHash: "h1", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "connect", FQN: "a.connect",
		Signature: sigLeak, Doc: docLeak, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	f2 := model.File{Path: "b.py", Language: "python", ContentHash: "h2", ParseStatus: "ok"}
	syms := []model.Symbol{{Kind: model.KindFunction, Name: "connect2", FQN: "b.connect2",
		Signature: sigLeak, Doc: docLeak, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	if err := r.ReplaceFile(ctx, run.ID, &f2, syms, nil, AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(ctx,
		`SELECT fqn, COALESCE(signature,''), COALESCE(doc,'') FROM symbols WHERE index_run_id = ? ORDER BY fqn`, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var fqn, sig, doc string
		if err := rows.Scan(&fqn, &sig, &doc); err != nil {
			t.Fatal(err)
		}
		n++
		for _, s := range []string{sig, doc} {
			if strings.Contains(s, awsKey) || strings.Contains(s, ghToken) {
				t.Errorf("%s stored a credential: %q", fqn, s)
			}
			if !strings.Contains(s, "[REDACTED:") {
				t.Errorf("%s: %q has no placeholder; a redaction must be visible", fqn, s)
			}
		}
	}
	if n != 2 {
		t.Fatalf("%d symbols stored, want 2", n)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/security/ ./internal/registry/ -run 'RedactSymbolText|SymbolTextIsRedacted'`
Expected: FAIL. `RedactSymbolText` is undefined; once that is added, the registry test fails with "stored a credential".

- [ ] **Step 3: Implement**

`internal/security/symboltext.go`:
```go
package security

// RedactSymbolText is what every write path applies to a symbol's signature
// and doc comment before the row is stored.
//
// A signature keeps default values (`def connect(key="AKIA...")`) and a doc
// comment can quote a configuration line, so both carry credentials as
// readily as file text does. files_fts is redacted on write (RedactFile in the
// sink); without this the same credential sat beside it in symbols.signature
// and was served by every tool that prints a signature. The placeholder is
// Redact's own, so a redaction is visible, never a silent drop.
func RedactSymbolText(s string) string {
	if s == "" {
		return s
	}
	out, _ := Redact(s)
	return out
}
```

In `internal/registry/writer.go`, in `AddSymbol`, replace
```go
		nullString(s.Signature), nullString(s.Doc), boolToInt(s.Exported),
```
with
```go
		nullString(security.RedactSymbolText(s.Signature)), nullString(security.RedactSymbolText(s.Doc)), boolToInt(s.Exported),
```

Make the same replacement in `internal/registry/replace.go` inside the `st.symbol.ExecContext` call of `ReplaceFile`. Add the import `"github.com/satyendrakumarsingh/graphlume/internal/security"` to both files. There is no cycle: `internal/security` imports only `internal/errs`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/security/... ./internal/registry/...`
Expected: PASS.

- [ ] **Step 5: Check the cost on the hot path**

Run: `go test -run=NONE -bench=. -benchtime=3x ./internal/registry/ 2>&1 | grep -i -E 'write|symbol' | head`
Expected: no benchmark regresses by more than 5% compared with `git stash`-ed main. `Redact` returns early on `prescan` for text with no credential signal. If a benchmark regresses, report it; do not optimise in this task.

- [ ] **Step 6: Vet, lint, commit**

```bash
go vet ./... && golangci-lint run ./internal/security/... ./internal/registry/...
git add internal/security/symboltext.go internal/security/symboltext_test.go internal/registry/writer.go internal/registry/replace.go internal/registry/redact_symbols_test.go
git commit -m "index: signatures and doc comments are stored redacted on every write path"
```

---

## Task 2: B1 migration that redacts symbol text already on disk

**Depends on:** Task 1.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/store/migrate.go:59-120` (`Migration`, `LoadMigrations`);
  - `:143-220` (`Migrate`, `applyOne`);
  - `internal/store/invariants_schema_test.go:10-60` (the upgrade-test pattern);
  - `internal/store/semantic_schema_test.go:16-70` (`onlyMigrations`, `tableExists`, `countRows`);
  - `internal/store/migrate_test.go:266-281` (`seedRunFileSymbols`).
- Do not touch: any existing `migrations/*.sql`.
- Done when: `go test -race ./internal/store/...` passes.

**Files:**
- Create: `internal/store/datasteps.go`, `internal/store/migrations/00NN_redact_symbol_text.sql` (NN = max+1), `internal/store/redact_migration_test.go`
- Modify: `internal/store/migrate.go` (`applyOne`)

- [ ] **Step 1: Write the failing test**

`internal/store/redact_migration_test.go` (replace `00NN` and `NN` with the real number):
```go
package store

import (
	"context"
	"strings"
	"testing"
)

// TestRedactSymbolTextMigrationRewritesStoredRows: an index written before
// signatures were redacted on write still holds the credentials on disk; the
// upgrade rewrites them in place, without a rebuild.
func TestRedactSymbolTextMigrationRewritesStoredRows(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	step := migrationVersion(t, "redact_symbol_text")
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	seedRunFileSymbols(t, db.DB)
	if _, err := db.ExecContext(ctx,
		`UPDATE symbols SET signature = 'def connect(key="AKIAIOSFODNN7EXAMPLE")',
		                    doc = 'GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE symbols SET signature = 'func B(x int) int' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatalf("upgrade to v%d: %v", latest, err)
	}

	var sig, doc, plain string
	if err := db.QueryRowContext(ctx, `SELECT signature, doc FROM symbols WHERE id = 1`).Scan(&sig, &doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sig, "AKIA") || strings.Contains(doc, "ghp_0123") {
		t.Errorf("the migration left a credential: signature=%q doc=%q", sig, doc)
	}
	if !strings.Contains(sig, "[REDACTED:") || !strings.Contains(doc, "[REDACTED:") {
		t.Errorf("redaction must be visible: signature=%q doc=%q", sig, doc)
	}
	if err := db.QueryRowContext(ctx, `SELECT signature FROM symbols WHERE id = 2`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain != "func B(x int) int" {
		t.Errorf("a clean signature changed: %q", plain)
	}
}

// migrationVersion returns the version of the embedded migration named name.
func migrationVersion(t *testing.T, name string) int {
	t.Helper()
	ms, err := LoadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Name == name {
			return m.Version
		}
	}
	t.Fatalf("no embedded migration named %q", name)
	return 0
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/store/ -run TestRedactSymbolTextMigration`
Expected: FAIL with `no embedded migration named "redact_symbol_text"`.

- [ ] **Step 3: Implement**

`internal/store/migrations/00NN_redact_symbol_text.sql`:
```sql
-- 00NN_redact_symbol_text: symbols.signature and symbols.doc are redacted on
-- write from this version (security.RedactSymbolText). Rows an earlier
-- version wrote still hold whatever the source said, credentials included, so
-- this migration's Go data step (store/datasteps.go, keyed by this file's
-- name) rewrites them in the same transaction. The SQL itself changes no
-- schema; the statement below only keeps the file a non-empty script.
SELECT 1;
```

`internal/store/datasteps.go`:
```go
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// dataSteps are Go rewrites a migration needs that SQL cannot express, keyed
// by the migration's name (NNNN_<name>.sql). applyOne runs a step inside the
// migration's own transaction, after its SQL, so an interrupted upgrade
// leaves neither.
var dataSteps = map[string]func(ctx context.Context, tx *sql.Tx) error{
	"redact_symbol_text": redactStoredSymbolText,
}

// redactStoredSymbolText rewrites every stored signature and doc through
// security.RedactSymbolText. Only rows that change are written, and they are
// collected first: updating a table while a cursor over it is open on the same
// connection can revisit rows.
func redactStoredSymbolText(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, COALESCE(signature, ''), COALESCE(doc, '') FROM symbols
		  WHERE signature IS NOT NULL OR doc IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("read symbol text: %w", err)
	}
	type change struct {
		id       int64
		sig, doc string
	}
	var changes []change
	for rows.Next() {
		var c change
		var sig, doc string
		if err := rows.Scan(&c.id, &sig, &doc); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan symbol text: %w", err)
		}
		c.sig, c.doc = security.RedactSymbolText(sig), security.RedactSymbolText(doc)
		if c.sig != sig || c.doc != doc {
			changes = append(changes, c)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE symbols SET signature = NULLIF(?, ''), doc = NULLIF(?, '') WHERE id = ?`)
	if err != nil {
		return fmt.Errorf("prepare symbol text rewrite: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range changes {
		if _, err := stmt.ExecContext(ctx, c.sig, c.doc, c.id); err != nil {
			return fmt.Errorf("rewrite symbol %d: %w", c.id, err)
		}
	}
	return nil
}
```

In `internal/store/migrate.go`, in `applyOne`, directly after the `tx.ExecContext(ctx, m.SQL)` error check, add:
```go
	if step, ok := dataSteps[m.Name]; ok {
		if err := step(ctx, tx); err != nil {
			return fmt.Errorf("apply migration %04d_%s: data step: %w", m.Version, m.Name, err)
		}
	}
```

- [ ] **Step 4: Run to verify it passes, and that schema tests still agree**

Run: `go test -race ./internal/store/...`
Expected: PASS. If a test pins `LatestVersion()` to a number, update it to the new latest. Grep with `grep -rn "want 7\|== 7" internal/store/*_test.go` and report the edit.

- [ ] **Step 5: Docs**

The schema version moves by one. Update the "schema vN" mentions that `bb62150` added to `docs/git-workflow.md` and `docs/USER_GUIDE.md`. Grep with `grep -rn "schema v7" docs/*.md`.

- [ ] **Step 6: Vet, lint, commit**

```bash
go vet ./... && golangci-lint run ./internal/store/...
git add internal/store/datasteps.go internal/store/migrate.go internal/store/migrations/ internal/store/redact_migration_test.go docs/git-workflow.md docs/USER_GUIDE.md
git commit -m "migrate: signatures and doc comments already in an index are redacted in place on upgrade"
```

---

## Task 3: B2 the full build reads through `ReadFileContained` and hashes the bytes it parsed

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/pipeline.go:816-910` (`processFile`; the two `os.ReadFile` calls at about `:876` and `:898`);
  - `internal/pipeline/incremental.go:850-880` (the contained read the incremental path already does; copy its error mapping);
  - `internal/security/readroot.go:20-70`;
  - `internal/pipeline/pipeline_test.go:60-85` (`writeTree`, `runnerFor`).
- Do not touch: `internal/acquire/fs` (Task 4) and `internal/security`.
- Done when: `go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/fullread.go`, `internal/pipeline/fullread_test.go`
- Modify: `internal/pipeline/pipeline.go` (`processFile`, `Stats`, the counter block at about `:713`)

- [ ] **Step 1: Write the failing tests**

`internal/pipeline/fullread_test.go`:
```go
package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// TestFullBuildHashesTheBytesItParsed: the walk hashed the file, then the
// file changed before the worker read it. The row must carry the hash of what
// was parsed, or the next incremental pass trusts a hash that describes
// content the index never saw.
func TestFullBuildHashesTheBytesItParsed(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	r := runnerFor(t, root, Options{})

	d := fs.Discovered{Path: "a.go", Language: "go", ContentHash: "stale-walk-hash", SizeBytes: 24}
	facts, out := r.processFile(context.Background(), d)
	if out != outcomeIndexed {
		t.Fatalf("outcome = %v, want indexed (%s)", out, facts.File.ParseError)
	}
	want := fs.HashBytes([]byte("package a\n\nfunc A() {}\n"))
	if facts.File.ContentHash != want {
		t.Fatalf("ContentHash = %q, want the hash of the parsed bytes %q", facts.File.ContentHash, want)
	}
	if got := r.changedDuringIndex.Load(); got != 1 {
		t.Fatalf("changedDuringIndex = %d, want 1", got)
	}
}

// TestFullBuildRefusesALinkSwappedInAfterTheWalk: the walk saw a regular file;
// by the time the worker opened it, it was a link out of the repository.
func TestFullBuildRefusesALinkSwappedInAfterTheWalk(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "a.go")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	r := runnerFor(t, root, Options{})

	facts, out := r.processFile(context.Background(), fs.Discovered{Path: "a.go", Language: "go", ContentHash: "h", SizeBytes: 15})
	if out != outcomeSkipped || facts.File.ParseError != fs.SkipSymlinkEscape {
		t.Fatalf("outcome=%v error=%q, want skipped with %q", out, facts.File.ParseError, fs.SkipSymlinkEscape)
	}
	if len(facts.Content) != 0 {
		t.Fatal("the content outside the root was read")
	}
}

// TestFullBuildStopsAtTheSizeLimitAtReadTime: the file grew past the limit
// after the walk measured it.
func TestFullBuildStopsAtTheSizeLimitAtReadTime(t *testing.T) {
	root := t.TempDir()
	big := make([]byte, fs.DefaultMaxFileSize+10)
	for i := range big {
		big[i] = 'a'
	}
	writeTree(t, root, map[string]string{"a.go": string(big)})
	r := runnerFor(t, root, Options{})

	facts, out := r.processFile(context.Background(), fs.Discovered{Path: "a.go", Language: "go", ContentHash: "h", SizeBytes: 10})
	if out != outcomeSkipped {
		t.Fatalf("outcome = %v, want skipped", out)
	}
	if len(facts.Content) != 0 {
		t.Fatal("an oversized file was buffered")
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/pipeline/ -run 'TestFullBuild'`
Expected: FAIL. `r.changedDuringIndex` is undefined. After it is declared, the first test fails with `ContentHash = "stale-walk-hash"` and the second with outcome failed or indexed.

- [ ] **Step 3: Implement**

`internal/pipeline/fullread.go`:
```go
package pipeline

import (
	"errors"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// readSource reads a discovered file the way the incremental path does:
// inside the root by handle (a directory swapped for a link after the walk
// cannot redirect it), non-blocking (a FIFO swapped in cannot hang a worker),
// and capped at the walker's size limit (a file that grew cannot be buffered
// whole).
//
// On a refusal it fills facts.File as a skip and reports ok=false; the caller
// returns outcomeSkipped. Any other error is a read failure.
func (r *Runner) readSource(facts *FileFacts, rel string) (src []byte, ok bool, err error) {
	limit := r.walker.MaxFileSize()
	src, _, err = security.ReadFileContained(r.walker.Root(), rel, security.WithMaxBytes(limit))
	switch {
	case err == nil:
		return src, true, nil
	case errors.Is(err, security.ErrTooLarge):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = parse.TooLargeError(limit+1, limit)
		facts.File.ContentHash = ""
		return nil, false, nil
	case errors.Is(err, security.ErrOutsideRoot):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = fs.SkipSymlinkEscape
		facts.File.ContentHash = ""
		return nil, false, nil
	case errors.Is(err, security.ErrNotRegular):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = fs.SkipIrregular
		facts.File.ContentHash = ""
		return nil, false, nil
	default:
		return nil, false, err
	}
}

// adoptReadHash makes the row's hash the hash of the bytes that were parsed.
// The walk hashed the file earlier; if it changed in between, the row would
// otherwise pair new symbols with an old hash and the next incremental pass
// would trust it as unchanged. The change is counted so the run can say so.
func (r *Runner) adoptReadHash(facts *FileFacts, src []byte) {
	sum := fs.HashBytes(src)
	if facts.File.ContentHash != "" && facts.File.ContentHash != sum {
		r.changedDuringIndex.Add(1)
	}
	facts.File.ContentHash = sum
}
```

In `internal/pipeline/pipeline.go`:

1. In `type Runner struct` (line ~343), add:
```go
	// changedDuringIndex counts files whose bytes at read time hashed
	// differently from the walk's hash: edited while the build ran.
	changedDuringIndex atomic.Int64
```
(`sync/atomic` is already imported; check with `grep -n '"sync/atomic"' internal/pipeline/pipeline.go`.)

2. In `type Stats struct`, after `Imports int64`, add:
```go
	// FilesChangedDuringIndex counts files edited between discovery and
	// parse. Each row carries the hash of what was parsed, so the next
	// incremental pass sees a later edit; a non-zero count only says the
	// build raced the editor.
	FilesChangedDuringIndex int64
```

3. Next to `stats.Imports = imports.Load()` (about `:718`), add:
```go
	stats.FilesChangedDuringIndex = r.changedDuringIndex.Load()
```

4. In `processFile`, replace the no-grammar read
```go
			if src, err := os.ReadFile(filepath.Join(r.walker.Root(), filepath.FromSlash(d.Path))); err == nil {
				facts.Content = src
```
with
```go
			if src, ok, err := r.readSource(&facts, d.Path); err == nil && ok {
				r.adoptReadHash(&facts, src)
				facts.Content = src
```
and after that `if` block (still inside the `analyze.Wants || infra.Candidate` branch) leave the rest unchanged.

5. Replace the parse read
```go
	src, err := os.ReadFile(filepath.Join(r.walker.Root(), filepath.FromSlash(d.Path)))
	if err != nil {
		facts.File.ParseStatus = string(parse.StatusFailed)
		facts.File.ParseError = "read: " + err.Error()
		return facts, outcomeFailed
	}
	facts.Content = src
```
with
```go
	src, ok, err := r.readSource(&facts, d.Path)
	if err != nil {
		facts.File.ParseStatus = string(parse.StatusFailed)
		facts.File.ParseError = "read: " + err.Error()
		return facts, outcomeFailed
	}
	if !ok {
		return facts, outcomeSkipped
	}
	r.adoptReadHash(&facts, src)
	facts.Content = src
```

6. Remove the `os` and `path/filepath` imports if `go build` says they are now unused.

7. In `internal/cli/index.go`, where the full build prints its stats summary, add one line when `stats.FilesChangedDuringIndex > 0`:
```go
	if stats.FilesChangedDuringIndex > 0 {
		fmt.Fprintf(g.errOut, "note: %d file(s) changed while indexing; the index holds what was read. Run graphlume index again to pick up later edits.\n", stats.FilesChangedDuringIndex)
	}
```
Find the summary with `grep -n 'stats.FilesIndexed' internal/cli/index.go`. Use the writer the surrounding code uses (`g.errOut` or `cmd.ErrOrStderr()`).

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/pipeline/... ./internal/cli/...`
Expected: PASS. If a parity test (`parity_test.go`, `reresolve_equivalence_test.go`) compares full and incremental `ContentHash`, it now passes for the same reason. Do not edit it.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/pipeline/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/fullread.go internal/pipeline/fullread_test.go internal/pipeline/pipeline.go internal/cli/index.go
git commit -m "index: a full build reads files inside the repository only and records the hash of what it parsed"
```

---

## Task 4: B2 one read per file on a full build

**Depends on:** Task 3.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/acquire/fs/walk.go:57` (`binarySniffLen`);
  - `:85-105` (`Discovered`);
  - `:112-140` (options);
  - `:635-705` (`inspect`);
  - `:748-800` (`hashFileHead`);
  - `internal/cli/index.go:436-450` (the full-build walker);
  - `internal/pipeline/fullread.go` (Task 3).
- Do not touch: the incremental walker at `internal/cli/index.go:215`. Its `Trust` path needs the walk hash.
- Done when: `go test -race ./internal/acquire/fs/... ./internal/pipeline/... ./internal/cli/...` passes.

**Files:**
- Create: `internal/acquire/fs/deferhash_test.go`
- Modify: `internal/acquire/fs/walk.go`, `internal/pipeline/pipeline.go`, `internal/cli/index.go`

**Why:** the full build hashes the whole file during the walk (`hashFileHead`) and then reads it again to parse. With Task 3 the parse read already produces the hash. The walk only needs the head: the NUL sniff for binary files and the language-detection head.

- [ ] **Step 1: Write the failing test**

`internal/acquire/fs/deferhash_test.go`:
```go
package fs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestDeferredHashWalkReadsOnlyTheHead(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.bin"), []byte{'x', 0, 'y'}, 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWalker(root, config.Defaults(), WithDeferredHash())
	if err != nil {
		t.Fatal(err)
	}
	ds, err := w.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]Discovered{}
	for _, d := range ds {
		seen[d.Path] = d
	}
	a := seen["a.go"]
	if a.Skipped || a.ContentHash != "" || !a.HashDeferred {
		t.Fatalf("a.go = %+v, want not skipped, no hash, HashDeferred", a)
	}
	b := seen["b.bin"]
	if !b.Skipped || b.SkipReason != SkipBinary {
		t.Fatalf("b.bin = %+v, want skipped as binary: the head sniff still runs", b)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/acquire/fs/ -run TestDeferredHash`
Expected: FAIL with `undefined: WithDeferredHash`.

- [ ] **Step 3: Implement**

In `internal/acquire/fs/walk.go`:

1. In `Discovered`, after `Unread`, add:
```go
	// HashDeferred is set when the walker ran WithDeferredHash: it read the
	// head only, and ContentHash is empty until the reader hashes the bytes
	// it parsed (pipeline.adoptReadHash). Never set on a skipped file.
	HashDeferred bool `json:"-"`
```
2. In `Walker`, add the field `deferHash bool`.
3. Add the option:
```go
// WithDeferredHash makes the walk read only each file's head: enough for the
// binary sniff and for language detection. The full build hashes the bytes it
// parses instead (one read per file, not two). Never use it with a Trust: an
// empty hash is never trusted, so every file would be re-read.
func WithDeferredHash() Option {
	return func(w *Walker) { w.deferHash = true }
}
```
4. Add the head reader beside `hashFileHead`:
```go
// sniffFileHead is hashFileHead without the hash: it reads at most
// max(binarySniffLen, langdetect.HeadBytes) bytes, reports a NUL in the first
// binarySniffLen, and copies the detection head.
func sniffFileHead(name string, head *[]byte) (binary bool, err error) {
	f, err := os.Open(name) //nolint:gosec // name comes from a walked directory entry
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	n := binarySniffLen
	if langdetect.HeadBytes > n {
		n = langdetect.HeadBytes
	}
	buf := make([]byte, n)
	got, rerr := io.ReadFull(f, buf)
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		return false, rerr
	}
	buf = buf[:got]
	sniff := buf
	if len(sniff) > binarySniffLen {
		sniff = sniff[:binarySniffLen]
	}
	if bytes.IndexByte(sniff, 0) >= 0 {
		return true, nil
	}
	if head != nil {
		take := buf
		if len(take) > langdetect.HeadBytes {
			take = take[:langdetect.HeadBytes]
		}
		*head = append(*head, take...)
	}
	return false, nil
}
```
5. In `inspect`, replace
```go
	sum, binary, err := hashFileHead(full, w.maxFileSize, head)
```
with
```go
	var (
		sum    string
		binary bool
	)
	if w.deferHash {
		binary, err = sniffFileHead(full, head)
	} else {
		sum, binary, err = hashFileHead(full, w.maxFileSize, head)
	}
```
and in the `default:` arm of the switch below it, replace `d.ContentHash = sum` with:
```go
		d.ContentHash = sum
		d.HashDeferred = w.deferHash
```
The size check above `inspect`'s read still uses `info.Size()`, and Task 3's capped read catches growth after it.

In `internal/pipeline/pipeline.go` `processFile`, in the no-grammar branch, the file is read only when `analyze.Wants || infra.Candidate`. A deferred file outside that branch would keep an empty hash. Change the condition to:
```go
		if d.HashDeferred || analyze.Wants(d.Path) || infra.Candidate(d.Path) {
```
and inside it, guard the analysis and infra work so they still run only for the files that want them:
```go
			if src, ok, err := r.readSource(&facts, d.Path); err == nil && ok {
				r.adoptReadHash(&facts, src)
				if analyze.Wants(d.Path) || infra.Candidate(d.Path) {
					facts.Content = src
					if analyze.Wants(d.Path) {
						facts.Analysis = analyze.File(d.Path, src, nil)
					}
					facts.Infra, facts.HasInfra = infra.Parse(d.Path, src)
				}
			}
```

In `internal/cli/index.go` `runIndex` (about line 442), add the option to the full-build walker only:
```go
	walkerOpts = append(walkerOpts, fs.WithDeferredHash())
```

- [ ] **Step 4: Run to verify it passes, and that no stored row lost its hash**

Run: `go test -race ./internal/acquire/fs/... ./internal/pipeline/... ./internal/cli/...`
Expected: PASS. Then add this assertion to `fullread_test.go` and run it:
```go
func TestDeferredHashRowsAreHashedByTheReader(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n", "notes.txt": "hello\n"})
	w, err := fs.NewWalker(root, config.Defaults(), fs.WithDeferredHash())
	if err != nil {
		t.Fatal(err)
	}
	var c collector
	if _, err := NewRunner(w, Options{}).Run(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	for _, p := range c.paths() {
		f, _ := c.byPath(p)
		if f.File.ParseStatus != "skipped" && f.File.ContentHash == "" {
			t.Errorf("%s stored with no hash", p)
		}
	}
}
```
(add `"github.com/satyendrakumarsingh/graphlume/internal/config"` to the imports.)
Run: `go test -race ./internal/pipeline/ -run TestDeferredHash`
Expected: PASS.

- [ ] **Step 5: Vet, lint, benchmark**

Run: `go vet ./... && golangci-lint run ./internal/acquire/fs/... ./internal/pipeline/...`
Then `go test -run=NONE -bench=Walk -benchtime=3x ./internal/acquire/fs/` before and after. Expected: the deferred walk is faster on any benchmark that reads files. Put the numbers in the task report, not the commit message (commit messages are one line).

- [ ] **Step 6: Commit**

```bash
git add internal/acquire/fs/walk.go internal/acquire/fs/deferhash_test.go internal/pipeline/pipeline.go internal/pipeline/fullread_test.go internal/cli/index.go
git commit -m "index: a full build reads each file once instead of twice"
```

---

## Task 5: B3 `workspace.yaml` is read inside the root, capped, and its service paths are checked

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/acquire/workspace/detect.go:44-90`;
  - `internal/security/paths.go:220-265` (`ValidatePath`: accepts a path that does not exist yet);
  - `internal/security/readroot.go:20-70`;
  - `internal/acquire/workspace/detect_test.go:22-50`.
- Do not touch: the polyrepo and monorepo branches of `DetectWorkspace`.
- Done when: `go test -race ./internal/acquire/workspace/... ./internal/cli/...` passes.

**Files:**
- Create: `internal/acquire/workspace/detect_security_test.go`
- Modify: `internal/acquire/workspace/detect.go`

- [ ] **Step 1: Write the failing tests**

`internal/acquire/workspace/detect_security_test.go`:
```go
package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManifest(t *testing.T, root, body string) {
	t.Helper()
	dir := filepath.Join(root, ".graphlume")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceManifestRefusesAServicePathOutsideTheRoot(t *testing.T) {
	for _, p := range []string{"../elsewhere", "/etc", "a/../../b"} {
		root := t.TempDir()
		writeManifest(t, root, "services:\n  - name: ok\n    path: services/ok\n  - name: bad\n    path: "+p+"\n")
		_, err := DetectWorkspace(root)
		if err == nil || !strings.Contains(err.Error(), "bad") {
			t.Errorf("path %q: err = %v, want a refusal naming the service", p, err)
		}
	}
}

func TestWorkspaceManifestRefusesAServiceLinkedOutOfTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	writeManifest(t, root, "services:\n  - name: ok\n    path: services/ok\n  - name: bad\n    path: linked/svc\n")
	if _, err := DetectWorkspace(root); err == nil {
		t.Fatal("a service under a link out of the root was accepted")
	}
}

func TestWorkspaceManifestLargerThanOneMiBIsRefused(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "services:\n"+strings.Repeat("# padding padding padding padding\n", 40_000))
	_, err := DetectWorkspace(root)
	if err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("err = %v, want a refusal naming the 1 MiB limit", err)
	}
}

func TestWorkspaceManifestLinkedOutOfTheRootIsRefused(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeManifest(t, outside, "services:\n  - name: a\n    path: a\n  - name: b\n    path: b\n")
	if err := os.Symlink(filepath.Join(outside, ".graphlume"), filepath.Join(root, ".graphlume")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := DetectWorkspace(root); err == nil {
		t.Fatal("a manifest read through a link out of the root was accepted")
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/acquire/workspace/ -run TestWorkspaceManifest`
Expected: FAIL. All four tests report that `DetectWorkspace` returned no error.

- [ ] **Step 3: Implement**

In `internal/acquire/workspace/detect.go`:

1. Add the imports `"errors"`, `"fmt"`, `"io/fs"` and `"github.com/satyendrakumarsingh/graphlume/internal/security"`. There is no cycle: `security` imports only `internal/errs`.
2. Add, above `DetectWorkspace`:
```go
// maxManifestBytes caps the workspace manifest read. A real manifest is a few
// hundred bytes; the cap only stops a hostile or accidental giant from being
// buffered whole.
const maxManifestBytes = 1 << 20

// readManifest reads .graphlume/workspace.yaml inside root. ok=false with a
// nil error means there is no manifest. A manifest that is a link out of the
// root, not a regular file, or over the cap is an error: falling back to
// guessing would hide that the declared topology was ignored.
func readManifest(absRoot string) (data []byte, ok bool, err error) {
	rel := ".graphlume/" + WorkspaceManifestFileName
	data, _, err = security.ReadFileContained(absRoot, rel, security.WithMaxBytes(maxManifestBytes))
	switch {
	case err == nil:
		return data, true, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case errors.Is(err, security.ErrTooLarge):
		return nil, false, fmt.Errorf("%s is larger than 1 MiB; a workspace manifest lists services and is never that size", rel)
	default:
		return nil, false, fmt.Errorf("read %s: %w", rel, err)
	}
}
```
Check that `ReadFileContained` wraps `fs.ErrNotExist` for a missing file: `grep -n 'ErrNotExist\|KindNotFound' internal/security/readroot.go internal/security/open_*.go`. If it returns a `security` sentinel instead, test for that sentinel.

3. Replace
```go
	if data, err := os.ReadFile(manifestPath); err == nil { //nolint:gosec // G304: a fixed name under the workspace root
```
with
```go
	data, haveManifest, err := readManifest(absRoot)
	if err != nil {
		return nil, err
	}
	if haveManifest {
```
and delete the now-unused `manifestPath` line.

4. Inside the service loop, replace
```go
				svcAbs := filepath.Join(absRoot, p)
```
with
```go
				// A service path is relative to the workspace root and stays
				// inside it, links included. It may name a directory not
				// checked out yet, which ValidatePath allows.
				if _, err := security.ValidatePath(absRoot, filepath.ToSlash(p)); err != nil {
					return nil, fmt.Errorf("workspace.yaml: service %q path %q: %w", name, p, err)
				}
				svcAbs := filepath.Join(absRoot, p)
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/acquire/workspace/... ./internal/cli/...`
Expected: PASS, including `TestDetectExplicitWorkspaceManifest`, whose two service directories do not exist.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/acquire/workspace/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/acquire/workspace/detect.go internal/acquire/workspace/detect_security_test.go
git commit -m "workspace: a manifest or service path that leaves the workspace root is refused, and the manifest is capped at 1 MiB"
```

---

## Task 6: B4 the SCIP cache and pulled indexes live in the user cache directory

**Coordination:** run this after W1's "pulled-proof floor check" task, which also edits `internal/pipeline/compilerpull.go`. If W1 has not landed, rebase this task onto it when it does.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/compilerindex.go:25-32` and `:195-300`;
  - `internal/pipeline/compilerpull.go:20-75` and `:130-145`;
  - `internal/pipeline/compilerrestore.go:80-95`;
  - `internal/pipeline/gotypes.go:75-95`;
  - `internal/cli/scip_pull.go:135-160`;
  - `internal/cli/commands.go:210-230`;
  - `internal/cli/clean.go:427-445` and `:612-640`;
  - `action.yml:95-155`.
- Do not touch: the cache-key recipe (`cacheKeyVersion`), sidecar format, or `internal/observe` (W7).
- Done when: `go test -race ./internal/pipeline/... ./internal/cli/...` passes, and `grep -rn 'CompilerIndexDir\|PulledIndexDir' internal cmd --include='*.go'` shows no use that joins them under a repository root.

**Why:** a repository can commit `.graphlume/scip/<slug>.scip` plus a matching `.key` sidecar. A clone then imports those files as compiler proof (`exact` edges) without any indexer running. The cache must sit where a clone cannot write it.

**Files:**
- Create: `internal/pipeline/scipcache.go`, `internal/pipeline/scipcache_test.go`
- Modify: `internal/pipeline/compilerindex.go`, `compilerpull.go`, `compilerrestore.go`, `gotypes.go`; `internal/cli/scip_pull.go`, `commands.go`, `clean.go`; `action.yml`; `docs/USER_GUIDE.md` (the section that mentions `.graphlume/scip`, found with `grep -n 'graphlume/scip' docs/*.md`)

- [ ] **Step 1: Write the failing tests**

`internal/pipeline/scipcache_test.go`:
```go
package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	t.Setenv(SCIPCacheEnv, "")
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache directory:", err)
	}
	return base
}

func TestCompilerCacheDirIsOutsideTheRepository(t *testing.T) {
	base := isolateCache(t)
	root := t.TempDir()
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dir, root) {
		t.Fatalf("cache %s is inside the repository %s: a clone could plant proof", dir, root)
	}
	if !strings.HasPrefix(dir, filepath.Join(base, "graphlume", "scip")) {
		t.Fatalf("cache %s is not under the user cache directory %s", dir, base)
	}
	other, err := CompilerCacheDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if other == dir {
		t.Fatal("two repositories share one cache directory")
	}
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(pulled) != dir {
		t.Fatalf("pulled dir %s is not inside the cache %s", pulled, dir)
	}
}

func TestCompilerCacheDirOverrideMustBeAbsolute(t *testing.T) {
	isolateCache(t)
	want := t.TempDir()
	t.Setenv(SCIPCacheEnv, want)
	got, err := CompilerCacheDir(t.TempDir())
	if err != nil || got != want {
		t.Fatalf("CompilerCacheDir = %q, %v; want the override %q", got, err, want)
	}
	t.Setenv(SCIPCacheEnv, "relative/dir")
	if _, err := CompilerCacheDir(t.TempDir()); err == nil {
		t.Fatal("a relative override was accepted; it would resolve inside whatever directory the process runs in")
	}
}

// TestAPlantedInRepoIndexIsNotRestored: the old location under the
// repository is never read.
func TestAPlantedInRepoIndexIsNotRestored(t *testing.T) {
	isolateCache(t)
	root := t.TempDir()
	planted := filepath.Join(root, ".graphlume", "scip")
	if err := os.MkdirAll(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planted, "go-root.key"), []byte(`{"files":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if dir == planted {
		t.Fatal("the cache directory is the in-repository one")
	}
}
```

Add to `internal/cli/clean_test.go` (create the file if it does not exist, `package cli`):
```go
func TestCleanRemovesTheCompilerCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("GRAPHLUME_SCIP_CACHE_DIR", "")
	root := t.TempDir()
	dir, err := pipeline.CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanCurrentProject(root, home, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the compiler cache %s survived clean (stat err %v)", dir, err)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/pipeline/ -run 'CompilerCacheDir|PlantedInRepo' && go test ./internal/cli/ -run TestCleanRemovesTheCompilerCache`
Expected: FAIL with `undefined: CompilerCacheDir` and `undefined: SCIPCacheEnv`.

- [ ] **Step 3: Implement**

`internal/pipeline/scipcache.go`:
```go
package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// SCIPCacheEnv overrides where compiler indexes are cached. It must be an
// absolute path. The GitHub Action sets it to a directory inside the
// workspace so the upload step can find the indexes. It is an environment
// variable, set by the user or the CI author, never by the repository, so it
// cannot be used to plant proof.
const SCIPCacheEnv = "GRAPHLUME_SCIP_CACHE_DIR"

// compilerCacheBase is <user cache dir>/graphlume/scip.
func compilerCacheBase() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate the user cache directory for compiler indexes: %w", err)
	}
	return filepath.Join(base, "graphlume", "scip"), nil
}

// CompilerCacheBase is the directory every repository's compiler cache sits
// under, for `graphlume clean --global`. It ignores SCIPCacheEnv: an override
// is the caller's directory, not graphlume's to delete wholesale.
func CompilerCacheBase() (string, error) { return compilerCacheBase() }

// CompilerCacheDir is where the compiler indexes for the repository at root
// are cached and kept: <user cache dir>/graphlume/scip/<key>, where key is
// the first 16 hex digits of the sha256 of the resolved root.
//
// It used to be <root>/.graphlume/scip. A repository could commit an index
// and a matching sidecar there, and a clone imported them as compiler proof
// without running any indexer. A directory the clone cannot write closes that.
func CompilerCacheDir(root string) (string, error) {
	if o := os.Getenv(SCIPCacheEnv); o != "" {
		if !filepath.IsAbs(o) {
			return "", fmt.Errorf("%s=%q must be an absolute path", SCIPCacheEnv, o)
		}
		return filepath.Clean(o), nil
	}
	base, err := compilerCacheBase()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(base, hex.EncodeToString(sum[:])[:16]), nil
}

// PulledCacheDir is where `graphlume scip pull` puts downloaded indexes for
// the repository at root.
func PulledCacheDir(root string) (string, error) {
	dir, err := CompilerCacheDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pulled"), nil
}
```

Then replace each in-repository join. Each function already returns an error or an outcome with an `Err`/`Reason` field; propagate the error in the same way the function's neighbours do.

| Site | Old | New |
|---|---|---|
| `compilerindex.go:202` | `dir := filepath.Join(opts.Root, filepath.FromSlash(CompilerIndexDir))` | `dir, err := CompilerCacheDir(opts.Root)`; on error `out.Err = err; return out` |
| `compilerindex.go:291` | `cs.Output = filepath.ToSlash(filepath.Join(CompilerIndexDir, slugOf(s.Project)+".scip"))` | `cs.Output = filepath.Join(dir, slugOf(s.Project)+".scip")` (absolute now; `cs.Output` is only displayed) |
| `compilerrestore.go:87` | `dir := filepath.Join(root, filepath.FromSlash(CompilerIndexDir))` | `dir, err := CompilerCacheDir(root)`; on error `return out` |
| `gotypes.go:81` | `dir := filepath.Join(opts.Root, filepath.FromSlash(CompilerIndexDir))` | `dir, derr := CompilerCacheDir(opts.Root)`, and guard the `MkdirAll` with `if derr == nil` |
| `compilerpull.go:69` | `dir := filepath.Join(root, filepath.FromSlash(PulledIndexDir))` | `dir, err := PulledCacheDir(root)`; on error `return nil` |
| `compilerpull.go:140` | `pulledKey := filepath.Join(root, filepath.FromSlash(PulledIndexDir), slugOf(p)+".key")` | `pulledDir, err := PulledCacheDir(root)`; on error `return false`; `pulledKey := filepath.Join(pulledDir, slugOf(p)+".key")` |
| `cli/scip_pull.go:145` | `pulled := filepath.Join(root, filepath.FromSlash(pipeline.PulledIndexDir))` | `pulled, err := pipeline.PulledCacheDir(root)`; `if err != nil { return err }` |
| `cli/commands.go:220` | `gtPath := filepath.Join(filepath.Dir(g.DBPath()), "scip", "gotypes.json")` | `cacheDir, _ := pipeline.CompilerCacheDir(g.cfg.RepoRoot)` and `gtPath := filepath.Join(cacheDir, "gotypes.json")` (use the root variable the surrounding function uses) |

Every `os.MkdirAll` on these directories uses mode `0o700`. Change the `0o750` at `gotypes.go:82` to `0o700`.

Delete `CompilerIndexDir` and `PulledIndexDir`. If anything else still uses them, `go build ./...` names it; replace it the same way. Update the doc comments that say the cache is "under the repository root".

In `internal/cli/clean.go`:
- In `cleanCurrentProject`, after the `IndexDir` loop, add:
```go
	if dir, err := pipeline.CompilerCacheDir(root); err == nil {
		if _, err := os.Stat(dir); err == nil {
			if !dryRun {
				if err := os.RemoveAll(dir); err != nil {
					return actions, fmt.Errorf("remove %s: %w", dir, err)
				}
			}
			actions = append(actions, "Removed the compiler index cache "+dir)
		}
	}
```
- In `cleanGlobalState`, after the registry loop, add the same block with `pipeline.CompilerCacheBase()` and the message `"Removed every compiler index cache "+dir`.

In `action.yml`, on the "Index and Resolve Code Graph" step (around line 95), add:
```yaml
      env:
        # The upload step below reads the compiler indexes from the workspace;
        # graphlume keeps them in the user cache directory unless told
        # otherwise.
        GRAPHLUME_SCIP_CACHE_DIR: ${{ github.workspace }}/.graphlume/scip
```
If that step already has an `env:` block, add the key to it. Leave the upload paths at `:145-151` unchanged. Apply the same `env` to any other step that runs `graphlume resolve`, `graphlume index` or `graphlume scip`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/pipeline/... ./internal/cli/...`
Expected: PASS. Tests that wrote fixtures under `<root>/.graphlume/scip` (`compilerrestore_test.go`, `compilerpull_test.go`, `compilerindex_test.go`) now fail because nothing reads there. In each such test, set `t.Setenv(SCIPCacheEnv, filepath.Join(root, ".graphlume", "scip"))` at the top: one line per test, so the fixtures stay where they are. Report how many tests needed it.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/pipeline/... ./internal/cli/...` and `actionlint action.yml` if `actionlint` is installed.
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/scipcache.go internal/pipeline/scipcache_test.go internal/pipeline/compilerindex.go internal/pipeline/compilerpull.go internal/pipeline/compilerrestore.go internal/pipeline/gotypes.go internal/pipeline/*_test.go internal/cli/scip_pull.go internal/cli/commands.go internal/cli/clean.go internal/cli/clean_test.go action.yml docs/USER_GUIDE.md
git commit -m "resolve: compiler indexes are cached in the user cache directory, so a cloned repository cannot plant compiler proof"
```

---

## Task 7: B5 build consent is per language, and `Executor.Run` refuses a build nobody agreed to

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/enrich.go:240-255` (the bug: `opts.AllowBuild || cfg.RepoBuildAllowed("java")` is passed as consent for every language);
  - `internal/indexer/orchestrate.go:155-200` (`Plan`, `Options`), `:345-370` (`NewPlanWith`), `:505-570` (the C++, Rust, C# and Java gates), `:780-800` (the `Executor` built by `Execute`);
  - `internal/indexer/run.go:55-85` (`Executor`), `:100-125` (`Run`), `:360-375` (Rust), `:1167` (`kindFor`);
  - `internal/config/config.go:1268-1290` (`RepoBuildAllowed`);
  - `internal/indexer/helper_test.go:24-60` (`newFakeRunner`, `calls`);
  - `internal/pipeline/compilerindex.go:170-180` and `:290-300`.
- Do not touch: the 44 test sites that set `AllowRepoBuild:` (Correction 4). The bool stays; this task adds a per-language rule next to it.
- Done when: `go test -race ./internal/indexer/... ./internal/pipeline/... ./internal/cli/...` passes.

**Files:**
- Create: `internal/indexer/consent.go`, `internal/indexer/consent_test.go`, `internal/cli/enrich_consent_test.go`
- Modify: `internal/indexer/run.go`, `internal/indexer/orchestrate.go`, `internal/pipeline/compilerindex.go`, `internal/cli/enrich.go`

- [ ] **Step 1: Write the failing tests**

`internal/indexer/consent_test.go`:
```go
package indexer

import (
	"context"
	"errors"
	"testing"
)

// TestRunRefusesABuildNobodyAgreedTo: the plan gates C++, C# and native Java
// on consent, but Run is the step that executes. It checks again, so a plan
// assembled by any other route (a test, a future caller, a stale plan) cannot
// run a repository's build.
func TestRunRefusesABuildNobodyAgreedTo(t *testing.T) {
	for _, lang := range []Language{LangCPP, LangCSharp, LangJava} {
		fr := newFakeRunner("scip-clang", "scip-dotnet", "scip-java", "mvn", "java")
		e := &Executor{Runner: fr, RunnerKind: RunnerNative}
		_, err := e.Run(context.Background(), Installed{Path: "/usr/bin/true"}, Project{Language: lang, Dir: "."}, t.TempDir(), t.TempDir())
		if !errors.Is(err, ErrRepoBuildNotAllowed) {
			t.Errorf("%s: err = %v, want ErrRepoBuildNotAllowed", lang, err)
		}
		if n := len(fr.calls()); n != 0 {
			t.Errorf("%s: %d command(s) ran without consent", lang, n)
		}
	}
}

func TestRunConsentIsPerLanguage(t *testing.T) {
	e := &Executor{BuildAllowedFor: func(l Language) bool { return l == LangJava }}
	if !e.buildAllowed(LangJava) {
		t.Error("Java consent was not honoured")
	}
	if e.buildAllowed(LangCPP) || e.buildAllowed(LangCSharp) || e.buildAllowed(LangRust) {
		t.Error("consent to Java's build was taken as consent to another language's")
	}
	e = &Executor{AllowRepoBuild: true}
	if !e.buildAllowed(LangCPP) {
		t.Error("--allow-repo-build no longer covers every language")
	}
}

func TestDockerJavaNeedsNoConsent(t *testing.T) {
	e := &Executor{RunnerKind: RunnerDocker}
	if needsBuildConsent(LangJava, e.kindFor(LangJava)) {
		t.Error("Java in a container runs no build on the host; it must not need consent")
	}
	if needsBuildConsent(LangGo, RunnerNative) || needsBuildConsent(LangRust, RunnerNative) {
		t.Error("Go and Rust (safe mode) run nothing the repository wrote")
	}
}
```

Add to `internal/indexer/consent_test.go` a plan-level test as well:
```go
func TestPlanUsesEachLanguagesOwnConsent(t *testing.T) {
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.IndexerRepoBuilds = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"java"}}}
	got := buildConsentFrom(cfg)
	if !got[LangJava] || got[LangCPP] || got[LangCSharp] || got[LangRust] {
		t.Fatalf("buildConsentFrom = %v, want java only", got)
	}
}
```
(import `"github.com/satyendrakumarsingh/graphlume/internal/config"`; use the real element type of `cfg.IndexerRepoBuilds`, found with `grep -n 'IndexerRepoBuilds' internal/config/config.go`.)

`internal/cli/enrich_consent_test.go`:
```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnrichDoesNotTreatJavaConsentAsEveryLanguages: enrich passed
// cfg.RepoBuildAllowed("java") as the blanket AllowRepoBuild, so agreeing to
// Maven also ran compile_commands.json and MSBuild.
func TestEnrichDoesNotTreatJavaConsentAsEveryLanguages(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("enrich.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), `RepoBuildAllowed("java")`) {
		t.Fatal(`enrich.go still passes RepoBuildAllowed("java") as consent for every language`)
	}
}
```
This is a guard test, not a behaviour test. The behaviour is covered by the indexer tests above, which are where the consent is now decided.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/indexer/ -run 'Consent|RefusesABuild|DockerJava' ; go test ./internal/cli/ -run TestEnrichDoesNotTreatJavaConsent`
Expected: FAIL with `undefined: ErrRepoBuildNotAllowed`, `undefined: needsBuildConsent`, and the enrich guard failing.

- [ ] **Step 3: Implement**

`internal/indexer/consent.go`:
```go
package indexer

import (
	"errors"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// ErrRepoBuildNotAllowed is returned by Executor.Run for an indexer that would
// run the repository's own build when nobody agreed to it.
var ErrRepoBuildNotAllowed = errors.New("indexer: running this repository's build was not agreed to")

// consentLanguages are the languages whose indexer can execute code the
// repository chooses: compile_commands.json (C++), MSBuild targets and NuGet
// restore (C#), Maven or Gradle (Java), and build scripts and proc macros
// (Rust, which otherwise runs in a safe mode).
var consentLanguages = []Language{LangCPP, LangCSharp, LangJava, LangRust}

// needsBuildConsent reports whether running lang's indexer under runner
// executes repository code and so must have consent. Rust is not listed: it
// runs with build scripts and macros off unless consent is given.
func needsBuildConsent(lang Language, runner string) bool {
	switch lang {
	case LangCPP, LangCSharp:
		return true
	case LangJava:
		return runner != RunnerDocker
	default:
		return false
	}
}

// buildConsentFrom is the per-language consent the user config records for
// cfg.RepoRoot (accuracy.indexers.repo_builds). RepoBuildAllowed already
// applies the restrictions, so a forbidden build is false here.
func buildConsentFrom(cfg config.Config) map[Language]bool {
	out := make(map[Language]bool, len(consentLanguages))
	for _, l := range consentLanguages {
		if cfg.RepoBuildAllowed(string(l)) {
			out[l] = true
		}
	}
	return out
}

// buildAllowed is the effective consent for lang: the blanket
// --allow-repo-build (already filtered by the restrictions when the Executor
// was built), or this language's own recorded agreement.
func (e *Executor) buildAllowed(lang Language) bool {
	if e.AllowRepoBuild {
		return true
	}
	return e.BuildAllowedFor != nil && e.BuildAllowedFor(lang)
}
```

In `internal/indexer/run.go`:
1. In `Executor`, after `AllowRepoBuild bool`, add:
```go
	// BuildAllowedFor is the per-language consent recorded in the user
	// config (accuracy.indexers.repo_builds). Consent to Java's build is not
	// consent to C++'s. Nil means none recorded.
	BuildAllowedFor func(Language) bool
```
2. In `Run`, directly after the `sanitizeRel` error check, add:
```go
	// The plan already gates these, but Run is what executes, so it checks
	// again and fails closed: no route to Run can start a build nobody agreed
	// to.
	if needsBuildConsent(p.Language, e.kindFor(p.Language)) && !e.buildAllowed(p.Language) {
		return Execution{}, errs.Wrap(errs.KindInvalid, "indexer.Run",
			fmt.Errorf("%w: %s", ErrRepoBuildNotAllowed, p.Language))
	}
```
(add `"fmt"` if missing).
3. At the Rust branch (about `:366`), replace `if !e.AllowRepoBuild {` with `if !e.buildAllowed(LangRust) {`.

In `internal/indexer/orchestrate.go`:
1. In `Plan`, add:
```go
	// BuildConsent is the per-language consent from the user config, so
	// Execute honours what the plan was computed under.
	BuildConsent map[Language]bool
```
2. In `NewPlanWith`, in the `plan := Plan{...}` literal, add `BuildConsent: buildConsentFrom(cfg),`.
3. Add a helper and use it at the four gates:
```go
// allowedFor is the plan-time consent for lang.
func allowedFor(plan Plan, opts Options, lang Language) bool {
	return opts.AllowRepoBuild || plan.BuildConsent[lang]
}
```
   - C++ (`:516`): `if p.Language == LangCPP && !allowedFor(plan, opts, LangCPP) {` and set `step.NeedsBuildConsent = true` before `return step`.
   - Rust (`:533`): `step.Notes = rustNotes(plan.RepoRoot, p, allowedFor(plan, opts, LangRust))`.
   - C# (`:536`): `if p.Language == LangCSharp && !allowedFor(plan, opts, LangCSharp) {` and set `step.NeedsBuildConsent = true`.
   - Java (`:559`): replace `!opts.AllowRepoBuild && !cfg.RepoBuildAllowed(string(LangJava))` with `!allowedFor(plan, opts, LangJava)`.
   - Change the C++ and C# reasons from "re-run with --allow-repo-build" to "`graphlume init` asks once for this repository, or re-run with --allow-repo-build".
4. In `Execute`, in the `exec := &Executor{...}` literal (`:790`), add:
```go
		BuildAllowedFor:     func(l Language) bool { return plan.BuildConsent[l] },
```

In `internal/pipeline/compilerindex.go:293`, replace `!opts.AllowRepoBuild` with `!opts.AllowRepoBuild && !cfg.RepoBuildAllowed(string(indexer.LangRust))`. Use the config variable the function already has in scope.

In `internal/cli/enrich.go:247`, replace `AllowRepoBuild: opts.AllowBuild || cfg.RepoBuildAllowed("java"),` with `AllowRepoBuild: opts.AllowBuild,`. The per-language consent now reaches the indexer through `cfg` (step 2 above).

Check that `guidedSetup` already offers consent for C++ and C# now that those steps set `NeedsBuildConsent`. Read `internal/cli/indexer_setup.go:255-330` (`decide`, `ask`) and `internal/indexer/guide.go:220-235`. If the wording in `guide.go` names Java only, make it name `step.Project.Language`. Report what you changed.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/indexer/... ./internal/pipeline/... ./internal/cli/...`
Expected: PASS. A C++ or C# test that asserted the old reason string ("re-run with --allow-repo-build") needs its expectation updated to the new wording. Search with `grep -rn 're-run with --allow-repo-build' internal --include='*_test.go'`.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/indexer/... ./internal/pipeline/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/indexer/consent.go internal/indexer/consent_test.go internal/indexer/run.go internal/indexer/orchestrate.go internal/indexer/guide.go internal/pipeline/compilerindex.go internal/cli/enrich.go internal/cli/enrich_consent_test.go
git commit -m "indexers: agreeing to one language's build no longer runs another's, and an indexer never runs a build nobody agreed to"
```

---

## Task 8: B5 a `[c] CI-only` answer to the build question

**Depends on:** Task 7 (C++ and C# steps now carry `NeedsBuildConsent`, so they reach this question).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/indexer_setup.go:108-130` (`guidedSetup`), `:255-360` (`decide`, `ask`, `readLine`), `:390-420` (`offer`), `:455-470` (`carryOut` for `SetupBuildConsent`);
  - `internal/config/declined.go:225-275` (`AllowRepoBuild`, `readUserConfigFile`);
  - `internal/config/config.go:328-345` (`accuracy.indexers` in the user config), `:600-610`, `:1030-1040`, `:1260-1290`;
  - `internal/indexer/orchestrate.go:555-570` (Java gate);
  - `internal/cli/firstrun_test.go:400-440` (the consent test this one copies).
- Do not touch: `ask`'s y/n behaviour for every other question.
- Done when: `go test -race ./internal/config/... ./internal/indexer/... ./internal/cli/...` passes.

**Behaviour:** the build question for C++, C# or native Java offers `[y/N/c]`. `c` means "never run this build on my machine; CI builds it and I pull the result". The answer:
- is recorded in the user config under `accuracy.indexers.ci_proved` (same shape as `repo_builds`), so it is not asked again;
- prints a GitHub Actions snippet that builds and uploads the compiler index;
- makes later plans report the step as blocked with reason "proved in CI: run `graphlume scip pull` after CI has run", without `NeedsBuildConsent`, so the question is not asked again.

**Files:**
- Create: `internal/config/ciproved.go`, `internal/config/ciproved_test.go`, `internal/cli/indexer_setup_ci_test.go`
- Modify: `internal/config/config.go`, `internal/config/declined.go`, `internal/cli/indexer_setup.go`, `internal/indexer/orchestrate.go`, `internal/indexer/consent.go`

- [ ] **Step 1: Write the failing tests**

`internal/config/ciproved_test.go`:
```go
package config

import (
	"path/filepath"
	"testing"
)

func TestCIProvedIsRecordedPerRepositoryAndLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	root := t.TempDir()
	if err := RecordCIProved(path, root, "java"); err != nil {
		t.Fatal(err)
	}
	if err := RecordCIProved(path, root, "java"); err != nil {
		t.Fatal(err)
	}
	uc, err := readUserConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(uc.Accuracy.Indexers.CIProved); n != 1 {
		t.Fatalf("%d entries after recording twice, want 1", n)
	}
	cfg := Config{RepoRoot: root, IndexerCIProved: uc.Accuracy.Indexers.CIProved}
	if !cfg.CIProved("java") || cfg.CIProved("cpp") {
		t.Fatalf("CIProved(java)=%v CIProved(cpp)=%v, want true and false", cfg.CIProved("java"), cfg.CIProved("cpp"))
	}
	if (Config{RepoRoot: t.TempDir(), IndexerCIProved: cfg.IndexerCIProved}).CIProved("java") {
		t.Fatal("another repository inherited the answer")
	}
}
```

`internal/cli/indexer_setup_ci_test.go`:
```go
package cli

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestBuildQuestionAcceptsCIOnly(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	var installed []indexer.Install
	prev := setupProvision
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		installed = append(installed, ins...)
		return nil, nil
	}
	t.Cleanup(func() { setupProvision = prev })

	pin, _ := indexer.PinFor(indexer.LangJava)
	it := indexer.SetupItem{
		Key: "build:java:.", Kind: indexer.SetupBuildConsent, Language: "Java", Question: "Index Java?",
		Install: &indexer.Install{Indexer: pin.Indexer, Language: indexer.LangJava, Pin: pin},
	}
	var out lockedBuffer
	g := &Global{cfg: config.Config{RepoRoot: root}}
	s := &guidedSetup{ctx: context.Background(), g: g, cfg: g.cfg, out: &out, configPath: cfgPath,
		in: bufio.NewReader(strings.NewReader("c\n")), interactive: true,
		declined: map[string]bool{}, present: map[string]bool{}}
	s.offer(it)

	if len(installed) != 0 {
		t.Fatalf("a CI-only answer installed %+v locally", installed)
	}
	if g.cfg.RepoBuildAllowed("java") {
		t.Fatal("a CI-only answer was recorded as consent to build here")
	}
	if !g.cfg.CIProved("java") {
		t.Fatal("this run's configuration does not carry the CI-only answer")
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(b), "ci_proved") {
		t.Fatalf("the answer is not in the user config (%v):\n%s", err, b)
	}
	for _, want := range []string{"[y/N/c]", "upload-scip: true", "graphlume scip pull"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
```

Add to `internal/indexer/consent_test.go`:
```go
func TestCIProvedLanguageIsNotAskedAgain(t *testing.T) {
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.IndexerCIProved = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"cpp"}}}
	got := ciProvedFrom(cfg)
	if !got[LangCPP] || got[LangJava] {
		t.Fatalf("ciProvedFrom = %v, want cpp only", got)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/config/ -run CIProved; go test ./internal/cli/ -run TestBuildQuestionAcceptsCIOnly; go test ./internal/indexer/ -run CIProved`
Expected: FAIL with `undefined: RecordCIProved`, `undefined: CIProved`/`IndexerCIProved`, `undefined: ciProvedFrom`.

- [ ] **Step 3: Implement**

In `internal/config/config.go`:
- In the user-config `accuracy.indexers` struct (`:337`), after `RepoBuilds`, add:
```go
			// CIProved records the repositories and languages whose build the
			// user answered "CI only": never run here, pulled from CI with
			// `graphlume scip pull`. USER CONFIG ONLY, like RepoBuilds.
			CIProved []RepoBuild `yaml:"ci_proved"`
```
- In `Config`, after `IndexerRepoBuilds`, add `IndexerCIProved []RepoBuild // accuracy.indexers.ci_proved`.
- At `:1035`, after the `IndexerRepoBuilds` copy, add `cfg.IndexerCIProved = append([]RepoBuild(nil), uc.Accuracy.Indexers.CIProved...)`.

`internal/config/ciproved.go`:
```go
package config

import "strings"

// CIProved reports whether the user answered "CI only" for lang's build in
// this repository (accuracy.indexers.ci_proved).
func (c Config) CIProved(lang string) bool {
	root := canonicalDir(c.RepoRoot)
	if root == "" {
		return false
	}
	for _, rb := range c.IndexerCIProved {
		if canonicalDir(rb.Path) != root {
			continue
		}
		for _, l := range rb.Languages {
			if strings.EqualFold(strings.TrimSpace(l), lang) {
				return true
			}
		}
	}
	return false
}

// RecordCIProved records in the user config at path that lang's build for the
// repository at root is proved in CI, not here. Recording it twice is a no-op.
func RecordCIProved(path, root, lang string) error {
	if uc, err := readUserConfigFile(path); err == nil {
		if (Config{RepoRoot: root, IndexerCIProved: uc.Accuracy.Indexers.CIProved}).CIProved(lang) {
			return nil
		}
	}
	return appendRepoLanguage(path, []string{"accuracy", "indexers", "ci_proved"}, root, lang)
}
```

In `internal/config/declined.go`, move the body of `AllowRepoBuild` after its early-return check into:
```go
// appendRepoLanguage appends {path: root, languages: [lang]} to the sequence
// at keys in the user config at path.
func appendRepoLanguage(path string, keys []string, root, lang string) error {
	doc, err := readUserDoc(path)
	if err != nil {
		return err
	}
	seq := ensureSeq(doc, keys)
	entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "path"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: root},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "languages"},
		{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: lang},
		}},
	}}
	seq.Content = append(seq.Content, entry)
	return writeUserDoc(path, doc)
}
```
and make `AllowRepoBuild` end with `return appendRepoLanguage(path, []string{"accuracy", "indexers", "repo_builds"}, root, lang)`.

In `internal/indexer/consent.go`, add:
```go
// ciProvedFrom is the set of languages the user answered "CI only" for in
// cfg.RepoRoot.
func ciProvedFrom(cfg config.Config) map[Language]bool {
	out := map[Language]bool{}
	for _, l := range consentLanguages {
		if cfg.CIProved(string(l)) {
			out[l] = true
		}
	}
	return out
}
```

In `internal/indexer/orchestrate.go`:
- Add `CIProved map[Language]bool` to `Plan` and `CIProved: ciProvedFrom(cfg),` to the literal in `NewPlanWith`.
- In `planStep`, directly before the C++ gate (`:516`), add:
```go
	if plan.CIProved[p.Language] && needsBuildConsent(p.Language, plan.RunnerFor(p.Language)) && !allowedFor(plan, opts, p.Language) {
		// The user chose to build this only in CI. Not a question to ask
		// again: say where the proof comes from.
		step.Blocked = true
		step.Reason = "proved in CI: run `graphlume scip pull` after CI has run to import the compiler index"
		return step
	}
```

In `internal/cli/indexer_setup.go`:
1. Add a three-way answer used only for `SetupBuildConsent` when interactive. In `decide`, replace the `if s.interactive {` block with:
```go
	if s.interactive {
		if it.Kind == indexer.SetupBuildConsent {
			ans, answered := s.askConsent(it.Question)
			switch {
			case ans == consentCI:
				s.recordCIOnly(it)
				return false
			case ans == consentNo && answered:
				s.remember(it.Key)
			}
			return ans == consentYes
		}
		ok, answered := s.ask(it.Question, it.DefaultYes)
		if !ok && answered {
			s.remember(it.Key)
		}
		return ok
	}
```
2. Add:
```go
type consentAnswer int

const (
	consentNo consentAnswer = iota
	consentYes
	consentCI
)

// askConsent is ask with a third answer: c, build this only in CI.
func (s *guidedSetup) askConsent(q string) (consentAnswer, bool) {
	for {
		s.printf("  ? %s [y/N/c] ", q)
		line, err := s.readLine()
		if s.ctx.Err() != nil {
			s.printf("\n  Stopped. Nothing else was installed.\n")
			s.interactive = false
			return consentNo, false
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if err != nil && ans == "" {
			s.printf("\n")
			s.interactive = false
			return consentNo, false
		}
		switch ans {
		case "", "n", "no":
			return consentNo, true
		case "y", "yes":
			return consentYes, true
		case "c", "ci":
			return consentCI, true
		}
		s.printf("  Please answer y, n or c (build it in CI only).\n")
	}
}

// ciSnippet is the workflow that builds and uploads the compiler index.
const ciSnippet = `    - uses: sutrakam/graphlume@v1
      with:
        upload-scip: true`

// recordCIOnly remembers a "CI only" answer and says how to get the proof.
func (s *guidedSetup) recordCIOnly(it indexer.SetupItem) {
	if it.Install == nil {
		return
	}
	lang := string(it.Install.Language)
	if s.configPath != "" {
		if err := config.RecordCIProved(s.configPath, s.cfg.RepoRoot, lang); err != nil {
			s.printf("    Could not record the answer in %s: %v\n", s.configPath, err)
		}
	}
	rb := config.RepoBuild{Path: s.cfg.RepoRoot, Languages: []string{lang}}
	s.cfg.IndexerCIProved = append(s.cfg.IndexerCIProved, rb)
	s.g.cfg.IndexerCIProved = append(s.g.cfg.IndexerCIProved, rb)
	s.printf("    %s is never built on this machine. Add this to a workflow that runs on push:\n\n%s\n\n", it.Language, ciSnippet)
	s.printf("    Then run graphlume scip pull to import the compiler index CI built.\n")
}
```
Check the Action's real `uses:` path in `README.md` (`grep -n 'uses: .*graphlume' README.md docs/*.md | head -3`) and use that string in `ciSnippet`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/config/... ./internal/indexer/... ./internal/cli/...`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/config/... ./internal/indexer/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/config/ciproved.go internal/config/ciproved_test.go internal/config/config.go internal/config/declined.go internal/indexer/consent.go internal/indexer/consent_test.go internal/indexer/orchestrate.go internal/cli/indexer_setup.go internal/cli/indexer_setup_ci_test.go
git commit -m "init: the build question accepts c, build in CI only, and prints the workflow that does it"
```

---

## Task 9: B6 the reused token file must be the user's own, private, and not a link

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/serve_http.go:95-115` (`resolveTokenOrReuse`), `:270-282` (`writeTokenFile`);
  - `internal/cli/serve_http_test.go:290-320`;
  - `internal/security/sddl.go` (whole file: `checkSDDL`, `sddlParts`, `sddlACEs`, `sddlRights`, `adminSID`);
  - `internal/security/policyfile_unix.go:40-58` (`tightUnix`);
  - `internal/security/policyfile_windows.go:25-36`.
- Do not touch: `checkSDDL` (the policy-file rule) and the token generation.
- Done when: `go test -race ./internal/security/... ./internal/cli/...` passes and `GOOS=windows go vet ./internal/security/ ./internal/cli/` is clean.

**Files:**
- Create: `internal/security/secretfile.go`, `internal/security/secretfile_unix.go`, `internal/security/secretfile_windows.go`, `internal/security/secretfile_test.go`, `internal/security/secretfile_unix_test.go`
- Modify: `internal/cli/serve_http.go`, `internal/cli/serve_http_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/security/secretfile_test.go` (runs on every OS; the SDDL rule is string work):
```go
package security

import (
	"strings"
	"testing"
)

const me = "S-1-5-21-1-2-3-1001"

func TestCheckSecretSDDL(t *testing.T) {
	cases := []struct {
		name, sddl, wantErr string
	}{
		{"owner only", "O:" + me + "D:P(A;;FA;;;" + me + ")", ""},
		{"owner plus system and admins", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;;FA;;;SY)(A;;FA;;;BA)", ""},
		{"someone else owns it", "O:S-1-5-21-9-9-9-500D:P(A;;FA;;;" + me + ")", "owned by"},
		{"users can read it", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;;FR;;;BU)", "BU may read it"},
		{"everyone can read it", "O:" + me + "D:(A;;0x1;;;WD)", "WD may read it"},
		{"no DACL", "O:" + me, "no access list"},
		{"inherit-only entry is ignored", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;IO;FR;;;BU)", ""},
	}
	for _, c := range cases {
		err := checkSecretSDDL(c.sddl, me)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.wantErr)
		}
	}
}
```

`internal/security/secretfile_unix_test.go`:
```go
//go:build unix

package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckSecretFileUnix(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "token")
	if err := os.WriteFile(good, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(good); err != nil {
		t.Fatalf("a 0600 file of mine was refused: %v", err)
	}

	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(loose); err == nil || !strings.Contains(err.Error(), "0644") {
		t.Fatalf("a group/world-readable token was accepted: %v", err)
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(link); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("a symbolic link was accepted: %v", err)
	}

	if err := CheckSecretFile(dir); err == nil {
		t.Fatal("a directory was accepted")
	}
}
```

Add to `internal/cli/serve_http_test.go`:
```go
func TestReusedTokenFileMustBePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mode bits; the Windows rule is TestCheckSecretSDDL")
	}
	t.Setenv(mcpTokenEnv, "")
	tokenPath := filepath.Join(t.TempDir(), "mcp.token")
	if err := os.WriteFile(tokenPath, []byte(strings.Repeat("a", minTokenLen)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := resolveTokenOrReuse(tokenPath, true)
	if err == nil || !strings.Contains(err.Error(), tokenPath) {
		t.Fatalf("a world-readable token file was reused: err = %v", err)
	}
}

func TestWriteTokenFileReplacesALinkInsteadOfFollowingIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(dir, "mcp.token")
	if err := os.Symlink(victim, tokenPath); err != nil {
		t.Fatal(err)
	}
	if err := writeTokenFile(tokenPath, strings.Repeat("b", minTokenLen)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("the token was written through the link into %s: %q", victim, b)
	}
	fi, err := os.Lstat(tokenPath)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file is %v (%v), want a regular 0600 file", fi.Mode(), err)
	}
}
```
(add `"runtime"` to the test imports if missing.)

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/security/ -run 'SecretSDDL|SecretFile' ; go test ./internal/cli/ -run 'ReusedTokenFile|WriteTokenFileReplaces'`
Expected: FAIL with `undefined: checkSecretSDDL` and `undefined: CheckSecretFile`; once defined, the cli tests fail because the loose file is reused and the token is written through the link.

- [ ] **Step 3: Implement**

`internal/security/secretfile.go`:
```go
package security

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// CheckSecretFile reports whether path is fit to hold a secret the process
// will trust: a regular file, not a symbolic link, owned by the current user,
// and readable by nobody else. The rule differs from the policy file's (owned
// by an administrator, writable by nobody else): a secret's risk is being
// read.
func CheckSecretFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("it is a symbolic link; a token file must be the file itself")
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("it is not a regular file (mode %v)", fi.Mode())
	}
	return checkSecretOwnership(path, fi)
}

// readRights are the access rights that let a holder read a file's contents.
const readRights uint32 = 0x1 | // FILE_READ_DATA
	0x2000000 | 0x10000000 | 0x80000000 // MAXIMUM_ALLOWED, GENERIC_ALL, GENERIC_READ

// checkSecretSDDL applies the secret-file rule to a security descriptor in
// SDDL: the owner is user (a SID string), and no allow entry that applies to
// the file gives read access to anyone but the owner, SYSTEM or
// Administrators. Plain string work, so it is tested on every system.
func checkSecretSDDL(sddl, user string) error {
	parts, err := sddlParts(sddl)
	if err != nil {
		return err
	}
	owner, ok := parts['O']
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if !strings.EqualFold(strings.TrimSpace(owner), user) {
		return fmt.Errorf("owned by %s, not the current user %s", owner, user)
	}
	dacl, ok := parts['D']
	if !ok || strings.Contains(dacl, "NO_ACCESS_CONTROL") {
		return errors.New("it has no access list, so anyone may read it")
	}
	for _, ace := range sddlACEs(dacl) {
		f := strings.Split(ace, ";")
		if len(f) < 6 {
			return fmt.Errorf("an access entry %q cannot be read", ace)
		}
		typ, flags, rights, sid := f[0], f[1], f[2], f[5]
		if typ != "A" && typ != "OA" {
			continue
		}
		if strings.Contains(flags, "IO") {
			continue
		}
		mask, err := sddlRights(rights)
		if err != nil {
			return err
		}
		s := strings.ToUpper(strings.TrimSpace(sid))
		if mask&readRights != 0 && s != strings.ToUpper(user) && s != "OW" && !adminSID(s) {
			return fmt.Errorf("%s may read it (rights %s)", sid, rights)
		}
	}
	return nil
}
```
Check that `sddlRights("FR")` includes `0x1`. `FR` is `0x120089`, which does. `FA` is `0x1f01ff`, which does too.

`internal/security/secretfile_unix.go`:
```go
//go:build unix

package security

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func checkSecretOwnership(_ string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if uid := os.Getuid(); st.Uid != uint32(uid) { //nolint:gosec // a uid is never negative on unix
		return fmt.Errorf("owned by uid %d, not the current user (uid %d)", st.Uid, uid)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("group or others may use it (mode %04o); it must be 0600", perm)
	}
	return nil
}
```

`internal/security/secretfile_windows.go`:
```go
//go:build windows

package security

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func checkSecretOwnership(path string, _ os.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("its access list cannot be read: %w", err)
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("the current user cannot be read: %w", err)
	}
	return checkSecretSDDL(sd.String(), tu.User.Sid.String())
}
```
If neither `unix` nor `windows` applies (for example `js`, `plan9`), add `secretfile_other.go` with `//go:build !unix && !windows` that returns `nil` from `checkSecretOwnership`. Mirror whatever `policyfile_*.go` does for those platforms.

In `internal/cli/serve_http.go`:

1. In `resolveTokenOrReuse`, replace
```go
	if reuse && tokenPath != "" {
		if b, rerr := os.ReadFile(tokenPath); rerr == nil {
```
with
```go
	if reuse && tokenPath != "" {
		if _, lerr := os.Lstat(tokenPath); lerr == nil {
			// A token another user can read is a token another user holds;
			// one behind a link is a token someone else chose. Refuse rather
			// than regenerate: regenerating would silently replace a file the
			// user may be sharing on purpose.
			if cerr := security.CheckSecretFile(tokenPath); cerr != nil {
				return "", false, false, fmt.Errorf("token file %s: %w; remove it to generate a new one", tokenPath, cerr)
			}
		}
		if b, rerr := os.ReadFile(tokenPath); rerr == nil { //nolint:gosec // G304: checked by CheckSecretFile above
```
2. Replace `writeTokenFile` with an atomic write that never follows a link:
```go
// writeTokenFile stores a generated token where only the user can read it,
// rather than printing it: a token on stderr ends up in terminal scrollback,
// CI logs and log collectors. The .graphlume directory is git-ignored.
//
// It writes a new 0600 file beside path and renames it over path, so a link
// planted at path is replaced, never followed, and a reader never sees half a
// token.
func writeTokenFile(path, token string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-token-*")
	if err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if _, err := tmp.WriteString(token + "\n"); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	return nil
}
```
On Windows, `tmp.Chmod(0o600)` only toggles the read-only bit. The file still inherits the directory's ACL. That matches today's `os.WriteFile` behaviour; tightening the Windows ACL on write is out of scope, and the Windows read-side check reports a loose ACL.

Add the imports `path/filepath` and `internal/security` if missing.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/security/... ./internal/cli/... && GOOS=windows go vet ./internal/security/ ./internal/cli/`
Expected: PASS and no vet findings.

- [ ] **Step 5: Lint**

Run: `golangci-lint run ./internal/security/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/security/secretfile*.go internal/cli/serve_http.go internal/cli/serve_http_test.go
git commit -m "serve: a token file that others can read, that someone else owns, or that is a link is refused, and a new token never writes through a link"
```

---

## Task 10: B6 HTTP server limits: idle timeout, header cap, per-request API deadline, concurrency cap

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/serve_http.go:25-35` (`mcpPath`), `:150-270` (`newHTTPHandler`), `:284-300` (`serveHTTP`, the `http.Server`);
  - `internal/restapi` (`BasePath`).
- Do not touch: the token, Host and Origin checks. Do not set a server-wide `WriteTimeout`: the MCP GET stream is long-lived, and a write timeout would cut every SSE session.
- Done when: `go test -race ./internal/cli/...` passes.

**Files:**
- Create: `internal/cli/serve_httpserver.go`, `internal/cli/serve_httpserver_test.go`
- Modify: `internal/cli/serve_http.go:291-294`

- [ ] **Step 1: Write the failing tests**

`internal/cli/serve_httpserver_test.go`:
```go
package cli

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

func TestHTTPServerLimits(t *testing.T) {
	hs := newHTTPServer(http.NotFoundHandler())
	if hs.ReadHeaderTimeout != 10*time.Second || hs.IdleTimeout != 120*time.Second || hs.MaxHeaderBytes != 64<<10 {
		t.Fatalf("ReadHeaderTimeout=%v IdleTimeout=%v MaxHeaderBytes=%d", hs.ReadHeaderTimeout, hs.IdleTimeout, hs.MaxHeaderBytes)
	}
	if hs.WriteTimeout != 0 {
		t.Fatal("a server-wide WriteTimeout cuts every MCP stream")
	}
}

func TestConcurrencyCapRejectsTheOverflowButNotStreams(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	h := limitConcurrency(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}), 1)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, mcpPath, nil))
	}()
	<-started

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, mcpPath, nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("overflow got %d (Retry-After %q), want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	// A GET on /mcp is a session's event stream; it lives as long as the
	// session and must not hold a slot.
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, mcpPath, nil))
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("a GET stream was held back by the cap")
	}
	close(release)
	wg.Wait()
}

func TestAPIRequestsHaveAWriteDeadline(t *testing.T) {
	h := withAPIDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	}), 50*time.Millisecond)
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + restapi.BasePath + "/x")
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
		buf := make([]byte, 8)
		n, _ := resp.Body.Read(buf)
		if string(buf[:n]) == "late" {
			t.Fatal("a response written after the deadline was delivered")
		}
	}

	resp, err = http.Get(srv.URL + mcpPath)
	if err != nil {
		t.Fatalf("an MCP request got the API deadline: %v", err)
	}
	_ = resp.Body.Close()
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/cli/ -run 'HTTPServerLimits|ConcurrencyCap|APIRequestsHaveAWriteDeadline'`
Expected: FAIL with `undefined: newHTTPServer`, `undefined: limitConcurrency` and `undefined: withAPIDeadline`.

- [ ] **Step 3: Implement**

`internal/cli/serve_httpserver.go`:
```go
package cli

import (
	"net/http"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

const (
	// maxConcurrentRequests bounds requests being served at once. Each tool
	// call holds a database connection and can walk the graph; without a
	// bound, a client (or a token leaked to many) queues work until memory
	// runs out.
	maxConcurrentRequests = 32
	// apiWriteTimeout bounds one REST API response. MCP requests are not
	// given one: the GET event stream lives as long as the session.
	apiWriteTimeout = 60 * time.Second
)

// newHTTPServer is the server serveHTTP runs. No WriteTimeout: it would cut
// every MCP event stream. Slow clients are bounded by ReadHeaderTimeout on
// the way in, by IdleTimeout between requests, and per request by
// withAPIDeadline.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           limitConcurrency(withAPIDeadline(h, apiWriteTimeout), maxConcurrentRequests),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}

// limitConcurrency serves at most n requests at once and answers the rest
// 503 with Retry-After at once, rather than queueing them. A GET on the MCP
// path is a session's event stream: it is idle most of its life, so it does
// not take a slot.
func limitConcurrency(next http.Handler, n int) http.Handler {
	slots := make(chan struct{}, n)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && isMCPPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "server busy; retry shortly", http.StatusServiceUnavailable)
		}
	})
}

// withAPIDeadline sets a write deadline on each REST API request, through the
// connection the request arrived on, so one slow client cannot hold a
// connection forever. Other paths are untouched.
func withAPIDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, restapi.BasePath) {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
		}
		next.ServeHTTP(w, r)
	})
}

// isMCPPath reports whether p is the MCP endpoint, with or without the
// /mcp/<token> form.
func isMCPPath(p string) bool {
	return p == mcpPath || strings.HasPrefix(p, mcpPath+"/")
}
```

In `internal/cli/serve_http.go`, replace
```go
	hs := &http.Server{
		Handler:           newHTTPHandler(srv, api, opts, logger),
		ReadHeaderTimeout: 10 * time.Second,
	}
```
with
```go
	hs := newHTTPServer(newHTTPHandler(srv, api, opts, logger))
```
Remove the `time` import from `serve_http.go` if it becomes unused.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/cli/...`
Expected: PASS, including the existing `serve_http_test.go` suite.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/serve_httpserver.go internal/cli/serve_httpserver_test.go internal/cli/serve_http.go
git commit -m "serve: the HTTP server closes idle connections, caps header size and concurrent requests, and bounds each API response"
```

---

## Task 11: B7 the heap-ceiling switch is set explicitly, and panic counts are per pass

**Coordination:** `internal/cli/index.go:563` is near W2's "resolve before `CommitRun`" edit. Whichever lands second rebases.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/parse/heapceiling.go` (whole file);
  - `cmd/graphlume/main.go`;
  - `internal/parse/parse.go:20-32` (`RecoveredPanics`, `recoverPanic`);
  - `internal/parse/generic.go:1295-1310` and `:1356-1365`;
  - `internal/parse/backend_cgo.go:252-265`;
  - `internal/pipeline/incremental.go:310-320` (the per-pass delta pattern to copy);
  - `internal/cli/index.go:345-360` and `:555-566`;
  - `internal/cli/commands.go:118-150` (status) and `:1036-1046` (doctor);
  - `internal/mcp/tools.go:814-830` and `:936-946` (`getProjectOverview`);
  - `internal/registry/read.go:18-30` (`CurrentRun`) and `:92-100` (`RecoveredPanics` is read).
- Do not touch: `internal/observe` (W7).
- Done when: `go test -race ./internal/parse/... ./internal/cli/... ./internal/mcp/... ./cmd/...` and `CGO_ENABLED=1 go vet -tags cgo_parser ./internal/parse/` pass.

**Files:**
- Create: `internal/parse/heapceiling_test.go`, `internal/parse/panics_count_test.go`, `internal/cli/panics_status_test.go`
- Modify: `internal/parse/heapceiling.go`, `internal/parse/generic.go`, `internal/parse/backend_cgo.go`, `cmd/graphlume/main.go`, `internal/cli/index.go`, `internal/cli/commands.go`, `internal/mcp/tools.go`

**Why:**
- A library `init()` that calls `os.Setenv` changes the environment of every program that imports `internal/parse`, tests included, before `main` runs.
- The full index commits the process-cumulative counter: in `watch` or a long-lived server, the second pass inherits the first pass's panics.
- `status`, `doctor` and MCP `context` print the current process's counter. A fresh CLI process has parsed nothing, so they always print 0, and the server prints a number for its own lifetime rather than for the index.

- [ ] **Step 1: Write the failing tests**

`internal/parse/heapceiling_test.go`:
```go
package parse

import (
	"os"
	"testing"
)

func TestHeapCeilingIsOnlySetWhenAsked(t *testing.T) {
	t.Setenv(heapCeilingEnv, "")
	_ = os.Unsetenv(heapCeilingEnv)
	DisableHeapCeilingUnlessSet()
	if v, _ := os.LookupEnv(heapCeilingEnv); v != "0" {
		t.Fatalf("%s = %q, want 0", heapCeilingEnv, v)
	}
	t.Setenv(heapCeilingEnv, "4096")
	DisableHeapCeilingUnlessSet()
	if v := os.Getenv(heapCeilingEnv); v != "4096" {
		t.Fatalf("a value the user set was overwritten: %q", v)
	}
}
```

`internal/parse/panics_count_test.go`:
```go
package parse

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestEveryRecoverCountsThePanic: a recovered panic that is not counted is a
// file whose facts are missing with nothing saying so.
func TestEveryRecoverCountsThePanic(t *testing.T) {
	recoverAt := regexp.MustCompile(`recover\(\)`)
	files := []string{"generic.go", "backend_cgo.go", "parse.go", "shape.go", "private.go", "pyscope.go", "returns.go", "lang_javascript.go"}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if !recoverAt.MatchString(l) {
				continue
			}
			end := i + 8
			if end > len(lines) {
				end = len(lines)
			}
			if !strings.Contains(strings.Join(lines[i:end], "\n"), "RecoveredPanics.Add(1)") {
				t.Errorf("%s:%d recovers a panic without counting it", f, i+1)
			}
		}
	}
}
```

`internal/cli/panics_status_test.go`:
```go
package cli

import (
	"os"
	"strings"
	"testing"
)

// TestPanicCountsComeFromTheRun: status, doctor and MCP context read the
// committed run's count, not the process counter, and the full index commits
// this pass's count, not the process total.
func TestPanicCountsComeFromTheRun(t *testing.T) {
	for _, f := range []string{"commands.go", "index.go", "../mcp/tools.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		if f == "index.go" {
			if strings.Contains(src, "WithRecoveredPanics(parse.RecoveredPanics.Load())") {
				t.Errorf("%s commits the process-cumulative panic counter", f)
			}
			continue
		}
		if strings.Contains(src, "parse.RecoveredPanics.Load()") {
			t.Errorf("%s reports the process counter instead of the run's count", f)
		}
	}
}
```
These two source checks are guards. Where the code already has a fixture that commits a run with `registry.WithRecoveredPanics(n)` and runs `status --json`, add an assertion that `recovered_parser_panics` equals `n`. Find one with `grep -rn 'RecoveredParserPanics\|recovered_parser_panics' internal/cli/*_test.go`.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/parse/ -run 'HeapCeiling|EveryRecover' ; go test ./internal/cli/ -run TestPanicCountsComeFromTheRun`
Expected: FAIL. `DisableHeapCeilingUnlessSet` is undefined; `generic.go:1301`, `generic.go:1361` and `backend_cgo.go:259` recover without counting; `commands.go`, `index.go` and `tools.go` use the process counter.

- [ ] **Step 3: Implement**

`internal/parse/heapceiling.go`: keep the long comment and replace `func init() {` with:
```go
// DisableHeapCeilingUnlessSet turns the ceiling off unless the user set the
// variable. cmd/graphlume calls it first thing in main. It is not an init():
// a library that edits the environment on import changes every program and
// test that links it, before that program's own main has a say.
func DisableHeapCeilingUnlessSet() {
```
Change the comment line "The ceiling is off unless the variable is set." to "graphlume runs with the ceiling off unless the variable is set."

In `cmd/graphlume/main.go`, make the first statement of `main`:
```go
	parse.DisableHeapCeilingUnlessSet()
```
and import `"github.com/satyendrakumarsingh/graphlume/internal/parse"`.

Benchmarks in `internal/parse` that measured the ceiling-off speed now run with the ceiling on unless the variable is set. If `internal/parse` has a benchmark that depends on it (`grep -rn 'Benchmark' internal/parse/*_test.go | head`), add a `TestMain` in `internal/parse/main_test.go` that calls `DisableHeapCeilingUnlessSet()` and then `os.Exit(m.Run())`. Do the same for `internal/pipeline/main_test.go`, which exists: add the call at the top of its `TestMain`.

Count the three uncounted recovers. In each `if r := recover(); r != nil {` block, add `RecoveredPanics.Add(1)` as the first statement:
- `generic.go:1301` (parser panic),
- `generic.go:1361` (tags query panic),
- `backend_cgo.go:259` (cgo parser panic).

Per-pass counting on the full build. In `internal/cli/index.go` `runIndex`, directly before the pipeline runner is started (the `NewRunner(...).Run(` call; find it with `grep -n 'NewRunner' internal/cli/index.go`), add:
```go
	// Panics recovered in this pass only: in watch and in a long-lived
	// server the process counter also holds every earlier pass.
	panicsBefore := parse.RecoveredPanics.Load()
```
and at `:563` replace `registry.WithRecoveredPanics(parse.RecoveredPanics.Load())` with `registry.WithRecoveredPanics(parse.RecoveredPanics.Load() - panicsBefore)`.

Readers use the committed run's count:
- `internal/cli/commands.go:124` (status). After `runID` is read at about `:147`, set:
```go
			if run, err := registry.New(db).CurrentRun(ctx); err == nil {
				st.RecoveredParserPanics = run.RecoveredPanics
			}
```
  and delete the line at `:124`. If the status JSON field's comment says "this process", change it to "the committed index run".
- `internal/cli/commands.go:1041` (doctor). Replace `parse.RecoveredPanics.Load()` with the committed run's `RecoveredPanics`, read the same way from the registry `doctor` already opens. If doctor has no open registry at that point, open it as the surrounding checks do. Change the detail to `"%d parser panic(s) were recovered while building the current index; some symbol facts may be missing"`.
- `internal/mcp/tools.go:942` (`getProjectOverview`). Replace `parse.RecoveredPanics.Load()` with:
```go
	var recovered int64
	if run, err := s.deps.Registry.CurrentRun(ctx); err == nil {
		recovered = run.RecoveredPanics
	}
	if recovered > 0 {
```
  and change the note to say "while building the current index" instead of "during this session".

Remove imports that become unused.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/parse/... ./internal/pipeline/... ./internal/cli/... ./internal/mcp/... ./cmd/... && CGO_ENABLED=1 go vet -tags cgo_parser ./internal/parse/`
Expected: PASS and no vet findings.

- [ ] **Step 5: Lint**

Run: `golangci-lint run ./internal/parse/... ./internal/cli/... ./internal/mcp/... ./cmd/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/parse/heapceiling.go internal/parse/heapceiling_test.go internal/parse/panics_count_test.go internal/parse/generic.go internal/parse/backend_cgo.go internal/parse/main_test.go internal/pipeline/main_test.go cmd/graphlume/main.go internal/cli/index.go internal/cli/commands.go internal/cli/panics_status_test.go internal/mcp/tools.go
git commit -m "status: recovered parser panics are counted at every recover and reported for the current index, not for the process"
```

---

## Task 12: B7 a CGO differential job in CI

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/workflows/ci.yml` (whole file: the `env` block with `GO_VERSION`, the `build` job at about `:148`, how other jobs check out and set up Go);
  - `internal/parse/backend_cgo.go:1-20` (the `cgo_parser` tag);
  - `grep -n 'func TestBothBackendsLoadAndParse\|func TestDifferential' internal/parse/*_test.go`.
- Do not touch: any other job. Never push, and never trigger CI; the job runs when the user pushes.
- Done when: `actionlint .github/workflows/ci.yml` is clean (if installed) and the job's command passes locally.

**Files:**
- Modify: `.github/workflows/ci.yml`

- [ ] **Step 1: Run the job's command locally, expecting PASS (the test exists; the job does not)**

Run: `CGO_ENABLED=1 go test -count=1 -tags cgo_parser -run 'Differential|TestBothBackendsLoadAndParse' ./internal/parse/`
Expected: PASS. If it fails, stop and report the failure: the job would be red from its first run, and the fix belongs to the parse owner, not to this task.

Then confirm the tests are actually selected:
Run: `CGO_ENABLED=1 go test -count=1 -tags cgo_parser -run 'Differential|TestBothBackendsLoadAndParse' -v ./internal/parse/ 2>&1 | grep -c '^=== RUN'`
Expected: a number greater than 0.

- [ ] **Step 2: Add the job**

After the `build` job, add (copy the checkout and setup-go steps verbatim from the `build` job so the action versions match, `@v7` where that job uses `@v7`):
```yaml
  cgo-differential:
    name: CGO parser differential
    needs: build
    runs-on: ubuntu-latest
    timeout-minutes: 20
    steps:
      - uses: actions/checkout@<same as build>
      - uses: actions/setup-go@<same as build>
        with:
          go-version: ${{ env.GO_VERSION }}
          cache: true
      - name: Pure-Go and CGO parsers agree
        env:
          CGO_ENABLED: "1"
        run: go test -count=1 -tags cgo_parser -run 'Differential|TestBothBackendsLoadAndParse' ./internal/parse/
```

- [ ] **Step 3: Lint the workflow**

Run: `actionlint .github/workflows/ci.yml` (skip if `actionlint` is not installed; then run `python3 -c "import yaml,sys; yaml.safe_load(open('.github/workflows/ci.yml'))"` to at least confirm it parses).
Expected: no findings.

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/ci.yml
git commit -m "ci: the pure-Go and CGO parsers are compared on every push"
```

---

## Task 13: C1 `min_confidence` for architecture policy, and a SARIF level capped by confidence

**Depends on:** Task 0. **Behind:** `engine.edge_correctness` (off by default).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/policy/policy.go:35-50` (`Severity`), `:160-166` (`ArchRule`), `:266-268` (validation), `:342-350` (`confidenceProblem`);
  - `internal/policy/check/check.go:190-200` and `:255-290` (`archViolations`);
  - `internal/capability/architecture/architecture.go:45-65` (`Violation.Confidence`);
  - `internal/report/sarif.go:20-35` (`Finding`), `:160-180`, `:200-212` (`sarifLevel`);
  - `internal/cli/ci.go:85-95` and `:160-175` (the legacy gate);
  - `pkg/model/model.go:40-62` (`Confidence.Rank`, `AtLeast`).
- Do not touch: `architecture.Check` itself. It still collects every violation at `ConfidenceLow`; this task decides what each one is allowed to fail.
- Done when: `go test -race ./internal/policy/... ./internal/report/... ./internal/cli/...` passes.

**Behaviour with the switch on:**
- `policy.architecture.min_confidence` (exact, high, medium, low). Default: `high` when the rule's severity is `error`, otherwise no floor.
- An architecture violation below the floor is still reported, at `warning`, with "(below min_confidence high: reported, does not fail)" in the message.
- A SARIF result's level is capped by its confidence: `low` gives at most `note`, `medium` at most `warning`.
- The legacy `ci` gate (no `policy.architecture` rule) fails only on violations at `high` or above.

With the switch off, every output is byte-identical to today.

**Files:**
- Create: `internal/policy/check/archconfidence_test.go`, `internal/report/sarif_cap_test.go`, `internal/cli/ci_gate_test.go`
- Modify: `internal/policy/policy.go`, `internal/policy/check/check.go`, `internal/report/sarif.go`, `internal/cli/ci.go`

- [ ] **Step 1: Write the failing tests**

`internal/policy/check/archconfidence_test.go`:
```go
package check

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

func archReport() architecture.Report {
	return architecture.Report{Violations: []architecture.Violation{
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "a.go", Line: 1, Confidence: "exact"},
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "b.go", Line: 2, Confidence: "medium"},
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "c.go", Line: 3, Confidence: "low"},
	}}
}

func TestArchitectureErrorsNeedHighConfidenceByDefault(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	vs := archViolations(policy.ArchRule{Severity: policy.SeverityError}, archReport())
	if len(vs) != 3 {
		t.Fatalf("%d violations, want 3: a violation below the floor is still reported", len(vs))
	}
	want := []policy.Severity{policy.SeverityError, policy.SeverityWarning, policy.SeverityWarning}
	for i, v := range vs {
		if v.Severity != want[i] {
			t.Errorf("%s (%s): severity %s, want %s", v.Path, v.Confidence, v.Severity, want[i])
		}
	}
	if !strings.Contains(vs[1].Message, "below min_confidence high") {
		t.Errorf("message does not say why it does not fail: %q", vs[1].Message)
	}
}

func TestArchitectureMinConfidenceIsConfigurable(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	vs := archViolations(policy.ArchRule{Severity: policy.SeverityError, MinConfidence: "medium"}, archReport())
	if vs[1].Severity != policy.SeverityError || vs[2].Severity != policy.SeverityWarning {
		t.Fatalf("severities %s, %s; want error for medium and warning for low", vs[1].Severity, vs[2].Severity)
	}
}

func TestArchitectureUnchangedWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	for _, v := range archViolations(policy.ArchRule{Severity: policy.SeverityError}, archReport()) {
		if v.Severity != policy.SeverityError {
			t.Fatalf("%s: %s, want error: the switch is off", v.Path, v.Severity)
		}
	}
}
```
If `architecture.Violation` field names differ (`grep -n '^\t[A-Z]' internal/capability/architecture/architecture.go | sed -n 1,30p`), use the real ones.

`internal/report/sarif_cap_test.go`:
```go
package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestSARIFLevelIsCappedByConfidence(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct{ sev, conf, want string }{
		{"high", "exact", "error"},
		{"high", "high", "error"},
		{"high", "medium", "warning"},
		{"high", "low", "note"},
		{"medium", "low", "note"},
		{"high", "", "error"},
	}
	for _, c := range cases {
		log := BuildSARIF("test", []Finding{{RuleID: "r", Severity: c.sev, Confidence: c.conf, Path: "a.go", Message: "m"}})
		if got := log.Runs[0].Results[0].Level; got != c.want {
			t.Errorf("severity %s confidence %q: level %s, want %s", c.sev, c.conf, got, c.want)
		}
	}
}

func TestSARIFLevelUncappedWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	log := BuildSARIF("test", []Finding{{RuleID: "r", Severity: "high", Confidence: "low", Path: "a.go", Message: "m"}})
	if got := log.Runs[0].Results[0].Level; got != "error" {
		t.Fatalf("level %s, want error with the switch off", got)
	}
}
```
Check the `Finding` field names (`sed -n 20,35p internal/report/sarif.go`) and `SARIFRun.Results`.

`internal/cli/ci_gate_test.go`:
```go
package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestLegacyArchitectureGateCountsOnlyConfidentViolations(t *testing.T) {
	rep := &architecture.Report{Violations: []architecture.Violation{{Confidence: "medium"}, {Confidence: "low"}}}
	defer engine.SwapEdgeCorrectness(true)()
	if n := gatingArchViolations(rep); n != 0 {
		t.Fatalf("%d gating violations, want 0: none is high or exact", n)
	}
	rep.Violations = append(rep.Violations, architecture.Violation{Confidence: "exact"})
	if n := gatingArchViolations(rep); n != 1 {
		t.Fatalf("%d gating violations, want 1", n)
	}
	engine.SetEdgeCorrectness(false)
	if n := gatingArchViolations(rep); n != 3 {
		t.Fatalf("switch off: %d, want every violation (3)", n)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/policy/check/ -run Architecture; go test ./internal/report/ -run SARIFLevel; go test ./internal/cli/ -run TestLegacyArchitectureGate`
Expected: FAIL with `unknown field MinConfidence in struct literal`, wrong SARIF levels, and `undefined: gatingArchViolations`.

- [ ] **Step 3: Implement**

`internal/policy/policy.go`:
- `ArchRule` becomes:
```go
type ArchRule struct {
	Severity Severity `yaml:"severity" json:"severity,omitempty"`
	// MinConfidence is the weakest edge a violation may rest on and still
	// carry Severity. Weaker ones are reported as warnings. Empty means high
	// when Severity is error, and no floor otherwise. Applies when
	// engine.edge_correctness is on.
	MinConfidence string `yaml:"min_confidence" json:"min_confidence,omitempty"`
}

// Floor is the effective MinConfidence.
func (r ArchRule) Floor() string {
	if r.MinConfidence != "" {
		return r.MinConfidence
	}
	if r.Severity.Or() == SeverityError {
		return "high"
	}
	return ""
}
```
- In validation (`:266`), add `problems = confidenceProblem(problems, "policy.architecture", r.MinConfidence)` after `sev(RuleArchitecture, r.Severity)`.

`internal/policy/check/check.go` `archViolations`: in the first loop, compute the severity per violation:
```go
	floor := model.Confidence(r.Floor())
	for _, v := range rep.Violations {
		...
		vsev, note := sev, ""
		if engine.EdgeCorrectness() && floor != "" && v.Confidence != "" && !model.Confidence(v.Confidence).AtLeast(floor) {
			vsev = policy.SeverityWarning
			note = fmt.Sprintf(" (below min_confidence %s: reported, does not fail)", floor)
		}
		out = append(out, Violation{
			Rule: policy.RuleArchitecture, RuleID: id, Severity: vsev,
			Message: fmt.Sprintf("architecture rule %s (%s, %s): %s -> %s, %s %s %s",
				rule, v.Severity, v.Verdict, v.From, v.To, v.FromName, v.Kind, v.ToName) + note,
			...
```
Leave the `DataViolations` loop unchanged: data violations carry no confidence. Import `internal/engine` and `pkg/model`.

`internal/report/sarif.go`: at `:175`, replace `Level: sarifLevel(f.Severity),` with `Level: cappedLevel(sarifLevel(f.Severity), f.Confidence),` and add:
```go
// cappedLevel lowers a SARIF level an edge of conf cannot carry: a finding
// that rests on a low-confidence guess is a note, a medium one at most a
// warning. A code scanning gate set to fail on error then fails only on
// findings the index would act on itself. Unchanged with
// engine.edge_correctness off.
func cappedLevel(level, conf string) string {
	if !engine.EdgeCorrectness() {
		return level
	}
	switch conf {
	case "low":
		return "note"
	case "medium":
		if level == "error" {
			return "warning"
		}
	}
	return level
}
```

`internal/cli/ci.go`: add
```go
// gatingArchViolations is how many architecture violations the legacy gate
// (no policy.architecture rule) fails on: all of them, or with
// engine.edge_correctness on, those resting on a high or exact edge.
func gatingArchViolations(rep *architecture.Report) int {
	if rep == nil {
		return 0
	}
	if !engine.EdgeCorrectness() {
		return len(rep.Violations)
	}
	n := 0
	for _, v := range rep.Violations {
		if model.Confidence(v.Confidence).AtLeast(model.ConfidenceHigh) {
			n++
		}
	}
	return n
}
```
and in the gate at about `:165`, replace `len(archRep.Violations) > 0` with `gatingArchViolations(archRep) > 0`, and the count in the message with `gatingArchViolations(archRep)`.

Document `min_confidence` under `policy.architecture` in `docs/USER_GUIDE.md` (`grep -n 'policy:' docs/USER_GUIDE.md`), including that it needs `engine.edge_correctness: true` in v1.1.0.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/policy/... ./internal/report/... ./internal/cli/...`
Expected: PASS. Existing golden tests pass unchanged because the switch is off by default.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/policy/... ./internal/report/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/policy/policy.go internal/policy/check/check.go internal/policy/check/archconfidence_test.go internal/report/sarif.go internal/report/sarif_cap_test.go internal/cli/ci.go internal/cli/ci_gate_test.go docs/USER_GUIDE.md
git commit -m "ci: with engine.edge_correctness on, an architecture violation on a weak edge is a warning, not a failed build"
```

---

## Task 14: C2 one rule for when a compiler location is `exact`: LSP and SCIP

**Depends on:** Task 0. **Behind:** `engine.edge_correctness`.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/lsp/bridge.go:217-226` (`fileSymbol`, `symbolIndex`), `:281-325` (`lookupTarget`), `:424-440` (confidence), `:488-520` and `:550-595` (the two call sites);
  - `internal/lsp/client_script_test.go:186-230` (`TestLookupTargetPrefers...`);
  - `internal/resolve/scip/facts.go:72-92` (`Relation.Edge` stamps exact);
  - `internal/resolve/scipimport/import.go:775-840` (reattribution of unresolved relations to the enclosing definition or the file anchor);
  - `internal/resolve/scipimport/toplevel_test.go:55-110`.
- Do not touch: `Evidence.Detail` on any edge. `RetractStaleNoting` (`registry/retract.go`) matches compiler edges by detail, so a changed detail would leave stale edges behind.
- Done when: `go test -race ./internal/resolve/... ./internal/lsp/...` passes.

**Rule (one place, `internal/resolve/attrib`):** a compiler-sourced edge is `exact` only when both ends are where the compiler put them. An end found by line and name together counts; so does an end named by the compiler's own symbol. An end found any other way is a mapping: by line alone, by name alone, by an enclosing span, or by the file anchor. A mapped edge is `high`, keeps `source=compiler`, and is counted.

**Files:**
- Create: `internal/resolve/attrib/attrib.go`, `internal/resolve/attrib/attrib_test.go`
- Modify: `internal/lsp/bridge.go`, `internal/lsp/client_script_test.go`, `internal/resolve/scipimport/import.go`, `internal/resolve/scipimport/toplevel_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/resolve/attrib/attrib_test.go`:
```go
package attrib

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestOnlyADirectHitIsExact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct {
		m    Match
		want model.Confidence
	}{
		{ByLineAndName, model.ConfidenceExact},
		{BySymbol, model.ConfidenceExact},
		{ByLine, model.ConfidenceHigh},
		{ByName, model.ConfidenceHigh},
		{ByEnclosing, model.ConfidenceHigh},
		{ByFileAnchor, model.ConfidenceHigh},
	}
	for _, c := range cases {
		if got := Confidence(model.ConfidenceExact, c.m); got != c.want {
			t.Errorf("%s: %s, want %s", c.m, got, c.want)
		}
	}
	if got := Confidence(model.ConfidenceMedium, ByEnclosing); got != model.ConfidenceMedium {
		t.Errorf("a weaker confidence was raised: %s", got)
	}
}

func TestMappingIsExactWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	if got := Confidence(model.ConfidenceExact, ByEnclosing); got != model.ConfidenceExact {
		t.Fatalf("%s, want exact: the switch is off", got)
	}
}
```

Add to `internal/lsp/client_script_test.go`:
```go
func TestLookupTargetSaysHowItMatched(t *testing.T) {
	rng := func(sl, el int) model.Range {
		return model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}}
	}
	idx := &symbolIndex{byFile: map[string][]fileSymbol{"a.go": {
		{id: 1, name: "Outer", rng: rng(1, 40)},
		{id: 2, name: "x", rng: rng(10, 10)},
		{id: 4, name: "Solo", rng: rng(50, 60)},
	}}}
	cases := []struct {
		line int
		name string
		id   int64
		m    attrib.Match
	}{
		{10, "x", 2, attrib.ByLineAndName},
		{10, "", 2, attrib.ByLine},
		{10, "other", 2, attrib.ByLine},
		{99, "Solo", 4, attrib.ByName},
		{20, "", 1, attrib.ByEnclosing},
	}
	for _, c := range cases {
		id, m := idx.lookupTargetMatch("a.go", c.line, c.name)
		if id != c.id || m != c.m {
			t.Errorf("line %d name %q: id %d by %s, want %d by %s", c.line, c.name, id, m, c.id, c.m)
		}
	}
}
```
(import `"github.com/satyendrakumarsingh/graphlume/internal/resolve/attrib"`.)

Add to `internal/resolve/scipimport/toplevel_test.go`, inside `TestCompilerRelationsOutsideTheIndexedDefinitionsAreAttributed` is the wrong place (it runs with the switch off). Add a new test that reuses its fixture:
```go
func TestReattributedRelationsAreHighNotExact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	ctx := context.Background()
	reg, runID, _ := proofRepo(t)
	addParsedReferences(t, reg, runID)
	path := scipFile(t, topLevelDocs()...)
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).Import(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reattributed != 2 || res.Mapped != 2 {
		t.Fatalf("Reattributed=%d Mapped=%d, want 2 and 2", res.Reattributed, res.Mapped)
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	high := 0
	for _, e := range edges {
		if e.Evidence.Source == model.SourceCompiler && e.Confidence == model.ConfidenceHigh {
			high++
		}
	}
	if high != 2 {
		t.Fatalf("%d compiler edges at high, want the 2 reattributed ones", high)
	}
}
```
(import `internal/engine` and `pkg/model` if missing.)

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/resolve/attrib/ ./internal/lsp/ ./internal/resolve/scipimport/ -run 'DirectHit|SwitchOff|SaysHowItMatched|HighNotExact'`
Expected: FAIL. Package `attrib` does not exist, `lookupTargetMatch` is undefined, and `res.Mapped` is undefined.

- [ ] **Step 3: Implement**

`internal/resolve/attrib/attrib.go`:
```go
// Package attrib is the one rule for how sure a compiler-sourced edge is,
// given how its endpoints were found in this index. The LSP bridge and the
// SCIP importer both apply it, so the same evidence gets the same confidence
// whichever producer saw it.
package attrib

import (
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Match is how an endpoint the compiler reported was found among this
// index's symbols.
type Match int

const (
	// NoMatch: not found.
	NoMatch Match = iota
	// BySymbol: by the compiler's own symbol identity (a SCIP FQN).
	BySymbol
	// ByLineAndName: a definition starts on the line and has the name.
	ByLineAndName
	// ByLine: the only definition starting on the line; the name was not
	// known or did not agree.
	ByLine
	// ByName: the only definition of that name in the file, on another line.
	ByName
	// ByEnclosing: the innermost definition whose span holds the line.
	ByEnclosing
	// ByFileAnchor: the file's own top-level code.
	ByFileAnchor
)

func (m Match) String() string {
	switch m {
	case BySymbol:
		return "symbol"
	case ByLineAndName:
		return "line and name"
	case ByLine:
		return "line"
	case ByName:
		return "name"
	case ByEnclosing:
		return "enclosing definition"
	case ByFileAnchor:
		return "file"
	default:
		return "none"
	}
}

// Direct reports whether m places the endpoint exactly where the compiler did.
func (m Match) Direct() bool { return m == BySymbol || m == ByLineAndName }

// Confidence is c for an edge whose least direct endpoint was found by m: an
// exact edge with a mapped endpoint is high. It never raises c. Unchanged
// with engine.edge_correctness off.
func Confidence(c model.Confidence, m Match) model.Confidence {
	if !engine.EdgeCorrectness() || c != model.ConfidenceExact || m.Direct() {
		return c
	}
	return model.ConfidenceHigh
}
```

In `internal/lsp/bridge.go`:
1. Rename the body of `lookupTarget` into `lookupTargetMatch(path string, targetLine int, name string) (int64, attrib.Match)`, returning:
   - from a single line match: `attrib.ByLineAndName` when `name != "" && s.name == name`, otherwise `attrib.ByLine`;
   - from several line matches picked by name: `attrib.ByLineAndName`;
   - from the name match in the file: `attrib.ByName`;
   - from the enclosing loop: `attrib.ByEnclosing`;
   - `0, attrib.NoMatch` otherwise.
2. Keep the old function as a wrapper so the existing test stays as it is:
```go
// lookupTarget finds the target symbol defined at or near targetLine in path.
func (idx *symbolIndex) lookupTarget(path string, targetLine int, name string) (int64, bool) {
	id, m := idx.lookupTargetMatch(path, targetLine, name)
	return id, m != attrib.NoMatch
}
```
3. At both call sites (`:493` and `:556`), call `lookupTargetMatch`, keep `found := m != attrib.NoMatch`, and after the `len(locs) > 1` downgrade add:
```go
		conf = attrib.Confidence(conf, m)
		if conf == model.ConfidenceHigh && edgeConfidence == model.ConfidenceExact {
			step.Mapped++
		}
```
At `:556` the source end is found by `lookupEnclosing`. That is how a reference site always becomes its caller, for both producers, so it does not count as a mapping. Only the target's match decides.
4. Add `Mapped int` to the step/progress struct that holds `Resolved` (`grep -n 'Resolved *int' internal/lsp/*.go`), with the comment `// Mapped counts upgrades whose target was found by a heuristic and so stored as high, not exact.`

Note for the report: at `:493` the name is `""`, so with the switch on every upgrade from that path becomes high. That is the rule as the review states it. If that path's heuristic edge knows its destination's name (`e.DstID` → symbol name through `symIdx`), passing it would let a true line-and-name hit stay exact. Do that only if the name is available without a new query; otherwise leave it and say so in the report.

In `internal/resolve/scipimport/import.go`, in the reattribution loop, replace
```go
				e, err := r.Edge(src, dst)
				if err != nil {
					return err
				}
				edges = append(edges, e)
				res.Reattributed++
```
with
```go
				e, err := r.Edge(src, dst)
				if err != nil {
					return err
				}
				// The compiler named a source this index does not hold; the
				// edge is attached to the enclosing definition or the file. The
				// target is the compiler's, the source is a mapping.
				how := attrib.ByEnclosing
				if !encl {
					how = attrib.ByFileAnchor
				}
				if c := attrib.Confidence(e.Confidence, how); c != e.Confidence {
					e.Confidence = c
					res.Mapped++
				}
				edges = append(edges, e)
				res.Reattributed++
```
and set `encl` from the `tb.enclosingDef` call just above it (`src, encl := tb.enclosingDef(...)`, then `ok := encl` and keep the existing fallback logic).

Add `Mapped int` to the importer's result struct next to `Reattributed`, with the comment `// Mapped counts reattributed relations stored as high rather than exact (engine.edge_correctness).`

`Relation.Edge` keeps stamping exact. Its doc comment stays true: it is the only constructor, and the downgrade happens after it, in the one place that knows the endpoint was mapped.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/resolve/... ./internal/lsp/...`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/resolve/... ./internal/lsp/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/resolve/attrib internal/lsp/bridge.go internal/lsp/client_script_test.go internal/resolve/scipimport/import.go internal/resolve/scipimport/toplevel_test.go
git commit -m "resolve: with engine.edge_correctness on, a compiler edge attached to a symbol by line, name or span alone is high, not exact"
```

---

## Task 15: C3 the `tests` capability: a stricter test predicate and a medium confidence floor

**Depends on:** Task 0. **Behind:** `engine.edge_correctness`.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/capability/testfiles.go:60-160` (`IsTestPath`, `IsTestName`, `IsTestSymbol`) and `:330-360` (the pytest rule that already narrows a test file's helpers);
  - `internal/capability/testfiles_test.go`;
  - `internal/capability/tests/tests.go:228-240` (`Options`), `:288-296` (`withDefaults`), `:375-385`, `:545-552`, `:800-806`.
- Do not touch: `IsTestPath`, `IsTestName`, `ClassifyTestKind`, or `deadcode` (which already ORs `IsTestPath` on its own).
- Done when: `go test -race ./internal/capability/...` passes.

The File map lists `internal/registry/routemounts.go` for this task. That was wrong: `FilesImporting` serves the MCP Go type-check scope (`mcp/capabilities.go:340`), not test discovery. Do not modify it.

**Why:** `IsTestSymbol` is `kind == test || IsTestPath || IsTestName`.
- Any function in a test file counts as a test: fixtures, builders, `setupDB`.
- Any production function whose name ends in `Test`, `Spec` or `Tests` counts as a test: `LoadTest`, `ABTest`, `RunSpec`.
- `tests` then reports those as "tests that cover X", and through `low` edges at that.

**New predicate (switch on):** a symbol is a test when its kind is `test` (the parser decided), or when it sits in a test file **and** has a test name. The pytest rule at `:350` already does this for Python. The other languages now get the same rule.

- [ ] **Step 1: Write the failing tests**

Add to `internal/capability/testfiles_test.go`:
```go
func TestIsTestSymbolStrict(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct {
		kind, name, path string
		want             bool
	}{
		{"test", "anything", "pkg/a.go", true},                     // the parser decided
		{"function", "TestAdd", "pkg/a_test.go", true},             // test file and test name
		{"function", "setupDB", "pkg/a_test.go", false},            // helper in a test file
		{"function", "LoadTest", "pkg/load.go", false},             // test-shaped name in production code
		{"function", "test_parse", "tests/test_parse.py", true},
		{"method", "shouldRejectEmpty", "src/test/java/FooTest.java", true},
		{"method", "buildFixture", "src/test/java/FooTest.java", false},
	}
	for _, c := range cases {
		if got := IsTestSymbol(c.kind, c.name, c.path); got != c.want {
			t.Errorf("IsTestSymbol(%q, %q, %q) = %v, want %v", c.kind, c.name, c.path, got, c.want)
		}
	}
}

func TestIsTestSymbolLooseWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	if !IsTestSymbol("function", "setupDB", "pkg/a_test.go") || !IsTestSymbol("function", "LoadTest", "pkg/load.go") {
		t.Fatal("the old predicate changed with the switch off")
	}
}
```
(import `"github.com/satyendrakumarsingh/graphlume/internal/engine"`.) Before writing the Java cases, check what `IsTestName` accepts (`sed -n 85,120p internal/capability/testfiles.go`). If `shouldRejectEmpty` is not a test name there, drop that case rather than widening `IsTestName`.

Add to `internal/capability/tests/` a new file `floor_test.go`:
```go
package tests

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestTestsFloorIsMediumByDefault(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	if got := (Options{}).withDefaults().MinConfidence; got != model.ConfidenceMedium {
		t.Fatalf("default MinConfidence = %q, want medium", got)
	}
	if got := (Options{MinConfidence: model.ConfidenceLow}).withDefaults().MinConfidence; got != model.ConfidenceLow {
		t.Fatalf("an explicit low was overridden: %q", got)
	}
	engine.SetEdgeCorrectness(false)
	if got := (Options{}).withDefaults().MinConfidence; got != "" {
		t.Fatalf("switch off: default MinConfidence = %q, want unset", got)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/capability/ -run IsTestSymbol; go test ./internal/capability/tests/ -run TestTestsFloor`
Expected: FAIL. `setupDB` and `LoadTest` are tests under the current predicate, and the default floor is `""`.

- [ ] **Step 3: Implement**

`internal/capability/testfiles.go`, replace `IsTestSymbol`:
```go
// IsTestSymbol reports whether a symbol is test code.
//
// The entity kind is checked first because a parser that emitted
// model.KindTest actually decided this. Without it, the path and the name
// are the evidence. With engine.edge_correctness on, both are required: a
// helper in a test file is not a test, and a production function named
// LoadTest is not one either. Off, either is enough (the v1.0 rule).
func IsTestSymbol(kind, name, filePath string) bool {
	if kind == "test" {
		return true
	}
	if engine.EdgeCorrectness() {
		return IsTestPath(filePath) && IsTestName(name)
	}
	return IsTestPath(filePath) || IsTestName(name)
}
```
Import `internal/engine`. Check there is no import cycle: `go list -deps ./internal/engine` must not include `internal/capability`. It cannot, since `engine` imports only `sync/atomic`.

`internal/capability/tests/tests.go` `withDefaults`, add before `return o`:
```go
	if o.MinConfidence == "" && engine.EdgeCorrectness() {
		// "These tests cover X" through a low edge is a guess about a guess.
		// Medium is the weakest edge an answer about coverage rests on unless
		// the caller asks for less.
		o.MinConfidence = model.ConfidenceMedium
	}
```

Check every caller that builds `tests.Options` and passes a `MinConfidence` from user input (`grep -rn 'tests.Options{' internal --include='*.go' | grep -v _test`). An explicit value must still win; an empty one now means medium.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/capability/... ./internal/mcp/... ./internal/cli/...`
Expected: PASS. Golden tests are unchanged because the switch is off.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/capability/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/capability/testfiles.go internal/capability/testfiles_test.go internal/capability/tests/tests.go internal/capability/tests/floor_test.go
git commit -m "tests: with engine.edge_correctness on, a helper in a test file is not a test, and coverage answers need at least a medium edge"
```

---

## Task 16: C4 `rename --apply` is checked by the Go build and undone if it breaks it

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/rename.go:25-70` (exit codes, `renameOptions`, `renameReport`), `:370-400` (`applyRename`, `ed.Commit`), `:455-500` (`commitOutcome`); the flag definitions (`grep -n 'Flags()' internal/cli/rename.go`);
  - `internal/cli/move.go:265-300` (the `CommitChecked` pattern);
  - `internal/cli/move_build.go:17-60` (`goTool`, `newGoTool`), `:108-134` (`build`);
  - `internal/edit/editor.go:375-445` (`CommitChecked`, `ErrCheckFailed`), `:249` (`PrepareDirect`).
- Do not touch: `internal/edit`, `move`.
- Done when: `go test -race ./internal/cli/...` passes.

**Why:** `move --apply` writes the files and builds the package under the edit lock, and restores every file if the build fails. `rename --apply` writes and stops there. A rename that missed a site (a reflective use, a generated file, an edge below the floor) leaves a tree that does not compile. This is a safety check, not an answer change, so it ships on, with `--no-build` to skip it.

**Files:**
- Create: `internal/cli/rename_check.go`, `internal/cli/rename_check_test.go`
- Modify: `internal/cli/rename.go`

- [ ] **Step 1: Write the failing test**

`internal/cli/rename_check_test.go`:
```go
package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/edit"
)

func goModule(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.22\n"
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestRenameThatBreaksTheBuildIsUndone: the rename rewrote the definition but
// missed a use; the build after the write fails, and both files are as before.
func TestRenameThatBreaksTheBuildIsUndone(t *testing.T) {
	ctx := context.Background()
	root := goModule(t, map[string]string{
		"p/a.go": "package p\n\nfunc Old() {}\n",
		"p/b.go": "package p\n\nvar _ = Old\n",
	})
	ed := edit.New(root)
	p, probs, err := ed.PrepareDirect(ctx, "p/a.go", "", []byte("package p\n\nfunc New() {}\n"))
	if err != nil || len(probs) > 0 {
		t.Fatalf("prepare: %v %v", err, probs)
	}
	check, note := renameBuildCheck(ctx, root, []edit.Prepared{p})
	if check == nil {
		t.Fatalf("no build check for a Go rename: %s", note)
	}
	err = ed.CommitChecked(ctx, []edit.Prepared{p}, check)
	if !errors.Is(err, edit.ErrCheckFailed) {
		t.Fatalf("err = %v, want ErrCheckFailed", err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "p", "a.go"))
	if string(b) != "package p\n\nfunc Old() {}\n" {
		t.Fatalf("a.go was not restored: %q", b)
	}
	if applied, code, _ := commitOutcome(err); applied || code != renameExitRefused {
		t.Fatalf("commitOutcome: applied=%v code=%d, want refused", applied, code)
	}
}

func TestRenameOfABrokenPackageIsNotBlockedByIt(t *testing.T) {
	ctx := context.Background()
	root := goModule(t, map[string]string{
		"p/a.go": "package p\n\nfunc Old() {}\n",
		"p/c.go": "package p\n\nvar _ = missing\n",
	})
	ed := edit.New(root)
	p, _, err := ed.PrepareDirect(ctx, "p/a.go", "", []byte("package p\n\nfunc New() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	check, note := renameBuildCheck(ctx, root, []edit.Prepared{p})
	if check != nil {
		t.Fatal("a package that did not build before the rename was given a build check")
	}
	if note == "" {
		t.Fatal("the report does not say why the build was not checked")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/cli/ -run 'TestRenameThatBreaksTheBuild|TestRenameOfABrokenPackage'`
Expected: FAIL with `undefined: renameBuildCheck`.

- [ ] **Step 3: Implement**

`internal/cli/rename_check.go`:
```go
package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/edit"
)

// renameBuildCheck is the check CommitChecked runs after the renamed files
// are written: each Go package a file was changed in is built again, and a
// failure undoes the rename. A package that did not build before the rename
// is left out, because no build can tell whether the rename broke it; note
// says so, and says when there is nothing to check at all.
func renameBuildCheck(ctx stdctx.Context, root string, prepared []edit.Prepared) (check func(stdctx.Context) error, note string) {
	dirs := map[string]bool{}
	tests := map[string]bool{}
	for _, p := range prepared {
		rel := filepath.ToSlash(p.Path)
		if filepath.IsAbs(p.Path) {
			if r, err := filepath.Rel(root, p.Path); err == nil {
				rel = filepath.ToSlash(r)
			}
		}
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		d := path.Dir(rel)
		dirs[d] = true
		if strings.HasSuffix(rel, "_test.go") {
			tests[d] = true
		}
	}
	if len(dirs) == 0 {
		return nil, "no Go file changed; the rename is checked by parsing only"
	}
	scratch, err := os.MkdirTemp("", "graphlume-rename-")
	if err != nil {
		return nil, fmt.Sprintf("not built: %v", err)
	}
	order := make([]string, 0, len(dirs))
	for d := range dirs {
		order = append(order, d)
	}
	sort.Strings(order)

	type pkg struct {
		dir   string
		tool  *goTool
		tests bool
	}
	var pkgs []pkg
	var skipped []string
	for _, d := range order {
		t := newGoTool(root, d)
		if t == nil {
			_ = os.RemoveAll(scratch)
			return nil, "go is not on PATH; the rename is checked by parsing only"
		}
		ok, _, err := t.build(ctx, tests[d], "", scratch)
		if err != nil || !ok {
			skipped = append(skipped, d)
			continue
		}
		pkgs = append(pkgs, pkg{dir: d, tool: t, tests: tests[d]})
	}
	if len(skipped) > 0 {
		note = fmt.Sprintf("not built after the rename, because they did not build before it: %s", strings.Join(skipped, ", "))
	}
	if len(pkgs) == 0 {
		_ = os.RemoveAll(scratch)
		return nil, note
	}
	return func(ctx stdctx.Context) error {
		defer func() { _ = os.RemoveAll(scratch) }()
		for _, p := range pkgs {
			ok, diag, err := p.tool.build(ctx, p.tests, "", scratch)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("%s in %s failed after the rename:\n%s", buildCommand(p.tests), p.dir, diag)
			}
		}
		return nil
	}, note
}
```

In `internal/cli/rename.go`:
1. Add `NoBuild bool` to `renameOptions`, and register the flag next to `--apply`:
```go
	cmd.Flags().BoolVar(&o.NoBuild, "no-build", false, "with --apply, do not build the changed Go packages after writing (the rename is then checked by parsing only)")
```
2. Add to `renameReport`:
```go
	// BuildCheck says how the written rename was checked: "built" or why not.
	BuildCheck string `json:"build_check,omitempty"`
```
3. In `applyRename`, replace `applied, code, msg := commitOutcome(ed.Commit(ctx, prepared))` with:
```go
	var check func(stdctx.Context) error
	if o.NoBuild {
		rep.BuildCheck = "not built: --no-build"
	} else {
		var note string
		check, note = renameBuildCheck(ctx, s.root, prepared)
		switch {
		case check != nil && note != "":
			rep.BuildCheck = "built; " + note
		case check != nil:
			rep.BuildCheck = "built"
		default:
			rep.BuildCheck = note
		}
	}
	applied, code, msg := commitOutcome(ed.CommitChecked(ctx, prepared, check))
```
Use the variable that holds the project root in `applyRename`'s scope (`s.root`, `g.cfg.RepoRoot`, or whatever `edit.New` was given; `grep -n 'edit.New(' internal/cli/rename.go`).
4. In `commitOutcome`, add a case before `default:`:
```go
	case errors.Is(cause, edit.ErrCheckFailed):
		msg = fmt.Sprintf("the renamed code does not build; every file was restored. A use the rename did not see "+
			"is the usual cause: find it with graphlume search, or rename with --floor low to include weaker edges (%v)", cause)
		code = renameExitRefused
```
5. In the text report, print `rep.BuildCheck` after the applied files, as `fmt.Fprintf(w, "  Build: %s\n", rep.BuildCheck)`, when it is not empty.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./internal/cli/...`
Expected: PASS. Existing rename `--apply` tests on Go fixtures now run `go build`; they pass if their fixtures compile. A fixture without `go.mod` gets a "did not build before" note rather than a failure.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/rename.go internal/cli/rename_check.go internal/cli/rename_check_test.go
git commit -m "rename: --apply builds the changed Go packages and restores every file if the rename broke the build"
```

---

## Task 17: C4 a file the context pack left out is a lead, not a broken contract

**Depends on:** Task 0. **Behind:** `engine.edge_correctness` (for the verify side).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/compile/compile.go:130-140` (`ScopeItem`), `:262-275` (`OutOfScope: outOfScopeItems(pack.Excluded)`), `:377-397` (`outOfScopeItems`);
  - `internal/context/pack.go:75-85` (`Exclusion`: why the ranker left something out);
  - `internal/verify/verify.go:88-100` (`StandingFact`, `StandingLead`), `:520-575` (out-of-scope findings);
  - `internal/verify/verify_test.go:283-315` (`seededContract`, `findingOfKind`).
- Do not touch: how a contract's explicit out-of-scope entries (written by a person, `Origin == ""`) are judged.
- Done when: `go test -race ./internal/compile/... ./internal/verify/...` passes.

**Why:** `pack.Excluded` lists what the context ranker dropped for budget or relevance. `compile` copies it into the contract's `OutOfScope`. `verify` then reports an edit to any of those files as a `fact`, severity `high`, and fails the run. A ranking decision is not an instruction.

**Files:**
- Create: `internal/verify/advisory_test.go`
- Modify: `internal/compile/compile.go`, `internal/verify/verify.go`

- [ ] **Step 1: Write the failing tests**

`internal/verify/advisory_test.go`:
```go
package verify

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/compile"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestARankingExclusionIsALead(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	c := seededContract(t)
	for i := range c.OutOfScope {
		c.OutOfScope[i].Origin = compile.OriginRanking
	}
	rep := verifyOrFail(t, New(), c, []string{controllerPath, servicePath, testPath, reportPath})
	f, ok := findingOfKind(rep, KindOutOfScopeEdit)
	if !ok {
		t.Fatalf("no finding for an edit the ranker had left out: %+v", rep.Findings)
	}
	if f.Standing != StandingLead || f.Severity == "high" {
		t.Fatalf("standing %s severity %s, want a lead below high", f.Standing, f.Severity)
	}
	if !strings.Contains(f.Summary, "context pack") {
		t.Errorf("summary does not say where the exclusion came from: %q", f.Summary)
	}
	if rep.Disposition == DispositionFail {
		t.Error("a ranking exclusion failed the verification")
	}
}

func TestAnExplicitExclusionIsStillAFact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	rep := verifyOrFail(t, New(), seededContract(t), []string{controllerPath, servicePath, testPath, reportPath})
	f, _ := findingOfKind(rep, KindOutOfScopeEdit)
	if f.Standing != StandingFact {
		t.Fatalf("standing %s, want fact for an entry with no origin", f.Standing)
	}
}
```
If `seededContract` returns a value that is not a `compile.Contract`, adapt the loop to its type. If `DispositionFail` is reached through another finding in this fixture (check by running the test with the loop removed), assert instead that the out-of-scope finding alone does not raise the disposition. Do that by comparing against the same fixture with `reportPath` dropped from the changed set.

Add to `internal/compile` (`compile_scope_test.go`, `package compile`):
```go
func TestPackExclusionsAreMarkedAsRanking(t *testing.T) {
	items := outOfScopeItems([]devctx.Exclusion{{Name: "X", Path: "a.go", Reason: "below budget"}})
	if len(items) != 1 || items[0].Origin != OriginRanking {
		t.Fatalf("items = %+v, want one with Origin %q", items, OriginRanking)
	}
}
```
(use the import alias `compile.go` already uses for `internal/context`; `grep -n 'internal/context"' internal/compile/compile.go`.)

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/compile/ -run TestPackExclusions; go test ./internal/verify/ -run 'RankingExclusion|ExplicitExclusion'`
Expected: FAIL with `undefined: OriginRanking` and `unknown field Origin`.

- [ ] **Step 3: Implement**

`internal/compile/compile.go`:
```go
// OriginRanking marks a ScopeItem that came from the context pack's
// exclusions: the ranker left it out for budget or relevance. It is advice,
// not a boundary a person drew.
const OriginRanking = "ranking"
```
Add to `ScopeItem`:
```go
	// Origin is where an out-of-scope entry came from: "" for one a person
	// wrote into the contract, OriginRanking for one the context pack
	// dropped.
	Origin string `json:"origin,omitempty"`
```
and in `outOfScopeItems` build each item with `Origin: OriginRanking`.

`internal/verify/verify.go`, inside the out-of-scope loop, before `out = append(out, Finding{...})`, compute:
```go
		standing, severity := StandingFact, "high"
		summary := fmt.Sprintf("%s was edited, and the contract listed it as out of scope.", p)
		if ex.Origin == compile.OriginRanking && engine.EdgeCorrectness() {
			// The context pack dropped this file when ranking; nobody said
			// not to touch it. Worth a look, not a failed contract.
			standing, severity = StandingLead, "low"
			summary = fmt.Sprintf("%s was edited; the context pack had left it out when ranking (%s), which is not an instruction.", p, orReason(ex.Why))
		}
```
and use `standing`, `severity` and `summary` in the literal. Add:
```go
func orReason(s string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	return "no reason given"
}
```
Check how `Disposition` is computed (`grep -n 'DispositionFail' internal/verify/verify.go`). If it fails on any finding of `KindOutOfScopeEdit` regardless of standing, make it require `StandingFact` for that kind, under the same switch.

`verify` must already import `compile` for the contract type; if not, add it.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/compile/... ./internal/verify/... ./internal/cli/...`
Expected: PASS. Contract golden files that serialise `out_of_scope` gain `"origin": "ranking"`. Regenerate them only through the package's own update flag (`grep -n 'flag.Bool("update' internal/compile/*_test.go`), and list each changed golden file in the report.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/compile/... ./internal/verify/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/compile/compile.go internal/compile/compile_scope_test.go internal/verify/verify.go internal/verify/advisory_test.go internal/compile/testdata
git commit -m "verify: with engine.edge_correctness on, editing a file the context pack merely ranked out is a lead, not a contract failure"
```

---

## Task 18: C4 traversal reports each node's strongest path, by four floor passes

**Depends on:** Task 0. **Behind:** `engine.edge_correctness`.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/graph/traverse.go:20-160` (`Query`, `Node`, `Result`, the doc comment on the confidence bias), `:164-200` (`Traverse`, the CSR branch);
  - `internal/graph/fixture_test.go:1-70` and `:165-180` (`build`, `e`, `withConf`, `nodeByID`);
  - `internal/graph/traverse_test.go:237-290`;
  - `pkg/model/model.go:40-62` (`Confidence.Rank`).
- Do not touch: the single-pass BFS or the CSR walker. The passes wrap them.
- Done when: `go test -race ./internal/graph/... ./internal/capability/... ./internal/context/...` passes.

The File map lists the `Traverse` callers in `capability/impact` and `capability/tests` for this task. They need no change: `Traverse` applies the passes itself when the switch is on. Leave them alone.

**Why:** BFS reports a node at the first depth it reaches it, with the minimum confidence along that path. A node one `low` hop away and also three `exact` hops away is reported as `low`. The doc comment calls the bias intentional ("under-claim, never over-claim"). But `impact` and `tests` then hide real exact reachability behind a guess, and a caller filtering on `high` loses the node entirely when its shortest path is weak.

**Rule:** walk once per floor, from `exact` down to the caller's `MinConfidence`. A node's confidence is the strongest floor at which it is reachable: the best bottleneck over all paths, which is still never an over-claim. Its `Depth` and `Via` come from that pass. Membership and truncation come from the weakest pass, so the node set is the one today's walk returns.

**Files:**
- Create: `internal/graph/floors.go`, `internal/graph/floors_test.go`
- Modify: `internal/graph/traverse.go`

- [ ] **Step 1: Write the failing tests**

`internal/graph/floors_test.go`:
```go
package graph

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// 1 -low-> 4, and 1 -exact-> 2 -exact-> 3 -exact-> 4.
func floorFixture(t *testing.T) *Graph {
	return build(t, []tedge{
		e(1, 4).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	})
}

func TestFloorPassesReportTheStrongestPath(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 5})
	if err != nil {
		t.Fatal(err)
	}
	n := nodeByID(t, res, 4)
	if n.Confidence != model.ConfidenceExact || n.Depth != 3 {
		t.Fatalf("node 4: %s at depth %d, want exact at depth 3 (the all-exact path)", n.Confidence, n.Depth)
	}
	if len(res.Nodes) != 4 {
		t.Fatalf("%d nodes, want 4: the passes change confidence, not membership", len(res.Nodes))
	}
}

func TestFloorPassesRespectTheCallersFloorAndDepth(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if n := nodeByID(t, res, 4); n.Confidence != model.ConfidenceLow || n.Depth != 1 {
		t.Fatalf("node 4 within depth 2: %s at %d, want low at 1 (the exact path is 3 hops)", n.Confidence, n.Depth)
	}
}

func TestSinglePassWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	res, err := floorFixture(t).Traverse(context.Background(), Query{Roots: []int64{1}, MaxNodes: 100, MaxDepth: 5})
	if err != nil {
		t.Fatal(err)
	}
	if n := nodeByID(t, res, 4); n.Confidence != model.ConfidenceLow {
		t.Fatalf("node 4: %s, want low: the switch is off", n.Confidence)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/graph/ -run 'FloorPasses|SinglePassWithTheSwitchOff'`
Expected: FAIL. `TestFloorPassesReportTheStrongestPath` reports node 4 as `low at depth 1`. The other two pass already.

- [ ] **Step 3: Implement**

In `internal/graph/traverse.go`:
1. Add to `Query`:
```go
	// singleFloor is set on the passes floorPasses makes, so they run the
	// plain walk.
	singleFloor bool
```
2. At the top of `Traverse`, before `scans, err := ...`, add:
```go
	if engine.EdgeCorrectness() && !q.singleFloor {
		return g.floorPasses(ctx, q)
	}
```
3. Update the doc comment's bias paragraph: "With engine.edge_correctness on, Traverse walks once per confidence floor and reports each node's strongest path (floors.go)."

`internal/graph/floors.go`:
```go
package graph

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// floorOrder is strongest first.
var floorOrder = []model.Confidence{
	model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow,
}

// floorPasses walks once per confidence floor, from exact down to the
// caller's own floor, and reports each node at the strongest floor that
// reaches it, with that pass's depth and final hop. The weakest pass is the
// walk the caller asked for: it decides which nodes are in the answer and
// whether the answer is truncated. A node a stronger pass reaches is
// therefore reported no weaker than its best path, and never stronger.
//
// It costs up to four walks. Each is bounded by the caller's MaxDepth and
// MaxNodes, and the stronger passes cross fewer edges.
func (g *Graph) floorPasses(ctx context.Context, q Query) (Result, error) {
	floors := make([]model.Confidence, 0, len(floorOrder))
	for _, f := range floorOrder {
		if q.MinConfidence == "" || f.Rank() >= q.MinConfidence.Rank() {
			floors = append(floors, f)
		}
	}
	base := q
	base.singleFloor = true
	weakest, err := g.Traverse(ctx, base)
	if err != nil || len(floors) <= 1 {
		return weakest, err
	}

	at := make(map[int64]int, len(weakest.Nodes))
	for i, n := range weakest.Nodes {
		at[n.SymbolID] = i
	}
	settled := make(map[int64]bool, len(weakest.Nodes))
	// Strongest first: the first pass to reach a node gives its confidence.
	for _, f := range floors[:len(floors)-1] {
		pass := base
		pass.MinConfidence = f
		r, err := g.Traverse(ctx, pass)
		if err != nil {
			return Result{}, err
		}
		for _, n := range r.Nodes {
			i, ok := at[n.SymbolID]
			if !ok || settled[n.SymbolID] {
				continue
			}
			settled[n.SymbolID] = true
			if n.Confidence.Rank() > weakest.Nodes[i].Confidence.Rank() {
				kept := weakest.Nodes[i]
				kept.Confidence, kept.Depth, kept.Via, kept.cost = n.Confidence, n.Depth, n.Via, n.cost
				weakest.Nodes[i] = kept
			}
		}
	}
	sort.Slice(weakest.Nodes, func(i, j int) bool {
		a, b := weakest.Nodes[i], weakest.Nodes[j]
		if a.Depth != b.Depth {
			return a.Depth < b.Depth
		}
		return a.SymbolID < b.SymbolID
	})
	return weakest, nil
}
```
Import `internal/engine` in `traverse.go`.

At plan time `Node` holds `SymbolID`, `Depth`, `Via`, `Confidence` and the unexported `cost`, and all four path fields are copied together. If a field has been added since, copy it with them; never mix fields from two passes.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/graph/... ./internal/capability/... ./internal/context/...`
Expected: PASS. Existing tests run with the switch off and see the single pass.

- [ ] **Step 5: Vet, lint, benchmark**

Run: `go vet ./... && golangci-lint run ./internal/graph/...`
Then `go test -run=NONE -bench=Traverse -benchtime=3x ./internal/graph/` once with the switch off and once with `GRAPHLUME_BENCH_EDGE=1`. To support that, add `if os.Getenv("GRAPHLUME_BENCH_EDGE") == "1" { defer engine.SwapEdgeCorrectness(true)() }` at the top of the traverse benchmark. Report both numbers. Expected: at most 4x, usually under 2x, because the stronger passes are smaller.

- [ ] **Step 6: Commit**

```bash
git add internal/graph/floors.go internal/graph/floors_test.go internal/graph/traverse.go internal/graph/bench_test.go
git commit -m "impact: with engine.edge_correctness on, a reachable symbol is reported at its strongest path, not its shortest"
```

---

## Task 19: C5 a typed resolution reason, and consumers that use it

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/resolve/infer/shaped.go:85-112` (the `rule*` constants);
  - `internal/resolve/infer/guided.go:400-418` (`claimsRepositoryUniqueness`, the one consumer that parses reason text);
  - `internal/resolve/infer/resolver.go:548-560`, `:900-908`, `:1353-1360`, `:1388-1392` (reasons built and suffixed with `+=`);
  - `grep -rhn 'candidate{[^}]*"' internal/resolve/infer/*.go | grep -v _test` (the literal reasons outside the constants).
- Do not touch: any rule site. Correction 10: threading the enum through about 20 rule files is out of scope. This task adds the type, the classifier and the consumer switch. W8 calibration groups precision by `ClassifyReason`.
- Done when: `go test -race ./internal/resolve/...` passes.

**Files:**
- Create: `internal/resolve/infer/reason.go`, `internal/resolve/infer/reason_test.go`
- Modify: `internal/resolve/infer/guided.go`

- [ ] **Step 1: Write the failing tests**

`internal/resolve/infer/reason_test.go`:
```go
package infer

import (
	"os"
	"regexp"
	"testing"
)

func TestEveryRuleConstantHasAReason(t *testing.T) {
	src, err := os.ReadFile("shaped.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^\s*(rule[A-Z]\w*)\s*=\s*"([^"]+)"`)
	found := re.FindAllStringSubmatch(string(src), -1)
	if len(found) < 20 {
		t.Fatalf("found %d rule constants; the pattern no longer matches shaped.go", len(found))
	}
	for _, m := range found {
		if got := ClassifyReason(m[2]); got == ReasonUnknown {
			t.Errorf("%s (%q) classifies as unknown", m[1], m[2])
		}
	}
}

func TestClassifyReasonIgnoresSuffixes(t *testing.T) {
	cases := map[string]ResolutionReason{
		ruleOnlyMember: ReasonOnlyMember,
		ruleOnlyMember + "; this index does not record what the call was made on, re-index to bind it properly": ReasonOnlyMember,
		"unique name in repository, no import evidence":                                                          ReasonUniqueName,
		ruleSameFile + " (2 of 3)":                                                                                 ReasonSameFile,
		"something no rule says":                                                                                   ReasonUnknown,
	}
	for text, want := range cases {
		if got := ClassifyReason(text); got != want {
			t.Errorf("ClassifyReason(%q) = %s, want %s", text, got, want)
		}
	}
}

// TestUniquenessIsUnchanged: the consumer moved from prefixes to the enum;
// the set of reasons it refuses on a retry is exactly what it was.
func TestUniquenessIsUnchanged(t *testing.T) {
	for _, text := range []string{"unique name in repository, no import evidence", ruleOnlyMember, ruleOnlyType, ruleOnlyFree, ruleExtension} {
		if !claimsRepositoryUniqueness(text) {
			t.Errorf("%q no longer claims repository uniqueness", text)
		}
	}
	for _, text := range []string{ruleSameFile, ruleImportedByName, "unique name in service subproject", "the only macro of this name in the repository"} {
		if claimsRepositoryUniqueness(text) {
			t.Errorf("%q now claims repository uniqueness", text)
		}
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/resolve/infer/ -run 'RuleConstantHasAReason|ClassifyReason|UniquenessIsUnchanged'`
Expected: FAIL with `undefined: ClassifyReason` and `undefined: ReasonUnknown`.

- [ ] **Step 3: Implement**

`internal/resolve/infer/reason.go`:
```go
package infer

import "strings"

// ResolutionReason is the rule that bound a reference, as a value rather
// than the text stored on the edge. The text stays what it is (it is what a
// person reads, and rules append qualifiers to it); ClassifyReason maps it
// back to the rule, so precision can be grouped by rule and a consumer can
// ask what a rule claims without parsing prose.
type ResolutionReason uint8

// The reasons, one per rule. Append only: the numbers are not stored, but
// tests and calibration tables name them.
const (
	ReasonUnknown ResolutionReason = iota
	ReasonEnclosingScope
	ReasonSameFile
	ReasonSameFileSeveral
	ReasonSameFileOtherType
	ReasonRequiredOtherType
	ReasonEnclosingType
	ReasonNestedType
	ReasonSamePackage
	ReasonSameDirectory
	ReasonSameModuleDirectory
	ReasonImportedByName
	ReasonReExported
	ReasonStaticImport
	ReasonQualifiedModule
	ReasonQualifiedPackage
	ReasonQualifiedFile
	ReasonOwnExports
	ReasonImportedObject
	ReasonStatedType
	ReasonNamedType
	ReasonConstructs
	ReasonExtension
	ReasonNamedAfterType
	ReasonOnlyMember
	ReasonOnlyType
	ReasonOnlyFree
	ReasonUniqueName
	ReasonUniqueInSubproject
	ReasonOnlyMacro
	ReasonOnlyCommand
	ReasonMultipleImports
	ReasonReceiverType
	ReasonTypeGlobal
	ReasonSingleImportedPackage
	ReasonClassImport
	ReasonConftest
	ReasonUsedModule
	ReasonMacroSameFile
	ReasonModuleOutput
)

// reasonTable maps the stable head of each reason text to its rule. Longer
// heads come first where one head starts another ("defined in the same file"
// is a prefix of nothing else, but "several definitions in the same file"
// and "the only ..." are distinct heads that must not shadow each other).
var reasonTable = []struct {
	head   string
	reason ResolutionReason
	name   string
}{
	{ruleEnclosingScope, ReasonEnclosingScope, "enclosing_scope"},
	{ruleSameFileSeveral, ReasonSameFileSeveral, "same_file_several"},
	{ruleSameFileOtherType, ReasonSameFileOtherType, "same_file_other_type"},
	{ruleSameFile, ReasonSameFile, "same_file"},
	{ruleRequiredOtherType, ReasonRequiredOtherType, "required_other_type"},
	{ruleEnclosingType, ReasonEnclosingType, "enclosing_type"},
	{ruleNestedType, ReasonNestedType, "nested_type"},
	{ruleSamePackage, ReasonSamePackage, "same_package"},
	{"same directory", ReasonSameDirectory, "same_directory"},
	{"declared in a file of the same module directory", ReasonSameModuleDirectory, "same_module_directory"},
	{ruleImportedByName, ReasonImportedByName, "imported_by_name"},
	{ruleReExported, ReasonReExported, "re_exported"},
	{ruleStaticImport, ReasonStaticImport, "static_import"},
	{ruleQualifiedModule, ReasonQualifiedModule, "qualified_module"},
	{ruleQualifiedPackage, ReasonQualifiedPackage, "qualified_package"},
	{ruleQualifiedFile, ReasonQualifiedFile, "qualified_file"},
	{ruleOwnExports, ReasonOwnExports, "own_exports"},
	{ruleImportedObject, ReasonImportedObject, "imported_object"},
	{ruleStatedType, ReasonStatedType, "stated_type"},
	{ruleNamedType, ReasonNamedType, "named_type"},
	{ruleConstructs, ReasonConstructs, "constructs"},
	{ruleExtension, ReasonExtension, "extension"},
	{ruleNamedAfterType, ReasonNamedAfterType, "named_after_type"},
	{ruleOnlyMember, ReasonOnlyMember, "only_member"},
	{ruleOnlyType, ReasonOnlyType, "only_type"},
	{ruleOnlyFree, ReasonOnlyFree, "only_free"},
	{"unique name in repository", ReasonUniqueName, "unique_name"},
	{"unique name in service subproject", ReasonUniqueInSubproject, "unique_in_subproject"},
	{"the only macro of this name in the repository", ReasonOnlyMacro, "only_macro"},
	{"the only command of that name in the repository", ReasonOnlyCommand, "only_command"},
	{"multiple matches among imports", ReasonMultipleImports, "multiple_imports"},
	{"receiver type matches", ReasonReceiverType, "receiver_type"},
	{"receiver matches", ReasonReceiverType, "receiver_type"},
	{"a type global by name", ReasonTypeGlobal, "type_global"},
	{"single match in an imported package", ReasonSingleImportedPackage, "single_imported_package"},
	{"the class an import names", ReasonClassImport, "class_import"},
	{"defined in ancestor conftest.py", ReasonConftest, "conftest"},
	{"defined by a module this one `use`s", ReasonUsedModule, "used_module"},
	{"macro defined in the same file", ReasonMacroSameFile, "macro_same_file"},
	{"the output of the module whose source the block names", ReasonModuleOutput, "module_output"},
}

// ClassifyReason returns the rule a stored reason text came from, or
// ReasonUnknown. Qualifiers a rule appends (after ";", "," or " (") do not
// change the answer.
func ClassifyReason(text string) ResolutionReason {
	best, bestLen := ReasonUnknown, 0
	for _, e := range reasonTable {
		if len(e.head) > bestLen && strings.HasPrefix(text, e.head) {
			best, bestLen = e.reason, len(e.head)
		}
	}
	return best
}

// String is the reason's stable name, for calibration tables and JSON.
func (r ResolutionReason) String() string {
	for _, e := range reasonTable {
		if e.reason == r {
			return e.name
		}
	}
	return "unknown"
}

// ClaimsRepositoryUniqueness reports whether the rule rests on "the only one
// in the repository", which a candidate set chosen by the source (the
// guided second look) cannot show.
//
// The set is the one claimsRepositoryUniqueness used before this type
// existed. ReasonOnlyMacro and ReasonOnlyCommand make the same kind of claim
// and are not in it; adding them changes what the guided pass binds, which
// is W8's calibration call, not a refactor's.
func (r ResolutionReason) ClaimsRepositoryUniqueness() bool {
	switch r {
	case ReasonUniqueName, ReasonOnlyMember, ReasonOnlyType, ReasonOnlyFree, ReasonExtension:
		return true
	}
	return false
}
```
`ClassifyReason` picks the longest matching head, so table order does not matter. Keep the comment above the table accurate: replace its second sentence with "ClassifyReason takes the longest head that matches, so a head that starts another cannot shadow it."

In `internal/resolve/infer/guided.go`, replace the body of `claimsRepositoryUniqueness` with:
```go
	return ClassifyReason(reason).ClaimsRepositoryUniqueness()
```
Remove the `strings` import from `guided.go` if it becomes unused.

Before running, check every head in the table against the source with `grep -rn '"<head>' internal/resolve/infer/*.go`. A head copied wrongly classifies as unknown, and only the constant-scan test would catch that for the `rule*` entries.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/resolve/...`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/resolve/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/resolve/infer/reason.go internal/resolve/infer/reason_test.go internal/resolve/infer/guided.go
git commit -m "resolve: every heuristic edge's reason maps to a named rule, so precision can be measured per rule"
```

---

## Task 20: C5 bookkeeping: `prior_detail`, a `ClearCompilerProof` that restores, truncation counters, correct comments

**Depends on:** Task 19 (the restored detail is what `ClassifyReason` reads). Migration numbering: see "Migration numbers". If Task 2 has landed, this is Task 2's number + 1.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/store/migrations/0001_schema.sql:185-206` (edges `prior_confidence`, `prior_source`) and `:280-305` (`symbol_references.resolution`, `prior_resolution`);
  - `internal/registry/upgrade.go:85-115` (`upgradeBatchSQL`);
  - `internal/registry/retract.go:35-110` (restore on retraction sets `detail = 'restored: ...'`);
  - `internal/registry/compilerproof.go:20-50` (`ClearCompilerProof`) and `:122-175` (`MarkRuledOut`, which moves a resolver binding to `prior_resolution`);
  - `internal/registry/candidates.go:45-55`, `:270-335` (`fetch`), `:390-410` (`CandidateStats`);
  - `internal/resolve/infer/language.go:418-428`, `internal/resolve/infer/resolver.go:46-56`, `internal/pipeline/resolve.go:125-135`;
  - `internal/registry/registry_test.go:24-35` (`newTestRegistry`).
- Do not touch: shipped migrations.
- Done when: `go test -race ./internal/store/... ./internal/registry/... ./internal/resolve/... ./internal/pipeline/...` passes.

**Defects fixed:**
1. An upgrade overwrites `detail` and keeps no copy. A retraction then restores confidence and source but sets the detail to a fixed sentence, so the resolver's reason is lost for good. Calibration (W8) and `ClassifyReason` cannot score the restored edge.
2. `ClearCompilerProof` resets `resolution_source` only. A reference that `MarkRuledOut` unbound stays `unresolved` with no binding. The next import, which may not rule it out, never sees it bound again, and nothing re-resolves it.
3. The candidate cache cuts each name at `perName` rows and nothing counts how often.
4. Two comments say the cache holds `MaxCandidates+1` rows per name. It holds `DefaultPerNameLimit` (1,000).

**Files:**
- Create: `internal/store/migrations/00NN_edges_prior_detail.sql`, `internal/registry/priordetail_test.go`, `internal/registry/clearproof_test.go`
- Modify: `internal/registry/upgrade.go`, `internal/registry/retract.go`, `internal/registry/compilerproof.go`, `internal/registry/candidates.go`, `internal/registry/candidates_test.go`, `internal/resolve/infer/language.go`, `internal/resolve/infer/resolver.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/priordetail_test.go`:
```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestRetractionRestoresTheResolversReason: an edge the compiler upgraded and
// then stopped proving goes back to the resolver's claim, reason included.
func TestRetractionRestoresTheResolversReason(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "a." + name,
			Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := mk("A", 1), mk("B", 5)
	ev := model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceInferred,
		Detail: "defined in the same file"}
	if _, err := w.AddEdge(ctx, &model.Edge{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceMedium, Evidence: ev}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	up := ev
	up.Source, up.Detail = model.SourceCompiler, "scip: test"
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Evidence: up}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RetractStaleNoting(ctx, run.ID, "scip: test", map[EdgeKey]struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	var conf, detail, prior string
	if err := db.QueryRowContext(ctx, `SELECT confidence, detail, prior_detail FROM edges WHERE src_id = ? AND dst_id = ?`, a, b).
		Scan(&conf, &detail, &prior); err != nil {
		t.Fatal(err)
	}
	if conf != "medium" || detail != "defined in the same file" || prior != "" {
		t.Fatalf("after retraction: confidence %q detail %q prior_detail %q; want medium, the resolver's reason, and an empty prior", conf, detail, prior)
	}
}
```
Check the real field names before running: `model.Symbol.Range`, `model.Evidence`, `model.SourceInferred` (`grep -n 'Source[A-Z][a-z]* *SourceType' pkg/model/model.go`), and the `detail` column name in `edges` (`grep -n 'detail' internal/store/migrations/0001_schema.sql | head`).

`internal/registry/clearproof_test.go`:
```go
package registry

import (
	"context"
	"testing"
)

// TestClearCompilerProofPutsBackWhatItTookAway: MarkRuledOut unbound a
// reference the resolver had bound. Clearing the proof makes it pending
// again, so the next resolve decides it afresh instead of leaving it
// unresolved because of an index that is gone.
func TestClearCompilerProofPutsBackWhatItTookAway(t *testing.T) {
	ctx := context.Background()
	r, runID, refIDs := seedRuledOutReferences(t)

	if _, _, err := r.MarkRuledOut(ctx, refIDs); err != nil {
		t.Fatal(err)
	}
	if err := r.ClearCompilerProof(ctx, runID); err != nil {
		t.Fatal(err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT resolution, prior_resolution, resolution_source FROM symbol_references WHERE id IN (?, ?)`, refIDs[0], refIDs[1])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]int{}
	for rows.Next() {
		var res, prior, src string
		if err := rows.Scan(&res, &prior, &src); err != nil {
			t.Fatal(err)
		}
		if prior != "" || src != "" {
			t.Errorf("prior_resolution %q resolution_source %q left behind", prior, src)
		}
		got[res]++
	}
	// refIDs[0] was resolved (now pending, to be re-bound); refIDs[1] was
	// ambiguous (back to ambiguous).
	if got["pending"] != 1 || got["ambiguous"] != 1 {
		t.Fatalf("resolutions after clearing = %v, want one pending and one ambiguous", got)
	}
}
```
Write `seedRuledOutReferences(t) (*Registry, int64, []int64)` in the same file. It returns a committed run with two `symbol_references`: one `resolution='resolved'` with a `resolved_symbol_id`, one `resolution='ambiguous'`, both with `resolution_source=''`. Copy the INSERTs from `seedResolutions` in `internal/registry/references_test.go:27`. That helper already builds references with chosen resolutions; call it if its signature fits.

Add to `internal/registry/candidates_test.go`:
```go
func TestCandidateCacheCountsNamesCutAtTheCap(t *testing.T) {
	r, runID := seedDefinitions(t, "build", 5)
	c := NewCandidateCache(r, runID, 0, 3)
	if _, err := c.Candidates(context.Background(), []string{"build"}); err != nil {
		t.Fatal(err)
	}
	if got := c.Stats().Truncated; got != 1 {
		t.Fatalf("Truncated = %d, want 1: one name was cut at 3 of its 5 rows", got)
	}
}
```
(`seedDefinitions` is in `guided_test.go:12`; add `"context"` to the imports if missing.)

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/registry/ -run 'RetractionRestores|ClearCompilerProofPutsBack|CountsNamesCut'`
Expected: FAIL. `no such column: prior_detail`; the cleared reference stays `unresolved`; `Truncated` is undefined.

- [ ] **Step 3: Implement**

`internal/store/migrations/00NN_edges_prior_detail.sql`:
```sql
-- 00NN_edges_prior_detail: the detail an edge carried before its first
-- upgrade, beside prior_confidence and prior_source. A retraction restores all
-- three, so the resolver's reason (what calibration groups precision by)
-- survives a compiler pass that agreed with it and then stopped proving it.
-- '' means no upgrade touched the row, as for the other two.
ALTER TABLE edges ADD COLUMN prior_detail TEXT NOT NULL DEFAULT '';
```

`internal/registry/upgrade.go`, `upgradeBatchSQL`: add after the `prior_source` assignment:
```sql
	       prior_detail     = CASE WHEN prior_confidence = '' THEN detail
	                               ELSE prior_detail END,
```
The order matters: SQLite evaluates every right-hand side against the old row, so `prior_confidence = ''` still sees the pre-update value in all three CASEs.

`internal/registry/retract.go:98`, replace the restore statement with:
```go
				UPDATE edges SET confidence = prior_confidence, source = prior_source,
				       detail = CASE WHEN prior_detail <> '' THEN prior_detail
				                     ELSE 'restored: the compiler pass no longer proves this edge' END,
				       prior_confidence = '', prior_source = '', prior_detail = ''
				 WHERE id = ?
```
An edge upgraded before this migration has an empty `prior_detail` and keeps the old sentence.

`internal/registry/compilerproof.go` `ClearCompilerProof`, replace the `UPDATE symbol_references` statement with:
```go
	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET resolution        = CASE WHEN prior_resolution = 'resolved' THEN 'pending'
		                                WHEN prior_resolution <> ''        THEN prior_resolution
		                                ELSE resolution END,
		       prior_resolution  = '',
		       resolution_source = ''
		 WHERE index_run_id = ? AND resolution_source IN (?, ?)`, runID,
		ResolutionSourceRuledOut, ResolutionSourceInstalled); err != nil {
```
Update the doc comment: "A reference a ruling unbound goes back to pending, so the resolve that follows binds it again unless the new indexes rule it out again; any other ruled-out reference gets back the verdict it had."

Check that the resolve following `ClearCompilerProof` re-resolves `pending` references (`grep -n "ClearCompilerProof(" internal --include='*.go' -r` and read the caller). If it only resolves references of changed files, `pending` rows elsewhere would stay pending. In that case, also clear `resolved_symbol_id` explicitly and report this as a gap; do not widen the resolve in this task.

`internal/registry/candidates.go`:
- Add `truncated int` to `CandidateCache`, `Truncated int` to `CandidateStats` with the comment `// Truncated counts names whose rows stopped at the per-name cap: their candidate lists may be incomplete.`, and `Truncated: c.truncated,` in `Stats()`.
- In `fetch`, count rows per name while scanning (`perNameSeen := map[string]int{}`; `perNameSeen[e.Name]++`), and after the loop: `for _, n := range perNameSeen { if n >= c.perName { c.truncated++ } }`.

Comments:
- `internal/resolve/infer/language.go:420-427` and `internal/resolve/infer/resolver.go:48-54`: replace "internal/pipeline sizes its candidate cache at MaxCandidates+1 rows per name" with "internal/pipeline reads up to registry.DefaultPerNameLimit (1,000) rows per name, far above this ceiling, so narrowing by receiver sees the full set". Keep the sentence about `TestSpecsRespectCandidateCap`.
- If W1 already fixed them (`git log -S'MaxCandidates+1' --oneline -- internal/resolve/infer`), skip this step and say so.

Log the counter where the pipeline already logs candidate cache stats (`grep -n 'Stats()' internal/pipeline/resolve.go`), as `"candidate_names_truncated", st.Truncated`. If it logs none, add one debug line after resolution.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/store/... ./internal/registry/... ./internal/resolve/... ./internal/pipeline/...`
Expected: PASS. A store test pinning the latest schema version needs the new number.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/store/... ./internal/registry/... ./internal/resolve/... ./internal/pipeline/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/store/migrations/ internal/registry/upgrade.go internal/registry/retract.go internal/registry/compilerproof.go internal/registry/candidates.go internal/registry/candidates_test.go internal/registry/priordetail_test.go internal/registry/clearproof_test.go internal/resolve/infer/language.go internal/resolve/infer/resolver.go internal/pipeline/resolve.go
git commit -m "resolve: a retracted compiler edge gets back the resolver's reason, and clearing compiler proof re-binds what it had unbound"
```

---

## Task 21: C6 the go/types scope rule, as a pure function

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/gotypes.go:17-100` (`GoTypesOptions`, `CheckGoTypes`);
  - `internal/resolve/gotypes/loader.go:20-40` (`Options.Files`: only directories holding one of these files are loaded).
- Do not touch: anything else. Task 22 wires this in.
- Done when: `go test -race ./internal/pipeline/ -run GoTypesScope` passes.

**Rule:** after a Go edit, the packages whose type-checked facts can change are:
1. the dirty packages (a file in them changed);
2. every package that imports a package in the set, transitively. Their calls into it may now bind differently or not compile;
3. every package that declares an interface with a method whose name was added or removed in a dirty package. A type may have started or stopped satisfying it;
4. the reverse importers of the packages from rule 3, transitively, because their calls through that interface may now dispatch to a different set of methods.

Rule 4 matters: a call through an interface is recorded in the caller's file, and that caller imports the interface's package, not the implementation's.

**Files:**
- Create: `internal/pipeline/gotypesscope.go`, `internal/pipeline/gotypesscope_test.go`

- [ ] **Step 1: Write the failing test**

`internal/pipeline/gotypesscope_test.go`:
```go
package pipeline

import (
	"reflect"
	"testing"
)

// Packages: core (interface Store with Get), impl (implements Store, imports
// core), api (imports impl), cli (imports api), use (calls through core.Store,
// imports core), other (unrelated).
func scopeFixture() []GoPackage {
	return []GoPackage{
		{Dir: "core", ImportPath: "m/core", Files: []string{"core/store.go"}, InterfaceMethods: map[string]bool{"Get": true}},
		{Dir: "impl", ImportPath: "m/impl", Files: []string{"impl/db.go"}, Imports: []string{"m/core"}},
		{Dir: "api", ImportPath: "m/api", Files: []string{"api/h.go"}, Imports: []string{"m/impl"}},
		{Dir: "cli", ImportPath: "m/cli", Files: []string{"cli/main.go"}, Imports: []string{"m/api"}},
		{Dir: "use", ImportPath: "m/use", Files: []string{"use/u.go"}, Imports: []string{"m/core"}},
		{Dir: "other", ImportPath: "m/other", Files: []string{"other/o.go"}},
	}
}

func TestGoTypesScopeTakesReverseImporters(t *testing.T) {
	got := GoTypesScope(scopeFixture(), []string{"impl/db.go"}, nil)
	want := []string{"api/h.go", "cli/main.go", "impl/db.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scope = %v, want %v", got, want)
	}
}

func TestGoTypesScopeTakesInterfacesAChangedMethodCanSatisfy(t *testing.T) {
	got := GoTypesScope(scopeFixture(), []string{"impl/db.go"}, map[string]bool{"Get": true})
	want := []string{"api/h.go", "cli/main.go", "core/store.go", "impl/db.go", "use/u.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scope = %v, want %v (core declares Store.Get; use calls through it)", got, want)
	}
}

func TestGoTypesScopeOfAFileInNoKnownPackageIsEverything(t *testing.T) {
	if got := GoTypesScope(scopeFixture(), []string{"new/n.go"}, nil); got != nil {
		t.Fatalf("scope = %v, want nil (check everything): a file in a package the index has not seen", got)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/pipeline/ -run GoTypesScope`
Expected: FAIL with `undefined: GoPackage` and `undefined: GoTypesScope`.

- [ ] **Step 3: Implement**

`internal/pipeline/gotypesscope.go`:
```go
package pipeline

import (
	"path"
	"sort"
)

// GoPackage is what the scope rule needs to know about one Go package
// (one directory) in the index.
type GoPackage struct {
	// Dir is the package directory, repository-relative and slash-separated.
	Dir string
	// ImportPath is the package's import path; "" when no go.mod covers it.
	ImportPath string
	// Files are the package's indexed Go files.
	Files []string
	// Imports are the import paths its files import.
	Imports []string
	// InterfaceMethods are the method names its interfaces declare.
	InterfaceMethods map[string]bool
}

// GoTypesScope returns the Go files to type-check after the files in dirty
// changed, sorted, or nil to check everything. changedMethods are the method
// names added or removed in the dirty files.
//
// See Task 21 of the W3 plan for the four rules. Nil (everything) is returned
// when a dirty file is in no known package: a new package's importers cannot
// be known from the index yet.
func GoTypesScope(pkgs []GoPackage, dirty []string, changedMethods map[string]bool) []string {
	byDir := make(map[string]int, len(pkgs))
	byImport := make(map[string]int, len(pkgs))
	importers := make(map[string][]int, len(pkgs))
	for i, p := range pkgs {
		byDir[p.Dir] = i
		if p.ImportPath != "" {
			byImport[p.ImportPath] = i
		}
	}
	for i, p := range pkgs {
		for _, imp := range p.Imports {
			importers[imp] = append(importers[imp], i)
		}
	}

	in := make(map[int]bool)
	var queue []int
	add := func(i int) {
		if !in[i] {
			in[i] = true
			queue = append(queue, i)
		}
	}
	for _, f := range dirty {
		i, ok := byDir[path.Dir(f)]
		if !ok {
			return nil
		}
		add(i)
	}
	if len(changedMethods) > 0 {
		for i, p := range pkgs {
			for m := range p.InterfaceMethods {
				if changedMethods[m] {
					add(i)
					break
				}
			}
		}
	}
	// Reverse importers, transitively, of everything in the set so far.
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		if ip := pkgs[i].ImportPath; ip != "" {
			for _, j := range importers[ip] {
				add(j)
			}
		}
	}

	var files []string
	for i := range in {
		files = append(files, pkgs[i].Files...)
	}
	sort.Strings(files)
	return files
}
```
`byImport` is unused in this version. Remove it if `go vet` or the linter flags it.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./internal/pipeline/ -run GoTypesScope`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./internal/pipeline/ && golangci-lint run ./internal/pipeline/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/gotypesscope.go internal/pipeline/gotypesscope_test.go
git commit -m "resolve: the rule for which Go packages a change can affect, for a scoped type check"
```

---

## Task 22: C6 wire the scoped type check, and retract only in the checked files

**Depends on:** Tasks 0 and 21, and master plan pre-flight D1 (`incremental_slices.go` committed). **Behind:** `engine.gotypes_scope: affected` (default `full`).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/gotypes.go` (whole file);
  - `internal/pipeline/incremental.go:500-540` (where `goTouched` / `owesTypes` decide on the type check);
  - `internal/pipeline/incremental_slices.go:240-270`;
  - `internal/cli/resolve.go:240-250` (full resolve: stays full);
  - `internal/resolve/scipimport/import.go:250-290` (`Importer`, `MarkScope`), `:340-345` (`NewImporter`), `:900-915` (the retraction call);
  - `internal/registry/retract.go:40-110`;
  - `internal/registry/reresolve.go:290-320` and `internal/registry/depcalls.go:135-160` (import queries);
  - `internal/analyze/api/gomount.go:310-325` (`GoModulePath`).
- Do not touch: `cli/resolve.go`. A full resolve always checks everything.
- Done when: `go test -race ./internal/pipeline/... ./internal/registry/... ./internal/resolve/...` passes.

**Why the retraction:** `ImportFacts` ends with `RetractStaleNoting(detail=gotypes.Detail)`, which deletes every `gotypes` edge in the run that this import did not write (Correction 9). A scoped check writes edges only for the scoped files. Unscoped retraction would delete the proof in every other file.

**Files:**
- Create: `internal/registry/gopackages.go`, `internal/registry/gopackages_test.go`, `internal/pipeline/gotypes_scoped_test.go`
- Modify: `internal/registry/retract.go`, `internal/resolve/scipimport/import.go`, `internal/pipeline/gotypes.go`, `internal/pipeline/incremental.go`, `internal/pipeline/incremental_slices.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/gopackages_test.go`: build a run with three Go files through `NewWriter`, add imports with the writer's import method (`grep -n 'func (w \*Writer) Add' internal/registry/*.go`), one interface symbol `core.Store` and one method symbol `core.Store.Get` in `core/store.go`. Then assert:
```go
	pkgs, err := r.GoPackages(ctx, run.ID, map[string]string{"": "m"})
	// want: Dir "core" ImportPath "m/core" InterfaceMethods {"Get"}; Dir "impl" Imports contains "m/core".
```
Before writing it, confirm how the Go parser names an interface method's FQN: run `go test ./internal/parse/ -run Go -v 2>&1 | grep -i interface | head`, or read the Go extractor (`grep -n 'interface' internal/parse/lang_go*.go | head`). The SQL below assumes `<interface fqn>.<method name>`. If the parser uses another form, adapt the join and say so in the report.

Add to `internal/registry/priordetail_test.go` (or a new `retractin_test.go`):
```go
func TestScopedRetractionLeavesOtherFilesAlone(t *testing.T) {
	// Two compiler edges with detail "gotypes", one evidenced in a.go and one
	// in b.go. RetractStaleIn with files {a.go} and an empty keep set deletes
	// the a.go edge only.
}
```
Write the fixture in the same way as `TestRetractionRestoresTheResolversReason` (Task 20), inserting compiler edges through `UpgradeEdges` with no prior heuristic edge, which inserts them.

`internal/pipeline/gotypes_scoped_test.go`:
```go
package pipeline

import "testing"

func TestCheckGoTypesScopedKeepsProofOutsideTheScope(t *testing.T) {
	// Build a two-package module on disk (go.mod; a/a.go calls b.F; c/c.go
	// with its own call), index it with the full pipeline as gotypes_test.go
	// does, and run CheckGoTypes once unscoped: record the gotypes edge count.
	// Run it again with GoTypesOptions{Files: []string{"a/a.go", "b/b.go"}}:
	// the edges evidenced in c/c.go must still be there, and the count is
	// unchanged.
}
```
Copy the module and index set-up from `internal/pipeline/gotypes_test.go` (`grep -n '^func Test' internal/pipeline/gotypes_test.go`); it already indexes a small module and calls `CheckGoTypes`.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/registry/ -run 'GoPackages|ScopedRetraction'; go test ./internal/pipeline/ -run TestCheckGoTypesScoped`
Expected: FAIL. `GoPackages`, `RetractStaleIn` and `GoTypesOptions.Files` are undefined. Once `Files` exists but the retraction is not scoped, the pipeline test fails with edges in `c/c.go` deleted.

- [ ] **Step 3: Implement**

`internal/registry/retract.go`, add:
```go
// RetractStaleIn is RetractStaleNoting limited to edges whose evidence is in
// one of files: what a compiler pass over those files alone can speak for.
// A nil files means every file.
func (r *Registry) RetractStaleIn(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string)) (RetractStats, error) {
	return r.retractStale(ctx, runID, detail, keep, files, touched)
}
```
Rename the body of `RetractStaleNoting` into `retractStale(..., files map[string]struct{}, ...)`. In its scan loop, after the `keep` check, add:
```go
		if files != nil {
			if _, ok := files[file]; !ok {
				continue
			}
		}
```
`RetractStaleNoting` becomes `return r.retractStale(ctx, runID, detail, keep, nil, touched)`.

`internal/resolve/scipimport/import.go`:
- Add `retractIn map[string]struct{}` to `Importer`, and:
```go
// LimitRetraction makes the import retract stale edges only in files: a
// compiler pass over some files cannot speak for the others. Nil (the
// default) retracts across the run.
func (imp *Importer) LimitRetraction(files []string) {
	if files == nil {
		imp.retractIn = nil
		return
	}
	imp.retractIn = make(map[string]struct{}, len(files))
	for _, f := range files {
		imp.retractIn[f] = struct{}{}
	}
}
```
- At `:911`, replace `imp.reg.RetractStaleNoting(ctx, imp.runID, mode.detail, written, touched)` with `imp.reg.RetractStaleIn(ctx, imp.runID, mode.detail, written, imp.retractIn, touched)`.
- Read `withdrawContradicted` (`:1007`). If it withdraws edges outside the `checked` files, guard it with the same set. If it already works only on `checked`, leave it.

`internal/registry/gopackages.go`:
```go
package registry

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

// GoPackageFacts is one Go package directory as the index holds it.
type GoPackageFacts struct {
	Dir              string
	ImportPath       string
	Files            []string
	Imports          []string
	InterfaceMethods map[string]bool
}

// GoPackages groups the run's Go files by directory, with each directory's
// imports and the method names its interfaces declare. modules maps a module
// directory ("" for the root) to its module path; a package's import path is
// the module path joined with its directory relative to the nearest module.
func (r *Registry) GoPackages(ctx context.Context, runID int64, modules map[string]string) ([]GoPackageFacts, error) {
	byDir := map[string]*GoPackageFacts{}
	get := func(dir string) *GoPackageFacts {
		p, ok := byDir[dir]
		if !ok {
			p = &GoPackageFacts{Dir: dir, ImportPath: importPathOf(dir, modules), InterfaceMethods: map[string]bool{}}
			byDir[dir] = p
		}
		return p
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, COALESCE(fi.path, '')
		  FROM files f LEFT JOIN file_imports fi ON fi.file_id = f.id AND fi.index_run_id = f.index_run_id
		 WHERE f.index_run_id = ? AND f.language = 'go'`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: go packages: %w", err)
	}
	seenFile := map[string]bool{}
	seenImport := map[string]map[string]bool{}
	for rows.Next() {
		var file, imp string
		if err := rows.Scan(&file, &imp); err != nil {
			_ = rows.Close()
			return nil, err
		}
		dir := path.Dir(file)
		p := get(dir)
		if !seenFile[file] {
			seenFile[file] = true
			p.Files = append(p.Files, file)
		}
		if imp != "" {
			if seenImport[dir] == nil {
				seenImport[dir] = map[string]bool{}
			}
			if !seenImport[dir][imp] {
				seenImport[dir][imp] = true
				p.Imports = append(p.Imports, imp)
			}
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	rows, err = r.db.QueryContext(ctx, `
		SELECT f.path, m.name
		  FROM symbols m
		  JOIN symbols i ON i.index_run_id = m.index_run_id AND i.file_id = m.file_id
		                AND i.kind = 'interface' AND m.fqn = i.fqn || '.' || m.name
		  JOIN files f ON f.id = m.file_id
		 WHERE m.index_run_id = ? AND m.kind = 'method' AND f.language = 'go'`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: go interface methods: %w", err)
	}
	for rows.Next() {
		var file, name string
		if err := rows.Scan(&file, &name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		get(path.Dir(file)).InterfaceMethods[name] = true
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	out := make([]GoPackageFacts, 0, len(byDir))
	for _, p := range byDir {
		sort.Strings(p.Files)
		sort.Strings(p.Imports)
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out, nil
}

// importPathOf joins the nearest enclosing module's path with dir's path
// below it, or "" when no module encloses dir.
func importPathOf(dir string, modules map[string]string) string {
	bestDir, bestPath, found := "", "", false
	for mdir, mpath := range modules {
		if mdir == "." {
			mdir = ""
		}
		if mdir != "" && dir != mdir && !strings.HasPrefix(dir, mdir+"/") {
			continue
		}
		if !found || len(mdir) > len(bestDir) {
			bestDir, bestPath, found = mdir, mpath, true
		}
	}
	if !found {
		return ""
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(dir, bestDir), "/")
	if rel == "" || rel == "." {
		return bestPath
	}
	return bestPath + "/" + rel
}
```
Add a table test for it in `gopackages_test.go`: `importPathOf("a/b", {"": "m"}) == "m/a/b"`, `importPathOf(".", {"": "m"}) == "m"`, `importPathOf("tools/x", {"": "m", "tools": "m/tools"}) == "m/tools/x"`, `importPathOf("x", {"tools": "t"}) == ""`.

Check the `file_imports` column names (`grep -n 'CREATE TABLE file_imports' -A10 internal/store/migrations/0001_schema.sql`) before running.

`internal/pipeline/gotypes.go`:
1. Add to `GoTypesOptions`:
```go
	// Files limits the check to these Go files (GoTypesScope); nil checks
	// every indexed Go file. With a limit, stale proof is retracted only in
	// these files.
	Files []string
```
2. In `CheckGoTypes`, after `goFiles` is built:
```go
	if opts.Files != nil {
		want := make(map[string]bool, len(opts.Files))
		for _, f := range opts.Files {
			want[f] = true
		}
		kept := goFiles[:0]
		for _, f := range goFiles {
			if want[f] {
				kept = append(kept, f)
			}
		}
		goFiles = kept
	}
```
3. After `imp := scipimport.NewImporter(...)`, add `if opts.Files != nil { imp.LimitRetraction(goFiles) }`.
4. Add the helper the incremental callers use:
```go
// ScopedGoFiles is the Files limit for a type check after dirty changed, or
// nil to check everything: when engine.gotypes_scope is full, when the scope
// cannot be worked out, or when it covers every package anyway.
func ScopedGoFiles(ctx context.Context, reg *registry.Registry, runID int64, root, scope string, dirty []string, changedMethods map[string]bool) []string {
	if scope != config.GoTypesScopeAffected || len(dirty) == 0 {
		return nil
	}
	modules := goModules(root)
	facts, err := reg.GoPackages(ctx, runID, modules)
	if err != nil {
		return nil
	}
	pkgs := make([]GoPackage, len(facts))
	for i, f := range facts {
		pkgs[i] = GoPackage{Dir: f.Dir, ImportPath: f.ImportPath, Files: f.Files, Imports: f.Imports, InterfaceMethods: f.InterfaceMethods}
	}
	return GoTypesScope(pkgs, dirty, changedMethods)
}

// goModules finds every go.mod under root (skipping vendor and dot
// directories) and returns module directory -> module path.
func goModules(root string) map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != root && (d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "go.mod" {
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // a go.mod inside the repository
		if err != nil {
			return nil
		}
		if mp := api.GoModulePath(string(b)); mp != "" {
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			rel = filepath.ToSlash(rel)
			if rel == "." {
				rel = ""
			}
			out[rel] = mp
		}
		return nil
	})
	return out
}
```
Use whatever function the repository already has for listing Go modules if there is one (`grep -rn 'func.*[Mm]odules\b.*go.mod\|go.mod' internal/pipeline/*.go internal/analyze/api/gomount.go | head`). Reuse beats a new walk. Import `io/fs`, `internal/config`, `internal/analyze/api` as needed. Check for an import cycle with `go build ./internal/pipeline/`.

`internal/pipeline/incremental.go` and `incremental_slices.go`:
- The options struct both read (`opts`) needs the scope: add `GoTypesScope string` to it, set by the CLI from `cfg.GoTypesScope` where the incremental options are built (`grep -n 'IncrementalOptions{\|Options{Root' internal/cli/*.go`).
- Where `CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: opts.Root})` is called, pass `Files: ScopedGoFiles(ctx, reg, runID, opts.Root, opts.GoTypesScope, dirtyGo, changedMethods)`:
  - `dirtyGo` is the Go paths this pass replaced. Collect them where `goTouched` is set.
  - `changedMethods` is the set of method names declared in those files **after** the pass, plus the names they declared **before** it. Read the before set from the registry right before the pass replaces a dirty Go file's rows (`reg.Symbols` filtered to `kind = 'method'` for that file), and the after set once the rows are written.
  - **Fallback (required):** if the before set cannot be captured at the replace site, because the replace happens inside a helper that does not expose the file's old symbols, pass `Files: nil` whenever any dirty Go file existed before the pass. A file added in this pass has no before set and needs none. This keeps the scoped check correct when it cannot be precise. Say in the report which of the two was implemented.
- When the type check runs because it was owed by an earlier slice (`owesTypes` from the backlog), pass `Files: nil`. The dirty set of earlier slices is not kept.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/pipeline/... ./internal/registry/... ./internal/resolve/...`
Expected: PASS.

- [ ] **Step 5: Vet, lint, and an equivalence check**

Run: `go vet ./... && golangci-lint run ./internal/pipeline/... ./internal/registry/... ./internal/resolve/...`
Then run the incremental equivalence tests with the scope on, to show a scoped pass ends with the same `gotypes` edges as a full one: `grep -n '^func Test' internal/pipeline/reresolve_equivalence_test.go`. Add a variant that sets `GoTypesScope: config.GoTypesScopeAffected` and compares the `gotypes`-detail edge sets after an edit. Expected: identical sets.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/gopackages.go internal/registry/gopackages_test.go internal/registry/retract.go internal/resolve/scipimport/import.go internal/pipeline/gotypes.go internal/pipeline/gotypes_scoped_test.go internal/pipeline/incremental.go internal/pipeline/incremental_slices.go internal/pipeline/reresolve_equivalence_test.go internal/cli
git commit -m "resolve: with engine.gotypes_scope affected, a Go edit type-checks only the packages it can change, and keeps the proof of the rest"
```

---

## Task 23: E2 `init --all --json` does everything `--all` does, then prints JSON

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/init.go:60-150` (flags and `--all`), `:150-240` (store, `RegisterProject`, the JSON early return at about `:209-228`), `:240-390` (guided setup, semantic, index, resolve, agents, rules, refresh, summary);
  - `internal/cli/cli_test.go:16-40` (`run`, `isolate`);
  - `internal/cli/install.go:263-270` (`installResult`).
- Do not touch: `DefaultProfile` or the `--profile` default (W8 owns them).
- Done when: `go test -race ./internal/cli/...` passes.

**Why:** with `--json`, init returns at about `:228`, right after the store is created (Correction 12). `init --all --json`, which CI and agent installers use, therefore indexes nothing, registers no agent, and writes no rules. It still reports success.

**Files:**
- Create: `internal/cli/init_json_test.go`
- Modify: `internal/cli/init.go`

- [ ] **Step 1: Write the failing test**

`internal/cli/init_json_test.go`:
```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInitAllJSONDoesTheWholeOnboarding(t *testing.T) {
	root := isolate(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "--json", "init", "--all", "--no-semantic", "--local")
	if err != nil {
		t.Fatalf("init --all --json: %v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not one JSON document: %v\n%s", err, out)
	}
	for _, k := range []string{"project", "index_path", "indexed", "agents", "rules"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("JSON lacks %q: %s", k, out)
		}
	}
	if doc["indexed"] != true {
		t.Errorf("indexed = %v, want true", doc["indexed"])
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err != nil {
		t.Errorf("--all --json wrote no agent guidance: %v", err)
	}
}
```
If `--json` is a persistent flag placed after the subcommand in other tests, follow that order. Check with `grep -rn '"--json"' internal/cli/*_test.go | head -3`.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/cli/ -run TestInitAllJSONDoesTheWholeOnboarding`
Expected: FAIL. The JSON lacks `indexed`, `agents` and `rules`, and `AGENTS.md` does not exist.

- [ ] **Step 3: Implement**

In `internal/cli/init.go`:
1. Replace the whole `if g.JSON { ... return emitJSON(...) }` block with:
```go
			// JSON runs the same onboarding as text and reports it as one
			// document at the end. Everything below writes its prose to out,
			// which is discarded here.
			var doc map[string]any
			if g.JSON {
				doc = map[string]any{
					"project":            cfg.ProjectName,
					"index_path":         primary,
					"schema_version":     version,
					"migrations_applied": applied,
					"accuracy_mode":      cfg.Accuracy,
					"indexed":            false,
				}
				if withClaude {
					doc["claude_hook"] = hookDid
				}
			}
```
2. Directly after it, where `out := cmd.OutOrStdout()` is declared, make it:
```go
			initSpin.Stop()
			out := cmd.OutOrStdout()
			if g.JSON {
				out = io.Discard
			}
			ui := NewUI(out)
```
3. Semantic. The old JSON branch ran `g.enableSemantic(ctx, fetch.Ask{Explicit: true}, ...)` when `withSemantic`. Keep that for JSON: in the semantic block, when `g.JSON && withSemantic`, call it as the old branch did, put `res.report()` in `doc["semantic"]`, and return `enableFailure(res, err)` on error. Otherwise skip the interactive `runInitSemantic` under JSON, because it asks questions.
4. Guided setup. Under JSON, only run it with `--yes` (`wantIndexers = wantIndexers && (!g.JSON || assumeYes)`). Its prose goes to `out`, which is discarded.
5. Index and resolve: they already write to `out`. After both succeed, set `if doc != nil { doc["indexed"] = true }`. The sub-commands read `g.JSON` too. If either prints JSON of its own to `cmd.OutOrStdout()` rather than to the writer it is given, that would corrupt the one document. Check by running the test; if it does, pass the sub-command `SetOut(out)` (already done) and fix the sub-command to use `cmd.OutOrStdout()` consistently.
6. Agents: after `installClients`, `if doc != nil { doc["agents"] = results }` (add `json:"client"`, `json:"path"`, `json:"action"`, `json:"note,omitempty"` tags to `installResult` if it has none).
7. Rules: `if doc != nil { doc["rules"] = guidanceSummary(said.String()) }`, and `doc["rules"] = "failed: "+err.Error()` on error. When `withRules` is false, set `doc["rules"] = nil` so the key is present.
   Likewise set `doc["agents"] = nil` when `withAgents` is false, so the test's keys are always there.
8. At the end, replace `return semanticErr` with:
```go
			if doc != nil {
				if semanticErr != nil {
					doc["semantic_error"] = semanticErr.Error()
				}
				if err := emitJSON(cmd.OutOrStdout(), doc); err != nil {
					return err
				}
			}
			return semanticErr
```
9. `setupHints`, `noteLine`, `printInitQualitySummary`, `ui.NextSteps` all write to `out`, which is discarded under JSON. No change is needed.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./internal/cli/...`
Expected: PASS. An existing test that asserted the old minimal JSON (`grep -rn 'migrations_applied' internal/cli/*_test.go`) still passes, because those keys are kept.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/init.go internal/cli/init_json_test.go internal/cli/install.go
git commit -m "init: --json runs the whole onboarding it was asked for and reports it, instead of stopping after creating the store"
```

---

## Task 24: E2 `setup` registers the project, and `--workspace` is remembered

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/init.go:184-199` (the `RegisterProject` block);
  - `internal/cli/setup.go:50-135` (`runSetup`);
  - `internal/cli/workspace_scope.go:1-70` (`addWorkspaceFlag`, `applyWorkspace`);
  - `internal/cli/root.go:383-398`;
  - `grep -rn 'addWorkspaceFlag(' internal/cli/*.go` (index, init, serve, watch).
- Do not touch: `applyWorkspace`'s rules.
- Done when: `go test -race ./internal/cli/...` passes.

**Why:**
- `setup` creates the index but never adds the project to `~/.graphlume/registry.json`. Cross-project discovery and `serve` without `--project` then cannot find it.
- `init --workspace api` scopes the first index to one workspace. The next `index`, `watch`, `serve` or auto-index pass forgets it and indexes the whole monorepo.

**Persisted value:** `.graphlume/workspace`, one line holding the name, written by `init --workspace X`. `init --workspace ""` removes it.
- It sits in the index directory, which is git-ignored (`.graphlume/.gitignore` is `*`).
- If a repository committed one anyway, the worst it can do is narrow what is indexed (`applyWorkspace` only adds excludes). That is the same rule `.graphlume.yml`'s `workspaces:` already follows.
- It applies only to commands that take `--workspace`, and an explicit `--workspace` always wins.

**Files:**
- Create: `internal/cli/register.go`, `internal/cli/workspace_persist.go`, `internal/cli/workspace_persist_test.go`, `internal/cli/setup_register_test.go`
- Modify: `internal/cli/init.go`, `internal/cli/setup.go`, `internal/cli/root.go`

- [ ] **Step 1: Write the failing tests**

`internal/cli/setup_register_test.go`:
```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupRegistersTheProject(t *testing.T) {
	root := isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if out, err := run(t, root, "setup", "--local", "--no-rules"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(home, ".graphlume", "registry.json"))
	if err != nil {
		t.Fatalf("no registry after setup: %v", err)
	}
	if !strings.Contains(string(b), filepath.Base(root)) {
		t.Fatalf("registry does not list the project:\n%s", b)
	}
}
```
Check `setup`'s real flag names (`grep -n 'Flags()' internal/cli/setup.go`) and `multirepo.GlobalRegistryDir` / the registry file name (`grep -rn 'registry.json' internal/acquire/multirepo/*.go | head -2`), and use them.

`internal/cli/workspace_persist_test.go`:
```go
package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceIsRememberedAndAnExplicitFlagWins(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := persistWorkspace(root, "api"); err != nil {
		t.Fatal(err)
	}
	if got := persistedWorkspace(root); got != "api" {
		t.Fatalf("persistedWorkspace = %q, want api", got)
	}
	if err := persistWorkspace(root, ""); err != nil {
		t.Fatal(err)
	}
	if got := persistedWorkspace(root); got != "" {
		t.Fatalf("after clearing: %q", got)
	}
	// A name with a newline or a path escape is not stored.
	if err := persistWorkspace(root, "../x\n"); err == nil {
		t.Fatal("a name that is not a workspace name was stored")
	}
}
```
Also add an end-to-end check to the same file. It needs a monorepo fixture that `applyWorkspace` accepts. Reuse the one in the existing `--workspace` tests (`grep -rln 'workspace' internal/cli/*_test.go | xargs grep -ln 'go.work' | head -2`). Run `init --workspace <member>`, then `index` with no flag, and assert that the sibling member's files are not in the index. Say in the report if no fixture exists and the end-to-end check was not written.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/cli/ -run 'SetupRegistersTheProject|WorkspaceIsRemembered'`
Expected: FAIL. There is no registry after setup, and `persistWorkspace` is undefined.

- [ ] **Step 3: Implement**

`internal/cli/register.go`: move the `RegisterProject` block out of `init.go` into:
```go
// registerThisProject adds the project to ~/.graphlume/registry.json so
// cross-project discovery and serve without --project find it. A failure is
// logged, not returned: the index works without it.
func registerThisProject(ctx stdctx.Context, g *Global, cfg config.Config, indexDir, primary string, version int) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if err := multirepo.RegisterProject(ctx, home, multirepo.ProjectEntry{
		Name:          cfg.ProjectName,
		RootPath:      cfg.RepoRoot,
		DBPath:        primary,
		LockPath:      filepath.Join(indexDir, "reindex.lock"),
		Mode:          "single_repo",
		SchemaVersion: version,
		WatchPolicy:   "auto_lru",
	}); err != nil {
		g.Log().Warn("could not add the project to ~/.graphlume/registry.json", "error", err)
	}
}
```
Call it from `init.go` in place of the block, and from `runSetup` in `setup.go` after `_ = db.Close()`, inside `if !opts.dryRun`.

`internal/cli/workspace_persist.go`:
```go
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// workspaceFile remembers the workspace `init --workspace` chose, so every
// later command that walks the repository scopes the same way.
const workspaceFile = "workspace"

// workspaceName is what a remembered name may be: a workspaces: key or a
// repository-relative directory. applyWorkspace still checks it fully.
var workspaceName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

func persistWorkspace(root, name string) error {
	p := filepath.Join(root, IndexDir, workspaceFile)
	name = strings.TrimSpace(name)
	if name == "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if !workspaceName.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("--workspace %q: not a workspace name or a directory of this repository", name)
	}
	return os.WriteFile(p, []byte(name+"\n"), 0o600)
}

func persistedWorkspace(root string) string {
	b, err := os.ReadFile(filepath.Join(root, IndexDir, workspaceFile)) //nolint:gosec // G304: the index's own file
	if err != nil || len(b) > 256 {
		return ""
	}
	name := strings.TrimSpace(string(b))
	if !workspaceName.MatchString(name) || strings.Contains(name, "..") {
		return ""
	}
	return name
}
```

In `internal/cli/root.go`, replace
```go
	if g.Workspace != "" {
```
with
```go
	// A workspace init chose is kept for every command that walks the
	// repository; an explicit --workspace wins, and --workspace "" on init
	// forgets it.
	if f := cmd.Flags().Lookup("workspace"); f != nil && !f.Changed && g.Workspace == "" {
		g.Workspace = persistedWorkspace(abs)
	}
	if g.Workspace != "" {
```
(`abs` is the resolved repository root in that function; use whatever name it has.)

In `internal/cli/init.go`, after the store is created and before indexing:
```go
			if cmd.Flags().Changed("workspace") {
				if err := persistWorkspace(cfg.RepoRoot, g.Workspace); err != nil {
					return err
				}
			}
```
and, under `!g.JSON`, print `ui.Info("Scoped to workspace %q; later commands use it too (graphlume init --workspace \"\" to undo).", g.Workspace)` when it is not empty.

`autoindex.go` and the session hook re-index through `runIndex` with `g.cfg` already loaded. Check whether they build `g` through `PersistentPreRunE` (which now applies the persisted workspace) or by another route. If another route, apply `persistedWorkspace` there too, and say which in the report.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/cli/...`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/register.go internal/cli/workspace_persist.go internal/cli/workspace_persist_test.go internal/cli/setup_register_test.go internal/cli/init.go internal/cli/setup.go internal/cli/root.go
git commit -m "setup: the project is registered like init does it, and a workspace init chose is kept for later index, watch and serve"
```

---

## Task 25: E3 a background pass that yields is recorded as partial, not ok

**Depends on:** master plan pre-flight D1 (the uncommitted `internal/cli/autoindex.go` changes committed).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/autorun/autorun.go` (whole file) and `internal/autorun/autorun_test.go`;
  - `internal/cli/autoindex.go:95-170` (`remaining`, `pass`, the `autorun.Write` call at about `:167`);
  - `internal/mcp/provenance.go:40-50` and `internal/cli/commands.go:255-260` (the two readers).
- Do not touch: the slicing logic in `autoindex.go`.
- Done when: `go test -race ./internal/autorun/... ./internal/cli/... ./internal/mcp/...` passes.

**Why:** a pass that stops at its budget with files left writes `status=ok`. `status` and the MCP provenance block then say the last background index succeeded while the index is still behind the tree.

**Files:**
- Modify: `internal/autorun/autorun.go`, `internal/autorun/autorun_test.go`, `internal/cli/autoindex.go`

- [ ] **Step 1: Write the failing test**

Add to `internal/autorun/autorun_test.go`:
```go
func TestAYieldedPassIsPartial(t *testing.T) {
	dir := t.TempDir()
	start := time.Unix(1_700_000_000, 0).UTC()
	if err := WriteOutcome(dir, start, 2*time.Second, nil, 37); err != nil {
		t.Fatal(err)
	}
	r := Read(dir)
	if r == nil || r.OK || !r.Partial || r.Remaining != 37 || r.Error != "" {
		t.Fatalf("Read = %+v, want partial with 37 remaining, not ok, no error", r)
	}

	if err := WriteOutcome(dir, start, time.Second, nil, 0); err != nil {
		t.Fatal(err)
	}
	if r := Read(dir); r == nil || !r.OK || r.Partial || r.Remaining != 0 {
		t.Fatalf("Read = %+v, want ok", r)
	}

	// A file an older version wrote still reads.
	if err := Write(dir, start, time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if r := Read(dir); r == nil || !r.OK {
		t.Fatalf("Read of an old-format file = %+v", r)
	}
}
```
(add `"time"` to the imports if missing.)

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/autorun/ -run TestAYieldedPassIsPartial`
Expected: FAIL with `undefined: WriteOutcome` and `r.Partial undefined`.

- [ ] **Step 3: Implement**

`internal/autorun/autorun.go`:
- Add to `Run`:
```go
	// Partial is set when the pass stopped at its time budget with work
	// left; Remaining is how many changed files it left for the next pass.
	// A partial pass is not OK: the index is still behind the tree.
	Partial   bool  `json:"partial,omitempty"`
	Remaining int64 `json:"remaining,omitempty"`
```
- Add:
```go
// WriteOutcome records a pass: ok, failed (failure), or partial (no failure,
// remaining > 0).
func WriteOutcome(metaDir string, started time.Time, took time.Duration, failure error, remaining int64) error {
	status := "ok"
	switch {
	case failure != nil:
		status = strings.ReplaceAll(failure.Error(), "\n", " ")
	case remaining > 0:
		status = "partial"
	}
	body := fmt.Sprintf("timestamp=%s\nduration_ms=%d\nstatus=%s\nremaining=%d\n",
		started.Format(time.RFC3339), took.Milliseconds(), status, remaining)
	return os.WriteFile(filepath.Join(metaDir, FileName), []byte(body), 0o600)
}
```
- Make `Write` call `WriteOutcome(metaDir, started, took, failure, 0)`.
- In `Read`, handle `status=partial` (`r.Partial = true`, `r.OK` stays false, `r.Error` stays empty) and a `remaining` key (`r.Remaining, _ = strconv.ParseInt(v, 10, 64)`). Check the `status` case order: `"ok"`, then `"partial"`, then anything else is an error.

`internal/cli/autoindex.go:167`: replace `_ = autorun.Write(metaDir, start, took, failure)` with `_ = autorun.WriteOutcome(metaDir, start, took, failure, remaining.Load())`.

Check the text `status` output (`grep -n 'LastAutoIndex' internal/cli/commands.go`). If it prints "ok" or "failed" from `OK`/`Error`, add a third case: `partial (%d file(s) left)`.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./internal/autorun/... ./internal/cli/... ./internal/mcp/...`
Expected: PASS.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/autorun/... ./internal/cli/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/autorun/autorun.go internal/autorun/autorun_test.go internal/cli/autoindex.go internal/cli/commands.go
git commit -m "status: a background index that stopped with files left is reported as partial, with how many are left"
```

---

## Task 26: E3 one index health state for `status` and MCP: ready, draining, rebuilding, stuck

**Depends on:** Task 25, and pre-flight D1 (`internal/pipeline/resolvebacklog.go` committed).

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/autorun/autorun.go` (after Task 25);
  - `internal/pipeline/resolvebacklog.go:11-60` (file `resolve.backlog`, first line `!gotypes` when a type check is owed);
  - `internal/cli/autoindex.go:75-100` (`reindex.pending`, `reindex.lock`);
  - `internal/acquire/fs/flock.go`, `flock_unix.go:15-45` (`TryLock`, `ErrLocked`, `Unlock`);
  - `internal/cli/commands.go:140-160` (committed run), `:250-262`, `:280-345` (`statusReport`);
  - `internal/mcp/provenance.go:20-75`, `internal/mcp/server.go:930-955`.
- Do not touch: `internal/observe` (W7). Correction 8: there is no `index_health` tool. The record goes into `status --json` and the MCP provenance block.
- Done when: `go test -race ./internal/indexhealth/... ./internal/cli/... ./internal/mcp/...` passes.

**States, decided in this order:**
| State | When |
|---|---|
| `rebuilding` | no committed run, and the index lock is held (a first build is running) |
| `stuck` | there is work left (backlog files, a type check owed, `reindex.pending`, or a partial last pass), the lock is not held, and the last pass ended more than 15 minutes ago; or the last pass failed |
| `draining` | there is work left (as above) |
| `ready` | otherwise |

The record also carries `remaining_files` (backlog files plus the last pass's `remaining`), `queue_depth` (backlog files), `types_owed`, `pending_trigger`, `wal_bytes` (size of `<db>-wal`), `lock_held`, and `last_outcome` (`ok`, `partial`, `failed`, or empty).

**Files:**
- Create: `internal/indexhealth/health.go`, `internal/indexhealth/health_test.go`
- Modify: `internal/cli/commands.go`, `internal/mcp/provenance.go`, `internal/mcp/server.go`, `internal/pipeline/resolvebacklog.go` (export the file name)

- [ ] **Step 1: Write the failing test**

`internal/indexhealth/health_test.go`:
```go
package indexhealth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHealthStates(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	recent, old := now.Add(-time.Minute), now.Add(-time.Hour)

	t.Run("ready", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 0)
		if h := Read(dir, filepath.Join(dir, "index.db"), true, now); h.State != StateReady {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("draining", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, nil, 12)
		write(t, dir, BacklogFile, "!gotypes\na.go\nb.go\n")
		h := Read(dir, filepath.Join(dir, "index.db"), true, now)
		if h.State != StateDraining || h.QueueDepth != 2 || !h.TypesOwed || h.RemainingFiles != 14 || h.LastOutcome != "partial" {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("stuck after a while with work left", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, old, time.Second, nil, 3)
		if h := Read(dir, filepath.Join(dir, "index.db"), true, now); h.State != StateStuck {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("stuck after a failure", func(t *testing.T) {
		dir := t.TempDir()
		_ = autorun.WriteOutcome(dir, recent, time.Second, os.ErrPermission, 0)
		if h := Read(dir, filepath.Join(dir, "index.db"), true, now); h.State != StateStuck || h.LastOutcome != "failed" {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("rebuilding", func(t *testing.T) {
		dir := t.TempDir()
		held := lockFor(t, dir)
		defer held()
		if h := Read(dir, filepath.Join(dir, "index.db"), false, now); h.State != StateRebuilding || !h.LockHeld {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("wal bytes", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "index.db-wal", "0123456789")
		if h := Read(dir, filepath.Join(dir, "index.db"), true, now); h.WALBytes != 10 {
			t.Fatalf("%+v", h)
		}
	})
}
```
And a helper in the same file:
```go
// lockFor holds reindex.lock as another process would, through the same
// flock the indexer uses. flock locks are per open file description, so a
// second TryLock from this process on a new descriptor reports it held.
func lockFor(t *testing.T, dir string) (release func()) {
	t.Helper()
	l, err := afs.TryLock(filepath.Join(dir, LockFile))
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = l.Unlock() }
}
```
(import `afs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"`.) On Windows, `LockFileEx` locks are per handle too, so the same holds. If the "rebuilding" subtest reports `LockHeld=false` on some platform, skip it there with the reason rather than weakening the check.

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/indexhealth/`
Expected: FAIL. The package does not exist.

- [ ] **Step 3: Implement**

`internal/pipeline/resolvebacklog.go`: no change to behaviour. `indexhealth` must not import `pipeline`, which is heavy, so `indexhealth` declares the file name itself. To keep the two from drifting, add this test to `internal/pipeline/resolvebacklog_name_test.go`:
```go
package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexhealth"
)

func TestBacklogFileNameMatchesIndexHealth(t *testing.T) {
	if backlogFile != indexhealth.BacklogFile || goTypesOwed != indexhealth.TypesOwedLine {
		t.Fatal("indexhealth reads the resolve backlog under another name or format")
	}
}
```

`internal/indexhealth/health.go`:
```go
// Package indexhealth says what the index is doing right now: ready,
// catching up, being built, or stuck. It reads only the files the indexer
// leaves beside the index, so it is cheap enough for every status call and
// every MCP answer, and it never writes.
package indexhealth

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	afs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
)

// The files the indexer keeps beside the index.
const (
	BacklogFile   = "resolve.backlog"
	TypesOwedLine = "!gotypes"
	PendingFile   = "reindex.pending"
	LockFile      = "reindex.lock"
)

// StuckAfter is how long work may sit with nothing running before the index
// is called stuck.
const StuckAfter = 15 * time.Minute

// The states.
const (
	StateReady      = "ready"
	StateDraining   = "draining"
	StateRebuilding = "rebuilding"
	StateStuck      = "stuck"
)

// Health is the index's state and the numbers behind it.
type Health struct {
	State          string `json:"state"`
	RemainingFiles int64  `json:"remaining_files,omitempty"`
	QueueDepth     int64  `json:"queue_depth,omitempty"`
	TypesOwed      bool   `json:"types_owed,omitempty"`
	PendingTrigger bool   `json:"pending_trigger,omitempty"`
	LockHeld       bool   `json:"lock_held,omitempty"`
	WALBytes       int64  `json:"wal_bytes,omitempty"`
	LastOutcome    string `json:"last_outcome,omitempty"`
	LastPassAt     string `json:"last_pass_at,omitempty"`
	// Why is one sentence for a person when the state is not ready.
	Why string `json:"why,omitempty"`
}

// Read reports the health of the index whose files are in metaDir and whose
// database is dbPath. committed says whether a committed run exists.
func Read(metaDir, dbPath string, committed bool, now time.Time) Health {
	var h Health
	h.QueueDepth, h.TypesOwed = readBacklog(filepath.Join(metaDir, BacklogFile))
	_, err := os.Stat(filepath.Join(metaDir, PendingFile))
	h.PendingTrigger = err == nil
	h.LockHeld = lockHeld(filepath.Join(metaDir, LockFile))
	if fi, err := os.Stat(dbPath + "-wal"); err == nil {
		h.WALBytes = fi.Size()
	}

	last := autorun.Read(metaDir)
	var lastAt time.Time
	if last != nil {
		lastAt, _ = time.Parse(time.RFC3339, last.At)
		if !lastAt.IsZero() {
			lastAt = lastAt.Add(time.Duration(last.DurationMS) * time.Millisecond)
			h.LastPassAt = lastAt.UTC().Format(time.RFC3339)
		}
		switch {
		case last.OK:
			h.LastOutcome = "ok"
		case last.Partial:
			h.LastOutcome = "partial"
			h.RemainingFiles += last.Remaining
		case last.Error != "":
			h.LastOutcome = "failed"
		}
	}
	h.RemainingFiles += h.QueueDepth

	work := h.QueueDepth > 0 || h.TypesOwed || h.PendingTrigger || h.LastOutcome == "partial"
	switch {
	case !committed && h.LockHeld:
		h.State, h.Why = StateRebuilding, "the first index is being built"
	case h.LastOutcome == "failed":
		h.State, h.Why = StateStuck, "the last background index failed: "+last.Error
	case work && !h.LockHeld && !lastAt.IsZero() && now.Sub(lastAt) > StuckAfter:
		h.State, h.Why = StateStuck, "work is left and no index has run for "+now.Sub(lastAt).Round(time.Minute).String()+"; run graphlume index"
	case work:
		h.State, h.Why = StateDraining, "a background index is catching up with recent changes"
	default:
		h.State = StateReady
	}
	return h
}

func readBacklog(path string) (files int64, typesOwed bool) {
	f, err := os.Open(path) //nolint:gosec // G304: the index's own file
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		switch line := strings.TrimSpace(sc.Text()); line {
		case "":
		case TypesOwedLine:
			typesOwed = true
		default:
			files++
		}
	}
	return files, typesOwed
}

// lockHeld reports whether another process holds the index lock. It never
// creates the lock file: no file means nobody holds it.
func lockHeld(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	l, err := afs.TryLock(path)
	if errors.Is(err, afs.ErrLocked) {
		return true
	}
	if err == nil {
		_ = l.Unlock()
	}
	return false
}
```
The `stuck` rule needs a last pass time. With work left but no `reindex.status` at all, the state is `draining`. Write that down in a test case too: `"draining without a status file"`, which writes only `BacklogFile`.

Wire it in:
- `internal/cli/commands.go`: add `Health *indexhealth.Health \`json:"health,omitempty"\`` to `statusReport` (`:280-345`). Next to `st.LastAutoIndex = autorun.Read(...)` (`:258`), set:
```go
			h := indexhealth.Read(filepath.Dir(g.DBPath()), g.DBPath(), runID != 0, time.Now())
			st.Health = &h
```
  In the text output, print one line `Index: <state>` plus `h.Why` when the state is not ready (`grep -n 'LastAutoIndex' internal/cli/commands.go` shows where the text renders it).
  When there is no committed run, status returns early. Find that branch (`grep -n 'ErrNoCommittedRun\|no committed' internal/cli/commands.go | head`) and set `st.Health` there too, with `committed=false`, so `rebuilding` can be reported.
- `internal/mcp/provenance.go`: add `IndexHealth *indexhealth.Health \`json:"index_health,omitempty"\`` beside `LastAutoIndex`.
- `internal/mcp/server.go:948`: inside `if s.deps.MetaDir != ""`, add:
```go
		h := indexhealth.Read(s.deps.MetaDir, filepath.Join(s.deps.MetaDir, IndexFileName), true, time.Now())
		if h.State != indexhealth.StateReady {
			p.IndexHealth = &h
		}
```
  Only a non-ready state is attached: a ready index adds no tokens to every answer. Use the database path the server already knows (`grep -n 'DBPath\|dbPath' internal/mcp/server.go | head`) rather than `IndexFileName`.

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./internal/indexhealth/... ./internal/pipeline/ -run BacklogFileName ./internal/cli/... ./internal/mcp/...`
Expected: PASS. MCP golden files that serialise provenance are unchanged for a ready index.

- [ ] **Step 5: Vet and lint**

Run: `go vet ./... && golangci-lint run ./internal/indexhealth/... ./internal/cli/... ./internal/mcp/...`
Expected: no findings.

- [ ] **Step 6: Commit**

```bash
git add internal/indexhealth internal/pipeline/resolvebacklog_name_test.go internal/cli/commands.go internal/mcp/provenance.go internal/mcp/server.go
git commit -m "status: the index says whether it is ready, catching up, being built or stuck, and how much is left"
```

---

## Self-review

- **Spec coverage:**
  - B1: Tasks 1 and 2.
  - B2: Tasks 3 and 4.
  - B3: Task 5.
  - B4: Task 6.
  - B5: Tasks 7 and 8.
  - B6: Tasks 9 and 10.
  - B7: Tasks 11 and 12.
  - C1: Task 13.
  - C2: Task 14.
  - C3: Task 15.
  - C4: Tasks 16, 17 and 18.
  - C5: Tasks 19 and 20.
  - C6: Tasks 21 and 22.
  - E2: Tasks 23 and 24. `DefaultProfile` is left to W8.
  - E3: Tasks 25 and 26.
- **Behaviour switches:**
  - C1-C4 answer changes (Tasks 13, 14, 15, 17, 18) read `engine.EdgeCorrectness()` (Task 0), which is off in v1.1.0.
  - C6 reads `engine.gotypes_scope`, which defaults to `full`.
  - The security fixes and the rename build check ship on.
- **Places where an executor must read code before writing** (each is named in its task, with what to look for):
  - Task 14: the name at `bridge.go:493`.
  - Task 20: whether `pending` references are re-resolved after `ClearCompilerProof`.
  - Task 22: the Go interface-method FQN form, and the capture point for the old method names, with a required fallback.
  - Task 23: sub-commands that write JSON past the writer they are given.
  - Task 24: how `autoindex` builds its config.
