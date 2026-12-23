-- 0012_storage_indexes: fewer indexes on the two largest tables, and an
-- edge must say where it came from.
--
-- symbol_references. idx_refs_run_name (index_run_id, name) is a prefix of
-- idx_refs_name_binding, which every name lookup now names. idx_refs_file
-- (file_id) is a prefix of idx_refs_file_line, which also serves the
-- cascade from files. idx_refs_status served one question, which references
-- are still pending; a partial index holds only those rows and is empty once
-- a run is resolved.
DELETE FROM deferred_schema WHERE name IN ('idx_refs_run_name', 'idx_refs_status', 'idx_refs_file');
DROP INDEX IF EXISTS idx_refs_run_name;
DROP INDEX IF EXISTS idx_refs_file;
DROP INDEX IF EXISTS idx_refs_status;
CREATE INDEX IF NOT EXISTS idx_refs_pending
    ON symbol_references (index_run_id) WHERE resolution = 'pending';

-- edges. The run-first src/dst indexes could not serve a foreign-key
-- cascade, which knows only a symbol id, so each had a twin (src_fk,
-- dst_fk). Symbol-first, the same two serve both: a symbol's rowid belongs
-- to one run, so index_run_id after it costs nothing. idx_edges_conf served
-- only the file-link fold, which reads every edge of a run anyway.
DROP INDEX IF EXISTS idx_edges_src;
DROP INDEX IF EXISTS idx_edges_dst;
DROP INDEX IF EXISTS idx_edges_conf;
DROP INDEX IF EXISTS idx_edges_src_fk;
DROP INDEX IF EXISTS idx_edges_dst_fk;
CREATE INDEX idx_edges_src ON edges (src_id, kind, index_run_id);
CREATE INDEX idx_edges_dst ON edges (dst_id, kind, index_run_id);

-- edges.source is NOT NULL, but an empty string passed it, and an edge that
-- cannot say whether a compiler or a heuristic made it cannot be trusted or
-- withdrawn by either.
CREATE TRIGGER edges_source_nonempty_ins BEFORE INSERT ON edges
WHEN NEW.source = ''
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty');
END;
CREATE TRIGGER edges_source_nonempty_upd BEFORE UPDATE OF source ON edges
WHEN NEW.source = ''
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty');
END;

-- proof_staging holds a compiler import's verdicts while they are computed,
-- so they can be applied to the index in one short transaction
-- (registry.ApplyStagedProof). kind says what to do with row_id: mark a
-- reference ruled out, mark it seen against an installed copy, or withdraw
-- a heuristic edge.
CREATE TABLE proof_staging (
    batch_id INTEGER NOT NULL,
    kind     TEXT    NOT NULL CHECK (kind IN ('ruled_out', 'installed', 'withdraw_edge')),
    row_id   INTEGER NOT NULL,
    PRIMARY KEY (batch_id, kind, row_id)
) WITHOUT ROWID;
