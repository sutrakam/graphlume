package registry

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// WithSnapshot returns a context under which this registry's reads all see the
// index as it was when the call began, and a function that ends the snapshot.
// A store that cannot hold one (a single connection) returns ctx unchanged.
func (r *Registry) WithSnapshot(ctx context.Context) (context.Context, func(), error) {
	if !r.db.CanSnapshot() {
		return ctx, func() {}, nil
	}
	tx, err := r.db.Snapshot(ctx)
	if err != nil {
		return ctx, func() {}, err
	}
	return store.WithSnapshot(ctx, tx), func() { _ = tx.Rollback() }, nil
}
