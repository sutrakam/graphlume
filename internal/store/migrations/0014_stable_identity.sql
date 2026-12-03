-- 0014_stable_identity: a symbol's identity that survives an edit.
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
