-- Undo 0050: the partial index is dropped; the passes read every symbol row
-- of the run again, as before. An index holds no data, so nothing is lost.
DROP INDEX IF EXISTS idx_symbols_rare_kinds;
