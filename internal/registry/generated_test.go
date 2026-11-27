package registry

import (
	"context"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestGeneratedFromReadsAndSuffixes: header rows come back per file in header
// order, a bad row is refused before it is written, and a suffix matches
// whole trailing path components with case counting.
func TestGeneratedFromReadsAndSuffixes(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, p := range []string{
		"gen/user.pb.go", "proto/user/v1/user.proto", "other/user/v1/user.proto",
		"proto/superuser.proto", "proto/User.proto", "user.proto", "a_b/x.proto", "aXb/x.proto",
	} {
		id, err := w.AddFile(ctx, &model.File{Path: p, ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		ids[p] = id
	}
	rows := []GeneratedFrom{
		{Generator: "protoc-gen-go", SourcePath: "user/v1/user.proto", MarkerLine: 1, SourceLine: 4},
		{Generator: "protoc-gen-go", SourcePath: "common.proto", MarkerLine: 1, SourceLine: 5},
	}
	if err := w.AddGeneratedFrom(ctx, ids["gen/user.pb.go"], rows); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.AddGeneratedFrom(ctx, run.ID, ids["user.proto"], []GeneratedFrom{{MarkerLine: 0}}); err == nil {
		t.Fatal("a row with no marker line was accepted")
	}

	got, err := r.GeneratedFromFor(ctx, run.ID, []string{"gen/user.pb.go", "user.proto", "missing.go", "gen/user.pb.go"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		rows[i].Path = "gen/user.pb.go"
	}
	if want := map[string][]GeneratedFrom{"gen/user.pb.go": rows}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GeneratedFromFor =\n %+v\nwant\n %+v", got, want)
	}

	for _, tc := range []struct {
		suffix string
		want   []string
		total  int
	}{
		{"user/v1/user.proto", []string{"other/user/v1/user.proto", "proto/user/v1/user.proto"}, 2},
		{"user.proto", []string{"other/user/v1/user.proto", "proto/user/v1/user.proto", "user.proto"}, 3},
		{"/proto/User.proto", []string{"proto/User.proto"}, 1},
		{"a_b/x.proto", []string{"a_b/x.proto"}, 1},
		{"nothing.proto", nil, 0},
	} {
		paths, total, err := r.FilesEndingWith(ctx, run.ID, tc.suffix, 2)
		if err != nil {
			t.Fatal(err)
		}
		want := tc.want
		if len(want) > 2 {
			want = want[:2]
		}
		if !reflect.DeepEqual(paths, want) || total != tc.total {
			t.Errorf("FilesEndingWith(%q) = %v, %d; want %v, %d", tc.suffix, paths, total, want, tc.total)
		}
	}

	indexed, err := r.IndexedPaths(ctx, run.ID, []string{"proto/user/v1/user.proto", "absent.proto"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(indexed, map[string]bool{"proto/user/v1/user.proto": true}) {
		t.Fatalf("IndexedPaths = %v", indexed)
	}
}
