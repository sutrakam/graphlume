-- 0031_edge_ids: edges store small integers where they repeated text (gap K5).
--
-- Every edge row carried its kind ('CALLS'), its source ('source_code') and
-- the path of the file it was seen in, and the UNIQUE key and both src/dst
-- indexes carried the kind and the path again. They are now:
--
--   kind_id           -> edge_kinds(id)
--   source_id         -> edge_sources(id)
--   evidence_file_id  -> files(id); NULL when the edge names no file
--   evidence_path     the path, when the run held no file of that path as
--                     the edge was written (evidence in a file the index
--                     does not cover, or not yet); NULL otherwise. A file
--                     added later does not move it: re-indexing that file
--                     deletes its edges by id or by this path
--
-- confidence stays TEXT. Four values, one or two bytes apart from an integer,
-- and the confidence promise below stays readable as the words it promises.
--
-- edges_v keeps the old shape, column for column (SELECT * included), for the
-- graph tool's SQL, the docs and code that reads by name. It also accepts
-- INSERT, UPDATE and DELETE in the old shape; the writer's own paths write
-- `edges` directly.
--
-- The compiler is source 1, fixed, so the confidence promise can be a CHECK:
-- an 'exact' edge must come from a compiler.

CREATE TABLE edge_kinds (
    id    INTEGER PRIMARY KEY,
    name  TEXT NOT NULL UNIQUE CHECK (name <> '')
);

CREATE TABLE edge_sources (
    id    INTEGER PRIMARY KEY,
    name  TEXT NOT NULL UNIQUE CHECK (name <> ''),
    CHECK ((id = 1) = (name = 'compiler'))
);

INSERT INTO edge_sources (id, name) VALUES (1, 'compiler');
INSERT INTO edge_sources (name) VALUES
    ('source_code'), ('git'), ('config'), ('runtime'), ('external'), ('inferred');
INSERT INTO edge_kinds (name) VALUES
    ('CALLS'), ('REFERENCES'), ('IMPORTS'), ('CONTAINS'), ('INSTANTIATES'),
    ('EXTENDS'), ('IMPLEMENTS'), ('DEPENDS_ON'), ('EXPOSES'), ('READS'),
    ('WRITES'), ('PUBLISHES'), ('CONSUMES'), ('TESTED_BY'), ('CONFIGURED_BY'),
    ('TRACES_TO'), ('VIOLATES'), ('OWNED_BY'), ('CHANGED_BY'), ('DOCUMENTS');
INSERT OR IGNORE INTO edge_kinds (name) SELECT DISTINCT kind FROM edges WHERE kind <> '';
INSERT OR IGNORE INTO edge_sources (name) SELECT DISTINCT source FROM edges WHERE source <> '';

CREATE TABLE edges_new (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    index_run_id      INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    src_id            INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    dst_id            INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    kind_id           INTEGER NOT NULL REFERENCES edge_kinds(id),
    confidence        TEXT    NOT NULL CHECK (confidence IN ('exact','high','medium','low')),
    -- The file the edge was seen in. Deleting the file deletes the edge, as
    -- re-indexing a file deleted the edges evidenced in it by path before.
    evidence_file_id  INTEGER REFERENCES files(id) ON DELETE CASCADE,
    evidence_path     TEXT,
    evidence_line     INTEGER NOT NULL DEFAULT 0,
    evidence_col      INTEGER NOT NULL DEFAULT 0,
    source_id         INTEGER NOT NULL REFERENCES edge_sources(id),
    detail            TEXT,
    -- See 0001: the claim the row carried before its first upgrade.
    prior_confidence  TEXT NOT NULL DEFAULT '',
    prior_source      TEXT NOT NULL DEFAULT '',
    prior_detail      TEXT NOT NULL DEFAULT '',

    CHECK (confidence <> 'exact' OR source_id = 1),
    CHECK (evidence_file_id IS NULL OR evidence_path IS NULL)
);

INSERT INTO edges_new
       (id, index_run_id, src_id, dst_id, kind_id, confidence, evidence_file_id, evidence_path,
        evidence_line, evidence_col, source_id, detail, prior_confidence, prior_source, prior_detail)
SELECT e.id, e.index_run_id, e.src_id, e.dst_id,
       (SELECT id FROM edge_kinds WHERE name = e.kind),
       e.confidence, f.id,
       CASE WHEN f.id IS NULL AND e.evidence_file <> '' THEN e.evidence_file END,
       e.evidence_line, e.evidence_col,
       (SELECT id FROM edge_sources WHERE name = e.source),
       e.detail, e.prior_confidence, e.prior_source, e.prior_detail
  FROM edges e
  LEFT JOIN files f ON f.index_run_id = e.index_run_id AND f.path = e.evidence_file AND e.evidence_file <> '';

-- AUTOINCREMENT continues past every id the old table handed out.
INSERT INTO sqlite_sequence (name, seq)
SELECT 'edges_new', 0 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'edges_new');
UPDATE sqlite_sequence
   SET seq = max(seq, ifnull((SELECT max(seq) FROM sqlite_sequence WHERE name = 'edges'), 0))
 WHERE name = 'edges_new';

DROP TABLE edges;
ALTER TABLE edges_new RENAME TO edges;

-- The old UNIQUE key: one relationship at one place is one row.
CREATE UNIQUE INDEX edges_identity ON edges
    (index_run_id, src_id, dst_id, kind_id, ifnull(evidence_file_id, 0), ifnull(evidence_path, ''), evidence_line);
CREATE INDEX idx_edges_src ON edges (src_id, kind_id, index_run_id);
CREATE INDEX idx_edges_dst ON edges (dst_id, kind_id, index_run_id);
-- Edge by location (`graphlume accuracy`), and the foreign-key index the
-- cascade from files looks rows up through.
CREATE INDEX idx_edges_evidence ON edges (evidence_file_id, evidence_line);
-- Edges stored by path: re-indexing a file the run gained after them deletes
-- them by that path (store.EdgeAtFile). Partial, so it holds only those rows.
CREATE INDEX idx_edges_evidence_path ON edges (evidence_path, index_run_id)
    WHERE evidence_path IS NOT NULL;

-- The triggers of 0001 and 0029, on the new columns. A bulk load may have
-- set some aside; they are created here, so their deferred rows go.
DELETE FROM deferred_schema WHERE name IN (
    'run_stats_edges_ins', 'run_stats_edges_del',
    'file_rollup_edges_ins', 'file_rollup_edges_del', 'file_rollup_edges_upd',
    'run_stats_dirty_edges_ins', 'run_stats_dirty_edges_del', 'run_stats_dirty_edges_upd');

CREATE TRIGGER run_stats_edges_ins AFTER INSERT ON edges
BEGIN UPDATE run_stats SET valid = 0 WHERE index_run_id = NEW.index_run_id AND valid = 1; END;
CREATE TRIGGER run_stats_edges_del AFTER DELETE ON edges
BEGIN UPDATE run_stats SET valid = 0 WHERE index_run_id = OLD.index_run_id AND valid = 1; END;

CREATE TRIGGER file_rollup_edges_ins AFTER INSERT ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
 AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = NEW.index_run_id AND file_id = 0)
BEGIN INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id IN (NEW.src_id, NEW.dst_id); END;
CREATE TRIGGER file_rollup_edges_del AFTER DELETE ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = OLD.index_run_id AND committed = 1)
 AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = OLD.index_run_id AND file_id = 0)
BEGIN INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
      SELECT OLD.index_run_id, file_id FROM symbols WHERE id IN (OLD.src_id, OLD.dst_id); END;
CREATE TRIGGER file_rollup_edges_upd AFTER UPDATE OF src_id, dst_id, kind_id, confidence ON edges
WHEN EXISTS (SELECT 1 FROM index_runs WHERE id = NEW.index_run_id AND committed = 1)
 AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = NEW.index_run_id AND file_id = 0)
BEGIN INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id IN (OLD.src_id, OLD.dst_id, NEW.src_id, NEW.dst_id); END;

CREATE TRIGGER run_stats_dirty_edges_ins AFTER INSERT ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id = NEW.src_id; END;
CREATE TRIGGER run_stats_dirty_edges_del AFTER DELETE ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = OLD.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT OLD.index_run_id, file_id FROM symbols WHERE id = OLD.src_id; END;
CREATE TRIGGER run_stats_dirty_edges_upd AFTER UPDATE OF src_id, kind_id ON edges
WHEN EXISTS (SELECT 1 FROM run_stats WHERE index_run_id = NEW.index_run_id AND per_file = 1)
BEGIN INSERT OR IGNORE INTO run_stats_dirty (index_run_id, file_id)
      SELECT NEW.index_run_id, file_id FROM symbols WHERE id IN (OLD.src_id, NEW.src_id); END;

-- The old shape. Each name is one primary-key probe, made only when a query
-- reads the column.
CREATE VIEW edges_v AS
SELECT e.id,
       e.index_run_id,
       e.src_id,
       e.dst_id,
       (SELECT k.name FROM edge_kinds k WHERE k.id = e.kind_id) AS kind,
       e.confidence,
       COALESCE((SELECT f.path FROM files f WHERE f.id = e.evidence_file_id), e.evidence_path, '') AS evidence_file,
       e.evidence_line,
       e.evidence_col,
       (SELECT s.name FROM edge_sources s WHERE s.id = e.source_id) AS source,
       e.detail,
       e.prior_confidence,
       e.prior_source,
       e.prior_detail
  FROM edges e;

-- Writes in the old shape. A kind or source not seen before is added to its
-- table; the defaults are those of the old columns.
CREATE TRIGGER edges_v_ins INSTEAD OF INSERT ON edges_v
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty') WHERE ifnull(NEW.source, '') = '';
    INSERT INTO edge_kinds (name) SELECT NEW.kind
     WHERE NEW.kind <> '' AND NOT EXISTS (SELECT 1 FROM edge_kinds WHERE name = NEW.kind);
    INSERT INTO edge_sources (name) SELECT NEW.source
     WHERE NEW.source <> '' AND NOT EXISTS (SELECT 1 FROM edge_sources WHERE name = NEW.source);
    INSERT INTO edges
           (id, index_run_id, src_id, dst_id, kind_id, confidence, evidence_file_id, evidence_path,
            evidence_line, evidence_col, source_id, detail, prior_confidence, prior_source, prior_detail)
    VALUES (NEW.id, NEW.index_run_id, NEW.src_id, NEW.dst_id,
            (SELECT id FROM edge_kinds WHERE name = NEW.kind),
            NEW.confidence,
            (SELECT id FROM files WHERE index_run_id = NEW.index_run_id AND path = NEW.evidence_file),
            CASE WHEN ifnull(NEW.evidence_file, '') <> '' AND NOT EXISTS (
                      SELECT 1 FROM files WHERE index_run_id = NEW.index_run_id AND path = NEW.evidence_file)
                 THEN NEW.evidence_file END,
            ifnull(NEW.evidence_line, 0), ifnull(NEW.evidence_col, 0),
            (SELECT id FROM edge_sources WHERE name = NEW.source),
            NEW.detail, ifnull(NEW.prior_confidence, ''), ifnull(NEW.prior_source, ''), ifnull(NEW.prior_detail, ''));
END;

CREATE TRIGGER edges_v_upd INSTEAD OF UPDATE ON edges_v
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty') WHERE ifnull(NEW.source, '') = '';
    INSERT INTO edge_kinds (name) SELECT NEW.kind
     WHERE NEW.kind <> '' AND NOT EXISTS (SELECT 1 FROM edge_kinds WHERE name = NEW.kind);
    INSERT INTO edge_sources (name) SELECT NEW.source
     WHERE NEW.source <> '' AND NOT EXISTS (SELECT 1 FROM edge_sources WHERE name = NEW.source);
    UPDATE edges
       SET index_run_id     = NEW.index_run_id,
           src_id           = NEW.src_id,
           dst_id           = NEW.dst_id,
           kind_id          = (SELECT id FROM edge_kinds WHERE name = NEW.kind),
           confidence       = NEW.confidence,
           evidence_file_id = (SELECT id FROM files WHERE index_run_id = NEW.index_run_id AND path = NEW.evidence_file),
           evidence_path    = CASE WHEN ifnull(NEW.evidence_file, '') <> '' AND NOT EXISTS (
                                        SELECT 1 FROM files WHERE index_run_id = NEW.index_run_id AND path = NEW.evidence_file)
                                   THEN NEW.evidence_file END,
           evidence_line    = NEW.evidence_line,
           evidence_col     = NEW.evidence_col,
           source_id        = (SELECT id FROM edge_sources WHERE name = NEW.source),
           detail           = NEW.detail,
           prior_confidence = NEW.prior_confidence,
           prior_source     = NEW.prior_source,
           prior_detail     = NEW.prior_detail
     WHERE id = OLD.id;
END;

CREATE TRIGGER edges_v_del INSTEAD OF DELETE ON edges_v
BEGIN
    DELETE FROM edges WHERE id = OLD.id;
END;
