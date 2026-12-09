-- 0026_symbols_run_stable_key: a stable key names one symbol in a run.
--
-- An incremental update keeps a changed file's symbols on their rows, ids
-- included, and finds each by its key (registry/replace_inplace.go), so edges
-- from files that did not change survive the update. The key starts with the
-- file's path, so the per-file index 0014 created held the same set of keys;
-- this one is keyed the way the update looks a row up.
--
-- Still partial: rows a resolver pass derives (file callers, mounted routes)
-- have no identity and keep a NULL key. Rows written before keys existed are
-- given theirs by registry.BackfillStableKeys before the first in-place write.
DROP INDEX IF EXISTS idx_symbols_stable_key;

CREATE UNIQUE INDEX idx_symbols_run_stable_key
    ON symbols (index_run_id, stable_key) WHERE stable_key IS NOT NULL;
