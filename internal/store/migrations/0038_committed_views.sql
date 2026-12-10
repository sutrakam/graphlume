-- 0038_committed_views: the graph tool reads these. Each is its table
-- restricted to the committed run, so a query made while an index run is
-- still being written sees the last finished index and never the rows of the
-- run in progress. committed_edges_v is edges_v (kind, source and evidence
-- file by name) restricted the same way; edges_v itself stays as it is
-- because the indexer writes through it.
CREATE VIEW symbols_v AS
SELECT * FROM symbols
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);

CREATE VIEW files_v AS
SELECT * FROM files
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);

CREATE VIEW references_v AS
SELECT * FROM symbol_references
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);

CREATE VIEW file_edges_v AS
SELECT * FROM file_edges
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);

CREATE VIEW file_symbols_v AS
SELECT * FROM file_symbols
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);

CREATE VIEW committed_edges_v AS
SELECT * FROM edges_v
 WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1);
