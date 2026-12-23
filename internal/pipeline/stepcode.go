package pipeline

import "strings"

// Stable codes for why a project's compiler indexer did not prove anything.
// The sentences beside them change as messages improve; these do not, so
// scripts, status --json and agents can branch on them.
const (
	CodeToolchainMissing = "toolchain_missing" // an indexer or the toolchain under it is not installed
	CodeVersionMismatch  = "version_mismatch"  // the project needs a newer language version than the indexer or toolchain
	CodeMissingDeps      = "missing_deps"      // dependencies are not available locally
	CodeCompileError     = "compile_error"     // the indexer ran and failed on the code
	CodeTimeout          = "timeout"
	CodeKilled           = "killed" // killed by a signal or the system (OOM)
	CodeBuildConsent     = "build_consent"
	CodeAndroid          = "android"
	CodeBusy             = "busy" // the index lock stayed taken
	CodeStopped          = "stopped"
	CodeNoSources        = "no_sources"
	CodeExcluded         = "excluded"
	CodeOther            = "other"
)

// StepCode classifies a step's skip or failure text into a stable code.
func StepCode(reason string) string {
	r := strings.ToLower(reason)
	switch {
	case r == "":
		return ""
	case strings.Contains(r, "android"):
		return CodeAndroid
	case strings.Contains(r, "runs the repository's own") || strings.Contains(r, "--allow-repo-build") || strings.Contains(r, "build opt-in"):
		return CodeBuildConsent
	case strings.Contains(r, "timed out") || strings.Contains(r, "deadline exceeded"):
		return CodeTimeout
	case strings.Contains(r, "signal: killed") || strings.Contains(r, "out of memory") || strings.Contains(r, "exit status 137") || strings.Contains(r, "oom"):
		return CodeKilled
	case strings.HasPrefix(r, "busy:") || strings.Contains(r, "another index is running"):
		return CodeBusy
	case strings.Contains(r, "context canceled") || r == "stopped":
		return CodeStopped
	case strings.Contains(r, "requires go >=") || strings.Contains(r, "release version") || strings.Contains(r, "compiles at most java") || strings.Contains(r, "newer go"):
		return CodeVersionMismatch
	case strings.Contains(r, "not installed") || strings.Contains(r, "not found") || strings.Contains(r, "no daemon answered"):
		return CodeToolchainMissing
	case strings.Contains(r, "could not resolve dependencies") || strings.Contains(r, "cannot find module") || strings.Contains(r, "module not found") || strings.Contains(r, "dependency"):
		return CodeMissingDeps
	case strings.Contains(r, "no ") && strings.Contains(r, "source files"):
		return CodeNoSources
	case strings.Contains(r, "excluded"):
		return CodeExcluded
	case strings.Contains(r, "exit") || strings.Contains(r, "failed") || strings.Contains(r, "error"):
		return CodeCompileError
	}
	return CodeOther
}
