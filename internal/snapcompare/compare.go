// Package snapcompare answers "what changed about the code between these two
// commits" from two committed indexes in the shared store: symbols and edges
// added, removed or changed, matched on stable keys (path, fqn, kind and the
// two endpoints of an edge), never on row ids or line numbers. The matching
// itself is internal/diffgraph's; this package only finds the two snapshots,
// opens them read-only and hands them over.
package snapcompare

import (
	"context"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/compat"
	"github.com/satyendrakumarsingh/graphlume/internal/diffgraph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Finder maps a commit id to the path of its committed index.
type Finder func(commit string) (string, error)

// StoreFinder finds committed indexes in the shared store of the repository at
// root.
func StoreFinder(root string) Finder {
	return func(commit string) (string, error) { return sharedstore.FindCommitted(root, commit) }
}

// Commits compares the committed index of base with that of head and reports
// what changed from base to head.
func Commits(ctx context.Context, find Finder, base, head string, opts ...diffgraph.Option) (*diffgraph.Report, error) {
	if base == "" || head == "" {
		return nil, errors.New("compare needs two commits: a base and a head")
	}
	if base == head {
		return nil, fmt.Errorf("compare: base and head are both %s", base)
	}
	baseSide, closeBase, err := openSide(ctx, find, base)
	if err != nil {
		return nil, err
	}
	defer closeBase()
	headSide, closeHead, err := openSide(ctx, find, head)
	if err != nil {
		return nil, err
	}
	defer closeHead()

	d, err := diffgraph.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("compare: %w", err)
	}
	rep, err := d.Compare(ctx, baseSide, headSide)
	if err != nil {
		return nil, fmt.Errorf("compare %s..%s: %w", base, head, err)
	}
	return rep, nil
}

func openSide(ctx context.Context, find Finder, commit string) (diffgraph.Side, func(), error) {
	path, err := find(commit)
	if err != nil {
		return diffgraph.Side{}, nil, fmt.Errorf("compare: %w", err)
	}
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	if err != nil {
		return diffgraph.Side{}, nil, fmt.Errorf("compare: open the index of %s: %w", commit, err)
	}
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		_ = db.Close()
		return diffgraph.Side{}, nil, fmt.Errorf("compare: the index of %s: %w", commit, err)
	}
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil || run == nil {
		_ = db.Close()
		return diffgraph.Side{}, nil, fmt.Errorf("compare: the index of %s has no committed run", commit)
	}
	return diffgraph.Side{Source: reg, RunID: run.ID}, func() { _ = db.Close() }, nil
}

// Contracts classifies the contract changes between the committed indexes of
// base and head: routes and exported signatures. An index keeps no file text,
// so the protobuf and SQL rules, which read it, do not run here; the report
// says so in Notes.
func Contracts(ctx context.Context, find Finder, base, head string) (compat.Report, error) {
	if base == "" || head == "" {
		return compat.Report{}, errors.New("compat needs two commits: a base and a head")
	}
	if base == head {
		return compat.Report{}, fmt.Errorf("compat: base and head are both %s", base)
	}
	var sides [2]compat.Side
	for i, commit := range []string{base, head} {
		path, err := find(commit)
		if err != nil {
			return compat.Report{}, fmt.Errorf("compat: %w", err)
		}
		db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
		if err != nil {
			return compat.Report{}, fmt.Errorf("compat: open the index of %s: %w", commit, err)
		}
		err = func() error {
			defer func() { _ = db.Close() }()
			if err := store.CheckVersion(ctx, db.DB); err != nil {
				return fmt.Errorf("compat: the index of %s: %w", commit, err)
			}
			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil || run == nil {
				return fmt.Errorf("compat: the index of %s has no committed run", commit)
			}
			sides[i], err = compat.SideFromIndex(ctx, reg, run.ID)
			return err
		}()
		if err != nil {
			return compat.Report{}, err
		}
	}
	rep := compat.Analyze(sides[0], sides[1])
	rep.Notes = append(rep.Notes, "Protobuf and SQL schema rules read file text, which an index does not keep: run 'graphlume compat --base <rev>' for them.")
	return rep, nil
}
