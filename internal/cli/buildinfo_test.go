package cli

import (
	"runtime/debug"
	"testing"
)

// A binary from `go install ...@v1.0.1` reports v1.0.1; anything Go records
// that is not a release (a local build, a commit between tags, a dirty tree)
// leaves the version "dev", as before.
func TestModuleReleaseVersion(t *testing.T) {
	parallelTest(t)
	for v, want := range map[string]string{
		"v1.0.1":                               "v1.0.1",
		"v1.2.0-rc.1":                          "v1.2.0-rc.1",
		"(devel)":                              "",
		"":                                     "",
		"v1.0.1+dirty":                         "",
		"v1.0.2-0.20261127093000-0123456789ab": "",
		"v1.0.1-rc.1.0.20261127093000-0123456789ab": "",
		"v0.0.0-20261127093000-0123456789ab":        "",
		"1.0.1":                                     "",
	} {
		info := &debug.BuildInfo{Main: debug.Module{Path: "github.com/sutrakam/graphlume", Version: v}}
		if got := moduleReleaseVersion(info, true); got != want {
			t.Errorf("moduleReleaseVersion(%q) = %q, want %q", v, got, want)
		}
	}
	if got := moduleReleaseVersion(nil, false); got != "" {
		t.Errorf("without build information: %q, want empty", got)
	}
}
