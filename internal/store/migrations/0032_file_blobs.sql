-- 0032_file_blobs: files_fts keeps no copy of the text (gap K2).
--
-- files_fts stored every file's text next to its index (or, with
-- storage.file_text: compressed, file_text stored it flate-compressed). Now
-- every index has one layout:
--
--   files_fts   contentless (content = '', contentless_delete = 1): path,
--               content and expanded are indexed, so phrases still match
--               where words are adjacent, and nothing is stored.
--   file_blobs  each file's searchable text once: its zstd frame, its length
--               in bytes and its SHA-256. Readers select
--               gl_file_blob(zstd, raw_len).
--
-- A migration cannot compress, so the data step (store/fileblob.go) rebuilds
-- files_fts with the same rowids, fills file_blobs and drops file_text.
CREATE TABLE file_blobs (
    file_id  INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    zstd     BLOB    NOT NULL,
    raw_len  INTEGER NOT NULL CHECK (raw_len >= 0),
    sha256   BLOB    NOT NULL
);
