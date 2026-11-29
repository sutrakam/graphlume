package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// A version probe that runs out of time is said as a timeout all the way to
// the step a user reads: rust-analyzer is not run and not called "not
// installed"; scip-clang runs, with a note that its version is unknown.
func TestATimedOutProbeIsReportedAsTimedOut(t *testing.T) {
	skipWithoutShell(t)
	ctx := context.Background()

	rf := rustFixture(t, singlePackage)
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", rustDocument())
	standIn(t, bins, "rust-analyzer", rustAnalyzerBanner, " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	onlyPath(t, bins)
	r := standInRunner{banners: map[string]string{"cargo": cargoBanner}, timedOut: map[string]bool{"rust-analyzer": true}}
	out := RunCompilerIndexers(ctx, rf.reg, rf.runID, CompilerIndexOptions{Root: rf.root, Config: allowAll(), AllowRepoBuild: true, Runner: r})
	if len(out.Steps) != 1 || out.Steps[0].Ran ||
		!strings.Contains(out.Steps[0].Skipped, "timed out") || strings.Contains(out.Steps[0].Skipped, "not installed") {
		t.Fatalf("rust steps = %+v, want one skipped step that says the probe timed out", out.Steps)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Error("rust-analyzer ran although whether it can run was unknown")
	}

	cf := nativeRepo(t, "src/geo.cpp", "cpp", map[string]string{
		"compile_commands.json": `[{"directory":"/build/repo","command":"c++ -c src/geo.cpp","file":"src/geo.cpp"}]`,
		"src/geo.cpp":           cppSource,
	})
	bins, scratch = t.TempDir(), t.TempDir()
	fixture, logFile = filepath.Join(scratch, "cpp.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "scip-clang", cppDocument())
	standIn(t, bins, "scip-clang", clangBanner, "--index-output-path=", fixture, logFile)
	onlyPath(t, bins)
	r = standInRunner{timedOut: map[string]bool{"scip-clang": true}}
	out = RunCompilerIndexers(ctx, cf.reg, cf.runID, CompilerIndexOptions{Root: cf.root, Config: allowAll(), AllowRepoBuild: true, Runner: r})
	if len(out.Steps) != 1 || !out.Steps[0].Ran {
		t.Fatalf("cpp steps = %+v, want scip-clang to have run", out.Steps)
	}
	if notes := strings.Join(out.Steps[0].Notes, "\n"); !strings.Contains(notes, "scip-clang did not answer --version within 10s (timed out)") {
		t.Errorf("notes %q: want one saying scip-clang's version probe timed out", notes)
	}
}

// The banners the stand-ins answer --version with. Each is written into its
// stand-in script and answered by standInRunner from this one place, so the
// two cannot drift apart.
const (
	clangBanner        = "scip-clang 0.3.2"
	rustAnalyzerBanner = "rust-analyzer 1.80.0"
	cargoBanner        = "cargo 1.80.0"
)

// standInRunner is the indexer.Runner the stand-in tests use. A version probe
// (a stand-in run with the single argument --version) is answered from the
// banner the stand-in was written with, or as a timeout for a binary named in
// timedOut; every other command, the indexing run included, runs the stand-in
// for real through ExecRunner.
//
// With a real subprocess the answer depended on the probe's 10 s deadline,
// which a machine running a hundred test packages at once missed: the step
// then read "not installed" or had no version, and the test failed for a
// reason that had nothing to do with what it tests.
type standInRunner struct {
	indexer.ExecRunner
	banners  map[string]string
	timedOut map[string]bool
}

func (r standInRunner) Run(ctx context.Context, c indexer.Command) (indexer.Result, error) {
	name := filepath.Base(c.Path)
	if len(c.Args) == 1 && c.Args[0] == "--version" {
		if r.timedOut[name] {
			return indexer.Result{Argv: c.Argv(), Dir: c.Dir, ExitCode: -1, TimedOut: true},
				fmt.Errorf("indexer: %s timed out after %s: %w", name, c.Timeout, context.DeadlineExceeded)
		}
		if b, ok := r.banners[name]; ok {
			return indexer.Result{Argv: c.Argv(), Dir: c.Dir, Stdout: []byte(b + "\n")}, nil
		}
	}
	return r.ExecRunner.Run(ctx, c)
}
