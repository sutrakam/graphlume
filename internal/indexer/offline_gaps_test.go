package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func gapLanguages(gaps []SetupItem) []string {
	var out []string
	for _, g := range gaps {
		out = append(out, g.Language)
	}
	return out
}

func offlinePlan(t *testing.T, files map[string]string, mutate func(*config.Config), tools ...string) Plan {
	t.Helper()
	t.Setenv(ToolchainDirEnv, t.TempDir())
	root := writeRepo(t, files)
	cfg := testConfig(root, config.AccuracyAuto)
	if mutate != nil {
		mutate(&cfg)
	}
	r := newFakeRunner(tools...)
	r.handle("node", func(Command) (Result, error) { return Result{Stdout: []byte("v22.0.0\n")}, nil })
	plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

var offlineEnv = SetupEnv{GOOS: "linux", Home: "/h"}

// M4: accuracy.mode fast runs no compiler indexer, so it proves nothing
// offline or on: the answer is no.
func TestOfflineGapsInFastMode(t *testing.T) {
	plan := offlinePlan(t, map[string]string{"pyproject.toml": "", "a.py": "x = 1\n"},
		func(c *config.Config) { c.Accuracy = config.AccuracyFast }, "node")
	if gaps := OfflineGaps(plan, offlineEnv); len(gaps) == 0 {
		t.Fatal("fast mode reported as able to prove every language offline")
	}
}

// M4: provision: never does not install the missing indexer, so it is still
// missing.
func TestOfflineGapsUnderProvisionNever(t *testing.T) {
	plan := offlinePlan(t, map[string]string{"pyproject.toml": "", "a.py": "x = 1\n"},
		func(c *config.Config) { c.ProvisionPolicy = config.ProvisionNever }, "node")
	if gaps := OfflineGaps(plan, offlineEnv); !slices.Contains(gapLanguages(gaps), "Python") {
		t.Fatalf("gaps = %+v, want Python", gaps)
	}
}

// M4: Java with no JDK, Maven or Docker, and the user-installed indexers
// (C/C++, Ruby) that are absent, are gaps.
func TestOfflineGapsForToolchainsGraphLumeDoesNotInstall(t *testing.T) {
	plan := offlinePlan(t, map[string]string{
		"pom.xml": "<project/>", "src/main/java/A.java": "class A {}",
		"Gemfile": "", "a.rb": "x = 1\n",
		"compile_commands.json": "[]", "a.cpp": "int main() {}\n",
	}, func(c *config.Config) { c.Restrictions.RepoBuildForbiddenBy = "" }, "node")
	got := gapLanguages(OfflineGaps(plan, offlineEnv))
	for _, want := range []string{"Java", "Ruby", "C/C++"} {
		if !slices.Contains(got, want) {
			t.Errorf("gaps %v lack %s", got, want)
		}
	}
}

// M4: a Go module whose dependencies are already in the module cache needs
// nothing fetched.
func TestOfflineGapsGoWithAWarmModuleCache(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	files := map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n\nrequire (\n\tgithub.com/Foo/bar v1.2.3\n\trsc.io/quote v1.5.2 // indirect\n)\n",
		"main.go": "package main\nfunc main() {}\n",
	}
	plan := offlinePlan(t, files, nil, "go")
	goEnv := SetupEnv{GOOS: "linux", Home: "/h", LookPath: func(n string) (string, error) {
		if n == "go" {
			return "/x/go", nil
		}
		return "", os.ErrNotExist
	}}
	if gaps := OfflineGaps(plan, goEnv); !slices.Contains(gapLanguages(gaps), "Go") {
		t.Fatalf("cold cache: gaps = %+v, want Go", gaps)
	}
	for _, d := range []string{"github.com/!foo/bar@v1.2.3", "rsc.io/quote@v1.5.2"} {
		if err := os.MkdirAll(filepath.Join(cache, filepath.FromSlash(d)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if gaps := OfflineGaps(plan, goEnv); len(gaps) != 0 {
		t.Fatalf("warm cache: gaps = %+v, want none", gaps)
	}
}
