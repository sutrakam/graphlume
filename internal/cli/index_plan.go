package cli

import (
	"context"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"sort"
	"text/tabwriter"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
)

// Per-file rates used when there is no earlier index to measure. They are the
// rates docs/performance.md reports for a first index on a laptop-class
// machine; an existing index replaces them with its own.
const (
	planDefaultSecondsPerFile = 0.004
	planDefaultIndexPerSource = 3.0 // index bytes per source byte
	planBaseMemory            = 96 << 20
	planMemoryPerFile         = 24 << 10
	planMemoryCeiling         = 768 << 20 // the default soft heap limit
	planExcludedKept          = 5
	planExcludedCountCap      = 200_000
	planExcludedDepth         = 3
)

// indexPlan is `index --plan` and `init --plan`: what an index of this
// repository would cover and cost, computed from a walk that writes nothing.
type indexPlan struct {
	Root      string             `json:"root"`
	Files     int                `json:"files"`
	Bytes     int64              `json:"bytes"`
	Skipped   int                `json:"skipped"`
	Languages []planLanguage     `json:"languages"`
	Indexers  []planIndexer      `json:"indexers"`
	Excluded  []planExcludedTree `json:"excluded"`
	Estimate  planEstimate       `json:"estimate"`
}

type planLanguage struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	// Proof is the best tier this language can reach with what is installed
	// now: "exact" when a compiler-backed indexer is ready, otherwise
	// "syntactic" (parsed, with references graded by confidence).
	Proof   string `json:"proof"`
	Indexer string `json:"indexer"`
	Status  string `json:"status"`
}

type planIndexer struct {
	Language string `json:"language"`
	Indexer  string `json:"indexer"`
	Found    bool   `json:"found"`
	Status   string `json:"status"`
}

type planExcludedTree struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
}

type planEstimate struct {
	Seconds     float64 `json:"seconds"`
	MemoryBytes int64   `json:"memory_bytes"`
	IndexBytes  int64   `json:"index_bytes"`
	// Basis says whether the rates are this project's own earlier index or
	// the built-in ones.
	Basis string `json:"basis"`
}

// runIndexPlan walks the repository and prints the plan. It opens nothing
// for writing and creates no file.
func runIndexPlan(ctx context.Context, out io.Writer, g *Global) error {
	cfg := g.Config()
	walker, err := fs.NewWalker(cfg.RepoRoot, cfg)
	if err != nil {
		return fmt.Errorf("prepare discovery: %w", err)
	}

	plan := indexPlan{Root: cfg.RepoRoot, Languages: []planLanguage{}, Indexers: []planIndexer{}, Excluded: []planExcludedTree{}}
	byLang := map[string]*planLanguage{}
	err = walker.WalkStream(ctx, func(d fs.Discovered) error {
		if d.Skipped {
			plan.Skipped++
			return nil
		}
		lang := d.Language
		if lang == "" {
			lang = "other"
		}
		l := byLang[lang]
		if l == nil {
			l = &planLanguage{Language: lang}
			byLang[lang] = l
		}
		l.Files++
		l.Bytes += d.SizeBytes
		plan.Files++
		plan.Bytes += d.SizeBytes
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	ix, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
	if err != nil {
		return fmt.Errorf("plan indexers: %w", err)
	}
	for _, s := range ix.Steps {
		name := string(s.Indexer)
		if s.Project.Language == indexer.LangGo {
			name = "go/types"
		}
		status := stepStatus(ix, s)
		ready := len(s.MissingTools) == 0 && !s.Blocked && !s.NeedsProvision
		if s.Project.Language == indexer.LangGo {
			// Go is proved by the built-in go/types pass, which needs the go
			// toolchain and no scip-go, so a missing or slow scip-go probe
			// does not lower the tier it can reach.
			ready = len(s.MissingTools) == 0 && !s.Excluded && ix.Accuracy != config.AccuracyFast
		}
		plan.Indexers = append(plan.Indexers, planIndexer{
			Language: string(s.Project.Language), Indexer: name, Found: ready, Status: status,
		})
		if l := byLang[string(s.Project.Language)]; l != nil && (l.Indexer == "" || (ready && l.Proof != "exact")) {
			l.Indexer, l.Status = name, status
			if ready {
				l.Proof = "exact"
			}
		}
	}
	for _, l := range byLang {
		if l.Proof == "" {
			l.Proof = "syntactic"
		}
		if l.Indexer == "" {
			l.Indexer, l.Status = "none", "no compiler indexer for this language"
		}
		plan.Languages = append(plan.Languages, *l)
	}
	sort.Slice(plan.Languages, func(i, j int) bool {
		if plan.Languages[i].Files != plan.Languages[j].Files {
			return plan.Languages[i].Files > plan.Languages[j].Files
		}
		return plan.Languages[i].Language < plan.Languages[j].Language
	})

	plan.Excluded = excludedTrees(walker, cfg.RepoRoot)
	plan.Estimate = estimatePlan(ctx, g, plan)

	if g.JSON {
		return emitJSON(out, plan)
	}
	renderIndexPlan(out, plan)
	return nil
}

// excludedTrees finds the directories the walk leaves out (index.exclude,
// ignore files, built-in defaults) and counts the files in each, largest
// first. Search stops at an excluded directory and at planExcludedDepth.
func excludedTrees(w *fs.Walker, root string) []planExcludedTree {
	trees := []planExcludedTree{}
	rt, err := os.OpenRoot(root)
	if err != nil {
		return trees
	}
	defer func() { _ = rt.Close() }()
	fsys := rt.FS()
	ignored := w.IgnorePredicate()

	var visit func(rel string, depth int)
	visit = func(rel string, depth int) {
		entries, err := iofs.ReadDir(fsys, dirOrDot(rel))
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || e.Name() == ".git" || e.Name() == IndexDir {
				continue
			}
			child := path.Join(rel, e.Name())
			if w.Excluded(child, true) || ignored(child, true) {
				n := 0
				_ = iofs.WalkDir(fsys, child, func(_ string, d iofs.DirEntry, err error) error {
					if err != nil {
						return nil //nolint:nilerr // an unreadable entry is not counted
					}
					if !d.IsDir() {
						n++
						if n >= planExcludedCountCap {
							return iofs.SkipAll
						}
					}
					return nil
				})
				if n > 0 {
					trees = append(trees, planExcludedTree{Path: child, Files: n})
				}
				continue
			}
			if depth+1 < planExcludedDepth {
				visit(child, depth+1)
			}
		}
	}
	visit("", 0)
	sort.Slice(trees, func(i, j int) bool {
		if trees[i].Files != trees[j].Files {
			return trees[i].Files > trees[j].Files
		}
		return trees[i].Path < trees[j].Path
	})
	if len(trees) > planExcludedKept {
		trees = trees[:planExcludedKept]
	}
	return trees
}

func dirOrDot(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

// estimatePlan prices the walk. An earlier committed index supplies measured
// per-file rates; without one the built-in rates apply and the basis says so.
func estimatePlan(ctx context.Context, g *Global, p indexPlan) planEstimate {
	secPerFile, idxPerFile := planDefaultSecondsPerFile, 0.0
	idxPerSource := planDefaultIndexPerSource
	basis := "built-in typical rates (no earlier index in this project to measure)"
	if m, ok := measuredRates(ctx, g); ok {
		secPerFile, idxPerFile = m.secondsPerFile, m.indexPerFile
		basis = fmt.Sprintf("this project's earlier index (%d files)", m.files)
	}
	est := planEstimate{Basis: basis}
	files := float64(p.Files)
	est.Seconds = files * secPerFile
	if est.Seconds < 0.01 {
		est.Seconds = 0.01
	}
	if idxPerFile > 0 {
		est.IndexBytes = int64(files * idxPerFile)
	} else {
		est.IndexBytes = int64(float64(p.Bytes) * idxPerSource)
	}
	if est.IndexBytes < 1 {
		est.IndexBytes = 1
	}
	est.MemoryBytes = planBaseMemory + int64(p.Files)*planMemoryPerFile
	if est.MemoryBytes > planMemoryCeiling {
		est.MemoryBytes = planMemoryCeiling
	}
	return est
}

type measured struct {
	files          int64
	secondsPerFile float64
	indexPerFile   float64
}

// measuredRates reads the committed run of an existing index, read-only.
func measuredRates(ctx context.Context, g *Global) (measured, bool) {
	dbPath := g.DBPath()
	info, err := os.Stat(dbPath)
	if err != nil {
		return measured{}, false
	}
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return measured{}, false
	}
	defer func() { _ = db.Close() }()
	var files, started, finished int64
	if db.QueryRowContext(ctx, `SELECT files_indexed, started_unix, COALESCE(finished_unix, 0) FROM index_runs WHERE committed = 1`).
		Scan(&files, &started, &finished) != nil || files <= 0 {
		return measured{}, false
	}
	m := measured{files: files, indexPerFile: float64(info.Size()) / float64(files)}
	if d := finished - started; d > 0 {
		m.secondsPerFile = float64(d) / float64(files)
	} else {
		m.secondsPerFile = planDefaultSecondsPerFile
	}
	return m, true
}

func renderIndexPlan(out io.Writer, p indexPlan) {
	_, _ = fmt.Fprintf(out, "Plan for %s (nothing was written)\n\n", p.Root)
	_, _ = fmt.Fprintf(out, "%d files to index (%s), %d skipped\n\n", p.Files, humanBytes(p.Bytes), p.Skipped)
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "LANGUAGE\tFILES\tSIZE\tPROOF\tINDEXER\tSTATUS")
	for _, l := range p.Languages {
		_, _ = fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\t%s\n", l.Language, l.Files, humanBytes(l.Bytes), l.Proof, l.Indexer, l.Status)
	}
	_ = w.Flush()
	missing := 0
	for _, i := range p.Indexers {
		if !i.Found {
			missing++
		}
	}
	if missing > 0 {
		_, _ = fmt.Fprintf(out, "\n%d compiler indexer(s) missing or blocked; 'graphlume indexers list' says what each needs.\n", missing)
	}
	if len(p.Excluded) > 0 {
		_, _ = fmt.Fprintln(out, "\nLargest excluded trees:")
		for _, e := range p.Excluded {
			_, _ = fmt.Fprintf(out, "  %s  (%d files)\n", e.Path, e.Files)
		}
	}
	_, _ = fmt.Fprintf(out, "\nEstimate: about %.1f s, %s of memory, %s of index.\nBasis: %s.\n",
		p.Estimate.Seconds, humanBytes(p.Estimate.MemoryBytes), humanBytes(p.Estimate.IndexBytes), p.Estimate.Basis)
}
