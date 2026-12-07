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

	// A check of crashInvariants failing after any crash of one scenario
	// ("crash/<scenario>/*/<check>", see crashCheckGap).
	"crash/reindex-flip/*/uncommitted runs": "cli: the incremental path (tryIncremental) never calls ReclaimAbandoned, so the staging run of a full index that died stays until the next full index",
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
