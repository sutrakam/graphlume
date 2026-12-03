-- 0016_file_hashes: per file, a hash of each family of facts the incremental
-- selection compares. summary is the file's declarations as other files see
-- them (internal/pipeline/filehash.go); the others are the run-wide fact
-- families a later scoped binder reads (events, routes, client calls, tables,
-- config, infra). '' means "not computed": a reader treats it as changed.
CREATE TABLE file_hashes (
    file_id      INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    summary      TEXT NOT NULL DEFAULT '',
    events       TEXT NOT NULL DEFAULT '',
    routes       TEXT NOT NULL DEFAULT '',
    client_calls TEXT NOT NULL DEFAULT '',
    tables       TEXT NOT NULL DEFAULT '',
    config       TEXT NOT NULL DEFAULT '',
    infra        TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
