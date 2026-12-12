-- 0040_note_anchors: a second anchor for human notes (invariants), so a note
-- survives a rename or a move of the code it is about (gap CG9).
--
-- anchored_ast_hash covers the signature and body including the symbol's own
-- name, so a rename changes it. The quote is the same text with the name
-- masked: anchor_quote is a short excerpt shown to people, anchor_quote_hash
-- is the hash of the whole masked text, anchor_span its length in lines.
-- anchor_grade says how the note's anchor held after the last update:
-- 'exact' (same place, same text), 'moved' (same masked text found elsewhere,
-- target_key follows it) or 'stale' (not found; the note stays, flagged).
ALTER TABLE invariants ADD COLUMN anchor_quote TEXT NOT NULL DEFAULT '';
ALTER TABLE invariants ADD COLUMN anchor_quote_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE invariants ADD COLUMN anchor_span INTEGER NOT NULL DEFAULT 0;
ALTER TABLE invariants ADD COLUMN anchor_grade TEXT NOT NULL DEFAULT '' CHECK (anchor_grade IN ('', 'exact', 'moved', 'stale'));
