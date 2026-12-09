package cli

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// driftReport is what doctor --drift found: edges (source, target, kind) a
// clean build of the working tree has and the live index lacks (Missing), and
// edges the live index has that a clean build does not produce (Stale), both
// grouped by edge kind.
type driftReport struct {
	Compared int                 `json:"compared"`
	Missing  map[string][]string `json:"missing"`
	Stale    map[string][]string `json:"stale"`
}

// snapshotTree copies the regular files of root into dst, leaving out .git and
// the index directory. It is the working tree as it is now, uncommitted edits
// included, so the clean build describes what the live index should describe.
func snapshotTree(root, dst string) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == IndexDir {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return writeFileAtomicMode(filepath.Join(dst, rel), data, info.Mode().Perm()|0o200)
	})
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
	if err := snapshotTree(root, tmp); err != nil {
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
