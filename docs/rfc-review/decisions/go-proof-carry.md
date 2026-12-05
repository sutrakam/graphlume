# Decision: a Go package that stops parsing keeps its last good compiler proof

**Status: DECIDED and built (2026-12-04).** Decided by the maintainer; this records the design.

## Question

Found replaying this repository's own history (commit f8d700b, `go-types-syntax-error` in `internal/pipeline/oracle_histories_test.go`): when a package has a syntax error the built-in type check skips it, so a full index and an incremental pass disagreed about the typed tier. Either demote the edges the check can no longer prove, or keep the compiler's last good proof.

## Decision

Keep it. No new flag or configuration key.

- **What is kept.** A compiler edge written by the built-in type check stays, at the tier it had (`exact`, source `compiler`), when the pass could not judge it: the edge is evidenced in a file of a package variant that did not parse, or it points into a package whose own files did not parse. Calls from a clean package into the broken one, calls within it, and calls from its test files are the three shapes.
- **How it is marked.** The edge's detail, which answers print as the reason, becomes `go/types (built in); compiler proof carried from the last build that could parse package <dir>` (`registry.CarriedDetail`). Tier and source are not touched. Every query that counts or retracts go/types edges accepts the note (`detailIs`).
- **When it is dropped.** The package or file is deleted; the symbol it points at is removed or renamed (the stable key no longer matches); the line of the call was rewritten while the package was broken; the package parses again and the real check does not prove the edge (ordinary retraction, which matches the noted detail too). When the check proves it again the note is taken off.
- **What does not carry.** A fresh index of a broken tree has no previous run. Files the check never reads (build constraints for other platforms, `vendor`, `testdata`, `_`/`.` directories) are not "unparseable" because the check does not read them.

## Design

The unit of "could not judge" is the type check's own loader, so it cannot disagree with the check:

- `gotypes.Result.Unjudged` lists the files of every variant (package, in-package tests, external tests) that failed to parse, and the non-test files of packages whose own variant failed. `gotypes.Unparsed` returns the same two lists without type-checking, using the same discovery, build constraints and parse.
- **Incremental / `resolve`.** `scipimport.Importer.Protect` makes the retraction of stale edges (`registry.RetractStaleProtected`) leave a protected edge standing with the note, and clear the note on an edge the pass proved again. `pipeline.CheckGoTypes` supplies the protector from `Result.Unjudged`.
- **Full index over an existing index.** `index --full` builds the new run while the previous one is current. Between binding and publishing it calls `pipeline.CarryGoProof(prev, new)`: ask `gotypes.Unparsed` of the new tree, read the previous run's go/types edges that are evidenced in or point into those files, find both endpoints again by stable symbol key and signature, require the evidence line to survive (`registry.LineMap`, as the in-place file replacement does), and write them as exact edges with the note (`UpgradeEdges`, which records the resolver's claim as the prior). References are then marked as the compiler resolved them. Best effort: a failure is logged and never stops the publish. The next `resolve` judges those edges with the same protector, so a package that parses is judged normally.
- **Oracle.** `replayWith(..., over=true)` makes the typed full index a rebuild over the previous full index (`fullOver` in `oracle_carry_test.go`), which is what `index --full` is; `TestOracleCarriedProof` replays the histories under it and asserts the carried and cleared notes explicitly. The `go-types-syntax-error` entry is out of `knownGaps`.

## Limit

Engine v1 (still the default) replaces a changed file's symbols, which deletes the edges that file evidences or is the target of; nothing re-proves them while the package is broken. So under v1 the proof is kept for every edge whose evidence and target files are not edited in that pass, and lost for those that are. Engine v2 keeps both (`WithKeptGoCompilerEdges` and stable symbol ids). A full index over the resulting index then carries what v1 kept. The oracle runs the edit-in-evidence-file histories under v2 only and says so.

## Cost

`index --full` over an existing index that holds go/types edges runs `gotypes.Unparsed` once: discovery and a `go/parser` parse of every Go file the index holds, no type check. Nothing is run when the previous run has no go/types edges.
