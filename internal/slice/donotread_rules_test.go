package slice

import "testing"

// TestDoNotReadRulesAreWhatClassifyFileMatches: each rule the deny-list
// resource serves, turned into a file, is classified as not to read, under
// the kind it is served as.
func TestDoNotReadRulesAreWhatClassifyFileMatches(t *testing.T) {
	r := DoNotReadRules()
	if len(r.VendorDirs) == 0 || len(r.Lockfiles) == 0 || len(r.GeneratedSuffixes) == 0 || len(r.HeaderMarkers) == 0 {
		t.Fatalf("empty rule set: %+v", r)
	}
	check := func(c FileClassification, kind string) {
		t.Helper()
		if c.Kind != kind {
			t.Errorf("%s is %q, want %q", c.FilePath, c.Kind, kind)
		}
	}
	for _, d := range r.VendorDirs {
		check(ClassifyFile(d+"/x.go", 10, nil), "vendor")
		check(ClassifyFile("a/"+d+"/x.go", 10, nil), "vendor")
	}
	for _, l := range r.Lockfiles {
		check(ClassifyFile("web/"+l, 10, nil), "lockfile")
	}
	for _, s := range r.GeneratedSuffixes {
		check(ClassifyFile("api/x"+s, 10, nil), "generated")
	}
	for _, m := range r.HeaderMarkers {
		check(ClassifyFile("api/x.go", 10, []byte("// "+m+"\npackage x\n")), "generated")
	}
	check(ClassifyFile("data/x.json", r.OversizedBytes+1, nil), "oversized")
	check(ClassifyFile("data/x.json", r.OversizedBytes, nil), "source")

	r.Lockfiles[0] = "changed"
	if DoNotReadRules().Lockfiles[0] == "changed" {
		t.Error("DoNotReadRules returned the classifier's own table")
	}
}
