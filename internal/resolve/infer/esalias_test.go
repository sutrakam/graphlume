package infer

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// barrelCandidates is a candidate map that also serves ECMAScript export rows.
type barrelCandidates struct {
	mapCandidates
	dirs map[string]registry.FileDirectives
}

func (b barrelCandidates) Directives(_ context.Context, lang string) (map[string]registry.FileDirectives, error) {
	if lang != "typescript" {
		return nil, nil
	}
	return b.dirs, nil
}

// `import * as z from "zod/v4"` inside zod, then `z.string()`. The alias names
// src/v4/index.ts, which defines nothing and passes on ./classic/index.js,
// which passes on ./schemas.js. src/v4/mini/schemas.ts also defines a
// module-level `string`, so "the one definition beneath v4" is no answer; the
// index's own `export *` chain is, and the scip-typescript import agrees.
func TestANamespaceAliasFollowsTheTargetsExportChain(t *testing.T) {
	caller := "packages/zod/src/v4/classic/tests/string.test.ts"
	classic := "packages/zod/src/v4/classic/schemas.ts"
	mini := "packages/zod/src/v4/mini/schemas.ts"
	idx := map[string][]registry.SymbolIndexEntry{"string": {
		def(10, "function", classic, "string", 2),
		def(11, "function", mini, "string", 3),
	}}
	dirs := map[string]registry.FileDirectives{
		"packages/zod/src/v4/index":         {Exports: []string{"./classic/index.js"}},
		"packages/zod/src/v4/classic/index": {Exports: []string{"./schemas.js"}},
		"packages/zod/src/v4/mini/index":    {Exports: []string{"./schemas.js"}},
	}
	files := []string{caller, classic, mini, "packages/zod/src/v4/index.ts",
		"packages/zod/src/v4/classic/index.ts", "packages/zod/src/v4/mini/index.ts"}
	layout := NewLayout(files, nil)
	layout.SetScriptAliases([]ScriptAlias{{Project: "packages/zod", Pattern: "zod/v4", Targets: []string{"packages/zod/src/v4/index.ts"}}})
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "typescript",
		Imports: []registry.Import{{Path: "zod/v4", Line: 1}, {Path: "zod/v4", Alias: "z", Line: 1}},
		Refs:    []registry.Reference{callRef(1, "string", model.ReceiverName, "z", 5)},
	}
	r := NewStreaming(barrelCandidates{mapCandidates(idx), dirs}, Options{Layout: layout})
	_, outs, _ := resolveOne(t, r, fr)
	if outs[1].Resolution != registry.ResolutionResolved || outs[1].SymbolID != 10 {
		t.Fatalf("z.string(): %+v, want resolved to classic/schemas.ts (10)", outs[1])
	}
}

