-- 0027_code_tokenizer: the full-text tables index code words, not stems.
--
-- Porter stemming folded parser, parsing and parse into one word, which in
-- code name different things, and cost exact-name matches. Both tables are
-- now tokenized by unicode61 alone; the words of an identifier (its camelCase,
-- snake_case, kebab-case and digit parts, and the whole name) are written to
-- the expanded column by search.ExpandIdentifiers.
--
-- defs_fts is contentless and derived: it is recreated empty here, and the
-- next refresh fills it again from the stored file text
-- (registry.BackfillDefinitionText). files_fts holds or indexes each file's
-- text, so it is rebuilt by this migration's data step (store/codetokenizer.go)
-- in the layout it already had, with its expanded column rewritten.
DROP TABLE defs_fts;

CREATE VIRTUAL TABLE defs_fts USING fts5(
    expanded,
    content = '',
    contentless_delete = 1,
    tokenize = 'unicode61'
);
