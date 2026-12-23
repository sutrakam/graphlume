-- 0034_unresolved_names: the callee names of call sites that bound to nothing (gap CM2).
--
-- One row per call whose reference stayed unresolved and does not leave the
-- repository (external = 0): the name as written, the file and the line. A
-- caller list of X can then say whether X's own name is among them, instead of
-- stating a repository-wide figure that is true of every symbol.
--
-- A view over symbol_references, not a second copy of it: the rows it shows are
-- the references table's current rows, so every write path (full index,
-- incremental replace, re-resolution, a compiler import) keeps it exact without
-- writing to it, and it adds nothing to the file size. Reads are served by the
-- (index_run_id, name, ...) prefix of idx_refs_name_binding.
--
-- Call-like kinds (reference.call, reference.call.new, ...) all count: an
-- unresolved constructor call is a missing caller of the class too.
CREATE VIEW unresolved_names AS
SELECT index_run_id, name, file_id, start_line AS line
  FROM symbol_references
 WHERE kind LIKE 'reference.call%'
   AND resolution = 'unresolved'
   AND external = 0;
