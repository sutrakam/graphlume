package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/lease"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// gcFixture is a home with one of everything du counts, every base pointed
// into a temporary directory.
type gcFixture struct {
	home, live, liveMeta, setAside, orphanCache, liveCache string
}

func writeBytes(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), n), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newGCFixture(t *testing.T) gcFixture {
	t.Helper()
	base := t.TempDir()
	f := gcFixture{home: filepath.Join(base, "home")}
	t.Setenv("HOME", f.home)
	temp := filepath.Join(base, "tmp")
	caches := filepath.Join(base, "cache", "scip")
	tools := filepath.Join(base, "cache", "toolchains")
	stores := filepath.Join(f.home, ".graphlume", "stores")
	saved := storageBases
	storageBases = storageDirs{
		Temp:          func() string { return temp },
		CompilerCache: func() (string, error) { return caches, nil },
		GoExports:     func() string { return filepath.Join(base, "cache", "gotypes") },
		Toolchains:    func() string { return tools },
		Stores:        func() string { return stores },
	}
	t.Cleanup(func() { storageBases = saved })

	// A live project with a set-aside copy beside its index.
	f.live = filepath.Join(base, "live")
	f.liveMeta = filepath.Join(f.live, IndexDir)
	db := filepath.Join(f.liveMeta, IndexFile)
	writeBytes(t, db, 10)
	f.setAside = db + ".damaged-20261201T000000Z"
	writeBytes(t, f.setAside, 100)

	// The live project's compiler cache, and one whose project is gone.
	f.liveCache = filepath.Join(caches, pipeline.CompilerCacheKey(f.live))
	writeBytes(t, filepath.Join(f.liveCache, "index.scip"), 50)
	f.orphanCache = filepath.Join(caches, "00000000deadbeef")
	writeBytes(t, filepath.Join(f.orphanCache, "index.scip"), 70)

	writeBytes(t, filepath.Join(temp, "graphlume-work-1", "x"), 20)
	writeBytes(t, filepath.Join(tools, "scip-go@1.0", "bin"), 30)
	writeBytes(t, filepath.Join(base, "cache", "gotypes", "0123456789abcdef", "fmt.a"), 25)
	writeBytes(t, filepath.Join(stores, "abc", "parse", "p.bin"), 40)
	writeBytes(t, filepath.Join(stores, "abc", "commits", "c", "index.db"), 60)

	reg := &multirepo.GlobalRegistry{Projects: []multirepo.ProjectEntry{
		{ID: "live", RootPath: f.live, DBPath: db},
		{ID: "gone", RootPath: filepath.Join(base, "gone"), DBPath: filepath.Join(base, "gone", IndexDir, IndexFile)},
	}}
	if err := multirepo.SaveGlobalRegistry(f.home, reg); err != nil {
		t.Fatal(err)
	}
	return f
}

func runStorageCmd(t *testing.T, cmd *cobra.Command, args ...string) string {
	t.Helper()
	cmd.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

func TestDuCategories(t *testing.T) {
	newGCFixture(t)
	g := &Global{JSON: true}
	out := runStorageCmd(t, newDuCmd(g))
	var rep duReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := map[string]int64{
		"temp": 20, "set-aside": 100, "parse-cache": 40, "compiler-cache": 120,
		"go-export-cache": 25, "toolchains": 30, "shared-store": 60, "dead-registry": 0,
	}
	got := map[string]duCategory{}
	for _, c := range rep.Categories {
		got[c.Name] = c
	}
	for name, bytes := range want {
		c, ok := got[name]
		if !ok {
			t.Errorf("du has no %q category: %s", name, out)
			continue
		}
		if c.Bytes != bytes || c.Entries == 0 {
			t.Errorf("%s: %d bytes in %d entries, want %d bytes in at least one", name, c.Bytes, c.Entries, bytes)
		}
	}
	if rep.TotalBytes != 395 {
		t.Errorf("total %d, want 395", rep.TotalBytes)
	}

	text := runStorageCmd(t, newDuCmd(&Global{}))
	for name := range want {
		if !strings.Contains(text, name) {
			t.Errorf("du text has no %q line:\n%s", name, text)
		}
	}
}

func TestGCDryRunDefault(t *testing.T) {
	f := newGCFixture(t)
	out := runStorageCmd(t, newGCCmd(&Global{}))
	for _, p := range []string{f.setAside, f.orphanCache, "gone"} {
		if !strings.Contains(out, p) {
			t.Errorf("dry run does not list %s:\n%s", p, out)
		}
	}
	if !strings.Contains(out, "--apply") {
		t.Errorf("dry run does not say how to apply:\n%s", out)
	}
	for _, p := range []string{f.setAside, f.orphanCache} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("dry run removed %s", p)
		}
	}
	if strings.Contains(out, f.liveCache) {
		t.Errorf("a registered project's compiler cache is offered for removal:\n%s", out)
	}

	// --older-than keeps what is younger.
	out = runStorageCmd(t, newGCCmd(&Global{}), "--apply", "--older-than", "24h")
	if strings.Contains(out, f.orphanCache) {
		t.Errorf("--older-than 24h removed a cache written just now:\n%s", out)
	}

	runStorageCmd(t, newGCCmd(&Global{}), "--apply")
	for _, p := range []string{f.setAside, f.orphanCache} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("--apply left %s", p)
		}
	}
	if _, err := os.Stat(f.liveCache); err != nil {
		t.Errorf("--apply removed the live project's compiler cache")
	}
	reg, err := multirepo.LoadGlobalRegistry(f.home)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Projects) != 1 || reg.Projects[0].ID != "live" {
		t.Errorf("registry after gc: %+v, want only the live project", reg.Projects)
	}
}

func TestGCSkipsLeasedIndex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dropPID bool
	}{{"pid recorded", false}, {"pid file missing", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGCFixture(t)
			l := lease.New(f.liveMeta, time.Hour)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { l.Run(ctx); close(done) }()
			t.Cleanup(func() { cancel(); <-done })
			deadline := time.Now().Add(5 * time.Second)
			for !l.IsLeader() {
				if time.Now().After(deadline) {
					t.Fatal("never took the lease")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if tc.dropPID {
				// The lock is held but its pid was never recorded.
				if err := os.Remove(filepath.Join(f.liveMeta, writerLeaseFile+".pid")); err != nil {
					t.Fatal(err)
				}
			}

			out := runStorageCmd(t, newGCCmd(&Global{}), "--apply")
			if _, err := os.Stat(f.setAside); err != nil {
				t.Fatalf("gc removed a set-aside copy beside a leased index:\n%s", out)
			}
			if !strings.Contains(out, "lease") {
				t.Errorf("gc does not say why it skipped the leased index:\n%s", out)
			}
			if _, err := os.Stat(f.orphanCache); !os.IsNotExist(err) {
				t.Errorf("gc skipped an unleased orphan cache too")
			}
		})
	}
}

// A compiler cache's age is its newest file anywhere under it, and only
// cache-key directories are offered at all.
func TestGCCompilerCacheAge(t *testing.T) {
	f := newGCFixture(t)
	old := time.Now().Add(-60 * 24 * time.Hour)
	stale := filepath.Join(f.orphanCache, "index.scip")
	nested := filepath.Join(f.orphanCache, "sub", "part.bin")
	writeBytes(t, nested, 5)
	for _, p := range []string{stale, filepath.Dir(nested), f.orphanCache} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(filepath.Dir(f.orphanCache), "not-a-cache-key")
	writeBytes(t, filepath.Join(other, "x"), 5)
	for _, p := range []string{filepath.Join(other, "x"), other} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	out := runStorageCmd(t, newGCCmd(&Global{}), "--apply", "--older-than", "720h")
	if _, err := os.Stat(f.orphanCache); err != nil {
		t.Fatalf("--older-than 720h removed a cache with a file written just now:\n%s", out)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("gc removed a directory that is not a cache key:\n%s", out)
	}

	if err := os.Chtimes(nested, old, old); err != nil {
		t.Fatal(err)
	}
	out = runStorageCmd(t, newGCCmd(&Global{}), "--apply", "--older-than", "720h")
	if _, err := os.Stat(f.orphanCache); !os.IsNotExist(err) {
		t.Errorf("--older-than 720h kept a cache whose files are all old:\n%s", out)
	}
}

// A store no registered project on disk uses is reported by du and listed by
// gc --stores, and goes only with --stores --apply. One a live project uses,
// by its store.json or because its index is kept there, is never offered.
func TestGCRemovesUnusedStoresOnlyWhenAsked(t *testing.T) {
	f := newGCFixture(t)
	stores := storageBases.Stores()
	pointed, holding, dead := filepath.Join(stores, "pointed"), filepath.Join(stores, "holding"), filepath.Join(stores, "abc")
	writeBytes(t, filepath.Join(pointed, "commits", "c", "index.db"), 5)
	writeBytes(t, filepath.Join(holding, IndexFile), 5)
	if err := (&sharedstore.Store{Dir: pointed, Key: "pointed"}).WritePointer(f.live, ""); err != nil {
		t.Fatal(err)
	}
	reg, err := multirepo.LoadGlobalRegistry(f.home)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(f.live), "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	reg.Projects = append(reg.Projects, multirepo.ProjectEntry{ID: "other", RootPath: other, DBPath: filepath.Join(holding, IndexFile)})
	if err := multirepo.SaveGlobalRegistry(f.home, reg); err != nil {
		t.Fatal(err)
	}
	// Committed indexes are read-only, as the store publishes them.
	if err := os.Chmod(filepath.Join(dead, "commits", "c", "index.db"), 0o400); err != nil {
		t.Fatal(err)
	}

	var rep duReport
	if err := json.Unmarshal([]byte(runStorageCmd(t, newDuCmd(&Global{JSON: true}))), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.UnusedStores != 1 || rep.UnusedStoreBytes != 100 {
		t.Errorf("du reports %d unused stores of %d bytes, want 1 of 100", rep.UnusedStores, rep.UnusedStoreBytes)
	}
	if out := runStorageCmd(t, newDuCmd(&Global{})); !strings.Contains(out, "1 shared store (") || !strings.Contains(out, "gc --stores") {
		t.Errorf("du does not mention the unused store:\n%s", out)
	}

	if out := runStorageCmd(t, newGCCmd(&Global{}), "--stores"); !strings.Contains(out, dead) || !strings.Contains(out, "gc --stores --apply") ||
		strings.Contains(out, pointed) || strings.Contains(out, holding) {
		t.Errorf("gc --stores lists the wrong stores:\n%s", out)
	}
	if out := runStorageCmd(t, newGCCmd(&Global{}), "--stores", "--apply", "--older-than", "24h"); strings.Contains(out, dead) {
		t.Errorf("--older-than 24h took a store written just now:\n%s", out)
	}
	runStorageCmd(t, newGCCmd(&Global{}), "--apply")
	for _, p := range []string{dead, pointed, holding} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s was removed without --stores --apply", p)
		}
	}
	runStorageCmd(t, newGCCmd(&Global{}), "--stores", "--apply")
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("--stores --apply left %s", dead)
	}
	for _, p := range []string{pointed, holding} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("--stores --apply removed %s, which a project uses", p)
		}
	}
}

// With a registry that cannot be read, or that names no project, nothing says
// which stores are in use, so none is called unused.
func TestNoStoreIsUnusedWithoutARegistryToCompare(t *testing.T) {
	f := newGCFixture(t)
	if n := len(unusedStores(f.home)); n != 1 {
		t.Fatalf("%d unused stores, want the fixture's 1", n)
	}
	path := multirepo.GlobalRegistryPath(f.home)
	for name, content := range map[string]string{"unreadable": "{not json", "empty": `{"schema_version":1,"projects":[]}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := unusedStores(f.home); len(got) != 0 {
			t.Errorf("%s registry: %d stores called unused", name, len(got))
		}
	}
}
