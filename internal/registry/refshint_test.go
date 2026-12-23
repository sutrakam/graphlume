package registry

import (
	"os"
	"strings"
	"testing"
)

// idx_refs_run_name is dropped by migration 0008; nothing may name it.
func TestRefsHintNoLongerNamesRunName(t *testing.T) {
	for _, f := range []string{"hierarchy.go", "valueuse.go", "subtypedecl.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "INDEXED BY idx_refs_run_name") {
			t.Errorf("%s still forces idx_refs_run_name", f)
		}
	}
}
