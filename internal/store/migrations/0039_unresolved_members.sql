-- 0039_unresolved_members: member calls on a receiver that bound to nothing, or
-- to more than one overload (gap GX5).
--
-- One row per call that names a member of some receiver (svc.Charge()) and whose
-- reference is unresolved or ambiguous and does not leave the repository
-- (external = 0). Counting the rows named X says how many calls of a member X
-- the index could not attribute to a definition, which is what decides whether
-- an impact or context answer about X is exact or only a lower bound.
--
-- A view over symbol_references for the reason unresolved_names is one: every
-- write path keeps it exact without writing to it, and it adds no file size.
CREATE VIEW unresolved_members AS
SELECT index_run_id, name, receiver, resolution, file_id, start_line AS line
  FROM symbol_references
 WHERE kind LIKE 'reference.call%'
   AND receiver <> ''
   AND resolution IN ('unresolved', 'ambiguous')
   AND external = 0;
