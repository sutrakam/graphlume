-- 0018_file_text: a place for a file's searchable text outside files_fts.
-- Empty until storage.file_text is "compressed": then files_fts is rebuilt
-- contentless (the index only, no second copy of the text) and each file's
-- redacted text is kept here once, flate-compressed (codec 1; codec 0 is raw,
-- used when compression does not shrink it). A migration cannot compress, so
-- this one only creates the table; readers fall back to files_fts when a file
-- has no row.
CREATE TABLE file_text (
    file_id INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    codec   INTEGER NOT NULL,
    z       BLOB    NOT NULL
);
