-- 0054_import_scopes: where in its file an import holds.
--
-- An import written in a function, a block or a module's body binds its names
-- there only, and two functions of one file may bind one name to two modules.
-- scopes is the parts of the file the row holds in, each "line:col-line:col",
-- joined by spaces.
--
-- '' means the whole file: an import at the top of the file, every language
-- whose imports are not placed, and every row written before this migration.
ALTER TABLE file_imports ADD COLUMN scopes TEXT NOT NULL DEFAULT '';
