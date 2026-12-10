// Package uihub serves every attached GraphLume index from one local portal,
// the hub. Its parts are separate on purpose:
//
//   - Catalog joins the global registry (what exists) with hub.json (what is
//     attached). Live is the same view cached on file stamps, for the hot path.
//   - Runtimes builds one project's API on first use and closes it when idle,
//     when the cap is reached, or when the project is detached.
//   - Handler routes /p/<id>/… to the page and that project's API, and serves
//     the hub's own routes under /api/v1/hub.
package uihub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	afs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Status is whether a registered project can be served.
type Status string

const (
	// StatusIndexed: the root exists and has an index.
	StatusIndexed Status = "indexed"
	// StatusNotIndexed: the root exists, but has no index yet.
	StatusNotIndexed Status = "not indexed"
	// StatusPathMissing: the root is gone, or the ID is no longer registered.
	StatusPathMissing Status = "path missing"
	// StatusUnreachable: looking at the root took longer than the probe
	// timeout (a hung network mount), so nothing more is known about it.
	StatusUnreachable Status = "unreachable"
)

// Project is one registered project as the hub sees it.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// DBPath is the index file the registry recorded for the project; empty
	// means the default location under Path. Not part of the page's JSON.
	DBPath        string `json:"-"`
	Status        Status `json:"status"`
	Attached      bool   `json:"attached"`
	LastIndexedAt string `json:"last_indexed_at,omitempty"`
	// HeadMatches is whether the committed run describes the commit HEAD
	// points at now. Unset when either side is unknown (no readable index, no
	// repository), so the page never claims a match it did not check.
	HeadMatches *bool    `json:"head_matches,omitempty"`
	Languages   []string `json:"languages,omitempty"`
	// PendingUpdates is whether a reindex is waiting (reindex.pending beside
	// the index). WatcherRunning is whether a live process holds the watch
	// lease. Both are read from files and left false when not indexed.
	PendingUpdates bool `json:"pending_updates,omitempty"`
	WatcherRunning bool `json:"watcher_running,omitempty"`
}

// Catalog reads the registry and the hub state under Home. IndexPath maps a
// project root to its index file.
type Catalog struct {
	Home      string
	IndexPath func(root string) string
	// Head returns the commit HEAD points at in root, or "" when unknown.
	// Nil reads it from the repository.
	Head func(root string) string
	// Stat looks at a path. Nil is os.Stat. It is a field so a test can
	// stand in for a mount that never answers.
	Stat func(path string) (os.FileInfo, error)
	// StatTimeout bounds the look at one root. Zero is 500 ms.
	StatTimeout time.Duration
	// Cache remembers each root's status for a while. Nil looks every time.
	Cache *StatCache
}

// DefaultStatTimeout is how long the catalog waits to learn a root's status.
const DefaultStatTimeout = 500 * time.Millisecond

// DefaultStatCacheTTL is how long a root's status is reused.
const DefaultStatCacheTTL = 10 * time.Second

// StatCache keeps the status of each project root for a short time, so a
// root on a hung mount costs one timeout per window, not one per request.
type StatCache struct {
	ttl time.Duration
	mu  sync.Mutex
	m   map[string]statEntry
}

type statEntry struct {
	status Status
	at     time.Time
}

// NewStatCache returns a cache whose entries last ttl.
func NewStatCache(ttl time.Duration) *StatCache {
	return &StatCache{ttl: ttl, m: map[string]statEntry{}}
}

func (sc *StatCache) get(root string) (Status, bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	e, ok := sc.m[root]
	if !ok || time.Since(e.at) >= sc.ttl {
		return "", false
	}
	return e.status, true
}

func (sc *StatCache) put(root string, s Status) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.m[root] = statEntry{status: s, at: time.Now()}
}

// Load returns every registered project in registry (ID) order, then any
// attached ID the registry no longer has, as path missing. A hub state that
// does not parse reads as empty, the rule MutateHubState applies too, so a
// reader and the next writer agree.
func (c Catalog) Load() ([]Project, error) {
	reg, err := multirepo.LoadGlobalRegistry(c.Home)
	if err != nil {
		return nil, err
	}
	st, err := multirepo.LoadHubState(c.Home)
	if errors.Is(err, multirepo.ErrHubStateNewer) {
		return nil, err
	}
	if err != nil {
		st = &multirepo.HubState{}
	}
	seen := make(map[string]bool, len(reg.Projects))
	out := make([]Project, 0, len(reg.Projects))
	for _, e := range reg.Projects {
		seen[e.ID] = true
		p := Project{
			ID:            e.ID,
			Name:          cmp.Or(e.Name, e.ID),
			Path:          e.RootPath,
			DBPath:        e.DBPath,
			Status:        c.status(e.RootPath, e.DBPath),
			Attached:      st.IsAttached(e.ID),
			LastIndexedAt: e.LastIndexedAt,
			Languages:     e.Languages,
		}
		if p.Status == StatusIndexed {
			c.readIndexRun(&p)
			c.readFreshness(&p)
		}
		out = append(out, p)
	}
	for _, id := range st.Attached {
		if !seen[id] {
			out = append(out, Project{ID: id, Name: id, Status: StatusPathMissing, Attached: true})
		}
	}
	return out, nil
}

// readIndexRun replaces the registry's "last indexed" stamp with the index's
// own committed-run time. The registry entry moves only on a full `index`, so
// the watcher's and the hooks' updates never reached it. An index that cannot
// be read leaves the registry's stamp and sets no HEAD flag.
func (c Catalog) readIndexRun(p *Project) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	db, err := store.Open(ctx, store.Options{Path: c.IndexFor(*p), FastReadOnly: true})
	if err != nil {
		return
	}
	defer db.Close()
	run, err := registry.New(db).CurrentRun(ctx)
	if err != nil || run == nil {
		return
	}
	if run.FinishedUnix > 0 {
		p.LastIndexedAt = time.Unix(run.FinishedUnix, 0).UTC().Format(time.RFC3339)
	}
	if run.GitRevision == "" {
		return
	}
	head := c.headOf(ctx, p.Path)
	if head == "" {
		return
	}
	match := head == run.GitRevision
	p.HeadMatches = &match
}

// readFreshness fills the pending and watcher columns from the files the
// indexer keeps beside the index. It never creates the lease file.
func (c Catalog) readFreshness(p *Project) {
	meta := filepath.Dir(c.IndexFor(*p))
	if _, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil {
		p.PendingUpdates = true
	}
	lock, err := lockfile.TryLockExisting(filepath.Join(meta, "watch.lock"))
	if err != nil {
		p.WatcherRunning = errors.Is(err, afs.ErrLocked)
		return
	}
	_ = lock.Unlock()
}

func (c Catalog) headOf(ctx context.Context, root string) string {
	if c.Head != nil {
		return c.Head(root)
	}
	repo, err := acquiregit.Open(root)
	if err != nil {
		return ""
	}
	head, err := repo.HeadSHA(ctx)
	if err != nil {
		return ""
	}
	return head
}

// status reports whether root can be served. The look runs in its own
// goroutine and is abandoned after StatTimeout, so one hung mount cannot hold
// the catalog; the answer is cached when a Cache is set.
func (c Catalog) status(root, dbPath string) Status {
	if c.Cache != nil {
		if s, ok := c.Cache.get(root + "\x00" + dbPath); ok {
			return s
		}
	}
	timeout := cmp.Or(c.StatTimeout, DefaultStatTimeout)
	res := make(chan Status, 1)
	go func() { res <- c.probe(root, dbPath) }()
	var s Status
	select {
	case s = <-res:
	case <-time.After(timeout):
		s = StatusUnreachable
	}
	if c.Cache != nil {
		c.Cache.put(root+"\x00"+dbPath, s)
	}
	return s
}

// IndexFor is the index file of p: the path the registry recorded when it
// is set, else the default location under the project root.
func (c Catalog) IndexFor(p Project) string {
	if p.DBPath != "" {
		return p.DBPath
	}
	return c.IndexPath(p.Path)
}

func (c Catalog) probe(root, dbPath string) Status {
	stat := c.Stat
	if stat == nil {
		stat = os.Stat
	}
	if fi, err := stat(root); err != nil || !fi.IsDir() {
		return StatusPathMissing
	}
	if _, err := stat(c.IndexFor(Project{Path: root, DBPath: dbPath})); err != nil {
		return StatusNotIndexed
	}
	return StatusIndexed
}

// ResolveError says why an argument named no single project.
type ResolveError struct {
	Arg        string
	Ambiguous  bool
	Candidates []string
}

func (e *ResolveError) Error() string {
	if e.Ambiguous {
		return fmt.Sprintf("%q names more than one project (%s); use the ID", e.Arg, strings.Join(e.Candidates, ", "))
	}
	if len(e.Candidates) > 0 {
		return fmt.Sprintf("no project %q; did you mean %s? ('graphlume ui projects' lists them)",
			e.Arg, strings.Join(e.Candidates, ", "))
	}
	return fmt.Sprintf("no project %q ('graphlume ui projects' lists them)", e.Arg)
}

// Resolve finds the project arg names: an exact ID first, then a path, then a
// name. A name is repository content (.graphlume.yml), so one shared by two
// projects is refused rather than guessed.
func Resolve(ps []Project, arg string) (Project, error) {
	for _, p := range ps {
		if p.ID == arg {
			return p, nil
		}
	}
	want := multirepo.CanonicalPath(arg)
	for _, p := range ps {
		if p.Path != "" && multirepo.CanonicalPath(p.Path) == want {
			return p, nil
		}
	}
	var named []Project
	for _, p := range ps {
		if p.Name == arg {
			named = append(named, p)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		var near []string
		low := strings.ToLower(arg)
		for _, p := range ps {
			if strings.Contains(strings.ToLower(p.ID), low) || strings.Contains(strings.ToLower(p.Name), low) {
				near = append(near, p.ID)
			}
		}
		return Project{}, &ResolveError{Arg: arg, Candidates: near}
	default:
		ids := make([]string, len(named))
		for i, p := range named {
			ids[i] = p.ID
		}
		return Project{}, &ResolveError{Arg: arg, Ambiguous: true, Candidates: ids}
	}
}
