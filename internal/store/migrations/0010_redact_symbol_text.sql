-- 0010_redact_symbol_text: symbols.signature and symbols.doc are redacted on
-- write from this version (security.RedactSymbolText). Rows an earlier
-- version wrote still hold whatever the source said, credentials included, so
-- this migration's Go data step (store/datasteps.go, keyed by this file's
-- name) rewrites them in the same transaction. The SQL itself changes no
-- schema; the statement below only keeps the file a non-empty script.
SELECT 1;
