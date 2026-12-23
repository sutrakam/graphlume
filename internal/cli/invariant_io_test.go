package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvariantExportImportRoundTrip(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addInvariant(t, root, "no-db-in-handlers")
	file := filepath.Join(t.TempDir(), "inv.json")
	if out, err := run(t, root, "invariant", "export", "--out", file); err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(file)
	must(t, err)
	var doc invariantFile
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Invariants) != 1 {
		t.Fatalf("export file: %v %s", err, raw)
	}
	id := doc.Invariants[0].ID

	// A clean index: rebuilt from nothing.
	must(t, os.RemoveAll(filepath.Join(root, IndexDir)))
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if got := listInvariants(t, root); strings.Contains(got, "no-db-in-handlers") {
		t.Fatalf("fresh index already has it: %s", got)
	}
	out, err := run(t, root, "invariant", "import", file)
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if got := listInvariants(t, root); !strings.Contains(got, "no-db-in-handlers") || !strings.Contains(got, id) {
		t.Fatalf("import did not restore it: %s", got)
	}
	// Importing again adds nothing.
	if out, err := run(t, root, "invariant", "import", file); err != nil || !strings.Contains(out, "imported 0") {
		t.Fatalf("second import: %v\n%s", err, out)
	}

	if out, err := run(t, root, "invariant", "remove", id); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if got := listInvariants(t, root); strings.Contains(got, "no-db-in-handlers") {
		t.Fatalf("remove left it: %s", got)
	}
	if _, err := run(t, root, "invariant", "remove", id); err == nil {
		t.Fatal("removing an unknown invariant must fail")
	}
}

// TestInvariantImportRefusesAnOversizedFile: import reads at most
// maxInvariantFileBytes and refuses a larger file rather than loading it whole.
func TestInvariantImportRefusesAnOversizedFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	file := filepath.Join(t.TempDir(), "big.json")
	pad := strings.Repeat(" ", maxInvariantFileBytes)
	must(t, os.WriteFile(file, []byte(`{"version":1,"invariants":[]}`+pad), 0o600))
	_, err := run(t, root, "invariant", "import", file)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("import of an oversized file: err %v, want a size refusal", err)
	}
}
