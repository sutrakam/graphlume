-- 0053_agent_note_search: agent notes can be searched, and say what kind of
-- note they are.
--
-- kind is what the note records (registry.NoteKinds); tags are the writer's
-- own words, lowercased and separated by spaces; source_commit is the commit
-- the working tree was at. terms is what the note is found by: its tags, the
-- names in its symbol key and its text, each identifier with its parts
-- (search.ExpandIdentifiers). A note an older build wrote has no terms and is
-- found by its text.
--
-- agent_notes_fts holds one row per note, kept by the triggers so that every
-- writer (the note action, the carry into a rebuilt index, the per-symbol
-- cap, the retention) keeps it. The text is prose, so it is stemmed: a search
-- for "retries" finds "retry".
ALTER TABLE agent_notes ADD COLUMN kind TEXT NOT NULL DEFAULT 'note';
ALTER TABLE agent_notes ADD COLUMN tags TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_notes ADD COLUMN source_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_notes ADD COLUMN terms TEXT NOT NULL DEFAULT '';

CREATE VIRTUAL TABLE agent_notes_fts USING fts5(terms, tokenize = 'porter unicode61');

INSERT INTO agent_notes_fts (rowid, terms) SELECT id, text FROM agent_notes;

CREATE TRIGGER agent_notes_fts_insert AFTER INSERT ON agent_notes BEGIN
    INSERT INTO agent_notes_fts (rowid, terms)
    VALUES (new.id, CASE WHEN new.terms = '' THEN new.text ELSE new.terms END);
END;

CREATE TRIGGER agent_notes_fts_delete AFTER DELETE ON agent_notes BEGIN
    DELETE FROM agent_notes_fts WHERE rowid = old.id;
END;
