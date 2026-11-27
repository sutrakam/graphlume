-- 0003_generated_from: which files a code generator wrote, and what from.
--
-- A generated file's header names its generator and, often, its input:
-- protoc writes "// source: api/v1/user.proto", sqlc the query file, mockgen
-- the interface file. One row per (generated file, named source), so a lookup
-- that lands on a generated file can redirect to the file a person edits.
--
-- NOT A ROW IN edges. An edge joins two symbols, and the far end here is a
-- file that usually has no symbol of its own (a .proto, a .sql query file, an
-- OpenAPI spec) and may not be indexed at all. source_path is kept exactly as
-- the header wrote it; which indexed file it names depends on the generator's
-- include path, and is settled when a lookup reads it, so a source added
-- after the generated file is found without re-indexing the generated one.
--
-- A file whose header carries a marker but names no source has one row with
-- ordinal 0 and source_path ''. It says the file is generated, and nothing
-- about what from.
--
--   ordinal      0-based position of the source among the header's source
--                lines; 0 for the marker-only row.
--   generator    the tool the marker names ("protoc-gen-go", "sqlc",
--                "protoc"); '' when the marker does not say.
--   marker_line  1-based line of the generated-code marker.
--   source_line  1-based line of the "source:" comment; 0 for the marker-only
--                row.
--
-- The rows are repository content: untrusted text, never a path to open
-- without checking it against the index first.
CREATE TABLE generated_from (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    file_id      INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    ordinal      INTEGER NOT NULL CHECK (ordinal >= 0),
    generator    TEXT    NOT NULL DEFAULT '',
    source_path  TEXT    NOT NULL DEFAULT '',
    marker_line  INTEGER NOT NULL CHECK (marker_line > 0),
    source_line  INTEGER NOT NULL DEFAULT 0 CHECK (source_line >= 0),
    PRIMARY KEY (file_id, ordinal)
) WITHOUT ROWID;

CREATE INDEX idx_generated_from_run ON generated_from (index_run_id);
