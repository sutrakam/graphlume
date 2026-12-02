-- 0008_edge_withdrawals: what the resolver claimed before a compiler withdrew it.
--
-- When a compiler index proves a heuristic CALLS/INSTANTIATES edge false,
-- DeleteEdges (proof.withdraw, the SCIP importer) and WithdrawContradictedCalls
-- delete the row. That is right for the graph, but `graphlume accuracy` and
-- ResolutionPrecision score the RESOLVER, and the deleted row was exactly
-- the resolver's false positive: without this table the report forgot every
-- wrong answer a compiler had caught, and precision rose with each import.
--
-- One row per withdrawn edge, holding the resolver's own claim (its
-- prior_confidence/prior_source when an upgrade had touched the row). Keyed
-- like the edge it records, so a withdrawal applied twice is one row. Rows
-- cascade with the run and with either symbol, as the edge would have.
CREATE TABLE edge_withdrawals (
    index_run_id   INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    evidence_file  TEXT    NOT NULL,
    evidence_line  INTEGER NOT NULL,
    src_id         INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    dst_id         INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    kind           TEXT    NOT NULL,
    confidence     TEXT    NOT NULL,
    source         TEXT    NOT NULL,
    reason         TEXT    NOT NULL,
    withdrawn_unix INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (index_run_id, evidence_file, evidence_line, src_id, dst_id, kind)
) WITHOUT ROWID;

-- The symbol foreign keys cascade through these; without them deleting a
-- symbol would scan the table.
CREATE INDEX idx_edge_withdrawals_src ON edge_withdrawals(src_id);
CREATE INDEX idx_edge_withdrawals_dst ON edge_withdrawals(dst_id);
