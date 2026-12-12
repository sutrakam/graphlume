package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/pdg"
)

// TestIndexPDGLeavesRecord: a plain index leaves no PDG record (the analysis
// is off by default); index --pdg leaves one counting the functions.
func TestIndexPDGLeavesRecord(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	src := "package p\n\nfunc F(a int) int {\n\tif a > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n"
	if err := os.WriteFile(filepath.Join(root, "f.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	dir := filepath.Join(root, ".graphlume")
	if _, ok := pdg.Load(dir); ok {
		t.Fatal("a plain index left a PDG record")
	}
	out, err := run(t, root, "index", "--pdg")
	if err != nil {
		t.Fatalf("index --pdg: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Program dependence graph: 1 function(s)") {
		t.Fatalf("index --pdg output does not report the pass:\n%s", out)
	}
	rec, ok := pdg.Load(dir)
	if !ok || rec.Functions != 1 || rec.Files != 1 || rec.Skipped != 0 {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
}
