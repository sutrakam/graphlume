package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/store"
)

// asMachine points the machine key and the legacy list at dir for the rest
// of the test: a different dir is a different machine.
func asMachine(t *testing.T, dir string) {
	t.Helper()
	prev := indexTrustDir
	indexTrustDir = func() string { return dir }
	t.Cleanup(func() { indexTrustDir = prev })
}

// forgeSymbol renames Save to name in the index at root, as a hostile
// repository's index would hold whatever it likes.
func forgeSymbol(t *testing.T, root, name string) {
	t.Helper()
	db, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Writer().Exec(`UPDATE symbols SET name = ? WHERE name = 'Save'`, name); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
}

func stampOf(t *testing.T, dbPath string, key []byte) store.StampState {
	t.Helper()
	db, err := store.Open(context.Background(), store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st, err := store.ReadStamp(context.Background(), db.DB, key)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// hostileClone is a clone of a repository that commits an index built on
// another machine, with a symbol renamed to ForgedName.
func hostileClone(t *testing.T) string {
	t.Helper()
	skipWithoutGitOrSh(t)
	other := t.TempDir()
	prev := indexTrustDir
	indexTrustDir = func() string { return other }
	src := indexedRepo(t)
	forgeSymbol(t, src, "ForgedName")
	gitRun(t, src, "add", "-f", IndexDir+"/"+IndexFile)
	gitRun(t, src, "commit", "-q", "-m", "commit the index")
	indexTrustDir = prev
	return cloneOf(t, src)
}

// TestCommittedIndexIsNotServed is the auditor's case: a repository commits
// its own .graphlume/index.db. After a clone, read commands served its rows
// and init said "already set up".
func TestCommittedIndexIsNotServed(t *testing.T) {
	asMachine(t, t.TempDir())
	clone := hostileClone(t)

	for _, args := range [][]string{{"search", "ForgedName"}, {"symbol", "ForgedName"}} {
		out, err := run(t, clone, args...)
		if err == nil {
			t.Fatalf("%v served the committed index:\n%s", args, out)
		}
		if !strings.Contains(err.Error(), "not built on this machine") || !strings.Contains(err.Error(), "git tracks it") {
			t.Errorf("%v = %v; want the committed index named as the reason", args, err)
		}
	}
	// The MCP server and the portal open the index through openAgentServer.
	g := testGlobal(t, clone)
	// A one-off command skips the full integrity check, never this one.
	for _, oneShot := range []bool{false, true} {
		if _, stop, err := openAgentServer(context.Background(), g, agentServerOptions{OneShot: oneShot}); err == nil {
			stop()
			t.Fatalf("the agent server (one-shot %v) opened the committed index", oneShot)
		} else if !strings.Contains(err.Error(), "not built on this machine") {
			t.Errorf("openAgentServer (one-shot %v) = %v", oneShot, err)
		}
	}

	// A committed .graphlume/ is refused outright (card 1.1): init names the
	// git rm fix rather than setting the index aside and rebuilding it.
	out, err := run(t, clone, "init")
	if err == nil || !strings.Contains(err.Error(), "is committed to this repository") ||
		!strings.Contains(err.Error(), "git rm -r --cached") {
		t.Fatalf("init on a committed index = %v; want the committed .graphlume refused\n%s", err, out)
	}
	if strings.Contains(out, "already set up") {
		t.Fatalf("init on a committed index said:\n%s", out)
	}
	// Once the user takes it out of git, the file left on disk is still one
	// this machine did not build: the rebuild sets it aside.
	gitRun(t, clone, "rm", "-r", "-q", "--cached", IndexDir)
	gitRun(t, clone, "commit", "-q", "-m", "stop committing the index")
	if out, err := run(t, clone, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if out, _ := run(t, clone, "search", "ForgedName"); strings.Contains(out, "shop.go") {
		t.Fatalf("a forged row survived the rebuild:\n%s", out)
	}
	if out, err := run(t, clone, "search", "Save"); err != nil || !strings.Contains(out, "shop.go") {
		t.Fatalf("the rebuilt index does not answer: %v\n%s", err, out)
	}
}

// TestIncrementalIndexDoesNotKeepForeignRows: 'graphlume index' on an index
// built elsewhere (not committed, so only the stamp tells) sets it aside and
// builds from the source.
func TestIncrementalIndexDoesNotKeepForeignRows(t *testing.T) {
	skipWithoutGitOrSh(t)
	other, here := t.TempDir(), t.TempDir()
	asMachine(t, other)
	root := indexedRepo(t)
	forgeSymbol(t, root, "ForgedName")
	asMachine(t, here)

	if _, err := run(t, root, "search", "Save"); err == nil || !strings.Contains(err.Error(), "no stamp") &&
		!strings.Contains(err.Error(), "not made with this machine's key") {
		t.Fatalf("search on another machine's index = %v; want it refused", err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	out, err := run(t, root, "search", "ForgedName")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "shop.go") {
		t.Fatalf("the incremental index kept a foreign row:\n%s", out)
	}
	matches, _ := filepath.Glob(filepath.Join(root, IndexDir, IndexFile+".untrusted-*"))
	if len(matches) == 0 {
		t.Fatal("the foreign index was not kept aside")
	}
}

// TestEarlierLocalIndexIsCheckedOnceNotRebuilt: an index an earlier
// GraphLume built on this machine (registered, no stamp) is checked once with
// the snapshot checks and stamped; the user does not re-index.
func TestEarlierLocalIndexIsCheckedOnceNotRebuilt(t *testing.T) {
	skipWithoutGitOrSh(t)
	built := t.TempDir()
	asMachine(t, built)
	root := indexedRepo(t)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	// As v1.0.0 left it: no stamp.
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearStamp(context.Background(), db.DB); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// The machine before this version: a registry naming the index, no key.
	home := t.TempDir()
	state := filepath.Join(home, ".graphlume")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	reg := multirepo.GlobalRegistry{SchemaVersion: 1, Projects: []multirepo.ProjectEntry{
		{ID: "shop", RootPath: root, DBPath: dbPath, Mode: "single_repo", SchemaVersion: 1},
		{ID: "portal-found", RootPath: "/elsewhere", DBPath: "/elsewhere/.graphlume/index.db", SchemaVersion: 0},
	}}
	b, _ := json.Marshal(reg)
	if err := os.WriteFile(filepath.Join(state, "registry.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	asMachine(t, state)

	out, err := run(t, root, "search", "Save")
	if err != nil || !strings.Contains(out, "shop.go") {
		t.Fatalf("search on this machine's earlier index: %v\n%s", err, out)
	}
	key, err := machineIndexKey()
	if err != nil {
		t.Fatal(err)
	}
	if st := stampOf(t, dbPath, key); st != store.StampValid {
		t.Fatalf("after its check the index is %v; want stamped", st)
	}
	if l := readLegacyIndexes(state); len(l.Indexes) != 0 {
		t.Fatalf("the legacy list still holds %v", l.Indexes)
	}
}

// TestEarlierIndexFailingItsCheckIsRefused: a registered, unstamped index
// whose content fails the snapshot checks (a path out of the repository) is
// not read.
func TestEarlierIndexFailingItsCheckIsRefused(t *testing.T) {
	skipWithoutGitOrSh(t)
	asMachine(t, t.TempDir())
	root := indexedRepo(t)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	must(t, store.ClearStamp(context.Background(), db.DB))
	if _, err := db.Writer().Exec(`UPDATE files SET path = '../../etc/passwd' WHERE path = 'shop.go'`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	state := t.TempDir()
	asMachine(t, state)
	if _, err := machineIndexKey(); err != nil {
		t.Fatal(err)
	}
	// Written after the key, so this list is the one in force.
	must(t, writeLegacyIndexes(state, legacyIndexList{Indexes: []string{multirepo.CanonicalPath(dbPath)}}))
	_, err = run(t, root, "search", "Save")
	if err == nil || !strings.Contains(err.Error(), "failed the checks") {
		t.Fatalf("search = %v; want the failed check named", err)
	}
}

// TestExportDropsTheStamp: a copy that leaves the machine carries no stamp.
func TestExportDropsTheStamp(t *testing.T) {
	skipWithoutGitOrSh(t)
	asMachine(t, t.TempDir())
	root := indexedRepo(t)
	key, err := machineIndexKey()
	if err != nil {
		t.Fatal(err)
	}
	if st := stampOf(t, filepath.Join(root, IndexDir, IndexFile), key); st != store.StampValid {
		t.Fatalf("a freshly built index is %v", st)
	}
	dir := exportTo(t, root)
	if st := stampOf(t, filepath.Join(dir, indexArtifactDB), key); st != store.StampMissing {
		t.Fatalf("the exported index carries a stamp (%v)", st)
	}
}

// CLI end-to-end S1: with the machine key replaced, every reader refused the
// index, while status printed READY with its counts.
func TestStatusReportsAnIndexReadersRefuse(t *testing.T) {
	skipWithoutGitOrSh(t)
	asMachine(t, t.TempDir())
	root := indexedRepo(t)
	asMachine(t, t.TempDir()) // another machine's key
	if _, err := run(t, root, "symbol", "Save"); err == nil || !strings.Contains(err.Error(), "not built on this machine") {
		t.Fatalf("symbol on another machine's index = %v; the case needs readers to refuse it", err)
	}
	out, err := run(t, root, "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if strings.Contains(out, "READY") || !strings.Contains(out, "UNTRUSTED") || !strings.Contains(out, "not built on this machine") {
		t.Errorf("status does not say readers refuse the index:\n%s", out)
	}
	if _, err := run(t, root, "status", "--fail-if-stale"); err == nil {
		t.Error("status --fail-if-stale passed an index every reader refuses")
	}
}
