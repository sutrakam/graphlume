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
	args := javaArgs(Project{Language: LangJava, Markers: []string{"pom.xml"}}, "out.scip", "/tmp/tr")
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

// An old Gradle on a new JDK names the JDK fix.
func TestFailureHintNamesTheJDKMismatch(t *testing.T) {
	diag := "> BUG! exception in phase 'semantic analysis' in source unit '_BuildScript_' Unsupported class file major version 69"
	if h := failureHint(SCIPJava, diag); !strings.Contains(h, "JAVA_HOME") {
		t.Errorf("hint = %q", h)
	}
}

// A Gradle build is asked only to compile: excluding a task the project does
// not have (checkstyleMain) fails the whole build.
func TestJavaGradleArgsOnlyCompile(t *testing.T) {
	args := javaArgs(Project{Language: LangJava, Markers: []string{"build.gradle.kts"}}, "out.scip", "/tmp/tr")
	build := args[slices.Index(args, "--")+1:]
	if strings.Join(build, " ") != "classes" {
		t.Errorf("gradle args: %v", build)
	}
}

// SemanticDB goes beside the index, in GraphLume's own directory: never into
// target/ or build/ of the repository being indexed.
func TestJavaArgsSendSemanticDBToTheTargetRoot(t *testing.T) {
	for _, marker := range []string{"pom.xml", "build.gradle.kts"} {
		args := javaArgs(Project{Language: LangJava, Markers: []string{marker}}, "out.scip", "/tmp/tr")
		i := slices.Index(args, "--targetroot")
		sep := slices.Index(args, "--")
		if i < 0 || i+1 >= len(args) || args[i+1] != "/tmp/tr" {
			t.Fatalf("%s: no --targetroot /tmp/tr in %v", marker, args)
		}
		if sep >= 0 && i > sep {
			t.Fatalf("%s: --targetroot was passed to the build tool, not scip-java: %v", marker, args)
		}
	}
}

func TestJavaArgsWithTargetrootComesBeforeTheBuildArgs(t *testing.T) {
	p := Project{Language: LangJava, Markers: []string{"pom.xml"}}
	args := javaArgsWith(p, "/out/x.scip", "/out/x-targetroot", false)
	dash := slices.Index(args, "--")
	tr := slices.Index(args, "--targetroot")
	if tr < 0 || dash < 0 || tr > dash || args[tr+1] != "/out/x-targetroot" {
		t.Fatalf("args = %v", args)
	}
	if !slices.Equal(javaArgs(p, "/o", "/tr"), javaArgsWith(p, "/o", "/tr", false)) {
		t.Fatal("javaArgs changed")
	}
}
