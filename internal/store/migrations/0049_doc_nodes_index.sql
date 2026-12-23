-- 0049_doc_nodes_index: the OpenAPI operations and ADR decisions of a run are
-- found from an index instead of from every symbol row.
--
-- The pass that links documents to code (pipeline.LinkSpecsAndDecisions)
-- runs at the end of every resolve and starts by reading a run's operation
-- and decision nodes. With no index on kind that read scanned every symbol
-- of the run, and a run with no spec and no ADR paid it for nothing: about a
-- fifth of a re-resolve of a 30,000-definition repository.
--
-- Partial on the two kinds, so it holds only document nodes, costs nothing
-- when a code symbol is written, and is used only by a statement that states
-- the same kinds; no other read of symbols changes plan.
CREATE INDEX idx_symbols_doc_nodes ON symbols (index_run_id, kind)
    WHERE kind IN ('operation', 'decision');
