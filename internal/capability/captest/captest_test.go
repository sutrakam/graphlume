package captest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestCaptestHostileEmptyFixtureStillHasACommittedRun(t *testing.T) {
	deps, run := Build(t, nil, nil, Refs{})
	if err := deps.Validate(); err != nil {
		t.Fatal(err)
	}
	if run == 0 {
		t.Fatal("no run id")
	}
	cur, err := reg(t, deps).CurrentRun(context.Background())
	if err != nil || cur == nil || cur.ID != run {
		t.Fatalf("CurrentRun = %+v, %v; want run %d", cur, err, run)
	}
}

func TestCaptestHostileSymbolBuilders(t *testing.T) {
	s := S(7, "Pay", "pay/pay.go").Export().WithKind("method").WithFQN("pay.Pay").Lines(3, 9)
	if s.ID != 7 || !s.Exported || s.Kind != "method" || s.FQN != "pay.Pay" || s.Start != 3 || s.End != 9 {
		t.Fatalf("builders lost a field: %+v", s)
	}
	if d := S(1, "A", "a.go"); d.Kind != "function" || d.FQN != "a.go#A" || d.Exported {
		t.Fatalf("defaults wrong: %+v", d)
	}
	e := E(1, 2).WithConf(model.ConfidenceLow).WithKind(model.EdgeImports)
	if e.Src != 1 || e.Dst != 2 || e.Conf != model.ConfidenceLow || e.Kind != model.EdgeImports {
		t.Fatalf("edge builders lost a field: %+v", e)
	}
	if d := E(3, 4); d.Kind != model.EdgeCalls || d.Conf != model.ConfidenceHigh {
		t.Fatalf("edge defaults wrong: %+v", d)
	}
}

func TestCaptestHostileBuildSeedsSymbolsEdgesAndRefsIntoTheRealRegistry(t *testing.T) {
	ctx := context.Background()
	syms := []Sym{
		S(1, "A", "a/a.go"),
		S(2, "B", "a/b.py").Lines(10, 20),
		{ID: 3, Name: "NoPath", Kind: ""},                           // empty path and kind fall back
		{ID: 4, Name: "Broken", Path: "x/broken.ts", Partial: true}, // a partial file
		S(5, "Odd", "x/odd.weird"),                                  // an unknown extension
	}
	edges := []Edge{E(1, 2), E(2, 1).WithConf(model.ConfidenceExact), E(1, 5).WithConf("")}
	deps, run := Build(t, syms, edges, Refs{
		Resolved: 2, Ambiguous: 1, Unresolved: 3, Pending: 1, Ignored: 1,
		Named: []NamedRef{{Name: "A", Line: 4, Resolution: registry.ResolutionResolved, Target: 1}, {Name: "Z", Path: "a/b.py", Line: 2, Resolution: registry.ResolutionUnresolved}},
	})

	for _, p := range []string{"a/a.go", "a/b.py", "x/broken.ts", "x/odd.weird"} {
		f, err := reg(t, deps).FileByPath(ctx, run, p)
		if err != nil || f == nil {
			t.Fatalf("FileByPath(%q) = %v, %v", p, f, err)
		}
	}
	broken, _ := reg(t, deps).FileByPath(ctx, run, "x/broken.ts")
	if broken.ParseStatus != model.ParseStatusPartial {
		t.Errorf("partial file has status %q", broken.ParseStatus)
	}
	ok, _ := reg(t, deps).FileByPath(ctx, run, "a/a.go")
	if ok.ParseStatus != model.ParseStatusOK || ok.Language != "go" {
		t.Errorf("ordinary file = %+v", ok)
	}
	odd, _ := reg(t, deps).FileByPath(ctx, run, "x/odd.weird")
	if odd.Language != "unknown" {
		t.Errorf("unknown extension language = %q", odd.Language)
	}
	if got := langOf("a.tsx"); got != "typescript" {
		t.Errorf("langOf(.tsx) = %q", got)
	}
	for ext, want := range map[string]string{"x.java": "java", "x.kt": "kotlin", "x.php": "php", "x.py": "python"} {
		if got := langOf(ext); got != want {
			t.Errorf("langOf(%q) = %q, want %q", ext, got, want)
		}
	}

	hits, total, err := reg(t, deps).SymbolCandidates(ctx, run, "NoPath", 5)
	if err != nil || total != 1 || len(hits) != 1 || hits[0].Kind != "function" {
		t.Fatalf("NoPath = %+v total=%d err=%v", hits, total, err)
	}
}

func TestCaptestHostileFilePathsDedupesAndAlwaysHasSyntheticFiles(t *testing.T) {
	got := filePaths([]Sym{S(1, "A", "z.go"), S(2, "B", "z.go"), {ID: 3, Name: "C"}})
	want := []string{"refs.go", "unknown.go", "z.go"}
	if len(got) != len(want) {
		t.Fatalf("filePaths = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filePaths = %v, want %v", got, want)
		}
	}
	if p := partialPaths([]Sym{{Path: "p.go", Partial: true}, {Path: "q.go"}}); !p["p.go"] || p["q.go"] {
		t.Fatalf("partialPaths = %v", p)
	}
}

func TestCaptestHostileSyntheticSmallShapeMatchesItsInfo(t *testing.T) {
	spec := SyntheticSpec{
		// 4300 symbols: the handler file calls the fixed ordinary target, sym4242.
		Symbols: 4300, LocalFan: 2, Hubs: 2, HubFan: 5, TestEvery: 5, Files: 20,
		TextFiles: 2, TextLines: 3, Entries: 3, SinkEvery: 4, HandlerFile: true, CallRefsPerFile: 2,
		Refs: Refs{Resolved: 3, Unresolved: 1},
	}
	deps, run, info := BuildSynthetic(t, spec)
	if err := deps.Validate(); err != nil {
		t.Fatal(err)
	}
	if info.Symbols < spec.Symbols || info.Edges <= 0 || info.Files != spec.Files || info.BuildIn <= 0 {
		t.Fatalf("info = %+v", info)
	}
	if info.TargetHubName == "" || info.TargetOrdinaryName == "" || info.TargetTestedName == "" {
		t.Fatalf("targets not named: %+v", info)
	}
	if info.Entries != spec.Entries || info.SinkCallers <= 0 || info.CallRefs <= 0 {
		t.Fatalf("entries/sink/call refs missing: %+v", info)
	}
	ctx := context.Background()
	hits, _, err := reg(t, deps).SymbolCandidates(ctx, run, info.TargetHubName, 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("hub %q not in the registry: %v, %v", info.TargetHubName, hits, err)
	}
	if f, err := reg(t, deps).FileByPath(ctx, run, SyntheticHandlerFile); err != nil || f == nil {
		t.Fatalf("handler file missing: %v, %v", f, err)
	}
}

func TestCaptestHostileSyntheticZeroSpecAndOnDiskPath(t *testing.T) {
	// Zero Files falls back to the default instead of dividing by nothing.
	_, _, info := BuildSynthetic(t, SyntheticSpec{Symbols: 30, LocalFan: 1, Hubs: 1, Files: 0})
	if info.Files != 1000 {
		t.Fatalf("zero Files = %d, want the 1000 default", info.Files)
	}
	path := filepath.Join(t.TempDir(), "idx.db")
	deps, run, info := BuildSynthetic(t, SyntheticSpec{Symbols: 30, LocalFan: 1, Hubs: 1, Files: 5, Path: path})
	cur, err := reg(t, deps).CurrentRun(context.Background())
	if err != nil || cur == nil || cur.ID != run || info.Symbols < 30 {
		t.Fatalf("on-disk build: %+v %v info=%+v", cur, err, info)
	}
	if d := DefaultSyntheticSpec(); d.Symbols != 100_000 || d.Files != 1000 {
		t.Fatalf("default spec drifted: %+v", d)
	}
}

func reg(t *testing.T, d capability.Deps) *registry.Registry {
	t.Helper()
	r, ok := d.Registry.(*registry.Registry)
	if !ok {
		t.Fatalf("Deps.Registry is %T, want the real *registry.Registry", d.Registry)
	}
	return r
}
