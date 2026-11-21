package missed

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// BlindspotKind classifies the category of hidden or unresolved debt.
type BlindspotKind string

const (
	BlindspotUnresolvedCall    BlindspotKind = "unresolved_call"
	BlindspotUntestedCritical  BlindspotKind = "untested_critical"
	BlindspotUnmappedEndpoint  BlindspotKind = "unmapped_endpoint"
	BlindspotOrphanTable       BlindspotKind = "orphan_table"
	BlindspotMissingConfigDecl BlindspotKind = "missing_config"
	BlindspotUnparsedFile      BlindspotKind = "unparsed_file"
)

// Blindspot represents a single actionable gap in code intelligence or test safety.
type Blindspot struct {
	Kind        BlindspotKind `json:"kind"`
	Severity    string        `json:"severity"` // "high", "medium", "low"
	Target      string        `json:"target"`
	Path        string        `json:"path,omitempty"`
	Line        int           `json:"line,omitempty"`
	Description string        `json:"description"`
	Remediation string        `json:"remediation"`
}

// Options bounds the blindspot detection scan.
type Options struct {
	MaxItemsPerKind int
}

// DefaultOptions returns standard blindspot detection options.
func DefaultOptions() Options {
	return Options{
		MaxItemsPerKind: 50,
	}
}

// Report aggregates all detected blindspots across the repository.
type Report struct {
	RunID           int64                 `json:"run_id"`
	TotalBlindspots int                   `json:"total_blindspots"`
	ByKind          map[BlindspotKind]int `json:"by_kind"`
	// Capped lists the kinds whose search stopped at MaxItemsPerKind. Their
	// counts, and so TotalBlindspots, are lower bounds: "50" there means
	// "at least 50", and reporting it as the number found misled a reader of
	// a real 26,000-file repository into a total of 235.
	Capped       []BlindspotKind         `json:"capped_kinds,omitempty"`
	Blindspots   []Blindspot             `json:"blindspots"`
	Completeness capability.Completeness `json:"completeness"`
}

// unparsedBlindspots turns the files a run could not fully read into findings,
// worst first, at most limit of them.
func unparsedBlindspots(files []model.File, limit int) []Blindspot {
	type ranked struct {
		rank int
		b    Blindspot
	}
	var found []ranked
	for _, f := range files {
		reason := f.ParseReason()
		b := Blindspot{Kind: BlindspotUnparsedFile, Target: f.Path, Path: f.Path}
		switch {
		case f.ParseStatus == model.ParseStatusFailed:
			b.Severity = "high"
			b.Description = "Nothing was extracted from this file: " + orUnknown(f.ParseError)
			b.Remediation = "Read the recorded error. Definitions in this file and every edge through it are missing from answers."
			found = append(found, ranked{0, b})
		case f.ParseIncomplete():
			b.Severity = "high"
			b.Description = "The parse of this file was stopped before its end: " + orUnknown(f.ParseError)
			b.Remediation = "Definitions after the stop are missing. A file stopped on a limit can be split, or excluded if it is generated."
			found = append(found, ranked{1, b})
		case reason == model.ParseReasonTooLarge:
			b.Severity = "medium"
			b.Description = "This file is over the size limit and is not in the index: " + orUnknown(f.ParseError)
			b.Remediation = "Raise index.max_file_bytes in .graphlume.yml to include it, or leave it out if it is generated."
			found = append(found, ranked{2, b})
		case reason == model.ParseReasonSyntaxErrors:
			b.Severity = "low"
			b.Description = "The parser read this file to the end and reported " + orUnknown(f.ParseError)
			b.Remediation = "Usually a construct the grammar does not model (a macro, a preprocessor branch). " +
				"Check the reported line if a definition near it cannot be found."
			found = append(found, ranked{3, b})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].rank != found[j].rank {
			return found[i].rank < found[j].rank
		}
		return found[i].b.Path < found[j].b.Path
	})
	if limit > 0 && len(found) > limit {
		found = found[:limit]
	}
	out := make([]Blindspot, 0, len(found))
	for _, r := range found {
		out = append(out, r.b)
	}
	return out
}

func orUnknown(s string) string {
	if s == "" {
		return "no reason was recorded"
	}
	return s
}

// Detector discovers code intelligence gaps and untracked dependencies.
type Detector struct {
	reg  *registry.Registry
	caps capability.Deps
}

// NewDetector constructs a blindspot detector.
func NewDetector(reg *registry.Registry, caps capability.Deps) *Detector {
	return &Detector{
		reg:  reg,
		caps: caps,
	}
}

// Detect gathers blindspots for the specified index run.
func (d *Detector) Detect(ctx context.Context, runID int64, opts Options) (*Report, error) {
	if opts.MaxItemsPerKind <= 0 {
		opts.MaxItemsPerKind = 50
	}

	stats, _ := d.reg.ResolutionStats(ctx, runID)
	counts, _ := d.reg.Counts(ctx, runID)

	rep := &Report{
		RunID:        runID,
		ByKind:       make(map[BlindspotKind]int),
		Blindspots:   []Blindspot{},
		Completeness: capability.NewCompleteness(stats, int(counts.Symbols), false, ""),
	}

	add := func(b Blindspot) {
		rep.Blindspots = append(rep.Blindspots, b)
		rep.ByKind[b.Kind]++
	}

	files, _ := d.reg.Files(ctx, runID)
	filePaths := make(map[int64]string, len(files))
	for _, f := range files {
		filePaths[f.ID] = f.Path
	}

	// 1. Unresolved Call Sites
	unresolved, err := d.reg.UnresolvedReferences(ctx, runID, opts.MaxItemsPerKind)
	if err == nil {
		for _, u := range unresolved {
			desc := fmt.Sprintf("Call to %q could not be bound to any definition", u.Name)
			if u.Receiver != "" {
				desc = fmt.Sprintf("Call to %s.%s could not be bound", u.Receiver, u.Name)
			}
			add(Blindspot{
				Kind:        BlindspotUnresolvedCall,
				Severity:    "medium",
				Target:      u.Name,
				Path:        u.Path,
				Line:        u.Line,
				Description: desc,
				Remediation: "Verify import paths or install SCIP indexer for full external library binding.",
			})
		}
	}

	// 2. Unmapped Endpoints
	endpoints, err := d.reg.EndpointReport(ctx, runID)
	if err == nil {
		count := 0
		for _, ep := range endpoints {
			if count >= opts.MaxItemsPerKind {
				break
			}
			if ep.Handler == "" {
				add(Blindspot{
					Kind:        BlindspotUnmappedEndpoint,
					Severity:    "high",
					Target:      ep.Signature,
					Path:        ep.FilePath,
					Line:        ep.Line,
					Description: fmt.Sprintf("HTTP endpoint %q has no resolved handler symbol", ep.Signature),
					Remediation: "Ensure handler function is defined and exported in the enclosing package.",
				})
				count++
			}
		}
	}

	// 3. Orphan Database Tables
	tables, err := d.reg.TableUsageReport(ctx, runID)
	if err == nil {
		count := 0
		for _, t := range tables {
			if count >= opts.MaxItemsPerKind {
				break
			}
			if t.Readers == 0 && t.Writers == 0 {
				add(Blindspot{
					Kind:        BlindspotOrphanTable,
					Severity:    "low",
					Target:      t.Table,
					Description: fmt.Sprintf("Database table %q is declared in schema but never read or written in code", t.Table),
					Remediation: "Check if table is deprecated or accessed dynamically via unindexed queries.",
				})
				count++
			}
		}
	}

	// 4. Missing Config Declarations
	configs, err := d.reg.ConfigReport(ctx, runID)
	if err == nil {
		count := 0
		for _, c := range configs {
			if count >= opts.MaxItemsPerKind {
				break
			}
			if c.Readers > 0 && !c.Declared {
				add(Blindspot{
					Kind:        BlindspotMissingConfigDecl,
					Severity:    "high",
					Target:      c.Name,
					Path:        c.FilePath,
					Line:        c.Line,
					Description: fmt.Sprintf("Config key %q is read in code %d time(s) but not declared in any config file", c.Name, c.Readers),
					Remediation: "Add default value to .env.example or application configuration schema to prevent runtime start-up failure.",
				})
				count++
			}
		}
	}

	// 5. Files the index does not fully hold
	//
	// Worst first, so the per-kind cap drops the least serious findings and
	// never the most: a file nothing was extracted from, then a file whose
	// parse was cut short, then a file over the size limit, then a file the
	// parser read to the end with syntax errors.
	//
	// The other skips are deliberate decisions and are not blindspots: no
	// grammar claims the file (go.mod, LICENSE), discovery refused it (binary,
	// symlink), or its grammar has no definition query and it is indexed as
	// text. Reporting those made every such file a high-severity finding.
	for _, b := range unparsedBlindspots(files, opts.MaxItemsPerKind) {
		add(b)
	}

	// 6. Untested Critical Symbols
	//
	// Candidates come from ONE aggregate query, widest first, and are capped.
	// Loading every symbol in the run and counting each exported one's
	// incoming edges with its own query would cost a round trip per exported function,
	// and the whole symbol table in memory. The cap is generous relative to
	// what is reported (MaxItemsPerKind), and a symbol outside the widest few
	// hundred is by definition not the most critical untested one.
	if d.caps.Graph != nil {
		type candidate struct {
			sym      registry.SymbolHit
			path     string
			inDegree int
		}
		var candidates []candidate
		count := 0
		fanIn, ferr := d.reg.HighFanInSymbols(ctx, runID, 2, criticalCandidateCap(opts.MaxItemsPerKind))
		if ferr != nil {
			fanIn = nil
		}
		for _, s := range fanIn {
			// A helper in a test file is not production code that needs a test.
			if capability.IsTestPath(s.FilePath) {
				continue
			}
			candidates = append(candidates, candidate{
				sym:      registry.SymbolHit{ID: s.ID, Name: s.Name, FQN: s.FQN, FilePath: s.FilePath, Kind: s.Kind},
				path:     s.FilePath,
				inDegree: s.InDegree,
			})
		}

		for _, cand := range candidates {
			if count >= opts.MaxItemsPerKind {
				break
			}
			// A bounded probe, not a full discovery: this loop asks "is there
			// any test near it" of dozens of the widest symbols in the run.
			// A probe that stopped at its bound without finding one has not
			// established anything, so that symbol is skipped, never
			// reported as untested.
			hit, err := tests.FindTestsWith(ctx, d.caps, runID, cand.sym.FQN, tests.ProbeOptions())
			if err == nil && len(hit.Tests) == 0 && !hit.Inconclusive() {
				add(Blindspot{
					Kind:        BlindspotUntestedCritical,
					Severity:    "high",
					Target:      cand.sym.FQN,
					Path:        cand.path,
					Description: fmt.Sprintf("Critical symbol %q has %d incoming callers but 0 discovered tests", cand.sym.FQN, cand.inDegree),
					Remediation: "Add dedicated unit or integration test covering this entrypoint before refactoring.",
				})
				count++
			}
		}
	}

	rep.TotalBlindspots = len(rep.Blindspots)
	for kind, n := range rep.ByKind {
		if n >= opts.MaxItemsPerKind {
			rep.Capped = append(rep.Capped, kind)
		}
	}
	sort.Slice(rep.Capped, func(i, j int) bool { return rep.Capped[i] < rep.Capped[j] })
	return rep, nil
}

// criticalCandidateCap is how many high fan-in symbols are examined for
// missing tests: ten for every one that may be reported, and never fewer than
// a few hundred, so a repository whose widest symbols are all tested still
// finds the untested ones below them.
func criticalCandidateCap(maxItems int) int {
	return max(maxItems*10, 300)
}
