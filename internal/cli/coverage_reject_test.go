package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCoverageImportRefusesNonCoverageAndKeepsStored: a file in no coverage
// format, or an empty one, is refused with an error and leaves the coverage
// an earlier import stored in place.
func TestCoverageImportRefusesNonCoverageAndKeepsStored(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	dir := t.TempDir()
	prof := filepath.Join(dir, "cover.out")
	if err := os.WriteFile(prof, []byte(paymentProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "coverage", "import", prof); err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	for name, body := range map[string]string{"bad.cov": "garbage\n", "empty.cov": ""} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := run(t, root, "coverage", "import", p)
		if err == nil || strings.Contains(out, "Stored:") {
			t.Errorf("%s: accepted: %v\n%s", name, err, out)
		}
	}
	out, err := run(t, root, "tool", "call", "tests", "symbol=Refund")
	if err != nil {
		t.Fatalf("tests: %v\n%s", err, out)
	}
	if !strings.Contains(collapse(out), "no test executed Refund in the coverage imported") {
		t.Errorf("a refused import removed the stored coverage:\n%s", out)
	}
}
