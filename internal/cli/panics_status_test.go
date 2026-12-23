package cli

import (
	"os"
	"strings"
	"testing"
)

// TestPanicCountsComeFromTheRun: status, doctor and MCP context read the
// committed run's count, not the process counter, and the full index commits
// this pass's count, not the process total.
func TestPanicCountsComeFromTheRun(t *testing.T) {
	parallelTest(t)
	for _, f := range []string{"commands.go", "index.go", "../mcp/tools.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		if f == "index.go" {
			if strings.Contains(src, "WithRecoveredPanics(parse.RecoveredPanics.Load())") {
				t.Errorf("%s commits the process-cumulative panic counter", f)
			}
			continue
		}
		if strings.Contains(src, "parse.RecoveredPanics.Load()") {
			t.Errorf("%s reports the process counter instead of the run's count", f)
		}
	}
}
