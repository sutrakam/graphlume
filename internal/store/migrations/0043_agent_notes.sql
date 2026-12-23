-- 0043_agent_notes: what an agent learned about a symbol, kept for the next
-- agent (gap TK3).
--
-- A note is evidence with a digest. symbol_key is the symbol's stable key
-- (file, owner chain, kind, name); digest is the symbol's content when the
-- note was written (its signature and body hashes, or the file's content hash
-- where those were not computed). A note whose digest no longer matches the
-- symbol is never shown, and the next index pass deletes it. The text is the
-- agent's, redacted with the stored-text secret filter; answers frame it as
-- "agent note, unverified". session is the MCP session that wrote it.
CREATE TABLE agent_notes (
    id          INTEGER PRIMARY KEY,
    symbol_key  TEXT    NOT NULL,
    digest      TEXT    NOT NULL,
    text        TEXT    NOT NULL,
    session     TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);

CREATE INDEX idx_agent_notes_symbol ON agent_notes (symbol_key, created_at, id);
