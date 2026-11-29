package pipeline

import (
	"strings"
	"testing"
)

// A failed Maven build keeps the command and the line that says why, not the
// banner Maven prints first or its advice on getting more output.
func TestDiagnosticLinesKeepTheReason(t *testing.T) {
	d := strings.Join([]string{
		"$ ./mvnw clean verify",
		"[INFO] Scanning for projects...",
		"[INFO] Building spring-petclinic",
		"[INFO] BUILD FAILURE",
		"[ERROR] Failed to execute goal maven-compiler-plugin:3.15.0:compile: Could not retrieve version from javac: line 38: LAUNCHER_ARGS[@]: unbound variable -> [Help 1]",
		"[ERROR] ",
		"[ERROR] To see the full stack trace of the errors, re-run Maven with the -e switch.",
	}, "\n")
	got := diagnosticLines(d)
	if len(got) != 2 || got[0] != "$ ./mvnw clean verify" || !strings.Contains(got[1], "unbound variable") {
		t.Errorf("got %q", got)
	}
	// No line states a failure: the first lines are all there is.
	if got := diagnosticLines("a\nb\nc\nd"); strings.Join(got, ",") != "a,b,c" {
		t.Errorf("fallback got %q", got)
	}
}

// GraphLume's hint above the command is kept.
func TestDiagnosticLinesKeepTheHint(t *testing.T) {
	d := "the project's build tool is older than this JDK: set JAVA_HOME\n$ ./gradlew build\nStarting a Gradle Daemon\n* What went wrong:\n> Unsupported class file major version 69"
	got := diagnosticLines(d)
	if len(got) < 3 || !strings.HasPrefix(got[0], "the project's build tool") || got[1] != "$ ./gradlew build" || !strings.Contains(strings.Join(got, "|"), "What went wrong") {
		t.Errorf("got %q", got)
	}
}

func TestDiagnosticLinesKeepGradlesReason(t *testing.T) {
	d := "$ ./gradlew classes\nFAILURE: Build failed with an exception.\n* What went wrong:\nTask 'checkstyleMain' not found in root project 'x'.\n* Try:\n> Run gradlew tasks"
	if got := strings.Join(diagnosticLines(d), "|"); !strings.Contains(got, "Task 'checkstyleMain' not found") {
		t.Errorf("got %q", got)
	}
}
