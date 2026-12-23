-- 0013_extractor_version: which extractor read each file.
--
-- A file is reused across builds when the version recorded here equals the
-- running build's version for its language (internal/extractver). Empty is a
-- file indexed before this column existed: unknown, so it is re-parsed once.
ALTER TABLE files ADD COLUMN extractor_version TEXT NOT NULL DEFAULT '';
