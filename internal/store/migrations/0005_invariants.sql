-- 0005_invariants: human-approved architectural invariants anchored to stable graph keys.
--
-- Invariants survive re-indexing because they anchor to canonical target_key
-- (e.g. "internal/pay/iso8583.go::PackMessage" or "internal/pay/*") rather than
-- volatile line numbers or ephemeral integer symbol IDs.
--
-- Human-gated promotion: agents can propose an invariant (status = 'pending'),
-- but only a human CLI action promotes it to 'approved' (approved_by IS NOT NULL).
-- Unapproved or stale invariants are never injected into MCP agent context.
CREATE TABLE IF NOT EXISTS invariants (
    id                  TEXT PRIMARY KEY,
    target_kind         TEXT NOT NULL CHECK (target_kind IN ('repo', 'module', 'file', 'symbol')),
    target_key          TEXT NOT NULL CHECK (target_key <> ''),
    title               TEXT NOT NULL CHECK (title <> '' AND length(title) <= 120),
    body                TEXT NOT NULL CHECK (body <> '' AND length(body) <= 500),
    severity            TEXT NOT NULL DEFAULT 'warn' CHECK (severity IN ('info', 'warn', 'block')),
    status              TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'stale')),

    -- Provenance & Anti-Injection
    proposed_by         TEXT NOT NULL CHECK (proposed_by <> ''),
    approved_by         TEXT,
    source_commit       TEXT,
    anchored_ast_hash   TEXT,

    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    approved_at         INTEGER,

    CHECK (status <> 'approved' OR (approved_by IS NOT NULL AND approved_by <> ''))
);

-- Fast lookup during MCP traversal (skeleton, callers, blast-radius)
CREATE INDEX IF NOT EXISTS idx_invariants_lookup
    ON invariants (status, target_kind, target_key)
    WHERE status = 'approved';

-- Fast staleness sweep during incremental re-indexing
CREATE INDEX IF NOT EXISTS idx_invariants_ast_hash
    ON invariants (target_key, anchored_ast_hash)
    WHERE status = 'approved' AND target_kind = 'symbol';
