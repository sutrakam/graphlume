-- 0022_index_stamp: the mark of an index this machine built, or checked and
-- accepted. One row: a random nonce and an HMAC-SHA256 of it under a key that
-- never leaves the machine (~/.graphlume/index-trust.key). An index without a
-- valid row was not made here, for example one a repository committed, and is
-- not read until it is rebuilt or checked. Exports drop the row. See
-- internal/store/stamp.go and docs/security.md.
CREATE TABLE index_stamp (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    nonce TEXT    NOT NULL,
    mac   TEXT    NOT NULL
);
