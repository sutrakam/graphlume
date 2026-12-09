package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// leakOutside writes a Go file defining LeakedSecretFn outside root and links
// leak.go in root to it, as a repository can commit such a link.
func leakOutside(t *testing.T, root string) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package edit\n\nfunc LeakedSecretFn() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "leak.go")); err != nil {
		t.Fatal(err)
	}
}

// A full index refuses a link out of the root; the incremental update that
// hooks, watch and auto-index run must refuse the same link, or a file outside
// the repository becomes searchable.
func TestIncrementalIndexNeverReadsThroughASymlinkOutOfTheRoot(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/edit\n\ngo 1.22\n",
		"a.go":   "package edit\n\nfunc Alpha() int { return 1 }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	leakOutside(t, root)
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}

	if out, _ := run(t, root, "symbol", "Alpha"); !strings.Contains(out, "a.go") {
		t.Fatalf("symbol finds nothing after the update, so the next check proves nothing:\n%s", out)
	}
	if out, _ := run(t, root, "symbol", "LeakedSecretFn"); strings.Contains(out, "leak.go") {
		t.Errorf("a definition outside the root was indexed through leak.go:\n%s", out)
	}
}

// The server's edit check re-indexes what changed before answering. A link
// out of the root that appears between two questions must not be read.
func TestEditCheckNeverReadsThroughASymlinkOutOfTheRoot(t *testing.T) {
	parallelTest(t)
	root, inv := editSession(t, true)
	leakOutside(t, root)
	time.Sleep(checkFloor + 100*time.Millisecond)

	res, p := ask(t, inv, "symbol", `{"name":"LeakedSecretFn"}`)
	if len(p.Items) != 0 {
		t.Errorf("the edit check indexed a definition outside the root through leak.go:\n%s", res.Text)
	}
	if len(p.Provenance.RefreshedFiles) != 1 || p.Provenance.RefreshedFiles[0] != "leak.go" {
		t.Errorf("refreshed_files = %v, want [leak.go]: the link was not checked, so the answer proves nothing", p.Provenance.RefreshedFiles)
	}
}

// `watch` re-indexes the paths it sees change. A link out of the root saved
// while watching must not be read.
func TestWatchNeverReadsThroughASymlinkOutOfTheRoot(t *testing.T) {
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
			t.Fatalf("watch did not start within 60 s:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The link first, then a file whose arrival in the index proves a pass ran
	// after the link existed: every pass compares the whole tree.
	leakOutside(t, root)
	writeFiles(t, root, map[string]string{"sentinel.go": "package svc\n\nfunc SentinelSaved() {}\n"})
	deadline = time.Now().Add(60 * time.Second)
	for {
		got, err := run(t, root, "symbol", "SentinelSaved")
		if err == nil && strings.Contains(got, "SentinelSaved") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a file saved while watching was not indexed within 60 s: %v\n%s", err, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got, _ := run(t, root, "symbol", "LeakedSecretFn"); strings.Contains(got, "leak.go") {
		t.Errorf("watch indexed a definition outside the root through leak.go:\n%s", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("watch ended with an error on cancellation: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop within 30 s of cancellation")
	}
}
