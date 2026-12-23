-- Undo 0049: the partial index is dropped; the link pass reads the symbol
-- rows again, as before. An index holds no data, so nothing is lost.
DROP INDEX IF EXISTS idx_symbols_doc_nodes;
