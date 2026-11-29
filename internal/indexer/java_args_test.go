package indexer

import (
	"slices"
	"strings"
	"testing"
)

// The Maven build scip-java drives must hand its javac substitute a -J
// option: with none, the substitute (a bash script under `set -u`) expands an
// empty array, which macOS's bash 3.2 rejects, and the build fails with a bare
// "Compilation failure" before javac runs.
func TestJavaMavenArgsGiveTheCompilerAJVMOption(t *testing.T) {
	args := javaArgs(Project{Language: LangJava, Markers: []string{"pom.xml"}}, "out.scip")
	sep := slices.Index(args, "--")
	if sep < 0 {
		t.Fatalf("no build arguments: %v", args)
	}
	build := args[sep+1:]
	if !slices.Contains(build, "-Dmaven.compiler.meminitial=64m") {
		t.Errorf("no JVM option for the forked compiler: %v", build)
	}
	if build[0] != "clean" || build[1] != "verify" {
		t.Errorf("the goals must come first: %v", build)
	}
}

// The bash 3.2 failure of scip-java's javac stand-in names its fix.
func TestFailureHintNamesTheOldBash(t *testing.T) {
	diag := "[ERROR] Failed to execute goal ...: Could not retrieve version from /tmp/scip-java1/bin/javac. Exit code 1, Output: , Error: /tmp/scip-java1/bin/javac: line 38: LAUNCHER_ARGS[@]: unbound variable"
	if h := failureHint(SCIPJava, diag); !strings.Contains(h, "brew install bash") {
		t.Errorf("hint = %q", h)
	}
}
