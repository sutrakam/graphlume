package gotypes

import (
	"context"
	"reflect"
	"testing"
)

// unjudgedTree has a package that parses, a package that does not, a test
// file that does not, and a file the build constraints exclude that does not
// parse either.
func unjudgedTree() map[string]string {
	return map[string]string{
		"go.mod":        "module example.com/u\n\ngo 1.22\n",
		"ok/ok.go":      "package ok\n\nfunc F() int { return 1 }\n",
		"bad/bad.go":    "package bad\n\nfunc B() int { return 1 \n",
		"bad/fine.go":   "package bad\n\nfunc C() int { return 2 }\n",
		"use/use.go":    "package use\n\nimport \"example.com/u/bad\"\n\nfunc U() int { return bad.C() }\n",
		"tst/t.go":      "package tst\n\nfunc T() int { return 1 }\n",
		"tst/t_test.go": "package tst\n\nimport \"testing\"\n\nfunc TestT(t *testing.T) { _ = T() }\n\nfunc h() int { return 1 \n",
		"skip/s.go":     "package skip\n\nfunc S() int { return 1 }\n",
		"skip/x.go":     "//go:build ignore\n\npackage skip\n\nfunc X() int { return 3 \n",
		"vendor/v/v.go": "package v\n\nfunc V() int { return 1 \n",
	}
}

// TestUnjudgedNamesWhatAnUnparseablePackageLeavesUnproved: a package whose own
// files do not parse is skipped; its files carry no facts and every call into
// it is unprovable. A broken test file costs only the tests. Build constraints
// and vendor directories decide as the check decides.
func TestUnjudgedNamesWhatAnUnparseablePackageLeavesUnproved(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, unjudgedTree())
	wantFiles := []string{"bad/bad.go", "bad/fine.go", "tst/t_test.go"}
	wantTargets := []string{"bad/bad.go", "bad/fine.go"}

	res := checkTree(t, root, nil)
	if !reflect.DeepEqual(res.Unjudged.Files, wantFiles) || !reflect.DeepEqual(res.Unjudged.Targets, wantTargets) {
		t.Fatalf("Check: unjudged = %+v, want files %v targets %v", res.Unjudged, wantFiles, wantTargets)
	}

	got, err := Unparsed(context.Background(), Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, res.Unjudged) {
		t.Fatalf("Unparsed = %+v, but Check found %+v: the two must agree on what is skipped", got, res.Unjudged)
	}

	// Limited to the files an index holds, as a caller does.
	lim, err := Unparsed(context.Background(), Options{Root: root, Files: []string{"ok/ok.go", "bad/fine.go", "use/use.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lim.Targets, wantTargets) {
		t.Fatalf("limited Unparsed targets = %v, want %v", lim.Targets, wantTargets)
	}
}

func TestUnjudgedIsEmptyWhenEverythingParses(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	tree := unjudgedTree()
	for _, k := range []string{"bad/bad.go", "tst/t_test.go"} {
		delete(tree, k)
	}
	writeTree(t, root, tree)
	if res := checkTree(t, root, nil); len(res.Unjudged.Files) != 0 || len(res.Unjudged.Targets) != 0 {
		t.Fatalf("unjudged = %+v, want none", res.Unjudged)
	}
}

// TestAnExternalTestOverAnUnparseableTestPackageIsUnjudged: the go tool builds
// a directory's external test against the package with its in-package tests,
// so when those do not parse the external test cannot be built either. Check
// and Unparsed both name its files, with or without non-test files beside.
func TestAnExternalTestOverAnUnparseableTestPackageIsUnjudged(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":       "module example.com/u\n\ngo 1.22\n",
		"tx/a_test.go": "package tx\n\nfunc h() int { return 1 \n",
		"tx/b_test.go": "package tx_test\n\nfunc G() int { return 1 }\n",
		"ty/t.go":      "package ty\n\nfunc T() int { return 1 }\n",
		"ty/a_test.go": "package ty\n\nfunc h() int { return 1 \n",
		"ty/b_test.go": "package ty_test\n\nfunc G() int { return 1 }\n",
	})
	want := []string{"tx/a_test.go", "tx/b_test.go", "ty/a_test.go", "ty/b_test.go"}
	res := checkTree(t, root, nil)
	if !reflect.DeepEqual(res.Unjudged.Files, want) {
		t.Fatalf("Check: unjudged files = %v, want %v", res.Unjudged.Files, want)
	}
	got, err := Unparsed(context.Background(), Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, res.Unjudged) {
		t.Fatalf("Unparsed = %+v, but Check found %+v", got, res.Unjudged)
	}
}
