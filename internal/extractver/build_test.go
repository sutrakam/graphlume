package extractver

import (
	"fmt"
	"testing"
)

// Only the later of two builds may redo the other's work, so the answer is
// never yes in both directions.
func TestNewerBuildOrdersReleases(t *testing.T) {
	ordered := []string{"dev", "1.0.0", "v1.1.0-rc.2", "1.1.0-rc.10", "1.1.0-rc.x", "v1.1.0", "1.2.0", "1.10.0", "2.0.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			if got := NewerBuild(a, b); got != (i > j) {
				t.Errorf("NewerBuild(%q, %q) = %v, want %v", a, b, got, i > j)
			}
		}
	}
	for _, p := range [][2]string{{"dev", "test-build"}, {"", "dev"}, {"", "1.1.0"}, {"v1.1.0", "1.1.0"}, {"1.1", "1.0.0"}, {"1.1.0+a", "1.1.0+b"}} {
		if NewerBuild(p[0], p[1]) {
			t.Errorf("NewerBuild(%q, %q) = true, want false", p[0], p[1])
		}
	}
}

// A file a later build read is not read again by an earlier one: with both
// running on one index, each would undo the other for as long as they ran.
func TestAFileANewerBuildReadIsNotStale(t *testing.T) {
	mine := perLanguage["go"]
	for version, want := range map[string]bool{
		Of("go"):                              false,
		fmt.Sprintf("%s.%d", Shared, mine-1):  true,
		fmt.Sprintf("%s.%d", Shared, mine+1):  false,
		fmt.Sprintf("%s.%d", Shared, mine*10): false,
		"14.99":                               true,
		"999.0":                               false,
		"9.99":                                true,
		"":                                    true,
		"15":                                  true,
		"x.y":                                 true,
	} {
		if got := Stale(version, "go", "a.go"); got != want {
			t.Errorf("Stale(%q) = %v, want %v (this build is %s)", version, got, want, Of("go"))
		}
	}
	// A language this build has no parser for was read by one that has.
	if Stale(Shared+".1", "no-such-language", "a.zz") {
		t.Error("a file in a language only a later build reads is stale")
	}
}

// A file read by its format was a file of no language to the builds before the
// format was known, so its version must be later than any of theirs.
func TestAFormatsVersionIsAboveNoLanguages(t *testing.T) {
	if perLanguage["gettext"] <= perLanguage[""] {
		t.Errorf("gettext is %d and no language is %d: raise gettext above it", perLanguage["gettext"], perLanguage[""])
	}
}
