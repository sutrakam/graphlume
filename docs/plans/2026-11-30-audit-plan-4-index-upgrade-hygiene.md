# Audit plan 4: index upgrade path, test hygiene, signatures and headings — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A user upgrading from the released v1.1.0 (index schema v5) is told, everywhere, to run `graphlume migrate` (under a second) instead of seeing 502s, "Files: 0" and "run 'graphlume index'" (14 minutes on pulse). `go test ./...` no longer writes to the developer's real `~/.graphlume/registry.json`. Definitions carry a signature that `symbol --json` and the MCP `symbol` tool show. Markdown headings stop inflating definition counts. The phasetrace test stops flaking, and a Go toolchain running under Rosetta is flagged.

**Architecture:** The store's schema errors gain three small methods (`ErrorCode`, `Fix`, `Versions`). The hub reads them through a local interface, so it does not import the store, and turns them into a `409` with a fixed JSON contract that plan 3 (portal) consumes. `status` stops counting on an index it cannot read. The hub and `serve` only advise; they never migrate (see "Decision: advise, do not auto-migrate"). A new test-support package `internal/testhome` isolates HOME for whole test binaries. A guard in `internal/multirepo` panics inside test binaries when the registry is written under the real home, and an architecture test requires `testhome.Run` wherever tests run the CLI in-process. The parser fills `Symbol.Signature` from the declaration text, so the existing writer and column carry it. Markdown headings get their own kind, `heading`. Migration `0007` relabels existing rows, and `Counts` reports headings separately.

**Tech Stack:** Go 1.26 (no new module dependency), SQLite migrations (`internal/store/migrations`), bash, Python 3 standard library (the bench scripts only).

**Sources:** `.tmp/graphlume-audit/AUDIT_REPORT.md` §5 (C-5, C-7, W-8, W-10, W-14, W-16), `.tmp/graphlume-audit/TEST_GAPS.md` (TG-1, TG-2, TG-3, and the "v5 index opened by a v6 build" and "signature dead column" rows).

---

## Conventions for every task

- The Go on this machine is `darwin/amd64` running under Rosetta (W-16). Run every `go` command with `GOARCH=arm64` so binaries and tests are native. CGO is not used (CONTRIBUTING: "no CGO"), so cross-building from the amd64 toolchain is safe. Do not pass `-race` under `GOARCH=arm64` from an amd64 host.
- Commit as `Satyendra Singh <hi@satyendra.dev>`. Use the repository's `area: sentence` subject style. Add no AI attribution and no `Co-Authored-By` line. Do not push.
- Line numbers below are at `dev` @ `eafff13`. Find the anchor text when they have drifted.

## Decision: advise, do not auto-migrate (C-5)

The hub and `serve` will **not** migrate an outdated index on their own. They answer with the fix. Reasons:

1. `internal/cli/opendb.go:83-90` already sets the rule: "'graphlume migrate' stays the one place an upgrade happens". Long-running processes open the index read-only by design (`openReadOnly`), so a query never mutates the user's index.
2. Migration is one-way. After it, any other graphlume still on v1.1.0 refuses the index with `ErrSchemaNewer`. That could be a CI job, a pinned plugin or a second install. Doing this silently from a browser tab strands those binaries without the user deciding it.
3. Other processes (watch, git hooks, an MCP `serve`) may hold the index. `migrate` takes the index lock in the foreground, where a failure is visible.
4. The cost of asking is one command that takes under a second (audit evidence). So the gain from auto-migrating is small and the risk is not.

## Contract consumed by plan 3 (portal) — fixed, do not change

Plan 3 is finished and reads exactly this shape, so Task 3 implements it unchanged and owns the hub-side Go tests for it. Any project API call through the hub (`/p/{id}/api/v1/...` and the legacy `/api/v1/...` home-project routes) that cannot be served for one of these reasons answers:

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{"error":"<message>","code":"schema_outdated","fix":"graphlume migrate","project":"<id>","schema":{"have":5,"want":6}}
```

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{"error":"<message>","code":"no_index","fix":"graphlume index","project":"<id>"}
```

- `schema_outdated`: the project's index is older than this build. `schema.have` is the index's version and `schema.want` is this build's (integers). After Task 13 a HEAD build answers `"want":7`; plan 3 reads the numbers and does not hard-code 6.
- `no_index`: the project is attached but has no index (deleted, or never built). It has the same keys with `code` and `fix` changed. It has no `schema` member, because there is no schema to report. This answer replaces today's `409 {"error":"<id> is not indexed; …","project","status"}` for that case.
- `schema_newer` (the index is newer than this build) uses the same shape with `"code":"schema_newer"` and a sentence in `fix`, because no command of this build repairs it. Plan 3 did not name this code; the portal shows it through its generic error path. Confirm with plan 3's owner before relying on more.
- The hub sends no other keys in these bodies: no `path`, `status`, `found` or `wanted`.
- The code stays at the top level. The browser also accepts it nested under `error` (`{"error":{"code":…}}`), because that is how `/api/v1/tools/*` reports tool errors today. This plan does not change the tools' error shape.
- The SPA shows one banner per project and stops calling that project's tools until Refresh (plan 3). A retry after `graphlume migrate` succeeds without restarting the hub, because a failed runtime build is not cached (pinned by a Task 3 test).
- Every other hub error keeps its current shape.

## File structure

| File | Change |
|---|---|
| `internal/store/migrate.go` | error text names `graphlume migrate`; `ErrorCode`/`Fix`/`Versions` on `ErrSchemaOutdated` and `ErrSchemaNewer` |
| `internal/store/migrate_test.go` | test of the text and methods |
| `internal/cli/commands.go` | status: `CountsUnavailable`, hint names migrate, `Headings`, counts exclude headings |
| `internal/cli/schema_upgrade_test.go` | status on an outdated index; read-only error names migrate |
| `internal/uihub/server.go`, `server_test.go` | 409 `schema_outdated` / `no_index` / `schema_newer` in plan 3's shape |
| `internal/cli/ui_hub_test.go` | the hub's real builder surfaces the store error |
| `docs/portal-architecture.md` | the contract above |
| `internal/multirepo/registry.go`, `home_guard_test.go` | real-home guard under `testing.Testing()` |
| `internal/testhome/testhome.go`, `testhome_test.go` (new) | `Run(m)` for TestMain |
| `internal/pipeline/main_test.go`, `tests/scale/main_test.go` (new) | `TestMain` with `testhome.Run` |
| `tests/architecture/home_isolation_test.go` (new) | rule: CLI-running test packages isolate HOME |
| `internal/cli/doctor_claude.go`, `statusline_test.go` | TG-3: stale user-scope MCP entries |
| `internal/phasetrace/phasetrace.go`, `phasetrace_test.go` | rounding-safe nesting, injectable clock |
| `scripts/ci-local.sh`, `.github/CONTRIBUTING.md` | Rosetta warning and note |
| `internal/parse/signature.go`, `signature_test.go` (new), `generic.go` | fill `Signature` |
| `internal/registry/query.go`, `internal/mcp/tools.go`, tests | expose signature |
| `pkg/model/model.go`, `internal/parse/lang_markdown.go`, `generic.go`, `fixtures/langs/markdown/expected.tsv` | `heading` kind |
| `internal/store/migrations/0007_markdown_headings.sql`, `internal/store/markdown_headings_schema_test.go` (new) | relabel existing rows |
| `internal/registry/registry.go`, `docs.go`, `internal/mcp/handoff.go`, `internal/mcp/tools.go` | counts and readers use `heading` |
| `scripts/bench/profile-phases.sh`, `scripts/bench/rss_by_phase.py` (new) | W-10: RSS timeline per phase |

---

### Task 1: The schema errors name `graphlume migrate` and carry a code (C-5)

**Files:** Modify `internal/store/migrate.go:253-285`. Test in `internal/store/migrate_test.go`.

- [ ] **Step 1: Write the failing test** at the end of `internal/store/migrate_test.go`. Add `"strings"` to its imports.

```go
// TestSchemaErrorsNameTheirFix pins what an upgrading user is told. A v1.1.0
// index opened by a newer build used to say "run 'graphlume index'", a full
// rebuild (14 minutes on a 32k-file repository), when 'graphlume migrate'
// upgrades it in place in under a second. The hub turns the methods into its
// 409 answer (internal/uihub), so they are part of a contract.
func TestSchemaErrorsNameTheirFix(t *testing.T) {
	old := &ErrSchemaOutdated{Found: 5, Wanted: 7}
	for _, want := range []string{"v5", "v7", "graphlume migrate"} {
		if !strings.Contains(old.Error(), want) {
			t.Errorf("outdated: %q lacks %q", old.Error(), want)
		}
	}
	if old.ErrorCode() != "schema_outdated" || old.Fix() != "graphlume migrate" {
		t.Errorf("outdated: code %q fix %q", old.ErrorCode(), old.Fix())
	}
	if f, w := old.Versions(); f != 5 || w != 7 {
		t.Errorf("outdated versions = %d, %d", f, w)
	}

	newer := &ErrSchemaNewer{Found: 8, Latest: 7}
	if newer.ErrorCode() != "schema_newer" {
		t.Errorf("newer: code %q", newer.ErrorCode())
	}
	if strings.Contains(newer.Fix(), "migrate") {
		t.Errorf("newer: %q offers migrate, which cannot move an index down", newer.Fix())
	}
	if f, w := newer.Versions(); f != 8 || w != 7 {
		t.Errorf("newer versions = %d, %d", f, w)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/store -run TestSchemaErrorsNameTheirFix`. Expected: a build failure, `old.ErrorCode undefined (type *ErrSchemaOutdated has no field or method ErrorCode)`.

- [ ] **Step 3: Implement.** In `internal/store/migrate.go`, replace the body of `(*ErrSchemaOutdated).Error` and add the methods after each type's `Error`:

```go
func (e *ErrSchemaOutdated) Error() string {
	return fmt.Sprintf(
		"index schema is v%d but this build of graphlume expects v%d — "+
			"run 'graphlume migrate' to upgrade it in place (about a second; 'graphlume index' upgrades it too)",
		e.Found, e.Wanted)
}

// ErrorCode, Fix and Versions are what a server answers with when it cannot
// open the index (internal/uihub reads them through an interface of its own).
func (e *ErrSchemaOutdated) ErrorCode() string             { return "schema_outdated" }
func (e *ErrSchemaOutdated) Fix() string                   { return "graphlume migrate" }
func (e *ErrSchemaOutdated) Versions() (found, wanted int) { return e.Found, e.Wanted }
```

```go
func (e *ErrSchemaNewer) ErrorCode() string { return "schema_newer" }
func (e *ErrSchemaNewer) Fix() string {
	return "upgrade graphlume, or rebuild with 'graphlume init --force' then 'graphlume index'"
}
func (e *ErrSchemaNewer) Versions() (found, wanted int) { return e.Found, e.Latest }
```

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/store` and expect PASS. Then run `GOARCH=arm64 go test ./internal/cli -run 'Schema|Outdated|Newer|Migrate'` and expect PASS. `index_safety_test.go:144` checks only the *newer* error for "to upgrade it", so it is unaffected.

- [ ] **Step 5: Commit.**
```bash
git add internal/store/migrate.go internal/store/migrate_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "store: an outdated index names 'graphlume migrate', with a code a server can answer with"
```

---

### Task 2: `status` on an outdated index: no zero counts, and the right fix (C-5)

**Files:** Modify `internal/cli/commands.go`: the `statusReport` struct (~271), the CheckVersion switch (~103-118) and `renderStatus` (~418). Test in `internal/cli/schema_upgrade_test.go`.

- [ ] **Step 1: Write the failing test** at the end of `internal/cli/schema_upgrade_test.go`. Add `"encoding/json"` and `"regexp"` to its imports.

```go
// TestStatusOnOutdatedSchemaDoesNotPrintZeroCounts: the audit's v1.1.0 index
// opened by HEAD printed "Index: OUTDATED ... Files: 0", which reads as an
// empty index. Status cannot count an index it cannot read, so it says so,
// and it names the one-second fix rather than a full re-index.
func TestStatusOnOutdatedSchemaDoesNotPrintZeroCounts(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	previous := schemaVersionOf(t, filepath.Join(root, ".graphlume", "index.db"))
	shipNextMigration(t)

	st, err := run(t, root, "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, st)
	}
	if want := fmt.Sprintf("unavailable (schema v%d)", previous); !strings.Contains(st, want) {
		t.Errorf("status lacks %q:\n%s", want, st)
	}
	if regexp.MustCompile(`(?m)^(Files|Symbols):\s+0$`).MatchString(st) {
		t.Errorf("status printed zero counts for an index it could not read:\n%s", st)
	}
	if !strings.Contains(st, "graphlume migrate") {
		t.Errorf("status does not name the fix:\n%s", st)
	}

	raw, err := run(t, root, "--json", "status")
	if err != nil {
		t.Fatalf("status --json: %v\n%s", err, raw)
	}
	var doc struct {
		CountsUnavailable string `json:"counts_unavailable"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("status --json is not JSON: %v\n%s", err, raw)
	}
	if doc.CountsUnavailable != fmt.Sprintf("schema v%d", previous) {
		t.Errorf("counts_unavailable = %q", doc.CountsUnavailable)
	}

	// A query refuses with the same fix.
	if _, err := run(t, root, "symbol", "A"); err == nil || !strings.Contains(err.Error(), "graphlume migrate") {
		t.Errorf("symbol on an outdated index: %v", err)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/cli -run TestStatusOnOutdatedSchemaDoesNotPrintZeroCounts`. Expected: FAIL, `status lacks "unavailable (schema vN)"` and `status printed zero counts`.

- [ ] **Step 3: Implement.** In `statusReport`, after `ExpectedSchema`, add:

```go
	// CountsUnavailable is set when the index's schema is not this build's,
	// so its rows were not counted ("schema v5"). Files and Symbols are then
	// 0 because they were not read, not because the index is empty.
	CountsUnavailable string `json:"counts_unavailable,omitempty"`
```

In the `store.CheckVersion` switch, set it in both branches and name migrate:

```go
				if errors.As(err, &newer) {
					st.IndexStatus = "newer"
					st.ExpectedSchema = newer.Latest
					st.CountsUnavailable = fmt.Sprintf("schema v%d", newer.Found)
					return renderStatus(cmd, g, st, newer.Error()+".")
				}
				var outdated *store.ErrSchemaOutdated
				if errors.As(err, &outdated) {
					st.IndexStatus = "outdated"
					st.ExpectedSchema = outdated.Wanted
					st.CountsUnavailable = fmt.Sprintf("schema v%d", outdated.Found)
					return renderStatus(cmd, g, st, fmt.Sprintf(
						"Index schema is v%d but this build expects v%d. Run 'graphlume migrate' to upgrade it in place "+
							"(about a second; 'graphlume index' upgrades it too).",
						outdated.Found, outdated.Wanted))
				}
```

In `renderStatus`, replace `if st.IndexStatus != "absent" && st.IndexStatus != "empty" {` (line ~418) with:

```go
	if st.CountsUnavailable != "" {
		_, _ = fmt.Fprintf(w, "Counts:\tunavailable (%s)\n", st.CountsUnavailable)
	}
	if st.CountsUnavailable == "" && st.IndexStatus != "absent" && st.IndexStatus != "empty" {
```

In `TestOutdatedSchemaIsReportedNotCrashed` (same test file, ~line 146), change `"graphlume index"` to `"graphlume migrate"`.

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/cli -run 'Status|Schema|Outdated|Migrate'` and expect PASS.

- [ ] **Step 5: Commit.**
```bash
git add internal/cli/commands.go internal/cli/schema_upgrade_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "status: an outdated index says its counts are unavailable and names 'graphlume migrate'"
```

---

### Task 3: The hub answers plan 3's `409 schema_outdated` / `no_index` instead of 502 (C-5)

**Files:** Modify `internal/uihub/server.go:189-206` (`serveAPI`). Tests in `internal/uihub/server_test.go` (this plan owns the hub-side contract tests) and `internal/cli/ui_hub_test.go`. Docs in `docs/portal-architecture.md`.

- [ ] **Step 1: Write the failing hub test** at the end of `internal/uihub/server_test.go`. Add `"fmt"`, `"maps"`, `"os"`, `"slices"` and `"github.com/satyendrakumarsingh/graphlume/internal/store"` to its imports. The store import is test-only, so the hub package itself still does not import the store.

```go
// The bodies below are plan 3's contract (docs/portal-architecture.md,
// "Outdated indexes"); the portal is built against them, so a key added,
// renamed or nested here breaks its banner.

// conflictBody reads a 409 and fails unless its keys are exactly want.
func conflictBody(t *testing.T, code int, body string, want ...string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%d %s: %v", code, body, err)
	}
	if code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", code, body)
	}
	got := slices.Sorted(maps.Keys(m))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("keys %v, want exactly %v: %s", got, want, body)
	}
	return m
}

// The audit saw 40 x 502 and uncaught page errors for a v1.1.0 index; one
// 409 naming the command is what the page needs.
func TestServerOutdatedIndexIs409SchemaOutdated(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = fmt.Errorf("open the index: %w", &store.ErrSchemaOutdated{Found: 5, Wanted: 6})
	h.f.mu.Unlock()

	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools/overview", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project", "schema")
	schema, _ := m["schema"].(map[string]any)
	if m["code"] != "schema_outdated" || m["fix"] != "graphlume migrate" || m["project"] != h.ids.indexed ||
		schema["have"] != float64(5) || schema["want"] != float64(6) || len(schema) != 2 {
		t.Fatalf("%s", body)
	}
	if msg, _ := m["error"].(string); !strings.Contains(msg, "graphlume migrate") {
		t.Errorf("error is not the message string: %v", m["error"])
	}

	// The legacy home-project route answers the same.
	code, body = h.do(t, http.MethodGet, "/api/v1/tools", nil)
	if conflictBody(t, code, body, "error", "code", "fix", "project", "schema")["code"] != "schema_outdated" {
		t.Fatalf("legacy route: %s", body)
	}

	// After 'graphlume migrate' the next request opens the project without a
	// hub restart: a failed build is not cached.
	h.f.mu.Lock()
	delete(h.f.fail, h.ids.indexed)
	h.f.mu.Unlock()
	if code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil); code != http.StatusOK {
		t.Fatalf("after migrate: %d %s", code, body)
	}
}

// An attached project whose index was deleted (Lookup re-reads the catalog
// on every request, so it is now "not indexed").
func TestServerMissingIndexIs409NoIndex(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	ps, err := h.cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == h.ids.indexed {
			if err := os.Remove(testIndexPath(p.Path)); err != nil {
				t.Fatal(err)
			}
		}
	}
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "no_index" || m["fix"] != "graphlume index" || m["project"] != h.ids.indexed {
		t.Fatalf("%s", body)
	}
}

func TestServerNewerIndexIs409SchemaNewer(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = &store.ErrSchemaNewer{Found: 9, Latest: 7}
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project", "schema")
	if schema, _ := m["schema"].(map[string]any); m["code"] != "schema_newer" || schema["have"] != float64(9) || schema["want"] != float64(7) {
		t.Fatalf("%s", body)
	}
}
```

- [ ] **Step 2: Run them and watch them fail.** `GOARCH=arm64 go test ./internal/uihub -run 'Outdated|Missing|Newer'`. Expected: FAIL. The outdated and newer cases get `status 502, want 409`. The missing-index case gets `keys [error project status], want exactly [code error fix project]`. Note that `newHub` builds its fixture with `multirepo.RegisterProject` on a `t.TempDir()` home, so the Task 4 guard does not affect it.

- [ ] **Step 3: Implement.** In `internal/uihub/server.go`, add `"errors"` to the imports and this type above `serveAPI`:

```go
// schemaMismatch is an index whose schema is not this build's. The store's
// ErrSchemaOutdated and ErrSchemaNewer implement it; the hub reads them
// through this interface so that it does not depend on the store.
type schemaMismatch interface {
	error
	ErrorCode() string
	Fix() string
	Versions() (have, want int)
}
```

Replace the not-indexed branch and the `Acquire` error branch of `serveAPI`:

```go
	if p.Status != StatusIndexed {
		// Plan 3's contract: code and fix at the top level, nothing else.
		writeErr(w, http.StatusConflict, fmt.Sprintf("%s has no index (%s); run 'graphlume index' in %s", id, p.Status, p.Path),
			map[string]any{"code": "no_index", "fix": "graphlume index", "project": id})
		return
	}
	h, release, err := s.Runtimes.Acquire(r.Context(), p, s.Catalog.IndexPath(p.Path))
	if err != nil {
		// The hub advises and never migrates: see docs/portal-architecture.md,
		// "Outdated indexes".
		var sm schemaMismatch
		if errors.As(err, &sm) {
			have, want := sm.Versions()
			writeErr(w, http.StatusConflict, sm.Error(), map[string]any{
				"code": sm.ErrorCode(), "fix": sm.Fix(), "project": id,
				"schema": map[string]int{"have": have, "want": want},
			})
			return
		}
		writeErr(w, http.StatusBadGateway, "open "+id+": "+err.Error(), map[string]any{"project": id})
		return
	}
```

`StatusPathMissing` (the folder is gone) also lands in the `no_index` branch. `graphlume index` is then the wrong fix, but a project whose folder is gone is normally detached first, which gives the existing 404. Search for any existing test that reads the old `"status"` key from this 409 (`grep -n '"status"' internal/uihub/*_test.go`) and move it to `code`.

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/uihub` and expect PASS.

- [ ] **Step 5: Pin that the real builder keeps the error type.** `portalRuntime` → `openAgentServer` → `openReadOnly` returns `store.CheckVersion`'s error unwrapped today. This test keeps it that way. Add it to `internal/cli/ui_hub_test.go` (imports: `context`, `errors`, `os`, `path/filepath`, `store`, `uihub`):

```go
func TestPortalRuntimeOnOutdatedIndexReturnsTheSchemaError(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	shipNextMigration(t)
	_, closeFn, err := portalRuntime(&Global{Quiet: true})(context.Background(), uihub.Project{ID: "a", Path: root})
	if err == nil {
		closeFn()
		t.Fatal("the hub opened an outdated index")
	}
	var outdated *store.ErrSchemaOutdated
	if !errors.As(err, &outdated) {
		t.Fatalf("error %v (%T) does not unwrap to store.ErrSchemaOutdated; the hub would answer 502", err, err)
	}
}
```

Run `GOARCH=arm64 go test ./internal/cli -run TestPortalRuntimeOnOutdatedIndex` and expect PASS. If it fails, wrap with `%w` wherever `openAgentServer` adds context, and run it again.

- [ ] **Step 6: Check the contract against a real v5 index.** The Go tests use a fake builder and a simulated next migration. This step uses an index actually written by the released v1.1.0 binary (commit `ac5fd508`, schema v5, per `.tmp/graphlume-audit/out/binaries.txt`), served by this branch's hub:
```bash
S=/private/tmp/claude-502/plan4-v5; rm -rf $S; mkdir -p $S/home $S/cfg $S/proj
git worktree add $S/v110 ac5fd508ad6fcc7ae7f4f87cfed45fa82abd523b
(cd $S/v110 && GOARCH=arm64 go build -o $S/graphlume-v110 ./cmd/graphlume)
GOARCH=arm64 go build -o $S/graphlume-head ./cmd/graphlume
cp -R fixtures/langs/markdown $S/proj/docs && printf 'package a\n\nfunc A() {}\n' > $S/proj/a.go
export HOME=$S/home GRAPHLUME_CONFIG_HOME=$S/cfg
(cd $S/proj && $S/graphlume-v110 init && $S/graphlume-v110 index && $S/graphlume-v110 resolve)
sqlite3 $S/proj/.graphlume/index.db 'SELECT max(version) FROM schema_migrations'   # expect 5
(cd $S/proj && $S/graphlume-head ui --port 7791 --foreground) & HUB=$!; sleep 2
curl -s -o $S/body.json -w '%{http_code}\n' http://127.0.0.1:7791/api/v1/tools   # expect 409
python3 -I - $S/body.json <<'EOF'
import json, sys
b = json.load(open(sys.argv[1]))
assert sorted(b) == ["code", "error", "fix", "project", "schema"], b
assert b["code"] == "schema_outdated" and b["fix"] == "graphlume migrate", b
assert b["schema"]["have"] == 5 and b["schema"]["want"] >= 6 and isinstance(b["error"], str), b
print("contract ok:", b["schema"])
EOF
(cd $S/proj && $S/graphlume-head migrate)
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:7791/api/v1/tools   # expect 200, no hub restart
mv $S/proj/.graphlume/index.db $S/index.db.bak
curl -s http://127.0.0.1:7791/api/v1/tools   # expect {"code":"no_index","fix":"graphlume index",...}
kill $HUB; unset HOME GRAPHLUME_CONFIG_HOME; git worktree remove --force $S/v110
```
Expected: `409`, `contract ok: {'have': 5, 'want': 7}`, then `200`, then the `no_index` body. If the `ui` flags differ (run `graphlume ui --help`), keep the same three requests. Paste the three outputs into the commit body.

- [ ] **Step 7: Document the contract.** Append a section `## Outdated indexes` to `docs/portal-architecture.md`. It holds the "Contract consumed by plan 3" block from this plan verbatim and the four reasons from "Decision: advise, do not auto-migrate".

- [ ] **Step 8: Commit.**
```bash
git add internal/uihub/server.go internal/uihub/server_test.go internal/cli/ui_hub_test.go docs/portal-architecture.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "uihub: an outdated or missing index is one 409 with a code and a fix, not a 502 per call"
```

---

### Task 4: The registry refuses the real home inside test binaries (C-7, TG-1)

**Files:** Modify `internal/multirepo/registry.go` (`SaveGlobalRegistry` ~140, `MutateGlobalRegistry` ~233). New test `internal/multirepo/home_guard_test.go`.

- [ ] **Step 1: Write the failing test** `internal/multirepo/home_guard_test.go`:

```go
package multirepo

import (
	"context"
	"errors"
	"os"
	"testing"
)

// The audit found registry entries 001/002 in a developer's real
// ~/.graphlume/registry.json, rewritten by every `go test ./...`
// (internal/pipeline's parity test runs `init` in-process). Inside a test
// binary, writing the registry under the real home is a bug in the test, so
// it fails loudly instead of logging a warning nobody reads.
func TestRegistryWritesRefuseTheRealHomeInTests(t *testing.T) {
	fake := t.TempDir()
	prev := realHome
	realHome = func() string { return fake }
	t.Cleanup(func() { realHome = prev })

	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s wrote under the real home inside a test binary", name)
			}
		}()
		f()
	}
	mustPanic("SaveGlobalRegistry", func() {
		_ = SaveGlobalRegistry(fake, &GlobalRegistry{SchemaVersion: GlobalRegistryCurrentVersion})
	})
	mustPanic("RegisterProject", func() {
		_ = RegisterProject(context.Background(), fake, ProjectEntry{RootPath: t.TempDir()})
	})
	if _, err := os.Stat(GlobalRegistryPath(fake)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("registry.json exists under the guarded home: %v", err)
	}

	// Any other home is still writable.
	other := t.TempDir()
	if err := RegisterProject(context.Background(), other, ProjectEntry{RootPath: t.TempDir()}); err != nil {
		t.Fatalf("a temporary home was refused: %v", err)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/multirepo -run TestRegistryWritesRefuseTheRealHomeInTests`. Expected: a build failure, `undefined: realHome`.

- [ ] **Step 3: Implement.** In `internal/multirepo/registry.go`, add `"os/user"` and `"testing"` to the imports. `internal/observe/redact.go:110` sets the precedent for importing `testing` to call `testing.Testing()`. Add:

```go
// realHome is the account's home directory from the user database, not from
// $HOME, which tests move. Replaced by the guard's own test.
var realHome = func() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.HomeDir
}

// guardRealHome panics inside a test binary that is about to write the
// registry under the developer's real home. Tests must run with a temporary
// HOME (internal/testhome); outside tests it does nothing.
func guardRealHome(home string) {
	if !testing.Testing() {
		return
	}
	if rh := realHome(); rh != "" && CanonicalPath(home) == CanonicalPath(rh) {
		panic("multirepo: a test is writing " + GlobalRegistryPath(home) +
			", the developer's real registry; isolate HOME with internal/testhome.Run in the package's TestMain")
	}
}
```

Call `guardRealHome(home)` as the first statement of `SaveGlobalRegistry` and of `MutateGlobalRegistry`, before any `MkdirAll` or lock.

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/multirepo ./internal/uihub ./internal/mcp -run 'Registry|Discovery|Hub|Server'` and expect PASS. Those tests pass `t.TempDir()` homes.

- [ ] **Step 5: See the leak caught.** `GOARCH=arm64 go test ./internal/pipeline -run TestIncrementalDeleteEqualsFreshIndexWithoutTheFile`. Expected: FAIL with `panic: multirepo: a test is writing /Users/…/.graphlume/registry.json`. This is the C-7 leak, which Task 5 fixes. Do not commit until Task 5 passes, so the tree never has a red package.

---

### Task 5: `internal/testhome` and `TestMain` for the leaking packages (C-7, TG-1)

**Files:** Create `internal/testhome/testhome.go` and `internal/testhome/testhome_test.go`. Create `internal/pipeline/main_test.go` and `tests/scale/main_test.go`.

- [ ] **Step 1: Write the failing test** `internal/testhome/testhome_test.go`:

```go
package testhome

import (
	"os"
	"os/user"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(Run(m)) }

func TestHomeIsNotTheRealHome(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("no user record: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if home == u.HomeDir {
		t.Fatalf("HOME is the real home %s", home)
	}
	for _, k := range []string{"XDG_CONFIG_HOME", "CODEX_HOME", "GRAPHLUME_CONFIG_HOME"} {
		if v := os.Getenv(k); v != "" {
			t.Errorf("%s=%s survived isolation", k, v)
		}
	}
	// The module cache stays where it was: type-checking tests need it.
	if mc := os.Getenv("GOMODCACHE"); mc != "" && strings.HasPrefix(mc, home) {
		t.Errorf("GOMODCACHE moved under the temporary home: %s", mc)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/testhome`. Expected: `undefined: Run` (the package has no other file yet).

- [ ] **Step 3: Implement** `internal/testhome/testhome.go`:

```go
// Package testhome gives a test binary a throwaway home directory.
//
// A test that runs GraphLume's commands in-process (cli.NewRoot) reaches code
// that writes under the user's home: `init` registers the project in
// ~/.graphlume/registry.json, `install` edits client configs. Called from
// TestMain, Run points every variable those paths come from at a temporary
// directory for the whole binary, so `go test ./...` leaves the developer's
// home byte-identical. tests/architecture requires it wherever tests import
// internal/cli; internal/multirepo panics when a test writes the real registry.
package testhome

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Vars are cleared before HOME and USERPROFILE are set to the temporary home:
// each points some command at a config outside the working tree. The list is
// internal/cli's TestMain's (main_test.go) plus the XDG base directories.
var Vars = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
	"XDG_CACHE_HOME", "CODEX_HOME", "KIMI_CODE_HOME", "APPDATA", "LOCALAPPDATA",
	"GRAPHLUME_CONFIG_HOME", "GRAPHLUME_AUDIT_LOG", "GRAPHLUME_MCP_TOKEN"}

// Run isolates the home, runs the tests, removes the home and returns the
// exit code: func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }.
func Run(m *testing.M) int {
	pinGoDirs()
	home, err := os.MkdirTemp("", "graphlume-test-home-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(home) }()
	for _, k := range Vars {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	return m.Run()
}

// pinGoDirs fixes GOPATH, GOMODCACHE and GOCACHE at their current values
// before HOME moves: they default to directories under HOME, and the
// type-checking tests need the real module cache.
func pinGoDirs() {
	out, err := exec.Command("go", "env", "GOPATH", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		return
	}
	vals := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
		if i < len(vals) && os.Getenv(k) == "" && vals[i] != "" {
			_ = os.Setenv(k, vals[i])
		}
	}
}
```

- [ ] **Step 4: Add the TestMains.** `internal/pipeline/main_test.go`:

```go
package pipeline

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain runs this package with a throwaway HOME: the parity and fixture
// tests run `graphlume init` in-process, which registers the project in
// ~/.graphlume/registry.json (audit C-7).
func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }
```

`tests/scale/main_test.go` has the same body with `package scale` and the comment "`indexTree` runs `graphlume init` in-process". Check the package clause first with `head -1 tests/scale/doc.go`.

- [ ] **Step 5: Run.** Run `GOARCH=arm64 go test ./internal/testhome ./internal/multirepo` and expect PASS. Then run `GOARCH=arm64 go test ./internal/pipeline -run TestIncrementalDeleteEqualsFreshIndexWithoutTheFile` and expect PASS with no panic. Then compare skip counts. If a test skipped before only because it found an indexer under the real `~/.graphlume/bin` and now skips, note it in the commit body. Do not point it back at the real home.
```bash
GOARCH=arm64 go test -v ./internal/pipeline 2>&1 | grep -c -- '--- SKIP'
git stash -- internal/pipeline/main_test.go && GOARCH=arm64 go test -v ./internal/pipeline 2>&1 | grep -c -- '--- SKIP'; git stash pop
```
The second run fails because the Task 4 guard panics without the TestMain. Use its SKIP count up to the panic only as a lower bound. When the counts differ, read the new skip reasons.

- [ ] **Step 6: Commit** (Tasks 4 and 5 together).
```bash
git add internal/multirepo/registry.go internal/multirepo/home_guard_test.go internal/testhome internal/pipeline/main_test.go tests/scale/main_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "tests: pipeline and scale run with a throwaway HOME; writing the real registry from a test panics"
```

---

### Task 6: Architecture rule: tests that run the CLI isolate HOME (C-7)

**Files:** Create `tests/architecture/home_isolation_test.go`.

- [ ] **Step 1: Write the test.**

```go
package architecture

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestTestsThatRunCommandsIsolateTheHome enforces the audit's C-7 rule: a
// package whose tests import internal/cli runs commands in-process, and
// commands write under the user's home (the project registry, client
// configs). Such a package needs a TestMain calling testhome.Run. internal/cli
// is exempt: its own TestMain (main_test.go) does the same and more.
func TestTestsThatRunCommandsIsolateTheHome(t *testing.T) {
	const cli = "github.com/satyendrakumarsingh/graphlume/internal/cli"
	out, err := exec.Command("go", "list", "-f",
		"{{.ImportPath}}\t{{.Dir}}\t{{join .TestImports \" \"}} {{join .XTestImports \" \"}}",
		"github.com/satyendrakumarsingh/graphlume/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	checked := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[0] == cli || !slices.Contains(strings.Fields(parts[2]), cli) {
			continue
		}
		checked++
		if !hasTestHomeMain(t, parts[1]) {
			t.Errorf("%s runs commands in its tests without a TestMain calling testhome.Run; "+
				"its tests write the developer's real ~/.graphlume/registry.json", parts[0])
		}
	}
	if checked == 0 {
		t.Fatal("no test package outside internal/cli imports it; the rule checked nothing")
	}
}

func hasTestHomeMain(t *testing.T, dir string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // G304: a test file of this module
		if err == nil && strings.Contains(string(b), "func TestMain(") && strings.Contains(string(b), "testhome.Run(") {
			return true
		}
	}
	return false
}
```

- [ ] **Step 2: Prove it can fail.** Run `git stash -- internal/pipeline/main_test.go`, then `GOARCH=arm64 go test ./tests/architecture -run TestTestsThatRunCommandsIsolateTheHome`. Expected: FAIL naming `internal/pipeline`. Then run `git stash pop`.

- [ ] **Step 3: Run.** Run `GOARCH=arm64 go test ./tests/architecture` and expect PASS (it checks 2 packages: pipeline and tests/scale).

- [ ] **Step 4: Commit.**
```bash
git add tests/architecture/home_isolation_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "architecture: a test package that runs commands must isolate HOME"
```

---

### Task 7: `doctor --claude` reports MCP entries for deleted folders (TG-3)

The stale `repocortex` entry on the audit machine points at a deleted `TestSetupJSON*` folder and fails in every Claude session. The entry itself is cleaned by hand (see the manual checklist). This task makes `doctor --claude` find such entries on any machine. It is read-only.

**Files:** Modify `internal/cli/doctor_claude.go:26-34`. Test in `internal/cli/statusline_test.go`.

- [ ] **Step 1: Write the failing test** after `TestDoctorClaude`:

```go
func TestDoctorClaudeFindsMCPEntriesForDeletedFolders(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	g := &Global{Project: root, Quiet: true}
	g.cfg.RepoRoot = root
	gone := filepath.Join(t.TempDir(), "TestSetupJSON1745312646") // never created
	cfg := fmt.Sprintf(`{"mcpServers":{
		"repocortex":{"command":"repocortex","args":["serve","--project",%q]},
		"graphlume":{"command":"graphlume","args":["serve","--project=%s"]}}}`, gone, root)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath := func(string) (string, error) { return "/bin/graphlume", nil }
	var got check
	for _, c := range claudeChecks(context.Background(), g, home, onPath) {
		if c.Name == "stale MCP entries" {
			got = c
		}
	}
	if got.Status != "warn" || !strings.Contains(got.Detail, "repocortex") ||
		strings.Contains(got.Detail, "graphlume (") || !strings.Contains(got.Remedy, "claude mcp remove") {
		t.Fatalf("%+v", got)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/cli -run TestDoctorClaudeFindsMCPEntriesForDeletedFolders`. Expected: FAIL `{Name: Status: ...}` (no such check).

- [ ] **Step 3: Implement.** Add `claudeStaleMCPCheck(home),` to the `checks` slice in `claudeChecks` after `claudeMCPCheck(home, root),`, and add this function. Add `"slices"` to the imports if it is not there.

```go
// claudeStaleMCPCheck finds user-scope MCP servers whose --project folder no
// longer exists (a renamed tool, a test that registered a temporary folder):
// Claude Code starts each one in every session and reports it as failed.
func claudeStaleMCPCheck(home string) check {
	ok := check{Name: "stale MCP entries", Status: "ok", Detail: "none"}
	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return ok
	}
	var cfg struct {
		MCP map[string]struct {
			Args []string `json:"args"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ok // claudeMCPCheck reports an unreadable file
	}
	var stale []string
	for name, s := range cfg.MCP {
		for i, a := range s.Args {
			dir := strings.TrimPrefix(a, "--project=")
			if a == "--project" && i+1 < len(s.Args) {
				dir = s.Args[i+1]
			} else if dir == a {
				continue
			}
			if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
				stale = append(stale, name+" ("+dir+")")
			}
		}
	}
	if len(stale) == 0 {
		return ok
	}
	slices.Sort(stale)
	return check{Name: "stale MCP entries", Status: "warn", Detail: strings.Join(stale, ", "),
		Impact: "Claude Code tries to start each one in every session and reports it as failed",
		Remedy: "remove each with 'claude mcp remove <name> -s user'"}
}
```

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/cli -run 'DoctorClaude'` and expect PASS.

- [ ] **Step 5: Commit.**
```bash
git add internal/cli/doctor_claude.go internal/cli/statusline_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "doctor: --claude names user-scope MCP servers whose project folder is gone"
```

---

### Task 8: phasetrace nesting survives microsecond rounding (W-16, TG-2)

`TestATraceIsValidChromeJSONWithLanes` failed with "scip-typescript on b is not inside the resolve phase". The cause is not wall-clock order. `begin` truncates the start and the duration to microseconds **separately**. An inner phase that ends a few hundred nanoseconds before its parent can then end one microsecond *after* it once rounded. Load widens the window, but any machine can hit it. The fix computes the end from the common origin, and a fake clock reproduces the failure exactly.

**Files:** Modify `internal/phasetrace/phasetrace.go:32-110`. Test in `internal/phasetrace/phasetrace_test.go`.

- [ ] **Step 1: Write the failing test.**

```go
// TestNestedPhasesStayNestedAfterRounding reproduces the audit's flake with
// exact instants: resolve runs 900 ns to 10 500 ns, a and b 1 000 ns to
// 10 400 ns. Truncating start and duration separately put a's end (1 + 9 us)
// past resolve's (0 + 9 us).
func TestNestedPhasesStayNestedAfterRounding(t *testing.T) {
	// The clock is read by Enable, the three begins, then the three ends.
	ticks := []int64{0, 900, 1_000, 1_000, 10_400, 10_400, 10_500}
	i := 0
	prev := now
	now = func() time.Time {
		v := ticks[i]
		if i < len(ticks)-1 {
			i++
		}
		return time.Unix(0, v)
	}
	t.Cleanup(func() { now = prev })
	Enable("")
	t.Cleanup(Disable)
	endAll := Begin("resolve", "resolve")
	a := BeginParallel("indexer", "a")
	b := BeginParallel("indexer", "b")
	a()
	b()
	endAll()
	p := filepath.Join(t.TempDir(), "t.json")
	if err := Write(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []event `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var outer event
	for _, e := range doc.TraceEvents {
		if e.Name == "resolve" {
			outer = e
		}
	}
	for _, e := range doc.TraceEvents {
		if e.TS < outer.TS || e.TS+e.Dur > outer.TS+outer.Dur {
			t.Errorf("%s [%d, %d] is not inside resolve [%d, %d]", e.Name, e.TS, e.TS+e.Dur, outer.TS, outer.TS+outer.Dur)
		}
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/phasetrace -run TestNestedPhasesStayNestedAfterRounding`. Expected: a build failure, `undefined: now`.

- [ ] **Step 3: Implement.** Add the clock and use it everywhere:

```go
// now is the clock; a test replaces it to place phases at exact instants.
var now = time.Now
```

- In `Enable`, change `time.Now()` to `now()`.
- In `begin`, change `t0 := time.Now()` to `t0 := now()`.
- In the returned func, replace `t1 := time.Now()` and the `append` with:
```go
		t1 := now()
		mu.Lock()
		defer mu.Unlock()
		if parallel {
			delete(lanes, lane)
		}
		// Start and end are each rounded from the common origin, so a phase
		// that ends inside its parent still does after rounding; rounding the
		// duration on its own could push it a microsecond past.
		ts := t0.Sub(start).Microseconds()
		events = append(events, event{Name: name, Cat: cat, Ph: "X",
			TS: ts, Dur: t1.Sub(start).Microseconds() - ts, PID: 1, TID: lane, Args: args})
```
- In `Write`, change `time.Since(start)` to `now().Sub(start)`.

- [ ] **Step 4: Run it under load.** Run `GOARCH=arm64 go test ./internal/phasetrace -count=1` and expect PASS. Then run it beside a CPU hog, the condition the audit hit:
```bash
(for i in $(sysctl -n hw.ncpu | xargs seq 1); do yes >/dev/null & done; sleep 60; pkill yes) &
GOARCH=arm64 go test ./internal/phasetrace -count=200 -run TestATraceIsValidChromeJSONWithLanes
```
Expected: `ok`.

- [ ] **Step 5: Commit.**
```bash
git add internal/phasetrace
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "phasetrace: round phase ends from the trace origin so nested phases stay nested"
```

---

### Task 9: Warn when Go runs under Rosetta (W-16)

**Files:** Modify `scripts/ci-local.sh` (after the `step()`/`trap` lines, ~27) and `.github/CONTRIBUTING.md` ("Getting set up", ~5-14).

- [ ] **Step 1: Add the check** to `scripts/ci-local.sh` right after the `trap ... ERR` line:

```bash
# --- toolchain architecture --------------------------------------------------
# An amd64 Go on an Apple-silicon Mac runs under Rosetta: timing tests and
# benchmarks run slower and noisier than CI's, and default builds are x86.
# Warn, do not fail: the results are still correct.
if [ "$(uname -s)" = Darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ] &&
	[ "$(go env GOHOSTARCH)" != arm64 ]; then
	printf '\033[33mwarning:\033[0m go is %s/%s on an arm64 Mac (Rosetta): timings are skewed and builds are x86.\n' \
		"$(go env GOHOSTOS)" "$(go env GOHOSTARCH)" >&2
	printf '         Install the darwin-arm64 Go from https://go.dev/dl/, or export GOARCH=arm64.\n' >&2
fi
```

- [ ] **Step 2: Verify on this machine.** Run `bash -c 'source <(sed -n "/--- toolchain architecture/,/^fi$/p" scripts/ci-local.sh)'`. Expected: the warning, naming `darwin/amd64`. Then run `GOARCH=arm64 bash -n scripts/ci-local.sh` and expect no output.

- [ ] **Step 3: Document.** In `.github/CONTRIBUTING.md`, after "If that works, you have a complete development environment.", add:

```markdown
On an Apple-silicon Mac, check `go env GOHOSTARCH` says `arm64`. An amd64 Go
installs and runs without complaint under Rosetta, but test timings and
benchmarks are then skewed and builds are x86. `scripts/ci-local.sh` warns
about it. Install the darwin-arm64 Go, or `export GOARCH=arm64` meanwhile.
```

- [ ] **Step 4: Commit.**
```bash
git add scripts/ci-local.sh .github/CONTRIBUTING.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "ci-local: warn when Go runs under Rosetta on an arm64 Mac"
```

---

### Task 10: The parser fills `Symbol.Signature` (W-8)

**Recommendation: fill it, do not drop it.** The column, the model field, the writer (`registry/writer.go:143`), the digest and the embedding text already carry it. Only the producer is missing. An agent today needs an extra `definition` call to see a function's parameters, and the portal has a signature slot. Dropping it would need a migration and would delete a slot the UI already has. The cost of filling it is at most 240 bytes per callable or type definition: about 15 MB on pulse's ~170k definitions, against a multi-GB index.

**Scope:** functions, methods, classes, interfaces and type aliases. The signature is the declaration text, starting at the line that holds the name and ending at the body opener (`{`, a statement-ending `;`, or the end of the line once brackets are balanced). Lines are joined, white space is collapsed, and a trailing `:` (Python) or `=>` is removed. It is capped at 240 bytes and 6 lines. Symbols from `fallback.go` (recovered by shape) and from SCIP keep an empty signature.

**Files:** Create `internal/parse/signature.go` and `internal/parse/signature_test.go`. Modify `internal/parse/generic.go:800-806` (the definition loop in `Parse`).

- [ ] **Step 1: Write the failing test** `internal/parse/signature_test.go`:

```go
package parse

import "testing"

func TestSignatureIsTheDeclarationText(t *testing.T) {
	cases := []struct{ lang, path, src, name, want string }{
		{"go", "a.go", "package a\n\nfunc (s *Server) Handle(ctx context.Context,\n\treq *Request) (*Response, error) {\n\treturn nil, nil\n}\n",
			"Handle", "func (s *Server) Handle(ctx context.Context, req *Request) (*Response, error)"},
		{"go", "b.go", "package a\n\ntype Store struct {\n\tdb int\n}\n", "Store", "type Store struct"},
		{"python", "a.py", "@cached\ndef load_spec(path: str,\n              strict: bool = True) -> Spec:\n    return Spec()\n",
			"load_spec", "def load_spec(path: str, strict: bool = True) -> Spec"},
		{"java", "A.java", "class A {\n  @Override\n  public Order find(long id) throws NotFound {\n    return null;\n  }\n}\n",
			"find", "public Order find(long id) throws NotFound"},
		{"typescript", "a.ts", "export function total(items: {price: number}[]): number {\n  return 0;\n}\n",
			"total", "export function total(items: {price: number}[]): number"},
	}
	for _, c := range cases {
		res := parseSource(t, c.lang, c.path, c.src)
		found := false
		for _, s := range res.Symbols {
			if s.Name == c.name {
				found = true
				if s.Signature != c.want {
					t.Errorf("%s %s: signature %q, want %q", c.lang, c.name, s.Signature, c.want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no symbol %s", c.lang, c.name)
		}
	}
}

func TestSignatureIsBounded(t *testing.T) {
	long := "def f(" + stringsRepeat("a, ", 200) + "z):\n    pass\n"
	if got := declarationSignature([]byte(long), 4); len(got) > maxSignatureBytes {
		t.Errorf("signature is %d bytes, cap %d", len(got), maxSignatureBytes)
	}
	if got := declarationSignature([]byte("x"), 5); got != "" {
		t.Errorf("out-of-range offset gave %q", got)
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/parse -run 'TestSignature'`. Expected: a build failure, `undefined: declarationSignature`.

- [ ] **Step 3: Implement** `internal/parse/signature.go`:

```go
package parse

import (
	"bytes"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const (
	maxSignatureBytes = 240
	maxSignatureLines = 6
)

// hasSignature reports the kinds whose declaration text is worth keeping:
// what an agent would otherwise open the file to read.
func hasSignature(k model.EntityKind) bool {
	switch k {
	case model.KindFunction, model.KindMethod, model.KindClass, model.KindInterface, model.KindTypeAlias:
		return true
	}
	return false
}

// declarationSignature reads the declaration whose name starts at byte
// nameStart of src: from the first non-blank byte of the name's line to the
// body opener ('{' or ';' outside brackets, or the end of a line once the
// brackets are balanced), on one line, without a trailing ':' or "=>".
// Annotations and decorators on earlier lines are not included.
func declarationSignature(src []byte, nameStart int) string {
	if nameStart < 0 || nameStart >= len(src) {
		return ""
	}
	start := bytes.LastIndexByte(src[:nameStart], '\n') + 1
	var b strings.Builder
	depth, lines := 0, 1
scan:
	for i := start; i < len(src) && b.Len() < maxSignatureBytes; i++ {
		c := src[i]
		switch c {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{', ';':
			if depth == 0 && i > nameStart {
				break scan
			}
		case '\n':
			if depth == 0 && i > nameStart {
				break scan
			}
			if lines++; lines > maxSignatureLines {
				break scan
			}
			c = ' '
		case '\r', '\t':
			c = ' '
		}
		b.WriteByte(c)
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "=>"), ":"))
	if len(s) > maxSignatureBytes {
		s = s[:maxSignatureBytes]
	}
	return strings.ToValidUTF8(s, "")
}
```

In `internal/parse/generic.go`, in the definition loop right after `sym := p.toSymbol(tag)` (~line 800), add:

```go
			if hasSignature(sym.Kind) {
				sym.Signature = declarationSignature(src, int(tag.NameRange.StartByte))
			}
```

`src` is the same buffer the tags were read from, including the masked retry's `mp.src` (~line 657). A masked span therefore shows as blanks. That is acceptable: masking only covers text the grammar could not parse.

- [ ] **Step 4: Run it.** Run `GOARCH=arm64 go test ./internal/parse` and expect PASS. Then run `GOARCH=arm64 go test ./internal/registry ./internal/pipeline ./internal/semantic/...` and expect PASS. If an index-digest or embedding golden changes because `signature` now has content, regenerate it with the test's documented update flag and say so in the commit body.

- [ ] **Step 5: Commit.**
```bash
git add internal/parse/signature.go internal/parse/signature_test.go internal/parse/generic.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "parse: definitions carry their declaration text as the signature"
```

---

### Task 11: `symbol --json` and the MCP `symbol` tool show the signature (W-8)

**Files:** Modify `internal/registry/query.go:14-71` (`SymbolHit`, `FindSymbolsByName`) and `internal/mcp/tools.go:990-1000` (`findSymbol`). Tests in `internal/cli/schema_upgrade_test.go` (it has the index helpers) and `internal/mcp/signature_test.go` (new).

- [ ] **Step 1: Write the failing tests.** CLI (append to `internal/cli/schema_upgrade_test.go`):

```go
func TestSymbolJSONCarriesTheSignature(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"),
		[]byte("package a\n\nfunc A(x int) (string, error) { return \"\", nil }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	raw, err := run(t, root, "--json", "symbol", "A")
	if err != nil {
		t.Fatalf("symbol: %v\n%s", err, raw)
	}
	var doc struct {
		Symbols []struct{ Signature string } `json:"symbols"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Symbols) != 1 || doc.Symbols[0].Signature != "func A(x int) (string, error)" {
		t.Fatalf("symbols: %+v\n%s", doc.Symbols, raw)
	}
}
```

MCP, as `internal/mcp/signature_test.go`. The signature is repository text, so it must arrive under SOURCE EVIDENCE (untrusted), never in the INFERRED rows:

```go
package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedSigned(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/pay.go", Language: "go", ContentHash: "p1", ParseStatus: "ok", SizeBytes: 80}
	fid, _ := w.AddFile(ctx, &f)
	s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "Charge", FQN: "svc.Charge",
		Range:     model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
		Signature: "func Charge(ctx context.Context, cents int64) error",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	_, _ = w.AddSymbol(ctx, &s)
	_ = w.Flush(ctx)
	_ = w.Close()
}

func TestSymbolToolShowsTheSignatureAsEvidence(t *testing.T) {
	fs := newFullServer(t, seedSigned)
	text, res := answer(t, fs.sess, "symbol", map[string]any{"name": "Charge"})
	if res.IsError {
		t.Fatal(text)
	}
	ev := strings.Index(text, "=== SOURCE EVIDENCE ===")
	sig := strings.Index(text, "func Charge(ctx context.Context, cents int64) error")
	if ev < 0 || sig < ev {
		t.Fatalf("the signature is missing or outside SOURCE EVIDENCE:\n%s", text)
	}
}
```

- [ ] **Step 2: Run them and watch them fail.** `GOARCH=arm64 go test ./internal/cli -run TestSymbolJSONCarriesTheSignature` FAILs with `symbols: [{Signature:}]`. `GOARCH=arm64 go test ./internal/mcp -run TestSymbolToolShowsTheSignatureAsEvidence` FAILs with "missing or outside".

- [ ] **Step 3: Implement.** In `SymbolHit`, add a field after `Exported`. It has no tag, like its siblings; snake-casing all keys is P-3, not this plan.

```go
	// Signature is the declaration text internal/parse read ("" when none).
	// Repository content: an MCP answer shows it as source evidence.
	Signature string
```

In `FindSymbolsByName`, select `COALESCE(s.signature, '')` after `s.exported` and scan it into `&h.Signature`:

```go
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, '')
```
```go
		if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath,
			&h.StartLine, &h.EndLine, &h.Confidence, &h.Source, &exported, &h.Signature); err != nil {
```

In `findSymbol` (`internal/mcp/tools.go`), add `Excerpt: sym.Signature,` to the `Item` literal. `Excerpt` is already rendered under SOURCE EVIDENCE, counted in the budget and elided on repeat (`framing.go:1436`).

- [ ] **Step 4: Run.** Run `GOARCH=arm64 go test ./internal/registry ./internal/mcp ./internal/cli -run 'Symbol|Signature|Answer'` and expect PASS. If an answers golden for `symbol` changes, check that only an evidence block was added, then update it.

- [ ] **Step 5: Commit.**
```bash
git add internal/registry/query.go internal/mcp/tools.go internal/mcp/signature_test.go internal/cli/schema_upgrade_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "symbol: --json and the MCP answer carry the declaration signature"
```

---

### Task 12: Markdown headings are kind `heading` (W-14)

**Files:** Modify `pkg/model/model.go:82-104`, `internal/parse/lang_markdown.go:8-27`, `internal/parse/generic.go` (`kindSpecificity` ~1882, `kindFromTag` ~1914) and `fixtures/langs/markdown/expected.tsv`. New test `internal/parse/markdown_kind_test.go`.

- [ ] **Step 1: Write the failing test** `internal/parse/markdown_kind_test.go`:

```go
package parse

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Headings were stored as packages: 175 of pay-core's 673 "definitions" and
// 29,864 of pulse's were section titles (audit W-14).
func TestMarkdownHeadingsAreHeadings(t *testing.T) {
	res := parseSource(t, "markdown", "guide.md", "# Guide\n\nText.\n\nSetext\n======\n")
	got := map[string]model.EntityKind{}
	for _, s := range res.Symbols {
		got[s.Name] = s.Kind
	}
	if got["Guide"] != model.KindHeading || got["Setext"] != model.KindHeading {
		t.Fatalf("kinds: %v", got)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.** `GOARCH=arm64 go test ./internal/parse -run TestMarkdownHeadingsAreHeadings`. Expected: `undefined: model.KindHeading`.

- [ ] **Step 3: Implement.**
  - `pkg/model/model.go`: after `KindCommit`, add
    ```go
    	// KindHeading is a section title of a document (Markdown). It is
    	// searchable by name and is not a code definition: counts of
    	// definitions leave it out.
    	KindHeading EntityKind = "heading"
    ```
  - `internal/parse/lang_markdown.go`: change both captures from `@definition.module` to `@definition.heading`. In the header comment, change "as a package named by" to "as a heading named by".
  - `internal/parse/generic.go`, `kindFromTag`: add `case "heading": return model.KindHeading` before `default`. In `kindSpecificity`, add `model.KindHeading` to the `return 2` case.
  - `fixtures/langs/markdown/expected.tsv`: replace the third column `package` with `heading` on every row, and "is a\n# package named" with "is a\n# heading named" in the header comment:
    ```bash
    sed -i '' -e 's/\tpackage\t/\theading\t/' -e 's/^# package named/# heading named/' fixtures/langs/markdown/expected.tsv
    ```
    Then check with `git diff fixtures/langs/markdown/expected.tsv`. Only the kind column and the word in the comment may change.

- [ ] **Step 4: Run.** Run `GOARCH=arm64 go test ./internal/parse -run 'Markdown|LanguageConformance|FixtureExtraction'` and expect PASS.

- [ ] **Step 5: Commit** (with Task 13, so no index of this build stores `heading` while counts still include it). Continue to Task 13.

---

### Task 13: Migration 0007 relabels stored headings; counts and readers use `heading` (W-14)

The kind column has no CHECK, so `heading` needs no schema change for new rows. Existing indexes hold headings as `package`, and `DocSections` and the counts read the kind. A migration relabels them, so an upgraded index answers the same as a fresh one without a 14-minute re-index. This makes the schema v7. Plan A2's v6 (`0006`) has shipped in dev builds, and shipped migrations are immutable (checksummed), so this is a new file and not an edit of `0006` or of `0001`'s signature comment.

**Files:** Create `internal/store/migrations/0007_markdown_headings.sql` and `internal/store/markdown_headings_schema_test.go`. Modify `internal/registry/registry.go:496-525` (`Counts`, `countRun`), `internal/registry/docs.go:45`, `internal/mcp/handoff.go:855`, `internal/mcp/tools.go:810-820` and `internal/cli/commands.go:166` (plus a `Headings` field and line). Test in `internal/registry/counts_heading_test.go` (new).

- [ ] **Step 1: Write the failing tests.** `internal/store/markdown_headings_schema_test.go`:

```go
package store

import (
	"context"
	"testing"
)

func TestMigration0007RelabelsMarkdownHeadings(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 6)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'README.md', 'markdown', 'h1')`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(2, 1, 'a.go', 'go', 'h2')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 1, 'package', 'Install', 'README.md#Install', 'high', 'source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(2, 1, 2, 'package', 'a', 'a', 'high', 'source_code')`,
		`INSERT INTO run_stats(index_run_id, valid) VALUES(1, 1)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.50q: %v", s, err)
		}
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 7 {
		t.Fatalf("applied %v, %v; want v7 first", applied, err)
	}
	var md, gopkg string
	var valid int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT kind FROM symbols WHERE id = 1), (SELECT kind FROM symbols WHERE id = 2),
		(SELECT valid FROM run_stats WHERE index_run_id = 1)`).Scan(&md, &gopkg, &valid); err != nil {
		t.Fatal(err)
	}
	if md != "heading" || gopkg != "package" || valid != 0 {
		t.Fatalf("README heading %q, Go package %q, run_stats.valid %d; want heading, package, 0", md, gopkg, valid)
	}
}
```

`internal/registry/counts_heading_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestCountsLeaveHeadingsOutOfSymbols(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	md := model.File{Path: "README.md", Language: "markdown", ContentHash: "m", ParseStatus: "ok"}
	mid, _ := w.AddFile(ctx, &md)
	gf := model.File{Path: "a.go", Language: "go", ContentHash: "g", ParseStatus: "ok"}
	gid, _ := w.AddFile(ctx, &gf)
	for _, s := range []model.Symbol{
		{FileID: mid, Kind: model.KindHeading, Name: "Install", FQN: "README.md#Install"},
		{FileID: gid, Kind: model.KindFunction, Name: "A", FQN: "a.A"},
	} {
		s.Range = model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 1}}
		s.Confidence, s.Source = model.ConfidenceHigh, model.SourceSourceCode
		if _, err := w.AddSymbol(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	c, err := r.Counts(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Symbols != 1 || c.Headings != 1 {
		t.Fatalf("symbols %d headings %d; want 1 and 1", c.Symbols, c.Headings)
	}
	secs, err := r.DocSections(ctx, run.ID, mid)
	if err != nil || len(secs) != 1 || secs[0].Name != "Install" {
		t.Fatalf("DocSections = %+v, %v", secs, err)
	}
}
```

- [ ] **Step 2: Run them and watch them fail.** For `GOARCH=arm64 go test ./internal/store -run TestMigration0007`, expect `applied [] ...; want v7 first`. For `GOARCH=arm64 go test ./internal/registry -run TestCountsLeaveHeadingsOutOfSymbols`, expect `c.Headings undefined`.

- [ ] **Step 3: Implement.** `internal/store/migrations/0007_markdown_headings.sql`:

```sql
-- 0007_markdown_headings: Markdown section titles get their own kind.
--
-- internal/parse stored every Markdown heading as kind 'package', so
-- definition counts (status, the portal's Home, overview) counted section
-- titles: 175 of 673 on one repository, 29,864 on another. From this version
-- the parser writes 'heading'; this relabels what earlier versions stored, so
-- an upgraded index answers as a fresh one would. A 'package' in any other
-- language is a real package and is left alone.
--
-- From this version internal/parse also fills symbols.signature for
-- functions, methods, classes, interfaces and type aliases (the comment on the
-- column in 0001 predates that; shipped migrations are not edited). Rows of
-- earlier versions keep an empty signature until their file is re-indexed.
UPDATE symbols SET kind = 'heading'
 WHERE kind = 'package'
   AND file_id IN (SELECT id FROM files WHERE language = 'markdown');

-- Changing a kind fires no run_stats trigger (they watch inserts and
-- deletes), so the cached figures are marked stale here.
UPDATE run_stats SET valid = 0;
```

In `internal/registry/registry.go`, add to `Counts`:

```go
	// Headings is document section titles (kind heading). They are indexed
	// for search and are not counted in Symbols.
	Headings int64
```

Change `countRun`'s query and scan:

```go
		SELECT (SELECT count(*) FROM files   WHERE index_run_id = ?),
		       (SELECT count(*) FROM symbols WHERE index_run_id = ? AND kind NOT IN ('file', 'heading')),
		       (SELECT count(*) FROM edges   WHERE index_run_id = ?),
		       (SELECT count(*) FROM files   WHERE index_run_id = ? AND `+model.SQLParseAbandoned("")+`),
		       (SELECT count(*) FROM symbols WHERE index_run_id = ? AND kind = 'heading')`,
		runID, runID, runID, runID, runID).
		Scan(&c.Files, &c.Symbols, &c.Edges, &c.ParseFailures, &c.Headings)
```

`internal/registry/docs.go:46`: change `kind = 'package'` to `kind = 'heading'`. Update any seed in `internal/registry/*docs*_test.go` that inserts Markdown sections as `package`. To find them, run `grep -rn "'package'" internal/registry/*_test.go internal/mcp/*_test.go`.

`internal/mcp/handoff.go:855`: add `model.KindHeading` to the `handoffDefinition` exclusion list, so an edited README does not show as "changed definitions".

`internal/mcp/tools.go` (overview, after `resp := &Response{...}` ~818). The summary sentence is unchanged on purpose, because `app.js:429` parses it:

```go
	if counts.Headings > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d Markdown headings are indexed for search and not counted as symbols.", counts.Headings))
	}
```

`internal/cli/commands.go`:
- Change the status query at line 166 to `kind NOT IN ('file', 'heading')`.
- Add `Headings int64 \`json:"headings,omitempty"\`` to `statusReport` after `Symbols`.
- Right after the `row.Scan(...)` error check that follows that query, add:
```go
			if err := db.QueryRowContext(ctx,
				`SELECT count(*) FROM symbols WHERE index_run_id = ? AND kind = 'heading'`, runID).Scan(&st.Headings); err != nil {
				return err
			}
```
- In `renderStatus`, after the `Symbols:` line:
```go
		if st.Headings > 0 {
			_, _ = fmt.Fprintf(w, "Headings:\t%d (Markdown section titles, not counted as symbols)\n", st.Headings)
		}
```

- [ ] **Step 4: Run the whole suite.** Run `GOARCH=arm64 go test ./internal/store ./internal/registry ./internal/parse ./internal/mcp ./internal/cli`. Then run `GOARCH=arm64 go test ./...`. Expected: PASS. Tests that hard-code a symbol total for a fixture holding Markdown, or a schema version of 6, change. Correct each to the new figure only after checking that the difference equals the fixture's heading count or the version bump. Note each one in the commit body.

- [ ] **Step 5: Commit** (Tasks 12 and 13).
```bash
git add pkg/model/model.go internal/parse fixtures/langs/markdown/expected.tsv internal/store/migrations/0007_markdown_headings.sql \
	internal/store/markdown_headings_schema_test.go internal/registry internal/mcp/handoff.go internal/mcp/tools.go internal/cli/commands.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "index: Markdown headings are kind heading and are not counted as definitions; migration 0007 relabels stored ones"
```

---

### Task 14: Index memory: which phase holds the peak (W-10, index part)

`docs/plans/2026-11-29-plan-C-large-repo-performance.md` already measures wall time and **one** peak RSS per step (`/usr/bin/time -l`), plus CPU, block, mutex and `alloc_space` heap profiles, and has a private-corpus task (Task 8). It does not say **which phase** holds the 7.45 GB peak. An `alloc_space` profile counts every allocation over the run, and the end-of-run heap is after the peak. This task adds only that attribution. Plan C's Tasks 9-10 turn it into fixes and budgets.

**Files:** Modify `scripts/bench/profile-phases.sh:48-59` (`step`). Create `scripts/bench/rss_by_phase.py`.

- [ ] **Step 1: Sample RSS beside each step.** In `profile-phases.sh`, add above `step()`:

```bash
# sample_rss <pid> <tsv>: the resident size of <pid>'s child (the graphlume
# process /usr/bin/time runs) once a second, as "second<TAB>rss_mb", until
# <pid> exits. rss_by_phase.py lines it up with the step's trace.
sample_rss() {
	local parent=$1 tsv=$2 t0=$SECONDS child rss
	printf 'second\trss_mb\n' >"$tsv"
	while kill -0 "$parent" 2>/dev/null; do
		child=$(pgrep -P "$parent" | head -1)
		if [ -n "$child" ]; then
			rss=$(ps -o rss= -p "$child" 2>/dev/null | awk '{printf "%.0f", $1 / 1024}')
			[ -n "$rss" ] && printf '%s\t%s\n' "$((SECONDS - t0))" "$rss" >>"$tsv"
		fi
		sleep 1
	done
}
```

In `step()`, replace the line `(cd "$repo" && /usr/bin/time -l "$@" </dev/null >"$dir/$name.json" 2>"$dir/$name.err")` and the `local code=$?` that follows with:

```bash
	(cd "$repo" && exec /usr/bin/time -l "$@" </dev/null >"$dir/$name.json" 2>"$dir/$name.err") &
	local tpid=$!
	sample_rss "$tpid" "$dir/$name.rss.tsv" &
	local spid=$!
	wait "$tpid"
	local code=$? times rss
	wait "$spid" 2>/dev/null
```

Update the header comment's file list with `<step>.rss.tsv`.

- [ ] **Step 2: Attribute the peak.** Create `scripts/bench/rss_by_phase.py`:

```python
#!/usr/bin/env python3
"""Which phase of a GraphLume run held its peak memory.

Usage: python3 -I scripts/bench/rss_by_phase.py TRACE.json RSS.tsv

TRACE.json is one run's --trace-file; RSS.tsv is profile-phases.sh's
<step>.rss.tsv for the same run. Prints each main-lane phase (longest first)
with the highest resident size sampled while it ran, then the run's peak and
the innermost phase it fell in. Samples are a second apart and the trace
starts with the process, so attribution is good to about a second: enough for
a phase of minutes, not for one of milliseconds.
"""
import csv
import json
import sys


def main(trace_path, rss_path):
    with open(trace_path, encoding="utf-8") as f:
        phases = [e for e in json.load(f)["traceEvents"] if e.get("ph") == "X" and e.get("tid") == 1]
    with open(rss_path, encoding="utf-8") as f:
        samples = [(int(r["second"]), int(r["rss_mb"])) for r in csv.DictReader(f, delimiter="\t")]
    if not samples:
        sys.exit("no samples in " + rss_path)
    rows = []
    for e in phases:
        lo, hi = e["ts"] / 1e6, (e["ts"] + e["dur"]) / 1e6
        inside = [mb for s, mb in samples if lo - 1 <= s <= hi + 1]
        rows.append((e["dur"] / 1e6, max(inside, default=0), e["name"], lo, hi))
    rows.sort(reverse=True)
    print("seconds\tpeak_rss_mb\tphase")
    for secs, peak, name, _, _ in rows:
        print(f"{secs:.1f}\t{peak}\t{name}")
    second, mb = max(samples, key=lambda s: s[1])
    holders = sorted((hi - lo, name) for _, _, name, lo, hi in rows if lo - 1 <= second <= hi + 1)
    print(f"\npeak {mb} MB at {second} s, in: {holders[0][1] if holders else 'no main-lane phase'}")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
```

- [ ] **Step 3: Check it on a small repository.** In plan C's environment (its Task 1 `env.sh`, throwaway HOME), run:
```bash
(. $HOME/graphlume-perf-c/env.sh
GOARCH=arm64 go build -o "$WORK/bin/graphlume" ./cmd/graphlume
scripts/bench/profile-phases.sh "$WORK/bin/graphlume" "$PWD/fixtures" "$WORK/out/fixtures" 1
python3 -I scripts/bench/rss_by_phase.py "$WORK/out/fixtures/clean-1/index.trace.json" "$WORK/out/fixtures/clean-1/index.rss.tsv")
```
Expected: a table, and a final `peak N MB at S s, in: <phase>` line. On a fixture-sized run there may be one or two samples. That is enough to check the format.

- [ ] **Step 4: Measure pulse.** This is plan C's Task 8, run on a **copy** of pulse (32k files) with the owner's consent. Run `rss_by_phase.py` for `index` and `resolve` and add a "W-10 peak attribution" table to plan C's addendum. The baseline is the audit's 7.45 GB / 860 s. No product change is made here.

- [ ] **Step 5: Commit.**
```bash
git add scripts/bench/profile-phases.sh scripts/bench/rss_by_phase.py
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "bench: sample RSS beside each step and name the phase that holds the peak"
```

---

### Task 15: Acceptance against the audit evidence

- [ ] **C-5, upgrade from the released build.** Build the v1.1.0 binary (commit `ac5fd508`, schema v5, per `.tmp/graphlume-audit/out/binaries.txt`) and HEAD:
```bash
S=/private/tmp/claude-502/acceptance-plan4; mkdir -p $S
git worktree add $S/v110 ac5fd508ad6fcc7ae7f4f87cfed45fa82abd523b
(cd $S/v110 && GOARCH=arm64 go build -o $S/graphlume-v110 ./cmd/graphlume)
GOARCH=arm64 go build -o $S/graphlume-head ./cmd/graphlume
rsync -a --exclude .graphlume <pay-core copy>/ $S/pay-core/
export HOME=$S/home GRAPHLUME_CONFIG_HOME=$S/cfg; mkdir -p $HOME $GRAPHLUME_CONFIG_HOME
(cd $S/pay-core && $S/graphlume-v110 init && $S/graphlume-v110 index && $S/graphlume-v110 resolve)
(cd $S/pay-core && $S/graphlume-head status)
```
Expected: `Index: OUTDATED`, `Counts: unavailable (schema v5)`, no `Files: 0`, and the hint naming `graphlume migrate`.
  Then start `$S/graphlume-head ui` in `$S/pay-core` and open the portal. Expected in the network panel: `409` answers with `"code":"schema_outdated"` and `"schema":{"have":5,"want":7}`, and **no** `502`. With plan 3 merged, expect one banner and no `pageerror`. Run `$S/graphlume-head migrate` and press Refresh. Expected: Home counts appear, and `status` shows `Schema: v7`, plus a `Headings:` line when pay-core has Markdown (175 expected) and `Symbols` lower by that number than v1.1.0 reported (673 → 498).
- [ ] **C-7, the registry is untouched.** Run `shasum -a 256 ~/.graphlume/registry.json > /tmp/before.sha`, then `GOARCH=arm64 go test ./...`, then `shasum -a 256 -c /tmp/before.sha`. Expected: `OK`. If the file does not exist, confirm it still does not exist afterwards.
- [ ] **W-8.** Run `graphlume --json symbol require_roles` on the pulse copy (after re-index) and expect a non-empty `Signature`. Over MCP, run `graphlume tool call symbol name=require_roles`, which shows it under `SOURCE EVIDENCE`. Count empty signatures with `sqlite3 .graphlume/index.db "SELECT kind, count(*), sum(coalesce(signature,'')='') FROM symbols WHERE kind IN ('function','method','class','interface','type_alias') GROUP BY kind"`. Expected: the empty share is under 5% per kind, where it was 100%.
- [ ] **W-14.** On pulse, after `migrate` and without re-indexing, run `SELECT count(*) FROM symbols WHERE kind='heading'`. Expected: 29,864, with `status` Symbols lower by the same number.
- [ ] **W-16.** `GOARCH=arm64 go test ./internal/phasetrace -count=200` under the CPU hog in Task 8 passes, and `scripts/ci-local.sh --quick` prints the Rosetta warning on this machine.

## Manual housekeeping checklist (user machine, not code)

These are the owner's actions. No task automates them.

- [ ] Remove the stale user-scope MCP server: run `claude mcp list` to confirm `repocortex` points at a deleted `TestSetupJSON*` folder, then run `claude mcp remove repocortex -s user`. After Task 7, `graphlume doctor --claude` reports any others.
- [ ] Remove registry entries `001` and `002`, which point at deleted `$TMPDIR/Test…` folders. Run `graphlume workspace list` to see them, then remove them with `graphlume clean` from a re-created folder or by editing `~/.graphlume/registry.json` (keep a copy first). Do this **after** Task 5, so a test run does not recreate them.
- [ ] Install the darwin-arm64 Go toolchain (`go env GOHOSTARCH` → `arm64`) so `GOARCH=arm64` is no longer needed.

## Self-review

- **Coverage of the brief.** C-5 is covered by Tasks 1-3, including the 409 contract, the advise-only decision and a status line that is not 0. C-7 is covered by Tasks 4-6: the guard, `testhome` and TestMains (pipeline, plus tests/scale, which the audit sweep found leaking the same way), and the architecture rule. The sweep found that the other registry-writing tests (`mcp/discovery_scope_test.go`, `uihub/fixture_test.go`, `multirepo`, `cli`) already pass a temporary home. W-8 is covered by Tasks 10-11, which recommend filling the signature and expose it in `symbol --json` and the MCP answer. W-14 is covered by Tasks 12-13: the kind, migration 0007, and counts in status, overview/Home, `DocSections` and handoff. W-10 is covered by Task 14, which adds only what plan C lacks (peak attribution). W-16 is covered by Tasks 8-9. TG-1, TG-2 and TG-3 map to Tasks 4-6, 8 and 7. The TEST_GAPS rows "v5 index opened by v6" and "signature dead column" map to Tasks 2-3 and 10-11.
- **Contract.** It is plan 3's shape, unchanged: `error`, `code`, `fix`, `project`, plus `schema.have`/`schema.want` for schema codes. Task 3's tests assert the exact key set for `schema_outdated`, `no_index` and `schema_newer`. Step 6 checks it against an index the released v1.1.0 binary wrote. `schema_newer` is an addition plan 3 did not name; it uses the same shape. The plan cites no `app.css` lines, so the logo and `--brand` edits in the working tree do not move any reference here; the one portal reference is `app.js:429`.
- **Risks called out.** The schema becomes v7 (Task 13), so a v6 dev index also needs `migrate`, and the message now says so. `testing.Testing()` in `multirepo` follows `observe/redact.go`. Moving HOME may newly skip pipeline tests that found indexers under the real `~/.graphlume/bin`, and Task 5 Step 5 checks this. Signature text is untrusted and goes under SOURCE EVIDENCE only.
- **Placeholders.** There are none in code. `<pay-core copy>` in Task 15 is the owner's private corpus path, which this plan cannot know.
- **Ordering.** Task 4 is committed with Task 5 so no commit has a red package. Task 12 is committed with Task 13 so no build writes `heading` while counting it as a definition.
