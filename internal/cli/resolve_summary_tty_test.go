package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// sampleSummary carries the figures of a real resolve of a large repository,
// the ones the summary layout was designed against.
func sampleSummary() resolveSummary {
	s := resolveSummary{
		Project:  "payments",
		RunID:    1,
		Duration: 2*time.Minute + 56*time.Second,
		Refs: registry.ResolutionStats{
			Total: 1932955, Resolved: 487505, Ambiguous: 431780, Unresolved: 1013642,
		},
		Pass: infer.Stats{
			ByConfidence: map[model.Confidence]int64{
				model.ConfidenceHigh: 452594, model.ConfidenceMedium: 23211, model.ConfidenceLow: 8009,
			},
			Instantiations: 35977,
			CapDropped:     86553,
			CapExceeded:    86553 + 92539,
		},
		External:  229917,
		EdgeTotal: 486829,
		EdgeTiers: map[model.Confidence]int64{
			model.ConfidenceExact: 36930, model.ConfidenceHigh: 421857,
			model.ConfidenceMedium: 21156, model.ConfidenceLow: 6886,
		},
		Access: registry.AccessBindStats{
			Total: 37585, Bound: 35509, Unbound: 1941, Edges: 29611,
			Models: 12482, ModelsBound: 12347, UnboundTables: []string{"closed_recv", "columns", "ledger"},
		},
		Config: registry.ConfigBindStats{Total: 340, Bound: 180, Unbound: 160, Edges: 166},
		Infra:  pipeline.InfraBindSummary{Units: 157, WithContext: 21, Bound: 21, Ambiguous: 2685, Edges: 80},
		Mode:   config.AccuracyAuto,
		Suggestions: []indexer.Suggestion{{
			Language: "java", Indexer: "scip-java", Files: 26,
			Adds: "compiler-proven callers and references", Command: "graphlume indexers install",
		}},
	}
	s.GoTypes.Ran = true
	s.GoTypes.Check.FilesChecked = 1286
	s.GoTypes.Check.Packages = 132
	s.GoTypes.Check.GOOS, s.GoTypes.Check.GOARCH = "darwin", "amd64"
	s.GoTypes.Check.Goroot = "/usr/local/go"
	s.GoTypes.Check.Calls, s.GoTypes.Check.Constructs, s.GoTypes.Check.Implementations = 19943, 4323, 477
	s.GoTypes.Check.Elapsed = 10 * time.Second
	s.GoTypes.Import.Edges.Upgraded, s.GoTypes.Import.Edges.Inserted = 15515, 21415
	s.GoTypes.Import.Contradicted = 477
	return s
}

func renderSummaryPlainText(t *testing.T, s resolveSummary) (colored, plain string) {
	t.Helper()
	var b bytes.Buffer
	s.render(&b, &UI{w: &b, color: true})
	return b.String(), ansiSequence.ReplaceAllString(b.String(), "")
}

func TestResolveSummaryLaysOutTheFiveSections(t *testing.T) {
	parallelTest(t)
	_, out := renderSummaryPlainText(t, sampleSummary())

	// Each line is checked whole: the point of the layout is that figures sit
	// in one right-aligned column, which a substring check would not see.
	for _, want := range []string{
		"✔ Resolved payments · revision 1  (completed in 2m56s)",
		"  Total references:        1,932,955",
		"    ├── Bound this pass:     483,814  (452,594 high · 23,211 medium · 8,009 low)",
		"    └── Type instantiations:  35,977  (constructors bound to target types)",
		"  ▲ Ambiguous:               431,780  (86,553 hit candidate cap; 92,539 narrowed by receiver)",
		"  ○ Unresolved:            1,013,642  (229,917 confirmed external stdlib/dependency calls)",
		"    └── no definition of that name is indexed: code outside this repository, or not extracted",
		"◆ Graph Relationships & Provenance (486,829 edges total)",
		"  ● exact:                    36,930   ( 7.6%)  compiler type-checked (go/types)",
		"  ● high:                    421,857   (86.7%)  unique identifier & receiver match",
		"  ● low:                       6,886   ( 1.4%)  broad identifier match",
		"  ├── Data Access:            37,585 statements · 35,509 bound to tables · 29,611 edges",
		"  │   ├── ORM models:         12,482 cross-file models (12,347 resolved to schema)",
		"  │   └── Undeclared:          1,941 queries target unmigrated tables (closed_recv, columns, ...)",
		"  ├── Config Usage:              340 reads · 180 bound to keys · 166 edges",
		"  │   └── 160 reads target keys not found in declared config files",
		"  │       ↳ Inspect keys:      graphlume config",
		"  └── Deployment & Infra:        157 units · 21 build contexts · 80 edges",
		"      └── 2,685 endpoints matched multiple services",
		"          ↳ Disambiguate:      graphlume infra",
		"  ✔ Go (built-in go/types):  1,286 files in 132 packages · darwin/amd64 (10s)",
		"    ├── Proven edges:        19,943 calls · 4,323 constructs · 477 interface implementations",
		"    ├── Compiler upgrades:   15,515 edges upgraded to exact · 21,415 new proven edges",
		"    └── Disproved:              477 heuristic edges disproved and withdrawn by compiler",
		"  ⚠ Java: graded, not proven (26 files parsed only with heuristic edges)",
		"    └── Install command:     graphlume indexers install",
	} {
		if !containsLine(out, want) {
			t.Errorf("missing line:\n%q\nin:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "  ✔ Resolved:                487,505  [") || !strings.Contains(out, "] 53.0% of defined symbols") {
		t.Errorf("resolved line lacks the aligned figure or the binding-rate bar:\n%s", out)
	}

	// The sections come in the designed order.
	last := -1
	for _, title := range []string{
		"◆ Reference Binding", "◆ Graph Relationships & Provenance", "◆ System Topology & Context",
		"◆ Compiler Ground Truth", "◆ Recommended Action",
	} {
		i := strings.Index(out, title)
		if i < 0 || i < last {
			t.Fatalf("section %q missing or out of order:\n%s", title, out)
		}
		last = i
	}
}

func TestResolveSummaryCommandsAreChips(t *testing.T) {
	parallelTest(t)
	colored, _ := renderSummaryPlainText(t, sampleSummary())
	for _, cmd := range []string{"graphlume config", "graphlume infra", "graphlume indexers install"} {
		if !strings.Contains(colored, ansiBold+ansiBrightCyan+cmd+ansiReset) {
			t.Errorf("%q is not drawn as a command chip", cmd)
		}
	}
}

func TestResolveSummaryQuietDropsOnlyTheRecommendations(t *testing.T) {
	parallelTest(t)
	s := sampleSummary()
	s.Quiet = true
	_, out := renderSummaryPlainText(t, s)
	if strings.Contains(out, "Recommended Action") {
		t.Errorf("--quiet still printed recommendations:\n%s", out)
	}
	if !strings.Contains(out, "◆ Reference Binding") {
		t.Errorf("--quiet dropped the summary itself:\n%s", out)
	}
}

func TestResolveSummaryOmitsEmptySections(t *testing.T) {
	parallelTest(t)
	s := sampleSummary()
	s.Access, s.Config, s.Infra = registry.AccessBindStats{}, registry.ConfigBindStats{}, pipeline.InfraBindSummary{}
	s.Mode = config.AccuracyFast
	s.Suggestions = nil
	_, out := renderSummaryPlainText(t, s)
	for _, gone := range []string{"System Topology", "Compiler Ground Truth", "Recommended Action"} {
		if strings.Contains(out, gone) {
			t.Errorf("printed an empty %q section:\n%s", gone, out)
		}
	}
	// With no compiler run in this pass, the exact tier names no source.
	if !containsLine(out, "  ● exact:                    36,930   ( 7.6%)  compiler type-checked") {
		t.Errorf("exact tier claims a source that did not run:\n%s", out)
	}
}

func TestResolveSummarySingularCounts(t *testing.T) {
	parallelTest(t)
	s := sampleSummary()
	s.Config = registry.ConfigBindStats{Total: 1, Unbound: 1}
	s.GoTypes.Check.FilesChecked, s.GoTypes.Check.Packages = 1, 1
	_, out := renderSummaryPlainText(t, s)
	for _, want := range []string{
		"  ├── Config Usage:                1 read · 0 bound to keys · 0 edges",
		"  │   └── 1 read targets a key not found in declared config files",
		"  ✔ Go (built-in go/types):  1 file in 1 package · darwin/amd64 (10s)",
	} {
		if !containsLine(out, want) {
			t.Errorf("missing line:\n%q\nin:\n%s", want, out)
		}
	}
}

func TestVisibleWidthIgnoresColour(t *testing.T) {
	parallelTest(t)
	if got := visibleWidth(ansiBold + ansiGreen + "✔ ok" + ansiReset); got != 4 {
		t.Errorf("visibleWidth = %d, want 4", got)
	}
	if got := alignFigure(ansiYellow+"▲"+ansiReset+" A:", "12", 10); ansiSequence.ReplaceAllString(got, "") != "▲ A:    12" {
		t.Errorf("alignFigure = %q", ansiSequence.ReplaceAllString(got, ""))
	}
}

func containsLine(out, line string) bool {
	for _, l := range strings.Split(out, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

func TestRecommendedActionNamesLanguagesOncePerCommand(t *testing.T) {
	parallelTest(t)
	s := sampleSummary()
	s.Suggestions = []indexer.Suggestion{
		{Language: indexer.LangJava, Indexer: indexer.SCIPJava, Files: 26, Command: "graphlume indexers install"},
		{Language: indexer.LangPython, Indexer: indexer.SCIPPython, Files: 9504, Command: "graphlume indexers install"},
		{Language: indexer.LangTypeScript, Indexer: indexer.SCIPTypeScript, Files: 7681, Command: "graphlume indexers install"},
	}
	_, out := renderSummaryPlainText(t, s)
	if !containsLine(out, "  ⚠ Java, Python and TypeScript: graded, not proven (17,211 files parsed only with heuristic edges)") {
		t.Errorf("languages not named once:\n%s", out)
	}
	if strings.Count(out, "Install command:") != 1 {
		t.Errorf("install command repeated:\n%s", out)
	}
}
