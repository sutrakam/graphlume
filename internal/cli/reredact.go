package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// reRedactIfStale redacts the committed run's stored text again when it was
// written under older redaction rules than this build's
// (security.RedactorVersion), and records the current version so it happens
// once. An incremental pass skips files whose content hash is unchanged, so
// without this a new detector would never reach text already in the index.
//
// It is called on the writable open of `index`, `watch` and `serve` (its
// watcher and its edit refresher). A read-only open never rewrites. An index
// with no committed run, or one already current, costs one read.
func reRedactIfStale(ctx context.Context, db *store.DB) (rewritten int, err error) {
	reg := registry.New(db)
	v, err := reg.CommittedRedactorVersion(ctx)
	if errors.Is(err, registry.ErrNoCommittedRun) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if v >= security.RedactorVersion {
		return 0, nil
	}
	n, err := reg.RewriteStoredText(ctx, redactStoredFileText, security.RedactorVersion)
	if err != nil {
		return 0, fmt.Errorf("redact the index under the current rules: %w", err)
	}
	return n, nil
}

// reRedactOnOpen is reRedactIfStale for a command's writable open: a rewrite
// is logged, a failure is returned.
func reRedactOnOpen(ctx context.Context, g *Global, db *store.DB) error {
	n, err := reRedactIfStale(ctx, db)
	if err != nil {
		return err
	}
	if n > 0 {
		g.Log().Info("redacted stored text again under the current rules", "files", n, "redactor_version", security.RedactorVersion)
	}
	return nil
}
