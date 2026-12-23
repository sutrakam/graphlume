-- 0033_external_sites: call sites the compiler proved leave the repository (gap CG3).
--
-- The Go type check resolves each call's callee identifier. When it resolves to
-- the standard library or a dependency, the call can never be an edge to a
-- repository function that merely shares the name. One row per such site, keyed
-- by the file and the identifier's position (line 1-based, col 0-based, as the
-- references table stores them). The heuristic resolver reads the rows of a
-- file and leaves those references unbound instead of guessing, so the false
-- low/medium caller never exists to be withdrawn later.
--
-- Rows go with their file, so an edited file starts with none until the compiler
-- judges it again.
CREATE TABLE external_sites (
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    line    INTEGER NOT NULL,
    col     INTEGER NOT NULL,
    PRIMARY KEY (file_id, line, col)
) WITHOUT ROWID;
