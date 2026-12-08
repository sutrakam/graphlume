# Batch 1: Security and Data Loss Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md), Global Constraints.

**Goal:** the following are fixed:
- a hostile repository can no longer write outside `.graphlume/`, raise the user's limits, or plant link-backed files;
- secrets in common vendor formats are redacted, including in existing indexes;
- config writes survive power loss;
- a schema change under a running watcher stops it;
- human-written invariants survive `init --force`, `pull --force` and `clean`;
- the portal hub requires its token for reads.

**Architecture:**
- **New package `internal/safefile`:** every write under an index directory and every atomic config write goes through two helpers, `WriteNoFollow` and `WriteAtomic` (the latter with fsync). Call sites switch to them.
- **Redaction** gains vendor detectors and a stored redactor version that triggers a one-time rewrite.
- **Config layering** caps what the repository layer may set.
- **Human tables** are copied across rebuilds by one store helper.
- **The hub** swaps the URL token for an HttpOnly cookie on first load and checks it on every route.

**Tech stack:** Go 1.26, `golang.org/x/sys/unix` (already a dependency through lockfile), modernc SQLite, `net/http`.

**Spec:** [gap register](../../plans/2026-12-08-gap-register.md) §7 (X1–X10), §5 (L1–L3), §6 (P1, P6, P7).

## Global Constraints

These are from the master plan. In addition:
- `internal/safefile` imports only the standard library and `golang.org/x/sys`. It is an adapter-free leaf; `internal/archtest` must still pass.
- No behaviour change for a file that is not a link, apart from the fsync.
- The redactor's version constant is `security.RedactorVersion = 2`. Bump it whenever a detector is added.

## Review Focus

1. **Windows**, where `O_NOFOLLOW` does not exist: `WriteNoFollow` must `Lstat` first and refuse a link. Task 1.1 adds `TestWriteNoFollowRefusesLinkWindows` behind `//go:build windows`.
2. **A link created between the `Lstat` and the open** (a race) on Unix. `O_NOFOLLOW` covers it, and the test plants the link before the call (task 1.1).
3. **False positives from the new detectors** on ordinary code: `sk-` in a CSS class name, `SG.` in a sentence. Task 1.3 adds `TestVendorDetectorsIgnoreLookalikes`.
4. **A user who set a higher context budget in their own config**, with the repo config setting a lower one: the lower one must win, and the user's own setting must not be refused. Task 1.5 tests both directions.
5. **An index that holds no invariants:** `init --force` must not fail, and must not create an empty `index.db.pre-force` when there is nothing to keep. Task 1.10 tests the zero-row case.

---

### Task 1.1: Files in the index directory are never written through a link (X1)

**Files:**
- Create: `internal/safefile/safefile.go`, `internal/safefile/nofollow_unix.go`, `internal/safefile/nofollow_windows.go`
- Test: `internal/safefile/safefile_test.go`, `internal/safefile/safefile_windows_test.go`
- Modify: `internal/cli/indexlock.go:139-142` (`nameHolder`), `internal/lease/lease.go:76`, `internal/cli/watchlease.go:64` (`markPending`), `internal/auditfile/auditfile.go:394` (`openLog`), `internal/lockfile/lock_unix.go:23` (`TryLock`) and its Windows twin
- Modify: `internal/cli/enrich_unix.go`, `internal/cli/enrich_windows.go` (delete `noFollow`); `internal/cli/enrich.go:572` and `internal/cli/autoindex.go:123` (use `safefile.NoFollow`)
- Modify: `internal/cli/indexdir.go` (add `refuseTrackedIndexDir`)
- Test: `internal/cli/indexdir_test.go`

**Interfaces:**
- Produces:
  - `const safefile.NoFollow int`: `O_NOFOLLOW` on Unix, 0 on Windows.
  - `func safefile.OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error)`: `Lstat`s first on every OS, and refuses a link with `*safefile.ErrLink`.
  - `func safefile.WriteNoFollow(path string, data []byte, perm os.FileMode) error`: create or truncate, then write, through `OpenNoFollow`.
  - `type safefile.ErrLink struct{ Path string }`, whose `Error()` reads `"refusing to write through a link: <path>"`.
  - `func refuseTrackedIndexDir(root string) error` in `internal/cli/indexdir.go`.

- [ ] **Step 1: Write the failing tests**

```go
// internal/safefile/safefile_test.go
func TestWriteNoFollowRefusesLink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil { t.Fatal(err) }
	link := filepath.Join(dir, "reindex.lock.pid")
	if err := os.Symlink(victim, link); err != nil { t.Skip(err) }
	err := WriteNoFollow(link, []byte("123\n"), 0o600)
	var el *ErrLink
	if !errors.As(err, &el) { t.Fatalf("want *ErrLink, got %v", err) }
	if b, _ := os.ReadFile(victim); string(b) != "keep" { t.Fatalf("victim rewritten: %q", b) }
}

func TestWriteNoFollowWritesPlainFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := WriteNoFollow(p, []byte("a"), 0o600); err != nil { t.Fatal(err) }
	if err := WriteNoFollow(p, []byte("b"), 0o600); err != nil { t.Fatal(err) }
	if b, _ := os.ReadFile(p); string(b) != "b" { t.Fatalf("got %q", b) }
}
```

`safefile_windows_test.go` (`//go:build windows`) holds `TestWriteNoFollowRefusesLinkWindows`, the same test as the first one above.

```go
// internal/cli/indexdir_test.go
func TestRefuseTrackedIndexDir(t *testing.T) {
	root := gitInitTemp(t) // existing helper in the cli tests
	mustWrite(t, filepath.Join(root, ".graphlume", "reindex.lock.pid"), "x")
	gitAddCommit(t, root, ".graphlume/reindex.lock.pid")
	err := refuseTrackedIndexDir(root)
	if err == nil || !strings.Contains(err.Error(), ".graphlume") { t.Fatalf("want refusal, got %v", err) }
}
```

Two more pins:
- `TestRefuseTrackedIndexDirAllowsUntracked`: the same tree, never added to git, gives `nil`.
- `TestNameHolderRefusesLinkedPid`: `nameHolder` on a lock path whose `.pid` is a link leaves the link's target unchanged.

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/safefile/ ./internal/cli/ -run 'WriteNoFollow|RefuseTrackedIndexDir|NameHolderRefusesLinkedPid' -count=1`

Expected: FAIL. The package `safefile` doesn't exist yet, and `refuseTrackedIndexDir` is undefined.

- [ ] **Step 3: Implement `internal/safefile`**

`OpenNoFollow` works like this:
1. `os.Lstat(path)`. If the path exists and `Mode()&os.ModeSymlink != 0`, return `&ErrLink{path}`.
2. `os.OpenFile(path, flag|NoFollow, perm)`.
3. On Unix, map `syscall.ELOOP` to `&ErrLink{path}`.

`WriteNoFollow` opens with `O_WRONLY|O_CREATE|O_TRUNC`, writes, and closes.

- [ ] **Step 4: Switch the call sites**

| Call site | Change |
|---|---|
| `nameHolder` | `safefile.WriteNoFollow(pidPath, …)` |
| `lease.try` | `safefile.WriteNoFollow(…leaseFile+".pid"…)` |
| `markPending` | `safefile.WriteNoFollow` |
| `auditfile.openLog` | `safefile.OpenNoFollow(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)` |
| `lockfile.TryLock` | `safefile.OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)` |
| `enrich.go:572`, `autoindex.go:123` | `safefile.NoFollow` |

Then delete `noFollow` from `enrich_unix.go` and `enrich_windows.go`.

`refuseTrackedIndexDir` runs `git -C root ls-files -z -- .graphlume`, through the existing git runner in `internal/acquire/git`. A non-empty result returns `fmt.Errorf(".graphlume/ is committed to this repository (%d files); GraphLume will not use it. Remove it from git: git rm -r --cached .graphlume", n)`. A git error or a non-git directory returns `nil`.

Call it right after each existing `refuseLinkedIndexDir` call: `grep -n refuseLinkedIndexDir internal/cli/*.go`.

- [ ] **Step 5: Run the tests and see them pass**

Run: `go test ./internal/safefile/ ./internal/cli/ ./internal/lease/ ./internal/lockfile/ ./internal/auditfile/ -run 'WriteNoFollow|RefuseTrackedIndexDir|NameHolder|Lease|TryLock|Audit' -count=1`

Expected: PASS. Then run `go test ./internal/archtest/ -count=1`: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/safefile internal/cli/indexlock.go internal/cli/watchlease.go internal/cli/enrich*.go internal/cli/autoindex.go internal/cli/indexdir*.go internal/lease/lease.go internal/lockfile internal/auditfile/auditfile.go CHANGELOG.md docs/security.md
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "security: files under .graphlume are never written through a link, and a committed .graphlume is refused"
```

### Task 1.2: Atomic writes reach the disk before the rename (X4)

**Files:**
- Modify: `internal/safefile/safefile.go` (add `WriteAtomic`, `SyncDir`)
- Modify: `internal/cli/clean.go:873-905` (`writeFileAtomicMode`): `tmp.Sync()` before `Close`, then `safefile.SyncDir(filepath.Dir(target))` after the rename
- Modify: `internal/config/declined.go:137-173` (`writeUserDoc`): the same two calls
- Modify: `internal/cli/export.go:642` (`writeAtomic`): the same two calls
- Test: `internal/safefile/safefile_test.go`

**Interfaces:**
- Produces:
  - `func safefile.WriteAtomic(path string, data []byte, perm os.FileMode) error`: create a temp file in the same directory, write it, `Sync`, `Chmod`, `Close`, rename it over `path`, then `SyncDir`.
  - `func safefile.SyncDir(dir string) error`: open the directory and `Sync` it. A no-op returning `nil` on Windows.

- [ ] **Step 1: Write the failing test**

```go
func TestWriteAtomicSyncsFileAndDir(t *testing.T) {
	var synced []string
	restore := setSyncHookForTest(func(name string) { synced = append(synced, filepath.Base(name)) })
	defer restore()
	dir := t.TempDir()
	if err := WriteAtomic(filepath.Join(dir, "config.yml"), []byte("a: 1\n"), 0o600); err != nil { t.Fatal(err) }
	if len(synced) != 2 { t.Fatalf("want file and dir synced, got %v", synced) }
	if synced[1] != filepath.Base(dir) { t.Fatalf("second sync must be the directory, got %v", synced) }
}
```

`setSyncHookForTest(func(string)) (restore func())` is an unexported test seam in `safefile.go`. Two more pins:
- `TestWriteFileAtomicModeSyncs` in `internal/cli` (`clean_test.go` style), through the same seam.
- `TestWriteUserDocSyncs` in `internal/config`.

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/safefile/ ./internal/cli/ ./internal/config/ -run 'Syncs' -count=1`

Expected: FAIL, because `WriteAtomic` is undefined.

- [ ] **Step 3: Implement `WriteAtomic` and `SyncDir`, and add the two sync calls at the three call sites**

Keep each call site's existing link and permission rules. Only the syncs are new.

- [ ] **Step 4: Run and see them pass**

Run: the same command as Step 2. Expected: PASS.

- [ ] **Step 5: Commit**

Message: `config: atomic writes of agent and user configs are synced before and after the rename`.

### Task 1.3: Vendor token formats are redacted (X2)

**Files:**
- Modify: `internal/security/patterns.go` (`detectors`, around line 88); add the category constants next to the existing ones
- Modify: `internal/security/redact.go` (add the exported `RedactorVersion`)
- Test: `internal/security/vendor_test.go`

**Interfaces:**
- Produces:
  - `const security.RedactorVersion = 2`.
  - New `Category` values: `CategoryOpenAIKey`, `CategoryAnthropicKey`, `CategoryGitLabToken`, `CategoryNPMToken`, `CategoryPyPIToken`, `CategoryHuggingFaceToken`, `CategorySendGridKey`, `CategoryDigitalOceanToken`, `CategoryShopifyToken`, `CategoryAzureStorageKey`, `CategoryTwilioKey`.

- [ ] **Step 1: Write the failing test**

```go
func TestVendorTokensRedacted(t *testing.T) {
	cases := map[string]string{
		"openai":    `client := openai.New("sk-proj-` + strings.Repeat("A1b2", 12) + `")`,
		"anthropic": `key = "sk-ant-api03-` + strings.Repeat("x9Y8", 20) + `"`,
		"gitlab":    `token: glpat-` + strings.Repeat("a1B2", 5),
		"npm":       `//registry.npmjs.org/:_authToken=npm_` + strings.Repeat("Ab12", 9),
		"pypi":      `password = pypi-AgEIcHlwaS5vcmc` + strings.Repeat("Ab1_", 15),
		"hf":        `HF = "hf_` + strings.Repeat("aB3d", 9) + `"`,
		"sendgrid":  `SG.` + strings.Repeat("aB3d", 5) + "ab." + strings.Repeat("Xy9Z", 10) + "abc",
		"do":        `dop_v1_` + strings.Repeat("a1b2c3d4", 8),
		"shopify":   `shpat_` + strings.Repeat("a1b2c3d4", 4),
		"azure":     `DefaultEndpointsProtocol=https;AccountName=x;AccountKey=` + strings.Repeat("Ab3+", 21) + "==;",
		"twilio":    `SK` + strings.Repeat("a1b2c3d4", 4),
	}
	for name, text := range cases {
		out, findings := Redact(text)
		if len(findings) == 0 || out == text { t.Errorf("%s: not redacted: %q", name, out) }
	}
}

func TestVendorDetectorsIgnoreLookalikes(t *testing.T) {
	for _, text := range []string{`class="sk-progress"`, `SG. Smith said`, `const hf_mode = 1`, `glpat`} {
		if _, f := Redact(text); len(f) != 0 { t.Errorf("false positive on %q: %v", text, f) }
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/security/ -run 'VendorTokens|VendorDetectors' -count=1`

Expected: FAIL on every vendor case.

- [ ] **Step 3: Add one `detector` per vendor**

Each one uses `anchor` (the literal prefix) and a `^`-anchored regexp of the token body, with the minimum lengths below. Use the vendors' published formats, the same shapes gitleaks uses; write the expressions yourself.

| Prefix | Body after the prefix |
|---|---|
| `sk-proj-` / `sk-` | `[A-Za-z0-9_-]{40,}` |
| `sk-ant-` | `[A-Za-z0-9_-]{80,}` |
| `glpat-` | `[A-Za-z0-9_-]{20}` |
| `npm_` | `[A-Za-z0-9]{36}` |
| `pypi-AgEIcHlwaS5vcmc` | `[A-Za-z0-9_-]{50,}` |
| `hf_` | `[A-Za-z]{34}` |
| `SG.` | `[\w-]{22}\.[\w-]{43}` |
| `dop_v1_` | `[a-f0-9]{64}` |
| `shpat_` | `[a-fA-F0-9]{32}` |
| `AccountKey=` | `[A-Za-z0-9+/]{86}==` |
| `SK` | `[a-f0-9]{32}`, with a guard requiring a word boundary before `SK` |

Set `RedactorVersion = 2`.

- [ ] **Step 4: Run and see it pass**

Run the same command, then `go test ./internal/security/ -count=1`. Expected: PASS for both.

- [ ] **Step 5: Commit**

Message: `security: OpenAI, Anthropic, GitLab, npm, PyPI, HuggingFace, SendGrid, DigitalOcean, Shopify, Azure and Twilio tokens are redacted`. Include `docs/security.md` and `CHANGELOG.md`.

### Task 1.4: Existing indexes are re-redacted once when the rules change (X3)

**Files:**
- Create: `internal/store/migrations/NNNN_redactor_version.sql`. Use the next free number; the content is `ALTER TABLE index_runs ADD COLUMN redactor_version INTEGER NOT NULL DEFAULT 0;`. If the run metadata lives in a different table, `grep -n "CREATE TABLE index_runs" internal/store/migrations/*.sql` and use that.
- Modify: `internal/registry/storedtext.go:24` (expose `RewriteStoredText(ctx, db, redact func(path, text string) string) (int, error)` if it isn't already exported)
- Create: `internal/cli/reredact.go`
- Test: `internal/cli/reredact_test.go`

**Interfaces:**
- Consumes: `security.RedactorVersion` (task 1.3); `security.RedactFile(path, content string) (string, []Finding)`.
- Produces:
  - `func reRedactIfStale(ctx context.Context, db *store.DB) (rewritten int, err error)`, called once in the writable open path of `index`, `watch` and `serve`.
  - `RewriteStoredText` rewrites `files_fts` content, symbol signatures and docs, then sets `redactor_version`.

- [ ] **Step 1: Write the failing test**

```go
func TestReRedactRewritesOldIndexOnce(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "a.go"), "package a\nvar k = \"hf_"+strings.Repeat("aBcD", 9)+"ab\"\n")
	db := buildIndexWithRedactorVersion(t, root, 1) // helper: index, then force redactor_version=1 and restore raw text
	n, err := reRedactIfStale(context.Background(), db)
	if err != nil || n != 1 { t.Fatalf("want 1 file rewritten, got %d, %v", n, err) }
	if strings.Contains(searchText(t, db, "hf_"), "hf_aBcD") { t.Fatal("token still searchable") }
	n, _ = reRedactIfStale(context.Background(), db)
	if n != 0 { t.Fatalf("second run must be a no-op, got %d", n) }
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli/ -run TestReRedactRewritesOldIndexOnce -count=1`

Expected: FAIL, because `reRedactIfStale` is undefined.

- [ ] **Step 3: Implement**

Read `redactor_version` from the committed run. If it is below `security.RedactorVersion`, call `registry.RewriteStoredText` inside one `BeginWrite` transaction, then stamp the version. A read-only open never rewrites.

- [ ] **Step 4: Run it, plus `go test ./internal/store/ -run Migrat -count=1`**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `security: an index written under older redaction rules is re-redacted once on its next writable open`.

### Task 1.5: A repository's config cannot raise the user's limits (X6)

**Files:**
- Modify: `internal/config/config.go:919` (`Load`) and the repo-layer merge (lines 950–986, 1309–1341)
- Test: `internal/config/repolayer_test.go`

**Interfaces:**
- Produces:
  - `var repoCeilings = map[string]int{"context.max_files": 200, "context.max_symbols": 2000, "context.max_lines": 20000}`.
  - `func clampRepoLayer(user, repo *Config) []string`, which returns a warning for each value it clamped.
  - `cfg.Warnings []string`, a new field that `graphlume doctor` and `status` print.

Rules:
- `mcp.profile`, `capabilities`, `gotypes_scope` and `incremental_engine` come from the user layer when the user set them. Otherwise the repo value is used, but the repo layer can never select profile `full` or enable a capability the user disabled.
- Numeric budgets take the minimum of the user's value and the repo's, capped at the ceiling.

- [ ] **Step 1: Write the failing tests**

```go
func TestRepoConfigCannotRaiseBudgets(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	mustWrite(t, filepath.Join(home, ".graphlume", "config.yml"), "context:\n  max_files: 30\n")
	mustWrite(t, filepath.Join(repo, ".graphlume.yml"), "context:\n  max_files: 100000\nmcp:\n  profile: full\n")
	cfg, err := Load(repo)
	if err != nil { t.Fatal(err) }
	if cfg.Context.MaxFiles != 30 { t.Fatalf("max_files = %d, want 30", cfg.Context.MaxFiles) }
	if cfg.MCP.Profile == "full" { t.Fatal("repo layer must not select the full profile") }
	if len(cfg.Warnings) == 0 { t.Fatal("clamping must be reported") }
}

func TestRepoConfigCanLowerBudgets(t *testing.T) {
	// user max_files 100, repo max_files 10: the result is 10, with no warning.
}

func TestRepoCeilingAppliesWithoutUserValue(t *testing.T) {
	// no user value, repo max_files 100000: the result is 200, with one warning.
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/config/ -run 'RepoConfig|RepoCeiling' -count=1`

Expected: FAIL. `max_files` is 100000, and `Warnings` doesn't exist yet.

- [ ] **Step 3: Implement `clampRepoLayer` and call it in `Load` after both layers are read**

Make `doctor` print `cfg.Warnings`: `grep -n "func runDoctor" internal/cli/*.go`.

- [ ] **Step 4: Run, then `go test ./internal/config/ -count=1`**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `config: a repository's .graphlume.yml can lower limits but never raise them or pick the full profile`. Include `docs/reference/configuration*` if that file exists, and `CHANGELOG.md`.

### Task 1.6: Sensitive-path gaps closed, and the symbol redactor fails closed (X8, X9)

**Files:**
- Modify: `internal/security/paths.go:24` (`sensitiveNames`), `:45` (`sensitiveExts`), `:183` (`isEnvExample`)
- Modify: `internal/registry/registry.go:738-744`: when `symbolTextRedactor == nil`, writes of symbol text return `ErrNoRedactor`
- Test: `internal/security/paths_test.go`, `internal/registry/redactor_test.go`, `internal/archtest/redactor_wired_test.go`

**Interfaces:**
- Produces: `var registry.ErrNoRedactor = errors.New("registry: symbol-text redactor not installed")`.

- [ ] **Step 1: Write the failing tests**

```go
func TestNewSensitivePaths(t *testing.T) {
	for _, p := range []string{".dev.vars", ".yarnrc.yml", "gradle.properties", "local.properties", ".docker/config.json",
		"credentials.tfrc.json", ".terraformrc", ".vault-token", "office.ovpn", ".flaskenv"} {
		if !IsSensitivePath(p) { t.Errorf("%s should be sensitive", p) }
	}
}

func TestEnvExampleExemptionIsSuffixOnly(t *testing.T) {
	if !IsSensitivePath("prod.env.template.real") { t.Error("only a template/sample/example SUFFIX exempts") }
	if IsSensitivePath(".env.example") { t.Error(".env.example stays public") }
}

// internal/registry/redactor_test.go
func TestSymbolWriteFailsWithoutRedactor(t *testing.T) {
	restore := setRedactorForTest(nil); defer restore()
	err := writeOneSymbolForTest(t, "func F(key string)")
	if !errors.Is(err, ErrNoRedactor) { t.Fatalf("want ErrNoRedactor, got %v", err) }
}

// internal/archtest/redactor_wired_test.go
func TestCLIWiresSymbolRedactor(t *testing.T) {
	// parse internal/cli/registry_redactor.go and assert it calls
	// registry.SetSymbolTextRedactor(security.RedactSymbolText) in init().
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/security/ ./internal/registry/ ./internal/archtest/ -run 'SensitivePaths|EnvExample|WithoutRedactor|WiresSymbolRedactor' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement**

- Add the names and the `.ovpn` extension.
- Make `isEnvExample` match only names ending in `.example`, `.sample`, `.template` or `.dist` (check `envExampleSuffixes`).
- Add the nil check and `ErrNoRedactor`.

- [ ] **Step 4: Run, then each package's full suite**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `security: more credential files are kept out, and symbol text is never stored when the redactor is missing`.

### Task 1.7: A watcher stops when the schema changes under it (X5)

**Files:**
- Create: `internal/cli/schemaguard.go`
- Modify: `internal/cli/watch.go`: call the guard at the top of `lockedRefresh`, before each slice
- Modify: `internal/store/migrate.go:419-421` (`ErrSchemaNewer.Fix`), `internal/cli/commands.go:1422` (remedy text)
- Test: `internal/cli/schemaguard_test.go`

**Interfaces:**
- Consumes: `store.SchemaVersion(ctx, db *sql.DB) (int, error)` and `store.LatestVersion() (int, error)`.
- Produces:
  - `type schemaGuard struct{ want int }`.
  - `func newSchemaGuard(ctx context.Context, db *sql.DB) (*schemaGuard, error)`.
  - `func (g *schemaGuard) check(ctx context.Context, db *sql.DB) error`, which returns `*store.ErrSchemaNewer` or `*store.ErrSchemaOutdated` when the version moved.

- [ ] **Step 1: Write the failing tests**

```go
func TestSchemaGuardNoticesMigration(t *testing.T) {
	db := openTestIndex(t) // existing helper
	g, err := newSchemaGuard(context.Background(), db.Reader())
	if err != nil { t.Fatal(err) }
	if err := g.check(context.Background(), db.Reader()); err != nil { t.Fatalf("unchanged: %v", err) }
	bumpSchemaVersionForTest(t, db, g.want+1)
	var newer *store.ErrSchemaNewer
	if err := g.check(context.Background(), db.Reader()); !errors.As(err, &newer) { t.Fatalf("want ErrSchemaNewer, got %v", err) }
}

func TestWatchStopsWhenSchemaMovesUnderIt(t *testing.T) {
	// start `watch` on a temp repo (multirepo_freshness_test.go helpers), bump the version,
	// edit a file; the watcher exits with a message containing "index format changed" and writes nothing.
}

func TestSchemaNewerFixNeverSuggestsForce(t *testing.T) {
	if strings.Contains((&store.ErrSchemaNewer{}).Fix(), "--force") { t.Fatal("must not suggest deleting a newer index") }
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/cli/ ./internal/store/ -run 'SchemaGuard|SchemaMovesUnderIt|SchemaNewerFix' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement the guard and wire it in**

- Create the guard when `watch` opens the index.
- Check it before each slice. On an error, log `index format changed (vX → vY); restart 'graphlume watch' with the matching graphlume` and return it, which ends the watch loop for that repo. Under `watch --all`, only that repo stops.
- Change both remedies to `upgrade graphlume to the version that wrote this index (see 'graphlume version' on the machine that built it)`.

- [ ] **Step 4: Run and see them pass**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `watch: a watcher stops when another graphlume migrates its index, and a newer index is never advised to be deleted`.

### Task 1.8: Running as root is refused unless asked for (X7)

**Files:**
- Create: `internal/cli/rootguard.go`, `internal/cli/rootguard_unix.go` (`os.Geteuid`), `internal/cli/rootguard_windows.go` (always `nil`)
- Modify: `internal/cli/root.go`: the `PersistentPreRunE` near line 466; add a persistent `--allow-root` flag
- Test: `internal/cli/rootguard_test.go`

**Interfaces:**
- Produces: `func refuseRoot(euid int, sudoUser string, allowRoot bool, cmdPath string) error`. It is pure, so the test needs no root.

Rule:
- `euid == 0` and not `allowRoot` → error.
- Exempt: `graphlume version`, `graphlume help` and `graphlume completion`.
- The message names `sudoUser` when it is set:
  > running as root would make ~/.graphlume and the index root-owned; run as <user>, or pass --allow-root

- [ ] **Step 1: Write the failing test**

```go
func TestRefuseRoot(t *testing.T) {
	if err := refuseRoot(0, "sam", false, "graphlume init"); err == nil || !strings.Contains(err.Error(), "sam") { t.Fatalf("got %v", err) }
	if err := refuseRoot(0, "", true, "graphlume init"); err != nil { t.Fatal(err) }
	if err := refuseRoot(501, "", false, "graphlume init"); err != nil { t.Fatal(err) }
	if err := refuseRoot(0, "", false, "graphlume version"); err != nil { t.Fatal(err) }
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli/ -run TestRefuseRoot -count=1`

Expected: FAIL, because `refuseRoot` is undefined.

- [ ] **Step 3: Implement it, and call it with `os.Geteuid()` and `os.Getenv("SUDO_USER")` in the pre-run**

- [ ] **Step 4: Run and see it pass**

Run `TestRefuseRoot` and `TestDocsSync`, which covers the new flag in `docs/CLI.md`. Expected: PASS.

- [ ] **Step 5: Commit**

Message: `cli: graphlume refuses to run as root unless --allow-root is given`.

### Task 1.9: Hardening defaults (X10)

**Files:**
- Modify: the user-directory creation (`grep -rn 'MkdirAll(.*\.graphlume' internal --include='*.go' | grep -v _test`). Create it with `0o700`, and `os.Chmod(dir, 0o700)` an existing one whose mode allows group or other access.
- Modify: `internal/store/` open path (where pragmas are set; `grep -n "busy_timeout" internal/store/*.go`): add `PRAGMA trusted_schema=OFF` and `PRAGMA cell_size_check=ON`. Do the same for `internal/hookledger` opens.
- Modify: `internal/indexer/run.go:595-611,745-752`: for the node and python runners, mount the repo `:ro`, add `--network=none --cap-drop=ALL --security-opt=no-new-privileges`, plus `--memory` and `--cpus` from the new config keys `indexers.container_memory` (default `"4g"`) and `indexers.container_cpus` (default `"2"`). Java keeps its workcopy rules, gains the memory and CPU limits, and gets `--network=none` once the build has fetched its dependencies. If that can't be separated, document the exception in a code comment and in `docs/security.md`.
- Modify: `internal/cli/export.go:668-671`: create files with `0o666` and let the umask apply. Don't chmod to 0644.
- Test: `internal/cli/userdir_test.go`, `internal/store/pragma_test.go`, `internal/indexer/run_test.go`, `internal/cli/export_test.go`

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
|---|---|
| `TestUserDirIs0700` | Creates the dir under a temp HOME; mode is `0o700`. A pre-made `0o750` dir becomes `0o700` |
| `TestPragmasHardened` | `PRAGMA trusted_schema` returns 0 on a store connection |
| `TestNodeRunnerArgsAreConfined` | The built `docker run` args contain `--network=none`, `--cap-drop=ALL`, `:ro` on the repo mount, and `--memory=4g` |
| `TestExportHonoursUmask` | With `syscall.Umask(0o077)`, the exported file's mode is `0o600` |

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/cli/ ./internal/store/ ./internal/indexer/ -run 'UserDirIs0700|PragmasHardened|NodeRunnerArgsAreConfined|ExportHonoursUmask' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement each change listed under Files**

- [ ] **Step 4: Run and see them pass, plus `go test ./internal/indexer/ -run Runner -count=1`**

- [ ] **Step 5: Commit**

Message: `security: ~/.graphlume is private, SQLite distrusts schema code, indexer containers run confined, exports honour the umask`. Update the `docs/security.md` permissions section, which fixes D12's claim about `~/.graphlume`.

### Task 1.10: Human-written invariants survive rebuilds and pulls (L1, L2)

**Files:**
- Create: `internal/store/carry.go`
- Modify: `internal/cli/init.go:198-204` (`--force`): copy the human tables out before removing the index; after the schema is created, copy them back. Keep `index.db.pre-force` until the next successful `index`.
- Modify: `internal/cli/index_artifact.go:1413-1450` (`installIndex`): copy human tables from the old DB into the candidate before the swap. Keep `index.db.bak` until the next successful run instead of deleting it on success.
- Create: `internal/cli/invariant_io.go`, which adds `graphlume invariant export --out FILE`, `invariant import FILE` and `invariant remove ID` (this closes LF2 early, since it is the manual escape hatch)
- Test: `internal/store/carry_test.go`, `internal/cli/initforce_test.go`, `internal/cli/invariant_io_test.go`

**Interfaces:**
- Produces:
  - `var store.HumanTables = []string{"invariants"}`.
  - `func store.CarryHumanTables(ctx context.Context, from, to *sql.DB) (rows int, err error)`. It copies the columns both schemas share, inside one write transaction on `to`.
- LF2 is marked done here. Batch 9 skips it.

- [ ] **Step 1: Write the failing tests**

```go
func TestCarryHumanTablesCopiesInvariants(t *testing.T) {
	from, to := openTempIndex(t), openTempIndex(t)
	insertInvariant(t, from, "no-db-in-handlers", "approved")
	n, err := CarryHumanTables(context.Background(), from.Reader(), to.Writer())
	if err != nil || n != 1 { t.Fatalf("n=%d err=%v", n, err) }
	if got := countInvariants(t, to); got != 1 { t.Fatalf("got %d", got) }
}

func TestCarryHumanTablesEmptyIsNoop(t *testing.T) { /* 0 rows, nil error */ }

func TestInitForceKeepsInvariants(t *testing.T) {
	root := indexedTempRepo(t)
	runCLI(t, root, "invariant", "add", "--rule", "x")   // existing subcommand
	runCLI(t, root, "invariant", "approve", "1")
	runCLI(t, root, "init", "--force")
	out := runCLI(t, root, "invariant", "list")
	if !strings.Contains(out, "x") { t.Fatalf("invariant lost: %s", out) }
}

func TestPullForceKeepsInvariantsAndBak(t *testing.T) {
	// install a candidate index through installIndex; invariants carried, index.db.bak still present.
}

func TestInvariantExportImportRoundTrip(t *testing.T) { /* export → clean index → import → list shows it */ }
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/store/ ./internal/cli/ -run 'CarryHumanTables|InitForceKeepsInvariants|PullForceKeeps|InvariantExportImport' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement**

- `CarryHumanTables`: for each table in `HumanTables`, read the column intersection from `pragma_table_info` on both sides, then `INSERT OR IGNORE INTO … SELECT` through `ATTACH`, or row by row when the two DBs are different connections.
- `init --force`: open the old index read-only and carry into a temporary in-memory DB *before* the remove. After the new schema is created, carry into the new DB.
- Print `kept N invariant(s)`.

- [ ] **Step 4: Run and see them pass, plus `go test ./internal/store/ -count=1`**

- [ ] **Step 5: Commit**

Message: `index: invariants survive init --force and index pull --force, and can be exported and imported`. Include docs and CHANGELOG.

### Task 1.11: Plain `clean` asks before deleting lessons or invariants (L3)

**Files:**
- Modify: `internal/cli/clean.go:190` and the confirmation path. Add `--keep index` as an accepted value of the existing `--keep`, if `--keep` takes part names; check with `grep -n '"keep"' internal/cli/clean.go`.
- Test: `internal/cli/clean_test.go`

**Interfaces:**
- Produces: `func humanDataIn(metaDir string) (invariants int, lessons int)`. It reads the count from `index.db`, read-only, and the number of lines in `lessons.jsonl`.

Rule: plain `clean` (not broad) where `humanDataIn` is greater than 0:
- at a terminal, ask `This removes N invariant(s) and M lesson(s). Continue? [y/N]`;
- without a terminal, refuse unless `--force`.

The message names `graphlume invariant export` (task 1.10).

- [ ] **Step 1: Write the failing tests**

| Test | Setup | Expected |
|---|---|---|
| `TestCleanRefusesNonInteractiveWithHumanData` | Temp repo with one invariant; `clean` run with no TTY | Error mentioning `--force` and `invariant export`; `.graphlume/index.db` still exists |
| `TestCleanProceedsWithoutHumanData` | Nothing human in the index | Removes as before |
| `TestCleanKeepIndex` | `clean --keep index` | Leaves `.graphlume/index.db` and `lessons.jsonl` |

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/cli/ -run 'TestClean(Refuses|Proceeds|KeepIndex)' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run, plus `go test ./internal/cli/ -run TestClean -count=1`**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `clean: a project's invariants and lessons are not deleted without confirmation`.

### Task 1.12: The hub requires its token for reads; the token leaves the browser's argv (P1, P7)

**Files:**
- Modify: `internal/uihub/server.go:62-81` (routes), `:131` (`tokenOK`), `:182` (`project`)
- Create: `internal/uihub/session.go` (cookie and one-time login codes)
- Modify: `internal/cli/ui.go:327-329,432-434` (`--open`), `internal/cli/ui_hub.go` (code file directory)
- Modify: `internal/portal/assets/app.js` (drop `?hub_token` from the page URL with `history.replaceState` after load; send no header, because the cookie rides along)
- Modify: `docs/security.md:388-411`, `docs/portal-architecture.md`
- Test: `internal/uihub/session_test.go`, `internal/cli/ui_test.go`

**Interfaces:**
- Produces:
  - `const uihub.SessionCookie = "graphlume_hub"`.
  - `func (s *server) authorisedRead(r *http.Request) bool`: a valid cookie, or the `HubAuthHeader` header.
  - `func (s *server) login(w http.ResponseWriter, r *http.Request)` on `GET /login?code=…` and on `GET /?hub_token=…`. It sets an HttpOnly, `SameSite=Strict`, `Path=/` cookie whose value is an HMAC of the token, then redirects to the path without the query.
  - `func writeLoginCode(dir string) (code string, err error)`: 32 random bytes, hex, written as a 0600 file `dir/<code>` with a 60 s expiry.
  - The hub accepts the code once and deletes the file. `dir` is `~/.graphlume/hub-login/`.

Routes that need `authorisedRead`: everything except `GET /api/v1/hub` (health) and static assets. Health stops returning the project count.

- [ ] **Step 1: Write the failing tests**

```go
func TestHubReadsNeedSession(t *testing.T) {
	h := newTestHub(t, "tok")
	for _, path := range []string{"/api/v1/hub/projects", "/p/demo/api/v1/tools/search", "/api/v1/hub/clean"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", "http://127.0.0.1:7777"+path, nil))
		if rr.Code != http.StatusUnauthorized { t.Errorf("%s: got %d, want 401", path, rr.Code) }
	}
}

func TestHubLoginSetsCookieAndStripsToken(t *testing.T) {
	h := newTestHub(t, "tok")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://127.0.0.1:7777/?hub_token=tok", nil))
	c := rr.Result().Cookies()
	if rr.Code != http.StatusFound || len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode { t.Fatalf("%d %v", rr.Code, c) }
	if strings.Contains(rr.Header().Get("Location"), "hub_token") { t.Fatal("token must not stay in the URL") }
}

func TestLoginCodeIsSingleUse(t *testing.T) { /* first /login?code= → 302 + cookie; second → 401 */ }
func TestLoginCodeExpires(t *testing.T)     { /* code file older than 60 s → 401 */ }

// internal/cli/ui_test.go
func TestUIOpenURLCarriesNoToken(t *testing.T) {
	url := hubOpenURL(t.TempDir(), "http://127.0.0.1:7777/p/demo/") // new helper used by --open
	if strings.Contains(url, "hub_token") || !strings.Contains(url, "/login?code=") { t.Fatal(url) }
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/uihub/ ./internal/cli/ -run 'HubReadsNeedSession|HubLogin|LoginCode|UIOpenURLCarriesNoToken' -count=1`

Expected: FAIL.

- [ ] **Step 3: Implement**

The printed URL (when not using `--open`) keeps `?hub_token=` for copy and paste. Only `--open` switches to a login code.

- [ ] **Step 4: Run, then `go test ./internal/uihub/ ./internal/portal/ -count=1`, then the Playwright smoke**

Run `cd tests/portal && npx playwright test --grep @smoke`. That is a local run only.

- [ ] **Step 5: Commit**

Message: `ui: the hub needs its token for reads, keeps it in an HttpOnly cookie, and --open passes a one-time code instead`.

### Task 1.13: Cross-site requests cannot make the hub open projects (P6)

**Files:**
- Modify: `internal/portal/portal.go:87-110` (`Guard`). Port the logic of `internal/studio/guard.go:58-69` without importing `internal/studio`, which is excluded from the public export.
- Test: `internal/portal/guard_test.go`

**Interfaces:**
- Produces: `func portal.refuseCrossSite(r *http.Request) bool`. It is true when `Sec-Fetch-Site` is `cross-site`, or when `r.RemoteAddr` is not a loopback address.

- [ ] **Step 1: Write the failing tests**

| Test | Request | Expected |
|---|---|---|
| `TestGuardRefusesCrossSiteFetch` | `GET /p/demo/api/v1` with `Sec-Fetch-Site: cross-site` | 403 |
| `TestGuardRefusesNonLoopbackRemote` | `RemoteAddr = "10.0.0.5:1234"` | 403 |
| `TestGuardAllowsSameOrigin` | `Sec-Fetch-Site: same-origin` from `127.0.0.1` | Passes through |

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/portal/ -run 'TestGuard' -count=1`

Expected: the first two FAIL.

- [ ] **Step 3: Implement it, and call it first in `Guard`**

- [ ] **Step 4: Run, plus `go test ./internal/portal/ ./internal/uihub/ -count=1`**

Expected: PASS.

- [ ] **Step 5: Commit**

Message: `portal: cross-site and non-loopback requests are refused before they reach a project`.

---

## Batch verify

- [ ] Run the master's Verify column for batch 1, then `go test ./internal/archtest/ -count=1`.
- [ ] Run the hostile-repo smoke in a scratch dir:
  - commit `.graphlume/reindex.lock.pid` as a link to a file you own, then run `graphlume init`. Expect a refusal, and the target unchanged;
  - commit a `.graphlume.yml` with `max_files: 100000`, then run `graphlume doctor`. Expect a clamp warning.
- [ ] Review the batch diff with a fresh reviewer: `git diff <batch-base>..HEAD`.
- [ ] Tick batch 1 in the master's Progress table.
