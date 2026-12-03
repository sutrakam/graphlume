-- 0015_scip_symbol_keys: which repository definition a compiler's symbol
-- string named, by stable key, recorded while the compiler's document still
-- described the file (the line join is exact then). A later restore from a
-- stale document, whose lines have moved, joins through this table instead
-- of guessing by name. No foreign key to symbols: a key outlives the row it
-- was read from, which is the point; a key that matches no row joins nothing.
CREATE TABLE scip_symbol_keys (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    scip_symbol  TEXT    NOT NULL,
    path         TEXT    NOT NULL,
    stable_key   TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, scip_symbol)
) WITHOUT ROWID;
