-- 0020_compiler_imports: for each compiler index a pass imported into a run,
-- the cache key it was built under and a digest of the proof state its files
-- held right after. A later pass whose index is reused under the same key,
-- and whose files' digest is unchanged, need not import it again.
CREATE TABLE compiler_imports (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    project      TEXT    NOT NULL,
    cache_key    TEXT    NOT NULL,
    proof_digest TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, project)
) WITHOUT ROWID;
