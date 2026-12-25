-- 0055_prefix_indexes: three indexes another index already serves, and one
-- that held a row for every reference bound to nothing.
--
-- idx_symbols_fqn (index_run_id, fqn) is the start of the UNIQUE index on
-- (index_run_id, fqn, file_id, start_line), idx_symbols_file (file_id) of
-- idx_symbols_file_name (file_id, name), and idx_imports_run (index_run_id) of
-- idx_imports_path (index_run_id, path). A read by the shorter key uses the
-- longer index the same way.
--
-- idx_refs_resolved_fk finds the references bound to a symbol, for a delete
-- of the symbol among others. Most references are bound to none (a call into a
-- library, a local name), and nothing looks those up by it: the index is now
-- partial. A comparison with a symbol id implies the condition, so statements
-- need not state it.
DELETE FROM deferred_schema WHERE name IN (
    'idx_symbols_fqn', 'idx_symbols_file', 'idx_imports_run', 'idx_refs_resolved_fk');
DROP INDEX IF EXISTS idx_symbols_fqn;
DROP INDEX IF EXISTS idx_symbols_file;
DROP INDEX IF EXISTS idx_imports_run;
DROP INDEX IF EXISTS idx_refs_resolved_fk;
CREATE INDEX idx_refs_resolved_fk ON symbol_references (resolved_symbol_id)
    WHERE resolved_symbol_id IS NOT NULL;
