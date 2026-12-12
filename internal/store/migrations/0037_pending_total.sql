-- 0037_pending_total: how many changed files the sliced pass now part way
-- through set out to apply (registry.SetPendingChanges). With the rows still
-- in pending_changes it gives an answer's "index updating: N of M files".
-- 0 when no pass is part way, and on every run written before this column.
ALTER TABLE index_runs ADD COLUMN pending_total INTEGER NOT NULL DEFAULT 0;
