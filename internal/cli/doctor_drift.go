package cli

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// driftReport is what doctor --drift found: edges (source, target, kind) a
// clean build of the working tree has and the live index lacks (Missing), and
// edges the live index has that a clean build does not produce (Stale), both
// grouped by edge kind.
type driftReport struct {
	Compared int                 `json:"compared"`
	Missing  map[string][]string `json:"missing"`
	Stale    map[string][]string `json:"stale"`

	// edges is every edge of the clean build, "KIND\x00src -> dst".
	edges map[string]string
}

// snapshotTree copies into dst exactly the files the indexer would index under
// root: it asks the same walker, so .gitignore and .graphlumeignore rules, the
// configured excludes, hidden paths, build outputs and the walker's file-size
// cap all apply, and a vendored, binary or oversized file is never copied.
// Symlinks are not followed or copied, because the indexer records a symlink as
// skipped and never reads through it, so the live index has nothing for one.
// Files are streamed, never held whole in memory. The repository config file is
// copied too, so the clean build runs under the same settings. It is the working
// tree as it is now, uncommitted edits included.
func snapshotTree(ctx context.Context, root, dst string) error {
	cfg, err := config.Load(root)
	if err != nil {
		return err
	}
	walker, err := fs.NewWalker(root, cfg, fs.WithDeferredHash())
	if err != nil {
		return err
	}
	var paths []string
	if err := walker.WalkStream(ctx, func(d fs.Discovered) error {
		if !d.Skipped {
			paths = append(paths, d.Path)
		}
		return nil
	}); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(root, config.RepoConfigName)); err == nil {
		paths = append(paths, config.RepoConfigName)
	}
	for _, rel := range paths {
		if err := copyRegular(filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	return nil
}

// copyRegular streams one regular file to dst, creating parent directories. A
// file that is no longer regular (replaced by a symlink since the walk) is left
// out.
func copyRegular(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), ".snap-*")
	if err != nil {
		return err
	}
	name := out.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(info.Mode().Perm() | 0o200); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(name, dst)
}

// edgeTriples reads the distinct (source, target, kind) triples of the
// committed run, naming each end by file and fully qualified name.
func edgeTriples(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `
SELECT DISTINCT e.kind, sf.path || '::' || s.fqn, df.path || '::' || d.fqn
FROM edges e
JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
WHERE e.index_run_id = (SELECT id FROM index_runs WHERE committed = 1)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var kind, src, dst string
		if err := rows.Scan(&kind, &src, &dst); err != nil {
			return nil, err
		}
		out[kind+"\x00"+src+" -> "+dst] = kind
	}
	return out, rows.Err()
}

// auditDrift snapshots the working tree under root, builds it clean in a
// temporary project, and compares its edges with the live index at dbPath.
func auditDrift(ctx context.Context, root, dbPath string) (driftReport, error) {
	rep := driftReport{Missing: map[string][]string{}, Stale: map[string][]string{}}
	tmp, err := os.MkdirTemp("", "graphlume-drift-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := snapshotTree(ctx, root, tmp); err != nil {
		return rep, fmt.Errorf("snapshot the working tree: %w", err)
	}
	clean := NewRoot()
	clean.SetOut(io.Discard)
	clean.SetErr(io.Discard)
	clean.SetArgs([]string{"--project", tmp, "--quiet", "init", "--index"})
	if err := clean.ExecuteContext(ctx); err != nil {
		return rep, fmt.Errorf("clean build: %w", err)
	}

	liveDB, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return rep, fmt.Errorf("open index: %w", err)
	}
	defer func() { _ = liveDB.Close() }()
	cleanDB, err := openReadOnly(ctx, projectIndexPath(tmp))
	if err != nil {
		return rep, fmt.Errorf("open clean index: %w", err)
	}
	defer func() { _ = cleanDB.Close() }()
	live, err := edgeTriples(ctx, liveDB.DB)
	if err != nil {
		return rep, err
	}
	fresh, err := edgeTriples(ctx, cleanDB.DB)
	if err != nil {
		return rep, err
	}
	rep.Compared = len(fresh)
	rep.edges = fresh
	for k, kind := range fresh {
		if _, ok := live[k]; !ok {
			rep.Missing[kind] = append(rep.Missing[kind], k[len(kind)+1:])
		}
	}
	for k, kind := range live {
		if _, ok := fresh[k]; !ok {
			rep.Stale[kind] = append(rep.Stale[kind], k[len(kind)+1:])
		}
	}
	for _, m := range []map[string][]string{rep.Missing, rep.Stale} {
		for _, v := range m {
			sort.Strings(v)
		}
	}
	return rep, nil
}

func (r driftReport) drifted() bool { return len(r.Missing)+len(r.Stale) > 0 }

func writeDriftReport(out io.Writer, r driftReport) {
	if !r.drifted() {
		_, _ = fmt.Fprintf(out, "No drift: the live index has all %d edges a clean build of the working tree produces, and no others.\n", r.Compared)
		return
	}
	for _, sec := range []struct {
		title string
		m     map[string][]string
	}{{"missing from the live index", r.Missing}, {"stale in the live index", r.Stale}} {
		kinds := make([]string, 0, len(sec.m))
		for k := range sec.m {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			_, _ = fmt.Fprintf(out, "%d %s edges %s:\n", len(sec.m[k]), k, sec.title)
			for _, e := range sec.m[k] {
				_, _ = fmt.Fprintf(out, "  %s\n", e)
			}
		}
	}
}
