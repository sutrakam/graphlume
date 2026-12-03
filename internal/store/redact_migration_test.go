package store

import (
	"context"
	"strings"
	"testing"
)

// TestRedactSymbolTextMigrationRewritesStoredRows: an index written before
// signatures were redacted on write still holds the credentials on disk; the
// upgrade rewrites them in place, without a rebuild.
func TestRedactSymbolTextMigrationRewritesStoredRows(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	step := migrationVersion(t, "redact_symbol_text")
	onlyMigrations(t, step-1)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	seedRunFileSymbols(t, db.DB)
	if _, err := db.ExecContext(ctx,
		`UPDATE symbols SET signature = 'def connect(key="AKIAIOSFODNN7EXAMPLE")',
		                    doc = 'GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE symbols SET signature = 'func B(x int) int' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatalf("upgrade to v%d: %v", latest, err)
	}

	var sig, doc, plain string
	if err := db.QueryRowContext(ctx, `SELECT signature, doc FROM symbols WHERE id = 1`).Scan(&sig, &doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sig, "AKIA") || strings.Contains(doc, "ghp_0123") {
		t.Errorf("the migration left a credential: signature=%q doc=%q", sig, doc)
	}
	if !strings.Contains(sig, "[REDACTED:") || !strings.Contains(doc, "[REDACTED:") {
		t.Errorf("redaction must be visible: signature=%q doc=%q", sig, doc)
	}
	if err := db.QueryRowContext(ctx, `SELECT signature FROM symbols WHERE id = 2`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain != "func B(x int) int" {
		t.Errorf("a clean signature changed: %q", plain)
	}
}

// migrationVersion returns the version of the embedded migration named name.
func migrationVersion(t *testing.T, name string) int {
	t.Helper()
	ms, err := LoadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Name == name {
			return m.Version
		}
	}
	t.Fatalf("no embedded migration named %q", name)
	return 0
}
