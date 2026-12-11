package context

import (
	stdctx "context"
	"slices"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/snapshot"
)

// viewKey is what a view's generation is stamped with, read before its rows
// were: the fields of the run's fingerprint the view reads (the catalogue
// leaves out the vector write count, registry.Fingerprint.WithoutVectors),
// and for the semantic matrix semantic_meta's generation.
type viewKey struct {
	fp   registry.Fingerprint
	meta string
}

// seq is the generation sequence of k. Every term only grows within a run,
// so their sum grows whenever one does.
func (k viewKey) seq() int64 { return k.fp.MutationSeq + k.fp.Writes + k.fp.VectorWrites }

// fpView is the bookkeeping the catalogue and the semantic matrix share, so
// the two cannot drift on when a store starts again and what a generation
// is stamped with:
//
//   - storeFor starts a new store when the owner or the run differs from the
//     published generation's, or when the key moved while its sequence did
//     not (a write nothing can name), and records the newest key a reader
//     read;
//   - position is that key, which a build stamps its generation with rather
//     than read one again: it was read before any row the build reads;
//   - changedSince stamps next with it, for the Patch that follows (builds
//     are serialised by the store, so one field serves), and asks the view
//     which files changed since its base.
type fpView[T any] struct {
	mu sync.Mutex
	// owner identifies which store the generations came from, compared by
	// identity.
	owner any
	store *snapshot.Store[T]
	seen  viewKey
	next  viewKey
}

// storeFor returns the store answering for owner and run at k. keyOf is the
// key a generation was stamped with; newSource starts a store's source.
func (v *fpView[T]) storeFor(owner any, run int64, k viewKey, keyOf func(T) viewKey, newSource func() snapshot.Source[T]) *snapshot.Store[T] {
	v.mu.Lock()
	defer v.mu.Unlock()
	reset := v.store == nil || v.owner != owner
	if !reset {
		if g := v.store.Current(); g != nil {
			gk := keyOf(g.Value)
			reset = g.Run != run || (gk.seq() == k.seq() && gk != k)
		}
	}
	if reset {
		v.owner = owner
		v.store = snapshot.New[T](newSource())
		v.seen = viewKey{}
	}
	if k.fp.RunID == run && k.seq() >= v.seen.seq() {
		v.seen = k
	}
	return v.store
}

// current returns the published generation, or nil.
func (v *fpView[T]) current() *snapshot.Generation[T] {
	v.mu.Lock()
	st := v.store
	v.mu.Unlock()
	if st == nil {
		return nil
	}
	return st.Current()
}

// position returns the key a build of run stamps its generation with: the
// newest a reader read before asking for it, or read now when no reader
// read one for run.
func (v *fpView[T]) position(ctx stdctx.Context, run int64, read func(stdctx.Context, int64) (viewKey, error)) (viewKey, error) {
	v.mu.Lock()
	k := v.seen
	v.mu.Unlock()
	if k.fp.RunID == run {
		return k, nil
	}
	return read(ctx, run)
}

// changedSince takes the position first (a write after it is recorded at
// its sequence or count or later, so the next patch names it even if this
// one's log read missed it), keeps it for the Patch that follows, and asks
// names for the files written since the base.
func (v *fpView[T]) changedSince(ctx stdctx.Context, run int64, read func(stdctx.Context, int64) (viewKey, error),
	names func(next viewKey) ([]int64, bool, error)) ([]int64, bool, error) {
	k, err := v.position(ctx, run, read)
	if err != nil {
		return nil, false, err
	}
	v.next = k
	return names(k)
}

// baseChanges is the Changed of a source that names its changes from the
// base value (snapshot.BaseChanger): never asked.
type baseChanges struct{}

func (baseChanges) Changed(stdctx.Context, int64, int64) ([]int64, bool, error) {
	return nil, false, nil
}

// unionFiles is the sorted union of two file lists, not ok past
// registry.MaxPatchFiles.
func unionFiles(a, b []int64) ([]int64, bool) {
	out := slices.Concat(a, b)
	slices.Sort(out)
	out = slices.Compact(out)
	return out, len(out) <= registry.MaxPatchFiles
}
