package cli

import (
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/phasetrace"
)

// traceSteps records each compiler indexer as a phase on its own lane, and
// the work after them (imports, the proof) as phases one after another.
type traceSteps struct {
	mu    sync.Mutex
	open  map[string]func()
	phase func()
}

func newTraceSteps() *traceSteps { return &traceSteps{open: map[string]func(){}} }

func (t *traceSteps) started(s indexer.Step) {
	if !phasetrace.Enabled() {
		return
	}
	key := string(s.Indexer) + " on " + s.Project.Dir
	end := phasetrace.BeginParallel("indexer", key, "project", s.Project.Dir, "indexer", string(s.Indexer))
	t.mu.Lock()
	t.open[key] = end
	t.mu.Unlock()
}

func (t *traceSteps) finished(s indexer.Step) {
	key := string(s.Indexer) + " on " + s.Project.Dir
	t.mu.Lock()
	end := t.open[key]
	delete(t.open, key)
	t.mu.Unlock()
	if end != nil {
		end()
	}
}

func (t *traceSteps) nextPhase(what string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.phase != nil {
		t.phase()
	}
	t.phase = phasetrace.Begin("import", what)
}

func (t *traceSteps) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.phase != nil {
		t.phase()
		t.phase = nil
	}
	for k, end := range t.open {
		end()
		delete(t.open, k)
	}
}
