# Hardening W1: Live Defects Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix nine defects that are live in the shipped code. Each fix is small and lands as its own commit.

The nine defects:

- Pulled CI proof is trusted without checking the run that made it.
- The MCP token is accepted in the URL from beyond the machine.
- `accuracy` forgets the false positives it has just withdrawn.
- Servers keep reading a replaced index file.
- The staged Python config shadows a project's `[tool.pyright]`.
- `typescript` floats under scip-typescript.
- Maven `clean` wipes the user's `target/`.
- SECURITY.md and some docs make false or unsourced claims.
- Several source comments are stale.

**Architecture:** Every fix stays inside the package that owns the defect. The pieces:

- **Pull floor check.** `internal/cli/pullproof.go` holds pure rule functions. `index_artifact.go` and `scip_pull.go` call them for every candidate artifact, before anything is downloaded. The digest is checked after the download.
- **Edge withdrawals.** A new additive migration adds an `edge_withdrawals` table. `DeleteEdges` and `WithdrawContradictedCalls` write to it. The accuracy and precision queries read it back.
- **Reader reopen.** An MCP receiving middleware, `internal/cli/indexreopen.go`, notices a replaced `index.db` and moves answers to a freshly opened server.
- **Everything else.** The remaining fixes are local edits, with a test per behaviour.

**Tech Stack:** Go 1.26 (toolchain go1.26.11), modernc.org/sqlite v1.56.0, cobra, and the MCP Go SDK (`github.com/modelcontextprotocol/go-sdk/mcp`). The repo shells out to `gh` for GitHub access.

---

## Corrections to the review

Each item was checked against the code on branch `dev` (HEAD 47d53ce) or against the upstream tag named.

1. **"Reject if `head_sha` ≠ HEAD" is too narrow** (docs/rfc-review/solutions.md:114).
   - `findArtifact` (internal/cli/index_artifact.go:562) walks HEAD and then up to `--lookback` earlier first-parent commits.
   - The floor must compare the run's `head_sha` with the commit being looked up, not with HEAD. Otherwise the lookback feature stops working.
2. **The artifact listing does not carry `event`, `conclusion` or `path`.**
   - GitHub's artifact object has `workflow_run.{id, repository_id, head_repository_id, head_branch, head_sha}` and `digest`. The REST docs were checked 2026-12.
   - `event`, `status`, `conclusion` and `path` come only from `GET /repos/{owner}/{repo}/actions/runs/{run_id}`.
   - So the floor needs one extra `gh api` call per candidate, plus one `GET /repos/{owner}/{repo}` for `id` and `default_branch`.
   - The listing's own fields are checked first, so a refused artifact costs nothing more.
3. **`snapshot pull` has no network path.**
   - `snapshot pull --from FILE` (internal/cli/snapshot.go) reads a local file and requires its SHA-256. The floor check does not apply to it.
   - It does go through `installIndex` (snapshot.go:306), so it gets the reader-reopen fix (Task 6).
4. **Dropping Maven `clean` is not safe.**
   - scip-java v0.14.1's own `MavenBuildTool` runs `clean verify` with `-Dmaven.compiler.useIncrementalCompilation=false`.
   - Without `clean`, classes that are up to date are not recompiled, so no SemanticDB is produced and the index comes out empty.
   - The fix keeps `clean` and makes it harmless:
     - Task 10 sends SemanticDB output to GraphLume's own directory through `--targetroot`. The flag is confirmed in IndexCommand.kt at v0.14.1.
     - Task 11 runs Maven in a disposable copy of the repository, so `clean` deletes the copy's `target/`, not the user's.
5. **A peer alone does not pin `typescript` under an npm global install.**
   - `@sourcegraph/scip-typescript@0.3.14` declares `typescript ^5.6.2` as a regular dependency.
   - `npm install --global` nests that range inside the package's own `node_modules`, and Node resolves the nested copy first.
   - Task 9 installs `typescript@5.9.3` as a verified peer (the same tarball the svelte2tsx pin already uses, internal/indexer/provision.go:331). It then removes the nested copy, so the pinned top-level copy is the one that loads.
   - The Docker `npx -y @sourcegraph/scip-typescript@0.3.14` entry still lets npm pick `typescript`. That is W6's native-installer work and is noted, not fixed, here.
6. **Renaming to `scip-pyrightconfig.json` alone does not stop the shadowing.**
   - scip-python v0.6.8 is identical on branch `scip`. Its `packages/pyright-scip/src/config.ts`:
     - looks for `scip-pyrightconfig.json`, then `pyrightconfig.json`, in the project directory and then in each ancestor;
     - reads `pyproject.toml` (`[tool.scip]` first, then `[tool.pyright]`) only when no config file was found.
   - Any file GraphLume stages therefore still hides a `[tool.pyright]`. Task 8 stages nothing when the project or an ancestor already configures scip-python or pyright.
7. **`ResolutionPrecision` has the same defect as `accuracy`.**
   - Its heuristic CTE (internal/registry/precision.go:114-133) reads live edges only, so a withdrawn false positive vanishes from precision too.
   - Task 5 fixes both, so `TestAccuracyAdjudicationAgreesWithResolutionPrecision` stays meaningful.
   - The new query adds one `SCAN pairs` line to the plan. `TestAccuracyQueryDoesNotNestLoopTheBigSide` must ignore that line, because it scans the materialised union, not the product.
8. **Stale comments (M21).** Each was verified at the line named:
   - internal/registry/analyze.go:50-53 says `PRAGMA optimize` refreshes the statistics of pooled connections. It does not. A connection reads `sqlite_stat1` when it loads the schema, and `ANALYZE sqlite_schema` forces that reload.
   - internal/graph/graph.go:427 says "GraphLume never runs ANALYZE". `CommitRun` calls `r.Analyze` (internal/registry/registry.go:371).
   - internal/store/sqlite.go:29 says "Defaults to 5s". `busyMillis` uses 10s (sqlite.go:221-223).
   - pkg/model/model.go:224-226 says FQN is the SCIP symbol string and unique.
     - FQN is actually `model.DefaultFQN(path, name)`, which is `path:name` (model.go:420).
     - It is unique only together with (run, fqn, file, start line).
     - internal/resolve/scipimport maps SCIP symbols to existing ids in memory and inserts no symbols.
   - internal/resolve/infer/language.go:425 and resolver.go:50 say the candidate cache holds MaxCandidates+1 rows per name. internal/pipeline/resolve.go:160 loads `registry.DefaultPerNameLimit` (1,000; internal/registry/candidates.go:51).
9. **SECURITY.md.**
   - `gh attestation verify … --repo github.com/satyendrakumarsingh/graphlume` fails, because `--repo` takes `OWNER/REPO`.
   - The "one command that reaches the network" paragraph is false. Network access also happens in:
     - `index pull` and `scip pull` (through `gh`);
     - `semantic enable` (the model fetch);
     - the OTLP exporter, when configured;
     - the build tools that compiler indexers run (Maven and Gradle resolve dependencies);
     - `serve --http --allow-remote` (inbound).
10. **Migration number.**
    - The W2 plan hard-codes `0008_storage_indexes.sql`. W1 ships first and needs a migration too.
    - This plan writes `00NN`: at execution time, use `ls internal/store/migrations/` max+1, which is `0008` if W1 lands first. W3 already numbers this way.
    - Whoever executes W2 after W1 must renumber to the next free number.

## Execution rules (every task)

- One subagent per task. Touch only the files the task lists under **Files**.
- Commit with `git commit -m "<message>"`.
  - The message is one line, in the repo's style: `area: what changed for the user`.
  - **No `Co-Authored-By` and no AI attribution.**
  - The author is the repo default (Satyendra Singh <hi@satyendra.dev>).
- Never push, tag, open a PR or run release scripts.
- If a test name in "expected output" differs because a neighbouring test moved, run the named test by name with `-run '^TestName$'`.

## File map

| File | Task | Change |
|---|---|---|
| `internal/cli/pullproof.go` (new), `internal/cli/pullproof_test.go` (new) | 1 | floor rules for a pulled artifact's run |
| `internal/cli/index_artifact.go` | 1, 2 | `ghArtifact` fields (1); lookup, run fetch, digest, report (2) |
| `internal/config/config.go`, `internal/config/config_test.go` | 1 | user-config-only `pull.workflow` |
| `internal/cli/scip_pull.go` | 2 | same floor for `scip pull` |
| `internal/cli/index_artifact_test.go` | 2 | fake `gh` serves runs and repo; refusal tests |
| `internal/cli/serve_http.go`, `internal/cli/serve.go`, `internal/cli/serve_http_test.go`, `internal/cli/serve_pathtoken_test.go` (new) | 3 | path-token Host guard, `--allow-path-token-remote` |
| `docs/CLI.md`, `docs/reference/cli.md`, `docs/guides/coding-agents.md`, `llms-full.txt` | 2, 3, 12 | docs of the above |
| `internal/store/migrations/00NN_edge_withdrawals.sql` (new), `internal/store/edge_withdrawals_schema_test.go` (new), `README.md:165`, `docs/git-workflow.md:179` | 4 | withdrawal table |
| `internal/registry/withdraw.go`, `internal/registry/contradicted.go`, `internal/registry/withdrawals_test.go` (new) | 4 | record before deleting |
| `internal/registry/accuracy.go`, `internal/registry/precision.go`, `internal/registry/accuracy_test.go`, `internal/registry/accuracy_plan_test.go` | 5 | score withdrawn claims |
| `internal/cli/indexreopen.go` (new), `internal/cli/indexreopen_test.go` (new), `internal/cli/agentserver.go` | 6 | reopen after index swap |
| `internal/store/dbopen_lint_test.go` (new) | 7 | no raw `os.Open*` on DB files |
| `internal/pipeline/compilerindex.go`, `internal/pipeline/compilerindex_cpprust_test.go`, `internal/pipeline/staging.go`, `internal/pipeline/staging_test.go` | 8 | `scip-pyrightconfig.json`, never shadow |
| `internal/indexer/provision.go`, `internal/indexer/pins_exact_test.go` (new) | 9 | exact `typescript` pin |
| `internal/indexer/java.go`, `internal/indexer/run.go`, `internal/indexer/java_args_test.go` | 10 | `--targetroot` |
| `internal/indexer/javacopy.go` (new), `internal/indexer/javacopy_test.go` (new), `internal/indexer/run.go` | 11 | Maven in a disposable copy |
| `.github/SECURITY.md`, `docs/concepts/architecture.md`, `docs/DESIGN_AND_ARCHITECTURE.md`, `docs/getting-started/quickstart.md`, `docs/WHY_NOT_VECTOR_RAG.md`, `docs/concepts/why-not-vector-rag.md`, `llms-full.txt`, `internal/cli/docs_claims_test.go` (new) | 12 | doc fixes and lint |
| `internal/registry/analyze.go`, `internal/graph/graph.go`, `internal/store/sqlite.go`, `pkg/model/model.go`, `internal/resolve/infer/language.go`, `internal/resolve/infer/resolver.go` | 13 | stale comments |

## Dependency order

```
1 ── 2          (2 uses the rules and the config key from 1)
4 ── 5          (5 reads the table 4 creates)
10 ── 11        (11 edits the same Run path after 10)
3, 6, 7, 8, 9, 12, 13: independent
```

- Recommended serial order: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13.
- Tasks 2, 3 and 12 all edit docs. Run `scripts/gen-llms-full.sh` in each, so whichever lands last leaves `llms-full.txt` current.
- W7 (attestation `auto`, edge provenance) depends on Task 2. Task 2 leaves the seam: `pulledRun` is in the report as `run`.

---

## Task 1: Floor-check rules for a pulled artifact, and the `pull.workflow` key

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/index_artifact.go:383-396` (`ghArtifact`), `internal/cli/index_artifact.go:655-688` (`lookup`), `internal/config/config.go:425-435` and `:1010-1015` (`ServeUserConfig`, `applyUser`), `internal/config/config_test.go:319-346` (`TestServeStatelessIsUserConfigOnly`)
- Do not touch: `lookup`, `findArtifact`, `pullIndexArtifact`, `scip_pull.go` (Task 2)
- Done when: `go test ./internal/cli/ -run 'TestArtifactFloor|TestRunFloor|TestZipDigest'` and `go test ./internal/config/ -run TestPullWorkflowIsUserConfigOnly` pass; `go vet ./...` is clean

**Files:**
- Create: `internal/cli/pullproof.go`, `internal/cli/pullproof_test.go`
- Modify: `internal/cli/index_artifact.go:383-393` (struct only), `internal/config/config.go`, `internal/config/config_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/cli/pullproof_test.go`:

```go
package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const floorSHA = "0123456789abcdef0123456789abcdef01234567"

func goodFloor() pullFloor {
	return pullFloor{RepoID: 42, DefaultBranch: "main"}
}

func goodArtifact() ghArtifact {
	return ghArtifact{
		ID: 7, Name: indexArtifactPrefix + floorSHA, CreatedAt: "2026-01-01T00:00:00Z",
		Digest: "sha256:" + strings.Repeat("a", 64),
		WorkflowRun: ghArtifactRun{
			ID: 1007, RepositoryID: 42, HeadRepositoryID: 42, HeadBranch: "main", HeadSHA: floorSHA,
		},
	}
}

func goodRun() ghRun {
	return ghRun{
		ID: 1007, Event: "push", Status: "completed", Conclusion: "success",
		Path: ".github/workflows/graphlume.yml", HeadBranch: "main", HeadSHA: floorSHA,
	}
}

// Every way the listing alone can show an artifact is not CI's build of this
// repository's default branch is refused before a run is even fetched.
func TestArtifactFloor(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(a *ghArtifact)
		want string // substring of the refusal; "" means accepted
	}{
		{"good", func(*ghArtifact) {}, ""},
		{"empty sha", func(a *ghArtifact) { a.WorkflowRun.HeadSHA = "" }, "names no commit"},
		{"other commit", func(a *ghArtifact) { a.WorkflowRun.HeadSHA = strings.Repeat("b", 40) }, "not " + shortSHA(floorSHA)},
		{"no run id", func(a *ghArtifact) { a.WorkflowRun.ID = 0 }, "names no workflow run"},
		{"other repository", func(a *ghArtifact) { a.WorkflowRun.RepositoryID = 9 }, "another repository"},
		{"fork", func(a *ghArtifact) { a.WorkflowRun.HeadRepositoryID = 99 }, "fork"},
		{"feature branch", func(a *ghArtifact) { a.WorkflowRun.HeadBranch = "feature" }, "not the default branch"},
		{"no digest", func(a *ghArtifact) { a.Digest = "" }, "no digest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := goodArtifact()
			tc.edit(&a)
			got := artifactFloor(a, floorSHA, goodFloor())
			if tc.want == "" && got != "" {
				t.Fatalf("a good artifact was refused: %s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// The run is checked for what only the run knows: how it was triggered,
// whether it succeeded, and which workflow file ran.
func TestRunFloor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		workflow string
		edit     func(r *ghRun)
		want     string
	}{
		{"good push", "", func(*ghRun) {}, ""},
		{"schedule", "", func(r *ghRun) { r.Event = "schedule" }, ""},
		{"dispatch", "", func(r *ghRun) { r.Event = "workflow_dispatch" }, ""},
		{"pull request", "", func(r *ghRun) { r.Event = "pull_request" }, `"pull_request"`},
		{"pull request target", "", func(r *ghRun) { r.Event = "pull_request_target" }, `"pull_request_target"`},
		{"failed", "", func(r *ghRun) { r.Conclusion = "failure" }, "did not succeed"},
		{"still running", "", func(r *ghRun) { r.Status = "in_progress"; r.Conclusion = "" }, "did not succeed"},
		{"other branch", "", func(r *ghRun) { r.HeadBranch = "feature" }, "not the default branch"},
		{"run disagrees", "", func(r *ghRun) { r.HeadSHA = strings.Repeat("c", 40) }, "disagrees"},
		{"other run", "", func(r *ghRun) { r.ID = 5 }, "different run"},
		{"pinned and matching", ".github/workflows/graphlume.yml", func(*ghRun) {}, ""},
		{"pinned, ref suffix", ".github/workflows/graphlume.yml", func(r *ghRun) { r.Path += "@refs/heads/main" }, ""},
		{"pinned, other workflow", ".github/workflows/graphlume.yml", func(r *ghRun) { r.Path = ".github/workflows/evil.yml" }, "not the pinned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := goodRun()
			tc.edit(&r)
			f := goodFloor()
			f.Workflow = tc.workflow
			got := runFloor(r, goodArtifact(), f)
			if tc.want == "" && got != "" {
				t.Fatalf("a good run was refused: %s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

func TestZipDigest(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("payload"))
	good := "sha256:" + hex.EncodeToString(sum[:])
	if err := checkZipDigest(p, good); err != nil {
		t.Fatalf("matching digest refused: %v", err)
	}
	if err := checkZipDigest(p, "sha256:"+strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "refusing the download") {
		t.Fatalf("wrong digest: err = %v", err)
	}
	if err := checkZipDigest(p, ""); err == nil {
		t.Fatal("a missing digest was accepted")
	}
}
```

Append to `internal/config/config_test.go`:

```go
// TestPullWorkflowIsUserConfigOnly: which CI workflow is trusted to have
// built a pulled index is the user's decision. A cloned repository must not
// be able to name its own.
func TestPullWorkflowIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PullWorkflow != "" {
		t.Fatalf("pull.workflow = %q with no config; want empty", cfg.PullWorkflow)
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "pull:\n  workflow: .github/workflows/graphlume.yml\n")
	if cfg, err = Load(repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PullWorkflow != ".github/workflows/graphlume.yml" {
		t.Fatalf("pull.workflow = %q, want the user's value", cfg.PullWorkflow)
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "")
	writeFile(t, filepath.Join(repo, RepoConfigName), "pull:\n  workflow: .github/workflows/evil.yml\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set pull.workflow; a repository must not choose which workflow it is trusted from")
	}
}
```

- [ ] **Step 2: Run them, expect FAIL**

Run: `go test ./internal/cli/ -run 'TestArtifactFloor|TestRunFloor|TestZipDigest' 2>&1 | head -20`.

Expected: a build failure. The output contains `undefined: pullFloor`, `undefined: ghArtifactRun`, `undefined: artifactFloor`, `undefined: runFloor` and `undefined: checkZipDigest`.

Run: `go test ./internal/config/ -run TestPullWorkflowIsUserConfigOnly`.

Expected: `cfg.PullWorkflow undefined` (build failure).

- [ ] **Step 3: Extend `ghArtifact`**

In `internal/cli/index_artifact.go`, replace the `ghArtifact` struct (lines 383-393) with:

```go
// ghArtifact is the part of a GitHub artifact listing entry we use.
type ghArtifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Expired     bool   `json:"expired"`
	SizeInBytes int64  `json:"size_in_bytes"`
	CreatedAt   string `json:"created_at"`
	// Digest is "sha256:<hex>" of the artifact zip, recorded by GitHub at
	// upload (actions/upload-artifact v4 and later).
	Digest      string        `json:"digest"`
	WorkflowRun ghArtifactRun `json:"workflow_run"`
}

// ghArtifactRun is the run summary the artifact listing carries.
type ghArtifactRun struct {
	ID               int64  `json:"id"`
	RepositoryID     int64  `json:"repository_id"`
	HeadRepositoryID int64  `json:"head_repository_id"`
	HeadBranch       string `json:"head_branch"`
	HeadSHA          string `json:"head_sha"`
}
```

- [ ] **Step 4: Write `internal/cli/pullproof.go`**

```go
package cli

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// The floor every pulled artifact must clear before it is downloaded.
//
// A pulled index or compiler index is installed as proof: its edges are
// marked exact. Anyone who can upload an Actions artifact can choose its name,
// so the name proves nothing. What GitHub itself records about the run that
// uploaded it is what is checked here.
//
//   - The run built the commit being looked up (not "some commit").
//   - It ran in this repository on this repository's code: not a fork's pull
//     request, whose code anyone can write.
//   - It was a push, schedule or manual run on the default branch, the three
//     triggers only people with write access can cause on that branch.
//   - It finished successfully.
//   - When the user pinned a workflow (pull.workflow, or --workflow), it is
//     that workflow file.
//   - The zip downloaded is the zip GitHub recorded (digest).
//
// Attestation (W7) builds on this floor; it does not replace it.

// ghRun is the part of GET repos/{repo}/actions/runs/{id} the floor reads.
type ghRun struct {
	ID         int64  `json:"id"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Path       string `json:"path"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
}

// pullFloor is what a pulled artifact's run must match.
type pullFloor struct {
	// RepoID is the id of the repository asked for (GET repos/{repo}).
	RepoID int64
	// DefaultBranch is that repository's default branch.
	DefaultBranch string
	// Workflow is the pinned workflow path, such as
	// ".github/workflows/graphlume.yml". Empty accepts any workflow and the
	// report names the one that ran.
	Workflow string
}

// pulledRun records which run a pulled artifact came from. It is reported
// with every pull so the source is never anonymous; W7 attaches it to the
// edges it imports.
type pulledRun struct {
	RunID    int64  `json:"run_id"`
	Workflow string `json:"workflow"`
	Event    string `json:"event"`
	Branch   string `json:"branch"`
	Digest   string `json:"digest"`
}

// floorEvents are the triggers that only someone with write access to the
// default branch can cause there.
var floorEvents = map[string]bool{"push": true, "schedule": true, "workflow_dispatch": true}

// artifactFloor checks what the artifact listing itself states about the run
// for commit sha. It returns why the artifact is refused, or "" when it passes.
func artifactFloor(a ghArtifact, sha string, f pullFloor) string {
	w := a.WorkflowRun
	switch {
	case w.HeadSHA == "":
		return "its run names no commit"
	case !strings.EqualFold(w.HeadSHA, sha):
		return "its run built " + shortSHA(w.HeadSHA) + ", not " + shortSHA(sha)
	case w.ID == 0:
		return "it names no workflow run"
	case w.RepositoryID == 0 || w.RepositoryID != f.RepoID:
		return "its run belongs to another repository"
	case w.HeadRepositoryID != w.RepositoryID:
		return "its run built a fork's code"
	case w.HeadBranch != f.DefaultBranch:
		return fmt.Sprintf("its run is on branch %q, not the default branch %q", w.HeadBranch, f.DefaultBranch)
	case !strings.HasPrefix(a.Digest, "sha256:"):
		return "GitHub records no digest for it (upload it with actions/upload-artifact v4 or later)"
	}
	return ""
}

// runFloor checks the run the artifact names. It returns why the artifact is
// refused, or "" when it passes.
func runFloor(run ghRun, a ghArtifact, f pullFloor) string {
	path := run.Path
	if i := strings.IndexByte(path, '@'); i >= 0 {
		path = path[:i] // "<file>@<ref>" for a reusable or dynamic workflow
	}
	switch {
	case run.ID != a.WorkflowRun.ID:
		return "GitHub returned a different run"
	case !floorEvents[run.Event]:
		return fmt.Sprintf("its run was triggered by %q; only push, schedule and workflow_dispatch runs are trusted", run.Event)
	case run.Status != "completed" || run.Conclusion != "success":
		return fmt.Sprintf("its run did not succeed (status %q, conclusion %q)", run.Status, run.Conclusion)
	case run.HeadBranch != f.DefaultBranch:
		return fmt.Sprintf("its run is on branch %q, not the default branch %q", run.HeadBranch, f.DefaultBranch)
	case !strings.EqualFold(run.HeadSHA, a.WorkflowRun.HeadSHA):
		return "its run's commit disagrees with the artifact listing"
	case f.Workflow != "" && path != f.Workflow:
		return fmt.Sprintf("its run is from workflow %s, not the pinned %s", path, f.Workflow)
	}
	return ""
}

// describeRun is the record of a run that passed the floor.
func describeRun(run ghRun, a ghArtifact) pulledRun {
	path := run.Path
	if i := strings.IndexByte(path, '@'); i >= 0 {
		path = path[:i]
	}
	return pulledRun{RunID: run.ID, Workflow: path, Event: run.Event, Branch: run.HeadBranch, Digest: a.Digest}
}

// checkZipDigest compares the downloaded zip with the digest GitHub recorded
// when the artifact was uploaded.
func checkZipDigest(zipPath, digest string) error {
	want, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || want == "" {
		return fmt.Errorf("refusing the download: GitHub records no sha256 digest for it")
	}
	got, err := download.SHA256File(zipPath)
	if err != nil {
		return fmt.Errorf("hash the download: %w", err)
	}
	if !download.EqualHex(got, want) {
		return fmt.Errorf("refusing the download: its SHA-256 %s is not the %s GitHub recorded for the artifact", got, want)
	}
	return nil
}
```

- [ ] **Step 5: Add the user-config key**

In `internal/config/config.go`:

(a) In `UserConfig`, directly after the `Serve ServeUserConfig \`yaml:"serve,omitempty"\`` field (around line 376), add:

```go
	// Pull configures `index pull` and `scip pull`.
	Pull PullUserConfig `yaml:"pull,omitempty"`
```

(b) Directly after the `ServeUserConfig` type (ends around line 435), add:

```go
// PullUserConfig is the user-scoped pull: block.
//
// USER CONFIG ONLY. Which CI workflow is trusted to have built a pulled index
// is the operator's decision; a cloned repository naming its own would be
// vouching for itself, so .graphlume.yml has no such key.
type PullUserConfig struct {
	// Workflow pins the workflow file a pulled artifact's run must come
	// from, such as ".github/workflows/graphlume.yml". Empty accepts any
	// workflow on the default branch and reports which one ran.
	Workflow string `yaml:"workflow,omitempty"`
}
```

(c) In `Config`, directly after `ServeStateless bool` (around line 632), add:

```go
	// PullWorkflow is pull.workflow from user config. User config only.
	PullWorkflow string
```

(d) In `applyUser` (line 1010), directly after `cfg.ServeStateless = uc.Serve.Stateless`, add:

```go
	cfg.PullWorkflow = strings.TrimSpace(uc.Pull.Workflow)
```

`strings` is already imported in config.go. If it is not, add it.

- [ ] **Step 6: Run the tests, expect PASS**

Run: `go test ./internal/cli/ -run 'TestArtifactFloor|TestRunFloor|TestZipDigest' -v 2>&1 | grep -E '^(=== RUN|--- |ok|FAIL)' | tail -5`.

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/cli`.

Run: `go test ./internal/config/ -run TestPullWorkflowIsUserConfigOnly`.

Expected: `ok`. The repo-config refusal comes from `KnownFields(true)` (config.go:905). The repository config struct has no `pull` key, so no extra code is needed.

- [ ] **Step 7: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/ -run 'TestArtifactFloor|TestRunFloor|TestZipDigest|TestIndexPull' && go test -race ./internal/config/...`.

Expected: all `ok`. The existing `TestIndexPull*` tests still pass, because `lookup` is unchanged.

- [ ] **Step 8: Commit**

```bash
git add internal/cli/pullproof.go internal/cli/pullproof_test.go internal/cli/index_artifact.go internal/config/config.go internal/config/config_test.go
git commit -m "pull: rules for which CI run a pulled index may come from, and a user-config workflow pin"
```

---

## Task 2: `index pull` and `scip pull` refuse artifacts whose run fails the floor

Depends on: Task 1

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/pullproof.go` (Task 1);
  - `internal/cli/index_artifact.go:398-512` (`pullIndexArtifact`), `:559-578` (`findArtifact`) and `:653-701` (`lookup`, `download`);
  - `internal/cli/scip_pull.go:90-140`;
  - `internal/cli/index_artifact_test.go:124-166` (`installFakeGH`, `serve`) and `:740-790` (`TestIndexPullGHProblemsAreExplained`).
- Do not touch: `pullproof.go` rules, `extractIndexArtifact`, `installIndex`, `snapshot.go`
- Done when: `go test -race ./internal/cli/ -run 'TestIndexPull|TestSCIPPull|TestIndexExport|TestPullFloor'` passes

**Files:**
- Modify: `internal/cli/index_artifact.go`, `internal/cli/scip_pull.go`, `internal/cli/index_artifact_test.go`, `docs/CLI.md`, `docs/reference/cli.md` (regenerated), `llms-full.txt` (regenerated)

- [ ] **Step 1: Teach the fake `gh` about runs and the repository**

In `internal/cli/index_artifact_test.go`, change the `case "$2" in` block of the script in `installFakeGH` to:

```sh
  case "$2" in
    */zip)
      id=${2%/zip}; id=${id##*/}
      cat "$FAKE_GH_DIR/zip-$id.zip"; exit 0 ;;
    *name=*)
      n=${2#*name=}; n=${n%%&*}
      if [ -f "$FAKE_GH_DIR/list-$n.json" ]; then cat "$FAKE_GH_DIR/list-$n.json"; else echo '{"total_count":0,"artifacts":[]}'; fi
      exit 0 ;;
    */actions/runs/*)
      id=${2##*/}
      if [ -f "$FAKE_GH_DIR/run-$id.json" ]; then cat "$FAKE_GH_DIR/run-$id.json"; exit 0; fi
      echo "gh: Not Found (HTTP 404)" >&2; exit 1 ;;
    repos/*)
      if [ -f "$FAKE_GH_DIR/repo.json" ]; then cat "$FAKE_GH_DIR/repo.json"; else echo '{"id":42,"default_branch":"main"}'; fi
      exit 0 ;;
  esac
```

Replace `serve` with a version that publishes a run GitHub would accept, plus a variant that lets a test change it:

```go
// serve publishes zipData as the artifact of commit sha with the given id,
// uploaded by a successful push run of the default branch.
func (f *fakeGH) serve(t *testing.T, sha string, id int, zipData []byte, expired bool) {
	t.Helper()
	f.serveWith(t, sha, id, zipData, expired, nil, nil)
}

// serveWith is serve with a chance to edit the listing entry and the run.
// The run's id is 1000+id.
func (f *fakeGH) serveWith(t *testing.T, sha string, id int, zipData []byte, expired bool,
	editArtifact func(map[string]any), editRun func(map[string]any)) {
	t.Helper()
	name := indexArtifactPrefix + sha
	sum := sha256.Sum256(zipData)
	runID := 1000 + id
	wr := map[string]any{"id": runID, "repository_id": 42, "head_repository_id": 42, "head_branch": "main", "head_sha": sha}
	art := map[string]any{
		"id": id, "name": name, "expired": expired, "created_at": "2026-01-01T00:00:00Z",
		"digest": "sha256:" + hex.EncodeToString(sum[:]), "workflow_run": wr,
	}
	if editArtifact != nil {
		editArtifact(art)
	}
	run := map[string]any{
		"id": runID, "event": "push", "status": "completed", "conclusion": "success",
		"path": ".github/workflows/graphlume.yml", "head_branch": "main", "head_sha": sha,
	}
	if editRun != nil {
		editRun(run)
	}
	list, err := json.Marshal(map[string]any{"total_count": 1, "artifacts": []any{art}})
	must(t, err)
	runJSON, err := json.Marshal(run)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(f.dir, "list-"+name+".json"), list, 0o600))
	must(t, os.WriteFile(filepath.Join(f.dir, fmt.Sprintf("run-%d.json", runID)), runJSON, 0o600))
	must(t, os.WriteFile(filepath.Join(f.dir, fmt.Sprintf("zip-%d.zip", id)), zipData, 0o600))
}
```

Add `"crypto/sha256"` and `"encoding/hex"` to the test file's imports.

- [ ] **Step 2: Write the failing tests**

Append to `internal/cli/index_artifact_test.go`:

```go
// TestPullFloorRefusesUntrustedRuns: an artifact is installed only when GitHub
// says it came from a successful push, schedule or manual run of this
// repository's default branch, and its bytes are the bytes GitHub recorded.
func TestPullFloorRefusesUntrustedRuns(t *testing.T) {
	root := indexedRepo(t)
	other := cloneOf(t, root)
	sha := headOf(t, root)
	zipData := zipOfExport(t, exportTo(t, root))

	for _, tc := range []struct {
		name    string
		art     func(map[string]any)
		run     func(map[string]any)
		args    []string
		want    string
	}{
		{name: "pull request run", run: func(r map[string]any) { r["event"] = "pull_request" }, want: `"pull_request"`},
		{name: "failed run", run: func(r map[string]any) { r["conclusion"] = "failure" }, want: "did not succeed"},
		{name: "fork", art: func(a map[string]any) { a["workflow_run"].(map[string]any)["head_repository_id"] = 99 }, want: "fork"},
		{name: "feature branch", art: func(a map[string]any) { a["workflow_run"].(map[string]any)["head_branch"] = "feature" }, want: "default branch"},
		{name: "empty sha", art: func(a map[string]any) { a["workflow_run"].(map[string]any)["head_sha"] = "" }, want: "names no commit"},
		{name: "wrong digest", art: func(a map[string]any) { a["digest"] = "sha256:" + strings.Repeat("0", 64) }, want: "GitHub recorded"},
		{name: "pinned other workflow", args: []string{"--workflow", ".github/workflows/release.yml"}, want: "not the pinned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := installFakeGH(t)
			gh.serveWith(t, sha, 7, zipData, false, tc.art, tc.run)
			args := append([]string{"index", "pull", "--repo", "acme/shop", "--lookback", "0"}, tc.args...)
			_, err := run(t, other, args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
			if fileExists(projectIndexPath(other)) {
				t.Fatal("a refused artifact was installed")
			}
		})
	}

	t.Run("accepted run is reported", func(t *testing.T) {
		gh := installFakeGH(t)
		gh.serve(t, sha, 7, zipData, false)
		out, err := run(t, other, "--json", "index", "pull", "--repo", "acme/shop", "--lookback", "0", "--force",
			"--workflow", ".github/workflows/graphlume.yml")
		if err != nil {
			t.Fatalf("pull: %v\n%s", err, out)
		}
		var rep pullReport
		must(t, json.Unmarshal([]byte(out), &rep))
		if rep.Run == nil || rep.Run.RunID != 1007 || rep.Run.Workflow != ".github/workflows/graphlume.yml" || rep.Run.Event != "push" {
			t.Fatalf("report run = %+v, want run 1007 of graphlume.yml on push", rep.Run)
		}
	})
}
```

In `TestIndexPullGHProblemsAreExplained`, subtest `"artifact from a run of another commit"`, change the expectation. The artifact is now refused, by name, rather than silently skipped:

```go
		if err == nil || !strings.Contains(err.Error(), "refusing") || !strings.Contains(err.Error(), "not "+shortSHA(sha)) {
			t.Fatalf("an artifact whose run is for another commit must be refused, naming why: %v", err)
		}
```

- [ ] **Step 3: Run, expect FAIL**

Run: `go test ./internal/cli/ -run 'TestPullFloorRefusesUntrustedRuns|TestIndexPullGHProblemsAreExplained' 2>&1 | tail -20`.

Expected: a build failure, `rep.Run undefined (type pullReport has no field or method Run)`. Once that compiles, the subtests fail because nothing is refused yet.

- [ ] **Step 4: Implement the lookup with the floor**

In `internal/cli/index_artifact.go`:

(a) Add `Workflow string` to `pullOptions` (after `Lookback int`).

(b) Add to `pullReport`, after `Updated`:

```go
	// Run is the CI run the artifact came from, as GitHub records it.
	Run *pulledRun `json:"run,omitempty"`
	// Refused lists artifacts that were found and refused by the floor check.
	Refused []string `json:"refused,omitempty"`
```

(c) Replace `findArtifact` (lines 559-578) with:

```go
// artifactMatch is the outcome of findArtifact.
type artifactMatch struct {
	Art     ghArtifact
	Run     pulledRun
	Behind  int  // 0 for an exact match, else the 1-based position in history
	Found   bool
	Expired bool // an artifact for some candidate commit existed but had expired
	// Refused names each artifact found and refused by the floor check.
	Refused []string
}

// findArtifact looks for a trusted artifact of want, then of each earlier
// commit in order. An artifact that fails the floor (pullproof.go) is
// refused, recorded and skipped.
func findArtifact(ctx context.Context, gh *ghClient, repo, prefix, want string, history []string, f pullFloor) (artifactMatch, error) {
	var m artifactMatch
	candidates := append([]string{want}, history...)
	for i, sha := range candidates {
		a, run, ok, expired, refused, err := gh.lookup(ctx, repo, prefix, sha, f)
		if err != nil {
			return artifactMatch{}, err
		}
		m.Expired = m.Expired || expired
		m.Refused = append(m.Refused, refused...)
		if ok {
			m.Art, m.Run, m.Behind, m.Found = a, run, i, true
			return m, nil
		}
	}
	return m, nil
}
```

(d) Replace `lookup` (lines 653-688) with this, and add `floorFor` and `workflowRun` after it:

```go
// lookup finds the newest unexpired artifact for sha that clears the floor.
// expired reports that artifacts for sha exist but all have expired; refused
// names each artifact for sha the floor turned away, and why.
func (c *ghClient) lookup(ctx context.Context, repo, prefix, sha string, f pullFloor) (a ghArtifact, run pulledRun, ok, expired bool, refused []string, err error) {
	name := prefix + sha
	stdout, stderr, err := c.run(ctx, "", "api", fmt.Sprintf("repos/%s/actions/artifacts?name=%s&per_page=100", repo, name))
	if err != nil {
		return ghArtifact{}, pulledRun{}, false, false, nil, ghAPIError(repo, stderr, err)
	}
	var resp struct {
		Artifacts []ghArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		return ghArtifact{}, pulledRun{}, false, false, nil, fmt.Errorf("could not read GitHub's artifact listing: %w", err)
	}
	var cands []ghArtifact
	for _, x := range resp.Artifacts {
		if x.Name != name {
			continue
		}
		if x.Expired {
			if strings.EqualFold(x.WorkflowRun.HeadSHA, sha) {
				expired = true
			}
			continue
		}
		// The name is chosen by the uploader; what GitHub records about the
		// run is what is trusted. See pullproof.go.
		if why := artifactFloor(x, sha, f); why != "" {
			refused = append(refused, fmt.Sprintf("artifact %d for %s: %s", x.ID, shortSHA(sha), why))
			continue
		}
		cands = append(cands, x)
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].CreatedAt > cands[j].CreatedAt })
	for _, x := range cands {
		r, err := c.workflowRun(ctx, repo, x.WorkflowRun.ID)
		if err != nil {
			return ghArtifact{}, pulledRun{}, false, expired, refused, err
		}
		if why := runFloor(r, x, f); why != "" {
			refused = append(refused, fmt.Sprintf("artifact %d for %s: %s", x.ID, shortSHA(sha), why))
			continue
		}
		return x, describeRun(r, x), true, expired, refused, nil
	}
	return ghArtifact{}, pulledRun{}, false, expired, refused, nil
}

// workflowRun reads the run an artifact names.
func (c *ghClient) workflowRun(ctx context.Context, repo string, id int64) (ghRun, error) {
	stdout, stderr, err := c.run(ctx, "", "api", fmt.Sprintf("repos/%s/actions/runs/%d", repo, id))
	if err != nil {
		return ghRun{}, ghAPIError(repo, stderr, err)
	}
	var r ghRun
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		return ghRun{}, fmt.Errorf("could not read GitHub's record of run %d: %w", id, err)
	}
	return r, nil
}

// floorFor reads the repository's id and default branch, which every
// artifact's run is checked against, and adds the pinned workflow.
func (c *ghClient) floorFor(ctx context.Context, repo, workflow string) (pullFloor, error) {
	stdout, stderr, err := c.run(ctx, "", "api", "repos/"+repo)
	if err != nil {
		return pullFloor{}, ghAPIError(repo, stderr, err)
	}
	var r struct {
		ID            int64  `json:"id"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		return pullFloor{}, fmt.Errorf("could not read GitHub's record of %s: %w", repo, err)
	}
	if r.ID == 0 || r.DefaultBranch == "" {
		return pullFloor{}, fmt.Errorf("GitHub did not state the id and default branch of %s", repo)
	}
	return pullFloor{RepoID: r.ID, DefaultBranch: r.DefaultBranch, Workflow: strings.TrimSpace(workflow)}, nil
}
```

Add `"sort"` to the file's imports if it is not there.

(e) In `pullIndexArtifact`, replace the block from `steps.step("Finding CI's index for "…` through `artCommit = history[behind-1]` / `}` with:

```go
	workflow := opt.Workflow
	if workflow == "" {
		workflow = g.Config().PullWorkflow
	}
	floor, err := gh.floorFor(ctx, repo, workflow)
	if err != nil {
		return nil, err
	}
	steps.step("Finding CI's index for " + shortSHA(want) + " in " + repo)
	match, err := findArtifact(ctx, gh, repo, indexArtifactPrefix, want, history, floor)
	if err != nil {
		return nil, err
	}
	if !match.Found {
		if len(match.Refused) > 0 {
			return nil, fmt.Errorf("refusing every index artifact found in %s: %s — run 'graphlume index' to build locally",
				repo, strings.Join(match.Refused, "; "))
		}
		if match.Expired {
			return nil, fmt.Errorf("the index artifact for %s has expired (GitHub deletes artifacts after their retention period); "+
				"re-run the CI index job for that commit, or run 'graphlume index' to build locally", shortSHA(want))
		}
		return nil, fmt.Errorf("no index artifact %s%s found in %s, nor for the %d earlier first-parent commits; "+
			"CI has not uploaded one (see the upload-index input of the GraphLume action) — run 'graphlume index' to build locally",
			indexArtifactPrefix, shortSHA(want), repo, len(history))
	}
	art, behind := match.Art, match.Behind
	artCommit := want
	if behind > 0 {
		artCommit = history[behind-1]
	}
```

(f) In the same function, directly after `if err := gh.download(ctx, repo, art.ID, zipPath); err != nil { return nil, err }`, add:

```go
	if err := checkZipDigest(zipPath, art.Digest); err != nil {
		return nil, err
	}
```

(g) In the returned `&pullReport{…}`, add `Run: &match.Run, Refused: match.Refused,`.

(h) In `newIndexPullCmd`:
- Add `workflow string` to the `var (…)` block.
- Pass `Workflow: workflow` in `pullOptions{…}`.
- Register the flag after `--lookback`:

```go
	cmd.Flags().StringVar(&workflow, "workflow", "", "accept only artifacts uploaded by this workflow file, e.g. .github/workflows/graphlume.yml (default: pull.workflow in user config, else any workflow on the default branch)")
```

- Extend the `Long` text. After item `(6)`, insert before `Only then is it moved into place, atomically.`:

```
Before any of that, the run that uploaded it must be a successful push,
schedule or workflow_dispatch run of this repository's default branch, for
exactly the commit asked about, and the downloaded zip must match the digest
GitHub recorded; --workflow (or pull.workflow in user config) also pins the
workflow file.
```

- After the "Installed the CI-built index" line in the human output, add:

```go
			if rep.Run != nil {
				_, _ = fmt.Fprintf(w, "From run %d of %s (%s on %s).\n", rep.Run.RunID, rep.Run.Workflow, rep.Run.Event, rep.Run.Branch)
			}
			for _, r := range rep.Refused {
				_, _ = fmt.Fprintf(w, "Refused %s\n", r)
			}
```

- [ ] **Step 5: Apply the same floor to `scip pull`**

In `internal/cli/scip_pull.go`:
- Add `Run *pulledRun \`json:"run,omitempty"\`` and `Refused []string \`json:"refused,omitempty"\`` to `scipPullReport`.
- Add `workflow string` to the `var` block, and register the same `--workflow` flag after `--lookback` (line 213).
- In the GitHub branch, replace the lines from `steps.step("Finding CI's compiler indexes for "…` through `if err := gh.download(ctx, r, art.ID, zipPath); err != nil { return err }` with:

```go
				wf := workflow
				if wf == "" {
					wf = g.Config().PullWorkflow
				}
				floor, err := gh.floorFor(ctx, r, wf)
				if err != nil {
					return err
				}
				steps.step("Finding CI's compiler indexes for " + shortSHA(want) + " in " + r)
				match, err := findArtifact(ctx, gh, r, scipArtifactPrefix, want, history, floor)
				if err != nil {
					return err
				}
				if !match.Found {
					if len(match.Refused) > 0 {
						return fmt.Errorf("refusing every compiler index artifact found in %s: %s; 'graphlume resolve' builds them here",
							r, strings.Join(match.Refused, "; "))
					}
					why := "CI has not uploaded one (see the upload-scip input of the GraphLume action)"
					if match.Expired {
						why = "it has expired"
					}
					return fmt.Errorf("no compiler index artifact %s%s in %s, nor for the %d earlier first-parent commits: %s; "+
						"'graphlume resolve' builds them here", scipArtifactPrefix, shortSHA(want), r, len(history), why)
				}
				rep.Commit, rep.CommitsBehind, rep.ArtifactID = want, match.Behind, match.Art.ID
				rep.Run, rep.Refused = &match.Run, match.Refused
				if match.Behind > 0 {
					rep.Commit = history[match.Behind-1]
				}
				zipPath := filepath.Join(stage, "artifact.zip")
				steps.step("Downloading the compiler indexes")
				if err := gh.download(ctx, r, match.Art.ID, zipPath); err != nil {
					return err
				}
				if err := checkZipDigest(zipPath, match.Art.Digest); err != nil {
					return err
				}
```

- Add `"strings"` to the imports if missing.
- In the `Long` text, after the paragraph ending `…instead of running the indexer.`, add: `The artifact is used only when the run that uploaded it clears the same check as 'index pull' (a successful push, schedule or workflow_dispatch run of the default branch, for that commit, with a matching digest).`

- [ ] **Step 6: Docs**

In `docs/CLI.md`:
- Line 411: change the synopsis to `graphlume index pull [--commit SHA] [--repo OWNER/NAME] [--force] [--update] [--lookback N] [--workflow FILE]`.
- Line 1445: change to `graphlume scip pull [--commit SHA] [--repo OWNER/NAME] [--lookback N] [--workflow FILE] [--from DIR]`.
- In the `index pull` bullet list (after the bullet that starts `- When the commit has no artifact`), add:

```markdown
- **Which runs are trusted.** An artifact is used only when GitHub records that
  the run which uploaded it built exactly that commit, in this repository (not a
  fork), from a `push`, `schedule` or `workflow_dispatch` event on the default
  branch, and finished successfully. The downloaded zip must match the digest
  GitHub recorded at upload (artifacts from `actions/upload-artifact` v4 or
  later). `--workflow FILE`, or `pull: {workflow: FILE}` in user config (never
  `.graphlume.yml`), also pins the workflow file. A refused artifact is named
  with the reason, and an older commit's artifact is tried next. The report's
  `run` field names the run that was used.
```

Then run `scripts/sync-cli-reference.sh && scripts/gen-llms-full.sh`.

- [ ] **Step 7: Run, expect PASS**

Run: `go test ./internal/cli/ -run 'TestPullFloorRefusesUntrustedRuns|TestIndexPull|TestIndexExport|TestSCIPPull|TestTheCLIReferenceCopyMatches|TestEveryCommandIsDocumented' 2>&1 | tail -3`.

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/cli`.

- [ ] **Step 8: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/...`.

Expected: `ok`.

- [ ] **Step 9: Commit**

```bash
git add internal/cli/index_artifact.go internal/cli/scip_pull.go internal/cli/index_artifact_test.go docs/CLI.md docs/reference/cli.md llms-full.txt
git commit -m "pull: refuse artifacts not built by a successful default-branch run of this repository, and check the zip digest"
```

---

## Task 3: The token-in-URL form answers only requests from this machine

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/serve_http.go:35-55`, `:70-80`, `:150-280` and `:288-328`;
  - `internal/cli/serve.go:130-150`, `:250-290` and `:325-340`;
  - `internal/cli/serve_http_test.go:26-61`, `:124-160` and `:286-295`.
- Do not touch: `serve_team.go`, `restapi`
- Done when: `go test -race ./internal/cli/ -run 'TestHTTP|TestServe|TestPathToken|TestTheCLIReferenceCopyMatches'` passes

**Files:**
- Create: `internal/cli/serve_pathtoken_test.go`
- Modify: `internal/cli/serve_http.go`, `internal/cli/serve.go`, `internal/cli/serve_http_test.go:286-295`, `docs/CLI.md:4167-4168`, `docs/reference/cli.md` (regenerated), `docs/guides/coding-agents.md:103,110-142`, `llms-full.txt` (regenerated)

- [ ] **Step 1: Write the failing tests**

Create `internal/cli/serve_pathtoken_test.go`:

```go
package cli

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// pathTokenHandler is the HTTP handler, called directly so a test can say
// where a request came from (RemoteAddr), which a real listener decides.
func pathTokenHandler(t *testing.T, opts httpServeOptions) http.Handler {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv, err := devmcp.New(devmcp.Deps{
		Registry: registry.New(db),
		Graph:    graph.New(db),
		Config:   config.Config{MCPProfile: config.MCPMinimal},
	})
	if err != nil {
		t.Fatalf("build mcp server: %v", err)
	}
	opts.Token = testToken
	return newHTTPMCPHandler(srv.SDK(), opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func pathTokenRequest(h http.Handler, path, remote string, headers map[string]string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Host = "127.0.0.1:7788"
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

const pathTokenForTest = "fedcba9876543210fedcba9876543210"

// The URL form of the token leaks into proxy and tunnel logs. It is answered
// for a request from this machine; one that arrived through a tunnel or proxy
// needs the header, or a separate path token the user opted into.
func TestPathTokenIsLocalOnlyByDefault(t *testing.T) {
	h := pathTokenHandler(t, httpServeOptions{AllowedHosts: []string{"tunnel.example"}})
	local := "127.0.0.1:50000"

	if code, _ := pathTokenRequest(h, mcpPath+"/"+testToken, local, nil); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("a local client using the path form got %d", code)
	}
	for name, tc := range map[string]struct {
		remote  string
		headers map[string]string
	}{
		"through an allowed tunnel host": {local, map[string]string{"Host": "tunnel.example"}},
		"forwarded by a proxy":           {local, map[string]string{"X-Forwarded-For": "203.0.113.9"}},
		"cloudflare tunnel":              {local, map[string]string{"Cf-Connecting-Ip": "203.0.113.9"}},
		"from another machine":           {"203.0.113.9:4000", nil},
	} {
		code, body := pathTokenRequest(h, mcpPath+"/"+testToken, tc.remote, tc.headers)
		if code != http.StatusUnauthorized || !strings.Contains(body, "--allow-path-token-remote") {
			t.Errorf("%s: path form got %d %q; want 401 naming --allow-path-token-remote", name, code, body)
		}
	}
	// The header form is unaffected.
	if code, _ := pathTokenRequest(h, mcpPath, local, map[string]string{
		"Host": "tunnel.example", "Authorization": "Bearer " + testToken,
	}); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("bearer header through the tunnel got %d", code)
	}
}

// With the opt-in, a remote request may carry the separate path token, and
// never the bearer token.
func TestPathTokenRemoteOptInUsesItsOwnToken(t *testing.T) {
	h := pathTokenHandler(t, httpServeOptions{AllowedHosts: []string{"tunnel.example"}, PathToken: pathTokenForTest})
	via := map[string]string{"Host": "tunnel.example"}
	if code, _ := pathTokenRequest(h, mcpPath+"/"+pathTokenForTest, "127.0.0.1:50000", via); code == http.StatusUnauthorized {
		t.Fatal("the path token was refused through the tunnel")
	}
	if code, _ := pathTokenRequest(h, mcpPath+"/"+testToken, "127.0.0.1:50000", via); code != http.StatusUnauthorized {
		t.Fatalf("the bearer token was accepted in a remote URL (%d); only the path token may be", code)
	}
}

func TestRequestIsLocal(t *testing.T) {
	for _, tc := range []struct {
		host, remote string
		hdr          string
		want         bool
	}{
		{"127.0.0.1:7788", "127.0.0.1:1", "", true},
		{"localhost:7788", "[::1]:1", "", true},
		{"tunnel.example", "127.0.0.1:1", "", false},
		{"127.0.0.1:7788", "192.0.2.4:1", "", false},
		{"127.0.0.1:7788", "127.0.0.1:1", "X-Forwarded-For", false},
		{"127.0.0.1:7788", "127.0.0.1:1", "Forwarded", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/mcp/x", nil)
		r.Host, r.RemoteAddr = tc.host, tc.remote
		if tc.hdr != "" {
			r.Header.Set(tc.hdr, "203.0.113.9")
		}
		if got := requestIsLocal(r); got != tc.want {
			t.Errorf("host %s remote %s header %q: local = %v, want %v", tc.host, tc.remote, tc.hdr, got, tc.want)
		}
	}
}
```

In `internal/cli/serve_http_test.go`, in `TestServeRejectsHTTPOnlyFlagsWithoutHTTP` (line 286), change the slice to:

```go
	for _, args := range [][]string{{"serve", "--allow-remote"}, {"serve", "--allowed-host", "x.example"}, {"serve", "--reuse-token"}, {"serve", "--allow-path-token-remote"}} {
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run 'TestPathToken|TestRequestIsLocal|TestServeRejectsHTTPOnlyFlagsWithoutHTTP' 2>&1 | head`.

Expected: a build failure, with `unknown field PathToken in struct literal` and `undefined: requestIsLocal`.

- [ ] **Step 3: Implement the guard**

In `internal/cli/serve_http.go`:

(a) Add to `httpServeOptions`, after `Token`:

```go
	// PathToken is the only token a request from beyond this machine may put
	// in the URL (/mcp/<token>). It is generated per run by
	// --allow-path-token-remote, differs from Token, and is never read from
	// the environment. Empty: the path form answers only requests from this
	// machine (requestIsLocal).
	PathToken string
	// PathTokenFile is where PathToken was written, for the start-up text.
	PathTokenFile string
```

(b) Below `isLoopbackHost`, add:

```go
// forwardingHeaders are set by proxies and tunnels. A request carrying any of
// them came from somewhere else, whatever its Host says.
var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Cf-Connecting-Ip", "True-Client-Ip"}

// requestIsLocal reports whether r was made on this machine directly: a
// loopback Host, a loopback peer, and no sign of having been forwarded. A
// tunnel's request fails at least one of the three: its Host is the tunnel's
// name, or the tunnel adds a forwarding header.
func requestIsLocal(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !isLoopbackHost(strings.ToLower(host)) {
		return false
	}
	peer := r.RemoteAddr
	if h, _, err := net.SplitHostPort(peer); err == nil {
		peer = h
	}
	if ip := net.ParseIP(strings.Trim(peer, "[]")); ip == nil || !ip.IsLoopback() {
		return false
	}
	for _, h := range forwardingHeaders {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return true
}

// remotePathTokenRefusal is the body of the 401 a forwarded or remote
// /mcp/<token> request gets.
const remotePathTokenRefusal = "the /mcp/<token> form is answered only for requests made on this machine, because a URL " +
	"ends up in proxy and tunnel logs; send 'Authorization: Bearer <token>' to /mcp, or start the server with " +
	"--allow-path-token-remote and use the separate path token it writes to .graphlume/mcp-path-token"

// newPathToken is a fresh random token for --allow-path-token-remote.
func newPathToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate path token: %w", err)
	}
	return hex.EncodeToString(b), nil
}
```

(c) In `newHTTPHandler`, directly after the `tokenOK` closure, add:

```go
	wantPath := []byte(opts.PathToken)
	pathTokenOK := func(got string) bool {
		return len(wantPath) > 0 && got != "" && subtle.ConstantTimeCompare([]byte(got), wantPath) == 1
	}
```

Then replace the case:

```go
		case strings.HasPrefix(path, mcpPath+"/"):
			next, authorized = mcp, tokenOK(strings.TrimPrefix(path, mcpPath+"/"))
```

with:

```go
		case strings.HasPrefix(path, mcpPath+"/"):
			seg := strings.TrimPrefix(path, mcpPath+"/")
			if !requestIsLocal(r) {
				// Never the bearer token in a URL that crossed a proxy.
				if !pathTokenOK(seg) {
					w.Header().Set("WWW-Authenticate", `Bearer realm="graphlume"`)
					http.Error(w, remotePathTokenRefusal, http.StatusUnauthorized)
					return
				}
				next, authorized = mcp, true
				break
			}
			next, authorized = mcp, tokenOK(seg) || pathTokenOK(seg)
```

(d) In `serveHTTP`, replace the single `Send it as …` `Fprintf` in the `else` branch with:

```go
		switch {
		case opts.PathToken != "":
			_, _ = fmt.Fprintf(out, "Send it as 'Authorization: Bearer <token>'. A client beyond this machine that cannot set headers uses %s/<path token>, with the path token in %s.\n",
				endpoint, opts.PathTokenFile)
		case opts.AllowRemote || len(opts.AllowedHosts) > 0:
			_, _ = fmt.Fprintln(out, "Send it as 'Authorization: Bearer <token>'. The /mcp/<token> form answers only requests made on this machine; see --allow-path-token-remote.")
		default:
			_, _ = fmt.Fprintf(out, "Send it as 'Authorization: Bearer <token>', or use %s/<token> if an MCP client on this machine cannot set headers.\n", endpoint)
		}
```

`crypto/rand`, `crypto/subtle` and `encoding/hex` are already imported in serve_http.go (`resolveToken` uses `rand.Read` and `hex`).

In `internal/cli/serve.go`:

(e) Add `allowPathTokenRemote bool` to the `var (…)` block next to `reuseToken bool` (line 35).

(f) After the `--reuse-token` validation (line 143-145), add:

```go
			if httpAddr == "" && allowPathTokenRemote {
				return errors.New("--allow-path-token-remote applies only with --http")
			}
			if tokensFile != "" && allowPathTokenRemote {
				return errors.New("--allow-path-token-remote cannot be used with --tokens-file: a shared server reads tokens from the Authorization header only")
			}
```

(g) In the `if httpAddr != "" {` branch, directly before `return serveHTTP(ctx, srv.SDK(), api, httpServeOptions{`, add:

```go
				var pathToken, pathTokenFile string
				if allowPathTokenRemote {
					if pathToken, err = newPathToken(); err != nil {
						return err
					}
					pathTokenFile = filepath.Join(filepath.Dir(dbPath), "mcp-path-token")
					if err := writeTokenFile(pathTokenFile, pathToken); err != nil {
						return err
					}
				}
```

Then add `PathToken: pathToken, PathTokenFile: pathTokenFile,` to that `httpServeOptions{…}` literal.

(h) Register the flag after `--allowed-host` (line 333):

```go
	cmd.Flags().BoolVar(&allowPathTokenRemote, "allow-path-token-remote", false,
		"with --http, answer /mcp/<path token> for requests through a tunnel or proxy; the path token is new each run, separate from the bearer token, and written to .graphlume/mcp-path-token")
```

- [ ] **Step 4: Docs**

`docs/CLI.md`: after the `--allowed-host` row (line 4168), add:

```markdown
| `--allow-path-token-remote` | with `--http`, also answer `/mcp/<path token>` for a request that came through a tunnel or proxy. The path token is new each run, separate from the bearer token, and written to `.graphlume/mcp-path-token`. Without it the `/mcp/<token>` form answers only requests made on this machine. Not valid with `--tokens-file` |
```

`docs/guides/coding-agents.md`:

- Line 103, ChatGPT row. Replace `graphlume serve --http 127.0.0.1:7788 --allowed-host <tunnel host>` … `/mcp/<token>`. with:

  > `graphlume serve --http 127.0.0.1:7788 --allowed-host <tunnel host> --allow-path-token-remote` behind an HTTPS tunnel you run; the connector URL is `https://<tunnel host>/mcp/<path token>`, with the path token from `.graphlume/mcp-path-token`.

- In the protection table, change the "Token on every request" cell to:

  > `Authorization: Bearer <token>`, or the token as the last path segment for a client on this machine that only takes a URL. A request through a tunnel or proxy may use the path form only with `--allow-path-token-remote`, and then only with the separate path token. Compared in constant time; a missing or wrong token gets `401`. `GRAPHLUME_MCP_TOKEN` must be at least 24 characters.

- Replace the "A cloud client (ChatGPT)" paragraph (lines 134-140) with:

```markdown
**A cloud client** (ChatGPT) cannot reach `127.0.0.1`. Run an HTTPS tunnel you
trust to `127.0.0.1:7788` and start the server with `--allowed-host` set to the
tunnel's hostname and `--allow-path-token-remote`. Give the client
`https://<tunnel host>/mcp/<path token>`, with the path token from
`.graphlume/mcp-path-token`. It is separate from the bearer token and new on
every start, so a URL that ends up in a tunnel's logs stops working when the
server stops. Without `--allow-path-token-remote`, a `/mcp/<token>` request that
arrives through a tunnel or proxy gets `401`. Prefer the header wherever the
client supports it.
```

- Update the console sample at line 120 to `Send it as 'Authorization: Bearer <token>', or use http://127.0.0.1:7788/mcp/<token> if an MCP client on this machine cannot set headers.`. Make the same edit at `docs/guides/cli-output-guide.md:2036`, and add that file to the `git add` below.

Run `scripts/sync-cli-reference.sh && scripts/gen-llms-full.sh`.

- [ ] **Step 5: Run, expect PASS**

Run: `go test ./internal/cli/ -run 'TestPathToken|TestRequestIsLocal|TestServeRejectsHTTPOnlyFlagsWithoutHTTP|TestHTTPAcceptsTheTokenAsAPathSegment|TestHTTP|TestTheCLIReferenceCopyMatches' 2>&1 | tail -3`.

Expected: `ok`. `TestHTTPAcceptsTheTokenAsAPathSegment` still passes: httptest listens on 127.0.0.1, so its request is local.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/ -run 'HTTP|Serve|PathToken|Team'`.

Expected: `ok`.

- [ ] **Step 7: Commit**

```bash
git add internal/cli/serve_http.go internal/cli/serve.go internal/cli/serve_http_test.go internal/cli/serve_pathtoken_test.go docs/CLI.md docs/reference/cli.md docs/guides/coding-agents.md docs/guides/cli-output-guide.md llms-full.txt
git commit -m "serve: the token-in-URL form answers only local requests unless --allow-path-token-remote gives a separate path token"
```

---

## Task 4: Record each withdrawn resolver edge before deleting it

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/registry/withdraw.go:40-79` (`DeleteEdges`);
  - `internal/registry/contradicted.go:50-140` (`WithdrawContradictedCalls`);
  - `internal/registry/precision.go:78-84` (`resolverSource`, `resolverConfidence`);
  - `internal/store/markdown_headings_schema_test.go`;
  - `internal/store/migrations/0001_schema.sql:177-205` (the `edges` table).
- Do not touch: `accuracy.go`, `precision.go` (Task 5), any existing `migrations/*.sql`
- Done when: `go test -race ./internal/store/... ./internal/registry/...` passes

**Files:**
- Create: `internal/store/migrations/00NN_edge_withdrawals.sql`, `internal/store/edge_withdrawals_schema_test.go`, `internal/registry/withdrawals_test.go`
- Modify: `internal/registry/withdraw.go`, `internal/registry/contradicted.go`, `README.md:165`, `docs/git-workflow.md:179`

`NN` is one more than the highest number in `ls internal/store/migrations/`. It is `0008` if W1 lands before W2/W3/W5. Use the real number everywhere below.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/edge_withdrawals_schema_test.go`:

```go
package store

import (
	"context"
	"testing"
)

// The withdrawal record survives the edge it describes and goes with the run.
func TestEdgeWithdrawalsTableCascadesWithItsRun(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if !tableExists(t, db, "edge_withdrawals") {
		t.Fatal("edge_withdrawals is missing after migrating")
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 1, 'function', 'A', 'a.go:A', 'high', 'source_code'),
		       (2, 1, 1, 'function', 'B', 'a.go:B', 'high', 'source_code')`,
		`INSERT INTO edge_withdrawals(index_run_id, evidence_file, evidence_line, src_id, dst_id, kind,
		                              confidence, source, reason, withdrawn_unix)
		 VALUES(1, 'a.go', 3, 1, 2, 'CALLS', 'high', 'source_code', 'compiler-proved-false', 1)`,
		`DELETE FROM index_runs WHERE id = 1`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%.60q: %v", s, err)
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edge_withdrawals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d withdrawal row(s) outlived their run", n)
	}
}
```

`OpenMemory` migrates. If it does not, look at `seedAdjudication` in internal/registry/accuracy_test.go: it relies on `store.OpenMemory` returning a migrated database. `tableExists` is in semantic_schema_test.go:41.

Create `internal/registry/withdrawals_test.go`:

```go
package registry

import (
	"context"
	"testing"
)

type withdrawal struct {
	file               string
	line               int64
	src, dst           int64
	kind, conf, source string
	reason             string
}

func withdrawals(t *testing.T, reg *Registry) []withdrawal {
	t.Helper()
	rows, err := reg.db.QueryContext(context.Background(), `
		SELECT evidence_file, evidence_line, src_id, dst_id, kind, confidence, source, reason
		  FROM edge_withdrawals WHERE index_run_id = 1 ORDER BY evidence_line, dst_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []withdrawal
	for rows.Next() {
		var w withdrawal
		if err := rows.Scan(&w.file, &w.line, &w.src, &w.dst, &w.kind, &w.conf, &w.source, &w.reason); err != nil {
			t.Fatal(err)
		}
		out = append(out, w)
	}
	return out
}

func edgeAt(t *testing.T, reg *Registry, line int) int64 {
	t.Helper()
	var id int64
	if err := reg.db.QueryRowContext(context.Background(),
		`SELECT id FROM edges WHERE index_run_id = 1 AND evidence_file = 'pkg/a.go' AND evidence_line = ? AND source = 'source_code'`,
		line).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// DeleteEdges is how proof.withdraw and the SCIP importer remove an edge a
// compiler proved false. The resolver's claim must outlive the row: it is
// what `accuracy` scores as a false positive.
func TestDeleteEdgesRecordsTheResolversClaim(t *testing.T) {
	reg := seedAdjudication(t, true)
	if _, err := reg.DeleteEdges(context.Background(), []int64{edgeAt(t, reg, 106)}); err != nil {
		t.Fatal(err)
	}
	got := withdrawals(t, reg)
	want := withdrawal{"pkg/a.go", 106, 1, 3, "CALLS", "high", "source_code", "compiler-proved-false"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("withdrawals = %+v, want [%+v]", got, want)
	}
}

// WithdrawContradictedCalls records the same, with its own reason.
func TestWithdrawContradictedCallsRecordsTheResolversClaim(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO compiler_coverage(index_run_id, file_id, tool) VALUES(1, 1, 'scip-go')`,
		`INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		 VALUES(1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 106, 'compiler')`,
	} {
		if _, err := reg.db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	n, _, err := reg.WithdrawContradictedCalls(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("withdrew %d edges, want 1 (line 106)", n)
	}
	got := withdrawals(t, reg)
	want := withdrawal{"pkg/a.go", 106, 1, 3, "CALLS", "high", "source_code", "compiler-contradicted"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("withdrawals = %+v, want [%+v]", got, want)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/store/ -run TestEdgeWithdrawalsTableCascadesWithItsRun`.

Expected: `--- FAIL: … edge_withdrawals is missing after migrating`.

Run: `go test ./internal/registry/ -run 'Records'`.

Expected: `--- FAIL` with `no such table: edge_withdrawals`.

- [ ] **Step 3: Write the migration**

`internal/store/migrations/00NN_edge_withdrawals.sql`:

```sql
-- 00NN_edge_withdrawals: what the resolver claimed before a compiler withdrew it.
--
-- When a compiler index proves a heuristic CALLS/INSTANTIATES edge false,
-- DeleteEdges (proof.withdraw, the SCIP importer) and WithdrawContradictedCalls
-- delete the row. That is right for the graph, but `graphlume accuracy` and
-- ResolutionPrecision score the RESOLVER, and the deleted row was exactly
-- the resolver's false positive: without this table the report forgot every
-- wrong answer a compiler had caught, and precision rose with each import.
--
-- One row per withdrawn edge, holding the resolver's own claim (its
-- prior_confidence/prior_source when an upgrade had touched the row). Keyed
-- like the edge it records, so a withdrawal applied twice is one row. Rows
-- cascade with the run and with either symbol, as the edge would have.
CREATE TABLE edge_withdrawals (
    index_run_id   INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    evidence_file  TEXT    NOT NULL,
    evidence_line  INTEGER NOT NULL,
    src_id         INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    dst_id         INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    kind           TEXT    NOT NULL,
    confidence     TEXT    NOT NULL,
    source         TEXT    NOT NULL,
    reason         TEXT    NOT NULL,
    withdrawn_unix INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (index_run_id, evidence_file, evidence_line, src_id, dst_id, kind)
) WITHOUT ROWID;

-- The symbol foreign keys cascade through these; without them deleting a
-- symbol would scan the table.
CREATE INDEX idx_edge_withdrawals_src ON edge_withdrawals(src_id);
CREATE INDEX idx_edge_withdrawals_dst ON edge_withdrawals(dst_id);
```

- [ ] **Step 4: Record before deleting**

In `internal/registry/withdraw.go`, add above `DeleteEdges`:

```go
// Reasons stored in edge_withdrawals.reason.
const (
	withdrawnCompilerProvedFalse = "compiler-proved-false"
	withdrawnCompilerContradicted = "compiler-contradicted"
)

// recordWithdrawal copies the resolver's claim of the edges about to be
// deleted into edge_withdrawals. The caller appends the WHERE predicate over
// edges e. It is read back by accuracy and precision (accuracy.go).
const recordWithdrawal = `
INSERT OR IGNORE INTO edge_withdrawals(index_run_id, evidence_file, evidence_line, src_id, dst_id, kind,
                                       confidence, source, reason, withdrawn_unix)
SELECT e.index_run_id, e.evidence_file, e.evidence_line, e.src_id, e.dst_id, e.kind,
       ` + resolverConfidence + `, ` + resolverSource + `, ?, ?
  FROM edges e
 WHERE `
```

In the `DeleteEdges` loop, directly before `res, err := tx.ExecContext(ctx, \`DELETE FROM edges WHERE id = ?\`, id)`, add:

```go
		if _, err := tx.ExecContext(ctx, recordWithdrawal+`e.id = ?`, withdrawnCompilerProvedFalse, r.now(), id); err != nil {
			return n, fmt.Errorf("registry: record withdrawn edge %d: %w", id, err)
		}
```

In `internal/registry/contradicted.go`, directly before `res, err = tx.ExecContext(ctx, \`DELETE FROM edges WHERE id IN (SELECT id FROM contradicted_edge)\`)` (line 128), add:

```go
	if _, err := tx.ExecContext(ctx, recordWithdrawal+`e.id IN (SELECT id FROM contradicted_edge)`,
		withdrawnCompilerContradicted, r.now()); err != nil {
		return 0, 0, fmt.Errorf("registry: withdraw contradicted calls: record: %w", err)
	}
```

- [ ] **Step 5: Schema-version docs**

- `README.md:165`: change `1.1.0 reads index schema v7` to `1.1.0 reads index schema vNN`, where NN is the number without leading zeros.
- `docs/git-workflow.md:177-180`: after `` `0007_markdown_headings` gives Markdown section titles a kind of their own``, insert ``, and `00NN_edge_withdrawals` keeps the resolver's claim of each edge a compiler withdrew``. Change `reports schema v7 and the next migration is` / `` `0008_` `` to the new version and the next number.

- [ ] **Step 6: Run, expect PASS**

Run: `go test ./internal/store/ ./internal/registry/ 2>&1 | tail -3`.

Expected: both `ok`. If a store test pins the latest version or the migration count, update it to the new number: run `grep -rn "LatestVersion\|len(ms) !=" internal/store/*_test.go` to find it.

- [ ] **Step 7: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/... ./internal/registry/... ./internal/resolve/scipimport/... ./internal/pipeline/...`.

Expected: `ok`.

- [ ] **Step 8: Commit**

```bash
git add internal/store/migrations/00NN_edge_withdrawals.sql internal/store/edge_withdrawals_schema_test.go internal/registry/withdraw.go internal/registry/contradicted.go internal/registry/withdrawals_test.go README.md docs/git-workflow.md
git commit -m "index: keep the resolver's claim of every edge a compiler withdraws"
```

---

## Task 5: `accuracy` and precision score withdrawn edges as the resolver's false positives

Depends on: Task 4

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/registry/accuracy.go:140-262` (`sameAnswer`, `accuracyCTE`), `:320-360` and `:382-544`;
  - `internal/registry/precision.go:78-152`;
  - `internal/registry/accuracy_plan_test.go`;
  - `internal/registry/accuracy_test.go:177-222`.
- Do not touch: `withdraw.go`, `contradicted.go`, migrations
- Done when: `go test -race ./internal/registry/...` passes

**Files:**
- Modify: `internal/registry/accuracy.go`, `internal/registry/precision.go`, `internal/registry/accuracy_test.go`, `internal/registry/accuracy_plan_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/registry/accuracy_test.go`:

```go
// A compiler withdrawing a wrong edge must not erase it from the resolver's
// score. Line 106 was answered `high` and wrong; after the withdrawal it is
// still high-and-wrong, not a miss and not gone.
func TestAccuracyAdjudicationScoresWithdrawnEdges(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"DeleteEdges", "WithdrawContradictedCalls"} {
		t.Run(how, func(t *testing.T) {
			reg := seedAdjudication(t, true)
			before, err := reg.AccuracyAdjudication(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			precBefore, err := reg.ResolutionPrecision(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			switch how {
			case "DeleteEdges":
				if _, err := reg.DeleteEdges(ctx, []int64{edgeAt(t, reg, 106)}); err != nil {
					t.Fatal(err)
				}
			default:
				for _, s := range []string{
					`INSERT INTO compiler_coverage(index_run_id, file_id, tool) VALUES(1, 1, 'scip-go')`,
					`INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
					 VALUES(1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 106, 'compiler')`,
				} {
					if _, err := reg.db.ExecContext(ctx, s); err != nil {
						t.Fatal(err)
					}
				}
				if n, _, err := reg.WithdrawContradictedCalls(ctx, 1); err != nil || n != 1 {
					t.Fatalf("withdrew %d, %v; want 1", n, err)
				}
			}
			after, err := reg.AccuracyAdjudication(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			count := func(a Adjudication, k outcomeKey) int64 {
				var n int64
				for _, o := range a.Outcomes {
					if (outcomeKey{o.Language, o.Tier, o.Correct}) == k {
						n += o.Count
					}
				}
				return n
			}
			wrongHigh := outcomeKey{"go", "high", false}
			if count(after, wrongHigh) != count(before, wrongHigh) || count(after, wrongHigh) != 1 {
				t.Errorf("high-and-wrong call sites: %d before, %d after the withdrawal; want 1 and 1",
					count(before, wrongHigh), count(after, wrongHigh))
			}
			if after.Coverage.HeuristicEdges != before.Coverage.HeuristicEdges {
				t.Errorf("resolver edges counted %d before and %d after; a withdrawn claim is still a claim",
					before.Coverage.HeuristicEdges, after.Coverage.HeuristicEdges)
			}
			precAfter, err := reg.ResolutionPrecision(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(precAfter.Rows) != fmt.Sprint(precBefore.Rows) {
				t.Errorf("precision rows changed by a withdrawal:\nbefore %+v\nafter  %+v", precBefore.Rows, precAfter.Rows)
			}
		})
	}
}
```

`edgeAt` comes from Task 4's `withdrawals_test.go`. Add `"fmt"` to accuracy_test.go's imports if it is missing.

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/registry/ -run TestAccuracyAdjudicationScoresWithdrawnEdges`.

Expected: `--- FAIL`. It reports `high-and-wrong call sites: 1 before, 0 after` and `resolver edges counted 13 before and 12 after`. The precision rows differ too.

- [ ] **Step 3: Rewrite the scoring CTE**

In `internal/registry/accuracy.go`, add these bullets at the end of the doc comment above `accuracyCTE`, after the `scored` bullet:

```go
//   - withdrawn: the resolver's claims a compiler withdrew (edge_withdrawals,
//     written by DeleteEdges and WithdrawContradictedCalls). They are scored
//     exactly like live heur rows. Leaving them out scored every false
//     positive a compiler caught as if the resolver had never made it.
//   - pairs: truth joined to heur, UNION ALL truth joined to withdrawn, one
//     row per (site, edge). Union-ing inside heur instead makes SQLite
//     materialise every edge of the run; this shape keeps both probes on
//     indexes (idx_edges_evidence, and edge_withdrawals' primary key), and
//     the only extra plan step is the scan of pairs itself.
```

Replace the `heur AS (…)` and `scored AS (…)` parts of the `accuracyCTE` constant with this. Keep `unambiguous` and `truth` unchanged.

```go
heur AS (
    SELECT e.evidence_file AS f, e.evidence_line AS l, e.dst_id, e.kind AS ekind,
           ` + resolverConfidence + ` AS confidence
      FROM edges e
     WHERE e.index_run_id = ? AND e.kind IN ('CALLS', 'INSTANTIATES')
       AND ` + resolverSource + ` = 'source_code'),
withdrawn AS (
    SELECT w.evidence_file AS f, w.evidence_line AS l, w.dst_id, w.kind AS ekind, w.confidence AS confidence
      FROM edge_withdrawals w
     WHERE w.index_run_id = ? AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code'),
pairs AS (
    SELECT t.f AS f, t.l AS l, t.lang AS lang,
           (CASE WHEN ` + sameAnswer + ` THEN 1 ELSE 0 END) AS correct,
           (CASE WHEN h.confidence IS NULL THEN NULL ELSE ` + rankOf + ` END) AS any_rank,
           (CASE WHEN ` + sameAnswer + ` THEN ` + rankOf + ` ELSE NULL END) AS hit_rank
      FROM truth t
      LEFT JOIN heur h ON h.f = t.f AND h.l = t.l
                      AND (SELECT hs.name FROM symbols hs WHERE hs.id = h.dst_id) = t.name
    UNION ALL
    SELECT t.f, t.l, t.lang,
           (CASE WHEN ` + sameAnswer + ` THEN 1 ELSE 0 END),
           ` + rankOf + `,
           (CASE WHEN ` + sameAnswer + ` THEN ` + rankOf + ` ELSE NULL END)
      FROM truth t
     CROSS JOIN withdrawn h ON h.f = t.f AND h.l = t.l
                      AND (SELECT hs.name FROM symbols hs WHERE hs.id = h.dst_id) = t.name),
scored AS (
    SELECT f, l, lang, MAX(correct) AS correct, MIN(any_rank) AS any_rank, MIN(hit_rank) AS hit_rank
      FROM pairs
     GROUP BY f, l, lang)
`
```

Add, next to `sameAnswer`:

```go
// rankOf orders h.confidence numerically: MIN over the strings would put
// 'high' < 'low' < 'medium'. The store's CHECK constraint fixes the
// vocabulary, so the mapping is total. tierByRank inverts it.
const rankOf = `(CASE h.confidence WHEN 'exact' THEN 0 WHEN 'high' THEN 1
                                  WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END)`
```

The CTE now has five `?` (unambiguous, truth, truth's EXISTS, heur, withdrawn):

- `TruthCallSites` (line 327): pass `runID, runID, runID, runID, runID`.
- `accuracyOutcomes` (line 355): pass `runID, runID, runID, runID, runID`.
- `accuracyMisses` (line 521): pass `runID, runID, runID, runID, runID, runID` (six: five for the CTE and one for `fl.index_run_id = ?`).

- [ ] **Step 4: Count withdrawn claims as resolver edges**

In `accuracyCoverage`, replace the `HeuristicEdges` query with this (`?1` binds the one argument twice):

```go
		{&cov.HeuristicEdges, `SELECT
		     (SELECT COUNT(*) FROM edges e
		       WHERE e.index_run_id = ?1 AND e.kind IN ('CALLS', 'INSTANTIATES')
		         AND ` + resolverSource + ` = 'source_code')
		   + (SELECT COUNT(*) FROM edge_withdrawals w
		       WHERE w.index_run_id = ?1 AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code')`},
```

In `accuracyLanguages`, append a fourth entry to `queries`:

```go
		{`SELECT COALESCE(NULLIF(f.language, ''), 'unknown') AS lang, COUNT(*), 0
		    FROM edge_withdrawals w
		    JOIN symbols s ON s.id = w.src_id
		    JOIN files f ON f.id = s.file_id
		   WHERE w.index_run_id = ? AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code'
		   GROUP BY lang`,
			func(l *LanguageCoverage, a, _ int64) { l.HeuristicEdges += a }},
```

In `internal/registry/precision.go`:

- Replace the `HeuristicEdges` count query with the same `?1` form as above, over `e` and `w`.
- In the main query, replace the `heuristic AS (…)` CTE with:

```go
		heuristic AS (
		    SELECT e.dst_id, `+resolverConfidence+` AS confidence,
		           e.evidence_file AS f, e.evidence_line AS l, hs.name AS name
		      FROM edges e
		      JOIN symbols hs ON hs.id = e.dst_id
		     WHERE e.index_run_id = ? AND e.kind IN ('CALLS', 'INSTANTIATES')
		       AND `+resolverSource+` = 'source_code'
		    -- A claim a compiler withdrew is still the resolver's answer; see
		    -- edge_withdrawals and accuracyCTE.
		    UNION ALL
		    SELECT w.dst_id, w.confidence, w.evidence_file, w.evidence_line, hs.name
		      FROM edge_withdrawals w
		      JOIN symbols hs ON hs.id = w.dst_id
		     WHERE w.index_run_id = ? AND w.kind IN ('CALLS', 'INSTANTIATES') AND w.source = 'source_code'),
```

- Change its arguments from `runID, runID` to `runID, runID, runID`.

- [ ] **Step 5: Update the plan gate**

In `internal/registry/accuracy_plan_test.go`:

- `planFor`: pass five runIDs: `…FROM scored", 1, 1, 1, 1, 1)`.
- `TestAccuracyQueryDoesNotNestLoopTheBigSide`: change the bare-scan condition to skip the materialised union:

```go
		if strings.HasPrefix(l, "SCAN") && !strings.Contains(l, "USING") && l != "SCAN pairs" {
```

Add this sentence to the test's doc comment: "`SCAN pairs` is the GROUP BY over the materialised union of live and withdrawn answers; it is one pass over rows already restricted to adjudicated sites, not a product."

- [ ] **Step 6: Run, expect PASS**

Run: `go test ./internal/registry/ -run 'TestAccuracy|TestResolutionPrecision|TestDeleteEdges|TestWithdrawContradicted' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`.

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/registry`.

If `TestAccuracyQueryUsesItsIndexes` fails, print the plan with `go test ./internal/registry/ -run TestAccuracyQueryUsesItsIndexes -v`. Both `idx_edges_evidence` and `idx_refs_file_line` must still appear. The shape above was checked with sqlite3 3.51.0 on a fixture: identical outcome rows before a withdrawal, and identical again after a recorded one.

- [ ] **Step 7: Vet and race**

Run: `go vet ./... && go test -race ./internal/registry/... ./internal/cli/ -run 'Accuracy|Doctor|Precision'`.

Expected: `ok`.

- [ ] **Step 8: Commit**

```bash
git add internal/registry/accuracy.go internal/registry/precision.go internal/registry/accuracy_test.go internal/registry/accuracy_plan_test.go
git commit -m "accuracy: a wrong edge a compiler withdrew still counts against the resolver"
```

---

## Task 6: Servers answer from an index installed while they run

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/agentserver.go:27-60` (`agentServerOptions`) and `:80-185` (`openAgentServer`);
  - `internal/cli/serve_noindex.go:139-157` and `:382-432` (the forwarding middleware this copies);
  - `internal/cli/index_artifact.go:983-1011` (`installIndex`);
  - `internal/cli/editrefresh_test.go:20-76` (`editSession`, `ask`).
- Do not touch: `serve_noindex.go`, `installIndex`, `internal/mcp`
- Done when: `go test -race ./internal/cli/ -run 'TestAnswersComeFromAnIndexInstalledWhileServing|TestTheNextAnswer|Pending|NoIndex'` passes

**Files:**
- Create: `internal/cli/indexreopen.go`, `internal/cli/indexreopen_test.go`
- Modify: `internal/cli/agentserver.go`

`installIndex` renames a new file over `index.db`. A server that opened the old file keeps reading its unlinked inode for the rest of its life, so `index pull --force` and `snapshot pull` have no effect on a running `serve` until it restarts.

- [ ] **Step 1: Write the failing test**

`internal/cli/indexreopen_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// `index pull --force` and `snapshot pull` rename a new index.db over the one
// a running server opened. The next answer must come from the new file.
func TestAnswersComeFromAnIndexInstalledWhileServing(t *testing.T) {
	skipWithoutGitOrSh(t)
	root, inv := editSession(t, false)
	if _, p := ask(t, inv, "symbol", `{"name":"Alpha"}`); len(p.Items) == 0 {
		t.Fatal("Alpha not found in the index the server opened")
	}

	other := indexedRepo(t) // defines Save and Create
	art := exportTo(t, other)
	raw, err := os.ReadFile(filepath.Join(art, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	candidate := filepath.Join(root, ".graphlume", "candidate.db")
	if err := os.WriteFile(candidate, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installIndex(context.Background(), candidate, dbPath); err != nil {
		t.Fatalf("install: %v", err)
	}

	if _, p := ask(t, inv, "symbol", `{"name":"Save"}`); len(p.Items) == 0 {
		t.Fatal("the answer still comes from the index that was replaced")
	}
	if _, p := ask(t, inv, "symbol", `{"name":"Alpha"}`); len(p.Items) != 0 {
		t.Fatalf("Alpha, only in the old index, is still answered: %+v", p.Items)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestAnswersComeFromAnIndexInstalledWhileServing`.

Expected: `--- FAIL: … the answer still comes from the index that was replaced`.

- [ ] **Step 3: Implement the reopener**

`internal/cli/indexreopen.go`:

```go
package cli

import (
	"context"
	"errors"
	"os"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// indexReopener moves a running server's answers onto an index.db that was
// replaced under it.
//
// installIndex (index pull, snapshot pull) renames a new file over the path.
// SQLite keeps reading the inode it opened, so without this a server answers
// from the replaced index until it restarts. Before each tool call the path is
// stat'ed; when it names a different file, a fresh server is opened on it
// (with the same options) and the call is forwarded there, as pendingServer
// does once an index appears. The previous fresh server is closed once the
// calls it is serving have returned.
//
// Known limit: resources and prompts are still answered by the first server.
// They describe the project, not the index contents.
type indexReopener struct {
	ctx    context.Context
	g      *Global
	opts   agentServerOptions
	dbPath string

	mu     sync.Mutex
	opened os.FileInfo // the file current answers come from
	failed os.FileInfo // a replacement that would not open; not retried
	live   *reopenedServer
}

type reopenedServer struct {
	inv   *devmcp.Invoker
	stop  func()
	calls sync.WaitGroup
}

func (s *reopenedServer) retire() {
	s.calls.Wait()
	_ = s.inv.Close()
	s.stop()
}

// current returns the server to forward a call to, nil for "answer it
// yourself". A non-nil result has had calls.Add(1); the caller must Done it.
func (r *indexReopener) current() *reopenedServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	keep := func() *reopenedServer {
		if r.live != nil {
			r.live.calls.Add(1)
		}
		return r.live
	}
	fi, err := os.Stat(r.dbPath)
	if err != nil {
		return keep() // mid-swap or removed: answer from what is open
	}
	if r.opened == nil {
		r.opened = fi
		return keep()
	}
	if os.SameFile(fi, r.opened) || (r.failed != nil && os.SameFile(fi, r.failed)) {
		return keep()
	}
	opts := r.opts
	opts.noReopen = true
	srv, stop, err := openAgentServer(r.ctx, r.g, opts)
	if err == nil {
		var inv *devmcp.Invoker
		if inv, err = srv.NewInvoker(r.ctx, "reopen"); err == nil {
			old := r.live
			r.live = &reopenedServer{inv: inv, stop: stop}
			r.opened, r.failed = fi, nil
			if old != nil {
				go old.retire()
			}
			return keep()
		}
		stop()
	}
	r.failed = fi
	r.g.Log().Warn("the index was replaced but the new file could not be opened; answering from the one already open",
		"path", r.dbPath, "error", err)
	return keep()
}

func (r *indexReopener) close() {
	r.mu.Lock()
	live := r.live
	r.live = nil
	r.mu.Unlock()
	if live != nil {
		live.retire()
	}
}

func (r *indexReopener) middleware(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		call, ok := req.(*sdk.CallToolRequest)
		if !ok || call.Params == nil {
			return next(ctx, method, req)
		}
		live := r.current()
		if live == nil {
			return next(ctx, method, req)
		}
		defer live.calls.Done()
		res, err := live.inv.Call(ctx, call.Params.Name, call.Params.Arguments)
		if err != nil {
			if errors.Is(err, devmcp.ErrUnknownTool) {
				return next(ctx, method, req)
			}
			return nil, err
		}
		out := &sdk.CallToolResult{
			Content: []sdk.Content{&sdk.TextContent{Text: res.Text}},
			IsError: res.IsError,
		}
		if len(res.Structured) > 0 {
			out.StructuredContent = res.Structured
		}
		return out, nil
	}
}
```

- [ ] **Step 4: Install it in `openAgentServer`**

In `internal/cli/agentserver.go`:

(a) Add to `agentServerOptions`, as the last field:

```go
	// noReopen is set on the server indexReopener opens for a replaced
	// index, which must not watch for replacements itself.
	noReopen bool
```

(b) Replace lines 89-91:

```go
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("no index at %s — run 'graphlume init' and 'graphlume index' first", dbPath)
	}
```

with:

```go
	openedInfo, statErr := os.Stat(dbPath)
	if errors.Is(statErr, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("no index at %s — run 'graphlume init' and 'graphlume index' first", dbPath)
	}
```

(c) Replace the final `return srv, cleanup, nil` with:

```go
	if !opts.noReopen {
		ro := &indexReopener{ctx: ctx, g: g, opts: opts, dbPath: dbPath, opened: openedInfo}
		srv.SDK().AddReceivingMiddleware(ro.middleware)
		closers = append(closers, ro.close)
	}
	return srv, cleanup, nil
```

`cleanup` reads `closers` when it is called, so the appended closer runs.

- [ ] **Step 5: Run, expect PASS**

Run: `go test ./internal/cli/ -run 'TestAnswersComeFromAnIndexInstalledWhileServing|TestTheNextAnswerAfterAnEditIncludesIt' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`.

Expected: `--- PASS` for both, then `ok`.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/...`.

Expected: `ok`. If the whole package takes over 10 minutes on this machine, run `go test -race ./internal/cli/ -run 'Serve|Portal|Tool|Edit|Pending|NoIndex|Reopen|Answers'` instead.

- [ ] **Step 7: Commit**

```bash
git add internal/cli/indexreopen.go internal/cli/indexreopen_test.go internal/cli/agentserver.go
git commit -m "serve: answers come from a pulled or restored index without restarting the server"
```

---

## Task 7: A lint test that nothing opens the index file outside SQLite

**Agent brief**
- Model: sonnet
- Read first: `internal/store/sqlite.go:140-180` (why POSIX locks make a raw open dangerous), `internal/cli/docs_sync_test.go:1-40` (the `filepath.Join("..", "..")` pattern)
- Do not touch: any non-test file
- Done when: `go test ./internal/store/ -run 'TestNothingOpensTheIndexFileDirectly|TestRawDBOpenMatcher'` passes

**Files:**
- Create: `internal/store/dbopen_lint_test.go`

SQLite holds POSIX advisory locks. Closing **any** descriptor a process has on the database file drops every lock that process holds on it. One `os.Open(dbPath)` and `Close` elsewhere in the process (to hash or copy it, say) can therefore silently release a writer's lock. Task 6 makes the server watch `index.db` with `os.Stat` (safe: no descriptor). This test keeps everyone else from opening it.

- [ ] **Step 1: Write the test**

`internal/store/dbopen_lint_test.go`:

```go
package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// rawOpeners are the os functions that create a file descriptor on, or
// rewrite, a path.
var rawOpeners = map[string]bool{
	"Open": true, "OpenFile": true, "ReadFile": true, "Create": true, "WriteFile": true, "Truncate": true,
}

// dbPathArg matches an argument that names the index or one of its WAL files.
var dbPathArg = regexp.MustCompile(`(\.db"|-wal"|-shm"|\bIndexFile\b|\bindexArtifactDB\b|\bdbPath\b|\bDBPath\(\))`)

// rawDBOpens lists the os.<opener>(<db path>) calls in one Go file.
func rawDBOpens(t *testing.T, path string) []string {
	t.Helper()
	src, err := os.ReadFile(path) //nolint:gosec // a source file of this repository
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "os" || !rawOpeners[sel.Sel.Name] {
			return true
		}
		arg := string(src[fset.Position(call.Args[0].Pos()).Offset:fset.Position(call.Args[0].End()).Offset])
		// A sidecar lock file beside the index is not the index.
		if strings.Contains(arg, `".lock"`) {
			return true
		}
		if dbPathArg.MatchString(arg) {
			out = append(out, fmt.Sprintf("%s: os.%s(%s)", fset.Position(call.Pos()), sel.Sel.Name, arg))
		}
		return true
	})
	return out
}

// TestNothingOpensTheIndexFileDirectly: outside internal/store, no code opens
// index.db or its -wal/-shm with the os package. Closing such a descriptor
// drops the process's SQLite locks on the file (POSIX advisory locks are
// per process, not per descriptor). Stat, Rename and Remove do not open a
// descriptor and are allowed; reading or copying the database goes through
// SQLite (VACUUM INTO, the backup API).
func TestNothingOpensTheIndexFileDirectly(t *testing.T) {
	root := filepath.Join("..", "..")
	self := filepath.Join(root, "internal", "store")
	var hits []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "vendor", ".graphlume", ".claude", "dist":
				return filepath.SkipDir
			}
			if filepath.Clean(p) == filepath.Clean(self) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		hits = append(hits, rawDBOpens(t, p)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Errorf("code outside internal/store opens the index file with the os package; "+
			"closing that descriptor releases SQLite's locks on it. Use os.Stat, or go through store:\n  %s",
			strings.Join(hits, "\n  "))
	}
}

// TestRawDBOpenMatcher keeps the lint honest: it must flag what it exists to
// flag, and pass what it must not.
func TestRawDBOpenMatcher(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.go")
	src := `package x

import "os"

func f(dbPath, cfgPath string) {
	_, _ = os.Open(dbPath)
	_, _ = os.ReadFile(dbPath + "-wal")
	_, _ = os.Open(cfgPath)
	_, _ = os.Stat(dbPath)
	_, _ = os.OpenFile(dbPath+".lock", os.O_CREATE, 0o600)
}
`
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := rawDBOpens(t, p)
	if len(got) != 2 {
		t.Fatalf("flagged %d calls, want 2 (os.Open(dbPath), os.ReadFile(dbPath+\"-wal\")): %v", len(got), got)
	}
}
```

- [ ] **Step 2: Run it**

Run: `go test ./internal/store/ -run 'TestNothingOpensTheIndexFileDirectly|TestRawDBOpenMatcher' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`.

Expected: `--- PASS` for both. At planning time a grep found no such call in non-test code.

If `TestNothingOpensTheIndexFileDirectly` reports a hit:
- Stop: do not change non-test code in this task.
- Report the hit as a finding.
- Commit only if the hit opens a path that is not the database, after narrowing `dbPathArg` with a comment that says why.

- [ ] **Step 3: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/...`.

Expected: `ok`.

- [ ] **Step 4: Commit**

```bash
git add internal/store/dbopen_lint_test.go
git commit -m "store: a test keeps code from opening the index file outside SQLite and dropping its locks"
```

---

## Task 8: Stage `scip-pyrightconfig.json`, and never over a project's own settings

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/compilerindex.go:35-40` (`cacheKeyVersion`), `:360-370` (the caller) and `:636-686` (`stagePythonConfigs`);
  - `internal/pipeline/compilerindex.go:932-947` (`dirsUpToRoot`);
  - `internal/pipeline/compilerindex_cpprust_test.go:566-650`;
  - `internal/pipeline/staging_test.go:20-50`.
- Do not touch: `stageVueMirrors`, `stageSvelteShadows`, the TypeScript staging
- Done when: `go test -race ./internal/pipeline/ -run 'Python|Staged|Staging|Recover'` passes

**Files:**
- Modify: `internal/pipeline/compilerindex.go`, `internal/pipeline/compilerindex_cpprust_test.go`, `internal/pipeline/staging.go:16`, `internal/pipeline/staging_test.go:32`

Upstream behaviour (scip-python v0.6.8, `packages/pyright-scip/src/config.ts`):
- It reads the first of `scip-pyrightconfig.json` or `pyrightconfig.json` found in the project directory, then in each ancestor.
- It reads `pyproject.toml` (`[tool.scip]`, then `[tool.pyright]`) only when no such file exists.

- [ ] **Step 1: Write the failing tests**

In `internal/pipeline/compilerindex_cpprust_test.go`, `TestPythonSourceRootsAreConfiguredNotImported`: change `filepath.Join(root, dir, "pyrightconfig.json")` in the `for dir, w := range want` loop to `filepath.Join(root, dir, "scip-pyrightconfig.json")`.

`TestStagePythonConfigsCombinesSrcRootAndExcludes`: change `filepath.Join(srcLayout, "pyrightconfig.json")` and `filepath.Join(flat, "pyrightconfig.json")` to `"scip-pyrightconfig.json"`.

Append:

```go
// scip-python reads the first config FILE it finds walking up from the
// project, and pyproject.toml only when there is none. A staged file would
// therefore hide a project's own [tool.pyright] or an ancestor's config, so
// none is staged where either exists.
func TestStagedPythonConfigNeverShadowsTheProjects(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("pyright/pyproject.toml", "[project]\nname = \"x\"\n\n[tool.pyright]\nextraPaths = [\"lib\"]\n")
	write("scip/pyproject.toml", "[tool.scip.something]\nx = 1\n")
	write("mono/pyrightconfig.json", "{}")
	write("mono/svc/main.py", "")
	write("own/scip-pyrightconfig.json", "{}")
	write("plain/pyproject.toml", "[project]\nname = \"plain\"\n\n[tool.ruff]\nline-length = 100\n")

	ps := []indexer.Project{
		{Language: indexer.LangPython, Dir: "pyright"},
		{Language: indexer.LangPython, Dir: "scip"},
		{Language: indexer.LangPython, Dir: "mono/svc"},
		{Language: indexer.LangPython, Dir: "own"},
		{Language: indexer.LangPython, Dir: "plain"},
	}
	wrote := stagePythonConfigs(root, ps)
	if len(wrote) != 1 || wrote[0] != filepath.Join(root, "plain", "scip-pyrightconfig.json") {
		t.Fatalf("wrote %v; want only plain/scip-pyrightconfig.json", wrote)
	}
	if _, err := os.Stat(filepath.Join(root, "plain", "pyrightconfig.json")); !os.IsNotExist(err) {
		t.Errorf("a pyrightconfig.json was staged; the staged name is scip-pyrightconfig.json: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "own", "scip-pyrightconfig.json")); string(b) != "{}" {
		t.Errorf("a project's own scip-pyrightconfig.json was overwritten: %q", b)
	}
}
```

The table forms are unit-checked below. Append:

```go
func TestPyprojectAnalysisTableMatches(t *testing.T) {
	for body, want := range map[string]bool{
		"[tool.pyright]\n":            true,
		"[ tool.pyright ]\n":          true,
		"[tool.pyright.defineConstant]\n": true,
		"[tool.scip]\n":               true,
		"[tool]\npyright.include = []\n": false, // dotted keys under [tool] are rare; not matched
		"tool.pyright.include = []\n": true,
		"[tool.pyrightish]\n":         false,
		"[tool.ruff]\n":               false,
		"# [tool.pyright]\n":          false,
	} {
		if got := pyprojectAnalysisTable.MatchString(body); got != want {
			t.Errorf("%q: match = %v, want %v", body, got, want)
		}
	}
}
```

In `internal/pipeline/staging_test.go:32`, change `write("svc/pyrightconfig.json", …)` to `write("svc/scip-pyrightconfig.json", …)`. Change the next error string `(the unchanged mirror and pyrightconfig)` to `(the unchanged mirror and scip-pyrightconfig)`.

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run 'Python|Pyproject' 2>&1 | tail -8`.

Expected: a build failure, `undefined: pyprojectAnalysisTable`. Once that is fixed, the old file name fails.

- [ ] **Step 3: Implement**

In `internal/pipeline/compilerindex.go`:

(a) Line 39: `const cacheKeyVersion = "4" // 4: the staged Python config is scip-pyrightconfig.json and yields to the project's own settings`.

(b) Replace `stagePythonConfigs` and its doc comment (lines 646-686) with:

```go
// pythonConfigNames are the files scip-python reads its analysis settings
// from, in its own order (packages/pyright-scip/src/config.ts, v0.6.8).
var pythonConfigNames = []string{"scip-pyrightconfig.json", "pyrightconfig.json"}

// pyprojectAnalysisTable finds a [tool.pyright] or [tool.scip] table (or a
// dotted tool.pyright.* / tool.scip.* key at the top level) in pyproject.toml.
var pyprojectAnalysisTable = regexp.MustCompile(`(?m)^[ \t]*\[[ \t]*tool\.(pyright|scip)[ \t]*[\].]|^[ \t]*tool\.(pyright|scip)\.`)

// hasPythonAnalysisConfig reports whether scip-python already finds settings
// for the project in dir. That means one of pythonConfigNames in dir or any
// directory above it up to root, or a pyproject.toml there with a
// [tool.pyright] or [tool.scip] table. scip-python stops at the first config
// FILE and reads pyproject.toml only without one, so a staged file would hide
// all of these.
func hasPythonAnalysisConfig(root, dir string) bool {
	for _, d := range dirsUpToRoot(root, dir) {
		for _, name := range pythonConfigNames {
			if _, err := os.Lstat(filepath.Join(d, name)); err == nil {
				return true
			}
		}
		b, err := os.ReadFile(filepath.Join(d, "pyproject.toml")) //nolint:gosec // a fixed name inside the project being indexed
		if err == nil && pyprojectAnalysisTable.Match(b) {
			return true
		}
	}
	return false
}

// stagePythonConfigs writes a temporary scip-pyrightconfig.json for Python
// projects that configure neither scip-python nor pyright themselves. It
// combines src-layout extraPaths (when src/ is a real dir) with exclusions, so
// scip-python never traverses virtualenvs or caches.
//
// extraPaths tells the static analysis where a src-layout project's own
// modules are. Without it, `import click` in click's tests resolved to a copy
// in the user's site-packages, not the checkout, and no test call joined to a
// definition of the repository. This is analysis configuration: the
// repository's code is not run, and the content is a fixed literal.
//
// scip-pyrightconfig.json rather than pyrightconfig.json: scip-python reads
// it first, and an editor's pyright language server never does, so a run
// that dies before cleanup does not change the user's editor. Putting src on
// PYTHONPATH instead was rejected: the indexer starts a Python interpreter,
// which would import a sitecustomize.py or .pth file from it.
func stagePythonConfigs(root string, projects []indexer.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangPython {
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(p.Dir))
		if hasPythonAnalysisConfig(root, dir) {
			continue // the project's own settings win; see hasPythonAnalysisConfig
		}
		f := filepath.Join(dir, "scip-pyrightconfig.json")
		w, err := os.OpenFile(f, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a fixed name inside the project being indexed
		if err != nil {
			continue // already staged
		}
		content := pythonExcludeConfig
		if fi, serr := os.Lstat(filepath.Join(dir, "src")); serr == nil && fi.IsDir() {
			content = pythonRootAndExcludeConfig
		}
		_, werr := w.WriteString(content)
		if cerr := w.Close(); werr != nil || cerr != nil {
			_ = os.Remove(f)
			continue
		}
		out = append(out, f)
	}
	return out
}
```

Add `"regexp"` to the imports if it is missing.

(c) `internal/pipeline/staging.go:16`: change `a pyrightconfig.json naming src/` to `a scip-pyrightconfig.json naming src/`.

Note: `[tool]\npyright.include` (a dotted key under a bare `[tool]` table) is deliberately not matched. The test table records that. It is rare, and matching it needs a TOML parser.

- [ ] **Step 4: Run, expect PASS**

Run: `go test ./internal/pipeline/ -run 'Python|Pyproject|Staged|Staging|Recover' 2>&1 | tail -3`.

Expected: `ok`.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`.

Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/compilerindex.go internal/pipeline/compilerindex_cpprust_test.go internal/pipeline/staging.go internal/pipeline/staging_test.go
git commit -m "resolve: a Python project's own pyright settings are used instead of being shadowed by a staged config"
```

---

## Task 9: Pin `typescript` exactly under scip-typescript

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/provision.go:100-200` (`Pin`, `NPMPeer`), `:201-235` (the scip-typescript pin), `:313-335` (the svelte2tsx pin with its typescript peer), `:915-985` (`npmInstall`) and `:1100-1125` (`NPMModuleDir`);
  - `internal/indexer/library_test.go:16-40` (the HOME pattern).
- Do not touch: the svelte2tsx pin, `packVerified`, Docker entries
- Done when: `go test -race ./internal/indexer/...` passes

**Files:**
- Create: `internal/indexer/pins_exact_test.go`
- Modify: `internal/indexer/provision.go`

`@sourcegraph/scip-typescript@0.3.14` depends on `typescript ^5.6.2`, so the analysis ran with whatever 5.x npm resolved on install day. Supplying a verified `typescript@5.9.3` tarball beside it is not enough: `npm install --global` nests the package's own dependency range in `<pkg>/node_modules/typescript`, and Node resolves that copy first. After a successful install, this task removes the nested copy so the pinned top-level one loads.

- [ ] **Step 1: Write the failing tests**

`internal/indexer/pins_exact_test.go`:

```go
package indexer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var exactVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// Every pin and every peer names one release: no range, no tag, no "latest".
// A range is a decision to run whatever was published last.
func TestPinsNameExactVersions(t *testing.T) {
	for _, p := range pins {
		if !exactVersion.MatchString(p.Version) {
			t.Errorf("%s: version %q is not an exact release", p.Indexer, p.Version)
		}
		for _, peer := range p.Peers {
			if !exactVersion.MatchString(peer.Version) {
				t.Errorf("%s: peer %s version %q is not an exact release", p.Indexer, peer.Package, peer.Version)
			}
			if len(peer.TarballSHA256) != 64 {
				t.Errorf("%s: peer %s has no recorded tarball digest", p.Indexer, peer.Package)
			}
		}
		for _, arg := range p.DockerEntry {
			if i := strings.LastIndex(arg, "@"); i > 0 && !exactVersion.MatchString(arg[i+1:]) {
				t.Errorf("%s: docker entry %q does not name an exact release", p.Indexer, arg)
			}
		}
	}
}

func scipTypeScriptPin(t *testing.T) Pin {
	t.Helper()
	for _, p := range pins {
		if p.Indexer == SCIPTypeScript {
			return p
		}
	}
	t.Fatal("no scip-typescript pin")
	return Pin{}
}

// scip-typescript's analysis depends on the TypeScript compiler it loads.
func TestSCIPTypeScriptPinsTheTypeScriptCompiler(t *testing.T) {
	want := NPMPeer{Package: "typescript", Version: "5.9.3",
		TarballSHA256: "10e108c9cf7d5f2879053dff18515fb405abf2ccef63eaaf017d9c571687a1d3"}
	for _, peer := range scipTypeScriptPin(t).Peers {
		if peer == want {
			return
		}
	}
	t.Fatalf("scip-typescript peers = %+v, want %+v among them", scipTypeScriptPin(t).Peers, want)
}

// After a global install, a peer's copy nested under the package (npm's
// answer to the package's own semver range) is removed, so Node resolves the
// pinned top-level copy.
func TestDropNestedPeersLeavesOnlyThePinnedCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := scipTypeScriptPin(t)
	nested := filepath.Join(NPMModuleDir(pin.NPMPackage), "node_modules", "typescript")
	top := NPMModuleDir("typescript")
	for _, d := range []string{nested, top} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "package.json"), []byte(`{"name":"typescript"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := dropNestedPeers(pin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Errorf("the nested typescript survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(top, "package.json")); err != nil {
		t.Errorf("the pinned top-level typescript was removed: %v", err)
	}
	// Nothing nested is fine too.
	if err := dropNestedPeers(pin); err != nil {
		t.Errorf("second call: %v", err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/indexer/ -run 'TestPinsNameExactVersions|TestSCIPTypeScriptPinsTheTypeScriptCompiler|TestDropNestedPeers'`.

Expected: a build failure, `undefined: dropNestedPeers`.

- [ ] **Step 3: Implement**

In `internal/indexer/provision.go`, in the scip-typescript pin (after `TarballSHA256: "92a886…"`), add:

```go
		// scip-typescript declares typescript ^5.6.2 as a dependency, so the
		// compiler it analyses with was whatever npm resolved that day.
		// typescript 5.9.3 (published 2025-09-30, the tarball svelte2tsx
		// already pins) is installed beside it, and npmInstall removes the
		// copy npm nests under the package so Node loads this one.
		Peers: []NPMPeer{
			{Package: "typescript", Version: "5.9.3", TarballSHA256: "10e108c9cf7d5f2879053dff18515fb405abf2ccef63eaaf017d9c571687a1d3"},
		},
```

After `NPMModuleDir`, add:

```go
// dropNestedPeers removes each pinned peer's copy that npm nested under the
// package itself (<module>/node_modules/<peer>). npm installs a package's own
// dependency range there even when the pinned peer is installed beside it,
// and Node resolves the nested copy first, so without this the pin would not
// be the version that runs.
func dropNestedPeers(pin Pin) error {
	mod := NPMModuleDir(pin.NPMPackage)
	if mod == "" {
		return nil
	}
	for _, peer := range pin.Peers {
		nested := filepath.Join(mod, "node_modules", filepath.FromSlash(peer.Package))
		if err := os.RemoveAll(nested); err != nil {
			return fmt.Errorf("remove the unpinned %s under %s: %w", peer.Package, pin.NPMPackage, err)
		}
	}
	return nil
}
```

In `npmInstall`, replace the final `return p.locateInstalled(pin)` with:

```go
	if err := dropNestedPeers(pin); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	return p.locateInstalled(pin)
```

`fmt`, `os` and `path/filepath` are already imported in provision.go.

Not in scope, and to record for W6: the Docker entry `npx -y @sourcegraph/scip-typescript@0.3.14` still lets npm choose `typescript` inside the container.

- [ ] **Step 4: Run, expect PASS**

Run: `go test ./internal/indexer/ 2>&1 | tail -3`.

Expected: `ok`. `TestProvisionPromptDescribesOnlyPinnedFacts` uses its own `npmPin`, which has no peers, so its expected `Ref` is unchanged.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/indexer/... ./internal/pipeline/ -run 'TypeScript|Provision|Pin'`.

Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/indexer/provision.go internal/indexer/pins_exact_test.go
git commit -m "indexers: scip-typescript runs with the pinned typescript 5.9.3, not whatever npm resolved"
```

---

## Task 10: scip-java writes SemanticDB to GraphLume's directory, not the user's `target/`

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/java.go:15-36` (`javaArgs`);
  - `internal/indexer/run.go:100-125` (`Executor.Run`), `:398-430` (native SCIPJava) and `:451-527` (`dockerJavaCommand`);
  - `internal/indexer/java_args_test.go`.
- Do not touch: `javaBuildArgs` (the goals stay `clean verify`), Gradle handling
- Done when: `go test -race ./internal/indexer/...` passes

**Files:**
- Modify: `internal/indexer/java.go`, `internal/indexer/run.go`, `internal/indexer/java_args_test.go`

scip-java v0.14.1's `index` command takes `--targetroot <path>` (IndexCommand.kt), resolved against the working directory. Without it, SemanticDB files land in `target/scip-targetroot` or `build/scip-targetroot` inside the user's tree.

- [ ] **Step 1: Write the failing test**

In `internal/indexer/java_args_test.go`:
- Change both calls `javaArgs(Project{…}, "out.scip")` to `javaArgs(Project{…}, "out.scip", "/tmp/tr")`.
- Append:

```go
// SemanticDB goes beside the index, in GraphLume's own directory: never into
// target/ or build/ of the repository being indexed.
func TestJavaArgsSendSemanticDBToTheTargetRoot(t *testing.T) {
	for _, marker := range []string{"pom.xml", "build.gradle.kts"} {
		args := javaArgs(Project{Language: LangJava, Markers: []string{marker}}, "out.scip", "/tmp/tr")
		i := slices.Index(args, "--targetroot")
		sep := slices.Index(args, "--")
		if i < 0 || i+1 >= len(args) || args[i+1] != "/tmp/tr" {
			t.Fatalf("%s: no --targetroot /tmp/tr in %v", marker, args)
		}
		if sep >= 0 && i > sep {
			t.Fatalf("%s: --targetroot was passed to the build tool, not scip-java: %v", marker, args)
		}
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/indexer/ -run TestJava`.

Expected: a build failure, `too many arguments in call to javaArgs`.

- [ ] **Step 3: Implement**

`internal/indexer/java.go`: change `javaArgs` to:

```go
func javaArgs(p Project, indexPath, targetroot string) []string {
	// --targetroot keeps SemanticDB out of the repository's target/ and
	// build/ (scip-java's default is <build dir>/scip-targetroot).
	args := []string{"index", "--output", indexPath, "--targetroot", targetroot}
```

The rest of the function is unchanged.

`internal/indexer/run.go`:
- Native (line 426): `Args: javaArgs(p, indexPath, filepath.Join(outDir, slugFor(p)+"-targetroot")),`.
- Docker (line 525): `args = append(args, javaArgs(p, outMount+"/"+filepath.Base(indexPath), outMount+"/"+slugFor(p)+"-targetroot")...)`.

- [ ] **Step 4: Run, expect PASS**

Run: `go test ./internal/indexer/ -run 'TestJava|Docker' 2>&1 | tail -3`.

Expected: `ok`.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/indexer/...`.

Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/indexer/java.go internal/indexer/run.go internal/indexer/java_args_test.go
git commit -m "indexers: scip-java writes its SemanticDB files beside the index, not into the repository"
```

---

## Task 11: Maven's `clean` runs on a disposable copy, never on the user's `target/`

Depends on: Task 10

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/run.go:100-125` (`Executor.Run`);
  - `internal/indexer/java.go:64-90` (why `clean verify` stays);
  - `internal/indexer/helper_test.go:24-110` (`fakeRunner`);
  - `internal/indexer/dockerhome_test.go:20-40`.
- Do not touch: `javaBuildArgs`, Gradle (it runs `classes`, no clean)
- Done when: `go test -race ./internal/indexer/...` passes

**Files:**
- Create: `internal/indexer/javacopy.go`, `internal/indexer/javacopy_test.go`
- Modify: `internal/indexer/run.go`

`clean` is load-bearing; see Correction 4. This task keeps it and points it at a copy of the repository made under the run's output directory. W6 later replaces the copy with an overlay or reflink.

- [ ] **Step 1: Write the failing tests**

`internal/indexer/javacopy_test.go`:

```go
package indexer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCopyJavaTreeKeepsSourcesAndLeavesBuildOutput(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{
		"pom.xml":                         "<project/>",
		"src/main/java/A.java":            "class A {}",
		"target/classes/A.class":          "x",
		"lib/pom.xml":                     "<project/>",
		"lib/target/lib.jar":              "x",
		"gradle-mod/build.gradle":         "",
		"gradle-mod/build/out.txt":        "x",
		"gradle-mod/.gradle/cache":        "x",
		"docs/build/index.html":           "kept: no gradle file beside it",
		".git/HEAD":                       "ref",
		".graphlume/index.db":             "db",
		"web/node_modules/x/index.js":     "x",
	})
	if err := os.Symlink("src", filepath.Join(src, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := copyJavaTree(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"pom.xml", "src/main/java/A.java", "lib/pom.xml", "gradle-mod/build.gradle", "docs/build/index.html"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(keep))); err != nil {
			t.Errorf("%s was not copied: %v", keep, err)
		}
	}
	for _, skip := range []string{"target", "lib/target", "gradle-mod/build", "gradle-mod/.gradle", ".git", ".graphlume", "web/node_modules"} {
		if _, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(skip))); !os.IsNotExist(err) {
			t.Errorf("%s was copied: %v", skip, err)
		}
	}
	if l, err := os.Readlink(filepath.Join(dst, "link")); err != nil || l != "src" {
		t.Errorf("symlink = %q, %v; want it copied as a link to src", l, err)
	}
}

// A copy into a directory inside the source must not copy itself.
func TestCopyJavaTreeSkipsItsOwnDestination(t *testing.T) {
	src := t.TempDir()
	writeTree(t, src, map[string]string{"pom.xml": "<project/>"})
	dst := filepath.Join(src, "out", "copy")
	if err := copyJavaTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "out")); !os.IsNotExist(err) {
		t.Fatalf("the copy contains itself: %v", err)
	}
}

// The Maven build runs in the copy, and the user's target/ is untouched.
func TestMavenRunsInADisposableCopy(t *testing.T) {
	repo := t.TempDir()
	writeTree(t, repo, map[string]string{
		"pom.xml":                "<project/>",
		"src/main/java/A.java":   "class A {}",
		"target/classes/A.class": "the user's build",
	})
	out := t.TempDir()
	r := newFakeRunner("scip-java")
	r.handle("scip-java", func(c Command) (Result, error) {
		// What `mvn clean` would do, in whatever directory it was given.
		_ = os.RemoveAll(filepath.Join(c.Dir, "target"))
		return Result{ExitCode: 0}, nil
	})
	e := &Executor{Runner: r}
	inst := Installed{Indexer: SCIPJava, Path: "/opt/scip-java"}
	p := Project{Language: LangJava, Markers: []string{"pom.xml"}}
	_, _ = e.Run(context.Background(), inst, p, repo, out) // no .scip is produced by the fake; only the command matters

	r.mu.Lock()
	cmds := append([]Command(nil), r.recorded...)
	r.mu.Unlock()
	if len(cmds) == 0 {
		t.Fatal("scip-java was not run")
	}
	if !strings.HasPrefix(cmds[0].Dir, out) {
		t.Fatalf("Maven ran in %s; want a copy under %s", cmds[0].Dir, out)
	}
	if b, err := os.ReadFile(filepath.Join(repo, "target", "classes", "A.class")); err != nil || string(b) != "the user's build" {
		t.Fatalf("the user's target/ was touched: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(out, slugFor(p)+"-src")); !os.IsNotExist(err) {
		t.Errorf("the copy was left behind: %v", err)
	}
}
```

If `fakeRunner.Run` does not append to `recorded` when a handler is set, read helper_test.go:56-80 and use whatever it records. It does record at planning time (`recorded []Command`, "every command that was run, in order").

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/indexer/ -run 'CopyJavaTree|MavenRunsInADisposableCopy'`.

Expected: a build failure, `undefined: copyJavaTree`.

- [ ] **Step 3: Implement the copy**

`internal/indexer/javacopy.go`:

```go
package indexer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// copyJavaTree copies the repository at src to dst for a Maven build.
//
// scip-java drives Maven with `clean verify`, and clean is not optional: an
// incremental compile skips up-to-date classes, and a class that is not
// compiled produces no SemanticDB, so the index would be empty. Run in place,
// clean deletes the user's target/ — their IDE's build, their packaged jars.
// The copy takes the hit instead.
//
// Left out: .git and .graphlume (at any depth for .git, only at the root for
// .graphlume); target/ beside a pom.xml; build/ and .gradle/ beside a Gradle
// build file; node_modules. Symlinks are copied as links, never followed.
// Sockets, devices and pipes are skipped.
func copyJavaTree(src, dst string) error {
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dst {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if rel != "." && skipJavaCopyDir(p, rel, d.Name()) {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyRegularFile(p, target, info.Mode().Perm())
		}
		return nil
	})
}

func skipJavaCopyDir(p, rel, name string) bool {
	parent := filepath.Dir(p)
	switch name {
	case ".git", "node_modules":
		return true
	case ".graphlume":
		return filepath.Dir(rel) == "."
	case "target":
		return javaCopyIsFile(filepath.Join(parent, "pom.xml"))
	case "build", ".gradle":
		return javaCopyIsFile(filepath.Join(parent, "build.gradle")) ||
			javaCopyIsFile(filepath.Join(parent, "build.gradle.kts"))
	}
	return false
}

func javaCopyIsFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

func copyRegularFile(from, to string, perm fs.FileMode) (err error) {
	in, err := os.Open(from) //nolint:gosec // a file of the repository being indexed, walked above
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm|0o600) //nolint:gosec // inside the run's own output directory
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return fmt.Errorf("copy %s: %w", from, err)
	}
	return nil
}

// errNoJavaCopy is returned when the copy cannot be made; the run fails
// rather than falling back to cleaning the user's tree.
var errNoJavaCopy = errors.New("could not copy the repository for the Maven build, so it was not run on the original")
```

- [ ] **Step 4: Use it in `Executor.Run`**

In `internal/indexer/run.go`, in `Run`, directly after `indexPath := filepath.Join(outDir, slugFor(p)+".scip")`, add:

```go
	// Maven runs `clean`, which must never touch the user's target/: build
	// in a disposable copy. Paths in the index are relative to the project,
	// so the copy indexes the same names (javacopy.go).
	if inst.Indexer == SCIPJava && javaBuildTool(p) == "maven" {
		copyRoot := filepath.Join(outDir, slugFor(p)+"-src")
		if err := copyJavaTree(repoRoot, copyRoot); err != nil {
			_ = os.RemoveAll(copyRoot)
			return Execution{}, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("%w: %v", errNoJavaCopy, err))
		}
		defer func() { _ = os.RemoveAll(copyRoot) }()
		repoRoot = copyRoot
		projectDir = repoRoot
		if rel != "" {
			projectDir = filepath.Join(repoRoot, filepath.FromSlash(rel))
		}
	}
```

`os` and `fmt` are already imported in run.go. If they are not, add them.

- [ ] **Step 5: Run, expect PASS**

Run: `go test ./internal/indexer/ -run 'CopyJavaTree|MavenRunsInADisposableCopy|TestJava|Docker' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`.

Expected: all `--- PASS`, then `ok`.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/indexer/... ./internal/pipeline/ -run 'Java|Compiler'`.

Expected: `ok`.

If Maven and a JDK are installed, also run a manual end-to-end check:

```bash
GRAPHLUME_ALLOW_REPO_BUILD=1 go test ./internal/pipeline/ -run Java -v
```

Expected: no new failures. On a project whose `target/` existed beforehand, `target/` is unchanged after `graphlume resolve`. Skip this check if no JDK is present, and say so in the commit summary.

- [ ] **Step 7: Commit**

```bash
git add internal/indexer/javacopy.go internal/indexer/javacopy_test.go internal/indexer/run.go
git commit -m "indexers: the Maven build for scip-java runs in a copy, so its clean never deletes your target directory"
```

---

## Task 12: SECURITY.md, unsourced claims, and a docs lint

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/SECURITY.md:18-52`;
  - `.github/workflows/release.yml:280-315` (cosign signs `SHA256SUMS` into `SHA256SUMS.sigstore.json`; attest-build-provenance);
  - `scripts/gen-llms-full.sh`;
  - `internal/cli/docs_sync_test.go:1-40`.
- Do not touch: Go code other than the new test
- Done when: `go test ./internal/cli/ -run TestDocsMakeNoUnsourcedLatencyClaims` passes and `grep -rniE 'sub-?millisecond|sub-ms' README.md llms.txt llms-full.txt .github/SECURITY.md docs --include='*.md' --include='*.txt' | grep -vE 'docs/(rfc-review|superpowers|plans|verification|design)/'` prints nothing

**Files:**
- Create: `internal/cli/docs_claims_test.go`
- Modify: `.github/SECURITY.md`, `docs/concepts/architecture.md:134`, `docs/DESIGN_AND_ARCHITECTURE.md:186`, `docs/getting-started/quickstart.md:587`, `docs/WHY_NOT_VECTOR_RAG.md:138`, `docs/concepts/why-not-vector-rag.md:87,138,185-188`, `llms-full.txt`

- [ ] **Step 1: Write the failing lint**

`internal/cli/docs_claims_test.go`:

```go
package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocsMakeNoUnsourcedLatencyClaims: no published page promises
// "sub-millisecond" anything. No benchmark in this repository measures it,
// and a latency claim nobody can reproduce is the first thing a reader
// checks and the last thing they believe after it fails. Review and planning
// notes are exempt; they quote claims to discuss them.
func TestDocsMakeNoUnsourcedLatencyClaims(t *testing.T) {
	root := filepath.Join("..", "..")
	banned := regexp.MustCompile(`(?i)sub-?millisecond|\bsub-ms\b`)
	exempt := map[string]bool{"rfc-review": true, "superpowers": true, "plans": true, "verification": true, "design": true}

	files := []string{"README.md", "llms.txt", "llms-full.txt", filepath.Join(".github", "SECURITY.md")}
	docs := filepath.Join(root, "docs")
	err := filepath.WalkDir(docs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && filepath.Dir(p) == docs && exempt[d.Name()] {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(root, p)
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(root, f)) //nolint:gosec // a document of this repository
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if banned.MatchString(line) {
				t.Errorf("%s:%d makes an unmeasured latency claim: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestDocsMakeNoUnsourcedLatencyClaims 2>&1 | grep -c 'unmeasured latency claim'`.

Expected: `8`, coming from:
- llms-full.txt:8406 and 12032;
- DESIGN_AND_ARCHITECTURE.md:186;
- WHY_NOT_VECTOR_RAG.md:138;
- quickstart.md:587;
- concepts/architecture.md:134;
- concepts/why-not-vector-rag.md:138 and 187.

- [ ] **Step 3: Fix the claims**

- `docs/concepts/architecture.md:134` and `docs/DESIGN_AND_ARCHITECTURE.md:186`: replace the line `- Provides sub-millisecond multi-hop BFS and hub pruning across 1,000,000+ edges.` with `- Walks callers and callees several hops deep over an in-memory CSR graph, pruning hub nodes.`
- `docs/getting-started/quickstart.md:587`: replace `provides sub-millisecond query latency via in-memory CSR graphs` with `answers graph queries from an in-memory CSR graph`.
- `docs/WHY_NOT_VECTOR_RAG.md:138` and `docs/concepts/why-not-vector-rag.md:138`: replace `|        ▼ (Sub-millisecond traversals)                                   |` with `|        ▼ (in-memory graph walks)                                        |`. Both lines are 75 characters, so the box stays aligned. Check with `awk 'NR==138{print length($0)}'`: the number must not change.
- `docs/concepts/why-not-vector-rag.md:87-88`: replace those two numbered lines (the `$1.50–$5.00` "Financial and Latency Tax" and "Cognitive Degradation" items) with lines 87-88 of `docs/WHY_NOT_VECTOR_RAG.md`, which carry no unsourced figures. Print the replacement with `sed -n 87,88p docs/WHY_NOT_VECTOR_RAG.md` and copy it verbatim.
- `docs/concepts/why-not-vector-rag.md:185-188`: replace the four rows from `| **Underlying Math** |` to `| **Token Consumption** |` with the same rows of `docs/WHY_NOT_VECTOR_RAG.md`. Print them with `sed -n 183,186p docs/WHY_NOT_VECTOR_RAG.md` and confirm the first printed row starts `| **Underlying Math** |`.

- [ ] **Step 4: Fix SECURITY.md**

Replace lines 20-30 (from `GraphLume reads your repository` through `Your source never leaves your machine.`) with:

```markdown
GraphLume reads your repository and writes a SQLite index under `.graphlume/`.
Indexing, resolving and serving over stdio make no network request of their
own, and `graphlume scip import` reads only a local `.scip` file.

These reach the network, each only when you run or configure it:

- `graphlume indexers install`, `init --indexers`, and a `resolve` that
  provisions an indexer you approved: `npm`, `go install`, `dotnet tool`,
  `docker pull` or a release download, pinned by version and verified by digest
  before it runs.
- The compiler indexers themselves run your build (Maven, Gradle, `dotnet`),
  which resolves your dependencies the way your build always does.
- `graphlume index pull` and `graphlume scip pull`: GitHub, through your own
  `gh` login.
- `graphlume semantic enable`: downloads the embedding model, verified by digest.
- The OpenTelemetry exporter, when you configure an OTLP endpoint.
- `graphlume serve --http` listens on loopback by default; with `--allow-remote`
  or `--allowed-host` it accepts connections from beyond this machine.

Your source is not uploaded anywhere by GraphLume.
```

Replace the verify block at lines 44-48 with:

````markdown
```bash
sha256sum -c SHA256SUMS
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity https://github.com/satyendrakumarsingh/graphlume/.github/workflows/release.yml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS
gh attestation verify graphlume_<version>_<os>_<arch>.tar.gz \
  --repo satyendrakumarsingh/graphlume \
  --signer-workflow satyendrakumarsingh/graphlume/.github/workflows/release.yml \
  --source-ref refs/tags/v<version> \
  --deny-self-hosted-runners
```
````

The publish script rewrites the owner for the public mirror, so the owner here stays as the rest of the file writes it.

- [ ] **Step 5: Regenerate and run, expect PASS**

Run: `scripts/gen-llms-full.sh && go test ./internal/cli/ -run 'TestDocsMakeNoUnsourcedLatencyClaims|TestTheCLIReferenceCopyMatches'`.

Expected: `ok`.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/ -run 'Docs|Reference|Documented'`.

Expected: `ok`.

- [ ] **Step 7: Commit**

```bash
git add .github/SECURITY.md docs/concepts/architecture.md docs/DESIGN_AND_ARCHITECTURE.md docs/getting-started/quickstart.md docs/WHY_NOT_VECTOR_RAG.md docs/concepts/why-not-vector-rag.md llms-full.txt internal/cli/docs_claims_test.go
git commit -m "docs: SECURITY.md lists every network path and a working verify command, and no page claims unmeasured latency"
```

---

## Task 13: Stale comments (M21)

**Agent brief**
- Model: sonnet
- Read first: each line range named below
- Do not touch: any code, only comments
- Done when: `go build ./... && go vet ./...` is clean and `git diff --stat` shows only the six files

**Files:**
- Modify: `internal/registry/analyze.go:50-53`, `internal/graph/graph.go:427-428`, `internal/store/sqlite.go:29`, `pkg/model/model.go:224-226`, `internal/resolve/infer/language.go:422-425`, `internal/resolve/infer/resolver.go:49-50`

This task has no test, because it changes comments only. Each replacement is exact.

- [ ] **Step 1: `internal/registry/analyze.go:50-53`**

Replace:

```go
	// Statistics live in sqlite_stat1, and the planner caches its reading of
	// them per connection. Without this, connections opened before ANALYZE keep
	// using the old (or absent) statistics for their lifetime — which on a
	// pooled connection means most queries never see the improvement.
```

with:

```go
	// Statistics live in sqlite_stat1, and a connection reads them when it
	// loads the schema. ANALYZE reloads them on THIS connection only; other
	// pooled connections keep the reading they loaded until their schema is
	// reloaded (`ANALYZE sqlite_schema` on a connection forces that). PRAGMA
	// optimize below lets SQLite run any further analysis it judges useful;
	// it does not refresh the other connections.
```

- [ ] **Step 2: `internal/graph/graph.go:427-428`**

Replace:

```go
// INDEXED BY is not paranoia, it is a measured fix. GraphLume never runs ANALYZE,
// so SQLite has no sqlite_stat1 and has to guess selectivity. Given the choice
```

with:

```go
// INDEXED BY is not paranoia, it is a measured fix. Statistics are not
// guaranteed: CommitRun runs ANALYZE (registry.go), but an index mid-build, one
// from an older build, or a pooled connection that loaded its schema before the
// statistics existed plans without sqlite_stat1, and SQLite then has to guess
// selectivity. Given the choice
```

- [ ] **Step 3: `internal/store/sqlite.go:29`**

Replace `	// Defaults to 5s. The watcher and MCP server can contend, and a hung` with `	// Defaults to 10s (busyMillis). The watcher and MCP server can contend, and a hung`.

- [ ] **Step 4: `pkg/model/model.go:224-226`**

Replace:

```go
	// FQN is the fully-qualified name, unique within a repository. For SCIP
	// symbols this is the SCIP symbol string, which makes exact and heuristic
	// facts about the same entity converge on one node.
```

with:

```go
	// FQN is the qualified name the parser derives, DefaultFQN(path, name):
	// "<path>:<name>". It is NOT unique on its own — two definitions of one
	// name in one file share it — so a symbol is identified by (index run,
	// fqn, file, start line). SCIP symbol strings are not stored here:
	// internal/resolve/scipimport maps each one onto an existing symbol in
	// memory and inserts no symbols, which is how exact and heuristic facts
	// about one entity land on one node.
```

- [ ] **Step 5: `internal/resolve/infer/language.go:422-425`**

Replace:

```go
	// Bounded above by the package-level MaxCandidates, which is a CROSS-PACKAGE
	// CONTRACT: internal/pipeline sizes its candidate cache at MaxCandidates+1
	// rows per name, so a spec asking for more would be served a truncated set
	// and would silently resolve on partial evidence. TestSpecsRespectCandidateCap
```

with:

```go
	// Bounded above by the package-level MaxCandidates. internal/pipeline loads
	// up to registry.DefaultPerNameLimit (1,000) candidates per name
	// (pipeline/resolve.go), far more than this cap, because receiver
	// narrowing and inherited dispatch need the ones past it; the cap bounds
	// how many the resolver will choose between. TestSpecsRespectCandidateCap
```

- [ ] **Step 6: `internal/resolve/infer/resolver.go:49-50`**

Replace:

```go
// This is the CEILING, and it is a cross-package contract: internal/pipeline
// sizes its candidate cache at MaxCandidates+1 rows per name. A language may
```

with:

```go
// This is the CEILING on how many candidates the resolver chooses between.
// internal/pipeline loads up to registry.DefaultPerNameLimit (1,000) per name,
// so the rows are there; the cap is a precision decision. A language may
```

Then read the rest of that comment (through `const MaxCandidates = 8`). If it still says "because the rows would not be there", replace that clause with "because past it a choice is a guess".

- [ ] **Step 7: Build and vet**

Run: `go build ./... && go vet ./... && git diff --stat`.

Expected: no output from build or vet. The diff stat lists exactly the six files.

- [ ] **Step 8: Commit**

```bash
git add internal/registry/analyze.go internal/graph/graph.go internal/store/sqlite.go pkg/model/model.go internal/resolve/infer/language.go internal/resolve/infer/resolver.go
git commit -m "comments: statistics loading, busy timeout, FQN identity and candidate limits say what the code does"
```

---

## After all tasks

Run, in order:

```bash
go build ./... && go test -race ./...
golangci-lint run
scripts/ci-local.sh --quick
```

Expected: all pass. Do not push. Report the commit list with `git log --oneline -13`.
