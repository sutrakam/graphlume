package pipeline

import (
	"os"
	"testing"
)

// knownGaps are oracle failures found and recorded, not fixed, by W0. The key
// is the oracle key a check prints ("<history>/<step>/<tier>" or
// "<history>/<step>/superset"); the value is "<owning workstream>: <one line>".
// An entry turns that check's failure into a log line; GRAPHLUME_ORACLE_STRICT=1
// turns every entry back into a failure, and fails an entry whose check passes.
var knownGaps = map[string]string{
	"histories/go-types/1/typed": "W5: adding p/w2.go with W.Run does not re-typecheck p/call.go (w.Run() stays bound to Deeper.Run)",
	// Found replaying this repository's own history (W0 gate 1, 2026-12-04): a
	// commit left internal/pipeline/incremental.go unparseable. The full type
	// check skips a package with an unparseable file and leaves every call into
	// it as the resolver bound it; the incremental pass leaves the compiler's
	// proof of a call in an unchanged file of another package standing.
	"histories/go-types-syntax-error/1/typed": "W5: a package that stops parsing keeps the compiler's proof of calls into it from unchanged files; a full index has none",

	// Task 11 crash recovery gaps: crashing after CommitRun (full-index) or after
	// ReplaceFile/ReplaceFileReferences (refresh) leaves the file hash matching disk
	// while edges/references remain partially resolved, so re-running refresh skips them.
	"crash/full-index/registry.(*Registry).CommitRun|post-commit|1":          "W5: crash after CommitRun before resolve leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).Analyze|pre-stmt|1":               "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).Analyze|pre-stmt|3":               "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).Analyze|post-stmt|1":              "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).Analyze|post-stmt|3":              "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).EachFilePageWithRefs|pre-stmt|1":  "W5: crash during EachFilePageWithRefs leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).EachFilePageWithRefs|post-stmt|1": "W5: crash during EachFilePageWithRefs leaves edges/references unresolved on recovery refresh",
	// The same recovery gap for a second full index published by flip
	// (storage.publish: flip): the crash lands after the publish, before resolve.
	"crash/reindex-flip/registry.(*Registry).Analyze|pre-stmt|1":               "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/reindex-flip/registry.(*Registry).Analyze|post-stmt|1":              "W5: crash during Analyze before resolve leaves edges/references unresolved on recovery refresh",
	"crash/reindex-flip/registry.(*Registry).EachFilePageWithRefs|pre-stmt|1":  "W5: crash during EachFilePageWithRefs leaves edges/references unresolved on recovery refresh",
	"crash/reindex-flip/registry.(*Registry).EachFilePageWithRefs|post-stmt|1": "W5: crash during EachFilePageWithRefs leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).AddResolvedEdges|pre-commit|1":      "W5: crash before AddResolvedEdges commit leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).AddResolvedEdges|pre-commit|2":      "W5: crash before AddResolvedEdges commit leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).AddResolvedEdges|post-commit|1":     "W5: crash after partial AddResolvedEdges leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).AddResolvedEdges|post-commit|2":     "W5: crash after AddResolvedEdges before MarkResolutions leaves references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).MarkResolutions|pre-commit|1":       "W5: crash before MarkResolutions commit leaves edges/references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).MarkResolutions|pre-commit|2":       "W5: crash before MarkResolutions commit leaves references unresolved on recovery refresh",
	"crash/full-index/registry.(*Registry).MarkResolutions|post-commit|1":      "W5: crash after partial MarkResolutions leaves edges/references unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).ReplaceFile|post-commit|1":             "W5: crash after ReplaceFile leaves file hash current while edges/references are unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).ReplaceFile|post-commit|3":             "W5: crash after ReplaceFile leaves file hash current while edges/references are unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).ReplaceFileReferences|pre-commit|1":    "W5: crash before ReplaceFileReferences commit leaves file hash current while edges/references differ on recovery refresh",
	"crash/refresh/registry.(*Registry).ReplaceFileReferences|pre-commit|2":    "W5: crash before ReplaceFileReferences commit leaves file hash current while edges/references differ on recovery refresh",
	"crash/refresh/registry.(*Registry).ReplaceFileReferences|post-commit|2":   "W5: crash after ReplaceFileReferences leaves file hash current while edges/references are unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).ResetFileResolutions|pre-commit|1":     "W5: crash before ResetFileResolutions commit leaves file hash current while edges/references differ on recovery refresh",
	"crash/refresh/registry.(*Registry).ResetFileResolutions|post-commit|1":    "W5: crash after ResetFileResolutions leaves file hash current while edges/references are unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).EachFilePageWithRefs|pre-stmt|1":       "W5: crash during EachFilePageWithRefs in refresh leaves edges/references unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).EachFilePageWithRefs|post-stmt|1":      "W5: crash during EachFilePageWithRefs in refresh leaves edges/references unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).AddResolvedEdges|pre-commit|1":         "W5: crash before AddResolvedEdges commit in refresh leaves edges/references unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).AddResolvedEdges|post-commit|1":        "W5: crash after AddResolvedEdges in refresh leaves references unresolved on recovery refresh",
	"crash/refresh/registry.(*Registry).MarkResolutions|pre-commit|1":          "W5: crash before MarkResolutions commit in refresh leaves references unresolved on recovery refresh",
}

func oracleStrict() bool { return os.Getenv("GRAPHLUME_ORACLE_STRICT") == "1" }

// oracleFail reports a failed oracle check under key. It returns true when the
// failure was reported as a test error, false when a known gap absorbed it.
func oracleFail(t testing.TB, key, format string, args ...any) bool {
	t.Helper()
	if reason, ok := knownGaps[key]; ok && !oracleStrict() {
		t.Logf("KNOWN GAP %s (%s): "+format, append([]any{key, reason}, args...)...)
		return false
	}
	t.Errorf("ORACLE %s: "+format, append([]any{key}, args...)...)
	return true
}

// oraclePass records that the check under key held. A known gap that no
// longer reproduces is stale: strict mode fails it so the entry is removed.
func oraclePass(t testing.TB, key string) {
	t.Helper()
	reason, ok := knownGaps[key]
	if !ok {
		return
	}
	if oracleStrict() {
		t.Errorf("known gap %s (%s) no longer reproduces: remove it from knownGaps", key, reason)
		return
	}
	t.Logf("known gap %s (%s) did not reproduce this time", key, reason)
}
