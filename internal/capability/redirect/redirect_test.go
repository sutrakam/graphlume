package redirect

import (
	"context"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// index builds a committed run holding files, with the given header rows
// attached to the generated ones.
func index(t *testing.T, files []string, headers map[string][]registry.GeneratedFrom) (*registry.Registry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range files {
		id, err := w.AddFile(ctx, &model.File{Path: p, ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.AddGeneratedFrom(ctx, id, headers[p]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID
}

func src(gen, path string, line int) registry.GeneratedFrom {
	return registry.GeneratedFrom{Generator: gen, SourcePath: path, MarkerLine: 1, SourceLine: line}
}

// TestRedirectResolutionOrder: each rule of the package comment, in order,
// with the confidence it earns, and the cases where nothing is chosen.
func TestRedirectResolutionOrder(t *testing.T) {
	headers := map[string][]registry.GeneratedFrom{
		// protoc run from the root: the path as written.
		"gen/a.pb.go": {src("protoc-gen-go", "proto/a.proto", 4)},
		// mockgen beside the interface.
		"svc/mocks/mock_store.go": {src("MockGen", "../store.go", 2)},
		// protoc run with -I proto: the whole path is a suffix of one file.
		"gen/user/v1/user.pb.go": {src("protoc-gen-go", "user/v1/user.proto", 5)},
		// a bare name that one file has.
		"db/query.sql.go": {src("sqlc", "query.sql", 4)},
		// a bare name two files have.
		"gen/common.pb.go": {src("protoc-gen-go", "common.proto", 5)},
		// outside the repository.
		"gen/ext.pb.go": {src("protoc-gen-go", "/usr/include/google/protobuf/any.proto", 5)},
		// a marker and no source.
		"model/kind_string.go": {{Generator: "stringer", MarkerLine: 1}},
	}
	files := []string{
		"gen/a.pb.go", "proto/a.proto",
		"svc/mocks/mock_store.go", "svc/store.go",
		"gen/user/v1/user.pb.go", "proto/user/v1/user.proto",
		"db/query.sql.go", "db/queries/query.sql",
		"gen/common.pb.go", "proto/v1/common.proto", "third_party/common.proto",
		"gen/ext.pb.go",
		"model/kind_string.go",
		"svc/handwritten.go",
	}
	reg, runID := index(t, files, headers)

	got, err := For(context.Background(), reg, runID, []string{
		"model/kind_string.go", "gen/a.pb.go", "svc/mocks/mock_store.go", "gen/user/v1/user.pb.go",
		"db/query.sql.go", "gen/common.pb.go", "gen/ext.pb.go", "svc/handwritten.go", "not/indexed.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Redirect{
		{From: "db/query.sql.go", Generator: "sqlc", MarkerLine: 1, Source: "query.sql", SourceLine: 4,
			Status: StatusResolved, Match: MatchSuffix, To: "db/queries/query.sql", Confidence: model.ConfidenceMedium},
		{From: "gen/a.pb.go", Generator: "protoc-gen-go", MarkerLine: 1, Source: "proto/a.proto", SourceLine: 4,
			Status: StatusResolved, Match: MatchAsWritten, To: "proto/a.proto", Confidence: model.ConfidenceHigh},
		{From: "gen/common.pb.go", Generator: "protoc-gen-go", MarkerLine: 1, Source: "common.proto", SourceLine: 5,
			Status: StatusAmbiguous, Candidates: []string{"proto/v1/common.proto", "third_party/common.proto"}, CandidateCount: 2},
		{From: "gen/ext.pb.go", Generator: "protoc-gen-go", MarkerLine: 1,
			Source: "/usr/include/google/protobuf/any.proto", SourceLine: 5, Status: StatusUnresolved},
		{From: "gen/user/v1/user.pb.go", Generator: "protoc-gen-go", MarkerLine: 1, Source: "user/v1/user.proto", SourceLine: 5,
			Status: StatusResolved, Match: MatchSuffix, To: "proto/user/v1/user.proto", Confidence: model.ConfidenceHigh},
		{From: "model/kind_string.go", Generator: "stringer", MarkerLine: 1, Status: StatusUnnamed},
		{From: "svc/mocks/mock_store.go", Generator: "MockGen", MarkerLine: 1, Source: "../store.go", SourceLine: 2,
			Status: StatusResolved, Match: MatchBesideGenerated, To: "svc/store.go", Confidence: model.ConfidenceHigh},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("For =\n%+v\nwant\n%+v", got, want)
	}
	for _, r := range got {
		if r.Confidence == model.ConfidenceExact {
			t.Errorf("a redirect claims exact: %+v", r)
		}
	}
}

// TestRedirectNeverLeavesTheRepository: a source that climbs out of the
// root, or names an absolute or drive path, is compared by its trailing
// components only, never joined into a path outside the index.
func TestRedirectNeverLeavesTheRepository(t *testing.T) {
	headers := map[string][]registry.GeneratedFrom{
		"a.pb.go": {src("x", "../../outside/a.proto", 2), src("x", `C:\src\proto\b.proto`, 3)},
	}
	reg, runID := index(t, []string{"a.pb.go", "outside/a.proto", "src/proto/b.proto", "proto/b.proto"}, headers)
	got, err := For(context.Background(), reg, runID, []string{"a.pb.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].To != "outside/a.proto" || got[0].Match != MatchSuffix ||
		got[1].To != "src/proto/b.proto" || got[1].Match != MatchSuffix {
		t.Fatalf("For = %+v", got)
	}
	for _, in := range []string{"../x", "/abs", `C:\x`, "..", ""} {
		if p, ok := asWritten(in); ok {
			t.Errorf("asWritten(%q) = %q, want refused", in, p)
		}
	}
	if p, ok := besideGenerated("a.go", "../x.proto"); ok {
		t.Errorf("besideGenerated climbed out of the root: %q", p)
	}
}

// TestRedirectIsDeterministic: the same index and paths in any order give
// the same redirects.
func TestRedirectIsDeterministic(t *testing.T) {
	headers := map[string][]registry.GeneratedFrom{
		"b.pb.go": {src("p", "b.proto", 2), src("p", "a.proto", 3)},
		"a.pb.go": {src("p", "a.proto", 2)},
	}
	reg, runID := index(t, []string{"a.pb.go", "b.pb.go", "a.proto", "b.proto"}, headers)
	first, err := For(context.Background(), reg, runID, []string{"b.pb.go", "a.pb.go"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := For(context.Background(), reg, runID, []string{"a.pb.go", "b.pb.go", "a.pb.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || len(first) != 3 || first[0].From != "a.pb.go" ||
		first[1].Source != "b.proto" || first[2].Source != "a.proto" {
		t.Fatalf("first %+v\nsecond %+v", first, second)
	}
}
