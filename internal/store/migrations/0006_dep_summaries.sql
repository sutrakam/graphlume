-- 0006_dep_summaries: the dependency graph summed for the whole-graph policy
-- rules (acyclic_packages, no_new_cycles, max_out_degree, forbid_edge).
--
-- Those rules read every dependency edge of the index, hundreds of thousands
-- on a large tree, to report a handful: about a second on 100,000 symbols.
-- What they decide on is far smaller: the strongest dependency between two
-- directories, and how many distinct definitions one definition depends on.
-- These tables hold exactly that, kept with the file rollups (file_edges), so
-- a check reads thousands of rows and then the edges of what it reports.
--
-- "Dependency" is policy.DependencyKinds: CALLS, EXTENDS, IMPLEMENTS,
-- IMPORTS, INSTANTIATES, REFERENCES. Ranks are model.Confidence.Rank: exact
-- 4, high 3, medium 2, low 1. Changing either needs a migration that marks
-- every run for a full sum, as this one does.
--
-- MAINTENANCE. Rewritten whole with file_edges (registry.RefreshFileRollup,
-- CommitRun), and for the touched files only in registry.UpdateFileRollup,
-- in the same transaction. The rules read them only while the run is
-- published and file_rollup_dirty holds no row for it (registry.
-- DependencySummaries); otherwise they read every edge, which is correct and
-- slower. `graphlume doctor --verify-index` compares them with the edges.

-- The directory of each file of a run, and whether it is a Go test file, as
-- the rules compute them from its path (filepath.ToSlash, then path.Dir,
-- which also cleans: "a//b.go" is in "a", a root-level file in "."). SQL
-- cannot clean a path, so the directory is computed in Go when the rollup is
-- written and the sums below join it.
--
-- No foreign key to files, on purpose: when a file is deleted its row stays
-- until the next rollup update has read the directory it was in (nothing
-- else still knows it) and summed that directory again; the update then
-- removes the row. A file with no path is not in the rules' graph and has no
-- row.
CREATE TABLE dep_file_dirs (
    file_id      INTEGER PRIMARY KEY,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    dir          TEXT    NOT NULL,
    is_test      INTEGER NOT NULL CHECK (is_test IN (0,1))
);
-- The files of a directory, for the scoped update; also the run's foreign-key
-- index.
CREATE INDEX idx_dep_file_dirs_run_dir ON dep_file_dirs (index_run_id, dir);

-- One row per ordered pair of different directories with a dependency from a
-- file of the first to a file of the second: rank_all is the strongest such
-- dependency, rank_nontest the strongest whose source file does not end in
-- _test.go (0 when every one does; acyclic_packages ignores those, as go
-- builds a package's tests as a separate unit). No evidence: the rules read
-- the edges of the pairs they report.
CREATE TABLE dep_dir_edges (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    src_dir      TEXT    NOT NULL,
    dst_dir      TEXT    NOT NULL,
    rank_all     INTEGER NOT NULL CHECK (rank_all BETWEEN 1 AND 4),
    rank_nontest INTEGER NOT NULL CHECK (rank_nontest BETWEEN 0 AND 4),
    CHECK (src_dir <> dst_dir),
    PRIMARY KEY (index_run_id, src_dir, dst_dir)
) WITHOUT ROWID;

-- For each definition with a dependency, how many distinct definitions it
-- depends on through an edge of at least each rank (n_low counts every
-- target, n_exact those reached by an exact edge). Two definitions of one
-- file count, unlike in file_edges. Distinct targets do not add up across
-- ranks, so each floor has its own count. A deleted definition takes its row
-- with it.
CREATE TABLE dep_symbol_fanout (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    src_id       INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    n_low        INTEGER NOT NULL,
    n_medium     INTEGER NOT NULL,
    n_high       INTEGER NOT NULL,
    n_exact      INTEGER NOT NULL,
    CHECK (n_low > 0 AND n_low >= n_medium AND n_medium >= n_high AND n_high >= n_exact AND n_exact >= 0),
    PRIMARY KEY (index_run_id, src_id)
) WITHOUT ROWID;
-- max_out_degree's default floor; the other floors scan this narrow table.
CREATE INDEX idx_dep_symbol_fanout_medium ON dep_symbol_fanout (index_run_id, n_medium);
-- Foreign-key index: the primary key leads with the run, and a symbol's
-- cascade knows only its id (as idx_edges_src_fk).
CREATE INDEX idx_dep_symbol_fanout_src_fk ON dep_symbol_fanout (src_id);

-- Every dependency edge from the definitions of one file of the run with a
-- path, packed in one value (registry/depout.go has the format): its ends,
-- their files, kind, confidence, where it is written and its source's start
-- line, which is everything the rules read of an edge. The rules read the
-- edges of the files they report on from here, one row per file: forbid_edge
-- the files its from glob matches, acyclic_packages and no_new_cycles the
-- files of a reported cycle's hops. From `edges` that is a row lookup per
-- edge, tens of thousands for a broad glob. A file whose definitions have no
-- dependency has no row; a deleted file takes its row with it.
CREATE TABLE dep_file_out (
    file_id      INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    edges        BLOB    NOT NULL
);
-- Foreign-key index for the run's cascade.
CREATE INDEX idx_dep_file_out_run ON dep_file_out (index_run_id);

-- An upgraded index has no summaries yet: mark its published run for a full
-- sum. Until the next `graphlume index` or `graphlume resolve` sums it, the
-- rules read every edge.
INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
SELECT id, 0 FROM index_runs WHERE committed = 1;
