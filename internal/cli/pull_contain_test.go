package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// A pulled index is content from somewhere else: every files.path in it is
// later joined onto this checkout's root by tools that read the file. A path
// that is absolute, climbs out with .., or is not in the clean form the
// indexer writes is refused before anything is installed.

var hostileStoredPaths = []string{
	"/etc/passwd",
	"../outside.go",
	"sub/../../outside.go",
	"./shop.go",
	"sub//shop.go",
	"sub/shop.go/",
	`C:/Windows/win.ini`,
	`..\outside.go`,
	`\\server\share\x.go`,
	"",
}

func setStoredPath(p string) func(db *store.DB) {
	return func(db *store.DB) {
		if _, err := db.Exec(`UPDATE files SET path = ? WHERE path = 'shop.go'`, p); err != nil {
			panic(err)
		}
	}
}

func TestIndexPullRefusesStoredPathsOutsideTheRepository(t *testing.T) {
	skipUnlessSlow(t)
	gh := installFakeGH(t)
	root := indexedRepo(t)
	sha := headOf(t, root)

	for _, bad := range hostileStoredPaths {
		t.Run(bad, func(t *testing.T) {
			dir := exportTo(t, root)
			resign(t, dir, setStoredPath(bad))
			gh.serve(t, sha, 7, zipOfExport(t, dir), false)

			other := cloneOf(t, root)
			for _, a := range []string{"init", "index"} {
				if out, err := run(t, other, a); err != nil {
					t.Fatalf("%s: %v\n%s", a, err, out)
				}
			}
			dbPath := filepath.Join(other, IndexDir, IndexFile)
			before, err := os.ReadFile(dbPath)
			must(t, err)

			out, err := run(t, other, "index", "pull", "--repo", "acme/shop", "--force")
			if err == nil || !strings.Contains(err.Error(), "files.path") {
				t.Fatalf("a stored path %q was not refused: %v\n%s", bad, err, out)
			}
			after, err := os.ReadFile(dbPath)
			must(t, err)
			if !bytes.Equal(before, after) {
				t.Error("a refused pull changed the current index")
			}
			if fileExists(dbPath + ".bak") {
				t.Error("a refused pull left a backup behind")
			}
		})
	}
}

// snapshotOf repacks a snapshot after mutate has changed its database, with
// the manifest and checksum made to match: the attack is in the database.
func snapshotOf(t *testing.T, root string, mutate func(db *store.DB)) string {
	t.Helper()
	dir, _ := unpackSnapshot(t, packTo(t, root))
	resign(t, dir, mutate)
	db, err := os.ReadFile(filepath.Join(dir, indexArtifactDB))
	must(t, err)
	mf, err := os.ReadFile(filepath.Join(dir, indexArtifactMani))
	must(t, err)
	return writeArchive(t, tarGz(t, map[string][]byte{indexArtifactDB: db, indexArtifactMani: mf},
		indexArtifactDB, indexArtifactMani))
}

func TestSnapshotPullRefusesStoredPathsOutsideTheRepository(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	for _, bad := range []string{"../outside.go", "/etc/passwd", "./shop.go"} {
		t.Run(bad, func(t *testing.T) {
			snap := snapshotOf(t, root, setStoredPath(bad))
			dbPath := filepath.Join(root, IndexDir, IndexFile)
			before := sha256Of(t, dbPath)
			out, err := run(t, root, "snapshot", "pull", "--force", "--from", snap)
			if err == nil || !strings.Contains(err.Error(), "files.path") {
				t.Fatalf("a stored path %q was not refused: %v\n%s", bad, err, out)
			}
			if after := sha256Of(t, dbPath); after != before {
				t.Error("a refused snapshot changed the current index")
			}
		})
	}
}

// Symbol signatures and doc comments are redacted on every local write. An
// index built elsewhere (an older graphlume, a modified CI job, a hand-edited
// database) is not trusted to have done the same: pull redacts it again
// before it is installed.
const (
	pulledSecretSig = `func Save(key string = "AKIAIOSFODNN7EXAMPLE") int`
	pulledSecretDoc = "Save uses GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
)

func plantSymbolSecret(db *store.DB) {
	if _, err := db.Exec(`UPDATE symbols SET signature = ?, doc = ? WHERE name = 'Save'`, pulledSecretSig, pulledSecretDoc); err != nil {
		panic(err)
	}
}

func assertNoSymbolSecret(t *testing.T, dbPath string) {
	t.Helper()
	db, err := openReadOnly(context.Background(), dbPath)
	must(t, err)
	defer func() { _ = db.Close() }()
	var sig, doc string
	must(t, db.QueryRow(`SELECT COALESCE(signature, ''), COALESCE(doc, '') FROM symbols WHERE name = 'Save'`).Scan(&sig, &doc))
	for _, s := range []string{sig, doc} {
		if strings.Contains(s, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(s, "ghp_0123456789") {
			t.Errorf("the installed index serves an unredacted credential: %q", s)
		}
	}
	if !strings.Contains(sig, "func Save(") {
		t.Errorf("redaction must keep the signature readable, got %q", sig)
	}
}

func TestIndexPullRedactsStoredSymbolText(t *testing.T) {
	skipUnlessSlow(t)
	gh := installFakeGH(t)
	root := indexedRepo(t)
	sha := headOf(t, root)
	dir := exportTo(t, root)
	resign(t, dir, plantSymbolSecret)
	gh.serve(t, sha, 7, zipOfExport(t, dir), false)

	other := cloneOf(t, root)
	if out, err := run(t, other, "index", "pull", "--repo", "acme/shop"); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	dbPath := filepath.Join(other, IndexDir, IndexFile)
	assertNoSymbolSecret(t, dbPath)
	if out, err := run(t, other, "doctor", "--verify-index"); err != nil {
		t.Errorf("doctor --verify-index on the redacted index: %v\n%s", err, out)
	}
}

func TestSnapshotPullRedactsStoredSymbolText(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	snap := snapshotOf(t, root, plantSymbolSecret)
	clone := cloneOf(t, root)
	if out, err := run(t, clone, "snapshot", "pull", "--from", snap); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	assertNoSymbolSecret(t, filepath.Join(clone, IndexDir, IndexFile))
}
