package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/store"
)

// schemaGuard remembers the schema version a long-running writer (the
// watcher) opened its index at. Another graphlume, newer or older, may
// migrate or rebuild the same index while the watcher runs; from then on
// this process no longer knows what the tables mean, so it must stop
// writing. check is run before every slice of work.
type schemaGuard struct{ want int }

func newSchemaGuard(ctx context.Context, db *sql.DB) (*schemaGuard, error) {
	v, err := store.SchemaVersion(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("read index schema version: %w", err)
	}
	return &schemaGuard{want: v}, nil
}

// check returns *store.ErrSchemaNewer when the index moved past the version
// the guard was made at, and *store.ErrSchemaOutdated when it moved back.
func (g *schemaGuard) check(ctx context.Context, db *sql.DB) error {
	if g == nil {
		return nil
	}
	v, err := store.SchemaVersion(ctx, db)
	if err != nil {
		return fmt.Errorf("read index schema version: %w", err)
	}
	switch {
	case v > g.want:
		return &store.ErrSchemaNewer{Found: v, Latest: g.want}
	case v < g.want:
		return &store.ErrSchemaOutdated{Found: v, Wanted: g.want}
	}
	return nil
}

// middleware answers a tool call with what to do once the index was migrated
// under a running server. A desktop client keeps its server through an
// upgrade of graphlume; the old one went on querying tables that had changed
// and answered "no such column", or could have answered wrongly.
func (g *schemaGuard) middleware(root, dbPath string, db *sql.DB) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method == "tools/call" {
				if err := g.check(ctx, db); schemaMoved(err) != nil {
					res := unreadable(root, dbPath, err)
					res.IsError = true
					return res, nil //nolint:nilerr // the error is the tool result the caller reads
				}
			}
			return next(ctx, method, req)
		}
	}
}

// errSchemaMoved is how a watcher reports that its index was migrated or
// rebuilt under it; it ends that watcher.
type errSchemaMoved struct {
	from, to int
	cause    error
}

func (e *errSchemaMoved) Error() string {
	return fmt.Sprintf("index format changed (v%d → v%d); restart 'graphlume watch' with the matching graphlume", e.from, e.to)
}

func (e *errSchemaMoved) Unwrap() error { return e.cause }

// schemaMoved returns an *errSchemaMoved when err says the guard saw the
// schema move, and nil otherwise.
func schemaMoved(err error) *errSchemaMoved {
	var moved *errSchemaMoved
	if errors.As(err, &moved) {
		return moved
	}
	var newer *store.ErrSchemaNewer
	if errors.As(err, &newer) {
		return &errSchemaMoved{from: newer.Latest, to: newer.Found, cause: err}
	}
	var outdated *store.ErrSchemaOutdated
	if errors.As(err, &outdated) {
		return &errSchemaMoved{from: outdated.Wanted, to: outdated.Found, cause: err}
	}
	return nil
}
