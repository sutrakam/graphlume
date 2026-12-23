package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// luarocks spec/unit/dir_spec.lua: `local test_env = require("spec.util.test_env")`,
// `local P = test_env.P`, then `P(...)`. test_env.lua declares `local function
// P` and hands it out with `test_env.P = P`. The call lost its edge when bare
// calls stopped reaching other files' local functions; 53 such calls of P and
// V in luarocks' specs were all correct. The parser records the local as a
// member row of the module (".P"), and the call binds through it: to the local
// function at medium, to a function declared on the table at high, and never
// to a local function of another required module (git_repo's write_file).
func TestABareLuaCallOfALocalTakenFromARequiredModuleBindsToThatModule(t *testing.T) {
	caller := "spec/unit/dir_spec.lua"
	p := def(1, "function", "spec/util/test_env.lua", "P", 2)
	p.Private = true
	other := def(2, "function", "spec/util/git_repo.lua", "write_file", 3)
	other.Private = true
	onTable := def(3, "function", "spec/util/test_env.lua", "write_file", 2)
	runLocal := def(4, "function", "spec/util/test_env.lua", "run_luarocks", 2)
	idx := map[string][]registry.SymbolIndexEntry{"P": {p}, "write_file": {other, onTable}, "run_luarocks": {runLocal}}
	files := []string{caller, "spec/util/test_env.lua", "spec/util/git_repo.lua", "spec/other_spec.lua"}
	r := New(idx, Options{Layout: NewLayout(files, nil)})

	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "lua",
		Imports: []registry.Import{
			{Path: "spec.util.test_env", Alias: "test_env", Line: 1},
			{Path: "spec.util.git_repo", Alias: "git_repo", Line: 2},
			{Path: "spec.util.test_env", Alias: ".P", Line: 3},
			{Path: "spec.util.test_env", Alias: ".write_file", Line: 4},
			{Path: "spec.util.test_env", Alias: ".run=run_luarocks", Line: 5},
		},
		Refs: []registry.Reference{
			callRef(1, "P", model.ReceiverBare, "", 47),
			callRef(2, "write_file", model.ReceiverBare, "", 48),
			callRef(3, "run", model.ReceiverBare, "", 49),
		},
	}
	edges, outs, _ := resolveOne(t, r, fr)
	if outs[1].SymbolID != 1 {
		t.Errorf("P(): %+v, want test_env.lua's local P (1)", outs[1])
	}
	if outs[2].SymbolID != 3 {
		t.Errorf("write_file(): %+v, want test_env.write_file (3), not git_repo's local", outs[2])
	}
	if outs[3].SymbolID != 4 {
		t.Errorf("run(): %+v, want test_env.run_luarocks (4), the field the local renames", outs[3])
	}
	for _, e := range edges {
		want := model.ConfidenceHigh
		if e.DstID == 1 {
			want = model.ConfidenceMedium // `test_env.P = P` is not recorded
		}
		if e.Confidence != want {
			t.Errorf("edge %+v: confidence %s, want %s", e, e.Confidence, want)
		}
	}

	// No member row: the local function of another file stays out of reach.
	fr = registry.FileRefs{
		FileID: 4, Path: "spec/other_spec.lua", Language: "lua",
		Imports: []registry.Import{{Path: "spec.util.test_env", Alias: "test_env", Line: 1}},
		Refs:    []registry.Reference{callRef(1, "P", model.ReceiverBare, "", 5)},
	}
	_, outs, _ = resolveOne(t, r, fr)
	if outs[1].Resolution == registry.ResolutionResolved {
		t.Errorf("P() with no `local P = test_env.P`: %+v, want no binding", outs[1])
	}
}
