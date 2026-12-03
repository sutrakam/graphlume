-- 0011_edges_prior_detail: the detail an edge carried before its first
-- upgrade, beside prior_confidence and prior_source. A retraction restores all
-- three, so the resolver's reason (what calibration groups precision by)
-- survives a compiler pass that agreed with it and then stopped proving it.
-- '' means no upgrade touched the row, as for the other two.
ALTER TABLE edges ADD COLUMN prior_detail TEXT NOT NULL DEFAULT '';
