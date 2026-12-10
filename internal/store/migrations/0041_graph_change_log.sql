-- 0041_graph_change_log: which files' graph rows each in-place pass over the
-- committed run changed, so an in-memory view of the run (the CSR graph) is
-- patched with those files instead of read again whole (gap PX1).
--
-- A row says: while the run's mutation_seq was `seq`, an edge with an end in
-- `file_id` was written, or a symbol of `file_id` was deleted or
-- moved. A view built at sequence s takes the files of every row with
-- seq >= s, drops its edges with either end in one of them and reads again
-- the edges with either end in one of them now. One end of a changed edge is
-- enough for that, and recording one keeps an edit from naming every file
-- its edges point into. file_id 0 means every file: the view
-- loads the run whole (registry.markPublishedStale writes it when these
-- triggers were set aside during a load). The registry prunes rows a few dozen sequences
-- old when it moves mutation_seq; a view older than what is kept loads whole.
--
-- No foreign key to files: a deleted file's id must stay recorded. Rows go
-- with their run.
CREATE TABLE graph_change_log (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    seq          INTEGER NOT NULL,
    file_id      INTEGER NOT NULL,
    PRIMARY KEY (index_run_id, seq, file_id)
) WITHOUT ROWID;

-- Only the committed run is recorded: a staging run is read whole when it is
-- published. An edge trigger records the source's file as it stands when the
-- row is written, unless the other end's file is already recorded for this
-- sequence (an edit records its own file first, so the edges into it from
-- other files add nothing) or, for a delete, the other end's symbol is gone
-- (its own trigger records its file). A re-pointed edge is treated as the
-- old edge deleted and the new one written. The symbol triggers record a
-- deleted symbol's file and both files of a symbol that moved.
CREATE TRIGGER graph_change_edges_ins AFTER INSERT ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, s.file_id
        FROM index_runs r, symbols s
       WHERE r.id = NEW.index_run_id AND s.id = NEW.src_id
         AND NOT EXISTS (SELECT 1 FROM symbols d JOIN graph_change_log l
                           ON l.index_run_id = r.id AND l.seq = r.mutation_seq AND l.file_id = d.file_id
                          WHERE d.id = NEW.dst_id); END;
CREATE TRIGGER graph_change_edges_del AFTER DELETE ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = OLD.index_run_id AND committed = 1)
BEGIN INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT OLD.index_run_id, r.mutation_seq, s.file_id
        FROM index_runs r, symbols s, symbols d
       WHERE r.id = OLD.index_run_id AND s.id = OLD.src_id AND d.id = OLD.dst_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = r.id AND l.seq = r.mutation_seq AND l.file_id = d.file_id); END;
CREATE TRIGGER graph_change_edges_upd AFTER UPDATE OF src_id, dst_id, kind_id, confidence ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT OLD.index_run_id, r.mutation_seq, s.file_id
        FROM index_runs r, symbols s, symbols d
       WHERE r.id = OLD.index_run_id AND s.id = OLD.src_id AND d.id = OLD.dst_id
         AND NOT EXISTS (SELECT 1 FROM graph_change_log l
                          WHERE l.index_run_id = r.id AND l.seq = r.mutation_seq AND l.file_id = d.file_id);
      INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, s.file_id
        FROM index_runs r, symbols s
       WHERE r.id = NEW.index_run_id AND s.id = NEW.src_id
         AND NOT EXISTS (SELECT 1 FROM symbols d JOIN graph_change_log l
                           ON l.index_run_id = r.id AND l.seq = r.mutation_seq AND l.file_id = d.file_id
                          WHERE d.id = NEW.dst_id); END;
CREATE TRIGGER graph_change_symbols_del AFTER DELETE ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = OLD.index_run_id AND committed = 1)
BEGIN INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT OLD.index_run_id, r.mutation_seq, OLD.file_id
        FROM index_runs r WHERE r.id = OLD.index_run_id; END;
CREATE TRIGGER graph_change_symbols_upd AFTER UPDATE OF file_id ON symbols
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
BEGIN INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
      SELECT NEW.index_run_id, r.mutation_seq, f.id
        FROM index_runs r, (SELECT OLD.file_id AS id UNION SELECT NEW.file_id) f
       WHERE r.id = NEW.index_run_id; END;
