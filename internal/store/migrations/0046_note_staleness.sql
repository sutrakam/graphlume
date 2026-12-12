-- 0046_note_staleness: a note about a symbol is shown with its state, never
-- silently dropped and never shown as current once its symbol changed.
--
-- Each note keeps the symbol's stable key and a digest of the symbol's content
-- when the note was written or last confirmed (agent_notes already had it;
-- llm_notes gains it). A reader compares the digest with the symbol as the
-- run holds it: equal is current, different is stale, no symbol under the key
-- is orphaned. llm_notes written before this migration have digest '' and read
-- as unverified (neither stale nor current) until a confirm writes a digest.
--
-- confirmed_at is when an agent last re-confirmed the note against the symbol
-- (NULL: never). orphaned_at is when an index pass first found no symbol under
-- the note's key (NULL: the symbol was there at the last pass); a pass that
-- finds it again clears it, and one that finds it orphaned for longer than the
-- retention deletes the note.
ALTER TABLE agent_notes ADD COLUMN confirmed_at INTEGER;
ALTER TABLE agent_notes ADD COLUMN orphaned_at INTEGER;
ALTER TABLE llm_notes ADD COLUMN digest TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_notes ADD COLUMN confirmed_at INTEGER;
ALTER TABLE llm_notes ADD COLUMN orphaned_at INTEGER;
