package gotypes

import "testing"

// A directory that holds only `package x_test` files is a package the go tool
// compiles (`go test ./tests/unit/...`); a real repository had 56 such files under
// tests/unit. It must be checked like any other test package.
func TestADirectoryOfOnlyExternalTestsIsChecked(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.22\n",
		"lib/lib.go":             "package lib\n\nfunc Hello() string { return \"hi\" }\n",
		"tests/unit/lib_test.go": "package unit_test\n\nimport \"example.com/m/lib\"\n\nfunc TestHello() { _ = lib.Hello() }\n",
		"tests/inpkg/in_test.go": "package inpkg\n\nimport \"example.com/m/lib\"\n\nfunc TestIn() { _ = lib.Hello() }\n",
	})
	lines := useLines(checkTree(t, root, nil))
	for _, want := range []string{
		"tests/unit/lib_test.go:5 Hello CALLS <- TestHello",
		"tests/inpkg/in_test.go:5 Hello CALLS <- TestIn",
	} {
		if !has(lines, want) {
			t.Errorf("missing fact %q in %v", want, lines)
		}
	}
}
