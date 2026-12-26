-- Undo 0053: agent notes stay, without their kind, tags and commit, and
-- cannot be searched.
-- loses: the kind, tags and commit of every agent note; the notes stay
DROP TRIGGER IF EXISTS agent_notes_fts_insert;
DROP TRIGGER IF EXISTS agent_notes_fts_delete;
DROP TABLE IF EXISTS agent_notes_fts;
ALTER TABLE agent_notes DROP COLUMN terms;
ALTER TABLE agent_notes DROP COLUMN source_commit;
ALTER TABLE agent_notes DROP COLUMN tags;
ALTER TABLE agent_notes DROP COLUMN kind;
