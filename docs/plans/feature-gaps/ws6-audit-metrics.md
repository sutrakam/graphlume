# WS6 Audit privacy and metrics snapshot (E9)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The audit log, `stats` and `--purge-args` must never write or print text that a client chose: no argument names a tool does not declare, and no tool names GraphLume does not declare. `stats` must count sessions and failure streaks in a way that agrees with itself. Then add `graphlume metrics snapshot`, which writes one deterministic line of aggregate, code-free JSON per run for CI trend ledgers, with an optional export as OpenTelemetry gauges.

**Architecture:** One vocabulary answers "is this name GraphLume's own?" for every audit path. It is built once per process by declaring every tool on a throwaway server (in-memory store, full and frontdoor profiles, stub estate and report runner). Each name's argument list comes from the same `jsonschema.ForType` derivation the SDK uses for the schema it advertises. `AuditLog.Record`, `SummarizeAudit` and `PurgeAuditArguments` all read the vocabulary:
- a name in it is written as it is;
- any other name becomes `(unknown)` plus a count and an 8-hex salted hash.

The metrics snapshot is a CLI command (`internal/cli/metrics.go`). It is built only from existing capabilities on the committed run: `registry.Counts`, a new `registry.EdgeConfidenceTiers`, `CompilerCoverage`, `deadcode.Find`, `policycheck.Evaluate` restricted to whole-index rules, `architecture.Check`, `knowledge.Analyze` and `hotspots.Rank`. It writes only counts and words from closed vocabularies. It needs no new table or migration.

**Tech Stack:** Go (CGO_ENABLED=0), modelcontextprotocol/go-sdk v1.8.0, google/jsonschema-go v0.4.3 (promoted from indirect to direct), go-git v5 (test fixtures), OpenTelemetry metric API v1.47.0, cobra.

---

## Scope

| ID | defect/gap | task |
|---|---|---|
| WS6-D1 | Client-chosen argument KEYS are persisted verbatim (`"arg_shape":[{"name":"AKIAFAKESECRET123"...`). `auditArgName` keeps any identifier of 64 bytes or fewer (internal/mcp/audit.go:283-294, :118). | 1, 4, 6 |
| WS6-D2 | Unknown TOOL NAMES are persisted (`"tool":"AKIAFAKESECRET123_tool"`), only clipped to 128 bytes (audit.go:354, :388). `stats` masks only names that are not lower snake case, so `ghp_…_tool` is printed in every table and export. | 2, 3, 4, 6 |
| WS6-D2b | `--purge-args` leaves undeclared tool and argument names in existing logs | 4 |
| WS6-D3 | stdio events carry no `session`; `stats` prints "Sessions: 0" beside "Failure streaks … in one session: 2" | 5, 6 (with Lane A) |
| E9 | No `metrics` command | 7, 8, 9, 10 |
| E9-privacy | `TestMetricsSnapshotContainsZeroSourceOrArgs`: no identifier, path, author, rule name or secret in a snapshot | 7 (extended in 8, 9, 10, 11) |
| E9-determinism | Same index and same build give byte-identical output; only `--timestamp` adds a clock field | 7, 10 |
| E9-ledger | `--out FILE --append` JSONL ledger, documented with a CI example | 10, 12 |
| E9-otel | Optional OTel gauge export through internal/observe; respects `graphlume_nootlp` | 11, 14 |
| E9-complexity | Complexity breaches appear only when WS-E6 lands. The key is gated by presence, with no placeholder field. | 7 (key test), 12 (docs) |
| docs | Help text, docs/CLI.md, docs/guides/protocols.md, docs/security.md, docs/reference/cli.md | 12 |
| changelog | CHANGELOG.md `[Unreleased]` | 13 |

Already verified and **not** changed by this plan:
- secret argument values are absent;
- file paths are absent;
- stats counts are correct;
- `--export csv|json` is clean for the tested secret;
- `--purge-args` removes legacy `arguments`.

The tests below keep asserting all of these.

## Decisions needed from owner

1. **E9 sign-off.** The catalog (section 7) requires owner sign-off before E9 code is written. Tasks 7–11 wait for it. *Default: approve E9 as scoped here.*
2. **Which tool names count as "declared".** Option A is every tool GraphLume declares on any profile, including the conditional tools (`estate`, the report tools) and `graphlume`. Option B is only the tools this server registered. *Default: A.* Under A, a refused call to a real tool keeps its real name, which is the point of the log ("a token probing outside its scope"). `TestAuditRecordsTheTokenNameAndNothingAClientClaims` already relies on this: it expects `hotspots` on a minimal scope.
3. **What an undeclared argument name becomes.** *Default: a count (`unknown_args`) and one salted 8-hex hash of the sorted names (`unknown_arg_hash`), with no type or size per name.*
4. **`stats` display of undeclared names.** *Default: show them under one `(unknown)` row and stop keeping "well-formed wrong names", and print a note naming `--purge-args`.* This replaces the `(not a tool name)` label and closes the display path for lowercase secrets in logs written before this release.
5. **Calls with no session id.** *Default: count them in every total. Count them in no session, look for no failure streaks among them, and report them as `unsessioned_calls` with a footnote.* After Lane A, new stdio events carry `stdio-<pid>-<start>`. This rule only affects older logs, and any front end Lane A leaves without an id.
6. **Commit SHA in a snapshot.** *Default: yes.* `git_revision` is the commit the index was built from (`index_runs.git_revision`, validated as 40 or 64 hex). It names a revision and holds no code.
7. **Repo identity.** *Default: absent unless `--repo-id` is given.* With the flag, `repo_id` is `hmac-sha256:` plus 16 hex of HMAC-SHA256(key = `$GRAPHLUME_METRICS_SALT`, ≥16 bytes; message = project name). The key is a CI secret shared by every machine whose ledgers are compared. The per-user audit salt is not used, because it differs per machine.
8. **What counts as a hotspot.** *Default: an indexed code file changed in at least 3 of the last 500 commits (`--hotspot-min-commits`, default 3).* The raw factors (`commit_window`, `commits_read`, `files_changed`) are printed beside the count, so there is no composite score.
9. **Policy rules a snapshot cannot judge.** `max_blast_radius` and `no_new_cycles` judge a change. `contracts` reads other repositories' indexes. *Default: list them under `policy.not_evaluated`; never count them as passing.*
10. **OTel wiring.** There is no telemetry config in the CLI today (`observe.Init` has no caller). *Default: opt-in flags on this one command: `--otel stdout|otlp` and `--otel-endpoint`.* There is no global telemetry setting.

## Rebase risk

| File | Lane | Risk |
|---|---|---|
| internal/mcp/audit.go (`Record`, `AuditEvent`, `auditEvent`, `recordUnknownTool`) | A: audit identity scheme, multi-process rotation (`.graphlume/audit.lock`) | **High.** Both change `Record` and `AuditEvent`. Rebase onto A: keep A's session and lock, keep this plan's name reduction. |
| internal/mcp/server.go (`Deps`, `Server`, `newServer`, `addTool`) | A: `SessionMode`, `stdioSession` in `newServer` | Medium. The additions here are one unexported field each and one `if` in `addTool`. |
| internal/mcp/auditsummary.go | A (rotation-aware reading, if any) | Medium |
| internal/cli/stats.go | A | Medium |
| internal/cli/root.go, internal/cli/groups.go | C, D, E (new commands) | Low: list lines only |
| docs/CLI.md, docs/reference/cli.md, CHANGELOG.md | all | Low: textual |
| go.mod | D (new deps) | Low |
| internal/policy/check (read only), cfg.Policy semantics | B: policy precedence | Low. The snapshot reads `g.Config().Policy` as merged by B. |
| internal/capability/hotspots (read only) | B: per-(repo, head_sha) cache | Low |
| Tool set (vocabulary) | C, D (`dep_lookup`), E, G (new tools or args) | None. The vocabulary is derived, so new `addTool` registrations are covered automatically. |
| `metrics snapshot` keys | WS-E6 (complexity) | WS-E6 adds `complexity` and updates `TestMetricsSnapshotKeys`. |

**Hard dependency:** Task 6's session assertions need Lane A's stdio identity (`stdio-<pid>-<start>`) merged first. Rebase onto Lane A before Task 6.

## File Structure

| File | Create/Modify | Responsibility |
|---|---|---|
| internal/mcp/auditvocab.go | Create | `auditVocabulary`, `declaredVocabulary` (sync.Once), `buildDeclaredVocabulary`, `inputArgNames[In]`, `declarationOnly` stubs, `auditNameHash` |
| internal/mcp/auditvocab_test.go | Create | vocabulary vs advertised schemas; benchmarks |
| internal/mcp/audit.go | Modify | `AuditEvent` gains `tool_hash`, `unknown_args`, `unknown_arg_hash`. `argShape` keeps only declared names. `Record` reduces tool and argument names. |
| internal/mcp/server.go | Modify | `Deps.declareArgs`, `Server.declared`, `addTool` records declared argument names |
| internal/mcp/auditsummary.go | Modify | vocabulary-based tool names, `UndeclaredNameEvents`, `UnsessionedCalls`, session-only streaks, purge scrubs names and misspelled keys |
| internal/mcp/audit_test.go, auditsummary_test.go, scope_test.go | Modify | new regression tests, plus existing tests updated to the stricter behaviour |
| internal/cli/stats.go | Modify | purge passes the user salt, new footnotes, help text |
| internal/cli/audit_privacy_test.go, stats_test.go | Modify | CLI regressions |
| internal/cli/main_test.go | Modify | `runAsCLIEnv`: re-run the test binary as the CLI for stdio E2E |
| internal/cli/audit_stdio_e2e_test.go | Create | Go port of the review's `mcpdrive.py` against real stdio |
| internal/registry/edgetiers.go, edgetiers_test.go | Modify | `EdgeConfidenceTiers` (all edge kinds) |
| internal/cli/metrics.go | Create | `metrics` and `metrics snapshot`; snapshot types and sections; ledger writer; repo id; OTel hand-off |
| internal/cli/metrics_test.go | Create | fixture, privacy, keys, determinism, sections, ledger, OTel |
| internal/cli/root.go, groups.go | Modify | register `metrics` and place it in the health group |
| internal/observe/snapshot.go, snapshot_test.go | Create | `SnapshotGauges`, `RecordSnapshot` |
| internal/observe/redact.go | Modify | `AttrPolicyRule`, `AttrSeverity` and their constructors |
| go.mod | Modify | `github.com/google/jsonschema-go` becomes a direct requirement |
| docs/CLI.md, docs/reference/cli.md, docs/guides/protocols.md, docs/security.md, CHANGELOG.md | Modify | docs |

Throughout, `SCRATCH=/private/tmp/claude-502/-Users-satyendra-Documents-AI-TOOLS-graphlume/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad`. Run Go commands from the repository root with `nice -n 10` and `-p 2`.

---

## Task 1: Record keeps only declared argument names (WS6-D1)

**Files:**
- Create: internal/mcp/auditvocab.go
- Create: internal/mcp/auditvocab_test.go
- Modify: internal/mcp/audit.go:47-110 (`AuditEvent`, `AuditArg`), :112-118 (`maxAuditArgs`, `maxAuditArgName`), :125-140 (`AuditLog`, `NewAuditLog`), :253-294 (`argShape`, `auditArgName`), :318-345 (`Record`)
- Modify: internal/mcp/server.go:42-124 (`Deps`), :127-233 (`Server`), :295-308 (`newServer` struct literal), :505-525 (`addTool`)
- Modify: internal/mcp/auditsummary.go:759-775 (purge's `argShape` call)
- Modify: go.mod (jsonschema-go direct)
- Test: internal/mcp/audit_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/mcp/audit_test.go, and add `sdk "github.com/modelcontextprotocol/go-sdk/mcp"` to its imports. The test decodes lines into maps so it compiles against 90d7c8f.

```go
// auditLines decodes each line of an audit log into its fields, so a test can
// look for a key whatever this build's AuditEvent defines.
func auditLines(t *testing.T, text string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("audit line is not JSON: %v\n%s", err, line)
		}
		out = append(out, m)
	}
	return out
}

// TestAuditRecordsOnlyDeclaredArgumentNames is the regression for a client's
// argument NAME reaching the log: {"AKIAFAKESECRET123": "..."} was written as
// "arg_shape":[{"name":"AKIAFAKESECRET123",...}], because any short identifier
// passed. Only the names a tool's input schema declares are written; the rest
// are a count and a salted hash.
func TestAuditRecordsOnlyDeclaredArgumentNames(t *testing.T) {
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	for _, key := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary"} {
		_, _ = fs.sess.CallTool(ctx, &sdk.CallToolParams{
			Name: "search", Arguments: map[string]any{key: "keyname-carrying-secret"},
		})
	}
	callTool(t, fs.sess, "callers", map[string]any{"name": "updateStatus", "limit": 3})

	text := buf.String()
	for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary", "keyname-carrying-secret", "updateStatus"} {
		if strings.Contains(text, c) {
			t.Errorf("the audit log contains %q:\n%s", c, text)
		}
	}
	events := auditLines(t, text)
	if len(events) != 3 {
		t.Fatalf("recorded %d events, want 3:\n%s", len(events), text)
	}
	for i, ev := range events[:2] {
		hash, _ := ev["unknown_arg_hash"].(string)
		if ev["unknown_args"] != float64(1) || len(hash) != 8 || ev["arg_shape"] != nil {
			t.Errorf("event %d: an undeclared argument name was not reduced to a count and a hash: %v", i, ev)
		}
	}
	if events[0]["unknown_arg_hash"] == events[1]["unknown_arg_hash"] {
		t.Error("two different undeclared names hashed alike")
	}
	shape, _ := json.Marshal(events[2]["arg_shape"])
	if string(shape) != `[{"bytes":1,"name":"limit","type":"number"},{"bytes":14,"name":"name","type":"string"}]` ||
		events[2]["unknown_args"] != nil {
		t.Errorf("declared names were not kept as they are: %s %v", shape, events[2])
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp -run TestAuditRecordsOnlyDeclaredArgumentNames`

Expected: FAIL with `the audit log contains "AKIAFAKESECRET123"` and `the audit log contains "ghp_lowercasecanary"`, then `event 0: an undeclared argument name was not reduced to a count and a hash`.

- [ ] **Step 3: Implement.** First create internal/mcp/auditvocab.go:

```go
package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"sort"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// ---------------------------------------------------------------- vocabulary
//
// WHAT THE AUDIT LOG MAY WRITE.
//
// A tool name and an argument name arrive from the client, and a client can
// put a credential in either as easily as in a value. The log therefore writes
// a name only when it is GraphLume's own: a tool GraphLume declares, or an
// argument that tool's input schema declares. Anything else is reduced to a
// count and a salted hash where it is written (Record), read (SummarizeAudit)
// and rewritten (PurgeAuditArguments).
//
// The vocabulary is derived, never listed by hand. A throwaway server
// declares every tool on the two profiles whose registrations differ (full
// registers `graph`, frontdoor registers `graphlume`, and each sees every other
// tool declared), with stand-ins for the estate and the report runner, so a
// tool is in the vocabulary however this process is configured. A tool added
// with addTool is covered without touching this file.

// auditVocabulary maps each declared tool to the top-level argument names its
// input schema declares.
type auditVocabulary map[string]map[string]struct{}

var (
	vocabularyOnce sync.Once
	vocabulary     auditVocabulary
)

// declaredVocabulary is the vocabulary, built once per process. If it cannot
// be built it is empty, and every name is then recorded as undeclared: the
// failure costs readability, never privacy.
func declaredVocabulary() auditVocabulary {
	vocabularyOnce.Do(func() {
		v, err := buildDeclaredVocabulary(context.Background())
		if err != nil {
			v = auditVocabulary{}
		}
		vocabulary = v
	})
	return vocabulary
}

// buildDeclaredVocabulary declares every tool on a server over an empty
// in-memory store and reads back what was declared. Nothing is served.
func buildDeclaredVocabulary(ctx context.Context) (auditVocabulary, error) {
	db, err := store.OpenMemory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	v := auditVocabulary{}
	for _, p := range []config.MCPProfile{config.MCPFull, config.MCPFrontdoor} {
		cfg := config.Defaults()
		cfg.MCPProfile = p
		cfg.RepoRoot = os.TempDir()
		s, err := newServer(Deps{
			Registry:    registry.New(db),
			Graph:       graph.New(db),
			Config:      cfg,
			Estate:      declarationOnly{},
			Reports:     declarationOnly{},
			declareArgs: true,
		}, nil)
		if err != nil {
			return nil, err
		}
		for tool, names := range s.declared {
			set := make(map[string]struct{}, len(names))
			for _, n := range names {
				set[n] = struct{}{}
			}
			v[tool] = set
		}
	}
	if len(v) == 0 {
		return nil, errors.New("mcp: no tool was declared")
	}
	return v, nil
}

// inputArgNames is the top-level property names of In's input schema, sorted,
// derived as the SDK derives the schema it advertises (jsonschema.ForType).
// TestAuditVocabularyMatchesAdvertisedSchemas holds the two together.
func inputArgNames[In any]() []string {
	rt := reflect.TypeFor[In]()
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return nil
	}
	schema, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
	if err != nil || schema == nil {
		return nil
	}
	names := make([]string, 0, len(schema.Properties))
	for n := range schema.Properties {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// auditNameHash is 8 hex digits of the salted SHA-256 of names a client chose,
// so the same undeclared names compare equal within one user's logs without
// being written. kind ("tool", "args") keeps the uses apart. Callers pass the
// names sorted.
func auditNameHash(salt []byte, kind string, names ...string) string {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(kind))
	for _, n := range names {
		h.Write([]byte{0})
		h.Write([]byte(n))
	}
	return hex.EncodeToString(h.Sum(nil)[:4])
}

// declarationOnly stands in for the estate and the report runner while the
// vocabulary is built: the tools that need them are declared, and nothing is
// ever called.
type declarationOnly struct{}

var errDeclarationOnly = errors.New("mcp: a declaration-only server answers nothing")

func (declarationOnly) Run(context.Context, ...string) (ReportOutput, error) {
	return ReportOutput{}, errDeclarationOnly
}
func (declarationOnly) Members() []multirepo.EstateMember          { return nil }
func (declarationOnly) Unreadable(context.Context) map[string]string { return nil }
func (declarationOnly) Links(context.Context) (*multirepo.Report, error) {
	return nil, errDeclarationOnly
}
func (declarationOnly) Callers(context.Context, string, string, int) (*multirepo.SystemCallersReport, multirepo.SymbolPick, error) {
	return nil, multirepo.SymbolPick{}, errDeclarationOnly
}
func (declarationOnly) Impact(context.Context, string, string, multirepo.ImpactOptions) (*multirepo.SystemImpactReport, multirepo.SymbolPick, error) {
	return nil, multirepo.SymbolPick{}, errDeclarationOnly
}
```

In internal/mcp/server.go:

1. Add to `Deps`, after `PackSemantic` (line 123):

```go
	// declareArgs makes the server keep, for every tool it declares (whether
	// or not the profile exposes it), the argument names of its input schema.
	// Set only by buildDeclaredVocabulary.
	declareArgs bool
```

2. Add to `Server`, after `definitionCost` (line 232):

```go
	// declared maps every tool addTool saw to its argument names, when
	// deps.declareArgs is set; nil otherwise. See auditvocab.go.
	declared map[string][]string
```

3. In `newServer`, after the `s := &Server{...}` literal closes (line 308) and before `s.registerTools()`:

```go
	if deps.declareArgs {
		s.declared = make(map[string][]string)
	}
```

4. In `addTool`, make this the first statement:

```go
	if s.declared != nil {
		s.declared[t.Name] = inputArgNames[In]()
	}
```

In internal/mcp/audit.go:

1. Replace the `ArgShape` comment and add the two new fields after it (lines 62-65):

```go
	// ArgShape is the call's arguments without their values: each top-level
	// name the tool's input schema declares, its JSON type and its size.
	ArgShape []AuditArg `json:"arg_shape,omitempty"`
	// UnknownArgs counts the top-level argument names the tool does not
	// declare, and UnknownArgHash is 8 hex digits of the salted SHA-256 of
	// those names, sorted. The names are never written: a client chooses
	// them, and a name can carry as much as a value.
	UnknownArgs    int    `json:"unknown_args,omitempty"`
	UnknownArgHash string `json:"unknown_arg_hash,omitempty"`
```

2. Delete `maxAuditArgName` (lines 117-118) and `auditArgName` (lines 281-294). Add after `maxAuditArgs`:

```go
// auditMoreArgs names the entry that stands for the declared names past
// maxAuditArgs.
const auditMoreArgs = "(more)"
```

3. Add `vocab auditVocabulary` to `AuditLog` beside `salt`. Make `NewAuditLog` return `&AuditLog{w: w, salt: salt, vocab: declaredVocabulary()}`.

4. Replace `argShape` (lines 253-279):

```go
// argShape is args without their values: each top-level name declared holds,
// with its JSON type and size, and separately the names it does not hold,
// sorted, for the caller to count and hash. Only a JSON object has names; any
// other value is recorded as one unnamed entry of its type.
func argShape(args json.RawMessage, declared map[string]struct{}) (shape []AuditArg, unknown []string) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &fields) != nil {
		return []AuditArg{{Name: "", Type: jsonType(trimmed), Bytes: int64(len(trimmed))}}, nil
	}
	names := make([]string, 0, len(fields))
	for n := range fields {
		names = append(names, n)
	}
	sort.Strings(names)
	var known []string
	for _, n := range names {
		if _, ok := declared[n]; ok {
			known = append(known, n)
		} else {
			unknown = append(unknown, n)
		}
	}
	for i, n := range known {
		if i == maxAuditArgs {
			shape = append(shape, AuditArg{Name: auditMoreArgs, Type: "omitted", Bytes: int64(len(known) - maxAuditArgs)})
			break
		}
		v := bytes.TrimSpace(fields[n])
		shape = append(shape, AuditArg{Name: n, Type: jsonType(v), Bytes: int64(len(v))})
	}
	return shape, unknown
}
```

5. Replace the body of `Record` (lines 321-345):

```go
func (a *AuditLog) Record(ev AuditEvent) {
	if a == nil || a.w == nil {
		return
	}
	// The arguments are reduced here, at the one place an event is written, so
	// no caller can persist them by setting a field: the shape is rebuilt from
	// the arguments and the tool's declared names, undeclared names become a
	// count and a hash, and the legacy fields are cleared whatever they hold.
	raw := ev.rawArgs
	ev.rawArgs, ev.LegacyArguments, ev.LegacyArgsCut = nil, nil, false
	ev.ArgShape, ev.UnknownArgs, ev.UnknownArgHash = nil, 0, ""

	a.mu.Lock()
	defer a.mu.Unlock()
	if len(raw) > 0 {
		var unknown []string
		ev.ArgShape, unknown = argShape(raw, a.vocab[ev.Tool])
		ev.ArgBytes = int64(len(raw))
		if len(unknown) > 0 {
			ev.UnknownArgs, ev.UnknownArgHash = len(unknown), auditNameHash(a.salt, "args", unknown...)
		}
	}
	if ev.ArgHash == "" && len(a.salt) > 0 {
		ev.ArgHash = ComputeArgHash(a.salt, ev.Tool, raw)
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = a.w.Write(append(line, '\n'))
}
```

6. In the file header comment (lines 35-41), replace "An event keeps the arguments' shape (each top-level name, its JSON type and its size)" with "An event keeps the arguments' shape (each top-level name the tool declares, its JSON type and its size; an undeclared name only as a count and a salted hash)".

In internal/mcp/auditsummary.go, inside `PurgeAuditArguments` (line 770), replace `shape = argShape(args)` with:

```go
					var tool string
					_ = json.Unmarshal(fields["tool"], &tool)
					shape, _ = argShape(args, declaredVocabulary()[tool])
```

Task 4 then counts and hashes the names this call drops.

Update the existing tests in internal/mcp/audit_test.go to the stricter behaviour:

- `TestAuditNeverPersistsRawArguments` (lines 61-65): an event whose arguments are all undeclared now carries `unknown_args` instead of `arg_shape`. Replace the `for _, want := range []string{"arg_hash", "arg_shape"}` loop with:

```go
		if _, ok := raw["arg_hash"]; !ok {
			t.Errorf("an event lacks arg_hash: %s", line)
		}
		_, shaped := raw["arg_shape"]
		_, counted := raw["unknown_args"]
		if !shaped && !counted {
			t.Errorf("an event records neither its declared arguments nor a count of the others: %s", line)
		}
```

- `TestAuditArgShapeKeepsNoValues` (lines 95-124): replace the body with:

```go
	declared := map[string]struct{}{"task": {}, "limit": {}, "opts": {}, "ids": {}, "z": {}}
	shape, unknown := argShape(json.RawMessage(`{"task":"secret plan","limit":3,"x y=sk_live_1":true,"opts":{"a":1},"ids":[1,2],"z":null}`), declared)
	want := map[string]string{"task": "string", "limit": "number", "opts": "object", "ids": "array", "z": "null"}
	if len(shape) != len(want) || len(unknown) != 1 || unknown[0] != "x y=sk_live_1" {
		t.Fatalf("shape = %+v, unknown = %q", shape, unknown)
	}
	for _, a := range shape {
		if want[a.Name] != a.Type {
			t.Errorf("%q recorded as %q, want %q", a.Name, a.Type, want[a.Name])
		}
	}
	raw, _ := json.Marshal(shape)
	for _, private := range []string{"secret", "sk_live", "x y"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("the shape carries %q: %s", private, raw)
		}
	}
	var many strings.Builder
	all := map[string]struct{}{}
	many.WriteString("{")
	for i := 0; i < 100; i++ {
		if i > 0 {
			many.WriteString(",")
		}
		fmt.Fprintf(&many, `"k%03d":1`, i)
		all[fmt.Sprintf("k%03d", i)] = struct{}{}
	}
	many.WriteString("}")
	if got, _ := argShape(json.RawMessage(many.String()), all); len(got) != maxAuditArgs+1 || got[maxAuditArgs].Name != auditMoreArgs {
		t.Errorf("a call with 100 declared arguments kept %d shape entries, want %d ending in %s", len(got), maxAuditArgs+1, auditMoreArgs)
	}
	if got, unknown := argShape(json.RawMessage(many.String()), nil); len(got) != 0 || len(unknown) != 100 {
		t.Errorf("100 undeclared names: shape %d, unknown %d; want 0 and 100", len(got), len(unknown))
	}
```

Create internal/mcp/auditvocab_test.go. It ties the vocabulary to what clients are actually shown, and benchmarks the two costs:

```go
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestAuditVocabularyMatchesAdvertisedSchemas: every tool a server lists is in
// the vocabulary, with exactly the argument names its advertised input schema
// has. Without it the vocabulary could drift from the SDK's derivation and the
// log would start dropping real argument names, or keeping invented ones.
func TestAuditVocabularyMatchesAdvertisedSchemas(t *testing.T) {
	ctx := context.Background()
	v := declaredVocabulary()
	for _, name := range append([]string{"graph", "graphlume"}, ConditionalTools()...) {
		if _, ok := v[name]; !ok {
			t.Errorf("%s is not in the vocabulary", name)
		}
	}
	for _, p := range []config.MCPProfile{config.MCPFull, config.MCPFrontdoor} {
		fs := newFullServer(t, nil, withProfile(p))
		inv, err := fs.srv.NewInvoker(ctx, "rest")
		if err != nil {
			t.Fatal(err)
		}
		tools, err := inv.Tools(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
				t.Fatalf("%s: %v", tool.Name, err)
			}
			var advertised, declared []string
			for n := range schema.Properties {
				advertised = append(advertised, n)
			}
			for n := range v[tool.Name] {
				declared = append(declared, n)
			}
			sort.Strings(advertised)
			sort.Strings(declared)
			if _, ok := v[tool.Name]; !ok || strings.Join(advertised, ",") != strings.Join(declared, ",") {
				t.Errorf("%s/%s: advertised %v, vocabulary %v", p, tool.Name, advertised, declared)
			}
		}
		_ = inv.Close()
	}
}

// BenchmarkAuditRecordDeclaredCall is the cost Record adds to every call.
// Budget: under 10 µs/op.
func BenchmarkAuditRecordDeclaredCall(b *testing.B) {
	log := NewAuditLog(io.Discard)
	args := json.RawMessage(`{"name":"updateStatus","limit":3}`)
	b.ReportAllocs()
	for b.Loop() {
		log.Record(AuditEvent{Time: "2026-11-27T09:00:00Z", Transport: "mcp", Tool: "callers", Outcome: "ok", rawArgs: args})
	}
}

// BenchmarkBuildDeclaredVocabulary is paid once per process, when the first
// audit log is opened. Budget: under 500 ms/op.
func BenchmarkBuildDeclaredVocabulary(b *testing.B) {
	for b.Loop() {
		if _, err := buildDeclaredVocabulary(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
```

Promote the dependency: `GOPROXY=off GOFLAGS=-mod=mod go mod tidy`. Expected diff: `github.com/google/jsonschema-go v0.4.3` moves from the `// indirect` block to the direct `require` block. go.sum is unchanged.

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp -run 'TestAudit|TestPurgeAudit|TestSummarizeAudit|TestNilAuditLog|TestAuditLog'`

Expected: PASS.

Then run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run '^$' -bench 'BenchmarkAuditRecordDeclaredCall|BenchmarkBuildDeclaredVocabulary' -benchtime 20x ./internal/mcp`

Record both figures in the commit body. Each must be within its stated budget.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/auditvocab.go internal/mcp/auditvocab_test.go internal/mcp/audit.go internal/mcp/server.go internal/mcp/auditsummary.go internal/mcp/audit_test.go go.mod
git commit -m "Record only the argument names a tool declares in the audit log"
```

---

## Task 2: Record replaces undeclared tool names (WS6-D2)

**Files:**
- Modify: internal/mcp/audit.go:47-103 (`AuditEvent.Tool` comment, new `ToolHash`), :120-123 (`auditToolBytes` comment), `Record`
- Modify: internal/mcp/scope_test.go:268-270
- Test: internal/mcp/audit_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/mcp/audit_test.go:

```go
// TestAuditReplacesUndeclaredToolNames is the regression for a tool NAME
// reaching the log: "AKIAFAKESECRET123_tool" was written as sent, cut only at
// 128 bytes. A name GraphLume does not declare is "(unknown)" and a salted
// hash, over the protocol and through an in-process front end alike; a
// declared name is kept.
func TestAuditReplacesUndeclaredToolNames(t *testing.T) {
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	for _, name := range []string{"AKIAFAKESECRET123_tool", "ghp_lowercasecanary_tool", "ghp_lowercasecanary_tool"} {
		_, _ = fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: map[string]any{"q": "x"}})
	}
	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = inv.Call(ctx, "inproc_canary_zq", json.RawMessage(`{"q":"x"}`))
	_ = inv.Close()
	callTool(t, fs.sess, "search", map[string]any{"query": "x"})

	text := buf.String()
	for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary", "inproc_canary_zq"} {
		if strings.Contains(text, c) {
			t.Errorf("the audit log contains the tool name %q:\n%s", c, text)
		}
	}
	events := auditLines(t, text)
	if len(events) != 5 {
		t.Fatalf("recorded %d events, want 5:\n%s", len(events), text)
	}
	hashes := make([]string, 4)
	for i := 0; i < 4; i++ {
		h, _ := events[i]["tool_hash"].(string)
		if events[i]["tool"] != "(unknown)" || len(h) != 8 {
			t.Errorf("event %d: an undeclared tool was recorded as %v", i, events[i])
		}
		hashes[i] = h
	}
	if hashes[1] != hashes[2] || hashes[0] == hashes[1] || hashes[3] == hashes[1] {
		t.Errorf("tool hashes %v: the same name must hash alike and different names apart", hashes)
	}
	if events[4]["tool"] != "search" || events[4]["tool_hash"] != nil {
		t.Errorf("a declared tool lost its name: %v", events[4])
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp -run TestAuditReplacesUndeclaredToolNames`

Expected: FAIL with `the audit log contains the tool name "AKIAFAKESECRET123"` and `event 0: an undeclared tool was recorded as map[... tool:AKIAFAKESECRET123_tool ...]`.

- [ ] **Step 3: Implement.** In internal/mcp/audit.go, replace `Tool string `json:"tool"`` (line 61) with:

```go
	// Tool is the tool called, when GraphLume declares it (auditvocab.go).
	// Any other name is written as auditUnknownTool and ToolHash, 8 hex
	// digits of its salted SHA-256: a client chooses the name, and a name can
	// carry a credential.
	Tool     string `json:"tool"`
	ToolHash string `json:"tool_hash,omitempty"`
```

Replace the comment on `auditToolBytes` (lines 120-122) with: `// auditToolBytes bounds the tool name auditEvent passes on. A declared name is a few words; a longer one is hashed by Record and never written.` Then add:

```go
// auditUnknownTool is what an event records for a tool GraphLume does not
// declare.
const auditUnknownTool = "(unknown)"
```

In `Record`, clear `ev.ToolHash` with the other caller-set fields, and resolve the tool before the arguments. Replace the block from `raw := ev.rawArgs` through the end of `if len(raw) > 0 {...}`:

```go
	raw, sent := ev.rawArgs, ev.Tool
	ev.rawArgs, ev.LegacyArguments, ev.LegacyArgsCut = nil, nil, false
	ev.ArgShape, ev.UnknownArgs, ev.UnknownArgHash, ev.ToolHash = nil, 0, "", ""

	a.mu.Lock()
	defer a.mu.Unlock()
	declared, known := a.vocab[sent]
	if !known {
		ev.Tool, ev.ToolHash = auditUnknownTool, auditNameHash(a.salt, "tool", sent)
	}
	if len(raw) > 0 {
		var unknown []string
		ev.ArgShape, unknown = argShape(raw, declared)
		ev.ArgBytes = int64(len(raw))
		if len(unknown) > 0 {
			ev.UnknownArgs, ev.UnknownArgHash = len(unknown), auditNameHash(a.salt, "args", unknown...)
		}
	}
	if ev.ArgHash == "" && len(a.salt) > 0 {
		ev.ArgHash = ComputeArgHash(a.salt, sent, raw)
	}
```

Update the stale sentence in the file header: "the name is the one field of an event the client writes in full" is no longer true.

In internal/mcp/scope_test.go, the 5000-byte invented name used to be asserted as kept and cut. Replace lines 268-270 with:

```go
	if events[2].Tool != auditUnknownTool || len(events[2].ToolHash) != 8 {
		t.Errorf("an invented tool name was recorded as %q (hash %q), want %s and a hash", events[2].Tool, events[2].ToolHash, auditUnknownTool)
	}
```

Update the comment above the `inv.Call(ctx, strings.Repeat("x", 5000), nil)` call (line 225) from "with an oversized tool name cut" to "with an invented tool name replaced".

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp -run 'TestAudit|TestScoped|TestPurgeAudit|TestSummarizeAudit'`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/audit.go internal/mcp/audit_test.go internal/mcp/scope_test.go
git commit -m "Write an undeclared tool name to the audit log only as (unknown) and a salted hash"
```

---

## Task 3: stats reads undeclared names as (unknown) and says so (WS6-D2, display)

**Files:**
- Modify: internal/mcp/auditsummary.go:55-62 (constants), :84-134 (`AuditSummary`), :194-208 (`auditGroups.add`), :348-361 (`plausibleToolName`, removed), :383-539 (`SummarizeAudit`), :541-548 (`parsedAuditLine`), :565-634 (`decodeAuditLines`), :640-670 (`parseAuditLine`)
- Modify: internal/mcp/auditsummary_test.go:69-73, :233-283
- Modify: internal/cli/stats.go:381-403 (`renderAuditFootnotes`)
- Modify: internal/cli/stats_test.go:416-418
- Test: internal/cli/audit_privacy_test.go, internal/mcp/auditsummary_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/audit_privacy_test.go:

```go
// undeclaredNamesLog is three events as a version before 1.1.0 wrote them: an
// argument name and a tool name a client invented, and one ordinary call.
const undeclaredNamesLog = `{"time":"2026-11-27T09:44:54Z","transport":"mcp","tool":"search","arg_shape":[{"name":"AKIAFAKESECRET123","type":"string","bytes":25}],"arg_bytes":48,"duration_ms":0,"outcome":"tool_error","result_bytes":95,"arg_hash":"7edd023d"}
{"time":"2026-11-27T09:44:55Z","transport":"mcp","tool":"ghp_lowercasecanary_tool","arg_shape":[{"name":"q","type":"string","bytes":3}],"arg_bytes":10,"duration_ms":0,"outcome":"protocol_error","result_bytes":0,"arg_hash":"51e2e6be"}
{"time":"2026-11-27T09:44:56Z","transport":"mcp","tool":"search","arg_shape":[{"name":"query","type":"string","bytes":9}],"arg_bytes":20,"duration_ms":2,"outcome":"ok","result_bytes":700,"arg_hash":"0a0b0c0d"}
`

// TestStatsNeverPrintsUndeclaredNames: a lowercase invented tool name passed
// the old shape check and was printed in every table and export. stats now
// prints only names GraphLume declares, counts the rest under (unknown), and
// says the file still holds them.
func TestStatsNeverPrintsUndeclaredNames(t *testing.T) {
	root := isolate(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(logPath, []byte(undeclaredNamesLog), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"stats", logPath}, {"stats", logPath, "--export", "csv"}, {"stats", logPath, "--export", "json"}} {
		out, err := run(t, root, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary"} {
			if strings.Contains(out, c) {
				t.Errorf("%v printed %q:\n%s", args, c, out)
			}
		}
	}
	out, err := run(t, root, "stats", logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flat(out), "2 event(s) in this log carry a tool or argument name GraphLume does not declare") ||
		!strings.Contains(out, "(unknown)") || !strings.Contains(out, "--purge-args") {
		t.Errorf("stats did not say what it left out:\n%s", out)
	}
}
```

Also append this benchmark to internal/mcp/auditsummary_test.go. It goes in now, so the baseline can be measured before the change:

```go
// BenchmarkSummarizeAudit reads a 20,000-line log. Budget: no more than 10%
// slower than before the vocabulary lookup was added.
func BenchmarkSummarizeAudit(b *testing.B) {
	var log strings.Builder
	for i := 0; i < 20000; i++ {
		line, _ := json.Marshal(AuditEvent{
			Time: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: fmt.Sprintf("s%d", i%7), Transport: "mcp", Tool: []string{"search", "callers", "context"}[i%3],
			ArgShape: []AuditArg{{Name: "query", Type: "string", Bytes: 12}}, Outcome: "ok", DurationMS: int64(i % 300), ResultBytes: 900,
		})
		log.Write(line)
		log.WriteByte('\n')
	}
	data := log.String()
	b.ResetTimer()
	for b.Loop() {
		if _, err := SummarizeAudit(strings.NewReader(data), AuditSummaryOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail; record the baseline**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestStatsNeverPrintsUndeclaredNames`

Expected: FAIL. `[stats <log>] printed "ghp_lowercasecanary"` (and the same for `--export csv` and `--export json`), then `stats did not say what it left out`.

Then record the baseline: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run '^$' -bench BenchmarkSummarizeAudit -count 6 ./internal/mcp | tee $SCRATCH/ws6-summary-before.txt`

- [ ] **Step 3: Implement.** In internal/mcp/auditsummary.go:

1. Replace `auditInvalidTool` and its comment (lines 57-62) with nothing; the label is now `auditUnknownTool` from audit.go. In `auditGroups.add` (line 199), replace `key != auditInvalidTool` with `key != auditUnknownTool`. Delete `plausibleToolName` (lines 348-361).

2. Add to `AuditSummary` after `LegacyArgumentEvents`:

```go
	// UndeclaredNameEvents counts events, anywhere in the file, whose tool
	// name or an argument name GraphLume does not declare: written before
	// 1.1.0, when such names were kept. They are counted under (unknown)
	// here; `graphlume stats --purge-args` replaces them in the file.
	UndeclaredNameEvents int64 `json:"undeclared_name_events,omitempty"`
```

3. Add a field to `parsedAuditLine`: `undeclared bool // the tool or an argument name is not GraphLume's own`.

4. Split `SummarizeAudit` so a test can declare its own tools:

```go
func SummarizeAudit(r io.Reader, opts AuditSummaryOptions) (AuditSummary, error) {
	return summarizeAudit(r, opts, declaredVocabulary())
}

// summarizeAudit is SummarizeAudit against a given vocabulary.
func summarizeAudit(r io.Reader, opts AuditSummaryOptions, vocab auditVocabulary) (AuditSummary, error) {
```

The rest of the old body becomes `summarizeAudit`'s body. Make `decodeAuditLines(r, vocab, func(p parsedAuditLine) {...})`. Right after the `LegacyArgumentEvents` count, add:

```go
		if p.undeclared {
			sum.UndeclaredNameEvents++
		}
```

5. Change `decodeAuditLines(r io.Reader, vocab auditVocabulary, consume func(parsedAuditLine)) error`. In its worker, replace `p.ev, p.when, p.ok = parseAuditLine(line)` with `b.parsed[i] = parseAuditLine(line, vocab)`.

6. Replace `parseAuditLine`:

```go
// parseAuditLine decodes one line and normalises what will be used as a key.
// ok is false for anything that is not an audit event this build understands.
// A tool GraphLume does not declare is counted as auditUnknownTool, so no
// name a client chose is printed.
func parseAuditLine(line []byte, vocab auditVocabulary) parsedAuditLine {
	var p parsedAuditLine
	if err := json.Unmarshal(line, &p.ev); err != nil {
		return p
	}
	when, err := time.Parse(time.RFC3339, p.ev.Time)
	if err != nil || p.ev.Tool == "" {
		return p
	}
	switch p.ev.Outcome {
	case outcomeOK, outcomeToolError, outcomeProtocolError:
	default:
		return p
	}
	if p.ev.Tool != auditUnknownTool {
		declared, ok := vocab[p.ev.Tool]
		if !ok {
			p.ev.Tool, p.undeclared = auditUnknownTool, true
		}
		for _, a := range p.ev.ArgShape {
			if _, ok := declared[a.Name]; !ok && a.Name != "" && a.Name != auditMoreArgs {
				p.undeclared = true
				break
			}
		}
	}
	if !validTransport(p.ev.Transport) {
		p.ev.Transport = auditOtherKey
	}
	p.ev.ResultBytes = max(p.ev.ResultBytes, 0)
	p.ev.StructuredBytes = max(p.ev.StructuredBytes, 0)
	p.ev.DurationMS = max(p.ev.DurationMS, 0)
	p.ev.CitedFiles = max(p.ev.CitedFiles, 0)
	p.ev.CitedFileBytes = max(p.ev.CitedFileBytes, 0)
	p.when, p.ok = when.UTC(), true
	return p
}
```

Keep the comment "Sizes and durations are added up; a negative one is a damaged line…" above the `max` lines.

In internal/cli/stats.go, append to `renderAuditFootnotes`:

```go
	if sum.UndeclaredNameEvents > 0 {
		fmt.Fprintln(out, wrapText(fmt.Sprintf("NOTE: %s event(s) in this log carry a tool or argument name GraphLume "+
			"does not declare, written by a version before 1.1.0 that kept names a client invented. They are "+
			"counted under (unknown) above and never printed. Run 'graphlume stats --purge-args FILE' to replace "+
			"them in the file.", humanCount(sum.UndeclaredNameEvents)), 88))
	}
```

Update the existing tests to the new label. They assert the same strength as before:

- internal/mcp/auditsummary_test.go:69-73. `no_such_tool` is now counted under `(unknown)`:

```go
	// A name GraphLume does not declare is counted, never printed.
	if unknown, ok := groupNamed(sum.Tools, auditUnknownTool); !ok || unknown.Calls != 1 || unknown.ProtocolErrors != 1 {
		t.Errorf("the undeclared tool was not counted under %s: %+v", auditUnknownTool, unknown)
	}
	if _, ok := groupNamed(sum.Tools, "no_such_tool"); ok {
		t.Error("an undeclared tool name reached the summary")
	}
```

- internal/mcp/auditsummary_test.go, `TestSummarizeAuditBoundsEveryDimension`. The bound on tool rows is still exercised: declare the 2,000 `find_` names to the summary. Replace the `SummarizeAudit(...)` call with:

```go
	vocab := auditVocabulary{}
	for i := 0; i < events; i++ {
		vocab["find_"+letters(i)] = nil
	}
	sum, err := summarizeAudit(strings.NewReader(log.String()), AuditSummaryOptions{Slowest: 1000}, vocab)
```

Replace `bad, ok := groupNamed(sum.Tools, auditInvalidTool)` with `bad, ok := groupNamed(sum.Tools, auditUnknownTool)`.

- internal/cli/stats_test.go:416-418. Replace `found = found || r[0] == "(not a tool name)"` with `found = found || r[0] == "(unknown)"`. Update its comment to "A name GraphLume does not declare is grouped, never printed raw."

Add a fuzz target to internal/mcp/auditsummary_test.go (add `"bytes"` to its imports if absent):

```go
// FuzzSummarizeAuditNamesOnlyDeclaredTools: whatever a log holds, no row and
// no slowest call is named by anything but a declared tool or one of the two
// collecting rows.
func FuzzSummarizeAuditNamesOnlyDeclaredTools(f *testing.F) {
	f.Add([]byte(`{"time":"2026-11-27T09:44:55Z","transport":"mcp","tool":"ghp_lowercasecanary_tool","outcome":"protocol_error"}`))
	f.Add([]byte(`{"time":"2026-11-27T09:00:00Z","transport":"mcp","TOOL":"ghp_x","tool":"search","outcome":"ok"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		sum, err := SummarizeAudit(bytes.NewReader(data), AuditSummaryOptions{})
		if err != nil {
			return
		}
		vocab := declaredVocabulary()
		named := func(n string) bool {
			_, ok := vocab[n]
			return ok || n == auditUnknownTool || n == auditOtherKey
		}
		for _, g := range sum.Tools {
			if !named(g.Name) {
				t.Fatalf("a tool row is named %q", g.Name)
			}
		}
		for _, c := range sum.Slowest {
			if !named(c.Tool) {
				t.Fatalf("a slowest call is named %q", c.Tool)
			}
		}
	})
}
```

- [ ] **Step 4: Run it and see it pass; check the budget**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp ./internal/cli -run 'TestSummarizeAudit|TestStats|TestXray|TestAudit'`

Expected: PASS.

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run '^$' -fuzz FuzzSummarizeAuditNamesOnlyDeclaredTools -fuzztime 30s ./internal/mcp`

Expected: PASS, no crashers.

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run '^$' -bench BenchmarkSummarizeAudit -count 6 ./internal/mcp | tee $SCRATCH/ws6-summary-after.txt`

Then compare with `go run golang.org/x/perf/cmd/benchstat@latest $SCRATCH/ws6-summary-before.txt $SCRATCH/ws6-summary-after.txt` if benchstat is in the module cache; otherwise compare the medians by hand. Budget: time/op at most +10%.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/auditsummary.go internal/mcp/auditsummary_test.go internal/cli/stats.go internal/cli/stats_test.go internal/cli/audit_privacy_test.go
git commit -m "Count undeclared tool and argument names under (unknown) in stats and say the log holds them"
```

---

## Task 4: --purge-args scrubs undeclared names and misspelled keys (WS6-D2b)

**Files:**
- Modify: internal/mcp/auditsummary.go:720-789 (`AuditPurgeReport`, `PurgeAuditArguments`)
- Modify: internal/mcp/audit_test.go:193-239 (`TestPurgeAuditArgumentsRewritesOldLogs`: signature)
- Modify: internal/cli/stats.go:41-80 (Long), :117-132 (purge branch), :183-232 (`purgeAuditFile`)
- Test: internal/cli/audit_privacy_test.go, internal/mcp/audit_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/audit_privacy_test.go:

```go
// TestStatsPurgeArgsScrubsUndeclaredNames: --purge-args removed the arguments
// of pre-1.0.1 events and left a client's invented argument and tool names in
// the file. It now replaces those too, with the same (unknown), count and
// salted hash a current server writes, and a second purge changes nothing.
func TestStatsPurgeArgsScrubsUndeclaredNames(t *testing.T) {
	root := isolate(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(logPath, []byte(undeclaredNamesLog), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "stats", "--purge-args", logPath)
	if err != nil {
		t.Fatalf("stats --purge-args: %v\n%s", err, out)
	}
	data := readFileT(t, logPath)
	for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary"} {
		if strings.Contains(data, c) {
			t.Errorf("the purged log still contains %q:\n%s", c, data)
		}
	}
	if !strings.Contains(data, `"tool":"(unknown)"`) || !strings.Contains(data, `"unknown_args":1`) ||
		!strings.Contains(data, `"tool_hash":"`) || !strings.Contains(data, `"unknown_arg_hash":"`) {
		t.Errorf("the purged log does not say what it replaced:\n%s", data)
	}
	if !strings.Contains(flat(out), "replaced undeclared tool or argument names in 2 event(s)") {
		t.Errorf("unexpected purge output:\n%s", out)
	}
	again, err := run(t, root, "stats", "--purge-args", logPath)
	if err != nil || readFileT(t, logPath) != data || !strings.Contains(flat(again), "names in 0 event(s)") {
		t.Errorf("a second purge changed the log (%v):\n%s", err, again)
	}
	summary, err := run(t, root, "stats", logPath)
	if err != nil || strings.Contains(summary, "does not declare") {
		t.Errorf("the note survived the purge (%v):\n%s", err, summary)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestStatsPurgeArgsScrubsUndeclaredNames`

Expected: FAIL with `the purged log still contains "AKIAFAKESECRET123"`, `the purged log still contains "ghp_lowercasecanary"`, and `unexpected purge output`.

- [ ] **Step 3: Implement.** In internal/mcp/auditsummary.go:

1. Add `"reflect"`, `"sort"` and `"strings"` to the imports if they are absent.

2. Add `Scrubbed` to `AuditPurgeReport`:

```go
	// Scrubbed is the events whose tool or argument names GraphLume does not
	// declare were replaced, or that carried a known key in another case.
	Scrubbed int64 `json:"scrubbed"`
```

3. Replace `PurgeAuditArguments` with:

```go
// PurgeAuditArguments copies an audit log from r to w without anything a
// client chose that older versions kept. The arguments of events from before
// 1.0.1 are removed and replaced by their shape. A tool name or argument name
// GraphLume does not declare becomes what a current server writes: (unknown)
// and a hash, or a count and a hash, salted with salt (the user's audit salt,
// so the hashes compare with the user's live logs). A key that matches a known
// field only when case is ignored is dropped: the summary would read it as that
// field, and nothing GraphLume wrote spells it so. Every other field is kept.
// An existing arg_hash is not recomputed.
//
// A line that is not a JSON object is dropped rather than copied, since it may
// be an event cut off mid-write that still carries its arguments.
func PurgeAuditArguments(r io.Reader, w io.Writer, salt []byte) (AuditPurgeReport, error) {
	return purgeAuditLog(r, w, salt, declaredVocabulary())
}

func purgeAuditLog(r io.Reader, w io.Writer, salt []byte, vocab auditVocabulary) (AuditPurgeReport, error) {
	var rep AuditPurgeReport
	br := bufio.NewReaderSize(r, 64<<10)
	bw := bufio.NewWriterSize(w, 64<<10)
	for {
		line, tooLong, err := readAuditLine(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return rep, fmt.Errorf("read audit log: %w", err)
		}
		rep.Lines++
		if len(bytes.TrimSpace(line)) == 0 && !tooLong {
			continue
		}
		var fields map[string]json.RawMessage
		if tooLong || json.Unmarshal(line, &fields) != nil || fields == nil {
			rep.Dropped++
			continue
		}
		scrubbed := dropMisspelledKeys(fields)
		args, had := fields["arguments"]
		_, hadCut := fields["arguments_truncated"]
		if had || hadCut {
			rep.Purged++
			if _, ok := fields["arg_shape"]; !ok && had {
				legacyShape(fields, args, salt, vocab)
			}
			delete(fields, "arguments")
			delete(fields, "arguments_truncated")
		}
		if scrubEventNames(fields, salt, vocab) || scrubbed {
			rep.Scrubbed++
		}
		out, err := json.Marshal(fields)
		if err != nil {
			rep.Dropped++
			continue
		}
		if _, err := bw.Write(append(out, '\n')); err != nil {
			return rep, err
		}
	}
	return rep, bw.Flush()
}

// auditEventKeys are the JSON keys an AuditEvent can have.
var auditEventKeys = func() []string {
	var keys []string
	rt := reflect.TypeFor[AuditEvent]()
	for i := range rt.NumField() {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}()

// dropMisspelledKeys removes every key that equals a known one only when case
// is ignored. encoding/json reads "TOOL" into Tool, so such a key would reach
// the summary as the tool while escaping every check on "tool".
func dropMisspelledKeys(fields map[string]json.RawMessage) bool {
	changed := false
	for k := range fields {
		for _, known := range auditEventKeys {
			if k != known && strings.EqualFold(k, known) {
				delete(fields, k)
				changed = true
				break
			}
		}
	}
	return changed
}

// legacyShape gives an event from before 1.0.1 the shape its arguments would
// be recorded with now.
func legacyShape(fields map[string]json.RawMessage, args json.RawMessage, salt []byte, vocab auditVocabulary) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		// Cut arguments were stored as a string; their shape is unknown, only
		// their size.
		fields["arg_shape"] = rawJSON([]AuditArg{{Type: "truncated", Bytes: int64(len(trimmed))}})
		return
	}
	var tool string
	_ = json.Unmarshal(fields["tool"], &tool)
	shape, unknown := argShape(args, vocab[tool])
	if len(shape) > 0 {
		fields["arg_shape"] = rawJSON(shape)
	}
	if len(unknown) > 0 {
		fields["unknown_args"] = rawJSON(len(unknown))
		fields["unknown_arg_hash"] = rawJSON(auditNameHash(salt, "args", unknown...))
	}
}

// scrubEventNames replaces, in one decoded event, every name GraphLume does
// not declare: the tool by auditUnknownTool and tool_hash, and argument names
// by unknown_args and unknown_arg_hash. It reports whether it changed anything.
func scrubEventNames(fields map[string]json.RawMessage, salt []byte, vocab auditVocabulary) bool {
	changed := false
	rawTool, present := fields["tool"]
	var tool string
	if present && json.Unmarshal(rawTool, &tool) != nil {
		tool = string(rawTool)
	}
	declared, known := vocab[tool]
	if present && tool != auditUnknownTool && !known {
		fields["tool"] = rawJSON(auditUnknownTool)
		fields["tool_hash"] = rawJSON(auditNameHash(salt, "tool", tool))
		changed = true
	}
	rawShape, ok := fields["arg_shape"]
	if !ok {
		return changed
	}
	var shape []AuditArg
	if json.Unmarshal(rawShape, &shape) != nil {
		delete(fields, "arg_shape")
		return true
	}
	kept := make([]AuditArg, 0, len(shape))
	var dropped []string
	for _, a := range shape {
		if _, ok := declared[a.Name]; ok || a.Name == "" || a.Name == auditMoreArgs {
			kept = append(kept, a)
			continue
		}
		dropped = append(dropped, a.Name)
	}
	if len(dropped) == 0 {
		return changed
	}
	sort.Strings(dropped)
	var prior int
	_ = json.Unmarshal(fields["unknown_args"], &prior)
	fields["unknown_args"] = rawJSON(max(prior, 0) + len(dropped))
	fields["unknown_arg_hash"] = rawJSON(auditNameHash(salt, "args", dropped...))
	if len(kept) > 0 {
		fields["arg_shape"] = rawJSON(kept)
	} else {
		delete(fields, "arg_shape")
	}
	return true
}

// rawJSON encodes a value of a type that always encodes.
func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
```

In internal/mcp/audit_test.go:

1. Add `var testSalt = bytes.Repeat([]byte{7}, 32)` at file level.

2. In `TestPurgeAuditArgumentsRewritesOldLogs`, change both calls to `PurgeAuditArguments(strings.NewReader(old), &out, testSalt)` and `PurgeAuditArguments(bytes.NewReader(out.Bytes()), &twice, testSalt)`. The existing assertions stay as they are.

3. Append this test and fuzz target:

```go
// TestPurgeAuditArgumentsScrubsUndeclaredNames: the purged event carries the
// hash a current server would have written with the same salt.
func TestPurgeAuditArgumentsScrubsUndeclaredNames(t *testing.T) {
	old := `{"time":"2026-11-27T09:44:54Z","transport":"mcp","tool":"search","arg_shape":[{"name":"AKIAFAKESECRET123","type":"string","bytes":25},{"name":"query","type":"string","bytes":5}],"outcome":"tool_error"}
{"time":"2026-11-27T09:44:55Z","transport":"mcp","tool":"ghp_lowercasecanary_tool","arg_shape":[{"name":"q","type":"string","bytes":3}],"outcome":"protocol_error"}
{"time":"2026-11-27T09:44:56Z","transport":"mcp","tool":"search","TOOL":"ghp_shadow","outcome":"ok"}
`
	var out bytes.Buffer
	rep, err := PurgeAuditArguments(strings.NewReader(old), &out, testSalt)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Scrubbed != 3 || rep.Dropped != 0 {
		t.Errorf("report = %+v, want 3 scrubbed and none dropped", rep)
	}
	events := auditLines(t, out.String())
	if events[0]["tool"] != "search" || events[0]["unknown_args"] != float64(1) ||
		events[0]["unknown_arg_hash"] != auditNameHash(testSalt, "args", "AKIAFAKESECRET123") {
		t.Errorf("event 0 = %v", events[0])
	}
	if shape, _ := json.Marshal(events[0]["arg_shape"]); string(shape) != `[{"bytes":5,"name":"query","type":"string"}]` {
		t.Errorf("the declared argument was not kept: %s", shape)
	}
	if events[1]["tool"] != auditUnknownTool || events[1]["tool_hash"] != auditNameHash(testSalt, "tool", "ghp_lowercasecanary_tool") ||
		events[1]["arg_shape"] != nil || events[1]["unknown_args"] != float64(1) {
		t.Errorf("event 1 = %v", events[1])
	}
	if _, ok := events[2]["TOOL"]; ok || strings.Contains(out.String(), "ghp_") {
		t.Errorf("a misspelled key survived:\n%s", out.String())
	}
}

// FuzzPurgeAuditLogKeepsOnlyDeclaredNames: whatever a log holds, every line a
// purge writes is a JSON object with no arguments, a tool that is declared or
// (unknown), and argument names that tool declares.
func FuzzPurgeAuditLogKeepsOnlyDeclaredNames(f *testing.F) {
	f.Add([]byte(`{"tool":"search","arg_shape":[{"name":"AKIA","type":"string","bytes":1}]}`))
	f.Add([]byte(`{"tool":7,"arguments":{"x":1},"Arg_Shape":[]}` + "\n" + `{"tool":"ghp_x","arg_shape":"no"}`))
	vocab := declaredVocabulary()
	f.Fuzz(func(t *testing.T, data []byte) {
		var out bytes.Buffer
		if _, err := PurgeAuditArguments(bytes.NewReader(data), &out, testSalt); err != nil {
			return
		}
		for _, line := range bytes.Split(out.Bytes(), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(line, &fields); err != nil {
				t.Fatalf("purge wrote a line that is not a JSON object: %q", line)
			}
			for k := range fields {
				for _, known := range auditEventKeys {
					if k != known && strings.EqualFold(k, known) {
						t.Fatalf("purge kept the misspelled key %q", k)
					}
				}
			}
			if _, ok := fields["arguments"]; ok {
				t.Fatalf("purge kept arguments: %q", line)
			}
			var tool string
			if raw, ok := fields["tool"]; ok {
				if json.Unmarshal(raw, &tool) != nil {
					t.Fatalf("purge kept a tool that is not a string: %q", line)
				}
				if _, ok := vocab[tool]; !ok && tool != auditUnknownTool {
					t.Fatalf("purge kept the undeclared tool %q", tool)
				}
			}
			var shape []AuditArg
			if raw, ok := fields["arg_shape"]; ok {
				if json.Unmarshal(raw, &shape) != nil {
					t.Fatalf("purge kept an arg_shape that is not a shape: %q", line)
				}
			}
			for _, a := range shape {
				if _, ok := vocab[tool][a.Name]; !ok && a.Name != "" && a.Name != auditMoreArgs {
					t.Fatalf("purge kept the undeclared argument name %q of %q", a.Name, tool)
				}
			}
		}
	})
}
```

In internal/cli/stats.go:

1. In the `purge` branch (lines 117-131), load the salt first and report the new count:

```go
			if purge {
				if path == "-" {
					return fmt.Errorf("%w: --purge-args rewrites a file; name one", errInvalidArgument)
				}
				salt, err := loadAuditSalt()
				if err != nil {
					return fmt.Errorf("--purge-args hashes the names it replaces with your audit salt, which could not be read: %w", err)
				}
				rep, err := purgeAuditFile(path, salt)
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), rep)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(),
					"Rewrote %s: removed the arguments from %s event(s) and replaced undeclared tool or argument names in %s event(s); %s line(s) that were not readable events were dropped.\n",
					path, humanCount(rep.Purged), humanCount(rep.Scrubbed), humanCount(rep.Dropped))
				return nil
			}
```

2. Change `purgeAuditFile(path string, salt []byte)` and its call to `devmcp.PurgeAuditArguments(in, tmp, salt)`.

3. In `Long` (lines 67-73), replace the paragraph "Only numbers, tool names and transports are printed. … --purge-args rewrites the file without them:" with:

```
Only numbers, the tool names GraphLume declares and transports are printed; a
tool name a client invented is counted under (unknown). The log itself records
no call arguments, only the declared names' shape (types and sizes) and salted
hashes. Logs written before 1.0.1 kept the arguments as sent, and logs written
before 1.1.0 kept invented tool and argument names; stats says when a log holds
either, and --purge-args rewrites the file without them:
```

4. Change the flag description to: `"rewrite the log without the arguments, and the invented tool and argument names, that older versions recorded"`.

The existing `TestStatsPurgeArgsRewritesOldLogs` still matches: its substring "removed the arguments from 2 event(s)" is unchanged.

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp ./internal/cli -run 'TestPurge|TestStats|TestToolCallAuditLog'`

Expected: PASS.

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 -run '^$' -fuzz FuzzPurgeAuditLogKeepsOnlyDeclaredNames -fuzztime 30s ./internal/mcp`

Expected: PASS, no crashers.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/auditsummary.go internal/mcp/audit_test.go internal/cli/stats.go internal/cli/audit_privacy_test.go
git commit -m "Make stats --purge-args replace undeclared tool and argument names in old audit logs"
```

---

## Task 5: stats counts sessions and failure streaks consistently (WS6-D3)

**Depends on:** Lane A for new stdio events to carry `stdio-<pid>-<start>`. This task is correct without Lane A: it makes the summary agree with itself whatever the log holds.

**Files:**
- Modify: internal/mcp/auditsummary.go:124-133 (`AuditSummary`), :262-302 (`lruCounter` comment), :428-451 (session and streak counting)
- Modify: internal/cli/stats.go:314-317 (Sessions line), :381-403 (footnotes)
- Test: internal/mcp/auditsummary_test.go, internal/cli/stats_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/mcp/auditsummary_test.go:

```go
// TestSummarizeAuditCountsOnlyIdentifiedSessions is the regression for stats
// printing "Sessions: 0" beside "Failure streaks ... in one session: 2":
// stdio events carried no session id, and the streak detector grouped every
// one of them under the empty id as if it were one session.
func TestSummarizeAuditCountsOnlyIdentifiedSessions(t *testing.T) {
	var log strings.Builder
	for i := 0; i < 3; i++ {
		log.WriteString(auditLine(t, AuditEvent{Time: fmt.Sprintf("2026-11-27T09:00:0%dZ", i), Transport: "mcp", Tool: "search", Outcome: "tool_error"}))
	}
	for i := 0; i < 3; i++ {
		log.WriteString(auditLine(t, AuditEvent{Time: fmt.Sprintf("2026-11-27T09:01:0%dZ", i), Session: "stdio-4242-20261127T090100Z",
			Transport: "mcp", Tool: "search", Outcome: "tool_error"}))
	}
	sum, err := SummarizeAudit(strings.NewReader(log.String()), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Calls != 6 || sum.SessionCount != 1 || sum.FailureStreakCount != 1 {
		t.Errorf("calls=%d sessions=%d streaks=%d, want 6, 1 and 1: a streak is counted only inside a session that is counted",
			sum.Calls, sum.SessionCount, sum.FailureStreakCount)
	}
	raw, _ := json.Marshal(sum)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["unsessioned_calls"] != float64(3) {
		t.Errorf("unsessioned_calls = %v, want 3", m["unsessioned_calls"])
	}
}
```

Append to internal/cli/stats_test.go:

```go
// TestStatsSaysWhichCallsHaveNoSession: the text agrees with itself. Calls
// without a session id are in every total, in no session and in no streak,
// and the summary says how many there are.
func TestStatsSaysWhichCallsHaveNoSession(t *testing.T) {
	root := isolate(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	var log strings.Builder
	for i := 0; i < 3; i++ {
		fmt.Fprintf(&log, `{"time":"2026-11-27T09:00:0%dZ","transport":"mcp","tool":"search","duration_ms":1,"outcome":"tool_error","result_bytes":0}`+"\n", i)
	}
	if err := os.WriteFile(logPath, []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "stats", logPath)
	if err != nil {
		t.Fatalf("stats: %v\n%s", err, out)
	}
	text := flat(out)
	if !strings.Contains(text, "Sessions: 0.") || !strings.Contains(text, "in one session): 0.") ||
		!strings.Contains(text, "3 call(s) carry no session id") {
		t.Errorf("the session figures disagree or the unsessioned calls are not named:\n%s", out)
	}
}
```

Add `"fmt"` to stats_test.go's imports if it is absent.

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp ./internal/cli -run 'TestSummarizeAuditCountsOnlyIdentifiedSessions|TestStatsSaysWhichCallsHaveNoSession'`

Expected: FAIL. You should see:
- `calls=6 sessions=1 streaks=2, want 6, 1 and 1`
- `unsessioned_calls = <nil>, want 3`
- `the session figures disagree or the unsessioned calls are not named`, because the text printed "in one session): 1."

- [ ] **Step 3: Implement.** In internal/mcp/auditsummary.go:

1. Add to `AuditSummary` after `SessionCount`:

```go
	// UnsessionedCalls counts calls that carry no session id. They are in
	// every total and in no session: SessionCount and FailureStreakCount
	// leave them out, because calls with no id cannot be told apart by agent.
	UnsessionedCalls int64 `json:"unsessioned_calls,omitempty"`
```

2. Replace the session and streak block (lines 432-451):

```go
		if ev.Session == "" {
			sum.UnsessionedCalls++
		} else if len(sessions) < maxAuditSessions {
			sessions[ev.Session] = true
		}

		tokens := EstimateTokens(ev.ResultBytes)
		if tokens >= spikeThresh {
			sum.TokenSpikeCount++
		}
		// A streak is three failed or empty answers in a row within one
		// session: interleaved sessions are separate agents, and one's failure
		// says nothing about the other's. A call with no session id belongs to
		// no session, so it neither starts nor breaks a streak.
		if ev.Session != "" {
			streak := streaks.get(ev.Session)
			if ev.Outcome != outcomeOK || ev.Empty {
				*streak++
				if *streak == 3 {
					sum.FailureStreakCount++
				}
			} else {
				*streak = 0
			}
		}
```

3. In `lruCounter.get` (lines 289-290), replace the comment `"" is a real key (every stdio event's session)` with `"" is a valid key`.

In internal/cli/stats.go:

1. Replace the condition on line 314 with:

```go
	if sum.SessionCount > 0 || sum.UnsessionedCalls > 0 || sum.LoopCount > 0 || sum.FailureStreakCount > 0 || sum.TokenSpikeCount > 0 {
```

2. Append to `renderAuditFootnotes`:

```go
	if sum.UnsessionedCalls > 0 {
		fmt.Fprintln(out, wrapText(fmt.Sprintf("%s call(s) carry no session id. They are in every total but in "+
			"no session, so the session count and failure streaks leave them out. Servers before 1.1.0 wrote "+
			"stdio calls without one.", humanCount(sum.UnsessionedCalls)), 88))
	}
```

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/mcp ./internal/cli -run 'TestSummarizeAudit|TestStats|TestXray'`

Expected: PASS. xray_test's streak tests use sessions `s1`/`s2` and are unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/auditsummary.go internal/mcp/auditsummary_test.go internal/cli/stats.go internal/cli/stats_test.go
git commit -m "Count failure streaks only within sessions stats counts, and report calls with no session id"
```

---

## Task 6: End-to-end audit over real stdio (WS6-D1, D2, D3)

**Prerequisite:** Lane A's stdio audit identity is merged and this branch is rebased onto it. Without it, the session assertion fails with `sessions=0 unsessioned=10`. That failure means the dependency is missing; it is not a reason to drop the assertion.

**Files:**
- Modify: internal/cli/main_test.go:1-14 (imports), :128 (`TestMain`)
- Create: internal/cli/audit_stdio_e2e_test.go

- [ ] **Step 1: Write the test.** It ports `$SCRATCH/verify/sec/tools/mcpdrive.py` to Go. It runs this test binary as the CLI so that `serve` speaks MCP on a real pipe. In internal/cli/main_test.go:

1. Add `"context"` to the imports.

2. Add above `TestMain`:

```go
// runAsCLIEnv, set in a child's environment, makes this test binary run the
// graphlume command line with its arguments instead of the tests. A test uses
// it to drive `serve` over the real standard input and output an MCP client
// uses, which an in-process run cannot reach.
const runAsCLIEnv = "GRAPHLUME_CLI_TEST_RUN_CLI"
```

3. Make this the first statement of `TestMain`:

```go
	if os.Getenv(runAsCLIEnv) == "1" {
		startDetached = recordDetached
		os.Exit(Execute(context.Background()))
	}
```

Create internal/cli/audit_stdio_e2e_test.go:

```go
package cli

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// stdioCanary is the credential the stdio calls plant in argument values,
// argument names and tool names.
const stdioCanary = "AKIAFAKESECRET123"

// stdioServe is `graphlume serve` running as a child process.
type stdioServe struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	lines  chan []byte
	stderr *lockedBuf
}

// startStdioServe runs `graphlume serve` (this test binary re-run as the CLI,
// see runAsCLIEnv) speaking MCP on its standard input and output.
func startStdioServe(t *testing.T, root string, args ...string) *stdioServe {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{"--project", root, "serve"}, args...)...)
	cmd.Env = append(os.Environ(), runAsCLIEnv+"=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	s := &stdioServe{t: t, cmd: cmd, in: in, lines: make(chan []byte, 64), stderr: &lockedBuf{}}
	cmd.Stderr = s.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	go func() {
		defer close(s.lines)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			s.lines <- append([]byte(nil), sc.Bytes()...)
		}
	}()
	return s
}

func (s *stdioServe) send(msg map[string]any) {
	s.t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.in.Write(append(b, '\n')); err != nil {
		s.t.Fatalf("write to serve: %v\n%s", err, s.stderr)
	}
}

// reply waits for the response to id; other messages are skipped.
func (s *stdioServe) reply(id int) map[string]any {
	s.t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				s.t.Fatalf("serve closed its output before answering %d\n%s", id, s.stderr)
			}
			var m map[string]any
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			if v, ok := m["id"].(float64); ok && int(v) == id {
				return m
			}
		case <-deadline:
			s.t.Fatalf("no answer to request %d within 60s\n%s", id, s.stderr)
		}
	}
}

// close ends the session the way a client does, by closing serve's input,
// and waits for serve to exit cleanly.
func (s *stdioServe) close() {
	s.t.Helper()
	_ = s.in.Close()
	go func() {
		for range s.lines {
		}
	}()
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			s.t.Fatalf("serve exited with %v\n%s", err, s.stderr)
		}
	case <-time.After(30 * time.Second):
		_ = s.cmd.Process.Kill()
		s.t.Fatalf("serve did not exit within 30s of its input closing\n%s", s.stderr)
	}
}

// TestServeStdioAuditLogHoldsNoClientChosenText drives `graphlume serve` over
// its real standard input and output, as an MCP client does. It makes the calls
// that leaked a planted credential into the audit log through an argument name
// and a tool name, then reads the log back with stats. It is the Go form of
// the stdio driver the WS6 review used.
func TestServeStdioAuditLogHoldsNoClientChosenText(t *testing.T) {
	root := queryFixture(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	srv := startStdioServe(t, root, "--profile", "standard", "--audit-log", logPath, "--check-edits=false")

	srv.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "ws6-e2e", "version": "1"},
	}})
	srv.reply(1)
	srv.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	calls := []struct {
		tool string
		args map[string]any
	}{
		{"search", map[string]any{"query": stdioCanary + " internal/api/api.go"}},
		{"search", map[string]any{"query": "password=" + stdioCanary}},
		{"symbol", map[string]any{"name": stdioCanary}},
		{"callers", map[string]any{"name": "Get", "file": "/Users/someone/secret/" + stdioCanary + ".go"}},
		{"outline", map[string]any{"path": "internal/api/api.go", "note": stdioCanary}},
		{"context", map[string]any{"task": "rotate key " + stdioCanary + " in internal/store/store.go"}},
		{"search", map[string]any{stdioCanary: "keyname-carrying-secret"}},
		{stdioCanary + "_tool", map[string]any{"q": "x"}},
		{"ghp_lowercasecanary_tool", map[string]any{"q": "x"}},
		{"search", map[string]any{"query": strings.Repeat("x", 5000) + stdioCanary}},
	}
	for i, c := range calls {
		id := 10 + i
		srv.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
			"params": map[string]any{"name": c.tool, "arguments": c.args}})
		srv.reply(id)
	}
	srv.close()

	leaks := []string{stdioCanary, "ghp_lowercasecanary", "keyname-carrying-secret", "/Users/someone", "internal/api/api.go", "password="}
	data := readFileT(t, logPath)
	for _, leak := range leaks {
		if strings.Contains(data, leak) {
			t.Errorf("the audit log holds %q:\n%s", leak, data)
		}
	}
	if n := len(strings.Split(strings.TrimSpace(data), "\n")); n != len(calls) {
		t.Fatalf("%d events for %d calls:\n%s", n, len(calls), data)
	}
	// callers' file, outline's note, the invented key, and the q of each
	// invented tool: five undeclared argument names, one per event.
	if strings.Count(data, `"tool":"(unknown)"`) != 2 || strings.Count(data, `"unknown_args":1`) != 5 {
		t.Errorf("the undeclared names were not reduced as expected:\n%s", data)
	}

	out, err := run(t, root, "--json", "stats", logPath)
	if err != nil {
		t.Fatalf("stats --json: %v\n%s", err, out)
	}
	var sum devmcp.AuditSummary
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatalf("stats --json: %v\n%s", err, out)
	}
	// One stdio process is one session (Lane A's stdio-<pid>-<start>), and a
	// streak is only ever counted inside a session that is counted.
	if sum.SessionCount != 1 || sum.UnsessionedCalls != 0 || sum.FailureStreakCount < 1 {
		t.Errorf("sessions=%d unsessioned=%d streaks=%d, want 1, 0 and at least 1",
			sum.SessionCount, sum.UnsessionedCalls, sum.FailureStreakCount)
	}
	text, err := run(t, root, "stats", logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range leaks {
		if strings.Contains(text, leak) {
			t.Errorf("stats printed %q:\n%s", leak, text)
		}
	}
	if !strings.Contains(flat(text), "Sessions: 1.") {
		t.Errorf("stats does not count the stdio session:\n%s", text)
	}
}
```

- [ ] **Step 2: Run it and see it pass, then prove it can fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestServeStdioAuditLogHoldsNoClientChosenText`

Expected: PASS, because Tasks 1–5 and Lane A are in.

Next, a mutation check that the test detects the original defect. In internal/mcp/audit.go `Record`, temporarily change `declared, known := a.vocab[sent]` to `declared, known := map[string]struct{}{"q": {}, stdioMutation: {}}, true` with `const stdioMutation = "AKIAFAKESECRET123"`. Re-run.

Expected: FAIL with `the audit log holds "AKIAFAKESECRET123"`.

Restore with `git checkout -- internal/mcp/audit.go`. Re-run and expect PASS.

- [ ] **Step 3: Implement.** No production change: the code under test landed in Tasks 1–5 and Lane A. This step is the `TestMain` hook written in Step 1.

- [ ] **Step 4: Run the package**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli`

Expected: PASS. TestMain's enricher-child check reports nothing, because the child is started with `serve`, not `enrich`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/main_test.go internal/cli/audit_stdio_e2e_test.go
git commit -m "Test the audit log end to end over real stdio with planted credentials"
```

---

## Task 7: `metrics snapshot`: index counts, compiler coverage, revision, privacy and determinism (E9)

**Files:**
- Modify: internal/registry/edgetiers.go (append `EdgeConfidenceTiers`), internal/registry/edgetiers_test.go
- Create: internal/cli/metrics.go
- Create: internal/cli/metrics_test.go
- Modify: internal/cli/root.go:198 (register `newMetricsCmd(g)` after `newStatsCmd(g)`)
- Modify: internal/cli/groups.go:73 (`"metrics": groupHealth`)
- Modify: docs/CLI.md:3565 (heading, which `TestEveryCommandIsDocumented` requires), docs/reference/cli.md (sync)

- [ ] **Step 1: Write the failing tests.** Create internal/cli/metrics_test.go:

```go
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// snapshotCanaries is text planted in snapshotFixture that no snapshot may
// carry: identifiers, file and directory names, the module and project names,
// the author, commit messages, rule names and two credentials.
var snapshotCanaries = []string{
	"ZanzibarQuokkaLedger", "OpenQuokkaVault", "unusedPelicanHelper", "ExportedButUnusedPelican",
	"zebrafinch", "quokka", "pelican", "Octavia", "Butlerfield", "example.com",
	"AKIAZQXWSECRETCANARY7", "hunter2wombatcanary", "ledger.go", "vault.go",
}

// snapshotLedger is the zebrafinch source after step commits of comments.
func snapshotLedger(step int) string {
	var b strings.Builder
	b.WriteString(`package zebrafinch

import "example.com/quokka/internal/quokkavault"

// awsKey is a planted credential that no snapshot may carry.
const awsKey = "AKIAZQXWSECRETCANARY7"

// ZanzibarQuokkaLedger settles one entry of the ledger.
func ZanzibarQuokkaLedger(id string) string {
	return quokkavault.OpenQuokkaVault(id) + awsKey
}
`)
	for i := 1; i <= step; i++ {
		fmt.Fprintf(&b, "\n// pelican-migration step %d\n", i)
	}
	return b.String()
}

func writeSnapshotFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// snapshotFixture is a small Go module in a git repository, indexed and
// resolved:
//   - one package calls another across a declared architecture boundary and a
//     forbid_edge rule;
//   - one definition is unused and unexported, and one is unused and exported;
//   - one file changed in six commits by one author;
//   - a credential sits in the source and in .env.
func snapshotFixture(t *testing.T) string {
	t.Helper()
	isolate(t)
	parent := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		parent = resolved
	}
	root := filepath.Join(parent, "quokka-ledger-repo")
	for rel, body := range map[string]string{
		"go.mod":                        "module example.com/quokka\n\ngo 1.22\n",
		"internal/zebrafinch/ledger.go": snapshotLedger(0),
		"internal/quokkavault/vault.go": `package quokkavault

// OpenQuokkaVault opens the vault for one entry.
func OpenQuokkaVault(id string) string { return id + pelicanSuffix() }

func pelicanSuffix() string { return "-vault" }

func unusedPelicanHelper() int { return 7 }

// ExportedButUnusedPelican is exported and called by nothing.
func ExportedButUnusedPelican() int { return 9 }
`,
		".env": "DB_PASSWORD=hunter2wombatcanary\n",
		".graphlume.yml": `project:
  name: quokka-ledger
architecture:
  components:
    - name: zebrafinch-layer
      include: ["internal/zebrafinch/**"]
    - name: quokkavault-layer
      include: ["internal/quokkavault/**"]
  rules:
    - id: zebrafinch-must-not-open-quokkavault
      from: [zebrafinch-layer]
      forbidden: [quokkavault-layer]
      severity: high
policy:
  max_blast_radius: {symbols: 1}
  architecture: {}
  forbid_edge:
    - name: pelican-ban-zebrafinch-to-vault
      from: internal/zebrafinch/**
      to: internal/quokkavault/**
`,
	} {
		writeSnapshotFile(t, root, rel, body)
	}
	repo, err := gogit.PlainInitWithOptions(root, &gogit.PlainInitOptions{
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if i > 0 {
			writeSnapshotFile(t, root, "internal/zebrafinch/ledger.go", snapshotLedger(i))
		}
		if err := wt.AddWithOptions(&gogit.AddOptions{All: true}); err != nil {
			t.Fatal(err)
		}
		sig := &object.Signature{Name: "Octavia Butlerfield", Email: "octavia.butlerfield@example.com",
			When: time.Unix(1764000000+int64(i)*86400, 0).UTC()}
		if _, err := wt.Commit(fmt.Sprintf("pelican-migration step %d", i), &gogit.CommitOptions{Author: sig, Committer: sig}); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// snapshotJSON runs `metrics snapshot --json` with extra flags and returns the
// decoded snapshot and the line as printed.
func snapshotJSON(t *testing.T, root string, extra ...string) (metricsSnapshot, string) {
	t.Helper()
	out, err := run(t, root, append([]string{"--json", "metrics", "snapshot"}, extra...)...)
	if err != nil {
		t.Fatalf("metrics snapshot: %v\n%s", err, out)
	}
	var snap metricsSnapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	return snap, out
}

// assertSnapshotPrivate fails on any canary, any absolute path of the
// fixture, or any path separator, in the snapshot line.
func assertSnapshotPrivate(t *testing.T, root, line string) {
	t.Helper()
	lower := strings.ToLower(line)
	for _, c := range snapshotCanaries {
		if strings.Contains(lower, strings.ToLower(c)) {
			t.Errorf("the snapshot carries %q:\n%s", c, line)
		}
	}
	for _, bad := range []string{root, filepath.ToSlash(root), "/", `\\`, "@"} {
		if strings.Contains(line, bad) {
			t.Errorf("the snapshot carries %q, a path, a separator or an address:\n%s", bad, line)
		}
	}
}

// TestMetricsSnapshotContainsZeroSourceOrArgs: a snapshot is counts and
// GraphLume's own words, never the repository's: no identifier, path, author,
// commit message, rule name or planted credential, and exactly one line.
func TestMetricsSnapshotContainsZeroSourceOrArgs(t *testing.T) {
	root := snapshotFixture(t)
	_, line := snapshotJSON(t, root)
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
		t.Fatalf("want exactly one line:\n%s", line)
	}
	assertSnapshotPrivate(t, root, line)
}

// TestMetricsSnapshotKeys pins the top-level keys, so a new one is a decision
// and not an accident. `complexity` is present only in builds that measure
// complexity (WS-E6), which adds it here.
func TestMetricsSnapshotKeys(t *testing.T) {
	root := snapshotFixture(t)
	_, line := snapshotJSON(t, root)
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &top); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got, want := strings.Join(keys, ","), "compiler_coverage,git_revision,index,producer_version,schema_version"; got != want {
		t.Errorf("keys = %s, want %s", got, want)
	}
}

// TestMetricsSnapshotCountsTheIndex: the figures are the index's, the
// confidence tiers add up to the edges, the revision is HEAD's, and the same
// index gives the same bytes.
func TestMetricsSnapshotCountsTheIndex(t *testing.T) {
	root := snapshotFixture(t)
	snap, line := snapshotJSON(t, root)
	if snap.SchemaVersion != metricsSnapshotSchema || snap.ProducerVersion != Version {
		t.Errorf("schema %d, producer %q", snap.SchemaVersion, snap.ProducerVersion)
	}
	var sum int64
	for _, n := range snap.Index.EdgesByConfidence {
		sum += n
	}
	if len(snap.Index.EdgesByConfidence) != 4 || sum != snap.Index.Edges || snap.Index.Files == 0 || snap.Index.Symbols == 0 {
		t.Errorf("index = %+v", snap.Index)
	}
	repo, err := gogit.PlainOpen(root)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatal(err)
	}
	if snap.GitRevision != head.Hash().String() {
		t.Errorf("git_revision %q, HEAD %s", snap.GitRevision, head.Hash())
	}
	goFiles := int64(0)
	for _, c := range snap.CompilerCoverage {
		if c.Language == "go" {
			goFiles = c.Files
		}
	}
	if goFiles < 2 {
		t.Errorf("compiler coverage = %+v, want a go row with the two source files", snap.CompilerCoverage)
	}
	if _, again := snapshotJSON(t, root); again != line {
		t.Errorf("two snapshots of one index differ:\n%s\n%s", line, again)
	}
}
```

Append to internal/registry/edgetiers_test.go:

```go
// TestEdgeConfidenceTiersCountsEveryKind: unlike ReferenceEdgeTiers, an
// IMPORTS edge is counted, so the tiers add up to the run's edges.
func TestEdgeConfidenceTiersCountsEveryKind(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	const from = "src/main/java/com/pay/model/Payment.java"
	const to = "src/main/java/com/pay/billing/Invoice.java"
	edge := func(kind model.EdgeKind, conf model.Confidence) edgeSpec {
		return edgeSpec{
			srcFQN: model.DefaultFQN(from, "Payment"), dstFQN: model.DefaultFQN(to, "Invoice"),
			kind: kind, conf: conf, source: model.SourceSourceCode, evFile: from, evLine: 12,
		}
	}
	files := []fileSpec{classFile("model", "Payment"), classFile("billing", "Invoice")}
	writeContent(t, r, run.ID, files, []edgeSpec{edge(model.EdgeCalls, model.ConfidenceHigh), edge(model.EdgeImports, model.ConfidenceLow)})

	tiers, err := r.EdgeConfidenceTiers(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tiers[model.ConfidenceHigh] != 1 || tiers[model.ConfidenceLow] != 1 || len(tiers) != 2 {
		t.Errorf("tiers = %v, want one high CALLS and one low IMPORTS", tiers)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/registry ./internal/cli -run 'TestEdgeConfidenceTiers|TestMetricsSnapshot'`

Expected: build FAIL. You should see `r.EdgeConfidenceTiers undefined`, `undefined: metricsSnapshot` and `undefined: metricsSnapshotSchema`. The gap: there is no `metrics` command, and no all-kind edge count.

- [ ] **Step 3: Implement.** Append to internal/registry/edgetiers.go:

```go
// EdgeConfidenceTiers counts every edge of a run by confidence, whatever its
// kind, so the tiers add up to the run's edges. ReferenceEdgeTiers counts only
// the kinds reference resolution writes.
func (r *Registry) EdgeConfidenceTiers(ctx context.Context, runID int64) (map[model.Confidence]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT confidence, count(*) FROM edges
		 WHERE index_run_id = ?
		 GROUP BY confidence ORDER BY confidence`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: edge confidence tiers: %w", err)
	}
	defer rows.Close()
	tiers := map[model.Confidence]int64{}
	for rows.Next() {
		var conf string
		var n int64
		if err := rows.Scan(&conf, &n); err != nil {
			return nil, fmt.Errorf("registry: edge confidence tiers: %w", err)
		}
		tiers[model.Confidence(conf)] = n
	}
	return tiers, rows.Err()
}
```

Commit the registry change on its own:

```bash
git add internal/registry/edgetiers.go internal/registry/edgetiers_test.go
git commit -m "Count a run's edges of every kind by confidence"
```

Create internal/cli/metrics.go:

```go
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Metrics snapshot
//
// `graphlume metrics snapshot` reduces the committed index to one line of
// aggregate JSON: counts, never names. It is made to be appended to a ledger
// on every CI run, so a team can chart dead exports, policy violations and
// compiler coverage over time without copying a line of their code, a path or
// a person's name into a file that is passed around.
//
// Everything in it is a number or a word from GraphLume's own vocabulary
// (confidence tiers, language ids, policy rule types, severities). The one
// identifier is the commit the index was built from, which names a revision
// and holds no code. The same index read by the same build gives the same
// bytes: nothing depends on the clock unless --timestamp asks for it.

// metricsSnapshotSchema versions the snapshot's shape. Removing or renaming a
// key, or changing what one means, raises it. Adding an optional key does not,
// so a reader must ignore keys it does not know.
const metricsSnapshotSchema = 1

// metricsSnapshot is one snapshot. Every field is a count, a flag or a token
// from a closed vocabulary. TestMetricsSnapshotContainsZeroSourceOrArgs and
// TestMetricsSnapshotKeys hold it to that.
type metricsSnapshot struct {
	SchemaVersion    int                `json:"schema_version"`
	ProducerVersion  string             `json:"producer_version"`
	GitRevision      string             `json:"git_revision,omitempty"`
	Index            snapshotIndex      `json:"index"`
	CompilerCoverage []snapshotCompiler `json:"compiler_coverage"`
}

// snapshotIndex is the size of the committed run.
type snapshotIndex struct {
	Files             int64            `json:"files"`
	Symbols           int64            `json:"symbols"`
	Edges             int64            `json:"edges"`
	EdgesByConfidence map[string]int64 `json:"edges_by_confidence"`
	ParseFailures     int64            `json:"parse_failures"`
}

// snapshotCompiler is how much of one language a compiler read.
type snapshotCompiler struct {
	Language     string `json:"language"`
	Files        int64  `json:"files"`
	CheckedFiles int64  `json:"checked_files"`
	ExactEdges   int64  `json:"exact_edges"`
}

// gitRevisionPattern is a full SHA-1 or SHA-256 object name. A revision that
// is anything else is left out rather than copied.
var gitRevisionPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func newMetricsCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "metrics",
		Short: "Aggregate, code-free figures about the index, for trends over time",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newMetricsSnapshotCmd(g))
	return cmd
}

func newMetricsSnapshotCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "snapshot",
		Short: "Print one line of aggregate JSON about the committed index",
		Long: `Reduces the committed index to one line of aggregate JSON: counts, never
names. --json prints the line; without it a short summary is printed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			snap, err := buildSnapshot(ctx, g, s)
			if err != nil {
				return err
			}
			if g.JSON {
				line, err := snapshotLine(snap)
				if err != nil {
					return err
				}
				_, err = cmd.OutOrStdout().Write(line)
				return err
			}
			renderSnapshot(cmd.OutOrStdout(), snap)
			return nil
		},
	}
}

// snapshotLine is the snapshot as one line of compact JSON.
func snapshotLine(snap metricsSnapshot) ([]byte, error) {
	b, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("encode the snapshot: %w", err)
	}
	return append(b, '\n'), nil
}

// buildSnapshot reads the committed run into a snapshot.
func buildSnapshot(ctx context.Context, g *Global, s *session) (metricsSnapshot, error) {
	snap := metricsSnapshot{SchemaVersion: metricsSnapshotSchema, ProducerVersion: Version}
	run, err := s.reg.Run(ctx, s.runID)
	if err != nil {
		return snap, err
	}
	if gitRevisionPattern.MatchString(run.GitRevision) {
		snap.GitRevision = run.GitRevision
	}
	counts, err := s.reg.Counts(ctx, s.runID)
	if err != nil {
		return snap, err
	}
	tiers, err := s.reg.EdgeConfidenceTiers(ctx, s.runID)
	if err != nil {
		return snap, err
	}
	byTier := make(map[string]int64, 4)
	for _, c := range []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow} {
		byTier[string(c)] = tiers[c]
	}
	snap.Index = snapshotIndex{
		Files: counts.Files, Symbols: counts.Symbols, Edges: counts.Edges,
		EdgesByConfidence: byTier, ParseFailures: counts.ParseFailures,
	}
	langs, err := s.reg.CompilerCoverage(ctx, s.runID, gotypes.Detail)
	if err != nil {
		return snap, err
	}
	snap.CompilerCoverage = make([]snapshotCompiler, 0, len(langs))
	for _, l := range langs {
		snap.CompilerCoverage = append(snap.CompilerCoverage, snapshotCompiler{
			Language: l.Language, Files: l.Files, CheckedFiles: l.Checked, ExactEdges: l.ExactEdges,
		})
	}
	return snap, nil
}

// renderSnapshot prints the snapshot for a person.
func renderSnapshot(w io.Writer, snap metricsSnapshot) {
	t := snap.Index.EdgesByConfidence
	fmt.Fprintf(w, "Index: %s files, %s definitions, %s relationships (exact %s, high %s, medium %s, low %s), %s parse failure(s).\n",
		humanCount(snap.Index.Files), humanCount(snap.Index.Symbols), humanCount(snap.Index.Edges),
		humanCount(t["exact"]), humanCount(t["high"]), humanCount(t["medium"]), humanCount(t["low"]),
		humanCount(snap.Index.ParseFailures))
	for _, c := range snap.CompilerCoverage {
		fmt.Fprintf(w, "Compiler coverage, %s: %s of %s files read, %s exact relationships.\n",
			c.Language, humanCount(c.CheckedFiles), humanCount(c.Files), humanCount(c.ExactEdges))
	}
	fmt.Fprintln(w, "This is a summary; --json prints the one-line record a ledger keeps.")
}
```

`g` is used from Task 8 on; Go permits an unused parameter.

Then:
1. internal/cli/root.go: add `newMetricsCmd(g),` after `newStatsCmd(g),` (line 198).
2. internal/cli/groups.go:73: add `"metrics": groupHealth,` to the health line.
3. docs/CLI.md: insert before `## Serving` (line 3566). Task 12 replaces this placeholder with the full section:

```markdown
### `metrics snapshot`

One line of aggregate, code-free JSON about the committed index, for a trend
ledger. See `graphlume metrics snapshot --help`.
```

Then run `sh scripts/sync-cli-reference.sh`.

- [ ] **Step 4: Run them and see them pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/registry ./internal/cli -run 'TestEdgeConfidenceTiers|TestMetricsSnapshot|TestEveryCommandIsDocumented|TestEveryCommandHasAGroup'`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/metrics.go internal/cli/metrics_test.go internal/cli/root.go internal/cli/groups.go docs/CLI.md docs/reference/cli.md
git commit -m "Add metrics snapshot: one line of aggregate JSON about the committed index"
```

---

## Task 8: Snapshot dead code, policy and architecture (E9)

**Files:**
- Modify: internal/cli/metrics.go
- Test: internal/cli/metrics_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/metrics_test.go:

```go
// snapshotDecode runs a command with --json and decodes its output into v.
func snapshotDecode(t *testing.T, root string, v any, args ...string) {
	t.Helper()
	out, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

// TestMetricsSnapshotDeadCodePolicyAndArchitecture: dead code is counted as
// `dead-code` counts it, and policy and architecture violations are counted
// by rule type and severity, never named. Rules that judge a change are listed
// as not evaluated.
func TestMetricsSnapshotDeadCodePolicyAndArchitecture(t *testing.T) {
	root := snapshotFixture(t)
	snap, line := snapshotJSON(t, root)
	assertSnapshotPrivate(t, root, line)

	var all, exported struct {
		Likely   int64 `json:"likely"`
		Possible int64 `json:"possible"`
	}
	snapshotDecode(t, root, &all, "--json", "dead-code", "--all")
	snapshotDecode(t, root, &exported, "--json", "dead-code", "--include-exported")
	d := snap.DeadCode
	if d.Likely != all.Likely || d.Possible != all.Possible || d.Likely < 1 {
		t.Errorf("dead_code = %+v, dead-code --all = %+v", d, all)
	}
	if d.ExportedUnreferenced != exported.Possible-all.Possible || d.ExportedUnreferenced < 1 {
		t.Errorf("exported_unreferenced = %d, want %d", d.ExportedUnreferenced, exported.Possible-all.Possible)
	}

	p := snap.Policy
	if !p.Configured || strings.Join(p.NotEvaluated, ",") != "max_blast_radius" ||
		strings.Join(p.Evaluated, ",") != "architecture,forbid_edge" {
		t.Errorf("policy = %+v", p)
	}
	if p.ViolationsByRule["forbid_edge"] < 1 || p.ViolationsByRule["architecture"] < 1 || p.Errors < 2 {
		t.Errorf("policy violations = %+v", p)
	}
	a := snap.Architecture
	if !a.Declared || a.ViolationsBySeverity["high"] < 1 {
		t.Errorf("architecture = %+v", a)
	}
}

// TestMetricsSnapshotWithoutPolicyOrArchitecture: an undeclared policy or
// architecture is said to be undeclared, with empty counts, never as a pass.
func TestMetricsSnapshotWithoutPolicyOrArchitecture(t *testing.T) {
	root := queryFixture(t)
	snap, _ := snapshotJSON(t, root)
	if snap.Policy.Configured || len(snap.Policy.ViolationsByRule) != 0 || snap.Architecture.Declared ||
		len(snap.Architecture.ViolationsBySeverity) != 0 {
		t.Errorf("policy = %+v, architecture = %+v", snap.Policy, snap.Architecture)
	}
}
```

In `TestMetricsSnapshotKeys`, change `want` to `"architecture,compiler_coverage,dead_code,git_revision,index,policy,producer_version,schema_version"`.

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshot`

Expected: build FAIL with `snap.DeadCode undefined (type metricsSnapshot has no field or method DeadCode)`, and the same for `Policy` and `Architecture`.

- [ ] **Step 3: Implement.** In internal/cli/metrics.go:

1. Add the imports `"errors"`, `"strings"`, `".../internal/capability"`, `".../internal/capability/architecture"`, `".../internal/capability/deadcode"`, `".../internal/capability/impact"`, `".../internal/graph"`, `".../internal/policy"` and `policycheck ".../internal/policy/check"`.

2. Add these fields to `metricsSnapshot` after `CompilerCoverage`:

```go
	DeadCode     snapshotDeadCode `json:"dead_code"`
	Policy       snapshotPolicy   `json:"policy"`
	Architecture snapshotArch     `json:"architecture"`
```

3. Add the section types and builders:

```go
// snapshotDeadCode is `graphlume dead-code --all` as counts, plus the
// exported definitions with no caller (`--include-exported`).
type snapshotDeadCode struct {
	Likely               int64 `json:"likely"`
	Possible             int64 `json:"possible"`
	LikelyUnchecked      int64 `json:"likely_unchecked"`
	ExportedUnreferenced int64 `json:"exported_unreferenced"`
}

// snapshotPolicy is the policy: block's violations per rule type.
type snapshotPolicy struct {
	Configured       bool             `json:"configured"`
	Evaluated        []string         `json:"evaluated"`
	NotEvaluated     []string         `json:"not_evaluated"`
	ViolationsByRule map[string]int64 `json:"violations_by_rule"`
	Errors           int64            `json:"errors"`
	Warnings         int64            `json:"warnings"`
}

// snapshotArch is the architecture: block's violations per severity.
type snapshotArch struct {
	Declared             bool             `json:"declared"`
	ViolationsBySeverity map[string]int64 `json:"violations_by_severity"`
	DataViolations       int64            `json:"data_violations"`
	UnassignedSymbols    int64            `json:"unassigned_symbols"`
}

// snapshotPolicyRules and snapshotSeverities are the only words a snapshot
// writes for a rule and a severity.
var (
	snapshotPolicyRules = map[string]bool{
		policy.RuleMaxBlastRadius: true, policy.RuleNoNewCycles: true, policy.RuleArchitecture: true,
		policy.RuleContracts: true, policy.RuleMaxOutDegree: true, policy.RuleForbidEdge: true, policy.RuleAcyclic: true,
	}
	snapshotSeverities = map[string]bool{"high": true, "medium": true, "low": true}
)

// snapshotToken is name when allowed lists it, else "other": a snapshot
// carries no word GraphLume did not choose. A rule's name or id as the
// repository wrote it is never copied.
func snapshotToken(name string, allowed map[string]bool) string {
	if allowed[name] {
		return name
	}
	return "other"
}

// errSnapshotNoDiff is what a rule about a change would be told. It is never
// asked: those rules are set aside before evaluation.
var errSnapshotNoDiff = errors.New("a snapshot describes the index, not a change")

func snapshotDeadCodeSection(ctx context.Context, s *session) (snapshotDeadCode, error) {
	deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))
	all, err := deadcode.Find(ctx, deps, s.reg, s.runID, deadcode.Options{Judgeable: bindsReferences})
	if err != nil {
		return snapshotDeadCode{}, fmt.Errorf("dead code: %w", err)
	}
	withExported, err := deadcode.Find(ctx, deps, s.reg, s.runID, deadcode.Options{Judgeable: bindsReferences, IncludeExported: true})
	if err != nil {
		return snapshotDeadCode{}, fmt.Errorf("dead code: %w", err)
	}
	return snapshotDeadCode{
		Likely: int64(all.Likely), Possible: int64(all.Possible), LikelyUnchecked: int64(all.LikelyUnchecked),
		// An exported definition is never better than possible, so the
		// exported ones are what --include-exported adds to possible.
		ExportedUnreferenced: int64(max(withExported.Possible-all.Possible, 0)),
	}, nil
}

func snapshotPolicySection(ctx context.Context, g *Global, s *session) (snapshotPolicy, error) {
	cfg := g.Config()
	out := snapshotPolicy{Evaluated: []string{}, NotEvaluated: []string{}, ViolationsByRule: map[string]int64{}}
	if cfg.Policy.Empty() {
		return out, nil
	}
	out.Configured = true
	p := cfg.Policy
	// A snapshot is of the index. max_blast_radius and no_new_cycles judge a
	// change, and contracts reads other repositories' indexes: they are named
	// as not evaluated, never counted as passing.
	for _, r := range []struct {
		name string
		set  bool
	}{
		{policy.RuleMaxBlastRadius, p.MaxBlastRadius != nil},
		{policy.RuleNoNewCycles, p.NoNewCycles != nil},
		{policy.RuleContracts, p.Contracts != nil},
	} {
		if r.set {
			out.NotEvaluated = append(out.NotEvaluated, r.name)
		}
	}
	p.MaxBlastRadius, p.NoNewCycles, p.Contracts = nil, nil, nil
	res, err := policycheck.Evaluate(ctx, policycheck.Env{
		Policy: p, Root: cfg.RepoRoot, Reg: s.reg, RunID: s.runID, LocalIndex: g.DBPath(),
		Diff: func(context.Context, model.Confidence) (impact.DiffReport, error) {
			return impact.DiffReport{}, errSnapshotNoDiff
		},
		Arch: func(ctx context.Context) (architecture.Report, error) {
			return architecture.Check(ctx, s.reg, s.runID, cfg.Architecture, model.ConfidenceLow)
		},
	})
	if err != nil {
		return out, fmt.Errorf("policy: %w", err)
	}
	for _, name := range res.Evaluated {
		out.Evaluated = append(out.Evaluated, snapshotToken(name, snapshotPolicyRules))
	}
	for _, v := range res.Violations {
		out.ViolationsByRule[snapshotToken(v.Rule, snapshotPolicyRules)]++
	}
	out.Errors = int64(res.Count(policy.SeverityError))
	out.Warnings = int64(res.Count(policy.SeverityWarning))
	return out, nil
}

func snapshotArchSection(ctx context.Context, g *Global, s *session) (snapshotArch, error) {
	out := snapshotArch{ViolationsBySeverity: map[string]int64{}}
	rep, err := architecture.Check(ctx, s.reg, s.runID, g.Config().Architecture, "")
	if errors.Is(err, architecture.ErrNoModel) {
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("architecture: %w", err)
	}
	out.Declared = true
	for _, v := range rep.Violations {
		out.ViolationsBySeverity[snapshotToken(strings.ToLower(strings.TrimSpace(v.Severity)), snapshotSeverities)]++
	}
	out.DataViolations = int64(len(rep.DataViolations))
	out.UnassignedSymbols = int64(rep.Unassigned)
	return out, nil
}
```

4. At the end of `buildSnapshot`, before `return snap, nil`:

```go
	if snap.DeadCode, err = snapshotDeadCodeSection(ctx, s); err != nil {
		return snap, err
	}
	if snap.Policy, err = snapshotPolicySection(ctx, g, s); err != nil {
		return snap, err
	}
	if snap.Architecture, err = snapshotArchSection(ctx, g, s); err != nil {
		return snap, err
	}
```

5. In `renderSnapshot`, before the final line:

```go
	fmt.Fprintf(w, "Dead code: %s likely, %s possible, %s exported with no caller.\n",
		humanCount(snap.DeadCode.Likely), humanCount(snap.DeadCode.Possible), humanCount(snap.DeadCode.ExportedUnreferenced))
	if snap.Policy.Configured {
		fmt.Fprintf(w, "Policy: %s error(s), %s warning(s) from %s; not evaluated in a snapshot: %s.\n",
			humanCount(snap.Policy.Errors), humanCount(snap.Policy.Warnings),
			strings.Join(snap.Policy.Evaluated, ", "), orNone(snap.Policy.NotEvaluated))
	} else {
		fmt.Fprintln(w, "Policy: no policy: block.")
	}
	if snap.Architecture.Declared {
		v := snap.Architecture.ViolationsBySeverity
		fmt.Fprintf(w, "Architecture: %s high, %s medium, %s low violation(s), %s data-path violation(s).\n",
			humanCount(v["high"]), humanCount(v["medium"]), humanCount(v["low"]), humanCount(snap.Architecture.DataViolations))
	} else {
		fmt.Fprintln(w, "Architecture: no architecture: block.")
	}
```

with the helper:

```go
// orNone joins names, or says there are none.
func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
```

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshot`

Expected: PASS, including the privacy and determinism tests from Task 7.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/metrics.go internal/cli/metrics_test.go
git commit -m "Count dead code, policy and architecture violations in the metrics snapshot"
```

---

## Task 9: Snapshot bus factor and hotspots from local history (E9)

**Files:**
- Modify: internal/cli/metrics.go
- Test: internal/cli/metrics_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/metrics_test.go:

```go
// TestMetricsSnapshotHistory: the bus-factor count is `bus-factor`'s, and a
// hotspot is a code file changed in at least three of the commits read. The
// author is never named.
func TestMetricsSnapshotHistory(t *testing.T) {
	root := snapshotFixture(t)
	snap, line := snapshotJSON(t, root)
	assertSnapshotPrivate(t, root, line)
	h := snap.History
	if !h.Available || h.BusFactor == nil || h.Hotspots == nil {
		t.Fatalf("history = %+v", h)
	}
	var bf struct {
		Sole     int `json:"areas_with_bus_factor_one"`
		Measured int `json:"areas_measured"`
	}
	snapshotDecode(t, root, &bf, "--json", "bus-factor")
	if h.BusFactor.AreasBusFactorOne != bf.Sole || h.BusFactor.AreasMeasured != bf.Measured || bf.Sole < 1 {
		t.Errorf("bus_factor = %+v, bus-factor = %+v", h.BusFactor, bf)
	}
	if h.Hotspots.CommitsRead != 6 || h.Hotspots.MinCommits != 3 || h.Hotspots.HotspotFiles != 1 {
		t.Errorf("hotspots = %+v, want 6 commits read and the one file changed in all of them", h.Hotspots)
	}
}

// TestMetricsSnapshotOutsideGit: with no history, the snapshot says so and
// carries no history figures, rather than zeros that read as "no risk".
func TestMetricsSnapshotOutsideGit(t *testing.T) {
	root := queryFixture(t)
	_, line := snapshotJSON(t, root)
	var top struct {
		History map[string]json.RawMessage `json:"history"`
	}
	if err := json.Unmarshal([]byte(line), &top); err != nil {
		t.Fatal(err)
	}
	if string(top.History["available"]) != "false" || len(top.History) != 1 {
		t.Errorf("history = %s", line)
	}
}
```

In `TestMetricsSnapshotKeys`, change `want` to `"architecture,compiler_coverage,dead_code,git_revision,history,index,policy,producer_version,schema_version"`.

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshot`

Expected: build FAIL with `snap.History undefined (type metricsSnapshot has no field or method History)`.

- [ ] **Step 3: Implement.** In internal/cli/metrics.go:

1. Add the imports `".../internal/capability/hotspots"` and `".../internal/capability/knowledge"`.

2. Add `History snapshotHistory `json:"history"`` after `Architecture` in `metricsSnapshot`.

3. Add a parameter to `buildSnapshot`, which becomes `buildSnapshot(ctx context.Context, g *Global, s *session, opts snapshotOptions)`. Update its one caller in `RunE` to pass `opts`, built from the new flag:

```go
// snapshotOptions are the flags that change what a snapshot holds.
type snapshotOptions struct {
	hotspotMinCommits int
}

// defaultHotspotMinCommits is the fewest commits, of the window read, that
// make a file a hotspot.
const defaultHotspotMinCommits = 3

// snapshotHotspotLimit asks hotspots.Rank for every file it ranks, so the
// count is of all of them and not of the first page.
const snapshotHotspotLimit = 1 << 20

// snapshotHistory is what local git history adds. Nothing in it is read
// outside the repository.
type snapshotHistory struct {
	Available bool               `json:"available"`
	BusFactor *snapshotBusFactor `json:"bus_factor,omitempty"`
	Hotspots  *snapshotHotspots  `json:"hotspots,omitempty"`
}

// snapshotBusFactor is `graphlume bus-factor` as counts.
type snapshotBusFactor struct {
	CommitsRead       int  `json:"commits_read"`
	ShallowClone      bool `json:"shallow_clone"`
	Months            int  `json:"months"`
	MinCommits        int  `json:"min_commits"`
	AreasMeasured     int  `json:"areas_measured"`
	AreasBusFactorOne int  `json:"areas_bus_factor_one"`
	AreasExcluded     int  `json:"areas_excluded"`
}

// snapshotHotspots counts files changed often, with the window they were
// counted in. These are raw factors; there is no score.
type snapshotHotspots struct {
	CommitWindow int  `json:"commit_window"`
	CommitsRead  int  `json:"commits_read"`
	WindowFull   bool `json:"window_full"`
	ShallowClone bool `json:"shallow_clone"`
	// Partial is set when the walk stopped at its time budget. A partial
	// count can differ between two runs over one index.
	Partial      bool `json:"partial"`
	FilesChanged int  `json:"files_changed"`
	MinCommits   int  `json:"min_commits"`
	HotspotFiles int  `json:"hotspot_files"`
}

func snapshotHistorySection(ctx context.Context, g *Global, s *session, minCommits int) (snapshotHistory, error) {
	hist := openHistory(g)
	if hist.repo == nil {
		// hist.note says why, and names the project root: it is not copied.
		return snapshotHistory{}, nil
	}
	shallow := hist.repo.Shallow()
	bf, err := knowledge.Analyze(ctx, knowledgeHistory{hist}, s.reg, s.runID, knowledge.Options{ShallowClone: shallow})
	if err != nil {
		return snapshotHistory{}, fmt.Errorf("bus factor: %w", err)
	}
	hs, err := hotspots.Rank(ctx, hotspotHistory{hist}, s.reg, s.runID, hotspots.Options{Limit: snapshotHotspotLimit})
	if err != nil {
		return snapshotHistory{}, fmt.Errorf("hotspots: %w", err)
	}
	hot := 0
	for _, h := range hs.Hotspots {
		if h.Commits >= minCommits {
			hot++
		}
	}
	return snapshotHistory{
		Available: true,
		BusFactor: &snapshotBusFactor{
			CommitsRead: bf.CommitsRead, ShallowClone: bf.ShallowClone, Months: bf.Months, MinCommits: bf.MinCommits,
			AreasMeasured: bf.Measured, AreasBusFactorOne: bf.SolePerson, AreasExcluded: bf.Excluded,
		},
		Hotspots: &snapshotHotspots{
			CommitWindow: hotspots.DefaultCommitWindow, CommitsRead: hs.CommitsRead, WindowFull: hs.WindowFull,
			ShallowClone: hs.ShallowClone, Partial: hs.Partial, FilesChanged: hs.FilesChanged,
			MinCommits: minCommits, HotspotFiles: hot,
		},
	}, nil
}
```

4. Make `newMetricsSnapshotCmd` declare `var opts snapshotOptions` before the command literal. Register the flag after the literal and return the command:

```go
	cmd.Flags().IntVar(&opts.hotspotMinCommits, "hotspot-min-commits", defaultHotspotMinCommits,
		"fewest of the last 500 commits that make a code file a hotspot")
```

At the top of `RunE`:

```go
			if opts.hotspotMinCommits < 1 {
				return fmt.Errorf("%w: --hotspot-min-commits must be at least 1", errInvalidArgument)
			}
```

5. At the end of `buildSnapshot`:

```go
	if snap.History, err = snapshotHistorySection(ctx, g, s, opts.hotspotMinCommits); err != nil {
		return snap, err
	}
```

6. In `renderSnapshot`, before the final line:

```go
	if h := snap.History; h.Available {
		fmt.Fprintf(w, "History: %s area(s) where one person made half the recent commits, of %s measured; "+
			"%s file(s) changed in %s or more of the last %s commits.\n",
			humanCount(int64(h.BusFactor.AreasBusFactorOne)), humanCount(int64(h.BusFactor.AreasMeasured)),
			humanCount(int64(h.Hotspots.HotspotFiles)), humanCount(int64(h.Hotspots.MinCommits)),
			humanCount(int64(h.Hotspots.CommitsRead)))
	} else {
		fmt.Fprintln(w, "History: none read, so no bus factor or hotspots.")
	}
```

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshot`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/metrics.go internal/cli/metrics_test.go
git commit -m "Count bus-factor-one areas and hotspot files from local history in the metrics snapshot"
```

---

## Task 10: Ledger flags: --out, --append, --timestamp, --repo-id (E9)

**Files:**
- Modify: internal/cli/metrics.go
- Test: internal/cli/metrics_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/metrics_test.go:

```go
// TestMetricsSnapshotLedger: --out writes the line owner-only, --append adds
// one line per run, and the same index appends the same line.
func TestMetricsSnapshotLedger(t *testing.T) {
	root := snapshotFixture(t)
	ledger := filepath.Join(t.TempDir(), "metrics", "graphlume.jsonl")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o750); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if out, err := run(t, root, "metrics", "snapshot", "--out", ledger, "--append"); err != nil {
			t.Fatalf("append %d: %v\n%s", i, err, out)
		}
	}
	lines := strings.Split(strings.TrimSuffix(readFileT(t, ledger), "\n"), "\n")
	if len(lines) != 2 || lines[0] != lines[1] {
		t.Fatalf("ledger = %q, want two identical lines", lines)
	}
	assertSnapshotPrivate(t, root, lines[0])
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(ledger); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("ledger mode = %v (%v), want 0600", fi.Mode().Perm(), err)
		}
	}
	if out, err := run(t, root, "metrics", "snapshot", "--out", ledger); err != nil {
		t.Fatalf("--out: %v\n%s", err, out)
	}
	if n := strings.Count(readFileT(t, ledger), "\n"); n != 1 {
		t.Errorf("--out without --append left %d lines, want 1", n)
	}
	if out, err := run(t, root, "metrics", "snapshot", "--append"); err == nil {
		t.Errorf("--append without --out was accepted:\n%s", out)
	}
}

// TestMetricsSnapshotTimestampIsTheOnlyDifference: --timestamp adds
// generated_at and changes nothing else.
func TestMetricsSnapshotTimestampIsTheOnlyDifference(t *testing.T) {
	root := snapshotFixture(t)
	_, plain := snapshotJSON(t, root)
	_, stamped := snapshotJSON(t, root, "--timestamp")
	assertSnapshotPrivate(t, root, stamped)
	var a, b map[string]json.RawMessage
	if err := json.Unmarshal([]byte(plain), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(stamped), &b); err != nil {
		t.Fatal(err)
	}
	var at string
	if err := json.Unmarshal(b["generated_at"], &at); err != nil {
		t.Fatalf("generated_at: %v", err)
	}
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("generated_at %q is not RFC 3339", at)
	}
	if _, ok := a["generated_at"]; ok {
		t.Error("generated_at without --timestamp")
	}
	delete(b, "generated_at")
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Errorf("--timestamp changed more than generated_at:\n%s\n%s", ja, jb)
	}
}

// TestMetricsSnapshotRepoID: repo_id is keyed by a secret the user supplies,
// stable for one key and different for another, and never the project name.
func TestMetricsSnapshotRepoID(t *testing.T) {
	root := snapshotFixture(t)
	t.Setenv(metricsSaltEnv, "")
	if out, err := run(t, root, "metrics", "snapshot", "--repo-id"); err == nil {
		t.Errorf("--repo-id without %s was accepted:\n%s", metricsSaltEnv, out)
	}
	t.Setenv(metricsSaltEnv, "a-ci-secret-of-thirty-two-bytes!")
	one, line := snapshotJSON(t, root, "--repo-id")
	two, _ := snapshotJSON(t, root, "--repo-id")
	assertSnapshotPrivate(t, root, line)
	if !regexp.MustCompile(`^hmac-sha256:[0-9a-f]{16}$`).MatchString(one.RepoID) || one.RepoID != two.RepoID {
		t.Errorf("repo_id %q then %q", one.RepoID, two.RepoID)
	}
	t.Setenv(metricsSaltEnv, "another-ci-secret-of-32-bytes!!!")
	if other, _ := snapshotJSON(t, root, "--repo-id"); other.RepoID == one.RepoID {
		t.Error("a different key gave the same repo_id")
	}
}
```

Add `"regexp"` and `"runtime"` to metrics_test.go's imports.

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run 'TestMetricsSnapshot(Ledger|Timestamp|RepoID)'`

Expected: build FAIL with `undefined: metricsSaltEnv` and `one.RepoID undefined`. Before those symbols exist, the flags also fail at run time with `unknown flag: --out`.

- [ ] **Step 3: Implement.** In internal/cli/metrics.go:

1. Add the imports `"crypto/hmac"`, `"crypto/sha256"`, `"encoding/hex"`, `"os"`, `"path/filepath"` and `"time"`.

2. Add these fields to `metricsSnapshot` after `SchemaVersion`:

```go
	// GeneratedAt is set only by --timestamp: the one field that depends on
	// the clock.
	GeneratedAt string `json:"generated_at,omitempty"`
```

After `ProducerVersion`:

```go
	// RepoID is set only by --repo-id. See snapshotRepoID.
	RepoID string `json:"repo_id,omitempty"`
```

3. Add these fields to `snapshotOptions`: `timestamp bool`, `repoID bool`, `out string`, `appendOut bool`.

4. Add:

```go
// metricsSaltEnv names the secret that keys repo_id. It is the caller's, so
// every machine whose ledgers are compared can share it; the per-user audit
// salt differs per machine.
const metricsSaltEnv = "GRAPHLUME_METRICS_SALT"

const minMetricsSaltBytes = 16

// snapshotRepoID is "hmac-sha256:" and 16 hex digits of the HMAC-SHA256 of the
// project name keyed by $GRAPHLUME_METRICS_SALT. It tells ledgers of several
// repositories apart without naming any of them.
func snapshotRepoID(projectName string) (string, error) {
	key := os.Getenv(metricsSaltEnv)
	if len(key) < minMetricsSaltBytes {
		return "", fmt.Errorf("%w: --repo-id needs %s set to a secret of at least %d bytes, the same on every machine whose snapshots are compared",
			errInvalidArgument, metricsSaltEnv, minMetricsSaltBytes)
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(projectName))
	return "hmac-sha256:" + hex.EncodeToString(mac.Sum(nil)[:8]), nil
}

// writeSnapshotLine writes line to path, appending when asked. The file is
// created owner-only, through an os.Root on its directory, so a symbolic link
// swapped in for the name cannot redirect the write. One write of one line
// with O_APPEND keeps concurrent appenders from interleaving.
func writeSnapshotLine(path string, line []byte, appendOut bool) error {
	dir, name := filepath.Split(filepath.Clean(path))
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("--out: %w", err)
	}
	defer func() { _ = root.Close() }()
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendOut {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	f, err := root.OpenFile(name, flags, 0o600)
	if err != nil {
		return fmt.Errorf("--out: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("--out: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("--out: %w", err)
	}
	return nil
}
```

5. At the end of `buildSnapshot`:

```go
	if opts.repoID {
		if snap.RepoID, err = snapshotRepoID(g.Config().ProjectName); err != nil {
			return snap, err
		}
	}
	if opts.timestamp {
		snap.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	}
```

6. In `RunE`, add after the `--hotspot-min-commits` check:

```go
			if opts.appendOut && opts.out == "" {
				return fmt.Errorf("%w: --append adds to the file --out names; name one", errInvalidArgument)
			}
```

Replace the output block after `buildSnapshot` with:

```go
			line, err := snapshotLine(snap)
			if err != nil {
				return err
			}
			if opts.out != "" {
				if err := writeSnapshotLine(opts.out, line, opts.appendOut); err != nil {
					return err
				}
				if !g.JSON {
					fmt.Fprintf(cmd.OutOrStdout(), "Wrote the snapshot to %s.\n", opts.out)
				}
			}
			if g.JSON && opts.out == "" {
				_, err = cmd.OutOrStdout().Write(line)
				return err
			}
			if opts.out == "" {
				renderSnapshot(cmd.OutOrStdout(), snap)
			}
			return nil
```

7. Register the flags:

```go
	cmd.Flags().BoolVar(&opts.timestamp, "timestamp", false, "add generated_at, the time of the run (the only field that depends on the clock)")
	cmd.Flags().BoolVar(&opts.repoID, "repo-id", false, "add repo_id, an HMAC of the project name keyed by $"+metricsSaltEnv)
	cmd.Flags().StringVar(&opts.out, "out", "", "write the JSON line to this file (created 0600) instead of standard output")
	cmd.Flags().BoolVar(&opts.appendOut, "append", false, "with --out, add the line to the end of the file: a ledger")
```

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshot`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/metrics.go internal/cli/metrics_test.go
git commit -m "Let metrics snapshot append to a ledger file, with an opt-in timestamp and keyed repo id"
```

---

## Task 11: Optional OpenTelemetry gauges (E9)

**Files:**
- Create: internal/observe/snapshot.go
- Create: internal/observe/snapshot_test.go
- Modify: internal/observe/redact.go:61-89 (keys), and after `CacheHit` (line 533) for the constructors
- Modify: internal/cli/metrics.go
- Test: internal/cli/metrics_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/metrics_test.go:

```go
// TestMetricsSnapshotOTelGauges: --otel stdout exports the same figures as
// gauges, with nothing of the repository in their labels. otlp without an
// endpoint, or an exporter that does not exist, is refused before anything is
// built.
func TestMetricsSnapshotOTelGauges(t *testing.T) {
	root := snapshotFixture(t)
	out, err := run(t, root, "metrics", "snapshot", "--otel", "stdout")
	if err != nil {
		t.Fatalf("--otel stdout: %v\n%s", err, out)
	}
	for _, want := range []string{"graphlume.snapshot.files", "graphlume.snapshot.edges", "graphlume.snapshot.hotspot_files", "forbid_edge"} {
		if !strings.Contains(out, want) {
			t.Errorf("the export lacks %q:\n%s", want, out)
		}
	}
	lower := strings.ToLower(out)
	for _, c := range snapshotCanaries {
		if strings.Contains(lower, strings.ToLower(c)) {
			t.Errorf("the export carries %q", c)
		}
	}
	if strings.Contains(out, root) {
		t.Error("the export carries the project path")
	}
	for _, bad := range [][]string{{"--otel", "carrier-pigeon"}, {"--otel", "otlp"}} {
		if out, err := run(t, root, append([]string{"metrics", "snapshot"}, bad...)...); err == nil {
			t.Errorf("%v was accepted:\n%s", bad, out)
		}
	}
}
```

Create internal/observe/snapshot_test.go:

```go
package observe

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// gaugeByLabel reads one gauge's points, keyed by the value of label ("" for
// an unlabelled gauge).
func gaugeByLabel(t *testing.T, got map[string]metricdata.Metrics, name string, label attribute.Key) map[string]int64 {
	t.Helper()
	m, ok := got[name]
	if !ok {
		t.Fatalf("no %s", name)
	}
	g, ok := m.Data.(metricdata.Gauge[int64])
	if !ok {
		t.Fatalf("%s is %T, want an int64 gauge", name, m.Data)
	}
	out := map[string]int64{}
	for _, dp := range g.DataPoints {
		v, _ := dp.Attributes.Value(label)
		out[v.AsString()] = dp.Value
	}
	return out
}

func TestRecordSnapshotExportsGauges(t *testing.T) {
	_, reader := enableForTest(t)
	err := RecordSnapshot(context.Background(), SnapshotGauges{
		Files: 3, Symbols: 7, EdgesByConfidence: map[string]int64{"exact": 2, "high": 1},
		CheckedFilesByLanguage: map[string]int64{"go": 2}, DeadCodeLikely: 1, DeadExports: 1,
		PolicyViolationsByRule: map[string]int64{"forbid_edge": 2}, ArchViolationsBySeverity: map[string]int64{"high": 1},
		History: true, BusFactorOneAreas: 1, HotspotFiles: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := collect(t, reader)
	if v := gaugeByLabel(t, got, "graphlume.snapshot.files", "")[""]; v != 3 {
		t.Errorf("files = %d", v)
	}
	if e := gaugeByLabel(t, got, "graphlume.snapshot.edges", AttrConfidence); e["exact"] != 2 || e["high"] != 1 {
		t.Errorf("edges = %v", e)
	}
	if p := gaugeByLabel(t, got, "graphlume.snapshot.policy_violations", AttrPolicyRule); p["forbid_edge"] != 2 {
		t.Errorf("policy = %v", p)
	}
	if a := gaugeByLabel(t, got, "graphlume.snapshot.architecture_violations", AttrSeverity); a["high"] != 1 {
		t.Errorf("architecture = %v", a)
	}
	if h := gaugeByLabel(t, got, "graphlume.snapshot.hotspot_files", "")[""]; h != 4 {
		t.Errorf("hotspot files = %d", h)
	}
}

// TestRecordSnapshotWithoutHistoryOmitsHistoryGauges: an unread history is
// absent, never a zero that reads as "no risk".
func TestRecordSnapshotWithoutHistoryOmitsHistoryGauges(t *testing.T) {
	_, reader := enableForTest(t)
	if err := RecordSnapshot(context.Background(), SnapshotGauges{Files: 1}); err != nil {
		t.Fatal(err)
	}
	got := collect(t, reader)
	for _, name := range []string{"graphlume.snapshot.bus_factor_one_areas", "graphlume.snapshot.hotspot_files"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s recorded without history", name)
		}
	}
}

func TestRecordSnapshotIsFreeWhenOff(t *testing.T) {
	Reset()
	if err := RecordSnapshot(context.Background(), SnapshotGauges{Files: 1}); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli ./internal/observe -run 'TestMetricsSnapshotOTelGauges|TestRecordSnapshot'`

Expected: cli FAIL with `unknown flag: --otel`. observe build FAIL with `undefined: RecordSnapshot`, `undefined: SnapshotGauges` and `undefined: AttrPolicyRule`.

- [ ] **Step 3: Implement.** In internal/observe/redact.go:

1. Add to the key constants:

```go
	AttrPolicyRule   = "graphlume.policy.rule"      // max_blast_radius, forbid_edge, ...
	AttrSeverity     = "graphlume.severity"         // high | medium | low
```

2. Add both to `registeredKeys`.

3. After `CacheHit`, add:

```go
// PolicyRule labels a policy rule TYPE ("forbid_edge", "acyclic_packages"):
// a word from GraphLume's list, never the name a repository gave its rule.
func PolicyRule(rule string) attribute.KeyValue {
	return attribute.String(AttrPolicyRule, normaliseToken(rule))
}

// Severity labels a severity: "high", "medium" or "low".
func Severity(s string) attribute.KeyValue {
	return attribute.String(AttrSeverity, normaliseToken(s))
}
```

Create internal/observe/snapshot.go:

```go
package observe

import (
	"context"
	"errors"
	"sort"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// SnapshotGauges is a metrics snapshot as numbers, for export as gauges.
// Every label is a word from a closed vocabulary (a confidence tier, a
// language id, a policy rule type, a severity) and goes through the
// constructors in redact.go.
type SnapshotGauges struct {
	Files, Symbols           int64
	EdgesByConfidence        map[string]int64
	CheckedFilesByLanguage   map[string]int64
	DeadCodeLikely           int64
	DeadExports              int64
	PolicyViolationsByRule   map[string]int64
	ArchViolationsBySeverity map[string]int64
	// History is false when no git history was read. The two history gauges
	// are then not recorded, rather than recorded as zero.
	History           bool
	BusFactorOneAreas int64
	HotspotFiles      int64
}

// RecordSnapshot records one snapshot as gauges on the active meter. It does
// nothing when telemetry is off. The values reach the exporter when the
// caller's shutdown function flushes.
func RecordSnapshot(ctx context.Context, s SnapshotGauges) error {
	p := active.Load()
	if p == nil {
		return nil
	}
	var errs []error
	gauge := func(name, unit, desc string) metric.Int64Gauge {
		g, err := p.meter.Int64Gauge(name, metric.WithUnit(unit), metric.WithDescription(desc))
		if err != nil {
			errs = append(errs, err)
		}
		return g
	}
	files := gauge("graphlume.snapshot.files", "{file}", "Files in the committed index.")
	symbols := gauge("graphlume.snapshot.symbols", "{symbol}", "Definitions in the committed index.")
	edges := gauge("graphlume.snapshot.edges", "{relationship}", "Relationships in the committed index, by confidence.")
	checked := gauge("graphlume.snapshot.compiler_checked_files", "{file}", "Files a compiler read, by language.")
	likely := gauge("graphlume.snapshot.dead_code_likely", "{symbol}", "Unreferenced definitions graded likely.")
	exports := gauge("graphlume.snapshot.dead_exports", "{symbol}", "Exported definitions with no caller in the index.")
	pol := gauge("graphlume.snapshot.policy_violations", "{violation}", "Policy violations, by rule type.")
	arch := gauge("graphlume.snapshot.architecture_violations", "{violation}", "Architecture violations, by severity.")
	var busOne, hot metric.Int64Gauge
	if s.History {
		busOne = gauge("graphlume.snapshot.bus_factor_one_areas", "{directory}", "Directories where one person made half the recent commits.")
		hot = gauge("graphlume.snapshot.hotspot_files", "{file}", "Code files changed in at least the threshold of recent commits.")
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	files.Record(ctx, s.Files)
	symbols.Record(ctx, s.Symbols)
	likely.Record(ctx, s.DeadCodeLikely)
	exports.Record(ctx, s.DeadExports)
	byLabel(ctx, edges, s.EdgesByConfidence, Confidence)
	byLabel(ctx, checked, s.CheckedFilesByLanguage, Language)
	byLabel(ctx, pol, s.PolicyViolationsByRule, PolicyRule)
	byLabel(ctx, arch, s.ArchViolationsBySeverity, Severity)
	if s.History {
		busOne.Record(ctx, s.BusFactorOneAreas)
		hot.Record(ctx, s.HotspotFiles)
	}
	return nil
}

// byLabel records one point per key, in key order, labelled by label.
func byLabel(ctx context.Context, g metric.Int64Gauge, values map[string]int64, label func(string) attribute.KeyValue) {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g.Record(ctx, values[k], metric.WithAttributes(label(k)))
	}
}
```

In internal/cli/metrics.go:

1. Add the imports `"errors"` (already present from Task 8) and `".../internal/observe"`.

2. Add the fields `otelExporter string` and `otelEndpoint string` to `snapshotOptions`.

3. Add:

```go
// gauges is the snapshot as the numbers observe exports.
func (snap metricsSnapshot) gauges() observe.SnapshotGauges {
	checked := map[string]int64{}
	for _, c := range snap.CompilerCoverage {
		checked[c.Language] = c.CheckedFiles
	}
	g := observe.SnapshotGauges{
		Files: snap.Index.Files, Symbols: snap.Index.Symbols, EdgesByConfidence: snap.Index.EdgesByConfidence,
		CheckedFilesByLanguage: checked, DeadCodeLikely: snap.DeadCode.Likely, DeadExports: snap.DeadCode.ExportedUnreferenced,
		PolicyViolationsByRule: snap.Policy.ViolationsByRule, ArchViolationsBySeverity: snap.Architecture.ViolationsBySeverity,
		History: snap.History.Available,
	}
	if snap.History.Available {
		g.BusFactorOneAreas = int64(snap.History.BusFactor.AreasBusFactorOne)
		g.HotspotFiles = int64(snap.History.Hotspots.HotspotFiles)
	}
	return g
}

// exportSnapshot sends the snapshot's gauges to the exporter --otel names.
// otlp is the only exporter that uses the network, and only with
// --otel-endpoint. A build with -tags graphlume_nootlp refuses it.
func exportSnapshot(ctx context.Context, cmd *cobra.Command, g *Global, opts snapshotOptions, snap metricsSnapshot) error {
	exp, err := observe.ParseExporter(opts.otelExporter)
	if err != nil {
		return fmt.Errorf("%w: --otel: %w", errInvalidArgument, err)
	}
	shutdown, err := observe.Init(ctx, observe.TelemetryOptions{
		Exporter: exp, Endpoint: opts.otelEndpoint, ServiceVersion: Version,
		Writer: cmd.ErrOrStderr(), Logger: g.Log(),
	})
	if err != nil {
		return fmt.Errorf("--otel: %w", err)
	}
	if err := errors.Join(observe.RecordSnapshot(ctx, snap.gauges()), shutdown(ctx)); err != nil {
		return fmt.Errorf("--otel: %w", err)
	}
	return nil
}
```

4. In `RunE`, validate the exporter before opening the index, so a bad value fails fast:

```go
			if _, err := observe.ParseExporter(opts.otelExporter); err != nil {
				return fmt.Errorf("%w: --otel: %w", errInvalidArgument, err)
			}
```

After `buildSnapshot` and before writing the line:

```go
			if opts.otelExporter != "" {
				if err := exportSnapshot(ctx, cmd, g, opts, snap); err != nil {
					return err
				}
			}
```

5. Register the flags:

```go
	cmd.Flags().StringVar(&opts.otelExporter, "otel", "", "also export the figures as OpenTelemetry gauges: stdout or otlp")
	cmd.Flags().StringVar(&opts.otelEndpoint, "otel-endpoint", "", "with --otel otlp, the collector (host:port or URL); nothing is sent without it")
```

`--otel otlp` with no endpoint fails inside `observe.Init` (`errNoEndpoint`, or `errNoOTLP` in a nootlp build) before any exporter is built.

- [ ] **Step 4: Run them and see them pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/observe ./internal/cli -run 'TestRecordSnapshot|TestMetricsSnapshot|TestAllSpecMetricsRecord|TestDefaultIsOff'`

Expected: PASS. The redaction guard runs in strict mode under `go test`, so a label that is not a token panics.

- [ ] **Step 5: Commit**

```bash
git add internal/observe/snapshot.go internal/observe/snapshot_test.go internal/observe/redact.go internal/cli/metrics.go internal/cli/metrics_test.go
git commit -m "Export the metrics snapshot as OpenTelemetry gauges on request"
```

---

## Task 12: User-facing docs and help

**Files:**
- Modify: internal/cli/metrics.go (`newMetricsCmd` and `newMetricsSnapshotCmd` Long)
- Modify: docs/CLI.md:3461-3565 (`stats`), and the `metrics snapshot` section added in Task 7
- Modify: docs/guides/protocols.md:240-262 (audit fields table and paragraph)
- Modify: docs/security.md:377-395
- Modify: docs/reference/cli.md (regenerated)
- Test: internal/cli/metrics_test.go

- [ ] **Step 1: Write the failing test.** Append to internal/cli/metrics_test.go:

```go
// TestMetricsSnapshotHelpStatesItsLimits: the help says what is and is not in
// a snapshot, how a ledger is kept, and when anything leaves the machine.
func TestMetricsSnapshotHelpStatesItsLimits(t *testing.T) {
	out, err := run(t, t.TempDir(), "metrics", "snapshot", "--help")
	if err != nil {
		t.Fatal(err)
	}
	text := flat(out)
	for _, want := range []string{
		"never names", "not_evaluated", "--out metrics.jsonl --append", "--timestamp adds generated_at",
		"$GRAPHLUME_METRICS_SALT", "Nothing is sent anywhere unless --otel otlp", "graphlume_nootlp",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the help does not say %q:\n%s", want, out)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run TestMetricsSnapshotHelpStatesItsLimits`

Expected: FAIL with `the help does not say "not_evaluated"`, and the same for each item after it.

- [ ] **Step 3: Implement.**

Give `newMetricsCmd` a `Long`: `"Figures about the index that hold no code, no path and no name, for charting over time. See 'graphlume metrics snapshot --help'."`

Replace `newMetricsSnapshotCmd`'s `Long` with:

```
Reduces the committed index to one line of aggregate JSON: counts, never
names. Appended on every CI run, the file is a trend ledger of dead exports,
policy violations and compiler coverage that holds no code, no path and no
person's name.

  graphlume metrics snapshot
  graphlume metrics snapshot --json
  graphlume metrics snapshot --json --timestamp --out metrics.jsonl --append

A snapshot holds (schema_version 1; readers ignore keys they do not know):

  index              files, definitions, relationships (and how many are
                     exact, high, medium and low), parse failures
  compiler_coverage  per language: files, files a compiler read, exact edges
  dead_code          likely and possible, as 'graphlume dead-code --all'
                     counts them, and exported definitions with no caller
  policy             violations per rule type. Rules that judge a change
                     (max_blast_radius, no_new_cycles) or read other
                     repositories (contracts) are listed under not_evaluated,
                     never counted as passing
  architecture       violations per severity, data-path violations
  history            from local git only: areas where one person made half the
                     recent commits, and code files changed in at least
                     --hotspot-min-commits of the last 500 commits; absent
                     outside a git repository
  git_revision       the commit the index was built from

Rule names, rule ids, paths, identifiers and authors are never written; rule
types, severities and languages are GraphLume's own words. The same index read
by the same build gives the same bytes. --timestamp adds generated_at, the one
field that depends on the clock.

--repo-id adds repo_id, an HMAC-SHA256 of the project name keyed by
$GRAPHLUME_METRICS_SALT (at least 16 bytes), so ledgers of several repositories
can be told apart without naming them. Use the same secret wherever ledgers are
compared.

--otel stdout|otlp also exports the figures as OpenTelemetry gauges
(graphlume.snapshot.*). Nothing is sent anywhere unless --otel otlp and
--otel-endpoint are both given; a build made with -tags graphlume_nootlp
refuses otlp.
```

docs/CLI.md: replace the placeholder `### \`metrics snapshot\`` section from Task 7 with a full section. It holds:
1. the help text above, as prose;
2. a flags table (`--json`, `--out FILE`, `--append`, `--timestamp`, `--repo-id`, `--hotspot-min-commits N`, `--otel stdout|otlp`, `--otel-endpoint`);
3. one real example line: run `graphlume index && graphlume resolve && graphlume metrics snapshot --json` at the branch head of this repository, and paste its output verbatim in a fenced block under the heading "Example";
4. a paragraph: "`complexity` appears only in builds that measure complexity (WS-E6). A reader must not treat its absence as zero breaches.";
5. this CI ledger example:

````markdown
#### Keeping a ledger in CI

```yaml
- name: Index
  run: graphlume index && graphlume resolve
- name: Restore the ledger
  uses: actions/download-artifact@v4
  with: { name: graphlume-metrics, path: metrics }
  continue-on-error: true    # the first run has no ledger yet
- name: Append today's snapshot
  run: graphlume metrics snapshot --json --timestamp --out metrics/graphlume.jsonl --append
  env:
    GRAPHLUME_METRICS_SALT: ${{ secrets.GRAPHLUME_METRICS_SALT }}   # only with --repo-id
- name: Keep the ledger
  uses: actions/upload-artifact@v4
  with: { name: graphlume-metrics, path: metrics/graphlume.jsonl, overwrite: true }
```

Each run adds one line. `jq -s 'map({at: .generated_at, dead: .dead_code.exported_unreferenced})' metrics/graphlume.jsonl`
turns it into a series. `--append` writes the line in one `O_APPEND` write, so
two jobs appending to one file on one machine do not interleave.
````

docs/CLI.md `stats` section (3461-3565):
- The `--purge-args` row: "rewrite the log without the call arguments that versions before 1.0.1 recorded, and the tool and argument names a client invented that versions before 1.1.0 kept; hashes use your audit salt, so they compare with your live logs. Stop servers writing to the log first."
- The paragraph at 3485-3490: append "Only calls with a session id are counted in sessions and streaks. Calls without one (stdio before 1.1.0) are in every total, and the summary says how many there are."
- The bullet "**Only numbers, tool names and transports are printed.**" (3555): change it to "Only numbers, the tool names GraphLume declares, and transports are printed. A name a client invented is counted under `(unknown)`, and a log that still holds one says so."

docs/guides/protocols.md:
- `tool` row (250): "The tool that was called, when GraphLume declares it; any other name is `(unknown)`".
- New row `tool_hash`: "8 hex digits of the salted SHA-256 of an undeclared tool name, so repeated probes of one name can be spotted without recording it".
- `arg_shape` row: replace "A name that is not an identifier is recorded as `(invalid)`" with "Only the names the tool's input schema declares".
- New row `unknown_args`, `unknown_arg_hash`: "How many top-level argument names the tool does not declare, and a salted hash of them. The names are never written".
- New row `session`: "The session: the transport's id over HTTP, and `stdio-<pid>-<start>` on stdio from 1.1.0. Absent from stdio events written before 1.1.0, which `stats` counts as calls with no session id". Keep the wording of the stdio identity identical to whatever Lane A's docs say: it is Lane A's scheme.
- Paragraph after the table: add "nor any tool or argument name a client chose".

docs/security.md:377-395: rename the section to "The audit log records no arguments and no invented names". Replace "(each top-level name, its JSON type and its size; a name that is not an identifier is written as `(invalid)`)" with "(each top-level name the tool declares, its JSON type and its size; any other name only as a count and a salted hash)". Add: "A tool name GraphLume does not declare is written as `(unknown)` and a salted hash." Extend the last paragraph: "Logs written before 1.1.0 may hold invented tool or argument names; `graphlume stats` says so, prints them under `(unknown)`, and `--purge-args` replaces them in the file."

Then run `sh scripts/sync-cli-reference.sh`. Finally, look for any other sentence the change made wrong: `grep -rn "(invalid)\|not a tool name\|arg_shape" README.md docs/ internal/cli/*.go | grep -v _test`. Fix each remaining hit so it says what Tasks 1–5 now do.

- [ ] **Step 4: Run it and see it pass**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1 ./internal/cli -run 'TestMetricsSnapshotHelpStatesItsLimits|TestEveryCommandIsDocumented|TestStats|Docs'`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/metrics.go internal/cli/metrics_test.go docs/CLI.md docs/reference/cli.md docs/guides/protocols.md docs/security.md
git commit -m "Document the audit log's declared-name rule, stats sessions and metrics snapshot"
```

---

## Task 13: CHANGELOG

**Files:**
- Modify: CHANGELOG.md:8 (`## [Unreleased]`, after the `### Semantic search (opt-in)` block)

- [ ] **Step 1: Write the failing check.** CHANGELOG has no test. The check is a grep that must fail first:

`grep -n "metrics snapshot" CHANGELOG.md`

- [ ] **Step 2: Run it and see it fail**

Expected: no output, exit status 1.

- [ ] **Step 3: Implement.** Add under `## [Unreleased]`:

```markdown
### Audit privacy and metrics snapshot
- The audit log writes only names GraphLume declares. An argument name a tool's input schema does not declare is recorded as a count and a salted hash (`unknown_args`, `unknown_arg_hash`), and an undeclared tool name as `(unknown)` with `tool_hash`. Before this, a client could put a credential in an argument name or a tool name and have it written as sent.
- `graphlume stats` counts undeclared names under `(unknown)` in every table and export, and says when a log still holds them. `stats --purge-args` replaces them in old logs with the same hashes a current server writes, using your audit salt, and drops keys that match a known field only when case is ignored.
- `stats` counts sessions and failure streaks over the same calls: a call with no session id is in every total, in no session and in no streak, and the summary says how many such calls there are. With stdio session ids from 1.1.0 on, a stdio session is counted as one.
- `graphlume metrics snapshot` prints one line of aggregate, code-free JSON about the committed index: index size and confidence tiers, compiler coverage, dead code and exported definitions with no caller, policy violations per rule type, architecture violations per severity, bus-factor-one areas and hotspot files from local git history, and the indexed commit. `--out FILE --append` keeps a CI ledger, `--timestamp` adds the one clock field, `--repo-id` adds an HMAC keyed by `GRAPHLUME_METRICS_SALT`, and `--otel stdout|otlp` exports the same figures as OpenTelemetry gauges (nothing is sent without `--otel-endpoint`).
```

- [ ] **Step 4: Run it and see it pass**

Run: `grep -n "metrics snapshot" CHANGELOG.md`

Expected: one line, under `## [Unreleased]`.

- [ ] **Step 5: Commit**

```bash
git add CHANGELOG.md
git commit -m "Changelog: audit privacy and metrics snapshot"
```

---

## Task 14: Verification

**Files:** none changed. Every command must pass as written; a failure is fixed at its root in the task that owns it.

- [ ] **Step 1: Race tests on every touched package**

```bash
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 \
  ./internal/mcp ./internal/cli ./internal/registry ./internal/observe ./tests/architecture ./tests/integration
```

Expected: `ok` for each. `tests/architecture` re-checks that internal/mcp reaches no download path now that it imports internal/store and jsonschema-go.

- [ ] **Step 2: Windows vet and test compile**

```bash
for p in ./internal/mcp ./internal/cli ./internal/registry ./internal/observe; do
  GOOS=windows GOPROXY=off GOFLAGS=-mod=mod go vet "$p" && \
  GOOS=windows GOPROXY=off GOFLAGS=-mod=mod go test -c -o /dev/null "$p" || exit 1
done
```

Expected: no output, exit 0.

- [ ] **Step 3: Format, vet, lint, module tidiness**

```bash
test -z "$(gofmt -l internal cmd tests)"
GOPROXY=off GOFLAGS=-mod=mod go vet ./...
golangci-lint run ./internal/mcp/... ./internal/cli/... ./internal/registry/... ./internal/observe/...
GOPROXY=off go mod tidy && git diff --exit-code go.mod go.sum
```

Expected: all exit 0, with no `//nolint` added anywhere: `git diff main -- '*.go' | grep -c '^+.*//nolint'` prints `0`.

- [ ] **Step 4: The nootlp build**

```bash
GOPROXY=off GOFLAGS=-mod=mod go build -tags graphlume_nootlp -o $SCRATCH/bin/graphlume-ws6-nootlp ./cmd/graphlume
GOPROXY=off GOFLAGS=-mod=mod go vet -tags graphlume_nootlp ./internal/observe ./internal/cli
```

Expected: both exit 0.

- [ ] **Step 5: Fuzz the two new readers of untrusted files**

```bash
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz FuzzSummarizeAuditNamesOnlyDeclaredTools -fuzztime 60s ./internal/mcp
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz FuzzPurgeAuditLogKeepsOnlyDeclaredNames -fuzztime 60s ./internal/mcp
```

Expected: PASS, no new corpus failures.

- [ ] **Step 6: End to end with the built binary, re-running the original failing cases**

```bash
GOPROXY=off GOFLAGS=-mod=mod go build -o $SCRATCH/bin/graphlume-ws6 ./cmd/graphlume
B=$SCRATCH/bin/graphlume-ws6; V=$SCRATCH/verify/plan-ws6; mkdir -p $V
cp -R $SCRATCH/verify/mine/repo $V/proj && rm -f $V/audit.jsonl
export GRAPHLUME_CONFIG_HOME=$V/cfg
(cd $V/proj && $B index && $B resolve)
python3 -I $SCRATCH/verify/sec/tools/mcpdrive.py "$B" $V/proj $V/audit.jsonl
```

Then check each original case:

| # | Original case | Command | Expected |
|---|---|---|---|
| 1 | secret in an argument value | `grep -c AKIAFAKESECRET123 $V/audit.jsonl` | `0` |
| 2 | file path in an argument | `grep -c -e /Users/someone -e internal/api/api.go $V/audit.jsonl` | `0` |
| 3 | secret in an argument KEY | `grep -c '"unknown_args":1' $V/audit.jsonl` | `4`: callers' `file`, outline's `note`, the secret key, and the `q` of the driver's one invented tool |
| 4 | secret in the TOOL NAME | `grep -c '"tool":"(unknown)"' $V/audit.jsonl` | `1`, with `tool_hash` |
| 5 | stats sessions vs streaks | `$B stats $V/audit.jsonl` | `Sessions: 1.` (Lane A) and a streak count; no line says a streak happened in a session that is not counted |
| 6 | stats/export clean | `$B stats --export csv $V/audit.jsonl; $B stats --export json $V/audit.jsonl; $B stats $V/audit.jsonl \| grep -c AKIA` | no `AKIA`, no `ghp_` |
| 7 | legacy log purge | `cp $SCRATCH/verify/sec/legacy.jsonl $V/legacy.jsonl && $B stats --purge-args $V/legacy.jsonl && grep -c -e '"arguments' -e AKIA $V/legacy.jsonl` | `0` |
| 8 | pre-1.1.0 log with undeclared names | `cp $SCRATCH/verify/sec/audit.jsonl $V/old.jsonl && $B stats $V/old.jsonl \| grep -c "does not declare"` then `$B stats --purge-args $V/old.jsonl && grep -c AKIAFAKESECRET123 $V/old.jsonl` | `1`, then `0` |
| 9 | metrics snapshot privacy | `(cd $V/proj && $B metrics snapshot --json \| tee $V/snap.json)`, then `grep -c -e / -e "$V" -e '@' $V/snap.json` | one line; `0` |
| 10 | determinism | `(cd $V/proj && $B metrics snapshot --json) \| cmp - $V/snap.json` | exit 0 |
| 11 | nootlp refuses otlp | `(cd $V/proj && $SCRATCH/bin/graphlume-ws6-nootlp metrics snapshot --otel otlp --otel-endpoint 127.0.0.1:4318); echo $?` | message naming `graphlume_nootlp`; `1` |

- [ ] **Step 7: Performance**

1. `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -bench 'BenchmarkAuditRecordDeclaredCall|BenchmarkBuildDeclaredVocabulary|BenchmarkSummarizeAudit' -count 6 ./internal/mcp`. Budgets:
   - `Record` under 10 µs/op;
   - vocabulary build under 500 ms/op (paid once per process);
   - `SummarizeAudit` within +10% of `$SCRATCH/ws6-summary-before.txt`.
2. The snapshot, on this repository's own index (`graphlume index && graphlume resolve` at the branch head):
   - time `graphlume metrics snapshot --json` against the sum of `dead-code --all --json`, `dead-code --include-exported --json`, `hotspots --json`, `bus-factor --json` and `arch --json` run one after another, each with `/usr/bin/time -p`;
   - budget: the snapshot within 1.25x of that sum, and under 30 s absolute;
   - the `stats` hot path is covered by item 1.

- [ ] **Step 8: No forbidden additions**

```bash
git diff main -- '*.go' | grep -E '^\+.*(t\.Skip|//nolint|TODO|//go:build)' ; test $? -eq 1
```

Expected: no matches.

---

## Self-review

- **Spec coverage.**
  - WS6-D1: Task 1 (Record), Task 4 (purge), Task 6 (E2E).
  - WS6-D2: Task 2 (Record), Task 3 (stats display and note), Task 4 (purge), Task 6.
  - WS6-D3: Task 5 (consistency), Task 6 (with Lane A, declared as a hard dependency).
  - E9:
    - command and index counts, compiler coverage, revision, privacy, keys and determinism: Task 7;
    - dead code, policy and architecture: Task 8;
    - bus factor and hotspots: Task 9;
    - `--out`, `--append`, `--timestamp` and `--repo-id`: Task 10;
    - OTel and nootlp: Task 11 and Task 14 step 4;
    - complexity slot gated by presence: `TestMetricsSnapshotKeys` plus the docs in Task 12;
    - CI ledger example: Task 12.
  - Docs: Task 12. CHANGELOG: Task 13. Enterprise bar: Task 14 (race, Windows vet and compile, gofmt, vet, golangci-lint, fuzz, E2E table, perf).
- **Every first test reproduces the defect or gap at 90d7c8f.**
  - Tasks 1–5 use raw-map or CLI assertions, so they compile at 90d7c8f and fail on the leak or the inconsistency.
  - Task 6 is the E2E port, with a mutation check that restores the original behaviour.
  - Tasks 7–11 fail because the command, flag, section or recorder is missing.
  - Task 12 fails on the help text; Task 13 on a grep.
- **No placeholders.** Every code step shows the code. Docs steps name the exact sentences replaced and the text added. The `metrics snapshot` placeholder heading in Task 7 is deliberate: it keeps `TestEveryCommandIsDocumented` green, and Task 12 replaces it.
- **Type and name consistency.**
  - Names introduced in Task 1 and used later: `auditVocabulary`, `declaredVocabulary`, `buildDeclaredVocabulary`, `inputArgNames`, `auditNameHash`, `auditMoreArgs`.
  - Names introduced in Task 2 and used later: `auditUnknownTool`, `ToolHash`.
  - Later additions: `summarizeAudit` and `UndeclaredNameEvents` (Task 3); `purgeAuditLog`, `scrubEventNames`, `dropMisspelledKeys`, `auditEventKeys` and `AuditPurgeReport.Scrubbed` (Task 4); `UnsessionedCalls` (Task 5).
  - CLI: `metricsSnapshot`, `snapshotOptions` (grown in Tasks 9, 10, 11), `buildSnapshot(ctx, g, s, opts)` (signature fixed in Task 9 and kept after), `metricsSaltEnv`.
  - observe: `SnapshotGauges`, `RecordSnapshot`, `AttrPolicyRule`, `AttrSeverity`, `PolicyRule`, `Severity`.
  - Existing names used as they appear at 90d7c8f: `newFullServer`, `withAudit`, `withProfile`, `callTool`, `NewInvoker`, `Invoker.Tools`, `ConditionalTools`, `openQuery`, `openHistory`, `knowledgeHistory`, `hotspotHistory`, `bindsReferences`, `loadAuditSalt`, `queryFixture`, `isolate`, `run`, `flat`, `readFileT`, `lockedBuf`, `enableForTest`, `collect`, `newTestRegistry`, `writeContent`, `edgeSpec`, `fileSpec`, `classFile`.
- **Hard rules.**
  - No `t.Skip`, retries, build tags, `//nolint` or lint exclusions are added (Task 14 step 8 checks).
  - The `go:build` tag already exists in observe and is only exercised.
  - Existing assertions changed in Tasks 1–4 assert the stricter behaviour with equal or greater strength. The bounds test keeps its tool-row bound by declaring its 2,000 names.
- **Invariants.**
  - No confidence is produced or relabelled; edges are counted as stored.
  - No composite score: hotspots are raw factors and a threshold count.
  - No migration: everything is computed on demand.
  - No network at index, verify or scan time; OTLP needs two explicit flags.
  - `.graphlume.yml` only feeds the policy and architecture the commands already read, and none of its free text is written to a snapshot.
  - Commit messages carry no AI attribution.
