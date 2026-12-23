package pipeline

import "testing"

func TestStepCodes(t *testing.T) {
	for reason, want := range map[string]string{
		"": "",
		"Android Gradle project detected; scip-java does not index Android builds": CodeAndroid,
		"indexing Java runs the repository's own Maven or Gradle build":            CodeBuildConsent,
		"timed out after 10m0s":                         CodeTimeout,
		"scip-python: signal: killed":                   CodeKilled,
		"busy: another index is running (pid 3)":        CodeBusy,
		"scip-go is not installed":                      CodeToolchainMissing,
		"go: go.mod requires go >= 1.26.5":              CodeVersionMismatch,
		"no python source files under svc in the index": CodeNoSources,
		"excluded by accuracy.indexers.languages":       CodeExcluded,
		"scip-typescript exited 1: error TS2307":        CodeCompileError,
		"something else entirely":                       CodeOther,
	} {
		if got := StepCode(reason); got != want {
			t.Errorf("StepCode(%q) = %q, want %q", reason, got, want)
		}
	}
}
