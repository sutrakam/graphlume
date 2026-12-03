package registry

// A per-process cache of the edges read through EdgesFrom and EdgesInto.
//
// WHAT IS KEYED BY WHAT. An entry is the edges of one definition, in one
// direction, of one set of kinds: the rows one id of one frontier would have
// returned. The cache serves one (run, mutation sequence) at a time. Every
// read first asks the run for its mutation sequence (one indexed probe of
// index_runs) and, when the answer differs from the one the cache was filled
// at, drops everything: the same rule a cursor (internal/mcp/cursor.go) and
// the CSR adjacency (internal/graph) bind to. A different run id drops it
// too, so a run swap serves nothing from the run it replaced.
//
// WHAT THE SEQUENCE PROMISES. Writers that change a committed run in place
// move its mutation sequence (ReplaceFile and DeleteFile in their own
// transaction, the pipeline passes through MarkMutated when the pass is done).
// So a read after a pass has been published sees a new sequence and reloads.
// While a pass is still writing, a reader holding a warm entry answers from
// the run as it was when the entry was loaded; the cursor and the CSR graph
// have the same window and for the same reason, and it ends at the pass's
// last write.
//
// BOUNDED. The cache is capped at adjacencyLimitBytes of estimated heap (the
// edge values and the strings they hold); the least recently used entries go
// first, and an entry that alone exceeds the cap is never kept. It is filled
// only by reads, never prebuilt, and it has no switch: an index nobody reads
// edges from costs nothing, and a read it cannot keep is one it serves from
// SQL as before.
//
// CONCURRENCY. One mutex guards the maps; SQL runs outside it. A load that
// finishes after the cache has moved to another (run, sequence) is returned
// to its caller and not stored. A reader whose sequence is older than the
// cache's (it probed, then a writer and a faster reader moved on) bypasses
// the cache instead of rewinding it.

import (
	"container/list"
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// adjacencyLimitBytes caps the heap one Registry's cache may hold.
const adjacencyLimitBytes = 64 << 20

// adjacencyEntryOverhead is charged per entry on top of its edges: the key,
// the map slot, the list element and the slice header.
const adjacencyEntryOverhead = 160

type adjDir uint8

const (
	adjFrom adjDir = iota
	adjInto
)

type adjKey struct {
	dir   adjDir
	id    int64
	kinds string
}

type adjEntry struct {
	key   adjKey
	edges []model.Edge // ordered as the SQL orders them; never modified
	size  int64
}

type adjacencyCache struct {
	mu      sync.Mutex
	runID   int64
	seq     int64
	filled  bool // runID and seq mean something
	entries map[adjKey]*list.Element
	lru     *list.List // front is the most recently used
	bytes   int64
	limit   int64 // 0 means adjacencyLimitBytes; tests lower it

	loads atomic.Int64 // SQL reads of missing entries; tests count them
}

func (c *adjacencyCache) cap() int64 {
	if c.limit > 0 {
		return c.limit
	}
	return adjacencyLimitBytes
}

// reset empties the cache and points it at (runID, seq). The caller holds mu.
func (c *adjacencyCache) reset(runID, seq int64) {
	c.entries = map[adjKey]*list.Element{}
	c.lru = list.New()
	c.bytes = 0
	c.runID, c.seq, c.filled = runID, seq, true
}

// admit says whether a read at (runID, seq) may use the cache, moving the
// cache forward first when the read is newer than what it holds.
func (c *adjacencyCache) admit(runID, seq int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.filled || c.runID != runID:
		c.reset(runID, seq)
	case seq > c.seq:
		c.reset(runID, seq)
	case seq < c.seq:
		return false
	}
	return true
}

// lookup returns the entries held for ids, and the ids it does not hold.
func (c *adjacencyCache) lookup(runID, seq int64, dir adjDir, kinds string, ids []int64) (hit map[int64][]model.Edge, miss []int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit = make(map[int64][]model.Edge, len(ids))
	if !c.filled || c.runID != runID || c.seq != seq {
		return hit, ids
	}
	for _, id := range ids {
		if _, done := hit[id]; done {
			continue
		}
		el, ok := c.entries[adjKey{dir, id, kinds}]
		if !ok {
			miss = append(miss, id)
			continue
		}
		c.lru.MoveToFront(el)
		hit[id] = el.Value.(*adjEntry).edges
	}
	return hit, miss
}

// store keeps loaded (id -> edges, empty ones included) if the cache is still
// at (runID, seq), then evicts down to the cap.
func (c *adjacencyCache) store(runID, seq int64, dir adjDir, kinds string, loaded map[int64][]model.Edge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.filled || c.runID != runID || c.seq != seq {
		return
	}
	limit := c.cap()
	for id, edges := range loaded {
		key := adjKey{dir, id, kinds}
		if _, ok := c.entries[key]; ok {
			continue
		}
		size := int64(adjacencyEntryOverhead + len(kinds))
		for i := range edges {
			size += edgeBytes(&edges[i])
		}
		if size > limit {
			continue
		}
		c.entries[key] = c.lru.PushFront(&adjEntry{key: key, edges: edges, size: size})
		c.bytes += size
	}
	for c.bytes > limit {
		el := c.lru.Back()
		if el == nil {
			break
		}
		e := c.lru.Remove(el).(*adjEntry)
		delete(c.entries, e.key)
		c.bytes -= e.size
	}
}

var edgeValueBytes = int64(unsafe.Sizeof(model.Edge{}))

func edgeBytes(e *model.Edge) int64 {
	return edgeValueBytes + int64(len(e.Evidence.FilePath)+len(e.Evidence.Detail))
}

// kindsKey names a set of kinds independent of the order they were given in.
func kindsKey(kinds []model.EdgeKind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// cachedEdges is EdgesFrom and EdgesInto: the same rows in the same order as
// edgesTouching, with the definitions already read at this (run, sequence)
// taken from memory and the rest read in one statement.
func (r *Registry) cachedEdges(ctx context.Context, dir adjDir, query string, runID int64, ids []int64, kinds []model.EdgeKind) ([]model.Edge, error) {
	if len(ids) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	seq, err := r.MutationSeq(ctx, runID)
	if errors.Is(err, ErrRunNotFound) {
		return r.edgesTouching(ctx, query, runID, ids, kinds)
	}
	if err != nil {
		return nil, err
	}
	c := &r.adj
	if !c.admit(runID, seq) {
		return r.edgesTouching(ctx, query, runID, ids, kinds)
	}
	kk := kindsKey(kinds)
	have, miss := c.lookup(runID, seq, dir, kk, ids)
	if len(miss) > 0 {
		c.loads.Add(1)
		rows, err := r.edgesTouching(ctx, query, runID, miss, kinds)
		if err != nil {
			return nil, err
		}
		loaded := make(map[int64][]model.Edge, len(miss))
		for _, id := range miss {
			loaded[id] = nil // an id with no edges is an answer too
		}
		for _, e := range rows {
			id := e.SrcID
			if dir == adjInto {
				id = e.DstID
			}
			loaded[id] = append(loaded[id], e)
		}
		c.store(runID, seq, dir, kk, loaded)
		for id, es := range loaded {
			have[id] = es
		}
	}
	if len(ids) == 1 {
		return append([]model.Edge(nil), have[ids[0]]...), nil
	}
	var out []model.Edge
	for _, id := range ids {
		out = append(out, have[id]...)
	}
	sort.SliceStable(out, func(i, j int) bool { return edgeBefore(&out[i], &out[j]) })
	return out, nil
}

// edgeBefore is the order edgesFromSQL and edgesIntoSQL give: source,
// destination, kind, evidence file, evidence line.
func edgeBefore(a, b *model.Edge) bool {
	if a.SrcID != b.SrcID {
		return a.SrcID < b.SrcID
	}
	if a.DstID != b.DstID {
		return a.DstID < b.DstID
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	if a.Evidence.FilePath != b.Evidence.FilePath {
		return a.Evidence.FilePath < b.Evidence.FilePath
	}
	return a.Evidence.Range.Start.Line < b.Evidence.Range.Start.Line
}
