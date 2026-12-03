package pipeline

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// backlogFile is the file the backlog was kept in before it moved into the
// index (migration 0009). A file left by that version is imported once.
const backlogFile = "resolve.backlog"

// goTypesOwed was that file's first line when the Go type check was owed.
const goTypesOwed = "!gotypes"

// resolveBacklog is the run's re-resolution queue: files a step selected and
// did not reach, and the run-wide passes deferred until there are none. It is
// registry.ResolveQueue; this type adds the one-time import of the legacy
// file and keeps the pipeline's call sites short.
type resolveBacklog struct {
	reg    *registry.Registry
	runID  int64
	legacy string // the legacy file's path, or "" when there is no index directory
}

func newResolveBacklog(reg *registry.Registry, runID int64, dir string) *resolveBacklog {
	b := &resolveBacklog{reg: reg, runID: runID}
	if dir != "" {
		b.legacy = filepath.Join(dir, backlogFile)
	}
	return b
}

// load returns the queued files, oldest first, and what is owed.
func (b *resolveBacklog) load(ctx context.Context) ([]string, registry.ResolveOwed, error) {
	if b == nil {
		return nil, registry.ResolveOwed{}, nil
	}
	if err := b.importLegacy(ctx); err != nil {
		return nil, registry.ResolveOwed{}, err
	}
	return b.reg.ResolveQueue(ctx, b.runID)
}

// save replaces the queue and what is owed.
func (b *resolveBacklog) save(ctx context.Context, paths []string, owed registry.ResolveOwed) error {
	if b == nil {
		return nil
	}
	return b.reg.ReplaceResolveQueue(ctx, b.runID, paths, owed)
}

// size is how many files the queue holds.
func (b *resolveBacklog) size(ctx context.Context) int {
	p, _, _ := b.load(ctx)
	return len(p)
}

// importLegacy moves a resolve.backlog file into the queue and removes it.
func (b *resolveBacklog) importLegacy(ctx context.Context) error {
	if b.legacy == "" {
		return nil
	}
	f, err := os.Open(b.legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var paths []string
	owed := registry.ResolveOwed{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		switch line := strings.TrimSpace(sc.Text()); {
		case line == "":
		case line == goTypesOwed:
			owed.GoTypes = true
		default:
			paths = append(paths, line)
		}
	}
	_ = f.Close()
	if err := sc.Err(); err != nil {
		return err
	}
	have, had, err := b.reg.ResolveQueue(ctx, b.runID)
	if err != nil {
		return err
	}
	if err := b.reg.ReplaceResolveQueue(ctx, b.runID, append(have, paths...), had.Or(owed)); err != nil {
		return err
	}
	return os.Remove(b.legacy)
}
