-- Undo 0043: agent notes are dropped; nothing else reads them.
-- loses: every agent note (agent_notes); a re-index does not bring them back
DROP TABLE IF EXISTS agent_notes;
