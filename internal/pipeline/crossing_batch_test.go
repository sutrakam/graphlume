package pipeline

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

// scopedSelectionPerName is scopedSelection as it was before its lookups were
// batched: three or four indexed queries for each scoped name. The oracle the
// batched form must agree with, id for id and in the same order.
func scopedSelectionPerName(ctx context.Context, reg *registry.Registry, runID int64, layouts []*infer.Layout,
	byID map[int64]registry.FileRef, scoped []scopedName) ([]int64, error) {
	var out []int64
	byPath := make(map[string]int64, len(byID))
	for id, f := range byID {
		byPath[f.Path] = id
	}
	for _, sn := range scoped {
		refs, err := reg.FilesReferencingNames(ctx, runID, []string{sn.name})
		if err != nil {
			return nil, err
		}
		importKeys := map[string]struct{}{}
		var receivers []string
		for _, o := range sn.origin {
			for _, k := range importKeysOf(o) {
				importKeys[k] = struct{}{}
			}
			receivers = append(receivers, strings.ToLower(strings.TrimSuffix(path.Base(o), path.Ext(o))))
		}
		var originIDs []int64
		heuristic := false
		for _, o := range sn.origin {
			if id, ok := byPath[o]; ok {
				originIDs = append(originIDs, id)
			} else {
				heuristic = true
			}
			if passThroughExts[strings.ToLower(path.Ext(o))] || strings.HasSuffix(o, ".dart") {
				heuristic = true
			}
		}
		exact, wide, err := reg.FilesImportingFiles(ctx, runID, originIDs)
		if err != nil {
			return nil, err
		}
		imp := map[int64]bool{}
		for _, id := range exact {
			imp[id] = true
		}
		if wide || heuristic {
			heur, err := filesImporting(ctx, reg, runID, byID, nil, nil, nil, importKeys)
			if err != nil {
				return nil, err
			}
			for _, id := range heur {
				imp[id] = true
			}
		}
		hit, err := reg.ReceiversWithSegments(ctx, runID, receivers)
		if err != nil {
			return nil, err
		}
		rids, err := reg.FilesWithReceivers(ctx, runID, hit)
		if err != nil {
			return nil, err
		}
		recv := map[int64]bool{}
		for _, id := range rids {
			recv[id] = true
		}
		for _, id := range refs {
			if imp[id] || recv[id] || inScopeOfAny(layouts, byID[id].Path, sn.origin) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// TestScopedSelectionBatchedMatchesPerName: the scoped selection reads each
// name's referencing files, its origins' importers and its stems' receivers
// out of one batched lookup each; the files it selects, and their order, are
// those the one-name-at-a-time lookups select, over names that share origins,
// names with several origins, an origin that is not a file of the run
// (deleted), a header origin (the heuristic half), and a name nothing
// references.
func TestScopedSelectionBatchedMatchesPerName(t *testing.T) {
	h := newHarness(t, map[string]string{
		"pkg/util.js":     "export function helper() {}\nexport function other() {}\n",
		"pkg/store.js":    "export class Store { save() {} }\nexport function helper() {}\n",
		"app/main.js":     "import { helper } from '../pkg/util';\nimport { Store } from '../pkg/store';\n\nexport function main() {\n  helper();\n  const s = new Store();\n  s.save();\n  util.other();\n}\n",
		"app/side.js":     "import { other } from '../pkg/util';\n\nexport function side() {\n  other();\n  store.save();\n}\n",
		"lib/far.js":      "export function far() {\n  helper();\n  save();\n}\n",
		"native/api.h":    "int helper(void);\n",
		"native/use.c":    "#include \"api.h\"\nint run(void) { return helper(); }\n",
		"py/models.py":    "class Model:\n    def save(self):\n        pass\n",
		"py/views.py":     "from models import Model\n\ndef view():\n    m = Model()\n    m.save()\n    models.helper()\n",
		"py/unrelated.py": "def nothing():\n    return 1\n",
	})
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	files, err := h.reg.RunFiles(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]registry.FileRef{}
	var paths []string
	for _, f := range files {
		byID[f.ID] = f
		paths = append(paths, f.Path)
	}
	layouts := []*infer.Layout{infer.NewLayout(paths, nil)}
	scoped := []scopedName{
		{name: "helper", origin: []string{"pkg/util.js", "pkg/store.js"}},
		{name: "other", origin: []string{"pkg/util.js"}},
		{name: "save", origin: []string{"pkg/store.js", "py/models.py"}},
		{name: "Store", origin: []string{"pkg/store.js"}},
		{name: "helper", origin: []string{"native/api.h"}},
		{name: "far", origin: []string{"gone/deleted.js"}},
		{name: "nobodyCallsThis", origin: []string{"py/unrelated.py"}},
		{name: "Model", origin: []string{"py/models.py"}},
	}
	want, err := scopedSelectionPerName(ctx, h.reg, h.runID, layouts, byID, scoped)
	if err != nil {
		t.Fatal(err)
	}
	got, err := scopedSelection(ctx, h.reg, h.runID, layouts, byID, scoped)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("batched scoped selection = %v, one name at a time = %v", got, want)
	}
	if len(want) == 0 {
		t.Error("the oracle selected nothing; the fixture does not exercise the selection")
	}
	// Each name alone, too: the batch must not let one name's lookups leak
	// into another's answer.
	for _, sn := range scoped {
		one := []scopedName{sn}
		w, err := scopedSelectionPerName(ctx, h.reg, h.runID, layouts, byID, one)
		if err != nil {
			t.Fatal(err)
		}
		g, err := scopedSelection(ctx, h.reg, h.runID, layouts, byID, one)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(g, w) {
			t.Errorf("%s from %v: batched = %v, per name = %v", sn.name, sn.origin, g, w)
		}
	}
}
