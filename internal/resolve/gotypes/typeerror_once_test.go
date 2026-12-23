package gotypes

import (
	"os"
	"path/filepath"
	"testing"
)

// A type error in a package's own file is checked twice when the folder also
// has in-package tests: once for the package and once for the package built
// with its tests. It is one error, listed once.
func TestATypeErrorIsListedOnce(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.22\n",
		"a.go":      "package m\n\nvar X int = \"not an int\"\n",
		"a_test.go": "package m\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { _ = X }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res := run(t, root, "", nil)
	n := 0
	for _, te := range res.TypeErrors {
		if te.Path == "a.go" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("a.go's type error is listed %d times: %+v", n, res.TypeErrors)
	}
}
