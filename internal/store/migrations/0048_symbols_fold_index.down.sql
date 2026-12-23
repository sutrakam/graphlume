-- Undo 0048: the covering index is dropped; fuzzy lookups read the symbol
-- rows again, as before. An index holds no data, so nothing is lost.
DROP INDEX IF EXISTS idx_symbols_fold;
