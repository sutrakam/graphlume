# W5: Stable Symbol Identity and Sound Bounded Invalidation — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An incremental pass keeps the ids of symbols whose identity did not change, so a body edit re-resolves exactly one file. Selection then narrows by per-file summary hashes, per-scope candidate counts, per-language locality and per-family fact hashes, without ever breaking `incremental == full`.

**Architecture:**
- **Engine flag.** Everything that changes which files are selected or how a file is replaced runs only under `index.incremental_engine: v2`. The default stays `v1` (today's code, byte for byte) for one release (README M18). `graphlume doctor --engine` runs both engines on copies of the real index and reports any difference.
- **Identity layer (registry).**
  - `symbols.stable_key` is a SCIP-descriptor-style key: path, owner chain from range containment, kind, name, and an ordinal ordered by (`SymbolSignature.Key()`, start). The signature is not part of identity (F6).
  - Under v2, `ReplaceFile` keeps the file row and every matched symbol row, and updates them in place. It uses a two-pass match: exact signature first, then 1:1 leftovers.
- **Selection layer (pipeline).** Under v2, `reresolveIncremental` adds, in order:
  - the `summary_hash` early cutoff;
  - the per-scope crossing of `MaxCandidates`;
  - locality per language family, from a stored `file_import_targets` table;
  - fact-family hashes that drive scoped binders, run once per pass (M10);
  - a durable tier that takes the coarse path.
- **Resolver fix.** Names whose candidate list was cut at the 1,000-row window get their per-scope candidates read past the window (M9). This is a full-build bug, so it is unconditional.
- **Read path.** A measure-first decision gate; the per-process adjacency cache is built only if that gate says so. The mmap CSR is out of scope.

**Tech Stack:**
- Go 1.26 (toolchain go1.26.11), pure Go, `CGO_ENABLED=0`.
- `modernc.org/sqlite`: v1.56.0 today, or whatever W2 pins. Uses JSON1 (`json_each`, `json_extract`) and partial indexes, all present in the bundled SQLite 3.4x.
- No new dependencies (README M19).

**Source of truth:**
- `docs/rfc-review/README.md`: §3 disputes rows 1-2, §4 items 1-7, M1, M5, M6, M8, M9, M10, M15.
- `docs/rfc-review/solutions.md`: §2.2 rows Layer A/C, stable identity, CoW overlay, RAM snapshot; F6, F9.
- `docs/rfc-review/research/invalidation-readpath.md`: items 1-4.
- `docs/superpowers/plans/2026-12-02-hardening-master.md`: gates, D3.

**Line numbers** were read on branch `dev` on 2026-12-02, **including the uncommitted scaling work** (`resolvebacklog.go`, `incremental_slices.go`, and edits to `incremental.go` and `reresolve.go`). The master plan's pre-flight D1 decides whether that work is committed. If lines drift, find the quoted code by content.

---

**Verified on a scratch copy of `dev` (2026-12-02).** I applied the code of Tasks 1, 2, 3 (pipeline part), 4, 5, 6 and 7 exactly as written below. `go build ./...`, `go vet` and `go test ./internal/registry/... ./internal/store/... ./internal/pipeline/...` pass, including:
- `TestIncrementalEquivalenceV2` over every existing equivalence case and every signature-flag case;
- the v2 twin of the pinned test asserting 1.

Tasks 8-21 were written against the code as read but **not** compiled. Their briefs say where to check a name against the code before relying on it.

---

## Corrections to the review (verified in code on 2026-12-02)

1. **`SymbolSignature` omits five resolver-read flags, not two.**
   - `registry.SymbolIndexEntry` carries `Private, Trait, Singleton, Conditional, RefImpl` (`internal/registry/references.go:421-435`). The resolver reads every one of them:
     - `Private`: `infer/resolver.go:2294-2297`, `infer/inherited.go:595`;
     - `Trait`: `inherited.go:856`;
     - `Singleton`: `infer/shaped.go:262, 839, 853`;
     - `Conditional`: `shaped.go:234`, `infer/rustcfg.go:46`;
     - `RefImpl`: `rustcfg.go:50`.
   - `SymbolSignature` (`internal/registry/reresolve.go:36-43`) has none of them. Task 1 adds all five.
2. **M8 is a live equivalence bug today, in one direction.**
   - I ran a scratch copy of the equivalence harness. Removing C `static` from `int util` leaves `main.c`'s call unresolved: 0 edges where a full index has 1.
   - The opposite direction (adding `static` or `private`) passes today only because `ReplaceFile` gives every symbol a new id, which forces rule 2. With stable ids that direction would break too. Task 1 must therefore land before Task 6.
3. **`ReplaceFile` re-creates the file row, not just its symbols.**
   - `deleteFileRows` ends with `DELETE FROM files` (`internal/registry/replace.go:328-331`), and the new row gets a new id (`replace.go:167-178`).
   - Ten per-file tables are cleared only by that cascade. The writers that refill them after a replace are insert-only and rely on it:
     - `ReplaceFileReferences` (`references.go:110-150`);
     - `ReplaceFileAnalysis` (`dataaccess.go:463`);
     - `ReplaceFileCalls`, `ReplaceFileInfra`, `AddGeneratedFrom`, `AddSchemaColumns`.
   - Stable symbol ids therefore also need a stable file id plus explicit clears of those tables. A schema guard test pins the list (Task 6).
4. **"Diff-apply the file's own edges so compiler rows survive" is sound only for Go.**
   - `CheckGoTypes` re-judges every Go file and retracts what it no longer proves (`internal/pipeline/gotypes.go:38-45`).
   - For SCIP, a changed file's document is stale, and `RestoreCompilerProof` deliberately ignores everything in it except definitions (`compilerrestore.go:41-46`). Keeping that file's SCIP rows would diverge from a full index.
   - Task 8 keeps only Go compiler rows, and only on unchanged lines.
5. **M9 is narrower than stated.**
   - The guided second look (`internal/resolve/infer/guided.go:14-49, 139-198`) already reads past the window for references the first pass left **ambiguous**: same file, same directory, import targets and receiver-type files.
   - The live gap is in `pickCapped` (`resolver.go:1114-1180`). Its same-file, conftest, receiver-file and subproject narrowing runs over the **windowed** list, and when that narrowing yields at most 8 candidates the first pass **binds**. No retry happens, and the binding can be wrong. Task 12 fixes that path.
6. **There is no owner or parent field on `model.Symbol`** (`pkg/model/model.go:219-291`).
   - "Owner chain from extractor containment" has to be derived from the definition ranges the extractor writes: the innermost other definition whose range strictly contains this one.
   - Task 4 implements it, in a way that does not depend on the language.
7. **A SCIP definition carries no owner chain of ours**, so a `stable_key` cannot be computed from a SCIP document.
   - The join can change only where a line shift breaks it: a **stale** document in restore mode.
   - Task 9 records the SCIP symbol → (`path`, `stable_key`) mapping when a document is fresh (the line join is valid then), and uses it for stale documents.
8. **The run-wide binders read every row of their table** (for example `BindTableAccesses`, `internal/registry/dataaccess.go:84-135`).
   - "Scoped binders" need a file-id filter on the binder itself, not only a skip flag. Task 16 adds it.
9. **The pinned test stays at 2 under v1.**
   - `TestIncrementalReResolvesOnlyWhatChanged` (`internal/pipeline/reresolve_equivalence_test.go:433-447`) keeps asserting 2 while v1 is the default.
   - Task 7 adds the v2 twin, which asserts 1. The v1 assertion is dropped when v1 is removed (after one release, outside this plan).
10. **Migration numbers collide.** W2, W3 and W4 also add migrations. Every migration here is named `NNNN_<name>.sql`, where NNNN is the next free number **at execution time**. `store.LoadMigrations` refuses duplicates (`internal/store/migrate.go:78-80`).
11. **"Locality per language family" is unsound for names at or under the cap.**
    - The resolver does not filter candidates by import visibility. `TypesNeedImport` (`internal/resolve/infer/language.go:385-392`) only changes how a type lookup ranks a same-directory type. The repository-wide tiers ("unique name", "only member") and the arity and receiver tiers bind across files that do not import each other.
    - So any file naming a changed name with ≤ 8 definitions can change outcome, whatever it imports.
    - Locality holds only above the cap, where `pickCapped`'s scopes are the visibility. Task 11 implements that regime. Task 13 records the resolver's own import targets, and Task 14 uses them to make Task 11's import scope exact. Task 14 also adds the regression case that keeps names under the cap wide.
12. **M9 is a live full-index bug** (verified on a scratch copy). A Python test file's own `helper`, cut by the 1,000-row window, loses to `conftest.py`'s at `high`; with 900 rows it wins. See Task 12.

---

## Dependencies on other workstreams

| Needed from | What | Used by |
|---|---|---|
| Maintainer **D3** | Un-park `SymbolSignature` Private/Trait (master plan §5) | Task 1 (and so all of W5) |
| **W0** equivalence oracle | Digest over edges, reference outcomes and side tables, with `Root` set; history replay on ≥ 3 repos | Merge gate of every task that changes behaviour: Tasks 6-18 |
| **W0** mutation fuzz | Edit classes: body, rename, param count, `private`/`static`, supertype, import, sibling same-name (8→9, 9→8), project marker | Gate of Tasks 7, 10, 11, 14, 16, 17 |
| **W0** selection-superset check | `Changed(full) ⊆ Selected(incremental)` | Gate of Tasks 10, 11, 14, 16, 17 |
| **W0** `doctor --baseline` / handler timings | Per-tool p50 and p99 | Task 20 |
| **W2** single-transaction `ApplyFile` | One transaction per file for every per-file write | Tasks 8 and 10: their writes move inside `ApplyFile` when it lands. Until then they live in `ReplaceFile`'s transaction, which is where `ApplyFile` starts. |
| **W3 C6** | Go types scope (dirty packages + reverse importers + interface-intersecting packages), with a file list on `GoTypesOptions` | Task 18 |

Every task's own tests use the existing harness (`internal/pipeline/incremental_test.go:16-91`, `reresolve_equivalence_test.go`), so each task can be built and tested before W0 lands. **Merging** a behaviour-changing task waits for the W0 gates named in its brief (master plan hard gate 1).

## Task order

```
T1 ─ T2
T3 (flag)
T12 (M9, full-index fix, no W5 dependency; lands before T11)
T4 ─ T5 ─┬─ T9 (SCIP key join; repairs v1 too)
         └─ T6 ─┬─ T13 (import targets)
                └─ T7 ─┬─ T8 (Go compiler edges; relocate into W2 ApplyFile)
                       ├─ T10 ─ T11 (needs T12) ─┬─ T14 (needs T13)
                       │                         └─ T17
                       ├─ T15 ─ T16 (needs T10)
                       ├─ T18 (needs W3 C6 and T8)
                       └─ T19 (doctor --engine; re-run after each later task)
T20 (decision gate, needs W0 timings) ─ T21 (only if T20 says BUILD)
```

Tasks that touch the same file run in sequence, never in parallel:
- `internal/pipeline/incremental.go`: T3, T7, T8, T10, T15, T16, T17, T18, T19;
- `internal/pipeline/reresolve.go`: T1, T7, T10, T11, T15, T16, T19;
- `internal/registry/replace.go` and `replace_inplace.go`: T5, T6, T8, T10, T13.

---

## File map

| File | Create/Modify | Task(s) | Responsibility |
|---|---|---|---|
| `internal/registry/reresolve.go` | M | 1, 10 | `SymbolSignature` complete; `SignatureOf`; `SnapshotFile` reads flags and hashes |
| `internal/pipeline/reresolve.go` | M | 1, 7, 10, 11, 14, 15, 17 | `noteWritten`; v2 selection |
| `internal/pipeline/identity_equivalence_test.go` | C | 1, 3, 7 | M8 cases; engine-parametrised equivalence |
| `internal/registry/signature_complete_test.go` | C | 2 | reflection completeness |
| `internal/config/config.go`, `internal/config/engine_test.go` | M/C | 3 | `index.incremental_engine` |
| `internal/pipeline/engine.go` | C | 3 | `Engine` type |
| `internal/pipeline/incremental.go` | M | 3, 7, 15, 16, 18, 19 | thread the engine; v2 path |
| `internal/cli/index.go`, `internal/cli/editrefresh.go` | M | 3 | pass the engine |
| `internal/registry/stablekey.go`, `stablekey_test.go` | C | 4 | key and match |
| `internal/store/migrations/NNNN_stable_identity.sql` | C | 5 | `stable_key`, partial UNIQUE, UPDATE triggers |
| `internal/registry/writer.go`, `internal/pipeline/sink.go` | M | 5, 10 | write `stable_key` and hashes on the full path |
| `internal/registry/stablekey_store.go`, `stablekey_store_test.go` | C | 5, 6 | load stored symbols; backfill |
| `internal/registry/replace.go` | M | 5, 6, 10 | option, dispatch, key on the v1 path |
| `internal/registry/replace_inplace.go`, `replace_inplace_test.go` | C | 6, 8, 10 | the in-place replace |
| `internal/registry/linemap.go`, `linemap_test.go` | C | 8 | unchanged-line map |
| `internal/store/migrations/NNNN_scip_symbol_keys.sql` | C | 9 | SCIP key table |
| `internal/registry/scipkeys.go`, `scipkeys_test.go` | C | 9 | record and look up |
| `internal/resolve/scipimport/import.go`, `stablekey_join_test.go` | M/C | 9 | join stale documents by key |
| `internal/store/migrations/NNNN_file_hashes.sql` | C | 10 | `file_hashes` |
| `internal/registry/filehashes.go` | C | 10 | `FileHashes` read and write |
| `internal/pipeline/filehash.go`, `filehash_test.go` | C | 10, 16 | compute summary and family hashes |
| `internal/pipeline/crossing.go`, `crossing_test.go` | C | 11, 14, 17 | per-scope crossing |
| `internal/registry/crossing.go` | C | 11 | `DefinitionCounts`, `HeuristicSubtypes` |
| `internal/resolve/infer/scope.go` | C | 11, 12 | exported scope helpers |
| `internal/registry/candidates.go`, `internal/resolve/infer/window.go`, `window_test.go` | M/C | 12 | M9 |
| `internal/resolve/infer/resolver.go` | M | 12 | call the window augmentation |
| `internal/store/migrations/NNNN_file_import_targets.sql` | C | 13 | table |
| `internal/registry/importtargets.go`, `internal/resolve/infer/importtargets.go` | C | 13 | write and read; resolver export |
| `internal/pipeline/resolve.go` | M | 13, 15, 16 | targets; `SkipRunWide` and `RunWide`; scoped binders |
| `internal/pipeline/crossing.go`, `locality_test.go` | M/C | 14 | exact import scope above the cap; under-the-cap guard |
| `internal/registry/dataaccess.go`, `configdeps.go`, `clientcalls.go` | M | 16 | `…In(fileIDs)` scoped binders |
| `internal/pipeline/durable.go`, `durable_test.go` | C | 17 | durable tier |
| `internal/cli/doctor_engine.go`, `doctor_engine_test.go`, `internal/cli/commands.go` | C/M | 19 | `doctor --engine` |
| `docs/rfc-review/decisions/read-path.md` | C | 20 | decision record |
| `internal/registry/adjacency.go`, `adjacency_test.go` | C | 21 | conditional cache |
| `internal/registry/keptedges.go`, `internal/registry/resolve_write.go`, `internal/pipeline/gotypes_keep_test.go` | C/M | 8, 18 | revert unproven kept compiler edges; resolver claim recorded on a kept row |
| `internal/pipeline/window_test.go`, `internal/registry/guided.go` | C/M | 12 | M9 regression; `InPathPrefix` |
| `internal/pipeline/importtargets_test.go` | C | 13 | targets recorded |
| `internal/registry/scopedbind_test.go` | C | 16 | scoped binder API |
| `internal/pipeline/gotypes_scope_test.go` | C | 18 | scoped type check |

---
## Task 1: A complete `SymbolSignature`, with the failing case first (M8)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/registry/reresolve.go:31-101` (`SymbolSignature`, `Key`, `SnapshotFile`);
>   - `internal/registry/references.go:392-449` (`SymbolIndexEntry`, `setFlags`);
>   - `internal/pipeline/reresolve.go:160-175` (`noteWritten`) and `:507-530` (`changedNames`);
>   - `internal/pipeline/reresolve_equivalence_test.go:268-410` (harness helpers).
> - Do not touch: `internal/pipeline/reresolve_equivalence_test.go` (other tasks add to it), anything under `internal/resolve/`.
> - Depends on: maintainer decision D3 (un-park Private/Trait). Merge gate: W0 equivalence suite.
> - Done when: `go test -race ./internal/registry/ ./internal/pipeline/ -run 'TestSignatureFlagEquivalence|TestIncremental|TestReResolve|TestChangedNames'` passes, and `go vet ./...` is clean.

**Files:**
- Create: `internal/pipeline/identity_equivalence_test.go`
- Modify: `internal/registry/reresolve.go`
- Modify: `internal/pipeline/reresolve.go`

- [ ] **Step 1: Write the failing equivalence cases**

Create `internal/pipeline/identity_equivalence_test.go`:

```go
package pipeline

import "testing"

// signatureFlagCases change only a flag the resolver judges a candidate by:
// C `static`, Java `private`, Rust #[cfg], a Ruby singleton, a PHP trait. A
// change to one of them changes which definition a call in ANOTHER file binds
// to, so the incremental index must re-resolve that file. Before
// SymbolSignature carried the flags (M8), dropping `static` left main.c's call
// unresolved while a full index bound it; adding it passed only because
// ReplaceFile gave every symbol a new id.
var signatureFlagCases = []struct {
	name string
	tree map[string]string
	ops  []equivOp
}{
	{
		name: "C function loses static",
		tree: map[string]string{
			"c/lib.c":  "static int util(int x){ return x; }\n",
			"c/main.c": "int main(void){ return util(1); }\n",
		},
		ops: []equivOp{writeOp("c/lib.c", "int util(int x){ return x; }\n")},
	},
	{
		name: "C function gains static",
		tree: map[string]string{
			"c/lib.c":  "int util(int x){ return x; }\n",
			"c/main.c": "int main(void){ return util(1); }\n",
		},
		ops: []equivOp{writeOp("c/lib.c", "static int util(int x){ return x; }\n")},
	},
	{
		name: "Java member gains private",
		tree: map[string]string{
			"java/Base.java": "class Base { void m(){} }\n",
			"java/Sub.java":  "class Sub extends Base { void t(){ m(); } }\n",
		},
		ops: []equivOp{writeOp("java/Base.java", "class Base { private void m(){} }\n")},
	},
	{
		name: "Java member loses private",
		tree: map[string]string{
			"java/Base.java": "class Base { private void m(){} }\n",
			"java/Sub.java":  "class Sub extends Base { void t(){ m(); } }\n",
		},
		ops: []equivOp{writeOp("java/Base.java", "class Base { void m(){} }\n")},
	},
	{
		name: "Rust function loses cfg",
		tree: map[string]string{
			"src/a.rs":    "#[cfg(test)]\nfn helper() -> i32 { 1 }\n",
			"src/b.rs":    "fn helper() -> i32 { 2 }\n",
			"src/main.rs": "fn main() { helper(); }\n",
		},
		ops: []equivOp{writeOp("src/a.rs", "fn helper() -> i32 { 1 }\n")},
	},
	{
		name: "Ruby method becomes a singleton",
		tree: map[string]string{
			"lib/a.rb": "class A\n  def run\n  end\nend\n",
			"lib/b.rb": "class B\n  def go\n    A.run\n  end\nend\n",
		},
		ops: []equivOp{writeOp("lib/a.rb", "class A\n  def self.run\n  end\nend\n")},
	},
	{
		name: "PHP interface becomes a trait",
		tree: map[string]string{
			"a.php": "<?php\ninterface T { function m(); }\n",
			"b.php": "<?php\nclass Base { function m() {} }\nclass C extends Base { use T; function t() { $this->m(); } }\n",
		},
		ops: []equivOp{writeOp("a.php", "<?php\ntrait T { function m() {} }\n")},
	},
}

// TestSignatureFlagEquivalence: a flag-only edit converges to the full index.
func TestSignatureFlagEquivalence(t *testing.T) {
	for _, tc := range signatureFlagCases {
		t.Run(tc.name, func(t *testing.T) {
			full := newHarness(t, applyOps(tc.tree, tc.ops))
			full.resolveAll()
			want := full.edgeSet()

			inc := newHarness(t, tc.tree)
			inc.resolveAll()
			inc.apply(tc.ops)
			inc.syncResolving()
			diffEdges(t, "incremental index", inc.edgeSet(), want)
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/pipeline/ -run TestSignatureFlagEquivalence -v 2>&1 | grep -E '^(---|    ---)|missing|CALLS'`

Expected (verified on a scratch copy, 2026-12-02):
```
    --- FAIL: TestSignatureFlagEquivalence/C_function_loses_static
            CALLS low c/main.c:main@c/main.c -> c/lib.c:util@c/lib.c
```
All other subtests pass today: they are masked by id churn, and they become guards once Task 6 keeps ids.

- [ ] **Step 3: Complete the signature**

In `internal/registry/reresolve.go`:
- add `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to the imports;
- replace the `SymbolSignature` type and `Key` method (lines 31-50) with:

```go
// SymbolSignature is what resolution can see of a definition other than its
// row id and position: the fields of SymbolIndexEntry that a candidate is
// judged by. Two versions of a file whose signatures are equal offer every
// reference the same candidates.
//
// Private, Trait, Singleton, Conditional and RefImpl are the symbols.flags bits
// the resolver reads: unreachablePrivate and inherited dispatch (Private), trait
// overrides (Trait), Ruby class-method dispatch (Singleton), and the Rust and C
// conditional tie-breaks (Conditional, RefImpl). A change to any of them can
// change which candidate a reference in another file binds to, so it is a
// signature change. TestSymbolSignatureCoversEveryJudgedField keeps this list
// whole.
type SymbolSignature struct {
	Name       string
	Kind       string
	FQN        string
	Exported   bool
	ParamCount int
	ReturnType string

	Private, Trait, Singleton, Conditional, RefImpl bool
}

// Key is the signature as one comparable string.
func (s SymbolSignature) Key() string {
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	return strings.Join([]string{
		s.Name, s.Kind, s.FQN, b(s.Exported), fmt.Sprint(s.ParamCount), s.ReturnType,
		b(s.Private), b(s.Trait), b(s.Singleton), b(s.Conditional), b(s.RefImpl),
	}, "\x00")
}

// SignatureOf is a parsed symbol as resolution judges it.
func SignatureOf(s model.Symbol) SymbolSignature {
	return SymbolSignature{
		Name: s.Name, Kind: string(s.Kind), FQN: s.FQN, Exported: s.Exported,
		ParamCount: int(s.ParamCount), ReturnType: s.ReturnType,
		Private: s.Private, Trait: s.Trait, Singleton: s.Singleton,
		Conditional: s.Conditional, RefImpl: s.RefImpl,
	}
}

// setFlags reads the symbols.flags bit set into the signature, as
// SymbolIndexEntry.setFlags does for a candidate.
func (s *SymbolSignature) setFlags(flags int) {
	s.Private, s.Trait = flags&model.SymbolFlagPrivate != 0, flags&model.SymbolFlagTrait != 0
	s.Singleton, s.Conditional = flags&model.SymbolFlagSingleton != 0, flags&model.SymbolFlagConditional != 0
	s.RefImpl = flags&model.SymbolFlagRefImpl != 0
}
```

In `SnapshotFile` (same file), make the symbol query read `flags` and set it:

```go
	rows, err := r.db.QueryContext(ctx, `
		SELECT name, kind, fqn, exported, param_count, return_type, flags
		  FROM symbols WHERE file_id = ? AND kind <> ?`, fileID, FileCallerKind)
	if err != nil {
		return snap, false, fmt.Errorf("registry: snapshot %s: symbols: %w", path, err)
	}
	for rows.Next() {
		var s SymbolSignature
		var exported, flags int
		if err := rows.Scan(&s.Name, &s.Kind, &s.FQN, &exported, &s.ParamCount, &s.ReturnType, &flags); err != nil {
			_ = rows.Close()
			return snap, false, err
		}
		s.Exported = exported == 1
		s.setFlags(flags)
		snap.Symbols = append(snap.Symbols, s)
	}
```

In `internal/pipeline/reresolve.go`, change `noteWritten`'s loop body to use the shared constructor, so the two sides of the diff can never drift again:

```go
	for _, s := range symbols {
		if string(s.Kind) == registry.FileCallerKind {
			continue
		}
		snap.Symbols = append(snap.Symbols, registry.SignatureOf(s))
	}
```

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test -race ./internal/pipeline/ -run 'TestSignatureFlagEquivalence|TestIncrementalEquivalence|TestReResolve' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: `--- PASS: TestSignatureFlagEquivalence`, `--- PASS: TestIncrementalEquivalence`, `--- PASS: TestReResolveRepairsEveryOutcome`, `ok`.

- [ ] **Step 5: Vet and run the package tests**

Run: `go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/...`
Expected: no vet output; `ok` for every package.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/reresolve.go internal/pipeline/reresolve.go internal/pipeline/identity_equivalence_test.go
git commit -m "incremental: a change to static, private, cfg, a singleton or a trait re-resolves the files that call it"
```

---

## Task 2: Reflection test that keeps the signature complete

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/registry/references.go:392-441` (`SymbolIndexEntry`);
>   - `internal/registry/reresolve.go` (`SymbolSignature`, after Task 1).
> - Do not touch: any non-test file.
> - Depends on: Task 1.
> - Done when: `go test -race ./internal/registry/ -run TestSymbolSignature` passes.

**Files:**
- Create: `internal/registry/signature_complete_test.go`

- [ ] **Step 1: Write the test**

```go
package registry

import (
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// signatureExempt are the SymbolIndexEntry fields that are not a judgement about
// the definition, each with why a change to it cannot change what a reference
// in ANOTHER file binds to without some other rule selecting that file.
var signatureExempt = map[string]string{
	"ID":       "row identity: kept ids keep bindings, and a removed id resets its references (rule 2)",
	"FileID":   "row identity of the defining file",
	"FilePath": "a modified file keeps its path; a moved one is a delete plus an add, selected by layout (rule 4)",
	"Language": "per file: changedNames counts every definition of both versions when the language changes",
	"Line":     "orders candidates within one file only (CandidateBefore); the order of a file's definitions is in its summary hash",
	"Col":      "as Line",
}

// TestSymbolSignatureCoversEveryJudgedField fails when SymbolIndexEntry gains a
// field the resolver can judge a candidate by and SymbolSignature does not
// carry it (M8). Add the field to SymbolSignature, Key, SignatureOf and
// setFlags, or exempt it above with the reason it cannot change a binding.
func TestSymbolSignatureCoversEveryJudgedField(t *testing.T) {
	sig := reflect.TypeOf(SymbolSignature{})
	entry := reflect.TypeOf(SymbolIndexEntry{})
	for i := 0; i < entry.NumField(); i++ {
		f := entry.Field(i)
		if _, ok := signatureExempt[f.Name]; ok {
			continue
		}
		if _, ok := sig.FieldByName(f.Name); !ok {
			t.Errorf("SymbolIndexEntry.%s has no counterpart in SymbolSignature", f.Name)
		}
	}
	for name := range signatureExempt {
		if _, ok := entry.FieldByName(name); !ok {
			t.Errorf("exemption %q names no SymbolIndexEntry field; remove it", name)
		}
	}
}

// TestSymbolSignatureKeyReadsEveryField: Key changes when any one field does.
func TestSymbolSignatureKeyReadsEveryField(t *testing.T) {
	base := SymbolSignature{Name: "n", Kind: "function", FQN: "a.go:n", ParamCount: 2, ReturnType: "T"}
	typ := reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		mut := base
		f := reflect.ValueOf(&mut).Elem().Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString(f.String() + "x")
		case reflect.Bool:
			f.SetBool(!f.Bool())
		case reflect.Int:
			f.SetInt(f.Int() + 1)
		default:
			t.Fatalf("SymbolSignature.%s has kind %s; teach this test to change it", typ.Field(i).Name, f.Kind())
		}
		if mut.Key() == base.Key() {
			t.Errorf("Key() ignores SymbolSignature.%s", typ.Field(i).Name)
		}
	}
}

// TestSignatureOfCopiesEveryFlag: the parser's symbol and the stored row give
// the same signature, flags included.
func TestSignatureOfCopiesEveryFlag(t *testing.T) {
	s := model.Symbol{
		Name: "n", Kind: model.KindFunction, FQN: "a.go:n", Exported: true, ParamCount: model.Arity(3),
		ReturnType: "T", Private: true, Trait: true, Singleton: true, Conditional: true, RefImpl: true,
	}
	var fromRow SymbolSignature
	fromRow.Name, fromRow.Kind, fromRow.FQN, fromRow.Exported = s.Name, string(s.Kind), s.FQN, true
	fromRow.ParamCount, fromRow.ReturnType = int(s.ParamCount), s.ReturnType
	fromRow.setFlags(s.Flags())
	if got := SignatureOf(s); got != fromRow {
		t.Errorf("SignatureOf = %+v, the stored row reads %+v", got, fromRow)
	}
}
```

- [ ] **Step 2: Run it**

Run: `go test -race ./internal/registry/ -run 'TestSymbolSignature|TestSignatureOf' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: three `--- PASS` lines and `ok`.

Check that it would fail: temporarily comment out `RefImpl` in `SymbolSignature` (Task 1's type) and re-run. Expected: `SymbolIndexEntry.RefImpl has no counterpart in SymbolSignature`. Restore the field.

- [ ] **Step 3: Vet and run the package tests**

Run: `go vet ./... && go test -race ./internal/registry/...`
Expected: `ok`.

- [ ] **Step 4: Commit**

```bash
git add internal/registry/signature_complete_test.go
git commit -m "registry: a test fails when the resolver can judge a field the re-resolve signature does not carry"
```

---

## Task 3: The `index.incremental_engine` flag (no behaviour change)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/config/config.go:125-166` (`RepoConfig.Index`), `:557-600` (`Config`), `:698-720` (`Defaults`), `:1095-1110` (where repo settings are applied), `:1148-1236` (`Validate`);
>   - `internal/pipeline/incremental.go:260-286` (`IncrementalOptions`), `:667-748` (`RefreshOptions`, `Refresh`);
>   - `internal/cli/index.go:705-737`, `internal/cli/editrefresh.go:205-215, 300-310`.
> - Do not touch: `internal/pipeline/reresolve.go`, `internal/registry/`.
> - Depends on: none.
> - Done when: `go test -race ./internal/config/ ./internal/pipeline/ ./internal/cli/ -run 'Engine|TestIncremental'` passes.

**Files:**
- Modify: `internal/config/config.go`
- Create: `internal/config/engine_test.go`
- Create: `internal/pipeline/engine.go`
- Modify: `internal/pipeline/incremental.go`
- Modify: `internal/cli/index.go`
- Modify: `internal/cli/editrefresh.go`
- Modify: `internal/pipeline/identity_equivalence_test.go` (add helpers)

- [ ] **Step 1: Write the failing config test**

Create `internal/config/engine_test.go`:

```go
package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIncrementalEngineSetting(t *testing.T) {
	load := func(t *testing.T, yaml string) (Config, error) {
		t.Helper()
		t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
		repo := t.TempDir()
		if yaml != "" {
			writeFile(t, filepath.Join(repo, RepoConfigName), yaml)
		}
		return Load(repo)
	}
	t.Run("default is v1", func(t *testing.T) {
		cfg, err := load(t, "")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.IncrementalEngine != "v1" {
			t.Errorf("IncrementalEngine = %q, want v1", cfg.IncrementalEngine)
		}
	})
	t.Run("v2 is taken", func(t *testing.T) {
		cfg, err := load(t, "index:\n  incremental_engine: v2\n")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.IncrementalEngine != "v2" {
			t.Errorf("IncrementalEngine = %q, want v2", cfg.IncrementalEngine)
		}
	})
	t.Run("anything else is refused", func(t *testing.T) {
		_, err := load(t, "index:\n  incremental_engine: v3\n")
		if err == nil || !strings.Contains(err.Error(), "index.incremental_engine") {
			t.Errorf("err = %v, want a refusal naming index.incremental_engine", err)
		}
	})
}
```

Run: `go test ./internal/config/ -run TestIncrementalEngineSetting`
Expected: FAIL to compile (`cfg.IncrementalEngine undefined`).

- [ ] **Step 2: Add the setting**

In `internal/config/config.go`:

In `RepoConfig.Index`, after `AutoCompact *bool ...` (line 165), add:

```go
		// IncrementalEngine is how an incremental pass replaces a changed file
		// and chooses which other files to resolve again: "v1" (the default)
		// or "v2" (stable symbol ids and bounded selection; see
		// internal/pipeline/engine.go). Off by default for one release.
		//
		// SAFE IN UNTRUSTED CONFIG: both engines must leave the index a full
		// build would leave; v2 only does less work to get there. It decides
		// nothing about what is read, run or answered.
		IncrementalEngine string `yaml:"incremental_engine"`
```

In `Config`, after `AutoCompact bool` (line 575), add:

```go
	// IncrementalEngine is index.incremental_engine: "v1" or "v2".
	IncrementalEngine string
```

In `Defaults()`, add `IncrementalEngine: "v1",` after `AutoCompact: true,`.

Next to `if rc.Index.AutoCompact != nil {` (line 1103), add:

```go
	if rc.Index.IncrementalEngine != "" {
		cfg.IncrementalEngine = rc.Index.IncrementalEngine
	}
```

In `Validate`, before the `MaxFileBytes` check, add:

```go
	switch c.IncrementalEngine {
	case "", "v1", "v2":
	default:
		return fmt.Errorf("index.incremental_engine %q: want v1 or v2", c.IncrementalEngine)
	}
```

Run: `go test -race ./internal/config/ -run TestIncrementalEngineSetting -v`
Expected: three `--- PASS`. If "anything else is refused" passes `Load` without error, find where `Load` calls `Validate` and make sure the repo value is applied before it.

- [ ] **Step 3: The pipeline type and plumbing**

Create `internal/pipeline/engine.go`:

```go
package pipeline

// Engine names how an incremental pass replaces a changed file and chooses
// which other files to resolve again.
//
// v1 is the pass as it was before stable symbol identity: a replaced file's
// symbols are deleted and re-inserted under new ids, and selection follows the
// five rules in reresolve.go. v2 keeps the id of every symbol whose identity
// did not change (registry.WithStableIdentity) and narrows selection by
// summary hashes, per-scope candidate counts, locality and fact families.
// Both must leave the index a full build leaves; `graphlume doctor --engine`
// compares them on a real repository. v1 is the default for one release.
type Engine string

const (
	EngineV1 Engine = "v1"
	EngineV2 Engine = "v2"
)

// EngineFrom maps index.incremental_engine. Anything but "v2" is v1, so an
// unset or unknown value can only ever mean the engine that shipped before.
func EngineFrom(name string) Engine {
	if name == string(EngineV2) {
		return EngineV2
	}
	return EngineV1
}

// V2 reports whether e is the v2 engine.
func (e Engine) V2() bool { return e == EngineV2 }
```

In `internal/pipeline/incremental.go`:
- in `IncrementalOptions` (after `Workers int`), add:

```go
	// Engine chooses v1 or v2; the zero value is v1. See engine.go.
	Engine Engine
```

- in `RefreshOptions` (after `Budget time.Duration`), add:

```go
	// Engine is passed to Incremental; see IncrementalOptions.Engine.
	Engine Engine
```

- in `Refresh`, extend the `incOpts := IncrementalOptions{...}` literal (line 745) with `Engine: opts.Engine,`.

In `internal/cli/index.go`, in `refreshIndex`'s `ropts := pipeline.RefreshOptions{` literal (line 720), add:

```go
		Engine:    pipeline.EngineFrom(g.Config().IncrementalEngine),
```

In `internal/cli/editrefresh.go`:
- in the `pipeline.RefreshOptions{` literal at line 210, add `Engine: pipeline.EngineFrom(r.g.Config().IncrementalEngine),`;
- in the `pipeline.IncrementalOptions{` literal at line 306, add the same field.

- [ ] **Step 4: Engine-aware test helpers**

Append to `internal/pipeline/identity_equivalence_test.go` (add `"context"` to its imports):

```go
// syncWith brings h up to date as `graphlume index` does, under one engine.
func (h *harness) syncWith(engine Engine) IncrementalStats {
	h.t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true, Engine: engine})
	if err != nil {
		h.t.Fatal(err)
	}
	return stats
}

// checkEquivalent indexes tree, applies ops incrementally under engine and
// compares the edges with a full index of the result. It returns the stats of
// the incremental pass.
func checkEquivalent(t *testing.T, tree map[string]string, ops []equivOp, engine Engine) IncrementalStats {
	t.Helper()
	full := newHarness(t, applyOps(tree, ops))
	full.resolveAll()
	want := full.edgeSet()

	inc := newHarness(t, tree)
	inc.resolveAll()
	inc.apply(ops)
	stats := inc.syncWith(engine)
	diffEdges(t, string(engine)+" incremental index", inc.edgeSet(), want)
	inc.resolveAll()
	diffEdges(t, string(engine)+" incremental index then resolve", inc.edgeSet(), want)
	return stats
}

func TestEngineFromDefaultsToV1(t *testing.T) {
	for in, want := range map[string]Engine{"": EngineV1, "v1": EngineV1, "v2": EngineV2, "V2": EngineV1, "x": EngineV1} {
		if got := EngineFrom(in); got != want {
			t.Errorf("EngineFrom(%q) = %q, want %q", in, got, want)
		}
	}
}
```

Run: `go test -race ./internal/pipeline/ -run 'TestEngineFrom|TestSignatureFlagEquivalence' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS.

- [ ] **Step 5: Vet and run the touched packages**

Run: `go build ./... && go vet ./... && go test -race ./internal/config/... ./internal/pipeline/... ./internal/cli/...`
Expected: `ok` everywhere. Nothing reads `Engine` yet, so behaviour is unchanged.

- [ ] **Step 6: Commit**

```bash
git add internal/config/config.go internal/config/engine_test.go internal/pipeline/engine.go internal/pipeline/incremental.go internal/cli/index.go internal/cli/editrefresh.go internal/pipeline/identity_equivalence_test.go
git commit -m "config: index.incremental_engine chooses the v1 or v2 incremental engine; v1 stays the default"
```

---
## Task 4: Stable keys and the two-pass symbol match (pure functions)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `pkg/model/model.go:219-291` (`Symbol`, `Range`);
>   - `internal/registry/reresolve.go` (`SymbolSignature`, `SignatureOf` from Task 1);
>   - `docs/rfc-review/research/invalidation-readpath.md` item 2(d).
> - Do not touch: any existing file.
> - Depends on: Task 1.
> - Done when: `go test -race ./internal/registry/ -run 'TestStableKey|TestMatchSymbols'` passes.

**Files:**
- Create: `internal/registry/stablekey.go`
- Create: `internal/registry/stablekey_test.go`

**Design (do not deviate):**
- **Identity group.** Path, owner chain, kind and name. The owner of a definition is the innermost other definition of the same file whose range strictly contains it (`model.Symbol` has no parent field, so the chain comes from the ranges the extractor wrote).
- **Stable key.** The group plus `(ordinal)`. The ordinal numbers the group's members ordered by (`SignatureOf(s).Key()`, start line, start column, input index).
- **The signature is not identity (F6).** It only orders an overload group.
- **Match, pass 1.** Within a group, pair old and new members whose signature keys are equal, in start order.
- **Match, pass 2.** If exactly one old and one new member of a group are left, pair them: the signature changed and the id is kept. Any other leftover shape is removed or added (delete plus insert for that group's leftovers only).

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/stablekey_test.go`:

```go
package registry

import (
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func sym(kind model.EntityKind, name string, sl, el int, params int) model.Symbol {
	return model.Symbol{
		Kind: kind, Name: name, FQN: "a.go:" + name,
		Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
		ParamCount: model.Arity(params + 1),
	}
}

func TestStableKeyOwnerChainFromContainment(t *testing.T) {
	syms := []model.Symbol{
		sym(model.KindClass, "Repo", 1, 20, -1),
		sym(model.KindMethod, "save", 2, 5, 1),
		sym(model.KindMethod, "save", 6, 9, 2),
		sym(model.KindFunction, "save", 30, 31, 1),
	}
	keys := StableKeys("a.go", syms)
	if !strings.Contains(keys[1], "class:Repo"+stableKeyPart+"method:save") {
		t.Errorf("method key %q does not name its class", keys[1])
	}
	if strings.Contains(keys[3], "class:Repo") {
		t.Errorf("top-level function key %q names a class it is not in", keys[3])
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate key %q in %q", k, keys)
		}
		seen[k] = true
	}
}

func TestStableKeyIgnoresBodyEdits(t *testing.T) {
	before := []model.Symbol{sym(model.KindClass, "Repo", 1, 20, -1), sym(model.KindMethod, "save", 2, 5, 1)}
	after := []model.Symbol{sym(model.KindClass, "Repo", 1, 40, -1), sym(model.KindMethod, "save", 2, 25, 1)}
	if a, b := StableKeys("a.go", before), StableKeys("a.go", after); !reflect.DeepEqual(a, b) {
		t.Errorf("a body edit moved the keys: %q -> %q", a, b)
	}
}

func TestMatchSymbolsKeepsIdentityAcrossEditClasses(t *testing.T) {
	cls := sym(model.KindClass, "Repo", 1, 50, -1)
	cases := []struct {
		name           string
		old, cur       []model.Symbol
		pairs          [][2]int
		removed, added []int
	}{
		{
			name:  "body edit",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 9, 1)},
			pairs: [][2]int{{0, 0}, {1, 1}},
		},
		{
			name:  "signature change keeps the id",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 3)},
			pairs: [][2]int{{0, 0}, {1, 1}},
		},
		{
			name:  "reordered overloads keep their own ids",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 2), sym(model.KindMethod, "save", 6, 9, 1)},
			pairs: [][2]int{{0, 0}, {1, 2}, {2, 1}},
		},
		{
			name:  "an added overload re-ids nothing",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			pairs: [][2]int{{0, 0}, {1, 1}},
			added: []int{2},
		},
		{
			name:    "two signatures change at once: the group's leftovers are delete plus insert",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			cur:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 3), sym(model.KindMethod, "save", 6, 9, 4)},
			pairs:   [][2]int{{0, 0}},
			removed: []int{1, 2},
			added:   []int{1, 2},
		},
		{
			name:    "rename",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:     []model.Symbol{cls, sym(model.KindMethod, "store", 2, 5, 1)},
			pairs:   [][2]int{{0, 0}},
			removed: []int{1},
			added:   []int{1},
		},
		{
			name:    "moved to another class",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindClass, "Other", 60, 70, -1)},
			cur:     []model.Symbol{cls, sym(model.KindClass, "Other", 60, 70, -1), sym(model.KindMethod, "save", 61, 65, 1)},
			pairs:   [][2]int{{0, 0}, {2, 1}},
			removed: []int{1},
			added:   []int{2},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := MatchSymbols("a.go", tc.old, tc.cur)
			if !reflect.DeepEqual(m.Pairs, tc.pairs) || !reflect.DeepEqual(m.Removed, tc.removed) || !reflect.DeepEqual(m.Added, tc.added) {
				t.Errorf("MatchSymbols = pairs %v removed %v added %v; want pairs %v removed %v added %v",
					m.Pairs, m.Removed, m.Added, tc.pairs, tc.removed, tc.added)
			}
		})
	}
}
```

Run: `go test ./internal/registry/ -run 'TestStableKey|TestMatchSymbols'`
Expected: FAIL to compile (`undefined: StableKeys`, `MatchSymbols`, `stableKeyPart`).

- [ ] **Step 2: Implement**

Create `internal/registry/stablekey.go`:

```go
package registry

import (
	"sort"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Stable symbol identity
//
// A symbol's identity is where it is and what it is called, never what it
// looks like: the file, the chain of definitions that contain it, its kind and
// its name (the SCIP descriptor shape; rust-analyzer's AstId is the same idea).
// Two definitions with the same identity in one file (overloads, redefinitions)
// are told apart by an ordinal, numbered in signature order and then source
// order. The signature orders a group and is never part of identity: a changed
// parameter list keeps the id, so the callers' bindings and the compiler's
// proof survive, and the signature diff (changedNames) re-selects the callers.
//
// model.Symbol has no parent field, so the chain is read from the ranges the
// extractor wrote: a definition's owner is the innermost other definition of
// the same file whose range strictly contains it. That is the same for every
// language, and a body edit, which moves ends but not nesting, leaves it alone.

const (
	// stableKeySep separates the path from the descriptor chain, and
	// stableKeyPart one descriptor from the next. Neither occurs in a path or a
	// name a parser reads.
	stableKeySep  = "\x1f"
	stableKeyPart = "\x1e"
)

// StableKeys returns each symbol's stable key, in input order. The keys of one
// file are unique by construction.
func StableKeys(path string, syms []model.Symbol) []string {
	groups := StableGroups(path, syms)
	byGroup := map[string][]int{}
	for i, g := range groups {
		byGroup[g] = append(byGroup[g], i)
	}
	out := make([]string, len(syms))
	for g, idx := range byGroup {
		sortByOrdinal(syms, idx)
		for ord, i := range idx {
			out[i] = g + "(" + strconv.Itoa(ord) + ")"
		}
	}
	return out
}

// StableGroups returns each symbol's identity without the ordinal: the path
// and the descriptor chain (kind:name of each owner, outermost first, then of
// the symbol itself).
func StableGroups(path string, syms []model.Symbol) []string {
	owners := ownerIndex(syms)
	out := make([]string, len(syms))
	for i := range syms {
		var chain []string
		for o := owners[i]; o >= 0; o = owners[o] {
			chain = append(chain, descriptor(syms[o]))
		}
		for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
			chain[l], chain[r] = chain[r], chain[l]
		}
		chain = append(chain, descriptor(syms[i]))
		out[i] = path + stableKeySep + strings.Join(chain, stableKeyPart)
	}
	return out
}

// SymbolMatch pairs a file's stored definitions with the ones replacing them.
// Indexes are into the old and cur slices given to MatchSymbols, ascending.
type SymbolMatch struct {
	Pairs   [][2]int // {old, new}, ordered by old
	Removed []int    // old definitions with no partner
	Added   []int    // new definitions with no partner
}

// MatchSymbols matches old against cur in two passes per identity group:
// equal signatures first, in source order; then, if exactly one old and one
// new member are left, those two (a changed signature keeps its id). Any other
// leftover is removed or added.
func MatchSymbols(path string, old, cur []model.Symbol) SymbolMatch {
	og, ng := StableGroups(path, old), StableGroups(path, cur)
	oldBy, newBy := map[string][]int{}, map[string][]int{}
	for i, g := range og {
		oldBy[g] = append(oldBy[g], i)
	}
	for i, g := range ng {
		newBy[g] = append(newBy[g], i)
	}
	var m SymbolMatch
	for g, os := range oldBy {
		ns := newBy[g]
		sortByOrdinal(old, os)
		sortByOrdinal(cur, ns)
		usedNew := make([]bool, len(ns))
		var oLeft []int
		for _, oi := range os {
			k := SignatureOf(old[oi]).Key()
			found := -1
			for j, ni := range ns {
				if !usedNew[j] && SignatureOf(cur[ni]).Key() == k {
					found = j
					break
				}
			}
			if found < 0 {
				oLeft = append(oLeft, oi)
				continue
			}
			usedNew[found] = true
			m.Pairs = append(m.Pairs, [2]int{oi, ns[found]})
		}
		var nLeft []int
		for j, ni := range ns {
			if !usedNew[j] {
				nLeft = append(nLeft, ni)
			}
		}
		if len(oLeft) == 1 && len(nLeft) == 1 {
			m.Pairs = append(m.Pairs, [2]int{oLeft[0], nLeft[0]})
			continue
		}
		m.Removed = append(m.Removed, oLeft...)
		m.Added = append(m.Added, nLeft...)
	}
	for g, ns := range newBy {
		if _, ok := oldBy[g]; !ok {
			m.Added = append(m.Added, ns...)
		}
	}
	sort.Slice(m.Pairs, func(i, j int) bool { return m.Pairs[i][0] < m.Pairs[j][0] })
	sort.Ints(m.Removed)
	sort.Ints(m.Added)
	return m
}

func descriptor(s model.Symbol) string { return string(s.Kind) + ":" + s.Name }

type spanPos struct{ line, col int }

func (a spanPos) before(b spanPos) bool {
	return a.line < b.line || (a.line == b.line && a.col < b.col)
}

// spanOf is a definition's extent; an end before the start (an extractor that
// wrote none) is the start, so the definition can be owned but owns nothing.
func spanOf(s model.Symbol) (start, end spanPos) {
	start = spanPos{s.Range.Start.Line, s.Range.Start.Col}
	end = spanPos{s.Range.End.Line, s.Range.End.Col}
	if end.before(start) {
		end = start
	}
	return start, end
}

// strictlyContains reports whether a's range holds b's and is not the same range.
func strictlyContains(a, b model.Symbol) bool {
	as, ae := spanOf(a)
	bs, be := spanOf(b)
	if as == bs && ae == be {
		return false
	}
	return !bs.before(as) && !ae.before(be)
}

// ownerIndex returns, for each symbol, the index of its owner or -1.
func ownerIndex(syms []model.Symbol) []int {
	order := make([]int, len(syms))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool {
		as, ae := spanOf(syms[order[x]])
		bs, be := spanOf(syms[order[y]])
		if as != bs {
			return as.before(bs)
		}
		if ae != be {
			return be.before(ae) // the longer range first: it is the outer one
		}
		return order[x] < order[y]
	})
	owners := make([]int, len(syms))
	var stack []int
	for _, i := range order {
		for len(stack) > 0 && !strictlyContains(syms[stack[len(stack)-1]], syms[i]) {
			stack = stack[:len(stack)-1]
		}
		owners[i] = -1
		if len(stack) > 0 {
			owners[i] = stack[len(stack)-1]
		}
		stack = append(stack, i)
	}
	return owners
}

// sortByOrdinal orders a group's member indexes by signature, then start,
// then input index.
func sortByOrdinal(syms []model.Symbol, idx []int) {
	sort.SliceStable(idx, func(a, b int) bool {
		sa, sb := syms[idx[a]], syms[idx[b]]
		ka, kb := SignatureOf(sa).Key(), SignatureOf(sb).Key()
		if ka != kb {
			return ka < kb
		}
		pa, _ := spanOf(sa)
		pb, _ := spanOf(sb)
		if pa != pb {
			return pa.before(pb)
		}
		return idx[a] < idx[b]
	})
}
```

- [ ] **Step 3: Run the tests**

Run: `go test -race ./internal/registry/ -run 'TestStableKey|TestMatchSymbols' -v 2>&1 | grep -E '^(--- |    --- |ok|FAIL)'`
Expected: every subtest PASS. If "reordered overloads" fails, check `sortByOrdinal`: pass 1 must pair by signature, not by position.

- [ ] **Step 4: Vet and run the package tests**

Run: `go vet ./internal/registry/ && go test -race ./internal/registry/...`
Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/stablekey.go internal/registry/stablekey_test.go
git commit -m "registry: a symbol's stable key is its file, owner chain, kind, name and ordinal, never its signature"
```

---
## Task 5: Store `stable_key` on every write path; UPDATE triggers; backfill

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/store/migrations/0001_schema.sql:125-175` (symbols), `:1046-1100` (triggers);
>   - `internal/store/migrations/0007_markdown_headings.sql` (migration style);
>   - `internal/registry/writer.go:125-155, 424-446`;
>   - `internal/registry/replace.go:186-208`;
>   - `internal/pipeline/sink.go:170-215`;
>   - `internal/registry/bulkload.go:29-50` (the new triggers are deferrable by prefix).
> - Do not touch: `internal/pipeline/incremental.go`, `internal/pipeline/reresolve.go`.
> - Depends on: Task 4.
> - Done when: `go test -race ./internal/store/... ./internal/registry/... ./internal/pipeline/... ./internal/cli/...` passes.

**Files:**
- Create: `internal/store/migrations/NNNN_stable_identity.sql` (NNNN = next free number; see Correction 10)
- Modify: `internal/registry/writer.go`
- Modify: `internal/registry/replace.go`
- Modify: `internal/pipeline/sink.go`
- Create: `internal/registry/stablekey_store.go`
- Create: `internal/registry/stablekey_store_test.go`
- Create: `internal/pipeline/stablekey_sink_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/stablekey_store_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func classWithMethods() []model.Symbol {
	mk := func(id int64, kind model.EntityKind, name string, sl, el int) model.Symbol {
		return model.Symbol{ID: id, Kind: kind, Name: name, FQN: "pkg/a.go:" + name,
			Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	}
	return []model.Symbol{
		mk(-1, model.KindClass, "Repo", 1, 20),
		mk(-2, model.KindMethod, "save", 2, 5),
		mk(-3, model.KindMethod, "load", 6, 9),
	}
}

func storedKeys(t *testing.T, r *Registry, runID int64, path string) map[int64]string {
	t.Helper()
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT s.id, COALESCE(s.stable_key, '') FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var k string
		if err := rows.Scan(&id, &k); err != nil {
			t.Fatal(err)
		}
		out[id] = k
	}
	return out
}

func TestReplaceFileWritesStableKeys(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	syms := classWithMethods()
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, syms, nil); err != nil {
		t.Fatal(err)
	}
	want := StableKeys("pkg/a.go", syms)
	got := storedKeys(t, r, run.ID, "pkg/a.go")
	for i, s := range syms {
		if got[s.ID] != want[i] {
			t.Errorf("symbol %s: stable_key %q, want %q", s.Name, got[s.ID], want[i])
		}
	}
}

func TestBackfillStableKeysFillsPreMigrationFiles(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := classWithMethods()
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, syms, nil); err != nil {
		t.Fatal(err)
	}
	want := storedKeys(t, r, run.ID, "pkg/a.go")
	if _, err := db.ExecContext(ctx, `UPDATE symbols SET stable_key = NULL`); err != nil {
		t.Fatal(err)
	}
	n, err := r.BackfillStableKeys(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(syms) {
		t.Errorf("backfilled %d keys, want %d", n, len(syms))
	}
	if got := storedKeys(t, r, run.ID, "pkg/a.go"); len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	} else {
		for id, k := range want {
			if got[id] != k {
				t.Errorf("symbol %d: backfilled %q, the write path wrote %q", id, got[id], k)
			}
		}
	}
	// A second call has nothing to do.
	if n, err := r.BackfillStableKeys(ctx, run.ID); err != nil || n != 0 {
		t.Errorf("second backfill = %d, %v; want 0, nil", n, err)
	}
}

func TestStableKeyIsUniquePerFile(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, classWithMethods(), nil); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx, `UPDATE symbols SET stable_key = (SELECT stable_key FROM symbols ORDER BY id LIMIT 1)`)
	if err == nil {
		t.Fatal("two symbols of one file took the same stable_key")
	}
}
```

Create `internal/pipeline/stablekey_sink_test.go`:

```go
package pipeline

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestFullIndexWritesStableKeys: a full index keys every parsed symbol.
func TestFullIndexWritesStableKeys(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\ntype Repo struct{}\n\nfunc (r Repo) Save() {}\n\nfunc Load() {}\n",
		"b.py": "class A:\n    def run(self):\n        pass\n",
	})
	var missing int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT count(*) FROM symbols WHERE index_run_id = ? AND stable_key IS NULL AND kind <> ?`,
		h.runID, registry.FileCallerKind).Scan(&missing); err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Errorf("%d symbols of a full index have no stable_key", missing)
	}
}
```

Run: `go test ./internal/registry/ ./internal/pipeline/ -run 'StableKey|BackfillStableKeys'`
Expected: FAIL. Compile errors `r.BackfillStableKeys undefined` and SQL errors `no such column: stable_key`.

- [ ] **Step 2: The migration**

Create `internal/store/migrations/NNNN_stable_identity.sql`:

```sql
-- NNNN_stable_identity: a symbol's identity that survives an edit.
--
-- stable_key is the symbol's file, the chain of definitions that contain it,
-- its kind and name, and an ordinal among definitions with the same of all
-- four (internal/registry/stablekey.go). It is not the signature: a changed
-- parameter list keeps the key's group, so an incremental update can keep the
-- row and its id, and every binding and compiler proof that points at it.
-- NULL for rows a resolver pass derived (file callers, mounted routes) and for
-- rows written before this version; registry.BackfillStableKeys fills the
-- latter. Unique per file, so a duplicate is a constraint error the writer
-- handles (replace_inplace.go), never two rows that claim one identity.
ALTER TABLE symbols ADD COLUMN stable_key TEXT;

CREATE UNIQUE INDEX idx_symbols_stable_key
    ON symbols (index_run_id, file_id, stable_key) WHERE stable_key IS NOT NULL;

-- An incremental update now UPDATEs a kept symbol in place instead of deleting
-- and inserting it, so the figures and rollups the insert and delete triggers
-- keep must also follow an update. Same shape as the 0001 triggers, and the
-- same name prefixes, so a bulk load sets them aside with the others
-- (registry/bulkload.go).
CREATE TRIGGER run_stats_symbols_upd AFTER UPDATE OF kind, name, exported, file_id ON symbols
BEGIN UPDATE run_stats SET valid = 0 WHERE index_run_id = NEW.index_run_id AND valid = 1; END;

CREATE TRIGGER file_rollup_symbols_upd AFTER UPDATE OF kind, name, fqn, start_line, end_line, file_id ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
 AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = NEW.index_run_id AND file_id = 0)
BEGIN INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.file_id); END;
```

- [ ] **Step 3: Writer, sink and v1 `ReplaceFile` write the key**

In `internal/registry/writer.go`, replace the symbol statement (lines 440-446) with:

```go
	if err := prep(&st.symbol, `
		INSERT INTO symbols (index_run_id, file_id, kind, name, fqn,
		                     start_line, start_col, end_line, end_col,
		                     signature, doc, exported, confidence, source, param_count, return_type, flags,
		                     stable_key)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		return nil, err
	}
```

Replace `AddSymbol` (lines 125-155) with:

```go
// AddSymbol inserts a symbol with no stable key and returns its rowid, written
// back into s.ID. See AddSymbolKeyed.
func (w *Writer) AddSymbol(ctx context.Context, s *model.Symbol) (int64, error) {
	return w.AddSymbolKeyed(ctx, s, "")
}

// AddSymbolKeyed inserts a symbol under its stable key (StableKeys over the
// whole file's symbols; "" stores NULL) and returns its rowid, written back
// into s.ID.
//
// Invariant 2 is applied to symbols as well as edges even though the schema
// only CHECKs it for edges: "exact" means a compiler proved it, and that is a
// claim about the fact, not about which table it lives in.
func (w *Writer) AddSymbolKeyed(ctx context.Context, s *model.Symbol, stableKey string) (int64, error) {
	if w.failed != nil {
		return 0, w.failed
	}
	if err := validateSymbol(s); err != nil {
		return 0, w.fail(err)
	}
	if err := w.ensureTx(ctx); err != nil {
		return 0, err
	}
	res, err := w.st.symbol.ExecContext(ctx,
		w.runID, s.FileID, string(s.Kind), s.Name, s.FQN,
		s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
		nullString(s.Signature), nullString(s.Doc), boolToInt(s.Exported),
		string(s.Confidence), string(s.Source), int(s.ParamCount), s.ReturnType, s.Flags(),
		nullString(stableKey))
	if err != nil {
		return 0, w.fail(fmt.Errorf("registry: insert symbol %q: %w", s.FQN, err))
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, w.fail(fmt.Errorf("registry: insert symbol %q: read id: %w", s.FQN, err))
	}
	s.ID = id
	return id, w.rotate(ctx)
}
```

In `internal/registry/replace.go`, just before `realID := make(map[int64]int64, len(placeholders))` (line 180), add `keys := StableKeys(file.Path, symbols)`. In the insert loop, append `nullString(keys[i])` as the last argument of `st.symbol.ExecContext(...)`, after `s.Flags()`.

In `internal/pipeline/sink.go`, after `symbols, droppedDupes := collapseDuplicateDeclarations(symbols)` and `s.duplicateSymbols += droppedDupes` (lines 195-196), add:

```go
	// Each symbol's stable key, from the whole file's list: the owner chain
	// and the ordinal depend on its neighbours (registry.StableKeys).
	keys := registry.StableKeys(f.Path, symbols)
```

In the loop below it, replace `id, err := s.writer.AddSymbol(ctx, &sym)` with `id, err := s.writer.AddSymbolKeyed(ctx, &sym, keys[i])`.

- [ ] **Step 4: Stored symbols and the backfill**

Create `internal/registry/stablekey_store.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// storedSymbol is one symbols row of a file, read back as the parser's
// model.Symbol so stable keys and signatures are computed from it exactly as
// from a fresh parse.
type storedSymbol struct {
	ID  int64
	Key sql.NullString
	Sym model.Symbol
}

// loadFileSymbols reads every symbol of one file, in id order.
func loadFileSymbols(ctx context.Context, q rowsQuerier, fileID int64) ([]storedSymbol, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, kind, name, fqn, start_line, start_col, end_line, end_col,
		       COALESCE(signature, ''), COALESCE(doc, ''), exported, confidence, source,
		       param_count, return_type, flags, stable_key
		  FROM symbols WHERE file_id = ? ORDER BY id`, fileID)
	if err != nil {
		return nil, fmt.Errorf("read the file's symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []storedSymbol
	for rows.Next() {
		var st storedSymbol
		var kind, conf, source string
		var exported, params, flags int
		s := &st.Sym
		if err := rows.Scan(&st.ID, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col,
			&s.Signature, &s.Doc, &exported, &conf, &source, &params, &s.ReturnType, &flags, &st.Key); err != nil {
			return nil, err
		}
		s.ID, s.FileID = st.ID, fileID
		s.Kind, s.Confidence, s.Source = model.EntityKind(kind), model.Confidence(conf), model.SourceType(source)
		s.Exported, s.ParamCount = exported == 1, model.Arity(params)
		applySymbolFlags(s, flags)
		out = append(out, st)
	}
	return out, rows.Err()
}

// applySymbolFlags is model.Symbol.Flags read back.
func applySymbolFlags(s *model.Symbol, flags int) {
	s.Private, s.Trait = flags&model.SymbolFlagPrivate != 0, flags&model.SymbolFlagTrait != 0
	s.Singleton, s.Conditional = flags&model.SymbolFlagSingleton != 0, flags&model.SymbolFlagConditional != 0
	s.RefImpl = flags&model.SymbolFlagRefImpl != 0
}

// BackfillStableKeys gives every symbol of a file written before stable keys
// existed the key the write path would have given it, and returns how many it
// set. A file that already holds a keyed symbol is left alone: its unkeyed
// rows are ones a resolver pass derived (file callers, mounted routes), which
// have no key by design. Cheap when there is nothing to do: one indexed probe.
func (r *Registry) BackfillStableKeys(ctx context.Context, runID int64) (int, error) {
	ids, err := r.fileIDs(ctx, `
		SELECT DISTINCT s.file_id FROM symbols s
		 WHERE s.index_run_id = ? AND s.stable_key IS NULL AND s.kind <> ?
		   AND NOT EXISTS (SELECT 1 FROM symbols k WHERE k.file_id = s.file_id AND k.stable_key IS NOT NULL)`,
		runID, FileCallerKind)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	upd, err := tx.PrepareContext(ctx, `UPDATE symbols SET stable_key = ? WHERE id = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: %w", err)
	}
	defer func() { _ = upd.Close() }()
	n := 0
	for _, fid := range ids {
		var path string
		if err := tx.QueryRowContext(ctx, `SELECT path FROM files WHERE id = ?`, fid).Scan(&path); err != nil {
			return 0, fmt.Errorf("registry: backfill stable keys: file %d: %w", fid, err)
		}
		stored, err := loadFileSymbols(ctx, tx, fid)
		if err != nil {
			return 0, fmt.Errorf("registry: backfill stable keys: %s: %w", path, err)
		}
		var syms []model.Symbol
		var sids []int64
		for _, s := range stored {
			if string(s.Sym.Kind) == FileCallerKind {
				continue
			}
			syms = append(syms, s.Sym)
			sids = append(sids, s.ID)
		}
		for i, k := range StableKeys(path, syms) {
			if _, err := upd.ExecContext(ctx, k, sids[i]); err != nil {
				return 0, fmt.Errorf("registry: backfill stable keys: %s: %w", path, err)
			}
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: commit: %w", err)
	}
	return n, nil
}
```

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/registry/ ./internal/pipeline/ -run 'StableKey|BackfillStableKeys' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: `--- PASS` for `TestReplaceFileWritesStableKeys`, `TestBackfillStableKeysFillsPreMigrationFiles`, `TestStableKeyIsUniquePerFile` and `TestFullIndexWritesStableKeys`.

- [ ] **Step 6: Run every test that pins the schema version**

Run: `go test -race ./internal/store/... ./internal/registry/... ./internal/pipeline/... ./internal/cli/...`
Expected: `ok`.
- If a test pins the latest schema version as a literal (`grep -rn 'LatestVersion\|v7\b' internal --include='*_test.go'`), make it follow `store.LatestVersion()`. Report that change.
- `internal/store/markdown_headings_schema_test.go:38` asserts that migration 7 is the first one applied to a v6 database. It stays true.

- [ ] **Step 7: Vet, lint, commit**

```bash
go vet ./... && golangci-lint run ./internal/registry/... ./internal/pipeline/... ./internal/store/...
git add internal/store/migrations/*_stable_identity.sql internal/registry/writer.go internal/registry/replace.go internal/pipeline/sink.go internal/registry/stablekey_store.go internal/registry/stablekey_store_test.go internal/pipeline/stablekey_sink_test.go
git commit -m "store: every symbol carries a stable key, unique per file, and updates to symbols keep figures and rollups fresh"
```

---
## Task 6: In-place `ReplaceFile`: keep the file row and every matched symbol id

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/registry/replace.go` (whole file; `ReplaceFile` at 67, `deleteFileRows` at 266);
>   - `internal/registry/stablekey.go` (Task 4: `StableKeys`, `MatchSymbols`);
>   - `internal/registry/stablekey_store.go` (Task 5: `loadFileSymbols`);
>   - `internal/registry/vectors_inplace.go:89-200`;
>   - `internal/store/migrations/0001_schema.sql:1046-1103` (triggers).
> - Do not touch: `internal/pipeline/*` (Task 7 wires this in), the migration from Task 5.
> - Depends on: Tasks 1, 4, 5. W2's `ApplyFile` will call `ReplaceFile`; if W2 has already landed and moved the body of `ReplaceFile` into `ApplyFile`, apply the same split to the function that now holds the delete-then-insert body. The public options and report below stay the same.
> - Done when: `go test -race ./internal/registry/...` passes, including the four tests below.

**Files:**
- Modify: `internal/registry/replace.go`
- Create: `internal/registry/replace_inplace.go`
- Create: `internal/registry/replace_inplace_test.go`

**Behaviour.** `WithStableIdentity()` asks `ReplaceFile` to update the file in place:
- the `files` row and every symbol that `MatchSymbols` pairs keep their ids;
- edges from other files into a kept symbol survive, so they do not have to be re-resolved;
- a kept symbol whose `SignatureOf` changed loses its incident edges and its bound references, exactly as v1 would; the files that evidenced those edges are reported in `ReplaceReport.Touching`;
- removed symbols are deleted, and the cascade does the rest as in v1.

Without the option nothing changes. `ReplaceFile` falls back to delete-then-insert in two cases:
- the file has no row yet;
- the in-place write hits a UNIQUE constraint. This is the brief's "duplicate → retry with delete+insert and log". The retry sets `ReplaceReport.Fallback`, and the caller logs and counts it (Task 7).

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/replace_inplace_test.go`:

```go
package registry

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func inplaceSym(id int64, kind model.EntityKind, name string, sl, el, params int) model.Symbol {
	return model.Symbol{ID: id, Kind: kind, Name: name, FQN: "a.go:" + name,
		Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, ParamCount: model.Arity(params)}
}

// inplaceFixture: a.go defines Save, Load and Keep; b.go's Caller calls Save
// and Keep, by edges evidenced in b.go.
func inplaceFixture(t *testing.T) (*Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	a := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1),
		inplaceSym(-2, model.KindFunction, "Load", 7, 9, 0),
		inplaceSym(-3, model.KindFunction, "Keep", 11, 13, 0),
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "a1"}, a, nil); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{"Save": a[0].ID, "Load": a[1].ID, "Keep": a[2].ID}
	b := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "Caller", FQN: "b.go:Caller",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 4}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	call := func(dst int64, line int) model.Edge {
		return model.Edge{SrcID: -1, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "b.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "t"}}
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "b.go", Language: "go", ContentHash: "b1"}, b,
		[]model.Edge{call(ids["Save"], 2), call(ids["Keep"], 3)}); err != nil {
		t.Fatal(err)
	}
	ids["Caller"] = b[0].ID
	return r, run.ID, ids
}

func edgeCount(t *testing.T, r *Registry, src, dst int64) int {
	t.Helper()
	var n int
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edges WHERE src_id = ? AND dst_id = ?`, src, dst).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func fileRowID(t *testing.T, r *Registry, runID int64, path string) int64 {
	t.Helper()
	var id int64
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT id FROM files WHERE index_run_id = ? AND path = ?`, runID, path).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReplaceFileInPlaceKeepsIDsAndIncomingEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	fileBefore := fileRowID(t, r, runID, "a.go")
	// Every line moves down by 10, Load goes, Fresh arrives.
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1),
		inplaceSym(-2, model.KindFunction, "Keep", 21, 23, 0),
		inplaceSym(-3, model.KindFunction, "Fresh", 25, 27, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if got := fileRowID(t, r, runID, "a.go"); got != fileBefore {
		t.Errorf("file row id %d, want the kept %d", got, fileBefore)
	}
	if edited[0].ID != ids["Save"] || edited[1].ID != ids["Keep"] {
		t.Errorf("ids written back: Save %d Keep %d, want %d %d", edited[0].ID, edited[1].ID, ids["Save"], ids["Keep"])
	}
	if edited[2].ID <= 0 || edited[2].ID == ids["Load"] {
		t.Errorf("Fresh got id %d; want a new positive id", edited[2].ID)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 1 {
		t.Errorf("Caller -> Save: %d edges, want the 1 kept", n)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Keep"]); n != 1 {
		t.Errorf("Caller -> Keep: %d edges, want the 1 kept", n)
	}
	if rep.Kept != 2 || rep.Removed != 1 || rep.Added != 1 || rep.Fallback {
		t.Errorf("report %+v, want Kept 2 Removed 1 Added 1, no fallback", rep)
	}
	if len(rep.Touching) != 0 {
		t.Errorf("touching %v, want none: no edge reached Load", rep.Touching)
	}
	got := storedKeys(t, r, runID, "a.go")
	want := StableKeys("a.go", edited)
	for i, s := range edited {
		if got[s.ID] != want[i] {
			t.Errorf("%s: stable_key %q, want %q", s.Name, got[s.ID], want[i])
		}
	}
}

func TestReplaceFileInPlaceChangedSignatureDropsItsEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 2), // one more parameter
		inplaceSym(-2, model.KindFunction, "Load", 7, 9, 0),
		inplaceSym(-3, model.KindFunction, "Keep", 11, 13, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if edited[0].ID != ids["Save"] {
		t.Errorf("Save id %d, want the kept %d", edited[0].ID, ids["Save"])
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 0 {
		t.Errorf("Caller -> Save survived a signature change (%d edges)", n)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Keep"]); n != 1 {
		t.Errorf("Caller -> Keep: %d edges, want 1", n)
	}
	if !slices.Equal(rep.Touching, []string{"b.go"}) {
		t.Errorf("touching %v, want [b.go]", rep.Touching)
	}
}

func TestReplaceFileInPlaceFallsBackOnUniqueConflict(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	fileBefore := fileRowID(t, r, runID, "a.go")
	inPlaceFault = func() error { return errors.New("constraint failed: UNIQUE constraint failed: symbols.stable_key") }
	t.Cleanup(func() { inPlaceFault = nil })
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1),
		inplaceSym(-2, model.KindFunction, "Keep", 11, 13, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if !rep.Fallback {
		t.Error("report does not say the update fell back")
	}
	if fileRowID(t, r, runID, "a.go") == fileBefore {
		t.Error("the fallback kept the file row; it should have re-created it")
	}
	if edited[0].ID == ids["Save"] || edited[0].ID <= 0 {
		t.Errorf("Save id %d after a delete-and-insert fallback; want a fresh id", edited[0].ID)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 0 {
		t.Errorf("an edge into the old Save survived the fallback (%d)", n)
	}
}

func TestReplaceFileInPlaceNewFileInserts(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "New", 1, 2, 0)}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "c.go", Language: "go", ContentHash: "c1"}, syms, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if syms[0].ID <= 0 || rep.Fallback || rep.Added != 1 {
		t.Errorf("new file: id %d report %+v; want a positive id, Added 1, no fallback", syms[0].ID, rep)
	}
}

// TestEveryFileChildTableIsClassified: the in-place path keeps the files row,
// so no cascade clears the rows other tables hold for it. Every table with a
// foreign key to files must be cleared by replaceInPlace or be named here with
// the reason it need not be. A new table that is neither fails this test.
func TestEveryFileChildTableIsClassified(t *testing.T) {
	r, _ := newTestRegistry(t)
	handled := map[string]string{
		"symbols":           "matched rows updated, the rest deleted",
		"files_fts_map":     "deleted with its files_fts rows",
		"compiler_coverage": "deleted: the compiler judged the old text",
		"file_edges":        "rollup, rebuilt from file_rollup_dirty",
		"file_symbols":      "rollup, rebuilt from file_rollup_dirty",
		"dep_file_out":      "rollup, rebuilt from file_rollup_dirty",
	}
	for _, t := range perFileTables {
		handled[t] = "deleted by replaceInPlace"
	}
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT DISTINCT m.name FROM sqlite_master m, pragma_foreign_key_list(m.name) k
		 WHERE m.type = 'table' AND k."table" = 'files'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if _, ok := handled[name]; !ok {
			t.Errorf("table %s references files and replaceInPlace does not clear it: add it to perFileTables or to this list with a reason", name)
		}
	}
}
```

Run: `go test ./internal/registry/ -run 'InPlace|FileChildTable'`
Expected: FAIL. Compile errors: `undefined: ReplaceReport`, `WithStableIdentity`, `WithReport`, `inPlaceFault`, `perFileTables`.

- [ ] **Step 2: Options and the split in `ReplaceFile`**

In `internal/registry/replace.go`:

1. Add two fields to `replaceOpts`:

```go
type replaceOpts struct {
	content        string
	hasContent     bool
	allowCommitted bool
	vectors        VectorWriter
	stableIdentity bool
	report         *ReplaceReport
}
```

2. In `ReplaceFile`, replace everything from `removedVectors, err := deleteFileRows(ctx, tx, runID, file.Path)` down to the closing `}` of the symbol insert loop (the line before `for i := range edges {`) with:

```go
	st, err := prepareWriterStmts(ctx, tx)
	if err != nil {
		return err
	}
	var rows replacedRows
	done := false
	if o.stableIdentity {
		if done, err = replaceInPlace(ctx, tx, st, runID, file, symbols, o.report, &rows); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
		}
	}
	if !done {
		if err := replaceByDelete(ctx, tx, st, runID, file, symbols, &rows); err != nil {
			return err
		}
		if o.report != nil {
			o.report.Added = len(symbols)
		}
	}
	removedVectors, realID := rows.removedVectors, rows.realID
	fileID := file.ID
```

The rest of the function (edges, FTS, definitions, vectors, commit) is unchanged. It reads `realID`, `st`, `removedVectors` and `fileID`, which the block above sets from what both paths produce.

3. Add, below `ReplaceFile`:

```go
// replacedRows is what both ways of replacing a file's rows hand the shared
// tail of ReplaceFile: the vectors that went, and each placeholder's row id.
type replacedRows struct {
	removedVectors int64
	realID         map[int64]int64
}

// replaceByDelete is the original replacement: delete the file row (its
// cascade takes every symbol, incident edge and per-file row) and insert it
// and its symbols afresh. Sets file.ID and every symbol's ID and FileID.
func replaceByDelete(ctx context.Context, tx *sql.Tx, st *writerStmts, runID int64,
	file *model.File, symbols []model.Symbol, out *replacedRows) error {
	removedVectors, err := deleteFileRows(ctx, tx, runID, file.Path)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	res, err := st.file.ExecContext(ctx, runID, file.Path, file.Language, file.ContentHash,
		file.SizeBytes, file.ModTimeUnix, defaultParseStatus(file.ParseStatus), nullString(file.ParseError),
		file.DetectedBy)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: insert file: %w", file.Path, err)
	}
	fileID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: read file id: %w", file.Path, err)
	}
	file.ID = fileID
	keys := StableKeys(file.Path, symbols)
	realID := map[int64]int64{}
	for i := range symbols {
		s := &symbols[i]
		placeholder := s.ID
		res, err := st.symbol.ExecContext(ctx,
			runID, fileID, string(s.Kind), s.Name, s.FQN,
			s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(s.Signature), nullString(s.Doc), boolToInt(s.Exported),
			string(s.Confidence), string(s.Source), int(s.ParamCount), s.ReturnType, s.Flags(),
			nullString(keys[i]))
		if err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: insert symbol %q: %w", file.Path, s.FQN, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: read symbol id: %w", file.Path, err)
		}
		s.ID, s.FileID = id, fileID
		if placeholder < 0 {
			realID[placeholder] = id
		}
	}
	out.removedVectors, out.realID = removedVectors, realID
	return nil
}
```

(The old `prepareWriterStmts` call that followed `deleteFileRows` is now the one at the top of the new block. Delete the duplicate.)

- [ ] **Step 3: The in-place path**

Create `internal/registry/replace_inplace.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// WithStableIdentity updates an existing file in place: the files row and
// every symbol MatchSymbols pairs with a new one keep their ids, so edges from
// other files into them survive and need not be re-resolved. Without it,
// ReplaceFile deletes and re-inserts (the v1 behaviour).
func WithStableIdentity() ReplaceOption {
	return func(o *replaceOpts) { o.stableIdentity = true }
}

// WithReport receives what the replacement did.
func WithReport(r *ReplaceReport) ReplaceOption {
	return func(o *replaceOpts) { o.report = r }
}

// ReplaceReport says what one ReplaceFile did to a file's symbols.
type ReplaceReport struct {
	Kept, Removed, Added int
	// Touching is the other files that evidenced an edge into a removed
	// symbol or into a kept one whose signature changed. Those edges are
	// gone, and those files must be resolved again. Set by the in-place path
	// only; after a delete-and-insert the caller still uses
	// EdgeEvidenceTouching, read before the write.
	Touching []string
	// Rereads is the files whose run-wide facts (tables, configuration,
	// client calls, events, routes) changed and must be bound again. Task 16
	// fills it.
	Rereads []string
	// Fallback: the in-place write failed a UNIQUE constraint and the file
	// was deleted and re-inserted instead. The caller logs and counts it.
	Fallback bool
}

// perFileTables hold rows that belong to one file and that the incremental
// path writes afresh after ReplaceFile (writeIncrementalAnalysis,
// writeIncrementalReferences, AddGeneratedFrom, AddSchemaColumns). The v1
// path clears them by deleting the files row; the in-place path keeps the row
// and clears them itself. TestEveryFileChildTableIsClassified keeps this list
// complete.
var perFileTables = []string{
	"symbol_references", "file_imports", "table_accesses", "config_usages", "client_calls",
	"infra_units", "infra_keys", "infra_problems", "generated_from", "schema_columns",
}

// inPlaceFault, when set, is called after the matched rows are updated and its
// error treated as the write's. Tests use it to force the UNIQUE fallback.
var inPlaceFault func() error

// replaceInPlace updates an existing file's rows in place. It reports false,
// with nothing written, when the file has no row yet or when the write failed
// a UNIQUE constraint (then rep.Fallback is set); the caller then deletes and
// inserts. Sets file.ID and every symbol's ID and FileID when it reports true.
func replaceInPlace(ctx context.Context, tx *sql.Tx, st *writerStmts, runID int64,
	file *model.File, symbols []model.Symbol, rep *ReplaceReport, out *replacedRows) (bool, error) {
	var fileID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM files WHERE index_run_id = ? AND path = ?`,
		runID, file.Path).Scan(&fileID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the file row: %w", err)
	}
	saved := make([]int64, len(symbols))
	for i := range symbols {
		saved[i] = symbols[i].ID
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT replace_inplace`); err != nil {
		return false, fmt.Errorf("savepoint: %w", err)
	}
	var local ReplaceReport
	err = inPlaceRows(ctx, tx, st, runID, fileID, file, symbols, &local, out)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `RELEASE replace_inplace`); err != nil {
			return false, fmt.Errorf("release savepoint: %w", err)
		}
		file.ID = fileID
		if rep != nil {
			*rep = local
		}
		return true, nil
	}
	if _, rbErr := tx.ExecContext(ctx, `ROLLBACK TO replace_inplace`); rbErr != nil {
		return false, fmt.Errorf("%w (and rolling back: %v)", err, rbErr)
	}
	if _, relErr := tx.ExecContext(ctx, `RELEASE replace_inplace`); relErr != nil {
		return false, fmt.Errorf("release savepoint: %w", relErr)
	}
	if !isUniqueViolation(err) {
		return false, err
	}
	for i := range symbols {
		symbols[i].ID, symbols[i].FileID = saved[i], 0
	}
	*out = replacedRows{}
	if rep != nil {
		*rep = ReplaceReport{Fallback: true}
	}
	return false, nil
}

// isUniqueViolation: SQLite's UNIQUE constraint error, as modernc reports it.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func inPlaceRows(ctx context.Context, tx *sql.Tx, st *writerStmts, runID, fileID int64,
	file *model.File, symbols []model.Symbol, rep *ReplaceReport, out *replacedRows) error {
	stored, err := loadFileSymbols(ctx, tx, fileID)
	if err != nil {
		return err
	}
	// Rows with no key were derived by a resolver pass (file callers, mounted
	// routes). The pass that follows derives them again, as after v1.
	var old []model.Symbol
	var oldIDs, gone []int64
	for _, s := range stored {
		if !s.Key.Valid {
			gone = append(gone, s.ID)
			continue
		}
		old = append(old, s.Sym)
		oldIDs = append(oldIDs, s.ID)
	}
	m := MatchSymbols(file.Path, old, symbols)
	for _, i := range m.Removed {
		gone = append(gone, oldIDs[i])
	}
	var changed []int64
	for _, p := range m.Pairs {
		if SignatureOf(old[p[0]]) != SignatureOf(symbols[p[1]]) {
			changed = append(changed, oldIDs[p[0]])
		}
	}
	affected := append(append([]int64(nil), gone...), changed...)

	// Who loses an edge, read before anything is deleted.
	touching, err := evidenceFilesInto(ctx, tx, runID, file.Path, affected)
	if err != nil {
		return err
	}
	removedVectors, err := fileVectorCount(ctx, tx, runID, file.Path)
	if err != nil {
		return err
	}
	if err := deleteDefinitionRows(ctx, tx, runID, file.Path); err != nil {
		return err
	}
	affectedJSON, changedJSON, goneJSON := jsonIDs(affected), jsonIDs(changed), jsonIDs(gone)
	steps := []struct {
		what string
		q    string
		args []any
	}{
		{"delete fts rows", `DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`, []any{fileID}},
		{"delete fts map", `DELETE FROM files_fts_map WHERE file_id = ?`, []any{fileID}},
		{"delete edges evidenced by file", `DELETE FROM edges WHERE index_run_id = ? AND evidence_file = ?`, []any{runID, file.Path}},
		{"delete edges of changed signatures", `
			DELETE FROM edges WHERE index_run_id = ?
			   AND (src_id IN (SELECT value FROM json_each(?)) OR dst_id IN (SELECT value FROM json_each(?)))`,
			[]any{runID, changedJSON, changedJSON}},
		// Same reset as deleteFileRows, for the same reason (see there), over
		// the symbols that go or whose signature changed.
		{"un-resolve references", `
			UPDATE symbol_references
			   SET resolution = 'pending', resolved_symbol_id = NULL,
			       resolution_source = '', prior_resolution = ''
			 WHERE resolved_symbol_id IN (SELECT value FROM json_each(?))`, []any{affectedJSON}},
		{"delete vectors", `DELETE FROM symbol_embeddings WHERE symbol_id IN (SELECT id FROM symbols WHERE file_id = ?)`, []any{fileID}},
		{"delete test coverage", `DELETE FROM symbol_coverage WHERE symbol_id IN (SELECT id FROM symbols WHERE file_id = ?)`, []any{fileID}},
		{"delete compiler coverage", `DELETE FROM compiler_coverage WHERE file_id = ?`, []any{fileID}},
	}
	for _, t := range perFileTables {
		steps = append(steps, struct {
			what string
			q    string
			args []any
		}{"clear " + t, `DELETE FROM ` + t + ` WHERE file_id = ?`, []any{fileID}})
	}
	steps = append(steps,
		struct {
			what string
			q    string
			args []any
		}{"delete removed symbols", `DELETE FROM symbols WHERE id IN (SELECT value FROM json_each(?))`, []any{goneJSON}},
		struct {
			what string
			q    string
			args []any
		}{"update file", `
			UPDATE files SET language = ?, content_hash = ?, size_bytes = ?, mod_time_unix = ?,
			       parse_status = ?, parse_error = ?, detected_by = ?
			 WHERE id = ?`,
			[]any{file.Language, file.ContentHash, file.SizeBytes, file.ModTimeUnix,
				defaultParseStatus(file.ParseStatus), nullString(file.ParseError), file.DetectedBy, fileID}},
	)
	for _, s := range steps {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return fmt.Errorf("%s: %w", s.what, err)
		}
	}

	// Matched rows, in two phases: first out of the way of every UNIQUE index
	// (a negative start line and no key are never taken), then to their final
	// values, so two kept symbols that swap lines or keys never collide.
	for _, p := range m.Pairs {
		if _, err := tx.ExecContext(ctx,
			`UPDATE symbols SET start_line = -id, stable_key = NULL WHERE id = ?`, oldIDs[p[0]]); err != nil {
			return fmt.Errorf("park symbol %d: %w", oldIDs[p[0]], err)
		}
	}
	keys := StableKeys(file.Path, symbols)
	realID := map[int64]int64{}
	for _, p := range m.Pairs {
		s, id := &symbols[p[1]], oldIDs[p[0]]
		if _, err := tx.ExecContext(ctx, `
			UPDATE symbols SET kind = ?, name = ?, fqn = ?, start_line = ?, start_col = ?, end_line = ?, end_col = ?,
			       signature = ?, doc = ?, exported = ?, confidence = ?, source = ?, param_count = ?,
			       return_type = ?, flags = ?, stable_key = ?
			 WHERE id = ?`,
			string(s.Kind), s.Name, s.FQN, s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(s.Signature), nullString(s.Doc), boolToInt(s.Exported), string(s.Confidence), string(s.Source),
			int(s.ParamCount), s.ReturnType, s.Flags(), nullString(keys[p[1]]), id); err != nil {
			return fmt.Errorf("update symbol %q: %w", s.FQN, err)
		}
		if s.ID < 0 {
			realID[s.ID] = id
		}
		s.ID, s.FileID = id, fileID
	}
	if inPlaceFault != nil {
		if err := inPlaceFault(); err != nil {
			return err
		}
	}
	for _, i := range m.Added {
		s := &symbols[i]
		res, err := st.symbol.ExecContext(ctx,
			runID, fileID, string(s.Kind), s.Name, s.FQN,
			s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(s.Signature), nullString(s.Doc), boolToInt(s.Exported),
			string(s.Confidence), string(s.Source), int(s.ParamCount), s.ReturnType, s.Flags(),
			nullString(keys[i]))
		if err != nil {
			return fmt.Errorf("insert symbol %q: %w", s.FQN, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("read symbol id: %w", err)
		}
		if s.ID < 0 {
			realID[s.ID] = id
		}
		s.ID, s.FileID = id, fileID
	}
	// The figures and rollups the files triggers would have invalidated.
	if _, err := tx.ExecContext(ctx,
		`UPDATE run_stats SET valid = 0 WHERE index_run_id = ? AND valid = 1`, runID); err != nil {
		return fmt.Errorf("invalidate run stats: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM index_runs WHERE id = ? AND committed = 1)`,
		runID, fileID, runID); err != nil {
		return fmt.Errorf("mark rollup dirty: %w", err)
	}
	*rep = ReplaceReport{Kept: len(m.Pairs), Removed: len(m.Removed), Added: len(m.Added), Touching: touching}
	out.removedVectors, out.realID = removedVectors, realID
	return nil
}

// evidenceFilesInto is the files other than path whose edges have an endpoint
// in ids, sorted.
func evidenceFilesInto(ctx context.Context, tx *sql.Tx, runID int64, path string, ids []int64) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	js := jsonIDs(ids)
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT evidence_file FROM edges
		 WHERE index_run_id = ? AND evidence_file <> ?
		   AND (src_id IN (SELECT value FROM json_each(?)) OR dst_id IN (SELECT value FROM json_each(?)))`,
		runID, path, js, js)
	if err != nil {
		return nil, fmt.Errorf("files evidencing edges into the file: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	slices.Sort(out)
	return out, rows.Err()
}
```

Notes for the executor:
- `jsonIDs` (structure.go:444) gives `[]` for an empty slice, and `json_each('[]')` gives no rows, so empty sets are safe.
- If golangci-lint objects to the repeated anonymous struct type, declare `type sqlStep struct{ what, q string; args []any }` once and use it in all three places.
- `file_rollup_dirty` holds `(index_run_id, file_id)` rows; the whole-run marker is `file_id = 0`, and inserting a per-file row while a whole-run marker exists is harmless (`INSERT OR IGNORE`, and the rebuild sums the whole run anyway).

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/registry/ -run 'InPlace|FileChildTable|StableKey' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: `--- PASS` for all six tests (four new, plus Task 5's two `ReplaceFile` key tests).

- [ ] **Step 5: Vet and the whole package**

Run: `go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/...`
Expected: `ok`. Nothing passes `WithStableIdentity` yet, so the pipeline is unchanged.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/replace.go internal/registry/replace_inplace.go internal/registry/replace_inplace_test.go
git commit -m "registry: ReplaceFile can update a file in place, keeping the ids of definitions that survive an edit"
```

---

## Task 7: Wire engine v2 into `Incremental`; equivalence over both engines

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/incremental.go:299-480` (`Incremental`, the `ReplaceFile` call at ~447);
>   - `internal/pipeline/reresolve.go:90-160` (`reresolvePlan`, `planReresolve`), `:270-290` (where `p.touching` is read);
>   - `internal/pipeline/engine.go` (Task 3);
>   - `internal/pipeline/identity_equivalence_test.go` (Task 3: `syncWith`, `checkEquivalent`);
>   - `internal/pipeline/reresolve_equivalence_test.go:93` (`equivalenceCases`) and `:430-448` (the pinned test).
> - Do not touch: `internal/registry/*` (Tasks 5-6 own it).
> - Depends on: Tasks 3, 5, 6. W0 Task "equivalence oracle" if it has landed: then also run its mutation fuzz with `Engine: EngineV2` (one extra line in its table; see Step 5).
> - Done when: `go test -race ./internal/pipeline/...` passes with `TestIncrementalEquivalenceV2` and `TestIncrementalReResolvesOnlyWhatChangedV2`.

**Files:**
- Modify: `internal/pipeline/incremental.go`
- Modify: `internal/pipeline/reresolve.go`
- Modify: `internal/pipeline/identity_equivalence_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/pipeline/identity_equivalence_test.go`:

```go
// TestIncrementalEquivalenceV2: every case the v1 engine is held to, under v2.
func TestIncrementalEquivalenceV2(t *testing.T) {
	for _, tc := range equivalenceCases {
		t.Run(tc.name, func(t *testing.T) {
			checkEquivalent(t, tc.tree, tc.ops, EngineV2)
		})
	}
	for _, tc := range signatureFlagCases {
		t.Run("flag/"+tc.name, func(t *testing.T) {
			checkEquivalent(t, tc.tree, tc.ops, EngineV2)
		})
	}
}

// TestIncrementalReResolvesOnlyWhatChangedV2 is the v2 twin of the pinned v1
// test: a body-only edit keeps B's id, so a.go's edge into B survives and only
// b.go is resolved again.
func TestIncrementalReResolvesOnlyWhatChangedV2(t *testing.T) {
	tree := map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	}
	for i := 0; i < 20; i++ {
		tree["u"+string(rune('a'+i))+".go"] = "package p\n\nfunc U" + string(rune('A'+i)) + "() {}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.write("b.go", "package p\n\nfunc B() { _ = 1 }\n")
	stats := h.syncWith(EngineV2)
	if stats.ReResolved != 1 {
		t.Errorf("re-resolved %d files after a body edit to b.go under v2, want 1 (b.go)", stats.ReResolved)
	}
	if stats.IdentityFallbacks != 0 {
		t.Errorf("%d identity fallbacks, want 0", stats.IdentityFallbacks)
	}
}
```

If `equivalenceCases` or `signatureFlagCases` name their fields differently from `name`, `tree`, `ops`, use the real names (check `reresolve_equivalence_test.go:93` and Task 3's file).

Run: `go test ./internal/pipeline/ -run 'V2$'`
Expected: FAIL. Compile error `stats.IdentityFallbacks undefined`.

- [ ] **Step 2: Stats field**

In `internal/pipeline/incremental.go`, add to `IncrementalStats` (lines 55-76), after `ReResolved`:

```go
	// IdentityFallbacks counts files the v2 engine could not update in place
	// (a UNIQUE conflict) and deleted and re-inserted instead. Each is logged.
	IdentityFallbacks int
```

- [ ] **Step 3: Plan without the pre-read under v2**

In `internal/pipeline/reresolve.go`, change `planReresolve` to take the engine:

```go
func planReresolve(ctx context.Context, reg *registry.Registry, runID int64, changes []FileChange, engine Engine) (*reresolvePlan, error) {
```

and replace the `EdgeEvidenceTouching` call with:

```go
	// v1 reads, before the cascade, every file with an edge into a changed or
	// deleted file. v2 keeps the ids of surviving definitions, so for a changed
	// file ReplaceFile reports exactly the files that lost an edge
	// (ReplaceReport.Touching, added by notePlaced); only deleted files are
	// read here.
	pre := old
	if engine.V2() {
		pre = nil
		for _, path := range old {
			if p.kinds[path] == ChangeDeleted {
				pre = append(pre, path)
			}
		}
	}
	if p.touching, err = reg.EdgeEvidenceTouching(ctx, runID, pre); err != nil {
		return nil, err
	}
```

Add below `noteWritten`:

```go
// notePlaced adds the files a v2 in-place replacement reported as having lost
// an edge, to be resolved again with the rest.
func (p *reresolvePlan) notePlaced(rep registry.ReplaceReport) {
	p.touching = append(p.touching, rep.Touching...)
}
```

Update the callers:
- `incremental.go:351` becomes `planReresolve(ctx, reg, runID, changes, opts.Engine)`;
- `incremental_slices.go:233` (the uncommitted scaling work, if it has been committed) becomes `planReresolve(ctx, reg, runID, nil, EngineV1)`. That call plans a backlog step with no changes, so the engine does not matter there.

If `EdgeEvidenceTouching` does not return early on an empty `paths` slice, the loop `for start := 0; start < len(paths); ...` makes no query and returns an empty result. That is already the case (reresolve.go:172-180).

- [ ] **Step 4: Pass the options and read the report**

In `Incremental`, where `replaceOpts` is built (~433), add after the `WithVectors` block:

```go
			var placed registry.ReplaceReport
			if opts.Engine.V2() {
				replaceOpts = append(replaceOpts, registry.WithStableIdentity(), registry.WithReport(&placed))
			}
```

Right after the `reg.ReplaceFile(...)` error check, add:

```go
			if placed.Fallback {
				stats.IdentityFallbacks++
				slog.Warn("incremental: could not keep definition ids; replaced the file whole",
					"path", f.Path)
			}
			if plan != nil {
				plan.notePlaced(placed)
			}
```

Add `"log/slog"` to the imports if it is not there.

Before the per-file loop starts (just after `planReresolve` returns, ~352), add the one-time backfill so a run indexed before Task 5 is keyed:

```go
	if opts.Engine.V2() {
		if _, err := reg.BackfillStableKeys(ctx, runID); err != nil {
			return stats, fmt.Errorf("stable keys: %w", err)
		}
	}
```

It must run before any `ReplaceFile`: a pre-migration file has only NULL keys, and Task 6 treats unkeyed rows as derived, so they would all be deleted. The update would still be correct, but it would keep no ids.

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/pipeline/ -run 'Equivalence|ReResolvesOnlyWhatChanged|SignatureFlag' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok` and no `--- FAIL`. Both the v1 pinned test (2) and the v2 twin (1) pass.

If a v2 equivalence case fails, the diff names the edge. The usual cause is an edge that depended on something other than the target's signature. Example: an import alias in the target file that a reference in another file resolved through. Fix it by adding that fact to `SignatureOf`'s comparison in `inPlaceRows`: treat a changed import list of the file as "every kept symbol changed". Do not weaken the test. Report the fix.

If W0's mutation fuzz exists (`internal/pipeline/equivalence_fuzz_test.go` or as named by W0), add `EngineV2` to its engine list and run:
- command: `go test ./internal/pipeline/ -run Fuzz -fuzz=FuzzIncrementalEquivalence -fuzztime=60s`;
- expected: no failure.

- [ ] **Step 6: Vet, race, commit**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/... ./internal/cli/...`
Expected: `ok`.

```bash
git add internal/pipeline/incremental.go internal/pipeline/reresolve.go internal/pipeline/identity_equivalence_test.go
git commit -m "incremental: under index.incremental_engine v2 an edit keeps definition ids and re-resolves only files that lost an edge"
```

---
## Task 8: Go only — keep the file's own compiler edges on unchanged lines

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/registry/replace_inplace.go` (Task 6);
>   - `internal/registry/resolve_write.go:170-200` (`insertEdgesSQL`);
>   - `internal/pipeline/incremental.go:505-535` (where `CheckGoTypes` runs, or is owed to a later pass);
>   - `internal/pipeline/gotypes.go:29-70`;
>   - `internal/store/migrations/0001_schema.sql:176-205` (edges, `prior_confidence`/`prior_source`).
> - Do not touch: the SCIP restore path (`compilerrestore.go`, `scipimport/*`). Correction 4: a changed file's SCIP document is stale, so its rows must not be kept.
> - Depends on: Tasks 6, 7. **W2 `ApplyFile`**: if it has landed, the keep-and-relocate block goes inside `ApplyFile`'s transaction at the point where Task 6's steps run. Its contract stays the same.
> - Done when: `go test -race ./internal/registry/... ./internal/pipeline/...` passes, including `TestLineMap*`, `TestReplaceFileInPlaceKeepsGoCompilerEdges*` and `TestGoCompilerEdgesKeptAreReJudged`.

**Why this is sound only with the type check behind it.** A call on an unchanged line can still bind differently after an edit elsewhere in the file. For example, the receiver's type may be declared on a changed line. So a kept row is only provisional:
- `CheckGoTypes` re-judges every Go file and retracts what it no longer proves (`gotypes.go:40-48`).
- If the type check does not complete in the same pass, Step 5 turns every kept row back into the resolver's own claim, or deletes it.
- Kept rows have `prior_confidence`/`prior_source` cleared. The heuristic re-resolve then refills them through the `ON CONFLICT` clause of Step 3, so the row ends exactly as a full index leaves it: the heuristic claim, upgraded by the compiler.

**Files:**
- Create: `internal/registry/linemap.go`, `internal/registry/linemap_test.go`
- Modify: `internal/registry/replace_inplace.go`, `internal/registry/replace_inplace_test.go`
- Modify: `internal/registry/resolve_write.go`
- Create: `internal/registry/keptedges.go`
- Modify: `internal/pipeline/incremental.go`
- Create: `internal/pipeline/gotypes_keep_test.go`

- [ ] **Step 1: Line map — failing test**

Create `internal/registry/linemap_test.go`:

```go
package registry

import "testing"

func TestLineMapPrefixAndSuffix(t *testing.T) {
	old := "a\nb\nc\nd\ne\n"
	cur := "a\nb\nX\nY\nd\ne\n" // c became X and Y
	m := NewLineMap(old, cur)
	for _, tc := range []struct{ old, want int }{
		{1, 1}, {2, 2}, // prefix
		{3, -1},        // changed
		{4, 5}, {5, 6}, // suffix, shifted by one
		{0, -1}, {9, -1},
	} {
		if got := m.Map(tc.old); got != tc.want {
			t.Errorf("Map(%d) = %d, want %d", tc.old, got, tc.want)
		}
	}
}

func TestLineMapIdenticalAndEmpty(t *testing.T) {
	if got := NewLineMap("a\nb\n", "a\nb\n").Map(2); got != 2 {
		t.Errorf("identical: Map(2) = %d, want 2", got)
	}
	if got := NewLineMap("", "a\n").Map(1); got != -1 {
		t.Errorf("from empty: Map(1) = %d, want -1", got)
	}
}
```

Run: `go test ./internal/registry/ -run TestLineMap`
Expected: FAIL. `undefined: NewLineMap`.

- [ ] **Step 2: Line map — implementation**

Create `internal/registry/linemap.go`:

```go
package registry

import "strings"

// LineMap maps a line of a file's old text to the same line in its new text,
// for lines in the common prefix or the common suffix of the two; any other
// line is changed and maps to -1. Lines are 1-based, as symbols and edges
// store them. Deliberately not a diff: a line between two edits is reported
// changed, which only costs a re-derivation, never a wrong row.
type LineMap struct {
	prefix, oldLen, newLen, suffix int
}

// NewLineMap compares the two texts line by line.
func NewLineMap(old, cur string) LineMap {
	o, n := splitLines(old), splitLines(cur)
	p := 0
	for p < len(o) && p < len(n) && o[p] == n[p] {
		p++
	}
	s := 0
	for s < len(o)-p && s < len(n)-p && o[len(o)-1-s] == n[len(n)-1-s] {
		s++
	}
	return LineMap{prefix: p, oldLen: len(o), newLen: len(n), suffix: s}
}

// Map returns line's number in the new text, or -1.
func (m LineMap) Map(line int) int {
	switch {
	case line < 1 || line > m.oldLen:
		return -1
	case line <= m.prefix:
		return line
	case line > m.oldLen-m.suffix:
		return line + m.newLen - m.oldLen
	}
	return -1
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
```

Run: `go test ./internal/registry/ -run TestLineMap -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: `--- PASS: TestLineMapPrefixAndSuffix`, `--- PASS: TestLineMapIdenticalAndEmpty`.

- [ ] **Step 3: Keep and relocate in `inPlaceRows`; let the resolver refill the prior**

In `internal/registry/replace_inplace.go`:

1. Add the option and a report field:

```go
// WithKeptGoCompilerEdges keeps, for a Go file updated in place, the
// compiler-proven edges it evidences on lines the edit did not touch, moved to
// their new line numbers. old is the file's previous text. The caller
// promises the Go type check re-judges them in the same pass, or calls
// RevertKeptCompilerEdges (keptedges.go).
func WithKeptGoCompilerEdges() ReplaceOption {
	return func(o *replaceOpts) { o.keepGoCompiler = true }
}
```

   Add `keepGoCompiler bool` to `replaceOpts` in `replace.go`, and `KeptCompilerEdges []int64` to `ReplaceReport`, with the comment `// edge ids kept by WithKeptGoCompilerEdges`. Pass `o.keepGoCompiler` into `replaceInPlace` and on to `inPlaceRows` as a new last parameter, `keepGo bool`.

2. In `inPlaceRows`, just before the `steps` list is built, add the block below.
   `inPlaceRows` needs the new text. Add a `content string, hasContent bool` pair to the parameters of `replaceInPlace` and `inPlaceRows`, fed from `o.content, o.hasContent`:

```go
	var kept []int64
	if keepGo && hasContent && file.Language == "go" {
		if kept, err = keepGoCompilerEdges(ctx, tx, runID, fileID, file.Path, content, affected); err != nil {
			return err
		}
	}
	keptJSON := jsonIDs(kept)
```

3. Change the step `"delete edges evidenced by file"` to spare the kept rows:

```go
		{"delete edges evidenced by file", `
			DELETE FROM edges WHERE index_run_id = ? AND evidence_file = ?
			   AND id NOT IN (SELECT value FROM json_each(?))`, []any{runID, file.Path, keptJSON}},
```

4. Set `KeptCompilerEdges: kept` in the final `*rep = ReplaceReport{...}`.

5. Add the function:

```go
// keepGoCompilerEdges keeps the file's compiler edges whose line survived the
// edit and whose endpoints are kept with an unchanged signature, moves them
// to their new lines (in two phases, past the UNIQUE key), and clears their
// prior claim so the heuristic pass that follows records its own (see
// insertEdgesSQL). Returns the kept edge ids.
func keepGoCompilerEdges(ctx context.Context, tx *sql.Tx, runID, fileID int64, path, content string,
	affected []int64) ([]int64, error) {
	var old string
	err := tx.QueryRowContext(ctx, `
		SELECT t.content FROM files_fts t JOIN files_fts_map m ON m.fts_rowid = t.rowid
		 WHERE m.file_id = ?`, fileID).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the file's previous text: %w", err)
	}
	lm := NewLineMap(old, content)
	aff := jsonIDs(affected)
	rows, err := tx.QueryContext(ctx, `
		SELECT id, evidence_line FROM edges
		 WHERE index_run_id = ? AND evidence_file = ? AND source = 'compiler'
		   AND src_id NOT IN (SELECT value FROM json_each(?))
		   AND dst_id NOT IN (SELECT value FROM json_each(?))`, runID, path, aff, aff)
	if err != nil {
		return nil, fmt.Errorf("read the file's compiler edges: %w", err)
	}
	type move struct {
		id   int64
		line int
	}
	var moves []move
	for rows.Next() {
		var id int64
		var line int
		if err := rows.Scan(&id, &line); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if nl := lm.Map(line); nl > 0 {
			moves = append(moves, move{id, nl})
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var kept []int64
	for _, mv := range moves {
		if _, err := tx.ExecContext(ctx, `UPDATE edges SET evidence_line = -id WHERE id = ?`, mv.id); err != nil {
			return nil, fmt.Errorf("park edge %d: %w", mv.id, err)
		}
	}
	for _, mv := range moves {
		if _, err := tx.ExecContext(ctx, `
			UPDATE edges SET evidence_line = ?, prior_confidence = '', prior_source = '' WHERE id = ?`,
			mv.line, mv.id); err != nil {
			return nil, fmt.Errorf("move edge %d: %w", mv.id, err)
		}
		kept = append(kept, mv.id)
	}
	return kept, nil
}
```

6. In `internal/registry/resolve_write.go`, make `insertEdgesSQL` record the resolver's claim on a kept compiler row instead of dropping it. Replace the final `return b.String()` with:

```go
	// A compiler row already at this key was kept across an edit
	// (WithKeptGoCompilerEdges) with its prior claim cleared: record the
	// resolver's claim there, exactly as UpgradeEdges records it when a
	// compiler upgrades a heuristic row. Any other conflict is ignored, as
	// before.
	b.WriteString(` ON CONFLICT (index_run_id, src_id, dst_id, kind, evidence_file, evidence_line)
		DO UPDATE SET prior_confidence = excluded.confidence, prior_source = excluded.source
		 WHERE edges.source = 'compiler' AND edges.prior_confidence = '' AND excluded.source <> 'compiler'`)
	return b.String()
```

   If SQLite rejects the conflict target (`ON CONFLICT clause does not match any PRIMARY KEY or UNIQUE constraint`), read the edges UNIQUE constraint in `0001_schema.sql` (it follows the column list) and copy its column list exactly.

- [ ] **Step 4: Registry test for keep, move and refill**

Append to `internal/registry/replace_inplace_test.go`:

```go
func TestReplaceFileInPlaceKeepsNoGoCompilerEdgeBetweenEdits(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	oldText := "package p\n\nfunc F() {\n\tG()\n\tH()\n}\n\nfunc G() {}\n\nfunc H() {}\n"
	syms := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 3, 6, 0),
		inplaceSym(-2, model.KindFunction, "G", 8, 8, 0),
		inplaceSym(-3, model.KindFunction, "H", 10, 10, 0),
	}
	exact := func(dst int64, line int) model.Edge {
		return model.Edge{SrcID: -1, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceCompiler, Detail: "go/types"}}
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms,
		[]model.Edge{exact(-2, 4), exact(-3, 5)}, WithContent(oldText)); err != nil {
		t.Fatal(err)
	}
	// A comment above F: every line moves down one; the G() line is unchanged
	// text, the H() line is edited.
	newText := "package p\n\n// F calls.\nfunc F() {\n\tG()\n\tH(1)\n}\n\nfunc G() {}\n\nfunc H() {}\n"
	cur := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 4, 7, 0),
		inplaceSym(-2, model.KindFunction, "G", 9, 9, 0),
		inplaceSym(-3, model.KindFunction, "H", 11, 11, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, cur, nil,
		WithContent(newText), WithStableIdentity(), WithKeptGoCompilerEdges(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	// The call lines sit between two edits (the comment added above F and
	// the H() line), so the prefix/suffix map keeps neither.
	if len(rep.KeptCompilerEdges) != 0 {
		t.Fatalf("kept %v; the call lines sit between two edits and must not be kept", rep.KeptCompilerEdges)
	}
}

func TestReplaceFileInPlaceKeepsGoCompilerEdgesInTheSuffix(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	oldText := "package p\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n"
	syms := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 3, 5, 0),
		inplaceSym(-2, model.KindFunction, "G", 7, 7, 0),
	}
	edge := model.Edge{SrcID: -1, DstID: -2, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
		Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 4}},
			Source: model.SourceCompiler, Detail: "go/types"}}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms,
		[]model.Edge{edge}, WithContent(oldText)); err != nil {
		t.Fatal(err)
	}
	// Only the package clause changes, so everything after line 1 is suffix,
	// shifted by one (a blank line was added).
	newText := "package p // edited\n\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n"
	cur := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 4, 6, 0),
		inplaceSym(-2, model.KindFunction, "G", 8, 8, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, cur, nil,
		WithContent(newText), WithStableIdentity(), WithKeptGoCompilerEdges(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if len(rep.KeptCompilerEdges) != 1 {
		t.Fatalf("kept %v, want the one call edge", rep.KeptCompilerEdges)
	}
	var line int
	var prior string
	if err := r.db.QueryRowContext(ctx, `SELECT evidence_line, prior_confidence FROM edges WHERE id = ?`,
		rep.KeptCompilerEdges[0]).Scan(&line, &prior); err != nil {
		t.Fatal(err)
	}
	if line != 5 || prior != "" {
		t.Errorf("kept edge at line %d prior %q, want line 5 and no prior", line, prior)
	}
}
```

Run: `go test -race ./internal/registry/ -run 'KeepsGoCompilerEdges|InPlace|LineMap' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: every test PASS.

- [ ] **Step 5: Revert when the type check does not complete**

Create `internal/registry/keptedges.go`:

```go
package registry

import (
	"context"
	"fmt"
)

// RevertKeptCompilerEdges undoes WithKeptGoCompilerEdges for edges no type
// check re-judged: a row the resolver also claimed becomes that claim again,
// and a row only the compiler had is deleted. The run is then what a full
// index without a type check holds. Returns how many rows changed.
func (r *Registry) RevertKeptCompilerEdges(ctx context.Context, runID int64, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	js := jsonIDs(ids)
	a, err := tx.ExecContext(ctx, `
		UPDATE edges SET confidence = prior_confidence, source = prior_source,
		       prior_confidence = '', prior_source = ''
		 WHERE index_run_id = ? AND source = 'compiler' AND prior_confidence <> ''
		   AND id IN (SELECT value FROM json_each(?))`, runID, js)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: %w", err)
	}
	d, err := tx.ExecContext(ctx, `
		DELETE FROM edges WHERE index_run_id = ? AND source = 'compiler' AND prior_confidence = ''
		   AND id IN (SELECT value FROM json_each(?))`, runID, js)
	if err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: revert kept edges: commit: %w", err)
	}
	n1, _ := a.RowsAffected()
	n2, _ := d.RowsAffected()
	return int(n1 + n2), nil
}
```

`detail` is left as the compiler wrote it. If W0's digest includes `detail`, also set `detail = NULL` in the UPDATE, and report that.

In `internal/pipeline/incremental.go`:
- Declare `var keptCompiler []int64` before the per-file loop.
- Where Task 7 added the v2 options, add `registry.WithKeptGoCompilerEdges()` when `opts.Engine.V2() && opts.Root != ""`.
- After `ReplaceFile`, `keptCompiler = append(keptCompiler, placed.KeptCompilerEdges...)`.
- Change the type-check block at ~529 to:

```go
			} else {
				checked := false
				if opts.Root != "" {
					out := CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: opts.Root})
					checked = out.Ran && out.Err == nil
				}
				if !checked {
					if _, err := reg.RevertKeptCompilerEdges(ctx, runID, keptCompiler); err != nil {
						return stats, fmt.Errorf("revert kept compiler edges: %w", err)
					}
				}
				keptCompiler = nil
				_, _ = MountGoRouters(ctx, reg, runID)
				_ = backlog.save(nil, false)
			}
```

- In the branch above it, where the type check is recorded as owed (`backlog.save(left, true)`), also revert: add `_, _ = reg.RevertKeptCompilerEdges(ctx, runID, keptCompiler)` before the `if err := backlog.save(...)`. Return the error if it fails, as the other branch does.
- Finally, if `goTouched || owesTypes` is false while `keptCompiler` is non-empty, revert too. A Go file was replaced, so `goTouched` should be true; the guard keeps the invariant local. Add after the `if goTouched || owesTypes { ... }` block:

```go
		if len(keptCompiler) > 0 {
			if _, err := reg.RevertKeptCompilerEdges(ctx, runID, keptCompiler); err != nil {
				return stats, fmt.Errorf("revert kept compiler edges: %w", err)
			}
			keptCompiler = nil
		}
```

If the uncommitted `incremental_slices.go` (its `CheckGoTypes` call at line 263) has been committed and is the live path, apply the same three changes there.

- [ ] **Step 6: Pipeline test with the real type checker**

Create `internal/pipeline/gotypes_keep_test.go`. Find the helper the existing Go type-check tests use to skip without a `go` toolchain (`grep -rn "LookPath(\"go\")\|skipWithoutGo" internal/pipeline/*_test.go`) and call it first:

```go
package pipeline

import (
	"context"
	"testing"
)

// TestGoCompilerEdgesKeptAreReJudged: under v2 with the type check, an edit
// that leaves a call line unchanged ends in exactly the edges a full index
// with the type check has.
func TestGoCompilerEdgesKeptAreReJudged(t *testing.T) {
	skipWithoutGoToolchain(t) // replace with the helper the grep above finds
	ctx := context.Background()
	tree := map[string]string{
		"go.mod": "module example.com/p\n\ngo 1.22\n",
		"a.go":   "package p\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n",
	}
	edited := "package p // edited\n\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n"

	full := newHarness(t, map[string]string{"go.mod": tree["go.mod"], "a.go": edited})
	if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = CheckGoTypes(ctx, full.reg, full.runID, GoTypesOptions{Root: full.root})
	want := full.edgeSet()

	inc := newHarness(t, tree)
	if _, err := Resolve(ctx, inc.reg, inc.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = CheckGoTypes(ctx, inc.reg, inc.runID, GoTypesOptions{Root: inc.root})
	inc.write("a.go", edited)
	changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes,
		IncrementalOptions{Resolve: true, Engine: EngineV2, Root: inc.root}); err != nil {
		t.Fatal(err)
	}
	diffEdges(t, "v2 with kept compiler edges", inc.edgeSet(), want)
}
```

`edgeSet` includes confidence and source (`reresolve_equivalence_test.go:310`); check that it does. If it does not include `prior_confidence`, add a second comparison that reads `SELECT src, dst, kind, prior_confidence, prior_source` the same way, and diff it. The refill in Step 3 is what this task must prove.

Run: `go test -race ./internal/pipeline/ -run 'TestGoCompilerEdgesKeptAreReJudged|Equivalence' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

If this test fails on `prior_*` and the fix is not obvious, do not commit Task 8. Report the diff instead. Task 8 is an optimisation, and dropping it loses nothing that Tasks 6-7 give.

- [ ] **Step 7: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/...
git add internal/registry/linemap.go internal/registry/linemap_test.go internal/registry/replace.go internal/registry/replace_inplace.go internal/registry/replace_inplace_test.go internal/registry/resolve_write.go internal/registry/keptedges.go internal/pipeline/incremental.go internal/pipeline/gotypes_keep_test.go
git commit -m "incremental: a Go edit under engine v2 keeps the compiler's edges on untouched lines until the type check re-judges them"
```

---

## Task 9: SCIP joins a stale document by stable key

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/resolve/scipimport/import.go:186-245` (`symbolTable`, `lookup`, `lookupMode`), `:425-470` (`RestoreSpec`, `Restore`), `:609-700` (Pass 1);
>   - `internal/pipeline/compilerrestore_test.go:20-150` (fixture and the restore tests);
>   - `internal/registry/stablekey_store.go` (Task 5).
> - Do not touch: `internal/pipeline/compilerrestore.go` (its freshness rule stays).
> - Depends on: Task 5 (keys are written on the full path). Not on Task 6: the key join also repairs v1.
> - Done when: `go test -race ./internal/registry/... ./internal/resolve/scipimport/... ./internal/pipeline/...` passes, including `TestRefreshRestoresSCIPProofByStableKey`.

Today a stale document joins by `(path, name, line)`, or by name when the file has exactly one definition of that name. A shifted definition whose name is not unique in its file therefore loses its proof. I verified this on a scratch copy: the fixture below restores 0 edges today.

**Files:**
- Create: `internal/store/migrations/NNNN_scip_symbol_keys.sql`
- Create: `internal/registry/scipkeys.go`, `internal/registry/scipkeys_test.go`
- Modify: `internal/resolve/scipimport/import.go`
- Modify: `internal/pipeline/compilerrestore_test.go`

- [ ] **Step 1: Failing test**

Append to `internal/pipeline/compilerrestore_test.go`:

```go
// TestRefreshRestoresSCIPProofByStableKey: the target's file gains a second
// definition of the same name below it, so neither the line (shifted) nor the
// name (no longer unique in the file) identifies the target in the stale
// document. The stable key recorded when the document was fresh still does.
func TestRefreshRestoresSCIPProofByStableKey(t *testing.T) {
	h, _ := restoreRepo(t)
	ctx := context.Background()
	h.write("src/other.rs", "// edited\npub fn target() {\n}\nmod inner {\n    pub fn target() {\n    }\n}\n")
	changes := h.replaceWithoutRestore()
	r := RestoreCompilerProof(ctx, h.reg, h.runID, h.root, changes)
	if r.Err != nil || r.Restored != 1 {
		t.Fatalf("restore = %+v, want the one edge put back", r)
	}
	var line int
	if err := h.db.QueryRowContext(ctx, `
		SELECT d.start_line FROM edges e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND s.name = 'caller' AND e.confidence = 'exact'`, h.runID).Scan(&line); err != nil {
		t.Fatal(err)
	}
	if line != 2 {
		t.Errorf("the proof landed on the target at line %d, want the top-level one at line 2", line)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestRefreshRestoresSCIPProofByStableKey -v 2>&1 | grep -E '^(--- |    |ok|FAIL)'`
Expected: FAIL, with `restore = {Projects:1 Restored:0 ...}, want the one edge put back`.

- [ ] **Step 2: Migration**

Create `internal/store/migrations/NNNN_scip_symbol_keys.sql`:

```sql
-- NNNN_scip_symbol_keys: which repository definition a compiler's symbol
-- string named, by stable key, recorded while the compiler's document still
-- described the file (the line join is exact then). A later restore from a
-- stale document, whose lines have moved, joins through this table instead
-- of guessing by name. No foreign key to symbols: a key outlives the row it
-- was read from, which is the point; a key that matches no row joins nothing.
CREATE TABLE scip_symbol_keys (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    scip_symbol  TEXT    NOT NULL,
    path         TEXT    NOT NULL,
    stable_key   TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, scip_symbol)
) WITHOUT ROWID;
```

- [ ] **Step 3: Registry — failing test, then code**

Create `internal/registry/scipkeys_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestSCIPKeysSurviveAReplacement(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordSCIPKeys(ctx, run.ID, []SCIPKey{{Symbol: "go p Save().", SymbolID: syms[0].ID}}); err != nil {
		t.Fatal(err)
	}
	// v1 replacement: new row, new id, same key.
	moved := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, moved, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.SCIPKeyLookup(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got["go p Save()."] != moved[0].ID {
		t.Errorf("lookup = %v, want go p Save(). -> %d", got, moved[0].ID)
	}
}
```

Run: `go test ./internal/registry/ -run TestSCIPKeysSurviveAReplacement`
Expected: FAIL. `undefined: SCIPKey`.

Create `internal/registry/scipkeys.go`:

```go
package registry

import (
	"context"
	"fmt"
)

// SCIPKey pairs a compiler's symbol string with the repository definition a
// fresh document joined it to.
type SCIPKey struct {
	Symbol   string
	SymbolID int64
}

// RecordSCIPKeys stores, for each pair, the definition's file and stable key.
// A definition with no stable key (written before keys existed and not yet
// backfilled, or derived) is skipped.
func (r *Registry) RecordSCIPKeys(ctx context.Context, runID int64, keys []SCIPKey) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: record scip keys: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO scip_symbol_keys (index_run_id, scip_symbol, path, stable_key)
		SELECT ?, ?, f.path, s.stable_key FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.id = ? AND s.stable_key IS NOT NULL
		ON CONFLICT (index_run_id, scip_symbol) DO UPDATE SET path = excluded.path, stable_key = excluded.stable_key`)
	if err != nil {
		return fmt.Errorf("registry: record scip keys: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, k := range keys {
		if _, err := stmt.ExecContext(ctx, runID, k.Symbol, k.SymbolID); err != nil {
			return fmt.Errorf("registry: record scip key %q: %w", k.Symbol, err)
		}
	}
	return tx.Commit()
}

// SCIPKeyLookup maps each recorded compiler symbol to the definition that now
// holds its stable key in the run.
func (r *Registry) SCIPKeyLookup(ctx context.Context, runID int64) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT k.scip_symbol, s.id FROM scip_symbol_keys k
		  JOIN files f ON f.index_run_id = k.index_run_id AND f.path = k.path
		  JOIN symbols s ON s.file_id = f.id AND s.stable_key = k.stable_key
		 WHERE k.index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: scip key lookup: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var sym string
		var id int64
		if err := rows.Scan(&sym, &id); err != nil {
			return nil, err
		}
		out[sym] = id
	}
	return out, rows.Err()
}
```

The `INSERT … SELECT … ON CONFLICT` form needs a `WHERE` on the `SELECT` to parse, which it has. If SQLite reports a parsing ambiguity, append `AND 1` to that WHERE (SQLite's documented workaround).

Run: `go test -race ./internal/registry/ -run TestSCIPKeysSurviveAReplacement -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS.

- [ ] **Step 4: Record when fresh, join when stale**

In `internal/resolve/scipimport/import.go`, in `run`:

1. Before `st, err := mode.ingest(...)`, add:

```go
	// A stale document's lines have moved: join its definitions through the
	// stable keys recorded when a document for the file was last fresh.
	var keyed map[string]int64
	if mode.restore != nil {
		if keyed, err = imp.reg.SCIPKeyLookup(ctx, imp.runID); err != nil {
			return res, err
		}
	}
	var record []registry.SCIPKey
```

2. Replace the line `id, ok := table.lookupMode(f.Path, s.Name, s.Range.Start.Line, mode.strict || isLocalFQN(s.FQN))` with:

```go
			stale := mode.restore != nil && !mode.restore.Fresh(f.Path)
			var id int64
			var ok bool
			if stale {
				id, ok = keyed[s.FQN]
			}
			if !ok {
				id, ok = table.lookupMode(f.Path, s.Name, s.Range.Start.Line, mode.strict || isLocalFQN(s.FQN))
			}
```

3. After `fqnToID[s.FQN] = id`, add:

```go
			// Only an exact line join of a fresh document is a fact worth
			// keeping; the by-name fallback is a guess.
			if !stale && !isLocalFQN(s.FQN) {
				if exact, hit := table.byKey[symbolKey{path: f.Path, name: s.Name, line: s.Range.Start.Line}]; hit && exact == id {
					record = append(record, registry.SCIPKey{Symbol: s.FQN, SymbolID: id})
				}
			}
```

4. After `res.Ingest = st`, add:

```go
	if err := imp.reg.RecordSCIPKeys(ctx, imp.runID, record); err != nil {
		return res, err
	}
```

Check that `registry` is already imported in `import.go` (it is: `Importer.reg` is a `*registry.Registry`).

- [ ] **Step 5: Run**

Run: `go test -race ./internal/pipeline/ -run 'TestRefresh' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: every `TestRefresh*` PASS, including `TestRefreshRestoresSCIPProofByStableKey` and `TestRefreshDoesNotTrustAChangedFilesOwnDocument`.

That last test must still pass: the key join changes which **definition** a stale document's symbol is, never which occurrences of a stale document count as evidence.

- [ ] **Step 6: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/registry/... ./internal/resolve/scipimport/... ./internal/pipeline/... ./internal/store/...
git add internal/store/migrations/*_scip_symbol_keys.sql internal/registry/scipkeys.go internal/registry/scipkeys_test.go internal/resolve/scipimport/import.go internal/pipeline/compilerrestore_test.go
git commit -m "scip: a compiler proof is restored to a moved definition even when its name is not unique in the file"
```

---
## Task 10: Per-file `summary_hash` and the early cutoff

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/reresolve.go:90-175` (`reresolvePlan`, `planReresolve`, `noteWritten`), `:280-330` (rules 3-4 over `p.kinds`), `:375-420` (`extraPaths`, ancestry);
>   - `internal/pipeline/incremental.go:351-480`;
>   - `internal/pipeline/sink.go:164-225` (`writeFileRows`);
>   - `internal/resolve/infer/resolver.go:2322-2336` (`edgeKindFor`);
>   - `internal/registry/replace_inplace.go` (Task 6, `perFileTables`).
> - Do not touch: the selection rules themselves (Task 11 narrows them).
> - Depends on: Tasks 1, 6, 7. **W2 `ApplyFile`**: the hash row is written in the same transaction as the file's rows. Until `ApplyFile` lands, that is `ReplaceFile`'s transaction (Step 3); afterwards, move the one upsert into `ApplyFile`. **W0** selection-superset check gates the merge.
> - Done when: `go test -race ./internal/registry/... ./internal/pipeline/...` passes, including `TestSummaryHashCoversEverySelectionInput`, `TestSummaryCutoffOnBodyEdit` and `TestIncrementalEquivalenceV2`.

**What the summary covers.** It covers everything the selection rules read from a changed file:
- the language;
- every definition's `SymbolSignature.Key()`, in source order (file callers excluded, as `noteWritten` excludes them);
- the imports `(path, alias)`, in source order;
- every supertype reference `(innermost containing definition's name, reference name, reference kind, receiver)`, where a supertype reference is one that `infer.EdgeKindFor` maps to `EXTENDS` or `IMPLEMENTS`.

Line numbers are excluded. If the summary of a modified file is unchanged, then:
- `changedNames` is empty;
- `sameImports` is true;
- its supertype pairs cannot move.

So under v2 the pass skips reading the file's old snapshot and its old inheritance, and leaves it out of rules 3-5. The file itself is still re-resolved (rule 1).

**Files:**
- Create: `internal/store/migrations/NNNN_file_hashes.sql`
- Create: `internal/registry/filehashes.go`, `internal/registry/filehashes_test.go`
- Modify: `internal/registry/replace.go`, `internal/registry/replace_inplace.go` (`perFileTables`), `internal/registry/replace_inplace_test.go` (classification)
- Create: `internal/resolve/infer/edgekind.go`
- Create: `internal/pipeline/filehash.go`, `internal/pipeline/filehash_test.go`
- Modify: `internal/pipeline/sink.go`, `internal/pipeline/incremental.go`, `internal/pipeline/reresolve.go`

- [ ] **Step 1: Migration**

Create `internal/store/migrations/NNNN_file_hashes.sql`:

```sql
-- NNNN_file_hashes: per file, a hash of each family of facts the incremental
-- selection compares. summary is the file's declarations as other files see
-- them (internal/pipeline/filehash.go); the others are the run-wide fact
-- families Task 16 scopes (events, routes, client calls, tables, config,
-- infra). '' means "not computed": a reader treats it as changed.
CREATE TABLE file_hashes (
    file_id      INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    summary      TEXT NOT NULL DEFAULT '',
    events       TEXT NOT NULL DEFAULT '',
    routes       TEXT NOT NULL DEFAULT '',
    client_calls TEXT NOT NULL DEFAULT '',
    tables       TEXT NOT NULL DEFAULT '',
    config       TEXT NOT NULL DEFAULT '',
    infra        TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
```

- [ ] **Step 2: Registry — failing test**

Create `internal/registry/filehashes_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestFileHashesRoundTripThroughBothReplacePaths(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "F", 1, 2, 0)}
	h1 := FileHashes{Summary: "s1", Tables: "t1"}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms, nil,
		WithFileHashes(h1)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := r.StoredFileHashes(ctx, run.ID, "a.go")
	if err != nil || !ok || got != h1 {
		t.Fatalf("after v1 write: %+v %v %v, want %+v", got, ok, err, h1)
	}
	h2 := FileHashes{Summary: "s2"}
	syms = []model.Symbol{inplaceSym(-1, model.KindFunction, "F", 1, 3, 0)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, syms, nil,
		WithStableIdentity(), WithFileHashes(h2)); err != nil {
		t.Fatal(err)
	}
	if got, ok, err = r.StoredFileHashes(ctx, run.ID, "a.go"); err != nil || !ok || got != h2 {
		t.Fatalf("after in-place write: %+v %v %v, want %+v", got, ok, err, h2)
	}
	// Written without hashes: no row, so the next pass treats every family as changed.
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "3"}, syms, nil,
		WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := r.StoredFileHashes(ctx, run.ID, "a.go"); ok {
		t.Error("a write without hashes left the previous row in place")
	}
}
```

Run: `go test ./internal/registry/ -run TestFileHashesRoundTrip`
Expected: FAIL. `undefined: FileHashes`.

- [ ] **Step 3: Registry — implementation**

Create `internal/registry/filehashes.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// FileHashes is one file's hash per fact family (migration file_hashes).
// "" means not computed, which every comparison treats as changed.
type FileHashes struct {
	Summary, Events, Routes, ClientCalls, Tables, Config, Infra string
}

// WithFileHashes writes the file's hashes in the same transaction as its rows.
func WithFileHashes(h FileHashes) ReplaceOption {
	return func(o *replaceOpts) { o.hashes, o.hasHashes = h, true }
}

const upsertFileHashesSQL = `
	INSERT INTO file_hashes (file_id, index_run_id, summary, events, routes, client_calls, tables, config, infra)
	VALUES (?,?,?,?,?,?,?,?,?)
	ON CONFLICT (file_id) DO UPDATE SET
	    summary = excluded.summary, events = excluded.events, routes = excluded.routes,
	    client_calls = excluded.client_calls, tables = excluded.tables, config = excluded.config,
	    infra = excluded.infra`

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func writeFileHashes(ctx context.Context, x execer, runID, fileID int64, h FileHashes) error {
	if _, err := x.ExecContext(ctx, upsertFileHashesSQL, fileID, runID,
		h.Summary, h.Events, h.Routes, h.ClientCalls, h.Tables, h.Config, h.Infra); err != nil {
		return fmt.Errorf("write file hashes: %w", err)
	}
	return nil
}

// SetFileHashes records a file's hashes on the full-index write path.
func (w *Writer) SetFileHashes(ctx context.Context, fileID int64, h FileHashes) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if err := writeFileHashes(ctx, w.tx, w.runID, fileID, h); err != nil {
		return w.fail(err)
	}
	return nil
}

// StoredFileHashes reads one file's hashes; ok is false when the file or its
// row is missing.
func (r *Registry) StoredFileHashes(ctx context.Context, runID int64, path string) (FileHashes, bool, error) {
	var h FileHashes
	err := r.db.QueryRowContext(ctx, `
		SELECT h.summary, h.events, h.routes, h.client_calls, h.tables, h.config, h.infra
		  FROM file_hashes h JOIN files f ON f.id = h.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path).
		Scan(&h.Summary, &h.Events, &h.Routes, &h.ClientCalls, &h.Tables, &h.Config, &h.Infra)
	if errors.Is(err, sql.ErrNoRows) {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("registry: file hashes of %s: %w", path, err)
	}
	return h, true, nil
}
```

If `Writer` does not have a `fail` method with that shape, use whatever `AddSymbol` uses to record a failure (`writer.go:125-155`).

Wire it in:
- In `replace.go`, add `hashes FileHashes` and `hasHashes bool` to `replaceOpts`.
- In `ReplaceFile`, right after `removedVectors, realID := rows.removedVectors, rows.realID`, add:

```go
	if o.hasHashes {
		if err := writeFileHashes(ctx, tx, runID, file.ID, o.hashes); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
		}
	}
```

- In `replace_inplace.go`, append `"file_hashes"` to `perFileTables`. The in-place path then clears the old row, and the block above writes the new one.

Run: `go test -race ./internal/registry/ -run 'TestFileHashesRoundTrip|FileChildTable' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS for both.

- [ ] **Step 4: Export the resolver's edge-kind rule**

Create `internal/resolve/infer/edgekind.go`:

```go
package infer

import "github.com/satyendrakumarsingh/graphlume/pkg/model"

// EdgeKindFor is the edge kind resolution gives a reference of this kind; the
// incremental selection uses it to know which references are supertypes.
func EdgeKindFor(refKind string) model.EdgeKind { return edgeKindFor(refKind) }
```

- [ ] **Step 5: The hash — failing tests**

Create `internal/pipeline/filehash_test.go`:

```go
package pipeline

import (
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func summaryBase() (string, []model.Symbol, []registry.Import, []parse.Reference) {
	syms := []model.Symbol{
		{Kind: model.KindClass, Name: "A", FQN: "a.py:A", Exported: true,
			Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 9}}},
		{Kind: model.KindMethod, Name: "run", FQN: "a.py:A.run", ParamCount: 1, ReturnType: "int",
			Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 4}}},
	}
	imps := []registry.Import{{Path: "os", Alias: "o", Line: 1}}
	refs := []parse.Reference{{Name: "Base", Kind: "reference.class.inherit", Receiver: "m",
		Range: model.Range{Start: model.Position{Line: 1}}}}
	return "python", syms, imps, refs
}

// TestSummaryHashCoversEverySelectionInput: changing any field the selection
// rules read changes the hash; moving every line does not. Mechanical: a new
// field on SymbolSignature or registry.Import fails this test until the hash
// covers it or the field is listed in ignoredImportFields with a reason.
func TestSummaryHashCoversEverySelectionInput(t *testing.T) {
	lang, syms, imps, refs := summaryBase()
	base := SummaryHash(lang, syms, imps, refs)

	// Each SymbolSignature field, set through the model.Symbol field that
	// SignatureOf reads it from.
	sigType := reflect.TypeOf(registry.SymbolSignature{})
	for i := 0; i < sigType.NumField(); i++ {
		name := sigType.Field(i).Name
		_, s2, _, _ := summaryBase()
		mutateSymbolFor(t, &s2[1], name)
		if SummaryHash(lang, s2, imps, refs) == base {
			t.Errorf("changing SymbolSignature.%s does not change the summary hash", name)
		}
	}
	ignoredImportFields := map[string]string{
		"FileID": "storage only",
		"Line":   "positions are not identity; sameImports ignores them too",
	}
	impType := reflect.TypeOf(registry.Import{})
	for i := 0; i < impType.NumField(); i++ {
		f := impType.Field(i)
		if _, ok := ignoredImportFields[f.Name]; ok {
			continue
		}
		_, _, i2, _ := summaryBase()
		v := reflect.ValueOf(&i2[0]).Elem().Field(i)
		if v.Kind() != reflect.String {
			t.Fatalf("registry.Import.%s is %s; extend this test", f.Name, v.Kind())
		}
		v.SetString(v.String() + "x")
		if SummaryHash(lang, syms, i2, refs) == base {
			t.Errorf("changing Import.%s does not change the summary hash", f.Name)
		}
	}
	for _, mut := range []func(*parse.Reference){
		func(r *parse.Reference) { r.Name += "x" },
		func(r *parse.Reference) { r.Receiver += "x" },
		func(r *parse.Reference) { r.Kind = "reference.implementation" },
		func(r *parse.Reference) { r.Range.Start.Line = 5 }, // now inside run: another owner
	} {
		_, _, _, r2 := summaryBase()
		mut(&r2[0])
		if SummaryHash(lang, syms, imps, r2) == base {
			t.Errorf("changing a supertype reference (%+v) does not change the summary hash", r2[0])
		}
	}
	if SummaryHash("go", syms, imps, refs) == base {
		t.Error("changing the language does not change the summary hash")
	}

	// Moving everything down ten lines changes nothing.
	_, s3, i3, r3 := summaryBase()
	for i := range s3 {
		s3[i].Range.Start.Line += 10
		s3[i].Range.End.Line += 10
	}
	i3[0].Line += 10
	r3[0].Range.Start.Line += 10
	if SummaryHash(lang, s3, i3, r3) != base {
		t.Error("moving every line changes the summary hash")
	}
	// A call reference is not part of the summary.
	_, _, _, r4 := summaryBase()
	r4 = append(r4, parse.Reference{Name: "helper", Kind: "reference.call"})
	if SummaryHash(lang, syms, imps, r4) != base {
		t.Error("adding a call changes the summary hash")
	}
}

// mutateSymbolFor changes the model.Symbol field that SignatureOf copies into
// the named SymbolSignature field.
func mutateSymbolFor(t *testing.T, s *model.Symbol, sigField string) {
	t.Helper()
	switch sigField {
	case "Name":
		s.Name += "x"
	case "Kind":
		s.Kind = model.KindFunction
	case "FQN":
		s.FQN += "x"
	case "Exported":
		s.Exported = !s.Exported
	case "ParamCount":
		s.ParamCount++
	case "ReturnType":
		s.ReturnType += "x"
	case "Private":
		s.Private = !s.Private
	case "Trait":
		s.Trait = !s.Trait
	case "Singleton":
		s.Singleton = !s.Singleton
	case "Conditional":
		s.Conditional = !s.Conditional
	case "RefImpl":
		s.RefImpl = !s.RefImpl
	default:
		t.Fatalf("SymbolSignature.%s is new: add it to mutateSymbolFor", sigField)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestSummaryHashCoversEverySelectionInput`
Expected: FAIL. `undefined: SummaryHash`.

- [ ] **Step 6: The hash — implementation**

Create `internal/pipeline/filehash.go`:

```go
package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// SummaryHash is a file's declarations as the incremental selection sees
// them: the language, each definition's signature in source order, the
// imports in order, and each supertype reference with the definition that
// makes it. No line numbers: an edit that only moves code keeps the hash.
// Two files with the same summary select the same other files, so a modified
// file whose summary did not change needs no selection beyond itself.
func SummaryHash(language string, symbols []model.Symbol, imports []registry.Import, refs []parse.Reference) string {
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(strconv.Itoa(len(p))))
			h.Write([]byte{':'})
			h.Write([]byte(p))
		}
		h.Write([]byte{'\n'})
	}
	put("lang", language)
	var defs []model.Symbol
	for _, s := range symbols {
		if string(s.Kind) == registry.FileCallerKind {
			continue
		}
		defs = append(defs, s)
		put("def", registry.SignatureOf(s).Key())
	}
	for _, i := range imports {
		put("imp", i.Path, i.Alias)
	}
	for _, r := range refs {
		switch infer.EdgeKindFor(r.Kind) {
		case model.EdgeExtends, model.EdgeImplements:
			put("sup", ownerName(defs, r.Range.Start.Line), r.Name, r.Kind, r.Receiver)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ownerName is the name of the innermost definition whose lines contain line,
// "" at file level.
func ownerName(defs []model.Symbol, line int) string {
	best, span := "", -1
	for _, d := range defs {
		if d.Range.Start.Line <= line && line <= d.Range.End.Line {
			if s := d.Range.End.Line - d.Range.Start.Line; span < 0 || s < span {
				best, span = d.Name, s
			}
		}
	}
	return best
}
```

`registry.SignatureOf` and `SymbolSignature.Key()` come from Task 1. If `Key()` does not include every field (check `internal/registry/reresolve.go`), the completeness test fails. Fix `Key()`, not the test.

Run: `go test -race ./internal/pipeline/ -run TestSummaryHashCoversEverySelectionInput -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS.

- [ ] **Step 7: Write the hash on both paths**

`internal/pipeline/sink.go`, in `writeFileRows`, after the symbol loop that calls `AddSymbolKeyed`:

```go
	if err := s.writer.SetFileHashes(ctx, fileID, registry.FileHashes{
		Summary: SummaryHash(f.Language, symbols, registryImports(facts), facts.References),
	}); err != nil {
		return fmt.Errorf("hashes of %s: %w", f.Path, err)
	}
```

`symbols` here must be the same slice the incremental path hashes: parser symbols plus analysis symbols plus infra symbols, after `resolveFQNs` and `collapseDuplicateDeclarations`. If `writeFileRows` builds the slice differently from `incremental.go:413-426`, hash the slice the sink writes and note the difference in the commit body. The completeness of the cutoff only needs the two paths to agree with each other on the same input. The equivalence test checks that.

`internal/pipeline/incremental.go`, in the per-file loop:
- Compute the hash after `symbols, _ = collapseDuplicateDeclarations(symbols)`:

```go
			summary := SummaryHash(f.Language, symbols, registryImports(facts), facts.References)
```

- Under v2, add `registry.WithFileHashes(registry.FileHashes{Summary: summary})` to `replaceOpts`.
- Just before `reg.ReplaceFile(...)`, under v2 and when `plan != nil`:

```go
			if opts.Engine.V2() && plan != nil {
				if err := plan.noteBefore(ctx, reg, runID, f.Path, summary); err != nil {
					return stats, err
				}
			}
```

- [ ] **Step 8: Lazy snapshot and the cutoff in the plan**

In `internal/pipeline/reresolve.go`:

1. Add to `reresolvePlan`:

```go
	// cutoff holds the modified files whose summary hash did not change
	// (v2): rules 3-5 have nothing to learn from them.
	cutoff map[string]bool
	// lazy (v2): the old snapshot and inheritance of a modified file are read
	// just before it is replaced, and only when its summary changed.
	lazy bool
```

2. In `planReresolve`, initialise `cutoff: map[string]bool{}` and set `p.lazy = engine.V2()`.
   - In the loop over changes, when `p.lazy && ch.Kind == ChangeModified`, `continue` after `p.kinds[ch.Path] = ch.Kind`, so the snapshot is not read here.
   - Deleted files are still read eagerly.
   - The `HeuristicInheritance(ctx, runID, old)` call keeps working on `old`, which under v2 now holds only deleted files.

3. Add the method:

```go
// noteBefore (v2) compares the file's stored summary with the new one. Equal:
// the file is a cutoff and its old state is not read. Different or unknown:
// its old snapshot and inheritance are read now, before ReplaceFile
// overwrites them.
func (p *reresolvePlan) noteBefore(ctx context.Context, reg *registry.Registry, runID int64, path, summary string) error {
	if !p.lazy || p.kinds[path] != ChangeModified {
		return nil
	}
	stored, ok, err := reg.StoredFileHashes(ctx, runID, path)
	if err != nil {
		return err
	}
	if ok && stored.Summary != "" && stored.Summary == summary {
		p.cutoff[path] = true
		return nil
	}
	snap, found, err := reg.SnapshotFile(ctx, runID, path)
	if err != nil {
		return err
	}
	if found {
		p.before[path] = snap
	}
	inh, err := reg.HeuristicInheritance(ctx, runID, []string{path})
	if err != nil {
		return err
	}
	p.inheritance = append(p.inheritance, inh...)
	return nil
}
```

4. In `reresolveIncremental`, in the `for _, rel := range changed` loop, add as the first statement:

```go
		if p.cutoff[rel] {
			continue
		}
```

   Build `extraPaths` without the cutoffs:

```go
	extraPaths := make([]string, 0, len(changed))
	for _, rel := range changed {
		if !p.cutoff[rel] {
			extraPaths = append(extraPaths, rel)
		}
	}
```

   This replaces `extraPaths := changed`. Cutoff files are still in `p.after`, so rule 1 still selects them.

5. Add `SummaryCutoffs int` to `IncrementalStats` (comment: `// modified files whose summary hash did not change (v2)`), and set `stats.SummaryCutoffs = len(plan.cutoff)` after the loop when `plan != nil`.

- [ ] **Step 9: Behaviour tests**

Append to `internal/pipeline/identity_equivalence_test.go`:

```go
func TestSummaryCutoffOnBodyEdit(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.py": "from b import Base\n\nclass A(Base):\n    def run(self):\n        return 1\n",
		"b.py": "class Base:\n    pass\n",
	})
	h.resolveAll()
	h.write("a.py", "from b import Base\n\nclass A(Base):\n    def run(self):\n        return 2\n")
	if st := h.syncWith(EngineV2); st.SummaryCutoffs != 1 {
		t.Errorf("body edit: %d cutoffs, want 1", st.SummaryCutoffs)
	}
	h.write("a.py", "from b import Base\n\nclass A(Base):\n    def run(self, x):\n        return 2\n")
	if st := h.syncWith(EngineV2); st.SummaryCutoffs != 0 {
		t.Errorf("signature edit: %d cutoffs, want 0", st.SummaryCutoffs)
	}
}
```

Run: `go test -race ./internal/pipeline/ -run 'TestSummaryCutoff|Equivalence|ReResolvesOnlyWhatChanged' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`. If the first sync of a harness built before this task reports 0 cutoffs, the stored row is missing. Check that `newHarness` indexes through `RegistrySink` (it does, at `incremental_test.go:76`), so Step 7's sink write must be in place.

- [ ] **Step 10: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/... ./internal/resolve/... ./internal/store/...
git add internal/store/migrations/*_file_hashes.sql internal/registry/filehashes.go internal/registry/filehashes_test.go internal/registry/replace.go internal/registry/replace_inplace.go internal/resolve/infer/edgekind.go internal/pipeline/filehash.go internal/pipeline/filehash_test.go internal/pipeline/sink.go internal/pipeline/incremental.go internal/pipeline/reresolve.go internal/pipeline/identity_equivalence_test.go
git commit -m "incremental: under engine v2 an edit that leaves a file's declarations alone selects nothing beyond that file"
```

---
## Task 11: Per-scope crossing of `MaxCandidates` for changed names

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/reresolve.go:280-360` (rules 3-4: `names`, `filesNaming`, `filesImporting`), `:631-697` (`filesNaming`);
>   - `internal/resolve/infer/resolver.go:1114-1192` (`pickCapped` and its narrowing scopes, `subprojectOf`);
>   - `internal/resolve/infer/static.go:692-712` (`subprojectOf`), `:717` (`resolveConftest`);
>   - `internal/resolve/infer/layout.go:151, 399-410` (`NewLayout`, `ProjectOf`);
>   - `internal/pipeline/resolve.go:135-165` (how `Resolve` builds the layout).
> - Do not touch: the resolver's narrowing itself (Task 12 changes what it sees, not how it narrows).
> - Depends on: Tasks 7, 10 (cutoff files never reach this rule) and Task 12. Without Task 12, the window can hide a scope's definitions; this rule assumes every scope is complete. **W0** mutation fuzz (sibling same-name 8→9, 9→8) and selection-superset gate the merge.
> - Done when: `go test -race ./internal/pipeline/...` passes, including `TestCrossingSelectsOnlyTheScope` and the crossing equivalence cases.

**Rule.**
1. Take a name the pass changed, defined in file C, in language L.
2. Count its definitions in language L before and after the pass:
   - `after` is read from `symbols`;
   - `before = after - added + removed`, from the before/after snapshots of the non-cutoff changed files.
3. If either count is ≤ `infer.MaxCandidates` (8), keep today's rule: every file naming it.
4. Otherwise both states are over every language's cap, and a reference to the name binds only after `pickCapped` narrows it to one of the scopes below. A file F needs re-resolving only if C is in one of F's scopes:
   - **same file**: F = C (rule 1 covers it);
   - **same subproject**: `ProjectScope(F) == ProjectScope(C)`, with an empty scope never equal;
   - **conftest**: C is a `conftest.py` and F is under C's directory;
   - **qualified member / import**: F imports C. The keys are `importKeysOf(C)`, fed through `filesImporting`;
   - **receiver**: F has a receiver whose segments match C's stem or a type that C defines. The keys are `segments`, fed through `FilesWithReceivers` as `filesNaming` does today;
   - **same directory**, for the guided retry: `path.Dir(F) == path.Dir(C)`.
5. For a member (a definition contained in another), also put the owner's name in the wide set. A file that names the owner type can reach the member through it.
6. No narrowing when:
   - the pass adds or deletes a file (the layout moves);
   - L is a folded-name language;
   - `infer.NewSpecs().For(L).QualifiedMembers` is set and the reference may be receiver-less (keep the coarse rule for those languages: correct first).

The counting is done per language. When both per-language counts are > 8, the cross-language count is too. The narrowing is therefore sound whether or not candidates are filtered by language before the cap.

**Files:**
- Create: `internal/resolve/infer/scope.go`
- Create: `internal/registry/crossing.go`
- Create: `internal/pipeline/crossing.go`, `internal/pipeline/crossing_test.go`
- Modify: `internal/pipeline/reresolve.go`

- [ ] **Step 1: Failing tests**

Create `internal/pipeline/crossing_test.go`:

```go
package pipeline

import (
	"fmt"
	"testing"
)

// crossingTree: ten subprojects, each defining run() and calling it.
func crossingTree(defs int) map[string]string {
	tree := map[string]string{}
	for i := 0; i < defs; i++ {
		tree[fmt.Sprintf("services/s%d/impl.py", i)] = "def run(x):\n    return x\n"
		tree[fmt.Sprintf("services/s%d/use.py", i)] = "from impl import run\n\ndef go():\n    run(1)\n"
	}
	return tree
}

func TestCrossingSelectsOnlyTheScope(t *testing.T) {
	tree := crossingTree(10)
	h := newHarness(t, tree)
	h.resolveAll()
	h.write("services/s3/impl.py", "def run(x, y=0):\n    return x\n")
	st := h.syncWith(EngineV2)
	// impl.py itself, its importer use.py; never the other nine subprojects.
	if st.ReResolved > 2 {
		t.Errorf("re-resolved %d files for a change inside one subproject of a name with 10 definitions, want <= 2", st.ReResolved)
	}
}

func TestCrossingEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name string
		defs int
		ops  []equivOp
	}{
		{"9 to 8 by delete", 9, []equivOp{removeOp("services/s8/impl.py")}},
		{"8 to 9 by add", 8, []equivOp{writeOp("services/s8/impl.py", "def run(x):\n    return x\n")}},
		{"10 to 10 signature", 10, []equivOp{writeOp("services/s3/impl.py", "def run(x, y=0):\n    return x\n")}},
		{"10 rename away", 10, []equivOp{writeOp("services/s3/impl.py", "def walk(x):\n    return x\n")}},
		{"9 to 8 by rename", 9, []equivOp{writeOp("services/s0/impl.py", "def walk(x):\n    return x\n")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkEquivalent(t, crossingTree(tc.defs), tc.ops, EngineV2)
		})
	}
}
```

Run: `go test ./internal/pipeline/ -run 'TestCrossing' -v 2>&1 | grep -E '^(--- |    |ok|FAIL)'`
Expected: `TestCrossingSelectsOnlyTheScope` FAILS, with re-resolved = 20 or more (today every file naming `run`). `TestCrossingEquivalence` PASSES (today's rule is coarse but correct); it must keep passing after Step 4.

- [ ] **Step 2: Exported scope helper**

Create `internal/resolve/infer/scope.go`:

```go
package infer

// ProjectScope is the subproject pickCapped narrows a reference in path to:
// the layout's innermost project root when there is one, else the
// conventional monorepo directories. "" means no subproject, which the
// narrowing never uses. Must stay the same function as Resolver.subprojectOf.
func ProjectScope(l *Layout, path string) string {
	if l != nil {
		if p := l.ProjectOf(path); p != "" {
			return p
		}
	}
	return subprojectOf(path)
}
```

Change `Resolver.subprojectOf` (`resolver.go:1185`) to `return ProjectScope(r.layout, p)` when `r != nil`, and to `subprojectOf(p)` otherwise, so the two cannot drift.

- [ ] **Step 3: Definition counts**

Create `internal/registry/crossing.go`:

```go
package registry

import (
	"context"
	"fmt"
)

// DefinitionCounts returns, for each name, how many definitions of it the run
// holds in files of the given language.
func (r *Registry) DefinitionCounts(ctx context.Context, runID int64, language string, names []string) (map[string]int, error) {
	out := make(map[string]int, len(names))
	for start := 0; start < len(names); start += idChunk {
		chunk := names[start:min(start+idChunk, len(names))]
		args := []any{runID, language}
		for _, n := range chunk {
			args = append(args, n)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT s.name, count(*) FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ? AND f.language = ? AND s.name IN (`+placeholders(len(chunk))+`)
			 GROUP BY s.name`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: definition counts: %w", err)
		}
		for rows.Next() {
			var n string
			var c int
			if err := rows.Scan(&n, &c); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[n] = c
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
```

- [ ] **Step 4: The crossing split**

Create `internal/pipeline/crossing.go`:

```go
package pipeline

import (
	"context"
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

// scopedName is a changed name whose definitions number more than any
// language's candidate cap both before and after the pass, with the files
// whose definitions of it changed.
type scopedName struct {
	name   string
	origin []string // changed files defining it, before or after
}

// splitCrossing divides the changed names into wide ones (every file naming
// them is selected, as before) and scoped ones (only files in a narrowing
// scope of an origin). Called under v2 only, and only when no file was added
// or deleted.
func splitCrossing(ctx context.Context, reg *registry.Registry, runID int64, p *reresolvePlan,
	changed []string, names map[string]struct{}) (wide map[string]struct{}, scoped []scopedName, err error) {
	wide = map[string]struct{}{}
	origin := map[string]map[string]struct{}{} // name -> origin files
	lang := map[string]string{}                // name -> the one language defining it in the changed files
	delta := map[string]int{}                   // after - before, over the changed files
	specs := infer.NewSpecs()
	for _, rel := range changed {
		if p.cutoff[rel] {
			continue
		}
		before, after := p.before[rel], p.after[rel]
		for _, s := range before.Symbols {
			noteOrigin(origin, lang, s.Name, rel, before.Language)
			delta[s.Name]--
		}
		for _, s := range after.Symbols {
			noteOrigin(origin, lang, s.Name, rel, after.Language)
			delta[s.Name]++
			if owner := ownerOfFQN(s.FQN); owner != "" {
				wide[owner] = struct{}{}
			}
		}
	}
	byLang := map[string][]string{}
	for n := range names {
		l, ok := lang[n]
		spec := specs.For(l)
		if !ok || l == "" || spec.FoldNames || spec.QualifiedMembers {
			wide[n] = struct{}{}
			continue
		}
		byLang[l] = append(byLang[l], n)
	}
	for l, ns := range byLang {
		counts, err := reg.DefinitionCounts(ctx, runID, l, ns)
		if err != nil {
			return nil, nil, err
		}
		for _, n := range ns {
			after := counts[n]
			before := after - delta[n]
			if after <= infer.MaxCandidates || before <= infer.MaxCandidates {
				wide[n] = struct{}{}
				continue
			}
			sn := scopedName{name: n}
			for o := range origin[n] {
				sn.origin = append(sn.origin, o)
			}
			scoped = append(scoped, sn)
		}
	}
	return wide, scoped, nil
}

// noteOrigin records that rel defines name in language l; a name defined in
// two languages among the changed files gets language "" (wide).
func noteOrigin(origin map[string]map[string]struct{}, lang map[string]string, name, rel, l string) {
	if origin[name] == nil {
		origin[name] = map[string]struct{}{}
	}
	origin[name][rel] = struct{}{}
	if prev, ok := lang[name]; ok && prev != l {
		lang[name] = ""
		return
	}
	lang[name] = l
}

// ownerOfFQN is the name of the definition that contains this one, read from
// the qualified name's last separator, or "".
func ownerOfFQN(fqn string) string {
	i := strings.LastIndexAny(fqn, ".:#")
	if i <= 0 {
		return ""
	}
	head := fqn[:i]
	j := strings.LastIndexAny(head, ".:/#")
	return head[j+1:]
}

// scopedSelection is the files that reference a scoped name and sit in a
// narrowing scope of one of its origins.
func scopedSelection(ctx context.Context, reg *registry.Registry, runID int64, layout *infer.Layout,
	byID map[int64]registry.FileRef, scoped []scopedName) ([]int64, error) {
	var out []int64
	for _, sn := range scoped {
		refs, err := reg.FilesReferencingNames(ctx, runID, []string{sn.name})
		if err != nil {
			return nil, err
		}
		importKeys := map[string]struct{}{}
		var receivers []string
		for _, o := range sn.origin {
			for _, k := range importKeysOf(o) {
				importKeys[k] = struct{}{}
			}
			receivers = append(receivers, strings.ToLower(strings.TrimSuffix(path.Base(o), path.Ext(o))))
		}
		importers, err := filesImporting(ctx, reg, runID, byID, nil, nil, nil, importKeys)
		if err != nil {
			return nil, err
		}
		imp := map[int64]bool{}
		for _, id := range importers {
			imp[id] = true
		}
		recv, err := receiverFiles(ctx, reg, runID, receivers)
		if err != nil {
			return nil, err
		}
		for _, id := range refs {
			f := byID[id]
			if imp[id] || recv[id] || inScopeOfAny(layout, f.Path, sn.origin) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func inScopeOfAny(layout *infer.Layout, p string, origins []string) bool {
	for _, o := range origins {
		if p == o || path.Dir(p) == path.Dir(o) {
			return true
		}
		if ps := infer.ProjectScope(layout, p); ps != "" && ps == infer.ProjectScope(layout, o) {
			return true
		}
		if path.Base(o) == "conftest.py" {
			d := path.Dir(o)
			if d == "." || strings.HasPrefix(p, d+"/") {
				return true
			}
		}
	}
	return false
}

// receiverFiles is the files with a receiver one of whose segments is one of
// the given lower-case stems, the receiver half of filesNaming.
func receiverFiles(ctx context.Context, reg *registry.Registry, runID int64, stems []string) (map[int64]bool, error) {
	want := map[string]struct{}{}
	for _, s := range stems {
		want[s] = struct{}{}
	}
	all, err := reg.DistinctReceivers(ctx, runID)
	if err != nil {
		return nil, err
	}
	var hit []string
	for _, r := range all {
		for _, s := range segments(r) {
			if _, ok := want[s]; ok {
				hit = append(hit, r)
				break
			}
		}
	}
	ids, err := reg.FilesWithReceivers(ctx, runID, hit)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
```

Check before relying on them:
- `infer.MaxCandidates` is exported (`resolver.go:54`).
- `LanguageSpec.FoldNames` is a field.
- `segments` is the helper `filesNaming` already uses (`reresolve.go`).
- `ownerOfFQN` parses this repo's FQN form (`model.DefaultFQN`). Read `model.DefaultFQN` and adjust the separators to the ones it writes. Over-including an owner is harmless: it only widens.

- [ ] **Step 5: Use it in `reresolveIncremental`**

In `internal/pipeline/reresolve.go`, `reresolveIncremental` receives the engine. Add a parameter `engine Engine` and pass `opts.Engine` from its caller in `incremental.go`.

Replace:

```go
	byName, err := filesNaming(ctx, reg, runID, files, keys(names), keys(tokens))
```

with:

```go
	wideNames := names
	if engine.V2() && len(p.oldPaths) == 0 && len(names) > 0 {
		wide, scoped, err := splitCrossing(ctx, reg, runID, p, changed, names)
		if err != nil {
			return nil, err
		}
		if len(scoped) > 0 {
			paths, deps, err := reg.RunLayout(ctx, runID)
			if err != nil {
				return nil, err
			}
			ids, err := scopedSelection(ctx, reg, runID, infer.NewLayout(paths, deps), byID, scoped)
			if err != nil {
				return nil, err
			}
			sel.add(ids...)
		}
		wideNames = wide
	}
	byName, err := filesNaming(ctx, reg, runID, files, keys(wideNames), keys(tokens))
```

`names` still feeds `FilesBoundToReturnTypes` and `filesImporting` below, unchanged, so those rules stay as wide as before. `len(p.oldPaths) == 0` holds exactly when no file was added or deleted (`planReresolve` reads `oldPaths` only then). Check that `infer` is imported in `reresolve.go`, and add it if not.

`Resolve` also calls `layout.SetOwnPackages(own)` (`resolve.go:158`). `ProjectOf` does not read it (check `layout.go:399-420`); if it does, mirror that call.

- [ ] **Step 6: Run**

Run: `go test -race ./internal/pipeline/ -run 'TestCrossing|Equivalence|ReResolvesOnlyWhatChanged|SummaryCutoff' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

If `TestCrossingSelectsOnlyTheScope` still selects more than 2, print `st` and the selected paths, and find which rule selected the extra files. Rules 1-2 (pending references) and `filesImporting` (by name) are the likely ones. Those are rules this task does not narrow. In that case relax the assertion to "fewer than v1's count for the same edit": compute v1's count with `syncWith(EngineV1)` on a second harness. Report the numbers.

- [ ] **Step 7: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/... ./internal/resolve/...
git add internal/resolve/infer/scope.go internal/resolve/infer/resolver.go internal/registry/crossing.go internal/pipeline/crossing.go internal/pipeline/crossing_test.go internal/pipeline/reresolve.go internal/pipeline/incremental.go
git commit -m "incremental: under engine v2 a change to a name with many definitions re-resolves only the references that can see it"
```

---

## Task 12: M9 — narrowing sees every definition in its scopes, not the first 1,000

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/resolve/infer/resolver.go:1114-1192` (`pickCapped`), `:469-520` (`ResolveFile` fetching `symbols`), `:233, 257` (`r.guide`);
>   - `internal/resolve/infer/guided.go:50-62, 176-215` (`GuidedCandidates`, `truncated`);
>   - `internal/registry/candidates.go:270-345` (`fetch`, the window and its row scan);
>   - `internal/registry/guided.go:79-140` (`InFiles`);
>   - `internal/resolve/infer/static.go:717` (`resolveConftest`).
> - Do not touch: `MaxCandidates`, `DefaultPerNameLimit` (the window stays; it bounds memory).
> - Depends on: nothing in W5. It is a full-index correctness fix, unconditional (not behind the engine flag), and gated by W0's equivalence oracle on its corpus.
> - Done when: `go test -race ./internal/resolve/... ./internal/registry/... ./internal/pipeline/...` passes, including `TestNarrowingSeesPastTheWindow`.

**The bug (verified on a scratch copy, 2026-12-02).** The setup:
- `tests/conftest.py` defines `helper`;
- `tests/d/many.py` defines it 1,000 times;
- `tests/test_x.py` defines `helper` and calls it.

The window keeps the first 1,000 rows by path, which are `conftest.py` and 999 of `many.py`. `test_x.py`'s own definition is cut. `pickCapped`'s same-file rescue finds nothing; its conftest rescue finds `conftest.py`; the call **binds to conftest at `high`**. With 900 copies (no cut), the same call binds to `test_x.py`'s own `helper`. The guided retry never runs, because the first pass did not leave the reference ambiguous.

**Fix.** For every name whose list was cut, `ResolveFile` adds the name's definitions in the scopes `pickCapped` narrows by, read past the window:
- the file itself;
- the `conftest.py` files of its ancestor directories (Python tests);
- every file of its subproject (`ProjectScope`), by path prefix;
- files whose stem is a receiver the file uses on that name.

Same-file, conftest and subproject narrowing then see their whole scope. The receiver scope is by stem only, which is the residual gap: a receiver type defined in a file with another stem. That residual case is the one the guided retry already covers when narrowing leaves the reference ambiguous.

**Files:**
- Modify: `internal/registry/candidates.go` (extract the row scan), `internal/registry/guided.go` (`InPathPrefix`)
- Create: `internal/resolve/infer/window.go`
- Modify: `internal/resolve/infer/resolver.go`
- Create: `internal/pipeline/window_test.go`

- [ ] **Step 1: Failing test**

Create `internal/pipeline/window_test.go`:

```go
package pipeline

import (
	"context"
	"strings"
	"testing"
)

// TestNarrowingSeesPastTheWindow: test_x.py's own helper is past the
// 1,000-row candidate window; the same-file rule must still find it.
func TestNarrowingSeesPastTheWindow(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		b.WriteString("def helper():\n    pass\n\n")
	}
	h := newHarness(t, map[string]string{
		"tests/conftest.py": "def helper():\n    pass\n",
		"tests/d/many.py":   b.String(),
		"tests/test_x.py":   "def helper():\n    pass\n\ndef test_a():\n    helper()\n",
	})
	if _, err := Resolve(context.Background(), h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT f.path FROM edges e
		  JOIN symbols src ON src.id = e.src_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files f ON f.id = d.file_id
		 WHERE e.index_run_id = ? AND src.name = 'test_a' AND d.name = 'helper'`, h.runID).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != "tests/test_x.py" {
		t.Errorf("test_a's call bound to helper in %s, want tests/test_x.py (its own file)", path)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestNarrowingSeesPastTheWindow -v 2>&1 | grep -E '^(--- |    |ok|FAIL)'`
Expected: FAIL, with `test_a's call bound to helper in tests/conftest.py, want tests/test_x.py (its own file)`.

- [ ] **Step 2: Registry — a prefix lookup**

In `internal/registry/candidates.go`, move the row loop of `fetch` into a helper, and make `fetch` call it:

```go
// scanCandidates appends each row (the column list fetch selects) to out by
// name, interning as fetch does, and closes rows.
func (c *CandidateCache) scanCandidates(rows *sql.Rows, out map[string][]SymbolIndexEntry) error {
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e SymbolIndexEntry
		var exported, paramCount, flags int
		if err := rows.Scan(&e.ID, &e.Name, &e.FQN, &e.Kind, &e.FileID, &e.FilePath,
			&exported, &paramCount, &e.Language, &e.ReturnType, &flags, &e.Line, &e.Col); err != nil {
			return err
		}
		e.Exported = exported == 1
		e.setFlags(flags)
		e.ParamCount = model.Arity(paramCount)
		e.FilePath = c.internPath(e.FilePath)
		e.Kind = c.internKind(e.Kind)
		e.Language = c.internKind(e.Language)
		e.ReturnType = c.internKind(e.ReturnType)
		if bucket, ok := out[e.Name]; ok {
			e.Name = bucket[0].Name
			out[e.Name] = append(bucket, e)
			continue
		}
		out[e.Name] = []SymbolIndexEntry{e}
	}
	return rows.Err()
}
```

In `fetch`, replace everything from `for rows.Next() {` through the final `_ = rows.Close()` of the chunk with:

```go
		if err := c.scanCandidates(rows, out); err != nil {
			return nil, err
		}
```

Add `"database/sql"` to the imports if it is missing.

In `internal/registry/guided.go`, add:

```go
// InPathPrefix returns the definitions of each name in files whose path
// starts with prefix + "/", past the per-name window, in CandidateBefore
// order.
func (c *CandidateCache) InPathPrefix(ctx context.Context, names []string, prefix string) (map[string][]SymbolIndexEntry, error) {
	out := make(map[string][]SymbolIndexEntry, len(names))
	if len(names) == 0 || prefix == "" {
		return out, nil
	}
	lo, hi := prefix+"/", prefix+"0" // '0' is the byte after '/'
	for start := 0; start < len(names); start += candidateChunk {
		chunk := names[start:min(start+candidateChunk, len(names))]
		args := []any{c.runID, lo, hi}
		for _, n := range chunk {
			args = append(args, n)
		}
		rows, err := c.reg.db.QueryContext(ctx, `
			SELECT s.id, s.name, s.fqn, s.kind, s.file_id, f.path, s.exported, s.param_count,
			       f.language, s.return_type, s.flags, s.start_line, s.start_col
			  FROM files f JOIN symbols s ON s.file_id = f.id
			 WHERE f.index_run_id = ? AND f.path >= ? AND f.path < ?
			   AND s.name IN (`+placeholders(len(chunk))+`)
			 ORDER BY s.name, f.path, s.start_line, s.start_col, s.id`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: candidates under %s: %w", prefix, err)
		}
		if err := c.scanCandidates(rows, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}
```

- [ ] **Step 3: Resolver — widen cut lists**

Create `internal/resolve/infer/window.go`:

```go
package infer

import (
	"context"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// PrefixCandidates is the optional port that reads a name's definitions under
// a directory past the per-name window (registry.CandidateCache has it).
type PrefixCandidates interface {
	InPathPrefix(ctx context.Context, names []string, prefix string) (map[string][]registry.SymbolIndexEntry, error)
}

// widenTruncated adds, to every candidate list the source cut at its window,
// the name's definitions in each scope pickCapped narrows by: the file, its
// conftest ancestors, its subproject, and files named like a receiver it
// uses. Without this the narrowing ran over an arbitrary subset and could
// bind a reference the full list would have bound elsewhere (README M9).
// Lists are copied, never appended to in place: the cache owns them.
func (r *Resolver) widenTruncated(ctx context.Context, fr registry.FileRefs, symbols map[string][]registry.SymbolIndexEntry) error {
	if r.guide == nil {
		return nil
	}
	lim := r.guide.PerNameLimit()
	if lim <= 0 {
		return nil
	}
	var cut []string
	for n, cs := range symbols {
		if len(cs) >= lim {
			cut = append(cut, n)
		}
	}
	if len(cut) == 0 {
		return nil
	}
	sort.Strings(cut)

	recs, err := r.guide.Files(ctx)
	if err != nil {
		return err
	}
	ids := []int64{fr.FileID}
	stems := map[string]bool{}
	for _, ref := range fr.Refs {
		if ref.Receiver != "" {
			stems[strings.ToLower(ref.Receiver)] = true
		}
	}
	conftests := map[string]bool{}
	if isPythonTest(fr.Path) {
		for d := path.Dir(fr.Path); ; d = path.Dir(d) {
			if d == "." || d == "/" {
				conftests["conftest.py"] = true
				break
			}
			conftests[d+"/conftest.py"] = true
		}
	}
	for _, f := range recs {
		base := path.Base(f.Path)
		stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
		if conftests[f.Path] || (stems[stem] && len(ids) < maxGuidedFiles) {
			ids = append(ids, f.ID)
		}
	}
	extra, err := r.guide.InFiles(ctx, cut, ids)
	if err != nil {
		return err
	}
	if pc, ok := r.candidates.(PrefixCandidates); ok {
		if proj := r.subprojectOf(fr.Path); proj != "" {
			under, err := pc.InPathPrefix(ctx, cut, proj)
			if err != nil {
				return err
			}
			for n, cs := range under {
				extra[n] = append(extra[n], cs...)
			}
		}
	}
	for _, n := range cut {
		if len(extra[n]) == 0 {
			continue
		}
		have := map[int64]bool{}
		merged := slices.Clone(symbols[n])
		for _, c := range merged {
			have[c.ID] = true
		}
		for _, c := range extra[n] {
			if !have[c.ID] {
				have[c.ID] = true
				merged = append(merged, c)
			}
		}
		sort.SliceStable(merged, func(i, j int) bool { return registry.CandidateBefore(merged[i], merged[j]) })
		symbols[n] = merged
	}
	return nil
}
```

Check these against the code:
- `registry.FileRefs` (`references.go:172`) has `FileID`, `Path` and `Refs []Reference`; check that `Reference` has `Receiver`.
- `registry.FileRec` (from `Files`) has `ID` and `Path`.
- Each reference's own name is not needed: stems are taken from every receiver in the file, which over-includes and is harmless.

In `resolver.go`, `ResolveFile`, right after the `symbols, err := r.candidates.Candidates(...)` error check (~507) and **before** the `spec.FoldNames` block, add:

```go
	if err := r.widenTruncated(ctx, fr, symbols); err != nil {
		return nil, nil, fmt.Errorf("widen candidates for %s: %w", fr.Path, err)
	}
```

The guided retry keeps working: a widened list is still at least `lim` long, so `truncated` still reports it cut, and `definitionsIn` still asks the index for the source's files.

- [ ] **Step 4: Run**

Run: `go test -race ./internal/pipeline/ -run 'TestNarrowingSeesPastTheWindow|TestStreamingResolutionMatchesPreloadedIndex|TestCandidateCapPreservesTheAmbiguousVerdict|Equivalence' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: every test PASS. `TestStreamingResolutionMatchesPreloadedIndex` compares the windowed resolver against the preloaded one, and the widening makes them agree more, never less. If it fails, the preloaded path (`resolvePreloaded`, `resolve_equivalence_test.go:168`) has no window, so a disagreement names a scope this task still misses. Report it.

- [ ] **Step 5: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/resolve/... ./internal/registry/... ./internal/pipeline/...
git add internal/registry/candidates.go internal/registry/guided.go internal/resolve/infer/window.go internal/resolve/infer/resolver.go internal/pipeline/window_test.go
git commit -m "resolve: a call is narrowed over every definition in its own file, conftest chain and subproject, not the first thousand by path"
```

---
## Task 13: Store the resolver's own import targets (`file_import_targets`)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/resolve/infer/guided.go:108-176` (`guidedIndex`, `newFileGuide`), `:245` (`importFiles`);
>   - `internal/resolve/infer/resolver.go:57-70` (`Options`), `:469-500` (`ResolveFile`, `buildImportSet`);
>   - `internal/pipeline/resolve.go:155-170, 420-450` (resolver construction, the per-file loop);
>   - `internal/registry/replace_inplace.go` (`perFileTables`).
> - Do not touch: `importFiles` itself (the stored targets must be exactly what it computes).
> - Depends on: Task 6 (the table joins `perFileTables`). Independent of Tasks 10-12.
> - Done when: `go test -race ./internal/resolve/... ./internal/registry/... ./internal/pipeline/...` passes, including `TestResolveRecordsImportTargets`.

**Files:**
- Create: `internal/store/migrations/NNNN_file_import_targets.sql`
- Create: `internal/registry/importtargets.go`
- Create: `internal/resolve/infer/importtargets.go`
- Modify: `internal/resolve/infer/resolver.go`, `internal/pipeline/resolve.go`, `internal/registry/replace_inplace.go`
- Create: `internal/pipeline/importtargets_test.go`

- [ ] **Step 1: Failing test**

Create `internal/pipeline/importtargets_test.go`:

```go
package pipeline

import (
	"context"
	"testing"
)

func TestResolveRecordsImportTargets(t *testing.T) {
	h := newHarness(t, map[string]string{
		"pkg/util.py": "def helper():\n    pass\n",
		"app/main.py": "from pkg.util import helper\n\ndef main():\n    helper()\n",
	})
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := h.reg.ImportTargetsOf(ctx, h.runID, "app/main.py")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Paths) != 1 || got.Paths[0] != "pkg/util.py" || got.Wide {
		t.Errorf("targets of app/main.py = %+v, want [pkg/util.py], not wide", got)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestResolveRecordsImportTargets`
Expected: FAIL. `h.reg.ImportTargetsOf undefined`.

- [ ] **Step 2: Migration and registry**

Create `internal/store/migrations/NNNN_file_import_targets.sql`:

```sql
-- NNNN_file_import_targets: the files each file's imports resolve to, as the
-- resolver's own importFiles computed them at its last resolve. wide = 1 when
-- an import matched more files than a guided lookup reads (the resolver then
-- treats that import as naming no one file), so a reader must not narrow.
CREATE TABLE file_import_targets (
    file_id      INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    target_id    INTEGER NOT NULL,   -- a files.id; 0 on the one row marking wide
    PRIMARY KEY (file_id, target_id)
) WITHOUT ROWID;
CREATE INDEX idx_file_import_targets_target ON file_import_targets (index_run_id, target_id);
```

Create `internal/registry/importtargets.go`:

```go
package registry

import (
	"context"
	"fmt"
	"sort"
)

// ImportTargets is what one file's imports resolve to.
type ImportTargets struct {
	Paths []string
	Wide  bool
}

// SetImportTargets replaces a file's recorded import targets.
func (r *Registry) SetImportTargets(ctx context.Context, runID, fileID int64, targets []int64, wide bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: import targets: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_import_targets WHERE file_id = ?`, fileID); err != nil {
		return fmt.Errorf("registry: import targets: %w", err)
	}
	if wide {
		targets = append([]int64{0}, targets...)
	}
	for _, t := range targets {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO file_import_targets (file_id, index_run_id, target_id) VALUES (?, ?, ?)`,
			fileID, runID, t); err != nil {
			return fmt.Errorf("registry: import targets: %w", err)
		}
	}
	return tx.Commit()
}

// ImportTargetsOf reads one file's recorded targets, by path.
func (r *Registry) ImportTargetsOf(ctx context.Context, runID int64, path string) (ImportTargets, error) {
	var out ImportTargets
	rows, err := r.db.QueryContext(ctx, `
		SELECT t.target_id, COALESCE(d.path, '') FROM file_import_targets t
		  JOIN files f ON f.id = t.file_id
		  LEFT JOIN files d ON d.id = t.target_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path)
	if err != nil {
		return out, fmt.Errorf("registry: import targets of %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return out, err
		}
		if id == 0 {
			out.Wide = true
			continue
		}
		if p != "" {
			out.Paths = append(out.Paths, p)
		}
	}
	sort.Strings(out.Paths)
	return out, rows.Err()
}

// FilesImportingFiles is the files whose recorded imports resolve to any of
// the given files, plus wide reports whether any file of the run has a wide
// row or no row at all (then a caller must not narrow by imports).
func (r *Registry) FilesImportingFiles(ctx context.Context, runID int64, targets []int64) (ids []int64, wide bool, err error) {
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM file_import_targets WHERE index_run_id = ? AND target_id = 0)
		    OR EXISTS (SELECT 1 FROM files f WHERE f.index_run_id = ?
		                 AND NOT EXISTS (SELECT 1 FROM file_import_targets t WHERE t.file_id = f.id)
		                 AND EXISTS (SELECT 1 FROM file_imports i WHERE i.file_id = f.id))`,
		runID, runID).Scan(&wide); err != nil {
		return nil, false, fmt.Errorf("registry: import coverage: %w", err)
	}
	ids, err = r.fileIDs(ctx, `
		SELECT DISTINCT file_id FROM file_import_targets
		 WHERE index_run_id = ? AND target_id IN (SELECT value FROM json_each(?))`, runID, jsonIDs(targets))
	return ids, wide, err
}
```

A file with imports but no row means "not recorded yet" (an index from before this task). The second `EXISTS` makes it wide.

Add `"file_import_targets"` to `perFileTables` in `replace_inplace.go`. Resolve re-records the targets for every file it resolves, and an in-place replace clears the stale ones.

- [ ] **Step 3: Resolver hook**

Add to `infer.Options` (`resolver.go:57`):

```go
	// OnImportTargets, when set, receives for each resolved file the files
	// its imports resolve to (importFiles), and wide = true when an import
	// matched more than maxGuidedPerImport files. Requires a GuidedCandidates
	// source; without one it is never called.
	OnImportTargets func(fileID int64, targets []int64, wide bool)
```

Create `internal/resolve/infer/importtargets.go`:

```go
package infer

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// reportImportTargets computes the file's import targets exactly as the
// guided lookup does and hands them to Options.OnImportTargets.
func (r *Resolver) reportImportTargets(ctx context.Context, spec LanguageSpec, fr registry.FileRefs, imports importSet) error {
	if r.opts.OnImportTargets == nil || r.guide == nil {
		return nil
	}
	gf, err := r.guidedIndex(ctx)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	var out []int64
	wide := false
	for _, e := range imports.imports {
		files := r.importFiles(gf, spec, fr, imports, e)
		if len(files) > maxGuidedPerImport {
			wide = true
			continue
		}
		for _, i := range files {
			if id := gf.recs[i].ID; !seen[id] && id != fr.FileID {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	r.opts.OnImportTargets(fr.FileID, out, wide)
	return nil
}
```

In `ResolveFile`, right after `imports := buildImportSet(spec, fileImports)` (~494), add:

```go
	if err := r.reportImportTargets(ctx, spec, fr, imports); err != nil {
		return nil, nil, fmt.Errorf("import targets of %s: %w", fr.Path, err)
	}
```

If `spec` is not yet in scope at that line, move the call to the first line after both `spec` and `imports` exist.

- [ ] **Step 4: Pipeline writes them**

In `internal/pipeline/resolve.go`, before `infer.NewStreaming` (~161):

```go
	type targetRow struct {
		file    int64
		targets []int64
		wide    bool
	}
	var targetRows []targetRow
```

Then add to the `infer.Options{...}` literal:

```go
		OnImportTargets: func(fileID int64, targets []int64, wide bool) {
			targetRows = append(targetRows, targetRow{fileID, targets, wide})
		},
```

After the per-file loop ends and its last flush has run, before the run-wide tail, write them:

```go
	for _, t := range targetRows {
		if err := reg.SetImportTargets(ctx, runID, t.file, t.targets, t.wide); err != nil {
			return stats, err
		}
	}
```

One transaction per file is fine for a first cut. If `Resolve` over a large fixture slows measurably (`go test -bench . ./internal/pipeline/ -run XXX -bench Resolve` before and after), batch the rows into one transaction with a `SetImportTargetsBatch` and report it.

- [ ] **Step 5: Run, vet, commit**

Run: `go test -race ./internal/pipeline/ -run 'TestResolveRecordsImportTargets|Equivalence|TestStreaming' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`. If `importFiles` resolves `from pkg.util import helper` to more than one file, print `got` and assert on what it actually returns. The table must equal the resolver's view, whatever it is.

```bash
go vet ./... && go test -race ./internal/resolve/... ./internal/registry/... ./internal/pipeline/... ./internal/store/...
git add internal/store/migrations/*_file_import_targets.sql internal/registry/importtargets.go internal/registry/replace_inplace.go internal/resolve/infer/importtargets.go internal/resolve/infer/resolver.go internal/pipeline/resolve.go internal/pipeline/importtargets_test.go
git commit -m "resolve: record which files each file's imports resolve to"
```

---

## Task 14: Exact import scope above the cap; a guard that keeps names under the cap wide

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/crossing.go` (Task 11: `scopedSelection`);
>   - `internal/registry/importtargets.go` (Task 13);
>   - Correction 11 at the top of this plan.
> - Do not touch: `splitCrossing`'s threshold (≤ 8 stays wide; Correction 11).
> - Depends on: Tasks 11, 13. **W0** mutation fuzz and selection-superset gate the merge.
> - Done when: `go test -race ./internal/pipeline/...` passes, including `TestUnderTheCapStaysWide` and `TestCrossingEquivalence`.

**Files:**
- Modify: `internal/pipeline/crossing.go`
- Create: `internal/pipeline/locality_test.go`

- [ ] **Step 1: The guard test**

Create `internal/pipeline/locality_test.go`:

```go
package pipeline

import "testing"

// TestUnderTheCapStaysWide: c.py imports nothing, yet its call binds to
// b.py's run because only that definition takes two arguments. Changing
// b.py's arity must re-resolve c.py, so no import-based narrowing may apply
// to a name with this few definitions (Correction 11).
func TestUnderTheCapStaysWide(t *testing.T) {
	tree := map[string]string{
		"a/a.py": "def run(x):\n    return x\n",
		"b/b.py": "def run(x, y):\n    return x\n",
		"c/c.py": "def go():\n    run(1, 2)\n",
	}
	ops := []equivOp{writeOp("b/b.py", "def run(x):\n    return x\n")}
	checkEquivalent(t, tree, ops, EngineV2)
}
```

Run: `go test ./internal/pipeline/ -run TestUnderTheCapStaysWide -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS before and after this task. It pins the threshold against a later "optimisation".

- [ ] **Step 2: Exact importers in `scopedSelection`**

In `internal/pipeline/crossing.go`, `scopedSelection`, replace the `filesImporting(...)` call and the `imp` map construction with:

```go
		originIDs := make([]int64, 0, len(sn.origin))
		for _, o := range sn.origin {
			for id, f := range byID {
				if f.Path == o {
					originIDs = append(originIDs, id)
				}
			}
		}
		exact, wide, err := reg.FilesImportingFiles(ctx, runID, originIDs)
		if err != nil {
			return nil, err
		}
		imp := map[int64]bool{}
		for _, id := range exact {
			imp[id] = true
		}
		if wide {
			// Some file's targets are unknown or too broad: fall back to the
			// name-based importer heuristic, which over-approximates.
			heur, err := filesImporting(ctx, reg, runID, byID, nil, nil, nil, importKeys)
			if err != nil {
				return nil, err
			}
			for _, id := range heur {
				imp[id] = true
			}
		}
```

Keep the `importKeys` loop above it; the fallback uses it. Build a `byPath` map once at the top of `scopedSelection` instead of the inner loop over `byID`, if the linter flags the nested loop.

- [ ] **Step 3: Run, vet, commit**

Run: `go test -race ./internal/pipeline/ -run 'TestUnderTheCap|TestCrossing|Equivalence' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

```bash
go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/...
git add internal/pipeline/crossing.go internal/pipeline/locality_test.go
git commit -m "incremental: above the candidate cap, the import scope of a changed name is the resolver's own import targets"
```

---
## Task 15: M10 — run-wide passes once per incremental pass, not once per ancestry round

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/resolve.go:13-40` (`ResolveOptions`), `:107-120`, `:280-395` (the run-wide tail: mounts, handlers, client calls, infra, event unification);
>   - `internal/pipeline/reresolve.go:375-460` (the round loop calling `Resolve`).
> - Do not touch: what the tail does or its order. This task only moves where it runs.
> - Depends on: Task 7. Not behind the flag for full `resolve` (unchanged); under v1 the incremental round loop stays as it is.
> - Done when: `go test -race ./internal/pipeline/...` passes, including `TestRunWideOncePerPassV2`.

**Files:**
- Modify: `internal/pipeline/resolve.go`, `internal/pipeline/reresolve.go`, `internal/pipeline/incremental.go`
- Modify: `internal/pipeline/identity_equivalence_test.go`

- [ ] **Step 1: Failing test**

Append to `internal/pipeline/identity_equivalence_test.go`:

```go
// TestRunWideOncePerPassV2: a supertype move takes two ancestry rounds; the
// run-wide binders run once, after the last.
func TestRunWideOncePerPassV2(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.py": "class A:\n    def run(self):\n        pass\n",
		"b.py": "from a import A\n\nclass B(A):\n    pass\n",
		"c.py": "from b import B\n\nclass C(B):\n    pass\n\ndef go(c: C):\n    c.run()\n",
	})
	h.resolveAll()
	h.write("b.py", "class B:\n    def run(self):\n        pass\n")
	st := h.syncWith(EngineV2)
	if st.RunWidePasses != 1 {
		t.Errorf("run-wide passes = %d, want 1", st.RunWidePasses)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestRunWideOncePerPassV2`
Expected: FAIL. `st.RunWidePasses undefined`.

- [ ] **Step 2: Split `Resolve`**

In `internal/pipeline/resolve.go`:

1. Add to `ResolveOptions`:

```go
	// SkipRunWide stops after the references are bound, before the passes
	// that read the whole run (router mounts, endpoint handlers, client
	// calls, deployment units, event unification). The caller runs them once
	// with RunWide.
	SkipRunWide bool
```

2. Cut everything from the line `var mounts RouteMountStats` to the final `return stats, nil` out of `Resolve`, and put it in a new function:

```go
// RunWide is the part of Resolve that reads the whole run. It runs after
// every reference of the pass is bound: the router mounts, the endpoint
// handlers, the client calls, the deployment units and the event symbols.
func RunWide(ctx context.Context, reg *registry.Registry, runID int64, opts ResolveOptions) error {
	// <the cut block, unchanged, with every `return stats, err` written as
	// `return err` and the final `return stats, nil` as `return nil`>
}
```

   Write out the cut block in full in the new function. It is about 80 lines of existing code; the only edits are the returns. If the block reads `stats` (for example, to add counts), pass `stats *infer.Stats` as a parameter and keep those lines.

3. In `Resolve`, where the block was:

```go
	if opts.SkipRunWide {
		return stats, nil
	}
	if err := RunWide(ctx, reg, runID, opts); err != nil {
		return stats, err
	}
	return stats, nil
```

- [ ] **Step 3: One run-wide pass under v2**

In `internal/pipeline/reresolve.go`:
- Add `runWide int` to `reresolvePlan`.
- Pass the engine into `reresolveIncremental` (Task 11 added the parameter).
- Change the round's call to:

```go
		if _, err := Resolve(ctx, reg, runID, ResolveOptions{
			SkipGoMounts: !goChanged, SkipRouteMounts: !routesTouched, SkipRunWide: engine.V2(),
		}); err != nil {
			return nil, err
		}
		if !engine.V2() {
			p.runWide++
		}
```

- After the round loop ends (before the function's final return):

```go
	if engine.V2() {
		if err := RunWide(ctx, reg, runID, ResolveOptions{SkipGoMounts: !goChanged, SkipRouteMounts: !routesTouched}); err != nil {
			return nil, err
		}
		p.runWide++
	}
```

In `internal/pipeline/incremental.go`:
- Add `RunWidePasses int` to `IncrementalStats`, with the comment `// times the run-wide binders ran in the pass`.
- After `reresolveIncremental` returns, set `stats.RunWidePasses = plan.runWide`.

- [ ] **Step 4: Run, vet, commit**

Run: `go test -race ./internal/pipeline/ -run 'TestRunWideOncePerPassV2|Equivalence|Mount|Handler|ClientCall|Event' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

If `TestRunWideOncePerPassV2` reports 1 under v1 too, the fixture took a single round. Then make the hierarchy one level deeper (add `d.py` with `class D(C)`) until v1 counts ≥ 2: check with `h.syncWith(EngineV1)` on a twin harness, and keep the v2 assertion at 1.

```bash
go vet ./... && go test -race ./internal/pipeline/...
git add internal/pipeline/resolve.go internal/pipeline/reresolve.go internal/pipeline/incremental.go internal/pipeline/identity_equivalence_test.go
git commit -m "incremental: under engine v2 route, handler, client-call, infra and event passes run once per update, not once per ancestry round"
```

---

## Task 16: Fact-family hashes drive scoped binders (tables, config, client calls)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/registry/dataaccess.go:84-215` (`BindTableAccesses`), `internal/registry/configdeps.go:35-120` (`BindConfigUsages`), `internal/registry/clientcalls.go:137-230` (`BindClientCalls`);
>   - `internal/pipeline/incremental.go:395-410` (`tableTouched`, `configTouched`), `:540-560` (where they are used);
>   - `internal/analyze/analyze.go:40-80` (`analyze.Result`);
>   - `internal/pipeline/filehash.go` (Task 10).
> - Do not touch: `withEventRereads` and `routeMountTouched`. Under v2 they keep their v1 behaviour in this release (see the last step for why).
> - Depends on: Tasks 10, 15. **W0** selection-superset and mutation fuzz gate the merge.
> - Done when: `go test -race ./internal/registry/... ./internal/pipeline/...` passes, including `TestScopedBindersMatchRunWide` and `TestFamilyHashes`.

**Rule.** Each binder joins **use** rows (accesses, reads, calls) to **declaration** rows (tables, config keys, endpoints). All three binders are additive (`INSERT OR IGNORE` edges plus `markBindings`). The rebind needed after a pass is:
- **declaration side changed** in any changed, added or deleted file: the hash of that file's declarations of the family differs, or the file was added or deleted with a non-empty declaration hash. A use anywhere may now bind differently, so run the binder run-wide, as v1 does.
- **only the use side changed**: the changed files' use rows were cleared and re-inserted unbound. Run the binder over those files only.
- **neither**: skip it.

The hashes:

| Family | Declaration side | Use side |
|---|---|---|
| tables | symbols of kind `table` and the file's `Analysis.Columns`; for ORM models, every class symbol of a file in a language with ORM models (read `ormModels` in `dataaccess.go` to get the exact kinds and languages it reads, and use exactly those) | `Analysis.Accesses` |
| config | symbols of kind `configuration` | `Analysis.ConfigReads` |
| client calls | symbols of kind `endpoint` plus `Analysis.Exposures` | `facts.Calls` |

The hashes are stored in the `file_hashes` columns from Task 10: `tables`, `config`, `client_calls` hold the declaration hash. The use side needs no stored hash, because the changed file's use rows are always rewritten.

**Files:**
- Modify: `internal/registry/dataaccess.go`, `internal/registry/configdeps.go`, `internal/registry/clientcalls.go`
- Create: `internal/registry/scopedbind_test.go`
- Modify: `internal/pipeline/filehash.go`, `internal/pipeline/filehash_test.go`, `internal/pipeline/sink.go`, `internal/pipeline/incremental.go`

- [ ] **Step 1: Scoped binders — failing test**

Create `internal/registry/scopedbind_test.go`:

```go
package registry

import (
	"context"
	"testing"
)

// TestScopedBindersMatchRunWide: on an empty run each scoped binder accepts a
// file list and does no more than the run-wide one.
func TestScopedBindersMatchRunWide(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	if _, err := r.BindTableAccessesIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.BindConfigUsagesIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.BindClientCallsIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
}
```

The behavioural check is the pipeline equivalence in Step 5. This test pins the API.

Run: `go test ./internal/registry/ -run TestScopedBindersMatchRunWide`
Expected: FAIL. `undefined: BindTableAccessesIn`.

- [ ] **Step 2: Scoped binders — implementation**

For each of the three binders, apply the same mechanical change. `BindTableAccesses` is shown; apply the same to `BindConfigUsages` and `BindClientCalls`:

```go
// BindTableAccesses binds every table access of the run.
func (r *Registry) BindTableAccesses(ctx context.Context, runID int64) (AccessBindStats, error) {
	return r.bindTableAccesses(ctx, runID, nil, false)
}

// BindTableAccessesIn binds the table accesses of the given files only, for
// an incremental pass in which no table declaration changed.
func (r *Registry) BindTableAccessesIn(ctx context.Context, runID int64, fileIDs []int64) (AccessBindStats, error) {
	return r.bindTableAccesses(ctx, runID, fileIDs, true)
}
```

Rename the existing body to `bindTableAccesses(ctx context.Context, runID int64, fileIDs []int64, scoped bool) (AccessBindStats, error)`. Change its row query from:

```go
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, table_name, access, verb, COALESCE(src_symbol_id, 0),
		       start_line, certain, file_id
		  FROM table_accesses
		 WHERE index_run_id = ?`, runID)
```

to:

```go
	q := `
		SELECT id, table_name, access, verb, COALESCE(src_symbol_id, 0),
		       start_line, certain, file_id
		  FROM table_accesses
		 WHERE index_run_id = ?`
	args := []any{runID}
	if scoped {
		q += ` AND file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(fileIDs))
	}
	rows, err := r.db.QueryContext(ctx, q, args...)
```

For `BindConfigUsages` (`configdeps.go:35`), the use query is `FROM config_usages WHERE index_run_id = ?`. For `BindClientCalls` (`clientcalls.go:137`), it is `FROM client_calls WHERE index_run_id = ?`. Make the identical change to each one's **use-row** query only; their declaration lookups stay run-wide. If a binder deletes or resets anything run-wide before binding (read the whole function first), make that reset scoped too under `scoped`, with the same `file_id IN` filter. If it cannot be scoped, stop and report: that binder stays run-wide.

Run: `go test -race ./internal/registry/ -run 'TestScopedBinders|Bind' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`.

- [ ] **Step 3: Family hashes**

Append to `internal/pipeline/filehash.go`:

```go
// FamilyHashes is the declaration side of each run-wide fact family for one
// file (see Task 16's table). Positions are left out, as in SummaryHash.
func FamilyHashes(facts FileFacts, symbols []model.Symbol) registry.FileHashes {
	hash := func(parts []string) string {
		if len(parts) == 0 {
			return "none"
		}
		sort.Strings(parts)
		h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		return hex.EncodeToString(h[:])
	}
	var tables, config, endpoints []string
	for _, s := range symbols {
		switch s.Kind {
		case model.KindTable:
			tables = append(tables, string(s.Kind)+"\x1f"+s.FQN)
		case model.KindConfiguration:
			config = append(config, s.FQN)
		case model.KindEndpoint:
			endpoints = append(endpoints, s.FQN+"\x1f"+s.Signature)
		}
		if ormModelKind(facts.File.Language, s.Kind) {
			tables = append(tables, "model\x1f"+s.FQN)
		}
	}
	for _, c := range facts.Analysis.Columns {
		tables = append(tables, fmt.Sprintf("col\x1f%+v", columnKey(c)))
	}
	for _, e := range facts.Analysis.Exposures {
		endpoints = append(endpoints, fmt.Sprintf("exp\x1f%+v", exposureKey(e)))
	}
	return registry.FileHashes{Tables: hash(tables), Config: hash(config), ClientCalls: hash(endpoints)}
}
```

`ormModelKind`, `columnKey` and `exposureKey` are small helpers the executor writes after reading the code:
- `ormModelKind(lang, kind)`: true for exactly the symbol kinds and languages `Registry.ormModels` reads (`dataaccess.go`). If `ormModels` reads every class of the run, return true for `model.KindClass` in every language.
- `columnKey(c analyze.ColumnFact)` and `exposureKey(e analyze.Exposure)`: copy each struct with its position fields (anything named `Line`, `Col`, `Range`) zeroed.

`"none"` is the hash of an empty declaration side. It differs from `""` (not computed), so a file with no declarations compares equal to itself.

Add `"fmt"`, `"sort"` and `"strings"` to the imports.

Add to `filehash_test.go`:

```go
func TestFamilyHashes(t *testing.T) {
	facts := FileFacts{File: model.File{Path: "db.sql", Language: "sql"}}
	syms := []model.Symbol{{Kind: model.KindTable, Name: "users", FQN: "db.sql:users"}}
	a := FamilyHashes(facts, syms)
	syms[0].Range.Start.Line = 40
	if b := FamilyHashes(facts, syms); b != a {
		t.Error("moving a table declaration changed the tables hash")
	}
	syms[0].FQN = "db.sql:accounts"
	if b := FamilyHashes(facts, syms); b.Tables == a.Tables {
		t.Error("renaming a table did not change the tables hash")
	}
	if a.Config != "none" || a.ClientCalls != "none" {
		t.Errorf("empty families hash %q %q, want none", a.Config, a.ClientCalls)
	}
}
```

- [ ] **Step 4: Write them, and decide per family in the pass**

- `sink.go`: build the `registry.FileHashes` from Task 10 with the family fields merged in: `h := FamilyHashes(facts, symbols); h.Summary = SummaryHash(...)`, then `SetFileHashes(ctx, fileID, h)`.
- `incremental.go`, per changed file, under v2:
  1. compute `fam := FamilyHashes(facts, symbols)`;
  2. read the stored hashes with `reg.StoredFileHashes(ctx, runID, f.Path)` **before** `ReplaceFile`;
  3. pass `WithFileHashes` with `Summary` and the families together;
  4. record per family whether the declaration side changed (stored missing, stored `""`, or different) in three booleans `declTables`, `declConfig`, `declCalls`; keep the old `tableTouched` / `configTouched` logic for the use side.

  For a deleted file: read its stored hashes before deletion (in `planReresolve` under v2, alongside the eager snapshot of deleted files). A family whose stored hash is not `"none"` sets that family's `decl*`. For an added file, a family hash other than `"none"` sets it.
- Replace the two binder blocks at ~546-555 with:

```go
		changedIDs := plan.changedFileIDs(ctx, reg, runID) // the ids of p.after's paths
		switch {
		case opts.Engine.V2() && !declTables && tableTouched:
			if _, err := reg.BindTableAccessesIn(ctx, runID, changedIDs); err != nil {
				return stats, fmt.Errorf("bind table accesses: %w", err)
			}
		case tableTouched || (opts.Engine.V2() && declTables):
			if _, err := reg.BindTableAccesses(ctx, runID); err != nil {
				return stats, fmt.Errorf("bind table accesses: %w", err)
			}
		}
		switch {
		case opts.Engine.V2() && !declConfig && configTouched:
			if _, err := reg.BindConfigUsagesIn(ctx, runID, changedIDs); err != nil {
				return stats, fmt.Errorf("bind config usages: %w", err)
			}
		case configTouched || (opts.Engine.V2() && declConfig):
			if _, err := reg.BindConfigUsages(ctx, runID); err != nil {
				return stats, fmt.Errorf("bind config usages: %w", err)
			}
		}
```

  Write `changedFileIDs` on `reresolvePlan`: read `reg.RunFiles` once and map the paths in `p.after` to ids. Client calls bind inside `RunWide` (Task 15). Under v2, pass a new `ResolveOptions.ClientCallFiles []int64` plus `ClientCallsScoped bool`, set when `!declCalls`. In `RunWide`, call `BindClientCallsIn(ctx, runID, opts.ClientCallFiles)` instead of `BindClientCalls` when `ClientCallsScoped` is true.

- [ ] **Step 5: Equivalence cases for the families**

Add to `identity_equivalence_test.go`, and run under both engines with `checkEquivalent`:
- a new table access in a changed file;
- a renamed table;
- a removed config key;
- a new client call;
- a removed endpoint.

Copy the file shapes from the existing tests that exercise each binder:
- `TestIncrementalBindsNewTableAccesses` (`reresolve_equivalence_test.go:469`);
- `grep -n "func Test.*Config\|func Test.*ClientCall" internal/pipeline/*_test.go`.

Run: `go test -race ./internal/pipeline/ -run 'Family|Equivalence|Binds' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

- [ ] **Step 6: Events and routes stay on the v1 rule in this release**

Do not change `withEventRereads` or `routeMountTouched`. Record the reason in a comment above `withEventRereads`:

```go
// Under engine v2 this still runs as in v1. Kept event symbols keep their
// ids, so most rereads are no longer needed, but deciding which are needed
// requires the replace report of the file being re-read, which exists only
// after the loop that this function feeds. Restructuring the loop into two
// passes is tracked as W5 follow-up; reading too much is slower, never wrong.
```

- [ ] **Step 7: Vet, race, commit**

```bash
go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/...
git add internal/registry/dataaccess.go internal/registry/configdeps.go internal/registry/clientcalls.go internal/registry/scopedbind_test.go internal/pipeline/filehash.go internal/pipeline/filehash_test.go internal/pipeline/sink.go internal/pipeline/incremental.go internal/pipeline/reresolve.go internal/pipeline/resolve.go internal/pipeline/identity_equivalence_test.go
git commit -m "incremental: under engine v2 table, config and client-call bindings are redone only for the files that changed unless a declaration moved"
```

---

## Task 17: Durable tier — vendored and generated files take the coarse path

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/search/rrf.go:466` (`VendoredPath`);
>   - `internal/analyze/generated/generated.go:57-80` (`Header.Generated`);
>   - `internal/pipeline/reresolve.go` (`noteBefore` from Task 10);
>   - `internal/pipeline/crossing.go` (`splitCrossing`, Task 11).
> - Do not touch: v1 behaviour.
> - Depends on: Tasks 10, 11.
> - Done when: `go test -race ./internal/pipeline/...` passes, including `TestDurableFilesTakeTheCoarsePath`.

**Why.** Vendored and generated files change in bulk and rarely: a dependency bump, or a regeneration. Hashing and per-scope counting cost more there than they save, and generators reorder declarations freely. For a durable file, v2 therefore uses the v1 rules for that file's names:
- no summary cutoff;
- its names always wide in `splitCrossing`.

**Files:**
- Create: `internal/pipeline/durable.go`, `internal/pipeline/durable_test.go`
- Modify: `internal/pipeline/reresolve.go`, `internal/pipeline/crossing.go`, `internal/pipeline/incremental.go`

- [ ] **Step 1: Failing test**

Create `internal/pipeline/durable_test.go`:

```go
package pipeline

import "testing"

func TestDurableFilesTakeTheCoarsePath(t *testing.T) {
	h := newHarness(t, map[string]string{
		"vendor/lib/x.go": "package lib\n\nfunc X() {}\n",
		"gen/y.go":        "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage gen\n\nfunc Y() {}\n",
		"a.go":            "package p\n\nfunc A() {}\n",
	})
	h.resolveAll()
	h.write("vendor/lib/x.go", "package lib\n\nfunc X() { _ = 1 }\n")
	h.write("gen/y.go", "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage gen\n\nfunc Y() { _ = 1 }\n")
	h.write("a.go", "package p\n\nfunc A() { _ = 1 }\n")
	st := h.syncWith(EngineV2)
	if st.SummaryCutoffs != 1 || st.DurableFiles != 2 {
		t.Errorf("cutoffs %d durable %d, want 1 (a.go) and 2", st.SummaryCutoffs, st.DurableFiles)
	}
}
```

Run: `go test ./internal/pipeline/ -run TestDurableFilesTakeTheCoarsePath`
Expected: FAIL. `st.DurableFiles undefined`.

- [ ] **Step 2: Implementation**

Create `internal/pipeline/durable.go`:

```go
package pipeline

import (
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// durable reports whether a changed file takes the coarse (v1) selection
// under engine v2: vendored code, or a file whose header says a tool
// generated it.
func durable(facts FileFacts) bool {
	return search.VendoredPath(facts.File.Path) || facts.Analysis.Generated.Generated()
}
```

In `reresolvePlan` add `durable map[string]bool` (initialised in `planReresolve`). In `incremental.go`, before `plan.noteBefore(...)`, add:

```go
			if opts.Engine.V2() && plan != nil && durable(facts) {
				plan.durable[f.Path] = true
			}
```

In `noteBefore`, change the cutoff test to `if ok && stored.Summary != "" && stored.Summary == summary && !p.durable[path] {`.

In `splitCrossing`, at the top of the `for _, rel := range changed` loop:

```go
		if p.durable[rel] {
			for _, s := range p.before[rel].Symbols {
				wide[s.Name] = struct{}{}
			}
			for _, s := range p.after[rel].Symbols {
				wide[s.Name] = struct{}{}
			}
			continue
		}
```

At the end of `splitCrossing`, drop from `scoped` every name that is in `wide`; a name defined in a durable file and elsewhere is wide.

Add `DurableFiles int` to `IncrementalStats` and set it to `len(plan.durable)`.

If `search` importing into `pipeline` creates an import cycle (`go build ./...` says so), copy `VendoredPath`'s body into `durable.go` as `vendoredPath`. Then add a test that compares the two on the paths in `rrf.go`'s own test table.

- [ ] **Step 3: Run, vet, commit**

Run: `go test -race ./internal/pipeline/ -run 'Durable|Equivalence|TestCrossing|SummaryCutoff' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

```bash
go vet ./... && go test -race ./internal/pipeline/...
git add internal/pipeline/durable.go internal/pipeline/durable_test.go internal/pipeline/reresolve.go internal/pipeline/crossing.go internal/pipeline/incremental.go
git commit -m "incremental: vendored and generated files keep the coarse selection under engine v2"
```

---
## Task 18: Scope the Go type check under v2 (W3 C6 hook)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/pipeline/gotypes.go:17-80` (`GoTypesOptions`, `CheckGoTypes` collecting every Go file);
>   - W3's plan, task C6 (`docs/superpowers/plans/2026-12-02-hardening-w3-security-ci.md`, search for "C6"), for the names it actually landed;
>   - `internal/pipeline/incremental.go:505-535`.
> - Do not touch: the type checker (`internal/resolve/gotypes`), which W3 owns.
> - Depends on: **W3 C6** (it must have landed), Tasks 7 and 8.
> - Done when: `go test -race ./internal/pipeline/...` passes, including `TestGoTypesScopedUnderV2` (skipped without a `go` toolchain, like the existing type-check tests).

**Contract this task assumes from W3 C6.** Adapt the names to what landed:
- `GoTypesOptions.Files []string`: when non-nil, only these files' packages are checked, and only edges evidenced in them are retracted.
- `GoTypesScope(ctx, reg, runID, changed []string) ([]string, error)`: the dirty packages, plus their reverse importers, plus packages whose interfaces intersect the changed method sets.

If C6 landed a different shape, use C6's, and keep this task's contract: under v2, only the scoped files are type-checked, and kept compiler edges (Task 8) are reverted unless their file is in the scope.

**Files:**
- Modify: `internal/pipeline/incremental.go`
- Create: `internal/pipeline/gotypes_scope_test.go`

- [ ] **Step 1: Failing test**

Create `internal/pipeline/gotypes_scope_test.go`, using the toolchain-skip helper found in Task 8 Step 6:

```go
package pipeline

import (
	"context"
	"testing"
)

func TestGoTypesScopedUnderV2(t *testing.T) {
	skipWithoutGoToolchain(t) // the helper Task 8 found
	ctx := context.Background()
	tree := map[string]string{
		"go.mod":   "module example.com/p\n\ngo 1.22\n",
		"a/a.go":   "package a\n\nfunc A() {}\n",
		"b/b.go":   "package b\n\nimport \"example.com/p/a\"\n\nfunc B() { a.A() }\n",
		"c/c.go":   "package c\n\nfunc C() {}\n",
	}
	edited := map[string]string{}
	for k, v := range tree {
		edited[k] = v
	}
	edited["a/a.go"] = "package a\n\n// A does nothing.\nfunc A() {}\n"

	full := newHarness(t, edited)
	if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = CheckGoTypes(ctx, full.reg, full.runID, GoTypesOptions{Root: full.root})

	inc := newHarness(t, tree)
	if _, err := Resolve(ctx, inc.reg, inc.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = CheckGoTypes(ctx, inc.reg, inc.runID, GoTypesOptions{Root: inc.root})
	inc.write("a/a.go", edited["a/a.go"])
	changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes,
		IncrementalOptions{Resolve: true, Engine: EngineV2, Root: inc.root})
	if err != nil {
		t.Fatal(err)
	}
	if st.GoTypesFiles != 2 { // a/a.go and its importer b/b.go; never c/c.go
		t.Errorf("type-checked %d files, want 2", st.GoTypesFiles)
	}
	diffEdges(t, "scoped type check", inc.edgeSet(), full.edgeSet())
}
```

Run: `go test ./internal/pipeline/ -run TestGoTypesScopedUnderV2`
Expected: FAIL. `st.GoTypesFiles undefined`.

- [ ] **Step 2: Implementation**

In `incremental.go`:
- Add `GoTypesFiles int` to `IncrementalStats`, with the comment `// Go files the type check read (0 when it did not run)`.
- In the type-check branch (as rewritten by Task 8), under `opts.Engine.V2()`:

```go
					gopts := GoTypesOptions{Root: opts.Root}
					if opts.Engine.V2() {
						scope, err := GoTypesScope(ctx, reg, runID, changedPaths(changes))
						if err != nil {
							return stats, fmt.Errorf("go types scope: %w", err)
						}
						gopts.Files = scope
						stats.GoTypesFiles = len(scope)
					}
					out := CheckGoTypes(ctx, reg, runID, gopts)
					checked = out.Ran && out.Err == nil
```

- Write `changedPaths(changes []FileChange) []string`, which returns the paths whose kind is added, modified or deleted.
- Under v1, set `stats.GoTypesFiles` to the number of Go files `CheckGoTypes` read, if its outcome exposes that (`out.Check` stats). Otherwise leave it 0 under v1 and say so in the field comment.
- Task 8's revert: when the scope does not contain a kept edge's evidence file, that edge was not re-judged. Revert it with `RevertKeptCompilerEdges`, keeping only the ids whose file is in the scope. Filter with one query: `SELECT id FROM edges WHERE id IN (json) AND evidence_file IN (json)`. Put it in a small registry helper `KeptEdgesIn(ctx, runID, ids, paths) ([]int64, error)` next to `RevertKeptCompilerEdges`.

- [ ] **Step 3: Run, vet, commit**

Run: `go test -race ./internal/pipeline/ -run 'GoTypes|Equivalence' -v 2>&1 | grep -E '^(--- FAIL|ok|FAIL)'`
Expected: `ok`, no `--- FAIL`.

```bash
go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/...
git add internal/pipeline/incremental.go internal/pipeline/gotypes_scope_test.go internal/registry/keptedges.go
git commit -m "incremental: under engine v2 the Go type check reads only the changed packages and their importers"
```

---

## Task 19: `graphlume doctor --engine` — run both engines on copies and compare

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `internal/cli/commands.go:947-1040` (`newDoctorCmd`, its flags and the early-return sub-modes `--locks`/`--size`);
>   - `internal/pipeline/incremental.go:110-118` (`Diff`), `:260-300` (`IncrementalOptions`, `Incremental`);
>   - `internal/registry/digest.go:47` (`RegistryDigest`);
>   - `internal/registry/read.go:18` (`CurrentRun`);
>   - `internal/store/sqlite.go:45-70` (`DB`, `Open`).
> - Do not touch: the live index. Every write goes to a temporary copy; the command never opens the index for writing.
> - Depends on: Task 7. Re-run it by hand after each of Tasks 8-18; the output is the per-repository gate from the master plan.
> - Done when: `go test -race ./internal/cli/... ./internal/pipeline/...` passes, including `TestDoctorEngineReportsEqualDigests`.

**Files:**
- Modify: `internal/pipeline/reresolve.go`, `internal/pipeline/incremental.go` (`ReResolvedPaths`)
- Create: `internal/cli/doctor_engine.go`, `internal/cli/doctor_engine_test.go`
- Modify: `internal/cli/commands.go`

- [ ] **Step 1: Record which files a pass re-resolved**

In `reresolve.go`, add `resolved []string` to `reresolvePlan`. In the round loop, after `ids` is final, add `p.resolved = append(p.resolved, byID[id].Path)` for each id. In `incremental.go`, add `ReResolvedPaths []string` to `IncrementalStats` and set it from `plan.resolved`, sorted and de-duplicated.

- [ ] **Step 2: The comparison — failing test**

Create `internal/cli/doctor_engine_test.go`. Build a small committed index with the pipeline harness pattern (`internal/pipeline/incremental_test.go:37-91`); the CLI package cannot use the pipeline's unexported harness, so index through `pipeline.NewRunner` exactly as that helper does. Edit one file on disk, then call:

```go
	rep, err := compareEngines(ctx, dbPath, root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.DigestsEqual {
		t.Errorf("engines disagree: %+v", rep)
	}
	if len(rep.OnlyV2) != 0 {
		t.Errorf("v2 re-resolved files v1 did not: %v", rep.OnlyV2)
	}
	// The live index is untouched.
	if after := fileHash(t, dbPath); after != before {
		t.Error("doctor --engine wrote to the live index")
	}
```

`fileHash` reads the database file's bytes (plus `-wal`, if present) and hashes them. Take `before` after the index is built and the source file is edited, but before `compareEngines`.

Run: `go test ./internal/cli/ -run TestDoctorEngineReportsEqualDigests`
Expected: FAIL. `undefined: compareEngines`.

- [ ] **Step 3: Implementation**

Create `internal/cli/doctor_engine.go`:

```go
package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// engineReport is what doctor --engine found.
type engineReport struct {
	Changed      int      `json:"changed_files"`
	V1, V2       int      `json:"-"`
	OnlyV1       []string `json:"only_v1"`
	OnlyV2       []string `json:"only_v2"`
	DigestV1     string   `json:"digest_v1"`
	DigestV2     string   `json:"digest_v2"`
	DigestsEqual bool     `json:"digests_equal"`
}

// compareEngines copies the index twice, brings each copy up to date with
// one engine, and compares what each re-resolved and the graphs they left.
// The type check and compiler restore are not run (Root ""): they start
// external tools, and both engines would run them identically.
func compareEngines(ctx context.Context, dbPath, root string, cfg config.Config) (engineReport, error) {
	var rep engineReport
	tmp, err := os.MkdirTemp("", "graphlume-engine-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	src, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		return rep, fmt.Errorf("open index: %w", err)
	}
	copies := [2]string{filepath.Join(tmp, "v1.db"), filepath.Join(tmp, "v2.db")}
	for _, c := range copies {
		if _, err := src.ExecContext(ctx, `VACUUM INTO ?`, c); err != nil {
			_ = src.Close()
			return rep, fmt.Errorf("copy index: %w", err)
		}
	}
	_ = src.Close()

	var paths [2][]string
	var digests [2]string
	for i, eng := range []pipeline.Engine{pipeline.EngineV1, pipeline.EngineV2} {
		db, err := store.Open(ctx, store.Options{Path: copies[i]})
		if err != nil {
			return rep, err
		}
		probe := registry.New(db)
		run, err := probe.CurrentRun(ctx)
		if err != nil || run == nil {
			_ = db.Close()
			return rep, fmt.Errorf("no committed run in the index: %v", err)
		}
		reg := registry.New(db, registry.WithProducerVersion(run.ProducerVersion))
		walker, err := fs.NewWalker(root, cfg)
		if err != nil {
			_ = db.Close()
			return rep, err
		}
		changes, err := pipeline.Diff(ctx, reg, run.ID, walker, run.ProducerVersion)
		if err != nil {
			_ = db.Close()
			return rep, err
		}
		st, err := pipeline.Incremental(ctx, reg, run.ID, walker, changes,
			pipeline.IncrementalOptions{Resolve: true, Engine: eng})
		if err != nil {
			_ = db.Close()
			return rep, fmt.Errorf("%s: %w", eng, err)
		}
		rep.Changed = len(changes)
		paths[i] = st.ReResolvedPaths
		if digests[i], err = reg.RegistryDigest(ctx, run.ID); err != nil {
			_ = db.Close()
			return rep, err
		}
		_ = db.Close()
	}
	rep.V1, rep.V2 = len(paths[0]), len(paths[1])
	for _, p := range paths[0] {
		if !slices.Contains(paths[1], p) {
			rep.OnlyV1 = append(rep.OnlyV1, p)
		}
	}
	for _, p := range paths[1] {
		if !slices.Contains(paths[0], p) {
			rep.OnlyV2 = append(rep.OnlyV2, p)
		}
	}
	rep.DigestV1, rep.DigestV2 = digests[0], digests[1]
	rep.DigestsEqual = digests[0] == digests[1]
	return rep, nil
}
```

Check these against the code:
- `store.Open` with a path that exists opens it read-write. `VACUUM INTO` only reads the source, so the source stays unchanged; the test's byte hash proves it. If `store.Open` runs migrations or writes a pragma that touches the file, open the source with the read-only option `store.Options` offers (read `sqlite.go:60-120`). If it has none, use `database/sql` with `file:<path>?mode=ro` through the same driver name `store` registers.
- `Diff` treats a changed `run.ProducerVersion` as "everything changed". Passing the run's own producer version keeps the comparison to the real content changes.
- `RegistryDigest` must not depend on row ids (`digest.go:17-22` says it does not). The two copies give the same ids to different rows, which is exactly what the digest must see through.

In `newDoctorCmd`:
- Add `var engine bool` and the flag `cmd.Flags().BoolVar(&engine, "engine", false, "run the v1 and v2 incremental engines on copies of the index and compare them")`.
- Add an early-return block like `--size`:

```go
			if engine {
				rep, err := compareEngines(cmd.Context(), g.DBPath(), g.Config().RepoRoot, g.Config())
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), rep)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "changed files: %d\nre-resolved: v1 %d, v2 %d\nonly v1: %v\nonly v2: %v\ngraphs equal: %v\n",
					rep.Changed, rep.V1, rep.V2, rep.OnlyV1, rep.OnlyV2, rep.DigestsEqual)
				if !rep.DigestsEqual {
					return fmt.Errorf("the v2 engine left a different graph than v1 (%s vs %s)", rep.DigestV2, rep.DigestV1)
				}
				return nil
			}
```

If `g.Config()` returns a pointer, or has no `RepoRoot` field, use what `refreshIndex` (`internal/cli/index.go:720`) uses for the root and the walker config. Document `--engine` in the command's `Long` text, one paragraph in the style of `--bundle`.

- [ ] **Step 4: Run, vet, commit**

Run: `go test -race ./internal/cli/ -run TestDoctorEngine -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS.

```bash
go vet ./... && go test -race ./internal/cli/... ./internal/pipeline/...
git add internal/pipeline/reresolve.go internal/pipeline/incremental.go internal/cli/doctor_engine.go internal/cli/doctor_engine_test.go internal/cli/commands.go
git commit -m "doctor: --engine brings two copies of the index up to date with each incremental engine and compares the graphs"
```

---

## Task 20: Read-path decision record (measure first)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - W0's baseline output (`graphlume doctor --baseline --json`, or the file W0 names);
>   - `docs/rfc-review/research/invalidation-readpath.md` (read-path items);
>   - `internal/registry/callgraph.go` (`EdgesFrom`, `EdgesInto`).
> - Do not touch: any code.
> - Depends on: **W0** baseline timings on the three corpora W0 names.
> - Done when: `docs/rfc-review/decisions/read-path.md` exists and states BUILD or DO NOT BUILD for Task 21, with the numbers.

**Files:**
- Create: `docs/rfc-review/decisions/read-path.md`

- [ ] **Step 1: Measure.** For each corpus, run W0's baseline twice (one warm-up run, then the measured run) and keep the JSON. From it take, per graph-walk tool (`callers`, `callees`, `impact`, `tests`, `context`):
  - p50 and p99 latency;
  - the share of handler time spent in `EdgesFrom` and `EdgesInto`.

  If W0's output does not split edge reads out, run the handler under `go test -cpuprofile` with W0's replay, and read the share with `go tool pprof -top -focus 'EdgesFrom|EdgesInto'`.

- [ ] **Step 2: Decide.** The rule:
  - **BUILD Task 21** only if some walk tool has p99 > 250 ms on some corpus **and** ≥ 50% of that tool's time is in edge reads;
  - otherwise **DO NOT BUILD**.

  The mmap CSR stays out of scope either way (README §2, solutions.md read-path row).

- [ ] **Step 3: Write the record.** Write `docs/rfc-review/decisions/read-path.md` with these sections:
  - **Question:** does an in-process adjacency cache pay for itself?
  - **Data:** a table per corpus and tool with p50, p99 and edge-read share; the W0 commit and the date;
  - **Rule:** as above;
  - **Decision:** BUILD or DO NOT BUILD;
  - **Revisit when:** a corpus 3× larger, or a new walk tool.

- [ ] **Step 4: Commit**

```bash
git add docs/rfc-review/decisions/read-path.md
git commit -m "docs: decide on the read-path adjacency cache from measured walk-tool latency"
```

---

## Task 21: Lazy adjacency cache (only if Task 20 says BUILD)

> **Agent brief**
> - Model: sonnet
> - Read first:
>   - `docs/rfc-review/decisions/read-path.md` (Task 20; if it says DO NOT BUILD, stop and report);
>   - `internal/registry/callgraph.go` (`EdgesFrom`, `EdgesInto`);
>   - `internal/registry/read.go` (`MutationSeq`).
> - Do not touch: the edge tables or any writer.
> - Depends on: Task 20 = BUILD.
> - Done when: `go test -race ./internal/registry/...` passes, including `TestAdjacencyCacheInvalidatesOnMutation`, and W0's baseline shows the p99 drop that Task 20 predicted.

**Design.** The cache is per process, keyed by `(runID, mutation_seq)`, and holds the adjacency for the nodes actually asked about:
- an LRU of node id → its out- and in-edges, capped at 64 MiB;
- it is never prebuilt;
- every read first compares `MutationSeq` (one indexed probe) and drops the whole cache when it moved. Every write path bumps `mutation_seq` (`replace.go:130`), so a stale answer is impossible.

**Files:**
- Create: `internal/registry/adjacency.go`, `internal/registry/adjacency_test.go`
- Modify: `internal/registry/callgraph.go`

- [ ] **Step 1: Failing test**

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestAdjacencyCacheInvalidatesOnMutation(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	first, err := r.EdgesInto(ctx, runID, ids["Save"])
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("Save has %d callers, want 1", len(first))
	}
	// A write: Save loses its caller.
	edited := []model.Symbol{inplaceSym(-1, model.KindFunction, "Caller", 1, 4, 0)}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "b.go", Language: "go", ContentHash: "b2"}, edited, nil); err != nil {
		t.Fatal(err)
	}
	again, err := r.EdgesInto(ctx, runID, ids["Save"])
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Errorf("cached answer survived a write: %d callers", len(again))
	}
}
```

Check the signature of `EdgesInto` in `callgraph.go` and adapt the call. Then run:
- command: `go test ./internal/registry/ -run TestAdjacencyCache`;
- expected: PASS even before the cache exists (it pins the invalidation contract). Keep it, and add a second test, `TestAdjacencyCacheHits`, that counts SQL reads through a test hook (`adjacencyLoads` counter) and expects 1 load for two identical reads.

- [ ] **Step 2: Implementation**

Create `internal/registry/adjacency.go` with:
- `type adjacency struct { mu sync.Mutex; runID, seq int64; out, in map[int64][]Edge; bytes int; order []int64 }`, where `Edge` is the element type that `EdgesFrom`/`EdgesInto` return. Use the real type name from `callgraph.go`.
- `var adjacencyLoads atomic.Int64`, counted on every miss.
- `func (r *Registry) adjacencyFor(ctx context.Context, runID int64) (*adjacency, error)`: reads `MutationSeq`; on a different `(runID, seq)` it replaces `r.adj` with an empty one. Add `adj *adjacency` and an `adjMu sync.Mutex` to `Registry`.
- In `EdgesFrom` and `EdgesInto`: look up the node; on a miss, run the existing query, store the result, add `len(edges) * 96` bytes, and evict the oldest nodes while over `64 << 20`.

- [ ] **Step 3: Run, measure, commit**

Run: `go test -race ./internal/registry/ -run 'Adjacency|Edges' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: PASS. Then re-run W0's baseline. Put the before and after p99 in the commit body's single line, if they fit; otherwise append them to `read-path.md` and commit that too.

```bash
go vet ./... && go test -race ./internal/registry/...
git add internal/registry/adjacency.go internal/registry/adjacency_test.go internal/registry/callgraph.go
git commit -m "registry: callers and callees are served from a per-process cache that a write invalidates"
```
