# Stable symbol ids across an incremental update

Status: design note for gap card 3.1 (K1). Not exported.

## Problem

A one-file update used to delete the file's `symbols` rows and insert new
ones. Every edge into those symbols from files that did not change went with
the rows (ON DELETE CASCADE), so those files had to be resolved again, and a
compiler-proven edge came back as a heuristic one until
`RestoreCompilerProof` re-read the cached SCIP index (about a second per
project, on every edit).

## Identity

A symbol's identity is its `stable_key` (registry/stablekey.go): the file
path, the chain of owning definitions, kind and name, and an ordinal among
definitions sharing all four. The signature orders a group and is never part
of the key. Rows a resolver pass derives (file callers, mounted routes) have
no identity and keep `stable_key` NULL: they are rebuilt by the pass that
follows, as before.

Schema (migration 0024): one partial unique index on
`(index_run_id, stable_key) WHERE stable_key IS NOT NULL`, which replaces the
per-file one from 0014 (the key starts with the path, so per-run uniqueness
is the same set of keys, and lookups by key no longer need the file id). The
column stays nullable because derived rows have no key; making it NOT NULL
would mean rebuilding `symbols` and inventing keys for rows that have none.
Rows written before keys existed are filled by
`registry.BackfillStableKeys` before the first in-place write of a pass.

## Write: upsert by identity

`ReplaceFile(..., WithStableIdentity())` (registry/replace_inplace.go):

1. Pair stored and new definitions per identity group: equal signatures
   first; then a single leftover on each side (a changed signature keeps its
   id). A pure key-equality upsert is not used on purpose: adding an overload
   that sorts first shifts the ordinals, so the new overload would take the
   old one's key and row. Pairing by group and signature keeps every existing
   overload on its own row.
2. Paired rows are updated in place (parked past the unique indexes first,
   then written), so `id` is kept.
3. Unpaired stored rows are deleted; the cascade removes only their edges.
   Unpaired new definitions are inserted.
4. Outgoing edges (evidenced by the changed file) are deleted and re-resolved.
   Incoming edges from unchanged files stay, unless their endpoint was deleted
   or its signature changed; those files are reported in
   `ReplaceReport.Touching` and resolved again.
5. The whole replacement runs in the file's single write transaction; a crash
   before commit leaves the previous rows, ids and edges.

A UNIQUE failure (two definitions that collapse onto one row) falls back to
delete-and-insert for that file and is counted (`IdentityFallbacks`).

## Compiler proof

With ids kept, an exact edge from an unchanged file into a kept symbol is never
deleted, so there is nothing to restore. `RestoreCompilerProof` is still
called, but only with the files whose replacement deleted, inserted, or
re-signed a definition, or fell back; a body-only edit passes none and the
restore reads no index (`IncrementalStats.CompilerProofProjects` is 0).

## Scope

The in-place write is the `index.incremental_engine: v2` path. The default
engine stays v1 for this release, as the CHANGELOG promises; v1 still deletes
and re-inserts and still restores for every modified file.

## Tests

`TestEditKeepsSymbolIDs`, `TestEditKeepsIncomingExactEdges`,
`TestRenameRebindsCallers`, `TestOverloadAddedKeepsOtherOverloadsEdges`,
`TestOldIndexStillAnswers`, `TestCrashDuringInPlaceUpdateLeavesOldState`,
and `TestStableKeyIsUniquePerRun` for the index.
