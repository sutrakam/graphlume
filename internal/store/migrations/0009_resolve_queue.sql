-- 0009_resolve_queue: the re-resolution debt of an in-place update, kept in
-- the index.
--
-- An incremental pass replaces the changed files, then re-resolves the files
-- whose references the change can rebind. A pass that stops part way (a time
-- budget, a crash, a cap on how many files one step takes) must leave behind
-- what it still owes, in the same transaction as the writes that created the
-- debt, or the next pass cannot know. It was a file beside the index
-- (resolve.backlog), which a crash between the database commit and the file
-- write could lose, and which a restore of the database did not carry.
--
-- reason 'selected': a file chosen for re-resolution that a step did not
--   reach. Written in the same transaction as the step's resets.
-- reason 'changed':  a file replaced in place whose re-resolution has not run
--   yet. Written in ReplaceFile/DeleteFile's own transaction. names holds the
--   names the file defined before the replacement, one per line, which are
--   otherwise gone once the old rows are deleted.
CREATE TABLE resolve_queue (
    index_run_id  INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    path          TEXT    NOT NULL,
    reason        TEXT    NOT NULL CHECK (reason IN ('selected', 'changed')),
    names         TEXT    NOT NULL DEFAULT '',
    enqueued_unix INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (index_run_id, reason, path)
) WITHOUT ROWID;

-- The run-wide passes a pass deferred until its queue is empty. One row per
-- run that owes something; no row owes nothing.
CREATE TABLE resolve_owed (
    index_run_id INTEGER PRIMARY KEY REFERENCES index_runs(id) ON DELETE CASCADE,
    go_types     INTEGER NOT NULL DEFAULT 0,
    binders      INTEGER NOT NULL DEFAULT 0,
    go_mounts    INTEGER NOT NULL DEFAULT 0,
    route_mounts INTEGER NOT NULL DEFAULT 0
);
