package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// openTestIndex opens a fresh, fully migrated index in a temp directory.
func openTestIndex(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
		t.Fatal(err)
	}
	return db
}

// bumpSchemaVersionForTest records a migration this build does not know,
// which is what another graphlume migrating the index leaves behind.
func bumpSchemaVersionForTest(t *testing.T, db *store.DB, version int) {
	t.Helper()
	if _, err := db.Writer().Exec(
		`INSERT INTO schema_migrations (version, name, checksum, applied_unix) VALUES (?, 'from_another_build', 'x', 0)`,
		version); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaGuardNoticesMigration(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	db := openTestIndex(t)
	g, err := newSchemaGuard(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.check(ctx, db.DB); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	bumpSchemaVersionForTest(t, db, g.want+1)
	var newer *store.ErrSchemaNewer
	if err := g.check(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("want ErrSchemaNewer, got %v", err)
	}
}

func TestSchemaGuardNoticesOlderRebuild(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	db := openTestIndex(t)
	g, err := newSchemaGuard(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().Exec(`DELETE FROM schema_migrations WHERE version = ?`, g.want); err != nil {
		t.Fatal(err)
	}
	var outdated *store.ErrSchemaOutdated
	if err := g.check(ctx, db.DB); !errors.As(err, &outdated) {
		t.Fatalf("want ErrSchemaOutdated, got %v", err)
	}
}

// A watcher whose index is migrated by another graphlume stops with a
// message naming the change, and applies no edit to the migrated index.
func TestWatchStopsWhenSchemaMovesUnderIt(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &lockedBuffer{}
	cmd := NewRoot()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", root, "watch", "--debounce", "20ms"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()

	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(out.String(), "Watching ") {
		if time.Now().After(deadline) {
			t.Fatalf("watch did not start; output:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	dbPath := filepath.Join(root, ".graphlume", "index.db")
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	bumpSchemaVersionForTest(t, db, latest+1)

	target := filepath.Join(root, "svc", "unrelated.go")
	f, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // test fixture inside t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\nfunc SavedAfterMigration() {}\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "index format changed") {
			t.Fatalf("watch should stop with 'index format changed', got %v\n%s", err, out.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("watch kept running after the index was migrated under it:\n%s", out.String())
	}

	var n int
	if err := db.DB.QueryRow(`SELECT count(*) FROM symbols WHERE name = 'SavedAfterMigration'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("the watcher wrote %d symbol(s) into an index another graphlume migrated", n)
	}
}

func TestSchemaNewerFixNeverSuggestsForce(t *testing.T) {
	parallelTest(t)
	e := &store.ErrSchemaNewer{Found: 9, Latest: 8}
	for _, s := range []string{e.Fix(), e.Error()} {
		if strings.Contains(s, "--force") {
			t.Fatalf("must not suggest deleting a newer index: %q", s)
		}
	}
}
