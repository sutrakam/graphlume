# WS4 SARIF 2.1.0 (E3) — GitHub/GitLab-grade output from policy, ci, report and verify Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every SARIF log GraphLume writes (`policy check`, `ci check`, `report sarif`, and new `verify`, `taint` and `vulns` outputs) is valid against the vendored OASIS SARIF 2.1.0 schema. Each log reports every finding once, with stable `partialFingerprints`, locations relative to `%SRCROOT%`, full rule metadata, and GitHub's upload limits enforced with a notification.

**Architecture:** All SARIF stays in `internal/report`, which only transforms data. Path normalisation, rule metadata, fingerprints, limits and CVSS scoring each get their own file. `BuildSARIF` stays the single writer, and a new `EncodeSARIF` enforces the gzip size limit. Each CLI producer converts its own report through a `From*` converter and passes `sarifSourceOptions(root)`, so all of them share one root and one line reader. A test helper package validates the output offline against the vendored schema.

**Tech Stack:** Go 1.26 (CGO_ENABLED=0), cobra, `crypto/sha256`, `compress/gzip`, and `github.com/santhosh-tekuri/jsonschema/v5` v5.3.1, which only tests import (Apache-2.0, zero dependencies, already in the module cache).

**Spec:** `/Users/satyendra/Downloads/graphlume_competitive_enterprise_feature_gaps.md` §E3. The verified findings in the WS4 brief override it where they disagree. The catalog proposes `internal/export/sarif.go`, but the real writer is `internal/report/sarif.go`, so this plan extends that file.

## Global Constraints

- SARIF `version` is `2.1.0`. `$schema` stays `https://json.schemastore.org/sarif-2.1.0.json` (verified, unchanged).
- Partial fingerprint key: `graphlumeFinding/v1`.
- uriBaseId: `%SRCROOT%`. A path outside the repository root is never emitted.
- GitHub limits: 25,000 results per run and 10 MB gzipped per upload.
- `security-severity` is a string from `"0.0"` to `"10.0"`.
- No network at test, index, verify or scan time.
- Confidence tiers stay `exact|high|medium|low`. The SARIF writer never invents or raises a confidence.
- No `t.Skip`, `//nolint`, build tags, retries, or weakened assertions.
- Commit author is Satyendra Singh <hi@satyendra.dev>, with no AI attribution lines.

## Review Focus

1. **Same symbol name in two files under one rule** (two `Handler`s in different packages). They must get different fingerprints. Pinned by `TestFingerprintKeepsSameNamedSymbolsInTwoFilesApart` (Task 4).
2. **CRLF vs LF working trees** (Windows checkout vs Linux CI). The same line must hash to the same fingerprint. Pinned by `TestFingerprintIgnoresLineEndings` (Task 4).
3. **`verify --format sarif` when the disposition is `unverified`.** The exit code must stay 2, and the SARIF must still be written with an error-level notification. Pinned by `TestVerifySARIFKeepsTheExitCodes` (Task 6).
4. **A `--path-prefix` written with backslashes** (`services\api`). It must normalise to `services/api`, not be rejected or emitted raw. Pinned by `TestValidatePathPrefix` (Task 2).
5. **A finding path with `./` or `a/../` segments.** It must be cleaned, not emitted verbatim (a different URI breaks alert continuity). Pinned by the `cleaned inside the root` row of `TestBuildSARIFPathsStayUnderSRCROOT` (Task 2).

---

## 1. Scope

| ID | Defect / gap | Task |
|---|---|---|
| E3 / D1 | `ci check --format sarif` reports each architecture violation twice, once as `graphlume/arch/*` at `error` and once as `graphlume.policy.architecture` at the policy severity. Reproduced on `verify/sec/sarifrepo` with `architecture: severity: warning`. | 1 |
| E3 / D1b | Rule-id naming mixes `graphlume/arch/…` (slash) and `graphlume.policy.…` (dot). Both shipped in v1.0.0. | 1 (pin), 3 (docs page) |
| E3 / D3 | No `originalUriBaseIds`/`uriBaseId`. Bad URIs today: `C:\win\y.go` → `./C:%5Cwin%5Cy.go`, `/abs/x.go` is emitted as-is, `../escape.go` escapes the root, and `--path-prefix ../../up` gives `../../up/…`. | 2 |
| E3 / D4 | Rules carry only `id` and `shortDescription`. | 3 |
| E3 / D2 | No `partialFingerprints`. | 4 |
| E3 / D5 | No result cap. 1,500 results made an 865 KB file with no notification, and nothing enforces 25,000 results per run or the 10 MB gzipped upload limit. | 5 |
| E3 / D6a | `verify` has no `--format sarif`. | 6 |
| E3 / D6b | `taint` has no CLI command and no structured SARIF output. | 7 |
| E3 / D6c | `vulns` has no `--format sarif`, and the CVSS vector is thrown away whenever `database_specific.severity` exists. | 8, 9 |
| E3 / D7 | No offline schema validation in CI. | 10 |
| — | Docs and help text made inaccurate by the above | 11 |
| — | CHANGELOG | 12 |
| — | Enterprise verification | 13 |

**Already verified and not re-planned:** version and `$schema`, driver, ruleIds present, levels, percent-encoding, region omission for line ≤ 0, a locationless finding becomes a notification, and byte determinism across runs. Each task keeps these. Existing tests `TestBuildSARIF`, `TestBuildSARIFOmitsLocationless`, `TestBuildSARIFPathHandling` and `TestBuildSARIFTieBreakers` must stay green unchanged.

## 2. Decisions needed from owner

1. **Rule-id scheme.** Recommended default:
   - Freeze the three v1.0.0 slash families byte for byte: `graphlume/arch/<rule>`, `graphlume/data/<rule>` and `graphlume/blindspot/<kind>`.
   - Use the dot scheme `graphlume.<family>.<rule>` for every family from now on. That is the scheme `policy.RuleInfo` already documents as "never changes".
   - New families: `graphlume.verify.*`, `graphlume.taint.*`, `graphlume.vulns.*`.
   - Reason: GitHub keys alert continuity and dismissals on `ruleId`, and both schemes shipped in v1.0.0. A rename would close and reopen every existing alert. SARIF `deprecatedIds` exists, but GitHub does not document honouring it.
   - The scheme is written down in `docs/reference/sarif-rules.md` (Task 3) and pinned by `TestShippedRuleIDsAreStable` (Task 1).
   - Alternative: migrate the slash IDs to dots in 1.1.0, with a CHANGELOG "alerts will re-open" note.
2. **`originalUriBaseIds` carries no absolute `uri`.** Recommended default: `{"%SRCROOT%": {"description": {"text": "…"}}}` only.
   - Reason: an absolute `file:///home/runner/…` URI leaks the CI runner's or developer's home path into an uploaded artifact, and breaks cross-machine byte determinism.
   - GitHub resolves relative URIs against the repository root without it.
   - The `%SRCROOT%` spelling matches CodeQL and GitHub's documentation.
3. **helpUri base.** Recommended default: `https://github.com/satyendrakumarsingh/graphlume/blob/main/docs/reference/sarif-rules.md#<anchor>`.
   - This is the same host as the existing `toolURI`, and there is no separate docs site.
   - README badges point at `sutrakam/graphlume`, so if the canonical org is `sutrakam`, change `DocsBase` and `toolURI` together.
4. **Taint `security-severity`.** Recommended default: `"5.5"` (GitHub's medium band) for every taint rule.
   - Every taint finding is a lead (never `exact`; see `internal/taint` package doc).
   - GitHub's default merge protection blocks on security severity High or higher, and failing a build on a lead breaks GraphLume's lead/fact invariant.
   - Alternative: the band of the rule's own severity (`critical` → `"9.5"`).
5. **Test-only dependency `github.com/santhosh-tekuri/jsonschema/v5` v5.3.1.** Recommended: accept.
   - Verified on this machine: `github.com/google/jsonschema-go` v0.4.3, already an indirect dependency, refuses the schema with "cannot validate version http://json-schema.org/draft-04/schema#".
   - santhosh-tekuri v5 validates draft-04 offline, rejects a bad `level`, `startLine: 0`, a relative `helpUri` and a backslash URI, and accepts our output.
   - It has no dependencies, is Apache-2.0, and is never linked into the binary. Go has no test-only `require`, so it appears in `go.mod` as a direct requirement and in THIRD_PARTY.md, as `pgregory.net/rapid` already does.
   - Alternative: a hand-written structural validator. It is weaker: no `format` assertions and no enum checks unless hand-copied.
6. **Vendoring the OASIS schema.** Recommended: accept.
   - The file is OASIS's `sarif-schema-2.1.0.json` (errata01), 112,768 bytes, SHA-256 `c3b4bb2d6093897483348925aaa73af03b3e3f4bd4ca38cef26dcb4212a2682e`.
   - It is copied from the module cache: `$(go env GOMODCACHE)/github.com/securego/gosec/v2@v2.29.0/report/sarif/testdata/sarif-schema-2.1.0.json`. gosec v2.26.1 holds a byte-identical copy.
   - It is an OASIS work product under the OASIS IPR Policy. The notice is kept beside it and recorded in THIRD_PARTY.md and NOTICE.
   - Owner or legal should confirm that redistributing it in the source tree under those terms is acceptable.
7. **New `graphlume taint` command.** Recommended: add it, with `--format text|json|sarif`.
   - Taint is reachable today only as `graphlume tool call taint`, whose output is the MCP `Response`, not `taint.Report`.
   - Alternative: `report sarif --taint <file>` reading that MCP JSON. It is fragile because the shape is the tool's presentation, not a report.
8. **Fingerprint identity excludes the file path when a symbol identity exists.** Recommended: accept.
   - A move or rename keeps the alert.
   - Same-named symbols in one rule are kept apart by an occurrence ordinal (`:1`, `:2`, the CodeQL convention).
   - The model FQN is **not** used: `model.DefaultFQN` is `path + ":" + name` (`pkg/model/model.go:416`), so it changes on every move. Any `<path>:` prefix in a supplied symbol is stripped.
9. **GitLab.** GitLab security dashboards ingest GitLab's own report schemas, and this plan verifies no GitLab SARIF ingestion path. Recommended default: out of scope for WS4. The docs say the output targets GitHub code scanning and any SARIF 2.1.0 consumer.

## 3. Rebase risk

| File | Lane | Why |
|---|---|---|
| `internal/cli/verify.go` | E | Lane E extends verify with checks A–E. This plan adds `--format/--out` and `verifySARIF`. |
| `internal/verify/verify.go` | E | Read only, but `FromVerify` maps `verify.Finding`. Lane E may add a `Kind` or a line field. `FromVerify` maps any `Kind` generically (`graphlume.verify.<kind with - for _>`). If Lane E adds `Line int` to `verify.Finding`, the merge adds `Line: f.Line` to the `Finding` literal in `internal/report/verify.go`. |
| `internal/cli/policy.go`, `internal/cli/ci.go` | B, E | Lane B: policy lock and precedence. Lane E: verify's policy-violation check may call `evaluatePolicy`. |
| `internal/mcp/taint.go` | A | Stateless MCP may touch tool handlers. This plan only replaces the loading half of `analyzeTaint`. |
| `internal/capability/supplychain/osv.go`, `report.go` | D | Lane D adds `internal/deps`. It may touch the supplychain readers. |
| `internal/cli/root.go`, `internal/cli/structure_test.go` | C, D, E | Every lane adding a command or MCP tool edits the command list and the `commandFor` map. |
| `go.mod`, `go.sum`, `THIRD_PARTY.md`, `NOTICE`, `internal/cli/thirdparty.go` | D, G | Dependency and pin changes. After the merge, regenerate with `go run ./cmd/graphlume licenses`. |
| `docs/CLI.md`, `docs/reference/cli.md`, `llms-full.txt`, `CHANGELOG.md` | all | Regenerate the copies with `scripts/sync-cli-reference.sh` and `scripts/gen-llms-full.sh` after the merge. |

No migration. This plan adds no schema change.

## 4. File Structure

| Path | Status | Responsibility |
|---|---|---|
| `internal/report/sarif.go` | Modify | SARIF types, `BuildSARIF`, `AddNotification`, `sortFindings`, `newResult`, levels |
| `internal/report/paths.go` | Create | `%SRCROOT%`, `WithSourceRoot`, `ValidatePathPrefix`, root containment, URI encoding |
| `internal/report/rules.go` | Create | `RuleMeta`, rule families, `DocsBase`, `RuleFor`, `SecurityBand`, `ruleSet` |
| `internal/report/fingerprint.go` | Create | `FingerprintKey`, `LineSource`, `WithLineSource`, fingerprinter |
| `internal/report/limits.go` | Create | GitHub limit constants, `capResults`, `EncodeSARIF` |
| `internal/report/cvss.go` | Create | `CVSS3BaseScore` |
| `internal/report/findings.go` | Modify | converters set `Symbol` and `Rule` |
| `internal/report/verify.go` | Create | `FromVerify` |
| `internal/report/taint.go` | Create | `FromTaint` |
| `internal/report/vulns.go` | Create | `FromVulns` |
| `internal/report/testdata/sarif-schema-2.1.0.json` (+`.NOTICE`) | Create | vendored OASIS schema |
| `internal/report/sarifschematest/validate.go` | Create | offline schema plus GraphLume-guarantee validator, for tests |
| `internal/report/*_test.go` | Create/Modify | unit tests per file above |
| `internal/taint/load.go` | Create | `Index`, `Load`, shared by MCP and CLI |
| `internal/mcp/taint.go:98-140` | Modify | use `taint.Load` |
| `internal/capability/supplychain/osv.go`, `report.go` | Modify | keep the CVSS v3 vector |
| `internal/cli/sarif.go` | Create | `sarifSourceOptions` |
| `internal/cli/ci.go`, `policy.go`, `report.go`, `verify.go`, `supplychain.go` | Modify | producers |
| `internal/cli/taint.go` | Create | `graphlume taint` |
| `internal/cli/root.go:211` | Modify | register `newTaintCmd` |
| `internal/cli/thirdparty.go` | Modify | vendored-data section |
| `internal/cli/sarif_test.go`, `sarif_schema_test.go`, `taint_test.go` | Create | CLI tests |
| `docs/reference/sarif-rules.md` | Create | rule reference, the `helpUri` target |
| `docs/CLI.md` (+ synced `docs/reference/cli.md`), `docs/operations/ci-cd-gates.md`, `docs/USER_GUIDE.md`, `llms-full.txt`, `CHANGELOG.md`, `THIRD_PARTY.md`, `NOTICE`, `go.mod`, `go.sum` | Modify | docs and inventory |

All commands below run from `/Users/satyendra/Documents/AI-TOOLS/graphlume` on the WS4 branch, which is cut from `90d7c8f`. Use `nice -n 10` and `-p 2`.

---

## 5. Tasks

### Task 1: One finding per architecture violation in `ci check` SARIF; pin shipped rule IDs

**Files:**
- Modify: `internal/cli/ci.go:119-131` (sarif case), `internal/cli/ci.go:165-166` (gate)
- Create: `internal/cli/sarif_test.go`
- Modify: `internal/report/sarif_test.go` (append)

**Interfaces:**
- Produces: `func policyGovernsArchitecture(res *policycheck.Result, p policy.Policy) bool` in `internal/cli/ci.go`, and `func readSARIF(t *testing.T, path string) report.SARIFLog` in `internal/cli/sarif_test.go`. Tasks 3, 6, 7, 9 and 10 use the helper.

- [ ] **Step 1: Write the failing test.** Create `internal/cli/sarif_test.go`:

```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

// readSARIF decodes a SARIF file into the writer's own types, so a test
// reads exactly the fields the writer sets.
func readSARIF(t *testing.T, path string) report.SARIFLog {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var log report.SARIFLog
	if err := json.Unmarshal(raw, &log); err != nil {
		t.Fatalf("%s is not SARIF JSON: %v\n%s", path, err, raw)
	}
	if len(log.Runs) != 1 {
		t.Fatalf("want one run, got %d", len(log.Runs))
	}
	return log
}

// TestCICheckSARIFReportsEachArchitectureViolationOnce: with a policy
// architecture rule, ci check emitted every violation twice, once as
// graphlume/arch/<rule> at the architecture block's severity (error) and once
// as graphlume.policy.architecture at the policy's (warning), while exiting 0.
// Code scanning then showed an error alert the gate had decided was a warning.
func TestCICheckSARIFReportsEachArchitectureViolationOnce(t *testing.T) {
	r := archPolicyRepo(t)
	r.setConfig(t, archBlock+"policy:\n  architecture: {severity: warning}\n")

	dir := t.TempDir()
	ciPath, policyPath := filepath.Join(dir, "ci.sarif"), filepath.Join(dir, "policy.sarif")
	if out, code := exitCode(t, r.root, "ci", "check", "--base", "HEAD~1", "--format", "sarif",
		"--out", ciPath, "--fail-on-violations"); code != 0 {
		t.Fatalf("a warning-severity architecture policy must not fail ci check, got %d\n%s", code, out)
	}
	if out, code := exitCode(t, r.root, "policy", "check", "--base", "HEAD~1", "--format", "sarif",
		"--out", policyPath); code != 0 {
		t.Fatalf("policy check exit %d\n%s", code, out)
	}

	want := 0
	for _, res := range readSARIF(t, policyPath).Runs[0].Results {
		if res.RuleID == "graphlume.policy.architecture" {
			want++
		}
	}
	if want == 0 {
		t.Fatal("the fixture must produce at least one architecture violation")
	}
	got := 0
	for _, res := range readSARIF(t, ciPath).Runs[0].Results {
		if strings.HasPrefix(res.RuleID, "graphlume/arch/") || strings.HasPrefix(res.RuleID, "graphlume/data/") {
			t.Errorf("architecture violation reported a second time as %s at level %s", res.RuleID, res.Level)
		}
		if res.RuleID == "graphlume.policy.architecture" {
			got++
			if res.Level != "warning" {
				t.Errorf("level %q, want the policy's severity (warning)", res.Level)
			}
		}
	}
	if got != want {
		t.Errorf("ci check reported %d architecture results, policy check %d; want one per violation", got, want)
	}
}
```

Append to `internal/report/sarif_test.go`:

```go
// TestShippedRuleIDsAreStable pins every rule-id family that shipped in
// v1.0.0. Code scanning keys alerts and dismissals on ruleId; changing one
// closes every alert under it and opens it again as new.
func TestShippedRuleIDsAreStable(t *testing.T) {
	got := []string{
		FromBlindspots([]missed.Blindspot{{Kind: missed.BlindspotOrphanTable}})[0].RuleID,
		FromViolations([]architecture.Violation{{RuleID: "r"}})[0].RuleID,
		FromDataViolations([]architecture.DataViolation{{RuleID: "r"}})[0].RuleID,
	}
	for _, info := range policy.Catalogue() {
		got = append(got, info.ID)
	}
	want := []string{
		"graphlume/blindspot/orphan_table", "graphlume/arch/r", "graphlume/data/r",
		"graphlume.policy.max-blast-radius", "graphlume.policy.no-new-cycles", "graphlume.policy.architecture",
		"graphlume.policy.contracts", "graphlume.policy.max-out-degree", "graphlume.policy.forbid-edge",
		"graphlume.policy.acyclic-packages",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("shipped rule ids changed:\n got %q\nwant %q", got, want)
	}
}
```

(Add `"github.com/satyendrakumarsingh/graphlume/internal/policy"` to the test imports.)

- [ ] **Step 2: Run and see it fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'TestCICheckSARIFReportsEachArchitectureViolationOnce|TestShippedRuleIDsAreStable' ./internal/cli ./internal/report`
Expected: `TestCICheckSARIFReportsEachArchitectureViolationOnce` FAILS with `architecture violation reported a second time as graphlume/arch/controllers-go-through-services at level error`. `TestShippedRuleIDsAreStable` PASSES, because it is a guard.

- [ ] **Step 3: Implement.** In `internal/cli/ci.go`, add below `newCICheckCmd`:

```go
// policyGovernsArchitecture reports whether the policy: block's architecture
// rule decides how architecture violations are reported and gated. When it
// does, the policy result already carries every architecture and data
// violation once, at the policy's severity; the architecture report's own
// findings would be a second copy at a different level, and its legacy gate a
// second verdict.
func policyGovernsArchitecture(res *policycheck.Result, p policy.Policy) bool {
	return res != nil && p.Architecture != nil
}
```

Replace lines 124-127:

```go
				if archRep != nil && !policyGovernsArchitecture(policyRes, cfg.Policy) {
					findings = append(findings, report.FromViolations(archRep.Violations)...)
					findings = append(findings, report.FromDataViolations(archRep.DataViolations)...)
				}
```

Replace lines 165-166:

```go
			if failOnViolations && archRep != nil && len(archRep.Violations) > 0 &&
				!policyGovernsArchitecture(policyRes, cfg.Policy) {
```

Delete the four-line comment above the gate (lines 161-164) and replace it with:

```go
			// The legacy gate stands down when the policy governs architecture:
			// its severity decides, so severity: warning never exits 2.
```

- [ ] **Step 4: Run and see it pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'TestCICheck|TestPolicy|TestShippedRuleIDsAreStable' ./internal/cli ./internal/report`
Expected: PASS. This includes the existing `TestCICheckPolicyArchitectureSeverityOverridesTheLegacyGate`.

- [ ] **Step 5: Commit.**

```bash
git add internal/cli/ci.go internal/cli/sarif_test.go internal/report/sarif_test.go
git commit -m "Report each architecture violation once in ci check SARIF"
```

---

### Task 2: Locations relative to `%SRCROOT%`; never emit a path outside the root

**Files:**
- Create: `internal/report/paths.go`, `internal/report/paths_test.go`, `internal/cli/sarif.go`
- Modify: `internal/report/sarif.go:42-46, 97-99, 105-199`
- Modify: `internal/cli/ci.go:128-133`, `internal/cli/policy.go:94, 122, 268-277, 279-313, 379-385, 404-458`, `internal/cli/report.go:98-120`
- Test: `internal/cli/report_test.go` (append)

**Interfaces:**
- Produces, in `internal/report`:
  - `const SRCRootID = "%SRCROOT%"`
  - `func WithSourceRoot(root string) SARIFOption`
  - `func ValidatePathPrefix(prefix string) error`
  - `func AddNotification(run *SARIFRun, level, text string)`
  - `func sortFindings([]Finding) []Finding`
  - `func newResult(f Finding, out string) SARIFResult`
  - `func findingLevel(f Finding) string`
  - `type ruleSet` with `newRuleSet()`, `observe(Finding)` and `descriptors() []SARIFRule`
  - `func (sarifConfig) artifactPath(p string) (local, out string, ok bool)`
  - `SARIFArtifact` gains `URIBaseID` and `Description`. `SARIFRun` gains `OriginalURIBaseIDs`.
- Produces, in `internal/cli`:
  - `func sarifSourceOptions(root string) []report.SARIFOption`
  - `policySARIFLog(res, extra, opts ...report.SARIFOption)`
  - `policySARIF(res, root)`
  - `writePolicyResult(cmd, res, root, format, outPath)`
  - `emitNoPolicy(cmd, root, format, outPath)`

- [ ] **Step 1: Write the failing tests.** Create `internal/report/paths_test.go`:

```go
package report

import (
	"strings"
	"testing"
)

func TestBuildSARIFPathsStayUnderSRCROOT(t *testing.T) {
	tests := []struct {
		name    string
		opts    []SARIFOption
		path    string
		wantURI string // "" means the result must not be emitted
	}{
		{"backslashes", nil, `win\y.go`, "win/y.go"},
		{"windows absolute", nil, `C:\win\y.go`, ""},
		{"unix absolute", nil, "/abs/x.go", ""},
		{"UNC", nil, `\\server\share\x.go`, ""},
		{"escapes the root", nil, "../escape.go", ""},
		{"cleaned inside the root", nil, "./a/../b/c.go", "b/c.go"},
		{"prefix escapes", []SARIFOption{WithPathPrefix("../../up")}, "a.go", ""},
		{"prefix cannot rescue an escape", []SARIFOption{WithPathPrefix("x/y")}, "../escape.go", ""},
		{"prefix with backslashes", []SARIFOption{WithPathPrefix(`services\api`)}, "a.go", "services/api/a.go"},
		{"absolute under the source root", []SARIFOption{WithSourceRoot("/repo")}, "/repo/a/b.go", "a/b.go"},
		{"absolute beside the source root", []SARIFOption{WithSourceRoot("/repo")}, "/repository/a.go", ""},
		{"windows source root", []SARIFOption{WithSourceRoot(`C:\repo`)}, `C:\repo\a\b.go`, "a/b.go"},
		{"colon in first segment", nil, "a:b/c.go", "./a:b/c.go"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := BuildSARIF("v", []Finding{{RuleID: "r", Message: "m", Path: tc.path, Line: 1}}, tc.opts...).Runs[0]
			if tc.wantURI == "" {
				if len(run.Results) != 0 {
					t.Fatalf("emitted %+v: a path outside the root must never reach code scanning", run.Results[0].Locations)
				}
				if len(run.Invocations) != 1 || len(run.Invocations[0].ToolExecutionNotifications) != 1 ||
					!strings.Contains(run.Invocations[0].ToolExecutionNotifications[0].Message.Text, "outside the repository root") {
					t.Errorf("a dropped path must be counted in a notification: %+v", run.Invocations)
				}
				return
			}
			if len(run.Results) != 1 {
				t.Fatalf("want one result, got %d", len(run.Results))
			}
			loc := run.Results[0].Locations[0].PhysicalLocation.ArtifactLocation
			if loc.URI != tc.wantURI || loc.URIBaseID != SRCRootID {
				t.Errorf("artifactLocation = %+v, want uri %q uriBaseId %q", loc, tc.wantURI, SRCRootID)
			}
		})
	}
}

func TestBuildSARIFDeclaresSRCROOTWithoutAnAbsolutePath(t *testing.T) {
	run := BuildSARIF("v", nil, WithSourceRoot("/home/someone/repo")).Runs[0]
	base, ok := run.OriginalURIBaseIDs[SRCRootID]
	if !ok || base.Description == nil || base.Description.Text == "" {
		t.Fatalf("originalUriBaseIds = %+v, want %s with a description", run.OriginalURIBaseIDs, SRCRootID)
	}
	if base.URI != "" {
		t.Errorf("SRCROOT carries %q: an absolute path leaks the machine's layout into the upload", base.URI)
	}
}

func TestValidatePathPrefix(t *testing.T) {
	for _, ok := range []string{"", "services/api", `services\api`, "a/./b"} {
		if err := ValidatePathPrefix(ok); err != nil {
			t.Errorf("ValidatePathPrefix(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"../../up", "..", "/abs", `C:\x`, `\\server\share`} {
		if err := ValidatePathPrefix(bad); err == nil {
			t.Errorf("ValidatePathPrefix(%q) = nil, want an error", bad)
		}
	}
}
```

Append to `internal/cli/report_test.go`:

```go
// TestReportSARIFRejectsAnEscapingPathPrefix: --path-prefix ../../up was joined
// onto every path, so code scanning was handed locations above the repository.
func TestReportSARIFRejectsAnEscapingPathPrefix(t *testing.T) {
	root := isolate(t)
	m := writeJSONFixture(t, t.TempDir(), "missed.json",
		`{"blindspots":[{"kind":"orphan_table","severity":"high","target":"t","path":"s.sql","line":2,"description":"d"}]}`)
	out, err := run(t, root, "report", "sarif", "--blindspots", m, "--path-prefix", "../../up")
	if err == nil || !strings.Contains(err.Error(), "--path-prefix") {
		t.Fatalf("an escaping prefix must be refused, got err=%v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'SRCROOT|ValidatePathPrefix|EscapingPathPrefix' ./internal/report ./internal/cli`
Expected: the report package does not compile (`undefined: WithSourceRoot`, `SRCRootID`, `ValidatePathPrefix`). Once it does, the table fails on `windows absolute` with `./C:%5Cwin%5Cy.go` emitted.

- [ ] **Step 3: Implement.** Create `internal/report/paths.go`:

```go
package report

import (
	"fmt"
	"net/url"
	"path"
	"strings"
)

// SRCRootID is the uriBaseId every artifactLocation is relative to: the root
// of the repository that was analysed. GitHub code scanning and CodeQL use
// this name.
const SRCRootID = "%SRCROOT%"

// srcRootDescription is SRCROOT's only content. No absolute uri: it would put
// the machine's directory layout into an uploaded artifact and make the same
// commit produce different bytes on different machines.
const srcRootDescription = "The root of the repository GraphLume analysed. Every result location is relative to it."

// WithSourceRoot names the absolute repository root, so a finding whose path
// is absolute but inside the root is made relative instead of dropped.
func WithSourceRoot(root string) SARIFOption {
	return func(c *sarifConfig) { c.sourceRoot = root }
}

// ValidatePathPrefix reports whether prefix can be joined onto
// repository-relative paths without leaving the repository root.
func ValidatePathPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if _, ok := underRoot(prefix, ""); !ok {
		return fmt.Errorf("path prefix %q is absolute or leaves the repository root", prefix)
	}
	return nil
}

// artifactPath returns the finding's path as read from disk (local, relative
// to the index root) and as written to SARIF (out, with the prefix). ok is
// false when either lies outside the root: such a path is never emitted.
func (c sarifConfig) artifactPath(p string) (local, out string, ok bool) {
	if local, ok = underRoot(p, c.sourceRoot); !ok {
		return "", "", false
	}
	if c.pathPrefix == "" {
		return local, local, true
	}
	out, ok = underRoot(path.Join(strings.ReplaceAll(c.pathPrefix, `\`, "/"), local), "")
	return local, out, ok
}

// underRoot converts p to a clean, slash-separated path relative to the root.
// An absolute p is accepted only beneath root; ".." may not climb out of it.
func underRoot(p, root string) (string, bool) {
	p = strings.ReplaceAll(p, `\`, "/")
	if isAbsolute(p) {
		r := strings.TrimSuffix(strings.ReplaceAll(root, `\`, "/"), "/")
		if r == "" || !strings.HasPrefix(p, r+"/") {
			return "", false
		}
		p = strings.TrimPrefix(p, r+"/")
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || isAbsolute(c) {
		return "", false
	}
	return c, true
}

// isAbsolute recognises "/x", "//server/share" and a Windows drive ("C:/x",
// "C:"), after backslashes are converted. "a:b/c.go" is a relative path to a
// file whose name has a colon in it.
func isAbsolute(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	letter := len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
	return letter && (len(p) == 2 || p[2] == '/')
}

// encodeURI percent-encodes a relative path for artifactLocation.uri.
func encodeURI(p string) string {
	uri := (&url.URL{Path: p}).EscapedPath()
	first, _, _ := strings.Cut(uri, "/")
	if strings.Contains(first, ":") {
		uri = "./" + uri // a leading "a:" would parse as a URI scheme
	}
	return uri
}
```

In `internal/report/sarif.go`:

1. Change `SARIFRun` (lines 42-46) to:

```go
type SARIFRun struct {
	Tool               SARIFTool                `json:"tool"`
	OriginalURIBaseIDs map[string]SARIFArtifact `json:"originalUriBaseIds,omitempty"`
	Invocations        []SARIFInvocation        `json:"invocations,omitempty"`
	Results            []SARIFResult            `json:"results"`
}
```

2. Change `SARIFArtifact` (lines 97-99) to:

```go
type SARIFArtifact struct {
	URI         string     `json:"uri,omitempty"`
	URIBaseID   string     `json:"uriBaseId,omitempty"`
	Description *SARIFText `json:"description,omitempty"`
}
```

3. Change `sarifConfig` (line 108) to `type sarifConfig struct{ pathPrefix, sourceRoot string }`.

4. Replace `BuildSARIF` (lines 116-199) with the version below. It is followed by these new helpers: `sortFindings` (the existing comparator, moved unchanged), `newResult`, `findingLevel`, the minimal `ruleSet` and `AddNotification`.

```go
// BuildSARIF returns a single-run SARIF log. Findings are sorted so the same
// input always yields the same bytes; the input slice is not modified.
//
// A finding is not emitted as a result when it has no path (code scanning
// drops or rejects it) or when its path lies outside the repository root
// (code scanning would resolve it against the wrong tree). Both are counted in
// run-level notifications instead, and remain visible in the PR comment and
// the command's JSON output.
func BuildSARIF(toolVersion string, findings []Finding, opts ...SARIFOption) SARIFLog {
	var cfg sarifConfig
	for _, o := range opts {
		o(&cfg)
	}
	sorted := sortFindings(findings)

	rules := newRuleSet()
	results := make([]SARIFResult, 0, len(sorted))
	locationless, outside := 0, 0
	for _, f := range sorted {
		rules.observe(f)
		if f.Path == "" {
			locationless++
			continue
		}
		_, out, ok := cfg.artifactPath(f.Path)
		if !ok {
			outside++
			continue
		}
		results = append(results, newResult(f, out))
	}

	run := SARIFRun{
		Tool: SARIFTool{Driver: SARIFDriver{
			Name: toolName, Version: toolVersion, InformationURI: toolURI, Rules: rules.descriptors(),
		}},
		OriginalURIBaseIDs: map[string]SARIFArtifact{SRCRootID: {Description: &SARIFText{Text: srcRootDescription}}},
		Results:            results,
	}
	if locationless > 0 {
		AddNotification(&run, "warning", fmt.Sprintf("%d findings have no source location and are not shown in code scanning; "+
			"see the GraphLume PR comment or `graphlume blindspots` / `graphlume arch`.", locationless))
	}
	if outside > 0 {
		AddNotification(&run, "warning", fmt.Sprintf("%d findings have a path outside the repository root (absolute, "+
			"or leading out through ..) and are not shown in code scanning, which resolves every location against %s; "+
			"see the command's JSON output.", outside, SRCRootID))
	}
	return SARIFLog{Schema: sarifSchema, Version: sarifVersion, Runs: []SARIFRun{run}}
}

// newResult is one located result.
func newResult(f Finding, out string) SARIFResult {
	loc := SARIFLocation{PhysicalLocation: SARIFPhysical{
		ArtifactLocation: SARIFArtifact{URI: encodeURI(out), URIBaseID: SRCRootID},
	}}
	if f.Line > 0 {
		loc.PhysicalLocation.Region = &SARIFRegion{StartLine: f.Line}
	}
	res := SARIFResult{
		RuleID: f.RuleID, Level: findingLevel(f), Message: SARIFText{Text: f.Message},
		Locations: []SARIFLocation{loc},
	}
	if f.Confidence != "" {
		res.Properties = map[string]string{"confidence": f.Confidence}
	}
	return res
}

// findingLevel is the SARIF level a finding is reported at.
func findingLevel(f Finding) string { return sarifLevel(f.Severity) }

// AddNotification appends a run-level notification to the run's one
// invocation, creating it when the run has none.
func AddNotification(run *SARIFRun, level, text string) {
	if len(run.Invocations) == 0 {
		run.Invocations = []SARIFInvocation{{ExecutionSuccessful: true}}
	}
	inv := &run.Invocations[0]
	inv.ToolExecutionNotifications = append(inv.ToolExecutionNotifications,
		SARIFNotification{Level: level, Message: SARIFText{Text: text}})
}
```

Put the minimal `ruleSet` in `sarif.go` for now. Task 3 moves it to `rules.go` and enriches it.

```go
// ruleSet declares each rule once, in first-seen order of the sorted findings.
type ruleSet struct {
	order []string
	byID  map[string]SARIFRule
}

func newRuleSet() *ruleSet { return &ruleSet{byID: map[string]SARIFRule{}} }

func (s *ruleSet) observe(f Finding) {
	if _, ok := s.byID[f.RuleID]; ok {
		return
	}
	s.order = append(s.order, f.RuleID)
	s.byID[f.RuleID] = SARIFRule{ID: f.RuleID, ShortDescription: SARIFText{Text: f.RuleDescription}}
}

func (s *ruleSet) descriptors() []SARIFRule {
	out := make([]SARIFRule, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.byID[id])
	}
	return out
}
```

`sortFindings(findings []Finding) []Finding` copies the slice and runs the existing `sort.SliceStable` comparator from lines 128-146 unchanged.

Create `internal/cli/sarif.go`:

```go
package cli

import "github.com/satyendrakumarsingh/graphlume/internal/report"

// sarifSourceOptions anchors every SARIF producer at the repository root, so
// policy, ci, verify, taint and vulns agree on what a location is.
func sarifSourceOptions(root string) []report.SARIFOption {
	return []report.SARIFOption{report.WithSourceRoot(root)}
}
```

CLI wiring:
- **`ci.go`:** `sarifLog = policySARIFLog(*policyRes, findings, sarifSourceOptions(root)...)` and `report.BuildSARIF(Version, findings, sarifSourceOptions(root)...)`.
- **`policy.go`, signatures:**
  - `policySARIFLog(res policycheck.Result, extra []report.Finding, opts ...report.SARIFOption) report.SARIFLog`. It calls `report.BuildSARIF(Version, findings, opts...)`.
  - `policySARIF(res policycheck.Result, root string)` calls `policySARIFLog(res, nil, sarifSourceOptions(root)...)`.
  - `writePolicyResult(cmd, res, root, format, outPath)` passes `root` to `policySARIF`.
  - `emitNoPolicy(cmd, root, format, outPath)` passes `root` through.
- **`policy.go`, callers (lines 94 and 122):** pass `cfg.RepoRoot`.
- **`policy.go`, notes:** replace lines 448-455 (the separate notes invocation) with:

```go
	for _, n := range res.Notes {
		report.AddNotification(run, "note", n)
	}
```

`report.go` (cli), at the top of the `report sarif` RunE:

```go
			if err := report.ValidatePathPrefix(pathPrefix); err != nil {
				return fmt.Errorf("--path-prefix: %w", err)
			}
```

`report sarif` passes no `WithSourceRoot`. It reads JSON files rather than a repository, so an absolute path in them is dropped with the notification.

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/report ./internal/cli -run 'SARIF|Sarif|Report|Policy|CICheck|ValidatePathPrefix'`
Expected: PASS, including the unchanged `TestBuildSARIFPathHandling` and `TestBuildSARIFOmitsLocationless`.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/paths.go internal/report/paths_test.go internal/report/sarif.go internal/cli/sarif.go \
  internal/cli/ci.go internal/cli/policy.go internal/cli/report.go internal/cli/report_test.go
git commit -m "Anchor SARIF locations at %SRCROOT% and drop paths outside the root"
```

---

### Task 3: Full rule metadata: fullDescription, helpUri, defaultConfiguration, tags, security-severity

**Files:**
- Create: `internal/report/rules.go`, `internal/report/rules_test.go`, `docs/reference/sarif-rules.md`
- Modify: `internal/report/sarif.go` (the `Finding` struct, `SARIFRule`, delete the minimal `ruleSet`), `internal/report/findings.go:53-71`, `internal/cli/policy.go:404-458`
- Test: `internal/cli/sarif_test.go` (append)

**Interfaces:**
- Consumes: `newRuleSet`/`observe`/`descriptors` and `findingLevel` from Task 2.
- Produces:
  - `type RuleMeta struct{ FullDescription, HelpAnchor string; Tags []string; SecuritySeverity string }`
  - `Finding.Rule RuleMeta`
  - `const DocsBase`
  - `func RuleFor(f Finding) SARIFRule`
  - `func SecurityBand(severity string) string`
  - `func levelRank(level string) int`
  - `SARIFRule` gains `FullDescription *SARIFText`, `HelpURI string`, `DefaultConfiguration *SARIFRuleConfig` and `Properties *SARIFRuleProperties`.
  - In cli: `policyRuleFinding(info policy.RuleInfo) report.Finding`.

- [ ] **Step 1: Write the failing tests.** Create `internal/report/rules_test.go`:

```go
package report

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/missed"
)

func TestRulesCarryFullMetadata(t *testing.T) {
	fs := FromBlindspots([]missed.Blindspot{{Kind: missed.BlindspotOrphanTable, Severity: "low", Target: "t", Path: "s.sql", Line: 1, Description: "d"}})
	fs = append(fs, FromViolations([]architecture.Violation{{RuleID: "no-repo", Severity: "high", FilePath: "a.go", Line: 2}})...)
	fs = append(fs, FromDataViolations([]architecture.DataViolation{{RuleID: "pci", Severity: "high",
		Path: architecture.DataPath{Steps: []architecture.PathStep{{FilePath: "b.go", Line: 3}}}}})...)
	rules := map[string]SARIFRule{}
	for _, r := range BuildSARIF("v", fs).Runs[0].Tool.Driver.Rules {
		rules[r.ID] = r
		if r.FullDescription == nil || r.FullDescription.Text == "" {
			t.Errorf("%s has no fullDescription", r.ID)
		}
		if !strings.HasPrefix(r.HelpURI, DocsBase+"#") {
			t.Errorf("%s helpUri %q is not under %s", r.ID, r.HelpURI, DocsBase)
		}
		if r.DefaultConfiguration == nil || r.DefaultConfiguration.Level == "" {
			t.Errorf("%s has no defaultConfiguration.level", r.ID)
		}
		if r.Properties != nil && len(r.Properties.Tags) > MaxRuleTags {
			t.Errorf("%s has %d tags; GitHub keeps %d", r.ID, len(r.Properties.Tags), MaxRuleTags)
		}
	}
	data := rules["graphlume/data/pci"]
	if data.Properties == nil || !slices.Contains(data.Properties.Tags, "security") || data.Properties.SecuritySeverity != "8.0" {
		t.Errorf("a high sensitive-data rule must be tagged security with security-severity 8.0: %+v", data.Properties)
	}
	arch := rules["graphlume/arch/no-repo"]
	if arch.DefaultConfiguration.Level != "error" || (arch.Properties != nil && arch.Properties.SecuritySeverity != "") {
		t.Errorf("arch rule = %+v", arch)
	}
	if rules["graphlume/blindspot/orphan_table"].DefaultConfiguration.Level != "note" {
		t.Errorf("defaultConfiguration.level must be the most severe level the rule produced")
	}
}

func TestSecurityBand(t *testing.T) {
	for in, want := range map[string]string{"critical": "9.5", "HIGH": "8.0", "moderate": "5.5", "medium": "5.5", "low": "2.0", "": "", "weird": ""} {
		if got := SecurityBand(in); got != want {
			t.Errorf("SecurityBand(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHelpAnchorsExistInTheRuleReference: a helpUri whose anchor is not a
// heading lands the reader at the top of a long page.
func TestHelpAnchorsExistInTheRuleReference(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "sarif-rules.md"))
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			slugs[headingSlug(h)] = true
		}
	}
	for _, fam := range families {
		if !slugs[fam.meta.HelpAnchor] {
			t.Errorf("docs/reference/sarif-rules.md has no heading for anchor %q (%s)", fam.meta.HelpAnchor, fam.prefix)
		}
	}
}

func headingSlug(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(h)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}
```

Append to `internal/cli/sarif_test.go`:

```go
// TestPolicySARIFRulesCarryHelpAndDefaultLevel: a configured rule with no
// results is still declared, now with the metadata code scanning shows.
func TestPolicySARIFRulesCarryHelpAndDefaultLevel(t *testing.T) {
	r := blastRepo(t)
	r.setConfig(t, "policy:\n  max_blast_radius: {symbols: 1000}\n")
	p := filepath.Join(t.TempDir(), "p.sarif")
	if out, code := exitCode(t, r.root, "policy", "check", "--base", "HEAD~1", "--format", "sarif", "--out", p); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, rule := range readSARIF(t, p).Runs[0].Tool.Driver.Rules {
		if rule.ID != "graphlume.policy.max-blast-radius" {
			continue
		}
		if rule.FullDescription == nil || !strings.Contains(rule.FullDescription.Text, "min_confidence") ||
			!strings.HasSuffix(rule.HelpURI, "#policy-rules") || rule.DefaultConfiguration == nil ||
			rule.DefaultConfiguration.Level != "error" {
			t.Errorf("declared rule = %+v", rule)
		}
		return
	}
	t.Fatal("graphlume.policy.max-blast-radius is not declared")
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'RulesCarry|SecurityBand|HelpAnchors|HelpAndDefaultLevel' ./internal/report ./internal/cli`
Expected: the report package does not compile (`r.FullDescription undefined`, `undefined: DocsBase`, `undefined: families`).

- [ ] **Step 3: Implement.** In `sarif.go`:
- Add `Rule RuleMeta` to `Finding`, with the doc comment "Rule is the reportingDescriptor metadata the converter knows; family defaults fill the rest."
- Replace `SARIFRule` with:

```go
type SARIFRule struct {
	ID                   string               `json:"id"`
	ShortDescription     SARIFText            `json:"shortDescription"`
	FullDescription      *SARIFText           `json:"fullDescription,omitempty"`
	HelpURI              string               `json:"helpUri,omitempty"`
	DefaultConfiguration *SARIFRuleConfig     `json:"defaultConfiguration,omitempty"`
	Properties           *SARIFRuleProperties `json:"properties,omitempty"`
}

type SARIFRuleConfig struct {
	Level string `json:"level"`
}

// SARIFRuleProperties is the rule property bag GitHub reads: tags, and for a
// security rule the severity as a "0.0"-"10.0" string.
type SARIFRuleProperties struct {
	Tags             []string `json:"tags,omitempty"`
	SecuritySeverity string   `json:"security-severity,omitempty"`
}
```

Delete the minimal `ruleSet` from `sarif.go`. Change `sarifLevel` so that `case "critical", "high":` returns `"error"`. The taint `critical` would otherwise become `note`.

Create `internal/report/rules.go`:

```go
package report

import (
	"slices"
	"strings"
)

// DocsBase is where every helpUri points: the rule reference that ships in
// this repository's docs, so it is versioned with the code that emits it.
const DocsBase = "https://github.com/satyendrakumarsingh/graphlume/blob/main/docs/reference/sarif-rules.md"

// RuleMeta is what a converter knows about a rule beyond its id and short
// description. Empty fields take the rule family's defaults.
type RuleMeta struct {
	FullDescription string
	// HelpAnchor is a heading anchor in docs/reference/sarif-rules.md.
	HelpAnchor string
	Tags       []string
	// SecuritySeverity is GitHub's "0.0"-"10.0" string; "" when the rule is
	// not security-relevant or its severity is not known.
	SecuritySeverity string
}

type family struct {
	prefix       string
	meta         RuleMeta
	defaultLevel string
}

// families are the rule-id families. The first three shipped in v1.0.0 with
// slash ids and are frozen; every later family uses graphlume.<family>.<rule>.
var families = []family{
	{"graphlume/arch/", RuleMeta{
		FullDescription: "A dependency crosses a component boundary that a rule in the architecture: block of .graphlume.yml forbids or does not allow. The result's confidence property is the edge's: a violation on a medium or low edge is inferred and may not exist.",
		HelpAnchor:      "architecture-rules", Tags: []string{"architecture", "maintainability"}}, "error"},
	{"graphlume/data/", RuleMeta{
		FullDescription: "A call path joins an endpoint to a table with a sensitive classification that a data rule of the architecture: block forbids. Each hop is an edge of its own confidence; read the path in the message before acting.",
		HelpAnchor:      "sensitive-data-rules", Tags: []string{"security", "sensitive-data"}}, "error"},
	{"graphlume/blindspot/", RuleMeta{
		FullDescription: "Part of the repository GraphLume could not analyse completely: an unresolved call, an unparsed file, an endpoint or table nothing maps to. It bounds what other results can claim; it is not a defect in the code.",
		HelpAnchor:      "blindspots", Tags: []string{"coverage"}}, "warning"},
	{"graphlume.policy.", RuleMeta{
		FullDescription: "A rule in the policy: block of .graphlume.yml is violated. A violation about the change as a whole is anchored to a changed file, and its message says what it is about.",
		HelpAnchor:      "policy-rules", Tags: []string{"policy"}}, "error"},
	{"graphlume.verify.", RuleMeta{
		FullDescription: "A completed change does not honour the task contract it was compiled against. A result on a compiler-proven relationship is a fact; one on an inferred relationship is a lead and is never reported above warning.",
		HelpAnchor:      "verify-findings", Tags: []string{"agent-contract"}}, "warning"},
	{"graphlume.taint.", RuleMeta{
		FullDescription: "A chain of calls runs from an entry point to a call named like a dangerous sink, with no sanitizer on the way. It is a call path, not a proven data flow, and is never reported above warning.",
		HelpAnchor:      "taint-paths", Tags: []string{"security"}}, "warning"},
	{"graphlume.vulns.", RuleMeta{
		FullDescription: "A declared dependency's version falls in, or could not be compared with, the affected range of an advisory you supplied. The result says whether the indexed code references a symbol the advisory names.",
		HelpAnchor:      "dependency-advisories", Tags: []string{"security", "dependency"}}, "warning"},
}

// RuleFor builds the reportingDescriptor for f's rule: the finding's own
// metadata over its family's defaults, at the family's default level.
func RuleFor(f Finding) SARIFRule {
	meta, level := RuleMeta{}, "warning"
	for _, fam := range families {
		if strings.HasPrefix(f.RuleID, fam.prefix) {
			meta, level = fam.meta, fam.defaultLevel
			break
		}
	}
	if f.Rule.FullDescription != "" {
		meta.FullDescription = f.Rule.FullDescription
	}
	if f.Rule.HelpAnchor != "" {
		meta.HelpAnchor = f.Rule.HelpAnchor
	}
	if f.Rule.SecuritySeverity != "" {
		meta.SecuritySeverity = f.Rule.SecuritySeverity
	}
	tags := append(append([]string(nil), meta.Tags...), f.Rule.Tags...)
	slices.Sort(tags)
	tags = slices.Compact(tags)

	r := SARIFRule{ID: f.RuleID, ShortDescription: SARIFText{Text: f.RuleDescription},
		DefaultConfiguration: &SARIFRuleConfig{Level: level}}
	if meta.FullDescription != "" {
		r.FullDescription = &SARIFText{Text: meta.FullDescription}
	}
	if meta.HelpAnchor != "" {
		r.HelpURI = DocsBase + "#" + meta.HelpAnchor
	}
	if len(tags) > 0 || meta.SecuritySeverity != "" {
		r.Properties = &SARIFRuleProperties{Tags: tags, SecuritySeverity: meta.SecuritySeverity}
	}
	return r
}

// SecurityBand maps GraphLume's qualitative severity to GitHub's
// security-severity: the midpoint of the band GitHub gives that word (critical
// over 9.0, high 7.0-8.9, medium 4.0-6.9, low 0.1-3.9), so the alert shows the
// word the finding used and rounding at either edge never moves it. "" for an
// unknown word: no number is better than an invented one.
func SecurityBand(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return "9.5"
	case "high":
		return "8.0"
	case "medium", "moderate":
		return "5.5"
	case "low":
		return "2.0"
	}
	return ""
}

func levelRank(level string) int {
	switch level {
	case "error":
		return 3
	case "warning":
		return 2
	case "note":
		return 1
	}
	return 0
}

// ruleSet declares each rule once, in first-seen order of the sorted findings.
// defaultConfiguration.level is the most severe level the rule produced, so a
// reader of the rule list sees what its results looked like.
type ruleSet struct {
	order []string
	first map[string]Finding
	level map[string]string
}

func newRuleSet() *ruleSet {
	return &ruleSet{first: map[string]Finding{}, level: map[string]string{}}
}

func (s *ruleSet) observe(f Finding) {
	if _, ok := s.first[f.RuleID]; !ok {
		s.order = append(s.order, f.RuleID)
		s.first[f.RuleID] = f
	}
	if lv := findingLevel(f); levelRank(lv) > levelRank(s.level[f.RuleID]) {
		s.level[f.RuleID] = lv
	}
}

func (s *ruleSet) descriptors() []SARIFRule {
	out := make([]SARIFRule, 0, len(s.order))
	for _, id := range s.order {
		r := RuleFor(s.first[id])
		r.DefaultConfiguration.Level = s.level[id]
		out = append(out, r)
	}
	return out
}
```

Add `MaxRuleTags = 10` to `internal/report/rules.go` now. Task 5 moves it into the limits block in `limits.go`:

```go
// MaxRuleTags is how many tags of a rule GitHub code scanning keeps.
const MaxRuleTags = 10
```

In `findings.go` `FromDataViolations`, add `Rule: RuleMeta{SecuritySeverity: SecurityBand(v.Severity)}` to the `Finding` literal.

In `internal/cli/policy.go`, replace `policySARIFLog` lines 413-446 with the loop below and add the helper:

```go
	findings := append([]report.Finding(nil), extra...)
	for _, v := range res.Violations {
		f := policyRuleFinding(infos[v.Rule])
		f.RuleID, f.Message, f.Path, f.Line, f.Confidence = v.RuleID, v.Message, v.Path, v.Line, v.Confidence
		f.Severity = "high"
		if v.Severity == policy.SeverityWarning {
			f.Severity = "medium" // SARIF level "warning"
		}
		if f.Path == "" {
			f.Path = anchor
		}
		findings = append(findings, f)
	}
	log := report.BuildSARIF(Version, findings, opts...)

	run := &log.Runs[0]
	have := map[string]bool{}
	for _, r := range run.Tool.Driver.Rules {
		have[r.ID] = true
	}
	for _, name := range res.Evaluated {
		if info := infos[name]; !have[info.ID] {
			run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, report.RuleFor(policyRuleFinding(info)))
		}
	}
	sort.Slice(run.Tool.Driver.Rules, func(i, j int) bool { return run.Tool.Driver.Rules[i].ID < run.Tool.Driver.Rules[j].ID })
```

```go
// policyRuleFinding carries a rule type's SARIF metadata: a short title, and
// the catalogue's summary as the full description.
func policyRuleFinding(info policy.RuleInfo) report.Finding {
	return report.Finding{
		RuleID: info.ID, RuleDescription: "Policy rule " + info.Name,
		Rule: report.RuleMeta{FullDescription: info.Summary},
	}
}
```

Create `docs/reference/sarif-rules.md`:
- Title: `# SARIF rules`.
- An intro paragraph: every SARIF log GraphLume writes, and which command emits which family.
- `## Rule IDs`: the decision-1 scheme. The three frozen v1.0.0 slash families, the dot scheme for everything else, and why ids never change (alert continuity).
- One `##` heading per family, in this order: `Architecture rules`, `Sensitive-data rules`, `Blindspots`, `Policy rules`, `Verify findings`, `Taint paths`, `Dependency advisories`.
- Each family section gives the id pattern, which command emits it, how its level is chosen, and its tags. Security families also give their `security-severity`:
  - data: the `SecurityBand` of the rule's severity.
  - taint: `5.5`, with the lead reasoning from decision 4.
  - vulns: the CVSS v3 base score when the advisory has one, else the `SecurityBand` of the advisory's own severity word, else none.
- Under `Policy rules`, list every `graphlume.policy.*` id from `policy.Catalogue()`.

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/report ./internal/cli -run 'SARIF|Rule|SecurityBand|HelpAnchors|Policy|CICheck|Report'`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/rules.go internal/report/rules_test.go internal/report/sarif.go internal/report/findings.go \
  internal/cli/policy.go internal/cli/sarif_test.go docs/reference/sarif-rules.md
git commit -m "Give SARIF rules a full description, help link, default level and security metadata"
```

---

### Task 4: `graphlumeFinding/v1` partial fingerprints

**Files:**
- Create: `internal/report/fingerprint.go`, `internal/report/fingerprint_test.go`
- Modify: `internal/report/sarif.go` (the `Finding.Symbol` field, `SARIFResult.PartialFingerprints`, the `sarifConfig.lines` field, the `BuildSARIF` loop, `sortFindings`), `internal/report/findings.go:18-25, 36-45`, `internal/cli/sarif.go`

**Interfaces:**
- Consumes: `cfg.artifactPath` (Task 2).
- Produces:
  - `const FingerprintKey = "graphlumeFinding/v1"`
  - `type LineSource func(rel string) ([]byte, error)`
  - `func WithLineSource(src LineSource) SARIFOption`
  - `Finding.Symbol string`
  - `SARIFResult.PartialFingerprints map[string]string`

- [ ] **Step 1: Write the failing tests.** Create `internal/report/fingerprint_test.go`:

```go
package report

import (
	"os"
	"strings"
	"testing"
)

func fp(t *testing.T, log SARIFLog, i int) string {
	t.Helper()
	got := log.Runs[0].Results[i].PartialFingerprints[FingerprintKey]
	if got == "" {
		t.Fatalf("result %d has no %s", i, FingerprintKey)
	}
	return got
}

func files(m map[string]string) LineSource {
	return func(rel string) ([]byte, error) {
		s, ok := m[rel]
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(s), nil
	}
}

func TestFingerprintSurvivesALineShift(t *testing.T) {
	at := func(line int) SARIFLog {
		return BuildSARIF("v", []Finding{{RuleID: "graphlume/arch/r", Path: "web/h.go", Line: line,
			Symbol: "web/Handler -> repo/Save CALLS", Message: "m"}})
	}
	if fp(t, at(10), 0) != fp(t, at(42), 0) {
		t.Error("moving a finding down the file changed its fingerprint")
	}
}

func TestFingerprintSurvivesALineShiftWithoutASymbol(t *testing.T) {
	before := BuildSARIF("v", []Finding{{RuleID: "graphlume.policy.no-new-cycles", Path: "b/b.go", Line: 3,
		Message: "cycle b -> a -> b, b/b.go:3"}}, WithLineSource(files(map[string]string{"b/b.go": "package b\n\nimport \"a\"\n"})))
	after := BuildSARIF("v", []Finding{{RuleID: "graphlume.policy.no-new-cycles", Path: "b/b.go", Line: 5,
		Message: "cycle b -> a -> b, b/b.go:5"}}, WithLineSource(files(map[string]string{"b/b.go": "package b\n\n// one\n// two\nimport  \"a\"\n"})))
	if fp(t, before, 0) != fp(t, after, 0) {
		t.Error("two comment lines above the import changed the fingerprint")
	}
}

func TestFingerprintIgnoresLineEndings(t *testing.T) {
	mk := func(body string) string {
		return fp(t, BuildSARIF("v", []Finding{{RuleID: "r", Path: "a.go", Line: 2, Message: "m"}},
			WithLineSource(files(map[string]string{"a.go": body}))), 0)
	}
	if mk("package a\nvar x = 1\n") != mk("package a\r\nvar x = 1\r\n") {
		t.Error("CRLF and LF checkouts of the same line hash differently")
	}
}

func TestFingerprintSeparatesIdenticalViolationsInOneFile(t *testing.T) {
	f := Finding{RuleID: "graphlume/arch/r", Path: "web/h.go", Symbol: "web/Handler -> repo/Save CALLS", Message: "m"}
	a, b := f, f
	a.Line, b.Line = 10, 20
	log := BuildSARIF("v", []Finding{a, b})
	x, y := fp(t, log, 0), fp(t, log, 1)
	if x == y {
		t.Fatalf("two violations in one file share fingerprint %s", x)
	}
	if !strings.HasSuffix(x, ":1") || !strings.HasSuffix(y, ":2") || x[:len(x)-2] != y[:len(y)-2] {
		t.Errorf("want one identity with ordinals :1 and :2, got %s and %s", x, y)
	}
}

func TestFingerprintKeepsSameNamedSymbolsInTwoFilesApart(t *testing.T) {
	log := BuildSARIF("v", []Finding{
		{RuleID: "graphlume.verify.missed-caller", Path: "a/h.go", Line: 1, Symbol: "Handler", Message: "m"},
		{RuleID: "graphlume.verify.missed-caller", Path: "b/h.go", Line: 1, Symbol: "Handler", Message: "m"},
	})
	if fp(t, log, 0) == fp(t, log, 1) {
		t.Error("same-named symbols in two files collapsed into one alert")
	}
}

func TestFingerprintChangesWithTheRule(t *testing.T) {
	f := Finding{RuleID: "graphlume/arch/a", Path: "x.go", Line: 1, Symbol: "S", Message: "m"}
	g := f
	g.RuleID = "graphlume/arch/b"
	if fp(t, BuildSARIF("v", []Finding{f}), 0) == fp(t, BuildSARIF("v", []Finding{g}), 0) {
		t.Error("two rules share a fingerprint")
	}
}

// A path-qualified FQN (model.DefaultFQN is path + ":" + name) must not tie
// the fingerprint to the file: moving the file keeps the alert.
func TestFingerprintIgnoresTheFilePathInASymbolFQN(t *testing.T) {
	a := BuildSARIF("v", []Finding{{RuleID: "r", Path: "web/h.go", Line: 1, Symbol: "web/h.go:Handler", Message: "m"}})
	b := BuildSARIF("v", []Finding{{RuleID: "r", Path: "api/h.go", Line: 1, Symbol: "api/h.go:Handler", Message: "m"}})
	if fp(t, a, 0) != fp(t, b, 0) {
		t.Error("moving the file changed a symbol finding's fingerprint")
	}
}

func TestLineSourceReadsEachFileOnce(t *testing.T) {
	reads := map[string]int{}
	src := func(rel string) ([]byte, error) { reads[rel]++; return []byte("a\nb\nc\n"), nil }
	var fs []Finding
	for i := 1; i <= 3; i++ {
		fs = append(fs, Finding{RuleID: "r", Path: "x.go", Line: i, Message: "m"}, Finding{RuleID: "r", Path: "gone.go", Line: i, Message: "m"})
	}
	BuildSARIF("v", fs, WithLineSource(src))
	if reads["x.go"] != 1 || reads["gone.go"] != 1 {
		t.Errorf("reads = %v, want each file read once", reads)
	}
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run Fingerprint ./internal/report`
Expected: compile failure: `unknown field Symbol in struct literal`, `undefined: FingerprintKey`.

- [ ] **Step 3: Implement.**

Changes in `sarif.go`:
- Add to `Finding`:

```go
	// Symbol is the finding's identity in code without its file path
	// ("web/Handler -> repo/Save CALLS", a definition name). The partial
	// fingerprint hashes it so an alert survives line shifts and file moves.
	Symbol string
```

- Add to `SARIFResult`, between `Locations` and `Properties`: `PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"``.
- Add `lines LineSource` to `sarifConfig`.
- In `sortFindings`, insert a tie-breaker on `Symbol` after the `Message` comparison.
- In `BuildSARIF`, create `fp := newFingerprinter(cfg.lines)` before the loop, and replace the located branch with:

```go
		local, out, ok := cfg.artifactPath(f.Path)
		if !ok {
			outside++
			continue
		}
		res := newResult(f, out)
		res.PartialFingerprints = map[string]string{FingerprintKey: fp.next(f, local, out)}
		results = append(results, res)
```

Create `internal/report/fingerprint.go`:

```go
package report

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// FingerprintKey names GraphLume's partial fingerprint. Versioned: changing
// what is hashed must change the key, or code scanning would match new hashes
// against old ones and re-open every alert.
const FingerprintKey = "graphlumeFinding/v1"

// LineSource reads a file by its path relative to the index root. Fingerprints
// of findings without a symbol hash the text of their line through it.
type LineSource func(rel string) ([]byte, error)

// WithLineSource lets fingerprints read the line a finding points at.
func WithLineSource(src LineSource) SARIFOption {
	return func(c *sarifConfig) { c.lines = src }
}

// fingerprinter computes, in result order:
//
//	sha256(rule, "symbol", symbol)                 when the finding names a symbol
//	sha256(rule, "line", path, normalised line)    else, when the line can be read
//	sha256(rule, "message", path, message with digits masked) otherwise
//
// truncated to 128 bits, then ":<n>", the n-th result with that identity. The
// ordinal keeps two identical violations in one file apart and survives line
// shifts, because shifting lines does not reorder them.
type fingerprinter struct {
	src   LineSource
	files map[string][]string
	seen  map[string]int
}

func newFingerprinter(src LineSource) *fingerprinter {
	return &fingerprinter{src: src, files: map[string][]string{}, seen: map[string]int{}}
}

func (fp *fingerprinter) next(f Finding, local, out string) string {
	h := sha256.New()
	field := func(parts ...string) {
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write([]byte{0})
		}
	}
	field(f.RuleID)
	if sym := normalizeSymbol(f.Symbol, f.Path, local); sym != "" {
		field("symbol", sym)
	} else if text, ok := fp.lineText(local, f.Line); ok {
		field("line", out, text)
	} else {
		field("message", out, maskDigits(f.Message))
	}
	base := hex.EncodeToString(h.Sum(nil))[:32]
	fp.seen[base]++
	return base + ":" + strconv.Itoa(fp.seen[base])
}

// lineText is the whitespace-normalised text of a line; false for a blank or
// unreadable line. Each file is read once, failures included.
func (fp *fingerprinter) lineText(local string, line int) (string, bool) {
	if fp.src == nil || line <= 0 {
		return "", false
	}
	lines, cached := fp.files[local]
	if !cached {
		if data, err := fp.src(local); err == nil {
			lines = strings.Split(string(data), "\n")
		}
		fp.files[local] = lines
	}
	if line > len(lines) {
		return "", false
	}
	text := strings.Join(strings.Fields(lines[line-1]), " ")
	return text, text != ""
}

// normalizeSymbol collapses whitespace and strips a "<path>:" qualifier: a
// path-qualified FQN would tie the identity to the file.
func normalizeSymbol(sym, raw, local string) string {
	sym = strings.Join(strings.Fields(sym), " ")
	for _, p := range []string{raw, local} {
		if p != "" {
			sym = strings.TrimPrefix(sym, p+":")
		}
	}
	return sym
}

// maskDigits replaces each run of digits with '#', so a count or a line
// number quoted in a message does not change the identity.
func maskDigits(s string) string {
	var b strings.Builder
	inDigits := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			if !inDigits {
				b.WriteByte('#')
			}
			inDigits = true
			continue
		}
		inDigits = false
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
```

Converters (`findings.go`):
- **`FromBlindspots`:** `Symbol: b.Target`.
- **`FromViolations`:** `Symbol: fmt.Sprintf("%s/%s -> %s/%s %s", v.From, v.FromName, v.To, v.ToName, v.Kind)`. Components, not paths: a move inside a component keeps the alert.
- **`FromDataViolations`:** `Symbol: v.Path.Endpoint + " -> " + v.Path.Table`.

`internal/cli/sarif.go` gains the second option:

```go
// sarifSourceOptions anchors every SARIF producer at the repository root, and
// lets fingerprints read a finding's line through the same root-contained
// reader lockfiles use, so policy, ci, verify, taint and vulns agree.
func sarifSourceOptions(root string) []report.SARIFOption {
	return []report.SARIFOption{
		report.WithSourceRoot(root),
		report.WithLineSource(report.LineSource(repoFileReader(root))),
	}
}
```

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/report ./internal/cli -run 'Fingerprint|LineSource|SARIF|Policy|CICheck|Report'`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/fingerprint.go internal/report/fingerprint_test.go internal/report/sarif.go \
  internal/report/findings.go internal/cli/sarif.go
git commit -m "Add graphlumeFinding/v1 partial fingerprints to SARIF results"
```

---

### Task 5: GitHub's limits: 25,000 results per run and 10 MB gzipped, with notifications

**Files:**
- Create: `internal/report/limits.go`, `internal/report/limits_test.go`
- Modify: `internal/report/sarif.go` (`BuildSARIF`), `internal/report/rules.go` (move `MaxRuleTags` into limits.go), `internal/cli/ci.go:134-138`, `internal/cli/policy.go:379-385`, `internal/cli/report.go:115-119`

**Interfaces:**
- Produces:
  - `const MaxResultsPerRun = 25000`
  - `const MaxUploadGzipBytes = 10 * 1000 * 1000`
  - `const MaxRuleTags = 10` (moved here)
  - `func EncodeSARIF(log SARIFLog) ([]byte, error)`: indented JSON plus `'\n'`. Every producer in Tasks 6-10 encodes through it.

- [ ] **Step 1: Write the failing tests.** Create `internal/report/limits_test.go`:

```go
package report

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func capFixture(n int) []Finding {
	fs := make([]Finding, 0, n)
	for i := 0; i < n; i++ {
		sev := "low"
		switch i % 30 {
		case 0:
			sev = "high"
		case 1:
			sev = "medium"
		}
		fs = append(fs, Finding{RuleID: "graphlume/blindspot/unresolved_call", Severity: sev,
			Message: fmt.Sprintf("m%06d", i), Path: fmt.Sprintf("p/f%05d.go", i), Line: 1, Symbol: fmt.Sprintf("s%06d", i)})
	}
	return fs
}

func TestBuildSARIFCapsResultsMostSevereFirst(t *testing.T) {
	const n = MaxResultsPerRun + 5000
	log := BuildSARIF("v", capFixture(n))
	run := log.Runs[0]
	if len(run.Results) != MaxResultsPerRun {
		t.Fatalf("results = %d, want the per-run limit %d", len(run.Results), MaxResultsPerRun)
	}
	levels := map[string]int{}
	for i, r := range run.Results {
		levels[r.Level]++
		if i > 0 && run.Results[i-1].Locations[0].PhysicalLocation.ArtifactLocation.URI >
			r.Locations[0].PhysicalLocation.ArtifactLocation.URI {
			t.Fatal("kept results are not in the stable order")
		}
	}
	if levels["error"] != n/30 || levels["warning"] != n/30 {
		t.Errorf("levels = %v: every error and warning must be kept before any note", levels)
	}
	var note string
	for _, nf := range run.Invocations[0].ToolExecutionNotifications {
		note += nf.Message.Text
	}
	if !strings.Contains(note, "5000 of 30000 results") || !strings.Contains(note, "0 error, 0 warning, 5000 note") {
		t.Errorf("truncation notification = %q", note)
	}
	a, _ := json.Marshal(log)
	b, _ := json.Marshal(BuildSARIF("v", capFixture(n)))
	if !bytes.Equal(a, b) {
		t.Error("capped output is not deterministic")
	}
}

func gz(t *testing.T, data []byte) int {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Len()
}

func TestEncodeSARIFStaysUnderTheUploadLimit(t *testing.T) {
	fs := make([]Finding, 0, 3000)
	for i := 0; i < 3000; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprint(i)))
		sev := "low"
		if i%10 == 0 {
			sev = "high"
		}
		fs = append(fs, Finding{RuleID: "r", Severity: sev, Message: strings.Repeat(hex.EncodeToString(sum[:]), 4),
			Path: fmt.Sprintf("f%05d.go", i), Line: 1, Symbol: fmt.Sprint(i)})
	}
	const limit = 64 << 10
	data, err := encodeSARIF(BuildSARIF("v", fs), limit)
	if err != nil {
		t.Fatal(err)
	}
	if got := gz(t, data); got > limit {
		t.Fatalf("gzipped size %d exceeds the limit %d", got, limit)
	}
	var log SARIFLog
	if err := json.Unmarshal(data, &log); err != nil {
		t.Fatal(err)
	}
	run := log.Runs[0]
	if len(run.Results) == 0 || len(run.Results) >= 3000 {
		t.Fatalf("results = %d, want some dropped", len(run.Results))
	}
	errors := 0
	for _, r := range run.Results {
		if r.Level == "error" {
			errors++
		}
	}
	if errors != min(300, len(run.Results)) {
		t.Errorf("kept %d errors of 300 with %d results: the most severe must go first", errors, len(run.Results))
	}
	last := run.Invocations[0].ToolExecutionNotifications
	if !strings.Contains(last[len(last)-1].Message.Text, "upload limit") {
		t.Errorf("no size notification: %+v", last)
	}
	again, _ := encodeSARIF(BuildSARIF("v", fs), limit)
	if !bytes.Equal(data, again) {
		t.Error("size trimming is not deterministic")
	}
}

func BenchmarkBuildAndEncodeSARIF25k(b *testing.B) {
	fs := capFixture(MaxResultsPerRun)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := EncodeSARIF(BuildSARIF("v", fs)); err != nil {
			b.Fatal(err)
		}
	}
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'Caps|UploadLimit' ./internal/report`
Expected: compile failure (`undefined: MaxResultsPerRun`, `undefined: encodeSARIF`). Without the cap, `results = 30000`.

- [ ] **Step 3: Confirm the limits.** Read GitHub's "SARIF support for code scanning" page (docs.github.com → code-security → code scanning → integrating with code scanning), section "Validating your SARIF file" / "Limits". Confirm three values:
- 10 MB gzip upload limit
- 25,000 results per run
- 20 tags per rule, of which 10 are kept

If GitHub has changed a value, use the published one and quote it in the comment below. This is an implementation-time read, not a test-time fetch.

- [ ] **Step 4: Implement.** Create `internal/report/limits.go` and move `MaxRuleTags` out of `rules.go` into it.

```go
package report

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"sort"
)

// GitHub code scanning's SARIF limits, from "SARIF support for code scanning",
// section "Validating your SARIF file" (https://docs.github.com/en/
// code-security/code-scanning/integrating-with-code-scanning/
// sarif-support-for-code-scanning), as of 2026-11. Over either limit GitHub
// rejects or silently truncates the upload, so the writer enforces them itself
// and says what it dropped.
const (
	// MaxResultsPerRun is the most results GitHub accepts in one run.
	MaxResultsPerRun = 25000
	// MaxUploadGzipBytes is the 10 MB gzip limit, in decimal megabytes: the
	// smaller reading of "10 MB", so a file is never rejected over the unit.
	MaxUploadGzipBytes = 10 * 1000 * 1000
	// MaxRuleTags is how many tags of a rule GitHub code scanning keeps.
	MaxRuleTags = 10
)

type dropCount struct{ total, errors, warnings, notes int }

// capResults keeps the limit most severe results (error, then warning, then
// note), ties broken by the existing stable order, and returns them in that
// stable order.
func capResults(results []SARIFResult, limit int) ([]SARIFResult, dropCount) {
	if len(results) <= limit {
		return results, dropCount{}
	}
	idx := make([]int, len(results))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		return levelRank(results[idx[a]].Level) > levelRank(results[idx[b]].Level)
	})
	var d dropCount
	for _, i := range idx[limit:] {
		d.total++
		switch results[i].Level {
		case "error":
			d.errors++
		case "warning":
			d.warnings++
		default:
			d.notes++
		}
	}
	keep := append([]int(nil), idx[:limit]...)
	sort.Ints(keep)
	out := make([]SARIFResult, 0, limit)
	for _, i := range keep {
		out = append(out, results[i])
	}
	return out, d
}

func (d dropCount) text(kept int, why string) string {
	return fmt.Sprintf("%d of %d results were left out to stay within %s (%d error, %d warning, %d note dropped); "+
		"the most severe were kept. The command's JSON output lists every finding.",
		d.total, d.total+kept, why, d.errors, d.warnings, d.notes)
}

// EncodeSARIF marshals the log as indented JSON with a trailing newline,
// dropping the least severe results until the gzipped file fits GitHub's
// upload limit, and saying so in a notification.
func EncodeSARIF(log SARIFLog) ([]byte, error) { return encodeSARIF(log, MaxUploadGzipBytes) }

func encodeSARIF(log SARIFLog, limit int) ([]byte, error) {
	all := log.Runs[0].Results
	n := len(all)
	for {
		trial := log
		trial.Runs = append([]SARIFRun(nil), log.Runs...)
		run := &trial.Runs[0]
		if n < len(all) {
			kept, d := capResults(all, n)
			run.Results = kept
			run.Invocations = cloneInvocations(run.Invocations)
			AddNotification(run, "warning", d.text(n, fmt.Sprintf("GitHub code scanning's %d-byte gzipped upload limit", limit)))
		}
		data, err := json.MarshalIndent(trial, "", "  ")
		if err != nil {
			return nil, err
		}
		data = append(data, '\n')
		size, err := gzipSize(data)
		if err != nil {
			return nil, err
		}
		if size <= limit {
			return data, nil
		}
		if n == 0 {
			return nil, fmt.Errorf("SARIF log is %d bytes gzipped with no results left to drop; the upload limit is %d", size, limit)
		}
		next := int(int64(n) * int64(limit) / int64(size) * 9 / 10)
		n = min(next, n-1)
	}
}

func cloneInvocations(in []SARIFInvocation) []SARIFInvocation {
	out := make([]SARIFInvocation, len(in))
	for i, inv := range in {
		out[i] = inv
		out[i].ToolExecutionNotifications = append([]SARIFNotification(nil), inv.ToolExecutionNotifications...)
	}
	return out
}

func gzipSize(data []byte) (int, error) {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return b.Len(), nil
}
```

`next` can come out at zero, and `min(next, n-1)` keeps `n` non-negative, so the loop ends.

In `BuildSARIF`, after the loop:

```go
	results, dropped := capResults(results, MaxResultsPerRun)
```

After the `outside` notification:

```go
	if dropped.total > 0 {
		AddNotification(&run, "warning", dropped.text(len(results),
			fmt.Sprintf("GitHub code scanning's limit of %d results per run", MaxResultsPerRun)))
	}
```

Callers:
- **`ci.go` lines 134-138:** `outputBytes, err = report.EncodeSARIF(sarifLog)` (no extra newline).
- **`policy.go` `policySARIF`:** `return report.EncodeSARIF(policySARIFLog(res, nil, sarifSourceOptions(root)...))`.
- **`report.go` (cli):** `data, err := report.EncodeSARIF(report.BuildSARIF(Version, findings, opts...))`, then `writeOutput(cmd, out, data)`.

- [ ] **Step 5: Run and see them pass; check the budget.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/report ./internal/cli -run 'Caps|UploadLimit|SARIF|Policy|CICheck|Report'`
Expected: PASS.
Run: `nice -n 10 go test -run '^$' -bench BuildAndEncodeSARIF25k -benchmem -count=3 ./internal/report`
Budget: ≤ 1.5 s/op and ≤ 300 MB/op. Record the numbers in the commit body.

- [ ] **Step 6: Commit.**

```bash
git add internal/report/limits.go internal/report/limits_test.go internal/report/sarif.go internal/report/rules.go \
  internal/cli/ci.go internal/cli/policy.go internal/cli/report.go
git commit -m "Cap SARIF output at GitHub's per-run result and upload size limits"
```

---

### Task 6: `verify --format sarif` (builds on Lane E's Finding shape)

**Dependency:** Lane E extends `verify` with checks A–E. `FromVerify` maps every `verify.Finding` field that exists at 90d7c8f and maps any new `Kind` generically. After Lane E merges, add `Line: f.Line` if Lane E introduces a line field. That is the only change, and it is listed under Rebase risk.

**Files:**
- Create: `internal/report/verify.go`, `internal/report/verify_test.go`
- Modify: `internal/report/sarif.go` (`Finding.Lead`, `Finding.Properties`, `findingLevel`, `newResult`), `internal/cli/verify.go:67-72, 75-139`
- Test: `internal/cli/verify_test.go` (append)

**Interfaces:**
- Produces:
  - `func FromVerify(rep verify.Report) []Finding`
  - `Finding.Lead bool`: caps the level at `warning`.
  - `Finding.Properties map[string]string`: merged into result properties with `confidence`.
  - In cli: `verifyOutput(cmd) (format, outPath string, err error)` and `verifySARIF(rep verify.Report, root string) ([]byte, error)`.

- [ ] **Step 1: Write the failing tests.** Create `internal/report/verify_test.go`:

```go
package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestFromVerifyKeepsFactsAndLeadsApart(t *testing.T) {
	rep := verify.Report{Disposition: verify.DispositionFail, Findings: []verify.Finding{
		{Kind: verify.KindMissedCaller, Summary: "PlaceOrder calls the changed CreateOrder", Path: "service.go",
			Symbol: "PlaceOrder", Evidence: "service.go:5", Confidence: model.ConfidenceMedium,
			Standing: verify.StandingLead, Severity: "high"},
		{Kind: verify.KindOutOfScopeEdit, Summary: "x.go is outside the contract", Path: "x.go",
			Evidence: "contract out-of-scope entry", Standing: verify.StandingFact, Severity: "high"},
	}}
	got := map[string]SARIFResult{}
	for _, r := range BuildSARIF("v", FromVerify(rep)).Runs[0].Results {
		got[r.RuleID] = r
	}
	lead, fact := got["graphlume.verify.missed-caller"], got["graphlume.verify.out-of-scope-edit"]
	if lead.Level != "warning" || lead.Properties["standing"] != "lead" || lead.Properties["confidence"] != "medium" {
		t.Errorf("a high-severity lead must be reported at warning, never error: %+v", lead)
	}
	if fact.Level != "error" || fact.Properties["standing"] != "fact" {
		t.Errorf("a high-severity fact = %+v, want error", fact)
	}
}
```

Append to `internal/cli/verify_test.go`:

```go
// TestVerifySARIFKeepsTheExitCodes: SARIF is another rendering of the same
// report; the exit codes are the command and must not move.
func TestVerifySARIFKeepsTheExitCodes(t *testing.T) {
	root := seedVerifyRepo(t)
	c := contractFile(t, root, "Change how Repo.CreateOrder validates its identifier")
	p := filepath.Join(t.TempDir(), "verify.sarif")

	out, err := run(t, root, "verify", "--contract", c, "--changed", "store.go", "--format", "sarif", "--out", p)
	if code := exitCodeOf(err); code != 0 {
		t.Fatalf("advisory must exit 0 with --format sarif, got %d\n%s", code, out)
	}
	found := false
	for _, r := range readSARIF(t, p).Runs[0].Results {
		if r.RuleID == "graphlume.verify.missed-caller" {
			found = true
			if r.Level != "warning" || r.Locations[0].PhysicalLocation.ArtifactLocation.URI != "service.go" {
				t.Errorf("missed caller = %+v", r)
			}
		}
	}
	if !found {
		t.Errorf("the missed caller is not in the SARIF")
	}

	if _, err := run(t, root, "verify", "--contract", c, "--changed", "store.go", "--format", "sarif", "--out", p,
		"--fail-on-leads"); exitCodeOf(err) != 1 {
		t.Errorf("--fail-on-leads with --format sarif exit = %d, want 1", exitCodeOf(err))
	}

	empty := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, root, "verify", "--contract", c, "--changed-from", empty, "--format", "sarif", "--out", p); exitCodeOf(err) != 2 {
		t.Fatalf("unverified exit = %d, want 2", exitCodeOf(err))
	}
	inv := readSARIF(t, p).Runs[0].Invocations
	if len(inv) != 1 || inv[0].ToolExecutionNotifications[0].Level != "error" {
		t.Errorf("an unverified run must say so at level error: %+v", inv)
	}

	if _, err := run(t, root, "--json", "verify", "--contract", c, "--changed", "store.go", "--format", "sarif"); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Errorf("--json with --format sarif must be refused, got %v", err)
	}
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'FromVerify|VerifySARIF' ./internal/report ./internal/cli`
Expected: `undefined: FromVerify`. In cli: `unknown flag: --format`.

- [ ] **Step 3: Implement.**

Changes in `sarif.go`:
- Add to `Finding`:

```go
	// Lead marks a finding on an inferred relationship. Its level is capped
	// at "warning": a lead is something to read, not a build failure.
	Lead bool
	// Properties are extra result properties (standing, status, reachability).
	Properties map[string]string
```

- Change `findingLevel`:

```go
func findingLevel(f Finding) string {
	if lv := sarifLevel(f.Severity); !f.Lead || lv != "error" {
		return lv
	}
	return "warning"
}
```

- In `newResult`, replace the properties block:

```go
	props := make(map[string]string, len(f.Properties)+1)
	for k, v := range f.Properties {
		props[k] = v
	}
	if f.Confidence != "" {
		props["confidence"] = f.Confidence
	}
	if len(props) > 0 {
		res.Properties = props
	}
```

Create `internal/report/verify.go`:

```go
package report

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/verify"
)

// FromVerify converts `graphlume verify` findings. The rule is the question
// that produced the finding; any Kind maps, so a question added later needs no
// change here. A lead is never reported above warning.
func FromVerify(rep verify.Report) []Finding {
	out := make([]Finding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		msg := f.Summary
		if f.Evidence != "" {
			msg += " Evidence: " + f.Evidence + "."
		}
		if f.Detail != "" {
			msg += " " + f.Detail
		}
		out = append(out, Finding{
			RuleID:          "graphlume.verify." + strings.ReplaceAll(string(f.Kind), "_", "-"),
			RuleDescription: "Task contract check: " + strings.ReplaceAll(string(f.Kind), "_", " "),
			Severity:        f.Severity,
			Message:         msg,
			Path:            f.Path,
			Symbol:          f.Symbol,
			Confidence:      string(f.Confidence),
			Lead:            f.Standing != verify.StandingFact,
			Properties:      map[string]string{"standing": string(f.Standing)},
		})
	}
	return out
}
```

In `internal/cli/verify.go`:
- Add flags:
  - `cmd.Flags().String("format", "text", "output format: text, json or sarif")`
  - `cmd.Flags().String("out", "", "write the json or sarif report to this file instead of stdout")`
- At the top of `runVerify`, before reading the contract, add `format, outPath, err := verifyOutput(cmd); if err != nil { return err }`.
- Replace lines 119-125 with `if err := writeVerify(cmd, g, rep, format, outPath); err != nil { return err }`.
- Add:

```go
// verifyOutput reads --format and --out and refuses combinations that would
// silently drop one of them. --json stays a synonym for --format json.
func verifyOutput(cmd *cobra.Command) (format, outPath string, err error) {
	format, _ = cmd.Flags().GetString("format")
	outPath, _ = cmd.Flags().GetString("out")
	jsonOut, _ := cmd.Flags().GetBool("json")
	switch format = strings.ToLower(strings.TrimSpace(format)); format {
	case "", "text":
		format = "text"
		if jsonOut {
			format = "json"
		}
	case "json":
	case "sarif":
		if jsonOut {
			return "", "", errors.New("pass --json or --format sarif, not both")
		}
	default:
		return "", "", fmt.Errorf("--format %q: want text, json or sarif", format)
	}
	if outPath != "" && format == "text" {
		return "", "", errors.New("--out writes json or sarif: pass --format json or --format sarif with it")
	}
	return format, outPath, nil
}

func writeVerify(cmd *cobra.Command, g *Global, rep verify.Report, format, outPath string) error {
	switch format {
	case "sarif":
		data, err := verifySARIF(rep, g.Config().RepoRoot)
		if err != nil {
			return fmt.Errorf("verify: encode SARIF: %w", err)
		}
		return writeOutput(cmd, outPath, data)
	case "json":
		var b bytes.Buffer
		if err := emitJSON(&b, rep); err != nil {
			return err
		}
		return writeOutput(cmd, outPath, b.Bytes())
	}
	renderVerify(cmd, rep)
	return nil
}

// verifySARIF renders the report and states, as run-level notifications, the
// disposition and everything it could not check: an unverified run is an
// error of the setup, and a SARIF that hid it would read as a clean pass.
func verifySARIF(rep verify.Report, root string) ([]byte, error) {
	log := report.BuildSARIF(Version, report.FromVerify(rep), sarifSourceOptions(root)...)
	run := &log.Runs[0]
	level := "note"
	if rep.Disposition == verify.DispositionUnverified {
		level = "error"
	}
	report.AddNotification(run, level, "verify disposition: "+string(rep.Disposition))
	for _, u := range rep.Unknowns {
		report.AddNotification(run, "warning", "not checked: "+u)
	}
	for _, e := range rep.Excluded {
		report.AddNotification(run, "note", "not searched: "+e.Reason)
	}
	return report.EncodeSARIF(log)
}
```

Add `"bytes"` and `"github.com/satyendrakumarsingh/graphlume/internal/report"` to the imports.

**Note on `verifySARIF`:** `BuildSARIF` may already have opened the invocation with a `warning` notification for a locationless finding. The disposition notification is still added. Notification order is deterministic.

The CLI test reads `Invocations[0].ToolExecutionNotifications[0]`. An unverified run has no findings, so no warning precedes the disposition, and the `[0]` index is valid.

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'FromVerify|Verify' ./internal/report ./internal/cli`
Expected: PASS. This includes every existing `TestVerify*` with unchanged exit codes.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/verify.go internal/report/verify_test.go internal/report/sarif.go internal/cli/verify.go internal/cli/verify_test.go
git commit -m "Add --format sarif to verify, with leads capped at warning"
```

---

### Task 7: `graphlume taint` with text, JSON and SARIF output

**Files:**
- Create: `internal/taint/load.go`, `internal/report/taint.go`, `internal/report/taint_test.go`, `internal/cli/taint.go`, `internal/cli/taint_test.go`
- Modify: `internal/mcp/taint.go:98-133`, `internal/cli/root.go:211`, `internal/cli/structure_test.go:930-932`, `docs/CLI.md` (add a `### \`taint\`` section; `TestEveryCommandIsDocumented` requires it), then run `scripts/sync-cli-reference.sh`

**Interfaces:**
- Produces:
  - `type taint.Index interface{ Files; Symbols; Edges; ReferencesNamed }`: `*registry.Registry` satisfies it.
  - `func taint.Load(ctx context.Context, idx Index, runID int64, rules []Rule) (Input, error)`
  - `func report.FromTaint(rep taint.Report) []Finding`
  - `func newTaintCmd(g *Global) *cobra.Command`

- [ ] **Step 1: Write the failing tests.** Create `internal/report/taint_test.go`:

```go
package report

import (
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/taint"
)

func TestFromTaintReportsTheSinkAsALead(t *testing.T) {
	rep := taint.Report{Findings: []taint.Finding{{RuleID: "cmd-injection", Severity: "critical", Confidence: "medium",
		Summary: "call path from run to exec.Command", Path: []taint.FlowStep{
			{File: "web/h.go", Line: 12, Symbol: "run", Kind: "source"},
			{File: "web/h.go", Line: 17, Symbol: "exec.Command", Kind: "sink"},
		}}}}
	log := BuildSARIF("v", FromTaint(rep))
	r, rule := log.Runs[0].Results[0], log.Runs[0].Tool.Driver.Rules[0]
	loc := r.Locations[0].PhysicalLocation
	if r.RuleID != "graphlume.taint.cmd-injection" || r.Level != "warning" ||
		loc.ArtifactLocation.URI != "web/h.go" || loc.Region.StartLine != 17 {
		t.Errorf("result = %+v, want the sink at warning", r)
	}
	if rule.Properties == nil || rule.Properties.SecuritySeverity != "5.5" ||
		!slices.Contains(rule.Properties.Tags, "external/cwe/cwe-78") || !slices.Contains(rule.Properties.Tags, "security") {
		t.Errorf("rule = %+v", rule)
	}
}
```

Create `internal/cli/taint_test.go`:

```go
package cli

import (
	"path/filepath"
	"testing"
)

func taintFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/t\n\ngo 1.22\n",
		"web/h.go": `package web

import (
	"net/http"
	"os/exec"
)

func Register() {
	http.HandleFunc("/run", run)
}

func run(w http.ResponseWriter, r *http.Request) {
	helper(r.URL.Query().Get("c"))
}

func helper(c string) {
	cmd := exec.Command(c)
	_ = cmd.Run()
}
`,
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func TestTaintCommandWritesSARIF(t *testing.T) {
	root := taintFixture(t)
	p := filepath.Join(t.TempDir(), "taint.sarif")
	if out, err := run(t, root, "taint", "--format", "sarif", "--out", p); err != nil {
		t.Fatalf("taint --format sarif: %v\n%s", err, out)
	}
	run0 := readSARIF(t, p).Runs[0]
	if len(run0.Results) != 1 {
		t.Fatalf("results = %+v, want the one call path", run0.Results)
	}
	r := run0.Results[0]
	loc := r.Locations[0].PhysicalLocation
	if r.RuleID != "graphlume.taint.cmd-injection" || r.Level != "warning" || loc.ArtifactLocation.URI != "web/h.go" ||
		loc.Region == nil || loc.Region.StartLine != 17 || r.Properties["confidence"] == "exact" {
		t.Errorf("result = %+v", r)
	}
	if len(run0.Invocations) == 0 || len(run0.Invocations[0].ToolExecutionNotifications) == 0 {
		t.Error("the analysis's blindspots must travel as notifications")
	}
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'FromTaint|TaintCommand' ./internal/report ./internal/cli`
Expected: `undefined: FromTaint`. In cli: `unknown command "taint" for "graphlume"`.

- [ ] **Step 3: Implement.** Create `internal/taint/load.go`:

```go
package taint

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Index is the read surface Load needs. *registry.Registry satisfies it.
type Index interface {
	Files(ctx context.Context, runID int64) ([]model.File, error)
	Symbols(ctx context.Context, runID int64) ([]model.Symbol, error)
	Edges(ctx context.Context, runID int64) ([]model.Edge, error)
	ReferencesNamed(ctx context.Context, runID int64, names []string) ([]registry.ReferenceSite, error)
}

// Load reads what Analyze needs for one run: every file, symbol and edge, and
// the call sites named like a sink of rules. The MCP tool and the taint command
// both load through it, so they can never analyse different inputs.
func Load(ctx context.Context, idx Index, runID int64, rules []Rule) (Input, error) {
	files, err := idx.Files(ctx, runID)
	if err != nil {
		return Input{}, fmt.Errorf("read files: %w", err)
	}
	symbols, err := idx.Symbols(ctx, runID)
	if err != nil {
		return Input{}, fmt.Errorf("read symbols: %w", err)
	}
	edges, err := idx.Edges(ctx, runID)
	if err != nil {
		return Input{}, fmt.Errorf("read edges: %w", err)
	}
	refs, err := idx.ReferencesNamed(ctx, runID, SinkNames(rules))
	if err != nil {
		return Input{}, fmt.Errorf("read call sites: %w", err)
	}
	filePath := make(map[int64]string, len(files))
	for _, f := range files {
		filePath[f.ID] = filepath.ToSlash(f.Path)
	}
	sites := make([]CallSite, 0, len(refs))
	for _, r := range refs {
		if strings.Contains(r.Kind, "call") {
			sites = append(sites, CallSite{File: filepath.ToSlash(r.File), Line: r.Line, Name: r.Name, Receiver: r.Receiver})
		}
	}
	return Input{Symbols: symbols, Edges: edges, FilePath: filePath, Sites: sites}, nil
}
```

In `internal/mcp/taint.go` `analyzeTaint`:
- Replace lines 103-132 (the four reads and the two loops) with:

```go
	rules := taint.DefaultRules()
	in, err := taint.Load(ctx, s.deps.Registry, runID, rules)
	if err != nil {
		return fail(err, "taint: %v")
	}
	rep := taint.Analyze(ctx, in, rules, taint.Options{
```

- Keep the rest unchanged, and drop the now-unused `path/filepath` import.

Create `internal/report/taint.go`:

```go
package report

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/taint"
)

// taintCWE is the CWE each built-in taint rule is an instance of, as GitHub's
// external/cwe tag.
var taintCWE = map[string]string{
	"cmd-injection": "external/cwe/cwe-78",
	"sql-injection": "external/cwe/cwe-89",
}

// FromTaint converts taint call paths. The location is the sink call, where a
// fix goes; the message carries the whole path. Every taint finding is a lead.
func FromTaint(rep taint.Report) []Finding {
	out := make([]Finding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		tags := []string{"security"}
		if cwe := taintCWE[f.RuleID]; cwe != "" {
			tags = append(tags, cwe)
		}
		fd := Finding{
			RuleID:          "graphlume.taint." + f.RuleID,
			RuleDescription: "Call path from an entry point to a " + f.RuleID + " sink",
			Severity:        f.Severity,
			Message:         f.Summary,
			Confidence:      f.Confidence,
			Lead:            true,
			Rule:            RuleMeta{Tags: tags, SecuritySeverity: SecurityBand("medium")},
		}
		if len(f.Path) > 0 {
			src, sink := f.Path[0], f.Path[len(f.Path)-1]
			hops := make([]string, 0, len(f.Path))
			for _, st := range f.Path {
				hops = append(hops, fmt.Sprintf("%s (%s:%d)", st.Symbol, st.File, st.Line))
			}
			fd.Message += ": " + strings.Join(hops, " -> ")
			fd.Path, fd.Line, fd.Symbol = sink.File, sink.Line, src.Symbol+" -> "+sink.Symbol
		}
		out = append(out, fd)
	}
	return out
}
```

Create `internal/cli/taint.go`:
- `newTaintCmd(g *Global) *cobra.Command`, with `Use: "taint"`, `Args: cobra.NoArgs`.
- Flags:
  - `--format` (default `text`)
  - `--out`
  - `--max-call-depth` (int, default 0 = taint's default of 8, valid 0-32)
  - `--max-states-per-source` (int, default 0 = 2000, valid 0-100000)
- `Long`: the paragraphs of the `internal/taint` package doc condensed to what a finding means, what it never claims and what it cannot see, plus the three formats and "exit 0 whatever is found; it is a list of leads, not a gate".
- `RunE` steps:
  1. Validate `--format` ∈ {text, json, sarif}, refuse `--json` with `--format sarif`, and check both ranges, each with an error naming the flag.
  2. `s, err := openQuery(ctx, g)`, then `defer s.close()`.
  3. `rules := taint.DefaultRules()`, then `in, err := taint.Load(ctx, s.reg, s.runID, rules)`, wrapping errors with `taint: %w`.
  4. `rep := taint.Analyze(ctx, in, rules, taint.Options{MaxCallDepth: depth, MaxStatesPerSource: states})`. If `ctx.Err() != nil`, return it.
  5. **sarif:** `log := report.BuildSARIF(Version, report.FromTaint(rep), sarifSourceOptions(g.Config().RepoRoot)...)`. Call `report.AddNotification(&log.Runs[0], "note", b)` for each `rep.Blindspots`, then `report.EncodeSARIF(log)` and `writeOutput(cmd, outPath, data)`.
  6. **json or `g.JSON`:** `emitJSON` into a buffer, then `writeOutput`.
  7. **text:** `renderTaint(&b, rep)`. It writes the summary sentence `taintReply` uses (`"%d call path(s) from %d entry point(s) to a sink, %d definition(s) visited. Leads to inspect, not proven data flows; none is exact."`, or the no-path sentence). Then, per finding, `SEVERITY rule (confidence)`, the summary, one `kind symbol file:line` line per step, and `note: <blindspot>` lines. Finish with `writeOutput`.

Register `newTaintCmd(g),` after `newVulnsCmd(g),` in `internal/cli/root.go:211`.

In `structure_test.go` lines 930-932, replace the comment and `"taint": "tool",` with `"taint": "taint",`.

In `docs/CLI.md`, add a `### \`taint\`` section after `vulns`, with "**Answers:**", the flag table and an example run on the fixture above. Then run `sh scripts/sync-cli-reference.sh`.

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'Taint|EveryAgentToolHasACommand|EveryCommandIsDocumented|TheCLIReferenceCopyMatches' ./internal/report ./internal/cli ./internal/mcp ./internal/taint`
Expected: PASS. This includes the existing `internal/mcp/taint_test.go`.

- [ ] **Step 5: Commit.**

```bash
git add internal/taint/load.go internal/mcp/taint.go internal/report/taint.go internal/report/taint_test.go \
  internal/cli/taint.go internal/cli/taint_test.go internal/cli/root.go internal/cli/structure_test.go docs/CLI.md docs/reference/cli.md
git commit -m "Add the taint command with text, JSON and SARIF output, sharing the MCP tool's loader"
```

---

### Task 8: Keep an advisory's CVSS v3 vector and score it

**Files:**
- Create: `internal/report/cvss.go`, `internal/report/cvss_test.go`
- Modify: `internal/capability/supplychain/osv.go:20-29, 341-354`, `internal/capability/supplychain/report.go:14-28, 228, 338`
- Test: `internal/capability/supplychain/osv_test.go` (append)

**Interfaces:**
- Produces:
  - `Advisory.CVSS string`
  - `Finding.CVSS string` (`json:"cvss_v3,omitempty"`)
  - `func report.CVSS3BaseScore(vector string) (float64, bool)`

- [ ] **Step 1: Write the failing tests.** Append to `internal/capability/supplychain/osv_test.go`:

```go
// TestAdvisoryKeepsItsCVSSv3Vector: the first severity entry was kept only
// when database_specific had no word, and whatever its type; the CVSS vector
// GitHub's security-severity needs was lost for every GHSA record.
func TestAdvisoryKeepsItsCVSSv3Vector(t *testing.T) {
	affected := `"affected": [{"package": {"ecosystem": "Go", "name": "example.com/x"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}]}]}]`
	dir := writeAdvisories(t, map[string]string{
		"v3.json": `{"id": "T-CVSS", "database_specific": {"severity": "HIGH"}, "severity": [` +
			`{"type": "CVSS_V4", "score": "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"},` +
			`{"type": "CVSS_V3", "score": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}], ` + affected + `}`,
		"word.json": `{"id": "T-WORD", "database_specific": {"severity": "MODERATE"}, ` + affected + `}`,
	})
	set, err := LoadAdvisories([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Advisory{}
	for _, a := range set.Advisories {
		got[a.ID] = a
	}
	if got["T-CVSS"].CVSS != "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H" || got["T-CVSS"].Severity != "high" {
		t.Errorf("T-CVSS = %+v", got["T-CVSS"])
	}
	if got["T-WORD"].CVSS != "" || got["T-WORD"].Severity != "moderate" {
		t.Errorf("T-WORD = %+v", got["T-WORD"])
	}
}
```

Create `internal/report/cvss_test.go`:

```go
package report

import (
	"math"
	"testing"
)

func TestCVSS3BaseScore(t *testing.T) {
	for vector, want := range map[string]float64{
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H":           9.8,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H":           10.0,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N":           6.1,
		"CVSS:3.1/AV:L/AC:L/PR:L/UI:N/S:U/C:H/I:N/A:N":           5.5,
		"CVSS:3.0/AV:N/AC:H/PR:N/UI:N/S:U/C:H/I:N/A:N":           5.9,
		"CVSS:3.1/AV:P/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N":           1.6,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:N":           0.0,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H/E:F/RL:O": 9.8,
	} {
		got, ok := CVSS3BaseScore(vector)
		if !ok || got != want {
			t.Errorf("CVSS3BaseScore(%q) = %v, %v; want %v", vector, got, ok, want)
		}
	}
	for _, bad := range []string{"", "high", "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N",
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H", "CVSS:3.1/AV:X/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
		"CVSS:3.1/AV:N/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"} {
		if _, ok := CVSS3BaseScore(bad); ok {
			t.Errorf("CVSS3BaseScore(%q) accepted a vector that is not a complete v3 base vector", bad)
		}
	}
}

func FuzzCVSS3BaseScore(f *testing.F) {
	f.Add("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H")
	f.Add("CVSS:3.0/AV:A/AC:H/PR:L/UI:R/S:C/C:L/I:N/A:L")
	f.Add("CVSS:3.1/AV:N/AC:L")
	f.Fuzz(func(t *testing.T, v string) {
		s, ok := CVSS3BaseScore(v)
		if !ok {
			return
		}
		if s < 0 || s > 10 || math.Abs(s*10-math.Round(s*10)) > 1e-9 {
			t.Fatalf("CVSS3BaseScore(%q) = %v: not a one-decimal score in [0, 10]", v, s)
		}
	})
}
```

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'CVSS' ./internal/report ./internal/capability/supplychain`
Expected: `undefined: CVSS3BaseScore`. In supplychain: `got["T-CVSS"].CVSS undefined (type Advisory has no field or method CVSS)`.

- [ ] **Step 3: Implement.**

In `osv.go`:
- Add `CVSS string // the CVSS v3 vector, when the record has one` to `Advisory`.
- In `advisory()`, after line 354:

```go
	for _, s := range rec.Severity {
		if s.Type == "CVSS_V3" {
			adv.CVSS = strings.TrimSpace(s.Score)
			break
		}
	}
```

In `supplychain/report.go`:
- Add `CVSS string `json:"cvss_v3,omitempty"`` after `Severity` in `Finding`.
- Replace all `Summary: adv.Summary, Severity: adv.Severity,` with `Summary: adv.Summary, Severity: adv.Severity, CVSS: adv.CVSS,` (lines 228 and 338).

Create `internal/report/cvss.go`:

```go
package report

import (
	"math"
	"strings"
)

// CVSS3BaseScore computes the base score of a CVSS v3.0 or v3.1 vector
// ("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H") with the v3.1
// specification's formulas and Roundup (sections 7.1, 7.4 and Appendix A).
// Temporal and environmental metrics are ignored. false when the vector is not
// a complete, well-formed v3 base vector; v4 vectors are not scored here.
func CVSS3BaseScore(vector string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(vector), "/")
	if len(parts) < 9 || (parts[0] != "CVSS:3.0" && parts[0] != "CVSS:3.1") {
		return 0, false
	}
	m := make(map[string]string, len(parts)-1)
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(p, ":")
		if _, dup := m[k]; !ok || k == "" || v == "" || dup {
			return 0, false
		}
		m[k] = v
	}
	scope := m["S"]
	if scope != "U" && scope != "C" {
		return 0, false
	}
	prW := map[string]float64{"N": 0.85, "L": 0.62, "H": 0.27}
	if scope == "C" {
		prW = map[string]float64{"N": 0.85, "L": 0.68, "H": 0.5}
	}
	cia := map[string]float64{"H": 0.56, "L": 0.22, "N": 0}
	w := []struct {
		key string
		tab map[string]float64
	}{
		{"AV", map[string]float64{"N": 0.85, "A": 0.62, "L": 0.55, "P": 0.2}},
		{"AC", map[string]float64{"L": 0.77, "H": 0.44}},
		{"PR", prW},
		{"UI", map[string]float64{"N": 0.85, "R": 0.62}},
		{"C", cia}, {"I", cia}, {"A", cia},
	}
	v := make([]float64, len(w))
	for i, x := range w {
		val, ok := x.tab[m[x.key]]
		if !ok {
			return 0, false
		}
		v[i] = val
	}
	iss := 1 - (1-v[4])*(1-v[5])*(1-v[6])
	impact := 6.42 * iss
	if scope == "C" {
		impact = 7.52*(iss-0.029) - 3.25*math.Pow(iss-0.02, 15)
	}
	if impact <= 0 {
		return 0, true
	}
	exploit := 8.22 * v[0] * v[1] * v[2] * v[3]
	if scope == "U" {
		return roundup(math.Min(impact+exploit, 10)), true
	}
	return roundup(math.Min(1.08*(impact+exploit), 10)), true
}

// roundup is CVSS v3.1 Appendix A: the smallest one-decimal number not below
// x, computed on integers so 4.000000001 does not become 4.1.
func roundup(x float64) float64 {
	i := int64(math.Round(x * 100000))
	if i%10000 == 0 {
		return float64(i) / 100000
	}
	return float64(i/10000+1) / 10
}
```

- [ ] **Step 4: Run and see them pass; fuzz briefly.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/report ./internal/capability/supplychain`
Expected: PASS.
Run: `nice -n 10 go test -run '^$' -fuzz FuzzCVSS3BaseScore -fuzztime 30s ./internal/report`
Expected: no failure.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/cvss.go internal/report/cvss_test.go internal/capability/supplychain/osv.go \
  internal/capability/supplychain/report.go internal/capability/supplychain/osv_test.go
git commit -m "Keep an advisory's CVSS v3 vector and compute its base score"
```

---

### Task 9: `vulns --format sarif`

**Files:**
- Create: `internal/report/vulns.go`, `internal/report/vulns_test.go`
- Modify: `internal/cli/supplychain.go:246-384`
- Test: `internal/cli/supplychain_test.go` (add a subtest)

**Interfaces:**
- Consumes: `CVSS3BaseScore`, `SecurityBand`, `EncodeSARIF`, `sarifSourceOptions`.
- Produces: `func report.FromVulns(rep supplychain.Report) []Finding`.

- [ ] **Step 1: Write the failing tests.** Create `internal/report/vulns_test.go`:

```go
package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
)

func TestFromVulnsSeverityFromCVSSThenTheWord(t *testing.T) {
	pkg := supplychain.Component{Ecosystem: "go", Name: "example.com/x", Version: "v1.0.0", Manifest: "go.mod", Line: 6}
	rep := supplychain.Report{Findings: []supplychain.Finding{
		{Advisory: "T-CVSS", Summary: "s", CVSS: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", Severity: "high",
			Package: pkg, Status: supplychain.MatchAffected, Reachability: supplychain.Reachability{State: supplychain.ReachReferenced}},
		{Advisory: "T-WORD", Summary: "s", Severity: "moderate",
			Package: pkg, Status: supplychain.MatchAffected, Reachability: supplychain.Reachability{State: supplychain.ReachImported}},
		{Advisory: "T-NONE", Summary: "s",
			Package: pkg, Status: supplychain.MatchUnknown, Reachability: supplychain.Reachability{State: supplychain.ReachNotImported}},
	}}
	run := BuildSARIF("v", FromVulns(rep)).Runs[0]
	sev := map[string]string{}
	for _, r := range run.Tool.Driver.Rules {
		if r.Properties != nil {
			sev[r.ID] = r.Properties.SecuritySeverity
		}
	}
	if sev["graphlume.vulns.T-CVSS"] != "9.8" || sev["graphlume.vulns.T-WORD"] != "5.5" || sev["graphlume.vulns.T-NONE"] != "" {
		t.Errorf("security-severity = %v", sev)
	}
	level := map[string]string{}
	for _, r := range run.Results {
		level[r.RuleID] = r.Level
		if r.Properties["status"] == "" || r.Properties["reachability"] == "" {
			t.Errorf("%s lacks status/reachability properties: %v", r.RuleID, r.Properties)
		}
	}
	if level["graphlume.vulns.T-CVSS"] != "error" || level["graphlume.vulns.T-WORD"] != "warning" || level["graphlume.vulns.T-NONE"] != "note" {
		t.Errorf("levels = %v: referenced → error, imported → warning, not imported → note", level)
	}
}
```

In `internal/cli/supplychain_test.go`, add to `TestSupplyChainCommands`, before the lockfile subtest: `t.Run("vulns --format sarif", func(t *testing.T) { vulnsSARIF(t, root) })`. Then add:

```go
func vulnsSARIF(t *testing.T, root string) {
	dir := advisoryDir(t, map[string]string{
		"cvss.json": `{"id": "T-CVSS", "summary": "cobra advisory", "severity": [{"type": "CVSS_V3", ` +
			`"score": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}], "affected": [{"package": {"ecosystem": "Go", ` +
			`"name": "github.com/spf13/cobra"}, "ranges": [{"type": "SEMVER", "events": [` + everyVersion + `, {"fixed": "1.9.0"}]}], ` +
			cobraSymbols + `}]}`,
		"imported.json": osvDoc("T-IMPORTED", "Go", "gopkg.in/yaml.v3", everyVersion, yamlSymbols),
	})
	p := filepath.Join(t.TempDir(), "vulns.sarif")
	if out, err := run(t, root, "vulns", "--advisories", dir, "--format", "sarif", "--out", p); err != nil {
		t.Fatalf("vulns --format sarif: %v\n%s", err, out)
	}
	run0 := readSARIF(t, p).Runs[0]
	got := map[string]report.SARIFResult{}
	for _, r := range run0.Results {
		got[r.RuleID] = r
	}
	cvss := got["graphlume.vulns.T-CVSS"]
	if cvss.Level != "error" || cvss.Locations[0].PhysicalLocation.ArtifactLocation.URI != "go.mod" ||
		cvss.Locations[0].PhysicalLocation.Region == nil {
		t.Errorf("T-CVSS = %+v", cvss)
	}
	if got["graphlume.vulns.T-IMPORTED"].Level != "warning" {
		t.Errorf("T-IMPORTED = %+v", got["graphlume.vulns.T-IMPORTED"])
	}
	for _, rule := range run0.Tool.Driver.Rules {
		if rule.ID == "graphlume.vulns.T-CVSS" && (rule.Properties == nil || rule.Properties.SecuritySeverity != "9.8") {
			t.Errorf("T-CVSS rule = %+v, want security-severity 9.8 from its CVSS vector", rule)
		}
	}
	if _, err := run(t, root, "vulns", "--advisories", dir, "--format", "sarif", "--out", p, "--fail-on", "referenced"); err == nil {
		t.Error("--fail-on must still fail the gate with --format sarif")
	}
}
```

(Add the imports `path/filepath` and `internal/report` to the test file if they are missing.)

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'FromVulns|TestSupplyChainCommands' ./internal/report ./internal/cli`
Expected: `undefined: FromVulns`. In cli: `unknown flag: --format`.

- [ ] **Step 3: Implement.** Create `internal/report/vulns.go`:

```go
package report

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
)

// FromVulns converts `graphlume vulns` findings, one rule per advisory, since
// security-severity is a property of the rule. The level follows what the
// index shows about use: a referenced symbol is an error, an import a warning,
// a package nothing imports a note. A version that could not be compared is
// reported exactly as an affected one, as the gate treats it.
func FromVulns(rep supplychain.Report) []Finding {
	out := make([]Finding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		sev := "medium"
		switch f.Reachability.State {
		case supplychain.ReachReferenced:
			sev = "high"
		case supplychain.ReachNotImported:
			sev = "low"
		}
		ss := SecurityBand(f.Severity)
		if score, ok := CVSS3BaseScore(f.CVSS); ok {
			ss = strconv.FormatFloat(score, 'f', 1, 64)
		}
		version := f.Package.Version
		if version == "" {
			version = f.Package.Declared
		}
		msg := fmt.Sprintf("%s: %s %s %s is %s: %s. Reachability %s: %s", f.Advisory, f.Package.Ecosystem,
			f.Package.Name, version, f.Status, f.Reason, f.Reachability.State, f.Reachability.Detail)
		if len(f.FixedIn) > 0 {
			msg += ". Fixed in " + strings.Join(f.FixedIn, ", ")
		}
		desc := f.Summary
		if desc == "" {
			desc = "Advisory " + f.Advisory
		}
		out = append(out, Finding{
			RuleID:          "graphlume.vulns." + f.Advisory,
			RuleDescription: desc,
			Severity:        sev,
			Message:         msg,
			Path:            f.Package.Manifest,
			Line:            f.Package.Line,
			Symbol:          string(f.Package.Ecosystem) + "/" + f.Package.Name,
			Rule:            RuleMeta{SecuritySeverity: ss},
			Properties:      map[string]string{"status": string(f.Status), "reachability": string(f.Reachability.State)},
		})
	}
	return out
}
```

In `newVulnsCmd`:
1. Add `format, outPath string` and the flags `--format` (default `text`, "output format: text, json or sarif") and `--out` ("write the json or sarif report to this file instead of stdout").
2. At the top of `RunE`, normalise `--format` and validate it in {text, json, sarif}. Refuse `g.JSON` together with `sarif`. Refuse `--out` with text.
3. In the no-advisories branch with `sarif`, write `report.BuildSARIF(Version, nil, sarifSourceOptions(root)...)` with a `warning` notification "No advisories were given, so nothing was checked; pass --advisories with OSV records.", encoded with `report.EncodeSARIF`, and return nil.
4. After `Analyze`, if the format is `sarif`:
   - `log := report.BuildSARIF(Version, report.FromVulns(rep), sarifSourceOptions(g.Config().RepoRoot)...)`.
   - Notifications: one `note` per `rep.Caveats` entry. A `warning` `"%d advisory file(s) could not be read; see --format json"` when `len(rep.Advisories.Unreadable) > 0`.
   - Write with `writeOutput`.
   - Then `return vulnsGate(rep, gate)`. The gate is unchanged.
5. The `json` branch keeps `emitJSON` (via buffer + `writeOutput` when `--out` is set).

- [ ] **Step 4: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'FromVulns|TestSupplyChainCommands' ./internal/report ./internal/cli`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/report/vulns.go internal/report/vulns_test.go internal/cli/supplychain.go internal/cli/supplychain_test.go
git commit -m "Add --format sarif to vulns, with security-severity from CVSS v3"
```

---

### Task 10: Offline validation against the vendored OASIS SARIF 2.1.0 schema

**Files:**
- Create: `internal/report/testdata/sarif-schema-2.1.0.json`, `internal/report/testdata/sarif-schema-2.1.0.json.NOTICE`, `internal/report/sarifschematest/validate.go`, `internal/report/schema_test.go`, `internal/cli/sarif_schema_test.go`
- Modify: `go.mod`, `go.sum`, `internal/cli/thirdparty.go:80-107`, `internal/cli/thirdparty_test.go` (append), `THIRD_PARTY.md` (regenerated), `NOTICE`

**Interfaces:**
- Produces: `func sarifschematest.Validate(tb testing.TB, data []byte)`.
  - It validates `data` against the vendored schema with format assertions.
  - It also checks GraphLume's guarantees: every result has `partialFingerprints["graphlumeFinding/v1"]` and a location whose `uriBaseId` is `%SRCROOT%`, every rule has a `helpUri`, and the run declares `%SRCROOT%` in `originalUriBaseIds`.

- [ ] **Step 1: Write the failing tests.** Create `internal/cli/sarif_schema_test.go`:

```go
package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report/sarifschematest"
)

// TestSARIFValidatesAgainstVendoredSchema runs every command that writes
// SARIF and validates its output against the OASIS SARIF 2.1.0 schema in
// internal/report/testdata, with no network.
func TestSARIFValidatesAgainstVendoredSchema(t *testing.T) {
	validate := func(t *testing.T, path string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sarifschematest.Validate(t, raw)
	}
	out := func(t *testing.T) string { return filepath.Join(t.TempDir(), "out.sarif") }

	t.Run("policy and ci", func(t *testing.T) {
		r := archPolicyRepo(t)
		r.setConfig(t, archBlock+"policy:\n  architecture: {severity: warning}\n  max_blast_radius: {symbols: 0}\n")
		p, c := out(t), out(t)
		exitCode(t, r.root, "policy", "check", "--base", "HEAD~1", "--format", "sarif", "--out", p)
		exitCode(t, r.root, "ci", "check", "--base", "HEAD~1", "--format", "sarif", "--out", c)
		validate(t, p)
		validate(t, c)
	})
	t.Run("report", func(t *testing.T) {
		root, dir := isolate(t), t.TempDir()
		m := writeJSONFixture(t, dir, "missed.json", `{"blindspots":[`+
			`{"kind":"orphan_table","severity":"high","target":"t","path":"s.sql","line":2,"description":"d"},`+
			`{"kind":"unresolved_call","severity":"low","target":"u","path":"../escape.go","description":"d"},`+
			`{"kind":"unparsed_file","severity":"medium","target":"v","description":"d"}]}`)
		p := out(t)
		if o, err := run(t, root, "report", "sarif", "--blindspots", m, "--out", p); err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		validate(t, p)
	})
	t.Run("verify", func(t *testing.T) {
		root := seedVerifyRepo(t)
		c, p := contractFile(t, root, "Change how Repo.CreateOrder validates its identifier"), out(t)
		_, _ = run(t, root, "verify", "--contract", c, "--changed", "store.go", "--format", "sarif", "--out", p)
		validate(t, p)
	})
	t.Run("taint", func(t *testing.T) {
		root, p := taintFixture(t), out(t)
		if o, err := run(t, root, "taint", "--format", "sarif", "--out", p); err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		validate(t, p)
	})
	t.Run("vulns", func(t *testing.T) {
		root := supplyFixture(t)
		dir := advisoryDir(t, map[string]string{
			"r.json": osvDoc("T-REFERENCED", "Go", "github.com/spf13/cobra", everyVersion, cobraSymbols),
			"u.json": osvDoc("T-UNDECLARED", "Go", "github.com/gin-gonic/gin", everyVersion, ""),
		})
		p := out(t)
		if o, err := run(t, root, "vulns", "--advisories", dir, "--format", "sarif", "--out", p); err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		validate(t, p)
	})
}
```

Create `internal/report/schema_test.go`:

```go
package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report/sarifschematest"
)

func TestBuildSARIFValidatesAgainstVendoredSchema(t *testing.T) {
	cases := map[string][]Finding{
		"empty":     nil,
		"truncated": capFixture(MaxResultsPerRun + 10),
		"mixed": {
			{RuleID: "graphlume/arch/r", Severity: "high", Message: "m", Path: "a b/c#d.go", Line: 3, Symbol: "x", Confidence: "medium"},
			{RuleID: "graphlume/data/pci", Severity: "high", Message: "m", Path: `C:\abs.go`, Rule: RuleMeta{SecuritySeverity: "8.0"}},
			{RuleID: "graphlume.policy.max-blast-radius", Severity: "medium", Message: "m"},
			{RuleID: "graphlume.taint.cmd-injection", Severity: "critical", Message: "m", Path: "w.go", Line: 1, Lead: true,
				Rule: RuleMeta{Tags: []string{"security", "external/cwe/cwe-78"}, SecuritySeverity: "5.5"}},
		},
	}
	for name, fs := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := EncodeSARIF(BuildSARIF("1.1.0", fs))
			if err != nil {
				t.Fatal(err)
			}
			sarifschematest.Validate(t, data)
		})
	}
}

func TestVendoredSchemaRejectsAnInvalidLog(t *testing.T) {
	bad := []byte(`{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"GraphLume"}},"results":[` +
		`{"ruleId":"r","level":"fatal","message":{"text":"m"}}]}]}`)
	if err := sarifschematest.Check(bad); err == nil {
		t.Fatal("a result with level \"fatal\" passed: the validator is not validating")
	}
}
```

Append to `internal/cli/thirdparty_test.go`:

```go
// TestThirdPartyNamesTheVendoredSARIFSchema: the schema is third-party
// material in the source tree; the inventory and NOTICE must say whose, and
// the committed file must be the one the inventory names.
func TestThirdPartyNamesTheVendoredSARIFSchema(t *testing.T) {
	const sha = "c3b4bb2d6093897483348925aaa73af03b3e3f4bd4ca38cef26dcb4212a2682e"
	raw, err := os.ReadFile(filepath.Join("..", "report", "testdata", "sarif-schema-2.1.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != sha {
		t.Fatalf("vendored schema SHA-256 changed")
	}
	committed, _ := os.ReadFile(filepath.Join("..", "..", "THIRD_PARTY.md"))
	notice, _ := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	for name, doc := range map[string]string{"generated inventory": renderThirdParty(nil), "THIRD_PARTY.md": string(committed)} {
		for _, want := range []string{"sarif-schema-2.1.0.json", sha, "OASIS"} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s does not name %q", name, want)
			}
		}
	}
	if !strings.Contains(string(notice), "sarif-schema-2.1.0.json") || !strings.Contains(string(notice), "OASIS") {
		t.Error("NOTICE does not name the vendored SARIF schema")
	}
}
```

(Add `crypto/sha256` and `encoding/hex` to that file's imports.)

- [ ] **Step 2: Run and see them fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'Schema|VendoredSARIFSchema' ./internal/report ./internal/cli`
Expected: `package github.com/satyendrakumarsingh/graphlume/internal/report/sarifschematest is not in std`, then the THIRD_PARTY test fails with `no such file`.

- [ ] **Step 3: Vendor the schema and the dependency.**

```bash
cp "$(go env GOMODCACHE)/github.com/securego/gosec/v2@v2.29.0/report/sarif/testdata/sarif-schema-2.1.0.json" internal/report/testdata/
shasum -a 256 internal/report/testdata/sarif-schema-2.1.0.json   # must print c3b4bb2d…2682e
GOPROXY=off go get github.com/santhosh-tekuri/jsonschema/v5@v5.3.1
GOPROXY=off go mod tidy
```

Write `internal/report/testdata/sarif-schema-2.1.0.json.NOTICE`:
1. A header of 3 lines:
   - "Static Analysis Results Interchange Format (SARIF) Version 2.1.0 JSON schema, errata01."
   - "Source: https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"
   - "Copyright (c) OASIS Open. All Rights Reserved. Distributed under the OASIS IPR Policy, https://www.oasis-open.org/policies-guidelines/ipr/."
2. Below the header, copy the "Notices" section of `https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/sarif-v2.1.0-errata01-os-complete.html` verbatim. This is a one-time read during implementation and is never fetched by a test.

- [ ] **Step 4: Implement the validator.** Create `internal/report/sarifschematest/validate.go`:

```go
// Package sarifschematest validates SARIF logs in tests: against the OASIS
// SARIF 2.1.0 schema vendored in internal/report/testdata, and against the
// guarantees GraphLume adds on top of it. It never touches the network: the
// schema is read from the repository and every other URL load fails.
package sarifschematest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

const (
	schemaFile   = "sarif-schema-2.1.0.json"
	schemaSHA256 = "c3b4bb2d6093897483348925aaa73af03b3e3f4bd4ca38cef26dcb4212a2682e"
	schemaID     = "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"
)

var (
	once    sync.Once
	schema  *jsonschema.Schema
	loadErr error
)

func load() (*jsonschema.Schema, error) {
	once.Do(func() {
		_, self, _, ok := runtime.Caller(0)
		if !ok {
			loadErr = errors.New("cannot locate the vendored SARIF schema")
			return
		}
		raw, err := fs.ReadFile(os.DirFS(filepath.Join(filepath.Dir(self), "..", "testdata")), schemaFile)
		if err != nil {
			loadErr = err
			return
		}
		if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != schemaSHA256 {
			loadErr = fmt.Errorf("%s is not the vendored OASIS schema (want SHA-256 %s)", schemaFile, schemaSHA256)
			return
		}
		c := jsonschema.NewCompiler()
		c.Draft = jsonschema.Draft4
		c.AssertFormat = true
		c.LoadURL = func(u string) (io.ReadCloser, error) {
			return nil, fmt.Errorf("refusing to load %s: SARIF validation is offline", u)
		}
		if err := c.AddResource(schemaID, bytes.NewReader(raw)); err != nil {
			loadErr = err
			return
		}
		schema, loadErr = c.Compile(schemaID)
	})
	return schema, loadErr
}

// Check returns the first way data fails the schema or GraphLume's guarantees.
func Check(data []byte) error {
	s, err := load()
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	if err := s.Validate(doc); err != nil {
		return err
	}
	return guarantees(data)
}

// Validate fails tb when data is not a SARIF log GraphLume may emit.
func Validate(tb testing.TB, data []byte) {
	tb.Helper()
	if err := Check(data); err != nil {
		tb.Fatalf("SARIF does not validate: %v\n%s", err, data)
	}
}

func guarantees(data []byte) error {
	var log struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Rules []struct {
						ID      string `json:"id"`
						HelpURI string `json:"helpUri"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Bases   map[string]json.RawMessage `json:"originalUriBaseIds"`
			Results []struct {
				RuleID       string            `json:"ruleId"`
				Fingerprints map[string]string `json:"partialFingerprints"`
				Locations    []struct {
					Physical struct {
						Artifact struct {
							URIBaseID string `json:"uriBaseId"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &log); err != nil {
		return err
	}
	for _, run := range log.Runs {
		if _, ok := run.Bases["%SRCROOT%"]; !ok {
			return errors.New("run does not declare %SRCROOT% in originalUriBaseIds")
		}
		for _, r := range run.Tool.Driver.Rules {
			if r.HelpURI == "" && !isTestRule(r.ID) {
				return fmt.Errorf("rule %s has no helpUri", r.ID)
			}
		}
		for i, r := range run.Results {
			if r.Fingerprints["graphlumeFinding/v1"] == "" {
				return fmt.Errorf("result %d (%s) has no graphlumeFinding/v1 fingerprint", i, r.RuleID)
			}
			if len(r.Locations) == 0 || r.Locations[0].Physical.Artifact.URIBaseID != "%SRCROOT%" {
				return fmt.Errorf("result %d (%s) is not located relative to %%SRCROOT%%", i, r.RuleID)
			}
		}
	}
	return nil
}

// isTestRule exempts the synthetic rule ids unit tests use ("r", "graphlume/b")
// from the helpUri guarantee: only a family GraphLume ships has a help page.
func isTestRule(id string) bool {
	for _, p := range []string{"graphlume/arch/", "graphlume/data/", "graphlume/blindspot/",
		"graphlume.policy.", "graphlume.verify.", "graphlume.taint.", "graphlume.vulns."} {
		if len(id) >= len(p) && id[:len(p)] == p {
			return false
		}
	}
	return true
}
```

In `internal/cli/thirdparty.go`, call `b.WriteString(vendoredDataSection())` after `modelWeightsSection()` in `renderThirdParty`, and add:

```go
// vendoredDataSection names third-party files kept in the source tree that
// are not Go modules and are never compiled into the binary. Bullets, not
// table rows: --check compares module rows only.
func vendoredDataSection() string {
	return "\n## Vendored test data\n\n" +
		"Kept in the source tree for tests only; never compiled into the binary.\n\n" +
		"- `internal/report/testdata/sarif-schema-2.1.0.json`: the OASIS Static Analysis Results Interchange " +
		"Format (SARIF) Version 2.1.0 JSON schema, errata01 " +
		"(https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json). " +
		"Copyright OASIS Open, under the OASIS IPR Policy (https://www.oasis-open.org/policies-guidelines/ipr/); " +
		"the notice is kept beside the file (`sarif-schema-2.1.0.json.NOTICE`). Unmodified, 112768 bytes, " +
		"SHA-256 `c3b4bb2d6093897483348925aaa73af03b3e3f4bd4ca38cef26dcb4212a2682e`.\n"
}
```

Append a paragraph to `NOTICE` after the model paragraph:

```
The SARIF 2.1.0 JSON schema (internal/report/testdata/sarif-schema-2.1.0.json)
is redistributed unmodified, for tests only, and is not part of the binary.
Copyright (c) OASIS Open. All Rights Reserved. It is an OASIS work product
distributed under the OASIS IPR Policy; its notice is kept beside the file.
```

Regenerate the inventory with `GOPROXY=off go run ./cmd/graphlume licenses`. It must print `wrote THIRD_PARTY.md`. The diff adds the `santhosh-tekuri/jsonschema/v5` row (Apache-2.0) and the new section.

- [ ] **Step 5: Run and see them pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'Schema|ThirdParty' ./internal/report ./internal/cli && GOPROXY=off go run ./cmd/graphlume licenses --check`
Expected: PASS, then `THIRD_PARTY.md is current (N modules)`.

- [ ] **Step 6: Commit.**

```bash
git add internal/report/testdata internal/report/sarifschematest internal/report/schema_test.go \
  internal/cli/sarif_schema_test.go internal/cli/thirdparty.go internal/cli/thirdparty_test.go \
  go.mod go.sum THIRD_PARTY.md NOTICE
git commit -m "Validate every SARIF producer against the vendored OASIS 2.1.0 schema, offline"
```

---

### Task 11: User-facing docs and help text

**Files:**
- Modify: `internal/cli/ci.go:50-56`, `internal/cli/policy.go:86-89`, `internal/cli/report.go:95-97`, `internal/cli/verify.go:35-60`, `internal/cli/supplychain.go:257-311`
- Modify: `docs/CLI.md` (sections `vulns`, `taint`, `policy check`, `ci check`, `verify`, `report sarif`), then `sh scripts/sync-cli-reference.sh`
- Modify: `docs/operations/ci-cd-gates.md` §2, `docs/USER_GUIDE.md:935`, `docs/reference/sarif-rules.md` (append), then `sh scripts/gen-llms-full.sh`

- [ ] **Step 1: Write the failing test.** Append to `internal/cli/sarif_test.go`:

```go
// TestSARIFHelpNamesTheGuarantees: every command that writes SARIF says, in
// its own help, what the output promises, and policy check lists every rule
// id it can emit (it listed four of seven).
func TestSARIFHelpNamesTheGuarantees(t *testing.T) {
	root := NewRoot()
	for _, path := range [][]string{{"ci", "check"}, {"policy", "check"}, {"report", "sarif"}, {"verify"}, {"vulns"}, {"taint"}} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"%SRCROOT%", "graphlumeFinding/v1", "docs/reference/sarif-rules.md"} {
			if !strings.Contains(cmd.Long, want) {
				t.Errorf("%v --help does not mention %q", path, want)
			}
		}
	}
	cmd, _, _ := root.Find([]string{"policy", "check"})
	for _, info := range policy.Catalogue() {
		if !strings.Contains(cmd.Long, info.ID) {
			t.Errorf("policy check --help does not list %s", info.ID)
		}
	}
}
```

(Add the `internal/policy` import.)

- [ ] **Step 2: Run and see it fail.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run TestSARIFHelpNamesTheGuarantees ./internal/cli`
Expected: FAIL. `ci check --help does not mention "%SRCROOT%"`, and so on. `policy check --help does not list graphlume.policy.max-out-degree`.

- [ ] **Step 3: Implement.**
- Add a shared constant in `internal/cli/sarif.go`:

```go
// sarifHelp is the paragraph every SARIF-writing command ends its help with.
const sarifHelp = `SARIF output is SARIF 2.1.0 for GitHub code scanning. Every location is
relative to %SRCROOT% (the repository root); a path outside the root is never
emitted and is counted in a run-level notification instead. Every result has a
graphlumeFinding/v1 partial fingerprint, so an alert survives line shifts and
file moves. Results are capped at GitHub's 25,000 per run and 10 MB gzipped,
most severe first, with a notification saying what was dropped. Rule ids, help
and security-severity: docs/reference/sarif-rules.md.`
```

- Append `"\n\n" + sarifHelp` to the `Long` of `ci check`, `policy check`, `verify`, `vulns` and `taint`.
- Give `report sarif` a `Long`: the `Short` sentence, then `--path-prefix` "must stay inside the repository root; an absolute or ../ prefix is refused", then `sarifHelp`.
- In `policy check`'s `Long`, replace "(graphlume.policy.max-blast-radius, .no-new-cycles, .architecture, .contracts)" with the full list of seven `policy.Catalogue()` ids.
- In `ci check`'s `Long`, add: "With an architecture: rule in the policy: block, each architecture violation is reported once, at the policy's severity."
- In `verify`'s `Long`, add the `--format text|json|sarif` and `--out` lines, plus "A lead is never above warning in SARIF; the exit codes are unchanged."

`docs/CLI.md` changes:
- **`policy check`:** full id list. A sentence on `%SRCROOT%`, fingerprints and limits, linking `reference/sarif-rules.md`.
- **`ci check`:** the one-finding-per-violation sentence.
- **`report sarif`:** flag table row `--path-prefix P` → "relative prefix inside the repository root; an absolute or `../` prefix is refused". Replace "File URIs are percent-encoded." with the `%SRCROOT%`, outside-root, fingerprint and limits sentences.
- **`verify`:** rows `--format text\|json\|sarif` and `--out FILE`.
- **`vulns`:** rows `--format`/`--out`, and "`--json` findings carry `cvss_v3` when the advisory has a CVSS v3 vector".
- **`taint`:** complete the Task 7 section with the SARIF paragraph.

Then run `sh scripts/sync-cli-reference.sh`.

`docs/operations/ci-cd-gates.md` §2: add a paragraph listing the six producers (`policy check`, `ci check`, `report sarif`, `verify`, `taint`, `vulns`) and the guarantees (schema-valid offline, `%SRCROOT%`, fingerprints, limits, security-severity for data/taint/vulns), linking `../reference/sarif-rules.md`.

`docs/USER_GUIDE.md:935`: after the `ci check` sentence, add "`verify`, `taint` and `vulns` also write SARIF with `--format sarif`."

`docs/reference/sarif-rules.md`: append the sections `## Locations`, `## Fingerprints` and `## Limits`. They state exactly the behaviour of Tasks 2, 4 and 5, including the hash inputs, the ordinal, and the three constants with their GitHub source.

Then run `sh scripts/gen-llms-full.sh`.

- [ ] **Step 4: Run and see it pass.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run 'SARIFHelp|EveryCommandIsDocumented|TheCLIReferenceCopyMatches|HelpAnchors' ./internal/cli ./internal/report`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/cli/ci.go internal/cli/policy.go internal/cli/report.go internal/cli/verify.go internal/cli/supplychain.go \
  internal/cli/taint.go internal/cli/sarif.go internal/cli/sarif_test.go docs/CLI.md docs/reference/cli.md \
  docs/operations/ci-cd-gates.md docs/USER_GUIDE.md docs/reference/sarif-rules.md llms-full.txt
git commit -m "Document the SARIF guarantees in help text and the CLI reference"
```

---

### Task 12: CHANGELOG

**Files:** Modify `CHANGELOG.md`. Add a section under `## [Unreleased]`, after `### Semantic search (opt-in)`.

- [ ] **Step 1: Write the entry.**

```markdown
### SARIF for code scanning
- `verify`, `vulns` and the new `taint` command write SARIF 2.1.0 with `--format sarif` (and `--out`), beside `policy check`, `ci check` and `report sarif`. Exit codes are unchanged; a verify or taint lead is never reported above `warning`.
- Every result carries a `graphlumeFinding/v1` partial fingerprint (rule plus the finding's symbol, or the text of its line), so an alert survives line shifts and file moves; two identical violations in one file stay two alerts.
- Locations are relative to `%SRCROOT%`. Backslashes are converted; an absolute path or one that leaves the root (`../`) is never emitted and is counted in a run-level notification. `report sarif --path-prefix` refuses an absolute or `../` prefix.
- Rules carry `fullDescription`, `helpUri` (docs/reference/sarif-rules.md), `defaultConfiguration.level` and tags; sensitive-data, taint and dependency-advisory rules carry `security-severity` (from the advisory's CVSS v3 vector when it has one). `vulns --json` findings gain `cvss_v3`.
- Output is capped at GitHub's 25,000 results per run and 10 MB gzipped, most severe first, with a notification stating what was dropped.
- Fixed: `ci check` reported each architecture violation twice when the policy has an `architecture:` rule, once at the architecture block's severity and once at the policy's. It is now reported once, at the policy's severity.
- Rule ids are unchanged. The v1.0.0 families `graphlume/arch/…`, `graphlume/data/…` and `graphlume/blindspot/…` stay as they are, so existing alerts and dismissals carry over; new families use `graphlume.<family>.<rule>`.
- SARIF output is validated in CI against the OASIS SARIF 2.1.0 schema, vendored under `internal/report/testdata`, with no network.
```

- [ ] **Step 2: Check it renders and names only shipped behaviour.**
Run: `grep -n "SARIF for code scanning" CHANGELOG.md && GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -run 'Changelog|Docs' ./internal/cli`
Expected: one match, and PASS.

- [ ] **Step 3: Commit.**

```bash
git add CHANGELOG.md
git commit -m "Record the SARIF changes in the changelog"
```

---

## 6. Task 13: Verification

**Touched packages:**

```bash
PKGS="./internal/report/... ./internal/cli ./internal/taint ./internal/mcp ./internal/capability/supplychain"
```

- [ ] **Step 1: Race tests.**
Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 $PKGS`
Expected: `ok` for every package.

- [ ] **Step 2: Windows.**
Run:

```bash
GOOS=windows go vet $PKGS
for p in ./internal/report ./internal/report/sarifschematest ./internal/cli ./internal/taint ./internal/mcp ./internal/capability/supplychain; do
  GOOS=windows GOPROXY=off GOFLAGS=-mod=mod go test -c -o /dev/null $p || exit 1
done
```

Expected: no output, exit 0.

- [ ] **Step 3: Format, vet, lint.**
Run: `test -z "$(gofmt -l internal)" && go vet $PKGS && golangci-lint run $PKGS`
Expected: no output, exit 0. `.golangci.yml` exists, so the lint is required. There must be no new `//nolint` and no exclusion edits.

- [ ] **Step 4: Fuzz.**
Run:
- `nice -n 10 go test -run '^$' -fuzz FuzzCVSS3BaseScore -fuzztime 60s ./internal/report`
- `nice -n 10 go test -run '^$' -fuzz FuzzReportLoad -fuzztime 30s ./internal/cli`

Expected: no failures. CVSS is the only new parser. FuzzReportLoad is re-run because `report sarif` changed.

- [ ] **Step 5: Licences.**
Run: `GOPROXY=off go run ./cmd/graphlume licenses --check`
Expected: `THIRD_PARTY.md is current`.

- [ ] **Step 6: End-to-end with the built binary, re-running the original failing cases.**
Set `B=/private/tmp/claude-502/-Users-satyendra-Documents-AI-TOOLS-graphlume/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad`, `W=$B/verify/ws4-e2e` and `G=$W/graphlume`.
- Build: `CGO_ENABLED=0 go build -o $G ./cmd/graphlume`.
- Copy `$B/verify/sec/sarifrepo`, `$B/verify/sec/bigrepo`, `$B/verify/sec/vulnrepo` and `$B/verify/plan-ws4/taintrepo` into `$W`.
- Re-index each with `$G index`.
- Build the offline schema checker:
  1. Copy `internal/report/testdata/sarif-schema-2.1.0.json` to `$W/schemacheck/`.
  2. Write `main.go`. It reads `os.Args[1:]`, compiles the schema with `jsonschema.NewCompiler()`, `Draft4` and `AssertFormat = true`, validates each file, and exits 1 on the first error.
  3. Use a `go.mod` requiring `github.com/santhosh-tekuri/jsonschema/v5 v5.3.1`.
  4. Run it with `GOPROXY=off GOFLAGS=-mod=mod go run $W/schemacheck <files>`.

Run each case and check:

| # | Original failing case | Command | Must hold |
|---|---|---|---|
| 1 | ci duplicate (D1) | in `sarifrepo`, set `policy.architecture.severity: warning`; `$G ci check --base HEAD~2 --format sarif --out $W/ci.sarif --fail-on-violations` | no `graphlume/arch/*` result. Each `internal/api/api.go` arch line appears once as `graphlume.policy.architecture` at `warning`. |
| 2 | Windows/absolute/escape/prefix paths (D3) | `report sarif --blindspots` on a JSON holding the paths `C:\win\y.go`, `/abs/x.go`, `../escape.go` and `win\ok.go`; then the same with `--path-prefix ../../up` | first run: one result, `win/ok.go`, with `uriBaseId: %SRCROOT%`, and a notification "3 findings have a path outside the repository root". Second run: exit 1 with `--path-prefix: path prefix "../../up" is absolute or leaves the repository root`. |
| 3 | no fingerprints (D2) | in `sarifrepo` run case 1, prepend two comment lines to `internal/api/api.go`, commit, `$G index`, rerun | every result has `graphlumeFinding/v1`. The fingerprint sets before and after are equal (compare with `python3 -c` over both files). |
| 4 | bare rules (D4) | any output from 1-8 | `tools/sarifcheck.py` shows `rule_keys` ⊇ {`defaultConfiguration`,`fullDescription`,`helpUri`,`id`,`shortDescription`} and `has_helpUri: true`. |
| 5 | no cap (D5) | `bigrepo`: `$G policy check --format sarif --out $W/big.sarif` | ≤ 25,000 results, gzip size < 10,000,000 bytes (`gzip -c $W/big.sarif \| wc -c`), byte-identical across two runs (`cmp`). Truncation above 25k is covered by `TestBuildSARIFCapsResultsMostSevereFirst`. |
| 6 | verify had no SARIF (D6a) | in `taintrepo`: `$G compile "Change how helper runs commands" --json > c.json`; `$G verify --contract c.json --changed web/h.go --format sarif --out $W/v.sarif; echo $?`; then `--changed-from` an empty file | exit codes equal to the text run's. The empty change set gives exit 2 and an `error` notification. |
| 7 | taint had no SARIF (D6b) | `taintrepo`: `$G taint --format sarif --out $W/t.sarif` | one `graphlume.taint.cmd-injection` result at `web/h.go:17`, level `warning`. The rule has `security-severity: "5.5"` and tags `security`, `external/cwe/cwe-78`. |
| 8 | vulns had no SARIF (D6c) | `vulnrepo` with `$B/verify/sec/adv/db` plus one copy of `GO-1.json` given `"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}]`: `$G vulns --advisories <dir> --format sarif --out $W/vu.sarif` | that advisory's rule has `security-severity: "9.8"`, and `--fail-on referenced` still exits 1. |
| 9 | schema (D7) | `go run $W/schemacheck $W/*.sarif` and `python3 -I $B/verify/sec/tools/sarifcheck.py` on each file | schema check exit 0. Every sarifcheck report has `"errors": []`, `originalUriBaseIds` set and `has_fingerprints: true`. |

- [ ] **Step 7: Perf.** These are the touched hot paths: `BuildSARIF`, `EncodeSARIF`, and the line source on CI outputs.
Run: `nice -n 10 go test -run '^$' -bench BuildAndEncodeSARIF25k -benchmem -count=5 ./internal/report`
Budget: median ≤ 1.5 s/op and ≤ 300 MB/op for 25,000 findings.
Run: `/usr/bin/time -l $G policy check --format sarif --out /dev/null` on `bigrepo`, against the same command from the 90d7c8f binary (`$B/bin/graphlume`).
Budget: wall time ≤ 1.2× the baseline. The fingerprinter reads each file once, as `TestLineSourceReadsEachFileOnce` proves.

- [ ] **Step 8: Record.** Paste the outputs of steps 1-7 into the PR description. Do not commit fixture files.

---

## 7. Self-review

**Spec coverage.**

| Requirement | Task |
|---|---|
| E3 `--format sarif` on verify and policy | 6, existing policy |
| driver name, version and rules with id, shortDescription, helpUri and security tags/severity | 3, 7, 9 |
| `originalUriBaseIds` with `%SRCROOT%` and root-relative URIs | 2 |
| deterministic `partialFingerprints` `graphlumeFinding/v1` | 4 |
| deterministic capping with a notification | 5 |
| vendored schema, zero network | 10 |
| D1 duplicate and rule-id scheme | 1, decision 1, Task 3 docs |
| D2 tests: line-shift stability, two identical in one file, rule change | 4 (plus no-symbol shift, CRLF, same name in two files, FQN path) |
| D3 four bad paths | 2 (each is a table row and an e2e row) |
| D4 fullDescription, helpUri, defaultConfiguration, tags, security-severity with justified values | 3, 7, 9, decisions 3 and 4 |
| D5 constants with a source comment, more than 25k test, gzip limit | 5 |
| D6 verify (Lane E dependency declared), taint, vulns with CVSS | 6, 7, 8, 9 |
| D7 licence, module-cache source, THIRD_PARTY, dependency decision, `TestSARIFValidatesAgainstVendoredSchema` over all six producers | 10, decisions 5 and 6 |
| Docs, help, CHANGELOG | 11, 12 |
| Verification bar | 13 |

GitLab is not ingested, and decision 9 says so.

**Step scan.**
- No "TBD", "handle edge cases", "similar to Task N" or test step without code.
- Every task's first test fails on 90d7c8f:
  - Task 1: duplicate results.
  - Tasks 2-5: compile failures on missing API, or bad URIs and uncapped results once compiled.
  - Tasks 6, 7, 9: unknown flag or command.
  - Task 8: missing field.
  - Task 10: missing validator package.
  - Task 11: help assertions.
- Two steps need an implementation-time read: Task 5 step 3 (GitHub limits page) and Task 10 step 3 (OASIS Notices text). Both are named reads with a defined outcome, not test-time fetches.

**Type consistency.**
- `report`: `SARIFOption`, `WithPathPrefix`, `WithSourceRoot`, `WithLineSource(LineSource)`, `LineSource func(rel string) ([]byte, error)`, `ValidatePathPrefix`, `AddNotification(*SARIFRun, level, text string)`, `RuleFor(Finding) SARIFRule`, `SecurityBand`, `EncodeSARIF`, `CVSS3BaseScore`, `FromVerify(verify.Report)`, `FromTaint(taint.Report)`, `FromVulns(supplychain.Report)`.
- `Finding` fields: `Symbol`, `Lead`, `Rule RuleMeta`, `Properties`.
- `SARIFResult.PartialFingerprints`, `SARIFArtifact.URIBaseID`/`Description`, `SARIFRun.OriginalURIBaseIDs`, `SARIFRule.FullDescription`/`HelpURI`/`DefaultConfiguration`/`Properties`.
- `cli`: `sarifSourceOptions`, `policySARIFLog(res, extra, opts...)`, `policySARIF(res, root)`, `writePolicyResult(cmd, res, root, format, outPath)`, `emitNoPolicy(cmd, root, format, outPath)`, `policyRuleFinding`, `verifyOutput`, `writeVerify`, `verifySARIF`, `newTaintCmd`, `taintFixture`, `readSARIF`, `vendoredDataSection`.
- `taint.Load(ctx, Index, runID, rules)`. `sarifschematest.Validate`/`Check`.
- Existing helpers used under their real names: `archPolicyRepo`, `archBlock`, `blastRepo`, `exitCode`, `setConfig`, `seedVerifyRepo`, `contractFile`, `exitCodeOf`, `supplyFixture`, `advisoryDir`, `osvDoc`, `everyVersion`, `cobraSymbols`, `yamlSymbols`, `writeAdvisories`, `writeFiles`, `writeJSONFixture`, `isolate`, `run`, `repoFileReader`, `writeOutput`, `emitJSON`, `openQuery`.
- `MaxRuleTags` is defined once. It lives in `rules.go` from Task 3 and moves to `limits.go` in Task 5.

**Review Focus.** All five items have a pinning test in their owning task: Task 4 for two of them, Task 6, and Task 2 for two.
