package indexer

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBazelDetected(t *testing.T) {
	for marker, tool := range map[string]string{
		"MODULE.bazel": "bazel", "WORKSPACE": "bazel", "WORKSPACE.bazel": "bazel", "build.sbt": "sbt",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, marker), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		ps, err := Detect(context.Background(), dir)
		if err != nil || len(ps) != 1 || ps[0].Language != LangJava {
			t.Fatalf("%s: got %v, %v", marker, ps, err)
		}
		if got := javaBuildTool(ps[0]); got != tool {
			t.Errorf("%s: tool %q, want %q", marker, got, tool)
		}
	}
}

func TestBuildSrcsEdges(t *testing.T) {
	build := `java_library(
    name = "app",
    srcs = ["A.java", "sub/B.java"],
    deps = [":util", "//lib/core:core", "@maven//:guava"],
)
java_library(name = "util", srcs = ["U.java"])
`
	got := BuildEdges("svc", []byte(build))
	want := []BuildEdge{
		{"svc/A.java", "//lib/core:core"}, {"svc/A.java", "//svc:util"}, {"svc/A.java", "@maven//:guava"},
		{"svc/sub/B.java", "//lib/core:core"}, {"svc/sub/B.java", "//svc:util"}, {"svc/sub/B.java", "@maven//:guava"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
