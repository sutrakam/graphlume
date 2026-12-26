-- Undo 0055: the four indexes are as 0001 made them. An index holds no data,
-- so nothing is lost.
DELETE FROM deferred_schema WHERE name = 'idx_refs_resolved_fk';
DROP INDEX IF EXISTS idx_refs_resolved_fk;
CREATE INDEX idx_refs_resolved_fk ON symbol_references (resolved_symbol_id);
CREATE INDEX IF NOT EXISTS idx_imports_run ON file_imports (index_run_id);
CREATE INDEX IF NOT EXISTS idx_symbols_file ON symbols (file_id);
CREATE INDEX IF NOT EXISTS idx_symbols_fqn ON symbols (index_run_id, fqn);
