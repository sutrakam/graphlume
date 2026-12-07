package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestNameSegmentsSplitsLikeReresolution(t *testing.T) {
	got := NameSegments(`fooBar.baz::Qux<T>(*p)/x-y$z@w&v,"u"`)
	want := []string{"foobar", "baz", "qux", "t", "p", "x", "y", "z", "w", "v", "u"}
	if !slices.Equal(got, want) {
		t.Errorf("NameSegments = %v, want %v", got, want)
	}
}

// segmentFixture: a.go references receivers fooBar.baz and http.Client and imports
// lib/foo-utils as fu, written through ReplaceFileReferences (the incremental path).
func segmentFixture(t *testing.T) (*Registry, int64, int64) {
	t.Helper()
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	fileID := fileRowID(t, r, runID, "a.go")
	refs := []Reference{
		{Name: "run", Kind: "call", Receiver: "fooBar.baz", Line: 1, Col: 1},
		{Name: "Do", Kind: "call", Receiver: "http.Client", Line: 2, Col: 1},
	}
	if err := r.ReplaceFileReferences(ctx, runID, fileID, refs, []Import{{Path: "lib/foo-utils", Alias: "fu", Line: 1}}); err != nil {
		t.Fatal(err)
	}
	return r, runID, fileID
}

func TestReceiversWithSegmentsFindsWhatTheScanFinds(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := segmentFixture(t)
	got, err := r.ReceiversWithSegments(ctx, runID, []string{"foobar"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"fooBar.baz"}) {
		t.Errorf("receivers with foobar = %v, want [fooBar.baz]", got)
	}
	imps, err := r.ImportRowsWithSegments(ctx, runID, []string{"utils"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(imps, []ImportRow{{Path: "lib/foo-utils", Alias: "fu"}}) {
		t.Errorf("imports with utils = %v", imps)
	}
	if imps, _ = r.ImportRowsWithSegments(ctx, runID, []string{"fu"}); len(imps) != 1 {
		t.Errorf("an alias segment finds its import: got %v", imps)
	}
}

func TestSegmentIndexFollowsIncrementalWrites(t *testing.T) {
	ctx := context.Background()
	r, runID, fileID := segmentFixture(t)
	if _, err := r.ReceiversWithSegments(ctx, runID, []string{"x"}); err != nil { // builds the index
		t.Fatal(err)
	}
	if err := r.ReplaceFileReferences(ctx, runID, fileID,
		[]Reference{{Name: "Go", Kind: "call", Receiver: "new.Thing", Line: 3, Col: 1}},
		[]Import{{Path: "pkg/widgets", Line: 2}}); err != nil {
		t.Fatal(err)
	}
	got, _ := r.ReceiversWithSegments(ctx, runID, []string{"thing"})
	if !slices.Equal(got, []string{"new.Thing"}) {
		t.Errorf("a receiver written after the build: got %v, want [new.Thing]", got)
	}
	imps, _ := r.ImportRowsWithSegments(ctx, runID, []string{"widgets"})
	if len(imps) != 1 {
		t.Errorf("an import written after the build: got %v", imps)
	}
}

func TestStaleSegmentsSelectNoFile(t *testing.T) {
	ctx := context.Background()
	r, runID, fileID := segmentFixture(t)
	_, _ = r.ReceiversWithSegments(ctx, runID, []string{"x"})
	// Re-index a.go with no references: ReplaceFile clears the file's references
	// and imports (ReplaceFileReferences is insert-only, a no-op for none).
	a := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1)}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, a, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.ReplaceFileReferences(ctx, runID, fileID, nil, nil); err != nil {
		t.Fatal(err)
	}
	stale, _ := r.ReceiversWithSegments(ctx, runID, []string{"foobar"})
	ids, err := r.FilesWithReceivers(ctx, runID, stale)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("a stale receiver selected files %v", ids)
	}
}

func TestWriterInvalidatesTheSegmentIndex(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, recv string) {
		w, err := r.NewWriter(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: path})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.AddReference(ctx, fid, Reference{Name: "m", Kind: "call", Receiver: recv, Line: 1, Col: 1}); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "alpha.One")
	if got, _ := r.ReceiversWithSegments(ctx, run.ID, []string{"alpha"}); len(got) != 1 {
		t.Fatalf("first build: %v", got)
	}
	write("b.go", "beta.Two")
	if got, _ := r.ReceiversWithSegments(ctx, run.ID, []string{"beta"}); !slices.Equal(got, []string{"beta.Two"}) {
		t.Errorf("a receiver a Writer added after the build: got %v, want [beta.Two]", got)
	}
}

// A lookup between two of one Writer's batches rebuilds the index and sets
// the marker; the Writer's later batches must clear it again.
func TestWriterInvalidatesTheSegmentIndexInEveryBatch(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	write := func(path, recv string) {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: path})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.AddReference(ctx, fid, Reference{Name: "m", Kind: "call", Receiver: recv, Line: 1, Col: 1}); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "alpha.One")
	if got, _ := r.ReceiversWithSegments(ctx, run.ID, []string{"alpha"}); len(got) != 1 {
		t.Fatalf("build between batches: %v", got)
	}
	write("b.go", "beta.Two")
	if got, _ := r.ReceiversWithSegments(ctx, run.ID, []string{"beta"}); !slices.Equal(got, []string{"beta.Two"}) {
		t.Errorf("a receiver the same Writer added in a later batch: got %v, want [beta.Two]", got)
	}
}
