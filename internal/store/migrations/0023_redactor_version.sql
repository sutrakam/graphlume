-- 0023_redactor_version: the redaction rules a run's stored text was written
-- under (security.RedactorVersion). A run written before this column existed
-- reads 0, so the next writable open redacts its stored text again once and
-- records the current version. See internal/cli/reredact.go.
ALTER TABLE index_runs ADD COLUMN redactor_version INTEGER NOT NULL DEFAULT 0;
