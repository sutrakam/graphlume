# W7: Supply Chain, Release and Launch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make what GraphLume ships provable and its launch claims checkable:
- pulled CI proof is attested where GitHub allows it, and every answer says where its compiler proof came from;
- installers verify signatures;
- the licence inventory describes the binaries;
- the default binary drops the unreachable OTLP/gRPC code;
- outside contributions have a DCO path through the mirror;
- the registry entry, Winget and the zero-egress claim are each checked by CI;
- the launch docs claim only what is true.

**Architecture:**
- Most tasks are small and independent: Go tests that read repository files (the `internal/cli/installers_test.go` style), shell or YAML edits to `release.yml`/`ci.yml`/`weekly.yml`, and docs.
- The Go changes:
  - a leaf package, `internal/proofsource`, which records where pulled proof came from;
  - `internal/cli/attestation.go`, which wraps `gh attestation verify`;
  - an inventory of linked modules in `internal/cli/thirdparty.go`, plus a gate;
  - a reversed build tag in `internal/observe`;
  - a mirror-import helper in `scripts/importpr`.
- Nothing here changes the index schema, the write path or resolution.

**Tech Stack:**
- Go 1.26.11;
- GitHub Actions, using `actions/attest@v4` (v4.2.2 checked 2026-12-02), `actions/upload-artifact@v7` and `sigstore/cosign-installer@881c63bd…` (v4.1.4, already pinned in release.yml);
- `gh` ≥ 2.67 (flags checked against gh 2.97.0 `--help`);
- cosign 3;
- Komac v2.17.2;
- go-licenses v2.0.1;
- ORAS v1.4.0;
- `debug/buildinfo`.

**Workstream rules (from the master plan, repeated):**
- Never push, tag, release or publish, never open external PRs, and never submit to winget-pkgs. Steps marked **MAINTAINER ACTION** are skipped and reported.
- Release workflow edits are code changes only: nothing is run on GitHub.
- Everything after v1.0.0 ships as **v1.1.0**; there is no v1.0.1.
- Commits use the repository default author. They carry no `Co-Authored-By` and no AI attribution.

---

## Corrections to the review (found while reading the code, 2026-12-02)

1. **"Tag edges `compiler-pulled`" cannot be done per edge without a schema change.**
   - `edges` has `CHECK (confidence <> 'exact' OR source = 'compiler')` (`internal/store/migrations/0001_schema.sql:205`). A new `source` value would make every pulled exact edge violate it.
   - A new column is a migration, and W2/W3/W5 own the schema.
   - This plan records provenance **per pull** in `.graphlume/proof-source.json` (Task 8). It surfaces that record in MCP `provenance`, in SARIF run properties and in `verify --local-proof-only` (Task 12).
   - Per-edge provenance is left to a later schema migration owned by W5. That task should add a `proof_origin` column to `compiler_coverage`, which is keyed per file and so fits.
2. **The OTLP exporter is unreachable in the shipped binary.**
   - `observe.Init` has no caller outside `internal/observe/telemetry_test.go` (grep), and `docs/security.md:322-329` already says so.
   - The ~10 MB of gRPC is linked only because the package imports it. Measured on darwin/arm64, `-s -w`, today: 78,375,072 B by default against 68,041,248 B with `-tags graphlume_nootlp`, and 67 against 58 linked modules.
   - So the build tag removes dead weight and no user-visible behaviour (Task 4). The egress inventory lists OTLP as "not reachable" rather than "opt-in" (Task 15).
3. **A `graphlume_nootlp` tag already exists** (`internal/observe/exporter_otlp.go:1`). Task 4 inverts it to an opt-in `otel` tag and keeps `graphlume_nootlp` as an override that still wins.
4. **The first-run "no index yet" answer already exists.**
   - `internal/cli/serve_noindex.go`: a server launched over a pipe with no index lists its tools and answers every call with the commands to run.
   - What is wrong is the `server.json` OCI argument description ("It must already hold an index"). Task 18 fixes the text only.
5. **GraphLume ships no JDK image.** Its own image is `FROM scratch` with the static binary and Alpine's CA bundle (`Dockerfile`).
   - The JDK (GPLv2+CE) is in `sourcegraph/scip-java`, pulled by digest on the user's machine (`internal/indexer/provision.go:292`). GraphLume does not redistribute it.
   - The per-image notice therefore covers the CA bundle (MPL-2.0) and says what is *not* in the image (Task 3).
6. **`index pull` and `scip pull` ignore `GRAPHLUME_OFFLINE` and `allow_network_downloads: false`.**
   - `security.Restrictions` documents that the restriction covers "every other fetch" (`internal/security/restrict.go:43-46`).
   - Neither pull command checks it (grep of `index_artifact.go` and `scip_pull.go`). This is a live egress gap; Task 13 fixes it.
7. **The release `release` job restores the Go build cache** (`.github/workflows/release.yml:78`, `cache: true`). SLSA Build L3 forbids a cache that can change output. Today's pipeline is L2, as the review says, and the L3 task (Task 24) must set `cache: false`.
8. **`actions/attest@v4` documents a third permission.** Its README lists `id-token: write`, `attestations: write` and `artifact-metadata: write`. The third is needed only for the storage record, which needs `push-to-registry` (attest `action.yml`). For a non-registry subject, the first two are enough. Task 7 grants only those two.
9. **`upload-artifact`'s `artifact-digest` output is bare hex** (`src/shared/upload-artifact.ts:22`; its test expects `'facefeed'`). `actions/attest` needs `sha256:<hex>`, so the Action prefixes it.
10. **CI is dispatch-only, not "on push to main"** (`.github/workflows/ci.yml:6-16`). The zero-egress gate becomes a job in that dispatch chain and a step in the release `verify` job (Task 14).
11. **The linked-module set can be computed without building.**
    - `go list -deps -f '{{with .Module}}…' ./cmd/graphlume` with the target's `GOOS/GOARCH/CGO_ENABLED` gives exactly `go version -m`'s `dep` lines (checked: 67 = 67, identical, darwin/arm64).
    - The union across the five pure-Go targets is 69 modules, and the two cgo builds add 6 MIT tree-sitter modules.
    - Every linked licence today is on the allowlist. The one MPL-2.0 is `cyphar/filepath-securejoin`, whose expression is `BSD-3-Clause AND MPL-2.0`.
12. **The mirror's reverse rewrite cannot be a plain `sed` over a patch.**
    - `publish.sh:65-68` maps two private spellings onto one public one, so the mapping is not invertible.
    - It then runs gofmt, which re-sorts import blocks: `satyendrakumarsingh` < `spf13` < `sutrakam`. Import hunks therefore have different context lines in private.
    - Task 17 applies the PR to an export with `git am -3 -s`, then ports each changed file back to private by line alignment, and proves the result by re-exporting.

## Maintainer decisions this plan depends on

| # | Decision | Default planned | Blocks |
|---|---|---|---|
| D4 | `internal/observe`: (A) build-tag OTLP out of the default binary with `-tags otel`, or (B) keep it compiled in, off by default, with content-free attributes (today's state) | **(A)**: it is dead code in release builds (correction 2) | Task 4 |
| D5 | DCO inbound path through `scripts/import-pr.sh`; contributor commits keep their own author | adopt | Tasks 16, 17 |
| D6 | First Winget submission, by hand, in the maintainer's name | manual, after v1.1.0 | Task 19 |
| D7 | Pulled-proof attestation: `auto` by default, `required` opt-in | adopt | Tasks 9-11 |
| D8 | No competitor matrix at launch | adopt | Task 21 |
| D9 | Security fix-time target (30 days for high/critical is the proposal) | 30 days | Task 21 |
| D10 | Move to SLSA Build L3 via a reusable workflow (post-launch) | not before v1.1.0 ships | Task 24 |

**MAINTAINER DECISION D4, option B (not planned as code).**
- If B is chosen, skip Task 4.
- In its place, add one line to `docs/security.md` § "Telemetry is off by default": "OTLP stays compiled in; it has no caller and no configuration path".
- Keep the `graphlume_nootlp` tag as it is.

---

## File map

| File | Tasks | Change |
|---|---|---|
| `internal/cli/thirdparty.go` | 1, 2 | inventory from linked modules per release target; `--gate`, `--binary` |
| `internal/cli/thirdparty_gate.go` (new) | 2 | allowlist, MPL source offers, buildinfo cross-check |
| `internal/cli/thirdparty_test.go`, `thirdparty_gate_test.go` (new) | 1, 2 | tests |
| `THIRD_PARTY.md` | 1, 2 | regenerated |
| `IMAGE_NOTICE` (new), `Dockerfile` | 3 | container image notice |
| `.github/workflows/release.yml` | 3, 14, 18, 19, 24 | licence gate, THIRD_PARTY in archives, zero-egress in verify, server.json check, Winget job, (L3) |
| `.github/workflows/ci.yml` | 4, 14 | `go vet -tags otel`; zero-egress job |
| `.github/workflows/weekly.yml` | 20, 22 | snapshot transport recipe; published-release verification |
| `.github/workflows/dco.yml` (new) | 16 | DCO check |
| `internal/observe/exporter_otlp.go`, `exporter_otlp_disabled.go`, `buildtag_test.go` (new) | 4 | `otel` opt-in tag |
| `docs/troubleshooting.md`, `docs/development.md`, `scripts/ci-local.sh` | 4 | tag docs, vet |
| `install.sh`, `install.ps1`, `internal/cli/installers_test.go` | 5, 6 | provenance verification |
| `action.yml`, `internal/cli/action_test.go`, `docs/operations/ci-cd-gates.md` | 7 | attest uploads; `verify-provenance` input |
| `internal/proofsource/` (new) | 8 | proof-source record |
| `internal/cli/attestation.go`, `attestation_test.go` (new) | 9 | `gh attestation verify` wrapper |
| `internal/cli/index_artifact.go`, `index_artifact_test.go` | 10, 13 | attestation and record on `index pull`; restriction check |
| `internal/cli/scip_pull.go`, `scip_pull_test.go`, `snapshot.go`, `snapshot_test.go` | 11, 13 | same for `scip pull`; record on `snapshot pull` |
| `internal/mcp/provenance.go`, `server.go`, `framing.go`, `proofsource_test.go` (new) | 12 | `proof_source` in answers |
| `internal/report/sarif.go`, `sarif_test.go`, `internal/cli/report.go`, `verify.go`, `verify_proof_test.go` (new) | 12 | SARIF run property; `verify --local-proof-only` |
| `scripts/verify-zero-egress.sh` | 14 | strace connect logging, negative control |
| `docs/operations/egress.md` (new), `.github/SECURITY.md`, `README.md`, `internal/cli/egress_doc_test.go` (new) | 15 | egress inventory |
| `.github/CONTRIBUTING.md`, `internal/cli/dco_test.go` (new) | 16 | DCO |
| `scripts/importpr/` (new), `scripts/import-pr.sh` (new), `scripts/publish-exclude.txt` | 17 | mirror import |
| `server.json`, `packaging/mcpb/manifest.json`, `scripts/release/update-manifests.sh`, `internal/cli/server_json_test.go` (new) | 18 | 1.1.0 template, npm entry, version check |
| `docs/operations/distribution.md`, `docs/operations/release-checklist.md` | 19 | Winget procedure |
| `docs/how-to/moving-snapshots.md` (new) | 20 | S3 / ORAS / GitLab recipes |
| `AUTHORS` (new), `TRADEMARKS.md` (new), `README.md`, `.github/SECURITY.md`, `internal/cli/docs_claims_test.go` (new) | 21 | positioning, response target, claims lint |
| `scripts/release/verify-published.sh` (new) | 22 | runs the documented verify commands |
| `docs/design/mcp-oauth-resource-server.md` (new) | 23 | deferred OAuth design |
| `.github/workflows/build-release.yml` (new) | 24 | L3 (later) |

## Dependency order

```
Task 1 → Task 2 → Task 3 → Task 14 → Task 18 → Task 19 → (Task 24, later)     [release.yml is edited in this order]
Task 4 → Task 14                                                                [ci.yml]
Task 5 → Task 6;  Task 5 → Task 7
W1 floor-check task → Task 13 → Task 10 → Task 11                               [index_artifact.go / scip_pull.go]
Task 8 → Task 10, Task 11, Task 12;   Task 9 → Task 10
W1 SECURITY.md task → Task 15 → Task 21;   W1 doc-claims task → Task 21
Task 4, Task 13 → Task 15
Task 16 → Task 17
Task 20 → Task 22                                                               [weekly.yml]
Task 23: independent
```

Tasks with no arrow between them, and with disjoint **Files**, may run in parallel worktrees.

---

## Task 1: THIRD_PARTY.md lists what the release binaries link, per target

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/thirdparty.go` (all);
  - `internal/cli/thirdparty_test.go:1-100`;
  - `.github/workflows/release.yml:113-178` (the `go build` lines).
- Do not touch: `internal/analyze/licenses/`, `.github/workflows/*`.
- Done when:
  - `go test ./internal/cli/ -run 'ThirdParty|Licenses|ShippedModules|ReleaseTargets' -count=1` passes;
  - `go run ./cmd/graphlume licenses --check` prints `THIRD_PARTY.md is current`.

**Files:**
- Modify: `internal/cli/thirdparty.go`
- Modify: `internal/cli/thirdparty_test.go`
- Regenerate: `THIRD_PARTY.md`

- [ ] **Step 1: Write the failing tests.** Append to `internal/cli/thirdparty_test.go`:

```go
// fakeGoDeps puts a go on PATH that answers `go list -m -json all` with the
// module graph and `go list -deps` with what a target links: example.com/a
// everywhere, example.com/b only on windows, example.com/ts only in the cgo
// build, and example.com/testonly in the graph but linked nowhere.
func fakeGoDeps(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake go is a shell script")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  "list -m -json all")
    printf '{"Path":"example.com/a","Version":"v1.0.0"}{"Path":"example.com/b","Version":"v2.0.0","Indirect":true}{"Path":"example.com/testonly","Version":"v0.1.0"}{"Path":"example.com/ts","Version":"v0.3.0"}' ;;
  *cgo_parser*)
    printf 'example.com/a v1.0.0\nexample.com/ts v0.3.0\n' ;;
  list\ -deps*)
    if [ "$GOOS" = windows ]; then printf 'example.com/a v1.0.0\nexample.com/b v2.0.0\n'; else printf 'example.com/a v1.0.0\n'; fi ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil { //nolint:gosec // test stand-in must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// THIRD_PARTY.md once listed the whole module graph (176 modules, 31 with an
// unknown licence) while the binary linked 67, so it claimed test-only
// modules were "compiled into the released binary". It now lists what each
// release target links, which is exactly what `go version -m` prints.
func TestShippedModulesComeFromTheBuildNotTheGraph(t *testing.T) {
	fakeGoDeps(t)
	mods, err := listShippedModules(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]moduleInfo{}
	for _, m := range mods {
		got[m.Path] = m
	}
	if _, ok := got["example.com/testonly"]; ok {
		t.Error("a module no target links is listed")
	}
	if a := got["example.com/a"]; targetsCell(a) != "all" || a.Indirect || a.CgoOnly {
		t.Errorf("example.com/a = %+v (targets %q), want linked everywhere, direct", a, targetsCell(a))
	}
	if b := got["example.com/b"]; targetsCell(b) != "windows/amd64" || !b.Indirect {
		t.Errorf("example.com/b = %+v (targets %q), want windows/amd64 only, indirect", b, targetsCell(b))
	}
	if ts := got["example.com/ts"]; !ts.CgoOnly {
		t.Errorf("example.com/ts = %+v, want cgo-only", ts)
	}
	doc := renderThirdParty(mods)
	if !strings.Contains(doc, "| `example.com/b` | v2.0.0 | no | unknown | windows/amd64 |") {
		t.Errorf("windows-only row missing:\n%s", doc)
	}
	cgo := doc[strings.Index(doc, "## Linked only into the cgo builds"):]
	if !strings.Contains(cgo, "`example.com/ts`") {
		t.Errorf("cgo-only module not in its own section:\n%s", doc)
	}
	if strings.Contains(doc, "Every module below is compiled into the released binary") {
		t.Error("the old, false header is still written")
	}
}

// releaseTargets must be the builds release.yml runs, or the inventory
// describes binaries nobody ships.
func TestReleaseTargetsMatchTheWorkflow(t *testing.T) {
	wf := repoFile(t, ".github/workflows/release.yml")
	re := regexp.MustCompile(`CGO_ENABLED=([01]) GOOS=([a-z0-9]+) GOARCH=([a-z0-9]+) go build( -tags cgo_parser)?`)
	var inWorkflow []string
	for _, m := range re.FindAllStringSubmatch(wf, -1) {
		inWorkflow = append(inWorkflow, releaseTarget{GOOS: m[2], GOARCH: m[3], Cgo: m[1] == "1"}.String())
	}
	var ours []string
	for _, rt := range releaseTargets {
		ours = append(ours, rt.String())
	}
	sort.Strings(inWorkflow)
	sort.Strings(ours)
	if strings.Join(inWorkflow, " ") != strings.Join(ours, " ") {
		t.Errorf("release.yml builds %v; releaseTargets lists %v", inWorkflow, ours)
	}
}
```

Add `"sort"` to the test file's imports.

- [ ] **Step 2: Run them and see them fail.**

Run: `go test ./internal/cli/ -run 'ShippedModules|ReleaseTargets' -count=1`
Expected: FAIL to compile, with `undefined: listShippedModules`, `undefined: targetsCell` and `undefined: releaseTarget`.

- [ ] **Step 3: Implement.** In `internal/cli/thirdparty.go`:

(a) Extend `moduleInfo` (keep the existing fields):

```go
	// Targets are the release builds that link the module, as
	// releaseTarget.String() spells them. Not part of `go list` output.
	Targets []string `json:"-"`
	// CgoOnly is a module linked only into the cgo builds.
	CgoOnly bool `json:"-"`
```

(b) Add below `listModules`:

```go
// releaseTarget is one binary .github/workflows/release.yml builds.
type releaseTarget struct {
	GOOS, GOARCH string
	Cgo          bool // CGO_ENABLED=1 -tags cgo_parser: the *_cgo archives
}

func (t releaseTarget) String() string {
	s := t.GOOS + "/" + t.GOARCH
	if t.Cgo {
		s += "+cgo"
	}
	return s
}

// releaseTargets mirrors the go build lines of release.yml;
// TestReleaseTargetsMatchTheWorkflow keeps the two in step.
var releaseTargets = []releaseTarget{
	{GOOS: "darwin", GOARCH: "amd64"}, {GOOS: "darwin", GOARCH: "arm64"},
	{GOOS: "linux", GOARCH: "amd64"}, {GOOS: "linux", GOARCH: "arm64"},
	{GOOS: "windows", GOARCH: "amd64"},
	{GOOS: "linux", GOARCH: "amd64", Cgo: true}, {GOOS: "linux", GOARCH: "arm64", Cgo: true},
}

// goCommandEnv is the environment go is run with: the installed Go answers
// unless the user chose otherwise (see listModules).
func goCommandEnv() []string {
	env := os.Environ()
	if strings.TrimSpace(os.Getenv("GOTOOLCHAIN")) == "" {
		env = append(env, "GOTOOLCHAIN=local")
	}
	return env
}

// linkedModules lists the modules whose packages ./cmd/graphlume links for
// one target: exactly the `dep` lines `go version -m` prints for that
// binary, computed without building it.
func linkedModules(ctx context.Context, root string, t releaseTarget) (map[string]string, error) {
	args := []string{"list", "-deps"}
	cgo := "0"
	if t.Cgo {
		args = append(args, "-tags", "cgo_parser")
		cgo = "1"
	}
	args = append(args, "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}", "./cmd/graphlume")
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	cmd.Env = append(goCommandEnv(), "GOOS="+t.GOOS, "GOARCH="+t.GOARCH, "CGO_ENABLED="+cgo)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -deps for %s: %w: %s", t, err, strings.TrimSpace(stderr.String()))
	}
	mods := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		path, ver, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok && path != "" {
			mods[path] = ver
		}
	}
	return mods, nil
}

// listShippedModules returns every module linked into at least one release
// binary, with the targets that link it. Direct or indirect comes from the
// module graph.
func listShippedModules(root string) ([]moduleInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	graph, err := listModules(root)
	if err != nil {
		return nil, err
	}
	indirect := map[string]bool{}
	for _, m := range graph {
		indirect[m.Path] = m.Indirect
	}
	byPath := map[string]*moduleInfo{}
	pure := map[string]bool{}
	for _, t := range releaseTargets {
		mods, err := linkedModules(ctx, root, t)
		if err != nil {
			return nil, err
		}
		for p, v := range mods {
			m := byPath[p]
			if m == nil {
				m = &moduleInfo{Path: p, Version: v, Indirect: indirect[p]}
				byPath[p] = m
			}
			if m.Version != v {
				return nil, fmt.Errorf("the release targets link %s at two versions, %s and %s", p, m.Version, v)
			}
			m.Targets = append(m.Targets, t.String())
			if !t.Cgo {
				pure[p] = true
			}
		}
	}
	out := make([]moduleInfo, 0, len(byPath))
	for p, m := range byPath {
		m.CgoOnly = !pure[p]
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// targetsCell is the Targets column: "all" for a module every CGO_ENABLED=0
// target links, else the targets by name.
func targetsCell(m moduleInfo) string {
	var plain []string
	for _, t := range m.Targets {
		if !strings.HasSuffix(t, "+cgo") {
			plain = append(plain, t)
		}
	}
	n := 0
	for _, t := range releaseTargets {
		if !t.Cgo {
			n++
		}
	}
	if len(plain) == n {
		return "all"
	}
	if len(plain) == 0 {
		plain = m.Targets
	}
	s := append([]string(nil), plain...)
	sort.Strings(s)
	return strings.Join(s, ", ")
}
```

(c) Replace `renderThirdParty` with:

```go
// renderThirdParty produces the inventory. Sorted by module path so the output
// is byte-identical across runs and a diff means a real dependency change.
func renderThirdParty(mods []moduleInfo) string {
	sorted := make([]moduleInfo, len(mods))
	copy(sorted, mods)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	var b strings.Builder
	b.WriteString("# Third-party dependencies\n\n")
	b.WriteString("Generated by `graphlume licenses`. Do not edit by hand —\n")
	b.WriteString("CI asserts this file matches what the release binaries link.\n\n")
	b.WriteString("Each module below is linked into at least one released binary: the\n")
	b.WriteString("five `CGO_ENABLED=0` targets in the first table, and the two Linux `_cgo`\n")
	b.WriteString("builds in the second. Test-only and unbuilt modules are not listed.\n")
	b.WriteString("\"Targets\" names the binaries that link a module; \"all\" is every\n")
	b.WriteString("`CGO_ENABLED=0` target. Licences are read from the Go module cache; the\n")
	b.WriteString("release job runs `go mod download` and then `graphlume licenses --gate`,\n")
	b.WriteString("which fails on an unknown licence or one outside the allowlist.\n\n")
	row := func(m moduleInfo) {
		direct := "yes"
		if m.Indirect {
			direct = "no"
		}
		lic := m.License
		if lic == "" {
			lic = "unknown"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s |\n", m.Path, m.Version, direct, lic, targetsCell(m))
	}
	b.WriteString("| Module | Version | Direct | Licence | Targets |\n")
	b.WriteString("|---|---|---|---|---|\n")
	var cgoOnly []moduleInfo
	for _, m := range sorted {
		if m.CgoOnly {
			cgoOnly = append(cgoOnly, m)
			continue
		}
		row(m)
	}
	if len(cgoOnly) > 0 {
		b.WriteString("\n## Linked only into the cgo builds\n\n")
		b.WriteString("The `graphlume_<tag>_linux_<arch>_cgo.tar.gz` archives add these.\n\n")
		b.WriteString("| Module | Version | Direct | Licence | Targets |\n")
		b.WriteString("|---|---|---|---|---|\n")
		for _, m := range cgoOnly {
			row(m)
		}
	}
	b.WriteString(modelWeightsSection())
	return b.String()
}
```

(d) Replace `inventoryRows` so that it also compares the Targets column when present:

```go
// inventoryRows reduces an inventory to its module, version, direct and
// targets columns. The licence column depends on what the local module cache
// holds, which differs between a laptop and CI, so --check never compares it.
func inventoryRows(doc string) []string {
	var rows []string
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 5 {
			continue
		}
		r := strings.TrimSpace(cells[1]) + "|" + strings.TrimSpace(cells[2]) + "|" + strings.TrimSpace(cells[3])
		if len(cells) >= 7 {
			r += "|" + strings.TrimSpace(cells[5])
		}
		rows = append(rows, r)
	}
	return rows
}
```

(e) In `newLicensesCmd`'s `RunE`, change `mods, err := listModules(root)` to `mods, err := listShippedModules(root)`.

(f) In the `Long` help, replace the first paragraph with:

```
Writes THIRD_PARTY.md: every module the release binaries link (computed with
'go list -deps' for each release target, which is what 'go version -m' prints
for the built binary), with the licence of each as found in the local Go
module cache.
```

and change "verifies the committed file lists the current module graph" to "verifies the committed file lists what the release targets link".

- [ ] **Step 4: Run the tests.**

Run: `go test ./internal/cli/ -run 'ThirdParty|Licenses|ShippedModules|ReleaseTargets' -count=1`
Expected: PASS. `TestLicensesUseTheInstalledGo` and `TestLicensesHonourTheUsersToolchainChoice` still pass, because `listModules` is unchanged.

- [ ] **Step 5: Regenerate the file.**

Run:
```bash
go mod download && go run ./cmd/graphlume licenses && go run ./cmd/graphlume licenses --check
```
Expected:
- `wrote THIRD_PARTY.md (75 modules)`: 69 pure-Go plus 6 cgo-only as of 2026-12-02. Report the actual number.
- then `THIRD_PARTY.md is current (75 modules)`.
- `grep -c unknown THIRD_PARTY.md` prints `0`. If it does not, report the rows.

- [ ] **Step 6: Lint and the package suite.**

Run: `go vet ./... && go test -race ./internal/cli/ -run 'ThirdParty|Licenses' -count=1 && golangci-lint run ./internal/cli/...`
Expected: no output from vet and lint; tests PASS.

- [ ] **Step 7: Commit.**

```bash
git add internal/cli/thirdparty.go internal/cli/thirdparty_test.go THIRD_PARTY.md
git commit -m "licenses: THIRD_PARTY.md lists the modules each release binary links, not the whole module graph"
```

---

## Task 2: `licenses --gate` fails on an unknown or non-allowlisted licence and checks built binaries

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/thirdparty.go` (after Task 1);
  - `internal/analyze/licenses/resolve.go:18-60`;
  - `internal/analyze/licenses/spdx.go:27-41`.
- Do not touch: `internal/analyze/licenses/`, workflows.
- Depends on: Task 1.
- Done when:
  - `go test ./internal/cli/ -run 'Gate|LicenseIDs|BinaryDrift|SourceOffer' -count=1` passes;
  - `go mod download && go run ./cmd/graphlume licenses --gate` exits 0.

**Files:**
- Create: `internal/cli/thirdparty_gate.go`
- Create: `internal/cli/thirdparty_gate_test.go`
- Modify: `internal/cli/thirdparty.go` (flags, `renderThirdParty` source-offer section)
- Regenerate: `THIRD_PARTY.md`

- [ ] **Step 1: Write the failing tests** in `internal/cli/thirdparty_gate_test.go`:

```go
package cli

import (
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestLicenseIDsSplitsSPDXExpressions(t *testing.T) {
	cases := map[string]string{
		"MIT":                               "MIT",
		"BSD-3-Clause AND MPL-2.0":          "BSD-3-Clause MPL-2.0",
		"(Apache-2.0 OR MIT)":               "Apache-2.0 MIT",
		"Apache-2.0 WITH LLVM-exception":    "Apache-2.0 LLVM-exception",
		"unknown":                           "unknown",
	}
	for in, want := range cases {
		if got := strings.Join(licenseIDs(in), " "); got != want {
			t.Errorf("licenseIDs(%q) = %q, want %q", in, got, want)
		}
	}
}

// The gate must fail on what it exists to catch: an injected module whose
// licence is unknown, and one under a licence nobody decided to accept.
func TestGateRejectsUnknownAndUnlistedLicences(t *testing.T) {
	mods := []moduleInfo{
		{Path: "example.com/ok", Version: "v1.0.0", License: "Apache-2.0"},
		{Path: "example.com/mpl", Version: "v1.0.0", License: "BSD-3-Clause AND MPL-2.0"},
		{Path: "example.com/mystery", Version: "v0.1.0", License: "unknown"},
		{Path: "example.com/empty", Version: "v0.1.0"},
		{Path: "example.com/gpl", Version: "v2.0.0", License: "GPL-3.0-only"},
		{Path: "example.com/ref", Version: "v0.0.1", License: "LicenseRef-unknown"},
	}
	problems := strings.Join(gateProblems(mods), "\n")
	for _, want := range []string{"example.com/mystery", "example.com/empty", "example.com/gpl v2.0.0: GPL-3.0-only", "LicenseRef-unknown"} {
		if !strings.Contains(problems, want) {
			t.Errorf("gate did not flag %q:\n%s", want, problems)
		}
	}
	for _, clean := range []string{"example.com/ok", "example.com/mpl"} {
		if strings.Contains(problems, clean+" ") {
			t.Errorf("gate flagged allowlisted %s:\n%s", clean, problems)
		}
	}
}

func TestSourceOfferNamesEveryMPLModule(t *testing.T) {
	mods := []moduleInfo{
		{Path: "github.com/cyphar/filepath-securejoin", Version: "v0.6.1", License: "BSD-3-Clause AND MPL-2.0"},
		{Path: "github.com/Example/Upper", Version: "v1.2.3", License: "MPL-2.0"},
		{Path: "example.com/mit", Version: "v1.0.0", License: "MIT"},
	}
	offers := strings.Join(mplSourceOffers(mods), "\n")
	if !strings.Contains(offers, "https://proxy.golang.org/github.com/cyphar/filepath-securejoin/@v/v0.6.1.zip") {
		t.Errorf("securejoin offer missing:\n%s", offers)
	}
	// The module proxy escapes capitals as "!" plus the lower-case letter.
	if !strings.Contains(offers, "https://proxy.golang.org/github.com/!example/!upper/@v/v1.2.3.zip") {
		t.Errorf("escaped path missing:\n%s", offers)
	}
	if strings.Contains(offers, "example.com/mit") {
		t.Errorf("an MIT module got a source offer:\n%s", offers)
	}
	doc := renderThirdParty(mods)
	if !strings.Contains(doc, "## Source offers (MPL-2.0)") {
		t.Errorf("rendered inventory has no source-offer section:\n%s", doc)
	}
}

// The test binary is a real Go binary with build info: the inventory built
// from its own deps passes, and one with a module removed names it.
func TestBinaryDriftNamesAModuleTheInventoryLacks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok || len(bi.Deps) < 2 {
		t.Skip("no build info in the test binary")
	}
	var mods []moduleInfo
	for _, d := range bi.Deps {
		m := d
		if d.Replace != nil {
			m = d.Replace
		}
		mods = append(mods, moduleInfo{Path: d.Path, Version: m.Version})
	}
	drift, err := binaryDrift([]string{self}, mods)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 0 {
		t.Fatalf("drift against the binary's own deps: %v", drift)
	}
	missing := mods[0].Path
	drift, err = binaryDrift([]string{self}, mods[1:])
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 1 || !strings.Contains(drift[0], missing) {
		t.Fatalf("drift = %v, want one line naming %s", drift, missing)
	}
}
```

- [ ] **Step 2: Run them and see them fail.**

Run: `go test ./internal/cli/ -run 'Gate|LicenseIDs|BinaryDrift|SourceOffer' -count=1`
Expected: FAIL, with `undefined: licenseIDs`, `gateProblems`, `mplSourceOffers` and `binaryDrift`.

- [ ] **Step 3: Implement** `internal/cli/thirdparty_gate.go`:

```go
package cli

// The licence gate. THIRD_PARTY.md says what the release binaries link; the
// gate says whether each of those licences is one the project decided to
// ship under. It runs in the release job, after `go mod download`, so a
// licence is never "unknown" for want of a module cache.

import (
	"debug/buildinfo"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// allowedLicenses is every SPDX id a shipped module may carry without a new
// decision. MPL-2.0 is allowed with a source offer (mplSourceOffers), which
// MPL-2.0 §3.2 requires of a distributor of executable form.
var allowedLicenses = map[string]bool{
	"Apache-2.0": true, "MIT": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
	"ISC": true, "MPL-2.0": true, "Unicode-3.0": true,
}

func allowedList() string {
	ids := make([]string, 0, len(allowedLicenses))
	for id := range allowedLicenses {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}

// licenseIDs splits an SPDX expression into its licence and exception ids.
func licenseIDs(expr string) []string {
	f := strings.NewReplacer("(", " ", ")", " ").Replace(expr)
	var ids []string
	for _, w := range strings.Fields(f) {
		switch strings.ToUpper(w) {
		case "AND", "OR", "WITH":
			continue
		}
		ids = append(ids, w)
	}
	return ids
}

// gateProblems lists every module whose licence is unknown or holds an id
// outside allowedLicenses. An OR expression is held to every branch: the
// project has not chosen a branch, so each must be acceptable.
func gateProblems(mods []moduleInfo) []string {
	var out []string
	for _, m := range mods {
		ids := licenseIDs(m.License)
		if len(ids) == 0 || strings.EqualFold(m.License, "unknown") {
			out = append(out, fmt.Sprintf("%s %s: licence unknown (run 'go mod download' so the module cache holds it; if it is still unknown, read the module's licence and decide)",
				m.Path, m.Version))
			continue
		}
		for _, id := range ids {
			if !allowedLicenses[id] {
				out = append(out, fmt.Sprintf("%s %s: %s is not on the allowlist (%s)", m.Path, m.Version, id, allowedList()))
			}
		}
	}
	return out
}

// escapeModulePath is the module proxy's case encoding: each upper-case
// letter becomes "!" and its lower-case form.
func escapeModulePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if unicode.IsUpper(r) {
			b.WriteByte('!')
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// mplSourceOffers is one line per linked module whose licence names
// MPL-2.0, saying where its source is available.
func mplSourceOffers(mods []moduleInfo) []string {
	var out []string
	for _, m := range mods {
		for _, id := range licenseIDs(m.License) {
			if id == "MPL-2.0" {
				out = append(out, fmt.Sprintf("- `%s` %s (%s): source at https://proxy.golang.org/%s/@v/%s.zip",
					m.Path, m.Version, m.License, escapeModulePath(m.Path), m.Version))
				break
			}
		}
	}
	return out
}

// binaryDrift compares each binary's linked modules (its build info, as
// `go version -m` prints it) with the inventory, and lists every module or
// version the inventory does not have.
func binaryDrift(paths []string, mods []moduleInfo) ([]string, error) {
	have := map[string]string{}
	for _, m := range mods {
		have[m.Path] = m.Version
	}
	var out []string
	for _, p := range paths {
		bi, err := buildinfo.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read the build info of %s: %w", p, err)
		}
		for _, d := range bi.Deps {
			ver := d.Version
			if d.Replace != nil {
				ver = d.Replace.Version
			}
			v, ok := have[d.Path]
			switch {
			case !ok:
				out = append(out, fmt.Sprintf("%s links %s %s, which %s does not list", filepath.Base(p), d.Path, ver, thirdPartyFile))
			case v != ver:
				out = append(out, fmt.Sprintf("%s links %s %s; %s lists %s", filepath.Base(p), d.Path, ver, thirdPartyFile, v))
			}
		}
	}
	return out, nil
}
```

In `internal/cli/thirdparty.go`:

(a) In `renderThirdParty`, before `b.WriteString(modelWeightsSection())`, add:

```go
	if offers := mplSourceOffers(sorted); len(offers) > 0 {
		b.WriteString("\n## Source offers (MPL-2.0)\n\n")
		b.WriteString("MPL-2.0 §3.2: the source of each module below is available at the Go\n")
		b.WriteString("module proxy, at the exact version linked.\n\n")
		b.WriteString(strings.Join(offers, "\n") + "\n")
	}
```

(b) In `newLicensesCmd`, add the flags and the gate branch. Declare `var gate bool; var binaries []string` next to `check`. Register them:

```go
	cmd.Flags().BoolVar(&gate, "gate", false, "fail on an unknown licence or one outside the allowlist (run 'go mod download' first); implies --check")
	cmd.Flags().StringArrayVar(&binaries, "binary", nil, "with --gate: also check this built binary's linked modules against the file (repeatable)")
```

In `RunE`, right after `path := filepath.Join(root, thirdPartyFile)`, insert:

```go
			if gate {
				detectModuleLicenses(cmd.Context(), root, mods)
				have, err := os.ReadFile(path) // #nosec G304 -- path is repo-root relative and constant
				if err != nil {
					return fmt.Errorf("read %s: %w", thirdPartyFile, err)
				}
				var problems []string
				if !slices.Equal(inventoryRows(string(have)), inventoryRows(renderThirdParty(mods))) {
					problems = append(problems, thirdPartyFile+" is stale; run: graphlume licenses")
				}
				problems = append(problems, gateProblems(mods)...)
				drift, err := binaryDrift(binaries, mods)
				if err != nil {
					return err
				}
				problems = append(problems, drift...)
				if len(problems) > 0 {
					return fmt.Errorf("licence gate failed:\n  %s", strings.Join(problems, "\n  "))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s%s passes the licence gate (%d modules, %d binaries checked, %d MPL-2.0 source offers)\n",
					donePrefix(cmd.OutOrStdout()), thirdPartyFile, len(mods), len(binaries), len(mplSourceOffers(mods)))
				return nil
			}
```

- [ ] **Step 4: Run the tests.**

Run: `go test ./internal/cli/ -run 'Gate|LicenseIDs|BinaryDrift|SourceOffer|ThirdParty|Licenses' -count=1`
Expected: PASS.

- [ ] **Step 5: Regenerate and gate.**

Run:
```bash
go run ./cmd/graphlume licenses
CGO_ENABLED=0 go build -trimpath -o /tmp/gl-gate ./cmd/graphlume
go run ./cmd/graphlume licenses --gate --binary /tmp/gl-gate
rm -f /tmp/gl-gate
```
Expected: `THIRD_PARTY.md passes the licence gate (75 modules, 1 binaries checked, 1 MPL-2.0 source offers)`. `THIRD_PARTY.md` now has a "Source offers (MPL-2.0)" section naming `github.com/cyphar/filepath-securejoin`.

- [ ] **Step 6:** `go vet ./... && go test -race ./internal/cli/ -run 'Gate|ThirdParty|Licenses' -count=1 && golangci-lint run ./internal/cli/...`. Expected: clean, PASS.

- [ ] **Step 7: Commit.**

```bash
git add internal/cli/thirdparty.go internal/cli/thirdparty_gate.go internal/cli/thirdparty_gate_test.go THIRD_PARTY.md
git commit -m "licenses: --gate fails a release on an unknown or unallowed licence and checks each built binary"
```

---

## Task 3: The release runs the licence gate, ships THIRD_PARTY.md in every archive, and the image carries its own notice

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/workflows/release.yml:59-205`;
  - `internal/cli/installers_test.go:29-136`;
  - `Dockerfile`;
  - `.dockerignore`.
- Do not touch: `install.sh`, `install.ps1`, any job after `release` in release.yml.
- Depends on: Task 2.
- Done when: `go test ./internal/cli/ -run 'Installers|ReleaseShips|ImageNotice|ReleaseTargets' -count=1` passes.

**Files:**
- Modify: `.github/workflows/release.yml` (the `release` job only)
- Create: `IMAGE_NOTICE`
- Modify: `Dockerfile` (one COPY line)
- Create: `internal/cli/release_licences_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/release_licences_test.go`:

```go
package cli

import (
	"strings"
	"testing"
)

// Every archive carries the licence inventory beside LICENSE and NOTICE, and
// the release job runs the gate before it builds and against what it built.
func TestReleaseShipsAndGatesTheLicenceInventory(t *testing.T) {
	for _, a := range workflowArchives(t) {
		found := false
		for _, m := range a.members {
			found = found || m == "THIRD_PARTY.md"
		}
		if !found {
			t.Errorf("%s does not pack THIRD_PARTY.md: %v", a.name, a.members)
		}
	}
	wf := repoFile(t, ".github/workflows/release.yml")
	if !strings.Contains(wf, "go run ./cmd/graphlume licenses --gate\n") {
		t.Error("release.yml does not run the licence gate before building")
	}
	for _, bin := range []string{"dist/darwin_amd64/graphlume", "dist/linux_arm64_cgo/graphlume", "dist/windows_amd64/graphlume.exe"} {
		if !strings.Contains(wf, "--binary "+bin) {
			t.Errorf("release.yml does not check %s against THIRD_PARTY.md", bin)
		}
	}
	if !strings.Contains(wf, "github.com/google/go-licenses/v2@v2.0.1") {
		t.Error("release.yml has no go-licenses cross-check")
	}
}

// The container image is FROM scratch: the binary, the CA bundle and the
// licence files. The bundle is Mozilla's (MPL-2.0) and ships its own notice.
func TestImageNoticeShipsInTheImage(t *testing.T) {
	df := repoFile(t, "Dockerfile")
	if !strings.Contains(df, "COPY LICENSE NOTICE THIRD_PARTY.md IMAGE_NOTICE /usr/share/doc/graphlume/") {
		t.Error("the Dockerfile does not copy IMAGE_NOTICE into the image")
	}
	n := repoFile(t, "IMAGE_NOTICE")
	for _, want := range []string{"ca-certificates", "MPL-2.0", "sourcegraph/scip-java", "not part of this image"} {
		if !strings.Contains(n, want) {
			t.Errorf("IMAGE_NOTICE does not mention %q", want)
		}
	}
}
```

- [ ] **Step 2: Run it.**

Run: `go test ./internal/cli/ -run 'ReleaseShips|ImageNotice' -count=1`
Expected: FAIL, reporting that no archive packs THIRD_PARTY.md and that `IMAGE_NOTICE` is missing.

- [ ] **Step 3: Implement.**

(a) In `.github/workflows/release.yml`, `release` job. Insert after the `Resolve Version and Tag` step:

```yaml
      - name: Licence Gate (THIRD_PARTY.md)
        shell: bash
        run: |
          set -euo pipefail
          go mod download
          go run ./cmd/graphlume licenses --gate

      - name: go-licenses Cross-check
        shell: bash
        continue-on-error: true
        run: |
          set -euo pipefail
          go install github.com/google/go-licenses/v2@v2.0.1
          GOOS=linux GOARCH=amd64 CGO_ENABLED=0 "$(go env GOPATH)/bin/go-licenses" check ./cmd/graphlume \
            --allowed_licenses=Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0,Unicode-3.0 \
            || echo "::warning::go-licenses disagrees with graphlume licenses --gate; compare its report with THIRD_PARTY.md before releasing"
```

(b) In `Cross-compile Multi-arch Targets…`, on every target:
- change each `cp LICENSE NOTICE README.md dist/<dir>/` to `cp LICENSE NOTICE README.md THIRD_PARTY.md dist/<dir>/`;
- append ` THIRD_PARTY.md` to the member list of every `tar -czf …` and `zip -qr …` line. That is 8 cp lines, 6 tar lines and 2 zip lines, the universal mac zip included. Keep the binary as the first member.

(c) In the same step, insert before the `rm -rf dist/darwin_amd64 …` line:

```bash
          echo "==> Checking each binary's linked modules against THIRD_PARTY.md"
          go run ./cmd/graphlume licenses --gate \
            --binary dist/darwin_amd64/graphlume --binary dist/darwin_arm64/graphlume \
            --binary dist/linux_amd64/graphlume --binary dist/linux_arm64/graphlume \
            --binary dist/linux_amd64_cgo/graphlume --binary dist/linux_arm64_cgo/graphlume \
            --binary dist/windows_amd64/graphlume.exe
```

(d) Create `IMAGE_NOTICE`:

```
GraphLume container image (ghcr.io/sutrakam/graphlume): notices

The image is built FROM scratch. It contains exactly:

  /usr/local/bin/graphlume                 GraphLume, Apache-2.0. Its linked Go
                                           modules and their licences are listed
                                           in /usr/share/doc/graphlume/THIRD_PARTY.md.
  /etc/ssl/certs/ca-certificates.crt       The CA certificate bundle copied from
                                           the Alpine "ca-certificates" package of
                                           the golang:<GO_VERSION>-alpine build
                                           image. The certificate data is Mozilla's
                                           CA list, distributed under MPL-2.0; its
                                           source is at
                                           https://hg.mozilla.org/projects/nss/ and
                                           the Alpine package source at
                                           https://gitlab.alpinelinux.org/alpine/aports
                                           (main/ca-certificates).
  /usr/share/doc/graphlume/                LICENSE, NOTICE, THIRD_PARTY.md and this
                                           file.
  /etc/passwd, /etc/group                  One unprivileged user (65532).

What is not part of this image:

  Compiler indexers. When you run `graphlume indexers install` or `resolve`
  with a container runner, GraphLume pulls each indexer's image from its
  upstream registry by a pinned digest on your machine: for example
  sourcegraph/scip-java (which contains a JDK under GPL-2.0 with the Classpath
  Exception) and the official node image. Those images are distributed by
  their publishers under their own licences; GraphLume does not redistribute
  them.
```

(e) In `Dockerfile`, change `COPY LICENSE NOTICE THIRD_PARTY.md /usr/share/doc/graphlume/` to `COPY LICENSE NOTICE THIRD_PARTY.md IMAGE_NOTICE /usr/share/doc/graphlume/`. `.dockerignore` excludes `*.md` and `packaging` but not `IMAGE_NOTICE`, so no change is needed there. Confirm this with `grep -n IMAGE_NOTICE .dockerignore`, which should print nothing.

- [ ] **Step 4: Run the tests.**

Run: `go test ./internal/cli/ -run 'Installers|ReleaseShips|ImageNotice|ReleaseTargets|InstallSh' -count=1`
Expected: PASS. The installers test builds stand-in archives from the workflow's member lists, so THIRD_PARTY.md is now among them.

- [ ] **Step 5: Validate the YAML.**

Run: `go test ./internal/cli/ -run 'Action|Workflow' -count=1` (the shipped-workflow checks), then `python3 -c 'import yaml,sys; yaml.safe_load(open(".github/workflows/release.yml"))'`.
Expected: PASS, and no Python error.

- [ ] **Step 6:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 7: Commit.**

```bash
git add .github/workflows/release.yml IMAGE_NOTICE Dockerfile internal/cli/release_licences_test.go
git commit -m "release: archives carry THIRD_PARTY.md, the licence gate checks every binary, the image ships its own notice"
```

---

## Task 4: OTLP export is opt-in at build time (`-tags otel`), so the default binary drops gRPC

MAINTAINER DECISION D4: this task implements option (A). Skip it if (B) is chosen.

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/observe/exporter_otlp.go:1-30`;
  - `internal/observe/exporter_otlp_disabled.go`;
  - `internal/observe/telemetry_test.go:105-118`;
  - `docs/troubleshooting.md:836-842`;
  - `docs/development.md:255-275`.
- Do not touch: `internal/observe/telemetry.go` and any other file in `internal/observe`.
- Done when:
  - `go test ./internal/observe/ -count=1` passes;
  - `go vet -tags otel ./internal/observe/...` is clean;
  - `CGO_ENABLED=0 go list -deps ./cmd/graphlume | grep -c google.golang.org/grpc` prints `0`.

**Files:**
- Modify: `internal/observe/exporter_otlp.go` (build line and header comment)
- Modify: `internal/observe/exporter_otlp_disabled.go`
- Create: `internal/observe/buildtag_test.go`
- Modify: `.github/workflows/ci.yml` (lint job vet line)
- Modify: `scripts/ci-local.sh` (the matching vet line)
- Modify: `docs/troubleshooting.md`, `docs/development.md`

- [ ] **Step 1: Write the failing test** `internal/observe/buildtag_test.go`:

```go
package observe

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The default binary must not link gRPC: OTLP export has no caller in the
// shipped binary (observe.Init is called only from tests), and the exporter
// alone linked about 10 MB of gRPC. `-tags otel` brings it back.
func TestDefaultBuildLinksNoGRPC(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list := func(tags ...string) string {
		args := append([]string{"list", "-deps"}, tags...)
		args = append(args, "./cmd/graphlume")
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if strings.Contains(list(), "google.golang.org/grpc\n") {
		t.Error("the default build links google.golang.org/grpc")
	}
	if !strings.Contains(list("-tags", "otel"), "google.golang.org/grpc") {
		t.Error("-tags otel no longer links the OTLP exporter")
	}
	if strings.Contains(list("-tags", "otel,graphlume_nootlp"), "google.golang.org/grpc\n") {
		t.Error("graphlume_nootlp no longer wins over otel")
	}
}

func TestOTLPInADefaultBuildNamesTheTag(t *testing.T) {
	_, err := newOTLPSpanExporter(t.Context(), TelemetryOptions{Endpoint: "localhost:4318"})
	if err == nil || !strings.Contains(err.Error(), "-tags otel") {
		t.Fatalf("err = %v, want one naming -tags otel", err)
	}
}
```

- [ ] **Step 2: Run it.**

Run: `go test ./internal/observe/ -run 'DefaultBuildLinksNoGRPC|NamesTheTag' -count=1`
Expected: FAIL with `the default build links google.golang.org/grpc`.

- [ ] **Step 3: Implement.**

(a) `internal/observe/exporter_otlp.go`:
- line 1 becomes `//go:build otel && !graphlume_nootlp`;
- replace the comment's last paragraph before "HTTP rather than gRPC" with:

```go
// The exporter is compiled in only with `-tags otel`. Nothing in the shipped
// binary calls observe.Init (only this package's tests do), so in a default
// build OTLP was ~10 MB of unreachable gRPC and an egress path nobody could
// turn on. Measured 2026-12-02, darwin/arm64, -s -w: 78.4 MB with it, 68.0 MB
// without; 67 linked modules against 58. `graphlume_nootlp` still wins over
// `otel`, so an existing build script that sets it keeps the small binary.
```

(b) Replace `internal/observe/exporter_otlp_disabled.go` with:

```go
//go:build !otel || graphlume_nootlp

package observe

// The default build: OTLP is excluded (see exporter_otlp.go for the
// measurement). Asking for OTLP in such a build is a configuration error, not
// a silent downgrade to "none": someone who set the exporter to otlp wants
// export, and quietly giving them nothing would be worse than failing.

import (
	"context"
	"errors"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

var errNoOTLP = errors.New(
	"this graphlume build has no OTLP exporter; build with -tags otel to include it, " +
		"or use the stdout exporter")

func newOTLPSpanExporter(context.Context, TelemetryOptions) (sdktrace.SpanExporter, error) {
	return nil, errNoOTLP
}

func newOTLPMetricExporter(context.Context, TelemetryOptions) (sdkmetric.Exporter, error) {
	return nil, errNoOTLP
}
```

(c) In `.github/workflows/ci.yml`, in the lint job's `go vet` step, add the line `go vet -tags otel ./internal/observe/...`. In `scripts/ci-local.sh`, find the matching `go vet -tags perf` line (`grep -n "vet -tags" scripts/ci-local.sh`) and add the same line after it.

(d) `docs/troubleshooting.md`: replace the `### \`this graphlume build was compiled without OTLP support…\`` entry (heading and its Cause paragraph) with:

```markdown
### `this graphlume build has no OTLP exporter; build with -tags otel to include it, or use the stdout exporter`

**Cause.** OTLP was requested from a build without the `otel` tag. Release
binaries leave the exporter out: nothing in them can turn telemetry on, and
the exporter linked about 10 MB of gRPC. Build with
`go build -tags otel ./cmd/graphlume` to include it.
```

(e) `docs/development.md:258`: change the tag list to "`soak`, `perf`, `cgo_parser`, `otel` and `graphlume_nootlp`". Add `go vet -tags otel ./internal/observe/...` to the code block that follows.

- [ ] **Step 4: Run the tests.**

Run: `go test ./internal/observe/ -count=1 && go test -tags otel ./internal/observe/ -count=1 && go vet -tags otel ./internal/observe/...`
Expected: PASS twice, and vet clean. `TestOTLPRequiresEndpoint` passes in both builds: it fails with `errNoOTLP` in the default build and with `errNoEndpoint` under `otel`.

- [ ] **Step 5: Measure.**

Run:
```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/gl-new ./cmd/graphlume && ls -l /tmp/gl-new && go version -m /tmp/gl-new | grep -c '^\s*dep' ; rm -f /tmp/gl-new
```
Expected: about 68 MB, and 58 deps on darwin/arm64. Paste both numbers into the commit body.

- [ ] **Step 6:** `go vet ./... && go test -race ./internal/observe/... && golangci-lint run ./internal/observe/...`. Then run `go run ./cmd/graphlume licenses`, because the linked set shrank, and include the regenerated `THIRD_PARTY.md` in the commit.

- [ ] **Step 7: Commit.**

```bash
git add internal/observe/exporter_otlp.go internal/observe/exporter_otlp_disabled.go internal/observe/buildtag_test.go .github/workflows/ci.yml scripts/ci-local.sh docs/troubleshooting.md docs/development.md THIRD_PARTY.md
git commit -m "observe: the OTLP exporter is built only with -tags otel; release binaries drop 10 MB of unreachable gRPC"
```

---

## Task 5: install.sh checks the signature with cosign, else the attestation with gh, else says it could not

**Agent brief**
- Model: sonnet
- Read first:
  - `install.sh` (all);
  - `internal/cli/installers_test.go:212-442`;
  - `docs/operations/verifying-a-release.md:41-80`.
- Do not touch: `install.ps1` (Task 6), `action.yml` (Task 7).
- Done when: `go test ./internal/cli/ -run 'InstallSh|Installers' -count=1 -v` passes, with no subtest skipped on macOS or Linux.

**Files:**
- Modify: `install.sh`
- Modify: `internal/cli/installers_test.go`

- [ ] **Step 1: Write the failing tests.**

The tests run `install.sh` with a PATH built only from the tools it needs, so a cosign or gh installed on the developer's machine cannot change the result. Add to `internal/cli/installers_test.go`:

```go
// hostTools returns a directory of symbolic links to the system tools
// install.sh and its test stand-ins use, so a test's PATH holds those and
// the stand-ins it adds, and nothing else installed on this machine (a real
// cosign or gh would change the result).
func hostTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range []string{"sh", "tar", "gzip", "awk", "uname", "sed", "head", "tail", "wc", "tr", "cut",
		"mktemp", "rm", "cp", "install", "chmod", "mkdir", "cat", "sleep", "sysctl", "xattr", "sha256sum",
		"shasum", "env", "ls", "dirname", "basename", "grep", "printf", "perl"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// writeStub writes an executable shell script into dir.
func writeStub(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // a test double that must be executable
		t.Fatal(err)
	}
}

// The installer verifies what this machine can: the cosign signature on
// SHA256SUMS (bound to the release workflow and the tag), else the build
// provenance with gh, else one line saying provenance was not checked. A
// verification that fails always aborts; --require-provenance (or
// GRAPHLUME_REQUIRE_PROVENANCE=1) turns "not checked" into an error.
func TestInstallShVerifiesProvenanceWhenItCan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	const version = "v9.9.7"
	release, _, _, _ := installShRelease(t, version)
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS.sigstore.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	tools := hostTools(t)
	curl := "url=\"\"; out=\"\"\nwhile [ $# -gt 0 ]; do\n  case \"$1\" in\n    -o) out=\"$2\"; shift 2 ;;\n    -C) shift 2 ;;\n" +
		"    -*) shift ;;\n    *) url=\"$1\"; shift ;;\n  esac\ndone\ncp \"" + release + "/${url##*/}\" \"$out\"\n"

	type stubs struct{ cosign, gh string } // empty = absent
	cases := []struct {
		name    string
		stubs   stubs
		args    []string
		env     []string
		ok      bool
		want    string
		wantLog string
	}{
		{name: "cosign verifies", stubs: stubs{cosign: `echo "$*" >> "$STUB_LOG"; exit 0`},
			ok: true, want: "verified with cosign",
			wantLog: "verify-blob --bundle"},
		{name: "cosign refuses", stubs: stubs{cosign: `echo "no matching signatures" >&2; exit 1`},
			ok: false, want: "does not verify"},
		{name: "gh verifies", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0 (2026-07-31)";; auth) exit 0;; attestation) echo "$*" >> "$STUB_LOG"; exit 0;; esac`},
			ok: true, want: "verified with gh attestation verify",
			wantLog: "--signer-workflow sutrakam/graphlume/.github/workflows/release.yml --source-ref refs/tags/" + version},
		{name: "gh refuses", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0";; auth) exit 0;; attestation) exit 1;; esac`},
			ok: false, want: "does not verify"},
		{name: "gh too old", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.60.1";; *) exit 0;; esac`},
			ok: true, want: "provenance not checked"},
		{name: "gh signed out", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0";; auth) exit 1;; esac`},
			ok: true, want: "provenance not checked"},
		{name: "nothing to verify with", ok: true, want: "provenance not checked"},
		{name: "required by flag", args: []string{"--require-provenance"}, ok: false, want: "provenance not checked"},
		{name: "required by env", env: []string{"GRAPHLUME_REQUIRE_PROVENANCE=1"}, ok: false, want: "provenance not checked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			writeStub(t, bin, "curl", curl)
			if tc.stubs.cosign != "" {
				writeStub(t, bin, "cosign", tc.stubs.cosign)
			}
			if tc.stubs.gh != "" {
				writeStub(t, bin, "gh", tc.stubs.gh)
			}
			log := filepath.Join(t.TempDir(), "stub.log")
			dest := filepath.Join(t.TempDir(), "bin")
			args := append([]string{script, "--dir", dest, "--version", version}, tc.args...)
			cmd := exec.Command(filepath.Join(tools, "sh"), args...) //nolint:gosec // the repository's own installer
			cmd.Env = append([]string{"PATH=" + bin + string(os.PathListSeparator) + tools, "HOME=" + t.TempDir(), "STUB_LOG=" + log}, tc.env...)
			out, err := cmd.CombinedOutput()
			if tc.ok != (err == nil) {
				t.Fatalf("install.sh ok=%v, want %v: %v\n%s", err == nil, tc.ok, err, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if !tc.ok && fileExists(filepath.Join(dest, "graphlume")) {
				t.Errorf("a refused install still installed the binary")
			}
			if tc.wantLog != "" {
				got, _ := os.ReadFile(log) //nolint:gosec // the stub's own log
				if !strings.Contains(string(got), tc.wantLog) {
					t.Errorf("verifier was called with %q, want it to contain %q", got, tc.wantLog)
				}
			}
		})
	}
	// The cosign identity is the release workflow at this exact tag.
	sh := repoFile(t, "install.sh")
	for _, want := range []string{
		`--certificate-identity "$cert_identity"`,
		`cert_identity="https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${VERSION}"`,
		`--certificate-oidc-issuer "$oidc_issuer"`,
		"--deny-self-hosted-runners",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("install.sh lacks %s", want)
		}
	}
}
```

Then change both existing install.sh tests to use the minimal PATH:
- `TestInstallShInstallsFromAReleaseArchive`: `"PATH="+bin+string(os.PathListSeparator)+hostTools(t)`. Run the commands with `filepath.Join(tools, "sh")` as `cmd`, or keep `"sh"`, which resolves through `exec.LookPath` on the test's own PATH. Both are fine.
- `TestInstallShResumesAnInterruptedDownload`: the same.

- [ ] **Step 2: Run it.**

Run: `go test ./internal/cli/ -run 'InstallSh' -count=1`
Expected: FAIL. The "cosign verifies" subtest has no "verified with cosign" line, and "cosign refuses" and "required by flag" install anyway.

- [ ] **Step 3: Implement in `install.sh`.**

(a) Usage and flags. Replace the `usage` heredoc body with:

```
Usage: install.sh [--dir <path>] [--version <tag>] [--require-provenance]

  --dir                 install location (default: ~/.local/bin)
  --version             release tag such as v1.1.0 (default: latest)
  --require-provenance  fail unless the signature (cosign) or the build
                        provenance (gh 2.67+, signed in) was verified;
                        GRAPHLUME_REQUIRE_PROVENANCE=1 does the same
```

Add `REQUIRE_PROVENANCE="${GRAPHLUME_REQUIRE_PROVENANCE:-0}"` after `VERSION="latest"`, and add the case `--require-provenance) REQUIRE_PROVENANCE=1; shift ;;` to the argument loop.

(b) Insert immediately after the checksum `}` block (after current line 120), before the `# The release workflow packs…` comment:

```sh
# Provenance: verify what this machine can, and say what it could not.
# SHA256SUMS above binds the archive to the checksum file; the cosign
# signature binds the checksum file to the release workflow run for this tag.
# gh verifies the archive's build-provenance attestation directly. A
# verification that FAILS always aborts; one that cannot run is reported.
cert_identity="https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${VERSION}"
oidc_issuer="https://token.actions.githubusercontent.com"
provenance=""

# gh_new_enough: gh 2.67 or later (CVE-2025-25204 affects attestation
# verification in 2.49.0 up to 2.67.0).
gh_new_enough() {
  v="$(gh --version 2>/dev/null | sed -n 's/^gh version \([0-9][0-9]*\)\.\([0-9][0-9]*\).*/\1 \2/p' | head -n1)"
  [ -n "$v" ] || return 1
  set -- $v
  [ "$1" -gt 2 ] || { [ "$1" -eq 2 ] && [ "$2" -ge 67 ]; }
}

if command -v cosign >/dev/null 2>&1; then
  if fetch "${base}/SHA256SUMS.sigstore.json" "${tmp}/SHA256SUMS.sigstore.json"; then
    echo "verifying the signature on SHA256SUMS (cosign)"
    if cosign verify-blob --bundle "${tmp}/SHA256SUMS.sigstore.json" \
         --certificate-identity "$cert_identity" \
         --certificate-oidc-issuer "$oidc_issuer" \
         "${tmp}/SHA256SUMS" >"${tmp}/verify.log" 2>&1; then
      provenance="signature on SHA256SUMS verified with cosign (${cert_identity})"
    else
      cat "${tmp}/verify.log" >&2
      echo "error: the signature on SHA256SUMS does not verify; do not use this download" >&2
      exit 1
    fi
  fi
fi
if [ -z "$provenance" ] && command -v gh >/dev/null 2>&1 && gh_new_enough && gh auth status >/dev/null 2>&1; then
  echo "verifying the build provenance (gh attestation verify)"
  if gh attestation verify "${tmp}/${archive}" -R "$REPO" \
       --signer-workflow "${REPO}/.github/workflows/release.yml" \
       --source-ref "refs/tags/${VERSION}" \
       --deny-self-hosted-runners >"${tmp}/verify.log" 2>&1; then
    provenance="build provenance verified with gh attestation verify"
  else
    cat "${tmp}/verify.log" >&2
    echo "error: the build provenance of ${archive} does not verify; do not use this download" >&2
    exit 1
  fi
fi
if [ -n "$provenance" ]; then
  echo "$provenance"
elif [ "$REQUIRE_PROVENANCE" = 1 ]; then
  echo "error: provenance not checked: install cosign, or gh 2.67 or later signed in (gh auth login), or drop --require-provenance" >&2
  exit 1
else
  echo "warning: provenance not checked (install cosign, or gh 2.67 or later signed in, to check it); checksum OK" >&2
fi
```

`exit 1` inside the script runs the `trap 'rm -rf "$tmp"' EXIT`, so the temporary files are deleted.

- [ ] **Step 4: Run the tests.**

Run: `go test ./internal/cli/ -run 'InstallSh|Installers' -count=1 -v`
Expected: PASS, with all nine subtests of `TestInstallShVerifiesProvenanceWhenItCan` run.

- [ ] **Step 5: Run shellcheck and dash.**

Run: `sh -n install.sh && (command -v dash >/dev/null && dash -n install.sh || true) && (command -v shellcheck >/dev/null && shellcheck -s sh install.sh || true)`
Expected: no syntax error. The only acceptable shellcheck note is SC2086 on `set -- $v`, which splits on purpose; add `# shellcheck disable=SC2086` above that line.

- [ ] **Step 6:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 7: Commit.**

```bash
git add install.sh internal/cli/installers_test.go
git commit -m "install.sh: verify the release signature with cosign, else the attestation with gh, else say provenance was not checked"
```

---

## Task 6: install.ps1 does the same on Windows

**Agent brief**
- Model: sonnet
- Read first:
  - `install.ps1` (all);
  - `install.sh` after Task 5 (the provenance block);
  - `internal/cli/installers_test.go:169-210`.
- Do not touch: `install.sh`.
- Depends on: Task 5.
- Done when: `go test ./internal/cli/ -run 'InstallPS1|Installers' -count=1` passes (the parse test runs where `pwsh` exists).

**Files:**
- Modify: `install.ps1`
- Modify: `internal/cli/installers_test.go`

- [ ] **Step 1: Write the failing structural test.** Append:

```go
// install.ps1 verifies provenance the way install.sh does: cosign first,
// then gh 2.67+, else a warning, and -RequireProvenance or
// GRAPHLUME_REQUIRE_PROVENANCE=1 makes "not checked" an error.
func TestInstallPS1VerifiesProvenanceLikeInstallSh(t *testing.T) {
	ps := repoFile(t, "install.ps1")
	for _, want := range []string{
		"[switch]$RequireProvenance",
		`$env:GRAPHLUME_REQUIRE_PROVENANCE -eq "1"`,
		`$identity = "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$Version"`,
		"verify-blob --bundle $bundle --certificate-identity $identity --certificate-oidc-issuer $issuer",
		`--signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$Version" --deny-self-hosted-runners`,
		"provenance not checked",
		"function Test-GhVersion",
	} {
		if !strings.Contains(ps, want) {
			t.Errorf("install.ps1 lacks %s", want)
		}
	}
	// The verification runs after the checksum and before the archive is
	// unblocked and expanded.
	iSum := strings.Index(ps, "checksum mismatch")
	iVer := strings.Index(ps, "provenance not checked")
	iExp := strings.Index(ps, "Expand-Archive")
	if iSum >= iVer || iVer >= iExp {
		t.Error("install.ps1 must verify provenance after the checksum and before Expand-Archive")
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run InstallPS1VerifiesProvenance -count=1`. Expected: FAIL, listing the missing lines.

- [ ] **Step 3: Implement in `install.ps1`.** Keep it ASCII only (`TestInstallPS1IsASCII`).

(a) In `param(...)`, add `[switch]$RequireProvenance` after `$Version`. Remember the comma after the `$Version` line.

(b) After the `Get-Release` function, add:

```powershell
# Test-GhVersion <gh path>: gh 2.67 or later. CVE-2025-25204 affects
# attestation verification in 2.49.0 up to 2.67.0.
function Test-GhVersion([string]$Gh) {
    $ErrorActionPreference = "Continue"
    $line = (& $Gh --version 2>$null | Select-Object -First 1)
    if ($line -match '^gh version (\d+)\.(\d+)') {
        $maj = [int]$Matches[1]; $min = [int]$Matches[2]
        return ($maj -gt 2) -or ($maj -eq 2 -and $min -ge 67)
    }
    return $false
}
```

(c) After the `if ($actual -ne $expected) { throw ... }` block and before `Unblock-File`, insert:

```powershell
    # Provenance: verify what this machine can, and say what it could not.
    # A verification that FAILS always stops the install.
    if ($env:GRAPHLUME_REQUIRE_PROVENANCE -eq "1") { $RequireProvenance = $true }
    $identity = "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$Version"
    $issuer = "https://token.actions.githubusercontent.com"
    $provenance = $null
    $cosign = Get-Command cosign -ErrorAction SilentlyContinue
    $gh = Get-Command gh -ErrorAction SilentlyContinue
    if ($cosign) {
        $bundle = Join-Path $tmp "SHA256SUMS.sigstore.json"
        Get-Release "$base/SHA256SUMS.sigstore.json" $bundle
        Write-Host "verifying the signature on SHA256SUMS (cosign)"
        $ErrorActionPreference = "Continue"
        & $cosign.Source verify-blob --bundle $bundle --certificate-identity $identity --certificate-oidc-issuer $issuer (Join-Path $tmp "SHA256SUMS")
        $rc = $LASTEXITCODE
        $ErrorActionPreference = "Stop"
        if ($rc -ne 0) { throw "the signature on SHA256SUMS does not verify; do not use this download" }
        $provenance = "signature on SHA256SUMS verified with cosign ($identity)"
    }
    if (-not $provenance -and $gh -and (Test-GhVersion $gh.Source)) {
        $ErrorActionPreference = "Continue"
        & $gh.Source auth status *> $null
        $signedIn = ($LASTEXITCODE -eq 0)
        if ($signedIn) {
            Write-Host "verifying the build provenance (gh attestation verify)"
            & $gh.Source attestation verify (Join-Path $tmp $archive) -R $repo --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$Version" --deny-self-hosted-runners
            $rc = $LASTEXITCODE
        }
        $ErrorActionPreference = "Stop"
        if ($signedIn) {
            if ($rc -ne 0) { throw "the build provenance of $archive does not verify; do not use this download" }
            $provenance = "build provenance verified with gh attestation verify"
        }
    }
    if ($provenance) {
        Write-Host $provenance
    } elseif ($RequireProvenance) {
        throw "provenance not checked: install cosign, or gh 2.67 or later signed in (gh auth login), or drop -RequireProvenance"
    } else {
        Write-Warning "provenance not checked (install cosign, or gh 2.67 or later signed in, to check it); checksum OK"
    }
```

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'InstallPS1|Installers' -count=1`. Expected: PASS. Where `pwsh` is installed, `TestInstallPS1Parses` runs and passes too; report whether it ran.

- [ ] **Step 5:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add install.ps1 internal/cli/installers_test.go
git commit -m "install.ps1: verify the release signature with cosign, else the attestation with gh, else warn"
```

---

## Task 7: The Action attests what it uploads, and can require a verified install

**Agent brief**
- Model: sonnet
- Read first:
  - `action.yml` (all);
  - `internal/cli/action_test.go:90-336`;
  - `docs/operations/ci-cd-gates.md:140-175`.
- Do not touch: `install.sh`.
- Depends on: Task 5 (the `GRAPHLUME_REQUIRE_PROVENANCE` variable).
- Done when: `go test ./internal/cli/ -run 'Action' -count=1` passes.

**Files:**
- Modify: `action.yml`
- Modify: `internal/cli/action_test.go`
- Modify: `docs/operations/ci-cd-gates.md` (§5)

- [ ] **Step 1: Write the failing tests.** In `internal/cli/action_test.go`:

(a) Add a bad case to the `bad` map in `TestActionNeverUsesPullRequestTargetWithPRCheckout`:

```go
		"attest grants on a pull request": "on: pull_request\npermissions:\n  contents: read\n  id-token: write\n  attestations: write\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n",
```

(b) Add a new test:

```go
// The Action attests each artifact it uploads: actions/attest over the
// digest upload-artifact reports, so `graphlume index pull` can check the
// download with `gh attestation verify`. It is best-effort (continue-on-error):
// private repositories without GitHub Enterprise Cloud cannot attest, and the
// upload must still work there.
func TestActionAttestsWhatItUploads(t *testing.T) {
	raw := repoFile(t, "action.yml")
	for _, want := range []string{
		"id: upload-index",
		"id: upload-scip",
		"subject-name: graphlume-index-${{ github.sha }}.zip",
		"subject-digest: sha256:${{ steps.upload-index.outputs.artifact-digest }}",
		"subject-name: graphlume-scip-${{ github.sha }}.zip",
		"subject-digest: sha256:${{ steps.upload-scip.outputs.artifact-digest }}",
		"GRAPHLUME_REQUIRE_PROVENANCE:",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("action.yml lacks %q", want)
		}
	}
	for _, name := range []string{"Attest Index Artifact", "Attest Compiler Index Artifact"} {
		body := stepBody(t, raw[strings.Index(raw, "\nruns:"):], name)
		for _, want := range []string{"uses: actions/attest@v4", "continue-on-error: true", "inputs.attest != 'off'"} {
			if !strings.Contains(body, want) {
				t.Errorf("step %q lacks %q", name, want)
			}
		}
	}
	// A pull_request workflow may not grant the attestation permissions; a
	// push workflow that uploads may.
	push := "on:\n  push:\n    branches: [main]\npermissions:\n  contents: read\n  id-token: write\n  attestations: write\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n"
	if p := workflowProblems("push", []byte(push)); len(p) != 0 {
		t.Errorf("a push workflow that attests was refused: %v", p)
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run 'Action' -count=1`. Expected: FAIL. `TestActionAttestsWhatItUploads` lists missing lines, and the push workflow is refused with `grants id-token: write`.

- [ ] **Step 3: Implement.**

(a) `internal/cli/action_test.go`. Add below `gateGrants`:

```go
// attestGrants are what a workflow that uploads and attests the index adds.
// Only a workflow that never runs on a pull request may grant them: an
// attestation from a pull request's code would vouch for that code.
var attestGrants = map[string]string{"id-token": "write", "attestations": "write"}
```

Change `permissionProblems` to `func permissionProblems(where string, p *yaml.Node, allowAttest bool) []string`. Its condition becomes `if v != "none" && gateGrants[k] != v && !(allowAttest && attestGrants[k] == v) {`.

In `workflowProblems`, after computing `target`, add:

```go
	onPR := target
	for _, tr := range triggers {
		onPR = onPR || tr == "pull_request"
	}
```

and pass `!onPR` to both `permissionProblems` calls.

(b) `action.yml`. Add two inputs after `index-retention-days`:

```yaml
  attest:
    description: 'auto (default): attest each uploaded artifact with actions/attest, so "graphlume index pull" and "scip pull" can verify it with gh attestation verify. The caller grants id-token: write and attestations: write; it works on public repositories and on GitHub Enterprise Cloud, and elsewhere the step warns and the upload still succeeds. off: do not attest.'
    required: false
    default: 'auto'
  verify-provenance:
    description: 'auto (default): the installer verifies the GraphLume release signature when cosign or a signed-in gh is available, and warns when neither is. require: install cosign first and fail unless the signature verifies.'
    required: false
    default: 'auto'
```

Before the `Ensure GraphLume Binary` step, add:

```yaml
    - name: Install cosign (release signature check)
      if: inputs.verify-provenance == 'require'
      uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4
```

In `Ensure GraphLume Binary`, add to `env:` `GRAPHLUME_REQUIRE_PROVENANCE: ${{ inputs.verify-provenance == 'require' && '1' || '0' }}`.

Give `Upload Index Artifact` the line `id: upload-index`, and `Upload Compiler Index Artifact` the line `id: upload-scip`. After each upload step, add:

```yaml
    - name: Attest Index Artifact
      if: inputs.upload-index == 'true' && inputs.attest != 'off' && steps.upload-index.outputs.artifact-digest != ''
      continue-on-error: true
      uses: actions/attest@v4
      with:
        subject-name: graphlume-index-${{ github.sha }}.zip
        subject-digest: sha256:${{ steps.upload-index.outputs.artifact-digest }}
```

```yaml
    - name: Attest Compiler Index Artifact
      if: inputs.upload-scip == 'true' && inputs.attest != 'off' && steps.upload-scip.outputs.artifact-digest != ''
      continue-on-error: true
      uses: actions/attest@v4
      with:
        subject-name: graphlume-scip-${{ github.sha }}.zip
        subject-digest: sha256:${{ steps.upload-scip.outputs.artifact-digest }}
```

(c) `docs/operations/ci-cd-gates.md` §5. After the first paragraph, add this text and YAML block:

````markdown
A workflow that uploads should also attest, so `graphlume index pull` can
verify where the download came from (`gh attestation verify`, on public
repositories and GitHub Enterprise Cloud). Run it on `push` only, never on a
pull request, and grant the two attestation permissions:

```yaml
name: GraphLume index

on:
  push:
    branches: [main]

permissions:
  contents: read
  id-token: write
  attestations: write

jobs:
  index:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          fail-on: none
          upload-index: true
          upload-scip: true
```

On a private repository without GitHub Enterprise Cloud the attest steps warn
and the upload still works; `index pull` then checks the run instead (event,
branch, workflow, digest) and records the index as "not attested".
````

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'Action' -count=1`. Expected: PASS. The documented push workflow above is now one of the shipped workflows, and it passes the checker.

- [ ] **Step 5:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add action.yml internal/cli/action_test.go docs/operations/ci-cd-gates.md
git commit -m "action: attest uploaded index and compiler artifacts, and optionally require a verified install"
```

---

## Task 8: `internal/proofsource` records where pulled compiler proof came from

**Agent brief**
- Model: sonnet
- Read first: `internal/enrich/state.go:85-160`, the atomic save pattern to copy.
- Do not touch: anything outside the new package.
- Done when: `go test -race ./internal/proofsource/ -count=1` passes.

**Files:**
- Create: `internal/proofsource/proofsource.go`
- Create: `internal/proofsource/proofsource_test.go`

- [ ] **Step 1: Write the failing test** `internal/proofsource/proofsource_test.go`:

```go
package proofsource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadClear(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Load(dir); ok {
		t.Fatal("Load found a record in an empty directory")
	}
	rec := Record{Origin: OriginIndexPull, Repo: "acme/shop", Commit: "0123456789abcdef0123456789abcdef01234567",
		ArtifactID: 456, RunID: 123, RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main",
		Digest: "sha256:ab", Attested: true, GHVersion: "2.97.0", PulledUnix: 1}
	if err := Save(dir, rec); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(dir)
	if !ok || got.RunID != 123 || !got.Attested || got.Version != version {
		t.Fatalf("Load = %+v, %v", got, ok)
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load(dir); ok {
		t.Fatal("record outlived Clear")
	}
	if err := Clear(dir); err != nil {
		t.Fatalf("Clear of nothing: %v", err)
	}
}

func TestLoadDistrustsWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"garbage": "{not json", "wrong version": `{"version":99,"origin":"index-pull"}`} {
		if err := os.WriteFile(Path(dir), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := Load(dir); ok {
			t.Errorf("%s: Load trusted it", name)
		}
	}
	_ = os.Remove(Path(dir))
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"origin":"index-pull","attested":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, Path(dir)); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, ok := Load(dir); ok {
		t.Error("Load followed a symbolic link")
	}
}

func TestLabelSaysWhoProvedIt(t *testing.T) {
	cases := []struct {
		rec  Record
		want string
	}{
		{Record{Origin: OriginIndexPull, Repo: "acme/shop", Commit: "0123456789abcdef0123", RunID: 123,
			RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main", Attested: true},
			"pulled from CI: an index from run 123 (.github/workflows/ci.yml, push on main) in acme/shop for commit 0123456789ab, attested"},
		{Record{Origin: OriginSCIPPull, Repo: "acme/shop", RunID: 7, Branch: "main"},
			"pulled from CI: compiler indexes from run 7 (branch main) in acme/shop, not attested"},
		{Record{Origin: OriginSnapshot, Commit: "abc"},
			"installed from a snapshot file and not checked against any CI run (pulled, unverified)"},
	}
	for _, c := range cases {
		if got := c.rec.Label(); got != c.want {
			t.Errorf("Label() =\n  %q\nwant\n  %q", got, c.want)
		}
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/proofsource/ -count=1`. Expected: FAIL (`no Go files` or undefined names).

- [ ] **Step 3: Implement** `internal/proofsource/proofsource.go`:

```go
// Package proofsource records where an index's compiler proof came from when
// it was not computed on this machine: an index or compiler indexes pulled
// from a CI run, or a snapshot file. MCP answers, SARIF and
// `verify --local-proof-only` read it, so "exact" can say whose compiler
// proved it.
//
// The record lives in .graphlume/proof-source.json. It is written atomically
// and read defensively: a missing, oversized, symlinked or unparseable file is
// "no record", never an error. It labels proof and never raises a confidence.
package proofsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	fileName = "proof-source.json"
	version  = 1
	maxBytes = 64 << 10
)

// Origin is how the proof arrived.
type Origin string

const (
	OriginIndexPull Origin = "index-pull"    // graphlume index pull
	OriginSCIPPull  Origin = "scip-pull"     // graphlume scip pull
	OriginSnapshot  Origin = "snapshot-pull" // graphlume snapshot pull --from
)

// Record is the content of proof-source.json.
type Record struct {
	Version    int    `json:"version"`
	Origin     Origin `json:"origin"`
	Repo       string `json:"repo,omitempty"`
	Commit     string `json:"commit,omitempty"`
	ArtifactID int64  `json:"artifact_id,omitempty"`
	RunID      int64  `json:"run_id,omitempty"`
	RunPath    string `json:"run_path,omitempty"`
	Event      string `json:"event,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// Digest is "sha256:<hex>" from the artifact listing, or "unavailable".
	Digest     string `json:"digest,omitempty"`
	Attested   bool   `json:"attested"`
	AttestNote string `json:"attestation_note,omitempty"`
	GHVersion  string `json:"gh_version,omitempty"`
	PulledUnix int64  `json:"pulled_unix"`
}

// Path is the record's file under indexDir (the .graphlume directory).
func Path(indexDir string) string { return filepath.Join(indexDir, fileName) }

// Label is the record in one line, for answers and reports.
func (r Record) Label() string {
	if r.Origin == OriginSnapshot {
		return "installed from a snapshot file and not checked against any CI run (pulled, unverified)"
	}
	what := "an index"
	if r.Origin == OriginSCIPPull {
		what = "compiler indexes"
	}
	var b strings.Builder
	b.WriteString("pulled from CI: " + what)
	if r.RunID > 0 {
		fmt.Fprintf(&b, " from run %d", r.RunID)
	}
	var where []string
	if r.RunPath != "" {
		where = append(where, r.RunPath)
	}
	switch {
	case r.Event != "" && r.Branch != "":
		where = append(where, r.Event+" on "+r.Branch)
	case r.Branch != "":
		where = append(where, "branch "+r.Branch)
	}
	if len(where) > 0 {
		b.WriteString(" (" + strings.Join(where, ", ") + ")")
	}
	if r.Repo != "" {
		b.WriteString(" in " + r.Repo)
	}
	if r.Commit != "" {
		c := r.Commit
		if len(c) > 12 {
			c = c[:12]
		}
		b.WriteString(" for commit " + c)
	}
	if r.Attested {
		b.WriteString(", attested")
	} else {
		b.WriteString(", not attested")
	}
	return b.String()
}

// Load reads the record, or reports ok=false when there is none or it cannot
// be trusted.
func Load(indexDir string) (Record, bool) {
	p := Path(indexDir)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxBytes {
		return Record{}, false
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name under the index directory, checked to be a regular file
	if err != nil {
		return Record{}, false
	}
	var r Record
	if err := json.Unmarshal(b, &r); err != nil || r.Version != version {
		return Record{}, false
	}
	return r, true
}

// Save writes the record atomically: a reader sees the previous record or
// this one, never part of either.
func Save(indexDir string, r Record) error {
	if fi, err := os.Lstat(indexDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("proofsource: %s is not a directory", indexDir)
	}
	r.Version = version
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(indexDir, ".proof-source-*.json")
	if err != nil {
		return fmt.Errorf("proofsource: write: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("proofsource: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, Path(indexDir))
}

// Clear removes the record; no record is not an error.
func Clear(indexDir string) error {
	if err := os.Remove(Path(indexDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
```

- [ ] **Step 4:** Run `go test -race ./internal/proofsource/ -count=1`. Expected: PASS.

- [ ] **Step 5:** `go vet ./... && golangci-lint run ./internal/proofsource/... && go test ./tests/architecture/ -count=1`. Expected: clean, PASS.

- [ ] **Step 6: Commit.**

```bash
git add internal/proofsource/
git commit -m "proofsource: record which CI run, workflow and attestation pulled compiler proof came from"
```

---

## Task 9: Attestation check: `gh attestation verify` in auto, required or off mode

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/index_artifact.go:581-625` (`ghClient`, `run`);
  - `internal/cli/compiler_progress.go:322-329` (`firstLine`);
  - this plan's correction 8.
- Do not touch: `index_artifact.go`, `scip_pull.go` (Tasks 10 and 11 wire this in).
- Done when: `go test ./internal/cli/ -run 'Attest' -count=1` passes.

**Files:**
- Create: `internal/cli/attestation.go`
- Create: `internal/cli/attestation_test.go`

Facts checked against gh 2.97.0 `gh attestation verify --help`:
- `-R/--repo <owner>/<repo>` takes no host prefix;
- the other flags used are `--signer-workflow`, `--source-ref`, `--source-digest`, `--deny-self-hosted-runners` and `--format json`;
- the command exists since gh 2.49.0, and CVE-2025-25204 affects it before 2.67.0.

- [ ] **Step 1: Write the failing test** `internal/cli/attestation_test.go`:

```go
package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeGHRunner answers --version with ver and attestation verify with
// verifyErr (nil = verified), recording the verify arguments.
func fakeGHRunner(ver string, verifyErr string, got *[]string) ghRunner {
	return func(_ context.Context, args ...string) (string, string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "gh version " + ver + " (2026-07-31)\nhttps://github.com/cli/cli/releases/tag/v" + ver + "\n", "", nil
		}
		if len(args) > 1 && args[0] == "attestation" && args[1] == "verify" {
			*got = args
			if verifyErr != "" {
				return "", verifyErr + "\n", errors.New("exit status 1")
			}
			return "[]", "", nil
		}
		return "", "unexpected", errors.New("exit status 1")
	}
}

func TestParseAttestMode(t *testing.T) {
	for in, want := range map[string]attestMode{"": attestAuto, "auto": attestAuto, "required": attestRequired, "off": attestOff} {
		if got, err := parseAttestMode(in); err != nil || got != want {
			t.Errorf("parseAttestMode(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := parseAttestMode("always"); err == nil {
		t.Error("parseAttestMode accepted always")
	}
}

func TestVerifyAttestation(t *testing.T) {
	in := attestInput{File: "/tmp/a.zip", Repo: "acme/shop", WorkflowPath: ".github/workflows/ci.yml",
		Branch: "main", Commit: "0123456789abcdef0123456789abcdef01234567"}
	ctx := context.Background()

	var args []string
	in.Mode = attestAuto
	res, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), in)
	if err != nil || !res.Attested || res.GHVersion != "2.97.0" {
		t.Fatalf("verified: %+v, %v", res, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"verify /tmp/a.zip -R acme/shop", "--signer-workflow acme/shop/.github/workflows/ci.yml",
		"--source-ref refs/heads/main", "--source-digest 0123456789abcdef0123456789abcdef01234567", "--deny-self-hosted-runners", "--format json"} {
		if !strings.Contains(joined, want) {
			t.Errorf("verify args %q lack %q", joined, want)
		}
	}

	// No attestation (a private repository without GHEC, or an Action
	// without the attest step): auto continues with a note, required refuses.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: no attestations found for subject", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "no attestation") {
		t.Errorf("auto, none found: %+v, %v", res, err)
	}
	req := in
	req.Mode = attestRequired
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: no attestations found for subject", &args), req); err == nil ||
		!strings.Contains(err.Error(), "refusing the download") {
		t.Errorf("required, none found: %v", err)
	}

	// A wrong signer verifies as a failure, with gh's own first line.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: verifying with issuer: certificate identity does not match", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "did not verify") || !strings.Contains(res.Note, "certificate identity") {
		t.Errorf("auto, mismatch: %+v, %v", res, err)
	}

	// gh too old: auto notes once, required refuses naming the version.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.60.1", "", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "2.67") {
		t.Errorf("auto, old gh: %+v, %v", res, err)
	}
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.60.1", "", &args), req); err == nil || !strings.Contains(err.Error(), "2.67") {
		t.Errorf("required, old gh: %v", err)
	}

	// No workflow run recorded for the artifact: nothing to bind the signer to.
	noRun := in
	noRun.WorkflowPath = ""
	if res, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), noRun); err != nil || res.Attested || res.Note == "" {
		t.Errorf("auto, no run: %+v, %v", res, err)
	}
	noRun.Mode = attestRequired
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), noRun); err == nil {
		t.Error("required, no run: accepted")
	}

	// off runs nothing.
	off := in
	off.Mode = attestOff
	called := false
	res, err = verifyAttestation(ctx, func(context.Context, ...string) (string, string, error) {
		called = true
		return "", "", nil
	}, off)
	if err != nil || called || res.Attested {
		t.Errorf("off: %+v, %v, called=%v", res, err, called)
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run 'Attest' -count=1`. Expected: FAIL (undefined: `ghRunner`, `attestInput`, …).

- [ ] **Step 3: Implement** `internal/cli/attestation.go`:

```go
package cli

// Attestation of pulled CI artifacts. The run checks (W1: fork, event,
// branch, workflow, conclusion, digest) are the floor and work on every
// plan. An attestation adds an unforgeable link between the artifact's
// digest, the workflow that built it and the commit, but GitHub offers it
// only on public repositories and on GitHub Enterprise Cloud. So it is
// checked in "auto" mode by default (verified when it can be, a note when it
// cannot), and "required" is the user's opt-in.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type attestMode string

const (
	attestAuto     attestMode = "auto"
	attestRequired attestMode = "required"
	attestOff      attestMode = "off"
)

func parseAttestMode(s string) (attestMode, error) {
	switch strings.TrimSpace(s) {
	case "", "auto":
		return attestAuto, nil
	case "required":
		return attestRequired, nil
	case "off":
		return attestOff, nil
	}
	return "", fmt.Errorf("%w: --attestation %q: want auto, required or off", errInvalidArgument, s)
}

// minGH is the oldest gh trusted to verify attestations: the command arrived
// in 2.49.0, and CVE-2025-25204 affects it up to (not including) 2.67.0.
const minGHMajor, minGHMinor = 2, 67

// ghRunner runs one gh command and returns its stdout and stderr.
type ghRunner func(ctx context.Context, args ...string) (stdout, stderr string, err error)

// runner adapts the pull commands' gh client.
func (c *ghClient) runner() ghRunner {
	return func(ctx context.Context, args ...string) (string, string, error) {
		return c.run(ctx, "", args...)
	}
}

type attestInput struct {
	Mode         attestMode
	File         string // the downloaded artifact zip
	Repo         string // OWNER/NAME
	WorkflowPath string // the run's workflow file, ".github/workflows/ci.yml"
	Branch       string // the run's head branch
	Commit       string // the run's head commit
}

type attestResult struct {
	Attested  bool
	GHVersion string
	// Note says what an auto check could not establish; empty when attested.
	Note string
}

var ghVersionLine = regexp.MustCompile(`gh version (\d+)\.(\d+)\.(\d+)`)

func parseGHVersion(out string) (major, minor int, ver string, ok bool) {
	m := ghVersionLine.FindStringSubmatch(out)
	if m == nil {
		return 0, 0, "", false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, m[1] + "." + m[2] + "." + m[3], true
}

// verifyAttestation checks the artifact's build-provenance attestation. It
// returns an error only in required mode; auto mode reports what it could
// not check in Note.
func verifyAttestation(ctx context.Context, gh ghRunner, in attestInput) (attestResult, error) {
	if in.Mode == attestOff {
		return attestResult{Note: "attestation check off (--attestation off)"}, nil
	}
	refuse := func(res attestResult, why string) (attestResult, error) {
		if in.Mode == attestRequired {
			return res, errors.New("refusing the download: --attestation required, and " + why)
		}
		res.Note = why
		return res, nil
	}
	if in.WorkflowPath == "" {
		return refuse(attestResult{}, "no attestation was checked: the artifact names no workflow run to bind the signer to")
	}
	out, _, err := gh(ctx, "--version")
	major, minor, ver, ok := parseGHVersion(out)
	if err != nil || !ok || major < minGHMajor || (major == minGHMajor && minor < minGHMinor) {
		found := ver
		if found == "" {
			found = "an unknown version"
		}
		return refuse(attestResult{GHVersion: ver},
			fmt.Sprintf("no attestation was checked: gh %d.%d or later is needed (found %s); run 'gh upgrade' or update gh", minGHMajor, minGHMinor, found))
	}
	args := []string{"attestation", "verify", in.File, "-R", in.Repo,
		"--signer-workflow", in.Repo + "/" + strings.TrimPrefix(in.WorkflowPath, "/"),
		"--deny-self-hosted-runners", "--format", "json"}
	if in.Branch != "" {
		args = append(args, "--source-ref", "refs/heads/"+in.Branch)
	}
	if in.Commit != "" {
		args = append(args, "--source-digest", in.Commit)
	}
	_, stderr, err := gh(ctx, args...)
	res := attestResult{GHVersion: ver}
	if err == nil {
		res.Attested = true
		return res, nil
	}
	first := firstLine(strings.TrimSpace(stderr))
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "no attestations found") || strings.Contains(lower, "http 404") ||
		strings.Contains(lower, "feature not available") {
		return refuse(res, "no attestation exists for this artifact (attestations need a public repository or "+
			"GitHub Enterprise Cloud, and the GraphLume action's attest step): "+first)
	}
	return refuse(res, "the attestation did not verify: "+first)
}
```

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'Attest' -count=1`. Expected: PASS.

- [ ] **Step 5:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/attestation.go internal/cli/attestation_test.go
git commit -m "pull: check a CI artifact's attestation with gh attestation verify, auto by default and required on request"
```

---

## Task 10: `index pull` checks the attestation and records the proof source

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/index_artifact.go:286-520` **after W1's floor-check task has landed** (`git log --oneline -- internal/cli/index_artifact.go`);
  - `internal/cli/index_artifact_test.go:120-200`;
  - `internal/cli/attestation.go`;
  - `internal/proofsource/proofsource.go`.
- Do not touch: `scip_pull.go`, `snapshot.go` (Task 11).
- Depends on: W1 (pulled-proof floor check), Task 8, Task 9, Task 13.
- Done when: `go test ./internal/cli/ -run 'IndexPull|Attest' -count=1` passes.

**About W1's names.**
- W1 adds the run lookup and decodes `workflow_run.{id, repository_id, head_repository_id, head_branch}` and the artifact `digest`.
- Use W1's names where they exist.
- If after W1 `ghArtifact` lacks `WorkflowRun.ID` or `Digest`, add them:
  - `ID int64 \`json:"id"\`` inside `WorkflowRun`;
  - `Digest string \`json:"digest"\`` on `ghArtifact`.
- If W1 exposes no run struct with `Path`, `Event` and `HeadBranch`, add the `runInfo` helper below.
- Report which of these you added.

**Files:**
- Modify: `internal/cli/index_artifact.go`
- Modify: `internal/cli/index_artifact_test.go`

- [ ] **Step 1: Extend the fake gh and write the failing tests.**

In `installFakeGH`'s script, keep W1's cases and add these lines before the `if [ "$1" = "api" ]` block:

```sh
if [ "$1" = "--version" ]; then echo "gh version ${FAKE_GH_VERSION:-2.97.0} (2026-07-31)"; exit 0; fi
if [ "$1" = "attestation" ]; then
  echo "$*" >> "$FAKE_GH_DIR/attest.log"
  if [ "${FAKE_GH_ATTEST:-none}" = ok ]; then echo '[]'; exit 0; fi
  echo "${FAKE_GH_ATTEST_ERR:-Error: no attestations found for subject}" >&2; exit 1
fi
```

Add this inside the `case "$2" in`, before `*name=*`, if W1 has not added an equivalent:

```sh
    */actions/runs/*)
      id=${2##*/}
      if [ -f "$FAKE_GH_DIR/run-$id.json" ]; then cat "$FAKE_GH_DIR/run-$id.json"; exit 0; fi
      echo "gh: Not Found (HTTP 404)" >&2; exit 1 ;;
```

Add a helper and the tests:

```go
// serveFromRun publishes zipData as artifact id of commit sha, built by
// workflow run 99 of .github/workflows/ci.yml on a push to main. The fields
// are those W1's floor check reads, so the artifact passes it.
func (f *fakeGH) serveFromRun(t *testing.T, sha string, id int, zipData []byte) {
	t.Helper()
	name := indexArtifactPrefix + sha
	list := fmt.Sprintf(`{"total_count":1,"artifacts":[{"id":%d,"name":%q,"expired":false,"created_at":"2026-01-01T00:00:00Z",`+
		`"workflow_run":{"id":99,"repository_id":1,"head_repository_id":1,"head_branch":"main","head_sha":%q}}]}`, id, name, sha)
	must(t, os.WriteFile(filepath.Join(f.dir, "list-"+name+".json"), []byte(list), 0o600))
	must(t, os.WriteFile(filepath.Join(f.dir, fmt.Sprintf("zip-%d.zip", id)), zipData, 0o600))
	run := fmt.Sprintf(`{"id":99,"path":".github/workflows/ci.yml","event":"push","head_branch":"main","head_sha":%q,"status":"completed","conclusion":"success"}`, sha)
	must(t, os.WriteFile(filepath.Join(f.dir, "run-99.json"), []byte(run), 0o600))
}

func TestIndexPullRecordsAnAttestedProofSource(t *testing.T) {
	gh := installFakeGH(t)
	t.Setenv("FAKE_GH_ATTEST", "ok")
	root := indexedRepo(t)
	sha := headOf(t, root)
	gh.serveFromRun(t, sha, 7, zipOfExport(t, exportTo(t, root)))
	other := cloneOf(t, root)
	out, err := run(t, other, "index", "pull", "--repo", "acme/shop", "--require-attestation")
	if err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	if !strings.Contains(out, "attested") {
		t.Errorf("output does not say the artifact was attested:\n%s", out)
	}
	rec, ok := proofsource.Load(filepath.Join(other, IndexDir))
	if !ok || !rec.Attested || rec.RunID != 99 || rec.RunPath != ".github/workflows/ci.yml" || rec.Origin != proofsource.OriginIndexPull || rec.Commit != sha {
		t.Fatalf("proof-source record = %+v, %v", rec, ok)
	}
	calls, _ := os.ReadFile(filepath.Join(gh.dir, "attest.log"))
	if !strings.Contains(string(calls), "--signer-workflow acme/shop/.github/workflows/ci.yml") {
		t.Errorf("attestation verify args: %s", calls)
	}
}

func TestIndexPullRequiredAttestationRefusesAnUnattestedArtifact(t *testing.T) {
	gh := installFakeGH(t)
	root := indexedRepo(t)
	sha := headOf(t, root)
	gh.serveFromRun(t, sha, 7, zipOfExport(t, exportTo(t, root)))
	other := cloneOf(t, root)
	_, err := run(t, other, "index", "pull", "--repo", "acme/shop", "--attestation", "required")
	if err == nil || !strings.Contains(err.Error(), "attestation") {
		t.Fatalf("want a refusal naming the attestation, got %v", err)
	}
	if fileExists(filepath.Join(other, IndexDir, IndexFile)) {
		t.Error("a refused pull installed the index")
	}
}

func TestIndexPullAutoAttestationContinuesAndSaysWhy(t *testing.T) {
	gh := installFakeGH(t)
	root := indexedRepo(t)
	sha := headOf(t, root)
	gh.serveFromRun(t, sha, 7, zipOfExport(t, exportTo(t, root)))
	other := cloneOf(t, root)
	out, err := run(t, other, "--json", "index", "pull", "--repo", "acme/shop")
	if err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	var rep pullReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if rep.Attested || !strings.Contains(rep.AttestationNote, "no attestation") || rep.RunID != 99 {
		t.Errorf("report = %+v", rep)
	}
	if rec, ok := proofsource.Load(filepath.Join(other, IndexDir)); !ok || rec.Attested {
		t.Errorf("record = %+v, %v", rec, ok)
	}
}

func TestIndexPullRequiredAttestationNamesTheGHVersionItNeeds(t *testing.T) {
	gh := installFakeGH(t)
	t.Setenv("FAKE_GH_VERSION", "2.60.1")
	root := indexedRepo(t)
	gh.serveFromRun(t, headOf(t, root), 7, zipOfExport(t, exportTo(t, root)))
	_, err := run(t, cloneOf(t, root), "index", "pull", "--repo", "acme/shop", "--require-attestation")
	if err == nil || !strings.Contains(err.Error(), "2.67") {
		t.Fatalf("want a refusal naming gh 2.67, got %v", err)
	}
}
```

Add `"github.com/satyendrakumarsingh/graphlume/internal/proofsource"` to the test imports.

- [ ] **Step 2:** Run `go test ./internal/cli/ -run 'IndexPullRecords|IndexPullRequired|IndexPullAuto' -count=1`. Expected: FAIL (`unknown flag: --require-attestation`, `rep.Attested undefined`).

- [ ] **Step 3: Implement in `internal/cli/index_artifact.go`.**

(a) `pullReport` gains:

```go
	RunID           int64  `json:"run_id,omitempty"`
	Attested        bool   `json:"attested"`
	AttestationNote string `json:"attestation_note,omitempty"`
```

(b) `pullOptions` gains `Attestation attestMode`.

(c) In `newIndexPullCmd`:
- declare `attestation string` and `requireAttestation bool`;
- register the flags:

```go
	cmd.Flags().StringVar(&attestation, "attestation", "auto", "check the artifact's build-provenance attestation: auto (when gh 2.67+ and GitHub support it), required, or off")
	cmd.Flags().BoolVar(&requireAttestation, "require-attestation", false, "same as --attestation required")
```

- at the start of `RunE`:

```go
			mode, err := parseAttestMode(attestation)
			if err != nil {
				return err
			}
			if requireAttestation {
				mode = attestRequired
			}
```

- pass `Attestation: mode` in `pullOptions`. Update the `Long` help: add "(7) when gh 2.67+ and GitHub can attest (public repositories, GitHub Enterprise Cloud), the artifact's attestation must name this repository's workflow run (--attestation, default auto; required refuses an unattested artifact)".

(d) The run lookup. If W1 did not add one, add this beside `lookup`:

```go
// runInfo is the part of GET repos/{r}/actions/runs/{id} the attestation and
// the proof-source record use.
type runInfo struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Event      string `json:"event"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
}

func (c *ghClient) runInfo(ctx context.Context, repo string, id int64) (runInfo, error) {
	stdout, stderr, err := c.run(ctx, "", "api", fmt.Sprintf("repos/%s/actions/runs/%d", repo, id))
	if err != nil {
		return runInfo{}, ghAPIError(repo, stderr, err)
	}
	var r runInfo
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		return runInfo{}, fmt.Errorf("could not read GitHub's workflow run %d: %w", id, err)
	}
	return r, nil
}
```

(e) In `pullIndexArtifact`, after `gh.download(...)` succeeds and before `extractIndexArtifact`, insert the code below. If W1 already fetched the run, reuse its value instead of calling `runInfo` again.

```go
	var wr runInfo
	if art.WorkflowRun.ID > 0 {
		if wr, err = gh.runInfo(ctx, repo, art.WorkflowRun.ID); err != nil {
			return nil, err
		}
	}
	steps.step("Checking the artifact's attestation")
	att, err := verifyAttestation(ctx, gh.runner(), attestInput{
		Mode: opt.Attestation, File: zipPath, Repo: repo,
		WorkflowPath: wr.Path, Branch: wr.HeadBranch, Commit: artCommit,
	})
	if err != nil {
		return nil, err
	}
```

(f) After `installIndex` succeeds and before `steps.stop()`:

```go
	digest := art.Digest
	if digest == "" {
		digest = "unavailable"
	}
	if err := proofsource.Save(filepath.Dir(dbPath), proofsource.Record{
		Origin: proofsource.OriginIndexPull, Repo: repo, Commit: artCommit, ArtifactID: art.ID,
		RunID: wr.ID, RunPath: wr.Path, Event: wr.Event, Branch: wr.HeadBranch, Digest: digest,
		Attested: att.Attested, AttestNote: att.Note, GHVersion: att.GHVersion, PulledUnix: time.Now().Unix(),
	}); err != nil {
		return nil, fmt.Errorf("the index is installed, but where its proof came from could not be recorded: %w", err)
	}
```

and add `RunID: wr.ID, Attested: att.Attested, AttestationNote: att.Note` to the returned `pullReport`. Import `internal/proofsource`, and `time` if it is not already imported.

(g) In the human output of `newIndexPullCmd`'s `RunE`, after the "Installed…" line:

```go
			if rep.Attested {
				_, _ = fmt.Fprintf(w, "Attested: the artifact's build provenance names this repository's workflow run %d.\n", rep.RunID)
			} else if rep.AttestationNote != "" {
				_, _ = fmt.Fprintf(w, "Not attested: %s.\n", rep.AttestationNote)
			}
```

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'IndexPull|Attest' -count=1`. Expected: PASS, including every pre-existing `TestIndexPull*` test. They now get the auto-mode note, because the default fake answers "no attestations found".

- [ ] **Step 5:** `go vet ./... && go test -race ./internal/cli/ -run 'IndexPull' -count=1 && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/index_artifact.go internal/cli/index_artifact_test.go
git commit -m "index pull: check the artifact's attestation (auto, or --require-attestation) and record which CI run it came from"
```

- [ ] **Step 7: MAINTAINER ACTION (manual, needs explicit approval; on the public repo only).** These settle research [unverified] items. They push and run CI, so the implementer skips them.
  1. Run a `push` workflow with `upload-index: true` and the Action's attest step on `sutrakam/graphlume`.
  2. Run `graphlume index pull --require-attestation`. It must pass, which confirms that the downloaded zip is byte-identical to the attested digest and that `--source-digest <commit>` matches.
  3. If `--source-digest` is rejected, drop that argument in `attestation.go` and its test line, and record the finding in the research doc.

---

## Task 11: `scip pull` checks the attestation too; `snapshot pull` records "pulled, unverified"

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/scip_pull.go` (all);
  - `internal/cli/snapshot.go:150-215`;
  - `internal/cli/index_artifact.go` after Task 10 (the pattern to repeat);
  - `internal/cli/scip_pull_test.go` (its fake-gh helper).
- Do not touch: `index_artifact.go` beyond what Task 10 left.
- Depends on: Task 10.
- Done when: `go test ./internal/cli/ -run 'SCIPPull|ScipPull|Snapshot' -count=1` passes.

**Files:**
- Modify: `internal/cli/scip_pull.go`, `internal/cli/scip_pull_test.go`
- Modify: `internal/cli/snapshot.go`, `internal/cli/snapshot_test.go`

- [ ] **Step 1: Write the failing tests.**

In `scip_pull_test.go`, using the same fake gh as Task 10 (`installFakeGH`, `serveFromRun` with `scipArtifactPrefix`), add `(f *fakeGH) serveSCIPFromRun`. It is identical to `serveFromRun` but names the artifact `scipArtifactPrefix + sha`, and its zip holds the test's existing SCIP artifact fixture. Use the zip builder this file already uses; find it with `grep -n "func .*zip" internal/cli/scip_pull_test.go`. Then add:

```go
func TestSCIPPullRequiredAttestationRefusesAndAutoRecords(t *testing.T) {
	// Use this file's existing fixture setup for an indexed repository with a
	// pullable SCIP artifact; publish it through serveSCIPFromRun.
	// 1. --require-attestation with FAKE_GH_ATTEST unset: error mentions
	//    "attestation"; nothing imported (the .graphlume/scip-pulled
	//    directory pipeline.PulledIndexDir names is absent).
	// 2. default mode: success; proofsource.Load(.graphlume) gives
	//    Origin scip-pull, RunID 99, Attested false.
	// 3. --from DIR --require-attestation: error mentions "--from".
}
```

Write the three cases out in full, following the existing scip pull test's setup line for line. That setup is whatever builds the fixture `.scip` and `.key` files; read the file and copy it.

In `snapshot_test.go`, add:

```go
func TestSnapshotPullRecordsPulledUnverified(t *testing.T) {
	// Reuse this file's pack-then-pull fixture: after a successful
	// `snapshot pull --from FILE --force`, proofsource.Load(<root>/.graphlume)
	// returns Origin snapshot-pull and Label() contains "pulled, unverified".
}
```

Write it out against the file's existing pack/pull helper.

- [ ] **Step 2:** Run `go test ./internal/cli/ -run 'SCIPPullRequired|SnapshotPullRecords' -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**

(a) `scip_pull.go`:
- Add the `--attestation` and `--require-attestation` flags, exactly as in Task 10, and parse the mode at the top of `RunE`.
- When `from != ""` and the mode is `attestRequired`, return `fmt.Errorf("%w: --from imports a local directory, which has no attestation to check; drop --require-attestation", errInvalidArgument)`.
- In the GitHub branch, after `gh.download(...)`, call `gh.runInfo` (when `art.WorkflowRun.ID > 0`) and then `verifyAttestation` with `File: zipPath` and `Commit: rep.Commit`, as Task 10 does.
- Store the result in locals `wr`, `att`.
- Add `RunID int64 \`json:"run_id,omitempty"\``, `Attested bool \`json:"attested"\`` and `AttestationNote string \`json:"attestation_note,omitempty"\`` to `scipPullReport`, and fill them.
- After `pipeline.ImportPulled` and the two refreshes succeed, save the record:

```go
			rec := proofsource.Record{Origin: proofsource.OriginSCIPPull, Repo: r, Commit: rep.Commit,
				ArtifactID: rep.ArtifactID, RunID: wr.ID, RunPath: wr.Path, Event: wr.Event, Branch: wr.HeadBranch,
				Attested: att.Attested, AttestNote: att.Note, GHVersion: att.GHVersion, PulledUnix: time.Now().Unix()}
			if from != "" {
				rec.AttestNote = "imported from a local directory (--from); no CI run was checked"
			}
			if err := proofsource.Save(filepath.Dir(dbPath), rec); err != nil {
				return fmt.Errorf("the compiler indexes are imported, but where they came from could not be recorded: %w", err)
			}
```

  `r` is the repository variable in the GitHub branch. Hoist `r`, `wr` and `att` above the `if from != ""` so that they are in scope.

(b) `snapshot.go`, in the pull command's `RunE`, right after `rep, err := pullSnapshot(...)` succeeds:

```go
			if err := proofsource.Save(filepath.Dir(g.DBPath()), proofsource.Record{
				Origin: proofsource.OriginSnapshot, Commit: rep.Commit, PulledUnix: time.Now().Unix(),
			}); err != nil {
				return fmt.Errorf("the snapshot is installed, but its provenance could not be recorded: %w", err)
			}
```

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'SCIPPull|ScipPull|Snapshot|IndexPull' -count=1`. Expected: PASS.

- [ ] **Step 5:** `go vet ./... && go test -race ./internal/cli/ -run 'SCIPPull|Snapshot' -count=1 && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/scip_pull.go internal/cli/scip_pull_test.go internal/cli/snapshot.go internal/cli/snapshot_test.go
git commit -m "scip pull: check the artifact's attestation and record the CI run; snapshot pull records the index as pulled, unverified"
```

---

## Task 12: Answers, SARIF and `verify` say where exact proof came from

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/mcp/provenance.go:20-70`;
  - `internal/mcp/server.go:910-960` (`provenanceFor`);
  - `internal/mcp/framing.go:1118-1140` (`metadataExtras`);
  - `internal/mcp/enrichnote_test.go`;
  - `internal/report/sarif.go:36-200`;
  - `internal/cli/report.go:125-160`;
  - `internal/cli/verify.go:76-140`.
- Do not touch: `internal/proofsource` (Task 8).
- Depends on: Task 8.
- Done when: `go test ./internal/mcp/ -run ProofSource -count=1 && go test ./internal/report/ -count=1 && go test ./internal/cli/ -run 'VerifyLocalProof|ReportSARIF' -count=1` all pass.

**Files:**
- Modify: `internal/mcp/provenance.go`, `internal/mcp/server.go`, `internal/mcp/framing.go`
- Create: `internal/mcp/proofsource_test.go`
- Modify: `internal/report/sarif.go`, `internal/report/sarif_test.go`
- Modify: `internal/cli/report.go`, `internal/cli/verify.go`
- Create: `internal/cli/verify_proof_test.go`

- [ ] **Step 1: Write the failing tests.**

`internal/mcp/proofsource_test.go`:

```go
package mcp

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
)

// An answer from an index whose compiler proof was pulled from CI says so,
// with the run and whether it was attested; one built here says nothing.
func TestAnswersSayWhereProofSourceCameFrom(t *testing.T) {
	meta := t.TempDir()
	fs := newFullServer(t, seedChain, func(d *Deps) { d.MetaDir = meta })
	before := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if strings.Contains(before, "proof source:") {
		t.Errorf("a local index claims a proof source:\n%s", before)
	}
	if err := proofsource.Save(meta, proofsource.Record{Origin: proofsource.OriginIndexPull, Repo: "acme/shop",
		RunID: 123, RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main", Attested: true}); err != nil {
		t.Fatal(err)
	}
	after := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if !strings.Contains(after, "proof source: pulled from CI: an index from run 123") || !strings.Contains(after, "attested") {
		t.Errorf("answer does not name the pulled proof:\n%s", after)
	}
}
```

Append to `internal/report/sarif_test.go`:

```go
func TestSARIFCarriesTheProofSource(t *testing.T) {
	log := BuildSARIF("1.1.0", nil, WithProofSource("pulled from CI: an index from run 9, attested"))
	if got := log.Runs[0].Properties["graphlume.proofSource"]; got != "pulled from CI: an index from run 9, attested" {
		t.Fatalf("run properties = %v", log.Runs[0].Properties)
	}
	if plain := BuildSARIF("1.1.0", nil); plain.Runs[0].Properties != nil {
		t.Errorf("a local run has properties: %v", plain.Runs[0].Properties)
	}
}
```

`internal/cli/verify_proof_test.go`:

```go
package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
)

// --local-proof-only refuses an index whose compiler proof was pulled, so a
// gate can insist that exact means "proved on this runner".
func TestVerifyLocalProofOnlyRefusesPulledProof(t *testing.T) {
	root := indexedRepo(t)
	if out, err := run(t, root, "verify", "--local-proof-only", "--changed", "shop.go"); err != nil && strings.Contains(err.Error(), "local-proof-only") {
		t.Fatalf("a local index was refused: %v\n%s", err, out)
	}
	if err := proofsource.Save(filepath.Join(root, IndexDir), proofsource.Record{Origin: proofsource.OriginIndexPull, RunID: 5}); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, root, "verify", "--local-proof-only", "--changed", "shop.go")
	if err == nil || !strings.Contains(err.Error(), "run 5") || !strings.Contains(err.Error(), proofsource.Path(filepath.Join(root, IndexDir))) {
		t.Fatalf("want a refusal naming the run and the record, got %v", err)
	}
}
```

- [ ] **Step 2:** Run the three commands from "Done when". Expected: FAIL (undefined `WithProofSource`, no `proof source:` line, unknown flag `--local-proof-only`).

- [ ] **Step 3: Implement.**

(a) `internal/mcp/provenance.go`. Add to `Provenance` after `LastAutoIndex`:

```go
	// ProofSource says where this index's compiler proof came from when it
	// was not computed on this machine (internal/proofsource): the CI run,
	// its workflow and whether the artifact was attested. Absent for proof
	// computed here.
	ProofSource string `json:"proof_source,omitempty"`
```

(b) `internal/mcp/server.go`, in `provenanceFor`, inside the `if s.deps.MetaDir != ""` block, after `p.LastAutoIndex = …`:

```go
		if rec, ok := proofsource.Load(s.deps.MetaDir); ok {
			p.ProofSource = rec.Label()
		}
```

and import `github.com/satyendrakumarsingh/graphlume/internal/proofsource`.

(c) `internal/mcp/framing.go`, in `metadataExtras`, inside `if p := r.Provenance; p != nil {` after the auto-index block:

```go
		if p.ProofSource != "" {
			b.WriteString("proof source: " + p.ProofSource + "; exact edges here were proved by that run's compiler, not on this machine\n")
		}
```

(d) `internal/report/sarif.go`:
- add `Properties map[string]string \`json:"properties,omitempty"\`` as the last field of `SARIFRun`;
- change `type sarifConfig struct{ pathPrefix string }` to `type sarifConfig struct{ pathPrefix, proofSource string }`;
- add:

```go
// WithProofSource records, as a run property, where the index's compiler
// proof came from when it was pulled (internal/proofsource), so a reviewer
// can tell local proof from CI's.
func WithProofSource(label string) SARIFOption {
	return func(c *sarifConfig) { c.proofSource = label }
}
```

- in `BuildSARIF`, after `run := SARIFRun{...}`:

```go
	if cfg.proofSource != "" {
		run.Properties = map[string]string{"graphlume.proofSource": cfg.proofSource}
	}
```

(e) `internal/cli/report.go`, in the sarif `RunE` after the path-prefix option:

```go
			if wd, err := os.Getwd(); err == nil {
				if rec, ok := proofsource.Load(filepath.Join(wd, IndexDir)); ok {
					opts = append(opts, report.WithProofSource(rec.Label()))
				}
			}
```

and import `internal/proofsource`.

(f) `internal/cli/verify.go`:
- register `cmd.Flags().Bool("local-proof-only", false, "refuse to verify against compiler proof pulled from CI or a snapshot; exact must mean proved on this machine")`;
- in `runVerify`, before `s, err := openQuery(ctx, g)`:

```go
	if localOnly, _ := cmd.Flags().GetBool("local-proof-only"); localOnly {
		dir := filepath.Join(g.Config().RepoRoot, IndexDir)
		if rec, ok := proofsource.Load(dir); ok {
			return fmt.Errorf("%w: --local-proof-only: this index's compiler proof was %s; rebuild it here "+
				"('graphlume index --full' then 'graphlume resolve') and remove %s",
				errInvalidArgument, rec.Label(), proofsource.Path(dir))
		}
	}
```

  Import `path/filepath` if it is missing, and `internal/proofsource`.

- [ ] **Step 4:** Run the "Done when" commands. Expected: PASS. Also run `go test ./internal/mcp/ -count=1 -run 'Provenance|Framing|Answers'` and `go test ./internal/report/ -count=1`. These check that no golden text broke; if a golden snapshot includes the metadata lines, it is unaffected because the new line appears only with a record.

- [ ] **Step 5:** `go vet ./... && go test -race ./internal/mcp/ ./internal/report/ -count=1 && golangci-lint run ./internal/mcp/... ./internal/report/... ./internal/cli/... && go test ./tests/architecture/ -count=1`

- [ ] **Step 6: Commit.**

```bash
git add internal/mcp/provenance.go internal/mcp/server.go internal/mcp/framing.go internal/mcp/proofsource_test.go internal/report/sarif.go internal/report/sarif_test.go internal/cli/report.go internal/cli/verify.go internal/cli/verify_proof_test.go
git commit -m "answers, SARIF and verify --local-proof-only say when exact proof came from a CI run instead of this machine"
```

---

## Task 13: `index pull` and `scip pull` obey `GRAPHLUME_OFFLINE` and the download restriction

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/security/restrict.go:40-66`;
  - `internal/config/restrictions.go:72-90`;
  - `internal/cli/index_artifact.go:398-420`;
  - `internal/cli/scip_pull.go:90-100`.
- Do not touch: other commands.
- Depends on: W1 floor-check task, because it touches the same functions. Land this after it to avoid conflicts.
- Done when: `go test ./internal/cli/ -run 'PullObeys' -count=1` passes.

**Files:**
- Modify: `internal/cli/index_artifact.go`, `internal/cli/scip_pull.go`
- Modify: `internal/cli/index_artifact_test.go`

- [ ] **Step 1: Write the failing test.**

```go
// GRAPHLUME_OFFLINE=1 forbids every download (internal/security), and the
// pull commands download from GitHub. They refused nothing.
func TestPullObeysTheDownloadRestriction(t *testing.T) {
	gh := installFakeGH(t)
	root := indexedRepo(t)
	gh.serve(t, headOf(t, root), 7, zipOfExport(t, exportTo(t, root)), false)
	other := cloneOf(t, root)
	t.Setenv("GRAPHLUME_OFFLINE", "1")
	for _, args := range [][]string{{"index", "pull", "--repo", "acme/shop"}, {"scip", "pull", "--repo", "acme/shop"}} {
		if args[0] == "scip" {
			if out, err := run(t, other, "init"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			if out, err := run(t, other, "index"); err != nil {
				t.Fatalf("index: %v\n%s", err, out)
			}
		}
		_, err := run(t, other, args...)
		if err == nil || !strings.Contains(err.Error(), "GRAPHLUME_OFFLINE") {
			t.Errorf("%v: want a refusal naming GRAPHLUME_OFFLINE, got %v", args, err)
		}
	}
	if calls, _ := os.ReadFile(filepath.Join(gh.dir, "calls.log")); len(calls) != 0 {
		t.Errorf("gh was run despite the restriction:\n%s", calls)
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run PullObeys -count=1`. Expected: FAIL (the pull succeeds, or gh is called).

- [ ] **Step 3: Implement.** In `internal/cli/index_artifact.go`, add:

```go
// refuseIfDownloadsForbidden stops a command that downloads from GitHub when
// a restriction forbids downloads (GRAPHLUME_OFFLINE=1, a user or repository
// restrictions: block, or the machine policy), before gh is run.
func refuseIfDownloadsForbidden(g *Global, what string) error {
	if by := g.Config().Restrictions.DownloadsForbiddenBy; by != "" {
		return fmt.Errorf("%s downloads from GitHub, and downloads are forbidden by %s; "+
			"build locally with 'graphlume index', or install a file you already have with 'graphlume snapshot pull --from FILE'",
			what, by)
	}
	return nil
}
```

Call it as the first statement after the existing-index check in `pullIndexArtifact`: `if err := refuseIfDownloadsForbidden(g, "graphlume index pull"); err != nil { return nil, err }`. In `scip_pull.go`, call it at the start of the `else` (GitHub) branch, before `newGHClient`: `if err := refuseIfDownloadsForbidden(g, "graphlume scip pull"); err != nil { return err }`. `scip pull --from` stays allowed.

The restriction layer names itself `environment (GRAPHLUME_OFFLINE=1)` (`internal/config/restrictions.go:77`), so the error contains `GRAPHLUME_OFFLINE`.

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'PullObeys|IndexPull|SCIPPull' -count=1`. Expected: PASS.

- [ ] **Step 5:** `go vet ./... && golangci-lint run ./internal/cli/...`

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/index_artifact.go internal/cli/scip_pull.go internal/cli/index_artifact_test.go
git commit -m "pull: index pull and scip pull refuse to download when GRAPHLUME_OFFLINE or a restriction forbids downloads"
```

---

## Task 14: The zero-egress check traces every connect, and CI and the release run it

**Agent brief**
- Model: sonnet
- Read first:
  - `scripts/verify-zero-egress.sh` (all);
  - `.github/workflows/ci.yml:148-170`;
  - `.github/workflows/release.yml:26-57` (the `verify` job).
- Do not touch: the release job's build step (Task 3), other jobs.
- Depends on: Task 3 and Task 4, which edit the same workflow files.
- Done when:
  - `bash -n scripts/verify-zero-egress.sh` passes;
  - `go test ./internal/cli/ -run ZeroEgress -count=1` passes;
  - on a machine with Docker, both of these work:
    - `scripts/verify-zero-egress.sh --model-asset <asset> --strace` prints `PASS`;
    - adding `--negative-control` to the same command exits 1 with `connect to a non-loopback address`.

**Files:**
- Modify: `scripts/verify-zero-egress.sh`
- Modify: `.github/workflows/ci.yml`, `.github/workflows/release.yml` (`verify` job)
- Create: `internal/cli/zero_egress_test.go`

- [ ] **Step 1: Write the failing structural test** `internal/cli/zero_egress_test.go`:

```go
package cli

import (
	"strings"
	"testing"
)

// The zero-egress claim is a gate, not a script someone may run: CI and the
// release run it with every connect() traced, and the negative control
// proves the trace catches a connection the program swallows.
func TestZeroEgressIsAGateThatCanFail(t *testing.T) {
	s := repoFile(t, "scripts/verify-zero-egress.sh")
	for _, want := range []string{"--strace", "--negative-control", "strace -f -qq -e trace=connect,sendto,sendmsg",
		"--cap-add SYS_PTRACE", "connect to a non-loopback address", "/dev/tcp/192.0.2.1/443"} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-zero-egress.sh lacks %q", want)
		}
	}
	for _, wf := range []string{".github/workflows/ci.yml", ".github/workflows/release.yml"} {
		y := repoFile(t, wf)
		if !strings.Contains(y, "scripts/verify-zero-egress.sh --model-asset") || !strings.Contains(y, "--strace") {
			t.Errorf("%s does not run the zero-egress gate with --strace", wf)
		}
		if !strings.Contains(y, "--negative-control") {
			t.Errorf("%s does not prove the gate can fail (--negative-control)", wf)
		}
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run ZeroEgress -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**

(a) `scripts/verify-zero-egress.sh`:

- Header usage: change it to `scripts/verify-zero-egress.sh --model-asset FILE [--arch amd64|arm64] [--strace] [--negative-control]`, and add this paragraph:

```
# --strace runs every step under strace (connect, sendto, sendmsg) and fails
# on any AF_INET/AF_INET6 address other than loopback, so an attempt the
# program swallows still fails the check; the image gains strace before the
# network is cut. --negative-control adds one step that opens a TCP connection
# and hides the error: with --strace the check must then FAIL. CI runs both.
```

- Argument loop: add `--strace) strace_on=1; shift ;;` and `--negative-control) negative=1; shift ;;`. Initialise `strace_on=0 negative=0` next to `asset=""`.

- Inside the container, replace the `step()` function with:

```bash
  n=0
  step() {
    n=$((n + 1))
    echo "== $*" | tee -a "$log"
    if [ "${ZERO_EGRESS_STRACE:-0}" = 1 ]; then
      strace -f -qq -e trace=connect,sendto,sendmsg -o "/out/strace.$n" "$@" >>"$log" 2>&1 \
        || { echo "verify-zero-egress: failed: $*" | tee -a "$log"; tail -20 "$log"; exit 1; }
    else
      "$@" >>"$log" 2>&1 || { echo "verify-zero-egress: failed: $*" | tee -a "$log"; tail -20 "$log"; exit 1; }
    fi
  }
```

- Before the existing grep for network errors, add:

```bash
  if [ "${ZERO_EGRESS_NEGATIVE:-0}" = 1 ]; then
    # A connection attempt whose error is thrown away: only the trace sees it.
    step bash -c '(exec 3<>/dev/tcp/192.0.2.1/443) 2>/dev/null; true'
  fi
  if [ "${ZERO_EGRESS_STRACE:-0}" = 1 ]; then
    if grep -h -E 'sa_family=AF_INET6?' /out/strace.* 2>/dev/null \
         | grep -v -E 'inet_addr\("127\.|inet_pton\(AF_INET6, "::1"' | tee -a "$log" | grep -q .; then
      echo "verify-zero-egress: a command tried to connect to a non-loopback address (lines above)" | tee -a "$log"
      exit 1
    fi
  fi
```

- Host side, after `image=golang:1.26.11`:

```bash
docker_args=()
if [ "$strace_on" = 1 ]; then
  # strace is installed while the network is still there, into a local image;
  # the check itself runs with --network none.
  docker build -q -t graphlume-zero-egress:strace - >/dev/null <<EOF
FROM $image
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends strace && rm -rf /var/lib/apt/lists/*
EOF
  image=graphlume-zero-egress:strace
  docker_args+=(--cap-add SYS_PTRACE -e ZERO_EGRESS_STRACE=1)
fi
[ "$negative" = 1 ] && docker_args+=(-e ZERO_EGRESS_NEGATIVE=1)
```

  Then change the `docker run` line to `docker run --rm --network none --platform "linux/$arch" "${docker_args[@]}" \`. Under `set -u` an empty array expansion is safe in bash ≥ 4.4; the CI runners ship bash 5.

(b) `.github/workflows/ci.yml`. Add a job after `build`:

```yaml
  zero-egress:
    name: zero egress (no network, every connect traced)
    needs: build
    runs-on: ubuntu-latest
    timeout-minutes: 25
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - name: fetch the pinned semantic model asset and check its digest
        shell: bash
        run: |
          set -euo pipefail
          asset=blink-code-16m-int8.glsm
          want=$(grep -o "Asset \`${asset}\`, [0-9]* bytes, SHA-256 \`[0-9a-f]*\`" THIRD_PARTY.md | sed 's/.*SHA-256 `\([0-9a-f]*\)`/\1/')
          curl -fsSL -o "$RUNNER_TEMP/$asset" "https://github.com/sutrakam/graphlume/releases/download/models-v1/$asset"
          echo "${want}  $RUNNER_TEMP/$asset" | sha256sum -c -
      - name: the gate must fail on a swallowed connection (negative control)
        shell: bash
        run: |
          set +e
          scripts/verify-zero-egress.sh --model-asset "$RUNNER_TEMP/blink-code-16m-int8.glsm" --strace --negative-control
          rc=$?
          set -e
          [ "$rc" -eq 1 ] || { echo "::error::the zero-egress gate did not catch the negative control (exit $rc)"; exit 1; }
      - name: no network used
        run: scripts/verify-zero-egress.sh --model-asset "$RUNNER_TEMP/blink-code-16m-int8.glsm" --strace
```

(c) `.github/workflows/release.yml`, `verify` job:
- raise `timeout-minutes` to `30`;
- after the `gofmt and vet` step, append the same three steps (asset, negative control, gate).

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'ZeroEgress|Action|Workflow' -count=1`, then `bash -n scripts/verify-zero-egress.sh`. Expected: PASS.

- [ ] **Step 5: Run it for real** (needs Docker; skip and report if none):

```bash
asset=/tmp/blink-code-16m-int8.glsm
curl -fsSL -o "$asset" https://github.com/sutrakam/graphlume/releases/download/models-v1/blink-code-16m-int8.glsm
scripts/verify-zero-egress.sh --model-asset "$asset" --strace; echo "exit $?"
scripts/verify-zero-egress.sh --model-asset "$asset" --strace --negative-control; echo "exit $?"
```

Expected:
- the first prints `verify-zero-egress: PASS, no network used` and `exit 0`;
- the second prints `a command tried to connect to a non-loopback address` and `exit 1`;
- if the first fails on a real connect, that is a finding: report the strace line and stop.

- [ ] **Step 6: Commit.**

```bash
git add scripts/verify-zero-egress.sh .github/workflows/ci.yml .github/workflows/release.yml internal/cli/zero_egress_test.go
git commit -m "zero-egress: trace every connect, prove the gate catches a swallowed one, and run it in CI and before a release"
```

---

## Task 15: An egress inventory every network path is listed in, and SECURITY.md points to it

**Agent brief**
- Model: sonnet
- Read first:
  - `docs/security.md:301-330`;
  - `.github/SECURITY.md` (after W1's fixes);
  - `README.md:519-531`;
  - `internal/indexer/provision.go:140-300`;
  - `internal/download/download.go:1-60`;
  - `internal/cli/serve_http.go:110-130`.
- Do not touch: the "Verifying a release" section of `.github/SECURITY.md` (W1 owns it).
- Depends on: W1 SECURITY.md task, Task 4, Task 13.
- Done when: `go test ./internal/cli/ -run EgressInventory -count=1` passes.

**Files:**
- Create: `docs/operations/egress.md`
- Modify: `.github/SECURITY.md` (the "What GraphLume does with your code" section only)
- Modify: `README.md` (the "No network." bullet only)
- Create: `internal/cli/egress_doc_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/egress_doc_test.go`:

```go
package cli

import (
	"strings"
	"testing"
)

// Every way GraphLume reaches the network is in one table, with what starts
// it and what forbids it. A new path that is not added here fails this test
// only if someone adds it to this list; the zero-egress gate (scripts/
// verify-zero-egress.sh) is what catches a path nobody listed.
func TestEgressInventoryNamesEveryNetworkPath(t *testing.T) {
	doc := repoFile(t, "docs/operations/egress.md")
	for _, want := range []string{
		"graphlume indexers install", "graphlume semantic enable", "graphlume index pull", "graphlume scip pull",
		"npm", "go install", "docker pull", "dotnet tool", "Maven", "Gradle",
		"graphlume serve --http", "--allow-remote", "OTLP", "-tags otel",
		"install.sh", "GRAPHLUME_OFFLINE", "allow_network_downloads", "~/.graphlume/network.jsonl",
		"scripts/verify-zero-egress.sh", "OAuth",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/operations/egress.md does not mention %q", want)
		}
	}
	sec := repoFile(t, ".github/SECURITY.md")
	if strings.Contains(sec, "The\none command that reaches the network") || strings.Contains(sec, "one command that reaches the network") {
		t.Error(".github/SECURITY.md still claims one command reaches the network")
	}
	if !strings.Contains(sec, "docs/operations/egress.md") {
		t.Error(".github/SECURITY.md does not link the egress inventory")
	}
	if !strings.Contains(repoFile(t, "README.md"), "docs/operations/egress.md") {
		t.Error("README.md does not link the egress inventory")
	}
}
```

- [ ] **Step 2:** Run it. Expected: FAIL (no such file).

- [ ] **Step 3: Write `docs/operations/egress.md`.** Verify each row against the code named in it before writing it; adjust the wording to what the code does, and report any mismatch.

```markdown
# Network egress inventory

Every way GraphLume reaches the network, what starts it, and what forbids it.
Indexing, resolving and answering make no request. Everything below happens
only when you run the command named, and the download restriction
(`GRAPHLUME_OFFLINE=1`, `allow_network_downloads: false` in a user or
repository `restrictions:` block, or the machine policy) forbids every row
marked "yes".

Checked as of 2026-12-02 (v1.1.0). `scripts/verify-zero-egress.sh --strace`
runs init, index, resolve, semantic search, verify, doctor and deps in a
container with no network and fails on any connect() to a non-loopback
address; CI and every release run it.

| Path | Started by | Destination | Forbidden by the restriction | Notes |
|---|---|---|---|---|
| Indexer provisioning, standalone downloads | `graphlume indexers install`, or `resolve` when you consent to install an indexer | the pinned release URL of each indexer (GitHub releases, api.nuget.org) | yes | One download client (`internal/download`), pinned by SHA-256, recorded in `~/.graphlume/network.jsonl` before sending |
| Package managers run for provisioning | the same | npm registry (`npm`), Go module proxy (`go install`), NuGet (`dotnet tool`), container registries (`docker pull`) | yes (GraphLume does not start them) | They make their own requests and honour your `.npmrc`, `GOPROXY` and Docker mirrors; not counted in `network.jsonl` |
| Builds run by compiler indexers | `resolve` with accuracy `auto`/`exact`, only for a repository you allowed to build (`accuracy.indexers.repo_builds`, `--allow-repo-build`) | whatever the project's Maven, Gradle, .NET or npm build fetches | yes (`allow_repo_build` and the download restriction) | The repository's own build runs; scip-java's Gradle wrapper downloads Gradle |
| Semantic search model | `graphlume semantic enable` (you opt in; a repository cannot) | the pinned asset at the model release URL, or a mirror you configure | yes | Verified against a SHA-256 compiled into the binary |
| Pulled CI index | `graphlume index pull` | GitHub API through your `gh` login | yes (since v1.1.0) | Checks the run and, where GitHub supports it, the attestation |
| Pulled compiler indexes | `graphlume scip pull` | the same | yes (since v1.1.0) | `--from DIR` reads a local directory and is allowed |
| Snapshots | `graphlume snapshot pull --from FILE` | none: a local file | n/a | Moving the file is up to you; see [moving snapshots](../how-to/moving-snapshots.md) |
| HTTP server (inbound) | `graphlume serve --http ADDR` | listens on ADDR; loopback unless `--allow-remote` | n/a | Tokens, Host allowlist; see [protocols](../guides/protocols.md) |
| OpenTelemetry (OTLP) | nothing in a release binary | — | n/a | The exporter is compiled only with `-tags otel`, and nothing in the binary calls `observe.Init`; there is no setting that turns it on |
| Language servers | `lsp` features you configure | whatever the server does (gopls may download modules) | no | They run with your environment |
| git | history and status | none: `git` is run read-only, never `fetch` | n/a | |
| Installers | `install.sh`, `install.ps1` | github.com releases; Sigstore/GitHub when cosign or gh verify | n/a | Outside the binary |
| MCP OAuth (future) | not implemented | the identity provider you configure | — | Design: docs/design/mcp-oauth-resource-server.md (internal) |
```

For the last row, link nothing if the design doc is excluded from publishing: `docs/design/` is in `scripts/publish-exclude.txt`, so a link would dangle. Write the row's Notes cell as "Not implemented; would reach the identity provider you configure", with no link. `publish.sh:77` refuses a reference to `docs/design/`.

- [ ] **Step 4: Edit `.github/SECURITY.md`.** Replace the paragraph from "GraphLume reads your repository and writes…" through "Your source never leaves your machine." with:

```markdown
GraphLume reads your repository and writes a SQLite index under `.graphlume/`.
Indexing, resolving and answering make no network request, and your source is
never sent anywhere. The commands that do reach the network (provisioning a
compiler indexer, the semantic model, `index pull` and `scip pull`) run only
when you start them, and `GRAPHLUME_OFFLINE=1` forbids all of them. The full
list, with what starts and what forbids each one, is the
[egress inventory](../docs/operations/egress.md); a release gate runs
GraphLume with no network and fails on any outbound connection attempt.
```

- [ ] **Step 5: Edit the `README.md` "No network." bullet** to end with: ` Every command that can reach the network, and what forbids it, is in the [egress inventory](docs/operations/egress.md).`

- [ ] **Step 6:** Run `go test ./internal/cli/ -run 'EgressInventory|Docs|Doc' -count=1`. Expected: PASS. The `Docs|Doc` filter covers any docs-link checker; fix a broken relative link if one is reported.

- [ ] **Step 7: Commit.**

```bash
git add docs/operations/egress.md .github/SECURITY.md README.md internal/cli/egress_doc_test.go
git commit -m "docs: an egress inventory lists every network path and what forbids it; SECURITY.md no longer claims there is one"
```

---

## Task 16: Outside contributions are signed off (DCO), checked on every pull request

MAINTAINER DECISION D5 (adopt) applies.

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/CONTRIBUTING.md`;
  - `internal/cli/action_test.go:150-275` (the shipped-workflow checker);
  - `scripts/publish.sh:45-73`.
- Do not touch: `scripts/publish.sh`.
- Done when: `go test ./internal/cli/ -run 'DCO|Action' -count=1` passes.

**Files:**
- Create: `.github/workflows/dco.yml`
- Modify: `.github/CONTRIBUTING.md`
- Create: `internal/cli/dco_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/dco_test.go`:

```go
package cli

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The DCO check reads a pull request's commits through the API and checks
// out nothing, so a fork's code never runs with the repository's token. It
// needs read access only.
func TestDCOWorkflowRunsNoPullRequestCode(t *testing.T) {
	raw := repoFile(t, ".github/workflows/dco.yml")
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if got := workflowTriggers(mapValue(doc.Content[0], "on")); len(got) != 1 || got[0] != "pull_request" {
		t.Errorf("dco.yml triggers = %v, want [pull_request]", got)
	}
	if strings.Contains(raw, "actions/checkout") {
		t.Error("dco.yml checks out code; it must only read commit metadata")
	}
	for _, want := range []string{"contents: read", "pull-requests: read", "Signed-off-by: $name <$email>", "git commit -s"} {
		if !strings.Contains(raw, want) {
			t.Errorf("dco.yml lacks %q", want)
		}
	}
	c := repoFile(t, ".github/CONTRIBUTING.md")
	for _, want := range []string{"Developer Certificate of Origin", "git commit -s", "https://developercertificate.org"} {
		if !strings.Contains(c, want) {
			t.Errorf("CONTRIBUTING.md lacks %q", want)
		}
	}
}
```

Check which YAML package `action_test.go` imports (`grep -n yaml internal/cli/action_test.go`) and use the same import path.

- [ ] **Step 2:** Run `go test ./internal/cli/ -run DCO -count=1`. Expected: FAIL.

- [ ] **Step 3: Create `.github/workflows/dco.yml`:**

```yaml
name: DCO

# Every commit in a pull request carries a Signed-off-by line matching its
# author: the Developer Certificate of Origin (https://developercertificate.org).
# It reads the pull request's commits through the API and checks out nothing,
# so no code from the pull request runs here.
on:
  pull_request:

permissions:
  contents: read
  pull-requests: read

jobs:
  dco:
    name: Signed-off-by on every commit
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - name: Check each commit
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          REPO: ${{ github.repository }}
          PR: ${{ github.event.pull_request.number }}
        run: |
          set -euo pipefail
          bad=0
          while IFS= read -r c; do
            sha="$(jq -r .sha <<<"$c")"
            name="$(jq -r .commit.author.name <<<"$c")"
            email="$(jq -r .commit.author.email <<<"$c")"
            msg="$(jq -r .commit.message <<<"$c")"
            if ! grep -qiF "Signed-off-by: $name <$email>" <<<"$msg"; then
              echo "::error::commit ${sha:0:12} by $name <$email> has no matching Signed-off-by line. Sign it with git commit -s (or git rebase --signoff for the whole branch) and push again."
              bad=1
            fi
          done < <(gh api "repos/$REPO/pulls/$PR/commits" --paginate --jq '.[] | @json')
          exit "$bad"
```

- [ ] **Step 4: Edit `.github/CONTRIBUTING.md`.** Add after "## Before opening a PR":

```markdown
## Sign your work (DCO)

Every commit in a pull request must be signed off under the
[Developer Certificate of Origin](https://developercertificate.org): by adding
the line, you certify you wrote the change or have the right to submit it
under the project's licence (Apache-2.0). There is no CLA.

    git commit -s -m "area: what changed"

`-s` adds `Signed-off-by: Your Name <you@example.com>`, which must match the
commit's author. A check on every pull request refuses a commit without it;
`git rebase --signoff main` fixes a whole branch.

### How a merged pull request reaches the source

This repository is published from a private tree that differs only in its Go
module path. A maintainer imports each accepted pull request into that tree
with your authorship and your `Signed-off-by` kept, adds their own
`Signed-off-by` (the Linux kernel's chain of custody), and the next
publication carries your commit. The pull request here is closed as merged.
```

Also replace the clone URL in "Getting set up" with `https://github.com/sutrakam/graphlume`. `publish.sh` already rewrites the private one, so this is a no-op in public and correct in private.

- [ ] **Step 5:** Run `go test ./internal/cli/ -run 'DCO|Action' -count=1`. Expected: PASS. `dco.yml` does not run the gate, so `workflowProblems` checks only `pull_request_target`.

- [ ] **Step 6: Commit.**

```bash
git add .github/workflows/dco.yml .github/CONTRIBUTING.md internal/cli/dco_test.go
git commit -m "contributing: pull requests are signed off under the DCO, checked on every commit without running its code"
```

- [ ] **Step 7: MAINTAINER ACTION (manual, needs explicit approval).** On `sutrakam/graphlume`:
  - after the next publish, make the `DCO / Signed-off-by on every commit` check required in the branch protection of `main`;
  - optionally install the `dcoapp/app` GitHub App instead (ISC).

---

## Task 17: `scripts/import-pr.sh` brings a public pull request into the private tree with its author and sign-off

MAINTAINER DECISION D5 applies. Correction 12 explains why this is not a plain reverse `sed`.

**Agent brief**
- Model: sonnet
- Read first:
  - `scripts/publish.sh` (all);
  - `scripts/publish-exclude.txt`;
  - this plan's correction 12;
  - `go/format` docs.
- Do not touch: `scripts/publish.sh`.
- Depends on: Task 16.
- Done when:
  - `go test ./scripts/importpr/ -count=1` passes;
  - the round trip in Step 6 prints `imported into branch import-pr-patch-…` and `export matches`.

**Files:**
- Create: `scripts/importpr/main.go`
- Create: `scripts/importpr/main_test.go`
- Create: `scripts/import-pr.sh`
- Modify: `scripts/publish-exclude.txt` (add both, as private tooling)

How it works:
1. Export HEAD with `publish.sh`.
2. `git am -3 -s` the PR's patch onto that export, exactly as the public repository holds it.
3. For each resulting commit, port every changed file back into a private worktree. Lines the commit did not touch keep their private text; added lines get the private module path back where Go needs it.
4. Commit in the private worktree with the contributor's author, date and message.
5. Prove the result: build, vet, re-export, and compare the touched files with the patched export.

- [ ] **Step 1: Write the failing tests** `scripts/importpr/main_test.go`:

```go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const privGo = `package cli

import (
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/a"
	"github.com/spf13/cobra"
)

// Version names github.com/satyendrakumarsingh/graphlume in a comment.
func Run() { fmt.Println(a.X, cobra.Command{}) }
`

// The public file, as publish.sh writes it: path renamed, imports re-sorted
// by gofmt, then a contributor adds an import and changes the body.
const pubNewGo = `package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/a"
	"github.com/sutrakam/graphlume/internal/b"
)

// Version names github.com/sutrakam/graphlume in a comment.
func Run() { fmt.Println(a.X, b.Y, cobra.Command{}) }
`

func TestPortFileGoKeepsPrivatePathsAndTakesTheChange(t *testing.T) {
	out, err := portFile([]byte(privGo), []byte(pubNewGo), true)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		`"github.com/satyendrakumarsingh/graphlume/internal/a"`,
		`"github.com/satyendrakumarsingh/graphlume/internal/b"`,
		"a.X, b.Y, cobra.Command{}",
		"// Version names github.com/satyendrakumarsingh/graphlume in a comment.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ported file lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `"github.com/sutrakam/graphlume/`) {
		t.Errorf("a public import path survived:\n%s", got)
	}
	// Publishing the result gives back exactly the public file.
	if fwd := forwardFile(got); fwd != pubNewGo {
		t.Errorf("forward(port) != public new:\n%s", fwd)
	}
}

func TestPortFileTextKeepsUntouchedLinesAndPublicReferences(t *testing.T) {
	priv := "Clone https://github.com/satyendrakumarsingh/graphlume\nREPO=sutrakam/graphlume\nold line\n"
	pubNew := "Clone https://github.com/sutrakam/graphlume\nREPO=sutrakam/graphlume\nnew line\n" +
		"go install github.com/sutrakam/graphlume/cmd/graphlume@latest\n" +
		"pkg=github.com/sutrakam/graphlume/internal/cli\n"
	out, err := portFile([]byte(priv), []byte(pubNew), false)
	if err != nil {
		t.Fatal(err)
	}
	want := "Clone https://github.com/satyendrakumarsingh/graphlume\nREPO=sutrakam/graphlume\nnew line\n" +
		"go install github.com/sutrakam/graphlume/cmd/graphlume@latest\n" +
		"pkg=github.com/satyendrakumarsingh/graphlume/internal/cli\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if forwardFile(string(out)) != pubNew {
		t.Error("forward(port) != public new")
	}
}

func TestExcludedPathsAreRefused(t *testing.T) {
	dir := t.TempDir()
	ex := filepath.Join(dir, "exclude.txt")
	if err := os.WriteFile(ex, []byte("# c\ninternal/studio/\ndocs/plans/\nscripts/publish.sh\ndocs/assets/hero-*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pats, err := readExcludes(ex)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		"internal/studio/x.go": true, "docs/plans/a.md": true, "scripts/publish.sh": true,
		"docs/assets/hero-dark.svg": true, "internal/cli/root.go": false, "scripts/publish.shx": false,
	} {
		if got := excluded(pats, p); got != want {
			t.Errorf("excluded(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestAlignIsAnLCS(t *testing.T) {
	a := []string{"1", "2", "3", "4", "5"}
	b := []string{"1", "x", "3", "5", "y"}
	from, err := align(a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{0, -1, 2, 4, -1}
	for i := range want {
		if from[i] != want[i] {
			t.Fatalf("align = %v, want %v", from, want)
		}
	}
}
```

- [ ] **Step 2:** Run `go test ./scripts/importpr/ -count=1`. Expected: FAIL (no Go files).

- [ ] **Step 3: Implement** `scripts/importpr/main.go`:

```go
// Command importpr ports one commit, applied to a public export of this
// repository, back into a private worktree. scripts/import-pr.sh drives it.
//
//	go run ./scripts/importpr -private DIR -export-new DIR -changes FILE [-exclude FILE]
//
// FILE is `git diff --name-status --no-renames` of the commit. For each
// changed path, lines the commit did not touch keep the private text; added
// lines get the private module path back where a build needs it (Go import
// paths, the module line, -X/pkg= linker paths). publish.sh's rewrite maps two
// private spellings onto one public one, so it cannot be reversed by a
// substitution alone; aligning against the private file is what keeps the
// untouched lines exact.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	privateModule = "github.com/satyendrakumarsingh/graphlume"
	publicModule  = "github.com/sutrakam/graphlume"
	maxCells      = 25_000_000
)

// forwardLine is publish.sh step 3 (its two sed expressions) on one line,
// without the gofmt pass.
func forwardLine(l string) string {
	l = strings.ReplaceAll(l, privateModule, publicModule)
	return strings.ReplaceAll(l, "satyendrakumarsingh/graphlume", "sutrakam/graphlume")
}

func forwardFile(s string) string {
	lines := splitLines(s)
	for i, l := range lines {
		lines[i] = forwardLine(l)
	}
	return strings.Join(lines, "")
}

// privateUse matches the public module path where a private build needs the
// private one: the module itself (followed by a quote, space or line end), or
// a package under internal/, pkg/, cmd/, tests/ or scripts/ (not followed by
// "@", so `go install …/cmd/graphlume@latest` stays public).
var privateUse = regexp.MustCompile(regexp.QuoteMeta(publicModule) +
	`((?:/(?:internal|pkg|cmd|tests|scripts)(?:/[A-Za-z0-9_.\-/]*)?)?)(["'` + "`" + `\s]|$)`)

func reverseLine(l string) string {
	return privateUse.ReplaceAllString(l, privateModule+"$1$2")
}

// splitLines splits after each "\n", keeping it.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// align returns, for each line of b, the index of the line of a it is
// copied from in a longest common subsequence, or -1 for a new line.
func align(a, b []string) ([]int, error) {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, m := len(am), len(bm)
	if int64(n+1)*int64(m+1) > maxCells {
		return nil, fmt.Errorf("the change is too large to align (%d x %d lines); port this file by hand", n, m)
	}
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case am[i] == bm[j]:
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
				lcs[i*w+j] = lcs[(i+1)*w+j]
			default:
				lcs[i*w+j] = lcs[i*w+j+1]
			}
		}
	}
	from := make([]int, len(b))
	for k := 0; k < pre; k++ {
		from[k] = k
	}
	i, j := 0, 0
	for j < m {
		switch {
		case i < n && am[i] == bm[j]:
			from[pre+j] = pre + i
			i++
			j++
		case i < n && lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			i++
		default:
			from[pre+j] = -1
			j++
		}
	}
	for k := 0; k < suf; k++ {
		from[len(b)-suf+k] = len(a) - suf + k
	}
	return from, nil
}

// portFile computes the private file whose export is exportNew. privateOld
// is the private file before the commit (nil for a new file).
func portFile(privateOld, exportNew []byte, goFile bool) ([]byte, error) {
	p0 := splitLines(string(privateOld))
	e0 := make([]string, len(p0))
	for i, l := range p0 {
		e0[i] = forwardLine(l)
	}
	e1 := splitLines(string(exportNew))
	from, err := align(e0, e1)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for j, l := range e1 {
		if from[j] >= 0 {
			b.WriteString(p0[from[j]])
		} else {
			b.WriteString(reverseLine(l))
		}
	}
	out := []byte(b.String())
	if goFile {
		f, err := format.Source(out)
		if err != nil {
			return nil, fmt.Errorf("gofmt: %w", err)
		}
		out = f
	}
	return out, nil
}

// readExcludes reads scripts/publish-exclude.txt's patterns.
func readExcludes(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // the repository's own exclusion list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var pats []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if line = strings.TrimSpace(line); line != "" {
			pats = append(pats, line)
		}
	}
	return pats, sc.Err()
}

// excluded applies publish.sh's three pattern forms: "dir/", "prefix*", exact.
func excluded(pats []string, p string) bool {
	for _, pat := range pats {
		switch {
		case strings.HasSuffix(pat, "/"):
			if strings.HasPrefix(p, pat) {
				return true
			}
		case strings.HasSuffix(pat, "*"):
			if strings.HasPrefix(p, strings.TrimSuffix(pat, "*")) {
				return true
			}
		case p == pat:
			return true
		}
	}
	return false
}

func run(privateDir, exportNew, changes, excludeFile string) error {
	var pats []string
	if excludeFile != "" {
		var err error
		if pats, err = readExcludes(excludeFile); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(changes) //nolint:gosec // a file import-pr.sh wrote
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		status, path, ok := strings.Cut(line, "\t")
		if !ok {
			return fmt.Errorf("cannot read change line %q", line)
		}
		if excluded(pats, path) {
			return fmt.Errorf("%s is a path the public tree leaves out (scripts/publish-exclude.txt); this pull request cannot be imported", path)
		}
		dst := filepath.Join(privateDir, filepath.FromSlash(path))
		if status == "D" {
			if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		newData, err := os.ReadFile(filepath.Join(exportNew, filepath.FromSlash(path))) //nolint:gosec // the export
		if err != nil {
			return err
		}
		old, err := os.ReadFile(dst) //nolint:gosec // the private worktree
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		goFile := strings.HasSuffix(path, ".go") && !strings.Contains(path, "/testdata/")
		out, err := portFile(old, newData, goFile)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if fi, err := os.Stat(filepath.Join(exportNew, filepath.FromSlash(path))); err == nil {
			mode = fi.Mode().Perm()
		}
		if err := os.WriteFile(dst, out, mode); err != nil { //nolint:gosec // keeps the file's own mode
			return err
		}
	}
	return nil
}

func main() {
	fs := flag.NewFlagSet("importpr", flag.ExitOnError)
	priv := fs.String("private", "", "private worktree to write into")
	exp := fs.String("export-new", "", "export tree after the commit")
	changes := fs.String("changes", "", "git diff --name-status --no-renames of the commit")
	exclude := fs.String("exclude", "", "scripts/publish-exclude.txt")
	_ = fs.Parse(os.Args[1:])
	if *priv == "" || *exp == "" || *changes == "" {
		fs.Usage()
		os.Exit(2)
	}
	if err := run(*priv, *exp, *changes, *exclude); err != nil {
		fmt.Fprintln(os.Stderr, "importpr:", err)
		os.Exit(1)
	}
}
```

- [ ] **Step 4:** Run `go test ./scripts/importpr/ -count=1`. Expected: PASS.

- [ ] **Step 5: Create `scripts/import-pr.sh`** (`chmod +x`):

```bash
#!/usr/bin/env bash
# import-pr.sh: bring a pull request from the public repository into this
# private one, keeping the contributor's author and Signed-off-by.
#
#   scripts/import-pr.sh <pr-number> [--repo sutrakam/graphlume]
#   scripts/import-pr.sh --patch FILE      (an mbox from git format-patch)
#
# It never pushes and never changes the current branch. Steps:
#   1. fetch the pull request as patches (gh pr diff --patch);
#   2. export HEAD with scripts/publish.sh and apply the patches there with
#      `git am -3 -s`, as the public repository holds them;
#   3. port each commit into a new branch in a temporary worktree
#      (scripts/importpr), with the commit's author, date and message;
#   4. build and vet the branch, export it again, and require every touched
#      file to equal the patched export.
# Then review the branch and merge it yourself.
set -euo pipefail

die() { printf 'import-pr: %s\n' "$*" >&2; exit 1; }

pr="" patch="" public="sutrakam/graphlume"
while [ $# -gt 0 ]; do
  case "$1" in
    --patch) patch="${2:-}"; shift 2 ;;
    --repo) public="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
    -*) die "unknown flag $1" ;;
    *) pr="$1"; shift ;;
  esac
done
[ -n "$pr" ] || [ -n "$patch" ] || die "usage: scripts/import-pr.sh <pr-number> | --patch FILE"

repo=$(git rev-parse --show-toplevel)
cd "$repo"
[ -z "$(git status --porcelain --untracked-files=no)" ] || die "commit or stash your changes first"

work=$(mktemp -d "${TMPDIR:-/tmp}/import-pr.XXXXXX")
cleanup() { git -C "$repo" worktree remove --force "$work/private" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT

# 1. The patches.
if [ -n "$pr" ]; then
  gh pr diff "$pr" --repo "$public" --patch > "$work/pr.mbox" || die "could not fetch pull request $pr"
else
  cp "$patch" "$work/pr.mbox"
fi
[ -s "$work/pr.mbox" ] || die "the patch is empty"

# 2. The public view of HEAD, with the pull request applied.
bash scripts/publish.sh "$work/export" >/dev/null || die "scripts/publish.sh failed on HEAD"
git -C "$work/export" init -q
git -C "$work/export" add -A
git -C "$work/export" -c user.name=export -c user.email=export@localhost commit -qm base
base=$(git -C "$work/export" rev-parse HEAD)
me_name="$(git config user.name)"; me_email="$(git config user.email)"
git -C "$work/export" -c user.name="$me_name" -c user.email="$me_email" am -3 -s "$work/pr.mbox" \
  || die "the pull request does not apply to an export of HEAD; publish HEAD first or ask for a rebase"

# 3. Port commit by commit.
branch="import-pr-${pr:-patch}-$(date +%s)"
git worktree add -q -b "$branch" "$work/private" HEAD
for c in $(git -C "$work/export" rev-list --reverse "$base"..HEAD); do
  git -C "$work/export" diff --name-status --no-renames "$c^" "$c" > "$work/changes"
  rm -rf "$work/e1"; mkdir "$work/e1"
  git -C "$work/export" archive "$c" | tar -x -C "$work/e1"
  go run ./scripts/importpr -private "$work/private" -export-new "$work/e1" \
    -changes "$work/changes" -exclude scripts/publish-exclude.txt
  git -C "$work/export" log -1 --format=%B "$c" > "$work/msg"
  git -C "$work/private" add -A
  git -C "$work/private" -c user.name="$me_name" -c user.email="$me_email" commit -q \
    --author="$(git -C "$work/export" log -1 --format='%an <%ae>' "$c")" \
    --date="$(git -C "$work/export" log -1 --format=%aI "$c")" -F "$work/msg"
done

# 4. Prove it.
(cd "$work/private" && go build ./... && go vet ./...) || die "the imported branch does not build or vet"
(cd "$work/private" && bash scripts/publish.sh "$work/check" >/dev/null) || die "the imported branch does not export"
rm -rf "$work/e1"; mkdir "$work/e1"
git -C "$work/export" archive HEAD | tar -x -C "$work/e1"
git -C "$work/export" diff --name-only --no-renames "$base" HEAD | while IFS= read -r f; do
  if [ -e "$work/e1/$f" ] || [ -e "$work/check/$f" ]; then
    cmp -s "$work/e1/$f" "$work/check/$f" || die "after import, $f exports differently from the pull request (a reverse-rewrite bug)"
  fi
done
echo "import-pr: export matches the pull request for every touched file"
echo "import-pr: imported into branch $branch (not merged, nothing pushed)"
echo "  review:  git log --format='%h %an <%ae>%n%b' HEAD..$branch"
echo "  merge:   git merge --ff-only $branch"
```

Append to `scripts/publish-exclude.txt`, under "# Local tooling and data.":

```
scripts/import-pr.sh
scripts/importpr/
```

- [ ] **Step 6: Round trip (local only, nothing pushed).**

```bash
tmp=$(mktemp -d)
bash scripts/publish.sh "$tmp/pub" >/dev/null
cd "$tmp/pub" && git init -q && git add -A && git -c user.name=base -c user.email=b@x commit -qm base
printf '\n// Contributed comment.\n' >> internal/cli/root.go
sed -i.bak 's#"github.com/sutrakam/graphlume/internal/observe"#"github.com/sutrakam/graphlume/internal/observe"\n\t_ "github.com/sutrakam/graphlume/internal/proofsource"#' internal/cli/root.go && rm internal/cli/root.go.bak
gofmt -w internal/cli/root.go
git -c user.name="Ada Contributor" -c user.email=ada@example.com commit -qam "cli: a contributed change" -s
git format-patch -1 --stdout > "$tmp/pr.mbox"
cd - >/dev/null
scripts/import-pr.sh --patch "$tmp/pr.mbox"
```

Expected: `export matches …` and `imported into branch import-pr-patch-<n>`. Then check:
- `git log -1 --format='%an <%ae>%n%b' import-pr-patch-<n>` shows `Ada Contributor <ada@example.com>` with two `Signed-off-by` lines, Ada's and the maintainer's;
- `git show import-pr-patch-<n> -- internal/cli/root.go | grep satyendrakumarsingh/graphlume/internal/proofsource` matches.

The `sed -i.bak` form works on macOS and Linux. If Task 8 has not landed, `internal/proofsource` does not exist and the build step correctly fails. In that case use `internal/enrich` instead in the sed (blank import of an existing package).

Clean up with `git branch -D import-pr-patch-<n>; rm -rf "$tmp"`.

- [ ] **Step 7:** `go vet ./scripts/... && golangci-lint run ./scripts/importpr/...`

- [ ] **Step 8: Commit.**

```bash
git add scripts/importpr/ scripts/import-pr.sh scripts/publish-exclude.txt
git commit -m "scripts: import-pr.sh brings a public pull request into the private tree with its author and sign-off, and proves the export matches"
```

---

## Task 18: server.json is a 1.1.0 template with an npm entry, and the release checks the stamped version equals the tag

**Agent brief**
- Model: sonnet
- Read first:
  - `server.json`;
  - `scripts/release/update-manifests.sh:158-197`;
  - `.github/workflows/release.yml` (the `mcp-registry` job);
  - `packaging/npm/graphlume/package.json`;
  - `packaging/mcpb/manifest.json`;
  - `internal/cli/serve_noindex.go:23-60`.
- Do not touch: `internal/cli/serve*.go` (the first-run answer already exists; correction 4).
- Depends on: Task 14 (release.yml order).
- Done when:
  - `go test ./internal/cli/ -run ServerJSON -count=1` passes;
  - `bash -n scripts/release/update-manifests.sh` passes.

**Files:**
- Modify: `server.json`, `packaging/mcpb/manifest.json`
- Modify: `scripts/release/update-manifests.sh`
- Modify: `.github/workflows/release.yml` (`mcp-registry` job)
- Create: `internal/cli/server_json_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/server_json_test.go`:

```go
package cli

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// server.json is the template the release fills: it names the release in
// CHANGELOG.md's top section (1.1.0; there is no 1.0.1), every package names
// that version, and the registry name is the npm package's mcpName.
func TestServerJSONIsTheReleaseTemplate(t *testing.T) {
	var sj struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
			Version      string `json:"version"`
			Runtime      []struct {
				Description string `json:"description"`
			} `json:"runtimeArguments"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(repoFile(t, "server.json")), &sj); err != nil {
		t.Fatal(err)
	}
	top := regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`).FindStringSubmatch(repoFile(t, "CHANGELOG.md"))
	if top == nil || sj.Version != top[1] {
		t.Fatalf("server.json version %q, CHANGELOG's latest release %v", sj.Version, top)
	}
	var mcpb struct{ Version string }
	_ = json.Unmarshal([]byte(repoFile(t, "packaging/mcpb/manifest.json")), &mcpb)
	if mcpb.Version != sj.Version {
		t.Errorf("packaging/mcpb/manifest.json version %q, server.json %q", mcpb.Version, sj.Version)
	}
	var npm struct {
		Name    string `json:"name"`
		MCPName string `json:"mcpName"`
	}
	_ = json.Unmarshal([]byte(repoFile(t, "packaging/npm/graphlume/package.json")), &npm)
	if npm.MCPName != sj.Name {
		t.Errorf("npm mcpName %q, server.json name %q", npm.MCPName, sj.Name)
	}
	tag := "v" + sj.Version
	kinds := map[string]int{}
	for _, p := range sj.Packages {
		kinds[p.RegistryType]++
		switch p.RegistryType {
		case "oci":
			if !strings.HasSuffix(p.Identifier, ":"+sj.Version) {
				t.Errorf("oci identifier %q does not end in :%s", p.Identifier, sj.Version)
			}
			for _, a := range p.Runtime {
				if strings.Contains(a.Description, "must already hold an index") {
					t.Error("the oci description says an index must exist; serve answers with how to build one")
				}
			}
		case "mcpb":
			if !strings.Contains(p.Identifier, "/"+tag+"/graphlume_"+tag+"_") {
				t.Errorf("mcpb identifier %q does not name %s", p.Identifier, tag)
			}
		case "npm":
			if p.Identifier != npm.Name || p.Version != sj.Version {
				t.Errorf("npm package %q@%q, want %q@%q", p.Identifier, p.Version, npm.Name, sj.Version)
			}
		}
	}
	if kinds["oci"] != 1 || kinds["mcpb"] != 4 || kinds["npm"] != 1 {
		t.Errorf("package kinds %v, want 1 oci, 4 mcpb, 1 npm", kinds)
	}
	wf := repoFile(t, ".github/workflows/release.yml")
	if !strings.Contains(wf, "server.json says") || !strings.Contains(wf, "npm view") {
		t.Error("the mcp-registry job does not check the stamped version against the tag, or the npm package before listing it")
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run ServerJSON -count=1`. Expected: FAIL (`server.json version "1.0.0"`).

- [ ] **Step 3: Implement.**

(a) Run the existing stamper in template mode. It writes placeholder hashes when it has no bundle checksums:

```bash
printf '' > /tmp/empty.sums
printf '%s  graphlume_v1.1.0_windows_amd64.zip\n' 0000000000000000000000000000000000000000000000000000000000000000 > /tmp/win.sums
RELEASE_DATE=2026-11-30 scripts/release/update-manifests.sh v1.1.0 /tmp/win.sums
git checkout -- packaging/scoop packaging/winget packaging/homebrew   # only server.json and the mcpb manifest are templates here
```

Then edit `server.json` by hand:
- replace the OCI runtime argument's description with `"Mounts the repository to serve at /workspace. With no index yet (.graphlume/index.db), the server still starts and every tool answers with the commands that build one."`;
- add, after the OCI package:

```json
    {
      "registryType": "npm",
      "identifier": "@sutrakam/graphlume",
      "version": "1.1.0",
      "transport": {
        "type": "stdio"
      },
      "packageArguments": [
        {
          "type": "positional",
          "value": "serve"
        }
      ]
    },
```

  Keep the four mcpb entries; their `fileSha256` is the all-zero placeholder the release fills.

(b) `scripts/release/update-manifests.sh`, in the server.json jq filter, add a branch before `else . end`:

```
       elif .registryType == "npm" then
         .version = $v
```

  Add `npm package version` to the file header's server.json line.

(c) `.github/workflows/release.yml`, `mcp-registry` job:
- set `needs: [release, bundle, image, npm]`;
- in `Fill server.json From the Release Checksums`, append:

```bash
          v="${TAG_NAME#v}"
          if [ "$(jq -r .version server.json)" != "$v" ]; then
            echo "::error::server.json says $(jq -r .version server.json), the tag is ${TAG_NAME}"; exit 1
          fi
          if ! jq -e --arg v "$v" --arg t "$TAG_NAME" '[.packages[]
                | select((.registryType == "oci" and (.identifier | endswith(":" + $v) | not))
                      or (.registryType == "mcpb" and (.identifier | contains("/" + $t + "/graphlume_" + $t + "_") | not))
                      or (.registryType == "npm" and .version != $v))] | length == 0' server.json >/dev/null; then
            echo "::error::a package in server.json does not name ${TAG_NAME}"; exit 1
          fi
          # The registry checks that an npm package exists; without NPM_TOKEN
          # the npm job built the packages and did not publish them.
          if ! npm view "@sutrakam/graphlume@${v}" version >/dev/null 2>&1; then
            echo "::notice::@sutrakam/graphlume@${v} is not on npm; listing the registry entry without it."
            jq 'del(.packages[] | select(.registryType == "npm"))' server.json > server.json.tmp && mv server.json.tmp server.json
          fi
```

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'ServerJSON|Action|Workflow' -count=1 && bash -n scripts/release/update-manifests.sh`. Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add server.json packaging/mcpb/manifest.json scripts/release/update-manifests.sh .github/workflows/release.yml internal/cli/server_json_test.go
git commit -m "registry: server.json is a 1.1.0 template with the npm package, and the release refuses one that does not name its tag"
```

---

## Task 19: A Winget job submits each release with Komac, after a first submission by hand

MAINTAINER DECISION D6 applies. `Sutrakam.GraphLume` is not in `microsoft/winget-pkgs` (404, 2026-12-02), and Komac's `update` only updates an existing package.

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/workflows/release.yml:360-420` (the homebrew job pattern);
  - `packaging/winget/*.yaml`;
  - `docs/operations/distribution.md`;
  - `docs/operations/release-checklist.md:125-140`.
- Do not touch: other jobs.
- Depends on: Task 18 (release.yml order).
- Done when: `go test ./internal/cli/ -run 'Winget|Action|Workflow' -count=1` passes.

Facts checked:
- Komac v2.17.2, released 2026-11-03.
- `komac-2.17.2-x86_64-unknown-linux-gnu.tar.gz` has SHA-256 `b03b020eec98acfb0b53e284a6e21815b884be33de6785b97e7a120f0e748966`, from the GitHub release asset `digest`.
- `komac update <id> --version --urls --release-notes-url --output --dry-run --submit`; the token comes from `GITHUB_TOKEN` (src/commands/update_version.rs).
- The README requires a **classic** PAT with `public_repo`.

**Files:**
- Modify: `.github/workflows/release.yml` (new `winget` job)
- Modify: `docs/operations/distribution.md`, `docs/operations/release-checklist.md`
- Create: `internal/cli/winget_job_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/winget_job_test.go`:

```go
package cli

import (
	"strings"
	"testing"
)

func TestReleaseSubmitsWingetWithAPinnedKomac(t *testing.T) {
	wf := repoFile(t, ".github/workflows/release.yml")
	i := strings.Index(wf, "\n  winget:\n")
	if i < 0 {
		t.Fatal("release.yml has no winget job")
	}
	job := wf[i:]
	if j := strings.Index(job[1:], "\n  ") ; j > 0 {
		// trim at the next top-level job key (two-space indent, name, colon)
		for k := j; k < len(job); k++ {
			if strings.HasPrefix(job[k:], "\n  ") && !strings.HasPrefix(job[k:], "\n   ") && k > 1 {
				job = job[:k]
				break
			}
		}
	}
	for _, want := range []string{
		"KOMAC_VERSION: \"2.17.2\"",
		"b03b020eec98acfb0b53e284a6e21815b884be33de6785b97e7a120f0e748966",
		"sha256sum -c -",
		"secrets.WINGET_TOKEN",
		"manifests/s/Sutrakam/GraphLume",
		"update Sutrakam.GraphLume",
		"--submit",
		"--dry-run",
		"permissions: {}",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("winget job lacks %q", want)
		}
	}
}
```

- [ ] **Step 2:** Run `go test ./internal/cli/ -run Winget -count=1`. Expected: FAIL (`release.yml has no winget job`).

- [ ] **Step 3: Add the job** to `release.yml` after the `scoop` job:

```yaml
  # Winget. Komac updates a package already in microsoft/winget-pkgs; the
  # first version goes in by hand (docs/operations/distribution.md#winget).
  # WINGET_TOKEN is a classic PAT with public_repo (Komac's own requirement:
  # a fine-grained token cannot open the pull request).
  winget:
    name: Winget Manifest
    needs: release
    if: ${{ needs.release.outputs.is_prerelease == 'false' }}
    runs-on: ubuntu-latest
    timeout-minutes: 15
    permissions: {}
    env:
      TAG_NAME: ${{ needs.release.outputs.tag_name }}
      KOMAC_VERSION: "2.17.2"
      KOMAC_SHA256: "b03b020eec98acfb0b53e284a6e21815b884be33de6785b97e7a120f0e748966"
      GITHUB_TOKEN: ${{ secrets.WINGET_TOKEN }}
    steps:
      - name: Install Komac (pinned)
        shell: bash
        run: |
          set -euo pipefail
          a="komac-${KOMAC_VERSION}-x86_64-unknown-linux-gnu.tar.gz"
          curl -fsSL -o "$RUNNER_TEMP/$a" "https://github.com/russellbanks/Komac/releases/download/v${KOMAC_VERSION}/$a"
          echo "${KOMAC_SHA256}  $RUNNER_TEMP/$a" | sha256sum -c -
          mkdir -p "$RUNNER_TEMP/komac" && tar -xzf "$RUNNER_TEMP/$a" -C "$RUNNER_TEMP/komac"
          komac="$(find "$RUNNER_TEMP/komac" -type f -name komac | head -n1)"
          [ -x "$komac" ] || { echo "::error::no komac binary in $a"; exit 1; }
          echo "KOMAC=$komac" >> "$GITHUB_ENV"

      - name: Submit to winget-pkgs
        shell: bash
        run: |
          set -euo pipefail
          code="$(curl -sS -o /dev/null -w '%{http_code}' https://api.github.com/repos/microsoft/winget-pkgs/contents/manifests/s/Sutrakam/GraphLume)"
          if [ "$code" = 404 ]; then
            echo "::notice::Sutrakam.GraphLume is not in winget-pkgs yet; submit the first version by hand (docs/operations/distribution.md#winget)."
            exit 0
          fi
          url="https://github.com/sutrakam/graphlume/releases/download/${TAG_NAME}/graphlume_${TAG_NAME}_windows_amd64.zip"
          args=(update Sutrakam.GraphLume --version "${TAG_NAME#v}" --urls "$url"
                --release-notes-url "https://github.com/sutrakam/graphlume/releases/tag/${TAG_NAME}"
                --output "$RUNNER_TEMP/winget")
          if [ -z "$GITHUB_TOKEN" ]; then
            echo "::notice::WINGET_TOKEN is not set; the manifest was not submitted. Run: komac ${args[*]} --submit"
            exit 0
          fi
          "$KOMAC" "${args[@]}" --dry-run
          "$KOMAC" "${args[@]}" --submit
```

- [ ] **Step 4: Docs.**

In `docs/operations/distribution.md`, add a `## Winget` section:

```markdown
## Winget

`Sutrakam.GraphLume` enters `microsoft/winget-pkgs` once, by a pull request the
winget moderators review; after that, the release's `winget` job submits each
version with Komac.

**First submission (maintainer, once, after v1.1.0 is published):**

1. `scripts/release/update-manifests.sh v1.1.0` fills `packaging/winget/` from
   the release checksums (on the public copy the URLs name sutrakam/graphlume).
2. From a Windows machine: `winget validate --manifest packaging/winget`, then
   `wingetcreate submit packaging/winget` (or, anywhere, `komac new`).
3. Wait for the pull request to merge, then add the `WINGET_TOKEN` secret: a
   classic personal access token with `public_repo`.
```

In `docs/operations/release-checklist.md:132`, change the winget row to name the `winget` job, `WINGET_TOKEN` and the first manual submission.

- [ ] **Step 5:** Run `go test ./internal/cli/ -run 'Winget|Action|Workflow|Docs' -count=1`. Expected: PASS. Then simplify the test's job-trimming loop if you find a cleaner bound. The assertion list must stay.

- [ ] **Step 6: Commit.**

```bash
git add .github/workflows/release.yml docs/operations/distribution.md docs/operations/release-checklist.md internal/cli/winget_job_test.go
git commit -m "release: a winget job submits each version with a pinned Komac once the package is in winget-pkgs"
```

- [ ] **Step 7: MAINTAINER ACTION (manual, needs explicit approval).**
  - Make the first submission as written in the docs above.
  - Create the `WINGET_TOKEN` secret.

---

## Task 20: Docs: moving snapshots with S3, ORAS or GitLab CI, and a weekly run of the ORAS recipe

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/snapshot.go:20-90` (pack writes `FILE` and `FILE.sha256`);
  - `internal/cli/snapshot.go:150-210` (pull reads `FILE.sha256` or `--sha`);
  - `.github/workflows/weekly.yml`.
- Do not touch: Go code.
- Done when: `go test ./internal/cli/ -run 'Docs|Doc|Action|Workflow' -count=1` passes.

ORAS v1.4.0 (`oras_1.4.0_linux_amd64.tar.gz`) has SHA-256 `d8e1dce2fd8ce996f1d901845b688eb0cf505a6082897606f053825bb47935d1`, from the release asset digest.

**Files:**
- Create: `docs/how-to/moving-snapshots.md`
- Modify: `.github/workflows/weekly.yml` (new job)
- Modify: `docs/USER_GUIDE.md` or the docs index that lists how-tos. Find it with `grep -rn "how-to/" docs/README.md docs/USER_GUIDE.md | head` and add one link line.

- [ ] **Step 1: Write `docs/how-to/moving-snapshots.md`:**

````markdown
# Moving snapshots between machines

GraphLume has no upload or download command for snapshots, on purpose: moving
files is what your storage tools already do, with your credentials, and
GraphLume makes no network request. `snapshot pack` writes a file and its
SHA-256; `snapshot pull --from` installs a file only after checking that
SHA-256, its contents, its schema and its integrity.

Where the SHA-256 travels with the file, it proves the file arrived intact,
not who made it. For that, pass `--sha` from a channel you trust (a CI log, a
signed release note), or sign the OCI artifact (below). `graphlume` records an
index installed this way as "pulled, unverified", and answers say so.

## Amazon S3 (or any object store)

On the machine that built the index:

```bash
graphlume snapshot pack --out graphlume-snapshot.tar.gz
sha=$(git rev-parse HEAD)
aws s3 cp graphlume-snapshot.tar.gz        "s3://BUCKET/graphlume/${sha}.tar.gz"
aws s3 cp graphlume-snapshot.tar.gz.sha256 "s3://BUCKET/graphlume/${sha}.tar.gz.sha256"
```

Elsewhere:

```bash
sha=$(git rev-parse HEAD)
aws s3 cp "s3://BUCKET/graphlume/${sha}.tar.gz"        graphlume-snapshot.tar.gz
aws s3 cp "s3://BUCKET/graphlume/${sha}.tar.gz.sha256" graphlume-snapshot.tar.gz.sha256
graphlume snapshot pull --from graphlume-snapshot.tar.gz
graphlume index   # catch up with anything changed since
```

## An OCI registry, with ORAS

```bash
graphlume snapshot pack --out graphlume-snapshot.tar.gz
oras push "registry.example.com/team/graphlume-index:$(git rev-parse HEAD)" \
  graphlume-snapshot.tar.gz:application/vnd.graphlume.snapshot.v1.tar+gzip \
  graphlume-snapshot.tar.gz.sha256:text/plain
```

```bash
oras pull "registry.example.com/team/graphlume-index:$(git rev-parse HEAD)" -o .
graphlume snapshot pull --from graphlume-snapshot.tar.gz
```

To prove who pushed it, sign the artifact's digest with
`cosign sign registry.example.com/team/graphlume-index@sha256:<digest>` and
verify with `cosign verify` before pulling.

## GitLab CI artifacts

```yaml
graphlume-index:
  stage: build
  image: golang:1.26
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh -s -- --dir "$CI_PROJECT_DIR/bin" --version v1.1.0
    - export PATH="$CI_PROJECT_DIR/bin:$PATH"
    - graphlume init && graphlume index && graphlume resolve
    - graphlume snapshot pack --out graphlume-snapshot.tar.gz
  artifacts:
    paths:
      - graphlume-snapshot.tar.gz
      - graphlume-snapshot.tar.gz.sha256
    expire_in: 30 days
```

On a laptop, with a token that can read the project's job artifacts:

```bash
curl -fsSL --header "PRIVATE-TOKEN: $GITLAB_TOKEN" -o artifacts.zip \
  "https://gitlab.example.com/api/v4/projects/PROJECT_ID/jobs/artifacts/main/download?job=graphlume-index"
unzip -o artifacts.zip
graphlume snapshot pull --from graphlume-snapshot.tar.gz
```

## GitHub Actions

Use the GraphLume action's `upload-index` and `graphlume index pull`, which
check the workflow run and, where GitHub supports it, the artifact's
attestation: see [CI/CD gates](../operations/ci-cd-gates.md#5-share-the-index-the-gate-builds).
````

- [ ] **Step 2: Add a weekly job** to `.github/workflows/weekly.yml`:

```yaml
  snapshot-transport:
    name: snapshot transport recipe (ORAS, local registry)
    if: github.event_name == 'schedule' || github.triggering_actor == 'satyendrakumarsingh'
    runs-on: ubuntu-latest
    timeout-minutes: 20
    services:
      registry:
        image: registry:2
        ports: ["5000:5000"]
    env:
      ORAS_VERSION: "1.4.0"
      ORAS_SHA256: "d8e1dce2fd8ce996f1d901845b688eb0cf505a6082897606f053825bb47935d1"
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - name: install oras (pinned)
        shell: bash
        run: |
          set -euo pipefail
          a="oras_${ORAS_VERSION}_linux_amd64.tar.gz"
          curl -fsSL -o "$RUNNER_TEMP/$a" "https://github.com/oras-project/oras/releases/download/v${ORAS_VERSION}/$a"
          echo "${ORAS_SHA256}  $RUNNER_TEMP/$a" | sha256sum -c -
          tar -xzf "$RUNNER_TEMP/$a" -C "$RUNNER_TEMP" oras
      - name: pack, push, pull, install
        shell: bash
        working-directory: fixtures/payment-platform
        run: |
          set -euo pipefail
          go build -o "$RUNNER_TEMP/graphlume" ../../cmd/graphlume
          gl="$RUNNER_TEMP/graphlume"; oras="$RUNNER_TEMP/oras"
          git init -q && git add -A && git -c user.name=t -c user.email=t@t commit -qm fixture
          "$gl" init && "$gl" index && "$gl" resolve
          "$gl" snapshot pack --out "$RUNNER_TEMP/out/graphlume-snapshot.tar.gz"
          cd "$RUNNER_TEMP/out"
          "$oras" push --plain-http localhost:5000/graphlume-index:weekly \
            graphlume-snapshot.tar.gz:application/vnd.graphlume.snapshot.v1.tar+gzip \
            graphlume-snapshot.tar.gz.sha256:text/plain
          mkdir -p "$RUNNER_TEMP/in" && cd "$RUNNER_TEMP/in"
          "$oras" pull --plain-http localhost:5000/graphlume-index:weekly -o .
          cd "$GITHUB_WORKSPACE/fixtures/payment-platform"
          "$gl" snapshot pull --from "$RUNNER_TEMP/in/graphlume-snapshot.tar.gz" --force
          "$gl" status | grep -qE "Index: +(READY|DEGRADED)"
```

`snapshot pack --out` to a non-existent directory may fail. If it does, add `mkdir -p "$RUNNER_TEMP/out"` before it.

- [ ] **Step 3:** Run `go test ./internal/cli/ -run 'Docs|Doc|Action|Workflow' -count=1` (the docs-yaml and link checks). Expected: PASS. The GitLab YAML block has no `jobs:` key, so the workflow checker treats it as a snippet.

- [ ] **Step 4: Commit.**

```bash
git add docs/how-to/moving-snapshots.md .github/workflows/weekly.yml docs/USER_GUIDE.md
git commit -m "docs: move snapshots with S3, ORAS or GitLab artifacts; a weekly job runs the ORAS recipe"
```

---

## Task 21: Launch copy states only what is checkable

MAINTAINER DECISIONS D8 and D9 apply.

**Agent brief**
- Model: sonnet
- Read first:
  - `README.md:481-531`;
  - `BENCHMARKS.md:125-160` (the dated cold-index table and "3 to 6");
  - `NOTICE`;
  - `.github/SECURITY.md` after Task 15;
  - `docs/rfc-review/research/security-launch.md` §10.
- Do not touch: `BENCHMARKS.md` numbers, `docs/rfc-review/`.
- Depends on: Task 15; W1's doc-claims task, which removes "sub-millisecond" from `docs/DESIGN_AND_ARCHITECTURE.md:186` and `docs/WHY_NOT_VECTOR_RAG.md:138`, among others.
- Done when: `go test ./internal/cli/ -run 'DocsMakeNoBannedClaims|Docs|Doc' -count=1` passes.

**Files:**
- Modify: `README.md`
- Create: `AUTHORS`, `TRADEMARKS.md`
- Modify: `.github/SECURITY.md` (new "Response targets" section)
- Create: `internal/cli/docs_claims_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/docs_claims_test.go`:

```go
package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Shipped docs make no claim the project has not measured or does not meet.
// Internal and research documents (excluded from publishing) may discuss
// these phrases; published ones may not use them.
func TestShippedDocsMakeNoBannedClaims(t *testing.T) {
	banned := []*regexp.Regexp{
		regexp.MustCompile(`(?i)sub-?millisecond`),
		regexp.MustCompile(`(?i)\bsub-ms\b`),
		regexp.MustCompile(`<\s?1\s?ms`),
		regexp.MustCompile(`(?i)SLSA (Build )?(L|Level )3`),
		regexp.MustCompile(`(?i)blocks? enterprise`),
	}
	skip := []string{"docs/rfc-review/", "docs/plans/", "docs/design/", "docs/verification/", "docs/superpowers/",
		"docs/concepts/", "docs/internal/", "docs/architecture-gtm-audit", "docs/competitive-cto-strategy",
		"docs/architecture-and-implementation.md", "docs/scaling-challenges-for-architect-review.md", "CHANGELOG.md"}
	root := filepath.Join("..", "..")
	var files []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && (rel == ".git" || rel == "dist" || strings.Contains(rel, "node_modules")) {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(rel, ".md") {
			for _, s := range skip {
				if strings.HasPrefix(rel, s) {
					return nil
				}
			}
			files = append(files, rel)
		}
		return nil
	})
	for _, f := range files {
		for i, line := range strings.Split(repoFile(t, f), "\n") {
			for _, re := range banned {
				if re.MatchString(line) {
					t.Errorf("%s:%d makes a banned claim (%s): %s", f, i+1, re, strings.TrimSpace(line))
				}
			}
		}
	}
	readme := repoFile(t, "README.md")
	for _, want := range []string{"## When not to use GraphLume", "SLSA Build L2", "AUTHORS", "TRADEMARKS.md"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md lacks %q", want)
		}
	}
	if !strings.Contains(repoFile(t, ".github/SECURITY.md"), "## Response targets") {
		t.Error("SECURITY.md has no response targets")
	}
}
```

`docs/concepts/` is in the skip list because it is excluded from publishing (`scripts/publish-exclude.txt`).

- [ ] **Step 2:** Run `go test ./internal/cli/ -run DocsMakeNoBannedClaims -count=1`. Expected: FAIL. It lists README gaps, plus any banned lines W1 has not yet removed; report those to W1 rather than editing them here if W1 has not landed.

- [ ] **Step 3: Write.**

(a) `README.md`. Add after the "How it compares" section and its link line:

```markdown
## When not to use GraphLume

- **When a cold index must be fast.** GraphLume's first index is 3 to 6 times
  slower than the fastest tool in our comparison (prometheus: 42.7 s against
  7.6 s; GraphLume's own source: 19.8 s against 8.1 s), because it resolves
  references across files before it answers. Incremental updates after that
  are fast. Method, versions and hardware: [BENCHMARKS.md](BENCHMARKS.md).
- **When grep answers the question.** On a small single-language project, or
  for a string search, `rg` is simpler and has no index to keep.
- **When you need every edge proven.** Without a compiler indexer for a
  language, edges are heuristic (`high`, `medium`, `low`) and say so; `exact`
  needs the language's SCIP indexer, and for Java and C# that runs your build.
- **When you want refactoring.** GraphLume reads code and reports on changes;
  it does not edit code. Use your IDE's language server for renames.
```

In "Security and privacy", change the "Verifiable releases" bullet to begin: `**Verifiable releases.** Every release ships SHA-256 checksums signed with Sigstore, signed build provenance (SLSA Build L2) and CycloneDX SBOMs; the installers verify the signature when cosign or gh is installed.`

In "Contributing and license", append: `Licensed under the Apache License 2.0 (as of 2026-12-02; the licence of each release is the one in its LICENSE file). The project's authors are listed in [AUTHORS](AUTHORS); the GraphLume name and marks are covered in [TRADEMARKS.md](TRADEMARKS.md).` Merge this with the existing licence sentence rather than repeating it.

(b) `AUTHORS`:

```
# GraphLume authors

"The GraphLume Authors" in NOTICE and in source headers means the people
below and every contributor whose commits are in this repository's history
(git log). Contributions are accepted under the Developer Certificate of
Origin; see .github/CONTRIBUTING.md.

Satyendra Singh <hi@satyendra.dev>
```

(c) `TRADEMARKS.md`:

```markdown
# Trademarks

"GraphLume" and the GraphLume logo are names and marks of the project's
authors. The Apache License 2.0 grants rights to the code, not to the name
(Apache-2.0 §6).

You may say that your product uses, works with or is built on GraphLume, and
you may ship unmodified GraphLume releases under the name. A modified build,
or a product or service offered under the GraphLume name or logo in a way that
suggests it is the official project, needs permission: open an issue.
```

(d) `.github/SECURITY.md`, after "Reporting a vulnerability", add the section below. MAINTAINER DECISION D9 sets the number; 30 is the proposal.

```markdown
## Response targets

- Acknowledgement within 3 working days, assessment within 10.
- For a confirmed high or critical issue, a fixed release within 30 days of
  confirmation; we will tell you if we cannot meet that, and why.
- We request a CVE through GitHub's security advisory for every confirmed
  vulnerability in a released version, and credit the reporter unless asked
  not to.
```

Then remove the now-duplicated "Expect an acknowledgement…" sentence above it.

- [ ] **Step 4:** Run `go test ./internal/cli/ -run 'DocsMakeNoBannedClaims|Docs|Doc' -count=1`. Expected: PASS, once W1's claim removals have landed.

- [ ] **Step 5: Commit.**

```bash
git add README.md AUTHORS TRADEMARKS.md .github/SECURITY.md internal/cli/docs_claims_test.go
git commit -m "docs: say when not to use GraphLume, name the authors and the mark, set security response targets, and ban unmeasured claims"
```

---

## Task 22: A weekly job runs the documented verify commands against the latest public release

**Agent brief**
- Model: sonnet
- Read first:
  - `docs/operations/verifying-a-release.md` and `.github/SECURITY.md` (after W1 fixes the commands);
  - `.github/workflows/weekly.yml` (after Task 20).
- Do not touch: the docs' commands. If they disagree with the script, report it to W1.
- Depends on: W1 SECURITY.md task, Task 5, Task 20.
- Done when:
  - `bash -n scripts/release/verify-published.sh` passes;
  - `go test ./internal/cli/ -run VerifyPublished -count=1` passes.

**Files:**
- Create: `scripts/release/verify-published.sh`
- Modify: `.github/workflows/weekly.yml`
- Create: `internal/cli/verify_published_test.go`

- [ ] **Step 1: Write the failing test.** It asserts that the script runs the same two commands the docs publish, flag for flag:

```go
package cli

import (
	"strings"
	"testing"
)

// The verify commands in the docs are run for real every week by
// scripts/release/verify-published.sh. F7 (a broken --repo form in
// SECURITY.md) would have failed this.
func TestVerifyPublishedRunsTheDocumentedCommands(t *testing.T) {
	s := repoFile(t, "scripts/release/verify-published.sh")
	for _, want := range []string{
		"cosign verify-blob",
		`--certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${TAG}"`,
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		`gh attestation verify "$ARCHIVE" --repo "$REPO"`,
		`--signer-workflow "${REPO}/.github/workflows/release.yml"`,
		`--source-ref "refs/tags/${TAG}"`,
		"--deny-self-hosted-runners",
		"install.sh",
		"verified with cosign",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-published.sh lacks %q", want)
		}
	}
	for _, doc := range []string{"docs/operations/verifying-a-release.md", ".github/SECURITY.md"} {
		d := repoFile(t, doc)
		if strings.Contains(d, "--repo github.com/") {
			t.Errorf("%s uses the --repo github.com/OWNER/NAME form gh rejects", doc)
		}
		if strings.Contains(d, "gh attestation verify") && !strings.Contains(d, "--signer-workflow") {
			t.Errorf("%s verifies an attestation without pinning the signer workflow", doc)
		}
	}
	if !strings.Contains(repoFile(t, ".github/workflows/weekly.yml"), "scripts/release/verify-published.sh") {
		t.Error("weekly.yml does not run verify-published.sh")
	}
}
```

- [ ] **Step 2:** Run it. Expected: FAIL (no script).

- [ ] **Step 3: Create `scripts/release/verify-published.sh`** (`chmod +x`):

```bash
#!/usr/bin/env bash
# verify-published.sh: run the verification commands the docs publish
# (docs/operations/verifying-a-release.md, .github/SECURITY.md) against a
# published release, then install it with install.sh and require the
# installer to verify the signature.
#
#   scripts/release/verify-published.sh [TAG]     (default: the latest release)
#
# Needs gh (signed in), cosign, sha256sum and curl.
set -euo pipefail
REPO="${REPO:-sutrakam/graphlume}"
TAG="${1:-$(gh release view --repo "$REPO" --json tagName --jq .tagName)}"
ARCHIVE="graphlume_${TAG}_linux_amd64.tar.gz"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cd "$work"
gh release download "$TAG" --repo "$REPO" --pattern "$ARCHIVE" --pattern SHA256SUMS --pattern SHA256SUMS.sigstore.json

cosign verify-blob \
  --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
gh attestation verify "$ARCHIVE" --repo "$REPO" \
  --signer-workflow "${REPO}/.github/workflows/release.yml" \
  --source-ref "refs/tags/${TAG}" --deny-self-hosted-runners

root=$(cd "$(dirname "$0")/../.." && pwd)
out=$(sh "$root/install.sh" --dir "$work/bin" --version "$TAG" --require-provenance 2>&1)
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q "verified with cosign" || { echo "verify-published: install.sh did not verify the signature" >&2; exit 1; }
echo "verify-published: ${TAG} verifies as documented"
```

  The installer test only accepts the published tag once Task 5 has shipped in a release. Before v1.1.0 is published, the install.sh step runs the *repository's* install.sh against an older tag. That works, because the installer is backward compatible: every release since v1.0.0 has the bundle.

- [ ] **Step 4: Add a weekly job:**

```yaml
  published-release:
    name: verify the latest release as documented
    if: github.event_name == 'schedule' || github.triggering_actor == 'satyendrakumarsingh'
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v7
      - uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4
      - name: run the documented commands
        env:
          GH_TOKEN: ${{ github.token }}
        run: scripts/release/verify-published.sh
```

- [ ] **Step 5:** Run `bash -n scripts/release/verify-published.sh && go test ./internal/cli/ -run 'VerifyPublished|Action|Workflow' -count=1`. Expected: PASS.

- [ ] **Step 6: Run it locally once,** if `cosign` is installed and `gh` is signed in: `scripts/release/verify-published.sh v1.0.0`. Expected: ends with `v1.0.0 verifies as documented`. Report the output either way.

- [ ] **Step 7: Commit.**

```bash
git add scripts/release/verify-published.sh .github/workflows/weekly.yml internal/cli/verify_published_test.go
git commit -m "release: a weekly job runs the documented verify commands and a provenance-checked install against the latest release"
```

---

## Task 23: Design note for MCP OAuth 2.1 (deferred; no code)

**Agent brief**
- Model: sonnet
- Read first:
  - `docs/rfc-review/research/security-launch.md` §2-§3;
  - `$(go env GOMODCACHE)/github.com/modelcontextprotocol/go-sdk@v1.8.0/auth/auth.go:40-200`;
  - `internal/cli/serve_http.go:20-60, 230-260`;
  - `internal/mcp/scope.go`.
- Do not touch: code.
- Done when: the file exists and names the trigger, the SDK functions with their verified signatures, the flags, and the test list.

**Files:**
- Create: `docs/design/mcp-oauth-resource-server.md` (`docs/design/` is excluded from publishing)

- [ ] **Step 1: Write the note** with these sections. Fill each from the sources named. Do not invent SDK names: copy them from `auth.go`.
  1. **Status:** deferred (final-review §3.3). Not started until a trigger fires.
  2. **Trigger (any one):**
     - a supported shared team server;
     - users ask for a header-less remote client (ChatGPT) without the W1 path-token opt-in;
     - an enterprise asks for SSO-bound access.
  3. **Shape:**
     - resource server only, never an authorization server;
     - JWT access tokens validated locally against the IdP's JWKS (`iss`; `aud` = the canonical server URI, strict compare; `exp`/`nbf` ±60 s; scope);
     - RFC 7662 introspection only if asked;
     - no token passthrough;
     - never accept a token in a path or query;
     - log `sub` and a token hash only.
  4. **SDK pieces, verified in go-sdk v1.8.0 (`go.mod:11`):**
     - `auth.RequireBearerToken(verifier TokenVerifier, opts *RequireBearerTokenOptions) func(http.Handler) http.Handler`, with `RequireBearerTokenOptions{ResourceMetadataURL, Scopes, …}` (`auth/auth.go:44,97`);
     - `auth.ProtectedResourceMetadataHandler(*oauthex.ProtectedResourceMetadata) http.Handler` (`auth/auth.go:188`);
     - `github.com/golang-jwt/jwt/v5` is already in `go.sum`;
     - JWKS fetch and cache in-house, about 150 lines, or `coreos/go-oidc` (not in the graph; measure its transitive size first).
  5. **Flags:**
     - `serve --http … --oauth-issuer URL --oauth-audience URL [--oauth-scopes graphlume:read]`;
     - mutually exclusive with `--tokens-file`;
     - refused on a non-HTTPS public base URL unless the Host is loopback.
  6. **Discovery:** `/.well-known/oauth-protected-resource`, plus the path-suffixed variant RFC 9728 §3.1 defines for `/mcp`.
  7. **Authorisation:** map `sub` and scopes onto the existing team scopes in `internal/mcp/scope.go`.
  8. **Egress:** this mode reaches the IdP. Add it to `docs/operations/egress.md` as opt-in when built.
  9. **Tests:**
     - a loopback test IdP signing JWTs with a generated key and serving JWKS;
     - wrong `aud` → 401;
     - expired → 401;
     - missing scope → 403 `insufficient_scope` with `resource_metadata`;
     - token in path → 401;
     - PRM document shape per RFC 9728;
     - then one manual interop run against a dev IdP tenant.
  10. **Effort and risk:** M, medium; a security review before shipping.

- [ ] **Step 2: Commit.**

```bash
git add docs/design/mcp-oauth-resource-server.md
git commit -m "design: MCP OAuth as a resource server, with the trigger that starts it and the tests it must pass"
```

---

## Task 24 (later, after v1.1.0 ships): SLSA Build L3 through a reusable build workflow

MAINTAINER DECISION D10. Do not start before v1.1.0 is published. Keep "SLSA Build L2" in every doc until an external reviewer agrees that L3 is met. GitHub's own phrasing is that reusable workflows "can provide isolation".

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/workflows/release.yml:59-205` (`release` job) and `:230-313` (`provenance` job);
  - `internal/cli/installers_test.go:35-69` (it reads archive names from release.yml);
  - GitHub docs, "Using artifact attestations and reusable workflows to achieve SLSA v1 Build Level 3".
- Do not touch: the channel jobs after `provenance`.
- Depends on: Task 19 (last release.yml edit), and v1.1.0 shipped.
- Done when:
  - `go test ./internal/cli/ -run 'Installers|ReleaseShips|ReleaseTargets|Action|Workflow' -count=1` passes, with the tests reading the build lines from the new file;
  - a `workflow_dispatch` dry run on a pre-release tag is a **MAINTAINER ACTION**.

**Files:**
- Create: `.github/workflows/build-release.yml`
- Modify: `.github/workflows/release.yml`, `install.sh`, `install.ps1`, `scripts/release/verify-published.sh`, `docs/operations/verifying-a-release.md`
- Modify: `internal/cli/installers_test.go`, `internal/cli/thirdparty_test.go`, `internal/cli/release_licences_test.go` (read the build file)

- [ ] **Step 1: Move the build.** Create `.github/workflows/build-release.yml` with:
  - `on: workflow_call` and `inputs: { version: { type: string, required: true } }`;
  - one job with `permissions: { contents: read, id-token: write, attestations: write }`;
  - these steps:
    - checkout with `fetch-depth: 0`;
    - `actions/setup-go@v7` with **`cache: false`** (correction 7);
    - the licence-gate steps from Task 3;
    - the whole `Cross-compile …` step body, unchanged;
    - `Verify Version Stamp`;
    - `actions/attest@v4` with `subject-path` over `dist/*.tar.gz dist/*.zip dist/graphlume.exe`;
    - `actions/upload-artifact@v7` named `graphlume-release-${{ inputs.version }}`.

  In `release.yml`:
  - `release` becomes a caller: a `build` job `uses: ./.github/workflows/build-release.yml` with `version` from a small `vars` job that keeps today's `Resolve Version and Tag` step;
  - then a `publish` job that downloads the artifact and runs `Release Notes` and `Publish GitHub Release`;
  - the `provenance` job keeps cosign signing of `SHA256SUMS`, so the cosign identity (release.yml@tag) and the installers' cosign branch are unchanged. It drops its own archive attestation, because the build attested;
  - every `needs: release` becomes `needs: publish`, and the outputs move to `vars`.

- [ ] **Step 2: Signer workflow.** The archives' attestation is now signed by `build-release.yml`:
  - in `install.sh`, `install.ps1` and `verify-published.sh`, change `--signer-workflow "${REPO}/.github/workflows/release.yml"` to `.../build-release.yml`;
  - update `verifying-a-release.md`'s "Which identity signed what" table;
  - keep a note that releases before the change use `release.yml`.

- [ ] **Step 3: Tests.** Change `workflowArchives` and `TestReleaseTargetsMatchTheWorkflow` to read `.github/workflows/build-release.yml`, and update the expected strings in Tasks 5, 6 and 22 accordingly. Run the "Done when" command. Expected: PASS.

- [ ] **Step 4: Commit.**

```bash
git add .github/workflows/build-release.yml .github/workflows/release.yml install.sh install.ps1 scripts/release/verify-published.sh docs/operations/verifying-a-release.md internal/cli/installers_test.go internal/cli/thirdparty_test.go internal/cli/release_licences_test.go
git commit -m "release: build and attest in a reusable workflow with no build cache, toward SLSA Build L3"
```

- [ ] **Step 5: MAINTAINER ACTION (manual, needs explicit approval).**
  - Dispatch the release workflow on a pre-release tag (`v1.2.0-rc.1`).
  - Then run `scripts/release/verify-published.sh v1.2.0-rc.1`.
  - Ask an external reviewer before any "L3" wording.

---

## Not planned here (owned elsewhere or deferred)

- **Pulled-proof floor check** (fork, event, branch, path, conclusion, digest, empty `head_sha`): W1. Tasks 10, 11 and 13 depend on it.
- **SECURITY.md broken verify command** (F7/F22) and **removal of unsourced doc claims** (F23): W1. Tasks 15, 21 and 22 depend on them.
- **Token-in-URL Host guard:** W1.
- **Per-edge proof provenance column:** a schema migration owned by W5 (correction 1).
- **GoReleaser, built-in S3 push:** rejected (final-review §3.3). Task 20 documents the recipes instead.
- **Copybara:** only if inbound pull requests reach about 5 a month, or a second maintainer joins (research §6).
