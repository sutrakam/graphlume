package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestTSXReceiverTyped(t *testing.T) {
	t.Parallel()

	if got := parse.TierFor("tsx"); got != parse.TierTyped {
		t.Errorf("parse.TierFor(\"tsx\") = %q, want %q", got, parse.TierTyped)
	}

	svc := def(1, "class", "src/Service.tsx", "Service", 1)
	svc.Language = "tsx"
	run := def(2, "method", "src/Service.tsx", "Service.run", 1)
	run.Language = "tsx"
	otherRun := def(3, "method", "src/Other.tsx", "Other.run", 2)
	otherRun.Language = "tsx"

	idx := index(svc, run, otherRun)
	r := New(idx, Options{Layout: NewLayout([]string{"src/Service.tsx", "src/Other.tsx", "src/App.tsx"}, []string{"src"})})
	es, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID:   10,
		Path:     "src/App.tsx",
		Language: "tsx",
		Imports:  []registry.Import{{Path: "./Service"}},
		Symbols:  within(99, "src/App.tsx", "App"),
		Refs:     []registry.Reference{callRef(1, "run", model.ReceiverType, "Service", 7)},
	})

	if len(es) != 1 || es[0].DstID != 2 || es[0].Confidence != model.ConfidenceHigh {
		t.Errorf("s.run() in .tsx: got edges %+v, want 1 high-confidence edge to Service.run (id 2)", es)
	}
}
