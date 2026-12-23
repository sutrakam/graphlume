-- Undo 0045: the generic arguments on references. A re-index writes them
-- again; until then every dispatch reads them as unknown and narrows nothing.
ALTER TABLE symbol_references DROP COLUMN type_args;
