package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// express test/express.urlencoded.js requires '..' and calls mocha's global
// `before(function () {...})`. examples/mvc/controllers/pet/index.js writes
// `exports.before = function`, which sits beneath the required package; it was
// bound at medium ("multiple matches among imports"). A module sees another
// file's names only through what it imports.
func TestABareCallInAModuleNeverReachesAnotherModulesFunction(t *testing.T) {
	caller := "test/express.urlencoded.js"
	other := "examples/mvc/controllers/pet/index.js"
	idx := map[string][]registry.SymbolIndexEntry{"before": {def(1, "function", other, "before", 2)}}
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "javascript",
		Imports: []registry.Import{{Path: "..", Alias: "express", Line: 7}},
		Refs:    []registry.Reference{callRef(1, "before", model.ReceiverBare, "", 11)},
	}
	_, outs, _ := resolveOne(t, New(idx, Options{Layout: NewLayout([]string{caller, other, "index.js"}, nil)}), fr)
	if outs[1].Resolution == registry.ResolutionResolved {
		t.Fatalf("before(): %+v, want no binding to another module's function", outs[1])
	}
}

// A global a declaration file declares is in scope of every module, and a
// script (no import, no export) still shares the global scope of the page.
func TestABareCallReachesADeclaredGlobalAndAScriptsNeighbour(t *testing.T) {
	caller := "src/app.ts"
	idx := map[string][]registry.SymbolIndexEntry{"track": {def(1, "function", "types/globals.d.ts", "track", 2)}}
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "typescript",
		Imports: []registry.Import{{Path: "./util", Alias: "util", Line: 1}},
		Refs:    []registry.Reference{callRef(1, "track", model.ReceiverBare, "", 3)},
	}
	_, outs, _ := resolveOne(t, New(idx, Options{Layout: NewLayout([]string{caller, "types/globals.d.ts", "src/util.ts"}, nil)}), fr)
	if outs[1].SymbolID != 1 {
		t.Errorf("track(): %+v, want the declared global (1)", outs[1])
	}

	script := "js/page.js"
	idx = map[string][]registry.SymbolIndexEntry{"helper": {def(2, "function", "js/helpers.js", "helper", 3)}}
	fr = registry.FileRefs{
		FileID: 1, Path: script, Language: "javascript",
		Refs: []registry.Reference{callRef(1, "helper", model.ReceiverBare, "", 3)},
	}
	_, outs, _ = resolveOne(t, New(idx, Options{Layout: NewLayout([]string{script, "js/helpers.js"}, nil)}), fr)
	if outs[1].SymbolID != 2 {
		t.Errorf("helper() in a script: %+v, want the neighbouring script's global (2)", outs[1])
	}
}

// luarocks spec/build_spec.lua:468 calls `write_file`, a local alias of
// test_env.write_file; spec/util/git_repo.lua:50 has a `local function
// write_file` of its own, and the call was bound to it at medium.
func TestABareLuaCallNeverReachesAnotherFilesLocalFunction(t *testing.T) {
	caller := "spec/build_spec.lua"
	other := def(1, "function", "spec/util/git_repo.lua", "write_file", 2)
	other.Private = true
	idx := map[string][]registry.SymbolIndexEntry{"write_file": {other}}
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "lua",
		Imports: []registry.Import{
			{Path: "spec.util.test_env", Alias: "test_env", Line: 1},
			{Path: "spec.util.git_repo", Alias: "git_repo", Line: 7},
		},
		Refs: []registry.Reference{callRef(1, "write_file", model.ReceiverBare, "", 468)},
	}
	files := []string{caller, "spec/util/git_repo.lua", "spec/util/test_env.lua"}
	_, outs, _ := resolveOne(t, New(idx, Options{Layout: NewLayout(files, nil)}), fr)
	if outs[1].Resolution == registry.ResolutionResolved {
		t.Errorf("write_file(): %+v, want no binding to another file's local function", outs[1])
	}
}

// pkgs/http2 test/client_test.dart: 18 local functions `clientFun`, one per
// test closure, share one qualified name. `clientFun()` at :329 was bound at
// high to the first (:53); the one in scope is :302.
func TestADartNameDefinedSeveralTimesInTheFileIsNeverHigh(t *testing.T) {
	file := "pkgs/http2/test/client_test.dart"
	var defs []registry.SymbolIndexEntry
	for i, line := range []int{53, 120, 302, 400} {
		d := def(int64(i+1), "function", file, "clientFun", 1)
		d.Line = line
		defs = append(defs, d)
	}
	fr := registry.FileRefs{
		FileID: 1, Path: file, Language: "dart",
		Refs: []registry.Reference{callRef(1, "clientFun", model.ReceiverBare, "", 329)},
	}
	edges, outs, _ := resolveOne(t, New(map[string][]registry.SymbolIndexEntry{"clientFun": defs}, Options{}), fr)
	if outs[1].SymbolID != 3 {
		t.Errorf("clientFun(): %+v, want the nearest declaration (:302, id 3)", outs[1])
	}
	for _, e := range edges {
		if e.Confidence == model.ConfidenceHigh {
			t.Errorf("edge %+v at high: four definitions of the name are visible", e)
		}
	}
}
