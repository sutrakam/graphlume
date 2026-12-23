-- 0021_pending_changes: the changed files an incremental pass found and has
-- not applied to the run yet. A sliced pass writes the set before its first
-- step and drops each step's files after the step commits, so it always holds
-- every file the index has not caught up with (it may briefly hold more).
-- Empty when no pass is part way. See docs/design/a10-sliced-drain-consistency.md.
CREATE TABLE pending_changes (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    path         TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, path)
) WITHOUT ROWID;
