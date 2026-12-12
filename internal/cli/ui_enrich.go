package cli

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubEnricher is what the portal's Raise accuracy button starts: the detached
// `graphlume enrich` that resolve starts at a terminal, in the project the hub
// names. It never lets the repository's own build run (no --allow-repo-build).
//
// Compiler indexers are heavy, so the hub runs at most limit enrichments at
// once across all its projects (default one). A project asked while the hub is
// full waits in a queue, which the page shows as queued, and starts when a
// running one finishes.
type hubEnricher struct{ *enrichQueue }

var _ uihub.Enricher = hubEnricher{}

// defaultEnrichLimit is how many projects the hub enriches at once.
const defaultEnrichLimit = 1

// enrichStartGrace is how long a start the hub just made counts as running
// before the enricher has written its own state.
const enrichStartGrace = 15 * time.Second

type enrichJob struct{ root, indexDir string }

type enrichQueue struct {
	mu      sync.Mutex
	limit   int
	tick    time.Duration
	active  map[string]time.Time // index dir -> when the hub started it
	waiting []enrichJob
	pumping bool
}

func newHubEnricher(limit int, tick time.Duration) hubEnricher {
	if limit < 1 {
		limit = defaultEnrichLimit
	}
	return hubEnricher{&enrichQueue{limit: limit, tick: tick, active: map[string]time.Time{}}}
}

// runningLocked drops finished starts and counts those still going.
func (q *enrichQueue) runningLocked(now time.Time) int {
	for dir, at := range q.active {
		s, ok := enrich.Load(dir)
		switch {
		case ok && s.Running():
		case now.Sub(at) < enrichStartGrace && (!ok || !s.Phase.Terminal() || s.Started < at.Unix()):
		default:
			delete(q.active, dir)
		}
	}
	return len(q.active)
}

// Queued reports whether the project at root waits for a free slot.
func (q *enrichQueue) Queued(root string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.waiting {
		if j.root == root {
			return true
		}
	}
	return false
}

// drain starts waiting projects while there is room.
func (q *enrichQueue) drain() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.waiting) > 0 && q.runningLocked(time.Now()) < q.limit {
		j := q.waiting[0]
		q.waiting = q.waiting[1:]
		if err := spawnEnricherAt(j.root, j.indexDir, false); err == nil {
			q.active[j.indexDir] = time.Now()
		}
	}
}

// pump drains on a timer until nothing waits.
func (q *enrichQueue) pump() {
	for {
		time.Sleep(q.tick)
		q.drain()
		q.mu.Lock()
		if len(q.waiting) == 0 {
			q.pumping = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
	}
}

func (q *enrichQueue) Start(root, indexPath string) (bool, error) {
	indexDir := filepath.Dir(indexPath)
	if s, ok := enrich.Load(indexDir); ok && s.Running() {
		// One enricher at a time; asked again, it re-plans before it finishes.
		return true, safefile.WriteNoFollow(filepath.Join(enrich.Dir(indexDir), enrichRerun), nil, 0o600)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.waiting {
		if j.root == root {
			return true, nil
		}
	}
	if q.runningLocked(time.Now()) >= q.limit {
		q.waiting = append(q.waiting, enrichJob{root, indexDir})
		if !q.pumping {
			q.pumping = true
			go q.pump()
		}
		return false, nil
	}
	if err := spawnEnricherAt(root, indexDir, false); err != nil {
		return false, err
	}
	q.active[indexDir] = time.Now()
	return false, nil
}
