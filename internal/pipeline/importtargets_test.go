package pipeline

import (
	"context"
	"testing"
)

func TestResolveRecordsImportTargets(t *testing.T) {
	h := newHarness(t, map[string]string{
		"pkg/util.js": "export function helper() {}\n",
		"app/main.js": "import { helper } from '../pkg/util';\n\nexport function main() {\n  helper();\n}\n",
	})
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := h.reg.ImportTargetsOf(ctx, h.runID, "app/main.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Paths) != 1 || got.Paths[0] != "pkg/util.js" || got.Wide {
		t.Errorf("targets of app/main.js = %+v, want [pkg/util.js], not wide", got)
	}
	files, _ := h.reg.RunFiles(ctx, h.runID)
	var util int64
	for _, f := range files {
		if f.Path == "pkg/util.js" {
			util = f.ID
		}
	}
	ids, wide, err := h.reg.FilesImportingFiles(ctx, h.runID, []int64{util})
	if err != nil || wide || len(ids) != 1 {
		t.Errorf("FilesImportingFiles(util) = %v wide=%v err=%v, want the one importer, not wide", ids, wide, err)
	}
}
