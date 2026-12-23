-- 0017_file_import_targets: the files each file's imports resolve to, as the
-- resolver's own importFiles computed them at its last resolve. wide = 1 when
-- an import matched more files than a guided lookup reads (the resolver then
-- treats that import as naming no one file), so a reader must not narrow.
-- Every recorded file has one row with target_id -1, even with no target.
CREATE TABLE file_import_targets (
    file_id      INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    target_id    INTEGER NOT NULL,   -- a files.id; 0 marks wide, -1 marks "recorded"
    PRIMARY KEY (file_id, target_id)
) WITHOUT ROWID;
CREATE INDEX idx_file_import_targets_target ON file_import_targets (index_run_id, target_id);
