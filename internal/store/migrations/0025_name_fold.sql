-- 0025_name_fold: symbols.name_fold holds the name in NFC and Unicode case
-- fold (internal/namefold), written at index time, so fuzzy matching finds
-- "Straße" from "STRASSE" and "İstanbul" from "istanbul". SQLite's lower()
-- folds ASCII only, which is why the fold cannot be done in the query.
--
-- '' means "not folded yet": a row written by a path that does not fold, or
-- not yet backfilled. Readers treat it as lower(name). The data step of this
-- migration folds every existing name.
ALTER TABLE symbols ADD COLUMN name_fold TEXT NOT NULL DEFAULT '';
