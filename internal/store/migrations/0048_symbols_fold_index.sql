-- 0048_symbols_fold_index: a fuzzy name lookup reads a run's folded names
-- from an index instead of from every symbol row.
--
-- A fuzzy lookup (symbol match=fuzzy, and the "did you mean" behind an exact
-- lookup that found nothing) compares the query with every distinct name of
-- the run. The folded name (name_fold, 0025) and the kind were read from each
-- symbol row, whose signature and doc comment make it many times wider than
-- the three columns wanted: on a 58,000-definition index the read took most
-- of a second.
--
-- Partial on kind <> 'file', the term the fuzzy read states: a statement
-- that does not state it cannot use the index, so no other read of symbols
-- moves off the index it plans on now (a covering index over name and kind
-- would otherwise draw in every lookup by run and name). Led by name_fold so
-- it never competes with idx_symbols_name; name and kind follow so the read is
-- covered.
CREATE INDEX idx_symbols_fold ON symbols (index_run_id, name_fold, name, kind)
    WHERE kind <> 'file';
