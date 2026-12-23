-- 0004_schema_columns: what each schema source says about each column.
--
-- A column node (symbols.kind = 'column', fqn 'table:<table>.<column>') says
-- a column exists; it cannot say where that claim came from or what the
-- statement did to it. A schema snapshot (schema.sql, structure.sql), a
-- Prisma model and an ORM entity state the schema as it is. A migration
-- states one step towards it: a column it adds may be renamed or dropped by
-- a later one, and GraphLume reads every migration on its own and never
-- replays the sequence. One row per (statement, column), so "which
-- migrations touch users.email, and how" has an answer, and so has "is this
-- column's existence stated by a snapshot or only inferred from a step".
--
-- NOT A ROW IN edges. The far end is a table that may be declared nowhere in
-- this repository (a database another service owns), and a column that a
-- migration drops has no node at all. table_name is kept as written,
-- lowercased and unqualified as table_accesses keeps it, and is joined to the
-- table's symbol by name when a lookup reads it, so a migration indexed
-- before the snapshot that declares its table needs no re-binding.
--
--   origin       snapshot | migration | prisma | orm | sql (any other SQL).
--   operation    declare | add | alter | drop | rename_from | rename_to.
--   framework    the ORM that declared it ("gorm", "jpa", "prisma"); '' for SQL.
--   data_type    the declared type as written, lowercased; '' when not stated.
--   confidence   high for what a snapshot, a Prisma model or an ORM entity
--                declares; medium for what a migration creates or adds; low
--                for what one alters, drops or renames away. Never exact: a
--                parsed declaration is not compiler proof, and the CHECK says
--                so.
--   caveat       'incremental_migrations_not_replayed' on every fact read
--                from an incremental change; '' otherwise.
--
-- The rows are repository content: identifiers and type names, never a value.
CREATE TABLE schema_columns (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    file_id      INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    table_name   TEXT    NOT NULL CHECK (table_name <> ''),
    column_name  TEXT    NOT NULL CHECK (column_name <> ''),
    data_type    TEXT    NOT NULL DEFAULT '',
    origin       TEXT    NOT NULL
                 CHECK (origin IN ('snapshot','migration','prisma','orm','sql')),
    operation    TEXT    NOT NULL
                 CHECK (operation IN ('declare','add','alter','drop','rename_from','rename_to')),
    framework    TEXT    NOT NULL DEFAULT '',
    confidence   TEXT    NOT NULL CHECK (confidence IN ('high','medium','low')),
    caveat       TEXT    NOT NULL DEFAULT '',
    start_line   INTEGER NOT NULL DEFAULT 0 CHECK (start_line >= 0)
);

CREATE INDEX idx_schema_columns_table ON schema_columns (index_run_id, table_name, column_name);
CREATE INDEX idx_schema_columns_file  ON schema_columns (file_id);
