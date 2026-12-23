-- 0030_symbol_hashes: a definition's signature and body, hashed apart.
--
-- sig_hash covers what a caller can see: kind, name, the declaration from its
-- decorators to the body opener (parameters, results, receiver, type
-- parameters, modifiers) and the visibility flags. body_hash covers the body's
-- bytes. Both are the first eight bytes of a SHA-256, written by internal/parse
-- for functions, methods and types. An incremental update that finds only
-- body_hash moved keeps every edge into the definition and resolves only the
-- edited file (gap K7).
--
-- NULL means not computed: a row written before this version, or by a path
-- that does not hash (derived rows, analysis nodes). Readers treat it as
-- unknown, so the first edit of such a definition counts as a signature change.
ALTER TABLE symbols ADD COLUMN sig_hash INTEGER;
ALTER TABLE symbols ADD COLUMN body_hash INTEGER;
