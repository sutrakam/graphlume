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
