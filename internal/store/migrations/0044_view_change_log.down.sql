-- Undo 0044: the view triggers, the write counts and the vector log. Views keyed on the
-- fingerprint fall back to its row counts and mutation_seq.
DROP TRIGGER IF EXISTS graph_change_view_symbols_ins;
DROP TRIGGER IF EXISTS graph_change_view_symbols_upd;
DROP TRIGGER IF EXISTS graph_change_view_symbols_del;
DROP TRIGGER IF EXISTS graph_change_view_symbols_mv;
DROP TRIGGER IF EXISTS graph_change_view_files_ins;
DROP TRIGGER IF EXISTS graph_change_view_files_upd;
DROP TRIGGER IF EXISTS graph_change_view_files_del;
DROP TRIGGER IF EXISTS graph_change_view_vectors_ins;
DROP TRIGGER IF EXISTS graph_change_view_vectors_upd;
DROP TRIGGER IF EXISTS graph_change_view_vectors_del;
DROP TABLE IF EXISTS graph_vector_change;
DROP TABLE IF EXISTS graph_change_count;
