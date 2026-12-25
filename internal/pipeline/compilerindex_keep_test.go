package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// timeoutRecorder notes the bound the indexing command runs under.
type timeoutRecorder struct {
	*fakeIndexers
	bound time.Duration
}

func (r *timeoutRecorder) Run(ctx context.Context, c indexer.Command) (indexer.Result, error) {
	if len(c.Args) > 0 && c.Args[0] == "index" {
		r.bound = c.Timeout
	}
	return r.fakeIndexers.Run(ctx, c)
}

// TestTheTimeoutAskedForBeatsTheConfiguredOne: the setting has a default, so
// letting it win made `resolve --timeout` do nothing.
func TestTheTimeoutAskedForBeatsTheConfiguredOne(t *testing.T) {
	for _, tc := range []struct{ asked, set, want time.Duration }{
		{3 * time.Minute, 10 * time.Minute, 3 * time.Minute},
		{25 * time.Minute, 10 * time.Minute, 25 * time.Minute},
		{0, 7 * time.Minute, 7 * time.Minute},
		{0, 0, DefaultCompilerIndexTimeout},
	} {
		root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{}`, "a.ts": "function hello() {\n}\n"})
		r := &timeoutRecorder{fakeIndexers: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}}
		cfg := autoConfig()
		cfg.IndexerTimeout = tc.set
		if out := RunCompilerIndexers(context.Background(), reg, runID, CompilerIndexOptions{Root: root, Config: cfg, Runner: r, Timeout: tc.asked}); out.Err != nil {
			t.Fatal(out.Err)
		}
		if r.bound != tc.want {
			t.Errorf("asked %s, configured %s: the indexer ran under %s, want %s", tc.asked, tc.set, r.bound, tc.want)
		}
	}
}

// TestAFailedRunKeepsTheLastGoodIndex: the index and its record stay, nothing
// is imported from them for the changed source, and putting the source back
// finds them valid.
func TestAFailedRunKeepsTheLastGoodIndex(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil || !out.Steps[0].Ran {
		t.Fatalf("first run: %+v", out)
	}
	manifest := filepath.Join(root, "package.json")
	if err := os.WriteFile(manifest, []byte(`{"name":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake.tsFails = "error TS1"
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Steps[0].Skipped == "" || out.Imported() != 0 {
		t.Fatalf("a failed run imported something: %+v", out.Steps[0])
	}
	if err := os.WriteFile(manifest, []byte(`{"name":"proj"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); !out.Steps[0].Reused {
		t.Errorf("the last good index was not kept: %+v", out.Steps[0])
	}
}

// TestCacheKeyFollowsWhatTheJVMAndRubyBuildsRead: files that change what an
// indexer resolves without any source changing.
func TestCacheKeyFollowsWhatTheJVMAndRubyBuildsRead(t *testing.T) {
	root := t.TempDir()
	java := indexer.Step{Project: indexer.Project{Language: indexer.LangJava, Dir: "svc"}, Indexer: indexer.SCIPJava}
	ruby := indexer.Step{Project: indexer.Project{Language: indexer.LangRuby, Dir: "svc"}, Indexer: indexer.SCIPRuby}
	files := []model.File{{Path: "svc/A.java", Language: "java", ContentHash: "h"}}
	for _, tc := range []struct {
		step indexer.Step
		rel  string
	}{
		{java, "MODULE.bazel"}, {java, "MODULE.bazel.lock"}, {java, "WORKSPACE"}, {java, "WORKSPACE.bazel"},
		{java, ".bazelrc"}, {java, ".bazelversion"}, {java, "svc/BUILD"}, {java, "svc/BUILD.bazel"},
		{java, "svc/scip-java.json"}, {java, "svc/lsif-java.json"}, {java, "gradle/wrapper/gradle-wrapper.properties"},
		{java, ".mvn/maven.config"}, {java, ".mvn/extensions.xml"}, {java, ".mvn/wrapper/maven-wrapper.properties"},
		{ruby, "svc/thing.gemspec"},
	} {
		full := filepath.Join(root, filepath.FromSlash(tc.rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		last := cacheKey(root, tc.step, "1", "native", files)
		for _, content := range []string{"one\n", "two\n"} {
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			key := cacheKey(root, tc.step, "1", "native", files)
			if key == last {
				t.Errorf("%s changed and the cached index was still used", tc.rel)
			}
			last = key
		}
	}
	below := func(hash string) []model.File {
		return append([]model.File{{Path: "svc/lib/BUILD", Language: "starlark", ContentHash: hash}}, files...)
	}
	if cacheKey(root, java, "1", "native", below("1")) == cacheKey(root, java, "1", "native", below("2")) {
		t.Error("a build file of a package below the project changed and the cached index was still used")
	}
}
