-- 0035_compiler_edge_index: a run's compiler edges, and one file's, are found
-- without reading every edge of the run (gap R2).
--
-- After every Go edit the type check's import reads the run's compiler edges
-- three ways: the candidates it may retract, the call sites it marks bound,
-- and, during the in-place write, the edited file's edges it keeps. Each one
-- filtered edges_v on its source name, which no index can serve, so every
-- edge of the run was read: on a repository of a few thousand files, most
-- of a one-file update.
--
-- Partial on source_id = 1 (the compiler, fixed by 0031): the index holds the
-- compiler's edges only, a fraction of the table, and a statement reaches it
-- by naming source_id = 1 on edges itself. (index_run_id, evidence_file_id)
-- serves the whole run and one file of it; evidence_line lets the call-site
-- statement keep only lines it can bind without reading the row.
CREATE INDEX idx_edges_compiler ON edges (index_run_id, evidence_file_id, evidence_line)
    WHERE source_id = 1;
