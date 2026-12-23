-- 0028_file_row_digest: each file's row digest, a hash of the rollup rows
-- (file_edges, file_symbols) it was last written with. The scoped rollup
-- update compares it with a fresh sum of a touched file's rows and leaves the
-- file alone when the two agree (registry.updateTouchedFiles). A file
-- written before this column existed reads NULL, which matches no digest, so
-- its rows are written at the next update that touches it.
ALTER TABLE files ADD COLUMN file_row_digest BLOB;
