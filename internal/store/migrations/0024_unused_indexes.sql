-- 0024_unused_indexes: drop the secondary indexes no statement GraphLume runs
-- plans through (TestEveryIndexIsUsed, testdata/queryplans.txt). Each one cost
-- pages and a write per row and answered nothing.
--
-- idx_files_hash (content_hash): no reader looks a file up by its hash; the
--   one statement naming content_hash in a WHERE-free position writes it.
-- idx_calls_run_path (client_calls index_run_id, path): call paths are read
--   per run or per file and matched in Go, never looked up by path.
-- idx_access_binding (table_accesses index_run_id, binding): binding is
--   written by id and read with the rest of a run's accesses.
-- idx_infra_units_context (infra_units index_run_id, build_context, partial):
--   no statement filters or joins on build_context; units are read per run.
-- idx_invariants_ast_hash (invariants target_key, anchored_ast_hash, partial):
--   the staleness sweep reads every approved symbol invariant, which
--   idx_invariants_lookup serves.
DELETE FROM deferred_schema WHERE name IN ('idx_files_hash', 'idx_calls_run_path',
    'idx_access_binding', 'idx_infra_units_context', 'idx_invariants_ast_hash');
DROP INDEX IF EXISTS idx_files_hash;
DROP INDEX IF EXISTS idx_calls_run_path;
DROP INDEX IF EXISTS idx_access_binding;
DROP INDEX IF EXISTS idx_infra_units_context;
DROP INDEX IF EXISTS idx_invariants_ast_hash;
