package cli

import "testing"

// skipUnlessSlow marks an end-to-end test (it builds or drives a binary, walks
// the demo workspace, or runs a script matrix) that takes longer than
// defaultTestBudgetSeconds. A default `go test ./internal/cli` skips it, as
// does -short; the release gate runs it with -tags slow.
func skipUnlessSlow(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test: skipped by -short")
	}
	if !slowSuite {
		t.Skip("end-to-end test: runs with -tags slow (the release gate)")
	}
}
