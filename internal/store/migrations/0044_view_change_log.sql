-- 0044_view_change_log: the change log of 0041 also names the files of the
-- writes the other in-memory views of the committed run are built from (gap
-- PX1): the symbol index and the context catalogue read symbols and files
-- rows. A view patched from the log re-reads those files; one whose changes
-- the log cannot name (file 0, records pruned) loads whole, as the CSR does.
--
-- The semantic matrix also reads symbol_embeddings, which the background
-- embedder writes in steps of thousands of rows without moving mutation_seq.
-- Those writes are kept apart so the views that never read vectors (the CSR,
-- the catalogue, the symbol index) do no work for them: vector_writes counts
-- them, and graph_vector_change holds, per file, the vector count after the
-- last vector write in it (registry.ChangedVectorFilesSince names the files
-- written after a count). One row a file, so it needs no pruning; a deleted
-- file's row goes with it (the graph log records the delete).
--
-- graph_change_count.writes counts every symbols and files write these
-- triggers see, one per row, and is part of the run's fingerprint
-- (registry.CatalogueFingerprint), as is vector_writes. The log
-- records a file once per sequence, so a writer that edits the same file
-- twice without moving mutation_seq (a forgotten MarkMutated) adds nothing to
-- it the second time; the count still moves, and a view keyed on the
-- fingerprint rebuilds rather than answer from what the run held before.
--
-- Only the columns a view reads are watched: a rollup digest, a stable key
-- or a folded name rewritten across the run changes no answer and would
-- otherwise name every file. As in 0041, only the committed run is recorded,
-- and the triggers are named graph_change_ so a bulk load sets them aside
-- with the others (registry.deferrableTriggerPrefixes). The inserts test for
-- the row instead of using OR IGNORE or an upsert: the conflict policy of the
-- statement that fired a trigger (a vector written with an upsert) overrides
-- the one written in the trigger.
CREATE TABLE graph_change_count (
    index_run_id  INTEGER PRIMARY KEY REFERENCES index_runs(id) ON DELETE CASCADE,
    writes        INTEGER NOT NULL,
    vector_writes INTEGER NOT NULL DEFAULT 0
);

-- No foreign key to files, as in graph_change_log: the files delete trigger
-- removes a file's row.
CREATE TABLE graph_vector_change (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    file_id      INTEGER NOT NULL,
    writes       INTEGER NOT NULL,
    PRIMARY KEY (index_run_id, file_id)
) WITHOUT ROWID;

CREATE TRIGGER graph_change_view_symbols_ins AFTER INSERT ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, NEW.file_id
        FROM index_runs r WHERE r.id = NEW.index_run_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = NEW.index_run_id AND l.seq = r.mutation_seq AND l.file_id = NEW.file_id);
      UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = NEW.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT NEW.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = NEW.index_run_id); END;
CREATE TRIGGER graph_change_view_symbols_upd AFTER UPDATE OF
    kind, name, fqn, start_line, start_col, end_line, end_col, signature, doc,
    exported, confidence, source, param_count, return_type, flags ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, NEW.file_id
        FROM index_runs r WHERE r.id = NEW.index_run_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = NEW.index_run_id AND l.seq = r.mutation_seq AND l.file_id = NEW.file_id);
      UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = NEW.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT NEW.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = NEW.index_run_id); END;
-- 0041 records a deleted or moved symbol's files; these count those writes.
CREATE TRIGGER graph_change_view_symbols_del AFTER DELETE ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = OLD.index_run_id AND committed = 1)
BEGIN UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = OLD.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT OLD.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = OLD.index_run_id); END;
CREATE TRIGGER graph_change_view_symbols_mv AFTER UPDATE OF file_id ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = NEW.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT NEW.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = NEW.index_run_id); END;

CREATE TRIGGER graph_change_view_files_ins AFTER INSERT ON files
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, NEW.id
        FROM index_runs r WHERE r.id = NEW.index_run_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = NEW.index_run_id AND l.seq = r.mutation_seq AND l.file_id = NEW.id);
      UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = NEW.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT NEW.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = NEW.index_run_id); END;
CREATE TRIGGER graph_change_view_files_upd AFTER UPDATE OF
    path, language, content_hash, size_bytes, mod_time_unix, parse_status, parse_error,
    detected_by, extractor_version ON files
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, NEW.id
        FROM index_runs r WHERE r.id = NEW.index_run_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = NEW.index_run_id AND l.seq = r.mutation_seq AND l.file_id = NEW.id);
      UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = NEW.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT NEW.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = NEW.index_run_id); END;
CREATE TRIGGER graph_change_view_files_del AFTER DELETE ON files
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = OLD.index_run_id AND committed = 1)
BEGIN INSERT INTO graph_change_log (index_run_id, seq, file_id)
      SELECT OLD.index_run_id, r.mutation_seq, OLD.id
        FROM index_runs r WHERE r.id = OLD.index_run_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = OLD.index_run_id AND l.seq = r.mutation_seq AND l.file_id = OLD.id);
      DELETE FROM graph_vector_change WHERE index_run_id = OLD.index_run_id AND file_id = OLD.id;
      UPDATE graph_change_count SET writes = writes + 1 WHERE index_run_id = OLD.index_run_id;
      INSERT INTO graph_change_count (index_run_id, writes) SELECT OLD.index_run_id, 1
       WHERE NOT EXISTS (SELECT 1 FROM graph_change_count WHERE index_run_id = OLD.index_run_id); END;

-- A vector is recorded under its symbol's file, in graph_vector_change and
-- not in graph_change_log. A vector deleted with its symbol finds no symbol
-- here; the symbol's own delete trigger records it in the graph log.
CREATE TRIGGER graph_change_view_vectors_ins AFTER INSERT ON symbol_embeddings
WHEN EXISTS (SELECT 1 FROM symbols s JOIN index_runs r ON r.id = s.index_run_id
              WHERE s.id = NEW.symbol_id AND r.committed = 1)
BEGIN UPDATE graph_change_count SET vector_writes = vector_writes + 1
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = NEW.symbol_id);
      INSERT INTO graph_change_count (index_run_id, writes, vector_writes)
      SELECT s.index_run_id, 0, 1 FROM symbols s WHERE s.id = NEW.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_count c WHERE c.index_run_id = s.index_run_id);
      UPDATE graph_vector_change
         SET writes = (SELECT c.vector_writes FROM graph_change_count c JOIN symbols s ON s.index_run_id = c.index_run_id
                        WHERE s.id = NEW.symbol_id)
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = NEW.symbol_id)
         AND file_id = (SELECT file_id FROM symbols WHERE id = NEW.symbol_id);
      INSERT INTO graph_vector_change (index_run_id, file_id, writes)
      SELECT s.index_run_id, s.file_id, c.vector_writes
        FROM symbols s JOIN graph_change_count c ON c.index_run_id = s.index_run_id
       WHERE s.id = NEW.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_vector_change v
                          WHERE v.index_run_id = s.index_run_id AND v.file_id = s.file_id); END;
CREATE TRIGGER graph_change_view_vectors_upd AFTER UPDATE ON symbol_embeddings
WHEN EXISTS (SELECT 1 FROM symbols s JOIN index_runs r ON r.id = s.index_run_id
              WHERE s.id = NEW.symbol_id AND r.committed = 1)
BEGIN UPDATE graph_change_count SET vector_writes = vector_writes + 1
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = NEW.symbol_id);
      INSERT INTO graph_change_count (index_run_id, writes, vector_writes)
      SELECT s.index_run_id, 0, 1 FROM symbols s WHERE s.id = NEW.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_count c WHERE c.index_run_id = s.index_run_id);
      UPDATE graph_vector_change
         SET writes = (SELECT c.vector_writes FROM graph_change_count c JOIN symbols s ON s.index_run_id = c.index_run_id
                        WHERE s.id = NEW.symbol_id)
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = NEW.symbol_id)
         AND file_id = (SELECT file_id FROM symbols WHERE id = NEW.symbol_id);
      INSERT INTO graph_vector_change (index_run_id, file_id, writes)
      SELECT s.index_run_id, s.file_id, c.vector_writes
        FROM symbols s JOIN graph_change_count c ON c.index_run_id = s.index_run_id
       WHERE s.id = NEW.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_vector_change v
                          WHERE v.index_run_id = s.index_run_id AND v.file_id = s.file_id); END;
CREATE TRIGGER graph_change_view_vectors_del AFTER DELETE ON symbol_embeddings
WHEN EXISTS (SELECT 1 FROM symbols s JOIN index_runs r ON r.id = s.index_run_id
              WHERE s.id = OLD.symbol_id AND r.committed = 1)
BEGIN UPDATE graph_change_count SET vector_writes = vector_writes + 1
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = OLD.symbol_id);
      INSERT INTO graph_change_count (index_run_id, writes, vector_writes)
      SELECT s.index_run_id, 0, 1 FROM symbols s WHERE s.id = OLD.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_count c WHERE c.index_run_id = s.index_run_id);
      UPDATE graph_vector_change
         SET writes = (SELECT c.vector_writes FROM graph_change_count c JOIN symbols s ON s.index_run_id = c.index_run_id
                        WHERE s.id = OLD.symbol_id)
       WHERE index_run_id = (SELECT index_run_id FROM symbols WHERE id = OLD.symbol_id)
         AND file_id = (SELECT file_id FROM symbols WHERE id = OLD.symbol_id);
      INSERT INTO graph_vector_change (index_run_id, file_id, writes)
      SELECT s.index_run_id, s.file_id, c.vector_writes
        FROM symbols s JOIN graph_change_count c ON c.index_run_id = s.index_run_id
       WHERE s.id = OLD.symbol_id
         AND NOT EXISTS (SELECT 1 FROM graph_vector_change v
                          WHERE v.index_run_id = s.index_run_id AND v.file_id = s.file_id); END;
