-- Undo 0042: model-written notes are dropped; nothing else reads them.
-- loses: every model-written note (llm_notes); a re-index does not bring them back
DROP TABLE IF EXISTS llm_notes;
