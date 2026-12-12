-- 0029_run_file_stats: the run's binding figures, kept per file.
--
-- run_language_stats (0001) is the run summed by language, and one write to any
-- file used to clear it, so the next answer paid a scan of every reference in
-- the run to rebuild it. run_file_stats holds each file's share of those
-- figures, so an edit changes the shares of the files it touched and nothing
-- else: the language rows are a sum over a table of files, not over references.
--
-- run_stats_dirty names the files whose share a write made stale. A reader that
-- finds the run's figures invalid reads the clean files' shares as stored and
-- counts the dirty files' rows live, which is exact and costs the edit, not the
-- run (registry/runstats.go). run_stats.per_file says the shares cover every
-- file of the run; a run without them (an index written before this version)
-- is summed whole once and has them from then on.
ALTER TABLE run_stats ADD COLUMN per_file INTEGER NOT NULL DEFAULT 0 CHECK (per_file IN (0,1));

CREATE TABLE run_file_stats (
    index_run_id  INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    file_id       INTEGER NOT NULL,
    language      TEXT    NOT NULL,
    definitions   INTEGER NOT NULL DEFAULT 0,
    relationships INTEGER NOT NULL DEFAULT 0,
    hierarchy     INTEGER NOT NULL DEFAULT 0,
    total         INTEGER NOT NULL DEFAULT 0,
    resolved      INTEGER NOT NULL DEFAULT 0,
    ambiguous     INTEGER NOT NULL DEFAULT 0,
    unresolved    INTEGER NOT NULL DEFAULT 0,
    ignored       INTEGER NOT NULL DEFAULT 0,
    pending       INTEGER NOT NULL DEFAULT 0,
    by_compiler   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (index_run_id, file_id)
) WITHOUT ROWID;

CREATE TABLE run_stats_dirty (
    index_run_id INTEGER NOT NULL,
    file_id      INTEGER NOT NULL,
    PRIMARY KEY (index_run_id, file_id)
) WITHOUT ROWID;

-- Same prefix as the invalidating triggers (0001, 0014), so a first index sets
-- them aside with the others (registry/bulkload.go). A run with no per-file
-- shares needs no dirty list (it is summed whole), so the triggers record
-- nothing for it, which also keeps a deleted run from leaving rows behind.
CREATE TRIGGER run_stats_dirty_files_ins AFTER INSERT ON files
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.id); END;
CREATE TRIGGER run_stats_dirty_files_del AFTER DELETE ON files
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = OLD.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (OLD.index_run_id, OLD.id); END;
CREATE TRIGGER run_stats_dirty_files_upd AFTER UPDATE OF language ON files
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.id); END;

CREATE TRIGGER run_stats_dirty_symbols_ins AFTER INSERT ON symbols
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.file_id); END;
CREATE TRIGGER run_stats_dirty_symbols_del AFTER DELETE ON symbols
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = OLD.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (OLD.index_run_id, OLD.file_id); END;
CREATE TRIGGER run_stats_dirty_symbols_upd AFTER UPDATE OF kind, file_id ON symbols
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (OLD.index_run_id, OLD.file_id), (NEW.index_run_id, NEW.file_id); END;

CREATE TRIGGER run_stats_dirty_refs_ins AFTER INSERT ON symbol_references
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.file_id); END;
CREATE TRIGGER run_stats_dirty_refs_del AFTER DELETE ON symbol_references
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = OLD.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (OLD.index_run_id, OLD.file_id); END;
CREATE TRIGGER run_stats_dirty_refs_upd AFTER UPDATE OF resolution, resolution_source ON symbol_references
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id) VALUES (NEW.index_run_id, NEW.file_id); END;

-- An edge counts for the file of its source symbol. A symbol deleted by a
-- cascade is already gone when its edges' triggers run; its own delete trigger
-- has marked its file.
CREATE TRIGGER run_stats_dirty_edges_ins AFTER INSERT ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id = NEW.src_id; END;
CREATE TRIGGER run_stats_dirty_edges_del AFTER DELETE ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = OLD.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT OLD.index_run_id, file_id FROM symbols WHERE id = OLD.src_id; END;
CREATE TRIGGER run_stats_dirty_edges_upd AFTER UPDATE OF src_id, kind ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id IN (OLD.src_id, NEW.src_id); END;
