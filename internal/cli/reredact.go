package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/tee"
)

// reRedactIfStale redacts the committed run's stored text again when it was
// written under older redaction rules than this build's
// (security.RedactorVersion), and records the current version so it happens
// once. An incremental pass skips files whose content hash is unchanged, so
// without this a new detector would never reach text already in the index.
//
// Rewriting a row does not remove what it held: the old text stays on pages
// SQLite marks free, in full-text segments that only hide the deleted rows,
// and in the write-ahead log. So a rewrite that changed anything is followed
// by dropReplacedText, and the version is recorded once that is done. When it
// cannot be done now (errTextLeftBehind) the index is redacted all the same,
// and the next writable open tries again.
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
	if v, err = reg.CommittedRedactorVersion(ctx); err != nil || v >= 0 {
		return n, err
	}
	if err := dropReplacedText(ctx, db); err != nil {
		return n, errTextLeftBehind{err}
	}
	return n, reg.ConfirmRedactorVersion(ctx, security.RedactorVersion)
}

// errTextLeftBehind says the index is redacted and its file still holds some
// of the text that was replaced.
type errTextLeftBehind struct{ cause error }

func (e errTextLeftBehind) Error() string {
	return "the index is redacted, but its file still holds text that was replaced: " + e.cause.Error()
}
func (e errTextLeftBehind) Unwrap() error { return e.cause }

// dropReplacedText writes the full-text indexes and then the whole database
// anew, and empties the write-ahead log, so that no byte of a deleted or
// replaced row is left in the index's files. It needs the disk space of one
// copy of the index, for as long as it runs.
func dropReplacedText(ctx context.Context, db *store.DB) error {
	if db.Path() == "" {
		return nil
	}
	if err := checkCompactSpace(db.Path()); err != nil {
		return err
	}
	if err := registry.New(db).OptimizeFTS(ctx); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("rewrite the index: %w", err)
	}
	mode, err := store.CheckpointWAL(ctx, db)
	if err != nil {
		return err
	}
	if mode != "truncate" {
		return errors.New("another process is reading the index, so its write-ahead log could not be emptied")
	}
	return nil
}

// reRedactOnOpen is reRedactIfStale for a command's writable open: a rewrite
// is logged, a failure is returned. The outputs kept under .graphlume/tee are
// redacted again with the index, before its version says it is done: they were
// written under the same rules.
func reRedactOnOpen(ctx context.Context, g *Global, db *store.DB) error {
	v, err := registry.New(db).CommittedRedactorVersion(ctx)
	if err == nil && v < security.RedactorVersion {
		// A log that cannot be rewritten is refused when it is asked for.
		if err := tee.RedactAgain(g.Config().RepoRoot); err != nil {
			g.Log().Warn("could not redact the kept command outputs again", "error", err)
		}
	}
	n, err := reRedactIfStale(ctx, db)
	if left := (errTextLeftBehind{}); errors.As(err, &left) {
		g.Log().Warn(left.Error()+"; the next 'graphlume index' tries again", "files", n)
		return nil
	}
	if err != nil {
		return err
	}
	if n > 0 {
		g.Log().Info("redacted stored text again under the current rules", "files", n, "redactor_version", security.RedactorVersion)
	}
	return nil
}
