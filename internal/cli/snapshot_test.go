package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/dx"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func packTo(t *testing.T, root string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "snap.tar.gz")
	if o, err := run(t, root, "snapshot", "pack", "--out", out); err != nil {
		t.Fatalf("pack: %v\n%s", err, o)
	}
	return out
}

func sha256Of(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "absent"
		}
		t.Fatal(err)
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// writeArchive writes data as a snapshot with a matching checksum file, so the
// checksum passes and what follows is what is tested.
func writeArchive(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hostile.tar.gz")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(data)
	if err := os.WriteFile(p+dx.ChecksumSuffix, []byte(hex.EncodeToString(s[:])+"  hostile.tar.gz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func tarGz(t *testing.T, files map[string][]byte, order ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range order {
		data := files[name]
		must(t, tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(data))}))
		_, err := tw.Write(data)
		must(t, err)
	}
	must(t, tw.Close())
	must(t, gz.Close())
	return buf.Bytes()
}

// unpackSnapshot extracts a snapshot for inspection.
func unpackSnapshot(t *testing.T, archive string) (dir string, files map[string][]byte) {
	t.Helper()
	f, err := os.Open(archive)
	must(t, err)
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	must(t, err)
	tr := tar.NewReader(gz)
	files = map[string][]byte{}
	dir = t.TempDir()
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		must(t, err)
		b, err := io.ReadAll(tr)
		must(t, err)
		files[h.Name] = b
		must(t, os.WriteFile(filepath.Join(dir, filepath.Base(h.Name)), b, 0o600))
	}
	return dir, files
}

// liveWriter opens the project's index for writing, the way a running `serve`
// or `watch` would, and commits a row that stays in the -wal file: automatic
// checkpoints are off and the connection is kept open.
func liveWriter(t *testing.T, root string) *store.DB {
	t.Helper()
	rw, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	must(t, err)
	t.Cleanup(func() { _ = rw.Close() })
	rw.SetMaxOpenConns(1)
	_, err = rw.Exec(`PRAGMA wal_autocheckpoint=0`)
	must(t, err)
	_, err = rw.Exec(`INSERT INTO index_runs (status, committed, started_unix) VALUES ('failed', 0, 7000007)`)
	must(t, err)
	if fi, err := os.Stat(filepath.Join(root, IndexDir, IndexFile+"-wal")); err != nil || fi.Size() == 0 {
		t.Fatalf("precondition: the committed row should sit in a non-empty -wal file (%v)", err)
	}
	return rw
}

// TestSnapshotPackCapturesCommittedWALFrames is the regression for pack
// copying index.db raw: a transaction committed to the -wal file and not yet
// checkpointed was missing from the snapshot.
func TestSnapshotPackCapturesCommittedWALFrames(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	liveWriter(t, root)

	out := packTo(t, root)
	dir, files := unpackSnapshot(t, out)
	if len(files) != 2 || files["index.db"] == nil || files["manifest.json"] == nil {
		t.Fatalf("a snapshot holds exactly index.db and manifest.json, got %d entries", len(files))
	}
	db, err := openReadOnly(context.Background(), filepath.Join(dir, "index.db"))
	must(t, err)
	defer func() { _ = db.Close() }()
	var n int
	must(t, db.QueryRow(`SELECT count(*) FROM index_runs WHERE started_unix = 7000007`).Scan(&n))
	if n != 1 {
		t.Errorf("the snapshot lost a committed transaction still in the -wal file (found %d rows)", n)
	}

	m := readManifest(t, dir)
	if m.Commit != headOf(t, root) {
		t.Errorf("manifest commit = %q, want HEAD %q", m.Commit, headOf(t, root))
	}
	latest, err := store.LatestVersion()
	must(t, err)
	if m.SchemaVersion != latest {
		t.Errorf("manifest schema = %d, want %d", m.SchemaVersion, latest)
	}
	if got, err := dx.ReadChecksumFile(out + dx.ChecksumSuffix); err != nil || got != sha256Of(t, out) {
		t.Errorf("the checksum file does not match the archive (%q, %v)", got, err)
	}
	for _, p := range []string{out, out + dx.ChecksumSuffix} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s should be readable by the user only (%v)", filepath.Base(p), err)
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(root, IndexDir, ".snapshot-*")); len(leftovers) > 0 {
		t.Errorf("pack left staging files behind: %v", leftovers)
	}
}

// TestSnapshotPackReleasesTheIndexLockBeforeCompressing: the lock is needed
// only while VACUUM INTO takes the consistent copy. It was held through the
// gzip of that copy too (an index.db can be gigabytes), so watch, the hooks
// and the server's writers waited and then skipped their passes.
func TestSnapshotPackReleasesTheIndexLockBeforeCompressing(t *testing.T) {
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	dbPath := filepath.Join(root, IndexDir, IndexFile)

	oldWait, oldPack := indexLockWait, packArchive
	indexLockWait = 100 * time.Millisecond
	defer func() { indexLockWait, packArchive = oldWait, oldPack }()
	called := false
	var lockErr error
	packArchive = func(dir string, names []string, out string) (string, error) {
		called = true
		unlock, err := lockIndex(context.Background(), dbPath)
		if err == nil {
			unlock()
		}
		lockErr = err
		return oldPack(dir, names, out)
	}
	out := packTo(t, root)
	if !called {
		t.Fatal("pack never compressed the archive")
	}
	if lockErr != nil {
		t.Fatalf("another writer could not take the index lock while pack compressed: %v", lockErr)
	}
	if _, files := unpackSnapshot(t, out); len(files) != 2 {
		t.Fatalf("snapshot holds %d entries, want index.db and manifest.json", len(files))
	}
}

// TestSnapshotPullNeverTouchesALiveWALIndex is the regression for pull
// renaming over a live index: it left the old -wal and -shm beside the new
// file, took a lock no writer uses, unpacked without a size cap and treated the
// checksum as optional. Every refused pull here must leave the live database
// and its -wal byte for byte as they were, with a writer still connected.
func TestSnapshotPullNeverTouchesALiveWALIndex(t *testing.T) {
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	good := packTo(t, root)
	_, files := unpackSnapshot(t, good)

	rw := liveWriter(t, root)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	before := map[string]string{}
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		before[p] = sha256Of(t, p)
	}

	noSum := filepath.Join(t.TempDir(), "nosum.tar.gz")
	b, err := os.ReadFile(good)
	must(t, err)
	must(t, os.WriteFile(noSum, b, 0o600))

	corrupt := append([]byte(nil), b...)
	for i := len(corrupt) / 3; i < len(corrupt)/3+64 && i < len(corrupt); i++ {
		corrupt[i] ^= 0xff
	}

	badDB := append([]byte(nil), files["index.db"]...)
	copy(badDB[:16], "Not SQLite form\x00")

	cases := map[string][]string{
		"checksum mismatch": {"--from", good, "--sha", strings.Repeat("0", 64)},
		"no checksum":       {"--from", noSum},
		"corrupt archive":   {"--from", writeArchive(t, corrupt)},
		"path traversal": {"--from", writeArchive(t, tarGz(t, map[string][]byte{
			"../index.db": files["index.db"], "manifest.json": files["manifest.json"],
		}, "../index.db", "manifest.json"))},
		"extra entry": {"--from", writeArchive(t, tarGz(t, map[string][]byte{
			"index.db": files["index.db"], "manifest.json": files["manifest.json"], "index.db-wal": []byte("x"),
		}, "index.db", "manifest.json", "index.db-wal"))},
		"database not matching its manifest": {"--from", writeArchive(t, tarGz(t, map[string][]byte{
			"index.db": badDB, "manifest.json": files["manifest.json"],
		}, "index.db", "manifest.json"))},
	}
	check := func(name string) {
		t.Helper()
		for p, want := range before {
			if got := sha256Of(t, p); got != want {
				t.Errorf("%s: %s changed", name, filepath.Base(p))
			}
		}
		var n int
		if err := rw.QueryRow(`SELECT count(*) FROM index_runs WHERE started_unix = 7000007`).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: the live writer lost its committed row (%d, %v)", name, n, err)
		}
		for _, pattern := range []string{".snapshot-*", IndexFile + ".bak"} {
			if left, _ := filepath.Glob(filepath.Join(root, IndexDir, pattern)); len(left) > 0 {
				t.Errorf("%s: left %v behind", name, left)
			}
		}
	}
	for name, args := range cases {
		out, err := run(t, root, append([]string{"snapshot", "pull", "--force"}, args...)...)
		if err == nil {
			t.Errorf("%s: pull succeeded:\n%s", name, out)
		}
		check(name)
	}

	// A gzip bomb: a database that decompresses past the cap is refused on
	// the bytes read, whatever its header claims.
	t.Run("decompression cap", func(t *testing.T) {
		old := maxArtifactDBBytes
		maxArtifactDBBytes = 4096
		defer func() { maxArtifactDBBytes = old }()
		out, err := run(t, root, "snapshot", "pull", "--force", "--from", good)
		if err == nil || !strings.Contains(err.Error(), "cap") {
			t.Errorf("an archive past the decompression cap was not refused on size: %v\n%s", err, out)
		}
		check("decompression cap")
	})

	// Another writer holds the store's own index lock: pull waits for it,
	// then gives up, and installs nothing.
	t.Run("index lock held", func(t *testing.T) {
		oldWait := indexLockWait
		indexLockWait = 100 * time.Millisecond
		defer func() { indexLockWait = oldWait }()
		unlock, err := lockIndex(context.Background(), dbPath)
		must(t, err)
		defer unlock()
		out, err := run(t, root, "snapshot", "pull", "--force", "--from", good)
		if err == nil || !strings.Contains(err.Error(), "another index is running") {
			t.Errorf("pull did not respect the index lock: %v\n%s", err, out)
		}
		check("index lock held")
	})
}

// TestSnapshotPullInstallsAVerifiedSnapshot: the happy path. An existing index
// is kept unless --force; a pulled snapshot replaces it whole, with no -wal
// from the old one paired with the new file.
func TestSnapshotPullInstallsAVerifiedSnapshot(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	snap := packTo(t, root)

	if out, err := run(t, root, "snapshot", "pull", "--from", snap); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("pull replaced an existing index without --force: %v\n%s", err, out)
	}
	if out, err := run(t, root, "snapshot", "pull"); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("pull without --from should say it is required: %v\n%s", err, out)
	}

	// A different checkout of the same commit, with no index yet.
	clone := cloneOf(t, root)
	out, err := run(t, clone, "snapshot", "pull", "--from", snap)
	if err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Installed the snapshot") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if out, err := run(t, clone, "symbol", "Save"); err != nil || !strings.Contains(out, "Save") {
		t.Errorf("the installed index does not answer: %v\n%s", err, out)
	}

	// --force over an index that a writer has left a -wal beside.
	rw := liveWriter(t, clone)
	_ = rw.Close()
	if out, err := run(t, clone, "snapshot", "pull", "--force", "--from", snap); err != nil {
		t.Fatalf("pull --force: %v\n%s", err, out)
	}
	db, err := openReadOnly(context.Background(), filepath.Join(clone, IndexDir, IndexFile))
	must(t, err)
	defer func() { _ = db.Close() }()
	var n int
	must(t, db.QueryRow(`SELECT count(*) FROM index_runs WHERE started_unix = 7000007`).Scan(&n))
	if n != 0 {
		t.Errorf("the old index's -wal was replayed into the pulled one (%d rows)", n)
	}
}

func TestSnapshotPullRecordsPulledUnverified(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	snap := packTo(t, root)
	if out, err := run(t, root, "snapshot", "pull", "--force", "--from", snap); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	rec, ok := proofsource.Load(filepath.Join(root, IndexDir))
	if !ok || rec.Origin != proofsource.OriginSnapshot || !strings.Contains(rec.Label(), "pulled, unverified") {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
}
