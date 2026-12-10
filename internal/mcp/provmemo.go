package mcp

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/internal/indexhealth"
)

// revisionFacts is what an answer's provenance and notes read from the index
// store besides the run row: the newest staging run, the count of changes not
// applied yet, and the resolve queue. None of it changes unless something
// commits to the store, so it is read once per store revision, not once per
// answer.
type revisionFacts struct {
	stagingID   int64
	stagingErr  error
	pendingN    int
	pendingErr  error
	queue       indexhealth.Queue
	queueLoaded bool
}

// factsMemo holds the facts for one (run stamp, data_version, run) key.
type factsMemo struct {
	mu    sync.Mutex
	key   string
	facts revisionFacts
	// reads counts how many times the facts were read from the store.
	reads atomic.Int64
}

// factsFor returns the facts for runID, from the memo while the run stamp
// and the store's data_version are unchanged. A store that cannot report a
// data_version is never memoised: every call reads.
func (s *Server) factsFor(ctx context.Context, runID int64) revisionFacts {
	reg := s.deps.Registry
	if reg == nil {
		return revisionFacts{}
	}
	stamp, _ := s.runStamp.Load().(string)
	dv, ok := reg.DataVersion(ctx)
	key := fmt.Sprintf("%d/%s/%d", runID, stamp, dv)
	m := &s.facts
	m.mu.Lock()
	defer m.mu.Unlock()
	if ok && m.key == key {
		return m.facts
	}
	f := s.readFacts(ctx, runID)
	m.reads.Add(1)
	if ok {
		m.key, m.facts = key, f
	} else {
		m.key = ""
	}
	return f
}

func (s *Server) readFacts(ctx context.Context, runID int64) revisionFacts {
	var f revisionFacts
	reg := s.deps.Registry
	if st, err := reg.StagingRun(ctx); err != nil {
		f.stagingErr = err
	} else if st != nil {
		f.stagingID = st.ID
	}
	if runID == 0 {
		return f
	}
	f.pendingN, f.pendingErr = reg.PendingChangeCount(ctx, runID)
	if sel, _, owed, err := reg.ResolveQueueStats(ctx, runID); err == nil {
		f.queue = indexhealth.Queue{Files: int64(sel), TypesOwed: owed.GoTypes}
		f.queueLoaded = true
	}
	return f
}
