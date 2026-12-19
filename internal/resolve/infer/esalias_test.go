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

// zod's classic/schemas.ts defines `export function array(...)` and, inside
// the ZodType constructor, an object-literal method `array() {}` that the
// index records at the file's top level. `z.array(el)` names the export; the
// method is no export of the module (scip-typescript withdrew 157 such edges).
func TestANamespaceMemberIsNeverAnObjectLiteralMethod(t *testing.T) {
	caller := "src/tests/array.test.ts"
	schemas := "src/schemas.ts"
	idx := map[string][]registry.SymbolIndexEntry{"array": {
		def(20, "method", schemas, "array", 2),
		def(21, "function", schemas, "array", 2),
	}}
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "typescript",
		Imports: []registry.Import{{Path: "../schemas", Line: 1}, {Path: "../schemas", Alias: "z", Line: 1}},
		Refs:    []registry.Reference{callRef(1, "array", model.ReceiverName, "z", 5)},
	}
	_, outs, _ := resolveOne(t, New(idx, Options{Layout: NewLayout([]string{caller, schemas}, nil)}), fr)
	if outs[1].SymbolID != 21 {
		t.Fatalf("z.array(): %+v, want the exported function (21)", outs[1])
	}
}

// CommonJS exports an object literal: `module.exports = { cjsAlpha() {} }`
// and `const { cjsAlpha } = require('./lib/bag')`. With no declaration of the
// name in the module, its object-literal method is the export.
func TestACommonJSObjectLiteralMethodIsTheExportWhenAlone(t *testing.T) {
	caller := "js/app.js"
	bag := "js/lib/bag.js"
	idx := map[string][]registry.SymbolIndexEntry{"cjsAlpha": {def(30, "method", bag, "cjsAlpha", 2)}}
	fr := registry.FileRefs{
		FileID: 1, Path: caller, Language: "javascript",
		Imports: []registry.Import{{Path: "./lib/bag", Alias: ".cjsAlpha", Line: 8}},
		Refs:    []registry.Reference{callRef(1, "cjsAlpha", model.ReceiverBare, "", 17)},
	}
	_, outs, _ := resolveOne(t, New(idx, Options{Layout: NewLayout([]string{caller, bag}, nil)}), fr)
	if outs[1].SymbolID != 30 {
		t.Fatalf("cjsAlpha(): %+v, want the exported object-literal method (30)", outs[1])
	}
}
