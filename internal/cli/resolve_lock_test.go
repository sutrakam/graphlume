package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
)

// A compiler indexer runs for minutes. While resolve waits for one, edits must
// still reach the index: resolve held the index lock throughout, and in a
// repository an agent was working in, 121 edits queued behind it.
func TestResolveLetsEditsInWhileAnIndexerRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in indexer is a shell script")
	}
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"compile_commands.json": `[{"directory":"/x","command":"c++ -c a.cpp","file":"a.cpp"}]`,
		"a.cpp":                 "int add(int a, int b) { return a + b; }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	bins, marks := t.TempDir(), t.TempDir()
	started, finish := filepath.Join(marks, "started"), filepath.Join(marks, "finish")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo scip-clang 0.3.2; exit 0; fi\n" +
		": > '" + started + "'\nn=0\nwhile [ ! -e '" + finish + "' ] && [ $n -lt 600 ]; do /bin/sleep 0.1; n=$((n+1)); done\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bins, "scip-clang"), []byte(script), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bins)

	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := runLoud(t, root, "resolve", "--allow-repo-build")
		done <- result{out, err}
	}()
	letGo := func() { _ = os.WriteFile(finish, nil, 0o600) }
	defer letGo()
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case r := <-done:
			t.Fatalf("resolve ended before its indexer started: %v\n%s", r.err, r.out)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the indexer never started")
		}
	}

	lock, err := fs.TryLock(filepath.Join(root, IndexDir, "reindex.lock"))
	if errors.Is(err, fs.ErrLocked) {
		letGo()
		<-done
		t.Fatal("resolve holds the index lock while the indexer runs, so no edit can be indexed")
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = lock.Unlock()

	writeFiles(t, root, map[string]string{"a.cpp": "int add(int a, int b) { return a + b; }\nint multiply(int a, int b) { return a * b; }\n"})
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index while resolve waits: %v\n%s", err, out)
	}
	letGo()
	r := <-done
	if r.err != nil {
		t.Fatalf("resolve: %v\n%s", r.err, r.out)
	}
	if !strings.Contains(collapse(r.out), "1 file changed while the indexers ran") {
		t.Errorf("resolve does not say a file changed under it:\n%s", r.out)
	}
	if out, err := run(t, root, "symbol", "multiply"); err != nil || !strings.Contains(out, "a.cpp") {
		t.Errorf("the edit made meanwhile is not in the index: %v\n%s", err, out)
	}
	lock, err = fs.TryLock(filepath.Join(root, IndexDir, "reindex.lock"))
	if err != nil {
		t.Fatalf("resolve left the index locked: %v", err)
	}
	_ = lock.Unlock()
}

// index binds a rebuild after a bulk change with the same pass, under a lock it
// took itself.
func TestIndexLetsEditsInWhileAnIndexerRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in indexer is a shell script")
	}
	root := isolate(t)
	sources := func(body string) map[string]string {
		m := map[string]string{"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"}
		for i := range bulkRebuildMin + 20 {
			m[fmt.Sprintf("src/m%d.rs", i)] = fmt.Sprintf("pub fn f%d() -> i32 { %s }\n", i, body)
		}
		return m
	}
	writeFiles(t, root, sources("1"))
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	writeFiles(t, root, sources("2 + 2"))
	bins, marks := t.TempDir(), t.TempDir()
	started, finish := filepath.Join(marks, "started"), filepath.Join(marks, "finish")
	script := "#!/bin/sh\nif [ \"$1\" != \"scip\" ]; then echo 'rust-analyzer 1.99.1'; exit 0; fi\n" +
		": > '" + started + "'\nn=0\nwhile [ ! -e '" + finish + "' ] && [ $n -lt 600 ]; do /bin/sleep 0.1; n=$((n+1)); done\nexit 1\n"
	for _, name := range []string{"rust-analyzer", "cargo", "rustc"} {
		if err := os.WriteFile(filepath.Join(bins, name), []byte(script), 0o755); err != nil { //nolint:gosec // G306: a test executable
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bins)
	done := make(chan error, 1)
	var out string
	go func() {
		var err error
		out, err = runLoud(t, root, "index")
		done <- err
	}()
	letGo := func() { _ = os.WriteFile(finish, nil, 0o600) }
	defer letGo()
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("index ended before its indexer started: %v\n%s", err, out)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the indexer never started")
		}
	}
	lock, lockErr := fs.TryLock(filepath.Join(root, IndexDir, "reindex.lock"))
	if lockErr == nil {
		_ = lock.Unlock()
	}
	letGo()
	if err := <-done; err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if lockErr != nil {
		t.Fatalf("index holds the index lock while the indexer runs: %v", lockErr)
	}
}
