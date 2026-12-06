-- 0019_name_segments: which receivers and imports of a run contain a name
-- segment, so re-resolution finds them by index instead of reading every
-- distinct receiver and import of the run. Derived and over-approximating:
-- rows for receivers or imports that are gone are harmless (the exact
-- queries that follow find no file for them); a missing row is not, so a
-- Writer clears segment_index_built and the next lookup rebuilds the run.
CREATE TABLE receiver_segments (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    segment      TEXT    NOT NULL,
    receiver     TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, segment, receiver)
) WITHOUT ROWID;
CREATE TABLE import_segments (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    segment      TEXT    NOT NULL,
    path         TEXT    NOT NULL,
    alias        TEXT    NOT NULL,
    PRIMARY KEY (index_run_id, segment, path, alias)
) WITHOUT ROWID;
CREATE TABLE segment_index_built (
    index_run_id INTEGER PRIMARY KEY REFERENCES index_runs(id) ON DELETE CASCADE
);
