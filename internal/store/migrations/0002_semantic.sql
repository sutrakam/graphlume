-- 0002_semantic: vectors for opt-in local semantic search.
--
-- Both tables stay empty unless the user consented to the semantic model in
-- their own config; nothing in a repository can fill them.
--
-- A semantic hit is a DISCOVERY MODE, never a confidence: nothing here is a
-- claim about a relationship, so no column here takes a confidence value.

-- One vector per embedded symbol, keyed by the symbol's id.
--
-- Symbols are never updated in place on re-index: an incremental update
-- deletes the changed file's row and writes new symbols, and publishing a
-- rebuild deletes the previous run. Both reach symbols through ON DELETE
-- CASCADE, so the vector cascades from its symbol and can never outlive it.
-- The key is the rowid, so the cascade is a primary-key probe per deleted
-- symbol and needs no index of its own.
--
--   text_hash  SHA-256 of the exact text that was embedded. A symbol whose
--              text is unchanged is not embedded again.
--   scale      the int8 dequantisation factor (1/||vec_int8|| for a
--              normalising model).
--   vec_int8   dim bytes, two's complement.
--   vec_bin    dim/8 bytes of sign bits, least significant first, for the
--              Hamming shortlist.
CREATE TABLE symbol_embeddings (
    symbol_id INTEGER PRIMARY KEY REFERENCES symbols(id) ON DELETE CASCADE,
    text_hash BLOB    NOT NULL CHECK (length(text_hash) = 32),
    scale     REAL    NOT NULL,
    vec_int8  BLOB    NOT NULL,
    vec_bin   BLOB    NOT NULL
);

-- Which model the vectors above came from, and when they were last brought
-- up to date: model_id, model_sha256, dim, run_id, generation, eligible,
-- embedded, capped, max_symbols. A model_id, model_sha256 or dim that differs
-- from the loaded model invalidates every vector.
CREATE TABLE semantic_meta (
    k TEXT PRIMARY KEY,
    v TEXT NOT NULL
);
