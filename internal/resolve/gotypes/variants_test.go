package gotypes

import (
	"reflect"
	"testing"
)

func variantTree() map[string]string {
	return map[string]string{
		"go.mod":        "module example.com/v\n\ngo 1.22\n",
		"a/a.go":        "package a\n\nfunc Base() int { return 1 }\n",
		"a/a_plan9.go":  "package a\n\nfunc OnPlan9() int { return Base() }\n",
		"a/a_tagged.go": "//go:build gtvariant\n\npackage a\n\nfunc Tagged() int { return Base() }\n",
	}
}

func hasFile(r *Result, p string) bool {
	for _, f := range r.Files {
		if f.Path == p {
			return true
		}
	}
	return false
}

// TestGoBuildTagVariants: a file only another GOOS or an extra tag accepts
// carries facts once that variant is configured, and not before.
func TestGoBuildTagVariants(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, variantTree())

	base := checkTreeOpts(t, Options{Root: root})
	if hasFile(base, "a/a_plan9.go") || hasFile(base, "a/a_tagged.go") {
		t.Fatalf("host-only check holds variant files: %+v", base.Files)
	}

	res := checkTreeOpts(t, Options{Root: root, ExtraGOOS: []string{"plan9"}, ExtraTags: []string{"gtvariant"}})
	for _, p := range []string{"a/a.go", "a/a_plan9.go", "a/a_tagged.go"} {
		if !hasFile(res, p) {
			t.Errorf("variant check lacks facts for %s", p)
		}
	}
	if len(res.TypeErrors) != 0 {
		t.Errorf("type errors: %v", res.TypeErrors)
	}
	// The host files' facts are not duplicated by a variant.
	n := 0
	for _, f := range res.Files {
		if f.Path == "a/a.go" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("a/a.go has %d fact entries, want 1", n)
	}
}

// TestUncheckedFilesReported: files no checked configuration accepts are
// listed, and a variant that accepts them takes them off the list.
func TestUncheckedFilesReported(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, variantTree())

	res := checkTreeOpts(t, Options{Root: root})
	if want := []string{"a/a_plan9.go", "a/a_tagged.go"}; !reflect.DeepEqual(res.Unchecked, want) {
		t.Fatalf("Unchecked = %v, want %v", res.Unchecked, want)
	}
	res = checkTreeOpts(t, Options{Root: root, ExtraGOOS: []string{"plan9"}})
	if want := []string{"a/a_tagged.go"}; !reflect.DeepEqual(res.Unchecked, want) {
		t.Fatalf("with plan9: Unchecked = %v, want %v", res.Unchecked, want)
	}
	res = checkTreeOpts(t, Options{Root: root, ExtraGOOS: []string{"plan9"}, ExtraTags: []string{"gtvariant"}})
	if len(res.Unchecked) != 0 {
		t.Fatalf("with both: Unchecked = %v, want none", res.Unchecked)
	}
}

func checkTreeOpts(t *testing.T, o Options) *Result {
	t.Helper()
	res, err := Check(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
