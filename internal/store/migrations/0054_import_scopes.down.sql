-- Undo 0054: where an import holds. A re-index writes it again; until then
-- every import is read as holding in the whole file.
ALTER TABLE file_imports DROP COLUMN scopes;
