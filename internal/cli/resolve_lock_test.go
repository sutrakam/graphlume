package cli

import (
	"context"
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

// rustStandIn puts a rust-analyzer on PATH that runs body when it is asked for
// an index, and only then.
func rustStandIn(t *testing.T, body string) {
	t.Helper()
	bins := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" != \"scip\" ]; then echo 'rust-analyzer 1.99.1'; exit 0; fi\n" + body + "\n"
	for _, name := range []string{"rust-analyzer", "cargo", "rustc"} {
		if err := os.WriteFile(filepath.Join(bins, name), []byte(script), 0o755); err != nil { //nolint:gosec // G306: a test executable
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bins)
}

// An indexer stopped at its limit wrote nothing, and resolve said so in one
// line and exited 0: a script took the missing proof for there.
func TestResolveExitsThreeWhenAnIndexerRunsOutOfTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in indexer is a shell script")
	}
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/lib.rs": "pub fn f() -> i32 { g() }\nfn g() -> i32 { 1 }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	rustStandIn(t, "exec /bin/sleep 60")
	out, err := runLoud(t, root, "resolve", "--timeout", "2s")
	if err == nil || exitFor(err, false) != 3 || !strings.Contains(err.Error(), "timed out after 2s") || !strings.Contains(err.Error(), "--timeout 6s") {
		t.Fatalf("resolve = %v; want exit 3 naming the limit and how to raise it\n%s", err, out)
	}
	if !strings.Contains(out, "Resolved") {
		t.Errorf("resolve did not report what it kept:\n%s", out)
	}
	// An indexer that fails by itself is reported and fails nothing.
	rustStandIn(t, "echo broken >&2; exit 1")
	if out, err := runLoud(t, root, "resolve"); err != nil {
		t.Errorf("resolve with a failing indexer: %v\n%s", err, out)
	}
}

// A watcher's rebuild runs under the index lock, so it must start no compiler
// indexer there: one takes minutes, and every edit would wait for it.
func TestWatchRebuildStartsNoCompilerIndexer(t *testing.T) {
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
	revision := committedRevision(t, root)
	writeFiles(t, root, sources("2 + 2"))
	started := filepath.Join(t.TempDir(), "started")
	rustStandIn(t, ": > '"+started+"'; exit 1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &lockedBuffer{}
	cmd := NewRoot()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", root, "watch", "--debounce", "20ms"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	for deadline := time.Now().Add(5 * time.Minute); !strings.Contains(out.String(), "Watching "); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("watch ended before it began watching: %v\n%s", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the watcher did not start:\n%s", out.String())
		}
	}
	cancel()
	<-done
	if committedRevision(t, root) == revision {
		t.Fatalf("the change was applied in place, so no rebuild was tested:\n%s", out.String())
	}
	if _, err := os.Stat(started); err == nil {
		t.Error("the watcher's rebuild started a compiler indexer while it held the index lock")
	}
	// The stand-in is one GraphLume would run: resolve does.
	if out, err := runLoud(t, root, "resolve"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	if _, err := os.Stat(started); err != nil {
		t.Error("resolve did not start the stand-in, so the check above shows nothing")
	}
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
