package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// engineReport is what doctor --engine found.
type engineReport struct {
	Changed      int      `json:"changed_files"`
	V1           int      `json:"re_resolved_v1"`
	V2           int      `json:"re_resolved_v2"`
	OnlyV1       []string `json:"only_v1"`
	OnlyV2       []string `json:"only_v2"`
	DigestV1     string   `json:"digest_v1"`
	DigestV2     string   `json:"digest_v2"`
	DigestsEqual bool     `json:"digests_equal"`
}

// compareEngines copies the index twice, brings each copy up to date with one
// engine, and compares what each re-resolved and the graphs they left. The
// live index is only read. The type check and compiler restore are not run
// (Root ""): they start external tools, and both engines would run them
// identically.
func compareEngines(ctx context.Context, dbPath, root string, cfg config.Config) (engineReport, error) {
	var rep engineReport
	tmp, err := os.MkdirTemp("", "graphlume-engine-*")
	if err != nil {
		return rep, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	src, err := openReadOnlySingle(ctx, dbPath)
	if err != nil {
		return rep, fmt.Errorf("open index: %w", err)
	}
	copies := [2]string{filepath.Join(tmp, "v1.db"), filepath.Join(tmp, "v2.db")}
	for _, c := range copies {
		if _, err := src.ExecContext(ctx, `VACUUM INTO ?`, c); err != nil {
			_ = src.Close()
			return rep, fmt.Errorf("copy index: %w", err)
		}
	}
	_ = src.Close()

	var paths [2][]string
	var digests [2]string
	for i, eng := range []pipeline.Engine{pipeline.EngineV1, pipeline.EngineV2} {
		changed, reresolved, dg, err := bringUpToDate(ctx, copies[i], root, cfg, eng)
		if err != nil {
			return rep, fmt.Errorf("%s: %w", eng, err)
		}
		rep.Changed, paths[i], digests[i] = changed, reresolved, dg
	}
	rep.V1, rep.V2 = len(paths[0]), len(paths[1])
	for _, p := range paths[0] {
		if !slices.Contains(paths[1], p) {
			rep.OnlyV1 = append(rep.OnlyV1, p)
		}
	}
	for _, p := range paths[1] {
		if !slices.Contains(paths[0], p) {
			rep.OnlyV2 = append(rep.OnlyV2, p)
		}
	}
	rep.DigestV1, rep.DigestV2 = digests[0], digests[1]
	rep.DigestsEqual = digests[0] == digests[1]
	return rep, nil
}

// bringUpToDate runs one incremental pass on the index copy at dbPath under
// engine eng, and returns how many files changed, the files it re-resolved
// and the digest of what it left.
func bringUpToDate(ctx context.Context, dbPath, root string, cfg config.Config, eng pipeline.Engine) (int, []string, string, error) {
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		return 0, nil, "", err
	}
	defer func() { _ = db.Close() }()
	probe := registry.New(db)
	run, err := probe.CurrentRun(ctx)
	if err != nil {
		return 0, nil, "", fmt.Errorf("no committed run in the index: %w", err)
	}
	if run == nil {
		return 0, nil, "", errors.New("no committed run in the index: <nil>")
	}
	reg := registry.New(db, registry.WithProducerVersion(run.ProducerVersion))
	walker, err := fs.NewWalker(root, cfg)
	if err != nil {
		return 0, nil, "", err
	}
	// The run's own producer version: a changed one would make everything
	// count as changed, and the comparison is about real content changes.
	changes, err := pipeline.Diff(ctx, reg, run.ID, walker, run.ProducerVersion)
	if err != nil {
		return 0, nil, "", err
	}
	st, err := pipeline.Incremental(ctx, reg, run.ID, walker, changes,
		pipeline.IncrementalOptions{Resolve: true, Engine: eng})
	if err != nil {
		return 0, nil, "", err
	}
	dg, err := reg.RegistryDigest(ctx, run.ID)
	if err != nil {
		return 0, nil, "", err
	}
	n := 0
	for _, ch := range changes {
		if ch.Kind != pipeline.ChangeSame {
			n++
		}
	}
	return n, st.ReResolvedPaths, dg, nil
}

// writeEngineReport prints the report as the other doctor modes do.
func writeEngineReport(out interface{ Write([]byte) (int, error) }, rep engineReport) {
	_, _ = fmt.Fprintf(out, "changed files: %d\nre-resolved: v1 %d, v2 %d\nonly v1: %v\nonly v2: %v\ngraphs equal: %v\n",
		rep.Changed, rep.V1, rep.V2, rep.OnlyV1, rep.OnlyV2, rep.DigestsEqual)
}
