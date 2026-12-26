package cli

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/sutrakam/graphlume/internal/registry"
)

// secretsReport is what `doctor --secrets` found: the files whose stored text
// the current redaction rules would still change. It names paths, never the
// text.
type secretsReport struct {
	Files []string `json:"files"`
	Fixed bool     `json:"fixed"`
}

// auditStoredSecrets rescans the text the index serves with the current
// redaction rules. The incremental pass skips files whose content hash is
// unchanged, so a detector added after a file was indexed never reaches it;
// this does. With fix, the stored text is redacted in place (writable open);
// without it the index is only read.
func auditStoredSecrets(ctx context.Context, g *Global, fix bool) (secretsReport, error) {
	dbPath := g.DBPath()
	if !fix {
		db, err := openReadOnly(ctx, dbPath)
		if err != nil {
			return secretsReport{}, fmt.Errorf("open index: %w", err)
		}
		defer func() { _ = db.Close() }()
		return scanStoredSecrets(ctx, registry.New(db))
	}
	db, err := openWritable(ctx, g, dbPath)
	if err != nil {
		return secretsReport{}, err
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	rep, err := scanStoredSecrets(ctx, reg)
	if err != nil {
		return rep, err
	}
	// reRedactIfStale also redacts symbol signatures and docs and records the
	// rules' version; what it leaves (an index already at the current
	// version) is rewritten from the scan.
	if _, err := reRedactIfStale(ctx, db); err != nil {
		return rep, err
	}
	changes, err := reg.StoredFileTextChanges(ctx, redactStoredFileText)
	if err != nil {
		return rep, fmt.Errorf("rescan stored text: %w", err)
	}
	if err := reg.RewriteStoredFileText(ctx, changes); err != nil {
		return rep, fmt.Errorf("redact stored text: %w", err)
	}
	// The rewrite recorded that the old text is still in the file; this drops
	// it, and the next writable open does if it cannot be done now.
	if _, err := reRedactIfStale(ctx, db); err != nil {
		return rep, err
	}
	rep.Fixed = true
	return rep, nil
}

func scanStoredSecrets(ctx context.Context, reg *registry.Registry) (secretsReport, error) {
	changes, err := reg.StoredFileTextChanges(ctx, redactStoredFileText)
	if err != nil {
		return secretsReport{}, fmt.Errorf("rescan stored text: %w", err)
	}
	rep := secretsReport{Files: make([]string, 0, len(changes))}
	for _, c := range changes {
		rep.Files = append(rep.Files, c.Path)
	}
	sort.Strings(rep.Files)
	return rep, nil
}

func writeSecretsReport(out io.Writer, r secretsReport) {
	switch {
	case len(r.Files) == 0:
		_, _ = fmt.Fprintln(out, "No stored text holds anything the current redaction rules would redact.")
	case r.Fixed:
		_, _ = fmt.Fprintf(out, "Redacted the stored text of %d file(s) under the current rules:\n", len(r.Files))
	default:
		_, _ = fmt.Fprintf(out, "%d file(s) hold stored text the current redaction rules would redact (run with --fix to redact it):\n", len(r.Files))
	}
	for _, f := range r.Files {
		_, _ = fmt.Fprintf(out, "  %s\n", f)
	}
}
