package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The working-tree diff as fusion weighs it (plan §11): the definitions the
// handoff tool maps the diff onto, and those one resolved CALLS edge from
// them, either way. A search or context candidate in it, or a file holding
// part of it, gets the structural multiplier's working-diff boost.
//
// It is the handoff mapping exactly, so it is empty wherever that mapping
// cannot name definitions: no repository root, an index with no recorded
// revision, a revision this repository no longer has, an index whose lines
// are neither the base's nor the working tree's, a clean tree. Empty means
// no boost, never a penalty.

// workingDiff is the diff's definitions, sorted, and the files that hold them.
type workingDiff struct {
	symbols []int64
	files   map[string]bool
}

// workingDiffHopLimit bounds the CALLS edges read each way from one changed
// definition.
const workingDiffHopLimit = 50

// workingDiffCache keeps the last mapping, keyed by the index's state and the
// diff's bytes: mapping reads every definition in the index, and a session
// asks many questions of one diff.
type workingDiffCache struct {
	mu  sync.Mutex
	key string
	val workingDiff
}

func (c *workingDiffCache) get(key string) (workingDiff, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.val, c.key == key
}

func (c *workingDiffCache) put(key string, v workingDiff) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.val = key, v
}

// workingDiffBudget bounds the git reads of one working-tree diff.
var workingDiffBudget = 5 * time.Second

// workingDiff reads the working-tree diff of the repository against the
// revision runID was built at.
func (s *Server) workingDiff(ctx context.Context, runID int64) workingDiff {
	return s.workingDiffWith(ctx, runID, realHandoffGit)
}

func (s *Server) workingDiffWith(ctx context.Context, runID int64, g handoffGit) workingDiff {
	root := s.deps.Config.RepoRoot
	s.runMetaMu.RLock()
	built := s.runMeta[runID].gitRevision
	s.runMetaMu.RUnlock()
	if root == "" || built == "" {
		return workingDiff{}
	}
	gitCtx, cancel := context.WithTimeout(ctx, workingDiffBudget)
	defer cancel()
	base, err := g.revParse(gitCtx, root, built)
	if err != nil {
		return workingDiff{}
	}
	diff, err := g.diff(gitCtx, root, base)
	if err != nil || len(bytes.TrimSpace(diff)) == 0 {
		return workingDiff{}
	}
	stamp, _ := s.runStamp.Load().(string)
	key := fmt.Sprintf("%d|%s|%s|%x", runID, stamp, base, sha256.Sum256(diff))
	if v, ok := s.workingDiffs.get(key); ok {
		return v
	}

	// The handoff mapping, over the diff just read. Untracked files are not
	// in the index, so status is not asked.
	pinned := g
	pinned.diff = func(context.Context, string, string) ([]byte, error) { return diff, nil }
	pinned.status = func(context.Context, string) ([]acquiregit.StatusEntry, []byte, error) { return nil, nil, nil }
	c := HandoffCapsule{BuiltAtSHA: built}
	changed, err := s.handoffDiff(gitCtx, runID, root, "", &c, pinned)
	if err != nil {
		return workingDiff{}
	}
	near := map[int64]bool{}
	for _, sym := range changed {
		near[sym.ID] = true
	}
	calls := registry.EdgeFilter{Kinds: []string{string(model.EdgeCalls)}}
	for _, sym := range changed[:min(len(changed), handoffMaxLookups)] {
		in, err := s.deps.Registry.IncomingEdges(gitCtx, runID, sym.ID, workingDiffHopLimit, calls)
		if err != nil {
			return workingDiff{}
		}
		out, err := s.deps.Registry.OutgoingEdges(gitCtx, runID, sym.ID, workingDiffHopLimit, calls)
		if err != nil {
			return workingDiff{}
		}
		for _, e := range in {
			near[e.SrcID] = true
		}
		for _, e := range out {
			near[e.DstID] = true
		}
	}
	v := workingDiff{symbols: make([]int64, 0, len(near)), files: map[string]bool{}}
	for id := range near {
		v.symbols = append(v.symbols, id)
	}
	slices.Sort(v.symbols)
	syms, err := s.deps.Registry.SymbolsByIDs(gitCtx, runID, v.symbols)
	if err != nil {
		return workingDiff{}
	}
	for _, sym := range syms {
		if sym.FilePath != "" {
			v.files[filepath.ToSlash(sym.FilePath)] = true
		}
	}
	s.workingDiffs.put(key, v)
	return v
}
