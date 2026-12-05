package tests

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Invariant: a test-shaped name in a production file is not a test. The naming
// signal used to accept a hit whose NAME looked like a test even when its file
// did not, so TestUpdateStatus in svc/conn.go was reported as a test of
// updateStatus. Checked with the floor explicitly at low so only the
// file requirement can remove it, under both switch positions.
func TestNamingSignalRejectsTestNamesInProductionFiles(t *testing.T) {
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "updateStatus", "svc/status.go").Export(),
			captest.S(2, "TestUpdateStatus", "svc/conn.go"),
			captest.S(3, "UpdateStatusTest", "src/main/java/com/acme/UpdateStatusTest2.java"),
			captest.S(4, "TestUpdateStatus", "api/naming_test.go"),
		}, nil, realisticRefs)

	for _, on := range []bool{false, true} {
		restore := engine.SwapEdgeCorrectness(on)
		rep, err := FindTestsWith(context.Background(), deps, runID, "updateStatus",
			Options{SkipGraph: true, SkipColocation: true, MinConfidence: model.ConfidenceLow})
		restore()
		if err != nil {
			t.Fatalf("FindTestsWith: %v", err)
		}
		for _, h := range rep.Tests {
			if h.FilePath != "api/naming_test.go" {
				t.Errorf("edge_correctness=%v: %s in production file %s reported as a test", on, h.Name, h.FilePath)
			}
		}
		hit(t, rep, "TestUpdateStatus")
	}
}

// Invariant: when a confidence floor is in effect, the naming and co-location
// signals respect it like the graph signal does. Both produce low-confidence
// hits (a prefix-form name, a sibling test file), and the default medium floor
// with engine.edge_correctness on must not let them through.
func TestNamingAndColocationRespectTheFloor(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "updateStatus", "svc/status.go").Export(),
			captest.S(2, "TestUpdateStatus", "api/naming_test.go"),         // exact name: medium
			captest.S(3, "TestUpdateStatus_NotFound", "api/other_test.go"), // prefix form: low
			captest.S(4, "TestHelperFlow", "svc/status_test.go"),           // sibling file only: low
		}, nil, realisticRefs)
	ctx := context.Background()

	rep, err := FindTestsWith(ctx, deps, runID, "updateStatus", Options{SkipGraph: true})
	if err != nil {
		t.Fatalf("FindTestsWith: %v", err)
	}
	for _, h := range rep.Tests {
		if !h.Confidence.AtLeast(model.ConfidenceMedium) {
			t.Errorf("default floor: %s (%s) returned at confidence %s", h.Name, h.Strongest, h.Confidence)
		}
	}
	hit(t, rep, "TestUpdateStatus")

	// An explicit low floor still sees all three.
	rep, err = FindTestsWith(ctx, deps, runID, "updateStatus",
		Options{SkipGraph: true, MinConfidence: model.ConfidenceLow})
	if err != nil {
		t.Fatalf("FindTestsWith: %v", err)
	}
	for _, name := range []string{"TestUpdateStatus", "TestUpdateStatus_NotFound", "TestHelperFlow"} {
		hit(t, rep, name)
	}
}
