package uihub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestCatalogLoadJoinsRegistryAndHubState(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Project{}
	for _, p := range ps {
		got[p.ID] = p
	}
	if p := got[ids.indexed]; p.Status != StatusIndexed || !p.Attached || p.Name != "alpha" {
		t.Errorf("indexed: %+v", p)
	}
	if p := got[ids.unindexed]; p.Status != StatusNotIndexed || p.Attached {
		t.Errorf("unindexed: %+v", p)
	}
	if p := got[ids.gone]; p.Status != StatusPathMissing {
		t.Errorf("gone: %+v", p)
	}
}

// An attached ID the registry dropped still shows, so the person can detach it.
func TestCatalogKeepsAnAttachedIDTheRegistryLost(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	if err := multirepo.MutateHubState(context.Background(), c.Home, func(s *multirepo.HubState) error {
		s.Attach("orphan")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ps, func(p Project) bool { return p.ID == "orphan" })
	if i < 0 || ps[i].Status != StatusPathMissing || !ps[i].Attached {
		t.Fatalf("orphan: %+v", ps)
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	ps := []Project{
		{ID: "api", Name: "svc", Path: "/w/api"},
		{ID: "api-1a2b3c4d", Name: "svc", Path: "/x/api"},
		{ID: "web", Name: "web-app", Path: "/w/web"},
	}
	for arg, want := range map[string]string{"api": "api", "/w/web": "web", "web-app": "web", "api-1a2b3c4d": "api-1a2b3c4d"} {
		p, err := Resolve(ps, arg)
		if err != nil || p.ID != want {
			t.Errorf("Resolve(%q) = %q, %v; want %s", arg, p.ID, err, want)
		}
	}
	var re *ResolveError
	if _, err := Resolve(ps, "svc"); !errors.As(err, &re) || !re.Ambiguous || len(re.Candidates) != 2 {
		t.Errorf("ambiguous name: %v", err)
	}
	if _, err := Resolve(ps, "we"); !errors.As(err, &re) || re.Ambiguous || !slices.Contains(re.Candidates, "web") {
		t.Errorf("unknown with suggestion: %v", err)
	}
}

func TestLiveSeesHubStateChanges(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	var detached []string
	l := NewLive(c, func(id string) { detached = append(detached, id) })
	if p, ok := l.Lookup(ids.indexed); !ok || !p.Attached {
		t.Fatalf("lookup before: %+v %v", p, ok)
	}
	if _, ok := l.Lookup(ids.unindexed); ok {
		t.Fatal("an unattached project was looked up as attached")
	}
	time.Sleep(10 * time.Millisecond)
	if err := multirepo.MutateHubState(context.Background(), c.Home, func(s *multirepo.HubState) error {
		s.Detach(ids.indexed)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Lookup(ids.indexed); ok {
		t.Fatal("a detached project is still attached")
	}
	if !slices.Contains(detached, ids.indexed) {
		t.Errorf("onDetach not called: %v", detached)
	}
}

// "Last indexed" is the index's own committed-run time: the watcher and the
// hooks write the index without touching the registry entry, so the entry's
// stamp goes stale. head_matches says whether the run describes the commit
// HEAD points at now.
func TestCatalogLastIndexedFromIndex(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	ctx := context.Background()
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	var root string
	for _, p := range ps {
		if p.ID == ids.indexed {
			root = p.Path
		}
	}
	// The registry entry carries an old stamp; the index holds a newer run.
	if err := multirepo.RegisterProject(ctx, c.Home, multirepo.ProjectEntry{
		Name: "alpha", RootPath: root, LastIndexedAt: "2020-01-02T03:04:05Z",
	}); err != nil {
		t.Fatal(err)
	}
	dbPath := testIndexPath(root)
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	before := time.Now().Add(-2 * time.Second)
	run, err := reg.BeginRun(ctx, "auto", "aaaa111")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	head := "aaaa111"
	c.Head = func(string) string { return head }
	get := func() Project {
		t.Helper()
		ps, err := c.Load()
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(ps, func(p Project) bool { return p.ID == ids.indexed })
		if i < 0 {
			t.Fatal("alpha missing")
		}
		return ps[i]
	}
	p := get()
	at, err := time.Parse(time.RFC3339, p.LastIndexedAt)
	if err != nil || at.Before(before) || at.Year() == 2020 {
		t.Fatalf("last_indexed_at %q is not the committed run's time (err %v)", p.LastIndexedAt, err)
	}
	if p.HeadMatches == nil || !*p.HeadMatches {
		t.Errorf("head_matches = %v, want true", p.HeadMatches)
	}
	head = "bbbb222"
	if p = get(); p.HeadMatches == nil || *p.HeadMatches {
		t.Errorf("after HEAD moved, head_matches = %v, want false", p.HeadMatches)
	}
	head = ""
	if p = get(); p.HeadMatches != nil {
		t.Errorf("with no HEAD known, head_matches = %v, want unset", *p.HeadMatches)
	}
}

// An index that cannot be read keeps the registry's stamp and sets no flag.
func TestCatalogLastIndexedFallsBackToRegistry(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t) // alpha's "index" is not a database
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ps, func(p Project) bool { return p.ID == ids.indexed })
	if ps[i].HeadMatches != nil {
		t.Errorf("head_matches set for an unreadable index: %v", *ps[i].HeadMatches)
	}
}

// A root on a hung mount must not hold the whole catalog: it reads as
// unreachable after the probe timeout, and the other projects still load.
func TestCatalogHungRootDoesNotBlock(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	var hung string
	for _, p := range ps {
		if p.ID == ids.indexed {
			hung = p.Path
		}
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var calls atomic.Int32
	c.Stat = func(path string) (os.FileInfo, error) {
		if path == hung {
			calls.Add(1)
			<-release
			return nil, os.ErrNotExist
		}
		return os.Stat(path)
	}
	c.StatTimeout = 50 * time.Millisecond
	c.Cache = NewStatCache(10 * time.Second)
	start := time.Now()
	ps, err = c.Load()
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Load blocked for %v", d)
	}
	got := map[string]Project{}
	for _, p := range ps {
		got[p.ID] = p
	}
	if got[ids.indexed].Status != StatusUnreachable {
		t.Errorf("hung root: %+v", got[ids.indexed])
	}
	if got[ids.unindexed].Status != StatusNotIndexed {
		t.Errorf("other project: %+v", got[ids.unindexed])
	}
	// Cached: a second load within the window does not probe again.
	if _, err := c.Load(); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("hung root probed %d times in the cache window, want 1", n)
	}
}

// The Indexes page shows, per project, whether a watcher holds the lease and
// whether a reindex is waiting, read from the files beside the index.
func TestCatalogFreshnessColumns(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	find := func() Project {
		ps, err := c.Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.ID == ids.indexed {
				return p
			}
		}
		t.Fatal("project missing")
		return Project{}
	}
	if p := find(); p.PendingUpdates || p.WatcherRunning {
		t.Fatalf("quiet project: %+v", p)
	}
	meta := filepath.Dir(c.IndexPath(find().Path))
	if err := os.WriteFile(filepath.Join(meta, "reindex.pending"), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := lockfile.TryLock(filepath.Join(meta, "watch.lock"))
	if err != nil {
		t.Fatal(err)
	}
	p := find()
	if !p.PendingUpdates || !p.WatcherRunning {
		t.Fatalf("pending and watched: %+v", p)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if p := find(); p.WatcherRunning || !p.PendingUpdates {
		t.Fatalf("lease released: %+v", p)
	}
}

// A registry entry that records DBPath is read from that file, not from the
// default location under the root.
func TestCatalogUsesDBPath(t *testing.T) {
	t.Parallel()
	home, root, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	custom := filepath.Join(elsewhere, "idx", "index.db")
	if err := os.MkdirAll(filepath.Dir(custom), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(custom); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(custom), "reindex.pending"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := multirepo.RegisterProject(context.Background(), home, multirepo.ProjectEntry{
		Name: "moved", RootPath: root, DBPath: custom, LockPath: custom + ".lock",
	}); err != nil {
		t.Fatal(err)
	}
	c := Catalog{Home: home, IndexPath: testIndexPath}
	ps, err := c.Load()
	if err != nil || len(ps) != 1 {
		t.Fatalf("Load = %v, %v", ps, err)
	}
	if ps[0].Status != StatusIndexed {
		t.Errorf("status = %q, want indexed (index lives at the recorded DBPath)", ps[0].Status)
	}
	if !ps[0].PendingUpdates {
		t.Error("freshness was not read beside the recorded index")
	}
	if got := c.IndexFor(ps[0]); got != custom {
		t.Errorf("IndexFor = %q, want %q", got, custom)
	}
}

// Without a recorded DBPath the index is at the default location.
func TestCatalogIndexForDefault(t *testing.T) {
	t.Parallel()
	c := Catalog{Home: t.TempDir(), IndexPath: testIndexPath}
	p := Project{Path: "/some/root"}
	if got, want := c.IndexFor(p), testIndexPath("/some/root"); got != want {
		t.Errorf("IndexFor = %q, want %q", got, want)
	}
}
