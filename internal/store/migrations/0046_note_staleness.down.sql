-- Undo 0046: note digests on llm_notes and the confirm and orphan times. The
-- notes themselves stay; the previous schema hides a changed agent note again.
ALTER TABLE llm_notes DROP COLUMN orphaned_at;
ALTER TABLE llm_notes DROP COLUMN confirmed_at;
ALTER TABLE llm_notes DROP COLUMN digest;
ALTER TABLE agent_notes DROP COLUMN orphaned_at;
ALTER TABLE agent_notes DROP COLUMN confirmed_at;
