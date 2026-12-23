-- 0042_llm_notes: summaries and remarks a model wrote about a symbol, kept
-- apart from everything the index proved (gap UA2).
--
-- The agent writes the text with its own tokens; GraphLume calls no model.
-- A row is never an edge and never a symbol: answers that show one label it
-- provenance 'llm'. symbol_key is the symbol's stable key (file, owner chain,
-- kind, name), not a run's row id, so a note outlives a re-index. A reader
-- shows the newest note of each kind. The primary key is the lookup, so the
-- table has no secondary index; id is the writer's own counter (one writer).
CREATE TABLE llm_notes (
    symbol_key  TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('summary', 'remark')),
    written_at  INTEGER NOT NULL,
    id          INTEGER NOT NULL,
    text        TEXT NOT NULL,
    model       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (symbol_key, kind, written_at, id)
) WITHOUT ROWID;
