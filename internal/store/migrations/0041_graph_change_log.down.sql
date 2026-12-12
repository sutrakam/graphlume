-- Undo 0041: the change log and its triggers. The log is a cache of which
-- files a view must patch; without it views are read whole.
DROP TRIGGER IF EXISTS graph_change_edges_ins;
DROP TRIGGER IF EXISTS graph_change_edges_del;
DROP TRIGGER IF EXISTS graph_change_edges_upd;
DROP TRIGGER IF EXISTS graph_change_symbols_del;
DROP TRIGGER IF EXISTS graph_change_symbols_upd;
DROP TABLE IF EXISTS graph_change_log;
