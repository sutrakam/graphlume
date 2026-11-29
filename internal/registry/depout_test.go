package registry

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

// A file's packed dependency edges read back as the edges themselves, as the
// whole-graph read returns them: top-level sources, edges with no evidence,
// every kind and tier, and targets in files with odd paths.
func TestPackedEdgesReadBackAsTheEdges(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	live, err := d.r.DependencyEdgeRefs(ctx, d.run, policy.DependencyKinds)
	if err != nil {
		t.Fatal(err)
	}
	byFile := map[int64][]DependencyEdgeRef{}
	var files []int64
	for _, e := range live {
		if _, ok := byFile[e.SrcFileID]; !ok {
			files = append(files, e.SrcFileID)
		}
		byFile[e.SrcFileID] = append(byFile[e.SrcFileID], e)
	}
	s, err := d.r.DependencySummaries(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got, err := s.OutEdges(ctx, append(files, d.file["misc/m00.go"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[d.file["misc/m00.go"]]; ok {
		t.Error("a file with no dependency read back with edges")
	}
	order := func(es []DependencyEdgeRef) []DependencyEdgeRef {
		out := append([]DependencyEdgeRef(nil), es...)
		sort.Slice(out, func(a, b int) bool {
			x, y := out[a], out[b]
			if x.SrcID != y.SrcID {
				return x.SrcID < y.SrcID
			}
			if x.DstID != y.DstID {
				return x.DstID < y.DstID
			}
			return x.Kind < y.Kind
		})
		return out
	}
	if len(got) != len(byFile) {
		t.Fatalf("read back %d files' edges; %d files have dependencies", len(got), len(byFile))
	}
	for f, want := range byFile {
		if !reflect.DeepEqual(order(got[f]), order(want)) {
			t.Errorf("file %d read back\n%+v\nwant\n%+v", f, order(got[f]), order(want))
		}
	}
}

// doctor's comparison finds a file whose packed edges are not its edges, and
// one whose packing is damaged.
func TestVerifyDependencySummariesFindsStalePackedEdges(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	for _, stmt := range []string{
		`UPDATE dep_file_out SET edges = (SELECT edges FROM dep_file_out WHERE file_id = ?2) WHERE file_id = ?1`,
		`UPDATE dep_file_out SET edges = x'0102' WHERE file_id = ?2`,
	} {
		if _, err := d.db.ExecContext(ctx, stmt, d.file["lone/a.go"], d.file["solo/b.go"]); err != nil {
			t.Fatal(err)
		}
	}
	diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run)
	if err != nil || !inUse {
		t.Fatalf("VerifyDependencySummaries: %v, in use %v", err, inUse)
	}
	joined := strings.Join(diff, "\n")
	if len(diff) != 2 || !strings.Contains(joined, "dep_file_out lone/a.go") || !strings.Contains(joined, "dep_file_out solo/b.go") {
		t.Fatalf("VerifyDependencySummaries = %q; want a line for lone/a.go and one for solo/b.go", diff)
	}
}
